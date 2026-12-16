//go:build postgres && json1 && fts5

package application_context

import "testing"

func TestMRQLRenderScopesStopAtTheScopeRoot_Postgres(t *testing.T) {
	runMRQLRenderScopesStopAtTheScopeRoot(t, newMassEditPGContext(t))
}
