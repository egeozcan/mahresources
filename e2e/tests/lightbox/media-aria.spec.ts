import { test, expect } from '../../fixtures/base.fixture';
import { hasFfmpeg } from '../../helpers/mediaTools';
import type { Page } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const ASSETS = path.join(__dirname, '../../test-assets');

function distinct(file: string, tag: string): string {
  const out = path.join(os.tmpdir(), `media-aria-${tag}${path.extname(file)}`);
  fs.writeFileSync(out, Buffer.concat([fs.readFileSync(path.join(ASSETS, file)), Buffer.from(tag)]));
  return out;
}


// A GIF with a comment block before its trailer: the same animation, but bytes of its own. Every spec in a
// worker shares one server and the server hands back the existing row for bytes it already holds, so
// a fixture other specs upload too would not belong to this spec's group.
function distinctGif(file: string, tag: string): string {
  const bytes = fs.readFileSync(file);
  if (bytes[bytes.length - 1] !== 0x3b) throw new Error(`${file} does not end with the GIF trailer`);
  const out = path.join(os.tmpdir(), `media-aria-${tag}.gif`);
  fs.writeFileSync(out, Buffer.concat([bytes.subarray(0, -1), Buffer.from([0x21, 0xfe, tag.length]), Buffer.from(tag), Buffer.from([0x00, 0x3b])]));
  return out;
}

test.describe('Lightbox: accessibility tree of the media states', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  const ids: Record<string, number> = {};

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Aria Category ${runId}`, 'media aria')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Aria Owner ${runId}`, categoryId })).ID;
    const make = async (key: string, filePath: string, extra: Record<string, unknown> = {}) => {
      ids[key] = (await apiClient.createResource({ filePath, name: `${key} ${runId}`, ownerId: ownerGroupId, exactBytes: true, ...extra })).ID;
    };
    await make('gif', distinctGif(path.join(ASSETS, 'anim', 'g.gif'), `g-${runId}`), { contentType: 'image/gif' });
    await make('video', distinct('step-25fps.webm', `video-${runId}`));
    await make('audio', distinct('sample-audio-nocover.mp3', `audio-${runId}`));
    await make('cover', distinct('sample-audio-cover.mp3', `cover-${runId}`));
    await make('avi', distinct('sample-video-mpeg4-mp3.avi', `avi-${runId}`));
    await make('tiff', distinct('sample-tiff-3000x2000.tiff', `tiff-${runId}`));
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of Object.values(ids)) await apiClient.deleteResource(id).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  async function open(page: Page, key: string) {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${ids[key]}"]`).click();
    await expect(page.locator(LIGHTBOX)).toBeVisible();
  }

  const group = (page: Page, label: string) => page.locator(`${LIGHTBOX} [role="group"][aria-label="${label}"]`);
  const focusViewer = (page: Page) => page.evaluate((sel) => (document.querySelector(sel) as HTMLElement).focus(), LIGHTBOX);

  test('the animation controls: group, buttons, counter and the shortcuts they name', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await open(page, 'gif');
    await expect(page.locator(`${LIGHTBOX} [data-anim-canvas]`)).toHaveAttribute('data-anim-frame', /^\d+$/);
    await expect(group(page, 'Animation controls')).toMatchAriaSnapshot(`
      - group "Animation controls":
        - /children: equal
        - button "Play animation"
        - button "Previous frame"
        - button "Next frame"
        - status: Frame 1 / 4
    `);
    await expect(page.locator(`${LIGHTBOX} [data-media-playpause]`)).toHaveAttribute('aria-keyshortcuts', 'P');
    await expect(page.locator(`${LIGHTBOX} [data-media-prev-frame]`)).toHaveAttribute('aria-keyshortcuts', ',');
    await expect(page.locator(`${LIGHTBOX} [data-media-next-frame]`)).toHaveAttribute('aria-keyshortcuts', '.');
    await expect(page.locator(`${LIGHTBOX} [data-capture-frame]`)).toHaveAttribute('aria-keyshortcuts', 'S');
    await expect(page.locator(`${LIGHTBOX} [data-media-frame-counter]`)).toHaveAttribute('aria-live', 'off');

    // Playing, the same button says what it will do now.
    await focusViewer(page);
    await page.keyboard.press('p');
    await expect(group(page, 'Animation controls')).toMatchAriaSnapshot(`
      - group "Animation controls":
        - button "Pause animation"
    `);
  });

  test('the play button follows the item on screen: a playing video, then a decoder animation that opens paused', async ({ page }) => {
    await open(page, 'video');
    const playPause = page.locator(`${LIGHTBOX} [data-media-playpause]`);
    await focusViewer(page);
    await page.keyboard.press('p');
    await expect(playPause).toHaveAttribute('aria-label', 'Pause video');

    await page.emulateMedia({ reducedMotion: 'reduce' });
    for (let i = 0; i < 8 && (await group(page, 'Animation controls').count()) === 0; i++) {
      await page.keyboard.press('ArrowRight');
      await page.waitForTimeout(150);
    }
    await expect(page.locator(`${LIGHTBOX} [data-anim-canvas]`)).toHaveAttribute('data-anim-frame', /^\d+$/);
    await expect(playPause).toHaveAttribute('aria-label', 'Play animation');
    await expect(playPause).toHaveAttribute('title', 'Play (P)');
  });

  test('an animation exposes exactly one image: the img with its alt, never the canvas', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await open(page, 'gif');
    await expect(page.locator(`${LIGHTBOX} [data-anim-canvas]`)).toHaveAttribute('data-anim-frame', /^\d+$/);
    await expect(page.locator(`${LIGHTBOX} [data-lightbox-media]`)).toMatchAriaSnapshot(`
      - img /gif \\d+/
    `);
    await expect(page.locator(`${LIGHTBOX} [data-anim-canvas]`)).toHaveAttribute('aria-hidden', 'true');
    await expect(page.locator(`${LIGHTBOX} [data-lightbox-media]`).getByRole('img', { name: /^gif \d+$/ })).toHaveCount(1);
  });

  test('the video controls and the speed menu', async ({ page }) => {
    await open(page, 'video');
    await expect(page.locator(`${LIGHTBOX} [data-lightbox-media] video`)).toBeVisible();
    await expect(group(page, 'Video controls')).toMatchAriaSnapshot(`
      - group "Video controls":
        - /children: equal
        - button "Play video"
        - button "Previous frame"
        - button "Next frame"
        - button "Playback speed, 1x": 1x
    `);
    await expect(page.locator(`${LIGHTBOX} [data-media-playpause]`)).toHaveAttribute('aria-keyshortcuts', 'P');
    const speed = page.locator(`${LIGHTBOX} [data-media-speed]`);
    await expect(speed).toHaveAttribute('aria-haspopup', 'menu');
    await expect(speed).toHaveAttribute('aria-expanded', 'false');
    await expect(page.locator(`${LIGHTBOX} [data-speed-menu]`)).toBeHidden();

    await speed.click();
    await expect(page.locator(`${LIGHTBOX} [data-speed-wrap]`)).toMatchAriaSnapshot(`
      - button "Playback speed, 1x" [expanded]: 1x
      - menu "Playback speed":
        - /children: equal
        - menuitemradio "0.25x"
        - menuitemradio "0.5x"
        - menuitemradio "0.75x"
        - menuitemradio "1x" [checked]
        - menuitemradio "1.25x"
        - menuitemradio "1.5x"
        - menuitemradio "2x"
    `);
    // The menu is the button's popup.
    await expect(speed).toHaveAttribute('aria-controls', 'lightbox-speed-menu');
    await expect(page.locator('#lightbox-speed-menu')).toHaveAttribute('role', 'menu');

    // Picking a speed moves the check and renames the button.
    await page.locator(`${LIGHTBOX} [role="menuitemradio"]`, { hasText: '1.5x' }).click();
    await expect(page.locator(`${LIGHTBOX} [data-speed-wrap]`)).toMatchAriaSnapshot(`
      - button "Playback speed, 1.5x": 1.5x
    `);
    await expect(speed).toHaveAttribute('aria-expanded', 'false');
  });

  test('the audio card: placeholder, title, owner, hint, and a labelled player', async ({ page }) => {
    await open(page, 'audio');
    const card = page.locator(`${LIGHTBOX} [data-audio-card]`);
    await expect(card).toBeVisible();
    await expect(card.locator('[data-audio-placeholder]')).toHaveAttribute('aria-hidden', 'true');
    await expect(card).toMatchAriaSnapshot(`
      - paragraph: /audio \\d+/
      - paragraph: /Aria Owner \\d+/
      - paragraph: P play/pause · Space next item
    `);
    // The native player is not part of the tree Playwright prints; its name is what a reader hears.
    await expect(card.locator('audio')).toHaveAttribute('aria-label', /^Audio: audio \d+$/);
    await expect(card.locator('audio')).toHaveAttribute('controls', '');
    await expect(group(page, 'Audio controls')).toMatchAriaSnapshot(`
      - group "Audio controls":
        - /children: equal
        - button "Play audio"
        - button "Playback speed, 1x": 1x
    `);
  });

  test('the audio card with cover art names the picture after the track', async ({ page }) => {
    test.skip(!hasFfmpeg(), 'the server extracts cover art with ffmpeg');
    await open(page, 'cover');
    const card = page.locator(`${LIGHTBOX} [data-audio-card]`);
    await expect(card.locator('[data-audio-cover]')).toBeVisible();
    await expect(card).toMatchAriaSnapshot(`
      - img /Cover art for cover \\d+/
      - paragraph: /cover \\d+/
      - paragraph: /Aria Owner \\d+/
      - paragraph: P play/pause · Space next item
    `);
  });

  test('the card for media the browser cannot play: heading, reason, Download and the resource page', async ({ page }) => {
    await open(page, 'avi');
    const card = page.locator(`${LIGHTBOX} [data-fallback-card]`);
    await expect(card).toBeVisible();
    await expect(card).toMatchAriaSnapshot(`
      - heading "Can't play this file here" [level=2]
      - paragraph: This browser can't play AVI (video/x-msvideo) files.
      - link "Download"
      - link "Open resource page"
    `);
    // The poster is decoration: an empty alt keeps it out of the tree.
    await expect(card.locator('[data-fallback-poster]')).toHaveAttribute('alt', '');
    await expect(card.getByRole('link', { name: 'Download' })).toHaveAttribute('href', /^\/v1\/resource\/view\?id=\d+/);
    await expect(card.getByRole('link', { name: 'Open resource page' })).toHaveAttribute('href', `/resource?id=${ids.avi}`);
    // No control group for something that cannot play.
    await expect(page.locator(`${LIGHTBOX} [role="group"][aria-label$=" controls"]`)).toBeHidden();
  });

  test('the converted-preview pill follows the image in the tree, and the zoom button repeats it', async ({ page, browserName }) => {
    test.skip(browserName === 'webkit', 'WebKit decodes TIFF itself, so there is no converted preview (media-native-decode.spec.ts)');
    await open(page, 'tiff');
    await expect(page.locator(`${LIGHTBOX} [data-converted-pill]`)).toBeVisible();
    await expect(page.locator(`${LIGHTBOX} [data-lightbox-media]`)).toMatchAriaSnapshot(`
      - img /tiff \\d+/
      - text: Converted preview
    `);
    await expect(page.locator(`${LIGHTBOX} [aria-controls="zoom-preset-popover"]`)).toHaveAttribute(
      'aria-label',
      /^Zoom level \d+%, choose zoom level\. Converted preview, original 3000 by 2000$/,
    );
  });
});
