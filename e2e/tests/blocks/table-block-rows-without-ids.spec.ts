import { test, expect } from '../../fixtures/base.fixture';
import { editBlock } from '../../helpers/block-actions';

/**
 * The API documents a manual table's rows as plain objects keyed by column id,
 * with no `id` (docs-site/docs/api/notes.md). The table block keys its rows by
 * `row.id`, so every such row shared one key, undefined.
 */
test.describe('Table block rows written without ids', () => {
  test('show in view mode and in edit mode, and keep their values through an edit', async ({ page, apiClient }) => {
    const category = await apiClient.createCategory(`NoIdRows ${Date.now()}`, 'rows without ids');
    const owner = await apiClient.createGroup({ name: `NoIdRows owner ${Date.now()}`, categoryId: category.ID });
    const note = await apiClient.createNote({ name: `NoIdRows ${Date.now()}`, ownerId: owner.ID });
    const block = await apiClient.createBlock(note.ID, 'table', 'b', {
      columns: [{ id: 'name', label: 'Name' }, { id: 'value', label: 'Value' }],
      rows: [{ name: 'Alpha', value: 1 }, { name: 'Beta', value: 2 }, { name: 'Gamma', value: 3 }],
    });
    await page.goto(`/note?id=${note.ID}`);
    const table = page.locator(`[data-block-id="${block.id}"] table`);
    await expect(table.locator('tbody tr')).toHaveCount(3);
    await expect(table.locator('tbody')).toContainText('Gamma');
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await editBlock(page, block.id);
    await expect(page.getByRole('textbox', { name: 'Name, row 3' })).toHaveValue('Gamma');
    await page.getByRole('textbox', { name: 'Name, row 2' }).fill('Beta 2');
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
    const rows = ((await apiClient.getBlock(block.id)).content as any).rows;
    expect(rows.map((r: any) => [r.name, r.value])).toEqual([['Alpha', 1], ['Beta 2', 2], ['Gamma', 3]]);
  });
});

test('a row without an id and a row whose id looks like an index key both show', async ({ page, apiClient }) => {
  const category = await apiClient.createCategory(`NoIdRows2 ${Date.now()}`, 'rows without ids');
  const owner = await apiClient.createGroup({ name: `NoIdRows2 owner ${Date.now()}`, categoryId: category.ID });
  const note = await apiClient.createNote({ name: `NoIdRows2 ${Date.now()}`, ownerId: owner.ID });
  const block = await apiClient.createBlock(note.ID, 'table', 'b', {
    columns: [{ id: 'name', label: 'Name' }],
    rows: [{ name: 'Alpha' }, { id: 'i0', name: 'Beta' }, { id: 'idx:0', name: 'Gamma' }, { id: 1, name: 'Delta' }, { id: '1', name: 'Epsilon' }],
  });
  await page.goto(`/note?id=${note.ID}`);
  const table = page.locator(`[data-block-id="${block.id}"] table`);
  await expect(table.locator('tbody tr')).toHaveCount(5);
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await editBlock(page, block.id);
  await expect(page.getByRole('textbox', { name: 'Name, row 1' })).toHaveValue('Alpha');
  await expect(page.getByRole('textbox', { name: 'Name, row 3' })).toHaveValue('Gamma');
  await expect(page.getByRole('textbox', { name: 'Name, row 5' })).toHaveValue('Epsilon');
});
