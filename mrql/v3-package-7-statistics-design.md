# MRQL v3 Package 7: Statistics - Design

User-facing definitions live in `docs-site/docs/features/mrql-statistics.md`; this note records
where the pieces are in the code, the decisions that are not obvious from it, and the guards
that keep them true.

```
type = resource AND contentType ~ "image/*" COUNT() AVG(fileSize) MEDIAN(fileSize) STDDEV(fileSize)
type = resource GROUP BY BIN(fileSize, 5mb) COUNT() PERCENT()
type = resource GROUP BY contentType COUNT() PERCENT_IF(tags IS EMPTY) AS untagged_pct
```

## Where things are

| Concern | Code |
|---|---|
| Grammar: summary, aggregates, `BIN`, `AS` | `parser.go` (`parseAggregatesAndHaving`, `parseGroupKey`, `parseAggregateFunc`) |
| Validation, output-key rules | `validator.go` (`validateAggregateFunc`, `validateOutputKeys`, `validateBinKey`) |
| One place that names output columns | `aggregate_alias.go` (`AggregateAlias`, `GroupKeyAlias`) |
| SQL for every new aggregate, key and bin | `translator_statistics.go`, `translator_groupby.go`, `translator.go` (`buildAggregatedGroupByDB`) |
| SQLite percentile and variance | `models/sqlitestats` (registered on every connection) |
| Column metadata | `column_info.go` (`AggregatedColumnInfo`) |
| Executor: summary limit, `truncated`, labels | `application_context/mrql_context.go` (`mrqlAppliedLimit`, `finishAggregated`, `fillColumnLabels`) |
| Chart | `src/components/mrqlChart.js`, the card in `templates/mrql.tpl` |

## Decisions

- **A summary is `GroupByClause{Fields: nil, Aggregates: [...]}`** (`Query.IsSummary`), so every consumer
  that tests `len(GroupBy.Aggregates) > 0` already treats it as aggregated. The consumer audit is
  `internal/arch/mrql_group_by_consumers_test.go`: a Go file outside its list may not read
  `GroupBy` fields, so a new consumer has to be added to the list and to its table test.
- **A summary takes LIMIT and OFFSET only from its own text** (`GroupByClause.SummaryLimit` /
  `SummaryOffset`). Request paging writes `Query.Limit`/`Offset`, which a summary ignores, and the
  default `LIMIT` is never injected (`mrqlAppliedLimit`, one helper for the run, EXPLAIN and scoped paths).
- **Numeric meta rule.** One rule on both dialects (`sqliteMetaNumericExpr`, `pgMetaNumericExpr`),
  PostgreSQL's existing one: a JSON number, or a JSON string that is a plain decimal; magnitude
  1e300 and above is not numeric. It replaces SQLite's coercion for `SUM`/`AVG`, which counted
  `"abc"` as 0 and `true` as 1.
- **Percentile is linear interpolation (type 7)**, PostgreSQL's `percentile_cont`; on SQLite it is the
  `mrql_percentile` aggregator, which holds the group's values in memory, capped at 10,000,000.
  Variance uses Welford's algorithm on SQLite and the native aggregates on PostgreSQL.
- **`.count` and `BIN` keys group by select-list ordinal** (`ordinalGroupBy`): GORM would quote `"1"`,
  which SQLite reads as a constant, and PostgreSQL refuses to group by a repeated correlated subquery.
- **`BIN` has two SQL branches** chosen by field type and width, never by data: integer arithmetic for
  integer columns with a whole width, and a scaled-and-rounded real branch otherwise. Bins are
  `[lo, lo + width)`; a bin index at 2^53 or beyond is the NULL bin. `statistics_bin_sweep_test.go`
  checks it against exact rational arithmetic.
- **`PERCENT` denominators** are built by a fresh `translateContext` over the same filter, `SCOPE` and
  joins, before `HAVING` and `LIMIT`, and bound as a `(?)` subquery (GORM does not parenthesize a
  `*gorm.DB` variable). `COUNT_IF` / `PERCENT_IF` build an id subquery from their condition the same
  way, so confinement to a group subtree applies inside them.
- **`truncated` is exact**: the executor fetches `LIMIT + 1` rows and trims. EXPLAIN and the template
  check keep showing the user's `LIMIT`.
- **Explicit `NULLS LAST`** only on `BIN` keys, `.count` keys and the new aggregates, so those sort the
  same on both dialects; existing keys keep each dialect's placement so saved queries keep their order.
- **Date buckets are UTC** on both dialects. PostgreSQL used the session zone before.

## Not built

Mode, skewness, kurtosis, correlation, arithmetic between aggregates, `COUNT(DISTINCT <relation>)`,
automatic bin width, datetime percentiles (SQLite rounds `unixepoch(..., 'subsec')` to milliseconds and
PostgreSQL keeps microseconds, so identical results need their own design), moving windows, and
time-zone aware or hour/weekday buckets. The docs list the workaround for each.

## Guards

- `examples_parse_test.go`: every complete query in the docs site, the generated skill reference and
  the in-app panel (`<code data-mrql-example>`) parses and validates.
- `reference_docs_test.go`, `conceptual_docs_test.go`: fields and guardrail numbers match the pages.
- `application_context/mrql_generation_examples_test.go`: every complete example in the natural-language
  prompt parses, validates and passes the generated-query lint.
- `server/mcpserver/mrql_statistics_examples_test.go`: the examples the `mrql_query` description quotes parse.
- `statistics_questions_test.go`: thirteen statistics questions, one query each, against a Go reference.
- `statistics_*_test.go`, `models/sqlitestats`: SQL shapes, edge cases, types and a randomized
  cross-dialect property test.
