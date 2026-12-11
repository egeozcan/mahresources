package api_tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mahresources/models"
)

const draftPluginOutput = "DRAFT-PLUGIN-RAN"

// writeDraftPreviewPlugin registers one shortcode whose output is easy to spot.
func writeDraftPreviewPlugin(t *testing.T, root, name string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	lua := fmt.Sprintf(`
plugin = { name = %q, version = "1.0", description = "draft preview fixture" }

function init()
    mah.shortcode({
        name = "marker",
        label = "Marker",
        description = "prints a marker",
        render = function(ctx) return %q end,
    })
end
`, name, draftPluginOutput)
	if err := os.WriteFile(filepath.Join(dir, "plugin.lua"), []byte(lua), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

// A generated draft is previewed before anyone has read it, so the editor
// asks for draft:true and no plugin code runs for it. Without the flag the
// same request renders the plugin, as the live slot previews always have.
func TestTemplatePreview_DraftDoesNotRunPlugins(t *testing.T) {
	tc := setupPluginEnv(t, false, writeDraftPreviewPlugin, "draftplug")
	cat := &models.ResourceCategory{Name: "Draft Cat"}
	if err := tc.DB.Create(cat).Error; err != nil {
		t.Fatalf("create category: %v", err)
	}
	res := &models.Resource{Name: "draft-res", ContentType: "image/png", ResourceCategoryId: cat.ID, Location: "draft-res.png"}
	if err := tc.DB.Create(res).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}

	preview := func(draft bool) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{
			"entityId": res.ID,
			"content":  `<p>[plugin:draftplug:marker]</p>`,
			"draft":    draft,
		})
		rr := doReq(tc, http.MethodPost, "/v1/resourceCategory/previewTemplate",
			map[string]string{"Accept": "application/json", "Content-Type": "application/json"}, nil, bytes.NewReader(body))
		var out struct {
			HTML string `json:"html"`
		}
		if rr.Code != http.StatusOK || json.Unmarshal(rr.Body.Bytes(), &out) != nil {
			t.Fatalf("preview draft=%v: %d %s", draft, rr.Code, rr.Body.String())
		}
		return out.HTML
	}

	if live := preview(false); !strings.Contains(live, draftPluginOutput) {
		t.Fatalf("live preview should run the plugin, got %q", live)
	}
	draft := preview(true)
	if strings.Contains(draft, draftPluginOutput) {
		t.Errorf("draft preview ran the plugin: %q", draft)
	}
	if !strings.Contains(draft, "plugin unavailable in this context") {
		t.Errorf("draft preview should leave the unavailable comment, got %q", draft)
	}
}
