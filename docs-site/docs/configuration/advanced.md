---
sidebar_position: 4
---

# Advanced Configuration

External tool integration, hash worker settings, network timeouts, and startup optimizations.

## External Tools

External tools generate thumbnails for videos and office documents.

### FFmpeg (Video Thumbnails)

FFmpeg generates thumbnails from video files.

```bash
./mahresources -ffmpeg-path=/usr/bin/ffmpeg -db-type=SQLITE -db-dsn=./db.sqlite -file-save-path=./files
```

Or with environment variables:

```bash
FFMPEG_PATH=/usr/bin/ffmpeg
```

If not specified, FFmpeg is auto-detected from your PATH.

### LibreOffice (Office Document Thumbnails)

LibreOffice generates thumbnails for Word documents, spreadsheets, and presentations.

```bash
./mahresources -libreoffice-path=/usr/bin/soffice -db-type=SQLITE -db-dsn=./db.sqlite -file-save-path=./files
```

Or with environment variables:

```bash
LIBREOFFICE_PATH=/usr/bin/soffice
```

Auto-detected from your PATH (`soffice` or `libreoffice`) if not specified.

:::tip macOS
On macOS, LibreOffice is typically at:
```
/Applications/LibreOffice.app/Contents/MacOS/soffice
```
:::

## Hash Worker Configuration

A background worker calculates perceptual hashes for images, enabling visual similarity search.

### Worker Settings

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-hash-worker-count` | `HASH_WORKER_COUNT` | `4` | Number of concurrent workers |
| `-hash-batch-size` | `HASH_BATCH_SIZE` | `500` | Resources processed per batch |
| `-hash-poll-interval` | `HASH_POLL_INTERVAL` | `1m` | Time between batch cycles |
| `-hash-similarity-threshold` | `HASH_SIMILARITY_THRESHOLD` | `10` | Maximum Hamming distance for similarity |
| `-hash-ahash-threshold` | `HASH_AHASH_THRESHOLD` | `5` | Max AHash Hamming distance for the secondary similarity check; `0` disables it |
| `-hash-worker-disabled` | `HASH_WORKER_DISABLED=1` | `false` | Disable the hash worker entirely |
| `-hash-cache-size` | `HASH_CACHE_SIZE` | `100000` | Max entries in hash similarity LRU cache |

### Tuning for Your Hardware

**High-performance server:**
```bash
./mahresources \
  -hash-worker-count=8 \
  -hash-batch-size=1000 \
  -hash-poll-interval=30s \
  ...
```

**Resource-constrained environment:**
```bash
./mahresources \
  -hash-worker-count=1 \
  -hash-batch-size=100 \
  -hash-poll-interval=5m \
  ...
```

**Disable entirely:**
```bash
./mahresources -hash-worker-disabled ...
```

### Similarity Threshold

The `-hash-similarity-threshold` controls how similar images must be to be considered matches:

- **Lower values** (e.g., 5): Stricter matching, finds near-duplicates only
- **Higher values** (up to the maximum of 11): Looser matching, finds more variations. Pairs are only stored up to distance 11, so a larger value has no additional effect and the runtime setting refuses it
- **Default (10)**: Good balance for finding similar images

## Thumbnail Worker Configuration

A background worker generates thumbnails for video files using FFmpeg. It runs in batch cycles, similar to the hash worker.

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-thumb-worker-count` | `THUMB_WORKER_COUNT` | `2` | Concurrent thumbnail workers |
| `-thumb-worker-disabled` | `THUMB_WORKER_DISABLED=1` | `false` | Disable the thumbnail worker entirely |
| `-thumb-batch-size` | `THUMB_BATCH_SIZE` | `10` | Videos processed per backfill cycle |
| `-thumb-poll-interval` | `THUMB_POLL_INTERVAL` | `1m` | Time between backfill cycles |
| `-thumb-backfill` | `THUMB_BACKFILL=1` | `false` | Backfill thumbnails for existing videos |

Enable backfill to generate thumbnails for videos that were uploaded before FFmpeg was configured:

```bash
./mahresources \
  -thumb-backfill \
  -thumb-worker-count=4 \
  -thumb-batch-size=50 \
  ...
```

### Video Thumbnail Settings

Fine-tune individual video thumbnail generation:

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-video-thumb-timeout` | `VIDEO_THUMB_TIMEOUT` | `30s` | Timeout for a single FFmpeg thumbnail job |
| `-video-thumb-lock-timeout` | `VIDEO_THUMB_LOCK_TIMEOUT` | `60s` | Timeout waiting for a thumbnail lock |
| `-video-thumb-concurrency` | `VIDEO_THUMB_CONCURRENCY` | `4` | Max concurrent video thumbnail jobs |

## Network Timeouts

Configure timeouts for downloading remote resources:

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-remote-connect-timeout` | `REMOTE_CONNECT_TIMEOUT` | `30s` | Timeout for establishing connection |
| `-remote-idle-timeout` | `REMOTE_IDLE_TIMEOUT` | `60s` | Timeout when no data is received |
| `-remote-overall-timeout` | `REMOTE_OVERALL_TIMEOUT` | `30m` | Maximum total download time |
| `-remote-user-agent` | `REMOTE_USER_AGENT` | browser-like | User-Agent the server's own fetches send |

### For Slow Networks

```bash
./mahresources \
  -remote-connect-timeout=60s \
  -remote-idle-timeout=120s \
  -remote-overall-timeout=1h \
  ...
```

### For Large Files

```bash
./mahresources \
  -remote-overall-timeout=2h \
  ...
```

## MRQL Query Timeout

Limits the maximum execution time for MRQL (Mahresources Query Language) queries:

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-mrql-query-timeout` | `MRQL_QUERY_TIMEOUT` | `10s` | Maximum execution time for a single MRQL query |

The same limit applies to each read of a list page or list endpoint that has an MRQL filter: its rows, their count, their tags and its timeline.

```bash
# Allow longer-running MRQL queries
./mahresources -mrql-query-timeout=30s ...
```

## Inline MRQL Page Query Budget

Bounds how many distinct MRQL queries a single page render may execute through inline `[mrql]` shortcodes:

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-mrql-page-query-budget` | `MRQL_PAGE_QUERY_BUDGET` | `200` | Maximum distinct inline `[mrql]` queries per page render; `0` disables |

Because a category's `Custom*` templates render once per card, an entity-scoped `[mrql]` in a `CustomSummary` runs one query per card -- so a list page of many cards can execute many queries. Identical queries within a render are deduplicated by a per-page cache (free); each cache *miss* consumes one unit of budget. Once the budget is spent, further distinct queries render the standard MRQL error box ("inline query budget exceeded (N per page)…") instead of executing, and one warning per page is written to the [activity log](../features/activity-log.md) (entity type `mrql`).

The default of 200 is generous -- a three-query summary on a 20-card page is only 60. Raise it if a legitimately dense page trips the limit, or set `0` to disable entirely (deployments with millions of resources are the motivation for keeping it on).

```bash
# Raise the per-page inline-MRQL budget
./mahresources -mrql-page-query-budget=500 ...
```

## MRQL Natural-Language Generation

MRQL generation is optional. Configure a provider, model and key in the **AI generation** section at `/admin/settings`; DeepSeek, OpenRouter, OpenAI, Anthropic and a [custom OpenAI-compatible endpoint](./runtime-settings.md#custom-openai-compatible-endpoint) (llama.cpp, vLLM, LM Studio, Ollama) are supported. MRQL and templates can select different providers and models. Changes apply without restarting, and the [runtime settings reference](./runtime-settings.md#ai-providers-models-and-credentials) explains credential replacement, clearing/resetting and advanced call budgets. There are no boot flags for provider credentials.

| Env Variable | Default | Description |
|--------------|---------|-------------|
| `DEEPSEEK_API_KEY` | (disabled) | Boot fallback for the DeepSeek generation key |
| `OPENROUTER_API_KEY` | (disabled) | Boot fallback for the OpenRouter generation key; its provider/model must be selected at runtime |
| `OPENAI_API_KEY` | (disabled) | Boot fallback for the OpenAI generation key; its provider/model must be selected at runtime |
| `ANTHROPIC_API_KEY` | (disabled) | Boot fallback for the Anthropic generation key; its provider/model must be selected at runtime |
| `DEEPSEEK_MODEL` | `deepseek-flash` | DeepSeek model used to draft MRQL |
| `DEEPSEEK_TIMEOUT` | `20s` | Timeout for one DeepSeek MRQL generation call. Invalid duration values fail startup |

```bash
DEEPSEEK_API_KEY=sk-...
DEEPSEEK_MODEL=deepseek-flash
DEEPSEEK_TIMEOUT=20s
```

For the `/mrql` editor the server sends only the prompt text entered there plus syntax-only MRQL instructions. It does not send local tag lists, categories, saved queries, or database contents to the provider.

### Template Generation

The template provider/model selected at `/admin/settings` enables generation in the Category, Resource Category and Note Type editors when its key is configured. An existing `DEEPSEEK_API_KEY` deployment keeps working with DeepSeek by default. Before sending, a dialog shows the provider, models, call budgets and messages, including category identity, layout, current templates, schema, bounded samples and reference documentation as applicable. Drafts stay pending until Apply. See [Custom Templates](../features/custom-templates.md#generate-from-natural-language) for the data sent, repair and whole-template generation. By default a request runs as a [Generation run](../features/custom-templates.md#generation-runs) whose Turn cap, deadline and token budget are runtime settings; see the [runtime settings reference](./runtime-settings.md#ai-providers-models-and-credentials).

Each kind of template call can have a runtime model, output-token and timeout override for its selected provider. Other providers use their model's default reasoning. These existing environment settings remain DeepSeek's boot defaults; thinking overrides apply only to DeepSeek. Replace `<KIND>` below with `SLOT` (shared CustomCSS), `PAIR` (one HTML section and its CSS), `PLAN` (the whole-template design plan), `BUNDLE` (the single-call bundle profile) or `METASCHEMA`.

| Env Variable | Default | Description |
|--------------|---------|-------------|
| `DEEPSEEK_TEMPLATE_<KIND>_MODEL` | `DEEPSEEK_MODEL` | Model for this kind of template call. MRQL generation keeps its own model. |
| `DEEPSEEK_TEMPLATE_<KIND>_THINKING` | `off` | Accepts `on`/`off`, `true`/`false` or `1`/`0`. Thinking tokens count against the output budget. |
| `DEEPSEEK_TEMPLATE_<KIND>_TIMEOUT` | `DEEPSEEK_TIMEOUT` | Positive Go duration for one provider call, including time waiting for a provider slot. With thinking on, the default is `60s`, or `120s` for `BUNDLE`. |
| `DEEPSEEK_TEMPLATE_REPAIR` | `on` | One repair attempt for lint errors or incomplete pairs, when time permits. Accepts the same switch values as thinking. |

Invalid environment settings fail startup. With DeepSeek thinking off, the output budget is 4,000 tokens for `SLOT`, `PAIR` and `METASCHEMA`, 1,200 for `PLAN`, and 8,000 for `BUNDLE`. With thinking on it is 8,192 tokens, or 16,384 for `BUNDLE`. OpenRouter, OpenAI, Anthropic and the custom endpoint default to 8,192 tokens and 60s per call, or 16,384 tokens and 120s for `BUNDLE`, to leave room for model-default reasoning before visible output. Advanced runtime overrides can tune token caps and call timeouts.

A whole-template request uses a planning call followed by section pairs whenever it includes multiple sections or shared CSS. Its deadline is 55s for DeepSeek and 120s for other providers, independent of per-call overrides. At most five section calls run at once per request and eight template provider calls across the server. Repairs share the request's budget and use no extra rate-limit slot.

## Deferred Render Signing Key

The `[lazy]`, `[details]`, `[reload]` and `[autorefresh]` shortcodes hand the browser a sealed token to render part of a template with later. The key that seals those tokens is configured with an environment variable only.

| Env Variable | Default | Description |
|--------------|---------|-------------|
| `TEMPLATE_SIGNING_KEY` | (per-boot random) | Secret used to seal the `[lazy]`, `[details]`, `[reload]` and `[autorefresh]` deferred-render tokens |

When it is unset, each process generates a random key at boot, so a deferred region rendered by one process cannot be opened by another. Set it to a shared value across every process in a multi-process or load-balanced deployment. See [Shortcodes](../features/shortcodes.md).

## Job Replay Key

The Job control plane stores the input a background Job was accepted with as an
encrypted **replay envelope**, so a Retry can re-run the same work under current
authorization and policy. The key that seals those envelopes is configured with
an environment variable only -- there is no flag and no runtime setting, because
a key an administrator could change from `/admin/settings` is a key that can
render every stored envelope unreadable in one click.

| Env Variable | Default | Description |
|--------------|---------|-------------|
| `JOB_REPLAY_KEY` | (a private key file, or per-boot when the database is in-memory) | One or more comma-separated base64-encoded 32-byte keys. The first is active; the rest are decrypt-only, so a rotation keeps history readable |

| Deployment | What happens without `JOB_REPLAY_KEY` |
|------------|----------------------------------------|
| PostgreSQL | Startup refuses. Several processes or hosts may write one database, so a key generated by one of them is a key the others will not have |
| Persistent SQLite, with a data root (`-file-save-path`) | A private `0600` file `<file-save-path>/_job_replay_key` is created on first start and read on every later one |
| Persistent SQLite, no data root | Startup refuses: there is nowhere to keep a key the next process can find |
| In-memory database (`-memory-db`, `-ephemeral`) | A per-boot key is generated. The Jobs and their envelopes die with the process, so nothing outlives it |

Rotate by listing the new key first and the old one after it:

```bash
JOB_REPLAY_KEY="$(new-key-base64),$(old-key-base64)"
```

Envelopes record a non-secret SHA-256 fingerprint of the key that sealed them, so
rotation reads older envelopes with their own key and always writes with the
active one. A key the process does not hold is reported as exactly that, which is
a different failure from a tampered envelope.

The generated key file holds the same base64 form this variable accepts, so an
operator moving a single-process deployment to PostgreSQL can copy it into
`JOB_REPLAY_KEY` verbatim. How long a finished Job's envelope stays readable is
the runtime setting [`job_replay_retention`](./runtime-settings.md); the window
always starts when the Job finishes, never when it was accepted, and nonterminal
work is never purged.

The generated file is created with owner-only `0600` permissions. Keep the key
material protected like the database backup: without it, encrypted accepted
inputs cannot be replayed. During rotation, deploy the same ordered keyring to
every server process, with the new key first and prior keys after it. Remove an
old decrypt-only key only after no retained replay envelope refers to its key
ID; checking that all affected envelopes have expired or been explicitly
forgotten is part of the rotation.

## Job Writer Epoch and Safe Rollout

Every server checks the database's minimum Job writer epoch immediately after
opening the database and before schema migration, cleanup, plugin activation,
or dispatch. A binary that does not support the recorded minimum refuses to
start. This is the downgrade fence: an older process must not write rows or
legacy replay fields after a newer release advances the database.

For an epoch-advancing rollout:

1. Deploy a release that understands the new epoch to every database writer.
2. Drain and stop all older processes, including scheduled or standby hosts.
3. Run the migration/retirement step that verifies the retained inputs and
   advances the minimum epoch.
4. Confirm every instance starts with the advanced database before restoring
   normal traffic.

The Job Center release requires this barrier at startup. After draining every
older writer, start the new release with
`JOB_MIGRATION_WRITERS_DRAINED=1` (or `-job-migration-writers-drained`) until
the migration reaches `complete` and the minimum writer epoch is 2. Do not set
the attestation while an older writer is still connected. Later starts can
read the completed barrier from the database.

A new install needs no attestation. When the database holds no tables at the
moment the server opens it, no earlier release has written it, so the server
records writer epoch 2 before it creates any other table and the first start
completes the migration. On PostgreSQL, "no tables" means none in the
connection's current schema. Because the epoch is recorded first, a first start
that fails partway leaves a database the next start still migrates without the
attestation, and a release that supports only epoch 1 refuses it. A database
private to the process (`-memory-db` or `-ephemeral`, with or without
`-seed-db`) needs no attestation either: no other process can write it.

During rollout, an administrator can inspect the current barrier through
`GET /v1/admin/jobs/migration-readiness`. The response's `ready` field is true
only when the migration barrier is satisfied; `writerEpoch` reports the
database minimum, `phase` reports the current migration phase, `sourceCounts`
reports per-source counts, `blockers` lists remaining conditions, and
`reviewCandidates` lists unfinished Jobs to review (see the next section). The
endpoint is read-only and requires an administrator role. Check readiness
before admitting traffic after an epoch advance, and investigate every blocker
before proceeding.

Rollback after epoch advancement uses a compatible release that understands
the canonical schema. Do not roll back to a plaintext writer. Keep the release
that advanced the epoch available until the rollback window closes.

Two behaviours of paused downloads matter while processes of this release and
an earlier one run against one database. An earlier release recorded a
person's pause of a download as `blocked`. Each start of this release records
those Jobs as `paused`, and every process of this release looks for more every
five minutes, so ones an older process records later are moved too. And a download paused through the Job Center while an earlier-release
process is running its transfer is not paused there: that process does not
act on pause requests, so the Job reads **Pausing** until the transfer ends.
Cancel still stops it.

Legacy download and Job compatibility routes remain supported for at least one
documented release and six months after canonical cutover.

### Unfinished Jobs of accounts deleted before this release

A Job whose `execution_principal` column is empty was written before the Job
recorded which account it runs as, and that account is worked out from its
actor and owner. Deleting an account clears both references and, from this
release on, marks them (`actor_deleted`, `owner_deleted`), so such a Job ends
failed as `principal-missing` instead of running. A Job whose account was
deleted before this release carries no mark: with both references empty it
reads as work the server does for itself, and it would run with no account
check. Before admitting traffic after the upgrade, list the unfinished ones:

```sql
SELECT id, kind, title, state, accepted_at FROM jobs
WHERE state IN ('scheduled', 'queued', 'running', 'paused', 'blocked')
  AND execution_principal = ''
  AND owner_user_id IS NULL AND actor_user_id IS NULL
  AND owner_deleted = false AND actor_deleted = false;
```

The server finds the same rows itself. The readiness check reports them as
`reviewCandidates` (their count, and the oldest 100 by id, Kind, state and
acceptance time), and each start logs a warning naming them while any remain.
They do not make `ready` false and do not stop the server from starting,
because the row cannot tell them apart from legitimate work, and cancelling one
needs a running server.

A row here either belongs to an account deleted before this release or was
started with no account at all, such as plugin work that no request started;
the row does not record which. Judge each by its Kind, title and time, and
cancel the ones a person submitted, or any you cannot place, since cancelled
work can be submitted again. Cancel as an administrator with
`mr job command <id> cancel --confirm`, which reads the Job's current version
and sends an idempotency key for you. Through the API it is
`POST /v1/jobs/{id}/commands/cancel` with a JSON body carrying the Job's
current `version` from `GET /v1/jobs/{id}` as `expectedVersion` and a unique
`idempotencyKey` (see
[the Job Center API](../api/other-endpoints.md#canonical-job-center-api)).

Cancel works only where the Job offers it (`jobs get` lists its commands). Two
Kinds offer none while unfinished. For a `plugin-action` Job, disable the plugin
it belongs to until the Job has ended: a disabled plugin's waiting work does not
run. A `job-summary-export` Job summarizes Job history under the scope sealed
when it was accepted, and what it writes can be opened only by an
administrator, so it can be left to finish.

## Restoring a Pre-Retirement Backup

A database backup taken before plaintext retirement may contain old replay
payloads and URLs. Restore it into an isolated environment with the matching
file storage and `JOB_REPLAY_KEY`, then run the current migration and retirement
verification barrier again. Do not expose the restored instance or allow an old
writer to connect until the barrier verifies every retained source and the
writer epoch. Then inspect `GET /v1/admin/jobs/migration-readiness` as an
administrator and confirm `ready` is true and `blockers` is empty. A previous
completion marker is not proof for the restored copy.

Every start compares each scrubbed source row with the projection recorded when
it was scrubbed. A row that no longer matches is treated as restored: every such
row is re-examined in the same start, one whose input matches its canonical Job
is scrubbed again, and one that does not is quarantined and reported as a
`source-quarantined` blocker until it is resolved. A deferred download records
the Job it started on its row when it comes due, which can be after it was
scrubbed; that change alone is not a restored source. A deferred-download
source that was quarantined for it, and whose row still matches its scrubbed
projection, is returned to scrubbed at the next start.

A source row can outlive its Job: Job history retention deletes an ended Job and
keeps the source row and its mapping. Readiness does not ask for the replay
input of a Job that no longer exists, because retention deletes only Jobs that
have ended. Before the sources are retired, the migration treats such a source
as one whose replay input expired: it is not quarantined, and its plaintext is
scrubbed like any other expired source.

## Plugin Command Runtime Ownership

Plugin command runs and command imports use an exclusive staging-root lease and
a database runtime fence. The supported deployment has one fenced command
runtime owner per database and staging namespace. Other Job Kinds and the Job
Service may run on multiple processes, but independent command runtimes with
different staging roots must not share one database. A replacement owner must
prove the prior process and its child process groups are quiescent before it
dispatches or cleans up work.

## Upload and Request Size Limits

Bound the size of request bodies the server accepts:

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-max-upload-size` | `MAX_UPLOAD_SIZE` | `2147483648` (2 GiB) | Maximum per-upload body size in bytes for resource and version uploads; `0` = unlimited |
| `-max-import-size` | `MAX_IMPORT_SIZE` | `10737418240` (10 GiB) | Maximum group-import tar upload size in bytes |
| `-max-json-body` | `MAX_JSON_BODY` | `0` (unlimited) | Maximum `application/json` request body size in bytes; `0` disables the limit |
| `-max-user-tokens` | `MAX_USER_TOKENS` | `100` | Maximum API tokens a single user may hold; `0` disables the cap |

:::tip Harden JSON limits under `-auth`
`-max-json-body` defaults to `0` (unlimited) to preserve the historical unbounded behaviour. When `-auth` is enabled, any authenticated user can POST JSON, so setting an explicit limit is recommended. The limit keys on `Content-Type`, so multipart uploads (bounded by `-max-upload-size`) are unaffected. The login endpoints are always capped at a fixed 64 KiB, whatever this is set to. A few routes carry their own, lower or higher cap (the note app owner routes: 4 MiB to create an app or save its content, 256 KiB for grants, 64 KiB for calls, 16 KiB for approvals). Those caps never lift this limit: a request has to fit both, so saving a large app while `-max-json-body` is smaller is refused with the 413 for this limit.
:::

## Background Jobs and Exports

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-max-job-concurrency` | `MAX_JOB_CONCURRENCY` | `6` | Concurrency budget for the shared background job manager |
| `-export-retention` | `EXPORT_RETENTION` | `24h` | How long completed group-export tars stay on disk before cleanup |

## Server Binding

Configure the server address and port:

```bash
# Listen on all interfaces, port 8181
./mahresources -bind-address=:8181 ...

# Listen on localhost only
./mahresources -bind-address=127.0.0.1:8181 ...

# Custom port
./mahresources -bind-address=:3000 ...
```

## Startup Optimizations

On large databases, certain startup operations can be slow. These flags reduce startup time:

### Skip Full-Text Search

Disables full-text search index initialization:

```bash
./mahresources -skip-fts ...
```

Use this if you do not need text search functionality.

### Skip Version Migration

Skips the resource version migration at startup:

```bash
./mahresources -skip-version-migration ...
```

Useful after the initial migration has completed on a large database.

### Limit Database Connections

For SQLite under concurrent load (like E2E tests):

```bash
./mahresources -max-db-connections=2 ...
```

Reduces lock contention at the cost of throughput under heavy load.

## Share Server

A separate share server can expose notes publicly. It is disabled by default and only starts when a port is configured.

:::warning Default Bind Address
The share server binds to `0.0.0.0` (all interfaces) by default. If you only want the share server accessible locally, set `-share-bind-address=127.0.0.1`.
:::

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-share-port` | `SHARE_PORT` | (disabled) | Port for the share server. Must be set to enable sharing. |
| `-share-bind-address` | `SHARE_BIND_ADDRESS` | `0.0.0.0` | Bind address for the share server |
| `-share-public-url` | `SHARE_PUBLIC_URL` | (unset) | Externally-routable base URL for shared notes (e.g. `https://share.example.com`). When unset, the share UI shows a warning and the relative `/s/<token>` path instead of a bind-address fallback. |

### Example

```bash
# Enable share server on port 8282 (accessible on all interfaces)
./mahresources -share-port=8282 ...

# Enable share server on localhost only
./mahresources -share-port=8282 -share-bind-address=127.0.0.1 ...
```

## Documentation Links

Contextual links in the app point to the published documentation site. These are runtime-editable via `/admin/settings`.

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-docs-site-base-url` | `DOCS_SITE_BASE_URL` | `https://egeozcan.github.io/mahresources` | Base URL used for contextual documentation links. |
| `-docs-links-disabled` | `DOCS_LINKS_DISABLED=1` | `false` | Hide all contextual external documentation links in the app. |

## MCP Endpoint

Serve the [Model Context Protocol](../features/mcp-server.md) at `/mcp` for AI agents.

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-mcp` | `MCP_ENABLED=1` | `false` | Serve the MCP endpoint at `/mcp`. With authentication enabled it requires an API token |
| `-mcp-allowed-origins` | `MCP_ALLOWED_ORIGINS` | (empty) | Comma-separated browser origins `/mcp` accepts. Empty refuses every browser request |
| `-note-apps-browser-approval` | `NOTE_APPS_BROWSER_APPROVAL=1` | `false` | Make approving a [note app](../features/note-apps.md) browser-only: an MCP confirmation can no longer enable grants or resume an app. Requires `-auth`; the server refuses to start without it. Runtime-editable |

## Log Cleanup

Automatically delete old log entries on startup:

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-cleanup-logs-days` | `CLEANUP_LOGS_DAYS` | `0` (disabled) | Delete log entries older than N days on startup |

### Example

```bash
# Delete logs older than 90 days on each startup
./mahresources -cleanup-logs-days=90 ...
```

## Link Cleanup

Links between resources, notes, groups and tags are stored as rows in join
tables. On PostgreSQL those tables have no foreign keys, so when a delete
commits at the same moment as a new link to the deleted item, the link row can
outlive the item. (On SQLite, join tables created by the app have foreign keys
that delete the links along with the item, so there the sweep normally finds
nothing.) Such a row is not listed among an item's links, but counts read
straight from the join tables include it. In the
[admin overview](../features/admin-overview.md), a link to a deleted resource
still counts toward its tag under Top Tags, and a link to a deleted tag or group
keeps its resource out of the Orphaned Resources "without tags" or "without
groups" count. A background sweep deletes such rows.

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-join-row-sweep-interval` | `JOIN_ROW_SWEEP_INTERVAL` | `24h` | How often the sweep runs. The first sweep runs 5 minutes after start, or after one interval if that is shorter. `0` turns the sweep off |

The sweep only deletes a link whose item on one side no longer exists. It reads
each link table in windows of 10,000 rows, one statement per window, however few
dangling links the table holds, and deletes what the windows find in batches of
500 (fewer than 500 are carried into the next window). It checks again inside
each delete. It goes through each link
table up to the last row the table held when the sweep reached it. On SQLite,
rows with a higher rowid than that last row are left for the next sweep; a row
that reuses the rowid of a deleted row may be examined in the same sweep, and is
removed only if it is dangling too. On PostgreSQL the rows are
ordered by their pair of ids, so a row written during the sweep that sorts after
that last row is left for the next sweep, but one that sorts before it (a new
link to a lower-numbered tag, say) may be removed in the same sweep. Dangling
links only appear when a delete races with a link being written, so in ordinary
use this does not hold the sweep up on one table. On PostgreSQL each batch
first locks the link table and then the two tables the links point at, without
waiting for either lock. If another transaction is in the way (one that wrote to
the linked tables and has not committed yet, or one building an index on the
link table), the batch is tried again, five attempts in all, 200 ms apart, and
then left for a later sweep; the server log counts the rows of such batches as
deferred. A link row another transaction is changing is skipped without waiting
and left for a later sweep too, but it is not counted as deferred. So on PostgreSQL a
write to the linked tables or to the same link waits for at most one batch. On SQLite each
delete, like any write, waits for the database's write lock, up to the busy
timeout, and releases it when that delete statement ends. SQLite does not
hand the lock to waiting writers in turn, so a write competing with the sweep is
still subject to its own busy timeout. On PostgreSQL a batch's delete statement is stopped after 2
seconds, then tried again and left for a later sweep like a batch whose locks
were refused, and if the sweep stalls for 2 seconds between a batch's
statements, PostgreSQL ends its connection, which releases the locks, and the
link table is reported as failed. The 2 seconds limit the delete statement,
not how long a write waits in all. On PostgreSQL the sweep turns row-level
security off for its own queries: if a row-level security policy would hide rows of a table it checks
from the database user, that table fails and is reported in the server log,
rather than the hidden rows being taken for deleted ones. When it removes rows, it logs how many
per table to the server log and, unless the sweep was cut short by shutdown, to
the [log viewer](../features/activity-log.md) as a `system` entry with entity
type `join_row`.

### Example

```bash
# Sweep every 6 hours
./mahresources -join-row-sweep-interval=6h ...
```

## Plugin Command Configuration

Declared plugin commands are trusted host processes, not sandboxed Lua. They run
as the Mahresources service account with unrestricted process networking and the
OS account's filesystem reach. Pin the executable path to the smallest trusted
set of absolute directories; the inherited startup `PATH` default is a trust
boundary, not convenience isolation.

| Flag | Environment | Default | Description |
|---|---|---|---|
| `-plugin-command-path` | `PLUGIN_COMMAND_PATH` | startup `PATH` snapshot | Path-list of nonempty absolute trusted executable directories |
| `-plugin-command-staging-path` | `PLUGIN_COMMAND_STAGING_PATH` | `<file-save-path>/_plugin_commands`, or private process temp with MemoryFS | OS-backed exchange and import root; relative values resolve once at startup; one active server process may own a root |
| `-plugin-command-run-quota` | `PLUGIN_COMMAND_RUN_QUOTA` | `8589934592` (8 GiB) | Sampled bytes for one run's exchange folder plus import temps |
| `-plugin-command-staging-quota` | `PLUGIN_COMMAND_STAGING_QUOTA` | `53687091200` (50 GiB) | Sampled bytes across the complete staging root |
| `-plugin-command-exchange-retention` | `PLUGIN_COMMAND_EXCHANGE_RETENTION` | `168h` | Age from terminal completion before an unleased exchange folder is swept |
| `-plugin-command-output-retention` | `PLUGIN_COMMAND_OUTPUT_RETENTION` | `720h` | Age before output-tail rows are pruned; run, claim and import-map rows survive |

A server holds an exclusive advisory lease on the staging root from before
recovery until command shutdown. A second process configured with the same root
puts this process's command runtime into quarantine rather than interrupting or
sweeping the first process's live work; the rest of Mahresources continues to
serve. Lease acquisition retries after 1s, 2s, 5s, 10s, 30s and 1m, then at the
five-minute sweep interval. A durable command database and its staging root are
one runtime domain; do not run multiple command-enabled server processes against
one such domain.

The database records which staging root it is bound to. A root chosen by the
flag, or `<file-save-path>/_plugin_commands`, keeps the database's retained
command outputs and import sources, so that binding survives every restart: a
server started with a different root keeps plugin commands unavailable without
retrying, and `/logs` names its own root and the bound root to restart with. The private temporary root used
with MemoryFS is deleted when its process exits, so its binding ends with that
process: the next server takes the database over with its own private root once
the previous one has stopped cleanly, or can be shown to have exited because it
ran in this process table (same hostname, boot and PID namespace) and its
process no longer exists. A previous server on another host, or one from before
a reboot that skipped the clean stop, cannot be shown to have exited, since
another machine can share a hostname. Releasing its binding is then an operator
decision: once you know that server is not running (a reboot of its host ended
it, or you stopped it), start one server with `-plugin-command-staging-path` set
to the root `/logs` names (it is recreated if missing). That server takes the
fence over on the root's own lease, which excludes only processes on its own
host, and once it stops cleanly the next MemoryFS server takes the database over
as usual. Doing this while the previous server still runs on another host puts
two command runtimes on one database. Files a crashed MemoryFS server left in its private root are not carried
over; like the MemoryFS library, they lived as long as that process. A binding
recorded by a release that did not mark private roots is kept as durable; keep
that root pinned with the flag.

The path is used both to resolve a declaration's executable basename and as the
child's `PATH`, so include required helpers too. A yt-dlp command using a
separate-video/audio format needs trusted `ffmpeg` on that path. Child processes
receive an allowlisted environment (`PATH`, `HOME`, private `TMPDIR`, `LANG`,
`TZ`, and `MAHR_*` run context), have stdin connected to the null device, and do
not inherit the server's proxy or plugin egress policy as confinement.

Quotas are sampled, so a fast writer can briefly overshoot. Size the per-run
quota for **merge peak**, not final output: separate video and audio plus muxed
output can consume roughly twice the final file. An import streams the admitted
source into AddResource's one immutable scratch copy, so its staging peak is
approximately twice the source size. The global sample is refreshed at startup
and after retention sweeps; command admission reads that cache without walking
the staging tree. The global quota refuses new commands but permits imports that
drain existing staging bytes. MemoryFS still uses an OS staging root and imported
resource copies consume RAM.

A run persists its positive process-group ID together with a host-unique
boot-session UUID. The UUID is private host state: it is not shown in plugin Lua,
JSON, or administrator command history. Recovery never inspects or signals a
PGID proven to come from another boot. Otherwise it must verify ownership before
signaling. Linux and Darwin process inspection treats an all-zombie group as
dead because zombies cannot write; a successful signal-zero probe is only
conservative evidence that a process-table entry still holds the PGID. Other
supported Unix targets use probe-only inspection in this release and cannot
prove a zombie-only group dead, so quarantine there may require the parent to
reap the group or a restart.

Lease contention and a live or uninspectable recovery group quarantine only the
command runtime. Command and exchange calls return an unavailable error,
administrator cancellation is disabled and returns HTTP 503 without setting the
durable cancellation latch, and recovery continues automatically. Lease
contention follows the short capped schedule above. A recovery blocker retains
the staging lease and retries every five minutes; a blocker waiting for a
process group that is alive or could not be inspected is also checked every
five seconds, and recovery runs again as soon as that group has exited, so an
orphan that dies with its crashed server's pipes holds commands back for
seconds rather than minutes. A blocker with no recorded group, or a group from
another boot, is changed by no exit and waits for the five-minute scan.
Recovery-blocker warnings in
`/logs` enumerate every blocked run ID, PGID, and reason. Lease warnings name
the staging root. Retry failures record their failure reason. Healing is also
logged. If an operator has independently decided that the named group is
abandoned, the immediate recovery action is to terminate it, for example
`kill -KILL -- -<pgid>`. `-plugins-disabled` is the restart-time escape hatch.

Recovery makes at most one verified signal attempt per run in one server
process. A live worker has creation-time authority over its own group and can
make at most two signal attempts, with the second allowed only after observing
the group alive. It then polls no faster than once per second, keeps the run
nonterminal and its global command slot occupied, and emits one `/logs` capacity
warning after a minute. Successful imports persist the resource first, then
unlink the source. Cleanup trouble is exposed as `source_delete_pending`, not as
an import error.

On startup, recovery resolves every queued/running run and pending/running
import before publishing command surfaces. A blocker leaves those surfaces
quarantined until an automatic healing scan succeeds; plugins do not need to be
reloaded when the runtime activates. Sweeps skip nonterminal work and active
leases, process bounded batches, and stamp successfully removed or already
absent exchange directories so historical rows are not rescanned. Only output
tails and expired exchange bytes are pruned; durable run/import/map rows remain
for replay idempotency and administrator history.

## Plugin Configuration

Plugins extend Mahresources through sandboxed Lua scripts. A declared external command is outside that sandbox; see [Plugin System](../features/plugin-system.md) for the distinction.

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-plugin-path` | `PLUGIN_PATH` | `./plugins` | Directory to scan for plugin subdirectories |
| `-plugins-disabled` | `PLUGINS_DISABLED=1` | `false` | Disable the plugin system entirely |

Each plugin lives in a subdirectory of the plugin path and must contain a `plugin.lua` file. Plugins are discovered at startup but must be explicitly enabled through the management UI or API.

```bash
# Custom plugin directory
./mahresources -plugin-path=/opt/mahresources/plugins ...

# Disable all plugins
./mahresources -plugins-disabled ...
```

## Configuration Reference

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-bind-address` | `BIND_ADDRESS` | - | Server address:port |
| `-ffmpeg-path` | `FFMPEG_PATH` | auto-detect | Path to FFmpeg binary |
| `-libreoffice-path` | `LIBREOFFICE_PATH` | auto-detect | Path to LibreOffice binary |
| `-hash-worker-count` | `HASH_WORKER_COUNT` | `4` | Concurrent hash workers |
| `-hash-batch-size` | `HASH_BATCH_SIZE` | `500` | Resources per batch |
| `-hash-poll-interval` | `HASH_POLL_INTERVAL` | `1m` | Time between batches |
| `-hash-similarity-threshold` | `HASH_SIMILARITY_THRESHOLD` | `10` | Max Hamming distance |
| `-hash-ahash-threshold` | `HASH_AHASH_THRESHOLD` | `5` | Secondary AHash Hamming distance check; `0` disables |
| `-hash-worker-disabled` | `HASH_WORKER_DISABLED=1` | `false` | Disable hash worker |
| `-hash-cache-size` | `HASH_CACHE_SIZE` | `100000` | Hash similarity LRU cache size |
| `-thumb-worker-count` | `THUMB_WORKER_COUNT` | `2` | Concurrent thumbnail workers |
| `-thumb-worker-disabled` | `THUMB_WORKER_DISABLED=1` | `false` | Disable thumbnail worker |
| `-thumb-batch-size` | `THUMB_BATCH_SIZE` | `10` | Videos per backfill cycle |
| `-thumb-poll-interval` | `THUMB_POLL_INTERVAL` | `1m` | Time between backfill cycles |
| `-thumb-backfill` | `THUMB_BACKFILL=1` | `false` | Backfill thumbnails for existing videos |
| `-video-thumb-timeout` | `VIDEO_THUMB_TIMEOUT` | `30s` | Timeout per FFmpeg thumbnail job |
| `-video-thumb-lock-timeout` | `VIDEO_THUMB_LOCK_TIMEOUT` | `60s` | Thumbnail lock timeout |
| `-video-thumb-concurrency` | `VIDEO_THUMB_CONCURRENCY` | `4` | Max concurrent video thumbnail jobs |
| `-remote-connect-timeout` | `REMOTE_CONNECT_TIMEOUT` | `30s` | Connection timeout |
| `-remote-idle-timeout` | `REMOTE_IDLE_TIMEOUT` | `60s` | Idle timeout |
| `-remote-overall-timeout` | `REMOTE_OVERALL_TIMEOUT` | `30m` | Total download timeout |
| `-remote-user-agent` | `REMOTE_USER_AGENT` | browser-like | User-Agent for the server's own fetches |
| `-mrql-query-timeout` | `MRQL_QUERY_TIMEOUT` | `10s` | Maximum MRQL query execution time |
| `-skip-fts` | `SKIP_FTS=1` | `false` | Skip full-text search initialization |
| `-skip-version-migration` | `SKIP_VERSION_MIGRATION=1` | `false` | Skip version migration |
| `-max-db-connections` | `MAX_DB_CONNECTIONS` | `0` (no limit) | Connection pool limit |
| `-share-port` | `SHARE_PORT` | (disabled) | Share server port |
| `-share-bind-address` | `SHARE_BIND_ADDRESS` | `0.0.0.0` | Share server bind address |
| `-share-public-url` | `SHARE_PUBLIC_URL` | (unset) | Externally-routable base URL for shared notes |
| `-docs-site-base-url` | `DOCS_SITE_BASE_URL` | `https://egeozcan.github.io/mahresources` | Base URL for contextual documentation links |
| `-docs-links-disabled` | `DOCS_LINKS_DISABLED=1` | `false` | Hide contextual documentation links |
| `-mcp` | `MCP_ENABLED=1` | `false` | Serve the MCP endpoint at `/mcp` |
| `-mcp-allowed-origins` | `MCP_ALLOWED_ORIGINS` | (empty) | Browser origins `/mcp` accepts |
| `-note-apps-browser-approval` | `NOTE_APPS_BROWSER_APPROVAL=1` | `false` | Make note app approval browser-only (needs `-auth`) |
| `-cleanup-logs-days` | `CLEANUP_LOGS_DAYS` | `0` (disabled) | Delete old logs on startup |
| `-join-row-sweep-interval` | `JOIN_ROW_SWEEP_INTERVAL` | `24h` (`0` disables) | Delete links to deleted items |
| `-plugin-path` | `PLUGIN_PATH` | `./plugins` | Plugin directory |
| `-plugins-disabled` | `PLUGINS_DISABLED=1` | `false` | Disable plugin system |
| `-plugin-command-path` | `PLUGIN_COMMAND_PATH` | startup `PATH` | Trusted command executable directories |
| `-plugin-command-staging-path` | `PLUGIN_COMMAND_STAGING_PATH` | data/temp derived | Command staging root |
| `-plugin-command-run-quota` | `PLUGIN_COMMAND_RUN_QUOTA` | 8 GiB | Sampled per-run staging quota |
| `-plugin-command-staging-quota` | `PLUGIN_COMMAND_STAGING_QUOTA` | 50 GiB | Sampled global staging quota |
| `-plugin-command-exchange-retention` | `PLUGIN_COMMAND_EXCHANGE_RETENTION` | `168h` | Terminal exchange retention |
| `-plugin-command-output-retention` | `PLUGIN_COMMAND_OUTPUT_RETENTION` | `720h` | Output-tail retention |
