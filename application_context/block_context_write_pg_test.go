//go:build postgres && json1 && fts5

package application_context

import "testing"

func TestUpdateBlockContent_KeepsConcurrentStatePG(t *testing.T) {
	testBlockContentSaveKeepsConcurrentState(t, newReductionPGContext(t))
}

func TestUpdateBlockState_KeepsConcurrentContentPG(t *testing.T) {
	testBlockStateSaveKeepsConcurrentContent(t, newReductionPGContext(t))
}
