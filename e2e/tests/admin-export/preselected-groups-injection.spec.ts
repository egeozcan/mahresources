import { test, expect } from '../../fixtures/base.fixture';

// Issue #151: ?groups= sat inside a single-quoted JS string in the page's
// x-data with HTML escaping only, so a crafted link ran script on page load.
test('a crafted ?groups= does not run script, and its numeric IDs still preselect', async ({ page, apiClient }) => {
  const timestamp = Date.now();
  const category = await apiClient.createCategory(`InjExportCat_${timestamp}`);
  const group = await apiClient.createGroup({ name: `InjExport_${timestamp}`, categoryId: category.ID });

  const errors: string[] = [];
  page.on('pageerror', e => errors.push(e.message));

  const payload = `${group.ID},'});window.__xss151=1;({a:'`;
  await page.goto(`/admin/export?groups=${encodeURIComponent(payload)}`);
  await page.waitForLoadState('load');

  await expect(page.getByText(`InjExport_${timestamp}`)).toBeVisible({ timeout: 10000 });
  expect(await page.evaluate(() => (window as unknown as { __xss151?: number }).__xss151)).toBeUndefined();
  expect(errors).toEqual([]);
});
