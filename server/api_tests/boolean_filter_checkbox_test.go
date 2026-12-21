package api_tests

import (
	"net/http"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// Issue #240: the list filter checkboxes were checked whenever the raw query
// value was a non-empty string, so ?ShowWithSimilar=false rendered a checked
// box while the server (gorilla/schema) decoded false and showed everything.
// The MRQL bar reads the rendered form, so submitting it unchanged inverted
// the filter. A checkbox must be checked exactly when the server applied the
// filter.

// formInput is one rendered <input>: the attributes these tests read.
type formInput struct {
	name, typ, mrqlClause string
	checked               bool
}

// pageInputs returns every <input> on the page, in document order.
func pageInputs(t *testing.T, body string) []formInput {
	t.Helper()
	var out []formInput
	z := html.NewTokenizer(strings.NewReader(body))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return out
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			if tok.Data != "input" {
				continue
			}
			var in formInput
			for _, a := range tok.Attr {
				switch a.Key {
				case "name":
					in.name = a.Val
				case "type":
					in.typ = a.Val
				case "data-mrql-clause":
					in.mrqlClause = a.Val
				case "checked":
					in.checked = true
				}
			}
			out = append(out, in)
		}
	}
}

// checkboxChecked reports whether the page's single filter checkbox named name
// is checked.
func checkboxChecked(t *testing.T, body, name string) bool {
	t.Helper()
	var boxes []bool
	for _, in := range pageInputs(t, body) {
		if in.name == name && in.typ == "checkbox" {
			boxes = append(boxes, in.checked)
		}
	}
	if len(boxes) != 1 {
		t.Fatalf("want exactly one %s checkbox, found %d", name, len(boxes))
	}
	return boxes[0]
}

// boolFilterSpellings pairs a query value with the bool gorilla/schema decodes from it.
// The repeated key decodes its last value, while the old template read the
// first one.
var boolFilterSpellings = []struct {
	query string // appended after "<Name>="
	want  bool
}{
	{"true", true},
	{"1", true},
	{"on", true},
	{"True", true},
	{"false", false},
	{"0", false},
	{"False", false},
	{"f", false},
	{"", false},
	{"1&{name}=0", false},
	{"0&{name}=1", true},
}

func TestBooleanFilterCheckboxesFollowTheDecodedQuery(t *testing.T) {
	tc := SetupTestEnv(t)
	pages := []struct {
		path  string
		names []string
	}{
		{"/resources", []string{"ShowWithSimilar", "Untagged", "IncludeSubgroups"}},
		{"/resources/details", []string{"ShowWithSimilar", "Untagged", "IncludeSubgroups"}},
		{"/resources/timeline", []string{"ShowWithSimilar", "Untagged", "IncludeSubgroups"}},
		{"/notes", []string{"Shared"}},
		{"/notes/timeline", []string{"Shared"}},
		{"/groups", []string{"SearchParentsForName", "SearchChildrenForName", "SearchParentsForTags", "SearchChildrenForTags"}},
		{"/groups/text", []string{"SearchParentsForName", "SearchChildrenForName", "SearchParentsForTags", "SearchChildrenForTags"}},
		{"/groups/timeline", []string{"SearchParentsForName", "SearchChildrenForName", "SearchParentsForTags", "SearchChildrenForTags"}},
	}
	for _, p := range pages {
		for _, name := range p.names {
			code, body := tc.getHTML(t, p.path)
			if code != http.StatusOK {
				t.Fatalf("%s: status %d", p.path, code)
			}
			if checkboxChecked(t, body, name) {
				t.Errorf("%s without %s: checkbox checked", p.path, name)
			}
			for _, s := range boolFilterSpellings {
				url := p.path + "?" + name + "=" + strings.ReplaceAll(s.query, "{name}", name)
				code, body := tc.getHTML(t, url)
				if code != http.StatusOK {
					t.Fatalf("%s: status %d", url, code)
				}
				if got := checkboxChecked(t, body, name); got != s.want {
					t.Errorf("%s: %s checkbox checked=%v, want %v", url, name, got, s.want)
				}
			}
		}
	}
}

// Shared is tri-state: omitted lists every note, true only shared ones, false
// only unshared ones. A "Shared Only" checkbox cannot show the third state, so
// the page hands it to the MRQL bar as a hidden input carrying the clause
// `shared = false`. Without it an unchanged MRQL submit would drop the filter
// and list shared notes too. The input has no name: it must never be a form
// value, or the bar's form sync and a plain submit would read it back.
func TestNotesSharedFalseFilterReachesTheMRQLBar(t *testing.T) {
	tc := SetupTestEnv(t)
	carried := func(url string) []string {
		t.Helper()
		code, body := tc.getHTML(t, url)
		if code != http.StatusOK {
			t.Fatalf("%s: status %d", url, code)
		}
		var clauses []string
		for _, in := range pageInputs(t, body) {
			if in.mrqlClause == "" {
				continue
			}
			clauses = append(clauses, in.mrqlClause)
			if in.name != "" || in.typ != "hidden" {
				t.Errorf("%s: MRQL clause carrier is name=%q type=%q, want a nameless hidden input", url, in.name, in.typ)
			}
		}
		return clauses
	}
	for _, path := range []string{"/notes", "/notes/timeline"} {
		if got := carried(path); len(got) != 0 {
			t.Errorf("%s: carried MRQL clauses %v, want none", path, got)
		}
		for _, s := range boolFilterSpellings {
			url := path + "?Shared=" + strings.ReplaceAll(s.query, "{name}", "Shared")
			got := carried(url)
			if s.want && len(got) != 0 {
				t.Errorf("%s: carried MRQL clauses %v, want none", url, got)
			}
			if !s.want && (len(got) != 1 || got[0] != "shared = false") {
				t.Errorf("%s: carried MRQL clauses %v, want [shared = false]", url, got)
			}
		}
	}
}
