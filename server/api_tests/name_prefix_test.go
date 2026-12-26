package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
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
	assert.Contains(t, simpleHTML, `<a href="/resource?id=`+r1ID+`" data-resource-simple-caption="true" data-resource-path-id="`+r1ID+`" title="/foo/bar/fizz/buzz/1.jpg">/foo/bar/fizz/buzz/1.jpg</a>`)
	assert.Contains(t, simpleHTML, `popovertarget="resource-path-popover-`+r1ID+`" class="resource-name-path-simple-trigger"`)
	assert.Contains(t, simpleHTML, `<div id="resource-path-popover-`+r1ID+`" popover="auto" class="resource-name-path-popover"`)
	assert.Contains(t, simpleHTML, `href="/resources?NamePrefix=%2Ffoo%2Fbar%2Ffizz%2F"`)
	// Verify trigger sits outside the card's own </header> as a direct sibling of the popover.
	cardLinkNeedle := `<a href="/resource?id=` + r1ID + `" data-resource-simple-caption="true" data-resource-path-id="` + r1ID + `" title="/foo/bar/fizz/buzz/1.jpg">`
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
	assert.Contains(t, simplePlainHTML, `<a href="/resource?id=`+rPlainID+`" data-resource-simple-caption="true" data-resource-path-id="`+rPlainID+`" title="plain-file.jpg">plain-file.jpg</a>`)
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

func TestNamePrefixLargeIDFiltersBoundary(t *testing.T) {
	tc := SetupTestEnv(t)

	rFoo1 := tc.CreateDummyResource(t, "/foo/one.jpg")
	rFoo2 := tc.CreateDummyResource(t, "/foo/two.jpg")

	// Build an over-limit query string with NamePrefix=/other/ + 10,000 Ids params
	// (exceeds Go 1.27's default 10,000 query parameter limit in url.ParseQuery).
	var overLimit strings.Builder
	overLimit.WriteString("NamePrefix=" + url.QueryEscape("/other/"))
	for i := 1; i <= 10000; i++ {
		fmt.Fprintf(&overLimit, "&Ids=%d", i)
	}
	overLimitQuery := overLimit.String()
	malformedQuery := "NamePrefix=" + url.QueryEscape("/other/") + "&bad=%ZZ"

	t.Run("over-limit and malformed query strings fail closed with HTTP 400 across all resource endpoints", func(t *testing.T) {
		for _, tcQuery := range []struct {
			name string
			raw  string
		}{
			{name: "10001 params", raw: overLimitQuery},
			{name: "malformed escape", raw: malformedQuery},
		} {
			for _, endpoint := range []struct {
				path   string
				accept string
			}{
				{path: "/v1/resources", accept: "application/json"},
				{path: "/v1/resources/timeline", accept: "application/json"},
				{path: "/resources.json", accept: "application/json"},
				{path: "/resources", accept: "text/html"},
				{path: "/resources/timeline", accept: "text/html"},
				{path: "/v1/resource/view", accept: "application/json"},
			} {
				req := httptest.NewRequest(http.MethodGet, endpoint.path, nil)
				req.URL.RawQuery = tcQuery.raw
				req.Header.Set("Accept", endpoint.accept)
				rr := httptest.NewRecorder()
				tc.Router.ServeHTTP(rr, req)

				assert.Equal(t, http.StatusBadRequest, rr.Code, "%s on %s must return 400, got %d (body snippet: %.200s)", tcQuery.name, endpoint.path, rr.Code, rr.Body.String())
				assert.NotContains(t, rr.Body.String(), "/foo/one.jpg", "%s on %s must never leak unfiltered /foo/ resources", tcQuery.name, endpoint.path)
			}
		}
	})

	// Build a >10,000-ID slice containing rFoo1.ID plus 10,004 non-existent IDs (not rFoo2.ID).
	largeIDs := make([]uint, 0, 10005)
	largeIDs = append(largeIDs, rFoo1.ID)
	idStrings := make([]string, 0, 10005)
	idStrings = append(idStrings, strconv.FormatUint(uint64(rFoo1.ID), 10))
	for i := uint(0); i < 10004; i++ {
		id := uint(1000000) + i
		largeIDs = append(largeIDs, id)
		idStrings = append(idStrings, strconv.FormatUint(uint64(id), 10))
	}
	commaIDs := strings.Join(idStrings, ",")
	_ = rFoo2

	t.Run("valid >10000 IDs via JSON body on /v1/resources honors NamePrefix", func(t *testing.T) {
		rrOther := tc.MakeRequest(http.MethodGet, "/v1/resources", map[string]any{
			"NamePrefix": "/other/",
			"Ids":        largeIDs,
		})
		require.Equal(t, http.StatusOK, rrOther.Code, rrOther.Body.String())
		var otherItems []models.Resource
		require.NoError(t, json.Unmarshal(rrOther.Body.Bytes(), &otherItems))
		assert.Empty(t, otherItems, "NamePrefix=/other/ must return 0 matches, not /foo/ resources")

		rrFoo := tc.MakeRequest(http.MethodGet, "/v1/resources", map[string]any{
			"NamePrefix": "/foo/",
			"Ids":        largeIDs,
		})
		require.Equal(t, http.StatusOK, rrFoo.Code, rrFoo.Body.String())
		var fooItems []models.Resource
		require.NoError(t, json.Unmarshal(rrFoo.Body.Bytes(), &fooItems))
		require.Len(t, fooItems, 1)
		assert.Equal(t, rFoo1.ID, fooItems[0].ID)
	})

	t.Run("valid >10000 IDs via comma-separated Ids works on /v1/resources and /resources.json", func(t *testing.T) {
		// /v1/resources with /other/ -> 0 matches
		rrAPIOther := tc.MakeRequest(http.MethodGet, "/v1/resources?NamePrefix="+url.QueryEscape("/other/")+"&Ids="+commaIDs, nil)
		require.Equal(t, http.StatusOK, rrAPIOther.Code, rrAPIOther.Body.String())
		var apiOther []models.Resource
		require.NoError(t, json.Unmarshal(rrAPIOther.Body.Bytes(), &apiOther))
		assert.Empty(t, apiOther)

		// /v1/resources with /foo/ -> only rFoo1 (not rFoo2)
		rrAPIFoo := tc.MakeRequest(http.MethodGet, "/v1/resources?NamePrefix="+url.QueryEscape("/foo/")+"&Ids="+commaIDs, nil)
		require.Equal(t, http.StatusOK, rrAPIFoo.Code, rrAPIFoo.Body.String())
		var apiFoo []models.Resource
		require.NoError(t, json.Unmarshal(rrAPIFoo.Body.Bytes(), &apiFoo))
		require.Len(t, apiFoo, 1)
		assert.Equal(t, rFoo1.ID, apiFoo[0].ID)

		// /resources.json with /other/ -> 0 matches
		rrTplOther := tc.MakeRequest(http.MethodGet, "/resources.json?NamePrefix="+url.QueryEscape("/other/")+"&Ids="+commaIDs, nil)
		require.Equal(t, http.StatusOK, rrTplOther.Code, rrTplOther.Body.String())
		var tplOther struct {
			Resources  []models.Resource `json:"resources"`
			TotalCount int64             `json:"totalCount"`
		}
		require.NoError(t, json.Unmarshal(rrTplOther.Body.Bytes(), &tplOther))
		assert.Empty(t, tplOther.Resources)
		assert.Equal(t, int64(0), tplOther.TotalCount)

		// /resources.json with /foo/ -> only rFoo1 (not rFoo2)
		rrTplFoo := tc.MakeRequest(http.MethodGet, "/resources.json?NamePrefix="+url.QueryEscape("/foo/")+"&Ids="+commaIDs, nil)
		require.Equal(t, http.StatusOK, rrTplFoo.Code, rrTplFoo.Body.String())
		var tplFoo struct {
			Resources  []models.Resource `json:"resources"`
			TotalCount int64             `json:"totalCount"`
		}
		require.NoError(t, json.Unmarshal(rrTplFoo.Body.Bytes(), &tplFoo))
		require.Len(t, tplFoo.Resources, 1)
		assert.Equal(t, rFoo1.ID, tplFoo.Resources[0].ID)
		assert.Equal(t, int64(1), tplFoo.TotalCount)

		// /v1/resources/timeline with /other/ -> 0 total across buckets
		rrTimelineOther := tc.MakeRequest(http.MethodGet, "/v1/resources/timeline?granularity=monthly&columns=3&NamePrefix="+url.QueryEscape("/other/")+"&Ids="+commaIDs, nil)
		require.Equal(t, http.StatusOK, rrTimelineOther.Code, rrTimelineOther.Body.String())
		var tlOther models.TimelineResponse
		require.NoError(t, json.Unmarshal(rrTimelineOther.Body.Bytes(), &tlOther))
		var tlOtherTotal int64
		for _, b := range tlOther.Buckets {
			tlOtherTotal += b.Created
		}
		assert.Equal(t, int64(0), tlOtherTotal, "timeline with NamePrefix=/other/ must count 0 resources")

		// /v1/resources/timeline with /foo/ -> exactly 1 (rFoo1, not rFoo2)
		rrTimelineFoo := tc.MakeRequest(http.MethodGet, "/v1/resources/timeline?granularity=monthly&columns=3&NamePrefix="+url.QueryEscape("/foo/")+"&Ids="+commaIDs, nil)
		require.Equal(t, http.StatusOK, rrTimelineFoo.Code, rrTimelineFoo.Body.String())
		var tlFoo models.TimelineResponse
		require.NoError(t, json.Unmarshal(rrTimelineFoo.Body.Bytes(), &tlFoo))
		var tlFooTotal int64
		for _, b := range tlFoo.Buckets {
			tlFooTotal += b.Created
		}
		assert.Equal(t, int64(1), tlFooTotal, "timeline with NamePrefix=/foo/ and comma-separated Ids must count only rFoo1")
	})
}

func TestNamePrefixGETContentTypeDispatchStrict(t *testing.T) {
	tc := SetupTestEnv(t)

	rFoo1 := tc.CreateDummyResource(t, "/foo/one.jpg")
	rFoo2 := tc.CreateDummyResource(t, "/foo/two.jpg")
	_ = rFoo2

	var overLimit strings.Builder
	overLimit.WriteString("NamePrefix=" + url.QueryEscape("/other/"))
	for i := 1; i <= 10000; i++ {
		fmt.Fprintf(&overLimit, "&Ids=%d", i)
	}
	overLimitQuery := overLimit.String()

	largeIDs := make([]uint, 0, 10005)
	largeIDs = append(largeIDs, rFoo1.ID)
	for i := uint(0); i < 10004; i++ {
		largeIDs = append(largeIDs, uint(1000000)+i)
	}

	t.Run("bodyless GET honors NamePrefix regardless of Content-Type", func(t *testing.T) {
		for _, ct := range []string{
			"application/x-www-form-urlencoded",
			"multipart/form-data",
			"application/json",
		} {
			// /other/ -> 0 matches
			reqOther := httptest.NewRequest(http.MethodGet, "/v1/resources?NamePrefix="+url.QueryEscape("/other/"), nil)
			reqOther.Header.Set("Content-Type", ct)
			reqOther.Header.Set("Accept", "application/json")
			rrOther := httptest.NewRecorder()
			tc.Router.ServeHTTP(rrOther, reqOther)
			require.Equal(t, http.StatusOK, rrOther.Code, "ct=%s body=%s", ct, rrOther.Body.String())
			var otherItems []models.Resource
			require.NoError(t, json.Unmarshal(rrOther.Body.Bytes(), &otherItems))
			assert.Empty(t, otherItems, "ct=%s must honor NamePrefix=/other/ and not return /foo/ resources", ct)

			// /foo/ -> 2 matches
			reqFoo := httptest.NewRequest(http.MethodGet, "/v1/resources?NamePrefix="+url.QueryEscape("/foo/"), nil)
			reqFoo.Header.Set("Content-Type", ct)
			reqFoo.Header.Set("Accept", "application/json")
			rrFoo := httptest.NewRecorder()
			tc.Router.ServeHTTP(rrFoo, reqFoo)
			require.Equal(t, http.StatusOK, rrFoo.Code, "ct=%s body=%s", ct, rrFoo.Body.String())
			var fooItems []models.Resource
			require.NoError(t, json.Unmarshal(rrFoo.Body.Bytes(), &fooItems))
			assert.Len(t, fooItems, 2, "ct=%s must return both /foo/ resources", ct)
		}
	})

	t.Run("GET with JSON body rejects over-limit query string and conflicting URL search params", func(t *testing.T) {
		// 10,000+ params with JSON body {} -> 400
		reqOver := httptest.NewRequest(http.MethodGet, "/v1/resources", strings.NewReader("{}"))
		reqOver.URL.RawQuery = overLimitQuery
		reqOver.Header.Set("Content-Type", "application/json")
		reqOver.Header.Set("Accept", "application/json")
		rrOver := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrOver, reqOver)
		assert.Equal(t, http.StatusBadRequest, rrOver.Code, rrOver.Body.String())
		assert.NotContains(t, rrOver.Body.String(), "/foo/one.jpg")

		// ?NamePrefix=/other/ with JSON body {} -> 400
		reqCombo := httptest.NewRequest(http.MethodGet, "/v1/resources?NamePrefix="+url.QueryEscape("/other/"), strings.NewReader("{}"))
		reqCombo.Header.Set("Content-Type", "application/json")
		reqCombo.Header.Set("Accept", "application/json")
		rrCombo := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrCombo, reqCombo)
		assert.Equal(t, http.StatusBadRequest, rrCombo.Code, rrCombo.Body.String())
		assert.NotContains(t, rrCombo.Body.String(), "/foo/one.jpg")

		// ?NamePrefix=/other/ with non-empty form body -> 400
		reqFormCombo := httptest.NewRequest(http.MethodGet, "/v1/resources?NamePrefix="+url.QueryEscape("/other/"), strings.NewReader("NamePrefix=%2Ffoo%2F"))
		reqFormCombo.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		reqFormCombo.Header.Set("Accept", "application/json")
		rrFormCombo := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrFormCombo, reqFormCombo)
		assert.Equal(t, http.StatusBadRequest, rrFormCombo.Code, rrFormCombo.Body.String())
	})

	t.Run("GET with JSON body and non-DTO pagination params preserves >10000 IDs path", func(t *testing.T) {
		payload, err := json.Marshal(map[string]any{
			"NamePrefix": "/foo/",
			"Ids":        largeIDs,
		})
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/v1/resources?offset=0&limit=10", strings.NewReader(string(payload)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		rr := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

		var items []models.Resource
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &items))
		require.Len(t, items, 1)
		assert.Equal(t, rFoo1.ID, items[0].ID)
	})

	t.Run("/v1/resource/view enforces same GET content-type rules", func(t *testing.T) {
		// Bodyless urlencoded GET honors NamePrefix=/other/ -> 404 (not /foo/)
		reqFormOther := httptest.NewRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/other/"), nil)
		reqFormOther.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		reqFormOther.Header.Set("Accept", "application/json")
		rrFormOther := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrFormOther, reqFormOther)
		assert.Equal(t, http.StatusNotFound, rrFormOther.Code, rrFormOther.Body.String())

		// Bodyless urlencoded GET honors NamePrefix=/foo/ -> 302
		reqFormFoo := httptest.NewRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/foo/"), nil)
		reqFormFoo.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		reqFormFoo.Header.Set("Accept", "application/json")
		rrFormFoo := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrFormFoo, reqFormFoo)
		assert.Equal(t, http.StatusFound, rrFormFoo.Code, rrFormFoo.Body.String())

		// ?NamePrefix=/other/ with JSON body {} -> 400
		reqJSONEmptyObj := httptest.NewRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/other/"), strings.NewReader("{}"))
		reqJSONEmptyObj.Header.Set("Content-Type", "application/json")
		reqJSONEmptyObj.Header.Set("Accept", "application/json")
		rrJSONEmptyObj := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrJSONEmptyObj, reqJSONEmptyObj)
		assert.Equal(t, http.StatusBadRequest, rrJSONEmptyObj.Code, rrJSONEmptyObj.Body.String())

		// ?NamePrefix=/other/ with JSON body {"ID": rFoo1.ID} -> 400 (cannot bypass URL search filter with JSON body)
		reqJSONID := httptest.NewRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/other/"), strings.NewReader(fmt.Sprintf(`{"ID":%d}`, rFoo1.ID)))
		reqJSONID.Header.Set("Content-Type", "application/json")
		reqJSONID.Header.Set("Accept", "application/json")
		rrJSONID := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrJSONID, reqJSONID)
		assert.Equal(t, http.StatusBadRequest, rrJSONID.Code, rrJSONID.Body.String())
	})
}

func TestSimpleResourcesPageSizeParity(t *testing.T) {
	tc := SetupTestEnv(t)

	// Seed 205 matching resources under /simpletest/ so page 1 must hold 200
	// (constants.MaxResultsPerPage * 4) and page 2 must hold the remaining 5
	// across /resources/simple, /resources/simple.body, and /resources/simple.json.
	expectedIDs := make([]uint, 0, 205)
	for i := 0; i < 205; i++ {
		res := &models.Resource{
			Name:        fmt.Sprintf("/simpletest/item-%03d.jpg", i),
			Location:    fmt.Sprintf("2026/simpletest-%03d.jpg", i),
			ContentType: "image/jpeg",
			FileSize:    10,
		}
		require.NoError(t, tc.DB.Create(res).Error)
		expectedIDs = append(expectedIDs, res.ID)
	}

	prefixQ := "NamePrefix=" + url.QueryEscape("/simpletest/")

	// 1. /resources/simple.json
	type simpleJSONPayload struct {
		SimpleMode bool              `json:"simpleMode"`
		TotalCount int64             `json:"totalCount"`
		Resources  []models.Resource `json:"resources"`
	}
	rrJSON1 := tc.MakeRequest(http.MethodGet, "/resources/simple.json?"+prefixQ, nil)
	require.Equal(t, http.StatusOK, rrJSON1.Code, rrJSON1.Body.String())
	var jsonP1 simpleJSONPayload
	require.NoError(t, json.Unmarshal(rrJSON1.Body.Bytes(), &jsonP1))
	assert.True(t, jsonP1.SimpleMode)
	assert.Equal(t, int64(205), jsonP1.TotalCount)
	require.Len(t, jsonP1.Resources, 200)

	rrJSON2 := tc.MakeRequest(http.MethodGet, "/resources/simple.json?"+prefixQ+"&page=2", nil)
	require.Equal(t, http.StatusOK, rrJSON2.Code, rrJSON2.Body.String())
	var jsonP2 simpleJSONPayload
	require.NoError(t, json.Unmarshal(rrJSON2.Body.Bytes(), &jsonP2))
	assert.True(t, jsonP2.SimpleMode)
	assert.Equal(t, int64(205), jsonP2.TotalCount)
	require.Len(t, jsonP2.Resources, 5)

	jsonAllIDs := make([]uint, 0, 205)
	jsonP1Set := make(map[uint]bool, 200)
	for _, r := range jsonP1.Resources {
		jsonP1Set[r.ID] = true
		jsonAllIDs = append(jsonAllIDs, r.ID)
	}
	for _, r := range jsonP2.Resources {
		assert.False(t, jsonP1Set[r.ID], "page 2 must not overlap page 1 on /resources/simple.json (id=%d)", r.ID)
		jsonAllIDs = append(jsonAllIDs, r.ID)
	}
	assert.ElementsMatch(t, expectedIDs, jsonAllIDs)

	// 2. /resources/simple and /resources/simple.body HTML parity
	itemLinkRe := regexp.MustCompile(`href="/resource\?id=(\d+)" data-resource-simple-caption="true" data-resource-path-id="\d+" title="/simpletest/item-\d+\.jpg"`)
	extractIDs := func(htmlBody string) []uint {
		matches := itemLinkRe.FindAllStringSubmatch(htmlBody, -1)
		out := make([]uint, 0, len(matches))
		for _, m := range matches {
			n, err := strconv.ParseUint(m[1], 10, 64)
			require.NoError(t, err)
			out = append(out, uint(n))
		}
		return out
	}

	for _, route := range []string{"/resources/simple", "/resources/simple.body"} {
		req1 := httptest.NewRequest(http.MethodGet, route+"?"+prefixQ, nil)
		req1.Header.Set("Accept", "text/html")
		rr1 := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr1, req1)
		require.Equal(t, http.StatusOK, rr1.Code, route+" page 1")
		ids1 := extractIDs(rr1.Body.String())
		require.Len(t, ids1, 200, "%s page 1 must render 200 items, not 50", route)

		req2 := httptest.NewRequest(http.MethodGet, route+"?"+prefixQ+"&page=2", nil)
		req2.Header.Set("Accept", "text/html")
		rr2 := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr2, req2)
		require.Equal(t, http.StatusOK, rr2.Code, route+" page 2")
		ids2 := extractIDs(rr2.Body.String())
		require.Len(t, ids2, 5, "%s page 2 must render remaining 5 items", route)

		combined := append(append([]uint(nil), ids1...), ids2...)
		assert.ElementsMatch(t, expectedIDs, combined, "%s page 1 + page 2 must cover all 205 items with zero overlap", route)
	}
}
