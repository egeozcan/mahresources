package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/application_context"
	"mahresources/models"
)

func deleteLogCount(t *testing.T, tc *TestContext, entityType string, id uint) int64 {
	t.Helper()
	var n int64
	require.NoError(t, tc.DB.Model(&models.LogEntry{}).
		Where("entity_type = ? AND entity_id = ? AND action = ?", entityType, id, models.LogActionDelete).
		Count(&n).Error)
	return n
}

// POST /v1/tag/delete is the tag page's Delete button and `mr tag delete`. It
// must run the same delete as /v1/tags/delete: the activity-log entry and the
// JSON contract {"id": N} included (#128).
func TestSingleTagDeleteWritesAuditEntry(t *testing.T) {
	tc := SetupTestEnv(t)
	tag := &models.Tag{Name: "single-delete-audited"}
	require.NoError(t, tc.DB.Create(tag).Error)

	rr := tc.MakeRequest(http.MethodPost, fmt.Sprintf("/v1/tag/delete?Id=%d", tag.ID), nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var body map[string]uint
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	require.Equal(t, map[string]uint{"id": tag.ID}, body)
	require.Equal(t, int64(1), deleteLogCount(t, tc, "tag", tag.ID))

	missing := tc.MakeRequest(http.MethodPost, "/v1/tag/delete?id=987654", nil)
	require.Equal(t, http.StatusNotFound, missing.Code, missing.Body.String())
	none := tc.MakeRequest(http.MethodPost, "/v1/tag/delete", nil)
	require.Equal(t, http.StatusBadRequest, none.Code, none.Body.String())
}

// A plugin's before_tag_delete veto and its after_tag_delete subscription hold
// for the single delete route too (#128).
func TestSingleTagDeleteRunsPluginHooks(t *testing.T) {
	pluginDir := t.TempDir()
	pluginName := "tag-guard"
	require.NoError(t, os.MkdirAll(filepath.Join(pluginDir, pluginName), 0755))
	lua := `
plugin = { name = "tag-guard", version = "1.0", description = "vetoes the first tag delete" }

local seen = 0
function init()
    mah.on("before_tag_delete", function(data)
        seen = seen + 1
        if seen == 1 then
            mah.abort("protected")
        end
        return data
    end)
    mah.on("after_tag_delete", function(data)
        mah.db.create_tag({ name = "after-" .. data.name })
    end)
end
`
	require.NoError(t, os.WriteFile(filepath.Join(pluginDir, pluginName, "plugin.lua"), []byte(lua), 0644))
	tc := setupTestEnvWithConfig(t, func(cfg *application_context.MahresourcesConfig) {
		cfg.PluginPath = pluginDir
	})
	require.NotNil(t, tc.AppCtx.PluginManager())
	require.NoError(t, tc.AppCtx.PluginManager().EnablePlugin(pluginName))

	protected := &models.Tag{Name: "protected"}
	require.NoError(t, tc.DB.Create(protected).Error)
	group := tc.CreateDummyGroup("tag-guard-owner")
	require.NoError(t, tc.DB.Exec("INSERT INTO group_tags (group_id, tag_id) VALUES (?, ?)", group.ID, protected.ID).Error)

	rr := tc.MakeRequest(http.MethodPost, fmt.Sprintf("/v1/tag/delete?Id=%d", protected.ID), nil)
	require.GreaterOrEqual(t, rr.Code, 400, "the veto must refuse the delete: %s", rr.Body.String())
	var count int64
	require.NoError(t, tc.DB.Model(&models.Tag{}).Where("id = ?", protected.ID).Count(&count).Error)
	require.Equal(t, int64(1), count, "a vetoed tag must survive")
	require.NoError(t, tc.DB.Table("group_tags").Where("tag_id = ?", protected.ID).Count(&count).Error)
	require.Equal(t, int64(1), count, "a vetoed tag keeps its join rows")

	plain := &models.Tag{Name: "plain"}
	require.NoError(t, tc.DB.Create(plain).Error)
	rr = tc.MakeRequest(http.MethodPost, fmt.Sprintf("/v1/tag/delete?Id=%d", plain.ID), nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.NoError(t, tc.DB.Model(&models.Tag{}).Where("name = ?", "after-plain").Count(&count).Error)
	require.Equal(t, int64(1), count, "after_tag_delete must fire for the single delete")
}

// POST /v1/query/delete goes through DeleteQuery as well: the audit entry and
// the scrub of note blocks that referenced the query.
func TestSingleQueryDeleteWritesAuditEntry(t *testing.T) {
	tc := SetupTestEnv(t)
	query := &models.Query{Name: "single-delete-query", Text: "SELECT 1"}
	require.NoError(t, tc.DB.Create(query).Error)

	rr := tc.MakeRequest(http.MethodPost, fmt.Sprintf("/v1/query/delete?Id=%d", query.ID), nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var body map[string]uint
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	require.Equal(t, map[string]uint{"id": query.ID}, body)
	require.Equal(t, int64(1), deleteLogCount(t, tc, "query", query.ID))
}

// A table block that points at the query loses that reference when the query is
// deleted through POST /v1/query/delete.
func TestSingleQueryDeleteScrubsNoteBlockReference(t *testing.T) {
	tc := SetupTestEnv(t)
	query := &models.Query{Name: "scrubbed-query", Text: "SELECT 1"}
	require.NoError(t, tc.DB.Create(query).Error)
	note := &models.Note{Name: "scrub-note"}
	require.NoError(t, tc.DB.Create(note).Error)
	block := &models.NoteBlock{
		NoteID:   note.ID,
		Type:     "table",
		Position: "a",
		Content:  []byte(fmt.Sprintf(`{"queryId":%d,"keep":"me"}`, query.ID)),
	}
	require.NoError(t, tc.DB.Create(block).Error)

	rr := tc.MakeRequest(http.MethodPost, fmt.Sprintf("/v1/query/delete?Id=%d", query.ID), nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

	var content string
	require.NoError(t, tc.DB.Raw("SELECT CAST(content AS TEXT) FROM note_blocks WHERE id = ?", block.ID).Scan(&content).Error)
	var raw map[string]any
	require.NoError(t, json.Unmarshal([]byte(content), &raw))
	require.NotContains(t, raw, "queryId", "the deleted query's reference must be scrubbed")
	require.Equal(t, "me", raw["keep"])
}

// A body that cannot be parsed is refused before anything is deleted, as the old
// shared delete factory did; the URL id is used only after a successful parse.
func TestSingleDeleteMalformedBodyIsRefused(t *testing.T) {
	tc := SetupTestEnv(t)
	tag := &models.Tag{Name: "malformed-body-tag"}
	require.NoError(t, tc.DB.Create(tag).Error)
	query := &models.Query{Name: "malformed-body-query", Text: "SELECT 1"}
	require.NoError(t, tc.DB.Create(query).Error)
	group := tc.CreateDummyGroup("malformed-owner")
	require.NoError(t, tc.DB.Exec("INSERT INTO group_tags (group_id, tag_id) VALUES (?, ?)", group.ID, tag.ID).Error)

	send := func(path, body string) int {
		req, _ := http.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr, req)
		return rr.Code
	}
	// Not JSON at all, a valid object followed by garbage, and two JSON values.
	for _, body := range []string{"{not json", "{} garbage", "{} {}"} {
		require.Equal(t, http.StatusBadRequest, send(fmt.Sprintf("/v1/tag/delete?id=%d", tag.ID), body), body)
		require.Equal(t, http.StatusBadRequest, send(fmt.Sprintf("/v1/query/delete?id=%d", query.ID), body), body)
	}

	var n int64
	require.NoError(t, tc.DB.Model(&models.Tag{}).Where("id = ?", tag.ID).Count(&n).Error)
	require.Equal(t, int64(1), n, "the tag must survive a malformed request")
	require.NoError(t, tc.DB.Table("group_tags").Where("tag_id = ?", tag.ID).Count(&n).Error)
	require.Equal(t, int64(1), n, "the tag keeps its references")
	require.NoError(t, tc.DB.Model(&models.Query{}).Where("id = ?", query.ID).Count(&n).Error)
	require.Equal(t, int64(1), n, "the query must survive a malformed request")
}

// An empty JSON body is not malformed: the id comes from the URL, and the
// response is the {"id": N} the shared delete factory always answered.
func TestSingleDeleteWithEmptyJSONBodyUsesTheURLID(t *testing.T) {
	tc := SetupTestEnv(t)
	tag := &models.Tag{Name: "empty-body-tag"}
	require.NoError(t, tc.DB.Create(tag).Error)
	query := &models.Query{Name: "empty-body-query", Text: "SELECT 1"}
	require.NoError(t, tc.DB.Create(query).Error)

	for path, id := range map[string]uint{
		fmt.Sprintf("/v1/tag/delete?id=%d", tag.ID):     tag.ID,
		fmt.Sprintf("/v1/query/delete?id=%d", query.ID): query.ID,
	} {
		req, _ := http.NewRequest(http.MethodPost, path, strings.NewReader(""))
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code, "%s: %s", path, rr.Body.String())
		require.JSONEq(t, fmt.Sprintf(`{"id":%d}`, id), rr.Body.String(), path)
	}
	var n int64
	require.NoError(t, tc.DB.Model(&models.Tag{}).Where("id = ?", tag.ID).Count(&n).Error)
	require.Zero(t, n)
	require.NoError(t, tc.DB.Model(&models.Query{}).Where("id = ?", query.ID).Count(&n).Error)
	require.Zero(t, n)
}
