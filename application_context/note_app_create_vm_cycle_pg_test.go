//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// noteAppCycleVictimPlugin has the before_group_create hook a note app's
// creation fires while its transaction (and, on PostgreSQL, the user-management
// and group tree advisory locks) is open, and a page_top injection that, while
// holding the plugin's VM, marks that it is running (a committed tag) and then
// deletes the group named "doomed-by-b" through mah.db, which waits for the
// user-management advisory lock.
const noteAppCycleVictimPlugin = `plugin = { name = "victim", version = "1.0", description = "a hook the creation needs, and a delete that needs the creation's lock" }
function init()
    mah.on("before_group_create", function(data) return data end)
    mah.inject("page_top", function(ctx)
        mah.db.create_tag({ name = "cycle-b-ready" })
        local deleted = false
        for _, g in ipairs(mah.db.query_groups({ name = "doomed-by-b" }) or {}) do
            deleted = mah.db.delete_group(g.id) and true or false
        end
        return tostring(deleted)
    end)
end
`

// noteAppCycleGatePlugin holds the creation, inside its transaction and after
// it took the advisory locks, at before_note_create until the victim's
// injection has taken the victim's VM (its tag is committed). It runs in its
// own VM, so it does not touch the victim's.
const noteAppCycleGatePlugin = `plugin = { name = "gate", version = "1.0", description = "holds the creation until the other side is in place" }
function init()
    mah.on("before_note_create", function(data)
        for i = 1, 200000 do
            local tags = mah.db.list_tags({ name = "cycle-b-ready" }) or {}
            if #tags > 0 then return data end
        end
        return data
    end)
end
`

// R2-2: a note app's creation runs its transaction through runBoundTransaction,
// so on PostgreSQL it holds the user-management and group tree advisory locks
// before it dispatches its first before-hook. Its invocation is bound to that
// transaction but has an empty VM chain (an HTTP request's), and lockVMForHook
// used to treat it as an ordinary top-level dispatch and wait for a busy VM
// without bound. This establishes both sides of the cycle that made possible:
//
//  1. the creation (A) takes both advisory locks; the gate holds it at
//     before_note_create;
//  2. another invocation (B, a page_top render) takes the victim plugin's VM and
//     runs mah.db.delete_group, which waits for the user-management lock A holds;
//  3. A dispatches the victim's before_group_create and waits for B's VM.
//
// PostgreSQL cannot see the cycle, because A's edge is a Go mutex. With the fix
// A's wait is bounded by plugin_system's hookLockWait: the creation is refused
// with a retryable 503, rolls back (no note survives), its locks are released
// and B's delete goes through. Without it A and B wait for each other forever, which this test
// detects and breaks (by terminating A's backend) so the red run fails rather
// than hangs.
func TestNoteAppCreatePG_BeforeHookDoesNotWaitUnboundedOnAVMWhileHoldingTheLocks(t *testing.T) {
	ctx := newPostgresPluginContext(t, map[string]string{
		"victim": noteAppCycleVictimPlugin,
		"gate":   noteAppCycleGatePlugin,
	})
	require.NoError(t, ctx.db.AutoMigrate(&models.Session{}, &models.ApiToken{}))
	migrateNoteAppTables(t, ctx.db)
	owner := naGroup(t, ctx, "owner", nil)
	doomed := naGroup(t, ctx, "doomed-by-b", nil)
	watcher := ctx.readOnlyDB

	var notesBefore int64
	require.NoError(t, ctx.db.Model(&models.Note{}).Count(&notesBefore).Error)

	type outcome struct {
		res     *CreateNoteAppResult
		refusal *NoteAppOwnerError
	}
	aDone := make(chan outcome, 1)
	start := time.Now()
	go func() {
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Name: "Cycle", Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: noteAppLockTestGrants})
		aDone <- outcome{res, refusal}
	}()

	// A holds the user-management lock (it is at the gate, or on its way).
	umHolder := func() (int64, bool) {
		var pid int64
		err := watcher.Get(&pid, `SELECT pid FROM pg_locks WHERE locktype = 'advisory' AND granted
			AND ((classid::bigint << 32) | objid::bigint) = $1 LIMIT 1`, userManagementAdvisoryLockKey)
		return pid, err == nil
	}
	var aPid int64
	deadline := time.Now().Add(20 * time.Second)
	for {
		if pid, ok := umHolder(); ok {
			aPid = pid
			break
		}
		select {
		case o := <-aDone:
			t.Fatalf("the creation finished before it was seen holding the user-management lock (result %v, refusal %v)", o.res, o.refusal)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the creation never held the user-management advisory lock")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// B: holds the victim's VM and waits for that lock.
	bDone := make(chan string, 1)
	go func() { bDone <- runSlot(ctx, "page_top") }()

	// Wait for B to be seen waiting on the user-management lock, or for A.
	bWaited := false
	var got outcome
	// plugin_system's hookLockWait (5s) plus room for a slow machine.
	bound := 20 * time.Second
	timeout := time.After(bound)
wait:
	for {
		if !bWaited {
			var n int64
			if err := watcher.Get(&n, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
				AND ((classid::bigint << 32) | objid::bigint) = $1`, userManagementAdvisoryLockKey); err == nil && n > 0 {
				bWaited = true
			}
		}
		select {
		case got = <-aDone:
			break wait
		case <-timeout:
			// The cycle formed and nothing bounds it. Break it so the test can
			// fail instead of hanging: ending A's session releases its locks,
			// B's delete goes through and frees the VM, and A unwinds.
			watcher.ExecContext(context.Background(), "SELECT pg_terminate_backend($1)", aPid)
			<-aDone
			<-bDone
			t.Fatalf("the creation waited %s for a plugin VM held by an invocation waiting on the creation's own "+
				"user-management lock: a transaction-bound before-hook waited on the VM without bound (B seen waiting: %v)", bound, bWaited)
		case <-time.After(10 * time.Millisecond):
		}
	}
	elapsed := time.Since(start)

	require.True(t, bWaited, "the other invocation was never seen waiting on the user-management lock, so the cycle was not established")
	require.Nil(t, got.res, "the creation succeeded although a before-hook could not run")
	require.NotNil(t, got.refusal)
	require.Equal(t, http.StatusServiceUnavailable, got.refusal.Status, "refusal: %+v", got.refusal)
	require.Less(t, elapsed, bound)

	// The creation rolled back and released its locks, so B's delete went through.
	// Its render's output is not asserted: B waited about as long as the Lua
	// execution timeout of an injection (also 5s), which may expire as control
	// returns to Lua after the delete. The delete is a host call and commits
	// regardless, so the row is what is checked.
	select {
	case <-bDone:
	case <-time.After(20 * time.Second):
		t.Fatal("the other invocation never finished after the creation was refused")
	}
	var n int64
	require.NoError(t, ctx.db.Model(&models.Group{}).Where("id = ?", doomed.ID).Count(&n).Error)
	require.Zero(t, n, "the other invocation's group delete did not commit")

	var notesAfter int64
	require.NoError(t, ctx.db.Model(&models.Note{}).Count(&notesAfter).Error)
	require.Equal(t, notesBefore, notesAfter, "the refused creation left a note behind")
	require.NoError(t, ctx.db.Model(&models.NoteBlock{}).Count(&n).Error)
	require.Zero(t, n, "the refused creation left an app block behind")
	require.NoError(t, ctx.db.Model(&models.Group{}).Where("id NOT IN ?", []uint{owner.ID}).Count(&n).Error)
	require.Zero(t, n, "the refused creation left its dedicated group behind")
}
