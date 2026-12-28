package api_tests

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/models"
)

func writeMetaEditorAccessPlugin(t *testing.T, root, name string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, name), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, name, "plugin.lua"), []byte(`
plugin = {name="`+name+`",version="1.0.0",description="meta editor access",api_version=1,capabilities={"render"}}
function init()
    mah.meta_editor({
        type = "ed",
        label = "Editor `+name+`",
        scripts = { "ed.js" },
        styles = { "ed.css" },
        match = { paths = { "rating" } },
        ui = { layout = "card", accent_color = "#b45309" },
        render = function(ctx)
            local ro = ctx.read_only and "ro" or "rw"
            return '<div data-me="`+name+`" data-ro="' .. ro .. '">' .. mah.html_escape(tostring(ctx.value or "")) .. '</div>'
        end,
    })
end`), 0o644))
}

func TestPluginMetaEditors_CatalogueAndRenderAccess(t *testing.T) {
	tc := setupPluginEnv(t, true, writeMetaEditorAccessPlugin, "opened", "closed")
	require.NoError(t, tc.AppCtx.SetPluginScopedAccess("opened", true))

	g := &models.Group{Name: "me-scope"}
	require.NoError(t, tc.DB.Create(g).Error)

	scoped := scopedUserBearer(t, tc, g.ID)
	guest := bearerFor(t, tc, "me-guest", models.RoleGuest, &g.ID)
	admin := roleBearer(t, tc, models.RoleAdmin)
	unscoped := roleBearer(t, tc, models.RoleUser)

	listFor := func(bearer string) []map[string]any {
		rr := doReq(tc, http.MethodGet, "/v1/plugin/metaEditors", map[string]string{
			"Accept":        "application/json",
			"Authorization": bearer,
		}, nil, nil)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		var items []map[string]any
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &items))
		return items
	}

	// Admin and unscoped user see both plugins; scripts/styles are withheld from catalogue.
	for label, bearer := range map[string]string{"admin": admin, "unscoped": unscoped} {
		items := listFor(bearer)
		require.Len(t, items, 2, label)
		for _, item := range items {
			_, hasScripts := item["scripts"]
			_, hasStyles := item["styles"]
			require.False(t, hasScripts, "%s: catalogue must not expose scripts", label)
			require.False(t, hasStyles, "%s: catalogue must not expose styles", label)
		}
	}

	// Scoped user and guest see ONLY the opened plugin.
	for label, bearer := range map[string]string{"scoped": scoped, "guest": guest} {
		items := listFor(bearer)
		require.Len(t, items, 1, label)
		require.Equal(t, "plugin:opened:ed", items[0]["type"], label)
	}

	// Render POST: scoped user and guest may render opened, refused on closed (403).
	renderPost := func(bearer, pluginName, body string) (int, string) {
		rr := doReq(tc, http.MethodPost, "/v1/plugins/"+pluginName+"/meta-editor/render", map[string]string{
			"Accept":        "application/json",
			"Content-Type":  "application/json",
			"Authorization": bearer,
		}, nil, strings.NewReader(body))
		return rr.Code, rr.Body.String()
	}

	code, body := renderPost(scoped, "opened", `{"type":"ed","value":4}`)
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, `data-me=\"opened\"`)
	require.Contains(t, body, `data-ro=\"rw\"`)
	require.Contains(t, body, `/plugins/opened/public/ed.js`)
	require.Contains(t, body, `/plugins/opened/public/ed.css`)

	code, body = renderPost(guest, "opened", `{"type":"ed","value":4}`)
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, `data-ro=\"ro\"`, "guest render must receive read_only=true")
	require.Contains(t, body, `"read_only":true`, "guest render JSON must expose read_only=true for JS controllers")

	for label, bearer := range map[string]string{"scoped": scoped, "guest": guest} {
		code, body = renderPost(bearer, "closed", `{"type":"ed","value":4}`)
		require.Equal(t, http.StatusForbidden, code, "%s: %s", label, body)
	}

	// Error status contracts: 404 unknown type, 400 invalid mode/DOM id, 413 body too large.
	code, _ = renderPost(admin, "opened", `{"type":"nonexistent"}`)
	require.Equal(t, http.StatusNotFound, code)

	code, _ = renderPost(admin, "opened", `{"type":"ed","mode":"bogus"}`)
	require.Equal(t, http.StatusBadRequest, code)

	code, _ = renderPost(admin, "opened", `{"type":"ed","field_id":"bad id!"}`)
	require.Equal(t, http.StatusBadRequest, code)

	// Deeply nested schema paths can generate DOM IDs longer than 96 chars (up to 256 chars allowed).
	longValidID := "field-" + strings.Repeat("nested_segment_", 8) + "color-plugin-error"
	require.Greater(t, len(longValidID), 96)
	require.LessOrEqual(t, len(longValidID), 256)
	code, _ = renderPost(admin, "opened", `{"type":"ed","error_id":"`+longValidID+`"}`)
	require.Equal(t, http.StatusOK, code)

	tooLongID := strings.Repeat("a", 257)
	code, _ = renderPost(admin, "opened", `{"type":"ed","field_id":"`+tooLongID+`"}`)
	require.Equal(t, http.StatusBadRequest, code)

	oversized := `{"type":"ed","value":"` + strings.Repeat("a", 1<<20+1024) + `"}`
	code, _ = renderPost(admin, "opened", oversized)
	require.Equal(t, http.StatusRequestEntityTooLarge, code)
}

func TestPluginMetaEditorRender_RequiresCSRFToken(t *testing.T) {
	tc := setupPluginEnv(t, true, writeMetaEditorAccessPlugin, "opened")
	require.NoError(t, tc.AppCtx.SetPluginScopedAccess("opened", true))

	cookie, token := loginCookieAndCSRF(t, tc)
	reqBody := `{"type":"ed","value":"hello"}`

	h := map[string]string{"Accept": "application/json", "Content-Type": "application/json"}
	rr := doReq(tc, http.MethodPost, "/v1/plugins/opened/meta-editor/render", h, []*http.Cookie{cookie}, strings.NewReader(reqBody))
	require.Equal(t, http.StatusForbidden, rr.Code, "missing CSRF token must be refused: %s", rr.Body.String())

	h["X-CSRF-Token"] = token
	rr = doReq(tc, http.MethodPost, "/v1/plugins/opened/meta-editor/render", h, []*http.Cookie{cookie}, strings.NewReader(reqBody))
	require.Equal(t, http.StatusOK, rr.Code, "valid CSRF token must succeed: %s", rr.Body.String())
}
