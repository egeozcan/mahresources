/**
 * Note editing UX, milestone 1a: one sheet, two modes, and the sticky mode bar
 * (docs/plans/2026-12-17-note-editing-ux.md, section 1).
 *
 * Every geometry assertion compares two measurements taken in the same browser
 * on the same page (or a fixed CSS value), so a fallback font shifts both sides
 * equally.
 */
import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';

const SETTING = 'blockHandlesAlways';

async function fontsReady(page: Page) {
  await page.evaluate(() => document.fonts.ready.then(() => undefined));
}

async function cardBoxes(page: Page) {
  return page.evaluate(() =>
    [...document.querySelectorAll('.block-card')].map((card) => {
      const r = card.getBoundingClientRect();
      const body = card.querySelector('.block-body')!.getBoundingClientRect();
      return {
        type: (card as HTMLElement).dataset.blockType,
        top: r.top + window.scrollY,
        bottom: r.bottom + window.scrollY,
        left: r.left,
        right: r.right,
        bodyLeft: body.left,
      };
    }),
  );
}

async function enterEdit(page: Page) {
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
  // Pointer away from the sheet, so no hover highlight is in play.
  await page.mouse.move(0, 0);
}

test.describe('Note editing sheet (milestone 1a)', () => {
  let categoryId: number;
  let ownerGroupId: number;
  let noteId: number;
  let longNoteId: number;

  test.beforeAll(async ({ apiClient }) => {
    const category = await apiClient.createCategory('Sheet Category', 'note sheet');
    categoryId = category.ID;
    const owner = await apiClient.createGroup({ name: 'Sheet Owner', categoryId });
    ownerGroupId = owner.ID;

    const note = await apiClient.createNote({ name: 'Sheet Note', ownerId: ownerGroupId });
    noteId = note.ID;
    await apiClient.createBlock(noteId, 'heading', 'a', { text: 'First heading', level: 2 });
    await apiClient.createBlock(noteId, 'text', 'b', { text: 'A paragraph of text.\n\nAnother paragraph.' });
    await apiClient.createBlock(noteId, 'todos', 'c', { items: [{ id: 'x1', label: 'Buy milk' }, { id: 'x2', label: 'Buy eggs' }] });
    await apiClient.createBlock(noteId, 'divider', 'd', {});
    await apiClient.createBlock(noteId, 'table', 'e', {
      columns: [{ id: 'c1', label: 'Column one' }, { id: 'c2', label: 'Column two' }],
      rows: [{ id: 'r1', c1: 'a', c2: 'b' }],
    });
    await apiClient.createBlock(noteId, 'gallery', 'f', { resourceIds: [] });
    await apiClient.createBlock(noteId, 'heading', 'g', { text: 'Second heading', level: 3 });
    await apiClient.createBlock(noteId, 'text', 'h', { text: 'Closing text.' });

    const longNote = await apiClient.createNote({ name: 'Long Sheet Note', ownerId: ownerGroupId });
    longNoteId = longNote.ID;
    for (let i = 0; i < 30; i++) {
      await apiClient.createBlock(longNoteId, 'text', String.fromCharCode(97 + Math.floor(i / 26)) + String.fromCharCode(97 + (i % 26)), {
        text: `Block ${i + 1}\n\nA second paragraph so each block is a little taller.`,
      });
    }
  });

  test.afterAll(async ({ apiClient }) => {
    if (noteId) await apiClient.deleteNote(noteId);
    if (longNoteId) await apiClient.deleteNote(longNoteId);
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId);
    if (categoryId) await apiClient.deleteCategory(categoryId);
  });

  test.beforeEach(async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
  });

  test('the sheet pads symmetrically from sm up and keeps a 32px gutter below it', async ({ page }) => {
    await page.goto(`/note?id=${noteId}`);
    await fontsReady(page);
    const pad = () => page.locator('.note-sheet').evaluate((el) => {
      const cs = getComputedStyle(el);
      return { left: parseFloat(cs.paddingLeft), right: parseFloat(cs.paddingRight) };
    });
    expect(await pad()).toEqual({ left: 32, right: 32 });
    await page.setViewportSize({ width: 390, height: 800 });
    expect(await pad()).toEqual({ left: 32, right: 16 });
    await page.setViewportSize({ width: 640, height: 800 });
    expect(await pad()).toEqual({ left: 32, right: 32 });
  });

  test('cards lie inside the sheet and content starts at the same x in view and edit mode', async ({ page }) => {
    await page.goto(`/note?id=${noteId}`);
    await fontsReady(page);
    const sheetBox = () => page.locator('.note-sheet').evaluate((el) => {
      const r = el.getBoundingClientRect();
      return { left: r.left, right: r.right };
    });
    const sheet = await sheetBox();
    const view = await cardBoxes(page);
    for (const c of view) {
      expect(c.left).toBeGreaterThanOrEqual(sheet.left);
      expect(c.right).toBeLessThanOrEqual(sheet.right);
    }
    await enterEdit(page);
    const edit = await cardBoxes(page);
    expect(edit).toHaveLength(view.length);
    edit.forEach((c, i) => {
      expect(c.left).toBeGreaterThanOrEqual(sheet.left);
      expect(c.right).toBeLessThanOrEqual(sheet.right);
      expect(Math.abs(c.bodyLeft - view[i].bodyLeft)).toBeLessThanOrEqual(0.5);
      expect(Math.abs(c.left - view[i].left)).toBeLessThanOrEqual(0.5);
    });
  });

  test('blocks are 24px apart, 36px above a heading, in both modes, with no border and no ring', async ({ page }) => {
    await page.goto(`/note?id=${noteId}`);
    await fontsReady(page);
    const checkGaps = async () => {
      const boxes = await cardBoxes(page);
      for (let i = 1; i < boxes.length; i++) {
        const expected = boxes[i].type === 'heading' ? 36 : 24;
        expect(Math.abs(boxes[i].top - boxes[i - 1].bottom - expected), `gap above block ${i + 1} (${boxes[i].type})`).toBeLessThanOrEqual(0.5);
      }
    };
    const noFrame = async () => {
      const frames = await page.locator('.block-card').evaluateAll((cards) =>
        cards.map((c) => {
          const cs = getComputedStyle(c);
          return { border: cs.borderTopWidth, ring: c.className.includes('ring-2'), shadow: cs.boxShadow };
        }),
      );
      for (const f of frames) {
        expect(f.border).toBe('0px');
        expect(f.ring).toBe(false);
        expect(f.shadow).toBe('none');
      }
      await expect(page.locator('.block-card .bg-stone-50.border-b')).toHaveCount(0);
    };
    await checkGaps();
    await noFrame();
    await enterEdit(page);
    await checkGaps();
    await noFrame();
  });

  test('entering edit mode adds no header bar: the bar keeps its height and the first block does not move', async ({ page }) => {
    await page.goto(`/note?id=${noteId}`);
    await fontsReady(page);
    const before = await cardBoxes(page);
    const barBefore = (await page.locator('[data-note-mode-bar]').boundingBox())!.height;
    await enterEdit(page);
    const after = await cardBoxes(page);
    expect((await page.locator('[data-note-mode-bar]').boundingBox())!.height).toBe(barBefore);
    // Nothing above the first block changes, so it does not move at all. (The edit views of
    // the blocks themselves are milestone 2's and the widgets' blockEditing(id), so only the
    // frame is asserted here.)
    expect(Math.abs(after[0].top - before[0].top)).toBeLessThanOrEqual(0.5);
  });

  test('the mode bar is a labelled region in edit mode and Done hands focus back to Edit Blocks', async ({ page }) => {
    await page.goto(`/note?id=${noteId}`);
    await expect(page.getByRole('region', { name: 'Note editing' })).toHaveCount(0);
    const live = page.locator('.block-editor > [aria-live="polite"].sr-only');
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await expect(page.getByRole('region', { name: 'Note editing' })).toBeVisible();
    await expect(live).toHaveText('Editing blocks');
    await page.getByRole('button', { name: 'Done' }).press('Enter');
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Note editing' })).toHaveCount(0);
    await expect(live).toHaveText('Done editing');
    await expect.poll(() => page.evaluate(() => document.activeElement?.textContent?.trim())).toBe('Edit Blocks');
  });

  test('an empty note puts focus on the end Add Block button when editing starts', async ({ page, apiClient }) => {
    const empty = await apiClient.createNote({ name: 'Sheet Empty Note', ownerId: ownerGroupId });
    try {
      await page.goto(`/note?id=${empty.ID}`);
      await page.getByRole('button', { name: 'Edit Blocks' }).click();
      await expect(page.getByTestId('add-block-trigger')).toBeFocused();
    } finally {
      await apiClient.deleteNote(empty.ID);
    }
  });

  for (const width of [320, 390, 640, 768, 1024]) {
    test(`the mode bar is one row of the same height in both modes at ${width}px`, async ({ page }) => {
      await page.setViewportSize({ width, height: 800 });
      await page.goto(`/note?id=${noteId}`);
      await fontsReady(page);
      const bar = page.locator('[data-note-mode-bar]');
      const viewHeight = (await bar.boundingBox())!.height;
      expect(viewHeight).toBe(44);
      await page.getByRole('button', { name: 'Edit Blocks' }).click();
      await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
      const geometry = await bar.evaluate((el) => {
        const r = el.getBoundingClientRect();
        const kids = [...el.querySelectorAll('button, [data-testid="note-bar-status"]')]
          .filter((k) => (k as HTMLElement).offsetParent !== null)
          .map((k) => k.getBoundingClientRect());
        return {
          height: r.height,
          cssHeight: getComputedStyle(document.documentElement).getPropertyValue('--note-bar-height'),
          kidsInside: kids.every((k) => k.top >= r.top - 0.5 && k.bottom <= r.bottom + 0.5 && k.right <= r.right + 0.5),
          count: kids.length,
        };
      });
      expect(geometry.height).toBe(44);
      expect(parseFloat(geometry.cssHeight)).toBeCloseTo(44, 0);
      expect(geometry.kidsInside).toBe(true);
      expect(geometry.count).toBeGreaterThanOrEqual(3);
      // Nothing makes the page scroll sideways.
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    });
  }

  test('the sticky bar stays under the header while scrolling, and no ancestor breaks position: sticky', async ({ page }) => {
    await page.goto(`/note?id=${longNoteId}`);
    await fontsReady(page);
    await enterEdit(page);
    // No ancestor between the bar and the viewport may scroll, clip vertically, contain or transform.
    const offenders = await page.evaluate(() => {
      const bad: string[] = [];
      let el = document.querySelector('[data-note-mode-bar]')!.parentElement;
      while (el && el !== document.documentElement) {
        const cs = getComputedStyle(el);
        const clipsY = !['visible', 'clip'].includes(cs.overflowY) && el !== document.body;
        const clipsX = !['visible', 'clip'].includes(cs.overflowX) && el !== document.body;
        if (clipsY || clipsX) bad.push(`${el.tagName}.${el.className} overflow ${cs.overflowX}/${cs.overflowY}`);
        if (cs.contain !== 'none' && cs.contain !== '') bad.push(`${el.tagName}.${el.className} contain ${cs.contain}`);
        if (cs.transform !== 'none') bad.push(`${el.tagName}.${el.className} transform ${cs.transform}`);
        if (cs.willChange.includes('transform')) bad.push(`${el.tagName}.${el.className} will-change`);
        el = el.parentElement;
      }
      return bad;
    });
    expect(offenders).toEqual([]);
    for (const y of [600, 1500, 3000]) {
      await page.evaluate((top) => window.scrollTo(0, top), y);
      await page.waitForTimeout(50);
      const { barTop, headerBottom } = await page.evaluate(() => ({
        barTop: document.querySelector('[data-note-mode-bar]')!.getBoundingClientRect().top,
        headerBottom: document.querySelector('.header')!.getBoundingClientRect().bottom,
      }));
      expect(Math.abs(barTop - headerBottom), `scrollY ${y}`).toBeLessThanOrEqual(1);
    }
    // In view mode the bar is an ordinary row and scrolls away.
    await page.getByRole('button', { name: 'Done' }).click();
    await page.evaluate(() => window.scrollTo(0, 1500));
    expect(await page.locator('[data-note-mode-bar]').evaluate((el) => getComputedStyle(el).position)).toBe('static');
  });

  test('focus-driven scrolls clear the sticky bar (scroll-padding-top)', async ({ page }) => {
    await page.goto(`/note?id=${longNoteId}`);
    await fontsReady(page);
    await enterEdit(page);
    expect(await page.evaluate(() => document.documentElement.classList.contains('note-editing'))).toBe(true);
    const target = page.locator('[data-block-id]').nth(25).locator('[data-block-control="menu"]');
    await target.focus();
    const { top, barBottom } = await page.evaluate(() => ({
      top: (document.activeElement as HTMLElement).getBoundingClientRect().top,
      barBottom: document.querySelector('[data-note-mode-bar]')!.getBoundingClientRect().bottom,
    }));
    expect(top).toBeGreaterThanOrEqual(barBottom - 1);
    await page.getByRole('button', { name: 'Done' }).click();
    expect(await page.evaluate(() => document.documentElement.classList.contains('note-editing'))).toBe(false);
  });

  test('the active block gets a stone-50 background and a 2px rule; others stay plain', async ({ page }) => {
    await page.goto(`/note?id=${noteId}`);
    await fontsReady(page);
    await enterEdit(page);
    const cards = page.locator('.block-card');
    const style = (i: number) => cards.nth(i).evaluate((el) => ({
      bg: getComputedStyle(el).backgroundColor,
      rule: getComputedStyle(el, '::before').borderLeftWidth,
      active: el.classList.contains('is-active'),
    }));
    // Entering edit mode focuses the anchor block's handle, so the first block alone is active.
    expect(await style(0)).toMatchObject({ bg: 'rgb(250, 250, 249)', rule: '2px', active: true });
    expect(await style(1)).toMatchObject({ bg: 'rgba(0, 0, 0, 0)', active: false });
    await cards.nth(2).locator('textarea[data-block-input]').first().focus();
    expect(await style(2)).toMatchObject({ bg: 'rgb(250, 250, 249)', rule: '2px', active: true });
    expect(await style(0)).toMatchObject({ bg: 'rgba(0, 0, 0, 0)', active: false });
    // Hover shows the same highlight only while no block holds focus.
    await cards.nth(0).hover();
    expect((await style(0)).bg).toBe('rgba(0, 0, 0, 0)');
    // Leaving every block clears the highlight.
    await page.getByRole('button', { name: 'Done' }).focus();
    await page.mouse.move(0, 0);
    expect((await style(2)).active).toBe(false);
  });

  test('forced colors: the active block is outlined and the hint line names the handles toggle', async ({ page }) => {
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await expect(page.getByTestId('note-handles-hint')).toBeHidden();
    await page.emulateMedia({ forcedColors: 'active' });
    await expect(page.getByTestId('note-handles-hint')).toBeVisible();
    await expect(page.getByTestId('note-handles-hint')).toContainText('turn on Always show block handles');
    await page.locator('.block-card').nth(2).locator('textarea[data-block-input]').first().focus();
    const outline = await page.locator('.block-card').nth(2).evaluate((el) => getComputedStyle(el).outlineStyle);
    expect(outline).toBe('solid');
  });

  test('Always show block handles: off by default, pressed state follows the stored setting', async ({ page }) => {
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const toggle = page.getByRole('button', { name: 'Always show block handles' });
    await expect(toggle).toHaveAttribute('aria-pressed', 'false');
    await expect(page.locator('.block-editor')).not.toHaveClass(/show-handles/);
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('.block-editor')).toHaveClass(/show-handles/);
    // saveNow sends the choice at once; a fresh page reads it back.
    await expect.poll(async () => (await (await page.request.get('/v1/account/settings')).json())[SETTING]).toBe(true);
    await page.reload();
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await expect(page.getByRole('button', { name: 'Always show block handles' })).toHaveAttribute('aria-pressed', 'true');
    await page.getByRole('button', { name: 'Always show block handles' }).click();
    await expect(page.getByRole('button', { name: 'Always show block handles' })).toHaveAttribute('aria-pressed', 'false');
    await expect.poll(async () => (await (await page.request.get('/v1/account/settings')).json())[SETTING]).toBe(false);
  });

  test('below sm the toggle moves into a More menu button', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 800 });
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await expect(page.getByTestId('note-handles-toggle')).toBeHidden();
    const more = page.getByRole('button', { name: 'More' });
    await expect(more).toHaveAttribute('aria-haspopup', 'menu');
    await expect(more).toHaveAttribute('aria-expanded', 'false');
    await more.press('ArrowDown');
    await expect(more).toHaveAttribute('aria-expanded', 'true');
    const item = page.getByRole('menuitemcheckbox', { name: 'Always show block handles' });
    await expect(item).toBeFocused();
    await expect(item).toHaveAttribute('aria-checked', 'false');
    await item.press('Escape');
    await expect(more).toBeFocused();
    await expect(more).toHaveAttribute('aria-expanded', 'false');
    // Pressing the item toggles the setting; put it back afterwards.
    await more.click();
    await page.getByRole('menuitemcheckbox', { name: 'Always show block handles' }).click();
    await expect(page.locator('.block-editor')).toHaveClass(/show-handles/);
    await expect(page.getByRole('menuitemcheckbox', { name: 'Always show block handles' })).toHaveAttribute('aria-checked', 'true');
    await page.getByRole('menuitemcheckbox', { name: 'Always show block handles' }).click();
    await expect(page.locator('.block-editor')).not.toHaveClass(/show-handles/);
    await expect.poll(async () => (await (await page.request.get('/v1/account/settings')).json())[SETTING]).toBe(false);
  });

  test('a body that scrolls sideways is a focusable group; one that fits is not', async ({ page, apiClient }) => {
    const wide = await apiClient.createNote({ name: 'Sheet Wide Note', ownerId: ownerGroupId });
    try {
      const cols = Array.from({ length: 14 }, (_, i) => `Heading number ${i + 1}`);
      const table = [`| ${cols.join(' | ')} |`, `| ${cols.map(() => '---').join(' | ')} |`, `| ${cols.map(() => 'a value').join(' | ')} |`].join('\n');
      await apiClient.createBlock(wide.ID, 'text', 'a', { text: table });
      await apiClient.createBlock(wide.ID, 'text', 'b', { text: 'Short.' });
      await page.setViewportSize({ width: 390, height: 800 });
      await page.goto(`/note?id=${wide.ID}`);
      await fontsReady(page);
      const bodies = page.locator('.block-card[data-block-type="text"] > .block-body');
      await expect(bodies.nth(0)).toHaveAttribute('role', 'group');
      await expect(bodies.nth(0)).toHaveAttribute('tabindex', '0');
      await expect(bodies.nth(0)).toHaveAttribute('aria-label', /Text block content, scrolls sideways/);
      await expect(bodies.nth(1)).not.toHaveAttribute('tabindex', /.*/);
      await expect(bodies.nth(1)).not.toHaveAttribute('role', /.*/);
      expect(await page.locator('.note-sheet').evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
      // A text block's editor wraps and has its own focusable scroller: no second tab stop in edit mode.
      await page.getByRole('button', { name: 'Edit Blocks' }).click();
      await expect(bodies.nth(0)).not.toHaveAttribute('role', /.*/);
    } finally {
      await apiClient.deleteNote(wide.ID);
    }
  });

  test.describe('the description belongs to the sheet', () => {
    const inside = (page: Page) => page.locator('.note-sheet [data-description-display]');
    const outside = (page: Page) => page.locator('[data-description-display]:not(.note-sheet *)');

    test('a note with no text block shows its description as the sheet first section, before the first block', async ({ page, apiClient }) => {
      const note = await apiClient.createNote({ name: 'Sheet Lead Note', description: 'Lead description text', ownerId: ownerGroupId });
      try {
        await apiClient.createBlock(note.ID, 'todos', 'a', { items: [{ id: 'x1', label: 'Only a to-do' }] });
        await page.goto(`/note?id=${note.ID}`);
        await expect(inside(page)).toContainText('Lead description text');
        await expect(outside(page)).toHaveCount(0);
        const order = await page.evaluate(() => {
          const d = document.querySelector('.note-sheet [data-description-display]')!;
          const c = document.querySelector('.note-sheet .block-card')!;
          return d.compareDocumentPosition(c) & Node.DOCUMENT_POSITION_FOLLOWING;
        });
        expect(order).toBeTruthy();
        // One surface: the description keeps no card of its own.
        expect(await page.locator('.note-sheet .description').evaluate((el) => getComputedStyle(el).borderTopWidth)).toBe('0px');

        await page.goto(`/note/text?id=${note.ID}`);
        await expect(page.getByTestId('note-sheet-description')).toContainText('Lead description text');
        await expect(page.locator('.note-sheet .block-card')).toHaveCount(1);
      } finally {
        await apiClient.deleteNote(note.ID);
      }
    });

    test('adding the first text block hides the lead description, so the seeded text shows once', async ({ page, apiClient }) => {
      const note = await apiClient.createNote({ name: 'Sheet Lead Retire Note', description: 'Seeded lead text', ownerId: ownerGroupId });
      try {
        await apiClient.createBlock(note.ID, 'todos', 'a', { items: [{ id: 'x1', label: 'Only a to-do' }] });
        await page.goto(`/note?id=${note.ID}`);
        await expect(page.getByTestId('note-sheet-description')).toBeVisible();
        await page.getByRole('button', { name: 'Edit Blocks' }).click();
        await page.getByTestId('add-block-trigger').click();
        const search = page.getByRole('dialog', { name: 'Insert block' }).getByRole('combobox');
        await search.fill('text');
        await page.keyboard.press('Enter');
        await expect(page.locator('.note-sheet .block-card')).toHaveCount(2);
        await expect(page.getByTestId('note-sheet-description')).toBeHidden();
        await expect(page.locator('.note-sheet').getByText('Seeded lead text').filter({ visible: true })).toHaveCount(1);
      } finally {
        await apiClient.deleteNote(note.ID);
      }
    });

    test('in edit mode the lead description editor keeps its Save and Cancel clear of the first block\'s gap', async ({ page, apiClient }) => {
      const note = await apiClient.createNote({ name: 'Sheet Lead Save Note', description: 'Lead to edit', ownerId: ownerGroupId });
      try {
        await apiClient.createBlock(note.ID, 'todos', 'a', { items: [{ id: 'x1', label: 'Only a to-do' }] });
        await page.goto(`/note?id=${note.ID}`);
        await page.getByRole('button', { name: 'Edit Blocks' }).click();
        await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
        await page.locator('.note-sheet [data-description-display]').dblclick();
        const lead = page.getByTestId('note-sheet-description');
        const save = lead.getByRole('button', { name: 'Save' });
        await expect(save).toBeVisible();
        // Nothing of the first card's gap strip lies over the buttons.
        for (const button of [save, lead.getByRole('button', { name: 'Cancel' })]) {
          const hit = await button.evaluate((el) => {
            const r = el.getBoundingClientRect();
            const top = document.elementFromPoint(r.left + r.width / 2, r.bottom - 2);
            return !!top && el.contains(top);
          });
          expect(hit).toBe(true);
        }
        await save.click();
        await expect(page.getByRole('dialog', { name: 'Insert block' })).toHaveCount(0);
        await expect(save).toBeHidden();
      } finally {
        await apiClient.deleteNote(note.ID);
      }
    });

    test('a note with a text block shows no description in the sheet', async ({ page }) => {
      await page.goto(`/note?id=${noteId}`);
      await expect(page.locator('.note-sheet .block-card')).not.toHaveCount(0);
      await expect(page.getByTestId('note-sheet-description')).toHaveCount(0);
    });

    test('a custom description template stays above the sheet, outside it', async ({ page, apiClient }) => {
      const res = await page.request.post('/v1/note/noteType', {
        form: { name: 'Sheet Custom Desc Type', CustomDetailDescription: '<p data-testid="custom-desc">Custom description layout</p>' },
      });
      expect(res.ok()).toBeTruthy();
      const typeId = (await res.json()).ID as number;
      const note = await apiClient.createNote({ name: 'Sheet Custom Note', description: 'Plain description', noteTypeId: typeId, ownerId: ownerGroupId });
      try {
        await apiClient.createBlock(note.ID, 'text', 'a', { text: 'A text block' });
        for (const url of [`/note?id=${note.ID}`, `/note/text?id=${note.ID}`]) {
          await page.goto(url);
          await expect(page.getByTestId('custom-desc')).toBeVisible();
          expect(await page.getByTestId('custom-desc').evaluate((el) => !!el.closest('.note-sheet'))).toBe(false);
          await expect(page.getByTestId('note-sheet-description')).toHaveCount(0);
        }
      } finally {
        await apiClient.deleteNote(note.ID);
        await apiClient.deleteNoteType(typeId);
      }
    });
  });
});
