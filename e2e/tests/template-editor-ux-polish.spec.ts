/**
 * Small readability fixes on the Templates section of the category, resource
 * category and note type editors: the intro's order, the "Choose sections"
 * groups, and the slot cluster's preview and CSS disclosure.
 * See docs/plans/2026-12-11-category-template-editor-ux.md.
 */
import { test, expect } from '../fixtures/base.fixture';

const PATHS = ['/category/new', '/resourceCategory/new', '/noteType/new'];

for (const path of PATHS) {
  test.describe(`templates intro on ${path}`, () => {
    test('the Tab help sits directly above Expand all, and the links live in the Reference panel', async ({ page }) => {
      await page.goto(path);
      const help = page.locator('#editor-tab-help');
      const expand = page.getByRole('button', { name: 'Expand all', exact: true });
      const adjacent = await page.evaluate(() => {
        const h = document.getElementById('editor-tab-help')!;
        return h.nextElementSibling?.querySelector('button')?.textContent?.trim();
      });
      expect(adjacent).toBe('Expand all');
      await expect(help).toBeVisible();
      await expect(expand).toBeVisible();
      // No doc links outside the Reference panel.
      expect(await page.locator('#editor-templates a[href*="custom-templates"]').evaluateAll((els) => els.filter((el) => !el.closest('[id$="template-docs-panel"]')).length)).toBe(0);
    });

    test('"Preview against" has no box of its own and a one-line hint', async ({ page }) => {
      await page.goto(path);
      const box = page.locator('[data-template-preview-context]');
      await expect(box).toHaveCSS('border-top-width', '0px');
      await expect(box).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
      const hint = box.locator('p[id^="tp-entity-hint-"]');
      const lh = await hint.evaluate((el) => parseFloat(getComputedStyle(el).lineHeight));
      expect((await hint.boundingBox())!.height).toBeLessThanOrEqual(lh * 2 + 1);
    });

    test('each "Choose sections" group is a fieldset with its own legend', async ({ page }) => {
      await page.goto(path);
      await page.getByText('Choose sections').click();
      const groups = page.locator('[data-testid="template-bundle-sections"] fieldset fieldset');
      expect(await groups.count()).toBeGreaterThan(1);
      const legends = await groups.evaluateAll((els) => els.map((el) => el.querySelector(':scope > legend')?.textContent?.trim()));
      expect(legends.every((l) => l)).toBe(true);
      await expect(page.getByRole('group', { name: 'Detail page' }).first()).toBeVisible();
    });
  });
}

test('an open slot cluster previews in a short frame, with a Taller toggle', async ({ page }) => {
  await page.goto('/category/new');
  await page.getByRole('button', { name: 'Expand all', exact: true }).click();
  // A large slot (Header) starts at 12rem; a small one (Summary) at 10rem.
  const header = page.locator('[data-slot-preview="CustomHeader"] iframe');
  const remH = await page.evaluate(() => parseFloat(getComputedStyle(document.documentElement).fontSize));
  await header.scrollIntoViewIfNeeded();
  expect(Math.round((await header.boundingBox())!.height / remH)).toBe(12);
  const section = page.locator('[data-slot-preview="CustomSummary"]');
  await section.scrollIntoViewIfNeeded();
  const frame = section.locator('iframe');
  const rem = await page.evaluate(() => parseFloat(getComputedStyle(document.documentElement).fontSize));
  expect(Math.round((await frame.boundingBox())!.height / rem)).toBe(10);
  const toggle = section.getByRole('button', { name: /^Taller/ });
  await expect(toggle).toHaveAttribute('aria-pressed', 'false');
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  // One name in both states: aria-pressed carries the state, so the name never contradicts it.
  await expect(toggle).toHaveText(/^Taller/);
  expect(Math.round((await frame.boundingBox())!.height / rem)).toBe(16);
});

test('a whitespace-only saved CSS keeps the nested CSS disclosure closed, like its "CSS only" pill never says', async ({ page }) => {
  const resp = await page.request.post('/v1/category', { form: { name: `Blank CSS ${Date.now()}`, CustomHeaderCSS: '   ', CustomSidebarCSS: '.a { color: red; }' } });
  const cat = await resp.json();
  await page.goto(`/category/edit?id=${cat.ID}`);
  const header = page.locator('[data-template-cluster="CustomHeader"]');
  await expect(header.locator('[data-slot-status]')).toHaveText('Not set');
  await expect(header.locator('details[data-slot-css]')).toHaveJSProperty('open', false);
  const sidebar = page.locator('[data-template-cluster="CustomSidebar"]');
  await expect(sidebar.locator('details[data-slot-css]')).toHaveJSProperty('open', true);
});

// The summary's one-line hint and the open cluster's description say where the
// slot renders; an open cluster shows only the description.
test('an open cluster states where the slot renders once', async ({ page }) => {
  await page.goto('/category/new');
  const cluster = page.locator('details[data-template-cluster="CustomHeader"]');
  const hint = cluster.locator('> summary .slot-hint');
  await expect(hint).toBeVisible();
  await cluster.locator('> summary').click();
  await expect(cluster).toHaveJSProperty('open', true);
  await expect(hint).toBeHidden();
});
