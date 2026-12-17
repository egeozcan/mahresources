package application_context

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"mahresources/constants"
	"mahresources/models"

	"gorm.io/gorm"
)

// DefaultDanglingJoinRowSweepInterval is how often StartDanglingJoinRowSweep
// runs unless -join-row-sweep-interval says otherwise.
const DefaultDanglingJoinRowSweepInterval = 24 * time.Hour

// danglingJoinRowBatch bounds one delete statement, so it holds few row locks
// and only briefly holds the SQLite writer lock or, on PostgreSQL, the lock on
// the tables the join table points at.
const danglingJoinRowBatch = 500

// danglingJoinRowSweepFirstRun delays the first sweep after start (or one
// interval, if that is shorter), so it does not add to startup's own work. A
// variable so tests can shorten it.
var danglingJoinRowSweepFirstRun = 5 * time.Minute

// danglingJoinRowsBeforeDelete, when set, runs between a batch's read and its
// delete (on PostgreSQL, before the batch's transaction begins). Tests use it to
// change the database in that window.
var danglingJoinRowsBeforeDelete func(table string)

// StartDanglingJoinRowSweep runs DeleteDanglingJoinRows after
// danglingJoinRowSweepFirstRun (or interval, if shorter) and then every interval
// until stop is done; the returned channel closes when it has stopped. An
// interval of 0 or less turns the sweep off and returns a closed channel.
func (ctx *MahresourcesContext) StartDanglingJoinRowSweep(stop context.Context, interval time.Duration) <-chan struct{} {
	done := make(chan struct{})
	if interval <= 0 {
		close(done)
		return done
	}
	go func() {
		defer close(done)
		wait := danglingJoinRowSweepFirstRun
		if interval < wait {
			wait = interval
		}
		timer := time.NewTimer(wait)
		defer timer.Stop()
		for {
			select {
			case <-stop.Done():
				return
			case <-timer.C:
			}
			if _, err := ctx.DeleteDanglingJoinRows(stop); err != nil && stop.Err() == nil {
				log.Printf("Warning: dangling join row sweep: %v", err)
			}
			timer.Reset(interval)
		}
	}()
	return done
}

// DeleteDanglingJoinRows deletes the rows of every many2many join table
// (models.ManyToManyJoinTables) whose resource, note, group or tag on either
// side no longer exists, and returns how many it removed per table, listing
// only tables it removed rows from.
//
// Postgres join tables carry no foreign keys, so a delete that commits while a
// link to the deleted row is being written leaves that link behind (#124, PR
// #222). Preloads fetch the far rows by id and skip it, but raw join counts
// (the admin overview's tag and orphan statistics) still include it, and
// nothing else removes it.
//
// A row whose two sides both exist is never deleted. Each table is walked once,
// a batch of danglingJoinRowBatch rows at a time: on PostgreSQL in its primary
// key's order, on SQLite in rowid order from the lowest rowid (zero and
// negative included), which also reaches rows whose key is NULL or not an
// integer (SQLite tables are not STRICT); such a key points at no row, so the
// row is dangling. Each batch is read first with a plain query,
// outside any transaction, so the scan takes no lock (on SQLite, not the writer
// lock). The delete then names those exact rows and checks again that a side
// is missing, so a row whose missing side appeared in between survives. A link
// committed after the read is not in the batch at all.
//
// On SQLite the delete is one statement and writers are serialized: a
// transaction with uncommitted writes holds the writer lock, so the delete
// waits for it to commit (up to busy_timeout, like any other write) and then
// sees what it wrote, and nothing changes under the delete.
//
// On PostgreSQL the delete's check reads its statement snapshot, which misses
// a side another transaction has written but not committed (a tag recreated
// with its old id, which a Save on a tag deleted under it does, in a
// transaction that then finds its link already there), and one committed after
// the snapshot. So each batch runs in one READ COMMITTED transaction that first
// locks the tables the join table points at IN SHARE MODE NOWAIT. SHARE
// conflicts with the ROW EXCLUSIVE lock that an insert, update or delete holds
// on its table until its transaction ends. While any transaction that wrote to
// one of those tables is still open, the lock is refused at once: the batch is
// rolled back, counted as deferred and left for a later sweep, and the walk
// goes on past it. Once the lock is granted, every earlier write to those
// tables has committed and no new one can start until the batch commits, so
// the delete, a later statement with a newer snapshot, sees exactly the rows
// that exist while it runs. The delete takes its rows FOR UPDATE SKIP LOCKED,
// so it does not wait on a row lock either (an unlink or a delete holding the
// row): such a row is skipped and left for a later sweep. The sweep thus never
// waits on a writer, so it cannot queue behind one or deadlock with one; a
// write to those tables waits for at most one batch's delete, and only for a
// batch that held dangling rows when it was read.
//
// A table that fails is reported in the returned error and the sweep goes on
// to the next; only cancellation of c ends it early. Either way the counts of
// what was removed are returned.
func (ctx *MahresourcesContext) DeleteDanglingJoinRows(c context.Context) (map[string]int64, error) {
	removed, _, err := ctx.deleteDanglingJoinRows(c)
	return removed, err
}

// deleteDanglingJoinRows is DeleteDanglingJoinRows that also returns, per
// table, how many rows of batches it deferred (PostgreSQL only).
func (ctx *MahresourcesContext) deleteDanglingJoinRows(c context.Context) (removed, deferred map[string]int64, err error) {
	tables, err := models.ManyToManyJoinTables(ctx.db)
	if err != nil {
		return nil, nil, err
	}
	removed, deferred = map[string]int64{}, map[string]int64{}
	var errs []error
	for _, jt := range tables {
		deleteDangling := ctx.deleteDanglingRowsSQLite
		if ctx.Config.DbType == constants.DbTypePosgres {
			deleteDangling = ctx.deleteDanglingRowsPostgres
		}
		n, d, err := deleteDangling(c, jt)
		if n > 0 {
			removed[jt.Name] = n
		}
		if d > 0 {
			deferred[jt.Name] = d
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", jt.Name, err))
			if c.Err() != nil {
				break
			}
		}
	}
	reportDanglingJoinRows(c, ctx, removed, deferred)
	return removed, deferred, errors.Join(errs...)
}

// parentExists is the condition that the row key points at, in col's table,
// exists; suffix ends the subquery.
func parentExists(db *gorm.DB, col models.JoinColumn, key, suffix string) string {
	ref := db.Statement.Quote(col.RefTable)
	return fmt.Sprintf("EXISTS (SELECT 1 FROM %s WHERE %s.%s = %s%s)", ref, ref, db.Statement.Quote(col.RefColumn), key, suffix)
}

// joinKeyOrder returns jt's two columns in the order of the table's Postgres
// primary key, so a walk ordered by them follows that index. JoinTable sorts
// them by name, which is not always the key's order (resource_tags is keyed
// tag_id first). A primary key that is not exactly those two columns leaves
// jt.Columns as they are.
func joinKeyOrder(db *gorm.DB, jt models.JoinTable) ([2]models.JoinColumn, error) {
	var names []string
	err := db.Raw(`SELECT a.attname FROM pg_index i
		CROSS JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord)
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
		WHERE i.indrelid = to_regclass(?) AND i.indisprimary ORDER BY k.ord`, jt.Name).Scan(&names).Error
	cols := jt.Columns
	if err != nil {
		return cols, err
	}
	if len(names) == 2 && names[0] == cols[1].Column && names[1] == cols[0].Column {
		cols[0], cols[1] = cols[1], cols[0]
	}
	return cols, nil
}

func (ctx *MahresourcesContext) deleteDanglingRowsSQLite(c context.Context, jt models.JoinTable) (removed, deferred int64, err error) {
	db := ctx.db.WithContext(c)
	table := db.Statement.Quote(jt.Name)
	col := func(i int) string { return "j." + db.Statement.Quote(jt.Columns[i].Column) }
	dangling := fmt.Sprintf("(NOT %s OR NOT %s)", parentExists(db, jt.Columns[0], col(0), ""), parentExists(db, jt.Columns[1], col(1), ""))
	// The first read has no lower bound: an insert that names a rowid can give
	// a row zero, a negative rowid or the smallest int64.
	selectBatch := func(after string) string {
		return fmt.Sprintf("SELECT j.rowid FROM %s j WHERE %s%s ORDER BY j.rowid LIMIT %d", table, after, dangling, danglingJoinRowBatch)
	}
	selectFirst, selectNext := selectBatch(""), selectBatch("j.rowid > ? AND ")
	del := fmt.Sprintf("DELETE FROM %s WHERE rowid IN (SELECT j.rowid FROM %s j WHERE j.rowid IN ? AND %s)", table, table, dangling)
	var cursor *int64
	for {
		var batch []int64
		read := db.Raw(selectFirst)
		if cursor != nil {
			read = db.Raw(selectNext, *cursor)
		}
		if err := read.Scan(&batch).Error; err != nil {
			return removed, 0, err
		}
		if len(batch) == 0 {
			return removed, 0, nil
		}
		// The next batch starts after this one, whatever its delete removed.
		cursor = &batch[len(batch)-1]
		if danglingJoinRowsBeforeDelete != nil {
			danglingJoinRowsBeforeDelete(jt.Name)
		}
		res := db.Exec(del, batch)
		if res.Error != nil {
			return removed, 0, res.Error
		}
		removed += res.RowsAffected
		// A short batch was the last one.
		if len(batch) < danglingJoinRowBatch {
			return removed, 0, nil
		}
	}
}

// errJoinRowBatchDeferred rolls back a Postgres batch whose parent tables
// another transaction is writing to.
var errJoinRowBatchDeferred = errors.New("join row batch deferred")

// A Postgres batch whose parent tables cannot be locked is tried this many
// times, this far apart, before it is deferred. Variables so tests can shorten
// the wait.
var (
	danglingJoinRowLockAttempts   = 5
	danglingJoinRowLockRetryDelay = 200 * time.Millisecond
)

func (ctx *MahresourcesContext) deleteDanglingRowsPostgres(c context.Context, jt models.JoinTable) (removed, deferred int64, err error) {
	db := ctx.db.WithContext(c)
	cols, err := joinKeyOrder(db, jt)
	if err != nil {
		return 0, 0, err
	}
	q := func(name string) string { return db.Statement.Quote(name) }
	table, a, b := q(jt.Name), q(cols[0].Column), q(cols[1].Column)
	// OFFSET 0 keeps each check a lookup in the parent's primary key per row.
	// Without it the planner may hash the whole parent table, every batch.
	dangling := fmt.Sprintf("(NOT %s OR NOT %s)", parentExists(db, cols[0], "j."+a, " OFFSET 0"), parentExists(db, cols[1], "j."+b, " OFFSET 0"))
	// The tables the join table points at, each once (group_related_groups
	// points at groups twice), in name order.
	parents := []string{cols[0].RefTable}
	if cols[1].RefTable != cols[0].RefTable {
		parents = append(parents, cols[1].RefTable)
	}
	sort.Strings(parents)
	for i, p := range parents {
		parents[i] = q(p)
	}
	lock := fmt.Sprintf("LOCK TABLE %s IN SHARE MODE NOWAIT", strings.Join(parents, ", "))
	// Keyset pagination: each batch starts after the last pair of the one
	// before, whatever its delete removed or deferred. The casts keep Postgres
	// from typing the parameters as text.
	selectBatch := func(after string) string {
		return fmt.Sprintf("SELECT j.%s AS a, j.%s AS b FROM %s j WHERE %s%s ORDER BY j.%s, j.%s LIMIT %d",
			a, b, table, dangling, after, a, b, danglingJoinRowBatch)
	}
	selectFirst := selectBatch("")
	selectNext := selectBatch(fmt.Sprintf(" AND (j.%s, j.%s) > (CAST(? AS BIGINT), CAST(? AS BIGINT))", a, b))

	var cursor *struct{ A, B int64 }
	for {
		var batch []struct{ A, B int64 }
		read := db.Raw(selectFirst)
		if cursor != nil {
			read = db.Raw(selectNext, cursor.A, cursor.B)
		}
		if err := read.Scan(&batch).Error; err != nil {
			return removed, deferred, err
		}
		if len(batch) == 0 {
			return removed, deferred, nil
		}
		cursor = &batch[len(batch)-1]
		if danglingJoinRowsBeforeDelete != nil {
			danglingJoinRowsBeforeDelete(jt.Name)
		}
		pairs := make([]string, len(batch))
		args := make([]any, 0, 2*len(batch))
		for i, row := range batch {
			pairs[i] = "(CAST(? AS BIGINT), CAST(? AS BIGINT))"
			args = append(args, row.A, row.B)
		}
		del := fmt.Sprintf(
			"DELETE FROM %s WHERE (%s, %s) IN (SELECT j.%s, j.%s FROM %s j WHERE (j.%s, j.%s) IN (VALUES %s) AND %s FOR UPDATE SKIP LOCKED)",
			table, a, b, a, b, table, a, b, strings.Join(pairs, ", "), dangling,
		)
		var n int64
		attempt := func() error {
			return db.Transaction(func(tx *gorm.DB) error {
				if err := tx.Exec(lock).Error; err != nil {
					// SQLSTATE 55P03, lock_not_available: a transaction that
					// wrote to a parent table is still open.
					if strings.Contains(err.Error(), "55P03") {
						return errJoinRowBatchDeferred
					}
					return err
				}
				res := tx.Exec(del, args...)
				n = res.RowsAffected
				return res.Error
			}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		}
		// Writes to the parent tables are usually short, so a refused lock is
		// tried again a few times before the batch is deferred; otherwise a
		// steady stream of unrelated writes (the hash and thumbnail workers
		// update resources) could defer every batch.
		err := attempt()
		for i := 1; i < danglingJoinRowLockAttempts && errors.Is(err, errJoinRowBatchDeferred); i++ {
			select {
			case <-c.Done():
				return removed, deferred, c.Err()
			case <-time.After(danglingJoinRowLockRetryDelay):
			}
			err = attempt()
		}
		switch {
		case errors.Is(err, errJoinRowBatchDeferred):
			deferred += int64(len(batch))
		case err != nil:
			return removed, deferred, err
		default:
			removed += n
		}
		// A short batch was the last one.
		if len(batch) < danglingJoinRowBatch {
			return removed, deferred, nil
		}
	}
}

// reportDanglingJoinRows prints what a sweep removed and deferred, and records
// what it removed at /logs. The /logs insert ignores cancellation, so it is
// skipped once c is done: a sweep cut short by shutdown must not leave a write
// behind it.
func reportDanglingJoinRows(c context.Context, ctx *MahresourcesContext, removed, deferred map[string]int64) {
	var postponed int64
	for _, n := range deferred {
		postponed += n
	}
	if len(removed) == 0 && postponed == 0 {
		return
	}
	var total int64
	names := make([]string, 0, len(removed))
	details := make(map[string]any, len(removed))
	for name, n := range removed {
		total += n
		names = append(names, name)
		details[name] = n
	}
	sort.Strings(names)
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = fmt.Sprintf("%s=%d", name, removed[name])
	}
	message := fmt.Sprintf("Removed %d dangling join rows", total)
	line := message
	if len(parts) > 0 {
		line += fmt.Sprintf(" (%s)", strings.Join(parts, ", "))
	}
	if postponed > 0 {
		line += fmt.Sprintf(" (%d rows deferred)", postponed)
	}
	log.Print(line)
	if total == 0 || c.Err() != nil {
		return
	}
	ctx.Logger().Info(models.LogActionSystem, "join_row", nil, "", message, details)
}
