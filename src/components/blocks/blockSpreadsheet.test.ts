// @vitest-environment happy-dom
/**
 * The Spreadsheet block's own save controller (plan
 * docs/plans/2026-12-04-spreadsheet-note-block.md, D4), against a fake grid.
 * The fake only proves the wiring; the E2E suite proves each event against
 * the real component.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { blockSpreadsheet } from './blockSpreadsheet.js';

class FakeGrid extends HTMLElement {
  readOnly = false;
  busy = false;
  workbook: any;
  loads: any[] = [];
  calls: string[] = [];
  settleGate: Promise<void> | null = null;
  static make(workbook: any) {
    const g = new FakeGrid();
    g.workbook = structuredClone(workbook);
    return g;
  }
  getWorkbook() {
    return structuredClone(this.workbook);
  }
  getSheetInfo() {
    return this.workbook.sheets.map((s: any) => ({ id: s.id, name: s.name }));
  }
  getSheetProtection(name: string) {
    return this.workbook.sheets.find((s: any) => s.name === name)?.protection ?? null;
  }
  loadWorkbook(wb: any) {
    this.loads.push(wb);
    this.workbook = structuredClone(wb);
    return true;
  }
  commitEdit() {
    this.calls.push('commitEdit');
  }
  cancelGestures() {
    this.calls.push('cancelGestures');
  }
  async settle() {
    this.calls.push('settle');
    if (this.settleGate) await this.settleGate;
  }
  /** A change made in the grid: `source` as y11n reports it */
  change(cell: string, value: string, source = 'user', type = 'operation') {
    this.workbook.sheets[0].cells[cell] = { rawValue: value };
    const detail = type === 'operation' ? { transaction: { source } } : { source };
    this.dispatchEvent(new CustomEvent(type, { detail }));
  }
}

customElements.define('fake-grid', FakeGrid);

const WORKBOOK = { format: 'y11n-workbook', version: 1, sheets: [{ id: 's', name: 'Sheet1', rows: 5, cols: 3, cells: {} }] };

type Put = { body: any; keepalive: boolean; resolve: (r: Response) => void };
let puts: Put[];
let grid: FakeGrid;
let hook: (() => Promise<void>) | null;
let parseRejects: string | null;
const mounted: any[] = [];

function ok(content: unknown) {
  return new Response(JSON.stringify({ content }), { status: 200 });
}

async function mount({ editMode = true } = {}) {
  const root = document.createElement('div');
  const hostEl = document.createElement('div');
  hostEl.setAttribute('data-spreadsheet-host', '');
  root.append(hostEl);
  document.body.append(root);
  const c: any = blockSpreadsheet(
    { id: 7, content: WORKBOOK },
    3,
    (_id: number, h: () => Promise<void>) => {
      hook = h;
      return () => (hook = null);
    },
    {
      load: async () => ({
        WorkbookError: class extends Error {},
        parseWorkbook: (wb: unknown) => {
          if (parseRejects) throw new Error(parseRejects);
          return wb;
        },
      }),
      schedule: ((fn: () => unknown) => Promise.resolve().then(fn)) as any,
      create: (_doc: Document, content: any, { readOnly }: { readOnly: boolean }) => {
        grid = FakeGrid.make(content);
        grid.readOnly = readOnly;
        return grid as any;
      },
      fitHeight: () => {},
      fetch: (_url: string, init: any) =>
        new Promise<Response>((resolve) => puts.push({ body: JSON.parse(init.body), keepalive: !!init.keepalive, resolve })),
      win: () => window,
    }
  );
  c.$el = root;
  c.setEditMode(editMode);
  mounted.push(c);
  await c.init();
  return c;
}

const tick = () => new Promise((r) => setTimeout(r, 0));

beforeEach(() => {
  puts = [];
  hook = null;
  parseRejects = null;
  // y11n-toolbar is not registered here; a plain element stands in
  document.body.innerHTML = '';
});

afterEach(() => {
  vi.useRealTimers();
  for (const c of mounted.splice(0)) c.destroy();
});

describe('blockSpreadsheet saving', () => {
  it('saves user edits made while editable, 500 ms after the last, in one PUT', async () => {
    vi.useFakeTimers();
    const c = await mount();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(300);
    grid.change('0:1', 'b', 'undo', 'filter-change');
    await vi.advanceTimersByTimeAsync(499);
    expect(puts).toHaveLength(0);
    await vi.advanceTimersByTimeAsync(1);
    expect(puts).toHaveLength(1);
    expect(puts[0].body.content.sheets[0].cells).toEqual({ '0:0': { rawValue: 'a' }, '0:1': { rawValue: 'b' } });
    puts[0].resolve(ok(null));
    await vi.advanceTimersByTimeAsync(1000);
    expect(puts).toHaveLength(1);
    expect(c.error).toBe('');
  });

  it('ignores programmatic and remote changes', async () => {
    vi.useFakeTimers();
    await mount();
    grid.change('0:0', 'a', 'programmatic');
    grid.change('0:1', 'b', 'remote', 'filter-change');
    await vi.advanceTimersByTimeAsync(2000);
    expect(puts).toHaveLength(0);
  });

  it('never saves a change made while read-only, and reloads the saved workbook on entering edit mode', async () => {
    vi.useFakeTimers();
    const c = await mount({ editMode: false });
    expect(grid.readOnly).toBe(true);
    grid.change('0:0', 'filtered', 'user', 'filter-change');
    await vi.advanceTimersByTimeAsync(2000);
    expect(puts).toHaveLength(0);
    c.setEditMode(true);
    expect(grid.calls[0]).toBe('cancelGestures');
    expect(grid.loads).toEqual([WORKBOOK]);
    expect(grid.readOnly).toBe(false);
    // Without a view-mode change, entering again reloads nothing
    c.setEditMode(false);
    c.setEditMode(true);
    expect(grid.loads).toHaveLength(1);
  });

  it('runs one save at a time, also while the first waits for the grid to settle', async () => {
    vi.useFakeTimers();
    await mount();
    let release!: () => void;
    grid.settleGate = new Promise((r) => (release = r));
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    grid.change('0:0', 'ab');
    await vi.advanceTimersByTimeAsync(500);
    release();
    grid.settleGate = null;
    await vi.advanceTimersByTimeAsync(0);
    expect(puts).toHaveLength(1);
    expect(puts[0].body.content.sheets[0].cells['0:0'].rawValue).toBe('ab');
    puts[0].resolve(ok(null));
    await vi.advanceTimersByTimeAsync(2000);
    expect(puts).toHaveLength(1);
  });

  it('sends an edit made during a request after it, with the newer workbook', async () => {
    vi.useFakeTimers();
    await mount();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    expect(puts).toHaveLength(1);
    grid.change('0:0', 'ab');
    await vi.advanceTimersByTimeAsync(1000);
    expect(puts).toHaveLength(1);
    puts[0].resolve(ok(null));
    await vi.advanceTimersByTimeAsync(500);
    expect(puts).toHaveLength(2);
    expect(puts[1].body.content.sheets[0].cells['0:0'].rawValue).toBe('ab');
  });

  it('does not send a workbook the parser rejects, and stays dirty', async () => {
    vi.useFakeTimers();
    const c = await mount();
    parseRejects = 'Invalid workbook: too long';
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    expect(puts).toHaveLength(0);
    expect(c.error).toBe('Invalid workbook: too long');
    vi.useRealTimers();
    await expect(hook!()).rejects.toThrow('too long');
    parseRejects = null;
    const done = hook!();
    await tick();
    expect(puts).toHaveLength(1);
    puts[0].resolve(ok(null));
    await done;
    expect(c.error).toBe('');
  });

  it('keeps the block dirty after a failed PUT; the next edit resends everything', async () => {
    vi.useFakeTimers();
    const c = await mount();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    puts[0].resolve(new Response(JSON.stringify({ error: 'boom' }), { status: 500 }));
    await vi.advanceTimersByTimeAsync(2000);
    expect(c.error).toBe('boom');
    expect(puts).toHaveLength(1);
    grid.change('0:1', 'b');
    await vi.advanceTimersByTimeAsync(500);
    expect(puts).toHaveLength(2);
    expect(Object.keys(puts[1].body.content.sheets[0].cells)).toEqual(['0:0', '0:1']);
  });

  it('sends nothing when a change leaves the stored workbook as it was saved', async () => {
    vi.useFakeTimers();
    await mount();
    grid.dispatchEvent(new CustomEvent('filter-change', { detail: { source: 'user' } }));
    await vi.advanceTimersByTimeAsync(2000);
    expect(puts).toHaveLength(0);
    vi.useRealTimers();
    await hook!();
    expect(puts).toHaveLength(0);
  });
});

describe('blockSpreadsheet saving, ordering and failures', () => {
  it('compares with what the grid saves for the stored workbook, not with the stored JSON', async () => {
    vi.useFakeTimers();
    // Stored through the API without `cells`; the grid writes `cells: {}`
    const stored = { format: 'y11n-workbook', version: 1, sheets: [{ id: 's', name: 'Sheet1', rows: 5, cols: 3 }] };
    const root = document.createElement('div');
    root.innerHTML = '<div data-spreadsheet-host></div>';
    document.body.append(root);
    const c: any = blockSpreadsheet({ id: 7, content: stored }, 3, () => () => {}, {
      load: async () => ({ WorkbookError: Error, parseWorkbook: (wb: unknown) => wb }),
      schedule: ((fn: () => unknown) => Promise.resolve().then(fn)) as any,
      create: (_d: Document, wb: any) => {
        grid = FakeGrid.make({ ...wb, sheets: wb.sheets.map((sh: any) => ({ cells: {}, ...sh })) });
        return grid as any;
      },
      fitHeight: () => {},
      fetch: (_url: string, init: any) =>
        new Promise<Response>((resolve) => puts.push({ body: JSON.parse(init.body), keepalive: false, resolve })),
      win: () => window,
    });
    c.$el = root;
    c.setEditMode(true);
    mounted.push(c);
    await c.init();
    grid.dispatchEvent(new CustomEvent('operation', { detail: { transaction: { source: 'undo' } } }));
    await vi.advanceTimersByTimeAsync(1000);
    expect(puts).toHaveLength(0);
  });

  it('sends nothing when the workbook only has its keys in another order', async () => {
    vi.useFakeTimers();
    const content = { ...WORKBOOK, sheets: [{ ...WORKBOOK.sheets[0], cells: { '0:0': { rawValue: 'a' }, '1:0': { rawValue: 'b' } } }] };
    const root = document.createElement('div');
    root.innerHTML = '<div data-spreadsheet-host></div>';
    document.body.append(root);
    const c: any = blockSpreadsheet({ id: 7, content }, 3, () => () => {}, {
      load: async () => ({ WorkbookError: Error, parseWorkbook: (wb: unknown) => wb }),
      schedule: ((fn: () => unknown) => Promise.resolve().then(fn)) as any,
      create: (_d: Document, wb: any) => (grid = FakeGrid.make(wb)) as any,
      fitHeight: () => {},
      fetch: (_url: string, init: any) =>
        new Promise<Response>((resolve) => puts.push({ body: JSON.parse(init.body), keepalive: false, resolve })),
      win: () => window,
    });
    c.$el = root;
    c.setEditMode(true);
    mounted.push(c);
    await c.init();
    // Cleared and undone: A1 is back, after A2
    const cells = grid.workbook.sheets[0].cells;
    delete cells['0:0'];
    grid.workbook.sheets[0].cells = { ...cells, '0:0': { rawValue: 'a' } };
    grid.dispatchEvent(new CustomEvent('operation', { detail: { transaction: { source: 'undo' } } }));
    await vi.advanceTimersByTimeAsync(1000);
    expect(puts).toHaveLength(0);
  });

  it("sends nothing when only the order of a filter column's kept values changed", async () => {
    vi.useFakeTimers();
    await mount();
    grid.workbook.sheets[0].filter = { range: {}, columns: [{ col: 0, values: ['pear', 'apple'] }] };
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    puts[0].resolve(ok(null));
    await vi.advanceTimersByTimeAsync(0);
    grid.workbook.sheets[0].filter = { range: {}, columns: [{ col: 0, values: ['apple', 'pear'] }] };
    grid.dispatchEvent(new CustomEvent('filter-change', { detail: { source: 'user' } }));
    await vi.advanceTimersByTimeAsync(1000);
    expect(puts).toHaveLength(1);
  });

  it('after a failed save, sends an edit made while it was in flight', async () => {
    vi.useFakeTimers();
    const c = await mount();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    expect(puts).toHaveLength(1);
    grid.change('0:1', 'b');
    await vi.advanceTimersByTimeAsync(600);
    puts[0].resolve(new Response('{"error":"blip"}', { status: 500 }));
    await vi.advanceTimersByTimeAsync(600);
    expect(puts).toHaveLength(2);
    expect(Object.keys(puts[1].body.content.sheets[0].cells)).toEqual(['0:0', '0:1']);
    puts[1].resolve(ok(null));
    await vi.advanceTimersByTimeAsync(0);
    expect(c.error).toBe('');
  });

  it('after a failed save with nothing newer, waits for the next edit instead of retrying', async () => {
    vi.useFakeTimers();
    await mount();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    puts[0].resolve(new Response('{}', { status: 500 }));
    await vi.advanceTimersByTimeAsync(5000);
    expect(puts).toHaveLength(1);
  });
});

describe('blockSpreadsheet leaving edit mode', () => {
  it('commits the edit and ends drags synchronously, then settles before the snapshot', async () => {
    const c = await mount();
    let release!: () => void;
    grid.settleGate = new Promise((r) => (release = r));
    grid.change('0:0', 'a');
    const done = hook!();
    expect(grid.calls).toEqual(['commitEdit', 'cancelGestures', 'settle']);
    await tick();
    expect(puts).toHaveLength(0);
    // The paste that was pending lands
    grid.change('1:0', 'pasted');
    release();
    grid.settleGate = null;
    await tick();
    expect(puts).toHaveLength(1);
    expect(puts[0].body.content.sheets[0].cells['1:0'].rawValue).toBe('pasted');
    // And the edit is committed again once the grid has settled
    expect(grid.calls).toEqual(['commitEdit', 'cancelGestures', 'settle', 'commitEdit', 'settle']);
    puts[0].resolve(ok(null));
    await done;
    void c;
  });

  it('sends nothing when clean, including right after a successful autosave', async () => {
    vi.useFakeTimers();
    await mount();
    vi.useRealTimers();
    await hook!();
    expect(puts).toHaveLength(0);
    vi.useFakeTimers();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    puts[0].resolve(ok(null));
    await vi.advanceTimersByTimeAsync(0);
    vi.useRealTimers();
    await hook!();
    expect(puts).toHaveLength(1);
  });

  it('waits for the save running, then saves what came after it', async () => {
    vi.useFakeTimers();
    await mount();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    grid.change('0:0', 'ab');
    vi.useRealTimers();
    const done = hook!();
    await tick();
    expect(puts).toHaveLength(1);
    puts[0].resolve(ok(null));
    await tick();
    await tick();
    expect(puts).toHaveLength(2);
    expect(puts[1].body.content.sheets[0].cells['0:0'].rawValue).toBe('ab');
    puts[1].resolve(ok(null));
    await done;
  });

  it('rejects when its save fails', async () => {
    await mount();
    grid.change('0:0', 'a');
    const done = hook!();
    await tick();
    puts[0].resolve(new Response('{}', { status: 500 }));
    await expect(done).rejects.toThrow('500');
  });

  it('sets read-only only when edit mode ends', async () => {
    const c = await mount();
    await hook!();
    expect(grid.readOnly).toBe(false);
    c.setEditMode(false);
    expect(grid.readOnly).toBe(true);
  });
});

describe('blockSpreadsheet page hide', () => {
  it('sends a dirty workbook as a keepalive save, and nothing while busy or clean', async () => {
    vi.useFakeTimers();
    await mount();
    window.dispatchEvent(new Event('pagehide'));
    expect(puts).toHaveLength(0);
    grid.change('0:0', 'a');
    grid.busy = true;
    window.dispatchEvent(new Event('pagehide'));
    expect(puts).toHaveLength(0);
    grid.busy = false;
    window.dispatchEvent(new Event('pagehide'));
    expect(puts).toHaveLength(1);
    expect(puts[0].keepalive).toBe(true);
    // In flight: a later save waits for it
    grid.change('0:0', 'ab');
    await vi.advanceTimersByTimeAsync(1000);
    expect(puts).toHaveLength(1);
    puts[0].resolve(ok(null));
    await vi.advanceTimersByTimeAsync(600);
    expect(puts).toHaveLength(2);
  });

  it('sends nothing over 60 KiB', async () => {
    await mount();
    grid.change('0:0', 'x'.repeat(61 * 1024));
    window.dispatchEvent(new Event('pagehide'));
    expect(puts).toHaveLength(0);
  });
});

describe('blockSpreadsheet mounting', () => {
  it('mounts nothing when destroyed while the package loads', async () => {
    let created = 0;
    let resolveLoad!: (m: unknown) => void;
    const c: any = blockSpreadsheet({ id: 1, content: WORKBOOK }, 3, () => () => {}, {
      load: () => new Promise((r) => (resolveLoad = r)),
      schedule: ((fn: () => unknown) => Promise.resolve().then(fn)) as any,
      create: () => {
        created++;
        return FakeGrid.make(WORKBOOK) as any;
      },
      fitHeight: () => {},
    });
    const root = document.createElement('div');
    root.innerHTML = '<div data-spreadsheet-host></div>';
    document.body.append(root);
    c.$el = root;
    const init = c.init();
    c.destroy();
    resolveLoad({ WorkbookError: Error, parseWorkbook: () => {} });
    await init;
    expect(created).toBe(0);
  });

  it('shows the reason, and has nothing to save, when the workbook cannot load', async () => {
    class WorkbookError extends Error {}
    let h: (() => Promise<void>) | null = null;
    const c: any = blockSpreadsheet({ id: 1, content: { bad: true } }, 3, (_id: number, fn: () => Promise<void>) => {
      h = fn;
      return () => {};
    }, {
      load: async () => ({ WorkbookError, parseWorkbook: () => {} }),
      schedule: ((fn: () => unknown) => Promise.resolve().then(fn)) as any,
      create: () => {
        throw new WorkbookError('Invalid workbook: sheets[0].id');
      },
      fitHeight: () => {},
    });
    const root = document.createElement('div');
    root.innerHTML = '<div data-spreadsheet-host></div>';
    document.body.append(root);
    c.$el = root;
    await c.init();
    expect(c.status).toBe('failed');
    expect(c.loadError).toBe('Invalid workbook: sheets[0].id');
    await h!();
  });

  it('reads the block content once: a replaced block object does not remount', async () => {
    const c = await mount();
    const first = grid;
    c.setEditMode(false);
    c.setEditMode(true);
    expect(grid).toBe(first);
  });
});

describe('blockSpreadsheet toolbar', () => {
  it('adds no toolbar when edit mode starts, only when the block is worked on', async () => {
    const c = await mount({ editMode: true });
    await tick();
    const host = c.$el.querySelector('[data-spreadsheet-host]');
    expect(grid.readOnly).toBe(false);
    expect(host.querySelector('y11n-toolbar')).toBeNull();
    c.setToolbarShown(true);
    expect(host.querySelector('y11n-toolbar')).not.toBeNull();
    // Taking it away changes nothing about the grid.
    c.setToolbarShown(false);
    expect(host.querySelector('y11n-toolbar')).toBeNull();
    expect(grid.readOnly).toBe(false);
  });

  it('a toolbar asked for before the grid exists is added when it mounts, and Done removes it', async () => {
    const c = await mount({ editMode: false });
    c.setEditMode(true);
    c.setToolbarShown(true);
    await tick();
    const host = c.$el.querySelector('[data-spreadsheet-host]');
    expect(host.querySelector('y11n-toolbar')).not.toBeNull();
    c.setEditMode(false);
    expect(host.querySelector('y11n-toolbar')).toBeNull();
    expect(grid.readOnly).toBe(true);
  });
});

describe('blockSpreadsheet reporting to the block editor', () => {
  let seen: any[];
  let registration: any;
  let abort: AbortController;

  beforeEach(() => {
    seen = [];
    registration = null;
    abort = new AbortController();
    document.body.addEventListener('block-save-status', (e: any) => seen.push(e.detail), { signal: abort.signal });
    document.body.addEventListener(
      'block-save-handlers',
      (e: any) => {
        registration = e.detail;
        e.detail.unregister = () => (registration = null);
      },
      { signal: abort.signal }
    );
  });
  afterEach(() => abort.abort());

  const statuses = () => seen.map((d) => d.status);

  it('hands its Retry and Discard over when it starts, and takes them back when destroyed', async () => {
    const c = await mount();
    expect(registration.id).toBe(7);
    expect(typeof registration.handlers.retry).toBe('function');
    expect(typeof registration.handlers.discard).toBe('function');
    c.destroy();
    expect(registration).toBeNull();
  });

  it('reports saving, then saved, for a successful save', async () => {
    vi.useFakeTimers();
    await mount();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    expect(seen).toEqual([{ id: 7, status: 'saving', message: undefined, http: undefined }]);
    puts[0].resolve(ok(null));
    await vi.advanceTimersByTimeAsync(0);
    expect(statuses()).toEqual(['saving', 'saved']);
  });

  it('reports a failed save with the message the error line shows', async () => {
    vi.useFakeTimers();
    await mount();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    puts[0].resolve(new Response(JSON.stringify({ error: 'boom' }), { status: 500 }));
    await vi.advanceTimersByTimeAsync(0);
    expect(statuses()).toEqual(['saving', 'error']);
    expect(seen[1].message).toBe('boom');
  });

  it('says what to do about a 401 and a 403, and passes the status on', async () => {
    vi.useFakeTimers();
    const c = await mount();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    puts[0].resolve(new Response('{"error":"unauthorized"}', { status: 401 }));
    await vi.advanceTimersByTimeAsync(0);
    expect(seen[1]).toMatchObject({ status: 'error', message: "You're signed out. Sign in again in another tab, then Retry", http: 401 });
    // The sheet's own error line keeps the server's words
    expect(c.error).toBe('unauthorized');
    registration.handlers.retry();
    await vi.advanceTimersByTimeAsync(0);
    puts[1].resolve(new Response('{"error":"forbidden"}', { status: 403 }));
    await vi.advanceTimersByTimeAsync(0);
    expect(seen[3]).toMatchObject({ status: 'error', message: "You can't edit this note any more", http: 403 });
  });

  it('a workbook that would not load again is an error with no saving before it', async () => {
    vi.useFakeTimers();
    await mount();
    parseRejects = 'Invalid workbook: too long';
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    expect(statuses()).toEqual(['error']);
    expect(seen[0].message).toBe('Invalid workbook: too long');
  });

  it('Retry saves the still-dirty workbook and ends in saved', async () => {
    vi.useFakeTimers();
    const c = await mount();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    puts[0].resolve(new Response('{"error":"boom"}', { status: 500 }));
    await vi.advanceTimersByTimeAsync(0);
    const retried = registration.handlers.retry();
    await vi.advanceTimersByTimeAsync(0);
    expect(puts).toHaveLength(2);
    expect(puts[1].body.content.sheets[0].cells['0:0'].rawValue).toBe('a');
    puts[1].resolve(ok(null));
    await retried;
    expect(statuses()).toEqual(['saving', 'error', 'saving', 'saved']);
    expect(c.error).toBe('');
  });

  it('Retry and the leave hook together send one request (they share the flush)', async () => {
    vi.useFakeTimers();
    await mount();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    puts[0].resolve(new Response('{"error":"boom"}', { status: 500 }));
    await vi.advanceTimersByTimeAsync(0);
    const both = Promise.all([registration.handlers.retry(), hook!()]);
    await vi.advanceTimersByTimeAsync(0);
    expect(puts).toHaveLength(2);
    puts[1].resolve(ok(null));
    await both;
    expect(puts).toHaveLength(2);
    expect(statuses()).toEqual(['saving', 'error', 'saving', 'saved']);
  });

  it('Discard puts the last saved workbook back and reports idle', async () => {
    vi.useFakeTimers();
    const c = await mount();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    puts[0].resolve(new Response('{"error":"boom"}', { status: 500 }));
    await vi.advanceTimersByTimeAsync(0);
    await registration.handlers.discard();
    expect(grid.loads.at(-1)).toEqual(WORKBOOK);
    expect(c.error).toBe('');
    expect(statuses()).toEqual(['saving', 'error', 'idle']);
    // Nothing is dirty any more: Done saves nothing
    await hook!();
    expect(puts).toHaveLength(1);
  });

  it('a workbook edited back to what is saved ends an earlier failure with idle', async () => {
    vi.useFakeTimers();
    await mount();
    grid.change('0:0', 'a');
    await vi.advanceTimersByTimeAsync(500);
    puts[0].resolve(new Response('{"error":"boom"}', { status: 500 }));
    await vi.advanceTimersByTimeAsync(0);
    // The edit is undone by hand
    grid.workbook = structuredClone(WORKBOOK);
    grid.change('0:0', '', 'user');
    delete grid.workbook.sheets[0].cells['0:0'];
    await vi.advanceTimersByTimeAsync(500);
    expect(puts).toHaveLength(1);
    expect(statuses()).toEqual(['saving', 'error', 'idle']);
  });

  it('a save with nothing wrong reports nothing it did not send', async () => {
    vi.useFakeTimers();
    await mount({ editMode: false });
    grid.change('0:0', 'filtered', 'user', 'filter-change');
    await vi.advanceTimersByTimeAsync(2000);
    expect(seen).toEqual([]);
  });
});
