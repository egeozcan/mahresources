# MRQL — Mahresources Query Language

MRQL is the structured query DSL for mahresources. It runs server-side and returns matching entities (or aggregates). Reach for it instead of `resources list` / `notes list` when you need boolean logic, cross-entity search, relative dates, metadata predicates, group-subtree scoping, traversal across the group hierarchy, or `GROUP BY` aggregation.

> Field types verified against `mrql/fields.go`. `category`, `noteType` and `owner` match by ID or by name: `category = 3`, `category = "Photos"`, `owner = "Project Alpha"`. Sorting, grouping and `>`/`<` use the ID.


## Query Shape

```
[type = "resource|note|group" AND] <conditions>
  [SCOPE <group-id-or-name>]
  [GROUP BY <key>[, <key>...]] [<aggregates>] [HAVING <aggregate-conditions>]
  [ORDER BY <field> [ASC|DESC] [, <field> [ASC|DESC]...]]
  [LIMIT <n>] [OFFSET <n>]
```

Entity type (`type = "..."`) is optional; omitting it triggers **cross-entity mode** (searches all types).

## Entity Types

| Type | Default | Notes |
|------|---------|-------|
| `resource` | No default | Files with metadata |
| `note` | No default | Text content |
| `group` | No default | Hierarchical collections |
| *(omitted)* | **Cross-entity** | Queries all types; only common fields allowed |

## Field Reference

### Common Fields (all entity types)

| Field | Type | Operators |
|-------|------|-----------|
| `id` | number | `=`, `!=`, `>`, `>=`, `<`, `<=` |
| `name` | string | `=`, `!=`, `~`, `!~` |
| `description` | string | `=`, `!=`, `~`, `!~`, `IS EMPTY`, `IS NOT EMPTY` |
| `created` | datetime | `=`, `!=`, `>`, `>=`, `<`, `<=`, `IS NULL`, `IS NOT NULL` |
| `updated` | datetime | `=`, `!=`, `>`, `>=`, `<`, `<=`, `IS NULL`, `IS NOT NULL` |
| `tags` | relation | `=`, `!=`, `~`, `!~`, `IS EMPTY`, `IS NOT EMPTY`, `IN`, `NOT IN` |
| `guid` | string | `=`, `!=`, `~`, `!~` |
| `meta.<key>` | mixed | `=`, `!=`, `>`, `>=`, `<`, `<=`, `~`, `!~`, `IS NULL`, `IS NOT NULL` |
| `TEXT` | full-text | `~` only (phrase queries, FTS5 syntax) |

### Resource-only Fields

| Field | Type | Operators |
|-------|------|-----------|
| `groups` / `group` | relation | `=`, `!=`, `~`, `!~`, `IS EMPTY`, `IS NOT EMPTY`, `IN`, `NOT IN` |
| `owner` | relation | `=`, `!=`, traversal supported |
| `category` | number | `=`, `!=`, `~`, `!~`, `IN`, `NOT IN` (ID or name), `>`, `>=`, `<`, `<=` (ID) |
| `contentType` | string | `=`, `!=`, `~`, `!~` |
| `fileSize` | number | `=`, `!=`, `>`, `>=`, `<`, `<=` (supports `kb`, `mb`, `gb` units) |
| `width` | number | `=`, `!=`, `>`, `>=`, `<`, `<=` |
| `height` | number | `=`, `!=`, `>`, `>=`, `<`, `<=` |
| `originalName` | string | `=`, `!=`, `~`, `!~` |
| `hash` | string | `=`, `!=`, `~`, `!~` |

### Note-only Fields

| Field | Type | Operators |
|-------|------|-----------|
| `groups` / `group` | relation | `=`, `!=`, `~`, `!~`, `IS EMPTY`, `IS NOT EMPTY`, `IN`, `NOT IN` |
| `owner` | relation | `=`, `!=`, traversal supported |
| `noteType` | number | `=`, `!=`, `~`, `!~`, `IN`, `NOT IN` (ID or name), `>`, `>=`, `<`, `<=` (ID) |

### Group-only Fields

| Field | Type | Operators |
|-------|------|-----------|
| `category` | number | `=`, `!=`, `~`, `!~`, `IN`, `NOT IN` (ID or name), `>`, `>=`, `<`, `<=` (ID) |
| `parent` | relation | `=`, `!=`, traversal supported, `IS EMPTY`, `IS NOT EMPTY` |
| `children` | relation | `=`, `!=`, `~`, `!~`, `IS EMPTY`, `IS NOT EMPTY` |
| `ownResources`, `ownNotes` | relation (items the group owns) | `=`, `!=`, `~`, `!~`, `IN`, `NOT IN`, `IS EMPTY`, `IS NOT EMPTY`, `.count` |
| `resources`, `notes` | relation (related items only) | `=`, `!=`, `~`, `!~`, `IN`, `NOT IN`, `IS EMPTY`, `IS NOT EMPTY`, `.count` |

## Operators

### Comparison

| Operator | Meaning | Example | Case-sensitive? |
|----------|---------|---------|---|
| `=` | Equal | `name = "Report"` | No (strings) |
| `!=` | Not equal | `contentType != "application/pdf"` | No (strings) |
| `>` | Greater than | `fileSize > 1mb`, `created > -30d` | N/A |
| `>=` | Greater or equal | `width >= 1920` | N/A |
| `<` | Less than | `fileSize < 500kb` | N/A |
| `<=` | Less or equal | `height <= 800` | N/A |

### Pattern Matching

| Operator | Meaning | Behavior | Example | Case-sensitive? |
|----------|---------|----------|---------|---|
| `~` | Contains / matches | Wraps with `*` unless unescaped wildcards present; regex-like | `name ~ "report"` (matches anywhere) | No |
| `!~` | Not contains / not matches | Negated `~` | `contentType !~ "image"` | No |
| `~*` | Regex match (**PostgreSQL only**) | Case-insensitive POSIX regex; no wildcard shortcuts | `name ~* "^IMG_[0-9]{4}"` | No |
| `!~*` | Negated regex match (**PostgreSQL only**) | Negated `~*` | `originalName !~* "\.(tmp\|bak)$"` | No |

**Wildcard syntax** (when manually specified):
- `*` = any sequence of characters
- `?` = single character

When value has no `*` or `?`, it's automatically treated as substring (`*pattern*`).

`~*`/`!~*` use a real POSIX regular expression (no `*`/`?` shortcuts, no implicit anchoring) and are allowed on string and `meta.<key>` fields only. On SQLite they return an error.

### Ranges

| Operator | Meaning | Example |
|----------|---------|---------|
| `BETWEEN ... AND ...` | Inclusive range (both ends) | `created BETWEEN "2024-01-01" AND "2024-06-30"` |
| `NOT BETWEEN ... AND ...` | Outside the range | `fileSize NOT BETWEEN 1mb AND 10mb` |

`f BETWEEN a AND b` is the same as `(f >= a AND f <= b)`. On a field that reads several rows (`notes.startDate`, `children.created`, `ancestors.` and `descendants.`), both bounds must hold for one of those rows, and `NOT BETWEEN` means that no row is in the range. A day, month or year as `b` is included to its end. Works on dates, numbers (with size units), strings, and `meta.<key>`; bounds may be relative dates, `NOW()`, or `$params`.

### Set Operations

| Operator | Example |
|----------|---------|
| `IN (...)` | `contentType IN ("image/png", "image/jpeg")` |
| `NOT IN (...)` | `tags NOT IN ("draft", "archived")` |

### Existence & Null

| Operator | Meaning | Example |
|----------|---------|---------|
| `IS EMPTY` | String is empty or null | `description IS EMPTY` |
| `IS NOT EMPTY` | String has content | `tags IS NOT EMPTY` |
| `IS NULL` | Meta key absent / field null | `meta.rating IS NULL` |
| `IS NOT NULL` | Meta key present / field not null | `meta.rating IS NOT NULL` |

### Boolean Logic

| Operator | Precedence | Example |
|----------|-----------|---------|
| `NOT` | 1 (highest) | `NOT tags = "archived"` |
| `AND` | 2 | `type = resource AND tags = "photo"` |
| `OR` | 3 (lowest) | `tags = "urgent" OR tags = "blocked"` |

Use parentheses for explicit grouping: `(type = resource OR type = note) AND created > -7d`.

## Dates

### Whole Periods

On `created`, `updated`, `startDate` and `endDate`, a date without a time is the whole period it names: `"2026-07-14"`, `"2026-07"`, `"2026"`, or a function.

| Function | Period |
|----------|--------|
| `TODAY()` `YESTERDAY()` `TOMORROW()` | A day |
| `THIS_WEEK()` `LAST_WEEK()` `NEXT_WEEK()` | Monday to Sunday |
| `THIS_MONTH()` `LAST_MONTH()` `NEXT_MONTH()` | A calendar month |
| `THIS_YEAR()` `LAST_YEAR()` `NEXT_YEAR()` | A calendar year |

`=` is during it, `!=` outside it, `>=` since its start, `<` before it, `<=` through its end, `>` after its end. So `created = "2026-07"` is July, `created <= "2026-07-14"` includes the 14th and `created > "2026-01-01"` starts on 2 January.

### Moments

| Literal | Meaning |
|---------|---------|
| `-7d` `-2w` `-3m` `-1y` | That long ago |
| `+7d` `+2w` `+3m` `+1y` | That long from now |
| `NOW()` | Current timestamp |
| `START_OF_DAY()` | Midnight of today |
| `START_OF_WEEK()` | Midnight of this week's Monday |
| `START_OF_MONTH()` | Midnight of the 1st of this month |
| `START_OF_YEAR()` | Midnight of January 1 of this year |

There are no hour units.

### Metadata Dates

`meta.<key>` compares ISO dates with these functions and offsets: `meta.due < NOW()` is overdue, `meta.due BETWEEN TODAY() AND +7d` is due soon. There `+7d`, `-7d` and `START_OF_*()` are whole days. A value that is not an ISO date never matches. A typed string stays plain text: use `meta.due <= TODAY()`, not `meta.due <= "2026-12-22"`, when values may hold a time.

## File Size Units

Applied to `fileSize` comparisons (case-insensitive):

| Unit | Multiplier |
|------|-----------|
| `kb` | 1,024 bytes |
| `mb` | 1,048,576 bytes |
| `gb` | 1,073,741,824 bytes |

Example: `fileSize > 10mb`, `fileSize <= 500kb`.

## String Escaping

Strings are double-quoted. Escape sequences:
- `\"` — literal quote
- `\\` — literal backslash

Example: `name = "O\"Brien"`, `originalName = "C:\\Users\\me\\a.jpg"`.

In a `~` / `!~` pattern a backslash also makes the next character literal: `name ~ "\\*"` contains a literal `*`, and `originalName ~ "C:\\\\Users\\\\*"` starts with `C:\Users\`.

## SCOPE — Filter to Group Subtree

Restricts results to entities owned by (or contained in) a specific group and its descendants.

```
type = "resource" SCOPE 42 ORDER BY created LIMIT 10
type = "note" SCOPE "My Project"
```

**By ID:** `SCOPE <number>` — group with that ID plus all descendants.

**By Name:** `SCOPE "name"` — case-insensitive lookup; errors with all matches if multiple groups share the name.

**Entity scoping:**
- **Resources / Notes:** Filtered by `owner_id` (group that owns them).
- **Groups:** Filtered by `id` (the group itself and all descendants).

**Default:** Omit `SCOPE` or use `SCOPE 0` for all matching entities.

**With GROUP BY:** Applied before grouping.

## GROUP BY — Two Modes

### Aggregated Mode

When aggregate functions are present, returns flat rows of computed values (one per unique group key combination).

```
type = resource GROUP BY contentType COUNT()
type = resource GROUP BY contentType COUNT() SUM(fileSize) AVG(fileSize)
type = resource GROUP BY contentType COUNT() ORDER BY count DESC
type = note GROUP BY owner, noteType COUNT()
```

**Aggregate Functions:**

| Function | Argument | Valid On | Output Key |
|----------|----------|----------|-----------|
| `COUNT()` | none | any | `count` |
| `SUM(field)` | required | numeric, `meta.<key>` | `sum_{field}` |
| `AVG(field)` | required | numeric, `meta.<key>` | `avg_{field}` |
| `MIN(field)` | required | numeric, datetime, `meta.<key>` | `min_{field}` |
| `MAX(field)` | required | numeric, datetime, `meta.<key>` | `max_{field}` |

All aggregate functions are case-insensitive: `COUNT()`, `count()`, `Count()` all work.

**Statistics.** More aggregates: `COUNT(field)`, `COUNT(DISTINCT field)`, `MEDIAN`, `PERCENTILE(field, p)` (key `p90_fileSize`), `IQR`, `STDDEV` / `VARIANCE` (sample, n-1), `STDDEV_POP` / `VARIANCE_POP`, `PERCENT()`, `PERCENT(field)`, `COUNT_IF(cond)`, `PERCENT_IF(cond)` (a share within the group). Arguments may be a `<relation>.count`. `AS name` after an aggregate names its key. Percentiles interpolate linearly (PostgreSQL `percentile_cont`); non-numeric meta values and NULLs are skipped; an empty set gives 0 for counts and NULL otherwise. `GROUP BY BIN(field, width)` makes histogram bins (key `bin_{field}`; `5mb` units on `fileSize` only).

**Summary.** Aggregates with no `GROUP BY` return one row for the whole filtered set and need an explicit `type`: `type = resource COUNT() MEDIAN(fileSize) HAVING COUNT() >= 30`. `[mrql value="count"]` is the row count, so name a summary's `COUNT()` with `AS n` and read `value="n"`. Full reference: `docs-site/docs/features/mrql-statistics.md`.

### Bucketed Mode

When no aggregate functions are specified, returns entities organized into named buckets. `LIMIT` applies **per bucket**, not globally.

```
type = resource GROUP BY contentType LIMIT 5
type = resource GROUP BY meta.camera_model LIMIT 10
type = note GROUP BY owner ORDER BY name ASC LIMIT 3
```

**Constraints:**
- Maximum 1000 buckets per page.
- `LIMIT` caps items per bucket, not total results.
- `ORDER BY` applies to items within each bucket.

## ORDER BY and LIMIT

```
ORDER BY <field> [ASC|DESC] [, <field> [ASC|DESC]...] | RANDOM() | RANK
LIMIT <n>
OFFSET <n>
```

**Multiple columns:** Supported; separate with commas.

**Direction:** `ASC` (ascending) or `DESC` (descending); defaults to `ASC` if omitted.

**`ORDER BY RANDOM()`:** Random order (or random sample with `LIMIT`). Takes no direction; not allowed with `GROUP BY`. Pagination re-rolls the order, so pages can repeat rows.

**`ORDER BY RANK`:** Full-text relevance, most relevant first. Requires exactly one `TEXT ~` predicate, a single entity type, and no `GROUP BY`; errors when FTS is disabled (`-skip-fts`). Example: `type = note AND TEXT ~ "kubernetes" ORDER BY RANK LIMIT 10`.

**Default LIMIT:** No `LIMIT` clause applies the server's configured default — the `-mrql-default-limit` flag (env `MRQL_DEFAULT_LIMIT`), which the standard binary sets to **500** (the internal code fallback is 1000 if the flag is left unwired).

**Offset semantics:**
- **Regular queries:** Traditional row offset.
- **Bucketed GROUP BY:** Bucket offset (cursor-based pagination).

## Traversal

Access related group properties via dotted field paths. Maximum depth: 8 parts (7 traversal steps + 1 leaf field).

**From Resources / Notes:**
```
type = resource AND owner.name = "Project Alpha"
type = resource AND owner.parent.name = "Acme Corp"
type = resource AND owner.parent.tags = "active"
type = note AND owner.children.name ~ "Sprint*"
```

**From Groups:**
```
type = group AND parent.name = "Root"
type = group AND parent.parent.name = "Organization"
type = group AND children.name ~ "Q*"
type = group AND children.parent.tags = "archived"
```

**Valid leaf fields after traversal:**
- **Scalars:** `name`, `description`, `category`, `id`, `created`, `updated`
- **Relations:** `tags` (by name), `parent`, `children`
- **Meta:** `meta.<key>`

All leaf fields support the same operators as direct access.

## Fields of Linked Items

`notes.`, `groups.` and `resources.` (on groups also `ownResources.` and `ownNotes.`) test one field of the linked items.

```
type = resource AND notes.noteType = "Meeting"      # files attached to a meeting note
type = note AND resources.contentType ~ "image/*"
type = group AND ownNotes.tags = "todo"
```

- True when at least one linked item matches; `!=`, `!~` and `NOT IN` mean none does.
- Two conditions may be met by two different linked items.
- One step only (`groups.owner.name` is invalid), filters only. Sort by `notes.count`.

## Recursive Hierarchy Traversal

`parent.parent.name` requires knowing the depth. `ancestors.` / `descendants.`
walk the group hierarchy transitively at any depth. Valid on **all** entity
types (resource, note, group).

```
type = group AND ancestors.name = "Archive"        # groups anywhere under "Archive"
type = group AND descendants.tags = "wip"           # groups with a WIP-tagged descendant
type = resource AND ancestors.meta.region = "eu"    # resources whose owner is under an EU group
type = resource AND descendants.category = 3        # (owner-based; see below)
```

- **Base group:** for a group, itself; for a resource/note, its `owner` group.
- **Strict:** `ancestors`/`descendants` exclude the base group itself. A resource
  directly in "Archive" does **not** match `ancestors.name = "Archive"`. To match
  "in Archive or anywhere below it", combine with `owner`:
  `owner.name = "Archive" OR ancestors.name = "Archive"`.
- **Leaf:** exactly one group field — a scalar (`name`, `category`, `id`, …),
  `tags`, or `meta.<key>`. No further chaining (`ancestors.parent.name` is invalid).
- **Negation is existential:** `ancestors.category != 3` means *no ancestor has
  category 3* (owner-less rows match). Not valid: `IN`, `IS EMPTY`/`IS NULL`,
  `ORDER BY`, `GROUP BY`.

## Similarity Search

`SIMILAR TO resource(<id>)` matches resources perceptually similar to the
target resource, using the precomputed similarity pairs (same data as the
resource page's similarity sidebar). Resource entity only.

```
type = resource AND SIMILAR TO resource(1234)                          # runtime threshold (default 10)
type = resource AND SIMILAR TO resource(1234) WITHIN 2                 # near-duplicates only
type = resource AND SIMILAR TO resource(1234) AND tags != "reviewed"
type = resource AND SIMILAR TO resource(1234) ORDER BY distance ASC LIMIT 20
```

- **Threshold:** without `WITHIN`, the live `hash_similarity_threshold`
  runtime setting applies, and the `hash_ahash_threshold` secondary filter
  always applies — results match the similarity sidebar exactly. `WITHIN <d>`
  overrides the primary distance only; valid range 0-11 (pairs are stored up
  to distance 11).
- **Strict:** the target itself never matches; `NOT SIMILAR TO resource(N)`
  therefore includes resource N.
- **Empty, not error:** a nonexistent target or one without a computed hash
  (non-image, not yet processed) matches nothing.
- **`ORDER BY distance`** (ASC/DESC) sorts by perceptual distance to the
  target; requires exactly one `SIMILAR TO` in the query. Rows matched by
  other OR branches without a stored pair sort last.
- Not valid on notes/groups; in a type-guarded OR, the other entities simply
  don't match the similarity branch.

## Cross-Entity Queries

Omit `type =` to fan query across all entity types (resources, notes, groups simultaneously).

```
name ~ "budget*"
tags = "urgent" LIMIT 30
TEXT ~ "quarterly review"
```

**Constraints:**
- Only common fields allowed: `id`, `name`, `description`, `created`, `updated`, `tags`, `meta.<key>`, `TEXT`.
- `ORDER BY` supports the same fields except `tags` and `TEXT`.
- `GROUP BY` not supported in cross-entity mode.
- Results grouped by entity type in response (resources, then notes, then groups).

## Full-Text Search

```
TEXT ~ "quarterly earnings"
type = note AND TEXT ~ "retrospective action items"
```

Searches indexed text across entity `name`, `description`, and content fields using FTS5. Supports phrase queries (double-quoted tokens) and boolean operators. Only available if server started without `-skip-fts`.

## Case Sensitivity

**All comparisons are case-insensitive:** `name = "Report"` matches "report", "REPORT", "Report".

Pattern matching with `~` and `!~` is also case-insensitive.

## Metadata Fields

Access dynamic metadata with `meta.<key>` syntax:

```
type = resource AND meta.rating > 4
type = resource GROUP BY meta.camera_model LIMIT 10
type = resource AND meta.location = "San Francisco"
```

`meta.<key>` supports all standard operators: `=`, `!=`, `>`, `>=`, `<`, `<=`, `~`, `!~`, `IS NULL`, `IS NOT NULL`.

---

# CLI Invocation

## mr mrql — Execute a query

```bash
# Positional argument
mr mrql 'type = resource AND tags = "photo"'

# From file
mr mrql -f query.mrql

# From stdin
echo 'tags = "photo"' | mr mrql -

# With pagination
mr mrql --limit 10 --page 2 'type = note'

# Bucketed GROUP BY pagination
mr mrql --buckets 10 --offset 20 'type = resource GROUP BY contentType LIMIT 5'

# Render custom templates
mr mrql --render 'type = resource AND tags = "photo"'

# JSON output for scripting
mr mrql --json 'type = resource' | jq '.resources[].ID'
```

**Flags:**
- `-f, --file <path>` — Read query from file.
- `--limit <n>` — Per-bucket item cap (GROUP BY) or total result cap (regular queries).
- `--buckets <n>` — Maximum buckets per page (bucketed GROUP BY only).
- `--offset <n>` — Bucket page offset (bucketed GROUP BY pagination).
- `--page <n>` — Global page number (applies to all list-like commands).
- `--render` — Request server-side template rendering via `CustomMRQLResult`.
- `--json` — Output raw JSON.
- `--quiet` — Output only IDs.
- `--no-header` — Omit table headers.

## mr mrql save — Save a query

```bash
mr mrql save "my-query-name" 'type = resource AND tags = "photo"'
mr mrql save "large-files" 'type = resource AND fileSize > 100mb' --description "Files over 100MB"
```

**Flags:**
- `--description <text>` — Optional description for the saved query.

Returns the saved query's ID (for later use with `mrql delete`).

## mr mrql list — List saved queries

```bash
mr mrql list
mr mrql list --json | jq -r '.[] | "\(.id)\t\(.name)\t\(.query)"'
```

Returns paginated list of saved MRQL queries. Use `--page <n>` for pagination (default page size 50).

## mr mrql run — Execute a saved query

```bash
mr mrql run 42                                    # by ID
mr mrql run "my-query-name"                       # by name
mr mrql run "resources-by-type" --buckets 5       # with pagination
mr mrql run "recent-photos" --json | jq '.resources[].ID'  # JSON output
```

**Flags:**
- `--limit <n>` — Override the saved query's limit.
- `--buckets <n>` — Pagination for bucketed GROUP BY.
- `--offset <n>` — Bucket page offset.
- `--render` — Enable template rendering.
- `--page <n>` — Global page.
- `--param name=value` — Bind a `$name` placeholder (repeatable).

Returns the same response shape as `mrql` (standard or grouped result).

## Parameterized Queries — `$name` placeholders

A query may contain `$name` placeholders in **value positions** (comparison RHS,
`IN (...)` items, `HAVING` RHS) — not in field names, `LIMIT`/`OFFSET`, `SCOPE`,
`WITHIN`, or `GROUP BY` keys. `$name` inside a quoted string stays literal.

```bash
mr mrql 'type = resource AND created > $since' --param since=-7d
mr mrql run monthly-report --param month=2026-07
```

- Binding is value-level (injection-safe); a supplied string coerces like a typed
  literal (`-7d`, `10mb`, `NOW()`, or a quoted string that unwraps), else a plain
  string. Force a string: `--param n='"42"'`.
- Every placeholder must be supplied (missing → error); unknown params rejected.
- API: `params` object on `POST /v1/mrql`; `param.<name>=value` on
  `POST /v1/mrql/saved/run`. `POST /v1/mrql/validate` returns a `params` array.

## mr mrql explain — Preview SQL without executing

```bash
mr mrql explain 'type = resource AND fileSize > 1mb'
mr mrql explain --saved my-report --param since=-7d --json
```

Returns label-headed interpolated SQL (or `--json` for the raw response with
parameterized `sql` + `vars`). Honours default `LIMIT`, `SCOPE`, and RBAC scope.
One statement for flat/aggregated; three for cross-entity; bucketed shows the
key-discovery query plus a fan-out note. Endpoint: `POST /v1/mrql/explain`.

## mr mrql export — Download results as CSV/JSON

```bash
mr mrql export 'type = resource' --format csv -o out.csv
mr mrql export --saved my-report --format json --param since=-7d
```

**Flags:** `--format csv|json` (default csv), `--output <file>`, `--saved <name-or-id>`,
`--param`, plus `--limit`/`--buckets`/`--offset`/`--page`. CSV requires a single
entity type (use `--format json` for cross-entity). Endpoint: `GET|POST /v1/mrql/export`.

## mr mrql delete — Delete a saved query

```bash
mr mrql delete 42
mr mrql list --json | jq -r '.[] | select(.name == "my-query") | .id' | xargs mr mrql delete
```

Accepts only numeric ID (not name). Destructive.

## mr search — Full-text search

```bash
mr search "invoice"                      # search all entities
mr search "invoice" --types resources    # resources only
mr search "invoice" --types resources,notes  # multiple types
mr search "report" --limit 5 --json | jq '.total'  # cap results
```

**Flags:**
- `--types <types>` — Comma-separated entity types (e.g., `resources,notes`). Default: all types.
- `--limit <n>` — Maximum results (default 20).
- `--json` — Raw JSON output.
- `--quiet` — IDs only.

Returns: `{query, total, results: [{id, type, name, score, description, url, extra}]}`.

Supports FTS5 syntax: phrase queries (`"exact phrase"`), boolean operators, prefix matching (`invoice*`).

## Filtering List Commands with `--mrql`

`mr resources list`, `mr notes list`, and `mr groups list` accept `--mrql "<expr>"`, a bare filter expression whose entity type is implied by the command. It composes with the other list flags and paginates like any list command.

```bash
mr resources list --mrql 'tags = "vacation" AND created > -30d'
mr notes list --mrql 'tags = "todo" AND updated > -7d'
mr groups list --mrql 'descendants.category = "Archive"'
```

The `--mrql` grammar is the WHERE clause only: `ORDER BY`, `LIMIT`, `OFFSET`, `GROUP BY`, `SCOPE`, `$name` parameters, and an explicit `type` field are rejected. `SIMILAR TO resource(N)` (predicate form) is allowed. An invalid expression errors.

Over HTTP the same grammar is the `mrql` query parameter on the list endpoints `GET /v1/resources`, `GET /v1/notes`, and `GET /v1/groups`; an invalid expression returns HTTP 400 with a positioned error.

In the web UI the same expression grammar powers the list-page filter bar and the `Ctrl/Cmd+K` **Run MRQL query** row (valid queries only), and saved MRQL queries are findable by name in global search.

---

## Saved MRQL Queries vs. Saved SQL Queries

| Aspect | `mr mrql save/run` | `mr query create/run` |
|--------|-------------------|----------------------|
| Language | MRQL (high-level DSL) | Raw SQL (read-only) |
| Scope | Structured entity queries | Full database access |
| Use | Common cross-entity searches | Complex aggregations, joins, custom logic |

Both are persisted; use `mrql` for most user-facing queries, `query` for advanced analytics.

---

## Server Configuration

The default query limit is controlled by the `-mrql-default-limit` flag / `MRQL_DEFAULT_LIMIT` environment variable, which the standard server binary sets to **500** (the internal code fallback is 1000 if left unwired). Queries without an explicit `LIMIT` clause apply this default.

## Response Shapes

### Standard Result (no GROUP BY or non-aggregated with GROUP BY)

```json
{
  "entityType": "resource",
  "resources": [{id, name, createdAt}, ...],
  "notes": [],
  "groups": []
}
```

### Grouped Result (aggregated GROUP BY)

```json
{
  "entityType": "resource",
  "mode": "aggregated",
  "rows": [{groupField1, groupField2, count, sum_fileSize, ...}, ...]
}
```

### Grouped Result (bucketed GROUP BY)

```json
{
  "entityType": "resource",
  "mode": "bucketed",
  "groups": [
    {
      "key": {contentType: "image/png"},
      "items": [{id, name, createdAt}, ...]
    },
    ...
  ],
  "totalGroups": 150,
  "nextOffset": 10
}
```

## Rendering

Pass `--render` or use `render=1` query parameter on `POST /v1/mrql` to populate `renderedHTML` fields via `CustomMRQLResult` templates defined on Category, Resource Category, or Note Type. Entities without a template omit the field.
