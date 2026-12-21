package api_tests

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/server/api_handlers"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResourceViewSearchMultipleMatchesAndMaxResults(t *testing.T) {
	tc := SetupTestEnv(t)

	rA := &models.Resource{
		Name:        "/foo/a.jpg",
		Location:    "2026/a.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
	}
	rB := &models.Resource{
		Name:        "/foo/b.jpg",
		Location:    "2026/b.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
	}
	rC := &models.Resource{
		Name:        "/foo/c.jpg",
		Location:    "2026/c.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
	}
	require.NoError(t, tc.DB.Create(rA).Error)
	require.NoError(t, tc.DB.Create(rB).Error)
	require.NoError(t, tc.DB.Create(rC).Error)

	// Multiple matching resources under NamePrefix -> 302 with Location.
	rr := tc.MakeRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/foo/"), nil)
	require.Equal(t, http.StatusFound, rr.Code, rr.Body.String())
	assert.Contains(t, []string{"/files/2026/a.jpg", "/files/2026/b.jpg", "/files/2026/c.jpg"}, rr.Header().Get("Location"))

	// Passing MaxResults=3 must NOT return 404 when multiple resources match.
	rrMax := tc.MakeRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/foo/")+"&MaxResults=3", nil)
	require.Equal(t, http.StatusFound, rrMax.Code, rrMax.Body.String())
	assert.Contains(t, []string{"/files/2026/a.jpg", "/files/2026/b.jpg", "/files/2026/c.jpg"}, rrMax.Header().Get("Location"))

	// SortBy controls which single matching resource is selected, even alongside MaxResults.
	rrAsc := tc.MakeRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/foo/")+"&SortBy="+url.QueryEscape("name asc")+"&MaxResults=3", nil)
	require.Equal(t, http.StatusFound, rrAsc.Code, rrAsc.Body.String())
	assert.Equal(t, "/files/2026/a.jpg", rrAsc.Header().Get("Location"))

	rrDesc := tc.MakeRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/foo/")+"&SortBy="+url.QueryEscape("name desc")+"&MaxResults=3", nil)
	require.Equal(t, http.StatusFound, rrDesc.Code, rrDesc.Body.String())
	assert.Equal(t, "/files/2026/c.jpg", rrDesc.Header().Get("Location"))
}

func TestResourceViewSearchAllPredicateFiltersAccepted(t *testing.T) {
	tc := SetupTestEnv(t)

	ownerGroup := tc.CreateDummyGroup("view-owner-group")
	relatedGroup := tc.CreateDummyGroup("view-related-group")
	note := tc.CreateDummyNote("view-linked-note")

	tag := &models.Tag{Name: "view-filter-tag"}
	require.NoError(t, tc.DB.Create(tag).Error)

	rc := &models.ResourceCategory{Name: "ViewFilterCat"}
	require.NoError(t, tc.DB.Create(rc).Error)

	series := &models.Series{Name: "View Filter Series", Slug: "view-filter-series"}
	require.NoError(t, tc.DB.Create(series).Error)

	// Primary resource matching owner/series/category/tags/notes/groups/dimensions/meta/dates.
	rMain := &models.Resource{
		Name:               "/alpha/beta/main-target.png",
		Description:        "unique-view-description",
		OriginalName:       "orig-main-target.png",
		OriginalLocation:   "https://example.invalid/orig/main-target.png",
		Hash:               "deadbeef12345678",
		Location:           "2026/main-target.png",
		ContentType:        "image/png",
		OwnerId:            &ownerGroup.ID,
		ResourceCategoryId: rc.ID,
		SeriesID:           &series.ID,
		Width:              800,
		Height:             600,
		FileSize:           42,
		Meta:               []byte(`{"viewKey":"viewVal"}`),
	}
	require.NoError(t, tc.DB.Create(rMain).Error)
	require.NoError(t, tc.DB.Model(rMain).Association("Tags").Append(tag))
	require.NoError(t, tc.DB.Model(rMain).Association("Notes").Append(note))
	require.NoError(t, tc.DB.Model(rMain).Association("Groups").Append(relatedGroup))

	// Ownerless & untagged resource with dhash = 0 and a duplicate-dhash sibling for ShowWithSimilar.
	rOrphan := &models.Resource{
		Name:        "/orphan/untagged.webp",
		Location:    "2026/orphan.webp",
		ContentType: "image/webp",
		FileSize:    12,
	}
	rSimilar := &models.Resource{
		Name:        "/orphan/similar.webp",
		Location:    "2026/similar.webp",
		ContentType: "image/webp",
		FileSize:    12,
	}
	require.NoError(t, tc.DB.Create(rOrphan).Error)
	require.NoError(t, tc.DB.Create(rSimilar).Error)

	zero := int64(0)
	require.NoError(t, tc.DB.Create(&models.ImageHash{
		ResourceId: &rOrphan.ID,
		DHash:      "0000000000000000",
		DHashInt:   &zero,
	}).Error)
	require.NoError(t, tc.DB.Create(&models.ImageHash{
		ResourceId: &rSimilar.ID,
		DHash:      "0000000000000000",
		DHashInt:   &zero,
	}).Error)

	pastDate := time.Now().Add(-24 * time.Hour).UTC().Format("2006-01-02")
	futureDate := time.Now().Add(24 * time.Hour).UTC().Format("2006-01-02")

	cases := []struct {
		name     string
		query    string
		wantLocs []string
	}{
		{"Name", "Name=main-target", []string{"/files/2026/main-target.png"}},
		{"NamePrefix", "NamePrefix=" + url.QueryEscape("/alpha/beta/"), []string{"/files/2026/main-target.png"}},
		{"ExactName", "ExactName=" + url.QueryEscape("/ALPHA/BETA/MAIN-TARGET.PNG"), []string{"/files/2026/main-target.png"}},
		{"Description", "Description=unique-view-description", []string{"/files/2026/main-target.png"}},
		{"ContentType", "ContentType=" + url.QueryEscape("image/png"), []string{"/files/2026/main-target.png"}},
		{"ContentTypes", "ContentTypes=" + url.QueryEscape("image/png"), []string{"/files/2026/main-target.png"}},
		{"OwnerId", fmt.Sprintf("OwnerId=%d", ownerGroup.ID), []string{"/files/2026/main-target.png"}},
		{"ResourceCategoryId", fmt.Sprintf("ResourceCategoryId=%d", rc.ID), []string{"/files/2026/main-target.png"}},
		{"SeriesId", fmt.Sprintf("SeriesId=%d", series.ID), []string{"/files/2026/main-target.png"}},
		{"Groups", fmt.Sprintf("Groups=%d", relatedGroup.ID), []string{"/files/2026/main-target.png"}},
		{"Tags", fmt.Sprintf("Tags=%d", tag.ID), []string{"/files/2026/main-target.png"}},
		{"Notes", fmt.Sprintf("Notes=%d", note.ID), []string{"/files/2026/main-target.png"}},
		{"Ids", fmt.Sprintf("Ids=%d", rMain.ID), []string{"/files/2026/main-target.png"}},
		{"OriginalName", "OriginalName=orig-main-target.png", []string{"/files/2026/main-target.png"}},
		{"OriginalLocation", "OriginalLocation=" + url.QueryEscape("example.invalid/orig/main-target"), []string{"/files/2026/main-target.png"}},
		{"Hash", "Hash=deadbeef12345678", []string{"/files/2026/main-target.png"}},
		{"ShowWithoutOwner", "ShowWithoutOwner=1", []string{"/files/2026/orphan.webp", "/files/2026/similar.webp"}},
		{"ShowWithSimilar", "ShowWithSimilar=1", []string{"/files/2026/orphan.webp", "/files/2026/similar.webp"}},
		{"ShowDhashZero", "ShowDhashZero=1", []string{"/files/2026/orphan.webp", "/files/2026/similar.webp"}},
		{"Untagged", "Untagged=1", []string{"/files/2026/orphan.webp", "/files/2026/similar.webp"}},
		{"MinWidth", "MinWidth=700", []string{"/files/2026/main-target.png"}},
		{"MinHeight", "MinHeight=500", []string{"/files/2026/main-target.png"}},
		{"MaxWidth", "MaxWidth=900", []string{"/files/2026/main-target.png", "/files/2026/orphan.webp", "/files/2026/similar.webp"}},
		{"MaxHeight", "MaxHeight=700", []string{"/files/2026/main-target.png", "/files/2026/orphan.webp", "/files/2026/similar.webp"}},
		{"MetaQuery", "MetaQuery=" + url.QueryEscape("viewKey:EQ:viewVal"), []string{"/files/2026/main-target.png"}},
		{"CreatedBefore", "CreatedBefore=" + futureDate, []string{"/files/2026/main-target.png", "/files/2026/orphan.webp", "/files/2026/similar.webp"}},
		{"CreatedAfter", "CreatedAfter=" + pastDate, []string{"/files/2026/main-target.png", "/files/2026/orphan.webp", "/files/2026/similar.webp"}},
		{"UpdatedBefore", "UpdatedBefore=" + futureDate, []string{"/files/2026/main-target.png", "/files/2026/orphan.webp", "/files/2026/similar.webp"}},
		{"UpdatedAfter", "UpdatedAfter=" + pastDate, []string{"/files/2026/main-target.png", "/files/2026/orphan.webp", "/files/2026/similar.webp"}},
		{"MRQL", "MRQL=" + url.QueryEscape(`tags = "view-filter-tag"`), []string{"/files/2026/main-target.png"}},
	}

	for _, tcCase := range cases {
		t.Run(tcCase.name, func(t *testing.T) {
			rr := tc.MakeRequest(http.MethodGet, "/v1/resource/view?"+tcCase.query, nil)
			require.Equal(t, http.StatusFound, rr.Code, "query %s failed: %s", tcCase.query, rr.Body.String())
			assert.Contains(t, tcCase.wantLocs, rr.Header().Get("Location"))
		})
	}
}

func TestResourceViewSearchModifierOnlyQueriesRejected(t *testing.T) {
	tc := SetupTestEnv(t)
	tc.CreateDummyResource(t, "/exists/file.jpg")

	queries := []string{
		"",
		"?SortBy=name",
		"?MaxResults=5",
		"?IncludeSubgroups=1",
		"?SortBy=name&MaxResults=5&IncludeSubgroups=1",
		"?MRQL=%20%20",
	}

	for _, q := range queries {
		t.Run("query="+q, func(t *testing.T) {
			rr := tc.MakeRequest(http.MethodGet, "/v1/resource/view"+q, nil)
			assert.Equal(t, http.StatusBadRequest, rr.Code, "expected 400 for %q, got %d (%s)", q, rr.Code, rr.Body.String())
		})
	}
}

func TestResourceViewSearchValidationErrorsAndNotFound(t *testing.T) {
	tc := SetupTestEnv(t)
	tc.CreateDummyResource(t, "/foo/item.jpg")

	badRequests := []struct {
		name  string
		query string
	}{
		{"InvalidCreatedAfter", "NamePrefix=" + url.QueryEscape("/foo/") + "&CreatedAfter=not-a-date"},
		{"InvalidUpdatedBefore", "NamePrefix=" + url.QueryEscape("/foo/") + "&UpdatedBefore=not-a-date"},
		{"InvalidMRQL", "MRQL=" + url.QueryEscape("invalid===syntax")},
		{"InvalidSortColumn", "NamePrefix=" + url.QueryEscape("/foo/") + "&SortBy=nonexistent_column_xyz"},
		{"MalformedSortDirection", "NamePrefix=" + url.QueryEscape("/foo/") + "&SortBy=" + url.QueryEscape("name sideways")},
		{"MixedValidAndInvalidSort", "NamePrefix=" + url.QueryEscape("/foo/") + "&SortBy=" + url.QueryEscape("created_at desc") + "&SortBy=" + url.QueryEscape("name sideways")},
	}

	for _, br := range badRequests {
		t.Run(br.name, func(t *testing.T) {
			rr := tc.MakeRequest(http.MethodGet, "/v1/resource/view?"+br.query, nil)
			assert.Equal(t, http.StatusBadRequest, rr.Code, "expected 400 (not 404) for %s, got %d (%s)", br.name, rr.Code, rr.Body.String())
		})
	}

	notFoundCases := []struct {
		name  string
		query string
	}{
		{"NoSuchPrefix", "NamePrefix=" + url.QueryEscape("/no-such-prefix/")},
		{"NoSuchSeriesId", "SeriesId=999999"},
		{"NoSuchContentTypes", "ContentTypes=" + url.QueryEscape("application/x-does-not-exist")},
	}

	for _, nf := range notFoundCases {
		t.Run(nf.name, func(t *testing.T) {
			rr := tc.MakeRequest(http.MethodGet, "/v1/resource/view?"+nf.query, nil)
			assert.Equal(t, http.StatusNotFound, rr.Code, "expected 404 for %s, got %d (%s)", nf.name, rr.Code, rr.Body.String())
		})
	}
}

func TestResourceViewSearchSortByValidationAndOrdering(t *testing.T) {
	tc := SetupTestEnv(t)

	older := time.Now().Add(-2 * time.Hour).UTC()
	newer := time.Now().Add(-1 * time.Hour).UTC()

	// /a/first.jpg is older than /a/zeta.jpg, so default created_at desc picks
	// /a/zeta.jpg while SortBy=name asc must pick /a/first.jpg.
	rFirst := &models.Resource{
		Name:        "/a/first.jpg",
		Location:    "2026/first.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
		CreatedAt:   older,
	}
	rZeta := &models.Resource{
		Name:        "/a/zeta.jpg",
		Location:    "2026/zeta.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
		CreatedAt:   newer,
	}
	require.NoError(t, tc.DB.Create(rFirst).Error)
	require.NoError(t, tc.DB.Create(rZeta).Error)

	// Invalid SortBy must fail with 400 instead of silently falling back to default ordering.
	rrBad := tc.MakeRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/a/")+"&SortBy="+url.QueryEscape("name sideways"), nil)
	assert.Equal(t, http.StatusBadRequest, rrBad.Code, rrBad.Body.String())

	// Mixture of valid and invalid SortBy entries must also fail with 400.
	rrMixed := tc.MakeRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/a/")+"&SortBy="+url.QueryEscape("created_at desc")+"&SortBy="+url.QueryEscape("name sideways"), nil)
	assert.Equal(t, http.StatusBadRequest, rrMixed.Code, rrMixed.Body.String())

	// Empty SortBy parameter is ignored and falls back to default ordering (newest first).
	rrEmpty := tc.MakeRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/a/")+"&SortBy=", nil)
	require.Equal(t, http.StatusFound, rrEmpty.Code, rrEmpty.Body.String())
	assert.Equal(t, "/files/2026/zeta.jpg", rrEmpty.Header().Get("Location"))

	// Valid SortBy=name asc selects the alphabetically first /a/ resource (not newest).
	rrAsc := tc.MakeRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/a/")+"&SortBy="+url.QueryEscape("name asc"), nil)
	require.Equal(t, http.StatusFound, rrAsc.Code, rrAsc.Body.String())
	assert.Equal(t, "/files/2026/first.jpg", rrAsc.Header().Get("Location"))
}

func TestResourceViewSortColumnRejectsSQLReservedWordsAndLiterals(t *testing.T) {
	tc := SetupTestEnv(t)

	rLow := &models.Resource{
		Name:        "/sort/a-low.jpg",
		Location:    "2026/sort-low.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
		Meta:        []byte(`{"rating": 1}`),
	}
	rHigh := &models.Resource{
		Name:        "/sort/b-high.jpg",
		Location:    "2026/sort-high.jpg",
		ContentType: "image/jpeg",
		FileSize:    20,
		Meta:        []byte(`{"rating": 5}`),
	}
	require.NoError(t, tc.DB.Create(rLow).Error)
	require.NoError(t, tc.DB.Create(rHigh).Error)

	badSorts := []struct {
		name  string
		query string
	}{
		{"reserved word order", "NamePrefix=" + url.QueryEscape("/sort/") + "&SortBy=order"},
		{"reserved word select", "NamePrefix=" + url.QueryEscape("/sort/") + "&SortBy=select"},
		{"reserved word group", "NamePrefix=" + url.QueryEscape("/sort/") + "&SortBy=group"},
		{"literal null", "NamePrefix=" + url.QueryEscape("/sort/") + "&SortBy=null"},
		{"literal true", "NamePrefix=" + url.QueryEscape("/sort/") + "&SortBy=true"},
		{"literal false", "NamePrefix=" + url.QueryEscape("/sort/") + "&SortBy=false"},
		{"unknown column", "NamePrefix=" + url.QueryEscape("/sort/") + "&SortBy=no_such_col"},
		{"mixed valid and literal null", "NamePrefix=" + url.QueryEscape("/sort/") + "&SortBy=" + url.QueryEscape("created_at desc") + "&SortBy=null"},
	}

	for _, tcCase := range badSorts {
		t.Run(tcCase.name, func(t *testing.T) {
			rr := tc.MakeRequest(http.MethodGet, "/v1/resource/view?"+tcCase.query, nil)
			assert.Equal(t, http.StatusBadRequest, rr.Code, "expected 400 for %s, got %d (%s)", tcCase.name, rr.Code, rr.Body.String())
		})
	}

	// Valid column sort succeeds with 302.
	rrName := tc.MakeRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/sort/")+"&SortBy="+url.QueryEscape("name asc"), nil)
	require.Equal(t, http.StatusFound, rrName.Code, rrName.Body.String())
	assert.Equal(t, "/files/2026/sort-low.jpg", rrName.Header().Get("Location"))

	// Valid metadata JSON sort succeeds with 302 and selects highest rating.
	rrMeta := tc.MakeRequest(http.MethodGet, "/v1/resource/view?NamePrefix="+url.QueryEscape("/sort/")+"&SortBy="+url.QueryEscape("meta->>'rating' desc"), nil)
	require.Equal(t, http.StatusFound, rrMeta.Code, rrMeta.Body.String())
	assert.Equal(t, "/files/2026/sort-high.jpg", rrMeta.Header().Get("Location"))
}

func TestResourceListPreservesLegacySavedSearchSortByCompatibility(t *testing.T) {
	tc := SetupTestEnv(t)

	rLow := &models.Resource{
		Name:        "/listsort/a-low.jpg",
		Location:    "2026/listsort-low.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
		Meta:        []byte(`{"rating": 1}`),
	}
	rHigh := &models.Resource{
		Name:        "/listsort/b-high.jpg",
		Location:    "2026/listsort-high.jpg",
		ContentType: "image/jpeg",
		FileSize:    20,
		Meta:        []byte(`{"rating": 5}`),
	}
	require.NoError(t, tc.DB.Create(rLow).Error)
	require.NoError(t, tc.DB.Create(rHigh).Error)

	// Legacy saved searches carrying PascalCase SortBy entries (e.g.
	// SortBy=Name&SortBy=CreatedAt+desc) remain accepted on /v1/resources and
	// /resources (unrecognized sort columns are ignored, matching origin/master),
	// while /v1/resource/view keeps strict 400 validation.
	legacyQuery := "NamePrefix=" + url.QueryEscape("/listsort/") + "&SortBy=Name&SortBy=" + url.QueryEscape("CreatedAt desc")

	rrAPI := tc.MakeRequest(http.MethodGet, "/v1/resources?"+legacyQuery, nil)
	assert.Equal(t, http.StatusOK, rrAPI.Code, rrAPI.Body.String())

	reqHTML := httptest.NewRequest(http.MethodGet, "/resources?"+legacyQuery, nil)
	reqHTML.Header.Set("Accept", "text/html")
	rrHTML := httptest.NewRecorder()
	tc.Router.ServeHTTP(rrHTML, reqHTML)
	assert.Equal(t, http.StatusOK, rrHTML.Code)

	// Valid column sort and metadata JSON sort also succeed on both API and HTML list routes.
	for _, validSort := range []string{"name asc", "meta->>'rating' desc"} {
		apiTarget := "/v1/resources?NamePrefix=" + url.QueryEscape("/listsort/") + "&SortBy=" + url.QueryEscape(validSort)
		rrValidAPI := tc.MakeRequest(http.MethodGet, apiTarget, nil)
		assert.Equal(t, http.StatusOK, rrValidAPI.Code, apiTarget+": "+rrValidAPI.Body.String())

		htmlTarget := "/resources?NamePrefix=" + url.QueryEscape("/listsort/") + "&SortBy=" + url.QueryEscape(validSort)
		req := httptest.NewRequest(http.MethodGet, htmlTarget, nil)
		req.Header.Set("Accept", "text/html")
		rrValidHTML := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrValidHTML, req)
		assert.Equal(t, http.StatusOK, rrValidHTML.Code, htmlTarget)
	}
}

func TestResourceViewCaseVariantAndZeroIDValidation(t *testing.T) {
	tc := SetupTestEnv(t)

	rTarget := &models.Resource{
		Name:        "/target/real.jpg",
		Location:    "2026/real.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
	}
	rOther := &models.Resource{
		Name:        "/other/other.jpg",
		Location:    "2026/other.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
	}
	require.NoError(t, tc.DB.Create(rTarget).Error)
	require.NoError(t, tc.DB.Create(rOther).Error)

	badIDCases := []struct {
		name  string
		query string
	}{
		{"uppercase ID non-numeric", "ID=abc&NamePrefix=" + url.QueryEscape("/")},
		{"mixed-case Id non-numeric", "Id=abc&NamePrefix=" + url.QueryEscape("/")},
		{"lowercase id non-numeric", "id=abc&NamePrefix=" + url.QueryEscape("/")},
		{"uppercase ID zero", "ID=0&NamePrefix=" + url.QueryEscape("/")},
		{"lowercase id zero", "id=0&NamePrefix=" + url.QueryEscape("/")},
		{"conflicting ID and id", fmt.Sprintf("ID=%d&id=%d&NamePrefix=%s", rTarget.ID, rOther.ID, url.QueryEscape("/"))},
	}

	for _, tcCase := range badIDCases {
		t.Run(tcCase.name, func(t *testing.T) {
			rr := tc.MakeRequest(http.MethodGet, "/v1/resource/view?"+tcCase.query, nil)
			assert.Equal(t, http.StatusBadRequest, rr.Code, "expected 400 for %s, got %d (%s)", tcCase.name, rr.Code, rr.Body.String())
		})
	}

	// Valid uppercase ID resolves directly to that resource, ignoring NamePrefix=/other/.
	rrValid := tc.MakeRequest(http.MethodGet, fmt.Sprintf("/v1/resource/view?ID=%d&NamePrefix=%s", rTarget.ID, url.QueryEscape("/other/")), nil)
	require.Equal(t, http.StatusFound, rrValid.Code, rrValid.Body.String())
	assert.Equal(t, "/files/2026/real.jpg", rrValid.Header().Get("Location"))
}

type stubViewResourceReader struct {
	lastOffset     int
	lastMaxResults int
	lastQuery      *query_models.ResourceSearchQuery
	resources      []models.Resource
	err            error
}

func (s *stubViewResourceReader) GetResource(uint) (*models.Resource, error) {
	return nil, errors.New("unexpected GetResource call")
}

func (s *stubViewResourceReader) GetResources(offset, maxResults int, query *query_models.ResourceSearchQuery) ([]models.Resource, error) {
	s.lastOffset = offset
	s.lastMaxResults = maxResults
	qCopy := *query
	s.lastQuery = &qCopy
	return s.resources, s.err
}

func TestResourceViewSearchInternalErrorReturns500AndZeroesMaxResults(t *testing.T) {
	stub := &stubViewResourceReader{err: errors.New("database connection lost")}
	handler := api_handlers.GetResourceContentHandler(stub)

	req := httptest.NewRequest(http.MethodGet, "/v1/resource/view?NamePrefix=/foo/&MaxResults=5", nil)
	req.Header.Set("Accept", "application/json")
	rr := httptest.NewRecorder()
	handler(rr, req)

	assert.Equal(t, http.StatusInternalServerError, rr.Code, rr.Body.String())
	require.NotNil(t, stub.lastQuery)
	assert.Equal(t, 0, stub.lastOffset)
	assert.Equal(t, 1, stub.lastMaxResults)
	assert.Equal(t, uint(0), stub.lastQuery.MaxResults, "MaxResults must be zeroed before calling GetResources")
}

type trackingReadCloser struct {
	r      io.Reader
	reads  int
	closes int
}

func (tr *trackingReadCloser) Read(p []byte) (int, error) {
	tr.reads++
	return tr.r.Read(p)
}

func (tr *trackingReadCloser) Close() error {
	tr.closes++
	return nil
}

func TestResourceViewJSONBodyIDValidationAndSinglePassBuffering(t *testing.T) {
	tc := SetupTestEnv(t)

	rFoo := &models.Resource{
		Name:        "/foo/target.jpg",
		Location:    "2026/json-foo-target.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
	}
	rBar := &models.Resource{
		Name:        "/bar/other.jpg",
		Location:    "2026/json-bar-other.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
	}
	require.NoError(t, tc.DB.Create(rFoo).Error)
	require.NoError(t, tc.DB.Create(rBar).Error)

	doJSONView := func(path, body string) (*httptest.ResponseRecorder, *trackingReadCloser) {
		tracker := &trackingReadCloser{r: strings.NewReader(body)}
		req := httptest.NewRequest(http.MethodGet, path, tracker)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		rr := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr, req)
		return rr, tracker
	}

	t.Run("omitted id in JSON body searches by NamePrefix and returns 302 in one body read pass", func(t *testing.T) {
		rr, tracker := doJSONView("/v1/resource/view", `{"NamePrefix":"/foo/"}`)
		require.Equal(t, http.StatusFound, rr.Code, rr.Body.String())
		assert.Equal(t, "/files/2026/json-foo-target.jpg", rr.Header().Get("Location"))
		assert.Equal(t, 1, tracker.closes, "JSON body should be read and closed only once")
	})

	t.Run("explicit zero, null, or malformed id in JSON body returns 400", func(t *testing.T) {
		badBodies := []struct {
			name string
			body string
		}{
			{"lowercase id zero", `{"id":0,"NamePrefix":"/foo/"}`},
			{"uppercase ID zero", `{"ID":0,"NamePrefix":"/foo/"}`},
			{"mixed-case Id zero", `{"Id":0,"NamePrefix":"/foo/"}`},
			{"lowercase id null", `{"id":null,"NamePrefix":"/foo/"}`},
			{"uppercase ID null", `{"ID":null,"NamePrefix":"/foo/"}`},
			{"malformed string id", `{"id":"abc","NamePrefix":"/foo/"}`},
		}
		for _, tcCase := range badBodies {
			t.Run(tcCase.name, func(t *testing.T) {
				rr, tracker := doJSONView("/v1/resource/view", tcCase.body)
				assert.Equal(t, http.StatusBadRequest, rr.Code, "expected 400 for %s, got %d (%s)", tcCase.body, rr.Code, rr.Body.String())
				assert.Equal(t, 1, tracker.closes, "JSON body should be read only once")
			})
		}
	})

	t.Run("positive id in JSON body resolves that resource directly in one body read pass", func(t *testing.T) {
		rr, tracker := doJSONView("/v1/resource/view", fmt.Sprintf(`{"id":%d}`, rBar.ID))
		require.Equal(t, http.StatusFound, rr.Code, rr.Body.String())
		assert.Equal(t, "/files/2026/json-bar-other.jpg", rr.Header().Get("Location"))
		assert.Equal(t, 1, tracker.closes, "JSON body should be read only once")
	})

	t.Run("unrecognized Content-Type on GET does not buffer request body", func(t *testing.T) {
		for _, tcCase := range []struct {
			name       string
			path       string
			wantStatus int
		}{
			{"resource view", "/v1/resource/view?NamePrefix=" + url.QueryEscape("/foo/"), http.StatusFound},
			{"resource list", "/v1/resources?NamePrefix=" + url.QueryEscape("/foo/"), http.StatusOK},
		} {
			t.Run(tcCase.name, func(t *testing.T) {
				tracker := &trackingReadCloser{r: strings.NewReader("ignored payload that should not be buffered")}
				req := httptest.NewRequest(http.MethodGet, tcCase.path, tracker)
				req.Header.Set("Content-Type", "text/plain")
				req.Header.Set("Accept", "application/json")
				rr := httptest.NewRecorder()
				tc.Router.ServeHTTP(rr, req)

				assert.Equal(t, tcCase.wantStatus, rr.Code, rr.Body.String())
				assert.Equal(t, 0, tracker.reads, "unrecognized Content-Type GET body must not be read/buffered")
			})
		}
	})

	t.Run("malformed URL query fails before reading GET JSON body", func(t *testing.T) {
		tracker := &trackingReadCloser{r: strings.NewReader(`{"NamePrefix":"/foo/"}`)}
		req := httptest.NewRequest(http.MethodGet, "/v1/resource/view", tracker)
		req.URL.RawQuery = "NamePrefix=%ZZ"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		rr := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
		assert.Equal(t, 0, tracker.reads, "URL query must be validated before reading request body")
	})
}
