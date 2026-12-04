import { test, expect, loginAs } from '../../fixtures/auth.fixture';
import type { Page } from '@playwright/test';

/**
 * A linked sheet of a query-backed Table block (ADR 0014) runs the saved query
 * as the viewer. Saved SQL is refused to every subtree-confined account, so a
 * scoped user gets an empty sheet and the refusal, and no row of the query,
 * as the table block itself shows them none.
 */

async function headers(page: Page) {
  return { 'X-CSRF-Token': (await (await page.request.get('/v1/auth/me')).json()).csrfToken as string };
}

test('a scoped user sees an empty linked query sheet and the refusal, and no row', async ({ page, authSeed }) => {
  await loginAs(page, authSeed.admin);
  const h = await headers(page);
  const marker = 7_000_000 + (Date.now() % 1_000_000);
  const query = await page.request.post('/v1/query', { headers: h, form: { name: `linked-scope-${Math.random().toString(36).slice(2)}`, Text: `SELECT ${marker} AS n` } });
  expect(query.ok(), await query.text()).toBe(true);
  const queryId = (await query.json()).ID;
  const note = await page.request.post('/v1/note', { headers: h, form: { name: `Linked scope note ${Math.random().toString(36).slice(2)}`, ownerId: String(authSeed.scopeGroupId) } });
  expect(note.ok(), await note.text()).toBe(true);
  const noteId = (await note.json()).ID;
  const table = await page.request.post('/v1/note/block', { headers: h, data: { noteId, type: 'table', position: 'b', content: { queryId } } });
  expect(table.ok(), await table.text()).toBe(true);
  const tableId = (await table.json()).id;
  const sheet = await page.request.post('/v1/note/block', {
    headers: h,
    data: {
      noteId,
      type: 'spreadsheet',
      position: 'c',
      content: {
        format: 'y11n-workbook',
        version: 1,
        sheets: [
          { id: 's1', name: 'Sheet1', rows: 5, cols: 3, cells: { '0:0': { rawValue: '=SUM(Q!A:A)' } } },
          { id: 'q', name: 'Q', rows: 1, cols: 1, cells: {}, local: true, protection: { allowFilter: false }, meta: { mahresources: { tableBlockId: tableId } } },
        ],
      },
    },
  });
  expect(sheet.ok(), await sheet.text()).toBe(true);

  // The admin sees the query's row: the setup is real. (On Postgres, -auth runs
  // saved SQL only through a verified read-only role, so it may be refused to
  // everyone; the scoped user's refusal below is checked either way.)
  const grid = page.locator('[data-spreadsheet-host] y11n-spreadsheet').first();
  const adminRun = await page.request.get(`/v1/note/block/table/query?blockId=${tableId}`);
  if (adminRun.ok()) {
    await page.goto(`/note?id=${noteId}`);
    await expect(grid.locator('[data-row="0"][data-col="0"] .cell-text')).toHaveText(String(marker));
  }

  await page.context().clearCookies();
  await loginAs(page, authSeed.user);
  await page.goto(`/note?id=${noteId}`);
  await expect(grid.locator('[data-row="0"][data-col="0"] .cell-text')).toHaveText('0');
  await expect(page.getByRole('list', { name: 'Linked sheets' })).toContainText('saved SQL queries are not available for group-limited accounts');
  await grid.locator('y11n-sheet-tabs [role="tab"]', { hasText: 'Q' }).click();
  await expect(grid.locator('[data-row="0"][data-col="0"] .cell-text')).toHaveText('');
  expect(await page.content()).not.toContain(String(marker));
});
