package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"mahresources/models"
	"mahresources/models/block_types"
	"mahresources/models/query_models"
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

// An approval that finds the note already shared and an unshare of that note
// must serialize. Without the note row lock, the unshare commits between the
// approval's read of the share and its write of the grants, and the note ends
// unshared with an enabled grant that sharing again would bring back to life.
// The injected point holds the approval inside its transaction, after it read
// the share and before it writes the grants, while the unshare runs.
func runNoteAppOwnerApproveRacingUnshare(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "g", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	f.setState("rsvp", models.NoteAppGrantPending)
	row := f.grantRow("rsvp")
	in := ApproveNoteAppInput{BlockID: f.block.ID, ContentHash: noteAppHashOf(t, f.block.Content), Share: true,
		Grants: []NoteAppGrantRef{{ID: row.ID, Version: row.Version}}}

	var once sync.Once
	unshared := make(chan error, 1)
	noteAppTestFail = func(p string) error {
		if p == "approve:after-share" {
			once.Do(func() {
				go func() { unshared <- ctx.UnshareNote(f.note.ID) }()
				// Long enough for an unshare that is not held back to finish.
				time.Sleep(400 * time.Millisecond)
			})
		}
		return nil
	}
	t.Cleanup(func() { noteAppTestFail = nil })
	_, e := ctx.ApproveNoteApp(context.Background(), in)
	require.Nil(t, e)
	require.NoError(t, <-unshared)
	noteAppTestFail = nil

	var n models.Note
	require.NoError(t, ctx.db.First(&n, f.note.ID).Error)
	require.Nil(t, n.ShareToken, "the unshare ran after the approval")
	require.Equal(t, models.NoteAppGrantPending, f.grantRow("rsvp").State,
		"unsharing sends every grant back to pending, so none may be left enabled on an unshared note")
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

// Two saves that both read the same draft hash must not both be applied: the
// check and the write share the block lock. The first save is held between its
// check and its write until the second has had every chance to reach its own
// check; behind the lock the second cannot, so it sees the first's change.
func runNoteAppOwnerContentBaseHashIsAtomic(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "g", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	base := noteAppHashOf(t, f.block.Content)

	var arrived atomic.Int32
	noteAppTestHook = func(p string) {
		if p != "content:checked" {
			return
		}
		if arrived.Add(1) == 1 {
			deadline := time.Now().Add(500 * time.Millisecond)
			for arrived.Load() < 2 && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	t.Cleanup(func() { noteAppTestHook = nil })

	var wg sync.WaitGroup
	errs := make([]*NoteAppOwnerError, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			html := []string{"<p>first</p>", "<p>second</p>"}[i]
			_, errs[i] = ctx.UpdateNoteAppContent(UpdateNoteAppContentInput{BlockID: f.block.ID, HTML: &html, BaseHash: &base})
		}()
	}
	wg.Wait()
	noteAppTestHook = nil

	wins, stale := 0, 0
	for _, e := range errs {
		switch {
		case e == nil:
			wins++
		case e.Status == http.StatusConflict:
			stale++
		default:
			t.Fatalf("unexpected error: %v", e)
		}
	}
	require.Equal(t, 1, wins, "exactly one save is applied")
	require.Equal(t, 1, stale, "the other is refused as stale")
}

// Two creates that both see nine app blocks must not both insert. The first is
// held after its count until the second has had every chance to reach its own;
// behind the note row's lock it cannot, so exactly one insert wins.
func runNoteAppBlockCapIsAtomic(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	note, err := createTestNote(ctx, "capped")
	require.NoError(t, err)
	for i := 0; i < AppMaxBlocksPerNote-1; i++ {
		_, err := ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "app", Content: []byte(`{"title":"T","html":"<p>x</p>"}`)})
		require.NoError(t, err)
	}

	var arrived atomic.Int32
	noteAppTestHook = func(p string) {
		if p != "block:app-counted" {
			return
		}
		if arrived.Add(1) == 1 {
			deadline := time.Now().Add(500 * time.Millisecond)
			for arrived.Load() < 2 && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	t.Cleanup(func() { noteAppTestHook = nil })

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "app", Content: []byte(`{"title":"R","html":"<p>x</p>"}`)})
		}()
	}
	wg.Wait()
	noteAppTestHook = nil

	var n int64
	require.NoError(t, ctx.db.Model(&models.NoteBlock{}).Where("note_id = ? AND type = ?", note.ID, "app").Count(&n).Error)
	require.EqualValues(t, AppMaxBlocksPerNote, n, "the cap holds under concurrent creates")
}

// The sharer a rotation compares with is the one read inside its transaction.
// An approval that takes the share over changes the sharer without changing the
// token, so a sharer read before the transaction can be the previous one: the
// rotation would then treat the caller as a new sharer, ask for a person it did
// not need, and withdraw approvals that were still good.
func runNoteAppOwnerRotateReadsTheSharerInTheTransaction(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	ctx.Config.AuthEnabled = true
	group := naGroup(t, ctx, "g", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	acting := accountPrincipal(t, ctx, "rot-a", models.RoleAdmin, nil)
	other := accountPrincipal(t, ctx, "rot-b", models.RoleAdmin, nil)
	setSharer := func(id uint) {
		require.NoError(t, ctx.db.Model(&models.Note{}).Where("id = ?", f.note.ID).Update("share_created_by_user_id", id).Error)
	}
	require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Where("block_id = ?", f.block.ID).Update("approved_by_user_id", acting.UserID).Error)
	setSharer(other.UserID)

	// Between the rotation's first read and its transaction the acting account
	// takes the share over (an approval with share).
	noteAppTestFail = func(p string) error {
		if p == "rotate:before-tx" {
			setSharer(acting.UserID)
		}
		return nil
	}
	t.Cleanup(func() { noteAppTestFail = nil })

	res, e := ctx.WithPrincipal(acting).RotateNoteShare(context.Background(), f.note.ID)
	require.Nil(t, e, "the caller is already the sharer: nothing is taken over, so no person is needed")
	require.NotEmpty(t, res.ShareToken)
	require.Equal(t, models.NoteAppGrantEnabled, f.grantRow("rsvp").State, "its own approval stays")
}

func TestNoteAppOwner_RotateReadsTheSharerInTheTransaction(t *testing.T) {
	runNoteAppOwnerRotateReadsTheSharerInTheTransaction(t, newNoteAppWALContext)
}

func TestNoteAppOwner_BlockCapIsAtomic(t *testing.T) {
	runNoteAppBlockCapIsAtomic(t, newNoteAppWALContext)
}

func TestNoteAppOwner_ContentBaseHashIsAtomic(t *testing.T) {
	runNoteAppOwnerContentBaseHashIsAtomic(t, newNoteAppWALContext)
}

func TestNoteAppOwner_ApproveRacingUnshare(t *testing.T) {
	runNoteAppOwnerApproveRacingUnshare(t, newNoteAppWALImmediateContext)
}
func TestNoteAppOwner_DeletingTheLastAppUnshares(t *testing.T) {
	runNoteAppDeletingTheLastAppUnshares(t, newNoteAppWALContext)
}
func TestNoteAppOwner_DeletingTheLastAppIsOneTransaction(t *testing.T) {
	runNoteAppDeletingTheLastAppIsOneTransaction(t, newNoteAppWALContext)
}
func TestNoteAppOwner_NarrowingSaveCannotUndoADisable(t *testing.T) {
	runNoteAppNarrowingSaveCannotUndoADisable(t, newNoteAppWALImmediateContext)
}
func TestNoteAppOwner_GrantStateWriteBackIsConditionalOnItsVersion(t *testing.T) {
	runNoteAppGrantStateWriteBackIsConditionalOnItsVersion(t, newNoteAppWALContext)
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

// The panel lists what the share page leaves out while the note has an app, from
// the same function the share renderer calls, and names who approved a grant.
func runNoteAppOwnerViewExposure(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "g", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	require.NoError(t, ctx.db.Model(&models.Note{}).Where("id = ?", f.note.ID).Update("description", "About the party").Error)
	todo := models.NoteBlock{NoteID: f.note.ID, Type: "todos", Position: "z", Content: []byte(`{"text":"Buy balloons"}`)}
	require.NoError(t, ctx.db.Create(&todo).Error)
	res := models.Resource{Name: "invite.pdf"}
	require.NoError(t, ctx.db.Create(&res).Error)
	require.NoError(t, ctx.db.Model(f.note).Association("Resources").Append(&res))

	alice := models.User{Username: "alice", Role: models.RoleAdmin}
	require.NoError(t, ctx.db.Create(&alice).Error)
	require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Where("block_id = ?", f.block.ID).Update("approved_by_user_id", alice.ID).Error)

	v, e := ctx.GetNoteApp(f.block.ID, false)
	require.Nil(t, e)
	require.True(t, v.Exposure.AppOnly)
	labels := []string{}
	for _, i := range v.Exposure.NotShared {
		labels = append(labels, i.Kind+": "+i.Label)
	}
	require.Contains(t, labels, "description: description")
	require.Contains(t, labels, "block: todos: Buy balloons")
	require.Contains(t, labels, "resource: invite.pdf")
	require.Equal(t, "alice", v.Grants[0].ApprovedByName)
}

func TestNoteAppOwner_ViewExposure(t *testing.T) {
	runNoteAppOwnerViewExposure(t, newNoteAppWALContext)
}

// A driver error can carry a DSN, a table name or another caller's data, so a 500
// from an owner route says nothing of its cause.
func TestOwnerInternalHidesTheCause(t *testing.T) {
	cause := errors.New(`pq: password authentication failed for user "mahres" host=db.internal table note_app_grants`)
	e := ownerInternal(cause)
	assert.Equal(t, http.StatusInternalServerError, e.Status)
	body, _ := json.Marshal(e.Body())
	for _, leak := range []string{"pq:", "password", "mahres", "db.internal", "note_app_grants"} {
		assert.NotContains(t, string(body), leak)
		assert.NotContains(t, e.Error(), leak)
	}
	assert.Equal(t, "internal error", e.Err)
}

// A refused app content maps to a 4xx only for the failures a caller can fix.
// Anything else (a database error, an unexpected failure) is a 500 with a
// generic body: the raw text can carry SQL, paths or driver detail.
func TestAppContentErrorMapsKnownFailuresAndHidesTheRest(t *testing.T) {
	_, parseErr := block_types.ParseAppContent(json.RawMessage(`{"title":"x","html":"y","bogus":1}`))
	require.Error(t, parseErr)
	_, tooLarge := block_types.ParseAppContent(json.RawMessage(`{"title":"x","html":"` + string(make([]byte, 0)) + strings.Repeat("a", block_types.AppMaxHTMLBytes+1) + `"}`))
	require.Error(t, tooLarge)

	cases := []struct {
		name   string
		err    error
		status int
	}{
		{"content validation", parseErr, http.StatusUnprocessableEntity},
		{"too large", tooLarge, http.StatusRequestEntityTooLarge},
		{"lint", &NoteAppLintError{}, http.StatusUnprocessableEntity},
		{"out of scope", ErrBlockReferenceOutOfScope, http.StatusForbidden},
		{"block validation", fmt.Errorf("wrapped: %w", errBlockInvalid("a note can have at most 10 app blocks")), http.StatusUnprocessableEntity},
		{"missing", fmt.Errorf("note 3 not found: %w", gorm.ErrRecordNotFound), http.StatusNotFound},
		{"unknown", errors.New(`pq: relation "note_blocks" does not exist at /srv/db`), http.StatusInternalServerError},
	}
	for _, c := range cases {
		got := appContentError(c.err)
		assert.Equal(t, c.status, got.Status, c.name)
		if c.status == http.StatusInternalServerError {
			assert.NotContains(t, got.Error(), "relation", "the raw error must not reach the response")
			assert.NotContains(t, got.Error(), "/srv/db")
		}
	}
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
								return tx.deleteNoteAppBlockRows(tx.db, f.note.ID)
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

// Deleting the last app block of a shared note would leave the existing link
// serving the whole note (SharedNoteExposure falls back to the full note when
// no app block is left). The delete unshares the note in the same transaction.
func runNoteAppDeletingTheLastAppUnshares(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "g", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	second := models.NoteBlock{NoteID: f.note.ID, Type: "app", Position: "o", Content: []byte(`{"title":"Two","html":"<p>y</p>"}`)}
	require.NoError(t, ctx.db.Create(&second).Error)
	text := models.NoteBlock{NoteID: f.note.ID, Type: "text", Position: "p", Content: []byte(`{"text":"private"}`)}
	require.NoError(t, ctx.db.Create(&text).Error)

	shared := func() bool {
		var n models.Note
		require.NoError(t, ctx.db.First(&n, f.note.ID).Error)
		return n.ShareToken != nil
	}

	// Another app block remains: still shared, grants intact.
	require.NoError(t, ctx.DeleteBlock(second.ID))
	require.True(t, shared())
	require.Equal(t, models.NoteAppGrantEnabled, f.grantRow("rsvp").State)

	// A text block going does not matter either.
	require.NoError(t, ctx.DeleteBlock(text.ID))
	require.True(t, shared())

	// The last app: the delete fails closed, share fields cleared.
	require.NoError(t, ctx.DeleteBlock(f.block.ID))
	require.False(t, shared())
	var n models.Note
	require.NoError(t, ctx.db.First(&n, f.note.ID).Error)
	require.Nil(t, n.ShareCreatedAt)
	require.Nil(t, n.ShareCreatedByUserId)
}

// When the unshare fails the delete rolls back with it: the block and the
// share both stay.
func runNoteAppDeletingTheLastAppIsOneTransaction(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "g", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	noteAppResetHook = func() error { return errors.New("injected") }
	t.Cleanup(func() { noteAppResetHook = nil })
	require.Error(t, ctx.DeleteBlock(f.block.ID))
	noteAppResetHook = nil
	var n models.Note
	require.NoError(t, ctx.db.First(&n, f.note.ID).Error)
	require.NotNil(t, n.ShareToken)
	var c int64
	require.NoError(t, ctx.db.Model(&models.NoteBlock{}).Where("id = ?", f.block.ID).Count(&c).Error)
	require.Equal(t, int64(1), c)
	require.Equal(t, models.NoteAppGrantEnabled, f.grantRow("rsvp").State)
}

// A narrowing save keeps an enabled grant enabled by writing the old state back
// after the replace. On Postgres a disable that commits between the read of the
// grants and that write used to be undone by it. The save now takes the note row
// lock first, so the disable waits for it, and the write back is conditional on
// the version the save itself just wrote.
func runNoteAppNarrowingSaveCannotUndoADisable(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "g", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	narrowed := naForm(group.ID)
	narrowed.Collection.MaxEntries = 3

	var once sync.Once
	disabled := make(chan error, 1)
	noteAppTestHook = func(p string) {
		if p != "put-grants:before-write" {
			return
		}
		once.Do(func() {
			go func() {
				_, e := ctx.DisableNoteAppGrantsByName(f.block.ID, []string{"rsvp"})
				if e != nil {
					disabled <- errors.New(e.Message)
					return
				}
				disabled <- nil
			}()
			// Long enough for a disable that is not held back to finish.
			time.Sleep(400 * time.Millisecond)
		})
	}
	t.Cleanup(func() { noteAppTestHook = nil })

	res, oe := naPutGrantsFlag(t, ctx, f, false, narrowed)
	require.Nil(t, oe)
	require.Empty(t, res.TakenOffline)
	select {
	case err := <-disabled:
		require.NoError(t, err)
	case <-time.After(20 * time.Second):
		t.Fatal("the disable never ran")
	}
	require.Equal(t, models.NoteAppGrantDisabled, f.grantRow("rsvp").State, "the disable landed last and stays")
}

func runNoteAppGrantStateWriteBackIsConditionalOnItsVersion(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "g", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	row := f.grantRow("rsvp")
	require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Where("id = ?", row.ID).
		Updates(map[string]any{"state": models.NoteAppGrantPending, "version": row.Version + 1}).Error)

	// Someone changed the grant after the version this write meant to follow.
	ok, err := SetNoteAppGrantStateAtVersion(ctx.db, row.ID, row.Version, models.NoteAppGrantEnabled)
	require.NoError(t, err)
	require.False(t, ok)
	require.Equal(t, models.NoteAppGrantPending, f.grantRow("rsvp").State)

	ok, err = SetNoteAppGrantStateAtVersion(ctx.db, row.ID, row.Version+1, models.NoteAppGrantEnabled)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, models.NoteAppGrantEnabled, f.grantRow("rsvp").State)
}
