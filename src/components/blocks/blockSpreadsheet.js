// src/components/blocks/blockSpreadsheet.js
//
// A Spreadsheet block (ADR 0013): a `<y11n-spreadsheet>` grid whose workbook is
// the block's content. The block saves on its own, not through blockEditor's
// shared queue (plan docs/plans/2026-12-04-spreadsheet-note-block.md, D4):
//
// - An edit is a change event from the grid while it is not read-only. It
//   bumps `editRevision`; the block is dirty while that is ahead of
//   `savedRevision`. A change while read-only (a filter or a column width in
//   view mode) is never saved: entering edit mode loads the saved workbook again.
// - A save waits for the grid to settle (a paste still arriving, a clipboard
//   read), snapshots the workbook, checks it with the package's own parser,
//   and sends it unless it equals what was saved last. One save at a time.
// - Done calls the block's leave-edit hook, which ends an open edit and any
//   drag, then saves until the block is clean or a save fails.
//
// The grid is the source of truth while it is mounted: `block.content` is read
// once, when it mounts, and never again.
//
// Linked sheets (ADR 0014, plan docs/plans/2026-12-04-spreadsheet-linked-tables.md):
// a local sheet whose meta names a Table block of this Note. Its cells come
// from the table each time the grid loads and whenever the table changes, and
// are never saved. A linked sheet is saved at 1 x 1 with no layout
// (`storedWorkbook`).

import {
  LOAD_FAILURE,
  createGrid,
  fitGridHeight,
  followGridHeight,
  loadSpreadsheetModule,
  scheduleMount,
} from '../spreadsheetLoader.js';
import {
  LINKED_PROTECTION,
  cellsKey,
  linkedTableId,
  storedWorkbook,
  tableToSheetCells,
  truncationMessage,
  withLinkedSizes,
} from '../linkedTables.js';

const SAVE_DEBOUNCE_MS = 500;
/** The browser lets keepalive requests carry 64 KiB in all; this leaves room for others */
const KEEPALIVE_MAX_BYTES = 60 * 1024;
/** Events that report a change to what the grid saves */
const CHANGE_EVENTS = ['operation', 'filter-change'];
/** How long the first load waits for linked query rows, so stored filters are computed with them */
const QUERY_WAIT_MS = 3000;
/** What the error line says for a 401 and a 403, the same as every other block's */
const SIGNED_OUT = "You're signed out. Sign in again in another tab, then Retry";
const CANNOT_EDIT = "You can't edit this note any more";

/**
 * JSON with every object's keys sorted: two workbooks that store the same
 * things compare equal however their keys were ordered (clearing a cell and
 * undoing it puts the cell back at the end of `cells`).
 */
export function canonicalJSON(value) {
  if (Array.isArray(value)) return `[${value.map(canonicalJSON).join(',')}]`;
  if (value && typeof value === 'object') {
    const keys = Object.keys(value).filter((k) => value[k] !== undefined).sort();
    return `{${keys.map((k) => `${JSON.stringify(k)}:${canonicalJSON(value[k])}`).join(',')}}`;
  }
  return JSON.stringify(value) ?? 'null';
}

/**
 * What decides whether two workbooks store the same thing: canonical JSON, with
 * each filter column's kept values sorted (they are a set; OK in the filter
 * menu writes them in the menu's order).
 */
function comparable(workbook) {
  const sheets = (workbook?.sheets ?? []).map((sheet) =>
    sheet?.filter?.columns
      ? {
          ...sheet,
          filter: {
            ...sheet.filter,
            columns: sheet.filter.columns.map((c) => ({ ...c, values: [...(c.values ?? [])].sort() })),
          },
        }
      : sheet
  );
  return canonicalJSON({ ...workbook, sheets });
}

const defaultDeps = {
  load: loadSpreadsheetModule,
  schedule: scheduleMount,
  create: createGrid,
  fitHeight: followGridHeight,
  fetch: (...args) => globalThis.fetch(...args),
  win: () => globalThis.window,
  /** The Note's table blocks, in order, read when needed (never cached) */
  tables: () => [],
  /** Whether Done is running */
  leaving: () => false,
  refit: (grid) => grid.updateComplete.then(() => fitGridHeight(grid)),
  now: () => Date.now(),
  sleep: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
};

const isQueryTable = (block) => block?.content?.queryId != null;

/** A Table block's place among the Note's tables, from 1 */
function tableNumber(tables, tableId) {
  return tables.findIndex((t) => t.id === tableId) + 1;
}

/** How the Link control names a table: its number, then its columns and rows */
function tableOptionLabel(table, n) {
  if (isQueryTable(table)) return `Table ${n}: saved query`;
  const columns = Array.isArray(table.content?.columns) ? table.content.columns : [];
  const labels = columns.map((c) => (typeof c === 'string' ? c : typeof c?.label === 'string' ? c.label : '')).filter(Boolean);
  const shown = labels.length > 4 ? [...labels.slice(0, 4), '…'] : labels;
  const rows = Array.isArray(table.content?.rows) ? table.content.rows.length : 0;
  return `Table ${n}: ${shown.length ? shown.join(', ') : 'no columns'} (${rows} ${rows === 1 ? 'row' : 'rows'})`;
}

/** A copy of a sheet's cells: the grid keeps the map it is given */
const copyCells = (cells) => new Map([...cells].map(([key, cell]) => [key, { ...cell }]));

/**
 * @param {{ id: number, content: any }} block
 * @param {number} noteId
 * @param {(blockId: number, hook: () => Promise<void>) => () => void} registerLeaveEditHook
 * @param {Partial<typeof defaultDeps>} [overrides] - for tests
 */
export function blockSpreadsheet(block, noteId, registerLeaveEditHook, overrides = {}) {
  const deps = { ...defaultDeps, ...overrides };
  const blockId = block.id;
  const mountedContent = block.content;

  // Kept out of the reactive state: Alpine would wrap the grid in a proxy
  let grid = null;
  let mod = null;
  let toolbar = null;
  let host = null;
  let destroyed = false;
  let editMode = false;
  // Whether the editing toolbar is wanted: only the spreadsheet being worked on shows
  // it. A separate flag from editMode, which owns the grid's readOnly.
  let toolbarShown = false;
  let unregister = null;
  let unregisterSave = null;
  /** The component's own element: the save-status event goes out from it ($el is the caller inside a method) */
  let root = null;
  /** The flush in progress, shared by every caller (Done, Retry, the bar) so a failure is retried once */
  let flushing = null;
  let removeListeners = () => {};
  const save = {
    editRevision: 0,
    savedRevision: 0,
    savedContent: mountedContent,
    savedKey: canonicalJSON(mountedContent),
    viewChanged: false,
    timer: null,
    /** The save running, or null: the single save slot */
    running: null,
  };

  const dirty = () => save.editRevision > save.savedRevision;

  // ── Linked sheets ──
  /**
   * By sheet id: { tableId, gen, inFlight, query, error, kind, result, appliedKey }.
   * `gen` advances with every fetch and every change that makes a response
   * stale, so a late one is dropped. `query` is the last query data fetched.
   */
  const links = new Map();
  /** The component, for its reactive fields: set by init() and the x-effect */
  let ui = null;
  let replacing = null;
  let replaceAgain = false;
  let resolveDestroyed;
  const destroyedSignal = new Promise((resolve) => (resolveDestroyed = resolve));
  /** Resolved whenever a query fetch starts or ends, so the mount wait looks again */
  let wakeFetchWait = () => {};
  const fetchesChanged = () => new Promise((resolve) => (wakeFetchWait = resolve));
  const notifyFetches = () => wakeFetchWait();

  const tableById = (id) => deps.tables().find((t) => t.id === id);

  /** Read the linked sheets of a workbook, keeping what is known of each link still there */
  function syncLinks(workbook) {
    const seen = new Set();
    for (const sheet of workbook?.sheets ?? []) {
      const tableId = linkedTableId(sheet);
      if (tableId === null) continue;
      seen.add(sheet.id);
      const entry = links.get(sheet.id);
      if (entry?.tableId === tableId) continue;
      if (entry) entry.gen++;
      links.set(sheet.id, newEntry(tableId));
    }
    for (const [id, entry] of links) {
      if (!seen.has(id)) {
        entry.gen++;
        links.delete(id);
      }
    }
  }

  function newEntry(tableId) {
    return { tableId, gen: 0, inFlight: null, query: null, error: '', kind: 'missing', result: null, appliedKey: null };
  }

  /** The cells a linked sheet shows now, from its table (a query table's last rows) */
  function compute(entry) {
    const table = tableById(entry.tableId);
    if (!table || (!isQueryTable(table) && entry.kind === 'query')) {
      // Gone, or no longer a query: a response still coming is for a table that is not there
      if (entry.inFlight) {
        entry.gen++;
        entry.inFlight = null;
        notifyFetches();
      }
      entry.query = null;
      entry.error = '';
    }
    if (!table) {
      entry.kind = 'missing';
      entry.result = tableToSheetCells({}, mod);
    } else if (isQueryTable(table)) {
      entry.kind = 'query';
      entry.result = tableToSheetCells({ kind: 'query', ...(entry.query ?? {}) }, mod);
    } else {
      entry.kind = 'manual';
      // Only what the table renders: its content may hold any other key
      entry.result = tableToSheetCells({ kind: 'manual', columns: table.content?.columns, rows: table.content?.rows }, mod);
    }
  }

  function computeAll() {
    if (!mod) return;
    for (const entry of links.values()) compute(entry);
  }

  /**
   * Run a linked query table's saved query, as the viewer, with its stored
   * parameters: the request sends none, so it never runs a configuration that
   * has not been saved.
   */
  function fetchQuery(entry) {
    const gen = ++entry.gen;
    const run = (async () => {
      let data = null;
      let error = '';
      try {
        const res = await deps.fetch(`/v1/note/block/table/query?blockId=${entry.tableId}`);
        const body = await res.json().catch(() => ({}));
        if (res.ok) data = { columns: body.columns ?? [], rows: body.rows ?? [] };
        else error = body.error || `The table's query could not run (${res.status}).`;
      } catch {
        error = "The table's query could not run.";
      }
      if (gen !== entry.gen || destroyed) return;
      entry.query = data;
      entry.error = error;
      refresh();
    })();
    entry.inFlight = run;
    notifyFetches();
    run.finally(() => {
      if (entry.inFlight === run) entry.inFlight = null;
      notifyFetches();
    });
    return run;
  }

  /** Fetch every linked query table of this Note; no request for any other id */
  function fetchQueries(tableId = null) {
    for (const entry of links.values()) {
      if (tableId !== null && entry.tableId !== tableId) continue;
      if (isQueryTable(tableById(entry.tableId))) fetchQuery(entry);
    }
  }

  const anyInFlight = () => [...links.values()].some((e) => e.inFlight);

  /** Wait until no linked query is being fetched, a newer one included, or the deadline */
  async function waitForQueries(deadline) {
    for (;;) {
      const left = deadline - deps.now();
      if (!anyInFlight() || left <= 0 || destroyed) return;
      // Only the newest fetch of each sheet counts: one that replaced an older one wakes this
      await Promise.race([fetchesChanged(), deps.sleep(left), destroyedSignal]);
    }
  }

  /** The workbook and cells to load: linked sheets at their tables' sizes */
  function loadInput(workbook) {
    syncLinks(workbook);
    computeAll();
    // Keyed by sheet id, which may be any id y11n allows, `__proto__` included
    const sizes = Object.create(null);
    const sheetCells = Object.create(null);
    for (const [id, entry] of links) {
      sizes[id] = entry.result.size;
      sheetCells[id] = copyCells(entry.result.cells);
    }
    return { workbook: withLinkedSizes(workbook, sizes), sheetCells: links.size ? sheetCells : undefined };
  }

  /** After a load: what each sheet holds, and every linked sheet protected */
  function afterLoad() {
    for (const entry of links.values()) entry.appliedKey = entry.result && cellsKey(entry.result);
    for (const info of grid.getSheetInfo()) {
      if (!links.has(info.id)) continue;
      if (grid.getSheetProtection(info.name)?.allowFilter !== false) grid.setSheetProtection(info.name, LINKED_PROTECTION);
    }
  }

  /**
   * Give the grid what changed. Waits for the grid to settle: replacing a
   * sheet's data cancels a pending cut. Replacements that arrive meanwhile
   * are applied together.
   */
  function scheduleReplace() {
    if (!grid || links.size === 0) return;
    if (replacing) {
      replaceAgain = true;
      return;
    }
    replacing = replaceUntilCurrent();
  }

  async function replaceUntilCurrent() {
    try {
      do {
        replaceAgain = false;
        await grid.settle();
        if (destroyed) return;
        const present = new Set(grid.getSheetInfo().map((s) => s.id));
        let changed = false;
        for (const [id, entry] of links) {
          if (!present.has(id) || !entry.result) continue;
          const key = cellsKey(entry.result);
          if (key === entry.appliedKey) continue;
          grid.replaceSheetData(id, copyCells(entry.result.cells), entry.result.size);
          entry.appliedKey = key;
          changed = true;
        }
        if (changed) deps.refit(grid);
      } while (replaceAgain);
    } finally {
      // Synchronously after the loop's last check: a refresh in any later microtask starts a new run
      replacing = null;
    }
  }

  /** Recompute every linked sheet, give the grid what changed, and update the list */
  function refresh() {
    if (!mod) return;
    computeAll();
    scheduleReplace();
    renderLinks();
  }

  /** The sheet names the grid (or, before it loads, the stored workbook) has, by id */
  function sheetNames() {
    if (grid) return new Map(grid.getSheetInfo().map((s) => [s.id, s.name]));
    return new Map((mountedContent?.sheets ?? []).map((s) => [s.id, s.name]));
  }

  /** The list under the grid: each linked sheet, its table, and what is wrong with it */
  function renderLinks() {
    if (!ui) return;
    const names = sheetNames();
    const tables = deps.tables();
    ui.linkedSheets = [...links].map(([id, entry]) => {
      const name = names.get(id) ?? '';
      const n = tableNumber(tables, entry.tableId);
      let message = '';
      if (entry.kind === 'missing') message = `The table linked as ‘${name}’ is no longer in this note.`;
      else if (entry.error) message = entry.error;
      else if (entry.result) message = truncationMessage(name, entry.result);
      return { id, name, table: n > 0 ? `Table ${n}` : 'a missing table', message };
    });
    ui.structureLocked = !!grid?.structureProtected;
  }

  function uniqueSheetName(base) {
    const taken = new Set(grid.sheets.map((n) => n.toLowerCase()));
    if (!taken.has(base.toLowerCase())) return base;
    for (let k = 2; ; k++) {
      const name = `${base} (${k})`;
      if (!taken.has(name.toLowerCase())) return name;
    }
  }

  return {
    /** 'loading' | 'ready' | 'failed' */
    status: 'loading',
    /** Why the grid could not be shown */
    loadError: '',
    /** Why the last save failed, until one succeeds */
    error: '',
    /** The linked sheets, for the list under the grid: { id, name, table, message } */
    linkedSheets: [],
    /** Whether the workbook's structure is protected, which refuses a new sheet */
    structureLocked: false,
    linkMenuOpen: false,
    linkBusy: false,
    /** Said politely once a table is linked */
    linkAnnouncement: '',
    /** Why the last link failed */
    linkError: '',

    /** What the Link control offers: the tables not linked yet, or why there is nothing */
    get linkControl() {
      const tables = deps.tables();
      const linked = new Set(this.linkedSheets.map((l) => l.table));
      const options = tables
        .map((t, i) => ({ id: t.id, n: i + 1, table: t }))
        .filter((o) => !linked.has(`Table ${o.n}`))
        .map((o) => ({ id: o.id, label: tableOptionLabel(o.table, o.n) }));
      let reason = '';
      if (this.structureLocked) reason = "The workbook's structure is protected.";
      else if (tables.length === 0) reason = 'This note has no table blocks to link.';
      else if (options.length === 0) reason = 'Every table in this note is linked.';
      return { options: reason ? [] : options, reason };
    },

    /** Follows the Note's table blocks (`x-effect`): a manual table's edits show at once */
    setLinkedTables(tables) {
      ui = this;
      // Read for Alpine: the effect reruns when a table's content changes
      for (const t of tables) void t.content;
      refresh();
    },

    async init() {
      const component = this;
      ui = this;
      root = this.$el;
      host = root.querySelector('[data-spreadsheet-host]');
      // Registered before the import: a Done that starts while it loads has nothing to wait for
      unregister = registerLeaveEditHook(blockId, () => this._leaveEdit());
      // The block editor shows this block's saves like any block's: Retry saves again,
      // Discard puts the last saved workbook back. It takes the handlers from this event
      // and leaves the function that unregisters them in `detail.unregister`.
      const registration = {
        id: blockId,
        handlers: { retry: () => this._retry(), discard: () => this._discard() },
        unregister: null,
      };
      root.dispatchEvent(new CustomEvent('block-save-handlers', { bubbles: true, detail: registration }));
      unregisterSave = registration.unregister;
      const win = deps.win();
      const onTableSaved = (e) => component._onTableSaved(e.detail?.blockId);
      win.addEventListener('mah:block-saved', onTableSaved);
      removeListeners = () => win.removeEventListener('mah:block-saved', onTableSaved);
      try {
        mod = await deps.load();
      } catch {
        if (!destroyed) this._fail(LOAD_FAILURE);
        return;
      }
      if (destroyed) return;
      syncLinks(mountedContent);
      computeAll();
      fetchQueries();
      renderLinks();
      // Formulas and stored filters are computed once, at the load: with the
      // query rows when they come within the deadline. Waited for outside the
      // shared mount queue, so a slow query holds up no other block.
      const deadline = deps.now() + QUERY_WAIT_MS;
      for (;;) {
        await waitForQueries(deadline);
        if (destroyed) return;
        const result = await deps.schedule(() => {
          if (destroyed || !host?.isConnected) return;
          // A fetch started while this waited in the queue (a parameter saved meanwhile)
          if (anyInFlight() && deps.now() < deadline) return 'wait';
          return this._mount(component);
        });
        if (result !== 'wait') return;
      }
    },

    /** Create the grid (in the mount queue's task) */
    _mount(component) {
      const input = loadInput(mountedContent);
      try {
        grid = deps.create(host.ownerDocument, input.workbook, { readOnly: !editMode, sheetCells: input.sheetCells });
      } catch (err) {
        // Never saved over: there is no grid to save from
        this._fail(err instanceof mod.WorkbookError ? err.message : LOAD_FAILURE);
        return;
      }
      afterLoad();
      // What the grid saves for the stored workbook as loaded: the baseline a later
      // snapshot is compared with (stored content may omit what the grid writes,
      // an empty sheet's `cells`, or hold fields it drops)
      save.savedKey = comparable(storedWorkbook(grid.getWorkbook()));
      const onChange = (e) => component._onChange(e);
      for (const type of CHANGE_EVENTS) grid.addEventListener(type, onChange);
      grid.addEventListener('sheets-change', () => component._onSheetsChange());
      grid.addEventListener('protection-change', () => renderLinks());
      {
        const win = deps.win();
        const onPageHide = () => component._saveOnPageHide();
        const onHidden = () => {
          if (win.document?.visibilityState === 'hidden') component._saveNow();
        };
        win.addEventListener('pagehide', onPageHide);
        win.document?.addEventListener('visibilitychange', onHidden);
        const removeTableSaved = removeListeners;
        removeListeners = () => {
          removeTableSaved();
          win.removeEventListener('pagehide', onPageHide);
          win.document?.removeEventListener('visibilitychange', onHidden);
        };
      }
      host.append(grid);
      if (toolbarShown) this._addToolbar();
      this.status = 'ready';
      renderLinks();
      // A query that came after the load (past the deadline) fills its sheet now
      scheduleReplace();
      return deps.fitHeight(grid);
    },

    destroy() {
      destroyed = true;
      resolveDestroyed();
      for (const entry of links.values()) entry.gen++;
      clearTimeout(save.timer);
      save.timer = null;
      removeListeners();
      unregister?.();
      unregisterSave?.();
    },

    /** A block of this Note was saved: a linked query table runs its saved query again */
    _onTableSaved(tableId) {
      if (destroyed || !mod || ![...links.values()].some((e) => e.tableId === tableId)) return;
      if (isQueryTable(tableById(tableId))) fetchQueries(tableId);
      refresh();
    },

    /** A tab was added, removed, renamed or moved: a removed linked sheet is no longer linked */
    _onSheetsChange() {
      const present = new Set(grid.getSheetInfo().map((s) => s.id));
      for (const [id, entry] of links) {
        if (!present.has(id)) {
          entry.gen++;
          links.delete(id);
        }
      }
      renderLinks();
    },

    /**
     * Link a table block of this Note as a new protected local sheet. Done
     * must not be running: the leave-edit hook may already have saved.
     */
    async linkTable(tableId) {
      if (this.linkBusy || deps.leaving() || !grid || !editMode || destroyed) return;
      const tables = deps.tables();
      const n = tableNumber(tables, tableId);
      if (n === 0) return;
      this.linkBusy = true;
      this.linkError = '';
      try {
        // A paste still being applied would refuse to show the new sheet
        await grid.settle();
        if (deps.leaving() || !editMode || destroyed) return;
        // The table may have been deleted, or linked, while the grid settled
        if (tableNumber(deps.tables(), tableId) !== n || !this.linkControl.options.some((o) => o.id === tableId)) return;
        const name = grid.addSheet(uniqueSheetName(`Table ${n}`), {
          local: true,
          meta: { mahresources: { tableBlockId: tableId } },
          activate: true,
          rows: 1,
          cols: 1,
        });
        const id = grid.getSheetId(name);
        const entry = newEntry(tableId);
        links.set(id, entry);
        compute(entry);
        grid.replaceSheetData(id, copyCells(entry.result.cells), entry.result.size);
        entry.appliedKey = cellsKey(entry.result);
        grid.setSheetProtection(name, LINKED_PROTECTION);
        if (entry.kind === 'query') fetchQuery(entry);
        // addSheet() from code emits a programmatic operation, which is not an edit
        this._markEdited();
        this.linkMenuOpen = false;
        renderLinks();
        deps.refit(grid);
        // The new sheet's cells render first: focus goes to its active cell
        await grid.updateComplete;
        grid.focus();
        this.linkAnnouncement = `Linked Table ${n} as the sheet ‘${name}’.`;
      } catch (err) {
        this.linkError = err?.message || 'The table could not be linked.';
      } finally {
        this.linkBusy = false;
      }
    },

    /** Follows blockEditor's edit mode (`x-effect`). */
    setEditMode(on) {
      on = !!on;
      if (on === editMode) return;
      editMode = on;
      // Done saved every block: a linked query table reads its committed
      // configuration (also before the grid mounts: the fetch it waits for may be older)
      if (!on) fetchQueries();
      if (!grid) return;
      if (on) {
        // A column resize started in view mode would commit after this
        grid.cancelGestures();
        if (save.viewChanged) {
          // Filters and widths changed while viewing are not kept
          const input = loadInput(save.savedContent);
          grid.loadWorkbook(input.workbook, input.sheetCells ? { sheetCells: input.sheetCells } : undefined);
          afterLoad();
          renderLinks();
          save.viewChanged = false;
        }
        grid.readOnly = false;
      } else {
        grid.readOnly = true;
        this.setToolbarShown(false);
      }
    },

    /**
     * Shows or removes the editing toolbar above the grid, and nothing else: the grid
     * and its state are untouched (the toolbar is a separate element targeting the
     * grid), so collapsing it loses nothing. Follows whether this block is the one
     * being worked on (`x-effect`); setEditMode owns the grid's readOnly.
     */
    setToolbarShown(on) {
      on = !!on;
      toolbarShown = on;
      if (!on) this.linkMenuOpen = false;
      if (!grid) return;
      if (on) this._addToolbar();
      else {
        toolbar?.remove();
        toolbar = null;
      }
    },

    _fail(message) {
      this.status = 'failed';
      this.loadError = message;
    },

    _addToolbar() {
      if (toolbar || !grid) return;
      toolbar = host.ownerDocument.createElement('y11n-toolbar');
      toolbar.target = grid;
      host.insertBefore(toolbar, grid);
    },

    _onChange(e) {
      if (e.composedPath()[0] !== grid) return;
      const source = e.type === 'operation' ? e.detail?.transaction?.source : e.detail?.source;
      if (source === 'programmatic' || source === 'remote') return;
      if (grid.readOnly) {
        save.viewChanged = true;
        return;
      }
      this._markEdited();
    },

    /** Count an edit and save it after the debounce */
    _markEdited() {
      save.editRevision++;
      clearTimeout(save.timer);
      save.timer = setTimeout(() => {
        save.timer = null;
        if (dirty() && !save.running && !destroyed) this._save().catch(() => {});
      }, SAVE_DEBOUNCE_MS);
    },

    /** A pending debounce, sent now (the tab is being hidden). */
    _saveNow() {
      if (!save.timer) return;
      clearTimeout(save.timer);
      save.timer = null;
      if (dirty() && !save.running) this._save().catch(() => {});
    },

    /**
     * One save. Takes the save slot before its first await, so two never
     * overlap. Rejects with the reason it did not save; the block stays dirty.
     */
    _save({ keepalive = false } = {}) {
      // Whether a request went out: only then is "saving" reported, and "saved" closes it
      let sent = false;
      const hadError = !!this.error;
      const run = (async () => {
        if (!keepalive) await grid.settle();
        const revision = save.editRevision;
        // Linked sheets as stored: their size and layout follow the table, and are not saved
        const workbook = storedWorkbook(grid.getWorkbook());
        try {
          mod.parseWorkbook(workbook);
        } catch (err) {
          // Stored, it would not load again
          throw new Error(err?.message || 'The spreadsheet could not be saved.');
        }
        const json = JSON.stringify(workbook);
        const key = comparable(workbook);
        if (key === save.savedKey) {
          // Nothing stored changed (a filter reapplied as it was): sending it
          // would only overwrite a newer save from elsewhere
          save.savedRevision = Math.max(save.savedRevision, revision);
          return;
        }
        sent = true;
        this._report('saving');
        const res = await deps.fetch(`/v1/note/block?id=${blockId}&noteId=${noteId}`, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: `{"content":${json}}`,
          keepalive,
        });
        if (!res.ok) {
          const body = await res.json().catch(() => ({}));
          const failure = new Error(body.error || `Failed to save the spreadsheet: ${res.status}`);
          failure.status = res.status;
          throw failure;
        }
        save.savedRevision = Math.max(save.savedRevision, revision);
        save.savedContent = workbook;
        save.savedKey = key;
      })();
      // The revision the snapshot can at most hold: edits past it are newer than this save
      const startedAt = save.editRevision;
      save.running = run;
      run.then(
        () => {
          this.error = '';
          // Nothing was sent (the workbook equals what is saved): that still ends an
          // earlier failure, as a hand revert does
          if (sent) this._report('saved');
          else if (hadError) this._report('idle');
        },
        (err) => {
          this.error = err.message;
          this._report('error', err.status === 401 ? SIGNED_OUT : err.status === 403 ? CANNOT_EDIT : err.message, err.status);
        }
      ).finally(() => {
        if (save.running === run) save.running = null;
        // Edits made while it ran are saved next, also after a failure; a failure with
        // nothing newer waits for the next edit or Done instead of retrying in a loop
        const newer = save.editRevision > startedAt;
        if (!destroyed && dirty() && !save.timer && (!this.error || newer)) {
          save.timer = setTimeout(() => {
            save.timer = null;
            if (dirty() && !save.running && !destroyed) this._save().catch(() => {});
          }, SAVE_DEBOUNCE_MS);
        }
      });
      return run;
    },

    /** Save until clean. Rejects with the first failure. Callers share one flush. */
    _flush() {
      if (!flushing) {
        flushing = this._flushLoop().finally(() => {
          flushing = null;
        });
      }
      return flushing;
    },

    async _flushLoop() {
      clearTimeout(save.timer);
      save.timer = null;
      for (;;) {
        if (save.running) {
          await save.running.catch(() => {});
          continue;
        }
        if (!dirty()) return;
        await this._save();
      }
    },

    /**
     * Tell the block editor how a save is going (it handles this event on its root):
     * saving, saved, idle (no unsaved edit is left, which clears an earlier error) or
     * error with the message its error line shows.
     */
    _report(status, message, http) {
      if (destroyed) return;
      root?.dispatchEvent(new CustomEvent('block-save-status', { bubbles: true, detail: { id: blockId, status, message, http } }));
    },

    /** The block editor's Retry: save again. A failure is reported by the save itself. */
    async _retry() {
      if (!grid || destroyed) return;
      await this._flush().catch(() => {});
    },

    /** The block editor's Discard: the last saved workbook goes back into the grid. */
    async _discard() {
      clearTimeout(save.timer);
      save.timer = null;
      if (save.running) await save.running.catch(() => {});
      clearTimeout(save.timer);
      save.timer = null;
      save.savedRevision = save.editRevision;
      this.error = '';
      if (grid && !destroyed) {
        const input = loadInput(save.savedContent);
        grid.loadWorkbook(input.workbook, input.sheetCells ? { sheetCells: input.sheetCells } : undefined);
        afterLoad();
        renderLinks();
        save.viewChanged = false;
      }
      this._report('idle');
    },

    /** Done: end the edit and any drag now, then save what is left. */
    _leaveEdit() {
      if (!grid) return Promise.resolve();
      grid.commitEdit();
      grid.cancelGestures();
      return (async () => {
        await grid.settle();
        // An edit open while a paste was still being applied stayed open: commit it now
        grid.commitEdit();
        await this._flush();
      })();
    },

    /**
     * The page is going away: send an unsaved edit as a keepalive request,
     * if that can be done right now and in order. Best effort: see D4.
     */
    _saveOnPageHide() {
      if (!grid || destroyed || !dirty() || save.running || grid.busy) return;
      // Measured as sent: a linked sheet's widths are not part of it
      const json = JSON.stringify(storedWorkbook(grid.getWorkbook()));
      if (new TextEncoder().encode(json).length + 16 > KEEPALIVE_MAX_BYTES) return;
      clearTimeout(save.timer);
      save.timer = null;
      this._save({ keepalive: true }).catch(() => {});
    },
  };
}
