package api_tests

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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
}
