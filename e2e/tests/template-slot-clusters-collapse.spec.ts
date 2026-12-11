/**
 * The slot clusters in the Custom Templates section of the category, resource
 * category and note type editors are disclosures, closed on load. A cluster
 * opens on its summary, and opens by itself when a slot inside it is filled
 * from outside it (a preset, a copy, a bundle import or a revision load), so a
 * change the author did not type is never hidden. The Reuse a template panel
 * above them is a disclosure too: open on create pages, closed on edit pages,
 * and it opens by itself when a revision load reports into it.
 */
import { test, expect } from '../fixtures/base.fixture';

for (const path of ['/category/new', '/resourceCategory/new', '/noteType/new']) {
  test(`${path}: the Reuse a template panel starts open, where starting from something matters most`, async ({ page }) => {
    await page.goto(path);
    const panel = page.getByTestId('template-bundle-tools');
    await expect(panel).toHaveJSProperty('open', true);
    await expect(panel.locator('> summary')).toHaveText('Preset, copy or bundle file');
    await expect(page.locator('#tb-preset')).toBeVisible();
  });
}

test('an edit page keeps the Reuse a template panel collapsed until its summary is clicked', async ({ page, apiClient }) => {
  const cat = await apiClient.createCategory(`Collapse Edit ${Date.now()}`, undefined, { CustomHeader: '<p>one</p>' });
  await page.goto(`/category/edit?id=${cat.ID}`);
  const panel = page.getByTestId('template-bundle-tools');
  await expect(panel).toHaveJSProperty('open', false);
  await expect(page.locator('#tb-preset')).toBeHidden();
  await panel.locator('> summary').click();
  await expect(panel).toHaveJSProperty('open', true);
  await expect(page.locator('#tb-preset')).toBeVisible();
});

test('a revision loaded from a link opens the Reuse a template panel and focuses its notice', async ({ page, apiClient }) => {
  const name = `Collapse Rev ${Date.now()}`;
  const cat = await apiClient.createCategory(name, undefined, { CustomHeader: '<p>one</p>' });
  const resp = await page.request.post('/v1/category', { form: { ID: String(cat.ID), name, CustomHeader: '<p>two</p>' } });
  expect(resp.ok()).toBeTruthy();

  await page.goto(`/category/edit?id=${cat.ID}&loadRevision=1`);
  const notice = page.getByTestId('revision-load-notice');
  await expect(notice).toContainText('Loaded revision #1');
  await expect(page.getByTestId('template-bundle-tools')).toHaveJSProperty('open', true);
  await expect(notice).toBeVisible();
  await expect(notice).toBeFocused();
});
