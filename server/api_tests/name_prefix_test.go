package api_tests

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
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

	// Non-path resource detail page does not render path links.
	rPlainID := strconv.FormatUint(uint64(rPlain.ID), 10)
	plainResp := tc.MakeRequest(http.MethodGet, "/resource?id="+rPlainID, nil)
	require.Equal(t, http.StatusOK, plainResp.Code)
	assert.NotContains(t, plainResp.Body.String(), "resource-name-path-link")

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

	// Details table view also renders clickable path links and prefix bar.
	detailsResp := tc.MakeRequest(http.MethodGet, "/resources/details?NamePrefix="+url.QueryEscape("/foo/bar/"), nil)
	require.Equal(t, http.StatusOK, detailsResp.Code)
	detailsHTML := detailsResp.Body.String()
	assert.Contains(t, detailsHTML, `data-testid="name-prefix-bar"`)
	assert.Contains(t, detailsHTML, `href="/resources/details?NamePrefix=%2Ffoo%2F"`)
	assert.Contains(t, detailsHTML, `href="/resources?NamePrefix=%2Ffoo%2Fbar%2Ffizz%2F"`)
}

func TestNamePrefixFilterAndPathLinks(t *testing.T) {
	assertNamePrefixLookup(t, SetupTestEnv(t))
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
