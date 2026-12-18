import { test, expect } from '../../fixtures/base.fixture';
import type { Locator, Page } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';

/**
 * Layout of the viewer's media and its bottom bar (docs/plans/2026-12-17-lightbox-media-compat.md, Tests:
 * geometry; zoom/pan of the animation canvas): the media never sits under the bar, the media
 * controls wrap as one group, and the canvas of an animation stays exactly over the img it mirrors.
 *
 * Runs in Chromium and, with PW_MEDIA_ENGINES=1, in Firefox and WebKit.
 */

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const CANVAS = '[data-anim-canvas]';
const IMG = `${LIGHTBOX} [data-lightbox-media] img`;
const BAR = `${LIGHTBOX} div:has(> [data-edit-tags-toggle])`;
const ASSETS = path.join(__dirname, '../../test-assets');

function distinct(file: string, tag: string): string {
  const out = path.join(os.tmpdir(), `media-geometry-${tag}${path.extname(file)}`);
  fs.writeFileSync(out, Buffer.concat([fs.readFileSync(path.join(ASSETS, file)), Buffer.from(tag)]));
  return out;
}


// A GIF with a comment block before its trailer: the same animation, but bytes of its own. Every spec in a
// worker shares one server and the server hands back the existing row for bytes it already holds, so
// a fixture other specs upload too would not belong to this spec's group.
function distinctGif(file: string, tag: string): string {
  const bytes = fs.readFileSync(file);
  if (bytes[bytes.length - 1] !== 0x3b) throw new Error(`${file} does not end with the GIF trailer`);
  const out = path.join(os.tmpdir(), `media-geometry-${tag}.gif`);
  fs.writeFileSync(out, Buffer.concat([bytes.subarray(0, -1), Buffer.from([0x21, 0xfe, tag.length]), Buffer.from(tag), Buffer.from([0x00, 0x3b])]));
  return out;
}

type Box = { x: number; y: number; width: number; height: number };
const overlap = (a: Box, b: Box) => a.x < b.x + b.width - 0.5 && b.x < a.x + a.width - 0.5 && a.y < b.y + b.height - 0.5 && b.y < a.y + a.height - 0.5;

test.describe('Lightbox: media geometry', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  const ids: Record<string, number> = {};

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Geometry Category ${runId}`, 'media geometry')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Geometry Owner ${runId}`, categoryId })).ID;
    const make = async (key: string, filePath: string, extra: Record<string, unknown> = {}) => {
      ids[key] = (await apiClient.createResource({ filePath, name: `${key} ${runId}`, ownerId: ownerGroupId, ...extra })).ID;
    };
    await make('png', distinct('sample-image-2.png', `png-${runId}`));
    await make('gif', distinctGif(path.join(ASSETS, 'anim', 'g.gif'), `g-${runId}`), { contentType: 'image/gif' });
    await make('video', distinct('step-25fps.webm', `video-${runId}`), { exactBytes: true });
    await make('audio', distinct('sample-audio-nocover.mp3', `audio-${runId}`), { exactBytes: true });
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

  /** The media element that is on screen for the item, once it is ready to be measured. */
  async function visibleMedia(page: Page, key: string): Promise<Locator> {
    const lightbox = page.locator(LIGHTBOX);
    switch (key) {
      case 'png': {
        const img = lightbox.locator('[data-lightbox-media] img').first();
        await expect(img).toBeVisible();
        await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0);
        return img;
      }
      case 'gif': {
        const canvas = lightbox.locator(CANVAS);
        await expect(canvas).toHaveAttribute('data-anim-frame', /^\d+$/);
        return canvas;
      }
      case 'video': {
        const video = lightbox.locator('[data-lightbox-media] video');
        await expect(video).toBeVisible();
        await expect.poll(() => video.evaluate((el: HTMLVideoElement) => el.readyState >= 2 && el.videoWidth > 0)).toBe(true);
        return video;
      }
      default: {
        const card = lightbox.locator('[data-audio-card]');
        await expect(card).toBeVisible();
        return card;
      }
    }
  }

  async function expectBarClearOfMedia(page: Page, key: string) {
    const media = await visibleMedia(page, key);
    await expect(page.locator(BAR)).toHaveCount(1);
    const [bar, box] = await Promise.all([page.locator(BAR).boundingBox(), media.boundingBox()]);
    expect(bar, 'bar box').not.toBeNull();
    expect(box, 'media box').not.toBeNull();
    expect(overlap(bar!, box!), `bar ${JSON.stringify(bar)} overlaps ${key} ${JSON.stringify(box)}`).toBe(false);
    // The bar itself fits the viewport: nothing is cut off to the right.
    const fits = await page.locator(BAR).evaluate((el) => el.scrollWidth <= el.clientWidth + 1);
    expect(fits, 'bar has no horizontal overflow').toBe(true);

    const group = page.locator(`${LIGHTBOX} [role="group"][aria-label$=" controls"]`);
    if (key === 'png') {
      await expect(group).toBeHidden();
      return;
    }
    await expect(group).toBeVisible();
    const parts = group.locator('button:visible, output:visible');
    const count = await parts.count();
    expect(count).toBeGreaterThanOrEqual(2);
    const boxes: Box[] = [];
    for (let i = 0; i < count; i++) boxes.push((await parts.nth(i).boundingBox())!);
    const tops = boxes.map((b) => b.y);
    expect(Math.max(...tops) - Math.min(...tops), `controls split across rows: ${JSON.stringify(tops)}`).toBeLessThanOrEqual(2);
    // And every one of them is on screen.
    const viewport = page.viewportSize()!;
    for (const b of boxes) {
      expect(b.x).toBeGreaterThanOrEqual(0);
      expect(b.x + b.width).toBeLessThanOrEqual(viewport.width + 0.5);
    }
  }

  for (const key of ['png', 'gif', 'video', 'audio']) {
    test(`375 px wide: the bar and the ${key} item do not overlap and the media controls stay on one row`, async ({ page }) => {
      await page.setViewportSize({ width: 375, height: 667 });
      await open(page, key);
      await expectBarClearOfMedia(page, key);
    });
  }

  for (const panel of ['Resource info', 'Edit tags'] as const) {
    for (const key of ['png', 'gif', 'video', 'audio']) {
      test(`1280 px wide with the ${panel === 'Edit tags' ? 'tag' : 'info'} panel open: the bar and the ${key} item do not overlap and the media controls stay on one row`, async ({ page }) => {
        await page.setViewportSize({ width: 1280, height: 800 });
        await open(page, key);
        if (panel === 'Resource info') await page.locator(`${LIGHTBOX} [aria-label="Resource info"]`).click();
        else await page.locator(`${LIGHTBOX} [data-edit-tags-toggle]`).click();
        await expect.poll(() => page.evaluate((p) => {
          const s = (window as any).Alpine.store('lightbox');
          return p === 'Edit tags' ? s.quickTagPanelOpen : s.editPanelOpen;
        }, panel)).toBe(true);
        // The stage animates its margin when a panel opens.
        await page.waitForTimeout(500);
        await expectBarClearOfMedia(page, key);
      });
    }
  }

  // ---- the canvas is the img: one transform, one box ----

  test('zoomed, panned, dragged to every clamp, paused and stepped: the canvas stays over the img', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await open(page, 'gif');
    const canvas = page.locator(`${LIGHTBOX} ${CANVAS}`);
    const img = page.locator(IMG).first();
    await expect(canvas).toHaveAttribute('data-anim-frame', /^\d+$/);

    const pair = async () => {
      const [c, i] = await Promise.all([canvas.boundingBox(), img.boundingBox()]);
      const [ct, it] = await Promise.all([
        canvas.evaluate((el) => getComputedStyle(el).transform),
        img.evaluate((el) => getComputedStyle(el).transform),
      ]);
      return { c: c!, i: i!, ct, it };
    };
    // Both transition for 300 ms, so alignment is polled rather than read once: same box (within 1 px)
    // and, once settled, the same transform.
    const expectAligned = async (what: string) => {
      await expect.poll(async () => {
        const { c, i, ct, it } = await pair();
        const off = Math.max(...(['x', 'y', 'width', 'height'] as const).map((k) => Math.abs(c[k] - i[k])));
        return off <= 1 && ct === it ? 'aligned' : `off by ${off.toFixed(2)} px, canvas ${ct}, img ${it}`;
      }, { message: what, timeout: 3000 }).toBe('aligned');
    };
    await expectAligned('fitted');

    await page.evaluate((sel) => (document.querySelector(sel) as HTMLElement).focus(), LIGHTBOX);
    await page.keyboard.press('p');
    await expect(canvas).toHaveAttribute('data-anim-state', 'paused');
    await page.keyboard.press('.');
    await page.keyboard.press('.');
    await expectAligned('paused and stepped');

    await page.evaluate(() => (window as any).Alpine.store('lightbox').setZoomLevel(4));
    await expect.poll(() => page.evaluate(() => (window as any).Alpine.store('lightbox').zoomLevel)).toBeGreaterThan(3);
    await expectAligned('zoomed');
    const zoomed = await pair();
    expect(zoomed.it).not.toBe('none');

    const drag = async (dx: number, dy: number) => {
      const { i } = await pair();
      const cx = Math.min(Math.max(i.x + i.width / 2, 50), 1230);
      const cy = Math.min(Math.max(i.y + i.height / 2, 50), 750);
      await page.mouse.move(cx, cy);
      await page.mouse.down();
      await page.mouse.move(cx + dx, cy + dy, { steps: 6 });
      await page.mouse.up();
    };

    await drag(-60, -40);
    await expectAligned('panned');
    const panned = await pair();
    expect(panned.it).not.toBe(zoomed.it);

    // Past each edge: the pan clamps, and the canvas is clamped with the img.
    for (const [dx, dy, edge] of [[-1500, 0, 'left'], [1500, 0, 'right'], [0, -1500, 'top'], [0, 1500, 'bottom']] as const) {
      await drag(dx, dy);
      await expectAligned(`dragged past the ${edge} edge`);
    }

    await page.keyboard.press('.');
    await page.keyboard.press('p');
    await expect(canvas).toHaveAttribute('data-anim-state', 'playing');
    await expectAligned('playing again while zoomed');
  });
});
