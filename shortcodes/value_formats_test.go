package shortcodes

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"mahresources/models/types"

	"github.com/stretchr/testify/assert"
)

var testNow = time.Date(2026, 2, 27, 12, 0, 0, 0, time.UTC)

// metaInline renders [meta path="v" inline="true" <attrs>] against {"v": value}
// at testNow.
func metaInline(t *testing.T, value any, attrs string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"v": value})
	if err != nil {
		t.Fatal(err)
	}
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: raw}
	return Process(WithRenderTime(context.Background(), testNow), `[meta path="v" inline="true" raw="true" `+attrs+`]`, ctx, nil, nil)
}

func TestValueFormatsThroughMetaInline(t *testing.T) {
	cases := []struct {
		name  string
		value any
		attrs string
		want  string
	}{
		// unix
		{"unix seconds", 1733493780, `format="unix"`, "2024-12-06 14:03"},
		{"unix string", "1733493780", `format="unix"`, "2024-12-06 14:03"},
		{"unix ms", 1733493780000, `format="unix" unit="ms"`, "2024-12-06 14:03"},
		{"unix tz", 1733493780, `format="unix" tz="Europe/Berlin"`, "2024-12-06 15:03"},
		{"unix layout", 1733493780, `format="unix" layout="Jan 2, 2006"`, "Dec 6, 2024"},
		{"unix out of range", 1e15, `format="unix"`, "1000000000000000"},
		{"unix not a number", "soon", `format="unix"`, "soon"},
		{"date with unit", 1733493780, `format="date" unit="s"`, "2024-12-06"},
		{"date number without unit unchanged", 1733493780, `format="date"`, "1733493780"},
		{"datetime tz on string", "2024-12-06T14:03:00Z", `format="datetime" tz="America/New_York"`, "2024-12-06 09:03"},
		{"unknown tz ignored", "2024-12-06T14:03:00Z", `format="datetime" tz="Mars/Base"`, "2024-12-06 14:03"},
		// relative
		{"relative past", "2026-02-24T12:00:00Z", `format="relative"`, "3 days ago"},
		{"relative future", "2026-02-27T14:00:00Z", `format="relative"`, "in 2 hours"},
		{"relative just now", "2026-02-27T11:59:30Z", `format="relative"`, "just now"},
		{"relative precision 2", "2026-02-23T08:00:00Z", `format="relative" precision="2"`, "4 days 4 hours ago"},
		{"relative epoch", 1772193600, `format="relative"`, "just now"},
		{"relative 44s", "2026-02-27T11:59:16Z", `format="relative"`, "just now"},
		{"relative 44.2s", "2026-02-27T11:59:15.8Z", `format="relative"`, "just now"},
		{"relative 89.2s", "2026-02-27T11:58:30.8Z", `format="relative"`, "1 minute ago"},
		{"relative 90s", "2026-02-27T11:58:30Z", `format="relative"`, "2 minutes ago"},
		{"relative hour carry", "2026-02-27T11:00:20Z", `format="relative"`, "1 hour ago"},
		{"relative 45s", "2026-02-27T11:59:15Z", `format="relative"`, "1 minute ago"},
		{"relative far future", "9999-01-01T00:00:00Z", `format="relative"`, "in 7978 years"},
		// age
		{"age before birthday", "1990-02-28", `format="age"`, "35"},
		{"age on birthday", "1990-02-27", `format="age"`, "36"},
		{"age leap birthday common year", "2000-02-29", `format="age"`, "25"},
		{"age future", "2030-01-01", `format="age"`, "2030-01-01"},
		{"age date-only ignores tz", "1990-02-28", `format="age" tz="America/New_York"`, "35"},
		{"age instant in tz", "1990-02-28T02:00:00Z", `format="age" tz="America/New_York"`, "36"},
		// duration
		{"duration short", 5400, `format="duration"`, "1h 30m"},
		{"duration long", 5400, `format="duration" style="long"`, "1 hour, 30 minutes"},
		{"duration clock", 5400, `format="duration" style="clock"`, "1:30:00"},
		{"duration clock under hour", 95, `format="duration" style="clock"`, "1:35"},
		{"duration ms", 450, `format="duration" unit="ms"`, "450ms"},
		{"duration negative", -90, `format="duration"`, "-1m 30s"},
		{"duration round carry", 3599.6, `format="duration" precision="1"`, "1h"},
		{"duration rounds once", 89.5, `format="duration" precision="1"`, "1m"},
		{"duration clock 499.6ms", 499.6, `format="duration" unit="ms" style="clock"`, "0:00"},
		{"duration clock -499.6ms", -499.6, `format="duration" unit="ms" style="clock"`, "0:00"},
		{"duration subsecond carry", 999.6, `format="duration" unit="ms"`, "1s"},
		{"duration range limit", 9e15, `format="duration" unit="ms" precision="1"`, "104166667d"},
		{"duration past range", 9.1e15, `format="duration" unit="ms"`, "9100000000000000"},
		{"duration carry precision 2", 86399.9, `format="duration"`, "1d"},
		{"duration precision 3", 93784, `format="duration" precision="3"`, "1d 2h 3m"},
		{"duration minutes unit", 90, `format="duration" unit="min"`, "1h 30m"},
		{"duration zero", 0, `format="duration"`, "0ms"},
		// numbers
		{"grouped", 1234567.891, `format="grouped"`, "1,234,567.891"},
		{"grouped european", 1234567.891, `format="grouped" decimals="2" thousands="." point=","`, "1.234.567,89"},
		{"grouped none", 1234567, `format="grouped" thousands="none"`, "1234567"},
		{"grouped numeric string", "1200", `format="grouped"`, "1,200"},
		{"grouped not a number", "abc", `format="grouped"`, "abc"},
		{"percent", 0.256, `format="percent"`, "25.6%"},
		{"percent decimals", 0.256, `format="percent" decimals="0"`, "26%"},
		{"currency default", 1234.5, `format="currency"`, "$1,234.50"},
		{"currency eur", 1234.5, `format="currency" code="EUR"`, "€1,234.50"},
		{"currency jpy", 1234.5, `format="currency" code="JPY"`, "¥1,235"},
		{"currency unknown", 1234.5, `format="currency" code="XYZ"`, "XYZ 1,234.50"},
		{"currency negative", -5, `format="currency"`, "-$5.00"},
		{"currency after", 1234.5, `format="currency" code="EUR" position="after" thousands="." point=","`, "1.234,50 €"},
		{"currency symbol", 3, `format="currency" symbol="Fr. "`, "Fr. 3.00"},
		{"currency rounds to zero has no sign", -0.001, `format="currency"`, "$0.00"},
		{"compact small", 999, `format="compact"`, "999"},
		{"compact K", 1234, `format="compact"`, "1.2K"},
		{"compact M", 1250000, `format="compact"`, "1.3M"},
		{"compact carry", 999950, `format="compact"`, "1M"},
		{"compact negative B", -4.5e9, `format="compact"`, "-4.5B"},
		{"compact T", 2e15, `format="compact"`, "2000T"},
		{"compact decimals 0", 1500, `format="compact" decimals="0"`, "2K"},
		{"ordinal 1", 1, `format="ordinal"`, "1st"},
		{"ordinal 2", 2, `format="ordinal"`, "2nd"},
		{"ordinal 3", 23, `format="ordinal"`, "23rd"},
		{"ordinal 11", 11, `format="ordinal"`, "11th"},
		{"ordinal 112", 112, `format="ordinal"`, "112th"},
		{"ordinal negative", -1, `format="ordinal"`, "-1st"},
		{"ordinal fraction", 1.5, `format="ordinal"`, "1.5"},
		{"ordinal whole string", "1.000", `format="ordinal"`, "1st"},
		{"currency empty symbol", 5, `format="currency" symbol=""`, "5.00"},
		{"currency three minor units", 1.2345, `format="currency" code="KWD"`, "KWD 1.235"},
		{"number", 1234567.891, `format="number" decimals="2"`, "1234567.89"},
		{"number auto", 0.1 + 0.2, `format="number"`, "0.3"},
		{"number exact big string", "12345678901234567890", `format="grouped"`, "12,345,678,901,234,567,890"},
		{"number negative zero", "-0", `format="number"`, "0"},
		{"number exponent string", "1e3", `format="grouped"`, "1,000"},
		{"number too big", 1e22, `format="grouped"`, "1e+22"},
		{"number 21 digits", "999999999999999999999", `format="grouped"`, "999,999,999,999,999,999,999"},
		{"number 22 digits", "1000000000000000000000", `format="grouped"`, "1000000000000000000000"},
		{"number big exponent", "1e31", `format="grouped"`, "1e31"},
		{"number small exponent", "1.5e-3", `format="number"`, "0.0015"},
		{"number exponent exact", "12345678901234567e3", `format="grouped"`, "12,345,678,901,234,567,000"},
		{"pad", 7, `format="pad" width="3"`, "007"},
		{"pad default width", 7, `format="pad"`, "07"},
		{"pad negative", -7, `format="pad" width="3"`, "-007"},
		{"pad wider", 12345, `format="pad" width="3"`, "12345"},
		{"pad fraction", 1.5, `format="pad"`, "1.5"},
		{"plural one", 1, `format="plural" one="photo"`, "1 photo"},
		{"plural many", 3, `format="plural" one="photo"`, "3 photos"},
		{"plural other", 2, `format="plural" one="child" other="children"`, "2 children"},
		{"plural zero text", 0, `format="plural" one="photo" zero="No photos"`, "No photos"},
		{"plural zero default", 0, `format="plural" one="photo"`, "0 photos"},
		{"plural grouped count", 1200, `format="plural" one="view"`, "1,200 views"},
		{"filesize", 2048, `format="filesize"`, "2.0 KB"},
		// booleans and text
		{"yesno true", true, `format="yesno"`, "Yes"},
		{"yesno false labels", false, `format="yesno" yes="Done" no="Open"`, "Open"},
		{"yesno string", "TRUE", `format="yesno"`, "Yes"},
		{"yesno other", "maybe", `format="yesno"`, "maybe"},
		{"upper", "ada é", `format="upper"`, "ADA É"},
		{"lower", "ADA", `format="lower"`, "ada"},
		{"title", "ada mcDonald  lovelace", `format="title"`, "Ada McDonald  Lovelace"},
		{"truncate word", "The quick brown fox jumps over", `format="truncate" length="20"`, "The quick brown fox…"},
		{"truncate short unchanged", "short", `format="truncate" length="20"`, "short"},
		{"truncate exact", "abcde", `format="truncate" length="5"`, "abcde"},
		{"truncate mid word", "Supercalifragilistic", `format="truncate" length="5"`, "Super…"},
		{"truncate empty ellipsis", "hello world again", `format="truncate" length="12" ellipsis=""`, "hello world"},
		{"truncate punctuation trimmed", "one, two, three", `format="truncate" length="9"`, "one, two…"},
		{"initials", "Ada King Lovelace", `format="initials"`, "AL"},
		{"initials max 3", "Ada King Lovelace", `format="initials" max="3"`, "AKL"},
		{"initials one word", "ada", `format="initials"`, "A"},
		{"initials max 1", "Ada King Lovelace", `format="initials" max="1"`, "A"},
		{"truncate combining mark", "cafe\u0301 au lait", `format="truncate" length="4"`, "caf…"},
		{"truncate zwj emoji", "ab👩\u200d💻cd", `format="truncate" length="3"`, "ab…"},
		{"placeholder untouched", "⟦r1·text 1 · 1 line · ~10 chars⟧", `format="upper"`, "⟦r1·text 1 · 1 line · ~10 chars⟧"},
		{"list nulls skipped", []any{"a", nil, "b"}, `format="list"`, "a, b"},
		{"list nested renders empty", []any{"a", []any{"b"}}, `format="list"`, ""},
		{"initials skips non letters", "🙂 ada 42 lovelace", `format="initials"`, "AL"},
		{"host", "https://www.example.com:8080/a?b", `format="host"`, "example.com"},
		{"host keep www", "https://www.example.com/", `format="host" www="keep"`, "www.example.com"},
		{"host no scheme", "example.com/a", `format="host"`, "example.com/a"},
		{"host javascript", "javascript:alert(1)", `format="host"`, "javascript:alert(1)"},
		{"list", []any{"a", "b", "c"}, `format="list"`, "a, b, c"},
		{"list last", []any{"a", "b", "c"}, `format="list" last=" and "`, "a, b and c"},
		{"list max", []any{"a", "b", "c", "d", "e"}, `format="list" max="3" last=" and "`, "a, b, c and 2 more"},
		{"list at max", []any{"a", "b"}, `format="list" max="2" last=" and "`, "a and b"},
		{"list numbers", []any{1, 2.5}, `format="list" sep=" / "`, "1 / 2.5"},
		{"list not an array", "a", `format="list"`, "a"},
		{"list empty", []any{}, `format="list"`, ""},
		{"list long element renders empty", []any{strings.Repeat("x", 1025)}, `format="list"`, ""},
		{"list null tail", []any{"a", nil, nil, "b", nil}, `format="list" max="1"`, "a, 1 more"},
		// unknown format: unchanged
		{"unknown", 5, `format="bogus"`, "5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, metaInline(t, tc.value, tc.attrs))
		})
	}
}

type formatEntity struct {
	Name      string
	Size      int64
	Count     int
	Done      bool
	CreatedAt time.Time
	Tags      []string
	Ratio     *float64
}

func TestValueFormatsThroughProperty(t *testing.T) {
	ratio := 0.5
	e := formatEntity{Name: "ada lovelace", Size: 1234567, Count: 3, Done: true,
		CreatedAt: time.Date(2026, 2, 26, 12, 0, 0, 0, time.UTC), Tags: []string{"x", "y", "z"}, Ratio: &ratio}
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: e}
	cases := map[string]string{
		`[property path="Name" format="title"]`:                            "Ada Lovelace",
		`[property path="Name" format="initials"]`:                         "AL",
		`[property path="Size" format="compact"]`:                          "1.2M",
		`[property path="Count" format="ordinal"]`:                         "3rd",
		`[property path="Done" format="yesno"]`:                            "Yes",
		`[property path="CreatedAt" format="relative"]`:                    "1 day ago",
		`[property path="CreatedAt" format="datetime" tz="Asia/Tokyo"]`:    "2026-02-26 21:00",
		`[property path="Tags" format="list" last=" and "]`:                "x, y and z",
		`[property path="Ratio" format="percent"]`:                         "50%",
		`[property path="Size" format="currency" code="EUR" decimals="0"]`: "€1,234,567",
		// Unchanged: no format, and a time format on a string field.
		`[property path="Size"]`:                     "1234567",
		`[property path="Name" format="date"]`:       "ada lovelace",
		`[property path="Name" format="grouped"]`:    "ada lovelace",
		`[property path="CreatedAt" format="upper"]`: "2026-02-26T12:00:00Z",
	}
	for src, want := range cases {
		assert.Equal(t, want, Process(WithRenderTime(context.Background(), testNow), src, ctx, nil, nil), src)
	}
}

func TestValueFormatOutputIsEscaped(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"v": 3, "s": "<b>x</b>"})
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: raw}
	got := Process(context.Background(), `[meta path="v" inline="true" format="plural" one="<img>"] [meta path="s" inline="true" format="upper"]`, ctx, nil, nil)
	assert.Equal(t, "3 &lt;img&gt;s &lt;B&gt;X&lt;/B&gt;", got)
}

func TestValueFormatsThroughItemAndMRQLValue(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"rows": []any{map[string]any{"n": 1500}, map[string]any{"n": 2}}})
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: raw}
	got := Process(context.Background(), `[each path="rows"][item path="n" format="ordinal"] [/each]`, ctx, nil, nil)
	assert.Equal(t, "1500th 2nd ", got)

	exec := func(context.Context, string, QueryOptions) (*QueryResult, error) {
		return &QueryResult{EntityType: "resource", Items: make([]QueryResultItem, 12345)}, nil
	}
	got = Process(context.Background(), `[mrql query="type = resource" value="count" format="compact"]`, ctx, nil, exec)
	assert.Equal(t, "12.3K", got)
}

func TestValueFormatScalarObserver(t *testing.T) {
	var seen []string
	reqCtx := WithScalarFormatObserver(context.Background(), func(s string) { seen = append(seen, s) })
	raw, _ := json.Marshal(map[string]any{"n": 1234.5, "s": "ada"})
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: raw}
	Process(reqCtx, `[meta path="n" inline="true" format="currency"] [meta path="s" inline="true" format="upper"]`, ctx, nil, nil)
	assert.Equal(t, []string{"$1,234.50"}, seen)
}

func TestValueFormatTableCoversTwenty(t *testing.T) {
	added := 0
	for _, f := range valueFormats {
		if isNewValueFormat(f.Name) {
			added++
		}
		for _, a := range f.Attrs {
			_, ok := valueFormatAttrs[a]
			assert.True(t, ok, "format %s names unknown attribute %s", f.Name, a)
		}
	}
	assert.Equal(t, 20, added)
}

func TestItemIndexTakesAFormat(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"rows": []any{"a", "b", "c"}})
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: raw}
	got := Process(context.Background(), `[each path="rows"][item index="true" format="ordinal"] [/each]`, ctx, nil, nil)
	assert.Equal(t, "1st 2nd 3rd ", got)
	got = Process(context.Background(), `[each path="rows"][item index="true"] [/each]`, ctx, nil, nil)
	assert.Equal(t, "1 2 3 ", got)
}

type urlEntity struct {
	URL *types.URL
}

func TestHostOnURLField(t *testing.T) {
	u, _ := url.Parse("https://www.Example.com:8443/a?b=c")
	link := types.URL(*u)
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: urlEntity{URL: &link}}
	assert.Equal(t, "example.com", Process(context.Background(), `[property path="URL" format="host"]`, ctx, nil, nil))
	assert.Equal(t, "https://www.Example.com:8443/a?b=c", Process(context.Background(), `[property path="URL" raw="true"]`, ctx, nil, nil))
}
