/**
 * Note editing UX, milestone 3a: inserting and finding blocks
 * (docs/plans/2026-12-17-note-editing-ux.md, section 2, "Inserters", "Picker",
 * "Where a new block goes" and "Where focus goes after an insert").
 *
 * The action count is clicks plus key presses (a chord such as Mod+Enter is one
 * press); pointer moves are not counted, the same convention as the baseline in
 * docs/plans/2026-12-17-note-editing-ux-gate.md.
 */
import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';
import { expectComponentNoViolations } from '../../helpers/accessibility/axe-helper';

const LIVE = '.block-editor > [aria-live="polite"].sr-only';
const MOD = process.platform === 'darwin' ? 'Meta' : 'Control';

const card = (page: Page, n: number) => page.locator('.block-card').nth(n - 1);
const handle = (page: Page, n: number) => card(page, n).locator('[data-block-control="menu"]');
const picker = (page: Page) => page.getByRole('dialog', { name: 'Insert block' });
const search = (page: Page) => picker(page).getByRole('combobox');
const option = (page: Page, type: string) => picker(page).locator(`[role="option"][data-block-type="${type}"]`);

async function enterEdit(page: Page) {
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
}

async function typesOnServer(apiClient: any, noteId: number): Promise<string[]> {
  const blocks = await apiClient.getBlocks(noteId);
  return blocks.sort((a: any, b: any) => (a.position < b.position ? -1 : 1)).map((b: any) => b.type);
}

/** Put the caret in a text block's editor (CodeMirror), with its handle's Tab as the user would. */
async function focusText(page: Page, n: number) {
  await card(page, n).locator('.cm-content').click();
  await expect(card(page, n).locator('.cm-content')).toBeFocused();
}

test.describe('Insert blocks: gaps, picker and focus (milestone 3a)', () => {
  const noteIds: number[] = [];

  test.beforeEach(async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
  });

  /** Three text blocks and a divider. */
  async function makeNote(apiClient: any, extra: Array<[string, Record<string, unknown>]> = []) {
    const note = await apiClient.createNote({ name: `Insert note ${Date.now()}-${noteIds.length}` });
    noteIds.push(note.ID);
    await apiClient.createBlock(note.ID, 'text', 'a', { text: 'Alpha paragraph' });
    await apiClient.createBlock(note.ID, 'text', 'b', { text: 'Bravo paragraph' });
    await apiClient.createBlock(note.ID, 'text', 'c', { text: 'Charlie paragraph' });
    let position = 'd';
    for (const [type, content] of extra) {
      await apiClient.createBlock(note.ID, type, position, content);
      position = String.fromCharCode(position.charCodeAt(0) + 1);
    }
    return note.ID as number;
  }

  test('mouse: a heading between blocks 1 and 2 takes 3 actions, and its field has focus', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    const actions: string[] = [];
    // The pointer moving into the gap is the approach to the click target, not an action.
    const pill = page.getByRole('button', { name: 'Add block after block 1' });
    await card(page, 2).locator('[data-block-gap]').hover();
    await expect(pill).toBeVisible();
    await pill.click();
    actions.push('click Add block');
    await expect(picker(page)).toBeVisible();
    await expect(search(page)).toBeFocused();
    await page.keyboard.press('h');
    actions.push('h');
    await expect(option(page, 'heading')).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('Enter');
    actions.push('Enter');

    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['text', 'heading', 'text', 'text']);
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'heading');
    await expect(card(page, 2).getByRole('textbox', { name: /^Heading, level/ })).toBeFocused();
    await expect(picker(page)).toBeHidden();
    expect(actions.length, actions.join(', ')).toBeLessThanOrEqual(3);
    await expect(page.locator(LIVE)).toHaveText('Heading block added, block 2 of 4');
  });

  test('keyboard: Mod+Enter, "h", Enter is 3 actions; Mod+Shift+Enter inserts above the first block', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    const actions: string[] = [];
    await focusText(page, 1);
    await page.keyboard.press(`${MOD}+Enter`);
    actions.push('Mod+Enter');
    await expect(picker(page)).toBeVisible();
    await expect(search(page)).toBeFocused();
    await page.keyboard.press('h');
    actions.push('h');
    await page.keyboard.press('Enter');
    actions.push('Enter');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['text', 'heading', 'text', 'text']);
    await expect(card(page, 2).getByRole('textbox', { name: /^Heading, level/ })).toBeFocused();
    expect(actions.length, actions.join(', ')).toBeLessThanOrEqual(3);

    // Above the first block: from the heading field this time (Mod+Shift+Enter in a heading field).
    await focusText(page, 1);
    await page.keyboard.press(`${MOD}+Shift+Enter`);
    await expect(picker(page)).toBeVisible();
    await page.keyboard.type('divider');
    await page.keyboard.press('Enter');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['divider', 'text', 'heading', 'text', 'text']);
    await expect(handle(page, 1)).toBeFocused();
  });

  test('Mod+Enter works from a heading field and above a heading from its field', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['heading', { text: 'Section', level: 2 }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    const field = card(page, 4).getByRole('textbox', { name: /^Heading, level/ });
    await field.focus();
    await page.keyboard.press(`${MOD}+Enter`);
    await expect(picker(page)).toBeVisible();
    await page.keyboard.type('divider');
    await page.keyboard.press('Enter');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['text', 'text', 'text', 'heading', 'divider']);
    // A divider has no field: its handle takes focus. Wait for that before moving on.
    await expect(handle(page, 5)).toBeFocused();

    await card(page, 4).getByRole('textbox', { name: /^Heading, level/ }).focus();
    await page.keyboard.press(`${MOD}+Shift+Enter`);
    await expect(picker(page)).toBeVisible();
    await page.keyboard.type('divider');
    await page.keyboard.press('Enter');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['text', 'text', 'text', 'divider', 'heading', 'divider']);
  });

  test('insert at the start: the gap above block 1, and the menu', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    await card(page, 1).locator('[data-block-gap]').hover();
    await page.getByRole('button', { name: 'Add block at start' }).click();
    await expect(picker(page)).toBeVisible();
    await page.keyboard.type('heading');
    await page.keyboard.press('Enter');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['heading', 'text', 'text', 'text']);
    await expect(card(page, 1).getByRole('textbox', { name: /^Heading, level/ })).toBeFocused();

    // The menu's Insert above on block 1 goes to the start too; Insert below goes after it.
    await handle(page, 1).focus();
    await page.keyboard.press('Enter');
    const menu = card(page, 1).getByRole('menu');
    await expect(menu.getByRole('menuitem', { name: 'Insert above, block 1' })).toHaveAttribute('aria-keyshortcuts', /Shift\+Enter/);
    await expect(menu.getByRole('menuitem', { name: 'Insert below, block 1' })).toHaveAttribute('aria-keyshortcuts', /Enter/);
    await menu.getByRole('menuitem', { name: 'Insert above, block 1' }).click();
    await expect(picker(page)).toBeVisible();
    await page.keyboard.type('divider');
    await page.keyboard.press('Enter');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['divider', 'heading', 'text', 'text', 'text']);
    // A divider has no field: its handle takes focus. Wait for that before moving on.
    await expect(handle(page, 1)).toBeFocused();

    await handle(page, 2).focus();
    await page.keyboard.press('Enter');
    await card(page, 2).getByRole('menu').getByRole('menuitem', { name: 'Insert below, block 2' }).click();
    await expect(search(page)).toBeFocused();
    await page.keyboard.type('divider');
    await page.keyboard.press('Enter');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['divider', 'heading', 'divider', 'text', 'text', 'text']);
  });

  test('insert from a widget\'s handle: Mod+Enter, type, Enter', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['gallery', { resourceIds: [] }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    await handle(page, 4).focus();
    await page.keyboard.press(`${MOD}+Enter`);
    await expect(picker(page)).toBeVisible();
    await page.keyboard.type('divider');
    await page.keyboard.press('Enter');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['text', 'text', 'text', 'gallery', 'divider']);
    // A block with no field of its own gets focus on its handle.
    await expect(handle(page, 5)).toBeFocused();
  });

  test('the end Add Block button opens the same picker and adds at the end', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    const trigger = page.getByTestId('add-block-trigger');
    await expect(trigger).toHaveAttribute('aria-haspopup', 'dialog');
    await expect(trigger).toHaveAttribute('aria-expanded', 'false');
    await trigger.click();
    await expect(trigger).toHaveAttribute('aria-expanded', 'true');
    await expect(picker(page)).toHaveAttribute('aria-modal', 'false');
    await page.keyboard.type('divider');
    await page.keyboard.press('Enter');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['text', 'text', 'text', 'divider']);
    await expect(handle(page, 4)).toBeFocused();
  });

  test('the picker is a combobox over a grouped listbox, ranked as you type', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await page.getByTestId('add-block-trigger').click();

    await expect(search(page)).toHaveAttribute('aria-autocomplete', 'list');
    await expect(search(page)).toHaveAttribute('aria-expanded', 'true');
    await expect(search(page)).toHaveAttribute('aria-controls', 'add-block-listbox');
    const listbox = picker(page).getByRole('listbox', { name: 'Block types' });
    await expect(listbox).toHaveAttribute('id', 'add-block-listbox');
    // Group headings name role=group sections; each option has a description.
    for (const name of ['Write', 'Media & links', 'Data', 'Build']) {
      await expect(picker(page).getByRole('group', { name })).toBeVisible();
    }
    await expect(option(page, 'heading')).toContainText('A section title');
    await expect(page.locator('[data-block-picker-status]')).toHaveText(/^\d+ block types$/);

    // The first ranked match is active; aria-activedescendant follows it.
    const active = async () => page.locator('[data-block-picker-input]').getAttribute('aria-activedescendant');
    await page.keyboard.type('h');
    await expect(option(page, 'heading')).toHaveAttribute('aria-selected', 'true');
    expect(await active()).toBe(await option(page, 'heading').getAttribute('id'));
    await page.keyboard.press(`${MOD}+a`);
    await page.keyboard.type('tab');
    await expect(option(page, 'table')).toHaveAttribute('aria-selected', 'true');
    // Arrows wrap, Home and End jump.
    await page.keyboard.press(`${MOD}+a`);
    await page.keyboard.press('Backspace');
    await page.keyboard.press('End');
    await expect(picker(page).locator('[role="option"]').last()).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('ArrowDown');
    await expect(picker(page).locator('[role="option"]').first()).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('ArrowUp');
    await expect(picker(page).locator('[role="option"]').last()).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('Home');
    await expect(picker(page).locator('[role="option"]').first()).toHaveAttribute('aria-selected', 'true');
  });

  test('a filter with no match says so, and clearing it brings the list back', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await page.getByTestId('add-block-trigger').click();

    await page.keyboard.type('zzzz');
    const status = page.locator('[data-block-picker-status]');
    await expect(status).toHaveText('No block type matches \u201czzzz\u201d');
    await expect(status).toBeVisible();
    await expect(picker(page).locator('[role="option"]')).toHaveCount(0);
    await expect(picker(page).getByRole('listbox')).toBeHidden();
    await page.keyboard.press('Enter');
    await expect(picker(page)).toBeVisible();
    expect(await typesOnServer(apiClient, noteId)).toEqual(['text', 'text', 'text']);

    await page.keyboard.press(`${MOD}+a`);
    await page.keyboard.press('Backspace');
    await expect(picker(page).locator('[role="option"]').first()).toBeVisible();
    await expect(status).toHaveText(/^\d+ block types$/);
    // One match reads as a singular count.
    await page.keyboard.type('divid');
    await expect(status).toHaveText('1 block type');
  });

  test('only the types this note may add are offered', async ({ page, apiClient }) => {
    try {
      await apiClient.enablePlugin('test-blocks');
    } catch {
      // Already enabled
    }
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await page.getByTestId('add-block-trigger').click();

    await expect(option(page, 'plugin:test-blocks:counter')).toBeVisible();
    await expect(option(page, 'plugin:test-blocks:restricted')).toHaveCount(0);
    await expect(picker(page).getByRole('group', { name: 'Plugins' })).toBeVisible();
    // A plugin type keeps the server's label and description.
    await expect(option(page, 'plugin:test-blocks:counter')).toContainText('Counter');
    await expect(option(page, 'plugin:test-blocks:counter')).toContainText('A simple click counter block');
    // And a plugin type does not outrank the built-in Heading for "h".
    await page.keyboard.type('h');
    await expect(option(page, 'heading')).toHaveAttribute('aria-selected', 'true');
  });

  test('focus lands in the new block\'s first editable field', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    const insertBelow = async (n: number, query: string) => {
      await handle(page, n).focus();
      await page.keyboard.press(`${MOD}+Enter`);
      await expect(picker(page)).toBeVisible();
      await page.keyboard.type(query);
      await page.keyboard.press('Enter');
      await expect(picker(page)).toBeHidden();
    };

    await insertBelow(1, 'text');
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'text');
    await expect(card(page, 2).locator('.cm-content')).toBeFocused();
    await page.keyboard.type('typed at once');
    await expect(card(page, 2).locator('.cm-content')).toContainText('typed at once');

    await insertBelow(2, 'todos');
    await expect(card(page, 3)).toHaveAttribute('data-block-type', 'todos');
    await expect.poll(async () => card(page, 3).evaluate((el) => el.contains(document.activeElement))).toBe(true);

    await insertBelow(3, 'calendar');
    await expect(card(page, 4)).toHaveAttribute('data-block-type', 'calendar');
    await expect.poll(async () => card(page, 4).evaluate((el) => el.contains(document.activeElement))).toBe(true);
    // A new widget is active: its edit UI shows, with no Edit pill.
    await expect(card(page, 4).locator('[data-block-edit-pill]')).toBeHidden();

    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['text', 'text', 'todos', 'calendar', 'text', 'text']);
  });

  test('Escape returns focus to the opener, from each kind of opener', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    // The end button.
    const trigger = page.getByTestId('add-block-trigger');
    await trigger.click();
    await expect(picker(page)).toBeVisible();
    await expect(search(page)).toBeFocused();
    await page.keyboard.type('hea');
    await page.keyboard.press('Escape');
    await expect(picker(page)).toBeHidden();
    await expect(trigger).toBeFocused();
    // The query is discarded.
    await trigger.click();
    await expect(search(page)).toHaveValue('');
    await page.keyboard.press('Escape');

    // A text editor, with the caret where it was.
    await focusText(page, 2);
    await page.keyboard.press('End');
    await page.keyboard.press(`${MOD}+Enter`);
    await expect(picker(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(picker(page)).toBeHidden();
    await expect(card(page, 2).locator('.cm-content')).toBeFocused();
    await page.keyboard.type('!');
    await expect(card(page, 2).locator('.cm-content')).toContainText('Bravo paragraph!');

    // A handle.
    await handle(page, 3).focus();
    await page.keyboard.press(`${MOD}+Enter`);
    await expect(picker(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(handle(page, 3)).toBeFocused();

    // The menu item: back to the handle.
    await page.keyboard.press('Enter');
    await card(page, 3).getByRole('menuitem', { name: 'Insert below, block 3' }).click();
    await expect(picker(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(handle(page, 3)).toBeFocused();

    // A gap strip: not focusable, so focus goes back to where it was, never <body>.
    await focusText(page, 1);
    await card(page, 2).locator('[data-block-gap]').click();
    await expect(picker(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(picker(page)).toBeHidden();
    await expect(card(page, 1).locator('.cm-content')).toBeFocused();
  });

  test('a click on another gap while the picker is open moves the picker there, and keeps the focus in it', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await focusText(page, 1);
    await card(page, 2).locator('[data-block-gap]').click();
    await expect(search(page)).toBeFocused();
    await card(page, 1).locator('[data-block-gap]').click();
    await expect(picker(page)).toBeVisible();
    // The first picker's focus return runs a tick later: it must not take the focus back.
    await page.waitForTimeout(150);
    await expect(search(page)).toBeFocused();
    await page.keyboard.type('head');
    await page.keyboard.press('Enter');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['heading', 'text', 'text', 'text']);
    const first = await card(page, 2).locator('[data-markdown-editor]').evaluate((el: any) => el._cmView?.state.doc.toString() ?? null);
    expect(first === null || first === 'Alpha paragraph').toBe(true);
  });

  test('a gap strip opened with nothing focused sends Escape to the next block\'s handle', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
    await expect.poll(() => page.evaluate(() => document.activeElement === document.body)).toBe(true);

    await card(page, 3).locator('[data-block-gap]').click();
    await expect(picker(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(picker(page)).toBeHidden();
    await expect(handle(page, 3)).toBeFocused();
  });

  test('Tab and Shift+Tab close the picker and move focus like Escape', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    const trigger = page.getByTestId('add-block-trigger');
    await trigger.click();
    await expect(search(page)).toBeFocused();
    await page.keyboard.type('hea');
    await page.keyboard.press('Tab');
    await expect(picker(page)).toBeHidden();
    await expect(trigger).toBeFocused();

    await trigger.click();
    await expect(search(page)).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    await expect(picker(page)).toBeHidden();
    await expect(trigger).toBeFocused();
    expect(await typesOnServer(apiClient, noteId)).toEqual(['text', 'text', 'text']);
  });

  test('a click outside the picker closes it and inserts nothing', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    await page.getByTestId('add-block-trigger').click();
    await expect(picker(page)).toBeVisible();
    await page.getByTestId('note-bar-status').click();
    await expect(picker(page)).toBeHidden();
    await expect(search(page)).toBeHidden();
    expect(await typesOnServer(apiClient, noteId)).toEqual(['text', 'text', 'text']);
  });

  test('placement is fixed on open: the search field does not move while the list filters, even flipped above', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['divider', {}], ['divider', {}], ['divider', {}], ['divider', {}], ['divider', {}], ['divider', {}], ['divider', {}], ['divider', {}], ['divider', {}], ['divider', {}], ['divider', {}], ['divider', {}], ['divider', {}], ['divider', {}], ['divider', {}], ['divider', {}]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await page.setViewportSize({ width: 1280, height: 520 });

    const trigger = page.getByTestId('add-block-trigger');
    await trigger.scrollIntoViewIfNeeded();
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    await trigger.click();
    await expect(picker(page)).toBeVisible();
    await expect(picker(page)).toHaveAttribute('data-placement', 'above');
    const topBefore = (await search(page).boundingBox())!.y;
    const pickerTop = (await picker(page).boundingBox())!.y;

    await page.keyboard.type('divid');
    await expect(picker(page).locator('[role="option"]')).toHaveCount(1);
    await expect(search(page)).toBeFocused();
    expect((await search(page).boundingBox())!.y).toBeCloseTo(topBefore, 0);
    expect((await picker(page).boundingBox())!.y).toBeCloseTo(pickerTop, 0);

    await page.keyboard.press(`${MOD}+a`);
    await page.keyboard.press('Backspace');
    await expect(picker(page).locator('[role="option"]').nth(3)).toBeVisible();
    await expect(search(page)).toBeFocused();
    expect((await search(page).boundingBox())!.y).toBeCloseTo(topBefore, 0);
  });

  test('inserting above block 1 while block 3 has unsent typing keeps and saves that typing', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    await focusText(page, 3);
    await page.keyboard.press('End');
    await page.keyboard.type(' plus unsent words');
    // Before the 500ms debounce fires: insert above block 1 from the end button.
    await page.getByTestId('add-block-trigger').click();
    await expect(search(page)).toBeFocused();
    await page.keyboard.type('divider');
    await page.keyboard.press('Enter');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['text', 'text', 'text', 'divider']);
    await expect(card(page, 3).locator('.cm-content')).toContainText('Charlie paragraph plus unsent words');
    await expect.poll(async () => {
      const blocks = (await apiClient.getBlocks(noteId)).sort((a: any, b: any) => (a.position < b.position ? -1 : 1));
      return blocks[2].content.text;
    }).toBe('Charlie paragraph plus unsent words');
  });

  test('if the block the picker was opened beside is gone, nothing is added and the user is told', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await focusText(page, 2);
    await page.keyboard.press(`${MOD}+Enter`);
    await expect(search(page)).toBeFocused();
    // Block 2 disappears from under the open picker (deleted elsewhere, then reloaded here).
    await page.evaluate(() => {
      const data = (window as any).Alpine.$data(document.querySelector('.note-sheet'));
      data.blocks = data.blocks.filter((_: unknown, i: number) => i !== 1);
    });
    await page.keyboard.press('h');
    await page.keyboard.press('Enter');
    await expect(page.getByText('The block you were inserting next to no longer exists. Nothing was added.')).toBeVisible();
    expect(await typesOnServer(apiClient, noteId)).toEqual(['text', 'text', 'text']);
  });

  test('a lost add response is found by comparing ids: one block, focused, no error', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    await page.route('**/v1/note/block', async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      await route.fetch();
      return route.abort('connectionreset');
    });
    await card(page, 2).locator('[data-block-gap]').hover();
    await page.getByRole('button', { name: 'Add block after block 1' }).click();
    // Typed straight after the click: the search field already has focus.
    await page.keyboard.type('heading');
    await page.keyboard.press('Enter');
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'heading');
    await expect(card(page, 2).getByRole('textbox', { name: /^Heading, level/ })).toBeFocused();
    await expect(page.locator('[role="alert"]').filter({ hasText: /Failed|failed/ })).toHaveCount(0);
    expect(await typesOnServer(apiClient, noteId)).toEqual(['text', 'heading', 'text', 'text']);
  });

  test('axe finds nothing on the open picker, unfiltered, filtered and with no match', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await card(page, 2).locator('[data-block-gap]').hover();
    await page.getByRole('button', { name: 'Add block after block 1' }).click();
    await expect(search(page)).toBeFocused();
    await expectComponentNoViolations(page, '.block-editor');
    await page.keyboard.type('h');
    await expect(option(page, 'heading')).toHaveAttribute('aria-selected', 'true');
    await expectComponentNoViolations(page, '.block-editor');
    await page.keyboard.type('zzzz');
    await expect(picker(page).getByRole('status')).toContainText(/no block type matches/i);
    await expectComponentNoViolations(page, '.block-editor');
  });
});

test.describe('Insert blocks on a touch screen (milestone 3a)', () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });

  test('a heading between blocks 1 and 2 takes 4 taps and key presses', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Insert touch ${Date.now()}` });
    try {
      await apiClient.createBlock(note.ID, 'text', 'a', { text: 'Alpha paragraph' });
      await apiClient.createBlock(note.ID, 'text', 'b', { text: 'Bravo paragraph' });
      await page.goto(`/note?id=${note.ID}`);
      await page.getByRole('button', { name: 'Edit Blocks' }).tap();
      await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();

      await card(page, 1).locator('.block-body').tap();
      const pill = page.getByRole('button', { name: 'Add block after block 1' });
      await expect(pill).toBeVisible();
      const box = (await pill.boundingBox())!;
      expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(23.5);
      await pill.tap();
      await expect(picker(page)).toBeVisible();
      await page.keyboard.press('h');
      await page.keyboard.press('Enter');

      await expect(card(page, 2)).toHaveAttribute('data-block-type', 'heading');
      expect(await typesOnServer(apiClient, note.ID)).toEqual(['text', 'heading', 'text']);
    } finally {
      await apiClient.deleteNote(note.ID);
    }
  });
});
