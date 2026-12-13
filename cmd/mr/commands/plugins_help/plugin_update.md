---
outputShape: Object with ok=true and update (name, version, previousVersion, commit, enabled, warning)
exitCodes: 0 on success; 1 on any error, including an update that needs approval
relatedCmds: plugin check-updates, plugin enable, plugin uninstall
---

# Long

Apply the update `plugin check-updates` found for a git-installed plugin.

A disabled plugin only has its files replaced. An enabled plugin is stopped
and started again on the new version straight away, with no server restart.
Work the old version was running is stopped, as on `plugin disable`.

If the new version asks for more than was approved when the plugin was
enabled (a new capability, a new or wider network allowlist, private network
addresses, a raised API version, or no manifest at all), the update is
refused, nothing changes, and the new permissions are printed. Review them and
re-run with `--confirm-permissions` and the `--commit` that was printed, so
the approval covers only the version you reviewed. New or changed commands
need `--confirm-commands` as well, as on `plugin enable`.

If the new version fails to load, the previous version, its files and its
recorded consent are restored, and the command exits non-zero saying so. If
the new version needs a setting that is not filled in yet, it is installed and
left disabled with a warning. Administrator only.

# Example

  # Apply an update that asks for nothing new
  mr plugin update weather

  # Approve the new permissions of the version you reviewed
  mr plugin update weather --commit 3eec5cc21f6a4c0b8e1d2f3a4b5c6d7e8f9a0b1c --confirm-permissions

  # mr-doctest: a plugin that was not installed from git has no update to apply
  ! mr plugin update test-actions 2>/dev/null
