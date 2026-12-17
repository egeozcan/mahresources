//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/models"
)

func TestNoteAppCreateHooksCanMoveGroups_Postgres(t *testing.T) {
	testNoteAppCreateHooksCanMoveGroups(t, newPostgresPluginContext(t, noteAppMoverPluginSources()))
}

func TestNoteAppCreateRefusesRowsAHookRemoved_Postgres(t *testing.T) {
	testNoteAppCreateRefusesRowsAHookRemoved(t, func(t *testing.T) *MahresourcesContext {
		return newPostgresPluginContext(t, noteAppRowRemoverPluginSources())
	})
}

func TestNoteAppCreateOnANoteMovedOutOfScope_Postgres(t *testing.T) {
	runNoteAppCreateOnANoteMovedOutOfScope(t, newOwnerLockPGContext)
}

// noteAppTaggerPlugin writes a tag from each hook a note app's creation fires,
// through mah.db, so a test can watch the database at the moment each hook
// runs.
const noteAppTaggerPlugin = `plugin = { name = "tagger", version = "1.0", description = "creates a tag from each note app creation hook" }
function init()
    mah.on("before_note_create", function(data)
        mah.db.create_tag({ name = "before-note-create" })
        return data
    end)
    mah.on("before_group_create", function(data)
        mah.db.create_tag({ name = "before-group-create" })
        return data
    end)
    mah.on("after_note_create", function(data)
        mah.db.create_tag({ name = "after-note-create" })
        return data
    end)
    mah.on("after_group_create", function(data)
        mah.db.create_tag({ name = "after-group-create" })
        return data
    end)
end
`

// noteAppHookCounterPlugin counts the before- and after-hooks a note app's
// creation fires and reports them on page_top as "before/after".
const noteAppHookCounterPlugin = `plugin = { name = "hookcounter", version = "1.0", description = "counts note app creation hooks" }
local before, after = 0, 0
function init()
    mah.on("before_note_create", function(data) before = before + 1; return data end)
    mah.on("before_group_create", function(data) before = before + 1; return data end)
    mah.on("after_note_create", function(data) after = after + 1; return data end)
    mah.on("after_group_create", function(data) after = after + 1; return data end)
    mah.inject("page_top", function(ctx) return before .. "/" .. after end)
end
`

// newNoteAppLockPGContext is a PostgreSQL context with these plugins, the note
// app tables and an owner group, plus a second connection pool to the same
// database (the context's own read-only handle) for watching pg_locks and
// holding advisory locks from another session.
func newNoteAppLockPGContext(t *testing.T, sources map[string]string) (*MahresourcesContext, *models.Group, *sqlx.DB) {
	t.Helper()
	ctx := newPostgresPluginContext(t, sources)
	require.NoError(t, ctx.db.AutoMigrate(&models.Session{}, &models.ApiToken{}))
	migrateNoteAppTables(t, ctx.db)
	owner := naGroup(t, ctx, "owner", nil)
	return ctx, owner, ctx.readOnlyDB
}

var noteAppLockTestGrants = []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "]")

// withGroupTreeLockWait sets groupTreeLockWait for the test.
func withGroupTreeLockWait(t *testing.T, wait time.Duration) {
	t.Helper()
	previous := groupTreeLockWait
	groupTreeLockWait = wait
	t.Cleanup(func() { groupTreeLockWait = previous })
}

// noteAppCreateEvent is one statement a note app's creation (or one of its
// hooks) sent, in order: "tree-lock" for the shared tree lock request,
// "create:<table>" for an INSERT, "tag:<name>" for the tagger's tags. An
// INSERT also records, as another session saw it at that moment, how many
// backends held or awaited the tree lock and which other backends had a
// transaction open.
type noteAppCreateEvent struct {
	what            string
	treeLockHolders int64
	openTxs         []string
}

// recordNoteAppCreateEvents registers GORM callbacks that record those events.
// A hook's mah.db writes go through the same *gorm.DB, so they are recorded
// too.
func recordNoteAppCreateEvents(t *testing.T, db *gorm.DB, watcher *sqlx.DB) func() []noteAppCreateEvent {
	t.Helper()
	var mu sync.Mutex
	var events []noteAppCreateEvent
	classid, objid := advisoryKeyParts(groupTreeAdvisoryLockKey)
	onCreate := func(tx *gorm.DB) {
		e := noteAppCreateEvent{what: "create:" + tx.Statement.Table}
		if tx.Statement.Table == "tags" && tx.Statement.ReflectValue.Kind() == reflect.Struct {
			e.what = "tag:" + tx.Statement.ReflectValue.FieldByName("Name").String()
		}
		// The writer's own backend has a transaction open when GORM wrapped the
		// INSERT in one (or the write joined a caller's): leave it out, by pid.
		var writer int64
		if _, inTx := tx.Statement.ConnPool.(gorm.TxCommitter); inTx {
			if err := tx.Statement.ConnPool.QueryRowContext(tx.Statement.Context, "SELECT pg_backend_pid()").Scan(&writer); err != nil {
				t.Errorf("read the writer's backend pid: %v", err)
			}
		}
		if err := watcher.Get(&e.treeLockHolders, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory'
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
			AND classid::bigint = $1 AND objid::bigint = $2 AND objsubid = 1`, classid, objid); err != nil {
			t.Errorf("read pg_locks: %v", err)
		}
		if err := watcher.Select(&e.openTxs, `SELECT pid::text || ' ' || state || ': ' || query FROM pg_stat_activity
			WHERE datname = current_database() AND pid <> pg_backend_pid() AND pid <> $1 AND xact_start IS NOT NULL`, writer); err != nil {
			t.Errorf("read pg_stat_activity: %v", err)
		}
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	}
	onRaw := func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "pg_advisory_xact_lock_shared") {
			mu.Lock()
			events = append(events, noteAppCreateEvent{what: "tree-lock"})
			mu.Unlock()
		}
	}
	cb := db.Callback()
	require.NoError(t, cb.Create().Before("gorm:create").Register("test:note_app_create_events", onCreate))
	require.NoError(t, cb.Raw().Before("gorm:raw").Register("test:note_app_create_tree_lock", onRaw))
	return func() []noteAppCreateEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]noteAppCreateEvent(nil), events...)
	}
}

// No plugin hook runs while the creation's transaction is open (#226): its
// before_note_create and before_group_create run before the transaction takes
// the tree lock, which is its first statement, and after_note_create and
// after_group_create (for the grant's dedicated group) after the commit. At each
// hook's write no backend holds or awaits the tree lock and none but the writer
// itself has a transaction open, as another session sees it. The note's and the
// dedicated group's own INSERTs, inside the transaction, are the control: there
// the tree lock is held, so the same observation does see the transaction's
// lock.
//
// It runs for an unowned note, whose transaction takes no tree lock but its
// first one (writing an owned note takes it again, nested), and for an owned
// one; both grant a "new" collection, so both create a dedicated group.
//
// Moving a group from a hook (TestNoteAppCreateHooksCanMoveGroups_Postgres)
// shows the consequence, that a hook's exclusive tree lock is not blocked by
// its caller; this test shows the cause, for every hook the creation fires.
func TestNoteAppCreatePG_NoHookRunsWhileTheTransactionIsOpen(t *testing.T) {
	for _, owned := range []bool{false, true} {
		t.Run(fmt.Sprintf("owned=%v", owned), func(t *testing.T) { runNoteAppCreateNoHookInTransaction(t, owned) })
	}
}

func runNoteAppCreateNoHookInTransaction(t *testing.T, owned bool) {
	ctx, owner, watcher := newNoteAppLockPGContext(t, map[string]string{"tagger": noteAppTaggerPlugin})
	events := recordNoteAppCreateEvents(t, ctx.db, watcher)

	in := CreateNoteAppInput{Title: "Party", HTML: "<p>hi</p>", Grants: noteAppLockTestGrants}
	if owned {
		in.OwnerID = owner.ID
	}
	res, refusal := ctx.CreateNoteApp(in)
	require.Nil(t, refusal)
	require.NotNil(t, res)

	got := events()
	index := map[string]int{}
	for i, e := range got {
		if _, seen := index[e.what]; !seen {
			index[e.what] = i
		}
	}
	var order []string
	for _, e := range got {
		order = append(order, e.what)
	}
	for _, what := range []string{"tag:before-note-create", "tag:before-group-create", "tree-lock", "create:notes", "create:groups",
		"tag:after-note-create", "tag:after-group-create"} {
		require.Contains(t, index, what, "no %s event (events: %v)", what, order)
	}
	// Before the lock: only the before-hooks' tags and the log entries
	// CreateTag writes for them.
	lock := index["tree-lock"]
	for i := 0; i < lock; i++ {
		require.Contains(t, []string{"tag:before-note-create", "tag:before-group-create", "create:log_entries"}, got[i].what,
			"the transaction's tree lock was not its first statement (events: %v)", order)
	}
	require.Less(t, lock, index["tag:after-note-create"], "after_note_create ran before the transaction (events: %v)", order)
	require.Less(t, lock, index["create:groups"], "the dedicated group was inserted before the transaction's tree lock (events: %v)", order)
	require.Less(t, index["create:groups"], index["tag:after-group-create"],
		"after_group_create ran before the dedicated group's INSERT (events: %v)", order)

	for _, what := range []string{"tag:before-note-create", "tag:before-group-create", "tag:after-note-create", "tag:after-group-create"} {
		e := got[index[what]]
		require.Zero(t, e.treeLockHolders, "%s ran while a backend held or awaited the group tree lock", what)
		require.Empty(t, e.openTxs, "%s ran while another backend had a transaction open", what)
	}
	require.Positive(t, got[index["create:notes"]].treeLockHolders, "the observation did not see the transaction's tree lock at the note's INSERT")
	require.Positive(t, got[index["create:groups"]].treeLockHolders,
		"the observation did not see the transaction's tree lock at the dedicated group's INSERT")
}

// The shared tree lock is the creation transaction's first lock. With another
// session holding the tree lock exclusively past groupTreeLockWait (a group
// move, merge or delete in flight), the creation answers 503 and leaves no
// note, block, grant or dedicated group, and no after-hook fires. The
// before-hooks did run: they run before the transaction, as for any other
// create, and a refusal does not undo them. Once the lock is free the same
// creation succeeds and every after-hook fires, so the empty counts are not
// the plugin's doing.
//
// The unowned note is the case that pins the transaction's own lock: writing
// an owned note takes the tree lock again (the owner placement's), which
// would refuse it even without the first one.
func TestNoteAppCreatePG_TreeLockHeldExclusivelyRefusesWith503AndLeavesNothing(t *testing.T) {
	for _, owned := range []bool{false, true} {
		t.Run(fmt.Sprintf("owned=%v", owned), func(t *testing.T) { runNoteAppCreateTreeLockHeldExclusively(t, owned) })
	}
}

func runNoteAppCreateTreeLockHeldExclusively(t *testing.T, owned bool) {
	ctx, owner, other := newNoteAppLockPGContext(t, map[string]string{"hookcounter": noteAppHookCounterPlugin})
	withGroupTreeLockWait(t, 300*time.Millisecond)
	before := countNoteAppCreateRows(t, ctx)

	blockerConn, err := other.Connx(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { blockerConn.Close() })
	_, err = blockerConn.ExecContext(context.Background(), "SELECT pg_advisory_lock($1)", groupTreeAdvisoryLockKey)
	require.NoError(t, err)
	released := false
	release := func() {
		if !released {
			released = true
			_, err := blockerConn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", groupTreeAdvisoryLockKey)
			require.NoError(t, err)
		}
	}
	t.Cleanup(release)

	in := CreateNoteAppInput{Title: "Party", HTML: "<p>hi</p>", Grants: noteAppLockTestGrants}
	if owned {
		in.OwnerID = owner.ID
	}
	start := time.Now()
	res, refusal := ctx.CreateNoteApp(in)
	elapsed := time.Since(start)
	require.Nil(t, res)
	require.NotNil(t, refusal, "the creation succeeded while another session held the tree lock exclusively")
	require.Equal(t, http.StatusServiceUnavailable, refusal.Status, "refusal: %v", refusal)
	require.Contains(t, refusal.Err, ErrGroupTreeBusy.Error())
	require.Less(t, elapsed, 10*time.Second, "the creation's lock wait was not bounded by groupTreeLockWait")
	require.Equal(t, before, countNoteAppCreateRows(t, ctx), "a note, block, grant or dedicated group survived the 503")
	require.Equal(t, "2/0", runSlot(ctx, "page_top"), "want both before-hooks run and no after-hook fired for the refused creation")

	release()
	res, refusal = ctx.CreateNoteApp(in)
	require.Nil(t, refusal)
	require.NotNil(t, res)
	require.Equal(t, noteAppCreateCounts{notes: before.notes + 1, blocks: before.blocks + 1, grants: before.grants + 1, groups: before.groups + 1}, countNoteAppCreateRows(t, ctx))
	require.Equal(t, "4/2", runSlot(ctx, "page_top"), "want after_note_create and after_group_create fired once the creation committed")
}

// R4-1, the race: a group-limited account's creation on an existing note
// arrives while an admin's move of the note's owner group out of its subtree is
// in flight, holding the tree lock exclusively. The creation's checks before
// its transaction pass (the binding's allow-list and the tree both still have
// the group); its transaction queues on the tree lock, and once the move
// commits it re-derives the scope there, so it must refuse the note (404) and
// add no block. Without the re-derivation under the lock it judges the note by
// the binding's allow-list and commits an app on a note outside the subtree.
func TestNoteAppCreatePG_QueuedBehindAMoveOutOfScopeIsRefused(t *testing.T) {
	ctx := newOwnerLockPGContext(t)
	migrateNoteAppTables(t, ctx.db)
	f := newOwnerLockFixture(t, ctx)
	withGroupTreeLockWait(t, 30*time.Second)
	stale := requestHandle(t, ctx, f.p) // bound while A was in S

	moved := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAdmin := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAdmin)
	adminDone := make(chan error, 1)
	go func() {
		adminDone <- ctx.WithTransaction(func(txc *MahresourcesContext) error {
			if err := noteAppMoveAOut(txc, f); err != nil {
				return err
			}
			close(moved)
			select {
			case <-release:
			case <-time.After(60 * time.Second):
			}
			return nil
		})
	}()
	select {
	case <-moved:
	case err := <-adminDone:
		t.Fatalf("admin move of A: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("admin move of A never ran")
	}
	require.Positive(t, countAdvisoryLocks(t, ctx, groupTreeAdvisoryLockKey, true), "the admin's move does not hold the tree lock")

	type outcome struct {
		res     *CreateNoteAppResult
		refusal *NoteAppOwnerError
	}
	created := make(chan outcome, 1)
	go func() {
		res, refusal := stale.CreateNoteApp(CreateNoteAppInput{NoteID: f.note.ID, Title: "Party", HTML: "<p>hi</p>"})
		created <- outcome{res, refusal}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for countAdvisoryLocks(t, ctx, groupTreeAdvisoryLockKey, false) == 0 {
		select {
		case o := <-created:
			t.Fatalf("the creation did not wait for the tree lock the move holds (result %+v, refusal %v)", o.res, o.refusal)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the creation never waited for the tree lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	releaseAdmin()
	assertCompletes(t, adminDone, "admin move of A")

	select {
	case o := <-created:
		require.Nil(t, o.res, "the queued creation added an app to a note the move took out of the subtree")
		require.NotNil(t, o.refusal)
		require.Equal(t, http.StatusNotFound, o.refusal.Status, "refusal: %v", o.refusal)
	case <-time.After(20 * time.Second):
		t.Fatal("the queued creation never finished")
	}
	require.Equal(t, int64(0), noteAppBlocksOn(t, ctx, f.note.ID), "a block was added to a note outside the account's subtree")
	var a models.Group
	require.NoError(t, ctx.db.First(&a, f.a.ID).Error)
	require.NotNil(t, a.OwnerId)
	require.Equal(t, f.out.ID, *a.OwnerId, fmt.Sprintf("A was not moved to Out (owner %v)", a.OwnerId))
}

func TestNoteAppCreateRefusesACarrierChangedByAHook_Postgres(t *testing.T) {
	testNoteAppCreateRefusesACarrierChangedByAHook(t, func(t *testing.T) *MahresourcesContext {
		return newPostgresPluginContext(t, noteAppCarrierChangerPluginSources())
	})
}

// R5-1, the race: another session re-owns the existing note after the
// creation's checks and before_group_create (which prepared the dedicated group
// with the old owner) and commits before the transaction reads the note. Here
// that write is made, through a connection of its own, just before the
// transaction's first statement, its shared tree lock. The transaction must
// see the note's new owner and refuse (409) rather than create the dedicated
// group under the owner before_group_create vetted (or re-own it to the new
// one), and write no block, grant or group.
func TestNoteAppCreatePG_ACarrierReOwnedBeforeTheTransactionIsRefused(t *testing.T) {
	ctx, owner, other := newNoteAppLockPGContext(t, map[string]string{"hookcounter": noteAppHookCounterPlugin})
	elsewhere := naGroup(t, ctx, "elsewhere", nil)
	ownerID := owner.ID
	carrier := &models.Note{Name: "Carrier", OwnerId: &ownerID}
	require.NoError(t, ctx.db.Create(carrier).Error)
	before := countNoteAppCreateRows(t, ctx)

	var mu sync.Mutex
	reOwned := false
	require.NoError(t, ctx.db.Callback().Raw().Before("gorm:raw").Register("test:note_app_reown_carrier", func(tx *gorm.DB) {
		if !strings.Contains(tx.Statement.SQL.String(), "pg_advisory_xact_lock_shared") {
			return
		}
		if _, inTx := tx.Statement.ConnPool.(gorm.TxCommitter); !inTx {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if reOwned {
			return
		}
		reOwned = true
		if _, err := other.Exec("UPDATE notes SET owner_id = $1 WHERE id = $2", elsewhere.ID, carrier.ID); err != nil {
			t.Errorf("re-own the carrier from another session: %v", err)
		}
	}))

	res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{NoteID: carrier.ID, Title: "Party", HTML: "<p>hi</p>", Grants: noteAppLockTestGrants})
	mu.Lock()
	require.True(t, reOwned, "the transaction never took the tree lock, so the other session never re-owned the note")
	mu.Unlock()
	require.Nil(t, res, "the creation succeeded on a note re-owned after its dedicated group was prepared")
	require.NotNil(t, refusal)
	require.Equal(t, http.StatusConflict, refusal.Status, "refusal: %v", refusal)
	require.Equal(t, "1/0", runSlot(ctx, "page_top"), "want before_group_create run and no after-hook fired")

	var got models.Note
	require.NoError(t, ctx.db.First(&got, carrier.ID).Error)
	require.NotNil(t, got.OwnerId)
	require.Equal(t, elsewhere.ID, *got.OwnerId, "the other session's re-own did not commit")
	require.Equal(t, before, countNoteAppCreateRows(t, ctx), "a block, grant or dedicated group survived the refusal")
}

// R6-4: the creation's transaction reads the existing note FOR UPDATE and
// compares its owner and name with the ones the dedicated group was prepared
// with. That row lock is what keeps the comparison true until the commit: a
// competing owner change that arrives after the comparison must wait for the
// creation to commit, and only then apply. Without it the change could commit
// between the comparison and CreateBlock's later note lock, and the dedicated
// group would be created under an owner the note no longer has.
//
// The creation is paused right after its carrier lookup; another session's
// re-own of the note must then be seen waiting on a lock. Once the creation is
// let go it commits with the dedicated group under the owner it compared, and
// the re-own applies after it.
func TestNoteAppCreatePG_TheCarrierLockHoldsOffACompetingReOwn(t *testing.T) {
	ctx, owner, other := newNoteAppLockPGContext(t, map[string]string{"hookcounter": noteAppHookCounterPlugin})
	elsewhere := naGroup(t, ctx, "elsewhere", nil)
	ownerID := owner.ID
	carrier := &models.Note{Name: "Carrier", OwnerId: &ownerID}
	require.NoError(t, ctx.db.Create(carrier).Error)
	before := countNoteAppCreateRows(t, ctx)

	paused := make(chan struct{})
	resume := make(chan struct{})
	var resumeOnce sync.Once
	resumeCreation := func() { resumeOnce.Do(func() { close(resume) }) }
	t.Cleanup(resumeCreation)
	// The carrier lookup is the transaction's first full read of a note: its
	// scope check and CreateBlock's existence check select the id alone. It is
	// matched by that, not by its FOR UPDATE, so the test still pauses there
	// when the lock is missing.
	var fired sync.Once
	name := "test:pause-after-carrier-lookup-" + t.Name()
	require.NoError(t, ctx.db.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Error != nil || tx.Statement.Table != "notes" || len(tx.Statement.Selects) != 0 {
			return
		}
		if _, inTx := tx.Statement.ConnPool.(gorm.TxCommitter); !inTx {
			return
		}
		fired.Do(func() {
			close(paused)
			select {
			case <-resume:
			case <-time.After(60 * time.Second):
			}
		})
	}))
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove(name) })

	type outcome struct {
		res     *CreateNoteAppResult
		refusal *NoteAppOwnerError
	}
	created := make(chan outcome, 1)
	go func() {
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{NoteID: carrier.ID, Title: "Party", HTML: "<p>hi</p>", Grants: noteAppLockTestGrants})
		created <- outcome{res, refusal}
	}()
	select {
	case <-paused:
	case o := <-created:
		t.Fatalf("the creation finished without reading the carrier in its transaction (result %+v, refusal %v)", o.res, o.refusal)
	case <-time.After(30 * time.Second):
		t.Fatal("the creation never read the carrier in its transaction")
	}

	reOwnConn, err := other.Connx(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { reOwnConn.Close() })
	var reOwnPID int64
	require.NoError(t, reOwnConn.GetContext(context.Background(), &reOwnPID, "SELECT pg_backend_pid()"))
	reOwned := make(chan error, 1)
	go func() {
		_, err := reOwnConn.ExecContext(context.Background(), "UPDATE notes SET owner_id = $1 WHERE id = $2", elsewhere.ID, carrier.ID)
		reOwned <- err
	}()

	// The re-own must be waiting on a lock (the creation's row lock on the
	// carrier) while the creation is paused after its comparison.
	deadline := time.Now().Add(15 * time.Second)
	for {
		var waiting int64
		require.NoError(t, other.Get(&waiting, `SELECT count(*) FROM pg_stat_activity WHERE pid = $1 AND wait_event_type = 'Lock'`, reOwnPID))
		if waiting > 0 {
			break
		}
		select {
		case err := <-reOwned:
			resumeCreation()
			t.Fatalf("the competing re-own committed (err %v) while the creation held its carrier past the owner comparison", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the competing re-own neither committed nor waited on a lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	var blockers []int64
	require.NoError(t, other.Select(&blockers, "SELECT unnest(pg_blocking_pids($1::int))", reOwnPID))
	require.NotEmpty(t, blockers, "the re-own waits on a lock no backend holds")
	select {
	case err := <-reOwned:
		t.Fatalf("the re-own finished (err %v) before the creation was let go", err)
	default:
	}

	resumeCreation()
	var o outcome
	select {
	case o = <-created:
	case <-time.After(30 * time.Second):
		t.Fatal("the creation never finished")
	}
	require.Nil(t, o.refusal, "the creation was refused")
	require.NotNil(t, o.res)
	select {
	case err := <-reOwned:
		require.NoError(t, err, "the competing re-own")
	case <-time.After(30 * time.Second):
		t.Fatal("the competing re-own never applied after the creation committed")
	}

	require.Equal(t, noteAppCreateCounts{notes: before.notes, blocks: before.blocks + 1, grants: before.grants + 1, groups: before.groups + 1},
		countNoteAppCreateRows(t, ctx))
	stored, err := ListNoteAppGrants(ctx.db, o.res.BlockID)
	require.NoError(t, err)
	require.Len(t, stored, 1)
	require.NotNil(t, stored[0].Grant.Collection)
	var dedicated models.Group
	require.NoError(t, ctx.db.First(&dedicated, stored[0].Grant.Collection.GroupID).Error)
	require.NotNil(t, dedicated.OwnerId, "the dedicated group has no owner")
	require.Equal(t, owner.ID, *dedicated.OwnerId, "the dedicated group is not under the owner the creation compared")
	var got models.Note
	require.NoError(t, ctx.db.First(&got, carrier.ID).Error)
	require.NotNil(t, got.OwnerId)
	require.Equal(t, elsewhere.ID, *got.OwnerId, "the competing re-own did not apply after the creation")
}

// R7-4: the tree lock is the creation transaction's first lock, and the
// recorded statement order above cannot show it: a SELECT ... FOR UPDATE sent
// before the advisory lock is neither a Create nor a Raw statement, so it would
// be missing from that order. Here another session holds the tree lock
// exclusively while a creation on an existing note queues for it; the
// creation must hold no row lock while it waits, so a third session can lock
// the carrier note with FOR UPDATE NOWAIT, and the waiting backend holds no
// row-level relation lock (FOR UPDATE takes RowShareLock on its table, a write
// RowExclusiveLock). Once the tree lock is free the creation succeeds.
func TestNoteAppCreatePG_HoldsNoRowLockWhileQueuedForTheTreeLock(t *testing.T) {
	ctx, owner, other := newNoteAppLockPGContext(t, map[string]string{"hookcounter": noteAppHookCounterPlugin})
	withGroupTreeLockWait(t, 30*time.Second)
	ownerID := owner.ID
	carrier := &models.Note{Name: "Carrier", OwnerId: &ownerID}
	require.NoError(t, ctx.db.Create(carrier).Error)
	before := countNoteAppCreateRows(t, ctx)

	blockerConn, err := other.Connx(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { blockerConn.Close() })
	_, err = blockerConn.ExecContext(context.Background(), "SELECT pg_advisory_lock($1)", groupTreeAdvisoryLockKey)
	require.NoError(t, err)
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			_, err := blockerConn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", groupTreeAdvisoryLockKey)
			require.NoError(t, err)
		})
	}
	t.Cleanup(release)

	type outcome struct {
		res     *CreateNoteAppResult
		refusal *NoteAppOwnerError
	}
	created := make(chan outcome, 1)
	go func() {
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{NoteID: carrier.ID, Title: "Party", HTML: "<p>hi</p>", Grants: noteAppLockTestGrants})
		created <- outcome{res, refusal}
	}()

	// The creation's backend is the one waiting on the tree lock.
	classid, objid := advisoryKeyParts(groupTreeAdvisoryLockKey)
	var waiter int64
	deadline := time.Now().Add(15 * time.Second)
	for {
		var pids []int64
		require.NoError(t, other.Select(&pids, `SELECT pid FROM pg_locks WHERE locktype = 'advisory'
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
			AND classid::bigint = $1 AND objid::bigint = $2 AND objsubid = 1 AND NOT granted`, classid, objid))
		if len(pids) == 1 {
			waiter = pids[0]
			break
		}
		require.Empty(t, pids, "more than one backend waits on the tree lock")
		select {
		case o := <-created:
			t.Fatalf("the creation did not queue for the tree lock (result %+v, refusal %v)", o.res, o.refusal)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the creation never queued for the tree lock")
		}
		time.Sleep(10 * time.Millisecond)
	}

	var rowLocks []string
	require.NoError(t, other.Select(&rowLocks, `SELECT COALESCE(relation::regclass::text, '?') || ' ' || mode FROM pg_locks
		WHERE pid = $1 AND granted AND (locktype = 'tuple' OR (locktype = 'relation' AND mode IN ('RowShareLock', 'RowExclusiveLock')))`, waiter))
	require.Empty(t, rowLocks, "the creation holds row-level locks while it waits for the tree lock")

	probe, err := other.Beginx()
	require.NoError(t, err)
	var one int
	lockErr := probe.Get(&one, "SELECT 1 FROM notes WHERE id = $1 FOR UPDATE NOWAIT", carrier.ID)
	require.NoError(t, probe.Rollback())
	require.NoError(t, lockErr, "another session could not lock the carrier note while the creation waited for the tree lock")
	require.Equal(t, 1, one)

	select {
	case o := <-created:
		t.Fatalf("the creation finished while another session held the tree lock (result %+v, refusal %v)", o.res, o.refusal)
	default:
	}
	release()
	var o outcome
	select {
	case o = <-created:
	case <-time.After(30 * time.Second):
		t.Fatal("the creation never finished once the tree lock was free")
	}
	require.Nil(t, o.refusal, "the creation was refused")
	require.NotNil(t, o.res)
	require.Equal(t, noteAppCreateCounts{notes: before.notes, blocks: before.blocks + 1, grants: before.grants + 1, groups: before.groups + 1},
		countNoteAppCreateRows(t, ctx))
}
