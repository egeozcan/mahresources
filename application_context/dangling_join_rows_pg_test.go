//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mahresources/models"

	"github.com/jmoiron/sqlx"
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

// joinSweepGateKey is the advisory lock gateJoinRowDeletes waits on.
const joinSweepGateKey = 727_001

// gateJoinRowDeletes makes every DELETE on table wait, at the statement's
// start (when "BEFORE") or end ("AFTER"), until no other session holds the
// advisory lock joinSweepGateKey. A BEFORE gate holds the delete after its
// snapshot is taken but before it reads a row; an AFTER gate holds it with its
// rows deleted and its transaction open. The returned release lets go of the
// lock the gate waits on, which a session of dsn now holds.
func gateJoinRowDeletes(t *testing.T, ctx *MahresourcesContext, dsn, table, when string) (release func()) {
	t.Helper()
	fn := fmt.Sprintf(`CREATE FUNCTION join_sweep_gate() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN PERFORM pg_advisory_lock(%d); PERFORM pg_advisory_unlock(%d); RETURN NULL; END $$`, joinSweepGateKey, joinSweepGateKey)
	trigger := fmt.Sprintf("CREATE TRIGGER join_sweep_gate %s DELETE ON %s FOR EACH STATEMENT EXECUTE FUNCTION join_sweep_gate()", when, table)
	for _, sql := range []string{fn, trigger} {
		if err := ctx.db.Exec(sql).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	holder, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatalf("open the gate holder: %v", err)
	}
	conn, err := holder.Connx(context.Background())
	if err != nil {
		t.Fatalf("pin the gate holder: %v", err)
	}
	if _, err := conn.ExecContext(context.Background(), "SELECT pg_advisory_lock($1)", joinSweepGateKey); err != nil {
		t.Fatalf("close the gate: %v", err)
	}
	released := false
	release = func() {
		if !released {
			released = true
			conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", joinSweepGateKey)
		}
	}
	t.Cleanup(func() { release(); conn.Close(); holder.Close() })
	return release
}

type joinSweepResult struct {
	removed map[string]int64
	err     error
}

// startJoinSweep runs DeleteDanglingJoinRows in the background.
func startJoinSweep(ctx *MahresourcesContext) <-chan joinSweepResult {
	done := make(chan joinSweepResult, 1)
	go func() {
		c, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		removed, err := ctx.DeleteDanglingJoinRows(c)
		done <- joinSweepResult{removed, err}
	}()
	return done
}

// waitForJoinSweepLockWaiter waits until pg_locks shows a session of this
// database waiting for a lock of locktype, failing if sweep returns first.
func waitForJoinSweepLockWaiter(t *testing.T, ctx *MahresourcesContext, locktype, what string, sweep <-chan joinSweepResult) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		select {
		case r := <-sweep:
			t.Fatalf("the sweep returned (%v, %v) before %s", r.removed, r.err, what)
		default:
		}
		var n int64
		if err := ctx.db.Raw(`SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
			WHERE a.datname = current_database() AND l.locktype = ? AND NOT l.granted`, locktype).Scan(&n).Error; err != nil {
			t.Fatalf("poll pg_locks: %v", err)
		}
		if n > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("never saw %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func awaitJoinSweep(t *testing.T, sweep <-chan joinSweepResult) map[string]int64 {
	t.Helper()
	select {
	case r := <-sweep:
		if r.err != nil {
			t.Fatalf("DeleteDanglingJoinRows: %v", r.err)
		}
		return r.removed
	case <-time.After(30 * time.Second):
		t.Fatal("the sweep never returned")
		return nil
	}
}

// newDanglingNoteTag links a note to a tag and deletes the tag without its
// link, as a DeleteTag that commits while AddTagsToNote writes the link does
// (#124). It returns the note and the deleted tag.
func newDanglingNoteTag(t *testing.T, ctx *MahresourcesContext) (*models.Note, *models.Tag) {
	t.Helper()
	note := &models.Note{Name: "join-sweep-resurrected"}
	tag := &models.Tag{Name: "join-sweep-resurrected"}
	for _, row := range []any{note, tag} {
		if err := ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	if err := ctx.AddTagsToNote(note.ID, []uint{tag.ID}); err != nil {
		t.Fatalf("link: %v", err)
	}
	if err := ctx.db.Exec("DELETE FROM tags WHERE id = ?", tag.ID).Error; err != nil {
		t.Fatalf("delete the tag: %v", err)
	}
	return note, tag
}

// A row the sweep's delete removes because its snapshot predates the missing
// side's return is put back when both sides exist after all. Here the tag
// comes back with its old id (UpdateTag's Save recreates a tag deleted under
// it) and AddTagsToNote links it again, which the still present row satisfies,
// while the sweep's delete waits between taking its snapshot and reading its
// rows. Without the put-back the sweep deletes a link whose note and tag both
// exist.
func TestDanglingJoinRowSweepKeepsALinkWhoseSideReturnsDuringItsDelete_Postgres(t *testing.T) {
	ctx, dsn := newMassEditPGContextWithDSN(t)
	note, tag := newDanglingNoteTag(t, ctx)
	release := gateJoinRowDeletes(t, ctx, dsn, "note_tags", "BEFORE")

	sweep := startJoinSweep(ctx)
	waitForJoinSweepLockWaiter(t, ctx, "advisory", "the sweep's delete waiting at the gate", sweep)
	if err := ctx.db.Create(&models.Tag{ID: tag.ID, Name: tag.Name}).Error; err != nil {
		t.Fatalf("recreate the tag: %v", err)
	}
	if err := ctx.AddTagsToNote(note.ID, []uint{tag.ID}); err != nil {
		t.Fatalf("link again: %v", err)
	}
	release()

	removed := awaitJoinSweep(t, sweep)
	if got := removed["note_tags"]; got != 0 {
		t.Errorf("removed %d note_tags rows, want 0", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM note_tags WHERE note_id = ? AND tag_id = ?", note.ID, tag.ID); n != 1 {
		t.Fatal("the sweep deleted a link whose note and tag both exist")
	}
}

// A link writer that reaches a pair after the sweep's delete removed it waits
// for the sweep's transaction to end, then writes its row. Here the writer
// recreates the tag and links it in one transaction while the sweep's delete
// waits at its end: its insert waits on the sweep's transaction (seen in
// pg_locks), the sweep does not put the row back (the tag is not committed)
// and counts it, and the writer's link is there once both commit.
func TestDanglingJoinRowSweepKeepsALinkWrittenAfterItsDelete_Postgres(t *testing.T) {
	ctx, dsn := newMassEditPGContextWithDSN(t)
	note, tag := newDanglingNoteTag(t, ctx)
	release := gateJoinRowDeletes(t, ctx, dsn, "note_tags", "AFTER")

	sweep := startJoinSweep(ctx)
	waitForJoinSweepLockWaiter(t, ctx, "advisory", "the sweep's delete waiting at the gate", sweep)
	writer := ctx.db.Begin()
	if writer.Error != nil {
		t.Fatalf("begin: %v", writer.Error)
	}
	t.Cleanup(func() { writer.Rollback() })
	if err := writer.Create(&models.Tag{ID: tag.ID, Name: tag.Name}).Error; err != nil {
		t.Fatalf("recreate the tag: %v", err)
	}
	linked := make(chan error, 1)
	go func() {
		linked <- writer.Exec("INSERT INTO note_tags (note_id, tag_id) VALUES (?, ?) ON CONFLICT DO NOTHING", note.ID, tag.ID).Error
	}()
	waitForJoinSweepLockWaiter(t, ctx, "transactionid", "the link insert waiting on the sweep's transaction", sweep)
	release()

	removed := awaitJoinSweep(t, sweep)
	if got := removed["note_tags"]; got != 1 {
		t.Errorf("removed %d note_tags rows, want the 1 dangling when the sweep ran", got)
	}
	select {
	case err := <-linked:
		if err != nil {
			t.Fatalf("link: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the link insert never returned")
	}
	if err := writer.Commit().Error; err != nil {
		t.Fatalf("commit: %v", err)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM note_tags WHERE note_id = ? AND tag_id = ?", note.ID, tag.ID); n != 1 {
		t.Fatal("the link written after the sweep's delete is missing")
	}
}
