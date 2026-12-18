import { test, expect } from '../../fixtures/base.fixture';
import { buildGif, solid } from '../../helpers/gifBuilder';
import { uniqueAssetFile } from '../../helpers/unique-upload';
import type { Page } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';

/**
 * Resource Versions in the lightbox with the new media (docs/plans/2026-12-17-lightbox-media-compat.md, Tests):
 * a historical GIF version animates, steps and saves its frame with that version's file while the current
 * version is a still image; and the "Current Version cannot be displayed" card offers Download.
 */

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const CANVAS = '[data-anim-canvas]';
const ASSETS = path.join(__dirname, '../../test-assets');

test.describe('Lightbox: versions of animated and unviewable resources', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  const created: number[] = [];

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Media Versions Category ${runId}`, 'versions')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Media Versions Owner ${runId}`, categoryId })).ID;
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of created) await apiClient.deleteResource(id).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  /** Uploads `bytes` as a new version of the resource and returns the versions, oldest first. */
  async function addVersion(request: any, resourceId: number, name: string, mimeType: string, buffer: Buffer) {
    const response = await request.post(`/v1/resource/versions?resourceId=${resourceId}`, { multipart: { file: { name, mimeType, buffer } } });
    expect(response.ok()).toBeTruthy();
    const versions = await (await request.get(`/v1/resource/versions?resourceId=${resourceId}`)).json();
    return versions.sort((a: any, b: any) => a.versionNumber - b.versionNumber);
  }

  async function openVersion(page: Page, resourceId: number, versionNumber: number) {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${resourceId}"]`).click();
    await expect(page.locator(LIGHTBOX)).toBeVisible();
    await page.keyboard.press('h');
    const panel = page.locator('[data-version-panel]');
    await expect(panel).toBeVisible();
    await panel.getByRole('button', { name: `View version ${versionNumber}`, exact: true }).click();
    await expect(page.locator('[data-version-badge]')).toBeVisible();
  }

  test('a historical GIF version animates, and Save frame saves it with that version while the current one is a PNG', async ({ page, apiClient }) => {
    // Version 1: a 4-frame GIF of its own size (so its pixels hash to nothing else in the suite). Version 2: a PNG.
    const side = 20 + (runId % 7);
    const gif = buildGif(side, side, [0, 1, 2, 3].map((c) => ({ width: side, height: side, pixels: solid(side, side, c), delayCs: 20 + (runId % 50) })), 0);
    const gifPath = path.join(os.tmpdir(), `media-versions-${runId}.gif`);
    fs.writeFileSync(gifPath, gif);
    let resource;
    try {
      resource = await apiClient.createResource({ filePath: gifPath, name: `Versioned GIF ${runId}`, ownerId: ownerGroupId, contentType: 'image/gif', exactBytes: true });
    } finally {
      fs.rmSync(gifPath, { force: true });
    }
    created.push(resource.ID);
    const versions = await addVersion(page.request, resource.ID, 'now.png', 'image/png', fs.readFileSync(uniqueAssetFile(path.join(ASSETS, 'sample-image-37.png'))));
    const historical = versions[0];
    expect(historical.contentType).toBe('image/gif');

    await page.emulateMedia({ reducedMotion: 'reduce' });
    await openVersion(page, resource.ID, historical.versionNumber);
    const canvas = page.locator(`${LIGHTBOX} ${CANVAS}`);
    await expect(canvas).toHaveAttribute('data-anim-frame', /^\d+$/);
    await expect(page.locator(`${LIGHTBOX} [data-media-frame-counter]`)).toHaveText('Frame 1 / 4');

    // Step to frame 3 (blue) and save it.
    await page.evaluate((sel) => (document.querySelector(sel) as HTMLElement).focus(), LIGHTBOX);
    await page.keyboard.press('.');
    await page.keyboard.press('.');
    await expect(canvas).toHaveAttribute('data-anim-frame', '3');
    let body = '';
    await page.route('**/v1/resources/frame', async (route) => {
      body = route.request().postDataBuffer()?.toString('latin1') ?? '';
      await route.continue();
    });
    const response = page.waitForResponse((r) => r.url().includes('/v1/resources/frame'));
    await page.locator(`${LIGHTBOX} [data-capture-frame]`).click();
    const result = await response;
    expect(body).toMatch(new RegExp(`name="versionId"\\r\\n\\r\\n${historical.id}\\r\\n`));
    expect(result.status()).toBe(200);
    const savedId = (await result.json()).id as number;
    created.push(savedId);
    const row = await page.evaluate(async (id) => (await (await fetch(`/v1/resource?id=${id}`)).json()), savedId);
    expect((row.resource ?? row).Name).toBe(`Versioned GIF ${runId} (frame 3)`);
    // The saved frame is the blue one, not anything from the PNG that is current.
    const px = await page.evaluate(async (id) => {
      const bitmap = await createImageBitmap(await (await fetch(`/v1/resource/view?id=${id}`)).blob());
      const c = document.createElement('canvas');
      c.width = bitmap.width;
      c.height = bitmap.height;
      const ctx = c.getContext('2d')!;
      ctx.drawImage(bitmap, 0, 0);
      return Array.from(ctx.getImageData(2, 2, 1, 1).data);
    }, savedId);
    expect(px[2]).toBeGreaterThan(200);
    expect(px[0]).toBeLessThan(60);
  });

  test('Save frame on a historical video version sends that version while the current file is a PNG', async ({ page, apiClient }) => {
    const resource = await apiClient.createResource({ filePath: path.join(ASSETS, 'sample-image-38.png'), name: `Versioned clip ${runId}`, ownerId: ownerGroupId });
    created.push(resource.ID);
    await addVersion(page.request, resource.ID, 'clip.webm', 'video/webm', fs.readFileSync(path.join(ASSETS, 'sample-video-vp9.webm')));
    const versions = await addVersion(page.request, resource.ID, 'now.png', 'image/png', fs.readFileSync(uniqueAssetFile(path.join(ASSETS, 'sample-image-36.png'))));
    const historical = versions.find((v: any) => v.contentType.startsWith('video/'));
    expect(historical).toBeTruthy();
    expect(versions.at(-1).contentType).toBe('image/png');

    await openVersion(page, resource.ID, historical.versionNumber);
    const video = page.locator(`${LIGHTBOX} [data-lightbox-media] video`);
    await expect(video).toBeVisible();
    await page.evaluate(async () => {
      const el = document.querySelector('[data-lightbox-media] video') as HTMLVideoElement;
      el.pause();
      await new Promise<void>((resolve) => {
        if (el.readyState >= 2) return resolve();
        el.addEventListener('loadeddata', () => resolve(), { once: true });
      });
    });
    const capture = page.locator(`${LIGHTBOX} [data-capture-frame]`);
    await expect(capture).toBeEnabled();

    let body = '';
    await page.route('**/v1/resources/frame', async (route) => {
      body = route.request().postDataBuffer()?.toString('latin1') ?? '';
      await route.continue();
    });
    const response = page.waitForResponse((r) => r.url().includes('/v1/resources/frame'));
    await capture.click();
    const result = await response;
    expect(body).toMatch(new RegExp(`name="versionId"\\r\\n\\r\\n${historical.id}\\r\\n`));
    expect(result.status(), await result.text()).toBe(200);
    created.push((await result.json()).id as number);
  });

  test('the "Current Version cannot be displayed" card offers Download and the resource page', async ({ page, apiClient }) => {
    const resource = await apiClient.createResource({ filePath: path.join(ASSETS, 'sample-image-39.png'), name: `Versioned PDF ${runId}`, ownerId: ownerGroupId });
    created.push(resource.ID);
    const versions = await addVersion(page.request, resource.ID, 'document.pdf', 'application/pdf', Buffer.from(`%PDF-1.4\nversion document ${runId}`));
    expect(versions.at(-1).contentType).toBe('application/pdf');

    await page.goto(`/resource?id=${resource.ID}`);
    const image = versions[0];
    await page.locator(`[data-resource-version="${image.id}"]`).getByRole('button', { name: `View version ${image.versionNumber}`, exact: true }).click();
    await expect(page.locator('[data-version-panel]')).toBeVisible();
    await page.getByRole('button', { name: 'Back to current', exact: true }).click();
    const card = page.locator('[data-lightbox-media]');
    await expect(card).toContainText('The Current Version cannot be displayed in this viewer.');
    const download = card.getByRole('link', { name: 'Download' });
    await expect(download).toBeVisible();
    await expect(download).toHaveAttribute('href', new RegExp(`/v1/resource/view\\?id=${resource.ID}`));
    await expect(download).toHaveAttribute('download', /.+/);
    await expect(card.getByRole('link', { name: 'Open resource page' })).toHaveAttribute('href', `/resource?id=${resource.ID}`);
    const [file] = await Promise.all([page.waitForEvent('download'), download.click()]);
    expect(file.suggestedFilename()).toBeTruthy();
  });
});
