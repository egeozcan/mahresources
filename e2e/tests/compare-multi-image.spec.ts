import { test, expect } from '../fixtures/base.fixture';
import type { Page } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { png } from '../helpers/png';
import { MRQLPage } from '../pages/MRQLPage';

/**
 * A Version Comparison of three to six images (CONTEXT.md): reached from the
 * resource bulk action and from a resource page's version panel, rendered on
 * /resource/compare with one row per slot. docs/plans/2026-12-03-multi-image-compare.md.
 */

const HOST = '[data-compare-image] y11n-image-compare';

/** Versions in the order the component shows them, read from its figures */
async function mountedVersions(page: Page) {
  return page.locator(`${HOST} figure img`).evaluateAll((imgs) =>
    imgs.map((img) => new URL((img as HTMLImageElement).src).searchParams.get('versionId')));
}

async function checkCard(page: Page, id: number) {
  const box = page.locator(`[x-data*="itemId: ${id}"] input[type="checkbox"]`).first();
  await expect(box).toBeVisible({ timeout: 10000 });
  await box.check();
}

test.describe.serial('comparing three to six images', () => {
  let runId: number;
  let ownerId: number;
  let prefix: string;
  const images: Array<{ ID: number; version: number }> = [];
  let pdfId: number;
  let panelResourceId: number;
  let fixtureDir: string;

  test.beforeAll(async ({ apiClient, request, baseURL }) => {
    runId = Date.now() + Math.floor(Math.random() * 100000);
    prefix = `multi-cmp-${runId}`;
    fixtureDir = fs.mkdtempSync(path.join(os.tmpdir(), 'compare-multi-'));
    const category = await apiClient.createCategory(`${prefix} category`, 'multi compare');
    const group = await apiClient.createGroup({ name: `${prefix} owner`, categoryId: category.ID });
    ownerId = group.ID;
    const marker = [runId % 251, (runId >> 8) % 251, (runId >> 16) % 251] as [number, number, number];

    for (let i = 0; i < 7; i++) {
      const file = path.join(fixtureDir, `img-${i}.png`);
      // A per-run marker and a per-image colour keep every file unique
      fs.writeFileSync(file, png(60, 40, (x, y) => (x === 0 && y === 0 ? marker : [30 * i, 255 - 30 * i, (x * 4) % 255])));
      const r = await apiClient.createResource({ filePath: file, contentType: 'image/png', exactBytes: true, name: `${prefix} image ${i}`, ownerId });
      const versions = (await (await request.get(`${baseURL}/v1/resource/versions?resourceId=${r.ID}`)).json()) as Array<{ id: number }>;
      images.push({ ID: r.ID, version: versions[0]!.id });
    }
    const pdfFile = path.join(fixtureDir, 'doc.pdf');
    fs.writeFileSync(pdfFile, `%PDF-1.4\n% ${runId}\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n`);
    pdfId = (await apiClient.createResource({ filePath: pdfFile, contentType: 'application/pdf', exactBytes: true, name: `${prefix} document`, ownerId })).ID;

    // A resource with four image versions and a PDF one, for the version panel
    const base = path.join(fixtureDir, 'panel-1.png');
    fs.writeFileSync(base, png(50, 50, (x, y) => (x === 0 && y === 0 ? marker : [200, 10, 10])));
    panelResourceId = (await apiClient.createResource({ filePath: base, contentType: 'image/png', exactBytes: true, name: `${prefix} panel`, ownerId })).ID;
    for (let i = 2; i <= 4; i++) {
      const up = await request.post(`${baseURL}/v1/resource/versions?resourceId=${panelResourceId}`, {
        multipart: { file: { name: `panel-${i}.png`, mimeType: 'image/png', buffer: png(50, 50, (x, y) => (x === 0 && y === 0 ? marker : [200, 40 * i, 10])) }, comment: `v${i}` },
      });
      expect(up.ok()).toBeTruthy();
    }
    const pdfUp = await request.post(`${baseURL}/v1/resource/versions?resourceId=${panelResourceId}`, {
      multipart: { file: { name: 'panel.pdf', mimeType: 'application/pdf', buffer: Buffer.from(`%PDF-1.4\n% panel ${runId}\n%%EOF\n`) }, comment: 'pdf' },
    });
    expect(pdfUp.ok()).toBeTruthy();
  });

  test.afterAll(() => {
    if (fixtureDir) fs.rmSync(fixtureDir, { recursive: true, force: true });
  });

  test('bulk: three images open in selection order, the first as slot 1', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerId}`);
    const [a, b, c] = images;
    for (const r of [c!, a!, b!]) await checkCard(page, r.ID);
    const compare = page.getByTestId('bulk-compare-action');
    await expect(compare).toBeEnabled();
    await compare.click();
    await page.waitForURL(/\/resource\/compare\?/);
    // The server fills the versions in with one redirect
    await expect(page).toHaveURL(new RegExp(`r1=${c!.ID}.*r2=${a!.ID}.*r3=${b!.ID}`));
    await expect(page.locator('[data-compare-slot]')).toHaveCount(3);
    await expect.poll(() => mountedVersions(page)).toEqual([c!, a!, b!].map((r) => String(r.version)));
  });

  test('bulk: the count and image rules explain themselves', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerId}`);
    const compare = page.getByTestId('bulk-compare-action');
    const reason = page.locator('[data-bulk-action="compare"] [role="status"]');

    await checkCard(page, images[0]!.ID);
    await expect(compare).toBeDisabled();
    await expect(reason).toHaveText('Select at least 2 items.');

    await checkCard(page, pdfId);
    await expect(compare, 'two of any type still compare').toBeEnabled();

    await checkCard(page, images[1]!.ID);
    await expect(compare).toBeDisabled();
    await expect(reason).toHaveText('Only images can be compared more than two at a time.');
    await page.locator(`[x-data*="itemId: ${pdfId}"] input[type="checkbox"]`).first().uncheck();
    await expect(compare).toBeEnabled();

    for (const r of images.slice(2)) await checkCard(page, r.ID);
    await expect(compare).toBeDisabled();
    await expect(reason).toHaveText('Select at most 6 items.');
  });

  test('bulk from the Details list opens the comparison', async ({ page }) => {
    await page.goto(`/resources/details?OwnerId=${ownerId}`);
    for (const r of images.slice(0, 3)) await checkCard(page, r.ID);
    await page.getByTestId('bulk-compare-action').click();
    await page.waitForURL(/\/resource\/compare\?.*v3=/);
    await expect(page.locator('[data-compare-slot]')).toHaveCount(3);
  });

  test('one image failing to load leaves the other five in the comparison', async ({ page }) => {
    const six = images.slice(0, 6);
    await page.route(`**/v1/resource/version/file?versionId=${six[2]!.version}`, (route) => route.abort());
    await page.goto(`/resource/compare?${six.map((r, i) => `r${i + 1}=${r.ID}&v${i + 1}=1`).join('&')}`);
    await expect.poll(() => mountedVersions(page)).toEqual(six.map((r) => String(r.version)));
    // y11n's own per-image error, not the app's whole-comparison fallback
    await expect(page.locator('.compare-image-failure')).toHaveText('');
    await expect.poll(() => page.locator(HOST).evaluate((host) =>
      [...(host as HTMLElement).shadowRoot!.querySelectorAll('img')].filter((img) => img.complete && img.naturalWidth > 0).length,
    )).toBeGreaterThanOrEqual(5);
  });

  test('bulk from MRQL resource results opens the comparison', async ({ page }) => {
    const mrql = new MRQLPage(page);
    await mrql.navigate();
    await mrql.enterQuery(`type = resource AND name ~ "${prefix} image"`);
    await mrql.executeQuery();
    const resources = page.locator('[data-selection-scope="mrql-resource"]');
    for (const r of images.slice(0, 4)) {
      await resources.locator(`[x-data*="itemId: ${r.ID}"] .card-checkbox`).first().check();
    }
    await resources.getByTestId('bulk-compare-action').click();
    await page.waitForURL(/\/resource\/compare\?.*v4=/);
    await expect(page.locator('[data-compare-slot]')).toHaveCount(4);
  });

  test('the page: no swap, no merge, a metadata table, image-only pickers that move one slot', async ({ page }) => {
    const ids = images.slice(0, 3).map((r) => r.ID);
    await page.goto(`/resource/compare?r1=${ids[0]}&r2=${ids[1]}&r3=${panelResourceId}&v3=2&from=x`);
    await expect(page.locator('[data-compare-slot]')).toHaveCount(3);
    await expect(page.locator('.compare-swap-btn')).toHaveCount(0);
    await expect(page.locator('summary', { hasText: 'Merge' })).toHaveCount(0);
    await expect(page.locator('.compare-stat', { hasText: 'Images' })).toContainText('3');

    const region = page.getByRole('region', { name: 'Metadata' });
    // A leading column for the field names, then one per slot
    await expect(region.locator('thead th')).toHaveCount(4);
    await expect(region.locator('thead th').nth(1)).toHaveText(`${prefix} image 0`);
    await expect(region.locator('tr[data-meta-row="hash"]')).toContainText('Differs');
    await expect(region.locator('tr[data-meta-row="contentType"]')).not.toContainText('Differs');

    // Slot 3's picker offers the panel resource's image versions only
    const picker = page.locator('[data-compare-slot="3"] select');
    const offered = await picker.locator('option').evaluateAll((os) => os.map((o) => (o as HTMLOptionElement).value));
    expect(offered.sort()).toEqual(['1', '2', '3', '4']);
    await picker.selectOption('4');
    await page.waitForURL(/v3=4/);
    const url = new URL(page.url());
    expect(url.searchParams.get('v1')).not.toBeNull();
    expect(url.searchParams.get('r3')).toBe(String(panelResourceId));
    expect(url.searchParams.get('from')).toBe('x');
  });

  test('Changed pixels names the measured pair', async ({ page }) => {
    const ids = images.slice(0, 3).map((r) => r.ID);
    await page.goto(`/resource/compare?r1=${ids[0]}&r2=${ids[1]}&r3=${ids[2]}`);
    await page.waitForURL(/v3=/);
    const stat = page.locator('.compare-stat', { hasText: 'Changed pixels' });
    await expect(stat).toBeHidden();
    await page.locator(`${HOST} [data-mode="difference"]`).click();
    await expect(stat).toBeVisible();
    await expect(stat).toContainText(`${prefix} image 0 vs ${prefix} image 1`);
    await page.locator(`${HOST} [data-ref="swap-pair-btn"]`).click();
    await expect(stat).toContainText(`${prefix} image 1 vs ${prefix} image 0`);
  });

  test('a malformed or invalid set says what is wrong', async ({ page }) => {
    const [a, b, c] = images;
    let response = await page.goto(`/resource/compare?r1=${a!.ID}&r2=${b!.ID}&r4=${c!.ID}`);
    expect(response!.status()).toBe(400);
    await expect(page.getByText('r3 is missing', { exact: false })).toBeVisible();

    response = await page.goto(`/resource/compare?r1=${a!.ID}&r2=${b!.ID}&r3=${pdfId}`);
    expect(response!.status()).toBe(400);
    await expect(page.getByText('Only images can be compared more than two at a time', { exact: false })).toBeVisible();
  });

  test('at 320px the metadata and the pair stay reachable', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 800 });
    const ids = images.slice(0, 6).map((r) => r.ID);
    await page.goto(`/resource/compare?${ids.map((id, i) => `r${i + 1}=${id}`).join('&')}`);
    await page.waitForURL(/v6=/);
    const region = page.getByRole('region', { name: 'Metadata' });
    // The region is a Tab stop of its own, right after the Metadata summary
    await page.locator('summary', { hasText: 'Metadata' }).focus();
    await page.keyboard.press('Tab');
    await expect(region).toBeFocused();
    const scrollLeft = () => region.evaluate((el) => el.scrollLeft);
    expect(await scrollLeft()).toBe(0);
    await page.keyboard.press('ArrowRight');
    await expect.poll(scrollLeft, 'the arrow keys scroll the focused table').toBeGreaterThan(0);
    await page.keyboard.press('End');
    for (let i = 0; i < 80; i++) await page.keyboard.press('ArrowRight');
    // Keyboard scrolling is animated. Let it reach the end before tabbing:
    // frames still running after a Tab move the region on their own, and
    // that is what once made this test pass or fail by timing.
    await expect.poll(() => region.evaluate((el) => el.scrollWidth - el.clientWidth - el.scrollLeft)).toBe(0);
    // The last Copy button is reached with Tab, and focusing it brings it into
    // the region's box. Chromium's own focus scroll leaves a control that is
    // already partly in view where it is, so the region scrolls it in itself.
    const copies = region.locator('tr[data-meta-row="hash"] button');
    await expect(copies).toHaveCount(6);
    for (let i = 0; i < 6; i++) await page.keyboard.press('Tab');
    await expect(copies.last()).toBeFocused();
    // Polled: the browser may still be scrolling the focused button into view
    await expect.poll(() => copies.last().evaluate((button) => {
      const r = button.getBoundingClientRect();
      const reg = button.closest('[role="region"]') as HTMLElement;
      const left = reg.getBoundingClientRect().left + reg.clientLeft;
      return r.left >= left - 1 && r.right <= left + reg.clientWidth + 1;
    })).toBe(true);

    // A mouse press on a half-clipped Copy button leaves the region where it
    // is: scrolling it on mousedown would move the button from under the click
    const pressAt = await copies.nth(1).evaluate((button) => {
      const reg = button.closest('[role="region"]') as HTMLElement;
      reg.scrollLeft = 0;
      const right = reg.getBoundingClientRect().left + reg.clientLeft + reg.clientWidth;
      reg.scrollLeft += button.getBoundingClientRect().left - right + 15;
      const r = button.getBoundingClientRect();
      return { x: r.left + 5, y: r.top + r.height / 2, scrollLeft: reg.scrollLeft };
    });
    await page.mouse.click(pressAt.x, pressAt.y);
    await expect(copies.nth(1)).toBeFocused();
    expect(await scrollLeft()).toBe(pressAt.scrollLeft);

    await page.locator(`${HOST} [data-mode="difference"]`).click();
    const stat = page.locator('.compare-stat', { hasText: 'Changed pixels' });
    await expect(stat).toBeVisible();
    await expect(stat).toContainText(`${prefix} image 0 vs ${prefix} image 1`);
    await expect(stat).toContainText('%');
    // Every line of the wrapped pill, not just its outer box, stays on screen
    const offscreen = await stat.evaluate((el) => {
      const range = document.createRange();
      range.selectNodeContents(el);
      return [...range.getClientRects()].some((r) => r.width > 0 && (r.left < 0 || r.right > window.innerWidth));
    });
    expect(offscreen).toBe(false);
  });

  test('version panel: up to six versions, images only past two, in version order', async ({ page }) => {
    await page.goto(`/resource?id=${panelResourceId}`);
    await page.getByRole('button', { name: 'Compare', exact: true }).click();
    const box = (n: number) => page.getByRole('checkbox', { name: `Select version ${n} for comparison` });
    const reason = page.getByTestId('version-compare-reason');
    const go = page.getByRole('link', { name: 'Compare Selected' });

    await box(5).check();
    await box(1).check();
    await expect(go).toBeVisible();
    for (const n of [2, 3, 4]) await expect(box(n)).toBeDisabled();
    await expect(reason).toHaveText('Only images can be compared more than two at a time.');

    await box(5).uncheck();
    await box(3).check();
    await box(2).check();
    await expect(box(5)).toBeDisabled();
    await expect(box(4)).toBeEnabled();
    await expect(go).toHaveAttribute('href',
      `/resource/compare?r1=${panelResourceId}&r2=${panelResourceId}&r3=${panelResourceId}&v1=1&v2=2&v3=3`);
    await go.click();
    await expect(page.locator('[data-compare-slot]')).toHaveCount(3);
  });
});
