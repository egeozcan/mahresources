# Dangling join row sweep

Follow-up from PR #222 (#124). Link writers write join rows only, through
`appendLinks`, and on Postgres the app's migrations create no join-table foreign
keys (a SQLite join table created by GORM has `ON DELETE CASCADE` ones), so a
delete that wins the race against a link insert can leave a join row whose
resource, note, group or tag no longer exists. Preloads fetch far rows by id and
skip it, but raw counts over the join tables include it: the admin overview's
Top Tags counts and its Orphaned Resources "without tags" and "without groups"
counts can be off. Nothing removes it.

## Behaviour

- A background sweep deletes join rows that point at a missing row on either
  side, in every many2many join table.
- The tables come from the models: `models.ManyToManyJoinTables` parses the
  GORM schemas reachable from Resource, Note, Group and Tag and returns each
  join table with its two columns and the table and key each column points at.
  A test parses every `many2many:` tag in `models/*.go` and fails when the
  enumeration misses one.
- It runs 5 minutes after start (or after one interval, if that is shorter), then
  every `-join-row-sweep-interval` / `JOIN_ROW_SWEEP_INTERVAL` (default `24h`).
  `0` turns it off. Same shape as `-plugin-update-interval`.
- Each table is walked once in batches of 500. Postgres walks by keyset in
  primary-key order (each read starts after the last pair of the one before);
  SQLite walks by rowid from the lowest, so it also reaches rows whose key is
  NULL or not an integer, and rows at zero or negative rowids. A walk ends at
  the greatest key (SQLite: rowid) the table held when the walk started it,
  read before the first batch (Postgres: in the read-only transaction that
  reads the key's column order); an empty table is not walked. A row written
  later with a greater key waits for the next sweep. On SQLite a new row
  normally gets a greater rowid; on Postgres the key is a pair, and a row
  written later can sort below the bound and after the cursor (`resource_tags`
  is keyed `tag_id` first, so a new link to a lower tag id does), where the
  same walk reaches it. A dangling row arises only from a delete that commits
  while a link to the deleted row is written, so ordinary use does not write
  them fast enough to keep the walk on one table.
  1. A read picks up to 500 rows with a missing side: on Postgres each row's
     ctid and key, on SQLite its rowid. On SQLite it is a plain query outside
     any transaction, so it never holds the writer lock. On Postgres it runs
     (as does the catalog read of the primary key's column order) in its own
     short READ ONLY transaction with `SET LOCAL lock_timeout = '5s'`: its
     ACCESS SHARE locks last only as long as the read, and they wait only
     behind ACCESS EXCLUSIVE on the table (ALTER TABLE, VACUUM FULL) or on an
     index the read uses (a REINDEX rebuilding it), at most 5 s (the timeout
     bounds the lock wait, not the scan). A timeout fails the table, and the
     sweep goes on to the next.
  2. One `DELETE` removes, at those positions, the rows that still have a
     missing side: the anti-join is evaluated again inside the delete.
     - SQLite: the delete names rowids. SQLite reuses the highest rowid once
       its row is gone, so a rowid may by then hold another link; that link
       is deleted only if it is dangling too. So a delete removes at most 500
       rows, each dangling when it runs, and never a live one. Writers are
       serialized: a transaction with uncommitted writes holds the writer
       lock, so the delete waits for it (up to `busy_timeout`) and then sees
       what it committed. Each delete releases the writer lock before the
       next read; SQLite does not grant the lock to waiting writers in turn,
       so a competing write stays subject to its own `busy_timeout` (there is
       no "at most one batch" bound as on Postgres).
     - Postgres: the delete looks the rows up by ctid (a TID scan, whatever
       index the planner would otherwise pick) and deletes a row only if the
       tuple at that ctid still holds the key read there and that key is still
       dangling. A row updated or moved since the read (UPDATE, VACUUM FULL)
       is not at its ctid any more and is left for a later sweep; a row with
       another key at that ctid is not deleted in its place. The check is on
       the key, not the tuple version: a row deleted and inserted again with
       the same key that lands at the same ctid (VACUUM FULL) is deleted, as
       dangling as the row read there.
       A ctid names a tuple within one physical table, so the delete removes
       the tuples its check passed by `(tableoid, ctid)`: in a partitioned
       join table another partition's tuple at the same ctid is not touched.
       A join row updated and committed after the delete's snapshot but
       before it locks the row is rechecked in its new version and left.
       The batch is one READ COMMITTED transaction that first runs
       `LOCK TABLE <join table> IN ROW EXCLUSIVE MODE NOWAIT` (the lock the
       delete needs; a non-concurrent `CREATE INDEX` on the join table holds
       SHARE, which refuses it) and then `LOCK TABLE <the one or two parent
       tables> IN SHARE MODE NOWAIT`. SHARE conflicts with the ROW EXCLUSIVE
       lock every uncommitted insert, update or delete holds, so while a
       writer to a parent table is open the lock is refused (55P03). A refused
       lock rolls the batch back; it is tried five times in all, 200 ms apart,
       and then counted as deferred and left for a later sweep. The join table
       is locked first so the sweep never holds the parents while waiting for
       it. Once both locks are granted, every earlier parent write has
       committed and none can start before the batch commits, so the delete's
       own snapshot is exact. The delete takes its rows `FOR UPDATE SKIP
       LOCKED`; a skipped row is counted neither as removed nor as deferred,
       and a later sweep reaches it. None of the locks the batch takes
       explicitly waits, so the sweep does not queue behind a writer's table
       or row lock and cannot deadlock with one; a writer to the parent tables
       waits for at most one batch. `lock_timeout` bounds lock waits
       only, so the batch also runs with `statement_timeout` 2 s and `jit`
       off: a delete the timeout cancels (57014, while the caller's context is
       not done) is rolled back, retried and deferred like a refused lock, and
       a cancellation of the caller's context ends the sweep. The app creates
       no partitioned join tables (where a JIT-compiled delete over a hundred
       partitions took seconds), but the bound holds whatever the plan.
       `statement_timeout` bounds each statement, not the transaction, and
       the parent locks stay held between statements, so the batch also sets
       `idle_in_transaction_session_timeout` 2 s: a sweep that stalls between
       statements has its session ended by the server, which releases the
       locks, and the table fails. 2 s bounds the delete statement, not a
       competing write's whole wait.
     - Postgres, both transactions: `SET LOCAL row_security = off`. The
       existence checks see only the rows the role may see, so a parent a
       row-level security policy hides would look missing and its live links
       dangling. With it off, a query a policy would filter fails instead, and
       the table is reported as failed.
  3. Repeat until a read returns less than a full batch.
- A table that fails is reported in the returned error and the sweep goes on to
  the next; only cancellation ends it early (a commit that fails with
  `sql.ErrTxDone` because the cancellation rolled its transaction back reports
  the cancellation, not a table failure), checked before each table starts,
  so a table that returned without an error after the cancellation is the
  last. The periodic sweep logs those
  failures even when shutdown interrupted it; it does not log the
  interruption itself.
- The sweep owns its transactions. Called on a context bound to a transaction
  (`WithTransaction`), where GORM's `Transaction` would only open a savepoint
  with the outer isolation and snapshot, it returns an error and touches
  nothing.
- A join row whose two rows both exist is never deleted: a row is deleted only
  if it is dangling at delete time. On PostgreSQL it must also still be at the
  ctid read and hold the key read there; on SQLite the delete selects by rowid
  alone and checks afresh that the row now at that rowid is dangling. An
  uncommitted link
  is invisible to the read, a parent that appears between the read and the
  delete, or a live link at a reused SQLite rowid, is seen by the delete's
  check, and on Postgres a parent written by a still open transaction defers
  the batch, while one written during the delete waits for it.
- When rows were removed or deferred, the counts are written to the server log
  (`log.Printf`, stderr). When rows were removed, the count per table also goes,
  unless the sweep was cancelled, to the application log (`/logs`, action
  `system`, entity type `join_row`).
- Not exposed in `/admin/settings`: the comparable periodic sweeps (expired
  sessions, delete-manifest replay, plugin update checks) are boot settings, and
  the runtime settings hold retention periods, not intervals.

## Done when

- SQLite tests and `_Postgres` twins show: dangling rows on either side in every
  join table are removed and counted; live rows survive; more than one batch is
  removed, at most 500 rows a delete; a parent that reappears between read and
  delete is spared (on Postgres a row trigger shows the row was never deleted);
  the periodic start removes rows; dangling rows written during a sweep with
  keys past the walk's bound wait for the next one, and the sweep reaches the
  later tables;
  a sweep cancelled in a table in the middle
  starts no later table; a sweep called inside `WithTransaction` returns an
  error and deletes nothing; a table failure in a periodic sweep that shutdown
  interrupted is still logged, the cancellation is not.
- SQLite only: `0` disables the sweep; an interval shorter than the first-run
  delay starts the first sweep after one interval; rows with a NULL or
  malformed key, and rows at zero, negative and the smallest rowids, are
  removed.
- Postgres only: a sweep does not wait on a row another transaction holds and
  counts the rows it skips neither as removed nor as deferred; the keyset walk
  compares the whole key in its order (several tags over overlapping resource
  ids, batch boundaries inside a tag, in `resource_tags`, keyed `tag_id` first);
  a cancellation after a batch's delete and before its commit is reported as
  the cancellation; a
  link inserted in a transaction still open while the sweep runs survives; a
  tag re-created with its old id and linked in a still open transaction defers
  the batch and keeps the link; a tag re-created while the delete runs waits on
  the sweep's table lock; an open, unrelated write to a parent table defers the
  batch, and the next sweep removes its rows; an index build holding the
  join table defers the batch without holding up writes to a parent table; a
  parent write that commits after the first refused lock lets the retry
  succeed; a row moved since the read, or another row at its ctid, is left; in
  a partitioned join table a live row at the dangling row's ctid in another
  partition survives; a join table held ACCESS EXCLUSIVE fails within the read
  lock timeout and the sweep still cleans the tables after it; a dangling row
  relinked to an existing resource while the delete waits after its snapshot
  is kept (a row trigger shows no deletion, and records the deletion of a
  second row left dangling); a dangling row deleted and inserted again with
  the same key at the same ctid is deleted; a delete past its statement
  timeout is retried and deferred while parent writes wait at most one
  timeout, and a cancellation during it ends the sweep without a retry; a
  batch idle with its locks held is ended by the server within the idle
  timeout, the waiting parent write goes through, the table fails and the next
  sweep removes its rows; the SQLSTATE is read from the error, not its message;
  the `pg_locks` watch sees a `LOCK TABLE` that waits; a
  cancellation at the last refused lock of a short batch starts no later
  table; a non-superuser sweep under a row-level security policy that hides
  a tag fails the table, at the read or at the delete's recheck, and keeps
  the live link; none of the deferral tests sees a `LOCK TABLE` waiting in
  `pg_locks`.
- SQLite (server driver): a live link at a reused rowid survives; a delete
  behind an open writer that re-creates the missing parent waits for it and
  keeps the link on commit, removes the row on rollback.
- Docs: `docs/architecture/configuration.md`, docs-site configuration overview
  and advanced pages.
- Go suites (SQLite, Postgres) and the E2E suites pass; CI green.

## Checklist

- [x] `models.ManyToManyJoinTables` + source-scan test
- [x] `DeleteDanglingJoinRows` + `StartDanglingJoinRowSweep`, tests first
- [x] Postgres twins, SKIP LOCKED and open-transaction tests
- [x] Flag, env var, wiring in `main.go` with shutdown wait
- [x] Docs
- [x] Suites, PR, CI

## Review

- Red first: the batch test caught an OR chain of 500 pairs exceeding SQLite's
  expression depth (1000). SQLite's delete now names a list of rowids; only
  Postgres names rows with a `VALUES` list, of (ctid, key) triples beside a
  ctid array for the TID scan.
- Mutation checks: dropping the recheck inside the delete fails
  `TestDanglingJoinRowRecheckedAtDelete`; dropping `SKIP LOCKED` makes
  `TestDanglingJoinRowSweepSkipsALockedRow_Postgres` time out.
- Smoke on a file SQLite database through the production driver: two dangling
  rows inserted by hand were removed on the first sweep, with a `/logs` entry
  giving the count per table.
- Correction to #222's note: a SQLite join table created by GORM does carry
  `ON DELETE CASCADE` foreign keys (`PRAGMA foreign_key_list(resource_tags)`).
  Postgres join tables do not. `bulk-resource-uploads.md` now says so.
- Review loop (pi, GPT-6.3-astra, 8 rounds). Blocking findings per round:
  3, 2, 2, 1, 2, 2, 2, 0.
  - Round 1-2: keyset walks, per-table error isolation, SQLite rowid walk
    (NULL and malformed keys), indexed parent checks.
  - Rounds 2-3 showed a parent can come back under its old id (GORM `Save`
    falls back to `Create`, e.g. `UpdateTag`), so a recheck alone cannot be
    exact on Postgres. Redesigned: each batch takes `SHARE NOWAIT` on its
    parent tables and `ROW EXCLUSIVE NOWAIT` on the join table, then deletes.
  - Rounds 4-7 hardened the guard rails: ctid/tableoid addressing, refusing a
    transaction-bound handle, `row_security`, `jit`, statement and idle
    timeouts, bounded reads.
  - Declined: SQLite busy_timeout vs the 5 s shutdown wait (same as the other
    sweeps); a blocked `/logs` insert under an operator-held lock; an
    unreachable model redeclaring a join table; temporary tables and a
    user-added `rowid` column shadowing the schema (nothing in the app creates
    either); a sparse-table read under an operator `statement_timeout`.
  - Follow-ups: the `Save`-to-`Create` resurrection of concurrently deleted
    rows (pre-existing, 57 call sites); windowed candidate reads for very
    sparse tables.
