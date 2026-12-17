import { test, expect } from '../../fixtures/base.fixture';
import type { Locator, Page } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import path from 'path';

/**
 * Forced colors (Windows High Contrast): the new media controls, the speed menu and the converted-preview
 * pill stay visible, and a keyboard-focused control keeps an outline, the one focus indicator forced colors
 * paints (docs/plans/2026-12-17-lightbox-media-compat.md, Tests: forced colors; agents.md, focus outlines).
 */

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const ASSETS = path.join(__dirname, '../../test-assets');
const TRANSPARENT = /^(rgba\(0, 0, 0, 0\)|transparent)$/;

function distinct(file: string, tag: string): string {
  const out = path.join(os.tmpdir(), `media-forced-${tag}${path.extname(file)}`);
  fs.writeFileSync(out, Buffer.concat([fs.readFileSync(path.join(ASSETS, file)), Buffer.from(tag)]));
  return out;
}

test.describe('Lightbox: media controls under forced colors', () => {
  // Playwright's WebKit has no forced-colors emulation (the transparent focus outline stays transparent there).
  test.skip(({ browserName }) => browserName === 'webkit', 'WebKit cannot emulate forced colors');

  const runId = Date.now();
  let categoryId: number;
  let ownerGroupId: number;
  const ids: Record<string, number> = {};

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Forced Colors Category ${runId}`, 'forced colors')).ID;
    ownerGroupId = (await apiClient.createGroup({ name: `Forced Colors Owner ${runId}`, categoryId })).ID;
    const make = async (key: string, filePath: string, extra: Record<string, unknown> = {}) => {
      ids[key] = (await apiClient.createResource({ filePath, name: `${key} ${runId}`, ownerId: ownerGroupId, ...extra })).ID;
    };
    await make('gif', path.join(ASSETS, 'anim/g.gif'), { contentType: 'image/gif' });
    await make('video', distinct('step-25fps.webm', `v-${runId}`), { exactBytes: true });
    await make('tiff', distinct('sample-tiff-3000x2000.tiff', `t-${runId}`), { contentType: 'image/tiff', exactBytes: true });
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of Object.values(ids)) await apiClient.deleteResource(id).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  async function open(page: Page, key: string) {
    await page.emulateMedia({ forcedColors: 'active', reducedMotion: 'reduce' });
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.locator(`[data-lightbox-item][data-resource-id="${ids[key]}"]`).click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox).toBeVisible();
    return lightbox;
  }

  /** Visible, with a system-colour text and a focus outline that is painted (not none, not zero width). */
  async function expectFocusable(page: Page, control: Locator, alreadyFocusedByKeyboard = false) {
    await expect(control).toBeVisible();
    if (!alreadyFocusedByKeyboard) {
      await control.focus();
      // :focus-visible needs a keyboard-initiated focus: Shift+Tab away and back.
      await page.keyboard.press('Shift+Tab');
      await page.keyboard.press('Tab');
    }
    await expect(control).toBeFocused();
    const style = await control.evaluate((el) => {
      const s = getComputedStyle(el);
      return { outlineStyle: s.outlineStyle, outlineWidth: parseFloat(s.outlineWidth), outlineColor: s.outlineColor, color: s.color, borderWidth: parseFloat(s.borderTopWidth) };
    });
    expect(style.outlineStyle).not.toBe('none');
    expect(style.outlineWidth).toBeGreaterThan(0);
    expect(style.outlineColor).not.toMatch(TRANSPARENT);
    expect(style.color).not.toMatch(TRANSPARENT);
  }

  test('animation controls are visible and show a focus outline', async ({ page }, testInfo) => {
    const lightbox = await open(page, 'gif');
    await expect(lightbox.locator('[data-anim-canvas]')).toHaveAttribute('data-anim-frame', /^\d+$/);
    const group = lightbox.getByRole('group', { name: 'Animation controls' });
    await expect(group).toBeVisible();
    for (const name of ['Play animation', 'Previous frame', 'Next frame']) {
      await expectFocusable(page, group.getByRole('button', { name }));
    }
    await expectFocusable(page, lightbox.locator('[data-capture-frame]'));
    await testInfo.attach('forced-colors-animation', { body: await lightbox.screenshot(), contentType: 'image/png' });
  });

  test('the speed button and its open menu are visible and show a focus outline', async ({ page }, testInfo) => {
    const lightbox = await open(page, 'video');
    const speed = lightbox.locator('[data-media-speed]');
    await expectFocusable(page, speed);
    await page.keyboard.press('Enter');
    const menu = lightbox.getByRole('menu');
    await expect(menu).toBeVisible();
    const items = menu.getByRole('menuitemradio');
    await expect(items.first()).toBeVisible();
    // The menu is told apart from the stage by a border system colours keep.
    const border = await menu.evaluate((el) => {
      const s = getComputedStyle(el);
      return { width: parseFloat(s.borderTopWidth), style: s.borderTopStyle, outline: s.outlineStyle };
    });
    expect(border.width > 0 && border.style !== 'none' || border.outline !== 'none').toBe(true);
    // Opening with Enter put focus on the checked item, by keyboard.
    await expectFocusable(page, menu.locator(':focus'), true);
    await testInfo.attach('forced-colors-speed-menu', { body: await lightbox.screenshot(), contentType: 'image/png' });
    await page.keyboard.press('Escape');
    await expect(menu).toBeHidden();
  });

  test('the converted-preview pill stays visible with system colours', async ({ page }, testInfo) => {
    const lightbox = await open(page, 'tiff');
    const pill = lightbox.locator('[data-converted-pill]');
    await expect(pill).toHaveText('Converted preview');
    const style = await pill.evaluate((el) => {
      const s = getComputedStyle(el);
      return { color: s.color, borderWidth: parseFloat(s.borderTopWidth), borderStyle: s.borderTopStyle, outlineStyle: s.outlineStyle, background: s.backgroundColor };
    });
    expect(style.color).not.toMatch(TRANSPARENT);
    // Forced colors drops the ring and repaints the background; a (transparent) border is what still bounds the pill.
    expect(style.background).not.toMatch(TRANSPARENT);
    expect(style.borderWidth).toBeGreaterThan(0);
    expect(style.borderStyle).not.toBe('none');
    await testInfo.attach('forced-colors-pill', { body: await lightbox.screenshot(), contentType: 'image/png' });
  });
});
