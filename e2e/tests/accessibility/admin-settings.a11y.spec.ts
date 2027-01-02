import { test, expect } from '../../fixtures/a11y.fixture';

test.describe('a11y: /admin/settings', () => {
  test('passes axe checks', async ({ page, checkA11y }) => {
    await page.goto('/admin/settings');
    // Wait for Alpine components to hydrate and the first row to be present
    await page.waitForSelector('[data-testid="setting-row-max_upload_size"]');
    await checkA11y();
  });

  test('a search with auto-opened details passes axe checks', async ({ page, checkA11y }) => {
    await page.goto('/admin/settings');
    await page.locator('#settings-search').fill('403');
    await expect(page.locator('#row-remote_user_agent details[data-more-detail]')).toHaveAttribute('open', '');
    await checkA11y();
  });

  test('the no-results state passes axe checks', async ({ page, checkA11y }) => {
    await page.goto('/admin/settings');
    await page.locator('#settings-search').fill('zzqqxx');
    await expect(page.getByTestId('settings-empty-state')).toBeVisible();
    await checkA11y();
  });

  test('the scrolled rail at 1280x600 passes axe checks', async ({ page, checkA11y }) => {
    await page.setViewportSize({ width: 1280, height: 600 });
    await page.goto('/admin/settings');
    await expect(page.getByTestId('ai-mrql-profile').getByLabel('Provider', { exact: true })).toBeEnabled();
    await page.mouse.wheel(0, 2500);
    await checkA11y();
  });

  test('AI settings with advanced controls expanded pass axe checks', async ({ page, checkA11y }) => {
    await page.goto('/admin/settings');
    const ai = page.getByTestId('ai-settings');
    await expect(ai.getByTestId('ai-mrql-profile').getByLabel('Provider', { exact: true })).toBeEnabled();
    // While these two are off, their forms show nothing but the provider.
    await ai.getByTestId('ai-plugin-profile').getByLabel('Provider', { exact: true }).selectOption('openai');
    await ai.getByTestId('ai-assistant-profile').getByLabel('Provider', { exact: true }).selectOption('openai');
    for (const summary of await ai.locator('summary').all()) await summary.click();
    await checkA11y();
  });
});
