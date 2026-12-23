/**
 * Accessibility of [mrql pager="true"]: each bar is a landmark of its own name,
 * its buttons are named and reached after the results, before and after a swap,
 * and in the lightbox.
 */
import { test, expect } from '../../fixtures/a11y.fixture';
import path from 'path';

const PAGER = `[mrql query='type = note AND name ~ "Pager a11y *" ORDER BY name' limit="2" format="list" pager="true"]`;

test.describe('[mrql pager="true"] accessibility', () => {
  let categoryId: number;
  let resourceCategoryId: number;
  let groupId: number;
  let resourceId: number;
  const noteIds: number[] = [];

  test.beforeAll(async ({ apiClient }) => {
    const stamp = Date.now();
    categoryId = (await apiClient.createCategory(`Pager A11y Groups ${stamp}`, undefined, {
      CustomHeader: `<div class="first">${PAGER}</div><div class="second">${PAGER}</div>`,
    })).ID;
    resourceCategoryId = (await apiClient.createResourceCategory(`Pager A11y Resources ${stamp}`, 'pager', { CustomLightbox: PAGER })).ID;
    groupId = (await apiClient.createGroup({ name: `Pager A11y ${stamp}`, categoryId })).ID;
    for (let i = 1; i <= 5; i++) noteIds.push((await apiClient.createNote({ name: `Pager a11y ${i}`, ownerId: groupId })).ID);
    resourceId = (await apiClient.createResource({
      filePath: path.join(__dirname, '../../test-assets/sample-image-21.png'),
      name: `Pager A11y Image ${stamp}`,
      ownerId: groupId,
      resourceCategoryId,
    })).ID;
  });

  test.afterAll(async ({ apiClient }) => {
    if (resourceId) await apiClient.deleteResource(resourceId).catch(() => {});
    for (const id of noteIds) await apiClient.deleteNote(id).catch(() => {});
    if (groupId) await apiClient.deleteGroup(groupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
    if (resourceCategoryId) await apiClient.deleteResourceCategory(resourceCategoryId).catch(() => {});
  });

  test('two pagers on a page have no violations, before and after a swap', async ({ page, checkA11y }) => {
    await page.goto(`/group?id=${groupId}`);
    await page.waitForLoadState('load');
    const second = page.locator('.second');
    await expect(page.getByRole('navigation', { name: 'Result pages (2)' })).toBeVisible();
    await checkA11y();

    await second.getByRole('button', { name: 'Next page' }).click();
    await expect(second.getByRole('link', { name: 'Pager a11y 3' })).toBeVisible();
    await expect(second.getByRole('navigation', { name: 'Result pages (2)' })).toBeVisible();
    await checkA11y();

    // The last page, with focus parked on the bar.
    await second.getByRole('button', { name: 'Next page' }).click();
    await expect(second.getByRole('navigation')).toBeFocused();
    await checkA11y();
  });

  test('keyboard: the results, then Previous and Next', async ({ page }) => {
    await page.goto(`/group?id=${groupId}`);
    const first = page.locator('.first');
    await first.getByRole('button', { name: 'Next page' }).focus();
    await page.keyboard.press('Space');
    await expect(first.getByRole('link', { name: 'Pager a11y 4' })).toBeVisible();
    await first.getByRole('link', { name: 'Pager a11y 4' }).focus();
    await page.keyboard.press('Tab');
    await expect(first.getByRole('button', { name: 'Previous page' })).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(first.getByRole('button', { name: 'Next page' })).toBeFocused();
    for (const box of await Promise.all((await first.getByRole('button').all()).map((b) => b.boundingBox()))) {
      expect(box!.height).toBeGreaterThanOrEqual(24);
    }
  });

  test('the pager in the lightbox info panel has no violations', async ({ page, checkComponentA11y }) => {
    await page.goto(`/resources?OwnerId=${groupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${resourceId}"]`).click();
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await lightbox.getByRole('button', { name: 'Resource info' }).click();
    const pager = lightbox.locator('[data-edit-panel] mrql-pager');
    await pager.getByRole('button', { name: 'Next page' }).click();
    await expect(pager).toContainText('Showing 3-4 of 5');
    // The info panel fades in: measure contrast once it is fully opaque.
    await page.evaluate(() => Promise.all(document.getAnimations().map((a) => a.finished.catch(() => {}))));
    await checkComponentA11y('[data-edit-panel] mrql-pager');
  });
});
