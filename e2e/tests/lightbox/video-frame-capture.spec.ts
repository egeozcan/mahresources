import { test, expect } from '../../fixtures/base.fixture';
import type { Page } from '@playwright/test';
import path from 'path';

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';

/**
 * Save frame: the lightbox saves the video frame on screen as a new image
 * resource that inherits the video's owner and tags, and leaves the video alone.
 */
test.describe.serial('Lightbox: save video frame', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  let tagId: number;
  let videoId: number;
  let imageId: number;
  const frameIds = new Set<number>();

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Frame Category ${runId}`, 'frame capture')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Frame Owner ${runId}`, categoryId })).ID;
    tagId = (await apiClient.createTag(`frame-tag-${runId}`)).ID;
    // The image is created first so the video, newest, opens first.
    imageId = (await apiClient.createResource({
      filePath: path.join(__dirname, '../../test-assets/sample-image-2.png'),
      name: `Frame Still ${runId}`,
      ownerId: ownerGroupId,
    })).ID;
    videoId = (await apiClient.createResource({
      filePath: path.join(__dirname, '../../test-assets/sample-video-vp9.webm'),
      name: `Frame Clip ${runId}.webm`,
      ownerId: ownerGroupId,
    })).ID;
    await apiClient.addTagsToResources([videoId], [tagId]);
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of [...frameIds, videoId, imageId]) {
      try { await apiClient.deleteResource(id); } catch { /* ignore */ }
    }
    try { await apiClient.deleteTag(tagId); } catch { /* ignore */ }
    try { await apiClient.deleteGroup(ownerGroupId); } catch { /* ignore */ }
    try { await apiClient.deleteCategory(categoryId); } catch { /* ignore */ }
  });

  async function openVideo(page: Page) {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${videoId}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox).toBeVisible();
    return lightbox;
  }

  // Pause on an exact position, so the expected name is known.
  async function seek(page: Page, seconds: number) {
    await page.evaluate(async (t) => {
      const video = document.querySelector('[data-lightbox-media] video') as HTMLVideoElement;
      video.pause();
      await new Promise<void>((resolve) => {
        video.addEventListener('seeked', () => resolve(), { once: true });
        video.currentTime = t;
      });
    }, seconds);
  }

  async function savedId(page: Page) {
    const open = page.locator('[data-frame-card-open]');
    await expect(open).toBeVisible();
    const href = await open.getAttribute('href');
    const id = Number(new URL(href!, 'http://x').searchParams.get('id'));
    expect(id).toBeGreaterThan(0);
    frameIds.add(id);
    return id;
  }

  test('saves the frame on screen as a new image that inherits the video', async ({ page, apiClient }) => {
    const lightbox = await openVideo(page);
    const button = lightbox.locator('[data-capture-frame]');
    await expect(button).toBeVisible();
    await expect(button).toBeEnabled();
    await seek(page, 1);

    await button.click();
    const card = page.locator('[data-frame-card]');
    await expect(card).toHaveAttribute('data-status', 'saved');
    await expect(card).toContainText('Frame saved');
    await expect(card).toContainText('0:01.000');
    await expect(card.locator('img')).toBeVisible();
    const id = await savedId(page);

    const frame: any = await apiClient.getResource(id);
    expect(frame.Name).toBe(`Frame Clip ${runId} (frame 0:01.000)`);
    expect(frame.ContentType).toBe('image/png');
    expect(frame.Width).toBe(320);
    expect(frame.Height).toBe(180);
    expect(frame.OwnerId).toBe(ownerGroupId);
    const details = await (await page.request.get(`/resource.json?id=${id}`)).json();
    expect((details.resource.Tags || []).map((t: { ID: number }) => t.ID)).toContain(tagId);

    // The video itself is untouched.
    const versions = await page.request.get(`/v1/resource/versions?resourceId=${videoId}`);
    const list = versions.ok() ? await versions.json() : [];
    expect(Array.isArray(list) ? list.length : 0).toBeLessThanOrEqual(1);
    expect((await apiClient.getResource(videoId)).ContentType).toBe('video/webm');
  });

  test('S saves too, and the same frame twice points at the first copy', async ({ page }) => {
    await openVideo(page);
    await expect(page.locator('[data-capture-frame]')).toBeEnabled();
    await seek(page, 2);
    await page.keyboard.press('s');
    const card = page.locator('[data-frame-card]');
    await expect(card).toHaveAttribute('data-status', 'saved');
    const first = await savedId(page);

    await page.keyboard.press('s');
    await expect(card).toHaveAttribute('data-status', 'duplicate');
    await expect(card).toContainText('Frame already saved');
    expect(await savedId(page)).toBe(first);

    // Dismiss hands focus back to the button.
    await card.locator('[data-frame-card-dismiss]').click();
    await expect(card).toHaveCount(0);
    await expect(page.locator('[data-capture-frame]')).toBeFocused();
  });

  test('the button is not offered for images', async ({ page }) => {
    const lightbox = await openVideo(page);
    await lightbox.locator('button[aria-label="Next"]').click();
    await expect.poll(() => page.evaluate(() => (window as any).Alpine.store('lightbox').getCurrentItem().id)).toBe(imageId);
    await expect(lightbox.locator('[data-capture-frame]')).toBeHidden();
  });

  // Closing refreshes the list behind the viewer, which brings in the saved frame's card. That
  // card has to join the gallery: opened, it steps to the others, and they step back to it.
  test('the saved frame joins the gallery once the viewer closes', async ({ page }) => {
    await openVideo(page);
    await expect(page.locator('[data-capture-frame]')).toBeEnabled();
    await seek(page, 3);
    await page.keyboard.press('s');
    await expect(page.locator('[data-frame-card]')).toHaveAttribute('data-status', 'saved');
    const frameId = await savedId(page);

    await page.keyboard.press('Escape');
    await expect(page.locator(LIGHTBOX)).toBeHidden();
    const frameCard = page.locator(`[data-lightbox-item][data-resource-id="${frameId}"]`);
    await expect(frameCard).toBeVisible();

    const listed = await page.locator('[data-lightbox-item]').evaluateAll((els) =>
      els.map((el) => Number((el as HTMLElement).dataset.resourceId)),
    );
    const currentId = () => page.evaluate(() => (window as any).Alpine.store('lightbox').getCurrentItem()?.id);

    await frameCard.click();
    await expect(page.locator(LIGHTBOX)).toBeVisible();
    await expect.poll(currentId).toBe(frameId);
    const reached = new Set<number>([frameId]);
    for (let i = 1; i < listed.length; i++) {
      await page.keyboard.press('ArrowRight');
      reached.add(await currentId());
    }
    expect([...reached].sort()).toEqual([...listed].sort());

    // And from a card that was there before, the frame is a step away.
    await page.keyboard.press('Escape');
    await expect(page.locator(LIGHTBOX)).toBeHidden();
    const frameIndex = listed.indexOf(frameId);
    const neighbour = listed[frameIndex === 0 ? 1 : frameIndex - 1];
    await page.locator(`[data-lightbox-item][data-resource-id="${neighbour}"]`).click();
    await expect(page.locator(LIGHTBOX)).toBeVisible();
    await page.keyboard.press(frameIndex === 0 ? 'ArrowLeft' : 'ArrowRight');
    await expect.poll(currentId).toBe(frameId);
  });
});
