package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/models"
)

func writeProbeShortcodePlugin(t *testing.T, root, name string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, name), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, name, "plugin.lua"), []byte(`
plugin = {name="`+name+`",version="1.0.0",description="probe",api_version=1,capabilities={"render"}}
function init()
    mah.shortcode({ name = "probe", label = "Probe", render = function(ctx) return "PLUGIN-RAN" end })
end`), 0644))
}

// A group-limited author's Description or note text block must not make a
// plugin run, or a query read outside the author's subtree, when an
// administrator views it: the viewer would supply the authority for text the
// author chose (#106). The same text in a Note Type template, which only an
// editor or admin writes, still runs both.
func TestUntrustedContentRunsNoPluginOrQueryForAnAdminViewer(t *testing.T) {
	tc := setupPluginEnv(t, true, writeProbeShortcodePlugin, "fake")

	inside := &models.Group{Name: "mallory-scope"}
	outside := &models.Group{Name: "elsewhere"}
	require.NoError(t, tc.DB.Create(inside).Error)
	require.NoError(t, tc.DB.Create(outside).Error)
	require.NoError(t, tc.DB.Create(&models.Note{Name: "secret-outside", OwnerId: &outside.ID}).Error)
	note := &models.Note{Name: "mallory-note", OwnerId: &inside.ID}
	require.NoError(t, tc.DB.Create(note).Error)

	mallory, err := tc.AppCtx.CreateUser(&application_context.UserInput{
		Username: "mallory", Password: "password1", Role: models.RoleUser, ScopeGroupId: &inside.ID,
	})
	require.NoError(t, err)
	raw, _, err := tc.AppCtx.CreateApiToken(mallory.ID, "t", nil)
	require.NoError(t, err)
	malloryBearer := "Bearer " + raw
	admin := roleBearer(t, tc, models.RoleAdmin)

	payload := `[plugin:fake:probe x="1"] [mrql query='name = "secret-outside"' format=list]`
	rr := doReq(tc, http.MethodPost, fmt.Sprintf("/v1/note/editDescription?id=%d", note.ID),
		map[string]string{"Accept": "application/json", "Authorization": malloryBearer, "Content-Type": "application/x-www-form-urlencoded"},
		nil, strings.NewReader(url.Values{"description": {payload}}.Encode()))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	block, err := json.Marshal(map[string]any{"noteId": note.ID, "type": "text", "position": "a", "content": map[string]string{"text": payload}})
	require.NoError(t, err)
	rr = doReq(tc, http.MethodPost, "/v1/note/block",
		map[string]string{"Accept": "application/json", "Authorization": malloryBearer, "Content-Type": "application/json"},
		nil, strings.NewReader(string(block)))
	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())

	page := doReq(tc, http.MethodGet, fmt.Sprintf("/note?id=%d", note.ID), map[string]string{"Accept": "text/html", "Authorization": admin}, nil, nil)
	require.Equal(t, http.StatusOK, page.Code)
	blocks := getRenderedTextBlocks(tc, admin, note.ID)
	require.Equal(t, http.StatusOK, blocks.Code, blocks.Body.String())
	for surface, body := range map[string]string{"note page": page.Body.String(), "renderedTextBlocks": blocks.Body.String()} {
		require.NotContains(t, body, "PLUGIN-RAN", "%s ran the plugin for the admin", surface)
		require.NotContains(t, body, `>secret-outside<`, "%s ran the author's query as the admin", surface)
		require.NotContains(t, body, `href="/note?id=`, "%s rendered a query result", surface)
	}

	// Control: the same text in a Note Type header is a template, and runs.
	nt := &models.NoteType{Name: "trusted-template", CustomHeader: payload}
	require.NoError(t, tc.DB.Create(nt).Error)
	require.NoError(t, tc.DB.Model(note).Update("note_type_id", nt.ID).Error)
	page = doReq(tc, http.MethodGet, fmt.Sprintf("/note?id=%d", note.ID), map[string]string{"Accept": "text/html", "Authorization": admin}, nil, nil)
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), "PLUGIN-RAN", "a template slot must still run plugin shortcodes")
	require.Contains(t, page.Body.String(), "secret-outside", "a template slot must still run queries")
}
