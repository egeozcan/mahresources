//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"mahresources/models"
	"mahresources/plugin_system"
)

// A plugin transaction's up-front advisory locks (#187) must not wait forever.
// A merge or bulk delete holds them for its whole, possibly minutes-long,
// transaction; an unbounded wait parks each plugin transaction on a pooled
// connection until the pool runs dry. The wait is bounded, the plugin gets a
// retryable error, and the bound does not carry over into the body, whose own
// row-lock waits keep the session's setting.

func newLockWaitPGContext(t *testing.T) (*MahresourcesContext, *sqlx.Conn) {
	t.Helper()
	ctx, dsn := newMassEditPGContextWithDSN(t)
	if err := ctx.db.AutoMigrate(&models.User{}, &models.Session{}, &models.ApiToken{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	blocker, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatalf("open blocker: %v", err)
	}
	conn, err := blocker.Connx(context.Background())
	if err != nil {
		t.Fatalf("blocker conn: %v", err)
	}
	t.Cleanup(func() { conn.Close(); blocker.Close() })
	return ctx, conn
}

func withPluginTransactionLockWait(t *testing.T, wait time.Duration) {
	t.Helper()
	previous := pluginTransactionLockWait
	pluginTransactionLockWait = wait
	t.Cleanup(func() { pluginTransactionLockWait = previous })
}

func runPluginTransactionWithin(t *testing.T, ctx *MahresourcesContext, limit time.Duration, body func(*pluginDBAdapter) error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		adapter := &pluginDBAdapter{ctx: ctx}
		done <- adapter.runInTransaction(&plugin_system.Invocation{}, func(_ *plugin_system.Invocation, tx *pluginDBAdapter) error {
			return body(tx)
		})
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("the plugin transaction did not return within %v", limit)
		return nil
	}
}

func TestPluginTransactionPG_AdvisoryLockWaitIsBounded(t *testing.T) {
	for name, key := range map[string]int64{
		"user-management lock": userManagementAdvisoryLockKey,
		"group-tree lock":      groupTreeAdvisoryLockKey,
	} {
		t.Run(name, func(t *testing.T) {
			ctx, blocker := newLockWaitPGContext(t)
			withPluginTransactionLockWait(t, 300*time.Millisecond)
			if _, err := blocker.ExecContext(context.Background(), "SELECT pg_advisory_lock($1)", key); err != nil {
				t.Fatalf("hold lock: %v", err)
			}
			t.Cleanup(func() { blocker.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", key) })

			ran := false
			err := runPluginTransactionWithin(t, ctx, 15*time.Second, func(*pluginDBAdapter) error {
				ran = true
				return nil
			})
			if !errors.Is(err, ErrPluginTransactionBusy) {
				t.Fatalf("expected ErrPluginTransactionBusy, got %v", err)
			}
			if ran {
				t.Error("the body ran although the locks were never taken")
			}
		})
	}
}

func TestPluginTransactionPG_LockWaitBoundDoesNotReachTheBody(t *testing.T) {
	ctx, blocker := newLockWaitPGContext(t)
	withPluginTransactionLockWait(t, 200*time.Millisecond)
	note := &models.Note{Name: "row-locked"}
	if err := ctx.db.Create(note).Error; err != nil {
		t.Fatalf("create note: %v", err)
	}
	bg := context.Background()
	if _, err := blocker.ExecContext(bg, "BEGIN"); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := blocker.ExecContext(bg, "SELECT id FROM notes WHERE id = $1 FOR UPDATE", note.ID); err != nil {
		t.Fatalf("lock row: %v", err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			blocker.ExecContext(bg, "ROLLBACK")
		}
	}
	t.Cleanup(release)
	// Released well after the bound: a body still under lock_timeout fails.
	go func() {
		time.Sleep(1500 * time.Millisecond)
		release()
	}()

	err := runPluginTransactionWithin(t, ctx, 20*time.Second, func(tx *pluginDBAdapter) error {
		return tx.ctx.db.Exec("UPDATE notes SET name = ? WHERE id = ?", "updated", note.ID).Error
	})
	if err != nil {
		t.Fatalf("a row-lock wait inside the body should not be cut short: %v", err)
	}
}
