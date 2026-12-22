package shortcodes

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation(name)
	require.NoError(t, err)
	return zone
}

// dateRuleClock is the clock of dateRuleCases: a Tuesday, 10:00 in a zone an
// hour ahead of UTC.
const dateRuleClock = "2026-12-22T10:00:00"
const dateRuleZone = "Europe/Berlin"

// dateRuleCases is the rule for days, now and offsets in one table: each stored
// value, and the operands that match it under each operator, at dateRuleClock
// in dateRuleZone. MRQL compares meta.<key> by the same rule (before is <,
// after is >, on is =, with TODAY() for today and NOW() for now). Where its
// text comparison gives another answer, mrql says why.
var dateRuleCases = []struct {
	value string
	// today, now, +7d and -7d as before / after / on. on takes no moment.
	beforeToday, afterToday, onToday bool
	beforeNow, afterNow              bool
	beforePlus7, afterPlus7, onPlus7 bool
	beforeLess7, afterLess7, onLess7 bool
	mrql                             string
}{
	// Dates.
	{value: "2026-12-14", beforeToday: true, beforeNow: true, beforePlus7: true, beforeLess7: true},
	{value: "2026-12-15", beforeToday: true, beforeNow: true, beforePlus7: true, onLess7: true},
	{value: "2026-12-16", beforeToday: true, beforeNow: true, beforePlus7: true, afterLess7: true},
	{value: "2026-12-21", beforeToday: true, beforeNow: true, beforePlus7: true, afterLess7: true},
	// Due today is neither overdue nor still to come.
	{value: "2026-12-22", onToday: true, beforePlus7: true, afterLess7: true},
	{value: "2026-12-23", afterToday: true, afterNow: true, beforePlus7: true, afterLess7: true},
	{value: "2026-12-29", afterToday: true, afterNow: true, onPlus7: true, afterLess7: true},
	{value: "2026-12-30", afterToday: true, afterNow: true, afterPlus7: true, afterLess7: true},
	// Times without a zone are on the server's clock. Day operands take their
	// day; now compares the moment.
	{value: "2026-12-21T23:59:59", beforeToday: true, beforeNow: true, beforePlus7: true, afterLess7: true},
	{value: "2026-12-22T00:00", onToday: true, beforeNow: true, beforePlus7: true, afterLess7: true},
	{value: "2026-12-22T09:59:59", onToday: true, beforeNow: true, beforePlus7: true, afterLess7: true},
	{value: "2026-12-22T10:00:00", onToday: true, beforePlus7: true, afterLess7: true},
	{value: "2026-12-22T10:00", onToday: true, beforePlus7: true, afterLess7: true, mrql: "shorter text sorts first, so it is before 10:00:00"},
	{value: "2026-12-22T15:00", onToday: true, afterNow: true, beforePlus7: true, afterLess7: true},
	{value: "2026-12-22T23:59:59", onToday: true, afterNow: true, beforePlus7: true, afterLess7: true},
	{value: "2026-12-29T23:59", afterToday: true, afterNow: true, onPlus7: true, afterLess7: true},
	{value: "2026-12-15T00:00", beforeToday: true, beforeNow: true, beforePlus7: true, onLess7: true},
	// A space separates like a T.
	{value: "2026-12-22 09:59", onToday: true, beforeNow: true, beforePlus7: true, afterLess7: true},
	{value: "2026-12-22 15:00", onToday: true, afterNow: true, beforePlus7: true, afterLess7: true},
	{value: "2026-12-22 15:00:30", onToday: true, afterNow: true, beforePlus7: true, afterLess7: true},
	// Times with a zone move to the server's clock first: 23:30Z on the 21st is
	// 00:30 on the 22nd here.
	{value: "2026-12-21T23:30:00Z", onToday: true, beforeNow: true, beforePlus7: true, afterLess7: true, mrql: "a zone is ignored: the written clock time counts"},
	{value: "2026-12-22T09:30:00Z", onToday: true, afterNow: true, beforePlus7: true, afterLess7: true, mrql: "a zone is ignored: the written clock time counts"},
	{value: "2026-12-22T09:00:00.5Z", onToday: true, afterNow: true, beforePlus7: true, afterLess7: true, mrql: "a zone is ignored: the written clock time counts"},
	{value: "2026-12-22T23:30Z", afterToday: true, afterNow: true, beforePlus7: true, afterLess7: true, mrql: "a zone is ignored: the written clock time counts"},
	{value: "2026-12-23T03:00:00+09:00", onToday: true, afterNow: true, beforePlus7: true, afterLess7: true, mrql: "a zone is ignored: the written clock time counts"},
	// Not a date: no operator matches.
	{value: ""},
	{value: "31.12.2026"},
	{value: "2026-02-30", mrql: "the shape of a date is enough"},
	{value: "2026-12"},
	{value: "today"},
	{value: "20261222"},
}

func renderDate(now time.Time, value any, attrs string) string {
	meta, _ := json.Marshal(map[string]any{"v": value})
	return Process(WithRenderTime(context.Background(), now), `[conditional path="v" `+attrs+`]yes[else]no[/conditional]`,
		MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: meta}, nil, nil)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func TestConditionalDateRules(t *testing.T) {
	now, err := time.ParseInLocation("2006-01-02T15:04:05", dateRuleClock, mustZone(t, dateRuleZone))
	require.NoError(t, err)
	for _, tc := range dateRuleCases {
		for attrs, want := range map[string]bool{
			`before="today"`: tc.beforeToday, `after="today"`: tc.afterToday, `on="today"`: tc.onToday,
			`before="now"`: tc.beforeNow, `after="now"`: tc.afterNow,
			`before="+7d"`: tc.beforePlus7, `after="+7d"`: tc.afterPlus7, `on="+7d"`: tc.onPlus7,
			`before="-7d"`: tc.beforeLess7, `after="-7d"`: tc.afterLess7, `on="-7d"`: tc.onLess7,
		} {
			assert.Equal(t, yesNo(want), renderDate(now, tc.value, attrs), "%q %s", tc.value, attrs)
		}
	}
}

// A value that is not text is not a date.
func TestConditionalDateOtherValueTypes(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	for _, value := range []any{nil, 1766397600.0, 20261222.0, true, []any{"2026-12-01"}, map[string]any{"start": "2026-12-01"}} {
		for _, attrs := range []string{`before="today"`, `after="today"`, `on="today"`, `before="now"`, `after="now"`} {
			assert.Equal(t, "no", renderDate(now, value, attrs), "%v %s", value, attrs)
		}
	}
}

// Every operand is resolved against the calendar day of now.
func TestConditionalDateOperands(t *testing.T) {
	cases := []struct{ zone, now, operand, day string }{
		{"UTC", "2026-12-22T10:00:00", "today", "2026-12-22"},
		{"UTC", "2026-12-22T10:00:00", " Tomorrow ", "2026-12-23"},
		{"UTC", "2026-12-22T10:00:00", "2026-05-01", "2026-05-01"},
		// Around midnight.
		{"UTC", "2026-12-31T23:59:59", "tomorrow", "2027-01-01"},
		{"UTC", "2027-01-01T00:00:00", "yesterday", "2026-12-31"},
		{"Pacific/Kiritimati", "2027-01-01T00:00:00", "today", "2027-01-01"},
		{"Pacific/Pago_Pago", "2026-12-31T23:59:59", "today", "2026-12-31"},
		// Weeks and years.
		{"UTC", "2026-12-22T10:00:00", "+2w", "2027-01-05"},
		{"UTC", "2026-12-22T10:00:00", "+1y", "2027-12-22"},
		// m is months. A day the month does not have runs into the next one, as
		// in MRQL.
		{"UTC", "2026-12-22T10:00:00", "-6m", "2026-06-22"},
		{"UTC", "2026-03-31T10:00:00", "-1m", "2026-03-03"},
		{"UTC", "2026-01-31T10:00:00", "+1m", "2026-03-03"},
		{"UTC", "2026-10-31T10:00:00", "+1m", "2026-12-01"},
		// Leap days.
		{"UTC", "2028-02-28T10:00:00", "+1d", "2028-02-29"},
		{"UTC", "2028-02-28T10:00:00", "+2d", "2028-03-01"},
		{"UTC", "2027-02-28T10:00:00", "+1d", "2027-03-01"},
		{"UTC", "2028-01-31T10:00:00", "+1m", "2028-03-02"},
		{"UTC", "2028-02-29T10:00:00", "+1y", "2029-03-01"},
		{"UTC", "2028-02-29T10:00:00", "-4y", "2024-02-29"},
		// Daylight saving: a day of 23 or 25 hours is still one day, and a
		// midnight the clock skips does not lose its day.
		{"Europe/Berlin", "2026-03-29T03:30:00", "yesterday", "2026-03-28"},
		{"Europe/Berlin", "2026-03-28T23:30:00", "tomorrow", "2026-03-29"},
		{"Europe/Berlin", "2026-10-24T23:30:00", "+2d", "2026-10-26"},
		{"Europe/Berlin", "2026-10-26T00:30:00", "-1d", "2026-10-25"},
		{"America/Havana", "2026-03-07T00:30:00", "+1d", "2026-03-08"},
		{"America/Havana", "2026-04-08T00:30:00", "-1m", "2026-03-08"},
		{"Africa/Cairo", "2026-04-23T00:30:00", "+1d", "2026-04-24"},
		{"Africa/Cairo", "2026-05-24T00:30:00", "-1m", "2026-04-24"},
	}
	for _, tc := range cases {
		t.Run(tc.zone+" "+tc.now+" "+tc.operand, func(t *testing.T) {
			zone := mustZone(t, tc.zone)
			now, err := time.ParseInLocation("2006-01-02T15:04:05", tc.now, zone)
			require.NoError(t, err)
			require.Equal(t, tc.now, now.Format("2006-01-02T15:04:05"), "the clock itself exists")
			d, err := time.Parse(time.DateOnly, tc.day)
			require.NoError(t, err)
			for shift, want := range map[int][3]string{-1: {"yes", "no", "no"}, 0: {"no", "yes", "no"}, 1: {"no", "no", "yes"}} {
				for _, value := range []string{d.AddDate(0, 0, shift).Format(time.DateOnly), d.AddDate(0, 0, shift).Format(time.DateOnly) + "T12:00"} {
					got := [3]string{}
					for i, op := range []string{"before", "on", "after"} {
						got[i] = renderDate(now, value, fmt.Sprintf(`%s="%s"`, op, tc.operand))
					}
					assert.Equal(t, want, got, "%s against %s", value, tc.operand)
				}
			}
		})
	}
}

// A moment is an instant, whichever zone it is written in.
func TestConditionalDateMoments(t *testing.T) {
	berlin := mustZone(t, "Europe/Berlin")
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, berlin)
	cases := []struct {
		value, operand string
		before, after  bool
	}{
		{"2026-05-01T13:59", "2026-05-01T14:00", true, false},
		{"2026-05-01T14:00", "2026-05-01T14:00", false, false},
		{"2026-05-01T14:00:01", "2026-05-01 14:00", false, true},
		{"2026-05-01T12:00:00Z", "2026-05-01T14:00", false, false},
		{"2026-05-01T14:00", "2026-05-01T12:00:00Z", false, false},
		// A date is the whole day.
		{"2026-04-30", "2026-05-01T00:00", true, false},
		{"2026-05-01", "2026-05-01T23:59:59", false, false},
		{"2026-05-02", "2026-05-01T23:59:59", false, true},
		// The hour that daylight saving repeats is told apart by the zone.
		{"2026-10-25T00:30:00Z", "2026-10-25T01:30:00Z", true, false},
		{"2026-10-25T02:30:00+02:00", "2026-10-25T02:30:00+01:00", true, false},
	}
	for _, tc := range cases {
		assert.Equal(t, yesNo(tc.before), renderDate(now, tc.value, `before="`+tc.operand+`"`), "%s before %s", tc.value, tc.operand)
		assert.Equal(t, yesNo(tc.after), renderDate(now, tc.value, `after="`+tc.operand+`"`), "%s after %s", tc.value, tc.operand)
	}
}

type datedEntity struct {
	Name      string
	CreatedAt time.Time
	StartDate *time.Time
}

func TestConditionalDateOnFields(t *testing.T) {
	berlin := mustZone(t, "Europe/Berlin")
	now := time.Date(2026, 12, 22, 0, 30, 0, 0, berlin)
	start := time.Date(2026, 12, 22, 18, 0, 0, 0, berlin)
	// Stored in UTC: still the 14th there, the 15th here.
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Entity: &datedEntity{Name: "x", CreatedAt: time.Date(2026, 12, 14, 23, 15, 0, 0, time.UTC), StartDate: &start}}
	for src, want := range map[string]string{
		// A calendar day, not the instant seven days ago.
		`[conditional field="CreatedAt" after="-7d"]new[else]old[/conditional]`:      "old",
		`[conditional field="CreatedAt" on="-7d"]week[else]other[/conditional]`:      "week",
		`[conditional field="CreatedAt" after="-8d"]new[else]old[/conditional]`:      "new",
		`[conditional field="StartDate" after="now"]ahead[else]past[/conditional]`:   "ahead",
		`[conditional field="StartDate" on="today"]today[else]other[/conditional]`:   "today",
		`[conditional field="Name" before="today"]before[else]no date[/conditional]`: "no date",
	} {
		assert.Equal(t, want, Process(WithRenderTime(context.Background(), now), src, ctx, nil, nil), src)
	}
	var unset MetaShortcodeContext
	unset.Entity = &datedEntity{}
	assert.Equal(t, "none", Process(context.Background(), `[conditional field="StartDate" before="today"]past[else]none[/conditional]`, unset, nil, nil))
}

// An aggregate over a time column is text on SQLite and a time.Time on
// Postgres.
func TestConditionalDateOnAggregates(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	for _, value := range []any{"2026-11-02 09:00:00+00:00", time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)} {
		exec := func(context.Context, string, QueryOptions) (*QueryResult, error) {
			return &QueryResult{Mode: "aggregated", Rows: []map[string]any{{"max_created": value}}}, nil
		}
		got := Process(WithRenderTime(context.Background(), now), `[conditional mrql="type = note MAX(created)" aggregate="max_created" before="-30d"]quiet[else]active[/conditional]`, MetaShortcodeContext{}, nil, exec)
		assert.Equal(t, "quiet", got, "%T", value)
	}
}

func TestConditionalDateCombination(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	ctx := MetaShortcodeContext{Meta: json.RawMessage(`{"due":"2026-12-22","end":"2027-02-01"}`)}
	for src, want := range map[string]string{
		`[conditional path="due" after="yesterday" before="+30d"]soon[/conditional]`:                              "soon",
		`[conditional path="end" after="yesterday" before="+30d"]soon[else]later[/conditional]`:                   "later",
		`[conditional path="end" before="today" after="+30d" combine="any"]outside[/conditional]`:                 "outside",
		`[conditional path="due" on="today" path2="end" before2="+30d"]both[else]no[/conditional]`:                "no",
		`[conditional path="due" on="today" path2="end" after2="+30d"]both[else]no[/conditional]`:                 "both",
		`[conditional path="due" before="today"]Overdue[elseif path="due" on="today"]Due today[/conditional]`:     "Due today",
		`[conditional path="missing" before="today"]Overdue[elseif path="missing" on="today"]Today[/conditional]`: "",
	} {
		assert.Equal(t, want, Process(WithRenderTime(context.Background(), now), src, ctx, nil, nil), src)
	}
}

// The page and the editor refuse the same operands.
func TestConditionalDateMistakes(t *testing.T) {
	cases := []struct{ attrs, want string }{
		{`before="7d"`, `before="7d" needs a sign: write -7d or +7d`},
		{`on="now"`, `on="now" is a moment`},
		{`on="2026-05-01T14:00"`, `on="2026-05-01T14:00" is a moment`},
		{`before="31.12.2026"`, `before="31.12.2026" is not a date`},
		{`after="2026-02-30"`, `after="2026-02-30" is not a date`},
		{`after="+6h"`, `after="+6h" is not a date`},
		{`after=""`, `after="" is not a date`},
		{`eq="x" path2="b" after2="later"`, `after="later" is not a date`},
	}
	ctx := MetaShortcodeContext{Meta: json.RawMessage(`{"a":"2026-01-01","b":"2026-01-01"}`)}
	for _, tc := range cases {
		opener := `[conditional path="a" ` + tc.attrs + `]x[else]y[/conditional]`
		guard := `[conditional path="a" not-empty="true"]x[elseif path="a" ` + tc.attrs + `]y[/conditional]`
		for _, src := range []string{opener, guard} {
			got := html.UnescapeString(Process(context.Background(), src, ctx, nil, nil))
			assert.Contains(t, got, tc.want, src)
			assert.True(t, strings.HasSuffix(got, "⚠ conditional</span>"), got)
			issue := findIssue(Lint(src, LintOptions{Known: KnownFromBuiltins()}), tc.want)
			if assert.NotNil(t, issue, src) {
				assert.Equal(t, SeverityError, issue.Severity)
				assert.Regexp(t, `^(before|after|on)2?=`, src[issue.Start:], src)
			}
		}
	}
}

func TestConditionalDateLintHints(t *testing.T) {
	cases := []struct{ src, want, severity string }{
		{`[conditional path="due" lt="2026-05-01"]x[/conditional]`, "lt compares numbers", SeverityWarning},
		{`[conditional path="a" eq="1" path2="due" gte2="-7d"]x[/conditional]`, "gte compares numbers", SeverityWarning},
		{`[conditional path="due" eq="today"]x[/conditional]`, `use on="today"`, SeverityInfo},
		{`[conditional path="a" eq="1"]x[elseif path="due" gt="today"]y[/conditional]`, "gt compares numbers", SeverityWarning},
	}
	for _, tc := range cases {
		issues := Lint(tc.src, LintOptions{Known: KnownFromBuiltins()})
		if assert.Len(t, issues, 1, tc.src) {
			assert.Contains(t, issues[0].Message, tc.want)
			assert.Equal(t, tc.severity, issues[0].Severity)
		}
	}
	for _, src := range []string{
		`[conditional path="due" before="today"]Overdue[elseif path="due" on="today"]Due today[/conditional]`,
		`[conditional path="due" after="yesterday" before="+30d"]x[/conditional]`,
		`[conditional field="CreatedAt" after="-7d"]New[/conditional]`,
		`[conditional path="a" gt="-7" lt="2026"]x[/conditional]`,
		`[conditional path="due" after="now" path2="end" before2="2026-05-01T14:00"]x[/conditional]`,
	} {
		assert.Empty(t, Lint(src, LintOptions{Known: KnownFromBuiltins()}), src)
	}
}

func TestUnreadableDateObserver(t *testing.T) {
	var seen []string
	reqCtx := WithUnreadableDateObserver(context.Background(), func(m string) { seen = append(seen, m) })
	ctx := MetaShortcodeContext{Meta: json.RawMessage(`{"due":"31.12.2026","n":1766397600,"ok":"2026-12-01","blank":""}`)}
	run := func(src string) string { seen = nil; return Process(reqCtx, src, ctx, nil, nil) }

	assert.Equal(t, "no", run(`[conditional path="due" before="today"]yes[else]no[/conditional]`))
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], `due is "31.12.2026", which is not a date`)
	run(`[conditional path="n" before="today"]x[/conditional]`)
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], `n is "1766397600"`)
	for _, quiet := range []string{
		`[conditional path="ok" before="today"]x[/conditional]`,
		`[conditional path="missing" before="today"]x[/conditional]`,
		`[conditional path="blank" before="today"]x[/conditional]`,
		`[conditional path="due" eq="31.12.2026"]x[/conditional]`,
	} {
		run(quiet)
		assert.Empty(t, seen, quiet)
	}
}
