package api_tests

import (
	"net/http"
	"strings"
	"testing"

	"mahresources/models"
)

// The editor says what its templates render for.
func TestShortcodeLintKnowsTheEntityType(t *testing.T) {
	tc := SetupTestEnv(t)
	for entityType, issues := range map[string]int{"group": 2, "note": 2, "resource": 1, "": 0} {
		rr := tc.MakeRequest(http.MethodPost, "/v1/shortcodes/lint", map[string]any{"content": `[thumbnail][similar][gallery]`, "slot": "CustomHeader", "entityType": entityType})
		if got := strings.Count(rr.Body.String(), `"severity":"error"`); got != issues || rr.Code != http.StatusOK {
			t.Errorf("%q: %d %s", entityType, rr.Code, rr.Body.String())
		}
	}
	category := &models.Category{Name: "lint-kind"}
	mkSim(t, tc, category)
	group := &models.Group{Name: "lint-group", CategoryId: &category.ID}
	mkSim(t, tc, group)
	rr := tc.MakeRequest(http.MethodPost, "/v1/category/previewTemplate", map[string]any{"content": `[thumbnail]`, "slot": "CustomHeader", "entityId": group.ID})
	if !strings.Contains(rr.Body.String(), "[thumbnail] shows a resource") {
		t.Errorf("preview: %d %s", rr.Code, rr.Body.String())
	}
}
