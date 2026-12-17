//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"testing"
	"time"

	"mahresources/models"
)

func TestDanglingJoinRowsRemovedEverywhere_Postgres(t *testing.T) {
	testDanglingJoinRowsRemovedEverywhere(t, newMassEditPGContext(t))
}

func TestDanglingJoinRowsAcrossBatches_Postgres(t *testing.T) {
	testDanglingJoinRowsAcrossBatches(t, newMassEditPGContext(t))
}

func TestDanglingJoinRowRecheckedAtDelete_Postgres(t *testing.T) {
	testDanglingJoinRowRecheckedAtDelete(t, newMassEditPGContext(t))
}

func TestDanglingJoinRowsPastARepairedFullBatch_Postgres(t *testing.T) {
	testDanglingJoinRowsPastARepairedFullBatch(t, newMassEditPGContext(t))
}

func TestDanglingJoinRowSweepContinuesPastAFailingTable_Postgres(t *testing.T) {
	testDanglingJoinRowSweepContinuesPastAFailingTable(t, newMassEditPGContext(t))
}

func TestDanglingJoinRowSweepStopsOnCancel_Postgres(t *testing.T) {
	testDanglingJoinRowSweepStopsOnCancel(t, newMassEditPGContext(t))
}

func TestDanglingJoinRowSweepRunsPeriodically_Postgres(t *testing.T) {
	testDanglingJoinRowSweepRunsPeriodically(t, newMassEditPGContext(t))
}

// The sweep never waits on a row lock. A dangling row another transaction
// holds (an unlink or a delete of it in flight) is skipped and left for the
// next sweep, so the sweep cannot stall behind, or deadlock with, a writer.
func TestDanglingJoinRowSweepSkipsALockedRow_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	tag := &models.Tag{Name: "join-sweep-locked"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	for _, id := range []int{missingJoinRefID, missingJoinRefID + 1} {
		if err := ctx.db.Exec("INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", id, tag.ID).Error; err != nil {
			t.Fatalf("insert: %v", err)
		}
	}

	holder := ctx.db.Begin()
	if holder.Error != nil {
		t.Fatalf("begin: %v", holder.Error)
	}
	t.Cleanup(func() { holder.Rollback() })
	var held int64
	if err := holder.Raw("SELECT resource_id FROM resource_tags WHERE resource_id = ? FOR UPDATE", missingJoinRefID).Scan(&held).Error; err != nil {
		t.Fatalf("lock the row: %v", err)
	}

	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	removed, err := ctx.DeleteDanglingJoinRows(c)
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows waited on the held row: %v (after %v)", err, time.Since(start))
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Fatalf("removed %d, want only the unlocked row", got)
	}

	holder.Rollback()
	removed, err = ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Fatalf("the next sweep removed %d, want the row skipped before", got)
	}
}

// A full batch held by another transaction does not end the sweep: it skips
// those rows without waiting, removes the unlocked row after them, and the next
// sweep, once the locks are gone, removes the rest.
func TestDanglingJoinRowSweepPassesALockedFullBatch_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	tag := &models.Tag{Name: "join-sweep-locked-batch"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, danglingJoinRowBatch+1)

	holder := ctx.db.Begin()
	if holder.Error != nil {
		t.Fatalf("begin: %v", holder.Error)
	}
	t.Cleanup(func() { holder.Rollback() })
	// The first batch in key order: one tag, so the lowest resource ids.
	var held []int64
	if err := holder.Raw("SELECT resource_id FROM resource_tags WHERE resource_id < ? FOR UPDATE", missingJoinRefID+danglingJoinRowBatch).Scan(&held).Error; err != nil {
		t.Fatalf("lock the rows: %v", err)
	}
	if len(held) != danglingJoinRowBatch {
		t.Fatalf("locked %d rows, want %d", len(held), danglingJoinRowBatch)
	}

	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	removed, err := ctx.DeleteDanglingJoinRows(c)
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows waited on the held rows: %v (after %v)", err, time.Since(start))
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Fatalf("removed %d, want only the unlocked row", got)
	}

	holder.Rollback()
	removed, err = ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != danglingJoinRowBatch {
		t.Fatalf("the next sweep removed %d, want the %d rows skipped before", got, danglingJoinRowBatch)
	}
}

// A link written in a transaction that is still open while the sweep runs,
// together with the row it points at, survives: the sweep sees neither, and
// once both commit the row is a live link.
func TestDanglingJoinRowSweepKeepsALinkInsertedConcurrently_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	tag := &models.Tag{Name: "join-sweep-concurrent"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	writer := ctx.db.Begin()
	if writer.Error != nil {
		t.Fatalf("begin: %v", writer.Error)
	}
	t.Cleanup(func() { writer.Rollback() })
	res := &models.Resource{Name: "join-sweep-concurrent"}
	if err := writer.Create(res).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}
	if err := writer.Exec("INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", res.ID, tag.ID).Error; err != nil {
		t.Fatalf("link: %v", err)
	}

	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := ctx.DeleteDanglingJoinRows(c); err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if err := writer.Commit().Error; err != nil {
		t.Fatalf("commit: %v", err)
	}
	if _, err := ctx.DeleteDanglingJoinRows(context.Background()); err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ? AND tag_id = ?", res.ID, tag.ID); n != 1 {
		t.Fatal("the sweep deleted a link whose resource and tag both exist")
	}
}
