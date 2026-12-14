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

- runs with the parent environment minus every `GIT_*` variable (compared
  case-insensitively, for Windows) and `SSH_ASKPASS` (git runs it for
  credentials even with prompts off), plus `GIT_CONFIG_NOSYSTEM=1` and
  `GIT_CONFIG_GLOBAL=/dev/null`, so no host `insteadOf` rule or credential
  helper can redirect or authenticate a fetch.
  `TestFetchIgnoresHostGitConfig` plants a global `insteadOf` and checks the
  fetch is not redirected. `HOME` and `XDG_CONFIG_HOME` point at a new empty
  directory per call: git before 2.32 reads `~/.gitconfig` despite
  `GIT_CONFIG_GLOBAL`, and libcurl reads `~/.netrc`
  (`TestTheAccountsNetrcIsIgnored`); `NETRC`, a netrc path libcurl 8.16+
  reads, is dropped. ssh finds `~/.ssh` through the password database, not
  `$HOME`, so ssh keys keep working, and `GIT_SSH_COMMAND` hands ssh the
  server's own `HOME` and `XDG_CONFIG_HOME` back (or unsets the latter) for
  an `ssh_config` that names them (`TestSSHGetsTheServersOwnHome`). That
  prefix hides `ssh` from git's variant detection, which would then fall back
  to the "simple" variant and refuse a port for a wrapper without `-G`, so
  `GIT_SSH_VARIANT=ssh` is set (`TestSSHWithAnExplicitPortReachesSSH`);
- sets `GIT_ALLOW_PROTOCOL` to the operator's schemes. Git applies it to every
  transport it opens, including redirects and submodule URLs, so the
  allowlist does not rest on `ValidateURL` alone;
- sets `GIT_TERMINAL_PROMPT=0` and `ssh -o BatchMode=yes`: nothing prompts;
- when the URL is `https://` on a host with a `PLUGIN_GIT_TOKENS` entry
  (`forURL`; `:443` and case normalized), passes that one token, and no other,
  as `-c credential.https://<host>.helper=<shell function>` (and for
  `<host>:443` too, for older git that compares hosts literally). In a fetch
  only the `fetch` step gets it; `init`, `checkout` and `rev-parse` do not
  (`TestFetchFromAPrivateRepositoryWithAToken` records it per call). A call for any
  other URL holds no token, so a redirect from another host into a token host
  is not answered (`TestARedirectIntoATokenHostGetsNoToken`,
  `TestEachCallCarriesOnlyItsOwnHostsToken`). The function answers
  `get` with `$MAH_PLUGIN_GIT_USER_<i>` / `$MAH_PLUGIN_GIT_TOKEN_<i>`, which
  are set only in git's environment (any inherited `MAH_PLUGIN_GIT_*` is
  dropped first), so the token is never in a process's argv
  (`TestTokenIsNeverInGitArguments`). Git asks a helper only after a 401 and
  matches `credential.<url>` against the server it is talking to, so the token
  goes only to its host over https: `TestATokenIsOnlyGivenToItsOwnHost`,
  `TestATokenDoesNotFollowARedirectToAnotherHost` and
  `TestATokenIsNeverSentOverPlainHTTP` run git against a local `git
  http-backend` behind Basic auth, and each fails if the helper is left
  unscoped. Also per token host: `http.https://<host>.followRedirects=false`,
  because git does follow a redirect issued after authentication and only
  libcurl decides whether the credentials go along (the redirect test fails
  without it, before and after auth). An empty `credential.helper` comes first
  and clears earlier helpers, since git before 2.32 ignores
  `GIT_CONFIG_GLOBAL` and would hand a working token to a `store` helper in
  `~/.gitconfig`. The environment filter compares names case-insensitively
  (Windows). A call that carries a token also drops `SHELLOPTS`, `BASHOPTS`,
  `BASH_ENV`, `ENV` and `PS4`, so the helper cannot be made to trace its token
  to stderr (a tokenless call keeps them, for ssh wrappers). Stderr has the
  token, raw and as a Basic authorization value, replaced (including a copy
  cut off at the 8 KiB stderr cap) before it becomes an error, which is stored in `last_error`. `http.<url>.extraHeader` was rejected: it is sent before any
  challenge. `Credential` prints without its token;
- passes `core.hooksPath=/dev/null`, `submodule.recurse=false`,
  `fetch.recurseSubmodules=false`, `transfer.fsckObjects=true`;
- puts `--` before the URL, and `ValidateURL` refuses a leading `-`, `::`
  (remote-helper syntax such as `ext::`), whitespace, and credentials in the
  URL. A token in the URL would be stored in `PluginSource.RepoURL` and shown on
  the page;
- runs in a new empty directory when it has no repository of its own (the
  `ls-remote` listing), with `GIT_CEILING_DIRECTORIES` at that directory's
  parent, so a checkout around the server's working directory cannot lend its
  `.git/config` (`TestLsRemoteIgnoresTheWorkingDirectorysRepository`);
- is bounded at 2 minutes, with stdout capped. On Unix git runs in its own
  process group and cancelling kills the group, so transport, pack and helper
  processes go with it; `WaitDelay` is 5 seconds, so anything that still holds
  git's output pipes cannot hold the call past the timeout.

A fetch is `init` (with `--object-format=sha256` when the commit id is 64
characters, so SHA-256 repositories fetch) + `fetch --depth 1 --no-tags <url> <refs/heads/x | refs/tags/x | sha>`
+ `checkout --detach FETCH_HEAD`, then `.git` is deleted. Fetching the full ref
name means a branch and a tag of the same name cannot be confused, and
`ResolveInstall` refuses that ambiguity outright.

While the fetch and checkout run, the destination's size is polled every 250
ms, and git is stopped once it passes `MaxFetchBytes` (300 MB, objects and
checkout together) or `MaxFetchFiles` (30,000 entries, against running out of
inodes); both are checked once more when they finish
(`TestFetchStopsAtTheSizeLimit`, `TestFetchStopsAtTheFileLimit`). A background check therefore cannot fill the
disk the live plugins share before `ValidateTree` sees the tree.

A plugin folder inside the repository is checked component by component with
`Lstat`: a symlink at any level, not only the last, is refused. Otherwise
`sub` linking outside the checkout would make `sub/inner` a directory elsewhere
on disk, which install would then move into the plugin root
(`TestInstallRefusesASubdirectoryReachedThroughASymlink`).

`ValidateTree` refuses symbolic links (a plugin's `public/` is served over
HTTP), special files, more than 10,000 files or 100 MB.

## Where files live

- Installed: `<plugin-path>/<name>/`, with `<name>` from the plugin's own
  header. The directory is named after the plugin so the next boot's discovery
  finds the same plugin under the same name.
- The installer writes the fetched commit ID to a reserved `.mah-source` file
  in the plugin directory. A checkout that already contains that name is
  refused. The marker travels with the directory across renames. It identifies
  the tree for recovery and distinguishes a Git install from a hand-placed
  plugin with the same name. It does not verify local edits to other files.
  Listing, checking, updating and uninstalling a Git install require the
  expected directory and marker. An uninstall retry can finish cleanup when
  the files are already gone.
- Staging: `<plugin-path>/.mah-staging/` (fetch holders and
  `candidate-<name>-<commit>`). Backup during an update:
  `<plugin-path>/.mah-previous/<name>`. Both sit on the plugin directory's file
  system so the swaps are renames. Discovery skips every dot directory, so
  neither is ever discovered (`TestDiscoverySkipsDotDirectories`).
- Before discovery at boot, `recoverInterruptedPluginUpdates` settles a backup
  left by an update that stopped part way. With the plugin's own directory
  missing (stopped between the two renames), a backup matching the installed
  commit goes back. With both present, the backup matching the installed
  commit and the live directory matching the candidate (swapped but never
  recorded), the new tree goes back to staging and the backup into place, so
  files and record agree. With the recorded install live, the
  backup is kept: the new version may not have started before the crash, and
  the next update replaces the backup anyway. On a first boot this runs
  before the migrations. Without a source row the directories are left alone
  (`TestInterruptedUpdateIsRecoveredBeforeDiscovery`,
  `TestAnUnrecordedSwapIsUndoneAtBoot`,
  `TestRetainedPluginBackupCannotUndoALaterCheck`).

## Versions

`PluginSource.TrackKind` is fixed at install from what the operator typed
(`plugingit.ResolveInstall`):

- empty or a branch: `branch`; newer means the head commit differs;
- a tag: `tag`. For a semver tag, newer is the highest non-pre-release semver
  tag above the installed one, and `Ref` moves forward with each update. For a
  non-semver tag, newer is the same tag at another commit;
- a full commit id: `commit`, never newer. A full commit id always pins, even
  when a branch or tag carries the same name.

Among tags naming the same version (`1.3.0` and `v1.3.0`), the larger name
wins, so repeated checks of an unchanged remote pick the same tag
(`TestLatestPicksDeterministicallyAmongTagsOfOneVersion`).

## Check

`CheckPluginUpdates` lists the remote, asks `Latest`, and stages a newer
version as `candidate-<name>-<commit>` after validating it and reading its
header. A candidate whose header names another plugin is an error on the row,
never a candidate: it would inherit this plugin's settings, data and consent.
The row also records `CandidateGrants`, the fingerprint of the grants the
candidate declared when it was staged.

The result is written under the service lock and only if
`InstalledCommit` is unchanged since the check began and no other check of the
plugin started after it (an in-memory sequence per plugin). Without the first,
a check that started before an update finished would record the version just
installed as an available update; without the second, a slow check would
replace a newer candidate with its older find
(`TestASlowCheckDoesNotOverwriteANewerCandidate`).
Callers receive the current saved rows even when another check superseded
theirs. A replacement keeps the previous tree until the database write
succeeds. If the write fails, the check returns an error and the earlier
candidate stays available. A higher version tag at the same commit reuses
the files and updates the candidate ref.

## Update

Under the service lock:

1. An approval names a commit. `commit`, `confirm_permissions` or
   `confirm_commands` with a commit other than the staged candidate is refused
   (`ErrPluginUpdateCandidateChanged`), so approving what the page showed cannot
   apply something a later check staged.
2. The staged tree is validated and its header read again; what is applied is
   what is checked. Its grants must still match `CandidateGrants`, and the
   preview applies the same test before showing a delta. `plugin.lua` runs to
   declare itself and could answer differently on each read; without this, the
   operator could approve one answer and the update apply another
   (`TestACandidateDeclaringSomethingElseLaterIsRefused`).
3. If the plugin is enabled (in the database or in the manager),
   `CompareGrants(storedConsent, candidate)` decides. A plugin with no record
   uses its current manifest as the record, because that is what it was
   grandfathered with. A widening other than commands needs
   `confirm_permissions`; new or changed commands need `confirm_commands`, which
   keeps the separate command acknowledgement enable already has. Otherwise
   `PluginUpdateConsentError` (409) and nothing has changed on disk. The
   confirmations also need `approval`, the token the preview and the 409 give:
   a fingerprint of the commit, the delta and the commands shown. The commit
   alone does not pin what is asked for, since the delta also depends on the
   consent on record, which can change between review and click; a token that
   no longer matches is refused with `ErrPluginUpdateCandidateChanged`
   (`TestAnApprovalDoesNotCoverALargerDeltaForTheSameCommit`).
4. A new required setting with no value, counting the stored values and the
   new version's own defaults (not the old version's): the update is applied and the plugin left disabled with a
   warning, because settings can only be filled in for the version that is
   installed. If another running plugin depends on this one, the ordinary
   disable refusal applies instead. The operator must disable the dependents
   before applying an update that cannot restart the plugin.
5. The running version is stopped first (`setPluginEnabled(false)`
   with the unexported `forReload`, which uses `DisablePluginForReload` and so
   skips the "something depends on it" refusal: dependencies are only checked
   at load, nothing calls across plugins at run time). Its command work is
   revoked like any disable. If that disable reports an error after the VM is
   already gone (a quarantined command runtime), the update continues; only a
   version still running stops it.
6. If the plugin's directory is missing and a backup exists (a rollback that
   could not move it back), the backup is put back first; otherwise the stale
   backup is removed (`TestAnUpdateRestoresAMissingInstallFromItsBackup`).
   Rename live to backup, candidate to live, read the header again in place,
   `ReplaceDiscoveredPlugin`. The header in place must declare exactly the
   grants the staged one did: `plugin.lua` runs to declare itself and can tell
   where it runs from (its path is the chunk name `error()` reports), so a file
   could declare less in staging than once installed. A difference is a failure
   of this step (`TestUpdateWhoseManifestChangesWithItsPathIsRolledBack`).
7. Record the update on the source row (installed commit and version, ref,
   candidate cleared), before the new version starts.
8. Enable through `setPluginEnabled(true)`, which records consent for the new
   manifest. This is the consent step: either nothing widened, or the operator
   approved it in step 3.
9. Any failure from step 6 on rolls back: the source row and the consent
   record are written back first (the consent verbatim, empty included), then
   the new tree returns to staging (so the candidate stays reviewable), the
   backup returns to live, the old discovered entry is restored, and the old
   version is enabled again. If that restart fails, the error says so rather
   than reporting a clean rollback.

The order of 5 and 6 is deliberate: the old generation stops before its files
move, so nothing it does in its last moments reads the new tree.

The row is written before the enable, and restored before the files during a
rollback. Recovery matches the recorded commits to both trees. A later check
can stage another candidate while the backup is still present, so the presence
of a candidate alone does not identify an unfinished swap. A crash between
step 5 and step 8 leaves the plugin disabled in the database with files and
record agreeing; it does not leave a widened consent.

After an update the consent record matches the files, so the next boot loads
the new version (`TestUpdateRestartPicksTheNewVersion`).

## Install and leftover state

Install writes the source row, then moves the plugin into place, then adds it
to the discovered set; a failure undoes all three. A crash after the row leaves
either a row with no files, which the next install of that name replaces
(`TestInstallReplacesARecordLeftWithoutFiles`), or files with their row, which
the next boot discovers as installed from git. The other order could leave
files with no row, which neither install (name taken) nor uninstall (not from
git) would touch.

Install sets `PluginState.Enabled` to false before it moves the plugin into
place. A state row can outlive its plugin (a directory removed by hand, without
a purge), and left enabled it would start the newly installed plugin at the
next boot without an enable; doing it first means a crash in between cannot
leave that state behind (`TestInstallOverALeftoverEnabledStateArrivesDisabled`).

## The enable forms

The card's Enable button posts `grants_fingerprint`, the `GrantsFingerprint`
of the permissions the card displayed, and an enable whose fingerprint differs
from what the plugin declares now is refused with
`ErrPermissionsChangedSinceReview` (409). Updates make that possible: another
admin can replace a disabled plugin's files while the page is open, and the
stale button would otherwise grant the new version's permissions
(`TestAStaleEnableFormIsRefused`).

The enable confirmation page posts the same field and `commands_fingerprint`,
the `CommandsFingerprint` of the commands it displayed. An enable whose fingerprint
differs from what the plugin declares now is refused with
`ErrCommandsChangedSinceReview` (an HTML request is sent back to a fresh
confirmation page; JSON gets 409). Updates make that possible: another admin
can replace a disabled plugin's files while a confirmation page is open
(`TestAStaleCommandConfirmationIsRefused`). `mr plugin enable
--confirm-commands` does not send a fingerprint and keeps its earlier behavior.

## Uninstall

Refused unless the plugin has a `PluginSource` row and is disabled. It takes
the same per-plugin marker as an update, so no enable starts between its checks
and the removal of the files (`TestUninstallDuringAnEnableIsRefused`).
`RemoveDiscoveredPlugin` refuses a plugin that is loaded or loading. Uninstall
renames the owned directory to `.mah-staging/removing-<name>` before recursive
deletion. A retry can finish deleting a partially removed tree even if its
commit marker is gone. Uninstall also removes a backup the plugin left in `.mah-previous`, which boot
recovery would otherwise put back as a plugin placed by hand
(`TestUninstallRemovesALeftoverBackup`). With `purge`, KV data and the
state row are deleted before the source row, so a failed purge leaves a
git-installed plugin that a retry can finish. Settings, consent and KV data
stay unless `purge` is set, so a reinstall under the same
name finds them; that is the operator's choice, since only an administrator can
install.

## Concurrency

One process-wide mutex in the service (`pluginSourceService.mu`) serializes
install, update, uninstall and the final write of each check. These are rare
operator actions; a lock per plugin would buy nothing. The network part of a
check runs outside it. The service is a pointer on the context, so the per-call
context clones share the lock and the update count.

Enable and disable do not take that lock. An update reads whether the plugin
is enabled, then swaps its files, and an enable in between would start the old
version over files about to change. Per-plugin markers (`busyMu`) keep the two
apart without serializing plugins against each other: an enable or disable
through `SetPluginEnabledWithOptions` is refused with
`ErrPluginUpdateInProgress` while that plugin is updating, and an update is
refused with `ErrPluginStateChangeInProgress` (409) while an enable or disable
of it is in flight, or while the manager reports an enable in flight
(`TestEnableDuringAnUpdateIsRefused`, `TestUpdateDuringAnEnableIsRefused`).
Like the manager's `ErrEnableInProgress` and `ErrLoadInProgress`, these refuse
rather than wait. The update calls the unexported `setPluginEnabled`, which
skips the markers. `SavePluginSettings` takes the same marker, since it
validates against the installed version's declarations
(`TestSavingSettingsDuringAnUpdateIsRefused`).

The background checker's stop function waits at most 10 seconds: a check can
be waiting for the service lock behind an update, which is only as quick as the
plugin's `init()`.

The menu badge reads `PluginUpdateCount`, an atomic refreshed at startup
(including when the interval is zero) and after each check, update and
uninstall, so no page render queries for it.

## Tests

- `plugingit/plugingit_test.go`: URL, ref and folder validation; ls-remote
  parsing (annotated tags peeled); resolution of branch, tag, commit and default
  branch; `Latest` for each kind; fetch by branch, tag and commit; scheme
  refusal; host and working-directory git config ignored; the fetch size limit;
  tree validation.
- `plugin_system/discovery_runtime_test.go`: dot directories, add, name
  collision, cycle refusal, replace, remove of an enabled plugin, reload of a
  dependency under an enabled dependent.
- `application_context/plugin_source_context_test.go`: the whole chain against
  local repositories and a real manager, including approval binding, rollback
  and restart.
- `server/api_tests/forbidden_page_test.go`: the four routes are admin-only.
- `e2e/tests/cli/cli-plugin-git.spec.ts`: `mr plugin install`,
  `check-updates`, `update` (refused, wrong commit, approved, one-step) and
  `uninstall` on a server of its own.
- `e2e/tests/plugins/plugin-git-install.spec.ts`: install, enable, permission
  prompt (with an axe scan), approve, one-click update, rollback message,
  uninstall, on a server of its own with `PLUGIN_GIT_SCHEMES=file` and a
  temporary plugin directory (`StartServerOptions.pluginPath`).
