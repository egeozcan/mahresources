package application_context

import (
	"fmt"
	"html"
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testSummaryNames = AppSummaryNames{
	Groups:    map[uint]string{42: "Party 2027"},
	NoteTypes: map[uint]string{7: "RSVP"},
	Tags:      map[uint]string{3: "guests", 9: "party"},
}

func TestSummarizeAppGrant_CollectionExample(t *testing.T) {
	g := baseCollection(t)
	s := SummarizeAppGrant(g, testSummaryNames)
	text := s.Text()
	for _, want := range []string{
		"Party RSVPs", "list", "create", "Party 2027", "RSVP", "guests", "party",
		"name", "email", "going", "guests", "notes", "done",
		"private", "required", "up to 80 characters", "yes, no, maybe", "searchable",
		"integer", "0 to 10", "listScope: own", "editScope: own", "500",
	} {
		assert.Contains(t, text, want)
	}
	assert.NotContains(t, text, "Anyone with the link", "own scopes are not the dangerous wording")
	assert.True(t, utf8.RuneCountInString(s.FirstLine()) <= 120)
}

func TestSummarizeAppGrant_WideScopesAreBold(t *testing.T) {
	g := baseCollection(t)
	g.Collection.ListScope = AppScopeAll
	g.Collection.EditScope = AppScopeAll
	g.Collection.Permissions = []string{"list", "create", "update", "delete"}
	s := SummarizeAppGrant(g, testSummaryNames)
	var strong []string
	for _, l := range s.Lines {
		if l.Strong {
			strong = append(strong, l.Text)
		}
	}
	joined := strings.Join(strong, "\n")
	assert.Contains(t, joined, "Anyone with the link can change or delete any entry.")
	assert.Contains(t, joined, "Everyone with the link sees every entry's")
	assert.Contains(t, joined, "name, going, guests, notes, done", "the non-private fields, in declaration order")
	assert.NotContains(t, joined, "email", "a private field is never listed as visible")
	assert.Contains(t, string(s.HTML()), "<strong>Anyone with the link can change or delete any entry.</strong>")
}

func TestSummarizeAppGrant_QueryExample(t *testing.T) {
	g := baseQuery(t)
	s := SummarizeAppGrant(g, testSummaryNames)
	text := s.Text()
	assert.Contains(t, text, "Open tasks")
	assert.Contains(t, text, g.Query.MRQL, "the MRQL is shown verbatim")
	assert.Contains(t, text, "up to 50 per page, 2,500 in total")
	assert.Contains(t, text, "Party 2027")
	assert.Contains(t, text, "q (string, up to 50 characters")
	assert.Contains(t, text, "id, name, created, tags, meta.priority")
	assert.Contains(t, text, "Visitors see whatever matches this query at the time they look.")
	assert.NotContains(t, text, "whole system")
}

func TestSummarizeAppGrant_QueryEverythingIsBold(t *testing.T) {
	g := baseQuery(t)
	g.Query.ScopeGroupID, g.Query.Scope = 0, AppScopeEverything
	s := SummarizeAppGrant(g, testSummaryNames)
	found := false
	for _, l := range s.Lines {
		if l.Strong && l.Text == "Can read anything in the whole system that matches this query" {
			found = true
		}
	}
	assert.True(t, found, "%v", s.Lines)
	assert.Contains(t, string(s.HTML()), "<strong>Can read anything in the whole system that matches this query</strong>")
}

func TestSummarizeAppGrant_TotalAndLimitFigures(t *testing.T) {
	g := baseQuery(t)
	g.Query.Limit = 200
	g.Query.Total = true
	text := SummarizeAppGrant(g, testSummaryNames).Text()
	assert.Contains(t, text, "up to 200 per page, 10,000 in total")
	assert.Contains(t, text, "total number of matches")
	g.Query.Limit = 1
	assert.Contains(t, SummarizeAppGrant(g, testSummaryNames).Text(), "up to 1 per page, 50 in total")
}

func TestSummarizeAppGrant_UnknownNamesFallBackToIds(t *testing.T) {
	g := baseCollection(t)
	text := SummarizeAppGrant(g, AppSummaryNames{}).Text()
	assert.Contains(t, text, "group 42")
	assert.Contains(t, text, "note type 7")
	assert.Contains(t, text, "tag 3")
}

func TestSummarizeAppGrant_FirstLineIsCapped(t *testing.T) {
	g := baseCollection(t)
	g.Label = strings.Repeat("Long label ", 30)
	first := SummarizeAppGrant(g, testSummaryNames).FirstLine()
	assert.LessOrEqual(t, utf8.RuneCountInString(first), 120)
	assert.True(t, strings.HasSuffix(first, "…"))
	// Nothing is lost: the full label is on a later line.
	assert.Contains(t, SummarizeAppGrant(g, testSummaryNames).Text(), g.Label)
}

func TestSummarizeAppGrant_EscapesAndKeepsLinesSingle(t *testing.T) {
	g := baseCollection(t)
	g.Label = "<script>alert(1)</script>\nsecond line"
	g.Collection.Fields[0].Name = "<b>name</b>"
	g.Collection.TitleField = "<b>name</b>"
	s := SummarizeAppGrant(g, AppSummaryNames{Groups: map[uint]string{42: "<img src=x onerror=1>"}})
	for _, l := range s.Lines {
		assert.NotContains(t, l.Text, "\n", "a value cannot start a new summary line")
	}
	out := string(s.HTML())
	assert.NotContains(t, out, "<script")
	assert.NotContains(t, out, "<img")
	assert.NotContains(t, out, "<b>")
	assert.Contains(t, out, html.EscapeString("<script>alert(1)</script>"))

	q := baseQuery(t)
	q.Query.MRQL = "type = note AND name ~ \"<script>\"\nORDER BY created"
	qs := SummarizeAppGrant(q, testSummaryNames)
	assert.Contains(t, qs.Text(), q.Query.MRQL, "plain text keeps the MRQL exactly")
	assert.NotContains(t, string(qs.HTML()), "<script>")
	assert.Contains(t, string(qs.HTML()), html.EscapeString(q.Query.MRQL))
}

// Property: every value that affects exposure appears in the summary.
func TestSummarizeAppGrant_PropertyEveryExposureValueAppears(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	words := []string{"alpha", "Müller", "東京", "a<b", "x&y", "q\"uote", "it's", "100%", "[mrql]", "{{x}}"}
	word := func() string { return words[r.Intn(len(words))] + fmt.Sprint(r.Intn(1000)) }

	for i := 0; i < 400; i++ {
		names := AppSummaryNames{
			Groups:    map[uint]string{42: word()},
			NoteTypes: map[uint]string{7: word()},
			Tags:      map[uint]string{3: word(), 9: word()},
		}
		if r.Intn(2) == 0 {
			g := randomCollection(t, r)
			g.Label = word()
			g.Collection.GroupID, g.Collection.NoteTypeID, g.Collection.Tags = 42, 7, []uint{3, 9}
			for j := range g.Collection.Fields {
				g.Collection.Fields[j].Name = fmt.Sprintf("%s_%d", word(), j)
				if g.Collection.Fields[j].Type == AppFieldEnum {
					g.Collection.Fields[j].Options = []string{word(), word()}
				}
			}
			g.Collection.TitleField = g.Collection.Fields[0].Name
			text := SummarizeAppGrant(g, names).Text()
			c := g.Collection
			must := []string{g.Label, names.Groups[42], names.NoteTypes[7], names.Tags[3], names.Tags[9],
				"listScope: " + c.ListScope, "editScope: " + c.EditScope, formatThousands(c.MaxEntries)}
			for _, p := range c.Permissions {
				must = append(must, p)
			}
			for _, f := range c.Fields {
				must = append(must, f.Name, f.Type)
				if f.Required {
					must = append(must, "required")
				}
				if f.Private {
					must = append(must, "private")
				}
				if f.Searchable {
					must = append(must, "searchable")
				}
				if f.MaxLength != nil {
					must = append(must, fmt.Sprintf("up to %d characters", *f.MaxLength))
				}
				if f.Min != nil {
					must = append(must, fmt.Sprintf("%v", *f.Min))
				}
				if f.Max != nil {
					must = append(must, fmt.Sprintf("%v", *f.Max))
				}
				if f.Integer {
					must = append(must, "integer")
				}
				if f.Format != "" {
					must = append(must, f.Format)
				}
				must = append(must, f.Options...)
			}
			for _, m := range must {
				if !strings.Contains(text, m) {
					t.Fatalf("collection summary lacks %q:\n%s\nconfig: %+v", m, text, *c)
				}
			}
			continue
		}
		g := randomQuery(t, r)
		g.Label = word()
		g.Query.MRQL = "type = note AND name ~ \"" + word() + "\" ORDER BY created DESC"
		g.Query.Fields = []string{"id", "name", "meta." + word()[:3]}
		g.Query.Params = []AppQueryParam{
			{Name: "p" + fmt.Sprint(r.Intn(9)), Type: AppFieldString, MaxLength: intp2(1 + r.Intn(300)), Default: word()},
			{Name: "n" + fmt.Sprint(r.Intn(9)), Type: AppFieldNumber, Min: floatp2(1), Max: floatp2(9), Default: 2.0},
			{Name: "e" + fmt.Sprint(r.Intn(9)), Type: AppFieldEnum, Options: []string{word(), word()}, Default: "x"},
		}
		if r.Intn(4) == 0 {
			g.Query.ScopeGroupID, g.Query.Scope = 0, AppScopeEverything
		}
		text := SummarizeAppGrant(g, names).Text()
		q := g.Query
		must := []string{g.Label, q.MRQL, fmt.Sprintf("up to %d per page", q.Limit), formatThousands(q.Limit * AppMaxQueryPages)}
		must = append(must, q.Fields...)
		if q.Scope == AppScopeEverything {
			must = append(must, "Can read anything in the whole system that matches this query")
		} else {
			must = append(must, names.Groups[42])
		}
		for _, p := range q.Params {
			must = append(must, p.Name, p.Type)
			must = append(must, p.Options...)
		}
		if q.Total {
			must = append(must, "total number of matches")
		}
		for _, m := range must {
			if !strings.Contains(text, m) {
				t.Fatalf("query summary lacks %q:\n%s\nconfig: %+v", m, text, *q)
			}
		}
	}
}

func TestFormatThousands(t *testing.T) {
	for in, want := range map[int]string{0: "0", 7: "7", 999: "999", 1000: "1,000", 2500: "2,500", 10000: "10,000", 1234567: "1,234,567"} {
		assert.Equal(t, want, formatThousands(in), fmt.Sprint(in))
	}
	require.Equal(t, "10,000", formatThousands(200*AppMaxQueryPages))
}

// The headline is what a client truncates and what the MCP confirmation leads
// with, so the system's own facts come first and the agent-authored label last: a
// long label can lose its tail, never the permissions.
func TestSummarizeAppGrant_LongLabelNeverHidesThePermissions(t *testing.T) {
	label := strings.Repeat("x", 190)

	c := baseCollection(t)
	c.Label = label
	c.Collection.Permissions = []string{"list", "create", "update", "delete"}
	first := SummarizeAppGrant(c, testSummaryNames).FirstLine()
	assert.LessOrEqual(t, utf8.RuneCountInString(first), 120)
	assert.True(t, strings.HasPrefix(first, "Visitors can list, create, update and delete entries: "), first)

	q := baseQuery(t)
	q.Label = label
	first = SummarizeAppGrant(q, testSummaryNames).FirstLine()
	assert.LessOrEqual(t, utf8.RuneCountInString(first), 120)
	assert.True(t, strings.HasPrefix(first, "Visitors can run a fixed query: "), first)
	// The fields the query reads moved to a line of their own.
	assert.Contains(t, SummarizeAppGrant(q, testSummaryNames).Text(), "Visitors read: id, name, created, tags, meta.priority")
}

// A grant wider than a visitor's own data says so in the headline, before the
// label, so the one line a client shows (and the cut at 120 characters) never
// hides it.
func TestSummarizeAppGrant_HeadlineCarriesTheWideScopeFacts(t *testing.T) {
	label := strings.Repeat("x", 190)

	c := baseCollection(t)
	c.Label = label
	c.Collection.Permissions = []string{"list", "create", "update", "delete"}
	c.Collection.ListScope, c.Collection.EditScope = AppScopeAll, AppScopeAll
	first := SummarizeAppGrant(c, testSummaryNames).FirstLine()
	assert.LessOrEqual(t, utf8.RuneCountInString(first), 120)
	assert.Contains(t, first, "everyone sees every entry")
	assert.Contains(t, first, "anyone can edit any entry")
	assert.True(t, strings.HasPrefix(first, "Visitors can list, create, update and delete entries ("), first)

	c.Collection.Permissions = []string{"list", "create"}
	first = SummarizeAppGrant(c, testSummaryNames).FirstLine()
	assert.Contains(t, first, "everyone sees every entry")
	assert.NotContains(t, first, "anyone can edit", "no update or delete is granted, so editScope exposes nothing")

	c.Collection.ListScope, c.Collection.EditScope = AppScopeOwn, AppScopeOwn
	assert.NotContains(t, SummarizeAppGrant(c, testSummaryNames).FirstLine(), "everyone sees")

	q := baseQuery(t)
	q.Label = label
	q.Query.Scope, q.Query.ScopeGroupID = AppScopeEverything, 0
	first = SummarizeAppGrant(q, testSummaryNames).FirstLine()
	assert.True(t, strings.HasPrefix(first, "Visitors can run a fixed query over the whole system: "), first)
	assert.True(t, SummarizeAppGrant(q, testSummaryNames).Lines[0].Strong)
}

// The brief is the one line the MCP confirmation shows for a grant. It names the
// target group and the fields before the agent-authored label, whatever the
// label's length, and stays within AppSummaryBriefMax.
func TestSummarizeAppGrant_BriefNamesTargetAndFieldsBeforeTheLabel(t *testing.T) {
	g := baseCollection(t)
	g.Label = strings.Repeat("a very long label ", 40)
	b := SummarizeAppGrant(g, testSummaryNames).Brief
	assert.LessOrEqual(t, utf8.RuneCountInString(b), AppSummaryBriefMax)
	assert.Contains(t, b, "Party 2027")
	for _, f := range []string{"name", "email (private)", "going"} {
		assert.Contains(t, b, f)
	}
	assert.Less(t, strings.Index(b, "Party 2027"), strings.Index(b, "a very long label"))

	// Many long field names collapse to a count, and the group is still there.
	for i := 0; i < 20; i++ {
		g.Collection.Fields = append(g.Collection.Fields, AppField{Name: fmt.Sprintf("extra_field_with_a_long_name_%02d", i), Type: AppFieldString})
	}
	b = SummarizeAppGrant(g, testSummaryNames).Brief
	assert.LessOrEqual(t, utf8.RuneCountInString(b), AppSummaryBriefMax)
	assert.Contains(t, b, "Party 2027")
	assert.Regexp(t, `\+\d+ more`, b)

	q := baseQuery(t)
	q.Label = strings.Repeat("q label ", 80)
	qb := SummarizeAppGrant(q, testSummaryNames).Brief
	assert.LessOrEqual(t, utf8.RuneCountInString(qb), AppSummaryBriefMax)
	assert.Contains(t, qb, "reads")
	for _, f := range q.Query.Fields[:1] {
		assert.Contains(t, qb, f)
	}
	assert.Contains(t, qb, "group")
}

func TestSummarizeAppGrant_BriefKeepsWideScopeWording(t *testing.T) {
	g := baseCollection(t)
	g.Collection.ListScope, g.Collection.EditScope = AppScopeAll, AppScopeAll
	g.Collection.Permissions = []string{"list", "create", "update", "delete"}
	b := SummarizeAppGrant(g, testSummaryNames).Brief
	assert.Contains(t, b, "everyone sees every entry")
	assert.Contains(t, b, "anyone can edit any entry")
	q := baseQuery(t)
	q.Query.Scope, q.Query.ScopeGroupID = AppScopeEverything, 0
	assert.Contains(t, SummarizeAppGrant(q, testSummaryNames).Brief, "whole system")
}

// Two groups can share a name, so every summary form names the target group by
// id as well: brief, detail lines and the query's scope line.
func TestSummarizeAppGrant_SameNamedGroupsAreToldApartById(t *testing.T) {
	names := AppSummaryNames{Groups: map[uint]string{12: "Inbox", 13: "Inbox"}}

	c12 := baseCollection(t)
	c12.Collection.GroupID = 12
	c13 := baseCollection(t)
	c13.Collection.GroupID = 13
	s12, s13 := SummarizeAppGrant(c12, names), SummarizeAppGrant(c13, names)
	assert.NotEqual(t, s12.Brief, s13.Brief)
	assert.Contains(t, s12.Brief, "group “Inbox” (#12)")
	assert.Contains(t, s13.Brief, "group “Inbox” (#13)")
	assert.Contains(t, s12.Text(), "Entries are saved as notes in group “Inbox” (#12)")

	// A long name is cut, never the id after it.
	long := AppSummaryNames{Groups: map[uint]string{12: strings.Repeat("Long name ", 20)}}
	assert.Contains(t, SummarizeAppGrant(c12, long).Brief, "(#12)")

	q12 := baseQuery(t)
	q12.Query.ScopeGroupID = 12
	q13 := baseQuery(t)
	q13.Query.ScopeGroupID = 13
	sq12, sq13 := SummarizeAppGrant(q12, names), SummarizeAppGrant(q13, names)
	assert.Contains(t, sq12.Brief, "group “Inbox” (#12)")
	assert.Contains(t, sq13.Brief, "group “Inbox” (#13)")
	assert.Contains(t, sq12.Text(), "inside group “Inbox” (#12) and its subgroups")
	assert.Contains(t, SummarizeAppGrant(q12, long).Brief, "(#12)")
}

// A name someone created (a group, tag or note type) or an MRQL stored before the
// validator refused hidden characters must not reorder or hide what the approver
// reads: control and format characters show as ⟨U+XXXX⟩.
func TestSummarizeAppGrant_EscapesHiddenCharacters(t *testing.T) {
	g := baseCollection(t)
	s := SummarizeAppGrant(g, AppSummaryNames{Groups: map[uint]string{42: "In‮box​"}, NoteTypes: map[uint]string{7: "T\x1b[2Jype"}})
	text := s.Text()
	assert.Contains(t, text, "In⟨U+202E⟩box⟨U+200B⟩")
	assert.Contains(t, text, "T⟨U+001B⟩[2Jype")
	for _, bad := range []string{"‮", "​", "\x1b"} {
		assert.NotContains(t, text, bad)
	}

	q := baseQuery(t)
	q.Query.MRQL = "type = note\n\tAND name ~ \"a‮b\r\x1b\""
	qs := SummarizeAppGrant(q, testSummaryNames)
	assert.Contains(t, qs.MRQL, "type = note\n\tAND name ~ \"a⟨U+202E⟩b⟨U+000D⟩⟨U+001B⟩\"", "newlines and tabs stay, the rest is escaped")
}

func TestEscapeDisplay(t *testing.T) {
	assert.Equal(t, "a b", EscapeDisplay("a\nb", false))
	assert.Equal(t, "a\nb\tc", EscapeDisplay("a\nb\tc", true))
	assert.Equal(t, "x⟨U+2067⟩y⟨U+FEFF⟩", EscapeDisplay("x\u2067y"+string(rune(0xFEFF)), false))
	assert.Equal(t, "plain ünïcode 日本", EscapeDisplay("plain ünïcode 日本", false))
}

// A query over the group of a collection grant whose listScope is own shows
// every visitor everyone's entries: the summary says so in bold, in the
// headline and in the brief a confirmation shows (finding 3).
func TestSummarizeAppGrant_QueryReachingAnOwnScopedGroupSaysSo(t *testing.T) {
	q := baseQuery(t)
	names := AppSummaryNames{
		Groups:   map[uint]string{42: "Party 2027"},
		OwnReach: map[uint][]AppOwnReach{q.Query.ScopeGroupID: {{GroupID: 42, Grant: "Party RSVPs"}}},
	}
	s := SummarizeAppGrant(q, names)
	want := "Visitors see every visitor's entries in group “Party 2027” (#42) through this query, although grant “Party RSVPs” shows each visitor only their own"
	var found bool
	for _, l := range s.Lines {
		if l.Text == want {
			found = true
			assert.True(t, l.Strong, "the line must be bold")
		}
	}
	assert.True(t, found, s.Text())
	assert.Contains(t, s.Brief, "shows every visitor's entries")
	assert.Contains(t, s.FirstLine(), "shows every visitor's entries")
	assert.True(t, s.Lines[0].Strong)
	assert.LessOrEqual(t, utf8.RuneCountInString(s.Brief), AppSummaryBriefMax)

	plain := SummarizeAppGrant(q, testSummaryNames)
	assert.NotContains(t, plain.Text(), "every visitor's entries")
	assert.NotContains(t, plain.Brief, "every visitor's entries")
}
