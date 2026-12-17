//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"mahresources/constants"
	"mahresources/models"

	"github.com/jmoiron/sqlx"
	"github.com/spf13/afero"
	"gorm.io/gorm"
)

// newJoinSweepPGContext is newMassEditPGContext whose context's workers (the
// download manager's cleanup loop among them) are stopped when the test ends.
func newJoinSweepPGContext(t *testing.T) *MahresourcesContext {
	t.Helper()
	ctx, _ := newJoinSweepPGContextWithDSN(t)
	return ctx
}

// newJoinSweepPGContextWithDSN is newMassEditPGContextWithDSN with the same
// cleanup. It is registered after the fixture's own, so it runs before the
// read-only handle is closed and the database dropped.
func newJoinSweepPGContextWithDSN(t *testing.T) (*MahresourcesContext, string) {
	t.Helper()
	ctx, dsn := newMassEditPGContextWithDSN(t)
	cleanupMahresourcesTestContext(t, ctx)
	return ctx, dsn
}

func TestDanglingJoinRowsRemovedEverywhere_Postgres(t *testing.T) {
	testDanglingJoinRowsRemovedEverywhere(t, newJoinSweepPGContext(t))
}

func TestDanglingJoinRowsAcrossBatches_Postgres(t *testing.T) {
	testDanglingJoinRowsAcrossBatches(t, newJoinSweepPGContext(t))
}

// recordJoinRowDeletes adds a row trigger that records every row a delete on
// resource_tags removes, in join_sweep_deleted, so a test can tell a row the
// sweep never deleted from one something put back.
func recordJoinRowDeletes(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	for _, sql := range []string{
		"CREATE TABLE join_sweep_deleted (resource_id BIGINT, tag_id BIGINT)",
		`CREATE FUNCTION join_sweep_record() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN INSERT INTO join_sweep_deleted VALUES (OLD.resource_id, OLD.tag_id); RETURN OLD; END $$`,
		"CREATE TRIGGER join_sweep_record BEFORE DELETE ON resource_tags FOR EACH ROW EXECUTE FUNCTION join_sweep_record()",
	} {
		if err := ctx.db.Exec(sql).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
}

// The shared body checks the repaired row is there after the sweep. Here
// recordJoinRowDeletes also fails the test if the delete removed the repaired
// row at any point, even if something put it back; the row left dangling is
// the trigger's positive control.
func TestDanglingJoinRowRecheckedAtDelete_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	recordJoinRowDeletes(t, ctx)
	testDanglingJoinRowRecheckedAtDelete(t, ctx)
	assertJoinRowDeletesRecorded(t, ctx, missingJoinRefID+1)
}

// assertJoinRowDeletesRecorded fails unless recordJoinRowDeletes recorded
// exactly one deleted row, the one with resourceID.
func assertJoinRowDeletesRecorded(t *testing.T, ctx *MahresourcesContext, resourceID int) {
	t.Helper()
	var recorded []int64
	if err := ctx.db.Raw("SELECT resource_id FROM join_sweep_deleted ORDER BY resource_id").Scan(&recorded).Error; err != nil {
		t.Fatalf("read join_sweep_deleted: %v", err)
	}
	if fmt.Sprint(recorded) != fmt.Sprint([]int64{int64(resourceID)}) {
		t.Fatalf("the delete removed resource ids %v, want only %d", recorded, resourceID)
	}
}

func TestDanglingJoinRowsPastARepairedFullBatch_Postgres(t *testing.T) {
	testDanglingJoinRowsPastARepairedFullBatch(t, newJoinSweepPGContext(t))
}

func TestDanglingJoinRowSweepContinuesPastAFailingTable_Postgres(t *testing.T) {
	testDanglingJoinRowSweepContinuesPastAFailingTable(t, newJoinSweepPGContext(t))
}

func TestDanglingJoinRowSweepStopsOnCancel_Postgres(t *testing.T) {
	testDanglingJoinRowSweepStopsOnCancel(t, newJoinSweepPGContext(t))
}

func TestDanglingJoinRowSweepRefusesATransaction_Postgres(t *testing.T) {
	testDanglingJoinRowSweepRefusesATransaction(t, newJoinSweepPGContext(t))
}

func TestDanglingJoinRowSweepLogsAFailureInAStoppedSweep_Postgres(t *testing.T) {
	testDanglingJoinRowSweepLogsAFailureInAStoppedSweep(t, newJoinSweepPGContext(t))
}

func TestDanglingJoinRowSweepRunsPeriodically_Postgres(t *testing.T) {
	testDanglingJoinRowSweepRunsPeriodically(t, newJoinSweepPGContext(t))
}

// The sweep never waits on a row lock. A dangling row another transaction
// holds (an unlink or a delete of it in flight) is skipped, counted neither as
// removed nor as deferred, and left for the next sweep, so the sweep cannot
// stall behind, or deadlock with, a writer.
func TestDanglingJoinRowSweepSkipsALockedRow_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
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
	removed, deferred, err := ctx.deleteDanglingJoinRows(c)
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows waited on the held row: %v (after %v)", err, time.Since(start))
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Fatalf("removed %d, want only the unlocked row", got)
	}
	if len(deferred) != 0 {
		t.Errorf("deferred %v, want nothing: a skipped row is not deferred", deferred)
	}

	holder.Rollback()
	removed, deferred, err = ctx.deleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Fatalf("the next sweep removed %d, want the row skipped before", got)
	}
	if len(deferred) != 0 {
		t.Errorf("the next sweep deferred %v, want nothing", deferred)
	}
}

// A full batch held by another transaction does not end the sweep: it skips
// those rows without waiting (and does not count them as deferred), removes
// the unlocked row after them, and the next sweep, once the locks are gone,
// removes the rest.
func TestDanglingJoinRowSweepPassesALockedFullBatch_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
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
	removed, deferred, err := ctx.deleteDanglingJoinRows(c)
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows waited on the held rows: %v (after %v)", err, time.Since(start))
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Fatalf("removed %d, want only the unlocked row", got)
	}
	if len(deferred) != 0 {
		t.Errorf("deferred %v, want nothing: skipped rows are not deferred", deferred)
	}

	holder.Rollback()
	removed, deferred, err = ctx.deleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != danglingJoinRowBatch {
		t.Fatalf("the next sweep removed %d, want the %d rows skipped before", got, danglingJoinRowBatch)
	}
	if len(deferred) != 0 {
		t.Errorf("the next sweep deferred %v, want nothing", deferred)
	}
}

// A link written in a transaction that is still open while the sweep runs,
// together with the row it points at, survives: the sweep sees neither, and
// once both commit the row is a live link.
func TestDanglingJoinRowSweepKeepsALinkInsertedConcurrently_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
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
// start, until no other session holds the advisory lock joinSweepGateKey: the
// sweep's delete then waits inside its transaction, after it has locked the
// parent tables and taken its statement snapshot. The returned release lets go
// of the lock the gate waits on, which a session of dsn now holds. The sweep's
// lock_timeout (one second) would end that wait too, so the gate raises it for
// its own wait, past every deadline the tests wait on, and then puts it back.
// The sweep's statement_timeout is set when the delete starts, so the gate
// cannot raise it from inside: danglingJoinRowDeleteTimeout is raised instead.
func gateJoinRowDeletes(t *testing.T, ctx *MahresourcesContext, dsn, table string) (release func()) {
	t.Helper()
	prevTimeout := danglingJoinRowDeleteTimeout
	danglingJoinRowDeleteTimeout = 2 * time.Minute
	t.Cleanup(func() { danglingJoinRowDeleteTimeout = prevTimeout })
	fn := fmt.Sprintf(`CREATE FUNCTION join_sweep_gate() RETURNS trigger LANGUAGE plpgsql AS $$
		DECLARE prev text := current_setting('lock_timeout');
		BEGIN
			PERFORM set_config('lock_timeout', '120s', true);
			PERFORM pg_advisory_lock(%d); PERFORM pg_advisory_unlock(%d);
			PERFORM set_config('lock_timeout', prev, true);
			RETURN NULL;
		END $$`, joinSweepGateKey, joinSweepGateKey)
	trigger := fmt.Sprintf("CREATE TRIGGER join_sweep_gate BEFORE DELETE ON %s FOR EACH STATEMENT EXECUTE FUNCTION join_sweep_gate()", table)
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

// startJoinSweep runs DeleteDanglingJoinRows in the background, and returns
// its result and a func that cancels it. When the test ends, release (the
// gate's) runs and the sweep is cancelled and waited for
// (stopJoinSweepAtCleanup), so call it once the hooks the sweep uses are set.
func startJoinSweep(t *testing.T, ctx *MahresourcesContext, release func()) (<-chan joinSweepResult, context.CancelFunc) {
	t.Helper()
	result := make(chan joinSweepResult, 1)
	c, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		removed, err := ctx.DeleteDanglingJoinRows(c)
		result <- joinSweepResult{removed, err}
	}()
	stopJoinSweepAtCleanup(t, cancel, done, release)
	return result, cancel
}

// waitForJoinSweepLockWaiter waits until pg_locks shows a session of this
// database waiting for a lock that matches where (a condition on pg_locks l),
// failing if sweep returns first.
func waitForJoinSweepLockWaiter(t *testing.T, ctx *MahresourcesContext, where, what string, sweep <-chan joinSweepResult) {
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
			WHERE a.datname = current_database() AND NOT l.granted AND ` + where).Scan(&n).Error; err != nil {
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

// A transaction still open while the sweep runs has re-created a deleted tag
// with its old id (UpdateTag's Save on a tag deleted under it inserts it) and
// linked it to a note, which the dangling row already satisfied. Neither the
// sweep's read nor its delete can see the uncommitted tag, so the batch must
// not delete: the transaction holds a write lock on tags, the sweep's
// LOCK TABLE ... NOWAIT is refused, and the batch is deferred without waiting.
// Once the writer commits, the link is live.
func TestDanglingJoinRowSweepDefersWhileATagIsRecreatedInAnOpenTransaction_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	note, tag := newDanglingNoteTag(t, ctx)
	var removed, deferred map[string]int64
	var sweepErr error
	stopWatch := watchForWaitingSweepLocks(t, ctx)
	err := ctx.WithTransaction(func(tx *MahresourcesContext) error {
		stale := models.Tag{ID: tag.ID, Name: tag.Name}
		if err := tx.db.Save(&stale).Error; err != nil {
			return fmt.Errorf("save the stale tag: %w", err)
		}
		if err := tx.AddTagsToNote(note.ID, []uint{tag.ID}); err != nil {
			return fmt.Errorf("link: %w", err)
		}
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		removed, deferred, sweepErr = ctx.deleteDanglingJoinRows(c)
		return nil
	})
	if err != nil {
		t.Fatalf("writer: %v", err)
	}
	if sweepErr != nil {
		t.Fatalf("DeleteDanglingJoinRows (it must not wait on the writer): %v", sweepErr)
	}
	assertSweepNeverWaitedForATableLock(t, stopWatch)
	if got := removed["note_tags"]; got != 0 {
		t.Errorf("removed %d note_tags rows, want 0", got)
	}
	if got := deferred["note_tags"]; got != 1 {
		t.Errorf("deferred %d note_tags rows, want the 1 dangling when read", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM note_tags WHERE note_id = ? AND tag_id = ?", note.ID, tag.ID); n != 1 {
		t.Fatal("the sweep deleted a link whose note and tag both exist once the writer commits")
	}
}

// While the sweep's delete runs it holds the parent tables in SHARE mode, so a
// tag cannot come back under it. Here the delete waits at a gate, after the
// lock is granted; a Save re-creating the tag with its old id waits on the
// sweep's lock on tags (seen in pg_locks) instead of committing. The sweep
// deletes the row, dangling while it ran, and commits; the re-creation then
// commits, and linking the tag again writes a new row.
func TestDanglingJoinRowSweepHoldsOffARecreatedTagDuringItsDelete_Postgres(t *testing.T) {
	ctx, dsn := newJoinSweepPGContextWithDSN(t)
	note, tag := newDanglingNoteTag(t, ctx)
	release := gateJoinRowDeletes(t, ctx, dsn, "note_tags")

	sweep, cancelSweep := startJoinSweep(t, ctx, release)
	waitForJoinSweepLockWaiter(t, ctx, "l.locktype = 'advisory'", "the sweep's delete waiting at the gate", sweep)
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM pg_locks WHERE relation = 'tags'::regclass AND mode = 'ShareLock' AND granted"); n != 1 {
		t.Fatalf("%d SHARE locks granted on tags, want the sweep's", n)
	}
	recreated := make(chan error, 1)
	recreateDone := make(chan struct{})
	go func() {
		defer close(recreateDone)
		recreated <- ctx.db.Save(&models.Tag{ID: tag.ID, Name: tag.Name}).Error
	}()
	// The re-creation waits on the sweep's lock: ending the sweep lets it end.
	stopJoinSweepAtCleanup(t, cancelSweep, recreateDone, release)
	waitForJoinSweepLockWaiter(t, ctx, "l.locktype = 'relation' AND l.relation = 'tags'::regclass", "the tag's re-creation waiting on the sweep's lock", sweep)
	select {
	case err := <-recreated:
		t.Fatalf("the tag was re-created while the sweep's delete ran (%v)", err)
	default:
	}
	release()

	removed := awaitJoinSweep(t, sweep)
	if got := removed["note_tags"]; got != 1 {
		t.Errorf("removed %d note_tags rows, want the 1 dangling when the sweep ran", got)
	}
	select {
	case err := <-recreated:
		if err != nil {
			t.Fatalf("recreate the tag: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the tag's re-creation never returned")
	}
	if err := ctx.AddTagsToNote(note.ID, []uint{tag.ID}); err != nil {
		t.Fatalf("link again: %v", err)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM note_tags WHERE note_id = ? AND tag_id = ?", note.ID, tag.ID); n != 1 {
		t.Fatal("the link written after the sweep is missing")
	}
}

// A transaction with any uncommitted write to a table the join table points at
// (here a new, unrelated resource) defers the batch: the sweep does not wait
// for it. The next sweep, after it commits, removes the rows.
func TestDanglingJoinRowSweepDefersBehindAnOpenWriteToAParentTable_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	tag := &models.Tag{Name: "join-sweep-open-parent-write"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 3)
	writer := ctx.db.Begin()
	if writer.Error != nil {
		t.Fatalf("begin: %v", writer.Error)
	}
	t.Cleanup(func() { writer.Rollback() })
	if err := writer.Create(&models.Resource{Name: "join-sweep-unrelated"}).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}

	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stopWatch := watchForWaitingSweepLocks(t, ctx)
	start := time.Now()
	removed, deferred, err := ctx.deleteDanglingJoinRows(c)
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows waited on the open write: %v (after %v)", err, time.Since(start))
	}
	assertSweepNeverWaitedForATableLock(t, stopWatch)
	if got := removed["resource_tags"]; got != 0 {
		t.Errorf("removed %d resource_tags rows, want 0", got)
	}
	if got := deferred["resource_tags"]; got != 3 {
		t.Errorf("deferred %d resource_tags rows, want 3", got)
	}

	if err := writer.Commit().Error; err != nil {
		t.Fatalf("commit: %v", err)
	}
	removed, deferred, err = ctx.deleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != 3 {
		t.Errorf("the next sweep removed %d, want the 3 deferred before", got)
	}
	if len(deferred) != 0 {
		t.Errorf("the next sweep deferred %v, want nothing", deferred)
	}
}

// A transaction holding SHARE on the join table itself (a non-concurrent
// CREATE INDEX on it, as EnsureSupplementalIndexes issues at startup) defers
// the batch. The sweep's delete needs ROW EXCLUSIVE on the join table, which
// SHARE refuses; were it to wait for that while holding the parent tables in
// SHARE mode, every write to those tables would queue behind it. So the join
// table is locked first, without waiting, and a write to a parent table goes
// through throughout.
func TestDanglingJoinRowSweepDefersBehindAJoinTableIndexBuild_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	tag := &models.Tag{Name: "join-sweep-index-build"}
	res := &models.Resource{Name: "join-sweep-index-build"}
	for _, row := range []any{tag, res} {
		if err := ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 3)
	builder := ctx.db.Begin()
	if builder.Error != nil {
		t.Fatalf("begin: %v", builder.Error)
	}
	t.Cleanup(func() { builder.Rollback() })
	if err := builder.Exec("CREATE INDEX join_sweep_index_build ON resource_tags (resource_id)").Error; err != nil {
		t.Fatalf("build the index: %v", err)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM pg_locks WHERE relation = 'resource_tags'::regclass AND mode = 'ShareLock' AND granted"); n != 1 {
		t.Fatalf("%d SHARE locks granted on resource_tags, want the index build's", n)
	}

	var refusals []string
	danglingJoinRowLockRefused = func(table string) { refusals = append(refusals, table) }
	t.Cleanup(func() { danglingJoinRowLockRefused = nil })

	type result struct {
		removed, deferred map[string]int64
		err               error
	}
	sweep := make(chan result, 1)
	stopWatch := watchForWaitingSweepLocks(t, ctx)
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		removed, deferred, err := ctx.deleteDanglingJoinRows(c)
		sweep <- result{removed, deferred, err}
	}()
	stopJoinSweepAtCleanup(t, cancel, done, func() { builder.Rollback() })
	// Until the sweep returns, keep writing to resources, each write allowed to
	// wait one second for its lock.
	var r result
	for done := false; !done; {
		select {
		case r = <-sweep:
			done = true
		default:
		}
		err := ctx.db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("SET LOCAL lock_timeout = '1s'").Error; err != nil {
				return err
			}
			return tx.Exec("UPDATE resources SET name = name WHERE id = ?", res.ID).Error
		})
		if err != nil {
			t.Fatalf("a write to resources waited for the sweep: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if r.err != nil {
		t.Fatalf("DeleteDanglingJoinRows (it must not wait on the index build): %v", r.err)
	}
	assertSweepNeverWaitedForATableLock(t, stopWatch)
	if got := r.removed["resource_tags"]; got != 0 {
		t.Errorf("removed %d resource_tags rows, want 0", got)
	}
	if got := r.deferred["resource_tags"]; got != 3 {
		t.Errorf("deferred %d resource_tags rows, want 3", got)
	}
	if want := strings.Repeat("resource_tags ", danglingJoinRowLockAttempts); strings.Join(refusals, " ")+" " != want {
		t.Errorf("locks refused for %v, want resource_tags on each of %d attempts", refusals, danglingJoinRowLockAttempts)
	}

	builder.Rollback()
	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != 3 {
		t.Errorf("the next sweep removed %d, want the 3 deferred before", got)
	}
}

// A write to a parent table that commits while the batch is retrying its
// lock does not defer the batch: the sweep tries the lock again and removes
// the rows in the same sweep. The writer commits when the first attempt is
// refused, so without the retry the batch would be deferred.
func TestDanglingJoinRowSweepRetriesALockHeldBrieflyByAParentWrite_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	tag := &models.Tag{Name: "join-sweep-brief-parent-write"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 3)
	writer := ctx.db.Begin()
	if writer.Error != nil {
		t.Fatalf("begin: %v", writer.Error)
	}
	t.Cleanup(func() { writer.Rollback() })
	if err := writer.Create(&models.Resource{Name: "join-sweep-brief"}).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}
	var refusals []string
	danglingJoinRowLockRefused = func(table string) {
		refusals = append(refusals, table)
		if len(refusals) == 1 {
			if err := writer.Commit().Error; err != nil {
				t.Errorf("commit: %v", err)
			}
		}
	}
	t.Cleanup(func() { danglingJoinRowLockRefused = nil })

	stopWatch := watchForWaitingSweepLocks(t, ctx)
	removed, deferred, err := ctx.deleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	assertSweepNeverWaitedForATableLock(t, stopWatch)
	if fmt.Sprint(refusals) != "[resource_tags]" {
		t.Errorf("locks refused for %v, want once for resource_tags", refusals)
	}
	if got := removed["resource_tags"]; got != 3 {
		t.Errorf("removed %d resource_tags rows, want 3", got)
	}
	if len(deferred) != 0 {
		t.Errorf("deferred %v, want nothing", deferred)
	}
}

// joinRowCtid returns the ctid of the resource_tags row with resourceID.
func joinRowCtid(t *testing.T, ctx *MahresourcesContext, resourceID int) string {
	t.Helper()
	var tid string
	if err := ctx.db.Raw("SELECT ctid::text FROM resource_tags WHERE resource_id = ?", resourceID).Scan(&tid).Error; err != nil {
		t.Fatalf("read ctid: %v", err)
	}
	return tid
}

// A dangling row updated between the read and the delete has a new ctid. The
// delete looks it up at the ctid the read returned, finds no live tuple there
// and leaves the row; the next sweep removes it.
func TestDanglingJoinRowMovedSinceTheReadIsLeft_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	tag := &models.Tag{Name: "join-sweep-moved"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 2)
	var before, after string
	danglingJoinRowsBeforeDelete = func(table string) {
		if table != "resource_tags" || before != "" {
			return
		}
		before = joinRowCtid(t, ctx, missingJoinRefID)
		if err := ctx.db.Exec("UPDATE resource_tags SET tag_id = tag_id WHERE resource_id = ?", missingJoinRefID).Error; err != nil {
			t.Errorf("update the row: %v", err)
		}
		after = joinRowCtid(t, ctx, missingJoinRefID)
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if before == "" || before == after {
		t.Fatalf("the row's ctid went from %q to %q, want it moved", before, after)
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Errorf("removed %d, want only the row that did not move", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ?", missingJoinRefID); n != 1 {
		t.Fatal("the row that moved was deleted")
	}

	danglingJoinRowsBeforeDelete = nil
	removed, err = ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Errorf("the next sweep removed %d, want the row that moved", got)
	}
}

// After VACUUM FULL between the read and the delete, a ctid the read returned
// may hold another row. Here the row read there was unlinked and another
// dangling row, written after the read, was compacted into its place. The
// delete checks the key at each ctid, so it deletes nothing: only rows the read
// found are deleted. The next sweep removes the new row.
func TestDanglingJoinRowReplacedAtItsCtidIsLeft_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	tag := &models.Tag{Name: "join-sweep-replaced"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 1)
	read := joinRowCtid(t, ctx, missingJoinRefID)
	replacement := missingJoinRefID + 1
	var landed string
	danglingJoinRowsBeforeDelete = func(table string) {
		if table != "resource_tags" || landed != "" {
			return
		}
		for _, sql := range []string{
			fmt.Sprintf("DELETE FROM resource_tags WHERE resource_id = %d", missingJoinRefID),
			fmt.Sprintf("INSERT INTO resource_tags (resource_id, tag_id) VALUES (%d, %d)", replacement, tag.ID),
			"VACUUM FULL resource_tags",
		} {
			if err := ctx.db.Exec(sql).Error; err != nil {
				t.Errorf("%s: %v", sql, err)
			}
		}
		landed = joinRowCtid(t, ctx, replacement)
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if landed != read {
		t.Fatalf("the new row is at %q, want the read row's ctid %q", landed, read)
	}
	if got := removed["resource_tags"]; got != 0 {
		t.Errorf("removed %d, want 0", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ?", replacement); n != 1 {
		t.Fatal("the delete removed a row the read never returned")
	}

	danglingJoinRowsBeforeDelete = nil
	removed, err = ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Errorf("the next sweep removed %d, want the new row", got)
	}
}

// A partitioned join table numbers tuples per partition, so a live row in one
// partition and a dangling row in another can share a ctid. The delete
// validates the dangling row at its ctid and must delete that tuple only, not
// the live one at the same ctid in the other partition. resource_tags is
// rebuilt here, partitioned by resource id, with the live link in one
// partition and the dangling row in the other, both at (0,1).
func TestDanglingJoinRowSweepKeepsALiveRowAtTheSameCtidInAnotherPartition_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	tag := &models.Tag{Name: "join-sweep-partitioned"}
	res := &models.Resource{Name: "join-sweep-partitioned"}
	for _, row := range []any{tag, res} {
		if err := ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	split := missingJoinRefID / 2
	for _, sql := range []string{
		"DROP TABLE resource_tags",
		"CREATE TABLE resource_tags (resource_id BIGINT NOT NULL, tag_id BIGINT NOT NULL, PRIMARY KEY (tag_id, resource_id)) PARTITION BY RANGE (resource_id)",
		fmt.Sprintf("CREATE TABLE resource_tags_near PARTITION OF resource_tags FOR VALUES FROM (MINVALUE) TO (%d)", split),
		fmt.Sprintf("CREATE TABLE resource_tags_far PARTITION OF resource_tags FOR VALUES FROM (%d) TO (MAXVALUE)", split),
	} {
		if err := ctx.db.Exec(sql).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if res.ID >= uint(split) {
		t.Fatalf("resource id %d is not below the split %d", res.ID, split)
	}
	for _, id := range []uint{res.ID, missingJoinRefID} {
		if err := ctx.db.Exec("INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", id, tag.ID).Error; err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	type tuple struct {
		Part string
		Tid  string
	}
	var tuples []tuple
	if err := ctx.db.Raw("SELECT tableoid::regclass::text AS part, ctid::text AS tid FROM resource_tags ORDER BY resource_id").Scan(&tuples).Error; err != nil {
		t.Fatalf("read tuples: %v", err)
	}
	if len(tuples) != 2 || tuples[0].Tid != tuples[1].Tid || tuples[0].Part == tuples[1].Part {
		t.Fatalf("tuples %+v, want the live and dangling rows at one ctid in two partitions", tuples)
	}

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Errorf("removed %d resource_tags rows, want only the dangling one", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ? AND tag_id = ?", res.ID, tag.ID); n != 1 {
		t.Fatal("the sweep deleted the live link at the dangling row's ctid in the other partition")
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ?", missingJoinRefID); n != 0 {
		t.Error("the dangling row survived")
	}
}

// The read takes ACCESS SHARE on the join table, which waits behind an
// ACCESS EXCLUSIVE lock on it (ALTER TABLE, VACUUM FULL; a REINDEX holds its
// index that way, and a read using the index waits the same). It waits at most
// danglingJoinRowReadLockTimeout: the table fails, the error names it, and the
// sweep goes on to the tables after it.
func TestDanglingJoinRowSweepPassesATableItCannotRead_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	tag := &models.Tag{Name: "join-sweep-unreadable-table"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 1)
	holder := ctx.db.Begin()
	if holder.Error != nil {
		t.Fatalf("begin: %v", holder.Error)
	}
	t.Cleanup(func() { holder.Rollback() })
	// The first join table by name; resource_tags comes after it.
	if err := holder.Exec("LOCK TABLE group_related_groups IN ACCESS EXCLUSIVE MODE").Error; err != nil {
		t.Fatalf("lock: %v", err)
	}

	c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := time.Now()
	removed, err := ctx.DeleteDanglingJoinRows(c)
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "group_related_groups") {
		t.Errorf("error %v, want one naming group_related_groups", err)
	}
	if c.Err() != nil {
		t.Errorf("the sweep ran into its deadline (%v): it waited on the lock without bound", elapsed)
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Errorf("removed %d from resource_tags, want 1", got)
	}
	if elapsed > 12*time.Second {
		t.Errorf("the sweep took %v", elapsed)
	}
}

// A dangling row turned into a live link after the delete has taken its
// statement snapshot but before it locks the row: here the delete waits at the
// gate while another session points the row at an existing resource and
// commits. The delete's snapshot still shows the old, dangling version, but
// locking it finds the update, and the delete rechecks the new version, which
// has another key and a resource that exists, and is kept. A second dangling
// row, left alone, is deleted: the trigger's positive control.
func TestDanglingJoinRowRelinkedWhileTheDeleteWaitsIsKept_Postgres(t *testing.T) {
	ctx, dsn := newJoinSweepPGContextWithDSN(t)
	tag := &models.Tag{Name: "join-sweep-relinked"}
	res := &models.Resource{Name: "join-sweep-relinked"}
	for _, row := range []any{tag, res} {
		if err := ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 2)
	recordJoinRowDeletes(t, ctx)
	release := gateJoinRowDeletes(t, ctx, dsn, "resource_tags")

	sweep, _ := startJoinSweep(t, ctx, release)
	waitForJoinSweepLockWaiter(t, ctx, "l.locktype = 'advisory'", "the sweep's delete waiting at the gate", sweep)
	if err := ctx.db.Exec("UPDATE resource_tags SET resource_id = ? WHERE resource_id = ?", res.ID, missingJoinRefID).Error; err != nil {
		t.Fatalf("relink: %v", err)
	}
	release()

	removed := awaitJoinSweep(t, sweep)
	if got := removed["resource_tags"]; got != 1 {
		t.Errorf("removed %d resource_tags rows, want only the row left dangling", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ? AND tag_id = ?", res.ID, tag.ID); n != 1 {
		t.Fatal("the relinked row is gone")
	}
	assertJoinRowDeletesRecorded(t, ctx, missingJoinRefID+1)
}

// sweepLockWatch is what a watchForWaitingSweepLocks watch saw: how many polls
// succeeded, how many of those saw a LOCK TABLE waiting, and the first error a
// poll returned.
type sweepLockWatch struct {
	polls, waits int
	err          error
}

// watchForWaitingSweepLocks polls pg_locks until the returned stop is called
// for a LOCK TABLE statement in this database that is waiting for its lock,
// and stop returns what the polls saw. The first poll runs before it returns,
// and fails the test if it fails, so the watch is known to work before what
// it watches starts. The sweep's LOCK TABLE statements are NOWAIT and never
// wait; without NOWAIT each would wait up to the batch's one-second
// lock_timeout, which a poll every 10 ms sees
// (TestDanglingJoinRowLockWatchSeesAWaitingLockTable_Postgres).
func watchForWaitingSweepLocks(t *testing.T, ctx *MahresourcesContext) (stop func() sweepLockWatch) {
	t.Helper()
	var w sweepLockWatch
	poll := func() {
		var n int64
		err := ctx.db.Raw(`SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
			WHERE a.datname = current_database() AND NOT l.granted AND a.query LIKE 'LOCK TABLE%'`).Scan(&n).Error
		switch {
		case err != nil:
			if w.err == nil {
				w.err = err
			}
		case n > 0:
			w.polls++
			w.waits++
		default:
			w.polls++
		}
	}
	poll()
	if w.err != nil {
		t.Fatalf("poll pg_locks: %v", w.err)
	}
	quit := make(chan struct{})
	result := make(chan sweepLockWatch, 1)
	go func() {
		for {
			select {
			case <-quit:
				result <- w
				return
			case <-time.After(10 * time.Millisecond):
			}
			poll()
		}
	}()
	var once sync.Once
	var seen sweepLockWatch
	stop = func() sweepLockWatch {
		once.Do(func() { close(quit); seen = <-result })
		return seen
	}
	t.Cleanup(func() { stop() })
	return stop
}

// assertSweepNeverWaitedForATableLock stops a watchForWaitingSweepLocks watch
// and fails the test if a poll failed or saw a LOCK TABLE waiting.
func assertSweepNeverWaitedForATableLock(t *testing.T, stop func() sweepLockWatch) {
	t.Helper()
	w := stop()
	if w.err != nil {
		t.Errorf("watching pg_locks failed after %d polls: %v", w.polls, w.err)
	}
	if w.waits > 0 {
		t.Errorf("a LOCK TABLE waited for its lock (%d of %d polls saw it): the sweep's table locks must not wait", w.waits, w.polls)
	}
}

// The watch the deferral tests rely on sees a LOCK TABLE that waits: one
// session holds tags in ACCESS EXCLUSIVE mode, and another's LOCK TABLE
// without NOWAIT waits for it until its lock_timeout, which comes back as
// lock_not_available.
func TestDanglingJoinRowLockWatchSeesAWaitingLockTable_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	holder := ctx.db.Begin()
	if holder.Error != nil {
		t.Fatalf("begin: %v", holder.Error)
	}
	t.Cleanup(func() { holder.Rollback() })
	if err := holder.Exec("LOCK TABLE tags IN ACCESS EXCLUSIVE MODE").Error; err != nil {
		t.Fatalf("lock: %v", err)
	}
	stop := watchForWaitingSweepLocks(t, ctx)
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '1s'").Error; err != nil {
			return err
		}
		return tx.Exec("LOCK TABLE tags IN SHARE MODE").Error
	})
	if got := pgSQLState(err); got != sqlStateLockNotAvailable {
		t.Fatalf("the waiting LOCK TABLE returned %v (SQLSTATE %q), want %s", err, got, sqlStateLockNotAvailable)
	}
	w := stop()
	if w.err != nil {
		t.Fatalf("watching pg_locks failed after %d polls: %v", w.polls, w.err)
	}
	if w.waits == 0 {
		t.Fatalf("none of %d polls saw the LOCK TABLE waiting", w.polls)
	}
}

// pgSQLState reads the code of the PostgreSQL error GORM returns, through
// what wraps it, and never the message: an error that quotes 57014 is not a
// statement timeout.
func TestDanglingJoinRowSQLStateOfAGormError_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	timeout := ctx.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL statement_timeout = 50").Error; err != nil {
			return err
		}
		return tx.Exec("SELECT pg_sleep(5)").Error
	})
	if got := pgSQLState(fmt.Errorf("resource_tags: %w", timeout)); got != sqlStateQueryCanceled {
		t.Errorf("a statement timeout (%v) has SQLSTATE %q, want %s", timeout, got, sqlStateQueryCanceled)
	}
	quoting := ctx.db.Exec("SELECT CAST('57014x' AS BIGINT)").Error
	if !strings.Contains(fmt.Sprint(quoting), sqlStateQueryCanceled) {
		t.Fatalf("the error %v does not quote %s", quoting, sqlStateQueryCanceled)
	}
	if got := pgSQLState(quoting); got != "22P02" {
		t.Errorf("an error quoting 57014 (%v) has SQLSTATE %q, want 22P02", quoting, got)
	}
}

// newJoinSweepRoleContext creates a role that is neither a superuser nor
// exempt from row security, may use every table of ctx's database and owns
// tags, and returns a context whose handles log in as it. Owning tags, the
// role is subject to a policy on it only once FORCE ROW LEVEL SECURITY is set.
// The role is dropped when the test ends.
func newJoinSweepRoleContext(t *testing.T, ctx *MahresourcesContext, dsn string) *MahresourcesContext {
	t.Helper()
	role := fmt.Sprintf("join_sweeper_%d", time.Now().UnixNano())
	const password = "join-sweeper"
	for _, sql := range []string{
		fmt.Sprintf("CREATE ROLE %s LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '%s'", role, password),
		fmt.Sprintf("GRANT ALL ON ALL TABLES IN SCHEMA public TO %s", role),
		fmt.Sprintf("GRANT ALL ON ALL SEQUENCES IN SCHEMA public TO %s", role),
		fmt.Sprintf("ALTER TABLE tags OWNER TO %s", role),
	} {
		if err := ctx.db.Exec(sql).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse the DSN: %v", err)
	}
	u.User = url.UserPassword(role, password)
	db, _, err := models.CreateDatabaseConnection(constants.DbTypePosgres, u.String(), "", 0)
	if err != nil {
		t.Fatalf("connect as %s: %v", role, err)
	}
	readOnly, err := sqlx.Connect("pgx", u.String())
	if err != nil {
		t.Fatalf("connect the read-only handle as %s: %v", role, err)
	}
	// Runs before the database is dropped (cleanups run last first), and
	// closes the role's connections, which would keep it from being dropped.
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.Close()
		}
		readOnly.Close()
		for _, sql := range []string{"DROP OWNED BY " + role, "DROP ROLE " + role} {
			if err := ctx.db.Exec(sql).Error; err != nil {
				t.Errorf("%s: %v", sql, err)
			}
		}
	})
	var super bool
	if err := db.Raw("SELECT rolsuper FROM pg_roles WHERE rolname = current_user").Scan(&super).Error; err != nil || super {
		t.Fatalf("connected as a superuser (%v, %v), want %s", super, err, role)
	}
	sweeper := NewMahresourcesContext(afero.NewMemMapFs(), db, readOnly, &MahresourcesConfig{DbType: constants.DbTypePosgres})
	// Registered after the role's teardown, so it stops the context's workers
	// before that closes the role's connections and drops it.
	cleanupMahresourcesTestContext(t, sweeper)
	return sweeper
}

// hideTagFromItsOwner turns row security on for tags, for its owner too, with
// a policy that hides the tag with id.
func hideTagFromItsOwner(ctx *MahresourcesContext, id uint) error {
	for _, sql := range []string{
		"ALTER TABLE tags ENABLE ROW LEVEL SECURITY",
		"ALTER TABLE tags FORCE ROW LEVEL SECURITY",
		fmt.Sprintf("CREATE POLICY join_sweep_hide ON tags USING (id <> %d)", id),
	} {
		if err := ctx.db.Exec(sql).Error; err != nil {
			return fmt.Errorf("%s: %w", sql, err)
		}
	}
	return nil
}

// The existence checks see only the rows the sweep's role may see: a tag a
// row-level security policy hides would look missing, and its live links
// dangling. The sweep turns row_security off, so a read whose checks a policy
// would filter fails instead: the table is reported, no batch is formed from
// it, and the link survives. A table the policy does not touch is swept.
func TestDanglingJoinRowSweepFailsATableWhoseParentAPolicyHides_Postgres(t *testing.T) {
	ctx, dsn := newJoinSweepPGContextWithDSN(t)
	res := &models.Resource{Name: "join-sweep-hidden"}
	hidden := &models.Tag{Name: "join-sweep-hidden"}
	for _, row := range []any{res, hidden} {
		if err := ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	seedJoinRows(t, ctx, "INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", res.ID, hidden.ID)
	seedJoinRows(t, ctx, "INSERT INTO resource_notes (resource_id, note_id) VALUES (?, ?)", res.ID, missingJoinRefID)
	sweeper := newJoinSweepRoleContext(t, ctx, dsn)
	if err := hideTagFromItsOwner(ctx, hidden.ID); err != nil {
		t.Fatal(err)
	}
	var visible int64
	if err := sweeper.db.Raw("SELECT COUNT(*) FROM tags WHERE id = ?", hidden.ID).Scan(&visible).Error; err != nil || visible != 0 {
		t.Fatalf("the sweep's role sees the tag (%d, %v), want it hidden", visible, err)
	}
	var batches []string
	danglingJoinRowsBeforeDelete = func(table string) { batches = append(batches, table) }
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })

	removed, err := sweeper.DeleteDanglingJoinRows(context.Background())
	if err == nil || !strings.Contains(err.Error(), "resource_tags") || !strings.Contains(err.Error(), "row-level security") {
		t.Errorf("error %v, want resource_tags failed on row-level security", err)
	}
	for _, table := range batches {
		if table == "resource_tags" {
			t.Error("the read formed a batch from resource_tags: it took the hidden tag for missing")
		}
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ? AND tag_id = ?", res.ID, hidden.ID); n != 1 {
		t.Fatal("the sweep deleted a live link whose tag a policy hides")
	}
	if got := removed["resource_notes"]; got != 1 {
		t.Errorf("removed %d from resource_notes, want its dangling row", got)
	}
}

// The same for the delete's recheck: a tag that comes back between the read
// and the delete, hidden by a policy from then on, would look missing to the
// recheck, and the row, a live link by then, would be deleted. With
// row_security off the delete fails instead, and the link survives.
func TestDanglingJoinRowSweepFailsABatchWhoseParentReturnsHidden_Postgres(t *testing.T) {
	ctx, dsn := newJoinSweepPGContextWithDSN(t)
	res := &models.Resource{Name: "join-sweep-returns-hidden"}
	if err := ctx.db.Create(res).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}
	seedJoinRows(t, ctx, "INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", res.ID, missingJoinRefID)
	sweeper := newJoinSweepRoleContext(t, ctx, dsn)
	hooked := false
	danglingJoinRowsBeforeDelete = func(table string) {
		if table != "resource_tags" || hooked {
			return
		}
		hooked = true
		if err := ctx.db.Create(&models.Tag{ID: missingJoinRefID, Name: "join-sweep-returns-hidden"}).Error; err != nil {
			t.Errorf("create the tag: %v", err)
		}
		if err := hideTagFromItsOwner(ctx, missingJoinRefID); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })

	removed, err := sweeper.DeleteDanglingJoinRows(context.Background())
	if !hooked {
		t.Fatal("the delete was never reached")
	}
	if err == nil || !strings.Contains(err.Error(), "resource_tags") || !strings.Contains(err.Error(), "row-level security") {
		t.Errorf("error %v, want resource_tags failed on row-level security", err)
	}
	if got := removed["resource_tags"]; got != 0 {
		t.Errorf("removed %d from resource_tags, want 0", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ? AND tag_id = ?", res.ID, missingJoinRefID); n != 1 {
		t.Fatal("the sweep deleted a live link whose tag a policy hides")
	}
}

// slowJoinRowDeletes makes every DELETE on resource_tags sleep 30 s as it
// starts, far past danglingJoinRowDeleteTimeout, and returns a func that
// drops the trigger. The trigger changes no setting, so only the
// statement_timeout of the statement that fired it ends the sleep. Each
// firing takes a value of the sequence join_sweep_slow_calls, which a rollback
// does not give back (slowJoinRowDeleteCalls).
func slowJoinRowDeletes(t *testing.T, ctx *MahresourcesContext) (drop func()) {
	t.Helper()
	for _, sql := range []string{
		"CREATE SEQUENCE join_sweep_slow_calls",
		`CREATE FUNCTION join_sweep_slow() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN PERFORM nextval('join_sweep_slow_calls'); PERFORM pg_sleep(30); RETURN NULL; END $$`,
		"CREATE TRIGGER join_sweep_slow BEFORE DELETE ON resource_tags FOR EACH STATEMENT EXECUTE FUNCTION join_sweep_slow()",
	} {
		if err := ctx.db.Exec(sql).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	return func() {
		if err := ctx.db.Exec("DROP TRIGGER join_sweep_slow ON resource_tags").Error; err != nil {
			t.Fatalf("drop the trigger: %v", err)
		}
	}
}

// slowJoinRowDeleteCalls returns how many times the slowJoinRowDeletes trigger
// has fired. A sequence no nextval has called yet still reads last_value 1, so
// is_called tells that apart from one call.
func slowJoinRowDeleteCalls(t *testing.T, ctx *MahresourcesContext) int64 {
	t.Helper()
	var calls int64
	if err := ctx.db.Raw("SELECT CASE WHEN is_called THEN last_value ELSE 0 END FROM join_sweep_slow_calls").Scan(&calls).Error; err != nil {
		t.Fatalf("read join_sweep_slow_calls: %v", err)
	}
	return calls
}

// waitForSlowJoinRowDelete waits until a delete has fired the
// slowJoinRowDeletes trigger, and so is running, asleep in it.
func waitForSlowJoinRowDelete(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); slowJoinRowDeleteCalls(t, ctx) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no delete ever reached the slow trigger")
		}
	}
}

// lock_timeout bounds lock waits, not planning or execution, so a slow delete
// (planning one over a hundred partitions with JIT has taken seconds) would
// hold the parent tables in SHARE mode for as long as it ran. The batch's
// statement_timeout ends it, and the batch is rolled back, tried again and
// deferred like a refused lock. Throughout, a write to a parent table waits at
// most about one timeout; afterwards it does not wait, and nothing was deleted.
func TestDanglingJoinRowSweepDefersADeletePastItsStatementTimeout_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	tag := &models.Tag{Name: "join-sweep-slow-delete"}
	res := &models.Resource{Name: "join-sweep-slow-delete"}
	for _, row := range []any{tag, res} {
		if err := ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 3)
	drop := slowJoinRowDeletes(t, ctx)
	var refusals []string
	danglingJoinRowLockRefused = func(table string) { refusals = append(refusals, table) }
	t.Cleanup(func() { danglingJoinRowLockRefused = nil })

	type result struct {
		removed, deferred map[string]int64
		err               error
		elapsed           time.Duration
	}
	sweep := make(chan result, 1)
	c, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		start := time.Now()
		removed, deferred, err := ctx.deleteDanglingJoinRows(c)
		sweep <- result{removed, deferred, err, time.Since(start)}
	}()
	stopJoinSweepAtCleanup(t, cancel, done)
	// From the first delete's start, which no write has refused its locks,
	// until the sweep returns, keep writing to resources, each write allowed to
	// wait five seconds for its lock: more than one timeout, far less than the
	// trigger's sleep.
	waitForSlowJoinRowDelete(t, ctx)
	var r result
	for done := false; !done; {
		select {
		case r = <-sweep:
			done = true
		default:
		}
		err := ctx.db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("SET LOCAL lock_timeout = '5s'").Error; err != nil {
				return err
			}
			return tx.Exec("UPDATE resources SET name = name WHERE id = ?", res.ID).Error
		})
		if err != nil {
			t.Fatalf("a write to resources waited for the slow delete: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if r.err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", r.err)
	}
	// An attempt can also be refused its lock by one of the writes above, so
	// not every attempt need reach the delete; each that does runs one
	// timeout.
	calls := slowJoinRowDeleteCalls(t, ctx)
	if calls < 1 || calls > danglingJoinRowLockAttempts {
		t.Errorf("the delete started %d times, want 1 to %d", calls, danglingJoinRowLockAttempts)
	}
	if min := time.Duration(calls) * danglingJoinRowDeleteTimeout; r.elapsed < min || r.elapsed > min+10*time.Second {
		t.Errorf("the sweep took %v, want about %d statement timeouts (%v)", r.elapsed, calls, min)
	}
	if got := r.removed["resource_tags"]; got != 0 {
		t.Errorf("removed %d resource_tags rows, want 0", got)
	}
	if got := r.deferred["resource_tags"]; got != 3 {
		t.Errorf("deferred %d resource_tags rows, want 3", got)
	}
	if want := strings.Repeat("resource_tags ", danglingJoinRowLockAttempts); strings.Join(refusals, " ")+" " != want {
		t.Errorf("batches given up for %v, want resource_tags on each of %d attempts", refusals, danglingJoinRowLockAttempts)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM pg_locks WHERE relation IN ('resources'::regclass, 'tags'::regclass) AND mode = 'ShareLock'"); n != 0 {
		t.Errorf("%d SHARE locks on the parent tables after the sweep, want none", n)
	}
	if err := ctx.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '100ms'").Error; err != nil {
			return err
		}
		return tx.Exec("UPDATE resources SET name = name WHERE id = ?", res.ID).Error
	}); err != nil {
		t.Errorf("a write to resources after the sweep: %v", err)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != 3 {
		t.Errorf("%d resource_tags rows left, want the 3 deferred", n)
	}

	drop()
	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != 3 {
		t.Errorf("the next sweep removed %d, want the 3 deferred before", got)
	}
}

// A cancellation of the caller's context while a slow delete runs ends the
// sweep with the cancellation at once: it is not a statement timeout, so the
// batch is neither tried again nor deferred, and nothing is deleted. The
// cancellation comes once the delete has fired the slow trigger, and the
// statement timeout is raised far past the wait for the sweep to end, so only
// the cancellation can end the delete in time.
func TestDanglingJoinRowSweepEndsOnCancelDuringASlowDelete_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	tag := &models.Tag{Name: "join-sweep-cancel-slow-delete"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 1)
	slowJoinRowDeletes(t, ctx)
	prevTimeout := danglingJoinRowDeleteTimeout
	danglingJoinRowDeleteTimeout = 20 * time.Second
	var refusals []string
	danglingJoinRowLockRefused = func(table string) { refusals = append(refusals, table) }
	t.Cleanup(func() { danglingJoinRowDeleteTimeout, danglingJoinRowLockRefused = prevTimeout, nil })

	c, cancel := context.WithCancel(context.Background())
	type result struct {
		deferred map[string]int64
		err      error
	}
	sweep := make(chan result, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, deferred, err := ctx.deleteDanglingJoinRows(c)
		sweep <- result{deferred, err}
	}()
	stopJoinSweepAtCleanup(t, cancel, done)
	waitForSlowJoinRowDelete(t, ctx)
	cancelled := time.Now()
	cancel()
	var r result
	select {
	case r = <-sweep:
	case <-time.After(10 * time.Second):
		t.Fatal("the sweep did not end at the cancellation")
	}
	if elapsed := time.Since(cancelled); elapsed > time.Second {
		t.Errorf("the sweep ended %v after the cancellation, want at once", elapsed)
	}
	if !errors.Is(r.err, context.Canceled) {
		t.Errorf("error %v, want the cancellation", r.err)
	}
	if calls := slowJoinRowDeleteCalls(t, ctx); calls != 1 {
		t.Errorf("the delete started %d times, want once", calls)
	}
	if len(refusals) != 0 || len(r.deferred) != 0 {
		t.Errorf("batches given up %v and deferred %v, want neither on a cancellation", refusals, r.deferred)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != 1 {
		t.Errorf("%d resource_tags rows left, want 1", n)
	}
}

// statement_timeout does not run between a batch's statements, while it holds
// the parent tables in SHARE mode. Here the batch stalls once its locks are
// granted, and meanwhile a write to resources waits on them: the server ends
// the idle session after danglingJoinRowIdleTimeout, which releases the locks
// and lets the write through. The table fails, nothing was deleted, and the
// next sweep, on the same pool, removes the rows.
func TestDanglingJoinRowSweepEndsABatchIdleWithItsLocksHeld_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	tag := &models.Tag{Name: "join-sweep-idle-batch"}
	res := &models.Resource{Name: "join-sweep-idle-batch"}
	for _, row := range []any{tag, res} {
		if err := ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 3)
	stalled := false
	var waited time.Duration
	var writeErr error
	danglingJoinRowsAfterLock = func(table string) {
		if table != "resource_tags" || stalled {
			return
		}
		stalled = true
		start := time.Now()
		writeErr = ctx.db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("SET LOCAL lock_timeout = '10s'").Error; err != nil {
				return err
			}
			return tx.Exec("UPDATE resources SET name = name WHERE id = ?", res.ID).Error
		})
		waited = time.Since(start)
	}
	t.Cleanup(func() { danglingJoinRowsAfterLock = nil })

	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	removed, deferred, err := ctx.deleteDanglingJoinRows(c)
	if !stalled {
		t.Fatal("no batch reached its delete")
	}
	if writeErr != nil {
		t.Fatalf("the write to resources (after %v): %v", waited, writeErr)
	}
	if waited < danglingJoinRowIdleTimeout*3/4 || waited > danglingJoinRowIdleTimeout+3*time.Second {
		t.Errorf("the write waited %v, want about the idle timeout (%v)", waited, danglingJoinRowIdleTimeout)
	}
	if err == nil || !strings.Contains(err.Error(), "resource_tags") {
		t.Errorf("error %v, want resource_tags failed", err)
	}
	t.Logf("the idle batch failed with: %v", err)
	if len(removed) != 0 || len(deferred) != 0 {
		t.Errorf("removed %v and deferred %v, want neither", removed, deferred)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != 3 {
		t.Errorf("%d resource_tags rows left, want 3", n)
	}

	removed, err = ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != 3 {
		t.Errorf("the next sweep removed %d, want 3", got)
	}
}

// A cancellation that arrives while a short batch in a table in the middle is
// being given up (here at its last refused lock) ends the sweep: that table
// returns without an error, and no table after it starts.
func TestDanglingJoinRowSweepStartsNoTableAfterACancelledDeferral_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	note := &models.Note{Name: "join-sweep-cancelled-deferral"}
	if err := ctx.db.Create(note).Error; err != nil {
		t.Fatalf("create note: %v", err)
	}
	seedJoinRows(t, ctx, "INSERT INTO note_tags (note_id, tag_id) VALUES (?, ?)", note.ID, missingJoinRefID)
	writer := ctx.db.Begin()
	if writer.Error != nil {
		t.Fatalf("begin: %v", writer.Error)
	}
	t.Cleanup(func() { writer.Rollback() })
	if err := writer.Create(&models.Tag{Name: "join-sweep-unrelated"}).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	tables, err := models.ManyToManyJoinTables(ctx.db)
	if err != nil {
		t.Fatalf("ManyToManyJoinTables: %v", err)
	}
	var want []string
	for _, jt := range tables {
		want = append(want, jt.Name)
		if jt.Name == "note_tags" {
			break
		}
	}
	if len(want) == len(tables) {
		t.Fatalf("note_tags is the last of %v, want a table after it", tables)
	}

	c, cancel := context.WithCancel(context.Background())
	defer cancel()
	var started []string
	refused := 0
	danglingJoinRowsTableStart = func(table string) { started = append(started, table) }
	danglingJoinRowLockRefused = func(table string) {
		if table == "note_tags" {
			if refused++; refused == danglingJoinRowLockAttempts {
				cancel()
			}
		}
	}
	t.Cleanup(func() { danglingJoinRowsTableStart, danglingJoinRowLockRefused = nil, nil })

	_, deferred, err := ctx.deleteDanglingJoinRows(c)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error %v, want the cancellation", err)
	}
	if got := deferred["note_tags"]; got != 1 {
		t.Errorf("deferred %d note_tags rows, want 1", got)
	}
	if fmt.Sprint(started) != fmt.Sprint(want) {
		t.Errorf("tables started %v, want %v and none after the cancellation", started, want)
	}
}

// The delete's check is on the key at a ctid, not on the tuple version: a
// dangling row deleted between the read and the delete and inserted again
// with the same key, which VACUUM FULL puts back at the ctid read, is deleted.
// It is as dangling as the row read there, so no live link is lost.
func TestDanglingJoinRowReinsertedWithItsKeyAtItsCtidIsDeleted_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	tag := &models.Tag{Name: "join-sweep-reinserted"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 1)
	read := joinRowCtid(t, ctx, missingJoinRefID)
	var landed string
	danglingJoinRowsBeforeDelete = func(table string) {
		if table != "resource_tags" || landed != "" {
			return
		}
		for _, sql := range []string{
			fmt.Sprintf("DELETE FROM resource_tags WHERE resource_id = %d", missingJoinRefID),
			fmt.Sprintf("INSERT INTO resource_tags (resource_id, tag_id) VALUES (%d, %d)", missingJoinRefID, tag.ID),
			"VACUUM FULL resource_tags",
		} {
			if err := ctx.db.Exec(sql).Error; err != nil {
				t.Errorf("%s: %v", sql, err)
			}
		}
		landed = joinRowCtid(t, ctx, missingJoinRefID)
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if landed != read {
		t.Fatalf("the reinserted row is at %q, want the read row's ctid %q", landed, read)
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Errorf("removed %d, want the reinserted row, still dangling", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != 0 {
		t.Errorf("%d resource_tags rows left, want 0", n)
	}
}

func TestDanglingJoinRowSweepLeavesRowsWrittenAheadOfItsCursor_Postgres(t *testing.T) {
	testDanglingJoinRowSweepLeavesRowsWrittenAheadOfItsCursor(t, newJoinSweepPGContext(t))
}

// A cancellation that lands after a batch's delete has run and before its
// commit makes database/sql roll the transaction back on its own goroutine,
// and the commit then fails with sql.ErrTxDone, not the cancellation. That is
// shutdown, not a failure of the table: the sweep returns the cancellation,
// which StartDanglingJoinRowSweep does not log. The callback cancels as soon
// as the delete has run and waits until the transaction is done, so the
// commit finds it rolled back.
func TestDanglingJoinRowSweepReportsACancellationBeforeCommitAsCancellation_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	tag := &models.Tag{Name: "join-sweep-cancel-before-commit"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 1)
	c, cancel := context.WithCancel(context.Background())
	defer cancel()
	fired := false
	var waitErr error
	if err := ctx.db.Callback().Raw().After("gorm:raw").Register("test:join-sweep-cancel-before-commit", func(db *gorm.DB) {
		if fired || !strings.HasPrefix(db.Statement.SQL.String(), "DELETE FROM") || db.Error != nil {
			return
		}
		fired = true
		cancel()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			_, err := db.Statement.ConnPool.ExecContext(context.Background(), "SELECT 1")
			if errors.Is(err, sql.ErrTxDone) {
				return
			}
			if time.Now().After(deadline) {
				waitErr = fmt.Errorf("the transaction is still open after the cancellation (last error %v)", err)
				return
			}
		}
	}); err != nil {
		t.Fatalf("register the callback: %v", err)
	}

	removed, err := ctx.DeleteDanglingJoinRows(c)
	if !fired {
		t.Fatal("no delete ran")
	}
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	if !errors.Is(err, context.Canceled) || errors.Is(err, sql.ErrTxDone) {
		t.Errorf("error %v, want the cancellation, not %v", err, sql.ErrTxDone)
	}
	if rest := withoutCancellation(err); rest != nil {
		t.Errorf("the periodic sweep would log %v as a failure", rest)
	}
	if got := removed["resource_tags"]; got != 0 {
		t.Errorf("removed %d, want 0: the batch was rolled back", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != 1 {
		t.Errorf("%d resource_tags rows left, want the 1 the rolled back batch deleted", n)
	}
}

// The keyset walk compares the whole primary key, in its order. resource_tags
// is keyed tag_id first, while JoinTable lists resource_id first (by name).
// Three tags each link the same 400 resource ids, of which two exist: 1194
// dangling rows in three batches, the first ending part way through the second
// tag's rows and the second part way through the third's. A cursor on tag_id
// alone skips the rest of the second tag's rows; one on resource_id alone
// skips the third tag's rows below the cursor's resource id. Every dangling
// row is removed, and the six live links survive.
func TestDanglingJoinRowSweepWalksTheWholeCompositeKey_Postgres(t *testing.T) {
	ctx := newJoinSweepPGContext(t)
	tables, err := models.ManyToManyJoinTables(ctx.db)
	if err != nil {
		t.Fatalf("ManyToManyJoinTables: %v", err)
	}
	var jt models.JoinTable
	for _, table := range tables {
		if table.Name == "resource_tags" {
			jt = table
		}
	}
	cols, err := joinKeyOrder(ctx.db, jt)
	if err != nil {
		t.Fatalf("joinKeyOrder: %v", err)
	}
	if jt.Columns[0].Column != "resource_id" || cols[0].Column != "tag_id" || cols[1].Column != "resource_id" {
		t.Fatalf("resource_tags lists %s, %s and is keyed %s, %s; want resource_id first by name and tag_id first in the key",
			jt.Columns[0].Column, jt.Columns[1].Column, cols[0].Column, cols[1].Column)
	}
	const perTag = 400
	live := []int{150, 300} // offsets from missingJoinRefID of the resources that exist
	for _, off := range live {
		if err := ctx.db.Create(&models.Resource{ID: uint(missingJoinRefID + off), Name: "join-sweep-composite"}).Error; err != nil {
			t.Fatalf("create resource: %v", err)
		}
	}
	var tags []uint
	for i := 0; i < 3; i++ {
		tag := &models.Tag{Name: fmt.Sprintf("join-sweep-composite-%d", i)}
		if err := ctx.db.Create(tag).Error; err != nil {
			t.Fatalf("create tag: %v", err)
		}
		tags = append(tags, tag.ID)
		seedJoinRows(t, ctx, "INSERT INTO resource_tags (resource_id, tag_id) SELECT CAST(? AS BIGINT) + i, CAST(? AS BIGINT) FROM generate_series(0, ?) AS i", missingJoinRefID, tag.ID, perTag-1)
	}
	dangling := int64(len(tags) * (perTag - len(live)))
	if dangling <= 2*danglingJoinRowBatch || perTag-len(live) >= danglingJoinRowBatch {
		t.Fatalf("%d dangling rows, %d a tag: want three batches, each boundary inside a tag", dangling, perTag-len(live))
	}
	var batches int
	danglingJoinRowsBeforeDelete = func(table string) {
		if table == "resource_tags" {
			batches++
		}
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if batches != 3 {
		t.Errorf("%d batches, want 3", batches)
	}
	if got := removed["resource_tags"]; got != dangling {
		t.Errorf("removed %d, want the %d dangling rows", got, dangling)
	}
	type pair struct{ TagID, ResourceID int64 }
	var left []pair
	if err := ctx.db.Raw("SELECT tag_id, resource_id FROM resource_tags ORDER BY tag_id, resource_id").Scan(&left).Error; err != nil {
		t.Fatalf("read resource_tags: %v", err)
	}
	var want []pair
	for _, tag := range tags {
		for _, off := range live {
			want = append(want, pair{int64(tag), int64(missingJoinRefID + off)})
		}
	}
	if fmt.Sprint(left) != fmt.Sprint(want) {
		t.Errorf("rows left %v, want the live links %v", left, want)
	}
}

func TestDanglingJoinRowsFoundAcrossWindows_Postgres(t *testing.T) {
	testDanglingJoinRowsFoundAcrossWindows(t, newJoinSweepPGContext(t))
}

func TestDanglingJoinRowsAcrossBatchesInSmallWindows_Postgres(t *testing.T) {
	withDanglingJoinRowWindow(t, 97)
	testDanglingJoinRowsAcrossBatches(t, newJoinSweepPGContext(t))
}

func TestDanglingJoinRowWindowHoldsWhileItsGapsFill_Postgres(t *testing.T) {
	testDanglingJoinRowWindowHoldsWhileItsGapsFill(t, newJoinSweepPGContext(t))
}

func TestDanglingJoinRowsDenseTableReadOnce_Postgres(t *testing.T) {
	testDanglingJoinRowsDenseTableReadOnce(t, newJoinSweepPGContext(t))
}

func TestDanglingJoinRowsExactMultipleOfWindowsReadOnceEach_Postgres(t *testing.T) {
	testDanglingJoinRowsExactMultipleOfWindowsReadOnceEach(t, newJoinSweepPGContext(t))
}
