/**
 * Spreadsheet blocks on a shared note (ADR 0013; plan D7): a read-only grid
 * computed in the reader's browser, from the same lazy chunk as the note page.
 */
import { test, expect } from '../fixtures/base.fixture';

const workbook = (sheets: Array<Record<string, any>>) => ({
  format: 'y11n-workbook',
  version: 1,
  sheets: sheets.map((s, i) => ({ id: `s${i + 1}`, name: `Sheet${i + 1}`, rows: 5, cols: 3, cells: {}, ...s })),
});

const SUM = workbook([
  { cells: { '0:0': { rawValue: '2' }, '1:0': { rawValue: '3' }, '2:0': { rawValue: '=A1*A2' } } },
]);

test.describe('shared spreadsheet block', () => {
  let ownerId: number;

  test.beforeAll(async ({ apiClient }) => {
    const category = await apiClient.createCategory(`SharedSheetCat ${Date.now()}`, 'shared spreadsheet tests');
    ownerId = (await apiClient.createGroup({ name: `SharedSheetOwner ${Date.now()}`, categoryId: category.ID })).ID;
  });

  async function shared(apiClient: any, ...contents: unknown[]) {
    const note = await apiClient.createNote({ name: `Shared sheet ${Date.now()} ${Math.random()}`, ownerId });
    const blockIds: number[] = [];
    let position = 'b';
    for (const content of contents) {
      blockIds.push((await apiClient.createBlock(note.ID, 'spreadsheet', position, content)).id);
      position += 'b';
    }
    const { token } = await apiClient.shareNote(note.ID);
    return { token, blockIds };
  }

  test('shows the computed value read-only, Tab passes through, and nothing is written', async ({ page, apiClient, shareBaseUrl }) => {
    const { token } = await shared(apiClient, SUM);
    const writes: string[] = [];
    page.on('request', (r) => {
      if (r.method() !== 'GET') writes.push(`${r.method()} ${r.url()}`);
    });
    await page.goto(`${shareBaseUrl}/s/${token}`);
    const grid = page.locator('.shared-spreadsheet y11n-spreadsheet');
    await expect(grid.locator('[data-row="2"][data-col="0"] .cell-text')).toHaveText('6');
    await expect(grid).toHaveAttribute('read-only', '');
    await expect(page.locator('.shared-spreadsheet-status')).toBeHidden();
    await grid.locator('[data-row="0"][data-col="0"]').click();
    await page.keyboard.type('9');
    await page.keyboard.press('Enter');
    await expect(grid.locator('[data-row="0"][data-col="0"] .cell-text')).toHaveText('2');
    // Tab leaves the block within a bounded number of stops
    let left = false;
    for (let i = 0; i < 20 && !left; i++) {
      await page.keyboard.press('Tab');
      left = await page.evaluate(() => !document.activeElement?.closest('.shared-spreadsheet'));
    }
    expect(left).toBe(true);
    expect(writes).toEqual([]);
  });

  test('a share-side state write to a spreadsheet block is refused', async ({ request, apiClient, shareBaseUrl }) => {
    const { token, blockIds } = await shared(apiClient, SUM);
    const res = await request.post(`${shareBaseUrl}/s/${token}/block/${blockIds[0]}/state`, {
      headers: { 'Content-Type': 'application/json' },
      data: JSON.stringify({ checked: ['x'] }),
    });
    expect(res.status()).toBe(403);
  });

  test('two spreadsheet blocks load the component chunk once', async ({ page, apiClient, shareBaseUrl }) => {
    const { token } = await shared(apiClient, SUM, SUM);
    const scripts: string[] = [];
    page.on('request', (r) => {
      if (r.resourceType() === 'script') scripts.push(new URL(r.url()).pathname);
    });
    await page.goto(`${shareBaseUrl}/s/${token}`);
    await expect(page.locator('.shared-spreadsheet y11n-spreadsheet')).toHaveCount(2);
    await expect(page.locator('.shared-spreadsheet y11n-spreadsheet').nth(1).locator('[data-row="2"][data-col="0"] .cell-text')).toHaveText('6');
    expect(scripts.filter((s) => s.includes('/standalone-'))).toHaveLength(1);
    expect(scripts.filter((s) => s.endsWith('/main.js'))).toHaveLength(1);
  });

  test('a workbook the component cannot load shows why', async ({ page, apiClient, shareBaseUrl }) => {
    const { token } = await shared(apiClient, workbook([{ cells: { '0:0': { rawValue: 'z'.repeat(40_000) } } }]));
    await page.goto(`${shareBaseUrl}/s/${token}`);
    await expect(page.locator('.shared-spreadsheet-status')).toContainText('Invalid workbook');
    await expect(page.locator('.shared-spreadsheet y11n-spreadsheet')).toHaveCount(0);
  });

  test('a formula and markup in a cell reach the grid exactly, never the page', async ({ page, apiClient, shareBaseUrl }) => {
    const text = '"><img src=x onerror="window.__pwned=1"> &amp; <b>';
    const { token } = await shared(apiClient, workbook([{ cells: { '0:0': { rawValue: text } } }]));
    await page.goto(`${shareBaseUrl}/s/${token}`);
    const grid = page.locator('.shared-spreadsheet y11n-spreadsheet');
    await expect(grid.locator('[data-row="0"][data-col="0"] .cell-text')).toHaveText(text);
    expect(await page.evaluate(() => (window as any).__pwned)).toBeUndefined();
    expect(await page.locator('.shared-spreadsheet img').count()).toBe(0);
  });

  test.describe('without JavaScript', () => {
    test.use({ javaScriptEnabled: false });

    test('says the spreadsheet needs JavaScript', async ({ page, apiClient, shareBaseUrl }) => {
      const { token } = await shared(apiClient, SUM);
      await page.goto(`${shareBaseUrl}/s/${token}`);
      await expect(page.locator('.shared-spreadsheet-status')).toHaveText('This spreadsheet needs JavaScript.');
    });
  });
  test('linked tables (ADR 0014): totals of a manual and a query table, typed as each reads them, protected, at full height', async ({ page, apiClient, shareBaseUrl }) => {
    const query = await apiClient.createQuery({ name: `Shared linked ${Date.now()}`, text: "SELECT '00123' AS code, 40 AS n UNION ALL SELECT '7', 2" });
    const note = await apiClient.createNote({ name: `Shared linked ${Date.now()} ${Math.random()}`, ownerId });
    const manual = await apiClient.createBlock(note.ID, 'table', 'b', {
      columns: [{ id: 'a', label: 'Code' }, { id: 'b', label: 'Amount' }],
      rows: [{ id: 'r1', a: '00123', b: '1,200' }, { id: 'r2', a: '', b: '15%' }, { id: 'r3', a: '', b: '' }, { id: 'r4', a: '', b: '' }],
    });
    const queried = await apiClient.createBlock(note.ID, 'table', 'c', { queryId: query.ID });
    // Stored without protection: the share page protects linked sheets itself
    const link = (id: string, name: string, tableId: number) => ({
      id, name, rows: 1, cols: 1, cells: {}, local: true, meta: { mahresources: { tableBlockId: tableId } },
    });
    await apiClient.createBlock(note.ID, 'spreadsheet', 'd', {
      format: 'y11n-workbook',
      version: 1,
      sheets: [
        {
          id: 's1', name: 'Sheet1', rows: 5, cols: 3,
          cells: {
            '0:0': { rawValue: '=SUM(M!B:B)' }, '1:0': { rawValue: '=SUM(Q!B:B)' },
            '2:0': { rawValue: '=ISNUMBER(M!A2)' }, '3:0': { rawValue: '=ISTEXT(Q!A2)' },
          },
        },
        link('m', 'M', manual.id),
        link('q', 'Q', queried.id),
      ],
    });
    const { token } = await apiClient.shareNote(note.ID);
    await page.goto(`${shareBaseUrl}/s/${token}`);
    const grid = page.locator('.shared-spreadsheet y11n-spreadsheet');
    const text = (row: number, col: number) => grid.locator(`[data-row="${row}"][data-col="${col}"] .cell-text`);
    await expect(text(0, 0)).toHaveText('1200.15');
    await expect(text(1, 0)).toHaveText('42');
    await expect(text(2, 0)).toHaveText('TRUE');
    await expect(text(3, 0)).toHaveText('TRUE');
    const tab = grid.locator('y11n-sheet-tabs [role="tab"]', { hasText: 'M' });
    await expect(tab).toHaveAccessibleName(/, protected$/);
    await tab.click();
    // A header row and four rows, two of them empty
    await expect(grid.locator('[role="grid"]')).toHaveAttribute('aria-rowcount', '6');
  });

  test('a stored filter that reads a linked query table keeps its row on the share page', async ({ page, apiClient, shareBaseUrl }) => {
    const query = await apiClient.createQuery({ name: `Shared linked filter ${Date.now()}`, text: 'SELECT 23 AS n' });
    const note = await apiClient.createNote({ name: `Shared linked filter ${Date.now()} ${Math.random()}`, ownerId });
    const table = await apiClient.createBlock(note.ID, 'table', 'b', { queryId: query.ID });
    await apiClient.createBlock(note.ID, 'spreadsheet', 'c', {
      format: 'y11n-workbook',
      version: 1,
      sheets: [
        {
          id: 's1', name: 'Sheet1', rows: 3, cols: 2,
          cells: { '0:0': { rawValue: 'Total' }, '1:0': { rawValue: '=SUM(Q!A:A)' }, '2:0': { rawValue: 'other' } },
          filter: { range: { start: { row: 0, col: 0 }, end: { row: 2, col: 0 } }, columns: [{ col: 0, values: ['23'] }] },
        },
        { id: 'q', name: 'Q', rows: 1, cols: 1, cells: {}, local: true, protection: { allowFilter: false }, meta: { mahresources: { tableBlockId: table.id } } },
      ],
    });
    const { token } = await apiClient.shareNote(note.ID);
    await page.goto(`${shareBaseUrl}/s/${token}`);
    const cell = page.locator('.shared-spreadsheet y11n-spreadsheet [data-row="1"][data-col="0"]');
    await expect(cell.locator('.cell-text')).toHaveText('23');
    await expect(cell).toBeVisible();
    // The filter does work: the row it does not keep is hidden
    await expect(page.locator('.shared-spreadsheet y11n-spreadsheet [data-row="2"][data-col="0"]')).toBeHidden();
  });
});
