/**
 * Note editing UX, milestone 3b: the authoring keys
 * (docs/plans/2026-12-17-note-editing-ux.md, section 2: "To-do keys", "Slash and
 * Backspace in a text block", "How users discover the chords"; verification cases
 * (b), (d), (e), (j), (k) and (l) of criterion 2).
 */
import type { Locator, Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';
import { editBlock } from '../../helpers/block-actions';

const MOD = process.platform === 'darwin' ? 'Meta' : 'Control';

const card = (page: Page, n: number) => page.locator('.block-card').nth(n - 1);
const fields = (page: Page, n: number) => card(page, n).locator('textarea[data-block-input]');
const picker = (page: Page) => page.getByRole('dialog', { name: 'Insert block' });
const search = (page: Page) => picker(page).getByRole('combobox');

async function enterEdit(page: Page) {
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
  await page.mouse.move(0, 0);
}

async function blocksOnServer(apiClient: any, noteId: number): Promise<any[]> {
  const blocks = await apiClient.getBlocks(noteId);
  return blocks.sort((a: any, b: any) => (a.position < b.position ? -1 : 1));
}

const typesOnServer = async (apiClient: any, noteId: number) => (await blocksOnServer(apiClient, noteId)).map((b) => b.type);

async function focusText(page: Page, n: number) {
  await card(page, n).locator('.cm-content').click();
  await expect(card(page, n).locator('.cm-content')).toBeFocused();
}

/** A text block's document, read from its CodeMirror view (the placeholder is not part of it). */
const docOf = (page: Page, n: number) => card(page, n).locator('[data-markdown-editor]').evaluate((el: any) => el._cmView.state.doc.toString());

const values = (locator: Locator) => locator.evaluateAll((els) => els.map((el) => (el as HTMLTextAreaElement).value));

test.describe('Authoring keys: to-dos, headings, slash and Backspace (milestone 3b)', () => {
  const noteIds: number[] = [];

  test.beforeEach(async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
  });

  async function makeNote(apiClient: any, blocks: Array<[string, Record<string, unknown>]>) {
    const note = await apiClient.createNote({ name: `Keys note ${Date.now()}-${noteIds.length}` });
    noteIds.push(note.ID);
    let pos = 97;
    for (const [type, content] of blocks) await apiClient.createBlock(note.ID, type, String.fromCharCode(pos++), content);
    return note.ID as number;
  }

  const todo = (...labels: string[]) => ['todos', { items: labels.map((label, i) => ({ id: `t${i + 1}`, label })) }] as [string, Record<string, unknown>];

  test('(b) keyboard only: Mod+Enter, "tod", Enter, "milk", Enter, "eggs" makes a saved two-item list', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'Intro' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await focusText(page, 1);

    await page.keyboard.press(`${MOD}+Enter`);
    await expect(picker(page)).toBeVisible();
    await page.keyboard.type('tod');
    await page.keyboard.press('Enter');
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'todos');
    // A new list has no items: its first row is UI-only and has the focus.
    await expect(fields(page, 2).first()).toBeFocused();
    await expect(fields(page, 2).first()).toHaveAttribute('placeholder', 'To-do');
    await page.keyboard.type('milk');
    await page.keyboard.press('Enter');
    await page.keyboard.type('eggs');
    await expect(fields(page, 2)).toHaveCount(2);

    await expect.poll(async () => {
      const blocks = await blocksOnServer(apiClient, noteId);
      return blocks.map((b) => b.type + ':' + (b.content?.items || []).map((i: any) => i.label).join(','));
    }).toEqual(['text:', 'todos:milk,eggs']);
    await page.reload();
    await enterEdit(page);
    await expect(fields(page, 2)).toHaveCount(2);
    expect(await values(fields(page, 2))).toEqual(['milk', 'eggs']);
  });

  test('Enter splits an item at the caret; the new item has the focus, starts unchecked and ArrowUp goes back', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [todo('buy milk', 'tail')]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const first = fields(page, 1).first();
    await page.getByRole('checkbox', { name: 'Done: to-do item 1' }).check();
    await first.focus();
    await first.evaluate((el: HTMLTextAreaElement) => el.setSelectionRange(3, 3));
    await page.keyboard.press('Enter');

    await expect(fields(page, 1)).toHaveCount(3);
    expect(await values(fields(page, 1))).toEqual(['buy', ' milk', 'tail']);
    await expect(fields(page, 1).nth(1)).toBeFocused();
    expect(await fields(page, 1).nth(1).evaluate((el: HTMLTextAreaElement) => [el.selectionStart, el.selectionEnd])).toEqual([0, 0]);
    await expect(page.getByRole('checkbox', { name: 'Done: to-do item 1' })).toBeChecked();
    await expect(page.getByRole('checkbox', { name: 'Done: to-do item 2' })).not.toBeChecked();
    await expect.poll(async () => (await blocksOnServer(apiClient, noteId))[0].content.items.map((i: any) => i.label)).toEqual(['buy', ' milk', 'tail']);

    // Arrow keys still walk the items.
    await page.keyboard.press('ArrowUp');
    await expect(fields(page, 1).first()).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await expect(fields(page, 1).nth(1)).toBeFocused();
  });

  test('pasting lines into an item splits them into items; a heading turns them into spaces', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['heading', { text: 'Title', level: 2 }], todo('buy ', 'last')]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const paste = (locator: Locator, text: string) => locator.evaluate((el: HTMLTextAreaElement, t: string) => {
      el.focus();
      el.setSelectionRange(el.value.length, el.value.length);
      const data = new DataTransfer();
      data.setData('text/plain', t);
      el.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
    }, text);

    await paste(fields(page, 2).first(), 'milk\n\n eggs \nbread\n');
    expect(await values(fields(page, 2))).toEqual(['buy milk', 'eggs', 'bread', 'last']);
    await expect(fields(page, 2).nth(2)).toBeFocused();
    await expect.poll(async () => (await blocksOnServer(apiClient, noteId))[1].content.items.map((i: any) => i.label)).toEqual(['buy milk', 'eggs', 'bread', 'last']);

    await paste(fields(page, 1).first(), ' one\ntwo');
    await expect(fields(page, 1).first()).toHaveValue('Title one two');
    // A single-line paste is ordinary text.
    await paste(fields(page, 2).nth(3), 'x');
    expect(await values(fields(page, 2))).toEqual(['buy milk', 'eggs', 'bread', 'last']);
  });

  test('Enter on an empty last item leaves the list: the item goes and a text block below has the caret', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'Intro' }], todo('one', 'two'), ['text', { text: 'After' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await fields(page, 2).nth(1).focus();
    await page.keyboard.press('End');
    await page.keyboard.press('Enter');
    await expect(fields(page, 2)).toHaveCount(3);
    await expect(fields(page, 2).nth(2)).toBeFocused();
    await expect(fields(page, 2).nth(2)).toHaveValue('');
    await page.keyboard.press('Enter');

    await expect(page.locator('.block-card')).toHaveCount(4);
    await expect(card(page, 3)).toHaveAttribute('data-block-type', 'text');
    await expect(card(page, 3).locator('.cm-content')).toBeFocused();
    await expect(fields(page, 2)).toHaveCount(2);
    await page.keyboard.type('typed below');
    await expect.poll(async () => {
      const blocks = await blocksOnServer(apiClient, noteId);
      return blocks.map((b) => b.type === 'todos' ? 'todos:' + b.content.items.length : b.content.text);
    }).toEqual(['Intro', 'todos:2', 'typed below', 'After']);

    // Backspace in that (now empty) text block brings the cursor back to the end of the list.
    await page.keyboard.press('ControlOrMeta+A');
    await page.keyboard.press('Backspace');
    await page.keyboard.press('Backspace');
    await expect(page.locator('.block-card')).toHaveCount(3);
    await expect(fields(page, 2).nth(1)).toBeFocused();
    expect(await fields(page, 2).nth(1).evaluate((el: HTMLTextAreaElement) => el.selectionStart)).toBe(3);
  });

  test('(d) Backspace in an empty item removes it and focuses the end of the previous item; in the first item it does nothing', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [todo('one', 'two', '')]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await fields(page, 1).nth(2).focus();
    await page.keyboard.press('Backspace');
    await expect(fields(page, 1)).toHaveCount(2);
    await expect(fields(page, 1).nth(1)).toBeFocused();
    expect(await fields(page, 1).nth(1).evaluate((el: HTMLTextAreaElement) => el.selectionStart)).toBe(3);
    await expect.poll(async () => (await blocksOnServer(apiClient, noteId))[0].content.items.map((i: any) => i.label)).toEqual(['one', 'two']);

    // The first item, emptied, stays while others remain.
    await fields(page, 1).first().focus();
    await page.keyboard.press('ControlOrMeta+A');
    await page.keyboard.press('Backspace');
    await page.keyboard.press('Backspace');
    await expect(fields(page, 1)).toHaveCount(2);
    await expect(fields(page, 1).first()).toBeFocused();
    await expect(page.locator('.block-card')).toHaveCount(1);
  });

  test('(j) Enter during an IME composition in a to-do or a heading adds nothing', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['heading', { text: 'Title', level: 2 }], todo('one')]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    for (const [n, locator] of [[1, fields(page, 1).first()], [2, fields(page, 2).first()]] as Array<[number, Locator]>) {
      await locator.focus();
      const prevented = await locator.evaluate((el) => {
        const event = new KeyboardEvent('keydown', { key: 'Enter', isComposing: true, keyCode: 229, bubbles: true, cancelable: true });
        el.dispatchEvent(event);
        return event.defaultPrevented;
      });
      expect(prevented, `block ${n}`).toBe(false);
    }
    await expect(page.locator('.block-card')).toHaveCount(2);
    await expect(fields(page, 2)).toHaveCount(1);
  });

  test('Enter in a heading above the first text block adds an empty block, not a copy of the description', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['heading', { text: 'Title', level: 2 }], ['text', { text: 'Hello' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await fields(page, 1).focus();
    await page.keyboard.press('End');
    await page.keyboard.press('Enter');
    await expect(page.locator('.block-card')).toHaveCount(3);
    await expect(card(page, 2).locator('.cm-content')).toBeFocused();
    expect(await docOf(page, 2)).toBe('');
    const blocks = await blocksOnServer(apiClient, noteId);
    expect(blocks.map((b) => b.content.text ?? b.type)).toEqual(['Title', '', 'Hello']);
    expect((await apiClient.getNote(noteId)).Description).toBe('Hello');

    // Typing into the new block makes it the one the description follows.
    await page.keyboard.type('Intro');
    await expect.poll(async () => (await apiClient.getNote(noteId)).Description).toBe('Intro');
  });

  test('(e) Enter in a heading adds a text block below with the caret in it, wherever the caret was', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'Intro' }], ['heading', { text: 'Section', level: 2 }], ['text', { text: 'After' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const heading = fields(page, 2).first();
    await heading.focus();
    await heading.evaluate((el: HTMLTextAreaElement) => el.setSelectionRange(3, 3));
    await page.keyboard.press('Enter');

    await expect(page.locator('.block-card')).toHaveCount(4);
    await expect(card(page, 3)).toHaveAttribute('data-block-type', 'text');
    await expect(card(page, 3).locator('.cm-content')).toBeFocused();
    await expect(heading).toHaveValue('Section');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['text', 'heading', 'text', 'text']);
    // The heading kept its whole text; "Enter, /, tod, Enter" then makes a to-do list from the keyboard.
    await page.keyboard.type('/');
    await expect(picker(page)).toBeVisible();
    await page.keyboard.type('tod');
    await page.keyboard.press('Enter');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['text', 'heading', 'todos', 'text']);
    expect((await blocksOnServer(apiClient, noteId))[1].content.text).toBe('Section');
  });

  test('`/` in an empty text block opens the picker in replace mode; the chosen type replaces the block', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'First' }], ['text', { text: '' }], ['text', { text: 'Last' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await focusText(page, 2);
    await expect(card(page, 2).locator('.cm-placeholder')).toHaveText('Type / to choose a block');
    await page.keyboard.type('/');
    await expect(picker(page)).toBeVisible();
    await expect(search(page)).toBeFocused();
    expect(await docOf(page, 2)).toBe('');
    await page.keyboard.type('head');
    await page.keyboard.press('Enter');

    await expect(page.locator('.block-card')).toHaveCount(3);
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'heading');
    await expect(fields(page, 2).first()).toBeFocused();
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['text', 'heading', 'text']);
  });

  test('Escape from the replace picker types the slash, so a block can start with one', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'First' }], ['text', { text: '' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await focusText(page, 2);
    await page.keyboard.type('/');
    await expect(picker(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(picker(page)).toBeHidden();
    await expect(card(page, 2).locator('.cm-content')).toBeFocused();
    await expect.poll(() => docOf(page, 2)).toBe('/');
    await page.keyboard.type('usr/bin');
    await expect.poll(() => docOf(page, 2)).toBe('/usr/bin');
    await expect.poll(async () => (await blocksOnServer(apiClient, noteId))[1].content.text).toBe('/usr/bin');
    // The slash only opens the picker in an empty block.
    await page.keyboard.type('/x');
    await expect(picker(page)).toBeHidden();
  });

  test('`/` on a layout where it is Shift+7 opens the picker; "## " in an empty text block is just text', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'First' }], ['text', { text: '' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await focusText(page, 2);
    await page.locator('.block-card').nth(1).locator('.cm-content').evaluate((el) => {
      el.dispatchEvent(new KeyboardEvent('keydown', { key: '/', code: 'Digit7', shiftKey: true, bubbles: true, cancelable: true }));
    });
    await expect(picker(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(card(page, 2).locator('.cm-content')).toBeFocused();
    // Escape typed the slash; clear it and type a markdown prefix, which stays text.
    await page.keyboard.press('Backspace');
    await page.keyboard.type('## ');
    await expect(picker(page)).toBeHidden();
    await expect.poll(() => docOf(page, 2)).toBe('## ');
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'text');
  });

  test('a failed add leaves the empty block and returns the caret to it', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'First' }], ['text', { text: '' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await focusText(page, 2);
    await page.route('**/v1/note/block', (route) => route.request().method() === 'POST'
      ? route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: 'boom' }) })
      : route.continue());
    await page.keyboard.type('/');
    await page.keyboard.type('head');
    await page.keyboard.press('Enter');
    await expect(page.getByRole('alert')).toContainText(/boom|Failed/);
    await expect(page.locator('.block-card')).toHaveCount(2);
    await expect(card(page, 2).locator('.cm-content')).toBeFocused();
    expect(await typesOnServer(apiClient, noteId)).toEqual(['text', 'text']);
  });

  test('Backspace in an empty text block deletes it and puts the caret at the end of the previous block; the description follows an empty first block', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: '' }], ['text', { text: 'Second' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await focusText(page, 1);
    await page.keyboard.press('Backspace');
    await expect(page.locator('.block-card')).toHaveCount(1);
    // The first block had no previous one: the caret lands at the start of the next.
    await expect(card(page, 1).locator('.cm-content')).toBeFocused();
    await expect.poll(async () => (await apiClient.getNote(noteId)).Description).toBe('Second');
    expect(await typesOnServer(apiClient, noteId)).toEqual(['text']);
  });

  test('Backspace in an empty heading deletes it and focuses the end of the previous block', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'Alpha' }], ['heading', { text: '', level: 2 }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await fields(page, 2).first().focus();
    await page.keyboard.press('Backspace');
    await expect(page.locator('.block-card')).toHaveCount(1);
    await expect(card(page, 1).locator('.cm-content')).toBeFocused();
    await page.keyboard.type('!');
    await expect.poll(() => docOf(page, 1)).toBe('Alpha!');
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['text']);
  });

  test('Backspace does not delete a heading with text, or a text block with text', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'Alpha' }], ['heading', { text: 'H', level: 2 }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await fields(page, 2).first().focus();
    await page.keyboard.press('Home');
    await page.keyboard.press('Backspace');
    await expect(page.locator('.block-card')).toHaveCount(2);
    await expect(fields(page, 2).first()).toHaveValue('H');
    await focusText(page, 1);
    await page.keyboard.press('ControlOrMeta+A');
    await page.keyboard.press('Backspace');
    await expect.poll(() => docOf(page, 1)).toBe('');
    await expect(page.locator('.block-card')).toHaveCount(2);
  });

  test('a held Backspace deletes at most one empty block', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'Alpha' }], ['heading', { text: '', level: 2 }], ['heading', { text: '', level: 3 }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await fields(page, 3).first().focus();
    // Playwright marks every down after the first as an auto-repeat.
    await page.keyboard.down('Backspace');
    for (let i = 0; i < 6; i++) await page.keyboard.down('Backspace');
    await page.keyboard.up('Backspace');
    await expect(page.locator('.block-card')).toHaveCount(2);
    await page.waitForTimeout(400);
    await expect(page.locator('.block-card')).toHaveCount(2);
    expect(await typesOnServer(apiClient, noteId)).toEqual(['text', 'heading']);
    // A fresh press continues.
    await expect(fields(page, 2).first()).toBeFocused();
    await page.keyboard.press('Backspace');
    await expect(page.locator('.block-card')).toHaveCount(1);
  });

  test('a note\'s only block is never deleted by Backspace', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: '' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await focusText(page, 1);
    await page.keyboard.press('Backspace');
    await page.keyboard.press('Backspace');
    await page.waitForTimeout(300);
    await expect(page.locator('.block-card')).toHaveCount(1);
    expect(await typesOnServer(apiClient, noteId)).toEqual(['text']);
    // Same for an empty heading and an empty to-do list.
    const other = await makeNote(apiClient, [['heading', { text: '', level: 2 }]]);
    await page.goto(`/note?id=${other}`);
    await enterEdit(page);
    await fields(page, 1).first().focus();
    await page.keyboard.press('Backspace');
    await page.waitForTimeout(300);
    await expect(page.locator('.block-card')).toHaveCount(1);
  });

  test('an empty to-do list (no items) is deleted by Backspace in its row; the row is never saved as an item', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'Alpha' }], ['todos', { items: [] }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await fields(page, 2).first().focus();
    await page.keyboard.press('Enter');
    expect((await blocksOnServer(apiClient, noteId))[1].content.items).toEqual([]);
    await expect(fields(page, 2)).toHaveCount(1);
    await page.keyboard.press('Backspace');
    await expect(page.locator('.block-card')).toHaveCount(1);
    await expect(card(page, 1).locator('.cm-content')).toBeFocused();
    await expect.poll(() => typesOnServer(apiClient, noteId)).toEqual(['text']);
  });

  test('items left blank are dropped when editing is done, and view mode never shows them', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [todo('one', '', 'three')]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
    await expect(page.locator('.block-card').first().locator('li')).toHaveCount(2);
    await expect.poll(async () => (await blocksOnServer(apiClient, noteId))[0].content.items.map((i: any) => i.label)).toEqual(['one', 'three']);
  });

  test('Add item and the remove buttons are pointer shortcuts, not tab stops', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [todo('one', 'two')]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await fields(page, 1).first().focus();
    const add = card(page, 1).getByRole('button', { name: '+ Add item' });
    await expect(add).toBeVisible();
    await expect(add).toHaveAttribute('tabindex', '-1');
    for (const button of await card(page, 1).getByRole('button', { name: /Remove to-do item/ }).all()) {
      await expect(button).toHaveAttribute('tabindex', '-1');
    }
    // Tab from the first label goes to the next item's checkbox, then its label, never a button.
    await page.keyboard.press('Tab');
    await expect(page.getByRole('checkbox', { name: 'Done: to-do item 2' })).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(fields(page, 1).nth(1)).toBeFocused();
    // The button still adds an item with the caret in it.
    await add.click();
    await expect(fields(page, 1)).toHaveCount(3);
    await expect(fields(page, 1).nth(2)).toBeFocused();
  });

  test('(l) Alt+ArrowLeft in a heading moves the caret by a word, and Mod+Enter still inserts from a to-do', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['heading', { text: 'one two three', level: 2 }], todo('x')]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const heading = fields(page, 1).first();
    await heading.focus();
    // The editor binds only Up and Down with Alt, so it leaves Alt+ArrowLeft to the browser.
    // Read on window, after the editor's own listener on its root has run.
    await page.evaluate(() => window.addEventListener('keydown', (e) => {
      if (e.key === 'ArrowLeft' && e.altKey) (window as any).__altLeftPrevented = e.defaultPrevented;
    }));
    await page.keyboard.press('End');
    await page.keyboard.press('Alt+ArrowLeft');
    expect(await page.evaluate(() => (window as any).__altLeftPrevented)).toBe(false);
    // Moving by a word is Option+Left on macOS and Ctrl+Left elsewhere (Alt+Left moves nothing
    // there). The browser's platform decides, not the test runner's: they differ under a remote browser.
    const mac = await page.evaluate(() => /Mac/.test(navigator.platform));
    await page.keyboard.press('End');
    await page.keyboard.press(mac ? 'Alt+ArrowLeft' : 'Control+ArrowLeft');
    expect(await heading.evaluate((el: HTMLTextAreaElement) => el.selectionStart)).toBeLessThan('one two three'.length);
    expect(await heading.evaluate((el: HTMLTextAreaElement) => el.selectionStart)).toBeGreaterThan(0);
    await fields(page, 2).first().focus();
    await page.keyboard.press(`${MOD}+Enter`);
    await expect(picker(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(fields(page, 2).first()).toBeFocused();
  });

  test('(k) Mod+Enter inside a spreadsheet cell editor opens no picker', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'Alpha' }], ['spreadsheet', {
      format: 'y11n-workbook', version: 1, sheets: [{ id: 's1', name: 'Sheet1', rows: 20, cols: 8, cells: {} }],
    }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await editBlock(page, page.locator('.block-card[data-block-type="spreadsheet"]').first());
    const grid = page.locator('[data-spreadsheet-host] y11n-spreadsheet').first();
    const cell = grid.locator('[data-row="0"][data-col="0"]');
    await cell.dblclick();
    await page.keyboard.type('12');
    await page.keyboard.press(`${MOD}+Enter`);
    await expect(picker(page)).toBeHidden();
    await page.keyboard.press('Escape');
    await expect(picker(page)).toBeHidden();
  });

  test('the heading and to-do hints say what Enter does and name the insert chord', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['heading', { text: 'Title', level: 2 }], todo('x')]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const describedBy = async (locator: Locator) => locator.evaluate((el) => (el.getAttribute('aria-describedby') || '').split(/\s+/).map((id) => document.getElementById(id)?.textContent || '').join(' '));
    const heading = await describedBy(fields(page, 1).first());
    expect(heading).toContain('Enter adds a text block below');
    expect(heading).toContain('Enter inserts a block of any type');
    expect(heading).toContain('Alt+Up or Alt+Down moves the block');
    const item = await describedBy(fields(page, 2).first());
    expect(item).toContain('Enter adds an item');
    expect(item).toContain('Backspace on an empty item removes it');
    expect(item).toContain('Enter inserts a block of any type');
  });

  test('the sticky bar carries the one-line hint from md up; the Shortcuts list has the authoring keys', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['text', { text: 'Alpha' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const mod = process.platform === 'darwin' ? '\u2318' : 'Ctrl';
    const hint = page.getByTestId('note-bar-hint');
    const endHint = page.getByTestId('note-end-hint');
    await expect(hint).toBeVisible();
    // At 1280px the bar's hint fits whole (nothing truncated) and the end button repeats nothing.
    await expect(hint).toHaveText(`Hover between blocks to insert \u00b7 ${mod} Enter adds a block`, { useInnerText: true });
    expect(await hint.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await expect(endHint).toBeHidden();
    // It is on screen wherever the user is: the bar is sticky.
    await page.evaluate(() => window.scrollBy(0, 400));
    await expect(hint).toBeVisible();

    await page.getByTestId('note-shortcuts-button').click();
    const list = page.getByTestId('note-shortcuts');
    await expect(list).toContainText('Backspace');
    await expect(list).toContainText('In an empty text block, open the picker');
    await expect(list).toContainText('In a heading, add a text block below');
    // The chord names the platform's key, never the placeholder "Mod", and the long notes sit under a closed details element.
    await expect(list.locator('[data-shortcut="insert"] kbd').first()).toHaveText(`${mod}+Enter`);
    await expect(list.locator('[data-shortcut="insert"] kbd').nth(1)).toHaveText(`${mod}+Shift+Enter`);
    await expect(list.locator('kbd', { hasText: 'Mod' })).toHaveCount(0);
    await expect(list.locator('details')).not.toHaveAttribute('open', '');

    // Where there is room for it, the hint leads with how to edit a widget, and still fits.
    await page.setViewportSize({ width: 1536, height: 800 });
    await expect(hint).toHaveText(`Click a table or other widget to edit it \u00b7 Hover between blocks to insert \u00b7 ${mod} Enter adds a block`, { useInnerText: true });
    expect(await hint.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await expect(endHint).toBeHidden();

    // Below md the bar has no hint, and the end button's line, worded for touch, replaces it.
    await page.setViewportSize({ width: 600, height: 800 });
    await expect(hint).toBeHidden();
    await expect(endHint).toBeVisible();
    await expect(endHint).toHaveText('Tap a table or other widget to edit it \u00b7 Tap Add Block to insert');
  });

  test('Alt+Arrow in a multi-line text block moves the block once and leaves its lines in order', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [
      ['heading', { text: 'Top', level: 2 }],
      ['text', { text: 'one\ntwo\nthree' }],
      ['heading', { text: 'End', level: 2 }],
      ['heading', { text: 'Last', level: 2 }],
    ]);
    const order = async () => (await blocksOnServer(apiClient, noteId)).map((b) => b.content?.text);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await focusText(page, 2);
    // The caret on the middle line: CodeMirror's own Alt+Arrow would swap it with a neighbour.
    await card(page, 2).locator('[data-markdown-editor]').evaluate((el: any) => {
      const view = el._cmView;
      view.dispatch({ selection: { anchor: view.state.doc.line(2).from + 1 } });
    });

    await page.keyboard.press('Alt+ArrowDown');
    await expect.poll(order).toEqual(['Top', 'End', 'one\ntwo\nthree', 'Last']);
    await expect(card(page, 3).locator('.cm-content')).toBeFocused();
    expect(await docOf(page, 3)).toBe('one\ntwo\nthree');

    await page.keyboard.press('Alt+ArrowUp');
    await expect.poll(order).toEqual(['Top', 'one\ntwo\nthree', 'End', 'Last']);
    expect(await docOf(page, 2)).toBe('one\ntwo\nthree');
    // Nothing else is in flight: the block moved once per press.
    await page.waitForTimeout(300);
    expect(await order()).toEqual(['Top', 'one\ntwo\nthree', 'End', 'Last']);
  });

  test('the first character in an empty list moves focus to the new item before the next frame, so no key is lost', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['todos', { items: [] }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const row = card(page, 1).locator('textarea[data-todo-row]');
    await row.focus();
    // Type "m" and look at the focus once Alpine's flush has run, before any
    // task or animation frame: a key typed next goes wherever focus is then.
    const focused = await row.evaluate(async (el: HTMLTextAreaElement) => {
      el.value = 'm';
      el.dispatchEvent(new InputEvent('input', { bubbles: true, data: 'm', inputType: 'insertText' }));
      // Microtasks only: Alpine's flush and the editor's first focus retry run there.
      for (let i = 0; i < 5; i++) await Promise.resolve();
      const active = document.activeElement as HTMLTextAreaElement | null;
      return { item: !!active?.matches('textarea[data-block-input]:not([data-todo-row])'), value: active?.value };
    });
    expect(focused).toEqual({ item: true, value: 'm' });
  });

  test('the Shortcuts panel fits a short viewport and scrolls from the keyboard to its last entry', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, Array.from({ length: 8 }, () => ['text', { text: 'A paragraph that runs on. '.repeat(12) }] as [string, Record<string, unknown>]));
    await page.setViewportSize({ width: 800, height: 360 });
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    // Into the note, where the bar has stuck under the header: the page no longer moves the panel.
    await page.evaluate(() => window.scrollBy(0, 400));
    await page.getByTestId('note-shortcuts-button').click();
    const panel = page.getByTestId('note-shortcuts');
    await expect(panel).toBeVisible();
    await expect.poll(() => panel.evaluate((el) => el.getBoundingClientRect().bottom)).toBeLessThanOrEqual(360);
    expect(await panel.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
    // A keyboard user can scroll it: it takes focus, and End reaches the last entry.
    await panel.focus();
    await expect(panel).toBeFocused();
    await page.keyboard.press('End');
    const last = panel.locator('li').last();
    await expect.poll(() => last.evaluate((el) => {
      const r = el.getBoundingClientRect();
      const p = el.closest('[data-testid="note-shortcuts"]')!.getBoundingClientRect();
      return r.bottom <= p.bottom + 1 && r.top >= p.top - 1;
    })).toBe(true);
    // Escape closes it and puts focus back on the button that opened it.
    await page.keyboard.press('Escape');
    await expect(panel).toBeHidden();
    await expect(page.getByTestId('note-shortcuts-button')).toBeFocused();
    // Done closes it for good: the next edit session starts without it.
    await page.getByTestId('note-shortcuts-button').click();
    await expect(panel).toBeVisible();
    await page.getByRole('button', { name: 'Done' }).click();
    await enterEdit(page);
    await expect(panel).toBeHidden();
  });

  test('a text block\'s editor is named for its current position after the block moves', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient, [['heading', { text: 'Top', level: 2 }], ['text', { text: 'Alpha' }]]);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await focusText(page, 2);
    await expect(card(page, 2).locator('.cm-content')).toHaveAccessibleName('Text block 2');
    await page.keyboard.press('Alt+ArrowUp');
    await expect(card(page, 1)).toHaveAttribute('data-block-type', 'text');
    await expect(card(page, 1).locator('.cm-content')).toHaveAccessibleName('Text block 1');
  });
});

test.describe('The one-line hint on a touch screen', () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 1024, height: 768 } });

  test('a wide touch screen shows the touch wording under the end button and no hover wording in the bar', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Hint touch ${Date.now()}` });
    try {
      await apiClient.createBlock(note.ID, 'text', 'a', { text: 'Alpha' });
      await page.goto(`/note?id=${note.ID}`);
      await page.getByRole('button', { name: 'Edit Blocks' }).tap();
      await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
      await expect(page.getByTestId('note-bar-hint')).toBeHidden();
      await expect(page.getByTestId('note-end-hint')).toHaveText('Tap a table or other widget to edit it \u00b7 Tap Add Block to insert');
    } finally {
      await apiClient.deleteNote(note.ID);
    }
  });
});
