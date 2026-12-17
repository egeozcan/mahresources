/**
 * Note editing UX, milestone 2b: the compact text-block editor
 * (docs/plans/2026-12-17-note-editing-ux.md, section 1 "Text").
 *
 * This is also the plan's go/no-go gate on the real component: the geometry tests
 * measure each fixture in view and edit mode and the numbers are recorded in
 * docs/plans/2026-12-17-note-editing-ux-gate.md. Every movement assertion compares
 * two measurements from the same browser on the same page, so a fallback font
 * shifts both sides equally.
 */
import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';
import { FIXTURES } from '../../helpers/note-text-fixtures';

const card = (page: Page, n: number) => page.locator('.block-card').nth(n - 1);
const handle = (page: Page, n: number) => card(page, n).locator('[data-block-control="menu"]');
const editorOf = (page: Page, n: number) => card(page, n).locator('.cm-content');

async function fontsReady(page: Page) {
  await page.evaluate(() => document.fonts.ready.then(() => undefined));
}

async function enterEdit(page: Page) {
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
  await page.mouse.move(0, 0);
}

/** Every block's top, and the x of the first character of each text block (the rendering in view mode, the source in edit mode). */
async function measure(page: Page) {
  return page.evaluate(() => {
    const tops: number[] = [];
    const firstX: (number | null)[] = [];
    const stages: (string | null)[] = [];
    const heights: number[] = [];
    for (const card of document.querySelectorAll('.block-card')) {
      const rect = card.getBoundingClientRect();
      tops.push(rect.top + window.scrollY);
      heights.push(rect.height);
      const text = card.querySelector('.block-text');
      stages.push(text ? text.getAttribute('data-text-stage') : null);
      let x: number | null = null;
      if (text) {
        const rendered = text.querySelector('[data-text-block-rendered]') as HTMLElement | null;
        const cm = text.querySelector('.block-text-editor:not(.is-parked) .cm-line') as HTMLElement | null;
        const root = cm ?? (rendered && getComputedStyle(rendered).display !== 'none' ? rendered : null);
        if (root) {
          const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
          let node: Node | null;
          while ((node = walker.nextNode())) {
            if ((node as Text).data.trim().length) {
              const range = document.createRange();
              const at = (node as Text).data.search(/\S/);
              range.setStart(node, at);
              range.setEnd(node, at + 1);
              x = range.getBoundingClientRect().left;
              break;
            }
          }
        }
      }
      firstX.push(x);
    }
    return { tops, firstX, stages, heights };
  });
}


/** The top of the first character of each paragraph, list item and heading: rendered elements in view mode, non-blank source lines in edit mode. */
async function lineTops(page: Page, edit: boolean) {
  return page.evaluate((isEdit) => {
    const card = document.querySelectorAll('.block-card')[1];
    const firstChar = (root: Element) => {
      const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      let node: Node | null;
      while ((node = walker.nextNode())) {
        const at = (node as Text).data.search(/\S/);
        if (at >= 0) {
          const range = document.createRange();
          range.setStart(node, at);
          range.setEnd(node, at + 1);
          return range.getBoundingClientRect().top + window.scrollY;
        }
      }
      return null;
    };
    const roots = isEdit
      ? [...card.querySelectorAll('.block-text-editor:not(.is-parked) .cm-line')].filter((l) => (l.textContent || '').trim())
      : [...card.querySelectorAll('[data-text-block-rendered] h1, [data-text-block-rendered] h2, [data-text-block-rendered] p, [data-text-block-rendered] li')];
    return roots.map(firstChar);
  }, edit);
}

test.describe('Compact text-block editor (milestone 2b)', () => {
  test.beforeEach(async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
  });

  const noteIds: number[] = [];
  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
  });

  async function noteWith(apiClient: any, texts: string[], extra: { divider?: boolean } = { divider: true }) {
    const note = await apiClient.createNote({ name: `Compact text ${Date.now()}-${noteIds.length}` });
    noteIds.push(note.ID);
    let pos = 97;
    await apiClient.createBlock(note.ID, 'heading', String.fromCharCode(pos++), { text: 'Before', level: 2 });
    for (const text of texts) {
      await apiClient.createBlock(note.ID, 'text', String.fromCharCode(pos++), { text });
    }
    if (extra.divider) await apiClient.createBlock(note.ID, 'divider', String.fromCharCode(pos++), {});
    await apiClient.createBlock(note.ID, 'text', String.fromCharCode(pos++), { text: 'A closing paragraph.' });
    return note.ID as number;
  }

  for (const name of ['B', 'D', 'F', 'G', 'G2']) {
    test(`Fixture ${name}: entering edit mode moves no block by more than 4px and the text starts at the same x`, async ({ page, apiClient }) => {
      const noteId = await noteWith(apiClient, [FIXTURES[name]]);
      await page.goto(`/note?id=${noteId}`);
      await fontsReady(page);
      const view = await measure(page);
      const viewLines = await lineTops(page, false);
      await enterEdit(page);
      await expect(editorOf(page, 2)).toBeVisible();
      await fontsReady(page);
      const edit = await measure(page);
      const editLines = await lineTops(page, true);
      // What the editor would be without the kept height: its content against the rendering.
      const natural = await page.evaluate(() => document.querySelectorAll('.block-card')[1].querySelector('.cm-content')!.getBoundingClientRect().height);
      console.log(`GATE ${name}`, JSON.stringify({ dTop: edit.tops.map((t, i) => +(t - view.tops[i]).toFixed(2)), dHeight: edit.heights[1] - view.heights[1], dX: edit.firstX[1]! - view.firstX[1]!, naturalMinusView: +(natural - view.heights[1]).toFixed(2), lines: editLines.map((t, i) => +((t ?? 0) - (viewLines[i] ?? 0)).toFixed(2)), lineCounts: [viewLines.length, editLines.length], stage: edit.stages[1] }));
      expect(edit.stages[1]).toBe('editor');
      view.tops.forEach((top, i) => expect(Math.abs(edit.tops[i] - top), `block ${i + 1} moved (fixture ${name})`).toBeLessThanOrEqual(4));
      expect(Math.abs(edit.firstX[1]! - view.firstX[1]!), 'first character x').toBeLessThanOrEqual(0.5);
      if (name === 'G2') {
        expect(editLines.length).toBe(viewLines.length);
        viewLines.forEach((top, i) => expect(Math.abs(editLines[i]! - top!), `G2 line ${i + 1}`).toBeLessThanOrEqual(4));
      }
    });
  }

  test('Fixture T: ten one-line text blocks, the tenth moves at most 0.5px', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Compact text T ${Date.now()}` });
    noteIds.push(note.ID);
    for (let i = 0; i < 10; i++) await apiClient.createBlock(note.ID, 'text', String.fromCharCode(97 + i), { text: `Line number ${i + 1} of the note.` });
    await page.goto(`/note?id=${note.ID}`);
    await fontsReady(page);
    const view = await measure(page);
    await enterEdit(page);
    await expect(editorOf(page, 10)).toBeVisible();
    await fontsReady(page);
    const edit = await measure(page);
    console.log('GATE T', JSON.stringify({ tenth: edit.tops[9] - view.tops[9] }));
    expect(Math.abs(edit.tops[9] - view.tops[9])).toBeLessThanOrEqual(0.5);
    for (let i = 0; i < 10; i++) expect(Math.abs(edit.firstX[i]! - view.firstX[i]!)).toBeLessThanOrEqual(0.5);
  });

  for (const name of ['E', 'L']) {
    test(`Fixture ${name} is held on entry: its rendering stays, no block moves by more than 4px`, async ({ page, apiClient }) => {
      const noteId = await noteWith(apiClient, [FIXTURES[name]]);
      await page.goto(`/note?id=${noteId}`);
      await fontsReady(page);
      const view = await measure(page);
      await enterEdit(page);
      await expect(card(page, 2).locator('[data-text-block-rendered]')).toHaveAttribute('tabindex', '0');
      await fontsReady(page);
      // Held (a mounted editor is parked), not swapped, and it stays that way.
      await page.waitForTimeout(500);
      const edit = await measure(page);
      console.log(`GATE ${name} held`, JSON.stringify({ stage: edit.stages[1], dTop: edit.tops.map((t, i) => +(t - view.tops[i]).toFixed(2)) }));
      expect(edit.stages[1]).toBe('held');
      await expect(card(page, 2).locator('[data-text-block-rendered]')).toBeVisible();
      await expect(card(page, 2).locator('[data-text-block-rendered]')).toHaveAttribute('role', 'group');
      await expect(card(page, 2).locator('[data-text-block-rendered]')).toHaveAccessibleName('Text block 2');
      view.tops.forEach((top, i) => expect(Math.abs(edit.tops[i] - top), `block ${i + 1} moved`).toBeLessThanOrEqual(4));
      // The parked editor is out of the tab order and the accessibility tree.
      await expect(card(page, 2).locator('.block-text-editor.is-parked')).toHaveAttribute('aria-hidden', 'true');
      await expect(card(page, 2).locator('.block-text-editor.is-parked')).toHaveJSProperty('inert', true);
    });
  }

  test('Fixture E: a click in the fenced code puts the caret in the clicked word, the block grows and the clicked line stays within 2px', async ({ page, apiClient }) => {
    const noteId = await noteWith(apiClient, [FIXTURES.E]);
    // Enough below it that the page can scroll to hold the clicked line.
    for (let i = 0; i < 15; i++) await apiClient.createBlock(noteId, 'text', `z${String.fromCharCode(97 + i)}`, { text: `Filler paragraph ${i + 1}. ${'More words. '.repeat(20)}` });
    await page.goto(`/note?id=${noteId}`);
    await fontsReady(page);
    await page.evaluate(() => window.scrollTo(0, 120));
    await enterEdit(page);
    await expect(card(page, 2).locator('[data-text-block-rendered]')).toHaveAttribute('tabindex', '0');
    await page.waitForTimeout(300);
    const before = await measure(page);
    // The word "driftwood" in the rendered fence.
    const spot = await page.evaluate(() => {
      const pre = document.querySelectorAll('.block-card')[1].querySelector('[data-text-block-rendered] pre')!;
      const walker = document.createTreeWalker(pre, NodeFilter.SHOW_TEXT);
      const node = walker.nextNode() as Text;
      const at = node.data.indexOf('driftwood') + 4;
      const range = document.createRange();
      range.setStart(node, at);
      range.setEnd(node, at + 1);
      const rect = range.getBoundingClientRect();
      return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
    });
    await page.mouse.click(spot.x, spot.y);
    await expect(editorOf(page, 2)).toBeFocused();
    const after = await page.evaluate(() => {
      const view = (document.querySelector('.block-text-editor:not(.is-parked) [data-markdown-editor]') as any)._cmView;
      const head = view.state.selection.main.head;
      const word = view.state.wordAt(head);
      const coords = view.coordsAtPos(head);
      return { word: word ? view.state.doc.sliceString(word.from, word.to) : null, y: (coords.top + coords.bottom) / 2 };
    });
    expect(after.word).toBe('driftwood');
    const grown = (await measure(page)).heights[1] - before.heights[1];
    console.log('GATE E activated', JSON.stringify({ grown, lineDelta: after.y - spot.y }));
    expect(grown).toBeGreaterThan(0);
    expect(grown).toBeLessThanOrEqual(16);
    expect(Math.abs(after.y - spot.y)).toBeLessThanOrEqual(2);
  });

  test('Fixture L: held on entry; activating it grows by the measured amount and keeps the clicked line within 2px', async ({ page, apiClient }) => {
    const noteId = await noteWith(apiClient, [FIXTURES.L]);
    await page.goto(`/note?id=${noteId}`);
    await fontsReady(page);
    await enterEdit(page);
    await expect(card(page, 2).locator('[data-text-block-rendered]')).toHaveAttribute('tabindex', '0');
    await page.waitForTimeout(300);
    const before = await measure(page);
    const spot = await page.evaluate(() => {
      const p = document.querySelectorAll('.block-card')[1].querySelectorAll('[data-text-block-rendered] p')[1];
      const range = document.createRange();
      const node = p.firstChild as Text;
      range.setStart(node, 4);
      range.setEnd(node, 5);
      const rect = range.getBoundingClientRect();
      return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
    });
    await page.mouse.click(spot.x, spot.y);
    await expect(editorOf(page, 2)).toBeFocused();
    const y = await page.evaluate(() => {
      const view = (document.querySelector('.block-text-editor:not(.is-parked) [data-markdown-editor]') as any)._cmView;
      const coords = view.coordsAtPos(view.state.selection.main.head);
      return (coords.top + coords.bottom) / 2;
    });
    const grown = (await measure(page)).heights[1] - before.heights[1];
    console.log('GATE L activated', JSON.stringify({ grown, lineDelta: y - spot.y }));
    expect(grown).toBeGreaterThan(0);
    // The prototype measured +56px at this width, in a fallback font; the app's IBM Plex Sans wraps the source's long URLs onto one more line (the gate file has the evidence). Pinned at the measured value plus 2px.
    expect(grown).toBeLessThanOrEqual(84 + 2);
    expect(Math.abs(y - spot.y)).toBeLessThanOrEqual(2);
  });

  // Fixture F is held at a 500px viewport (a 418px text column) and swapped in at 600px (518px).
  test('a held block that fits once the card widens is swapped in, with no activation', async ({ page, apiClient }) => {
    const noteId = await noteWith(apiClient, [FIXTURES.F]);
    await page.setViewportSize({ width: 500, height: 800 });
    await page.goto(`/note?id=${noteId}`);
    await fontsReady(page);
    await enterEdit(page);
    const stage = () => card(page, 2).locator('.block-text').getAttribute('data-text-stage');
    await expect.poll(stage).toBe('held');
    await page.waitForTimeout(300);
    expect(await stage()).toBe('held');
    await page.setViewportSize({ width: 600, height: 800 });
    await expect.poll(stage).toBe('editor');
    await expect(editorOf(page, 2)).toBeVisible();
    await expect(card(page, 2).locator('.block-text-editor.is-parked')).toHaveCount(0);
  });

  test('narrowing the window so the block would not fit leaves an active editor as an editor', async ({ page, apiClient }) => {
    const noteId = await noteWith(apiClient, [FIXTURES.F]);
    await page.setViewportSize({ width: 600, height: 800 });
    await page.goto(`/note?id=${noteId}`);
    await fontsReady(page);
    await enterEdit(page);
    const stage = () => card(page, 2).locator('.block-text').getAttribute('data-text-stage');
    await expect.poll(stage).toBe('editor');
    await editorOf(page, 2).click();
    await expect(editorOf(page, 2)).toBeFocused();
    await page.keyboard.type('kept ');
    await page.setViewportSize({ width: 500, height: 800 });
    // The same width held this block when it was entered cold: a block being edited is not swapped back.
    await page.waitForTimeout(500);
    expect(await stage()).toBe('editor');
    await expect(editorOf(page, 2)).toBeFocused();
    await expect(editorOf(page, 2)).toContainText('kept');
    await expect(card(page, 2).locator('[data-text-block-rendered]')).toBeHidden();
  });

  test('while the editor chunk is held the rendering stays, aria-busy; a click swaps in the plain textarea and nothing typed is lost', async ({ page, apiClient }) => {
    const noteId = await noteWith(apiClient, [FIXTURES.B]);
    await page.goto(`/note?id=${noteId}`);
    await fontsReady(page);
    const view = await measure(page);
    const releases: (() => void)[] = [];
    let holding = true;
    await page.route('**/public/dist/assets/*.js', (route) => {
      if (holding) releases.push(() => route.continue());
      else route.continue();
    });
    await enterEdit(page);
    const rendering = card(page, 2).locator('[data-text-block-rendered]');
    await expect(rendering).toHaveAttribute('aria-busy', 'true');
    await expect(rendering).toBeVisible();
    await page.waitForTimeout(300);
    const held = await measure(page);
    view.tops.forEach((top, i) => expect(Math.abs(held.tops[i] - top), `block ${i + 1} moved while loading`).toBeLessThanOrEqual(4));
    // A click on the rendering during the wait: today's textarea, focused.
    await rendering.click({ position: { x: 20, y: 10 } });
    const textarea = card(page, 2).locator('textarea');
    await expect(textarea).toBeVisible();
    await expect(textarea).toBeFocused();
    await page.keyboard.type('abc');
    await page.keyboard.insertText(' pasted');
    await expect(textarea).toHaveValue(/^abc pasted/);
    // Release the chunk: CodeMirror mounts from the textarea's value and keeps focus.
    holding = false;
    releases.forEach((release) => release());
    await expect(editorOf(page, 2)).toBeFocused();
    await expect(editorOf(page, 2)).toContainText('abc pasted');
    await expect(textarea).toBeHidden();
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
    const blocks = await apiClient.getBlocks(noteId);
    const text = blocks.find((b: any) => b.type === 'text' && /abc pasted/.test(b.content.text));
    expect(text, 'the typed text is saved').toBeTruthy();
  });

  test('a long note mounts only the editors near the reader; Tab into a deferred block mounts it with the caret at its start', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Compact text lazy ${Date.now()}` });
    noteIds.push(note.ID);
    for (let i = 0; i < 100; i++) {
      await apiClient.createBlock(note.ID, 'text', `${String.fromCharCode(97 + Math.floor(i / 26))}${String.fromCharCode(97 + (i % 26))}`, { text: `Block ${i + 1}: ${'words '.repeat(30)}\n\nA second paragraph of block ${i + 1}.` });
    }
    await page.goto(`/note?id=${note.ID}`);
    await fontsReady(page);
    const started = Date.now();
    await enterEdit(page);
    await expect(handle(page, 100)).toBeAttached();
    console.log('GATE 100-block entry ms', Date.now() - started);
    expect(Date.now() - started).toBeLessThan(3000);
    await expect(editorOf(page, 1)).toBeVisible();
    const mounted = await page.locator('.block-text-editor').count();
    expect(mounted).toBeGreaterThan(0);
    expect(mounted).toBeLessThan(30);
    // The last block waits as its rendering: one tab stop, named, display-only.
    const last = card(page, 100).locator('[data-text-block-rendered]');
    await expect(last).toHaveAttribute('tabindex', '0');
    await expect(last).toHaveAttribute('role', 'group');
    await expect(last).toHaveAccessibleName('Text block 100');
    await expect(card(page, 100).locator('.block-text-editor')).toHaveCount(0);
    // Tab from the one before it.
    await card(page, 99).locator('[data-text-block-rendered]').focus();
    await expect(editorOf(page, 99)).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(editorOf(page, 100)).toBeFocused();
    const head = await page.evaluate(() => {
      const cards = document.querySelectorAll('.block-card');
      const view = (cards[99].querySelector('[data-markdown-editor]') as any)._cmView;
      return view.state.selection.main.head;
    });
    expect(head).toBe(0);
    // Reaching the last block mounted it, and it is the editor that shows.
    expect(await card(page, 100).locator('.block-text-editor:not(.is-parked)').count()).toBe(1);
  });

  test('a 400-line block lays out like its rendering and scrolls without the page jumping', async ({ page, apiClient }) => {
    const lines = Array.from({ length: 400 }, (_, i) => `- item ${i + 1} of the long list`).join('\n');
    const noteId = await noteWith(apiClient, [lines]);
    await page.goto(`/note?id=${noteId}`);
    await fontsReady(page);
    const view = await measure(page);
    await enterEdit(page);
    await expect(editorOf(page, 2)).toBeVisible();
    await fontsReady(page);
    await page.waitForTimeout(300);
    const edit = await measure(page);
    console.log('GATE 400 lines', JSON.stringify({ dTop: edit.tops.map((t, i) => +(t - view.tops[i]).toFixed(2)), dHeight: edit.heights[1] - view.heights[1], stage: edit.stages[1] }));
    view.tops.forEach((top, i) => expect(Math.abs(edit.tops[i] - top), `block ${i + 1} moved`).toBeLessThanOrEqual(4));
    // Scroll through the block: its height and the block below it stay put.
    for (const y of [3000, 6000, 9000, 0]) {
      await page.evaluate((to) => window.scrollTo(0, to), y);
      await page.waitForTimeout(150);
    }
    const again = await measure(page);
    expect(Math.abs(again.heights[1] - edit.heights[1])).toBeLessThanOrEqual(4);
    expect(Math.abs(again.tops[3] - edit.tops[3])).toBeLessThanOrEqual(4);
    // The page scrolls, not the editor.
    expect(await page.evaluate(() => {
      const scroller = document.querySelector('.block-text-editor .cm-scroller') as HTMLElement;
      return scroller.scrollHeight - scroller.clientHeight;
    })).toBeLessThanOrEqual(1);
  });

  test('one Tab leaves a compact editor for the next block', async ({ page, apiClient }) => {
    const noteId = await noteWith(apiClient, ['first block', 'second block'], { divider: false });
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await expect(editorOf(page, 3)).toBeVisible();
    await editorOf(page, 2).click();
    await expect(editorOf(page, 2)).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(editorOf(page, 3)).toBeFocused();
    // The editor has no scroller tab stop.
    expect(await card(page, 2).locator('.cm-scroller').getAttribute('tabindex')).not.toBe('0');
  });

  test('the arrow keys cross between a heading and a text block, both ways', async ({ page, apiClient }) => {
    const noteId = await noteWith(apiClient, ['Some text in the block'], { divider: false });
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await expect(editorOf(page, 2)).toBeVisible();
    // Heading, ArrowDown: the text block's caret is at its start.
    await card(page, 1).locator('textarea').focus();
    await page.keyboard.press('ArrowDown');
    await expect(editorOf(page, 2)).toBeFocused();
    const head = () => page.evaluate(() => (document.querySelector('.block-text-editor:not(.is-parked) [data-markdown-editor]') as any)._cmView.state.selection.main.head);
    expect(await head()).toBe(0);
    // Mid-line in the text block, ArrowDown crosses on to the next block (its last visual line).
    await page.keyboard.press('End');
    await page.keyboard.press('ArrowDown');
    await expect(editorOf(page, 3)).toBeFocused();
    // ArrowUp from the last text block's first line goes back, caret at the end of the one above.
    await page.keyboard.press('ArrowUp');
    await expect(editorOf(page, 2)).toBeFocused();
    expect(await head()).toBe('Some text in the block'.length);
    // Up again from the first line of the text block: the heading's field, caret at its end.
    await page.keyboard.press('ArrowUp');
    await expect(card(page, 1).locator('textarea')).toBeFocused();
    expect(await card(page, 1).locator('textarea').evaluate((el: HTMLTextAreaElement) => el.selectionStart)).toBe('Before'.length);
  });

  test('Escape goes to the handle only with an empty selection and no open completion', async ({ page, apiClient }) => {
    const noteId = await noteWith(apiClient, ['select me'], { divider: false });
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    const editor = editorOf(page, 2);
    await editor.click();
    await page.keyboard.press('ControlOrMeta+a');
    await page.keyboard.press('Escape');
    // The selection collapses first.
    await expect(editor).toBeFocused();
    expect(await page.evaluate(() => (document.querySelector('.block-text-editor:not(.is-parked) [data-markdown-editor]') as any)._cmView.state.selection.main.empty)).toBe(true);
    // An open completion closes first.
    await page.keyboard.press('End');
    await page.keyboard.type(' [mrq');
    await expect(page.getByRole('option', { name: /^mrql/ })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('option', { name: /^mrql/ })).toHaveCount(0);
    await expect(editor).toBeFocused();
    // Then Escape reaches the block's handle.
    await page.keyboard.press('Escape');
    await expect(handle(page, 2)).toBeFocused();
  });

  // More text shapes for the gate: some have sources taller than their renderings, and
  // those are held, so on entry every one of them moves at most 4px.
  const MORE: Record<string, string> = {
    nested: '- Pack\n  - Boots\n  - Rain jacket\n- Book\n  - Hotel\n  - Car\n\nThen go.',
    tasks: '- [ ] Book the hotel\n- [x] Pack hiking gear\n- [ ] Download offline maps',
    image: 'Before the picture.\n\n![A small logo](/public/favicon/android-icon-144x144.png)\n\nAfter the picture.',
    table: '| Day | Plan |\n| --- | --- |\n| Fri | Fly out |\n| Sat | Drive the coast road |\n| Sun | Rest |',
    links: 'Read [the booking](https://example.com/bookings/2026/12/coastal-cabin-reservation-confirmation?ref=ABCDEF123456&lang=en) and [the timetable](https://example.com/ferries/timetable/winter-2026/harbour-office/parking-permit?lang=en) today.',
    mrql: "[mrql query='type = note' scope=\"global\" limit=\"5\"]",
  };
  for (const [name, text] of Object.entries(MORE)) {
    test(`more fixtures: ${name} moves no block by more than 4px on entering edit mode`, async ({ page, apiClient }) => {
      const noteId = await noteWith(apiClient, [text]);
      await page.goto(`/note?id=${noteId}`);
      await fontsReady(page);
      const view = await measure(page);
      await enterEdit(page);
      await fontsReady(page);
      await page.waitForTimeout(600);
      const edit = await measure(page);
      console.log(`GATE more ${name}`, JSON.stringify({ stage: edit.stages[1], dTop: edit.tops.map((t, i) => +(t - view.tops[i]).toFixed(2)), dX: edit.firstX[1] == null || view.firstX[1] == null ? null : +(edit.firstX[1] - view.firstX[1]).toFixed(2) }));
      view.tops.forEach((top, i) => expect(Math.abs(edit.tops[i] - top), `block ${i + 1} moved`).toBeLessThanOrEqual(4));
    });
  }

  test('a short source in a tall kept box shows a caption; the height is released on blur, never while typing', async ({ page, apiClient }) => {
    const noteId = await noteWith(apiClient, [MORE.mrql, 'Another block']);
    await page.goto(`/note?id=${noteId}`);
    await fontsReady(page);
    await expect.poll(async () => (await measure(page)).heights[1]).toBeGreaterThan(100);
    const view = await measure(page);
    await enterEdit(page);
    await expect(editorOf(page, 2)).toBeVisible();
    const edit = await measure(page);
    expect(Math.abs(edit.heights[1] - view.heights[1])).toBeLessThanOrEqual(4);
    await expect(card(page, 2).locator('[data-text-caption]')).toBeVisible();
    // Typing keeps the height.
    await editorOf(page, 2).click();
    await page.keyboard.press('End');
    await page.keyboard.type(' more');
    expect(Math.abs((await measure(page)).heights[1] - view.heights[1])).toBeLessThanOrEqual(4);
    // Focus leaving the block releases it: the block shrinks to its source.
    await editorOf(page, 3).click();
    await expect.poll(async () => (await measure(page)).heights[1]).toBeLessThan(view.heights[1] - 50);
    await expect(card(page, 2).locator('[data-text-caption]')).toBeHidden();
  });

  test('entering edit mode keeps the block the reader is looking at where it is on screen', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Compact text anchor ${Date.now()}` });
    noteIds.push(note.ID);
    for (let i = 0; i < 60; i++) {
      await apiClient.createBlock(note.ID, 'text', `${String.fromCharCode(97 + Math.floor(i / 26))}${String.fromCharCode(97 + (i % 26))}`, {
        text: i % 7 === 0 ? FIXTURES.G2 : i % 5 === 0 ? FIXTURES.E : `Paragraph ${i + 1}. ${'Some more words in it. '.repeat(8)}`,
      });
    }
    await page.goto(`/note?id=${note.ID}`);
    await fontsReady(page);
    await page.evaluate(() => window.scrollTo(0, 5000));
    await page.waitForTimeout(100);
    await page.getByRole('button', { name: 'Edit Blocks' }).evaluate((el: HTMLElement) => el.click());
    await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
    const anchor = page.locator('[data-block-anchor]');
    await expect(anchor).toHaveCount(1);
    const before = await anchor.evaluate((el) => el.getBoundingClientRect().top);
    // Entry and every swap that follows (fonts, measuring) hold the anchor.
    await page.waitForTimeout(1000);
    const after = await anchor.evaluate((el) => el.getBoundingClientRect().top);
    expect(Math.abs(after - before)).toBeLessThanOrEqual(2);
  });

  test('arrows and the block menu reach a block that is far away and has no editor yet', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: `Compact text far ${Date.now()}` });
    noteIds.push(note.ID);
    for (let i = 0; i < 100; i++) {
      await apiClient.createBlock(note.ID, 'text', `${String.fromCharCode(97 + Math.floor(i / 26))}${String.fromCharCode(97 + (i % 26))}`, { text: `Block ${i + 1}: ${'words '.repeat(30)}` });
    }
    await page.goto(`/note?id=${note.ID}`);
    await fontsReady(page);
    await enterEdit(page);
    await expect(card(page, 90).locator('.block-text-editor')).toHaveCount(0);
    // ArrowDown from the block above reaches it with the caret at its start.
    await card(page, 89).locator('[data-text-block-rendered]').focus();
    await expect(editorOf(page, 89)).toBeFocused();
    await page.keyboard.press('ControlOrMeta+End');
    await page.keyboard.press('ArrowDown');
    await expect(editorOf(page, 90)).toBeFocused();
    expect(await page.evaluate(() => (document.querySelectorAll('.block-card')[89].querySelector('[data-markdown-editor]') as any)._cmView.state.selection.main.head)).toBe(0);
    // The block menu's "Edit block" does the same for another far block.
    await expect(card(page, 20).locator('.block-text-editor')).toHaveCount(0);
    await handle(page, 20).evaluate((el: HTMLElement) => el.focus({ preventScroll: true }));
    await page.keyboard.press('Enter');
    await card(page, 20).getByRole('menuitem', { name: /Edit block/ }).click();
    await expect(editorOf(page, 20)).toBeFocused();
  });

  test('a compact editor and a description editor keep their own metrics', async ({ page, apiClient }) => {
    const noteId = await noteWith(apiClient, ['Some text']);
    await page.goto(`/note?id=${noteId}`);
    await enterEdit(page);
    await expect(editorOf(page, 2)).toBeVisible();
    const compact = await card(page, 2).locator('.cm-editor').evaluate((el) => {
      const cs = getComputedStyle(el);
      return { min: cs.minHeight, max: cs.maxHeight, size: cs.fontSize };
    });
    expect(compact).toEqual({ min: '0px', max: 'none', size: '16px' });
    await page.goto('/note/new');
    const description = await page.locator('[data-markdown-editor] .cm-editor').first().evaluate((el) => {
      const cs = getComputedStyle(el);
      return { min: cs.minHeight, max: cs.maxHeight, size: cs.fontSize };
    });
    expect(description.size).toBe('14px');
    expect(description.min).toBe('144px');
    expect(description.max).not.toBe('none');
  });
});
