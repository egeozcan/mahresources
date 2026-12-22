package shortcodes

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

type thumbResource struct {
	ID          uint
	Name        string
	Hash        string
	ContentType string
	Width       uint
	Height      uint
}

func thumbCtx(r thumbResource) MetaShortcodeContext {
	return MetaShortcodeContext{EntityType: "resource", EntityID: r.ID, Entity: r}
}

var beach = thumbResource{ID: 7, Name: "Beach", Hash: "a+b", Width: 4000, Height: 3000}

func TestThumbnailMarkup(t *testing.T) {
	const tail = ` loading="lazy" decoding="async"`
	for _, tc := range []struct {
		name, src string
		resource  thumbResource
		want      string
	}{
		{"default is md", `[thumbnail]`, beach,
			`<img class="mr-thumbnail" src="/v1/resource/preview?id=7&amp;height=96&amp;v=a%2Bb" alt="Beach" height="96" width="128"` + tail + ` style="height:96px">`},
		{"named size", `[thumbnail size="lg"]`, beach,
			`<img class="mr-thumbnail" src="/v1/resource/preview?id=7&amp;height=200&amp;v=a%2Bb" alt="Beach" height="200" width="267"` + tail + ` style="height:200px">`},
		{"exact height, own alt", `[thumbnail height="30" alt="Our cover <1>"]`, beach,
			`<img class="mr-thumbnail" src="/v1/resource/preview?id=7&amp;height=30&amp;v=a%2Bb" alt="Our cover &lt;1&gt;" height="30" width="40"` + tail + ` style="height:30px">`},
		{"decorative", `[thumbnail size="sm" alt=""]`, beach,
			`<img class="mr-thumbnail" src="/v1/resource/preview?id=7&amp;height=48&amp;v=a%2Bb" alt="" height="48" width="64"` + tail + ` style="height:48px">`},
		{"no dimensions, no name", `[thumbnail]`, thumbResource{ID: 9, Name: "  "},
			`<img class="mr-thumbnail" src="/v1/resource/preview?id=9&amp;height=96&amp;v=" alt="Resource 9" height="96"` + tail + ` style="height:96px">`},
		{"a very narrow picture keeps a width", `[thumbnail height="16"]`, thumbResource{ID: 9, Name: "Line", Width: 1, Height: 9000},
			`<img class="mr-thumbnail" src="/v1/resource/preview?id=9&amp;height=16&amp;v=" alt="Line" height="16" width="1"` + tail + ` style="height:16px">`},
		{"name is escaped and not expanded", `[thumbnail]`, thumbResource{ID: 9, Name: `"><b>[property path="Name"]`},
			`<img class="mr-thumbnail" src="/v1/resource/preview?id=9&amp;height=96&amp;v=" alt="&#34;&gt;&lt;b&gt;[property path=&#34;Name&#34;]" height="96"` + tail + ` style="height:96px">`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, Process(context.Background(), tc.src, thumbCtx(tc.resource), nil, nil))
		})
	}
}

func TestThumbnailNeedsAResource(t *testing.T) {
	for _, typ := range []string{"group", "note", "category", "resource_category", "note_type"} {
		out := Process(context.Background(), `[thumbnail]`, MetaShortcodeContext{EntityType: typ, EntityID: 3}, nil, nil)
		assert.Equal(t, shortcodeErrorMarker("thumbnail", "[thumbnail] shows a resource; for a query, add type = resource"), out, typ)
	}
}

// It is one phrasing element, so the places a card or list cannot go take it.
func TestThumbnailPlacement(t *testing.T) {
	assert.Contains(t, Process(context.Background(), `[link][thumbnail][/link]`, thumbCtx(beach), nil, nil),
		`<a href="/resource?id=7"><img class="mr-thumbnail"`)
	assert.Contains(t, Process(context.Background(), `[reload][thumbnail][/reload]`, thumbCtx(beach), nil, nil), `<img class="mr-thumbnail"`)
	assert.Contains(t, Process(WithinTooltip(context.Background()), `[thumbnail]`, thumbCtx(beach), nil, nil), `<img class="mr-thumbnail"`)
	for _, mc := range []MetaShortcodeContext{thumbCtx(beach), {EntityType: "note", EntityID: 3}} {
		assert.Equal(t, `<!-- mr:thumbnail unavailable in this context -->`,
			Process(WithPublicSharePage(context.Background()), `[thumbnail]`, mc, nil, nil))
	}
}

func TestThumbnailInAnMRQLBody(t *testing.T) {
	f := &fakeSimilarExecutor{result: flat(QueryResultItem{EntityType: "resource", EntityID: 7, Entity: beach})}
	out := Process(context.Background(), `[mrql query="type = resource"][link][thumbnail size="sm"][/link][/mrql]`, MetaShortcodeContext{EntityType: "group", EntityID: 1}, nil, f.exec)
	assert.Contains(t, out, `<a href="/resource?id=7"><img class="mr-thumbnail" src="/v1/resource/preview?id=7&amp;height=48`)
}

func TestThumbnailProblemsMatchLint(t *testing.T) {
	known := KnownFromBuiltins()
	for src, want := range map[string]string{
		`[thumbnail size="xl"]`:             `[thumbnail] size must be "sm", "md" or "lg"`,
		`[thumbnail height="15"]`:           "[thumbnail] height must be a whole number from 16 to 1024",
		`[thumbnail height="1025"]`:         "[thumbnail] height must be a whole number from 16 to 1024",
		`[thumbnail height="96px"]`:         "[thumbnail] height must be a whole number from 16 to 1024",
		`[thumbnail size="sm" height="50"]`: "[thumbnail] takes size or height, not both",
	} {
		assert.Equal(t, shortcodeErrorMarker("thumbnail", want), Process(context.Background(), src, thumbCtx(beach), nil, nil), src)
		if issue := findIssue(Lint(src, LintOptions{Known: known}), want); assert.NotNil(t, issue, src) {
			assert.Equal(t, SeverityError, issue.Severity)
		}
	}
	for _, src := range []string{
		`[thumbnail]`, `[thumbnail size=""]`, `[thumbnail height="16"]`, `[thumbnail height="1024" alt=""]`,
		`[thumbnail alt="" size="sm"] <b>[property path="Name"]</b>`,
		`[reload][thumbnail][/reload]`,
	} {
		assert.Empty(t, Lint(src, LintOptions{Known: known}), src)
	}
	assert.NotNil(t, findIssue(Lint(`[thumbnal]`, LintOptions{Known: known}), "did you mean [thumbnail]"))
}

func TestLintLinkAroundADecorativeThumbnail(t *testing.T) {
	known := KnownFromBuiltins()
	const want = "the link has no accessible name"
	for _, src := range []string{`[link][thumbnail alt=""][/link]`, "[link to=\"owner\"]\n  [thumbnail size=\"sm\" alt=\"\"]\n[/link]"} {
		if issue := findIssue(Lint(src, LintOptions{Known: known}), want); assert.NotNil(t, issue, src) {
			assert.Equal(t, SeverityWarning, issue.Severity)
			assert.Contains(t, src[issue.Start:issue.End], "[thumbnail")
		}
	}
	for _, src := range []string{
		`[link][thumbnail][/link]`, `[link][thumbnail alt="Cover"][/link]`,
		`[link][thumbnail alt=""] Cover[/link]`, `[link][thumbnail alt=""][property path="Name"][/link]`,
		`[link][/link][thumbnail alt=""]`,
	} {
		assert.Nil(t, findIssue(Lint(src, LintOptions{Known: known}), want), src)
	}
}
