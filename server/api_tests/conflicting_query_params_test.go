package api_tests

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"mahresources/models"
)

func TestConflictingQueryParamsRejectedDeterministically(t *testing.T) {
	tc := SetupTestEnv(t)

	rFoo := &models.Resource{
		Name:        "/foo/one.jpg",
		Location:    "2026/foo-one.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
	}
	rBar := &models.Resource{
		Name:        "/bar/two.jpg",
		Location:    "2026/bar-two.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
	}
	require.NoError(t, tc.DB.Create(rFoo).Error)
	require.NoError(t, tc.DB.Create(rBar).Error)

	t.Run("API resource list rejects conflicting NamePrefix", func(t *testing.T) {
		for i := 0; i < 10; i++ {
			rr := tc.MakeRequest(http.MethodGet, "/v1/resources?NamePrefix=/foo/&namePrefix=/bar/", nil)
			assert.Equal(t, http.StatusBadRequest, rr.Code, "iteration %d: %s", i, rr.Body.String())
		}
	})

	t.Run("API resource list rejects conflicting MRQL", func(t *testing.T) {
		q := "MRQL=" + url.QueryEscape(`name~"foo"`) + "&mrql=" + url.QueryEscape(`name~"bar"`)
		rr := tc.MakeRequest(http.MethodGet, "/v1/resources?"+q, nil)
		assert.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
	})

	t.Run("API resource list accepts identical duplicate NamePrefix and single NamePrefix", func(t *testing.T) {
		for _, target := range []string{
			"/v1/resources?NamePrefix=/foo/&namePrefix=/foo/",
			"/v1/resources?NamePrefix=/foo/",
		} {
			rr := tc.MakeRequest(http.MethodGet, target, nil)
			require.Equal(t, http.StatusOK, rr.Code, target+": "+rr.Body.String())
			var items []models.Resource
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &items))
			require.Len(t, items, 1)
			assert.Equal(t, rFoo.ID, items[0].ID)
		}
	})

	t.Run("API resource view rejects conflicting NamePrefix", func(t *testing.T) {
		rr := tc.MakeRequest(http.MethodGet, "/v1/resource/view?NamePrefix=/foo/&namePrefix=/bar/", nil)
		assert.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
	})

	t.Run("HTML resource list and timeline reject conflicting NamePrefix with 400", func(t *testing.T) {
		for _, path := range []string{
			"/resources?NamePrefix=/foo/&namePrefix=/bar/",
			"/resources/timeline?NamePrefix=/foo/&namePrefix=/bar/",
		} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Accept", "text/html")
			rr := httptest.NewRecorder()
			tc.Router.ServeHTTP(rr, req)
			assert.Equal(t, http.StatusBadRequest, rr.Code, "expected 400 for %s, got %d", path, rr.Code)
		}

		// Identical duplicate NamePrefix succeeds on HTML list.
		req := httptest.NewRequest(http.MethodGet, "/resources?NamePrefix=/foo/&namePrefix=/foo/", nil)
		req.Header.Set("Accept", "text/html")
		rr := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusOK, rr.Code)
	})

	t.Run("entity picker rejects conflicting filter", func(t *testing.T) {
		rr := tc.MakeRequest(http.MethodGet, "/v1/entity-picker?entity=resource&filter=foo&Filter=bar", nil)
		assert.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
	})

	t.Run("massEdit resources refuses conflicting filter with 400 and mutates neither resource", func(t *testing.T) {
		tag := &models.Tag{Name: "conflict-mass-edit-tag"}
		require.NoError(t, tc.DB.Create(tag).Error)

		for i := 0; i < 10; i++ {
			rr := tc.MakeRequest(http.MethodPost, "/v1/resources/massEdit", map[string]any{
				"Target":        "filter",
				"Filter":        "NamePrefix=/foo/&namePrefix=/bar/",
				"ExpectedCount": 1,
				"TagsOp":        "add",
				"TagIds":        []uint{tag.ID},
			})
			assert.Equal(t, http.StatusBadRequest, rr.Code, "iteration %d: %s", i, rr.Body.String())
		}

		var tagRows int64
		require.NoError(t, tc.DB.Raw("SELECT COUNT(*) FROM resource_tags WHERE tag_id = ?", tag.ID).Scan(&tagRows).Error)
		assert.Equal(t, int64(0), tagRows, "neither /foo/ nor /bar/ resource may be modified")
	})

	t.Run("massEdit notes and groups refuse conflicting filter with 400 and mutate nothing", func(t *testing.T) {
		tag := &models.Tag{Name: "conflict-note-group-tag"}
		require.NoError(t, tc.DB.Create(tag).Error)

		tc.CreateDummyNote("conflict-note-a")
		tc.CreateDummyNote("conflict-note-b")
		rrNote := tc.MakeRequest(http.MethodPost, "/v1/notes/massEdit", map[string]any{
			"Target":        "filter",
			"Filter":        "Name=conflict-note-a&name=conflict-note-b",
			"ExpectedCount": 1,
			"TagsOp":        "add",
			"TagIds":        []uint{tag.ID},
		})
		assert.Equal(t, http.StatusBadRequest, rrNote.Code, rrNote.Body.String())

		var noteTagRows int64
		require.NoError(t, tc.DB.Raw("SELECT COUNT(*) FROM note_tags WHERE tag_id = ?", tag.ID).Scan(&noteTagRows).Error)
		assert.Equal(t, int64(0), noteTagRows)

		tc.CreateDummyGroup("conflict-group-a")
		tc.CreateDummyGroup("conflict-group-b")
		rrGroup := tc.MakeRequest(http.MethodPost, "/v1/groups/massEdit", map[string]any{
			"Target":        "filter",
			"Filter":        "Name=conflict-group-a&name=conflict-group-b",
			"ExpectedCount": 1,
			"TagsOp":        "add",
			"TagIds":        []uint{tag.ID},
		})
		assert.Equal(t, http.StatusBadRequest, rrGroup.Code, rrGroup.Body.String())

		var groupTagRows int64
		require.NoError(t, tc.DB.Raw("SELECT COUNT(*) FROM group_tags WHERE tag_id = ?", tag.ID).Scan(&groupTagRows).Error)
		assert.Equal(t, int64(0), groupTagRows)
	})

	t.Run("mixed-case Tags=1&tags=2 rejected on API, HTML, and equal-cardinality massEdit with zero writes", func(t *testing.T) {
		tagA := &models.Tag{Name: "conflict-slice-tag-a"}
		tagB := &models.Tag{Name: "conflict-slice-tag-b"}
		tagWrite := &models.Tag{Name: "conflict-slice-write-tag"}
		require.NoError(t, tc.DB.Create(tagA).Error)
		require.NoError(t, tc.DB.Create(tagB).Error)
		require.NoError(t, tc.DB.Create(tagWrite).Error)
		require.NoError(t, tc.DB.Model(rFoo).Association("Tags").Append(tagA))
		require.NoError(t, tc.DB.Model(rBar).Association("Tags").Append(tagB))

		// Single-spelling repeated slice succeeds.
		rrOK := tc.MakeRequest(http.MethodGet, fmt.Sprintf("/v1/resources?Tags=%d&Tags=%d", tagA.ID, tagB.ID), nil)
		assert.Equal(t, http.StatusOK, rrOK.Code, rrOK.Body.String())

		// Mixed-case slice rejected on API list.
		rrAPI := tc.MakeRequest(http.MethodGet, fmt.Sprintf("/v1/resources?Tags=%d&tags=%d", tagA.ID, tagB.ID), nil)
		assert.Equal(t, http.StatusBadRequest, rrAPI.Code, rrAPI.Body.String())

		// Mixed-case slice rejected on HTML list.
		reqHTML := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/resources?Tags=%d&tags=%d", tagA.ID, tagB.ID), nil)
		reqHTML.Header.Set("Accept", "text/html")
		rrHTML := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrHTML, reqHTML)
		assert.Equal(t, http.StatusBadRequest, rrHTML.Code)

		// Mixed-case slice rejected on equal-cardinality massEdit (both tagA and tagB match 1 resource) with zero writes.
		for i := 0; i < 10; i++ {
			rrME := tc.MakeRequest(http.MethodPost, "/v1/resources/massEdit", map[string]any{
				"Target":        "filter",
				"Filter":        fmt.Sprintf("Tags=%d&tags=%d", tagA.ID, tagB.ID),
				"ExpectedCount": 1,
				"TagsOp":        "add",
				"TagIds":        []uint{tagWrite.ID},
			})
			assert.Equal(t, http.StatusBadRequest, rrME.Code, "iteration %d: %s", i, rrME.Body.String())
		}

		var tagRows int64
		require.NoError(t, tc.DB.Raw("SELECT COUNT(*) FROM resource_tags WHERE tag_id = ?", tagWrite.ID).Scan(&tagRows).Error)
		assert.Equal(t, int64(0), tagRows)
	})

	t.Run("mixed-case SortBy rejected on /v1/resource/view", func(t *testing.T) {
		target := "/v1/resource/view?NamePrefix=/foo/&SortBy=" + url.QueryEscape("id asc") + "&sortby=" + url.QueryEscape("id desc")
		rr := tc.MakeRequest(http.MethodGet, target, nil)
		assert.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
	})

	t.Run("Unicode simple-fold SeriesId vs ſeriesId (U+017F) rejected on API and massEdit", func(t *testing.T) {
		s1 := &models.Series{Name: "Fold Series 1", Slug: "fold-series-1"}
		s2 := &models.Series{Name: "Fold Series 2", Slug: "fold-series-2"}
		require.NoError(t, tc.DB.Create(s1).Error)
		require.NoError(t, tc.DB.Create(s2).Error)
		require.NoError(t, tc.DB.Model(rFoo).Update("series_id", s1.ID).Error)
		require.NoError(t, tc.DB.Model(rBar).Update("series_id", s2.ID).Error)

		tagWrite := &models.Tag{Name: "conflict-unicode-write-tag"}
		require.NoError(t, tc.DB.Create(tagWrite).Error)

		q := fmt.Sprintf("SeriesId=%d&%s=%d", s1.ID, url.QueryEscape("ſeriesId"), s2.ID)
		rrAPI := tc.MakeRequest(http.MethodGet, "/v1/resources?"+q, nil)
		assert.Equal(t, http.StatusBadRequest, rrAPI.Code, rrAPI.Body.String())

		rrME := tc.MakeRequest(http.MethodPost, "/v1/resources/massEdit", map[string]any{
			"Target":        "filter",
			"Filter":        q,
			"ExpectedCount": 1,
			"TagsOp":        "add",
			"TagIds":        []uint{tagWrite.ID},
		})
		assert.Equal(t, http.StatusBadRequest, rrME.Code, rrME.Body.String())

		var tagRows int64
		require.NoError(t, tc.DB.Raw("SELECT COUNT(*) FROM resource_tags WHERE tag_id = ?", tagWrite.ID).Scan(&tagRows).Error)
		assert.Equal(t, int64(0), tagRows)
	})

	t.Run("nested indexed MetaQuery.0.Key vs metaquery.0.key rejected on API and massEdit", func(t *testing.T) {
		tagWrite := &models.Tag{Name: "conflict-meta-path-write-tag"}
		require.NoError(t, tc.DB.Create(tagWrite).Error)

		q := "MetaQuery.0.Key=abc&metaquery.0.key=xyz&MetaQuery.0.Operation=EQ"
		rrAPI := tc.MakeRequest(http.MethodGet, "/v1/resources?"+q, nil)
		assert.Equal(t, http.StatusBadRequest, rrAPI.Code, rrAPI.Body.String())

		rrME := tc.MakeRequest(http.MethodPost, "/v1/resources/massEdit", map[string]any{
			"Target":        "filter",
			"Filter":        q,
			"ExpectedCount": 1,
			"TagsOp":        "add",
			"TagIds":        []uint{tagWrite.ID},
		})
		assert.Equal(t, http.StatusBadRequest, rrME.Code, rrME.Body.String())

		var tagRows int64
		require.NoError(t, tc.DB.Raw("SELECT COUNT(*) FROM resource_tags WHERE tag_id = ?", tagWrite.ID).Scan(&tagRows).Error)
		assert.Equal(t, int64(0), tagRows)
	})

	t.Run("numeric index segment MetaQuery.0.Key vs MetaQuery.00.Key rejected across API, HTML, and equal-cardinality massEdit", func(t *testing.T) {
		rMetaA := &models.Resource{
			Name:        "/numidx/a.jpg",
			Location:    "2026/numidx-a.jpg",
			ContentType: "image/jpeg",
			FileSize:    10,
			Meta:        []byte(`{"a": 1}`),
		}
		rMetaB := &models.Resource{
			Name:        "/numidx/b.jpg",
			Location:    "2026/numidx-b.jpg",
			ContentType: "image/jpeg",
			FileSize:    10,
			Meta:        []byte(`{"b": 1}`),
		}
		require.NoError(t, tc.DB.Create(rMetaA).Error)
		require.NoError(t, tc.DB.Create(rMetaB).Error)

		tagWrite := &models.Tag{Name: "conflict-numidx-write-tag"}
		require.NoError(t, tc.DB.Create(tagWrite).Error)

		for _, q := range []string{
			"NamePrefix=/numidx/&MetaQuery.0.Key=a&MetaQuery.00.Key=b&MetaQuery.0.Operation=EQ&MetaQuery.0.Value=1",
			"NamePrefix=/numidx/&MetaQuery.0.Key=a&metaquery.00.key=b&MetaQuery.0.Operation=EQ&MetaQuery.0.Value=1",
			"NamePrefix=/numidx/&MetaQuery.0.Key=a&MetaQuery.%2B0.Key=b&MetaQuery.0.Operation=EQ&MetaQuery.0.Value=1",
		} {
			for i := 0; i < 5; i++ {
				rrAPI := tc.MakeRequest(http.MethodGet, "/v1/resources?"+q, nil)
				assert.Equal(t, http.StatusBadRequest, rrAPI.Code, "API %s iter %d: %s", q, i, rrAPI.Body.String())

				reqHTML := httptest.NewRequest(http.MethodGet, "/resources?"+q, nil)
				reqHTML.Header.Set("Accept", "text/html")
				rrHTML := httptest.NewRecorder()
				tc.Router.ServeHTTP(rrHTML, reqHTML)
				assert.Equal(t, http.StatusBadRequest, rrHTML.Code, "HTML %s iter %d", q, i)

				rrME := tc.MakeRequest(http.MethodPost, "/v1/resources/massEdit", map[string]any{
					"Target":        "filter",
					"Filter":        q,
					"ExpectedCount": 1,
					"TagsOp":        "add",
					"TagIds":        []uint{tagWrite.ID},
				})
				assert.Equal(t, http.StatusBadRequest, rrME.Code, "massEdit %s iter %d: %s", q, i, rrME.Body.String())
			}
		}

		var tagRows int64
		require.NoError(t, tc.DB.Raw("SELECT COUNT(*) FROM resource_tags WHERE tag_id = ?", tagWrite.ID).Scan(&tagRows).Error)
		assert.Equal(t, int64(0), tagRows)
	})

	t.Run("case-variant metaquery=a:EQ:1 filters identically to MetaQuery=a:EQ:1 across list, picker, and massEdit", func(t *testing.T) {
		rMatch := &models.Resource{
			Name:        "/metacase/match.jpg",
			Location:    "2026/metacase-match.jpg",
			ContentType: "image/jpeg",
			FileSize:    10,
			Meta:        []byte(`{"a": 1}`),
		}
		rOther := &models.Resource{
			Name:        "/metacase/other.jpg",
			Location:    "2026/metacase-other.jpg",
			ContentType: "image/jpeg",
			FileSize:    10,
			Meta:        []byte(`{"a": 2}`),
		}
		require.NoError(t, tc.DB.Create(rMatch).Error)
		require.NoError(t, tc.DB.Create(rOther).Error)

		// 1. API list
		for _, q := range []string{
			"NamePrefix=/metacase/&MetaQuery=a:EQ:1",
			"NamePrefix=/metacase/&metaquery=a:EQ:1",
			"NamePrefix=/metacase/&MetaQuery=a:EQ:1&metaquery=a:EQ:1",
		} {
			rr := tc.MakeRequest(http.MethodGet, "/v1/resources?"+q, nil)
			require.Equal(t, http.StatusOK, rr.Code, q+": "+rr.Body.String())
			var items []models.Resource
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &items))
			require.Len(t, items, 1, q)
			assert.Equal(t, rMatch.ID, items[0].ID, q)
		}

		// 2. HTML list
		reqHTML := httptest.NewRequest(http.MethodGet, "/resources?NamePrefix=/metacase/&metaquery=a:EQ:1", nil)
		reqHTML.Header.Set("Accept", "text/html")
		rrHTML := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrHTML, reqHTML)
		require.Equal(t, http.StatusOK, rrHTML.Code)
		assert.Contains(t, rrHTML.Body.String(), "/metacase/match.jpg")
		assert.NotContains(t, rrHTML.Body.String(), "/metacase/other.jpg")

		// 3. Entity picker
		for _, inner := range []string{
			"NamePrefix=/metacase/&MetaQuery=a:EQ:1",
			"NamePrefix=/metacase/&metaquery=a:EQ:1",
		} {
			rrPicker := tc.MakeRequest(http.MethodGet, "/v1/entity-picker?entity=resource&filter="+url.QueryEscape(inner), nil)
			require.Equal(t, http.StatusOK, rrPicker.Code, inner+": "+rrPicker.Body.String())
			var pickerResp struct {
				Items []struct {
					Value struct {
						ID uint `json:"ID"`
					} `json:"value"`
				} `json:"items"`
			}
			require.NoError(t, json.Unmarshal(rrPicker.Body.Bytes(), &pickerResp))
			require.Len(t, pickerResp.Items, 1, inner)
			assert.Equal(t, rMatch.ID, pickerResp.Items[0].Value.ID, inner)
		}

		// 4. Mass-edit
		tag := &models.Tag{Name: "metacase-mass-edit-tag"}
		require.NoError(t, tc.DB.Create(tag).Error)
		rrME := tc.MakeRequest(http.MethodPost, "/v1/resources/massEdit", map[string]any{
			"Target":        "filter",
			"Filter":        "NamePrefix=/metacase/&metaquery=a:EQ:1",
			"ExpectedCount": 1,
			"TagsOp":        "add",
			"TagIds":        []uint{tag.ID},
		})
		require.Equal(t, http.StatusOK, rrME.Code, rrME.Body.String())

		var taggedIDs []uint
		require.NoError(t, tc.DB.Raw("SELECT resource_id FROM resource_tags WHERE tag_id = ?", tag.ID).Pluck("resource_id", &taggedIDs).Error)
		assert.Equal(t, []uint{rMatch.ID}, taggedIDs)
	})

	t.Run("entity picker rejects conflicting parameters inside filter and constraints", func(t *testing.T) {
		conflictInner := url.QueryEscape("NamePrefix=/foo/a&namePrefix=/foo/b")
		rrFilter := tc.MakeRequest(http.MethodGet, "/v1/entity-picker?entity=resource&filter="+conflictInner, nil)
		assert.Equal(t, http.StatusBadRequest, rrFilter.Code, rrFilter.Body.String())

		rrConstraints := tc.MakeRequest(http.MethodGet, "/v1/entity-picker?entity=resource&constraints="+conflictInner, nil)
		assert.Equal(t, http.StatusBadRequest, rrConstraints.Code, rrConstraints.Body.String())

		rrResolve := tc.MakeRequest(http.MethodGet, fmt.Sprintf("/v1/entity-picker/resolve?entity=resource&id=%d&constraints=%s", rFoo.ID, conflictInner), nil)
		assert.Equal(t, http.StatusBadRequest, rrResolve.Code, rrResolve.Body.String())
	})
}

func TestHTMLResourceListCaseInsensitiveQueryValuesAndMaxResultsIgnored(t *testing.T) {
	tc := SetupTestEnv(t)

	names := []string{
		"/htmlcase/a.jpg",
		"/htmlcase/b.jpg",
		"/htmlcase/c.jpg",
		"/htmlcase/d.jpg",
		"/htmlcase/e.jpg",
		"/htmlcase/f.jpg",
	}
	for i, name := range names {
		res := &models.Resource{
			Name:        name,
			Location:    fmt.Sprintf("2026/htmlcase-%d.jpg", i),
			ContentType: "image/jpeg",
			FileSize:    10,
		}
		require.NoError(t, tc.DB.Create(res).Error)
	}

	t.Run("uppercase NAME filters matching resources on /resources", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/resources?NamePrefix=/htmlcase/&NAME=a.jpg", nil)
		req.Header.Set("Accept", "text/html")
		rr := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		body := rr.Body.String()
		assert.Contains(t, body, "/htmlcase/a.jpg")
		assert.NotContains(t, body, "/htmlcase/b.jpg")
	})

	t.Run("MaxResults query parameter does not truncate HTML /resources page below resultsPerPage", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/resources?NamePrefix=/htmlcase/&MaxResults=1", nil)
		req.Header.Set("Accept", "text/html")
		rr := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		body := rr.Body.String()
		for _, name := range names {
			assert.Contains(t, body, name, "expected all 6 matching resources to render on page 1 despite MaxResults=1")
		}
	})
}

func TestConflictingQueryParamsIgnoreUnknownPresentationKeysAndCanonicalizePagination(t *testing.T) {
	tc := SetupTestEnv(t)

	for i, name := range []string{"/a/first.jpg", "/a/second.jpg", "/a/third.jpg"} {
		res := &models.Resource{
			Name:        name,
			Location:    fmt.Sprintf("2026/pres-a-%d.jpg", i),
			ContentType: "image/jpeg",
			FileSize:    10,
		}
		require.NoError(t, tc.DB.Create(res).Error)
	}

	t.Run("HTML /resources with uppercase Page=1 generates canonical next-page link without duplicate Page", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/resources?NamePrefix=/a/&Page=1&pageSize=1", nil)
		req.Header.Set("Accept", "text/html")
		rr := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		body := rr.Body.String()

		nextLinkRe := regexp.MustCompile(`href="([^"]+)"\s+data-pagination-next`)
		matches := nextLinkRe.FindStringSubmatch(body)
		require.Len(t, matches, 2, "expected data-pagination-next anchor in HTML pagination")

		nextHref := html.UnescapeString(matches[1])
		parsedNext, err := url.Parse(nextHref)
		require.NoError(t, err)
		q := parsedNext.Query()
		for k := range q {
			if strings.EqualFold(k, "page") {
				assert.Equal(t, "page", k, "pagination link must not retain non-canonical Page key: %s", nextHref)
			}
		}
		assert.Equal(t, []string{"2"}, q["page"], "nextHref=%s", nextHref)
		assert.Equal(t, "/a/", q.Get("NamePrefix"), "nextHref=%s", nextHref)
		assert.Equal(t, "1", q.Get("pageSize"), "nextHref=%s", nextHref)

		// Following the generated next-page link succeeds with 200.
		reqNext := httptest.NewRequest(http.MethodGet, nextHref, nil)
		reqNext.Header.Set("Accept", "text/html")
		rrNext := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrNext, reqNext)
		assert.Equal(t, http.StatusOK, rrNext.Code)

		// Even if a caller manually sends mixed-case Page=1&page=2 on /resources,
		// ResourceSearchQuery does not decode Page so it returns 200 rather than 400.
		reqMixed := httptest.NewRequest(http.MethodGet, "/resources?NamePrefix=/a/&Page=1&page=2&pageSize=1", nil)
		reqMixed.Header.Set("Accept", "text/html")
		rrMixed := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrMixed, reqMixed)
		assert.Equal(t, http.StatusOK, rrMixed.Code)
	})

	t.Run("timeline API and HTML ignore mixed-case presentation params like Columns/columns and TimelineMode/timelineMode", func(t *testing.T) {
		rrAPI := tc.MakeRequest(http.MethodGet, "/v1/resources/timeline?NamePrefix=/a/&Columns=12&columns=13", nil)
		assert.Equal(t, http.StatusOK, rrAPI.Code, rrAPI.Body.String())

		reqHTML := httptest.NewRequest(http.MethodGet, "/resources/timeline?NamePrefix=/a/&Columns=12&columns=13&TimelineMode=updated&timelineMode=created", nil)
		reqHTML.Header.Set("Accept", "text/html")
		rrHTML := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrHTML, reqHTML)
		assert.Equal(t, http.StatusOK, rrHTML.Code)
	})

	t.Run("entity picker still rejects conflicting Page=1&page=2 because EntityPickerQuery decodes Page", func(t *testing.T) {
		rr := tc.MakeRequest(http.MethodGet, "/v1/entity-picker?entity=resource&Page=1&page=2", nil)
		assert.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
	})

	t.Run("unresolved dotted keys under decoded roots are ignored while valid nested numeric index conflicts still return 400", func(t *testing.T) {
		rr := tc.MakeRequest(http.MethodGet, "/v1/resources?NamePrefix=/a/&NamePrefix.extra=x&nameprefix.extra=y", nil)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		var items []models.Resource
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &items))
		assert.Len(t, items, 3)

		rrOther := tc.MakeRequest(http.MethodGet, "/v1/resources?NamePrefix=/a/&Tags.foo=x&tags.foo=y&MetaQuery.0.NoSuchField=x&metaquery.0.nosuchfield=y", nil)
		require.Equal(t, http.StatusOK, rrOther.Code, rrOther.Body.String())

		rrMetaConflict := tc.MakeRequest(http.MethodGet, "/v1/resources?NamePrefix=/a/&MetaQuery.0.Key=a&MetaQuery.00.Key=b", nil)
		assert.Equal(t, http.StatusBadRequest, rrMetaConflict.Code, rrMetaConflict.Body.String())

		// Indexed scalar slices like Tags.0 are ignored by gorilla/schema, so they
		// do not filter resources and do not raise false-positive conflict errors.
		rrTagsIndexed := tc.MakeRequest(http.MethodGet, "/v1/resources?NamePrefix=/a/&Tags.0=999999&Tags.00=888888", nil)
		require.Equal(t, http.StatusOK, rrTagsIndexed.Code, rrTagsIndexed.Body.String())
		var indexedItems []models.Resource
		require.NoError(t, json.Unmarshal(rrTagsIndexed.Body.Bytes(), &indexedItems))
		assert.Len(t, indexedItems, 3, "gorilla/schema ignores Tags.0 so all 3 untagged /a/ resources are returned")
	})
}

func TestHTMLTagBadgeWithQueryMergesCaseVariantTagsAndMarksActive(t *testing.T) {
	tc := SetupTestEnv(t)

	tag1 := &models.Tag{Name: "badge-case-tag-one"}
	tag2 := &models.Tag{Name: "badge-case-tag-two"}
	require.NoError(t, tc.DB.Create(tag1).Error)
	require.NoError(t, tc.DB.Create(tag2).Error)

	res := &models.Resource{
		Name:        "/badgecase/item.jpg",
		Location:    "2026/badgecase-item.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
	}
	require.NoError(t, tc.DB.Create(res).Error)
	require.NoError(t, tc.DB.Model(res).Association("Tags").Append(tag1, tag2))

	// Request with uppercase Tags=<tag1.ID> and uppercase Page=1.
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/resources?NamePrefix=/&Tags=%d&Page=1", tag1.ID), nil)
	req.Header.Set("Accept", "text/html")
	rr := httptest.NewRecorder()
	tc.Router.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)

	body := rr.Body.String()

	// Find both card badge anchors by their tag text.
	badgeRe := regexp.MustCompile(`<a class="([^"]*card-badge[^"]*)" href='([^']+)'>\s*([^<\s]+)\s*</a>`)
	matches := badgeRe.FindAllStringSubmatch(body, -1)

	type badgeInfo struct {
		class string
		href  string
	}
	badges := make(map[string]badgeInfo)
	for _, m := range matches {
		badges[m[3]] = badgeInfo{
			class: m[1],
			href:  html.UnescapeString(m[2]),
		}
	}

	b1, ok := badges[tag1.Name]
	require.True(t, ok, "expected card badge for %s in HTML", tag1.Name)
	b2, ok := badges[tag2.Name]
	require.True(t, ok, "expected card badge for %s in HTML", tag2.Name)

	// 1. Tag 1 must be marked active and its toggle link must remove Tags cleanly and return 200.
	assert.Contains(t, b1.class, "card-badge--tag-active", "tag 1 should be marked active despite uppercase ?Tags=")
	parsed1, err := url.Parse(b1.href)
	require.NoError(t, err)
	q1 := parsed1.Query()
	for k := range q1 {
		assert.False(t, strings.EqualFold(k, "tags"), "tag 1 toggle-off link must remove Tags/tags: %s", b1.href)
		assert.False(t, strings.EqualFold(k, "page"), "tag 1 toggle-off link must strip Page/page: %s", b1.href)
	}
	assert.Equal(t, "/", q1.Get("NamePrefix"), "b1.href=%s", b1.href)

	req1 := httptest.NewRequest(http.MethodGet, b1.href, nil)
	req1.Header.Set("Accept", "text/html")
	rr1 := httptest.NewRecorder()
	tc.Router.ServeHTTP(rr1, req1)
	assert.Equal(t, http.StatusOK, rr1.Code, "following tag 1 toggle-off link %s must return 200", b1.href)

	// 2. Tag 2 must NOT be marked active, its rendered href must merge existing Tags=<tag1>
	//    and new <tag2> under ONE canonical `tags` key (no Tags=1&tags=2), and following it
	//    must return HTTP 200.
	assert.NotContains(t, b2.class, "card-badge--tag-active", "tag 2 should not be marked active")
	parsed2, err := url.Parse(b2.href)
	require.NoError(t, err)
	q2 := parsed2.Query()
	var tagKeyCount int
	for k := range q2 {
		if strings.EqualFold(k, "tags") {
			assert.Equal(t, "tags", k, "tag 2 link must not retain non-canonical Tags key: %s", b2.href)
			tagKeyCount++
		}
		assert.False(t, strings.EqualFold(k, "page"), "tag 2 link must strip Page/page: %s", b2.href)
	}
	assert.Equal(t, 1, tagKeyCount, "tag 2 link must emit tags under one spelling only: %s", b2.href)
	assert.Equal(t, []string{fmt.Sprintf("%d", tag1.ID), fmt.Sprintf("%d", tag2.ID)}, q2["tags"], "b2.href=%s", b2.href)
	assert.Equal(t, "/", q2.Get("NamePrefix"), "b2.href=%s", b2.href)

	req2 := httptest.NewRequest(http.MethodGet, b2.href, nil)
	req2.Header.Set("Accept", "text/html")
	rr2 := httptest.NewRecorder()
	tc.Router.ServeHTTP(rr2, req2)
	assert.Equal(t, http.StatusOK, rr2.Code, "following tag 2 link %s must return 200", b2.href)
}

func TestSameSpellingNestedScalarConflictsRejectedAcrossSurfaces(t *testing.T) {
	tc := SetupTestEnv(t)

	tagA := &models.Tag{Name: "same-nested-tag-a"}
	tagB := &models.Tag{Name: "same-nested-tag-b"}
	require.NoError(t, tc.DB.Create(tagA).Error)
	require.NoError(t, tc.DB.Create(tagB).Error)

	resMatch := &models.Resource{
		Name:        "/samenested/match.jpg",
		Location:    "2026/samenested-match.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
		Meta:        []byte(`{"rating": 5}`),
	}
	resOther := &models.Resource{
		Name:        "/samenested/other.jpg",
		Location:    "2026/samenested-other.jpg",
		ContentType: "image/jpeg",
		FileSize:    10,
		Meta:        []byte(`{"status": "draft"}`),
	}
	require.NoError(t, tc.DB.Create(resMatch).Error)
	require.NoError(t, tc.DB.Create(resOther).Error)
	require.NoError(t, tc.DB.Model(resMatch).Association("Tags").Append(tagA))
	require.NoError(t, tc.DB.Model(resOther).Association("Tags").Append(tagB))

	tagWrite := &models.Tag{Name: "same-nested-write-tag"}
	require.NoError(t, tc.DB.Create(tagWrite).Error)

	conflictQuery := "NamePrefix=/samenested/&MetaQuery.0.Key=rating&MetaQuery.0.Key=status&MetaQuery.0.Operation=NE"
	identicalQuery := "NamePrefix=/samenested/&MetaQuery.0.Key=rating&MetaQuery.0.Key=rating&MetaQuery.0.Operation=NE"
	metaIndexedOKQuery := "NamePrefix=/samenested/&MetaQuery.0=rating:EQ:5"
	metaIndexedConflictQuery := "NamePrefix=/samenested/&MetaQuery.0=rating:EQ:5&MetaQuery.00=status:EQ:draft"

	t.Run("API resource list", func(t *testing.T) {
		rrConflict := tc.MakeRequest(http.MethodGet, "/v1/resources?"+conflictQuery, nil)
		assert.Equal(t, http.StatusBadRequest, rrConflict.Code, rrConflict.Body.String())

		rrOK := tc.MakeRequest(http.MethodGet, "/v1/resources?"+identicalQuery, nil)
		require.Equal(t, http.StatusOK, rrOK.Code, rrOK.Body.String())
		var okItems []models.Resource
		require.NoError(t, json.Unmarshal(rrOK.Body.Bytes(), &okItems))
		require.Len(t, okItems, 1)
		assert.Equal(t, resMatch.ID, okItems[0].ID)

		// MetaQuery.0=rating:EQ:5 is decoded via the registered ColumnMeta converter and returns only resMatch.
		rrMeta0 := tc.MakeRequest(http.MethodGet, "/v1/resources?"+metaIndexedOKQuery, nil)
		require.Equal(t, http.StatusOK, rrMeta0.Code, rrMeta0.Body.String())
		var meta0Items []models.Resource
		require.NoError(t, json.Unmarshal(rrMeta0.Body.Bytes(), &meta0Items))
		require.Len(t, meta0Items, 1)
		assert.Equal(t, resMatch.ID, meta0Items[0].ID)

		rrMeta0Conflict := tc.MakeRequest(http.MethodGet, "/v1/resources?"+metaIndexedConflictQuery, nil)
		assert.Equal(t, http.StatusBadRequest, rrMeta0Conflict.Code, rrMeta0Conflict.Body.String())

		// Real Tags=<id> filters strictly to resMatch; conflicting Tags=<A>&tags=<B> returns 400.
		rrTagFilter := tc.MakeRequest(http.MethodGet, fmt.Sprintf("/v1/resources?NamePrefix=/samenested/&Tags=%d", tagA.ID), nil)
		require.Equal(t, http.StatusOK, rrTagFilter.Code, rrTagFilter.Body.String())
		var tagItems []models.Resource
		require.NoError(t, json.Unmarshal(rrTagFilter.Body.Bytes(), &tagItems))
		require.Len(t, tagItems, 1)
		assert.Equal(t, resMatch.ID, tagItems[0].ID)

		rrTagConflict := tc.MakeRequest(http.MethodGet, fmt.Sprintf("/v1/resources?NamePrefix=/samenested/&Tags=%d&tags=%d", tagA.ID, tagB.ID), nil)
		assert.Equal(t, http.StatusBadRequest, rrTagConflict.Code, rrTagConflict.Body.String())

		// Indexed scalar slice Tags.0 is ignored by gorilla/schema (returns both /samenested/ resources,
		// not filtered to tagA), and therefore does not produce a false-positive 400 conflict.
		rrTagsIndexed := tc.MakeRequest(http.MethodGet, fmt.Sprintf("/v1/resources?NamePrefix=/samenested/&Tags.0=%d&Tags.0=%d", tagA.ID, tagB.ID), nil)
		require.Equal(t, http.StatusOK, rrTagsIndexed.Code, rrTagsIndexed.Body.String())
		var indexedTagItems []models.Resource
		require.NoError(t, json.Unmarshal(rrTagsIndexed.Body.Bytes(), &indexedTagItems))
		require.Len(t, indexedTagItems, 2)
		gotIDs := []uint{indexedTagItems[0].ID, indexedTagItems[1].ID}
		assert.ElementsMatch(t, []uint{resMatch.ID, resOther.ID}, gotIDs)
	})

	t.Run("API resource view", func(t *testing.T) {
		rrConflict := tc.MakeRequest(http.MethodGet, "/v1/resource/view?"+conflictQuery, nil)
		assert.Equal(t, http.StatusBadRequest, rrConflict.Code, rrConflict.Body.String())

		rrOK := tc.MakeRequest(http.MethodGet, "/v1/resource/view?"+identicalQuery, nil)
		assert.NotEqual(t, http.StatusBadRequest, rrOK.Code, rrOK.Body.String())
	})

	t.Run("HTML resource list", func(t *testing.T) {
		reqConflict := httptest.NewRequest(http.MethodGet, "/resources?"+conflictQuery, nil)
		reqConflict.Header.Set("Accept", "text/html")
		rrConflict := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrConflict, reqConflict)
		assert.Equal(t, http.StatusBadRequest, rrConflict.Code)

		reqOK := httptest.NewRequest(http.MethodGet, "/resources?"+identicalQuery, nil)
		reqOK.Header.Set("Accept", "text/html")
		rrOK := httptest.NewRecorder()
		tc.Router.ServeHTTP(rrOK, reqOK)
		assert.Equal(t, http.StatusOK, rrOK.Code)
	})

	t.Run("entity picker", func(t *testing.T) {
		rrConflict := tc.MakeRequest(http.MethodGet, "/v1/entity-picker?entity=resource&filter="+url.QueryEscape(conflictQuery), nil)
		assert.Equal(t, http.StatusBadRequest, rrConflict.Code, rrConflict.Body.String())

		rrOK := tc.MakeRequest(http.MethodGet, "/v1/entity-picker?entity=resource&filter="+url.QueryEscape(identicalQuery), nil)
		assert.Equal(t, http.StatusOK, rrOK.Code, rrOK.Body.String())
	})

	t.Run("massEdit resources refuses conflicting nested scalar and mutates nothing", func(t *testing.T) {
		rrME := tc.MakeRequest(http.MethodPost, "/v1/resources/massEdit", map[string]any{
			"Target":        "filter",
			"Filter":        conflictQuery,
			"ExpectedCount": 1,
			"TagsOp":        "add",
			"TagIds":        []uint{tagWrite.ID},
		})
		assert.Equal(t, http.StatusBadRequest, rrME.Code, rrME.Body.String())

		var tagRows int64
		require.NoError(t, tc.DB.Raw("SELECT COUNT(*) FROM resource_tags WHERE tag_id = ?", tagWrite.ID).Scan(&tagRows).Error)
		assert.Equal(t, int64(0), tagRows)
	})
}

func TestStrictEntityIDRejectsConflictingAndMalformedParams(t *testing.T) {
	tc := SetupTestEnv(t)

	sendForm := func(path, formBody string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(formBody))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		rr := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr, req)
		return rr
	}

	sendJSON := func(path, jsonBody string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(jsonBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		rr := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr, req)
		return rr
	}

	t.Run("note delete rejects conflicting form IDs, conflicting URL IDs, and malformed bodies without deleting URL target", func(t *testing.T) {
		n1 := tc.CreateDummyNote("strict-id-note-1")
		n2 := tc.CreateDummyNote("strict-id-note-2")
		n3 := tc.CreateDummyNote("strict-id-note-3")
		ids := []uint{n1.ID, n2.ID, n3.ID}

		assertAllNotesExist := func(msg string) {
			var count int64
			require.NoError(t, tc.DB.Model(&models.Note{}).Where("id IN ?", ids).Count(&count).Error)
			assert.Equal(t, int64(3), count, msg)
		}

		// Conflicting form IDs alongside URL ?id=n3 must return 400 and delete nothing.
		rrSameCase := sendForm(fmt.Sprintf("/v1/note/delete?id=%d", n3.ID), fmt.Sprintf("id=%d&id=%d", n1.ID, n2.ID))
		assert.Equal(t, http.StatusBadRequest, rrSameCase.Code, rrSameCase.Body.String())
		assertAllNotesExist("same-case conflicting form IDs must not delete any note")

		rrMixedCase := sendForm(fmt.Sprintf("/v1/note/delete?id=%d", n3.ID), fmt.Sprintf("id=%d&ID=%d", n1.ID, n2.ID))
		assert.Equal(t, http.StatusBadRequest, rrMixedCase.Code, rrMixedCase.Body.String())
		assertAllNotesExist("mixed-case conflicting form IDs must not delete any note")

		// Malformed JSON body alongside URL ?id=n3 must return 400 and delete nothing.
		rrBadJSON := sendJSON(fmt.Sprintf("/v1/note/delete?id=%d", n3.ID), "{malformed")
		assert.Equal(t, http.StatusBadRequest, rrBadJSON.Code, rrBadJSON.Body.String())
		assertAllNotesExist("malformed JSON body must not fall back to URL id")

		// Conflicting URL IDs with empty or {} JSON body must return 400 and delete nothing.
		for _, body := range []string{"", "{}"} {
			rrURLConflict := sendJSON(fmt.Sprintf("/v1/note/delete?id=%d&ID=%d", n1.ID, n2.ID), body)
			assert.Equal(t, http.StatusBadRequest, rrURLConflict.Code, "body=%q: %s", body, rrURLConflict.Body.String())
			assertAllNotesExist("conflicting URL IDs must not delete any note")
		}

		// Malformed URL ID with empty body must return 400.
		rrBadURL := sendJSON("/v1/note/delete?id=abc", "")
		assert.Equal(t, http.StatusBadRequest, rrBadURL.Code, rrBadURL.Body.String())
		assertAllNotesExist("malformed URL id must not delete any note")

		// Empty JSON body and {} with valid URL ?id= still succeed cleanly.
		rrEmptyOK := sendJSON(fmt.Sprintf("/v1/note/delete?id=%d", n3.ID), "")
		assert.Equal(t, http.StatusOK, rrEmptyOK.Code, rrEmptyOK.Body.String())

		rrObjOK := sendJSON(fmt.Sprintf("/v1/note/delete?id=%d", n2.ID), "{}")
		assert.Equal(t, http.StatusOK, rrObjOK.Code, rrObjOK.Body.String())

		var remaining []uint
		require.NoError(t, tc.DB.Model(&models.Note{}).Where("id IN ?", ids).Pluck("id", &remaining).Error)
		assert.Equal(t, []uint{n1.ID}, remaining)
	})

	t.Run("group delete rejects conflicting form IDs with 400 and zero deletions", func(t *testing.T) {
		g1 := tc.CreateDummyGroup("strict-id-group-1")
		g2 := tc.CreateDummyGroup("strict-id-group-2")
		g3 := tc.CreateDummyGroup("strict-id-group-3")
		ids := []uint{g1.ID, g2.ID, g3.ID}

		rr := sendForm(fmt.Sprintf("/v1/group/delete?id=%d", g3.ID), fmt.Sprintf("id=%d&id=%d", g1.ID, g2.ID))
		assert.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())

		var count int64
		require.NoError(t, tc.DB.Model(&models.Group{}).Where("id IN ?", ids).Count(&count).Error)
		assert.Equal(t, int64(3), count, "all 3 groups must survive conflicting form IDs")
	})

	t.Run("category delete rejects conflicting form IDs with 400 and zero deletions", func(t *testing.T) {
		c1 := &models.Category{Name: "strict-id-cat-1"}
		c2 := &models.Category{Name: "strict-id-cat-2"}
		c3 := &models.Category{Name: "strict-id-cat-3"}
		require.NoError(t, tc.DB.Create(c1).Error)
		require.NoError(t, tc.DB.Create(c2).Error)
		require.NoError(t, tc.DB.Create(c3).Error)
		ids := []uint{c1.ID, c2.ID, c3.ID}

		rr := sendForm(fmt.Sprintf("/v1/category/delete?id=%d", c3.ID), fmt.Sprintf("id=%d&id=%d", c1.ID, c2.ID))
		assert.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())

		var count int64
		require.NoError(t, tc.DB.Model(&models.Category{}).Where("id IN ?", ids).Count(&count).Error)
		assert.Equal(t, int64(3), count, "all 3 categories must survive conflicting form IDs")
	})

	t.Run("series delete and get reject conflicting or malformed IDs with 400 and zero deletions", func(t *testing.T) {
		s1 := &models.Series{Name: "Strict ID Series 1", Slug: "strict-id-series-1"}
		s2 := &models.Series{Name: "Strict ID Series 2", Slug: "strict-id-series-2"}
		s3 := &models.Series{Name: "Strict ID Series 3", Slug: "strict-id-series-3"}
		require.NoError(t, tc.DB.Create(s1).Error)
		require.NoError(t, tc.DB.Create(s2).Error)
		require.NoError(t, tc.DB.Create(s3).Error)
		ids := []uint{s1.ID, s2.ID, s3.ID}

		rrDel := sendForm(fmt.Sprintf("/v1/series/delete?id=%d", s3.ID), fmt.Sprintf("id=%d&id=%d", s1.ID, s2.ID))
		assert.Equal(t, http.StatusBadRequest, rrDel.Code, rrDel.Body.String())

		var count int64
		require.NoError(t, tc.DB.Model(&models.Series{}).Where("id IN ?", ids).Count(&count).Error)
		assert.Equal(t, int64(3), count, "all 3 series must survive conflicting form IDs")

		rrGetConflict := tc.MakeRequest(http.MethodGet, fmt.Sprintf("/v1/series?id=%d&ID=%d", s1.ID, s2.ID), nil)
		assert.Equal(t, http.StatusBadRequest, rrGetConflict.Code, rrGetConflict.Body.String())

		rrGetBad := tc.MakeRequest(http.MethodGet, "/v1/series?id=abc", nil)
		assert.Equal(t, http.StatusBadRequest, rrGetBad.Code, rrGetBad.Body.String())

		rrGetOK := tc.MakeRequest(http.MethodGet, fmt.Sprintf("/v1/series?id=%d", s1.ID), nil)
		assert.Equal(t, http.StatusOK, rrGetOK.Code, rrGetOK.Body.String())
	})
}
