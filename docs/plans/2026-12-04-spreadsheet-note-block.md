# Spreadsheet block

Implements `docs/adr/0013-spreadsheet-block-content-is-the-y11n-workbook.md`, from the design session of 2026-12-04. Anchors were checked against `master` `7f35afa0` and y11n-spreadsheet `0a11dd5` (2.1.0). Read ADR 0013 first, then ADR 0012, whose adoption rules (exact pin, own lazy chunk, upstream first, split tests) apply here too.

**Prerequisite:** `y11n-spreadsheet@2.2.0` on npm, with the upstream changes in Work 0. Before that release is published, this branch's adoption gate (Work 3 to Work 5) runs against the release candidate, installed from its packed tarball (`npm install /path/to/y11n-spreadsheet-2.2.0.tgz`). After publication the branch pins the published `2.2.0` and reruns the gate. A published version cannot be repaired: if the published artifact fails, work stops and the user approves a new exact pin.

Branch: `feat/spreadsheet-block`. ADR 0013 and the three `GLOSSARY.md` terms (Table block, Spreadsheet block, Sheet) are uncommitted on `master` and land with this branch's first commit.

## Settled decisions

These come from the design session (Q1 to Q25) and ADR 0013:

- **What it is.** A new built-in block type `spreadsheet`, a sibling of `table`. It holds one workbook of one or more Sheets, with formulas. It belongs to its Note alone: no entity reads, no write-back, no custom or mahresources-specific functions, no `collaborative` mode. No conversion to or from `table`.
- **Storage.** Content is the `y11n-workbook` v1 JSON exactly as `getWorkbook()` returns it. State is `{}`. Sort, filter, column widths, frozen panes and conditional formats live in content.
- **Validation.** The Go validator checks the envelope, the structure of each sheet and cell, and a 1 MiB cap (D5). Unknown keys are allowed and stored, and the docs say that the browser editor keeps only the fields y11n knows, so the next browser save drops the rest (Q23).
- **Not searchable.** Cell text stays out of search and MRQL, like every non-text block.
- **Concurrency.** Last write wins on the whole workbook, like every block.
- **Rendering.** View mode is the live component with `read-only`. Edit mode adds editing and `<y11n-toolbar>`. Multiple sheets with sheet tabs are on. A workbook the component cannot load shows the reason and is never saved over.
- **View-mode changes are temporary (Q22).** Filters and column widths changed in view mode are never saved. Entering edit mode reloads the stored workbook if any such change happened, so nothing rides along with the next edit.
- **Saving.** The component's change events feed a 500 ms debounced save. Events with `source: 'programmatic'` are ignored. (The session chose `blockEditor`'s shared queue; round 13 replaced it with a save controller the block owns, D4.)
- **New block.** One Sheet named "Sheet1", 20 rows by 8 columns. The block's height grows with its rows up to about 15, then the grid scrolls inside it. Columns keep y11n's 100px default, and the block scrolls sideways when the note is narrower (Q24).
- **Theme.** Light only. Only the accent variables are mapped to the app's amber in `public/index.css`; the other `--ls-*` tokens keep y11n's defaults.
- **Share pages.** A shared note renders a read-only live grid from the same lazy chunk. Share-side writes stay limited to `todos`. Without JavaScript the block says "This spreadsheet needs JavaScript."
- **Keyboard (Q21).** There is no keyboard trap to fix. Outside an edit, the grid does not handle Tab (`y11n-spreadsheet.ts:8863-8864`), so focus moves on through the block's own Tab stops (formula bar, grid, sheet tabs) and out. While a cell is being edited, Tab commits and moves one cell right (`_handleEditorKeydown`, `:9558-9569`); the next Tab leaves. Upstream only corrects the README keyboard table, which says "Tab: move right" without the "while editing" qualifier.
- **Bounded compute (Q25).** Upstream wires the engine's deadline into the component, so a load or recalculation that runs over its budget ends with an error value in the cells it did not finish, instead of freezing the tab.
- **Defaults assumed in the session.** The type is labelled "Spreadsheet", offered on every Note Type, and the component runs with `locale="en-US"`.

## Decisions made in this plan (open to review)

### D1. y11n ships a standalone entry that bundles lit

`y11n-spreadsheet`'s `dist/index.js` imports `lit` as bare specifiers (y11n `vite.config.ts:9-23`, `external: /^lit/`). mahresources' main bundle already contains lit (`src/main.js:143` imports `./webcomponents/meta-shortcode.ts`, `:150` imports `./schema-editor/schema-editor.ts`, both Lit). If the lazy chunk imported lit too, Rolldown would make it `import "../main.js"`, a different URL from the page's `main.js?v=` (`templates/layouts/base.tpl`, `templates/shared/base.tpl:31`), so the browser would evaluate main a second time and throw on the first `customElements.define`. This already happened once (2026-11-01, 87 E2E failures).

Three ways out were considered:

- **Upstream standalone entry (chosen).** y11n 2.2.0 adds `y11n-spreadsheet/standalone`, produced by a **separate single-entry build** with lit bundled, so it shares no chunk with `index.js` or `engine.js`. The lazy chunk then contains only `node_modules/y11n-spreadsheet/` modules and imports nothing, and the existing `checkImageCompareChunk` isolation rules apply (`vite.config.mjs:13-39`). One rule cannot: the guard errors when the `escape-trailing-template-tab` rewrite (`:41-48`) would change the chunk (`:24`), and bundled lit contains exactly the literal that rewrite exists for (pi built a lit-bundled entry from y11n `0a11dd5` through the production Vite config and the guard rejected it). For the spreadsheet chunk the guard therefore allows that rewrite, which keeps the template's cooked value; every other isolation check stays, and the image-compare chunk keeps the strict rule. Cost: a second copy of lit (about 15 KB gzipped), loaded only with a spreadsheet.
- **A shared `lit` manual chunk in mahresources.** One copy of lit, but it changes how every page loads `main.js` and loosens the "chunk imports nothing" guard. Rejected.
- **Vendor the built file.** Rejected for the same reason ADR 0012 rejected it.

The decision is proven in the browser, not by grep: the E2E in Work 5 asserts that an unrelated page requests no spreadsheet chunk, a note or share page with two spreadsheet blocks requests it once, and `main.js` executes once (a counter the entry increments).

### D2. Registration is verified, and a conflict is a load failure

The package registers six elements with Lit's `@customElement` (y11n `src/index.ts:3-13`: `y11n-spreadsheet`, `y11n-formula-bar`, `y11n-toolbar`, `y11n-conditional-format-dialog`, `y11n-name-manager`, `y11n-sheet-tabs`), which throws if a plugin registered a tag first. The loader treats a rejected import as a load failure, and after a successful import checks that each of the six `customElements.get(tag)` results is the package's exported class. On any mismatch no element is created, the block shows "The spreadsheet could not load.", and a `console.error` names the conflicting tag. This mirrors `src/components/imageCompareLoader.js`.

### D3. One loader module, two mounts

`src/components/spreadsheetLoader.js` lives in the main bundle and imports nothing from it except what is passed in. It exports:

- `loadSpreadsheetModule(importer = () => import('y11n-spreadsheet/standalone'))`: imports once, verifies registration (D2), resolves to the module or rejects.
- `scheduleMount(fn)`: runs mounts one per browser task (a `setTimeout(0)` between them), so several grids waiting on the same import never call the synchronous `loadWorkbook` back to back without letting input through (y11n `y11n-spreadsheet.ts:1782-1789`, `:1856-1869`). Both mount paths use it.
- `mountSharedSpreadsheets(doc = document, importer)`: for share pages (D7).

The note-page block is an Alpine component, `blockSpreadsheet` in `src/components/blocks/blockSpreadsheet.js`, exported from `blocks/index.js` and registered in `src/main.js` next to `blockTable` (`:247`). Its signature follows `blockTable(block, saveContentFn, saveStateFn, getEditMode, saveContentDebouncedFn)` (`templates/partials/blockEditor.tpl:335`).

### D4. The block owns its saving

Rounds 6 to 12 of the plan review all found gaps in one place: Done working through `blockEditor`'s shared save queue (superseded contents, the generic `_failedSaves` retry, the `pagehide` keepalive, blocks added mid-sweep). Each fix added a rule and each round found the next gap. So the design was rebuilt (round 13): a spreadsheet block never touches the shared queue. It has one small save controller of its own, and Done waits for each grid's controller.

**Mounting.** The block list is keyed by id (`blockEditor.tpl:31`), and the spreadsheet branch is `<template x-if="block.type === 'spreadsheet'">`, so the component lives as long as the block and survives edit-mode changes. Optimistic writes and list reloads replace the block object (`blockEditor.js:335-339`, `:642-652`, `:716-720`), so the component reads `block.content` once, at mount, and never again. `init()`:

1. Register the leave-edit hook (below).
2. Await `loadSpreadsheetModule`, then `scheduleMount`.
3. If `destroy()` ran meanwhile, stop.
4. Create `<y11n-spreadsheet>` with DOM setters (`locale` `en-US`, `calcBudget` 1000, `readOnly` from the mode, an accessible name), `loadWorkbook(content)`, attach the change listeners. The share page (D7) mounts with the same settings.

The grid is the source of truth while it is mounted. A replacement from another tab is not picked up until the page reloads (last write wins, as settled).

**What counts as an edit.** The block listens to two events. `operation` fires for every change to what `getWorkbook()` stores, from every path (edits, paste, fill, AutoSum, list conversion, formats, structure, sort, widths, frozen panes, conditional formats, sheets, names, undo and redo), except loads, filters, protection, local sheets and remote changes (y11n `CLAUDE.md`, "Emitting operations"; README:854-858); `filter-change` covers filters. Protection is stored too, but only y11n's programmatic API changes it (`setSheetProtection`, `setCellsUnlocked`, `structureProtected`), which this block never calls, and `protection-change` carries no `source`, so the block does not listen to it. This replaces a list of twelve specific events, which had already missed AutoSum (it emits neither `cell-change` nor `data-change`, `y11n-spreadsheet.ts:9372-9376`, but does emit `operation` through `_finalizeBatch`). An event whose source is `programmatic` or `remote` is ignored (`transaction.source` for `operation`, `detail.source` for `filter-change`). Any other event is an edit when the grid is not `read-only` at that moment, and then increments `editRevision`; while the grid is `read-only` it sets `viewChanged` instead (Q22).

**The save controller.** State: `editRevision`, `savedRevision`, `savedContent` (the workbook last confirmed by the server, initially the mounted content), one timer, at most one request in flight. The block is dirty while `editRevision > savedRevision`.

- An edit (re)starts a 500 ms timer. When it fires, the controller runs one **save** if the block is dirty and no save is running (a timer that finds the block clean does nothing, so a timer left over from before Done can never send a view-mode change). A save takes the controller's single save slot synchronously, before its first `await`, and holds it until its request settles, so two saves never overlap even while one waits in `settle()`. It then runs `await grid.settle()`, reads `r = editRevision`, takes `grid.getWorkbook()` and checks it with the pinned package's `parseWorkbook`. If the snapshot serializes to the same JSON as `savedContent`, nothing is sent and `savedRevision = r` (a user event that changes no stored field, such as reapplying a filter whose criteria are unchanged, `y11n-spreadsheet.ts:7321-7329`, must not overwrite another tab's newer save). Otherwise it sends `PUT /v1/note/block` with the snapshot. On success, `savedRevision = r` and `savedContent` is the snapshot; if the block is still dirty, the timer restarts. On failure, nothing changes except that the block shows the error, so the block stays dirty and the next edit or Done tries again with a fresh snapshot.
- `settle()` (Work 0) resolves once no clipboard read or write, paste batch or recalculation is pending, so a progressive paste written frame by frame (`y11n-spreadsheet.ts:10079-10103`) is never saved half done.
- A snapshot `parseWorkbook` rejects is not sent: the block shows the parser's message and stays dirty. A browser edit can never store a workbook that will not load again.
- `flush()`: clear the timer, wait for the save running, then run saves until the block is clean. It resolves when clean and rejects with the error of the first save that fails or is rejected by the parser.
- `visibilitychange` to hidden fires a pending timer at once, as `blockEditor` does for its own saves (`blockEditor.js:165-175`).
- `pagehide`: if the block is dirty, no save is running (an older snapshot landing after a newer one would undo it) and the grid is not `busy` (Work 0: a clipboard operation or a progressive paste is pending, so the live data may hold half a paste), the controller sends the current snapshot as a save with `keepalive: true`, when it passes the parser and its body is under 60 KiB (the browser's keepalive quota is 64 KiB for the whole page). It is an ordinary save in every other way: it is the request in flight, so a page restored from the back/forward cache sends nothing until it settles, and its outcome updates `savedRevision` like any other. So an edit can be lost on fast navigation when it is under 500 ms old and the workbook is over 60 KiB or pasting, and also when a save was still running at `pagehide` (a second, unordered request could land before the first and be overwritten by it); the docs do not promise more.
- `destroy()` (the block was deleted, or the note left): clears the timer and removes the `pagehide` listener. A request in flight completes.
- Errors show inside the block (`role="alert"`), not in `blockEditor`'s shared `error`. The 1 MiB rejection's message names the limit.

**Done.** `blockEditor` gains `registerLeaveEditHook(blockId, fn)`, which returns an unregister function. `toggleEditMode()`, when leaving:

1. Sets `_leavingEditMode` before its first `await` (it already does, `blockEditor.js:355-356`). Every spreadsheet wrapper binds `:inert="_leavingEditMode"`, so no grid on the page takes new input while Done runs, including one that mounts during it. `inert` is reset in the existing `finally`, so every grid is unlocked when Done fails.
2. Calls every registered hook, collecting the promises into one `Promise.allSettled`, **before** its first `await`. Each hook's synchronous part runs then; its asynchronous part runs alongside the existing flush.
3. Runs the existing flush and wait (`:357-379`), but records its failure instead of returning.
4. Always awaits the hooks, whether or not the flush failed, so `_leavingEditMode` (and with it every grid's `inert`) is reset only once no hook is still settling or saving. Otherwise a failed text-block save would unlock a grid while its clipboard read was still pending.
5. If the flush failed or any hook rejected, it stays in edit mode, sets the shared error to "Some changes could not be saved. Try again." when no other error is showing (a spreadsheet block shows its own reason), and returns. Otherwise it sets `editMode = false` as today.

The spreadsheet's hook, when its grid is mounted (it resolves at once otherwise):

- synchronously: `grid.commitEdit()` (Work 0), then `grid.cancelGestures()` (Work 0);
- then `await grid.settle()`, `grid.commitEdit()` again (an edit open while a paste was still being applied stays open, because y11n refuses writes until the paste is done), and `await controller.flush()`.

Why each step:

- The Done button sits outside the grid (`blockEditor.tpl:7-12`), so its click blurs the grid first, and a blurred editor commits a valid value and discards a rejected one (y11n README:927). But y11n skips that blur commit while a reference is being picked by pointer or from the sheet tabs (`y11n-spreadsheet.ts:10572-10578`). `commitEdit()` ends reference picking and commits an open draft with blur semantics, so setting `read-only` later (which discards an open editor, `:915-920`) finds none.
- A column-resize, fill, selection or tab drag that started before Done commits through a document-level `pointerup` (`:7957-7971`, `:10264-10272`) that `inert` does not stop. `cancelGestures()` ends it as Escape would.
- `inert` stops new input during the wait. Without it, filters, freezes and resizes still work in `read-only` (`:6843-6885`, `:8936-8941`, `:7741-7777`), and typing would keep changing a grid Done is saving.
- Between the last `await` and `editMode = false` only microtasks run, and Alpine applies the `read-only` binding in a microtask too, so no input lands between "saved" and "read-only".
- A block added while Done runs has its default content, which its create request stored, so it has nothing to save; it mounts `inert` and becomes read-only with the rest.
- Done after a successful autosave with no edit since sends nothing, because the block is clean. So it cannot overwrite another tab's intervening save.

**Entering edit mode.** The component watches `getEditMode()`. On `true`: `grid.cancelGestures()` (a column resize started in view mode, which y11n allows in `read-only`, `:7740-7743`, would otherwise commit after edit mode began); then, if `viewChanged`, `loadWorkbook(savedContent)` and clear the flag; then remove `read-only` and create `<y11n-toolbar>` with its `target` set to the grid. On `false`: set `read-only` and remove the toolbar. A view-mode change is never saved, because the controller only counts edits made while the grid is not `read-only`, and entering edit mode reloads what was last saved.

**Loading failures.** If `loadWorkbook` throws (`WorkbookError`), the block shows the error's message, no grid and no controller are created, and the hook resolves at once, so nothing is ever saved from that block until the page reloads.

### D5. Go validator shape

`models/block_types/spreadsheet.go`, registered in `init()` like `table.go`. It reads the workbook, each sheet and each cell as `map[string]json.RawMessage` and takes the checked fields by **exact** key, the way y11n's JavaScript reads them. Decoding into structs would not do: `encoding/json` matches struct fields case-insensitively (and with Unicode folding), so `{"local": true, "Local": false}` would pass as not local while y11n reads `local` (`src/engine/workbook.ts:430-432`). Keys other than the checked ones pass untouched. Rules:

- `format == "y11n-workbook"`, `version == 1`.
- 1 to 64 sheets. `id` a non-empty string, unique. `name` non-empty, unique without regard to case, and passing y11n's sheet-name rules (y11n `src/utils/sheet-names.ts:21-39`, ported with a test table copied from y11n's own).
- `rows` 1 to 1,048,576, `cols` 1 to 16,384 (the component's maxima).
- Cell keys `"r:c"`, non-negative integers inside `rows` and `cols`. `getWorkbook()` always emits a size that covers its cells (y11n grows the sheet on load, `src/engine/workbook.ts:298-315`), so this is stricter than y11n's parser without rejecting anything it emits.
- Every cell has `rawValue`, present and a string (`""` for a format-only cell, `src/grid/workbook-codec.ts:28-41`). It is decoded into a `*string` and a nil result rejected, because `encoding/json` decodes `null` into a plain `string` without error, while y11n rejects it (`src/engine/workbook.ts:298-304`).
- `local: true` sheets are rejected. Local sheets belong to y11n's collaboration model, whose cells the host supplies at load time (`sheetCells`, y11n README:245, :672), and this block uses neither.
- Size: at most 1 MiB measured on the content's **compact encoding without HTML escaping**. Export decodes content into a map and import re-marshals it (`groupio/export_context.go:1670-1675`, `groupio/apply_import.go:2784-2798`), and Go's default escaping turns `<` into six bytes, so measuring raw request bytes would let a workbook pass on save and fail on import.

`DefaultContent` returns the "Sheet1" workbook with sheet id `"sheet-1"`, 20 rows, 8 columns and no cells. `ValidateState` accepts only `{}`.

As built (Work 1), four points are stricter or more exact than the bullets above: the size is measured by decoding with `UseNumber` and re-encoding without HTML escaping, because `json.Compact` keeps an escaped `\u003c` at six bytes; cell keys must be canonical (`^(0|[1-9][0-9]{0,7}):(0|[1-9][0-9]{0,7})$`), because y11n accepts `"05:0"` but stores it under a key the grid never reads; a sheet `id` must match y11n's `^[A-Za-z0-9_-]{1,64}$` (`workbook.ts:131`); `version` must be exactly 1. `PUT /v1/note/block` now also reads the rest of a bounded body after the value, as the create path does, so whitespace past the limit is refused.

The validator is called from `CreateBlock` (`application_context/block_context.go:84`), `UpdateBlockContent` (`:207`) and group import (`groupio/apply_import.go:2798`), so no caller changes.

**Request size.** `server/route_body_limit.go` gains an 8 MiB limit for `/v1/note/block` (create and update), so a request is bounded before it is decoded. Today that route has none (`route_body_limit.go:24-35`). The limit is 8 MiB, not 2, because the cap in D5 is measured without HTML escaping while Go's `json.Marshal`, which the `mr` client uses for both POST and PUT (`cmd/mr/client/client.go:326-334`, `:426-434`), escapes `<`, `>` and `&` into six bytes each: a valid 1 MiB workbook can be up to six times larger on the wire.

**CLI default content.** `mr note-block create` always sends `Content`, defaulting to `{}` (`cmd/mr/commands/note_blocks.go:102-107`, `:134`), while the server fills in a type's default only when content is omitted (`application_context/block_context.go:79-80`). D5 rejects `{}`, so the CLI omits `Content` when `--content` is not given. For the existing types this changes what an unflagged create stores from `{}` to the type's own default (for example `table`'s `{"columns": [], "rows": []}`), which is what the browser already stores. An explicit `--content '{}'` is still sent and validated.

### D6. Height and width

The wrapper's height is `min(rows + 1, 16) × 28px` plus the component's bars, set as an inline style computed from the active sheet's `rows`, and recomputed on `structure-change`, `sheet-change` and `workbook-load` (a reload selects the first sheet and emits only `workbook-load`, `y11n-spreadsheet.ts:1844-1890`). The share-page placeholder uses the same rule. As built, `fitGridHeight` measures the bars as the host's height minus y11n's `.ls-grid-shell`, and the grid runs with `sheet-tabs` on, so a one-sheet block can add sheets. The component's host is `height: 100%` (y11n `y11n-spreadsheet.ts:10895-10897`), so the wrapper decides, and the grid's own scroll container (`:10923-10973`) scrolls both ways inside it. Column widths are y11n's (100px default, saved widths in `colWidths`); the wrapper is as wide as the note, so a wider sheet scrolls sideways inside the grid.

### D7. Share page

`templates/partials/blocks/sharedBlock.tpl` gets an `{% elif block.Type == "spreadsheet" %}` branch rendering a placeholder:

```html
<div class="shared-spreadsheet" data-spreadsheet-workbook="{{ block.ContentJSON }}" aria-label="Spreadsheet">
  <p class="shared-spreadsheet-status" role="status">This spreadsheet needs JavaScript.</p>
</div>
```

- `ContentJSON` is the block's stored content as a string, added by `renderSharedNote` (`server/share_server.go:~655`) for spreadsheet blocks only. Pongo2 autoescape escapes quotes and ampersands (`pongo2/v4/filters_builtin.go:317-323`), so it is safe in the attribute context. No `<script>` and no Alpine expression carries it.
- `mountSharedSpreadsheets` finds each placeholder, imports once, parses the attribute, mounts a `read-only` grid, and clears the status text. An import or registration failure writes "The spreadsheet could not load." into the status paragraph; a `WorkbookError` writes its message, as on the note page. View-mode filters and widths on the share page are temporary like everywhere else.
- It is called from the share page's existing `main.js` (`templates/shared/base.tpl:31`), only when a placeholder exists.
- **Disclosure.** The share page receives the whole workbook: formulas, cells in rows a filter hides, other Sheets, and `meta`. `note-sharing.md` says so.

### D8. Block picker

`blockEditor.js` gains fallbacks for `spreadsheet` in `_getIconForType` (`:304`), `getDefaultContent` (`:1001`) and `blockTypes` (`:1021`). The server list from `loadBlockTypes` stays authoritative.

## Work

Work runs test-first: each Work's tests are written and seen failing before its code.

### Work 0. Upstream: y11n-spreadsheet 2.2.0 (in the y11n repo, its own plan)

- [x] `./standalone` export from a separate single-entry build with lit bundled, also exporting `parseWorkbook` and `WorkbookError`. A y11n test asserts the built file has no bare `lit` import and no import of a shared chunk.
- [x] `settle(): Promise<void>` (D4): resolves once no clipboard read or write, paste batch or recalculation is pending and the last change event has been dispatched; and a synchronous `busy` getter, true while any of them is pending.
- [x] Bounded filter evaluation. A filter is evaluated row by row and criterion by criterion (`y11n-spreadsheet.ts:6753-6792`), and loading evaluates every stored filter after the recalculation (`:1860-1869`), so an empty 1,048,576 × 16,384 sheet with a whole-sheet filter accepting blanks takes 17 billion checks (pi measured the 447 KB workbook passing 2.1.0's parser). The evaluation's cost becomes bounded by the rows plus the stored cells: a row's criteria are checked only against the cells it stores, and its other criteria columns count as blank. A y11n test loads that workbook within the 1.5 s probe bound and checks the hidden rows against the old evaluation on a small sheet.
- [x] `cancelGestures()` (D4): ends any column-resize, fill, selection or sheet-tab drag in progress as Escape would, so its `pointerup` commits nothing.
- [x] `commitEdit()` (D4): ends reference picking (pointer or via the sheet tabs) and commits an open inline or formula-bar draft with blur semantics (valid committed, rejected discarded). Synchronous; a no-op when nothing is open.
- [x] Popups fit short grids. The filter menu takes at least 200px (`y11n-spreadsheet.ts:11869-11884`) inside a shell with `overflow: hidden` (`:10947-10952`), so on a 5-row grid its OK button is cut off (pi reproduced this in Chromium), and its fixed 260px width is cut off on a narrow grid. The filter menu and every other in-grid popup cap their height and width to the space inside the component and scroll their contents. A y11n browser test on a 5-row grid 200px wide asserts the popup's bounding box lies inside the shell and that OK and Cancel are reachable by pointer.
- [x] Calculation budget (Q25). A `calc-budget` property (milliseconds, off by default). With it set, a load and each recalculation run under the engine's deadline (`formula-engine.ts:609-617`), checked before every cell of a recalculation as well as at the evaluator's checkpoints. When the deadline passes, every formula cell the pass had not finished shows `#BUSY!`, keeps its formula, and computes again when a later edit reaches it; an announcement says the calculation was stopped. A y11n browser test with a workload measured in the test to take well over 1 second without the budget asserts that, with `calc-budget="1000"`, a probe queued before the load runs within 1.5 seconds, on load and on recalculation. Known limit, documented: one built-in call is not interrupted (its arrays are capped at 10 million cells, `functions.ts:498`), so a single cell can overrun the budget by that call.
- [x] Range reads bounded. A reference is read into a dense array before the first deadline check (`formula-engine.ts:2261-2276`), so `=SUM(A1:XFD12207)` allocates 200 million entries. A range read larger than the built-in array cap (10 million cells, `functions.ts:498`) is `#NUM!`, as a `SEQUENCE` that large already is.
- [x] Conditional-format formulas within the budget. Rendering evaluates a formula rule for each visible cell, outside any recalculation (`y11n-spreadsheet.ts:833-834`). With `calc-budget` set, each render gives them one budget; a rule whose formula runs out of it does not apply to that cell until the rules or the data change.
- [x] Bounded frozen panes. Frozen rows and columns are all rendered (`y11n-spreadsheet.ts:10716-10718`), so `frozenRows: 1000000` renders a million rows. Only frozen rows and columns that start inside the viewport are rendered (the rest are covered anyway), so the rendered cell count is bounded by the viewport. Conditional-format range scans are already bounded by the data (`y11n-spreadsheet.ts:813-830`), which the 1 MiB cap bounds.
- [x] Adding a sheet past the workbook limit (64) is refused with an announcement, from the `+` button and from `addSheet()` (`_handleSheetAdd`, `:3799-3810`, has no guard today).
- [x] Own-property lookup for `sheetCells[id]` (`y11n-spreadsheet.ts:1813`), so a sheet id like `__proto__` or `constructor` cannot read the prototype.
- [x] README keyboard table: "Tab / Shift+Tab: while editing, commit and move right / left; otherwise move to the next / previous control."
- [x] y11n's suites green, including its axe specs. The packed tarball is handed to this branch's gate before publishing.

### Work 1. Block type (Go)

- [x] Red: `models/block_types/spreadsheet_test.go`, table-driven, using workbooks produced by the real component (fixtures saved from `getWorkbook()` in a y11n browser test, committed under `models/block_types/testdata/`): default content passes; each fixture passes; each D5 rule has a failing case (wrong `format`, `version: 2`, 0 and 65 sheets, duplicate id, names `"A"` and `"a"`, an invalid sheet name, `rows: 0`, key `"5:0"` with `rows: 5`, key `"a:b"`, missing `rawValue`, numeric `rawValue`, `rawValue: null` (while `""` passes), `local: true`, `{"local": true, "Local": false}`, a workbook whose only format key is `"Format": "y11n-workbook"`, a cell whose only value key is `"rawvalue"`); an unknown top-level, per-sheet and per-cell key passes; the size cap passes at exactly 1 MiB and fails at 1 MiB + 1, and a workbook full of `<` is measured the same before and after `json.Marshal`; state `{}` passes and `{"x":1}` fails.
- [x] Green: `models/block_types/spreadsheet.go`.

### Work 2. API, body limit and archive (Go)

- [x] `server/api_tests/block_api_test.go`: create with default content; create and update with a valid workbook; update with each invalid class returns 400 and leaves the stored content unchanged; for both POST and PUT, a valid workbook just under 1 MiB made mostly of `<`, encoded with `json.Marshal` as the `mr` client does (so over 2 MiB on the wire), is accepted, and a body over 8 MiB is refused before decoding with nothing written; a guest gets 403 on create and update; a subtree-confined user cannot touch a block on a note outside the subtree.
- [x] `server/route_body_limit.go` limit and its unit test.
- [x] `groupio/apply_import_blocks_test.go`: a spreadsheet block round-trips through export and import with its content equal after JSON normalization, including a numeric-looking `rawValue` like `"12345678901234567890"` (must stay a string), numeric values in `meta`, and a workbook near the 1 MiB cap containing many `<` characters (must still import).

### Work 3. Note page (frontend)

- [x] Red E2E first: `e2e/tests/blocks/spreadsheet-block.spec.ts` covering Work 5's note-page cases.
- [x] `package.json`: `"y11n-spreadsheet": "2.2.0"` (exact). The commit message says why the dependency is added.
- [x] `vite.config.mjs`: generalize `checkImageCompareChunk` into one guard run per lazy y11n package (`y11n-image-compare`, `y11n-spreadsheet`), with the same rules: exactly one chunk, not the entry, no foreign modules, no imports, not reachable statically from `main.js`; the template-tab rule stays strict for image compare and allows the value-preserving rewrite for the spreadsheet chunk (D1). Verified with the production build against the packed 2.2.0 candidate.
- [x] `src/components/spreadsheetLoader.js` and `src/components/spreadsheetLoader.test.ts` (Vitest): a single import for many callers; a rejected import is a failure; a foreign registration of any of the six tags is a failure with no element created.
- [x] `src/components/blockEditor.js`: `registerLeaveEditHook` and the hook step in `toggleEditMode()` (D4). Vitest: every hook is called before the first `await`; a rejecting hook keeps edit mode on, shows the fallback message when no error is showing, and resets `_leavingEditMode`; a failed flush keeps `_leavingEditMode` set until a still-pending hook settles, then resets it and keeps edit mode on; with all hooks resolved, edit mode ends; an unregistered hook is not called.
- [x] `src/components/blocks/blockSpreadsheet.js` (D4, D6) and its Vitest test with a fake grid and a stubbed `fetch`: programmatic events never save; each wired event saves once while not `read-only` and never while `read-only`, where it sets `viewChanged`; edits within 500 ms coalesce into one PUT; one save at a time, including two timers firing while the first save waits in a held `settle()`; an edit during a request is sent after it with the newer snapshot; a user event whose snapshot equals `savedContent` sends nothing and leaves the block clean; a snapshot `parseWorkbook` rejects is not sent and leaves the block dirty; a failed PUT leaves it dirty and the next edit resends; `flush()` resolves without a PUT when clean (including right after a successful autosave), runs saves until clean, and rejects on a failure or a parser rejection; the hook calls `commitEdit()` and `cancelGestures()` synchronously and awaits `settle()` before the snapshot; entering edit mode after a view-mode change reloads `savedContent`, and calls `cancelGestures()` first; `pagehide` sends a keepalive only when dirty, nothing is in flight and the body is under 60 KiB, and changes no state; a destroy during the import mounts nothing; a replaced block object does not remount. The fake only proves the wiring; Work 5 proves each event against the real component.
- [x] `templates/partials/blockEditor.tpl`: a `spreadsheet` branch next to `table` (`:334`).
- [x] `src/main.js`, `blocks/index.js`, `blockEditor.js` fallbacks (D8).
- [x] `public/index.css`: map `--ls-selection-border`, `--ls-sheet-tab-accent` and the toolbar's accent variables to the app's amber.

### Work 4. Share page

- [x] Red E2E first, in `e2e/tests/note-sharing.spec.ts` (Work 5's share cases).
- [x] `server/share_server.go` `ContentJSON` for spreadsheet blocks; `sharedBlock.tpl` branch (D7); `mountSharedSpreadsheets`.
- [x] A Go test in the share server tests that a workbook whose `rawValue` contains `"><script>` and `&amp;` renders escaped in the attribute and decodes back to the exact stored string.

### Work 5. E2E and accessibility

`e2e/tests/blocks/spreadsheet-block.spec.ts`, all against the real component:

- [x] Add a Spreadsheet block from the picker; it shows Sheet1, 20 × 8, scrolls internally, and a 5-row sheet does not.
- [x] Each edit kind reaches the server **before Done is clicked** (the test waits for the debounced PUT), checked by reloading: an inline cell edit, a formula-bar edit, a paste, toolbar formatting, undo and redo, fill (Ctrl+D), AutoSum (Alt+=), list conversion (Ctrl+J), a row insert, a column resize, a freeze, a filter, a sort, a conditional format, a defined name, a sheet add and rename. One test per kind, each asserting a PUT was sent and the reloaded grid shows the change.
- [x] A 65th sheet cannot be added. A cell value longer than `parseWorkbook` accepts but under 1 MiB is not saved and the block shows the parser's message; clicking Done then keeps edit mode on with the message shown; shortening the value and clicking Done saves it and exits.
- [x] `=SUM(A1:A3)` over 1, 2, 3 shows 6; after reload the stored content holds the formula, not 6. `=Sheet2!A1` across Sheets persists.
- [x] Done:
  - entering edit mode and clicking Done without a change sends no PUT; an edit, its autosave PUT completing, then Done sends no second PUT; an edit made while an autosave PUT is held is sent by Done after it, and Done waits for both;
  - Done while a cell is open with a valid value saves it; Done with a formula-bar draft saves the draft; typing `=Sheet2!A1` with Sheet2 picked from the sheet tabs, then clicking Done, saves the formula; Done in the middle of a pointer reference pick saves the formula typed so far (the test holds the pointer down on a cell, focuses Done and activates it with the keyboard, then releases the pointer, because a `pointerup` before Done would clear the pick, `y11n-spreadsheet.ts:8702-8714`); both tests are first run against a build without the `commitEdit()` call and must fail there;
  - Done during a paste of more than 500 changed cells (on a sheet resized to hold them) saves the whole paste: the test holds the paste's next frame (`requestAnimationFrame` stubbed) after the first chunk, clicks Done, asserts edit mode is still on and no PUT carried a partial paste, then releases the frame and checks the persisted paste is whole. A second variant first makes an ordinary edit (so a debounce is pending), then starts the paste and holds its frame past the 500 ms debounce without clicking Done: no PUT is sent while the frame is held, and one PUT with the edit and the whole paste follows its release. Run against a build whose save skips `settle()`, this variant must fail with a partial PUT;
  - Done while a clipboard read is delayed (stubbed `navigator.clipboard.readText`), and separately while a cut's clipboard write is delayed, waits for it and saves the result; while it waits, clicking another sheet tab and applying a filter do nothing (the block is inert), and the paste lands on the original sheet;
  - a column-resize drag on the grid started before Done (Done activated by keyboard) and released while Done waits commits nothing;
  - typing into the grid while Done's PUT is held changes nothing;
  - an add-block request delayed until after Done is clicked: the new spreadsheet block mounts inert, and is read-only once Done ends;
  - an autosave fails, then a newer edit makes the workbook invalid for `parseWorkbook`: Done sends nothing and shows the parser's message; correcting the value and clicking Done sends exactly one PUT, with the current workbook;
  - with a spreadsheet's clipboard read held, Done while a text block's save fails: the grid stays inert until the read is released and the paste is saved, then Done reports the failure and both blocks are editable;
  - in tab A, edit a cell inside a filter so its row no longer matches and let the autosave finish; save a different edit to the block from the API; reapply the filter in A (Ctrl+Alt+L): no PUT is sent, and the API's edit is still stored;
  - Done while a save fails (route stubbed to 500) leaves the block in edit mode with the grid editable and the error shown; Done after the stub is removed saves and exits;
  - an edit whose debounce is pending when `pagehide` is dispatched sends one keepalive PUT with the edit; with that PUT held, a restored page (`pageshow` with `persisted`) takes a new edit and Done: Done's PUT is sent only after the held one is released, and the stored workbook has the new edit; after an ordinary edit (debounce pending), with a paste's frame held and the workbook under 60 KiB, `pagehide` sends nothing; the same without the paste sends one keepalive PUT;
- [x] A column-resize drag started in view mode, held while Edit Blocks is activated by keyboard, then released, leaves the stored width unchanged and sends no PUT. The live column width changes during the drag, is back at its original value right after Edit Blocks **while the pointer is still held**, and stays there when the pointer then moves further and is released (y11n normally clears the preview on `pointerup`, `y11n-spreadsheet.ts:7950-7969`, so checking only after release would miss a cancellation that left it in place).
- [x] On a 5-row sheet in a 375px viewport, a filter applied by pointer (without the test scrolling the block) works: the menu's bounding box lies inside the block and its OK and Cancel buttons are both reachable.
- [x] View mode: typing does nothing, arrows still move, the toolbar is gone; a filter applied in view mode sends no PUT, and entering edit mode shows the stored, unfiltered workbook. With the filter applied on a second sheet whose row count differs from the first, entering edit mode resizes the block to the first sheet.
- [x] A workbook with `frozenRows` and `frozenCols` near the component's maxima renders without freezing the tab, on the note page and on the share page: the grid renders fewer than 2,000 cells, and a probe queued before the load runs within 1.5 s.
- [x] Keyboard, in view mode and in edit mode: starting on the element before the block, pressing Tab reaches the element after the block within 20 presses, and every stop in between is inside the block (the toolbar, the formula bar's name box, mode buttons and input, the grid, the sheet tabs, Add Sheet and Sheet Options, as each mode renders them: `y11n-toolbar.ts:478-482`, `y11n-formula-bar.ts:259-301`, `y11n-sheet-tabs.ts:1264-1275`). The test records that sequence, and Shift+Tab from the element after the block must walk it exactly in reverse. While editing a cell, Tab commits and moves right, a rejected value keeps the editor open, and the next Tab leaves the grid. The grid has an accessible name.
- [x] An unloadable workbook written through the API (one that passes D5 but that `parseWorkbook` rejects, for example a sheet id y11n refuses) shows the error, and editing the note sends no PUT for it.
- [x] A save over 1 MiB shows the size error.
- [x] A note with two blocks whose calculation each exceeds the budget (the y11n test's workload) renders both with error values, and a click handler queued before they load runs within 1.5 s. The same on the share page.
- [x] D1 proof: an unrelated page requests no spreadsheet chunk; a note with two spreadsheet blocks requests it once; `main.js` executes once.
- [x] Size: the default block's grid scroller has `scrollHeight > clientHeight` and a 5-row sheet's does not. In a 375px-wide viewport and at 200% zoom, the grid scroller has `scrollWidth > clientWidth`, the last column can be reached by keyboard and scrolled into view, and nothing overlaps.

`e2e/tests/note-sharing.spec.ts`:

- [x] A shared note shows the grid read-only with the computed value; Tab passes through it; no write request is sent; a share-side state write for a spreadsheet block is refused (`share_server.go:322-347`); with JavaScript disabled the status text shows; a shared note with two spreadsheet blocks requests the chunk once; an unloadable workbook shows its `WorkbookError` message.

Accessibility (`e2e/tests/accessibility/`):

- [x] axe passes on a note with a spreadsheet block in view mode, in edit mode, and on its share page. The keyboard tests above are the real check; axe does not test focus order.

### Work 6. CLI

- [x] `e2e/tests/cli/cli-note-blocks.spec.ts`: `mr note-block create --type spreadsheet` creates the default workbook; `mr note-block create --type text` without `--content` now creates the text type's default instead of failing; `--content '{}'` with `--type spreadsheet` fails validation; `mr note-block update` with an invalid workbook fails with the validator's message. Existing CLI tests that create blocks without `--content` are updated if they asserted `{}`. The near-1 MiB escaped case is not a CLI test (a 1 MiB argument hits `E2BIG` in `execFileSync`, `e2e/helpers/cli-runner.ts:35-45`); Work 2 covers it with the client's encoding.
- [x] `cmd/mr/commands/note_blocks.go`: the `--content` flag's default becomes empty (`:135`), and `Content` is sent only when `cmd.Flags().Changed("content")`, so an explicit `--content '{}'` is still sent (D5).
- [x] `cmd/mr/commands/note_blocks_help/note_block_create.md:9-17`: replace the paragraph that says omission sends `{}` with: omitting `--content` stores the type's default content; an explicit `--content` is validated as given.
- [x] `cmd/mr/commands/note_blocks_help/note_block.md:10`, `note_block_types.md` and `note_block_update_state.md`: add `spreadsheet` to the type lists.
- [x] Last, after every help source above is edited (the binary embeds them, `cmd/mr/commands/note_blocks.go:18`, `:95-99`): rebuild, regenerate `docs-site/docs/cli/` (`npm run build-cli && npm run docs-gen`) and commit the result (CI fails on drift, `.github/workflows/ci.yml:56-65`); run `./mr docs lint`, and run the doctests the way CI does, against an ephemeral server (`cd e2e && npm run test:with-server:cli-doctest`, `ci.yml:122-124`). A bare `./mr docs check-examples` is not used: it targets `MAHRESOURCES_URL` or localhost (`cmd/mr/commands/docs_doctest.go:135-142`).

### Work 7. Docs

- [x] `docs-site/docs/user-guide/managing-notes.md:257`: "eight" becomes "nine", a table row, and an editing paragraph that sends shortcut questions to the component's keyboard help.
- [x] `docs-site/docs/api/notes.md:486-501`: the type, its content shape (link to y11n's workbook format), the 1 MiB cap and how it is measured, state `{}`, and that the browser editor drops fields y11n does not know.
- [x] `docs-site/docs/features/note-sharing.md`: spreadsheets render read-only, need JavaScript, and share the whole workbook (formulas, filtered rows, all Sheets, `meta`).
- [x] Each claim is checked against the code by a separate agent before commit.

### Work 8. Verification

- [x] Baseline before Work 1: Go unit, browser E2E and CLI E2E on `master`, recording what already fails.
- [x] Finish: `go test --tags 'json1 fts5' ./...`, `cd e2e && npm run test:with-server:all`, and the Postgres runs (`go test --tags 'json1 fts5 postgres' ./mrql/... ./server/api_tests/... -count=1`, `npm run test:with-server:postgres`), each read from its own exit code.
- [x] `./scripts/css-scan-test.sh` passes.
- [x] pi review of this plan before Work 1, and of each Work as it lands.

## Done when

A spreadsheet block can be added, edited with formulas across Sheets, reloaded without loss, viewed read-only, and shared, by keyboard and screen reader; every kind of edit reaches the server; view-mode changes never do; a hostile workbook cannot freeze a reader's tab; invalid or oversized content is refused by the server and never overwritten by the client; every suite above is green on SQLite and Postgres; and the docs and CLI help list the new type.

## Review history

- **Round 1 (pi, gpt-6.2-sol high, 2026-12-04).** Ten findings. Accepted: missing `cell-change` and `freeze-change`; stale `block` capture; Done discarding an open edit; validator gaps (names, `rawValue`, local sheets, encoding-dependent size); unbounded PUT body; unbounded compute; D1 proof; share disclosure; anchors. The keyboard finding showed the session's Q14 premise was wrong (no trap exists); Q21 dropped the upstream Tab change. Q22 to Q25 were put to the user.

- **Round 2 (pi, gpt-6.2-sol high, 2026-12-04).** Seven findings. Accepted: the deadline cannot interrupt built-in loops or the filter pass, and the example workload never timed out (Work 0 now has numeric acceptance); AutoSum and list conversion were unwired; Done runs after the grid's blur and could miss pending clipboard reads and paste frames (now `settle()` plus a leave-edit hook); browser edits could produce a 65th sheet or an unloadable cell (now a `parseWorkbook` gate before every PUT and an upstream sheet cap); Tab-order, size, share-chunk and share-error tests made concrete. Rejected: the numeric-metadata round-trip finding (every number in a workbook is produced by JavaScript and is already a float64, which Go's `float64` round-trips exactly; a larger integer could not survive the browser either), and the trailing-bytes PUT finding (the decoder reads one value, so bytes after it are never read and the route limit still bounds that value).
- **Round 3 (pi, gpt-6.2-sol high, 2026-12-04).** Six findings. Accepted: frozen panes and conditional formats bypass the compute budget at render time (Work 0 now bounds rendering); input during Done's save and a cut's pending clipboard write (the hook now sets `read-only` after `settle()`, and `settle()` covers writes); Done sent an unconditional snapshot (now dirty-only, and edit tests wait for the PUT before Done); the keyboard sequence was wrong and formula-bar blur commits rather than resets (the test now records the real sequence and checks the reverse); height after a reload (`workbook-load`). Partly accepted: round 2's numeric rejection was incomplete, since API writers can store numbers JavaScript never produced. But group export and import decode **every** block type's content through `float64` maps (`groupio/export_context.go:2214-2222`, `archive/reader.go:121-125`), so this is a pre-existing archive defect, not one this block introduces, and it is tracked separately as issue #194 rather than fixed here.
- **Round 4 (pi, gpt-6.2-sol high, 2026-12-04).** Four findings, all accepted: Done must lock input, because `read-only` still allows filters, freezes and resizes (now `inert` on the wrapper before `settle()`); a parser rejection must fail Done, not let it exit unsaved (the hook rejects and keeps `dirty`); the render budget must cover later renders and conditional-format scans; the progressive-paste test now holds the next frame so it actually exercises `settle()`.
- **Round 5 (pi, gpt-6.2-sol high, 2026-12-04).** Five findings, all accepted: drags already in progress and the debounced path could commit or capture mid-paste (now `cancelGestures()` and a `settle()` before every snapshot); a block added during Done could escape the hook sweep (now a `leaving` state and a repeated sweep); the later-render test needed a proven-over-budget workload; the request limit must allow for HTML escaping (8 MiB); the CLI sends `{}` by default, which D5 rejects (the CLI now omits unset content).
- **Round 6 (pi, gpt-6.2-sol high, 2026-12-04).** Six findings, all accepted. pi reproduced in Chromium that a formula draft whose reference was picked from the sheet tabs is not committed by Done's blur (`y11n-spreadsheet.ts:10572-10578`), so Work 0 adds `commitEdit()`. A block added during the flush could miss the hook sweep (hooks now register before the import, and the sweep repeats after the flush). The near-1 MiB CLI test could not launch (`E2BIG`) and moved to Work 2; the create help contradicted the new CLI default; Work 2 still tested the old 2 MiB limit; the debounced-paste test could pass without saving anything.
- **Round 7 (pi, gpt-6.2-sol high, 2026-12-04).** Five findings, all accepted: a grid mounted during a failing Done could stay inert (the lock is now one `leaving` state that every wrapper's `inert` follows, set before the first `await`); the pointer-reference and debounced-paste tests could pass without the code they guard (both now drive the real gesture and must fail against a build without the fix); struct decoding folds key case, so `Local` could hide `local` (the validator now reads exact keys); the CLI help change needs `docs-site/docs/cli/` regenerated, and the `{}` flag default goes.
- **Round 8 (pi, gpt-6.2-sol high, 2026-12-04).** Four findings, all accepted: hooks awaited one by one let a second grid's drag commit while Done waited on the first (hooks now split into a synchronous `prepare()` run for every grid first, then `finish()`); the late-mount failure test now fails before the new block's hook runs; `rawValue: null` decoded silently into a Go string (now `*string`); CLI docs are regenerated only after every help source changes.
- **Round 9 (pi, gpt-6.2-sol high, 2026-12-04).** Four findings, all accepted. pi built a lit-bundled y11n entry through mahresources' production Vite config and the chunk guard's template-tab rule rejected it, so that one rule is relaxed for the spreadsheet chunk only (D1). A resize started in view mode could commit after entering edit mode (now `cancelGestures()` on entry). The late-pass failure moved to a Vitest test with an injected rejection, since a real new block has nothing to fail. The CLI doctests run against an ephemeral server as CI does, after the help edits.
- **Round 10 (pi, gpt-6.2-sol high, 2026-12-04).** Five findings, all accepted: Done could resend a workbook an autosave had already saved, overwriting another tab (dirty is now a revision pair advanced by every snapshot); y11n's filter menu is clipped on short grids (pi reproduced it; Work 0 caps popups); the view-mode resize test now checks the live preview resets too; the late-pass browser test asserts only what a browser can observe; Work 6's last step now really is last.
- **Round 11 (pi, gpt-6.2-sol high, 2026-12-04).** Four findings, all accepted: the revision pair rolled back blindly, though the queue settles nothing per content and skips superseded entries (snapshots now carry their revision through an `onSettled` callback, with `queuedRevision` and `ackedRevision`); Done's last pass could exit with another block's debounce pending (the exit check now looks for timers and in-flight saves); popups are clipped sideways too (Work 0 bounds both dimensions); the view-mode resize test checks the preview while the pointer is still held.
- **Round 12 (pi, gpt-6.2-sol high, 2026-12-04).** Five findings. Accepted: an unconfirmed `pagehide` keepalive could leave a restored page clean (it now settles as failed); `blockEditor`'s generic Done retry would bypass the parse gate (hook-managed blocks are excluded from it); grids sharing one import could load back to back without yielding (`scheduleMount`); the popup-width test needed a bounding-box assertion. Recorded as pre-existing and out of scope: `blockEditor.tpl:2` embeds every block's JSON as a JavaScript object literal, so a `__proto__` key in any block's content becomes a prototype setter rather than an own property. It affects all block types, and a spreadsheet's `meta` is host-owned data this block never writes.

- **Round 13 (simplification, 2026-12-04).** Not a review round: rounds 6 to 12 kept finding gaps in Done's use of the shared save queue, so D4 was rebuilt with a save controller the block owns and Done waiting on one hook per grid; the `onSettled` callback, the revision pair, the multi-pass sweep, the `_failedSaves` exclusion and the keepalive special case are gone. Work 0's compute item was narrowed to the engine's deadline (checked per cell) plus bounded frozen-pane rendering; conditional-format scans are already bounded by the data, and a single built-in call overrunning the budget is a documented limit.

- **Round 13 review (pi, gpt-6.2-sol high, 2026-12-04).** Five findings, all accepted: a timer left over from before Done could save a view-mode change (a timer now saves only when dirty); an unconfirmed keepalive could land after a newer save (it is now the request in flight); `pagehide` could send half a paste (it now waits for `busy` to clear, or sends nothing); loading a whole-sheet filter was unbounded (Work 0 bounds filter evaluation by the stored cells); the debounced-paste test could pass without `settle()` (it now starts with a pending edit). The event list was replaced with `operation` plus `filter-change` and `protection-change` after reading y11n's emission rules, which made the AutoSum item unnecessary.

- **Round 14 (pi, gpt-6.2-sol high, 2026-12-04).** Six findings, all accepted: a failed text-block save could unlock grids before their hooks settled (Done now always awaits the hooks first); a user event that changes no stored field (reapplying a filter) sent a PUT that could overwrite another tab (a snapshot equal to `savedContent` is not sent); two timers could both pass the single-writer check while waiting in `settle()` (the slot is taken before the first `await`); an edit made while a save is in flight can be lost on fast navigation (now a stated limit); dense range reads and conditional-format formulas were outside the budget (Work 0 caps range reads and budgets rule formulas per render); the `pagehide` paste test could pass without the `busy` guard.

## Review

**State (2026-12-04).** Implemented on `feat/spreadsheet-block`. Everything is committed except `package.json` and `package-lock.json`, which point at the packed y11n 2.2.0 candidate (`../y11n-release-candidates/y11n-spreadsheet-2.2.0.tgz`). The last step is the publish: merge y11n's `release/2.2.0`, `npm publish` (needs the owner's OTP), then `npm install y11n-spreadsheet@2.2.0 --save-exact` here, rerun the spreadsheet specs and commit the pin. Until then a fresh clone cannot build.

**Verification**, all on the final commit, each read from its own exit code:
- `go test --tags 'json1 fts5' ./...`: pass. Postgres: `go test --tags 'json1 fts5 postgres' ./mrql/... ./server/api_tests/... -count=1`: pass.
- `cd e2e && npm run test:with-server:all`: 3,111 passed, 5 skipped, none flaky.
- Postgres E2E: the spreadsheet, sharing, accessibility and CLI note-block specs, 73 passed. The full Postgres suite, run once mid-way, failed only `mr query run`, `run-by-name` and `schema` doctests and `phase3-sweeps` "Queries: the first item is within one viewport"; all four fail the same way on `master` with Postgres.
- Vitest 2,650+ (incl. 61 for this block), `./scripts/css-scan-test.sh`, `./mr docs lint`, the CLI doctests: pass.
- y11n: 3,895 unit tests (the timing-based `engine-scaling` test fails under machine load, as it did on 2.1.0, and passes alone), 406 E2E, 39 Storybook axe specs.

**How the plan changed while building.**
- D4 listens to `operation` and `filter-change` instead of twelve events (AutoSum emits neither `cell-change` nor `data-change`); `protection-change` is not listened to, because only programmatic calls change protection.
- A save compares a canonical form of the snapshot (keys sorted, filter values as a set) with the grid's own snapshot of the stored workbook taken at mount, and sends nothing when they match. That stops a no-op event (a reapplied filter, a clear-and-undo, an API workbook without empty `cells`) from overwriting another tab's newer save.
- Done commits an open edit again after `settle()`: y11n leaves an edit open while a large paste is applied, because the write would be refused.
- A failed save is retried only when an edit was made while it ran; otherwise the next edit or Done retries.
- Spreadsheet cards no longer clip (`overflow-hidden` dropped for them): the toolbar's menus open past the card.
- D5 as built: canonical cell keys, y11n's sheet-id syntax, `version` exactly 1, JavaScript's exact case folding for sheet names (final sigma across case-ignorable characters, Other_Uppercase, `İ` to `i` + U+0307), and the 1 MiB measured at the longer of the exact and the float64 re-encoding (issue #194). `PUT /v1/note/block` drains a bounded body.
- Work 0 grew beyond the plan: a range-read and array-arithmetic cap, a spill cap of 250,000 cells, conditional-format budgets, and Enter, Tab, blur and formula-bar commits that wait for a large paste.

**Reviews after the plan.** y11n's diff had six pi rounds (its `docs/plans/2026-12-04-release-2.2.0.md` records them); this branch's implementation had three. Every accepted finding has a test that was run against the code before its fix and failed there. A Sonnet agent checked the docs against the code; its three corrections are in.

**Not done, or narrowed.**
- Work 5's 200% zoom case is not tested (375px is). The "block added during Done" case is tested as an add whose request is held, not one completing exactly during the flush.
- Residual y11n costs are documented in its README ("Saving as the user works"): one built-in call can overrun the budget; a workbook of many full-height filtered sheets takes tens of milliseconds per sheet to load; `#BUSY!` values are provisional until the next change.
- Pre-existing and out of scope: issue #194 (float64 in group export/import); `blockEditor.tpl:2` embeds block JSON as an object literal, so a `__proto__` key in any block's content becomes a prototype setter (not filed).
