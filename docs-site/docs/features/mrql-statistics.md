---
sidebar_position: 22
title: MRQL Statistics
description: Summaries, percentiles, spread, shares, histograms and charts in MRQL
---

# MRQL Statistics

MRQL can answer statistical questions about your library: how big the typical file is, how spread out widths are, what share of resources has no tag, how file sizes are distributed. This page covers what the language computes, exactly how each number is defined, and how the `/mrql` page charts the result. For the full syntax see the [MRQL Reference](./mrql-reference.md); for the rest of the language see [MRQL Query Language](./mrql.md).

The pieces:

- A **summary** is a query with aggregates and no `GROUP BY`. It returns one row about the whole filtered set.
- **Aggregate functions** compute counts, sums, averages, medians, percentiles, spread and shares. They work in a summary and in a `GROUP BY`.
- `AS` names an aggregate's output column.
- `BIN(field, width)` is a `GROUP BY` key that makes a histogram.
- `<relation>.count` (for example `tags.count`) works as an aggregate argument and as a `GROUP BY` key.
- Grouped results with one key and a numeric aggregate can be charted on `/mrql` or in a template with [`[chart]`](./shortcodes.md#chart----interactive-charts). The API describes every column in `columnInfo`.

## Summaries

Write the aggregates directly after the filter (and the optional `SCOPE`):

```
type = resource AND contentType ~ "image/*" COUNT() AVG(fileSize) MEDIAN(fileSize) STDDEV(fileSize)
type = resource SCOPE "Holiday 2024" COUNT() SUM(fileSize)
type = note COUNT() MIN(created) MAX(created)
```

The order is: filter, `SCOPE`, aggregates, `HAVING`, `ORDER BY`, `LIMIT`, `OFFSET`. An aggregate written after `HAVING`, `ORDER BY` or `LIMIT` is a parse error.

A summary is aggregated mode with one implicit group, so everything an aggregated `GROUP BY` accepts works the same way:

- It needs an explicit entity type (`type = resource`). A bare `COUNT()` is rejected with "a summary needs an explicit entity type".
- It returns exactly one row and no key columns. The row exists even when no entity matches (see [Empty sets](#empty-sets-and-single-values)).
- `HAVING` keeps or drops that one row. `type = resource COUNT() MEDIAN(fileSize) HAVING COUNT() >= 30` returns no row when fewer than 30 resources match, which is a way to report a statistic only when the sample is large enough.
- `ORDER BY` must name an aggregate's output key, as in grouped mode. With one row it changes nothing.
- `LIMIT 0` or `OFFSET 1` (or more) removes the row. The limit and offset a summary honours are the ones written in its text. Request paging (`page`, `limit`, `--page`, `--limit`) is ignored for a summary.
- The server's default `LIMIT` is never added to a summary: `default_limit_applied` is `false` and the default-limit banner does not show.
- It never sets `truncated` (see [columnInfo and truncated](#columninfo-and-truncated)).
- It runs the same way from a saved query (`mr mrql run`, `/v1/mrql/saved/run`), from `mr mrql export`, and in `[mrql]` shortcodes.

The list-page filter bar, the `--mrql` flag and other places that accept only a filter reject aggregates, with a message that says aggregates and summaries run on the MRQL page.

## Aggregate functions

An argument is a **numeric field** (`id`, `fileSize`, `width`, `height`, and the numeric foreign keys `category` and `noteType`), a `meta.<key>`, or a `<relation>.count`. Function names are case-insensitive.

| Function | Argument | Output key | What it computes |
|---|---|---|---|
| `COUNT()` | none | `count` | Rows in the group |
| `COUNT(field)` | scalar field, `meta.<key>`, `<relation>.count` | `count_{field}` | Rows where the value is not NULL. For a meta key: the key is present and not JSON `null` |
| `COUNT(DISTINCT field)` | scalar field, `meta.<key>` | `count_distinct_{field}` | Distinct non-NULL values (see [Distinct values of a meta key](#distinct-values-of-a-meta-key)) |
| `SUM(field)` | numeric | `sum_{field}` | Sum |
| `AVG(field)` | numeric | `avg_{field}` | Mean |
| `MIN(field)`, `MAX(field)` | numeric, datetime, `meta.<key>` | `min_{field}`, `max_{field}` | Smallest, largest |
| `MEDIAN(field)` | numeric | `median_{field}` | The 50th percentile |
| `PERCENTILE(field, p)` | numeric | `p{p}_{field}` | The `p`th percentile, `p` from 0 to 100 |
| `IQR(field)` | numeric | `iqr_{field}` | Interquartile range, the 75th minus the 25th percentile |
| `STDDEV(field)` | numeric | `stddev_{field}` | Sample standard deviation |
| `STDDEV_POP(field)` | numeric | `stddev_pop_{field}` | Population standard deviation |
| `VARIANCE(field)` | numeric | `variance_{field}` | Sample variance |
| `VARIANCE_POP(field)` | numeric | `variance_pop_{field}` | Population variance |
| `PERCENT()` | none | `percent` | The group's rows as a percentage of all rows in the result |
| `PERCENT(field)` | numeric | `percent_{field}` | The group's sum of `field` as a percentage of the total sum |
| `COUNT_IF(condition)` | a filter expression | `count_if_{field}` | Rows in the group for which the condition holds |
| `PERCENT_IF(condition)` | a filter expression | `percent_if_{field}` | The share of the group's rows for which the condition holds |

The `{field}` in an output key is the field as written, dots included: `median_meta.rating`, `avg_tags.count`, `p90_fileSize`. For `COUNT_IF` and `PERCENT_IF`, `{field}` is the first field the condition names, in source order (`COUNT_IF(tags IS EMPTY)` has the key `count_if_tags`; `COUNT_IF(meta.rating >= 4)` has `count_if_meta.rating`).

`PERCENTILE`'s `p` is a plain number literal (size units are rejected). It is written into the key with `.` replaced by `_`: `PERCENTILE(width, 90)` and `PERCENTILE(width, 90.0)` both give `p90_width`, and `PERCENTILE(width, 99.9)` gives `p99_9_width`. `p` cannot be a `$param`, because it becomes part of the output key. A report that needs several percentiles lists several `PERCENTILE` calls.

`MEDIAN`, `PERCENTILE`, `IQR`, `STDDEV`, `VARIANCE` and their `_POP` forms take numbers only. For a datetime field use `MIN` and `MAX`; the validation error says so.

`MIN` and `MAX` of a `meta.<key>` are unchanged by this feature and do not use the [numeric rule](#which-meta-values-count-as-numbers).

### Names for output columns: `AS`

Any aggregate can be followed by `AS name`, written directly after its closing parenthesis:

```
type = resource GROUP BY contentType COUNT() AS n PERCENTILE(fileSize, 90) AS p90 ORDER BY n DESC
type = resource GROUP BY contentType COUNT() PERCENT_IF(tags IS EMPTY) AS untagged_pct ORDER BY untagged_pct DESC
```

The alias replaces the derived key everywhere: the `columns` list, `columnInfo`, the row keys, `ORDER BY`, the CSV header and the chart's axis title. Rules:

- The alias is an identifier (letters, digits, `_`, starting with a letter or `_`).
- It cannot repeat another output column, including a `GROUP BY` key.
- `AS` is recognised only right after an aggregate. A field named `as` (`meta.as`) still works.
- `BIN` keys cannot take `AS`; they are named `bin_{field}`.
- `HAVING` cannot use an alias. Write the aggregate again: `HAVING COUNT() > 5`.
- Any output key, derived or aliased, must be at most 63 bytes. PostgreSQL would cut a longer one and could merge it with another column, so a longer key is a validation error that suggests `AS`.

Two aggregates that would produce the same key are a validation error naming the key. Repeating a bare `COUNT()` or a bare `SUM(x)` was always accepted and stays accepted. `COUNT_IF` and `PERCENT_IF` need `AS` when two of them name the same first field (`COUNT_IF(tags = "a")` and `COUNT_IF(tags = "b")`) or when the condition names no field.

## Shares: `PERCENT`, `PERCENT_IF`, `COUNT_IF`

Each form has a different denominator.

| Form | Numerator | Denominator |
|---|---|---|
| `PERCENT()` | Rows in the group | Rows across all groups of the query, counted before `HAVING` and `LIMIT` |
| `PERCENT(field)` | `SUM(field)` of the group | `SUM(field)` across all groups, counted before `HAVING` and `LIMIT` |
| `PERCENT_IF(condition)` | Rows of the group for which the condition holds | Rows in the same group |
| `COUNT_IF(condition)` | Rows of the group for which the condition holds | no division; a count |

`PERCENT()` answers "what share of the whole set is this group", so across all groups it adds up to 100. `PERCENT_IF` answers "within this group, what share meets the condition", so each group is its own 100:

```
type = resource GROUP BY contentType COUNT() PERCENT() ORDER BY count DESC
type = resource GROUP BY contentType COUNT() PERCENT(fileSize) AS storage_share ORDER BY storage_share DESC
type = resource GROUP BY contentType COUNT() PERCENT_IF(tags IS EMPTY) AS untagged_pct ORDER BY untagged_pct DESC
type = resource GROUP BY created.year COUNT() PERCENT_IF(contentType = "image/png") AS png_pct ORDER BY created.year
```

The first is each content type's share of all resources. The third is, per content type, the percentage of its resources that have no tag. The fourth is the share of PNGs within each year, which is a within-group share: a group's own `PERCENT_IF` denominator is the year's row count.

Details:

- `PERCENT` shares are computed against the whole filtered set, not against the groups that survive `HAVING` or `LIMIT`. In `GROUP BY contentType COUNT() PERCENT() HAVING COUNT() >= 30`, a group's share does not change when other groups are hidden, so the shares of the groups that remain add up to less than 100.
- In a summary there is one group, so `PERCENT()` is 100 when at least one row matches.
- `PERCENT` is NULL when the denominator is 0 or NULL (no rows, or a sum of 0). `PERCENT_IF` is NULL when the group has no rows, which can only happen for a summary of an empty set.
- The denominator of `PERCENT` uses the same filter, `SCOPE` and joins as the main query, so for a user confined to a group subtree it only sees that subtree.
- With a relation key such as `tags`, rows are join rows: a resource with three tags counts in three groups, so `GROUP BY tags COUNT() PERCENT()` is the share of tag assignments, not of resources. Resources with no tag form one group whose `tags` key is NULL.
- The condition of `COUNT_IF` and `PERCENT_IF` is an ordinary filter expression for the entity (anything valid after `type = resource AND`), including traversal, `.count` comparisons and `$params`. It cannot contain a `type` test; the entity comes from the query.
- A `HAVING` on `COUNT_IF` or `PERCENT_IF` builds its own condition, so the aggregate does not have to appear in the select list: `HAVING PERCENT_IF(tags IS EMPTY) > 50`.

## How the numbers are defined

### Sample and population statistics

`STDDEV` and `VARIANCE` are **sample** statistics: the sum of squared deviations from the mean divided by n - 1, where n is the number of non-NULL values. `STDDEV_POP` and `VARIANCE_POP` divide by n. The standard deviation is the square root of the variance.

| Non-NULL values (n) | `STDDEV`, `VARIANCE` | `STDDEV_POP`, `VARIANCE_POP` |
|---|---|---|
| 0 | NULL | NULL |
| 1 | NULL | 0 |
| 2 or more | divided by n - 1 | divided by n |

Use the sample forms when the rows are a sample of something larger, and the `_POP` forms when the rows are all there is (for example, every resource in the library). A variance too large for a double-precision number is NULL.

MRQL has no coefficient of variation or similar ratio between aggregates. Select `STDDEV` and `AVG` and divide them yourself.

### Percentiles, median and IQR

`PERCENTILE(field, p)` uses linear interpolation between the closest ranks, the same method as PostgreSQL's `percentile_cont`, Excel's `PERCENTILE.INC` and Hyndman and Fan's type 7. Take the n non-NULL values in ascending order, v[0] to v[n-1]. With `rank = (n - 1) * p / 100`, `lo = floor(rank)` and `hi = ceil(rank)`:

```
result = v[lo] + (rank - lo) * (v[hi] - v[lo])
```

So `p = 0` is the minimum, `p = 100` the maximum, and a percentile that falls between two values is interpolated, not snapped to one of them: the median of 1, 2, 3, 4 is 2.5. A group with no non-NULL values returns NULL.

`MEDIAN(field)` is exactly `PERCENTILE(field, 50)`, and `IQR(field)` is `PERCENTILE(field, 75) - PERCENTILE(field, 25)`, both by this method. Because the result is interpolated, a median of integers can be fractional.

SQLite has no percentile function, so MRQL registers one on every connection. It keeps the group's values in memory, which is why a single group is limited to 10,000,000 values on SQLite. A group with more fails with "MEDIAN/PERCENTILE/IQR on more than 10,000,000 values in one group; narrow the filter or group finer". PostgreSQL computes the percentile itself and MRQL adds no cap there. `STDDEV` and `VARIANCE` use constant memory and have no cap.

### Which meta values count as numbers

Every numeric aggregate reads a `meta.<key>` through one rule, the same on SQLite and PostgreSQL. That covers `SUM`, `AVG`, `MEDIAN`, `PERCENTILE`, `IQR`, `STDDEV*`, `VARIANCE*`, `PERCENT(field)` and `BIN` on a meta key.

A value is numeric when it is:

- a JSON number (`3`, `2.5`, `-3`, `1.5e3`), or
- a JSON string whose whole text is a plain decimal: an optional leading `-`, digits, and optionally one `.` followed by digits (`"12"`, `"-3.25"`, `"00012"`).

Everything else is not numeric, so it is skipped like a NULL: JSON `true` and `false`, JSON `null`, objects, arrays, a missing key, and strings such as `"12abc"`, `"1e3"`, `"+5"`, `".5"`, `"5."`, `" 5"`, `"abc"` and `""`. A numeric value with a magnitude of 1e300 or more is also treated as not numeric, so it can never overflow a double-precision calculation.

Skipped values are not counted anywhere: not in the denominator of `AVG`, not in the percentile's ranks, not in n for the variance. `SUM` and `AVG` on a meta key used to differ between the databases: SQLite counted `"abc"` as 0, `true` as 1 and `"1e3"` as 1000. SQLite now follows the rule above, as PostgreSQL always did.

Numeric columns (`fileSize`, `width`, `height`) skip NULL rows, such as a resource with no known `width`. A `<relation>.count` is never NULL: a resource with no tags has `tags.count` 0, and it is part of the average.

### Distinct values of a meta key

`COUNT(DISTINCT meta.<key>)` compares values within their JSON type and adds the counts:

- Numbers compare as numbers: `1`, `1.0`, `1e3` and `1000` are two distinct values, not four.
- The string `"1"` and the number `1` are distinct.
- `true` and `false` are each counted once.
- JSON `null`, objects, arrays and a missing key are not counted, and neither is a number of magnitude 1e300 or more.

`COUNT(DISTINCT field)` on a scalar field counts distinct non-NULL values. It does not take a relation or a `.count`; to count distinct tags in use, group by `tags` and count the groups.

### Empty sets and single values

When no row matches (or a group has no non-NULL values):

- `COUNT()`, `COUNT(field)`, `COUNT(DISTINCT field)` and `COUNT_IF` return 0.
- `SUM`, `AVG`, `MIN`, `MAX`, `MEDIAN`, `PERCENTILE`, `IQR`, the standard deviations and variances, `PERCENT` and `PERCENT_IF` return NULL.

A NULL shows as `(null)` in the `/mrql` table and in `mr mrql run`, as an empty cell in CSV exports and `[mrql]` tables, and as `null` in JSON.

### Date buckets are UTC

`created.day`, `.week`, `.month` and `.year` (and the same for `updated`, `startDate` and `endDate`) bucket by calendar period in UTC on both databases. A resource created at 2024-12-31 23:30 in a UTC-2 time zone is 2025-01-01 01:30 UTC and counts in 2025. A week starts on Monday and is labelled with that Monday's date. MRQL has no time-zone setting, so there are no hour-of-day or weekday buckets.

### Ordering and NULLs

`BIN` keys, `<relation>.count` keys and every aggregate other than a plain `COUNT()`, `SUM(x)`, `AVG(x)`, `MIN(x)` or `MAX(x)` (one with an `AS` alias, or over a `<relation>.count`, is not plain) sort NULLs last in both directions, on both databases. Older keys and aggregates keep each database's own NULL placement (SQLite puts NULLs first when ascending, PostgreSQL last).

## Histograms: `BIN`

`BIN(field, width)` is a `GROUP BY` key. Each row falls into the bin `[lo, lo + width)`, where `lo = floor(value / width) * width`, and the key is `lo`, the bin's lower bound.

```
type = resource GROUP BY BIN(fileSize, 5mb) COUNT()
type = resource AND contentType ~ "image/*" GROUP BY BIN(width, 200) COUNT() AVG(height)
type = resource GROUP BY BIN(meta.rating, 0.5) COUNT()
type = resource GROUP BY BIN(tags.count, 5) COUNT()
```

- The key is named `bin_{field}` (`bin_fileSize`, `bin_meta.rating`, `bin_tags.count`). Use it in `ORDER BY`.
- `field` is a numeric field, a `meta.<key>` or a `<relation>.count`. A datetime field is rejected; use the date buckets.
- `width` is a positive number literal. It cannot be a `$param`, because the output key and the chart's bin labels depend on it. `fileSize` accepts the size units `kb`, `mb` and `gb` (`5mb` is 5,242,880 bytes); other fields reject units.
- The width has at most 9 decimal places, and the width times 10 to the power of its decimal places must stay below 2^53 (9,007,199,254,740,992). `BIN(meta.x, 0.000000001)` is the smallest width; `BIN(fileSize, 9007199254740992)` and `BIN(x, 0.0000000001)` are validation errors.
- A row whose value is NULL, or a meta value that is not [numeric](#which-meta-values-count-as-numbers), falls in the NULL bin. So does a value more than about 9e15 bins away from zero.
- With no `ORDER BY`, a query whose first key is a `BIN` sorts by that key ascending (NULL bin last), so the default `LIMIT` keeps the lowest bins.
- Integer fields with a whole-number width give whole-number keys. Meta keys and fractional widths are computed on a scaled value that is rounded to 6 decimals first, so a value on a boundary lands in the upper bin (`0.3` with width `0.1` is in `[0.3, 0.4)`). Bins are exact for values with at most 6 more decimal places than the width has.
- Bins with no rows are not returned. The chart fills them in as zero where that is correct (see [The chart](#the-chart)).
- `GROUP BY BIN(...)` with no aggregates is a bucketed query (entities organised by bin), like any `GROUP BY` without aggregates.

Choosing a width: run a summary first (`type = resource COUNT() MIN(fileSize) MAX(fileSize)`), divide the range by 10 to 30, and round to a number such as 1, 2, 5 or 10 times a power of ten. Too few bins hide the shape; too many make every bin small and noisy.

`GROUP BY tags.count COUNT()` (no `BIN`) is the exact distribution: one group per distinct count.

## Counting related rows

`<relation>.count` is the number of related rows: `tags.count`, `groups.count`, `notes.count`, `resources.count` and, on groups, `children.count`, `ownResources.count` and `ownNotes.count`. It already worked in filters and `ORDER BY`; it is also an aggregate argument and a `GROUP BY` key:

```
type = resource AVG(tags.count)
type = resource GROUP BY tags.count COUNT() ORDER BY tags.count
type = group GROUP BY category COUNT() MEDIAN(children.count)
```

A row with no related rows has count 0 and is included, so `AVG(tags.count)` is the average over all resources, tagged or not. The output keys keep the dot: `avg_tags.count`, `median_children.count`. `COUNT(DISTINCT tags.count)` is not supported.

## HAVING, ORDER BY and LIMIT

`HAVING` filters groups (or the one summary row) by aggregate conditions. It needs at least one aggregate in the query, in a `GROUP BY` or in a summary, and accepts every aggregate here on its left side, combined with `AND`, `OR`, `NOT` and parentheses. The aggregate does not have to be in the select list, and the right side can be a `$param`. Plain fields are not allowed on the left; filter them in the expression before the aggregates.

```
type = resource GROUP BY contentType COUNT() MEDIAN(fileSize) HAVING COUNT() >= 30 ORDER BY median_fileSize DESC
type = resource GROUP BY created.year COUNT() HAVING PERCENT_IF(tags IS EMPTY) > 50
type = group GROUP BY category COUNT() MEDIAN(children.count) HAVING MEDIAN(children.count) > $min ORDER BY median_children.count DESC
```

`ORDER BY` takes a `GROUP BY` key or an aggregate's output key (or its `AS` alias). In grouped mode `LIMIT` caps the number of groups returned; when it cut off at least one more group the response says `truncated`. `PERCENT` denominators are computed before `HAVING` and `LIMIT`, so filtering groups does not rescale the shares of the groups that remain.

## The chart

On `/mrql`, the chart appears above the results table. To put the same graphic in a template, use [`[chart]`](./shortcodes.md#chart----interactive-charts) and open **Data table** for the raw numbers. Both charts show byte values as `5 MB` and percentages as `12.5%`. The `[mrql]` shortcode, CLI and exports still return the table or data alone.

### Which chart appears

The `/mrql` page chooses the chart from `columnInfo`. The `[chart]` shortcode accepts the first three shapes below and shows “No results.” when the query returns no rows.

| Result shape | Chart |
|---|---|
| One date key (`created.month`) and a numeric aggregate | Time series: a line with a dot per period |
| One `BIN` key and a numeric aggregate | Histogram: contiguous bars labelled with the bin range (`5 MB–10 MB`, `0.3–0.4`) |
| Any other single key and a numeric aggregate (a content type, a note type, `tags.count`, a meta key) | Horizontal bars in result order, so `ORDER BY` decides the order |
| A summary (no key) | No chart. The one-row table is the result |
| Two or more keys | No chart. The card says "Charts show results grouped by one key; this result has N. The table below has every row." |
| One key and no numeric aggregate (only `MIN(created)`, for example) | No chart. The card says "No numeric aggregate to chart." |
| No rows | No card |

Rules:

- With several numeric aggregates, a **Measure** list chooses which one is drawn. The first is the default.
- `ORDER BY` and `LIMIT` choose which groups the query returns. The chart then plots the returned dates in chronological order and bins in numeric order.
- Missing periods or bins between the first and last are drawn as 0 only for counts and whole-result `PERCENT` shares with a defined denominator, and only without `HAVING` or truncation. For example, when the total file size is zero, `PERCENT(fileSize)` is undefined even in a missing month. `PERCENT_IF` also leaves a gap for a group with no rows. Beyond 500 periods or bins only the rows that exist are drawn, with a note.
- A NULL measure leaves a gap. A NULL key on a date or bin axis has no position, so a note directs readers to its table row. On a bar chart a NULL key is a bar labelled `(null)`.
- Bar charts show the first 50 rows ("Showing 50 of N").
- A `noteType` or `category` key is drawn with the name as well as the ID (`Meeting (#2)`). The table and CSV keep the ID.
- When `truncated` is true the card reports how many rows the query returned and that more groups matched. Raise `LIMIT` or narrow the filter to include the groups you need.
- Wide plots scroll sideways within the chart.

### Dark chart and keyboard

On `/mrql` the **Dark chart** button switches the chart card to a dark palette. It is a toggle button (`aria-pressed`), and the choice is remembered in this browser (local storage key `mrql-chart-dark`). Embedded `[chart]` graphics follow the app's styles and have no separate theme button.

The chart is one tab stop: Tab moves focus to it. It is a labelled group, and each datum is read out through a live region as you move.

| Key | Action |
|---|---|
| Right Arrow, Down Arrow | Next datum (the first one if none is selected) |
| Left Arrow, Up Arrow | Previous datum |
| Home, End | First datum, last datum |
| Escape | Clear the selection and close the tooltip |

Hover or tap to inspect a value. On `/mrql` it appears in a tooltip. The shortcode displays the selected label and value below the plot.

## `columnInfo` and `truncated`

An aggregated response (a `GROUP BY` with aggregates, or a summary) from `POST /v1/mrql`, `/v1/mrql/saved/run`, `mr mrql run --json` and a JSON export carries, next to `columns` and `rows`:

```json
{
  "entityType": "resource",
  "mode": "aggregated",
  "columns": ["bin_fileSize", "count", "percent"],
  "rows": [{"bin_fileSize": 0, "count": 4, "percent": 50}, {"bin_fileSize": 5242880, "count": 1, "percent": 12.5}],
  "default_limit_applied": true,
  "applied_limit": 500,
  "columnInfo": [
    {"name": "bin_fileSize", "role": "key", "kind": "bin", "field": "fileSize", "binWidth": 5242880, "binDecimals": 0, "unit": "bytes"},
    {"name": "count", "role": "aggregate", "kind": "number", "measure": "count"},
    {"name": "percent", "role": "aggregate", "kind": "number", "measure": "percent", "unit": "percent"}
  ]
}
```

`columnInfo` has one entry per column, in `columns` order:

| Property | Meaning |
|---|---|
| `name` | The output key |
| `role` | `key` for a `GROUP BY` key, `aggregate` for an aggregate |
| `kind` | `category`, `date`, `bin`, `number`, `datetime` or `text` |
| `field` | The source field (`fileSize`, `meta.rating`, `tags.count`); absent for `COUNT()` and `PERCENT()` |
| `period` | `day`, `week`, `month` or `year`, on a date key |
| `binWidth`, `binDecimals` | On a bin key: the width in the field's base unit (bytes for `fileSize`) and the decimal places the width was written with |
| `measure` | On an aggregate: `count` (the COUNT forms), `percent` (`PERCENT`), `percent_if` (`PERCENT_IF`, a share within each group) or `value` (everything else) |
| `unit` | `bytes` (a `fileSize` key, or `SUM`, `AVG`, `MIN`, `MAX`, `MEDIAN`, `PERCENTILE`, `IQR`, `STDDEV` or `STDDEV_POP` of `fileSize`; not the variances, whose unit is bytes squared) or `percent`. Absent when the unit is not known, which includes every meta key |
| `label` | The condition text behind a `COUNT_IF` or `PERCENT_IF`, useful when its alias is short |
| `labels` | On a `noteType` or `category` key, an object from ID to name for the IDs in the returned rows. An ID with no row is left out |

`columnInfo` is computed from the query text, so it is the same on SQLite and PostgreSQL (only `labels` is read from the database), and it is absent from bucketed and flat results.

`truncated` is `true` only when the `LIMIT` cut off at least one more group. The server fetches one row past the limit to know. It is left out when `false`, and a summary never sets it. `mr mrql run` prints "Showing the first N rows; more exist." to stderr when it is set.

`default_limit_applied` and `applied_limit` work as for other queries, except that a summary reports `default_limit_applied: false` and carries `applied_limit` only if its text has a `LIMIT`.

Numbers in `rows` are JSON numbers: `COUNT` forms and `SUM` over integer columns are integers on both databases, and every other aggregate is a floating-point number. A PostgreSQL `SUM(fileSize)` is an integer, not `3.5841e+06`.

## Shortcodes and plugins

For an interactive plot in a header or sidebar, see the [`[chart]` examples](./shortcodes.md#chart----interactive-charts). Supply the grouped query inline. The shortcode defaults to 100 groups and accepts `LIMIT` from 1 to 500. Use `scope=` to select a subtree. The chart includes the aggregate names and omits the condition text from `columnInfo.label`, so use meaningful `AS` names for `COUNT_IF` and `PERCENT_IF`.

A `[mrql]` shortcode runs a summary or a statistics query and renders the one-row or grouped table, with an empty cell for NULL. A summary that `HAVING` or `LIMIT 0` left without a row renders "No results."

:::caution `[mrql value="count"]` is the row count, not your `COUNT()`
`value="count"` is reserved for the number of rows the query returned: the groups of a grouped query, the items of a flat one, and for a summary the one row. The output key of `COUNT()` is also `count`, but the shortcode never reads a column called `count`. For a summary, `value="count"` is therefore `1`, or `0` when `HAVING` or `LIMIT 0` removed the row, whatever `COUNT()` found. To read a summary's count, name the column (`COUNT() AS n`, then `value="n"`); do not alias a column `count`. Any other key reads that column of the **first row**, so `value="median_fileSize"` works as written, and it is empty when the query returned no row. `[conditional mrql="..." aggregate="count"]` follows the same rule.
:::

```
[mrql query='type = resource AND created > -7d COUNT() AS uploads' value="uploads"]
[mrql query='type = resource MEDIAN(fileSize)' value="median_fileSize" format="filesize"]
```

In a plugin, `mah.db.mrql_query` returns the same rows for a summary or a statistics query (`mode = "aggregated"`, `rows` keyed by output key). A NULL value is a nil field. The plugin result has no `columns` and no `columnInfo`.

## Worked questions

Every query below is a complete MRQL query.

**What are the median and the 90th percentile file size of images, per year?**

```
type = resource AND contentType ~ "image/*" GROUP BY created.year MEDIAN(fileSize) PERCENTILE(fileSize, 90) ORDER BY created.year
```

**How are file sizes distributed, in 5 MB bins?**

```
type = resource GROUP BY BIN(fileSize, 5mb) COUNT()
```

**What share of notes is each note type?** (`noteType` is the ID; the chart labels the bars with names.)

```
type = note GROUP BY noteType COUNT() PERCENT() ORDER BY noteType
```

**How many tags does a resource have on average?**

```
type = resource AVG(tags.count)
```

**How spread out are the ratings?**

```
type = resource STDDEV(meta.rating)
```

**What does the whole library look like in one row?**

```
type = resource COUNT() SUM(fileSize) AVG(fileSize) MIN(fileSize) MAX(fileSize) MEDIAN(fileSize)
```

**How many different cameras are there?**

```
type = resource COUNT(DISTINCT meta.camera)
```

**How many resources have 0 tags, 1 tag, 2 tags?**

```
type = resource GROUP BY tags.count COUNT() ORDER BY tags.count
```

**How do image widths in 200 pixel bins relate to average height?**

```
type = resource AND contentType ~ "image/*" GROUP BY BIN(width, 200) COUNT() AVG(height)
```

**Which group categories have groups with a median child count above a threshold?**

```
type = group GROUP BY category COUNT() MEDIAN(children.count) HAVING MEDIAN(children.count) > $min ORDER BY median_children.count DESC
```

**Per content type, what share of resources has no tag?**

```
type = resource GROUP BY contentType COUNT() PERCENT_IF(tags IS EMPTY) AS untagged_pct ORDER BY untagged_pct DESC, contentType
```

**How wide is the middle half of image widths, per year?**

```
type = resource AND contentType ~ "image/*" GROUP BY created.year IQR(width) MEDIAN(width) ORDER BY created.year
```

**What share of each year's resources are PNGs?**

```
type = resource GROUP BY created.year COUNT() PERCENT_IF(contentType = "image/png") AS png_pct ORDER BY created.year
```

## Changes to existing queries

Adding statistics changed six behaviours that older queries could see:

- SQLite: `SUM(meta.x)` and `AVG(meta.x)` follow the [numeric rule](#which-meta-values-count-as-numbers). A non-numeric string no longer counts as 0 (and no longer counts in `AVG`'s denominator), `true` no longer counts as 1, and `"1e3"` no longer counts as 1000. PostgreSQL always behaved this way.
- PostgreSQL: date buckets (`created.month` and the others) are UTC. They used the database session's time zone before, which is the same thing when that zone is UTC.
- PostgreSQL: `SUM` over an integer column (`fileSize`, `width`) returns an integer. It was a floating-point number that `mr mrql run` printed as `3.5841e+06`. In JSON the number is the same.
- Any output key longer than 63 bytes is a validation error, including `GROUP BY` keys (`bin_meta.some_long_key`, `meta.some_long_key`) and the derived keys of aggregates that existed before (`SUM(meta.some_long_key)`). SQLite used to accept them and PostgreSQL cut them silently. Shorten an aggregate's key with `AS`: `SUM(meta.some_very_long_key) AS total`. A `GROUP BY` key and a `BIN` key cannot take `AS`, so a query that groups by a field with a long name needs a shorter field or meta key.
- Output keys are compared case-insensitively, so two keys that differ only in case are a duplicate. `type = resource GROUP BY meta.Rating, meta.rating` is a validation error that starts `duplicate output key "meta.rating"`. SQLite treats column names case-insensitively, so `ORDER BY` on either key was ambiguous. Rename one of them, with `AS` on an aggregate or a different meta key.
- `mr mrql run` prints NULL as `(null)` instead of `<nil>`, and whole numbers without an exponent.

## Not supported

These are not in MRQL, with the closest workaround:

| Not supported | Workaround |
|---|---|
| Mode, skewness, kurtosis, correlation | None in MRQL |
| Arithmetic between aggregates (coefficient of variation, ratio of percentiles) | Select both aggregates and divide them yourself. `IQR` has its own function |
| Each group's share within a parent group (each content type's share within each year) | One `PERCENT_IF` per type: `GROUP BY created.year PERCENT_IF(contentType = "image/png") AS png_pct` |
| Cumulative distributions | Several `PERCENTILE` calls |
| `COUNT(DISTINCT tags)` (distinct tags in use) | The number of groups in `GROUP BY tags COUNT()` |
| Automatic bin width | Pick the width yourself (see [Histograms](#histograms-bin)) |
| Percentiles of datetime fields | `MIN` and `MAX` |
| Moving windows, hour-of-day and weekday buckets | None (date buckets are UTC) |
