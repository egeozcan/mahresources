---
outputShape: Object with ok=true, name, version and source (url, ref, track, subdir, installedCommit, installedVersion, installedAt)
exitCodes: 0 on success; 1 on any error
relatedCmds: plugin enable, plugin check-updates, plugin update, plugin uninstall
---

# Long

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

# Example

  # Install from the default branch
  mr plugin install https://github.com/owner/mah-plugin.git

  # Install a release and follow newer release tags
  mr plugin install https://github.com/owner/mah-plugin.git --ref v1.2.0

  # Install a plugin that lives in a folder of a larger repository
  mr plugin install https://github.com/owner/plugins.git --subdir plugins/weather

  # mr-doctest: a URL scheme the server does not allow is refused
  ! mr plugin install file:///tmp/not-allowed-here 2>/dev/null
