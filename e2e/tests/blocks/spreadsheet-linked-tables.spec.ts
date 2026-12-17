/**
 * Linked sheets on the note page (ADR 0014; plan
 * docs/plans/2026-12-04-spreadsheet-linked-tables.md, Work 4): a Spreadsheet
 * block shows a Table block of its Note as a read-only sheet, against the real
 * y11n-spreadsheet component.
 */
import { test, expect } from '../../fixtures/base.fixture';
import type { Page, Locator, Request } from '@playwright/test';
import type { ApiClient } from '../../helpers/api-client';
import { acceptConfirm } from '../../helpers/confirm-dialog';
import { blockAction, editBlock } from '../../helpers/block-actions';

test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

type Sheet = Record<string, any>;
const workbook = (...sheets: Sheet[]) => ({
  format: 'y11n-workbook',
  version: 1,
  sheets: [{ id: 's1', name: 'Sheet1', rows: 10, cols: 4, cells: {} }, ...sheets],
});
const linkTo = (tableId: number, name = 'Expenses', extra: Sheet = {}) => ({
  id: 'lt', name, rows: 1, cols: 1, cells: {}, local: true, protection: { allowFilter: false },
  meta: { mahresources: { tableBlockId: tableId } }, ...extra,
});
const sheet1 = (cells: Record<string, string>) =>
  ({ id: 's1', name: 'Sheet1', rows: 10, cols: 4, cells: Object.fromEntries(Object.entries(cells).map(([k, v]) => [k, { rawValue: v }])) });

const EXPENSES = {
  columns: [{ id: 'item', label: 'Item' }, { id: 'amount', label: 'Amount' }],
  rows: [{ id: 'r1', item: 'Rent', amount: '900' }, { id: 'r2', item: 'Food', amount: '1,200' }, { id: 'r3', item: 'Tax', amount: '15%' }],
};

let ownerId: number;

test.beforeAll(async ({ apiClient }) => {
  const category = await apiClient.createCategory(`LinkedCat ${Date.now()}`, 'linked table tests');
  const owner = await apiClient.createGroup({ name: `LinkedOwner ${Date.now()}`, categoryId: category.ID });
  ownerId = owner.ID;
});

/** A note with blocks in order; a spreadsheet's content may depend on the ids made before it. */
async function noteWith(apiClient: ApiClient, ...blocks: Array<{ type: string; content: any | ((ids: number[]) => any) }>) {
  const note = await apiClient.createNote({ name: `Linked note ${Date.now()} ${Math.random()}`, ownerId });
  const ids: number[] = [];
  let position = 'b';
  for (const b of blocks) {
    const content = typeof b.content === 'function' ? b.content(ids) : b.content;
    ids.push((await apiClient.createBlock(note.ID, b.type, position, content)).id);
    position += 'b';
  }
  return { noteId: note.ID, ids };
}

const gridOf = (page: Page) => page.locator('[data-spreadsheet-host] y11n-spreadsheet').first();
const cellOf = (grid: Locator, row: number, col: number) => grid.locator(`[data-row="${row}"][data-col="${col}"]`);
const textOf = (grid: Locator, row: number, col: number) => cellOf(grid, row, col).locator('.cell-text');
const tab = (grid: Locator, name: string | RegExp) => grid.locator('y11n-sheet-tabs [role="tab"]', { hasText: name });
const linkButton = (page: Page) => page.getByRole('button', { name: 'Link a table' });
const stored = async (apiClient: ApiClient, id: number) => (await apiClient.getBlock(id)).content as any;
const putFor = (page: Page, blockId: number) =>
  page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes(`/v1/note/block?id=${blockId}&`));

function recordPuts(page: Page, blockId: number) {
  const puts: Request[] = [];
  page.on('request', (r) => {
    if (r.method() === 'PUT' && r.url().includes(`/v1/note/block?id=${blockId}&`)) puts.push(r);
  });
  return puts;
}

async function open(page: Page, noteId: number) {
  await page.goto(`/note?id=${noteId}`);
  await expect(gridOf(page).locator('[role="grid"]')).toBeVisible();
}

async function editBlocks(page: Page) {
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await editBlock(page, page.locator('.block-card[data-block-type="spreadsheet"]').first());
  await expect(page.locator('[data-spreadsheet-host] y11n-toolbar').first()).toBeVisible();
}

async function typeIn(grid: Locator, row: number, col: number, text: string) {
  await cellOf(grid, row, col).click();
  await grid.page().keyboard.type(text);
  await grid.page().keyboard.press('Enter');
}

async function done(page: Page) {
  await page.getByRole('button', { name: 'Done' }).click();
  await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
}

test.describe('Linked sheets', () => {
  test('a manual table links from the control, sums, and comes back after a reload with nothing stored', async ({ page, apiClient }) => {
    const { noteId, ids } = await noteWith(
      apiClient,
      { type: 'table', content: { ...EXPENSES, rows: [...EXPENSES.rows, { id: 'r4', item: '', amount: '' }, { id: 'r5', item: '', amount: '' }] } },
      { type: 'spreadsheet', content: workbook() }
    );
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    const puts = recordPuts(page, ids[1]);
    await linkButton(page).click();
    const saved = putFor(page, ids[1]);
    await page.getByRole('button', { name: 'Table 1: Item, Amount (5 rows)' }).click();
    await saved;
    expect(puts).toHaveLength(1);
    await expect(tab(grid, 'Table 1')).toHaveAttribute('aria-selected', 'true');
    await expect(textOf(grid, 0, 0)).toHaveText('Item');
    await expect(textOf(grid, 2, 1)).toHaveText('1,200');
    await expect(grid.locator('[role="grid"]')).toHaveAttribute('aria-rowcount', '7');
    await expect(page.locator('[aria-live="polite"]', { hasText: 'Linked Table 1 as the sheet ‘Table 1’.' })).toBeAttached();
    await expect(page.getByRole('list', { name: 'Linked sheets' })).toContainText('Table 1: Table 1');

    await tab(grid, 'Sheet1').click();
    const formula = putFor(page, ids[1]);
    await typeIn(grid, 0, 0, "=SUM('Table 1'!B:B)");
    await formula;
    await expect(textOf(grid, 0, 0)).toHaveText('2100.15');
    await done(page);

    const content = await stored(apiClient, ids[1]);
    expect(content.sheets[1]).toEqual({
      id: content.sheets[1].id, name: 'Table 1', rows: 1, cols: 1, cells: {}, local: true,
      protection: { allowFilter: false }, meta: { mahresources: { tableBlockId: ids[0] } },
    });
    expect(JSON.stringify(content)).not.toContain('Rent');

    await open(page, noteId);
    await expect(textOf(gridOf(page), 0, 0)).toHaveText('2100.15');
    await tab(gridOf(page), 'Table 1').click();
    // Two trailing empty rows keep their place
    await expect(gridOf(page).locator('[role="grid"]')).toHaveAttribute('aria-rowcount', '7');
  });

  test('table edits show at once, in edit mode and after Done, and save nothing in the spreadsheet', async ({ page, apiClient }) => {
    const { noteId, ids } = await noteWith(
      apiClient,
      { type: 'table', content: EXPENSES },
      { type: 'spreadsheet', content: (ids: number[]) => workbook(linkTo(ids[0])) }
    );
    await apiClient.updateBlockContent(ids[1], { ...workbook(linkTo(ids[0])), sheets: [sheet1({ '0:0': '=SUM(Expenses!B:B)' }), linkTo(ids[0])] });
    await open(page, noteId);
    const grid = gridOf(page);
    await expect(textOf(grid, 0, 0)).toHaveText('2100.15');
    const puts = recordPuts(page, ids[1]);
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await editBlock(page, page.locator('.block-card[data-block-type="table"]').first());
    await page.getByRole('textbox', { name: 'Amount, row 1' }).fill('1000');
    await expect(textOf(grid, 0, 0)).toHaveText('2200.15');
    await page.getByRole('button', { name: '+ Add row' }).click();
    await page.getByRole('textbox', { name: 'Amount, row 4' }).fill('5');
    await expect(textOf(grid, 0, 0)).toHaveText('2205.15');
    await page.getByRole('button', { name: 'Remove row 1' }).click();
    await expect(textOf(grid, 0, 0)).toHaveText('1205.15');
    await done(page);
    await expect(textOf(grid, 0, 0)).toHaveText('1205.15');
    expect(puts).toHaveLength(0);
    await tab(grid, 'Expenses').click();
    await expect(grid.locator('[role="grid"]')).toHaveAttribute('aria-rowcount', '5');
  });

  test('a table cell with a formula shows as text, and a typed number sums', async ({ page, apiClient }) => {
    const { noteId } = await noteWith(
      apiClient,
      { type: 'table', content: { columns: [{ id: 'a', label: 'A' }], rows: [{ a: '=1+1' }, { a: '00123' }] } },
      { type: 'spreadsheet', content: (ids: number[]) => ({ ...workbook(), sheets: [sheet1({ '0:0': '=SUM(Expenses!A:A)' }), linkTo(ids[0])] }) }
    );
    await open(page, noteId);
    const grid = gridOf(page);
    await expect(textOf(grid, 0, 0)).toHaveText('123');
    await tab(grid, 'Expenses').click();
    await expect(textOf(grid, 1, 0)).toHaveText('=1+1');
  });

  test('shrinking the table under frozen panes and widths: Done saves the linked sheet at 1 x 1', async ({ page, apiClient }) => {
    const wide = {
      columns: ['a', 'b', 'c', 'd', 'e'].map((id) => ({ id, label: id.toUpperCase() })),
      rows: Array.from({ length: 6 }, (_, i) => ({ id: `r${i}`, a: String(i), b: '1', c: '1', d: '1', e: '1' })),
    };
    const { noteId, ids } = await noteWith(
      apiClient,
      { type: 'table', content: wide },
      { type: 'spreadsheet', content: (ids: number[]) => workbook(linkTo(ids[0])) }
    );
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    await tab(grid, 'Expenses').click();
    await grid.evaluate((el: any) => {
      el.frozenRows = 2;
      el.setColumnWidth?.(4, 220);
    });
    await editBlock(page, page.locator('.block-card[data-block-type="table"]').first());
    for (let i = 0; i < 5; i++) await page.getByRole('button', { name: 'Remove row 1' }).first().click();
    await page.getByRole('button', { name: 'Remove column 5: E' }).click();
    await page.getByRole('button', { name: 'Remove column 4: D' }).click();
    await tab(grid, 'Sheet1').click();
    const puts = recordPuts(page, ids[1]);
    await typeIn(grid, 0, 0, 'x');
    await done(page);
    expect(puts).toHaveLength(1);
    const content = await stored(apiClient, ids[1]);
    expect(Object.keys(content.sheets[1]).sort()).toEqual(['cells', 'cols', 'id', 'local', 'meta', 'name', 'protection', 'rows']);
    expect(content.sheets[1]).toMatchObject({ rows: 1, cols: 1, cells: {} });
  });

  test('a linked sheet is read-only: typing does nothing, no filter, and the tab says protected', async ({ page, apiClient }) => {
    const { noteId, ids } = await noteWith(
      apiClient,
      { type: 'table', content: EXPENSES },
      { type: 'spreadsheet', content: (ids: number[]) => workbook(linkTo(ids[0])) }
    );
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    await tab(grid, 'Expenses').click();
    await expect(tab(grid, 'Expenses')).toHaveAccessibleName(/, protected$/);
    const puts = recordPuts(page, ids[1]);
    await cellOf(grid, 1, 0).click();
    await page.keyboard.type('Changed');
    await page.keyboard.press('Enter');
    await expect(textOf(grid, 1, 0)).toHaveText('Rent');
    await expect(page.locator('[data-spreadsheet-host] y11n-toolbar').getByRole('button', { name: /filter/i }).first()).toBeDisabled();
    await page.waitForTimeout(700);
    expect(puts).toHaveLength(0);
  });

  test('renaming the tab is saved and formulas follow; deleting it unlinks the table', async ({ page, apiClient }) => {
    const { noteId, ids } = await noteWith(
      apiClient,
      { type: 'table', content: EXPENSES },
      { type: 'spreadsheet', content: (ids: number[]) => ({ ...workbook(), sheets: [sheet1({ '0:0': '=SUM(Expenses!B:B)' }), linkTo(ids[0])] }) }
    );
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    await tab(grid, 'Expenses').click();
    await tab(grid, 'Expenses').focus();
    await page.keyboard.press('F2');
    await page.keyboard.press('ControlOrMeta+a');
    await page.keyboard.type('Costs');
    const renamed = putFor(page, ids[1]);
    await page.keyboard.press('Enter');
    await renamed;
    await expect(page.getByRole('list', { name: 'Linked sheets' })).toContainText('Costs: Table 1');
    let content = await stored(apiClient, ids[1]);
    expect(content.sheets[0].cells['0:0'].rawValue).toBe('=SUM(Costs!B:B)');
    expect(content.sheets[1]).toMatchObject({ name: 'Costs', local: true });

    await expect(linkButton(page)).toBeDisabled();
    await expect(page.getByText('Every table in this note is linked.')).toBeVisible();
    await tab(grid, 'Costs').focus();
    await page.keyboard.press('Delete');
    const removed = putFor(page, ids[1]);
    await grid.locator('y11n-sheet-tabs').getByRole('button', { name: /^delete/i }).click();
    await removed;
    await expect(page.getByRole('list', { name: 'Linked sheets' })).toBeHidden();
    await expect(linkButton(page)).toBeEnabled();
    content = await stored(apiClient, ids[1]);
    expect(content.sheets).toHaveLength(1);
  });

  test('no linked value is stored after a filter on Sheet1 and a frozen linked sheet', async ({ page, apiClient }) => {
    const { noteId, ids } = await noteWith(
      apiClient,
      { type: 'table', content: { columns: [{ id: 'a', label: 'Secret' }], rows: [{ a: 'zebra-17' }, { a: 'yak-23' }] } },
      { type: 'spreadsheet', content: workbook() }
    );
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    await linkButton(page).click();
    await page.getByRole('button', { name: /^Table 1:/ }).click();
    await grid.evaluate((el: any) => (el.frozenRows = 1));
    await tab(grid, 'Sheet1').click();
    await typeIn(grid, 0, 0, 'Head');
    await typeIn(grid, 1, 0, "='Table 1'!A2");
    await typeIn(grid, 2, 0, "='Table 1'!A3");
    await grid.evaluate((el: any) => el.setFilter({ start: { row: 0, col: 0 }, end: { row: 2, col: 0 } }, [{ col: 0, values: ['yak-23'] }]));
    await done(page);
    const content = await stored(apiClient, ids[1]);
    const raw = JSON.stringify(content);
    // The filter on Sheet1 is saved, keeping only what its author chose to keep
    expect(content.sheets[0].filter.columns).toEqual([{ col: 0, values: ['yak-23'] }]);
    expect(raw).not.toContain('Secret');
    expect(raw).not.toContain('zebra-17');
    expect(raw).not.toContain('frozenRows');
  });

  test('a deleted table empties the sheet and says so', async ({ page, apiClient }) => {
    const { noteId, ids } = await noteWith(
      apiClient,
      { type: 'table', content: EXPENSES },
      { type: 'spreadsheet', content: (ids: number[]) => ({ ...workbook(), sheets: [sheet1({ '0:0': '=SUM(Expenses!B:B)' }), linkTo(ids[0])] }) }
    );
    await open(page, noteId);
    const grid = gridOf(page);
    await expect(textOf(grid, 0, 0)).toHaveText('2100.15');
    // Deleted on this page: the mounted sheet empties at once
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await blockAction(page, page.locator('.block-card').first(), 'delete');
    await acceptConfirm(page);
    await expect(textOf(grid, 0, 0)).toHaveText('0');
    await expect(page.getByText('The table linked as ‘Expenses’ is no longer in this note.')).toBeVisible();
    // And after a reload
    await open(page, noteId);
    await expect(textOf(gridOf(page), 0, 0)).toHaveText('0');
    await expect(page.getByText('The table linked as ‘Expenses’ is no longer in this note.')).toBeVisible();
  });

  test("a link to another note's query table sends no query and shows the message", async ({ page, apiClient }) => {
    const query = await apiClient.createQuery({ name: `Foreign query ${Date.now()}`, text: 'SELECT 42 AS n' });
    const other = await noteWith(apiClient, { type: 'table', content: { queryId: query.ID } });
    const { noteId } = await noteWith(apiClient, { type: 'spreadsheet', content: workbook(linkTo(other.ids[0])) });
    const queries: string[] = [];
    page.on('request', (r) => {
      if (r.url().includes('/v1/note/block/table/query')) queries.push(r.url());
    });
    await open(page, noteId);
    await expect(page.getByText('The table linked as ‘Expenses’ is no longer in this note.')).toBeVisible();
    await tab(gridOf(page), 'Expenses').click();
    await expect(textOf(gridOf(page), 0, 0)).toHaveText('');
    expect(queries).toEqual([]);
  });

  test('an API-written link without protection is protected after load, and after a view filter and Edit Blocks', async ({ page, apiClient }) => {
    const { noteId, ids } = await noteWith(
      apiClient,
      { type: 'table', content: EXPENSES },
      {
        type: 'spreadsheet',
        content: (ids: number[]) => ({
          ...workbook(),
          sheets: [
            { ...sheet1({ '0:0': 'H', '1:0': 'b', '2:0': 'c' }), filter: { range: { start: { row: 0, col: 0 }, end: { row: 2, col: 0 } }, columns: [] } },
            linkTo(ids[0], 'Expenses', { protection: undefined }),
          ],
        }),
      }
    );
    const puts = recordPuts(page, ids[1]);
    await open(page, noteId);
    const grid = gridOf(page);
    await expect(tab(grid, 'Expenses')).toHaveAccessibleName(/, protected$/);
    // A filter the reader sets in view mode: entering edit mode reloads the saved workbook
    await cellOf(grid, 0, 0).locator('.ls-filter-button').click();
    await grid.locator('.ls-filter-menu').getByRole('checkbox', { name: 'b' }).uncheck();
    await grid.locator('.ls-filter-menu').getByRole('button', { name: 'OK' }).click();
    await expect(cellOf(grid, 1, 0)).toBeHidden();
    await editBlocks(page);
    await expect(cellOf(grid, 1, 0)).toBeVisible();
    await expect(tab(gridOf(page), 'Expenses')).toHaveAccessibleName(/, protected$/);
    await page.waitForTimeout(700);
    expect(puts).toHaveLength(0);
  });

  test('a query table links, and a saved parameter change refreshes its rows', async ({ page, apiClient }) => {
    const query = await apiClient.createQuery({ name: `Linked query ${Date.now()}`, text: 'SELECT :n * 10 AS amount UNION ALL SELECT 1' });
    const { noteId, ids } = await noteWith(
      apiClient,
      { type: 'table', content: { queryId: query.ID, queryParams: { n: '2' } } },
      { type: 'spreadsheet', content: (ids: number[]) => ({ ...workbook(), sheets: [sheet1({ '0:0': '=SUM(Expenses!A:A)' }), linkTo(ids[0])] }) }
    );
    await open(page, noteId);
    const grid = gridOf(page);
    await expect(textOf(grid, 0, 0)).toHaveText('21');
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await editBlock(page, page.locator('.block-card[data-block-type="table"]').first());
    const saved = putFor(page, ids[0]);
    await page.getByRole('textbox', { name: 'Parameter value' }).fill('5');
    await page.getByRole('textbox', { name: 'Parameter value' }).blur();
    await saved;
    await expect(textOf(grid, 0, 0)).toHaveText('51');
    await done(page);
    await expect(textOf(grid, 0, 0)).toHaveText('51');
  });

  test('linking a query table while its parameter save is held runs the saved parameter, then the new one', async ({ page, apiClient }) => {
    const query = await apiClient.createQuery({ name: `Linked query hold ${Date.now()}`, text: 'SELECT :n * 10 AS amount' });
    const { noteId, ids } = await noteWith(
      apiClient,
      { type: 'table', content: { queryId: query.ID, queryParams: { n: '2' } } },
      { type: 'spreadsheet', content: workbook() }
    );
    await open(page, noteId);
    await editBlocks(page);
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    await page.route(`**/v1/note/block?id=${ids[0]}&**`, async (route) => {
      if (route.request().method() === 'PUT') await held;
      await route.continue();
    });
    await editBlock(page, page.locator('.block-card[data-block-type="table"]').first());
    await page.getByRole('textbox', { name: 'Parameter value' }).fill('7');
    await page.getByRole('textbox', { name: 'Parameter value' }).blur();
    await editBlock(page, page.locator('.block-card[data-block-type="spreadsheet"]').first());
    await linkButton(page).click();
    await page.getByRole('button', { name: 'Table 1: saved query' }).click();
    const grid = gridOf(page);
    await expect(textOf(grid, 1, 0)).toHaveText('20');
    release();
    await expect(textOf(grid, 1, 0)).toHaveText('70');
  });

  test('a stored filter that depends on query rows: the block waits for them, then shows the row', async ({ page, apiClient }) => {
    const query = await apiClient.createQuery({ name: `Linked filter ${Date.now()}`, text: 'SELECT 23 AS n' });
    const { noteId } = await noteWith(
      apiClient,
      { type: 'table', content: { queryId: query.ID } },
      {
        type: 'spreadsheet',
        content: (ids: number[]) => ({
          ...workbook(),
          sheets: [
            {
              ...sheet1({ '0:0': 'Total', '1:0': '=SUM(Q!A:A)', '2:0': 'other' }),
              filter: { range: { start: { row: 0, col: 0 }, end: { row: 2, col: 0 } }, columns: [{ col: 0, values: ['23'] }] },
            },
            linkTo(ids[0], 'Q'),
          ],
        }),
      }
    );
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    await page.route('**/v1/note/block/table/query**', async (route) => {
      await held;
      await route.continue();
    });
    await page.goto(`/note?id=${noteId}`);
    await expect(page.getByText('Loading the spreadsheet…')).toBeVisible();
    await page.waitForTimeout(500);
    await expect(gridOf(page)).toHaveCount(0);
    release();
    const grid = gridOf(page);
    await expect(textOf(grid, 1, 0)).toHaveText('23');
    await expect(cellOf(grid, 1, 0)).toBeVisible();
    // The filter does work: the row it does not keep is hidden
    await expect(grid.locator('[role="grid"]')).toBeVisible();
    await expect(cellOf(grid, 2, 0)).toBeHidden();
  });

  test('a formula draft picking a reference on a linked tab survives a replacement of that tab', async ({ page, apiClient }) => {
    const query = await apiClient.createQuery({ name: `Linked draft ${Date.now()}`, text: 'SELECT 4 AS n UNION ALL SELECT 5' });
    const { noteId, ids } = await noteWith(
      apiClient,
      { type: 'table', content: { queryId: query.ID } },
      { type: 'spreadsheet', content: (ids: number[]) => workbook(linkTo(ids[0], 'Q')) }
    );
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    let n = 0;
    await page.route('**/v1/note/block/table/query**', async (route) => {
      n++;
      const res = await route.fetch();
      const body = await res.json();
      if (n > 0) body.rows = [{ col_0: 40 }, { col_0: 50 }];
      await route.fulfill({ response: res, json: body });
    });
    await cellOf(grid, 0, 0).click();
    await page.keyboard.type('=SUM(');
    await tab(grid, 'Q').click();
    await cellOf(grid, 1, 0).click();
    // The table's query runs again while the draft is open on Sheet1, and its rows land before Enter
    const refetched = page.waitForResponse((r) => r.url().includes('/v1/note/block/table/query'));
    await page.evaluate((id) => window.dispatchEvent(new CustomEvent('mah:block-saved', { detail: { blockId: id } })), ids[0]);
    await refetched;
    await expect(textOf(grid, 1, 0)).toHaveText('40');
    await page.keyboard.type(':A3)');
    await page.keyboard.press('Enter');
    await expect(tab(grid, 'Sheet1')).toHaveAttribute('aria-selected', 'true');
    await expect(textOf(grid, 0, 0)).toHaveText('90');
    await done(page);
    // Both the table block and the sheet listen for mah:block-saved, so the
    // handler sees more than one query. One can still be inside route.fetch()
    // when the test ends; closing the page then fails its read of the
    // response, and that error fails a test that had passed. Let it finish
    // while the page is still open.
    await page.unrouteAll({ behavior: 'wait' });
    const content = await stored(apiClient, ids[1]);
    expect(content.sheets[0].cells['0:0'].rawValue).toBe('=SUM(Q!A2:A3)');
    expect(content.sheets[1]).toMatchObject({ rows: 1, cols: 1, cells: {} });
  });

  test('a cut whose clipboard write is held: a table edit waits for it, and the paste moves the cells', async ({ page, apiClient }) => {
    const { noteId, ids } = await noteWith(
      apiClient,
      { type: 'table', content: EXPENSES },
      { type: 'spreadsheet', content: (ids: number[]) => ({ ...workbook(), sheets: [sheet1({ '0:0': 'moved', '0:1': '=SUM(Expenses!B:B)' }), linkTo(ids[0])] }) }
    );
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    await page.evaluate(() => {
      const w = window as any;
      const write = navigator.clipboard.write.bind(navigator.clipboard);
      navigator.clipboard.write = (items: ClipboardItems) => new Promise((resolve) => (w.__releaseCut = () => write(items).then(resolve)));
    });
    await cellOf(grid, 0, 0).click();
    await page.keyboard.press('ControlOrMeta+x');
    await expect.poll(() => page.evaluate(() => typeof (window as any).__releaseCut)).toBe('function');
    await editBlock(page, page.locator('.block-card[data-block-type="table"]').first());
    await page.getByRole('textbox', { name: 'Amount, row 1' }).fill('1000');
    // The replacement waits for the cut's write: it would cancel the cut
    await page.waitForTimeout(300);
    await expect(textOf(grid, 0, 1)).toHaveText('2100.15');
    await page.evaluate(() => (window as any).__releaseCut());
    await expect(textOf(grid, 0, 1)).toHaveText('2200.15');
    await cellOf(grid, 3, 0).click();
    await page.keyboard.press('ControlOrMeta+v');
    await expect(textOf(grid, 3, 0)).toHaveText('moved');
    await expect(textOf(grid, 0, 0)).toHaveText('');
  });

  test('a manual table of 16,385 columns loads with 16,384 and says so', async ({ page, apiClient }) => {
    const columns = Array.from({ length: 16385 }, (_, i) => ({ id: `c${i}`, label: `C${i}` }));
    const { noteId } = await noteWith(
      apiClient,
      { type: 'table', content: { columns, rows: [] } },
      { type: 'spreadsheet', content: (ids: number[]) => workbook(linkTo(ids[0])) }
    );
    await open(page, noteId);
    await expect(page.getByText('‘Expenses’ shows the first 16384 columns and 0 rows of its table.')).toBeVisible();
    await tab(gridOf(page), 'Expenses').click();
    await expect(gridOf(page).locator('[role="grid"]')).toHaveAttribute('aria-colcount', '16385');
  });

  test('Ctrl+Z after linking does not remove the link', async ({ page, apiClient }) => {
    const { noteId, ids } = await noteWith(apiClient, { type: 'table', content: EXPENSES }, { type: 'spreadsheet', content: workbook() });
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    await typeIn(grid, 0, 0, 'typed');
    await linkButton(page).click();
    await page.getByRole('button', { name: /^Table 1:/ }).click();
    await page.keyboard.press('ControlOrMeta+z');
    // Undo takes back the edit made before the link
    await expect(tab(grid, 'Sheet1')).toHaveAttribute('aria-selected', 'true');
    await expect(textOf(grid, 0, 0)).toHaveText('');
    await done(page);
    const content = await stored(apiClient, ids[1]);
    expect(content.sheets.map((s: any) => s.name)).toEqual(['Sheet1', 'Table 1']);
    expect(content.sheets[0].cells['0:0']).toBeUndefined();
  });

  test('the Link control while Done runs is inert, and adds no sheet', async ({ page, apiClient }) => {
    const { noteId, ids } = await noteWith(
      apiClient,
      { type: 'table', content: EXPENSES },
      { type: 'text', content: { text: 'x' } },
      { type: 'spreadsheet', content: workbook() }
    );
    await open(page, noteId);
    await editBlocks(page);
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    await page.route(`**/v1/note/block?id=${ids[1]}&**`, async (route) => {
      if (route.request().method() === 'PUT') await held;
      await route.continue();
    });
    await page.locator(`[data-block-id="${ids[1]}"] .cm-content`).click();
    await page.keyboard.type(' changed');
    await editBlock(page, page.locator('.block-card[data-block-type="spreadsheet"]').first());
    await linkButton(page).click();
    await expect(page.getByRole('list', { name: 'Tables to link' })).toBeVisible();
    await page.getByRole('button', { name: 'Done' }).click();
    // The control is inert while Done waits for the text block's save
    await expect(page.locator(`[data-block-id="${ids[2]}"] [data-link-table-button]`).locator('..').locator('..')).toHaveAttribute('inert');
    // A click that gets through anyway (a script) is refused too
    await page.evaluate((id) => (document.querySelector(`[data-block-id="${id}"] [aria-label="Tables to link"] button`) as HTMLButtonElement).click(), ids[2]);
    await page.waitForTimeout(300);
    release();
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
    await expect(gridOf(page).locator('y11n-sheet-tabs [role="tab"]')).toHaveCount(1);
    await page.waitForTimeout(800);
    expect((await stored(apiClient, ids[2])).sheets).toHaveLength(1);
  });

  test('keyboard: the control opens, Tab reaches a table, Escape closes it, picking announces and focuses the grid', async ({ page, apiClient }) => {
    const { noteId } = await noteWith(
      apiClient,
      { type: 'table', content: EXPENSES },
      { type: 'table', content: { columns: [{ id: 'a', label: 'A' }], rows: [] } },
      { type: 'spreadsheet', content: workbook() }
    );
    await open(page, noteId);
    await editBlocks(page);
    await linkButton(page).focus();
    await page.keyboard.press('Enter');
    await expect(linkButton(page)).toHaveAttribute('aria-expanded', 'true');
    await expect(page.getByRole('list', { name: 'Tables to link' })).toBeVisible();
    await page.keyboard.press('Tab');
    await expect(page.getByRole('button', { name: 'Table 1: Item, Amount (3 rows)' })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(linkButton(page)).toHaveAttribute('aria-expanded', 'false');
    await expect(linkButton(page)).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('list', { name: 'Tables to link' })).toBeVisible();
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    await expect(page.getByRole('button', { name: 'Table 2: A (0 rows)' })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.locator('[aria-live="polite"]', { hasText: 'Linked Table 2 as the sheet ‘Table 2’.' })).toBeAttached();
    await expect.poll(() => gridOf(page).evaluate((el) => el.matches(':focus-within') || el.shadowRoot?.activeElement != null)).toBe(true);
  });
});
