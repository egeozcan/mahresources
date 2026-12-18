import { test, expect } from '../../fixtures/base.fixture';
import AxeBuilder from '@axe-core/playwright';
import { editBlock } from '../../helpers/block-actions';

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
    await editBlock(page, page.locator('.block-card[data-block-type="spreadsheet"]').first());
    await expect(page.locator('[data-spreadsheet-host] y11n-toolbar')).toBeVisible();
    results = await new AxeBuilder({ page }).include('[data-spreadsheet-host]').withTags(TAGS).analyze();
    expect(results.violations, JSON.stringify(results.violations, null, 2)).toEqual([]);
  });

  test('linked sheets: the Link control open, and the list of links, in both modes', async ({ page, apiClient }) => {
    const category = await apiClient.createCategory(`SheetA11yLinked ${Date.now()}`, 'linked a11y');
    const owner = await apiClient.createGroup({ name: `SheetA11yLinked owner ${Date.now()}`, categoryId: category.ID });
    const note = await apiClient.createNote({ name: `Sheet a11y linked ${Date.now()}`, ownerId: owner.ID });
    const table = await apiClient.createBlock(note.ID, 'table', 'b', { columns: [{ id: 'a', label: 'Amount' }], rows: [{ id: 'r1', a: '5' }] });
    await apiClient.createBlock(note.ID, 'table', 'c', { columns: [{ id: 'a', label: 'Other' }], rows: [] });
    const sheet = await apiClient.createBlock(note.ID, 'spreadsheet', 'd', {
      format: 'y11n-workbook',
      version: 1,
      sheets: [
        { id: 's1', name: 'Sheet1', rows: 4, cols: 3, cells: { '0:0': { rawValue: '=SUM(Amounts!A:A)' } } },
        { id: 'l', name: 'Amounts', rows: 1, cols: 1, cells: {}, local: true, protection: { allowFilter: false }, meta: { mahresources: { tableBlockId: 999999 } } },
        { id: 'm', name: 'Linked', rows: 1, cols: 1, cells: {}, local: true, protection: { allowFilter: false }, meta: { mahresources: { tableBlockId: table.id } } },
      ],
    });
    const block = `[data-block-id="${sheet.id}"]`;
    await page.goto(`/note?id=${note.ID}`);
    await expect(page.locator(`${block} y11n-spreadsheet [role="grid"]`)).toBeVisible();
    await expect(page.getByRole('list', { name: 'Linked sheets' })).toBeVisible();
    let results = await new AxeBuilder({ page }).include(block).withTags(TAGS).analyze();
    expect(results.violations, JSON.stringify(results.violations, null, 2)).toEqual([]);
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await editBlock(page, page.locator(block));
    await page.getByRole('button', { name: 'Link a table' }).click();
    await expect(page.getByRole('list', { name: 'Tables to link' })).toBeVisible();
    results = await new AxeBuilder({ page }).include(block).withTags(TAGS).analyze();
    expect(results.violations, JSON.stringify(results.violations, null, 2)).toEqual([]);
  });

  test('share page', async ({ page, shareBaseUrl }) => {
    await page.goto(`${shareBaseUrl}/s/${token}`);
    await expect(page.locator('.shared-spreadsheet y11n-spreadsheet [role="grid"]')).toBeVisible();
    const results = await new AxeBuilder({ page }).include('.shared-spreadsheet').withTags(TAGS).analyze();
    expect(results.violations, JSON.stringify(results.violations, null, 2)).toEqual([]);
  });
});
