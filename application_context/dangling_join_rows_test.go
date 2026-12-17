package application_context

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mahresources/models"
)

// The join-row sweep removes link rows whose resource, note, group or tag is
// gone (#124's tradeoff in PR #222: join tables carry no foreign keys, so a
// delete that wins the race against a link insert leaves one behind). The
// bodies below run on SQLite here and on Postgres in dangling_join_rows_pg_test.go.

// missingJoinRefID is an id no test row has.
const missingJoinRefID = 9_000_001

// danglingJoinFixture holds, per join table, one live row (both sides exist)
// and two dangling rows (left side missing, right side missing).
type danglingJoinFixture struct {
	tables []models.JoinTable
	live   map[string][2]uint
}

// liveJoinRefIDs creates two rows in every table a join column points at and
// returns their ids by table.
func liveJoinRefIDs(t *testing.T, ctx *MahresourcesContext, tag string) map[string][2]uint {
	t.Helper()
	ids := map[string][2]uint{}
	for i := 0; i < 2; i++ {
		name := fmt.Sprintf("%s-%d", tag, i)
		r := &models.Resource{Name: name}
		n := &models.Note{Name: name}
		g := &models.Group{Name: name}
		tg := &models.Tag{Name: name}
		for _, row := range []any{r, n, g, tg} {
			if err := ctx.db.Create(row).Error; err != nil {
				t.Fatalf("create %T: %v", row, err)
			}
		}
		for table, id := range map[string]uint{"resources": r.ID, "notes": n.ID, "groups": g.ID, "tags": tg.ID} {
			pair := ids[table]
			pair[i] = id
			ids[table] = pair
		}
	}
	return ids
}

func insertJoinRow(t *testing.T, ctx *MahresourcesContext, jt models.JoinTable, left, right uint) {
	t.Helper()
	sql := fmt.Sprintf("INSERT INTO %s (%s, %s) VALUES (?, ?)", jt.Name, jt.Columns[0].Column, jt.Columns[1].Column)
	if err := ctx.db.Exec(sql, left, right).Error; err != nil {
		t.Fatalf("insert into %s: %v", jt.Name, err)
	}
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

	// A second sweep finds nothing and logs nothing.
	removed, err = ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("second DeleteDanglingJoinRows: %v", err)
	}
	if len(removed) != 0 {
		t.Errorf("second sweep removed %v, want nothing", removed)
	}
	var n int64
	ctx.db.Model(&models.LogEntry{}).Where("entity_type = ?", "join_row").Count(&n)
	if n != 1 {
		t.Errorf("an empty sweep wrote a log entry (%d entries)", n)
	}
}

// testDanglingJoinRowsAcrossBatches: more dangling rows than one batch are all
// removed in one call.
func testDanglingJoinRowsAcrossBatches(t *testing.T, ctx *MahresourcesContext) {
	tag := &models.Tag{Name: "join-sweep-batches"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	total := danglingJoinRowBatch*2 + 7
	for i := 0; i < total; i++ {
		if err := ctx.db.Exec("INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", missingJoinRefID+i, tag.ID).Error; err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	removed, err := ctx.DeleteDanglingJoinRows(context.Background())
	if err != nil {
		t.Fatalf("DeleteDanglingJoinRows: %v", err)
	}
	if got := removed["resource_tags"]; got != int64(total) {
		t.Fatalf("removed %d, want %d", got, total)
	}
	var left int64
	ctx.db.Raw("SELECT COUNT(*) FROM resource_tags").Scan(&left)
	if left != 0 {
		t.Fatalf("%d rows left", left)
	}
}

// testDanglingJoinRowRecheckedAtDelete: a row the read found dangling is
// deleted only if a side is still missing when the delete runs. Here the
// missing resource appears (with that id) between the read and the delete.
func testDanglingJoinRowRecheckedAtDelete(t *testing.T, ctx *MahresourcesContext) {
	tag := &models.Tag{Name: "join-sweep-recheck"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	if err := ctx.db.Exec("INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", missingJoinRefID, tag.ID).Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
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
	if got := removed["resource_tags"]; got != 0 {
		t.Fatalf("removed %d rows, want 0", got)
	}
	var n int64
	ctx.db.Raw("SELECT COUNT(*) FROM resource_tags WHERE resource_id = ? AND tag_id = ?", missingJoinRefID, tag.ID).Scan(&n)
	if n != 1 {
		t.Fatal("the delete removed a row whose resource exists by then")
	}
}

func waitForJoinRowCount(t *testing.T, ctx *MahresourcesContext, want int64, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int64
		ctx.db.Raw("SELECT COUNT(*) FROM resource_tags").Scan(&n)
		if n == want {
			return
		}
		if time.Now().After(deadline) {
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
		if err := ctx.db.Exec("INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)", resourceID, tag.ID).Error; err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	insert(missingJoinRefID)
	stop, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := ctx.StartDanglingJoinRowSweep(stop, 20*time.Millisecond)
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

func TestDanglingJoinRowRecheckedAtDelete(t *testing.T) {
	testDanglingJoinRowRecheckedAtDelete(t, createTestContext(t))
}

func TestDanglingJoinRowSweepRunsPeriodically(t *testing.T) {
	testDanglingJoinRowSweepRunsPeriodically(t, createTestContext(t))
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
