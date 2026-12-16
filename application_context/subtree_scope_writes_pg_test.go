//go:build postgres && json1 && fts5

package application_context

import "testing"

// Postgres parity for subtree_scope_writes_test.go.

func newReparentScopeFixturePG(t *testing.T) *reparentScopeFixture {
	t.Helper()
	ctx, s, a, b, out, p := newReparentScopePGFixture(t)
	return &reparentScopeFixture{ctx: ctx, s: s, a: a, b: b, out: out, p: p}
}

func TestUpdateGroup_StaleScopeCategoryChangeSparesEdgeToRevokedGroup_Postgres(t *testing.T) {
	runStaleScopeCategoryChange(t, newReparentScopeFixturePG)
}

func newOwnerClearFixturePG(t *testing.T) *ownerClearFixture {
	t.Helper()
	return newOwnerClearFixture(t, newMassEditPGContext(t))
}

func TestScopedOwnerClearIsRefused_Postgres(t *testing.T) {
	runScopedOwnerClearIsRefused(t, newOwnerClearFixturePG)
}

func TestScopedDeleteAndMergeKeepContentInTheSubtree_Postgres(t *testing.T) {
	runScopedDeleteAndMergeKeepContentInTheSubtree(t, newOwnerClearFixturePG)
}
