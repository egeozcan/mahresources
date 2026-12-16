import path from 'node:path';
import { test, expect } from '../../fixtures/a11y.fixture';

const bars = '[chart title="Tasks by team" query="type = note GROUP BY meta.team COUNT() SUM(meta.hours) AS hours ORDER BY count DESC, meta.team"]';
const line = '[chart title="Starts by month" query="type = note GROUP BY startDate.month COUNT()"]';
const histogram = '[chart title="Time per task" query="type = note GROUP BY BIN(meta.hours, 2) COUNT()"]';

test.describe('[chart] in a template', () => {
  let categoryId: number;
  let groupId: number;
  const notes: number[] = [];

  test.beforeAll(async ({ apiClient }) => {
    const stamp = Date.now();
    categoryId = (await apiClient.createCategory(`Chart project ${stamp}`, '', {
      CustomHeader: `<div class="chart-report">${bars}${line}${histogram}</div>
        [details summary="Daily activity"][chart title="Starts by day" query="type = note GROUP BY startDate.day COUNT()"][/details]`,
    })).ID;
    groupId = (await apiClient.createGroup({ name: `Studio ${stamp}`, categoryId })).ID;
    for (const [i, team] of ['Design', 'Research', 'Design', 'Engineering', 'Design', 'Engineering'].entries()) {
      notes.push((await apiClient.createNote({
        name: `Work ${stamp} ${i}`, ownerId: groupId,
        startDate: `2026-0${[1, 1, 3, 4, 4, 4][i]}-12T12:00`,
        meta: JSON.stringify({ team, hours: [1, 3, 3, 4, 6, 5][i] }),
      })).ID);
    }
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of notes) await apiClient.deleteNote(id);
    await apiClient.deleteGroup(groupId);
    await apiClient.deleteCategory(categoryId);
  });

  test('draws all three charts and switches measures without affecting its neighbours', async ({ page, checkComponentA11y }) => {
    await page.goto(`/group?id=${groupId}`);
    const report = page.locator('.chart-report');
    const teams = report.getByRole('region', { name: 'Tasks by team' });
    const monthly = report.getByRole('region', { name: 'Starts by month' });
    await expect(teams.locator('svg rect')).toHaveCount(3);
    await expect(monthly.locator('svg polyline')).toHaveCount(1);
    await expect(monthly.locator('svg circle')).toHaveCount(4);
    await expect(report.getByRole('region', { name: 'Time per task' }).locator('svg rect')).toHaveCount(4);
    const help = await report.locator('[aria-roledescription="chart"]').evaluateAll(els => els.map(el => el.getAttribute('aria-describedby')));
    expect(new Set(help).size).toBe(3);
    await expect(teams.getByRole('group', { name: /chart|time series/i })).toHaveAccessibleDescription(/arrow keys/);
    await teams.scrollIntoViewIfNeeded();
    const first = (await teams.locator('svg rect').first().boundingBox())!;
    await page.mouse.move(first.x + 5, first.y + first.height / 2);
    await expect(teams.getByRole('status')).toHaveText('Design: 3');
    await teams.getByRole('combobox').selectOption('hours');
    await expect(teams.locator('figcaption')).toContainText('highest 10 at Design');
    await expect(teams.getByRole('status')).toBeEmpty();
    await expect(monthly.locator('figcaption')).toContainText('highest 3 at Apr 2026');
    await teams.getByRole('combobox').press('Tab');
    await expect(teams.getByRole('group', { name: /chart|time series/i })).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect(teams.getByRole('status')).toHaveText('Design: 10');
    await page.keyboard.press('Escape');
    await expect(teams.getByRole('status')).toBeEmpty();
    await page.keyboard.press('Tab');
    await page.keyboard.press('Enter');
    await expect(teams.getByRole('row').nth(1).getByRole('cell')).toHaveText(['Design', '3', '10']);
    await checkComponentA11y('.chart-report');
  });

  test('keeps short category codes distinct', async ({ apiClient, page }) => {
    const cat = await apiClient.createCategory(`Team codes ${Date.now()}`, '', {
      CustomHeader: '[chart title="Team codes" query="type = note GROUP BY meta.WORKING_GROUP COUNT() ORDER BY meta.WORKING_GROUP"]',
    });
    const group = await apiClient.createGroup({ name: 'Test department', categoryId: cat.ID });
    const ids: number[] = [];
    try {
      for (const team of ['DE', 'FR', 'IT', 'US']) {
        ids.push((await apiClient.createNote({
          name: team, ownerId: group.ID, meta: JSON.stringify({ WORKING_GROUP: team }),
        })).ID);
      }
      await page.goto(`/group?id=${group.ID}`);
      const teams = page.getByRole('region', { name: 'Team codes' });
      await expect(teams.locator('.mrql-chart__key-label')).toHaveText(['DE', 'FR', 'IT', 'US']);
      await expect(teams.locator('figcaption')).toContainText('meta.WORKING_GROUP');
      const svg = (await teams.locator('svg.mrql-chart__svg').boundingBox())!;
      for (const title of await teams.locator('.mrql-chart__axis-title').all()) {
        const box = (await title.boundingBox())!;
        expect(box.y).toBeGreaterThanOrEqual(svg.y);
        expect(box.y + box.height).toBeLessThanOrEqual(svg.y + svg.height);
      }
    } finally {
      for (const id of ids) await apiClient.deleteNote(id);
      await apiClient.deleteGroup(group.ID);
      await apiClient.deleteCategory(cat.ID);
    }
  });

  test('fits wide glyphs beside the axis and reads the full team name', async ({ apiClient, page }) => {
    const team = '软件工程师团队共同开发工具集项目';
    const note = await apiClient.createNote({
      name: 'Chart typography', ownerId: groupId, meta: JSON.stringify({ team, hours: 2 }),
    });
    try {
      await page.setViewportSize({ width: 320, height: 800 });
      await page.goto(`/group?id=${groupId}`);
      const teams = page.getByRole('region', { name: 'Tasks by team' });
      const label = teams.locator('.mrql-chart__key-label').filter({ hasText: '软件' });
      await expect(label).toBeVisible();
      const bounds = await label.evaluate(el => (el as SVGTextElement).getBBox().x);
      expect(bounds).toBeGreaterThan(20);
      await teams.getByRole('group', { name: /Bar chart/ }).press('End');
      await expect(teams.getByRole('status')).toHaveText(team + ': 1');
    } finally {
      await apiClient.deleteNote(note.ID);
    }
  });

  test('keeps dense data and focus inside a narrow panel after deferred insertion', async ({ page, checkComponentA11y }) => {
    await page.setViewportSize({ width: 320, height: 800 });
    await page.goto(`/group?id=${groupId}`);
    await page.getByText('Daily activity', { exact: true }).click();
    const daily = page.getByRole('region', { name: 'Starts by day' });
    const plot = daily.locator('[data-chart-plot]');
    const overlay = daily.getByRole('group', { name: /chart|time series/i });
    await overlay.press('End');
    await expect(daily.getByRole('status')).toHaveText('2026-04-12: 3');
    await expect.poll(() => plot.evaluate(el => el.scrollLeft)).toBeGreaterThan(0);
    await overlay.press('Home');
    await expect(daily.getByRole('status')).toHaveText('2026-01-12: 2');
    await expect.poll(() => plot.evaluate(el => el.scrollLeft)).toBe(0);
    await overlay.press('ArrowRight');
    await expect(daily.getByRole('status')).toHaveText('2026-01-13: 0');
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
    await checkComponentA11y('.chart-report');
    await page.emulateMedia({ forcedColors: 'active' });
    await expect(overlay).toHaveCSS('outline-style', 'solid');
  });

  test.describe('without JavaScript', () => {
    test.use({ javaScriptEnabled: false });
    test('the raw table remains usable', async ({ page }) => {
      await page.goto(`/group?id=${groupId}`);
      const teams = page.getByRole('region', { name: 'Tasks by team' });
      await expect(teams.locator('figure')).toBeHidden();
      await teams.getByText('Data table', { exact: true }).click();
      await expect(teams.getByRole('row').nth(1).getByRole('cell')).toHaveText(['Design', '3', '10']);
    });
  });

  test.describe('touch', () => {
    test.use({ hasTouch: true });
    test('edge taps inspect the touched bar without scrolling either axis', async ({ apiClient, page }) => {
      const cat = await apiClient.createCategory(`Touch charts ${Date.now()}`, '', {
        CustomHeader: `<div style="width:274px">
          [chart title="Teams" query="type = note GROUP BY name COUNT() ORDER BY name"]
          [chart title="Hours" query="type = note GROUP BY BIN(meta.hours, 1) COUNT()"]
        </div>`,
      });
      const group = await apiClient.createGroup({ name: 'Touch targets', categoryId: cat.ID });
      const ids: number[] = [];
      try {
        for (let i = 0; i < 30; i++) {
          ids.push((await apiClient.createNote({
            name: 'Team ' + String(i).padStart(2, '0'), ownerId: group.ID, meta: JSON.stringify({ hours: i * 3 }),
          })).ID);
        }
        await page.setViewportSize({ width: 320, height: 800 });
        await page.goto(`/group?id=${group.ID}`);
        for (const [title, index, value] of [['Teams', 15, 'Team 15: 1'], ['Hours', 30, '30–31: 1']] as const) {
          const chart = page.getByRole('region', { name: title, exact: true });
          const plot = chart.locator('[data-chart-plot]');
          await plot.scrollIntoViewIfNeeded();
          const bar = (await plot.locator('svg rect').nth(index).boundingBox())!;
          await page.touchscreen.tap(bar.x + bar.width / 2, bar.y + bar.height / 2);
          expect.soft(await chart.getByRole('status').textContent()).toBe(value);
          expect.soft(await plot.evaluate(el => [el.scrollLeft, el.scrollTop])).toEqual([0, 0]);
        }
      } finally {
        for (const id of ids) await apiClient.deleteNote(id);
        await apiClient.deleteGroup(group.ID);
        await apiClient.deleteCategory(cat.ID);
      }
    });

    test('a tap on a point shows its value', async ({ page }) => {
      await page.goto(`/group?id=${groupId}`);
      const monthly = page.getByRole('region', { name: 'Starts by month' });
      await monthly.scrollIntoViewIfNeeded();
      const dot = (await monthly.locator('circle').nth(1).boundingBox())!;
      await page.touchscreen.tap(dot.x + dot.width / 2, dot.y + dot.height / 2);
      await expect(monthly.locator('.mrql-chart__message')).toHaveText('Feb 2026: 0');
    });
  });

  test('arrow keys in lightbox Info keep the current resource', async ({ page, apiClient }) => {
    const name = `Chart info ${Date.now()}`;
    const category = await apiClient.createResourceCategory(name, '', { CustomLightbox: bars });
    const ids: number[] = [];
    try {
      for (const n of [2, 21]) {
        ids.push((await apiClient.createResource({
          filePath: path.join(__dirname, `../../test-assets/sample-image-${n}.png`),
          name: `${name} ${n}`, ownerId: groupId, resourceCategoryId: category.ID,
        })).ID);
      }
      await page.goto(`/resources?OwnerId=${groupId}`);
      await page.locator(`[data-lightbox-item][data-resource-id="${ids[1]}"]`).click();
      const dialog = page.getByRole('dialog', { name: `${name} 21`, exact: true });
      await expect(dialog.getByRole('button', { name: 'Next', exact: true })).toBeEnabled();
      await dialog.getByRole('button', { name: 'Resource info' }).click();
      await expect(dialog.getByRole('button', { name: 'Close info panel' })).toBeFocused();
      const chart = dialog.getByRole('region', { name: 'Tasks by team' });
      await expect(chart.locator('svg rect')).toHaveCount(3);
      const overlay = chart.getByRole('group', { name: /Bar chart/ });
      for (let i = 0; i < 30 && !(await overlay.evaluate(el => el === document.activeElement)); i++) {
        await page.keyboard.press('Tab');
      }
      await expect(overlay).toBeFocused();
      await page.keyboard.press('ArrowRight');
      await expect(overlay).toBeFocused();
      await expect(chart.getByRole('status')).toHaveText('Design: 3');
      await chart.getByRole('combobox').selectOption('hours');
      await expect(chart.locator('figcaption')).toContainText('highest 10 at Design');
      const summary = chart.locator('summary');
      await summary.press('Space');
      await expect(chart.getByRole('table')).toBeVisible();
      await summary.press('Enter');
      await expect(chart.getByRole('table')).toBeHidden();
      await expect.poll(() => page.evaluate(() => !!document.fullscreenElement)).toBe(false);
      await expect(dialog).toBeVisible();
    } finally {
      for (const id of ids) await apiClient.deleteResource(id);
      await apiClient.deleteResourceCategory(category.ID);
    }
  });
});
