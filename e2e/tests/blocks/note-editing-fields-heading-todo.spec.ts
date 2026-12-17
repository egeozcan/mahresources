/**
 * Note editing UX, milestone 2a: heading and to-do edit views, Alt+Arrow moves and
 * arrow keys crossing block edges
 * (docs/plans/2026-12-17-note-editing-ux.md, section 1 "Edit views that match the
 * view mode" and section 2 "Keyboard").
 *
 * Geometry assertions compare two measurements from the same browser on the same
 * page, so a fallback font shifts both sides equally.
 */
import type { Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';
import { test, expect } from '../../fixtures/base.fixture';

const LONG = 'A long heading that has to wrap onto several lines when it is set at the larger sizes, because it keeps going well past the width of the sheet';
const LONG_LABEL = 'A long to-do label that has to wrap onto a second line and a third one, because it runs on well past the width of the text column of the sheet';

const card = (page: Page, n: number) => page.locator('.block-card').nth(n - 1);
const handle = (page: Page, n: number) => card(page, n).locator('[data-block-control="menu"]');

async function enterEdit(page: Page) {
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
  await page.mouse.move(0, 0);
}

async function fontsReady(page: Page) {
  await page.evaluate(() => document.fonts.ready.then(() => undefined));
}

async function serverOrder(apiClient: any, noteId: number): Promise<string[]> {
  const blocks = await apiClient.getBlocks(noteId);
  return blocks.sort((a: any, b: any) => (a.position < b.position ? -1 : 1)).map((b: any) => b.content?.text ?? b.type);
}

function luminance([r, g, b]: number[]) {
  const c = [r, g, b].map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2];
}

function contrast(a: number[], b: number[]) {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

const rgbOf = (css: string) => (css.match(/\d+(\.\d+)?/g) || []).slice(0, 3).map(Number);

test.describe('Heading and to-do edit views (milestone 2a)', () => {
  test.beforeEach(async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
  });

  const noteIds: number[] = [];
  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
  });

  /** Fixture A: every heading level (one wrapping), a to-do list with a wrapping label, text. */
  async function fixtureA(apiClient: any) {
    const note = await apiClient.createNote({ name: `Fields note ${Date.now()}-${noteIds.length}` });
    noteIds.push(note.ID);
    const levels: [number, string][] = [[1, 'Level one'], [2, LONG], [3, 'Level three'], [4, LONG], [5, 'Level five'], [6, LONG]];
    let pos = 97;
    for (const [level, text] of levels) {
      await apiClient.createBlock(note.ID, 'heading', String.fromCharCode(pos++), { text, level });
    }
    await apiClient.createBlock(note.ID, 'todos', String.fromCharCode(pos++), {
      items: [{ id: 't1', label: 'Buy milk' }, { id: 't2', label: LONG_LABEL }, { id: 't3', label: 'Buy eggs' }],
    });
    await apiClient.createBlock(note.ID, 'text', String.fromCharCode(pos++), { text: 'A closing paragraph.' });
    return note.ID as number;
  }

  for (const fallback of [false, true]) {
    test(`heading and to-do fields are as tall as their rendering and move nothing (${fallback ? 'script fallback' : 'field-sizing'})`, async ({ page, apiClient }) => {
      if (fallback) {
        await page.addInitScript(() => {
          const supports = CSS.supports.bind(CSS);
          CSS.supports = ((...args: any[]) => (String(args[0]).includes('field-sizing') ? false : (supports as any)(...args))) as any;
        });
      }
      const noteId = await fixtureA(apiClient);
      await page.goto(`/note?id=${noteId}`);
      await fontsReady(page);

      const measureView = () => page.evaluate(() => {
        const out: any = { cards: [], headings: [], rows: [] };
        for (const card of document.querySelectorAll('.block-card')) {
          out.cards.push(card.getBoundingClientRect().top + window.scrollY);
          const shown = [...card.querySelectorAll('h1,h2,h3,h4,h5,h6')].find((el) => (el as HTMLElement).offsetParent !== null);
          if (shown) out.headings.push(shown.getBoundingClientRect().height);
          for (const li of card.querySelectorAll('ul > li')) out.rows.push(li.getBoundingClientRect().height);
        }
        return out;
      });
      const view = await measureView();

      await enterEdit(page);
      await fontsReady(page);
      expect(await page.evaluate(() => document.documentElement.classList.contains('no-field-sizing'))).toBe(fallback);
      await page.waitForTimeout(200);

      const edit = await page.evaluate(() => {
        const out: any = { cards: [], headings: [], rows: [] };
        for (const card of document.querySelectorAll('.block-card')) {
          out.cards.push(card.getBoundingClientRect().top + window.scrollY);
          const ta = card.querySelector('[data-block-type="heading"] textarea, textarea[aria-label^="Heading"]');
          if (card.getAttribute('data-block-type') === 'heading' && ta) out.headings.push(ta.getBoundingClientRect().height);
          for (const li of card.querySelectorAll('ul > li')) out.rows.push(li.getBoundingClientRect().height);
        }
        return out;
      });

      expect(edit.headings.length).toBe(6);
      view.headings.forEach((h: number, i: number) => expect(Math.abs(edit.headings[i] - h), `heading ${i + 1}: view ${h}, field ${edit.headings[i]}`).toBeLessThanOrEqual(0.5));
      // The wrapping heading really wraps (it is taller than a one-line h2).
      expect(view.headings[1]).toBeGreaterThan(60);
      expect(edit.rows.length).toBe(view.rows.length);
      view.rows.forEach((h: number, i: number) => expect(Math.abs(edit.rows[i] - h), `to-do row ${i + 1}: view ${h}, edit ${edit.rows[i]}`).toBeLessThanOrEqual(0.5));
      expect(view.rows[1]).toBeGreaterThan(30);
      // No block moves by more than 4px.
      view.cards.forEach((top: number, i: number) => expect(Math.abs(edit.cards[i] - top), `block ${i + 1} moved`).toBeLessThanOrEqual(4));

      if (fallback) {
        // A long heading still grows when more is typed in the fallback.
        const field = card(page, 1).locator('textarea');
        const before = (await field.boundingBox())!.height;
        await field.fill('x '.repeat(200));
        await expect.poll(async () => (await field.boundingBox())!.height).toBeGreaterThan(before * 2);
      }
    });
  }

  test('the focus ring is a 2px amber outline clear of the text with 3:1 contrast, on a heading and a to-do', async ({ page, apiClient }) => {
    const noteId = await fixtureA(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    for (const [field, boxN] of [[card(page, 1).locator('textarea'), 1], [card(page, 7).locator('textarea').first(), 7]] as const) {
      await field.focus();
      const { ring, bg, width, style, offset } = await field.evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          ring: cs.outlineColor,
          width: cs.outlineWidth,
          style: cs.outlineStyle,
          offset: cs.outlineOffset,
          bg: getComputedStyle(el.closest('.block-card')!).backgroundColor,
        };
      });
      expect(style, `block ${boxN}`).toBe('solid');
      expect(width, `block ${boxN}`).toBe('2px');
      expect(offset, `block ${boxN}`).toBe('2px');
      const ratio = contrast(rgbOf(ring), rgbOf(bg));
      expect(ratio, `ring ${ring} on ${bg}`).toBeGreaterThanOrEqual(3);
    }
  });

  test('a heading in edit mode is a role=heading wrapper around its textarea; an empty one exposes none', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Heading roles ${Date.now()}` });
    noteIds.push(note.ID);
    await apiClient.createBlock(note.ID, 'heading', 'a', { text: 'Section', level: 2 });
    await apiClient.createBlock(note.ID, 'heading', 'b', { text: '', level: 3 });
    await page.goto(`/note?id=${note.ID}`);
    await enterEdit(page);

    const section = page.getByRole('heading', { level: 2, name: 'Section' });
    await expect(section).toHaveCount(1);
    expect(await section.evaluate((el) => el.tagName)).toBe('DIV');
    await expect(section.locator('textarea')).toHaveAccessibleName('Heading, level 2');
    // The empty heading exposes nothing, until text is typed.
    await expect(card(page, 2).getByRole('heading')).toHaveCount(0);
    await card(page, 2).locator('textarea').fill('Subsection');
    await expect(page.getByRole('heading', { level: 3, name: 'Subsection' })).toHaveCount(1);
    // Edit mode is a list of blocks.
    await expect(page.getByRole('list', { name: 'Blocks' })).toBeVisible();
    await expect(page.getByRole('list', { name: 'Blocks' }).getByRole('listitem')).toHaveCount(2);
  });

  test('the block menu sets the heading level; the field keeps the new level classes', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Heading level ${Date.now()}` });
    noteIds.push(note.ID);
    await apiClient.createBlock(note.ID, 'heading', 'a', { text: 'Section', level: 2 });
    await page.goto(`/note?id=${note.ID}`);
    await enterEdit(page);

    const field = card(page, 1).locator('textarea');
    const h2 = (await field.boundingBox())!.height;
    await card(page, 1).hover();
    await handle(page, 1).click();
    const menu = card(page, 1).getByRole('menu');
    await expect(menu.getByRole('menuitemradio', { name: /^H2/ })).toHaveAttribute('aria-checked', 'true');
    await menu.getByRole('menuitemradio', { name: /^H1/ }).click();
    await expect(handle(page, 1)).toBeFocused();
    await expect(field).toHaveAccessibleName('Heading, level 1');
    expect((await field.boundingBox())!.height).toBeGreaterThan(h2);
    await expect.poll(async () => (await apiClient.getBlocks(note.ID))[0].content.level).toBe(1);
    await expect(page.getByRole('heading', { level: 1, name: 'Section' })).toHaveCount(1);
  });

  test('a heading turns pasted newlines into spaces and never holds a newline', async ({ page, apiClient }) => {
    const noteId = await fixtureA(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const heading = card(page, 1).locator('textarea');
    await heading.focus();
    await heading.evaluate((el: HTMLTextAreaElement) => {
      el.setSelectionRange(el.value.length, el.value.length);
      const data = new DataTransfer();
      data.setData('text/plain', ' one\ntwo');
      el.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
    });
    await expect(heading).toHaveValue('Level one one two');
    // Enter keeps the text whole (it adds a block below; note-editing-keys-*.spec.ts covers that).
    await expect(heading).not.toHaveValue(/\n/);
  });

  test('the first move after the page loads keeps the sheet on screen and the page where it was', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Move keeps scroll ${Date.now()}` });
    noteIds.push(note.ID);
    for (let i = 0; i < 30; i++) {
      await apiClient.createBlock(note.ID, 'heading', `a${String(i).padStart(2, '0')}`, { text: `Heading ${i}`, level: 2 });
    }
    await page.goto(`/note?id=${note.ID}`);
    await enterEdit(page);
    const field = page.getByRole('textbox', { name: 'Heading, level 2' }).nth(20);
    await field.scrollIntoViewIfNeeded();
    await field.focus();
    const before = await page.evaluate(() => {
      const sheet = document.querySelector('.note-sheet') as HTMLElement;
      (window as any).__sheetHidden = false;
      new MutationObserver(() => {
        if (getComputedStyle(sheet).display === 'none') (window as any).__sheetHidden = true;
      }).observe(sheet, { attributes: true, attributeFilter: ['style'] });
      return window.scrollY;
    });
    expect(before).toBeGreaterThan(300);
    await page.keyboard.press('Alt+ArrowDown');
    await expect.poll(async () => (await serverOrder(apiClient, note.ID))[21]).toBe('Heading 20');
    await expect(page.locator('.block-card').nth(21).locator('textarea')).toBeFocused();
    expect(await page.evaluate(() => (window as any).__sheetHidden)).toBe(false);
    expect(Math.abs((await page.evaluate(() => window.scrollY)) - before)).toBeLessThan(120);
  });

  test('Alt+Arrow moves the block from a heading or a to-do field and the field keeps focus and caret', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Alt moves ${Date.now()}` });
    noteIds.push(note.ID);
    await apiClient.createBlock(note.ID, 'heading', 'a', { text: 'Alpha', level: 2 });
    await apiClient.createBlock(note.ID, 'heading', 'b', { text: 'Bravo', level: 2 });
    await apiClient.createBlock(note.ID, 'heading', 'c', { text: 'Charlie', level: 2 });
    await apiClient.createBlock(note.ID, 'todos', 'd', { items: [{ id: 't1', label: 'Delta' }] });
    await page.goto(`/note?id=${note.ID}`);
    await enterEdit(page);

    const alpha = page.getByRole('textbox', { name: 'Heading, level 2' }).first();
    await alpha.focus();
    await alpha.evaluate((el: HTMLTextAreaElement) => el.setSelectionRange(2, 2));
    // Three presses without waiting: the block moves three places.
    await page.keyboard.press('Alt+ArrowDown');
    await page.keyboard.press('Alt+ArrowDown');
    await page.keyboard.press('Alt+ArrowDown');
    await expect.poll(() => serverOrder(apiClient, note.ID)).toEqual(['Bravo', 'Charlie', 'todos', 'Alpha']);
    await expect(page.locator('.block-card').nth(3).locator('textarea')).toBeFocused();
    expect(await page.locator('.block-card').nth(3).locator('textarea').evaluate((el: HTMLTextAreaElement) => [el.selectionStart, el.selectionEnd])).toEqual([2, 2]);
    // Typing continues at the caret.
    await page.keyboard.type('Z');
    await expect(page.locator('.block-card').nth(3).locator('textarea')).toHaveValue('AlZpha');
    // And back up from the to-do's field, announced.
    await page.keyboard.press('Alt+ArrowUp');
    await expect.poll(() => serverOrder(apiClient, note.ID)).toEqual(['Bravo', 'Charlie', 'AlZpha', 'todos']);
    await expect(page.locator('.block-editor > [aria-live="polite"].sr-only')).toHaveText('Moved to position 3 of 4');

    // From the handle, with focus returning to the moved block's handle.
    await handle(page, 1).focus();
    await page.keyboard.press('Alt+ArrowDown');
    await expect.poll(() => serverOrder(apiClient, note.ID)).toEqual(['Charlie', 'Bravo', 'AlZpha', 'todos']);
    await expect(handle(page, 2)).toBeFocused();

    // The menu items advertise the chord.
    await page.keyboard.press('Enter');
    await expect(card(page, 2).getByRole('menuitem', { name: /^Move up/ })).toHaveAttribute('aria-keyshortcuts', 'Alt+ArrowUp');
    await expect(card(page, 2).getByRole('menuitem', { name: /^Move down/ })).toHaveAttribute('aria-keyshortcuts', 'Alt+ArrowDown');
  });

  test('Alt+Shift+Arrow is left to the browser in a heading field', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Alt shift ${Date.now()}` });
    noteIds.push(note.ID);
    await apiClient.createBlock(note.ID, 'heading', 'a', { text: 'Alpha', level: 2 });
    await apiClient.createBlock(note.ID, 'heading', 'b', { text: 'Bravo', level: 2 });
    await page.goto(`/note?id=${note.ID}`);
    await enterEdit(page);
    await page.getByRole('textbox', { name: 'Heading, level 2' }).first().focus();
    await page.keyboard.press('Alt+Shift+ArrowDown');
    await page.waitForTimeout(400);
    expect(await serverOrder(apiClient, note.ID)).toEqual(['Alpha', 'Bravo']);
  });

  test('arrow keys cross block edges between a heading, a to-do and a table, and walk wrapped lines first', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Arrow cross ${Date.now()}` });
    noteIds.push(note.ID);
    await apiClient.createBlock(note.ID, 'heading', 'a', { text: 'Top heading', level: 2 });
    await apiClient.createBlock(note.ID, 'todos', 'b', { items: [{ id: 't1', label: 'First' }, { id: 't2', label: LONG_LABEL }, { id: 't3', label: 'Third' }] });
    await apiClient.createBlock(note.ID, 'table', 'c', {
      columns: [{ id: 'c1', label: 'One' }],
      rows: [{ id: 'r1', c1: 'x' }],
    });
    await page.goto(`/note?id=${note.ID}`);
    await enterEdit(page);

    const heading = card(page, 1).locator('textarea');
    const items = card(page, 2).locator('textarea');
    await heading.focus();
    await page.keyboard.press('ArrowDown');
    await expect(items.nth(0)).toBeFocused();
    expect(await items.nth(0).evaluate((el: HTMLTextAreaElement) => el.selectionStart)).toBe(0);
    await page.keyboard.press('ArrowDown');
    await expect(items.nth(1)).toBeFocused();
    // The wrapped label: ArrowDown walks its lines before the next item.
    const lines = Math.round((await items.nth(1).boundingBox())!.height / 24);
    expect(lines).toBeGreaterThanOrEqual(2);
    for (let i = 0; i < lines - 1; i++) {
      await page.keyboard.press('ArrowDown');
      await expect(items.nth(1)).toBeFocused();
    }
    await page.keyboard.press('ArrowDown');
    await expect(items.nth(2)).toBeFocused();
    // Down from the last item reaches the table's Edit button.
    await page.keyboard.press('ArrowDown');
    await expect(card(page, 3).locator('[data-block-edit-pill]')).toBeFocused();

    // And back up: the pill is not a field, so go to the last item with ArrowUp from it by focusing it.
    await items.nth(2).focus();
    await page.keyboard.press('ArrowUp');
    await expect(items.nth(1)).toBeFocused();
    for (let i = 0; i < lines - 1; i++) {
      await page.keyboard.press('ArrowUp');
      await expect(items.nth(1)).toBeFocused();
    }
    await page.keyboard.press('ArrowUp');
    await expect(items.nth(0)).toBeFocused();
    await page.keyboard.press('ArrowUp');
    await expect(heading).toBeFocused();
    expect(await heading.evaluate((el: HTMLTextAreaElement) => el.selectionStart)).toBe('Top heading'.length);
  });

  test('axe passes on edit mode: empty-heading, aria-allowed-role, list rules', async ({ page, apiClient }) => {
    const noteId = await fixtureA(apiClient);
    await apiClient.createBlock(noteId, 'heading', 'z', { text: '', level: 2 });
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const results = await new AxeBuilder({ page })
      .include('.block-editor')
      .withRules(['empty-heading', 'aria-allowed-role', 'list', 'listitem', 'aria-required-children', 'aria-required-parent', 'label', 'aria-valid-attr-value', 'aria-allowed-attr'])
      .analyze();
    expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target).join(' | ')}`)).toEqual([]);
  });
});
