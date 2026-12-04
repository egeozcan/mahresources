# Spreadsheet blocks read table blocks of the same note

A Spreadsheet block (ADR 0013, plan `2026-12-04-spreadsheet-note-block.md`) can link a Table block of its own Note. The linked table becomes a read-only sheet tab, filled from the table each time the spreadsheet renders, so formulas use ordinary references: `=SUM(Expenses!C:C)`, `=XLOOKUP("Rent", Expenses!A:A, Expenses!C:C)`.

Anchors were checked against `master` `8df0a2d6` and y11n-spreadsheet `2.2.0` (`d90d812`). No y11n change is needed. Branch: `feat/spreadsheet-table-links`.

## Settled with the user (2026-12-04)

- **Mechanism: a linked sheet tab.** Not a custom function. The tab holds the table's header row and data rows, read-only.
- **Both table kinds.** A manual table supplies its typed rows. A query-backed table supplies its query's rows, run for whoever views the page.
- **Explicit links.** In edit mode the user picks a table to link. Unlinked tables stay out of the spreadsheet.

## Decisions (open to review)

### D1. A link is a y11n local sheet

y11n local sheets exist for exactly this: "data your app fetches for each viewer" (y11n README:682). The stored workbook keeps the sheet, its name, formats and `meta`. It never stores the sheet's cells (`getWorkbook()` omits them, `y11n-spreadsheet.ts:1894`). The host supplies the cells through `loadWorkbook(workbook, { sheetCells: { [sheetId]: cells } })` at load and `replaceSheetData(sheetId, cells, size)` later. `replaceSheetData` recalculates the formulas that read the sheet, emits nothing, and works while the grid is read-only (`:2117-2175`).

A linked sheet carries `local: true` and `meta: { "mahresources": { "tableBlockId": <id> } }`. The link is the table's block id. Positions change on reorder, and tables have no names.

What this changes in ADR 0013 goes in a new ADR 0014 (Work 1). ADR 0013 says a spreadsheet "belongs to its Note alone: no entity reads", and its validator rejects local sheets. After this change a spreadsheet still reads nothing outside its Note. A query-backed table's sheet shows exactly what that table shows the same viewer: its saved SQL runs as the viewer, and a subtree-confined viewer gets no rows (`RunReadOnlyQuery` refuses every scoped principal, `application_context/query_context.go:32-41`). On a share page, it shows what the share page already shows.

**The workbook never holds linked values.** The cells are not stored (above). Two other paths could copy them, and both are closed. A filter stores the values it keeps (`y11n-spreadsheet.ts:7502-7512`, `workbook-codec.ts:46-53`), so linked sheets cannot be filtered (D5), and the validator rejects a `filter` on a local sheet (D2). A linked sheet's stored size would follow its data, so the stored size is normalized (D4). A user who types a value they read in a linked sheet into another cell, or filters a formula column of another sheet, stores it the way any typed value is stored. That is the author's choice, not a copy the host makes.

### D2. Content rules (Go validator)

`models/block_types/spreadsheet.go` (`:171-181`) changes the local-sheet rule. Keys are read by exact name, as now.

- `local: true` is allowed only on a sheet whose `meta.mahresources.tableBlockId` is a whole number from 1 to 2^53−1. Any other local sheet is still rejected, with a message that names the rule.
- A local sheet's `cells` must be absent or `{}`. `getWorkbook()` writes `{}` (agent finding 6), and y11n ignores stored cells when the host supplies `sheetCells`, so cells stored there would be dead data.
- A local sheet must have `rows: 1` and `cols: 1`, and may not have `filter` (a filter stores cell values, D1), `frozenRows`, `frozenCols`, `colWidths` or `conditionalFormats`. A linked sheet stores no layout or size (D4).
- The validator cannot check that the id is a table block of the same Note, because a block type validates content with no database (`ValidateContent`). It does not need to: both readers resolve the id only among the Note's own blocks (D4, D6), so a link to another note's block, a deleted block or a non-table block reads nothing.

### D3. How a table becomes cells

One function in the main bundle, `src/components/linkedTables.js` `tableToSheetCells(table, { literalCell, parseInput })`, used by the note page and the share page. `literalCell` is y11n's own helper for writing host data into cells so it reads back exactly (y11n README:1206-1216). It is passed in from the lazily loaded module (the `standalone` entry exports it), so the main bundle imports nothing from y11n. `table` is `{ columns: [{id, label}], rows: [{[colId]: value}] }`, the shape both manual content (after the legacy-array normalization `blockTable.js:116-135` and `share_server.go:521` already apply) and query data (`block_api_handlers.go:395-417`) take.

- Row 0 is the column labels, each through `literalCell`, so a label always stays text. Each data row follows, in stored order. The table's view sort (`state.sortColumn`) is ignored, because it is a display preference and formulas such as `INDEX` would shift with it.
- Each row is read by its own shape: an array row by column index, an object row by column id. `blockTable.js:124-135` decides by the first row alone, while `share_server.go:554-574` converts each row, so a table mixing both shapes (possible through the API) would otherwise sum differently on the two pages.
- Only the table's declared columns are read, in their order. Keys a row has beyond them are ignored, as both table renderers ignore them (`sharedBlock.tpl:78-98`). The sheet is `rows + 1` rows by `max(1, columns)` columns, and that size goes with the cells (D4).
- **Manual cells are read as if typed into a cell, except formulas.** Table cells are strings, and `"1200"` must be a number for `SUM` to work. y11n's `coerceValue` (`formula-engine.ts:2117-2133`) turns numeric text into a number, `TRUE`/`FALSE` into booleans and error codes into errors. Typing does more than `coerceValue`: the grid's en-US input parser reads `1,200`, `15%`, `$3.50`, `2026-01-05` and `14:30` as numbers with a format (`y11n/utils/input-parse.ts:95-136`, applied on typing at `y11n-spreadsheet.ts:8728-8732`). Stored as raw text, `1,200` would be text, and `SUM` would skip it (pi verified this in round 6). So a manual string goes through `parseInput` (exported by the `standalone` entry, passed in like `literalCell`): a match is stored as its canonical value with the implied number format. Otherwise the string is stored as its `rawValue` unchanged, except one starting with `=`, which would be evaluated: it goes through `literalCell` and becomes the text formula `="…"`. A table cell can never run a formula. A manual number, boolean or `null` (the table validator allows any JSON, `models/block_types/table.go:10-16`) is treated like a query value. A manual object or array becomes an empty cell. Neither table renderer shows its contents (`x-text` prints `[object Object]`, pongo2 a Go map type), and a share page must not start publishing them (D7). A column label that is not a string becomes an empty cell for the same reason.
- **Query values keep their JSON type,** through `literalCell`. A number becomes a number, at the precision `JSON.parse` gave it: an integer above 2^53 has already been rounded. A boolean becomes `TRUE`/`FALSE`, and `null` an empty cell. A string stays text, `00123`, `TRUE` and `=A1` included. Error-code text such as `#N/A` reads as that error and shows the same text; that is y11n's one exception. A query's object or array values already arrive as compact JSON text (`tableBlockDisplayValue`, `block_api_handlers.go:430-445`), which is what its table shows.
- A table with no columns gives an empty 1×1 sheet: it renders nothing, so its row count is not shown either.
- An array row is read as the table renders it, as an object of the columns' ids, so when two columns share an id the later one's value shows in both (`blockTable.js` `_normalizeRows`, `share_server.go` `normalizeTableBlockContent`).
- A value longer than 32,767 characters, y11n's limit for a stored value, becomes `#VALUE!`: a filter on another sheet that kept it would store it and make the workbook fail `parseWorkbook` (Work 4 review).
- Empty strings are left out. A text formula longer than y11n's 8,192-character formula limit does not parse (`parser.ts:385-411`), and `literalCell` doubles every quote. So when the **encoded** `rawValue` is a formula over 8,192 characters, the cell gets `#VALUE!`. Other long text is stored as is.
- **Cap.** At most 16,384 columns and 1,048,575 data rows (so the sheet, with its header, stays inside y11n's maxima, which the load checks against the logical size, `workbook.ts:419-425`), and at most 250,000 cells, y11n's per-sheet limit (`workbook.ts:104-115`), which `sheetCells` is not checked against (agent finding 9). Columns past the cap are dropped first, then rows, and the block says "‘Expenses’ shows the first N rows of its table." The share server applies the same cap before it embeds the rows (D7).

### D4. Note page

`blockSpreadsheet` gets the Note's table blocks from `blockEditor`. The template binds them reactively:

```html
x-effect="setLinkedTables(blocks.filter(b => b.type === 'table'))"
```

`blocks` is updated by every table edit: `updateBlockContentDebounced` writes it at once (`blockEditor.js:687`), and `updateBlockContent` writes it when the save lands (`:755`). It is also updated on list reloads, adds and deletes. The component keeps the latest list outside Alpine's reactive state, as it does the grid.

For each linked sheet, the component looks the id up in that list:

- **A manual table** gives cells from its `content` straight away, optimistic edits included.
- **A query table** gives cells from `GET /v1/note/block/table/query?blockId=<id>`, which runs the stored query with the stored parameters (`block_api_handlers.go:465-516`) as the viewer (`routes.go:708`, `scopedAPI`). The request sends no parameters of its own. URL parameters override the stored ones (`:506-516`), and `blocks[]` holds optimistic content before its PUT lands (`blockEditor.js:678-687`), so parameters taken from it could run a configuration that never saves. Without them the endpoint always runs the committed configuration. The cost is that a parameter stored through the API as a non-string, or under a key with spaces, binds as stored. The table block on the same page re-sends trimmed keys with string values (`blockTable.js:104-112`, `:322-331`), so the two can differ for such a table. The UI writes only trimmed string parameters, so a table edited in the browser never differs. The share page binds the stored values, as its table rendering already does (`share_server.go:741-748`). The docs say so.

  It is fetched at mount, on `mah:block-saved` for that table (`blockEditor.js:772-774`), and once more when Done succeeds. `mah:block-saved` alone is not complete: it is suppressed while a newer edit is pending, and a failed newer save rolls `blocks[]` back with no event (`:749-789`). Done succeeds only once every save has landed (`:410-416`), so the fetch after Done reads the committed configuration. Between a failed save and a successful retry the sheet may show an older configuration's rows; this is accepted. The event fires synchronously, before Alpine's effect would rerun (`:755-773`), so the component reads the table list through a getter (`getTableBlocks()`, passed in like `registerLeaveEditHook`), not through a list cached by the effect.

  Each sheet has a generation counter. Every fetch, unlinking, the table's deletion or switch to manual mode, and `destroy()` advance it, so a late response is dropped. A reload of the grid does not advance it. The reload uses the latest cells the component holds for every linked sheet (manual, and query rows already fetched), and a fetch still in flight applies its rows to the reloaded grid. `savedContent` holds the rewritten 1×1 sheets, so the reload never reads linked cells from it. A failed fetch (a 403 for a scoped viewer, say) leaves the sheet empty and shows the reason. The table block's own Refresh button does not refresh the spreadsheet; reloading the page does. This is a stated limit.
- **No table block with that id in this Note** gives an empty sheet and the message "The table linked as ‘Expenses’ is no longer in this note." No request is ever sent for an id that is not a table block of this Note. The endpoint checks only that the viewer can see the block (`application_context/block_context.go:163-173`), not that it belongs to this Note, so this check is the client's.

**Applying cells.** The component calls `replaceSheetData(id, cells, size)` only when a sheet's key changes. The key is the canonical JSON of the cells and the size, so a table that gains an empty row counts as a change. `replaceSheetData` cancels a pending clipboard cut on the grid (`y11n-spreadsheet.ts:2146-2147`, `:10071-10085`), so a replacement waits for `grid.settle()` and coalesces with any that arrive meanwhile. After a replacement the block refits its height (`fitGridHeight`), because `replaceSheetData` emits no event the height follows (`spreadsheetLoader.js:117-123`).

**Filters are not reapplied by the host.** A replacement changes values that a filter on another sheet may test, and the filter keeps hiding the rows it hid (pi reproduced this, `y11n-spreadsheet.ts:2158-2174`). The host does not call `reapplyFilter()`. It works only on the shown sheet (`:1414-1419`). It adds an undo step. And called while a formula draft is open, it commits the draft and lands the filter on the draft's sheet, which then fails the save parser (pi reproduced this in round 4). A filter is left as it is until the user reapplies it (Ctrl+Alt+L or the toolbar), which is how y11n treats every other change of data. What makes the first view right is the load order below.

**Every load.** At mount the component waits until no linked query table has a fetch in flight, so a fetch superseded by a newer one (a parameter saved meanwhile) waits for the newer one. The wait is capped at 3 seconds. The saved query runs without the request's context (`application_context/query_context.go:56-68`), so a stalled one cannot be cancelled. The callback `scheduleMount` runs checks again: if a fetch started while it was queued (a parameter saved meanwhile), it returns without loading, and the component waits again, within the same 3-second deadline. The wait happens after the import and outside `scheduleMount`, so a slow query never holds the shared mount queue (`spreadsheetLoader.js:82-85`) for other blocks. It stops if `destroy()` runs. While it waits there is no grid, and the leave-edit hook resolves at once (`blockSpreadsheet.js:306-308`), as it does while the import loads. Then all linked cells go to `loadWorkbook` as `sheetCells`. Formulas and stored filters are therefore computed once, with the data, as on the share page, where the rows are embedded. A fetch that fails gives that sheet no cells, and the load goes ahead. A fetch still in flight after 3 seconds fills its sheet when it returns; a stored filter that depends on it may then hide rows until the user reapplies it, which is documented. `loadWorkbook` grows a sheet only to the supplied cell keys (`y11n-spreadsheet.ts:1949-1953`, `cells.ts:36-66`), so a table whose last rows are empty would load shorter than it is. The workbook object passed to the load therefore carries each linked sheet's logical size (`rows + 1` by `max(1, columns)`, or 1 by 1 for a missing table) in place of the stored size. Entering edit mode after a view-mode change reloads the stored workbook (`blockSpreadsheet.js:180-183`) the same way, with the cells the component holds. `createGrid` gains a `sheetCells` option. After every load the component protects the linked sheets (D5), before the mount's save baseline is taken (`:142`).

**A linked sheet stores no layout.** `getWorkbook()` stores a local sheet's `rows` and `cols`, which follow its data, and its frozen panes, column widths and conditional formats. Stored as they are, every table change would change the snapshot. Worse, a table that shrinks makes the snapshot fail `parseWorkbook` (`workbook.ts:454-482`, `:506-525`), so Done would fail, and the serializer silently drops widths past the new size (`workbook-codec.ts:43-45`). And y11n emits no `operation` for a freeze or a resize on a local sheet (`_emitsFor`, `y11n-spreadsheet.ts:5776-5778`), so they would never be saved anyway. So before the parse gate (`blockSpreadsheet.js:240`) and before `comparable()`, the save path rewrites each linked sheet in the snapshot to `rows: 1, cols: 1, cells: {}`, keeping only `id`, `name`, `local`, `meta` and `protection`. The mount baseline goes through the same rewrite. Frozen panes and widths set on a linked sheet last until the page reloads, like a view-mode filter. Conditional formats are already refused on a protected sheet. The docs say so.

The `pagehide` keepalive checks its 60 KiB budget (`blockSpreadsheet.js:323-329`) on the rewritten snapshot, the one it sends, not the raw one, so transient widths on a linked sheet cannot push an ordinary edit over it.

Data changes never save anything on their own: local cells are not in `getWorkbook()`, and the rewritten sheet does not depend on the data.

### D5. Linked sheets are read-only

y11n's local sheets are editable by default. Edits to them are kept only in the viewer's grid and are lost on the next `replaceSheetData` (agent finding 3). Per-cell `readOnly` does not lock empty cells (`:5968-5971`). So each linked sheet is protected with `setSheetProtection(name, { allowFilter: false })`, by name, which is the only form it takes (`y11n-spreadsheet.ts:1693`, `:3394-3402`). Every cell is then locked, including empty ones. Inserting or deleting rows and columns, editing conditional formats, sorting and filtering are refused. Filtering is refused because a filter stores the values it keeps (D1). The tab shows a lock and its accessible name ends in ", protected" (`y11n-sheet-tabs.ts:1192-1200`).

- Protection is stored in the workbook (`workbook-codec.ts:52`) and fires `protection-change`, not `operation`.
- After **every** load (mount, and the reload on entering edit mode), the component protects every linked sheet whose protection differs, for example one written through the API. At mount it does this before it computes the save baseline (`blockSpreadsheet.js:142`), so a mount never looks like an edit.
- Renaming, moving and deleting a linked tab stay possible, and are saved, because they emit `operation` with `source: 'user'`. Deleting the tab removes the link. None of these, and no link, can be undone: y11n's programmatic `addSheet`, rename and removal take no undo step (`y11n-spreadsheet.ts:1587-1632`). Ctrl+Z right after linking undoes the edit made before the link and leaves the link in place. The docs say so.

### D6. Linking in edit mode

The spreadsheet block gets a "Link a table" control above the grid, shown in edit mode only. It sits inside the element that is `inert` while Done runs (`blockEditor.tpl:342`), and the action also returns at once while `_leavingEditMode` is set. Without both, a link could land after the spreadsheet's leave-edit hook had flushed, while Done still waited on another block (`blockEditor.js:373-416`). The control is a disclosure button that opens a list of buttons, one per table block of this Note that this workbook does not link yet. A table is labelled by its order among the Note's tables and its columns, for example "Table 2: Item, Month, Amount (12 rows)", or "Table 3: saved query" for a query table. With no unlinked table, or when the workbook's structure is protected (`protection.structure`, which blocks the user's tab actions but not a programmatic `addSheet`, `y11n-spreadsheet.ts:3930-3992`), the button is disabled and says why.

Picking a table:

1. `await grid.settle()`, with the control busy meanwhile, because y11n inserts a sheet during a progressive paste but refuses to activate it (`y11n-spreadsheet.ts:3451-3453`, `:3659-3675`). Then `const name = grid.addSheet(name, { local: true, meta, activate: true })`. `addSheet` returns the sheet's **name** (`y11n-spreadsheet.ts:1587-1605`); its id comes from `grid.getSheetId(name)`. The default name is "Table N", made unique with y11n's name rules. The user renames it from the tab (double-click or F2), like any sheet.
2. `replaceSheetData(id, cells, size)` and `setSheetProtection(name, { allowFilter: false })`. A query table's sheet starts empty and fills in when its fetch returns (D4).
3. Count it as an edit. `addSheet` from code emits `operation` with `source: 'programmatic'`, which the save controller ignores (`blockSpreadsheet.js:208-209`, agent finding 4). So the component bumps `editRevision` and starts the debounce itself, through the same path `_onChange` uses.
4. Focus moves to the grid, now showing the new sheet, and a polite live region says "Linked Table 2 as the sheet ‘Table 2’." A refusal (past 64 sheets, `addSheet` throws) leaves focus on the option, which is never disabled while a link runs, and shows y11n's message. After the grid settles the action checks again that the table is still in the Note and not linked.

Below the grid, in both modes, a short list names each linked sheet and its table ("Expenses: Table 2"), with the missing-table and truncation messages from D3 and D4. Screen-reader users get the link without having to infer it from a lock icon.

### D7. Share page

`server/share_server.go` already computes each table block's rows for the share page: manual content is normalized (`:740`), and query data is run as the share does today (`:748`, `application_context/block_reference_scope.go:85-111`). A second pass over the built blocks gives each spreadsheet block `TablesJSON`: `{ "<tableBlockId>": {kind, columns, rows, totalRows, totalColumns} }`, each row an array of its declared columns' values in order (so a row is read the same whatever its stored shape), where `kind` is `"manual"` or `"query"`, because D3 reads the same string differently for each (`"00123"` is a number in a manual table and text in a query's rows). It has an entry for each id its workbook links that is a table block of the same Note. It has no entry for any other id. Each column is projected to `{id, label}` and each row to the declared column ids, because a manual table can hold keys the page never rendered (`models/block_types/table.go:10-16`; `share_server.go:535-545` keeps whole column objects; `sharedBlock.tpl:83-95` reads only `id` and `label`), and they must not start shipping. The payload is capped as in D3 and carries `totalRows` and `totalColumns`, so the share page shows the same truncation message as the note page. Values are already in their display form: D3's rules for manual values are applied on the server too (an object or array cell is sent as `null`, a non-string label as `""`, numbers keep their text), and query values come from `tableBlockDisplayValue`. After the Work 5 review the payload sends the column labels only (no ids), reads content keys by exact name (a `"Rows"` key the renderers ignore is not sent), and sends no rows for a table without columns. `sharedBlock.tpl` renders it as `data-spreadsheet-tables="{{ block.TablesJSON }}"`, escaped the same way as `ContentJSON` (`:106`). `mountSharedSpreadsheets` converts it with `tableToSheetCells` into `sheetCells`, sets each linked sheet's logical size in the workbook it loads (as D4 does, since `sheetCells` alone loses trailing empty rows), and protects the linked sheets.

**Disclosure.** Nothing new reaches the share page. One difference is accepted: the share table prints a float through pongo2's `%f` (six decimals, `51.123457`), while the sheet gets the stored value (`51.123456789`), as the note page's table and sheet already do. The value is the one shown; only the rounding differs. The linked tables are blocks of the shared Note, and the page already shows exactly those columns and rows. A query table the share cannot run gives an empty sheet, as its table block shows no rows.

### D8. Group export and import keep the links

An archive's note blocks carry no ids (`archive/manifest.go:210-215`), and import creates new ones, so a link would point at nothing, or by chance at a different block.

- `NoteBlockPayload` gains `SourceID uint json:"source_id,omitempty"`, written on export (`groupio/export_context.go:1670`). Older readers ignore the field, so `schema_version` stays 1. They do not ignore a linked sheet, though: their validator rejects `local: true` (`spreadsheet.go:171-181`), so an older version skips such a spreadsheet block on create, or refuses a replace (`apply_import.go:2795-2805`). Archives with linked spreadsheets therefore need this version or later to import. The docs say so.
- On import (`groupio/apply_import.go:2085`, and the replace path at `:2689`), once a Note's blocks are created, each spreadsheet block's links are rewritten inside the same transaction. A link is rewritten to a new id only when its source id names exactly one block of that Note in the archive, that block is a `table`, and it was inserted (not skipped). Every other link (dangling at export, an archive older than this change, a duplicated or non-table source id, a skipped table) turns into an ordinary empty sheet: `local`, the link `meta` and its protection are removed, and the name stays, so formulas still find a sheet. The import warns about each block whose links it turned into plain sheets. Import never keeps an old id, which could happen to match a block on this instance.
- The rewritten content is validated like any import. A rewrite can lengthen it (id `1` becomes `100`), so a workbook exported at exactly 1 MiB could fail the cap. If the rewritten content fails validation on size alone, that block's links are turned into plain sheets instead, which only shortens it, and the import reports it.
- Pre-existing, not changed here: a query table's `queryId` is copied verbatim into the archive (`export_context.go:1669-1675`), so on another instance it can name a different saved query. A linked sheet inherits this from its table.

### D9. Non-finite query values (a pre-existing bug, fixed here)

SQLite returns `1e999` as infinity. `tableBlockDisplayValue` passes it through (`block_api_handlers.go:430-445`), and JSON cannot encode it. The table endpoint therefore answers 200 with an empty body (`:534-546`), and the table block shows nothing at all, not even its finite values. `tableBlockDisplayValue` now turns a non-finite float into the text `Infinity`, `-Infinity` or `NaN`, as JavaScript would print it. A `time.Time` outside years 0 to 9999 (PostgreSQL's `DATE '10000-01-01'`) has the same effect, because `time.Time.MarshalJSON` refuses it, so it becomes its `String()` text, which is how the share table prints it today. Times inside that range are unchanged. That fixes the table block, the linked sheet and the share payload in one place.

## Work

Test-first: each Work's tests are written and seen failing before its code.

### Work 1. ADR and validator (Go)

- [x] `docs/adr/0014-spreadsheet-links-table-blocks-as-local-sheets.md` (D1, D2, D5, D7, D8). `GLOSSARY.md`: "Linked sheet".
- [x] Red: `models/block_types/spreadsheet_test.go`. These pass: a local sheet with a link and `cells: {}`; one with no `cells`. These fail: a local sheet with no meta, with `tableBlockId` `0`, `-1`, `1.5`, `"3"` or `2^53`, with `TableBlockId` only, with `Mahresources` only, with cells, with `rows: 2` or `cols: 2`, or with a `filter`, `frozenRows`, `frozenCols`, `colWidths` or `conditionalFormats`. A non-local sheet with link meta passes, because it is an ordinary sheet carrying data.
- [x] Green: `spreadsheet.go`.

### Work 2. Export and import (Go)

- [x] Red: `groupio/apply_import_linked_sheets_test.go`. A note with a manual table and a spreadsheet linking it round-trips, and the imported link names the new table id. Under the replace policy, the same. A dangling link imports as a non-local sheet with the same name. So do a link to a source id that two blocks share, a link to a non-table block, and a link to a table skipped on import. An archive without `source_id` imports with its links turned into plain sheets.
- [x] Green: `archive/manifest.go`, `export_context.go`, `apply_import.go`.
- [x] Red, then green (D9): a `block_api_handlers` test in which the table query endpoint for `SELECT 1e999 AS a, 42 AS b` returns `Infinity` and `42`, and a Postgres test for `DATE '10000-01-01'`.
- [x] Import: a workbook at the 1 MiB cap whose remap lengthens it imports with its links as plain sheets and a report entry.

### Work 3. Conversion (JS)

- [x] Red: `src/components/linkedTables.test.ts` (Vitest). Cover labels as row 0, a label `TRUE` staying text; manual `"1200"` as a number; manual `1,200`, `15%`, `$3.50` and `2026-01-05` as numbers with their formats, as typing gives them; a table mixing array and object rows; manual `"=1+1"` as text `=1+1`; `=a"b` read back exactly; query `"00123"`, `"TRUE"` and `"=x"` as text; query `12` as a number; `true` as TRUE; `null` and `""` left out; an object as its JSON text; a manual numeric value (API-written, not a string); a manual object cell and a numeric label as empty; a row key no column declares, ignored; legacy array rows; zero columns; an `=` text whose quotes double it past 8,192 characters (`=` and 5,000 quotes); the 250,000-cell cap and its row count. Values are checked against the real y11n engine (`HeadlessWorkbook` from `y11n-spreadsheet/engine`, which Vitest can import), not against a re-implementation.
- [x] Green: `src/components/linkedTables.js`.

### Work 4. Note page (JS + template)

- [x] Red E2E: `e2e/tests/blocks/spreadsheet-linked-tables.spec.ts`:
  - Link a manual table from the control. The tab appears with the table's rows, and `=SUM('Table 1'!C:C)` on Sheet1 shows the total. A table whose last two rows are empty loads at its full height after a reload. After reload, the link, the formula and the value are back. The stored content holds no table rows.
  - Edit a cell in the table: the spreadsheet's total follows without a reload, in edit mode and after Done. Add and delete table rows: the sheet grows and shrinks, and the block's height follows.
  - Shrinking: freeze two rows and widen column E on a linked sheet, then delete the table's rows and its last columns, edit Sheet1 and click Done. Done succeeds with one PUT, and the stored linked sheet is `rows: 1, cols: 1` with no layout keys. Editing the table alone sends no PUT.
  - A query-backed table links, and its sheet shows the query's rows. Changing its parameter refreshes the sheet with the new parameter's rows. The test holds the table's PUT, then releases it, and checks that the sheet waits for it. Edit the parameter to B and let that PUT land while an edit to C is pending; fail C's PUT, then let Done's retry of C succeed: the sheet shows C's rows. Linking a table while its parameter edit's PUT is held runs the saved parameter, and the sheet shows the new one's rows once the PUT lands. Query responses held and released out of order leave the newest one shown.
  - Sheet1 has a stored filter on a column of `=SUM('Table 2'!C:C)` results, keeping the value the query's rows produce. With the query response held, the block stays loading. When it is released, the row shows, on the note page and on the share page.
  - A formula draft on Sheet1 picking a reference on a linked tab, while that tab's rows are replaced: the draft stays on Sheet1, and Done saves it.
  - A manual table with 16,385 columns written through the API links and loads with 16,384 columns and the truncation message.
  - In `e2e/tests/auth/` (the auth fixture, `e2e/fixtures/auth.fixture.ts`): a subtree-confined user opening the note gets an empty linked sheet and the query's refusal message, and no row of the query.
  - Typing into a linked sheet does nothing, the filter command is disabled there, and the tab's accessible name ends in ", protected". Renaming the tab persists (by F2), and formulas follow the rename. Deleting the tab removes the link, and the table is offered again.
  - No linked value is stored: after linking, filtering Sheet1 and freezing the linked sheet, the stored content holds no value of the table, checked on the raw JSON.
  - Delete the table block: the sheet empties and the missing-table message shows. A link whose id is a table of another Note, written through the API, sends no query request and shows the message. An API-written link without protection is protected after load, and still after a view-mode filter on Sheet1 followed by Edit Blocks.
  - A table cell `=1+1` shows as the text `=1+1` in the sheet.
  - Linking sends one PUT. Ctrl+Z after linking does not remove the link.
  - A cut on Sheet1 whose clipboard write is held, while a table edit arrives: the replacement waits, and the paste after it moves the cut cells.
  - A formula draft on Sheet1 picking a range on the linked tab survives a replacement of that tab.
  - Done while a link click is attempted: the control is inert, and no sheet is added.
  - Keyboard: the Link control opens, its options are reached by Tab, Escape closes it and returns focus to the button, and picking a table moves focus to the grid and announces the link. With every table linked the button is disabled and says why.
- [x] Vitest in `blockSpreadsheet-linked.test.ts`, with a fake grid: `replaceSheetData` is called only when cells or size change, and waits for `settle()`; a stale query response is dropped after a newer fetch, unlink, the table's deletion or switch to manual, and `destroy()`, while one in flight across a reload is applied to the reloaded grid; the query request carries only `blockId`; mount waits until no query fetch is in flight, waits for a superseding fetch, gives up after 3 seconds, stops on `destroy()`, and does not hold `scheduleMount`; the reload on entering edit mode passes the held cells and logical sizes; `reapplyFilter` is never called; a query table refetches on `mah:block-saved` and not on a `blocks[]` change; no fetch happens for an id outside the list; linking waits for `settle()` and then bumps the revision and saves once; the mount callback returns without loading when a fetch started while it was queued; the keepalive measures the rewritten snapshot; the snapshot's linked size is rewritten before the parse gate; mount protects unprotected linked sheets before the baseline, so a mount sends no PUT.
- [x] Green: `blockSpreadsheet.js`, `spreadsheetLoader.js` (`createGrid` `sheetCells`), and `blockEditor.tpl` (the effect, the control and the link list).
- [x] Axe: the existing spreadsheet a11y spec gains a note with a linked table, in both modes and with the control open.

### Work 5. Share page

- [x] Red: a Go share-server test. `TablesJSON` holds a linked table of the same Note and leaves out an id that belongs to another Note. A manual row key and a column key beyond `id` and `label` are not in it. A manual object cell is sent as `null`. A capped table carries its totals. Values containing `"><script>` render escaped and decode back to the exact rows. A table over 250,000 cells is capped.
- [x] Red E2E in `spreadsheet-sharing.spec.ts`: a shared note whose spreadsheet sums a linked manual table and a linked query table shows the computed totals, and the linked tab is protected. A manual `00123` reads as the number 123 and a query string `00123` as text, on the same share page. A linked table with two empty trailing rows loads at its full height.
- [x] Green: `share_server.go`, `sharedBlock.tpl`, `mountSharedSpreadsheets`.

### Work 6. Docs

- [x] `docs-site/docs/user-guide/managing-notes.md`: linking a table, what the sheet holds, how values are read (D3), read-only, rename and unlink, and refresh limits.
- [x] `docs-site/docs/api/notes.md`: the local-sheet rule and the link `meta` shape.
- [x] `docs-site/docs/features/note-sharing.md`: linked sheets on share pages.
- [x] `docs-site/docs/features/export-import.md`: `source_id` and link rewriting on import.
- [x] A separate agent checks every claim against the code.

### Work 7. Verification

- [x] Baseline on this branch's start commit before Work 1: Go unit, browser E2E and CLI E2E, each read from its own exit code.
- [x] Finish: `go test --tags 'json1 fts5' ./...`, `cd e2e && npm run test:with-server:all`, Postgres Go and E2E, Vitest, and `./scripts/css-scan-test.sh`.
- [x] pi review of this plan before Work 1, then of each Work as it lands.

## Done when

In edit mode a user can link any table block of the same Note, manual or query-backed, as a named, protected sheet. Formulas over it compute on the note page and the share page, and follow table edits without a reload. The stored workbook holds the link and never the rows. A table cell can never run a formula. A link resolves only to a table of its own Note. Links survive group export and import. Every suite is green on SQLite and Postgres, and the docs describe it.

## Review history

- **Round 1 (pi, gpt-6.2-sol high, 2026-12-04).** Ten findings. Accepted:
  - Filters stored linked values. Linked sheets are now unfilterable, and the validator rejects a filter on a local sheet.
  - A shrinking table broke `parseWorkbook` through frozen panes and widths. The stored size is now normalized.
  - The scoped-guest test was wrong: saved SQL refuses every scoped principal.
  - Query refetches read the configuration before it was saved. They now follow `mah:block-saved`.
  - The link action could run during Done, and replacements cancelled a pending cut.
  - `addSheet` returns a name, links are not undoable, and protection is reapplied after every load.
  - Share rows are projected to their declared columns.
  - Conversion of non-string, oversized and long-formula values.
  - Focus and announcement after linking.
  
  Partly accepted: older readers reject linked sheets, which can't be fixed from this side, so it is documented. The `queryId` mismatch across instances is pre-existing and recorded.
- **Round 2 (pi, gpt-6.2-sol high, 2026-12-04).** Six findings, all accepted:
  - pi reproduced in 2.2.0 that shrinking drops column widths, and that a freeze or resize on a local sheet emits no `operation`. So a linked sheet now stores no layout (D4), and the validator rejects layout keys on local sheets. This also removes the API-written conditional-format rejection.
  - A load grows a sheet only to the supplied keys, so the load now carries the logical size.
  - `mah:block-saved` can miss a rollback, so query sheets also refetch after a successful Done, read the table list through a getter, and advance the generation on every fetch.
  - Share payloads carry the table kind.
  - Two test fixtures were wrong: the quoted sheet name, and the auth fixture for the scoped reader.
  - The formula-length check now applies to the encoded value.
- **Round 3 (pi, gpt-6.2-sol high, 2026-12-04).** Six findings, all accepted:
  - pi reproduced that a filter on another sheet keeps hiding rows after a late replacement. Replacements now reapply filters, at once on the shown sheet and when shown on the others.
  - The rollback test expected a state Done cannot produce. Staleness until the retry is now accepted and tested as such.
  - Columns are capped as well as cells.
  - The sheet's query request sends the table's parameters as the table does.
  - Logical sizes on the share page, and a reload no longer drops a fetch in flight.
  - The validator requires a 1×1 local sheet.
- **Round 4 (pi, gpt-6.2-sol high, 2026-12-04).** Six findings, all accepted:
  - pi reproduced that `reapplyFilter()` during a formula draft lands the filter on the draft's sheet, which the save parser then rejects. The host no longer reapplies filters. Instead the first load waits for linked query rows, so stored filters are computed with the data, and later changes leave filters as y11n leaves them for any edit.
  - Sending the table's parameters could run unsaved ones, and would not trim keys as the table does. The request now sends no parameters, and the stored-type divergence for API-written parameters is documented.
  - Share payloads project columns too, encode non-finite floats as text, and carry their totals for the truncation message.
- **Round 5 (pi, gpt-6.2-sol high, 2026-12-04).** Four findings, all accepted:
  - Manual object cells and non-string labels are now empty cells and are never published.
  - The mount wait is bounded at 3 s, waits for a superseding fetch, and stays outside the mount queue.
  - Infinity in a query result emptied the table endpoint's whole response. This bug was pre-existing; it is now fixed in the shared conversion (D9).
- **Round 6 (pi, gpt-6.2-sol high, 2026-12-04).** Eight findings:
  - Accepted:
    - Manual cells go through y11n's `parseInput`, so `1,200` sums.
    - Rows are read per row shape.
    - The mount callback rechecks for a newer fetch.
    - Linking waits for `settle()`.
    - The keepalive measures the rewritten snapshot.
    - An oversized remap falls back to plain sheets.
    - Out-of-range PostgreSQL dates join D9.
  - Not accepted as a disclosure: the share sheet shows a float's stored digits where the share table rounds to six. The value is the same, and this is now documented.

## Review (implementation, 2026-12-04)

Built on `feat/spreadsheet-table-links`, one commit per Work and per review round.

**Baseline** on the start commit `8df0a2d6` (separate worktree): Go unit, Vitest and build green; browser and CLI E2E 3,111 passed, 5 skipped.

**pi reviews per Work** (gpt-6.2-sol high), each finding fixed with a test unless noted:

- Work 1: the 2^53 limit overflowed `int` on 32-bit builds; ADR 0013/0014 and the glossary overstated what is stored and read. Not accepted: float rounding and duplicate keys (JavaScript reads them the same way), fields y11n rejects that the validator does not check (ADR 0013's rule).
- Work 2: the export test passed vacuously (note and table both had id 1); `source_id` is `uint64`; any time `MarshalJSON` refuses reads as its text; the fallback warning names the validation error. Not accepted: a case-folded `SOURCE_ID` key (it can only remap to a table of the same note), float precision through export (pre-existing #194).
- Work 4: Done before mount did not refetch; a link could land after its table was deleted; an obsolete fetch held the mount wait; a refused link dropped focus; `cellsKey` could collide; a linked value over 32,767 characters could block a save through a filter; two E2E tests could not fail (the inert one now kills a mutant without the leaving guard). Accepted as a limit: a block-list reload during a held table PUT briefly shows the pre-edit linked values.
- Work 5: the share payload published a `"Rows"` key the renderers ignore, a value a duplicate column id hides, the row count of a table without columns, and column ids; numbers past float64 and a manual table whose content says `"kind": "query"` read differently on the two pages; a sheet id `__proto__` lost its cells.
- Round 2 on Works 4 and 5: duplicate ids are resolved before the column cap; a table the share page cannot decode publishes nothing; a replacement queued right after another was lost; deleting a linked query table did not wake the mount wait; the formula limit counts the `=` as `parseWorkbook` does. Not accepted: a column id `__proto__` (the note page's inline literal drops it for the table block too).

- Round 3 (whole branch): a refresh one microtask after the last replacement was still lost (the slot is now cleared in the same microtask as the loop's last check, and the test fails on the old code); the share payload now decodes a manual table exactly as the share page decodes it for its table (a number past float64 is null, the rest still shows); the foreign-table test uses a query table.
- Round 4: a column id `constructor` read an inherited function and stopped the note sheet from mounting; focus after linking waits for the new sheet to render; the filter tests now check that a row the filter does not keep is hidden, and the undo test that the edit before the link is undone. The row-id fix of `e69fb997` used `crypto.randomUUID`, which plain HTTP outside localhost lacks, and wrote an id into a column named `id`: both table views now key a row without an id by its index instead, and content is not changed. Accepted as limits: a failed save that rolls a table back to its query leaves the sheet empty until the next save or Done (as D4 accepts); a number past float64 is blank on the share page and `#NUM!` on the note page (the share page shows no more than its table); a query whose result changes on every run can differ between the table block and its sheet, each of which runs it; a query configuration saved in another tab is picked up at Done or reload.

- Round 5: a typed-input value implying more than 20 decimals (y11n's parser limit) blocked a save once pasted into another sheet, so linked cells cap it at 20; an index key could equal a real row id, so keys are prefixed (`id:` / `idx:`); an empty text column id is kept, as the note page's table keeps it; three tests now check what they name (the refetch test changes the configuration it reads, the stored-filter test checks the filter and its kept values, the share test includes an unlinked table).

- Round 6: the note tag insert now ignores a pair another transaction added meanwhile (`ON CONFLICT DO NOTHING`), since its error now fails the batch; a column without a label is labelled with its id in a shared linked sheet, as the share table's header is; unlinking on import keeps other keys under `meta.mahresources`; the protected-before-baseline unit test now fails when the protection moves after the baseline. Not fixed here, reported: a table column whose id is `id` shares the row's identity, so typing into it re-renders the input (pre-existing). Accepted: an array value in a typed table is an empty cell (D3).

- Round 7: row keys use `JSON.stringify(row.id)`, so the ids `1` and `"1"` no longer collide; the deletion test now deletes the table on the open page. Not accepted, already decided: a shared linked sheet keeps a float's stored digits where the share table prints six decimals (D7); each page's sheet follows that page's own table for an empty column id and for rows of mixed shapes (D3).
- The rounds did not reach two clean passes in a row: rounds 5 to 7 each found a few edge cases (input shapes only the API can write, and weak tests), fixed above. The remaining reports were decisions already taken.

**Pre-existing bugs found and fixed on the way:**

- Infinite and NaN query values, and Postgres dates past 9999, emptied the table query response (D9).
- Manual table rows written without an `id`, the documented API shape, showed as one row (fixed by keying such rows by index).
- Group import wrote a merged or replaced note's tags through a second connection inside the note batch's transaction, waiting the whole SQLite busy timeout per tagged note (about 10 s) and failing unseen (`24fc12f7`).

**TDD.** Works 1, 2, 5 and the fixes above were seen red first. In Work 3 and Work 4 the conversion module and the component were written before their tests; the tests then ran against them and caught real errors in the harness, not in the code. Stated here rather than claimed otherwise.

**Finish** (on `6e096cb9`): Go unit, Vitest (1,517) and the CSS scan pass. Browser and CLI E2E: 3,133 passed, 5 skipped, 3 flaky that passed on retry (two lightbox a11y specs and paste upload, none touching blocks). Postgres Go passes. Postgres E2E: 3,132 passed, 3 flaky; 2 failed, `phase3-sweeps` "Queries: the first item is within one viewport" and `cli-doctest` against an auth-enabled server, and both fail the same way on the start commit `8df0a2d6` (the doctest because the test container's role is a superuser, so saved SQL is disabled).
