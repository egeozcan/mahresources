package shortcodes

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// What lint says about a shortcode that needs an entity of a certain type is
// what the page renders there as an error.
func TestLintEntityOfAShortcode(t *testing.T) {
	const thisProblem = "$this.id: there is no current entity here"
	tag := errNoTags.Error()
	for _, c := range []struct {
		markup     string
		entityType string
		carrier    bool
		want       string
	}{
		{`[gallery]`, "group", true, galleryCarrierProblem},
		{`[gallery query="type = resource"]`, "group", true, ""},
		{`[gallery]`, "group", false, ""},
		{`[gallery]`, "resource", false, galleryResourceProblem},
		{`[thumbnail]`, "note", false, thumbnailTypeProblem},
		{`[thumbnail]`, "resource", false, ""},
		{`[thumbnail]`, "resource", true, thumbnailTypeProblem},
		{`[thumbnail]`, "", false, ""},
		{`[similar]`, "group", false, similarTypeProblem},
		{`[using type="resource" id="1"][similar][else][similar][/using]`, "group", false, similarTypeProblem},
		{`[mrql query="type = resource"][thumbnail][/mrql]`, "group", false, ""},
		{`[mrql query="type = resource"][mrql query="type = note"]x[else][thumbnail][/mrql][/mrql]`, "group", false, ""},
		{`[conditional tag="a"]x[/conditional]`, "group", true, tag},
		{`[conditional path="a" eq="1" tag2="a"]x[/conditional]`, "group", true, tag},
		{`[conditional path="a" eq="1"]x[elseif tag="a"]y[/conditional]`, "group", true, tag},
		{`[conditional tag="a"]x[/conditional]`, "group", false, ""},
		{`[mrql query="type = note"][conditional tag="a"]x[/conditional][/mrql]`, "group", true, ""},
		{`[mrql query="type = note"][header][mrql query="owner = $this.id"][/header]x[/mrql]`, "group", true, thisProblem},
		{`[mrql query="type = note"]x[footer][gallery query="owner = $this.id"][/footer][/mrql]`, "group", true, thisProblem},
		{`[mrql query="type = note"][footer]f[/footer][mrql query="owner = $this.id"][else]none[/mrql]`, "group", true, ""},
		{`[mrql query="type = note"]x[else][mrql query="owner = $this.id"][/mrql]`, "group", true, thisProblem},
		{`[mrql query="type = note"]x[else][mrql query="owner = $this.id"][/mrql]`, "group", false, ""},
	} {
		// One nested [mrql] without a body takes the outer closing tag, so the
		// inner one is written as a block.
		markup := strings.ReplaceAll(c.markup, `[mrql query="owner = $this.id"]`, `[mrql query="owner = $this.id"]y[/mrql]`)
		var got []string
		for _, issue := range Lint(markup, LintOptions{Known: KnownFromBuiltins(), EntityType: c.entityType, Carrier: c.carrier, ValidateMRQL: func(string, MRQLCheckOptions) error { return nil }}) {
			if issue.Severity == SeverityError {
				got = append(got, issue.Message)
			}
		}
		assert.Equal(t, c.want, strings.Join(got, "; "), "%s on %q, carrier %t", markup, c.entityType, c.carrier)
	}
}

// The header, footer and [else] of a query read the page's entity, so their
// Meta paths are checked against its schema.
func TestLintMetaPathsInQuerySlots(t *testing.T) {
	opts := LintOptions{Known: KnownFromBuiltins(), MetaSchema: `{"properties":{"client":{"type":"string"}}}`}
	for markup, want := range map[string]int{
		`[mrql query="type = note"][header][meta path="cleint"][/header][meta path="any"][/mrql]`: 1,
		`[using id="1" type="note"][meta path="any"][else][meta path="cleint"][/using]`:           1,
	} {
		assert.Len(t, Lint(markup, opts), want, markup)
	}
}
