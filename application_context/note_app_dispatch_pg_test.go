//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"mahresources/models"
)

// The dispatcher bodies from note_app_dispatch_test.go against Postgres, where
// nothing cascades (the cleanup is explicit Go code), reservations race on a
// real row lock, and JSON filters use jsonb.

func newNoteAppPGContext(t *testing.T) *MahresourcesContext {
	t.Helper()
	ctx := newMassEditPGContext(t)
	require.NoError(t, ctx.db.AutoMigrate(&models.User{}, &models.Session{}, &models.ApiToken{}))
	migrateNoteAppTables(t, ctx.db)
	return ctx
}

func TestNoteAppDispatchPG_EntryLifecycle(t *testing.T) {
	runNoteAppEntryLifecycle(t, newNoteAppPGContext)
}
func TestNoteAppDispatchPG_ValidationRefusals(t *testing.T) {
	runNoteAppValidationRefusals(t, newNoteAppPGContext)
}
func TestNoteAppDispatchPG_Gates(t *testing.T) { runNoteAppGates(t, newNoteAppPGContext) }
func TestNoteAppDispatchPG_AuthPrincipal(t *testing.T) {
	runNoteAppAuthPrincipal(t, newNoteAppPGContext)
}
func TestNoteAppDispatchPG_MaxEntriesRace(t *testing.T) {
	runNoteAppMaxEntriesRace(t, newNoteAppPGContext)
}
func TestNoteAppDispatchPG_ParallelUpdates(t *testing.T) {
	runNoteAppParallelUpdates(t, newNoteAppPGContext)
}
func TestNoteAppDispatchPG_AllScope(t *testing.T) { runNoteAppAllScope(t, newNoteAppPGContext) }
func TestNoteAppDispatchPG_RevokeMidCall(t *testing.T) {
	runNoteAppPausedMidCreate(t, newNoteAppPGContext)
}
func TestNoteAppDispatchPG_DeleteCleanup(t *testing.T) {
	runNoteAppDeleteCleanup(t, newNoteAppPGContext)
}
func TestNoteAppDispatchPG_Queries(t *testing.T)      { runNoteAppQueries(t, newNoteAppPGContext) }
func TestNoteAppDispatchPG_ScopedSharer(t *testing.T) { runNoteAppScopedSharer(t, newNoteAppPGContext) }
func TestNoteAppDispatchPG_PrivateFieldAfterMove(t *testing.T) {
	runNoteAppPrivateFieldAfterMove(t, newNoteAppPGContext)
}
func TestNoteAppDispatchPG_DraftMode(t *testing.T) { runNoteAppDraftMode(t, newNoteAppPGContext) }
func TestNoteAppDispatchPG_SearchableDescription(t *testing.T) {
	runNoteAppSearchableDescription(t, newNoteAppPGContext)
}

func TestNoteAppOwnerPG_DeletingTheLastAppUnshares(t *testing.T) {
	runNoteAppDeletingTheLastAppUnshares(t, newNoteAppPGContext)
}
func TestNoteAppOwnerPG_DeletingTheLastAppIsOneTransaction(t *testing.T) {
	runNoteAppDeletingTheLastAppIsOneTransaction(t, newNoteAppPGContext)
}
func TestNoteAppOwnerPG_NarrowingSaveCannotUndoADisable(t *testing.T) {
	runNoteAppNarrowingSaveCannotUndoADisable(t, newNoteAppPGContext)
}
func TestNoteAppOwnerPG_GrantStateWriteBackIsConditionalOnItsVersion(t *testing.T) {
	runNoteAppGrantStateWriteBackIsConditionalOnItsVersion(t, newNoteAppPGContext)
}
func TestNoteAppOwnerPG_UnshareIsOneTransaction(t *testing.T) {
	runNoteAppOwnerUnshareIsOneTransaction(t, newNoteAppPGContext)
}
func TestNoteAppOwnerPG_ApproveRacingUnshare(t *testing.T) {
	runNoteAppOwnerApproveRacingUnshare(t, newNoteAppPGContext)
}
func TestNoteAppOwnerPG_RotateReadsTheSharerInTheTransaction(t *testing.T) {
	runNoteAppOwnerRotateReadsTheSharerInTheTransaction(t, newNoteAppPGContext)
}
func TestNoteAppOwnerPG_ApproveShareRollsBack(t *testing.T) {
	runNoteAppOwnerApproveShareRollsBack(t, newNoteAppPGContext)
}
func TestNoteAppOwnerPG_ConditionalApproveWrite(t *testing.T) {
	runNoteAppOwnerConditionalApproveWrite(t, newNoteAppPGContext)
}

func TestNoteAppOwnerPG_DeletesLockNoteThenBlockThenGrants(t *testing.T) {
	runNoteAppDeletesLockNoteThenBlockThenGrants(t, newNoteAppPGContext)
}

func TestNoteAppOwnerPG_BlockCapIsAtomic(t *testing.T) {
	runNoteAppBlockCapIsAtomic(t, newNoteAppPGContext)
}
func TestNoteAppOwnerPG_ContentBaseHashIsAtomic(t *testing.T) {
	runNoteAppOwnerContentBaseHashIsAtomic(t, newNoteAppPGContext)
}

func TestNoteAppPrivatePG_ProbeAndOrderAreUniformAfterAMove(t *testing.T) {
	runNoteAppPrivateKeyProbeAndOrderAreUniformAfterAMove(t, newNoteAppPGContext)
}
func TestNoteAppPrivatePG_ApproveRefusesAQueryOnAPrivateKey(t *testing.T) {
	runNoteAppApproveRefusesAQueryOnAPrivateKey(t, newNoteAppPGContext)
}

func TestNoteAppPrivatePG_RemovingACollectionGrantProtectsItsPrivateKeys(t *testing.T) {
	runNoteAppRemovingACollectionGrantProtectsItsPrivateKeys(t, newNoteAppPGContext)
}
func TestNoteAppPrivatePG_RemovingAGrantWithNothingPrivateNeedsNoFlag(t *testing.T) {
	runNoteAppRemovingAGrantWithNothingPrivateNeedsNoFlag(t, newNoteAppPGContext)
}

func TestNoteAppPrivatePG_RemovingAPrivateFieldProtectsItsEntries(t *testing.T) {
	runNoteAppRemovingAPrivateFieldProtectsItsEntries(t, newNoteAppPGContext)
}
func TestNoteAppPrivatePG_FieldChangesThatKeepTheMarkerNeedNoFlag(t *testing.T) {
	runNoteAppFieldChangesThatKeepTheMarkerNeedNoFlag(t, newNoteAppPGContext)
}

func TestNoteAppPrivatePG_DeletingTheAppStripsPrivateEntryKeys(t *testing.T) {
	runNoteAppDeletingTheAppStripsPrivateEntryKeys(t, newNoteAppPGContext)
}
func TestNoteAppPrivatePG_DeletingTheAppLeavesPlainEntriesAlone(t *testing.T) {
	runNoteAppDeletingTheAppLeavesPlainEntriesAlone(t, newNoteAppPGContext)
}

func TestNoteAppPrivatePG_FixedWhereCannotProbeAPrivateKey(t *testing.T) {
	runNoteAppFixedWhereCannotProbeAPrivateKey(t, newNoteAppPGContext)
}
func TestNoteAppPrivatePG_SaveAndApproveRefuseAFixedWhereOnAPrivateKey(t *testing.T) {
	runNoteAppSaveAndApproveRefuseAFixedWhereOnAPrivateKey(t, newNoteAppPGContext)
}
func TestNoteAppPrivatePG_QueryParamCannotProbeAPrivateKey(t *testing.T) {
	runNoteAppQueryParamCannotProbeAPrivateKey(t, newNoteAppPGContext)
}
func TestNoteAppPrivatePG_PrivateKeyFollowsTheEntry(t *testing.T) {
	runNoteAppPrivateKeyFollowsTheEntry(t, newNoteAppPGContext)
}
func TestNoteAppPrivatePG_SaveDemotesQueriesElsewhere(t *testing.T) {
	runNoteAppPrivateFieldSaveDemotesQueriesElsewhere(t, newNoteAppPGContext)
}

func TestNoteAppPrivatePG_NarrowingRegeneratesEntryDescriptions(t *testing.T) {
	runNoteAppNarrowingRegeneratesEntryDescriptions(t, newNoteAppPGContext)
}

func TestNoteAppDispatchPG_UpdateRenamesTheNote(t *testing.T) {
	runNoteAppUpdateRenamesTheNote(t, newNoteAppPGContext)
}

func TestNoteAppDispatchPG_UpdateRacingDelete(t *testing.T) {
	runNoteAppUpdateRacingDelete(t, newNoteAppPGContext)
}

func TestNoteAppPrivatePG_DemoteIsConditionalOnTheVersionItJudged(t *testing.T) {
	runNoteAppDemoteIsConditionalOnTheVersionItJudged(t, newNoteAppPGContext)
}

// Every path that writes an app's rows takes the note row first, then the block
// row, then the grant rows (approve, unshare, save grants, save content). A
// delete that took the grants first would deadlock with an approval on
// Postgres, which is the only place the order can be told apart (SQLite takes its
// writer lock at BEGIN, so the PG test file runs this). The approval is held while it holds the note and block locks; the
// delete started meanwhile must not have locked a grant yet.
func runNoteAppDeletesLockNoteThenBlockThenGrants(t *testing.T, newCtx naNewCtx) {
	for _, name := range []string{"block", "note", "import"} {
		t.Run(name, func(t *testing.T) {
			ctx := newCtx(t)
			group := naGroup(t, ctx, "g", nil)
			f := newNAFixture(t, ctx, naForm(group.ID))
			f.setState("rsvp", models.NoteAppGrantPending)
			row := f.grantRow("rsvp")
			in := ApproveNoteAppInput{BlockID: f.block.ID, ContentHash: noteAppHashOf(t, f.block.Content),
				Grants: []NoteAppGrantRef{{ID: row.ID, Version: row.Version}}}

			deleted := make(chan error, 1)
			var probeErr error
			var once sync.Once
			noteAppTestHook = func(p string) {
				if p != "approve:locked" {
					return
				}
				once.Do(func() {
					go func() {
						switch name {
						case "block":
							deleted <- ctx.DeleteBlock(f.block.ID)
						case "note":
							deleted <- ctx.DeleteNote(f.note.ID)
						default:
							deleted <- ctx.WithTransaction(func(tx *MahresourcesContext) error {
								_, err := tx.deleteNoteAppBlockRows(tx.db, f.note.ID)
								return err
							})
						}
					}()
					time.Sleep(400 * time.Millisecond)
					// The approval holds the note and block rows. The grants are free
					// unless the delete went for them before the note and block.
					probeErr = ctx.db.Transaction(func(tx *gorm.DB) error {
						var rows []models.NoteAppGrant
						return tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "NOWAIT"}).
							Where("block_id = ?", f.block.ID).Find(&rows).Error
					})
				})
			}
			t.Cleanup(func() { noteAppTestHook = nil })

			_, e := ctx.ApproveNoteApp(context.Background(), in)
			require.Nil(t, e)
			require.NoError(t, <-deleted)
			noteAppTestHook = nil
			require.NoError(t, probeErr, "the delete locked the grants before the note and block rows")

			var n int64
			require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Where("block_id = ?", f.block.ID).Count(&n).Error)
			require.Zero(t, n, "the delete ran after the approval and removed the grants")
		})
	}
}
