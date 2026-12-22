# MRQL Recipes

Task-shaped examples. Each is a complete shell command against a running mahresources
server. Set `MAHRESOURCES_URL` (or pass `--server`) first, and `MR_TOKEN` if the server
runs with `-auth`.

## Finding things

**Recently added files of a kind**

```bash
mr mrql 'type = resource AND contentType ~ "image" AND created > -7d ORDER BY created DESC LIMIT 50'
```

**Files added in a given week or month**

```bash
mr mrql 'type = resource AND created = LAST_WEEK() ORDER BY created DESC LIMIT 100'
mr mrql 'type = resource AND created = "2026-07" ORDER BY created DESC LIMIT 100'
```

A date without a time is the whole day, month or year. `=` is during it, `>=` since its
start and `<=` through its end.

**Overdue tasks, and tasks due in the next 7 days**

```bash
mr mrql 'type = note AND meta.due < NOW() LIMIT 100'
mr mrql 'type = note AND meta.due BETWEEN TODAY() AND +7d LIMIT 100'
```

**Big files, largest first**

```bash
mr mrql 'type = resource AND fileSize > 100mb ORDER BY fileSize DESC LIMIT 20'
```

**Files in a project group and everything beneath it**

```bash
# mr-doctest: skip, needs a group named "Project Alpha"
mr mrql 'type = resource SCOPE "Project Alpha" ORDER BY created DESC LIMIT 100'
```

`SCOPE` takes a group ID or a name. A name that matches several groups errors and lists
the matches, so resolve it once and use the ID in scripts. An unknown name or ID is an
error too (HTTP 404) rather than an empty result, so a typo fails loudly; `SCOPE 0` is the
one number that means "no scope". Under `-auth`, a group-limited principal's own subtree
always wins and the `SCOPE` written in the query is ignored.

**Everything except one part of the archive, or several parts at once**

```bash
# mr-doctest: skip, needs groups named "Trash", "Work" and "Home"
mr mrql 'type = resource AND scope != "Trash" LIMIT 100'
mr mrql 'type = note AND scope IN ("Work", "Home") LIMIT 100'
```

Inside the filter, `scope` takes `=`, `!=`, `IN` and `NOT IN`, and covers the same rows as
`SCOPE`: the group and everything below it. `scope !=` also returns items without an owner.
An unknown group is an error here too. For a group-limited principal, a group outside its
subtree counts as unknown.

**Anything mentioning a phrase, across all three entity types**

```bash
mr mrql 'TEXT ~ "quarterly earnings" LIMIT 30'
```

**Most relevant notes for a phrase**

```bash
mr mrql 'type = note AND TEXT ~ "kubernetes migration" ORDER BY RANK LIMIT 10'
```

Requires full-text search enabled on the server.

**A random sample to spot-check**

```bash
mr mrql 'type = resource AND tags IS EMPTY ORDER BY RANDOM() LIMIT 20'
```

## Housekeeping and audits

**Untagged resources**

```bash
mr mrql 'type = resource AND tags.count = 0 ORDER BY created DESC LIMIT 100'
```

**Resources with no description**

```bash
mr mrql 'type = resource AND description IS EMPTY LIMIT 100'
```

**Duplicate content, by hash**

```bash
mr mrql 'type = resource GROUP BY hash COUNT() HAVING COUNT() > 1 ORDER BY count DESC'
```

**Near-duplicate images of a known resource**

```bash
mr mrql 'type = resource AND SIMILAR TO resource(1234) WITHIN 2 ORDER BY distance ASC LIMIT 20'
```

**Groups that have grown large**

```bash
mr mrql 'type = group AND ownResources.count >= 100 ORDER BY ownResources.count DESC LIMIT 25'
```

**Empty groups** (`resources` and `notes` would test related items instead)

```bash
mr mrql 'type = group AND ownResources IS EMPTY AND ownNotes IS EMPTY AND children IS EMPTY LIMIT 100'
```

**Orphans: resources with no owning group**

```bash
mr mrql 'type = resource AND owner IS NULL LIMIT 100'
```

**Stale tags: tags whose newest resource is over a year old**

```bash
mr mrql 'type = resource GROUP BY tags COUNT() HAVING MAX(created) < -1y ORDER BY count DESC'
```

## Counting and reporting

**Storage by content type**

```bash
mr mrql 'type = resource GROUP BY contentType COUNT() SUM(fileSize) ORDER BY sum_fileSize DESC'
```

**Notes created per month**

```bash
mr mrql 'type = note GROUP BY created.month COUNT() ORDER BY created.month ASC'
```

**Uploads per week for one group's subtree**

```bash
# mr-doctest: skip, needs group 42 to exist
mr mrql 'type = resource SCOPE 42 GROUP BY created.week COUNT() ORDER BY created.week ASC'
```

**A sample of items per content type** (bucketed mode, where `LIMIT` is per bucket)

```bash
mr mrql --buckets 10 'type = resource GROUP BY contentType LIMIT 5'
```

Page further buckets with `--offset`, reading `nextOffset` from the previous response.

## Statistics

An aggregate with no `GROUP BY` is a summary: one row about the whole filtered set. It needs an explicit `type`.

**Typical and spread of file sizes** (`STDDEV` is a sample statistic, `STDDEV_POP` the population one)

```bash
mr mrql 'type = resource AND contentType ~ "image/*" COUNT() AVG(fileSize) MEDIAN(fileSize) PERCENTILE(fileSize, 90) STDDEV(fileSize)'
```

**Report a statistic only when the sample is big enough** (`HAVING` drops the single row)

```bash
mr mrql 'type = resource COUNT() MEDIAN(fileSize) HAVING COUNT() >= 30'
```

**File size histogram in 5 MB bins**

```bash
mr mrql 'type = resource GROUP BY BIN(fileSize, 5mb) COUNT() ORDER BY bin_fileSize ASC'
```

**Share of untagged resources per content type** (`PERCENT_IF` is a share within each group; `PERCENT()` is a share of all rows)

```bash
mr mrql 'type = resource GROUP BY contentType COUNT() PERCENT_IF(tags IS EMPTY) AS untagged_pct ORDER BY untagged_pct DESC'
```

**Average number of tags per resource, and how tag counts are distributed**

```bash
mr mrql 'type = resource AVG(tags.count)'
mr mrql 'type = resource GROUP BY tags.count COUNT() ORDER BY tags.count ASC'
```

**Read one number in a script.** Name a summary's `COUNT()`, because the key `count` is also what the server uses for the row count in `[mrql value="count"]`; with `--json`, `columnInfo` says which column is a count, a percent or bytes.

```bash
mr mrql 'type = resource COUNT() AS n MEDIAN(fileSize) AS median_size' --json | jq '.rows[0] | {n, median_size}'
```

## Metadata

**Numeric metadata comparison**

```bash
mr mrql 'type = resource AND meta.rating >= 4 ORDER BY meta.rating DESC LIMIT 50'
```

**Records missing a metadata key**

```bash
mr mrql 'type = resource AND meta.license IS NULL LIMIT 100'
```

**Distribution of a metadata value**

```bash
mr mrql 'type = resource GROUP BY meta.camera_model COUNT() ORDER BY count DESC'
```

## Hierarchy

**Everything anywhere under an "Archive" group, including items directly in it**

```bash
mr mrql 'type = resource AND (owner.name = "Archive" OR ancestors.name = "Archive") LIMIT 100'
```

`ancestors.` is strict, excluding the base group, which is why the `owner` branch is
there.

**Groups whose parent is a specific group**

```bash
mr mrql 'type = group AND parent.name = "Clients" ORDER BY name ASC'
```

**Resources under any group tagged for a region**

```bash
mr mrql 'type = resource AND ancestors.meta.region = "eu" LIMIT 100'
```

**Files attached to meeting notes, and notes with a picture**

```bash
mr mrql 'type = resource AND notes.noteType = "Meeting" LIMIT 100'
mr mrql 'type = note AND resources.contentType ~ "image/*" LIMIT 100'
```

**Groups containing work in progress somewhere below them**

```bash
mr mrql 'type = group AND descendants.tags = "wip" ORDER BY name ASC'
```

## Parameterized and saved queries

**Bind values instead of interpolating them**

```bash
mr mrql 'type = resource AND tags = $tag AND created > $since' \
  --param tag=photo --param since=-7d
```

**Save it, then run it by name**

```bash
# mr-doctest: a rerun against the same server hits the unique-name error, tolerate=/already exists/
mr mrql save recent-tagged \
  'type = resource AND tags = $tag AND created > $since' \
  --description "Recently added resources with a given tag"

mr mrql run recent-tagged --param tag=photo --param since=-30d --json
```

Saved-query names are unique: saving over an existing name returns HTTP 400 rather than
replacing it.

**Find a saved query's ID, then delete it** (`delete` takes only a numeric ID)

```bash
mr mrql save scratch-query 'type = resource LIMIT 1' >/dev/null
ID=$(mr mrql list --json | jq -r '.[] | select(.name == "scratch-query") | .id')
mr mrql delete "$ID"
```

## Inspecting before executing

**See the SQL a query would run**

```bash
mr mrql explain 'type = resource AND fileSize > 1mb'
mr mrql explain 'type = note AND name ~ $needle' --param needle=meeting
mr mrql explain --saved recent-tagged --param tag=photo --param since=-7d --json
```

`explain` never executes the query. It resolves `SCOPE`, applies the default `LIMIT` (and
says so on stderr), and includes any RBAC forced scoping. One statement for a flat or
aggregated query; three for cross-entity; a bucketed `GROUP BY` shows the key-discovery
query plus a fan-out note.

**Read the parameterized SQL and its bound variables**

```bash
mr mrql explain 'type = resource' --json | jq '.statements[] | {sql, vars}'
```

## Getting data out

**CSV to a file**

```bash
mr mrql export 'type = resource AND created > -30d' --format csv -o recent.csv
```

CSV requires a single entity type. Flat queries emit a fixed scalar column set per entity
(with `meta` as a JSON string); aggregated queries emit group keys followed by aggregate
aliases; bucketed queries prepend the bucket-key columns.

**JSON for cross-entity results**

```bash
mr mrql export 'name ~ "budget*"' --format json -o budget.json
```

**Export a saved query with parameters**

```bash
mr mrql export --saved recent-tagged --format json --param tag=photo --param since=-7d
```

## Composing with the shell

**IDs into another command**

```bash
mr mrql 'type = resource AND tags = "to-review"' --quiet | while read -r id; do
  mr resource get "$id" --json
done
```

**Count without printing rows**

```bash
mr mrql 'type = resource AND created > -1d GROUP BY contentType COUNT()' --json \
  | jq '[.rows[]?.count] | add // 0'
```

**Query text held in a file** (useful for long queries, and for keeping them in version
control)

```bash
cat > /tmp/audit.mrql <<'EOF'
type = resource
  AND tags.count = 0
  AND fileSize > 10mb
ORDER BY fileSize DESC
LIMIT 200
EOF

mr mrql -f /tmp/audit.mrql --json
```

**Query built by another process, via stdin**

```bash
echo 'type = note AND updated > -1d' | mr mrql - --json
```

## Filtering list commands

When the goal is "the normal list page, narrowed", `--mrql` on a list command is shorter
than a full query and composes with the command's other flags and paging.

```bash
mr resources list --mrql 'tags = "vacation" AND created > -30d'
mr notes list --mrql 'tags = "todo" AND updated > -7d'
mr groups list --mrql 'ownResources.count = 0'
```

That grammar is the filter expression only: no `ORDER BY`, `LIMIT`, `OFFSET`,
`GROUP BY`, `SCOPE`, `$name` parameters, or explicit `type`. A `scope` condition is fine. Use the full `mr mrql`
command when any of those are needed.
