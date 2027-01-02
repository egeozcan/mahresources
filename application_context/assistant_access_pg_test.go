//go:build postgres && json1 && fts5

package application_context

import "testing"

func TestAssistantReachHoldsWhatWasAdded_Postgres(t *testing.T) {
	runAssistantReachHoldsWhatWasAdded(t, newMassEditPGContext)
}

func TestAssistantReachStaysInsideThePersonsSubtree_Postgres(t *testing.T) {
	runAssistantReachStaysInsideThePersonsSubtree(t, newMassEditPGContext)
}

func TestAssistantReachWritesNothing_Postgres(t *testing.T) {
	runAssistantReachWritesNothing(t, newMassEditPGContext)
}

func TestAssistantAccessPreviewCounts_Postgres(t *testing.T) {
	runAssistantAccessPreviewCounts(t, newMassEditPGContext)
}
