package shortcodes

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"mahresources/models"
)

func taggedNote(names ...string) MetaShortcodeContext {
	tags := []*models.Tag{}
	for _, name := range names {
		tags = append(tags, &models.Tag{Name: name, Description: "about urgent things"})
	}
	return MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: []byte(`{"tier":"gold"}`), Entity: &models.Note{ID: 1, Tags: tags}}
}

func TestConditionalTag(t *testing.T) {
	ctx := taggedNote("Urgent", "a, b", "Über")
	cases := map[string]struct{ template, want string }{
		"tagged":                 {`[conditional tag="Urgent"]yes[else]no[/conditional]`, "yes"},
		"case":                   {`[conditional tag="uRGENT"]yes[else]no[/conditional]`, "yes"},
		"case beyond ASCII":      {`[conditional tag="über"]yes[else]no[/conditional]`, "yes"},
		"part of a name":         {`[conditional tag="urg"]yes[else]no[/conditional]`, "no"},
		"a comma is in the name": {`[conditional tag="a, b"]yes[else]no[/conditional]`, "yes"},
		"not tagged":             {`[conditional tag="paid"][else]Open[/conditional]`, "Open"},
		"both":                   {`[conditional tag="urgent" tag2="paid"]yes[else]no[/conditional]`, "no"},
		"either":                 {`[conditional tag="paid" tag2="urgent" combine="any"]yes[else]no[/conditional]`, "yes"},
		"with a path":            {`[conditional tag="urgent" path2="tier" eq2="gold"]yes[else]no[/conditional]`, "yes"},
		"after a path":           {`[conditional path="tier" eq="gold" tag2="paid"]yes[else]no[/conditional]`, "no"},
		"elseif":                 {`[conditional tag="paid"]paid[elseif tag="urgent"]urgent[else]no[/conditional]`, "urgent"},
	}
	for name, c := range cases {
		assert.Equal(t, c.want, Process(context.Background(), c.template, ctx, nil, nil), name)
	}
	assert.Equal(t, "no", Process(context.Background(), cases["tagged"].template, taggedNote(), nil, nil), "an entity without tags")
}

func TestConditionalTagMistakesAreMarkers(t *testing.T) {
	cases := map[string]struct{ attrs, problem string }{
		"operator":      {`tag="urgent" eq="x"`, "tag= is a complete test; use path2=, eq2= for a second one"},
		"second source": {`tag="urgent" path="tier"`, "tag= is a complete test; use path2=, eq2= for a second one"},
		"later":         {`tag="urgent" tag2="paid" neq2="x"`, "tag2= is a complete test; use path3=, eq3= for a second one"},
		"empty":         {`tag=""`, "tag= needs the name of a tag"},
		"empty later":   {`tag="urgent" tag2=" "`, "tag2= needs the name of a tag"},
	}
	for name, c := range cases {
		for where, template := range map[string]string{
			"opener": `[conditional ` + c.attrs + `]yes[else]no[/conditional]`,
			"elseif": `[conditional path="tier" eq="none"]yes[elseif ` + c.attrs + `]yes[else]no[/conditional]`,
		} {
			out := Process(context.Background(), template, taggedNote("urgent", "paid"), nil, nil)
			assert.Contains(t, out, "shortcode-error", name+" "+where)
			assert.Contains(t, out, c.problem, name+" "+where)

			issues := Lint(template, LintOptions{Known: KnownFromBuiltins()})
			assert.Len(t, issues, 1, name+" "+where)
			for _, issue := range issues {
				assert.Equal(t, SeverityError, issue.Severity)
				assert.Contains(t, issue.Message, c.problem)
				assert.GreaterOrEqual(t, issue.Start, strings.Index(template, c.attrs), name+" "+where)
			}
		}
	}
}

func TestConditionalTagTakesNoBranchWithoutTags(t *testing.T) {
	const template = `[conditional tag="paid"]BODY[else]OTHER[/conditional]`
	unloaded := MetaShortcodeContext{EntityType: "note", EntityID: 1, Entity: &models.Note{ID: 1}}
	for name, out := range map[string]string{
		"not loaded": Process(context.Background(), template, unloaded, nil, nil),
		"share page": Process(WithPublicSharePage(context.Background()), template, taggedNote("paid"), nil, nil),
	} {
		assert.Equal(t, "<!-- mr:conditional tag= unavailable in this context -->", out, name)
	}
	out := Process(context.Background(), template, MetaShortcodeContext{EntityType: "category", Entity: &models.Category{ID: 1}}, nil, nil)
	assert.Contains(t, out, "tests the tags of a group, a note or a resource")
	assert.NotContains(t, out, "OTHER")
}

func TestConditionalReadsRelationsOfQueryRows(t *testing.T) {
	f := &fakeRelated{}
	out := Process(context.Background(), `[mrql query="type=note"]<li>[conditional tag="TAG-2"]two[else]other[/conditional]/[conditional field="Owner.Name" eq="owner-1"]one[else]not one[/conditional]/[conditional field="Owner" empty="true"]alone[else]owned[/conditional]</li>[/mrql]`,
		MetaShortcodeContext{}, nil, relatedNotesExecutor(f, 1, 2, 901))
	assert.Contains(t, out, "<li>other/one/owned</li>")
	assert.Contains(t, out, "<li>two/not one/owned</li>")
	assert.Contains(t, out, "<li>other/not one/alone</li>")
	assert.Equal(t, map[string]int{"Tags": 1, "Owner": 1}, f.reads)
}

func TestConditionalTakesNoBranchWhenARelationFailed(t *testing.T) {
	for _, guard := range []string{`tag="shared"`, `field="Tags" not-empty="true"`, `field="Owner.Name" empty="true"`, `path="tier" empty="true" field2="Owner.Name" empty2="true"`} {
		template := `[mrql query="type=note"][conditional ` + guard + `]BODY[elseif path="x" empty="true"]ELSEIF[else]OTHER[/conditional][/mrql]`

		out := Process(context.Background(), template, MetaShortcodeContext{}, nil, relatedNotesExecutor(&fakeRelated{err: errors.New("disk gone")}, 1))
		assert.Contains(t, out, "mrql-error", guard)
		assert.Contains(t, out, "could not load the related records: disk gone", guard)

		comment := Process(context.Background(), template, MetaShortcodeContext{}, nil, relatedNotesExecutor(&fakeRelated{err: ErrQueryUnavailable}, 1))
		assert.Contains(t, comment, "<!--", guard)
		assert.NotContains(t, comment, "mrql-error", guard)
		for _, branch := range []string{"BODY", "ELSEIF", "OTHER"} {
			assert.NotContains(t, out, branch, guard)
			assert.NotContains(t, comment, branch, guard)
		}
	}
}

func TestLintConditionalTag(t *testing.T) {
	asked := map[string]int{}
	exists := func(name string) bool { asked[name]++; return name == "urgent" }
	lint := func(template string, opts LintOptions) []LintIssue {
		opts.Known = KnownFromBuiltins()
		return Lint(template, opts)
	}
	const good = `[conditional tag="urgent" tag2="urgent"]a[elseif tag="urgent"]b[else]c[/conditional]`
	assert.Empty(t, lint(good, LintOptions{TagExists: exists}))
	assert.Equal(t, 1, asked["urgent"], "one lookup per name")

	cases := map[string]struct {
		template, message string
		tagExists         func(string) bool
	}{
		"unknown name":       {`[conditional tag="nope"]a[/conditional]`, `no tag is named "nope"`, exists},
		"unknown in elseif":  {`[conditional tag="urgent"]a[elseif tag="nope"]b[/conditional]`, `no tag is named "nope"`, exists},
		"unknown list":       {`[conditional tag="urgent, paid"]a[/conditional]`, "write a second one as tag2=", exists},
		"comma, no lookup":   {`[conditional path="x" eq="1" tag2="a,b"]a[/conditional]`, "write a second name as tag3=", nil},
		"tags as JSON":       {`[conditional field="Tags" contains="urgent"]a[/conditional]`, `use tag="name"`, nil},
		"tags as JSON later": {`[conditional path="x" eq="1" field2="Tags" eq2="urgent"]a[/conditional]`, `use tag="name"`, nil},
	}
	for name, c := range cases {
		issues := lint(c.template, LintOptions{TagExists: c.tagExists})
		if assert.Len(t, issues, 1, name) {
			assert.Equal(t, SeverityWarning, issues[0].Severity, name)
			assert.Contains(t, issues[0].Message, c.message, name)
		}
	}
	assert.Empty(t, lint(`[conditional field="Tags" not-empty="true"]a[/conditional]`, LintOptions{}))
}

func TestLintNamesTheShortcodeForAnUnloadedList(t *testing.T) {
	lint := func(template string) []LintIssue { return Lint(template, LintOptions{Known: KnownFromBuiltins()}) }
	for _, template := range []string{
		`[mrql query="type = note"][property path="Groups.0.Name"][/mrql]`,
		`[using rel="owner"][property path="RelatedGroups"][/using]`,
		`[mrql query="type = note"][conditional field="Groups" empty="true"]a[/conditional][/mrql]`,
	} {
		issues := lint(template)
		if assert.Len(t, issues, 1, template) {
			assert.Contains(t, issues[0].Message, `use [relations kind="groups"]`)
		}
	}
	assert.Empty(t, lint(`[property path="Groups.0.Name"] [mrql query="type = note"][property path="Owner.Name"][property path="Tags" format="list"][/mrql]`))
}
