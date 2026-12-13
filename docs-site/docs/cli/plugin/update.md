---
title: mr plugin update
description: Apply the available update of a git-installed plugin
sidebar_label: update
---

# mr plugin update

Apply the update `plugin check-updates` found for a git-installed plugin.

A disabled plugin only has its files replaced. An enabled plugin is stopped
and started again on the new version straight away, with no server restart.
Work the old version was running is stopped, as on `plugin disable`.

If the new version asks for more than was approved when the plugin was
enabled (a new capability, a new or wider network allowlist, private network
addresses, a raised API version, or no manifest at all), the update is
refused, nothing changes, and the new permissions are printed with the command
to re-run. Review them and re-run it: it adds `--confirm-permissions`, the
`--commit` of the version and an `--approval` token for exactly what was
printed. If what the update asks for changes before you re-run (a newer
version is found, or the recorded consent changes), the token no longer
matches and the update is refused. Check `mr plugins list` for the current
candidate. Running `mr plugin update <name>` without approval flags prints
the current review when approval is required and applies the update immediately
otherwise. New or changed commands need `--confirm-commands` as on `plugin enable`.

If the new version fails to load, the previous version, its files and its
recorded consent are restored, and the command exits non-zero saying so. If
the new version needs a setting that is not filled in yet, it is installed and
left disabled with a warning. If another enabled plugin depends on this one,
that update is refused until you disable the dependent plugin. Administrator only.

## Usage

```bash
mr plugin update <name>
```

Positional arguments:

- `<name>`


## Examples

**Apply an update that asks for nothing new**

```bash
mr plugin update weather
```

**Approve the new permissions of the version you reviewed**

```bash
mr plugin update weather --commit 3eec5cc21f6a4c0b8e1d2f3a4b5c6d7e8f9a0b1c --approval 9f2c4e1ab7d03c5e8a6b2f1d4c7e9a0b3d5f7e1c2a4b6d8f0e3c5a7b9d1f2e4a --confirm-permissions
```


## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--commit` | string | `` | Commit of the update you reviewed; required with --confirm-permissions or --confirm-commands |
| `--approval` | string | `` | Approval token the refusal printed for what you reviewed; required with --confirm-permissions or --confirm-commands |
| `--confirm-permissions` | bool | `false` | Approve the new permissions the update asks for |
| `--confirm-commands` | bool | `false` | Acknowledge new or changed commands the update declares |
### Inherited global flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Output raw JSON |
| `--no-header` | bool | `false` | Omit table headers |
| `--page` | int | `1` | Page number for list commands (default page size: 50) |
| `--quiet` | bool | `false` | Only output IDs |
| `--server` | string | `http://localhost:8181` | mahresources server URL (env: MAHRESOURCES_URL) |
## Output

Object with ok=true and update (name, version, previousVersion, commit, enabled, warning)

## Exit Codes

0 on success; 1 on any error, including an update that needs approval

## See Also

- [`mr plugin check-updates`](./check-updates.md)
- [`mr plugin enable`](./enable.md)
- [`mr plugin uninstall`](./uninstall.md)
