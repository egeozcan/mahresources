import { test, expect } from '../../fixtures/base.fixture';
import { buildGif, solid } from '../../helpers/gifBuilder';
import { uniqueMarker } from '../../helpers/unique-upload';
import type { Page } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';

/**
 * A file that is declared animated (a GIF with the NETSCAPE2.0 looping extension, a WebP with the
 * animation flag) but holds one frame. The viewer cannot know until the Worker has counted the
 * frames, so the early <img> loads first and the verdict flips to static afterwards. The spinner
 * must clear, the image stay on screen, and no animation controls appear
 * (docs/plans/2026-12-17-lightbox-media-compat.md, "One-frame animated files").
 */

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const ANIM = path.join(__dirname, '../../test-assets/anim');

/** w.webp is animated; keep its first ANMF frame only. The ANIM background colour makes the bytes unique. */
function oneFrameWebp(): Buffer {
  const src = fs.readFileSync(path.join(ANIM, 'w.webp'));
  const chunks: { tag: string; data: Buffer }[] = [];
  for (let p = 12; p < src.length;) {
    const size = src.readUInt32LE(p + 4);
    chunks.push({ tag: src.toString('ascii', p, p + 4), data: src.subarray(p + 8, p + 8 + size) });
    p += 8 + size + (size & 1);
  }
  const anim = Buffer.from(chunks.find((c) => c.tag === 'ANIM')!.data);
  Buffer.from(uniqueMarker().slice(-4)).copy(anim, 0);
  const body = [chunks.find((c) => c.tag === 'VP8X')!, { tag: 'ANIM', data: anim }, chunks.find((c) => c.tag === 'ANMF')!];
  const parts: Buffer[] = [Buffer.from('WEBP')];
  for (const c of body) {
    const head = Buffer.alloc(8);
    head.write(c.tag, 0, 'ascii');
    head.writeUInt32LE(c.data.length, 4);
    parts.push(head, c.data, ...(c.data.length & 1 ? [Buffer.alloc(1)] : []));
  }
  const payload = Buffer.concat(parts);
  const riff = Buffer.alloc(8);
  riff.write('RIFF', 0, 'ascii');
  riff.writeUInt32LE(payload.length, 4);
  return Buffer.concat([riff, payload]);
}

test.describe('Lightbox: one-frame files declared animated', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  const created: number[] = [];
  const ids: Record<string, number> = {};

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`One Frame Category ${runId}`, 'one-frame animations')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `One Frame Owner ${runId}`, categoryId })).ID;
    const files: Record<string, { bytes: Buffer; ext: string; type: string }> = {
      gif: { bytes: buildGif(40, 30, [{ width: 40, height: 30, pixels: solid(40, 30, 1) }], 0), ext: 'gif', type: 'image/gif' },
      webp: { bytes: oneFrameWebp(), ext: 'webp', type: 'image/webp' },
    };
    for (const [key, f] of Object.entries(files)) {
      const out = path.join(os.tmpdir(), `media-one-frame-${runId}-${key}.${f.ext}`);
      // The server stores bytes by hash: a unique trailing marker (GIF) or ANIM colour (WebP) keeps this spec's row its own.
      fs.writeFileSync(out, f.bytes);
      const row = await apiClient.createResource({ filePath: out, name: `${key} ${runId}`, ownerId: ownerGroupId, contentType: f.type, exactBytes: key === 'webp' });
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

  for (const key of ['gif', 'webp']) {
    test(`a one-frame ${key} clears the spinner, shows the image and offers no animation controls`, async ({ page }) => {
      await open(page, key);
      const img = page.locator(`${LIGHTBOX} [data-lightbox-media] img`);
      await expect(img).toBeVisible();
      await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0);
      const store = (what: string) => page.evaluate((w) => (window as any).Alpine.store('lightbox')[w], what);
      // Give the Worker time to report its final count, then check nothing was left busy.
      await page.waitForTimeout(800);
      expect(await store('loading')).toBe(false);
      await expect(page.locator(`${LIGHTBOX} [aria-busy="true"]:visible`)).toHaveCount(0);
      await expect(img).not.toHaveAttribute('data-anim-mode', /.+/);
      await expect(page.locator(`${LIGHTBOX} [role="group"][aria-label="Animation controls"]`)).toHaveCount(0);
      // Zoom works: the metrics measure the live image.
      expect(await page.evaluate(() => (window as any).Alpine.store('lightbox').nativeZoomMetrics())).not.toBeNull();
      expect(await page.evaluate(() => (window as any).Alpine.store('lightbox').nativeZoomPercent())).not.toBeNull();
      await page.evaluate(() => (window as any).Alpine.store('lightbox').setZoomLevel(2));
      await expect.poll(() => store('zoomLevel')).toBe(2);
    });
  }
});
