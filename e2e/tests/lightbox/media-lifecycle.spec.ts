import { test, expect } from '../../fixtures/base.fixture';
import { buildGif, solid } from '../../helpers/gifBuilder';
import type { Page, Request } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';

/**
 * What the viewer's media flows leave behind (docs/plans/2026-12-17-lightbox-media-compat.md, Tests:
 * Worker lifecycle, closed viewer loads nothing, network failures, stale announcements).
 *
 * The Worker and the blob URLs are counted by wrapping `Worker`, `URL.createObjectURL` and
 * `URL.revokeObjectURL` before any page script runs (page.addInitScript), so nothing in the product
 * is instrumented. Runs in Chromium and, with PW_MEDIA_ENGINES=1, in Firefox and WebKit.
 */

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const CANVAS = '[data-anim-canvas]';
const ASSETS = path.join(__dirname, '../../test-assets');
const ANIM = path.join(ASSETS, 'anim');

// Every worker shares one server and the server dedups uploads by content hash, so each run needs
// bytes of its own. Audio, Matroska/WebM and TIFF parsers ignore trailing bytes.
function distinct(file: string, tag: string): string {
  const out = path.join(os.tmpdir(), `media-lifecycle-${tag}${path.extname(file)}`);
  fs.writeFileSync(out, Buffer.concat([fs.readFileSync(file), Buffer.from(tag)]));
  return out;
}


// A GIF with a comment block before its trailer: the same animation, but bytes of its own. Every spec in a
// worker shares one server and the server hands back the existing row for bytes it already holds, so
// a fixture other specs upload too would not belong to this spec's group.
function distinctGif(file: string, tag: string): string {
  const bytes = fs.readFileSync(file);
  if (bytes[bytes.length - 1] !== 0x3b) throw new Error(`${file} does not end with the GIF trailer`);
  const out = path.join(os.tmpdir(), `media-lifecycle-${tag}.gif`);
  fs.writeFileSync(out, Buffer.concat([bytes.subarray(0, -1), Buffer.from([0x21, 0xfe, tag.length]), Buffer.from(tag), Buffer.from([0x00, 0x3b])]));
  return out;
}

interface Counters {
  created: number;
  terminated: number;
  alive: number;
  maxAlive: number;
  blobsMade: number;
  blobsOpen: string[];
  fetches: string[];
}

type WorkerFetch = 'real' | 'hold' | 'fail';

/**
 * Wraps Worker, createObjectURL and revokeObjectURL; the totals are read through window.__media.
 *
 * Playwright neither reports nor routes a Worker's own network requests, so a Worker's whole-file
 * fetch cannot be held or failed with page.route. Where a test needs that, the Worker is started
 * through a one-line module that replaces the Worker's `fetch` and then imports the real Worker
 * script (top-level await keeps the Worker's message queue closed until it is loaded). 'hold' never
 * answers (until the Worker is terminated), 'fail' rejects like a network error. Every fetch the
 * Worker starts is posted on the BroadcastChannel `__anim` and collected in window.__media.fetches.
 */
async function instrument(page: Page, workerFetch: WorkerFetch = 'real') {
  await page.addInitScript((mode) => {
    const NativeWorker = window.Worker;
    const alive = new Set<unknown>();
    const stats = { created: 0, terminated: 0, maxAlive: 0, blobsMade: 0 };
    const blobs = new Set<string>();
    const fetches: string[] = [];
    const channel = new BroadcastChannel('__anim');
    channel.onmessage = (e) => { if (e.data && e.data.type === 'fetch') fetches.push(e.data.url);; };
    (window as any).__media = {
      read: () => ({ ...stats, alive: alive.size, blobsOpen: Array.from(blobs), fetches }),
    };
    const create = URL.createObjectURL.bind(URL);
    const revoke = URL.revokeObjectURL.bind(URL);
    const wrapperUrl = (real: string) =>
      create(new Blob([
        `const bc = new BroadcastChannel('__anim');
         const realFetch = self.fetch.bind(self);
         self.fetch = (input, init) => {
           bc.postMessage({ type: 'fetch', url: String((input && input.url) || input) });
           if (${JSON.stringify(mode)} === 'fail') return Promise.reject(new TypeError('Failed to fetch (injected by the test)'));
           if (${JSON.stringify(mode)} === 'hold') return new Promise(() => {});
           return realFetch(input, init);
         };
         // The message queue opens while the module is still loading: hold the messages back and replay them.
         const early = [];
         const hold = (e) => { e.stopImmediatePropagation(); early.push(e.data); };
         self.addEventListener('message', hold);
         await import(${JSON.stringify(real)});
         self.removeEventListener('message', hold);
         for (const data of early) self.dispatchEvent(new MessageEvent('message', { data }));`,
      ], { type: 'text/javascript' }));
    (window as any).Worker = class extends NativeWorker {
      constructor(url: string | URL, options?: WorkerOptions) {
        if (mode === 'real') super(url, options);
        else super(wrapperUrl(new URL(String(url), location.href).href), { ...options, type: 'module' });
        stats.created++;
        alive.add(this);
        stats.maxAlive = Math.max(stats.maxAlive, alive.size);
      }
      terminate() {
        if (alive.delete(this)) stats.terminated++;
        super.terminate();
      }
    };
    URL.createObjectURL = (obj: Blob | MediaSource) => {
      const url = create(obj);
      stats.blobsMade++;
      blobs.add(url);
      return url;
    };
    URL.revokeObjectURL = (url: string) => {
      blobs.delete(url);
      revoke(url);
    };
  }, workerFetch);
}

/**
 * n ArrowRight keydowns in one task: the quickest a user can possibly press, and independent of how
 * fast the engine delivers separate key events (a loaded WebKit drops presses it has not delivered yet).
 */
const rapidArrowRight = (page: Page, n: number) =>
  page.evaluate((count) => {
    for (let i = 0; i < count; i++) {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', code: 'ArrowRight', bubbles: true, cancelable: true }));
    }
  }, n);

const counters = (page: Page) => page.evaluate(() => (window as any).__media.read() as Counters);

test.describe('Lightbox: media lifecycle', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  /** Holds a GIF past the sniff window (so the Worker fetches it itself) and a PNG behind it. */
  let bigGroupId: number;
  const ids: Record<string, number> = {};
  const names: Record<string, string> = {};
  /** The list's display order, which the specs walk with ArrowRight. */
  const SEQUENCE = ['tiff1', 'a1', 'v25', 'g', 'tiff2', 'a2', 'v24', 'd', 'tiff3', 'a3', 't1'];

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Lifecycle Category ${runId}`, 'media lifecycle')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Lifecycle Owner ${runId}`, categoryId })).ID;
    const files: Record<string, string> = {
      a1: distinct(path.join(ASSETS, 'sample-audio-nocover.mp3'), `a1-${runId}`),
      a2: distinct(path.join(ASSETS, 'sample-audio-nocover.mp3'), `a2-${runId}`),
      a3: distinct(path.join(ASSETS, 'sample-audio-nocover.mp3'), `a3-${runId}`),
      tiff1: distinct(path.join(ASSETS, 'sample-tiff-3000x2000.tiff'), `t1-${runId}`),
      tiff2: distinct(path.join(ASSETS, 'sample-tiff-3000x2000.tiff'), `t2-${runId}`),
      tiff3: distinct(path.join(ASSETS, 'sample-tiff-3000x2000.tiff'), `t3-${runId}`),
      v25: distinct(path.join(ASSETS, 'step-25fps.webm'), `v25-${runId}`),
      v24: distinct(path.join(ASSETS, 'step-24fps.webm'), `v24-${runId}`),
      g: distinctGif(path.join(ANIM, 'g.gif'), `g-${runId}`),
      d: distinctGif(path.join(ANIM, 'd.gif'), `d-${runId}`),
      t1: distinctGif(path.join(ANIM, 't1.gif'), `t1-${runId}`),
    };
    bigGroupId = (await apiClient.createGroup({ name: `Lifecycle Big Owner ${runId}`, categoryId })).ID;
    // Twelve 90x90 frames, about 110 KB with a looping extension: the 64 KB window decides "animated"
    // but does not hold the file, so the Worker has to fetch it.
    const frames = Array.from({ length: 12 }, (_, i) => ({ width: 90, height: 90, pixels: solid(90, 90, i % 4) }));
    const bigGif = buildGif(90, 90, frames, 0);
    expect(bigGif.length).toBeGreaterThan(70 * 1024);
    const bigFile = path.join(os.tmpdir(), `media-lifecycle-big-${runId}.gif`);
    fs.writeFileSync(bigFile, bigGif);
    names.nextPng = `nextPng ${runId}`;
    ids.nextPng = (await apiClient.createResource({ filePath: distinct(path.join(ASSETS, 'sample-image-2.png'), `png-${runId}`), name: names.nextPng, ownerId: bigGroupId })).ID;
    names.big = `big ${runId}`;
    ids.big = (await apiClient.createResource({ filePath: bigFile, name: names.big, ownerId: bigGroupId, contentType: 'image/gif' })).ID;
    // The list reads newest first, so the sequence is uploaded backwards.
    for (const key of [...SEQUENCE].reverse()) {
      names[key] = `${key} ${runId}`;
      ids[key] = (await apiClient.createResource({
        filePath: files[key],
        name: names[key],
        ownerId: ownerGroupId,
        exactBytes: true,
      })).ID;
    }
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of Object.values(ids)) await apiClient.deleteResource(id).catch(() => {});
    for (const g of [ownerGroupId, bigGroupId]) if (g) await apiClient.deleteGroup(g).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  async function openList(page: Page) {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await expect(page.locator('[data-lightbox-item]').first()).toBeVisible();
  }

  async function open(page: Page, key: string, group = ownerGroupId) {
    await page.goto(`/resources?OwnerId=${group}`);
    await expect(page.locator('[data-lightbox-item]').first()).toBeVisible();
    await page.locator(`[data-lightbox-item][data-resource-id="${ids[key]}"]`).click();
    await expect(page.locator(LIGHTBOX)).toBeVisible();
  }

  const canvas = (page: Page) => page.locator(`${LIGHTBOX} ${CANVAS}`);
  const region = (page: Page) => page.locator(`${LIGHTBOX} [role="status"][aria-live="polite"][aria-atomic="true"]`);

  // ---- 1. Worker lifecycle ----

  test('navigating away from an animation whose bytes are still arriving terminates its Worker', async ({ page }) => {
    await instrument(page, 'hold');
    await open(page, 'big', bigGroupId);
    // The Worker has started its whole-file fetch, and it never completes.
    await expect.poll(async () => (await counters(page)).fetches.length, { timeout: 10000 }).toBe(1);
    expect((await counters(page)).fetches[0]).toContain(`/v1/resource/view?id=${ids.big}`);
    expect((await counters(page)).alive).toBe(1);
    // The plain <img> rendered during the verdict read and has loaded the GIF natively, so the
    // spinner is already gone while the Worker still waits for its bytes.
    await expect(page.locator(`${LIGHTBOX} [data-lightbox-media] img`)).toBeVisible();

    await page.keyboard.press('ArrowRight');
    await expect(page.locator(LIGHTBOX)).toHaveAttribute('aria-label', names.nextPng);
    // Terminating the Worker is what cancels its request: it is gone, and nothing replaced it.
    await expect.poll(async () => (await counters(page)).alive).toBe(0);
    const after = await counters(page);
    expect(after.created).toBe(1);
    expect(after.terminated).toBe(1);
    await expect(canvas(page)).toHaveCount(0);
    await page.waitForTimeout(500);
    expect((await counters(page)).fetches).toHaveLength(1);
  });

  test('navigating away from an item whose sniff is still reading aborts that request', async ({ page, browserName }) => {
    test.skip(browserName !== 'chromium', 'only Chromium reports a routed request that its page cancelled as failed');
    const failed: string[] = [];
    // Only the verdict's Range read: the plain <img> requests the same URL without a Range header.
    page.on('requestfailed', (r: Request) => { if (r.headers()['range']) failed.push(r.url()); });
    const held: Array<() => void> = [];
    let heldCount = 0;
    await page.route(`**/v1/resource/view?id=${ids.g}*`, async (route) => {
      if (!route.request().headers()['range']) {
        await route.continue().catch(() => {});
        return;
      }
      heldCount++;
      await new Promise<void>((resolve) => held.push(resolve));
      await route.continue().catch(() => {});
    });
    await open(page, 'g');
    await expect.poll(() => heldCount, { timeout: 10000 }).toBe(1);
    await page.keyboard.press('ArrowRight');
    await expect(page.locator(LIGHTBOX)).toHaveAttribute('aria-label', names.tiff2);
    await expect.poll(() => failed.some((u) => u.includes(`/v1/resource/view?id=${ids.g}`)), { timeout: 5000 }).toBe(true);
    for (const release of held) release();
  });

  test('ten quick ArrowRight presses across animations, audio, TIFF and video leave one Worker for the item on screen', async ({ page }) => {
    await instrument(page);
    await open(page, 'tiff1');
    await expect(page.locator(LIGHTBOX)).toHaveAttribute('aria-label', names.tiff1);
    await rapidArrowRight(page, 10);

    // Ten steps from the first item: the last animated GIF of the list.
    await expect(page.locator(LIGHTBOX)).toHaveAttribute('aria-label', names.t1);
    await expect(canvas(page)).toHaveAttribute('data-anim-frame', /^\d+$/);
    await expect(canvas(page)).toHaveAttribute('data-anim-state', /^(playing|paused)$/);
    await expect(page.locator(`${LIGHTBOX} [data-lightbox-media] [role="status"][aria-busy]`)).toHaveAttribute('aria-busy', 'false');
    // Nothing of the passed-over items is on the stage: no audio card, no video, no converted pill.
    await expect(page.locator(`${LIGHTBOX} [data-audio-card]`)).toHaveCount(0);
    await expect(page.locator(`${LIGHTBOX} [data-lightbox-media] video`)).toHaveCount(0);
    await expect(page.locator(`${LIGHTBOX} [data-converted-pill]`)).toHaveCount(0);
    await expect(page.locator(`${LIGHTBOX} [data-media-playpause]`)).toHaveAttribute('aria-label', /animation/);

    const state = await counters(page);
    expect(state.maxAlive).toBeLessThanOrEqual(1);
    expect(state.alive).toBe(1);
    // Every Worker but the last one was terminated.
    expect(state.created - state.terminated).toBe(1);
  });

  test('closing the viewer terminates the Worker and revokes the blob URLs it made', async ({ page }) => {
    await instrument(page);
    await open(page, 'g');
    await expect(canvas(page)).toHaveAttribute('data-anim-frame', /^\d+$/);
    // The hidden img serves the file the Worker holds: a blob URL the viewer owns.
    await expect.poll(async () => (await counters(page)).blobsOpen.length).toBeGreaterThan(0);
    expect((await counters(page)).alive).toBe(1);

    await page.keyboard.press('Escape');
    await expect(page.locator(LIGHTBOX)).toBeHidden();
    await expect.poll(async () => (await counters(page)).alive).toBe(0);
    const after = await counters(page);
    expect(after.created).toBe(after.terminated);
    expect(after.blobsMade).toBeGreaterThan(0);
    expect(after.blobsOpen).toEqual([]);
  });

  test('paging through animations, audio, video and TIFFs, then closing, keeps at most the one converted preview the viewer retains on purpose', async ({ page }) => {
    await instrument(page);
    await open(page, 'g');
    for (let i = 0; i < 5; i++) {
      await page.keyboard.press('ArrowRight');
      await page.waitForTimeout(150);
    }
    await expect(page.locator(LIGHTBOX)).toHaveAttribute('aria-label', names.tiff3);
    await page.keyboard.press('Escape');
    await expect(page.locator(LIGHTBOX)).toBeHidden();
    await expect.poll(async () => (await counters(page)).alive).toBe(0);
    // A converted preview is kept in one slot so that reopening its item needs no new conversion
    // (mediaFallback.js); frames, first-frame stills and original-bytes blobs are all revoked.
    const state = await counters(page);
    expect(state.blobsMade).toBeGreaterThan(1);
    expect(state.blobsOpen.length).toBeLessThanOrEqual(1);
  });

  // ---- 2. a closed viewer loads nothing ----

  for (const [key, label] of [['a1', 'an audio card'], ['g', 'an animated GIF']] as const) {
    test(`after closing on ${label} no media, conversion, cover or Worker request follows`, async ({ page }) => {
      await instrument(page);
      await open(page, key);
      if (key === 'g') await expect(canvas(page)).toHaveAttribute('data-anim-frame', /^\d+$/);
      else await expect(page.locator(`${LIGHTBOX} [data-audio-card]`)).toBeVisible();
      await page.waitForTimeout(500);

      await page.keyboard.press('Escape');
      await expect(page.locator(LIGHTBOX)).toBeHidden();
      const before = await counters(page);
      const media: string[] = [];
      page.on('request', (r) => {
        if (/\/v1\/resource\/(view|display|preview|frame)|\/files\//.test(r.url())) media.push(r.url());
      });
      await page.waitForTimeout(2000);
      expect(media).toEqual([]);
      const after = await counters(page);
      expect(after.created).toBe(before.created);
      expect(after.blobsMade).toBe(before.blobsMade);
      expect(after.alive).toBe(0);
    });
  }

  // ---- 3. network failure on the Worker's fetch ----

  test('a failed Worker fetch falls back to the plain image with Play/Pause, never a blank stage', async ({ page }) => {
    await instrument(page, 'fail');
    await open(page, 'big', bigGroupId);
    const img = page.locator(`${LIGHTBOX} [data-lightbox-media] img`);
    await expect(img).toHaveAttribute('data-anim-mode', 'pause-only');
    await expect(img).toBeVisible();
    await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0);
    await expect(page.locator(`${LIGHTBOX} [data-media-playpause]`)).toBeVisible();
    await expect(canvas(page)).toHaveCount(0);
    await expect(page.locator(`${LIGHTBOX} [data-media-error]`)).toHaveCount(0);
    await expect(page.locator(`${LIGHTBOX} [data-lightbox-media] [role="status"][aria-busy]`)).toHaveAttribute('aria-busy', 'false');
    const state = await counters(page);
    expect(state.fetches.length).toBeGreaterThan(0);
    expect(state.alive).toBe(0);
  });

  test('when the plain image cannot load either, the item shows the "Could not load" overlay and says so', async ({ page }) => {
    await instrument(page, 'fail');
    // The sniff's ranged read passes, so the viewer does try the animation; the plain <img> then fails too.
    await page.route(`**/v1/resource/view?id=${ids.big}*`, (route) => {
      if (route.request().headers()['range']) return route.continue();
      return route.abort();
    });
    await page.route('**/files/resources/**/*.gif', (route) => {
      if (route.request().headers()['range']) return route.continue();
      return route.abort();
    });
    await open(page, 'big', bigGroupId);
    const overlay = page.locator(`${LIGHTBOX} [data-media-error]`);
    await expect(overlay).toBeVisible();
    await expect(overlay).toContainText(`Could not load ${names.big}`);
    await expect(canvas(page)).toHaveCount(0);
    await expect(page.locator(`${LIGHTBOX} [data-lightbox-media] [role="status"][aria-busy]`)).toHaveAttribute('aria-busy', 'false');
    await expect(region(page)).toHaveText(new RegExp(`^Failed to load image: ${names.big}$`));
  });

  // ---- 4. stale announcements ----

  test('after ten quick ArrowRight presses the live region speaks only about the item finally shown', async ({ page }) => {
    await instrument(page);
    await open(page, 'tiff1');
    await expect(page.locator(LIGHTBOX)).toHaveAttribute('aria-label', names.tiff1);
    // Every message that lands in the region from here on, with the item on screen when it lands.
    await page.evaluate(() => {
      const log: Array<{ text: string; label: string | null }> = [];
      (window as any).__said = log;
      const r: HTMLElement = (window as any).Alpine.store('lightbox').liveRegion;
      const dialog = () => document.querySelector('[role="dialog"][aria-modal="true"]');
      new MutationObserver(() => {
        if (r.textContent) log.push({ text: r.textContent, label: dialog()?.getAttribute('aria-label') ?? null });
      }).observe(r, { childList: true, characterData: true, subtree: true });
    });
    await rapidArrowRight(page, 10);
    await expect(page.locator(LIGHTBOX)).toHaveAttribute('aria-label', names.t1);
    await expect(canvas(page)).toHaveAttribute('data-anim-frame', /^\d+$/);
    await page.waitForTimeout(1500);

    const said: Array<{ text: string; label: string }> = await page.evaluate(() => (window as any).__said);
    const frames = await page.evaluate(() => (window as any).Alpine.store('lightbox').animFrameCount);
    expect(frames).toBeGreaterThan(4); // t1.gif, not g.gif's four frames
    const animated = new Set([names.g, names.d, names.t1]);

    // What was spoken last is about the item on screen: its position, or its own animation.
    const final = await region(page).textContent();
    expect(final).toMatch(new RegExp(`^(${names.t1}, 11 of 11|Animation ready, ${frames} frames|Playing|Paused.*)$`));
    expect(said.at(-1)!.label).toBe(names.t1);

    for (const { text, label } of said) {
      const why = `${JSON.stringify(text)} landed while ${label} was shown`;
      // A message about media itself must land while an item of that kind is on screen...
      if (/^(Animation (ready|paused)|Playing$|Paused)/.test(text)) expect(animated.has(label), why).toBe(true);
      if (/^Animation ready, /.test(text) && label === names.t1) expect(text, why).toBe(`Animation ready, ${frames} frames`);
      // ...a conversion message must name the item on screen, and none of the items has a failure to report.
      const converted = /^Showing a converted preview of (.+)\. This browser/.exec(text);
      if (converted) expect(converted[1], why).toBe(label);
      expect(text, why).not.toMatch(/^(Failed to load|Playback error|Can't )/);
    }
  });

  test('a conversion that finishes after the viewer moved on is not announced', async ({ page }) => {
    // The server's conversion is held back so that the item is left while it is still running.
    await page.route(`**/v1/resource/display?id=${ids.tiff1}*`, async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 1500));
      await route.continue().catch(() => {});
    });
    await open(page, 'tiff1');
    await page.keyboard.press('ArrowRight');
    await expect(page.locator(LIGHTBOX)).toHaveAttribute('aria-label', names.a1);
    await page.waitForTimeout(2500);
    await expect(region(page)).not.toContainText(/converted preview/i);
    await expect(page.locator(`${LIGHTBOX} [data-converted-pill]`)).toHaveCount(0);
  });
});
