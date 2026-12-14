//go:build postgres

package api_tests

import "testing"

// The note app tools against Postgres: the same sessions, the same answers.

func TestMCPNoteAppsPG_ElicitingClientBuildsBothApps(t *testing.T) {
	onPostgres(t, TestMCPNoteApps_ElicitingClientBuildsBothApps)
}
func TestMCPNoteAppsPG_ValidationErrorsRecover(t *testing.T) {
	onPostgres(t, TestMCPNoteApps_ValidationErrorsNameThePathAndRecover)
}
func TestMCPNoteAppsPG_NonElicitingClient(t *testing.T) {
	onPostgres(t, TestMCPNoteApps_NonElicitingClientIsPointedAtTheUI)
}
func TestMCPNoteAppsPG_StaleApprovalRecovers(t *testing.T) {
	onPostgres(t, TestMCPNoteApps_StaleApprovalRecoversAndEditsKeepVisitorsOnOldCode)
}
