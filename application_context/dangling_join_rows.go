package application_context

import (
	"context"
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
// A row whose two sides both exist is never deleted. Each table is walked once
// in its primary key's order, a batch at a time. Each batch is read first with a
// plain query, outside any transaction, so on SQLite the scan does not hold the
// writer lock. The delete then names those exact rows and checks again that a
// side is missing, so a row whose missing side appeared in between survives. A
// link committed after the read is not in the batch at all. On PostgreSQL the
// delete takes its rows FOR UPDATE SKIP LOCKED: it never waits on a row lock
// another transaction holds, so it cannot stall behind or deadlock with an
// unlink. A row the delete skips, locked or no longer dangling, is left for the
// later sweep, and the walk goes on past it. On SQLite each delete waits, up to
// busy_timeout, for the writer lock like any other write.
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
		n, err := ctx.deleteDanglingRowsOf(c, jt)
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

// joinKeyOrder returns jt's two columns in the order of the table's primary
// key, so a walk ordered by them follows that index. JoinTable sorts them by
// name, which is not always the key's order (resource_tags is keyed tag_id
// first). A primary key that is not exactly those two columns leaves
// jt.Columns as they are.
func (ctx *MahresourcesContext) joinKeyOrder(db *gorm.DB, jt models.JoinTable) ([2]models.JoinColumn, error) {
	var names []string
	var err error
	if ctx.Config.DbType == constants.DbTypePosgres {
		err = db.Raw(`SELECT a.attname FROM pg_index i
			CROSS JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord)
			JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
			WHERE i.indrelid = to_regclass(?) AND i.indisprimary ORDER BY k.ord`, jt.Name).Scan(&names).Error
	} else {
		err = db.Raw("SELECT name FROM pragma_table_info(?) WHERE pk > 0 ORDER BY pk", jt.Name).Scan(&names).Error
	}
	cols := jt.Columns
	if err != nil {
		return cols, err
	}
	if len(names) == 2 && names[0] == cols[1].Column && names[1] == cols[0].Column {
		cols[0], cols[1] = cols[1], cols[0]
	}
	return cols, nil
}

func (ctx *MahresourcesContext) deleteDanglingRowsOf(c context.Context, jt models.JoinTable) (int64, error) {
	db := ctx.db.WithContext(c)
	cols, err := ctx.joinKeyOrder(db, jt)
	if err != nil {
		return 0, err
	}
	q := func(name string) string { return db.Statement.Quote(name) }
	table, a, b := q(jt.Name), q(cols[0].Column), q(cols[1].Column)
	dangling := fmt.Sprintf(
		"(NOT EXISTS (SELECT 1 FROM %s WHERE %s.%s = j.%s) OR NOT EXISTS (SELECT 1 FROM %s WHERE %s.%s = j.%s))",
		q(cols[0].RefTable), q(cols[0].RefTable), q(cols[0].RefColumn), a,
		q(cols[1].RefTable), q(cols[1].RefTable), q(cols[1].RefColumn), b,
	)
	// Keyset pagination: each batch starts after the last pair of the one
	// before, whatever its delete removed.
	selectBatch := func(after string) string {
		return fmt.Sprintf(
			"SELECT j.%s AS a, j.%s AS b FROM %s j WHERE j.%s IS NOT NULL AND j.%s IS NOT NULL%s AND %s ORDER BY j.%s, j.%s LIMIT %d",
			a, b, table, a, b, after, dangling, a, b, danglingJoinRowBatch,
		)
	}
	// Postgres would type bare parameters as text. SQLite needs them bare: a
	// CAST keeps it from using the row value as a range on both key columns.
	param, lock := "?", ""
	if ctx.Config.DbType == constants.DbTypePosgres {
		param, lock = "CAST(? AS BIGINT)", " FOR UPDATE SKIP LOCKED"
	}
	selectFirst := selectBatch("")
	selectNext := selectBatch(fmt.Sprintf(" AND (j.%s, j.%s) > (%s, %s)", a, b, param, param))

	var total int64
	if ctx.Config.DbType != constants.DbTypePosgres {
		// SQLite lets a composite primary key column hold NULL. A NULL key
		// points at no row, so the row is dangling; the walk below cannot name
		// it, so it goes here. Looked for first, so the scan does not hold the
		// writer lock when there is none.
		hasNull := fmt.Sprintf("%s IS NULL OR %s IS NULL", a, b)
		var found []int
		if err := db.Raw(fmt.Sprintf("SELECT 1 FROM %s WHERE %s LIMIT 1", table, hasNull)).Scan(&found).Error; err != nil {
			return 0, err
		}
		if len(found) > 0 {
			res := db.Exec(fmt.Sprintf("DELETE FROM %s WHERE %s", table, hasNull))
			if res.Error != nil {
				return 0, res.Error
			}
			total = res.RowsAffected
		}
	}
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
		// A VALUES list, not an OR chain: SQLite caps expression depth at 1000.
		// The casts keep Postgres from typing the parameters as text.
		pairs := make([]string, len(batch))
		args := make([]any, 0, 2*len(batch))
		for i, row := range batch {
			pairs[i] = "(CAST(? AS BIGINT), CAST(? AS BIGINT))"
			args = append(args, row.A, row.B)
		}
		// Ids are never reissued (Postgres sequences; SQLite AUTOINCREMENT,
		// kept by models.PreserveSQLiteSequences; no app path inserts a
		// resource, note, group or tag with an explicit id), so a row found
		// dangling stays dangling. The recheck in the delete covers the window
		// since the read anyway, as defence in depth.
		del := fmt.Sprintf(
			"DELETE FROM %s WHERE (%s, %s) IN (SELECT j.%s, j.%s FROM %s j WHERE (j.%s, j.%s) IN (VALUES %s) AND %s%s)",
			table, a, b, a, b, table, a, b, strings.Join(pairs, ", "), dangling, lock,
		)
		res := db.Exec(del, args...)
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
