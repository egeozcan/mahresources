---
title: mr plugin install
description: Install a plugin from a git repository
sidebar_label: install
---

# mr plugin install

Install a plugin from a git repository. The server fetches the repository
with its own `git`, checks that `plugin.lua` is at the repository root (or in
`--subdir`), refuses symbolic links and trees over 100 MB or 10,000 files,
and adds the plugin under the name its `plugin.lua` declares. A name that
another plugin already uses is refused.

The plugin is installed disabled. Enable it with `plugin enable`, which is
where its permissions are granted, exactly as for a plugin placed in the
plugin directory by hand.

`--ref` decides what counts as a newer version later:

- empty: the repository's default branch, followed to its newest commit;
- a branch: that branch, followed to its newest commit;
- a version tag such as `v1.2.0`: newer version tags (pre-releases are skipped);
- a full commit id: pinned, never offered an update.

The URL scheme must be one the server allows (`PLUGIN_GIT_SCHEMES`, https only
by default) and the URL may not contain credentials. For a private repository
over https, the server operator sets a token for its host in
`PLUGIN_GIT_TOKENS`; the URL stays plain. Administrator only.

## Usage

```bash
mr plugin install <repository-url>
```

Positional arguments:

- `<repository-url>`


## Examples

**Install from the default branch**

```bash
mr plugin install https://github.com/owner/mah-plugin.git
```

**Install a release and follow newer release tags**

```bash
mr plugin install https://github.com/owner/mah-plugin.git --ref v1.2.0
```

**Install a plugin that lives in a folder of a larger repository**

```bash
mr plugin install https://github.com/owner/plugins.git --subdir plugins/weather
```


## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--ref` | string | `` | Branch, tag or full commit id (default: the repository's default branch) |
| `--subdir` | string | `` | Folder of plugin.lua inside the repository (default: its root) |
### Inherited global flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Output raw JSON |
| `--no-header` | bool | `false` | Omit table headers |
| `--page` | int | `1` | Page number for list commands (default page size: 50) |
| `--quiet` | bool | `false` | Only output IDs |
| `--server` | string | `http://localhost:8181` | mahresources server URL (env: MAHRESOURCES_URL) |
## Output

Object with ok=true, name, version and source (url, ref, track, subdir, installedCommit, installedVersion, installedAt)

## Exit Codes

0 on success; 1 on any error

## See Also

- [`mr plugin enable`](./enable.md)
- [`mr plugin check-updates`](./check-updates.md)
- [`mr plugin update`](./update.md)
- [`mr plugin uninstall`](./uninstall.md)
