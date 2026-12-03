import { test, expect } from '../../fixtures/a11y.fixture';
import AxeBuilder from '@axe-core/playwright';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { png } from '../../helpers/png';

/**
 * Axe over the image comparison (y11n-image-compare, ADR 0012) and the banner, in
 * each of its six modes and with Blink running. Scoped to the component and the
 * banner: pre-existing page findings are baselined elsewhere.
 */
const HOST = '[data-compare-image] y11n-image-compare';

test.describe('compare page: image comparison accessibility', () => {
  let resourceId: number;

  test.beforeAll(async ({ apiClient, request, baseURL }) => {
    const runId = Date.now() + Math.floor(Math.random() * 100000);
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'compare-y11n-a11y-'));
    const marker = [runId % 251, 7, 11] as [number, number, number];
    const v1 = path.join(dir, `a11y-v1-${runId}.png`);
    fs.writeFileSync(v1, png(160, 90, (x, y) => (x === 0 && y === 0 ? marker : [200, 30, 30])));
    const category = await apiClient.createCategory(`Y11n A11y ${runId}`, 'y11n compare a11y');
    const group = await apiClient.createGroup({ name: `Y11n A11y Owner ${runId}`, categoryId: category.ID });
    const resource = await apiClient.createResource({ filePath: v1, contentType: 'image/png', exactBytes: true, name: `Y11n A11y ${runId}`, ownerId: group.ID });
    resourceId = resource.ID;
    const v2 = png(160, 90, (x, y) => (x === 0 && y === 0 ? marker : x >= 80 ? [30, 30, 200] : [200, 30, 30]));
    const up = await request.post(`${baseURL}/v1/resource/versions?resourceId=${resourceId}`, {
      multipart: { file: { name: `a11y-v2-${runId}.png`, mimeType: 'image/png', buffer: v2 }, comment: 'second' },
    });
    expect(up.ok()).toBeTruthy();
  });

  test('the component and the banner in all six modes, and with Blink running', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${resourceId}&v1=1&r2=${resourceId}&v2=2`);
    await page.waitForFunction((sel) => document.querySelector(sel) !== null, HOST);
    const audit = async (context: string) => {
      const results = await new AxeBuilder({ page })
        .include('[data-compare-image]')
        .include('.compare-summary')
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
        .analyze();
      expect(results.violations, `${context}: ${JSON.stringify(results.violations, null, 2)}`).toEqual([]);
    };
    for (const mode of ['side-by-side', 'toggle', 'fade', 'wipe', 'onion-skin', 'difference']) {
      await page.locator(`${HOST} [data-mode="${mode}"]`).click();
      await expect(page.locator(`${HOST} [data-mode="${mode}"]`)).toHaveAttribute('aria-pressed', 'true');
      await audit(mode);
    }
    await expect(page.locator('.compare-stat', { hasText: 'Changed pixels' })).toContainText('50%');
    await audit('difference with Changed pixels shown');
    await page.locator(`${HOST} [data-mode="toggle"]`).click();
    await page.locator(`${HOST} [data-ref="blink-btn"]`).click();
    await expect(page.locator(`${HOST} [data-ref="blink-btn"]`)).toHaveAttribute('aria-pressed', 'true');
    await audit('toggle with Blink running');
  });
});
