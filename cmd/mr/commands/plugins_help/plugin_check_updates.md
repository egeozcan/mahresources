---
outputShape: Object with ok=true and plugins, each with name, source, updateAvailable and, when true, candidate (commit, ref, version)
exitCodes: 0 on success; 1 on any error
relatedCmds: plugin update, plugin install, plugins list
---

# Long

Look for newer versions of git-installed plugins: every one, or only the
named plugin. A newer version is fetched and staged on the server so its
permissions can be reviewed, and nothing is applied. The server also checks
on its own every `PLUGIN_UPDATE_INTERVAL` (24 hours by default).

A failure to reach a repository is recorded on that plugin and reported
here, not as a non-zero exit. A newer version whose `plugin.lua` declares a
different name is not offered as an update. A name that was not installed
from git exits non-zero. Administrator only.

# Example

  # Check every git-installed plugin
  mr plugin check-updates

  # Check one plugin
  mr plugin check-updates weather

  # mr-doctest: with no git-installed plugins, the check succeeds and lists nothing
  mr plugin check-updates --json | jq -e '.ok == true and (.plugins | length) == 0'
