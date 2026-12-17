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
- Each table is walked once in its primary key's order, in batches of 500
  (keyset: each read starts after the last pair of the one before):
  1. A plain read (no transaction, so no SQLite writer lock) picks up to 500
     rows with a missing side.
  2. One `DELETE` removes exactly those pairs, and only while a side is still
     missing: the anti-join is evaluated again inside the delete. On Postgres
     the rows are picked `FOR UPDATE SKIP LOCKED`, so the sweep never waits on
     a row lock (an unlink or a delete holding the row) and cannot deadlock
     with one; a skipped row is left for a later sweep and the walk goes on
     past it. On SQLite each delete waits, up to `busy_timeout`, for the writer
     lock like any other write.
  3. Repeat until a read returns less than a full batch.
- On SQLite, rows with a NULL key column point at nothing and are deleted too.
- A table that fails is reported in the returned error and the sweep goes on to
  the next; only cancellation ends it early.
- A join row whose two rows both exist is never deleted. That includes a link
  committed while the sweep runs: an uncommitted link is invisible to the read,
  and a parent that appears between the read and the delete (an id being
  reused) is seen by the delete's own check.
- When rows were removed, the count per table is written to the server log
  (`log.Printf`, stderr) and, unless the sweep was cancelled, to the
  application log (`/logs`, action `system`, entity type `join_row`).
- Not exposed in `/admin/settings`: the comparable periodic sweeps (expired
  sessions, delete-manifest replay, plugin update checks) are boot settings, and
  the runtime settings hold retention periods, not intervals.

## Done when

- SQLite tests and `_Postgres` twins show: dangling rows on either side in every
  join table are removed and counted; live rows survive; more than one batch is
  removed; a parent that reappears between read and delete is spared; the
  periodic start removes rows.
- SQLite only: `0` disables the sweep; a row with a NULL key is removed.
- Postgres only: a sweep does not wait on a row another transaction holds, and a
  link inserted in a transaction still open while the sweep runs survives.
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
