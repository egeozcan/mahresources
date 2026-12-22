/**
 * E2E tests for [mrql pager="true"]: Previous and Next swap a page of results
 * in place, in a sidebar, inside [lazy] and in the lightbox, with several
 * pagers on one page.
 */
import { test, expect } from '../../fixtures/base.fixture';
import path from 'path';

const TASKS = `[mrql query='type = note AND name ~ "Task *" AND owner = $this.id ORDER BY name' limit="2" pager="true"]
  [header]<ul class="tasks" x-data="{ picked: 'none' }">[/header]
  <li><button type="button" class="pick" @click="picked = $el.textContent.trim()">[property path="Name"]</button></li>
  [footer]<li class="picked" x-text="'Picked ' + picked"></li></ul>[/footer]
[/mrql]`;
const IDEAS = `[lazy][mrql query='type = note AND name ~ "Idea *" ORDER BY name' limit="3" format="list" pager="true"][/lazy]`;

test.describe('[mrql pager="true"]', () => {
  let categoryId: number;
  let resourceCategoryId: number;
  let groupId: number;
  let resourceId: number;
  const noteIds: number[] = [];

  test.beforeAll(async ({ apiClient }) => {
    const stamp = Date.now();
    categoryId = (await apiClient.createCategory(`Pager Groups ${stamp}`, undefined, {
      CustomHeader: `<section class="tasks-wrap">${TASKS}</section>`,
      CustomSidebar: `<div class="ideas-wrap">${IDEAS}</div>`,
    })).ID;
    resourceCategoryId = (await apiClient.createResourceCategory(`Pager Resources ${stamp}`, 'pager', {
      CustomLightbox: `[mrql query='type = note AND name ~ "Task *" ORDER BY name' limit="2" format="list" pager="true"]`,
    })).ID;
    groupId = (await apiClient.createGroup({ name: `Pager Group ${stamp}`, categoryId })).ID;
    for (let i = 1; i <= 5; i++) noteIds.push((await apiClient.createNote({ name: `Task ${i}`, ownerId: groupId })).ID);
    for (let i = 1; i <= 4; i++) noteIds.push((await apiClient.createNote({ name: `Idea ${i}`, ownerId: groupId })).ID);
    resourceId = (await apiClient.createResource({
      filePath: path.join(__dirname, '../../test-assets/sample-image-21.png'),
      name: `Pager Image ${stamp}`,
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

  test('walks the pages without a page load, keeping the layout, focus and Alpine content', async ({ page }) => {
    await page.goto(`/group?id=${groupId}`);
    await page.evaluate(() => ((window as any).__pagerNoReload = true));
    const wrap = page.locator('.tasks-wrap');
    const bar = wrap.getByRole('navigation');
    const names = wrap.locator('.pick');
    await expect(names).toHaveText(['Task 1', 'Task 2']);
    await expect(bar).toContainText('Showing 1-2 of 5');
    await expect(bar.getByRole('button', { name: 'Previous page' })).toHaveCount(0);

    await bar.getByRole('button', { name: 'Next page' }).click();
    await expect(names).toHaveText(['Task 3', 'Task 4']);
    await expect(wrap.locator('ul.tasks')).toHaveCount(1);
    await expect(bar).toContainText('Showing 3-4 of 5');
    await expect(bar.getByRole('button', { name: 'Next page' })).toBeFocused();
    await expect(page.locator('[aria-live="polite"]', { hasText: 'Showing 3-4 of 5' })).toHaveCount(1);

    // The new page is live: its Alpine scope was started once.
    await names.first().click();
    await expect(wrap.locator('.picked')).toHaveText('Picked Task 3');

    // The last page has no Next, so focus moves to the bar.
    await bar.getByRole('button', { name: 'Next page' }).focus();
    await page.keyboard.press('Enter');
    await expect(names).toHaveText(['Task 5']);
    await expect(bar.getByRole('button', { name: 'Next page' })).toHaveCount(0);
    await expect(bar).toBeFocused();

    // Tab goes on from there.
    await page.keyboard.press('Tab');
    await expect(bar.getByRole('button', { name: 'Previous page' })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(names).toHaveText(['Task 3', 'Task 4']);
    expect(await page.evaluate(() => (window as any).__pagerNoReload)).toBe(true);
  });

  test('a pager inside [lazy] is independent of the other one on the page', async ({ page }) => {
    await page.goto(`/group?id=${groupId}`);
    const ideas = page.locator('.ideas-wrap');
    await ideas.scrollIntoViewIfNeeded();
    await expect(ideas.getByRole('link', { name: 'Idea 1' })).toBeVisible();
    await expect(page.getByRole('navigation', { name: 'Result pages', exact: true })).toHaveCount(1);
    await expect(page.getByRole('navigation', { name: 'Result pages (2)', exact: true })).toHaveCount(1);

    await ideas.getByRole('button', { name: 'Next page' }).click();
    await expect(ideas.getByRole('link', { name: 'Idea 4' })).toBeVisible();
    await expect(ideas.getByRole('link', { name: 'Idea 1' })).toHaveCount(0);
    await expect(page.locator('.tasks-wrap .pick')).toHaveText(['Task 1', 'Task 2']);

    await page.locator('.tasks-wrap').getByRole('button', { name: 'Next page' }).click();
    await expect(page.locator('.tasks-wrap .pick')).toHaveText(['Task 3', 'Task 4']);
    await expect(ideas.getByRole('link', { name: 'Idea 4' })).toBeVisible();
  });

  test('a failed request keeps the page, says so, and can be tried again', async ({ page }) => {
    await page.goto(`/group?id=${groupId}`);
    const wrap = page.locator('.tasks-wrap');
    const next = wrap.getByRole('button', { name: 'Next page' });
    await page.route('**/v1/shortcodes/deferred', (route) => route.fulfill({ status: 500, body: '{}' }));
    await next.click();
    await expect(page.locator('[aria-live="assertive"]', { hasText: 'Could not load these results' })).toHaveCount(1);
    await expect(wrap.locator('.pick')).toHaveText(['Task 1', 'Task 2']);
    await expect(next).toBeFocused();
    await page.unroute('**/v1/shortcodes/deferred');
    await next.click();
    await expect(wrap.locator('.pick')).toHaveText(['Task 3', 'Task 4']);
  });

  test('works in the lightbox and leaves the resource alone', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${groupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${resourceId}"]`).click();
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await lightbox.getByRole('button', { name: 'Resource info' }).click();
    const panel = lightbox.locator('[data-edit-panel]');
    await expect(panel.getByRole('link', { name: 'Task 1' })).toBeVisible();
    await panel.getByRole('button', { name: 'Next page' }).focus();
    await page.keyboard.press('Enter');
    await expect(panel.getByRole('link', { name: 'Task 3' })).toBeVisible();
    await expect(panel.getByRole('button', { name: 'Next page' })).toBeFocused();
    await expect(lightbox).toBeVisible();
    await expect(panel).toBeVisible();
  });
});
