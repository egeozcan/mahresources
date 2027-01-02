---
sidebar_position: 13
title: Plugin Lua API Reference
---

# Plugin Lua API Reference

The `mah` module is assembled from the capabilities the plugin's manifest declares. A module or function the plugin was not granted is absent rather than stubbed: reaching into an ungranted module fails with `attempt to index a non-table object(nil)`, and calling an ungranted function with `attempt to call a non-function object`. Only `mah.json`, `mah.util`, `mah.log`, `mah.html_escape`, `mah.sleep`, `mah.abort`, `mah.doc`, `mah.get_setting` and `mah.vm_contended` are always installed. [Plugin Permissions](./plugin-permissions.md) lists which capability installs which module.

## VM Sandboxing

Each plugin runs in an isolated Lua VM.

**Allowed libraries**: `base`, `table`, `string`, `math`, `coroutine`

**Blocked libraries**: `os`, `io`, `debug`, `package`

**Removed base functions**: `dofile`, `loadfile`, `load`, `loadstring`

Each VM has a mutex. All calls (hooks, actions, page handlers, HTTP callbacks) acquire this mutex, ensuring single-threaded execution within a single plugin. Different plugins run in separate VMs and can execute concurrently.

## mah.commands and mah.fs -- Declared server commands

These modules exist only with the `commands` capability. The plugin manifest must
also declare every runnable command; see [Declared server commands](./plugin-system.md#declared-server-commands).
`mah.fs.create_resource` and `mah.fs.set_resource_thumbnail` are installed only
when the plugin also has `db:write`. All command and filesystem calls are
refused inside `mah.db.transaction`.

The modules stay installed while the host command runtime is quarantined by a
busy staging lease or a recovery blocker. Calls then return `nil`, an error
containing `plugin command runtime is unavailable`, and a third value,
`{unavailable = true, retry_after = <seconds>}`. `retry_after` is the whole
seconds until the host next checks whether it can recover the runtime (a check
is not a promise that recovery succeeds then); it is absent when no check is
scheduled, as while the server stops or when the database is bound to another
staging root. Any other refusal returns only
`nil` and the error. Quarantined recovery retries automatically, and `/logs`
records the reason and healing. Once it succeeds, calls begin working without a
plugin reload. Do not retry in a tight Lua loop; a route should tell its caller
to try later instead:

```lua
local run_id, err, info = mah.commands.run("download", params)
if info and info.unavailable then
    ctx.status(503) -- temporarily unavailable, not a bad request
    ctx.json({ error = err, retry_after = info.retry_after })
    return
elseif err then
    ctx.status(400)
    ctx.json({ error = err })
    return
end
```

### Start a command

```lua
local run_id, err = mah.commands.run("download", {
    url = "https://example.com/watch?v=123",
    output_template = "%(title)s [%(id)s].%(ext)s",
    format = "bestvideo*+bestaudio/best",
}, function(result)
    -- Keep this callback cheap: list, queue imports, and discard only.
end)
```

```lua
-- Supply a file the command reads from its working directory. The name must be
-- declared by the command; the host writes the contents before the process
-- starts and never stores them.
local run_id, err = mah.commands.run("fetch_video", {
    url = "https://example.com/watch?v=123",
}, nil, {
    inputs = {
        ["cookies.txt"] = "# Netscape HTTP Cookie File\n.youtube.com\tTRUE\t/\tTRUE\t0\tSID\t...\n",
    },
})
```

```
mah.commands.run(name, params [, callback] [, options]) -> run_id | nil, error
```

`name` must be a command slug declared by this plugin. `params` is a string-to-
string table: at most 32 entries, at most 8 KiB each and 64 KiB in aggregate.
A value replaces one complete argv element; it is never split, quoted or parsed
by Mahresources. Every placeholder must be supplied and nonempty, and the
host-filled `exchange_dir` key cannot be overridden.

The acting account needs a role that may write. With authentication on, a call
made while a guest is viewing a page, shortcode or slot, or from a completion
callback whose account was since deleted or disabled, returns `nil, error` and
records no run. With authentication off, and from `init`, there is no such check.

The fourth argument is an optional options table whose only key is `inputs`: a
string-to-string table of declared input file names to contents. The callback
stays the third argument, so supplying files without one reads
`mah.commands.run(name, params, nil, { inputs = ... })`. A name the command's
declaration does not list, a name that is not a plain file name, a leading dot,
more than four files, more than 256 KiB in one file or 512 KiB together, and any
unknown options key are all refused with `nil, error` before anything durable
exists. A zero-byte value writes a zero-byte file; supplying nothing writes
nothing, and the two are different. The contents are never stored in a run
record: the durable row and `mah.fs.runs()` show the declared names and the
bytes supplied, and the bytes themselves live only in the run's exchange folder
until it is swept, unless the plugin discards them earlier. See
[Declared server commands](./plugin-system.md#declared-server-commands).

The optional completion callback runs at most once and receives:

```lua
{
    ok = true | false,
    exit_code = 0 | nil,
    error = "message" | nil,
    run_id = "durable-run-id",
}
```

Delivery is at-most-once. A disabled plugin or process restart can drop the
callback; the durable result remains in `mah.fs.runs()` and administrator
command history. The callback holds the plugin's exclusive VM lock and shares
the five-minute async callback budget. It should only call `mah.fs.list`, queue
`mah.fs.create_resource` work and discard files. `create_resource` returns after
queueing; the byte transfer runs on the host import pool outside the VM lock, so
plugin pages remain responsive.

A run whose turn comes while the deployment's job budget (`-max-job-concurrency`)
is full, or while six command runs and imports are still active in the same server
process, stays `queued`, keeps its place, and starts when there is room; so does a
queued import. A server stop before then interrupts it, as it does any queued run.

Command run statuses are exactly `queued`, `running`, `succeeded`, `failed`,
`cancelled` and `interrupted`. Timeout, a nonzero exit, spawn failure and quota
failure are `failed`; operator or plugin-disable cancellation is `cancelled`;
restart, shutdown and lost dispatch are `interrupted`. There is no command pause
or retry operation: submit a new run for a new attempt.

### Report progress from a command

A command can report progress to its Job by printing lines on **stdout** that
start with `::mah-progress ` followed by one JSON object. The object takes the
same fields as the table form of `mah.job_progress` (`percent`, `completed`,
`total`, `unit`, `message`, `metrics`), with the same bounds; see
[Counts, metrics and graphs](./plugin-actions.md#counts-metrics-and-graphs).

```sh
printf '::mah-progress {"completed":%d,"total":%d,"unit":"items","message":"Encoding"}\n' "$done" "$total"
printf '::mah-progress {"metrics":[{"key":"fps","label":"Frames per second","value":%d,"graph":true}]}\n' "$fps"
```

The Jobs drawer and the Job's page then show the bar, the speed, the time left,
the metrics and a graph for each metric marked `graph`.

- A field a line leaves out keeps its previous value. `metrics` replaces the
  whole list when present.
- A recognized line is removed from the output tail, so the tail keeps the
  output a person reads.
- A line that starts with the prefix but does not parse, has an unknown field or
  breaks a bound stays in the output tail unchanged, where its author can find
  it. It reports nothing.
- A line longer than 8 KiB is passed through as ordinary output without being
  inspected.
- Only stdout is read. A report-shaped line on stderr is ordinary output.
- The message, labels and units are redacted with the run's own secret
  redaction before they are stored, as the output tail is.
- Reports reach the Job at most every 250 ms, latest first. The last report is
  always written before the run ends.

### Inspect exchange files

A command writes into one private exchange folder. Lua identifies a file only by
`(run_id, name)`; it never receives an OS path. Addressable files are top-level
regular files with a simple name (not `.`, `..`, a path, a symlink, directory or
special file).

```
mah.fs.runs() -> runs | nil, error
mah.fs.list(run_id) -> listing | nil, error
mah.fs.read(run_id, name, max_bytes) -> string | nil, error
mah.fs.discard(run_id, name) -> true | nil, error
mah.fs.discard_run(run_id) -> true | nil, error
```

`max_bytes` is required, positive, and at most 4 MiB. `list` returns at most
10,000 entries and reports excess instead of refusing:

```lua
{
    entries = {
        { name = "video.mp4", size = 123456, modified = "2026-09-19T12:00:00Z" },
    },
    truncated = false,
}
```

Each call re-reads the acting account. A deleted or disabled account gets
`nil, error` from all five. `discard` and `discard_run` also need a role that may
write, so an account demoted to guest can still list and read its earlier runs
but not discard them. With authentication off, a call with no acting account (a schedule
handler, a page, an action, a hook) acts as the current root administrator, the
oldest enabled administrator, and sees the runs that account owns plus runs
recorded with no owner. Runs owned by an earlier root administrator keep that
owner and are not shown.

`runs()` returns only this plugin's runs visible to the acting user:

```lua
{
    {
        id = "...",
        command = "download",
        status = "succeeded",
        started_at = "RFC3339 timestamp" | nil,
        finished_at = "RFC3339 timestamp" | nil,
        exit_code = 0 | nil,
        error = "message" | nil,
        output_unverified = false,
        imports = {
            ["video.mp4"] = {
                import_id = "...",
                resource_id = 42 | nil,
                status = "succeeded",
                error = nil,
                source_delete_pending = false,
            },
        },
    },
}
```

An `output_unverified` run may have surviving or unowned writers after recovery.
Every per-file operation is refused; only `discard_run` is allowed. `discard_run`
also refuses while any import is `pending` or `running`. A host-unique boot-session
identity may be used internally to classify a prior-boot run, but that private
identity is never included in this table or in administrator command history.
Listings are flat; when `truncated` is true, use `discard_run` if unseen output
should be abandoned.

### Import a file as a resource

```
mah.fs.create_resource(run_id, name, fields [, on_import])
    -> import_id | existing_resource_id | nil, error
```

`fields` accepts `name`, `description`, `tags` (numeric ID array), `groups`
(numeric ID array), `meta` (table), `series_id` and `series_slug`. When both
series fields are present, a positive `series_id` wins. It does not accept an owner or a
path.
The import is attributed to the user who submitted it. That account is read
again when the call is made: a guest, or a deleted or disabled account, gets
`nil, error` and no import is recorded. Its current role and subtree scope are
checked again when a worker starts. If that user was
deleted, access and pending work fail closed. A run deliberately submitted with
no actor is distinct: the current caller supplies and is checked as the import
actor.

A queued import returns its string import id immediately. Repeating the call
while it is `pending` or `running` returns that same id. A `succeeded` mapping
returns the existing numeric resource id synchronously and does not call
`on_import`. An `interrupted` import is re-queued with the same id and refreshed
actor/generation binding. Retrying `failed` or `cancelled` work creates a new id;
make that an explicit operator action rather than an automatic loop.

Import statuses are exactly `pending`, `running`, `succeeded`, `failed`,
`cancelled` and `interrupted`. The optional callback runs at most once with:

```lua
{
    ok = true | false,
    import_id = "...",
    run_id = "...",
    name = "video.mp4",
    resource_id = 42 | nil,
    error = "message" | nil,
    source_delete_pending = false,
}
```

The resource and successful import map are persisted before the admitted source
is unlinked. A cleanup problem leaves the import successful with an empty
`error` and `source_delete_pending = true`; the retention sweep later removes
those bytes. The flag is cleanup state, not a reason to retry resource creation.

The durable import map is authoritative when callback delivery is lost. On a
restart, nonterminal claims become `interrupted`; a later `create_resource` call
re-drives the same claim with the fields supplied by that call. The fields are
not stored as a durable payload. A command callback is not replayed. Reconcile from a
page or another deliberate entry point by reading `mah.fs.runs()`, independently
of command status: a cancelled or interrupted command can still have an
interrupted import that needs re-driving. Verified output from an interrupted
command may be partial, so require an operator decision before importing it.

A typical cheap completion callback is:

```lua
local function completed(result)
    if not result.ok then return end
    local listing, err = mah.fs.list(result.run_id)
    if not listing then
        mah.log("warning", err)
        return
    end
    for _, entry in ipairs(listing.entries) do
        if entry.name:match("%.mp4$") then
            local import_id, import_err = mah.fs.create_resource(
                result.run_id,
                entry.name,
                { name = entry.name, meta = { source = "declared-command" } },
                function(imported)
                    if not imported.ok then mah.log("warning", imported.error) end
                end
            )
            if not import_id then mah.log("warning", import_err) end
        else
            mah.fs.discard(result.run_id, entry.name)
        end
    end
end
```

### Set a Resource thumbnail from an exchange file

```lua
local ok, err = mah.fs.set_resource_thumbnail(run_id, "cover.jpg", resource_id)
```

Requires `commands` and `db:write`. The named file must be verified regular
output from a run visible to the acting user and no larger than 4 MiB. The host
validates and re-encodes it through the same custom-thumbnail path as the web
upload, then replaces the Resource's preview cache atomically. The acting user's
current write role and subtree visibility are enforced. The exchange file is
left in place; call `mah.fs.discard` when it is no longer needed.

The common command-import sequence is to call this from the import completion
callback, using its `resource_id`. The operation is synchronous but only reads a
small bounded image; resource import remains asynchronous.

Exchange access is Lua-level isolation, not process isolation. The spawned
service-account process can reach sibling folders if OS permissions allow it.
The host uses descriptor-relative no-follow opens and regular-file checks for
Lua operations; those checks do not sandbox the external program itself.

## mah.db -- Database API

Entity access and mutation, plus relationship management and resource file operations.

### Whose access it is

Every `mah.db` call runs as the user who triggered it -- the person viewing the
page, running the action, or performing the write whose hook woke the plugin --
not as the operator who installed the plugin. Two limits follow, and both are
answers rather than errors, so handle them like any other refusal:

- **Subtree scope.** A call made on behalf of a group-limited user sees and
  writes only that user's subtree. `mrql_query` is included: a query asking for
  `scope = "global"` still returns that caller's subtree.
- **Role.** Taxonomy operations require the triggering user's own role to carry
  them, exactly as the equivalent HTTP endpoint does.
  `create_category`, `update_category`, `delete_category` and their
  resource-category equivalents need **admin**; the note-type functions, the
  functions that write relation types, saved MRQL queries and group relations need **editor**. A plugin that creates a category
  from a hook fired by an ordinary user's upload gets
  `nil, "creating a category: your role does not have permission to perform this operation"`.

With authentication disabled -- the default -- every request is an implicit
administrator, so neither limit is visible.

```lua
local cat, err = mah.db.create_category({ name = "Automation" })
if not cat then
    mah.log("info", "not creating the category for this user: " .. tostring(err))
    return                       -- expected for a non-admin, not a failure
end
```

### Reads and Errors

Every read returns its result plus an error string. A read that failed returns
`nil, error_string`; a getter that simply found nothing returns `nil` with no
error. (`get_resource_data` is the one exception to the *position*: it already
returns two values on success, so its error is the third -- see
[Resource File Access](#resource-file-access).) That distinction matters: without it a plugin cannot tell
an empty library from a database outage, and any branch that archives, deletes
or re-uploads on "no rows" acts on a false premise.

```lua
local count, err = mah.db.count_resources({ owner_id = 5 })
if err then
    mah.log("warning", "could not count resources: " .. err)
    return                       -- back off; do NOT treat this as zero
end
if count == 0 then
    -- genuinely empty
end
```

Assigning a single value is still valid, so existing plugins are unaffected:

```lua
local note = mah.db.get_note(1)  -- the error return is simply discarded
```

### Single Entity Getters

| Function | Returns |
|----------|---------|
| `mah.db.get_note(id)` | Note table, or `nil` |
| `mah.db.get_series(id)` | Series table, or `nil` |
| `mah.db.get_resource(id)` | Resource table, or `nil` |
| `mah.db.get_group(id)` | Group table, or `nil` |
| `mah.db.get_tag(id)` | Tag table, or `nil` |
| `mah.db.get_category(id)` | Category table, or `nil` |
| `mah.db.get_note_type(id)` | Note Type table, or `nil` |
| `mah.db.get_resource_category(id)` | Resource Category table, or `nil` |
| `mah.db.get_relation_type(id)` | Relation Type table, or `nil` |
| `mah.db.get_saved_mrql_query(id)` | Saved MRQL Query table, or `nil` |

All IDs are numbers (float64 in Lua). A missing entity is `nil` with no error;
a failed read is `nil, error_string`.

IDs that are not whole numbers are **rejected, not reinterpreted**. Lua has a
single number type, so a computed ID can arrive fractional, and every way of
carrying on is silently wrong: truncating `2.9` picks entity 2, and treating it
as absent clears an owner or widens a filter. This applies to a positional ID
(`delete_resource(1.9)`), to an ID inside an options or filter table
(`owner_id`, `category_id`, `note_type_id`, `resource_category_id`,
`series_id`, ...), and to ID lists (`tags`, `groups`, `notes`, `resources`, `relation_types`).

#### Note Fields

| Field | Type | Description |
|-------|------|-------------|
| `id` | number | Note ID |
| `name` | string | Note name |
| `description` | string | Note description |
| `meta` | string | JSON-encoded metadata string |
| `note_type` | string | Note Type name (if set) |
| `note_type_id` | number | Note Type ID, or zero |
| `start_date`, `end_date` | string | RFC3339 timestamps, or empty strings |
| `blocks` | table | Ordered `{id,type,content,state}` records on `get_note`; content/state are decoded tables, which the [note block writers](#note-block-crud) accept back |
| `owner_id` | number | Owner Group ID (if set) |
| `tags` | table | Array of `{ id, name }` |

#### Series Fields

`id` (number), `name` (string), immutable `slug` (string), and `meta` (a
JSON-encoded metadata string). Series writes require the acting user to have the
editor role, matching the HTTP series surface.

#### Resource Fields

| Field | Type | Description |
|-------|------|-------------|
| `id` | number | Resource ID |
| `name` | string | Resource name |
| `description` | string | Description |
| `meta` | string | JSON-encoded metadata string |
| `content_type` | string | MIME type |
| `original_filename` | string | Original upload filename |
| `hash` | string | SHA1 content hash |
| `width` | number | Pixel width (0 if unknown) |
| `height` | number | Pixel height (0 if unknown) |
| `file_size` | number | File size in bytes |
| `owner_id` | number | Owner Group ID (if set) |
| `tags` | table | Array of `{ id, name }` |
| `groups` | table | Array of `{ id, name }` (only if the resource has groups) |
| `notes` | table | Array of `{ id, name }` (only if the resource has notes) |

#### Group Fields

| Field | Type | Description |
|-------|------|-------------|
| `id` | number | Group ID |
| `name` | string | Group name |
| `description` | string | Description |
| `meta` | string | JSON-encoded metadata string |
| `owner_id` | number | Owner Group ID (if set) |
| `category` | string | Category name (if set) |
| `category_id` | number | Category ID, or zero |
| `tags` | table | Array of `{ id, name }` |

#### Tag Fields

`id` (number), `name` (string). `list_tags` additionally returns
`description`, which `get_tag` does not.

#### Category Fields

`id` (number), `name` (string), `description` (string), `custom_header`,
`custom_detail_title`, `custom_detail_description`, `custom_card_title`,
`custom_card_description`, `custom_detail_footer`, `custom_sidebar`, `custom_summary`, `custom_avatar`,
`custom_hover_card`, `custom_panel_summary`, `custom_own_entities`, `custom_list_header`,
`custom_list_footer`, `custom_detail_body`, `custom_related_entities`, `custom_sidebar_footer`,
`custom_card_footer`, `custom_calendar_entry`, `custom_list_empty`, `custom_form_guide`, `custom_mrql_result`, `custom_css`, `meta_schema` and
`section_config` (all strings; `section_config` is JSON-encoded). Section
configuration round-trips through create, update and patch for both Category
and Resource Category. Its `form` key [lays out the create and edit
form](./custom-templates.md#create-and-edit-form).

#### Note Type Fields

The Category fields above except `custom_own_entities`, plus
`custom_share_header`, `custom_share_footer` and
`apply_templates_to_shares` (boolean). The latter
opts the note type's safe template subset into public shares.

#### Relation Type Fields

`id` (number), `name` (string), `description` (string), and, when set,
`from_category_id`, `to_category_id` and `back_relation_id` (numbers). A key
with no value is absent from the table rather than `0`. `back_relation_id` is
the id of the reverse relation type, which exists when the type was created with
`reverse_name`. `create_relation_type`, `update_relation_type` and
`patch_relation_type` return this same table.

#### Saved MRQL Query Fields

`id` (number), `name` (string), `query` (string, the MRQL text), `description`
(string), `created_at` and `updated_at` (RFC 3339 strings). These are the
snake_case keys the other `mah.db` tables use, not the camelCase of the REST
JSON (`createdAt`, `updatedAt`).

#### Resource Category Fields

The Category fields above except `custom_own_entities`, plus `custom_preview`,
`custom_detail_preview`, `custom_card_preview`, `custom_lightbox`, `custom_cell`,
`custom_cell_header` and `auto_detect_rules` (all strings). Each replacement accepts a companion
stylesheet field ending in `_css`, such as `custom_card_preview_css`.

### Taxonomy Listing

| Function | Filter Fields | Returns |
|----------|--------------|---------|
| `mah.db.list_tags(filter)` | `name`, `description`, `sort_by`, `limit`, `offset` | Array of Tag tables |
| `mah.db.list_categories(filter)` | `name`, `description`, `sort_by`, `limit`, `offset` | Array of Category tables |
| `mah.db.list_note_types(filter)` | `name`, `description`, `limit`, `offset` | Array of Note Type tables |
| `mah.db.list_resource_categories(filter)` | `name`, `description`, `limit`, `offset` | Array of Resource Category tables |
| `mah.db.list_relation_types(filter)` | `name`, `description`, `limit`, `offset` | Array of Relation Type tables |
| `mah.db.list_saved_mrql_queries(filter)` | `name`, `limit`, `offset` | Array of Saved MRQL Query tables |

Taxonomies have no owner, so these take no scoping fields. **Limits**: default
20, maximum 100. **Offset**: default 0, maximum 10,000.

`name` is a **substring** match, like the corresponding entity queries -- asking
for `"photo"` also returns `"photography"`. Compare exactly yourself when you
need one specific name:

```lua
local function tag_id_for(name)
    local matches, err = mah.db.list_tags({ name = name })
    if err then return nil, err end
    for _, tag in ipairs(matches) do
        -- list_tags matches substrings, so confirm the exact name before
        -- reusing a tag: "photo" would otherwise adopt "photography".
        if tag.name == name then return tag.id end
    end
    local created, createErr = mah.db.create_tag({ name = name })
    if createErr then return nil, createErr end
    return created.id
end
```

A name longer than the page limit's worth of substring matches can fall off the
end, so pass a `limit` when you expect many near-matches.

`list_saved_mrql_queries` is the exception: its `name` is an **exact** match
(saved query names are unique), so it returns the one query or an empty array,
and `limit` and `offset` are ignored when `name` is given. Without `name` it
returns the queries ordered by name; the order follows the database collation, which differs between SQLite and Postgres. The `name` is trimmed first, like a name
given to `create_saved_mrql_query`, and it must be a string: any other type
(a number, boolean or table) returns `nil, error_string` instead of being read as
"no filter". An empty or whitespace-only `name` is no filter.

`list_relation_types` returns the types ordered by name, then id, so `limit` and
`offset` page stably. The list includes the reverse relation types that
`create_relation_type` creates automatically from `reverse_name`, so a type
created with a reverse name accounts for two rows.

### Query Functions

| Function | Filter Fields | Result Fields |
|----------|--------------|---------------|
| `mah.db.query_notes(filter)` | `name`, `owner_id`, `note_type_id`, `tags`, `groups`, `mrql`, `include_blocks`, `sort_by`, `limit`, `offset` | `id`, `name`, `description`, `meta`, `owner_id`, `note_type_id`, `start_date`, `end_date`, `tags`, `created_at`, `updated_at`; `blocks` when requested (loaded in a batch) |
| `mah.db.query_resources(filter)` | `name`, `name_prefix`, `content_type`, `owner_id`, `resource_category_id`, `tags`, `groups`, `sort_by`, `limit`, `offset` | `id`, `name`, `description`, `content_type`, `original_filename`, `hash`, `meta`, `owner_id`, `created_at`, `updated_at` |
| `mah.db.query_groups(filter)` | `name`, `owner_id`, `category_id`, `tags`, `mrql`, `sort_by`, `limit`, `offset` | `id`, `name`, `description`, `meta`, `owner_id`, `category_id`, `created_at`, `updated_at` |

**Limits**: Default 20, maximum 100. **Offset**: Default 0, maximum 10,000.

Filter field types: `tags` and `groups` accept arrays of numeric IDs. `sort_by` accepts an array of sort strings (e.g., `{"created_at desc", "name"}`).

`name` and `content_type` are substring matches, and `%` and `_` are escaped before the query runs, so a SQL wildcard written into one matches as a literal character: `content_type = "image/%"` finds nothing, while `content_type = "image/"` finds every image.

`name_prefix` (supported by `query_resources` and `count_resources`) restricts results to resources whose `name` starts with the given string using an exact-case prefix match backed by the name prefix index. SQL wildcards (`%` and `_`) are matched as literal characters rather than wildcards: `name_prefix = "/foo/100%_a/"` matches `"/foo/100%_a/file.jpg"` and excludes `"/foo/1000Xa/file.jpg"` as well as `"/FOO/100%_a/file.jpg"`. Indexed prefix-range seeks require UTF-8 encoding on both SQLite and PostgreSQL (UTF-16 SQLite databases and non-UTF-8 PostgreSQL encodings such as `LATIN1`, `WIN1252`, or `SQL_ASCII` fall back to exact non-indexed substring matching; UTF-8 is recommended for large libraries).

`limit` takes effect only when it is positive. `limit = 0` selects the default of 20 rather than lifting the cap, and there is no way to ask for an unbounded result: use the count functions when you need a total.

```lua
local images = mah.db.query_resources({
    content_type = "image/jpeg",
    owner_id = 5,
    tags = {1, 3},
    sort_by = {"created_at desc"},
    limit = 50,
    offset = 0
})

for _, img in ipairs(images) do
    print(img.id, img.name, img.created_at)
end
```

### Count Functions

Return the total number of matching entities as a number, or `nil, error_string` if the count failed. Accept the same filter fields as the corresponding query functions (excluding `limit` and `offset`). A failed count is never reported as `0` -- see [Reads and Errors](#reads-and-errors).

| Function | Description |
|----------|-------------|
| `mah.db.count_notes(filter)` | Count notes matching filter |
| `mah.db.count_resources(filter)` | Count resources matching filter |
| `mah.db.count_groups(filter)` | Count groups matching filter |

```lua
local total = mah.db.count_resources({ owner_id = 5, content_type = "image/" })
local in_dir = mah.db.count_resources({ name_prefix = "/photos/2026/" })
local tagged = mah.db.count_notes({ tags = {1} })
```

### Resource Existence Check

```lua
local exists, err = mah.db.resource_exists_unscoped(id)
if exists == nil then
    return "cannot tell: " .. err
end
```

Returns `true` if a resource row with that id exists, `false` if it does not, or `nil, error_string` if the binding cannot answer. It answers only when the acting account, read again on every call, is an administrator with no scope group (or when no account is acting, as with authentication off). For any other binding, including a disabled or deleted account, an account whose row could not be read, or a user confined to a subtree, it returns the error and never `false`. So `false` always means the row is gone, which `mah.db.get_resource` returning `nil` cannot tell you: a resource outside the caller's reach also reads as `nil` there. Use it before destroying plugin data on the strength of a missing resource.

### MRQL Query

```lua
local result, err = mah.db.mrql_query("type=resource AND name ~ $needle", {
    limit = 50,
    buckets = 5,
    scope = "entity",             -- "global" | "entity" | "parent" | "root"
    scope_entity_id = ctx.entity_id,
    entity_type = ctx.entity_type,
    params = { needle = "sunset" }, -- binds $name placeholders (value positions only)
})
```

Runs an [MRQL](./mrql.md) query and returns a result table (`{entity_type, mode, items|rows|groups}`) or `nil, error_string`. The `params` table binds `$name` placeholders; values are stringified and coerced like typed literals. Every placeholder must be supplied or the call errors. Results are cached per `(query, resolved scope owner id, limit, buckets, params, acting user)`, where the scope owner id is the group id that `scope` resolves to for this entity, not the literal scope string. The cache lives for the duration of one request, so nothing is reused between requests.

An aggregated query returns `mode = "aggregated"` and `rows`, one table per row keyed by the aggregate's output key. That covers `GROUP BY` queries with aggregates and summaries (aggregates with no `GROUP BY`, which return one row). The statistics aggregates (`MEDIAN`, `PERCENTILE`, `IQR`, `STDDEV`, `STDDEV_POP`, `VARIANCE`, `VARIANCE_POP`, `PERCENT`, `COUNT_IF`, `PERCENT_IF`) and `AS` aliases are available, and their keys appear as the row keys: `median_fileSize`, `p90_fileSize`, `percent`, `count_if_tags`, or the alias. A NULL value (an average over no rows, say) is a nil field. Plugin results have no `columns`, `columnInfo` or `truncated`. See [MRQL Statistics](./mrql-statistics.md).

Each item in the result is a table with the keys below. A key marked "when set" is absent, not `0`, when the entity has no value for it.

| Entity | Keys |
|--------|------|
| Resource | `id`, `name`, `description`, `contentType`, `fileSize`, `width`, `height`, `originalName`, `hash`, `category` (the legacy free-text string), `resourceCategoryId` (always present), `entity_type`, `createdAt`, `updatedAt`; `ownerId` and `meta` when set |
| Note | `id`, `name`, `description`, `entity_type`, `createdAt`, `updatedAt`; `ownerId`, `noteTypeId`, `startDate`, `endDate` and `meta` when set |
| Group | `id`, `name`, `description`, `entity_type`, `createdAt`, `updatedAt`; `ownerId`, `categoryId`, `url` and `meta` when set |

`categoryId`, `noteTypeId` and `resourceCategoryId` are the ids that
`mah.db.get_category`, `get_note_type` and `get_resource_category` accept.

### Resource File Access

```lua
local base64_data, mime_type, err = mah.db.get_resource_data(id)
if not base64_data then
    return "could not read the file: " .. err
end
```

Returns base64-encoded file content and MIME type string. Maximum file size:
**50 MB**.

The error is the **third** value, not the second -- success already occupies two
slots, so an error in the second would arrive where the caller expects a MIME
type. The two-value form keeps working; the third is simply absent on success.

Unlike the entity getters, this does not separate "not found" from "failed": a
caller is about to use the bytes, and if it cannot have them it wants the reason.
`file too large (max 52428800 bytes)`, `storage not available` and a missing
resource are all reported, where previously all three arrived as the same bare
`nil`.

For a JSON file, [`mah.db.each_resource_json`](#streaming-a-json-file) reads it
one element at a time instead, up to 1 GiB.

#### Streaming a JSON file

```lua
local ok, err = mah.db.each_resource_json(id, function(key, index, value)
    -- return false to stop
end)
```

Reads a resource's file as JSON one piece at a time, for files too large to
decode whole. Only one piece is decoded at a time, so memory follows the
largest piece rather than the file, and the bytes never pass through a Lua
string. The file may be up to **1 GiB**. One piece (an array element, or a
top-level member with its key) may be up to **4 MiB** and hold up to
**200,000 values** (each scalar, array and object counts one). The whole
document may nest objects and arrays up to **10,000 levels** deep. The root
counts as one level, so an array inside a root object leaves 9,998 levels
for each element. Needs `db:read`.

| Root of the file | Calls |
|------------------|-------|
| object | For each top-level member: once per element when its value is an array, as `(key, i, element)`; once otherwise, as `(key, nil, value)`. An empty array produces no call. |
| array | Once per element, as `(nil, i, element)`. |

Elements arrive as `mah.json.decode` would return them (`null` is `nil`).

| Returns | When |
|---------|------|
| `true` | The whole file was read. |
| `false` | The callback returned `false`. |
| `nil, err` | The resource cannot be read by the caller, the file or one piece is over its cap (`an element is larger than 4194304 bytes`, `an element holds more than 200000 values`), or it is not JSON (`not valid JSON: ...`, including nesting past 10,000 levels; `not a JSON object or array`). Pieces before the problem have already been delivered. |

An error raised inside the callback propagates out of `each_resource_json` as
if the callback had been called directly. Like `get_resource_data`, it reads as
the acting principal and is refused inside `mah.db.transaction`.

```lua
local count = 0
local ok, err = mah.db.each_resource_json(id, function(key, i, value)
    if key == "locations" then count = count + 1 end
end)
if not ok then
    return "could not read the file: " .. tostring(err)
end
```

### Resource Creation

#### From URL

```lua
local resource, err = mah.db.create_resource_from_url(url, options)
```

Requires both `db:write` and `http`, because the URL is fetched by the application's own downloader. It goes through the plugin's declared `network` rules, so a host outside them comes back as `nil, error_string`. `create_resource_from_data` needs `db:write` only.

| Parameter | Type | Description |
|-----------|------|-------------|
| `url` | string | Must use `http://` or `https://` scheme |
| `options.name` | string | Override the default URL-based filename |
| `options.description` | string | Resource description |
| `options.owner_id` | number | Owner Group ID |
| `options.tags` | table | Array of Tag IDs |
| `options.groups` | table | Array of Group IDs |
| `options.meta` | string | JSON-encoded metadata string |
| `options.series_id` | number | Assign to an existing Series |
| `options.series_slug` | string | Assign by slug, creating the Series when absent; ignored when a positive `series_id` is present |
| `options.headers` | table | Extra request headers for this fetch, e.g. `{ Referer = "https://example.com/watch" }` |

A `User-Agent` in `options.headers` replaces the deployment's for the whole
download, including every segment of an HLS stream — an endpoint that refuses
one agent refuses it on its CDN too. Every other header is sent to the
submitted URL's own host and nowhere else: an
HLS playlist names further URLs, and a `Cookie` replayed onto whatever the
playlist says would be your user's credential handed to a server the content
chose. Connection-level headers (`Host`, `Content-Length`, `Connection`,
`Keep-Alive`, `Transfer-Encoding`, `Upgrade`, `TE`, `Trailer` and every
`Proxy-*`) and `Range` are refused at the call, the last because the HLS
assembler sets its own. Every request the host
makes already carries the deployment's `User-Agent`, which is browser-like by
default because some media endpoints answer Go's with HTTP 403 -- so a header
map is only needed for the endpoint-specific extras.

Returns a Resource table (`id`, `name`, `description`, `content_type`, `original_filename`, `hash`, `owner_id`) on success. Returns `nil, error_string` on failure.

```lua
local resource, err = mah.db.create_resource_from_url(
    "https://example.com/image.jpg",
    { name = "Downloaded Image", owner_id = 5, tags = {1, 3} }
)
if not resource then
    print("Error: " .. err)
end
```

#### From Base64 Data

```lua
local resource, err = mah.db.create_resource_from_data(base64_string, options)
```

Same options and return format as `create_resource_from_url`. Default filename is `"plugin_upload"` if no `name` is provided.

#### Without waiting for it: `mah.download.submit`

```lua
local job, err = mah.download.submit(url, options)
```

Enqueues the download on the application's own queue and returns immediately
with `{ id = "...", url = "...", status = "pending" }`. Requires `db:write` --
the same capability, and the same power, as `create_resource_from_url`; only
the waiting differs.

Use it whenever the file might be large. `create_resource_from_url` holds the
plugin's VM lock for the whole transfer, so nothing else in that plugin runs
meanwhile, and inside a background job it is bounded by the five-minute job
limit. `mah.download.submit` has neither problem: the host does the work, and
the job appears in the jobs panel and the download history with progress,
cancel and retry like any other download. If the plugin declares
`download_limits`, this job is paced by the first matching host rule before it
occupies a shared download slot; see [Plugin download pacing and deferral](./download-queue.md#plugin-download-pacing-and-deferral).

The URL is checked against the plugin's `network` rules immediately, so a host
outside them comes back as `nil, error_string` rather than failing minutes
later. The download's `owner_id`, `groups` and `notes` are checked against the
calling user's own scope, exactly as the download form checks them -- a
group-limited caller cannot submit a download into a group it cannot see. **Every attempt is re-checked against those same rules**, including a
retry made long afterwards -- so a download submitted by a plugin that has
since been disabled is refused rather than run.

`options` are the same as `create_resource_from_url`'s, `headers` included --
and here they are stored on the download history row, so a retry made long
afterwards replays them. Refused inside `mah.db.transaction`.

To defer a host download, pass exactly one of:

| Option | Meaning |
|---|---|
| `start_at` | Unix seconds; must be in the future and before the year 10000. |
| `delay` | Duration string such as `"2h"`; must satisfy `0 <= delay <= 30 days`. |

A deferred call stores a durable scheduled-download row and a `scheduled`
`deferred-download` Job instead of creating a queue job immediately, and returns
`{ scheduled = true, scheduled_id = <row id>, start_at = <unix seconds> }`.
The result deliberately uses `scheduled_id`, not `id`, because no queue job
exists yet. At the time `start_at` or `delay` names, whatever the server's time
zone, the Job becomes eligible to run: the stored plugin's network policy and
the stored user's write scope are re-checked, and the download runs as soon as
the job runtime has capacity for it. If the submitting
user is deleted before a pending row fires, the row stops rather than falling
back to an administrator. A pending row can be inspected on the plugin
management page and cancelled through the admin-only
`POST /v1/plugin/scheduled-downloads/cancel` endpoint, which cancels its Job
too; cancelling the Job from the Job Center before it starts cancels the row.

```lua
local scheduled, err = mah.download.submit(
    "https://example.com/archive.zip",
    { owner_id = 5, delay = "2h" }
)
if scheduled then
    print("scheduled for " .. scheduled.start_at)
end
```

To act on the result, listen for the job event (requires `job_events`):

```lua
mah.download.submit("https://example.com/video.m3u8", { owner_id = 5 })

mah.on("after_job_completed", function(job)
    if job.resource_id then
        mah.db.add_tags("resource", job.resource_id, { 7 })
    end
end)
```

An HLS playlist URL is assembled into a single video by the host -- see
[Download Queue](./download-queue.md#streaming-playlists-hls). Nothing extra is
needed for that, and it applies to `create_resource_from_url` too.

### Resource Editing

```lua
local resource, err = mah.db.update_resource(id, opts)
local resource, err = mah.db.patch_resource(id, opts)
```

`update_resource` replaces **every** field, associations included: omitting
`tags` clears the resource's tags. `patch_resource` changes only the keys you
supply and reads the rest back from the stored resource, which is what you want
for anything that edits one field.

Accepted keys: `name`, `description`, `meta` (JSON string), `owner_id`,
`groups`, `tags`, `notes` (arrays of numeric IDs), `category`,
`content_category`, `resource_category_id`, `original_filename`,
`original_location`, `width`, `height`, `series_id`, and `series_slug`.
A non-empty slug on `patch_resource` can move a Resource without replacing any
other field; an explicit positive `series_id` wins when both are supplied.

Three fields cannot be cleared, because the underlying edit ignores their empty
value -- the same rule the HTTP resource-edit path applies:

- `meta`: passing `""` leaves the stored metadata untouched. This is the one
  exception to `update_resource`'s replace-all contract. To empty it, pass
  `"{}"`.
- `width` and `height`: passing `0` leaves the stored dimensions untouched,
  since they describe the file.

```lua
-- Fill in an empty description without touching anything else.
local updated, err = mah.db.patch_resource(id, { description = caption })
```

Both return the updated resource table, or `nil, error_string`.

On a `patch_*`, an association key whose value is not a list of IDs (a bare
string, say) leaves the current associations alone rather than clearing them --
"I could not read what you sent" is not "you asked for none". Pass an explicit
empty list to clear.

:::caution Patch is last-write-wins
Every `patch_*` function reads the current entity, merges your keys over it, and
writes the whole thing back. The read is not inside the write's transaction, so
a concurrent edit landing in between is overwritten by the values the patch
read: patching a resource's `name` while someone else changes its
`description` restores the description the patch saw. Prefer `patch_*` over
`update_*` regardless -- `update_*` clears every field you omit, including
associations -- but do not treat a patch as an atomic read-modify-write.
:::

### Resource Deletion

```lua
local ok, err = mah.db.delete_resource(id)
```

Returns `true` on success, or `nil, error_string` on failure.

### Resource Versions

```lua
local version, err = mah.db.add_resource_version_from_url(resource_id, url, comment)
```

Downloads the content at `url` and appends it as a new version of an existing resource. Like `create_resource_from_url`, this requires both `db:write` and `http`, and the URL goes through the plugin's declared `network` rules.

| Parameter | Type | Description |
|-----------|------|-------------|
| `resource_id` | number | ID of the resource to add a version to |
| `url` | string | Must use `http://` or `https://` scheme |
| `comment` | string | Optional version comment (defaults to `""`) |

Returns a version table (`id`, `resource_id`, `version_number`, `content_type`, `file_size`, `hash`) on success, or `nil, error_string` on failure.

```lua
local resource, err = mah.db.fork_resource_version(resource_id, version_id)
```

Creates a new resource from one version of an existing resource, as the **Fork** button on the resource page does. The new resource's only version holds that version's file, shared rather than copied, and it copies the source's name, description, meta, categories, owner, tags, groups and notes but not its Series. Requires `db:write`. Returns the new resource table, or `nil, error_string` on failure.

### Series creation and editing

```lua
local series, err = mah.db.create_series({
    name = "My Playlist",
    slug = "my-playlist",          -- optional; defaults to name
    meta = '{"publisher":"Example"}', -- optional; defaults to {}
})
local same, get_err = mah.db.get_series(series.id)
local updated, patch_err = mah.db.patch_series(series.id, {
    name = "Renamed Playlist",
    meta = '{"publisher":"Elsewhere"}',
})
```

`create_series` and `patch_series` require `db:write` and the acting user's
editor role. `get_series` requires `db:read`. A Series slug is immutable after
creation. Changing Series metadata recomputes effective metadata for its
Resources. An explicitly created empty Series remains empty when its first
Resource joins; only a Series created implicitly by `series_slug` adopts that
creator Resource's metadata.

### Group CRUD

```lua
-- Create
local group, err = mah.db.create_group({
    name = "My Group",
    description = "A new group",
    owner_id = 1,
    category_id = 2
})

-- Full update (replaces all fields)
local group, err = mah.db.update_group(group.id, {
    name = "Updated Name",
    description = "Updated description"
})

-- Partial update (preserves unspecified fields)
local group, err = mah.db.patch_group(group.id, {
    description = "Only this field changes"
})

-- Delete
local ok, err = mah.db.delete_group(group.id)
```

All create/update/patch functions return a table on success or `nil, error_string` on failure. Delete returns `true` on success or `nil, error_string` on failure.

A full update with no `owner_id` removes the owner. A user limited to a group cannot remove an owner, so for that user `update_group` and `update_note` keep the current owner when `owner_id` is left out.

### Note CRUD

```lua
local note, err = mah.db.create_note({ name = "Meeting Notes", description = "Q1 planning" })
local note, err = mah.db.update_note(note.id, { name = "Updated Notes" })
local note, err = mah.db.patch_note(note.id, { description = "Revised" })
local ok, err = mah.db.delete_note(note.id)
```

### Note Block CRUD

```lua
local block, err = mah.db.create_note_block(note.id, {
    type = "todos",                                          -- required
    content = { items = { { id = "milk", label = "Buy milk" } } }, -- optional
    state = { checked = mah.json.array({}) },                -- optional
})
local block, err = mah.db.update_note_block(block.id, { state = { checked = { "milk" } } })
local ok, err = mah.db.delete_note_block(block.id)
```

`create_note_block(note_id, opts)` adds the block after the note's existing
ones. Without `content` or `state` the block type's default is stored.
`update_note_block(block_id, opts)` is a partial update: the one of `content`
and `state` you leave out keeps its stored value, and giving neither is an
error. The one you give replaces the stored document whole; its keys are not
merged. When both are given, both are stored or neither is. There is no separate
`patch_` function.

Create and update return `{ id, note_id, type, content, state }`, the record
`get_note(id).blocks` holds plus `note_id`. To read a block, read its note.

The same rules as the `/v1/note/block` routes apply. The block type checks the
shape of `content` and `state`, and a wrong one returns `nil, error_string` with
nothing stored. A group-limited user can write only blocks of notes in their
subtree, and any other note or block answers `nil, "...record not found"`. Their
blocks cannot reference items outside the subtree either. Text blocks keep the
note's description in sync, and deleting a shared note's last `app` block stops
sharing the note. The writers need `db:write`.

`content` and `state` are Lua tables, not JSON strings, so a value read from a
block can be changed and handed back:

```lua
local block = mah.db.get_note(note_id).blocks[1]
table.insert(block.state.checked, "milk")
local block, err = mah.db.update_note_block(block.id, { state = block.state })
```

Two details of the Lua and JSON types matter here:

- **Empty arrays.** An array that came from a block stays an array, even once
  you empty it. A new empty table of your own is an object, so write
  `mah.json.array({})` where the block type expects a list. `{ checked = {} }`
  on a `todos` block is refused, but a block type without a schema for that key
  stores it as an object. See [`mah.json.array`](#mahjsonarraytable).
- **Nulls.** A JSON `null` reads as `nil`, so a key holding one is dropped, and
  an array with a `null` between other values comes back as an object. Pass only
  the one of `content` and `state` you changed, and do not write back a document
  that can hold nulls, such as the rows of a `table` block.

### Tag CRUD

```lua
local tag, err = mah.db.create_tag({ name = "important" })
local tag, err = mah.db.update_tag(tag.id, { name = "critical" })
local tag, err = mah.db.patch_tag(tag.id, { name = "high-priority" })
local ok, err = mah.db.delete_tag(tag.id)
```

### Category CRUD

```lua
local cat, err = mah.db.create_category({ name = "Project", description = "Project groups" })
local cat, err = mah.db.update_category(cat.id, { name = "Active Project" })
local cat, err = mah.db.patch_category(cat.id, { description = "Updated" })
local ok, err = mah.db.delete_category(cat.id)
```

### Resource Category CRUD

```lua
local rc, err = mah.db.create_resource_category({ name = "Photo" })
local rc, err = mah.db.update_resource_category(rc.id, { name = "Photograph" })
local rc, err = mah.db.patch_resource_category(rc.id, { name = "Image" })
local ok, err = mah.db.delete_resource_category(rc.id)
```

### Note Type CRUD

```lua
local nt, err = mah.db.create_note_type({ name = "Meeting" })
local nt, err = mah.db.update_note_type(nt.id, { name = "Meeting Minutes" })
local nt, err = mah.db.patch_note_type(nt.id, { name = "Minutes" })
local ok, err = mah.db.delete_note_type(nt.id)
```

### Group Relation CRUD

```lua
local rel, err = mah.db.create_group_relation({
    from_group_id = 1,
    to_group_id = 2,
    relation_type_id = 3
})
local rel, err = mah.db.update_group_relation({ id = rel.id, name = "updated" })
local rel, err = mah.db.patch_group_relation({ id = rel.id, name = "patched" })
local ok, err = mah.db.delete_group_relation(rel.id)
```

`mah.db.list_group_relations(filter)` reads them. All filter fields are optional
and combine with AND:

| Filter Field | Matches |
|--------------|---------|
| `group_id` | Relations with this group at either end |
| `from_group_id`, `to_group_id` | Relations that start or end at this group |
| `relation_type_id` | Relations of this type |
| `relation_types` | Relations of any of these types: a list of relation type ids |
| `limit`, `offset` | Default 20 and 0, maximum 100 and 10,000 |

```lua
-- Everything that ties Helga to somebody, in one read.
local rows, err = mah.db.list_group_relations({ group_id = helga.id, limit = 100 })
if err then return nil, err end
for _, rel in ipairs(rows) do
    print(rel.from_group_id, rel.relation_type_id, rel.to_group_id, rel.name)
end
```

Each row has `id` (number), `name` and `description` (strings), and
`from_group_id`, `to_group_id` and `relation_type_id` (numbers): the table the
writers above return. Rows are ordered by id, so `limit` and `offset` page stably.
An `offset` above 10,000 is read as 10,000, so it returns that page again and not an
empty one: stop there, and narrow the filter instead.

A relation created while its type has a reverse is two rows, one in each direction. The
second one starts without the `name` and `description` of the first, and can be given
its own. A relation that is older than the reverse of its type is one row, so ask for
`group_id`, or for both types, to find it from either end. Reading needs no role, and a
relation is listed only when the acting user can see **both** of its groups. An id of `0` and an empty
`relation_types` filter nothing, as in the other listings, so check that you have
an id before you ask for its relations.

### Relation Type CRUD

```lua
local rt, err = mah.db.create_relation_type({ name = "depends-on" })
local rt, err = mah.db.update_relation_type({ id = rt.id, name = "blocks" })
local rt, err = mah.db.patch_relation_type({ id = rt.id, name = "blocked-by" })
local ok, err = mah.db.delete_relation_type(rt.id)
```

### Saved MRQL Query CRUD

```lua
local q, err = mah.db.create_saved_mrql_query({
    name = "Open chores",            -- required, unique
    query = "type = note AND noteType = 4",   -- required, MRQL
    description = "Chores not yet done",      -- optional
})
local q, err = mah.db.update_saved_mrql_query(q.id, { description = "Still open" })
local q, err = mah.db.get_saved_mrql_query(q.id)
local all, err = mah.db.list_saved_mrql_queries({})
local ok, err = mah.db.delete_saved_mrql_query(q.id)
```

The same rules as `POST /v1/mrql/saved` and `PUT /v1/mrql/saved` apply: the name
and the query must be non-empty, the name must be unique and valid as an entity
name, and the query is parsed and validated, so invalid MRQL returns
`nil, "invalid MRQL syntax: ..."`.

`update_saved_mrql_query(id, opts)` is a partial update: a `name`, `query` or
`description` you leave out keeps its current value (the REST route replaces all
three). A value of the wrong type (for example a number for `name`) is ignored
and the stored value kept, as in the other `patch_*` functions, rather than
returned as an error. There is no separate `patch_` function. A missing id returns
`nil, error_string` for update and delete, and `nil` with no error for the getter.

Reads need `db:read`. The three writers need `db:write` and, like the REST
routes, an **editor** or **admin** acting user; a plain user or a guest gets
`nil, "...: your role does not have permission to perform this operation"`.

### CRUD Summary

Most entity types follow the `(id, opts)` pattern for update/patch:

| Function Pattern | Returns | Description |
|-----------------|---------|-------------|
| `mah.db.create_{entity}(opts)` | table or `nil, error` | Create a new entity |
| `mah.db.update_{entity}(id, opts)` | table or `nil, error` | Full update (replaces all fields) |
| `mah.db.patch_{entity}(id, opts)` | table or `nil, error` | Partial update (preserves unspecified fields) |
| `mah.db.delete_{entity}(id)` | `true` or `nil, error` | Delete an entity |

**Exceptions:** `group_relation` and `relation_type` use `(opts)` for update/patch with `id` embedded in opts (e.g., `mah.db.update_group_relation({ id = 1, name = "new" })`). Series exposes `create_series` and `patch_series` only; its application operation is partial and its slug is immutable, so a replace-all `update_series` would invent semantics the host does not have.

`saved_mrql_query` has `create`, `update` (partial, as described above) and `delete`, and no `patch`.

`note_block` has the same three. Its create takes the note's id first: `mah.db.create_note_block(note_id, opts)`.

Supported entity types: `series`, `group`, `note`, `note_block`, `tag`, `category`, `resource_category`, `note_type`, `group_relation`, `relation_type`, `saved_mrql_query`, `resource` (no `create_resource`; use `create_resource_from_url` or `create_resource_from_data`).

Create, update and patch return a compact table rather than the getter shape: a resource comes back as `id`, `name`, `description`, `content_type`, `original_filename`, `hash`, `owner_id`; a group as `id`, `name`, `description`, `meta`, `owner_id`, `category_id`; a note as `id`, `name`, `description`, `meta`, `owner_id`, `note_type_id`. None of them carries tags, and the group and note carry a numeric id where the getter returns the category or note type name. Re-fetch with the getter when you need associations.

### Transactions

`mah.db.transaction(fn)` runs `fn` inside a single database transaction. Every
write made while it runs commits together, or none of them do.

```lua
local ok, err = mah.db.transaction(function()
    local project = mah.db.create_group({ name = "Q3 audit" })
    local note = mah.db.create_note({ name = "Findings", owner_id = project.id })
    mah.db.add_tags("note", note.id, { 7 })
    mah.kv.set("last_import", tostring(project.id))
end)

if not ok then
    mah.log("error", "audit setup failed, nothing was created: " .. tostring(err))
end
```

| Returns | When |
|---------|------|
| `true` | `fn` returned normally and the transaction committed |
| `nil, error` | `fn` raised an error; everything it wrote was rolled back |

`mah.abort(reason)` inside `fn` still aborts: the transaction rolls back and the
abort propagates, so a before-hook's veto stays a veto.

**What joins the transaction.** Every `mah.db` call, `mah.kv` write and
`mah.log` line made while `fn` runs -- including those made by *another* plugin's
`before_*` hook that your writes fire. Stored key-value data and log lines are
written to the same database, so they roll back with everything else.

**After-hooks wait for the commit.** `after_*` hooks raised by writes inside
`fn` are dispatched once the transaction commits, and dropped if it rolls back.
An after-hook announces a write that happened; inside an open transaction it has
not happened yet.

**What is refused inside a transaction.** A transaction may not do I/O, for two
different reasons, and one call is refused for the lock it holds:

| Call | Refusal | Why |
|------|---------|-----|
| `mah.db.create_resource_from_url` | `nil, error` | waits on the network |
| `mah.db.create_resource_from_data` | `nil, error` | waits on the filesystem |
| `mah.db.add_resource_version_from_url` | `nil, error` | waits on the network |
| `mah.http.get_sync` / `mah.http.post_sync` | response table with `error` set | waits on the network |
| `mah.sleep` | raises | waits |
| `mah.db.get_resource_data` | `nil, nil, error` | reads the file's bytes, from a filesystem that may be remote |
| `mah.db.each_resource_json` | `nil, error` | reads the file, from a filesystem that may be remote |
| `mah.db.delete_resource` | `nil, error` | deletes the file; a rollback restores the row but not the bytes |
| `mah.http.get` / `post` / `request` | raises | the request is sent immediately; a rollback cannot recall it |
| `mah.db.fork_resource_version` | `nil, error` | its per-file lock would end before the new row commits |

The calls that wait or read hold the database write lock for as long as they
wait, and every other writer in the process fails once its lock timeout expires
-- which is why a read is on the list too. `delete_resource` and the
asynchronous `mah.http` calls are the opposite problem: neither the filesystem
nor a webhook has a rollback. Read and fetch first, then open the transaction and
write what you got; delete resources and fire requests outside one.

`fork_resource_version` does no I/O. It shares the source version's file, and
holds a per-file lock until its own commit so that a concurrent delete of the
file's last other reference sees the new row. Inside a transaction that commit is
only a savepoint, so the lock would end before the row is visible and the delete
could remove the file. Fork outside the transaction.

The asynchronous `mah.http` calls raise instead of reporting through their
callback, unlike every other error on that surface. Their callback runs on a
later goroutine, after your frame has returned but while the transaction may
still be open, so a `mah.db` write from inside it would escape the transaction --
answering the refusal there would build the escape the refusal exists to
prevent.

`mah.db.transaction` also refuses to run **inside a coroutine**. Its callback is
invoked from Go, which a coroutine cannot yield across, and a transaction that
could suspend would hold the write lock until something resumed it.

**What does not join it.** `mah.db.mrql_query` reads on a separate connection,
so it does not see the transaction's own uncommitted writes. `mah.start_job`
hands work to another goroutine: the job runs even if the transaction rolls
back, and its first write contends with the lock your transaction is holding.
Start jobs after the transaction returns.

Keep the callback short for the same reason: it holds the database write lock
for as long as it runs, and on SQLite every other writer in the process fails
once its `busy_timeout` expires.
On PostgreSQL the transaction also takes the locks that group updates, merges,
deletes and account changes take, as its first statements, so a group update
inside it cannot deadlock against a concurrent merge. Those operations wait
for your transaction to finish. Your transaction waits up to 5 seconds for any
of them already running; if they are still running then, `mah.db.transaction`
returns `nil` and an error starting `plugin transaction not started: a group
or account change is in progress`, your callback does not run, and nothing is
written, so you can try again later. The limit applies only to these locks, not
to the statements inside your callback. Sign-ins, API token creation and
user edits take the same account lock: a sign-in waits at most 2 seconds for
it and then fails with an error the user can retry, so keep transactions
short, especially in a hook that runs on every save.

**Nesting is a savepoint.** Calling `mah.db.transaction` while one is already
open marks a savepoint on it rather than opening a second transaction: your
inner block can fail and roll back on its own, and the outer one carries on. If
the outer transaction later rolls back, your committed inner block goes with it.

This matters more than it looks, because you may be nested without knowing. A
`before_*` hook runs inside the transaction of whichever plugin's write fired
it, so a hook that wraps its own work in `mah.db.transaction` is nesting inside
a stranger's. A savepoint gives it what it asked for without letting it discard
the caller's writes.

### Relationship Management

#### Tag Operations

Add or remove tags from resources, notes, or groups:

```lua
-- Add tags to a resource
local ok, err = mah.db.add_tags("resource", 42, {1, 3, 5})

-- Remove tags from a note
local ok, err = mah.db.remove_tags("note", 10, {2, 4})

-- Add tags to a group
local ok, err = mah.db.add_tags("group", 7, {1})
```

| Function | Parameters | Returns |
|----------|-----------|---------|
| `mah.db.add_tags(entity_type, id, tag_ids)` | entity type string, entity ID, array of tag IDs | `true` or `nil, error` |
| `mah.db.remove_tags(entity_type, id, tag_ids)` | entity type string, entity ID, array of tag IDs | `true` or `nil, error` |

Valid `entity_type` values: `"resource"`, `"note"`, `"group"`.

#### Group Operations

Add or remove group associations from resources or notes:

```lua
-- Add groups to a resource
local ok, err = mah.db.add_groups("resource", 42, {1, 2})

-- Remove groups from a note
local ok, err = mah.db.remove_groups("note", 10, {3})
```

| Function | Parameters | Returns |
|----------|-----------|---------|
| `mah.db.add_groups(entity_type, id, group_ids)` | entity type string, entity ID, array of group IDs | `true` or `nil, error` |
| `mah.db.remove_groups(entity_type, id, group_ids)` | entity type string, entity ID, array of group IDs | `true` or `nil, error` |

Valid `entity_type` values: `"resource"`, `"note"`.

#### Resource-Note Associations

Attach or detach resources from notes:

```lua
-- Attach resources to a note
local ok, err = mah.db.add_resources_to_note(10, {42, 43, 44})

-- Detach resources from a note
local ok, err = mah.db.remove_resources_from_note(10, {42})
```

| Function | Parameters | Returns |
|----------|-----------|---------|
| `mah.db.add_resources_to_note(note_id, resource_ids)` | note ID, array of resource IDs | `true` or `nil, error` |
| `mah.db.remove_resources_from_note(note_id, resource_ids)` | note ID, array of resource IDs | `true` or `nil, error` |

## mah.media -- Video and Audio

Requires the `media` capability. Separate from `image` on purpose: `mah.image`
transforms bytes the plugin already holds, while these read files out of the
user's library.

Every call reaches the file through the calling principal's own access, so a
group-limited caller cannot probe or cut a resource outside its subtree. What
you name is a resource id and a number -- never a path, and never an ffmpeg
argument.

All three need ffmpeg installed on the server; without it they return
`nil, error_string` saying so.

### mah.media.probe(resource_id)

```lua
local info, err = mah.media.probe(id)
if info then
    print(info.format.duration)          -- "12.480000"
    print(info.streams[1].codec_name)    -- "h264"
end
```

Only audio and video resources are accepted, which is what the capability's
label promises: on anything else ffprobe is a general metadata reader, and it
would hand back a photograph's EXIF including where it was taken.

Returns what ffprobe reports, nested as ffprobe writes it: a `format` table and
a `streams` array. The whole document is returned rather than a chosen few
fields, because which field matters depends on what you are doing --  duration,
codec, rotation, channel layout, frame rate.

### mah.media.extract_frame(resource_id, at_seconds, max_width)

```lua
local uri, err = mah.media.extract_frame(id, 12.5, 640)
```

Returns one frame as a `data:image/jpeg;base64,...` URI -- the same shape
`mah.image` takes, so the two compose directly. `at_seconds` defaults to 0 and
accepts fractions. `max_width` defaults to 0, meaning the video's own size, capped at 4096 -- the
frame travels back as a base64 string, and an 8K still is tens of megabytes of
it. It never upscales.

A timestamp past the end of the video is an error, not an empty string.

### mah.media.trim(resource_id, start, end, options)

```lua
-- Replace the resource's content with the clip (what the trim button does):
local ok, err = mah.media.trim(id, "0:30", "1:15", "the good part")

-- Or file the clip separately, leaving the source alone:
local clip, err = mah.media.trim(id, "0:30", "1:15",
                                 { into = "resource", name = "the good part" })
```

`start` and `end` accept `SS`, `MM:SS` or `HH:MM:SS`.

The fourth argument is a table, or a string for the comment. `into` chooses
what the clip becomes:

| `into` | Result |
|---|---|
| `"version"` (default) | A new version of the resource, replacing its current content. Returns `true`. |
| `"resource"` | A resource of its own, source untouched, inheriting the source's owner. Returns the new resource table. |

A misspelled `into` is refused rather than defaulted -- a typo that quietly
replaced a two-hour recording with a ten-second clip is not something you would
find out about in time.

### What all three refuse

Inside `mah.db.transaction`, all three are refused. Each waits for a video
processing slot, may copy the file and then runs a process, and holding a
transaction open across that holds the database's write lock for the whole of
it. A read that takes a minute is as bad as a write that does.

## mah.kv -- Key-Value Storage

Persistent key-value storage, partitioned by plugin name. Values are JSON-serialized before storage and JSON-deserialized on read, so Lua tables, strings, numbers, and booleans are all supported.

:::caution `mah.kv` is not scoped to the acting user

"Scoped" elsewhere in this application means confined to a group subtree, and
`mah.kv` is not. `plugin_kvs` carries no owner column and is not in the scoping
map, so when a group-limited user triggers your plugin, its `mah.kv` reads and
writes reach **every** key the plugin owns -- including keys written on behalf of
users in other subtrees. The partition is per plugin, not per principal.

Do not put per-user or per-subtree data in `mah.kv` if a group-limited account
can reach the code that reads it. Entity data belongs in `mah.db`, which *is*
bound to the acting principal's subtree.
:::

| Function | Returns | Description |
|----------|---------|-------------|
| `mah.kv.get(key)` | value or `nil` | Read a stored value |
| `mah.kv.set(key, value)` | `nil` | Write a value (overwrites existing) |
| `mah.kv.compare_and_set(key, expected, value)` | boolean | Write `value` only while the stored value is still `expected` |
| `mah.kv.delete(key)` | `nil` | Delete a stored key |
| `mah.kv.list([prefix])` | table of strings | List keys, optionally filtered by prefix |

Every `mah.kv` failure raises rather than returning an error, so wrap the call in `pcall` when the handler has to survive one. A revoked plugin is the exception: its `get` returns `nil` and its `list` returns an empty table, so neither can tell "no such key" from "plugin disabled", while `set`, `delete` and `compare_and_set` raise `kv store not available`.

| Constant | Description |
|----------|-------------|
| `mah.kv.ABSENT` | The expectation "nothing is stored under this key yet" |
| `mah.kv.max_value_size` | Largest serialized value a key may hold, in bytes (8388608) |

```lua
-- Store a table
mah.kv.set("config", { threshold = 0.8, model = "fast" })

-- Read it back
local config = mah.kv.get("config")
print(config.threshold)  -- 0.8

-- List keys with a prefix
local keys = mah.kv.list("cache_")
for _, key in ipairs(keys) do
    print(key)
end

-- Delete a key
mah.kv.delete("config")
```

Data is scoped by plugin name -- plugins cannot access another plugin's keys. To purge all KV data for a disabled plugin, use the `POST /v1/plugin/purge-data` endpoint.

### Updating a value another call may be updating

`mah.kv.set` overwrites whatever is there, so reading a value, changing it and writing it back loses any write that landed in between.

Inside one call it cannot happen. A plugin has one VM behind one mutex and every entry into its Lua holds that mutex for the whole call, so no other surface of the same plugin runs while yours does. Two arrangements fall outside that hold, and both are ordinary:

- **The read and the write are in different calls.** The function handed to `mah.start_job`, and the callback handed to an asynchronous `mah.http` call, both run after the call that registered them released the mutex, so nothing spans the pair. A value read in a page handler and written back from the job it started is exposed.
- **The server runs more than one process.** Each process has its own VM and its own mutex, and nothing orders one against another.

The one-VM hold is how this host runs plugins today, not a promise about how it always will.

`mah.kv.compare_and_set(key, expected, value)` writes only while the stored value is still `expected`. It returns `true` if it wrote and `false` if it did not, and a `false` writes nothing. The comparison runs inside the statement that writes, so nothing can slip between the two.

`expected` is serialized exactly as `mah.kv.set` serializes what it stores, so a value read back with `mah.kv.get` can be handed straight back as the expectation, tables included. Two expectations are special:

- `mah.kv.ABSENT` means "the key does not exist yet". Use it to create a key exactly once.
- `nil` means "the key holds `null`", because `mah.kv.set(key, nil)` stores a JSON null. A key holding null exists; it is not an absent key, and neither expectation is satisfied by the other's state.

```lua
-- Increment a counter without losing a concurrent increment.
for _ = 1, 5 do
    local current = mah.kv.get("count")
    local expected = mah.kv.ABSENT
    if current ~= nil then
        expected = current
    end
    if mah.kv.compare_and_set("count", expected, (current or 0) + 1) then
        break
    end
end

-- Claim a key exactly once. Only the first caller is told true.
if mah.kv.compare_and_set("lease", mah.kv.ABSENT, { owner = "importer" }) then
    -- nobody else held it
end
```

Inside `mah.db.transaction` the comparison sees the transaction's own uncommitted writes, and its result commits or rolls back with everything else in the block.

### Value size limit

A stored value may be at most `mah.kv.max_value_size` bytes of serialized JSON (8388608, or 8 MB). `mah.kv.set` and `mah.kv.compare_and_set` raise an error naming both the limit and the size offered, which unwinds the handler unless the call is wrapped in `pcall`.

To decide before writing rather than after failing, measure the value first. `mah.json.encode` runs the same encoder the store does, so the length it reports is the length that is checked:

```lua
local encoded = mah.json.encode(value)
if #encoded > mah.kv.max_value_size then
    mah.log("warning", "value too large for kv", { bytes = #encoded })
else
    mah.kv.set("cache", value)
end
```

## mah.log -- Logging

```lua
mah.log(level, message, [details])
```

Writes a log entry to the application activity log.

| Parameter | Type | Description |
|-----------|------|-------------|
| `level` | string | `"info"`, `"warning"`, or `"error"`; any other value is logged as `"info"` |
| `message` | string | Log message |
| `details` | table | Optional: additional context (JSON-serialized) |

```lua
mah.log("info", "Processing started", { resource_id = 42 })
mah.log("warning", "Rate limit approaching")
mah.log("error", "External API failed", { status = 500, url = "https://api.example.com" })
```

Log entries appear in the activity log with the plugin name as the entity name.

## mah.agent -- Requests to an AI

Needs the capability `agent`, best as an [optional one](./plugin-permissions.md#optional-capabilities). [Asking an AI from a Plugin](./plugin-agent.md) has the full description and a complete example.

| Function | Description |
|----------|-------------|
| `mah.agent.task(config)` | Registers a task in `init()`: `id`, `label`, `purpose`, `files`, `prepare(ctx)` and `done(ctx)`. |
| `mah.agent.status()` | `available`, `reason`, `provider`, `model`, `images` and `pdf` for the person whose request is being served. |

`prepare` describes a request and `done` gets the answer. Neither sends anything: a person sees each request in the review window and presses Send there.

## mah.start_job -- Background Jobs

```lua
local job_id = mah.start_job(label, fn)
```

Creates an async job and runs `fn(job_id)` in a background goroutine. Returns the job ID string immediately. Use this for long-running work outside of action handlers.

| Parameter | Type | Description |
|-----------|------|-------------|
| `label` | string | Display label for the job |
| `fn` | function | Callback receiving `job_id` as its argument |

```lua
local job_id = mah.start_job("Import data", function(jid)
    mah.job_progress(jid, 10, "Reading file...")
    -- do work...
    mah.job_progress(jid, 50, "Processing records...")
    -- more work...
    mah.job_complete(jid, { imported = 150 })
end)
```

The job appears in the job system and is tracked via SSE events. These limits apply:

- The callback runs under a 5 minute deadline, after which it is stopped and its job fails with the class `timeout`. The same bound applies to a `mah.schedule` run. If the plugin is disabled or the server shuts down while the callback runs, it is stopped at its next step and its job ends `interrupted`; see [When the server stops](./plugin-actions.md#when-the-server-stops).
- A job that has not started can be cancelled from the Jobs panel or the Job Center, and its callback then never runs. A running `mah.start_job` job cannot be cancelled.
- The job waits `queued` until its turn comes: in each server process a plugin runs one of its async actions, `mah.start_job` jobs and schedule runs at a time, its actions and jobs start in the order they were submitted, and the job also needs one of the process's 3 plugin job slots and room in the deployment's job budget (`-max-job-concurrency`). A job whose plugin is disabled before its turn comes never runs, and ends as cancelled. A job started from inside an action or another job of the same plugin therefore starts after that handler returns. A full budget never makes the call raise: it returns the job id at once, and the callback runs when a slot frees.
- The call raises `plugin has been disabled` instead of returning a job id when the plugin was disabled between the call and the registration.
- The job is recorded for the acting account, so it needs a role that may write. Called while a guest is viewing a page, shortcode or slot, or from a callback whose account was since deleted or disabled, the call raises `could not start the job: ...` and records nothing. With authentication off, and from `init`, there is no such check.

## mah.schedule -- Recurring Work

```lua
mah.schedule({ id = "poll-feed", every = "15m", handler = function(job_id) ... end })
```

Runs `handler` on a repeating interval. Call it from `init()`; it is a registration,
like `mah.on`, not an action.

This is the only way to make plugin code run when nobody is looking. Everything else
in this API fires in response to a request or an entity write, so a feed poller, a
retention policy or a nightly rollup cannot be written without it.

| Field | Type | Description |
|-----------|------|-------------|
| `id` | string | Names this schedule. 1-100 characters of letters, digits, `_` or `-`, unique within the plugin. |
| `every` | string | Interval, as a Go duration: `"30s"`, `"15m"`, `"6h"`. Minimum 30 seconds, maximum 365 days. |
| `handler` | function | Callback receiving `job_id`, exactly as `mah.start_job` does. |
| `overlap` | string | `"skip"` (default) or `"allow"`. What to do when a run is still going at the next due time. |
| `retry` | boolean | `false` (default) or `true`: running the handler again is safe. Offers **Retry** on an unsuccessful run. |
| `cancel` | boolean | `false` (default) or `true`: the handler may be stopped partway. Offers **Cancel** on a running run, as `cancel = true` does for an action; see [Cancelling a job](./plugin-actions.md#cancelling-a-job). |

`schedule` installs `mah.schedule` and nothing else. The handler's own body needs whatever it calls, so the example below also needs `jobs` (or `actions`) for the `job_*` reporters and `http` for `get_sync`.

```lua
function init()
    mah.schedule({ id = "poll-feed", every = "15m", handler = function(job_id)
        local res = mah.http.get_sync("https://example.com/feed.json")
        if res.error then
            mah.job_fail(job_id, res.error)
            return
        end
        -- ... create resources from the feed ...
        mah.job_complete(job_id, { items = 12 })
    end })
end
```

Each run appears in the job system as an ordinary background job, with progress
and SSE events, so `mah.job_progress`, `mah.job_complete` and `mah.job_fail` all
work exactly as they do inside `mah.start_job`. The job is recorded when the run
starts: a tick whose run cannot start, or whose operator may not run it (see
below), records no job.

### What a schedule survives, and what it does not

A schedule is durable: it is stored in the database and re-armed after a restart,
which a self-looping `mah.start_job` never could. The **handler** is not stored --
only the fact that this plugin declared this id. The two are matched by name every
time the scheduler looks, which is why:

- Disabling the plugin stops its schedules, and re-enabling resumes them.
- Renaming an `id` starts a new schedule rather than renaming the old one. The old
  row stays, inert, in case the rename is rolled back.
- Removing a `mah.schedule` call stops it. The row is not deleted, so restoring the
  call resumes it with its history.

### Who a schedule runs as

Every run executes as **the operator who enabled the plugin**, and that identity is
recorded when they enable it. `mah.db` is bound to that account's role and subtree
exactly as it would be inside one of their own requests, and the job appears in
their jobs panel.

Two consequences worth knowing before relying on a schedule:

- If that account is **deleted**, the schedule stops. It does not fall back to an
  administrator. There is no identity left to run it as, and an unattended timer
  holding an unbound database handle is not a safe default.
- If that account is **disabled**, loses the role to write, or may no longer use
  the plugin, each run is refused before it starts and no job is recorded. The
  schedule's last outcome reads `refused` with the reason, the run is not counted,
  and it is asked again at the next interval, so it runs again once the account
  may run it. Run now answers that the run did not start, and why.
- A plugin enabled at **startup** for the first time -- before any operator has
  enabled it in this deployment -- has no owner and does not run until one does.
  With authentication off this does not arise: every request is the root
  administrator, and that is who the schedule belongs to.

### Timing you should not rely on

- **The interval is a floor, not an appointment.** The scheduler wakes on its own
  tick (30 seconds by default, `-plugin-schedule-tick`), so a `"1m"` schedule runs
  roughly every minute, not on the minute.
- **A missed window is not made up.** If the process is down for ten hours, a
  15-minute schedule runs **once** when it comes back and then re-bases. Forty
  identical catch-up polls have the cost of forty and the value of one.
- **`overlap = "allow"` buys queueing, not parallelism.** A plugin still runs one
  thing at a time, so a second run waits for the first to release the plugin's VM.
  What it buys is that an overrunning run does not cause the next one to be skipped.
- **A run waits for the plugin's running background work.** A plugin runs one
  thing at a time. A schedule run goes ahead of the plugin's queued async actions
  and `mah.start_job` jobs, and waits for the one that is running. Under `"skip"`,
  a run that cannot start within 10 seconds (the plugin is busy, or the job budget
  is full) is not started and records no job, and the schedule stays due for the
  next tick. Under `"allow"` a ticked run waits for the plugin for as long as it
  takes, and is dropped only if no job slot or budget room frees within 10 seconds
  after that. A run started with Run now waits at most 10 seconds under either
  policy, and a Retry of a run waits as long as it takes, as a queued action does.
- **In a multi-process deployment each schedule still runs once.** Processes
  compete for each due run and exactly one wins.

## mah.http -- HTTP API

Supports both async (callback-based) and sync (blocking) requests.

### Constants

| Constant | Value |
|----------|-------|
| Default timeout | 10 seconds |
| Maximum timeout | 120 seconds |
| Maximum response body | 5 MB |
| Maximum redirects | 10 |
| Maximum concurrent requests | 16 |
| User agent | `mahresources-plugin/1.0` |

### Async Functions

Async functions return immediately. The callback fires later when the response arrives. Only `http://` and `https://` URLs are allowed.

#### mah.http.get(url, [options,] callback)

```lua
mah.http.get("https://api.example.com/data", function(response)
    if response.error then
        print("Error: " .. response.error)
        return
    end
    local data = mah.json.decode(response.body)
    -- process data...
end)
```

#### mah.http.post(url, body, [options,] callback)

```lua
mah.http.post("https://api.example.com/process",
    mah.json.encode({ input = "test" }),
    { headers = { ["Content-Type"] = "application/json" } },
    function(response)
        print(response.status_code, response.body)
    end
)
```

#### mah.http.request(method, url, options, callback)

```lua
mah.http.request("PUT", "https://api.example.com/item/1", {
    headers = { ["Content-Type"] = "application/json", ["Authorization"] = "Bearer token" },
    body = mah.json.encode({ status = "done" }),
    timeout = 30
}, function(response)
    print(response.status_code)
end)
```

#### Options Table

| Field | Type | Description |
|-------|------|-------------|
| `headers` | table | Key-value pairs of HTTP headers. `Sec-Fetch-Site` is left out: it is a browser's word about a page |
| `timeout` | number | Request timeout in seconds (max 120) |
| `body` | string | Request body (for `request()` only) |

#### Response Table

| Field | Type | Description |
|-------|------|-------------|
| `status_code` | number | HTTP status code |
| `status` | string | Full status text |
| `body` | string | Response body (truncated at 5 MB) |
| `truncated` | boolean | Whether the body was cut at the 5 MB limit. Present on every successful response, `false` when the whole body arrived |
| `headers` | table | Lowercase header names, comma-joined values |
| `url` | string | Request URL |
| `method` | string | Request method |

Check `truncated` before decoding, hashing or paginating a response. A cut body is
still a valid Lua string, so the damage surfaces wherever the plugin next reads it
rather than at the request that caused it.

```lua
if response.truncated then
    mah.log("warning", "response cut at the 5 MB limit", { url = response.url })
    return
end
```

On network error, the response contains `error` (string), `url`, and `method` instead.
That shape carries no `body`, and so no `truncated` either.

Callbacks are queued and executed on the plugin's VM thread with a 5-second deadline per callback.

### Sync Functions

Action handlers MUST use sync HTTP functions. An async callback cannot fire while the handler holds the VM lock; it is queued and only runs after the handler returns and releases the lock, which is too late to consume inside the handler. Use the sync functions to read a response within a handler.

Sync functions block the Lua execution until the response arrives.

The `timeout` option is a ceiling on what a plugin may ask for, not a promise that the caller will wait that long. Whenever the caller has a budget, and every plugin surface does, the timeout is lowered to whatever is left of it minus 250 ms. The budgets are 5 seconds for hooks, injections, shortcode, block and display renders and drained callbacks; 30 seconds for pages; and 5 minutes for async jobs and schedule runs. So a `get_sync` asking for the 10 second default inside a hook ends at about 4.75 seconds, and a budget already spent yields a response table with `error` set immediately.

#### mah.http.get_sync(url, [options])

```lua
local response = mah.http.get_sync("https://api.example.com/data")
if response.status_code == 200 then
    local data = mah.json.decode(response.body)
end
```

#### mah.http.post_sync(url, body, [options])

```lua
local response = mah.http.post_sync(
    "https://api.example.com/process",
    mah.json.encode({ input = "test" }),
    { headers = { ["Content-Type"] = "application/json" } }
)
```

Returns the same response table format as async functions.

## mah.json -- JSON API

### mah.json.encode(value)

Converts a Lua value to a JSON string. Returns the string on success, or `nil, error` on failure.

**Array detection**: A Lua table is treated as a JSON array if it has consecutive integer keys starting from 1 with no gaps and no string keys. All other tables are encoded as JSON objects.

```lua
mah.json.encode({1, 2, 3})           -- '[1,2,3]'
mah.json.encode({a = 1, b = 2})      -- '{"a":1,"b":2}'
mah.json.encode({1, 2, a = 3})       -- '{"1":1,"2":2,"a":3}' (mixed = object)
```

A table that contains itself, tables nested more than 200 deep, and a value that comes to more than 2,000,000 values once it is written out are errors. So they are for `mah.kv.set`, `ctx.json` and what a task of `mah.agent` returns.

### mah.json.decode(string)

Parses a JSON string into Lua values. Returns the value on success, or `nil, error` on failure.

| JSON Type | Lua Type |
|-----------|----------|
| object | table (string keys) |
| array | table (integer keys starting at 1) |
| number | number (float64) |
| boolean | boolean |
| null | nil |

```lua
local data, err = mah.json.decode('{"name": "test", "count": 42}')
if data then
    print(data.name, data.count)
end
```

### mah.json.array(table)

Marks a table as a JSON array and returns the same table. This is mainly needed
for empty lists: Lua's `{}` has no object/array distinction, so it otherwise
encodes as `{}`. The marked table works normally with `ipairs` and numeric
indexes, and both `mah.json.encode` and API `ctx.json` responses preserve its
array shape.

```lua
mah.json.encode({ items = mah.json.array({}) }) -- '{"items":[]}'
```

The table must contain only consecutive integer keys starting at 1.

## mah.image -- Image Processing

Image manipulation utilities that operate on base64 data URIs.

### mah.image.to_png(data_uri)

Converts a base64 image data URI to PNG for APIs that require that format.
Preserves decoded pixels, transparency, and dimensions without resizing or
padding. Existing PNG bytes are kept unchanged. For animated GIFs, only the
first frame is decoded; embedded metadata and color profiles are not copied
when converting other formats.

Returns `png_data_uri` on success, or `nil, error_string` on failure. Requires
the `image` capability and performs no filesystem or network access.

```lua
local png_uri, err = mah.image.to_png(data_uri)
if not png_uri then
    error("PNG conversion failed: " .. err)
end
```

### mah.image.pad_to_aspect_ratio(data_uri, target_ratio)

Pads an image with white borders so it exactly matches the target aspect ratio, without stretching or cropping the original content.

| Parameter | Type | Description |
|-----------|------|-------------|
| `data_uri` | string | A `data:image/...;base64,...` URI |
| `target_ratio` | string | Aspect ratio such as `"16:9"`, `"1:1"`, or `"4:3"` |

Returns `padded_data_uri` (string), `new_width` (number), `new_height` (number) on success, or `nil, error_string` on failure. Check the first return value before using it.

```lua
local padded, w, h = mah.image.pad_to_aspect_ratio(data_uri, "16:9")
if not padded then
    print("Error: " .. w)  -- error string is the second return value
    return
end
```

## mah.util -- Clock, Encoding, Hashing

The primitives a plugin cannot build for itself inside the sandbox. The VM opens
`base`, `table`, `string`, `math` and `coroutine` and nothing else, so without
these a plugin has no clock, no base64, and no way to verify a signature.

Every function is a direct wrapper over Go's standard library with no
filesystem, process or network reach.

| Function | Returns |
|----------|---------|
| `mah.util.now()` | Unix seconds as a number, fractional |
| `mah.util.now_iso()` | RFC3339 timestamp in **UTC** |
| `mah.util.today()` | The server's calendar date in its local zone, `YYYY-MM-DD` |
| `mah.util.base64.encode(str)` | Base64 string |
| `mah.util.base64.decode(str)` | Decoded string, or `nil, error_string` |
| `mah.util.hex.encode(str)` | Lowercase hex string |
| `mah.util.hex.decode(str)` | Decoded string, or `nil, error_string` |
| `mah.util.sha256(str)` | Lowercase hex digest |
| `mah.util.hmac_sha256(key, message)` | Lowercase hex digest |
| `mah.util.secure_compare(a, b)` | Boolean, constant-time for equal-length inputs |

`now_iso()` is UTC deliberately: local-offset timestamps compare
lexicographically against UTC bounds and mis-sort silently.

`today()` is for the other kind of date. A note's `StartDate` and `EndDate` are
wall-clock values without a zone (the host parses the `YYYY-MM-DDTHH:MM` it
is given with no zone), so whether a due date has passed is a question for the local
calendar. The date part of `now_iso()` is UTC's, which is a day away from the
local date for part of every day outside UTC; compare a note's date with
`today()` instead.

### Verifying a webhook signature

The reason `hmac_sha256` and `secure_compare` exist -- a `mah.api` endpoint that
cannot check a signature has to trust every caller. `ctx.body` is the body after
the host removes the `csrf_token` field (see the table below), so sign a content
type the host leaves unchanged, such as `application/json`; a signature over an
urlencoded or multipart form that carries `csrf_token` will not verify:

```lua
mah.api("POST", "hook", function(ctx)
    local secret = mah.get_setting("webhook_secret")
    local expected = mah.util.hmac_sha256(secret, ctx.body)
    -- ctx.headers keys are lowercased.
    local supplied = ctx.headers["x-signature"] or ""
    if not mah.util.secure_compare(expected, supplied) then
        ctx.status(401)
        ctx.json({ error = "bad signature" })
        return
    end
    ctx.json({ ok = true })
end)
```

`ctx.body` is the request body as sent, except that a URL-encoded body
(`application/x-www-form-urlencoded`) has its `csrf_token` pairs removed, on
Bearer and auth-off requests too. An HMAC over such a body that contains a
`csrf_token` field will not match what the sender signed, so this recipe works
unchanged for JSON and other bodies but not for form-encoded webhooks that carry
that field.

Compare digests with `secure_compare`, not `==`: string equality returns as soon
as it finds a differing byte, which leaks the expected value through timing.

### Caching with a TTL

`mah.kv` round-trips Lua tables through JSON, so a cached value can carry its own
timestamp -- which is what makes it expirable:

```lua
local cached = mah.kv.get("rates")
if cached and (mah.util.now() - cached.fetched_at) < 3600 then
    return cached.value
end

local response = mah.http.get_sync(RATES_URL)
if response.status_code ~= 200 then
    return cached and cached.value or nil   -- serve stale rather than nothing
end
mah.kv.set("rates", { value = response.body, fetched_at = mah.util.now() })
return response.body
```

## mah.api -- JSON API Endpoints

Register custom JSON API endpoints accessible at `/v1/plugins/{pluginName}/{path}`. A request body is capped at 1 MB, checked before the handler runs.

### mah.api(method, path, handler, [opts])

| Parameter | Type | Description |
|-----------|------|-------------|
| `method` | string | HTTP method: `"GET"`, `"POST"`, `"PUT"`, or `"DELETE"` |
| `path` | string | Endpoint path (alphanumeric, hyphens, underscores, slashes) |
| `handler` | function | Receives a context table with request data and response helpers |
| `opts` | table | Optional. `{ timeout = 30 }` -- seconds (default 30, max 120) |

### Handler Context

The handler receives a single `ctx` table:

| Field | Type | Description |
|-------|------|-------------|
| `ctx.path` | string | Full request URL path |
| `ctx.method` | string | HTTP method |
| `ctx.query` | table | URL query parameters |
| `ctx.params` | table | Always empty for `mah.api` handlers; parse `ctx.body` instead |
| `ctx.headers` | table | Request headers (lowercase keys) |
| `ctx.body` | string | The request body as sent, minus the `csrf_token` field (see below). `nil` when the request carries no body |
| `ctx.principal` | table | The authenticated caller: `userId`, `username`, `role`, `isAdmin`, `scopeGroupId`, `superUser`. Absent when the request carries no principal |
| `ctx.json(data)` | function | Set the JSON response body |
| `ctx.status(code)` | function | Set the HTTP status code (default: 200) |

`ctx.headers` omits `authorization`, `proxy-authorization`, `cookie` and `x-csrf-token`, so a plugin never sees the caller's credential, and a header sent more than once arrives as an array of strings rather than one string. `ctx.query` and `ctx.params` omit `csrf_token` for the same reason, and so do `ctx.path` (the parameter is removed from the URL's query string) and `ctx.body`. In an urlencoded body (or one with no content type) the `csrf_token` pair is removed; in a multipart body the `csrf_token` part is removed, with every other part kept byte for byte. If a multipart body cannot be parsed (no boundary delimiter or close delimiter, or a malformed part header), `ctx.body` is the empty string. Other body types, such as JSON, reach the handler unchanged. An endpoint that needs to authenticate its own callers should use a header name of its own or a signature over the body, and `ctx.principal` is what tells it who the application already authenticated.

### Response Behavior

| Scenario | Status | Body |
|----------|--------|------|
| `ctx.json()` called | 200 (or custom via `ctx.status()`) | JSON-encoded data |
| `ctx.json()` not called | 204 No Content | Empty |
| Handler error | 500 | `{"error": "internal plugin error"}` |
| Handler timeout | 504 | `{"error": "handler timed out after <duration>"}` |
| `mah.abort()` called | 400 (or a custom code set via `ctx.status()`) | `{"error": "reason"}` |
| Path not found | 404 | `{"error": "endpoint not found"}` |
| Wrong HTTP method | 405 | `{"error": "method not allowed"}` |
| Request body over 1 MB | 413 | `{"error": "request body too large"}` |
| Request body could not be read | 400 | `{"error": "failed to read request body"}` |
| Caller went away while the plugin's VM was busy | 503 | `{"error": "plugin was busy and the request was abandoned before its VM became free"}` |

### Example

```lua
function init()
    -- GET endpoint returning JSON
    mah.api("GET", "stats", function(ctx)
        local total = mah.db.count_notes({})
        ctx.json({ total_notes = total, query = ctx.query })
    end)

    -- POST endpoint with custom status
    mah.api("POST", "webhook", function(ctx)
        local payload = mah.json.decode(ctx.body)
        mah.kv.set("last_webhook", payload)
        ctx.status(201)
        ctx.json({ received = true })
    end, { timeout = 60 })

    -- DELETE with no body
    mah.api("DELETE", "cache", function(ctx)
        mah.kv.delete("cached_data")
        ctx.status(204)
    end)
end
```

Duplicate registrations for the same method + path overwrite the previous handler.

## mah.block_type -- Plugin Block Types

Register a custom block type for the note block editor. Call during `init()`.

When `description` is present, the block is also included automatically on the
plugin's generated documentation page. Its page names the full registered type,
shows the default content and state, JSON Schema validation rules, and any
availability filters, and attempts a read-only view preview using those defaults. A preview is intentionally omitted
when the renderer needs live application data; documentation never creates a
note or runs a write-capable block just to produce a preview. The preview uses
an isolated context, not the docs visitor's request: host data, network, KV,
media, downloads, jobs, and sleep calls are unavailable.

### mah.block_type(config)

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `config.type` | string | Yes | Block type name (lowercase, alphanumeric and hyphens, max 50 chars). Automatically prefixed as `plugin:<pluginName>:<type>` |
| `config.label` | string | Yes | Display label in the block type picker |
| `config.render_view` | function | Yes | Lua function that returns an HTML string for view mode |
| `config.render_edit` | function | Yes | Lua function that returns an HTML string for edit mode |
| `config.icon` | string | No | Icon for the block type picker |
| `config.description` | string | No | Description of the block type |
| `config.scripts` | table | No | Ordered JavaScript paths relative to this plugin's `public/` directory, e.g. `{"core.js", "editor.js"}` |
| `config.content_schema` | table | No | JSON Schema (as Lua table) for content validation |
| `config.state_schema` | table | No | JSON Schema (as Lua table) for state validation |
| `config.default_content` | table | No | Default content for new blocks |
| `config.default_state` | table | No | Default state for new blocks |
| `config.filters` | table | No | Restrict availability by `note_type_ids` and/or `category_ids` |

### Filters

```lua
filters = {
    note_type_ids = {2},   -- the note's own Note Type
    category_ids  = {7},   -- the Category of the note's OWNING GROUP
}
```

A note has no category of its own, so `category_ids` means "owned by a group in
one of these categories". Both filters are AND-joined, and an empty filter
admits every note. A note that is untyped cannot satisfy `note_type_ids`, and
one that is unowned (or owned by a group with no category) cannot satisfy
`category_ids` -- an unset value is not a wildcard.

The same rule governs both halves: the "+ Add Block" picker lists only the types
a note may use (`GET /v1/note/block/types?noteId=N`), and creating a block the
filters exclude is refused.

### Render Functions

Both `render_view` and `render_edit` receive a context table:

| Field | Type | Description |
|-------|------|-------------|
| `ctx.block.id` | number | Block ID |
| `ctx.block.content` | table | Block content (parsed from JSON) |
| `ctx.block.state` | table | Block state (parsed from JSON) |
| `ctx.block.position` | string | Lexicographic ordering key |
| `ctx.note.id` | number | Parent note ID |
| `ctx.note.name` | string | Parent note name |
| `ctx.note.note_type_id` | number | Parent note's note type ID |
| `ctx.settings` | table | Plugin settings key-value pairs; empty in an isolated documentation preview |
| `ctx.preview` | boolean | `true` only for an isolated documentation preview; settings, database, KV, MRQL, network, media, download, job, and sleep APIs are unavailable |

Each function must return an HTML string. Use `mah.html_escape(str)` to escape user-provided content.

The rendered HTML is served via `GET /v1/plugins/{pluginName}/block/render?blockId={id}&mode=view|edit` (see [Custom Block Types](./custom-block-types.md#plugin-block-render-endpoint)).

The native block editor uses `POST /v1/plugins/block/render-batch`. Successful
renders may also return `scripts`, keyed by block ID, containing the registered
asset URLs under `/plugins/<pluginName>/public/`. The editor loads these scripts
in declaration order before mounting the returned block HTML, and shares each
load across blocks and mode changes on the page. A failed load reports a block
render error instead of exposing inactive controls. No scripts are loaded for a
failed or unauthorized render, and declarations cannot name remote URLs or paths
outside the plugin's public directory. Omitting `scripts` preserves existing
block behavior; the single-block HTML endpoint's response is unchanged.

Use this option for block event handlers instead of depending on a taxonomy's
`CustomHeader`, which an operator can customize. Runtime scripts should install
delegated handlers or custom elements and guard against repeat initialization
when the same script also appears in a page template. Scripts placed inside the
rendered HTML are not executed by the native editor.

### Example

```lua
function init()
    mah.block_type({
        type = "quote",
        label = "Quote",
        icon = "Q",
        description = "A styled quotation block",
        content_schema = {
            type = "object",
            properties = {
                text = { type = "string" },
                author = { type = "string" }
            },
            required = {"text"}
        },
        default_content = { text = "", author = "" },
        default_state = {},
        render_view = function(ctx)
            local html = '<blockquote class="border-l-4 pl-4 italic">'
            html = html .. '<p>' .. mah.html_escape(ctx.block.content.text or "") .. '</p>'
            if ctx.block.content.author then
                html = html .. '<footer>— ' .. mah.html_escape(ctx.block.content.author) .. '</footer>'
            end
            return html .. '</blockquote>'
        end,
        render_edit = function(ctx)
            return '<div>'
                .. '<textarea name="text">' .. mah.html_escape(ctx.block.content.text or "") .. '</textarea>'
                .. '<input name="author" value="' .. mah.html_escape(ctx.block.content.author or "") .. '">'
                .. '</div>'
        end,
        filters = {
            note_type_ids = {1, 2}
        }
    })
end
```

## mah.display_type -- Custom Display Renderers

Register a custom display renderer for the schema-driven metadata display on detail views. When a schema property has `"x-display": "plugin:<pluginName>:<type>"`, the plugin's render function is called to produce the HTML.

### mah.display_type(config)

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `config.type` | string | Yes | Display type name (lowercase, alphanumeric and hyphens, max 50 chars). Automatically prefixed as `plugin:<pluginName>:<type>` |
| `config.label` | string | Yes | Human-readable label for this renderer |
| `config.render` | function | Yes | Lua function that returns an HTML string |

### Render Function

The `render` function receives a context table:

| Field | Type | Description |
|-------|------|-------------|
| `ctx.value` | table | The object value from the entity's metadata |
| `ctx.schema` | table | The JSON Schema of the property |
| `ctx.field_path` | string | Dot-notation path (e.g., `"images"`) |
| `ctx.field_label` | string | Display label (e.g., `"Image Gallery"`) |
| `ctx.entity_type` | string | `"resource"`, `"note"` or `"group"`; empty string in the schema editor's preview, which is bound to no stored entity |
| `ctx.entity_id` | number | The entity's ID; `0` in the schema editor's preview |
| `ctx.settings` | table | Plugin settings key-value pairs |

`entity_type` and `entity_id` let a renderer link back to what it is rendering
or fetch a related record. Like `ctx.value`, they are supplied by the browser:
use them to look something up and to build a link, never as proof of who is
asking. Nothing in this context authorizes a write.

The function must return an HTML string. The HTML is rendered inside the metadata panel on the detail page, inheriting Tailwind CSS classes from the host page.

The render endpoint is `POST /v1/plugins/{pluginName}/display/render` with a 5-second timeout.

### Listing Installed Renderers

```
GET /v1/plugin/displayTypes
```

Returns every registered display type as `{ type, label, pluginName }`, where
`type` is the full `plugin:<pluginName>:<type>` string that `x-display` expects.
Use it to offer a picker instead of asking schema authors to hand-type the
string -- a typo in `x-display` degrades silently to the default renderer.

Note the singular `/v1/plugin/` prefix: the catalogue enumerates registrations
and runs no plugin code, unlike the `/v1/plugins/...` endpoints.

### Schema Usage

Add `x-display` to a property in the Category's MetaSchema:

```json
{
  "type": "object",
  "properties": {
    "gallery": {
      "type": "object",
      "x-display": "plugin:my-plugin:image-grid",
      "properties": { "images": { "type": "array" } }
    }
  }
}
```

When `x-display` is set on an object property, the object is passed whole to the renderer (not flattened into individual fields).

### Example

```lua
function init()
    mah.display_type({
        type = "color-swatch",
        label = "Color Swatch",
        render = function(ctx)
            local hex = ctx.value.hex or "#000000"
            local name = ctx.value.name or hex
            return '<div style="display:flex;align-items:center;gap:8px;">'
                .. '<div style="width:24px;height:24px;border-radius:4px;background:'
                .. mah.html_escape(hex) .. ';border:1px solid #e5e7eb;"></div>'
                .. '<span>' .. mah.html_escape(name) .. '</span>'
                .. '</div>'
        end
    })
end
```

## mah.meta_editor -- Pattern-Matched Custom Metadata Editors

Register a custom metadata editor that automatically activates on Resource, Note, and Group create/edit forms (both schema-driven and free-form metadata) when a field matches its declarative rules, or when selected explicitly via `"x-editor": "plugin:<pluginName>:<type>"`. Call during `init()` (requires the `render` capability).

### mah.meta_editor(config)

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `config.type` | string | Yes | Editor name (lowercase, alphanumeric and hyphens, max 50 chars). Namespaced as `plugin:<pluginName>:<type>` |
| `config.label` | string | Yes | Human-readable label shown in headers, toggles, and the Visual Schema Editor picker |
| `config.render` | function | Yes | Lua function returning an HTML string or `{ html = "...", ui = { ... } }` |
| `config.description` | string | No | Short description of the editor |
| `config.priority` | number | No | Integer priority in `[-1000, 1000]` (default `0`); higher wins when multiple editors match |
| `config.match` | table | No | Declarative auto-activation rules (omit or leave empty for explicit `x-editor` only) |
| `config.ui` | table | No | Presentation and chrome options (`layout`, `hide_label`, `hide_description`, `allow_raw_toggle`, `accent_color`, `min_height`) |
| `config.scripts` | table | No | Ordered relative `.js` paths under this plugin's `public/` directory (max 16) |
| `config.styles` | table | No | Ordered relative `.css` paths under this plugin's `public/` directory (max 16) |

### Match Rules (`config.match`)

All specified rules in `match` are AND-joined. Within list fields (except `object_keys`, which requires every listed key), any entry matches:

- `paths`: array of dot-path glob patterns (`"rating"`, `"*.color"`, `"*_color"`, `"**.rating"`).
- `path_regex`: portable regex matched against the dot-path (optional leading `(?i)` and `(?:...)` non-capturing groups; Go-only flags, `(?P<...>)`, `\A`, `\z`, and POSIX classes are rejected).
- `entity_types`: subset of `{"resource", "note", "group"}`.
- `category_ids`: array of positive Category / Resource Category / Note Type IDs.
- `schema_types`: JSON Schema types (`"string"`, `"number"`, `"integer"`, `"boolean"`, `"object"`, `"array"`, `"null"`).
- `schema_formats`: JSON Schema `format` values (e.g. `{"color"}`).
- `object_keys`: keys that must all exist on `schema.properties` or the runtime object value (enables shape-based matching in both schema and free-form modes).
- `value_types`: runtime JSON value types (empty newly-added free-form rows match `"null"`).

### Presentation Options (`config.ui`)

- `layout`: `"inline"` (default), `"full"`, `"card"`, or `"seamless"`.
- `hide_label` / `hide_description`: booleans letting the plugin render its own heading/description inside its HTML.
- `allow_raw_toggle`: boolean (default `true`) controlling the keyboard-accessible **Default editor** fallback toggle.
- `accent_color`: `#RGB` or `#RRGGBB` hex accent color on `card` borders.
- `min_height`: bounded CSS length (`px` up to 600, `rem`/`em` up to 40) to prevent layout shift while loading.

`render(ctx)` receives `{ value, schema, field_path, field_label, required, concrete, entity_type, entity_id, category_id, meta, mode, editor_id, field_id, label_id, description_id, error_id, can_write, read_only, settings }`. Always escape untrusted values with `mah.html_escape(...)`, put `type="button"` on every `<button>` inside editor markup, scope CSS selectors under `[data-plugin-meta-editor="plugin:<name>:<type>"]`, and rely on JS `validate()` + ARIA attributes rather than native HTML `required`/`pattern`/`min`/`max` attributes.

### Client-Side SDK & Events

Scripts registered via `config.scripts` can attach rich interactive behavior through `window.MahMetaEditors.register("plugin:<name>:<type>", { mount(root, ctx) })`:

- `ctx.setValue(nextValue)` commits structured JSON values directly to the form (`undefined` clears an optional field).
- `ctx.setError(message | null)` displays or clears an inline `role="alert"` error.
- `ctx.requestRawFallback()` switches the field to the built-in default editor.
- Returning `{ update(nextCtx), validate(value, ctx), focus(), destroy() }` integrates with external updates (`nextCtx.changed`), form submit validation (if `validate` returns empty on a `required` field whose value is still unset/`null`/`""`, the host enforces a required fallback error), keyboard focus restoration, and cleanup.
- HTML-only editors can alternatively dispatch bubbling `mah-meta-editor-change` (`{ detail: { value } }`) and `mah-meta-editor-validate` (`{ detail: { valid, error } }`) events inside the editor container.

### HTTP Endpoints

- `GET /v1/plugin/metaEditors`: lists registered metadata editors accessible to the current principal.
- `POST /v1/plugins/{pluginName}/meta-editor/render`: renders `{ html, scripts, styles, ui, read_only }` for `{ type: "<editorName>", ... }` (5-second timeout, CSRF-protected).

## mah.shortcode -- Custom Shortcodes

Register a custom shortcode that can be used in category Custom render locations. Call during `init()`.

### mah.shortcode(table)

```lua
mah.shortcode({
    name = "rating",              -- required, lowercase kebab-case
    label = "Star Rating",        -- required, display label
    render = function(ctx)        -- required, returns HTML string
        local max = tonumber(ctx.attrs.max) or 5
        return "<span>" .. string.rep("★", max) .. "</span>"
    end
})
```

Usage in a Custom field: `[plugin:my-plugin:rating max="5"]`

### Parameters

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `name` | string | Yes | Shortcode name (lowercase kebab-case, max 50 chars). Automatically prefixed as `plugin:<pluginName>:<name>` |
| `label` | string | Yes | Human-readable display label |
| `render` | function | Yes | Lua function that returns an HTML string |
| `description` | string | No | Feature description, parsed exactly as the `mah.doc` field of the same name |
| `attrs` | table | No | Array of `{name, type, required, description, default}` parameter docs |
| `examples` | table | No | Array of `{title, code, notes, example_data}` usage examples |
| `notes` | table | No | Array of note strings |

A shortcode carrying a non-empty `description` is documented in place, so it needs no separate `mah.doc` entry.
Enabled plugin shortcodes are also added to the template-generation model's request-time shortcode reference. Provide a precise `description`, every accepted attribute in `attrs`, representative `examples`, and behavioral `notes` so generated templates can use the shortcode correctly. All shortcodes bundled with Mahresources are required to provide those fields; a shortcode with no attributes still supplies the other three.

### Render Context

The `render` function receives a single `ctx` table:

| Field | Description |
|-------|-------------|
| `ctx.entity_type` | `"group"`, `"resource"`, or `"note"` |
| `ctx.entity_id` | Entity ID |
| `ctx.value` | Entity's full Meta as a Lua table. It is an empty table when the Meta is not a JSON object or does not decode completely, for example when it holds a number too large for a 64-bit float. The built-in `[meta]`, `[each]` and `[conditional]` shortcodes treat such a Meta the same way |
| `ctx.read_only`, `ctx.can_write` | Opposite booleans derived from the request write capability. Forced read-only rendering overrides permission; a missing principal is read-only. |
| `ctx.attrs` | Shortcode attributes as a key-value table |
| `ctx.settings` | Plugin settings key-value pairs |
| `ctx.inner_content` | Content between opening and closing tags (empty for self-closing shortcodes) |
| `ctx.is_block` | `true` if the shortcode was used as a block `[name]...[/name]`, `false` otherwise |
| `ctx.entity` | The full entity as a Lua table (fields vary by type). Present only when the render was given an entity |
| `ctx.presentation` | Host-resolved `scope`, `parent`, and `root` group tables (`id`, `name`, `category`) when available. Collection and MRQL surfaces batch these values so renderers can show ownership without per-item DB calls |

### Name Rules

Must match `^[a-z][a-z0-9_-]{0,49}$`. The system expands the shortcode name to `plugin:<plugin-name>:<shortcode-name>` automatically.

### Execution

Server-side at template render time. 5-second timeout per render call. Returned HTML goes back through the shortcode processor before it is inlined into the page (see [Nested Shortcodes](#nested-shortcodes)). Use `mah.html_escape(str)` when rendering user-supplied content.

### Block Shortcodes

Plugin shortcodes support block mode. When used as `[plugin:name:sc]content[/plugin:name:sc]`, the render function receives `ctx.inner_content` with the raw content between tags, and `ctx.is_block = true`.

### Nested Shortcodes

Shortcodes in the returned HTML are expanded after the render function returns. This holds for both forms: whether the author wrapped a body says nothing about what the render function emits. Expansion is bounded by the same nesting depth limit as every other shortcode, so a shortcode that emits itself stops instead of looping, and an `[mrql]` emitted this way spends the page's inline query budget like one an author wrote.

Only a successful render is expanded. A render function that raises produces a marker naming the shortcode with the error in its `title` attribute, and a caller who may not reach the plugin gets a neutral comment. Neither is re-processed, so an error message quoting whatever the plugin was handed cannot steer the page.

Run text you do not control through `mah.html_escape` before printing it. It escapes the square brackets along with the HTML metacharacters, because this is the output context where they matter: shortcode syntax somebody typed into a meta field would otherwise be expanded on the page that printed it, under the reader's scope rather than the writer's.

In docs preview, shortcodes inside plugin output are not expanded (they render as literal text). This is a preview-only limitation.

### Example

```lua
function init()
    mah.shortcode({
        name = "rating",
        label = "Star Rating",
        render = function(ctx)
            local value = tonumber(ctx.attrs.value) or 0
            local max = tonumber(ctx.attrs.max) or 5
            local stars = string.rep("★", value) .. string.rep("☆", max - value)
            return '<span title="' .. value .. '/' .. max .. '" class="text-yellow-500">'
                .. stars .. '</span>'
        end
    })
end
```

## mah.doc -- General Plugin Documentation

Register a documentation entry for any plugin feature (actions, pages, settings, or custom categories). Entries appear on the plugin's documentation page alongside shortcode docs. Call during `init()`.

### mah.doc(table)

```lua
mah.doc({
    name = "colorize",              -- required, lowercase kebab-case
    label = "Colorize Action",      -- required, display label
    description = "Colorize a black and white image using AI.",
    category = "Action",            -- optional grouping label
    attrs = {                       -- optional parameter docs
        { name = "model", type = "string", required = false, description = "AI model to use", default = "default" }
    },
    examples = {                    -- optional usage examples
        { title = "Basic usage", code = "Select a B&W image and run the action" }
    },
    notes = {                       -- optional notes
        "Requires an API key in plugin settings."
    }
})
```

### Parameters

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `name` | string | Yes | URL slug (lowercase kebab-case, max 50 chars, must match `^[a-z][a-z0-9_-]{0,49}$`) |
| `label` | string | Yes | Human-readable display label |
| `description` | string | No | Feature description |
| `category` | string | No | Grouping label (e.g. "Action", "Page") |
| `attrs` | table | No | Array of `{name, type, required, description, default}` parameter docs |
| `examples` | table | No | Array of `{title, code, notes, example_data}` usage examples |
| `notes` | table | No | Array of note strings |

Doc entry names must be unique within a plugin and must not conflict with shortcode names in the same plugin.

## mah.get_setting(key)

Returns the value of a plugin setting, or `nil` if not set.

```lua
local api_key = mah.get_setting("api_key")  -- string
local max_size = mah.get_setting("max_size") -- number
local enabled = mah.get_setting("enabled")   -- boolean
```

Values are returned with their correct Lua type based on the setting definition.

## mah.sleep(seconds)

Blocks the calling plugin VM for the given number of seconds. The value is clamped to the range `[0, 30]`: negatives become `0` and anything above `30` becomes `30`. Useful for polling an external async API from within a sync action handler.

The sleep ends early when the call is stopped: its time limit passes (5 seconds for a hook, 5 minutes for an async handler), or the host stops an async handler because the job was cancelled, its plugin was disabled or the server is shutting down. The handler then raises at its next instruction.

```lua
mah.sleep(2)  -- pause for 2 seconds
```

## mah.abort(reason)

Aborts the current operation (hook or action) with a message. Works in before hooks and action handlers.

```lua
mah.abort("Invalid input: name is required")
```

In before hooks, this cancels the entity operation. In action handlers, this returns `{ success = false, message = reason }`.

## mah.html_escape(str)

Escapes a string for safe output. Replaces `&`, `<`, `>`, `"`, `'`, `[` and `]` with their HTML entity equivalents.

The square brackets are escaped because plugin output is re-processed as shortcode source, so text a plugin does not control would otherwise run as a shortcode. Browsers render the entities as the characters themselves, in text and in attribute values alike, so escaped text reads exactly as it was written.

| Parameter | Type | Description |
|-----------|------|-------------|
| `str` | string | The string to escape |

Returns the escaped string.

```lua
local safe = mah.html_escape('<script>alert("xss")</script>')
-- Result: &lt;script&gt;alert(&quot;xss&quot;)&lt;/script&gt;
```

Use this in `render_view` and `render_edit` functions to prevent XSS when rendering user-provided content.

## mah.inject(slot, fn, [opts])

Registers `fn` to render HTML into an injection slot; call it from `init()`. The
slots, the context `fn` receives and how the results are combined are described
in [Injections](./plugin-hooks.md#injections). Requires the `inject` capability.

| Parameter | Type | Description |
|-----------|------|-------------|
| `slot` | string | One of the [slot names](./plugin-hooks.md#slot-names); any other name fails the load |
| `fn` | function | Receives the context table and returns an HTML string |
| `opts` | table | Optional. The only key is `max_wait` |

| Option | Type | Description |
|--------|------|-------------|
| `max_wait` | number | Seconds a render waits for this plugin's VM before it skips this injection, more than `0` and at most `5`. Without it a render waits for as long as the request does. |

A `max_wait` outside that range or of another type, any other key, or an `opts`
that is not a table fails the plugin's load with an error naming `max_wait`.
Skipping is the plugin's call to make, which is why it is per injection: use
`max_wait` on optional widgets, never on output the page depends on, such as a
`head` stylesheet. See [Optional Injections](./plugin-hooks.md#optional-injections-max_wait).

```lua
mah.inject("group_detail_sidebar", render_card, { max_wait = 0.25 })
```

## mah.vm_contended()

Returns `true` when somebody has waited for this plugin's VM while the current
call holds it, that is since this call last took the VM: an injection or another
render, a hook, a page or an API request of the same plugin, or one of its own
callbacks -- an async `mah.http` callback or a command callback, so a job that
starts an async request and keeps working will see its own callback waiting.
It stays `true` for the rest of the call, even if the waiter has since given up
-- an injection that waited out its `max_wait` and was skipped still counts. It
is always installed and reads nothing but the plugin's own VM.

A plugin's VM runs one call at a time, so a long job step holds up every page
that renders the plugin's injections. A job loop that checks `mah.vm_contended()`
can stop early, hand the VM back and pick up where it left off:

```lua
-- pending_items() and process() are the plugin's own; process() records each
-- item as done (in mah.kv, say), so a new run starts where this one stopped.
local function drain(job_id)
    local done = 0
    for item in pending_items() do
        process(item)
        done = done + 1
        -- Always do some work per run, so a busy page cannot starve the job,
        -- then yield as soon as somebody is waiting for the VM.
        if done >= 25 and mah.vm_contended and mah.vm_contended() then
            mah.job_complete(job_id, { processed = done, message = "Yielded; continuing in a new job." })
            -- start_job raises when the plugin is being disabled -- likely
            -- here, since a disable waits for the VM too. This run is already
            -- complete, and the next one starts where it stopped.
            pcall(mah.start_job, "Drain (continued)", drain)
            return
        end
    end
    mah.job_complete(job_id, { processed = done })
end
```

Jobs, async actions and schedule runs of the same plugin wait in the plugin's
own queue rather than on its VM, so they do not set the signal for each other:
it reports the calls that do not queue there -- renders, hooks, pages, API
requests and callbacks. The job at the head of the queue waits on the VM like any other call,
so it does set the signal for whatever is holding the VM ahead of it. The `mah.vm_contended and` guard keeps the loop working on hosts
older than this function, where it is absent.

## Job Progress Functions

Available in async action handlers and `mah.start_job` callbacks. See [Plugin Actions](./plugin-actions.md) for full details.

| Function | Description |
|----------|-------------|
| `mah.job_progress(job_id, percent, message)` | Report progress (0-100). SSE updates throttled to 200ms. |
| `mah.job_progress(job_id, report_table)` | Report counts, a unit and up to 8 metrics, 3 of them graphed. See [Counts, metrics and graphs](./plugin-actions.md#counts-metrics-and-graphs). |
| `mah.job_complete(job_id, result_table)` | Mark job completed. Sets progress to 100. |
| `mah.job_fail(job_id, error_message)` | Mark job failed. |

### When the work is not finished: `continue = true`

The result table an async action handler passes to `mah.job_complete` (or
returns) may carry the reserved key `continue = true` to say the handler did its
share and left the rest undone:

```lua
mah.job_complete(ctx.job_id, {
    message = "Partial: 120 of 500 items. Run it again to continue.",
    continue = true,
})
```

The Job still **succeeds**, because nothing failed, but its phase becomes
`partial`, and the `continue` key is not stored in the Job's result output. When
the action also declares `retry = true`, the Jobs panel and the Job Center offer
**Continue** on that Job: a new Job that reruns the same handler with the same
input, linked like a Retry, so at most one continuation of a Job exists. It is
not a **Repeat** (an independent rerun that may branch) and not a **Retry** (for
unsuccessful work). Without `continue = true` a successful action offers no
Continue. Without `retry = true` the phase is still `partial`, but nothing is
offered.

Use it when one run cannot finish the work and the handler can resume, for
example a drain that keeps its own queue in `mah.kv`. A handler that always
finishes should omit it.

## Complete Example

A plugin that uses database CRUD, KV storage, logging, and HTTP:

```lua
plugin = {
    name = "data-sync",
    version = "1.0.0",
    description = "Sync group data to an external service",
    settings = {
        { name = "api_url", type = "string", label = "API URL", required = true },
        { name = "api_key", type = "password", label = "API Key", required = true }
    }
}

function init()
    mah.action({
        id = "sync-group",
        label = "Sync to External",
        entity = "group",
        async = true,
        handler = function(ctx)
            local group = mah.db.get_group(ctx.entity_id)
            if not group then
                mah.job_fail(ctx.job_id, "Group not found")
                return
            end

            mah.job_progress(ctx.job_id, 20, "Preparing data...")

            local api_url = mah.get_setting("api_url")
            local api_key = mah.get_setting("api_key")
            local payload = mah.json.encode({
                name = group.name,
                description = group.description,
                meta = group.meta
            })

            mah.job_progress(ctx.job_id, 50, "Sending to API...")

            local response = mah.http.post_sync(
                api_url .. "/groups",
                payload,
                {
                    headers = {
                        ["Content-Type"] = "application/json",
                        ["Authorization"] = "Bearer " .. api_key
                    }
                }
            )

            if response.status_code ~= 200 then
                mah.log("error", "Sync failed", { status = response.status_code })
                mah.job_fail(ctx.job_id, "API returned " .. response.status_code)
                return
            end

            local result = mah.json.decode(response.body)
            mah.kv.set("last_sync_" .. ctx.entity_id, {
                synced = true,
                external_id = result.id
            })

            mah.log("info", "Group synced", { group_id = ctx.entity_id })
            mah.job_complete(ctx.job_id, { message = "Synced", external_id = result.id })
        end
    })
end
```

## Related Pages

- [Plugin System](./plugin-system.md) -- discovery, lifecycle, settings, and management
- [Plugin Permissions](./plugin-permissions.md): the capabilities a manifest declares, and which module each one installs
- [Plugin Actions](./plugin-actions.md) -- action registration, parameters, filters, and execution
- [Asking an AI from a Plugin](./plugin-agent.md): requests to an AI that a person reads and sends
- [Plugin Hooks, Injections, Pages & Menus](./plugin-hooks.md) -- hooks, HTML injections, custom pages, and menu items
- [Custom Block Types](./custom-block-types.md) -- adding new block types (built-in and plugin-based)


### Plugin elements and block rendering

Plugin custom elements can set `data-morph-client-owned` to keep their child
DOM during host Alpine morphs. Attributes still update; an optional
`refreshFromMorph(toElement)` method is called afterwards. Use this only when
the server renders a placeholder and the client owns the contents.

Plugin block render contexts also expose `read_only` and `can_write`. Block
defaults preserve empty arrays explicitly tagged with `mah.json.array({})`.
`window.mahBlock` provides `getBlock(id)`, `saveContent(id, content)` and
`updateState(id, state)` for edit controls. The host renders a replaced block
again after content/state saves, so row controls should emit data attributes
and let the plugin's static script handle events.

For an entity picker, use the host's shared selector instead of fetching an entire
entity list. After Alpine initializes,
`await window.mahSelectors.mountSingle(container, { entity: 'group', title: 'Owner',
selected: [{ ID: 42, Name: 'Example' }], parameters: () => ({ Categories: [7, 9] }),
onChange: change => saveOwner(change.current[0]?.raw.ID) })` mounts the same
searchable field used by host forms. The profile owns the search endpoint and
pagination bound; repeated filters and the viewer's scope apply on every search.
The field does not join a surrounding form. Persist changes through your plugin's
API, use the returned handle's `setDisabled(boolean)` while saving, and use
`replaceRawValues(values)` or `replaceByKeys(keys)` for silent rollback or morph
refreshes. `getRawValues()` reads the selection; `destroy()` releases the field
when its owner is removed. An optional `signal` cancels the initial markup fetch.
