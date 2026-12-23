/**
 * Note editing UX, milestone 1c: widget blocks show their view in edit mode until
 * they are worked on (docs/plans/2026-12-17-note-editing-ux.md, section 1).
 */
import type { Locator, Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';
import { blockCard, editBlock } from '../../helpers/block-actions';

const WORKBOOK = {
  format: 'y11n-workbook',
  version: 1,
  sheets: [{
    id: 's1', name: 'Sheet1', rows: 3, cols: 2,
    cells: { '0:0': { rawValue: 'pear' }, '1:0': { rawValue: 'fig' }, '2:0': { rawValue: 'kiwi' } },
    filter: { range: { start: { row: 0, col: 0 }, end: { row: 2, col: 0 } }, columns: [] },
  }],
};

const byType = (page: Page, type: string) => page.locator(`.block-card[data-block-type="${type}"]`).first();
const pill = (card: Locator) => card.locator('[data-block-edit-pill]');
const SEARCH = 'input[placeholder="Search queries..."]';

async function enterEdit(page: Page) {
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
}

async function settle(page: Page) {
  await page.evaluate(() => new Promise<void>((r) => requestAnimationFrame(() => requestAnimationFrame(() => r()))));
}

test.describe('Widget blocks show their view until worked on (milestone 1c)', () => {
  const noteIds: number[] = [];
  test.use({ viewport: { width: 1280, height: 800 } });

  test.beforeAll(async ({ apiClient }) => {
    await apiClient.enablePlugin('test-blocks').catch(() => {});
  });
  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
  });

  /** Table, calendar, gallery, references, spreadsheet, counter plugin, then a heading and two text blocks. */
  async function makeNote(apiClient: any) {
    const note = await apiClient.createNote({ name: `Widgets ${Date.now()}-${noteIds.length}` });
    noteIds.push(note.ID);
    const id = note.ID as number;
    // The widgets come first: until the edit views land (milestone 2) a text block grows on entry.
    await apiClient.createBlock(id, 'table', 'c', {
      columns: [{ id: 'c1', label: 'Name' }], rows: [{ id: 'r1', c1: 'Alpha' }, { id: 'r2', c1: 'Beta' }],
    });
    await apiClient.createBlock(id, 'calendar', 'd', {
      calendars: [{ id: 'cal1', name: 'Cal', color: '#3b82f6', source: { type: 'url', url: 'https://example.com/widgets.ics' } }],
    });
    await apiClient.createBlock(id, 'gallery', 'e', { resourceIds: [] });
    await apiClient.createBlock(id, 'references', 'f', { groupIds: [] });
    await apiClient.createBlock(id, 'spreadsheet', 'g', WORKBOOK);
    await apiClient.createBlock(id, 'plugin:test-blocks:counter', 'h', { label: 'Count me' });
    await apiClient.createBlock(id, 'heading', 'ia', { text: 'Overview', level: 2 });
    await apiClient.createBlock(id, 'text', 'ib', { text: 'Intro paragraph.' });
    await apiClient.createBlock(id, 'text', 'ic', { text: 'Closing paragraph.' });
    return id;
  }

  async function open(page: Page, apiClient: any) {
    // The calendar's own events fetch would leave the test: answer it with none.
    await page.route('**/v1/note/block/calendar/events*', (route) => route.fulfill({ status: 200, contentType: 'application/json', body: '{"events":[],"calendars":[],"errors":[]}' }));
    const id = await makeNote(apiClient);
    await page.goto(`/note?id=${id}`);
    await expect(page.locator('[data-testid="counter-view"]')).toBeVisible();
    await expect(page.locator('[data-spreadsheet-host] [role="grid"]')).toBeVisible();
    await settle(page);
    return id;
  }

  test('entering edit mode changes no widget block\'s box, and adds no spreadsheet toolbar', async ({ page, apiClient }) => {
    await open(page, apiClient);
    const types = ['table', 'calendar', 'gallery', 'references', 'spreadsheet', 'plugin:test-blocks:counter'];
    const boxes = async () => Promise.all(types.map(async (t) => {
      const body = byType(page, t).locator('.block-body');
      return body.boundingBox();
    }));
    const before = await boxes();
    await enterEdit(page);
    await settle(page);
    const after = await boxes();
    types.forEach((t, i) => {
      for (const k of ['x', 'y', 'width', 'height'] as const) {
        expect(Math.abs(after[i]![k] - before[i]![k]), `${t} ${k}`).toBeLessThanOrEqual(0.5);
      }
    });
    await expect(page.locator('[data-spreadsheet-host] y11n-toolbar')).toHaveCount(0);
    // Still the views: no widget's edit UI is showing.
    await expect(page.locator('input[placeholder="Column label"]')).toHaveCount(0);
    await expect(page.locator('[data-testid="counter-edit"]')).toHaveCount(0);
    await expect(page.getByRole('button', { name: '+ Select Resources' })).toHaveCount(0);
  });

  test('clicking a table shows its edit UI and keeps its top on screen', async ({ page, apiClient }) => {
    await open(page, apiClient);
    await enterEdit(page);
    const card = byType(page, 'table');
    await card.scrollIntoViewIfNeeded();
    await page.evaluate(() => window.scrollBy(0, 0));
    const body = card.locator('.block-body');
    const top = async () => (await card.boundingBox())!.y;
    const before = await top();
    await body.locator('tbody td').first().click();
    await expect(page.locator('input[placeholder="Column label"]').first()).toBeVisible();
    await settle(page);
    expect(Math.abs((await top()) - before)).toBeLessThanOrEqual(2);
    await expect(pill(card)).toBeHidden();
  });

  test('a table edited, left for another block and come back to, still shows its edit', async ({ page, apiClient }) => {
    await open(page, apiClient);
    await enterEdit(page);
    const table = byType(page, 'table');
    const cell = table.locator('input[placeholder="Name"]').first();
    await editBlock(page, table, cell);
    const saved = page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes('/v1/note/block?id='));
    await cell.fill('Alpha two');
    await saved;
    // Another block becomes current: once its save has settled the table goes back to its view.
    await byType(page, 'text').locator('.cm-content').first().click();
    await expect(table.locator('input[placeholder="Name"]')).toHaveCount(0);
    await expect(table.locator('tbody')).toContainText('Alpha two');
    await editBlock(page, table, table.locator('input[placeholder="Name"]').first());
    await expect(table.locator('input[placeholder="Name"]').first()).toHaveValue('Alpha two');
  });

  test('a table whose save is failing stays open when another block becomes current', async ({ page, apiClient }) => {
    await page.clock.install();
    await open(page, apiClient);
    await enterEdit(page);
    const table = byType(page, 'table');
    await editBlock(page, table, table.locator('input[placeholder="Column label"]').first());
    await page.route('**/v1/note/block?id=*', (route) => (route.request().method() === 'PUT' ? route.fulfill({ status: 500, body: '{"error":"disk full"}', contentType: 'application/json' }) : route.continue()));
    await table.locator('input[placeholder="Column label"]').first().fill('Renamed');
    // A 500 is retried after 2s and 10s before it shows. Each wait starts only once the failed
    // PUT has been answered, so the clock keeps moving until both have run out.
    await expect(async () => {
      await page.clock.runFor(5000);
      await expect(page.locator('.block-editor [data-block-save-error]').first()).toContainText('disk full', { timeout: 250 });
    }).toPass();
    await byType(page, 'text').locator('.cm-content').first().click();
    await settle(page);
    await expect(table.locator('input[placeholder="Column label"]').first()).toHaveValue('Renamed');
  });

  test('calendar month navigation in edit mode does not activate the block', async ({ page, apiClient }) => {
    await open(page, apiClient);
    await enterEdit(page);
    const cal = byType(page, 'calendar');
    const title = cal.locator('h3, h4, [aria-live]').first();
    await cal.locator('button[title="Next"]').click();
    await cal.locator('button[title="Previous"]').click();
    await settle(page);
    await expect(pill(cal)).toBeAttached();
    expect(await pill(cal).evaluate((el) => getComputedStyle(el).display)).not.toBe('none');
    await expect(cal.locator('input[placeholder*="ICS calendar URL"]')).toHaveCount(0);
    void title;
  });

  test('the Edit pill is clip-hidden at rest, drawn in the gap above on focus, and Enter activates it', async ({ page, apiClient }) => {
    await open(page, apiClient);
    await enterEdit(page);
    const card = byType(page, 'references');
    const edit = pill(card);
    await expect(edit).toHaveAccessibleName(/^Edit references block \d+$/);
    await page.mouse.move(2, 2);
    const cardBox = (await card.boundingBox())!;
    const rest = (await edit.boundingBox())!;
    expect(rest.width).toBeLessThanOrEqual(1.5);
    expect(rest.y).toBeGreaterThanOrEqual(cardBox.y - 24 - 0.5);
    expect(rest.y + rest.height).toBeLessThanOrEqual(cardBox.y + 0.5);

    await edit.focus();
    await settle(page);
    const drawn = (await edit.boundingBox())!;
    const cardNow = (await card.boundingBox())!;
    expect(drawn.height).toBeGreaterThanOrEqual(23.5);
    expect(Math.abs(drawn.height - 24)).toBeLessThanOrEqual(0.5);
    expect(Math.abs(drawn.y + drawn.height - cardNow.y)).toBeLessThanOrEqual(1);
    expect(Math.abs(drawn.x + drawn.width - (cardNow.x + cardNow.width))).toBeLessThanOrEqual(1);
    // Focus alone changes nothing.
    await settle(page);
    await expect(card.getByRole('button', { name: '+ Select Groups' })).toHaveCount(0);
    expect(Math.abs((await card.boundingBox())!.y - cardNow.y)).toBeLessThanOrEqual(0.5);

    await page.keyboard.press('Enter');
    await expect(card.getByRole('button', { name: '+ Select Groups' })).toBeVisible();
    await expect(edit).toBeHidden();
    // Focus moved into the edit UI.
    await expect(card.locator(':focus')).toHaveCount(1);
  });

  test('hovering a widget in edit mode draws its Edit pill', async ({ page, apiClient }) => {
    await open(page, apiClient);
    await enterEdit(page);
    const card = byType(page, 'gallery');
    await card.hover();
    const box = (await pill(card).boundingBox())!;
    expect(box.height).toBeGreaterThanOrEqual(23.5);
    await expect(pill(card)).toHaveText('Edit gallery');
  });

  test('the block menu\'s Edit block activates a widget', async ({ page, apiClient }) => {
    await open(page, apiClient);
    await enterEdit(page);
    const card = byType(page, 'gallery');
    await card.hover();
    await card.locator('[data-block-control="menu"]').click();
    await card.getByRole('menuitem', { name: /^Edit block/ }).click();
    await expect(card.getByRole('button', { name: '+ Select Resources' })).toBeVisible();
    await expect(card.getByRole('button', { name: '+ Select Resources' })).toBeFocused();
  });

  test('a block just inserted is already active', async ({ page, apiClient }) => {
    await open(page, apiClient);
    await enterEdit(page);
    await page.getByTestId('add-block-trigger').click();
    await page.getByRole('option', { name: /References/ }).click();
    const cards = page.locator('.block-card[data-block-type="references"]');
    await expect(cards.last().getByRole('button', { name: '+ Select Groups' })).toBeVisible();
    await expect(pill(cards.last())).toBeHidden();
  });

  test('no block moves under the pointer when a text block is clicked after a tall table', async ({ page, apiClient }) => {
    await open(page, apiClient);
    await enterEdit(page);
    const table = byType(page, 'table');
    await editBlock(page, table, table.locator(SEARCH));
    const text = page.locator('.block-card[data-block-type="text"]').last();
    await text.scrollIntoViewIfNeeded();
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    await settle(page);
    const tops: number[] = [];
    await page.exposeFunction('noteTop', (v: number) => tops.push(v));
    const target = text.locator('.cm-content');
    const box = (await target.boundingBox())!;
    const before = (await text.boundingBox())!.y;
    await page.mouse.move(box.x + 10, box.y + box.height / 2);
    await page.mouse.down();
    await settle(page);
    // The press alone moved nothing.
    expect(Math.abs((await text.boundingBox())!.y - before)).toBeLessThanOrEqual(0.5);
    await page.mouse.up();
    await expect(table.locator(SEARCH)).toHaveCount(0);
    await settle(page);
    expect(Math.abs((await text.boundingBox())!.y - before)).toBeLessThanOrEqual(2);
    await expect(text.locator('.cm-content')).toBeFocused();
  });

  test.describe('spreadsheet', () => {
    test('has no toolbar on entry, a toolbar on activation, and Done still flushes its edit', async ({ page, apiClient }) => {
      const id = await open(page, apiClient);
      const blocks = await apiClient.getBlocks(id);
      const sheetId = blocks.find((b: any) => b.type === 'spreadsheet')!.id;
      await enterEdit(page);
      const sheet = byType(page, 'spreadsheet');
      await expect(page.locator('[data-spreadsheet-host] y11n-toolbar')).toHaveCount(0);
      await editBlock(page, sheet, page.locator('[data-spreadsheet-host] y11n-toolbar'));
      // The grid is editable: type into a cell, then Done flushes it through the leave hook.
      const cell = sheet.locator('[data-row="1"][data-col="1"]');
      await cell.click();
      await page.keyboard.type('zz');
      await page.keyboard.press('Enter');
      await page.getByRole('button', { name: 'Done' }).click();
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      await expect.poll(async () => JSON.stringify((await apiClient.getBlock(sheetId)).content)).toContain('zz');
      await expect(page.locator('[data-spreadsheet-host] y11n-toolbar')).toHaveCount(0);
    });

    test('toolbar leaves when another block becomes current, and the grid keeps its edit', async ({ page, apiClient }) => {
      await open(page, apiClient);
      await enterEdit(page);
      const sheet = byType(page, 'spreadsheet');
      await editBlock(page, sheet, page.locator('[data-spreadsheet-host] y11n-toolbar'));
      await byType(page, 'text').locator('.cm-content').first().click();
      await expect(page.locator('[data-spreadsheet-host] y11n-toolbar')).toHaveCount(0);
      await expect(sheet.locator('[role="grid"]')).toBeVisible();
    });

    test('a filter applied while viewing is reloaded on entry, and only then', async ({ page, apiClient }) => {
      await open(page, apiClient);
      const sheet = byType(page, 'spreadsheet');
      const grid = sheet.locator('y11n-spreadsheet');
      // No view-time change: entering moves nothing and shows every row.
      const before = (await sheet.boundingBox())!;
      await enterEdit(page);
      await settle(page);
      expect(Math.abs((await sheet.boundingBox())!.height - before.height)).toBeLessThanOrEqual(0.5);
      await page.getByRole('button', { name: 'Done' }).click();
      // A filter in view mode: its rows come back on entry.
      await grid.locator('[data-row="0"][data-col="0"] .ls-filter-button').click();
      await grid.locator('.ls-filter-menu').getByRole('checkbox', { name: 'fig' }).uncheck();
      await grid.locator('.ls-filter-menu').getByRole('button', { name: 'OK' }).click();
      await expect(grid.locator('[data-row="1"][data-col="0"]')).toHaveCount(0);
      await enterEdit(page);
      await expect(grid.locator('[data-row="1"][data-col="0"] .cell-text')).toHaveText('fig');
    });
  });

  test.describe('plugin blocks', () => {
    test('hovering a plugin block fetches its edit render, so activating it shows no loading', async ({ page, apiClient }) => {
      await open(page, apiClient);
      await enterEdit(page);
      let editRequests = 0;
      await page.route('**/v1/plugins/block/render-batch', async (route) => {
        const body = route.request().postDataJSON();
        if (body.mode === 'edit') {
          editRequests++;
          if (editRequests > 1) await new Promise((r) => setTimeout(r, 4000));
        }
        await route.continue();
      });
      const card = byType(page, 'plugin:test-blocks:counter');
      const prefetched = page.waitForResponse((r) => r.url().includes('/render-batch'));
      await card.hover();
      await prefetched;
      await page.waitForTimeout(200);
      await card.locator('[data-testid="counter-label"]').click();
      await expect(card.locator('[data-testid="counter-edit"]')).toBeVisible({ timeout: 1000 });
      await expect(card.locator('[aria-busy="true"]')).toHaveCount(0);
      expect(editRequests).toBe(1);
    });

    test('a plugin block stays active: typing survives activating another block and the edit HTML re-renders', async ({ page, apiClient }) => {
      const id = await open(page, apiClient);
      await enterEdit(page);
      const card = byType(page, 'plugin:test-blocks:counter');
      await editBlock(page, card, card.locator('[data-testid="counter-edit"]'));
      const field = card.locator('[data-testid="counter-edit"] input');
      const renders = page.waitForResponse((r) => r.url().includes('/render-batch') && r.request().postData()!.includes('"edit"'));
      await field.fill('Typed label');
      await field.blur();
      await renders;
      await byType(page, 'text').locator('.cm-content').first().click();
      await settle(page);
      await expect(field).toHaveValue('Typed label');
      await expect(card.locator('[data-testid="counter-edit"]')).toBeVisible();
      const blocks = await apiClient.getBlocks(id);
      expect(blocks.find((b: any) => b.type.startsWith('plugin:'))!.content.label).toBe('Typed label');
      void blockCard;
    });
  });
});
