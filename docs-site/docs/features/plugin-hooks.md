---
sidebar_position: 12
title: Plugin Hooks, Injections, Pages & Menus
---

# Plugin Hooks, Injections, Pages & Menus

Plugins can intercept entity operations with hooks, inject HTML into existing pages, register custom pages, and add navigation menu items.

## Hooks

Hooks fire before or after entity operations. Register them during `init()` using `mah.on(event_name, handler)`.

```lua
function init()
    mah.on("before_resource_create", function(data)
        -- modify data before the Resource is created
        data.name = string.upper(data.name)
        return data
    end)

    mah.on("after_resource_create", function(data)
        -- fire-and-forget: log, notify, etc.
        print("Resource created: " .. tostring(data.id))
    end)
end
```

### Before Hooks

Before hooks run sequentially before the operation executes. Each hook has a **5-second timeout**.

| Behavior | Description |
|----------|-------------|
| **Data modification** | Return a table to replace the data for subsequent hooks and the operation |
| **Abort** | Call `mah.abort(reason)` to cancel the operation entirely |
| **Pass-through** | Return nothing to leave the data unchanged |
| **Error handling** | Runtime errors are logged; execution continues to the next hook |

```lua
mah.on("before_note_update", function(data)
    if not data.name or data.name == "" then
        mah.abort("Note name cannot be empty")
    end
    return data
end)
```

### After Hooks

After hooks run sequentially after the operation completes. They are fire-and-forget: return values are ignored and errors are logged without affecting the result. Each hook has a **5-second timeout**.

```lua
mah.on("after_group_delete", function(data)
    -- cleanup or notification logic
end)
```

### When Hooks Run Relative to the Database

An **after hook runs once the change is durable** -- after the transaction that made it has committed. A bulk delete of fifty notes commits, then fires fifty `after_note_delete` hooks; if the transaction rolls back, none of them fire. This means a write your after hook makes through `mah.db` is an ordinary write, not one contending with a transaction that is still open.

For `after_resource_create` this also means the new Resource is already visible to other uploads. An upload of the same content that arrives while your hook runs is answered with this Resource as a [duplicate](../concepts/resources.md#duplicate-detection). If your hook then deletes it, that other upload's answer names a Resource that no longer exists.

A **before hook can veto, and a veto means the change does not happen.** On a bulk operation that covers the whole batch: aborting the deletion of one resource in a selection of fifty leaves all fifty in place, and aborting the deletion of one merge loser rolls the entire merge back.

:::warning Writing to the database from a before hook
A before hook may run inside the caller's open transaction, while your `mah.db` write is issued on a separate connection. On SQLite that write contends with the transaction for the writer lock and can fail. Read freely in a before hook; do your writing in the matching after hook, where the transaction has already committed.
:::

### Reentrancy: a Plugin Is Not Notified of Its Own Writes

If a hook dispatch would re-enter a plugin that is **already running on the current call chain**, that plugin's hook is skipped and a warning is logged. The write itself still happens; only the notification is dropped.

This covers two shapes:

- Your plugin hooks `after_tag_create` and something in your plugin creates a tag. Your hook does not fire for that tag.
- Your plugin writes a group, another plugin's `after_group_create` hook writes a note, and your plugin hooks `after_note_create`. Your hook does not fire for that note, because your plugin is still running further up the chain.

The rule applies per plugin: it never suppresses a *different* plugin's hook. (A different plugin's hook can still be skipped for the unrelated reason below, if its own VM is busy.) The rule exists because each plugin runs in a single Lua VM behind a non-reentrant lock: without it, re-entering that VM would block forever.

### When a Hook's Plugin Is Busy

A plugin is single-threaded, so a hook may have to wait for its own plugin's VM -- a long `mah.http.*_sync` call holds it for up to 120 seconds. A hook dispatched from **inside another plugin's code** waits at most 5 seconds, which stops two plugins that hook each other's writes from deadlocking. What happens then depends on which side of the operation the hook is on:

| | On timeout |
|---|---|
| **Before hook** | The operation **fails** with an error. The hook that could not run might have been the one that would have vetoed, so proceeding would let unrelated contention silently disable a guard. |
| **After hook** | Skipped and logged. The change has already committed, so this is a missed notification, not a bypassed check. |

A hook dispatched from ordinary application code -- the common case -- waits as long as it needs to and is never skipped for this reason.

The same split decides what a **cancelled request** does to a hook that is waiting. A before hook stops waiting when the caller that made the write goes away, and the write fails; nothing was written, so nobody is left believing otherwise, and it is the answer the table above already gives for a busy VM. An after hook never stops waiting. It describes a change that has already committed, so abandoning it would leave your plugin's view of the database permanently out of step with the database, and a browser tab that closed is not a reason for that. Hooks deferred by [`mah.db.transaction`](./plugin-lua-api.md#transactions) make that plainer still: they are dispatched when the transaction commits, by which point the request that started it is often gone by design.

Neither rule bounds how long your hook may *run* once it has the VM. That is the 5-second Lua timeout, and a cancelled request does not shorten it.

### Abort Mechanism

`mah.abort(reason)` raises a special Lua error that the hook runner intercepts. The operation is cancelled and the reason is returned to the client. This works in both before hooks and action handlers.

A veto answers **HTTP 400**, the same status a plugin API endpoint gives
`mah.abort`, with the reason as the error message. The status does not depend on
how the reason is worded -- it used to, because the abort reached the HTTP layer
as an ordinary error whose message was scanned for familiar phrases, so
`"this cannot be deleted"` came back 400 and `"protected by policy"` came back
500 for the same event.

### Entity context keys

Note create/update hooks (before and after) and `after_note_delete` carry
`note_type_id` and `owner_id`. Groups carry `category_id` and `owner_id`;
resources carry `resource_category_id` and `owner_id`. Missing IDs are zero.
Resource before-create context contains the requested category (zero can mean
host auto-detection); the after-create payload contains the resolved category.
These keys are context only. Returning changed IDs does not reassign the entity:
create/update read-back remains limited to `name`, `description`, and `meta`.
Before-delete hooks continue to receive only the entity ID.

### Complete Hook Reference

These 30 entity events, plus the job and mass-edit events below, are the whole set, and `mah.on` refuses anything else. A misspelled event used to register happily and never fire, which left you with a plugin that loaded cleanly and did nothing; now the plugin fails to load, and the error names the event you asked for alongside the ones that exist.

A refusal takes the whole load with it. Everything the plugin registered before the error is swept, so a plugin reported as failed is never half-installed.

The hooks, organized by entity type:

| Entity | Before Create | After Create | Before Update | After Update | Before Delete | After Delete |
|--------|--------------|-------------|---------------|-------------|---------------|-------------|
| Resource | `before_resource_create` | `after_resource_create` | `before_resource_update` | `after_resource_update` | `before_resource_delete` | `after_resource_delete` |
| Note | `before_note_create` | `after_note_create` | `before_note_update` | `after_note_update` | `before_note_delete` | `after_note_delete` |
| Group | `before_group_create` | `after_group_create` | `before_group_update` | `after_group_update` | `before_group_delete` | `after_group_delete` |
| Tag | `before_tag_create` | `after_tag_create` | `before_tag_update` | `after_tag_update` | `before_tag_delete` | `after_tag_delete` |
| Category | `before_category_create` | `after_category_create` | `before_category_update` | `after_category_update` | `before_category_delete` | `after_category_delete` |

### Mass-edit events

One request-scoped pair brackets a **mass edit** — the bulk operation that applies several
edits (tags, related groups/notes/resources, owner, meta) to a whole selection, or to every
entity matching a list page's filter, in one transaction:

| Event | When |
|-------|------|
| `before_mass_edit` | before the edit's transaction opens; `mah.abort` vetoes the whole edit |
| `after_mass_edit` | after the transaction has committed |

The `before_mass_edit` payload carries `entity` (`resource`, `note` or `group`), `count`, the
op list (`ops`, e.g. `["tags.add", "owner.set"]`), and — for a filter-targeted edit —
`target: "filter"` and the raw `filter` string. The full id list is included only up to 100
entities; above that the plugin gets the count only.

Two deliberate limits: the pair is **veto-only** (`mah.abort` refuses the entire edit; there
are no field rewrites, because there are no fields to rewrite), and there is **no per-row
hook**. A per-row `before_resource_update` on a 10,000-entity edit would mean 10,000 Lua
invocations inside one write transaction on single-writer SQLite — the same mistake the bulk
delete hook pair exists to avoid at scale. `after_mass_edit` receives `entity`, `matched`,
`affected` and `ops`.

### Job lifecycle events

Three events fire when a job the download queue runs reaches a terminal state,
which is a download, a group export or import, or an admin maintenance job such
as the similarity recompute:

| Event | When |
|-------|------|
| `after_job_completed` | the job finished successfully |
| `after_job_failed` | the job ended with an error |
| `after_job_cancelled` | the job was cancelled |

```lua
plugin = {
    api_version = 1,
    capabilities = { "hooks", "job_events" },
    name = "job-watcher", version = "1.0", description = "",
}

function init()
    mah.on("after_job_completed", function(data)
        mah.log("job " .. data.job_id .. " (" .. data.source .. ") finished")
        return data
    end)
end
```

The handler receives `job_id`, `source`, `status`, `name`, `url`, `error`, plus
`resource_id` and `total_size` when the job produced them.

:::note These need the `job_events` capability, not `hooks`

An entity hook fires on a write the caller just made. A job event fires when
*any* job in the deployment finishes, whoever started it -- so it is its own
capability. A plugin holding only `hooks` is refused at load, with an error
naming the capability it needs.
:::

Plugin jobs fire them too, with `source` set to `plugin`: an action run, a job
started with `mah.start_job` and a schedule run each fire the event for the
outcome the job ended with. A job a person cancelled fires `after_job_cancelled`,
also when it had not started or when its handler finished after the cancel was
recorded, and so does a job withdrawn because it never started. A job that ends
`interrupted`, because the server stopped or the plugin was disabled under it,
fires none. A job started from inside an `after_job_*` handler fires none either,
and neither do the jobs it starts, so a handler cannot notify itself in a loop.

They are **after-only**: a job that has already finished cannot be vetoed, and
returning a modified table changes nothing. Delivery is best-effort -- the queue
hands the event to a dispatcher and never waits, so under sustained load an
event can be dropped rather than delay a download. A dropped event is logged.

## Injections

Injections render HTML into named slots on existing pages. Register them during `init()` using `mah.inject(slot_name, render_function)`.

```lua
function init()
    mah.inject("resource_detail_sidebar", function(ctx)
        local resource = mah.db.get_resource(ctx.entity_id)
        if resource and resource.content_type == "image/jpeg" then
            return '<div class="p-2 bg-blue-50 rounded">JPEG image</div>'
        end
        return ""
    end)
end
```

An injection runs inside the request that is rendering the page, so it is
cancelled when the reader navigates away instead of running to its 5-second
timeout, and repeated identical `mah.db.mrql_query` calls within one page render
-- across every slot on it -- collapse to a single execution.

Injections run on **every** page for the six slots that live in the base layout,
so keep them cheap: the plugin's VM is single-threaded, and a slow injection
blocks every other surface of that plugin for the duration.

### Optional Injections: `max_wait`

The single-threaded VM works the other way round too. A render waits for the
plugin's VM, and while the plugin is running something else -- a background job
step, a hook, a page -- every page that renders its injection waits with it,
for as long as the reader's request lasts.

An injection whose output the page can do without can say so with a third
argument:

```lua
function init()
    mah.inject("group_detail_sidebar", render_card, { max_wait = 0.25 })
end
```

`max_wait` is in seconds, more than `0` and at most `5`. When the plugin's VM is
still busy after that long, this injection is **skipped for this render**: the
page renders without it, other plugins' injections in the same slot render as
usual, and the next page tries again. The host logs the skip, at most once per
plugin per minute. A request the reader abandoned still stops the render, as it
does without the option.

Any other value, a key other than `max_wait`, or a third argument that is not a
table fails the plugin's load, and the error names `max_wait`.

The option is opt-in, and per injection, because only the plugin knows which of
its output is optional. A `head` stylesheet or a script the rest of the page
depends on must render every time, and keeps waiting; a status card or a
suggestion box can be left out of a page now and then. Use it for optional
widgets on plugins that run long background work, and pair it with
[`mah.vm_contended()`](./plugin-lua-api.md#mahvm_contended) in that work so a
waiting page gets the VM back sooner.

The bound is per injection, not per page. A plugin with several waiting
injections on one page can hold that page up to `max_wait` for each of them, one
after the other, while its VM stays busy; keep one optional injection per page
where you can.

Hosts older than this option take two arguments and ignore a third, so a plugin
that passes it still loads there, and its injection waits as before.

### Slot Names

Slots are declared with `{% plugin_slot "..." %}` in the templates. Injecting into a name outside the set below is refused on the same terms as an unknown event: the plugin fails to load, and the error names the slot you asked for alongside the ones that exist. The full set of 21 slots:

| Slot | Location |
|------|----------|
| `head` | Inside `<head>` on every page |
| `page_top` | Top of the page body, above the main content |
| `sidebar_top` | Top of the global navigation sidebar |
| `sidebar_bottom` | Bottom of the global navigation sidebar |
| `page_bottom` | Bottom of the page body |
| `scripts` | End of the body, alongside script tags |
| `resource_detail_before` | Resource detail page, before the main content |
| `resource_detail_after` | Resource detail page, after the main content |
| `resource_detail_sidebar` | Resource detail page sidebar |
| `note_detail_before` | Note detail page, before the main content |
| `note_detail_after` | Note detail page, after the main content |
| `note_detail_sidebar` | Note detail page sidebar |
| `group_detail_before` | Group detail page, before the main content |
| `group_detail_after` | Group detail page, after the main content |
| `group_detail_sidebar` | Group detail page sidebar |
| `resource_list_before` | Resource list page, before the list |
| `resource_list_after` | Resource list page, after the list |
| `note_list_before` | Note list page, before the list |
| `note_list_after` | Note list page, after the list |
| `group_list_before` | Group list page, before the list |
| `group_list_after` | Group list page, after the list |

Detail-slot context contains `entity_key`, `entity_id`, `entity_type_id` and
`entity_type_name` when available, plus `path`. Taxonomy IDs and names come from
the entity and its preloaded association, with no per-slot entity lookup. Wide
note display includes the note detail slots, and disabling the Share section
does not hide plugin actions or the sidebar slot.

### How Injections Render

1. When a page renders a slot, all registered injection functions for that slot are called
2. Each function receives a context table and must return an HTML string
3. Results from all plugins are concatenated in registration order
4. Each renderer has a **5-second timeout**
5. Errors in individual renderers are logged and skipped (other injections still render)
6. An injection registered with `max_wait` is skipped when its plugin's VM stays busy for longer than that (see above)

## Pages

Plugins can serve custom pages at `/plugins/{pluginName}/{path}`. Register them during `init()` using `mah.page(path, handler, [opts])`.

```lua
function init()
    mah.page("dashboard", function(ctx)
        local notes = mah.db.query_notes({ limit = 10 })
        local html = "<h2>Latest notes</h2><ul>"
        for _, note in ipairs(notes) do
            html = html .. "<li>" .. mah.html_escape(note.name) .. "</li>"
        end
        html = html .. "</ul>"
        return html
    end)
end
```

Page handlers have a **30-second timeout**.

Pages use the host's standard content-and-sidebar layout by default. A page
whose UI needs the full content width can opt out of the sidebar:

```lua
mah.page("board", function(ctx)
    return '<div class="board"></div>'
end, { hide_sidebar = true })
```

`hide_sidebar` must be a boolean. It applies only to that registered page.

A plugin can register several pages, one `mah.page` call each. Give a page a
`title` and it becomes a **listed page**: it appears in the Plugins menu under
the plugin's label (its name when it has no label), in the page strip on the
plugin's pages (shown when the plugin has two or more entries), on the
plugin's home and in the `/plugins` directory.

```lua
plugin = { name = "reports", label = "Reports", version = "1.0.0" }

function init()
    mah.page("sales", sales_handler, {
        title = "Sales",
        description = "Revenue by month.",
        order = 10,
    })
    mah.page("sales/detail", detail_handler, { title = "Sales detail", menu = false, parent = "sales" })
    mah.page("costs", costs_handler, { title = "Costs", order = 20 })
end
```

### Page options

The third argument is a table. Leaving it out, passing `nil` or passing an empty table all mean the defaults. Any other non-table value raises the usual argument error.

| Option | Rule | Default |
|--------|------|---------|
| `title` | A string, trimmed, 1 to 80 characters, no control characters | none |
| `description` | A string, trimmed, at most 280 characters, no control characters except newline (a newline is shown as a space) | none |
| `order` | An integer from -1000 to 1000 (`2.0` is accepted, `1.5` is not) | `0` |
| `menu` | A boolean | `true` when `title` is set, otherwise `false` |
| `parent` | A page path, with the same rules as the `mah.page` path | see [Parents](#parents-of-a-context-page) |
| `hide_sidebar` | A boolean | `false` |

A bad option raises an argument error on argument 3 that names the option and the rule, for example `page option "order" must be an integer between -1000 and 1000`. The plugin's `init()` fails with that error. Two combinations are errors too:

- `menu = true` without a `title`: `page option "menu" needs a "title"`.
- `parent` on a page that is listed through `menu = true` or through a `title`: `a listed page cannot have a "parent"`.

A key that is not in the table above is not an error. The host logs `[plugin] warning: <plugin>: mah.page("<path>"): unknown option "<key>"` and ignores it, so plugins written before these options existed keep loading.

Registering the same path again replaces the page's options and handler but keeps its original place in the registration order, so pages with equal `order` do not swap.

### Listed pages and context pages

Every page is one of two kinds.

- **Listed.** The page has `menu` true (set explicitly, or by default because it has a `title`), or a `mah.menu` call targets its path.
- **Context.** Every other page. A context page is opened from a page that supplies the context it needs (for example `item?id=3`), so it never appears in navigation. It still gets the header, the page strip and the breadcrumb, taken from its parent.

How the options combine:

| `title` | `menu` | `parent` | A `mah.menu` call targets it | Result |
|---------|--------|----------|------------------------------|--------|
| set | not given | not given | no | listed |
| set | `false` | any | no | context, with the given title |
| not set | not given | any | no | context, with a derived title |
| any combination not marked as an error | | | yes | listed; label is the `title`, else the menu label; a `parent` is ignored |
| not set | `true` | any | any | error: `menu` needs a `title` |
| set | not given or `true` | set | any | error: a listed page cannot have a `parent` |

The errors are raised by `mah.page` itself, so a `mah.menu` call cannot avoid them.

A plugin whose pages are all context pages, and which has no `mah.menu` links, has no section in the Plugins menu. (Generated documentation alone does not give a plugin a section; a `mah.menu` link to `docs` does.) It has no entry in the `/plugins` directory unless it has generated documentation. Its home at `/plugins/<name>` answers 404 unless it has generated documentation or registers an `index` page. Its pages still work, and the host logs `[plugin] <name>: no page is listed in navigation; its pages are reachable only by link` after `init()`.

### Titles

A page's title comes from the first of these that exists:

1. its `title` option
2. the label of a `mah.menu` call that targets it
3. a title derived from the path: split on `/`, turn `-` and `_` into spaces within each segment, trim spaces at each segment's ends (a segment made only of `-` and `_` stays as written), and upper-case the first letter of the first segment only. The segments are joined with ` / `. For example `reports/monthly-sales` becomes "Reports / monthly sales".

The host shows the title as the page's h1 and in the browser tab, as "Title · Plugin label - " followed by the site title (the generated plugin home's tab shows only the plugin label before the site title). It has no other name for a page than its path, so add a `title` to choose the wording. An `index` page without a `title` is called "Index", so its plugin home shows the h1 "Index" and the tab "Index · Plugin label".

### Plugin label

Set `label` in the `plugin` header to give the plugin a display name that differs from its `name`:

```lua
plugin = { name = "project-management", label = "Project Management", version = "1.0.0" }
```

The label must be a string of 1 to 60 characters after trimming, with no control characters. A label that breaks that rule is ignored with a logged warning (`[plugin] warning: <name>: ignoring plugin.label: ...`), and the plugin shows under its name. The Plugins menu, breadcrumbs, the browser tab, the page strip's accessible name, and the directory show the label, or the name when there is none. The label is display text only. URLs and ids always use the name.

### Parents of a context page

A context page's breadcrumb crumb and current strip entry come from its parent:

1. its `parent` option, when it names a listed entry of the same plugin: a listed page or a `mah.menu` link (the Documentation entry is never a parent)
2. otherwise the listed entry, Documentation aside, with the longest path that is a `/`-prefix of this page's path (so `reports/monthly/detail` hangs under `reports/monthly`, and under `reports` when `reports/monthly` is not listed)
3. otherwise none. No strip entry is current, and the breadcrumb ends Plugins, the plugin's label, then the page's title.

Parents are resolved when the page is rendered, so registration order does not matter. A listed page has no parent, so the relation is never more than one step deep. When `init()` finishes, a context page whose `parent` names no listed entry logs `[plugin] warning: <name>: page "<path>" names parent "<parent>", which is not a listed page; using "<fallback or none>"`. A page that no navigation reaches (no title and no `mah.menu`; an `index` page is exempt, because it answers `/plugins/<name>`) logs `[plugin] <name>: pages not offered in navigation (no title and no mah.menu): a, b`. Both notices are advisory and only cover pages registered by the end of `init()`.

### What the host builds from the options

**Header.** Every plugin page, including pages with `hide_sidebar`, gets a header above the content: a breadcrumb (Home, Plugins, the plugin's label, the parent's title for a context page, then the page; at `/plugins/<name>` the label is the last crumb, and for a plugin with no home the label is plain text rather than a link), the title as the h1, and the description in muted text under it.

**Page strip.** When the plugin has two or more entries, a row of links to its listed pages and `mah.menu` links, in `order` then registration order, followed by "Documentation" when the plugin has generated documentation and has not registered its own `docs` page. A `mah.menu` link to `docs` on such a plugin is that Documentation entry: it keeps the link's label and its place in the order, and the documentation page takes the link's label as its title. The current entry is marked with `aria-current="page"`. On a narrow screen the strip scrolls sideways.

**Plugins menu.** The Plugins menu in the header (and the same section of the mobile menu) shows one group per plugin the caller can reach, sorted by label, listing the plugin's listed pages and `mah.menu` links in the same order. Generated documentation is not in the menu unless a `mah.menu` link to `docs` lists it: it is reached from the strip or the plugin home. An "All plugin pages" link at the bottom opens `/plugins`. When the caller's groups hold more than 12 entries between them, a filter field appears above the plugin sections. The menu is a disclosure, not an ARIA menu: Tab and Shift+Tab move through it, Enter follows a link, Escape closes it and returns focus to the button, and the arrow keys are not used. In the filter field, Enter moves focus to the first matching link. Moving focus to another element outside the menu closes it; a click on a non-focusable spot outside it closes it too.

**Plugin home.** `/plugins/<name>` (and `/plugins/<name>/`) shows a card for each listed entry, then a "Documentation" link when the plugin has generated docs and has not registered its own `docs` page. When the plugin registers a page at the path `index`, that page is shown there instead, with its title as the h1 (see [Titles](#titles) for an `index` page with no `title`).

**Directory.** `/plugins` lists every enabled plugin the caller can reach that has entries or documentation, with the plugin's label linked to its home and its entries. `/plugins.json` returns a JSON object whose `pluginDirectory` key holds a list of `{name, label, description, homeUrl, entries: [{title, description, url}]}` (the object also carries the page's other template fields, such as `pageTitle`), and `/plugins.body` returns the page body without the layout. `/plugins/` redirects to `/plugins` with a 301.

### Special paths

- `index` also answers `/plugins/<name>`. When an `index` page is registered, `mah.menu(label, "index")` lists it, under that label unless the page has a `title`, and links to `/plugins/<name>`. With no `index` page, that call is a link to `/plugins/<name>/index`, which is not found.
- `docs` and `docs/<item>` serve the plugin's generated documentation. A page registered at `docs` replaces only the documentation index: `docs/<item>` pages are still generated unless the plugin registers that exact path, and when the registered `docs` page is listed, they sit under its entry in the page strip.
- `public/...` serves static assets to GET and HEAD requests, so a page at a path under `public/` is shadowed for those methods (see [Static Assets](#static-assets)).

### Headings: start at h2

The host renders the page's title as the h1, so the HTML a handler returns should start its headings at h2 and not skip levels. A second h1 in the page content breaks the heading outline for screen reader users.

### Not found

A path that is not a page of an enabled plugin returns HTTP 404 inside the normal page layout, with the h1 "Page not found". For a plugin that exists, the page names the missing path and lists the plugin's entries; at the home path of a plugin that has no home, it says the plugin has no home page. For an unknown or disabled plugin it links to `/plugins`. A JSON request (an `Accept: application/json` header) gets the same status with `pluginError: "Page not found"` in the body. A page whose plugin is disabled or reloaded after the request reached it but before its handler starts gets the same 404. An error raised by a page handler is different: it keeps HTTP 200 and shows a red "Plugin Error" box inside the layout.

### Path Validation

Paths must match `^[a-zA-Z0-9_-]+(/[a-zA-Z0-9_-]+)*$` -- alphanumeric characters, hyphens, underscores, and forward slashes. No leading or trailing slashes.

### Route

```
GET|POST /plugins/{pluginName}/{path}
```

For a plugin named `my-plugin` with `mah.page("dashboard", handler)`, the URL is:

```
http://localhost:8181/plugins/my-plugin/dashboard
```

### PageContext

The handler receives a context table:

| Field | Type | Description |
|-------|------|-------------|
| `path` | string | The full request URL (path + query string) |
| `method` | string | HTTP method (`GET` or `POST`) |
| `query` | table | URL query parameters. A key sent once is a string, a key sent more than once is a list of strings. `csrf_token` is removed. |
| `headers` | table | HTTP request headers with lower-case names, in the same string-or-list form. `Authorization`, `Proxy-Authorization`, `Cookie` and `X-CSRF-Token` are withheld. |
| `params` | table | Form-decoded parameters of a POST with a URL-encoded body (or a non-empty body with no `Content-Type`), in the same string-or-list form, `csrf_token` removed |
| `body` | string | Request body of a POST, up to 50 MB; absent when empty. The `csrf_token` pairs of a URL-encoded body are removed from it, whichever way the request authenticated. |
| `principal` | table | The acting user: `userId`, `username`, `role`, `isAdmin`, `scopeGroupId`, `superUser`. With auth disabled it reflects the root admin (`superUser = true`). |

By default a group-confined user or guest is refused every plugin-code endpoint with HTTP 403 before the handler runs, so `scopeGroupId` is unset on the requests that reach you. An operator can open one plugin to those accounts (Allow limited users on `/plugins/manage`), and a confined caller then does reach your page with `scopeGroupId` carrying its scope group. See [Plugin Permissions](./plugin-permissions.md). What enforces the subtree either way is `mah.db` being bound to the acting principal, not that field, so do not rely on it for subtree enforcement inside a plugin page.

```lua
mah.page("search", function(ctx)
    local query = ctx.query.q or ""
    local results = mah.db.query_resources({ name = query, limit = 20 })
    -- build HTML from results...
    return html
end)
```

## Static Assets

Files in a plugin's own `public/` directory are served at
`/plugins/<name>/public/<path>` while that plugin is **enabled**. Nothing needs
to be declared: create the directory and the files are reachable.

```
plugins/
  my-plugin/
    plugin.lua
    public/
      app.js
      app.css
```

```lua
mah.inject("head", function(ctx)
    return [[
      <link rel="stylesheet" href="/plugins/my-plugin/public/app.css">
      <script src="/plugins/my-plugin/public/app.js"></script>
    ]]
end)
```

This is what replaces embedding browser code in Lua long strings, where every
page render re-sends the same bytes through the VM lock.

Text files (scripts, stylesheets, HTML, JSON, XML, SVG) and WebAssembly of 1 KB
or more are sent gzip-compressed to browsers that accept it.

Plugin files carry a `Last-Modified` header and no `Cache-Control` header, so
the browser decides how long to reuse its copy before asking again. Browsers
commonly reuse it for a tenth of the time the file had gone unchanged when they
fetched it: a script unchanged for 100 days is reused for about 10 more, and
an updated plugin's old script keeps running in that browser until then. To
make an update reach browsers on their next page load, change the URL with it,
for example with the plugin's version:

```lua
return [[<script src="/plugins/my-plugin/public/app.js?v=1.0.1"></script>]]
```

:::caution Do not add `defer` or `type="module"`

`main.js` is a module and therefore deferred, and the `head` slot is emitted
after it. Two deferred scripts run in document order, so a deferred or module
plugin script runs **after** `Alpine.start()` -- `alpine:init` has already fired
and your plugin silently does nothing.

A classic `<script src>` runs before Alpine starts, which is early enough to
register an `alpine:init` listener:

```html
<script src="/plugins/my-plugin/public/app.js"></script>
```
```js
document.addEventListener('alpine:init', () => {
  Alpine.data('myWidget', () => ({ /* ... */ }));
});
```
:::

**No capability is required.** Serving a file grants the plugin nothing -- the Lua
VM has no filesystem access at all, so your plugin cannot read these files; the
host reads them, from a directory whoever installed the plugin already wrote.
An asset matters only when something references it, and every surface that can
(`inject`, `pages`, and the render surfaces: shortcodes, block types and display
types) is capability-gated already. A plugin holding none of them can have a
`public/` directory served with nothing pointing at it.

**Access follows the plugin.** The URL carries the plugin's name in its first
segment, so these files are governed by the same per-plugin "allow group-limited
users" toggle as its pages and shortcodes. A confined account that may not use
the plugin is refused both the `<script>` tag and the file it names.

**Containment.** The directory is opened as a root, so `..` and symlinks pointing
outside `public/` are refused. Directory listings are not served, and neither is
anything from a disabled plugin.

**`public/` is reserved.** A GET or HEAD request for a path that starts with
`public/` is answered by this route, so a page registered under `public/` is
shadowed for those methods. A page registered at exactly `public` is not
affected.

## Menus

`mah.menu(label, path)` adds a link to the plugin's navigation. Register it during `init()`.

```lua
function init()
    mah.page("dashboard", dashboard_handler)
    mah.menu("My Dashboard", "dashboard")
end
```

The path uses the same validation rules as `mah.page()`, so it cannot carry a query string. The full URL is `/plugins/{pluginName}/{path}`. A context page such as `item?id=3` is therefore linked from another page's own HTML, never from `mah.menu`. Its signature and errors are unchanged by the page options above, and what it does depends on its target:

- **Pointing at a registered page,** it lists that page, even when the page has `menu = false`, because listing is the call's only purpose. The entry's label is the page's `title` when it has one, otherwise the menu label.
- **Pointing at `docs` on a plugin with generated documentation** (and no registered `docs` page), it becomes the Documentation entry rather than a second link, and unlike generated documentation it stays in the Plugins menu (see **Page strip** under [What the host builds from the options](#what-the-host-builds-from-the-options)).
- **Pointing at a path with no page,** it becomes a plain link entry in the plugin's menu group and page strip. Following the link gives the not-found page, unless the path is `docs` or `docs/<item>` and that generated documentation exists.
- **Ordering.** Pages and menu items share one registration sequence. A link to a path with no page has order 0. A link to a registered page takes that page's `order`. Entries sort by `order` and then by when they were registered.
- **Label text.** Runs of whitespace and control characters in the label become one space, and leading and trailing ones are dropped. A label left empty falls back to a title made from the path, as for a page with no `title`.
- **The same path twice** makes one entry, and the last label wins. A path registered both as a menu link and as a page is one entry too, at the earlier of the two registration positions.

A page with a `title` is already listed, so `mah.menu` is only needed for a link to a path that has no title, a path with no page, or to override the label of a page that has no `title`. Menu entries are removed when the plugin is disabled, at once on the next page load.

## Complete Example

A plugin that adds a hook, an injection, a listed page and a context page:

```lua
plugin = {
    name = "project-tracker",
    label = "Project Tracker",
    version = "1.0.0",
    description = "Track project status on Groups"
}

-- A group's meta arrives as a JSON-encoded string; read its status field.
local function status_of(meta)
    if type(meta) ~= "string" or meta == "" then return nil end
    local decoded = mah.json.decode(meta)
    if type(decoded) ~= "table" then return nil end
    return decoded.status
end

function init()
    -- Validate Group metadata before updates
    mah.on("before_group_update", function(data)
        local status = status_of(data.meta)
        if status ~= nil then
            local valid = { active = true, paused = true, completed = true }
            if not valid[status] then
                mah.abort("Invalid status: " .. tostring(status))
            end
        end
        return data
    end)

    -- Show status badge on Group sidebar
    mah.inject("group_detail_sidebar", function(ctx)
        local group = mah.db.get_group(ctx.entity_id)
        local status = group and status_of(group.meta)
        if status ~= nil then
            return '<span class="px-2 py-1 bg-green-100 rounded">' .. mah.html_escape(tostring(status)) .. '</span>'
        end
        return ""
    end)

    -- Custom status overview page, listed in the Plugins menu under "Project Tracker"
    mah.page("status", function(ctx)
        local groups = mah.db.query_groups({ limit = 50 })
        local html = "<table><tr><th>Name</th><th>Status</th></tr>"
        for _, g in ipairs(groups) do
            local status = status_of(g.meta) or "none"
            html = html .. "<tr><td>" .. mah.html_escape(g.name) .. "</td><td>" .. mah.html_escape(tostring(status)) .. "</td></tr>"
        end
        html = html .. "</table>"
        return html .. '<p><a href="/plugins/project-tracker/status/help">What the statuses mean</a></p>'
    end, {
        title = "Project status",
        description = "Every group and its status.",
        order = 10,
    })

    -- A context page: linked from the status page, never listed.
    mah.page("status/help", function(ctx)
        return "<h2>Statuses</h2><p>Use active, paused or completed.</p>"
    end, { title = "Status help", menu = false, parent = "status" })
end
```

## Related Pages

- [Plugin Lua API Reference](./plugin-lua-api.md) -- includes `mah.api()` for JSON API endpoints
