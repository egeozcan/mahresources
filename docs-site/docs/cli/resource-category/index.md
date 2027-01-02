---
title: mr resource-category
description: Get, create, edit, or delete a resource category
sidebar_label: resource-category
---

# mr resource-category

A ResourceCategory is a taxonomy label attached to Resources. It has a
name, optional description and presentation slots for the detail page
and cards. You can replace titles, descriptions and preview images
independently, and customize the lightbox and table cells.
See `mr resource-category create --help` for the available slots.
MetaSchema and SectionConfig shape the resource detail pages. The
`calendarDate` of SectionConfig sets the date the calendar view of the
category's resources goes by.
Resource categories are distinct from Categories, which
label Groups.

Use the `resource-category` subcommands to operate on a single category
by ID: fetch it, create a new one, rename or redescribe it, or delete
it. Use `resource-categories list` to discover categories matching
filters.

## Usage

```bash
mr resource-category
```

## Flags

This command has no local flags.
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

- [`mr resource-categories list`](../resource-categories/list.md)
- [`mr resource get`](../resource/get.md)
- [`mr resources list`](../resources/list.md)
