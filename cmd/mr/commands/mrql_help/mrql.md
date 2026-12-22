---
exitCodes: 0 on success; 1 on any error
relatedCmds: mrql list, mrql run, query run, search
---

# Long

For the complete DSL syntax reference (operators, fields, GROUP BY, SCOPE, traversal), see the [MRQL Reference](https://egeozcan.github.io/mahresources/features/mrql-reference) docs-site page.

MRQL (Mahresources Query Language) is a small DSL for querying the
mahresources data model across Resources, Notes, and Groups. A single
expression selects an entity type and applies filters, scope, ordering,
limit, and optional `GROUP BY` aggregations with `HAVING` -- for example
`type = resource AND tags = "photo"`,
`type = resource GROUP BY contentType COUNT()`, or
`type = resource GROUP BY hash COUNT() HAVING COUNT() > 1`. Relation
counts (`tags.count = 0`, `ownResources.count >= 100`) and date buckets
(`GROUP BY created.month`) are supported as dotted pseudo-fields.

The top-level `mrql` command executes a one-off query supplied as a
positional argument, via `-f <file>`, or on stdin with `-`. Use the
subcommands to manage saved queries: `save` to register a named query,
`list` to discover them, `run` to execute a saved query by name or ID,
`explain` to preview the SQL, `export` to download results as CSV/JSON,
and `delete` to remove one. Saved MRQL queries differ from SQL-based
`query` records (see `query run`): MRQL is the high-level DSL, whereas
`query` executes raw read-only SQL.

Queries may contain `$name` parameter placeholders in value positions
(for example `type = resource AND tags = $tag AND created > $since`).
Bind them with repeatable `--param name=value` flags. Values are coerced
the same way a typed literal would be (`--param since=-7d` is a relative
date; wrap in quotes like `--param n='"42"'` to force a string). Every
placeholder must be supplied; unknown `--param` names are rejected.

An aggregated query (a `GROUP BY` with aggregates, or aggregates alone,
such as `type = resource COUNT() MEDIAN(fileSize)`) prints one row per
group, or one row in all. Aggregates alone are a summary: they need an
explicit `type`, return one row even when nothing matches (counts are 0,
every other aggregate is NULL), and ignore `--limit` and `--page`. Besides
`COUNT`, `SUM`, `AVG`, `MIN` and `MAX` there are `MEDIAN`,
`PERCENTILE(field, p)`, `IQR`, `STDDEV` and `VARIANCE` (sample statistics),
`STDDEV_POP` and `VARIANCE_POP` (population statistics), `PERCENT`,
`COUNT_IF` and `PERCENT_IF`; `AS name` renames an aggregate's column, and
`GROUP BY BIN(fileSize, 5mb)` makes histogram bins. The table prints the raw
numbers, never humanized sizes, and a NULL cell prints as `(null)`. With
`--json` the response also carries `columnInfo` (the kind, unit and bin
width of each column) and `truncated`, which is true only when a LIMIT cut
off at least one more row; the table mode says so on stderr. The
[MRQL Statistics](https://egeozcan.github.io/mahresources/features/mrql-statistics)
page defines every statistic.

Notes about the result go to stderr as `Note: ...`, and never change stdout or
the exit code. A name in the query that does not exist is one of them:
`tags = "vacaton"` prints no rows and the note `No tag named "vacaton". Did you
mean "vacation"?`. With `--json` the same texts are in the `warnings` list.

# Example

  # Filter, then order and limit
  mr mrql 'type = resource AND tags = "photo" ORDER BY created DESC LIMIT 20'

  # Count per group
  mr mrql 'type = resource GROUP BY contentType COUNT() ORDER BY count DESC'

  # A one-row summary of file sizes
  mr mrql 'type = resource COUNT() AVG(fileSize) MEDIAN(fileSize) PERCENTILE(fileSize, 90)'

  # A histogram: resources per 5 MB of file size
  mr mrql 'type = resource GROUP BY BIN(fileSize, 5mb) COUNT() ORDER BY bin_fileSize ASC'

  # mr-doctest: a summary returns one row with its columns, and columnInfo
  mr mrql 'type = resource COUNT() AS n MEDIAN(fileSize)' --json | jq -e '(.rows | length) == 1 and (.columnInfo | length) == 2'
