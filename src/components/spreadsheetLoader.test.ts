// @vitest-environment happy-dom
/**
 * The Spreadsheet block's loader (ADR 0013, plan D2/D3/D7): one import for
 * every block, and a load that fails rather than mount a grid when any of the
 * package's six tags belongs to another script.
 */
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { literalCell, parseInput } from 'y11n-spreadsheet/engine';
import { LOAD_FAILURE, createSpreadsheetLoader, mountSharedSpreadsheets, scheduleMount } from './spreadsheetLoader.js';

const NAMES = {
  'y11n-spreadsheet': 'Y11nSpreadsheet',
  'y11n-formula-bar': 'Y11nFormulaBar',
  'y11n-toolbar': 'Y11nToolbar',
  'y11n-conditional-format-dialog': 'Y11nConditionalFormatDialog',
  'y11n-name-manager': 'Y11nNameManager',
  'y11n-sheet-tabs': 'Y11nSheetTabs',
};

/** A module and a registry where every tag is the module's own class */
function fakePackage() {
  const mod: Record<string, unknown> = {};
  const registry = new Map<string, unknown>();
  for (const [tag, name] of Object.entries(NAMES)) {
    const cls = class {};
    mod[name] = cls;
    registry.set(tag, cls);
  }
  return { mod, registry: { get: (tag: string) => registry.get(tag) } as unknown as CustomElementRegistry, map: registry };
}

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
});

describe('createSpreadsheetLoader', () => {
  it('imports once for every caller', async () => {
    const { mod, registry } = fakePackage();
    const importer = vi.fn(async () => mod);
    const loader = createSpreadsheetLoader(importer, () => registry);
    const [a, b] = await Promise.all([loader.load(), loader.load()]);
    expect(a).toBe(mod);
    expect(b).toBe(mod);
    expect(importer).toHaveBeenCalledTimes(1);
  });

  it('fails when the import fails', async () => {
    const loader = createSpreadsheetLoader(async () => {
      throw new Error('tag already defined');
    });
    await expect(loader.load()).rejects.toThrow('tag already defined');
  });

  for (const tag of Object.keys(NAMES)) {
    it(`fails when <${tag}> is registered by another script`, async () => {
      const { mod, registry, map } = fakePackage();
      map.set(tag, class {});
      const loader = createSpreadsheetLoader(async () => mod, () => registry);
      await expect(loader.load()).rejects.toThrow(`<${tag}> is registered by another script`);
    });
  }
});

describe('scheduleMount', () => {
  it('runs each mount in a task of its own, in order', async () => {
    const order: string[] = [];
    const a = scheduleMount(() => order.push('a'));
    const b = scheduleMount(() => order.push('b'));
    queueMicrotask(() => order.push('microtask'));
    await Promise.all([a, b]);
    expect(order).toEqual(['microtask', 'a', 'b']);
  });
});

describe('mountSharedSpreadsheets', () => {
  function slot(json: string) {
    const el = document.createElement('div');
    el.className = 'shared-spreadsheet';
    el.setAttribute('data-spreadsheet-workbook', json);
    el.innerHTML = '<p class="shared-spreadsheet-status" role="status">This spreadsheet needs JavaScript.</p>';
    document.body.append(el);
    return el;
  }

  beforeEach(() => {
    document.body.innerHTML = '';
  });

  it('imports nothing when the page has no spreadsheet', async () => {
    const load = vi.fn();
    await mountSharedSpreadsheets(document, load);
    expect(load).not.toHaveBeenCalled();
  });

  it('says the spreadsheet could not load when the package does not', async () => {
    const el = slot('{}');
    await mountSharedSpreadsheets(document, async () => {
      throw new Error('blocked');
    });
    expect(el.querySelector('.shared-spreadsheet-status')!.textContent).toBe(LOAD_FAILURE);
  });

  it("shows the workbook's own error when it cannot load", async () => {
    class WorkbookError extends Error {}
    // A real grid is not registered here: stand in for loadWorkbook() refusing the workbook
    const create = document.createElement.bind(document);
    vi.spyOn(document, 'createElement').mockImplementation((tag: string) => {
      const el: any = create(tag);
      if (tag === 'y11n-spreadsheet') {
        el.loadWorkbook = () => {
          throw new WorkbookError('Invalid workbook: sheets[0].name');
        };
      }
      return el;
    });
    const el = slot('{"format":"y11n-workbook"}');
    await mountSharedSpreadsheets(document, async () => ({ WorkbookError }));
    expect(el.querySelector('.shared-spreadsheet-status')!.textContent).toBe('Invalid workbook: sheets[0].name');
    expect(el.querySelector('y11n-spreadsheet')).toBeNull();
  });

  it('gives linked sheets the embedded tables as cells, at their sizes, protected, and says what is cut', async () => {
    const loads: any[] = [];
    const protections: Array<[string, unknown]> = [];
    // The test before spied on document.createElement already
    const create = Document.prototype.createElement.bind(document);
    vi.spyOn(document, 'createElement').mockImplementation((tag: string) => {
      const el: any = create(tag);
      if (tag === 'y11n-spreadsheet') {
        el.loadWorkbook = (wb: any, options: any) => loads.push({ wb, options });
        el.getSheetInfo = () => loads[0].wb.sheets.map((s: any) => ({ id: s.id, name: s.name }));
        el.setSheetProtection = (name: string, p: unknown) => protections.push([name, p]);
        el.updateComplete = Promise.resolve();
      }
      return el;
    });
    const link = (id: string, name: string, tableId: number) => ({
      id, name, rows: 1, cols: 1, cells: {}, local: true, meta: { mahresources: { tableBlockId: tableId } },
    });
    const el = slot(JSON.stringify({
      format: 'y11n-workbook', version: 1,
      sheets: [{ id: 's', name: 'Sheet1', rows: 3, cols: 3, cells: {} }, link('m', 'Manual', 4), link('q', 'Query', 5), link('x', 'Gone', 6)],
    }));
    el.setAttribute('data-spreadsheet-tables', JSON.stringify({
      4: { kind: 'manual', columns: [{ id: 'a', label: 'A' }], rows: [['00123'], ['']], totalRows: 2, totalColumns: 1 },
      5: { kind: 'query', columns: [{ id: 'col_0', label: 'v' }], rows: [['00123']], totalRows: 9, totalColumns: 1 },
    }));
    await mountSharedSpreadsheets(document, async () => ({ WorkbookError: Error, literalCell, parseInput }));
    const { wb, options } = loads[0];
    expect(wb.sheets.map((s: any) => [s.name, s.rows, s.cols])).toEqual([['Sheet1', 3, 3], ['Manual', 3, 1], ['Query', 2, 1], ['Gone', 1, 1]]);
    expect(options.sheetCells.m.get('1:0').rawValue).toBe('00123');
    expect(options.sheetCells.q.get('1:0').rawValue).toBe('="00123"');
    expect(options.sheetCells.x.size).toBe(0);
    expect(protections).toEqual([['Manual', { allowFilter: false }], ['Query', { allowFilter: false }], ['Gone', { allowFilter: false }]]);
    expect(el.querySelector('.shared-spreadsheet-links')!.textContent).toContain('‘Query’ shows the first 1 rows of its table.');
    expect(el.querySelector('.shared-spreadsheet-links')!.textContent).toContain('The table linked as ‘Gone’ is no longer in this note.');
  });
});
