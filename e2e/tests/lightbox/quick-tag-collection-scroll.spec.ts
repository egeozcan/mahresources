import { test, expect } from '../../fixtures/base.fixture';
import { uniqueAssetFile } from '../../helpers/unique-upload';
import path from 'path';

// Opening a collection scrolls the quick-tag panel so the drawer under the slot's row is in view,
// without pushing the opened slot itself out of sight above the panel's sticky header.

type Tag = { ID: number; Name: string };

test.describe('Quick-tag collection scroll', () => {
  test.describe.configure({ mode: 'serial' });
  // Short enough that the bottom row's drawer opens below the fold.
  test.use({ viewport: { width: 1280, height: 720 } });

  let categoryId: number;
  let ownerGroupId: number;
  let resourceId: number;
  const runId = Date.now() + Math.floor(Math.random() * 100000);
  const tags: Tag[] = [];

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`CollScroll Category ${runId}`, 'Collection scroll tests')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `CollScroll Owner ${runId}`, categoryId })).ID;
    resourceId = (await apiClient.createResource({
      filePath: uniqueAssetFile(path.join(__dirname, '../../test-assets/sample-image-29.png')),
      name: `CollScroll Image ${runId}`,
      ownerId: ownerGroupId,
    })).ID;
    for (let i = 0; i < 10; i++) tags.push(await apiClient.createTag(`CollScroll${i}-${runId}`));
  });

  test.afterAll(async ({ apiClient }) => {
    if (resourceId) await apiClient.deleteResource(resourceId).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
    for (const t of tags) await apiClient.deleteTag(t.ID).catch(() => {});
  });

  async function openPanel(page: any) {
    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');
    const collection = tags.map(t => ({ id: t.ID, name: t.Name }));
    const quickSlots = [0, 1, 2, 3].map(() => Array(9).fill(null));
    // Slot 1 sits in the bottom row of the numpad grid, the row nearest the fold.
    quickSlots[0][0] = collection;
    await page.evaluate(async (value: unknown) => {
      await fetch('/v1/account/settings/quickTags', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ value }),
      });
    }, { version: 3, quickSlots, recentTags: Array(9).fill(null) });
    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');
    await page.locator('[data-lightbox-item]').first().click();
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();
    await page.keyboard.press('t');
    const panel = lightbox.locator('[data-quick-tag-panel]');
    await expect(panel).toBeVisible();
    await expect(panel.locator('[data-tag-editor-input]')).toBeVisible({ timeout: 10000 });
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());
    return panel;
  }

  // Bottom of the drawer and top of the opened slot, relative to the panel's visible area
  // (below its sticky header).
  function geometry(page: any) {
    return page.evaluate(() => {
      const panel = document.querySelector('[data-quick-tag-panel]') as HTMLElement;
      const header = panel.firstElementChild as HTMLElement;
      const drawer = panel.querySelector('[data-collection-drawer]') as HTMLElement | null;
      const slot = panel.querySelector('button[data-quick-slot="0"]') as HTMLElement;
      const p = panel.getBoundingClientRect();
      const visibleTop = p.top + header.getBoundingClientRect().height;
      return {
        scrollTop: panel.scrollTop,
        canScroll: panel.scrollHeight > panel.clientHeight,
        drawerBottomOverflow: drawer ? drawer.getBoundingClientRect().bottom - p.bottom : null,
        slotTopFromVisibleTop: slot.getBoundingClientRect().top - visibleTop,
      };
    });
  }

  test('opening a collection below the fold scrolls its drawer into view', async ({ page }) => {
    const panel = await openPanel(page);
    await expect.poll(async () => (await geometry(page)).scrollTop).toBe(0);

    // By key, not click: a click would scroll the slot into view on its own.
    await page.keyboard.press('1');
    await expect(panel.locator('[data-collection-drawer]')).toBeVisible();

    const g0 = await geometry(page);
    expect(g0.canScroll, 'the test viewport must put the drawer below the fold').toBe(true);

    await expect.poll(async () => (await geometry(page)).drawerBottomOverflow).toBeLessThanOrEqual(1);
    const g = await geometry(page);
    expect(g.scrollTop).toBeGreaterThan(0);
    expect(g.slotTopFromVisibleTop).toBeGreaterThanOrEqual(0);
  });

  test('a drawer taller than the panel keeps its slot in view', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 420 });
    const panel = await openPanel(page);
    expect((await geometry(page)).slotTopFromVisibleTop, 'the slot must start below the fold')
      .toBeGreaterThan(await panel.evaluate((el: HTMLElement) => el.clientHeight));
    await page.keyboard.press('1');
    await expect(panel.locator('[data-collection-drawer]')).toBeVisible();

    await expect.poll(async () => (await geometry(page)).scrollTop).toBeGreaterThan(0);
    // Let the short animation settle.
    await page.waitForTimeout(400);
    const g = await geometry(page);
    expect(g.slotTopFromVisibleTop).toBeGreaterThanOrEqual(0);
    expect(g.slotTopFromVisibleTop).toBeLessThan(40);
  });
});
