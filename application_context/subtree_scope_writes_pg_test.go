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
