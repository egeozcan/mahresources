# Plugins installed from git

An administrator installs a plugin from a git repository, sees when the
repository has a newer version, and applies it. This note records how that is
built, the invariants it keeps, and the tests that pin them. Operator docs are
in `docs-site/docs/features/plugin-system.md` ("Installing from Git").

## Pieces

| Piece | Where | Owns |
|---|---|---|
| `plugingit` | `plugingit/plugingit.go` | Running the system `git`: URL, ref and folder validation, `ls-remote`, shallow fetch, tree validation, semver order, "what is the newest version" (`Latest`). Knows nothing about plugins beyond `plugin.lua`. |
| Discovered set | `plugin_system/discovery_runtime.go` | `InspectPluginDir`, `AddDiscoveredPlugin`, `ReplaceDiscoveredPlugin`, `RemoveDiscoveredPlugin`, `DisablePluginForReload`. `pm.discovered` is guarded by `discoveredMu`; it was immutable until this feature. |
| Service | `application_context/plugin_source_context.go` | Install, check, update, uninstall, the background checker and the update count. |
| Record | `models.PluginSource` | Repository, followed ref and kind, installed commit and version, the staged candidate, last check and error. A plugin without a row was placed by hand. |
| HTTP | `server/api_handlers/plugin_source_api_handlers.go` | `/v1/plugin/{install,check-updates,update,uninstall}`, all in `isSystemPath`. |

## Running git

The binary, not go-git: no new Go module, at the cost of needing `git` on the
host (the Docker image installs it; `PluginGitStatus` reports its absence and
the page says so).

Every invocation:

- runs with the parent environment minus every `GIT_*` variable, plus
  `GIT_CONFIG_NOSYSTEM=1` and `GIT_CONFIG_GLOBAL=/dev/null`, so no host
  `insteadOf` rule or credential helper can redirect or authenticate a fetch.
  `TestFetchIgnoresHostGitConfig` plants a global `insteadOf` and checks the
  fetch is not redirected;
- sets `GIT_ALLOW_PROTOCOL` to the operator's schemes. Git applies it to every
  transport it opens, including redirects and submodule URLs, so the
  allowlist does not rest on `ValidateURL` alone;
- sets `GIT_TERMINAL_PROMPT=0` and `ssh -o BatchMode=yes`: nothing prompts;
- passes `core.hooksPath=/dev/null`, `submodule.recurse=false`,
  `fetch.recurseSubmodules=false`, `transfer.fsckObjects=true`;
- puts `--` before the URL, and `ValidateURL` refuses a leading `-`, `::`
  (remote-helper syntax such as `ext::`), whitespace, and credentials in the
  URL. A token in the URL would be stored in `PluginSource.RepoURL` and shown on
  the page;
- is bounded at 2 minutes, with stdout capped.

A fetch is `init` + `fetch --depth 1 --no-tags <url> <refs/heads/x | refs/tags/x | sha>`
+ `checkout --detach FETCH_HEAD`, then `.git` is deleted. Fetching the full ref
name means a branch and a tag of the same name cannot be confused, and
`ResolveInstall` refuses that ambiguity outright.

`ValidateTree` refuses symbolic links (a plugin's `public/` is served over
HTTP), special files, more than 10,000 files or 100 MB.

## Where files live

- Installed: `<plugin-path>/<name>/`, with `<name>` from the plugin's own
  header. The directory is named after the plugin so the next boot's discovery
  finds the same plugin under the same name.
- Staging: `<plugin-path>/.mah-staging/` (fetch holders and
  `candidate-<name>-<commit>`). Backup during an update:
  `<plugin-path>/.mah-previous/<name>`. Both sit on the plugin directory's file
  system so the swaps are renames. Discovery skips every dot directory, so
  neither is ever discovered (`TestDiscoverySkipsDotDirectories`).

## Versions

`PluginSource.TrackKind` is fixed at install from what the operator typed
(`plugingit.ResolveInstall`):

- empty or a branch: `branch`; newer means the head commit differs;
- a tag: `tag`. For a semver tag, newer is the highest non-pre-release semver
  tag above the installed one, and `Ref` moves forward with each update. For a
  non-semver tag, newer is the same tag at another commit;
- a full commit id: `commit`, never newer.

## Check

`CheckPluginUpdates` lists the remote, asks `Latest`, and stages a newer
version as `candidate-<name>-<commit>` after validating it and reading its
header. A candidate whose header names another plugin is an error on the row,
never a candidate: it would inherit this plugin's settings, data and consent.

The result is written under the service lock and only if
`InstalledCommit` is unchanged since the check began. Without that, a check
that started before an update finished would record the version just installed
as an available update.

## Update

Under the service lock:

1. An approval names a commit. `commit`, `confirm_permissions` or
   `confirm_commands` with a commit other than the staged candidate is refused
   (`ErrPluginUpdateCandidateChanged`), so approving what the page showed cannot
   apply something a later check staged.
2. The staged tree is validated and its header read again; what is applied is
   what is checked.
3. If the plugin is enabled (in the database or in the manager),
   `CompareGrants(storedConsent, candidate)` decides. A plugin with no record
   uses its current manifest as the record, because that is what it was
   grandfathered with. A widening other than commands needs
   `confirm_permissions`; new or changed commands need `confirm_commands`, which
   keeps the separate command acknowledgement enable already has. Otherwise
   `PluginUpdateConsentError` (409) and nothing has changed on disk.
4. A new required setting with no value: the update is applied and the plugin
   left disabled with a warning, because settings can only be filled in for the
   version that is installed.
5. The running version is stopped first (`SetPluginEnabledWithOptions(false)`
   with the unexported `forReload`, which uses `DisablePluginForReload` and so
   skips the "something depends on it" refusal: dependencies are only checked
   at load, nothing calls across plugins at run time). Its command work is
   revoked like any disable. If that disable reports an error after the VM is
   already gone (a quarantined command runtime), the update continues; only a
   version still running stops it.
6. Rename live to backup, candidate to live, `ReplaceDiscoveredPlugin`.
7. Enable through `SetPluginEnabledWithOptions(true)`, which records consent
   for the new manifest. This is the consent step: either nothing widened, or
   the operator approved it in step 3.
8. Any failure from step 6 on rolls back: the new tree returns to staging (so
   the candidate stays reviewable), the backup returns to live, the old
   discovered entry is restored, the old consent record is written back
   verbatim (empty included), and the old version is enabled again.

The order of 5 and 6 is deliberate: the old generation stops before its files
move, so nothing it does in its last moments reads the new tree.

A crash between step 5 and step 7 leaves the plugin disabled in the database
with the new files on disk (or, before step 6, the old). It does not leave a
widened consent.

After an update the consent record matches the files, so the next boot loads
the new version (`TestUpdateRestartPicksTheNewVersion`).

## Uninstall

Refused unless the plugin has a `PluginSource` row and is disabled.
`RemoveDiscoveredPlugin` refuses a plugin that is loaded or loading. Settings,
consent and KV data stay unless `purge` is set, so a reinstall under the same
name finds them; that is the operator's choice, since only an administrator can
install.

## Concurrency

One process-wide mutex in the service (`pluginSourceService.mu`) serializes
install, update, uninstall and the final write of each check. These are rare
operator actions; a lock per plugin would buy nothing. The network part of a
check runs outside it. The service is a pointer on the context, so the per-call
context clones share the lock and the update count.

The menu badge reads `PluginUpdateCount`, an atomic refreshed after each check,
update and uninstall, so no page render queries for it.

## Tests

- `plugingit/plugingit_test.go`: URL, ref and folder validation; ls-remote
  parsing (annotated tags peeled); resolution of branch, tag, commit and default
  branch; `Latest` for each kind; fetch by branch, tag and commit; scheme
  refusal; host git config ignored; tree validation.
- `plugin_system/discovery_runtime_test.go`: dot directories, add, name
  collision, cycle refusal, replace, remove of an enabled plugin, reload of a
  dependency under an enabled dependent.
- `application_context/plugin_source_context_test.go`: the whole chain against
  local repositories and a real manager, including approval binding, rollback
  and restart.
- `server/api_tests/forbidden_page_test.go`: the four routes are admin-only.
- `e2e/tests/plugins/plugin-git-install.spec.ts`: install, enable, permission
  prompt (with an axe scan), approve, one-click update, rollback message,
  uninstall, on a server of its own with `PLUGIN_GIT_SCHEMES=file` and a
  temporary plugin directory (`StartServerOptions.pluginPath`).
