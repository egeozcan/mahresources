/**
 * The compact text-block editor in Firefox and WebKit
 * (docs/plans/2026-12-17-note-editing-ux.md, section 1 "Text", the milestone 1 gate
 * repeated on the real component): entering edit mode moves no block by more than
 * 4px in each engine, and the text of a swapped-in editor starts at the same x.
 * Runs only under the `engines` project (PW_ENGINES=1); the default project ignores
 * it. The spec launches each engine itself.
 */
import { firefox, webkit, type Browser, type BrowserType, type Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';
import { FIXTURES } from '../../helpers/note-text-fixtures';

test.describe.configure({ mode: 'serial' });

const ENGINES: Array<[string, BrowserType]> = [['firefox', firefox], ['webkit', webkit]];

async function measure(page: Page) {
  return page.evaluate(() => ({
    tops: [...document.querySelectorAll('.block-card')].map((c) => c.getBoundingClientRect().top + window.scrollY),
    stage: document.querySelectorAll('.block-card')[1].querySelector('.block-text')!.getAttribute('data-text-stage'),
    firstX: (() => {
      const root = document.querySelectorAll('.block-card')[1].querySelector('.block-text-editor:not(.is-parked) .cm-line, [data-text-block-rendered]:not([style*="none"])')!;
      const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      let node: Node | null;
      while ((node = walker.nextNode())) {
        const at = (node as Text).data.search(/\S/);
        if (at >= 0) {
          const range = document.createRange();
          range.setStart(node, at);
          range.setEnd(node, at + 1);
          return range.getBoundingClientRect().left;
        }
      }
      return null;
    })(),
  }));
}

for (const [engine, type] of ENGINES) {
  test.describe(engine, () => {
    let browser: Browser;
    test.beforeAll(async () => { browser = await type.launch(); });
    test.afterAll(async () => { await browser?.close(); });

    for (const name of ['B', 'D', 'F', 'G', 'G2', 'E', 'L']) {
      test(`Fixture ${name} moves no block by more than 4px on entering edit mode`, async ({ apiClient, baseURL }) => {
        const note = await apiClient.createNote({ name: `Engines text ${engine} ${name} ${Date.now()}` });
        await apiClient.createBlock(note.ID, 'heading', 'a', { text: 'Before', level: 2 });
        await apiClient.createBlock(note.ID, 'text', 'b', { text: FIXTURES[name] });
        await apiClient.createBlock(note.ID, 'divider', 'c', {});
        await apiClient.createBlock(note.ID, 'text', 'd', { text: 'A closing paragraph.' });
        const context = await browser.newContext({ baseURL, viewport: { width: 1280, height: 800 } });
        const page = await context.newPage();
        await page.goto(`/note?id=${note.ID}`);
        await page.evaluate(() => document.fonts.ready.then(() => undefined));
        const view = await measure(page);
        await page.getByRole('button', { name: 'Edit Blocks' }).click();
        await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
        await page.mouse.move(0, 0);
        await page.waitForTimeout(800);
        const edit = await measure(page);
        console.log(`GATE ${engine} ${name}`, JSON.stringify({ stage: edit.stage, dTop: edit.tops.map((t, i) => +(t - view.tops[i]).toFixed(2)), dX: edit.firstX! - view.firstX! }));
        view.tops.forEach((top, i) => expect(Math.abs(edit.tops[i] - top), `block ${i + 1} moved`).toBeLessThanOrEqual(4));
        if (edit.stage === 'editor') expect(Math.abs(edit.firstX! - view.firstX!)).toBeLessThanOrEqual(0.5);
        await context.close();
        await apiClient.deleteNote(note.ID);
      });
    }
  });
}
