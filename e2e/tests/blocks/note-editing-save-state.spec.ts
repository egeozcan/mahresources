/**
 * Trustworthy saving (docs/plans/2026-12-17-note-editing-ux.md, section 4,
 * criterion 3): every save shows saving, saved or failed with a working Retry,
 * a failure shows on its block (never in the page banner), transient failures
 * are retried on their own, and leaving the page never loses typing silently.
 */
import type { Page, Route } from '@playwright/test';
import { test, expect } from '../../fixtures/a11y.fixture';
import AxeBuilder from '@axe-core/playwright';
import { fillCodeMirror } from '../../helpers/codemirror';

const BLOCK_URL = /\/v1\/note\/block\?/;
const STATE_URL = /\/v1\/note\/block\/state\?/;

const card = (page: Page, id: number) => page.locator(`.block-card[data-block-id="${id}"]`);
const saveStatus = (page: Page) => page.getByTestId('note-save-status');
const putOnly = (handler: (route: Route) => Promise<void> | void) => async (route: Route) => {
  if (route.request().method() !== 'PUT') return route.fallback();
  return handler(route);
};
const fail = (status: number, error = 'disk full') => (route: Route) =>
  route.fulfill({ status, contentType: 'application/json', body: JSON.stringify({ error }) });

async function editText(page: Page, id: number, text: string) {
  const editor = card(page, id).locator('.cm-content');
  await editor.click();
  await fillCodeMirror(editor, text);
  return editor;
}

test.describe('Note editing: save state', () => {
  let noteId: number;
  let textId: number;
  let otherId: number;

  test.beforeEach(async ({ apiClient }) => {
    const category = await apiClient.createCategory('Save State Category ' + Date.now(), 'save state');
    const owner = await apiClient.createGroup({ name: 'Save State Owner ' + Date.now(), categoryId: category.ID });
    const note = await apiClient.createNote({ name: 'Save State Note', ownerId: owner.ID });
    noteId = note.ID;
    textId = (await apiClient.createBlock(noteId, 'text', 'd', { text: 'saved text' })).id;
    otherId = (await apiClient.createBlock(noteId, 'text', 'n', { text: 'other block' })).id;
  });

  test.afterEach(async ({ apiClient }) => {
    if (noteId) await apiClient.deleteNote(noteId);
  });

  test('typing shows Saving then All changes saved, announced once, with the gutter marks', async ({ page, apiClient }) => {
    await page.route(BLOCK_URL, putOnly(async (route) => {
      await new Promise((r) => setTimeout(r, 700));
      await route.continue();
    }));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await editText(page, textId, 'typed once');

    await expect(saveStatus(page)).toHaveText('Saving…');
    await expect(card(page, textId).locator('[data-save-mark="saving"]')).toBeVisible();
    await expect(saveStatus(page)).toHaveText(/^All changes saved · \d\d:\d\d$/);
    await expect(card(page, textId).locator('[data-save-mark="saved"]')).toBeVisible();
    await expect(card(page, textId).locator('[data-save-mark="saved"]')).toBeHidden({ timeout: 5000 });
    // The bar text is not a live region.
    expect(await page.locator('[data-note-mode-bar] [aria-live]').count()).toBe(0);
    await expect(page.locator('.block-editor > .sr-only[aria-live="polite"]')).toHaveText('All changes saved', { timeout: 6000 });
    expect((await apiClient.getBlock(textId)).content.text).toBe('typed once');
  });

  test('a failed save shows on its block, holds Done, and Retry saves it', async ({ page, apiClient }) => {
    await page.route(BLOCK_URL, putOnly(fail(400)));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    const editor = await editText(page, textId, 'unsaved text');

    const alert = card(page, textId).locator('[data-block-save-error]');
    await expect(alert).toContainText('Not saved. disk full');
    await expect(card(page, textId)).toHaveAttribute('data-save-status', 'error');
    await expect(saveStatus(page)).toHaveText("Couldn't save 1 block");
    // One alert for the block, none in the page banner.
    await expect(page.locator('.block-editor [role="alert"]')).toHaveCount(1);
    // The alert leads with plain wording and keeps the server's reason beside it.
    await expect(alert.locator('[data-block-save-detail]')).toHaveText('disk full');
    await expect(alert.getByText('Not saved.', { exact: true })).toBeVisible();

    // The bar's status is an error-styled button (red-700, a warning icon) that goes to the first failed block's Retry.
    const failed = page.getByTestId('note-bar-failed');
    await expect(failed).toHaveClass(/text-red-700/);
    await expect(failed.locator('svg')).toBeVisible();
    await expect(failed).toHaveAccessibleName("Couldn't save 1 block");
    await page.getByTestId('note-shortcuts-button').focus();
    await failed.click();
    await expect(card(page, textId).locator('[data-block-save-retry]')).toBeFocused();

    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
    await expect(saveStatus(page)).toHaveText('Not saved: block 1. Retry or discard changes on the block.');
    await expect(card(page, textId).locator('[data-block-save-retry]')).toBeFocused();
    await expect(editor).toHaveText('unsaved text');
    expect((await apiClient.getBlock(textId)).content.text).toBe('saved text');

    await page.unroute(BLOCK_URL);
    await card(page, textId).locator('[data-block-save-retry]').click();
    await expect(card(page, textId).locator('[data-block-save-error]')).toHaveCount(0);
    // The Retry that held focus is gone: focus goes to the block's controls, not <body>.
    await expect(card(page, textId).locator('[data-block-control="menu"]')).toBeFocused();
    await expect(saveStatus(page)).toHaveText(/^All changes saved/);
    await expect(page.locator('.block-editor > .sr-only[aria-live="polite"]')).toHaveText('All changes saved', { timeout: 6000 });
    await page.reload();
    expect((await apiClient.getBlock(textId)).content.text).toBe('unsaved text');
    await expect(page.getByText('unsaved text')).toBeVisible();
  });

  test('Retry on a failed block still works after a block is inserted elsewhere', async ({ page, apiClient }) => {
    await page.route(BLOCK_URL, putOnly(fail(400)));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await editText(page, otherId, 'will fail');
    await expect(card(page, otherId).locator('[data-block-save-error]')).toBeVisible();

    await page.getByTestId('add-block-trigger').click();
    await page.getByRole('option', { name: /Divider/ }).click();
    await expect(page.locator('.block-card')).toHaveCount(3);
    await expect(card(page, otherId).locator('[data-block-save-error]')).toBeVisible();
    await page.unroute(BLOCK_URL);
    await card(page, otherId).locator('[data-block-save-retry]').click();
    await expect(card(page, otherId).locator('[data-block-save-error]')).toHaveCount(0);
    await expect.poll(async () => (await apiClient.getBlock(otherId)).content.text).toBe('will fail');
  });

  test('a failed to-do tick in view mode shows an alert under the block, and Retry persists it', async ({ page, apiClient }) => {
    const todos = (await apiClient.createBlock(noteId, 'todos', 'x', { items: [{ id: 't1', label: 'milk' }] })).id;
    await page.route(STATE_URL, fail(400, 'state refused'));
    await page.goto(`/note?id=${noteId}`);
    await card(page, todos).getByRole('checkbox').check();
    await expect(card(page, todos).locator('[data-block-save-error]')).toContainText('Not saved. state refused');
    await expect(page.locator('.block-editor [role="alert"]')).toHaveCount(1);

    await page.unroute(STATE_URL);
    await card(page, todos).locator('[data-block-save-retry]').click();
    await expect(card(page, todos).locator('[data-block-save-error]')).toHaveCount(0);
    await expect.poll(async () => (await apiClient.getBlock(todos)).state).toEqual({ checked: ['t1'] });
  });

  test('a 503 is retried after 2s with no error shown, and saves', async ({ page, apiClient }) => {
    await page.clock.install();
    let puts = 0;
    await page.route(BLOCK_URL, putOnly(async (route) => {
      puts++;
      if (puts === 1) return fail(503, 'busy')(route);
      return route.continue();
    }));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await editText(page, textId, 'retried text');
    await page.clock.runFor(700); // the debounce fires; the first PUT gets its 503
    await expect.poll(() => puts).toBe(1);
    await expect(card(page, textId).locator('[data-block-save-retrying]')).toBeVisible();
    await expect(page.locator('.block-editor [role="alert"]')).toHaveCount(0);
    await page.clock.runFor(2100);
    await expect.poll(() => puts).toBe(2);
    await expect(card(page, textId).locator('[data-block-save-retrying]')).toHaveCount(0);
    await expect(page.locator('.block-editor [role="alert"]')).toHaveCount(0);
    expect((await apiClient.getBlock(textId)).content.text).toBe('retried text');
  });

  test('three 503s turn to an error after 12 seconds, with three attempts', async ({ page }) => {
    await page.clock.install();
    let puts = 0;
    await page.route(BLOCK_URL, putOnly(async (route) => { puts++; await fail(503, 'down')(route); }));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await editText(page, textId, 'never lands');
    await page.clock.runFor(700);
    await expect.poll(() => puts).toBe(1);
    await expect(card(page, textId).locator('[data-block-save-retrying]')).toBeVisible();
    await page.clock.runFor(2100);
    await expect.poll(() => puts).toBe(2);
    await page.clock.runFor(10100);
    await expect.poll(() => puts).toBe(3);
    await expect(card(page, textId).locator('[data-block-save-error]')).toContainText('Not saved. down');
    await page.clock.runFor(30000);
    expect(puts).toBe(3);
  });

  test('Done during a scheduled retry retries at once and cancels the timers', async ({ page }) => {
    await page.clock.install();
    let puts = 0;
    await page.route(BLOCK_URL, putOnly(async (route) => { puts++; await fail(503, 'down')(route); }));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await editText(page, textId, 'stuck');
    await page.clock.runFor(700);
    await expect.poll(() => puts).toBe(1);
    await page.getByRole('button', { name: 'Done' }).click();
    await expect.poll(() => puts).toBe(2);
    await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
    await expect(card(page, textId).locator('[data-block-save-error]')).toBeVisible();
    await page.clock.runFor(30000);
    expect(puts).toBe(2);
  });

  test('the beforeunload prompt shows for a failed save and not for an idle page', async ({ page }) => {
    await page.route(BLOCK_URL, putOnly(fail(400)));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await editText(page, textId, 'at risk');
    await expect(card(page, textId).locator('[data-block-save-error]')).toBeVisible();

    const types: string[] = [];
    page.on('dialog', async (dialog) => { types.push(dialog.type()); await dialog.dismiss(); });
    await page.close({ runBeforeUnload: true });
    await expect.poll(() => types).toContain('beforeunload');
    expect(page.isClosed()).toBe(false);
    await page.unroute(BLOCK_URL);
  });

  test('an idle page after every save landed leaves without a prompt', async ({ page, apiClient }) => {
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await editText(page, textId, 'landed');
    await expect(saveStatus(page)).toHaveText(/^All changes saved/);
    expect((await apiClient.getBlock(textId)).content.text).toBe('landed');
    let prompted = false;
    page.on('dialog', async (dialog) => { prompted = true; await dialog.accept(); });
    await page.close({ runBeforeUnload: true });
    expect(prompted).toBe(false);
  });

  test('a failed save is retried once when the page comes back online', async ({ page, apiClient }) => {
    let failing = true;
    await page.route(BLOCK_URL, putOnly(async (route) => {
      if (failing) return fail(400)(route);
      return route.continue();
    }));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await editText(page, textId, 'after reconnect');
    await expect(card(page, textId).locator('[data-block-save-error]')).toBeVisible();
    failing = false;
    await page.evaluate(() => window.dispatchEvent(new Event('online')));
    await expect(card(page, textId).locator('[data-block-save-error]')).toHaveCount(0);
    await expect.poll(async () => (await apiClient.getBlock(textId)).content.text).toBe('after reconnect');
  });

  test('a block in error with Retry, and the bar with its Retry, have no axe violations', async ({ page }) => {
    await page.route(BLOCK_URL, putOnly(fail(400)));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await editText(page, textId, 'failing');
    await expect(card(page, textId).locator('[data-block-save-error]')).toBeVisible();
    await expect(page.getByTestId('note-bar-retry')).toBeVisible();
    const results = await new AxeBuilder({ page })
      .include('.block-editor')
      .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
      .analyze();
    expect(results.violations, JSON.stringify(results.violations.map((v) => ({ id: v.id, nodes: v.nodes.map((n) => n.html.slice(0, 120)) })), null, 2)).toEqual([]);
    // Done reads the status when it takes focus.
    await expect(page.getByRole('button', { name: 'Done' })).toHaveAccessibleDescription("Couldn't save 1 block");
  });
});
