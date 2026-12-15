//go:build postgres

package api_tests

import (
	"testing"

	"mahresources/application_context"
)

// The owner routes against Postgres, where nothing cascades, row locks are real
// and JSON columns are jsonb. The bodies are the SQLite tests'.

func onPostgres(t *testing.T, body func(*testing.T)) {
	t.Helper()
	ownerEnvSetup = pgOwnerSetup
	t.Cleanup(func() { ownerEnvSetup = nil })
	body(t)
}

func TestNoteAppOwnerPG_CreateGetEnableFlow(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_CreateGetEnableFlow)
}
func TestNoteAppOwnerPG_PutGrants(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_PutGrantsNarrowingWideningAndVersions)
}
func TestNoteAppOwnerPG_GroupIdNew(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_GroupIdNewCreatesADedicatedGroup)
}
func TestNoteAppOwnerPG_A11y(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_A11yProblemsBlockUntilAcknowledged)
}
func TestNoteAppOwnerPG_EnableWithShare(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_EnableWithShareSharesInTheSameCall)
}
func TestNoteAppOwnerPG_DisablePauseResumeEntries(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_DisablePauseResumeAndEntries)
}
func TestNoteAppOwnerPG_RotateShare(t *testing.T) { onPostgres(t, TestNoteAppOwner_RotateShare) }
func TestNoteAppOwnerPG_UnshareResets(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_UnshareResetsEnabledGrants)
}
func TestNoteAppOwnerPG_Authz(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_EveryRouteRefusesGuestReadOnlyAndOutOfSubtree)
}
func TestNoteAppOwnerPG_HumanGate(t *testing.T) { onPostgres(t, TestNoteAppOwner_HumanGate) }
func TestNoteAppOwnerPG_Takeover(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_ApproveWithShareTakesTheShareOver)
}
func TestNoteAppOwnerPG_ProblemTexts(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_ProblemTextsForInertGrants)
}

func pgOwnerSetup(t *testing.T, mutate func(*application_context.MahresourcesConfig)) *TestContext {
	return setupPostgresTestEnvWith(t, mutate, nil)
}

func TestNoteAppEdgePG_ShareNoteKeepsTheSharer(t *testing.T) {
	onPostgres(t, TestNoteAppEdge_ShareNoteOnASharedNoteKeepsTheSharer)
}
func TestNoteAppEdgePG_RotateByAnotherAccount(t *testing.T) {
	onPostgres(t, TestNoteAppEdge_RotateByAnotherAccountNeedsANewApproval)
}
func TestNoteAppEdgePG_BlocksDoNotMove(t *testing.T) { onPostgres(t, TestNoteAppEdge_BlocksDoNotMove) }
func TestNoteAppEdgePG_ScopedSharer(t *testing.T) {
	onPostgresVisitor(t, TestNoteAppEdge_ScopedSharerCanShareAnAppNote)
}
func TestNoteAppEdgePG_QueryDrift(t *testing.T) {
	onPostgresVisitor(t, TestNoteAppEdge_QueryDriftIsUnavailableAndShownInThePanel)
}
func TestNoteAppEdgePG_OwnerEdits(t *testing.T) {
	onPostgresVisitor(t, TestNoteAppEdge_OwnerEditsAndDeletesShowInList)
}
func TestNoteAppEdgePG_ConcurrentPuts(t *testing.T) {
	onPostgres(t, TestNoteAppEdge_ConcurrentPutsWithTheSameVersionsOnlyOneWins)
}

func TestNoteAppOwnerPG_MutationRoutesRefuseNonJSON(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_MutationRoutesRefuseNonJSONContentTypes)
}
func TestNoteAppOwnerPG_RemovingAGrantWithEntriesNeedsDropEntries(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_RemovingAGrantWithEntriesNeedsDropEntries)
}
func TestNoteAppOwnerPG_RemovingAGrantWithPrivateEntries(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_RemovingAGrantWithPrivateEntriesNeedsTheFlag)
}
func TestNoteAppOwnerPG_TitleWithHiddenCharactersIsRefused(t *testing.T) {
	onPostgres(t, TestNoteAppOwner_TitleWithHiddenCharactersIsRefused)
}
