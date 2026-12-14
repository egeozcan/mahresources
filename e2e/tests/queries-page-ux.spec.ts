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
