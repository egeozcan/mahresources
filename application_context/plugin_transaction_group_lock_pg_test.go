//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"mahresources/models"
	"mahresources/plugin_system"
)

// A plugin's mah.db.transaction wraps every mah.db writer in one transaction,
// so a group update inside it is a savepoint whose tree lock is requested after
// whatever rows the body already wrote. MergeGroups takes its advisory locks
// first and then needs those rows: the classic inversion, which Postgres breaks
// with 40P01 (#187). The interleave is injected, not raced: the body waits
// until pg_locks shows the merge blocked before it touches the group.
// heldAdvisoryKeys reports, for one backend pid, every advisory lock key (the
// bigint passed to pg_advisory_xact_lock, rebuilt from classid/objid) and
// whether it has been granted.
func heldAdvisoryKeys(t *testing.T, watcher *sqlx.DB, pid int64) map[int64]bool {
	t.Helper()
	var rows []struct {
		Key     int64 `db:"k"`
		Granted bool  `db:"granted"`
	}
	if err := watcher.Select(&rows, `SELECT ((classid::bigint << 32) | objid::bigint) AS k, granted
		FROM pg_locks WHERE locktype = 'advisory' AND pid = $1`, pid); err != nil {
		t.Fatalf("read pg_locks: %v", err)
	}
	out := map[int64]bool{}
	for _, r := range rows {
		out[r.Key] = r.Granted
	}
	return out
}

// Each startup lock is asserted on its own, so removing either one fails here
// even when the row-lock interleave in the test below happens not to need it.
// The body runs first, before any write, so both keys must already be held by
// the transaction's own backend.
func TestPluginTransactionPG_HoldsBothAdvisoryLocksBeforeTheBodyWrites(t *testing.T) {
	ctx, dsn := newMassEditPGContextWithDSN(t)
	if err := ctx.db.AutoMigrate(&models.User{}, &models.Session{}, &models.ApiToken{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	watcher, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatalf("open watcher: %v", err)
	}
	t.Cleanup(func() { watcher.Close() })

	adapter := &pluginDBAdapter{ctx: ctx}
	var held map[int64]bool
	if err := adapter.runInTransaction(&plugin_system.Invocation{}, func(_ *plugin_system.Invocation, tx *pluginDBAdapter) error {
		var pid int64
		if err := tx.ctx.db.Raw("SELECT pg_backend_pid()").Scan(&pid).Error; err != nil {
			return err
		}
		held = heldAdvisoryKeys(t, watcher, pid)
		return nil
	}); err != nil {
		t.Fatalf("transaction: %v", err)
	}
	for name, key := range map[string]int64{
		"user-management": userManagementAdvisoryLockKey,
		"group-tree":      groupTreeAdvisoryLockKey,
	} {
		if granted, ok := held[key]; !ok || !granted {
			t.Errorf("the %s advisory lock was not held and granted when the body began (held: %v)", name, held)
		}
	}
}

// The order, pinned: with another session holding the tree lock, the plugin
// transaction must already hold the user-management lock while it waits for
// the tree lock. If the tree lock were taken first it would wait with no
// advisory lock granted; if only one were taken the wait would not appear.
func TestPluginTransactionPG_TakesUserManagementLockBeforeTreeLock(t *testing.T) {
	ctx, dsn := newMassEditPGContextWithDSN(t)
	if err := ctx.db.AutoMigrate(&models.User{}, &models.Session{}, &models.ApiToken{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	watcher, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatalf("open watcher: %v", err)
	}
	t.Cleanup(func() { watcher.Close() })
	blocker, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatalf("open blocker: %v", err)
	}
	blockerConn, err := blocker.Connx(context.Background())
	if err != nil {
		t.Fatalf("blocker conn: %v", err)
	}
	t.Cleanup(func() { blockerConn.Close(); blocker.Close() })
	if _, err := blockerConn.ExecContext(context.Background(), "SELECT pg_advisory_lock($1)", groupTreeAdvisoryLockKey); err != nil {
		t.Fatalf("hold tree lock: %v", err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			blockerConn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", groupTreeAdvisoryLockKey)
		}
	}
	t.Cleanup(release)

	done := make(chan error, 1)
	go func() {
		adapter := &pluginDBAdapter{ctx: ctx}
		done <- adapter.runInTransaction(&plugin_system.Invocation{}, func(_ *plugin_system.Invocation, _ *pluginDBAdapter) error { return nil })
	}()

	deadline := time.Now().Add(20 * time.Second)
	for {
		var waiter int64
		err := watcher.Get(&waiter, `SELECT pid FROM pg_locks WHERE locktype = 'advisory' AND NOT granted LIMIT 1`)
		if err == nil {
			held := heldAdvisoryKeys(t, watcher, waiter)
			if granted, ok := held[userManagementAdvisoryLockKey]; !ok || !granted {
				t.Errorf("the transaction waits for an advisory lock without holding the user-management lock: %v", held)
			}
			if granted, ok := held[groupTreeAdvisoryLockKey]; !ok || granted {
				t.Errorf("the transaction should be waiting on the tree lock: %v", held)
			}
			break
		}
		if time.Now().After(deadline) {
			release()
			t.Fatal("the plugin transaction never waited on an advisory lock")
		}
		time.Sleep(20 * time.Millisecond)
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("transaction: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the plugin transaction never finished after the tree lock was released")
	}
}

func TestPluginTransactionPG_GroupUpdateAfterARowWriteDoesNotDeadlockAMerge(t *testing.T) {
	for _, owned := range []bool{false, true} {
		name := "root group"
		if owned {
			name = "owned group"
		}
		t.Run(name, func(t *testing.T) {
			ctx, dsn := newMassEditPGContextWithDSN(t)
			if err := ctx.db.AutoMigrate(&models.User{}, &models.Session{}, &models.ApiToken{}); err != nil {
				t.Fatalf("migrate: %v", err)
			}
			watcher, err := sqlx.Connect("pgx", dsn)
			if err != nil {
				t.Fatalf("open watcher: %v", err)
			}
			t.Cleanup(func() { watcher.Close() })

			mk := func(name string, owner *uint) *models.Group {
				g := &models.Group{Name: name, OwnerId: owner}
				if err := ctx.db.Create(g).Error; err != nil {
					t.Fatalf("create %s: %v", name, err)
				}
				return g
			}
			winner, loser, x := mk("W", nil), mk("L", nil), mk("X", nil)
			var rOwner *uint
			if owned {
				rOwner = &x.ID
			}
			r := mk("R", rOwner)
			note := &models.Note{Name: "N", OwnerId: &loser.ID}
			if err := ctx.db.Create(note).Error; err != nil {
				t.Fatalf("create note: %v", err)
			}

			mergeErr := make(chan error, 1)
			adapter := &pluginDBAdapter{ctx: ctx}
			txErr := adapter.runInTransaction(&plugin_system.Invocation{}, func(_ *plugin_system.Invocation, tx *pluginDBAdapter) error {
				if _, err := tx.PatchNote(note.ID, map[string]any{"name": "n2"}); err != nil {
					return err
				}
				go func() { mergeErr <- ctx.MergeGroups(winner.ID, []uint{loser.ID}) }()
				deadline := time.Now().Add(20 * time.Second)
				for {
					var waiting int64
					if err := watcher.Get(&waiting, `SELECT count(*) FROM pg_locks WHERE NOT granted`); err != nil {
						return err
					}
					if waiting > 0 {
						break
					}
					select {
					case err := <-mergeErr:
						mergeErr <- err
						return errors.New("the merge finished while the plugin transaction held its row")
					default:
					}
					if time.Now().After(deadline) {
						return errors.New("the merge never blocked")
					}
					time.Sleep(20 * time.Millisecond)
				}
				_, err := tx.PatchGroup(r.ID, map[string]any{"name": "R2"})
				return err
			})
			var merged error
			select {
			case merged = <-mergeErr:
			case <-time.After(30 * time.Second):
				t.Fatal("the merge never finished")
			}
			for who, err := range map[string]error{"plugin transaction": txErr, "merge": merged} {
				if err != nil {
					if strings.Contains(err.Error(), "40P01") || strings.Contains(err.Error(), "deadlock") {
						t.Errorf("%s deadlocked: %v", who, err)
					} else {
						t.Errorf("%s failed: %v", who, err)
					}
				}
			}
		})
	}
}

// runInTransaction is RunInTransaction with the transaction-bound adapter
// handed to the body as well, which is how a Go test reaches it without Lua.
func (a *pluginDBAdapter) runInTransaction(inv *plugin_system.Invocation, body func(*plugin_system.Invocation, *pluginDBAdapter) error) error {
	bound := a.boundContext(inv)
	if err := bound.requireWriteRole("open a plugin transaction"); err != nil {
		return err
	}
	return a.runBoundTransaction(bound, inv, body)
}
