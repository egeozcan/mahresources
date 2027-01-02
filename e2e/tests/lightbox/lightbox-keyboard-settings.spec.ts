import { test, expect } from '../../fixtures/base.fixture';
import type { Locator, Page } from '@playwright/test';
import path from 'path';
import { keepUiSettingsLocal } from '../../helpers/localUiSettings';

const LIGHTBOX = '[role="dialog"][x-show="$store.lightbox.isOpen"]';
const SETTING = 'input[name="lightboxSingleKeys"]';

/**
 * WCAG 2.1.4 "turn off": the header Settings menu's "Single-key viewer shortcuts" gates every
 * character-key shortcut of the viewer, and the viewer's live region lives inside the modal
 * dialog while it is open.
 */
test.describe('Lightbox single-key shortcuts setting and live region', () => {
  let categoryId: number;
  let ownerGroupId: number;
  const createdResourceIds: number[] = [];
  const testRunId = Date.now();

  test.beforeAll(async ({ apiClient }) => {
    const category = await apiClient.createCategory(
      `Lightbox KeySetting Category ${testRunId}`,
      'Category for the single-key setting tests'
    );
    categoryId = category.ID;
    const ownerGroup = await apiClient.createGroup({
      name: `Lightbox KeySetting Owner ${testRunId}`,
      description: 'Owner for single-key setting test resources',
      categoryId,
    });
    ownerGroupId = ownerGroup.ID;
    for (const [i, file] of ['sample-image-13.png', 'sample-image-2.png', 'sample-image-3.png'].entries()) {
      const resource = await apiClient.createResource({
        filePath: path.join(__dirname, '../../test-assets', file),
        name: `Lightbox KeySetting Image ${i + 1} - ${testRunId}`,
        ownerId: ownerGroupId,
      });
      createdResourceIds.push(resource.ID);
    }
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of createdResourceIds) {
      try {
        await apiClient.deleteResource(id);
      } catch {
        /* ignore cleanup errors */
      }
    }
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId);
    if (categoryId) await apiClient.deleteCategory(categoryId);
  });

  // The setting is server-backed and every worker shares one account: keep these toggles on this page.
  test.beforeEach(async ({ page }) => {
    await keepUiSettingsLocal(page);
  });

  async function setSingleKeys(page: Page, on: boolean) {
    const toggle = page.getByRole('button', { name: 'Settings' });
    const box = page.locator(SETTING);
    // The menu's click-outside handler closes it on a 100 ms timer, so a menu opened right
    // after the previous close can shut again under the pointer. Retry the whole open-and-set
    // step until the stored setting holds the value.
    await expect(async () => {
      if (!(await box.isVisible())) await toggle.click();
      await box.setChecked(on, { timeout: 1000 });
      expect(await page.evaluate(() => (window as any).Alpine.store('savedSetting').localSettings.lightboxSingleKeys)).toBe(on);
    }).toPass();
    // The same timer runs after a click in the menu: it can close the menu between the look
    // and the click here, which then opens it again.
    await expect(async () => {
      if (await box.isVisible()) await toggle.click();
      await expect(box).toBeHidden({ timeout: 500 });
    }).toPass();
  }

  async function openLightbox(page: Page) {
    await page.locator('[data-lightbox-item]').first().click();
    const lightbox = page.locator(LIGHTBOX);
    await expect(lightbox).toBeVisible();
    return lightbox;
  }

  async function gotoList(page: Page) {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');
  }

  const state = (page: Page) =>
    page.evaluate(() => {
      const s = (window as any).Alpine.store('lightbox');
      return { isOpen: s.isOpen, index: s.currentIndex, tags: s.quickTagPanelOpen, edit: s.editPanelOpen };
    });

  // Focus on the dialog itself (as after clicking the media), not on a button: Space on a
  // focused button activates the button natively, whatever the shortcut setting says.
  async function settle(lightbox: Locator, page: Page) {
    await expect.poll(() => page.evaluate(() => !!document.activeElement?.closest('[role="dialog"]'))).toBe(true);
    await lightbox.focus();
  }

  test('with the setting off, T, E and Space do nothing; buttons and arrows still work', async ({ page }) => {
    await gotoList(page);
    await setSingleKeys(page, false);
    const lightbox = await openLightbox(page);
    await settle(lightbox, page);
    const start = await state(page);

    await page.keyboard.press('t');
    await page.keyboard.press('e');
    await page.keyboard.press('Space');
    await page.waitForTimeout(300);
    const after = await state(page);
    expect(after).toEqual(start);
    await expect(page.locator('[data-quick-tag-panel]')).toBeHidden();
    await expect(page.locator('[data-edit-panel]')).toBeHidden();

    // Arrows are not character shortcuts.
    await page.keyboard.press('ArrowRight');
    await expect.poll(async () => (await state(page)).index).toBe(start.index + 1);

    // Toolbar buttons still work.
    await lightbox.locator('button[title="Edit tags"]').click();
    await expect.poll(async () => (await state(page)).tags).toBe(true);
  });

  test('turning the setting back on restores T', async ({ page }) => {
    await gotoList(page);
    await setSingleKeys(page, false);
    await setSingleKeys(page, true);
    const lightbox = await openLightbox(page);
    await settle(lightbox, page);
    await page.keyboard.press('t');
    await expect.poll(async () => (await state(page)).tags).toBe(true);
    await page.keyboard.press('Space');
    await expect.poll(async () => (await state(page)).index).toBe(1);
  });

  test('the live region is inside the dialog while open and back in body after Escape', async ({ page }) => {
    await gotoList(page);
    const lightbox = await openLightbox(page);
    // Other components keep live regions in body, so identify the viewer's by its store handle.
    const where = () =>
      page.evaluate(() => {
        const r: HTMLElement = (window as any).Alpine.store('lightbox').liveRegion;
        return {
          inDialog: !!r.closest('[role="dialog"][aria-modal="true"]'),
          inBody: r.parentElement === document.body,
          text: r.textContent,
          polite: r.matches('[role="status"][aria-live="polite"]'),
        };
      });
    expect(await where()).toMatchObject({ inDialog: true, inBody: false, polite: true });

    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden();
    await expect.poll(where).toMatchObject({ inDialog: false, inBody: true, text: 'Media viewer closed' });

    // And it moves in again on the next open.
    await openLightbox(page);
    expect(await where()).toMatchObject({ inDialog: true, inBody: false });
  });
});
