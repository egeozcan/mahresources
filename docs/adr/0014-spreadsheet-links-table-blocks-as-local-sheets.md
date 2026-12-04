---
status: accepted
---

# A Spreadsheet block links a Table block of its own Note as a read-only local sheet

A Spreadsheet block can link a Table block of the same Note. The link is a y11n local sheet (`local: true`) whose `meta` is `{"mahresources": {"tableBlockId": <id>}}`. The stored workbook keeps the linked sheet's id, name, protection and that `meta`, and never the table's rows. (A user who filters another sheet on a formula that reads the linked sheet stores the values that filter keeps, as for any filter.) Each time the block renders, the page reads the table and hands its header and rows to the component as the sheet's cells (`loadWorkbook(..., {sheetCells})`, then `replaceSheetData`). Formulas on other sheets refer to it like any sheet: `=SUM('Table 2'!C:C)`.

This narrows [ADR 0013](0013-spreadsheet-block-content-is-the-y11n-workbook.md), which said a spreadsheet "belongs to its Note alone: no entity reads". A link resolves only among the Note's own table blocks, on the note page and on the share page, so a spreadsheet reads no block outside its Note. A query-backed table's sheet gets the rows of that table's saved query, which may read any entity the query names, as the table block itself does. The query runs as the viewer with the table's stored parameters, and a subtree-confined viewer gets no rows. The sheet and the table differ only for a parameter stored through the API as a non-string or under a key with surrounding spaces: the table block sends its parameters as trimmed text, while the sheet's request lets the stored values bind as stored.

## Considered options

- **A custom formula function such as `=TABLE(2)`.** Rejected. Results would have to be arrays or lookups by position, every reference style the component already has (ranges, whole columns, `XLOOKUP`) would need a second spelling, and the component's dependency tracking would not see the table.
- **Copy the table's rows into an ordinary sheet when linking.** Rejected. The copy goes stale on the first table edit, and the workbook would store a second copy of the data.
- **Link every table automatically.** Rejected with the user: unlinked tables stay out of the spreadsheet.

## Consequences

- The validator allows `local: true` only on a sheet that links a table (`tableBlockId` a whole number from 1 to 2^53 - 1). A linked sheet stores `rows: 1`, `cols: 1`, no cells, and no `filter`, frozen panes, column widths or conditional formats. A filter stores the values it keeps, and the others follow the table's size, which changes with every table edit. The browser rewrites linked sheets to that form before every save.
- Linked sheets are protected (`allowFilter: false`) after every load. Typing, sorting, filtering and inserting rows are refused there; renaming, moving and deleting the tab are saved, and deleting the tab removes the link. Adding a link takes no undo step.
- Frozen panes and widths set on a linked sheet last until the page reloads.
- A table edit never saves the spreadsheet. A filter on another sheet is not reapplied when linked data changes; the user reapplies it, as after any edit. The first load waits up to 3 seconds for linked query rows, so stored filters start out computed with the data. Rows that arrive later fill their sheet, and a stored filter that depends on them stays as it was until the user reapplies it.
- The validator has no database, so it cannot check that the id is a table of the same Note. Both pages check it before reading: an id that is not a table block of the Note gives an empty sheet and a message, and sends no request.
- Group export writes each block's `source_id`, and import rewrites each link to the new id of the table it named. A link that cannot be rewritten becomes an ordinary empty sheet. Versions before this one reject a local sheet: importing an archive with linked sheets there skips each such spreadsheet block with a warning when creating a note, and refuses the note's replace.
- A share page embeds each linked table's declared columns and rows, in the form the page already shows them, next to the workbook.
