import { test, expect } from '../../fixtures/base.fixture';
import { expectComponentNoViolations } from '../../helpers/accessibility/axe-helper';
import { hasImageMagick } from '../../helpers/mediaTools';
import type { Page } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const ASSETS = path.join(__dirname, '../../test-assets');

// Every worker shares one server and the server dedups uploads by content hash, so each run
// needs bytes of its own. TIFF is IFD-based and ignores trailing bytes.
function distinct(file: string, tag: string): string {
  const out = path.join(os.tmpdir(), `lightbox-conversion-${tag}${path.extname(file)}`);
  fs.writeFileSync(out, Buffer.concat([fs.readFileSync(path.join(ASSETS, file)), Buffer.from(tag)]));
  return out;
}

/**
 * Images the browser cannot decode: the viewer asks the server for a converted preview
 * (GET /v1/resource/display), says so with a pill, and measures zoom against the original
 * pixels. When no conversion is possible it shows a card with a poster and Download.
 */
test.describe.serial('Lightbox: images the browser cannot decode', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  const ids: Record<string, number> = {};
  const names = {
    tiff: `Big Tiff ${runId}`,
    overCap: `Over Cap Psd ${runId}`,
    heicBad: `Undecodable Heic ${runId}`,
    psd: `Layered Psd ${runId}`,
    heic: `Photo Heic ${runId}`,
    png: `Plain Png ${runId}`,
    doomed: `Doomed Tiff ${runId}`,
  };

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Conversion Category ${runId}`, 'conversion')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Conversion Owner ${runId}`, categoryId })).ID;
    const upload = async (key: keyof typeof names, file: string, exactBytes = false) => {
      ids[key] = (await apiClient.createResource({
        filePath: exactBytes ? path.join(ASSETS, file) : distinct(file, `${key}-${runId}`),
        name: names[key],
        ownerId: ownerGroupId,
        exactBytes: true,
      })).ID;
    };
    // The upload path decodes every TIFF, so a TIFF that cannot convert cannot be stored: the
    // failed conversions here are an undecodable HEIC and a PSD declaring 400 MP.
    await upload('png', 'sample-image-2.png');
    await upload('doomed', 'sample-tiff-3000x2000.tiff');
    await upload('heicBad', 'compare-heic-undecodable.heic', true);
    await upload('heic', 'sample-heic.heic', true);
    await upload('psd', 'sample-photoshop.psd', true);
    await upload('overCap', 'sample-photoshop-over-cap.psd', true);
    await upload('tiff', 'sample-tiff-3000x2000.tiff');
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of Object.values(ids)) await apiClient.deleteResource(id).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  async function openItem(page: Page, key: keyof typeof names) {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${ids[key]}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox).toBeVisible();
    return lightbox;
  }

  const live = (page: Page) =>
    page.evaluate(() => (window as any).Alpine.store('lightbox').liveRegion?.textContent || '');

  const displayResponse = (page: Page, key: keyof typeof names) =>
    page.waitForResponse((r) => r.url().includes(`/v1/resource/display?id=${ids[key]}`));

  test('a TIFF opens as a converted preview with a pill and original-size zoom', async ({ page }) => {
    const responded = displayResponse(page, 'tiff');
    const lightbox = await openItem(page, 'tiff');
    const response = await responded;
    expect(response.status()).toBe(200);
    expect(response.headers()['content-type']).toBe('image/jpeg');
    expect(response.headers()['x-original-width']).toBe('3000');
    expect(response.headers()['x-original-height']).toBe('2000');

    const img = lightbox.locator('[data-lightbox-media] img').first();
    await expect(lightbox.locator('[data-converted-pill]')).toHaveText('Converted preview');
    await expect.poll(() => img.evaluate((i: HTMLImageElement) => i.naturalWidth)).toBe(2560);
    await expect(lightbox.locator('[data-lightbox-media] [role="status"][aria-busy]')).toHaveAttribute('aria-busy', 'false');
    await expect(lightbox.locator('[data-fallback-card]')).toHaveCount(0);
    await expect.poll(() => live(page)).toContain('converted preview');

    // 100% means the ORIGINAL 3000 px, not the 2560 px copy on screen.
    const displayedW = await img.evaluate((i: HTMLImageElement) => i.clientWidth);
    const zoom = lightbox.getByRole('button', { name: /Zoom level/ });
    await expect(zoom).toHaveText(`${Math.round((displayedW / 3000) * 100)}%`);
    await expect(zoom).toHaveAttribute('title', /original 3000x2000/);

    // The crop UI needs pixels the browser can decode; Rotate runs on the server and stays.
    await expect(lightbox.getByRole('button', { name: 'Crop image' })).toBeHidden();
    await expect(lightbox.getByRole('button', { name: 'Rotate 90 degrees clockwise' })).toBeVisible();
  });

  test('the converted preview is cached: reopening shows it straight away', async ({ page }) => {
    const lightbox = await openItem(page, 'tiff');
    await expect(lightbox.locator('[data-converted-pill]')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden();

    await page.locator(`[data-lightbox-item][data-resource-id="${ids.tiff}"]`).click();
    await expect(lightbox.locator('[data-converted-pill]')).toBeVisible();
    await expect(lightbox.locator('[data-lightbox-media] [role="status"][aria-busy]')).toHaveAttribute('aria-busy', 'false');
  });

  test('the converted state passes axe', async ({ page }) => {
    const lightbox = await openItem(page, 'tiff');
    await expect(lightbox.locator('[data-converted-pill]')).toBeVisible();
    await expectComponentNoViolations(page, '[data-lightbox-media]');
  });

  for (const key of ['psd', 'heic'] as const) {
    test(`${key.toUpperCase()} converts when the server has ImageMagick`, async ({ page }) => {
      test.skip(!hasImageMagick(), 'needs ImageMagick on PATH');
      const probe = await page.request.get(`/v1/resource/display?id=${ids[key]}`);
      test.skip(probe.status() !== 200, `this ImageMagick build cannot read ${key} (${probe.status()})`);
      const lightbox = await openItem(page, key);
      await expect(lightbox.locator('[data-converted-pill]')).toBeVisible();
      await expect(lightbox.locator('[data-fallback-card]')).toHaveCount(0);
    });
  }

  for (const key of ['overCap', 'heicBad'] as const) {
    test(`${key}: no conversion is possible, so a card offers the poster, Download and the resource page`, async ({ page }) => {
      const responded = displayResponse(page, key);
      const lightbox = await openItem(page, key);
      const response = await responded;
      expect(response.status()).toBe(422);
      expect(response.headers()['cache-control']).toBe('no-store');

      const card = lightbox.locator('[data-fallback-card]');
      await expect(card).toBeVisible();
      await expect(card.getByRole('heading', { name: "Can't show this image here" })).toBeVisible();
      await expect(card).toContainText("This browser can't show");
      await expect(card.getByRole('link', { name: 'Download' })).toHaveAttribute('href', new RegExp(`/v1/resource/view\\?id=${ids[key]}`));
      await expect(card.getByRole('link', { name: 'Download' })).toHaveAttribute('download', names[key]);
      await expect(card.getByRole('link', { name: 'Open resource page' })).toHaveAttribute('href', `/resource?id=${ids[key]}`);
      await expect(card.locator('img[data-fallback-poster]')).toHaveAttribute('src', new RegExp(`/v1/resource/preview\\?id=${ids[key]}`));
      await expect(lightbox.locator('[data-converted-pill]')).toHaveCount(0);
      await expect(lightbox.locator('[data-lightbox-media] [role="status"][aria-busy]')).toHaveAttribute('aria-busy', 'false');
      await expect.poll(() => live(page)).toContain("Can't show");
      // The card does not hold a role of its own; announce() speaks it.
      await expect(card).not.toHaveAttribute('role', 'status');
    });
  }

  test('the fallback card passes axe', async ({ page }) => {
    const lightbox = await openItem(page, 'heicBad');
    await expect(lightbox.locator('[data-fallback-card]')).toBeVisible();
    await expectComponentNoViolations(page, '[data-fallback-card]');
  });

  test('the fallback card has no zoom: the readout is hidden and the wheel and a double click leave the zoom alone', async ({ page }) => {
    const lightbox = await openItem(page, 'heicBad');
    const card = lightbox.locator('[data-fallback-card]');
    await expect(card).toBeVisible();
    await expect(lightbox.locator('[aria-controls="zoom-preset-popover"]')).toBeHidden();
    const zoom = () => page.evaluate(() => (window as any).Alpine.store('lightbox').zoomLevel);
    expect(await zoom()).toBe(1);
    await card.locator('img[data-fallback-poster]').hover();
    // A wheel step over 10 px pages to the neighbouring item, so this one stays under it: a
    // zoomable image would still grow by 1.002^8.
    await page.keyboard.down('Control');
    await page.mouse.wheel(0, -8);
    await page.keyboard.up('Control');
    await card.locator('img[data-fallback-poster]').dblclick();
    await page.waitForTimeout(400);
    expect(await zoom()).toBe(1);
    await expect(card).toBeVisible();
    await expect(lightbox.locator('[aria-controls="zoom-preset-popover"]')).toBeHidden();
  });

  test('the fallback card stays on reopen without a spinner', async ({ page }) => {
    const lightbox = await openItem(page, 'heicBad');
    await expect(lightbox.locator('[data-fallback-card]')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden();
    await page.locator(`[data-lightbox-item][data-resource-id="${ids.heicBad}"]`).click();
    await expect(lightbox.locator('[data-fallback-card]')).toBeVisible();
    await expect(lightbox.locator('[data-lightbox-media] [role="status"][aria-busy]')).toHaveAttribute('aria-busy', 'false');
  });

  test('a TIFF deleted behind the viewer shows the deleted overlay, not a card or a conversion', async ({ page, apiClient }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');
    const doomedId = ids.doomed;
    await apiClient.deleteResource(doomedId);
    delete ids.doomed;
    let converted = false;
    page.on('request', (r) => { if (r.url().includes('/v1/resource/display')) converted = true; });
    // The list still holds the card, so the viewer opens on the deleted file.
    await page.locator(`[data-lightbox-item][data-resource-id="${doomedId}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox.locator('[data-media-error]')).toBeVisible();
    await expect(lightbox.locator('[data-fallback-card]')).toHaveCount(0);
    expect(converted).toBe(false);
  });

  test('a network failure on a TIFF shows the deleted overlay, never a card', async ({ page }) => {
    await page.route(`**/v1/resource/view?id=${ids.tiff}*`, (route) => route.abort());
    const lightbox = await openItem(page, 'tiff');
    await expect(lightbox.locator('[data-media-error]')).toBeVisible();
    await expect(lightbox.locator('[data-fallback-card]')).toHaveCount(0);
  });

  test('focus lands on the dialog when the focused card link disappears', async ({ page }) => {
    const lightbox = await openItem(page, 'heicBad');
    const download = lightbox.locator('[data-fallback-card]').getByRole('link', { name: 'Download' });
    await download.focus();
    await expect(download).toBeFocused();
    await page.keyboard.press('ArrowRight'); // a link does not own the arrows
    await expect(lightbox.locator('[data-fallback-card]')).toHaveCount(0);
    await expect.poll(() => page.evaluate(() => document.activeElement?.getAttribute('role'))).toBe('dialog');
  });

  test('a load that stalls offers Download after the watchdog, and a normal load never does', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.evaluate(() => { (window as any).Alpine.store('lightbox').stallTimeoutMs = 400; });
    await page.route(`**/v1/resource/view?id=${ids.png}*`, () => { /* never answers */ });

    await page.locator(`[data-lightbox-item][data-resource-id="${ids.png}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    const link = lightbox.getByRole('link', { name: 'Still loading. Download instead' });
    await expect(link).toBeVisible();
    await expect(link).toHaveAttribute('href', new RegExp(`/v1/resource/view\\?id=${ids.png}`));
    await link.focus();
    await expect(link).toBeFocused();
    await expect(lightbox.locator('[data-lightbox-media] [role="status"][aria-busy]')).toHaveAttribute('aria-busy', 'true');
    await expect.poll(() => live(page)).toContain('Still loading');

    // Another item that loads promptly never shows the link.
    await page.unroute(`**/v1/resource/view?id=${ids.png}*`);
    await page.keyboard.press('Escape');
    await page.locator(`[data-lightbox-item][data-resource-id="${ids.tiff}"]`).click();
    await expect(lightbox.locator('[data-converted-pill]')).toBeVisible();
    await page.waitForTimeout(800);
    await expect(lightbox.getByRole('link', { name: 'Still loading. Download instead' })).toBeHidden();
  });
});
