---
title: mr resources timeline
description: Display a timeline of resource activity
sidebar_label: timeline
---

# mr resources timeline

Display a timeline of Resource activity as an ASCII bar chart. Each
bucket prints two bars, created above updated, with the count beside
each and a legend below the chart, and `--granularity` selects yearly,
monthly or weekly buckets. Both bars are scaled against the largest
count in the range.

The chart is anchored at the `--anchor` date (default: today) and shows
`--columns` buckets backward from the anchor (default 15, max 60; a
value outside that range falls back to 15). The resource-list filter
flags (`--name`, `--name-prefix`, `--tags`, `--groups`, etc.) apply the
same way to the timeline aggregation, though `--mrql` and `--sort-by`
are not available here. `--name-prefix` restricts aggregation to
resources whose name starts with the given string using an exact-case,
literal prefix match (SQL wildcards `%` and `_` match literally, backed
by the name prefix index). Indexed prefix-range seeks require UTF-8
encoding on both SQLite and PostgreSQL (UTF-16 SQLite databases and
non-UTF-8 PostgreSQL encodings such as `LATIN1`, `WIN1252`, or
`SQL_ASCII` fall back to exact non-indexed substring matching; UTF-8 is
recommended for large libraries). Pass the global `--json` flag to get
the raw bucket data for scripting.

## Usage

```bash
mr resources timeline
```

## Examples

**Monthly timeline anchored at today (default)**

```bash
mr resources timeline
```

**Weekly granularity**

```bash
mr resources timeline --granularity weekly --columns 12
```

**Yearly timeline filtered by tag**

```bash
mr resources timeline --granularity yearly --tags 5 --json
```

**Filter timeline by exact-case name prefix (path-like names)**

```bash
mr resources timeline --name-prefix /foo/bar/
```


## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--granularity` | string | `monthly` | Bucket granularity: yearly, monthly, or weekly |
| `--anchor` | string | `` | Anchor date (YYYY-MM-DD); defaults to today |
| `--columns` | int | `15` | Number of timeline buckets (max 60) |
| `--name` | string | `` | Filter by name |
| `--name-prefix` | string | `` | Filter by exact-case name prefix (indexed) |
| `--description` | string | `` | Filter by description |
| `--content-type` | string | `` | Filter by content type |
| `--owner-id` | uint | `0` | Filter by owner group ID |
| `--include-subgroups` | bool | `false` | With --owner-id: also match resources owned by descendant subgroups |
| `--tags` | string | `` | Comma-separated tag IDs to filter by |
| `--groups` | string | `` | Comma-separated group IDs to filter by |
| `--notes` | string | `` | Comma-separated note IDs to filter by |
| `--resource-category-id` | uint | `0` | Filter by resource category ID |
| `--created-before` | string | `` | Filter by creation date (before) |
| `--created-after` | string | `` | Filter by creation date (after) |
| `--min-width` | uint | `0` | Minimum width |
| `--min-height` | uint | `0` | Minimum height |
| `--max-width` | uint | `0` | Maximum width |
| `--max-height` | uint | `0` | Maximum height |
| `--hash` | string | `` | Filter by hash |
| `--original-name` | string | `` | Filter by original name |
### Inherited global flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Output raw JSON |
| `--no-header` | bool | `false` | Omit table headers |
| `--page` | int | `1` | Page number for list commands (default page size: 50) |
| `--quiet` | bool | `false` | Only output IDs |
| `--server` | string | `http://localhost:8181` | mahresources server URL (env: MAHRESOURCES_URL) |
## Exit Codes

0 on success; 1 on any error

## See Also

- [`mr resources list`](./list.md)
- [`mr groups timeline`](../groups/timeline.md)
