---
title: mr resource version-fork
description: Create a new resource from a version of a resource
sidebar_label: version-fork
---

# mr resource version-fork

Create a new Resource from one version of an existing Resource. The new
Resource has a single version holding that version's file; the file is
shared on disk, not copied. It copies the source's name, description,
meta, categories, owner, tags, groups and notes, but not its Series. The
source Resource and its versions are not changed. Any stored version
can be forked, the current one included. Both `--resource-id` and
`--version-id` are required, and the version must belong to that
Resource.

## Usage

```bash
mr resource version-fork
```

## Examples

**Fork version 17 of resource 42 into a new resource**

```bash
mr resource version-fork --resource-id 42 --version-id 17
```

**Print the new resource as JSON**

```bash
mr resource version-fork --resource-id 42 --version-id 17 --json
```


## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--resource-id` | uint | `0` | Resource ID (required) **(required)** |
| `--version-id` | uint | `0` | Version ID to fork (required) **(required)** |
### Inherited global flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Output raw JSON |
| `--no-header` | bool | `false` | Omit table headers |
| `--page` | int | `1` | Page number for list commands (default page size: 50) |
| `--quiet` | bool | `false` | Only output IDs |
| `--server` | string | `http://localhost:8181` | mahresources server URL (env: MAHRESOURCES_URL) |
## Output

Resource object with ID (uint), Name (string), Hash (string), currentVersionId (uint)

## Exit Codes

0 on success; 1 on any error

## See Also

- [`mr resource versions`](./versions.md)
- [`mr resource version`](./version.md)
- [`mr resource version-restore`](./version-restore.md)
