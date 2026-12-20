---
sidebar_position: 2
---

# Database Configuration

SQLite and PostgreSQL are supported. This page covers setup and configuration for both.

## SQLite

SQLite works well for most deployments, even with millions of resources.

### Basic Setup

```bash
./mahresources -db-type=SQLITE -db-dsn=./mahresources.db -file-save-path=./files
```

Or with environment variables:

```bash
DB_TYPE=SQLITE
DB_DSN=./mahresources.db
```

### Build Requirements

Building from source requires build tags for full SQLite functionality:

```bash
go build --tags 'json1 fts5'
```

| Tag | Purpose |
|-----|---------|
| `json1` | Enables JSON query support for metadata fields |
| `fts5` | Enables Full-Text Search for notes and resources |

:::warning
Pre-built binaries include these tags. Only relevant when building from source.
:::

### In-Memory Database

For testing or ephemeral usage:

```bash
./mahresources -memory-db -file-save-path=./files
```

Or use the combined ephemeral flag:

```bash
./mahresources -ephemeral
```

`-memory-db` and `-ephemeral` use a temporary SQLite database file with WAL mode for better concurrency under test load. Treat it as transient scratch storage rather than durable persistence: the file lives in a private `mahresources-ephemeral-<uid>` directory of the system temp directory (`mahresources-ephemeral` on Windows), the server deletes it on a graceful shutdown (SIGINT or SIGTERM), and the next ephemeral start deletes the files of a server that was killed, which it recognizes by a `.lock` file beside the database that no process holds any more. If that directory exists but is not one mahresources made (it must belong to the same user, be closed to everyone else, and hold a `.mahresources-ephemeral` marker or be empty), an ephemeral start refuses with an error naming it rather than writing into it.

On Windows two of these do not hold: the server takes no lock there, so a killed server's files stay until deleted by hand, and it does not inspect the directory's ACLs, so point `TEMP` at a directory only your account can open.

### Seeding from Existing Database

Start with a copy of an existing database (useful for testing or demos):

```bash
./mahresources -memory-db -seed-db=./production.db -file-save-path=./files
```

Changes are made to the in-memory copy and lost when the server stops.

`-seed-db` requires `-memory-db` or `-ephemeral`, and is SQLite-only. Combining it with `-db-type=POSTGRES`, or naming a file that does not exist, fails at startup.

### Connection Pool Limits

For concurrent access scenarios (like parallel E2E tests), limit connections to reduce lock contention:

```bash
./mahresources -db-type=SQLITE -db-dsn=./test.db -max-db-connections=2
```

## PostgreSQL

PostgreSQL is recommended for multi-user deployments or when you need advanced database features.

### Basic Setup

```bash
JOB_REPLAY_KEY="<your key>" ./mahresources \
  -db-type=POSTGRES \
  -db-dsn="host=localhost port=5432 user=mahresources password=secret dbname=mahresources sslmode=disable" \
  -file-save-path=./files
```

The DSN follows standard PostgreSQL connection string format.

PostgreSQL also needs `JOB_REPLAY_KEY`, the key that seals background Job
input. Generate it once with `openssl rand -base64 32`, keep it with your
database credentials, and set the same value on every start; startup refuses
without it. See [Job Replay Key](../configuration/advanced.md#job-replay-key).

### With SSL

```bash
DB_TYPE=POSTGRES
DB_DSN="host=db.example.com port=5432 user=app password=secret dbname=mahresources sslmode=require"
```

### Read-Only Connection for Saved Queries

Point saved SQL Queries at a read-only role, on the primary or a replica, so their arbitrary SQL never runs as the application's own role:

```bash
./mahresources \
  -db-type=POSTGRES \
  -db-dsn="host=primary.db user=app password=secret dbname=mahresources" \
  -db-readonly-dsn="host=replica.db user=mahres_readonly password=other dbname=mahresources"
```

On PostgreSQL the server runs each saved query in a read-only transaction and checks that this role can read the content tables and nothing else. `./mahresources -print-readonly-role-sql=mahres_readonly` prints the SQL that creates such a role; run it on the primary (a replica inherits its roles). With `-auth` on, saved queries are disabled until the role passes the check; see [Saved Queries](../features/saved-queries.md#the-postgresql-read-only-role). On SQLite the server enforces read-only access and the table list itself, whatever this DSN contains.

This connection is used by exactly one code path: executing a saved SQL Query at `/query`. Ordinary reads (lists, single-item fetches, search, MRQL) all go through the `-db-dsn` connection, so this setting offloads no general read traffic.

## Database Logging

Control database query logging with `-db-log-file`:

| Value | Behavior |
|-------|----------|
| `STDOUT` | Log queries to standard output |
| *(empty)* | Disable query logging |
| `/path/to/file` | Log queries to specified file |

```bash
# Log to stdout (useful for debugging)
./mahresources -db-type=SQLITE -db-dsn=./test.db -db-log-file=STDOUT

# Log to file
./mahresources -db-type=SQLITE -db-dsn=./test.db -db-log-file=/var/log/mahresources-db.log
```

### Slow Query Logging

Set `-db-slow-query-threshold` to record only queries that exceed a duration, so they can be reviewed and optimized later:

```bash
./mahresources -db-type=SQLITE -db-dsn=./test.db -db-slow-query-threshold=200ms
```

Slow queries are written to two places:

- **The DB log.** With `-db-log-file` unset, slow queries (and query errors) go to STDOUT on their own. With `-db-log-file` set, the full query log is kept and slow queries are additionally tagged with a `SLOW SQL >=` prefix.
- **The application log.** Each slow query is stored as a warning log entry with entity type `sql`, browsable at `/logs` (filter by level `warning`) and via `GET /v1/logs`. The entry's details contain the SQL text, duration in milliseconds, row count, and the code location that issued the query. Entries are subject to the usual `-cleanup-logs-days` retention.

Application-log writes are asynchronous and never block queries; under sustained load, excess entries are dropped rather than queued. Statements against the log table itself are never recorded.

## Startup Optimizations

On large databases with millions of resources, certain startup operations can be slow.

### Skip Full-Text Search Initialization

```bash
./mahresources -skip-fts -db-type=SQLITE -db-dsn=./large.db -file-save-path=./files
```

Skips FTS index creation and update at startup. Search still works: it falls back to LIKE (ILIKE on PostgreSQL) matching, which is slower on large tables and has no relevance ranking or tokenization.

### Skip Version Migration

```bash
./mahresources -skip-version-migration -db-type=SQLITE -db-dsn=./large.db -file-save-path=./files
```

Skips the resource version migration that runs at startup. Safe to use after the initial migration has completed.

## Configuration Reference

| Flag | Env Variable | Description |
|------|--------------|-------------|
| `-db-type` | `DB_TYPE` | Database type: `SQLITE` or `POSTGRES` |
| `-db-dsn` | `DB_DSN` | Database connection string |
| `-db-readonly-dsn` | `DB_READONLY_DSN` | Connection that saved SQL Queries execute on |
| `-print-readonly-role-sql` | | Print the PostgreSQL SQL that creates a read-only role with this name for `DB_READONLY_DSN`, then exit |
| `-db-log-file` | `DB_LOG_FILE` | Query log destination |
| `-db-slow-query-threshold` | `DB_SLOW_QUERY_THRESHOLD` | Log queries slower than this duration (e.g. `200ms`) to the DB log and the application log; `0` disables |
| `-memory-db` | `MEMORY_DB=1` | Use in-memory SQLite |
| `-seed-db` | `SEED_DB` | SQLite file to seed memory-db |
| `-max-db-connections` | `MAX_DB_CONNECTIONS` | Connection pool size limit |
| `-skip-fts` | `SKIP_FTS=1` | Skip FTS initialization |
| `-skip-version-migration` | `SKIP_VERSION_MIGRATION=1` | Skip version migration |
