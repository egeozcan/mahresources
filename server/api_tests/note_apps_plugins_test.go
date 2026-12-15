package api_tests

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/models"
)

// Plugins see visitor input (docs/plans/2026-12-14-note-apps.md, "Edge cases"):
// a visitor's create runs the same note hooks as any note write, so a plugin can
// refuse it, and the Exposure panel names the enabled plugins that have such a
// hook so the owner knows who sees what visitors type.

func writeNoteHookPlugin(t *testing.T, root, name, body string) {
	t.Helper()
	dir := filepath.Join(root, name)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	lua := fmt.Sprintf("plugin = { name = %q, version = \"1.0\", description = \"note app hook test\" }\n%s", name, body)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "plugin.lua"), []byte(lua), 0o644))
}

func TestNoteAppPlugins_HooksSeeVisitorInputAndThePanelNamesThem(t *testing.T) {
	root := t.TempDir()
	writeNoteHookPlugin(t, root, "gatekeeper", `
function init()
    mah.on("before_note_create", function(data)
        if data.name == "BLOCKED-BY-PLUGIN" then mah.abort("The gatekeeper refused this entry.") end
        return data
    end)
end`)
	writeNoteHookPlugin(t, root, "copier", `
function init() mah.on("after_note_create", function(data) end) end`)
	writeNoteHookPlugin(t, root, "resources-only", `
function init() mah.on("after_resource_create", function(data) end) end`)
	writeNoteHookPlugin(t, root, "disabled-one", `
function init() mah.on("before_note_create", function(data) return data end) end`)

	tc := setupTestEnvWithConfig(t, func(c *application_context.MahresourcesConfig) {
		shareEnabledConfig(c)
		c.PluginPath = root
	})
	tc.AppCtx.MarkShareServerListening()
	pm := tc.AppCtx.PluginManager()
	require.NotNil(t, pm)
	for _, n := range []string{"gatekeeper", "copier", "resources-only"} {
		require.NoError(t, pm.EnablePlugin(n))
	}

	e := &ownerEnv{t: t, tc: tc}
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	w := e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	exposure := decodeOwnerJSON(t, w)["exposure"].(map[string]any)
	assert.Equal(t, []any{"copier", "gatekeeper"}, exposure["noteHookPlugins"],
		"the enabled plugins with a note hook, sorted; a resource-only and a disabled plugin are not named")

	// A visitor's create reaches the hooks: the gatekeeper refuses it with its own
	// message, nothing is stored, and an ordinary entry goes through.
	g := tc.CreateDummyGroup("hooked entries")
	a := addShareApp(t, tc, tc.CreateDummyNote("hooked app"), "Hooked", `<p>x</p>`, true, rsvpGrant(g.ID, 5))
	res := a.call("rsvps", "create", `{"fields":{"name":"BLOCKED-BY-PLUGIN"}}`)
	assert.Equal(t, http.StatusUnprocessableEntity, res.Code, res.Body.String())
	assert.Equal(t, "invalid", errCode(t, res))
	assert.Contains(t, res.Body.String(), "The gatekeeper refused this entry.")
	var n int64
	require.NoError(t, tc.DB.Model(&models.AppEntry{}).Count(&n).Error)
	assert.Zero(t, n)
	var notes int64
	require.NoError(t, tc.DB.Model(&models.Note{}).Where("owner_id = ?", g.ID).Count(&notes).Error)
	assert.Zero(t, notes, "a refused create leaves no note behind")
	ok := a.call("rsvps", "create", `{"fields":{"name":"Fine"}}`)
	assert.Equal(t, http.StatusOK, ok.Code, ok.Body.String())
}
