/**
 * Loads `y11n-spreadsheet` for Spreadsheet blocks (ADR 0013), on the note page
 * and on share pages.
 *
 * The package is imported from its `standalone` entry, which bundles its own
 * Lit and imports nothing, so it loads as one lazy chunk that never pulls in
 * `main.js` a second time (`vite.config.mjs` checks the chunk). It registers
 * six custom elements. A plugin script may have registered one of those tags
 * first: the import then throws, or the tag is someone else's class, and an
 * element created anyway would run the plugin's code with the block's data.
 * Either way the load fails and no element is created (as for image
 * comparison, `imageCompareLoader.js`).
 */

import { LINKED_PROTECTION, linkedTableId, tableToSheetCells, truncationMessage, withLinkedSizes } from './linkedTables.js';

const TAGS = {
  'y11n-spreadsheet': 'Y11nSpreadsheet',
  'y11n-formula-bar': 'Y11nFormulaBar',
  'y11n-toolbar': 'Y11nToolbar',
  'y11n-conditional-format-dialog': 'Y11nConditionalFormatDialog',
  'y11n-name-manager': 'Y11nNameManager',
  'y11n-sheet-tabs': 'Y11nSheetTabs',
};

/** Shown in a block whose component could not load */
export const LOAD_FAILURE = 'The spreadsheet could not load.';

/** Milliseconds a recalculation may take before unfinished formulas show #BUSY! */
export const CALC_BUDGET_MS = 1000;

/** px: y11n's row height (`--ls-cell-height`), and how many rows a block shows before it scrolls */
const ROW_HEIGHT = 28;
const MAX_VISIBLE_ROWS = 15;

/**
 * A loader that imports the package once, however many blocks ask, and checks
 * every tag it registers. `load()` resolves to the module or rejects.
 *
 * @param {() => Promise<any>} importer
 * @param {() => CustomElementRegistry | undefined} registry
 */
export function createSpreadsheetLoader(importer, registry = () => globalThis.customElements) {
  let loading = null;
  return {
    load() {
      if (!loading) {
        loading = Promise.resolve()
          .then(importer)
          .then((mod) => {
            const elements = registry();
            for (const [tag, name] of Object.entries(TAGS)) {
              if (!mod?.[name] || !elements || elements.get(tag) !== mod[name]) {
                throw new Error(`<${tag}> is registered by another script, not by the y11n-spreadsheet package`);
              }
            }
            return mod;
          });
        loading.catch((err) => console.error('The spreadsheet component could not load.', err));
      }
      return loading;
    },
  };
}

const defaultLoader = createSpreadsheetLoader(() => import('y11n-spreadsheet/standalone'));

/** The package, imported once and checked. */
export function loadSpreadsheetModule() {
  return defaultLoader.load();
}

let mountQueue = Promise.resolve();

/**
 * Run `fn` in a task of its own, after every mount scheduled before it.
 * Loading a workbook computes it synchronously, so grids waiting on the same
 * import would otherwise load back to back without letting input through.
 *
 * @template T
 * @param {() => T} fn
 * @returns {Promise<T>}
 */
export function scheduleMount(fn) {
  const run = mountQueue.then(() => new Promise((resolve) => setTimeout(resolve, 0))).then(fn);
  mountQueue = run.catch(() => {});
  return run;
}

/**
 * Create a grid for `workbook`, load it and return it, not yet inserted.
 * Throws the package's `WorkbookError` when the workbook cannot load.
 *
 * @param {Document} doc
 * @param {any} workbook
 * @param {{ readOnly: boolean, sheetCells?: Record<string, any> }} options - `sheetCells`:
 *   the cells of linked sheets, by sheet id (ADR 0014)
 */
export function createGrid(doc, workbook, { readOnly, sheetCells }) {
  const grid = doc.createElement('y11n-spreadsheet');
  grid.locale = 'en-US';
  grid.calcBudget = CALC_BUDGET_MS;
  grid.readOnly = readOnly;
  // Tabs also with one sheet, so a sheet can be added
  grid.sheetTabs = true;
  grid.loadWorkbook(workbook, sheetCells ? { sheetCells } : undefined);
  return grid;
}

/**
 * Size a grid to its shown sheet: every row and the header up to 15 rows,
 * then the grid scrolls inside the block. The bars (formula bar, sheet tabs,
 * status bar) are measured, as they come and go.
 *
 * @param {any} grid - a connected, rendered `<y11n-spreadsheet>`
 */
export function fitGridHeight(grid) {
  const rows = Math.min(Math.max(1, Number(grid.rows) || 1), MAX_VISIBLE_ROWS);
  const area = (rows + 1) * ROW_HEIGHT;
  const shell = grid.shadowRoot?.querySelector('.ls-grid-shell');
  const bars = shell ? Math.max(0, grid.offsetHeight - shell.offsetHeight) : 0;
  const height = `${area + bars}px`;
  if (grid.style.height !== height) grid.style.height = height;
}

/** Keep a grid's height fitted to the sheet it shows. */
export function followGridHeight(grid) {
  const refit = () => grid.updateComplete.then(() => fitGridHeight(grid));
  for (const type of ['structure-change', 'sheet-change', 'sheets-change', 'workbook-load']) {
    grid.addEventListener(type, refit);
  }
  return refit();
}

/**
 * Share pages: mount a read-only grid in every Spreadsheet block placeholder.
 * Nothing is imported when the page has none.
 *
 * @param {Document} [doc]
 * @param {() => Promise<any>} [load]
 */
export async function mountSharedSpreadsheets(doc = document, load = loadSpreadsheetModule) {
  const slots = [...doc.querySelectorAll('.shared-spreadsheet[data-spreadsheet-workbook]')];
  if (slots.length === 0) return;
  let mod;
  try {
    mod = await load();
  } catch {
    for (const slot of slots) setStatus(slot, LOAD_FAILURE);
    return;
  }
  for (const slot of slots) {
    await scheduleMount(() => {
      if (!slot.isConnected) return;
      let grid;
      let linked;
      try {
        const workbook = JSON.parse(slot.getAttribute('data-spreadsheet-workbook'));
        linked = sharedLinkedSheets(workbook, slot.getAttribute('data-spreadsheet-tables'), mod);
        grid = createGrid(doc, withLinkedSizes(workbook, linked.sizes), { readOnly: true, sheetCells: linked.sheetCells });
      } catch (err) {
        setStatus(slot, err instanceof mod.WorkbookError ? err.message : LOAD_FAILURE);
        return;
      }
      if (linked.sheetCells) {
        for (const info of grid.getSheetInfo()) {
          if (linked.sizes[info.id]) grid.setSheetProtection(info.name, LINKED_PROTECTION);
        }
      }
      setStatus(slot, '');
      slot.append(grid);
      if (linked.messages.length) {
        const list = doc.createElement('ul');
        list.className = 'shared-spreadsheet-links mt-2 text-sm text-stone-600';
        for (const message of linked.messages) {
          const item = doc.createElement('li');
          item.textContent = message;
          list.append(item);
        }
        slot.append(list);
      }
      return followGridHeight(grid);
    });
  }
}

/**
 * The cells, sizes and messages of a shared workbook's linked sheets, from the
 * tables the share page embeds (ADR 0014). A link with no embedded table is
 * not a table of this Note: an empty sheet.
 */
function sharedLinkedSheets(workbook, tablesJSON, mod) {
  let tables = {};
  try {
    tables = JSON.parse(tablesJSON || '{}') ?? {};
  } catch {
    tables = {};
  }
  // Keyed by sheet id, which may be any id y11n allows, `__proto__` included
  const sizes = Object.create(null);
  const sheetCells = Object.create(null);
  const messages = [];
  for (const sheet of workbook?.sheets ?? []) {
    const tableId = linkedTableId(sheet);
    if (tableId === null) continue;
    const table = Object.prototype.hasOwnProperty.call(tables, String(tableId)) ? tables[String(tableId)] : null;
    const result = tableToSheetCells(table ?? {}, mod);
    sizes[sheet.id] = result.size;
    sheetCells[sheet.id] = result.cells;
    const message = table ? truncationMessage(sheet.name, result) : `The table linked as ‘${sheet.name}’ is no longer in this note.`;
    if (message) messages.push(message);
  }
  return { sizes, sheetCells: Object.keys(sizes).length ? sheetCells : undefined, messages };
}

function setStatus(slot, text) {
  const status = slot.querySelector('.shared-spreadsheet-status');
  if (!status) return;
  status.textContent = text;
  status.hidden = text === '';
}
