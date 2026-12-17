//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"net/http"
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

// noteAppTaggerPlugin writes something observable from each hook a note app's
// creation fires: a tag per hook, through mah.db, so it joins the creation's
// transaction (the before-hooks) or runs after its commit (after_note_create).
// Its before_note_create tag is the creation's first write.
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
end
`

// newNoteAppLockPGContext is a PostgreSQL context with the tagger plugin, the
// note app tables and an owner group, plus a second connection pool to the same
// database (the context's own read-only handle) for watching pg_locks and
// holding advisory locks from another session.
func newNoteAppLockPGContext(t *testing.T) (*MahresourcesContext, *models.Group, *sqlx.DB) {
	t.Helper()
	ctx := newPostgresPluginContext(t, map[string]string{"tagger": noteAppTaggerPlugin})
	require.NoError(t, ctx.db.AutoMigrate(&models.Session{}, &models.ApiToken{}))
	migrateNoteAppTables(t, ctx.db)
	owner := naGroup(t, ctx, "owner", nil)
	return ctx, owner, ctx.readOnlyDB
}

var noteAppLockTestGrants = []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "]")

// recordFirstWriteLocks registers a GORM callback before every INSERT, UPDATE
// and DELETE that, for the first one only, records the advisory locks the
// writing backend holds (read from another session, as pg_locks sees them). A
// plugin hook's mah.db writes go through the same *gorm.DB, so they count.
func recordFirstWriteLocks(t *testing.T, db *gorm.DB, watcher *sqlx.DB) func() (map[int64]bool, string, bool) {
	t.Helper()
	var mu sync.Mutex
	var held map[int64]bool
	var table string
	seen := false
	observe := func(tx *gorm.DB) {
		mu.Lock()
		defer mu.Unlock()
		if seen {
			return
		}
		seen = true
		table = tx.Statement.Table
		var pid int64
		if err := tx.Statement.ConnPool.QueryRowContext(tx.Statement.Context, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
			t.Errorf("read the writer's backend pid: %v", err)
			return
		}
		held = heldAdvisoryKeys(t, watcher, pid)
	}
	cb := db.Callback()
	require.NoError(t, cb.Create().Before("gorm:create").Register("test:first_write_locks_create", observe))
	require.NoError(t, cb.Update().Before("gorm:update").Register("test:first_write_locks_update", observe))
	require.NoError(t, cb.Delete().Before("gorm:delete").Register("test:first_write_locks_delete", observe))
	return func() (map[int64]bool, string, bool) {
		mu.Lock()
		defer mu.Unlock()
		return held, table, seen
	}
}

// R2-5 (a), patterned on TestPluginTransactionPG_HoldsBothAdvisoryLocksBeforeTheBodyWrites:
// a note app's creation takes the user-management and group tree advisory
// locks before its first write, which is the before_note_create hook's tag. A
// nested group move, merge or delete inside the creation would otherwise ask
// for them after rows were written; with no competing transaction that
// succeeds, which is why the hook test alone does not establish the guarantee.
func TestNoteAppCreatePG_HoldsBothAdvisoryLocksBeforeTheFirstWrite(t *testing.T) {
	ctx, owner, watcher := newNoteAppLockPGContext(t)
	firstWrite := recordFirstWriteLocks(t, ctx.db, watcher)

	res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: noteAppLockTestGrants})
	require.Nil(t, refusal)
	require.NotNil(t, res)

	held, table, seen := firstWrite()
	require.True(t, seen, "the creation wrote nothing")
	require.Equal(t, "tags", table, "the first write was not the before_note_create hook's tag")
	for name, key := range map[string]int64{
		"user-management": userManagementAdvisoryLockKey,
		"group-tree":      groupTreeAdvisoryLockKey,
	} {
		if granted, ok := held[key]; !ok || !granted {
			t.Errorf("the %s advisory lock was not held and granted at the creation's first write (held: %v)", name, held)
		}
	}
}

// R2-5 (a), the order, patterned on TestPluginTransactionPG_TakesUserManagementLockBeforeTreeLock:
// with another session holding the tree lock, the creation must already hold
// the user-management lock while it waits for the tree lock, and must not have
// written anything yet.
func TestNoteAppCreatePG_TakesUserManagementLockBeforeTreeLock(t *testing.T) {
	ctx, owner, watcher := newNoteAppLockPGContext(t)
	withPluginTransactionLockWait(t, 30*time.Second)
	firstWrite := recordFirstWriteLocks(t, ctx.db, watcher)

	blockerConn, err := watcher.Connx(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { blockerConn.Close() })
	_, err = blockerConn.ExecContext(context.Background(), "SELECT pg_advisory_lock($1)", groupTreeAdvisoryLockKey)
	require.NoError(t, err)
	released := false
	release := func() {
		if !released {
			released = true
			blockerConn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", groupTreeAdvisoryLockKey)
		}
	}
	t.Cleanup(release)

	type outcome struct {
		res     *CreateNoteAppResult
		refusal *NoteAppOwnerError
	}
	done := make(chan outcome, 1)
	go func() {
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: noteAppLockTestGrants})
		done <- outcome{res, refusal}
	}()

	deadline := time.Now().Add(20 * time.Second)
	for {
		var waiter int64
		err := watcher.Get(&waiter, `SELECT pid FROM pg_locks WHERE locktype = 'advisory' AND NOT granted LIMIT 1`)
		if err == nil {
			held := heldAdvisoryKeys(t, watcher, waiter)
			if granted, ok := held[userManagementAdvisoryLockKey]; !ok || !granted {
				t.Errorf("the creation waits for an advisory lock without holding the user-management lock: %v", held)
			}
			if granted, ok := held[groupTreeAdvisoryLockKey]; !ok || granted {
				t.Errorf("the creation should be waiting on the tree lock: %v", held)
			}
			if _, _, wrote := firstWrite(); wrote {
				t.Errorf("the creation wrote before it held the tree lock")
			}
			break
		}
		select {
		case o := <-done:
			release()
			t.Fatalf("the creation finished without waiting on the tree lock (result %v, refusal %v)", o.res, o.refusal)
		default:
		}
		if time.Now().After(deadline) {
			release()
			t.Fatal("the creation never waited on an advisory lock")
		}
		time.Sleep(20 * time.Millisecond)
	}
	release()
	select {
	case o := <-done:
		require.Nil(t, o.refusal)
		require.NotNil(t, o.res)
	case <-time.After(20 * time.Second):
		t.Fatal("the creation never finished after the tree lock was released")
	}
}

// R2-5 (b): when another session holds either advisory lock past
// pluginTransactionLockWait, the creation answers 503 and leaves nothing
// behind: no note, no block, no grant, no dedicated group, and no hook effect
// (the tagger's tags). Once the lock is free the same creation succeeds and
// every hook's tag appears, so the empty counts are not the plugin's doing.
func TestNoteAppCreatePG_LockContentionRefusesWith503AndLeavesNothing(t *testing.T) {
	for name, key := range map[string]int64{
		"user-management lock": userManagementAdvisoryLockKey,
		"group-tree lock":      groupTreeAdvisoryLockKey,
	} {
		t.Run(name, func(t *testing.T) {
			ctx, owner, other := newNoteAppLockPGContext(t)
			withPluginTransactionLockWait(t, 300*time.Millisecond)
			type counts struct{ notes, blocks, grants, groups, tags int64 }
			count := func() counts {
				var c counts
				require.NoError(t, ctx.db.Model(&models.Note{}).Count(&c.notes).Error)
				require.NoError(t, ctx.db.Model(&models.NoteBlock{}).Count(&c.blocks).Error)
				require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Count(&c.grants).Error)
				require.NoError(t, ctx.db.Model(&models.Group{}).Count(&c.groups).Error)
				require.NoError(t, ctx.db.Model(&models.Tag{}).Count(&c.tags).Error)
				return c
			}
			before := count()

			blockerConn, err := other.Connx(context.Background())
			require.NoError(t, err)
			t.Cleanup(func() { blockerConn.Close() })
			_, err = blockerConn.ExecContext(context.Background(), "SELECT pg_advisory_lock($1)", key)
			require.NoError(t, err)
			released := false
			release := func() {
				if !released {
					released = true
					blockerConn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", key)
				}
			}
			t.Cleanup(release)

			in := CreateNoteAppInput{Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: noteAppLockTestGrants}
			start := time.Now()
			res, refusal := ctx.CreateNoteApp(in)
			elapsed := time.Since(start)
			require.Nil(t, res)
			require.NotNil(t, refusal, "the creation succeeded while another session held the %s", name)
			require.Equal(t, http.StatusServiceUnavailable, refusal.Status, "refusal: %v", refusal)
			require.Less(t, elapsed, 10*time.Second, "the creation's lock wait was not bounded by pluginTransactionLockWait")
			require.Equal(t, before, count(), "a note, block, grant, group or hook effect survived the 503")

			release()
			res, refusal = ctx.CreateNoteApp(in)
			require.Nil(t, refusal)
			require.NotNil(t, res)
			after := count()
			require.Equal(t, before.tags+3, after.tags, "each hook's tag appears once the creation can run")
			require.Equal(t, before.notes+1, after.notes)
			require.Equal(t, before.groups+1, after.groups)
		})
	}
}
