import { test, expect } from '../../fixtures/base.fixture';
import AxeBuilder from '@axe-core/playwright';

/**
 * Axe over Spreadsheet blocks (ADR 0013) in view mode, in edit mode (with the
 * toolbar) and on a share page. Scoped to the blocks. The keyboard tests in
 * tests/blocks/spreadsheet-block.spec.ts are the real check of focus order.
 */
const TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'];

const WORKBOOK = {
  format: 'y11n-workbook',
  version: 1,
  sheets: [
    { id: 'a', name: 'Costs', rows: 6, cols: 3, cells: { '0:0': { rawValue: 'Item' }, '0:1': { rawValue: 'Cost' }, '1:0': { rawValue: 'Rent' }, '1:1': { rawValue: '900' }, '2:1': { rawValue: '=SUM(B2)' } } },
    { id: 'b', name: 'Notes', rows: 3, cols: 2, cells: {} },
  ],
};

test.describe('spreadsheet block accessibility', () => {
  let noteId: number;
  let token: string;

  test.beforeAll(async ({ apiClient }) => {
    const category = await apiClient.createCategory(`SheetA11y ${Date.now()}`, 'spreadsheet a11y');
    const owner = await apiClient.createGroup({ name: `SheetA11y owner ${Date.now()}`, categoryId: category.ID });
    const note = await apiClient.createNote({ name: `Sheet a11y ${Date.now()}`, ownerId: owner.ID });
    noteId = note.ID;
    await apiClient.createBlock(noteId, 'spreadsheet', 'b', WORKBOOK);
    token = (await apiClient.shareNote(noteId)).token;
  });

  test('view mode and edit mode', async ({ page }) => {
    await page.goto(`/note?id=${noteId}`);
    const grid = page.locator('[data-spreadsheet-host] y11n-spreadsheet [role="grid"]');
    await expect(grid).toBeVisible();
    let results = await new AxeBuilder({ page }).include('[data-spreadsheet-host]').withTags(TAGS).analyze();
    expect(results.violations, JSON.stringify(results.violations, null, 2)).toEqual([]);
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await expect(page.locator('[data-spreadsheet-host] y11n-toolbar')).toBeVisible();
    results = await new AxeBuilder({ page }).include('[data-spreadsheet-host]').withTags(TAGS).analyze();
    expect(results.violations, JSON.stringify(results.violations, null, 2)).toEqual([]);
  });

  test('share page', async ({ page, shareBaseUrl }) => {
    await page.goto(`${shareBaseUrl}/s/${token}`);
    await expect(page.locator('.shared-spreadsheet y11n-spreadsheet [role="grid"]')).toBeVisible();
    const results = await new AxeBuilder({ page }).include('.shared-spreadsheet').withTags(TAGS).analyze();
    expect(results.violations, JSON.stringify(results.violations, null, 2)).toEqual([]);
  });
});
