package application_context

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"mahresources/models"
	"mahresources/models/block_types"
)

// Owner operations whose atomicity needs an injected failure or interleave, so
// they are tested below the HTTP layer. Each body runs on SQLite and Postgres.

func runNoteAppOwnerUnshareIsOneTransaction(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "g", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))

	noteAppResetHook = func() error { return errors.New("injected") }
	t.Cleanup(func() { noteAppResetHook = nil })
	require.Error(t, ctx.UnshareNote(f.note.ID))
	noteAppResetHook = nil

	var n models.Note
	require.NoError(t, ctx.db.First(&n, f.note.ID).Error)
	require.NotNil(t, n.ShareToken, "the failed reset rolled the unshare back")
	require.Equal(t, models.NoteAppGrantEnabled, f.grantRow("rsvp").State)

	// Bulk revoke isolates a failure to its note: here none fail.
	revoked, err := ctx.BulkUnshareNotes([]uint{f.note.ID})
	require.NoError(t, err)
	require.Equal(t, 1, revoked)
	require.Equal(t, models.NoteAppGrantPending, f.grantRow("rsvp").State)
	require.NoError(t, ctx.db.First(&n, f.note.ID).Error)
	require.Nil(t, n.ShareToken)
}

func runNoteAppOwnerApproveShareRollsBack(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "g", nil)
	note, err := createTestNote(ctx, "app")
	require.NoError(t, err)
	content := []byte(`{"title":"T","html":"<p>x</p>"}`)
	block := models.NoteBlock{NoteID: note.ID, Type: "app", Position: "a", Content: content}
	require.NoError(t, ctx.db.Create(&block).Error)
	require.NoError(t, ReplaceNoteAppGrants(ctx.db, block.ID, []AppGrant{naForm(group.ID)}))
	rows, err := ListNoteAppGrants(ctx.db, block.ID)
	require.NoError(t, err)
	hash := noteAppHashOf(t, content)
	in := ApproveNoteAppInput{BlockID: block.ID, ContentHash: hash, Share: true,
		Grants: []NoteAppGrantRef{{ID: rows[0].Row.ID, Version: rows[0].Row.Version}}}

	noteAppTestFail = func(p string) error {
		if p == "approve:after-share" {
			return errors.New("injected")
		}
		return nil
	}
	t.Cleanup(func() { noteAppTestFail = nil })
	_, e := ctx.ApproveNoteApp(context.Background(), in)
	require.NotNil(t, e)
	noteAppTestFail = nil

	var n models.Note
	require.NoError(t, ctx.db.First(&n, note.ID).Error)
	require.Nil(t, n.ShareToken, "the share rolled back with the approval")
	var pub int64
	ctx.db.Model(&models.NoteAppPublished{}).Where("block_id = ?", block.ID).Count(&pub)
	require.Zero(t, pub)
	after, err := ListNoteAppGrants(ctx.db, block.ID)
	require.NoError(t, err)
	require.Equal(t, models.NoteAppGrantPending, after[0].Row.State)

	res, e := ctx.ApproveNoteApp(context.Background(), in)
	require.Nil(t, e)
	require.True(t, res.Shared)
}

// The conditional write is what keeps a concurrent widening save from slipping
// between the check and the write: a grant whose version moved is refused and
// nothing is written, with no matter how the interleave came about.
func runNoteAppOwnerConditionalApproveWrite(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "g", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	row := f.grantRow("rsvp")
	f.setState("rsvp", models.NoteAppGrantPending)
	// A widening save lands after the approval read the grant.
	require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Where("id = ?", row.ID).Update("version", row.Version+1).Error)
	err := ApproveNoteAppGrantRows(ctx.db, f.block.ID, "h1", nil, []NoteAppGrantRef{{ID: row.ID, Version: row.Version}})
	require.ErrorIs(t, err, ErrNoteAppGrantStale)
	require.Equal(t, models.NoteAppGrantPending, f.grantRow("rsvp").State)
}

func TestNoteAppOwner_UnshareIsOneTransaction(t *testing.T) {
	runNoteAppOwnerUnshareIsOneTransaction(t, newNoteAppWALContext)
}
func TestNoteAppOwner_ApproveShareRollsBack(t *testing.T) {
	runNoteAppOwnerApproveShareRollsBack(t, newNoteAppWALContext)
}
func TestNoteAppOwner_ConditionalApproveWrite(t *testing.T) {
	runNoteAppOwnerConditionalApproveWrite(t, newNoteAppWALContext)
}

func noteAppHashOf(t *testing.T, content []byte) string {
	t.Helper()
	h, err := block_types.AppContentHashFromJSON(content)
	require.NoError(t, err)
	return h
}
