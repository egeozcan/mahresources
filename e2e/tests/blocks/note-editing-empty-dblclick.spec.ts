/**
 * Note editing UX, milestone 5 (docs/plans/2026-12-17-note-editing-ux.md, section 1,
 * "Empty note" and "Double-click to edit"): the empty sheet and "Start writing", and a
 * double-click on a text or heading block entering edit mode with the cursor in it.
 */
import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';

const card = (page: Page, n: number) => page.locator('.block-card').nth(n - 1);
const docOf = (page: Page, n: number) => card(page, n).locator('[data-markdown-editor]').evaluate((el: any) => el._cmView.state.doc.toString());
const selectedText = (page: Page) => page.evaluate(() => String(window.getSelection()));
const editMode = (page: Page) => page.getByRole('button', { name: 'Done' });

test.describe('Empty note', () => {
  const noteIds: number[] = [];
  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
  });

  test('with no description it says the note has no content, and Start writing opens a text block with the cursor in it', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Empty note ${Date.now()}` });
    noteIds.push(note.ID);
    await page.goto(`/note?id=${note.ID}`);

    const empty = page.getByTestId('note-empty-state');
    await expect(empty).toContainText('This note has no content yet.');
    // The "No description" placeholder stays (double-click it to add one) but is a small, muted,
    // upright line, not a lead-sized italic with a lead's gap above the empty state.
    const placeholder = page.getByTestId('note-sheet-description').locator('[data-description-display]');
    await expect(placeholder).toHaveText('No description');
    await expect(placeholder).toHaveAttribute('title', 'Double-click to edit');
    const look = await placeholder.locator('p').evaluate((el) => {
      const cs = getComputedStyle(el);
      return { size: parseFloat(cs.fontSize), italic: cs.fontStyle === 'italic' };
    });
    expect(look.size).toBeLessThanOrEqual(14);
    expect(look.italic).toBe(false);
    const line = (await placeholder.locator('p').boundingBox())!;
    const gap = (await empty.boundingBox())!.y - (line.y + line.height);
    expect(gap).toBeLessThan(32);
    await placeholder.dblclick();
    await expect(page.locator('[data-description-editor] .cm-content')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('[data-description-editor]')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Start writing' })).toBeVisible();

    await page.getByRole('button', { name: 'Start writing' }).click();
    await expect(editMode(page)).toBeVisible();
    await expect(card(page, 1)).toHaveAttribute('data-block-type', 'text');
    await expect(card(page, 1).locator('.cm-content')).toBeFocused();
    // Edit mode: the end inserter is the way in, and the button is gone.
    await expect(page.getByTestId('add-block-trigger')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Start writing' })).toBeHidden();

    await page.keyboard.type('first words');
    await expect.poll(() => docOf(page, 1)).toBe('first words');
    await expect.poll(async () => (await apiClient.getBlocks(note.ID)).map((b: any) => b.content?.text)).toEqual(['first words']);
  });

  test('keys typed the moment Start writing is pressed are not lost', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Empty note quick ${Date.now()}` });
    noteIds.push(note.ID);
    await page.goto(`/note?id=${note.ID}`);
    await page.route((url) => url.pathname === '/v1/note/block', async (route) => {
      if (route.request().method() === 'POST') await new Promise((resolve) => setTimeout(resolve, 1000));
      await route.continue();
    });
    await page.getByRole('button', { name: 'Start writing' }).focus();
    await page.keyboard.press('Enter');
    await page.keyboard.type('right away');
    await expect(card(page, 1).locator('.cm-content')).toBeFocused();
    await expect.poll(() => docOf(page, 1)).toBe('right away');
  });

  test('with a description it says "No blocks yet." and the description stays above', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Described note ${Date.now()}`, description: 'A described note' });
    noteIds.push(note.ID);
    await page.goto(`/note?id=${note.ID}`);
    await expect(page.getByTestId('note-empty-state')).toContainText('No blocks yet.');
    await expect(page.getByTestId('note-empty-state')).not.toContainText('no content');
    await expect(page.getByTestId('note-sheet-description')).toContainText('A described note');
    await expect(page.getByRole('button', { name: 'Start writing' })).toBeVisible();
  });
});

test.describe('Double-click to edit', () => {
  const noteIds: number[] = [];
  test.beforeEach(async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
  });
  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
  });

  async function makeNote(apiClient: any, blocks: Array<[string, Record<string, unknown>]>, meta?: string) {
    const note = await apiClient.createNote({ name: `Dblclick note ${Date.now()}-${noteIds.length}`, meta });
    noteIds.push(note.ID);
    let pos = 97;
    for (const [type, content] of blocks) await apiClient.createBlock(note.ID, type, String.fromCharCode(pos++), content);
    return note.ID as number;
  }

  test('plain text enters edit mode, focuses that block\'s editor and clears the word selection', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'First block' }], ['text', { text: 'Second block with some plain words' }]]);
    await page.goto(`/note?id=${noteId}`);
    const rendering = page.locator('.block-card').nth(1).locator('[data-text-block-rendered]');
    await expect(rendering).toHaveAttribute('title', 'Double-click to edit');

    await rendering.getByText('plain').dblclick();
    await expect(editMode(page)).toBeVisible();
    await expect(card(page, 2).locator('.cm-content')).toBeFocused();
    expect(await selectedText(page)).toBe('');
    // The rendering's tooltip goes with the reading view.
    await expect(card(page, 2).locator('[data-text-block-rendered]')).not.toHaveAttribute('title', /.+/);
  });

  test('a heading enters edit mode with its field focused', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'Intro' }], ['heading', { text: 'A heading', level: 2 }]]);
    await page.goto(`/note?id=${noteId}`);
    await expect(card(page, 2).locator('[title="Double-click to edit"]').first()).toBeVisible();
    await card(page, 2).getByRole('heading', { name: 'A heading' }).dblclick();
    await expect(editMode(page)).toBeVisible();
    await expect(card(page, 2).locator('textarea[data-block-input]')).toBeFocused();
    expect(await selectedText(page)).toBe('');
  });

  test('a link and a [meta editable] control keep their own double-click', async ({ page, apiClient }) => {
    const noteId = await makeNote(
      apiClient,
      [['text', { text: 'See [the anchor](#somewhere) and status [meta path="status" editable="true"] here' }]],
      JSON.stringify({ status: 'open' })
    );
    await page.goto(`/note?id=${noteId}`);
    const rendering = card(page, 1).locator('[data-text-block-rendered]');
    await expect(rendering.locator('meta-shortcode[data-editable="true"]')).toBeVisible();

    await rendering.getByRole('link', { name: 'the anchor' }).dblclick();
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
    await expect(editMode(page)).toBeHidden();

    await rendering.locator('meta-shortcode').getByRole('button', { name: /^Edit/ }).dblclick();
    await expect(editMode(page)).toBeHidden();
    // The control itself opened its editor, and the note is still in reading mode.
    await expect(rendering.locator('meta-shortcode input, meta-shortcode select, meta-shortcode textarea').first()).toBeVisible();
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
  });

  test('double-clicking the last text block of a long note keeps its on-screen top within 2px', async ({ page, apiClient }) => {
    const filler = Array.from({ length: 30 }, (_, i) => `Paragraph ${i} of the long note with a few words in it.`).join('\n\n');
    const noteId = await makeNote(apiClient, [
      ['text', { text: filler }],
      ['heading', { text: 'Middle heading', level: 2 }],
      ['text', { text: filler }],
      ['text', { text: 'The last block, which is short.' }],
    ]);
    await page.goto(`/note?id=${noteId}`);
    const last = card(page, 4);
    await last.scrollIntoViewIfNeeded();
    await page.evaluate(() => window.scrollBy(0, document.querySelector('.block-card:last-child')!.getBoundingClientRect().top - innerHeight * 0.5));
    const before = (await last.boundingBox())!.y;

    await last.getByText('short').dblclick();
    await expect(editMode(page)).toBeVisible();
    await expect(last.locator('.cm-content')).toBeFocused();
    await page.waitForTimeout(500);
    const after = (await last.boundingBox())!.y;
    expect(Math.abs(after - before)).toBeLessThanOrEqual(2);
  });
});

test.describe('The lead description while the first text block is added', () => {
  const noteIds: number[] = [];
  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
  });

  async function openLeadEditor(page: Page, apiClient: any, typed: string) {
    const note = await apiClient.createNote({ name: `Lead note ${Date.now()}-${noteIds.length}`, description: 'original lead' });
    noteIds.push(note.ID);
    await apiClient.createBlock(note.ID, 'divider', 'a', {});
    await page.goto(`/note?id=${note.ID}`);
    const lead = page.getByTestId('note-sheet-description');
    await lead.locator('[data-description-display]').dblclick();
    const editor = lead.locator('[data-description-editor] .cm-content');
    await expect(editor).toBeVisible();
    await editor.click();
    await page.keyboard.press(`${process.platform === 'darwin' ? 'Meta' : 'Control'}+a`);
    await page.keyboard.type(typed);
    return { noteId: note.ID as number, lead };
  }

  const addText = (page: Page) => page.evaluate(() => (window as any).Alpine.$data(document.querySelector('.block-editor')).addBlock('text'));

  test('the open editor is saved before the block is created, so the block starts from the edit', async ({ page, apiClient }) => {
    const { noteId, lead } = await openLeadEditor(page, apiClient, 'edited lead');
    await addText(page);
    await expect.poll(async () => (await apiClient.getBlocks(noteId)).filter((b: any) => b.type === 'text').map((b: any) => b.content.text)).toEqual(['edited lead']);
    await expect.poll(async () => (await apiClient.getNote(noteId)).Description).toBe('edited lead');
    await expect(lead).toBeHidden();
  });

  test('when the save fails the editor stays visible with its text instead of being hidden', async ({ page, apiClient }) => {
    const { noteId, lead } = await openLeadEditor(page, apiClient, 'unsaved lead');
    await page.route(/\/v1\/note\/editDescription/, (route) => route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: 'nope' }) }));
    await addText(page);
    await expect.poll(async () => (await apiClient.getBlocks(noteId)).filter((b: any) => b.type === 'text').length).toBe(1);
    await expect(lead).toBeVisible();
    await expect(lead.locator('[data-description-editor] .cm-content')).toContainText('unsaved lead');
    await expect(lead.locator('[data-description-error]')).toBeVisible();
  });
});
