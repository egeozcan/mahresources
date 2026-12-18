import { test, expect } from '../../fixtures/base.fixture';
import { expectComponentNoViolations } from '../../helpers/accessibility/axe-helper';
import { hasFfmpeg } from '../../helpers/mediaTools';
import { keepUiSettingsLocal } from '../../helpers/localUiSettings';
import type { Page } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const ASSETS = path.join(__dirname, '../../test-assets');

// Audio is uploaded byte-exact (a trailing marker would still play), but every worker shares one
// server, so each run needs bytes of its own or the global hash dedup returns another spec's row.
function distinct(file: string, tag: string): string {
  const out = path.join(os.tmpdir(), `lightbox-audio-${tag}${path.extname(file)}`);
  fs.writeFileSync(out, Buffer.concat([fs.readFileSync(path.join(ASSETS, file)), Buffer.from(tag)]));
  return out;
}

/**
 * Music in the lightbox: an audio card with the embedded cover art (or a placeholder), the
 * native player, the panels, keyboard rules and the Play/Pause toolbar button.
 */
test.describe.serial('Lightbox: audio', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  let coverId: number;
  let oggId: number;
  let imageId: number;
  const names = {
    cover: `Cover Tune ${runId}`,
    ogg: `Plain Ogg ${runId}`,
  };

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Audio Category ${runId}`, 'audio card')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Audio Owner ${runId}`, categoryId })).ID;
    // Created image, ogg, mp3, so the list (newest first) reads mp3, ogg, image.
    imageId = (await apiClient.createResource({
      filePath: path.join(ASSETS, 'sample-image-2.png'),
      name: `Audio Neighbour ${runId}`,
      ownerId: ownerGroupId,
    })).ID;
    oggId = (await apiClient.createResource({
      filePath: distinct('sample-audio-nocover.ogg', `ogg-${runId}`),
      name: names.ogg,
      ownerId: ownerGroupId,
      exactBytes: true,
    })).ID;
    coverId = (await apiClient.createResource({
      filePath: distinct('sample-audio-cover.mp3', `mp3-${runId}`),
      name: names.cover,
      ownerId: ownerGroupId,
      exactBytes: true,
    })).ID;
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of [coverId, oggId, imageId]) {
      if (id) await apiClient.deleteResource(id).catch(() => {});
    }
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  async function openAudio(page: Page, id: number) {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${id}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox).toBeVisible();
    await expect(lightbox.locator('[data-audio-card]')).toBeVisible();
    // Let the viewer's own open-time focus land first, or it can move focus onto a button
    // after a test's lightbox.focus(), and Space then activates that button.
    await expect.poll(() => page.evaluate(() => !!document.activeElement?.closest('[role="dialog"]'))).toBe(true);
    return lightbox;
  }

  const audioState = (page: Page) =>
    page.evaluate(() => {
      const a = document.querySelector('[data-lightbox-media] audio') as HTMLAudioElement;
      return { paused: a.paused, currentTime: a.currentTime, readyState: a.readyState };
    });

  test('opens the audio card from a list, paused, with a labelled native player', async ({ page }) => {
    const lightbox = await openAudio(page, coverId);
    const audio = lightbox.locator('audio');
    await expect(audio).toBeVisible();
    await expect(audio).toHaveAttribute('controls', '');
    await expect(audio).toHaveAttribute('preload', 'metadata');
    await expect(audio).toHaveAttribute('aria-label', `Audio: ${names.cover}`);
    await expect(lightbox.locator('video')).toHaveCount(0);
    await expect(lightbox.locator('[data-audio-card]')).toContainText(names.cover);
    await expect(lightbox.locator('[data-audio-card]')).toContainText('P play/pause');
    await expect(lightbox.locator('[data-audio-card]')).toContainText('Space next item');

    // Nothing plays by itself.
    await page.waitForTimeout(1000);
    expect((await audioState(page)).paused).toBe(true);
  });

  test('the keyboard hint is hidden while single-key shortcuts are turned off', async ({ page }) => {
    // Every worker shares one account: keep the toggle on this page.
    await keepUiSettingsLocal(page);
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    const toggle = page.getByRole('button', { name: 'Settings' });
    const box = page.locator('input[name="lightboxSingleKeys"]');
    await expect(async () => {
      if (!(await box.isVisible())) await toggle.click();
      await expect(box).toBeVisible({ timeout: 500 });
      await box.setChecked(false, { timeout: 1000 });
    }).toPass();
    await expect(async () => {
      if (await box.isVisible()) await toggle.click();
      await expect(box).toBeHidden({ timeout: 1000 });
    }).toPass();
    await page.locator(`[data-lightbox-item][data-resource-id="${coverId}"]`).click();
    const card = page.locator(LIGHTBOX).locator('[data-audio-card]');
    await expect(card).toBeVisible();
    await expect(card).toContainText(names.cover);
    await expect(card.getByText('P play/pause')).toBeHidden();
  });

  test('the spinner clears on loadedmetadata', async ({ page }) => {
    const lightbox = await openAudio(page, coverId);
    await expect(lightbox.locator('[data-lightbox-media] [role="status"][aria-busy]')).toHaveAttribute('aria-busy', 'false');
    await expect.poll(async () => (await audioState(page)).readyState).toBeGreaterThanOrEqual(1);
  });

  test('shows the embedded cover art', async ({ page }) => {
    test.skip(!hasFfmpeg(), 'cover extraction needs ffmpeg on PATH');
    const lightbox = await openAudio(page, coverId);
    const cover = lightbox.locator('img[data-audio-cover]');
    await expect(cover).toBeVisible();
    await expect(cover).toHaveAttribute('alt', `Cover art for ${names.cover}`);
    await expect(cover).toHaveAttribute('src', /fallback=none/);
    await expect.poll(() => cover.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
    await expect(lightbox.locator('[data-audio-placeholder]')).toHaveCount(0);
  });

  test('a transient cover failure shows the placeholder, then the cover returns after the cool-down', async ({ page }) => {
    test.skip(!hasFfmpeg(), 'cover extraction needs ffmpeg on PATH');
    // The <img> request and the retry fetch both fail once; later requests reach the server.
    let failures = 0;
    await page.route(new RegExp(`/v1/resource/preview\\?id=${coverId}&.*fallback=none`), async (route) => {
      if (failures < 2) {
        failures++;
        await route.fulfill({ status: 503, contentType: 'application/json', body: '{"reason":"unavailable"}' });
      } else {
        await route.continue();
      }
    });
    await page.clock.install();
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${coverId}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox.locator('[data-audio-card]')).toBeVisible();
    await expect(lightbox.locator('[data-audio-placeholder]')).toBeVisible();
    await expect(lightbox.locator('img[data-audio-cover]')).toHaveCount(0);
    // Nothing else changes on the page: the cool-down alone must bring the cover back.
    await page.clock.fastForward(31_000);
    const cover = lightbox.locator('img[data-audio-cover]');
    await expect(cover).toBeVisible();
    await expect.poll(() => cover.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
    await expect(lightbox.locator('[data-audio-placeholder]')).toHaveCount(0);
  });

  test('a cover that is available again on the retry fetch replaces the placeholder at once', async ({ page }) => {
    test.skip(!hasFfmpeg(), 'cover extraction needs ffmpeg on PATH');
    let failures = 0;
    await page.route(new RegExp(`/v1/resource/preview\\?id=${coverId}&.*fallback=none`), async (route) => {
      if (failures < 1) {
        failures++;
        await route.fulfill({ status: 503, contentType: 'application/json', body: '{"reason":"unavailable"}' });
      } else {
        await route.continue();
      }
    });
    const lightbox = await openAudio(page, coverId);
    const cover = lightbox.locator('img[data-audio-cover]');
    await expect(cover).toBeVisible();
    await expect.poll(() => cover.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
    await expect(lightbox.locator('[data-audio-placeholder]')).toHaveCount(0);
  });

  test('a file without art shows the music-note placeholder', async ({ page }) => {
    const lightbox = await openAudio(page, oggId);
    await expect(lightbox.locator('audio')).toHaveAttribute('aria-label', `Audio: ${names.ogg}`);
    const placeholder = lightbox.locator('[data-audio-placeholder]');
    await expect(placeholder).toBeVisible();
    await expect(placeholder).toHaveAttribute('aria-hidden', 'true');
    await expect(lightbox.locator('img[data-audio-cover]')).toHaveCount(0);
    await expect(lightbox.locator('[data-lightbox-media] [role="status"][aria-busy]')).toHaveAttribute('aria-busy', 'false');
  });

  test('Space with the player focused does not navigate; Page Down does', async ({ page }) => {
    const lightbox = await openAudio(page, coverId);
    const name = () => lightbox.getAttribute('aria-label');
    const before = await name();
    await lightbox.locator('audio').focus();
    await page.keyboard.press('Space');
    await page.keyboard.press('ArrowRight');
    await page.waitForTimeout(300);
    expect(await name()).toBe(before);

    await page.keyboard.press('PageDown');
    await expect.poll(name).not.toBe(before);
  });

  test('Space elsewhere in the viewer still goes to the next item', async ({ page }) => {
    const lightbox = await openAudio(page, coverId);
    const before = await lightbox.getAttribute('aria-label');
    await lightbox.focus();
    await page.keyboard.press('Space');
    await expect.poll(() => lightbox.getAttribute('aria-label')).not.toBe(before);
  });

  test('P toggles playback, and the toolbar button says so', async ({ page }) => {
    const lightbox = await openAudio(page, coverId);
    const button = lightbox.locator('[data-media-playpause]');
    await expect(button).toBeVisible();
    await expect(button).toHaveAttribute('aria-keyshortcuts', 'P');
    await expect(button).toHaveAttribute('title', 'Play (P)');
    await expect(button).toHaveAttribute('aria-label', 'Play audio');

    await lightbox.focus();
    await page.keyboard.press('p');
    await expect.poll(async () => (await audioState(page)).paused).toBe(false);
    await expect(button).toHaveAttribute('title', 'Pause (P)');
    await expect(button).toHaveAttribute('aria-label', 'Pause audio');
    await expect(page.locator('[role="status"][aria-live="polite"]', { hasText: 'Playing' })).toHaveCount(1);

    await page.keyboard.press('P');
    await expect.poll(async () => (await audioState(page)).paused).toBe(true);
    await expect(button).toHaveAttribute('title', 'Play (P)');
    await expect(page.locator('[role="status"][aria-live="polite"]', { hasText: 'Paused' })).toHaveCount(1);

    // The button does the same without the keyboard shortcut.
    await button.click();
    await expect.poll(async () => (await audioState(page)).paused).toBe(false);
    await button.click();
    await expect.poll(async () => (await audioState(page)).paused).toBe(true);
  });

  test('P acts on the focused native player too', async ({ page }) => {
    const lightbox = await openAudio(page, coverId);
    await lightbox.locator('audio').focus();
    await page.keyboard.press('p');
    await expect.poll(async () => (await audioState(page)).paused).toBe(false);
    await page.keyboard.press('p');
    await expect.poll(async () => (await audioState(page)).paused).toBe(true);
  });

  test('the edit, quick-tag and version panels open on an audio item', async ({ page }) => {
    const lightbox = await openAudio(page, coverId);
    await lightbox.focus();
    await page.keyboard.press('e');
    await expect(lightbox.locator('[data-edit-panel]')).toBeVisible();
    // The opened panel takes focus a moment later, and E is (by design) inert inside it, so
    // close it with F2, which toggles the panel from anywhere.
    await page.keyboard.press('F2');
    await expect(lightbox.locator('[data-edit-panel]')).toBeHidden();
    await expect(lightbox).toBeVisible();

    await lightbox.focus();
    await page.keyboard.press('t');
    await expect(lightbox.locator('[data-quick-tag-panel]')).toBeVisible();
    await lightbox.focus();
    await page.keyboard.press('t');
    await expect(lightbox.locator('[data-quick-tag-panel]')).toBeHidden();
    await expect(lightbox).toBeVisible();

    await lightbox.getByRole('button', { name: 'Versions' }).click();
    const versions = lightbox.locator('#lightbox-version-panel');
    await expect(versions.getByRole('group', { name: 'Resource versions' })).toBeVisible();
    // The audio version is labelled "Audio", not its raw content type.
    await expect(versions.getByRole('button', { name: /View version 1/ })).toContainText('Audio');
  });

  test('arrows move between an image and audio, and playback stops with the item', async ({ page }) => {
    const lightbox = await openAudio(page, oggId);
    await lightbox.locator('[data-media-playpause]').click();
    await expect.poll(async () => (await audioState(page)).paused).toBe(false);
    await lightbox.focus();
    await page.keyboard.press('ArrowRight'); // the older image, so the audio element unmounts
    await expect(lightbox.locator('audio')).toHaveCount(0);
    await expect(lightbox.locator('[data-media-playpause]')).toBeHidden();
    await page.keyboard.press('ArrowLeft');
    await expect(lightbox.locator('[data-audio-card]')).toBeVisible();
    expect((await audioState(page)).paused).toBe(true);
  });

  test('reopening restores the position without playing', async ({ page }) => {
    const lightbox = await openAudio(page, coverId);
    await expect.poll(async () => (await audioState(page)).readyState).toBeGreaterThanOrEqual(1);
    await page.evaluate(async () => {
      const a = document.querySelector('[data-lightbox-media] audio') as HTMLAudioElement;
      await new Promise<void>((resolve) => {
        a.addEventListener('seeked', () => resolve(), { once: true });
        a.currentTime = 1.5;
      });
    });
    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden();

    await page.locator(`[data-lightbox-item][data-resource-id="${coverId}"]`).click();
    await expect(lightbox.locator('audio')).toBeVisible();
    await expect.poll(async () => (await audioState(page)).currentTime).toBeGreaterThan(1.4);
    expect((await audioState(page)).paused).toBe(true);
  });

  test('the resource page preview opens the audio card', async ({ page }) => {
    await page.goto(`/resource?id=${coverId}`);
    await page.getByTestId('resource-main-preview').click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox.locator('[data-audio-card]')).toBeVisible();
    await expect(lightbox.locator('audio')).toHaveAttribute('aria-label', `Audio: ${names.cover}`);
  });

  test('the audio card passes axe, with cover art and with the placeholder', async ({ page }) => {
    let lightbox = await openAudio(page, oggId);
    await expect(lightbox.locator('[data-audio-placeholder]')).toBeVisible();
    await expectComponentNoViolations(page, '[data-audio-card]');
    if (hasFfmpeg()) {
      lightbox = await openAudio(page, coverId);
      await expect(lightbox.locator('img[data-audio-cover]')).toBeVisible();
      await expectComponentNoViolations(page, '[data-audio-card]');
    }
  });
});
