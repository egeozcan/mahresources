# Saved queries pages: design, UX and usefulness pass

Plan v51, accepted 2026-12-14 (round 59: 9/9/9/9) (scope cut to the cheap high-value pieces; the cannotBind warning and the fuzz target moved to follow-ups; checked in as
`docs/plans/2026-12-14-queries-page-ux.md`).
Branch feat/queries-page-ux, base origin/master 2c793d86.

Saved queries are raw SQL (models.Query: Name, Text, Template, Description). Pages: `/queries`
(listQueries.tpl + partials/query.tpl), `/queries/timeline` (listQueriesTimeline.tpl; its preview pane fetches
`/queries.body?…` and injects the cards with x-html), `/query?id=N` (displayQuery.tpl, inline Alpine runner today),
`/query/new` and `/query/edit?id=N` (createQuery.tpl). Runner `POST /v1/query/run?id=N` is read-via-POST for any
unscoped role, takes a JSON body of params, returns `{columns, rows}`, no row cap. Template providers get the
request-bound context; their decoder ignores unknown keys. Visual reference: the MRQL page (templates/mrql.tpl).

## Criteria (agreed, fixed)
1. USEFULNESS: list shows what each query does (description, parameter names) and runs it in one click; detail
   shows row count, copy / download as CSV, param values persist in the URL so a run is bookmarkable.
2. KEYBOARD-FIRST UX: run a parameterised query by keyboard alone; real labels; Enter or Cmd/Ctrl+Enter runs;
   sensible focus; empty/error/loading states clearly announced.
3. VISUAL CONSISTENCY: matches app card/button/code styling; SQL whitespace glitch fixed; fine at 1440px and 390px.
4. NO REGRESSIONS + A11Y: existing Go/E2E query tests pass; user Templates reading `results` still work; new E2E
   tests for each change; axe has no new violations.

## Scope
In:
- Cards (server-rendered only, no new Alpine component): description, parameter chips, SQL preview, a Run link.
- Detail page: light SQL block with the whitespace glitch fixed and a Copy SQL button; a labelled run form (Enter,
  Cmd/Ctrl+Enter, Escape cancels a running query); one status line; a "Jump to results" link after a run; MRQL-style error alert; "Results · N rows" header with Copy CSV and Export CSV;
  parameter values in the URL (`p.NAME=`), so reload and bookmarks restore them.
- Parameter names computed on the server by a small Go scanner (today's JS rule, minus its phantom-name bug,
  aligned with the runner's name bytes). Names only: no new warnings.
- Sidebar label "Text" → "SQL" on the list and timeline.

Out (follow-ups, listed in the PR): Copy SQL on cards, a "jump to results" control, a "copy run link" button,
remembered parameter values across visits, a "can't run as written" warning for SQL the runner can never bind
(`:id::int`, 'Re: x'; today and after this PR it runs and shows the runner's error), a Go fuzz target for the scanner, Duplicate, a per-card Edit button, a results display cap and a server-side row cap, pagination, SQL highlighting, run history, docs-site screenshot retake.

"One click" (acceptance wording for criterion 1): a zero-parameter query runs in ONE click from its card (the Run
link opens `/query?id=N&run=1`, which runs on arrival). A parameterised query cannot run without values: its card
button reads "Run…" (ellipsis = needs input; aria-label "Run <name>: enter parameters first", visible text first per
WCAG 2.5.3) and opens the page with the first input focused and a prompt: one click, the values, Enter.
"Bookmarkable": after a run the URL holds every value (`/query?id=N&p.since=2026-01-01`); a bookmark or reload
reopens with the values filled, one Enter from running. Reload never re-runs by itself. A hand-built link with
`run=1` and every `p.NAME` runs on open (documented; that is how the card's zero-parameter link works).

## 0. Process
- [x] Baseline 2026-12-14 on the untouched worktree (2c793d86), outputs kept outside the repo:
  - E2E (SQLite), 20 query-related specs incl. the a11y pages suite: 317 passed, 0 failed (e2e.txt).
  - axe on `/queries`, a parameterised `/query?id=N` after Run, a zero-parameter query after Run, with the E2E
    helper's own tag set (`WCAG_AA_TAGS`: wcag2a/aa, 21a/aa, 22a/aa, best-practice): 0 violations each
    (axe-before-full.json). Pass condition for every new state: zero violations under that helper, no exclusions.
  - Go SQLite (models, internal/arch, server/api_tests): all pass (go-sqlite.txt).
  - Go Postgres (mrql, server/api_tests): all pass (go-pg.txt); PG E2E (10 query specs): 95 passed (e2e-pg.txt).
  - Tab stops from the h1 to `.query-results` on a zero-parameter query: 5 (tabs-before.txt; ws11 bound is 80).
- [x] Selector grep for every string that changes ("Something went wrong", "Updated on", parseQueryParams,
  Run-button selectors, query-code, query-card-sql, queryParams, window.results, result-container, query-results,
  the "Text" label). To update: e2e/pages/QueryPage.ts, a11y 08 (`[x-init*="parseQueryParams"] input`),
  template-a11y-heading-levels, ws3-error-surfaces (`.text-red-700`), ws11_query_surfaces_test
  (`findOpenTag(body,"query-results","div")` needs `:tabindex=`, `:role=`, `:aria-label=` and the literal
  `columns && columns.length > 0`), ws3_error_messages_test (finding 100). Unrelated, stay: table-block `queryParams`
  JSON and its tests, plugin modal "Run" buttons. ws11's finding-24 test clicks `getByRole('button', { name: 'Run' })`
  (case-insensitive substring): it must still find exactly one button, so no other button on the detail page may
  contain "run" (the new ones are Copy SQL, Copy CSV, Export CSV; the card Run is a link on another page).
  Re-run unchanged: entities/query.spec.ts (`text=SELECT * FROM tags LIMIT 10` must stay unique), query-clear-template,
  query-description-and-sql-ref, template-error-handling, empty-query-no-crash, query-page-no-console-errors, timeline,
  page-title-consistency, phase3-sweeps, ws10-global-chrome, cli-queries, ws14, 02-a11y-components, timeline-a11y.
- [x] Plan file + `./docs/plans/generate-index.sh`; tick items; end with a Review section; nothing in docs/todo.md.

## 1. Parameter names on the server (small Go scanner)
Today the detail page guesses names in the browser with `/(?<!:):\w+(?!:)/g` (src/index.js:88). The cards and the
server-rendered labelled inputs need the names on the server, so the rule moves to Go. The runner
(RunReadOnlyQuery: `::` doubled to `::::`, then sqlx v1.4.0 named.go) is not changed.
- [x] `func (q Query) HasText() bool` (TrimSpace non-empty) for every "has SQL" gate; Go tests cover `""` and
  whitespace-only Text (inserted directly; the API rejects both).
- [x] `models.ScanQueryParameters(text string) []string`, a hand scanner (Go regexp has no
  lookbehind), about 40 lines, that mirrors sqlx v1.4.0 `compileNamedQuery` (named.go:333-400) byte for byte rather
  than approximating it. Walk the bytes:
  - colons are consumed left to right exactly as the runner's non-overlapping `ReplaceAll("::", "::::")` pairs them:
    a `:` followed by `:` is a literal pair and BOTH bytes are skipped (so `:::a` is one literal pair, then `:a` starts a
    name, matching sqlx on the doubled `:::::a`); a `:` followed by
    `=` is a literal (`:=`); a `:` at the very end of the text is dropped (sqlx ignores it, so it is harmless);
  - any other `:` starts a name: take the maximal run of name bytes, where a name byte is exactly sqlx's test,
    `unicode.IsOneOf({Letter, Digit}, rune(b)) || b == '_' || b == '.'` applied to the single BYTE (so UTF-8 bytes
    such as 0xC3 count, as they do in sqlx); at the very end of the text only a letter or digit byte is kept (named.go
    :359/:367);
  - an empty run (a `:` followed by a space or symbol, as in 'Re: x') and a run whose bytes are not valid UTF-8
    (`:é` is c3 a9; sqlx reads bytes as Latin-1 and 0xA9 is not a letter, so it wants the key "\xc3", which no form
    can send) give no input, exactly as today (the JS regex's ASCII `\w` never offered either); the runner fails them
    as it does today and the page shows its error in the alert;
  - every non-empty run whose bytes are valid UTF-8 is a name, ASCII or not (`:ê` is c3 aa, both letters, so sqlx
    wants "ê", a real key: `:ê` → [ê], with an input labelled ê); a name directly followed by `:` (`:id::int`) is
    still listed (→ [id]); sqlx then fails with "unexpected `:`", as it does today; dedupe in first-seen order.
  `Query.Parameters() []string` (non-nil) wraps it (value receiver; no cache, a linear scan of a short string).
- Differences from the JS regex, all toward the runner: dotted names (`:a.b` → [a.b]; JS [a], whose run then failed),
  and no backtracking (`:id::int` → [id], JS [i]; `:abc:def` → [abc def], JS [ab def]). Colons in string literals
  and comments count, as they do for the runner. A non-ASCII name sqlx reads whole (`:ê`, `:ú`)
  becomes an input, which today's JS (ASCII `\w`) never offered, so such a query becomes runnable from the page.
- [x] Table test `models/query_parameters_test.go`: `x::int, :id` → [id]; `:id::int` → [id] (sqlx errors);
  `CAST(:id AS int)` → [id]; `x := 1` → []; `'12:30'` → [30]; `'12:30:45'` → [30 45] (sqlx errors); `:abc:def` →
  [abc def] (sqlx errors); `:a.b` → [a.b]; `:a.b x` → [a.b]; `x = :a.` at the end → [a]; `x = :a_` at the end → [a];
  `x = :ab` at the end → [ab]; `:a :a :b` → [a b]; none → []; names at start and end; 30 params in order;
  `x = :` at the end → [] (harmless); `arr[1:2]` → [2]; `'Re: x'`, `-- note: x`, `(:)` → [] (sqlx errors);
  `:é x`, `:naïve x` → [] (sqlx cuts the name mid-character, to "\xc3" and "na\xc3"; sqlx errors); `:ê x` → [ê], `:ú x` → [ú] (bind succeeds); `:a_b`, `:_x` → [a_b], [_x]; `:::a` → [a]; `a:::b` → [b];
  `x::int::text` → []; `x::::int` → [].
  Every row not marked "sqlx errors" is bound through `sqlx.Named` with exactly the returned names and must compile;
  every marked row must fail there (it documents today's runner errors; nothing in this PR changes them). The test
  applies the runner's doubling itself (`strings.ReplaceAll(text, "::", "::::")`, with a comment naming
  query_context.go); RunReadOnlyQuery is NOT edited. The runner proofs below go through the real RunReadOnlyQuery,
  so a change to the runner's doubling fails them.
- [x] Differential test next to the table (same file): a deterministic run of 20,000 random strings of length 0-24
  over the alphabet `: = _ . a Z 1 é ê ' - ( ) space` (fixed seed, repeatable in CI, well under a second), each
  asserting that whenever `sqlx.Named` compiles the doubled text, the scanner's names equal sqlx's names deduped in
  order with empty and invalid-UTF-8 names removed. (No Go fuzz target: a follow-up.)
- [x] Runner proofs through the real `RunReadOnlyQuery`: SQLite `SELECT :a AS a, :b_2 AS b`, `SELECT :a.b AS v`,
  `SELECT :ê AS v` and PG (ws11_query_run_pg_test.go) `SELECT CAST(:id AS int) AS v, 1::int AS w` run with exactly
  the names `data-query-params` lists; `SELECT :id::int AS v` with `{id: 1}` errors on both (pins the docs sentence
  in §7).
- [x] A vitest feeds the same table to the old `parseQueryParams` and asserts the only differences are the dotted,
  backtracking and non-ASCII rows (documents the change). `window.parseQueryParams` stays for back-compat.
- Chips, inputs and `data-query-params='{{ query.Parameters|json }}'` all come from this one source (a Go test
  renders `:a_b` and `:_x` and parses the attribute back).
- [x] "+N more": chips from `entity.Parameters|slice:":8"`, count from `entity.Parameters|slice:"8:"|length` inside
  `{% if entity.Parameters|length > 8 %}` (never `add:"-8"`, which concatenates in pongo2). Go test: "+4 more" for 12.

## 2. List page (partials/query.tpl, listQueries.tpl, listQueriesTimeline.tpl)
`article.card.query-card` and its selectable branch unchanged. The inner wrapper's inline `x-data='{ "entity": … }'`
becomes a bare `x-data` (grep: no child, test or script reads the `entity` scope, but the new `card-description`
wrapper's `x-show` needs an `x-data` ancestor, and on a non-selectable card this wrapper is the only one; description.tpl
carries its own `x-data` and is unaffected; an Alpine directive with no `x-data` ancestor is silently inert). No new component: cards are server
markup and work the same inside the timeline's x-html preview. A Go test asserts the wrapper still carries `x-data`
on a non-selectable card. Under the unchanged title + Updated/Created meta, behind `!noDescription`:
- [x] Description (when non-empty; today's gate also required Text, so a description-only query hid it): `<div
  class="card-description" x-show="$store.savedSetting.localSettings.showDescriptions ?? true">` (the same client-side
  setting description.tpl:3 uses, so no empty padded box when descriptions are off) around `partials/description.tpl`
  preview=true (escaped text, 5-line clamp).
- [x] Chips (when HasText and names exist): `<div class="card-badges query-card-params">`, sr-only "Parameters:", up
  to 8 `<span class="card-badge card-badge--muted">:name</span>` (the app's pill, as download.tpl's status), "+N
  more" in the same style. Not interactive: `.query-card-params .card-badge:hover { background: #e7e5e4; }` keeps the
  resting colour. Contrast #44403c on #e7e5e4 ≈ 8.2:1.
- [x] SQL preview when HasText: verbatim `<pre class="query-card-sql"><code>` (update the stale Finding-82 comment),
  truncated 250 chars, clamped to 6 lines (3 with `.query-card-sql--short` when a description shows). The rule
  already has `white-space: pre-wrap; overflow-wrap: anywhere` (Finding 148, index.css:2224), so a long token wraps
  at 390px.
- [x] Run sits in the card HEADER, not in a separate actions row: `card-header` is already a flex row whose
  `card-title-section` is `flex: 1; min-width: 0` (index.css:805-824; group.tpl puts its avatar in the same row), so a
  trailing `<div class="shrink-0">` holds Run at the right of the title. Measured on the mock (2026-12-14): a
  bordered `card-actions` row under the SQL cost 57px a card (cards 180-223px at 1440 against 107px today); in the
  header, cards are 123-166px at 1440 and 174-206px at 390, the extra being the new description, chips and SQL lines
  themselves, with no horizontal overflow (scrollWidth 390). A long title (mock-list-longtitle-390, 2026-12-14) clamps
  to two lines beside Run (72×32px, above the 24px target size) with no overflow. Only when canRunQueries and HasText:
  - Run: plain `<a href="/query?id=N&amp;run=1">`, small primary (title.tpl classes at MRQL's small size
    `px-3 py-1.5 text-xs font-mono`, `focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600`),
    `min-w-[4.5rem] justify-center` so "Run" and "Run…" line up down the list. Text "Run" + aria-label "Run <name>"
    with no params; with params the text is `Run<span aria-hidden="true">…</span>` and the aria-label "Run <name>:
    enter parameters first", so the visible text that names it ("Run") is exactly the start of the accessible name
    (WCAG 2.5.3); a single-line comment says so.
- [x] Sidebar (list and timeline): label "Text" → "SQL" (field name unchanged).
- Tab cost: ONE extra stop per card (Run), accepted: it is the card's main action, and on a 20-card page that is 20
  stops next to the 20 title links already there.

```
┌──────────────────────────────────────────────────────────────────────────┐
│ Resources by owner                                              [Run…]   │
│ Updated: 2026-12-14 12:06   Created: 2026-12-14 12:06                    │
│ Parameterised: pass an ownerId                       (description)       │
│ (:ownerId) (:since)                                  (card-badge pills)  │
│ SELECT * FROM resources WHERE owner_id = :ownerId    (mono, clamped)     │
└──────────────────────────────────────────────────────────────────────────┘
```

## 3. Detail page (displayQuery.tpl + src/components/savedQueryRunner.js)
```
Query
Resources by owner ✎                                  [Edit] [Delete]   (unchanged)
(description, full column width on this page)         Updated / Created (sidebar, unchanged)
SQL                                          SQL copied  [Copy SQL]
┌──────────────────────────────────────────────────┐
│ SELECT * FROM resources WHERE owner_id = :ownerId│   (.query-code, light, no leading blank line)
└──────────────────────────────────────────────────┘
┌ run panel (bg-white border border-stone-200 rounded-md p-4) ┐
│ PARAMETERS                                                  │
│ ownerId                  since                              │
│ [______________]         [______________]                   │
│ Numbers, true/false and null are converted; write dates as  │
│ YYYY-MM-DD; wrap a value in double quotes to send as text.  │
│ [Run ⌘↵]   12 rows · 0.08 s   round trip · 14:03:22         │
└─────────────────────────────────────────────────────────────┘
(MRQL-style red alert, only on error)
(user Template output, when present)
Results · 12 rows                          CSV copied [Copy CSV] [Export CSV]
┌ .query-results (existing table, scrolls) ──────────────────────────────────┐
```
1 rem between blocks; 0.5 rem between results header and box. At 390px: one column, title buttons wrap (title.tpl
already flex-wraps), param grid one column, results toolbar wraps.

Markup:
- [x] Description: the shared partial wrapped in `<div class="query-description">`; page-scoped rules
  `.query-description .description { max-width: none; font-size: 1rem; line-height: 1.6 }` (+ first/last child margin
  0): prose's 65ch cap made the box narrower than the panels below, and `lg:prose-xl`'s ~20px made a one-line summary
  tower over the 13px SQL and form text. Checked 2026-12-14 on the running app: the description
  div today computes 20px / max-width 780px (classes `description … lg:prose-xl prose …`); with the wrapper and these
  rules injected it computes 16px / max-width none / line-height 25.6px, so the (0,2,0) selector beats the bound
  classes. Step 3a re-checks it in E2E; the `compact` flag to description.tpl stays only as the fallback. The partial is otherwise untouched.
- [x] `.query-code` (one consumer: index.css:1833 and displayQuery.tpl:54) restyled from the app's only dark code
  block to the light look of its other code blocks (createCategory.tpl:109 `bg-stone-50 border border-stone-200
  rounded`, createQuery.tpl:28): stone-50 bg, 1px stone-200 border, stone-800 text; same font, size, padding, wrapping.
- [x] SQL header (`flex items-center justify-between`): "SQL" label (text-xs font-mono uppercase text-stone-600)
  left; polite copy span + Copy SQL (small secondary, `type=button`, rendered `hidden` with `:hidden="false"` so it
  appears only once Alpine is alive) right. `<code x-ref="query" class="query-code">{{ query.Text }}</code>` with no
  whitespace around the value (the glitch: today's newline + indent inside a pre-wrap block).
- [x] Run panel, when canRunQueries && HasText: `<form class="query-run-form" method="get" action="/query"
  @submit.prevent="query()">` with a hidden `id` (a comment notes it shadows `form.id`), so a submit before Alpine
  loads is a plain GET that comes back with the values filled (it does not run; Enter then runs):
  - params (server-rendered): `<fieldset class="min-w-0" aria-describedby="query-run-help"><legend>Parameters</legend>`
    (legend text-xs font-mono uppercase stone-600; the hint tied to the group once), `grid gap-3 sm:grid-cols-2` of
    `<label for="query-param-input-INDEX">NAME</label>` + `<input id="query-param-input-INDEX" name="p.NAME" type="text"
    x-model="paramValues[INDEX]" value="URL VALUE" autocomplete="off" spellcheck="false" autocapitalize="none">` (ids by index, since names may hold `.` or non-ASCII; app text-input classes, full width; the provider reads `p.NAME`
    for each name; Pongo2 autoescapes). `<p id="query-run-help">`: "Numbers, true/false and null are converted; write
    dates as YYYY-MM-DD; wrap a value in double quotes to send it as text. Values are kept in the page address, so a
    bookmark reopens them." (checked against getJSONValue in
    freeFields.js; full rules in the docs). No fieldset for zero-param queries.
  - Run: `type=submit`, `id="query-run-button"`, title.tpl primary classes, accessible name exactly "Run",
    `aria-keyshortcuts="Control+Enter Meta+Enter"`, containing MRQL's own Run-button `<kbd … aria-hidden="true">` markup
    (mrql.tpl:376; line 385 is MRQL's other kbd) unchanged, so the hint looks and behaves exactly as on the MRQL page.
  - `<p class="query-status text-sm text-stone-700 font-mono" role="status">`, always in the DOM, "Not run yet." before
    the first run.
  - "Jump to results" (the app's own pattern, adminSettings.tpl:25 "Jump to first result"): a visible small link after
    the status, `<a href="#query-output" class="text-sm text-amber-800 underline font-mono …focus ring">`, shown with
    `x-show="!loading && columns && columns.length > 0"`; `@click.prevent="jumpToResults()"` focuses the results region
    (`.query-results` gets `id="query-output"`; it is already focusable via the bound `:tabindex` once columns exist), which
    scrolls it into view. So from an input after Enter: Tab (Run), Tab (Jump to results), Enter, and focus is on the
    table. The href avoids the substring `query-results`, so the one-open-tag guard below still holds; its text contains
    no "run", so ws11's single Run-button match is unaffected (it is a link anyway).
  - Blank Text → amber note "This query has no SQL yet. Use Edit to add it." Can't run (scoped principal or read-only
    refusal) → amber note with the reason and no form (the runner would refuse).
- [x] The results block keeps TODAY's structure (displayQuery.tpl:64-115): one `<template x-if="!loading">` that is
  remounted after every run and holds, in today's order, the Template's `result-container` (`x-if="!error && results &&
  results.length > 0"`), the `.query-results` box (same classes, `x-ref="output"`, same `:tabindex`/`:role`/`:aria-label`
  bindings ws11 pins) and the error. Only three things change inside it, and nothing about when it mounts:
  - The Run button leaves the block (it moves into the run form, so it keeps focus and can be aria-disabled). Its
    `x-effect="$refs.output.replaceChildren(resultTable)"` moves, expression unchanged, onto the block's NEW FIRST child,
    an empty `<span hidden x-effect="…"></span>` (no content, no role, not focusable), so the effect still runs first in the freshly mounted block, before the Template's x-if, exactly
    as it did from the button. Template code therefore sees the same `$refs.output`, `resultTable`, `results`,
    `queryParams` and `updated` at the same moments as today; nothing exists while loading that did not before.
  - Order inside the block: that span, the Template's `result-container` (as today, above the table), the Results
    header, `.query-results`, the zero-row line, the error. So the header and its Copy/Export buttons sit directly on
    the table they act on, matching the §3 diagram, and a Template stays above both as today.
  - Results header (class `query-toolbar`, `x-show="columns && columns.length > 0"`): MRQL's `<h2 class="text-base font-semibold font-mono text-stone-800">Results <span
    class="text-sm font-normal text-stone-600">· N rows</span></h2>` (MRQL uses stone-500; stone-600 here for contrast headroom on #fafaf9), Copy CSV and Export CSV with MRQL's export-button
    classes, `type=button`, polite copy span. Not a live region. While loading the whole block is unmounted as today,
    so no stale count can sit beside "Running…".
  - Error: today's `<template x-if="error">` stays where it is; its content becomes MRQL's alert (`rounded-md bg-red-50
    p-4`, same icon, role=alert, class `query-error`): `<p class="text-sm font-medium text-red-800">Query failed</p><p
    class="text-sm text-red-700 font-mono" x-text="error.message || 'unknown error'">` (the `text-red-700` class that
    ws3-error-surfaces selects stays). No heading. Remounted per run with the block, so a repeated error re-announces.
  - Zero rows: under `.query-results`, `<p class="text-sm text-stone-600 font-mono" x-show="columns && columns.length >
    0 && rows.length === 0">No rows returned.</p>`, so the empty state is visible where people look, not only in the
    status line.
  - The "Updated on <Date>" paragraph inside the block is removed (the status line replaces it; `updated` stays a Date).
- Loading: today's loading dots (`x-if="loading"`) stay, made aria-hidden and `motion-safe:animate-pulse` (today
  `animate-pulse`, displayQuery.tpl:120); the status line says "Running…".
- Heading outline (pinned by E2E): today's list with `<h2>Something went wrong.</h2>` removed and one `<h2>Results</h2>`
  after a successful run. The E2E reads every h1-h6 in document order before a run, after a success and after a
  failure, and compares with the expected lists.

`savedQueryRunner` (`Alpine.data` in main.js; imports getJSONValue from freeFields.js, renderResultSetTable from
tableMaker.js, errorMessageFromResponse from index.js as adminExport.js does):
- [x] Declared props (complete). DATA keys: today's names a Template may read (resultTable, error, updated, loading,
  results, columns, rows, queryParams) plus exactly two new ones, `paramValues` and `ui` (one object holding
  paramNames, canRun, queryId, queryName, status, copyStatus, copyTimer, csvStatus, csvTimer, autoRunDone, abort (the run's AbortController) and _root).
  METHODS: today's `query`, plus `init`, `onKeydown`, `copySql`, `copyCsv`, `exportCsv`, `jumpToResults`. The vitest guard asserts both
  sets exactly (data keys = non-function own keys after init, a success and a failure; methods = function-valued
  keys), so an accidental new key fails it. A Template with its own `x-data="{ status: 'mine', ui: 1, copySql: 'c' }"`
  keeps its own values (nested Alpine scopes shadow outer ones); an E2E pins that.
- [x] init(): `ui._root = this.$el`; read dataset (id, name, params JSON, can-run); `paramValues` = ARRAY aligned with
  paramNames (inputs bind by index, so `__proto__`/`constructor` never become object keys), each from its URL
  `p.NAME` or ''. An untouched input sends `""`, exactly as today (index.js:94). No `$refs` read in init.
  `queryParams` keeps today's shape AND values: today each input's `@input` stores `getJSONValue(value)` into
  `queryParams[name]` (displayQuery.tpl:61), with "" before any input; the runner does the same per index
  (`queryParams[name] = getJSONValue(paramValues[i])` on input and at run time), so a Template reading `queryParams`
  sees what it sees today.
- [x] Arrival (one-shot, `$nextTick`), only when the URL has `run=1` (the card link): every param has a `p.NAME` key
  (always true for a zero-param query) → run, focus Run if focus is still on body; otherwise focus the first input
  without a value and set the status to "Enter a value for NAME, then press Enter." (no run). At 390px `focus()`
  scrolls the target into view.
- [x] query(): return early if loading or !canRun. Clear error; loading; Run `aria-disabled="true"` (never
  `disabled`, which drops focus); status "Running… Press Escape to cancel."; a fresh AbortController per run, its
  signal passed to fetch. Params = `Object.fromEntries(paramNames.map((n, i) => [n,
  getJSONValue(paramValues[i])]))`; POST as today. Success: set columns, rows, results, window.results, updated with
  today's names and shapes; resultTable = renderResultSetTable(columns, rows) (all rows, as today); status text "N
  rows · X s" or "No rows returned · X s", plus " · K empty values" when K inputs were sent empty (an empty input
  sends "" as today; this says so, so a zero-row run with a forgotten value is explained) (X is the browser-measured round trip; if the new text equals the current
  text, the line is emptied and the text set again on the next animation frame, so an identical repeat run is still
  announced; a vitest with fake rAF covers both paths), followed by `<span aria-hidden="true"> round trip · HH:MM:SS</span>` for sighted users. Focus stays
  where it was; if the Results header is outside the viewport it is scrolled into view (`block: 'nearest'`, instant
  under prefers-reduced-motion) without moving focus. Failure: clear results/columns/rows/resultTable as today;
  error = {message} via errorMessageFromResponse or the network Error; status cleared (the alert speaks); focus stays.
  Then `history.replaceState` with id and `p.NAME=<raw>` for every param, keeping `location.hash` and dropping any
  `run=1`, so reload and Back restore the values and never re-run.
  Cancel: on an AbortError, loading false, no error, the previous results/columns/rows untouched (the block remounts
  with them), Run no longer aria-disabled, status "Run cancelled.", URL not rewritten, focus unchanged. The docs say
  cancelling stops the page waiting; the database may still finish the statement.
- [x] onKeydown (`@keydown.window`), only when !defaultPrevented and the target is `document.body` or inside
  `form.query-run-form`: (metaKey||ctrlKey) && key==='Enter' && !isComposing && canRun && !loading → preventDefault +
  query(); key==='Escape' && loading → preventDefault + abort. Anywhere else (Copy/Export buttons, the description
  editor, the Cmd+K dialog, any editor) neither key is touched, so Escape still closes those as today.
- [x] copySql() reads `$refs.query.textContent` at click time. buildCsv(columns, rows): RFC 4180, objects
  JSON.stringify'd, null → empty, header-only for zero rows, no BOM, no formula escaping (as MRQL's export). Export
  filename slug(name) or `query-<id>`, one Blob. Copy CSV via copyText. Feedback in the copy spans for 2 s.
- [x] `src/components/copyText.js`: navigator.clipboard when present, else hidden textarea + execCommand('copy');
  resolves true/false; never prompt(). Exported pure helpers: buildCsv, slugify.
- No new routes: no authz_policy.go, MCP or OpenAPI change.

## 4. Server
- [x] `CanRunSavedSQL() bool` and `SavedSQLUnavailableReason() string` on MahresourcesContext (readOnlyDB != nil &&
  !isScopedPrincipal() && savedSQLRefusal()==nil; reason "no read-only connection is configured" (as
  ReadOnlyDBProblem words it), ErrSavedSQLScoped, or the refusal; a Go unit test covers the nil-handle case), added to QueryPageContext (its only implementer is MahresourcesContext, context_interfaces.go:48; no test fakes
  implement it, checked by grep). Providers
  expose `canRunQueries` (list, detail) and the reason (detail). Cost: the refusal reuses the role verdict cached for
  savedSQLRoleCheckTTL (saved_sql_role_check.go:39-50), which the list provider already consults through
  `ReadOnlyDBProblem()` (query_template_context.go:55), so no new DB work.
- [x] Detail provider exposes `paramValues` (the request's `p.NAME` for each name) for the inputs' `value`.

## 5. CSS (public/index.css, next to the query rules)
`.query-code` light restyle; `.query-card-sql` clamp (+ `--short`) and `margin-top: 0.5rem` (today `margin: 0`), so
the mono, stone-600 SQL preview sits clearly apart from the sans, stone-700 description above it (checked in the step-2
screenshot gate); `.query-card-params .card-badge:hover`; the
`.query-description .description` rules; `#query-run-button[aria-disabled=true]` (opacity + cursor only; focus ring
untouched per forced_colors_focus_test). Everything else inline Tailwind as on the MRQL page. Pongo2 comments
single-line; no class-like tokens in prose; css-scan-test.sh passes.

## 6. Tests
- [x] Go `models/query_parameters_test.go` + the runner proofs (§1).
- [x] Go `server/api_tests/queries_page_ux_test.go`:
  - list: chips, "+N more", description (and a description-only blank-Text row: description, no chips, no preview, no
    actions), Run link href + aria-label ("Run…" with params), `:id::int` row: chip `:id` only and a Run link; blank
    Text → no actions; no Edit inside cards; the card wrapper carries a bare `x-data` and no `entity` JSON; sidebar "SQL" on list and timeline;
    `<pre>` text equals Text for `'`, `"`, `<`, `&`, newline; scoped principal (scopedUserBearer) → no Run.
  - detail: form, fieldset, label/for pairs, `name="p.NAME"`, input `value` from `?p.NAME=` (autoescaped, a `"><b>`
    value stays text), hidden id, `data-query-params` round-trip, `query-description` wrapper, exactly one open
    tag of ANY kind containing the substring `query-results` (ws11's `findOpenTag` scans `div`s; the stricter test
    also stops a future id or class like `query-results-x` from slipping in), `:id::int` renders one input named `p.id`, scoped principal → amber note and no form, and the whitespace pin: the `<code x-ref="query"
    class="query-code">` inner HTML, unescaped, equals Text exactly (a Text with its own leading spaces and newlines).
  - `.json` variants keep every existing key; `/queries.body` contains the card markup; `/query.body?id=N` the runner.
- [x] Update ws3_error_messages_test TestQueryRunner_ReadsTheErrorMessageNotTheBody in place (finding 100): the page
  wires `x-data="savedQueryRunner"`; `os.ReadFile("../../src/components/savedQueryRunner.js")` uses
  errorMessageFromResponse and has no `x.text()`.
- [x] vitest `src/components/savedQueryRunner.test.ts` (vi.stubGlobal, vi.mock('../tableMaker.js')): buildCsv cases,
  slugify fallback, non-OK response → `error = {message}`, an untouched input sends `""`, the `parseQueryParams`
  comparison table (§1), arrival (run=1 with all keys → query() called once; with a missing key → no call,
  status prompt names the first missing input, focus target is that input), `queryParams` holds `getJSONValue` of
  each input as today (`"5"` → 5, untouched → ""), declared-props guard (the exact data-key and method sets of §3, checked after init, a success and a failure).
- [x] E2E `e2e/tests/queries-page-ux.spec.ts` (every test below is must-have unless marked droppable):
  - list: chips, description, Run / Run… names start with "Run" (`getByRole('link', { name: /^Run/ })` count),
    Tab-stop sequence on a 3-card page: each card contributes exactly its title link then its Run link (a
    blank-Text card only its title link),
    the timeline preview with a bar selected shows the same cards; descriptions
    setting off hides the description wrapper.
  - card Run on a zero-param query → it runs on arrival, focus on Run, status `/^\d+ rows? · [\d.]+ s/`; card Run on
    a param query → first input focused, the prompt, no request.
  - keyboard-only run (Tab, type, Enter), focus stays in the input; button run keeps focus on Run; Ctrl+Enter and
    Meta+Enter → exactly one request each from an input, from Run and from body; NO request from Ctrl+Enter on Copy
    SQL / Copy CSV / Export CSV, in the open description editor or in the Cmd+K dialog.
  - focus identity: `document.activeElement` is the same element before and after a run from an input (Enter), from
    Run (click and Enter) and from Ctrl+Enter, for success and error.
  - slow route (held on a `page.route` promise the test releases) → Run aria-disabled, "Running… Press Escape to
    cancel.", old error hidden, Enter during the run sends nothing; exactly one button matches /Run/; zero-row status.
  - Escape during a held run (focus in an input, then on Run) → status "Run cancelled.", Run not aria-disabled, focus
    unchanged, previous results still shown, URL unchanged; a following Enter runs normally. Escape in the open Cmd+K
    dialog during a held run closes the dialog and does not cancel.
  - Jump to results: hidden before a run and while loading, shown after a run with rows; activating it focuses
    `#query-output`.
  - heading outline before a run, after a success, after a failure.
  - Export CSV content via the download event (quotes, commas, newlines, null, JSON cells, header-only for zero rows).
  - empty values: running with one input empty shows "· 1 empty value" in the status and sends `""` for it.
  - URL: after a run the URL has every `p.NAME` and no `run=1`; reload prefills the inputs and sends no request;
    arriving with `run=1` and running leaves no `run=1`; params named `constructor`, `__proto__`, `hint`.
  - description on the detail page: computed `font-size` 16px and `max-width` none on `.query-description
    .description` (pins the override against `prose lg:prose-xl`); a note's description is unchanged (still prose-xl).
  - whitespace: `$refs.query.textContent === Text` and the first rendered line box of the SQL block starts at its top
    padding.
  - Effect order: a Template with its own `x-effect` that writes `$refs.output.querySelector('table')?.rows.length`
    into its own element shows the SECOND run's row count after two runs with different counts (the moved
    `replaceChildren` effect still runs before the Template's).
  - Template scope: a Template declaring `x-data="{ status: 'mine', ui: 1, copySql: 'c' }"` renders 'mine', 1 and 'c' after a run.
  - Templates (written first in 3c, green on today's page before the move): a `<script>` Template re-renders on two
    consecutive runs; a Template using `results`, `$refs.output.querySelector('table')`, `resultTable`, `queryParams`
    and `updated` shows the SECOND run's data; `.query-results` holds exactly one table after each run.
  - `:id::int` (SQLite and PG): one input labelled `id` (no phantom `i`), and running shows the
    runner's error in the alert, as today.
  - 390px: no page-level horizontal overflow (2- and 6-param queries, a 300-character unbroken literal on a card, a
    long card title), title buttons wrap.
  - axe (helper, no exclusions) on /queries, the timeline with a bar selected, /query?id=N after results, the error
    state, the zero-param query, the can't-run note, the zero-row state, and the busy state (route held: loading dots +
    aria-disabled Run + "Running…"). New
    text/background pairs, computed from Tailwind's palette before building and re-checked by axe: amber-800 #92400e
    on amber-50 #fffbeb ≈ 6.8:1 and on white ≈ 7.1:1; stone-600 #57534e for the xs "SQL" and "PARAMETERS"
    labels ≈ 7.3:1 on the page's #fafaf9 and 7.6:1 on white (stone-500 would be only 4.6:1 on #fafaf9); stone-800 #292524 on stone-50
    #fafaf9 ≈ 14:1; chip #44403c on #e7e5e4 ≈ 8.2:1; red-700 on red-50 as on the MRQL page.
  - Tests with a fixed alternative (never dropped: if the first form flakes after one fix attempt, the stated
    alternative replaces it in the same spec and the PR names the swap): Copy SQL / Copy CSV clipboard read-back
    (grant `clipboard-read`/`clipboard-write`) → a `navigator.clipboard.writeText` stub installed with
    `page.addInitScript` that records the text; the JavaScript-disabled submit → the Go test that each input's `value`
    comes from `?p.NAME=`; a repeated error remounting the alert → a vitest that `error` goes null then set; the 390px
    "Results header in the viewport after the 6-param run" → the same check at 1440 with a page tall enough to scroll.
  - Robustness: no sleeps; every wait is on a DOM state (status text, aria-disabled) or a held route.
- PG: the E2E PG run (`test:with-server:postgres`) runs the whole new spec, as it does every spec; the cases that
  depend on PG syntax (`:id::int`, `x::int`, the CAST query) are written to run on both, and the Go runner proofs
  run on both through ws11_query_run_pg_test.go.
- [x] Update: a11y 08 selector → `form.query-run-form input`, asserting each input via `page.getByLabel(NAME, {
  exact: true })`; QueryPage.runQuery → `getByRole('button', { name: 'Run', exact: true })`, then wait for the status
  to leave "Running…"; template-a11y-heading-levels comment.
- [x] Tab stops: the ws11 80-stop bound is never edited. The new spec records the accessible names of every Tab stop
  from the h1 to `.query-results` and asserts the SEQUENCE: (title chrome as today) → Copy SQL → [each parameter
  input] → Run → Jump to results → Copy CSV → Export CSV → results region (5 today, 9 with no params); before a run
  only up to Run. A keyboard E2E: type a value, Enter, Tab, Tab, Enter → `document.activeElement` is `#query-output`.
- [x] internal/arch guards re-run: TestNoWhiteTextOnALowContrastBackground, TestSoleActionControlsAreNotHoverOnly,
  TestNoTemplateRendersATypesJSONFieldBare, TestNoMultiLinePongoComment, TestListTemplatesHaveAnEmptyBranch,
  forced_colors_focus_test, TestNoNativeConfirm.
- [x] Finish: full Go (SQLite + Postgres), `npm run build`, full E2E + CLI E2E + a11y (SQLite and Postgres), vitest,
  css-scan-test.sh; compare with the baseline.

## 7. Docs
- [x] createQuery.tpl SQL reference, inside the existing `dbType == "POSTGRES"` branch: replace "PostgreSQL type casts
  (::) work normally" with: `x::int` works, but a parameter directly followed by a cast (`:id::int`) cannot run;
  write CAST(:id AS int). (Today's behaviour, proven by the runner test; unchanged by this PR.)
- [x] createQuery.tpl Template reference: condition `!loading && !error && results.length > 0`; Template renders above
  the results table; `$refs.output` stable across runs; parameter names available as `ui.paramNames`.
- [x] docs-site/docs/features/saved-queries.md: cards (chips, Run / Run…), keyboard (Enter,
  Ctrl/⌘+Enter, Escape to cancel (the page stops waiting; the database may still finish), Jump to results; the keys work from the page body and the run form only, not from the results toolbar or editors), `p.NAME` URL values (they appear in URLs, history and logs; reload never re-runs; a `run=1` link runs
  on open), value conversion rules (getJSONValue's exact rules, YYYY-MM-DD advice), every single `:` (in literals and
  comments too) starts a parameter, so pass text containing a colon as a parameter value,  the `:param::type` limitation, row count with round-trip time,
  Copy/Export CSV format (no BOM, no formula escaping), the note for accounts that can't run saved SQL. Docs-quality
  rules (no filler, no em dashes), checked by a separate agent against the code.

## 8. Screenshots (outside the diff)
Mocks rendered in the live app with real CSS (kept outside the repo): mock-list-1440/390, mock-list-longtitle-390,
mock-detail-1440/390, mock-detail-zero-1440, mock-detail-error-1440, mock-detail-cantrun-1440 (the no-read-only-
connection note, no form), mock-detail-six-390. All re-rendered for v50 with the planned hint text. Known mock
artefacts: mock chips/buttons use stand-in classes close to the real ones, and the kbd hint is simplified. After the
build, real screenshots replace all of them (list 1440/390, timeline preview, detail 1440/390 before run / results /
zero rows / error / can't run, the six-param query at 390), side by side with the before shots. One
design iteration is budgeted.

## Build order (TDD; one commit per step, each green; `npm run build` before every E2E run)
1. Server: HasText, ScanQueryParameters (names only) + table test + the bind-succeeds runner proofs,
   CanRunSavedSQL/reason + providers, Go page tests first.
2. List card + CSS, list E2E first. GATE (pass/fail, blocks step 3): real-build list screenshots at 1440/390 and the
   timeline preview show the planned structure, no horizontal overflow, Run/Run… aligned at the right of each title, and card heights within 10px of the mock's measurements above; axe on /queries and the
   timeline preview passes.
3. Detail page, four commits so it can be bisected and reverted in parts:
   3a markup on the existing inline runner: description wrapper (override check first), light SQL block + whitespace
   fix, labelled form wired to the inline code, alert without a heading, status line, zero-row line.
   3b pure helpers first: `copyText.js`, `buildCsv`/`slugify` + their vitest (no page change).
   3c move the runner object, unchanged in behaviour, from the inline `x-data` literal to `Alpine.data('savedQueryRunner')`,
   with the results block kept as today (above). First in 3c, written before the move and green on today's page: the
   Template-compat E2E (two consecutive runs; a Template reading `results`, `$refs.output.querySelector('table')`,
   `resultTable`, `queryParams` and `updated` sees the SECOND run's data; a `<script>` Template re-runs); it must stay
   green after the move. Then ws3/a11y-08/QueryPage/heading updates.
   3d features on that runner: Results header, Copy SQL, Copy CSV, Export CSV, Ctrl+Enter, Escape cancel, Jump to
   results.
   Fallback if 3c breaks Template compatibility and one fix attempt fails: revert 3c only and put 3d's methods into the
   inline `x-data` object instead (the same object literal Alpine.data would return, calling copyText/buildCsv/getJSONValue/renderResultSetTable
   through `window`, as main.js already exposes parseQueryParams, so every 3d feature still ships;
   only the declared-props vitest is lost, replaced by an E2E that the runner's own keys are exactly the planned set).
   GATE (pass/fail, blocks step 4): real-build detail screenshots at 1440/390 (results,
   zero rows, error, can't-run, six params, and the Run button with the non-Mac "Ctrl ↵" kbd at 390); no overflow; no blank first SQL line; axe on each state.
4. URL values + arrival, E2E first.
5. Docs + plan file + index, then the full suite (SQLite + PG).
Size budget: these five steps are the whole PR (about 15 template/CSS/JS/Go files plus tests); steps 1-3 alone are a
shippable PR if step 4 has to be dropped. PR-wide cut line: any step that still fails after one fix attempt is dropped (or reverted to its last green
commit) and named in the PR as not delivered; nothing is added to the scope while building, and new ideas go to
the follow-up list.
After every commit from step 2 on: `npm run build`, then the guarding E2E subset (ws3-error-surfaces,
ws11-mrql-and-query-surfaces, a11y 08, template-error-handling, query-clear-template, entities/query) on SQLite.

## Notes kept
The Finding 24 / 82 / 100 / 147 / 148 comments move with the markup they explain, reworded only where the code
changed.

## PR call-outs
Visible design changes first: the detail page's SQL block goes from the app's only dark code block to the light style
of its other code blocks, and the description box on this page spans the column at body size. Parameter names now
come from the server (today's rule, minus the phantom `i` on `:id::int`, with dotted names as the runner reads them).
SQL the runner can never bind (`:id::int`, 'Re: x') behaves as today: Run is offered and the runner's error shows,
now in the alert; a warning for it is a follow-up. RunReadOnlyQuery is unchanged. The "Updated on <date>" line is replaced by the status line.
The results block (Template, table, error) keeps today's mount timing; only the Run button moved out of it. After a run the URL holds the parameter values
but not `run=1`, so reload and Back never re-run a query. CSV has no formula escaping (raw data, as in the MRQL
export). A `run=1` link runs the saved query on page load; the runner only executes saved read-only SQL for roles
allowed to run it (unchanged gate), so a crafted link can run nothing the visitor could not run by pressing Run.
Accepted trade-off: a link from another site can make a signed-in visitor's browser run a saved read-only query
(as a GET bookmark would); it changes no data, and its cost is that of one Run click.
Keyboard path to results: the status line announces the count, the Results header scrolls into view, and Tab from
Run reaches "Jump to results" (Enter focuses the table). Escape cancels a run; the database may still finish it. Follow-ups: see Scope "Out".

## Review
All five build steps shipped; nothing was cut. Checks on the step-5 commit:
- Go SQLite (`make test-go-sharded`): all packages pass. A plain `go test ./...` on a loaded machine hit the 10-minute
  package timeout in application_context and server/api_tests; the sharded run, which CI uses, does not.
- Go Postgres (mrql, server/api_tests, application_context, models): all pass.
- vitest: 2935 passed. `npm run build`: ok. css-scan-test.sh: all checks passed.
- E2E SQLite (browser, CLI, auth, cli-doctest): 3480 passed, 5 skipped, 0 failed.
- E2E Postgres: 3481 passed, 4 skipped, 0 failed.
- The ws11 finding-24 test failed once under load in a subset run (it waits a fixed 200 ms for an arrow-key scroll);
  10 of 10 isolated runs and both full runs passed.
- Docs checked against the code by a separate agent; its five corrections are applied.
