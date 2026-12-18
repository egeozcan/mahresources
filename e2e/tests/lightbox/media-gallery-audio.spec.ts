import { test, expect } from '../../fixtures/base.fixture';
import fs from 'fs';
import os from 'os';
import path from 'path';

/**
 * A gallery block lists a note's resources; its thumbnails open the viewer on that list, not the
 * page's own. An audio resource there must open the audio card (docs/plans/2026-12-17-lightbox-media-compat.md,
 * Tests: gallery-block MP3).
 */

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const ASSETS = path.join(__dirname, '../../test-assets');

test.describe('Lightbox: audio from a gallery block', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  let noteId: number;
  let audioId: number;
  let imageId: number;
  let audioName: string;

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Gallery Audio Category ${runId}`, 'gallery audio')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Gallery Audio Owner ${runId}`, categoryId })).ID;
    const mp3 = path.join(os.tmpdir(), `gallery-audio-${runId}.mp3`);
    fs.writeFileSync(mp3, Buffer.concat([fs.readFileSync(path.join(ASSETS, 'sample-audio-nocover.mp3')), Buffer.from(`gallery-${runId}`)]));
    audioName = `Gallery Tune ${runId}`;
    audioId = (await apiClient.createResource({ filePath: mp3, name: audioName, ownerId: ownerGroupId, contentType: 'audio/mpeg', exactBytes: true })).ID;
    imageId = (await apiClient.createResource({ filePath: path.join(ASSETS, 'sample-image-2.png'), name: `Gallery Image ${runId}`, ownerId: ownerGroupId })).ID;
    noteId = (await apiClient.createNote({ name: `Gallery Audio Note ${runId}`, ownerId: ownerGroupId })).ID;
    await apiClient.createBlock(noteId, 'gallery', 'a', { resourceIds: [imageId, audioId] });
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of [audioId, imageId]) if (id) await apiClient.deleteResource(id).catch(() => {});
    if (noteId) await apiClient.deleteNote(noteId).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  test('clicking the MP3 thumbnail opens the audio card, and the image is one page up away', async ({ page }) => {
    await page.goto(`/note?id=${noteId}`);
    await page.locator(`a[href^="/v1/resource/view?id=${audioId}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox).toBeVisible();
    await expect(lightbox.locator('[data-audio-card]')).toBeVisible();
    await expect(lightbox.locator('audio')).toHaveAttribute('aria-label', `Audio: ${audioName}`);
    await expect(lightbox.locator('[data-lightbox-media] [role="status"][aria-busy]')).toHaveAttribute('aria-busy', 'false');
    await page.keyboard.press('PageUp');
    await expect(lightbox.locator('[data-audio-card]')).toBeHidden();
    await expect(lightbox.locator('[data-lightbox-media] img')).toBeVisible();
  });
});
