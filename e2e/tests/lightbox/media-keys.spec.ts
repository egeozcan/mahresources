import { test, expect } from '../../fixtures/base.fixture';
import type { Page } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { keepUiSettingsLocal } from '../../helpers/localUiSettings';

/**
 * The media keys (P , . < >) beyond a US keyboard, the WCAG 2.1.4 "turn off" setting for them, and the
 * viewer's live region (docs/plans/2026-12-17-lightbox-media-compat.md, Tests: non-US layouts, the
 * single-key setting, WebKit's live region). A media-* spec, so Firefox and WebKit run it too under
 * PW_MEDIA_ENGINES=1.
 */

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const VIDEO = `${LIGHTBOX} [data-lightbox-media] video`;
const SETTING = 'input[name="lightboxSingleKeys"]';
const ASSETS = path.join(__dirname, '../../test-assets');

function distinct(file: string, tag: string): string {
  const out = path.join(os.tmpdir(), `media-keys-${tag}${path.extname(file)}`);
  fs.writeFileSync(out, Buffer.concat([fs.readFileSync(path.join(ASSETS, file)), Buffer.from(tag)]));
  return out;
}

test.describe('Lightbox: media keys, layouts and the live region', () => {
  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  let videoId: number;

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Media Keys Category ${runId}`, 'media keys')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Media Keys Owner ${runId}`, categoryId })).ID;
    videoId = (await apiClient.createResource({
      filePath: distinct('step-25fps.webm', `v25-${runId}`),
      name: `Keys Clip ${runId}`,
      ownerId: ownerGroupId,
      exactBytes: true,
    })).ID;
  });

  test.afterAll(async ({ apiClient }) => {
    if (videoId) await apiClient.deleteResource(videoId).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  // The setting is server-backed and every worker shares one account: keep these toggles on this page.
  test.beforeEach(async ({ page }) => {
    await keepUiSettingsLocal(page);
  });

  async function setSingleKeys(page: Page, on: boolean) {
    const toggle = page.getByRole('button', { name: 'Settings' });
    const box = page.locator(SETTING);
    // The menu's click-outside handler can close it just after it opens: retry the whole open-and-set.
    await expect(async () => {
      if (!(await box.isVisible())) await toggle.click();
      await expect(box).toBeVisible({ timeout: 500 });
      await box.setChecked(on, { timeout: 1000 });
    }).toPass();
    await expect(async () => {
      if (await box.isVisible()) await toggle.click();
      await expect(box).toBeHidden({ timeout: 1000 });
    }).toPass();
  }

  async function openVideo(page: Page) {
    await page.locator(`[data-lightbox-item][data-resource-id="${videoId}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox).toBeVisible();
    await expect.poll(() => page.evaluate((sel) => {
      const v = document.querySelector(sel) as HTMLVideoElement | null;
      return !!v && v.readyState >= 2 && v.videoWidth > 0;
    }, VIDEO)).toBe(true);
    await expect(lightbox.locator('[data-capture-frame]')).toBeEnabled();
    await page.evaluate(async (sel) => {
      const v = document.querySelector(sel) as HTMLVideoElement;
      v.pause();
      await new Promise((r) => { v.addEventListener('seeked', r, { once: true }); v.currentTime = 0.5; });
    }, VIDEO);
    // Focus on the dialog itself, as after a click on the stage.
    await page.evaluate((sel) => (document.querySelector(sel) as HTMLElement).focus(), LIGHTBOX);
    return lightbox;
  }

  const probe = (page: Page) =>
    page.evaluate((sel) => {
      const v = document.querySelector(sel) as HTMLVideoElement;
      return { paused: v.paused, ct: v.currentTime, rate: v.playbackRate };
    }, VIDEO);

  const idle = (page: Page) =>
    expect.poll(() => page.evaluate(() => (window as any).Alpine.store('lightbox').videoStepBusy), { timeout: 20000 }).toBe(false);

  /**
   * A keydown on the focused element, with any layout-specific fields a synthetic Playwright press cannot
   * carry. `altGraph` makes getModifierState('AltGraph') true by overriding it: the init member that sets it
   * (modifierAltGraph) is not implemented by every engine's KeyboardEvent constructor.
   */
  const keydown = (page: Page, init: Record<string, unknown>, altGraph = false) =>
    page.evaluate(([i, graph]) => {
      const event = new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...(i as object) });
      if (graph) {
        const original = event.getModifierState.bind(event);
        Object.defineProperty(event, 'getModifierState', { value: (name: string) => name === 'AltGraph' || original(name) });
      }
      (document.activeElement ?? document.body).dispatchEvent(event);
    }, [init, altGraph] as const);

  test('with the single-key setting off P , . < > do nothing; the toolbar buttons still work', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await setSingleKeys(page, false);
    const lightbox = await openVideo(page);
    const start = await probe(page);

    for (const key of ['p', 'P', '.', ',', '<', '>']) await page.keyboard.press(key);
    await page.waitForTimeout(400);
    await idle(page);
    expect(await probe(page)).toEqual(start);

    // The same actions stay one click away.
    await lightbox.getByRole('button', { name: 'Next frame' }).click();
    await idle(page);
    expect((await probe(page)).ct).toBeGreaterThan(start.ct);
    await lightbox.locator('[data-media-playpause]').click();
    await expect.poll(async () => (await probe(page)).paused).toBe(false);
  });

  test('with the setting back on the same keys act again', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await setSingleKeys(page, false);
    await setSingleKeys(page, true);
    await openVideo(page);
    await page.keyboard.press('>');
    expect((await probe(page)).rate).toBe(1.25);
    await page.keyboard.press('.');
    await idle(page);
    expect((await probe(page)).ct).toBeGreaterThan(0.5);
  });

  test('keyboard layouts: IntlBackslash <, AZERTY Shift-., AltGr >, and a bare Ctrl-. does nothing', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await openVideo(page);

    // German: '<' sits on the IntlBackslash key.
    await keydown(page, { key: '<', code: 'IntlBackslash' });
    expect((await probe(page)).rate).toBe(0.75);

    // AltGr (reported as Ctrl+Alt on Windows) produces '>' on some layouts.
    await keydown(page, { key: '>', code: 'KeyX', ctrlKey: true, altKey: true }, true);
    expect((await probe(page)).rate).toBe(1);

    // AZERTY: '.' is Shift+';'.
    const before = (await probe(page)).ct;
    await keydown(page, { key: '.', code: 'Semicolon', shiftKey: true });
    await idle(page);
    const stepped = (await probe(page)).ct;
    expect(stepped).toBeGreaterThan(before);

    // Ctrl alone is browser-shortcut space.
    await keydown(page, { key: '.', code: 'Period', ctrlKey: true });
    await page.waitForTimeout(300);
    await idle(page);
    expect((await probe(page)).ct).toBe(stepped);
    // And Ctrl+Alt without AltGraph is not AltGr either.
    await keydown(page, { key: '>', code: 'Period', ctrlKey: true, altKey: true });
    expect((await probe(page)).rate).toBe(1);
  });

  test('the live region sits inside the dialog and receives the announcements, in every engine', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await openVideo(page);
    const region = page.locator(`${LIGHTBOX} [role="status"][aria-live="polite"][aria-atomic="true"]`);
    await expect(region).toHaveCount(1);
    expect(await page.evaluate(() => {
      const r: HTMLElement = (window as any).Alpine.store('lightbox').liveRegion;
      return !!r.closest('[role="dialog"][aria-modal="true"]');
    })).toBe(true);
    // A real announcement lands in the node a screen reader is watching.
    await page.keyboard.press('>');
    await expect(region).toHaveText('Speed 1.25x');
    await page.keyboard.press('Escape');
    await expect(page.locator(LIGHTBOX)).toBeHidden();
    await expect.poll(() => page.evaluate(() => (window as any).Alpine.store('lightbox').liveRegion.textContent)).toBe('Media viewer closed');
  });
});
