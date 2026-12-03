import { test, expect } from '../../fixtures/a11y.fixture';
import AxeBuilder from '@axe-core/playwright';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { png } from '../../helpers/png';

/**
 * Axe over a four-image Version Comparison (the slot rows, the banner with the
 * pair, the metadata table and the component) and over the version panel with
 * boxes disabled by the images rule.
 */
const HOST = '[data-compare-image] y11n-image-compare';
const TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'];

test.describe('comparing several images: accessibility', () => {
  let resourceId: number;

  test.beforeAll(async ({ apiClient, request, baseURL }) => {
    const runId = Date.now() + Math.floor(Math.random() * 100000);
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'compare-multi-a11y-'));
    const marker = [runId % 251, 9, 13] as [number, number, number];
    const first = path.join(dir, `multi-a11y-1-${runId}.png`);
    fs.writeFileSync(first, png(120, 80, (x, y) => (x === 0 && y === 0 ? marker : [200, 30, 30])));
    const category = await apiClient.createCategory(`Multi A11y ${runId}`, 'multi compare a11y');
    const group = await apiClient.createGroup({ name: `Multi A11y Owner ${runId}`, categoryId: category.ID });
    resourceId = (await apiClient.createResource({ filePath: first, contentType: 'image/png', exactBytes: true, name: `Multi A11y ${runId}`, ownerId: group.ID })).ID;
    for (let i = 2; i <= 4; i++) {
      const up = await request.post(`${baseURL}/v1/resource/versions?resourceId=${resourceId}`, {
        multipart: { file: { name: `multi-a11y-${i}-${runId}.png`, mimeType: 'image/png', buffer: png(120, 80, (x, y) => (x === 0 && y === 0 ? marker : [200, 50 * i, 30])) }, comment: `v${i}` },
      });
      expect(up.ok()).toBeTruthy();
    }
    const pdf = await request.post(`${baseURL}/v1/resource/versions?resourceId=${resourceId}`, {
      multipart: { file: { name: `multi-a11y-${runId}.pdf`, mimeType: 'application/pdf', buffer: Buffer.from(`%PDF-1.4\n% ${runId}\n%%EOF\n`) }, comment: 'pdf' },
    });
    expect(pdf.ok()).toBeTruthy();
  });

  test('a four-image comparison page', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${resourceId}&v1=1&r2=${resourceId}&v2=2&r3=${resourceId}&v3=3&r4=${resourceId}&v4=4`);
    await page.waitForFunction((sel) => document.querySelector(sel) !== null, HOST);
    await page.locator(`${HOST} [data-mode="difference"]`).click();
    await expect(page.locator('.compare-stat', { hasText: 'Changed pixels' })).toBeVisible();
    const results = await new AxeBuilder({ page })
      .include('.compare-page')
      .withTags(TAGS)
      .analyze();
    expect(results.violations, JSON.stringify(results.violations, null, 2)).toEqual([]);
  });

  test('the version panel with boxes disabled by the images rule', async ({ page }) => {
    await page.goto(`/resource?id=${resourceId}`);
    await page.getByRole('button', { name: 'Compare', exact: true }).click();
    await page.getByRole('checkbox', { name: 'Select version 5 for comparison' }).check();
    await page.getByRole('checkbox', { name: 'Select version 1 for comparison' }).check();
    await expect(page.getByRole('checkbox', { name: 'Select version 2 for comparison' })).toBeDisabled();
    // Out from under the sticky navbar, which otherwise covers whichever row the
    // clicks left at the top of the viewport (target-size: "partially obscured")
    await page.getByTestId('version-compare-reason').evaluate((el) => el.scrollIntoView({ block: 'center' }));
    const results = await new AxeBuilder({ page })
      .include('[data-resource-versions]')
      .withTags(TAGS)
      .analyze();
    expect(results.violations, JSON.stringify(results.violations, null, 2)).toEqual([]);
  });
});
