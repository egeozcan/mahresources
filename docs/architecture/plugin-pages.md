# Plugin pages and navigation

A plugin registers pages with `mah.page(path, handler [, opts])` and links with `mah.menu(label, path)`. The host turns those registrations into one navigation model per plugin and renders it in four places: the Plugins dropdown and its mobile copy, the header and page strip on every plugin page, the generated plugin home at `/plugins/<name>`, and the `/plugins` directory. The author-facing rules are in `docs-site/docs/features/plugin-hooks.md`; this file records the invariants behind them.

Code: `plugin_system/page_options.go` (option validation), `plugin_system/page_nav.go` (the navigation model), `server/plugin_nav.go` (the nav bar context and the access filter), `server/plugin_directory.go` (the directory), `server/template_handlers/template_context_providers/plugin_page_context.go` (the page provider). Templates: `templates/pluginPage.tpl`, `templates/pluginDirectory.tpl`, `templates/partials/pluginNav.tpl`, `templates/partials/menu.tpl`. The dropdown filter is `src/components/pluginNavFilter.js`.

## The model

- A page is **listed** when its `menu` is true (explicit, or by default because it has a `title`) or a `mah.menu` call targets its path. Any other page is a **context** page: reachable by link, never in navigation, with its header and strip taken from its parent.
- `PluginNav` holds a plugin's entries (listed pages and `mah.menu` links, merged by path) ordered by `order` and then by a registration sequence shared by pages and menu items, plus the generated Documentation entry (`IsDocs`) when the plugin documents something and has not registered a `docs` page.
- `ResolvePluginPage(name, path)` answers one request from a single read-locked snapshot: the kind (page, context, index, docs, docs item or home), the title, the description, the parent entry, the nav and the current index. The provider decides everything from that one snapshot.
- A `parent` can only name a listed page, and a listed page has no parent, so the relation is one step deep and cannot cycle. A context page whose `parent` is not listed falls back to the longest listed path prefix, then to none.
- `mah.menu` and `mah.page` on the same path make one entry that keeps the lower sequence number. Re-registering a page keeps its original sequence, so equal-`order` pages do not swap.

## Invariants

- **No cache.** `AllPluginNav`, `PluginNav` and `ResolvePluginPage` compute from the in-memory registration maps on every call. A cache would have to be invalidated by disable, enable, reload, update and a late registration from a setup action, and every missed path would show a disabled plugin's pages. `BenchmarkAllPluginNav` (20 plugins, 10 pages, 10 documentation items each) pins the cost under 50 microseconds per call, about 1% of a page render. If it regresses, fix the computation, do not add a cache.
- **One access filter.** `offeredPluginNav` in `server/plugin_nav.go` is the only place that decides which plugins a caller sees, and it is keyed by plugin name through `auth.PluginAccessFor`. The dropdown, the mobile panel and the `/plugins` directory all read through it, so they cannot disagree. A rule that depends on a page, not a plugin, belongs in that function and nowhere else. A nil access function or a missing principal offers nothing.
- **Generated documentation is not in the dropdown.** The dropdown and the filter count (more than 12 entries turns the filter on) leave `IsDocs` entries out, and a plugin left with no entries has no group. Documentation is reached from the strip and the plugin home. The home lists listed entries as cards and shows Documentation once, as its own section. `withoutDocsEntries` and `homeCardEntries` do this.
- **Plugin strings never reach an expression.** A label, title, description or derived title goes only into a text node or a quoted attribute, through the template engine's autoescape. The filter reads each link's text from a `data-filter-text` attribute inside its own JavaScript, and the current highlight uses the server's `pluginNavMenu.Active` boolean. Every id comes from the plugin name, which `validPluginName` restricts to id-safe characters, never from a label.
- **The nav walk is skipped for JSON.** `setPluginNavMenu` computes `pluginNavMenu` only when the response is HTML, because JSON responses discard the key.
- **A vanished page is a 404.** If the plugin is disabled or reloaded between `ResolvePluginPage` and `HandlePage`, `HandlePage` returns `ErrPageGone` and the provider answers 404 inside the layout. If the snapshot said `index` and the page is gone by the time it runs, the request is a 404, never a render that mixes the home and the page.
- **Status codes.** An unknown page or plugin is 404 with `_statusKeepsPage`, so the layout still renders and JSON gets `pluginError`. A handler error stays 200 with the red alert.
- **Registered pages may use reserved words.** `index` answers `/plugins/<name>`, `docs` replaces the generated documentation, and `public/...` is served before any page. Plugin names `manage` and `block` are refused at load, so `/plugins/manage` can never be a plugin home.

## Why `/plugins` is not a plugin-code path

`withAuthorization` refuses group-confined principals on plugin-code paths (`pluginCodePathName` matches `/plugins/` and `/v1/plugins/`) unless the plugin was opened to them. `/plugins` has no trailing slash, so it does not match: it is a read of the directory, `capRead` like any page, and it is filtered per plugin by `offeredPluginNav` instead. `/plugins/` does match with an empty plugin name, which would be refused, so an exact-path exemption lets a GET or HEAD through to the 301 redirect to `/plugins`. The exemption covers that one path and those two methods only (`/plugins/x`, `/plugins//x` and a POST to `/plugins/` stay gated). A confined caller asking for any plugin that is not opened gets the same 403 whether or not the plugin exists, so the response does not reveal which plugins are installed.

## Navigation surfaces

- **Dropdown.** The Plugins button is a disclosure (`aria-expanded`, `aria-controls="plugins-nav-panel"`, no `aria-haspopup`) because the panel holds a filter field and groups, not menu items. The Admin dropdown is unchanged and keeps `aria-haspopup`, which `regressions/nav-dropdown-aria-expanded.spec.ts` and `accessibility/08-a11y-aria-labels-and-roles.spec.ts` pin. Keyboard: Tab and Shift+Tab move through the panel, Enter activates, Escape closes and returns focus to the button. There are no arrow keys, which belong to `role="menu"`.
- **Focus-out.** Both dropdowns close on `focusout` only when `relatedTarget` is set and outside the dropdown. A null `relatedTarget` (a click on a non-focusable spot, focus leaving to browser chrome) leaves the panel open; the same guard keeps a Safari click on a link from closing the panel before the click lands. `@click.outside` and Escape still close it.
- **Strip.** Shown when a plugin has two or more entries. The current entry is the one whose path equals the request path, a context page's parent, Documentation for `docs` and `docs/...`, and the `index` entry at both `/plugins/<name>` and `/plugins/<name>/index`. The scroll-shadow covers in `public/index.css` use the page background (`bg-stone-50`), so the shadows show only where entries lie past an edge. Forced colors drops them, and the current marker is a border that forced colors keeps.
- **Mobile.** The mobile panel repeats the groups and the filter with every id suffixed `-mobile`, so ids stay unique on the page.

## Tests

- `plugin_system/page_nav_test.go`: the rule table, option errors (every message asserted exactly), ordering, merge rules, parents, titles, labels, notices, lifecycle (stale generation, reload, disable and enable) and the benchmark.
- `server/plugin_nav_test.go`, `server/api_tests/plugin_pages_nav_test.go`: the access filter, the context, authorization shape, routing and status table through the production router.
- `server/template_handlers/template_context_providers/plugin_page_context_test.go`: provider output, vanish-after-snapshot and the home cards.
- `e2e/tests/plugins/plugin-pages-structure.spec.ts`, `e2e/tests/accessibility/plugin-pages-a11y.spec.ts`, `e2e/tests/auth/plugin-pages-access.spec.ts`: navigation, keyboard, axe and access, with the `test-pages` and `test-pages-lite` fixtures in `e2e/test-plugins/`.
