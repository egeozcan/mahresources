import { test, expect } from '../../fixtures/base.fixture';
import fs from 'fs';
import os from 'os';
import path from 'path';

/**
 * WebKit decodes TIFF itself, so the viewer must show it as it is: no /v1/resource/display request, no
 * "Converted preview" pill (docs/plans/2026-12-17-lightbox-media-compat.md, Tests: WebKit native decode).
 * Chromium and Firefox cannot decode TIFF and convert it; they are covered by lightbox-conversion.spec.ts.
 */

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';

test('WebKit opens a TIFF natively, with no conversion request', async ({ page, apiClient, browserName }) => {
  test.skip(browserName !== 'webkit', 'only WebKit decodes TIFF natively');
  const runId = Date.now();
  const category = await apiClient.createCategory(`Native Decode Category ${runId}`, 'native decode');
  const owner = await apiClient.createGroup({ name: `Native Decode Owner ${runId}`, categoryId: category.ID });
  const tiff = path.join(os.tmpdir(), `native-decode-${runId}.tiff`);
  fs.writeFileSync(tiff, Buffer.concat([fs.readFileSync(path.join(__dirname, '../../test-assets/sample-tiff-3000x2000.tiff')), Buffer.from(`n${runId}`)]));
  const resource = await apiClient.createResource({ filePath: tiff, name: `Native Tiff ${runId}`, ownerId: owner.ID, contentType: 'image/tiff', exactBytes: true });
  try {
    const display: string[] = [];
    page.on('request', (r) => { if (r.url().includes('/v1/resource/display')) display.push(r.url()); });
    await page.goto(`/resources?OwnerId=${owner.ID}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${resource.ID}"]`).click();
    const img = page.locator(`${LIGHTBOX} [data-lightbox-media] img`).first();
    await expect(img).toBeVisible();
    await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBe(3000);
    await expect(page.locator(`${LIGHTBOX} [data-converted-pill]`)).toHaveCount(0);
    expect(display).toEqual([]);
  } finally {
    await apiClient.deleteResource(resource.ID).catch(() => {});
    await apiClient.deleteGroup(owner.ID).catch(() => {});
    await apiClient.deleteCategory(category.ID).catch(() => {});
  }
});
