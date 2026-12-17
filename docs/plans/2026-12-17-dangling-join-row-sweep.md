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
  NULL or not an integer, and rows at zero or negative rowids.
  1. A plain read (no transaction, so no lock, and on SQLite no writer lock)
     picks up to 500 rows with a missing side.
  2. One `DELETE` removes exactly those rows, and only while a side is still
     missing: the anti-join is evaluated again inside the delete.
     - SQLite: writers are serialized. A transaction with uncommitted writes
       holds the writer lock, so the delete waits for it (up to
       `busy_timeout`) and then sees what it committed.
     - Postgres: the batch is one READ COMMITTED transaction that first runs
       `LOCK TABLE <the one or two parent tables> IN SHARE MODE NOWAIT`. SHARE
       conflicts with the ROW EXCLUSIVE lock every uncommitted insert, update
       or delete holds, so while a writer to a parent table is open the lock
       is refused (55P03): the batch is rolled back and tried again up to five
       times, 200 ms apart, then counted as deferred and left for a later
       sweep. Once granted, every earlier parent write has
       committed and none can start before the batch commits, so the delete's
       own snapshot is exact. The delete takes its rows `FOR UPDATE SKIP
       LOCKED`; a skipped row is left for a later sweep. The sweep never waits
       on a writer, so it cannot queue behind or deadlock with one; a writer
       to the parent tables waits for at most one batch's delete.
  3. Repeat until a read returns less than a full batch.
- A table that fails is reported in the returned error and the sweep goes on to
  the next; only cancellation ends it early.
- A join row whose two rows both exist is never deleted: an uncommitted link
  is invisible to the read, a parent that appears between the read and the
  delete is seen by the delete's check, and on Postgres a parent written by a
  still open transaction defers the batch, while one written during the
  delete waits for it.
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
  the periodic start removes rows.
- SQLite only: `0` disables the sweep; rows with a NULL or malformed key, and
  rows at zero, negative and the smallest rowids, are removed.
- Postgres only: a sweep does not wait on a row another transaction holds; a
  link inserted in a transaction still open while the sweep runs survives; a
  tag re-created with its old id and linked in a still open transaction defers
  the batch and keeps the link; a tag re-created while the delete runs waits on
  the sweep's table lock; an open, unrelated write to a parent table defers the
  batch, and the next sweep removes its rows.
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
  expression depth (1000); the delete now names pairs with a `VALUES` list.
- Mutation checks: dropping the recheck inside the delete fails
  `TestDanglingJoinRowRecheckedAtDelete`; dropping `SKIP LOCKED` makes
  `TestDanglingJoinRowSweepSkipsALockedRow_Postgres` time out.
- Smoke on a file SQLite database through the production driver: two dangling
  rows inserted by hand were removed on the first sweep, with a `/logs` entry
  giving the count per table.
- Correction to #222's note: a SQLite join table created by GORM does carry
  `ON DELETE CASCADE` foreign keys (`PRAGMA foreign_key_list(resource_tags)`).
  Postgres join tables do not. `bulk-resource-uploads.md` now says so.
