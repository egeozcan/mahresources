/**
 * Note editing UX, milestone 2c: the block toolbar
 * (docs/plans/2026-12-17-note-editing-ux.md, section 1 "The block toolbar").
 *
 * The current text block's formatting buttons, or the current heading's level
 * radiogroup, float in the gap above the block and dock into the sticky mode bar
 * while the block's top edge is scrolled under it. Alt+F10 reaches the toolbar from
 * the editor or heading field wherever it is drawn, and Escape comes back.
 */
import type { Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';
import { test, expect } from '../../fixtures/base.fixture';
import { openBlockMenu } from '../../helpers/block-actions';

const card = (page: Page, n: number) => page.locator('.block-card').nth(n - 1);
const handle = (page: Page, n: number) => card(page, n).locator('[data-block-control="menu"]');
const editorOf = (page: Page, n: number) => card(page, n).locator('.cm-content');
const headingField = (page: Page, n: number) => card(page, n).locator('textarea[data-block-input]');
const floating = (page: Page, n: number) => card(page, n).locator('[data-block-context-toolbar]');
const docked = (page: Page) => page.locator('[data-note-bar-toolbar] [data-note-context-toolbar]');
const mod = process.platform === 'darwin' ? 'Meta' : 'Control';

async function enterEdit(page: Page) {
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
  await page.mouse.move(0, 0);
}

async function boxes(page: Page) {
  return page.evaluate(() => [...document.querySelectorAll('.block-card')].map((c) => {
    const r = c.getBoundingClientRect();
    return [r.left, r.top + window.scrollY, r.width, r.height];
  }));
}

/** Click into the tall block's editor near its top: scroll it in first, so its editor is created. */
async function focusTall(page: Page, x = 40) {
  await page.evaluate(() => {
    const el = document.querySelectorAll('.block-card')[4] as HTMLElement;
    window.scrollTo(0, window.scrollY + el.getBoundingClientRect().top - 300);
  });
  await page.mouse.move(0, 0);
  // A block taller as source than as rendering keeps its rendering until it is clicked.
  await card(page, 5).locator('[data-text-block-rendered]').click({ position: { x, y: 20 } });
  await expect(editorOf(page, 5)).toBeFocused();
  await expect(floating(page, 5)).toBeVisible();
  // Activating the block holds its top where it was for a moment; scroll after that.
  await page.waitForTimeout(400);
}

async function serverOrder(apiClient: any, noteId: number): Promise<string[]> {
  const blocks = await apiClient.getBlocks(noteId);
  return blocks.sort((a: any, b: any) => (a.position < b.position ? -1 : 1)).map((b: any) => b.content?.text ?? b.type);
}

test.describe('The block toolbar (milestone 2c)', () => {
  test.beforeEach(async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
  });

  const noteIds: number[] = [];
  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
  });

  /** A heading, two text blocks, a to-do list, then optionally a tall text block. */
  async function fixture(apiClient: any, opts: { tall?: boolean } = {}) {
    const note = await apiClient.createNote({ name: `Toolbar note ${Date.now()}-${noteIds.length}` });
    noteIds.push(note.ID);
    await apiClient.createBlock(note.ID, 'heading', 'a', { text: 'Section', level: 2 });
    await apiClient.createBlock(note.ID, 'text', 'b', { text: 'first word' });
    await apiClient.createBlock(note.ID, 'text', 'c', { text: 'second text' });
    await apiClient.createBlock(note.ID, 'todos', 'd', { items: [{ id: 't1', label: 'Buy milk' }] });
    if (opts.tall) {
      const lines = Array.from({ length: 40 }, (_, i) => `Line ${i + 1} of a tall text block`).join('\n\n');
      await apiClient.createBlock(note.ID, 'text', 'e', { text: lines });
      await apiClient.createBlock(note.ID, 'text', 'f', { text: 'closing' });
    }
    return note.ID as number;
  }

  async function open(page: Page, noteId: number) {
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
  }

  test('shows only on the current text or heading block, floats in the gap and moves no block', async ({ page, apiClient }) => {
    await open(page, await fixture(apiClient));
    await expect(page.locator('[data-note-context-toolbar]')).toHaveCount(0);
    const before = await boxes(page);

    await editorOf(page, 3).click();
    const toolbar = card(page, 3).getByRole('toolbar', { name: 'Text formatting, block 3' });
    await expect(toolbar).toBeVisible();
    await expect(page.locator('[data-note-context-toolbar]')).toHaveCount(1);
    const tb = (await floating(page, 3).boundingBox())!;
    const cb = (await card(page, 3).boundingBox())!;
    expect(Math.abs(tb.y + tb.height - cb.y)).toBeLessThanOrEqual(1);
    expect(Math.abs(tb.x + tb.width - (cb.x + cb.width))).toBeLessThanOrEqual(1);
    expect(tb.height).toBeGreaterThanOrEqual(24);
    expect(tb.height).toBeLessThanOrEqual(25);
    expect(await toolbar.getByRole('button').count()).toBe(7);
    for (const button of await toolbar.getByRole('button').all()) {
      const box = (await button.boundingBox())!;
      expect(box.height).toBeGreaterThanOrEqual(23.5);
      expect(box.width).toBeGreaterThanOrEqual(23.5);
    }
    expect(await toolbar.locator('button[disabled]').count()).toBe(0);
    expect(await boxes(page)).toEqual(before);

    // A heading carries its level radiogroup instead, and a to-do list nothing.
    await headingField(page, 1).click();
    await expect(card(page, 1).getByRole('radiogroup', { name: 'Heading level, block 1' })).toBeVisible();
    await expect(page.locator('[data-note-context-toolbar]')).toHaveCount(1);
    await expect(card(page, 3).getByRole('toolbar')).toHaveCount(0);
    expect(await boxes(page)).toEqual(before);
    await card(page, 4).locator('textarea').first().click();
    await expect(page.locator('[data-note-context-toolbar]')).toHaveCount(0);
    expect(await boxes(page)).toEqual(before);

    // Focus leaving every block takes it away.
    await editorOf(page, 2).click();
    await expect(card(page, 2).getByRole('toolbar')).toBeVisible();
    await page.locator('h1').first().click();
    await expect(page.locator('[data-note-context-toolbar]')).toHaveCount(0);
  });

  test('its buttons format the current editor and leave focus in it', async ({ page, apiClient }) => {
    const noteId = await fixture(apiClient);
    await open(page, noteId);
    await editorOf(page, 2).click();
    await page.keyboard.press(`${mod}+a`);
    await card(page, 2).getByRole('button', { name: 'Bold' }).click();
    await expect(editorOf(page, 2)).toHaveText('**first word**');
    await expect(editorOf(page, 2)).toBeFocused();
    await editorOf(page, 3).click();
    await page.keyboard.press(`${mod}+a`);
    await card(page, 3).getByRole('button', { name: 'Italic' }).click();
    await expect(editorOf(page, 3)).toHaveText('*second text*');
    await expect(editorOf(page, 3)).toBeFocused();
    await expect(editorOf(page, 2)).toHaveText('**first word**');
  });

  test('is one roving tab stop; Alt+F10 reaches the first button and Escape returns to the caret', async ({ page, apiClient }) => {
    await open(page, await fixture(apiClient));
    await editorOf(page, 2).click();
    await page.keyboard.press('End');
    await page.keyboard.press('Alt+F10');
    const toolbar = card(page, 2).getByRole('toolbar');
    const buttons = toolbar.getByRole('button');
    await expect(buttons.nth(0)).toBeFocused();
    await expect(toolbar.locator('button[tabindex="0"]')).toHaveCount(1);

    await page.keyboard.press('ArrowRight');
    await expect(buttons.nth(1)).toBeFocused();
    await page.keyboard.press('End');
    await expect(buttons.nth(6)).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect(buttons.nth(0)).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(buttons.nth(6)).toBeFocused();
    await page.keyboard.press('Home');
    await expect(buttons.nth(0)).toBeFocused();
    // Still exactly one stop, and it follows focus.
    await page.keyboard.press('ArrowRight');
    await expect(toolbar.locator('button[tabindex="0"]')).toHaveCount(1);
    await expect(buttons.nth(1)).toHaveAttribute('tabindex', '0');

    await page.keyboard.press('Escape');
    await expect(editorOf(page, 2)).toBeFocused();
    await page.keyboard.type('!');
    await expect(editorOf(page, 2)).toHaveText('first word!');
  });

  test('Tab from the handle passes the toolbar before the editor', async ({ page, apiClient }) => {
    await open(page, await fixture(apiClient));
    await editorOf(page, 2).click();
    await page.keyboard.press('Shift+Tab');
    await expect(card(page, 2).getByRole('toolbar').getByRole('button').first()).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    await expect(handle(page, 2)).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(card(page, 2).getByRole('toolbar').getByRole('button').first()).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(editorOf(page, 2)).toBeFocused();
  });

  test('moving into the toolbar does not save at once, and typed text still saves', async ({ page, apiClient }) => {
    const noteId = await fixture(apiClient);
    await open(page, noteId);
    await editorOf(page, 2).click();
    await page.keyboard.press('End');
    await page.keyboard.type(' more');
    await page.keyboard.press('Alt+F10');
    await expect(card(page, 2).getByRole('button', { name: 'Bold' })).toBeFocused();
    await expect.poll(() => serverOrder(apiClient, noteId), { timeout: 8000 }).toContain('first word more');
  });

  test.describe('docking', () => {
    /** Put the tall block's top edge `top` px from the viewport top, with the editor focused. */
    async function scrollEdgeTo(page: Page, n: number, top: number) {
      await page.evaluate(([index, y]) => {
        const el = document.querySelectorAll('.block-card')[index - 1] as HTMLElement;
        window.scrollTo(0, window.scrollY + el.getBoundingClientRect().top - y);
      }, [n, top]);
    }

    test('a tall block scrolled under the bar shows its toolbar in the bar, and back on the block when scrolled back', async ({ page, apiClient }) => {
      await open(page, await fixture(apiClient, { tall: true }));
      await focusTall(page);
      await expect(floating(page, 5)).toBeVisible();
      await scrollEdgeTo(page, 5, 40);
      await expect(docked(page)).toBeVisible();
      await expect(page.locator('[data-block-context-toolbar]')).toHaveCount(0);
      await expect(docked(page)).toHaveAttribute('aria-label', 'Text formatting, block 5');
      const bar = (await page.locator('[data-note-mode-bar]').boundingBox())!;
      const dock = (await docked(page).boundingBox())!;
      expect(dock.y).toBeGreaterThanOrEqual(bar.y - 1);
      expect(dock.y + dock.height).toBeLessThanOrEqual(bar.y + bar.height + 1);
      // The docked buttons format the block too.
      await expect(editorOf(page, 5)).toBeFocused();
      await docked(page).getByRole('button', { name: 'Bold' }).click();
      await expect(editorOf(page, 5)).toBeFocused();

      await scrollEdgeTo(page, 5, 300);
      await expect(floating(page, 5)).toBeVisible();
      await expect(docked(page)).toHaveCount(0);
    });

    test('with focus in the toolbar, scrolling does not move it', async ({ page, apiClient }) => {
      await open(page, await fixture(apiClient, { tall: true }));
      await focusTall(page);
      await page.keyboard.press('Alt+F10');
      const first = floating(page, 5).getByRole('button').first();
      await expect(first).toBeFocused();
      await scrollEdgeTo(page, 5, 40);
      await page.waitForTimeout(300);
      await expect(first).toBeFocused();
      await expect(page.locator('[data-block-context-toolbar]')).toHaveCount(1);
      await expect(docked(page)).toHaveCount(0);
      // Once focus returns to the editor the toolbar may dock.
      await page.keyboard.press('Escape');
      await expect(docked(page)).toBeVisible();
    });

    test('Alt+F10 reaches the docked toolbar, and Escape comes back', async ({ page, apiClient }) => {
      await open(page, await fixture(apiClient, { tall: true }));
      await focusTall(page);
      await scrollEdgeTo(page, 5, 40);
      await expect(docked(page)).toBeVisible();
      await page.keyboard.press('Alt+F10');
      await expect(docked(page).getByRole('button').first()).toBeFocused();
      await page.keyboard.press('ArrowRight');
      await expect(docked(page).getByRole('button').nth(1)).toBeFocused();
      await page.keyboard.press('Escape');
      await expect(editorOf(page, 5)).toBeFocused();
    });
  });

  test('a heading level radiogroup sets the level, aria-level and the saved block', async ({ page, apiClient }) => {
    const noteId = await fixture(apiClient);
    await open(page, noteId);
    const puts: string[] = [];
    page.on('request', (req) => {
      if (req.method() === 'PUT' && /\/v1\/note\/block\b/.test(req.url())) puts.push(req.url());
    });
    await headingField(page, 1).click();
    const group = card(page, 1).getByRole('radiogroup', { name: 'Heading level, block 1' });
    await expect(group.getByRole('radio')).toHaveCount(6);
    await expect(group.getByRole('radio', { name: /^H2/ })).toHaveAttribute('aria-checked', 'true');
    await expect(group.locator('[tabindex="0"]')).toHaveCount(1);
    for (const radio of await group.getByRole('radio').all()) {
      const box = (await radio.boundingBox())!;
      expect(box.height).toBeGreaterThanOrEqual(23.5);
      expect(box.width).toBeGreaterThanOrEqual(23.5);
    }

    await page.keyboard.press('Alt+F10');
    await expect(group.getByRole('radio', { name: /^H2/ })).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await page.keyboard.press('ArrowRight');
    await expect(group.getByRole('radio', { name: /^H4/ })).toBeFocused();
    await expect(group.getByRole('radio', { name: /^H4/ })).toHaveAttribute('aria-checked', 'true');
    await expect(card(page, 1).getByRole('heading', { level: 4, name: 'Section' })).toHaveCount(1);
    await expect(headingField(page, 1)).toHaveAttribute('aria-label', 'Heading, level 4');
    await expect.poll(async () => (await apiClient.getBlocks(noteId)).find((b: any) => b.type === 'heading')!.content.level).toBe(4);
    expect(puts.length).toBeLessThanOrEqual(2);
    await page.keyboard.press('ArrowLeft');
    await page.keyboard.press('ArrowLeft');
    await page.keyboard.press('ArrowLeft');
    await page.keyboard.press('ArrowLeft');
    await expect(group.getByRole('radio', { name: /^H6/ })).toHaveAttribute('aria-checked', 'true');

    await page.keyboard.press('Escape');
    await expect(headingField(page, 1)).toBeFocused();
    // A click works too, and keeps typing focus in the heading.
    await group.getByRole('radio', { name: /^H1/ }).click();
    await expect(card(page, 1).getByRole('heading', { level: 1, name: 'Section' })).toHaveCount(1);
    await expect(headingField(page, 1)).toBeFocused();
    await expect.poll(async () => (await apiClient.getBlocks(noteId)).find((b: any) => b.type === 'heading')!.content.level).toBe(1);
  });

  test('entering edit mode shows block 1 active only because focus moved to its handle', async ({ page, apiClient }) => {
    await open(page, await fixture(apiClient));
    await expect(handle(page, 1)).toBeFocused();
    await expect(card(page, 1)).toHaveClass(/is-active/);
    await expect(card(page, 2)).not.toHaveClass(/is-active/);
    // Moving focus off the blocks clears it: the styling follows focus, it is not stuck on.
    await page.getByTestId('note-shortcuts-button').focus();
    await expect(card(page, 1)).not.toHaveClass(/is-active/);
  });

  test('the level chip opens the block menu at the level items, and is not drawn beside the level radiogroup', async ({ page, apiClient }) => {
    await open(page, await fixture(apiClient));
    await expect(card(page, 2).locator('[data-block-level-chip]')).toBeHidden();
    // Entering edit mode leaves focus on the handle: block 1 is active and no toolbar shows, so the chip does.
    await expect(floating(page, 1)).toHaveCount(0);
    const chip = card(page, 1).getByRole('button', { name: 'Change heading level, currently H2' });
    await expect(chip).toBeVisible();
    await expect(chip).toHaveText('H2');
    await expect(chip).toHaveAttribute('tabindex', '-1');
    const box = (await chip.boundingBox())!;
    expect(box.width).toBeGreaterThanOrEqual(23.5);
    expect(box.height).toBeGreaterThanOrEqual(23.5);
    const hb = (await handle(page, 1).boundingBox())!;
    // In the right margin, level with the handle's row: it never sits on the handle.
    expect(box.x).toBeGreaterThanOrEqual(hb.x + hb.width);
    await chip.click();
    const menu = card(page, 1).getByRole('menu');
    await expect(menu).toBeVisible();
    await expect(menu.getByRole('menuitemradio', { name: /^H2/ })).toBeFocused();
    await menu.getByRole('menuitemradio', { name: /^H3/ }).click();
    await expect(card(page, 1).locator('[data-block-level-chip]')).toHaveText('H3');
    // Working in the heading shows its level radiogroup, and the chip steps aside rather than doubling it, and
    // the radiogroup keeps clear of the sheet's top border.
    await headingField(page, 1).click();
    await expect(floating(page, 1).getByRole('radiogroup')).toBeVisible();
    await expect(card(page, 1).locator('[data-block-level-chip]')).toBeHidden();
    const group = (await floating(page, 1).boundingBox())!;
    const sheet = (await page.getByTestId('note-sheet').boundingBox())!;
    expect(group.y - sheet.y).toBeGreaterThanOrEqual(3);
  });

  test('the menu item Formatting toolbar focuses the text toolbar, and a heading menu has none', async ({ page, apiClient }) => {
    await open(page, await fixture(apiClient));
    await editorOf(page, 2).click();
    const menu = await openBlockMenu(page, card(page, 2));
    await menu.getByRole('menuitem', { name: /^Formatting toolbar/ }).click();
    await expect(menu).toBeHidden();
    await expect(card(page, 2).getByRole('button', { name: 'Bold' })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(editorOf(page, 2)).toBeFocused();

    // From a block nobody has focused yet it makes the block current first.
    await openBlockMenu(page, card(page, 3));
    await card(page, 3).getByRole('menuitem', { name: /^Formatting toolbar/ }).click();
    await expect(card(page, 3).getByRole('button', { name: 'Bold' })).toBeFocused();
    await expect(card(page, 2).getByRole('toolbar')).toHaveCount(0);

    await openBlockMenu(page, card(page, 1));
    await expect(card(page, 1).getByRole('menuitem', { name: /^Formatting toolbar/ })).toHaveCount(0);
  });

  test('Shift+F10 in a text editor opens the block menu, moves the block, and Escape returns to the editor', async ({ page, apiClient }) => {
    const noteId = await fixture(apiClient);
    await open(page, noteId);
    await editorOf(page, 3).click();
    await page.keyboard.press('Shift+F10');
    const menu = card(page, 3).getByRole('menu');
    await expect(menu).toBeVisible();
    await expect(menu.getByRole('menuitem', { name: /^Move up/ })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(menu).toBeHidden();
    await expect(editorOf(page, 3)).toBeFocused();

    await page.keyboard.press('Shift+F10');
    await expect(menu.getByRole('menuitem', { name: /^Move up/ })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect.poll(() => serverOrder(apiClient, noteId)).toEqual(['Section', 'second text', 'first word', 'todos']);
  });

  test('Shift+F10 in a heading opens its menu', async ({ page, apiClient }) => {
    await open(page, await fixture(apiClient));
    await headingField(page, 1).click();
    await page.keyboard.press('Shift+F10');
    await expect(card(page, 1).getByRole('menu')).toBeVisible();
    // The menu is drawn before focus moves into it; an Escape sent earlier goes to the field, not the menu.
    await expect(card(page, 1).getByRole('menuitem').first()).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(headingField(page, 1)).toBeFocused();
  });

  test('the Shortcuts disclosure lists the chords', async ({ page, apiClient }) => {
    await open(page, await fixture(apiClient));
    const button = page.getByRole('button', { name: 'Shortcuts' });
    await expect(button).toHaveAttribute('aria-expanded', 'false');
    await button.click();
    await expect(button).toHaveAttribute('aria-expanded', 'true');
    const panel = page.getByTestId('note-shortcuts');
    await expect(panel).toBeVisible();
    for (const chord of ['Alt+Up', 'Alt+Down', 'Alt+F10', 'Shift+F10', 'Escape']) {
      await expect(panel).toContainText(chord);
    }
    await page.keyboard.press('Escape');
    await expect(panel).toBeHidden();
    await expect(button).toHaveAttribute('aria-expanded', 'false');
  });

  test.describe('at 320px', () => {
    test.beforeEach(async ({ page }) => {
      await page.setViewportSize({ width: 320, height: 700 });
    });

    test('the floating toolbar fits the sheet and the docked one scrolls sideways', async ({ page, apiClient }) => {
      await open(page, await fixture(apiClient, { tall: true }));
      await focusTall(page, 30);
      const sheet = (await page.getByTestId('note-sheet').boundingBox())!;
      const tb = (await floating(page, 5).boundingBox())!;
      expect(tb.x).toBeGreaterThanOrEqual(sheet.x - 0.5);
      expect(tb.x + tb.width).toBeLessThanOrEqual(sheet.x + sheet.width + 0.5);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

      await page.evaluate(() => {
        const el = document.querySelectorAll('.block-card')[4] as HTMLElement;
        window.scrollTo(0, window.scrollY + el.getBoundingClientRect().top - 40);
      });
      await expect(docked(page)).toBeVisible();
      const bar = (await page.locator('[data-note-mode-bar]').boundingBox())!;
      expect(bar.height).toBeLessThanOrEqual(44.5);
      await expect(page.getByRole('button', { name: 'Done' })).toBeInViewport();
      const scrolls = await page.locator('[data-note-bar-toolbar]').evaluate((el) => el.scrollWidth > el.clientWidth);
      expect(scrolls).toBe(true);
      // Its last button is reachable by keyboard: focus scrolls it into view.
      await page.keyboard.press('Alt+F10');
      await expect(docked(page).getByRole('button').first()).toBeFocused();
      await page.keyboard.press('End');
      await expect(docked(page).getByRole('button', { name: 'Code' })).toBeFocused();
      await expect(docked(page).getByRole('button', { name: 'Code' })).toBeInViewport();
    });
  });

  test('axe passes with the toolbar focused', async ({ page, apiClient }) => {
    await open(page, await fixture(apiClient));
    await editorOf(page, 2).click();
    await page.keyboard.press('Alt+F10');
    await expect(card(page, 2).getByRole('button', { name: 'Bold' })).toBeFocused();
    let results = await new AxeBuilder({ page }).include('.block-editor').analyze();
    expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target).join(' | ')}`)).toEqual([]);

    await headingField(page, 1).click();
    await page.keyboard.press('Alt+F10');
    await expect(card(page, 1).getByRole('radio', { name: /^H2/ })).toBeFocused();
    results = await new AxeBuilder({ page }).include('.block-editor').analyze();
    expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target).join(' | ')}`)).toEqual([]);
  });
});
