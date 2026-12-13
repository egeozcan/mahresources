---
title: mr plugin check-updates
description: Check git-installed plugins for newer versions
sidebar_label: check-updates
---

# mr plugin check-updates

Look for newer versions of git-installed plugins: every one, or only the
named plugin. A newer version is fetched and staged on the server so its
permissions can be reviewed, and nothing is applied. The server also checks
on its own every `PLUGIN_UPDATE_INTERVAL` (24 hours by default).

A failure to reach a repository is recorded on that plugin and reported
here, not as a non-zero exit. A newer version whose `plugin.lua` declares a
different name is not offered as an update. A name that was not installed
from git exits non-zero. Administrator only.

## Usage

```bash
mr plugin check-updates [name]
```

Positional arguments:

- `<name>` (optional)


## Examples

**Check every git-installed plugin**

```bash
mr plugin check-updates
```

**Check one plugin**

```bash
mr plugin check-updates weather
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
## Output

Object with ok=true and plugins, each with name, source, updateAvailable and, when true, candidate (commit, ref, version)

## Exit Codes

0 on success; 1 on any error

## See Also

- [`mr plugin update`](./update.md)
- [`mr plugin install`](./install.md)
- [`mr plugins list`](../plugins/list.md)
