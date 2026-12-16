//go:build postgres && json1 && fts5

package application_context

import "testing"

// postgresMaxParameters is the extended protocol's bind ceiling.
const postgresMaxParameters = 65535

func TestScopeReadsPastTheBindCeiling_Postgres(t *testing.T) {
	runScopeReadsPastTheBindCeiling(t, newMassEditPGContext(t), postgresMaxParameters+500)
}

func TestGlobalSearchTreatsGrammarAsText_Postgres(t *testing.T) {
	runGlobalSearchTreatsGrammarAsText(t, newMassEditPGContext(t))
}

func TestScopedSubqueriesStayUnderTheCeiling_Postgres(t *testing.T) {
	runScopedSubqueriesStayUnderTheCeiling(t, newMassEditPGContext(t), postgresInlineIDBudget, postgresMaxParameters)
}

func TestMassEditReplacePastTheBindCeiling_Postgres(t *testing.T) {
	runMassEditReplacePastTheBindCeiling(t, newMassEditPGContext(t), postgresMaxParameters+500)
}
