package application_context

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"mahresources/constants"
	"mahresources/models"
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
// The join tables carry no foreign keys, so a delete that commits while a link
// to the deleted row is being written leaves that link behind (#124, PR #222).
// It is never shown, since preloads fetch the far rows by id, but nothing else
// removes it.
//
// A row whose two sides both exist is never deleted. Each batch is read first
// with a plain query, outside any transaction, so on SQLite the scan does not
// hold the writer lock. The delete then names those exact rows and checks again
// that a side is missing, so a row whose missing side appeared in between (an
// id written again) survives. A link committed after the read is not in the
// batch at all. On PostgreSQL the delete takes its rows FOR UPDATE SKIP LOCKED:
// it never waits on a row another transaction holds, so it cannot stall behind
// or deadlock with an unlink, and a skipped row is left for the next sweep.
func (ctx *MahresourcesContext) DeleteDanglingJoinRows(c context.Context) (map[string]int64, error) {
	tables, err := models.ManyToManyJoinTables(ctx.db)
	if err != nil {
		return nil, err
	}
	removed := map[string]int64{}
	var sweepErr error
	for _, jt := range tables {
		n, err := ctx.deleteDanglingRowsOf(c, jt)
		if n > 0 {
			removed[jt.Name] = n
		}
		if err != nil {
			sweepErr = fmt.Errorf("%s: %w", jt.Name, err)
			break
		}
	}
	reportDanglingJoinRows(ctx, removed)
	return removed, sweepErr
}

func (ctx *MahresourcesContext) deleteDanglingRowsOf(c context.Context, jt models.JoinTable) (int64, error) {
	db := ctx.db.WithContext(c)
	q := func(name string) string { return db.Statement.Quote(name) }
	table, a, b := q(jt.Name), q(jt.Columns[0].Column), q(jt.Columns[1].Column)
	dangling := fmt.Sprintf(
		"(NOT EXISTS (SELECT 1 FROM %s WHERE %s.%s = j.%s) OR NOT EXISTS (SELECT 1 FROM %s WHERE %s.%s = j.%s))",
		q(jt.Columns[0].RefTable), q(jt.Columns[0].RefTable), q(jt.Columns[0].RefColumn), a,
		q(jt.Columns[1].RefTable), q(jt.Columns[1].RefTable), q(jt.Columns[1].RefColumn), b,
	)
	selectBatch := fmt.Sprintf("SELECT j.%s AS a, j.%s AS b FROM %s j WHERE %s LIMIT ?", a, b, table, dangling)
	lock := ""
	if ctx.Config.DbType == constants.DbTypePosgres {
		lock = " FOR UPDATE SKIP LOCKED"
	}

	var total int64
	for {
		var batch []struct{ A, B int64 }
		if err := db.Raw(selectBatch, danglingJoinRowBatch).Scan(&batch).Error; err != nil {
			return total, err
		}
		if len(batch) == 0 {
			return total, nil
		}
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
		del := fmt.Sprintf(
			"DELETE FROM %s WHERE (%s, %s) IN (SELECT j.%s, j.%s FROM %s j WHERE (j.%s, j.%s) IN (VALUES %s) AND %s%s)",
			table, a, b, a, b, table, a, b, strings.Join(pairs, ", "), dangling, lock,
		)
		res := db.Exec(del, args...)
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		// A short batch was the last one. A batch that removed nothing was all
		// skipped (locked, or no longer dangling); reading again would return it
		// again.
		if len(batch) < danglingJoinRowBatch || res.RowsAffected == 0 {
			return total, nil
		}
	}
}

func reportDanglingJoinRows(ctx *MahresourcesContext, removed map[string]int64) {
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
	ctx.Logger().Info(models.LogActionSystem, "join_row", nil, "", message, details)
}
