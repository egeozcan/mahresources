import { test, expect } from '../../fixtures/base.fixture';
import type { Page } from '@playwright/test';
import path from 'path';

/**
 * Animations where the browser has no ImageDecoder (WebKit, and every engine on a plain-http LAN origin) and
 * where the verdict read fails (docs/plans/2026-12-17-lightbox-media-compat.md, Tests: no-ImageDecoder path,
 * reduced motion + sniff failure, touch targets, transitions). GIF, APNG and animated WebP keep full controls
 * because their demuxers do not need ImageDecoder; an animated AVIF is pause-only.
 */

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const CANVAS = '[data-anim-canvas]';
const ANIM = path.join(__dirname, '../../test-assets/anim');

test.describe('Lightbox: animations without ImageDecoder and with a failing sniff', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  const ids: Record<string, number> = {};

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Anim Fallback Category ${runId}`, 'animation fallbacks')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Anim Fallback Owner ${runId}`, categoryId })).ID;
    const make = async (key: string, file: string, contentType: string, exactBytes: boolean) => {
      ids[key] = (await apiClient.createResource({ filePath: path.join(ANIM, file), name: `${key} ${runId}`, ownerId: ownerGroupId, contentType, exactBytes })).ID;
    };
    await make('gif', 'g.gif', 'image/gif', false);
    await make('apng', 'a4.png', 'image/png', true);
    await make('webp', 'w.webp', 'image/webp', true);
    await make('avif', 'ag.avif', 'image/avif', true);
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of Object.values(ids)) await apiClient.deleteResource(id).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  async function open(page: Page, key: string) {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${ids[key]}"]`).click();
    await expect(page.locator(LIGHTBOX)).toBeVisible();
  }

  const noImageDecoder = (page: Page) => page.addInitScript(() => { delete (window as any).ImageDecoder; });
  const group = (page: Page) => page.locator(`${LIGHTBOX} [role="group"][aria-label="Animation controls"]`);

  for (const key of ['gif', 'apng', 'webp']) {
    test(`${key} without ImageDecoder keeps full controls: step three frames and save the frame on screen`, async ({ page, apiClient }) => {
      await noImageDecoder(page);
      await page.emulateMedia({ reducedMotion: 'reduce' });
      await open(page, key);
      const canvas = page.locator(`${LIGHTBOX} ${CANVAS}`);
      await expect(canvas).toHaveAttribute('data-anim-frame', '1');
      expect(await page.evaluate(() => typeof (window as any).ImageDecoder)).toBe('undefined');
      await page.evaluate((sel) => (document.querySelector(sel) as HTMLElement).focus(), LIGHTBOX);
      for (let i = 0; i < 3; i++) await page.keyboard.press('.');
      await expect(canvas).toHaveAttribute('data-anim-frame', '4');
      await expect(page.locator(`${LIGHTBOX} [data-media-frame-counter]`)).toHaveText('Frame 4 / 4');
      const shown = await canvas.evaluate((c: HTMLCanvasElement) => Array.from(c.getContext('2d')!.getImageData(Math.floor(c.width / 2), Math.floor(c.height / 2), 1, 1).data));
      const response = page.waitForResponse((r) => r.url().includes('/v1/resources/frame'));
      await page.locator(`${LIGHTBOX} [data-capture-frame]`).click();
      const result = await response;
      expect(result.status()).toBe(200);
      const savedId = (await result.json()).id as number;
      const saved = await page.evaluate(async (id) => {
        const bitmap = await createImageBitmap(await (await fetch(`/v1/resource/view?id=${id}`)).blob());
        const c = document.createElement('canvas');
        c.width = bitmap.width;
        c.height = bitmap.height;
        const ctx = c.getContext('2d')!;
        ctx.drawImage(bitmap, 0, 0);
        return Array.from(ctx.getImageData(Math.floor(c.width / 2), Math.floor(c.height / 2), 1, 1).data);
      }, savedId);
      for (let i = 0; i < 4; i++) expect(Math.abs(saved[i] - shown[i])).toBeLessThanOrEqual(2);
      // The saved frame is deduplicated by pixels across the whole server: leave nothing for another spec to collide with.
      await apiClient.deleteResource(savedId);
    });
  }

  test('an animated AVIF without ImageDecoder is pause-only: Play/Pause and no frame controls', async ({ page }) => {
    await noImageDecoder(page);
    await open(page, 'avif');
    const img = page.locator(`${LIGHTBOX} [data-lightbox-media] img`);
    await expect(img).toHaveAttribute('data-anim-mode', 'pause-only');
    await expect(group(page)).toBeVisible();
    await expect(page.locator(`${LIGHTBOX} [data-media-playpause]`)).toBeVisible();
    await expect(page.locator(`${LIGHTBOX} [data-media-next-frame]`)).toBeHidden();
    await expect(page.locator(`${LIGHTBOX} [data-media-prev-frame]`)).toBeHidden();
    await expect(page.locator(`${LIGHTBOX} [data-capture-frame]`)).toBeHidden();
    await expect(page.locator(`${LIGHTBOX} ${CANVAS}`)).toHaveCount(0);
  });

  test('reduced motion with a failing verdict read shows a still, never the fallback card or a conversion', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    const displayRequests: string[] = [];
    page.on('request', (r) => { if (r.url().includes('/v1/resource/display')) displayRequests.push(r.url()); });
    await page.route(/\/v1\/resource\/view\?id=\d+/, async (route) => {
      if (route.request().headers()['range']) await route.fulfill({ status: 500, body: 'no' });
      else await route.continue();
    });
    await open(page, 'webp');
    const img = page.locator(`${LIGHTBOX} [data-lightbox-media] img`);
    await expect(img).toBeVisible();
    await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0);
    // The still is a drawn copy of frame 1: the file itself is never given to the <img> to play.
    await expect(img).toHaveAttribute('data-anim-mode', 'pause-only');
    await expect(img).toHaveAttribute('data-anim-state', 'paused');
    await expect(img).toHaveAttribute('src', /^blob:/);
    await expect(page.locator(`${LIGHTBOX} [data-fallback-card]`)).toHaveCount(0);
    await expect(page.locator(`${LIGHTBOX} [data-converted-pill]`)).toHaveCount(0);
    expect(displayRequests).toEqual([]);
  });

  test.describe('on a touch device', () => {
    test.use({ hasTouch: true, isMobile: true });
    test.skip(({ browserName }) => browserName !== 'chromium', 'isMobile is Chromium and WebKit only; the target size is a CSS rule');

    test('every animation control is at least 44 x 44 px', async ({ page }) => {
      await page.emulateMedia({ reducedMotion: 'reduce' });
      await open(page, 'gif');
      await expect(page.locator(`${LIGHTBOX} ${CANVAS}`)).toHaveAttribute('data-anim-frame', '1');
      for (const sel of ['[data-media-playpause]', '[data-media-prev-frame]', '[data-media-next-frame]', '[data-capture-frame]']) {
        const box = await page.locator(`${LIGHTBOX} ${sel}`).boundingBox();
        expect(box, sel).not.toBeNull();
        expect(box!.width, `${sel} width`).toBeGreaterThanOrEqual(44);
        expect(box!.height, `${sel} height`).toBeGreaterThanOrEqual(44);
      }
    });
  });

  test('every new transition is off under reduced motion: the canvas and the stage image', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await open(page, 'gif');
    const canvas = page.locator(`${LIGHTBOX} ${CANVAS}`);
    await expect(canvas).toHaveAttribute('data-anim-frame', '1');
    // motion-reduce:transition-none sets the property to none (the duration stays whatever the rule had).
    const transitions = (el: Element) => { const s = getComputedStyle(el); return { property: s.transitionProperty, duration: s.transitionDuration }; };
    const off = (t: { property: string; duration: string }) => t.property === 'none' || /^0s(, 0s)*$/.test(t.duration);
    expect(off(await canvas.evaluate(transitions))).toBe(true);
    const img = page.locator(`${LIGHTBOX} [data-lightbox-media] img`);
    expect(off(await img.evaluate(transitions))).toBe(true);
  });
});
