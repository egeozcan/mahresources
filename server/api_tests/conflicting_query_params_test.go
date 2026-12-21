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

		rrTagsConflict := tc.MakeRequest(http.MethodGet, "/v1/resources?NamePrefix=/a/&Tags.0=1&Tags.00=2", nil)
		assert.Equal(t, http.StatusBadRequest, rrTagsConflict.Code, rrTagsConflict.Body.String())
	})
}
