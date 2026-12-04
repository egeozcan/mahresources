// src/components/linkedTables.js
//
// Linked sheets (ADR 0014): a Spreadsheet block shows a Table block of its own
// Note as a read-only y11n local sheet. The workbook stores only the link,
// `meta.mahresources.tableBlockId`; the page turns the table into the sheet's
// cells each time it renders. Shared by the note page and the share page.
//
// Nothing here imports y11n: the main bundle must not pull in the lazily loaded
// package, so `literalCell` and `parseInput` are passed in from it.

/** y11n's sheet maxima, less the header row (`workbook.ts` limits) */
export const MAX_LINKED_COLUMNS = 16384;
export const MAX_LINKED_ROWS = 1048575;
/** y11n's stored cells per sheet, which `sheetCells` is not checked against */
export const MAX_LINKED_CELLS = 250000;
/** y11n's longest formula, without the `=` (`parser.ts` MAX_FORMULA_LENGTH) */
const MAX_FORMULA_LENGTH = 8192;
/** y11n's longest value: a filter keeping a longer one would make the workbook fail to parse */
const MAX_VALUE_LENGTH = 32767;
/** The protection every linked sheet gets: no filter, which would store the values it keeps */
export const LINKED_PROTECTION = Object.freeze({ allowFilter: false });

/** The table block id a workbook sheet links, or null when it is not a linked sheet. */
export function linkedTableId(sheet) {
  if (!sheet || sheet.local !== true) return null;
  const id = sheet.meta?.mahresources?.tableBlockId;
  return Number.isSafeInteger(id) && id >= 1 ? id : null;
}

/**
 * The table's columns as `{id, label}`, read as the table renderers read them:
 * a string column is its label with the id `col_<index>`; an object column
 * keeps its id (or gets that one) and its label when the label is text.
 */
function readColumns(columns) {
  if (!Array.isArray(columns)) return [];
  return columns.map((col, i) => {
    if (typeof col === 'string') return { id: `col_${i}`, label: col };
    // A text id is kept as the note page's table keeps it, even an empty one
    const id = col && typeof col === 'object' && typeof col.id === 'string' ? col.id : `col_${i}`;
    const label = col && typeof col === 'object' && typeof col.label === 'string' ? col.label : '';
    return { id, label };
  });
}

/**
 * One cell of a row, by the row's own shape: an object by column id, an array
 * as the table renders it, as an object of the columns' ids (`last`: a later
 * column of the same id wins).
 */
function rowValue(row, col, last) {
  if (Array.isArray(row)) return row[last.get(col.id)];
  // Own keys only: a column named `constructor` must not read Object.prototype's
  if (row && typeof row === 'object' && Object.prototype.hasOwnProperty.call(row, col.id)) return row[col.id];
  return undefined;
}

function clampDecimals(numberFormat) {
  return typeof numberFormat?.decimals === 'number' && numberFormat.decimals > 20 ? { ...numberFormat, decimals: 20 } : numberFormat;
}

/**
 * Cells for one value, or null for an empty cell.
 *
 * A query value keeps its JSON type through `literalCell`: text stays text
 * (`00123`, `TRUE`, `=A1`), a number stays a number. A manual cell is read as
 * if typed into the grid (`1,200`, `15%`, `2026-01-05` become numbers with a
 * format), except text starting with `=`, which is kept as text: a table cell
 * never runs a formula. A manual object or array is empty, as neither table
 * renderer shows it.
 */
function cellFor(value, manual, { literalCell, parseInput }) {
  let cell;
  if (manual && typeof value === 'string') {
    if (value === '') return null;
    const parsed = parseInput(value);
    // y11n's parser takes at most 20 decimals, which typed input can exceed
    if (parsed) cell = { rawValue: parsed.value, format: { numberFormat: clampDecimals(parsed.numberFormat) } };
    else if (value.startsWith('=')) cell = literalCell(value);
    else cell = { rawValue: value };
  } else if (value !== null && typeof value === 'object') {
    if (manual) return null;
    cell = literalCell(JSON.stringify(value));
  } else if (value === undefined || typeof value === 'function') {
    return null;
  } else {
    cell = literalCell(value);
  }
  if (cell.rawValue === '') return null;
  // `literalCell` doubles every quote: past y11n's limit the formula would not parse
  // Counted with the `=`, as parseWorkbook counts a stored formula: one copied into another sheet must still save
  if (cell.rawValue.startsWith('=') && cell.rawValue.length > MAX_FORMULA_LENGTH) return { rawValue: '#VALUE!' };
  if (cell.rawValue.length > MAX_VALUE_LENGTH) return { rawValue: '#VALUE!' };
  return cell;
}

/**
 * The cells of a linked sheet for a table: row 0 holds the column labels, each
 * row of the table follows in stored order (its view sort is a display
 * preference). Only the declared columns are read.
 *
 * @param {{ kind?: 'manual' | 'query', columns?: any[], rows?: any[], totalRows?: number, totalColumns?: number }} table
 *   A manual table's content, or `{kind: 'query', columns, rows}` from the table query.
 *   The share page's payload is already capped and carries the totals.
 * @param {{ literalCell: Function, parseInput: Function }} y11n - from the loaded package
 * @returns {{ cells: Map<string, any>, size: { rows: number, cols: number },
 *   shownRows: number, totalRows: number, shownColumns: number, totalColumns: number }}
 */
export function tableToSheetCells(table, y11n) {
  const manual = table?.kind !== 'query';
  const allColumns = readColumns(table?.columns);
  const allRows = Array.isArray(table?.rows) ? table.rows : [];
  const totalColumns = Math.max(allColumns.length, Number(table?.totalColumns) || 0);
  const totalRows = allColumns.length ? Math.max(allRows.length, Number(table?.totalRows) || 0) : 0;

  const columns = allColumns.slice(0, MAX_LINKED_COLUMNS);
  const width = Math.max(1, columns.length);
  const rowCap = Math.min(MAX_LINKED_ROWS, Math.floor(MAX_LINKED_CELLS / width) - 1);
  // A table with no columns renders nothing, not even how many rows it has
  const rows = columns.length ? allRows.slice(0, rowCap) : [];
  // Over every column, as the table renders it, before the cap
  const last = new Map(allColumns.map((col, i) => [col.id, i]));

  const cells = new Map();
  const put = (r, c, cell) => {
    if (cell) cells.set(`${r}:${c}`, { displayValue: '', type: 'text', ...cell });
  };
  columns.forEach((col, c) => put(0, c, col.label === '' ? null : cellFor(col.label, false, y11n)));
  rows.forEach((row, r) => {
    columns.forEach((col, c) => put(r + 1, c, cellFor(rowValue(row, col, last), manual, y11n)));
  });

  return {
    cells,
    size: { rows: rows.length + 1, cols: width },
    shownRows: rows.length,
    totalRows,
    shownColumns: columns.length,
    totalColumns,
  };
}

/** The message for a sheet that shows only part of its table, or ''. */
export function truncationMessage(sheetName, result) {
  if (result.shownRows >= result.totalRows && result.shownColumns >= result.totalColumns) return '';
  if (result.shownColumns < result.totalColumns) {
    return `‘${sheetName}’ shows the first ${result.shownColumns} columns and ${result.shownRows} rows of its table.`;
  }
  return `‘${sheetName}’ shows the first ${result.shownRows} rows of its table.`;
}

/**
 * A key that changes whenever the cells or the size change: replacing a
 * sheet's data costs a recalculation, so it is done only then.
 */
export function cellsKey(result) {
  return JSON.stringify([result.size, [...result.cells].map(([key, cell]) => [key, cell.rawValue, cell.format ?? null])]);
}

/**
 * A workbook as it is stored: each linked sheet keeps only its id, name,
 * `local`, `meta` and protection, at 1 x 1 with no cells. Its size, frozen
 * panes, widths and conditional formats follow the table's data (and a shrink
 * would make the workbook fail to parse), and y11n emits no change for them on
 * a local sheet, so a linked sheet stores none (ADR 0014).
 */
export function storedWorkbook(workbook) {
  if (!Array.isArray(workbook?.sheets) || !workbook.sheets.some((s) => linkedTableId(s) !== null)) return workbook;
  return {
    ...workbook,
    sheets: workbook.sheets.map((sheet) => {
      if (linkedTableId(sheet) === null) return sheet;
      const out = { id: sheet.id, name: sheet.name, rows: 1, cols: 1, cells: {}, local: true };
      if (sheet.protection) out.protection = sheet.protection;
      out.meta = sheet.meta;
      return out;
    }),
  };
}

/**
 * A copy of a stored workbook for loading: each linked sheet takes the
 * logical size its table gives it (`sizes` by sheet id, 1 x 1 when absent).
 * `loadWorkbook` grows a sheet only to the cells it is given, so trailing
 * empty rows would otherwise be lost.
 */
export function withLinkedSizes(workbook, sizes) {
  if (!Array.isArray(workbook?.sheets)) return workbook;
  return {
    ...workbook,
    sheets: workbook.sheets.map((sheet) => {
      if (linkedTableId(sheet) === null) return sheet;
      const size = sizes[sheet.id] ?? { rows: 1, cols: 1 };
      return { ...sheet, rows: size.rows, cols: size.cols, cells: {} };
    }),
  };
}
