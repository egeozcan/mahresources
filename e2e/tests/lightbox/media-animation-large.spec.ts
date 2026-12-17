import { test, expect } from '../../fixtures/base.fixture';
import { buildGif, solid } from '../../helpers/gifBuilder';
import type { Page } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';

/**
 * A GIF the viewer cannot decide on from its 64 KB sniff window: the first frame is bigger
 * than the window and the file carries no looping extension (NETSCAPE2.0), so nothing in the
 * window says "animated". Per the plan (section B) the viewer then lets the plain <img> load,
 * confirms from the cached bytes after the load, and an animation gets at least Play/Pause
 * (pause-only mode); a still GIF gets no controls. The files are built at test time.
 */

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const SIDE = 300; // 90 000 pixels, about 101 KB of literal LZW: past the 64 KB window

test.describe('Lightbox: a GIF undecided after the sniff window', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  const created: number[] = [];
  const ids: Record<string, number> = {};

  function temp(tag: string, bytes: Buffer): string {
    const out = path.join(os.tmpdir(), `media-anim-large-${runId}-${tag}.gif`);
    fs.writeFileSync(out, bytes);
    return out;
  }

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Anim Large Category ${runId}`, 'large gifs')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Anim Large Owner ${runId}`, categoryId })).ID;
    const big = (index: number) => ({ width: SIDE, height: SIDE, pixels: solid(SIDE, SIDE, index) });
    const files: Record<string, Buffer> = {
      // Two big frames, no looping extension: a non-looping animation whose second frame starts after 64 KB.
      nonLooping: buildGif(SIDE, SIDE, [big(0), big(1)], null),
      // One big frame and nothing else: a large still.
      still: buildGif(SIDE, SIDE, [big(2)], null),
      // Two big frames with NETSCAPE2.0: animated at once from the window, but the Worker has to fetch the file.
      looping: buildGif(SIDE, SIDE, [{ ...big(0), delayCs: 5 }, { ...big(1), delayCs: 5 }], 0),
    };
    for (const [key, bytes] of Object.entries(files)) {
      expect(bytes.length, `${key} must exceed the 64 KB sniff window`).toBeGreaterThan(70 * 1024);
      const row = await apiClient.createResource({ filePath: temp(key, bytes), name: `${key} ${runId}`, ownerId: ownerGroupId, contentType: 'image/gif' });
      created.push(row.ID);
      ids[key] = row.ID;
    }
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of created) await apiClient.deleteResource(id).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  async function open(page: Page, key: string) {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${ids[key]}"]`).click();
    await expect(page.locator(LIGHTBOX)).toBeVisible();
  }

  const img = (page: Page) => page.locator(`${LIGHTBOX} [data-lightbox-media] img`);
  const playPause = (page: Page) => page.locator(`${LIGHTBOX} [data-media-playpause]`);

  test('a non-looping animation larger than the window gets Play/Pause', async ({ page }) => {
    await open(page, 'nonLooping');
    await expect(img(page)).toHaveAttribute('data-anim-mode', 'pause-only');
    await expect(playPause(page)).toBeVisible();
    await expect(img(page)).toHaveAttribute('data-anim-state', 'playing');
    await playPause(page).click();
    await expect(img(page)).toHaveAttribute('data-anim-state', 'paused');
    await expect(img(page)).toHaveAttribute('src', /^blob:/);
  });

  test('the same file under reduced motion opens as a still with Play', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await open(page, 'nonLooping');
    await expect(img(page)).toHaveAttribute('data-anim-mode', 'pause-only');
    await expect(img(page)).toHaveAttribute('data-anim-state', 'paused');
    await expect(img(page)).toHaveAttribute('src', /^blob:/);
    await expect(playPause(page)).toHaveAttribute('aria-label', 'Play animation');
  });

  test('a large still GIF keeps today\'s plain image and shows no controls', async ({ page }) => {
    await open(page, 'still');
    await expect(img(page)).toBeVisible();
    await expect.poll(() => img(page).evaluate((el: HTMLImageElement) => el.naturalWidth)).toBe(SIDE);
    await page.waitForTimeout(800);
    await expect(img(page)).not.toHaveAttribute('data-anim-mode', /.+/);
    await expect(playPause(page)).toBeHidden();
    await expect(img(page)).not.toHaveAttribute('src', /^blob:/);
  });

  test('a large still GIF under reduced motion also shows the image and no controls', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await open(page, 'still');
    await expect(img(page)).toBeVisible();
    await expect.poll(() => img(page).evaluate((el: HTMLImageElement) => el.naturalWidth)).toBe(SIDE);
    await expect(playPause(page)).toBeHidden();
  });

  const store = (page: Page, what: string) => page.evaluate((w) => (window as any).Alpine.store('lightbox')[w], what);

  test('reduced motion with a failing confirming read shows a still, never the animating image', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    // Only the confirming read fails; the still's own fetch of the file goes through.
    let aborted = false;
    await page.route(/\/v1\/resource\/view\?id=\d+/, async (route) => {
      if (route.request().headers()['range'] || aborted) await route.continue();
      else { aborted = true; await route.abort(); }
    });
    await open(page, 'nonLooping');
    await expect(img(page)).toHaveAttribute('data-anim-mode', 'pause-only');
    await expect(img(page)).toHaveAttribute('data-anim-state', 'paused');
    await expect(img(page)).toHaveAttribute('src', /^blob:/);
  });

  test('reduced motion turned on while the decoder is opening still opens paused on frame 1', async ({ page }) => {
    let release: () => void = () => {};
    const gate = new Promise<void>((resolve) => { release = resolve; });
    await page.route(/\/v1\/resource\/view\?id=\d+/, async (route) => {
      if (!route.request().headers()['range']) await gate;
      await route.continue().catch(() => {});
    });
    await open(page, 'looping');
    await expect.poll(() => store(page, 'animPhase')).toBe('starting');
    await page.emulateMedia({ reducedMotion: 'reduce' });
    // Let the media-query change reach the page before the held fetch resumes.
    await page.evaluate(() => matchMedia('(prefers-reduced-motion: reduce)').matches);
    release();
    const canvas = page.locator(`${LIGHTBOX} [data-anim-canvas]`);
    await expect(canvas).toHaveAttribute('data-anim-frame', '1');
    await page.waitForTimeout(1200);
    await expect(canvas).toHaveAttribute('data-anim-frame', '1');
    expect(await store(page, 'animPlaying')).toBe(false);
    await expect(playPause(page)).toHaveAttribute('aria-label', 'Play animation');
  });
});
