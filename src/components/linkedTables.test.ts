/**
 * Linked sheets (ADR 0014, plan D3): how a Table block becomes a sheet's
 * cells. Every value is checked against the real y11n engine, by computing a
 * workbook whose local sheet gets the cells, not against a re-implementation.
 */
import { describe, it, expect } from 'vitest';
import { HeadlessWorkbook, literalCell, parseInput } from 'y11n-spreadsheet/engine';
import {
  MAX_LINKED_CELLS,
  MAX_LINKED_COLUMNS,
  cellsKey,
  linkedTableId,
  storedWorkbook,
  tableToSheetCells,
  truncationMessage,
  withLinkedSizes,
} from './linkedTables.js';

const y11n = { literalCell, parseInput };

/** Compute `table` as linked sheet "T" and return the headless workbook. */
function compute(table: any, formulas: Record<string, string> = {}) {
  const result = tableToSheetCells(table, y11n);
  const cells: Record<string, { rawValue: string }> = {};
  for (const [key, f] of Object.entries(formulas)) cells[key] = { rawValue: f };
  const workbook = withLinkedSizes(
    {
      format: 'y11n-workbook',
      version: 1,
      sheets: [
        { id: 's1', name: 'Sheet1', rows: 10, cols: 5, cells },
        { id: 't', name: 'T', rows: 1, cols: 1, cells: {}, local: true, meta: { mahresources: { tableBlockId: 3 } } },
      ],
    },
    { t: result.size }
  );
  const wb = HeadlessWorkbook.load(workbook, { sheetCells: { t: result.cells as any } });
  return { wb, result };
}

/** What cell `ref` of the linked sheet holds: its type and value. */
function read(table: any, ref: string) {
  const { wb } = compute(table);
  const cell = wb.cell('t', ref);
  return cell && { type: cell.type, value: cell.value, display: cell.display };
}

const manual = (rows: any[], columns: any[] = [{ id: 'a', label: 'A' }]) => ({ columns, rows });
const query = (rows: any[], columns: any[] = [{ id: 'col_0', label: 'v' }]) => ({ kind: 'query', columns, rows });

describe('tableToSheetCells', () => {
  it('puts the labels in row 0 as text, TRUE included', () => {
    const t = manual([], [{ id: 'a', label: 'Item' }, { id: 'b', label: 'TRUE' }, { id: 'c', label: '00123' }]);
    expect(read(t, 'A1')).toMatchObject({ type: 'text', value: 'Item' });
    expect(read(t, 'B1')).toMatchObject({ type: 'text', value: 'TRUE' });
    expect(read(t, 'C1')).toMatchObject({ type: 'text', value: '00123' });
  });

  it('reads a manual number as a number', () => {
    expect(read(manual([{ a: '1200' }]), 'A2')).toMatchObject({ type: 'number', value: 1200 });
  });

  it('reads manual typed input as typing does, with its format', () => {
    expect(read(manual([{ a: '1,200' }]), 'A2')).toMatchObject({ type: 'number', value: 1200, display: '1,200' });
    expect(read(manual([{ a: '15%' }]), 'A2')).toMatchObject({ type: 'number', value: 0.15, display: '15%' });
    expect(read(manual([{ a: '$3.50' }]), 'A2')).toMatchObject({ type: 'number', value: 3.5, display: '$3.50' });
    expect(read(manual([{ a: '2026-01-05' }]), 'A2')).toMatchObject({ type: 'number', display: '2026-01-05' });
    const { wb } = compute(manual([{ a: '1,200' }, { a: '15%' }, { a: '7' }]), { '0:0': '=SUM(T!A:A)' });
    expect(wb.cell('s1', 'A1')?.value).toBe(1207.15);
  });

  it('keeps a manual formula as text: a table cell never runs one', () => {
    expect(read(manual([{ a: '=1+1' }]), 'A2')).toMatchObject({ type: 'text', value: '=1+1' });
    expect(read(manual([{ a: '=a"b' }]), 'A2')).toMatchObject({ type: 'text', value: '=a"b' });
  });

  it('reads each row by its own shape', () => {
    const t = { columns: [{ id: 'a', label: 'A' }, { id: 'b', label: 'B' }], rows: [['1', '2'], { a: '3', b: '4' }] };
    const { wb } = compute(t, { '0:0': '=SUM(T!A2:B3)' });
    expect(wb.cell('s1', 'A1')?.value).toBe(10);
  });

  it('reads legacy string columns and array rows', () => {
    const t = { columns: ['Item', 'Amount'], rows: [['Rent', '900'], ['Food', '300']] };
    expect(read(t, 'A1')).toMatchObject({ value: 'Item' });
    const { wb } = compute(t, { '0:0': '=SUM(T!B:B)' });
    expect(wb.cell('s1', 'A1')?.value).toBe(1200);
  });

  it('keeps query text as text, and query numbers and booleans typed', () => {
    expect(read(query([{ col_0: '00123' }]), 'A2')).toMatchObject({ type: 'text', value: '00123' });
    expect(read(query([{ col_0: 'TRUE' }]), 'A2')).toMatchObject({ type: 'text', value: 'TRUE' });
    expect(read(query([{ col_0: '=x' }]), 'A2')).toMatchObject({ type: 'text', value: '=x' });
    expect(read(query([{ col_0: 12 }]), 'A2')).toMatchObject({ type: 'number', value: 12 });
    expect(read(query([{ col_0: true }]), 'A2')).toMatchObject({ type: 'boolean', value: true });
    expect(read(query([{ col_0: { a: 1 } }]), 'A2')).toMatchObject({ type: 'text', value: '{"a":1}' });
  });

  it('leaves null and empty text out', () => {
    const { result } = compute(query([{ col_0: null }, { col_0: '' }]));
    expect([...result.cells.keys()]).toEqual(['0:0']);
    const m = tableToSheetCells(manual([{ a: '' }, { a: null }]), y11n);
    expect([...m.cells.keys()]).toEqual(['0:0']);
  });

  it('reads an API-written manual number as a number, and drops a manual object and a numeric label', () => {
    expect(read(manual([{ a: 42 }]), 'A2')).toMatchObject({ type: 'number', value: 42 });
    expect(read(manual([{ a: { secret: 'x' } }]), 'A2')).toBeNull();
    expect(read(manual([{ a: ['x'] }]), 'A2')).toBeNull();
    expect(read(manual([], [{ id: 'a', label: 7 }]), 'A1')).toBeNull();
  });

  it('reads only a row\'s own keys: a column named constructor is empty', () => {
    expect(read(manual([{}], [{ id: 'constructor', label: 'C' }]), 'A2')).toBeNull();
    expect(read(manual([{ constructor: '5' }], [{ id: 'constructor', label: 'C' }]), 'A2')).toMatchObject({ value: 5 });
  });

  it('caps the decimals typed input implies at the 20 y11n saves', () => {
    const r = tableToSheetCells(manual([{ a: '1,200.000000000000000000000' }]), y11n);
    expect(r.cells.get('1:0').format.numberFormat.decimals).toBe(20);
  });

  it('keeps an empty text column id, as the note page table reads it', () => {
    expect(read(manual([{ '': '10', col_0: '99' }], [{ id: '', label: 'Amount' }]), 'A2')).toMatchObject({ value: 10 });
  });

  it('ignores a row key no column declares', () => {
    const r = tableToSheetCells(manual([{ a: '1', hidden: 'secret' }]), y11n);
    expect([...r.cells.values()].map((c: any) => c.rawValue)).not.toContain('secret');
    expect(r.size).toEqual({ rows: 2, cols: 1 });
  });

  it('gives a table without columns an empty 1 x 1 sheet: it renders nothing, not even its row count', () => {
    const r = tableToSheetCells({ columns: [], rows: [{}, {}] }, y11n);
    expect(r.cells.size).toBe(0);
    expect(r.size).toEqual({ rows: 1, cols: 1 });
    expect(r.totalRows).toBe(0);
  });

  it('reads an array row as the table renders it: a later column of the same id wins', () => {
    const t = { columns: [{ id: 'a', label: 'A' }, { id: 'a', label: 'B' }], rows: [['hidden', 'shown']] };
    expect(read(t, 'A2')).toMatchObject({ value: 'shown' });
    expect(read(t, 'B2')).toMatchObject({ value: 'shown' });
  });

  it('resolves a duplicate column id over every column, also past the column cap', () => {
    const columns = Array.from({ length: MAX_LINKED_COLUMNS + 1 }, (_, i) => ({ id: i === 0 || i === MAX_LINKED_COLUMNS ? 'a' : `c${i}`, label: 'x' }));
    const row = Array.from({ length: MAX_LINKED_COLUMNS + 1 }, (_, i) => (i === 0 ? 'hidden' : i === MAX_LINKED_COLUMNS ? 'shown' : ''));
    const r = tableToSheetCells({ columns, rows: [row] }, y11n);
    expect(r.cells.get('1:0').rawValue).toBe('shown');
  });

  it('reads a share payload: label columns and array rows', () => {
    const t = { kind: 'query', columns: ['code', 'n'], rows: [['00123', 42]] };
    expect(read(t, 'A1')).toMatchObject({ value: 'code' });
    expect(read(t, 'A2')).toMatchObject({ type: 'text', value: '00123' });
    expect(read(t, 'B2')).toMatchObject({ type: 'number', value: 42 });
  });

  it('keeps trailing empty rows in the size', () => {
    const { wb, result } = compute(manual([{ a: '1' }, { a: '' }, { a: '' }]));
    expect(result.size).toEqual({ rows: 4, cols: 1 });
    expect(wb.sheets.find((s) => s.id === 't')?.rows).toBe(4);
  });

  it('gives #VALUE! to text whose doubled quotes pass the formula limit', () => {
    const text = '=' + '"'.repeat(5000);
    expect(literalCell(text).rawValue.length).toBeGreaterThan(8193);
    expect(read(manual([{ a: text }]), 'A2')).toMatchObject({ type: 'error', display: '#VALUE!' });
    expect(read(manual([{ a: '=' + 'x'.repeat(8189) }]), 'A2')).toMatchObject({ type: 'error', display: '#VALUE!' });
    const short = '=' + '"'.repeat(4000);
    expect(read(manual([{ a: short }]), 'A2')).toMatchObject({ type: 'text', value: short });
  });

  it('gives #VALUE! to a value longer than 32,767 characters, which a filter could not store', () => {
    expect(read(manual([{ a: 'x'.repeat(32768) }]), 'A2')).toMatchObject({ type: 'error', display: '#VALUE!' });
    expect(read(query([{ col_0: 'x'.repeat(32768) }]), 'A2')).toMatchObject({ type: 'error', display: '#VALUE!' });
    expect(read(manual([{ a: 'x'.repeat(32767) }]), 'A2')).toMatchObject({ type: 'text' });
  });

  it('caps the cells at 250,000 and says how many rows it shows', () => {
    const columns = Array.from({ length: 10 }, (_, i) => ({ id: `c${i}`, label: `C${i}` }));
    const row = Object.fromEntries(columns.map((c) => [c.id, '1']));
    const r = tableToSheetCells({ columns, rows: Array.from({ length: 30000 }, () => row) }, y11n);
    expect(r.shownRows).toBe(MAX_LINKED_CELLS / 10 - 1);
    expect(r.totalRows).toBe(30000);
    expect(r.cells.size).toBe(MAX_LINKED_CELLS);
    expect(truncationMessage('Expenses', r)).toBe('‘Expenses’ shows the first 24999 rows of its table.');
  });

  it('caps the columns at 16,384', () => {
    const columns = Array.from({ length: MAX_LINKED_COLUMNS + 1 }, (_, i) => ({ id: `c${i}`, label: 'x' }));
    const r = tableToSheetCells({ columns, rows: [] }, y11n);
    expect(r.size.cols).toBe(MAX_LINKED_COLUMNS);
    expect(r.totalColumns).toBe(MAX_LINKED_COLUMNS + 1);
    expect(truncationMessage('T', r)).toContain('first 16384 columns');
  });

  it('takes the totals a share payload carries', () => {
    const r = tableToSheetCells({ kind: 'query', columns: [{ id: 'col_0', label: 'v' }], rows: [{ col_0: 1 }], totalRows: 9 }, y11n);
    expect(truncationMessage('T', r)).toBe('‘T’ shows the first 1 rows of its table.');
    expect(truncationMessage('T', tableToSheetCells(manual([{ a: '1' }]), y11n))).toBe('');
  });
});

describe('cellsKey', () => {
  it('tells apart values that contain what a separator would be', () => {
    const m = '\u0000\u00011:1\u0000';
    const k = (rows: string[][]) => cellsKey(tableToSheetCells({ columns: ['a', 'b'], rows }, y11n));
    expect(k([['left', 'mid' + m + 'right']])).not.toBe(k([['left' + m + 'mid', 'right']]));
  });

  it('changes with a value, a format or the size, and only then', () => {
    const k = (t: any) => cellsKey(tableToSheetCells(t, y11n));
    expect(k(manual([{ a: '1' }]))).toBe(k(manual([{ a: '1' }])));
    expect(k(manual([{ a: '1' }]))).not.toBe(k(manual([{ a: '2' }])));
    expect(k(manual([{ a: '1' }]))).not.toBe(k(manual([{ a: '1' }, { a: '' }])));
    expect(k(manual([{ a: '1200' }]))).not.toBe(k(manual([{ a: '1,200' }])));
  });
});

describe('linkedTableId', () => {
  it('reads only a local sheet with a whole positive id', () => {
    expect(linkedTableId({ local: true, meta: { mahresources: { tableBlockId: 3 } } })).toBe(3);
    expect(linkedTableId({ meta: { mahresources: { tableBlockId: 3 } } })).toBeNull();
    expect(linkedTableId({ local: true, meta: { mahresources: { tableBlockId: '3' } } })).toBeNull();
    expect(linkedTableId({ local: true, meta: { mahresources: { tableBlockId: 0 } } })).toBeNull();
    expect(linkedTableId({ local: true })).toBeNull();
  });
});

describe('storedWorkbook', () => {
  it('stores a linked sheet at 1 x 1 with no cells or layout, keeping its name, meta and protection', () => {
    const wb = {
      format: 'y11n-workbook',
      version: 1,
      sheets: [
        { id: 's1', name: 'Sheet1', rows: 5, cols: 5, cells: { '0:0': { rawValue: 'x' } }, frozenRows: 1 },
        {
          id: 't', name: 'Expenses', rows: 40, cols: 6, cells: {}, local: true, frozenRows: 2, colWidths: { 4: 200 },
          conditionalFormats: [], protection: { allowFilter: false }, meta: { mahresources: { tableBlockId: 3 }, other: 1 },
        },
      ],
    };
    const out = storedWorkbook(wb);
    expect(out.sheets[0]).toBe(wb.sheets[0]);
    expect(out.sheets[1]).toEqual({
      id: 't', name: 'Expenses', rows: 1, cols: 1, cells: {}, local: true,
      protection: { allowFilter: false }, meta: { mahresources: { tableBlockId: 3 }, other: 1 },
    });
  });
});
