package application_context

import (
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// A pasted block of text is searched, not refused: SQLite refuses a LIKE
// pattern over 50,000 bytes, and the LIKE-only types (saved queries) failed
// the whole global search with it once per-type errors propagated.
func TestGlobalSearchTakesAPastedBlockOfText(t *testing.T) {
	ctx := createTestContextWithPlugins(t, "")
	// SQLite checks the pattern's length only when it compares a row.
	for _, v := range []any{&models.Group{Name: "lorem group"}, &models.Note{Name: "lorem note"}, &models.Tag{Name: "lorem tag"}, &models.Resource{Name: "lorem resource", Hash: "lorem", Location: "lorem"}} {
		if err := ctx.db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	term := strings.Repeat("lorem ipsum dolor ", 4000) // 72,000 bytes
	for _, mode := range []string{"", "~"} {           // plain, and the fuzzy LIKE fallback
		q := &query_models.GlobalSearchQuery{Query: mode + term, Limit: 10, Types: []string{"resource", "note", "group", "tag"}}
		if _, err := ctx.GlobalSearch(q); err != nil {
			t.Fatalf("global search over a %d-byte term (mode %q): %v", len(term), mode, err)
		}
	}
}
