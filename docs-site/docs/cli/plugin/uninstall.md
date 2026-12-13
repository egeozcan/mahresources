---
title: mr plugin uninstall
description: Uninstall a disabled git-installed plugin
sidebar_label: uninstall
---

# mr plugin uninstall

Remove a plugin that was installed from git: its files and its git source
record. The plugin must be disabled first. A plugin placed in the plugin
directory by hand is refused; remove its folder instead.

Its settings, recorded consent and stored key/value data are kept, so a
reinstall under the same name finds them. `--purge` deletes them too.
Administrator only.

## Usage

```bash
mr plugin uninstall <name>
```

Positional arguments:

- `<name>`


## Examples

**Uninstall and keep settings and data**

```bash
mr plugin uninstall weather
```

**Uninstall and delete everything the plugin stored**

```bash
mr plugin uninstall weather --purge
```


## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--purge` | bool | `false` | Also delete the plugin's settings, consent record and stored data |
### Inherited global flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Output raw JSON |
| `--no-header` | bool | `false` | Omit table headers |
| `--page` | int | `1` | Page number for list commands (default page size: 50) |
| `--quiet` | bool | `false` | Only output IDs |
| `--server` | string | `http://localhost:8181` | mahresources server URL (env: MAHRESOURCES_URL) |
## Output

Object with ok=true, name and purged

## Exit Codes

0 on success; 1 on any error

## See Also

- [`mr plugin disable`](./disable.md)
- [`mr plugin install`](./install.md)
- [`mr plugin purge-data`](./purge-data.md)
