/**
 * Save recovery (docs/plans/2026-12-17-note-editing-ux.md, section 4, milestone 4b):
 * local drafts with Restore/Copy/Dismiss, Discard, IME-safe to-do creation,
 * the structural "Try again", and the visibilitychange retry.
 */
import type { Page, Route } from '@playwright/test';
import { test, expect } from '../../fixtures/a11y.fixture';
import AxeBuilder from '@axe-core/playwright';
import { blockAction } from '../../helpers/block-actions';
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
const draftKeys = (page: Page) =>
  page.evaluate(() => Object.keys(localStorage).filter((k) => k.startsWith('mah-block-draft:')));

async function editText(page: Page, id: number, text: string) {
  const editor = card(page, id).locator('.cm-content');
  await editor.click();
  await fillCodeMirror(editor, text);
  return editor;
}

test.describe('Note editing: save recovery', () => {
  let noteId: number;
  let textId: number;

  test.beforeEach(async ({ apiClient }) => {
    const category = await apiClient.createCategory('Recovery Category ' + Date.now(), 'recovery');
    const owner = await apiClient.createGroup({ name: 'Recovery Owner ' + Date.now(), categoryId: category.ID });
    const note = await apiClient.createNote({ name: 'Recovery Note', ownerId: owner.ID });
    noteId = note.ID;
    textId = (await apiClient.createBlock(noteId, 'text', 'd', { text: 'saved text' })).id;
  });

  test.afterEach(async ({ apiClient }) => {
    if (noteId) await apiClient.deleteNote(noteId);
  });

  test('typed text survives a reload as a draft, Restore saves it, and a save leaves no draft', async ({ page, apiClient }) => {
    await page.route(BLOCK_URL, putOnly(fail(400)));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await editText(page, textId, 'draft words');
    await expect(card(page, textId).locator('[data-block-save-error]')).toBeVisible();
    await page.evaluate(() => window.dispatchEvent(new Event('pagehide')));
    expect(await draftKeys(page)).toHaveLength(1);

    await page.unroute(BLOCK_URL);
    await page.reload();
    const prompt = card(page, textId).locator('[data-block-draft]');
    await expect(prompt).toBeVisible();
    await expect(prompt.locator('[data-block-draft-text]')).toHaveText('draft words');
    await prompt.locator('[data-block-draft-restore]').click();
    await expect(prompt).toHaveCount(0);
    await expect.poll(async () => (await apiClient.getBlock(textId)).content.text).toBe('draft words');
    await expect.poll(() => draftKeys(page)).toEqual([]);
  });

  test('a draft whose block changed meanwhile offers Copy and Dismiss only, and Dismiss removes it', async ({ page, apiClient }) => {
    await page.route(BLOCK_URL, putOnly(fail(400)));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await editText(page, textId, 'stale draft');
    await expect(card(page, textId).locator('[data-block-save-error]')).toBeVisible();
    await page.evaluate(() => window.dispatchEvent(new Event('pagehide')));
    await page.unroute(BLOCK_URL);
    await apiClient.updateBlockContent(textId, { text: 'changed elsewhere' });

    await page.reload();
    const prompt = card(page, textId).locator('[data-block-draft]');
    await expect(prompt).toBeVisible();
    await expect(prompt.locator('[data-block-draft-restore]')).toBeHidden();
    await expect(prompt.locator('[data-block-draft-copy]')).toBeVisible();
    const results = await new AxeBuilder({ page })
      .include('.block-editor')
      .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
      .analyze();
    expect(results.violations, JSON.stringify(results.violations.map((v) => v.id))).toEqual([]);
    await prompt.locator('[data-block-draft-dismiss]').click();
    await expect(prompt).toHaveCount(0);
    expect(await draftKeys(page)).toEqual([]);
    expect((await apiClient.getBlock(textId)).content.text).toBe('changed elsewhere');
  });

  test('another account\'s draft is swept on load', async ({ page }) => {
    await page.goto(`/note?id=${noteId}`);
    await page.evaluate(([n, b]) => {
      localStorage.setItem(`mah-block-draft:99999:${n}:${b}`, JSON.stringify({ base: { text: 'x' }, content: { text: 'y' }, savedAt: Date.now() }));
    }, [noteId, textId]);
    await page.reload();
    await expect.poll(() => draftKeys(page)).toEqual([]);
  });

  test('Discard confirms, restores the saved text in the editor, lets Done leave and disarms beforeunload', async ({ page, apiClient }) => {
    await page.route(BLOCK_URL, putOnly(fail(400)));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    const editor = await editText(page, textId, 'doomed edit');
    const err = card(page, textId).locator('[data-block-save-error]');
    await expect(err).toBeVisible();
    await expect(err.locator('[data-block-save-retry]')).toBeVisible();
    await expect(err.locator('[data-block-save-copy]')).toBeVisible();

    // Cancelling keeps the error and the text.
    await err.locator('[data-block-save-discard]').click();
    const dialog = page.getByRole('alertdialog');
    await expect(dialog).toBeVisible();
    const results = await new AxeBuilder({ page })
      .include('[role="alertdialog"]')
      .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
      .analyze();
    expect(results.violations, JSON.stringify(results.violations.map((v) => ({ id: v.id, nodes: v.nodes.map((n) => n.html.slice(0, 120)) })), null, 2)).toEqual([]);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(err).toBeVisible();
    await expect(editor).toHaveText('doomed edit');

    await err.locator('[data-block-save-discard]').click();
    await page.getByRole('alertdialog').getByRole('button', { name: /Discard/ }).last().click();
    await expect(err).toHaveCount(0);
    await expect(editor).toHaveText('saved text');
    await expect(saveStatus(page)).toHaveText(/^All changes saved|^$/);
    expect(await page.evaluate(() => window.onbeforeunload === null)).toBe(true);
    expect(await draftKeys(page)).toEqual([]);
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByText('Edit Blocks')).toBeVisible();
    expect((await apiClient.getBlock(textId)).content.text).toBe('saved text');
  });

  test('Discard restores a to-do tick whose state save keeps failing', async ({ page, apiClient }) => {
    const todos = (await apiClient.createBlock(noteId, 'todos', 'x', { items: [{ id: 't1', label: 'milk' }] })).id;
    await page.route(STATE_URL, fail(400, 'state refused'));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await card(page, todos).getByRole('checkbox').check();
    const err = card(page, todos).locator('[data-block-save-error]');
    await expect(err).toBeVisible();
    await err.locator('[data-block-save-discard]').click();
    await page.getByRole('alertdialog').getByRole('button', { name: /Discard/ }).last().click();
    await expect(err).toHaveCount(0);
    await expect(card(page, todos).getByRole('checkbox')).not.toBeChecked();
  });

  test('a discard whose reload fails keeps the error and says why', async ({ page }) => {
    await page.route(BLOCK_URL, putOnly(fail(400)));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await editText(page, textId, 'kept text');
    const err = card(page, textId).locator('[data-block-save-error]');
    await expect(err).toBeVisible();
    await page.route(BLOCK_URL, (route) => route.request().method() === 'GET' ? fail(500, 'down')(route) : route.fallback());
    await err.locator('[data-block-save-discard]').click();
    await page.getByRole('alertdialog').getByRole('button', { name: /Discard/ }).last().click();
    await expect(err).toContainText("Couldn't load the saved version");
  });

  test('IME composition on the empty to-do row keeps the row until the composition commits', async ({ page, apiClient }) => {
    const todos = (await apiClient.createBlock(noteId, 'todos', 'x', { items: [] })).id;
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    const row = card(page, todos).locator('[data-todo-row]');
    await row.click();
    const cdp = await page.context().newCDPSession(page);
    await cdp.send('Input.imeSetComposition', { text: 'に', selectionStart: 1, selectionEnd: 1 });
    await expect(card(page, todos).locator('[data-todo-row]')).toHaveCount(1);
    await expect(card(page, todos).locator('li')).toHaveCount(0);
    await cdp.send('Input.insertText', { text: 'にほん' });
    await expect(card(page, todos).locator('li')).toHaveCount(1);
    await expect(card(page, todos).locator('li textarea')).toBeFocused();
    await expect(card(page, todos).locator('li textarea')).toHaveValue('にほん');
  });

  test('a failed add, move and delete show Try again, and Try again lands each once', async ({ page, apiClient }) => {
    const second = (await apiClient.createBlock(noteId, 'text', 'e', { text: 'second' })).id;
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await expect(page.locator('.block-card')).toHaveCount(2);

    // Add
    let failAdd = true;
    await page.route(/\/v1\/note\/block$/, async (route) => {
      if (route.request().method() === 'POST' && failAdd) { failAdd = false; return fail(500, 'add down')(route); }
      return route.fallback();
    });
    await page.getByTestId('add-block-trigger').click();
    await page.getByRole('option', { name: /Divider/ }).click();
    const retry = page.getByTestId('note-banner-retry');
    await expect(retry).toBeVisible();
    await expect(page.locator('.block-editor [role="alert"]').first()).toContainText("Couldn't add a");
    await retry.click();
    await expect(page.locator('.block-card')).toHaveCount(3);
    await expect(retry).toHaveCount(0);

    // Delete
    let failDelete = true;
    await page.route(BLOCK_URL, async (route) => {
      if (route.request().method() === 'DELETE' && failDelete) { failDelete = false; return fail(500, 'delete down')(route); }
      return route.fallback();
    });
    page.on('dialog', (d) => d.accept());
    await card(page, second).hover();
    await card(page, second).locator('[data-block-control="menu"]').click();
    await card(page, second).getByRole('menuitem', { name: /^Delete block/ }).click();
    const confirm = page.getByRole('alertdialog');
    if (await confirm.isVisible().catch(() => false)) await confirm.getByRole('button', { name: /Delete|Remove|Confirm/ }).last().click();
    await expect(retry).toBeVisible();
    await expect(page.locator('.block-editor [role="alert"]').first()).toContainText("Couldn't delete block");
    await retry.click();
    await expect(page.locator('.block-card')).toHaveCount(2);
    await expect(card(page, second)).toHaveCount(0);
  });

  test('a failed move shows Try again, and Try again lands it once', async ({ page, apiClient }) => {
    const second = (await apiClient.createBlock(noteId, 'text', 'e', { text: 'second' })).id;
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await expect(page.locator('.block-card')).toHaveCount(2);

    let failMove = true;
    let reorders = 0;
    await page.route(/\/v1\/note\/blocks\/reorder/, async (route) => {
      if (route.request().method() === 'POST') {
        if (failMove) { failMove = false; return fail(500, 'move down')(route); }
        reorders++;
      }
      return route.fallback();
    });
    await blockAction(page, textId, 'move-down');
    const retry = page.getByTestId('note-banner-retry');
    await expect(retry).toBeVisible();
    await expect(page.locator('.block-editor [role="alert"]').first()).toContainText("Couldn't move block 1");
    // Nothing moved yet.
    await expect(page.locator('.block-card').first()).toHaveAttribute('data-block-id', String(textId));

    await retry.click();
    await expect(retry).toHaveCount(0);
    await expect(page.locator('.block-card').first()).toHaveAttribute('data-block-id', String(second));
    expect(reorders).toBe(1);
    const order = (await apiClient.getBlocks(noteId)).sort((a: any, b: any) => (a.position < b.position ? -1 : 1)).map((b: any) => b.id);
    expect(order).toEqual([second, textId]);
  });

  test('a failed save is retried when the tab becomes visible again', async ({ page, apiClient }) => {
    let failing = true;
    let puts = 0;
    await page.route(BLOCK_URL, putOnly(async (route) => {
      puts++;
      if (failing) return fail(400)(route);
      return route.continue();
    }));
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    await editText(page, textId, 'after the tab returns');
    await expect(card(page, textId).locator('[data-block-save-error]')).toBeVisible();
    const before = puts;
    failing = false;
    await page.evaluate(() => {
      const set = (v: string) => Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => v });
      set('hidden');
      document.dispatchEvent(new Event('visibilitychange'));
      set('visible');
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await expect(card(page, textId).locator('[data-block-save-error]')).toHaveCount(0);
    expect(puts).toBe(before + 1);
    await expect.poll(async () => (await apiClient.getBlock(textId)).content.text).toBe('after the tab returns');
  });

  test.describe('unsubmitted widget fields', () => {
    let counterId: number;
    test.beforeEach(async ({ apiClient }) => {
      await apiClient.enablePlugin('test-blocks').catch(() => {});
      counterId = (await apiClient.createBlock(noteId, 'plugin:test-blocks:counter', 'h', { label: 'Count me' })).id;
    });

    test('a typed but uncommitted plugin field is marked Not submitted; Done warns once, then leaves', async ({ page }) => {
      await page.goto(`/note?id=${noteId}`);
      await page.getByText('Edit Blocks').click();
      await card(page, counterId).locator('[data-testid="counter-label"]').click();
      const field = card(page, counterId).locator('[data-testid="counter-edit"] input');
      await expect(field).toBeVisible();
      // Input without a change event: the value is typed but the plugin has not saved it.
      await field.evaluate((el: HTMLInputElement) => {
        el.value = 'half typed';
        el.dispatchEvent(new Event('input', { bubbles: true }));
      });
      await expect(card(page, counterId).locator('[data-save-mark="unsubmitted"]')).toBeVisible();
      await expect(card(page, counterId)).toHaveAttribute('data-save-status', 'unsubmitted');

      await page.getByRole('button', { name: 'Done' }).click();
      await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
      await expect(page.locator('.block-editor > .sr-only[aria-live="polite"]')).toContainText("Block 2 has changes that aren't submitted");
      await expect(field).toBeFocused();
      await page.getByRole('button', { name: 'Done' }).click();
      await expect(page.getByText('Edit Blocks')).toBeVisible();
    });

    test('committing the field with change clears the mark', async ({ page, apiClient }) => {
      await page.goto(`/note?id=${noteId}`);
      await page.getByText('Edit Blocks').click();
      await card(page, counterId).locator('[data-testid="counter-label"]').click();
      const field = card(page, counterId).locator('[data-testid="counter-edit"] input');
      await field.fill('committed label');
      await expect(card(page, counterId).locator('[data-save-mark="unsubmitted"]')).toBeVisible();
      await field.press('Tab');
      await expect(card(page, counterId).locator('[data-save-mark="unsubmitted"]')).toBeHidden();
      await expect.poll(async () => (await apiClient.getBlock(counterId)).content.label).toBe('committed label');
    });
  });

  test('a calendar event form with typed text is Not submitted, and Cancel clears the mark', async ({ page, apiClient }) => {
    const cal = (await apiClient.createBlock(noteId, 'calendar', 'k', { calendars: [] })).id;
    await page.goto(`/note?id=${noteId}`);
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await card(page, cal).locator('button:has-text("+ Add Event")').click();
    const modal = page.getByRole('dialog', { name: 'New Event' });
    await modal.locator('#event-title').fill('Dentist');
    await expect(card(page, cal).locator('[data-save-mark="unsubmitted"]')).toBeVisible();
    await modal.getByRole('button', { name: 'Cancel' }).click();
    await expect(modal).toHaveCount(0);
    await expect(card(page, cal).locator('[data-save-mark="unsubmitted"]')).toBeHidden();
    await expect(card(page, cal)).not.toHaveAttribute('data-save-status', 'unsubmitted');
  });
});
