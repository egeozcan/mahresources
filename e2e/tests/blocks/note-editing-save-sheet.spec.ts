/**
 * Note editing UX, save status for a spreadsheet block
 * (docs/plans/2026-12-17-note-editing-ux.md, section 4). The sheet saves through its own
 * request and reports it with the `block-save-status` event, so a failed PUT shows the
 * gutter mark, the error line with Retry and "Couldn't save 1 block" in the bar, and
 * Retry (or Discard) works like it does on any block.
 */
import type { Locator, Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';
import { editBlock } from '../../helpers/block-actions';

const BLOCK_URL = /\/v1\/note\/block\?/;

const WORKBOOK = {
  format: 'y11n-workbook',
  version: 1,
  sheets: [{ id: 's1', name: 'Sheet1', rows: 20, cols: 8, cells: {} }],
};

const gridOf = (page: Page) => page.locator('[data-spreadsheet-host] y11n-spreadsheet').first();
const cellOf = (grid: Locator, row: number, col: number) => grid.locator(`[data-row="${row}"][data-col="${col}"]`);

test.describe('Note editing: a spreadsheet block saves with a status', () => {
  let noteId: number;
  let blockId: number;
  let ownerId: number;

  test.beforeEach(async ({ apiClient }) => {
    const category = await apiClient.createCategory(`SheetSaveCat ${Date.now()}`, 'sheet save');
    const owner = await apiClient.createGroup({ name: `SheetSaveOwner ${Date.now()}`, categoryId: category.ID });
    ownerId = owner.ID;
    const note = await apiClient.createNote({ name: `Sheet save ${Date.now()}`, ownerId });
    noteId = note.ID;
    blockId = (await apiClient.createBlock(noteId, 'spreadsheet', 'b', WORKBOOK)).id;
  });

  test.afterEach(async ({ apiClient }) => {
    if (noteId) await apiClient.deleteNote(noteId);
    if (ownerId) await apiClient.deleteGroup(ownerId);
  });

  async function typeCell(page: Page, text: string) {
    const grid = gridOf(page);
    await cellOf(grid, 0, 0).click();
    await page.keyboard.type(text);
    await page.keyboard.press('Enter');
  }

  test('a failed sheet PUT shows the gutter mark, the error line and the bar count, and Retry saves it', async ({ page, apiClient }) => {
    const card = page.locator(`.block-card[data-block-id="${blockId}"]`);
    let failing = true;
    await page.route(BLOCK_URL, (route) => {
      if (failing && route.request().method() === 'PUT') {
        return route.fulfill({ status: 400, contentType: 'application/json', body: JSON.stringify({ error: 'disk full' }) });
      }
      return route.fallback();
    });

    await page.goto(`/note?id=${noteId}`);
    await expect(gridOf(page).locator('[role="grid"]')).toBeVisible();
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await editBlock(page, card);
    await typeCell(page, 'hello');

    await expect(card).toHaveAttribute('data-save-status', 'error');
    const alert = card.locator('[data-block-save-error]');
    await expect(alert).toBeVisible();
    await expect(alert.locator('[data-block-save-detail]')).toHaveText('disk full');
    await expect(page.getByTestId('note-save-status')).toHaveText("Couldn't save 1 block");
    await expect(page.getByTestId('note-bar-retry')).toBeVisible();
    expect(((await apiClient.getBlock(blockId)).content as any).sheets[0].cells).toEqual({});

    // Done holds while the sheet is unsaved.
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
    await expect(alert).toBeVisible();

    failing = false;
    await alert.locator('[data-block-save-retry]').click();
    await expect(alert).toHaveCount(0);
    await expect(card).toHaveAttribute('data-save-status', /idle|saved/);
    await expect(page.getByTestId('note-save-status')).toHaveText(/^All changes saved/);
    // The Retry that held focus went with the error line.
    await expect(card.locator('[data-block-control="menu"]')).toBeFocused();
    await expect.poll(async () => ((await apiClient.getBlock(blockId)).content as any).sheets[0].cells['0:0']?.rawValue).toBe('hello');

    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
  });

  test('the bar Retry saves a failed sheet and Done then leaves edit mode', async ({ page, apiClient }) => {
    const card = page.locator(`.block-card[data-block-id="${blockId}"]`);
    let failing = true;
    await page.route(BLOCK_URL, (route) => {
      if (failing && route.request().method() === 'PUT') {
        return route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: 'down' }) });
      }
      return route.fallback();
    });
    await page.goto(`/note?id=${noteId}`);
    await expect(gridOf(page).locator('[role="grid"]')).toBeVisible();
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await editBlock(page, card);
    await typeCell(page, 'bar');
    await expect(page.getByTestId('note-save-status')).toHaveText("Couldn't save 1 block");

    failing = false;
    await page.getByTestId('note-bar-retry').click();
    await expect(page.getByTestId('note-save-status')).toHaveText(/^All changes saved/);
    await expect.poll(async () => ((await apiClient.getBlock(blockId)).content as any).sheets[0].cells['0:0']?.rawValue).toBe('bar');
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
  });

  test('Discard on a failed sheet puts the saved workbook back and clears the failure', async ({ page, apiClient }) => {
    const card = page.locator(`.block-card[data-block-id="${blockId}"]`);
    await page.route(BLOCK_URL, (route) =>
      route.request().method() === 'PUT'
        ? route.fulfill({ status: 400, contentType: 'application/json', body: JSON.stringify({ error: 'disk full' }) })
        : route.fallback());
    await page.goto(`/note?id=${noteId}`);
    await expect(gridOf(page).locator('[role="grid"]')).toBeVisible();
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await editBlock(page, card);
    await typeCell(page, 'gone');
    await expect(card).toHaveAttribute('data-save-status', 'error');

    await card.locator('[data-block-save-discard]').click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Discard changes' }).click();
    await expect(card.locator('[data-block-save-error]')).toHaveCount(0);
    await expect(card).toHaveAttribute('data-save-status', /idle|saved/);
    await expect(cellOf(gridOf(page), 0, 0).locator('.cell-text')).toHaveText('');
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
    expect(((await apiClient.getBlock(blockId)).content as any).sheets[0].cells).toEqual({});
  });
});
