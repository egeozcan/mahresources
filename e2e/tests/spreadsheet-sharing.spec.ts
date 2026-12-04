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
});
