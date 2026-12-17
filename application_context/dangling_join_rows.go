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
// and, on SQLite, the writer lock only briefly.
const danglingJoinRowBatch = 500

// danglingJoinRowSweepFirstRun delays the first sweep after start (or one
// interval, if that is shorter), so it does not add to startup's own work. A
// variable so tests can shorten it.
var danglingJoinRowSweepFirstRun = 5 * time.Minute

// danglingJoinRowsBeforeDelete, when set, runs between a batch's read and its
// delete. Tests use it to change the database in that window.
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
// key's order, on SQLite in rowid order, which also reaches rows whose key is
// NULL or not an integer (SQLite tables are not STRICT); such a key points at
// no row, so the row is dangling. Each batch is read first with a plain query,
// outside any transaction, so on SQLite the scan does not hold the writer lock.
// The delete then names those exact rows and checks again that a side is
// missing, so a row whose missing side appeared in between survives. A link
// committed after the read is not in the batch at all. On SQLite the delete is
// one statement, and writers are serialized, so nothing changes under it; it
// waits, up to busy_timeout, for the writer lock like any other write.
//
// On PostgreSQL the delete's check reads its statement snapshot, which a side
// can reappear after (a tag recreated with its old id, which a Save on a tag
// deleted under it does). So the batch runs in one READ COMMITTED transaction:
// the delete returns the pairs it removed, and a second statement, with a newer
// snapshot, puts back every pair whose two sides both exist by then. A link
// writer that reaches such a pair after the delete waits for that transaction
// (the pair's row is deleted but not committed) and writes the row after it;
// one that reached the pair before validated a side committed before that
// point, which the second statement sees. The delete takes its rows FOR UPDATE
// SKIP LOCKED: it never waits on a row lock another transaction holds, so it
// cannot stall behind or deadlock with an unlink. A row the delete skips,
// locked or no longer dangling, is left for a later sweep, and the walk goes on
// past it.
//
// A table that fails is reported in the returned error and the sweep goes on
// to the next; only cancellation of c ends it early. Either way the counts of
// what was removed are returned.
func (ctx *MahresourcesContext) DeleteDanglingJoinRows(c context.Context) (map[string]int64, error) {
	tables, err := models.ManyToManyJoinTables(ctx.db)
	if err != nil {
		return nil, err
	}
	removed := map[string]int64{}
	var errs []error
	for _, jt := range tables {
		deleteDangling := ctx.deleteDanglingRowsSQLite
		if ctx.Config.DbType == constants.DbTypePosgres {
			deleteDangling = ctx.deleteDanglingRowsPostgres
		}
		n, err := deleteDangling(c, jt)
		if n > 0 {
			removed[jt.Name] = n
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", jt.Name, err))
			if c.Err() != nil {
				break
			}
		}
	}
	reportDanglingJoinRows(c, ctx, removed)
	return removed, errors.Join(errs...)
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

func (ctx *MahresourcesContext) deleteDanglingRowsSQLite(c context.Context, jt models.JoinTable) (int64, error) {
	db := ctx.db.WithContext(c)
	table := db.Statement.Quote(jt.Name)
	col := func(i int) string { return "j." + db.Statement.Quote(jt.Columns[i].Column) }
	dangling := fmt.Sprintf("(NOT %s OR NOT %s)", parentExists(db, jt.Columns[0], col(0), ""), parentExists(db, jt.Columns[1], col(1), ""))
	// GORM's join tables are rowid tables, and SQLite gives a row a positive
	// rowid unless the insert names one.
	read := fmt.Sprintf("SELECT j.rowid FROM %s j WHERE j.rowid > ? AND %s ORDER BY j.rowid LIMIT %d", table, dangling, danglingJoinRowBatch)
	del := fmt.Sprintf("DELETE FROM %s WHERE rowid IN (SELECT j.rowid FROM %s j WHERE j.rowid IN ? AND %s)", table, table, dangling)
	var total, cursor int64
	for {
		var batch []int64
		if err := db.Raw(read, cursor).Scan(&batch).Error; err != nil {
			return total, err
		}
		if len(batch) == 0 {
			return total, nil
		}
		// The next batch starts after this one, whatever its delete removed.
		cursor = batch[len(batch)-1]
		if danglingJoinRowsBeforeDelete != nil {
			danglingJoinRowsBeforeDelete(jt.Name)
		}
		res := db.Exec(del, batch)
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		// A short batch was the last one.
		if len(batch) < danglingJoinRowBatch {
			return total, nil
		}
	}
}

func (ctx *MahresourcesContext) deleteDanglingRowsPostgres(c context.Context, jt models.JoinTable) (int64, error) {
	db := ctx.db.WithContext(c)
	cols, err := joinKeyOrder(db, jt)
	if err != nil {
		return 0, err
	}
	q := func(name string) string { return db.Statement.Quote(name) }
	table, a, b := q(jt.Name), q(cols[0].Column), q(cols[1].Column)
	// OFFSET 0 keeps each check a lookup in the parent's primary key per row.
	// Without it the planner may hash the whole parent table, every batch.
	dangling := fmt.Sprintf("(NOT %s OR NOT %s)", parentExists(db, cols[0], "j."+a, " OFFSET 0"), parentExists(db, cols[1], "j."+b, " OFFSET 0"))
	// Keyset pagination: each batch starts after the last pair of the one
	// before, whatever its delete removed. The casts keep Postgres from typing
	// the parameters as text.
	selectBatch := func(after string) string {
		return fmt.Sprintf("SELECT j.%s AS a, j.%s AS b FROM %s j WHERE %s%s ORDER BY j.%s, j.%s LIMIT %d",
			a, b, table, dangling, after, a, b, danglingJoinRowBatch)
	}
	selectFirst := selectBatch("")
	selectNext := selectBatch(fmt.Sprintf(" AND (j.%s, j.%s) > (CAST(? AS BIGINT), CAST(? AS BIGINT))", a, b))

	var total int64
	var cursor *struct{ A, B int64 }
	for {
		var batch []struct{ A, B int64 }
		read := db.Raw(selectFirst)
		if cursor != nil {
			read = db.Raw(selectNext, cursor.A, cursor.B)
		}
		if err := read.Scan(&batch).Error; err != nil {
			return total, err
		}
		if len(batch) == 0 {
			return total, nil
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
			"DELETE FROM %s WHERE (%s, %s) IN (SELECT j.%s, j.%s FROM %s j WHERE (j.%s, j.%s) IN (VALUES %s) AND %s FOR UPDATE SKIP LOCKED) RETURNING %s AS a, %s AS b",
			table, a, b, a, b, table, a, b, strings.Join(pairs, ", "), dangling, a, b,
		)
		var n int64
		err := db.Transaction(func(tx *gorm.DB) error {
			var deleted []struct{ A, B int64 }
			if err := tx.Raw(del, args...).Scan(&deleted).Error; err != nil {
				return err
			}
			if len(deleted) == 0 {
				return nil
			}
			back := make([]any, 0, 2*len(deleted))
			for _, row := range deleted {
				back = append(back, row.A, row.B)
			}
			restore := fmt.Sprintf(
				"INSERT INTO %s (%s, %s) SELECT v.a, v.b FROM (VALUES %s) AS v(a, b) WHERE %s AND %s ON CONFLICT DO NOTHING",
				table, a, b, strings.Join(pairs[:len(deleted)], ", "), parentExists(tx, cols[0], "v.a", ""), parentExists(tx, cols[1], "v.b", ""),
			)
			res := tx.Exec(restore, back...)
			if res.Error != nil {
				return res.Error
			}
			n = int64(len(deleted)) - res.RowsAffected
			return nil
		}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			return total, err
		}
		total += n
		// A short batch was the last one.
		if len(batch) < danglingJoinRowBatch {
			return total, nil
		}
	}
}

// reportDanglingJoinRows prints what a sweep removed and records it at /logs.
// The /logs insert ignores cancellation, so it is skipped once c is done: a
// sweep cut short by shutdown must not leave a write behind it.
func reportDanglingJoinRows(c context.Context, ctx *MahresourcesContext, removed map[string]int64) {
	if len(removed) == 0 {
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
	log.Printf("%s (%s)", message, strings.Join(parts, ", "))
	if c.Err() != nil {
		return
	}
	ctx.Logger().Info(models.LogActionSystem, "join_row", nil, "", message, details)
}
