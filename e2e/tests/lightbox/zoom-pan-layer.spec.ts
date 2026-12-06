import { test, expect } from '../../fixtures/base.fixture';
import type { Page } from '@playwright/test';
import path from 'path';

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const IMG = '[data-lightbox-media] img';

// Panning or zooming a large image re-rastered all of it on every move. While a gesture
// runs the image is promoted to its own compositor layer (will-change: transform), so
// moves only shift a texture. The hint must go away when the gesture ends, or the layer
// stays rastered at its old scale and a zoomed image stays blurry.
test.describe('Lightbox zoom/pan compositor layer', () => {
  let categoryId: number;
  let ownerGroupId: number;
  let resourceId: number;
  const testRunId = Date.now();

  test.beforeAll(async ({ apiClient }) => {
    const category = await apiClient.createCategory(`Zoom Layer Category ${testRunId}`, 'Lightbox zoom layer tests');
    categoryId = category.ID;
    const owner = await apiClient.createGroup({ name: `Zoom Layer Owner ${testRunId}`, categoryId });
    ownerGroupId = owner.ID;
    const resource = await apiClient.createResource({
      filePath: path.join(__dirname, '../../test-assets/sample-image-13.png'),
      name: `Zoom Layer Image ${testRunId}`,
      ownerId: ownerGroupId,
    });
    resourceId = resource.ID;
  });

  test.afterAll(async ({ apiClient }) => {
    try { await apiClient.deleteResource(resourceId); } catch { /* ignore */ }
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId);
    if (categoryId) await apiClient.deleteCategory(categoryId);
  });

  async function openViewer(page: Page) {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${resourceId}"]`).click();
    await expect(page.locator(LIGHTBOX)).toBeVisible();
    await page.waitForFunction((sel) => {
      const img = document.querySelector(sel) as HTMLImageElement | null;
      return !!img && img.complete && img.naturalWidth > 0 && img.clientWidth > 0;
    }, IMG);
  }

  const willChange = (page: Page) =>
    page.evaluate((sel) => getComputedStyle(document.querySelector(sel)!).willChange, IMG);

  test('a drag-pan holds the layer for the whole drag and releases it after', async ({ page }) => {
    await openViewer(page);
    await page.evaluate(() => (window as any).Alpine.store('lightbox').setZoomLevel(3));
    await expect.poll(() => willChange(page)).toBe('auto');

    const box = (await page.locator(IMG).boundingBox())!;
    const x = box.x + box.width / 2;
    const y = box.y + box.height / 2;
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x - 40, y - 20, { steps: 4 });
    // Paused mid-drag, past the 100 ms wheel/touch settle: still one gesture.
    await page.waitForTimeout(300);
    expect(await willChange(page)).toBe('transform');

    await page.mouse.up();
    await expect.poll(() => willChange(page)).toBe('auto');
    expect(await page.evaluate(() => (window as any).Alpine.store('lightbox').panX)).not.toBe(0);
  });

  test('a ctrl+wheel zoom releases the layer once it settles', async ({ page }) => {
    await openViewer(page);
    const box = (await page.locator(IMG).boundingBox())!;
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);

    await page.keyboard.down('Control');
    for (let i = 0; i < 5; i++) await page.mouse.wheel(0, -40);
    await page.keyboard.up('Control');

    await expect
      .poll(() => page.evaluate(() => (window as any).Alpine.store('lightbox').zoomLevel))
      .toBeGreaterThan(1);
    await expect.poll(() => willChange(page)).toBe('auto');
  });
});
