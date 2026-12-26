package template_filters

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flosch/pongo2/v8"
)

type resourceNamePathFixture struct {
	Positive []struct {
		Name  string `json:"name"`
		Input string `json:"input"`
		Links []struct {
			Text   string `json:"text"`
			Prefix string `json:"prefix"`
		} `json:"links"`
	} `json:"positive"`
	Negative []string `json:"negative"`
}

func loadResourceNamePathFixture(t *testing.T) resourceNamePathFixture {
	t.Helper()
	path := filepath.Join("..", "..", "..", "testdata", "resource_name_path_cases.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read shared fixture %s: %v", path, err)
	}
	var fixture resourceNamePathFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("unmarshal shared fixture %s: %v", path, err)
	}
	if len(fixture.Positive) == 0 || len(fixture.Negative) == 0 {
		t.Fatalf("shared fixture %s must have both positive and negative cases", path)
	}
	return fixture
}

func TestParseResourceNamePath(t *testing.T) {
	type wantLink struct {
		text   string
		prefix string
	}

	fixture := loadResourceNamePathFixture(t)

	for _, tc := range fixture.Positive {
		t.Run(tc.Name, func(t *testing.T) {
			tokens, ok := ParseResourceNamePath(tc.Input)
			if !ok {
				t.Fatalf("ParseResourceNamePath(%q) = false, want true", tc.Input)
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
			if rebuilt.String() != tc.Input {
				t.Fatalf("rebuilt %q != input %q", rebuilt.String(), tc.Input)
			}
			if len(gotLinks) != len(tc.Links) {
				t.Fatalf("links = %+v, want %+v", gotLinks, tc.Links)
			}
			for i := range tc.Links {
				want := wantLink{tc.Links[i].Text, tc.Links[i].Prefix}
				if gotLinks[i] != want {
					t.Errorf("link[%d] = %+v, want %+v", i, gotLinks[i], want)
				}
			}
		})
	}

	for _, input := range fixture.Negative {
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
	if !strings.Contains(got, `aria-label="bar — resources starting with /foo/bar/"`) {
		t.Fatalf("missing accessible destination label in %s", got)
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
	// Standard path: two-part layout; directory segments link to NamePrefix,
	// leaf links to resource with destination context in aria-label, and outer
	// element carries sync attributes for live in-place renames.
	got := RenderResourceNamePathLinkHTML("/foo/bar/1.jpg", 42)
	for _, want := range []string{
		`class="resource-name-path resource-name-path--card" data-resource-path-links="true" data-resource-path-id="42" data-resource-href="/resource?id=42"`,
		`class="resource-name-path-dirs"`,
		`class="resource-name-path-target"`,
		`href="/resources?NamePrefix=%2Ffoo%2F"`,
		`aria-label="foo — resources starting with /foo/"`,
		`href="/resources?NamePrefix=%2Ffoo%2Fbar%2F"`,
		`aria-label="bar — resources starting with /foo/bar/"`,
		`href="/resource?id=42" class="resource-name-path-leaf-link" aria-label="1.jpg — /foo/bar/1.jpg" title="/foo/bar/1.jpg">1.jpg</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("card link HTML missing %q:\n%s", want, got)
		}
	}

	// Trailing slash with multiple segments: EVERY directory segment links to
	// NamePrefix, and a separate Open link opens the resource directly.
	trailing := RenderResourceNamePathLinkHTML("/foo/bar/", 42)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F"`,
		`href="/resources?NamePrefix=%2Ffoo%2Fbar%2F"`,
		`href="/resource?id=42" class="resource-name-path-leaf-link resource-name-path-open-link" aria-label="Open /foo/bar/" title="Open /foo/bar/">Open</a>`,
	} {
		if !strings.Contains(trailing, want) {
			t.Fatalf("trailing-slash card link HTML missing %q:\n%s", want, trailing)
		}
	}

	// Single-segment trailing slash ALSO keeps its directory segment linking to
	// NamePrefix and renders a separate Open link to the resource.
	single := RenderResourceNamePathLinkHTML("/foo/", 42)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F"`,
		`href="/resource?id=42" class="resource-name-path-leaf-link resource-name-path-open-link" aria-label="Open /foo/" title="Open /foo/">Open</a>`,
	} {
		if !strings.Contains(single, want) {
			t.Fatalf("single trailing-slash card link HTML missing %q:\n%s", want, single)
		}
	}

	// Non-path falls back to plain resource link with sync attributes so
	// plain->path renames can upgrade secondary cards in place without reload.
	nonPath := RenderResourceNamePathLinkHTML("sunset.jpg", 42)
	wantNonPath := `<a href="/resource?id=42" data-resource-path-links="true" data-resource-path-id="42" data-resource-href="/resource?id=42" title="sunset.jpg">sunset.jpg</a>`
	if nonPath != wantNonPath {
		t.Fatalf("non-path = %q, want %q", nonPath, wantNonPath)
	}

	// Zero ID omits live-sync attributes.
	zeroID := RenderResourceNamePathLinkHTML("sunset.jpg", 0)
	if zeroID != `<a href="/resource?id=0" title="sunset.jpg">sunset.jpg</a>` {
		t.Fatalf("zero id = %q", zeroID)
	}

	// Contact-sheet popover embeds the tagged path-link element in its body.
	popover := RenderResourceNamePathSimplePopoverHTML("/foo/bar/1.jpg", 42)
	if !strings.Contains(popover, `data-resource-path-links="true" data-resource-path-id="42" data-resource-href="/resource?id=42"`) {
		t.Fatalf("simple popover missing sync attributes:\n%s", popover)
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

	// .body and .json suffixes are canonicalized away so fragments never leak into links.
	fromBody := RenderActiveNamePrefixHTML("/foo/bar/", "/resources.body")
	if strings.Contains(fromBody, ".body") {
		t.Fatalf("active prefix link leaked .body suffix: %s", fromBody)
	}
	if !strings.Contains(fromBody, `href="/resources?NamePrefix=%2Ffoo%2F"`) {
		t.Fatalf("expected canonical /resources link, got: %s", fromBody)
	}

	fromDetailsJSON := RenderActiveNamePrefixHTML("/foo/bar/", "/resources/details.json")
	if strings.Contains(fromDetailsJSON, ".json") {
		t.Fatalf("active prefix link leaked .json suffix: %s", fromDetailsJSON)
	}
	if !strings.Contains(fromDetailsJSON, `href="/resources/details?NamePrefix=%2Ffoo%2F"`) {
		t.Fatalf("expected canonical /resources/details link, got: %s", fromDetailsJSON)
	}

	// Preserves unrelated query parameters, drops page, MaxResults, and case-variant namePrefix.
	q := url.Values{
		"namePrefix": {"/foo/bar/"},
		"Name":       {"file"},
		"OwnerId":    {"7"},
		"Tags":       {"1", "2"},
		"pageSize":   {"25"},
		"page":       {"3"},
		"MaxResults": {"500"},
		"maxresults": {"999"},
	}
	withQuery := RenderActiveNamePrefixWithQueryHTML("/foo/bar/", "/resources/details.body", q)
	if !strings.Contains(withQuery, `href="/resources/details?Name=file&amp;NamePrefix=%2Ffoo%2F&amp;OwnerId=7&amp;Tags=1&amp;Tags=2&amp;pageSize=25"`) {
		t.Fatalf("expected preserved query params without page, MaxResults, or .body, got: %s", withQuery)
	}
	lower := strings.ToLower(withQuery)
	if strings.Contains(withQuery, "page=") || strings.Contains(withQuery, "namePrefix=") || strings.Contains(lower, "maxresults=") {
		t.Fatalf("unexpected page, maxResults, or duplicate namePrefix in: %s", withQuery)
	}

	// Collapsed deep active prefix also strips MaxResults from data-path-query while keeping pageSize/Name/Tags.
	deepWithQuery := RenderActiveNamePrefixWithQueryHTML("/a/b/c/d/e/f/g/", "/resources", url.Values{
		"Name":       {"file"},
		"Tags":       {"3"},
		"pageSize":   {"40"},
		"MaxResults": {"100"},
		"page":       {"2"},
	})
	if strings.Contains(strings.ToLower(deepWithQuery), "maxresults") {
		t.Fatalf("collapsed active prefix leaked MaxResults into HTML: %s", deepWithQuery)
	}
	if !strings.Contains(deepWithQuery, `data-path-query="Name=file&amp;Tags=3&amp;pageSize=40"`) {
		t.Fatalf("collapsed active prefix missing preserved data-path-query: %s", deepWithQuery)
	}
}

func TestRenderPathLinearSizeForDeepPaths(t *testing.T) {
	// 6 clickable segments render directly without collapse.
	six := "/a/b/c/d/e/f/file.jpg"
	if got := RenderResourceNamePathHTML(six); strings.Contains(got, "resource-name-path-expand") {
		t.Fatalf("6-segment path should not collapse: %s", got)
	}

	// 7 clickable segments collapse middle 3 behind an expand button.
	seven := "/a/b/c/d/e/f/g/file.jpg"
	gotSeven := RenderResourceNamePathHTML(seven)
	for _, want := range []string{
		`class="resource-name-path-expand"`,
		`data-path-start="2"`,
		`data-path-end="5"`,
		`aria-expanded="false"`,
		`aria-label="Show 3 more hidden path segments"`,
		`>Show 3 more</button>`,
	} {
		if !strings.Contains(gotSeven, want) {
			t.Fatalf("7-segment collapsed HTML missing %q:\n%s", want, gotSeven)
		}
	}

	// 10-directory path (6 hidden, below maxPathExpandChunk) advertises all 6.
	ten := strings.Repeat("a/", 10) + "file.jpg"
	gotTen := RenderResourceNamePathHTML(ten)
	for _, want := range []string{
		`aria-label="Show 6 more hidden path segments"`,
		`>Show 6 more</button>`,
	} {
		if !strings.Contains(gotTen, want) {
			t.Fatalf("10-segment collapsed HTML missing %q:\n%s", want, gotTen)
		}
	}

	// 68-directory path (64 hidden, exact maxPathExpandChunk boundary) advertises 64 directly.
	sixtyEight := strings.Repeat("a/", 68) + "file.jpg"
	gotSixtyEight := RenderResourceNamePathHTML(sixtyEight)
	for _, want := range []string{
		`aria-label="Show 64 more hidden path segments"`,
		`>Show 64 more</button>`,
	} {
		if !strings.Contains(gotSixtyEight, want) {
			t.Fatalf("68-segment collapsed HTML missing %q:\n%s", want, gotSixtyEight)
		}
	}

	// 104-directory path (100 hidden, exceeding maxPathExpandChunk) advertises the
	// 64 segments revealed per activation with total hidden count in aria-label.
	hundredFour := strings.Repeat("a/", 104) + "file.jpg"
	gotHundredFour := RenderResourceNamePathHTML(hundredFour)
	for _, want := range []string{
		`data-path-start="2"`,
		`data-path-end="102"`,
		`aria-label="Show 64 more of 100 hidden path segments"`,
		`>Show 64 more</button>`,
	} {
		if !strings.Contains(gotHundredFour, want) {
			t.Fatalf("104-segment collapsed HTML missing %q:\n%s", want, gotHundredFour)
		}
	}

	// Singular label for 1 remaining hidden segment.
	if label, aria := formatExpandButtonLabels(1); label != "Show 1 more" || aria != "Show 1 more hidden path segment" {
		t.Fatalf("formatExpandButtonLabels(1) = (%q, %q), want (%q, %q)", label, aria, "Show 1 more", "Show 1 more hidden path segment")
	}

	// 498-segment ~1,000-byte path stays strictly linear (< 8 KB instead of ~820 KB).
	deepName := strings.Repeat("a/", 498) + "file"
	deepPrefix := strings.Repeat("a/", 498)

	detailHTML := RenderResourceNamePathHTML(deepName)
	if len(detailHTML) >= 8192 {
		t.Fatalf("RenderResourceNamePathHTML(498 segments) = %d bytes, want < 8192", len(detailHTML))
	}
	if !strings.Contains(detailHTML, `aria-label="Show 64 more of 494 hidden path segments"`) || !strings.Contains(detailHTML, `>Show 64 more</button>`) {
		t.Fatalf("expected 64 of 494 hidden segments in expand button: %s", detailHTML)
	}

	cardHTML := RenderResourceNamePathLinkHTML(deepName, 42)
	if len(cardHTML) >= 8192 {
		t.Fatalf("RenderResourceNamePathLinkHTML(498 segments) = %d bytes, want < 8192", len(cardHTML))
	}
	if !strings.Contains(cardHTML, `href="/resource?id=42"`) {
		t.Fatalf("expected direct resource link in deep card HTML")
	}

	activeHTML := RenderActiveNamePrefixHTML(deepPrefix, "/resources")
	if len(activeHTML) >= 8192 {
		t.Fatalf("RenderActiveNamePrefixHTML(498 segments) = %d bytes, want < 8192", len(activeHTML))
	}
	if !strings.Contains(activeHTML, `aria-label="Show 64 more of 494 hidden path segments"`) || !strings.Contains(activeHTML, `>Show 64 more</button>`) {
		t.Fatalf("expected 64 of 494 hidden segments in active prefix expand button")
	}
}

func TestRepeatedSeparatorRunsGroupedAndBounded(t *testing.T) {
	input := "/foo/" + strings.Repeat("/", 100) + "bar/x.jpg"
	tokens, ok := ParseResourceNamePath(input)
	if !ok {
		t.Fatalf("ParseResourceNamePath(%q) = false, want true", input)
	}

	var rebuilt strings.Builder
	sepTokens := 0
	runTokens := 0
	for _, tok := range tokens {
		rebuilt.WriteString(tok.Text)
		if tok.IsSep {
			sepTokens++
			if len(tok.Text) == 101 {
				runTokens++
			}
		}
	}
	if rebuilt.String() != input {
		t.Fatalf("lossless invariant broken: got %d bytes, want %d", len(rebuilt.String()), len(input))
	}
	if sepTokens != 3 || runTokens != 1 {
		t.Fatalf("expected 3 grouped separator tokens (1 run of 101 slashes), got sepTokens=%d runTokens=%d tokens=%+v", sepTokens, runTokens, tokens)
	}

	// Exact Prefix for "bar" preserves all 101 repeated slashes.
	wantBarPrefix := "/foo" + strings.Repeat("/", 101) + "bar/"
	foundBar := false
	for _, tok := range tokens {
		if tok.Text == "bar" {
			foundBar = true
			if tok.Prefix != wantBarPrefix {
				t.Fatalf("bar prefix = %q, want %q", tok.Prefix, wantBarPrefix)
			}
		}
	}
	if !foundBar {
		t.Fatalf("missing bar segment token")
	}

	// Rendered HTML emits one bounded separator span with resource-name-path-sep--run
	// rather than 101 separate spans, and preserves exact NamePrefix href for bar.
	cardHTML := RenderResourceNamePathLinkHTML(input, 7)
	if got := strings.Count(cardHTML, `class="resource-name-path-sep`); got != 3 {
		t.Fatalf("expected 3 separator spans in card HTML, got %d:\n%s", got, cardHTML)
	}
	if !strings.Contains(cardHTML, `class="resource-name-path-sep resource-name-path-sep--run"`) {
		t.Fatalf("expected bounded separator run class in card HTML:\n%s", cardHTML)
	}
	if !strings.Contains(cardHTML, `href="/resources?NamePrefix=`+url.QueryEscape(wantBarPrefix)+`"`) {
		t.Fatalf("missing exact bar NamePrefix href in card HTML:\n%s", cardHTML)
	}

	// URL schemes (https://) must not be classified as repeated separator runs.
	urlHTML := RenderResourceNamePathHTML("https://example.com/foo/bar.jpg")
	if strings.Contains(urlHTML, "resource-name-path-sep--run") {
		t.Fatalf("URL scheme should not get sep--run class:\n%s", urlHTML)
	}
}

func TestResourceNamePathPongo2Filters(t *testing.T) {
	tpl, err := pongo2.FromString(`DETAIL:{{ name|resourceNamePath }}|CARD:{{ name|resourceNamePathLink:id }}|TRIG:{{ name|resourceNamePathSimpleTrigger:id }}|POP:{{ name|resourceNamePathSimplePopover:id }}`)
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}
	out, err := tpl.Execute(pongo2.Context{"name": "/foo/bar/1.jpg", "id": uint(9)})
	if err != nil {
		t.Fatalf("execute template: %v", err)
	}
	if !strings.HasPrefix(out, `DETAIL:<span class="resource-name-path">`) {
		t.Fatalf("expected unescaped safe HTML from filter, got: %s", out)
	}
	if !strings.Contains(out, `href="/resource?id=9"`) {
		t.Fatalf("expected resource link id=9, got: %s", out)
	}
	if !strings.Contains(out, `popovertarget="resource-path-popover-9" class="resource-name-path-simple-trigger" aria-label="Path segments for /foo/bar/1.jpg">Path</button>`) {
		t.Fatalf("expected simple trigger button, got: %s", out)
	}
	if !strings.Contains(out, `<div id="resource-path-popover-9" popover="auto" class="resource-name-path-popover"`) {
		t.Fatalf("expected simple popover div, got: %s", out)
	}

	// Non-path names emit empty trigger and popover markup.
	plainOut, err := tpl.Execute(pongo2.Context{"name": "plain.jpg", "id": uint(9)})
	if err != nil {
		t.Fatalf("execute plain template: %v", err)
	}
	if !strings.HasSuffix(plainOut, `|TRIG:|POP:`) {
		t.Fatalf("expected empty simple trigger/popover for non-path name, got: %s", plainOut)
	}
}

func TestWhitespaceOnlySegmentsRenderVisibleLabels(t *testing.T) {
	// ASCII space directory & leaf: /foo/ /bar/
	spacePath := "/foo/ /bar/ "
	detailSpace := RenderResourceNamePathHTML(spacePath)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F+%2F" class="resource-name-path-link resource-name-path-blank-seg" aria-label="(space) — resources starting with /foo/ /">(space)</a>`,
		`<span class="resource-name-path-leaf resource-name-path-blank-seg">(space)</span>`,
	} {
		if !strings.Contains(detailSpace, want) {
			t.Fatalf("detail space path HTML missing %q:\n%s", want, detailSpace)
		}
	}

	// Card/table mode: whitespace-only directory shows (space), whitespace-only leaf shows Open link.
	cardSpace := RenderResourceNamePathLinkHTML(spacePath, 12)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F+%2F" class="resource-name-path-link resource-name-path-blank-seg" aria-label="(space) — resources starting with /foo/ /">(space)</a>`,
		`href="/resource?id=12" class="resource-name-path-leaf-link resource-name-path-open-link" aria-label="Open /foo/ /bar/ " title="Open /foo/ /bar/ ">Open</a>`,
	} {
		if !strings.Contains(cardSpace, want) {
			t.Fatalf("card space path HTML missing %q:\n%s", want, cardSpace)
		}
	}

	// Non-ASCII Unicode whitespace directory & leaf: /foo/\u00a0/bar/\u2003
	wsPath := "/foo/\u00a0/bar/\u2003"
	detailWS := RenderResourceNamePathHTML(wsPath)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F%C2%A0%2F" class="resource-name-path-link resource-name-path-blank-seg" aria-label="(whitespace) — resources starting with /foo/` + "\u00a0" + `/">(whitespace)</a>`,
		`<span class="resource-name-path-leaf resource-name-path-blank-seg">(whitespace)</span>`,
	} {
		if !strings.Contains(detailWS, want) {
			t.Fatalf("detail unicode whitespace path HTML missing %q:\n%s", want, detailWS)
		}
	}

	cardWS := RenderResourceNamePathLinkHTML(wsPath, 13)
	if !strings.Contains(cardWS, `class="resource-name-path-leaf-link resource-name-path-open-link"`) {
		t.Fatalf("card unicode whitespace leaf should render Open link:\n%s", cardWS)
	}

	// Active prefix bar renders (space) on current blank segment.
	activeSpace := RenderActiveNamePrefixHTML("/foo/ /", "/resources")
	if !strings.Contains(activeSpace, `<span class="resource-name-path-current resource-name-path-blank-seg" aria-current="page">(space)</span>`) {
		t.Fatalf("active space prefix missing visible current label:\n%s", activeSpace)
	}
}

func TestBlankPathDisplayLabelParityAndInvisibleSegments(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"", ""},
		{" ", "(space)"},
		{"   ", "(space)"},
		{"\u00A0", "(whitespace)"},
		{"\u2003", "(whitespace)"},
		{"\t", "(whitespace)"},
		{"\n", "(whitespace)"},
		{"\r", "(whitespace)"},
		{"\u0085", "(whitespace)"},
		{" \t ", "(whitespace)"},
		{"\uFEFF", "(invisible)"},
		{"\u200B", "(invisible)"},
		{"\u200C", "(invisible)"},
		{"\u200D", "(invisible)"},
		{"\u200E", "(invisible)"},
		{"\u200F", "(invisible)"},
		{"\u2060", "(invisible)"},
		{"\u00AD", "(invisible)"},
		{"\uFE0F", "(invisible)"},
		{"\u034F", "(invisible)"},
		{"\u2800", "(invisible)"},
		{" \uFEFF ", "(invisible)"},
		{" \uFE0F ", "(invisible)"},
		{" \u2800 ", "(invisible)"},
		{"\u200B\uFE0F", "(invisible)"},
		{"\x01", "(invisible)"},
		{"a\uFEFF", ""},
		{"a\uFE0F", ""},
		{"a\u2800", ""},
		{"\u2764\uFE0F", ""},
		{"file.jpg", ""},
	}
	for _, tc := range cases {
		if got := blankPathDisplayLabel(tc.input); got != tc.want {
			t.Errorf("blankPathDisplayLabel(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}

	// Invisible BOM directory segment: /foo/\uFEFF/test/file
	bomPath := "/foo/\uFEFF/test/file"
	detailBOM := RenderResourceNamePathHTML(bomPath)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F%EF%BB%BF%2F" class="resource-name-path-link resource-name-path-blank-seg" aria-label="(invisible) — resources starting with /foo/` + "\uFEFF" + `/">(invisible)</a>`,
		`href="/resources?NamePrefix=%2Ffoo%2F%EF%BB%BF%2Ftest%2F"`,
		`<span class="resource-name-path-leaf">file</span>`,
	} {
		if !strings.Contains(detailBOM, want) {
			t.Fatalf("detail BOM path HTML missing %q:\n%s", want, detailBOM)
		}
	}

	// Zero-width directory and BOM leaf: /foo/\u200B/bar/\uFEFF
	zwPath := "/foo/\u200B/bar/\uFEFF"
	detailZW := RenderResourceNamePathHTML(zwPath)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F%E2%80%8B%2F" class="resource-name-path-link resource-name-path-blank-seg" aria-label="(invisible) — resources starting with /foo/` + "\u200B" + `/">(invisible)</a>`,
		`<span class="resource-name-path-leaf resource-name-path-blank-seg">(invisible)</span>`,
	} {
		if !strings.Contains(detailZW, want) {
			t.Fatalf("detail ZWSP/BOM path HTML missing %q:\n%s", want, detailZW)
		}
	}

	// Card/table mode treats invisible-only leaf as missing and renders visible Open link.
	cardZW := RenderResourceNamePathLinkHTML(zwPath, 14)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F%E2%80%8B%2F" class="resource-name-path-link resource-name-path-blank-seg" aria-label="(invisible) — resources starting with /foo/` + "\u200B" + `/">(invisible)</a>`,
		`href="/resource?id=14" class="resource-name-path-leaf-link resource-name-path-open-link" aria-label="Open /foo/` + "\u200B" + `/bar/` + "\uFEFF" + `" title="Open /foo/` + "\u200B" + `/bar/` + "\uFEFF" + `">Open</a>`,
	} {
		if !strings.Contains(cardZW, want) {
			t.Fatalf("card ZWSP/BOM path HTML missing %q:\n%s", want, cardZW)
		}
	}

	// Active prefix bar renders (invisible) on current invisible directory segment.
	activeInvisible := RenderActiveNamePrefixHTML("/foo/\u200B/", "/resources")
	if !strings.Contains(activeInvisible, `<span class="resource-name-path-current resource-name-path-blank-seg" aria-current="page">(invisible)</span>`) {
		t.Fatalf("active invisible prefix missing visible current label:\n%s", activeInvisible)
	}

	// Non-path blank/invisible active prefixes render visible labels with descriptions.
	for _, tc := range []struct {
		prefix string
		want   string
	}{
		{
			prefix: " ",
			want:   `<span class="resource-name-path-current resource-name-path-blank-seg" title="(space) — 1 space character">(space)<span class="sr-only"> — 1 space character</span></span>`,
		},
		{
			prefix: "  ",
			want:   `<span class="resource-name-path-current resource-name-path-blank-seg" title="(space) — 2 space characters">(space)<span class="sr-only"> — 2 space characters</span></span>`,
		},
		{
			prefix: "\n",
			want:   `<span class="resource-name-path-current resource-name-path-blank-seg" title="(whitespace) — 1 whitespace character">(whitespace)<span class="sr-only"> — 1 whitespace character</span></span>`,
		},
		{
			prefix: "\uFEFF",
			want:   `<span class="resource-name-path-current resource-name-path-blank-seg" title="(invisible) — 1 invisible character">(invisible)<span class="sr-only"> — 1 invisible character</span></span>`,
		},
		{
			prefix: "\uFE0F",
			want:   `<span class="resource-name-path-current resource-name-path-blank-seg" title="(invisible) — 1 invisible character">(invisible)<span class="sr-only"> — 1 invisible character</span></span>`,
		},
		{
			prefix: "\u2800",
			want:   `<span class="resource-name-path-current resource-name-path-blank-seg" title="(invisible) — 1 invisible character">(invisible)<span class="sr-only"> — 1 invisible character</span></span>`,
		},
	} {
		if got := RenderActiveNamePrefixHTML(tc.prefix, "/resources"); got != tc.want {
			t.Errorf("RenderActiveNamePrefixHTML(%q) =\n  %s\nwant:\n  %s", tc.prefix, got, tc.want)
		}
	}

	// Variation Selector-16 directory segment renders visible (invisible) label with exact prefix.
	vsPath := "/foo/\uFE0F/bar.jpg"
	detailVS := RenderResourceNamePathHTML(vsPath)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F%EF%B8%8F%2F" class="resource-name-path-link resource-name-path-blank-seg" aria-label="(invisible) — resources starting with /foo/` + "\uFE0F" + `/">(invisible)</a>`,
		`<span class="resource-name-path-leaf">bar.jpg</span>`,
	} {
		if !strings.Contains(detailVS, want) {
			t.Fatalf("detail VS16 path HTML missing %q:\n%s", want, detailVS)
		}
	}

	// Combining Grapheme Joiner directory & Variation Selector leaf: both render (invisible),
	// and card/table mode renders visible Open link for the invisible leaf.
	cgjPath := "/foo/\u034F/bar/\uFE0F"
	detailCGJ := RenderResourceNamePathHTML(cgjPath)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F%CD%8F%2F" class="resource-name-path-link resource-name-path-blank-seg" aria-label="(invisible) — resources starting with /foo/` + "\u034F" + `/">(invisible)</a>`,
		`<span class="resource-name-path-leaf resource-name-path-blank-seg">(invisible)</span>`,
	} {
		if !strings.Contains(detailCGJ, want) {
			t.Fatalf("detail CGJ/VS16 path HTML missing %q:\n%s", want, detailCGJ)
		}
	}
	cardCGJ := RenderResourceNamePathLinkHTML(cgjPath, 15)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F%CD%8F%2F" class="resource-name-path-link resource-name-path-blank-seg"`,
		`href="/resource?id=15" class="resource-name-path-leaf-link resource-name-path-open-link" aria-label="Open /foo/` + "\u034F" + `/bar/` + "\uFE0F" + `" title="Open /foo/` + "\u034F" + `/bar/` + "\uFE0F" + `">Open</a>`,
	} {
		if !strings.Contains(cardCGJ, want) {
			t.Fatalf("card CGJ/VS16 path HTML missing %q:\n%s", want, cardCGJ)
		}
	}

	// Braille Pattern Blank (U+2800) directory segment renders visible (invisible) label with exact prefix.
	braillePath := "/foo/\u2800/file.jpg"
	detailBraille := RenderResourceNamePathHTML(braillePath)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F%E2%A0%80%2F" class="resource-name-path-link resource-name-path-blank-seg" aria-label="(invisible) — resources starting with /foo/` + "\u2800" + `/">(invisible)</a>`,
		`<span class="resource-name-path-leaf">file.jpg</span>`,
	} {
		if !strings.Contains(detailBraille, want) {
			t.Fatalf("detail braille blank path HTML missing %q:\n%s", want, detailBraille)
		}
	}

	// Braille Pattern Blank directory & leaf both render (invisible), and card/table
	// mode renders visible Open link for the invisible leaf.
	brailleBothPath := "/foo/\u2800/bar/\u2800"
	detailBrailleBoth := RenderResourceNamePathHTML(brailleBothPath)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F%E2%A0%80%2F" class="resource-name-path-link resource-name-path-blank-seg" aria-label="(invisible) — resources starting with /foo/` + "\u2800" + `/">(invisible)</a>`,
		`href="/resources?NamePrefix=%2Ffoo%2F%E2%A0%80%2Fbar%2F"`,
		`<span class="resource-name-path-leaf resource-name-path-blank-seg">(invisible)</span>`,
	} {
		if !strings.Contains(detailBrailleBoth, want) {
			t.Fatalf("detail braille blank dir+leaf path HTML missing %q:\n%s", want, detailBrailleBoth)
		}
	}
	cardBrailleBoth := RenderResourceNamePathLinkHTML(brailleBothPath, 16)
	for _, want := range []string{
		`href="/resources?NamePrefix=%2Ffoo%2F%E2%A0%80%2F" class="resource-name-path-link resource-name-path-blank-seg"`,
		`href="/resource?id=16" class="resource-name-path-leaf-link resource-name-path-open-link" aria-label="Open /foo/` + "\u2800" + `/bar/` + "\u2800" + `" title="Open /foo/` + "\u2800" + `/bar/` + "\u2800" + `">Open</a>`,
	} {
		if !strings.Contains(cardBrailleBoth, want) {
			t.Fatalf("card braille blank dir+leaf path HTML missing %q:\n%s", want, cardBrailleBoth)
		}
	}

	// Legitimate emoji with Variation Selector stays visible and does not get blank-seg class.
	emojiPath := "/emoji/\u2764\uFE0F/pic.jpg"
	detailEmoji := RenderResourceNamePathHTML(emojiPath)
	if !strings.Contains(detailEmoji, `href="/resources?NamePrefix=%2Femoji%2F%E2%9D%A4%EF%B8%8F%2F" class="resource-name-path-link" aria-label="`+"\u2764\uFE0F"+` — resources starting with /emoji/`+"\u2764\uFE0F"+`/">`+"\u2764\uFE0F"+`</a>`) {
		t.Fatalf("emoji segment should remain visible without blank-seg class:\n%s", detailEmoji)
	}
	if strings.Contains(detailEmoji, "resource-name-path-blank-seg") {
		t.Fatalf("emoji path must not get blank-seg class:\n%s", detailEmoji)
	}
}

func TestURLQueryAndFragmentSlashesStayInLeaf(t *testing.T) {
	qURL := "https://example.org/a.jpg?next=/other/file"
	gotQ := RenderResourceNamePathHTML(qURL)
	if !strings.Contains(gotQ, `href="/resources?NamePrefix=https%3A%2F%2Fexample.org%2F"`) {
		t.Fatalf("expected example.org link in %s", gotQ)
	}
	if !strings.Contains(gotQ, `<span class="resource-name-path-leaf">a.jpg?next=/other/file</span>`) {
		t.Fatalf("expected query string verbatim in leaf: %s", gotQ)
	}
	if strings.Contains(gotQ, `NamePrefix=https%3A%2F%2Fexample.org%2Fa.jpg`) {
		t.Fatalf("query string slashes must not create directory links: %s", gotQ)
	}

	fragURL := "https://example.org/dir/page#a/b"
	gotFrag := RenderResourceNamePathHTML(fragURL)
	if !strings.Contains(gotFrag, `href="/resources?NamePrefix=https%3A%2F%2Fexample.org%2Fdir%2F"`) {
		t.Fatalf("expected dir link in %s", gotFrag)
	}
	if !strings.Contains(gotFrag, `<span class="resource-name-path-leaf">page#a/b</span>`) {
		t.Fatalf("expected fragment verbatim in leaf: %s", gotFrag)
	}
}
