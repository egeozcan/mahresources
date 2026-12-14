/**
 * The saved-query pages' design, UX and usefulness pass
 * (docs/plans/2026-12-14-queries-page-ux.md).
 *
 * List: cards show the description, the parameters as chips, a short SQL
 * preview and a Run link (one click for a query without parameters).
 */
import { test, expect } from '../fixtures/a11y.fixture';
import type { Page } from '@playwright/test';

const run = `${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;

async function noPageOverflow(page: Page) {
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(overflow, 'the page scrolls sideways').toBeLessThanOrEqual(0);
}

test.describe('Saved queries list cards', () => {
  const prefix = `qux list ${run}`;
  const ids: number[] = [];

  test.beforeAll(async ({ apiClient }) => {
    const plain = await apiClient.createQuery({ name: `${prefix} plain`, text: 'SELECT 1 AS one', description: 'Counts to one' });
    const params = await apiClient.createQuery({
      name: `${prefix} params`,
      text: 'SELECT :ownerId AS a, :since AS b',
      description: 'Parameterised: pass an owner',
    });
    const long = await apiClient.createQuery({
      name: `${prefix} long ${'title '.repeat(12)}end`,
      text: `SELECT '${'x'.repeat(300)}' AS wide`,
    });
    ids.push(plain.ID, params.ID, long.ID);
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of ids) await apiClient.deleteQuery(id).catch(() => {});
  });

  const listUrl = () => `/queries?Name=${encodeURIComponent(prefix)}`;

  test('cards show description, chips, SQL and a Run link', async ({ page }) => {
    await page.goto(listUrl());
    const card = page.locator('article.query-card', { hasText: `${prefix} params` });
    await expect(card.locator('.card-description', { hasText: 'Parameterised: pass an owner' })).toBeVisible();
    await expect(card.locator('.query-card-params .card-badge')).toHaveText([':ownerId', ':since']);
    await expect(card.locator('pre.query-card-sql')).toHaveText('SELECT :ownerId AS a, :since AS b');
    await expect(card.getByRole('link', { name: `Run ${prefix} params: enter parameters first` })).toHaveText('Run…');
    const plain = page.locator('article.query-card', { hasText: `${prefix} plain` });
    await expect(plain.getByRole('link', { name: `Run ${prefix} plain`, exact: true })).toHaveText('Run');
    // Every Run link's accessible name starts with its visible text.
    await expect(page.getByRole('link', { name: /^Run / })).toHaveCount(3);
  });

  test('each card is its title link then its Run link in the Tab order', async ({ page }) => {
    await page.goto(listUrl());
    const titles = await page.locator('article.query-card .card-title a').allTextContents();
    expect(titles).toHaveLength(3);
    const expected: string[] = [];
    for (const t of titles.map(s => s.trim())) {
      expected.push(t, t.endsWith(' params') ? `Run ${t}: enter parameters first` : `Run ${t}`);
    }
    await page.locator('article.query-card .card-title a').first().focus();
    const seen: string[] = [];
    for (let i = 0; i < expected.length; i++) {
      if (i > 0) await page.keyboard.press('Tab');
      seen.push(await page.evaluate(() => {
        const el = document.activeElement as HTMLElement;
        return (el.getAttribute('aria-label') || el.textContent || '').trim();
      }));
    }
    expect(seen).toEqual(expected);
  });

  test('turning descriptions off hides the description wrapper', async ({ page }) => {
    await page.goto(listUrl());
    const wrapper = page.locator('article.query-card', { hasText: `${prefix} plain` }).locator('.card-description', { hasText: 'Counts to one' });
    await expect(wrapper).toBeVisible();
    // Set in the page only: the store persists on input change, not on a direct write.
    await page.evaluate(() => { (window as any).Alpine.store('savedSetting').localSettings.showDescriptions = false; });
    await expect(wrapper).toBeHidden();
  });

  test('390px: no sideways scroll with a long title and an unbroken literal', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(listUrl());
    await expect(page.locator('article.query-card')).toHaveCount(3);
    await noPageOverflow(page);
    for (const link of await page.getByRole('link', { name: /^Run / }).all()) {
      const box = await link.boundingBox();
      expect(box!.x + box!.width).toBeLessThanOrEqual(390);
      expect(box!.height).toBeGreaterThanOrEqual(24);
    }
  });

  test('the timeline preview shows the same cards', async ({ page }) => {
    await page.goto('/queries/timeline');
    await page.locator('.timeline-bar').last().click();
    const card = page.locator('.timeline-preview-grid article.query-card', { hasText: `${prefix} params` });
    await expect(card.locator('.query-card-params .card-badge')).toHaveText([':ownerId', ':since']);
    await expect(card.getByRole('link', { name: /^Run / })).toBeVisible();
  });

  test('axe: list and timeline preview', async ({ page, checkA11y }) => {
    await page.goto(listUrl());
    await expect(page.locator('article.query-card')).toHaveCount(3);
    await checkA11y();
    await page.goto('/queries/timeline');
    await page.locator('.timeline-bar').last().click();
    await expect(page.locator('.timeline-preview-grid article.query-card').first()).toBeVisible();
    await checkA11y();
  });
});

// Saved Templates are user HTML rendered inside the runner's scope after each
// successful run. These pin what they can read and when, across two runs.
// (table.rows counts the header row too.)
test.describe('Saved query Templates keep working', () => {
  const ids: number[] = [];
  const twoCounts = 'SELECT * FROM (SELECT 1 AS x UNION ALL SELECT 2 AS x UNION ALL SELECT 3 AS x) t WHERE x <= :n';

  test.afterAll(async ({ apiClient }) => {
    for (const id of ids) await apiClient.deleteQuery(id).catch(() => {});
  });

  async function runWith(page: Page, value: string) {
    const input = page.getByLabel('n', { exact: true });
    await input.fill(value);
    await input.press('Enter');
    await expect(page.locator('.query-status')).toContainText(`${value} row`);
  }

  test('a Template reads the second run, not the first', async ({ page, apiClient }) => {
    const q = await apiClient.createQuery({
      name: `qux tpl state ${run}`,
      text: twoCounts,
      template:
        `<span data-testid="tpl" x-text="'r=' + results.length + ' t=' + ($refs.output.querySelector('table') ? $refs.output.querySelector('table').rows.length : 'none') + ' rt=' + resultTable.tagName + ' q=' + JSON.stringify(queryParams) + ' u=' + (updated instanceof Date)"></span>`,
    });
    ids.push(q.ID);
    await page.goto(`/query?id=${q.ID}`);
    await runWith(page, '1');
    await expect(page.getByTestId('tpl')).toHaveText('r=1 t=2 rt=TABLE q={"n":1} u=true');
    await expect(page.locator('.query-results table')).toHaveCount(1);
    await runWith(page, '2');
    await expect(page.getByTestId('tpl')).toHaveText('r=2 t=3 rt=TABLE q={"n":2} u=true');
    await expect(page.locator('.query-results table')).toHaveCount(1);
  });

  test('a Template x-effect sees the table the run just drew', async ({ page, apiClient }) => {
    const q = await apiClient.createQuery({
      name: `qux tpl effect ${run}`,
      text: twoCounts,
      template: `<span data-testid="tpl-effect" x-data="{ seen: '' }" x-effect="seen = String($refs.output.querySelector('table')?.rows.length)" x-text="seen"></span>`,
    });
    ids.push(q.ID);
    await page.goto(`/query?id=${q.ID}`);
    await runWith(page, '3');
    await expect(page.getByTestId('tpl-effect')).toHaveText('4');
    await runWith(page, '1');
    await expect(page.getByTestId('tpl-effect')).toHaveText('2');
  });

  test('a <script> Template runs again on every run', async ({ page, apiClient }) => {
    const q = await apiClient.createQuery({
      name: `qux tpl script ${run}`,
      text: twoCounts,
      template: `<script>window.__quxRuns = (window.__quxRuns || 0) + 1; window.__quxLast = window.results.length;</script>`,
    });
    ids.push(q.ID);
    await page.goto(`/query?id=${q.ID}`);
    await runWith(page, '2');
    await expect.poll(() => page.evaluate(() => [(window as any).__quxRuns, (window as any).__quxLast])).toEqual([1, 2]);
    await runWith(page, '3');
    await expect.poll(() => page.evaluate(() => [(window as any).__quxRuns, (window as any).__quxLast])).toEqual([2, 3]);
  });

  test("a Template's own names shadow the runner's", async ({ page, apiClient }) => {
    const q = await apiClient.createQuery({
      name: `qux tpl scope ${run}`,
      text: twoCounts,
      template: `<span data-testid="tpl-scope" x-data="{ status: 'mine', ui: 1, copySql: 'c' }" x-text="status + ' ' + ui + ' ' + copySql"></span>`,
    });
    ids.push(q.ID);
    await page.goto(`/query?id=${q.ID}`);
    await runWith(page, '1');
    await expect(page.getByTestId('tpl-scope')).toHaveText('mine 1 c');
  });
});

// The detail page: labelled run form, keyboard, status, results toolbar.
test.describe('Saved query page', () => {
  const ids: Record<string, number> = {};
  const isRun = (url: string) => url.includes('/v1/query/run');

  test.beforeAll(async ({ apiClient }) => {
    const make = async (key: string, text: string, description?: string) => {
      ids[key] = (await apiClient.createQuery({ name: `qux ${key} ${run}`, text, description })).ID;
    };
    await make('two', "SELECT x, t, :label AS label FROM (SELECT 1 AS x, 'a,b' AS t UNION ALL SELECT 2 AS x, 'say \"hi\"' AS t UNION ALL SELECT 3 AS x, NULL AS t) q WHERE x <= :n ORDER BY x",
      'Rows up to n, with a label');
    await make('zero', 'SELECT 1 AS one');
    await make('none', 'SELECT 1 AS one WHERE 1 = 0');
    await make('broken', 'SELECT * FROM nonexistent_table_qux');
    await make('six', 'SELECT :alpha AS a, :bravo AS b, :charlie AS c, :delta AS d, :echo AS e, :foxtrot AS f');
    await make('cast', 'SELECT :id::int AS v');
    await make('names', 'SELECT :constructor AS a, :__proto__ AS b, :hint AS c');
    await make('ws', '\n  SELECT 1 AS one\n');
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of Object.values(ids)) await apiClient.deleteQuery(id).catch(() => {});
  });

  function countRuns(page: Page) {
    const seen = { n: 0 };
    page.on('request', r => { if (isRun(r.url())) seen.n++; });
    return seen;
  }

  async function holdRuns(page: Page) {
    let release!: () => void;
    const held = new Promise<void>(r => { release = r; });
    await page.route('**/v1/query/run**', async route => {
      await held;
      await route.continue().catch(() => {});
    });
    return () => release();
  }

  // The spoken part of the status line; the aria-hidden round-trip detail is beside it.
  const status = (page: Page) => page.locator('.query-status > span').first();
  const runButton = (page: Page) => page.getByRole('button', { name: 'Run', exact: true });

  test('keyboard only: Tab to the inputs, type, Enter; focus stays put', async ({ page }) => {
    await page.goto(`/query?id=${ids.two}`);
    const label = page.getByLabel('label', { exact: true });
    const n = page.getByLabel('n', { exact: true });
    await label.focus();
    await page.keyboard.type('tag');
    await page.keyboard.press('Tab');
    await expect(n).toBeFocused();
    await page.keyboard.type('2');
    await page.keyboard.press('Enter');
    await expect(status(page)).toHaveText(/^2 rows · [\d.]+ s/);
    await expect(n).toBeFocused();
    await expect(page.locator('.query-results table tr')).toHaveCount(3); // header row + 2
    await expect(page.locator('.query-toolbar h2')).toHaveText('Results · 2 rows');
  });

  test('focus does not move on a run, by Enter, click, Ctrl+Enter, success or error', async ({ page }) => {
    for (const id of [ids.zero, ids.broken]) {
      await page.goto(`/query?id=${id}`);
      const btn = runButton(page);
      await btn.click();
      await expect(btn).toBeFocused();
      await expect(status(page)).not.toHaveText(/Running/);
      await btn.press('Enter');
      await expect(btn).toBeFocused();
      await expect(status(page)).not.toHaveText(/Running/);
      await page.keyboard.press('ControlOrMeta+Enter');
      await expect(btn).toBeFocused();
    }
  });

  test('Ctrl+Enter and Meta+Enter run once each from an input, Run and the body', async ({ page }) => {
    await page.goto(`/query?id=${ids.two}`);
    const runs = countRuns(page);
    const n = page.getByLabel('n', { exact: true });
    await n.fill('1');
    let expected = 0;
    for (const combo of ['Control+Enter', 'Meta+Enter']) {
      for (const where of ['input', 'run', 'body'] as const) {
        if (where === 'input') await n.focus();
        if (where === 'run') await runButton(page).focus();
        if (where === 'body') await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());
        await page.keyboard.press(combo);
        expected++;
        await expect.poll(() => runs.n).toBe(expected);
        await expect(status(page)).toHaveText(/^1 row · /);
      }
    }
  });

  test('Ctrl+Enter elsewhere does not run: toolbar buttons, Cmd+K, the description editor', async ({ page }) => {
    await page.goto(`/query?id=${ids.two}`);
    await page.getByLabel('n', { exact: true }).fill('1');
    await runButton(page).click();
    await expect(page.locator('.query-toolbar')).toBeVisible();
    const runs = countRuns(page);
    for (const name of ['Copy SQL', 'Copy CSV', 'Export CSV']) {
      await page.getByRole('button', { name, exact: true }).focus();
      await page.keyboard.press('ControlOrMeta+Enter');
    }
    await page.keyboard.press('ControlOrMeta+k');
    const search = page.locator('.global-search input[type="text"]');
    await search.waitFor({ state: 'visible' });
    await search.press('ControlOrMeta+Enter');
    await page.keyboard.press('Escape');
    await page.locator('[data-description-display]').first().dblclick();
    await expect(page.locator('[data-description-editor] .cm-content')).toBeVisible();
    await page.locator('[data-description-editor] .cm-content').press('ControlOrMeta+Enter');
    await page.waitForLoadState('load');
    expect(runs.n).toBe(0);
  });

  test('while a run is held: busy Run, status, Enter sends nothing; Escape cancels', async ({ page }) => {
    await page.goto(`/query?id=${ids.two}`);
    const n = page.getByLabel('n', { exact: true });
    await n.fill('3');
    await n.press('Enter');
    await expect(status(page)).toHaveText(/^3 rows/);
    const release = await holdRuns(page);
    const runs = countRuns(page);
    await n.press('Enter');
    await expect(runButton(page)).toHaveAttribute('aria-disabled', 'true');
    await expect(status(page)).toHaveText('Running… Press Escape to cancel.');
    await expect(page.getByRole('button', { name: /Run/ })).toHaveCount(1);
    await expect(page.getByRole('link', { name: 'Jump to results' })).toBeHidden();
    await n.press('Enter');
    expect(runs.n).toBe(1);
    await n.press('Escape');
    await expect(status(page)).toHaveText('Run cancelled.');
    await expect(runButton(page)).not.toHaveAttribute('aria-disabled', 'true');
    await expect(n).toBeFocused();
    await expect(page.locator('.query-results table tr')).toHaveCount(4); // header row + 3
    release();
    await page.unroute('**/v1/query/run**');
    await n.fill('1');
    await n.press('Enter');
    await expect(status(page)).toHaveText(/^1 row · /);
  });

  test('Escape in the Cmd+K dialog during a run closes the dialog and does not cancel', async ({ page }) => {
    await page.goto(`/query?id=${ids.zero}`);
    const release = await holdRuns(page);
    await runButton(page).click();
    await expect(status(page)).toHaveText(/^Running/);
    await page.keyboard.press('ControlOrMeta+k');
    const search = page.locator('.global-search input[type="text"]');
    await search.waitFor({ state: 'visible' });
    await search.press('Escape');
    await expect(search).toBeHidden();
    await expect(status(page)).toHaveText(/^Running/);
    release();
    await expect(status(page)).toHaveText(/^1 row · /);
  });

  test('Jump to results focuses the table', async ({ page }) => {
    await page.goto(`/query?id=${ids.two}`);
    const jump = page.getByRole('link', { name: 'Jump to results' });
    await expect(jump).toBeHidden();
    const n = page.getByLabel('n', { exact: true });
    await n.fill('2');
    await n.press('Enter');
    await expect(status(page)).toHaveText(/^2 rows/);
    await page.keyboard.press('Tab');
    await expect(runButton(page)).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(jump).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.locator('#query-output')).toBeFocused();
  });

  test('Tab order from the title to the results', async ({ page }) => {
    await page.goto(`/query?id=${ids.zero}`);
    await runButton(page).click();
    await expect(status(page)).toHaveText(/^1 row/);
    await page.getByRole('button', { name: 'Copy SQL' }).focus();
    const names: string[] = [];
    for (let i = 0; i < 6; i++) {
      names.push(await page.evaluate(() => {
        const el = document.activeElement as HTMLElement;
        return (el.getAttribute('aria-label') || el.textContent || '').replace(/\s+/g, ' ').trim();
      }));
      await page.keyboard.press('Tab');
    }
    expect(names[0]).toBe('Copy SQL');
    expect(names[1]).toMatch(/^Run/);
    expect(names.slice(2)).toEqual(['Jump to results', 'Copy CSV', 'Export CSV', 'Query results table, scrolls horizontally']);
  });

  test('heading outline before a run, after success and after failure', async ({ page }) => {
    const headings = () => page.evaluate(() =>
      [...document.querySelectorAll('main h1, main h2, main h3, main h4, main h5, main h6')]
        .filter(h => (h as HTMLElement).offsetParent !== null)
        .map(h => h.tagName + ' ' + (h.textContent || '').replace(/\s+/g, ' ').trim()));
    await page.goto(`/query?id=${ids.zero}`);
    const before = await headings();
    expect(before.some(h => h.startsWith('H2'))).toBe(false);
    await runButton(page).click();
    await expect(status(page)).toHaveText(/^1 row/);
    expect(await headings()).toEqual([...before, 'H2 Results · 1 row']);
    await page.goto(`/query?id=${ids.broken}`);
    await runButton(page).click();
    await expect(page.getByRole('alert')).toContainText('nonexistent_table_qux');
    expect((await headings()).some(h => h.startsWith('H2'))).toBe(false);
  });

  test('errors are an alert and a repeat re-renders it', async ({ page }) => {
    await page.goto(`/query?id=${ids.broken}`);
    await runButton(page).click();
    const alert = page.locator('.query-error[role="alert"]');
    await expect(alert).toContainText('Query failed');
    await expect(alert.locator('.text-red-700')).toContainText('nonexistent_table_qux');
    await expect(status(page)).toHaveText('');
    const first = await alert.elementHandle();
    await runButton(page).click();
    await expect(alert).toContainText('nonexistent_table_qux');
    expect(await page.evaluate(el => el!.isConnected, first)).toBe(false);
  });

  test('zero rows: the line under the table and the status', async ({ page }) => {
    await page.goto(`/query?id=${ids.none}`);
    await runButton(page).click();
    await expect(status(page)).toHaveText(/^No rows returned · [\d.]+ s$/);
    await expect(page.getByText('No rows returned.', { exact: true })).toBeVisible();
    await expect(page.locator('.query-toolbar h2')).toHaveText('Results · 0 rows');
  });

  test('empty values are counted and sent as ""', async ({ page }) => {
    await page.goto(`/query?id=${ids.two}`);
    const sent = page.waitForRequest(r => isRun(r.url()));
    await page.getByLabel('n', { exact: true }).fill('2');
    await runButton(page).click();
    expect((await sent).postDataJSON()).toEqual({ label: '', n: 2 });
    await expect(status(page)).toHaveText(/^2 rows · [\d.]+ s · 1 empty value$/);
  });

  test('Export CSV downloads the result as RFC 4180 CSV', async ({ page }) => {
    await page.goto(`/query?id=${ids.two}`);
    await page.getByLabel('label', { exact: true }).fill('L');
    await page.getByLabel('n', { exact: true }).fill('3');
    await runButton(page).click();
    await expect(status(page)).toHaveText(/^3 rows/);
    const download = page.waitForEvent('download');
    await page.getByRole('button', { name: 'Export CSV' }).click();
    const file = await download;
    expect(file.suggestedFilename()).toBe(`qux-two-${run}.csv`.replace(/[^a-z0-9.-]+/g, '-'));
    const text = await (await file.createReadStream()).toArray().then(c => Buffer.concat(c).toString('utf8'));
    expect(text).toBe('x,t,label\r\n1,"a,b",L\r\n2,"say ""hi""",L\r\n3,,L\r\n');
  });

  test('Copy SQL and Copy CSV put the text on the clipboard', async ({ page }) => {
    await page.addInitScript(() => {
      (window as any).__copied = [];
      Object.defineProperty(navigator, 'clipboard', {
        value: { writeText: (t: string) => { (window as any).__copied.push(t); return Promise.resolve(); } },
      });
    });
    await page.goto(`/query?id=${ids.ws}`);
    await page.getByRole('button', { name: 'Copy SQL' }).click();
    await expect(page.getByText('SQL copied')).toBeVisible();
    await runButton(page).click();
    await expect(status(page)).toHaveText(/^1 row/);
    await page.getByRole('button', { name: 'Copy CSV' }).click();
    await expect(page.getByText('CSV copied')).toBeVisible();
    expect(await page.evaluate(() => (window as any).__copied)).toEqual(['\n  SELECT 1 AS one\n', 'one\r\n1\r\n']);
  });

  test('the SQL block shows the text exactly, with no blank first line', async ({ page }) => {
    await page.goto(`/query?id=${ids.zero}`);
    const code = page.locator('code.query-code');
    expect(await code.textContent()).toBe('SELECT 1 AS one');
    const gap = await code.evaluate(el => {
      const range = document.createRange();
      range.selectNodeContents(el);
      const first = range.getClientRects()[0];
      const box = el.getBoundingClientRect();
      return first.top - box.top - parseFloat(getComputedStyle(el).paddingTop) - parseFloat(getComputedStyle(el).borderTopWidth);
    });
    expect(Math.abs(gap)).toBeLessThan(8);
  });

  test('the description spans the column at body size', async ({ page }) => {
    await page.goto(`/query?id=${ids.two}`);
    const style = await page.locator('.query-description .description').evaluate(el => {
      const s = getComputedStyle(el);
      return [s.fontSize, s.maxWidth];
    });
    expect(style).toEqual(['16px', 'none']);
  });

  test(':id::int gets one input named id, and the runner error shows', async ({ page }) => {
    await page.goto(`/query?id=${ids.cast}`);
    await expect(page.locator('form.query-run-form input[type="text"]')).toHaveCount(1);
    await expect(page.getByLabel('id', { exact: true })).toBeVisible();
    await page.getByLabel('id', { exact: true }).fill('1');
    await runButton(page).click();
    await expect(page.locator('.query-error')).toBeVisible();
  });

  test('390px: no sideways scroll with six parameters; the Results header is in view after a run', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`/query?id=${ids.six}`);
    for (const name of ['alpha', 'bravo', 'charlie', 'delta', 'echo', 'foxtrot']) {
      await page.getByLabel(name, { exact: true }).fill(name);
    }
    await page.getByLabel('foxtrot', { exact: true }).press('Enter');
    await expect(status(page)).toHaveText(/^1 row/);
    await noPageOverflow(page);
    await expect(page.locator('.query-toolbar')).toBeInViewport();
    await expect(page.getByLabel('foxtrot', { exact: true })).toBeFocused();
  });

  test('axe: results, error, zero rows, busy, zero-parameter and parameterised pages', async ({ page, checkA11y }) => {
    await page.goto(`/query?id=${ids.two}`);
    await checkA11y();
    await page.getByLabel('n', { exact: true }).fill('2');
    await runButton(page).click();
    await expect(status(page)).toHaveText(/^2 rows/);
    await checkA11y();
    await page.goto(`/query?id=${ids.broken}`);
    await runButton(page).click();
    await expect(page.locator('.query-error')).toBeVisible();
    await checkA11y();
    await page.goto(`/query?id=${ids.none}`);
    await runButton(page).click();
    await expect(status(page)).toHaveText(/^No rows/);
    await checkA11y();
    await page.goto(`/query?id=${ids.zero}`);
    const release = await holdRuns(page);
    await runButton(page).click();
    await expect(status(page)).toHaveText(/^Running/);
    await checkA11y();
    release();
    await expect(status(page)).toHaveText(/^1 row/);
    await checkA11y();
  });
});

// Parameter values live in the page address, so reload and bookmarks keep
// them; a card's Run link (run=1) runs on arrival when it can.
test.describe('Saved query page address', () => {
  const ids: Record<string, number> = {};
  const isRun = (url: string) => url.includes('/v1/query/run');
  const status = (page: Page) => page.locator('.query-status > span').first();

  test.beforeAll(async ({ apiClient }) => {
    const make = async (key: string, text: string) => {
      ids[key] = (await apiClient.createQuery({ name: `qux url ${key} ${run}`, text })).ID;
    };
    await make('two', 'SELECT :a AS a, :b AS b');
    await make('zero', 'SELECT 1 AS one');
    await make('names', 'SELECT :constructor AS a, :__proto__ AS b, :hint AS c');
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of Object.values(ids)) await apiClient.deleteQuery(id).catch(() => {});
  });

  test('a run writes every value to the address; reload fills them and does not run', async ({ page }) => {
    await page.goto(`/query?id=${ids.two}#notes`);
    await page.getByLabel('a', { exact: true }).fill('x y');
    await page.getByLabel('b', { exact: true }).press('Enter');
    await expect(status(page)).toHaveText(/^1 row/);
    const url = new URL(page.url());
    expect(url.searchParams.get('id')).toBe(String(ids.two));
    expect(url.searchParams.get('p.a')).toBe('x y');
    expect(url.searchParams.get('p.b')).toBe('');
    expect(url.searchParams.has('run')).toBe(false);
    expect(url.hash).toBe('#notes');
    let runs = 0;
    page.on('request', r => { if (isRun(r.url())) runs++; });
    await page.reload();
    await expect(page.getByLabel('a', { exact: true })).toHaveValue('x y');
    await expect(status(page)).toHaveText('Not run yet.');
    expect(runs).toBe(0);
  });

  test('a run=1 link with every value runs on arrival and drops run=1', async ({ page }) => {
    const sent = page.waitForRequest(r => isRun(r.url()));
    await page.goto(`/query?id=${ids.two}&run=1&p.a=1&p.b=2`);
    expect((await sent).postDataJSON()).toEqual({ a: 1, b: 2 });
    await expect(status(page)).toHaveText(/^1 row/);
    await expect(page.getByRole('button', { name: 'Run', exact: true })).toBeFocused();
    expect(new URL(page.url()).searchParams.has('run')).toBe(false);
  });

  test("a zero-parameter card's Run runs in one click", async ({ page }) => {
    await page.goto(`/queries?Name=${encodeURIComponent(`qux url zero ${run}`)}`);
    await page.getByRole('link', { name: `Run qux url zero ${run}`, exact: true }).click();
    await expect(status(page)).toHaveText(/^1 row · [\d.]+ s$/);
    await expect(page.getByRole('button', { name: 'Run', exact: true })).toBeFocused();
    await expect(page.locator('.query-results table')).toHaveCount(1);
  });

  test("a parameterised card's Run… asks for the first missing value and does not run", async ({ page }) => {
    let runs = 0;
    page.on('request', r => { if (isRun(r.url())) runs++; });
    await page.goto(`/queries?Name=${encodeURIComponent(`qux url two ${run}`)}`);
    await page.getByRole('link', { name: `Run qux url two ${run}: enter parameters first` }).click();
    await expect(page.getByLabel('a', { exact: true })).toBeFocused();
    await expect(status(page)).toHaveText('Enter a value for a, then press Enter.');
    await page.goto(`/query?id=${ids.two}&run=1&p.a=5`);
    await expect(page.getByLabel('b', { exact: true })).toBeFocused();
    await expect(status(page)).toHaveText('Enter a value for b, then press Enter.');
    expect(runs).toBe(0);
    await page.keyboard.type('6');
    await page.keyboard.press('Enter');
    await expect(status(page)).toHaveText(/^1 row/);
  });

  test('parameters named constructor, __proto__ and hint round-trip', async ({ page }) => {
    await page.goto(`/query?id=${ids.names}&p.constructor=c1&p.__proto__=p1&p.hint=h1`);
    await expect(page.getByLabel('constructor', { exact: true })).toHaveValue('c1');
    await expect(page.getByLabel('__proto__', { exact: true })).toHaveValue('p1');
    const sent = page.waitForRequest(r => isRun(r.url()));
    await page.getByLabel('hint', { exact: true }).press('Enter');
    expect((await sent).postData()).toBe('{"constructor":"c1","__proto__":"p1","hint":"h1"}');
    await expect(status(page)).toHaveText(/^1 row/);
    const url = new URL(page.url());
    expect([url.searchParams.get('p.constructor'), url.searchParams.get('p.__proto__'), url.searchParams.get('p.hint')]).toEqual(['c1', 'p1', 'h1']);
  });
});
