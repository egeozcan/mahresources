# Install and update plugins from git repositories

An administrator can install a plugin from a git repository, see when that
repository has a newer version, and apply it. Applying an update swaps the
files and, if the plugin was running, activates the new version in place with
no restart. An update that asks for more than the operator consented to is held
until the operator approves the new permissions.

## What exists already

- `PluginManager` discovers `<plugin-path>/<dir>/plugin.lua` once at startup.
  `pm.discovered` is "immutable after construction" and read without a lock.
- Consent: `plugin_system.Grants` is stored in `PluginState.GrantsJSON` when an
  operator enables a plugin. `CompareGrants(consented, manifest)` returns a
  `GrantDelta` (new capabilities, new hosts, dropped allowlist, private hosts,
  raised api_version, lost manifest, new or changed commands), and
  `enforceConsent` refuses a load that exceeds the record. Commands carry a
  separate acknowledgement (`confirm_commands`, `CommandConfirmationError`).
- Dependencies are checked only when a plugin loads; nothing calls across
  plugins at run time.

The update prompt reuses `CompareGrants` and `GrantDelta`. There is no second
permission model.

## Decisions (defaults; flagged for review)

1. **Git through the system `git` binary**, not go-git. No new Go module. The
   Docker image gains `apk add git`. When `git` is missing, the install form
   says so and the update checker stays idle.
2. **What counts as an update** is decided by the ref given at install:
   - no ref: track the remote's default branch, recorded by name;
   - a branch: an update is a new head commit on that branch;
   - a tag: an update is the highest semver tag above the installed one.
     Pre-release tags are ignored. Non-semver tags are not followed;
   - a full commit SHA: pinned, never offered an update.
3. **Updates are applied by the operator**, one click per plugin. A background
   check runs every 24 hours (first run 5 minutes after boot) and there is a
   "Check for updates" button. Nothing auto-applies.
4. **Allowed URL schemes** default to `https` only. `-plugin-git-schemes`
   (`PLUGIN_GIT_SCHEMES`) widens it, e.g. `https,ssh` for private repos. Tests
   use `file`. URLs with embedded credentials (`user:token@`) are refused so a
   token is never stored or shown.
5. **Installed plugins arrive disabled.** Enabling stays the consent gesture
   that it is today, with the Access section and the command confirmation.
6. **Uninstall** is offered only for git-installed plugins, and only while they
   are disabled. It removes the files and the source record and keeps
   `PluginState` (settings, KV), which "Purge Data" already removes.

## Behaviour

### Install: `POST /v1/plugin/install` (`url`, optional `ref`, optional `subdir`)

1. Validate: scheme in the allowlist, no userinfo, URL not starting with `-`,
   `ref` and `subdir` against a strict grammar (no `..`, no leading `-`).
2. `git ls-remote` resolves `ref` to branch, tag or SHA (and the default
   branch when empty).
3. Shallow clone (`--depth 1 --no-recurse-submodules`, hooks disabled, no
   system/global git config, `GIT_TERMINAL_PROMPT=0`, 2 minute timeout) into
   `<plugin-path>/.mah-staging/<random>/`.
4. Validate the tree: `plugin.lua` at the root (or `subdir`), no symlinks, at
   most 100 MB and 10,000 files. Remove `.git`.
5. Read the header with the same code discovery uses. Refuse when the name is
   invalid, already discovered, or `<plugin-path>/<name>` exists.
6. Rename into `<plugin-path>/<name>/`, add to the manager's discovered set
   (refusing dependency cycles), create the `PluginState` row (disabled) and a
   `PluginSource` row.

Discovery skips directories whose name starts with `.`, so staging and backup
trees are never discovered.

### Check: background every 24h, and `POST /v1/plugin/check-updates` (optional `name`)

For each `PluginSource`: `ls-remote`, pick the target commit per decision 2.
Equal to the installed commit clears the candidate. Otherwise, if the target
differs from the recorded candidate or its staged tree is gone, shallow-clone it
into staging, validate as in install, read its header and record candidate
commit, ref and version. A clone whose header names a different plugin is
recorded as an error, not a candidate. Errors are kept per source and shown.

### Show

The manage page:

- an "Install from git" form at the top, and a "Check for updates" button;
- a Source line on git-installed cards: URL, tracked ref, installed version and
  short commit, last checked, last error;
- "Update available: v1.3.0 (abc1234)" with an Update button;
- when the plugin is enabled and `CompareGrants(storedConsent, candidate)` is
  not empty, the update block lists what is new in the same words as the Access
  section (`GrantDelta`) and the button reads "Approve new permissions and
  update". Changed commands show the existing command confirmation text and
  need their own acknowledgement.

The admin menu's "Manage Plugins" link shows the number of available updates,
from an in-memory count the checker maintains (no query per page).

`GET /v1/plugins/manage` gains `source` and `update` objects per plugin, the
update carrying the structured delta.

### Update: `POST /v1/plugin/update` (`name`, `confirm_permissions`, `confirm_commands`)

Serialized per plugin with install and uninstall.

1. Re-validate the staged candidate (re-clone if missing) and re-read its header.
2. If the plugin is enabled, compute the delta against stored consent. Non-empty
   without `confirm_permissions` → 409 with the delta. Changed commands without
   `confirm_commands` → 409 with the commands, as enable does today. Nothing on
   disk changes.
3. Rename the live dir to `<plugin-path>/.mah-previous/<name>/`, the candidate
   into place, and replace the discovered entry (same name required).
4. Disabled plugin: done. Enabled plugin: tear down the running generation
   without the dependents refusal (a reload, since dependencies are only checked
   at load), then enable through `SetPluginEnabledWithOptions`, which records
   the new consent. Running actions and commands of the old generation are
   stopped exactly as on disable.
5. On failure to load: restore the previous consent record, swap the
   directories back, restore the discovered entry, re-enable the old version,
   and report "update failed and was rolled back: <reason>".
6. On success: record the installed commit and version, clear the candidate,
   delete the backup, write an audit log entry.

### Uninstall: `POST /v1/plugin/uninstall` (`name`)

Refused unless git-installed and disabled. Removes the discovered entry, the
directory and the `PluginSource` row.

## Model

`PluginSource`: `PluginName` (unique), `RepoURL`, `Ref`, `TrackKind`
(`branch`/`tag`/`commit`), `Subdir`, `InstalledCommit`, `InstalledVersion`,
`InstalledAt`, `CandidateCommit`, `CandidateRef`, `CandidateVersion`,
`LastCheckedAt`, `LastError`. AutoMigrate; no change to `PluginState`.

## Code layout

- `plugingit/` (new, leaf package): scheme/URL/ref validation, `LsRemote`,
  `Clone`, tree validation, semver comparison. Depends on nothing internal.
- `plugin_system/manager.go`: lock around `discovered`; `InspectPluginDir`,
  `AddDiscoveredPlugin`, `ReplaceDiscoveredPlugin`, `RemoveDiscoveredPlugin`,
  `ReloadTeardown` (disable without the dependents refusal); skip dot dirs.
- `application_context/plugin_source_context.go`: install, check, update,
  uninstall, the checker goroutine, the update count.
- `server/api_handlers/plugin_api_handlers.go`, `routes.go`,
  `routes_openapi.go`, `authz_policy.go` (`isSystemPath`), MCP safety classes
  (install/update/uninstall `destructive`, check-updates `mutating`).
- `templates/managePlugins.tpl`, context provider, menu badge.
- `cmd/mr`: `plugin install <url> [--ref] [--subdir]`, `plugin check-updates
  [name]`, `plugin update <name> [--confirm-permissions] [--confirm-commands]`,
  `plugin uninstall <name>`, with `plugins_help/*.md`.
- Docs: `docs/architecture/plugin-git-sources.md`, `configuration.md` rows,
  docs-site plugin-system page.

## Success criteria and verification

- [x] Baseline: Go unit, E2E browser + CLI on SQLite before any change.
- [x] `plugingit` tests against local repos (`file` scheme): branch, tag and
  SHA resolution; default branch; semver pick ignores pre-release and
  non-semver; credentials, `-` prefix, `..` and bad schemes refused; symlink and
  size limits refused.
- [x] Manager tests: added plugin is listed and enables; replace requires same
  name; remove refuses an enabled plugin; dot dirs are not discovered; reload of
  a dependency with an enabled dependent succeeds.
- [x] Context tests: install yields a disabled plugin and a source row; name
  collision refused; check finds a new branch commit and a new tag; update of an
  enabled plugin with no new permissions makes the new version live without
  restart and leaves consent equal; update adding a capability returns the delta
  and changes nothing on disk; confirmed, the new version is live and consent
  widened; changed commands need `confirm_commands`; a new version whose
  `init()` fails rolls back to the old version, old consent, old files; update
  of a disabled plugin only swaps files; uninstall refuses an enabled plugin.
- [x] After an update, a restart loads the new version (consent on record
  matches it).
- [x] API tests: editor, user and guest get 403 on install, check, update and
  uninstall under `-auth`; MCP catalog builds with the new routes classified.
- [x] E2E browser: install from a local repo through the form, enable, push v2
  with a new capability, check for updates, see the badge and the permission
  prompt, approve, see v2 running; a no-new-permission update applies on one
  click. Axe scan of the manage page with an update pending.
- [x] E2E CLI: install, check-updates, update (409 then confirmed), uninstall.
- [x] Postgres: Go api tests and E2E on Postgres.
- [x] Docs updated; `./mr docs lint` and `check-examples` pass.

## Out of scope

Auto-applying updates, private repos over https with credentials, signature
verification of commits or tags, rollback to an arbitrary older version,
installing from archives.

## Review

Implemented as planned, with these differences and findings:

- Approval is bound to the reviewed commit: `confirm_permissions` and
  `confirm_commands` require `commit`, and the update is refused with
  `ErrPluginUpdateCandidateChanged` when it no longer names the staged
  candidate. Without this, a check between review and click could swap what
  gets approved.
- An update whose new version declares a required setting that is not filled
  in is installed and left disabled, with a warning, instead of failing to
  start and rolling back.
- Stopping the running version continues when its VM is already gone (a
  quarantined command runtime returns an error from disable but leaves
  nothing running).
- The E2E CLI spec found `mr plugin check-updates` printing its status lines
  to stderr through cobra's `cmd.Printf`; they now go to stdout.
- `mr plugins list` prints `null` with no plugins installed. That predates
  this branch and is left alone.

Five review rounds (pi, gpt-6.2-sol at high) until a round had no P0 or P1.
What they changed beyond the plan:

- Approval binds the commit and an `approval` token fingerprinting the delta
  and commands shown; `mr plugin update` gained `--approval`.
- The candidate's grants are recorded at check time and must match on every
  later read, including in place after the swap (a plugin.lua can vary what
  it declares, for example by reading its own path from an `error()` message).
- The card's Enable button and the command confirmation form carry
  fingerprints of what they displayed, so a page left open across an update
  cannot grant permissions or commands it never showed.
- Enable, disable and settings saves refuse while the same plugin updates,
  and an update refuses while it is being enabled or disabled; a first
  attempt with a global lock broke the manager's own overlap semantics.
- Fetches are capped at 300 MB and 30,000 entries while they run, git runs in
  its own process group, a subdirectory path may not cross a symlink, and
  ls-remote runs outside any repository around the server.
- The source row is written before the new version starts and restored first
  on rollback; boot recovery uses it to settle an interrupted swap.

Rejected, with reasons: a rollback restart making the updating admin the
schedule owner (same as any admin enable); a candidate's top-level Lua
exhausting memory during a check and a non-returning `init()` hanging an
enable (the existing trust model for installed plugins; follow-ups).

Final runs at cdb879f7: Go unit on SQLite and Postgres pass; E2E on SQLite
3371 passed (the one CLI failure was this branch's spec edited mid-run, and it
passes on rebuilt binaries); E2E on Postgres 3377 passed, 5 flaky, and one
template-revisions failure that passes alone (27/27).

## Pre-merge review and verification

- [x] Verify file ownership across two restarts, a later check and a
  hand-installed replacement. A stale record must never move or delete the
  replacement. A retained backup must never replace a recorded install or
  overwrite the next staged candidate.
- [x] Test a failed state read, a disabled checker with pending updates, and
  independent approval of changed commands. Keep the shared update request
  and response in contracts.
- [x] Show missing settings after reload, describe tag tracking accurately,
  and let the operator review a changed or re-fetched candidate.
- [x] Repeat review, run Go, browser and CLI tests on SQLite and Postgres,
  and verify the combined tree before pushing master to both remotes.

### Pre-merge review results

The first pass reproduced two P1s. A retained backup could undo a later
check at boot, and a stale source record could overwrite or remove a
manual installation. The installer now marks each tree with its commit
and checks both the directory and the record. The follow-up reviews found
no P0 or P1. The fixes also preserve a previous candidate on a failed
database write, let an interrupted uninstall finish, and keep a dependency
running when the update cannot restart it.

The combined tree passed Go on SQLite and the Postgres MRQL and API suites,
2,877 JavaScript tests, and two runs of the focused Go race tests. SQLite
browser and CLI tests had 3,413 passes, one pass on retry and five skips.
The full Postgres browser and CLI run at 047fd439 had 3,384 passes, one
pass on retry and four skips. On the combined tree, three runs of the
Git plugin scenarios and section visibility checks on Postgres passed
all 51 tests with retries disabled. The three SQLite cases that needed a
retry across the baseline and merged runs passed all nine repeats.
CLI and MRQL skill regeneration, OpenAPI validation and the CSS scan passed.
