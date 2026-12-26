<!--
GENERATED FILE. DO NOT EDIT.

Language sections come from docs-site/docs/features/mrql-reference.md.
The CLI section is built from the live Cobra command tree.

Regenerate with:  npm run skills-gen
-->

# MRQL Reference

A compact syntax reference for the Mahresources Query Language (MRQL). For the full conceptual overview with background and examples of when to use MRQL, see [MRQL Query Language](https://egeozcan.github.io/mahresources/features/mrql).

## Query Shape

```
[type = "resource|note|group" AND] <conditions>
  [SCOPE <group-id-or-name>]
  [GROUP BY <key>[, <key>...]] [<aggregates>] [HAVING <aggregate-conditions>]
  [ORDER BY <field> [ASC|DESC] | RANDOM() | RANK]
  [LIMIT <n>] [OFFSET <n>]
```

`<key>` is a field, a date bucket (`created.month`), `<relation>.count` or `BIN(field, width)`. Aggregates without `GROUP BY` make a [summary](#summary----aggregates-without-group-by). `HAVING` needs at least one aggregate.

## Guardrails

MRQL applies fixed safety limits before translation or execution:

| Guardrail | Maximum |
|---|---:|
| Query text | 32,768 bytes |
| Lexer tokens | 2,048 |
| Nested `NOT` / boolean parentheses | 64 |
| Values in one `IN` / `NOT IN` list | 500 |
| Different words in one `TEXT ~` search | 64 |
| Interactive `LIMIT` | 10,000 |
| Interactive `OFFSET` | 10,000 |
| Export `LIMIT` | 10,000 |
| Export `OFFSET` | 10,000 |
| Buckets (bucketed `GROUP BY`) | 1,000 |

Queries exactly at a limit are accepted. Larger explicit execution limits are
rejected rather than silently truncated. A query without `LIMIT` uses the MRQL
default limit: `-mrql-default-limit` / `MRQL_DEFAULT_LIMIT`, 500 by default,
editable at runtime as `mrql_default_limit`.

## Operators

| Operator | Meaning | Example |
|---|---|---|
| `=` | Equal (case-insensitive for strings) | `name = "Report"` |
| `!=` | Not equal | `contentType != "application/pdf"` |
| `>` `>=` `<` `<=` | Numeric / datetime comparisons | `fileSize > 1mb`, `created >= -30d` |
| `~` | Contains / wildcard pattern (case-insensitive) | `name ~ "project*"`, `contentType ~ "image"` |
| `!~` | Negated pattern match | `contentType !~ "image"` |
| `~*` / `!~*` | Case-insensitive POSIX regex match / negation (**PostgreSQL only**) | `name ~* "^IMG_[0-9]{4}"` |
| `BETWEEN ... AND ...` | Inclusive range (also `NOT BETWEEN`); a day, month or year as the upper bound is included to its end | `created BETWEEN "2024-01-01" AND "2024-06-30"`, `fileSize NOT BETWEEN 1mb AND 10mb` |
| `IS EMPTY` / `IS NOT EMPTY` | Value is empty/null or has content | `description IS NOT EMPTY` |
| `IS NULL` / `IS NOT NULL` | Meta key absent / present | `meta.rating IS NOT NULL` |
| `IN (...)` / `NOT IN (...)` | Set membership | `contentType IN ("image/png", "image/jpeg")` |
| `AND` `OR` `NOT` | Boolean logic (precedence: NOT > AND > OR) | `tags = "photo" AND NOT tags = "archived"` |

## Fields (by entity type)

**Common to all types:** `id`, `name`, `description`, `created`, `updated`, `tags`, `guid` (stable UUIDv7), `meta.<key>`, `TEXT` (full-text search). `TEXT` searches one index shared by every account, so for a user confined to a group's subtree, how long a query takes can reflect content outside that subtree. See [Text Search](#text-search).

**Resources only:** `groups` (alias `group`), `owner`, `category`, `contentType`, `fileSize`, `width`, `height`, `originalName`, `originalLocation`, `hash`, `notes`, `similarImages`.

**Notes only:** `groups` (alias `group`), `owner`, `noteType`, `startDate`, `endDate`, `shared`, `resources`.

**Groups only:** `category`, `url`, `parent`, `children`, `ownResources`, `ownNotes`, `resources`, `notes`.

Relation fields (`tags`, `groups`/`group`, `notes`, `resources`, `ownResources`, `ownNotes`, `children`) match related entities by name or numeric ID with `=` and `!=`, by name with `~` and `!~`, and support `IS [NOT] EMPTY`. All of them except `children` also support `IN` / `NOT IN`; `owner` and `parent` do not. A list reads each value as `=` does, and can mix both: `tags IN ("urgent", 12)` finds the tag named "urgent" and the tag with ID 12.

### Items in a group and related items

A group has two kinds of resources and notes. Those *in* the group have it as their `owner`. Others are only *related* to it, and usually live in another group.

| Field on a group | Items | Example |
|---|---|---|
| `ownResources`, `ownNotes` | in the group: their owner is this group | `ownResources IS EMPTY`, `ownNotes ~ "contract"` |
| `resources`, `notes` | related to the group, whoever owns them | `resources = "Floor plan"` |

```
type = group AND ownResources IS EMPTY AND ownNotes IS EMPTY AND children IS EMPTY
type = group ORDER BY ownResources.count DESC LIMIT 20
type = group AND ownNotes ~ "contract"
```

`ownResources` and `ownNotes` look at the group itself, not at its subgroups. `ownResources IN ("a.pdf", 7)` mixes names and IDs. A negated match (`ownNotes != "x"`) includes groups that own nothing. The editor shows a hint when `resources` or `notes` is tested with `IS EMPTY` or `.count` on a group, because the own field is usually the one meant.

`owner` and `parent` accept either form: a number compares the foreign key, and a string matches the referenced group's **name** (`owner = 42` and `owner = "Project Alpha"` both work).

`category` and `noteType` match by ID or by name. A number is the ID, a quoted value is the name in any case. The same rules hold after `owner.`, `parent.`, `children.`, `ancestors.` and `descendants.`.

| Written | Matches |
|---|---|
| `category = 3` | the category with ID 3 |
| `category != 3` | every other category; rows with no category are left out |
| `category = "Photos"` | the category named Photos |
| `category = "3"` | the category with ID 3, or one named "3" |
| `category != "Photos"`, `category !~ "photo*"` | everything else, rows with no category included |
| `category ~ "photo*"` | categories by name pattern |
| `category IN ("Photos", 7)` | either one; names and IDs can be mixed |
| `category NOT IN (3, 7)` | every other category; rows with no category are left out |
| `category NOT IN ("Photos", 7)` | everything else, rows with no category included, as soon as one value is a name |

`>`, `>=`, `<`, `<=` and `BETWEEN` compare IDs; with a name they are an error. Several note types can share a name, and all of them match. `ORDER BY category`, `GROUP BY category` and aggregates use the ID.

```
type = resource AND category = "Photos" AND created > -30d
type = note AND noteType IN ("Meeting", "Interview") ORDER BY startDate DESC
type = group AND descendants.category = "Archive"
```

Two derived fields behave differently from the rest:

- `similarImages` is a derived relation over resources sharing an exact DHash. Query it as `similarImages IS [NOT] EMPTY`.
- `shared` (notes) is a derived boolean backed by share-token presence. As a comparison it accepts only `= true` / `!= false` and their inverses; any other comparison operator, `IN` / `NOT IN`, or a non-boolean value, is an error. `shared IS EMPTY` and `shared IS NULL` mean not shared, and their `NOT` forms mean shared. As a `GROUP BY` key or an `ORDER BY` field it is `1` for a shared note and `0` otherwise. `COUNT(shared)` counts the shared notes only, and `COUNT(DISTINCT shared)` is `1` when at least one note is shared and `0` when none is, because the distinct tokens are never compared. `MIN` and `MAX` are rejected for `shared`. The share token itself is never compared or returned.

## Metadata Fields

`meta.<key>` reads dynamic metadata and accepts `=`, `!=`, `>`, `>=`, `<`, `<=`, `~`, `!~`, `BETWEEN`, `IN`, `IS NULL`, `IS NOT NULL`, and the PostgreSQL regex operators. A number in a list is compared as a number: `meta.rating IN (5)` also finds `5.0`.

```
type = resource AND meta.rating > 4
type = resource AND meta.license IS NULL
type = resource GROUP BY meta.camera_model LIMIT 10
```

A metadata date is text in ISO form (`2026-12-22`, `2026-12-22T15:00`). To compare it as a date, use a [date function or a relative date](#dates-on-metadata).

## Case Sensitivity and Escaping

All string comparisons and pattern matches are case-insensitive, so `name = "Report"` also matches `report` and `REPORT`.

Strings are double-quoted. `\"` is a literal quote and `\\` a literal backslash: `originalName = "C:\\Users\\me\\a.jpg"`.

In a `~` or `!~` pattern a backslash also makes the next character literal, so a literal `*`, `?` or backslash in a pattern is written `\\*`, `\\?` or `\\\\`: `name ~ "\\*"` contains a `*`, `name ~ "what\\?*"` starts with `what?`, and `originalName ~ "C:\\\\Users\\\\*"` starts with `C:\Users\`. A backslash at the end of a pattern is a literal backslash.

## Unknown Names

An exact name (`=`, `!=`, `IN`) of a tag, group, category, or note type that does not exist is not an error. The query runs, and its `warnings` say `No tag named "vacaton". Did you mean "vacation"?`. `POST /v1/mrql/validate` returns the same text in `hints`, with its position. `mr mrql` and `mr mrql run` print it on stderr as `Note: ...`; `mr mrql explain` and `mr mrql export` do not.

## Relation Counts

Compare how many related entities exist with `<relation>.count` and a comparison operator (`=`, `!=`, `>`, `>=`, `<`, `<=`) against a non-negative integer. Valid on `tags`, `groups`/`group`, `notes`, `resources`, and on groups `children`, `ownResources` and `ownNotes`; also valid as an `ORDER BY` key, as a `GROUP BY` key and as an aggregate argument (`GROUP BY tags.count COUNT()`, `AVG(tags.count)`). A row with no related entities counts as 0.

```
type = resource AND tags.count = 0
type = group AND ownResources.count >= 100 ORDER BY ownResources.count DESC
type = resource AND notes.count >= 1 ORDER BY tags.count DESC
```

`owner` and `parent` are single references and cannot be counted -- use `owner IS NULL` / `parent IS NULL` instead. `IN`, `IS EMPTY`, and `~` are not supported on `.count`.

## Dates

These apply to the datetime fields `created` and `updated`, and `startDate` and `endDate` on notes.

### Days, Months and Years

A date without a time is the whole period it names.

| Written | Names |
|---|---|
| `"2026-07-14"` | that day |
| `"2026-07"` | that month |
| `"2026"` | that year |
| `TODAY()` `YESTERDAY()` `TOMORROW()` | that day |
| `THIS_WEEK()` `LAST_WEEK()` `NEXT_WEEK()` | that week, Monday to Sunday |
| `THIS_MONTH()` `LAST_MONTH()` `NEXT_MONTH()` | that calendar month |
| `THIS_YEAR()` `LAST_YEAR()` `NEXT_YEAR()` | that calendar year |

| Comparison | Matches |
|---|---|
| `= P` | during P |
| `!= P` | outside P. A row without a date never matches |
| `>= P` | since the start of P |
| `< P` | before P |
| `<= P` | through the end of P |
| `> P` | after the end of P |
| `BETWEEN P AND Q` | from the start of P through the end of Q |
| `IN (P, Q)` | during any of them. `NOT IN` is outside all of them |

```
type = resource AND created = "2026-07"
type = resource AND created = LAST_WEEK()
type = note AND updated >= YESTERDAY()
type = note AND endDate BETWEEN TODAY() AND NEXT_WEEK()
type = resource AND created IN ("2024", "2026-07-14")
type = resource GROUP BY owner COUNT() HAVING MAX(created) <= "2026-06-30"
```

- `created > "2026-01-01"` starts on 2 January. Use `>=` to include 1 January.
- `created >= LAST_WEEK()` includes this week. `created = LAST_WEEK()` does not.
- A date that does not exist, such as `"2026-13"` or `"2026-02-30"`, is an error.
- Functions use the server's time zone and need their parentheses. All dates in one query read the clock once.
- A typed date begins and ends at midnight. For `created` and `updated`, SQLite uses midnight in the time zone each timestamp was stored in, and PostgreSQL uses midnight in the database session's time zone.
- `startDate` and `endDate` hold the clock time that was typed in the note form. They have no time zone. A typed date, `TODAY()`, `NOW()` and offsets such as `+7d` compare with that clock time, on both databases.
- `created = "2026-07-14T09:30:00"` matches exactly that second, without a fraction.

### Moments

| Written | Names |
|---|---|
| `-7d` `-2w` `-3m` `-1y` | that long ago |
| `+7d` `+2w` `+3m` `+1y` | that long from now |
| `NOW()` | now |
| `START_OF_DAY()` `START_OF_WEEK()` `START_OF_MONTH()` `START_OF_YEAR()` | the first instant of today, this week, month or year |
| `"2026-07-14T10:00"` | that date and time |
| `"2026-07-14T10:00+02:00"` | that date and time in the zone, `Z` for UTC. `startDate` and `endDate` ignore the zone |

On a datetime field these are moments. `created > -7d` is the last 7 times 24 hours, while `created >= LAST_WEEK()` starts on a Monday at midnight. Hours are not supported, and `m` is months. A month offset keeps the day of the month: one month after 31 January is 3 March (2 March in a leap year).

```
type = note AND endDate >= NOW() AND endDate <= +7d
type = resource AND created > -30d
```

### Dates on Metadata

`meta.<key>` holds text. Date functions and relative dates compare only with a value that is an ISO date, alone or followed by a time. A missing key, a number and any other text never match, also with `!=`.

| Written | Names |
|---|---|
| `TODAY()`, `LAST_WEEK()` and the other period functions | the same period as above |
| `+7d`, `-3m` and `START_OF_MONTH()` and the like | the whole day they fall on |
| `NOW()` | the current time for a value with a time. A value without a time is a whole day, so a task due today is not before `NOW()` |

```
type = note AND meta.due < NOW()
type = note AND meta.due BETWEEN TODAY() AND +7d
type = note AND meta.due = THIS_WEEK()
```

- `meta.due <= TODAY()` includes `2026-12-22T15:00` on that day. The typed string in `meta.due <= "2026-12-22"` is compared as plain text, and `2026-12-22T15:00` sorts after it.
- A stored time is compared as written. A zone suffix such as `Z` or `+02:00` is not converted.

## File Size Units

Accepted on `fileSize` comparisons (case-insensitive): `kb` = 1,024 bytes, `mb` = 1,048,576 bytes, `gb` = 1,073,741,824 bytes.

## CLI Invocation

```bash
# Positional query
mr mrql 'type = resource AND tags = "photo"'

# From a file
mr mrql -f query.mrql

# From stdin
echo 'tags = "photo"' | mr mrql -

# With paging
mr mrql --limit 10 --page 2 'type = note'

# Run a saved query by name or ID
mr mrql run "my-saved-query"
```

## SCOPE -- Filter to Group Subtree

```
type = "resource" SCOPE 42 ORDER BY created LIMIT 10
type = "note" SCOPE "My Project"
type = "resource" SCOPE 7 GROUP BY contentType COUNT()
```

- `SCOPE <id>` -- group with that ID plus all descendants.
- `SCOPE "name"` -- lookup by name (case-insensitive); errors listing all matches if multiple groups share the name.
- Resources / notes scope by `owner_id`; groups scope by `id`.
- Omit `SCOPE` or use `SCOPE 0` for unfiltered queries.

### `scope` as a condition

```
type = resource AND scope != "Trash"
type = note AND scope IN ("Work", "Home")
type = resource COUNT_IF(scope = "Work") COUNT()
```

- `scope = X` matches the rows `SCOPE X` returns. `scope != X` matches all others, including rows without an owner.
- Operators: `=`, `!=`, `IN`, `NOT IN`. Values: a group ID or name. `0` is refused.
- An unknown group is an error, for `!=` and `NOT IN` too.
- Allowed in list-page filters, in `COUNT_IF`/`PERCENT_IF`, without `type`, and together with the `SCOPE` clause. Not allowed in note app grants.
- A user confined to a group's subtree gets the same error for a group outside it as for a missing one. The `SCOPE` clause is ignored for such a user; a condition is not.

## GROUP BY -- Aggregated Mode

Aggregate functions present → flat rows of computed values.

```
type = resource GROUP BY contentType COUNT()
type = resource GROUP BY contentType COUNT() SUM(fileSize) AVG(fileSize)
type = resource GROUP BY contentType COUNT() ORDER BY count DESC
type = note GROUP BY owner, noteType COUNT()
type = resource AND fileSize > 10mb GROUP BY contentType MIN(fileSize) MAX(fileSize)
```

### Aggregate Functions

Names are case-insensitive. A *numeric* argument is a numeric field (`id`, `fileSize`, `width`, `height`, `category`, `noteType`), a `meta.<key>` or a `<relation>.count`.

| Function | Argument | Output key | Definition |
|---|---|---|---|
| `COUNT()` | none | `count` | Rows in the group |
| `COUNT(field)` | scalar field, `meta.<key>`, `<relation>.count` | `count_{field}` | Rows with a non-NULL value (meta: key present and not JSON `null`) |
| `COUNT(DISTINCT field)` | scalar field, `meta.<key>` | `count_distinct_{field}` | Distinct non-NULL values (meta: numbers compare as numbers, `"1"` differs from `1`, `true` counts, `null`, objects and arrays do not) |
| `SUM(field)`, `AVG(field)` | numeric | `sum_{field}`, `avg_{field}` | Sum, mean |
| `MIN(field)`, `MAX(field)` | numeric, datetime, `meta.<key>` | `min_{field}`, `max_{field}` | Smallest, largest |
| `MEDIAN(field)` | numeric | `median_{field}` | `PERCENTILE(field, 50)` |
| `PERCENTILE(field, p)` | numeric, `p` a number from 0 to 100 | `p{p}_{field}` | Linear interpolation between closest ranks (PostgreSQL `percentile_cont`). Sorted non-NULL values v[0..n-1], `rank = (n-1) * p / 100`: `v[floor] + (rank - floor) * (v[ceil] - v[floor])`. `90` and `90.0` give `p90_{field}`, `99.9` gives `p99_9_{field}` |
| `IQR(field)` | numeric | `iqr_{field}` | `PERCENTILE(field, 75) - PERCENTILE(field, 25)` |
| `STDDEV(field)`, `VARIANCE(field)` | numeric | `stddev_{field}`, `variance_{field}` | Sample statistics: divide by n - 1. NULL when n < 2 |
| `STDDEV_POP(field)`, `VARIANCE_POP(field)` | numeric | `stddev_pop_{field}`, `variance_pop_{field}` | Population statistics: divide by n. 0 for one value, NULL for none |
| `PERCENT()` | none | `percent` | Group rows × 100 / rows of all groups (counted before `HAVING` and `LIMIT`) |
| `PERCENT(field)` | numeric | `percent_{field}` | Group `SUM(field)` × 100 / `SUM(field)` of all groups |
| `COUNT_IF(condition)` | a filter expression | `count_if_{field}` | Rows in the group where the condition holds |
| `PERCENT_IF(condition)` | a filter expression | `percent_if_{field}` | `COUNT_IF` × 100 / rows **in the same group** (a within-group share) |

For `COUNT_IF` and `PERCENT_IF`, `{field}` is the first field the condition names. Output keys keep dots: `median_meta.rating`, `avg_tags.count`. Any key, derived or aliased, is at most 63 bytes. `MEDIAN`, `PERCENTILE`, `IQR`, `STDDEV` and `VARIANCE` take numbers only; use `MIN`/`MAX` for datetimes.

```
type = resource GROUP BY contentType COUNT() MEDIAN(fileSize) PERCENTILE(fileSize, 90) IQR(width)
type = resource GROUP BY contentType COUNT() PERCENT() PERCENT(fileSize) AS storage_share
type = resource GROUP BY contentType COUNT() PERCENT_IF(tags IS EMPTY) AS untagged_pct ORDER BY untagged_pct DESC
type = resource AVG(tags.count) STDDEV(meta.rating) COUNT(DISTINCT meta.camera)
```

#### Statistical definitions

- **Numeric meta rule.** `SUM`, `AVG`, `MEDIAN`, `PERCENTILE`, `IQR`, `STDDEV*`, `VARIANCE*`, `PERCENT(field)` and `BIN` read `meta.<key>` the same way on SQLite and PostgreSQL. A value is numeric if it is a JSON number or a JSON string that is a plain decimal (`"12"`, `"-3.25"`). JSON `true`/`false`, `null`, objects, arrays, a missing key and strings such as `"1e3"`, `"+5"`, `".5"`, `"abc"` are not numeric and are skipped. A magnitude of 1e300 or more is also skipped. `MIN`/`MAX` of a meta key do not use this rule.
- **NULLs.** Every aggregate skips NULL (and non-numeric) values, in `AVG`'s denominator, in percentile ranks and in n for the variance. A `<relation>.count` is never NULL; a row with no related rows counts as 0.
- **Empty sets.** `COUNT()`, `COUNT(field)`, `COUNT(DISTINCT field)` and `COUNT_IF` return 0. Every other aggregate returns NULL.
- **Alias key.** An aggregate may end with `AS name` to replace its output key everywhere (columns, `ORDER BY`, CSV, chart). Not allowed on `BIN` keys; not usable inside `HAVING` (repeat the aggregate there).
- **Duplicates.** Two aggregates with the same output key are an error (a repeated bare `COUNT()` or `SUM(x)` is still accepted). Output keys, including `GROUP BY` keys, are compared case-insensitively: `GROUP BY meta.Rating, meta.rating` is a duplicate, because SQLite treats column names case-insensitively.
- **SQLite cap.** On SQLite, `MEDIAN`, `PERCENTILE` and `IQR` fail for a group of more than 10,000,000 values; PostgreSQL has no such cap.
- **Junction keys.** With a relation key such as `tags`, rows are join rows, so `COUNT()`, `PERCENT()` and `COUNT_IF` count a resource once per tag; rows with no tag form a NULL group.
- **NULL ordering.** `BIN` keys, `.count` keys and every aggregate other than a bare `COUNT()`, `SUM(x)`, `AVG(x)`, `MIN(x)`, `MAX(x)` sort NULLs last on both databases; older keys keep each database's own placement.

Not supported: mode, skewness, kurtosis, correlation, arithmetic between aggregates, `COUNT(DISTINCT tags)`, percentiles of datetimes, automatic bin width and time-zone aware or hour/weekday buckets. See [MRQL Statistics](https://egeozcan.github.io/mahresources/features/mrql-statistics) for workarounds.

### Summary -- Aggregates Without GROUP BY

Aggregates directly after the filter (and `SCOPE`) return **one row** about the whole filtered set. An explicit `type =` is required.

```
type = resource AND contentType ~ "image/*" COUNT() AVG(fileSize) MEDIAN(fileSize) STDDEV(fileSize)
type = resource SCOPE 42 COUNT() SUM(fileSize)
type = resource COUNT() MEDIAN(fileSize) HAVING COUNT() >= 30
```

- `HAVING` keeps or drops the single row (the example above returns no row when fewer than 30 resources match). `ORDER BY` must name an aggregate key and has no visible effect. `LIMIT 0` or `OFFSET 1` removes the row. Request paging is ignored; only a `LIMIT`/`OFFSET` written in the query applies.
- The server's default `LIMIT` is never added (`default_limit_applied` is false), and `truncated` is never set.
- No row matching still returns one row: counts are 0, everything else NULL.

### HAVING -- Filter Aggregated Buckets

`HAVING` keeps only buckets (or the one summary row) whose aggregates match the condition. It requires at least one aggregate, in a `GROUP BY` or in a summary, and accepts aggregate comparisons combined with `AND` / `OR` / `NOT` and parentheses. The aggregate in `HAVING` does not need to appear in the aggregate list, and every aggregate above is allowed.

```
type = resource GROUP BY hash COUNT() HAVING COUNT() > 1 ORDER BY count DESC
type = resource GROUP BY tags COUNT() SUM(fileSize) HAVING SUM(fileSize) > 1gb AND COUNT() >= 10
type = note GROUP BY noteType COUNT() HAVING NOT (COUNT() < 5)
type = resource GROUP BY tags COUNT() HAVING MAX(created) < -1y
type = resource GROUP BY contentType COUNT() MEDIAN(fileSize) HAVING COUNT() >= 30
```

Plain fields are not allowed on the left side of `HAVING` conditions -- filter them in the expression before the aggregates.

Note: when `GROUP BY` includes a junction relation (e.g. `tags`), `COUNT()` counts join rows. Grouping by a single relation yields correct per-bucket entity counts; grouping by two relations simultaneously multiplies rows.

### Numeric Bins -- `BIN`

`BIN(field, width)` is a `GROUP BY` key (with or without aggregates). The key is the bin's lower bound `floor(value / width) * width`, bins are `[lo, lo + width)`, and the output key is `bin_{field}`.

```
type = resource GROUP BY BIN(fileSize, 5mb) COUNT()
type = resource GROUP BY BIN(width, 500) COUNT() AVG(height)
type = resource GROUP BY BIN(meta.rating, 0.5) COUNT()
type = resource GROUP BY tags.count COUNT()
```

- `field`: a numeric field, a `meta.<key>` (numeric rule above) or a `<relation>.count`. `width`: a positive number literal, never a `$param`. Size units (`kb`, `mb`, `gb`) are valid only on `fileSize`. The width has at most 9 decimal places and, multiplied by 10 to the power of its decimal places, must be below 2^53.
- NULL and non-numeric values form a NULL bin. Empty bins are not returned.
- A query whose first key is a `BIN` and that has no `ORDER BY` sorts by that key ascending, NULL bin last.

### Date Buckets

Group a datetime field (`created`, `updated`, and on notes `startDate`, `endDate`) by calendar period with a dotted suffix: `.day` (`YYYY-MM-DD`), `.week` (`YYYY-MM-DD`, Monday of the week), `.month` (`YYYY-MM`), `.year` (`YYYY`). Bucket labels sort chronologically. Buckets are calendar periods in **UTC** on both databases. Valid only in `GROUP BY` (both modes) and as its `ORDER BY` key. In the filter expression, compare the field with the period itself: `created = "2026-07"`.

```
type = note GROUP BY created.month COUNT() ORDER BY created.month ASC
type = resource GROUP BY updated.week COUNT()
type = resource GROUP BY created.year
```

### Aggregated Results: `columnInfo`, `truncated`, Chart

An aggregated response (grouped or summary) has `columns` (query order), `rows`, and:

- `columnInfo`: one entry per column with `name`, `role` (`key` or `aggregate`), `kind` (`category`, `date`, `bin`, `number`, `datetime`, `text`) and, where they apply, `field`, `period`, `binWidth`, `binDecimals`, `measure` (`count`, `percent`, `percent_if`, `value`), `unit` (`bytes`, `percent`), `label` (the condition behind a `COUNT_IF`/`PERCENT_IF`) and `labels` (ID to name for `noteType` and `category` keys).
- `truncated`: `true` only when `LIMIT` cut off at least one more row; omitted otherwise, and never set for a summary.

On `/mrql` the result gets a chart above the table: a time series for one date key, a histogram for one `BIN` key, horizontal bars (in result order) for any other single key, and no chart for a summary, for two or more keys, or for a key with no numeric aggregate. Arrow keys, Home, End and Escape work on the focused chart; the **Dark chart** button switches the card to a dark palette. Details are in [MRQL Statistics](https://egeozcan.github.io/mahresources/features/mrql-statistics).

`[mrql value="count"]` is the number of rows returned, not a column named `count`: for a summary it is 1. Name the column (`COUNT() AS n`) and read `value="n"`.

## GROUP BY -- Bucketed Mode

No aggregate functions → entities organized into named buckets. `LIMIT` applies per bucket.

```
type = resource GROUP BY contentType LIMIT 5
type = resource GROUP BY meta.camera_model LIMIT 10
type = note GROUP BY owner ORDER BY name ASC LIMIT 3
```

CLI paging flags for bucketed mode:

```bash
mr mrql --buckets 10 --page 2 'type = resource GROUP BY contentType LIMIT 5'
mr mrql --offset 20 'type = resource GROUP BY contentType LIMIT 5'
```

## Traversal

Access properties of related groups via dotted paths. Max depth: 8 parts.

```
type = resource AND owner.name = "Project Alpha"
type = resource AND owner.parent.name = "Acme Corp"
type = group AND parent.parent.name = "Root"
type = note AND owner.children.name ~ "Sprint*"
```

Valid leaf fields after traversal: group scalars (`name`, `description`, `category`, `url`, `id`, `guid`, `created`, `updated`), `tags`, and meta (`meta.<key>`). `parent`, `children` and `owner` are valid as a leaf only with `IS NULL` / `IS NOT NULL` (`owner.parent IS NULL`); comparing them is an error.

### Fields of Linked Items -- `notes.`, `groups.`, `resources.`

Filter by a field of the notes, groups or resources linked to a row: one link, then one field.

| Query about | Links you can start with |
|---|---|
| resources | `notes`, `groups` (alias `group`) |
| notes | `resources`, `groups` (alias `group`) |
| groups | `resources`, `notes` (related items), `ownResources`, `ownNotes` (items in the group) |

```
type = resource AND notes.noteType = "Meeting"           # files attached to a meeting note
type = note AND resources.contentType ~ "image/*"        # notes with a picture
type = resource AND groups.category = "Projects"
type = group AND ownNotes.tags = "todo"                  # groups holding a note tagged "todo"
type = group AND ownResources.meta.rating >= 4
```

- The field is a plain field of the linked item, `tags`, `category`/`noteType` (by name or ID) or `meta.<key>`, with its usual operators, including `IN`. `~` and `!~` do not work on a linked number or date, such as `notes.startDate`. `shared` is not available through a link.
- A condition is true when **at least one** linked item matches. A negated one (`!=`, `!~`, `NOT IN`) is true when **no** linked item matches, so a row without links matches it: `notes.noteType != "Meeting"` finds resources with no meeting note.
- **Two conditions may be met by two different linked items.** `notes.noteType = "Meeting" AND notes.tags = "urgent"` finds a resource attached to an ordinary meeting note and to an urgent shopping list. It does not ask for one note that is both.
- `BETWEEN` is one condition: `notes.startDate BETWEEN "2024" AND "2026"` asks for one note that starts in that range, and `NOT BETWEEN` for no such note. `children.`, `descendants.` and `ancestors.` work the same way.
- `notes.startDate IS NULL` is true when some linked note has no start date, or when there is no linked note. `IS NOT NULL` is true when some linked note has one. For "no linked items at all" use `notes IS EMPTY`.
- Only one step: `groups.owner.name` is an error. Tags have only a name, so write `tags = "x"`, not `tags.name = "x"`.
- Filter only. To sort or group, use the number of links: `ORDER BY notes.count DESC`.
- A user confined to a group's subtree matches only linked items they can see.

### Recursive Traversal -- `ancestors.` / `descendants.`

Walk the group hierarchy transitively at any depth (no need to know how many
`parent.` steps to write). Valid on every entity type.

```
type = group AND ancestors.name = "Archive"        # groups anywhere below "Archive"
type = group AND descendants.tags = "wip"           # groups with a WIP-tagged descendant
type = resource AND ancestors.meta.region = "eu"    # resources under an EU group (via owner)
```

- Base group: the group itself, or (for resources/notes) the `owner` group.
- **Strict** - excludes the base group. Combine with `owner`/`parent` to include
  it: `owner.name = "Archive" OR ancestors.name = "Archive"`.
- Leaf is exactly one group field: a scalar, `tags`, or `meta.<key>`. No further
  chaining.
- Negation is existential: `ancestors.category != 3` = *no ancestor has category
  3*. Not supported: `IN`, `IS EMPTY`/`IS NULL`, `ORDER BY`, `GROUP BY`.

### Similarity Search -- `SIMILAR TO`

Match resources perceptually similar to a target resource, from the
precomputed similarity pairs (the same data the resource page's similarity
sidebar reads). Resource entity only.

```
type = resource AND SIMILAR TO resource(1234)
type = resource AND SIMILAR TO resource(1234) WITHIN 2
type = resource AND SIMILAR TO resource(1234) ORDER BY distance ASC LIMIT 20
```

- Without `WITHIN`, the runtime `hash_similarity_threshold` setting applies
  (default 10); the `hash_ahash_threshold` secondary filter applies whenever set
  above 0 (its normal state), so results match the similarity sidebar. `WITHIN <d>` (0-11) overrides the
  primary distance; pairs are stored up to distance 11, so larger values are
  rejected.
- The target itself never matches. A nonexistent or unhashed target matches
  nothing.
- `ORDER BY distance` (ASC/DESC) sorts by the distance to the target and
  requires exactly one `SIMILAR TO` predicate. Rows without a stored pair
  (matched via other OR branches) sort last.

## Text Search

`TEXT ~` finds the words of its text in the name and description, and for resources also in the original file name:

```
type = note AND TEXT ~ "kubernetes migration"
type = resource AND TEXT ~ "report.pdf"
type = resource AND TEXT ~ "photogr* 2024"
```

- Every word must occur, in any order. Case does not matter.
- A word matches a whole word. A `*` at the end of a word matches every word that starts with it: `"photogr*"` finds "photograph" and "photography". It needs at least two letters or digits before it; `"a*"` is the word "a". Anywhere else a `*` is ignored.
- `AND`, `OR`, `NOT` and `NEAR` inside the text are ordinary words. There is no phrase or fuzzy syntax.
- Letters and digits of every script count. Other characters, such as punctuation and emoji, only separate words. On SQLite the parts of `"covid-19"` or `"IMG_001"` must stand next to each other.
- Text without spaces, as in Chinese or Japanese, is one word: `"東京*"` finds "東京タワー" and `"東京"` does not.
- A text without a letter or digit (`"!!!"`, `"*"`) matches nothing. An empty text (`""`) is no condition: a query built around an empty search box then lists everything instead of nothing.

The databases differ in how they compare words:

- SQLite ignores accents: `"uber"` finds "über".
- PostgreSQL compares accents, but matches English word forms: `"invoices"` finds "invoice". It ignores common English words such as "the".
- PostgreSQL reads a file name with its extension as one word. `"IMG_001"` does not find "IMG_001.jpg" there, `"IMG_001*"` does.

Without the full-text index (`-skip-fts`), `TEXT ~` looks for each word anywhere in the name or description, also inside a longer word. SQLite then folds the case of ASCII letters only.

## Cross-Entity Queries

Omitting `type =` queries resources, notes, and groups at once.

```
name ~ "budget*"
tags = "urgent" LIMIT 30
TEXT ~ "quarterly review"
```

- Only the fields common to all three types are allowed: `id`, `name`, `description`, `created`, `updated`, `tags`, `guid`, `meta.<key>`, `TEXT`.
- `ORDER BY` accepts these fields too, except `tags` and `TEXT`. Equal values are ordered by type, then by ID.
- `GROUP BY`, aggregates and summaries are rejected (they need an explicit `type =`).
- Results are grouped by entity type in the response: resources, then notes, then groups.

## Ordering Keys

Besides plain fields, `ORDER BY` accepts these context-sensitive keys:

```
type = resource AND tags IS EMPTY ORDER BY RANDOM() LIMIT 20
type = note AND TEXT ~ "kubernetes migration" ORDER BY RANK LIMIT 10
```

- `RANDOM()` -- random order (or a random sample with `LIMIT`). Takes no
  `ASC`/`DESC`. Not allowed with `GROUP BY`. `LIMIT`/`OFFSET` re-roll the order
  on each request, so paging a random order can repeat rows -- that is the
  expected "give me N random items" behavior.
- `RANK` -- full-text relevance; most relevant first (no direction needed;
  `RANK DESC` reverses to least-relevant first). Requires exactly one `TEXT ~`
  predicate, a single entity type, and no `GROUP BY`. Errors if the server was
  started with full-text search disabled (`-skip-fts`). On SQLite, a user confined to a
  group's subtree gets matches first, highest ID first for ascending `RANK`,
  instead, because SQLite's relevance score depends on documents that user
  cannot see.

## Parameters -- `$name`

Placeholders in value positions only (comparison RHS, `IN (...)` items, `HAVING` RHS). Not in field names, `LIMIT`/`OFFSET`, `SCOPE`, `WITHIN`, `GROUP BY` keys, a `BIN` width or a `PERCENTILE` percentage. `$name` inside a quoted string is literal.

```
type = "resource" AND tags = $tag AND created > $since
type = "resource" GROUP BY contentType COUNT() HAVING COUNT() > $min
```

- Binding is value-level (bind placeholders), never string interpolation -- injection-safe.
- A supplied string coerces like a typed literal (`-7d`, `+7d`, `10mb`, `TODAY()`, quoted-string unwraps); otherwise a plain string. `-7d` and `TODAY()` stay text next to a text field such as `name` or `tags`. Force a string with quotes: `--param n='"42"'`.
- Every placeholder must be supplied (missing → 400); unknown params rejected. Case-sensitive.

```bash
mr mrql 'type = resource AND created > $since' --param since=-7d
mr mrql run monthly --param month=2026-07
```

API: a `params` object in the JSON body, or `param.<name>=value` query parameters. Both are accepted on `POST /v1/mrql`, `/v1/mrql/explain`, `/v1/mrql/export` and `/v1/mrql/saved/run`; query parameters win on collision. Shortcodes: `param-<name>` attrs. `POST /v1/mrql/validate` returns a `params` array; saved-query responses carry a derived `params` array.

## EXPLAIN

`POST /v1/mrql/explain` / `mr mrql explain` -- return the SQL a query would run, without executing it. Honours default `LIMIT`, `SCOPE`, and RBAC forced scope. One statement for flat/aggregated; three (resources/notes/groups) for cross-entity; bucketed shows the key-discovery query plus a fan-out note.

```bash
mr mrql explain 'type = resource AND fileSize > 1mb'
mr mrql explain --saved my-report --param since=-7d --json
```

Web: **Explain** button / `Mod-Shift-Enter`.

## Export

`GET|POST /v1/mrql/export` / `mr mrql export` -- stream results as `format=csv` (default) or `format=json`. Same inputs as execution.

- CSV aggregated (and summaries): group keys + aggregate output keys (aliases when given); a NULL is an empty cell. Flat: fixed scalar columns per entity (`meta` as JSON string); single entity type only. Bucketed: bucket-key columns + flat item columns.
- JSON: the exact `/v1/mrql` body.

When no explicit `LIMIT` was given, the applied default is reported in the `X-MRQL-Default-Limit-Applied` response header, on CSV and JSON alike.

```bash
mr mrql export 'type = resource' --format csv -o out.csv
mr mrql export --saved my-report --format json
```

## Rendering

The `--render` CLI flag (and `render=1` query parameter on `POST /v1/mrql`) requests server-side template rendering via `CustomMRQLResult` templates defined on Category, Resource Category, or Note Type. Matching entities include a `renderedHTML` field in the response.

```bash
mr mrql --render 'type = resource AND tags = "photo"'
```

Entities without a `CustomMRQLResult` template omit `renderedHTML`.

## List-Page Filter Bar

The `/resources`, `/notes`, and `/groups` pages (and their JSON list endpoints) accept a bare filter expression that ANDs with the page's sidebar filters, sort, and pagination. The entity type is implied.

```
tags = "vacation" AND created > -30d
notes IS EMPTY AND fileSize > 10mb
descendants.category = "Archive"
```

- Filter grammar only. No `LIMIT`, `OFFSET`, `GROUP BY`, aggregates, `SCOPE` clause, `$name` params, or `type`. `SIMILAR TO resource(N)` and `scope = "Group"` conditions are allowed. The web bar additionally accepts a trailing `ORDER BY` and applies it as the list's sort; `ORDER BY` is rejected on `mrql=` and `--mrql`.
- Web: type in the bar above the list; submitting sets `?mrql=<expr>`. An invalid expression fails closed (error banner, zero results). The **Edit in MRQL editor** link opens `/mrql?q=type = <entity> AND (<expr>)`.
- API: `mrql=<expr>` on `GET /v1/resources`, `/v1/notes`, `/v1/groups`. Invalid returns HTTP 400 with a positioned error. A filter stopped by the MRQL query timeout returns HTTP 504.
- CLI: `--mrql "<expr>"` on `mr resources list`, `mr notes list`, `mr groups list`.

```bash
mr resources list --mrql 'tags = "vacation" AND created > -30d'
```

## MRQL in Global Search

`Ctrl/Cmd+K` recognizes MRQL:

- A valid MRQL query pins a **Run MRQL query** row above the results; selecting it opens `/mrql?q=<query>` and runs it. Shown only when the query validates.
- Saved MRQL queries are findable by name or description; selecting one opens `/mrql?saved=<id>` in the editor (a parameterized query focuses its first empty parameter input instead of running).

## See Also

- [MRQL Query Language](https://egeozcan.github.io/mahresources/features/mrql) -- conceptual overview with worked examples
- [Saved Queries (SQL)](https://egeozcan.github.io/mahresources/features/saved-queries) -- the raw-SQL query runner, separate from MRQL saved queries
- [MRQL Statistics](https://egeozcan.github.io/mahresources/features/mrql-statistics) -- definitions, chart and API details for the statistics aggregates
- CLI: [`mr mrql`](https://egeozcan.github.io/mahresources/cli/mrql), [`mr mrql run`](https://egeozcan.github.io/mahresources/cli/mrql/run), [`mr mrql explain`](https://egeozcan.github.io/mahresources/cli/mrql/explain), [`mr mrql export`](https://egeozcan.github.io/mahresources/cli/mrql/export), [`mr mrql list`](https://egeozcan.github.io/mahresources/cli/mrql/list)

## CLI Reference

Generated from the `mr` command tree, so it tracks the binary rather than this page.

### Global flags

Accepted by every command below.

| Flag | Type | Default | Description |
|---|---|---|---|
| `--json` | bool |  | Output raw JSON |
| `--no-header` | bool |  | Omit table headers |
| `--page` | int | `1` | Page number for list commands (default page size: 50) |
| `--quiet` | bool |  | Only output IDs |
| `--server` | string | `http://localhost:8181` | mahresources server URL (env: MAHRESOURCES_URL) |

### `mr mrql [query]`

Execute and manage MRQL queries.

| Flag | Type | Default | Description |
|---|---|---|---|
| `--buckets` | int | `0` | Groups per page for bucketed GROUP BY queries |
| `--file` | string |  | Read query from file |
| `--limit` | int | `0` | Items per bucket for GROUP BY, or total items for regular queries |
| `--offset` | int | `0` | Bucket offset for cursor-based GROUP BY pagination |
| `--param` | stringArray |  | Bind a query parameter placeholder, repeatable: --param name=value |
| `--render` | bool |  | Request server-side template rendering via CustomMRQLResult |

### `mr mrql save <name> <query>`

Save a MRQL query.

Output: Created saved MRQL query object with id (uint), name (string), query (string), description (string), createdAt, updatedAt.

| Flag | Type | Default | Description |
|---|---|---|---|
| `--description` | string |  | Description for the saved query |

### `mr mrql list`

List saved MRQL queries.

Output: Array of saved MRQL query objects with id, name, query, description, params, createdAt, updatedAt.

No command-specific flags.

### `mr mrql run <name-or-id>`

Run a saved MRQL query by name or ID.

Output: MRQL result object with entityType (string) and resources/notes/groups arrays, or a grouped result with mode + rows/groups for GROUP BY queries.

| Flag | Type | Default | Description |
|---|---|---|---|
| `--buckets` | int | `0` | Groups per page for bucketed GROUP BY queries |
| `--limit` | int | `0` | Items per bucket for GROUP BY, or total items for regular queries |
| `--offset` | int | `0` | Bucket offset for cursor-based GROUP BY pagination |
| `--param` | stringArray |  | Bind a query parameter placeholder, repeatable: --param name=value |
| `--render` | bool |  | Request server-side template rendering via CustomMRQLResult |

### `mr mrql explain [query]`

Show the SQL an MRQL query would run, without executing it.

Output: Human-readable label headers plus interpolated SQL, or with --json the raw explain response {entityType, queryFingerprint, executionShape, statements[], warnings, default_limit_applied, applied_limit}.

| Flag | Type | Default | Description |
|---|---|---|---|
| `--file` | string |  | Read query from file |
| `--param` | stringArray |  | Bind a query parameter placeholder, repeatable: --param name=value |
| `--saved` | string |  | Explain a saved query by name or ID instead of an inline query |

### `mr mrql export [query]`

Export MRQL query results as CSV or JSON.

Output: Raw CSV or JSON stream written to stdout (or --output file); not a table.

| Flag | Type | Default | Description |
|---|---|---|---|
| `--buckets` | int | `0` | Groups per page for bucketed GROUP BY queries |
| `--file` | string |  | Read query from file |
| `--format` | string | `csv` | Export format: csv or json |
| `--limit` | int | `0` | Items per bucket for GROUP BY, or total items for regular queries |
| `--offset` | int | `0` | Bucket offset for cursor-based GROUP BY pagination |
| `--output` | string |  | Write to a file instead of stdout |
| `--param` | stringArray |  | Bind a query parameter placeholder, repeatable: --param name=value |
| `--saved` | string |  | Export a saved query by name or ID instead of an inline query |

### `mr mrql delete <id>`

Delete a saved MRQL query by ID.

Output: Object with id (uint) of the deleted saved MRQL query.

No command-specific flags.

### `mr search <query>`

Search across all entities.

Output: Search response {query (string), total (int), totalCapped (bool, present when total is a floor), results (array of {id, type, name, score, description, url, extra})}.

| Flag | Type | Default | Description |
|---|---|---|---|
| `--limit` | int | `20` | Maximum number of results |
| `--types` | string |  | Comma-separated entity types to search (e.g. resource,note) |
