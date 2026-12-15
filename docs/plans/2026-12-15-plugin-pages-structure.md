# Structured plugin pages, several pages per plugin

Accepted 2026-12-15 after independent evaluation (navigation 9, author API 9, accessibility 9, correctness 9). Branch `feat/plugin-pages-structure`, base origin/master `6b7d9462`.

- Branch: `feat/plugin-pages-structure`
- Base: `6b7d9462`

## 0. Criteria (approved)
1. **Navigation.**
   - Every page a plugin lists in navigation is reachable in at most 2 clicks from anywhere.
   - Hidden context pages are reached from the page that links to them, and they still get the header, strip and breadcrumb.
   - The Plugins dropdown and the mobile nav group pages under each plugin's name.
   - Each plugin page shows a header (breadcrumb Plugins › Plugin › Page, title, description) and a tab strip of its sibling pages, with the current one marked.
2. **Author API.**
   - A plugin declares several pages in `plugin.lua`, by calling `mah.page` once per page. Each page has a title, description, order and menu visibility.
   - Existing `mah.page`/`mah.menu` plugins keep working unchanged.
   - Bad options give clear errors.
   - The docs and the example plugin show it.
3. **Accessibility and consistency.**
   - The new chrome matches the design system.
   - The dropdown, tabs and plugin home work with the keyboard alone.
   - axe passes.
   - `hide_sidebar` pages get the header.
4. **Correctness under access and lifecycle.**
   - The nav and the home pages list only what the caller may reach.
   - Disable and reload remove pages at once.
   - An unknown page gives a not-found inside the chrome.
   - Go and E2E tests run on SQLite and on Postgres.

## 1. Facts this plan relies on (verified in code on base `6b7d9462`, before this change)
- **Pages.** `mah.page(path, handler, {hide_sidebar})` (manager.go ~1376) stores `pageEntry{state, fn, hideSidebar}`. If argument 3 is non-nil, `L.CheckTable(3)` already runs. Several pages already work, but they have no metadata.
- **Menus.** `mah.menu(label, path)` appends to the flat `pm.menuItems`. `ctx["pluginMenuItems"]` is set at server.go:161 and routes.go:265, and it is in the JSON discard list (render_template.go:78). menu.tpl reads it at lines 79, 83, 109, 113, 196 and 208. The result is one flat list, and project-management works around it with "PM …" prefixes.
- **The page context provider.**
  - It sets `pageTitle = "Plugin: <name>"`.
  - pluginPage.tpl emits a second `<title>`.
  - An unknown page returns 200 with "Page not found".
  - `/plugins/<name>` (no page path) returns "Page not found".
  - `/plugins` has no route.
- **title.tpl** renders a labelled `<section>` region when `pageTitle` is set, with the h1 from `headingTitle` or `pageTitle`. It also renders an optional breadcrumb through breadcrumb.tpl, whose last crumb gets `aria-current="page"`.
- **Skip link.** base.tpl:50 has "Skip to main content", which targets `#main-content`. That comes after title.tpl (base.tpl:95-98).
- **Generated docs.** These live at `docs` and `docs/<item>`. pages.go falls through to them only when no page is registered at that path.
- **Authorization.**
  - `withAuthorization` refuses confined principals on `/plugins/<name>/...` unless the plugin was opened. It uses `pluginCodePathName`, which matches the prefixes `/plugins/` and `/v1/plugins/`. For `/plugins/` it returns `("", true)`, which means refused; `/plugins` does not match at all.
  - `requiredCapability` gives a non-system GET `capRead`, after trimming `.json`/`.body`. `isSystemPath` covers `/plugins/manage` but not `/plugins`.
  - `auth.PluginAccessFor` fails closed for a nil context or principal.
- **Teardown.** `unregisterPluginLocked(name, state)` removes registrations by VM state.
- **`init`.** `loadPlugin` calls `init` at a single site (manager.go:1040). Enable, re-enable, reload and update all go through it.
- **Status codes.** render_template.go supports `_statusCode` together with `_statusKeepsPage`.
- **Dropdowns in menu.tpl.**
  - There are two: Admin and Plugins. Both are `div`s of links with `aria-haspopup="true"` and `@click.outside`, and neither handles focus-out.
  - Admin's `aria-haspopup` is pinned by `regressions/nav-dropdown-aria-expanded.spec.ts:64` and `accessibility/08-a11y-aria-labels-and-roles.spec.ts:239`. Nothing pins it on Plugins.
  - The mobile panel `.navbar-mobile` is fixed and full-screen, with `overflow-y: auto` (index.css:331). It traps focus with `x-trap`. Its Plugins section is the last section and is always expanded.
- **CSS.**
  - `.navbar-dropdown-menu` has no max-height (index.css:295).
  - Two reduced-motion rules exist: index.css:176 (`.job-drawer`) and index.css:4957 (the reload-shortcode spinner). None covers the nav dropdown.
  - The site has no dark mode; only `.mrql-chart` has a dark variant.
- **E2E fixtures.**
  - `e2e/test-plugins/{ketchup,location-history,project-management}` are byte-identical copies, guarded by Go tests.
  - `e2e/test-plugins/fal-ai` is a frozen fixture that differs.
  - The `auth` E2E project already opens plugins to confined users through `/v1/plugin/scopedAccess` (`auth/12-project-management.spec.ts`).
- **Existing tests.** No Go test asserts the old 200 "Page not found". The E2E specs match only on the text. No bundled JS fetches `/plugins/<name>/<page>` HTML.

## 2. Author API

### 2.1 `mah.page(path, handler [, opts])`
The third argument keeps today's handling: absent or nil means defaults, a non-table raises the existing error, and an empty table means defaults.

| option | rule | default |
|---|---|---|
| `title` | string, trimmed, 1–80 runes, no control characters | none |
| `description` | string, trimmed, ≤280 runes, no control characters except `\n` (rendered as a space) | none |
| `order` | finite integral number, -1000..1000 (`2.0` is accepted) | 0 |
| `menu` | boolean | `true` if `title` is set, otherwise `false` |
| `parent` | string that passes `validPagePath` | see 2.4 |
| `hide_sidebar` | boolean | false |

- **Errors.** Each one is `L.ArgError(3, msg)`, where `msg` names the option and the rule, for example `page option "order" must be an integer between -1000 and 1000`. Two combinations are errors:
  - `menu = true` with no `title`: `page option "menu" needs a "title"`.
  - `parent` on a page that is listed through `menu = true` or through a `title` (with `menu` not given): `a listed page cannot have a "parent"`.
- **Unknown keys** log `[plugin] warning: <plugin>: mah.page("<path>"): unknown option "<key>"` and are otherwise ignored, so existing plugins keep loading.
- **Re-registering a path** from the same plugin load replaces the entry's metadata but **keeps its original sequence number**, so its place among equal `order` values is stable. A reload gives its pages new sequence numbers.

### 2.2 Listed pages and context pages
Each page resolves to exactly one of two kinds.
- **Listed:** the page has `menu` true (explicit, or by default from `title`), or a `mah.menu` call targets its path. A listed page appears in the dropdown, strip, plugin home and directory.
- **Context:** any other page. It is opened from another page that supplies the context it needs (for example `item?id=3`), so it never appears in navigation. Its header, strip and breadcrumb come from its parent (2.4).

### 2.3 Titles
A page's title comes from the first of these that exists:
1. `title`
2. the label of a `mah.menu` call targeting the page
3. a title derived from the path. Split the path on `/`. In each segment, turn `-` and `_` into spaces and trim spaces at the segment's ends (a segment made only of `-` and `_` stays as written), then upper-case the first letter of the first segment only. Join the segments with " / ". For example, `reports/monthly-sales` becomes "Reports / monthly sales".

Every page needs an h1 and a tab title. The path is the only name the host has, so the docs say "add a `title` to choose the wording".

### 2.4 Parent of a context page
1. `parent`, if it names a listed entry of the same plugin: a listed page or a `mah.menu` link, never the Documentation entry.
2. Otherwise, the listed entry with the longest path that is a `/`-prefix of the page's path, Documentation aside.
3. Otherwise, none: no strip entry is current, and the breadcrumb ends Plugins › Label › Page.

Parents are resolved at render time, so registration order does not matter. At the end of `init`, any `parent` that names no listed page logs `[plugin] warning: <name>: page "<p>" names parent "<x>", which is not a listed page; using "<fallback|none>"`. A `parent` on a page that a `mah.menu` call lists is ignored, because listed pages have no parent.

### 2.5 `mah.menu(label, path)`
Its signature, validation and errors are unchanged.
- **Pointing at a registered page,** it makes that page listed. This happens even if the page has `menu = false`, because listing is the call's only purpose. The entry's label is the page's `title` if set, otherwise the menu label.
- **Pointing at a path with no page,** it becomes a link entry in the plugin's section and strip.
- **Ordering.** Pages and menu items share one registration sequence counter. A link to a path with no page has order 0; a link to a registered page takes that page's `order`.
- **The same path twice:** one entry, and the last label wins.

### 2.6 Plugin header `label`
`plugin = { name = ..., label = "Project Management" }`. The value must be a string, trimmed to 1–60 runes, with no control characters. If it is invalid, a warning is logged and the label is ignored. The Plugins menu, breadcrumbs, browser tab, page strip, plugin home and `/plugins` directory show the label, or the name when there is none. `/plugins/manage` does not yet.

### 2.7 Special paths
- `index` also answers `/plugins/<name>`. This is new; no plugin uses `index` today.
- `docs` serves the generated documentation index and `docs/<item>` the generated item pages, each unless the plugin registers that exact path. A registered `docs` page replaces only the index.
- `public/...` serves static assets to GET and HEAD requests, so a page at a path under `public/` is shadowed for those methods. A page at exactly `public` is not shadowed.

### 2.8 End-of-init notice
After `init` returns successfully, if any pages have no title and are not listed, one line is logged (an `index` page is exempt, because it answers `/plugins/<name>`): `[plugin] <name>: pages not offered in navigation (no title and no mah.menu): a, b`.

### 2.9 Rule table (each row is a row of `TestPageRuleTable` or `TestPageOptionErrors`; the docs carry the same table)

| title | menu | parent | mah.menu targets it | kind / outcome |
|---|---|---|---|---|
| set | not given | not given | no | listed |
| set | false | any | no | context, titled |
| not set | not given | any | no | context, derived title |
| any combination not marked as an error | | | yes | listed; label = title or menu label; a `parent` is ignored |
| not set | true | any | any | error: `menu` needs a `title` |
| set | not given or true | set | any | error: a listed page cannot have a `parent` |

The errors are raised by `mah.page` itself, so a `mah.menu` call cannot avoid them.

## 3. What the user sees

### 3.1 Plugins dropdown (desktop)
**Button.** The Plugins button becomes a disclosure button: `aria-expanded` plus `aria-controls="plugins-nav-panel"`, and no `aria-haspopup`, because the panel now holds a search field and groups rather than a menu. The Admin dropdown is a plain link list whose semantics two specs pin, so it stays as it is. Converting Admin is a follow-up.

**Panel contents, top to bottom:**
1. "Manage Plugins" (admins only), then a divider.
2. The filter field, when there are more than 12 entries (3.4).
3. One section per reachable plugin that has at least one listed entry. Sections are sorted by label, case-insensitively, then by name:
   ```html
   <div role="group" aria-labelledby="plugin-nav-group-<name>">
     <span id="plugin-nav-group-<name>" class="navbar-dropdown-heading">Label</span>
     <ul role="list"><li><a class="navbar-dropdown-item" href="…" [aria-current="page"]>Entry</a></li> …</ul>
   </div>
   ```
   Entries are listed in (order, sequence) order.
4. "All plugin pages", linking to `/plugins`.

**Behaviour:**
- **Scrolling.** The panel has `max-height: min(70vh, 32rem); overflow-y: auto`. A focused link is scrolled into view by the browser.
- **Closing on focus-out.** `@focusout="if ($event.relatedTarget && !$el.contains($event.relatedTarget)) <flag> = false"`, where `<flag>` is `adminOpen` or `pluginsOpen`.
  - The `relatedTarget` guard keeps a Safari click on a link from closing the panel before the click lands. A click on the scroll area or scrollbar also leaves the panel open.
  - Outside clicks still close it through the existing `@click.outside`, and Escape still closes it.
- **Highlight.** The Plugins button is highlighted when `pluginNavMenu.Active` is true, which is the case for `/plugins`, `/plugins.body` and any path under `/plugins/`.
- **Visibility.** The Plugins button shows when `hasPluginManager and (not authEnabled or currentUser.IsAdmin or pluginNavMenu.Groups)`.
- **Reduced motion.** The `x-transition` classes gain `motion-reduce:transition-none`.

### 3.2 Mobile panel
The panel's Plugins section stays last and gains the same groups and filter. Its group headings use `plugin-nav-mobile-group-<name>` and its filter field `plugin-nav-filter-mobile`. Reaching a page takes 2 clicks: the hamburger, then the link. The panel already scrolls.

### 3.3 Header on every plugin page
The header lives inside title.tpl's region. That region sits above the content grid, so the header looks identical with and without `hide_sidebar`.
- **Breadcrumb.** Home › Plugins › *Label* › [*Parent title*] › *Page title*. The last crumb is the current page.
- **h1.** The page title.
- **Description.** When set, a muted `p` under the h1. A plugin with a single listed page still shows its description, but no strip.
- **Strip.** `<nav aria-label="<Label> pages" class="plugin-page-nav"><ul>…</ul></nav>`, shown when the plugin has two or more entries. The entries are the listed pages and links in order, then "Documentation" when generated docs exist and no `docs` page is registered.
  - **The current entry** carries `aria-current="page"`, a 2px bottom border and weight 600. It is chosen as follows:
    - the entry whose path equals the request path.
    - for a context page, its parent.
    - for `docs` and `docs/...`, Documentation.
    - for `index`, the index entry, at both `/plugins/<name>` and `/plugins/<name>/index`.

    Paths are unique, and a context page has at most one parent, so at most one entry is current.
  - **Links** are at least 44px tall, with at least 12px of inline padding.
  - **Focus** uses the existing focus colour, a 2px outline and `outline-offset: -2px`, so the scroller does not clip the ring.
  - **Scrolling.** The strip scrolls on the x axis with `scrollbar-width: thin` and no scroll-snap (snapping clipped a focused link's ring; see §9).
  - **Scroll cue.** The edges carry scroll-shadow gradients, attached `local, local, scroll, scroll`, so a shadow shows only where more entries lie past the edge. Forced colors drops these backgrounds, and the native scrollbar is the cue there.
  - **Load position.** An `x-init` sets `scrollLeft` so the current entry is centred. It moves neither the window nor focus.
- **Browser title.** "*Page title* · *Label*". The `<title>` block in pluginPage.tpl is removed.
- **Content.** The handler's HTML is rendered directly in `<main>`, below the header, with no wrapper element. The docs tell authors to start their headings at h2.

### 3.4 Filter (only when the caller's own list exceeds 12 entries)
- The server counts the entries after access filtering and renders the filter only above 12.
- The markup is a visible `<label for="plugin-nav-filter">Filter plugin pages</label>`, then `<input type="search" id="plugin-nav-filter" autocomplete="off">`, then one `<p class="sr-only" aria-live="polite">`.
- Typing hides entries whose title and plugin label do not contain the text, case-insensitively, using `x-show`. Hidden entries are not focusable. A section with no matches is hidden.
- The live region reads "N pages shown" ("1 page shown" for a single match) or "No pages match", debounced by 250ms.
- Enter focuses the first visible link. Tab moves to the first visible link. Escape closes the panel and returns focus to the button.
- With JavaScript off, every link still shows.

### 3.5 Plugin home (`/plugins/<name>`, `/plugins/<name>/`)
- **Generated home.**
  - **Breadcrumb:** Home › Plugins › *Label*, with the label as the current crumb.
  - **Header:** the h1 is the label. Under it are the description, the version and the strip.
  - **Main:** a visually hidden `h2` "Pages", then a card per entry (an `h3` link plus the description), then an `h2` "Documentation" linking to the docs, when docs exist.
  - **Cards** use the existing `bg-white rounded-md shadow` style with stone text.
- **Registered `index` page.** If the plugin registers `index`, that page renders here instead, with the same breadcrumb and its own title as the h1. Its other options, such as `hide_sidebar`, apply.
- **POST.** A POST to the generated home renders the home. A POST to an `index` page passes through to it.
- **Nothing to show.** A plugin with no entries and no docs gets the not-found response (3.7).

### 3.6 Directory (`/plugins`, `/plugins.json`, `/plugins.body`)
- **Header.** The h1 is "Plugins", and the breadcrumb is Home › Plugins. Admins get a "Manage plugins" action.
- **Sections.** One per reachable enabled plugin that has entries or docs. Each has an `h2` linking the label to its home, the description, and a `ul` of the entry links.
- **Empty state.** "No plugin pages are available", plus a Manage link for admins.
- **JSON.** `pluginDirectory: [{name, label, description, homeUrl, entries: [{title, description, url}]}]`.
- **Trailing slash.** `/plugins/` redirects to `/plugins` with a 301.

### 3.7 Not found and errors
- **Unknown page of a reachable plugin.** 404 inside the chrome. The breadcrumb is Plugins › Label, the h1 is "Page not found", followed by a sentence naming the path and a `ul` of the plugin's entries.
- **Unknown or disabled plugin.** 404. The h1 is "Page not found", with a link to `/plugins`.
- **JSON** (via the Accept header): the same status, with `pluginError: "Page not found"` in the body.
- **Handler error.** Unchanged: 200 with the red alert, now inside the chrome.
- **Not a breaking change for text matchers.** The text "Page not found" stays.
- **Status change.** The move from 200 to 404 is listed in the PR under "Behaviour changes".

## 4. Technical design

### `plugin_system`
- **Struct changes.**
  - `pageEntry` gains `title`, `description`, `parent`, `order`, `menuSet` (whether `menu` was explicit), `menu` and `seq`.
  - `MenuRegistration` gains `seq`.
  - `pm.navSeq` is incremented under `pm.mu`.
- **Label.** `PluginInfo.Label` is parsed in `readPluginIdentity`. `DisplayName()` returns the label, or the name.
- **New file `page_nav.go`.**
  - `NavEntry{Title, Description, URL, Path string; IsDocs, MenuListed bool}`, plus unexported `order` and `seq`
  - `PluginNav{Name, Label, Description, Version, HomeURL string; Entries []NavEntry; HasDocs, HasIndexPage bool}`
  - `(pm) PluginNav(name) (PluginNav, bool)`
  - `(pm) AllPluginNav() []PluginNav`: enabled plugins that have entries or docs, sorted.
  - `(pm) ResolvePluginPage(name, path) (ResolvedPage, bool)`: one `RLock` snapshot holding the kind (page, context, docs, docsItem, home or index), the title, description, `HideSidebar`, the parent entry, the `PluginNav` and the current index.
  - All of it is computed from in-memory maps on each call, **with no cache**, so it can never be stale. `BenchmarkAllPluginNav` (20 plugins × 10 pages × 10 doc items) had a target of under 50µs/op, which is under 1% of a 5ms page render. It measured 21.5µs/op and 462 allocs/op on an idle machine in milestone 1. The benchmark reports the figure and asserts no threshold.
- **End-of-init warnings** are emitted in `loadPlugin` after `init` returns.
- `GetMenuItems`, `GetPages`, `HasPage` and `PageHidesSidebar` stay as they are.

### `server`
- **Nav context.** One helper, `pluginNavMenuContext(access, pm, path)`, returns `pluginNavMenu{Groups, Active, EntryCount, ShowFilter}`. It runs at server.go:161 and routes.go:265.
  - The context key `pluginNavMenu` replaces `pluginMenuItems`, which is removed.
  - The JSON discard list swaps `pluginMenuItems` for `pluginNavMenu`.
- **One access filter.** `offeredPluginNav(access, groups)` is the only access filter, keyed by plugin name. `docs/architecture/plugin-pages.md` records that any per-page rule belongs there.
- **Routes.** These are added inside `if pm != nil`, before the prefix catch-all:
  - `GET /plugins` with the suffixes `""`, `.json` and `.body` (the same loop pattern as the other template routes in routes.go), rendering pluginDirectory.tpl.
  - `GET /plugins/`, which returns a 301 to `/plugins`.
- **Authorization.** `withAuthorization` gets an exact `GET /plugins/` exemption (path and method) next to the block-batch exemption. `pluginCodePathName` is unchanged.
- **Provider.** It reads through a small exported `PluginPages` interface (`ResolvePluginPage`, `PluginNav`, `HandlePage`), which `*PluginManager` satisfies and a test double can interleave.
  - **Header keys:** `pageTitle`, `headingTitle`, `breadcrumb`, `pluginNav` (with Current), `pluginPageDescription`, plus the home or not-found data.
  - **Not found:** `_statusCode: 404` and `_statusKeepsPage: true`.
  - **Plugin gone:** if `HandlePage` fails because the plugin vanished after the snapshot, the result is also a 404.

### Templates and CSS
- **`partials/pluginNav.tpl`** holds the description and the strip. title.tpl includes it.
- **`pluginPage.tpl`** renders one of four states: not-found, home, plugin error or content.
- **`pluginDirectory.tpl`** is new.
- **`menu.tpl`** changes as described in 3.1, 3.2 and 3.4. The filter's Alpine logic is a small `pluginNavFilter` `Alpine.data` in `src/components/`, registered in main.js.
- **CSS.**
  - `index.css` gains `.navbar-dropdown-heading`, `.navbar-dropdown-menu--scroll`, `.navbar-dropdown-filter`, `.navbar-dropdown-filter-input`, `.plugin-page-description`, `.plugin-page-version`, `.plugin-page-nav*` and `.plugin-home-card`.
  - The `:focus-visible` outline rule is extended to the new interactive classes.
  - It uses the existing `--nav-*` and stone tokens, plus a few literal colours (`#57534e` and two translucent `rgba` values).

### Bundled plugins
Each gets a patch version bump. Every old version string is grepped across `plugins/`, `e2e/`, `docs-site/` and `*_test.go` first. The three byte-identical e2e copies are kept identical.
- **project-management** (and its copy)
  - `label = "Project Management"`.
  - `board`: `{title="Projects", description=…, hide_sidebar=true}`.
  - `backlog`, `dashboard` and `timeline`: `{title, menu=false, parent="board", hide_sidebar=true}`. pm.js switches between these views itself.
  - The four `mah.menu` calls go.
  - The duplicate `<h2 class="pm-app-title">` and its CSS rule are removed. Only pm.css used them.
- **ketchup** (and its copy)
  - label "Ketchup".
  - `edit`: `{title="Image editor", description=…}`.
  - `mah.menu` is removed. Its section h2s stay.
- **location-history** (and its copy)
  - It gains a label.
  - `query`: `{title="Timeline", description=…}`.
  - `mah.menu` is removed. The hero h2 stays.
- **fal-ai** (`plugins/` only; the frozen e2e copy stays as live legacy-API coverage)
  - label "fal.ai".
  - `generate`: `{title="Generate image"}`.
  - The three duplicate `<h2>Generate Image</h2>` are removed.
- **example-plugin** (`1.0` → `1.0.1`)
  - label "Example Plugin".
  - `info`: "Plugin info", order 10. It links to `item?id=1`.
  - `settings-preview`: "Settings preview", order 20, with a description.
  - `item`: "Item detail", `menu=false`, `parent="info"`.
  - The duplicate h2 is removed.

### Docs
- **`docs-site/docs/features/plugin-hooks.md`**
  - **Pages:** the example snippet, the options table, the 2.9 rule table, then "Page options", "Listed pages and context pages", "What the host builds from the options", "Plugin label", "Special paths", "Headings: start at h2" and not-found behaviour.
  - **Menus:** the 2.5 rules.
  - **Complete Example:** updated.
- **`plugin-system.md`** (the header-fields table) documents `label`, and **`api/plugins.md`** documents the new routes. `plugin-lua-api.md` describes neither `mah.page` nor the header, so it needed no change.
- **`docs/architecture/plugin-pages.md`**: invariants, why there is no cache, the access-filter rule, and why `/plugins` is not a plugin-code path. It is added to the subsystem list in `AGENTS.md`.
- **Wording** must match the code. No em dashes.

## 5. Verification

### Fixtures (`e2e/test-plugins/`)
- **`test-pages`** (label "Test Pages")
  - `index`: listed, `hide_sidebar`.
  - Listed pages `alpha` (order 20), `beta` (10), `reports` (30) and `reports/monthly` (40), each with a description.
  - Context page `reports/monthly/detail`: default parent `reports/monthly`.
  - Context page `item`: `parent="alpha"`, linked from alpha.
  - A legacy `mah.menu("Legacy", "legacy")` on an untitled page.
  - Context page `broken` (`title = "Broken"`, `menu = false`): its handler raises an error.
  - One shortcode, so it has docs.
  - That makes 7 entries.
- **`test-pages-lite`** (no label): listed pages `one` and `two`, no `index`, so it covers the generated home.
- These fixtures are enabled only inside their specs, in `beforeEach`/`afterEach`, the same as test-banner.

### C1 Navigation
- **Go, `page_nav_test.go`**
  - ordering, the shared sequence, and the stable sequence on re-register.
  - the 2.5 merge rules, the docs entry, `index`, the 2.3 titles, and the 2.4 parents. Parent cases:
    - the longest-prefix case.
    - a `parent` naming a context page falls back.
    - the `reports` and `reports/monthly` pages are each current only on their own path.
  - the set of listed pages equals the `PluginNav` page entries, for a mixed registration.
  - label fallback.
- **E2E, `e2e/tests/plugins/plugin-pages-structure.spec.ts`**
  - **Desktop dropdown:** sections, entry order, context pages absent, "All plugin pages" present.
  - **Mobile (390px):** the same sections.
  - **Header:** breadcrumb, h1, description, and the strip's current entry on a listed page, `reports/monthly`, `reports/monthly/detail` (parent marked, parent crumb), `item` (reached by clicking its link on alpha), a docs item, and the `index`/home at `/plugins/test-pages`.
  - **Strip:** clicking an entry navigates.
  - **2-click walk:** with test-pages, test-pages-lite, test-banner, ketchup, project-management, location-history and fal-ai enabled, for every dropdown link:
    - from `/notes`, open Plugins, click the link, and assert a 200 status and that the h1 equals the entry text.
    - on mobile, the hamburger, then the link.
  - **Mobile at 390×640:** scroll the panel to the last section's last link and activate it.

### C2 Author API
- **Go table test.**
  - every row of 2.9.
  - each invalid option: a numeric title; an empty or whitespace title; an 81-rune title; a 281-rune description; a control character in the title; `order` of 1.5, NaN or 2000; `menu="yes"`; a non-string `parent`; an invalid `parent` path.
  - the three forms of the third argument.
  - an unknown key loads the plugin and logs the warning.
  - the end-of-init notices for unlisted pages and for an unresolved parent, triggered through enable and through reload.
  - `label` valid, invalid (warned and ignored) and absent.
  - every error text is asserted by substring.
- **Legacy compatibility.**
  - test-banner and the frozen fal-ai load unchanged, and `plugin-pages.spec.ts` passes unchanged.
  - One added test checks that test-banner's links sit under a "test-banner" section.
  - The bundled copy-equality Go tests and the existing project-management, ketchup and location-history specs pass.

### C3 Accessibility and consistency
- **axe: new spec `e2e/tests/accessibility/plugin-pages-a11y.spec.ts`.**
  - It runs on these pages and states:
    - `/plugins` and `/plugins/test-pages-lite` (the generated home)
    - `/plugins/test-pages` (the index, with `hide_sidebar`)
    - a listed page, `reports/monthly`, a context page and a docs item
    - the 404 page and the handler-error state
    - `/notes` with the Plugins dropdown open, unfiltered and filtered
    - the open mobile panel
  - It runs at 1280px, 390px and 320px (the 320px run doubles as the 400% zoom check).
  - Expected passes, asserted by name: `region`, `landmark-unique`, `heading-order` and `scrollable-region-focusable`. Zero violations are allowed. The labels "Breadcrumb", "<Label> pages" and the site nav's label differ, so `landmark-unique` holds by construction.
- **Reflow.** At 320px, on a listed page, the home, the directory and the 404, `documentElement.scrollWidth` is at most 320, and the h1 and breadcrumb are not clipped.
- **Keyboard, desktop.**
  - Tab to Plugins, Enter, then Tab to the group links, then Enter navigates.
  - On the page, Tab through the strip. At 390px and 520px, where the strip overflows (asserted first), each focused link must lie inside the strip's rect, have `outline-style: solid`, and have an outline width of at least 2px.
  - Focus-out on both Admin and Plugins:
    - Tab past the last item closes the panel.
    - Shift+Tab from the first item back to the button keeps it open.
    - Shift+Tab from the button out closes it.
    - A mouse click on the panel padding while it overflows keeps it open.
  - Escape closes the panel and restores focus to the button.
  - Admin link clicks still navigate.
  - With the panel clipped (1280×600, many plugins enabled), Tab reaches the last link, which must be visible inside the panel, and Enter navigates.
- **Keyboard, mobile.** Hamburger, Enter, Tab within the trap to the group links, Enter. Escape returns focus to the hamburger.
- **Skip link.** "Skip to main content" moves focus inside main, past the header and strip.
- **Filter.** With all fixtures enabled there are more than 12 entries, so it renders.
  - Typing filters, and the live region settles at "N pages shown" or "No pages match".
  - Enter focuses the first visible link. Tab after typing reaches the first visible link.
  - Escape closes the panel.
  - With 12 or fewer entries, there is no filter and no live region.
- **Aria snapshots (`toMatchAriaSnapshot`).**
  - the open dropdown: the `Test Pages` group's list in order; a separate assertion checks `aria-current`. The mobile snapshot covers the `test-pages-lite` group.
  - the mobile Plugins section.
  - the home's heading tree: h1, then h2 Pages, then h3s, then h2 Documentation.
- **Consistency.**
  - `#page-title` on a plugin page has the same computed font-size, weight and colour as on `/notes`.
  - Strip link font-size equals the breadcrumb link font-size.
  - Strip links are at least 44px tall, and dropdown items at least 24px.
- **Scroll cue.**
  - At 390px the strip has `scrollWidth > clientWidth`.
  - Its computed `background-attachment` is `local, local, scroll, scroll`.
  - The current entry lies fully inside the strip.
  - `window.scrollY` is 0, and `document.activeElement` is `body`.
- **Reduced motion.** With `reducedMotion: 'reduce'`, the dropdown is at opacity 1 on the first frame after the click.
- **Screenshot review** at 1280px and 390px: the dropdown, the header, the strip at start, middle and end, the home and the directory. Posted in the progress updates.
- **Forced colours and CSS scan.** `internal/arch/forced_colors_focus_test.go` and `./scripts/css-scan-test.sh` pass.
- **VoiceOver spot check,** with pass criteria:
  - "Test Pages, group" is announced on entering the section.
  - "current page" is announced on the current strip link.
  - The h1 is announced on arrival.

  Results are reported in the PR, in addition to the automated snapshot.

### C4 Correctness under access and lifecycle
- **Go server tests, using the production router and middleware.**

  | request | principal | expected |
  |---|---|---|
  | unknown page of a reachable plugin | any | 404 inside the chrome |
  | unknown or disabled plugin | unconfined | 404 |
  | any plugin, existing or not, not opened | confined | 403 (identical for both, so nothing leaks) |
  | opened plugin | confined | 200 |
  | `/plugins` | anonymous | login redirect |
  | `/plugins`, `.json`, `.body` | guest or confined | 200, opened plugins only |
  | `/plugins` | admin | disabled plugins omitted |
  | `/plugins/` | confined | 301 |
  | unknown page, `Accept: application/json` | any | 404 with `pluginError` |

  Also:
  - `requiredCapability` is `capRead` for `/plugins`, `/plugins.json` and `/plugins.body`.
  - `pluginCodePathName("/plugins")` returns `("", false)`.
  - The exemption covers exactly `/plugins/`, not `/plugins/x` or `/plugins//x`.
  - `offeredPluginNav` with `PluginAccessFor(context.Background(), nil)` returns nothing.
  - An editor and a confined guest get identical nav for an opened plugin, and the guest gets none for a closed one.
- **Routing regressions** (production router):
  - `/plugins/manage` still renders the manage page.
  - `/plugins/<name>/public/x.js` still serves the asset.
  - `/plugins/test-pages` reaches the provider.
- **Lifecycle (Go).**
  - **Deterministic re-enable interleave:** generation A, then generation B under the same name, then `unregisterPluginLocked(name, stateA)`. Only B's entries remain.
  - **Reload with a changed script:** titles changed, one page removed, one added. Only the new generation is visible.
  - **Disable and enable:** the plugin leaves `AllPluginNav` on disable and returns on enable.
  - **Vanish after snapshot:** a `PluginPages` test double disables the plugin between `ResolvePluginPage` and `HandlePage`. The result is a 404.
- **E2E, default project.** Disable test-pages through the manage API: on the next load its section is gone and its URLs return 404. Enable it again and the section is back.
- **E2E, auth project: `e2e/tests/auth/plugin-pages-access.spec.ts`.**
  - A confined guest with test-pages opened through `scopedAccess` sees only its section in the dropdown and in `/plugins`, and gets 403 on test-pages-lite.
  - A guest with nothing opened gets no Plugins button.
  - A non-admin editor sees all the sections.
- **Benchmark.** `BenchmarkAllPluginNav` targets under 50µs/op; it reports the figure and asserts no threshold. The figure is reported in the PR.

### Runs (all must pass before review)
- `npm run build`
- the Go unit tests on SQLite (sharded make target)
- the Go tests on Postgres
- the full E2E: browser (default, auth) and CLI projects, on SQLite and on Postgres
- `./scripts/css-scan-test.sh`

Postgres coverage is regression coverage only, since nothing here touches SQL.

## 6. Settled questions
- **The plugin home** is the breadcrumb target, the destination for the directory's section heading, and the not-found fallback. It is not a listed page, and the dropdown section heading is a non-interactive label. This avoids announcing the plugin name twice and keeps the dropdown to destinations only. Every listed page is in the dropdown. The home is one click from any of its plugin's pages, through the breadcrumb. When a plugin registers `index` with a `title` (or lists it with `mah.menu`), the home is a listed page and appears in the dropdown. An untitled `index` is the home but is not listed.
- **Trailing slashes.**
  - `/plugins/<name>/` reaches the provider through the existing `PathPrefix("/plugins/")`. The provider's `SplitN` yields an empty page path, which renders the home, the same as `/plugins/<name>`. A Go router test covers both.
  - `/plugins/<name>/<page>/` is not normalized and returns 404, as it does today.
- **`parent` cannot form cycles.** A `parent` must name a *listed* page, and listed pages have no parent, so the relation is always one step deep. A page that names itself is a context page naming a non-listed page, so it falls back. A Go row covers the self-parent case.
- **`label` parsing.** It is read in `readPluginIdentity` (manager.go). That one function serves both discovery (`readPluginHeader`) and load. `/plugins/manage` does not show the label yet (a follow-up in section 9).
- **End-of-init notices are advisory.** Render-time resolution is what governs. A page registered after `init`, for example in a setup action, is resolved correctly at render and is simply not mentioned in the notice.
- **Keyboard contract.** The Plugins panel follows the WAI-ARIA disclosure navigation pattern: Tab and Shift+Tab move through it, Enter activates, Escape closes. Arrow-key navigation is deliberately absent, since that belongs to `role="menu"`, which this is not. The docs and the PR say so.
- **Mobile ids.** The mobile copy uses `plugin-nav-mobile-group-<name>` for group headings and `plugin-nav-filter-mobile` for the filter input and its `label for`; the live regions have no id. The dropdown uses `plugin-nav-group-<name>` and `plugin-nav-filter`, so no plugin name can collide. An E2E test and `TestPluginNavIdsAreUniqueAcrossPluginNames` assert that the ids are unique across the page.
- **Caching.** HTML responses carry no `Cache-Control`; only static delivery sets one (`server/static_delivery.go`). A disabled plugin's pages therefore leave every next page load, and its URLs return 404 at once.
- **Window between snapshot and handler.** A page can vanish between the nav snapshot and the handler run, during a disable. That request returns 404 inside the chrome. The vanish-after-snapshot test covers it.
- **project-management** has no h1 of its own: pm.js renders none (grep). After its old title heading is removed, the host h1 is the only h1; `pm.js` headings start at h2.

- **Escaping and injection.**
  - Plugin-supplied strings (`label`, `title`, `description`, derived titles, menu labels) go only into HTML text nodes and quoted attribute values, through pongo2's autoescape.
  - They are **never** interpolated into an Alpine or JS expression.
    - The filter reads each link's text from a `data-filter-text` attribute in its JS.
    - The current highlight uses the server's `pluginNavMenu.Active` boolean.
    - The existing `'{{ pi.FullPath }}' == currentPath` expression in menu.tpl:83 is deleted.
  - Tests:
    - A Go template test renders the nav with a label and title of `"><img src=x onerror=alert(1)>'"` and asserts the raw markup is escaped.
    - An E2E test registers such a title in the test-pages fixture (`title = [[Beta Quote' "<b>]]`) and asserts the page shows it as literal text and no dialog fires.
- **Ids are safe.** Every generated id comes from the plugin *name*, which `validPluginName` (`^[a-z][a-z0-9_-]{0,49}$`, manager.go:105) restricts to id-safe characters. A label never goes into an id.
- **Docs are not in the dropdown.** Generated documentation is reference material, not a destination a plugin lists. It appears in the strip and on the home, one click from any of the plugin's pages. "Listed in navigation" in criterion 1 means a plugin's listed pages and `mah.menu` links. A `mah.menu` link to `docs` is the one documentation entry the dropdown keeps (`MenuListed`), because the author listed it. The docs say so.
- **A plugin with only context pages** has no dropdown section and no directory entry (unless it has docs). Its pages still resolve with the full header. The docs say so, and a Go row covers it.
- **Menu-link entry becoming a page.** An entry merges by path. When a `mah.menu` link is registered first and `mah.page` registers the same path later (or the reverse), there is one entry. It keeps the **lower** of the two sequence numbers, and its label follows 2.5.
- **`index` and `mah.menu`.** `mah.menu(label, "index")` lists the `index` page under that label, like any page. Its link points to `/plugins/<name>`. Without a registered `index` page, the menu link is a plain link to `/plugins/<name>/index`, which returns the 404 not-found page. That is the same rule as any menu link to a missing path. Both cases have Go rows.
- **Menu paths cannot carry a query string.** `mah.menu` validates its path with `validPagePath`, which allows no `?`. A context page such as `item?id=1` is therefore linked from a page's own HTML, never from `mah.menu`. The docs and the example say so.
- **Entry count.** There is no hard cap on pages per plugin. The filter (over 12 entries) and the panel's scrolling cover large lists. The benchmark sizes 20 plugins × 10 pages.
- **Cost on JSON requests.** `pluginNavMenuContext` is computed only when the request will render HTML (`!http_utils.TemplateRequestWantsJSON(r)`). JSON responses discard it anyway. A Go test asserts that `AllPluginNav` is not called for an `Accept: application/json` request to `/notes`, using a counting test double.
- **Allocations.** The benchmark runs with `-benchmem`. Bytes/op and allocs/op are reported in the PR next to ns/op. The target stays 50µs/op, measured rather than asserted.
- **Index changing between snapshot and handler.** The provider decides once, from the snapshot, whether `/plugins/<name>` renders the `index` page or the generated home. If the snapshot says `index` and `HandlePage` then finds it gone, the request returns 404 under the same vanish rule. It never falls through to a mixed render.
- **More E2E coverage.**
  - **auth project:** a confined guest with test-pages open loads a page. An admin then disables test-pages through the API. The guest's next load has no section, and the page URL returns 403, the same as a plugin that never existed.
  - **default project:** `/plugins/test-pages-lite` returns 200 with the generated home. It used to return 200 with "Page not found".
- **VoiceOver is not a gate.** The aria snapshots and axe are the gates. The VoiceOver spot check is extra evidence reported in the PR.
- **Admin and Plugins differ.** The PR's "Behaviour changes" section calls out that the Plugins button is now a disclosure button while Admin keeps `aria-haspopup`.

- **Lists inside groups.** Each dropdown group wraps its links in `ul role="list"` (Tailwind's list reset strips the implicit role in Safari, so the role is explicit). A screen reader announces "Test Pages, group, list, 6 items" (Documentation is not in the dropdown). The aria snapshot pins the list and its item order.
- **Current marker under forced colors.** Forced colors keeps borders and repaints their colour to `CanvasText`, so the 2px bottom border stays visible, and only the current entry has one. As a precaution the rule also sets `border-bottom-color: CanvasText` inside `@media (forced-colors: active)`, matching the existing forced-colors blocks at index.css:6803. An E2E check with `page.emulateMedia({ forcedColors: 'active' })` asserts that the current link's computed `border-bottom-width` is `2px` and `border-bottom-style` is `solid`, and that no other strip link has a bottom border.
- **Focus-out when `relatedTarget` is null** (focus going to browser chrome, or a click on a non-focusable spot). The panel stays open. That is deliberate, since the same guard is what keeps Safari link clicks working. `@click.outside` and Escape close it as before. An E2E test clicks the page body outside the panel and asserts it closes.
- **Docs in the 2-click walk.** The walk also clicks Plugins, then a test-pages entry, then the strip's Documentation entry. It asserts status 200, the h1 "Documentation" and `aria-current` on that entry.
- **Plugins with only context pages.** The 2.8 end-of-init notice also covers this case: `[plugin] <name>: no page is listed in navigation; its pages are reachable only by link`.
- **What a guest sees on `/plugins`.** An unconfined guest sees every enabled plugin's sections, which is the same set the flat menu offered them before (`offeredMenuItems` with unconfined access). Nothing new is exposed. A confined guest sees only the plugins opened to them. The auth E2E also fetches `/plugins.json` and `/plugins.body` as the confined guest and asserts that only the opened plugin appears.
- **Reserved names.** Plugin names `manage` and `block` are already refused at load (`reservedPluginNames`). A Go row asserts that loading a plugin named `manage` still fails, so `/plugins/manage` can never be a plugin home.

## 7. Out of scope (PR follow-ups)
- A multi-level page tree.
- Per-page icons.
- Converting the Admin dropdown to the disclosure pattern, which means updating the two pinned specs.
- A status code for handler errors.
- Rewriting third-party page HTML.

## 8. Status

- [x] M1: page options, plugin `label`, the per-plugin navigation model (`plugin_system/page_options.go`, `page_nav.go`).
- [x] M2: server side: `offeredPluginNav`, `/plugins` directory, routes, authz exemption, provider rewrite, 404 inside the layout.
- [x] M3: grouped Plugins dropdown and mobile panel with filter, header and page strip, plugin home.
- [x] M4: bundled plugins migrated (project-management, ketchup, location-history, fal-ai, example-plugin).
- [x] M5: docs (`plugin-hooks.md`, API reference, user guide, `docs/architecture/plugin-pages.md`).
- [x] M6: fixtures and E2E specs (structure, accessibility, access).
- [x] Independent review rounds and docs audits, fixes below.

## 9. Review

Built as planned, with these differences found in review and fixed on the branch. Sections 2 and 4 above already describe the shipped behaviour:

- **Strip scroll-snap dropped.** Proximity snapping pulled the strip back after a focused link scrolled into view, clipping its focus ring. The strip reveals the focused link on `focusin` instead.
- **Generated docs pages own no h1 or trail.** The host header supplies both, so a docs page has one h1.
- **`mah.menu` labels are normalised.** Whitespace runs collapse; an empty label falls back to the derived title.
- **`/plugins/` exemption is GET-only**, matching its GET-only redirect route.
- **A `mah.menu` link to `docs`** is the Documentation entry (not a second one) and stays in the Plugins menu (`MenuListed`), so plugins that listed docs that way keep the link.
- **Group heading ids** use `plugin-nav-group-<name>` and `plugin-nav-mobile-group-<name>`, so no plugin name collides with another or with the filter fields.
- **A plugin with no home** answers `/plugins/<name>` with "has no home page", and its breadcrumb names it without a link.
- **Derived titles trim segment ends**, so `_internal` reads "Internal", not " internal".
- **An untitled `index` page** is the plugin's home, so the end-of-init notice no longer calls it unoffered.
- **Filter field boundary** uses `--nav-text-muted` for 3:1 contrast (WCAG 1.4.11); axe does not check it, so an E2E test measures it.
- **Docs** were audited sentence by sentence against the code twice; the Complete Example in `plugin-hooks.md` now decodes `meta`, which arrives as a JSON string.

Follow-ups, not done here: show the plugin `label` on `/plugins/manage`; reject Unicode format characters (category Cf) in titles and labels; the items in section 7.
