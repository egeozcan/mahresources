//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"mahresources/models"
	"mahresources/models/query_models"
)

// The dangling join row sweep takes table locks (ROW EXCLUSIVE on the join
// table, SHARE on its parents, NOWAIT) and never the group tree lock; note and
// resource owner changes take the tree lock shared and then write their table;
// group moves, merges and deletes take it exclusively and then write. These
// tests pin how the three queue on each other.

// treeLockSQL matches, as a condition on pg_locks l, the group tree lock,
// held or waited for.
func treeLockSQL() string {
	classid, objid := advisoryKeyParts(groupTreeAdvisoryLockKey)
	return fmt.Sprintf("l.locktype = 'advisory' AND l.classid::bigint = %d AND l.objid::bigint = %d AND l.objsubid = 1", classid, objid)
}

// grantedLocks counts the locks granted on relation in mode.
func grantedLocks(t *testing.T, ctx *MahresourcesContext, relation, mode string) int64 {
	t.Helper()
	return countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM pg_locks WHERE relation = to_regclass(?) AND mode = ? AND granted", relation, mode)
}

// A sweep batch holds resource_tags ROW EXCLUSIVE and resources and tags SHARE
// while its delete runs. An owner change of a resource takes the tree lock
// shared and then waits for the sweep to write resources; a group delete then
// waits for the tree lock exclusively, behind the edit. Once the sweep's delete
// is let go, all three finish, in that order: the sweep removes its row, the
// edit moves the resource into B, and the delete of B re-owns it to B's parent
// S. Had the delete gone before the edit, the edit would have found B missing.
//
// The sweep is parked at a gate inside its delete statement, not in
// danglingJoinRowsAfterLock: between statements the batch is idle in its
// transaction, and danglingJoinRowIdleTimeout (two seconds) would end its
// session while the test waits for the others to queue. The hook only reports
// that the batch's locks are granted. The edit is a patch of the owner alone,
// so it writes no resource_tags row of its own and cannot stop at the gate.
func TestSweepBatchQueuesAnOwnerEditAndAGroupDeleteBehindIt_Postgres(t *testing.T) {
	ctx, dsn := newJoinSweepPGContextWithDSN(t)
	f := newOwnerLockFixture(t, ctx)
	scoped := ctx.WithPrincipal(f.p)
	tag := &models.Tag{Name: "sweep-tree-lock"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 1)

	locked := make(chan struct{})
	var lockedOnce sync.Once
	danglingJoinRowsAfterLock = func(table string) {
		if table == "resource_tags" {
			lockedOnce.Do(func() { close(locked) })
		}
	}
	t.Cleanup(func() { danglingJoinRowsAfterLock = nil })
	release := gateJoinRowDeletes(t, ctx, dsn, "resource_tags")

	sweep, _ := startJoinSweep(t, ctx, release)
	waitBarrier(t, locked, "the sweep's resource_tags batch never had its locks granted")
	waitForJoinSweepLockWaiter(t, ctx, fmt.Sprintf("l.locktype = 'advisory' AND l.classid = 0 AND l.objid = %d", joinSweepGateKey), "the sweep's delete waiting at the gate", sweep)
	for _, l := range []struct{ relation, mode string }{
		{"resource_tags", "RowExclusiveLock"}, {"resources", "ShareLock"}, {"tags", "ShareLock"},
	} {
		if n := grantedLocks(t, ctx, l.relation, l.mode); n != 1 {
			t.Fatalf("%d %s locks granted on %s, want the sweep's", n, l.mode, l.relation)
		}
	}

	edited := make(chan error, 1)
	go func() {
		_, err := scoped.EditResource(&query_models.ResourceEditor{
			ID:                f.resource.ID,
			ResourceQueryBase: query_models.ResourceQueryBase{Name: f.resource.Name, OwnerId: f.b.ID},
			PatchFields:       map[string]bool{"owner_id": true},
		})
		edited <- err
	}()
	waitForJoinSweepLockWaiter(t, ctx, "l.locktype = 'relation' AND l.relation = 'resources'::regclass", "the owner edit waiting on the sweep's lock on resources", sweep)
	if n := countAdvisoryLocks(t, ctx, groupTreeAdvisoryLockKey, true); n != 1 {
		t.Fatalf("%d backends hold the tree lock, want the waiting edit", n)
	}
	assertStillBlocked(t, edited, "the owner edit wrote resources while the sweep held it")

	deleted := make(chan error, 1)
	go func() { deleted <- scoped.DeleteGroup(f.b.ID) }()
	waitForJoinSweepLockWaiter(t, ctx, treeLockSQL(), "the group delete waiting for the tree lock", sweep)
	assertStillBlocked(t, deleted, "the group delete ran while the edit held the tree lock shared")
	assertStillBlocked(t, edited, "the owner edit wrote resources while the sweep held it")

	release()
	if got := awaitJoinSweep(t, sweep)["resource_tags"]; got != 1 {
		t.Errorf("the sweep removed %d resource_tags rows, want its 1 dangling row", got)
	}
	assertCompletes(t, edited, "the owner edit after the sweep committed")
	assertCompletes(t, deleted, "the group delete after the edit committed")

	wantOwner(t, "resource", f.resourceOwner(t), f.s.ID)
	wantOwner(t, "note", f.noteOwner(t), f.a.ID)
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM groups WHERE id = ?", f.b.ID); n != 0 {
		t.Errorf("group B is still there")
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != 0 {
		t.Errorf("%d resource_tags rows left, want none", n)
	}
}

// A group delete holds the tree lock exclusively and, having re-owned the
// group's resource, ROW EXCLUSIVE on resources until it commits. The sweep
// does not queue behind it: the batch's SHARE lock on resources is refused,
// tried again, and the batch is deferred, and the sweep returns well within
// its retries' time. Once the delete commits, the next sweep removes the row.
func TestSweepDefersBehindAGroupDeleteHoldingTheTreeLock_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	f := newOwnerLockFixture(t, ctx)
	tag := &models.Tag{Name: "sweep-tree-lock-reverse"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 1)

	written := make(chan struct{})
	release := make(chan struct{})
	releaseDelete := releaseBarrier(t, release)
	deleteDone := make(chan error, 1)
	go func() {
		deleteDone <- ctx.WithPrincipal(f.p).WithTransaction(func(txc *MahresourcesContext) error {
			if err := txc.DeleteGroup(f.a.ID); err != nil {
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
	case err := <-deleteDone:
		t.Fatalf("delete of A: %v", err)
	case <-time.After(raceBarrierWait):
		t.Fatal("the delete of A never ran")
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM pg_locks l WHERE l.mode = 'ExclusiveLock' AND l.granted AND "+treeLockSQL()); n != 1 {
		t.Fatalf("%d backends hold the tree lock exclusively, want the delete", n)
	}
	if n := grantedLocks(t, ctx, "resources", "RowExclusiveLock"); n != 1 {
		t.Fatalf("%d ROW EXCLUSIVE locks granted on resources, want the delete's", n)
	}

	stopWatch := watchForWaitingSweepLocks(t, ctx)
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	removed, deferred, err := ctx.deleteDanglingJoinRows(c)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows waited on the delete: %v (after %v)", err, elapsed)
	}
	// The retries alone take (attempts-1) * delay; a wait for the delete would
	// last until the context's deadline.
	if limit := danglingJoinRowLockAttempts*danglingJoinRowLockRetryDelay + 3*time.Second; elapsed > limit {
		t.Errorf("the sweep took %v, want under %v", elapsed, limit)
	}
	assertSweepNeverWaitedForATableLock(t, stopWatch)
	if got := removed["resource_tags"]; got != 0 {
		t.Errorf("removed %d resource_tags rows behind the delete, want 0", got)
	}
	if got := deferred["resource_tags"]; got != 1 {
		t.Errorf("deferred %d resource_tags rows, want 1", got)
	}

	releaseDelete()
	select {
	case err := <-deleteDone:
		if err != nil {
			t.Fatalf("delete of A: %v", err)
		}
	case <-time.After(raceUnblockedLimit):
		t.Fatal("the delete of A never committed")
	}
	wantOwner(t, "resource", f.resourceOwner(t), f.s.ID)

	removed, deferred, err = ctx.deleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Errorf("the next sweep removed %d, want the row deferred before", got)
	}
	if len(deferred) != 0 {
		t.Errorf("the next sweep deferred %v, want nothing", deferred)
	}
}
