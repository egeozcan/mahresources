//go:build postgres && json1 && fts5

package application_context

import (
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
