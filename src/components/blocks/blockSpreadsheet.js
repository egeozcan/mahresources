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

import {
  LOAD_FAILURE,
  createGrid,
  followGridHeight,
  loadSpreadsheetModule,
  scheduleMount,
} from '../spreadsheetLoader.js';

const SAVE_DEBOUNCE_MS = 500;
/** The browser lets keepalive requests carry 64 KiB in all; this leaves room for others */
const KEEPALIVE_MAX_BYTES = 60 * 1024;
/** Events that report a change to what the grid saves */
const CHANGE_EVENTS = ['operation', 'filter-change'];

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
};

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
  let unregister = null;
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

  return {
    /** 'loading' | 'ready' | 'failed' */
    status: 'loading',
    /** Why the grid could not be shown */
    loadError: '',
    /** Why the last save failed, until one succeeds */
    error: '',

    async init() {
      const component = this;
      host = this.$el.querySelector('[data-spreadsheet-host]');
      // Registered before the import: a Done that starts while it loads has nothing to wait for
      unregister = registerLeaveEditHook(blockId, () => this._leaveEdit());
      try {
        mod = await deps.load();
      } catch {
        if (!destroyed) this._fail(LOAD_FAILURE);
        return;
      }
      if (destroyed) return;
      await deps.schedule(() => {
        if (destroyed || !host?.isConnected) return;
        try {
          grid = deps.create(host.ownerDocument, mountedContent, { readOnly: !editMode });
        } catch (err) {
          // Never saved over: there is no grid to save from
          this._fail(err instanceof mod.WorkbookError ? err.message : LOAD_FAILURE);
          return;
        }
        // What the grid saves for the stored workbook as loaded: the baseline a later
        // snapshot is compared with (stored content may omit what the grid writes,
        // an empty sheet's `cells`, or hold fields it drops)
        save.savedKey = comparable(grid.getWorkbook());
        const onChange = (e) => component._onChange(e);
        for (const type of CHANGE_EVENTS) grid.addEventListener(type, onChange);
        const win = deps.win();
        const onPageHide = () => component._saveOnPageHide();
        const onHidden = () => {
          if (win.document?.visibilityState === 'hidden') component._saveNow();
        };
        win.addEventListener('pagehide', onPageHide);
        win.document?.addEventListener('visibilitychange', onHidden);
        removeListeners = () => {
          win.removeEventListener('pagehide', onPageHide);
          win.document?.removeEventListener('visibilitychange', onHidden);
        };
        host.append(grid);
        if (editMode) this._addToolbar();
        this.status = 'ready';
        return deps.fitHeight(grid);
      });
    },

    destroy() {
      destroyed = true;
      clearTimeout(save.timer);
      save.timer = null;
      removeListeners();
      unregister?.();
    },

    /** Follows blockEditor's edit mode (`x-effect`). */
    setEditMode(on) {
      on = !!on;
      if (on === editMode) return;
      editMode = on;
      if (!grid) return;
      if (on) {
        // A column resize started in view mode would commit after this
        grid.cancelGestures();
        if (save.viewChanged) {
          // Filters and widths changed while viewing are not kept
          grid.loadWorkbook(save.savedContent);
          save.viewChanged = false;
        }
        grid.readOnly = false;
        this._addToolbar();
      } else {
        grid.readOnly = true;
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
      const run = (async () => {
        if (!keepalive) await grid.settle();
        const revision = save.editRevision;
        const workbook = grid.getWorkbook();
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
        const res = await deps.fetch(`/v1/note/block?id=${blockId}&noteId=${noteId}`, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: `{"content":${json}}`,
          keepalive,
        });
        if (!res.ok) {
          const body = await res.json().catch(() => ({}));
          throw new Error(body.error || `Failed to save the spreadsheet: ${res.status}`);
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
        },
        (err) => {
          this.error = err.message;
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

    /** Save until clean. Rejects with the first failure. */
    async _flush() {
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
      const json = JSON.stringify(grid.getWorkbook());
      if (new TextEncoder().encode(json).length + 16 > KEEPALIVE_MAX_BYTES) return;
      clearTimeout(save.timer);
      save.timer = null;
      this._save({ keepalive: true }).catch(() => {});
    },
  };
}
