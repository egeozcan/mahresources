package application_context

import (
	"testing"

	"mahresources/auth"
	"mahresources/models"
)

// The co-occurrence statements bind the allow-list several times; a subtree
// whose set fits one use but not four must still produce the recommendation
// instead of failing at the parameter ceiling and dropping it (#112).
func TestSuggestedTagsPastTheBindCeilingForRepeatedUses(t *testing.T) {
	if testing.Short() {
		t.Skip("inserts thousands of groups")
	}
	ctx := newSuggestTestContext(t)
	root := suggestMakeGroup(t, ctx, "budget-root", nil)
	if err := ctx.db.Exec(`WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM c WHERE i < ?)
		INSERT INTO groups (name, owner_id, meta, created_at, updated_at)
		SELECT 'budget-child-' || i, ?, '{}', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP FROM c`, 9000, root.ID).Error; err != nil {
		t.Fatalf("insert children: %v", err)
	}
	var kids []models.Group
	if err := ctx.db.Where("owner_id = ?", root.ID).Order("id").Limit(2).Find(&kids).Error; err != nil || len(kids) != 2 {
		t.Fatalf("read children: %v", err)
	}
	seed := suggestMakeTag(t, ctx, "budget-seed")
	cand := suggestMakeTag(t, ctx, "budget-candidate")
	suggestMakeResource(t, ctx, "evidence", &kids[1].ID, seed, cand)
	target := suggestMakeResource(t, ctx, "target", &kids[0].ID, seed)

	scoped := ctx.WithPrincipal(&auth.Principal{Role: models.RoleUser, ScopeGroupID: &root.ID})
	got, err := scoped.GetSuggestedTags(target.ID, 8)
	if err != nil {
		t.Fatalf("GetSuggestedTags: %v", err)
	}
	for _, s := range got {
		if s.ID == cand.ID {
			return
		}
	}
	t.Fatalf("suggestions = %v, want %q from the in-scope co-occurrence", suggestNames(got), cand.Name)
}
