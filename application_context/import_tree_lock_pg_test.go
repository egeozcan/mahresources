//go:build postgres && json1 && fts5

package application_context

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/afero"

	"mahresources/archive"
	"mahresources/models"
)

// #113: group import's GUID merge and replace of an existing group re-parents
// it, so the import's owner write must wait on the group tree lock. While a
// scoped re-parent (or any other tree writer) holds it uncommitted, the import
// must not move the group; it proceeds once the lock is released. The holder
// takes the tree key alone and the test waits on that key in pg_locks, so an
// importer that took only the user-management lock cannot pass.
func TestImportReparentOfExistingGroupWaitsOnTheTreeLock_Postgres(t *testing.T) {
	for _, policy := range []string{"merge", "replace"} {
		t.Run(policy, func(t *testing.T) {
			ctx := newMassEditPGContext(t)
			root := &models.Group{Name: "import-lock-root"}
			if err := ctx.db.Create(root).Error; err != nil {
				t.Fatalf("create root: %v", err)
			}
			child := &models.Group{Name: "import-lock-child", OwnerId: &root.ID}
			if err := ctx.db.Create(child).Error; err != nil {
				t.Fatalf("create child: %v", err)
			}

			var tarBuf bytes.Buffer
			if err := ctx.StreamExport(context.Background(), &ExportRequest{
				RootGroupIDs: []uint{root.ID},
				Scope:        archive.ExportScope{Subtree: true},
			}, &tarBuf, func(ProgressEvent) {}); err != nil {
				t.Fatalf("export: %v", err)
			}
			jobID := "import-lock-" + policy
			tarPath := filepath.Join("_imports", jobID+".tar")
			if err := ctx.fs.MkdirAll("_imports", 0755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := afero.WriteFile(ctx.fs, tarPath, tarBuf.Bytes(), 0644); err != nil {
				t.Fatalf("stage tar: %v", err)
			}
			plan, err := ctx.ParseImport(context.Background(), jobID, tarPath)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			decisions := facadeDecisions(plan)
			decisions.GUIDCollisionPolicy = policy

			holder := ctx.db.Begin()
			if holder.Error != nil {
				t.Fatalf("begin: %v", holder.Error)
			}
			released := false
			release := func() {
				if !released {
					released = true
					holder.Rollback()
				}
			}
			t.Cleanup(release)
			// Only the tree key is held (not the user-management key lockGroupTreeMutation
			// also takes), so a wait below can only be a wait on the tree key.
			if err := holder.Exec("SELECT pg_advisory_xact_lock(?)", groupTreeAdvisoryLockKey).Error; err != nil {
				t.Fatalf("hold the tree lock: %v", err)
			}

			done := make(chan error, 1)
			go func() {
				_, err := ctx.ApplyImport(context.Background(), jobID, importPlanPathFor(jobID), decisions, facadeSink{})
				done <- err
			}()
			waitForAdvisoryKeyWaiter(t, ctx, groupTreeAdvisoryLockKey)
			select {
			case err := <-done:
				t.Fatalf("the import re-parented an existing group while the tree lock was held (err=%v)", err)
			case <-time.After(200 * time.Millisecond):
			}

			release()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("apply after the lock was released: %v", err)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("the import never finished after the tree lock was released")
			}
		})
	}
}
