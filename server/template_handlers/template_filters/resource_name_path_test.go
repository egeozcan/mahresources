package template_filters

import (
	"strings"
	"testing"

	"github.com/flosch/pongo2/v8"
)

func TestParseResourceNamePath(t *testing.T) {
	type wantLink struct {
		text   string
		prefix string
	}

	positive := []struct {
		name  string
		input string
		links []wantLink
	}{
		{
			name:  "unix absolute path example",
			input: "/foo/bar/fizz/buzz/1.jpg",
			links: []wantLink{
				{"foo", "/foo/"},
				{"bar", "/foo/bar/"},
				{"fizz", "/foo/bar/fizz/"},
				{"buzz", "/foo/bar/fizz/buzz/"},
			},
		},
		{
			name:  "unix absolute two segments",
			input: "/foo/bar",
			links: []wantLink{{"foo", "/foo/"}},
		},
		{
			name:  "unix trailing slash",
			input: "/foo/bar/",
			links: []wantLink{
				{"foo", "/foo/"},
				{"bar", "/foo/bar/"},
			},
		},
		{
			name:  "unix repeated slash preserves exact bytes",
			input: "/foo//bar/1.jpg",
			links: []wantLink{
				{"foo", "/foo/"},
				{"bar", "/foo//bar/"},
			},
		},
		{
			name:  "relative multi-segment path",
			input: "foo/bar/1.jpg",
			links: []wantLink{
				{"foo", "foo/"},
				{"bar", "foo/bar/"},
			},
		},
		{
			name:  "relative single directory with filename extension",
			input: "photos/1.jpg",
			links: []wantLink{{"photos", "photos/"}},
		},
		{
			name:  "relative dot anchor",
			input: "./readme",
			links: []wantLink{{".", "./"}},
		},
		{
			name:  "spaces inside path segments",
			input: "/My Photos/Summer 2026/beach 1.jpg",
			links: []wantLink{
				{"My Photos", "/My Photos/"},
				{"Summer 2026", "/My Photos/Summer 2026/"},
			},
		},
		{
			name:  "windows drive path",
			input: `C:\Users\alice\photos\1.jpg`,
			links: []wantLink{
				{"C:", `C:\`},
				{"Users", `C:\Users\`},
				{"alice", `C:\Users\alice\`},
				{"photos", `C:\Users\alice\photos\`},
			},
		},
		{
			name:  "windows UNC path",
			input: `\\server\share\dir\1.jpg`,
			links: []wantLink{
				{"server", `\\server\`},
				{"share", `\\server\share\`},
				{"dir", `\\server\share\dir\`},
			},
		},
		{
			name:  "URL with path",
			input: "https://example.com/foo/bar/1.jpg",
			links: []wantLink{
				{"example.com", "https://example.com/"},
				{"foo", "https://example.com/foo/"},
				{"bar", "https://example.com/foo/bar/"},
			},
		},
	}

	for _, tc := range positive {
		t.Run(tc.name, func(t *testing.T) {
			tokens, ok := ParseResourceNamePath(tc.input)
			if !ok {
				t.Fatalf("ParseResourceNamePath(%q) = false, want true", tc.input)
			}
			// Lossless reconstruction invariant.
			var rebuilt strings.Builder
			var gotLinks []wantLink
			for _, tok := range tokens {
				rebuilt.WriteString(tok.Text)
				if tok.Prefix != "" {
					gotLinks = append(gotLinks, wantLink{tok.Text, tok.Prefix})
				}
			}
			if rebuilt.String() != tc.input {
				t.Fatalf("rebuilt %q != input %q", rebuilt.String(), tc.input)
			}
			if len(gotLinks) != len(tc.links) {
				t.Fatalf("links = %+v, want %+v", gotLinks, tc.links)
			}
			for i := range tc.links {
				if gotLinks[i] != tc.links[i] {
					t.Errorf("link[%d] = %+v, want %+v", i, gotLinks[i], tc.links[i])
				}
			}
		})
	}

	negative := []string{
		"",
		"plain-file.jpg",
		"/1.jpg",
		"///",
		"Before / After",
		"Cats / Dogs / Birds",
		"foo /bar/baz",
		"yes/no",
		"AC/DC",
		"10/10",
		"1/2.5",
		"https://example.com",
		`a/b\c`,
		"/foo/bar\n/baz.jpg",
	}
	for _, input := range negative {
		if tokens, ok := ParseResourceNamePath(input); ok {
			t.Errorf("ParseResourceNamePath(%q) = true (%+v), want false", input, tokens)
		}
	}
}

func TestRenderResourceNamePathHTMLAndXSSSafety(t *testing.T) {
	got := RenderResourceNamePathHTML("/foo/bar/fizz/buzz/1.jpg")
	if !strings.Contains(got, `href="/resources?NamePrefix=%2Ffoo%2Fbar%2F"`) {
		t.Fatalf("missing /foo/bar/ link in %s", got)
	}
	if !strings.Contains(got, `<span class="resource-name-path-leaf">1.jpg</span>`) {
		t.Fatalf("missing plain leaf in %s", got)
	}

	// Non-path returns plain escaped text without links.
	plain := RenderResourceNamePathHTML("a < b & c")
	if plain != "a &lt; b &amp; c" {
		t.Fatalf("plain = %q, want escaped text", plain)
	}

	// Adversarial path cannot inject HTML or Alpine attributes.
	evil := `/" onmouseover="alert(1)/<script>x</script>/1.jpg`
	rendered := RenderResourceNamePathHTML(evil)
	if strings.Contains(rendered, "<script>") || strings.Contains(rendered, `" onmouseover="`) {
		t.Fatalf("XSS payload was not escaped: %s", rendered)
	}
}

func TestRenderResourceNamePathLinkHTML(t *testing.T) {
	// Standard path: directory segments link to NamePrefix, leaf links to resource.
	got := RenderResourceNamePathLinkHTML("/foo/bar/1.jpg", 42)
	if !strings.Contains(got, `href="/resources?NamePrefix=%2Ffoo%2F"`) ||
		!strings.Contains(got, `href="/resources?NamePrefix=%2Ffoo%2Fbar%2F"`) ||
		!strings.Contains(got, `href="/resource?id=42" class="resource-name-path-leaf-link"`) {
		t.Fatalf("unexpected card link HTML: %s", got)
	}

	// Trailing slash with multiple segments keeps final segment linked to resource.
	trailing := RenderResourceNamePathLinkHTML("/foo/bar/", 42)
	if !strings.Contains(trailing, `href="/resources?NamePrefix=%2Ffoo%2F"`) ||
		!strings.Contains(trailing, `href="/resource?id=42" class="resource-name-path-leaf-link" title="/foo/bar/">bar/</a>`) {
		t.Fatalf("unexpected trailing-slash card link HTML: %s", trailing)
	}

	// Single-segment trailing slash falls back to plain resource link.
	single := RenderResourceNamePathLinkHTML("/foo/", 42)
	if single != `<a href="/resource?id=42" title="/foo/">/foo/</a>` {
		t.Fatalf("single trailing slash = %q", single)
	}

	// Non-path falls back to plain resource link.
	nonPath := RenderResourceNamePathLinkHTML("sunset.jpg", 42)
	if nonPath != `<a href="/resource?id=42" title="sunset.jpg">sunset.jpg</a>` {
		t.Fatalf("non-path = %q", nonPath)
	}
}

func TestRenderActiveNamePrefixHTML(t *testing.T) {
	got := RenderActiveNamePrefixHTML("/foo/bar/fizz/", "/resources/details")
	if !strings.Contains(got, `href="/resources/details?NamePrefix=%2Ffoo%2F"`) {
		t.Fatalf("expected parent link to /foo/ on /resources/details: %s", got)
	}
	if !strings.Contains(got, `href="/resources/details?NamePrefix=%2Ffoo%2Fbar%2F"`) {
		t.Fatalf("expected parent link to /foo/bar/ on /resources/details: %s", got)
	}
	if strings.Contains(got, `href="/resources/details?NamePrefix=%2Ffoo%2Fbar%2Ffizz%2F"`) {
		t.Fatalf("active leaf prefix should not link to itself: %s", got)
	}
	if !strings.Contains(got, `aria-current="page">fizz</span>`) {
		t.Fatalf("expected aria-current on active segment: %s", got)
	}
}

func TestResourceNamePathPongo2Filters(t *testing.T) {
	tpl, err := pongo2.FromString(`{% if name|isResourceNamePath %}YES:{{ name|resourceNamePath }}|CARD:{{ name|resourceNamePathLink:id }}{% endif %}`)
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}
	out, err := tpl.Execute(pongo2.Context{"name": "/foo/bar/1.jpg", "id": uint(9)})
	if err != nil {
		t.Fatalf("execute template: %v", err)
	}
	if !strings.HasPrefix(out, "YES:<span class=\"resource-name-path\">") {
		t.Fatalf("expected unescaped safe HTML from filter, got: %s", out)
	}
	if !strings.Contains(out, `href="/resource?id=9"`) {
		t.Fatalf("expected resource link id=9, got: %s", out)
	}
}
