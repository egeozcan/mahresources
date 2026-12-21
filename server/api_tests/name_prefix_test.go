package api_tests

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func namePrefixLookupNames(t *testing.T, tc *TestContext, rawQuery string) []string {
	t.Helper()
	resp := tc.MakeRequest(http.MethodGet, "/v1/resources?"+rawQuery, nil)
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	var rows []struct{ Name string }
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &rows))
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row.Name)
	}
	slices.Sort(names)
	return names
}

func assertNamePrefixLookup(t *testing.T, tc *TestContext) {
	t.Helper()
	require.NoError(t, models.EnsureResourceListIndexes(tc.DB))

	r1 := tc.CreateDummyResource(t, "/foo/bar/fizz/buzz/1.jpg")
	tc.CreateDummyResource(t, "/foo/bar/other/2.jpg")
	tc.CreateDummyResource(t, "/foo/bar0/3.jpg")
	tc.CreateDummyResource(t, "/foo/baz/4.jpg")
	tc.CreateDummyResource(t, "/FOO/bar/5.jpg")
	tc.CreateDummyResource(t, "/foo/100%_a/6.jpg")
	tc.CreateDummyResource(t, "/foo/1000Xa/7.jpg")
	rTrailing := tc.CreateDummyResource(t, "/trail/dir/")
	rPlain := tc.CreateDummyResource(t, "plain-file.jpg")

	assert.Equal(t, []string{
		"/foo/bar/fizz/buzz/1.jpg",
		"/foo/bar/other/2.jpg",
	}, namePrefixLookupNames(t, tc, "NamePrefix="+url.QueryEscape("/foo/bar/")))

	// Case-insensitive query key (?namePrefix=...) works the same as ?NamePrefix=...
	assert.Equal(t, []string{
		"/foo/bar/fizz/buzz/1.jpg",
		"/foo/bar/other/2.jpg",
	}, namePrefixLookupNames(t, tc, "namePrefix="+url.QueryEscape("/foo/bar/")))

	// LIKE wildcards in NamePrefix match literally.
	assert.Equal(t, []string{
		"/foo/100%_a/6.jpg",
	}, namePrefixLookupNames(t, tc, "NamePrefix="+url.QueryEscape("/foo/100%_a/")))

	// Detail page renders clickable path links in <h1> and metadata card.
	r1ID := strconv.FormatUint(uint64(r1.ID), 10)
	detailResp := tc.MakeRequest(http.MethodGet, "/resource?id="+r1ID, nil)
	require.Equal(t, http.StatusOK, detailResp.Code)
	detailHTML := detailResp.Body.String()
	assert.Contains(t, detailHTML, `href="/resources?NamePrefix=%2Ffoo%2F"`)
	assert.Contains(t, detailHTML, `href="/resources?NamePrefix=%2Ffoo%2Fbar%2F"`)
	assert.Contains(t, detailHTML, `href="/resources?NamePrefix=%2Ffoo%2Fbar%2Ffizz%2F"`)
	assert.Contains(t, detailHTML, `href="/resources?NamePrefix=%2Ffoo%2Fbar%2Ffizz%2Fbuzz%2F"`)
	assert.Contains(t, detailHTML, `data-raw-name="/foo/bar/fizz/buzz/1.jpg"`)
	assert.Contains(t, detailHTML, `data-raw-name-json="&quot;/foo/bar/fizz/buzz/1.jpg&quot;"`)
	assert.Contains(t, detailHTML, `data-resource-path-heading="true"`)

	// CR, LF, CRLF, and valid U+FFFD names emit lossless JSON-escaped
	// data-raw-name-json on both <inline-edit> and metadata [data-entity-field="name"].
	for _, tcName := range []struct {
		raw      string
		wantAttr string
	}{
		{raw: "foo\r", wantAttr: `data-raw-name-json="&quot;foo\r&quot;"`},
		{raw: "foo\n", wantAttr: `data-raw-name-json="&quot;foo\n&quot;"`},
		{raw: "foo\r\n", wantAttr: `data-raw-name-json="&quot;foo\r\n&quot;"`},
		{raw: "foo\uFFFD", wantAttr: `data-raw-name-json="&quot;foo` + "\uFFFD" + `&quot;"`},
	} {
		rSpecial := tc.CreateDummyResource(t, tcName.raw)
		specialResp := tc.MakeRequest(http.MethodGet, "/resource?id="+strconv.FormatUint(uint64(rSpecial.ID), 10), nil)
		require.Equal(t, http.StatusOK, specialResp.Code)
		specialHTML := specialResp.Body.String()
		assert.Contains(t, specialHTML, tcName.wantAttr, "missing exact JSON-escaped raw name for %q", tcName.raw)
		assert.Equal(t, 2, strings.Count(specialHTML, tcName.wantAttr), "expected data-raw-name-json on both heading inline-edit and metadata card for %q", tcName.raw)
	}

	// Non-path resource detail page does not render path links, but still carries
	// data-resource-path-heading so a plain->path inline rename renders links in place.
	rPlainID := strconv.FormatUint(uint64(rPlain.ID), 10)
	plainResp := tc.MakeRequest(http.MethodGet, "/resource?id="+rPlainID, nil)
	require.Equal(t, http.StatusOK, plainResp.Code)
	plainHTML := plainResp.Body.String()
	assert.NotContains(t, plainHTML, "resource-name-path-link")
	assert.Contains(t, plainHTML, `data-resource-path-heading="true"`)

	// Filtered list page shows only matching resources, sidebar input value, and prefix bar.
	listResp := tc.MakeRequest(http.MethodGet, "/resources?NamePrefix="+url.QueryEscape("/foo/bar/"), nil)
	require.Equal(t, http.StatusOK, listResp.Code)
	listHTML := listResp.Body.String()
	assert.Contains(t, listHTML, `data-testid="name-prefix-bar"`)
	assert.Contains(t, listHTML, `name="NamePrefix"`)
	assert.Contains(t, listHTML, `value="/foo/bar/"`)
	assert.Contains(t, listHTML, `href="/resources?NamePrefix=%2Ffoo%2F"`)
	assert.Contains(t, listHTML, `href="/resource?id=`+r1ID+`"`)
	assert.NotContains(t, listHTML, "plain-file.jpg")
	assert.NotContains(t, listHTML, "/foo/baz/4.jpg")

	// Trailing-slash resource card keeps EVERY directory segment linking to
	// NamePrefix and renders a separate Open link to /resource?id=<id>.
	rTrailingID := strconv.FormatUint(uint64(rTrailing.ID), 10)
	trailResp := tc.MakeRequest(http.MethodGet, "/resources?NamePrefix="+url.QueryEscape("/trail/"), nil)
	require.Equal(t, http.StatusOK, trailResp.Code)
	trailHTML := trailResp.Body.String()
	assert.Contains(t, trailHTML, `href="/resources?NamePrefix=%2Ftrail%2Fdir%2F"`)
	assert.Contains(t, trailHTML, `href="/resource?id=`+rTrailingID+`" class="resource-name-path-leaf-link resource-name-path-open-link" aria-label="Open /trail/dir/" title="Open /trail/dir/">Open</a>`)

	// .body fragment requests (e.g. timeline preview) do not duplicate the prefix
	// bar, initialize a second mrqlBar, or emit /resources.body?NamePrefix=... links.
	bodyResp := tc.MakeRequest(http.MethodGet, "/resources.body?NamePrefix="+url.QueryEscape("/foo/bar/"), nil)
	require.Equal(t, http.StatusOK, bodyResp.Code)
	bodyHTML := bodyResp.Body.String()
	assert.NotContains(t, bodyHTML, `data-testid="name-prefix-bar"`)
	assert.NotContains(t, bodyHTML, `class="mrql-bar`)
	assert.NotContains(t, bodyHTML, `x-data="mrqlBar(`)
	assert.NotContains(t, bodyHTML, `/resources.body?NamePrefix=`)

	// Details table view renders clickable path links, prefix bar, and preserves
	// unrelated active filters (dropping page) on parent prefix links.
	detailsResp := tc.MakeRequest(http.MethodGet, "/resources/details?NamePrefix="+url.QueryEscape("/foo/bar/")+"&Name=file&OwnerId=7&page=1", nil)
	require.Equal(t, http.StatusOK, detailsResp.Code)
	detailsHTML := detailsResp.Body.String()
	assert.Contains(t, detailsHTML, `data-testid="name-prefix-bar"`)
	assert.Contains(t, detailsHTML, `href="/resources/details?Name=file&amp;NamePrefix=%2Ffoo%2F&amp;OwnerId=7"`)
	assert.NotContains(t, detailsHTML, `NamePrefix=%2Ffoo%2F&amp;OwnerId=7&amp;page=`)

	// Plain details list without extra filters still emits clean parent link and card links.
	detailsSimpleResp := tc.MakeRequest(http.MethodGet, "/resources/details?NamePrefix="+url.QueryEscape("/foo/bar/"), nil)
	require.Equal(t, http.StatusOK, detailsSimpleResp.Code)
	detailsSimpleHTML := detailsSimpleResp.Body.String()
	assert.Contains(t, detailsSimpleHTML, `href="/resources/details?NamePrefix=%2Ffoo%2F"`)
	assert.Contains(t, detailsSimpleHTML, `href="/resources?NamePrefix=%2Ffoo%2Fbar%2Ffizz%2F"`)

	// Contact-sheet (/resources/simple) keeps a single direct link in card captions
	// while providing an accessible popover disclosure outside .card-header (so touch
	// users can tap it without hover) for path-like names, and zero popover markup
	// for non-path names.
	simpleResp := tc.MakeRequest(http.MethodGet, "/resources/simple?NamePrefix="+url.QueryEscape("/foo/bar/"), nil)
	require.Equal(t, http.StatusOK, simpleResp.Code)
	simpleHTML := simpleResp.Body.String()
	assert.Contains(t, simpleHTML, `data-testid="name-prefix-bar"`)
	assert.Contains(t, simpleHTML, `href="/resources/simple?NamePrefix=%2Ffoo%2F"`)
	assert.Contains(t, simpleHTML, `<a href="/resource?id=`+r1ID+`" title="/foo/bar/fizz/buzz/1.jpg">/foo/bar/fizz/buzz/1.jpg</a>`)
	assert.Contains(t, simpleHTML, `popovertarget="resource-path-popover-`+r1ID+`" class="resource-name-path-simple-trigger"`)
	assert.Contains(t, simpleHTML, `<div id="resource-path-popover-`+r1ID+`" popover="auto" class="resource-name-path-popover"`)
	assert.Contains(t, simpleHTML, `href="/resources?NamePrefix=%2Ffoo%2Fbar%2Ffizz%2F"`)
	// Verify trigger sits outside the card's own </header> as a direct sibling of the popover.
	cardLinkNeedle := `<a href="/resource?id=` + r1ID + `" title="/foo/bar/fizz/buzz/1.jpg">`
	cardLinkIdx := strings.Index(simpleHTML, cardLinkNeedle)
	require.Greater(t, cardLinkIdx, 0)
	relHeaderClose := strings.Index(simpleHTML[cardLinkIdx:], `</header>`)
	require.Greater(t, relHeaderClose, 0)
	cardHeaderCloseIdx := cardLinkIdx + relHeaderClose
	triggerIdx := strings.Index(simpleHTML, `popovertarget="resource-path-popover-`+r1ID+`"`)
	popoverIdx := strings.Index(simpleHTML, `<div id="resource-path-popover-`+r1ID+`"`)
	require.Greater(t, triggerIdx, cardHeaderCloseIdx, "simple path trigger must render outside the card's </header>")
	require.Greater(t, popoverIdx, triggerIdx, "simple path popover must follow trigger")

	simplePlainResp := tc.MakeRequest(http.MethodGet, "/resources/simple?Name="+url.QueryEscape("plain-file.jpg"), nil)
	require.Equal(t, http.StatusOK, simplePlainResp.Code)
	simplePlainHTML := simplePlainResp.Body.String()
	assert.Contains(t, simplePlainHTML, `<a href="/resource?id=`+rPlainID+`" title="plain-file.jpg">plain-file.jpg</a>`)
	assert.NotContains(t, simplePlainHTML, `resource-path-popover-`+rPlainID)
	assert.NotContains(t, simplePlainHTML, `resource-name-path-simple-trigger`)

	// Non-path whitespace-only and invisible active NamePrefix values render visible
	// labels in the active prefix bar rather than 0px empty spans.
	for _, blankCase := range []struct {
		query string
		want  string
	}{
		{
			query: "NamePrefix=%20%20",
			want:  `<span class="resource-name-path-current resource-name-path-blank-seg" title="(space) — 2 space characters">(space)<span class="sr-only"> — 2 space characters</span></span>`,
		},
		{
			query: "NamePrefix=%0A",
			want:  `<span class="resource-name-path-current resource-name-path-blank-seg" title="(whitespace) — 1 whitespace character">(whitespace)<span class="sr-only"> — 1 whitespace character</span></span>`,
		},
		{
			query: "NamePrefix=%EF%BB%BF",
			want:  `<span class="resource-name-path-current resource-name-path-blank-seg" title="(invisible) — 1 invisible character">(invisible)<span class="sr-only"> — 1 invisible character</span></span>`,
		},
	} {
		blankResp := tc.MakeRequest(http.MethodGet, "/resources?"+blankCase.query, nil)
		require.Equal(t, http.StatusOK, blankResp.Code)
		blankHTML := blankResp.Body.String()
		assert.Contains(t, blankHTML, `data-testid="name-prefix-bar"`, blankCase.query)
		assert.Contains(t, blankHTML, blankCase.want, blankCase.query)
	}

	// Invalid CustomDetailTitle fallback on a resource still renders path links.
	badCat := models.ResourceCategory{
		Name:              "InvalidTitleCat",
		CustomDetailTitle: "<div>disallowed block markup</div>",
	}
	require.NoError(t, tc.DB.Create(&badCat).Error)
	rBadTitle := tc.CreateDummyResource(t, "/fallback/custom/item.jpg")
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", rBadTitle.ID).Update("resource_category_id", badCat.ID).Error)
	badTitleResp := tc.MakeRequest(http.MethodGet, "/resource?id="+strconv.FormatUint(uint64(rBadTitle.ID), 10), nil)
	require.Equal(t, http.StatusOK, badTitleResp.Code)
	badTitleHTML := badTitleResp.Body.String()
	assert.Contains(t, badTitleHTML, `href="/resources?NamePrefix=%2Ffallback%2F"`)
	assert.Contains(t, badTitleHTML, `href="/resources?NamePrefix=%2Ffallback%2Fcustom%2F"`)
}

func TestNamePrefixFilterAndPathLinks(t *testing.T) {
	assertNamePrefixLookup(t, SetupTestEnv(t))
}

func TestNamePrefixBodyFragmentsSuppressMRQLBar(t *testing.T) {
	tc := SetupTestEnv(t)
	tc.CreateDummyResource(t, "/foo/bar/sample.jpg")

	query := "?NamePrefix=" + url.QueryEscape("/foo/bar/")
	for _, route := range []string{"/resources", "/resources/details", "/resources/simple", "/resources/timeline"} {
		bodyResp := tc.MakeRequest(http.MethodGet, route+".body"+query, nil)
		require.Equal(t, http.StatusOK, bodyResp.Code, "body route %s", route)
		bodyHTML := bodyResp.Body.String()
		assert.NotContains(t, bodyHTML, `data-testid="name-prefix-bar"`, "body route %s", route)
		assert.NotContains(t, bodyHTML, `class="mrql-bar`, "body route %s", route)
		assert.NotContains(t, bodyHTML, `x-data="mrqlBar(`, "body route %s", route)

		fullResp := tc.MakeRequest(http.MethodGet, route+query, nil)
		require.Equal(t, http.StatusOK, fullResp.Code, "full route %s", route)
		fullHTML := fullResp.Body.String()
		assert.Contains(t, fullHTML, `data-testid="name-prefix-bar"`, "full route %s", route)
		assert.Contains(t, fullHTML, `class="mrql-bar`, "full route %s", route)
		assert.Contains(t, fullHTML, `x-data="mrqlBar(`, "full route %s", route)
	}
}

func TestNamePrefixRespectsGroupSubtreeScope(t *testing.T) {
	tc := SetupTestEnv(t)
	allowedGroup := tc.CreateDummyGroup("allowed")
	outsideGroup := tc.CreateDummyGroup("outside")

	rInside := tc.CreateDummyResource(t, "/shared/path/in.jpg")
	rOutside := tc.CreateDummyResource(t, "/shared/path/out.jpg")
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", rInside.ID).Update("owner_id", allowedGroup.ID).Error)
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", rOutside.ID).Update("owner_id", outsideGroup.ID).Error)

	scoped := scopedTo(t, tc, allowedGroup.ID)
	got, err := scoped.GetResources(0, 50, &query_models.ResourceSearchQuery{NamePrefix: "/shared/path/"})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, rInside.ID, got[0].ID)

	count, err := scoped.GetResourceCount(&query_models.ResourceSearchQuery{NamePrefix: "/shared/path/"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}
