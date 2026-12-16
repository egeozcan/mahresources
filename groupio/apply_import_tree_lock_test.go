package groupio

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"github.com/spf13/afero"
	"gorm.io/gorm"

	"mahresources/archive"
)

// #113: a GUID merge or replace of an existing group that carries an owner
// re-parents it, so it must take Deps.LockGroupTree inside the transaction that
// writes the row. The lock is a no-op on SQLite, so this checks the call and
// that it ran on a transaction handle, which is what makes it span the write.
func TestApplyImport_ExistingGroupReparentTakesTheTreeLockInATransaction(t *testing.T) {
	for _, policy := range []string{"merge", "replace"} {
		t.Run(policy, func(t *testing.T) {
			src := createTestContext(t)
			root := mustCreateGroup(t, src, "LockRoot-"+policy, nil)
			mustCreateGroup(t, src, "LockChild-"+policy, &root.ID)

			var tarBuf bytes.Buffer
			if err := src.StreamExport(context.Background(), &ExportRequest{
				RootGroupIDs: []uint{root.ID},
				Scope:        archive.ExportScope{Subtree: true},
			}, &tarBuf, func(ProgressEvent) {}); err != nil {
				t.Fatalf("export: %v", err)
			}

			dst := createTestContext(t)
			var calls, inTx int
			dst.lockGroupTree = func(tx *gorm.DB) error {
				calls++
				if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); ok {
					inTx++
				}
				return nil
			}
			jobID := "tree-lock-" + policy
			dst.fs.MkdirAll("_imports", 0755)
			afero.WriteFile(dst.fs, filepath.Join("_imports", jobID+".tar"), tarBuf.Bytes(), 0644)
			plan, err := dst.ParseImport(context.Background(), jobID, filepath.Join("_imports", jobID+".tar"))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			decisions := buildDefaultDecisions(plan)
			decisions.GUIDCollisionPolicy = policy
			if _, err := dst.ApplyImport(context.Background(), jobID, importPlanPath(jobID), decisions, noopSink{}); err != nil {
				t.Fatalf("apply: %v", err)
			}
			if calls == 0 {
				t.Fatal("the import re-parented an existing group without taking the tree lock")
			}
			if inTx != calls {
				t.Fatalf("the tree lock ran outside a transaction %d of %d times", calls-inTx, calls)
			}
		})
	}
}
