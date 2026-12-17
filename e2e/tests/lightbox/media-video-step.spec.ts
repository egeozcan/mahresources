import { test, expect } from '../../fixtures/base.fixture';
import { expectComponentNoViolations } from '../../helpers/accessibility/axe-helper';
import type { Page } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';

/**
 * Video frame stepping and playback speed in the lightbox
 * (docs/plans/2026-12-17-lightbox-media-compat.md, section E).
 *
 * The clips are 160x90 and frame-numbered: the grey level of frame N is 3 x N (scripts/gen-step-fixtures.sh),
 * so the frame on screen can be read back from one pixel. Chromium and WebKit identify a frame by its
 * requestVideoFrameCallback mediaTime, so every press must advance exactly one frame there. Firefox reports
 * the seek target instead and steps by picture, so the same presses are asserted as strictly increasing,
 * distinct frames (every frame of these clips differs from its neighbours).
 *
 * Runs in the default Chromium project and, with PW_MEDIA_ENGINES=1, in Firefox and WebKit.
 */

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const VIDEO = `${LIGHTBOX} [data-lightbox-media] video`;
const ASSETS = path.join(__dirname, '../../test-assets');
const FPS: Record<string, number> = { v24: 24, v25: 25, v60: 60 };

function distinct(file: string, tag: string): string {
  const out = path.join(os.tmpdir(), `video-step-${tag}${path.extname(file)}`);
  fs.writeFileSync(out, Buffer.concat([fs.readFileSync(path.join(ASSETS, file)), Buffer.from(tag)]));
  return out;
}

test.describe.serial('Lightbox: video frame stepping and speed', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  const ids: Record<string, number> = {};

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Video Step Category ${runId}`, 'video stepping')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Video Step Owner ${runId}`, categoryId })).ID;
    const make = async (key: string, filePath: string, extra: Record<string, unknown> = {}) => {
      ids[key] = (await apiClient.createResource({ filePath, name: `${key} ${runId}`, ownerId: ownerGroupId, ...extra })).ID;
    };
    await make('v24', path.join(ASSETS, 'step-24fps.webm'));
    await make('v25', path.join(ASSETS, 'step-25fps.webm'));
    await make('v60', path.join(ASSETS, 'step-60fps.webm'));
    await make('h264', path.join(ASSETS, 'step-30fps-bframes.mp4'));
    await make('audio', distinct('sample-audio-nocover.mp3', `mp3-${runId}`), { exactBytes: true });
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of Object.values(ids)) await apiClient.deleteResource(id).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  async function open(page: Page, key: string) {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${ids[key]}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox).toBeVisible();
    return lightbox;
  }

  /**
   * The video has a decoded frame, is parked at `at` seconds (0.5 by default: the first frames are
   * below the video black level in a limited-range decode and read as the same grey).
   */
  async function openVideo(page: Page, key: string, at = 0.5) {
    const lightbox = await open(page, key);
    await expect.poll(() => page.evaluate((sel) => {
      const v = document.querySelector(sel) as HTMLVideoElement | null;
      return !!v && v.readyState >= 2 && v.videoWidth > 0;
    }, VIDEO)).toBe(true);
    await expect(lightbox.locator('[data-capture-frame]')).toBeEnabled();
    await page.evaluate(async ([sel, t]) => {
      const v = document.querySelector(sel as string) as HTMLVideoElement;
      v.pause();
      await new Promise((r) => { v.addEventListener('seeked', r, { once: true }); v.currentTime = t as number; });
    }, [VIDEO, at] as const);
    await focusViewer(page);
    return lightbox;
  }

  async function focusViewer(page: Page) {
    await page.evaluate((sel) => (document.querySelector(sel) as HTMLElement).focus(), LIGHTBOX);
  }

  /** The frame on screen: its grey level (3 x frame number, +-few by color range), time and position. */
  const shown = (page: Page) =>
    page.evaluate((sel) => {
      const v = document.querySelector(sel) as HTMLVideoElement;
      const c = document.createElement('canvas');
      c.width = 32;
      c.height = 18;
      const ctx = c.getContext('2d', { willReadFrequently: true })!;
      ctx.drawImage(v, 0, 0, 32, 18);
      return { grey: ctx.getImageData(16, 9, 1, 1).data[0], ct: v.currentTime, paused: v.paused };
    }, VIDEO);

  const idle = (page: Page) =>
    expect.poll(() => page.evaluate(() => (window as any).Alpine.store('lightbox').videoStepBusy), { timeout: 20000 }).toBe(false);

  async function press(page: Page, key: string) {
    await page.keyboard.press(key);
    await idle(page);
  }

  /**
   * One frame is 3 grey levels in a full-range decode, 3.5 in Chromium's limited-range one and about 4.3
   * in WebKit's, so a step that skipped a frame shows as at least 6. Every single step must stay inside
   * this band, in every engine.
   */
  const ONE_FRAME = { min: 2, max: 5.5 };

  /** The presented frame's own timestamp, as the stepper knows it (null where the engine has none: Firefox). */
  const presentedTime = (page: Page) =>
    page.evaluate((sel) => (window as any).Alpine.store('lightbox').videoPresentedTime(document.querySelector(sel)), VIDEO) as Promise<number | null>;
  const isFirefox = (browserName: string) => browserName === 'firefox';
  const status = (page: Page) => page.locator(`${LIGHTBOX} [role="status"][aria-live="polite"][aria-atomic="true"]`);

  for (const key of ['v25', 'v24', 'h264']) {
    test(`12 Next then 12 Previous steps visit consecutive distinct frames and return exactly (${key})`, async ({ page, browserName }) => {
      await openVideo(page, key);
      const fps = key === 'h264' ? 30 : FPS[key];
      const forward = [await shown(page)];
      const forwardTimes: Array<number | null> = [];
      for (let i = 0; i < 12; i++) { await press(page, '.'); forward.push(await shown(page)); forwardTimes.push(await presentedTime(page)); }
      const back = [forward[12]];
      const backTimes: Array<number | null> = [];
      for (let i = 0; i < 12; i++) { await press(page, ','); back.push(await shown(page)); backTimes.push(await presentedTime(page)); }

      // Distinct, increasing pictures in every engine, one frame's worth of grey per press.
      const greys = forward.map((s) => s.grey);
      for (let i = 1; i < greys.length; i++) {
        expect(greys[i] - greys[i - 1], `step ${i}: ${greys}`).toBeGreaterThanOrEqual(ONE_FRAME.min);
        expect(greys[i] - greys[i - 1], `step ${i}: ${greys}`).toBeLessThanOrEqual(ONE_FRAME.max);
      }
      // Previous retraces the very same pictures.
      expect(back.map((s) => s.grey)).toEqual([...greys].reverse());
      if (!isFirefox(browserName)) {
        // Exactly one frame per press where the engine identifies frames: the presented timestamps are
        // consecutive frames of the clip and Previous retraces them.
        const frames = forwardTimes.map((t) => Math.round(t! * fps));
        expect(frames).toEqual(Array.from({ length: 12 }, (_, i) => frames[0] + i));
        expect(backTimes.map((t) => Math.round(t! * fps))).toEqual([...frames.slice(0, 11)].reverse().concat([frames[0] - 1]));
      }
    });
  }

  test('the buttons and counter step like the keys, and stepping pauses playback', async ({ page, browserName }) => {
    const lightbox = await openVideo(page, 'v25');
    const group = lightbox.getByRole('group', { name: 'Video controls' });
    const next = group.getByRole('button', { name: 'Next frame' });
    const prev = group.getByRole('button', { name: 'Previous frame' });
    await expect(next).toHaveAttribute('aria-keyshortcuts', '.');
    await expect(prev).toHaveAttribute('aria-keyshortcuts', ',');
    const counter = group.locator('[data-media-frame-counter]');
    await expect(counter).toHaveAttribute('aria-live', 'off');

    await page.evaluate((sel) => (document.querySelector(sel) as HTMLVideoElement).play(), VIDEO);
    await expect.poll(async () => (await shown(page)).ct).toBeGreaterThan(0.3);
    await next.click();
    await idle(page);
    const first = await shown(page);
    expect(first.paused).toBe(true);
    await expect(counter).toHaveText(/^\d+:\d{2}\.\d{3}$/);
    const t1 = await counter.textContent();
    await next.click();
    await idle(page);
    const second = await shown(page);
    expect(second.grey).toBeGreaterThan(first.grey);
    await expect(counter).not.toHaveText(t1!);
    await prev.click();
    await idle(page);
    expect((await shown(page)).grey).toBe(first.grey);
    // Where the engine reports the frame's own time the counter shows exactly it: a multiple of 40 ms.
    if (!isFirefox(browserName)) await expect(counter).toHaveText(/^0:00\.\d\d0$/);
  });

  test('five rapid presses advance exactly five frames (25 fps and 60 fps)', async ({ page, browserName }) => {
    for (const [key, fps] of [['v25', 25], ['v60', 60]] as const) {
      await openVideo(page, key);
      // One press first, so the stepper has a presented frame to count from.
      await press(page, '.');
      const start = await shown(page);
      const startTime = await presentedTime(page);
      for (let i = 0; i < 5; i++) await page.keyboard.press('.');
      await idle(page);
      const end = await shown(page);
      expect(end.grey - start.grey).toBeGreaterThanOrEqual(5 * ONE_FRAME.min);
      expect(end.grey - start.grey).toBeLessThanOrEqual(5 * ONE_FRAME.max);
      if (!isFirefox(browserName)) expect(Math.round(((await presentedTime(page))! - startTime!) * fps)).toBe(5);
      await page.keyboard.press('Escape');
      await expect(page.locator(LIGHTBOX)).toBeHidden();
    }
  });

  test('Previous on the first frame stays and says so; Next at the end stays and says so', async ({ page }) => {
    await openVideo(page, 'v25', 0);
    const start = await shown(page);
    await press(page, ',');
    expect((await shown(page)).grey).toBe(start.grey);
    await expect(status(page)).toHaveText('First frame');

    await page.evaluate(async (sel) => {
      const v = document.querySelector(sel) as HTMLVideoElement;
      v.currentTime = v.duration;
      await new Promise((r) => v.addEventListener('seeked', r, { once: true }));
    }, VIDEO);
    const end = await shown(page);
    await press(page, '.');
    await expect(status(page)).toHaveText('Last frame');
    expect((await shown(page)).grey).toBe(end.grey);
    expect((await shown(page)).ct).toBeLessThanOrEqual(3);
  });

  /** Parks the video at its very end, which makes it `ended` (the state a clip is in after playing through). */
  const seekToEnd = (page: Page) =>
    page.evaluate(async (sel) => {
      const v = document.querySelector(sel) as HTMLVideoElement;
      v.pause();
      await new Promise((r) => { v.addEventListener('seeked', r, { once: true }); v.currentTime = v.duration; });
      return { ended: v.ended, ct: v.currentTime, duration: v.duration };
    }, VIDEO);

  test('Previous from the ended state goes to the last-but-one frame, and Next returns to the last', async ({ page, browserName }) => {
    await openVideo(page, 'v25');
    const end = await seekToEnd(page);
    // Firefox leaves `ended` false after a seek to the end; the position is the same. Chromium
    // can fire `seeked` a moment before it flags `ended`, so wait for the flag there.
    if (!isFirefox(browserName)) {
      await expect.poll(() => page.evaluate((sel) => (document.querySelector(sel) as HTMLVideoElement).ended, VIDEO)).toBe(true);
    }
    const last = await shown(page);

    await press(page, ',');
    const before = await shown(page);
    // One frame back: one frame's worth of grey less, and no longer at the end.
    expect(last.grey - before.grey, `last ${last.grey}, then ${before.grey}`).toBeGreaterThanOrEqual(ONE_FRAME.min);
    expect(last.grey - before.grey).toBeLessThanOrEqual(ONE_FRAME.max);
    expect(before.ct).toBeLessThan(end.duration);
    expect(await page.evaluate((sel) => (document.querySelector(sel) as HTMLVideoElement).ended, VIDEO)).toBe(false);
    await expect(status(page)).toHaveText(/^Frame at \d:\d{2}\.\d{3}$/);
    if (!isFirefox(browserName)) {
      // The clip's last frame is 1/25 s after the one now shown.
      const t = await presentedTime(page);
      expect(Math.round(t! * 25)).toBe(Math.round(end.duration * 25) - 2);
    }

    // Next steps forward again onto the very picture the ended state showed.
    await press(page, '.');
    expect((await shown(page)).grey).toBe(last.grey);
    await press(page, '.');
    await expect(status(page)).toHaveText('Last frame');
    expect((await shown(page)).grey).toBe(last.grey);
  });

  test('Next on the last frame, reached by stepping, says so and stays put', async ({ page }) => {
    await openVideo(page, 'v25');
    // Walk to the end with Next presses from a few frames before it.
    await page.evaluate(async ([sel]) => {
      const v = document.querySelector(sel as string) as HTMLVideoElement;
      await new Promise((r) => { v.addEventListener('seeked', r, { once: true }); v.currentTime = Math.max(0, v.duration - 0.16); });
    }, [VIDEO] as const);
    // The clip has 25 frames a second: eight presses are more than enough to run out of frames.
    for (let i = 0; i < 8; i++) await press(page, '.');
    // The end is announced once the presses find no frame after the one on screen.
    await expect(status(page)).toHaveText('Last frame');
    const atEnd = await shown(page);
    await press(page, '.');
    await expect(status(page)).toHaveText('Last frame');
    const again = await shown(page);
    expect(again.grey).toBe(atEnd.grey);
    expect(again.ct).toBeLessThanOrEqual(await page.evaluate((sel) => (document.querySelector(sel) as HTMLVideoElement).duration, VIDEO));
    // Next at the end never leaves the viewer or starts playing.
    expect(again.paused).toBe(true);
    await expect(page.locator(LIGHTBOX)).toBeVisible();
  });

  test('a step is announced once, as the frame time', async ({ page }) => {
    await openVideo(page, 'v25');
    for (let i = 0; i < 3; i++) await page.keyboard.press('.');
    await idle(page);
    await expect(status(page)).toHaveText(/^Frame at \d:\d{2}\.\d{3}$/);
  });

  test('a frame step followed at once by a speed change leaves the speed as the last message', async ({ page }) => {
    await openVideo(page, 'v25');
    await page.keyboard.press('.');
    await page.keyboard.press('>');
    await idle(page);
    await page.waitForTimeout(600);
    await expect(status(page)).toHaveText('Speed 1.25x');
  });

  test('with the video focused `.` steps and ArrowRight is left to the native player', async ({ page, browserName }) => {
    const lightbox = await openVideo(page, 'v25');
    await page.locator(VIDEO).focus();
    const before = await shown(page);
    await press(page, '.');
    const stepped = await shown(page);
    expect(stepped.grey).toBeGreaterThan(before.grey);

    // The viewer neither navigates nor swallows the arrow: it stays unprevented for the player's own
    // seek. Only Firefox seeks a focused <video> element by itself (Chromium and WebKit seek from the
    // controls' timeline), so the seek itself is asserted there.
    await page.evaluate(() => {
      const w = window as any;
      w.__arrowPrevented = null;
      window.addEventListener('keydown', (e) => { if (e.key === 'ArrowRight') w.__arrowPrevented = e.defaultPrevented; }, { once: true });
    });
    const index = await page.evaluate(() => (window as any).Alpine.store('lightbox').currentIndex);
    await page.keyboard.press('ArrowRight');
    expect(await page.evaluate(() => (window as any).__arrowPrevented)).toBe(false);
    expect(await page.evaluate(() => (window as any).Alpine.store('lightbox').currentIndex)).toBe(index);
    if (browserName === 'firefox') await expect.poll(async () => (await shown(page)).ct).toBeGreaterThan(stepped.ct + 1);
    await expect(lightbox).toBeVisible();
  });

  test('Save frame after stepping sends the presented frame time', async ({ page, browserName }) => {
    await openVideo(page, 'v25');
    const bodies: string[] = [];
    await page.route('**/v1/resources/frame', async (route) => {
      bodies.push(route.request().postDataBuffer()?.toString('latin1') ?? '');
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ id: 1 }) });
    });
    for (let i = 0; i < 3; i++) await press(page, '.');
    const at = await shown(page);
    const presented = await presentedTime(page);
    await page.keyboard.press('s');
    await expect.poll(() => bodies.length).toBe(1);
    const time = Number(/name="time"\r\n\r\n([^\r]+)/.exec(bodies[0])?.[1]);
    expect(Number.isFinite(time)).toBe(true);
    if (!isFirefox(browserName)) {
      // The frame's own timestamp, not the 0.5 ms the stepper parks currentTime past it.
      expect(time).toBeCloseTo(presented!, 6);
      expect(at.ct - time).toBeGreaterThan(0);
      expect(at.ct - time).toBeLessThan(0.002);
    } else {
      expect(time).toBeGreaterThan(0.1);
    }
  });

  test('`>` and `<` change the rate through the table, announce it and clamp at the ends', async ({ page }) => {
    await openVideo(page, 'v25');
    const rate = () => page.evaluate((sel) => (document.querySelector(sel) as HTMLVideoElement).playbackRate, VIDEO);
    await page.keyboard.press('>');
    expect(await rate()).toBe(1.25);
    await expect(status(page)).toHaveText('Speed 1.25x');
    await page.keyboard.press('>');
    await page.keyboard.press('>');
    expect(await rate()).toBe(2);
    await page.keyboard.press('>');
    expect(await rate()).toBe(2);
    await expect(status(page)).toHaveText('Fastest speed, 2x');
    for (let i = 0; i < 7; i++) await page.keyboard.press('<');
    expect(await rate()).toBe(0.25);
    await expect(status(page)).toHaveText('Slowest speed, 0.25x');
  });

  test('stepping while a rate change is applying still steps exactly one frame', async ({ page }) => {
    await openVideo(page, 'v25');
    const start = await shown(page);
    await page.keyboard.press('>');
    await press(page, '.');
    const end = await shown(page);
    expect(end.grey - start.grey).toBeGreaterThanOrEqual(ONE_FRAME.min);
    expect(end.grey - start.grey).toBeLessThanOrEqual(ONE_FRAME.max);
  });

  test('the Speed menu: keyboard flow, focus rules and ARIA', async ({ page }) => {
    const lightbox = await openVideo(page, 'v25');
    const speed = lightbox.locator('[data-media-speed]');
    const menu = lightbox.locator('[data-speed-menu]');
    await expect(speed).toHaveAttribute('aria-haspopup', 'menu');
    await expect(speed).toHaveAttribute('aria-expanded', 'false');
    await expect(speed).toContainText('1x');

    await speed.focus();
    await page.keyboard.press('Enter');
    await expect(menu).toBeVisible();
    await expect(menu).toHaveAttribute('role', 'menu');
    await expect(speed).toHaveAttribute('aria-expanded', 'true');
    const items = menu.getByRole('menuitemradio');
    await expect(items).toHaveCount(7);
    await expect(items.nth(3)).toBeFocused();
    await expect(items.nth(3)).toHaveAttribute('aria-checked', 'true');
    await expect(items.nth(0)).toHaveAttribute('aria-checked', 'false');

    await page.keyboard.press('ArrowDown');
    await expect(items.nth(4)).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await expect(items.nth(5)).toBeFocused();
    await page.keyboard.press('Home');
    await expect(items.nth(0)).toBeFocused();
    await page.keyboard.press('ArrowUp');
    await expect(items.nth(6)).toBeFocused();
    await page.keyboard.press('End');
    await expect(items.nth(6)).toBeFocused();
    await page.keyboard.press('ArrowUp');
    await page.keyboard.press('Enter');

    await expect(menu).toBeHidden();
    await expect(speed).toBeFocused();
    await expect(speed).toContainText('1.5x');
    expect(await page.evaluate((sel) => (document.querySelector(sel) as HTMLVideoElement).playbackRate, VIDEO)).toBe(1.5);
    await expect(status(page)).toHaveText('Speed 1.5x');

    // Space selects too, and Escape closes only the menu.
    await page.keyboard.press('Enter');
    await expect(items.nth(5)).toBeFocused();
    await expect(items.nth(5)).toHaveAttribute('aria-checked', 'true');
    await page.keyboard.press('ArrowUp');
    await page.keyboard.press(' ');
    expect(await page.evaluate((sel) => (document.querySelector(sel) as HTMLVideoElement).playbackRate, VIDEO)).toBe(1.25);
    await page.keyboard.press('Enter');
    await expect(menu).toBeVisible();
    await expect(items.nth(4)).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(menu).toBeHidden();
    await expect(speed).toBeFocused();
    await expect(lightbox).toBeVisible();
    // The item (a space press must not have moved to the next resource either).
    await expect(lightbox.locator('[data-lightbox-media] video')).toBeVisible();
  });

  test('the Speed menu closes on an outside click and when Tab leaves it, without stealing focus', async ({ page }) => {
    const lightbox = await openVideo(page, 'v25');
    const speed = lightbox.locator('[data-media-speed]');
    const menu = lightbox.locator('[data-speed-menu]');
    // The menu takes focus a frame after it opens; wait for it before moving focus away on purpose.
    const checked = menu.locator('[aria-checked="true"]');
    await speed.click();
    await expect(menu).toBeVisible();
    await expect(checked).toBeFocused();
    await lightbox.locator('[data-media-next-frame]').focus();
    await expect(menu).toBeHidden();

    await speed.click();
    await expect(menu).toBeVisible();
    await expect(checked).toBeFocused();
    // The item counter in the bar: inside the viewer, outside the menu, and it does nothing itself.
    await lightbox.locator('div.bg-black\\/50', { hasText: /^\s*\d+\s*\/\s*\d+/ }).first().click();
    await expect(menu).toBeHidden();

    await speed.focus();
    await page.keyboard.press('Enter');
    await expect(menu).toBeVisible();
    await expect(checked).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(menu).toBeHidden();
    await expect(lightbox.locator('[data-capture-frame]')).toBeFocused();

    await speed.focus();
    await page.keyboard.press('Enter');
    await expect(menu).toBeVisible();
    await expect(checked).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    await expect(menu).toBeHidden();
    await expect(lightbox.locator('[data-media-next-frame]')).toBeFocused();
  });

  test('the Speed menu has no axe violations', async ({ page }) => {
    const lightbox = await openVideo(page, 'v25');
    await lightbox.locator('[data-media-speed]').click();
    await expect(lightbox.locator('[data-speed-menu]')).toBeVisible();
    await expectComponentNoViolations(page, `${LIGHTBOX} [role="group"][aria-label="Video controls"]`);
  });

  test('a rate set by the native controls follows into the menu without an announcement', async ({ page }) => {
    const lightbox = await openVideo(page, 'v25');
    await page.keyboard.press('>');
    await expect(status(page)).toHaveText('Speed 1.25x');
    await page.evaluate((sel) => { (document.querySelector(sel) as HTMLVideoElement).playbackRate = 0.5; }, VIDEO);
    const speed = lightbox.locator('[data-media-speed]');
    await expect(speed).toContainText('0.5x');
    await page.waitForTimeout(200);
    await expect(status(page)).toHaveText('Speed 1.25x');
    await speed.click();
    await expect(lightbox.locator('[data-speed-menu] [aria-checked="true"]')).toHaveText(/0\.5x/);
  });

  test('reopening the same video restores its rate, and another video starts at 1x', async ({ page }) => {
    const lightbox = await openVideo(page, 'v25');
    await page.keyboard.press('>');
    await page.keyboard.press('>');
    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden();
    await page.locator(`[data-lightbox-item][data-resource-id="${ids.v25}"]`).click();
    await expect(lightbox).toBeVisible();
    await expect.poll(() => page.evaluate((sel) => (document.querySelector(sel) as HTMLVideoElement)?.playbackRate, VIDEO)).toBe(1.5);
    await expect(lightbox.locator('[data-media-speed]')).toContainText('1.5x');
    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden();
    await page.locator(`[data-lightbox-item][data-resource-id="${ids.v24}"]`).click();
    await expect(lightbox).toBeVisible();
    await expect.poll(() => page.evaluate((sel) => (document.querySelector(sel) as HTMLVideoElement)?.readyState, VIDEO)).toBeGreaterThan(0);
    expect(await page.evaluate((sel) => (document.querySelector(sel) as HTMLVideoElement).playbackRate, VIDEO)).toBe(1);
    await expect(lightbox.locator('[data-media-speed]')).toContainText('1x');
  });

  test('audio has the Speed menu and the rate keys, and no frame stepping', async ({ page }) => {
    const lightbox = await open(page, 'audio');
    await expect(lightbox.locator('[data-audio-card]')).toBeVisible();
    const group = lightbox.getByRole('group', { name: 'Audio controls' });
    await expect(group.locator('[data-media-speed]')).toBeVisible();
    await expect(group.locator('[data-media-next-frame]')).toBeHidden();
    await expect(group.locator('[data-media-prev-frame]')).toBeHidden();
    await focusViewer(page);
    const rate = () => page.evaluate(() => (document.querySelector('[data-lightbox-media] audio') as HTMLAudioElement).playbackRate);
    await page.keyboard.press('>');
    expect(await rate()).toBe(1.25);
    await page.keyboard.press('.');
    await group.locator('[data-media-speed]').click();
    await lightbox.locator('[data-speed-menu]').getByRole('menuitemradio', { name: '0.5x' }).click();
    expect(await rate()).toBe(0.5);
    await expect(lightbox.locator('[data-speed-menu]')).toBeHidden();
    await expect(group.locator('[data-media-speed]')).toContainText('0.5x');
  });

  test('an image has no speed or frame controls and leaves `<` `>` `.` alone', async ({ page, apiClient }) => {
    const png = await apiClient.createResource({ filePath: path.join(ASSETS, 'sample-image-2.png'), name: `Step Still ${runId}`, ownerId: ownerGroupId });
    try {
      await page.goto(`/resources?OwnerId=${ownerGroupId}`);
      await page.locator(`[data-lightbox-item][data-resource-id="${png.ID}"]`).click();
      const lightbox = page.locator(LIGHTBOX);
      await expect(lightbox).toBeVisible();
      await expect(lightbox.locator('[data-media-speed]')).toBeHidden();
      await focusViewer(page);
      for (const key of ['<', '>', '.', ',']) {
        const before = await page.evaluate(() => (window as any).Alpine.store('lightbox').currentIndex);
        await page.keyboard.press(key);
        expect(await page.evaluate(() => (window as any).Alpine.store('lightbox').currentIndex)).toBe(before);
      }
    } finally {
      await apiClient.deleteResource(png.ID).catch(() => {});
    }
  });
});
