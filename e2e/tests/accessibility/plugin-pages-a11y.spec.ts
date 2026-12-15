/**
 * axe over the structured plugin pages: the directory, the generated home, a
 * listed page, a context page, a docs item, the 404 and handler-error states,
 * the Plugins dropdown (unfiltered and filtered) and the open mobile panel, at
 * 1280px, 390px and 320px (the 320px run doubles as the 400% zoom check).
 *
 * Zero violations are allowed. The rules this change leans on are asserted by
 * name: `region` (the title section is a labelled region), `landmark-unique`
 * (Breadcrumb, "<Label> pages" and Main differ), `heading-order` (h1 then h2)
 * and `scrollable-region-focusable` (the scrolling strip holds focusable links).
 */
import { test, expect } from '../../fixtures/a11y.fixture';
import AxeBuilder from '@axe-core/playwright';
import type { Page } from '@playwright/test';
import { WCAG_AA_TAGS, formatViolations } from '../../helpers/accessibility/axe-helper';
import { NAV_PLUGINS, enablePlugins, restorePlugins, type PluginStateSnapshot } from '../../helpers/plugin-pages';

const WIDTHS = [1280, 390, 320];

let before: PluginStateSnapshot | undefined;

test.beforeEach(async ({ apiClient }) => {
  before = await enablePlugins(apiClient, NAV_PLUGINS);
});

test.afterEach(async ({ apiClient }) => {
  await restorePlugins(apiClient, before);
});

/** The panel fades in over 150 to 200ms; axe must not read colours mid-transition. */
async function settled(page: Page, selector: string) {
  await expect
    .poll(() => page.evaluate((sel) => getComputedStyle(document.querySelector(sel)!).opacity, selector))
    .toBe('1');
}

async function scan(page: Page, label: string, named: string[] = []) {
  // test-banner is enabled so the dropdown holds more than 12 entries. Its page_top
  // injection is a bare div outside every landmark, which is the fixture's, not
  // the plugin pages', and is excluded.
  const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).exclude('[data-testid="plugin-banner"]').analyze();
  expect(results.violations, `${label}\n${formatViolations(results.violations)}`).toEqual([]);
  const passed = new Set(results.passes.map((r) => r.id));
  for (const id of named) expect(passed.has(id), `${label}: axe rule ${id} should have passed`).toBe(true);
}

for (const width of WIDTHS) {
  test.describe(`at ${width}px`, () => {
    test.beforeEach(async ({ page }) => {
      await page.setViewportSize({ width, height: width === 1280 ? 800 : 740 });
    });

    test('the directory and the generated home', async ({ page }) => {
      await page.goto('/plugins');
      await scan(page, `/plugins at ${width}`, ['region', 'landmark-unique']);
      await page.goto('/plugins/test-pages-lite');
      await scan(page, `/plugins/test-pages-lite at ${width}`, ['region', 'landmark-unique', 'heading-order']);
    });

    test('the index page (hide_sidebar)', async ({ page }) => {
      await page.goto('/plugins/test-pages');
      await scan(page, `/plugins/test-pages at ${width}`, ['region', 'landmark-unique']);
    });

    test('a listed page: the strip is a focusable scroll region', async ({ page }) => {
      await page.goto('/plugins/test-pages/reports/monthly');
      const named = ['region', 'landmark-unique', 'heading-order'];
      if (width < 900) named.push('scrollable-region-focusable');
      await scan(page, `reports/monthly at ${width}`, named);
    });

    test('a context page and a docs item', async ({ page }) => {
      await page.goto('/plugins/test-pages/reports/monthly/detail');
      await scan(page, `reports/monthly/detail at ${width}`, ['region', 'landmark-unique']);

      await page.goto('/plugins/test-pages/docs');
      const item = page.locator('#main-content a[href^="/plugins/test-pages/docs/"]').first();
      const href = await item.getAttribute('href');
      expect(href).toBeTruthy();
      await page.goto(href!);
      await scan(page, `${href} at ${width}`, ['region', 'landmark-unique']);
    });

    test('the not-found and handler-error states', async ({ page }) => {
      await page.goto('/plugins/test-pages/nope');
      await scan(page, `404 at ${width}`, ['region', 'landmark-unique']);
      await page.goto('/plugins/test-pages/broken');
      await scan(page, `handler error at ${width}`, ['region', 'landmark-unique']);
    });
  });
}

test('/notes with the Plugins dropdown open, unfiltered and filtered', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto('/notes');
  const button = page.locator('.navbar-links').getByRole('button', { name: /^Plugins/ });
  await button.click();
  await expect(page.locator('#plugins-nav-panel')).toBeVisible();
  await settled(page, '#plugins-nav-panel');
  await scan(page, 'dropdown open');

  await page.locator('#plugin-nav-filter').fill('alpha');
  await expect(page.locator('#plugins-nav-panel [aria-live="polite"]')).toHaveText('1 page shown');
  await scan(page, 'dropdown filtered');

  await page.locator('#plugin-nav-filter').fill('zzzz-nothing');
  await expect(page.locator('#plugins-nav-panel [aria-live="polite"]')).toHaveText('No pages match');
  await scan(page, 'dropdown with no match');
});

// WCAG 1.4.11: the filter field's boundary must reach 3:1 against what is
// behind it. axe does not check non-text contrast, so this measures it.
async function filterBorderContrast(page: import('@playwright/test').Page, selector: string): Promise<number> {
  return page.locator(selector).evaluate((input) => {
    const parse = (c: string) => (c.match(/[\d.]+/g) || []).map(Number);
    const backdrop = (el: Element | null): number[] => {
      for (let e = el; e; e = e.parentElement) {
        const [r, g, b, a = 1] = parse(getComputedStyle(e).backgroundColor);
        if (a > 0) return [r, g, b];
      }
      return [255, 255, 255];
    };
    const lum = ([r, g, b]: number[]) => {
      const f = (v: number) => { v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; };
      return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
    };
    const bg = backdrop(input.parentElement);
    const [r, g, b, a = 1] = parse(getComputedStyle(input).borderTopColor);
    const border = [r, g, b].map((v, i) => v * a + bg[i] * (1 - a));
    const [hi, lo] = [lum(border), lum(bg)].sort((x, y) => y - x);
    return (hi + 0.05) / (lo + 0.05);
  });
}

test('the filter field boundary has 3:1 contrast, desktop and mobile', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto('/notes');
  await page.locator('.navbar-links').getByRole('button', { name: /^Plugins/ }).click();
  await expect(page.locator('#plugin-nav-filter')).toBeVisible();
  expect(await filterBorderContrast(page, '#plugin-nav-filter')).toBeGreaterThanOrEqual(3);

  await page.setViewportSize({ width: 390, height: 800 });
  await page.goto('/notes');
  await page.getByRole('button', { name: 'Toggle menu' }).click();
  await expect(page.locator('#plugin-nav-filter-mobile')).toBeVisible();
  expect(await filterBorderContrast(page, '#plugin-nav-filter-mobile')).toBeGreaterThanOrEqual(3);
});

for (const width of [390, 320]) {
  test(`the open mobile panel at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 740 });
    await page.goto('/notes');
    await page.getByRole('button', { name: 'Toggle menu' }).click();
    const panel = page.locator('#navbar-mobile-panel');
    await expect(panel).toBeVisible();
    await settled(page, '#navbar-mobile-panel');
    await scan(page, `mobile panel at ${width}`);

    await page.locator('#plugin-nav-filter-mobile').fill('alpha');
    await expect(panel.locator('[aria-live="polite"]')).toHaveText('1 page shown');
    await scan(page, `mobile panel filtered at ${width}`);
  });
}
