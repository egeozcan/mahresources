//go:build postgres && json1 && fts5

package application_context

import (
	"errors"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

// Postgres parity for subtree_scope_writes_test.go.

func newReparentScopeFixturePG(t *testing.T) *reparentScopeFixture {
	t.Helper()
	ctx, s, a, b, out, p := newReparentScopePGFixture(t)
	return &reparentScopeFixture{ctx: ctx, s: s, a: a, b: b, out: out, p: p}
}

func TestUpdateGroup_StaleScopeCategoryChangeSparesEdgeToRevokedGroup_Postgres(t *testing.T) {
	runStaleScopeCategoryChange(t, newReparentScopeFixturePG)
}

func newOwnerClearFixturePG(t *testing.T) *ownerClearFixture {
	t.Helper()
	return newOwnerClearFixture(t, newMassEditPGContext(t))
}

func TestScopedOwnerClearIsRefused_Postgres(t *testing.T) {
	runScopedOwnerClearIsRefused(t, newOwnerClearFixturePG)
}

func TestScopedDeleteAndMergeKeepContentInTheSubtree_Postgres(t *testing.T) {
	runScopedDeleteAndMergeKeepContentInTheSubtree(t, newOwnerClearFixturePG)
}

// #113, remaining problem 2: every admin write that changes groups.owner_id
// takes the tree lock, so a stale scoped re-parent of B queued behind it judges
// B by the tree the admin leaves behind. Without the lock the scoped write
// passes its recheck while the admin's change is uncommitted, queues on B's row
// lock, and once the admin commits overwrites the admin's change with B -> A.
func runAdminOwnerWriteBlocksStaleReparent_Postgres(t *testing.T, adminWrite func(t *testing.T, txc *MahresourcesContext, s, b *models.Group) error) {
	t.Helper()
	ctx, s, a, b, _, p := newReparentScopePGFixture(t)
	stale := ctx.WithPrincipal(p)

	written := make(chan struct{})
	release := make(chan struct{})
	// Registered before the goroutine starts: a t.Fatal below must not leave
	// the admin transaction parked on <-release.
	var releaseOnce sync.Once
	releaseAdmin := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAdmin)
	adminDone := make(chan error, 1)
	go func() {
		adminDone <- ctx.WithTransaction(func(txc *MahresourcesContext) error {
			if err := adminWrite(t, txc, s, b); err != nil {
				return err
			}
			close(written)
			select {
			case <-release:
			case <-time.After(60 * time.Second):
			}
			return nil
		})
	}()
	select {
	case <-written:
	case err := <-adminDone:
		t.Fatalf("admin write: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("admin write never ran")
	}

	scopedDone := make(chan error, 1)
	go func() {
		back := query_models.GroupEditor{}
		back.ID, back.Name, back.OwnerId = b.ID, "B", a.ID
		_, err := stale.UpdateGroup(&back)
		scopedDone <- err
	}()
	// The admin write must hold the tree key itself: the user-management lock it
	// also holds would serialize the competing update on its own and mask a
	// writer that forgot the tree lock.
	assertAdvisoryKeyHeld(t, ctx, groupTreeAdvisoryLockKey)
	// Wait until the scoped write is blocked on a lock before the admin
	// commits: the tree lock with the fix, B's row lock without it.
	waitForLockWaiter(t, ctx)
	releaseAdmin()
	if err := <-adminDone; err != nil {
		t.Fatalf("admin write: %v", err)
	}

	select {
	case err := <-scopedDone:
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("queued scoped re-parent: err=%v, want ErrRecordNotFound", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("queued scoped re-parent never finished")
	}
	if got := pgGroupOwner(t, ctx, b.ID); got != nil {
		t.Fatalf("admin write undone: B's owner = %d, want none", *got)
	}
}

func TestMassEditOwnerClearBlocksStaleReparent_Postgres(t *testing.T) {
	runAdminOwnerWriteBlocksStaleReparent_Postgres(t, func(t *testing.T, txc *MahresourcesContext, _, b *models.Group) error {
		_, err := txc.MassEditGroups(&query_models.MassEditQuery{ID: []uint{b.ID}, OwnerOp: "clear"})
		return err
	})
}

func TestGroupDeleteBlocksStaleReparentOfAChild_Postgres(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		t.Run(map[bool]string{false: "single", true: "bulk"}[bulk], func(t *testing.T) {
			runAdminOwnerWriteBlocksStaleReparent_Postgres(t, func(t *testing.T, txc *MahresourcesContext, s, b *models.Group) error {
				// M sits between S and B; deleting M orphans B.
				sID := s.ID
				m := &models.Group{Name: "M", OwnerId: &sID}
				if err := txc.db.Create(m).Error; err != nil {
					return err
				}
				if err := txc.db.Model(&models.Group{}).Where("id = ?", b.ID).Update("owner_id", m.ID).Error; err != nil {
					return err
				}
				if bulk {
					return txc.BulkDeleteGroups(&query_models.BulkQuery{ID: []uint{m.ID}})
				}
				return txc.DeleteGroup(m.ID)
			})
		})
	}
}

// waitForLockWaiter returns once some backend of this database is waiting on a
// lock (an advisory lock or a row lock), so a test can order a commit after a
// concurrent write has reached its blocking point without guessing a delay.
func waitForLockWaiter(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var n int64
		if err := ctx.db.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&n).Error; err != nil {
			t.Fatalf("read pg_stat_activity: %v", err)
		}
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the scoped write never blocked on a lock")
}

// advisoryKeyParts splits a bigint advisory key the way pg_locks reports it:
// classid holds the high 32 bits, objid the low 32 bits, objsubid is 1.
func advisoryKeyParts(key int64) (classid, objid int64) {
	return int64(uint64(key) >> 32), int64(uint64(key) & 0xffffffff)
}

func countAdvisoryLocks(t *testing.T, ctx *MahresourcesContext, key int64, granted bool) int64 {
	t.Helper()
	classid, objid := advisoryKeyParts(key)
	var n int64
	if err := ctx.db.Raw(`SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
		AND classid::bigint = ? AND objid::bigint = ? AND objsubid = 1 AND granted = ?`, classid, objid, granted).Scan(&n).Error; err != nil {
		t.Fatalf("read pg_locks: %v", err)
	}
	return n
}

// assertAdvisoryKeyHeld fails unless some backend currently holds the advisory
// key, which proves the writer under test took that specific lock.
func assertAdvisoryKeyHeld(t *testing.T, ctx *MahresourcesContext, key int64) {
	t.Helper()
	if countAdvisoryLocks(t, ctx, key, true) == 0 {
		t.Fatalf("no backend holds advisory key %#x", key)
	}
}

// waitForAdvisoryKeyWaiter returns once some backend is waiting for the given
// advisory key specifically, not merely for some lock.
func waitForAdvisoryKeyWaiter(t *testing.T, ctx *MahresourcesContext, key int64) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if countAdvisoryLocks(t, ctx, key, false) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no backend ever waited on advisory key %#x", key)
}

func TestUpdateGroup_StaleScopeCategoryChangeSparesEdgeToGroupMovedIn_Postgres(t *testing.T) {
	runStaleScopeCategoryChangeMoveIn(t, newReparentScopeFixturePG)
}
