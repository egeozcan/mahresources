import { test, expect } from '../../fixtures/base.fixture';
import { expectComponentNoViolations } from '../../helpers/accessibility/axe-helper';
import type { Page } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';

/**
 * Animated images in the lightbox (docs/plans/2026-12-17-lightbox-media-compat.md, section B):
 * GIF, APNG and animated WebP open playing (paused under reduced motion) with Play/Pause,
 * Previous/Next frame, a frame counter and Save frame. The frames come from a Worker that
 * decodes them (src/components/lightbox/anim/), drawn on a canvas over the hidden <img>.
 *
 * Runs in Chromium under the default project and in Firefox and WebKit under the opt-in
 * media-firefox / media-webkit projects (PW_MEDIA_ENGINES=1, see playwright.config.ts).
 *
 * g.gif is four frames, red, green, blue, yellow at 64x48; a4.png (APNG) is white, black, teal,
 * pink at 80x48; w.webp is cyan, magenta, orange, purple at 320x240.
 */

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const CANVAS = '[data-anim-canvas]';
const ASSETS = path.join(__dirname, '../../test-assets');
const ANIM = path.join(ASSETS, 'anim');

// A one-pixel GIF and WebP: single frame, so the viewer must treat them as ordinary images.
const STILL_GIF = Buffer.from('R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7', 'base64');
const STILL_WEBP = Buffer.from('UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==', 'base64');

function temp(tag: string, ext: string, bytes: Buffer): string {
  const out = path.join(os.tmpdir(), `media-anim-${tag}${ext}`);
  fs.writeFileSync(out, bytes);
  return out;
}

type Rgba = [number, number, number, number];

test.describe('Lightbox: animated images', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  let preloadGroupId: number;
  const created: number[] = [];
  const ids: Record<string, number> = {};

  async function upload(apiClient: any, key: string, filePath: string, extra: Record<string, unknown> = {}, owner = ownerGroupId) {
    const row = await apiClient.createResource({ filePath, name: `${key} ${runId}`, ownerId: owner, ...extra });
    created.push(row.ID);
    ids[key] = row.ID;
    return row;
  }

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Anim Category ${runId}`, 'animated images')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Anim Owner ${runId}`, categoryId })).ID;
    preloadGroupId = (await apiClient.createGroup({ name: `Anim Preload ${runId}`, categoryId })).ID;
    await upload(apiClient, 'gif', path.join(ANIM, 'g.gif'), { contentType: 'image/gif' });
    await upload(apiClient, 'apng', path.join(ANIM, 'a4.png'), { contentType: 'image/png', exactBytes: true });
    await upload(apiClient, 'webp', path.join(ANIM, 'w.webp'), { contentType: 'image/webp', exactBytes: true });
    await upload(apiClient, 'stillGif', temp(`still-${runId}`, '.gif', Buffer.concat([STILL_GIF])), { contentType: 'image/gif' });
    // The preload group lists png, gif, webp: the animated GIF and the still WebP are the two upcoming items.
    await upload(apiClient, 'stillWebp', temp(`still-${runId}`, '.webp', STILL_WEBP), { contentType: 'image/webp', exactBytes: true }, preloadGroupId);
    await upload(apiClient, 'preloadGif', path.join(ANIM, 'g.gif'), { contentType: 'image/gif' }, preloadGroupId);
    await upload(apiClient, 'preloadPng', path.join(ASSETS, 'sample-image-2.png'), {}, preloadGroupId);
    for (const n of [1, 2, 3]) await upload(apiClient, `gif${n}`, path.join(ANIM, 'g.gif'), { contentType: 'image/gif' });
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of created) await apiClient.deleteResource(id).catch(() => {});
    for (const g of [ownerGroupId, preloadGroupId]) if (g) await apiClient.deleteGroup(g).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  async function open(page: Page, key: string, owner = ownerGroupId) {
    await page.goto(`/resources?OwnerId=${owner}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${ids[key]}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox).toBeVisible();
    return lightbox;
  }

  /** The animation is on screen: frame 1 has been drawn on the canvas. */
  async function opened(page: Page) {
    const canvas = page.locator(`${LIGHTBOX} ${CANVAS}`);
    await expect(canvas).toHaveAttribute('data-anim-frame', /^\d+$/);
    return canvas;
  }

  async function focusViewer(page: Page) {
    await page.evaluate((sel) => (document.querySelector(sel) as HTMLElement).focus(), LIGHTBOX);
  }

  const canvasPixel = (page: Page, fx = 0.5, fy = 0.5) =>
    page.evaluate(([sel, x, y]) => {
      const c = document.querySelector(sel as string) as HTMLCanvasElement;
      return Array.from(c.getContext('2d')!.getImageData(Math.floor(c.width * (x as number)), Math.floor(c.height * (y as number)), 1, 1).data);
    }, [CANVAS, fx, fy] as const) as Promise<Rgba>;

  const counter = (page: Page) => page.locator(`${LIGHTBOX} [data-media-frame-counter]`);
  const playPause = (page: Page) => page.locator(`${LIGHTBOX} [data-media-playpause]`);
  const frame = async (page: Page) => Number(await page.locator(`${LIGHTBOX} ${CANVAS}`).getAttribute('data-anim-frame'));

  test('an uploaded APNG is stored as animated PNG, served inline and opens animated', async ({ page }) => {
    const res = await page.request.get(`/v1/resource/view?id=${ids.apng}`);
    expect(res.status()).toBe(200);
    const row = await (await page.request.get(`/v1/resource?id=${ids.apng}`)).json();
    expect(row.ContentType).toBe('image/vnd.mozilla.apng');
    // Inline-safe like a PNG: no sandbox policy and no download disposition.
    expect(res.headers()['content-security-policy'] ?? '').not.toContain('sandbox');
    expect(res.headers()['content-disposition'] ?? '').not.toContain('attachment');
    await open(page, 'apng');
    const canvas = await opened(page);
    await expect(canvas).toHaveAttribute('data-anim-state', 'playing');
  });

  test('opens playing, pauses and resumes with P and with the button', async ({ page }) => {
    await open(page, 'gif');
    const canvas = await opened(page);
    await expect(canvas).toHaveAttribute('data-anim-state', 'playing');
    await expect(playPause(page)).toHaveAttribute('aria-label', 'Pause animation');
    // The loop is running: the frame number changes by itself.
    await expect.poll(() => frame(page), { timeout: 5000 }).not.toBe(1);

    await focusViewer(page);
    await page.keyboard.press('p');
    await expect(canvas).toHaveAttribute('data-anim-state', 'paused');
    await expect(playPause(page)).toHaveAttribute('aria-label', 'Play animation');
    const held = await frame(page);
    await page.waitForTimeout(900);
    expect(await frame(page)).toBe(held);

    await playPause(page).click();
    await expect(canvas).toHaveAttribute('data-anim-state', 'playing');
    await expect.poll(() => frame(page), { timeout: 5000 }).not.toBe(held);
    await expect(playPause(page)).toHaveAttribute('aria-keyshortcuts', 'P');
  });

  test('reduced motion opens paused on frame 1; stepping, the counter and Save frame', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await open(page, 'gif');
    const canvas = await opened(page);
    await expect(canvas).toHaveAttribute('data-anim-state', 'paused');
    await expect(counter(page)).toHaveText('Frame 1 / 4');
    expect((await canvasPixel(page))[0]).toBeGreaterThan(200); // red

    await focusViewer(page);
    for (let i = 0; i < 3; i++) await page.keyboard.press('.');
    await expect(counter(page)).toHaveText('Frame 4 / 4');
    await expect(canvas).toHaveAttribute('data-anim-frame', '4');
    let px = await canvasPixel(page);
    expect(px[0]).toBeGreaterThan(200);
    expect(px[1]).toBeGreaterThan(200);
    expect(px[2]).toBeLessThan(60); // yellow

    await page.keyboard.press(',');
    await expect(counter(page)).toHaveText('Frame 3 / 4');
    px = await canvasPixel(page);
    expect(px[2]).toBeGreaterThan(200);
    expect(px[0]).toBeLessThan(60); // blue

    // Next wraps from the last frame to the first, Previous from the first to the last.
    await page.keyboard.press('.');
    await page.keyboard.press('.');
    await expect(counter(page)).toHaveText('Frame 1 / 4');
    await page.keyboard.press(',');
    await expect(counter(page)).toHaveText('Frame 4 / 4');

    // The buttons name their shortcuts.
    await expect(page.locator(`${LIGHTBOX} [data-media-prev-frame]`)).toHaveAttribute('aria-keyshortcuts', ',');
    await expect(page.locator(`${LIGHTBOX} [data-media-next-frame]`)).toHaveAttribute('aria-keyshortcuts', '.');
    await expect(counter(page)).toHaveAttribute('aria-live', 'off');
  });

  test('pause, step 3 frames, save: the saved resource is the frame on screen', async ({ page }) => {
    await open(page, 'gif');
    const canvas = await opened(page);
    await focusViewer(page);
    await page.keyboard.press('p');
    await expect(canvas).toHaveAttribute('data-anim-state', 'paused');
    // Start from a known frame: step until the counter reads frame 1, then three forward.
    while ((await frame(page)) !== 1) await page.keyboard.press('.');
    for (let i = 0; i < 3; i++) await page.keyboard.press('.');
    await expect(canvas).toHaveAttribute('data-anim-frame', '4');
    const shown = await page.evaluate((sel) => {
      const c = document.querySelector(sel) as HTMLCanvasElement;
      return { w: c.width, h: c.height, data: Array.from(c.getContext('2d')!.getImageData(0, 0, c.width, c.height).data) };
    }, CANVAS);

    const response = page.waitForResponse((r) => r.url().includes('/v1/resources/frame'));
    await page.locator(`${LIGHTBOX} [data-capture-frame]`).click();
    const result = await response;
    expect(result.status()).toBe(200);
    const savedId = (await result.json()).id as number;
    created.push(savedId);

    const saved = await page.evaluate(async (id) => {
      const blob = await (await fetch(`/v1/resource/view?id=${id}`)).blob();
      const bitmap = await createImageBitmap(blob);
      const c = document.createElement('canvas');
      c.width = bitmap.width;
      c.height = bitmap.height;
      const ctx = c.getContext('2d')!;
      ctx.drawImage(bitmap, 0, 0);
      return { w: c.width, h: c.height, data: Array.from(ctx.getImageData(0, 0, c.width, c.height).data) };
    }, savedId);
    expect([saved.w, saved.h]).toEqual([shown.w, shown.h]);
    let worst = 0;
    for (let i = 0; i < shown.data.length; i++) worst = Math.max(worst, Math.abs(shown.data[i] - saved.data[i]));
    expect(worst).toBeLessThanOrEqual(2);

    const row = await page.evaluate(async (id) => (await (await fetch(`/v1/resource?id=${id}`)).json()), savedId);
    expect((row.resource ?? row).Name).toMatch(/\(frame 4\)$/);

    // The same frame again names the resource that already holds it.
    await page.locator(`${LIGHTBOX} [data-capture-frame]`).click();
    const card = page.locator('[data-frame-card]');
    await expect(card).toHaveAttribute('data-status', 'duplicate');
    await expect(card).toContainText('Frame already saved');
    await expect(card).toContainText('identical pixels');
  });

  test('the S key saves the frame too', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await open(page, 'gif');
    await opened(page);
    await focusViewer(page);
    await page.keyboard.press(',');
    const response = page.waitForResponse((r) => r.url().includes('/v1/resources/frame'));
    await page.keyboard.press('s');
    const result = await response;
    // Frame 4 is saved by the earlier test (200 or a duplicate); either way the key reached the endpoint.
    expect([200, 409]).toContain(result.status());
    if (result.status() === 200) created.push((await result.json()).id);
  });

  for (const [key, frames, label] of [['apng', 4, 'APNG'], ['webp', 4, 'animated WebP']] as const) {
    test(`${label}: uploaded, opened, stepped and saved`, async ({ page, apiClient }) => {
      await page.emulateMedia({ reducedMotion: 'reduce' });
      if (key === 'apng') {
        const stored = await page.request.get(`/v1/resource?id=${ids[key]}`).then((r) => r.json());
        expect((stored.resource ?? stored).ContentType).toMatch(/png/);
      }
      // The preview never fails the request (an animated WebP may only get the placeholder).
      const preview = await page.request.get(`/v1/resource/preview?id=${ids[key]}&width=200`, { maxRedirects: 0 }).catch(() => null);
      if (preview) expect(preview.status()).toBeLessThan(500);

      await open(page, key);
      const canvas = await opened(page);
      await expect(counter(page)).toHaveText(`Frame 1 / ${frames}`);
      await focusViewer(page);
      await page.keyboard.press('.');
      await expect(counter(page)).toHaveText(`Frame 2 / ${frames}`);
      await expect(canvas).toHaveAttribute('data-anim-frame', '2');
      const before = await canvasPixel(page);
      await page.keyboard.press('.');
      await expect(canvas).toHaveAttribute('data-anim-frame', '3');
      expect(await canvasPixel(page)).not.toEqual(before);

      const response = page.waitForResponse((r) => r.url().includes('/v1/resources/frame'));
      await page.locator(`${LIGHTBOX} [data-capture-frame]`).click();
      const result = await response;
      expect(result.status()).toBe(200);
      created.push((await result.json()).id);
      void apiClient;
    });
  }

  test('a still GIF and a still WebP show no animation controls', async ({ page }) => {
    for (const key of ['stillGif', 'stillWebp']) {
      await open(page, key, key === 'stillWebp' ? preloadGroupId : ownerGroupId);
      const img = page.locator(`${LIGHTBOX} [data-lightbox-media] img`);
      await expect(img).toBeVisible();
      await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0);
      await page.waitForTimeout(300);
      await expect(page.locator(`${LIGHTBOX} ${CANVAS}`)).toHaveCount(0);
      await expect(page.locator(`${LIGHTBOX} [role="group"][aria-label="Animation controls"]`)).toBeHidden();
      await expect(playPause(page)).toBeHidden();
      await page.keyboard.press('Escape');
      await expect(page.locator(LIGHTBOX)).toBeHidden();
    }
  });

  /** Holds the verdict's Range read of one resource for `ms`; resolves a getter for "released". */
  async function holdSniff(page: Page, id: number, ms: number) {
    let released = false;
    await page.route(new RegExp(`/v1/resource/view\\?id=${id}(&|$)`), async (route) => {
      if (route.request().headers()['range']) {
        await new Promise((r) => setTimeout(r, ms));
        released = true;
      }
      await route.continue();
    });
    return () => released;
  }

  test('normal motion: a still WebP is on screen before its verdict read completes', async ({ page }) => {
    const released = await holdSniff(page, ids.stillWebp, 2000);
    await open(page, 'stillWebp', preloadGroupId);
    const img = page.locator(`${LIGHTBOX} [data-lightbox-media] img`);
    await expect(img).toBeVisible({ timeout: 1000 });
    await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.naturalWidth), { timeout: 1000 }).toBeGreaterThan(0);
    expect(released()).toBe(false);
    await expect.poll(released).toBe(true);
    await page.waitForTimeout(300);
    await expect(img).toBeVisible();
    await expect(page.locator(`${LIGHTBOX} ${CANVAS}`)).toHaveCount(0);
  });

  test('reduced motion: an animated GIF is not shown while its verdict is pending and opens paused', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    const released = await holdSniff(page, ids.gif, 1500);
    await open(page, 'gif');
    await page.waitForTimeout(600);
    expect(released()).toBe(false);
    await expect(page.locator(`${LIGHTBOX} [data-lightbox-media] img`)).toHaveCount(0);
    const canvas = await opened(page);
    expect(released()).toBe(true);
    await expect(canvas).toHaveAttribute('data-anim-state', 'paused');
    await expect(counter(page)).toHaveText('Frame 1 / 4');
  });

  test('once the Worker holds the whole file the hidden img serves the original bytes (Save image as, Copy, drag-out)', async ({ page }) => {
    for (const key of ['gif', 'apng', 'webp'] as const) {
      await open(page, key);
      await opened(page);
      const img = page.locator(`${LIGHTBOX} [data-lightbox-media] img`);
      await expect(img).toHaveAttribute('src', /^blob:/);
      // The blob URL is a different object after the swap: its bytes are the stored file's.
      // (An upload of a GIF is made unique, so the reference is what the server stores, not the fixture.)
      const stored = await page.evaluate(async (id) => Array.from(new Uint8Array(await (await fetch(`/v1/resource/view?id=${id}`)).arrayBuffer())), ids[key]);
      const original = Buffer.from(stored);
      await expect
        .poll(async () => {
          const served = await img.evaluate(async (el: HTMLImageElement) => Array.from(new Uint8Array(await (await fetch(el.src)).arrayBuffer())));
          return Buffer.from(served).equals(original);
        }, { timeout: 5000 })
        .toBe(true);
      // The swap is internal: the viewer is still showing the animation, the canvas is still there.
      await expect(page.locator(`${LIGHTBOX} ${CANVAS}`)).toHaveCount(1);
      await page.keyboard.press('Escape');
      await expect(page.locator(LIGHTBOX)).toBeHidden();
    }
  });

  test('reopening the same GIF redraws frame 1 and clears the spinner', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await open(page, 'gif');
    await opened(page);
    await page.keyboard.press('Escape');
    await expect(page.locator(LIGHTBOX)).toBeHidden();
    await page.locator(`[data-lightbox-item][data-resource-id="${ids.gif}"]`).click();
    await expect(page.locator(LIGHTBOX)).toBeVisible();
    await opened(page);
    await expect(counter(page)).toHaveText('Frame 1 / 4');
    await expect(page.locator(`${LIGHTBOX} [data-lightbox-media] [role="status"][aria-busy]`)).toHaveAttribute('aria-busy', 'false');
    await expect(playPause(page)).toBeVisible();
  });

  test('reduced motion turned on mid-session pauses a playing animation', async ({ page }) => {
    await open(page, 'gif');
    const canvas = await opened(page);
    await expect(canvas).toHaveAttribute('data-anim-state', 'playing');
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await expect(canvas).toHaveAttribute('data-anim-state', 'paused');
    const held = await frame(page);
    await page.waitForTimeout(700);
    expect(await frame(page)).toBe(held);
  });

  test('a click on the canvas does not close the viewer; zoom and pan move the canvas with the image', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await open(page, 'webp');
    const canvas = await opened(page);
    const img = page.locator(`${LIGHTBOX} [data-lightbox-media] img`);
    const boxes = async () => {
      const [c, i] = await Promise.all([canvas.boundingBox(), img.boundingBox()]);
      return { c: c!, i: i! };
    };
    const expectAligned = async () => {
      const { c, i } = await boxes();
      for (const k of ['x', 'y', 'width', 'height'] as const) expect(Math.abs(c[k] - i[k])).toBeLessThanOrEqual(1);
    };
    await expectAligned();

    const { i } = await boxes();
    await page.mouse.click(i.x + i.width / 2, i.y + i.height / 2);
    await expect(page.locator(LIGHTBOX)).toBeVisible();

    await page.mouse.move(i.x + i.width / 2, i.y + i.height / 2);
    await page.keyboard.down('Control');
    for (let n = 0; n < 8; n++) await page.mouse.wheel(0, -60);
    await page.keyboard.up('Control');
    await expect.poll(() => page.evaluate(() => (window as any).Alpine.store('lightbox').zoomLevel)).toBeGreaterThan(1.5);
    await page.waitForTimeout(600);
    const zoomed = await boxes();
    expect(zoomed.i.width).toBeGreaterThan(i.width * 1.5);
    await expectAligned();

    await page.mouse.move(zoomed.i.x + zoomed.i.width / 2, zoomed.i.y + zoomed.i.height / 2);
    await page.mouse.down();
    await page.mouse.move(zoomed.i.x + zoomed.i.width / 2 - 60, zoomed.i.y + zoomed.i.height / 2 - 40, { steps: 5 });
    await page.mouse.up();
    await page.waitForTimeout(600);
    await expectAligned();
    const panned = await boxes();
    expect(Math.abs(panned.i.x - zoomed.i.x) + Math.abs(panned.i.y - zoomed.i.y)).toBeGreaterThan(5);
    await expect(page.locator(LIGHTBOX)).toBeVisible();
  });

  test('Crop and Rotate on an animation ask first; Cancel changes nothing', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await open(page, 'gif');
    await opened(page);
    const hashBefore = await page.evaluate(async (id) => { const j = await (await fetch(`/resource.json?id=${id}`)).json(); return (j.resource ?? j).Hash; }, ids.gif);

    const cropButton = page.locator(`${LIGHTBOX} button[aria-label="Crop image"]`);
    await cropButton.click();
    const dialog = page.getByRole('alertdialog');
    await expect(dialog).toContainText('keeps only the first frame');
    await dialog.getByRole('button', { name: 'Go back' }).or(dialog.getByRole('button', { name: 'Cancel' })).click();
    await expect(dialog).toBeHidden();
    await expect(page.locator('[data-crop-overlay]')).toHaveCount(0);
    await expect(cropButton).toBeFocused();

    const rotateButton = page.locator(`${LIGHTBOX} button[aria-label="Rotate 90 degrees clockwise"]`);
    await rotateButton.click();
    await expect(page.getByRole('alertdialog')).toContainText('keeps only the first frame');
    await page.getByRole('alertdialog').getByRole('button', { name: /Cancel|Go back/ }).click();
    await expect(page.getByRole('alertdialog')).toBeHidden();
    await expect(rotateButton).toBeFocused();
    const hashAfter = await page.evaluate(async (id) => { const j = await (await fetch(`/resource.json?id=${id}`)).json(); return (j.resource ?? j).Hash; }, ids.gif);
    expect(hashAfter).toBe(hashBefore);

    // Continue opens the cropper on a still: a blob of frame 1, not the animated file.
    await cropButton.click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Continue' }).click();
    const cropImg = page.locator('[data-crop-overlay] img').first();
    await expect(cropImg).toBeVisible();
    await expect(cropImg).toHaveAttribute('src', /^blob:/);
  });

  test('P , . do nothing while focus is outside the viewer dialog', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await open(page, 'gif');
    await opened(page);
    await page.evaluate(() => {
      // Focus on the page behind the viewer (the dialog's trap pulls a focused control back in at once).
      (document.activeElement as HTMLElement | null)?.blur();
      if (document.querySelector('[role="dialog"][x-show="$store.lightbox.isOpen"]')!.contains(document.activeElement)) {
        throw new Error('focus is still inside the viewer');
      }
      for (const key of ['.', 'p']) {
        document.body.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
      }
    });
    await expect(counter(page)).toHaveText('Frame 1 / 4');
    await expect(page.locator(`${LIGHTBOX} ${CANVAS}`)).toHaveAttribute('data-anim-state', 'paused');
  });

  test('moving on while the verdict is pending leaves no controls on the next image', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${preloadGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${ids.preloadGif}"]`).click();
    await expect(page.locator(LIGHTBOX)).toBeVisible();
    await page.keyboard.press('ArrowLeft');
    await expect(page.locator(`${LIGHTBOX} [data-lightbox-media] img`)).toBeVisible();
    await page.waitForTimeout(500);
    await expect(page.locator(`${LIGHTBOX} ${CANVAS}`)).toHaveCount(0);
    await expect(page.locator(`${LIGHTBOX} [role="group"][aria-label="Animation controls"]`)).toBeHidden();
  });

  test('an upcoming animated GIF is not downloaded before it is shown; a still WebP is preloaded', async ({ page }) => {
    const seen: Array<{ id: string; range: string | undefined }> = [];
    page.on('request', (req) => {
      const m = /\/v1\/resource\/view\?id=(\d+)/.exec(req.url());
      if (m) seen.push({ id: m[1], range: req.headers()['range'] });
    });
    await page.goto(`/resources?OwnerId=${preloadGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${ids.preloadPng}"]`).click();
    await expect(page.locator(LIGHTBOX)).toBeVisible();
    await page.waitForTimeout(1500);
    const gifRequests = seen.filter((r) => r.id === String(ids.preloadGif));
    expect(gifRequests.length).toBeGreaterThan(0); // the verdict read
    expect(gifRequests.every((r) => r.range)).toBe(true); // never a full download
    const webp = seen.filter((r) => r.id === String(ids.stillWebp));
    expect(webp.some((r) => !r.range)).toBe(true); // preloaded once known to be still
    await page.keyboard.press('ArrowRight');
    await opened(page);
  });

  test('the Worker failing twice turns decoder mode off: the third GIF opens natively with Play/Pause only', async ({ page }) => {
    await page.addInitScript(() => {
      (window as any).__workerCalls = 0;
      (window as any).Worker = function () {
        (window as any).__workerCalls++;
        throw new Error('worker blocked by test');
      };
    });
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    const order = await page.locator('[data-lightbox-item]').evaluateAll((els) => els.map((e) => e.getAttribute('data-resource-id')));
    const gifs = [1, 2, 3].map((n) => ({ id: String(ids[`gif${n}`]), name: `gif${n} ${runId}` })).sort((a, b) => order.indexOf(a.id) - order.indexOf(b.id));
    await page.locator(`[data-lightbox-item][data-resource-id="${gifs[0].id}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox).toBeVisible();

    const img = page.locator(`${LIGHTBOX} [data-lightbox-media] img`);
    const spinner = page.locator(`${LIGHTBOX} [data-lightbox-media] [role="status"][aria-busy]`);
    for (let n = 0; n < 3; n++) {
      await expect(lightbox).toHaveAttribute('aria-label', gifs[n].name);
      await expect(img).toBeVisible();
      await expect(img).toHaveAttribute('data-anim-mode', 'pause-only');
      await expect(spinner).toHaveAttribute('aria-busy', 'false');
      await expect(playPause(page)).toBeVisible();
      await expect(page.locator(`${LIGHTBOX} ${CANVAS}`)).toHaveCount(0);
      await expect(page.locator(`${LIGHTBOX} [data-media-next-frame]`)).toBeHidden();
      if (n < 2) await page.keyboard.press('ArrowRight');
    }
    // Two items tried a Worker; the third did not even construct one.
    expect(await page.evaluate(() => (window as any).__workerCalls)).toBe(2);
  });

  test('pause-only: Pause freezes the native image on its first frame, Play restarts it', async ({ page }) => {
    await page.addInitScript(() => {
      (window as any).Worker = function () { throw new Error('worker blocked by test'); };
    });
    await open(page, 'gif1');
    const img = page.locator(`${LIGHTBOX} [data-lightbox-media] img`);
    await expect(img).toHaveAttribute('data-anim-state', 'playing');
    await expect(playPause(page)).toHaveAttribute('aria-label', 'Pause animation (shows first frame)');
    await playPause(page).click();
    await expect(img).toHaveAttribute('data-anim-state', 'paused');
    await expect(img).toHaveAttribute('src', /^blob:/);
    await expect(playPause(page)).toHaveAttribute('aria-label', 'Play animation');
    await playPause(page).click();
    await expect(img).toHaveAttribute('data-anim-state', 'playing');
    await expect(img).not.toHaveAttribute('src', /^blob:/);
  });

  test('the controls pass axe', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await open(page, 'gif');
    await opened(page);
    await expectComponentNoViolations(page, `${LIGHTBOX} [role="group"][aria-label="Animation controls"]`);
  });
});
