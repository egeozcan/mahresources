---
sidebar_position: 10
title: Plugin System
---

# Plugin System

Lua-based plugins extend Mahresources with custom actions, hooks, pages, JSON API endpoints, and menu items. Plugins run in sandboxed VMs, are discovered automatically from a configurable directory, and can be enabled or disabled at runtime.

## Configuration

| Flag | Env Variable | Default | Description |
|------|-------------|---------|-------------|
| `-plugin-path` | `PLUGIN_PATH` | `./plugins` | Directory to scan for plugin subdirectories |
| `-plugins-disabled` | `PLUGINS_DISABLED=1` | `false` | Disable the plugin system entirely |
| `-plugin-git-schemes` | `PLUGIN_GIT_SCHEMES` | `https` | URL schemes plugins may be installed from with git: any of `https`, `ssh`, `http`, `git`, `file` |
| (none, environment only) | `PLUGIN_GIT_TOKENS` | (none) | Access tokens for private repositories over `https`: comma-separated `host=token` or `host=user:token` entries. See [Private repositories](#private-repositories) |
| `-plugin-update-interval` | `PLUGIN_UPDATE_INTERVAL` | `24h` | How often git-installed plugins are checked for a newer version; `0` turns the background check off |
| `-plugin-schedule-tick` | `PLUGIN_SCHEDULE_TICK` | `30s` | How often the plugin scheduler looks for due work; bounds the resolution of every plugin schedule |
| `-plugin-command-path` | `PLUGIN_COMMAND_PATH` | startup `PATH` snapshot | Trusted absolute directories searched for declared command executables |
| `-plugin-command-staging-path` | `PLUGIN_COMMAND_STAGING_PATH` | data directory or private temporary root | OS-backed command exchange/import root, exclusively leased by one active server process |
| `-plugin-command-run-quota` | `PLUGIN_COMMAND_RUN_QUOTA` | `8589934592` (8 GiB) | Sampled per-run exchange and import-temp quota |
| `-plugin-command-staging-quota` | `PLUGIN_COMMAND_STAGING_QUOTA` | `53687091200` (50 GiB) | Sampled deployment-wide staging quota |
| `-plugin-command-exchange-retention` | `PLUGIN_COMMAND_EXCHANGE_RETENTION` | `168h` | Retention for terminal, unleased exchange folders |
| `-plugin-command-output-retention` | `PLUGIN_COMMAND_OUTPUT_RETENTION` | `720h` | Retention for output tails; durable runs and import maps remain |

## Plugin Discovery

At startup, the plugin manager scans the plugin directory for subdirectories containing a `plugin.lua` file. Discovery is sorted alphabetically for deterministic load order.

```
plugins/
+-- my-plugin/
|   +-- plugin.lua
+-- another-plugin/
    +-- plugin.lua
```

During discovery, a temporary Lua VM executes only the top-level code of `plugin.lua` (not `init()`) to read the `plugin` global table for metadata and settings. The temporary VM is then closed.

Directories whose names start with `.` are skipped. The git installer keeps its staging and backup trees in `.mah-staging/` and `.mah-previous/` inside the plugin directory.

## Installing from Git

An administrator can install a plugin from a git repository, from the **Install from git** panel at the top of the management page, `POST /v1/plugin/install`, or `mr plugin install`. The server needs the `git` binary on its `PATH`; the Docker image includes it. Without it, the panel says that installing from git is unavailable.

1. The server fetches the repository with a shallow clone and finds `plugin.lua` at its root, or in the folder you name.
2. It stops the fetch if the repository takes more than 300 MB on disk. It refuses the plugin's folder if the path to it passes through a symbolic link, or if the folder contains a symbolic link or a special file, or holds more than 10,000 files or 100 MB.
3. It reads the plugin's name from `plugin.lua` and installs the files at `<plugin-path>/<name>/`, without the `.git` directory. A name another plugin already uses is refused.
4. The plugin is installed **disabled**. Enabling it is where its permissions are granted, as for any plugin.

The installer reserves `.mah-source` in the plugin's root directory to record the Git commit. Leave that filename out of the repository and keep the installed file when backing up or restoring the plugin. If the file is absent or disagrees with the database, the manager hides Git actions for that directory to protect manually installed files.

The branch, tag or commit you give decides what counts as a newer version:

| You give | The plugin follows | An update is |
|---|---|---|
| nothing | the repository's default branch | a new commit on that branch |
| a branch name | that branch | a new commit on that branch |
| a version tag such as `v1.2.0` | newer version tags | the highest `MAJOR.MINOR.PATCH` tag above the installed one; pre-release tags are skipped |
| a tag that is not a version | that tag | the tag moving to another commit |
| a full commit id | nothing | never; the plugin is pinned |

Only the URL schemes in `-plugin-git-schemes` are allowed, `https` by default. A URL that contains credentials (`https://user:token@host/...`) is refused, so a token is never stored or shown. The server's fetches ignore the host's git configuration and `~/.netrc`, run no hooks, never fetch submodules, and never prompt, so a repository that needs a password fails unless a token is configured for its host.

### Private repositories

Give the server an access token for the repository's host in `PLUGIN_GIT_TOKENS`, then install from the plain `https://` URL:

```bash
PLUGIN_GIT_TOKENS=github.com=github_pat_xxx ./mahresources
```

- Each entry is `host=token` or `host=user:token`, separated by commas. The host is a host name with an optional port (`git.example.com:8443`), without a scheme or path. `host` and `host:443` are the same host. Without a user name the server sends `x-access-token`, which GitHub accepts with a token. A host that checks the user name needs `host=user:token`.
- A token is offered only when the repository URL is `https://` on its own host, and only after that server asks for credentials, so public repositories on the same host are still fetched without it. It is never sent over `http`. Git does not follow redirects for any repository, public or private, on a host that has a token, so a repository that was renamed or moved on that host must be installed again from its new URL: disable the plugin, uninstall it without ticking **Also delete its settings and data**, install it from the new URL, and enable it.
- The token is not stored in the database or shown on the page, and is removed from git's error messages. There is no command-line flag for it, because other users on the machine could read a flag in the process list. The server removes the variable from its own environment after reading it, so the programs it starts do not inherit it.
- For GitHub, a fine-grained personal access token with read-only **Contents** permission on the plugin repositories is enough. Update checks use the same token, so a token that expires or is revoked makes the checks fail until it is replaced.
- A malformed entry, an empty token or a host given twice stops the server at startup.
- With Docker Compose, add `PLUGIN_GIT_TOKENS` to the service's `environment:` list, and recreate the container after changing it.

A private repository can also be reached over `ssh` once that scheme is allowed, with a key the server's account already has. The server's `~/.ssh/known_hosts` must already list the host, because nothing prompts to accept a new host key. The Docker image does not include an ssh client.

### Updates

The server checks every git-installed plugin for a newer version every `-plugin-update-interval` (24 hours by default), and the management page has **Check for updates** buttons. A check fetches the newer version and keeps it staged so its permissions can be shown; it never applies anything. The **Plugins** menu shows how many updates are available, and the plugin's card shows the new version.

Applying an update is always a click (or `mr plugin update`):

- **A disabled plugin** has its files replaced. Enabling it afterwards shows what it will be granted.
- **An enabled plugin** is stopped and started again on the new version straight away, with no restart. Work the old version was running is stopped as on disable.
- **New permissions.** If the new version asks for more than you consented to when you enabled the plugin, by the rules in [Consent](./plugin-permissions.md#consent), the card lists what is new and the button reads **Approve and update**. Nothing changes until you approve. The approval names the exact commit you reviewed and exactly what the card listed, so it cannot carry over to a newer version a later check finds, or cover more than was shown if the recorded consent changes in the meantime. In that case the update is refused and the card shows what it asks for now. New or changed [server commands](#declared-server-commands) need their own acknowledgement, as on enable.
- **A version that fails to load** is rolled back: the previous files, the previous consent record and the previous version running again. The card says the update failed and why, and the update stays available to retry.
- **A new required setting.** If the new version needs a setting that is not filled in, it is installed and left disabled, with a warning. If other enabled plugins depend on this one, disable them first. You can enable them again once you have saved the missing settings and restarted the updated plugin.
- A newer version whose `plugin.lua` declares a different name is not offered as an update; the check records the reason on the card.

A git-installed plugin can be **uninstalled** once it is disabled. Its files are deleted; its settings and stored data are kept unless you tick **Also delete its settings and data**. A plugin placed in the plugin directory by hand cannot be uninstalled from the page.

## Plugin Metadata

Every plugin declares a global `plugin` table:

```lua
plugin = {
    name = "image-processor",
    version = "1.0.0",
    description = "Processes images using external APIs"
}
```

| Field | Required | Description |
|-------|----------|-------------|
| `name` | Yes | Plugin identifier, shown on the plugin management page and used in URLs (`/plugins/<name>/...`). Navigation shows `label` instead when the plugin sets one. Must match `^[a-z][a-z0-9_-]{0,49}$`. `block` and `manage` are reserved (they are route words under `/v1/plugins/`), and a plugin using one fails to load |
| `label` | No | Display name shown in the Plugins menu, page headers, breadcrumbs and the `/plugins` directory, 1 to 60 characters with no control characters. An invalid label is ignored with a logged warning. See [Plugin label](./plugin-hooks.md#plugin-label) |
| `version` | No | Version string |
| `description` | No | Short description |
| `settings` | No | Array of setting definitions |
| `api_version` | No | Declares a permission manifest. See [Plugin Permissions](./plugin-permissions.md) |
| `capabilities` | No | The `mah` modules to install. Requires `api_version` |
| `optional_capabilities` | No | `mah` modules the plugin can do without. Requires `api_version`. See [Optional capabilities](./plugin-permissions.md#optional-capabilities) |
| `network` | No | Outbound host allowlist. Requires `api_version` |
| `commands` | No | Fixed server-command declarations. Requires `api_version` and the `commands` capability |
| `download_limits` | No | Per-domain pacing for this plugin's own `mah.download.submit` jobs. Requires `api_version` |
| `allow_private_hosts` | No | Permission to reach private addresses. Requires `api_version` |
| `dependencies` | No | Plugin names that must be enabled first. Requires `api_version` |
| `min_app_version` | No | Recorded and displayed, never enforced. Requires `api_version` |

The name is validated at discovery: lower case, starting with a letter, up to 50 characters of `a-z`, `0-9`, `-` and `_`. It is a URL segment in every menu href and the prefix of every shortcode the plugin registers, so a name outside that grammar is skipped with a warning rather than loaded. Two directories declaring the same name are both skipped, because the name is what a plugin's enabled state, settings and KV namespace belong to.

A plugin that declares `api_version` receives only the capabilities it lists -- plus what those imply, and the handful of modules every plugin gets. If it also declares `network`, its outbound requests are confined to those hosts; **declaring no `network` means any public host**, which is the broadest policy rather than the narrowest. It may also declare `download_limits` to throttle only its own `mah.download.submit` jobs by domain; those limits grant no new capability and do not affect other users or plugins. A plugin that declares no `api_version` at all is **legacy**: it keeps the full `mah` surface, with a warning. Legacy is not an exemption from the network rules. See [Plugin Permissions](./plugin-permissions.md) for the capability list, the consent model, and the three network layers.

## Declared server commands

A command-bearing plugin declares a fixed argv template. This is an argv list,
not a command-line string: Mahresources launches the executable directly and
never invokes a shell.

```lua
plugin = {
    name = "media-fetcher",
    version = "1.0.0",
    api_version = 1,
    capabilities = { "commands", "db:write" },
    commands = {
        {
            name = "download",
            argv = {
                "yt-dlp",
                "--ignore-config",
                "--paths", "{{exchange_dir}}",
                "-o", "{{output_template}}",
                "--format", "{{format}}",
                "--no-playlist",
                "--no-directories",
                "--cookies", "cookies.txt",
                "--", "{{url}}",
            },
            inputs = { "cookies.txt" },
            timeout = 7200,
            sensitive_params = { "url" },
        },
    },
}
```

Each declaration has these fields:

| Field | Required | Contract |
|---|---|---|
| `name` | Yes | Unique command slug within the plugin |
| `argv` | Yes | Nonempty list of literal arguments and whole-element placeholders |
| `timeout` | No | Seconds after spawn; defaults to 3600 and is capped at 86400 |
| `sensitive_params` | No | Parameter names redacted from stored params and argv; order does not affect identity |
| `inputs` | No | At most 4 file names the command may be given contents for; a leading dot is refused, and order does not affect identity |

The first `argv` element (the executable) must be a literal basename: no slash, backslash,
`..`, leading dash or placeholder. It is resolved only from the operator's
`PLUGIN_COMMAND_PATH`. A placeholder must occupy its whole argv element;
`"--output={{name}}"` is invalid. Every plugin-filled placeholder must have a
nonempty string value at submission. `{{exchange_dir}}` is host-filled and
reserved, so supplying that key is an error. A run accepts at most 32 parameters,
8 KiB per value and 64 KiB in aggregate.

Changing a command's name, positional argv, timeout, sensitive parameter set or
declared input file names changes manifest identity and requires fresh operator
consent. Put variable data after a fixed option, and terminate option parsing
with a literal `--` where the program supports it. The yt-dlp example also uses
`--ignore-config` so an operator config file cannot silently add behavior, pins
output with `--paths`, forbids playlists and directories, and names the one file
it may be handed the contents of. The separate plugin must still reject absolute
paths, separators and `..` in its operator-supplied output template.

### Supplied input files

A declaration that lists `inputs` may be given those files' contents for one run;
the host writes them into the run's private exchange folder just before the
process starts, and the program reads them from its working directory. The names
are consented to at enable time; the contents are not shown to the operator and
are not reviewable, because the operator consents to the names only. Supplied
contents are written as regular files owned by the service account, at mode
0600, and are never stored in any record: the run row, the admin history and
`mah.fs.runs()` show the names and byte counts only.

A supplied file can be read back with `mah.fs.read` and removed with
`mah.fs.discard` or `mah.fs.discard_run`, which is what a program that rewrites
its input in place (yt-dlp refreshing a cookie jar) makes useful. It otherwise
stays in the exchange folder until that folder is swept, which is 7 days by
default unless the plugin discards it earlier — so a credential handed to a run
this way lives in the staging root for up to that window, including after a
plugin disable that dropped the completion callback. Cancelling a run while it
is still queued leaves no file, because the runner observes that cancellation
before it writes anything — but cancelling is not a way to remove a supplied
credential: once the host has begun preparing the run, the files it staged stay
until the plugin discards them or the folder is swept.

The name rules are the exchange file-name rules plus one: a name may not begin
with a dot, so the files common tools read without being asked (`.netrc`,
`.gitconfig`, `.env`) cannot be supplied at all. Names and limits are declared
and enforced; a name the declaration does not list is refused before anything
durable exists. The host cannot verify that a declared input is actually
referenced by the program's argv, so that stays part of the review.

Commands are trusted service-account processes, not extensions of the Lua
sandbox. Read [Plugin Permissions](./plugin-permissions.md#trusted-server-commands)
before enabling one and [`mah.commands` / `mah.fs`](./plugin-lua-api.md#mahcommands-and-mahfs----declared-server-commands)
before authoring one.

## Plugin Lifecycle

1. **Discovery** -- Plugin directory is scanned at startup. Metadata and settings are read from each `plugin.lua`.
2. **State check** -- The database is queried for previously enabled plugins. Those plugins are enabled automatically.
3. **Enable** -- A full Lua VM is created with safe libraries. `plugin.lua` is executed, then `init()` is called (if defined). Hooks, actions, injections, pages, menus, and API endpoints registered during `init()` become active.
4. **Run** -- The plugin responds to hooks, serves pages, and executes actions.
5. **Disable** -- All hooks, injections, block types, pages, menus, actions, and API endpoints are removed. A running async handler is stopped at its next step and its job ends `interrupted` with the reason that the plugin was disabled. In-flight async work is waited for, bounded at 5 seconds, after which the VM is closed once that work stops. Disabling is refused while another enabled plugin depends on this one.

## Plugin Settings

Settings are defined in the `plugin.settings` table and appear in the management UI when the plugin is selected.

```lua
plugin = {
    name = "my-plugin",
    settings = {
        { name = "api_key", type = "password", label = "API Key", required = true },
        { name = "model", type = "select", label = "Model", options = {"fast", "quality"}, default = "fast" },
        { name = "max_size", type = "number", label = "Max Size", default = 1024 },
        { name = "enabled", type = "boolean", label = "Feature Enabled", default = true },
        { name = "prefix", type = "string", label = "Output Prefix", default = "processed_" }
    }
}
```

### Setting Types

| Type | Validation | UI Element |
|------|-----------|------------|
| `string` | Required check only | Text input |
| `password` | Required check only | Password input |
| `boolean` | Must be boolean | Checkbox |
| `number` | Must be numeric | Number input |
| `select` | Must match one of `options` | Dropdown |

Required settings must be configured before the plugin can be enabled.

A `password` setting is a secret the plugin's code receives. Every occurrence of
its value is replaced with `[redacted]` in what the server itself shows or stores
from the plugin's work: a job's title, progress, failure reason, result and
timeline, the jobs panel, an action's answer, error messages, `mah.log` entries,
and the server's log lines about a plugin's errors, failed loads and refused
requests. It is not removed from what the plugin itself sends to the person using
it, such as its pages, blocks, shortcodes or API responses: a plugin is trusted
code, and what it chooses to show is its own. An action's or schedule's id is
not redacted either: it is part of the plugin's code, and naming one after the
plugin's own key is the plugin's choice. The redaction knows the setting's current
value; after changing a key, revoke the old one where it was issued, because
work that started with the old key is not redacted of it.

### Reading Settings at Runtime

```lua
local api_key = mah.get_setting("api_key")
local max_size = mah.get_setting("max_size")
```

Returns the setting value with the correct Lua type (string, number, boolean), or `nil` if not set.

## State Persistence

Plugin enabled/disabled state and settings are stored in the database (`PluginState` table). This means:
- Plugins that were enabled before a restart are re-enabled automatically
- Settings survive server restarts
- Settings live outside the plugin directory. For Git installations, keep the `.mah-source` file with the plugin files.

## Management UI

![Plugin management page](/img/plugin-management.png)

Navigate to the plugin management page to see all discovered plugins with their name, version, description, and current state (enabled/disabled). From this page:

- Enable or disable individual plugins
- Configure plugin settings
- Review the capabilities, network allowlist, and dependencies the plugin declares
- Open or close the plugin to group-limited accounts
- Inspect its schedules and run one now
- Inspect one-shot deferred downloads submitted by `mah.download.submit`
- Purge its stored data
- Open its generated documentation page
- Install a plugin from a git repository, check for updates, apply one, and uninstall a git-installed plugin (see [Installing from Git](#installing-from-git))

## Management API

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/v1/plugins/manage` | List all discovered plugins with state |
| `POST` | `/v1/plugin/enable` | Enable a plugin (form: `name`) |
| `POST` | `/v1/plugin/disable` | Disable a plugin (form: `name`) |
| `POST` | `/v1/plugin/settings` | Save settings (query: `name`, JSON body: key-value pairs) |
| `POST` | `/v1/plugin/purge-data` | Purge all KV store data for a disabled plugin (form: `name`) |
| `POST` | `/v1/plugin/scopedAccess` | Allow or refuse group-limited accounts per plugin (form: `name`, `allowed`). See [Plugin Permissions](./plugin-permissions.md) |
| `GET` | `/v1/plugin/schedules` | List recorded plugin schedules. See [`mah.schedule`](./plugin-lua-api.md#mahschedule----recurring-work) |
| `POST` | `/v1/plugin/schedule/run` | Run one schedule now; answers once the run has started, or 409 when it could not start within 10 seconds or the account it runs as may not run it |
| `GET` | `/v1/plugin/scheduled-downloads` | List one-shot deferred downloads for a plugin |
| `POST` | `/v1/plugin/scheduled-downloads/cancel` | Cancel a pending deferred download |
| `POST` | `/v1/plugin/install` | Install a plugin from git, disabled (form: `url`, optional `ref`, `subdir`) |
| `POST` | `/v1/plugin/check-updates` | Look for newer versions of git-installed plugins (form: optional `name`) |
| `POST` | `/v1/plugin/update` | Apply an available update (form: `name`; to approve new permissions also `commit`, the `approval` token from the 409 or the card, `confirm_permissions`, and `confirm_commands` for changed commands). Answers 409 with `newPermissions` and `approval` when approval is needed |
| `POST` | `/v1/plugin/uninstall` | Uninstall a disabled git-installed plugin (form: `name`, optional `purge`) |

### Enable a Plugin

```bash
curl -X POST http://localhost:8181/v1/plugin/enable \
  -d "name=image-processor"
```

Required settings must be saved before enabling. If required settings are missing, the enable request fails with `400 Bad Request` and a single-message JSON body, `{"error": "missing required settings: [...]"}` (not the structured multi-error `{"errors": [...]}` format used by entity validation).

### Save Settings

```bash
curl -X POST "http://localhost:8181/v1/plugin/settings?name=image-processor" \
  -H "Content-Type: application/json" \
  -d '{
    "api_key": "sk-abc123",
    "model": "quality"
  }'
```

Only keys declared in `plugin.settings` are persisted; unknown keys are ignored.

## Key-Value Storage

Plugins have access to a persistent key-value store via the `mah.kv` module. Each plugin's data is scoped by plugin name -- plugins cannot read or write another plugin's keys.

```lua
mah.kv.set("last_run", "completed")
local last = mah.kv.get("last_run")
mah.kv.delete("last_run")
local keys = mah.kv.list("prefix_")
```

Values are JSON-serialized before storage and deserialized on read, up to 8 MB per key. For a key that a later call into the plugin, or the same plugin in another process, may have written since it was read, `mah.kv.compare_and_set` writes only while the stored value is still the one that was read. See the [`mah.kv` reference](./plugin-lua-api.md#mahkv----key-value-storage).

### Purging Plugin Data

To purge all KV data for a plugin, disable the plugin first, then call the purge endpoint:

```bash
curl -X POST http://localhost:8181/v1/plugin/purge-data \
  -d "name=image-processor"
```

The plugin must be disabled before purging. The management UI also has a **Purge Data** button on the plugin detail view for disabled plugins.

## Lua VM Sandboxing

Each enabled plugin runs in an isolated Lua VM with restricted libraries.

**Allowed**: `base`, `table`, `string`, `math`, `coroutine`

**Blocked**: `os`, `io`, `debug`, `package`

**Removed base functions**: `dofile`, `loadfile`, `load`, `loadstring`

Every VM that executes a `plugin.lua` opens the same libraries and removes the same base functions: the discovery-time one that reads metadata at startup, the enable-time one, and the one that parses settings. That is deliberate, so a plugin cannot tell which run it is in and declare a different manifest to each. Discovery still executes the top-level code of every `plugin.lua` on disk, enabled or not, so only place trusted files in the plugin directory.

Each VM has a mutex ensuring single-threaded access. All calls into the VM (hooks, actions, page handlers) acquire this lock.
