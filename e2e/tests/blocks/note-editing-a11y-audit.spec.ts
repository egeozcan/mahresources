/**
 * Note editing UX: fixes from the accessibility audit
 * (docs/plans/2026-12-17-note-editing-ux.md, sections 1 "Text", 2, 3 and 5).
 *
 * - the block menu stays inside the viewport and below the sticky bar while it is
 *   arrowed through (WCAG 2.4.7, 2.4.11);
 * - a held or deferred text block keeps its text in the accessibility tree;
 * - plain long paragraphs get their editor;
 * - the floating toolbar does not cover the "+ Add block" pill on a narrow touch screen;
 * - the picker combobox reports aria-expanded truthfully, the menu separator survives
 *   forced colors, shortcut hints sit beside the menu items, and nothing the user
 *   needs to read is clipped under the WCAG 1.4.12 text spacing.
 */
import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';

const card = (page: Page, n: number) => page.locator('.block-card').nth(n - 1);

async function enterEdit(page: Page) {
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
}

const TEXT_SPACING = `
  * { line-height: 1.5 !important; letter-spacing: 0.12em !important; word-spacing: 0.16em !important; }
  p { margin-bottom: 2em !important; }
`;

test.describe('Block menu stays in view (WCAG 2.4.7, 2.4.11)', () => {
  const sizes = [{ width: 1280, height: 700 }, { width: 320, height: 500 }];
  for (const size of sizes) {
    test(`a handle at 95% of a ${size.width}x${size.height} viewport: every item arrowed through is in view and below the sticky bar`, async ({ page, apiClient }) => {
      await page.setViewportSize(size);
      const note = await apiClient.createNote({ name: `Menu bottom ${size.width} ${Date.now()}` });
      try {
        for (let i = 0; i < 12; i++) {
          await apiClient.createBlock(note.ID, 'heading', 'h' + String(i).padStart(2, '0'), { text: 'Heading ' + i, level: 3 });
          await apiClient.createBlock(note.ID, 'todos', 't' + String(i).padStart(2, '0'), { items: [{ id: 'x' + i, label: 'item ' + i }] });
        }
        await page.goto(`/note?id=${note.ID}`);
        await enterEdit(page);
        const handle = card(page, 11).locator('[data-block-control="menu"]');
        await handle.focus();
        await page.evaluate(() => {
          const a = document.activeElement as HTMLElement;
          window.scrollBy(0, a.getBoundingClientRect().top - innerHeight * 0.95);
        });
        await page.keyboard.press('Enter');
        await expect(card(page, 11).getByRole('menu')).toBeVisible();
        const count = await card(page, 11).getByRole('menuitem').count();
        expect(count).toBeGreaterThan(4);
        const state = () => page.evaluate(() => {
          const a = document.activeElement as HTMLElement;
          const r = a.getBoundingClientRect();
          const bar = document.querySelector('.note-mode-bar')!.getBoundingClientRect();
          const header = document.querySelector('header')?.getBoundingClientRect();
          return { label: a.getAttribute('aria-label'), top: r.top, bottom: r.bottom, vh: innerHeight, barBottom: Math.max(bar.bottom, header?.bottom ?? 0) };
        });
        for (let i = 0; i < count + 1; i++) {
          // The scroll to bring an item into view may be smooth or take a frame.
          await expect.poll(async () => {
            const s = await state();
            return s.top >= s.barBottom - 1 && s.bottom <= s.vh + 1;
          }, { message: `item ${i} in view` }).toBe(true);
          await page.keyboard.press('ArrowDown');
        }
        await page.keyboard.press('End');
        await expect.poll(async () => { const s = await state(); return s.top >= s.barBottom - 1 && s.bottom <= s.vh + 1; }).toBe(true);
      } finally {
        await apiClient.deleteNote(note.ID);
      }
    });
  }

  test('a menu opened near the bottom flips above its handle', async ({ page, apiClient }) => {
    await page.setViewportSize({ width: 1280, height: 700 });
    const note = await apiClient.createNote({ name: `Menu flip ${Date.now()}` });
    try {
      for (let i = 0; i < 12; i++) await apiClient.createBlock(note.ID, 'todos', 't' + String(i).padStart(2, '0'), { items: [{ id: 'x' + i, label: 'item ' + i }] });
      await page.goto(`/note?id=${note.ID}`);
      await enterEdit(page);
      const handle = card(page, 10).locator('[data-block-control="menu"]');
      await handle.focus();
      await page.evaluate(() => {
        const a = document.activeElement as HTMLElement;
        window.scrollBy(0, a.getBoundingClientRect().top - innerHeight * 0.95);
      });
      await page.keyboard.press('Enter');
      const popup = card(page, 10).locator('.block-menu-popup');
      await expect(popup).toBeVisible();
      const hb = (await handle.boundingBox())!;
      const pb = (await popup.boundingBox())!;
      expect(pb.y + pb.height).toBeLessThanOrEqual(hb.y + 1);
    } finally {
      await apiClient.deleteNote(note.ID);
    }
  });
});

test.describe('Held and deferred text blocks keep their text for assistive technology', () => {
  test('a held block exposes its text, its link is not a Tab stop and clicking it activates the block instead of following it', async ({ page, apiClient }) => {
    await page.setViewportSize({ width: 1280, height: 700 });
    const note = await apiClient.createNote({ name: `Held a11y ${Date.now()}` });
    try {
      // The source is longer than the rendering (the link's URL, the bold marks), so one more line is needed: held.
      const text = 'Held paragraph with a [link](https://example.com/held) and **bold**. ' + 'lorem ipsum dolor sit amet '.repeat(10);
      await apiClient.createBlock(note.ID, 'text', 'a', { text });
      await page.goto(`/note?id=${note.ID}`);
      await enterEdit(page);
      await expect(card(page, 1).locator('.block-text')).toHaveAttribute('data-text-stage', 'held');

      const cdp = await page.context().newCDPSession(page);
      await cdp.send('Accessibility.enable');
      const { nodes } = await cdp.send('Accessibility.getFullAXTree');
      const byId = new Map(nodes.map((n: any) => [n.nodeId, n]));
      const group = nodes.find((n: any) => n.role?.value === 'group' && /^Text block 1/.test(n.name?.value || '') && !n.ignored);
      expect(group).toBeTruthy();
      const words: string[] = [];
      const walk = (id: string) => {
        const n: any = byId.get(id);
        if (!n) return;
        if (!n.ignored && n.role?.value === 'StaticText') words.push(n.name?.value);
        (n.childIds || []).forEach(walk);
      };
      walk((group as any).nodeId);
      expect(words.join(' ')).toContain('Held paragraph with a');
      expect(words.join(' ')).toContain('lorem ipsum');

      const link = card(page, 1).locator('[data-text-block-rendered] a');
      await expect(link).toHaveAttribute('tabindex', '-1');
      const before = page.url();
      await link.click();
      await expect(card(page, 1).locator('.block-text')).toHaveAttribute('data-text-stage', 'editor');
      expect(page.url()).toBe(before);
      await expect(card(page, 1).locator('.cm-content')).toBeFocused();
    } finally {
      await apiClient.deleteNote(note.ID);
    }
  });

  test('a deferred block far down the note exposes its text too', async ({ page, apiClient }) => {
    await page.setViewportSize({ width: 1280, height: 700 });
    const note = await apiClient.createNote({ name: `Deferred a11y ${Date.now()}` });
    try {
      for (let i = 0; i < 30; i++) await apiClient.createBlock(note.ID, 'text', 'p' + String(i).padStart(2, '0'), { text: `Block number ${i} says ${'filler '.repeat(60)}` });
      await page.goto(`/note?id=${note.ID}`);
      await enterEdit(page);
      const last = card(page, 30).locator('.block-text');
      await expect(last).toHaveAttribute('data-text-stage', 'deferred');
      const rendering = card(page, 30).locator('[data-text-block-rendered]');
      // Nothing inside it is inert, so the accessibility tree keeps its text.
      expect(await rendering.evaluate((el) => !!el.querySelector('[inert]') || (el as HTMLElement).inert)).toBe(false);
      await expect(rendering).toHaveAttribute('role', 'group');
    } finally {
      await apiClient.deleteNote(note.ID);
    }
  });
});

test.describe('Plain paragraphs get their editor', () => {
  for (const width of [1280, 390]) {
    test(`fourteen long multi-sentence paragraphs at ${width}px: none is held and the ones near the viewport show their editor`, async ({ page, apiClient }) => {
      await page.setViewportSize({ width, height: 800 });
      const note = await apiClient.createNote({ name: `Long prose ${width} ${Date.now()}` });
      try {
        for (let i = 0; i < 14; i++) {
          const text = Array.from({ length: 10 }, (_, k) => `Sentence ${k} of paragraph ${i} goes on with a handful of ordinary words.`).join(' ');
          await apiClient.createBlock(note.ID, 'text', 'p' + String(i).padStart(2, '0'), { text });
        }
        await page.goto(`/note?id=${note.ID}`);
        await page.evaluate(() => document.fonts.ready.then(() => undefined));
        await enterEdit(page);
        await expect(card(page, 1).locator('.block-text')).toHaveAttribute('data-text-stage', 'editor');
        await expect(card(page, 2).locator('.block-text')).toHaveAttribute('data-text-stage', 'editor');
        await page.waitForTimeout(1500);
        const stages = await page.evaluate(() => [...document.querySelectorAll('.block-text')].map((t) => t.getAttribute('data-text-stage')));
        expect(stages).not.toContain('held');
        expect(stages).not.toContain('loading');
      } finally {
        await apiClient.deleteNote(note.ID);
      }
    });
  }
});

test.describe('The floating toolbar leaves the Add block pill alone on a narrow touch screen', () => {
  test.use({ hasTouch: true, isMobile: true });
  for (const width of [390, 320]) {
    test(`at ${width}px the gap that holds the toolbar hides its pill`, async ({ page, apiClient }) => {
      await page.setViewportSize({ width, height: 844 });
      const note = await apiClient.createNote({ name: `Touch pill ${width} ${Date.now()}` });
      try {
        await apiClient.createBlock(note.ID, 'heading', 'a', { text: 'A heading', level: 2 });
        await apiClient.createBlock(note.ID, 'todos', 'b', { items: [{ id: 't1', label: 'One' }] });
        await apiClient.createBlock(note.ID, 'text', 'c', { text: 'Closing.' });
        await page.goto(`/note?id=${note.ID}`);
        await enterEdit(page);
        await card(page, 1).locator('textarea').first().tap();
        await expect(card(page, 1)).toHaveClass(/is-active/);
        const gap = page.locator('.block-gap.has-toolbar');
        await expect(gap.first()).toBeVisible();
        const shown = await page.evaluate(() => [...document.querySelectorAll('.block-gap.has-toolbar .block-gap-pill')]
          .filter((el) => getComputedStyle(el).display !== 'none').length);
        expect(shown).toBe(0);
      } finally {
        await apiClient.deleteNote(note.ID);
      }
    });
  }
});

test.describe('Picker and menu details', () => {
  async function openPicker(page: Page, apiClient: any) {
    await page.setViewportSize({ width: 1280, height: 900 });
    const note = await apiClient.createNote({ name: `Picker a11y ${Date.now()}` });
    await apiClient.createBlock(note.ID, 'heading', 'a', { text: 'A heading', level: 2 });
    await apiClient.createBlock(note.ID, 'text', 'b', { text: 'Some text.' });
    await page.goto(`/note?id=${note.ID}`);
    await enterEdit(page);
    return note;
  }

  test('the combobox says it is collapsed while no option is listed', async ({ page, apiClient }) => {
    const note = await openPicker(page, apiClient);
    try {
      await page.keyboard.press('Control+Enter');
      const input = page.locator('[data-block-picker-input]');
      await expect(input).toBeVisible();
      await expect(input).toHaveAttribute('aria-expanded', 'true');
      await input.fill('zzzzqqqq');
      await expect(page.locator('#add-block-listbox')).toBeHidden();
      await expect(input).toHaveAttribute('aria-expanded', 'false');
      await input.fill('');
      await expect(input).toHaveAttribute('aria-expanded', 'true');
    } finally {
      await apiClient.deleteNote(note.ID);
    }
  });

  test('forced colors: the separator in the block menu is a border', async ({ page, apiClient }) => {
    const note = await openPicker(page, apiClient);
    try {
      await page.emulateMedia({ forcedColors: 'active' });
      await card(page, 1).locator('[data-block-control="menu"]').focus();
      await page.keyboard.press('Enter');
      const sep = card(page, 1).locator('.block-menu-separator');
      await expect(sep).toBeVisible();
      const border = await sep.evaluate((el) => { const c = getComputedStyle(el); return { w: parseFloat(c.borderTopWidth), s: c.borderTopStyle }; });
      expect(border.w).toBeGreaterThan(0);
      expect(border.s).not.toBe('none');
    } finally {
      await apiClient.deleteNote(note.ID);
    }
  });

  test('menu items that have a shortcut show it, hidden from assistive technology', async ({ page, apiClient }) => {
    const note = await openPicker(page, apiClient);
    try {
      await card(page, 1).locator('[data-block-control="menu"]').focus();
      await page.keyboard.press('Enter');
      const hints = card(page, 1).locator('.block-menu-item [data-menu-shortcut]');
      await expect(hints).toHaveCount(4);
      const texts = await hints.allTextContents();
      expect(texts[0]).toMatch(/Alt\+(\u2191|\u2325\u2191|Up)/);
      expect(texts[1]).toMatch(/Alt\+(\u2193|\u2325\u2193|Down)/);
      expect(texts[2]).toMatch(/(Ctrl|\u2318)\+?\s*(Shift\+)?\u21e7?\s*(Enter|\u21b5)/);
      for (const el of await hints.all()) await expect(el).toHaveAttribute('aria-hidden', 'true');
      // The accessible names are unchanged.
      await expect(card(page, 1).getByRole('menuitem', { name: 'Move up, block 1' })).toBeVisible();
    } finally {
      await apiClient.deleteNote(note.ID);
    }
  });

  test('under the WCAG 1.4.12 text spacing the picker descriptions wrap and the bar hint is not clipped', async ({ page, apiClient }) => {
    const note = await openPicker(page, apiClient);
    try {
      await page.addStyleTag({ content: TEXT_SPACING });
      const hint = page.getByTestId('note-bar-hint');
      await expect(hint).toBeVisible();
      const clipped = await hint.evaluate((el) => el.scrollWidth > el.clientWidth + 1 || getComputedStyle(el).textOverflow === 'ellipsis' || el.scrollHeight > el.clientHeight + 1);
      expect(clipped).toBe(false);
      await page.keyboard.press('Control+Enter');
      await expect(page.locator('[data-block-picker]')).toBeVisible();
      const descs = await page.locator('.block-picker-desc').evaluateAll((els) => els.map((el) => ({
        ws: getComputedStyle(el).whiteSpace, to: getComputedStyle(el).textOverflow, over: el.scrollWidth > el.clientWidth + 1 || el.scrollHeight > el.clientHeight + 1,
      })));
      expect(descs.length).toBeGreaterThan(3);
      for (const d of descs) {
        expect(d.ws).not.toBe('nowrap');
        expect(d.to).not.toBe('ellipsis');
        expect(d.over).toBe(false);
      }
    } finally {
      await apiClient.deleteNote(note.ID);
    }
  });
});
