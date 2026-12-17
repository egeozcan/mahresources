//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mahresources/models"

	"github.com/jmoiron/sqlx"
	"gorm.io/gorm"
)

func TestDanglingJoinRowsRemovedEverywhere_Postgres(t *testing.T) {
	testDanglingJoinRowsRemovedEverywhere(t, newMassEditPGContext(t))
}

func TestDanglingJoinRowsAcrossBatches_Postgres(t *testing.T) {
	testDanglingJoinRowsAcrossBatches(t, newMassEditPGContext(t))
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
// row at any point, even if something put it back.
func TestDanglingJoinRowRecheckedAtDelete_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	recordJoinRowDeletes(t, ctx)
	testDanglingJoinRowRecheckedAtDelete(t, ctx)
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM join_sweep_deleted WHERE resource_id = ?", missingJoinRefID); n != 0 {
		t.Fatal("the sweep's delete removed the repaired row")
	}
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

func TestDanglingJoinRowSweepRefusesATransaction_Postgres(t *testing.T) {
	testDanglingJoinRowSweepRefusesATransaction(t, newMassEditPGContext(t))
}

func TestDanglingJoinRowSweepLogsAFailureInAStoppedSweep_Postgres(t *testing.T) {
	testDanglingJoinRowSweepLogsAFailureInAStoppedSweep(t, newMassEditPGContext(t))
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
// start, until no other session holds the advisory lock joinSweepGateKey: the
// sweep's delete then waits inside its transaction, after it has locked the
// parent tables and taken its statement snapshot. The returned release lets go
// of the lock the gate waits on, which a session of dsn now holds. The sweep's
// lock_timeout (one second) would end that wait too, so the gate raises it for
// its own wait, past every deadline the tests wait on, and then puts it back.
func gateJoinRowDeletes(t *testing.T, ctx *MahresourcesContext, dsn, table string) (release func()) {
	t.Helper()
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
	ctx := newMassEditPGContext(t)
	note, tag := newDanglingNoteTag(t, ctx)
	var removed, deferred map[string]int64
	var sweepErr error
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
	ctx, dsn := newMassEditPGContextWithDSN(t)
	note, tag := newDanglingNoteTag(t, ctx)
	release := gateJoinRowDeletes(t, ctx, dsn, "note_tags")

	sweep := startJoinSweep(ctx)
	waitForJoinSweepLockWaiter(t, ctx, "l.locktype = 'advisory'", "the sweep's delete waiting at the gate", sweep)
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM pg_locks WHERE relation = 'tags'::regclass AND mode = 'ShareLock' AND granted"); n != 1 {
		t.Fatalf("%d SHARE locks granted on tags, want the sweep's", n)
	}
	recreated := make(chan error, 1)
	go func() {
		recreated <- ctx.db.Save(&models.Tag{ID: tag.ID, Name: tag.Name}).Error
	}()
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
	ctx := newMassEditPGContext(t)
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
	start := time.Now()
	removed, deferred, err := ctx.deleteDanglingJoinRows(c)
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows waited on the open write: %v (after %v)", err, time.Since(start))
	}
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
	ctx := newMassEditPGContext(t)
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
	go func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		removed, deferred, err := ctx.deleteDanglingJoinRows(c)
		sweep <- result{removed, deferred, err}
	}()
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
	ctx := newMassEditPGContext(t)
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

	removed, deferred, err := ctx.deleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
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
	ctx := newMassEditPGContext(t)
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
	ctx := newMassEditPGContext(t)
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
	ctx := newMassEditPGContext(t)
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
// ACCESS EXCLUSIVE lock (ALTER TABLE, VACUUM FULL, a plain REINDEX's table
// lock). It waits at most danglingJoinRowReadLockTimeout: the table fails,
// the error names it, and the sweep goes on to the tables after it.
func TestDanglingJoinRowSweepPassesATableItCannotRead_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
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
// has another key and a resource that exists. Nothing is deleted.
func TestDanglingJoinRowRelinkedWhileTheDeleteWaitsIsKept_Postgres(t *testing.T) {
	ctx, dsn := newMassEditPGContextWithDSN(t)
	tag := &models.Tag{Name: "join-sweep-relinked"}
	res := &models.Resource{Name: "join-sweep-relinked"}
	for _, row := range []any{tag, res} {
		if err := ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 1)
	recordJoinRowDeletes(t, ctx)
	release := gateJoinRowDeletes(t, ctx, dsn, "resource_tags")

	sweep := startJoinSweep(ctx)
	waitForJoinSweepLockWaiter(t, ctx, "l.locktype = 'advisory'", "the sweep's delete waiting at the gate", sweep)
	if err := ctx.db.Exec("UPDATE resource_tags SET resource_id = ? WHERE resource_id = ?", res.ID, missingJoinRefID).Error; err != nil {
		t.Fatalf("relink: %v", err)
	}
	release()

	removed := awaitJoinSweep(t, sweep)
	if got := removed["resource_tags"]; got != 0 {
		t.Errorf("removed %d resource_tags rows, want 0", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ? AND tag_id = ?", res.ID, tag.ID); n != 1 {
		t.Fatal("the relinked row is gone")
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM join_sweep_deleted"); n != 0 {
		t.Fatalf("the sweep's delete removed %d rows", n)
	}
}
