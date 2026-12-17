import { test, expect } from '../../fixtures/base.fixture';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { buildGif, solid } from '../../helpers/gifBuilder';

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';

/**
 * A frame saved from an animated image joins the gallery when the viewer closes, the same way
 * a saved video frame does (video-frame-capture.spec.ts): the shared Save frame flow refreshes
 * the list behind the viewer, and the new card must be reachable by stepping.
 */
test.describe('Lightbox: a frame saved from an animation joins the gallery', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  const created: number[] = [];

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Anim Gallery ${runId}`, 'saved frames')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Anim Gallery ${runId}`, categoryId })).ID;
    // Four solid frames with a run-specific pixel pattern, so the saved PNG is new bytes on every
    // run and the server's hash dedup cannot hand back another run's resource.
    const w = 32;
    const h = 16;
    const frames = [0, 1, 2, 3].map((c) => {
      const pixels = solid(w, h, c);
      for (let bit = 0; bit < 32; bit++) if ((runId >> bit) & 1) pixels[bit] = (c + 1) % 4;
      return { width: w, height: h, pixels, delayCs: 20 };
    });
    const file = path.join(os.tmpdir(), `media-frame-gallery-${runId}.gif`);
    fs.writeFileSync(file, buildGif(w, h, frames, 0));
    const gif = await apiClient.createResource({ filePath: file, name: `Gallery GIF ${runId}`, ownerId: ownerGroupId, contentType: 'image/gif' });
    const png = await apiClient.createResource({
      filePath: path.join(__dirname, '../../test-assets/sample-image-2.png'),
      name: `Gallery PNG ${runId}`,
      ownerId: ownerGroupId,
    });
    created.push(gif.ID, png.ID);
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of created) await apiClient.deleteResource(id).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  test('the saved frame is in the list after close, and stepping reaches every card', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${created[0]}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox).toBeVisible();
    await expect(lightbox.locator('[data-anim-canvas]')).toHaveAttribute('data-anim-frame', /^\d+$/);

    await lightbox.locator('[data-media-next-frame]').click();
    const response = page.waitForResponse((r) => r.url().includes('/v1/resources/frame') && r.request().method() === 'POST');
    await lightbox.locator('[data-capture-frame]').click();
    const saved = await response;
    expect(saved.status()).toBe(200);
    const frameId = (await saved.json()).id as number;
    created.push(frameId);
    await expect(page.locator('[data-frame-card]')).toHaveAttribute('data-status', 'saved');

    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden();
    const frameCard = page.locator(`[data-lightbox-item][data-resource-id="${frameId}"]`);
    await expect(frameCard).toBeVisible();

    const listed = await page.locator('[data-lightbox-item]').evaluateAll((els) =>
      els.map((el) => Number((el as HTMLElement).dataset.resourceId)),
    );
    expect(listed).toContain(frameId);
    const currentId = () => page.evaluate(() => (window as any).Alpine.store('lightbox').getCurrentItem()?.id);

    await frameCard.click();
    await expect(lightbox).toBeVisible();
    await expect.poll(currentId).toBe(frameId);
    const reached = new Set<number>([frameId]);
    let previous = frameId;
    for (let i = 1; i < listed.length; i++) {
      await page.keyboard.press('ArrowRight');
      await expect.poll(currentId).not.toBe(previous);
      previous = await currentId();
      reached.add(previous);
    }
    expect([...reached].sort()).toEqual([...listed].sort());
  });
});
