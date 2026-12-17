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

// danglingJoinRowWindow bounds how many rows of a join table, in walk order,
// one read for dangling rows examines. Without it, a read in a large table with
// few dangling rows would scan to the end in one statement: an unbounded scan,
// long enough to run into an operator's statement_timeout on every sweep. Each
// read is one statement: it takes the window, the next rows after the cursor
// in the key's index, into a materialized CTE and checks only those rows'
// parents, so a row written into the window's key range while the walk runs is
// one of the window's rows or not read at all, never one more. From the same
// set it returns all of the window's dangling rows (at most a window of them)
// and the window's last key and size, so the next read starts after the last
// row examined, dangling or not, and no row is examined twice. The rows the
// windows find are deleted danglingJoinRowBatch at a time, and the rows short
// of a batch are carried into the next window, so a sparse table does not cost
// one delete (and, on PostgreSQL, one round of table locks) per window, and a
// dense one costs one read per window, not one per batch. A variable so tests
// can shrink it.
var danglingJoinRowWindow = 10_000

// danglingJoinRowsBeforeRead, when set, runs before each read of a window.
var danglingJoinRowsBeforeRead func(table string)

// danglingJoinRowsAfterRead, when set, runs after each read of a window with
// the number of dangling rows it returned and the number of rows it examined
// (the window's size).
var danglingJoinRowsAfterRead func(table string, rows, examined int)

// danglingJoinRowSweepFirstRun delays the first sweep after start (or one
// interval, if that is shorter), so it does not add to startup's own work. A
// variable so tests can shorten it.
var danglingJoinRowSweepFirstRun = 5 * time.Minute

// danglingJoinRowsBeforeDelete, when set, runs before each batch's delete,
// after the read that completed the batch (on PostgreSQL, before the batch's
// transaction begins). Tests use it to change the database between the read
// and the delete.
var danglingJoinRowsBeforeDelete func(table string)

// danglingJoinRowsTableStart, when set, runs as the sweep starts each table.
var danglingJoinRowsTableStart func(table string)

// errDanglingJoinRowSweepInTransaction is returned by DeleteDanglingJoinRows
// on a context bound to a transaction.
var errDanglingJoinRowSweepInTransaction = errors.New("the dangling join row sweep runs its own transactions and cannot run inside one")

// danglingJoinRowsAfterLock, when set, runs in a PostgreSQL batch's
// transaction once its table locks are granted, before its delete.
var danglingJoinRowsAfterLock func(table string)

// danglingJoinRowLockRefused, when set, runs each time a PostgreSQL batch's
// table lock is refused or its delete runs past danglingJoinRowDeleteTimeout,
// after its transaction has rolled back and before the batch is tried again or
// deferred. Tests use it to end the contention at a known point.
var danglingJoinRowLockRefused func(table string)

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
			_, err := ctx.DeleteDanglingJoinRows(stop)
			if stop.Err() != nil {
				// A table that failed before shutdown interrupted the sweep is
				// still worth reporting; the interruption is not.
				err = withoutCancellation(err)
			}
			if err != nil {
				log.Printf("Warning: dangling join row sweep: %v", err)
			}
			timer.Reset(interval)
		}
	}()
	return done
}

// withoutCancellation drops, from err or the errors it joins, those caused by
// cancellation, and returns what is left (nil if nothing).
func withoutCancellation(err error) error {
	if err == nil {
		return nil
	}
	parts := []error{err}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		parts = joined.Unwrap()
	}
	var kept []error
	for _, e := range parts {
		if !errors.Is(e, context.Canceled) && !errors.Is(e, context.DeadlineExceeded) {
			kept = append(kept, e)
		}
	}
	return errors.Join(kept...)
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
// row is dangling. The walk ends at the greatest key (on SQLite, rowid) the
// table holds when the walk starts it, and an empty table is not walked; a row
// written later with a greater key waits for the next sweep. On SQLite a new
// row normally gets a greater rowid, so rows written during the walk wait. On
// PostgreSQL the key is a pair, and a row written later can sort below the
// bound and after the cursor (resource_tags is keyed tag_id first, so a new
// link to a lower tag id does), where the same walk reaches it. A dangling row
// arises only from a delete that commits while a link to the deleted row is
// written, so ordinary use does not write them fast enough to keep the walk on
// one table.
// Each read examines one window: the next danglingJoinRowWindow rows after the
// cursor, chosen and checked in the same statement, so no read scans more than
// that, however few dangling rows the table holds and however many rows are
// written into the window's key range meanwhile; the next window starts after
// the last row the read examined, so no row is examined twice. The read returns
// all of the window's dangling rows; they are deleted danglingJoinRowBatch at
// a time, and the rows short of a batch are carried into the next window (and
// deleted when the walk ends). Each batch is read first, apart from its
// delete, and a read takes no write lock: on SQLite it is a plain query,
// outside any transaction, so it never holds the writer lock; on PostgreSQL it
// runs in a
// short READ ONLY transaction, so its ACCESS SHARE lock on the tables it reads
// lasts only as long as the read. That lock waits only behind ACCESS EXCLUSIVE
// on a table (ALTER TABLE, VACUUM FULL) or on an index the read uses (a
// REINDEX rebuilding it), and the transaction's lock_timeout
// (danglingJoinRowReadLockTimeout; it bounds the wait for a lock, not the
// scan) ends the wait: the table fails and the sweep goes on to the next. The
// primary key's columns, from the catalog, and the greatest key are read the
// same way, in one such transaction. The delete
// then names the positions the read found and checks again that a side is
// missing, so a row whose missing side appeared in between survives.
//
// Both PostgreSQL transactions, the read and the batch, set row_security off.
// An existence check sees only the rows the role may see, so under row-level
// security a parent a policy hides would look missing, and its live links
// would be deleted. With row_security off, a statement a policy would filter
// fails instead (PostgreSQL grants no bypass by it), and the table is reported
// as failed.
//
// On SQLite the delete removes, at the batch's rowids, the rows that are
// dangling when it runs: at most danglingJoinRowBatch rows, never a live one.
// SQLite reuses the rowid of a deleted row with the highest rowid, so the row
// at one of those rowids may by then be another link than the one read; it is
// deleted only if it is dangling too. The delete is one statement and writers
// are serialized: a transaction with uncommitted writes holds the writer lock,
// so the delete waits for it to commit (up to busy_timeout, like any other
// write) and then sees what it wrote, and nothing changes under the delete.
//
// On PostgreSQL the read also returns each row's ctid, and the delete looks
// the rows up by ctid (a TID scan: a few hundred tuple fetches, whatever
// indexes the planner would otherwise pick) and deletes a row only if the
// tuple at that ctid still holds the key read there and that key is still
// dangling. A row updated or moved since the read (an UPDATE, VACUUM FULL) is
// no longer at its ctid and is left for a later sweep; a row with another key
// at that ctid is not deleted in its place. The check is on the key, not on
// the tuple version: a row deleted and inserted again with the same key that
// lands at the same ctid (after VACUUM FULL) is deleted if, like the row read
// there, it is dangling, which no live link is. A ctid names a tuple within
// one physical table, so in a partitioned join table each partition can have
// a tuple at it; the delete removes the tuples its check passed by table oid
// and ctid together, never another partition's tuple at the same ctid.
//
// The delete's check reads its statement snapshot, which misses a side another
// transaction has written but not committed (a tag recreated with its old id,
// which a Save on a tag deleted under it does, in a transaction that then
// finds its link already there), and one committed after the snapshot. So
// each batch runs in one READ COMMITTED transaction that first locks the join
// table IN ROW EXCLUSIVE MODE NOWAIT, the lock its delete needs, and then the
// tables it points at IN SHARE MODE NOWAIT. SHARE conflicts with the ROW
// EXCLUSIVE lock that an insert, update or delete holds on its table until its
// transaction ends; ROW EXCLUSIVE on the join table conflicts with the SHARE
// lock of a non-concurrent CREATE INDEX on it. Either refused lock rolls the
// batch back, and it is tried again (danglingJoinRowLockAttempts attempts in
// all, danglingJoinRowLockRetryDelay apart) and then counted as deferred and
// left for a later sweep; the walk goes on past it. Taking the join table
// first means the sweep never holds the parent tables while waiting for it.
// Once the parent lock is granted, every earlier write to those tables has
// committed and no new one can start until the batch commits, so the delete,
// a later statement with a newer snapshot, sees exactly the rows that exist
// while it runs. The delete takes its rows FOR UPDATE SKIP LOCKED, so it does
// not wait on a row lock either (an unlink or a delete holding the row): such
// a row is skipped, not counted (neither removed nor deferred), and left for a
// later sweep. A join row another transaction updated and committed after the
// delete's snapshot but before the delete reached it is locked in its new
// version, which READ COMMITTED checks again: at a new ctid, it fails the
// delete's conditions and is left. So none of the locks the batch takes explicitly waits: the sweep
// does not queue behind a writer's lock on the join table, its parent tables
// or a join row, and cannot deadlock with one. A lock the statements take
// implicitly (on an index a REINDEX is rebuilding, say) waits at most the
// batch's lock_timeout of one second, and then the batch is retried or
// deferred like a refused lock. lock_timeout bounds lock waits only, not
// planning or execution, so the batch also runs with JIT off and a
// statement_timeout of danglingJoinRowDeleteTimeout: a delete cancelled by it
// (SQLSTATE 57014, while c is not done) is rolled back, retried and deferred
// like a refused lock, while a cancellation of c ends the sweep. The app
// creates no partitioned join tables, where planning alone (JIT compiling a
// delete over a hundred partitions) has taken seconds, but the bound holds
// whatever the plan. statement_timeout bounds each statement, not the
// transaction, and the parent locks stay held between statements, so the batch
// also sets idle_in_transaction_session_timeout (danglingJoinRowIdleTimeout):
// a client that stalls between statements has its session ended by the
// server, which releases the locks, and the table fails. A write to the parent
// tables waits for at most one batch, and only for a batch that held dangling
// rows when it was read. danglingJoinRowDeleteTimeout bounds that batch's
// delete statement, not the write's wait, which also spans the batch's other
// statements and the gaps between them.
//
// A table that fails is reported in the returned error and the sweep goes on
// to the next; only cancellation of c ends it early. Either way the counts of
// what was removed are returned.
//
// The sweep owns its transactions: each PostgreSQL read and batch is its own
// transaction, at the isolation it needs. On a context bound to a transaction
// (WithTransaction), GORM's Transaction would only open a savepoint in it,
// keeping the outer transaction's isolation and snapshot, so the sweep refuses
// such a context and returns errDanglingJoinRowSweepInTransaction without
// touching the database.
func (ctx *MahresourcesContext) DeleteDanglingJoinRows(c context.Context) (map[string]int64, error) {
	removed, _, err := ctx.deleteDanglingJoinRows(c)
	return removed, err
}

// deleteDanglingJoinRows is DeleteDanglingJoinRows that also returns, per
// table, how many rows of batches it deferred (PostgreSQL only).
func (ctx *MahresourcesContext) deleteDanglingJoinRows(c context.Context) (removed, deferred map[string]int64, err error) {
	if _, inTransaction := ctx.db.Statement.ConnPool.(gorm.TxCommitter); inTransaction {
		return nil, nil, errDanglingJoinRowSweepInTransaction
	}
	tables, err := models.ManyToManyJoinTables(ctx.db)
	if err != nil {
		return nil, nil, err
	}
	removed, deferred = map[string]int64{}, map[string]int64{}
	var errs []error
	for _, jt := range tables {
		// A table that returned without an error (a short batch that succeeded
		// or was deferred) may have seen the cancellation only after its last
		// statement.
		if err := c.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		if danglingJoinRowsTableStart != nil {
			danglingJoinRowsTableStart(jt.Name)
		}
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
	// The walk ends at the highest rowid the table holds now (see
	// DeleteDanglingJoinRows); an empty table has nothing to walk.
	var last sql.NullInt64
	if err := db.Raw(fmt.Sprintf("SELECT MAX(rowid) FROM %s", table)).Row().Scan(&last); err != nil {
		return 0, 0, err
	}
	if !last.Valid {
		return 0, 0, nil
	}
	// The first read has no lower bound: an insert that names a rowid can give
	// a row zero, a negative rowid or the smallest int64. Each read is one
	// statement over one window (see danglingJoinRowWindow): w is the next
	// danglingJoinRowWindow rows after the cursor, up to last. It returns all of
	// w's dangling rows in rowid order (kind 0) and one row (kind 1) with w's
	// last rowid and its size.
	q := db.Statement.Quote
	readQuery := func(lower string) string {
		return fmt.Sprintf("WITH w AS MATERIALIZED (SELECT j.rowid AS sweep_rowid, j.%s, j.%s FROM %s j WHERE %sj.rowid <= ? ORDER BY j.rowid LIMIT ?) "+
			"SELECT 0 AS kind, j.sweep_rowid AS k, 0 AS n FROM w j WHERE %s "+
			"UNION ALL SELECT 1, COALESCE(MAX(sweep_rowid), 0), COUNT(*) FROM w ORDER BY 1, 2",
			q(jt.Columns[0].Column), q(jt.Columns[1].Column), table, lower, dangling)
	}
	// The delete names rowids only. One reused since the read holds another
	// link, deleted only if it is dangling too (see DeleteDanglingJoinRows).
	del := fmt.Sprintf("DELETE FROM %s WHERE rowid IN (SELECT j.rowid FROM %s j WHERE j.rowid IN ? AND %s)", table, table, dangling)
	read := func(cursor *int64) (rows []int64, lastRowid, size int64, err error) {
		var out []struct{ Kind, K, N int64 }
		if cursor == nil {
			err = db.Raw(readQuery(""), last.Int64, danglingJoinRowWindow).Scan(&out).Error
		} else {
			err = db.Raw(readQuery("j.rowid > ? AND "), *cursor, last.Int64, danglingJoinRowWindow).Scan(&out).Error
		}
		for _, r := range out {
			if r.Kind == 0 {
				rows = append(rows, r.K)
			} else {
				lastRowid, size = r.K, r.N
			}
		}
		return rows, lastRowid, size, err
	}
	deletePending := func(pending []int64) error {
		if danglingJoinRowsBeforeDelete != nil {
			danglingJoinRowsBeforeDelete(jt.Name)
		}
		res := db.Exec(del, pending)
		removed += res.RowsAffected
		return res.Error
	}
	var cursor *int64
	var pending []int64
	for {
		if danglingJoinRowsBeforeRead != nil {
			danglingJoinRowsBeforeRead(jt.Name)
		}
		rows, lastRowid, size, err := read(cursor)
		if err != nil {
			return removed, 0, err
		}
		if danglingJoinRowsAfterRead != nil {
			danglingJoinRowsAfterRead(jt.Name, len(rows), int(size))
		}
		// Delete every full batch; the rows short of one wait for the next
		// window's.
		pending = append(pending, rows...)
		for len(pending) >= danglingJoinRowBatch {
			if err := deletePending(pending[:danglingJoinRowBatch]); err != nil {
				return removed, 0, err
			}
			pending = pending[danglingJoinRowBatch:]
		}
		if size < int64(danglingJoinRowWindow) || lastRowid == last.Int64 {
			// A short window (or an empty one) ended at last, and a full one
			// that reached last leaves nothing after it to read.
			break
		}
		// The next window starts after this one's last row, dangling or not.
		cursor = &lastRowid
	}
	if len(pending) > 0 {
		if err := deletePending(pending); err != nil {
			return removed, 0, err
		}
	}
	return removed, 0, nil
}

// errJoinRowBatchDeferred rolls back a Postgres batch whose join table or
// parent tables another transaction holds in a conflicting mode.
var errJoinRowBatchDeferred = errors.New("join row batch deferred")

// A Postgres batch whose tables cannot be locked is tried this many times in
// all, this far apart, before it is deferred.
const (
	danglingJoinRowLockAttempts   = 5
	danglingJoinRowLockRetryDelay = 200 * time.Millisecond
)

// danglingJoinRowReadLockTimeout bounds how long a PostgreSQL read waits for
// its lock on a table (behind an ACCESS EXCLUSIVE lock). It does not bound the
// scan itself.
const danglingJoinRowReadLockTimeout = "5s"

// danglingJoinRowDeleteTimeout is the statement_timeout of a PostgreSQL batch:
// it bounds each of the batch's statements, its delete among them, whatever
// the plan. A variable only so tests that hold a delete at a gate can raise it.
var danglingJoinRowDeleteTimeout = 2 * time.Second

// danglingJoinRowIdleTimeout is the idle_in_transaction_session_timeout of a
// PostgreSQL batch. statement_timeout does not run between statements, while
// the batch still holds its locks, so a client that stalls there (a paused
// process, a lost network) would hold the parent tables without bound. Past
// this the server ends the session, which releases them, and the batch's next
// statement fails: the table is reported as failed.
const danglingJoinRowIdleTimeout = 2 * time.Second

// readJoinRowsPostgres runs read in a READ ONLY transaction whose lock_timeout
// is danglingJoinRowReadLockTimeout, so its locks last no longer than the read
// and it waits for none of them without bound. row_security is off, so a
// policy that would hide a row fails the read instead.
func readJoinRowsPostgres(db *gorm.DB, read func(tx *gorm.DB) error) error {
	return sweepTransactionError(db.Statement.Context, db.Transaction(func(tx *gorm.DB) error {
		for _, set := range []string{
			fmt.Sprintf("SET LOCAL lock_timeout = '%s'", danglingJoinRowReadLockTimeout),
			"SET LOCAL row_security = off",
		} {
			if err := tx.Exec(set).Error; err != nil {
				return err
			}
		}
		return read(tx)
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted, ReadOnly: true}))
}

// sweepTransactionError returns err, the result of a transaction the sweep
// began on c, with c's error in place of sql.ErrTxDone once c is done.
// database/sql rolls a transaction back on its own when its context is
// cancelled, so a cancellation after the last statement and before the commit
// makes the commit fail with sql.ErrTxDone: that is the cancellation, not a
// failure of the table. Any other error is returned as it is.
func sweepTransactionError(c context.Context, err error) error {
	if errors.Is(err, sql.ErrTxDone) && c.Err() != nil {
		return c.Err()
	}
	return err
}

// PostgreSQL error codes a batch handles: a lock it was refused or waited
// lock_timeout for, and a statement cancelled, by statement_timeout or (the
// same code) by a cancellation of the caller's context, which the caller
// therefore checks too.
const (
	sqlStateLockNotAvailable = "55P03"
	sqlStateQueryCanceled    = "57014"
)

// pgSQLState returns the SQLSTATE of the PostgreSQL error in err's chain, or ""
// if there is none. Only the code is compared, never the message, which can
// quote anything.
func pgSQLState(err error) string {
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) {
		return pgErr.SQLState()
	}
	return ""
}

// joinRowPosition is a Postgres join row as a batch's read found it: its ctid
// (as text) and its key.
type joinRowPosition struct {
	Tid  string
	A, B int64
}

func (ctx *MahresourcesContext) deleteDanglingRowsPostgres(c context.Context, jt models.JoinTable) (removed, deferred int64, err error) {
	db := ctx.db.WithContext(c)
	q := func(name string) string { return db.Statement.Quote(name) }
	table := q(jt.Name)
	var cols [2]models.JoinColumn
	var a, b string
	// The walk ends at the greatest key the table holds now (see
	// DeleteDanglingJoinRows), read with the key's columns; an empty table has
	// nothing to walk.
	var last []joinRowPosition
	if err := readJoinRowsPostgres(db, func(tx *gorm.DB) (err error) {
		if cols, err = joinKeyOrder(tx, jt); err != nil {
			return err
		}
		a, b = q(cols[0].Column), q(cols[1].Column)
		return tx.Raw(fmt.Sprintf("SELECT j.%s AS a, j.%s AS b FROM %s j ORDER BY j.%s DESC, j.%s DESC LIMIT 1", a, b, table, a, b)).Scan(&last).Error
	}); err != nil {
		return 0, 0, err
	}
	if len(last) == 0 {
		return 0, 0, nil
	}
	end := last[0]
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
	// The join table first: its delete needs ROW EXCLUSIVE, and waiting for
	// that with the parents held would hold up every write to them.
	locks := []string{
		fmt.Sprintf("LOCK TABLE %s IN ROW EXCLUSIVE MODE NOWAIT", table),
		fmt.Sprintf("LOCK TABLE %s IN SHARE MODE NOWAIT", strings.Join(parents, ", ")),
	}
	// Keyset pagination: each read is one statement over one window (see
	// danglingJoinRowWindow): w is the next danglingJoinRowWindow rows after
	// the cursor, none past end, taken in key order from the primary key's
	// index. It returns all of w's dangling rows in key order (kind 0) and one
	// row (kind 1) with w's last key and its size; an empty w returns nothing.
	// The casts keep Postgres from typing the parameters as text.
	pair := fmt.Sprintf("(j.%s, j.%s)", a, b)
	upTo := fmt.Sprintf("%s <= (CAST(? AS BIGINT), CAST(? AS BIGINT))", pair)
	afterCursor := fmt.Sprintf(" AND %s > (CAST(? AS BIGINT), CAST(? AS BIGINT))", pair)
	readQuery := func(lower string) string {
		return fmt.Sprintf("WITH w AS MATERIALIZED (SELECT j.ctid::text AS tid, j.%s, j.%s FROM %s j WHERE %s%s ORDER BY j.%s, j.%s LIMIT ?) "+
			"(SELECT 0 AS kind, j.tid, j.%s AS a, j.%s AS b, CAST(0 AS BIGINT) AS n FROM w j WHERE %s) "+
			"UNION ALL (SELECT 1, '', j.%s, j.%s, (SELECT COUNT(*) FROM w) FROM w j ORDER BY j.%s DESC, j.%s DESC LIMIT 1) ORDER BY 1, 3, 4",
			a, b, table, upTo, lower, a, b,
			a, b, dangling,
			a, b, a, b)
	}
	read := func(cursor *joinRowPosition) (rows []joinRowPosition, lastKey joinRowPosition, size int64, err error) {
		var out []struct {
			Kind int64
			Tid  string
			A, B int64
			N    int64
		}
		err = readJoinRowsPostgres(db, func(tx *gorm.DB) error {
			if cursor == nil {
				return tx.Raw(readQuery(""), end.A, end.B, danglingJoinRowWindow).Scan(&out).Error
			}
			return tx.Raw(readQuery(afterCursor), end.A, end.B, cursor.A, cursor.B, danglingJoinRowWindow).Scan(&out).Error
		})
		for _, r := range out {
			if r.Kind == 0 {
				rows = append(rows, joinRowPosition{Tid: r.Tid, A: r.A, B: r.B})
			} else {
				lastKey, size = joinRowPosition{A: r.A, B: r.B}, r.N
			}
		}
		return rows, lastKey, size, err
	}

	deleteBatch := func(batch []joinRowPosition) error {
		if danglingJoinRowsBeforeDelete != nil {
			danglingJoinRowsBeforeDelete(jt.Name)
		}
		// The ctids twice as an array, so both the delete and its subquery
		// are TID scans, and each with its key, so a tuple at a read ctid is
		// deleted only if it still holds the key read there. The delete takes
		// the tuples the subquery passed by table oid and ctid: in a
		// partitioned table another partition can have a tuple, unchecked, at
		// the same ctid.
		tids := make([]string, len(batch))
		rows := make([]string, len(batch))
		keyed := make([]any, 0, 3*len(batch))
		for i, row := range batch {
			tids[i] = `"` + row.Tid + `"`
			rows[i] = "(CAST(? AS tid), CAST(? AS BIGINT), CAST(? AS BIGINT))"
			keyed = append(keyed, row.Tid, row.A, row.B)
		}
		tidArray := "{" + strings.Join(tids, ",") + "}"
		args := append([]any{tidArray, tidArray}, keyed...)
		del := fmt.Sprintf(
			"DELETE FROM %s WHERE ctid = ANY(CAST(? AS tid[])) AND (tableoid, ctid) IN (SELECT j.tableoid, j.ctid FROM %s j WHERE j.ctid = ANY(CAST(? AS tid[])) AND (j.ctid, j.%s, j.%s) IN (VALUES %s) AND %s FOR UPDATE SKIP LOCKED)",
			table, table, a, b, strings.Join(rows, ", "), dangling,
		)
		var n int64
		attempt := func() error {
			return sweepTransactionError(c, db.Transaction(func(tx *gorm.DB) error {
				// lock_timeout bounds every other lock the batch waits for
				// while it holds the parents (the delete's own, implicit
				// ones): a timeout is lock_not_available too, so it is retried
				// and deferred like a refused LOCK TABLE. statement_timeout
				// bounds the rest of each statement (planning, execution),
				// idle_in_transaction_session_timeout the time between them
				// (see danglingJoinRowIdleTimeout), and JIT, whose compilation
				// can take seconds, is not worth it for a batch.
				// row_security: see readJoinRowsPostgres.
				for _, set := range []string{
					fmt.Sprintf("SET LOCAL idle_in_transaction_session_timeout = %d", danglingJoinRowIdleTimeout.Milliseconds()),
					"SET LOCAL lock_timeout = '1s'",
					fmt.Sprintf("SET LOCAL statement_timeout = %d", danglingJoinRowDeleteTimeout.Milliseconds()),
					"SET LOCAL jit = off",
					"SET LOCAL row_security = off",
				} {
					if err := tx.Exec(set).Error; err != nil {
						return err
					}
				}
				for _, lock := range locks {
					if err := tx.Exec(lock).Error; err != nil {
						// lock_not_available: another transaction holds the
						// table in a conflicting mode.
						if pgSQLState(err) == sqlStateLockNotAvailable {
							return errJoinRowBatchDeferred
						}
						return err
					}
				}
				if danglingJoinRowsAfterLock != nil {
					danglingJoinRowsAfterLock(jt.Name)
				}
				res := tx.Exec(del, args...)
				if code := pgSQLState(res.Error); code == sqlStateLockNotAvailable || (code == sqlStateQueryCanceled && c.Err() == nil) {
					return errJoinRowBatchDeferred
				}
				n = res.RowsAffected
				return res.Error
			}, &sql.TxOptions{Isolation: sql.LevelReadCommitted}))
		}
		// Writes to the parent tables are usually short, so a refused lock is
		// tried again a few times before the batch is deferred; otherwise a
		// steady stream of unrelated writes (the hash and thumbnail workers
		// update resources) could defer every batch.
		var err error
		for i := 0; i < danglingJoinRowLockAttempts; i++ {
			if i > 0 {
				select {
				case <-c.Done():
					return c.Err()
				case <-time.After(danglingJoinRowLockRetryDelay):
				}
			}
			if err = attempt(); !errors.Is(err, errJoinRowBatchDeferred) {
				break
			}
			if danglingJoinRowLockRefused != nil {
				danglingJoinRowLockRefused(jt.Name)
			}
		}
		switch {
		case errors.Is(err, errJoinRowBatchDeferred):
			deferred += int64(len(batch))
		case err != nil:
			return err
		default:
			removed += n
		}
		return nil
	}

	var cursor *joinRowPosition
	var pending []joinRowPosition
	for {
		if danglingJoinRowsBeforeRead != nil {
			danglingJoinRowsBeforeRead(jt.Name)
		}
		rows, lastKey, size, err := read(cursor)
		if err != nil {
			return removed, deferred, err
		}
		if danglingJoinRowsAfterRead != nil {
			danglingJoinRowsAfterRead(jt.Name, len(rows), int(size))
		}
		// Delete every full batch, whatever each removes or defers; the rows
		// short of one wait for the next window's.
		pending = append(pending, rows...)
		for len(pending) >= danglingJoinRowBatch {
			if err := deleteBatch(pending[:danglingJoinRowBatch]); err != nil {
				return removed, deferred, err
			}
			pending = pending[danglingJoinRowBatch:]
		}
		if size < int64(danglingJoinRowWindow) || (lastKey.A == end.A && lastKey.B == end.B) {
			// A short window (or an empty one) ended at end, and a full one
			// that reached end leaves nothing after it to read.
			break
		}
		// The next window starts after this one's last row, dangling or not.
		cursor = &lastKey
	}
	if len(pending) > 0 {
		if err := deleteBatch(pending); err != nil {
			return removed, deferred, err
		}
	}
	return removed, deferred, nil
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
