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

// filterInputs returns the type and checked state of every <input> named
// name, in document order.
func filterInputs(t *testing.T, body, name string) []struct {
	typ, value string
	checked    bool
} {
	t.Helper()
	var out []struct {
		typ, value string
		checked    bool
	}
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
			var n, typ, value string
			checked := false
			for _, a := range tok.Attr {
				switch a.Key {
				case "name":
					n = a.Val
				case "type":
					typ = a.Val
				case "value":
					value = a.Val
				case "checked":
					checked = true
				}
			}
			if n == name {
				out = append(out, struct {
					typ, value string
					checked    bool
				}{typ, value, checked})
			}
		}
	}
}

// checkboxChecked reports whether the page's single filter checkbox named name
// is checked.
func checkboxChecked(t *testing.T, body, name string) bool {
	t.Helper()
	var boxes []bool
	for _, in := range filterInputs(t, body, name) {
		if in.typ == "checkbox" {
			boxes = append(boxes, in.checked)
		}
	}
	if len(boxes) != 1 {
		t.Fatalf("want exactly one %s checkbox, found %d", name, len(boxes))
	}
	return boxes[0]
}

// spellings pairs a query value with the bool gorilla/schema decodes from it.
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
// the form carries it in a hidden Shared=false input, which the MRQL bar turns
// into `shared = false`. Without it an unchanged MRQL submit would drop the
// filter and list shared notes too. The hidden input comes before the checkbox
// so a plain (no-JS) submit with the box checked decodes the checkbox's value,
// the last one.
func TestNotesSharedFalseFilterSurvivesInTheForm(t *testing.T) {
	tc := SetupTestEnv(t)
	for _, path := range []string{"/notes", "/notes/timeline"} {
		for _, s := range boolFilterSpellings {
			url := path + "?Shared=" + strings.ReplaceAll(s.query, "{name}", "Shared")
			code, body := tc.getHTML(t, url)
			if code != http.StatusOK {
				t.Fatalf("%s: status %d", url, code)
			}
			inputs := filterInputs(t, body, "Shared")
			var hidden []string
			for i, in := range inputs {
				if in.typ == "hidden" {
					hidden = append(hidden, in.value)
					if i != 0 {
						t.Errorf("%s: hidden Shared input is not before the checkbox", url)
					}
				}
			}
			if s.want {
				if len(hidden) != 0 {
					t.Errorf("%s: hidden Shared inputs %v, want none", url, hidden)
				}
			} else if len(hidden) != 1 || hidden[0] != "false" {
				t.Errorf("%s: hidden Shared inputs %v, want [false]", url, hidden)
			}
		}
		code, body := tc.getHTML(t, path)
		if code != http.StatusOK {
			t.Fatalf("%s: status %d", path, code)
		}
		for _, in := range filterInputs(t, body, "Shared") {
			if in.typ == "hidden" {
				t.Errorf("%s without Shared: unexpected hidden Shared input", path)
			}
		}
	}
}
