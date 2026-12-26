package application_context

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"testing"
	"time"

	"mahresources/constants"
	"mahresources/models"

	"github.com/jmoiron/sqlx"
	"github.com/spf13/afero"
)

// The join-row sweep removes link rows whose resource, note, group or tag is
// gone (#124's tradeoff in PR #222: Postgres join tables carry no foreign keys,
// so a delete that wins the race against a link insert leaves one behind).
// SQLite join tables created by GORM do have ON DELETE CASCADE foreign keys,
// so on the server's driver, which turns foreign keys on, a dangling row comes
// only from data written with them off: seedJoinRows writes the fixtures' rows
// that way, turning them off for its own statement only. The bodies below run
// on SQLite here and on Postgres in dangling_join_rows_pg_test.go.

// missingJoinRefID is an id no test row has.
const missingJoinRefID = 9_000_001

// danglingJoinFixture holds, per join table, one live row (both sides exist)
// and two dangling rows (left side missing, right side missing).
type danglingJoinFixture struct {
	tables []models.JoinTable
	live   map[string][2]uint
}

// liveJoinRefIDs creates two rows in every table a join column points at and
// returns their ids by table. Each table gets its own id range, so a join
// column checked against the wrong table finds no row there.
func liveJoinRefIDs(t *testing.T, ctx *MahresourcesContext, tag string) map[string][2]uint {
	t.Helper()
	base := map[string]uint{"resources": 1001, "notes": 2001, "groups": 3001, "tags": 4001}
	ids := map[string][2]uint{}
	for table, first := range base {
		for i := uint(0); i < 2; i++ {
			id, name := first+i, fmt.Sprintf("%s-%d", tag, i)
			row := map[string]any{
				"resources": &models.Resource{ID: id, Name: name},
				"notes":     &models.Note{ID: id, Name: name},
				"groups":    &models.Group{ID: id, Name: name},
				"tags":      &models.Tag{ID: id, Name: name},
			}[table]
			if err := ctx.db.Create(row).Error; err != nil {
				t.Fatalf("create %T: %v", row, err)
			}
		}
		ids[table] = [2]uint{first, first + 1}
	}
	if ctx.Config.DbType == constants.DbTypePosgres {
		// An explicit id leaves the sequence behind it.
		for table := range ids {
			if err := ctx.db.Exec(fmt.Sprintf("SELECT setval(pg_get_serial_sequence('%s', 'id'), (SELECT MAX(id) FROM %s))", table, table)).Error; err != nil {
				t.Fatalf("advance the %s sequence: %v", table, err)
			}
		}
	}
	return ids
}

// seedJoinRows runs a statement that writes join rows, which may point at
// rows that do not exist. On SQLite it runs on one pinned connection with
// foreign keys off for that statement only, then puts the setting back: the
// server's driver turns them on and its join tables cascade, so a dangling row
// there comes only from data written with them off. The connections the sweep
// runs on keep the driver's settings.
func seedJoinRows(t *testing.T, ctx *MahresourcesContext, sql string, args ...any) {
	t.Helper()
	if ctx.Config.DbType == constants.DbTypePosgres {
		if err := ctx.db.Exec(sql, args...).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return
	}
	sqlDB, err := ctx.db.DB()
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	bg := context.Background()
	conn, err := sqlDB.Conn(bg)
	if err != nil {
		t.Fatalf("pin a connection: %v", err)
	}
	defer conn.Close()
	var fk int
	if err := conn.QueryRowContext(bg, "PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatalf("read foreign_keys: %v", err)
	}
	if _, err := conn.ExecContext(bg, "PRAGMA foreign_keys = OFF"); err != nil {
		t.Fatalf("foreign_keys off: %v", err)
	}
	defer func() {
		if _, err := conn.ExecContext(bg, fmt.Sprintf("PRAGMA foreign_keys = %d", fk)); err != nil {
			t.Errorf("restore foreign_keys: %v", err)
		}
	}()
	if _, err := conn.ExecContext(bg, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func insertJoinRow(t *testing.T, ctx *MahresourcesContext, jt models.JoinTable, left, right uint) {
	t.Helper()
	seedJoinRows(t, ctx, fmt.Sprintf("INSERT INTO %s (%s, %s) VALUES (?, ?)", jt.Name, jt.Columns[0].Column, jt.Columns[1].Column), left, right)
}

func joinRowExists(t *testing.T, ctx *MahresourcesContext, jt models.JoinTable, left, right uint) bool {
	t.Helper()
	var n int64
	sql := fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s = ? AND %s = ?", jt.Name, jt.Columns[0].Column, jt.Columns[1].Column)
	if err := ctx.db.Raw(sql, left, right).Scan(&n).Error; err != nil {
		t.Fatalf("count %s: %v", jt.Name, err)
	}
	return n > 0
}

// countDanglingSweepRows runs a COUNT(*) query and fails the test if it cannot.
func countDanglingSweepRows(t *testing.T, ctx *MahresourcesContext, sql string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := ctx.db.Raw(sql, args...).Scan(&n).Error; err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// stopJoinSweepAtCleanup ends a sweep a test runs in a goroutine before the
// test's earlier cleanups run (cleanups run last first, so call it once the
// hooks the sweep calls are set, after their restoring cleanups): even on a
// failure it cancels the sweep, runs release (letting go of a writer or gate
// the sweep may be waiting on), and waits for done to close. Without it a
// failed test could leave the sweep calling a hook another test set, or using
// a fixture already closed.
func stopJoinSweepAtCleanup(t *testing.T, cancel context.CancelFunc, done <-chan struct{}, release ...func()) {
	t.Helper()
	t.Cleanup(func() {
		cancel()
		for _, r := range release {
			r()
		}
		select {
		case <-done:
		case <-time.After(time.Minute):
			t.Error("the sweep did not end")
		}
	})
}

// insertDanglingResourceTags links tag to n resource ids from missingJoinRefID
// on, none of which exists.
func insertDanglingResourceTags(t *testing.T, ctx *MahresourcesContext, tag uint, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		seedJoinRows(t, ctx, "INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", missingJoinRefID+i, tag)
	}
}

func newDanglingJoinFixture(t *testing.T, ctx *MahresourcesContext) *danglingJoinFixture {
	t.Helper()
	tables, err := models.ManyToManyJoinTables(ctx.db)
	if err != nil {
		t.Fatalf("ManyToManyJoinTables: %v", err)
	}
	if len(tables) == 0 {
		t.Fatal("no join tables enumerated")
	}
	ids := liveJoinRefIDs(t, ctx, "join-sweep")
	f := &danglingJoinFixture{tables: tables, live: map[string][2]uint{}}
	for _, jt := range tables {
		left, ok := ids[jt.Columns[0].RefTable]
		right, ok2 := ids[jt.Columns[1].RefTable]
		if !ok || !ok2 {
			t.Fatalf("%s points at %s and %s; the fixture creates no rows there", jt.Name, jt.Columns[0].RefTable, jt.Columns[1].RefTable)
		}
		// Different rows on each side, so a table joining a model to itself
		// gets a real link, not a self-link.
		live := [2]uint{left[0], right[1]}
		f.live[jt.Name] = live
		insertJoinRow(t, ctx, jt, live[0], live[1])
		insertJoinRow(t, ctx, jt, missingJoinRefID, live[1])
		insertJoinRow(t, ctx, jt, live[0], missingJoinRefID)
	}
	return f
}

// testDanglingJoinRowsRemovedEverywhere: in every join table, a row missing
// either side is deleted and counted, and a row with both sides is kept.
func testDanglingJoinRowsRemovedEverywhere(t *testing.T, ctx *MahresourcesContext) {
	f := newDanglingJoinFixture(t, ctx)
	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	for _, jt := range f.tables {
		live := f.live[jt.Name]
		if got := removed[jt.Name]; got != 2 {
			t.Errorf("%s: removed %d, want 2", jt.Name, got)
		}
		if !joinRowExists(t, ctx, jt, live[0], live[1]) {
			t.Errorf("%s: the live row (%d, %d) was deleted", jt.Name, live[0], live[1])
		}
		if joinRowExists(t, ctx, jt, missingJoinRefID, live[1]) {
			t.Errorf("%s: the row missing its %s survived", jt.Name, jt.Columns[0].Column)
		}
		if joinRowExists(t, ctx, jt, live[0], missingJoinRefID) {
			t.Errorf("%s: the row missing its %s survived", jt.Name, jt.Columns[1].Column)
		}
	}

	var entries []models.LogEntry
	if err := ctx.db.Where("entity_type = ?", "join_row").Find(&entries).Error; err != nil {
		t.Fatalf("read log: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d join_row log entries, want 1", len(entries))
	}
	want := fmt.Sprintf("Removed %d dangling join rows", 2*len(f.tables))
	if entries[0].Message != want {
		t.Errorf("log message %q, want %q", entries[0].Message, want)
	}
	if entries[0].Action != models.LogActionSystem {
		t.Errorf("log action %q, want %q", entries[0].Action, models.LogActionSystem)
	}
	var details map[string]int64
	if err := json.Unmarshal(entries[0].Details, &details); err != nil {
		t.Fatalf("decode log details %s: %v", entries[0].Details, err)
	}
	if len(details) != len(f.tables) {
		t.Errorf("log details %v, want one count per join table", details)
	}
	for _, jt := range f.tables {
		if details[jt.Name] != 2 {
			t.Errorf("log details give %s %d, want 2", jt.Name, details[jt.Name])
		}
	}

	// A second sweep finds nothing and logs nothing.
	removed, err = ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if len(removed) != 0 {
		t.Errorf("second sweep removed %v, want nothing", removed)
	}
	var n int64
	if err := ctx.db.Model(&models.LogEntry{}).Where("entity_type = ?", "join_row").Count(&n).Error; err != nil {
		t.Fatalf("count log entries: %v", err)
	}
	if n != 1 {
		t.Errorf("an empty sweep wrote a log entry (%d entries)", n)
	}
}

// testDanglingJoinRowsAcrossBatches: more dangling rows than one batch are all
// removed in one call, a batch of at most danglingJoinRowBatch rows at a time.
func testDanglingJoinRowsAcrossBatches(t *testing.T, ctx *MahresourcesContext) {
	tag := &models.Tag{Name: "join-sweep-batches"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	total := danglingJoinRowBatch*2 + 7
	insertDanglingResourceTags(t, ctx, tag.ID, total)
	var before []int64
	danglingJoinRowsBeforeDelete = func(table string) {
		if table == "resource_tags" {
			before = append(before, countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"))
		}
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != int64(total) {
		t.Fatalf("removed %d, want %d", got, total)
	}
	want := []int64{int64(total), int64(total - danglingJoinRowBatch), int64(total - 2*danglingJoinRowBatch)}
	if fmt.Sprint(before) != fmt.Sprint(want) {
		t.Errorf("rows left before each delete: %v, want %v (one delete of at most %d rows a batch)", before, want, danglingJoinRowBatch)
	}
	if left := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); left != 0 {
		t.Fatalf("%d rows left", left)
	}
}

// testDanglingJoinRowsPastARepairedFullBatch: a full batch whose rows all stop
// being dangling between the read and the delete removes nothing, and the
// sweep still goes on to the rows after it.
func testDanglingJoinRowsPastARepairedFullBatch(t *testing.T, ctx *MahresourcesContext) {
	tag := &models.Tag{Name: "join-sweep-repaired"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, danglingJoinRowBatch+1)
	hooked := false
	danglingJoinRowsBeforeDelete = func(table string) {
		if table != "resource_tags" || hooked {
			return
		}
		hooked = true
		// The first batch in key order: one tag, so the lowest resource ids.
		repaired := make([]models.Resource, danglingJoinRowBatch)
		for i := range repaired {
			repaired[i] = models.Resource{ID: uint(missingJoinRefID + i), Name: "join-sweep-repaired"}
		}
		if err := ctx.db.CreateInBatches(repaired, 100).Error; err != nil {
			t.Errorf("create the missing resources: %v", err)
		}
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if !hooked {
		t.Fatal("the delete was never reached")
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Errorf("removed %d, want the one row after the repaired batch", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ?", missingJoinRefID+danglingJoinRowBatch); n != 0 {
		t.Error("the dangling row after the repaired batch survived")
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != danglingJoinRowBatch {
		t.Errorf("%d rows left, want the %d repaired ones", n, danglingJoinRowBatch)
	}
}

// seedDanglingNoteTags writes, in one statement, n note_tags rows with note
// ids first to first+n-1 and tag id first, none of which exists.
func seedDanglingNoteTags(t *testing.T, ctx *MahresourcesContext, first, n int) {
	t.Helper()
	seedJoinRows(t, ctx, "WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < ?) INSERT INTO note_tags (note_id, tag_id) SELECT CAST(? AS BIGINT) + i, CAST(? AS BIGINT) FROM n", n-1, first, first)
}

// testDanglingJoinRowSweepLeavesRowsWrittenAheadOfItsCursor: a table is walked
// up to the last row it held when the sweep started it; rows written after
// that wait for the next sweep. Here each delete in note_tags is preceded by a
// full batch of new dangling rows ahead of the cursor (note and tag ids above
// every row there, so later in either key order, and later rowids). Without the
// bound each new batch fills the next read, and the sweep never reaches
// resource_tags; the hook stops adding after appendCap batches, so that shows
// as appendCap batches instead of one.
func testDanglingJoinRowSweepLeavesRowsWrittenAheadOfItsCursor(t *testing.T, ctx *MahresourcesContext) {
	tables, err := models.ManyToManyJoinTables(ctx.db)
	if err != nil {
		t.Fatalf("ManyToManyJoinTables: %v", err)
	}
	order := map[string]int{}
	for i, jt := range tables {
		order[jt.Name] = i
	}
	if order["note_tags"] >= order["resource_tags"] {
		t.Fatalf("join tables %v, want note_tags before resource_tags", tables)
	}
	tag := &models.Tag{Name: "join-sweep-ahead"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 1)
	// A full batch, so the walk reads note_tags again after it.
	seedDanglingNoteTags(t, ctx, missingJoinRefID, danglingJoinRowBatch)
	const appendCap = 10
	appended := 0
	danglingJoinRowsBeforeDelete = func(table string) {
		if table != "note_tags" || appended == appendCap {
			return
		}
		appended++
		seedDanglingNoteTags(t, ctx, missingJoinRefID+appended*100_000, danglingJoinRowBatch)
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if appended != 1 {
		t.Errorf("note_tags was read in %d full batches, want 1: the walk went on into rows written after it started the table", appended)
	}
	if got := removed["note_tags"]; got != danglingJoinRowBatch {
		t.Errorf("removed %d note_tags rows, want the %d there when the table started", got, danglingJoinRowBatch)
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Errorf("removed %d resource_tags rows, want 1", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM note_tags"); n != int64(appended*danglingJoinRowBatch) {
		t.Errorf("%d note_tags rows left, want the %d written during the sweep", n, appended*danglingJoinRowBatch)
	}

	danglingJoinRowsBeforeDelete = nil
	removed, err = ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["note_tags"]; got != int64(appended*danglingJoinRowBatch) {
		t.Errorf("the next sweep removed %d note_tags rows, want the %d written during the first", got, appended*danglingJoinRowBatch)
	}
}

func TestDanglingJoinRowSweepLeavesRowsWrittenAheadOfItsCursor(t *testing.T) {
	testDanglingJoinRowSweepLeavesRowsWrittenAheadOfItsCursor(t, createTestContext(t))
}

func TestDanglingJoinRowSweepLeavesRowsWrittenAheadOfItsCursor_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowSweepLeavesRowsWrittenAheadOfItsCursor(t, newProductionSQLiteJoinSweepContext(t))
}

// testDanglingJoinRowSweepContinuesPastAFailingTable: a table the sweep cannot
// read does not stop it from cleaning the tables after it, and the error names
// that table.
func testDanglingJoinRowSweepContinuesPastAFailingTable(t *testing.T, ctx *MahresourcesContext) {
	tag := &models.Tag{Name: "join-sweep-failing-table"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 1)
	// The first join table by name; resource_tags comes after it.
	if err := ctx.db.Exec("DROP TABLE group_related_groups").Error; err != nil {
		t.Fatalf("drop table: %v", err)
	}

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err == nil || !strings.Contains(err.Error(), "group_related_groups") {
		t.Errorf("error %v, want one naming group_related_groups", err)
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Errorf("removed %d from resource_tags, want 1", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != 0 {
		t.Errorf("%d resource_tags rows left, want 0", n)
	}
}

// testDanglingJoinRowSweepStopsOnCancel: a sweep cancelled part way stops,
// returns what it removed so far and the cancellation, and writes no /logs
// entry, whose insert would ignore the cancellation and could outlive shutdown.
// It is cancelled in a table in the middle of the list, and no table after it
// is started.
func testDanglingJoinRowSweepStopsOnCancel(t *testing.T, ctx *MahresourcesContext) {
	f := newDanglingJoinFixture(t, ctx)
	if len(f.tables) < 4 {
		t.Fatalf("%d join tables, want a table in the middle to cancel in", len(f.tables))
	}
	const cancelAt = 2
	c, cancel := context.WithCancel(context.Background())
	defer cancel()
	var started []string
	danglingJoinRowsTableStart = func(table string) { started = append(started, table) }
	danglingJoinRowsBeforeDelete = func(table string) {
		if table == f.tables[cancelAt].Name {
			cancel()
		}
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete, danglingJoinRowsTableStart = nil, nil })

	removed, err := ctx.DeleteDanglingJoinRows(c)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error %v, want the cancellation", err)
	}
	var want []string
	for _, jt := range f.tables[:cancelAt+1] {
		want = append(want, jt.Name)
	}
	if fmt.Sprint(started) != fmt.Sprint(want) {
		t.Errorf("tables started %v, want %v and none after the cancellation", started, want)
	}
	for i, jt := range f.tables {
		got, ok := removed[jt.Name]
		switch {
		case i < cancelAt && got != 2:
			t.Errorf("removed %d from %s before the cancellation, want 2", got, jt.Name)
		case i >= cancelAt && ok:
			t.Errorf("removed %d from %s after the cancellation", got, jt.Name)
		}
	}
	var n int64
	if err := ctx.db.Model(&models.LogEntry{}).Where("entity_type = ?", "join_row").Count(&n).Error; err != nil {
		t.Fatalf("count log entries: %v", err)
	}
	if n != 0 {
		t.Errorf("a cancelled sweep wrote %d log entries", n)
	}
}

// testDanglingJoinRowSweepRefusesATransaction: the sweep runs its own
// transactions, so called on a context bound to a transaction (WithTransaction)
// it returns an error and touches nothing. Inside one, GORM's Transaction is a
// savepoint that keeps the outer transaction's isolation and snapshot.
func testDanglingJoinRowSweepRefusesATransaction(t *testing.T, ctx *MahresourcesContext) {
	tag := &models.Tag{Name: "join-sweep-in-transaction"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 1)
	var removed map[string]int64
	var sweepErr error
	if err := ctx.WithTransaction(func(tx *MahresourcesContext) error {
		removed, sweepErr = tx.DeleteDanglingJoinRows(context.Background())
		return nil
	}); err != nil {
		t.Fatalf("transaction: %v", err)
	}
	if !errors.Is(sweepErr, errDanglingJoinRowSweepInTransaction) {
		t.Errorf("error %v, want %v", sweepErr, errDanglingJoinRowSweepInTransaction)
	}
	if len(removed) != 0 {
		t.Errorf("removed %v inside a transaction, want nothing", removed)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != 1 {
		t.Errorf("%d resource_tags rows left, want the dangling row untouched", n)
	}
}

// testDanglingJoinRowSweepLogsAFailureInAStoppedSweep: a table that failed
// earlier in a sweep that shutdown then interrupted is still logged; the
// cancellation itself is not.
func testDanglingJoinRowSweepLogsAFailureInAStoppedSweep(t *testing.T, ctx *MahresourcesContext) {
	prev := danglingJoinRowSweepFirstRun
	danglingJoinRowSweepFirstRun = 10 * time.Millisecond
	t.Cleanup(func() { danglingJoinRowSweepFirstRun = prev })
	tag := &models.Tag{Name: "join-sweep-stopped-failure"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 1)
	// The first join table by name; resource_tags comes after it.
	if err := ctx.db.Exec("DROP TABLE group_related_groups").Error; err != nil {
		t.Fatalf("drop table: %v", err)
	}
	stop, cancel := context.WithCancel(context.Background())
	danglingJoinRowsBeforeDelete = func(table string) {
		if table == "resource_tags" {
			cancel()
		}
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })
	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(previous) })

	done := ctx.StartDanglingJoinRowSweep(stop, time.Hour)
	stopJoinSweepAtCleanup(t, cancel, done)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the sweep did not stop after cancellation")
	}
	log.SetOutput(previous)
	out := logged.String()
	if !strings.Contains(out, "group_related_groups") {
		t.Errorf("log %q, want the failure of group_related_groups", out)
	}
	if strings.Contains(out, "context canceled") {
		t.Errorf("log %q reports the cancellation", out)
	}
}

// testDanglingJoinRowRecheckedAtDelete: a row the read found dangling is
// deleted only if a side is still missing when the delete runs. Here the
// missing resource appears (with that id) between the read and the delete; a
// second row in the same batch stays dangling and is deleted.
func testDanglingJoinRowRecheckedAtDelete(t *testing.T, ctx *MahresourcesContext) {
	tag := &models.Tag{Name: "join-sweep-recheck"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 2)
	hooked := false
	danglingJoinRowsBeforeDelete = func(table string) {
		if table != "resource_tags" || hooked {
			return
		}
		hooked = true
		if err := ctx.db.Create(&models.Resource{ID: missingJoinRefID, Name: "join-sweep-reappeared"}).Error; err != nil {
			t.Errorf("create the missing resource: %v", err)
		}
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if !hooked {
		t.Fatal("the read did not report the dangling row, so the delete was never reached")
	}
	if got := removed["resource_tags"]; got != 1 {
		t.Fatalf("removed %d rows, want only the row still dangling", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ? AND tag_id = ?", missingJoinRefID, tag.ID); n != 1 {
		t.Fatal("the delete removed a row whose resource exists by then")
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ?", missingJoinRefID+1); n != 0 {
		t.Fatal("the row still dangling survived")
	}
}

func waitForJoinRowCount(t *testing.T, ctx *MahresourcesContext, want int64, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int64
		err := ctx.db.Raw("SELECT COUNT(*) FROM resource_tags").Scan(&n).Error
		if err == nil && n == want {
			return
		}
		if time.Now().After(deadline) {
			if err != nil {
				t.Fatalf("%s: count resource_tags: %v", what, err)
			}
			t.Fatalf("%s: %d rows, want %d", what, n, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// testDanglingJoinRowSweepRunsPeriodically: the started sweep removes a row on
// its first run and a row inserted later on a following one.
func testDanglingJoinRowSweepRunsPeriodically(t *testing.T, ctx *MahresourcesContext) {
	prev := danglingJoinRowSweepFirstRun
	danglingJoinRowSweepFirstRun = 10 * time.Millisecond
	t.Cleanup(func() { danglingJoinRowSweepFirstRun = prev })

	tag := &models.Tag{Name: "join-sweep-periodic"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insert := func(resourceID int) {
		seedJoinRows(t, ctx, "INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", resourceID, tag.ID)
	}
	insert(missingJoinRefID)
	stop, cancel := context.WithCancel(context.Background())
	done := ctx.StartDanglingJoinRowSweep(stop, 20*time.Millisecond)
	stopJoinSweepAtCleanup(t, cancel, done)
	waitForJoinRowCount(t, ctx, 0, "after the first sweep")
	insert(missingJoinRefID + 1)
	waitForJoinRowCount(t, ctx, 0, "after a later sweep")
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the sweep did not stop after cancellation")
	}
}

func TestDanglingJoinRowsRemovedEverywhere(t *testing.T) {
	testDanglingJoinRowsRemovedEverywhere(t, createTestContext(t))
}

func TestDanglingJoinRowsAcrossBatches(t *testing.T) {
	testDanglingJoinRowsAcrossBatches(t, createTestContext(t))
}

func TestDanglingJoinRowsPastARepairedFullBatch(t *testing.T) {
	testDanglingJoinRowsPastARepairedFullBatch(t, createTestContext(t))
}

func TestDanglingJoinRowSweepContinuesPastAFailingTable(t *testing.T) {
	testDanglingJoinRowSweepContinuesPastAFailingTable(t, createTestContext(t))
}

func TestDanglingJoinRowSweepStopsOnCancel(t *testing.T) {
	testDanglingJoinRowSweepStopsOnCancel(t, createTestContext(t))
}

func TestDanglingJoinRowSweepRefusesATransaction(t *testing.T) {
	testDanglingJoinRowSweepRefusesATransaction(t, createTestContext(t))
}

func TestDanglingJoinRowSweepRefusesATransaction_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowSweepRefusesATransaction(t, newProductionSQLiteJoinSweepContext(t))
}

func TestDanglingJoinRowSweepLogsAFailureInAStoppedSweep(t *testing.T) {
	testDanglingJoinRowSweepLogsAFailureInAStoppedSweep(t, createTestContext(t))
}

func TestDanglingJoinRowRecheckedAtDelete(t *testing.T) {
	testDanglingJoinRowRecheckedAtDelete(t, createTestContext(t))
}

// testDanglingJoinRowsWithNullKeysRemovedInBatches: SQLite lets a composite
// primary key column hold NULL, and a NULL key points at no row, so the row is
// dangling. Such rows go in the same bounded batches as any other: no delete
// removes more than danglingJoinRowBatch rows.
func testDanglingJoinRowsWithNullKeysRemovedInBatches(t *testing.T, ctx *MahresourcesContext) {
	tag := &models.Tag{Name: "join-sweep-null"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	total := danglingJoinRowBatch*2 + 7
	seedJoinRows(t, ctx, "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?) INSERT INTO resource_tags (resource_id, tag_id) SELECT NULL, ? FROM n", total, tag.ID)
	var before []int64
	danglingJoinRowsBeforeDelete = func(table string) {
		if table == "resource_tags" {
			before = append(before, countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"))
		}
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != int64(total) {
		t.Errorf("removed %d, want %d", got, total)
	}
	want := []int64{int64(total), int64(total - danglingJoinRowBatch), int64(total - 2*danglingJoinRowBatch)}
	if fmt.Sprint(before) != fmt.Sprint(want) {
		t.Errorf("rows left before each delete: %v, want %v (one delete of at most %d rows a batch)", before, want, danglingJoinRowBatch)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != 0 {
		t.Errorf("%d rows left, want 0", n)
	}
}

// testDanglingJoinRowWithMalformedKeyRemoved: SQLite join tables are not
// STRICT, so a key column can hold text. A key that is no id points at no row:
// that row is removed with the table's other dangling rows, and the live row
// stays.
func testDanglingJoinRowWithMalformedKeyRemoved(t *testing.T, ctx *MahresourcesContext) {
	tag := &models.Tag{Name: "join-sweep-malformed"}
	res := &models.Resource{Name: "join-sweep-malformed"}
	for _, row := range []any{tag, res} {
		if err := ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	seedJoinRows(t, ctx, "INSERT INTO resource_tags (resource_id, tag_id) VALUES ('bad', ?)", tag.ID)
	seedJoinRows(t, ctx, "INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", missingJoinRefID, tag.ID)
	seedJoinRows(t, ctx, "INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", res.ID, tag.ID)

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != 2 {
		t.Errorf("removed %d, want 2", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != 1 {
		t.Errorf("%d rows left, want only the live one", n)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ? AND tag_id = ?", res.ID, tag.ID); n != 1 {
		t.Error("the live row was deleted")
	}
}

func TestDanglingJoinRowsWithNullKeysRemovedInBatches(t *testing.T) {
	testDanglingJoinRowsWithNullKeysRemovedInBatches(t, createTestContext(t))
}

func TestDanglingJoinRowWithMalformedKeyRemoved(t *testing.T) {
	testDanglingJoinRowWithMalformedKeyRemoved(t, createTestContext(t))
}

// newProductionSQLiteJoinSweepContext builds a context on the server's own
// SQLite driver (openProductionSQLiteFile: a WAL file, foreign_keys on,
// busy_timeout, transactions that begin IMMEDIATE), whose join tables carry
// cascading foreign keys. createTestContext opens the plain driver instead.
func newProductionSQLiteJoinSweepContext(t *testing.T) *MahresourcesContext {
	t.Helper()
	ctx, _ := newProductionSQLiteJoinSweepContextAt(t)
	return ctx
}

// newProductionSQLiteJoinSweepContextAt is newProductionSQLiteJoinSweepContext
// that also returns the database file's path.
func newProductionSQLiteJoinSweepContextAt(t *testing.T) (*MahresourcesContext, string) {
	t.Helper()
	db, path := openProductionSQLiteFile(t)
	if err := db.AutoMigrate(
		&models.Resource{}, &models.Note{}, &models.Tag{}, &models.Group{},
		&models.Category{}, &models.NoteType{}, &models.TemplateRevision{},
		&models.ResourceCategory{}, &models.Series{}, &models.LogEntry{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var fk int
	if err := db.Raw("PRAGMA foreign_keys").Scan(&fk).Error; err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d (%v), want the driver's 1", fk, err)
	}
	if err := db.Create(&models.ResourceCategory{ID: 1, Name: "Default"}).Error; err != nil {
		t.Fatalf("create the default resource category: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	ctx := NewMahresourcesContext(afero.NewMemMapFs(), db, sqlx.NewDb(sqlDB, "sqlite3"), &MahresourcesConfig{DbType: constants.DbTypeSqlite})
	cleanupMahresourcesTestContext(t, ctx)
	return ctx, path
}

func TestDanglingJoinRowsRemovedEverywhere_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowsRemovedEverywhere(t, newProductionSQLiteJoinSweepContext(t))
}

func TestDanglingJoinRowRecheckedAtDelete_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowRecheckedAtDelete(t, newProductionSQLiteJoinSweepContext(t))
}

func TestDanglingJoinRowsWithNullKeysRemovedInBatches_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowsWithNullKeysRemovedInBatches(t, newProductionSQLiteJoinSweepContext(t))
}

func TestDanglingJoinRowWithMalformedKeyRemoved_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowWithMalformedKeyRemoved(t, newProductionSQLiteJoinSweepContext(t))
}

// The sweep runs beside the test's own reads and writes, so these tests need the
// server's SQLite driver: see docs/architecture/sqlite-transactions.md.
func TestDanglingJoinRowSweepRunsPeriodically(t *testing.T) {
	testDanglingJoinRowSweepRunsPeriodically(t, newProductionSQLiteJoinSweepContext(t))
}

// An interval shorter than the first-run delay starts the first sweep after
// one interval: with the production delay of minutes and an interval of 50 ms,
// the row is gone within seconds, and the sweep stops on cancellation.
func TestDanglingJoinRowSweepFirstRunWaitsAtMostOneInterval(t *testing.T) {
	ctx := newProductionSQLiteJoinSweepContext(t)
	if danglingJoinRowSweepFirstRun < time.Minute {
		t.Fatalf("first-run delay %v, want the production delay of minutes", danglingJoinRowSweepFirstRun)
	}
	tag := &models.Tag{Name: "join-sweep-first-run"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	insertDanglingResourceTags(t, ctx, tag.ID, 1)
	stop, cancel := context.WithCancel(context.Background())
	done := ctx.StartDanglingJoinRowSweep(stop, 50*time.Millisecond)
	stopJoinSweepAtCleanup(t, cancel, done)
	waitForJoinRowCount(t, ctx, 0, "after the first sweep")
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the sweep did not stop after cancellation")
	}
}

// An interval of 0 turns the sweep off: it returns a closed channel and never
// touches the table.
func TestDanglingJoinRowSweepDisabledByZeroInterval(t *testing.T) {
	ctx := createTestContext(t)
	prev := danglingJoinRowSweepFirstRun
	danglingJoinRowSweepFirstRun = time.Millisecond
	t.Cleanup(func() { danglingJoinRowSweepFirstRun = prev })

	tag := &models.Tag{Name: "join-sweep-off"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	if err := ctx.db.Exec("INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", missingJoinRefID, tag.ID).Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	done := ctx.StartDanglingJoinRowSweep(context.Background(), 0)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("a disabled sweep returned an open channel")
	}
	time.Sleep(50 * time.Millisecond)
	waitForJoinRowCount(t, ctx, 1, "with the sweep off")
}

// testDanglingJoinRowsAtNonPositiveRowidsRemoved: SQLite gives a row a positive
// rowid unless the insert names one, and an insert may name zero, a negative
// rowid or the smallest int64. The walk starts below all of them.
func testDanglingJoinRowsAtNonPositiveRowidsRemoved(t *testing.T, ctx *MahresourcesContext) {
	tag := &models.Tag{Name: "join-sweep-rowids"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	rowids := []int64{math.MinInt64, -1, 0, 1}
	for i, rowid := range rowids {
		seedJoinRows(t, ctx, "INSERT INTO resource_tags (rowid, resource_id, tag_id) VALUES (?, ?, ?)", rowid, missingJoinRefID+i, tag.ID)
	}

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != int64(len(rowids)) {
		t.Errorf("removed %d, want %d", got, len(rowids))
	}
	var left []int64
	if err := ctx.db.Raw("SELECT rowid FROM resource_tags ORDER BY rowid").Scan(&left).Error; err != nil {
		t.Fatalf("read rowids: %v", err)
	}
	if len(left) != 0 {
		t.Errorf("rows at rowids %v survived", left)
	}
}

func TestDanglingJoinRowsAtNonPositiveRowidsRemoved_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowsAtNonPositiveRowidsRemoved(t, newProductionSQLiteJoinSweepContext(t))
}

// testDanglingJoinRowLiveAtAReusedRowidKept: SQLite gives a new row the
// highest rowid plus one, so a row inserted once the highest-rowid row is gone
// takes that row's rowid. Here, between the read and the delete, the dangling
// row read at the highest rowid is unlinked and a live link is written, which
// takes its rowid. The delete names rowids, so it reaches the live link, and
// its recheck keeps it.
func testDanglingJoinRowLiveAtAReusedRowidKept(t *testing.T, ctx *MahresourcesContext) {
	tag := &models.Tag{Name: "join-sweep-reused-rowid"}
	res := &models.Resource{Name: "join-sweep-reused-rowid"}
	for _, row := range []any{tag, res} {
		if err := ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	seedJoinRows(t, ctx, "INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", missingJoinRefID, tag.ID)
	read := countDanglingSweepRows(t, ctx, "SELECT rowid FROM resource_tags WHERE resource_id = ?", missingJoinRefID)
	var reused int64
	hooked := false
	danglingJoinRowsBeforeDelete = func(table string) {
		if table != "resource_tags" || hooked {
			return
		}
		hooked = true
		if err := ctx.db.Exec("DELETE FROM resource_tags WHERE resource_id = ?", missingJoinRefID).Error; err != nil {
			t.Errorf("unlink: %v", err)
		}
		if err := ctx.db.Exec("INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", res.ID, tag.ID).Error; err != nil {
			t.Errorf("link: %v", err)
		}
		reused = countDanglingSweepRows(t, ctx, "SELECT rowid FROM resource_tags WHERE resource_id = ?", res.ID)
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if !hooked {
		t.Fatal("the delete was never reached")
	}
	if reused != read {
		t.Fatalf("the live link has rowid %d, want the dangling row's %d", reused, read)
	}
	if got := removed["resource_tags"]; got != 0 {
		t.Errorf("removed %d, want 0", got)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ? AND tag_id = ?", res.ID, tag.ID); n != 1 {
		t.Fatal("the delete removed the live link at the reused rowid")
	}
}

func TestDanglingJoinRowLiveAtAReusedRowidKept(t *testing.T) {
	testDanglingJoinRowLiveAtAReusedRowidKept(t, createTestContext(t))
}

func TestDanglingJoinRowLiveAtAReusedRowidKept_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowLiveAtAReusedRowidKept(t, newProductionSQLiteJoinSweepContext(t))
}

// testDanglingJoinRowSweepWaitsForAnOpenSQLiteWriter: another connection has a
// transaction open (BEGIN IMMEDIATE, so it holds the writer lock) that creates
// the resource a dangling row points at, with that row's id. The sweep's read
// does not see the uncommitted resource, so the row is in the batch; its delete
// then waits for the writer lock (busy_timeout, 10 s on the server's driver)
// and runs once the writer ends. If the writer commits, the row is a live link
// and survives; if it rolls back, the row is still dangling and is removed.
func testDanglingJoinRowSweepWaitsForAnOpenSQLiteWriter(t *testing.T, commit bool) {
	ctx, path := newProductionSQLiteJoinSweepContextAt(t)
	tag := &models.Tag{Name: "join-sweep-open-writer"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	seedJoinRows(t, ctx, "INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", missingJoinRefID, tag.ID)

	other, _, err := models.CreateDatabaseConnection(constants.DbTypeSqlite, "file:"+path+"?_journal_mode=WAL", "", 0)
	if err != nil {
		t.Fatalf("open the writer's connection: %v", err)
	}
	otherDB, err := other.DB()
	if err != nil {
		t.Fatalf("writer pool: %v", err)
	}
	t.Cleanup(func() { otherDB.Close() })
	writer := other.Begin()
	if writer.Error != nil {
		t.Fatalf("begin: %v", writer.Error)
	}
	t.Cleanup(func() { writer.Rollback() })
	if err := writer.Create(&models.Resource{ID: missingJoinRefID, Name: "join-sweep-open-writer"}).Error; err != nil {
		t.Fatalf("create the missing resource: %v", err)
	}

	reached := make(chan struct{})
	danglingJoinRowsBeforeDelete = func(table string) {
		if table == "resource_tags" {
			close(reached)
		}
	}
	t.Cleanup(func() { danglingJoinRowsBeforeDelete = nil })
	type result struct {
		removed map[string]int64
		err     error
	}
	sweep := make(chan result, 1)
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		removed, err := ctx.DeleteDanglingJoinRows(c)
		sweep <- result{removed, err}
	}()
	stopJoinSweepAtCleanup(t, cancel, done, func() { writer.Rollback() })
	select {
	case <-reached:
	case r := <-sweep:
		t.Fatalf("the sweep returned (%v, %v) before its delete", r.removed, r.err)
	case <-time.After(10 * time.Second):
		t.Fatal("the sweep never reached its delete")
	}
	// The delete cannot finish while the writer holds the lock, and its
	// busy_timeout is far longer than this.
	select {
	case r := <-sweep:
		t.Fatalf("the sweep returned (%v, %v) while the writer was open", r.removed, r.err)
	case <-time.After(300 * time.Millisecond):
	}
	end := writer.Rollback
	if commit {
		end = writer.Commit
	}
	if err := end().Error; err != nil {
		t.Fatalf("end the writer: %v", err)
	}

	var r result
	select {
	case r = <-sweep:
	case <-time.After(20 * time.Second):
		t.Fatal("the sweep never returned")
	}
	if r.err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", r.err)
	}
	want := int64(1)
	if commit {
		want = 0
	}
	if got := r.removed["resource_tags"]; got != want {
		t.Errorf("removed %d, want %d", got, want)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id = ? AND tag_id = ?", missingJoinRefID, tag.ID); n != 1-want {
		t.Errorf("%d rows left, want %d", n, 1-want)
	}
}

func TestDanglingJoinRowSweepKeepsALinkAnOpenSQLiteWriterCommits_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowSweepWaitsForAnOpenSQLiteWriter(t, true)
}

func TestDanglingJoinRowSweepRemovesARowAnOpenSQLiteWriterRollsBack_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowSweepWaitsForAnOpenSQLiteWriter(t, false)
}

// withDanglingJoinRowWindow shrinks the sweep's read window for one test.
func withDanglingJoinRowWindow(t *testing.T, rows int) {
	t.Helper()
	previous := danglingJoinRowWindow
	danglingJoinRowWindow = rows
	t.Cleanup(func() { danglingJoinRowWindow = previous })
}

// testDanglingJoinRowsFoundAcrossWindows: in a table with few dangling rows
// among many live ones, no read covers more than a window of rows. 1,000
// resource_tags rows, one in a hundred dangling, read in windows of 40 rows:
// at least 25 reads, where an unwindowed walk reads the whole table in one,
// since it stops early only on a full batch. The ten rows the windows find are
// still deleted together, in one batch, and the live rows are kept.
func testDanglingJoinRowsFoundAcrossWindows(t *testing.T, ctx *MahresourcesContext) {
	const total, every, window = 1000, 100, 40
	withDanglingJoinRowWindow(t, window)
	tag := &models.Tag{Name: "join-sweep-windows"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	const first = 5_000_001
	var live []models.Resource
	for i := 0; i < total; i++ {
		if i%every != 0 {
			live = append(live, models.Resource{ID: uint(first + i), Name: "join-sweep-windows"})
		}
	}
	if err := ctx.db.CreateInBatches(live, 200).Error; err != nil {
		t.Fatalf("create resources: %v", err)
	}
	// One statement in resource id order, so rowid order (SQLite) and key
	// order (PostgreSQL, tag first) agree: the dangling rows are spread evenly.
	seedJoinRows(t, ctx, "WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < ?) INSERT INTO resource_tags (resource_id, tag_id) SELECT CAST(? AS BIGINT) + i, CAST(? AS BIGINT) FROM n", total-1, first, tag.ID)
	var reads, deletes int
	danglingJoinRowsBeforeRead = func(table string) {
		if table == "resource_tags" {
			reads++
		}
	}
	danglingJoinRowsBeforeDelete = func(table string) {
		if table == "resource_tags" {
			deletes++
		}
	}
	t.Cleanup(func() { danglingJoinRowsBeforeRead, danglingJoinRowsBeforeDelete = nil, nil })

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if got, want := removed["resource_tags"], int64(total/every); got != want {
		t.Errorf("removed %d, want %d", got, want)
	}
	if reads < total/window {
		t.Errorf("%d reads, want at least %d: a read covered more than %d rows", reads, total/window, window)
	}
	if deletes != 1 {
		t.Errorf("%d deletes, want 1: the windows' rows make one batch", deletes)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != int64(len(live)) {
		t.Errorf("%d rows left, want the %d live ones", n, len(live))
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id IN (SELECT id FROM resources)"); n != int64(len(live)) {
		t.Errorf("%d live rows left, want %d", n, len(live))
	}
}

func TestDanglingJoinRowsFoundAcrossWindows(t *testing.T) {
	testDanglingJoinRowsFoundAcrossWindows(t, createTestContext(t))
}

func TestDanglingJoinRowsFoundAcrossWindows_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowsFoundAcrossWindows(t, newProductionSQLiteJoinSweepContext(t))
}

// A window smaller than a batch, and not a divisor of one: the batches are
// still danglingJoinRowBatch rows each, filled across window boundaries and,
// when a batch fills, part way through a window.
func TestDanglingJoinRowsAcrossBatchesInSmallWindows(t *testing.T) {
	withDanglingJoinRowWindow(t, 97)
	testDanglingJoinRowsAcrossBatches(t, createTestContext(t))
}

func TestDanglingJoinRowsWithNullKeysRemovedInSmallWindows(t *testing.T) {
	withDanglingJoinRowWindow(t, 97)
	testDanglingJoinRowsWithNullKeysRemovedInBatches(t, createTestContext(t))
}

// testDanglingJoinRowWindowHoldsWhileItsGapsFill: a window bounds the rows one
// read examines even when rows are written into its key range just before the
// read. resource_tags holds eight dangling rows a thousand keys apart (rowids
// on SQLite, resource ids under one tag on PostgreSQL), read in windows of
// four; just before the first read, a hundred dangling rows are written
// between the first two. Every row is dangling, so a read that examined more
// than a window of rows returns more than a window of them. All 108 are still
// removed.
func testDanglingJoinRowWindowHoldsWhileItsGapsFill(t *testing.T, ctx *MahresourcesContext) {
	const window, spaced, filled, gap = 4, 8, 100, 1000
	withDanglingJoinRowWindow(t, window)
	tag := &models.Tag{Name: "join-sweep-gaps"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	postgres := ctx.Config.DbType == constants.DbTypePosgres
	// Rows first+i for i in [from, to], at rowid gap+i on SQLite, so rowid
	// order and key order agree.
	seed := func(from, to int) {
		if postgres {
			seedJoinRows(t, ctx, "INSERT INTO resource_tags (resource_id, tag_id) SELECT CAST(? AS BIGINT) + i, CAST(? AS BIGINT) FROM generate_series(?::int, ?::int) AS i", missingJoinRefID, tag.ID, from, to)
			return
		}
		seedJoinRows(t, ctx, "WITH RECURSIVE n(i) AS (SELECT ? UNION ALL SELECT i + 1 FROM n WHERE i < ?) INSERT INTO resource_tags (rowid, resource_id, tag_id) SELECT ? + i, ? + i, ? FROM n", from, to, gap, missingJoinRefID, tag.ID)
	}
	for i := 0; i < spaced; i++ {
		seed(i*gap, i*gap)
	}
	fills := 0
	danglingJoinRowsBeforeRead = func(table string) {
		if table == "resource_tags" && fills == 0 {
			fills++
			seed(1, filled)
		}
	}
	var largest, reads int
	danglingJoinRowsAfterRead = func(table string, rows, _ int) {
		if table == "resource_tags" {
			reads++
			largest = max(largest, rows)
		}
	}
	t.Cleanup(func() { danglingJoinRowsBeforeRead, danglingJoinRowsAfterRead = nil, nil })

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if fills != 1 {
		t.Fatal("resource_tags was never read")
	}
	if largest > window {
		t.Errorf("a read returned %d dangling rows, want at most the window's %d: it examined rows written into its window after the window was bounded", largest, window)
	}
	if got, want := removed["resource_tags"], int64(spaced+filled); got != want {
		t.Errorf("removed %d, want %d", got, want)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != 0 {
		t.Errorf("%d resource_tags rows left, want 0", n)
	}
	t.Logf("%d reads, at most %d dangling rows each", reads, largest)
}

func TestDanglingJoinRowWindowHoldsWhileItsGapsFill(t *testing.T) {
	testDanglingJoinRowWindowHoldsWhileItsGapsFill(t, createTestContext(t))
}

func TestDanglingJoinRowWindowHoldsWhileItsGapsFill_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowWindowHoldsWhileItsGapsFill(t, newProductionSQLiteJoinSweepContext(t))
}

// testDanglingJoinRowsDenseTableReadOnce: in a table whose rows are all
// dangling, every window is read once. resource_tags holds three windows and a
// few rows more, all dangling, in windows of one and a half batches, so a batch
// fills part way through a window. A walk that started the next window after
// the batch's last row would read the rest of that window again; here the rows
// examined across all reads add up to the table, give or take one row a read,
// and every row is still removed, in deletes of at most danglingJoinRowBatch.
func testDanglingJoinRowsDenseTableReadOnce(t *testing.T, ctx *MahresourcesContext) {
	window := danglingJoinRowBatch * 3 / 2
	total := 3*window + 7
	withDanglingJoinRowWindow(t, window)
	tag := &models.Tag{Name: "join-sweep-dense"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	// One statement in resource id order, so rowid order (SQLite) and key
	// order (PostgreSQL, tag first) agree.
	seedJoinRows(t, ctx, "WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < ?) INSERT INTO resource_tags (resource_id, tag_id) SELECT CAST(? AS BIGINT) + i, CAST(? AS BIGINT) FROM n", total-1, missingJoinRefID, tag.ID)
	var reads, examined int
	danglingJoinRowsAfterRead = func(table string, _, size int) {
		if table == "resource_tags" {
			reads++
			examined += size
		}
	}
	var left []int64 // rows left before each delete
	danglingJoinRowsBeforeDelete = func(table string) {
		if table == "resource_tags" {
			left = append(left, countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"))
		}
	}
	t.Cleanup(func() { danglingJoinRowsAfterRead, danglingJoinRowsBeforeDelete = nil, nil })

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != int64(total) {
		t.Errorf("removed %d, want %d", got, total)
	}
	left = append(left, countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"))
	if n := left[len(left)-1]; n != 0 {
		t.Errorf("%d resource_tags rows left, want 0", n)
	}
	if examined > total+reads {
		t.Errorf("%d reads examined %d rows in all, want at most %d: a window was read more than once", reads, examined, total+reads)
	}
	deletes := make([]int64, len(left)-1)
	for i := range deletes {
		if deletes[i] = left[i] - left[i+1]; deletes[i] > danglingJoinRowBatch {
			t.Errorf("delete %d removed %d rows, want at most %d", i, deletes[i], danglingJoinRowBatch)
		}
	}
	t.Logf("%d reads examined %d rows; deletes removed %v", reads, examined, deletes)
}

func TestDanglingJoinRowsDenseTableReadOnce(t *testing.T) {
	testDanglingJoinRowsDenseTableReadOnce(t, createTestContext(t))
}

func TestDanglingJoinRowsDenseTableReadOnce_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowsDenseTableReadOnce(t, newProductionSQLiteJoinSweepContext(t))
}

// testDanglingJoinRowsExactMultipleOfWindowsReadOnceEach: a table holding an
// exact multiple of the window is read in exactly that many windows. The last
// full window reaches the greatest key the table held when the walk started,
// so the walk ends there, without an empty read after it (and, on PostgreSQL,
// without another read transaction). resource_tags holds three windows of 40
// rows, one in ten dangling; the twelve dangling rows, short of a batch, are
// deleted together once the walk ends, and the live rows are kept.
func testDanglingJoinRowsExactMultipleOfWindowsReadOnceEach(t *testing.T, ctx *MahresourcesContext) {
	const windows, window, every = 3, 40, 10
	const total = windows * window
	withDanglingJoinRowWindow(t, window)
	tag := &models.Tag{Name: "join-sweep-exact-windows"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	const first = 5_000_001
	var live []models.Resource
	for i := 0; i < total; i++ {
		if i%every != 0 {
			live = append(live, models.Resource{ID: uint(first + i), Name: "join-sweep-exact-windows"})
		}
	}
	if err := ctx.db.CreateInBatches(live, 200).Error; err != nil {
		t.Fatalf("create resources: %v", err)
	}
	// One statement in resource id order, so rowid order (SQLite) and key
	// order (PostgreSQL, tag first) agree.
	seedJoinRows(t, ctx, "WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < ?) INSERT INTO resource_tags (resource_id, tag_id) SELECT CAST(? AS BIGINT) + i, CAST(? AS BIGINT) FROM n", total-1, first, tag.ID)
	var reads, deletes int
	var sizes []int
	danglingJoinRowsBeforeRead = func(table string) {
		if table == "resource_tags" {
			reads++
		}
	}
	danglingJoinRowsAfterRead = func(table string, _, size int) {
		if table == "resource_tags" {
			sizes = append(sizes, size)
		}
	}
	danglingJoinRowsBeforeDelete = func(table string) {
		if table == "resource_tags" {
			deletes++
		}
	}
	t.Cleanup(func() {
		danglingJoinRowsBeforeRead, danglingJoinRowsAfterRead, danglingJoinRowsBeforeDelete = nil, nil, nil
	})

	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if reads != windows {
		t.Errorf("%d reads (window sizes %v), want %d: the walk read again after a full window that reached the table's last row", reads, sizes, windows)
	}
	if got, want := removed["resource_tags"], int64(total/every); got != want {
		t.Errorf("removed %d, want %d", got, want)
	}
	if deletes != 1 {
		t.Errorf("%d deletes, want 1: the windows' rows make one batch", deletes)
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags"); n != int64(len(live)) {
		t.Errorf("%d rows left, want the %d live ones", n, len(live))
	}
	if n := countDanglingSweepRows(t, ctx, "SELECT COUNT(*) FROM resource_tags WHERE resource_id IN (SELECT id FROM resources)"); n != int64(len(live)) {
		t.Errorf("%d live rows left, want %d", n, len(live))
	}
}

func TestDanglingJoinRowsExactMultipleOfWindowsReadOnceEach(t *testing.T) {
	testDanglingJoinRowsExactMultipleOfWindowsReadOnceEach(t, createTestContext(t))
}

func TestDanglingJoinRowsExactMultipleOfWindowsReadOnceEach_ProductionSQLite(t *testing.T) {
	testDanglingJoinRowsExactMultipleOfWindowsReadOnceEach(t, newProductionSQLiteJoinSweepContext(t))
}
