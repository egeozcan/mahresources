/**
 * Note editing UX, milestone 1b: the gutter handle and the block menu
 * (docs/plans/2026-12-17-note-editing-ux.md, section 3 and the keyboard parts of
 * sections 1 and 5).
 */
import type { Locator, Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';
import { checkComponentAccessibility, formatViolations } from '../../helpers/accessibility/axe-helper';
import { acceptConfirm, dismissConfirm } from '../../helpers/confirm-dialog';
import { blockAction } from '../../helpers/block-actions';

const LIVE = '.block-editor > [aria-live="polite"].sr-only';

const card = (page: Page, n: number) => page.locator('.block-card').nth(n - 1);
const handle = (page: Page, n: number) => card(page, n).locator('[data-block-control="menu"]');
const menu = (page: Page, n: number) => card(page, n).getByRole('menu');
const item = (page: Page, n: number, name: string | RegExp) => menu(page, n).getByRole('menuitem', { name });

async function enterEdit(page: Page) {
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
}

async function orderOnServer(apiClient: any, noteId: number): Promise<string[]> {
  const blocks = await apiClient.getBlocks(noteId);
  return blocks
    .sort((a: any, b: any) => (a.position < b.position ? -1 : 1))
    .map((b: any) => b.type);
}

test.describe('Block handle and menu (milestone 1b)', () => {
  const noteIds: number[] = [];

  test.beforeEach(async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
  });

  /** A note with todos, heading, text and divider blocks, in that order. */
  async function makeNote(apiClient: any) {
    const note = await apiClient.createNote({ name: `Handle note ${Date.now()}-${noteIds.length}` });
    noteIds.push(note.ID);
    await apiClient.createBlock(note.ID, 'todos', 'a', { items: [{ id: 'x1', label: 'Buy milk' }, { id: 'x2', label: 'Buy eggs' }] });
    await apiClient.createBlock(note.ID, 'heading', 'b', { text: 'A heading', level: 2 });
    await apiClient.createBlock(note.ID, 'text', 'c', { text: 'Some text.' });
    await apiClient.createBlock(note.ID, 'divider', 'd', {});
    return note.ID as number;
  }

  test('keyboard path: Shift+Tab from a block reaches its handle, Enter opens the menu, Move down moves it', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    // Entry focus is on the first block's handle; Tab goes into its content (a to-do row's checkbox, then its label).
    await expect(handle(page, 1)).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(card(page, 1).getByRole('checkbox').first()).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(page.getByRole('textbox', { name: 'To-do item 1' })).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    await page.keyboard.press('Shift+Tab');
    await expect(handle(page, 1)).toBeFocused();

    await page.keyboard.press('Enter');
    await expect(handle(page, 1)).toHaveAttribute('aria-expanded', 'true');
    await expect(item(page, 1, /^Move up/)).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await expect(item(page, 1, /^Move down/)).toBeFocused();
    await page.keyboard.press('Enter');

    await expect.poll(() => orderOnServer(apiClient, noteId)).toEqual(['heading', 'todos', 'text', 'divider']);
    // The block moved to position 2; the menu stays open and focus stays on the item.
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'todos');
    await expect(item(page, 2, /^Move down/)).toBeFocused();
    await expect(page.locator(LIVE)).toHaveText('Moved to position 2 of 4');
    // Enter repeats the move.
    await page.keyboard.press('Enter');
    await expect.poll(() => orderOnServer(apiClient, noteId)).toEqual(['heading', 'text', 'todos', 'divider']);

    // Escape closes the menu and focus returns to the moved block's handle.
    await expect(item(page, 3, /^Move down/)).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(menu(page, 3)).toBeHidden();
    await expect(handle(page, 3)).toBeFocused();
    await expect(handle(page, 3)).toHaveAttribute('aria-expanded', 'false');
  });

  test('the handle is an APG menu button and the menu follows the menu keys', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    const h = handle(page, 1);
    await expect(h).toHaveAttribute('aria-haspopup', 'menu');
    await expect(h).toHaveAttribute('aria-expanded', 'false');
    await expect(h).toHaveAccessibleName(/^Actions for block 1, \S/);
    const handleName = await h.getAttribute('aria-label');

    // ArrowDown opens on the first item, Escape closes back to the handle.
    await page.keyboard.press('ArrowDown');
    await expect(h).toHaveAttribute('aria-expanded', 'true');
    await expect(item(page, 1, /^Move up/)).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(h).toBeFocused();
    await expect(menu(page, 1)).toBeHidden();

    // ArrowUp opens on the last item.
    await page.keyboard.press('ArrowUp');
    await expect(item(page, 1, /^Delete block/)).toBeFocused();
    // The menu's items: arrows wrap, Home and End jump.
    await page.keyboard.press('ArrowDown');
    await expect(item(page, 1, /^Move up/)).toBeFocused();
    await page.keyboard.press('ArrowUp');
    await expect(item(page, 1, /^Delete block/)).toBeFocused();
    await page.keyboard.press('Home');
    await expect(item(page, 1, /^Move up/)).toBeFocused();
    await page.keyboard.press('End');
    await expect(item(page, 1, /^Delete block/)).toBeFocused();
    await page.keyboard.press('Escape');

    // Space opens too.
    await page.keyboard.press('Space');
    await expect(item(page, 1, /^Move up/)).toBeFocused();
    await page.keyboard.press('Escape');

    // The menu's only children are menu items and a separator, named by the block.
    await page.keyboard.press('Enter');
    await expect(menu(page, 1)).toHaveAccessibleName(handleName!);
    const roles = await menu(page, 1).evaluate((m) => [...m.children].filter((c) => c.tagName !== 'TEMPLATE').map((c) => c.getAttribute('role')));
    expect(roles).toEqual(['menuitem', 'menuitem', 'menuitem', 'menuitem', 'menuitem', 'separator', 'menuitem']);
    for (const name of [/^Move up, block 1$/, /^Move down, block 1$/, /^Edit block 1$/, /^Delete block 1$/]) {
      await expect(item(page, 1, name)).toBeVisible();
    }
    // Each item's accessible name begins with its visible text (WCAG 2.5.3).
    await expect(menu(page, 1).locator('[role="menuitem"]')).toHaveText([/^Move up/, /^Move down/, /^Insert above…/, /^Insert below…/, 'Edit block', 'Delete block']);

    // Tab closes the menu and moves on from the handle, into the block.
    await page.keyboard.press('Tab');
    await expect(menu(page, 1)).toBeHidden();
    await expect(card(page, 1).getByRole('checkbox').first()).toBeFocused();

    // A click outside closes it.
    await card(page, 2).hover();
    await handle(page, 2).click();
    await expect(menu(page, 2)).toBeVisible();
    await page.getByRole('heading', { level: 1 }).first().click();
    await expect(menu(page, 2)).toBeHidden();
    // Clicking the handle again toggles.
    await card(page, 2).hover();
    await handle(page, 2).click();
    await expect(menu(page, 2)).toBeVisible();
    await handle(page, 2).click();
    await expect(menu(page, 2)).toBeHidden();
  });

  test('Move up on the first block and Move down on the last are aria-disabled, focusable and do nothing', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    await page.keyboard.press('ArrowDown');
    const up = item(page, 1, /^Move up/);
    await expect(up).toHaveAttribute('aria-disabled', 'true');
    await expect(up).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(up).toBeFocused();
    await expect(item(page, 1, /^Move down/)).not.toHaveAttribute('aria-disabled', 'true');
    expect(await orderOnServer(apiClient, noteId)).toEqual(['todos', 'heading', 'text', 'divider']);

    await page.keyboard.press('Escape');
    await handle(page, 4).focus();
    await page.keyboard.press('ArrowDown');
    await expect(item(page, 4, /^Move up/)).toBeFocused();
    await page.keyboard.press('ArrowDown');
    const down = item(page, 4, /^Move down/);
    await expect(down).toBeFocused();
    await expect(down).toHaveAttribute('aria-disabled', 'true');
    await page.keyboard.press('Space');
    await expect(down).toBeFocused();
    expect(await orderOnServer(apiClient, noteId)).toEqual(['todos', 'heading', 'text', 'divider']);
  });

  test('a handle is clip-hidden at rest yet in the accessibility tree, and drawn in full when focused', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await page.mouse.move(0, 0);

    // Block 3 is not active: its handle is 1px and clipped, but named and attached.
    const h3 = handle(page, 3);
    await expect(h3).toBeAttached();
    const rest = await h3.boundingBox();
    expect(rest!.width).toBeLessThanOrEqual(1);
    expect(rest!.height).toBeLessThanOrEqual(1);
    expect(await h3.evaluate((el) => getComputedStyle(el).clipPath)).toBe('inset(50%)');
    await expect(page.getByRole('button', { name: /^Actions for block 3, / })).toHaveCount(1);
    await expect(h3).toHaveAttribute('tabindex', '-1');

    // Focusing it makes its block active and draws it: a 24px box.
    await h3.focus();
    const drawn = await h3.boundingBox();
    expect(drawn!.width).toBe(24);
    expect(drawn!.height).toBe(24);
    await expect(card(page, 3)).toHaveClass(/is-active/);
    // The anchor block's handle is no longer drawn.
    expect((await handle(page, 1).boundingBox())!.width).toBeLessThanOrEqual(1);

    // Hovering a block draws its handle (without focusing it).
    await page.mouse.move(0, 0);
    await card(page, 2).hover();
    await expect.poll(async () => (await handle(page, 2).boundingBox())!.width).toBe(24);
  });

  test('Always show block handles draws every handle in full', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await page.getByTestId('note-handles-toggle').click();
    for (const n of [1, 2, 3, 4]) {
      await expect.poll(async () => (await handle(page, n).boundingBox())!.width).toBe(24);
    }
    await page.getByTestId('note-handles-toggle').click();
  });

  test('entering edit mode focuses the anchor block\'s handle without scrolling, and marks it data-block-anchor', async ({ page, apiClient }) => {
    const longNote = await apiClient.createNote({ name: `Handle long ${Date.now()}` });
    noteIds.push(longNote.ID);
    for (let i = 0; i < 30; i++) {
      await apiClient.createBlock(longNote.ID, 'text', String.fromCharCode(97 + Math.floor(i / 26)) + String.fromCharCode(97 + (i % 26)), {
        text: `Block ${i + 1}\n\nA second paragraph so each block is a little taller.`,
      });
    }
    await page.goto(`/note?id=${longNote.ID}`);
    await page.evaluate(() => document.fonts.ready.then(() => undefined));

    // At the top of the page the anchor is the first block.
    await enterEdit(page);
    await expect(handle(page, 1)).toBeFocused();
    await expect(page.locator('[data-block-anchor]')).toHaveCount(1);
    await expect(card(page, 1)).toHaveAttribute('data-block-anchor', 'true');
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.locator('[data-block-anchor]')).toHaveCount(0);

    // Scrolled down: the first block whose top is at or below the viewport top.
    await page.evaluate(() => window.scrollTo(0, 1500));
    const expected = await page.evaluate(() => {
      const cards = [...document.querySelectorAll('.block-card')];
      return cards.findIndex((c) => c.getBoundingClientRect().top >= 0);
    });
    expect(expected).toBeGreaterThan(5);
    const scrollBefore = await page.evaluate(() => window.scrollY);
    await page.getByRole('button', { name: 'Edit Blocks' }).evaluate((el: HTMLElement) => el.click());
    await expect(page.getByRole('button', { name: 'Done' })).toBeAttached();
    await expect(handle(page, expected + 1)).toBeFocused();
    await expect(card(page, expected + 1)).toHaveAttribute('data-block-anchor', 'true');
    await expect(page.locator('[data-block-anchor]')).toHaveCount(1);
    expect(await page.evaluate(() => window.scrollY)).toBe(scrollBefore);
  });

  test('a note with no blocks sends entry focus to the Add Block button', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Handle empty ${Date.now()}` });
    noteIds.push(note.ID);
    await page.goto(`/note?id=${note.ID}`);
    await enterEdit(page);
    await expect(page.getByTestId('add-block-trigger')).toBeFocused();
  });

  test('exactly one handle is the tab stop, it follows focus and clicks, and a divider keeps its own', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const tabbable = () => page.locator('[data-block-control="menu"]').evaluateAll((hs) =>
      hs.map((h, i) => (h.getAttribute('tabindex') === '0' ? i + 1 : 0)).filter(Boolean));

    // Block 1 owns it; the divider (block 4) has no content, so its handle is always a stop.
    expect(await tabbable()).toEqual([1, 4]);

    // Focus entering a block's content makes that block's handle the stop, and Shift+Tab reaches it.
    await card(page, 2).locator('[data-block-input]').focus();
    expect(await tabbable()).toEqual([2, 4]);
    // A heading's level control sits between its handle and its field.
    await page.keyboard.press('Shift+Tab');
    await expect(card(page, 2).getByRole('radio', { name: /^H2/ })).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    await expect(handle(page, 2)).toBeFocused();

    // A click on empty space inside a card does too (here, the block body's padding at its right edge).
    await expect(card(page, 3).locator('.cm-content')).toBeVisible();
    await card(page, 3).locator('.cm-content').focus();
    expect(await tabbable()).toEqual([3, 4]);
    const area = card(page, 1).locator('.block-body');
    const box = (await area.boundingBox())!;
    await page.mouse.click(box.x + box.width - 2, box.y + box.height / 2);
    expect(await tabbable()).toEqual([1, 4]);
    await page.keyboard.press('Shift+Tab');
    await expect(handle(page, 1)).toBeFocused();

    // The divider's handle is a Tab stop of its own: Tab from the text block's editor reaches it.
    await expect(card(page, 3).locator('.cm-content')).toBeVisible();
    await card(page, 3).locator('.cm-content').focus();
    await page.keyboard.press('Tab');
    await expect(handle(page, 4)).toBeFocused();
  });

  test('Escape in a heading, a to-do item or a text editor goes to that block\'s handle', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    await card(page, 1).locator('[data-block-input]').first().focus();
    await page.keyboard.press('Escape');
    await expect(handle(page, 1)).toBeFocused();

    await card(page, 2).locator('[data-block-input]').focus();
    await page.keyboard.press('Escape');
    await expect(handle(page, 2)).toBeFocused();

    await expect(card(page, 3).locator('.cm-content')).toBeVisible();

    await card(page, 3).locator('.cm-content').focus();
    await page.keyboard.press('Escape');
    await expect(handle(page, 3)).toBeFocused();
  });

  test('Delete asks first, and focus goes to the handle of the block that took its place', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    // Cancel: focus is back on the handle, the block is still there.
    await blockAction(page, card(page, 2), 'delete');
    await dismissConfirm(page);
    await expect(handle(page, 2)).toBeFocused();
    await expect(page.locator('.block-card')).toHaveCount(4);

    // Confirm: the text block (now block 2) has the heading's slot.
    await blockAction(page, card(page, 2), 'delete');
    await acceptConfirm(page);
    await expect(page.locator('.block-card')).toHaveCount(3);
    await expect(handle(page, 2)).toBeFocused();
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'text');
    await expect(page.locator(LIVE)).toHaveText('Heading block deleted');

    // Deleting the last block moves focus to the previous block's handle.
    await blockAction(page, card(page, 3), 'delete');
    await acceptConfirm(page);
    await expect(page.locator('.block-card')).toHaveCount(2);
    await expect(handle(page, 2)).toBeFocused();
  });

  test('a menu move keeps the menu open: three Move downs in one opening move the block three places', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await apiClient.createBlock(noteId, 'text', 'e', { text: 'Tail one' });
    await apiClient.createBlock(noteId, 'text', 'f', { text: 'Tail two' });
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);

    await card(page, 1).hover();
    await handle(page, 1).click();
    const down = item(page, 1, /^Move down/);
    await down.click();
    await expect(card(page, 2)).toHaveAttribute('data-block-type', 'todos');
    await expect(item(page, 2, /^Move down/)).toBeFocused();
    await item(page, 2, /^Move down/).click();
    await expect(card(page, 3)).toHaveAttribute('data-block-type', 'todos');
    await item(page, 3, /^Move down/).click();
    await expect(card(page, 4)).toHaveAttribute('data-block-type', 'todos');
    await expect(menu(page, 4)).toBeVisible();
    expect(await orderOnServer(apiClient, noteId)).toEqual(['heading', 'text', 'divider', 'todos', 'text', 'text']);
  });

  test('Edit block focuses the block\'s content (placeholder until blockEditing lands)', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await blockAction(page, card(page, 2), 'edit');
    await expect(card(page, 2).locator('[data-block-input]')).toBeFocused();
    await expect(menu(page, 2)).toBeHidden();
  });

  test('axe passes on a note in edit mode at rest and with a handle focused', async ({ page, apiClient }) => {
    const noteId = await makeNote(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await page.mouse.move(0, 0);

    const rules = ['target-size', 'aria-hidden-focus', 'nested-interactive'];
    const run = async (label: string) => {
      const violations = await checkComponentAccessibility(page, '.block-editor');
      expect(violations, `${label}\n${formatViolations(violations)}`).toEqual([]);
    };
    expect(rules.length).toBe(3);
    await run('at rest (anchor handle focused, others clip-hidden)');
    await handle(page, 3).focus();
    await run('handle 3 focused');
    await page.keyboard.press('Enter');
    await expect(menu(page, 3)).toBeVisible();
    await run('menu open');
  });
});

test.describe('Block handle on a touch screen (milestone 1b)', () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });

  test('a tap shows the block\'s handle, tapping the handle opens the menu and Move down moves the block', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Handle touch ${Date.now()}` });
    try {
      await apiClient.createBlock(note.ID, 'text', 'a', { text: 'Alpha' });
      await apiClient.createBlock(note.ID, 'text', 'b', { text: 'Bravo' });
      await apiClient.createBlock(note.ID, 'text', 'c', { text: 'Charlie' });
      await page.goto(`/note?id=${note.ID}`);
      await page.getByRole('button', { name: 'Edit Blocks' }).tap();
      await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();

      const h = (n: number): Locator => handle(page, n);
      // The anchor (block 1) shows its handle; block 2's is clip-hidden until a tap.
      expect((await h(2).boundingBox())!.width).toBeLessThanOrEqual(1);
      await card(page, 2).locator('.block-body').tap();
      await expect.poll(async () => (await h(2).boundingBox())!.width).toBe(24);

      await h(2).tap();
      await expect(menu(page, 2)).toBeVisible();
      await item(page, 2, /^Move down/).tap();
      await expect(card(page, 3)).toContainText('Bravo');
    } finally {
      await apiClient.deleteNote(note.ID);
    }
  });
});

test.describe('Gutter stack: handle, status area and level chip (milestone 1b)', () => {
  type Box = { x: number; y: number; w: number; h: number };
  const overlaps = (a: Box, b: Box) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;

  for (const width of [390, 1280]) {
    test(`with Always show block handles on, a one-line h6, a one-line to-do and a divider keep the gutter's boxes apart and inside their card at ${width}px`, async ({ page, apiClient }) => {
      await page.setViewportSize({ width, height: 900 });
      const note = await apiClient.createNote({ name: `Gutter stack ${width} ${Date.now()}` });
      // The setting is stored per account, so set it from where it is now.
      const setHandles = async (on: boolean) => {
        const wide = width >= 640;
        if (!wide) await page.getByRole('button', { name: 'More' }).click();
        const toggle = wide ? page.getByTestId('note-handles-toggle') : page.getByRole('menuitemcheckbox', { name: 'Always show block handles' });
        const state = await toggle.getAttribute(wide ? 'aria-pressed' : 'aria-checked');
        if ((state === 'true') !== on) await toggle.click();
        if (!wide) await page.keyboard.press('Escape');
      };
      try {
        // Each short block is followed by a block of another kind, so a chip that reaches past its card meets the next handle.
        await apiClient.createBlock(note.ID, 'heading', 'a', { text: 'Six', level: 6 });
        await apiClient.createBlock(note.ID, 'todos', 'b', { items: [{ id: 'x1', label: 'One' }] });
        await apiClient.createBlock(note.ID, 'divider', 'c', {});
        await apiClient.createBlock(note.ID, 'heading', 'd', { text: 'Six again', level: 6 });
        await apiClient.createBlock(note.ID, 'text', 'e', { text: 'Closing line.' });
        await page.goto(`/note?id=${note.ID}`);
        await page.evaluate(() => document.fonts.ready.then(() => undefined));
        await enterEdit(page);
        await setHandles(true);
        await expect(page.locator('.block-editor')).toHaveClass(/show-handles/);

        const boxesOf = async (n: number) => card(page, n).evaluate((el) => {
          const rect = (e: Element | null) => {
            if (!e) return null;
            const r = e.getBoundingClientRect();
            if (!(r.width > 1 && r.height > 1) || getComputedStyle(e).display === 'none') return null;
            return { x: r.left, y: r.top, w: r.width, h: r.height };
          };
          return {
            card: rect(el),
            handle: rect(el.querySelector('[data-block-control="menu"]')),
            chip: rect(el.querySelector('[data-block-level-chip]')),
            status: rect(el.querySelector('[data-block-status]')),
          };
        });

        for (const n of [1, 2, 3, 4]) {
          // Work on the block, so a heading shows its chip.
          if (n === 1 || n === 4) await card(page, n).locator('textarea[data-block-input]').focus();
          else await handle(page, n).focus();
          await expect(card(page, n)).toHaveClass(/is-active/);
          if ((n === 1 || n === 4) && width >= 640) await expect(card(page, n).locator('[data-block-level-chip]')).toBeVisible();
          const mine = await boxesOf(n);
          const next = await boxesOf(n + 1);
          expect(mine.card, `card ${n}`).not.toBeNull();
          expect(mine.handle, `handle ${n}`).not.toBeNull();
          const parts = (['handle', 'status', 'chip'] as const).filter((k) => mine[k]).map((k) => [k, mine[k]!] as const);
          for (const [k, box] of parts) {
            expect(box.y, `${k} of block ${n} starts inside its card`).toBeGreaterThanOrEqual(mine.card!.y - 0.5);
            expect(box.y + box.h, `${k} of block ${n} ends inside its card`).toBeLessThanOrEqual(mine.card!.y + mine.card!.h + 0.5);
            // Nor does it reach the next block's handle.
            if (next.handle) expect(overlaps(box, next.handle), `${k} of block ${n} overlaps block ${n + 1}'s handle`).toBe(false);
          }
          for (let i = 0; i < parts.length; i++) {
            for (let j = i + 1; j < parts.length; j++) expect(overlaps(parts[i][1], parts[j][1]), `${parts[i][0]} and ${parts[j][0]} of block ${n} overlap`).toBe(false);
          }
          if ((n === 1 || n === 4) && width >= 640) expect(mine.chip, `chip of heading ${n}`).not.toBeNull();
        }
      } finally {
        await setHandles(false).catch(() => undefined);
        await apiClient.deleteNote(note.ID);
      }
    });
  }
});
