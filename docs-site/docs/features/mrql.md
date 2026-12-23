---
sidebar_position: 20
title: MRQL Query Language
---

# MRQL Query Language

MRQL (Mahresources Query Language) is a structured query language for searching across resources, notes, and groups with precise field-level filtering, ordering, and pagination.

## When to Use MRQL

| Use case | Best tool |
|----------|-----------|
| Quick keyword search | Global search (`Ctrl+K`) |
| Filter by one or two fields | Entity list filters |
| Complex multi-field conditions | **MRQL** |
| Date range + tag + file size combinations | **MRQL** |
| Reusable cross-entity queries | **MRQL + saved MRQL queries** |
| Raw SQL with joins and aggregates | Saved Queries (SQL) |

## Accessing MRQL

Navigate to `/mrql` in the web UI. The page provides:

- A syntax-highlighted editor with [autocompletion](#autocompletion) (`Ctrl+Space`)
- Real-time validation with inline error markers
- **Run** button or `Ctrl+Enter` to execute
- **Save** to persist a query for later reuse
- **Saved Queries** panel listing all stored queries
- **Recent Queries** history (the last 20, saved to your account and shared across browsers)

## Autocompletion

The `/mrql` editor and the filter bar on the list pages complete fields, operators and keywords, and also the names in your library. Type `tags = "va` and the list offers `"vacation"`. Choose with the arrow keys and Enter. The quotes are added for you. After a finished condition the list offers `AND` and `OR`, but nothing is chosen until you press an arrow key: Enter in the filter bar filters the list, and in the editor it starts a new line.

| Where you type | What is offered |
|---|---|
| `tags` | Tags |
| `category`, `noteType` | Categories, resource categories or note types, depending on the entity type. The query needs `type =` first. |
| `owner`, `parent`, `children`, `groups`, `SCOPE`, and `name` on groups | Groups, with the parent group beside the name |
| `contentType` | Content types in use |
| A date field | `TODAY()`, `LAST_WEEK()` and the other periods, relative dates and `NOW()` |
| `meta.` | Meta keys: first those in the MetaSchemas of the entity's categories, then those found in recent items |
| A value of a `meta.` field | Values the schema lists, `true` and `false`, then short texts found in recent items |

This also works behind a relation, as in `owner.tags` or `owner.meta.status`, after `!=`, and inside `IN (...)`. A dot after a relation lists the fields behind it, such as `owner.name` or `notes.noteType`. After `~` and `!~`, names that contain `*`, `?` or `\` are left out, because these are wildcards or escapes there.

Limits:

- At most 20 names are shown. Keep typing to narrow the list. Upper and lower case do not matter, except that SQLite treats `Ü` and `ü` as different letters in tag and group names.
- Meta keys and values from recent items are a sample. A rare key can be missing from the list and still work in a query.
- Content types and Meta suggestions can be up to one minute old.
- A lookup that takes longer than 150 ms is dropped. The list then shows only fields, operators and keywords.
- Names of resources and notes are not offered.
- A user limited to a group is offered only what they can see. Tags, categories and note types are the same for everyone.

### Unknown Names

A query that names a tag, group, category, or note type that does not exist is valid, and usually matches nothing. MRQL tells you about the name and offers the closest one:

```
No tag named "vacaton". Did you mean "vacation"?
```

The note shows under the editor and under the filter bar of a list page as you type, once the cursor has left the name. After **Run** it is in the warnings above the results. `mr mrql` and `mr mrql run` print it on stderr as `Note: ...`; `mr mrql explain` and `mr mrql export` do not. The API returns it in `warnings` when a query runs and in `hints` from `POST /v1/mrql/validate`. It never changes the rows or whether the query is valid.

Names after `=` and `!=`, and in `IN (...)` lists, are checked on `tags`, `owner`, `parent`, `children`, `groups`, `category`, and `noteType`, and on the `name`, `tags`, and `category` of a traversal such as `owner.` or `ancestors.`. Patterns (`~`) and the names of resources and notes are not. A query gets at most five of these notes. If you can see only one part of the archive, a group outside it counts as missing.

## Natural-Language Generation

When an administrator configures an MRQL provider, model and key at `/admin/settings`, the `/mrql` editor can draft MRQL from a "Describe results" prompt. DeepSeek, OpenRouter, OpenAI, Anthropic and a [custom OpenAI-compatible endpoint](../configuration/runtime-settings.md#custom-openai-compatible-endpoint) are supported. The server sends only the text you type and syntax-only MRQL instructions to the selected provider. It does not send local tag lists, category names, note types, resource categories, saved queries, or database contents.

Generated MRQL is parsed, validated, and linted locally, then shown with an explanation. It is not executed until you press Run. Generation is CSRF-protected and requires write access when authentication is enabled. [Provider settings](../configuration/runtime-settings.md#ai-providers-models-and-credentials) can change without restarting; a running call keeps its original configuration. Existing `DEEPSEEK_API_KEY`, `DEEPSEEK_MODEL` (default `deepseek-flash`) and `DEEPSEEK_TIMEOUT` (default 20s) remain DeepSeek boot fallbacks. Other providers default to 8192 completion tokens and a 60s timeout, with optional runtime overrides. Generation is limited to 10 requests per minute per client address, beyond which the editor reports HTTP 429.

## Filtering List Pages

The `/resources`, `/notes`, and `/groups` list pages carry a single-line MRQL filter bar above the list. Type a bare filter expression. The entity type is implied by the page, so you write only the conditions. It has the same [autocompletion](#autocompletion) as the editor:

```
tags = "vacation" AND created > -30d
notes IS EMPTY AND fileSize > 10mb
descendants.category = "Archive"
```

Submitting sets `?mrql=<expr>` on the same list URL and ANDs the filter with every sidebar filter, the current sort, and pagination. The bar accepts the filter (WHERE-clause) grammar only. `LIMIT`, `OFFSET`, `GROUP BY`, aggregates (so no summaries), the `SCOPE` clause, and `$name` parameters are rejected, and you do not write `type` (the page sets it). The `SIMILAR TO resource(N)` predicate and the [`scope` condition](#scope-as-a-condition) are allowed.

The bar additionally accepts a trailing `ORDER BY`, which it applies as the list's own sort rather than passing to the filter; a sort key the list cannot express is dropped. `ORDER BY` is rejected on the `mrql=` API parameter and on `--mrql`.

An invalid expression fails closed: the page renders an error banner and zero results, never the unfiltered list, so a broken filter cannot widen a following bulk action. A filter that takes longer than the [MRQL query timeout](../configuration/advanced.md#mrql-query-timeout) is stopped and fails the same way.

Each bar has an **Edit in MRQL editor** link that opens `/mrql?q=type = <entity> AND (<expr>)`, graduating the current filter to the full editor where ordering, limits, grouping, and saving become available.

### JSON API

The list endpoints accept the same filter grammar as an `mrql` query parameter: `GET /v1/resources`, `GET /v1/notes`, and `GET /v1/groups` take `mrql=<expr>`. An invalid expression returns HTTP 400 with a positioned error. A filter that takes longer than the MRQL query timeout returns HTTP 504.

### CLI

`mr resources list`, `mr notes list`, and `mr groups list` accept `--mrql "<expr>"`, applying the same filter grammar (type implied) alongside the other list flags:

```bash
mr resources list --mrql 'tags = "vacation" AND created > -30d'
```

## MRQL in Global Search

Global search (`Ctrl/Cmd+K`) recognizes MRQL:

- **Run a query.** Typing a valid MRQL query surfaces a pinned **Run MRQL query** row above the search results. Selecting it opens `/mrql?q=<query>`, which runs the query automatically. The row appears only when the query passes validation, so ordinary search terms are unaffected.
- **Open a saved query.** A saved MRQL query is findable by its name or description. Selecting it opens `/mrql?saved=<id>`, loading it into the editor. A parameterized query focuses its first empty parameter input instead of running immediately.

## Syntax Reference

### Basic Structure

```
[type = "resource|note|group" AND] <conditions> [GROUP BY <key>[, <key>...]] [<aggregates>] [HAVING <aggregate-conditions>] [ORDER BY <field> [ASC|DESC]] [LIMIT <n>] [OFFSET <n>]
```

Conditions are field-value comparisons joined with `AND`, `OR`, and `NOT`.

### Entity Selector

Use `type = "<value>"` anywhere in the query to target a specific entity type:

```
type = resource AND name ~ "photo"
type = note AND tags = "todo"
type = group AND category = 3
```

Valid values: `resource`, `note`, `group`.

Omit the `type` selector entirely to search all entity types at once (cross-entity mode).

### Fields

**Common fields** (available on all entity types):

| Field | Type | Description |
|-------|------|-------------|
| `id` | number | Entity ID |
| `name` | string | Display name |
| `description` | string | Description or body text |
| `created` | datetime | Creation timestamp |
| `updated` | datetime | Last-updated timestamp |
| `tags` | relation | Associated tags (match by name or ID) |
| `guid` | string | Stable UUIDv7 identifier |
| `meta.<key>` | string/number | Dynamic metadata value |

**Resource-only fields:**

| Field | Type | Description |
|-------|------|-------------|
| `groups` / `group` | relation | Associated groups (match by name or ID) |
| `owner` | relation | Owner group (match by ID or by name, supports traversal) |
| `category` | number | Resource category, by ID or by name (`category = 3`, `category = "Photos"`) |
| `contentType` | string | MIME type (e.g. `image/png`) |
| `fileSize` | number | File size in bytes (supports `kb`, `mb`, `gb` units) |
| `width` | number | Image/video width in pixels |
| `height` | number | Image/video height in pixels |
| `originalName` | string | Original filename at upload |
| `originalLocation` | string | Original path or source location at upload |
| `hash` | string | Content hash |
| `notes` | relation | Linked notes (match by name or ID) |
| `similarImages` | relation | Resources sharing an exact DHash. Query as `similarImages IS [NOT] EMPTY` |

**Note-only fields:**

| Field | Type | Description |
|-------|------|-------------|
| `groups` / `group` | relation | Associated groups (match by name or ID) |
| `owner` | relation | Owner group (match by ID or by name, supports traversal) |
| `noteType` | number | Note type, by ID or by name (`noteType IN ("Meeting", 7)`) |
| `startDate` | datetime | Event start date |
| `endDate` | datetime | Event end date |
| `shared` | boolean | Whether the note has a share token. Only `= true` / `!= false` and their inverses |
| `resources` | relation | Linked resources (match by name or ID) |

**Group-only fields:**

| Field | Type | Description |
|-------|------|-------------|
| `category` | number | Group category, by ID or by name (`category = "Person"`) |
| `url` | string | Associated URL |
| `parent` | relation | Parent group (match by ID or by name) |
| `children` | relation | Child groups (match by name or ID) |
| `ownResources` | relation | Resources in this group: the group is their owner (match by name or ID) |
| `ownNotes` | relation | Notes in this group: the group is their owner (match by name or ID) |
| `resources` | relation | Related resources (match by name or ID) |
| `notes` | relation | Related notes (match by name or ID) |

Relation fields also support `.count` comparisons against a non-negative integer -- `tags.count = 0`, `ownResources.count >= 100` -- with `=`, `!=`, `>`, `>=`, `<`, `<=`, in filters and `ORDER BY`. `owner` and `parent` are single references and cannot be counted (use `IS NULL`).

### Comparison Operators

| Operator | Meaning | Example |
|----------|---------|---------|
| `=` | Equal (case-insensitive for strings) | `name = "Report"` |
| `!=` | Not equal | `contentType != "application/pdf"` |
| `>` | Greater than | `fileSize > 1mb` |
| `>=` | Greater than or equal | `created >= -30d` |
| `<` | Less than | `width < 800` |
| `<=` | Less than or equal | `fileSize <= 500kb` |

String comparisons with `=` and `!=` are always case-insensitive.

### Pattern Matching

The `~` operator performs a **contains** match by default. Without wildcards, the value is matched anywhere in the field:

```
contentType ~ "image"     # matches "image/png", "image/jpeg", etc.
name ~ "report"           # matches "Q1 Report", "Annual reporting", etc.
```

Use `*` for any sequence of characters and `?` for a single character to create anchored patterns:

```
name ~ "project*"         # starts with "project" (no implicit wrapping)
contentType ~ "image/*"   # matches "image/png" but not "text/image"
originalName ~ "*.jpg"    # ends with .jpg
name ~ "Q?-report"        # Q1-report, Q2-report, etc.
```

:::info Wildcard behavior
When your value contains **no** unescaped `*` or `?` wildcards, `~` automatically wraps it with `*` on both sides, making it a substring/contains match. As soon as you include any wildcard, the value is used as-is, giving you precise control over anchoring.
:::

The `!~` operator is the negated form:

```
name !~ "draft*"          # does not start with "draft"
contentType !~ "image"    # does not contain "image"
```

Both `~` and `!~` are case-insensitive.

#### Regex Matching (PostgreSQL only)

On PostgreSQL deployments, `~*` and `!~*` match against a case-insensitive POSIX regular expression. Unlike `~`, the pattern is a real regex -- no `*`/`?` wildcard shortcuts, no implicit anchoring or `%...%` wrapping:

```
name ~* "^IMG_[0-9]{4}\.(jpe?g|png)$"    # names like IMG_0421.jpg
originalName !~* "\.(tmp|bak)$"          # not ending in .tmp or .bak
```

Allowed on string and `meta.<key>` fields (and string traversal leaves like `owner.name`). Not on numeric, datetime, or relation fields. On SQLite (no native regex) `~*`/`!~*` return an error. An invalid pattern surfaces the database's "invalid regular expression" message.

### Ranges -- `BETWEEN`

`BETWEEN` matches an inclusive range on both ends; `NOT BETWEEN` is the complement. It works wherever `>=`/`<=` do -- dates, numbers (including size units), strings (lexicographic), and `meta.<key>`. Bounds can be any value, including relative dates, `NOW()`, and `$params`:

```
created BETWEEN "2024-01-01" AND "2024-06-30"
fileSize NOT BETWEEN 1mb AND 10mb
created BETWEEN -30d AND NOW()
```

`f BETWEEN a AND b` is the same as `(f >= a AND f <= b)`. On a field that reads several rows (`notes.startDate`, `children.created`, `ancestors.` and `descendants.`), both bounds must hold for one of those rows, and `NOT BETWEEN` means that no row is in the range. When the upper bound is a day, month or year, all of it is included: the first example contains everything from 30 June 2024.

### Existence Checks

```
description IS EMPTY          # description is empty string or null
description IS NOT EMPTY      # description has a non-empty value
meta.rating IS NULL           # meta key not present
meta.rating IS NOT NULL       # meta key is present
tags IS EMPTY                 # no tags associated
```

### Set Operators

```
contentType IN ("image/png", "image/jpeg", "image/webp")
tags IN ("urgent", "review", "blocked")
contentType NOT IN ("video/mp4", "video/webm")
```

### Full-Text Search

Search the words of the name and description, and for resources also the original file name:

```
TEXT ~ "quarterly earnings"
type = note AND TEXT ~ "retrospective action items"
type = resource AND TEXT ~ "report.pdf"
type = resource AND TEXT ~ "photogr*"
```

Every word must occur, in any order, not the value as an exact phrase. A word matches a whole word. A `*` at the end of a word matches every word that starts with it, so `"photogr*"` finds "photograph" and "photography". It needs at least two letters or digits before it.

A text without a letter or digit, such as `"!!!"` or `"*"`, matches nothing. An empty text (`""`) is no condition: a query built around an empty search box then lists everything instead of nothing.

On SQLite the search uses the FTS5 index, which ignores accents: `"uber"` finds "über". On PostgreSQL it uses a `tsvector` column, which also matches English word forms: `"invoices"` finds "invoice". PostgreSQL reads a file name with its extension as one word, so use `"IMG_001*"` to find "IMG_001.jpg" there. When the full-text index is unavailable (for example the server was started with `-skip-fts`), `TEXT ~` looks for each word anywhere in the name or description, also inside a longer word. The [reference](./mrql-reference.md#text-search) has the full rules.

### Boolean Logic

Combine conditions with `AND`, `OR`, and `NOT`. Use parentheses for explicit grouping.

**Operator precedence** (highest to lowest):

1. `NOT`
2. `AND`
3. `OR`

```
# AND binds tighter than OR:
type = resource AND (tags = "photo" OR tags = "video")

# NOT applies to the next expression:
type = resource AND NOT tags = "archived"

# Explicit grouping:
(type = resource OR type = note) AND created > -7d
```

### Case Sensitivity

All comparisons are case-insensitive. `name = "Report"` matches "report", "REPORT", and "Report". Pattern matching with `~` is also case-insensitive.

### String Escaping

Strings are double-quoted. Use `\"` to include a literal quote and `\\` for a backslash:

```
name = "O\"Brien"
originalName = "C:\\Users\\me\\a.jpg"
```

In a `~` or `!~` pattern a backslash also makes the next character literal, so a `*`, `?` or backslash that should match itself is escaped once more (a backslash at the end of a pattern is a literal backslash):

```
name ~ "\\*"                      # contains a literal *
name ~ "what\\?*"                 # starts with "what?"
originalName ~ "C:\\\\Users\\\\*"    # starts with C:\Users\
```

## Dates

### Days, Months and Years

A date without a time is a whole day, month or year. This works on `created` and `updated`, and on `startDate` and `endDate` of notes.

```
created = "2026-07-14"         # on 14 July
created = "2026-07"            # in July
created = "2026"               # in 2026
created <= "2026-07-14"        # through the end of 14 July
created > "2026-07"            # from 1 August
created != "2026"              # in any other year
```

Functions name the periods around today, in the server's time zone:

| Function | Period |
|----------|--------|
| `TODAY()` `YESTERDAY()` `TOMORROW()` | A day |
| `THIS_WEEK()` `LAST_WEEK()` `NEXT_WEEK()` | A week, Monday to Sunday |
| `THIS_MONTH()` `LAST_MONTH()` `NEXT_MONTH()` | A calendar month |
| `THIS_YEAR()` `LAST_YEAR()` `NEXT_YEAR()` | A calendar year |

```
created = LAST_WEEK()                       # Monday to Sunday of last week
created >= LAST_WEEK()                      # since Monday of last week, this week included
updated = YESTERDAY()
endDate BETWEEN TODAY() AND NEXT_WEEK()
created IN (THIS_MONTH(), "2025-12")
```

With `>` the period itself is left out: `created > "2026-01-01"` starts on 2 January. Use `>=` to include it. A date that does not exist, such as `"2026-13"`, is an error.

A date with a time is one moment, not a period: `created < "2026-07-14T09:30"`. On `created` and `updated` a time zone counts, so `"2026-07-14T09:30:00+02:00"` and `"2026-07-14T07:30:00Z"` are the same moment. `startDate` and `endDate` store no zone, and one written after the time is ignored there.

:::note Changed behavior
Queries with `<=`, `>`, `=`, `!=`, `IN` or a `BETWEEN` upper bound and a date without a time used to compare with midnight at the start of that day. `created <= "2026-07-14"` left out everything written during the 14th, and `created = "2026-07-14"` matched next to nothing. `>=` and `<` are unchanged. Saved queries follow the new rule, and so do saved searches and links to a list page with such a filter. That includes links made by the sidebar's date filters, which used to write `created <= "2026-07-14"` and now write `<`. To keep the old upper bound, write `<` instead of `<=`.
:::

### Relative Dates and Moments

A relative date is an offset from the current moment. `-` goes back and `+` goes forward:

| Literal | Meaning |
|---------|---------|
| `-7d` | 7 days ago |
| `-2w` | 2 weeks ago |
| `-3m` | 3 months ago |
| `-1y` | 1 year ago |
| `+7d` | 7 days from now |
| `+3m` | 3 months from now |

| Function | Returns |
|----------|---------|
| `NOW()` | Current timestamp |
| `START_OF_DAY()` | Midnight of the current day |
| `START_OF_WEEK()` | Midnight of the current week's Monday |
| `START_OF_MONTH()` | Midnight of the first day of the current month |
| `START_OF_YEAR()` | Midnight of January 1 of the current year |

```
created > -7d                  # created in the last 7 days, to the minute
updated < -1y                  # not updated in over a year
created >= -3m AND created <= -1m   # created 1-3 months ago
endDate >= NOW() AND endDate <= +7d # ends within 7 days
updated < START_OF_MONTH()     # not updated this month
```

The units are days, weeks, months and years. There are no hours.

### Dates in Metadata

A date in `meta.<key>` is text such as `2026-12-22` or `2026-12-22T15:00`. Date functions and relative dates compare it as a date:

```
meta.due < NOW()               # overdue
meta.due = TODAY()             # due today, with or without a time
meta.due BETWEEN TODAY() AND +7d
```

- On metadata, `+7d`, `-7d` and `START_OF_*()` are whole days.
- `NOW()` is the current time. A value without a time stands for its whole day, so a task due today is not overdue until tomorrow.
- A missing key, a number and any other text never match, also with `!=`.
- A typed date is compared as plain text: `meta.due <= "2026-12-22"` leaves out `2026-12-22T15:00`, and `meta.due <= TODAY()` includes it.
- A stored time is compared as written. A zone suffix such as `Z` is not converted.

## File Size Units

Numeric values for `fileSize` accept unit suffixes (case-insensitive):

| Suffix | Multiplier |
|--------|-----------|
| `kb` | 1,024 bytes |
| `mb` | 1,048,576 bytes |
| `gb` | 1,073,741,824 bytes |

```
fileSize > 10mb
fileSize < 500kb
fileSize >= 1gb
```

## Ordering and Pagination

```
ORDER BY <field> [ASC|DESC]
LIMIT <n>
OFFSET <n>
```

Multiple ORDER BY columns are supported:

```
type = resource ORDER BY created DESC LIMIT 20
type = note ORDER BY updated ASC, name ASC LIMIT 50 OFFSET 100
```

Nonrandom entity queries use ascending IDs to break equal sort values, so display pages retain the same order when rows have identical names or timestamps. With no `ORDER BY`, each entity type is ordered by ID. Concurrent changes to matching rows can still move page boundaries.

A query with no `LIMIT` does not return everything. The server applies a default limit, set by `-mrql-default-limit` / `MRQL_DEFAULT_LIMIT` (500 by default) and editable at runtime as `mrql_default_limit`, and reports that it did so in the response as `default_limit_applied` and `applied_limit`. Write an explicit `LIMIT` when the count matters.

Each MRQL statement runs under a deadline set by `-mrql-query-timeout` / `MRQL_QUERY_TIMEOUT`, 10 seconds by default and editable at runtime as `mrql_query_timeout`. A query that exceeds it fails and is recorded as a warning at `/logs` with entity type `mrql`. In cross-entity mode a timed-out entity branch is reported as a warning in the response instead of failing the whole query.

### Random Order -- `RANDOM()`

`ORDER BY RANDOM()` returns rows in a random order -- handy for a random sample with `LIMIT`:

```
type = resource AND tags IS EMPTY ORDER BY RANDOM() LIMIT 20
type = note ORDER BY name, RANDOM()        # random tiebreak within equal names
```

`RANDOM()` takes no `ASC`/`DESC` and cannot be combined with `GROUP BY`. A fresh execution re-rolls the sample. The `/mrql` web UI retains a signed snapshot for display paging and query-wide Mass Edit, so those operations keep the same bounded sample for up to one hour. API callers using `render=list` must send the returned `snapshot` on subsequent pages. Requests without a snapshot (including ordinary `LIMIT`/`OFFSET` paging) draw a fresh sample and can repeat earlier rows.

Random sampling must examine every matching row before applying `LIMIT`. A small
limit bounds the result size, but does not bound the scan. MRQL's Explain output
flags this when `RANDOM()` is the first sort key.

For PostgreSQL queries ordered only by `RANDOM()` with a limit, MRQL selects IDs
and their random keys first, then fetches the selected entities in the same SQL
statement. This keeps descriptions and other payload columns out of the sample
sort and preserves filtering, scope, offset, and random order. Metadata filters
can still require a full scan unless a suitable index exists.

For a frequently used numeric filter such as `meta.score = 10`, add **score / Numeric** under **Indexed metadata keys** in the relevant
resource-category editor. See [indexed metadata keys](meta-schemas.md#indexed-metadata-keys)
for background build status, supported filters, and CLI/API configuration.

Choose indexes for metadata keys queried frequently; each adds storage and
maintenance on writes. Managed numeric indexes handle long metadata values
separately so adding an index does not restrict what can be stored. The database
chooses whether to use an index based on its statistics and the number of
matches; Explain with a native plan shows that choice. An index on raw JSON or
text extraction alone does not match MRQL's numeric comparison expressions.

### Relevance Order -- `RANK`

`ORDER BY RANK` sorts full-text results by relevance, most relevant first (no direction needed; `RANK DESC` reverses to least-relevant first):

```
type = note AND TEXT ~ "kubernetes migration" ORDER BY RANK LIMIT 10
```

`RANK` requires exactly one `TEXT ~` predicate (its term defines the relevance), a single entity type, and no `GROUP BY`. It errors if the server was started with full-text search disabled (`-skip-fts`) -- a relevance sort over the non-indexed fallback would be meaningless. On SQLite, a user confined to a group's subtree gets matches first, highest ID first for ascending `RANK`, instead, because SQLite's relevance score depends on documents that user cannot see.

## Scope

The `SCOPE` clause filters query results to entities within a group's ownership subtree. Place `SCOPE` after the filter expression and before `GROUP BY`:

```
type = "resource" SCOPE 42 ORDER BY created LIMIT 10
type = "note" SCOPE "My Project"
```

### Scope by ID

`SCOPE <number>` filters to the group with that ID and all its descendants:

```
type = resource SCOPE 42
```

This returns all resources owned by group 42 or any group underneath it in the hierarchy.

### Scope by Name

`SCOPE "group name"` looks up the group by name (case-insensitive):

```
type = resource SCOPE "Vacation Photos"
```

If multiple groups share the same name, MRQL returns an error listing all matches with their IDs so you can switch to `SCOPE <id>`.

If no group has the name, the query stops with an error that offers the closest name: `scope group not found: "Vacaton Photos". Did you mean "Vacation Photos"?`

### Scope with GROUP BY

Scope is applied before grouping:

```
type = resource SCOPE 42 GROUP BY contentType COUNT()
type = resource SCOPE 42 COUNT() MEDIAN(fileSize)
```

### No Scope

Omitting `SCOPE` or using `SCOPE 0` returns all matching entities regardless of ownership.

### Scope as a Condition

`scope` also works inside the filter, like a field. Use it to leave a group out, to name several groups, or to combine a group with other conditions:

```
type = resource AND scope != "Trash"
type = note AND scope IN ("Work", "Home")
type = resource AND (scope = "Inbox" OR tags = "unsorted")
type = resource COUNT_IF(scope = "Work") COUNT()
type = resource AND scope != "Trash" SCOPE "Work"
```

`scope = "Work"` matches exactly what `SCOPE "Work"` returns: the group, every group below it, and the resources and notes any of them owns. `scope !=` matches everything else, including resources and notes that no group owns.

- The operators are `=`, `!=`, `IN` and `NOT IN`.
- The value is a group's ID or name, found the same way as for `SCOPE`. A group that does not exist is an error, for `!=` too.
- `scope = 0` is refused. Leave the condition out to search everywhere.
- It works without `type`, in the filter bar of a list page, and wherever else a filter is accepted, except in the queries of note app grants.
- `scope = "root"` looks for a group with the name "root". For the root group of the current page, use the `scope="root"` attribute of the shortcode.

A user who can see only one part of the archive always searches that part, so the `SCOPE` clause is ignored for them. A condition cannot be ignored. If it names a group outside their part, the query stops with the same message as for a group that does not exist: `scope group not found, or outside your part of the archive: "Trash"`. Keep this in mind when you share a query such as `scope != "Trash"`.

### Entity Types

- **Resources and Notes:** Scope filters by `owner_id` -- entities owned by groups in the subtree.
- **Groups:** Scope filters by `id` -- the scoped group itself and all its descendants.

## GROUP BY and Aggregation

Group results by field values with optional aggregate functions, or leave out `GROUP BY` and aggregate the whole filtered set. Both need an explicit entity type (`type = "resource"`, `type = "note"`, or `type = "group"`).

```
type = "<entity>" [<conditions>] GROUP BY <key>[, <key>...] [<aggregates>] [HAVING ...] [ORDER BY ...] [LIMIT <n>]
type = "<entity>" [<conditions>] <aggregates> [HAVING ...] [ORDER BY ...] [LIMIT <n>]
```

A `<key>` is a field, a [date bucket](#aggregated-mode) such as `created.month`, a `<relation>.count`, or `BIN(field, width)`.

### Modes

| Mode | Trigger | Returns |
|------|---------|---------|
| Aggregated | `GROUP BY` with aggregate functions | One flat row of computed values per group |
| Summary | Aggregate functions with no `GROUP BY` | One flat row for the whole filtered set |
| Bucketed | `GROUP BY` without aggregate functions | Entity rows organized into groups |

### Aggregate Functions

| Function | Argument | Field types | Output key |
|----------|----------|-------------|------------|
| `COUNT()` | none | n/a | `count` |
| `COUNT(field)` | required | scalar, meta, `<relation>.count` | `count_{field}` |
| `COUNT(DISTINCT field)` | required | scalar, meta | `count_distinct_{field}` |
| `SUM(field)` | required | numeric, meta, `<relation>.count` | `sum_{field}` |
| `AVG(field)` | required | numeric, meta, `<relation>.count` | `avg_{field}` |
| `MIN(field)` | required | numeric, datetime, meta, `<relation>.count` | `min_{field}` |
| `MAX(field)` | required | numeric, datetime, meta, `<relation>.count` | `max_{field}` |
| `MEDIAN(field)` | required | numeric, meta, `<relation>.count` | `median_{field}` |
| `PERCENTILE(field, p)` | field and a number 0 to 100 | numeric, meta, `<relation>.count` | `p{p}_{field}` (`p90_fileSize`, `p99_9_width`) |
| `IQR(field)` | required | numeric, meta, `<relation>.count` | `iqr_{field}` |
| `STDDEV(field)`, `STDDEV_POP(field)` | required | numeric, meta, `<relation>.count` | `stddev_{field}`, `stddev_pop_{field}` |
| `VARIANCE(field)`, `VARIANCE_POP(field)` | required | numeric, meta, `<relation>.count` | `variance_{field}`, `variance_pop_{field}` |
| `PERCENT()` | none | n/a | `percent` |
| `PERCENT(field)` | required | numeric, meta, `<relation>.count` | `percent_{field}` |
| `COUNT_IF(condition)` | a filter expression | n/a | `count_if_{field}` (first field the condition names) |
| `PERCENT_IF(condition)` | a filter expression | n/a | `percent_if_{field}` |

Aggregate functions are case-insensitive (`count()`, `COUNT()`, `Count()` all work). Any aggregate can end with `AS name` to choose its output key (`COUNT() AS n`). The statistics functions, their exact definitions (sample versus population, the percentile method, which meta values count as numbers, empty sets) and the chart are documented in [MRQL Statistics](./mrql-statistics.md).

### Aggregated Mode

When aggregate functions are present, GROUP BY returns flat rows of computed values, one row per unique combination of the grouped fields.

```
type = resource GROUP BY contentType COUNT()
type = resource GROUP BY contentType COUNT() SUM(fileSize) AVG(fileSize)
type = resource GROUP BY contentType COUNT() ORDER BY count DESC
type = resource GROUP BY meta.source COUNT()
type = note GROUP BY owner, noteType COUNT()
type = resource AND fileSize > 10mb GROUP BY contentType MIN(fileSize) MAX(fileSize)
type = resource GROUP BY contentType COUNT() MEDIAN(fileSize) PERCENTILE(fileSize, 90)
```

Each result row includes the grouped field values plus one key per aggregate function (e.g., `count`, `sum_fileSize`, `avg_fileSize`).

The response also carries a `columns` array: the column names in the order the query wrote them, grouped fields first and then aggregates. The `/mrql` results table, `mr mrql run` and `mrql export --format csv` all follow it, so the three agree. Read `columns` rather than the key order of a `rows` entry -- a JSON object carries no order, and enumerating a row's keys gives you the parser's order, not the query's. It also carries `columnInfo` (the role, kind, unit and bin width of each column) and `truncated`; see [MRQL Statistics](./mrql-statistics.md#columninfo-and-truncated).

Add `HAVING` after the aggregate list to keep only buckets whose aggregates match; conditions use aggregate functions (never plain fields) and combine with `AND` / `OR` / `NOT`. Any aggregate above can be used, and it does not have to be in the aggregate list:

```
type = resource GROUP BY hash COUNT() HAVING COUNT() > 1 ORDER BY count DESC
type = resource GROUP BY tags COUNT() HAVING SUM(fileSize) > 1gb AND COUNT() >= 10
```

Datetime fields can be bucketed by calendar period in UTC with `.day`, `.week` (Monday start), `.month`, or `.year` -- valid in GROUP BY (both modes) and its ORDER BY only:

```
type = note GROUP BY created.month COUNT() ORDER BY created.month ASC
```

### Summary Mode

Aggregates written directly after the filter, with no `GROUP BY`, summarise the whole filtered set in a single row (`SCOPE` still goes before the aggregates):

```
type = resource COUNT() SUM(fileSize) AVG(fileSize) MEDIAN(fileSize)
type = resource AND contentType ~ "image/*" SCOPE 42 COUNT() PERCENTILE(width, 90)
type = resource COUNT() MEDIAN(fileSize) HAVING COUNT() >= 30
```

`HAVING`, `ORDER BY`, `LIMIT` and `OFFSET` mean what they mean in SQL for one group: `HAVING` keeps or drops the row, so the last example returns no row unless at least 30 resources match. A summary returns a row even when nothing matches (counts are 0, other aggregates NULL), and the server never adds its default `LIMIT` to it. See [MRQL Statistics](./mrql-statistics.md#summaries).

### Numeric Bins

`BIN(field, width)` is a `GROUP BY` key that groups a number into fixed-width bins, the basis of a histogram. The key is the bin's lower bound and is named `bin_{field}`. `fileSize` accepts the size units in the width:

```
type = resource GROUP BY BIN(fileSize, 5mb) COUNT()
type = resource AND contentType ~ "image/*" GROUP BY BIN(width, 200) COUNT() AVG(height)
```

`<relation>.count` can be a key too (`GROUP BY tags.count COUNT()`). See [MRQL Statistics](./mrql-statistics.md#histograms-bin) for the exact bin rules.

### Bucketed Mode

When no aggregate functions are specified, GROUP BY returns entities organized into named buckets, one bucket per unique value of the grouped field.

```
type = resource GROUP BY contentType LIMIT 5
type = resource GROUP BY meta.camera_model LIMIT 10
type = note GROUP BY owner ORDER BY name ASC LIMIT 3
```

In bucketed mode, `LIMIT` applies **per bucket** (maximum items per group), not to the total result set.

A bucketed response carries a `keyColumns` array, the counterpart of `columns` above: the group-by key names in the order the query wrote them, matching the leading columns of `mrql export --format csv`. Each bucket's `key` object may carry entries `keyColumns` does not name -- a bucket keyed on a relation field also gets `<field>_id` so two same-named groups stay distinguishable -- so read `keyColumns` for order and the `key` object for values.

### ORDER BY with GROUP BY

- **Aggregated mode:** ORDER BY can reference group fields or aggregate output keys (`count`, `sum_fileSize`, `median_fileSize`, an `AS` alias, etc.)
- **Summary mode:** ORDER BY can reference aggregate output keys only; with one row it changes nothing
- **Bucketed mode:** ORDER BY applies to items within each bucket

### Constraints

- GROUP BY, and aggregates without it (a summary), require `type = "resource|note|group"` (cross-entity grouping is not supported)
- Traversal paths are supported: `owner.name`, `owner.parent.name`, `owner.meta.key`, etc.
- Maximum 1000 buckets in bucketed mode

## Traversal

MRQL supports filtering by properties of related groups through dotted field paths. Traversal works on:

- **Resources and notes:** `owner` accesses the owner group
- **Groups:** `parent` accesses the parent group, `children` accesses child groups

### Single-Level Traversal

```
type = resource AND owner.name = "Project Alpha"
type = resource AND owner.tags = "active"
type = resource AND owner.category = 3
type = group AND parent.name = "Acme Corp"
type = group AND children.name ~ "Q*"
```

### Multi-Level Traversal

Chain traversal fields to reach groups further up or down the hierarchy. After the first step, you're always in group context, so `parent` and `children` are the valid intermediate steps:

```
type = resource AND owner.parent.name = "Acme Corp"
type = resource AND owner.parent.tags = "active"
type = note AND owner.children.name ~ "Sprint*"
type = group AND parent.parent.name = "Root"
type = group AND parent.parent.tags = "org-level"
```

Maximum traversal depth is 8 parts (7 traversal steps + 1 leaf field).

### Valid Traversal Subfields

At the end of a traversal chain, you can access these group fields:

- **Scalar:** `name`, `description`, `category`, `url`, `id`, `guid`, `created`, `updated`
- **Relation:** `tags` (match by tag name)
- **Meta:** `meta.<key>` (e.g., `owner.meta.region`)

`parent`, `children` and `owner` are valid as a traversal leaf only under `IS NULL` / `IS NOT NULL`, as in `owner.parent IS NULL` or `parent.parent IS NOT NULL`. Comparing them is an error.

Traversal fields follow the same operators as regular fields. Traversal deeper than 8 parts is not supported.

### Fields of Linked Items

`notes.`, `groups.` and `resources.` reach a field of the items linked to a row. On groups, `ownResources.` and `ownNotes.` do the same for the items in the group.

```
type = resource AND notes.noteType = "Meeting"      # files attached to a meeting note
type = note AND resources.contentType ~ "image/*"   # notes with a picture
type = group AND ownNotes.tags = "todo"             # groups holding a note tagged "todo"
```

A condition is true when at least one linked item matches, and a negated one when none does. Two conditions may be met by two different linked items: `notes.noteType = "Meeting" AND notes.tags = "urgent"` also finds a resource with one meeting note and another urgent note. Linked fields take one step and one field, and work only in filters. See the [reference](./mrql-reference.md) for the details.

### Recursive Traversal: `ancestors.` / `descendants.`

Multi-level traversal (`parent.parent.name`) requires you to know the depth. When you want to match at *any* depth, use the `ancestors.` and `descendants.` roots, which walk the group hierarchy transitively. They are valid on every entity type.

```
type = group AND ancestors.name = "Archive"        # groups anywhere below "Archive"
type = group AND descendants.tags = "wip"           # groups with a WIP-tagged descendant, at any depth
type = resource AND ancestors.meta.region = "eu"    # resources whose owner sits under an EU group
```

- **Base group.** For a group, itself; for a resource or note, its `owner` group.
- **Strict.** `ancestors`/`descendants` exclude the base group. A resource stored directly in "Archive" does *not* match `ancestors.name = "Archive"` -- write `owner.name = "Archive" OR ancestors.name = "Archive"` for "in Archive or anywhere below it".
- **One leaf field.** The predicate takes exactly one group field: a scalar (`name`, `category`, `id`, ...), `tags`, or `meta.<key>`. Chaining further (`ancestors.parent.name`) is not supported.
- **Existential negation.** `ancestors.category != 3` means *no ancestor has category 3* (and owner-less rows, which have no ancestors, match). `IN`, `IS EMPTY`/`IS NULL`, `ORDER BY`, and `GROUP BY` are not supported on these roots.

### Similarity Search: `SIMILAR TO`

`SIMILAR TO resource(<id>)` matches resources that are perceptually similar to the target resource. It reads the precomputed similarity pairs -- the same data behind the resource page's similarity sidebar -- so it is fast at any library size and never computes hashes at query time.

```
type = resource AND SIMILAR TO resource(1234)                    # similar images, runtime threshold
type = resource AND SIMILAR TO resource(1234) WITHIN 2           # near-duplicates only
type = resource AND SIMILAR TO resource(1234) AND tags != "reviewed"
type = resource AND SIMILAR TO resource(1234) ORDER BY distance ASC LIMIT 20
```

- **Thresholds.** Without `WITHIN`, the live `hash_similarity_threshold` runtime setting applies (default 10), and the `hash_ahash_threshold` secondary filter applies whenever set above 0 (its normal state) -- MRQL results match the similarity sidebar exactly, and tuning the settings applies to saved queries instantly. `WITHIN <d>` overrides the primary distance; the valid range is 0-11 because pairs are only stored up to distance 11.
- **The target never matches itself.** Consequently `NOT SIMILAR TO resource(N)` includes resource N.
- **Missing data means empty, not an error.** A nonexistent target, a non-image, or a resource the hash worker has not processed yet matches nothing.
- **Sorting.** `ORDER BY distance` (ASC or DESC) sorts by the perceptual distance to the target and requires exactly one `SIMILAR TO` predicate in the query. Rows matched by other OR branches that have no stored pair sort last.
- **Resource entity only.** `type = note/group` queries reject it; in a type-guarded OR, the similarity branch simply matches nothing for other entities.

## Cross-Entity Queries

Omitting `type` causes MRQL to fan out the query across resources, notes, and groups simultaneously. Only common fields (`id`, `name`, `description`, `created`, `updated`, `tags`, `guid`, `meta.<key>`) and `TEXT ~` full-text search are valid in cross-entity mode.

```
name ~ "budget*"                              # search all entity types
tags = "urgent" LIMIT 30                      # across all types
TEXT ~ "quarterly review" LIMIT 30            # full-text across all types
```

Results are returned grouped by entity type (resources, then notes, then groups). `ORDER BY`, `LIMIT`, and `OFFSET` apply globally across the merged result set. Cross-entity sorting supports every common field that can be sorted (`id`, `name`, `description`, `created`, `updated`, `guid`, `meta.<key>`). Equal values are ordered by type and then by ID, so pages neither repeat nor miss a row. `ORDER BY RANDOM()` draws a sample proportional to how many of each type matched.

## Saved Queries

Any query can be saved for later reuse:

1. Write and run a query in the `/mrql` editor
2. Click **Save**, provide a name and optional description
3. The query appears in the **Saved Queries** panel

Saved queries can be:
- **Loaded** by clicking them in the panel (populates the editor)
- **Run directly** via the CLI with `mr mrql run <name-or-id>`
- **Deleted** by hovering a query and clicking the Delete button
- **Updated** via the API (`PUT /v1/mrql/saved?id=N`)

## Server-Side Rendering

The MRQL execute endpoints (`POST /v1/mrql` and `POST /v1/mrql/saved/run`) accept a `render=1` query parameter. When set, the server processes each result entity's `CustomMRQLResult` template (if defined on its Category, Resource Category, or Note Type) and populates a `renderedHTML` field in the JSON response.

```bash
curl -X POST "http://localhost:8181/v1/mrql?render=1" \
  -H "Content-Type: application/json" \
  -d '{"query": "type = resource AND tags = \"photos\""}'
```

With `render=1`, entities without a `CustomMRQLResult` template omit `renderedHTML`. The `/mrql` web UI uses `render=list`: custom results remain supported inside a selectable card, with standard resource, note, or group cards as the fallback.

For `render=list`, `displayPage` and `displaySize` are JSON body fields. The page size caps rendered cards at 100, including cards inside buckets. A bucket can continue onto another page: send `listPage.nextOffset` as `displayOffset` and `listPage.nextItemOffset` as `displayItemOffset`. These display controls preserve the authored per-bucket `LIMIT`. Flat `listPage.total` counts results within the query's `LIMIT`/`OFFSET`; bucket totals count matching buckets. Bucket page numbers become available as their continuation cursors are visited.

Cards share CustomCSS and an inline MRQL query budget per response. If nested queries exhaust that budget, the results warning suggests reducing the page size. Deleted entities and entities moved outside the caller's scope disappear during hydration. Cards and Compact share selection and actions; Compact constrains thumbnails and descriptions for a denser layout.

## Examples Cookbook

### Finding resources by type and size

```
type = resource AND contentType ~ "image/*" AND fileSize > 5mb
```

### Recently modified notes with a specific tag

```
type = note AND tags = "todo" AND updated > -7d ORDER BY updated DESC
```

### Resources added this week without any tags

```
type = resource AND tags IS EMPTY AND created >= START_OF_WEEK()
```

### Large video files

```
type = resource AND contentType ~ "video/*" AND fileSize > 500mb ORDER BY fileSize DESC
```

### Groups with no parent (top-level only)

```
type = group AND parent IS EMPTY
```

### Notes in a specific group updated recently

```
type = note AND groups = "Project Alpha" AND updated > -30d
```

### Resources matching multiple content types

```
type = resource AND contentType IN ("image/png", "image/jpeg", "image/webp", "image/gif")
```

### Resources with missing descriptions

```
type = resource AND description IS EMPTY
```

### Full-text search within a date range

```
type = note AND TEXT ~ "budget forecast" AND created >= -90d ORDER BY created DESC
```

### Groups in a specific category added this year

```
type = group AND category = "Person" AND created >= START_OF_YEAR()
```

### Resources with metadata rating above threshold

```
type = resource AND meta.rating > 4
```

### Everything tagged "urgent" across all entity types

```
tags = "urgent" LIMIT 50
```

### Resources with a specific original filename pattern

```
type = resource AND originalName ~ "screenshot_*" ORDER BY created DESC
```

### High-resolution images from the last month

```
type = resource AND contentType ~ "image/*" AND width >= 1920 AND created > -30d
```

### Notes not updated in over six months

```
type = note AND updated < -180d ORDER BY updated ASC
```

### Groups with children named after a pattern

```
type = group AND children.name ~ "Q* 2025"
```

### Resources excluding drafts and archived

```
type = resource AND NOT (tags IN ("draft", "archived")) ORDER BY created DESC LIMIT 25
```

### Resources owned by a specific group

```
type = resource AND owner = "Project Alpha"
```

### Resources whose owner has a specific tag

```
type = resource AND tags = "photo" AND owner.tags = "active"
```

### Resources whose owner's parent matches

```
type = resource AND owner.parent.name = "Acme Corp"
```

### Groups with deeply nested parent

```
type = group AND parent.parent.name = "Root Organization"
```

### Count resources by content type

```
type = resource GROUP BY contentType COUNT() ORDER BY count DESC
```

### Total and average file size per content type

```
type = resource GROUP BY contentType COUNT() SUM(fileSize) AVG(fileSize)
```

### Size extremes for large files by content type

```
type = resource AND fileSize > 10mb GROUP BY contentType MIN(fileSize) MAX(fileSize)
```

### Notes by owner and note type

```
type = note GROUP BY owner, noteType COUNT()
```

### Median and 90th percentile file size per content type

```
type = resource GROUP BY contentType COUNT() MEDIAN(fileSize) PERCENTILE(fileSize, 90)
```

### File size histogram in 5 MB bins

```
type = resource GROUP BY BIN(fileSize, 5mb) COUNT()
```

### Share of untagged resources per content type

```
type = resource GROUP BY contentType COUNT() PERCENT_IF(tags IS EMPTY) AS untagged_pct ORDER BY untagged_pct DESC
```

### Library summary in one row

```
type = resource COUNT() SUM(fileSize) AVG(fileSize) MEDIAN(fileSize) STDDEV(fileSize)
```

### Resources bucketed by content type (5 per bucket)

```
type = resource GROUP BY contentType LIMIT 5
```

### Resources bucketed by metadata field

```
type = resource GROUP BY meta.camera_model LIMIT 10
```

## Parameterized Queries (Reports)

A query may contain `$name` placeholders in **value positions** -- anywhere a
literal value is accepted (comparison right-hand side, `IN (...)` list items, and
`HAVING` comparison right-hand side). A placeholder name is `[a-zA-Z_][a-zA-Z0-9_]*`.
Placeholders are **not** allowed in field names, `LIMIT`/`OFFSET`, `SCOPE`,
`WITHIN`, or `GROUP BY` keys. A `$name` inside a quoted string stays literal text.

```
type = resource AND tags = $tag AND created > $since
type = note AND name ~ $needle LIMIT 50
type = resource GROUP BY contentType COUNT() HAVING COUNT() > $min
tags IN ($a, $b)
```

`$this.id`, `$this.name`, `$this.owner`, `$this.category` and `$this.meta.<path>`
are not parameters. They read the entity a [shortcode](./shortcodes.md#the-current-entity-this)
is rendered for, so they work only in a shortcode's query. On the `/mrql` page, in the
CLI and in a saved query they are an error.

Parameters make a saved query reusable as a **report**: save it once with
placeholders, then supply values at run time.

- **Binding is at the value level, never string interpolation** - bound values
  translate to database bind placeholders exactly like typed literals, so they are
  injection-safe by construction. `tag = $t` with `t = 'x" OR 1=1'` is just an
  unusual tag string that matches nothing.
- **Value coercion mirrors the lexer.** A supplied string behaves as if typed at
  that position: a bare number (`42`, `10mb`), a relative date (`-7d`), or a date
  function (`TODAY()`) is parsed as that literal; anything else becomes a plain
  string. Next to a field that holds text, such as `name` or `tags`, and after `~`
  on metadata, a relative date or a date function stays the text you supplied.
  Force a string by wrapping in quotes (CLI: `--param n='"42"'`).
- **Every placeholder must be supplied.** A missing value is a 400 error listing
  the missing name; an unknown/extra parameter is also rejected (typo protection).
  Names are case-sensitive.
- **Saving is allowed with unbound placeholders** - validation accepts a
  placeholder against any field type and re-checks compatibility once bound.

On the `/mrql` page, one labeled input appears per placeholder above the Run
button; loading a saved report focuses the first empty input instead of running.

From the CLI, bind with repeatable `--param`:

```bash
mr mrql 'type = resource AND created > $since' --param since=-7d
mr mrql run monthly-report --param month=2026-07
```

Via the API, `POST /v1/mrql` accepts a `params` object; `POST /v1/mrql/saved/run`
also accepts `param.<name>=<value>` query parameters. In `[mrql]` shortcodes and
plugin `mah.db.mrql_query`, supply `param-<name>` attributes / a `params` table.

## EXPLAIN

`POST /v1/mrql/explain` (and `mr mrql explain`) returns the SQL statement(s) a
query would run **without executing it**. The reported SQL reflects what would
actually run: the default `LIMIT` is applied, `SCOPE` is resolved, and RBAC forced
scoping is included. A flat single-entity query yields one statement; a
cross-entity query yields one per entity table, and with `ORDER BY` runs one more to merge their order; aggregated `GROUP BY` or a summary yields one;
bucketed `GROUP BY` shows the key-discovery query and notes the per-bucket fan-out.

```bash
mr mrql explain 'type = resource AND fileSize > 1mb'
mr mrql explain --saved my-report --param since=-7d --json
```

On the `/mrql` page, the **Explain** button (or `Mod-Shift-Enter`) opens a panel
above the results showing the interpolated SQL per statement, with a toggle for the
raw parameterized SQL and its bind variables.

## Export

`GET|POST /v1/mrql/export` (and `mr mrql export`) streams query results as a
download. `format=csv` (default) or `format=json`. The same inputs as execution
apply (`query` or `id`/`name`, `params`, `limit`, `page`, `buckets`, `offset`).

- **CSV -- aggregated**: the `GROUP BY` keys (none for a summary) then the aggregate output keys or `AS` aliases, in query order. A NULL is an empty cell.
- **CSV -- flat**: a fixed scalar column set per entity (`meta` as a JSON string).
  CSV requires a single entity type -- use `format=json` for cross-entity results.
- **CSV -- bucketed**: the bucket-key columns prepended to the flat item columns.
- **JSON**: the exact `/v1/mrql` response body as a download.

When no explicit `LIMIT` is present the default is applied and reported via the
`X-MRQL-Default-Limit-Applied` response header.

```bash
mr mrql export 'type = resource' --format csv -o resources.csv
mr mrql export --saved my-report --format json --param since=-7d
```

The `/mrql` results header has **Export CSV** / **Export JSON** buttons that
re-submit the current query and parameters.

## See Also

- [MRQL Reference](./mrql-reference.md) -- compact syntax cheatsheet for quick lookup
- [MRQL Statistics](./mrql-statistics.md) -- summaries, percentiles, spread, shares, histograms and the result chart
- [Saved Queries (SQL)](./saved-queries.md) -- the raw-SQL query runner, separate from MRQL saved queries (documented above)
