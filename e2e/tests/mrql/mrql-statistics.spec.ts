import { test, expect, getWorkerBaseUrl } from '../../fixtures/base.fixture';
import { ApiClient } from '../../helpers/api-client';
import { MRQLPage } from '../../pages/MRQLPage';
import { expectComponentNoViolations } from '../../helpers/accessibility/axe-helper';
import { request as playwrightRequest, type Page, type Locator } from '@playwright/test';
import * as crypto from 'crypto';
import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';

// The chart above an aggregated /mrql result (src/components/mrqlChart.js).
//
// Seeded data, scoped by owner so the worker's shared database cannot change an
// expected label: files of exactly 1, 4, 6 and 12 MB (the histogram), and three
// notes started 2026-01-15, 2026-01-20 and 2026-03-02 (the monthly series with a
// gap month; resources cannot be created with a chosen `created`, so the real
// series groups on the note's startDate, and a stubbed response pins the
// `created.month` strings). Hard gate of the plan: the two success-sign charts
// and their exact labels are asserted first.

const MB = 1048576;

const RGB_LIGHT_BG = 'rgb(255, 255, 255)';
const RGB_DARK_BG = 'rgb(28, 25, 23)';
const RGB_LIGHT_BAR = 'rgb(37, 99, 235)';
const RGB_DARK_BAR = 'rgb(96, 165, 250)';

test.describe('MRQL statistics chart', () => {
  let categoryId: number;
  let groupId: number;
  let photoTypeId: number;
  let meetingTypeId: number;
  let tmpDir: string;
  const resourceIds: number[] = [];
  const noteIds: number[] = [];
  const stamp = `${Date.now()}`;
  const photoName = `Photo ${stamp}`;
  const meetingName = `Meeting ${stamp}`;

  let histogramQuery: string;
  let monthlyQuery: string;
  let flatQuery: string;

  test.beforeAll(async () => {
    const baseUrl = getWorkerBaseUrl();
    const ctx = await playwrightRequest.newContext({ baseURL: baseUrl });
    const api = new ApiClient(ctx, baseUrl);

    categoryId = (await api.createCategory(`Chart Category ${stamp}`)).ID;
    groupId = (await api.createGroup({ name: `Chart Group ${stamp}`, categoryId })).ID;
    photoTypeId = (await api.createNoteType(photoName)).ID;
    meetingTypeId = (await api.createNoteType(meetingName)).ID;

    tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mrql-chart-'));
    for (const mb of [1, 4, 6, 12]) {
      const file = path.join(tmpDir, `chart-${stamp}-${mb}mb.bin`);
      fs.writeFileSync(file, crypto.randomBytes(mb * MB));
      const r = await api.createResource({
        filePath: file,
        name: `Chart file ${mb} MB ${stamp}`,
        ownerId: groupId,
        contentType: 'application/octet-stream',
        exactBytes: true,
      });
      resourceIds.push(r.ID);
    }

    for (const [startDate, noteTypeId] of [
      ['2026-01-15T12:00', photoTypeId],
      ['2026-01-20T12:00', photoTypeId],
      ['2026-03-02T12:00', meetingTypeId],
    ] as const) {
      const n = await api.createNote({ name: `Chart note ${startDate} ${stamp}`, ownerId: groupId, noteTypeId, startDate });
      noteIds.push(n.ID);
    }

    histogramQuery = `type = resource AND owner = ${groupId} GROUP BY BIN(fileSize, 5mb) COUNT()`;
    monthlyQuery = `type = note AND owner = ${groupId} GROUP BY startDate.month COUNT() ORDER BY startDate.month`;
    flatQuery = `type = resource AND owner = ${groupId}`;
    await ctx.dispose();
  });

  test.afterAll(async () => {
    const baseUrl = getWorkerBaseUrl();
    const ctx = await playwrightRequest.newContext({ baseURL: baseUrl });
    const api = new ApiClient(ctx, baseUrl);
    for (const id of resourceIds) await api.deleteResource(id).catch(() => {});
    for (const id of noteIds) await api.deleteNote(id).catch(() => {});
    if (photoTypeId) await api.deleteNoteType(photoTypeId).catch(() => {});
    if (meetingTypeId) await api.deleteNoteType(meetingTypeId).catch(() => {});
    if (groupId) await api.deleteGroup(groupId).catch(() => {});
    if (categoryId) await api.deleteCategory(categoryId).catch(() => {});
    if (tmpDir) fs.rmSync(tmpDir, { recursive: true, force: true });
    await ctx.dispose();
  });

  async function run(page: Page, query: string): Promise<MRQLPage> {
    const mrql = new MRQLPage(page);
    await mrql.navigate();
    await mrql.enterQuery(query);
    await mrql.executeQuery();
    return mrql;
  }

  const card = (page: Page) => page.getByTestId('mrql-chart');
  const keyLabels = (page: Page) => card(page).locator('text.mrql-chart__key-label');
  const overlay = (page: Page) => card(page).getByTestId('mrql-chart-overlay');
  const tooltip = (page: Page) => card(page).getByTestId('mrql-chart-tooltip');
  const live = (page: Page) => card(page).getByTestId('mrql-chart-live');
  const texts = (loc: Locator) => loc.evaluateAll(els => els.map(e => (e.textContent || '').trim()));

  // A stubbed /v1/mrql answer, for shapes a seeded database cannot make.
  async function stub(page: Page, body: unknown) {
    await page.route('**/v1/mrql?*', async (route) => {
      if (route.request().method() !== 'POST') return route.fallback();
      await route.fulfill({ contentType: 'application/json', body: JSON.stringify(body) });
    });
  }

  test.describe('the two success-sign charts', () => {
    test('a fileSize histogram appears with no click, with exact labels', async ({ page }) => {
      const mrql = await run(page, histogramQuery);

      await expect(card(page)).toBeVisible();
      await expect(card(page).getByTestId('mrql-chart-caption')).toHaveText(
        'Histogram of count by fileSize (5 MB bins): 3 bins, highest 2 at 0 B–5 MB',
      );
      expect(await texts(keyLabels(page))).toEqual(['0 B–5 MB', '5 MB–10 MB', '10 MB–15 MB']);
      expect(await texts(card(page).locator('text.mrql-chart__tick'))).toEqual(['0', '1', '2']);
      expect(await texts(card(page).locator('text.mrql-chart__axis-title'))).toEqual(['fileSize (5 MB bins)', 'count']);

      const heights = await card(page).locator('rect.mrql-chart__bar').evaluateAll(
        els => els.map(e => e.getBoundingClientRect().height),
      );
      expect(heights).toHaveLength(3);
      expect(heights[0] / heights[1]).toBeCloseTo(2, 1);
      expect(heights[1]).toBeCloseTo(heights[2], 1);

      // The table is still there, below, with every row.
      const table = mrql.resultsSection.locator('table');
      await expect(table).toBeVisible();
      await expect(table.locator('tbody tr')).toHaveCount(3);
      const chartBox = (await card(page).boundingBox())!;
      const tableBox = (await table.boundingBox())!;
      expect(tableBox.y).toBeGreaterThan(chartBox.y + chartBox.height - 1);
    });

    test('a monthly time series fills the gap month with 0', async ({ page }) => {
      await run(page, monthlyQuery);

      await expect(card(page)).toBeVisible();
      await expect(card(page).getByTestId('mrql-chart-caption')).toHaveText(
        'Time series of count by startDate (month): 3 months, highest 2 at Jan 2026',
      );
      expect(await texts(keyLabels(page))).toEqual(['Jan 2026', 'Feb 2026', 'Mar 2026']);
      expect(await texts(card(page).locator('text.mrql-chart__axis-title'))).toEqual(['startDate (month)', 'count']);
      await expect(card(page).locator('circle.mrql-chart__dot')).toHaveCount(3);

      // Jan 2026 is twice as high as Mar 2026, and Feb 2026 sits on the baseline.
      const cy = await card(page).locator('circle.mrql-chart__dot').evaluateAll(
        els => els.map(e => Number(e.getAttribute('cy'))),
      );
      const axisY = Number(await card(page).locator('line.mrql-chart__axis').getAttribute('y1'));
      expect(cy[1]).toBeCloseTo(axisY, 0);
      expect(axisY - cy[0]).toBeCloseTo(2 * (axisY - cy[2]), 0);
    });

    test('created.month renders as the plan states, stubbed since a resource cannot pick its created date', async ({ page }) => {
      await stub(page, {
        entityType: 'resource', mode: 'aggregated', columns: ['created.month', 'count'], applied_limit: 500,
        columnInfo: [
          { name: 'created.month', role: 'key', kind: 'date', field: 'created', period: 'month' },
          { name: 'count', role: 'aggregate', kind: 'number', measure: 'count' },
        ],
        rows: [{ 'created.month': '2026-01', count: 2 }, { 'created.month': '2026-03', count: 1 }],
      });
      await run(page, 'type = "resource" GROUP BY created.month COUNT()');

      expect(await texts(keyLabels(page))).toEqual(['Jan 2026', 'Feb 2026', 'Mar 2026']);
      expect(await texts(card(page).locator('text.mrql-chart__axis-title'))).toEqual(['created (month)', 'count']);
      await expect(card(page).getByTestId('mrql-chart-caption')).toHaveText(
        'Time series of count by created (month): 3 months, highest 2 at Jan 2026',
      );
    });
  });

  test.describe('which chart, and when none', () => {
    test('bars use the taxonomy label instead of the ID', async ({ page }) => {
      const mrql = await run(page, `type = note AND owner = ${groupId} GROUP BY noteType COUNT() ORDER BY count DESC`);

      await expect(card(page)).toBeVisible();
      expect(await texts(keyLabels(page))).toEqual([`${photoName} (#${photoTypeId})`, `${meetingName} (#${meetingTypeId})`]);
      await expect(card(page).getByTestId('mrql-chart-caption')).toHaveText(
        `Bar chart of count by noteType: 2 categories, highest 2 at ${photoName} (#${photoTypeId})`,
      );
      // The table and CSV keep the raw ID.
      const firstCell = mrql.resultsSection.locator('table tbody tr').first().locator('td').first();
      await expect(firstCell).toHaveText(String(photoTypeId));
    });

    test('two keys get a message and no chart, and the table stays', async ({ page }) => {
      const mrql = await run(page, `type = resource AND owner = ${groupId} GROUP BY contentType, BIN(fileSize, 5mb) COUNT()`);

      await expect(card(page)).toBeVisible();
      await expect(card(page).getByTestId('mrql-chart-message')).toHaveText(
        'Charts show results grouped by one key; this result has 2. The table below has every row.',
      );
      await expect(card(page).locator('figure')).toBeHidden();
      await expect(mrql.resultsSection.locator('table')).toBeVisible();
    });

    test('three keys say so', async ({ page }) => {
      await run(page, `type = resource AND owner = ${groupId} GROUP BY contentType, BIN(fileSize, 5mb), created.year COUNT()`);
      await expect(card(page).getByTestId('mrql-chart-message')).toContainText('this result has 3.');
    });

    test('a summary has no chart, only its one-row table', async ({ page }) => {
      const mrql = await run(page, `type = resource AND owner = ${groupId} COUNT() SUM(fileSize)`);

      await expect(mrql.resultsSection.locator('table tbody tr')).toHaveCount(1);
      await expect(card(page)).toBeHidden();
      await expect(page.locator('.mrql-chart figure')).toBeHidden();
    });

    test('a truncated result says so, with the ORDER BY hint on a date axis', async ({ page }) => {
      await run(page, `type = resource AND owner = ${groupId} GROUP BY BIN(fileSize, 5mb) COUNT() LIMIT 2`);
      await expect(card(page).getByTestId('mrql-chart-notes')).toContainText(
        'Showing the first 2 rows; more exist. Raise LIMIT to include them.',
      );
      // The two bins shown are the lowest two: BIN has an implicit ascending order.
      expect(await texts(keyLabels(page))).toEqual(['0 B–5 MB', '5 MB–10 MB']);
    });

    test('no note when the row count merely equals the limit', async ({ page }) => {
      await run(page, `type = resource AND owner = ${groupId} GROUP BY BIN(fileSize, 5mb) COUNT() LIMIT 3`);
      await expect(card(page).getByTestId('mrql-chart-caption')).toBeVisible();
      await expect(card(page).getByTestId('mrql-chart-notes')).toBeHidden();
    });

    test('the default-limit truncation of a month series points at ORDER BY', async ({ page }) => {
      await stub(page, {
        entityType: 'resource', mode: 'aggregated', columns: ['created.month', 'count'], applied_limit: 500, default_limit_applied: true, truncated: true,
        columnInfo: [
          { name: 'created.month', role: 'key', kind: 'date', field: 'created', period: 'month' },
          { name: 'count', role: 'aggregate', kind: 'number', measure: 'count' },
        ],
        rows: [{ 'created.month': '2026-01', count: 2 }, { 'created.month': '2026-03', count: 1 }],
      });
      await run(page, 'type = "resource" GROUP BY created.month COUNT()');
      const notes = card(page).getByTestId('mrql-chart-notes');
      await expect(notes).toContainText('Showing the first 2 rows; more exist. Raise LIMIT to include them.');
      await expect(notes).toContainText('ORDER BY created.month');
      // Truncation means a missing month may exist, so it is a gap and not a 0.
      await expect(card(page).locator('circle.mrql-chart__dot')).toHaveCount(2);
    });

    test('a measure select appears when there is more than one numeric aggregate', async ({ page }) => {
      await run(page, `type = resource AND owner = ${groupId} GROUP BY BIN(fileSize, 5mb) COUNT() SUM(fileSize)`);
      const select = card(page).getByTestId('mrql-chart-measure');
      await expect(select).toBeVisible();
      await select.selectOption('sum_fileSize');
      await expect(card(page).getByTestId('mrql-chart-caption')).toHaveText(
        'Histogram of sum_fileSize by fileSize (5 MB bins): 3 bins, highest 12 MB at 10 MB–15 MB',
      );
      expect(await texts(card(page).locator('text.mrql-chart__axis-title'))).toEqual(['fileSize (5 MB bins)', 'sum_fileSize (bytes)']);
    });
  });

  test.describe('keyboard, tooltip and live region', () => {
    test('arrows, Home, End and Escape move between data points and announce them', async ({ page }) => {
      await run(page, histogramQuery);
      await overlay(page).focus();
      await expect(overlay(page)).toBeFocused();
      await expect(tooltip(page)).toBeHidden();

      await page.keyboard.press('Home');
      await expect(tooltip(page)).toHaveText('0 B–5 MB: 2');
      await expect(live(page)).toHaveText('0 B–5 MB: 2');
      await expect(card(page).locator('rect.mrql-chart__bar--active')).toHaveCount(1);

      await page.keyboard.press('ArrowRight');
      await expect(live(page)).toHaveText('5 MB–10 MB: 1');
      await page.keyboard.press('End');
      await expect(live(page)).toHaveText('10 MB–15 MB: 1');
      await page.keyboard.press('ArrowRight');
      await expect(live(page)).toHaveText('10 MB–15 MB: 1');
      await page.keyboard.press('ArrowLeft');
      await expect(live(page)).toHaveText('5 MB–10 MB: 1');

      await page.keyboard.press('Escape');
      await expect(tooltip(page)).toBeHidden();
      await expect(card(page).locator('rect.mrql-chart__bar--active')).toHaveCount(0);
      await expect(overlay(page)).toBeFocused();
    });

    test('a gap month is announced as 0 on a count', async ({ page }) => {
      await run(page, monthlyQuery);
      await overlay(page).focus();
      await page.keyboard.press('Home');
      await page.keyboard.press('ArrowRight');
      await expect(live(page)).toHaveText('Feb 2026: 0');
    });

    test('hovering a bar opens the tooltip and moving onto the tooltip keeps it open', async ({ page }) => {
      await run(page, histogramQuery);
      await card(page).scrollIntoViewIfNeeded();
      const bar = card(page).locator('rect.mrql-chart__bar').nth(1);
      const box = (await bar.boundingBox())!;
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await expect(tooltip(page)).toHaveText('5 MB–10 MB: 1');

      const tbox = (await tooltip(page).boundingBox())!;
      await page.mouse.move(tbox.x + tbox.width / 2, tbox.y + tbox.height / 2, { steps: 4 });
      await expect(tooltip(page)).toBeVisible();
      await expect(tooltip(page)).toHaveText('5 MB–10 MB: 1');

      await page.mouse.move(2, 2);
      await expect(tooltip(page)).toBeHidden();
    });

    test('Escape dismisses a hover tooltip without moving focus', async ({ page }) => {
      await run(page, histogramQuery);
      await overlay(page).focus();
      await card(page).scrollIntoViewIfNeeded();
      const bar = card(page).locator('rect.mrql-chart__bar').nth(0);
      const box = (await bar.boundingBox())!;
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await expect(tooltip(page)).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(tooltip(page)).toBeHidden();
      await expect(overlay(page)).toBeFocused();
    });

    test('a 60-bin histogram thins its labels without overlap and keeps the first and last', async ({ page }) => {
      await stub(page, {
        entityType: 'resource', mode: 'aggregated', columns: ['bin_width', 'count'], applied_limit: 500,
        columnInfo: [
          { name: 'bin_width', role: 'key', kind: 'bin', field: 'width', binWidth: 100, binDecimals: 0 },
          { name: 'count', role: 'aggregate', kind: 'number', measure: 'count' },
        ],
        rows: Array.from({ length: 60 }, (_, i) => ({ bin_width: i * 100, count: (i % 5) + 1 })),
      });
      await run(page, 'type = resource GROUP BY BIN(width, 100) COUNT()');
      const labels = await keyLabels(page).evaluateAll(els => els.map(e => ({ text: e.textContent, r: e.getBoundingClientRect().toJSON() })));
      expect(labels.length).toBeGreaterThan(2);
      expect(labels.length).toBeLessThanOrEqual(12);
      expect(labels[0].text).toBe('0–100');
      expect(labels[labels.length - 1].text).toBe('5900–6000');
      for (let i = 1; i < labels.length; i++) {
        expect(labels[i].r.left, `${labels[i - 1].text} / ${labels[i].text}`).toBeGreaterThanOrEqual(labels[i - 1].r.right);
      }
    });

    test('500 bins render as 500 rects, End reaches the last, and only the plot scrolls', async ({ page }) => {
      await stub(page, {
        entityType: 'resource', mode: 'aggregated', columns: ['bin_width', 'count'], applied_limit: 500,
        columnInfo: [
          { name: 'bin_width', role: 'key', kind: 'bin', field: 'width', binWidth: 10, binDecimals: 0 },
          { name: 'count', role: 'aggregate', kind: 'number', measure: 'count' },
        ],
        rows: Array.from({ length: 500 }, (_, i) => ({ bin_width: i * 10, count: (i % 9) + 1 })),
      });
      await run(page, 'type = resource GROUP BY BIN(width, 10) COUNT()');
      await expect(card(page).locator('rect.mrql-chart__bar')).toHaveCount(500);
      await overlay(page).focus();
      await page.keyboard.press('End');
      await expect(live(page)).toHaveText('4990–5000: 5');
      const m = await page.evaluate(() => {
        const plot = document.querySelector('[data-chart-plot]') as HTMLElement;
        return { plotScrolls: plot.scrollWidth > plot.clientWidth, scrolled: plot.scrollLeft > 0, page: document.documentElement.scrollWidth <= window.innerWidth };
      });
      expect(m).toEqual({ plotScrolls: true, scrolled: true, page: true });
    });
  });

  test.describe('theme', () => {
    test('light by default, and the OS preference does not darken the card', async ({ page }) => {
      await page.emulateMedia({ colorScheme: 'dark' });
      await run(page, histogramQuery);
      expect(await page.evaluate(() => getComputedStyle(document.querySelector('[data-testid="mrql-chart"]')!).backgroundColor)).toBe(RGB_LIGHT_BG);
      expect(await card(page).locator('rect.mrql-chart__bar').first().evaluate(e => getComputedStyle(e).fill)).toBe(RGB_LIGHT_BAR);
      await expect(card(page).getByTestId('mrql-chart-dark')).toHaveAttribute('aria-pressed', 'false');
    });

    test('the Dark chart toggle switches palette, sets aria-pressed and survives a reload', async ({ page }) => {
      await run(page, histogramQuery);
      const toggle = card(page).getByTestId('mrql-chart-dark');
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-pressed', 'true');
      await expect(card(page)).toHaveAttribute('data-chart-theme', 'dark');
      expect(await card(page).evaluate(e => getComputedStyle(e).backgroundColor)).toBe(RGB_DARK_BG);
      expect(await card(page).locator('rect.mrql-chart__bar').first().evaluate(e => getComputedStyle(e).fill)).toBe(RGB_DARK_BAR);

      await page.reload();
      const mrql = new MRQLPage(page);
      await mrql.editorContainer.locator('.cm-editor').waitFor({ state: 'visible' });
      await mrql.enterQuery(histogramQuery);
      await mrql.executeQuery();
      await expect(card(page).getByTestId('mrql-chart-dark')).toHaveAttribute('aria-pressed', 'true');
      await expect(card(page)).toHaveAttribute('data-chart-theme', 'dark');

      await card(page).getByTestId('mrql-chart-dark').click();
      await expect(card(page).getByTestId('mrql-chart-dark')).toHaveAttribute('aria-pressed', 'false');
      await expect(card(page)).not.toHaveAttribute('data-chart-theme', 'dark');
    });

    test('data-theme="dark" on the page darkens the card with no chart change', async ({ page }) => {
      await run(page, histogramQuery);
      await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
      expect(await card(page).evaluate(e => getComputedStyle(e).backgroundColor)).toBe(RGB_DARK_BG);
      expect(await card(page).locator('rect.mrql-chart__bar').first().evaluate(e => getComputedStyle(e).fill)).toBe(RGB_DARK_BAR);
      await expect(card(page).getByTestId('mrql-chart-dark')).toHaveAttribute('aria-pressed', 'false');
    });

    test('forced colors paint the chart in system colors', async ({ page }) => {
      await page.emulateMedia({ forcedColors: 'active' });
      await run(page, histogramQuery);
      const fill = await card(page).locator('rect.mrql-chart__bar').first().evaluate(e => getComputedStyle(e).fill);
      const highlight = await page.evaluate(() => {
        const probe = document.createElement('i');
        probe.style.color = 'Highlight';
        document.body.append(probe);
        const c = getComputedStyle(probe).color;
        probe.remove();
        return c;
      });
      expect(fill).toBe(highlight);
      // The focus ring is the transparent outline forced colors paints.
      await overlay(page).focus();
      await page.keyboard.press('Home');
      const outline = await overlay(page).evaluate(e => getComputedStyle(e).outlineStyle);
      expect(outline).not.toBe('none');
    });

    test('rendered text and bars meet contrast in light and dark', async ({ page }) => {
      await run(page, histogramQuery);
      const measure = () => page.evaluate(() => {
        const parse = (c: string) => (c.match(/[\d.]+/g) || []).slice(0, 3).map(Number);
        const lum = (rgb: number[]) => {
          const [r, g, b] = rgb.map(v => v / 255).map(c => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
          return 0.2126 * r + 0.7152 * g + 0.0722 * b;
        };
        const ratio = (a: number[], b: number[]) => {
          const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
          return (hi + 0.05) / (lo + 0.05);
        };
        const root = document.querySelector('[data-testid="mrql-chart"]')!;
        const bg = parse(getComputedStyle(root).backgroundColor);
        const fill = (sel: string) => parse(getComputedStyle(root.querySelector(sel)!).fill);
        return {
          tick: ratio(fill('text.mrql-chart__tick'), bg),
          title: ratio(fill('text.mrql-chart__axis-title'), bg),
          bar: ratio(fill('rect.mrql-chart__bar'), bg),
        };
      });
      for (const r of [await measure(), await (async () => { await card(page).getByTestId('mrql-chart-dark').click(); return measure(); })()]) {
        expect(r.tick).toBeGreaterThanOrEqual(4.5);
        expect(r.title).toBeGreaterThanOrEqual(4.5);
        expect(r.bar).toBeGreaterThanOrEqual(3);
      }
    });
  });

  test.describe('layout', () => {
    for (const [width, height] of [[1280, 900], [375, 740]] as const) {
      for (const [name, q] of [['histogram', () => histogramQuery], ['monthly series', () => monthlyQuery]] as const) {
        test(`${name} at ${width}px: card at most 24rem tall, table starts on screen, no horizontal scroll`, async ({ page }) => {
          await page.setViewportSize({ width, height });
          const mrql = await run(page, q());
          const box = (await card(page).boundingBox())!;
          expect(box.height).toBeLessThanOrEqual(24 * 16);
          const table = (await mrql.resultsSection.locator('table').boundingBox())!;
          expect(table.y).toBeGreaterThan(box.y + box.height - 1);
          expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
          expect(await page.evaluate(() => document.body.scrollWidth <= window.innerWidth)).toBe(true);

          const labels = await keyLabels(page).evaluateAll(els => els.map(e => e.getBoundingClientRect().toJSON()));
          expect(labels.length).toBeGreaterThanOrEqual(2);
          for (let i = 1; i < labels.length; i++) expect(labels[i].left).toBeGreaterThanOrEqual(labels[i - 1].right);
          // every label sits inside the card
          for (const l of labels) {
            expect(l.left).toBeGreaterThanOrEqual(box.x - 1);
            expect(l.right).toBeLessThanOrEqual(box.x + box.width + 1);
          }
        });
      }
    }

    test('category labels truncate with an ellipsis at 375px and the full label is in the tooltip', async ({ page }) => {
      await page.setViewportSize({ width: 375, height: 740 });
      const long = 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet';
      await stub(page, {
        entityType: 'resource', mode: 'aggregated', columns: ['contentType', 'count'], applied_limit: 500,
        columnInfo: [
          { name: 'contentType', role: 'key', kind: 'category', field: 'contentType' },
          { name: 'count', role: 'aggregate', kind: 'number', measure: 'count' },
        ],
        rows: [{ contentType: long, count: 4 }, { contentType: 'image/png', count: 1 }],
      });
      await run(page, 'type = resource GROUP BY contentType COUNT()');
      const labels = await texts(keyLabels(page));
      expect(labels[0].endsWith('…')).toBe(true);
      expect(labels[1]).toBe('image/png');
      await overlay(page).focus();
      await page.keyboard.press('Home');
      await expect(tooltip(page)).toHaveText(`${long}: 4`);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    });
  });

  test.describe('lifecycle and accessibility', () => {
    test('aggregated, flat and aggregated again throws no error and rebuilds the chart', async ({ page }) => {
      const errors: string[] = [];
      page.on('pageerror', e => errors.push(`pageerror: ${e.message}`));
      page.on('console', m => { if (m.type() === 'error') errors.push(`console: ${m.text()}`); });

      const mrql = await run(page, histogramQuery);
      await expect(card(page).locator('rect.mrql-chart__bar')).toHaveCount(3);

      await mrql.enterQuery(flatQuery);
      await mrql.executeQuery();
      await expect(card(page)).toHaveCount(0);

      await mrql.enterQuery(monthlyQuery);
      await mrql.executeQuery();
      await expect(card(page).locator('circle.mrql-chart__dot')).toHaveCount(3);

      await mrql.enterQuery(histogramQuery);
      await mrql.executeQuery();
      await expect(card(page).locator('rect.mrql-chart__bar')).toHaveCount(3);
      await expect(card(page).getByTestId('mrql-chart-caption')).toContainText('Histogram of count by fileSize (5 MB bins)');
      expect(errors).toEqual([]);
    });

    test('the chart accessibility tree', async ({ page }) => {
      await run(page, histogramQuery);
      await expect(card(page)).toMatchAriaSnapshot(`
        - region "Result chart":
          - heading "Chart" [level=3]
          - button "Dark chart" [pressed=false]
          - figure:
            - group "Histogram of count by fileSize (5 MB bins)"
          - paragraph: Use the arrow keys to move between data points, Home and End to jump to the first and last, and Escape to clear. The table below has every row.
          - status
      `);
      await overlay(page).focus();
      await page.keyboard.press('Home');
      await page.keyboard.press('ArrowRight');
      await expect(card(page)).toMatchAriaSnapshot(`
        - region "Result chart":
          - figure:
            - group "Histogram of count by fileSize (5 MB bins)"
          - status: "5 MB–10 MB: 1"
      `);
    });

    test('the figure carries its caption and the SVG is hidden from assistive technology', async ({ page }) => {
      await run(page, histogramQuery);
      await expect(card(page).locator('figure figcaption')).toHaveText('Histogram of count by fileSize (5 MB bins): 3 bins, highest 2 at 0 B–5 MB');
      await expect(card(page).locator('svg')).toHaveAttribute('aria-hidden', 'true');
      await expect(overlay(page)).toHaveAttribute('tabindex', '0');
      await expect(overlay(page)).toHaveAttribute('aria-roledescription', 'chart');
      await expect(overlay(page)).toHaveAttribute('role', 'group');
      await expect(overlay(page)).toHaveAttribute('aria-label', 'Histogram of count by fileSize (5 MB bins)');
      await expect(overlay(page)).toHaveAttribute('aria-describedby', 'mrql-chart-help');
      await expect(live(page)).toHaveAttribute('aria-live', 'polite');
    });

    test('axe: light, OS dark, page dark and forced colors', async ({ page }) => {
      await run(page, histogramQuery);
      await overlay(page).focus();
      await page.keyboard.press('Home');
      await expectComponentNoViolations(page, '[data-testid="mrql-chart"]');

      await page.emulateMedia({ colorScheme: 'dark' });
      await expectComponentNoViolations(page, '[data-testid="mrql-chart"]');

      await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
      await expectComponentNoViolations(page, '[data-testid="mrql-chart"]');
      await page.evaluate(() => { delete document.documentElement.dataset.theme; });

      await card(page).getByTestId('mrql-chart-dark').click();
      await expectComponentNoViolations(page, '[data-testid="mrql-chart"]');

      await page.emulateMedia({ forcedColors: 'active' });
      await expectComponentNoViolations(page, '[data-testid="mrql-chart"]');
    });
  });
});
