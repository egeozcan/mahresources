package shortcodes

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"mahresources/mrql"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeGalleryLister struct {
	images []GalleryImage
	total  int64
	err    error
	calls  []GalleryRequest
}

func (f *fakeGalleryLister) list(_ context.Context, req GalleryRequest) ([]GalleryImage, int64, error) {
	f.calls = append(f.calls, req)
	return f.images, f.total, f.err
}

type galleryExecutor struct {
	result *QueryResult
	err    error
	query  string
	opts   QueryOptions
	calls  int
}

func (f *galleryExecutor) exec(_ context.Context, query string, opts QueryOptions) (*QueryResult, error) {
	f.query, f.opts = query, opts
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	r := *f.result
	r.EffectiveQuery = query
	return &r, nil
}

var (
	galleryGroup = MetaShortcodeContext{EntityType: "group", EntityID: 5, ScopeGroupID: 5, ParentGroupID: 3, RootGroupID: 1}
	twoImages    = []GalleryImage{
		{ID: 7, Name: "Beach", Hash: "aa", ContentType: "image/png", Width: 40, Height: 30},
		{ID: 6, Name: `[mrql query="x"] <b>`, Hash: "bb", ContentType: `image/x'"`},
	}
)

func imageItems(images ...GalleryImage) *QueryResult {
	r := &QueryResult{EntityType: "resource", Mode: "flat"}
	for _, img := range images {
		r.Items = append(r.Items, QueryResultItem{EntityType: "resource", EntityID: img.ID, Entity: img})
	}
	return r
}

func renderGallery(ctx context.Context, src string, mc MetaShortcodeContext, f *fakeGalleryLister, e *galleryExecutor) string {
	if f != nil {
		ctx = WithGalleryLister(ctx, f.list)
	}
	if e == nil {
		return Process(ctx, src, mc, nil, nil)
	}
	return Process(ctx, src, mc, nil, e.exec)
}

func TestGalleryMarkup(t *testing.T) {
	f := &fakeGalleryLister{images: twoImages, total: 2}
	out := renderGallery(context.Background(), `[gallery]`, galleryGroup, f, nil)
	assert.Equal(t, `<div class="gallery-shortcode gallery-shortcode--md" x-data data-lightbox-scope>`+
		`<ul class="gallery-shortcode__tiles" role="list" aria-label="Gallery">`+
		`<li><a class="gallery-shortcode__tile" href="/v1/resource/view?id=7&amp;v=aa#image/png"`+
		` @click.prevent="$store.lightbox.openFromClick($event, 7, $el.dataset.contentType)" data-lightbox-item`+
		` data-resource-id="7" data-content-type="image/png" data-resource-name="Beach" data-resource-hash="aa"`+
		` data-resource-width="40" data-resource-height="30">`+
		`<img class="gallery-shortcode__image" src="/v1/resource/preview?id=7&amp;width=96&amp;height=96&amp;v=aa" alt="Beach" width="96" height="96" loading="lazy" decoding="async"></a></li>`+
		`<li><a class="gallery-shortcode__tile" href="/v1/resource/view?id=6&amp;v=bb#image/x&#39;&#34;"`+
		` @click.prevent="$store.lightbox.openFromClick($event, 6, $el.dataset.contentType)" data-lightbox-item`+
		` data-resource-id="6" data-content-type="image/x&#39;&#34;" data-resource-name="[mrql query=&#34;x&#34;] &lt;b&gt;" data-resource-hash="bb"`+
		` data-resource-width="0" data-resource-height="0">`+
		`<img class="gallery-shortcode__image" src="/v1/resource/preview?id=6&amp;width=96&amp;height=96&amp;v=bb" alt="[mrql query=&#34;x&#34;] &lt;b&gt;" width="96" height="96" loading="lazy" decoding="async"></a></li>`+
		`</ul></div>`, out)
	assert.Equal(t, []GalleryRequest{{EntityType: "group", EntityID: 5, Limit: 12}}, f.calls)
}

func TestGalleryOwnImagesOptions(t *testing.T) {
	f := &fakeGalleryLister{images: twoImages, total: 87}
	out := renderGallery(context.Background(), `[gallery limit="2" size="lg" label="Site <photos>"]`, MetaShortcodeContext{EntityType: "note", EntityID: 4}, f, nil)
	assert.Equal(t, []GalleryRequest{{EntityType: "note", EntityID: 4, Limit: 2}}, f.calls)
	assert.Contains(t, out, `gallery-shortcode--lg`)
	assert.Contains(t, out, `width=200&amp;height=200`)
	assert.Contains(t, out, `aria-label="Site &lt;photos&gt;"`)
	assert.Contains(t, out, `<p class="gallery-shortcode__more">Showing 2 of 87</p>`)

	f.total = GalleryTotalCap
	assert.Contains(t, renderGallery(context.Background(), `[gallery]`, galleryGroup, f, nil), "Showing 2 of 1000<")
	f.total = GalleryTotalCap + 1
	assert.Contains(t, renderGallery(context.Background(), `[gallery]`, galleryGroup, f, nil), "Showing 2 of more than 1000<")
}

func TestGalleryEmpty(t *testing.T) {
	f := &fakeGalleryLister{}
	assert.Empty(t, renderGallery(context.Background(), `[gallery]`, galleryGroup, f, nil))
	assert.Equal(t, `<p class="gallery-shortcode__empty">No &lt;photos&gt; yet</p>`,
		renderGallery(context.Background(), `[gallery default="No <photos> yet"]`, galleryGroup, f, nil))
	e := &galleryExecutor{result: imageItems()}
	assert.Equal(t, `<p class="gallery-shortcode__empty">None</p>`,
		renderGallery(context.Background(), `[gallery query="type = resource" default="None"]`, galleryGroup, nil, e))
}

func TestGalleryQuery(t *testing.T) {
	total := int64(40)
	e := &galleryExecutor{result: imageItems(twoImages...)}
	e.result.Total = &total
	f := &fakeGalleryLister{}
	out := renderGallery(context.Background(), `[gallery query='tags = "beach" OR tags = "sea"' limit="2" label="Sea"]`, galleryGroup, f, e)
	assert.Empty(t, f.calls, "query= replaces the entity's own images")
	assert.Equal(t, `type = resource AND (tags = "beach" OR tags = "sea") AND contentType ~ "image/*" ORDER BY created DESC, id DESC`, e.query)
	assert.Equal(t, QueryOptions{Limit: 2, ScopeGroupID: 5, WantTotal: true}, e.opts)
	assert.Equal(t, 2, strings.Count(out, "data-lightbox-item"))
	assert.Contains(t, out, `Showing 2 of 40 <a href="/mrql?q=type+%3D+resource`)
	assert.Contains(t, out, `>View all<span class="sr-only"> in Sea</span></a>`)

	for scope, want := range map[string]uint{"entity": 5, "parent": 3, "root": 1, "global": 0, "12": 12} {
		renderGallery(context.Background(), `[gallery query="type = resource" scope="`+scope+`"]`, galleryGroup, f, e)
		assert.Equal(t, want, e.opts.ScopeGroupID, scope)
	}
}

func TestComposeGalleryQuery(t *testing.T) {
	const img, newest = ` AND contentType ~ "image/*"`, ` ORDER BY created DESC, id DESC`
	for query, want := range map[string]string{
		`type = resource`:                               `(type = resource)` + img + newest,
		`tags = "a" OR name ~ "b*"`:                     `type = resource AND (tags = "a" OR name ~ "b*")` + img + newest,
		`type = resource AND scope != "Trash" SCOPE 12`: `(type = resource AND scope != "Trash")` + img + ` SCOPE 12` + newest,
		`type = "resource" SCOPE 12`:                    `(type = "resource")` + img + ` SCOPE 12` + newest,
		`type = resource AND name ~ "ORDER BY x*" SCOPE "A LIMIT 3" ORDER BY name ASC`:   `(type = resource AND name ~ "ORDER BY x*")` + img + ` SCOPE "A LIMIT 3" ORDER BY name ASC`,
		`type = resource AND SIMILAR TO resource(4) ORDER BY distance ASC`:               `(type = resource AND SIMILAR TO resource(4))` + img + ` ORDER BY distance ASC`,
		`(type = resource AND name = "a") OR (type = note AND name = "b")`:               `type = resource AND ((type = resource AND name = "a") OR (type = note AND name = "b"))` + img + newest,
		`type = resource AND TEXT ~ "beach"`:                                             `(type = resource AND TEXT ~ "beach")` + img + newest,
		`type = resource AND name = "it's" OR type = resource AND contentType = "a/b"  `: `type = resource AND (type = resource AND name = "it's" OR type = resource AND contentType = "a/b")` + img + newest,
	} {
		got, err := composeGalleryQuery(query)
		require.NoError(t, err, query)
		assert.Equal(t, want, got)
		q, err := mrql.Parse(got)
		require.NoError(t, err, got)
		assert.Equal(t, mrql.EntityResource, mrql.ExtractEntityType(q), got)
		assert.NoError(t, mrql.Validate(q), got)
	}
}

// Each problem the page shows is the one the linter reports.
func TestGalleryProblemsMatchLint(t *testing.T) {
	known := KnownFromBuiltins()
	f := &fakeGalleryLister{images: twoImages, total: 2}
	e := &galleryExecutor{result: imageItems(twoImages...)}
	for src, want := range map[string]string{
		`[gallery limit="0"]`:                          "[gallery] limit must be a whole number from 1 to 60",
		`[gallery limit="61"]`:                         "[gallery] limit must be a whole number from 1 to 60",
		`[gallery limit="many"]`:                       "[gallery] limit must be a whole number from 1 to 60",
		`[gallery size="xl"]`:                          `[gallery] size must be "sm", "md" or "lg"`,
		`[gallery scope="parent"]`:                     "[gallery] scope only works with query=",
		`[gallery scope="entity"]`:                     "[gallery] scope only works with query=",
		`[gallery query="type = resource" scope="up"]`: `[gallery] scope must be "entity", "parent", "root", "global" or a group ID`,
		`[gallery]x[/gallery]`:                         "[gallery] has no body; use default= for the empty text, or [mrql] with [thumbnail] for your own layout",
		`[reload][gallery][/reload]`:                   "[gallery] cannot be used inside a [reload] button face",
		`[link][gallery][/link]`:                       "[gallery] cannot be used inside a [link]; its tiles are links of their own",
		`[link to="owner"][conditional path="a" empty="true"][gallery][/conditional][/link]`: "[gallery] cannot be used inside a [link]; its tiles are links of their own",
		`[gallery query="type = note"]`:                                  "[gallery] query must find resources; use type = resource",
		`[gallery query="type = resource LIMIT 5"]`:                      "[gallery] query cannot use LIMIT or OFFSET; use the limit attribute",
		`[gallery query="type = resource OFFSET 5"]`:                     "[gallery] query cannot use LIMIT or OFFSET; use the limit attribute",
		`[gallery query="type = resource COUNT()"]`:                      "[gallery] query lists resources, so it cannot use GROUP BY or aggregates",
		`[gallery query="type = resource GROUP BY contentType COUNT()"]`: "[gallery] query lists resources, so it cannot use GROUP BY or aggregates",
		`[gallery query="type = resource AND name = $n"]`:                "[gallery] query cannot use $parameters",
	} {
		out := renderGallery(context.Background(), src, galleryGroup, f, e)
		assert.NotContains(t, out, "gallery-shortcode", src)
		assert.Contains(t, strings.ReplaceAll(out, "&#34;", `"`), want, src)
		issues := Lint(src, LintOptions{Known: known})
		if issue := findIssue(issues, want); assert.NotNil(t, issue, "%s: %+v", src, issues) {
			assert.Equal(t, want, issue.Message)
			assert.Equal(t, SeverityError, issue.Severity)
			assert.Len(t, issues, 1, "%s: %+v", src, issues)
		}
	}
	assert.Zero(t, e.calls, "a refused gallery runs no query")
	assert.Empty(t, f.calls, "a refused gallery looks nothing up")
	for _, src := range []string{
		`[gallery]`, `[gallery limit="60" size="sm" label="" default=""]`,
		`[gallery query="type = resource" scope="12"]`, `[gallery query='name ~ "a*" ORDER BY name ASC' scope="global"]`,
	} {
		assert.Empty(t, Lint(src, LintOptions{Known: known}), src)
	}
	assert.NotNil(t, findIssue(Lint(`[galery]`, LintOptions{Known: known}), "did you mean [gallery]"))
}

// The MRQL pass sees the query the page runs, with the page's limit; a query
// that does not parse is checked as written.
func TestLintGalleryValidatesTheComposedQuery(t *testing.T) {
	var got []string
	opts := LintOptions{Known: KnownFromBuiltins(), ValidateMRQL: func(q string, o MRQLCheckOptions) error {
		got = append(got, fmt.Sprintf("%d:%s", o.Limit, q))
		if strings.Contains(q, "((") {
			return errors.New("bad")
		}
		return nil
	}}
	assert.Empty(t, Lint(`[gallery query="type = resource" limit="5"][gallery]`, opts))
	src := `[gallery query="type = ((resource"]`
	issue := findIssue(Lint(src, opts), "MRQL error in query: bad")
	if assert.NotNil(t, issue) {
		assert.Contains(t, src[issue.Start:issue.End], "type = ((resource")
	}
	assert.Equal(t, []string{
		`5:(type = resource) AND contentType ~ "image/*" ORDER BY created DESC, id DESC`,
		`12:type = ((resource`,
	}, got)
}

func TestGalleryWithoutOwnImages(t *testing.T) {
	f := &fakeGalleryLister{images: twoImages, total: 2}
	out := renderGallery(context.Background(), `[gallery]`, MetaShortcodeContext{EntityType: "resource", EntityID: 7}, f, nil)
	assert.Contains(t, out, "[gallery] on a resource needs query=; for lookalikes use [similar]")
	for _, typ := range []string{"category", "resource_category", "note_type"} {
		out = renderGallery(context.Background(), `[gallery]`, MetaShortcodeContext{EntityType: typ, EntityID: 7}, f, nil)
		assert.Contains(t, out, "[gallery] needs query= here", typ)
	}
	assert.Empty(t, f.calls)

	e := &galleryExecutor{result: imageItems(twoImages...)}
	out = renderGallery(context.Background(), `[gallery query="type = resource"]`, MetaShortcodeContext{EntityType: "category", EntityID: 7}, nil, e)
	assert.Contains(t, out, "data-lightbox-item")
	assert.Zero(t, e.opts.ScopeGroupID)
}

// A gallery that could not be read never looks like an empty one.
func TestGalleryFailuresAreVisible(t *testing.T) {
	const unavailable = `<!-- mr:gallery unavailable in this context -->`
	src := `[gallery default="No photos"]`
	assert.Equal(t, unavailable, renderGallery(context.Background(), src, galleryGroup, nil, nil))
	for want, err := range map[string]error{
		unavailable: ErrRelationsUnavailable,
		shortcodeErrorMarker("gallery", "inline query budget exceeded (3 per page)"): fmt.Errorf("%w: inline query budget exceeded (3 per page)", ErrRelationsBudget),
		shortcodeErrorMarker("gallery", "lookup timed out"):                          fmt.Errorf("query: %w", context.DeadlineExceeded),
		shortcodeErrorMarker("gallery", "could not load images"):                     errors.New("SELECT secret"),
	} {
		assert.Equal(t, want, renderGallery(context.Background(), src, galleryGroup, &fakeGalleryLister{err: err}, nil))
	}

	src = `[gallery query="type = resource" default="No photos"]`
	assert.Equal(t, unavailable, renderGallery(context.Background(), src, galleryGroup, nil, nil))
	out := renderGallery(context.Background(), src, galleryGroup, nil, &galleryExecutor{err: errors.New("boom")})
	assert.Contains(t, out, "mrql-error")
	assert.Contains(t, out, "boom")
	out = renderGallery(context.Background(), src, galleryGroup, nil, &galleryExecutor{err: ErrQueryUnavailable})
	assert.True(t, strings.HasPrefix(out, "<!-- mr:"), out)
}

func TestGalleryInAHoverCardHasNoLinks(t *testing.T) {
	total := int64(9)
	e := &galleryExecutor{result: imageItems(twoImages...)}
	e.result.Total = &total
	ctx := WithinTooltip(context.Background())
	for _, out := range []string{
		renderGallery(ctx, `[gallery]`, galleryGroup, &fakeGalleryLister{images: twoImages, total: 9}, nil),
		renderGallery(ctx, `[gallery query="type = resource"]`, galleryGroup, nil, e),
	} {
		assert.Equal(t, 2, strings.Count(out, "<img "))
		assert.Contains(t, out, "Showing 2 of 9</p>")
		assert.NotContains(t, out, "<a ")
		assert.NotContains(t, out, "lightbox")
		assert.NotContains(t, out, "x-data")
	}
}

// The lightbox cannot open a second one over itself.
func TestGalleryInTheLightboxPanelLinksToThePages(t *testing.T) {
	out := renderGallery(WithinLightbox(context.Background()), `[gallery]`, galleryGroup, &fakeGalleryLister{images: twoImages, total: 2}, nil)
	assert.Contains(t, out, `<a class="gallery-shortcode__tile" href="/resource?id=7"><img `)
	assert.NotContains(t, out, "lightbox")
	assert.NotContains(t, out, "x-data")
}
