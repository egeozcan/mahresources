import { test, expect } from '../../fixtures/base.fixture';
import { expectComponentNoViolations } from '../../helpers/accessibility/axe-helper';
import { hasFfmpeg } from '../../helpers/mediaTools';
import type { Page } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const ASSETS = path.join(__dirname, '../../test-assets');

// The server dedups uploads by content hash and every spec in a worker shares one server, so
// each run needs bytes of its own. RIFF, Matroska and MIDI parsers ignore trailing bytes.
function distinct(file: string, tag: string): string {
  const out = path.join(os.tmpdir(), `lightbox-unplayable-${tag}${path.extname(file)}`);
  fs.writeFileSync(out, Buffer.concat([fs.readFileSync(path.join(ASSETS, file)), Buffer.from(tag)]));
  return out;
}

/**
 * Video and audio the browser cannot play: AVI and MIDI end on a card with a poster, Download and
 * the resource page; a Matroska file whose picture the browser cannot decode keeps its sound in an
 * audio-card layout; a sound-only file labelled video is a plain audio card.
 */
test.describe.serial('Lightbox: video and audio the browser cannot play', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  const ids: Record<string, number> = {};
  const names = {
    avi: `Mpeg4 Avi ${runId}`,
    midi: `Tune Midi ${runId}`,
    mkv: `Opus Mkv ${runId}`,
    soundOnly: `Sound Only Webm ${runId}`,
    doomed: `Doomed Avi ${runId}`,
  };

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Unplayable Category ${runId}`, 'unplayable')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Unplayable Owner ${runId}`, categoryId })).ID;
    const upload = async (key: keyof typeof names, file: string) => {
      ids[key] = (await apiClient.createResource({
        filePath: distinct(file, `${key}-${runId}`),
        name: names[key],
        ownerId: ownerGroupId,
        exactBytes: true,
      })).ID;
    };
    await upload('doomed', 'sample-video-mpeg4-mp3.avi');
    await upload('soundOnly', 'sample-audio-only.webm');
    await upload('mkv', 'sample-video-mpeg4-opus.mkv');
    await upload('midi', 'sample-music.mid');
    await upload('avi', 'sample-video-mpeg4-mp3.avi');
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

  test('an AVI ends on the fallback card with a poster, Download and the resource page', async ({ page }) => {
    const lightbox = await openItem(page, 'avi');
    const card = lightbox.locator('[data-fallback-card]');
    await expect(card).toBeVisible();
    await expect(card.getByRole('heading', { name: "Can't play this file here" })).toBeVisible();
    await expect(card).toContainText("This browser can't play AVI (video/x-msvideo) files.");
    await expect(card.getByRole('link', { name: 'Download' })).toHaveAttribute('href', new RegExp(`/v1/resource/view\\?id=${ids.avi}`));
    await expect(card.getByRole('link', { name: 'Download' })).toHaveAttribute('download', names.avi);
    await expect(card.getByRole('link', { name: 'Open resource page' })).toHaveAttribute('href', `/resource?id=${ids.avi}`);
    await expect(card.locator('img[data-fallback-poster]')).toHaveAttribute('src', new RegExp(`/v1/resource/preview\\?id=${ids.avi}`));
    await expect(lightbox.locator('video')).toHaveCount(0);
    // Nothing to play or capture: the toolbar offers neither.
    await expect(lightbox.locator('[data-media-playpause]')).toBeHidden();
    await expect(lightbox.locator('[data-capture-frame]')).toBeHidden();
    await expect(lightbox.locator('[data-lightbox-media] [role="status"][aria-busy]')).toHaveAttribute('aria-busy', 'false');
    await expect.poll(() => live(page)).toContain("Can't play");
    await expect(card).not.toHaveAttribute('role', 'status');
  });

  test('the poster of an unplayable video is the server frame', async ({ page }) => {
    test.skip(!hasFfmpeg(), 'the poster frame needs ffmpeg on PATH');
    const lightbox = await openItem(page, 'avi');
    const poster = lightbox.locator('img[data-fallback-poster]');
    await expect.poll(() => poster.evaluate((i: HTMLImageElement) => i.naturalWidth)).toBeGreaterThan(0);
  });

  test('panels and navigation keep working on the card', async ({ page }) => {
    const lightbox = await openItem(page, 'avi');
    await expect(lightbox.locator('[data-fallback-card]')).toBeVisible();
    await lightbox.focus();
    await page.keyboard.press('e');
    await expect(lightbox.locator('[data-edit-panel]')).toBeVisible();
    // F2 toggles the panel from anywhere, including the name field the open panel focuses.
    await page.keyboard.press('F2');
    await expect(lightbox.locator('[data-edit-panel]')).toBeHidden();
    await expect(lightbox.locator('[data-fallback-card]')).toBeVisible();
    await lightbox.focus();
    const before = await lightbox.getAttribute('aria-label');
    await page.keyboard.press('ArrowRight');
    await expect.poll(() => lightbox.getAttribute('aria-label')).not.toBe(before);
  });

  test('reopening the same unplayable item shows the card with no spinner', async ({ page }) => {
    const lightbox = await openItem(page, 'avi');
    await expect(lightbox.locator('[data-fallback-card]')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden();
    await page.locator(`[data-lightbox-item][data-resource-id="${ids.avi}"]`).click();
    await expect(lightbox.locator('[data-fallback-card]')).toBeVisible();
    await expect(lightbox.locator('[data-lightbox-media] [role="status"][aria-busy]')).toHaveAttribute('aria-busy', 'false');
  });

  test('MIDI is audio the browser cannot play: the same card', async ({ page }) => {
    const lightbox = await openItem(page, 'midi');
    const card = lightbox.locator('[data-fallback-card]');
    await expect(card).toBeVisible();
    await expect(card).toContainText("This browser can't play MIDI (audio/midi) files.");
    await expect(card.getByRole('link', { name: 'Download' })).toBeVisible();
    await expect(lightbox.locator('audio')).toHaveCount(0);
  });

  test('an MKV whose picture cannot be decoded keeps its sound in an audio-card layout', async ({ page }) => {
    const lightbox = await openItem(page, 'mkv');
    const card = lightbox.locator('[data-novideo]');
    await expect(card).toBeVisible();
    await expect(card).toContainText(names.mkv);
    const video = card.locator('video');
    await expect(video).toBeVisible();
    await expect(video).toHaveAttribute('controls', '');
    expect((await video.boundingBox())?.height).toBeLessThanOrEqual(60);
    await expect(lightbox.locator('[data-fallback-card]')).toHaveCount(0);

    // The note says what happened. ffmpeg decodes the picture, so the server poster exists.
    const note = card.locator('[data-novideo-note]');
    if (hasFfmpeg()) {
      await expect(note).toHaveText("This browser can't show the picture of this MKV file. The sound still plays.");
      await expect(card.locator('img[data-novideo-cover]')).toBeVisible();
    } else {
      await expect(note).toHaveText("If this file has a picture, this browser can't show it. The sound plays.");
    }
    await expect.poll(() => live(page)).toContain('sound');
    await expect(card.getByRole('link', { name: 'Download' })).toBeVisible();
    await expect(card.getByRole('link', { name: 'Open resource page' })).toBeVisible();

    // P still plays the sound through the same <video> element.
    await lightbox.focus();
    await page.keyboard.press('p');
    await expect.poll(() => page.evaluate(() => (document.querySelector('[data-lightbox-media] video') as HTMLVideoElement).currentTime)).toBeGreaterThan(0);
    await expectComponentNoViolations(page, '[data-novideo]');
  });

  test('a sound-only file labelled video is a plain audio card with no warning', async ({ page }) => {
    const lightbox = await openItem(page, 'soundOnly');
    const card = lightbox.locator('[data-novideo], [data-audio-card]').first();
    await expect(card).toBeVisible();
    // Wait out the poster lookup: its answer is "no picture", which adds nothing.
    await page.waitForTimeout(1500);
    await expect(lightbox.locator('[data-novideo-note]')).toHaveCount(0);
    await expect(lightbox.locator('[data-fallback-card]')).toHaveCount(0);
  });

  test('a deleted AVI shows the deleted overlay, not the card', async ({ page, apiClient }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');
    const doomedId = ids.doomed;
    await apiClient.deleteResource(doomedId);
    delete ids.doomed;
    await page.locator(`[data-lightbox-item][data-resource-id="${doomedId}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox.locator('[data-media-error]')).toBeVisible();
    await expect(lightbox.locator('[data-fallback-card]')).toHaveCount(0);
  });

  test('a network failure on a video shows the deleted overlay, never a card', async ({ page }) => {
    await page.route(`**/v1/resource/view?id=${ids.avi}*`, (route) => route.abort());
    const lightbox = await openItem(page, 'avi');
    await expect(lightbox.locator('[data-media-error]')).toBeVisible();
    await expect(lightbox.locator('[data-fallback-card]')).toHaveCount(0);
  });

  test('the unplayable card passes axe', async ({ page }) => {
    const lightbox = await openItem(page, 'avi');
    await expect(lightbox.locator('[data-fallback-card]')).toBeVisible();
    await expectComponentNoViolations(page, '[data-fallback-card]');
  });
});
