---
status: accepted
---

# A Spreadsheet block's content is the `y11n-spreadsheet` workbook JSON, stored as-is

[ADR 0014](0014-spreadsheet-links-table-blocks-as-local-sheets.md) narrows this record in two places: a spreadsheet may read the Note's own Table blocks through linked sheets, and a linked sheet is stored rewritten to a fixed form, not as `getWorkbook()` returns it.

A Spreadsheet block is rendered by the `<y11n-spreadsheet>` web component, and its block content is exactly what the component's `getWorkbook()` returns: `{format: "y11n-workbook", version: 1, sheets: [...]}`. Mahresources keeps no format of its own and no translation layer. Sort order, filters, column widths, frozen panes and conditional formats are all part of that document, so the block's `state` is `{}`.

The workbook stores what people typed (raw values and formulas), never computed results. A value is computed in the browser each time the block renders, including on share pages. The component is maintained by the same author as mahresources, and its format is versioned and has host-owned `meta` slots.

## Considered options

- **A mahresources-owned format mapped to and from the component.** Rejected. It would decouple storage from one library, but every feature the component gains (a new format option, conditional formats, defined names) would need a matching field and two converters, and the two schemas would drift.
- **Extend the Table block with a spreadsheet mode.** Rejected. A Table block holds display values and may be query-backed; a third content shape in one type would make both worse.

## Consequences

- The component is adopted under the rules of [ADR 0012](0012-image-comparison-is-y11n-image-compare.md): pinned to an exact version, loaded as its own lazy chunk, gaps fixed upstream first, and tests split between y11n (spreadsheet behavior) and mahresources (integration).
- The Go validator cannot compute anything, and it cannot run the component's `parseWorkbook`. It checks the envelope and the structure of each sheet and cell, and enforces a 1 MiB cap on the serialized content. It allows unknown keys, so additive y11n releases need no mahresources change. The price is that `parseWorkbook` drops fields it does not know, so a field written through the API that the pinned y11n does not know is erased by the next save from the browser. If the component cannot load a stored workbook, the block shows the reason and never saves over it.
- Computing a workbook runs in the reader's browser, and anyone who can edit a Note can write one. The component therefore runs with a calculation budget, so an expensive workbook ends with error values instead of freezing the tab. The budget is checked between cells and inside formulas, not inside a single built-in function, so one cell can overrun it by one call.
- Filters and column widths changed while viewing are never saved: the stored workbook is what the editors last saved, not what a reader last looked at.
- A future `y11n-workbook` version 2 needs a migration of stored blocks, or a validator that accepts both versions.
- Computed values exist only in a browser. Search, MRQL, templates and the share page's server-side render cannot see them.
- Two editors of one block overwrite each other's whole workbook (last write wins), as with every block type.
