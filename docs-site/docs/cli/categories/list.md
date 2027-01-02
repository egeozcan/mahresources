---
title: mr categories list
description: List categories
sidebar_label: list
---

# mr categories list

List Categories, optionally filtered by name or description. The `--name`
and `--description` flags do substring matching on the server. Results
are paginated via the global `--page` flag (default page size 50).
Default output is a table with ID, NAME, DESCRIPTION, and CREATED
columns; pass `--json` for the full array.

## Usage

```bash
mr categories list
```

## Examples

**List all categories (first page)**

```bash
mr categories list
```

**Filter by name substring**

```bash
mr categories list --name Project
```

**JSON output piped into jq**

```bash
mr categories list --json | jq -r '.[].Name'
```


## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--name` | string | `` | Filter by name |
| `--description` | string | `` | Filter by description |
### Inherited global flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Output raw JSON |
| `--no-header` | bool | `false` | Omit table headers |
| `--page` | int | `1` | Page number for list commands (default page size: 50) |
| `--quiet` | bool | `false` | Only output IDs |
| `--server` | string | `http://localhost:8181` | mahresources server URL (env: MAHRESOURCES_URL) |
## Output

Array of Category objects with ID, Name, Description, MetaSchema, sectionConfig, CustomDetailTitle/DetailDescription/DetailBody/CardTitle/CardDescription/Header/DetailFooter/Sidebar/SidebarFooter/Summary/Avatar/HoverCard/PanelSummary/CardFooter/CalendarEntry/OwnEntities/RelatedEntities/ListHeader/ListFooter/ListEmpty/FormGuide/MRQLResult/CSS, CreatedAt, UpdatedAt

## Exit Codes

0 on success; 1 on any error

## See Also

- [`mr category get`](../category/get.md)
- [`mr categories timeline`](./timeline.md)
- [`mr groups list`](../groups/list.md)
