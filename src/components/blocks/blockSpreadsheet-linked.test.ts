// @vitest-environment happy-dom
/**
 * Linked sheets in the Spreadsheet block (ADR 0014; plan
 * docs/plans/2026-12-04-spreadsheet-linked-tables.md, D4 to D6), against a
 * fake grid. The E2E suite proves the same against the real component.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { literalCell, parseInput } from 'y11n-spreadsheet/engine';
import { blockSpreadsheet } from './blockSpreadsheet.js';

class FakeGrid extends HTMLElement {
  readOnly = false;
  busy = false;
  structureProtected = false;
  workbook: any;
  calls: string[] = [];
  loads: Array<{ workbook: any; options: any }> = [];
  replaced: Array<{ id: string; cells: Map<string, any>; size: any }> = [];
  settleGate: Promise<void> | null = null;
  focused = 0;
  updateComplete = Promise.resolve(true);
  reapplyFilter = vi.fn();
  private n = 0;
  static make(workbook: any, options?: any) {
    const g = new FakeGrid();
    g.workbook = structuredClone(workbook);
    g.loads.push({ workbook: structuredClone(workbook), options });
    return g;
  }
  get sheets() {
    return this.workbook.sheets.map((s: any) => s.name);
  }
  sheet(name: string) {
    return this.workbook.sheets.find((s: any) => s.name === name);
  }
  getWorkbook() {
    return structuredClone(this.workbook);
  }
  getSheetInfo() {
    return this.workbook.sheets.map((s: any) => ({ id: s.id, name: s.name }));
  }
  getSheetId(name: string) {
    return this.sheet(name).id;
  }
  getSheetProtection(name: string) {
    return this.sheet(name)?.protection ?? null;
  }
  setSheetProtection(name: string, p: any) {
    this.calls.push(`protect ${name}`);
    this.sheet(name).protection = { ...p };
  }
  addSheet(name: string, options: any) {
    this.calls.push(`addSheet ${name}`);
    this.workbook.sheets.push({ id: `new${++this.n}`, name, rows: options.rows, cols: options.cols, cells: {}, local: true, meta: options.meta });
    this.dispatchEvent(new CustomEvent('operation', { detail: { transaction: { source: 'programmatic' } } }));
    return name;
  }
  removeTab(name: string) {
    this.workbook.sheets = this.workbook.sheets.filter((s: any) => s.name !== name);
    this.dispatchEvent(new CustomEvent('operation', { detail: { transaction: { source: 'user' } } }));
    this.dispatchEvent(new CustomEvent('sheets-change', { detail: { kind: 'remove' } }));
  }
  replaceSheetData(id: string, cells: Map<string, any>, size: any) {
    this.calls.push(`replace ${id}`);
    this.replaced.push({ id, cells, size });
    const s = this.workbook.sheets.find((x: any) => x.id === id);
    s.rows = size.rows;
    s.cols = size.cols;
  }
  loadWorkbook(wb: any, options?: any) {
    this.calls.push('loadWorkbook');
    this.loads.push({ workbook: structuredClone(wb), options });
    this.workbook = structuredClone(wb);
    return true;
  }
  commitEdit() {
    this.calls.push('commitEdit');
  }
  cancelGestures() {}
  async settle() {
    this.calls.push('settle');
    if (this.settleGate) await this.settleGate;
  }
  focus() {
    this.focused++;
  }
  change(source = 'user', type = 'operation') {
    const detail = type === 'operation' ? { transaction: { source } } : { source };
    this.dispatchEvent(new CustomEvent(type, { detail }));
  }
}
customElements.define('fake-linked-grid', FakeGrid);

const link = (id: string, name: string, tableId: number, extra: any = {}) => ({
  id, name, rows: 1, cols: 1, cells: {}, local: true, meta: { mahresources: { tableBlockId: tableId } }, ...extra,
});
const workbookWith = (...sheets: any[]) => ({
  format: 'y11n-workbook',
  version: 1,
  sheets: [{ id: 's', name: 'Sheet1', rows: 5, cols: 3, cells: {} }, ...sheets],
});
const manualTable = (id: number, rows: string[]) => ({
  id, type: 'table', content: { columns: [{ id: 'a', label: 'A' }], rows: rows.map((a) => ({ a })) },
});
const queryTable = (id: number) => ({ id, type: 'table', content: { queryId: 9, queryParams: { p: 'x' } } });

type Req = { url: string; init: any; resolve: (r: Response) => void };
let gets: Req[];
let puts: Req[];
let grid: FakeGrid;
let tables: any[];
let leaving: boolean;
let scheduled: number;
const mounted: any[] = [];

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const rows = (...values: number[]) => ({ columns: [{ id: 'col_0', label: 'n' }], rows: values.map((v) => ({ col_0: v })) });

function component(content: any, overrides: any = {}) {
  const root = document.createElement('div');
  root.innerHTML = '<div data-spreadsheet-host></div>';
  document.body.append(root);
  const c: any = blockSpreadsheet({ id: 7, content }, 3, () => () => {}, {
    load: async () => ({ WorkbookError: Error, parseWorkbook: (wb: unknown) => wb, literalCell, parseInput }),
    schedule: ((fn: () => unknown) => {
      scheduled++;
      return Promise.resolve().then(fn);
    }) as any,
    create: (_d: Document, wb: any, options: any) => {
      grid = FakeGrid.make(wb, options);
      grid.readOnly = options.readOnly;
      return grid as any;
    },
    fitHeight: () => {},
    refit: () => {},
    fetch: (url: string, init: any) =>
      new Promise<Response>((resolve) => (init?.method === 'PUT' ? puts : gets).push({ url, init, resolve })),
    win: () => window,
    tables: () => tables,
    leaving: () => leaving,
    ...overrides,
  });
  c.$el = root;
  mounted.push(c);
  return c;
}

async function mounted_(content: any, { editMode = true } = {}) {
  const c = component(content);
  c.setEditMode(editMode);
  await c.init();
  return c;
}

const tick = async (n = 3) => {
  for (let i = 0; i < n; i++) await Promise.resolve();
  await new Promise((r) => setTimeout(r, 0));
};

/** The values the last replacement (or load) gave a sheet, row by row in column A */
function lastValues(sheetId: string) {
  const replaced = grid.replaced.filter((r) => r.id === sheetId).at(-1);
  const cells: Map<string, any> = replaced?.cells ?? grid.loads.at(-1)?.options?.sheetCells?.[sheetId];
  return [...(cells ?? new Map()).entries()].filter(([k]) => k.endsWith(':0')).map(([, c]) => c.rawValue);
}

beforeEach(() => {
  (grid as any) = undefined;
  gets = [];
  puts = [];
  tables = [];
  leaving = false;
  scheduled = 0;
  document.body.innerHTML = '';
});

afterEach(() => {
  vi.useRealTimers();
  for (const c of mounted.splice(0)) c.destroy();
});

describe('linked sheets: loading', () => {
  it('loads a manual table as the sheet cells, at its logical size, protected before the baseline', async () => {
    vi.useFakeTimers();
    tables = [manualTable(41, ['1', '', ''])];
    // Stored without protection: the mount protects it before taking the baseline
    await mounted_(workbookWith(link('t', 'Expenses', 41)));
    // A change event that changes nothing stored sends nothing: the baseline has the protection
    grid.change();
    await vi.advanceTimersByTimeAsync(600);
    const load = grid.loads[0];
    expect(load.workbook.sheets[1]).toMatchObject({ rows: 4, cols: 1 });
    expect([...load.options.sheetCells.t.keys()]).toEqual(['0:0', '1:0']);
    expect(grid.workbook.sheets[1].protection).toEqual({ allowFilter: false });
    expect(puts).toHaveLength(0);
  });

  it('never calls reapplyFilter', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41)];
    const c = component(workbookWith(link('t', 'Q', 41)));
    c.setEditMode(true);
    const init = c.init();
    await vi.advanceTimersByTimeAsync(0);
    gets[0].resolve(json(rows(1)));
    await init;
    window.dispatchEvent(new CustomEvent('mah:block-saved', { detail: { blockId: 41 } }));
    await vi.advanceTimersByTimeAsync(0);
    gets[1].resolve(json(rows(2)));
    await vi.advanceTimersByTimeAsync(0);
    expect(grid.replaced.length).toBeGreaterThan(0);
    expect(grid.reapplyFilter).not.toHaveBeenCalled();
  });

  it('waits for the query rows before loading, and sends only the block id', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41)];
    const c = component(workbookWith(link('t', 'Q', 41)));
    const init = c.init();
    await vi.advanceTimersByTimeAsync(1000);
    expect(gets.map((g) => g.url)).toEqual(['/v1/note/block/table/query?blockId=41']);
    expect(scheduled).toBe(0);
    gets[0].resolve(json(rows(5, 6)));
    await init;
    expect(scheduled).toBe(1);
    expect(lastValues('t')).toEqual(['n', '5', '6']);
  });

  it('gives up waiting after 3 seconds, and fills the sheet when the rows come', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41)];
    const c = component(workbookWith(link('t', 'Q', 41)));
    const init = c.init();
    await vi.advanceTimersByTimeAsync(2999);
    expect(scheduled).toBe(0);
    await vi.advanceTimersByTimeAsync(1);
    await init;
    expect(scheduled).toBe(1);
    expect(lastValues('t')).toEqual([]);
    gets[0].resolve(json(rows(8)));
    await vi.advanceTimersByTimeAsync(0);
    expect(lastValues('t')).toEqual(['n', '8']);
  });

  it('waits for a fetch that supersedes the first, within the same deadline', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41)];
    const c = component(workbookWith(link('t', 'Q', 41)));
    const init = c.init();
    await vi.advanceTimersByTimeAsync(100);
    // A parameter saved meanwhile
    window.dispatchEvent(new CustomEvent('mah:block-saved', { detail: { blockId: 41 } }));
    gets[0].resolve(json(rows(1)));
    await vi.advanceTimersByTimeAsync(100);
    expect(scheduled).toBe(0);
    gets[1].resolve(json(rows(2)));
    await init;
    expect(lastValues('t')).toEqual(['n', '2']);
  });

  it('does not load when a fetch started while the mount waited in the queue', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41)];
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    const c = component(workbookWith(link('t', 'Q', 41)), {
      schedule: ((fn: () => unknown) => {
        scheduled++;
        return gate.then(fn);
      }) as any,
    });
    const init = c.init();
    await vi.advanceTimersByTimeAsync(0);
    gets[0].resolve(json(rows(1)));
    await vi.advanceTimersByTimeAsync(0);
    expect(scheduled).toBe(1);
    window.dispatchEvent(new CustomEvent('mah:block-saved', { detail: { blockId: 41 } }));
    release();
    await vi.advanceTimersByTimeAsync(0);
    expect(grid).toBeUndefined();
    gets[1].resolve(json(rows(2)));
    await init;
    expect(scheduled).toBe(2);
    expect(lastValues('t')).toEqual(['n', '2']);
  });

  it('a fetch that replaced a held one wakes the wait: the obsolete one holds nothing', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41)];
    const c = component(workbookWith(link('t', 'Q', 41)));
    const init = c.init();
    await vi.advanceTimersByTimeAsync(0);
    window.dispatchEvent(new CustomEvent('mah:block-saved', { detail: { blockId: 41 } }));
    gets[1].resolve(json(rows(2)));
    await vi.advanceTimersByTimeAsync(10);
    await init;
    expect(scheduled).toBe(1);
    expect(lastValues('t')).toEqual(['n', '2']);
  });

  it('Done before the grid mounts refetches, so a response from before Done is dropped', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41)];
    const c = component(workbookWith(link('t', 'Q', 41)));
    c.setEditMode(true);
    const init = c.init();
    await vi.advanceTimersByTimeAsync(0);
    c.setEditMode(false);
    expect(gets).toHaveLength(2);
    gets[0].resolve(json(rows(1)));
    gets[1].resolve(json(rows(2)));
    await init;
    expect(lastValues('t')).toEqual(['n', '2']);
  });

  it('deleting the only linked query table wakes the wait', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41)];
    const c = component(workbookWith(link('t', 'Q', 41)));
    const init = c.init();
    await vi.advanceTimersByTimeAsync(0);
    c.setLinkedTables((tables = []));
    await vi.advanceTimersByTimeAsync(10);
    await init;
    expect(scheduled).toBe(1);
  });

  it('stops waiting when destroyed', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41)];
    const c = component(workbookWith(link('t', 'Q', 41)));
    const init = c.init();
    await vi.advanceTimersByTimeAsync(0);
    c.destroy();
    await init;
    expect(scheduled).toBe(0);
    expect(grid).toBeUndefined();
  });

  it('sends no request for an id that is not a table of this Note, and says so', async () => {
    tables = [manualTable(41, ['1'])];
    const c = await mounted_(workbookWith(link('t', 'Elsewhere', 999)));
    expect(gets).toHaveLength(0);
    expect(c.linkedSheets).toEqual([
      { id: 't', name: 'Elsewhere', table: 'a missing table', message: 'The table linked as ‘Elsewhere’ is no longer in this note.' },
    ]);
  });

  it('shows why a query could not run, with an empty sheet', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41)];
    const c = component(workbookWith(link('t', 'Q', 41)));
    const init = c.init();
    await vi.advanceTimersByTimeAsync(0);
    gets[0].resolve(json({ error: 'saved queries are not available to scoped users' }, 403));
    await init;
    expect(lastValues('t')).toEqual([]);
    expect(c.linkedSheets[0].message).toBe('saved queries are not available to scoped users');
  });
});

describe('linked sheets: following the table', () => {
  it("reads a manual table by what it renders, whatever other keys its content holds", async () => {
    tables = [{ id: 41, type: 'table', content: { kind: 'query', totalRows: 99, columns: [{ id: 'a', label: 'A' }], rows: [{ a: '1,200' }] } }];
    const c = await mounted_(workbookWith(link('t', 'T', 41)));
    expect(lastValues('t')).toEqual(['A', '1200']);
    expect(c.linkedSheets[0].message).toBe('');
  });

  it('loads a linked sheet whose id is __proto__', async () => {
    tables = [manualTable(41, ['5'])];
    await mounted_(workbookWith(link('__proto__', 'T', 41)));
    const load = grid.loads[0];
    expect(Object.prototype.hasOwnProperty.call(load.options.sheetCells, '__proto__')).toBe(true);
    expect(load.workbook.sheets[1]).toMatchObject({ rows: 2, cols: 1 });
  });

  it('replaces the cells only when the cells or the size change, after settle()', async () => {
    tables = [manualTable(41, ['1'])];
    const c = await mounted_(workbookWith(link('t', 'T', 41)));
    c.setLinkedTables(tables);
    await tick();
    expect(grid.replaced).toHaveLength(0);
    tables = [manualTable(41, ['2'])];
    grid.calls = [];
    c.setLinkedTables(tables);
    await tick();
    expect(grid.calls).toEqual(['settle', 'replace t']);
    tables = [manualTable(41, ['2', ''])];
    c.setLinkedTables(tables);
    await tick();
    expect(grid.replaced.at(-1)!.size).toEqual({ rows: 3, cols: 1 });
  });

  it('a refresh right after the last replacement is applied, not lost', async () => {
    for (const depth of [1, 2, 3]) {
      tables = [manualTable(41, ['1'])];
      const c = await mounted_(workbookWith(link('t', 'T', 41)));
      const replace = grid.replaceSheetData.bind(grid);
      let fired = false;
      grid.replaceSheetData = (id: string, cells: Map<string, any>, size: any) => {
        replace(id, cells, size);
        if (fired) return;
        fired = true;
        // Lands `depth` microtasks after the replacement, in the gap before the loop ends
        let run = () => c.setLinkedTables((tables = [manualTable(41, ['3'])]));
        for (let i = 0; i < depth; i++) {
          const inner = run;
          run = () => queueMicrotask(inner);
        }
        run();
      };
      c.setLinkedTables((tables = [manualTable(41, ['2'])]));
      await tick();
      await tick();
      expect(lastValues('t'), `depth ${depth}`).toEqual(['A', '3']);
      c.destroy();
    }
  });

  it('coalesces replacements that arrive while the grid settles', async () => {
    tables = [manualTable(41, ['1'])];
    const c = await mounted_(workbookWith(link('t', 'T', 41)));
    let release!: () => void;
    grid.settleGate = new Promise((r) => (release = r));
    tables = [manualTable(41, ['2'])];
    c.setLinkedTables(tables);
    tables = [manualTable(41, ['3'])];
    c.setLinkedTables(tables);
    await tick();
    expect(grid.replaced).toHaveLength(0);
    grid.settleGate = null;
    release();
    await tick();
    expect(grid.replaced).toHaveLength(1);
    expect(lastValues('t')).toEqual(['A', '3']);
  });

  it('refetches a query table on mah:block-saved, not on a change of the block list', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41)];
    const c = component(workbookWith(link('t', 'Q', 41)));
    const init = c.init();
    await vi.advanceTimersByTimeAsync(0);
    gets[0].resolve(json(rows(1)));
    await init;
    c.setLinkedTables((tables = [{ ...queryTable(41), content: { queryId: 9, queryParams: { p: 'unsaved' } } }]));
    await vi.advanceTimersByTimeAsync(0);
    expect(gets).toHaveLength(1);
    window.dispatchEvent(new CustomEvent('mah:block-saved', { detail: { blockId: 41 } }));
    expect(gets).toHaveLength(2);
    window.dispatchEvent(new CustomEvent('mah:block-saved', { detail: { blockId: 55 } }));
    expect(gets).toHaveLength(2);
  });

  it('refetches once Done succeeds (edit mode off)', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41)];
    const c = component(workbookWith(link('t', 'Q', 41)));
    c.setEditMode(true);
    const init = c.init();
    await vi.advanceTimersByTimeAsync(0);
    gets[0].resolve(json(rows(1)));
    await init;
    c.setEditMode(false);
    expect(gets).toHaveLength(2);
  });

  it('keeps the newest response when responses arrive out of order', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41)];
    const c = component(workbookWith(link('t', 'Q', 41)));
    const init = c.init();
    await vi.advanceTimersByTimeAsync(0);
    gets[0].resolve(json(rows(1)));
    await init;
    window.dispatchEvent(new CustomEvent('mah:block-saved', { detail: { blockId: 41 } }));
    window.dispatchEvent(new CustomEvent('mah:block-saved', { detail: { blockId: 41 } }));
    gets[2].resolve(json(rows(3)));
    await vi.advanceTimersByTimeAsync(0);
    gets[1].resolve(json(rows(2)));
    await vi.advanceTimersByTimeAsync(0);
    expect(lastValues('t')).toEqual(['n', '3']);
  });

  it('drops a response after the tab is deleted, the table is deleted or turns manual, or destroy()', async () => {
    vi.useFakeTimers();
    for (const end of ['tab', 'deleted', 'manual', 'destroy']) {
      tables = [queryTable(41)];
      const c = component(workbookWith(link('t', 'Q', 41)));
      c.setEditMode(true);
      const init = c.init();
      await vi.advanceTimersByTimeAsync(0);
      gets.at(-1)!.resolve(json(rows(1)));
      await init;
      window.dispatchEvent(new CustomEvent('mah:block-saved', { detail: { blockId: 41 } }));
      const pending = gets.at(-1)!;
      const before = grid.replaced.length;
      if (end === 'tab') grid.removeTab('Q');
      if (end === 'deleted') c.setLinkedTables((tables = []));
      if (end === 'manual') c.setLinkedTables((tables = [manualTable(41, ['m'])]));
      if (end === 'destroy') c.destroy();
      await vi.advanceTimersByTimeAsync(0);
      const afterEnd = grid.replaced.length;
      pending.resolve(json(rows(99)));
      await vi.advanceTimersByTimeAsync(0);
      expect(grid.replaced.length, end).toBe(afterEnd);
      expect(grid.replaced.slice(before).every((r) => ![...r.cells.values()].some((x) => x.rawValue === '99')), end).toBe(true);
      c.destroy();
    }
  });

  it('applies a fetch in flight across the reload on entering edit mode, which passes the held cells and sizes', async () => {
    vi.useFakeTimers();
    tables = [queryTable(41), manualTable(42, ['1', ''])];
    const c = component(workbookWith(link('t', 'Q', 41), link('u', 'M', 42)));
    const init = c.init();
    await vi.advanceTimersByTimeAsync(0);
    gets[0].resolve(json(rows(1)));
    await init;
    // A view-mode filter on Sheet1, then a refetch still in flight
    grid.readOnly = true;
    grid.change('user', 'filter-change');
    window.dispatchEvent(new CustomEvent('mah:block-saved', { detail: { blockId: 41 } }));
    c.setEditMode(true);
    const reload = grid.loads.at(-1)!;
    expect(reload.workbook.sheets.find((s: any) => s.id === 'u')).toMatchObject({ rows: 3, cols: 1 });
    expect([...reload.options.sheetCells.t.values()].map((x: any) => x.rawValue)).toEqual(['n', '1']);
    expect(grid.workbook.sheets.find((s: any) => s.id === 't').protection).toEqual({ allowFilter: false });
    gets[1].resolve(json(rows(2)));
    await vi.advanceTimersByTimeAsync(0);
    expect(lastValues('t')).toEqual(['n', '2']);
  });
});

describe('linked sheets: saving', () => {
  it('stores a linked sheet at 1 x 1 with no layout, before the parse gate', async () => {
    vi.useFakeTimers();
    tables = [manualTable(41, ['1', '2', '3'])];
    const parsed: any[] = [];
    const c = component(workbookWith(link('t', 'T', 41)), {
      load: async () => ({ WorkbookError: Error, parseWorkbook: (wb: any) => parsed.push(structuredClone(wb)), literalCell, parseInput }),
    });
    c.setEditMode(true);
    await c.init();
    Object.assign(grid.workbook.sheets[1], { frozenRows: 2, colWidths: { 4: 200 } });
    grid.change();
    await vi.advanceTimersByTimeAsync(500);
    // Layout on a linked sheet alone stores nothing
    expect(puts).toHaveLength(0);
    grid.workbook.sheets[0].cells['0:0'] = { rawValue: '=SUM(T!A:A)' };
    grid.change();
    await vi.advanceTimersByTimeAsync(500);
    expect(parsed.at(-1).sheets[1]).toEqual(link('t', 'T', 41, { protection: { allowFilter: false } }));
    expect(puts[0].init.body).toBe(`{"content":${JSON.stringify(parsed.at(-1))}}`);
  });

  it('measures the keepalive on the stored form', async () => {
    tables = [manualTable(41, ['1'])];
    await mounted_(workbookWith(link('t', 'T', 41)));
    const widths = Object.fromEntries(Array.from({ length: 8000 }, (_, i) => [String(i), 120]));
    Object.assign(grid.workbook.sheets[1], { cols: 8000, colWidths: widths });
    grid.workbook.sheets[0].cells['0:0'] = { rawValue: 'x' };
    grid.change();
    window.dispatchEvent(new Event('pagehide'));
    expect(puts).toHaveLength(1);
    expect(puts[0].init.keepalive).toBe(true);
  });

  it('a table edit saves nothing', async () => {
    vi.useFakeTimers();
    tables = [manualTable(41, ['1'])];
    const c = component(workbookWith(link('t', 'T', 41)));
    c.setEditMode(true);
    await c.init();
    tables = [manualTable(41, ['1', '2', '3'])];
    c.setLinkedTables(tables);
    await vi.advanceTimersByTimeAsync(2000);
    expect(puts).toHaveLength(0);
  });
});

describe('linked sheets: the Link control', () => {
  it('offers the tables not linked yet, labelled by their place and columns', async () => {
    tables = [manualTable(41, ['1', '2']), queryTable(42), manualTable(43, [])];
    const c = await mounted_(workbookWith(link('t', 'T', 41)));
    await tick();
    expect(c.linkControl).toEqual({
      reason: '',
      options: [
        { id: 42, label: 'Table 2: saved query' },
        { id: 43, label: 'Table 3: A (0 rows)' },
      ],
    });
  });

  it('says why there is nothing to link', async () => {
    tables = [manualTable(41, ['1'])];
    const c = await mounted_(workbookWith(link('t', 'T', 41)));
    expect(c.linkControl).toEqual({ options: [], reason: 'Every table in this note is linked.' });
    tables = [];
    expect(c.linkControl.reason).toBe('This note has no table blocks to link.');
  });

  it('links after settle(): one protected local sheet, one edit, one PUT, focus on the grid', async () => {
    vi.useFakeTimers();
    tables = [manualTable(41, ['5', '6'])];
    const c = component(workbookWith());
    c.setEditMode(true);
    await c.init();
    let release!: () => void;
    grid.settleGate = new Promise((r) => (release = r));
    const linking = c.linkTable(41);
    expect(grid.calls).not.toContain('addSheet Table 1');
    grid.settleGate = null;
    release();
    await linking;
    expect(grid.calls.filter((x) => x !== 'settle')).toEqual(['addSheet Table 1', 'replace new1', 'protect Table 1']);
    expect(lastValues('new1')).toEqual(['A', '5', '6']);
    expect(grid.focused).toBe(1);
    expect(c.linkAnnouncement).toBe('Linked Table 1 as the sheet ‘Table 1’.');
    await vi.advanceTimersByTimeAsync(500);
    expect(puts).toHaveLength(1);
    const stored = JSON.parse(puts[0].init.body).content;
    expect(stored.sheets[1]).toEqual(link('new1', 'Table 1', 41, { protection: { allowFilter: false } }));
  });

  it('links nothing when the table is deleted while the grid settles', async () => {
    tables = [manualTable(41, ['5'])];
    const c = await mounted_(workbookWith());
    let release!: () => void;
    grid.settleGate = new Promise((r) => (release = r));
    const linking = c.linkTable(41);
    tables = [];
    grid.settleGate = null;
    release();
    await linking;
    expect(grid.calls).not.toContain('addSheet Table 1');
  });

  it('does nothing while Done runs', async () => {
    tables = [manualTable(41, ['5'])];
    const c = await mounted_(workbookWith());
    leaving = true;
    await c.linkTable(41);
    expect(grid.calls).not.toContain('addSheet Table 1');
  });

  it('gives the new sheet a name no other sheet has', async () => {
    tables = [manualTable(41, ['5'])];
    const c = await mounted_({ ...workbookWith(), sheets: [{ id: 's', name: 'table 1', rows: 1, cols: 1, cells: {} }] });
    await c.linkTable(41);
    expect(grid.sheets).toEqual(['table 1', 'Table 1 (2)']);
  });

  it('deleting the tab unlinks the table, which is offered again', async () => {
    tables = [manualTable(41, ['5'])];
    const c = await mounted_(workbookWith(link('t', 'T', 41)));
    expect(c.linkControl.options).toEqual([]);
    grid.removeTab('T');
    expect(c.linkedSheets).toEqual([]);
    expect(c.linkControl.options.map((o: any) => o.id)).toEqual([41]);
  });
});
