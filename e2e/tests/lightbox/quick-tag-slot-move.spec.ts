import { test, expect } from '../../fixtures/base.fixture';
import path from 'path';

// Moving quick-tag slots: drag a slot onto another slot (move, or swap when filled), onto
// another QUICK panel's tab (first free slot, or swap with the last when full), or hold it
// over a tab to open that panel and drop on a chosen slot. Alt + arrows move
// within a panel from the keyboard, and the slot editor's Move controls do all of it with clicks.

type Tag = { ID: number; Name: string };
type Slots = Array<Array<Tag> | null>;

test.describe('Quick-tag slot moving', () => {
  // Quick tags are one server-side setting shared by every test.
  test.describe.configure({ mode: 'serial' });
  // Tall enough that the tab bar and every slot are on screen at once: a drag cannot scroll.
  test.use({ viewport: { width: 1280, height: 1400 } });

  let categoryId: number;
  let ownerGroupId: number;
  const resourceIds: number[] = [];
  const runId = Date.now() + Math.floor(Math.random() * 100000);
  const tags: Tag[] = [];

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`SlotMove Category ${runId}`, 'Slot move tests')).ID;
    const owner = await apiClient.createGroup({ name: `SlotMove Owner ${runId}`, categoryId });
    ownerGroupId = owner.ID;
    const resource = await apiClient.createResource({
      filePath: path.join(__dirname, '../../test-assets/sample-image-28.png'),
      name: `SlotMove Image ${runId}`,
      ownerId: ownerGroupId,
    });
    resourceIds.push(resource.ID);
    for (const name of ['Alpha', 'Bravo', 'Charlie', 'Delta']) {
      tags.push(await apiClient.createTag(`SlotMove${name}-${runId}`));
    }
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of resourceIds) await apiClient.deleteResource(id).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
    for (const t of tags) await apiClient.deleteTag(t.ID).catch(() => {});
  });

  const toSaved = (slots: Slots) =>
    Array(9).fill(null).map((_, i) => (slots[i] ? slots[i]!.map(t => ({ id: t.ID, name: t.Name })) : null));

  async function openPanel(page: any, panels: Slots[]) {
    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');
    const quickSlots = [0, 1, 2, 3].map(i => toSaved(panels[i] ?? []));
    await page.evaluate(async (value: unknown) => {
      await fetch('/v1/account/settings/quickTags', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ value }),
      });
    }, { version: 3, quickSlots, recentTags: Array(9).fill(null) });
    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');
    await page.locator('[data-lightbox-item]').first().click();
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();
    await page.keyboard.press('t');
    const panel = lightbox.locator('[data-quick-tag-panel]');
    await expect(panel).toBeVisible();
    await expect(panel.locator('[data-tag-editor-input]')).toBeVisible({ timeout: 10000 });
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());
    return panel;
  }

  // Slot contents as tag-name lists, per panel, read from the server so the move is saved.
  async function savedSlotNames(page: any, tab: number) {
    return page.evaluate(async (t: number) => {
      const res = await fetch('/v1/account/settings');
      const body = await res.json();
      return (body?.quickTags?.quickSlots?.[t] ?? []).map((s: any) => (s ? s.map((x: any) => x.name) : null));
    }, tab);
  }

  // Presses on `from` and drags onto `to` without letting go, as a person would. hover() waits
  // until the element is the one under the pointer; the second move makes the drag report over it.
  async function pickUp(page: any, from: any) {
    await from.hover();
    await page.mouse.down();
  }

  async function hoverOver(page: any, to: any) {
    await to.hover();
    const box = await to.boundingBox();
    await page.mouse.move(box.x + box.width / 2 + 2, box.y + box.height / 2 + 2);
  }

  const tile = (panel: any, index: number) => panel.locator(`[data-quick-slot-tile="${index}"]`);
  const cell = (panel: any, index: number) =>
    panel.locator('[data-quick-slot-cell]').filter({ has: panel.page().locator(
      `[data-quick-slot-tile="${index}"], [data-quick-slot-empty="${index}"]`) });

  test('dragging a slot onto an empty slot moves it there', async ({ page }) => {
    const [a] = tags;
    const panel = await openPanel(page, [[[a]]]);

    await tile(panel, 0).dragTo(cell(panel, 8));

    await expect(panel.locator('button[data-quick-slot="8"]')).toContainText(a.Name);
    await expect(panel.locator('[data-quick-slot-empty="0"]')).toBeVisible();
    await expect(page.locator('[role="status"][aria-live="polite"]', { hasText: `Moved ${a.Name} to slot 9` }))
      .toHaveCount(1, { timeout: 5000 });
    await expect.poll(() => savedSlotNames(page, 0))
      .toEqual([null, null, null, null, null, null, null, null, [a.Name]]);
  });

  test('dragging a slot onto a filled slot swaps them, collections included', async ({ page }) => {
    const [a, b, c] = tags;
    const panel = await openPanel(page, [[[a], null, null, null, [b, c]]]);

    // Under the pointer, the target says what letting go would do.
    await pickUp(page, tile(panel, 0));
    await hoverOver(page, tile(panel, 4));
    await expect(cell(panel, 4).locator('[data-quick-slot-drop-hint]')).toHaveText('Swap');
    await expect(tile(panel, 0)).toHaveClass(/opacity-35/);
    await page.mouse.up();

    await expect(panel.locator('[data-quick-slot-drop-hint]:visible')).toHaveCount(0);
    await expect(panel.locator('button[data-quick-slot="0"]')).toHaveAttribute('aria-expanded', 'false');
    await expect(panel.locator('button[data-quick-slot="4"]')).toContainText(a.Name);
    await expect.poll(() => savedSlotNames(page, 0))
      .toEqual([[b.Name, c.Name], null, null, null, [a.Name], null, null, null, null]);
  });

  test('a drag survives the pointer events some browsers send while dragging', async ({ page }) => {
    const [a, b] = tags;
    const panel = await openPanel(page, [[[a], null, null, null, [b]]]);

    await pickUp(page, tile(panel, 0));
    await hoverOver(page, tile(panel, 4));
    await expect(cell(panel, 4).locator('[data-quick-slot-drop-hint]')).toHaveText('Swap');
    // Chromium and Firefox on macOS keep sending pointer moves during a native drag.
    await page.evaluate(() => {
      for (let i = 0; i < 3; i++) {
        window.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, clientX: 10 + i, clientY: 10 }));
      }
    });
    await expect(tile(panel, 0)).toHaveClass(/opacity-35/);
    await expect(panel.locator('[data-quick-tab="1"]')).toHaveClass(/outline-dashed/);
    await hoverOver(page, tile(panel, 4));
    await page.mouse.up();

    await expect(panel.locator('button[data-quick-slot="4"]')).toContainText(a.Name);
  });

  test('dropping a slot on another panel tab puts it in that panel\'s first free slot', async ({ page }) => {
    const [a, b] = tags;
    const panel = await openPanel(page, [[[a]], [[b]]]);

    await tile(panel, 0).dragTo(panel.locator('[data-quick-tab="1"]'));

    await expect(panel.locator('[data-quick-slot-empty="0"]')).toBeVisible();
    await expect.poll(() => savedSlotNames(page, 1))
      .toEqual([[b.Name], [a.Name], null, null, null, null, null, null, null]);
    // The open panel stays where it was.
    await expect(panel.locator('[data-quick-tab="0"]')).toHaveAttribute('aria-selected', 'true');
  });

  test('dropping a slot on a full panel tab swaps it with that panel\'s last slot', async ({ page }) => {
    const [a, b, c, d] = tags;
    const full: Slots = [[b], [b], [b], [b], [b], [b], [b], [c], [d]];
    const panel = await openPanel(page, [[[a]], [], full]);

    await pickUp(page, tile(panel, 0));
    await hoverOver(page, panel.locator('[data-quick-tab="2"]'));
    await expect(panel.locator('[data-quick-tab="2"] [data-quick-tab-drop-preview]')).toHaveText('⇄ slot 9');
    await page.mouse.up();

    await expect(panel.locator('button[data-quick-slot="0"]')).toContainText(d.Name);
    await expect.poll(async () => (await savedSlotNames(page, 2))[8]).toEqual([a.Name]);
  });

  test('holding a slot over a panel tab opens that panel to drop on a chosen slot', async ({ page }) => {
    const [a, b] = tags;
    const panel = await openPanel(page, [[[a]], [null, null, null, null, [b]]]);

    await pickUp(page, tile(panel, 0));
    await hoverOver(page, panel.locator('[data-quick-tab="1"]'));
    // Held over the tab, the panel opens.
    await expect(panel.locator('[data-quick-tab="1"]')).toHaveAttribute('aria-selected', 'true');
    await hoverOver(page, tile(panel, 4));
    await page.mouse.up();

    await expect(panel.locator('button[data-quick-slot="4"]')).toContainText(a.Name);
    await expect.poll(() => savedSlotNames(page, 0))
      .toEqual([[b.Name], null, null, null, null, null, null, null, null]);
    await expect.poll(async () => (await savedSlotNames(page, 1))[4]).toEqual([a.Name]);
  });

  test('Alt + arrows move a slot and focus follows it', async ({ page }) => {
    const [a, b] = tags;
    const panel = await openPanel(page, [[[a], null, null, [b]]]);

    // Slot 1 sits bottom left; up is slot 4, which holds b, so they trade places.
    await panel.locator('button[data-quick-slot="0"]').focus();
    await page.keyboard.press('Alt+ArrowUp');
    await expect(panel.locator('button[data-quick-slot="3"]')).toContainText(a.Name);
    await expect(panel.locator('button[data-quick-slot="3"]')).toBeFocused();
    await expect(panel.locator('button[data-quick-slot="0"]')).toContainText(b.Name);

    // Held mid-panel, it moves one slot, not one per repeat, and the viewer stays open.
    await page.keyboard.down('Alt');
    for (let i = 0; i < 4; i++) await page.keyboard.down('ArrowRight');
    await page.keyboard.up('ArrowRight');
    await page.keyboard.up('Alt');
    await expect(panel.locator('button[data-quick-slot="4"]')).toBeFocused();
    await expect(panel.locator('button[data-quick-slot="4"]')).toContainText(a.Name);
    await expect(panel.locator('[data-quick-slot-empty="5"]')).toBeVisible();
    await expect.poll(() => savedSlotNames(page, 0))
      .toEqual([[b.Name], null, null, null, [a.Name], null, null, null, null]);

    // At the left edge there is nowhere to move, so Alt + Left stays the browser's Back (which
    // closes the viewer); the slot does not cancel it.
    await page.evaluate(() => window.addEventListener('keydown', e => {
      if (e.key === 'ArrowLeft') (window as any).__lastAltLeftPrevented = e.defaultPrevented;
    }));
    await panel.locator('button[data-quick-slot="0"]').focus();
    await page.keyboard.press('Alt+ArrowLeft');
    expect(await page.evaluate(() => (window as any).__lastAltLeftPrevented)).toBe(false);
  });

  test('the slot editor moves a slot without dragging, to a slot or another panel', async ({ page }) => {
    const [a, b] = tags;
    const panel = await openPanel(page, [[[a], null, null, null, [b]]]);

    await panel.getByRole('button', { name: 'Add tags to slot 1' }).click();
    const editor = panel.getByRole('group', { name: 'Edit slot 1' });
    await expect(editor.getByRole('button', { name: 'Slot 1, this slot' })).toBeDisabled();
    await editor.getByRole('button', { name: 'Swap with slot 5' }).click();
    await expect(editor).toBeHidden();
    await expect(panel.locator('button[data-quick-slot="4"]')).toContainText(a.Name);
    await expect(panel.locator('button[data-quick-slot="0"]')).toContainText(b.Name);
    await expect(panel.getByRole('button', { name: 'Add tags to slot 5' })).toBeFocused();

    await panel.getByRole('button', { name: 'Add tags to slot 5' }).click();
    await panel.getByRole('group', { name: 'Edit slot 5' })
      .getByRole('button', { name: 'Move to QUICK 3, slot 1' }).click();
    await expect(panel.locator('[data-quick-slot-empty="4"]')).toBeFocused();
    await expect.poll(async () => (await savedSlotNames(page, 2))[0]).toEqual([a.Name]);
  });

  test('Alt + a digit neither moves a slot nor tags the image', async ({ page }) => {
    const [a, b] = tags;
    const panel = await openPanel(page, [[[a], [b]]]);

    await panel.locator('button[data-quick-slot="0"]').focus();
    await page.keyboard.press('Alt+Digit2');
    // A negative: give any tag write time to land before reading the image's tags.
    await page.waitForTimeout(500);
    const tagNames = await page.evaluate(async (id: number) => {
      const res = await fetch(`/v1/resource?id=${id}`, { headers: { Accept: 'application/json' } });
      return ((await res.json()).Tags ?? []).map((t: any) => t.Name);
    }, resourceIds[0]);
    expect(tagNames).not.toContain(b.Name);
    await expect(panel.locator('button[data-quick-slot="0"]')).toContainText(a.Name);
  });
});
