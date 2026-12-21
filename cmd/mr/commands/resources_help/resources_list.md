---
outputShape: Array of resources with id, name, content type, size, dimensions, owner id, created
exitCodes: 0 on success; 1 on any error
relatedCmds: resource get, groups list, mrql
---

# Long

List Resources, optionally filtered. Filter flags combine with AND.
Comma-separated ID lists on `--tags`, `--groups`, `--notes` are
conjunctive: a resource must carry every ID in the list. Pass a single
ID to match on one. Date flags (`--created-before`, `--created-after`)
accept `YYYY-MM-DD` or an RFC 3339 timestamp. Sort with
`--sort-by=created_at,name`; append ` desc` or ` asc` to an entry to
set its direction (`--sort-by='name desc'`). Names are lowercase
database columns, and an entry the server does not recognise is
ignored. Pagination via the global `--page` flag (default page
size 50).

`--name-prefix` restricts results to resources whose name starts with the
given string (exact case, backed by the name prefix index). Useful for
browsing path-like resource names such as `--name-prefix /foo/bar/`.
Indexed prefix-range seeks require UTF-8 encoding on both SQLite and
PostgreSQL (UTF-16 SQLite databases and non-UTF-8 PostgreSQL encodings
such as `LATIN1`, `WIN1252`, or `SQL_ASCII` fall back to exact
non-indexed substring matching; UTF-8 is recommended for large
libraries).

`--include-subgroups` widens `--owner-id` to the whole group subtree:
resources owned by the given group or by any of its descendant
subgroups, recursively. It has no effect without `--owner-id`.

`--mrql` applies an MRQL filter expression, with `type = "resource"`
implied (the same expression the list-page filter bar accepts). It uses
the WHERE-clause grammar only -- no `ORDER BY`, `LIMIT`, `GROUP BY`,
`SCOPE`, or `$name` parameters -- and composes with the other filter
flags via AND. An invalid expression returns an error. Example:
`--mrql 'tags = "vacation" AND created > -30d'`.

# Example

  # List all resources (paged)
  mr resources list

  # Filter by name prefix (path-like names)
  mr resources list --name-prefix /foo/bar/

  # Filter by content type
  mr resources list --content-type image/jpeg

  # Filter by tag + date, JSON + jq
  mr resources list --tags 5 --created-after 2026-01-01 --json | jq -r '.[].Name'

  # Filter with an MRQL expression (type = "resource" implied)
  mr resources list --mrql 'tags = "vacation" AND created > -30d'

  # mr-doctest: upload two fixtures with a known tag, list by tag, assert count >= 2
  TAG=$(mr tag create --name "list-test-$$-$RANDOM" --json | jq -r '.ID')
  GRP=$(mr group create --name "doctest-list-$$-$RANDOM" --json | jq -r '.ID')
  ID1=$(mr resource upload ./testdata/sample.jpg --owner-id=$GRP --name "list-a-$$" --json | jq -r '.[0].ID')
  ID2=$(mr resource upload ./testdata/sample.png --owner-id=$GRP --name "list-b-$$" --json | jq -r '.[0].ID')
  mr resources add-tags --ids $ID1,$ID2 --tags $TAG
  mr resources list --tags $TAG --json | jq -e 'length >= 2'

  # mr-doctest: --include-subgroups matches a resource owned by a child group
  PARENT=$(mr group create --name "doctest-subtree-p-$$-$RANDOM" --json | jq -r '.ID')
  CHILD=$(mr group create --name "doctest-subtree-c-$$-$RANDOM" --owner-id=$PARENT --json | jq -r '.ID')
  TMP=$(mktemp -t subtree-XXXXXX).jpg
  cp ./testdata/sample.jpg "$TMP" && printf '%s' "$$-$RANDOM" >> "$TMP"  # unique bytes defeat content-hash dedup
  RID=$(mr resource upload "$TMP" --owner-id=$CHILD --name "subtree-$$" --json | jq -r '.[0].ID')
  rm -f "$TMP"
  mr resources list --owner-id $PARENT --json | jq -e 'length == 0'
  mr resources list --owner-id $PARENT --include-subgroups --json | jq -e --argjson id "$RID" 'map(.ID) | index($id) != null'

  # mr-doctest: --mrql narrows the list to resources matching a filter expression
  MTAG="mrql-$$-$RANDOM"
  MTID=$(mr tag create --name "$MTAG" --json | jq -r '.ID')
  MGRP=$(mr group create --name "doctest-mrql-$$-$RANDOM" --json | jq -r '.ID')
  TMPM=$(mktemp -t mrql-XXXXXX).jpg
  cp ./testdata/sample.jpg "$TMPM" && printf '%s' "$$-$RANDOM" >> "$TMPM"  # unique bytes defeat content-hash dedup
  MID=$(mr resource upload "$TMPM" --owner-id=$MGRP --name "mrql-a-$$" --json | jq -r '.[0].ID')
  rm -f "$TMPM"
  mr resources add-tags --ids $MID --tags $MTID
  mr resources list --mrql "tags = \"$MTAG\"" --json | jq -e --argjson id "$MID" 'map(.ID) | index($id) != null'
