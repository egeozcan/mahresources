package template_context_providers

import (
	"encoding/json"
	"os"
	"testing"
)

// The bulk Compare action decides in the browser whether a selection may hold
// more than two items (isComparableImage in src/components/bulkAction.js), and
// the compare page decides again here. Both read the same cases, so the button
// and the page cannot disagree about what an image is.
func TestContentCategoryForMatchesTheBulkActionCases(t *testing.T) {
	raw, err := os.ReadFile("../../../src/components/comparableImageCases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][2]any
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		contentType, want := c[0].(string), c[1].(bool)
		if got := contentCategoryFor(contentType) == "image"; got != want {
			t.Errorf("contentCategoryFor(%q) == image is %v, want %v", contentType, got, want)
		}
	}
}
