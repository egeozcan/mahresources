//go:build !fts5

package application_context

import "testing"

// checkLargeScopeFTS is a no-op without the fts5 build tag: InitFTS cannot
// create the index, so only the LIKE search covers the large subtree.
func checkLargeScopeFTS(t *testing.T, _ *MahresourcesContext, _ *MahresourcesContext, _ *largeScopeFixture) {
	t.Helper()
	t.Log("fts5 build tag absent: FTS search past the bind ceiling not checked")
}
