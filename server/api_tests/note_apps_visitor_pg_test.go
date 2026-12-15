//go:build postgres

package api_tests

import "testing"

// The visitor surface against Postgres, where nothing cascades, row locks are
// real and JSON columns are jsonb. The bodies are the SQLite tests': a wrapper
// points the shared context builder at a fresh Postgres database.

func onPostgresVisitor(t *testing.T, body func(*testing.T)) {
	t.Helper()
	visitorEnvSetup = pgOwnerSetup
	t.Cleanup(func() { visitorEnvSetup = nil })
	body(t)
}

func TestVisitorMatrixPG_SignInOff(t *testing.T) { onPostgresVisitor(t, TestVisitorMatrix_SignInOff) }
func TestVisitorMatrixPG_SignInOn(t *testing.T)  { onPostgresVisitor(t, TestVisitorMatrix_SignInOn) }
func TestVisitorMatrixPG_EveryBlockTypeOnEveryAppRoute(t *testing.T) {
	onPostgresVisitor(t, TestVisitorMatrix_EveryBlockTypeOnEveryAppRoute)
}

func TestVisitorAttacksPG_Read(t *testing.T)   { onPostgresVisitor(t, TestVisitorAttacks_Read) }
func TestVisitorAttacksPG_Write(t *testing.T)  { onPostgresVisitor(t, TestVisitorAttacks_Write) }
func TestVisitorAttacksPG_Replay(t *testing.T) { onPostgresVisitor(t, TestVisitorAttacks_Replay) }
func TestShareAppPG_FrameServesPublishedCodeWithTheFrameHeaders(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_FrameServesPublishedCodeWithTheFrameHeaders)
}
func TestShareAppPG_FrameServesPublishedNotDraftAndFixedPageUntilPublished(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_FrameServesPublishedNotDraftAndFixedPageUntilPublished)
}
func TestShareAppPG_DeadTokensAndWrongBlocksGet404OnEveryRoute(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_DeadTokensAndWrongBlocksGet404OnEveryRoute)
}
func TestShareAppPG_FrameLoadsAreRateLimited(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_FrameLoadsAreRateLimited)
}
func TestShareAppPG_TwoAppsWithOneTitleGetDistinctLabels(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_TwoAppsWithOneTitleGetDistinctLabels)
}
func TestShareAppPG_CallIsJSONOnlyAndCapped(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_CallIsJSONOnlyAndCapped)
}
func TestShareAppPG_CallSetsTheVisitorCookieOnTheFirstCreateAndOwnsIt(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_CallSetsTheVisitorCookieOnTheFirstCreateAndOwnsIt)
}
func TestShareAppPG_CallRefusalsAreJSONWithTheRightStatus(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_CallRefusalsAreJSONWithTheRightStatus)
}
func TestShareAppPG_HealthStoresOnlyFixedCodes(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_HealthStoresOnlyFixedCodes)
}
func TestShareAppPG_HealthRefusals(t *testing.T) { onPostgresVisitor(t, TestShareApp_HealthRefusals) }
func TestShareAppPG_AppNoteShowsOnlyItsApps(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_AppNoteShowsOnlyItsApps)
}
func TestShareAppPG_EveryLegacyTokenRoute404sForAnAppNote(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_EveryLegacyTokenRoute404sForAnAppNote)
}
func TestShareAppPG_PageMarksEqualSharedNoteExposure(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_PageMarksEqualSharedNoteExposure)
}
func TestShareAppPG_ExposureCoversTypeTemplateHeader(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_ExposureCoversTypeTemplateHeader)
}
func TestShareAppPG_EveryBlockTypeOnTheSharePageIsInTheExposure(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_EveryBlockTypeOnTheSharePageIsInTheExposure)
}
func TestShareAppPG_NoBlockTypeLeaksIntoAnAppNote(t *testing.T) {
	onPostgresVisitor(t, TestShareApp_NoBlockTypeLeaksIntoAnAppNote)
}
