/**
 * Note editing UX, milestone 5 follow-ups: type-ahead after a key-driven add on a slow
 * server (docs/plans/2026-12-17-note-editing-ux.md, section 2, "Focus lands in the new
 * block"). Every block write is delayed, and the keys are typed right after the action,
 * before the new block exists: none may be lost or land in the block being left.
 */
import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';

const MOD = process.platform === 'darwin' ? 'Meta' : 'Control';
const DELAY = 1500;

const card = (page: Page, n: number) => page.locator('.block-card').nth(n - 1);
const picker = (page: Page) => page.getByRole('dialog', { name: 'Insert block' });
const docOf = (page: Page, n: number) => card(page, n).locator('[data-markdown-editor]').evaluate((el: any) => el._cmView.state.doc.toString());

async function enterEdit(page: Page) {
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
  await page.mouse.move(0, 0);
}

/** Every create and update of a block waits DELAY ms before it reaches the server. */
async function slowBlockWrites(page: Page) {
  await page.route((url) => url.pathname === '/v1/note/block', async (route) => {
    const method = route.request().method();
    if (method === 'POST' || method === 'PUT') await new Promise((resolve) => setTimeout(resolve, DELAY));
    await route.continue();
  });
}

test.describe('Type-ahead after a key-driven add on a slow server', () => {
  const noteIds: number[] = [];

  test.beforeEach(async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
  });

  async function makeNote(apiClient: any, blocks: Array<[string, Record<string, unknown>]>) {
    const note = await apiClient.createNote({ name: `Typeahead note ${Date.now()}-${noteIds.length}` });
    noteIds.push(note.ID);
    let pos = 97;
    for (const [type, content] of blocks) await apiClient.createBlock(note.ID, type, String.fromCharCode(pos++), content);
    return note.ID as number;
  }

  test('keys typed right after a picker choice reach the new text block', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'Intro' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await card(page, 1).locator('.cm-content').click();
    await slowBlockWrites(page);

    await page.keyboard.press(`${MOD}+Enter`);
    await expect(picker(page)).toBeVisible();
    await page.keyboard.type('text');
    await page.keyboard.press('Enter');
    await expect(picker(page)).toBeHidden();
    // Before the new block exists, with focus on nothing: the keys wait for it.
    await page.keyboard.type('typed ahead');
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'text');
    await expect(card(page, 2).locator('.cm-content')).toBeFocused();
    await expect.poll(() => docOf(page, 2)).toBe('typed ahead');
    expect(await docOf(page, 1)).toBe('Intro');
  });

  test('keys typed right after Enter in a heading reach the new text block, not the heading', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['heading', { text: 'Title', level: 2 }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const heading = card(page, 1).locator('textarea[data-block-input]');
    await heading.click();
    await page.keyboard.press('End');
    await slowBlockWrites(page);

    await page.keyboard.press('Enter');
    await page.keyboard.type('after the title');
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'text');
    await expect(card(page, 2).locator('.cm-content')).toBeFocused();
    await expect.poll(() => docOf(page, 2)).toBe('after the title');
    await expect(heading).toHaveValue('Title');
  });

  test('a second Enter before the new block mounts is ignored, and the keys held for the first add are all kept', async ({ page, apiClient }) => {
    // Behaviour for the second Enter: it does nothing (the heading swallows it, no second block
    // is added, no newline lands in the heading), and the hold the first Enter started keeps
    // collecting keys, so text typed before and after it all reaches the one new block.
    const noteId = await makeNote(apiClient, [['heading', { text: 'Title', level: 2 }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const heading = card(page, 1).locator('textarea[data-block-input]');
    await heading.click();
    await page.keyboard.press('End');
    await slowBlockWrites(page);

    await page.keyboard.press('Enter');
    await page.keyboard.type('abc');
    await page.keyboard.press('Enter');
    await page.keyboard.type('def');
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'text');
    await expect(card(page, 2).locator('.cm-content')).toBeFocused();
    await expect.poll(() => docOf(page, 2)).toBe('abcdef');
    await expect(heading).toHaveValue('Title');
    await expect(page.locator('.block-card')).toHaveCount(2);
  });

  test('keys typed right after Enter on an empty last to-do item reach the new text block', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['todos', { items: [{ id: 't1', label: 'milk' }, { id: 't2', label: '' }] }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const items = card(page, 1).locator('textarea[data-block-input]');
    await items.nth(1).click();
    await slowBlockWrites(page);

    await page.keyboard.press('Enter');
    await page.keyboard.type('then a note');
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'text');
    await expect(card(page, 2).locator('.cm-content')).toBeFocused();
    await expect.poll(() => docOf(page, 2)).toBe('then a note');
    await expect(items).toHaveCount(1);
    await expect(items.first()).toHaveValue('milk');
  });

  test('keys typed after choosing a heading from the picker reach the heading', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'Intro' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await card(page, 1).locator('.cm-content').click();
    await slowBlockWrites(page);

    await page.keyboard.press(`${MOD}+Enter`);
    await expect(picker(page)).toBeVisible();
    await page.keyboard.type('heading');
    await page.keyboard.press('Enter');
    await page.keyboard.type('New');
    await page.keyboard.press('Backspace');
    await page.keyboard.type('ws');
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'heading');
    await expect(card(page, 2).locator('textarea[data-block-input]')).toBeFocused();
    await expect(card(page, 2).locator('textarea[data-block-input]')).toHaveValue('News');
  });

  test('moving focus elsewhere while the add is in flight drops the held keys', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'Intro' }], ['heading', { text: 'Other', level: 2 }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await card(page, 1).locator('.cm-content').click();
    await slowBlockWrites(page);

    await page.keyboard.press(`${MOD}+Enter`);
    await page.keyboard.type('text');
    await page.keyboard.press('Enter');
    await page.keyboard.type('lost');
    // The user clicks into another block: they have moved on, and the new block does not take focus back.
    const other = card(page, 2).locator('textarea[data-block-input]');
    await other.click();
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'text');
    await page.waitForTimeout(DELAY + 500);
    await expect(card(page, 3).locator('textarea[data-block-input]')).toBeFocused();
    await expect(card(page, 2).locator('.cm-content')).not.toContainText('lost');
    expect(await docOf(page, 2)).toBe('');
  });
});
