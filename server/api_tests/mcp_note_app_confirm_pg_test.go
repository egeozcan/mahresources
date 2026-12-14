//go:build postgres

package api_tests

import "testing"

// The confirmation hook against Postgres: the same flows, the same bodies.

func TestMCPNoteAppConfirmPG_EnableMessageOrderAndEffect(t *testing.T) {
	onPostgres(t, TestMCPNoteAppConfirm_EnableMessageOrderAndEffect)
}
func TestMCPNoteAppConfirmPG_StaleStateFailsBeforeAnyElicitation(t *testing.T) {
	onPostgres(t, TestMCPNoteAppConfirm_StaleStateFailsBeforeAnyElicitation)
}
func TestMCPNoteAppConfirmPG_DeclineAndCancelChangeNothing(t *testing.T) {
	onPostgres(t, TestMCPNoteAppConfirm_DeclineAndCancelChangeNothing)
}
func TestMCPNoteAppConfirmPG_ResumeAndRotateAndShare(t *testing.T) {
	onPostgres(t, TestMCPNoteAppConfirm_ResumeAndRotateAndShare)
}
func TestMCPNoteAppConfirmPG_DeletingTheLastAppBlock(t *testing.T) {
	onPostgres(t, TestMCPNoteAppConfirm_DeletingTheLastAppBlockOfASharedNote)
}
