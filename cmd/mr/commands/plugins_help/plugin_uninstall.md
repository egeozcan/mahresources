---
outputShape: Object with ok=true, name and purged
exitCodes: 0 on success; 1 on any error
relatedCmds: plugin disable, plugin install, plugin purge-data
---

# Long

Remove a plugin that was installed from git: its files and its git source
record. The plugin must be disabled first. A plugin placed in the plugin
directory by hand is refused; remove its folder instead.

Its settings, recorded consent and stored key/value data are kept, so a
reinstall under the same name finds them. `--purge` deletes them too.
Administrator only.

# Example

  # Uninstall and keep settings and data
  mr plugin uninstall weather

  # Uninstall and delete everything the plugin stored
  mr plugin uninstall weather --purge

  # mr-doctest: a plugin placed in the plugin directory by hand is refused
  ! mr plugin uninstall test-actions 2>/dev/null
