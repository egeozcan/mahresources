import { test, expect } from '../../fixtures/base.fixture';
import { expectComponentNoViolations } from '../../helpers/accessibility/axe-helper';
import { uniqueAssetFile } from '../../helpers/unique-upload';
import path from 'path';

// Naming quick tags: a collection (a slot of two or more tags) can be named in its slot editor,
// and its tile then shows the name instead of its tags. A QUICK panel can be renamed, and its tab
// then shows the name instead of QUICK N.

type Tag = { ID: number; Name: string };
type Slots = Array<Array<Tag> | null>;

test.describe('Quick-tag names', () => {
  // Quick tags are one server-side setting shared by every test.
  test.describe.configure({ mode: 'serial' });
  test.use({ viewport: { width: 1280, height: 1400 } });

  let categoryId: number;
  let ownerGroupId: number;
  let resourceId: number;
  const runId = Date.now() + Math.floor(Math.random() * 100000);
  const tags: Tag[] = [];

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`SlotName Category ${runId}`, 'Quick-tag name tests')).ID;
    const owner = await apiClient.createGroup({ name: `SlotName Owner ${runId}`, categoryId });
    ownerGroupId = owner.ID;
    resourceId = (await apiClient.createResource({
      filePath: uniqueAssetFile(path.join(__dirname, '../../test-assets/sample-image-29.png')),
      name: `SlotName Image ${runId}`,
      ownerId: ownerGroupId,
    })).ID;
    for (const name of ['Alpha', 'Bravo', 'Charlie']) {
      tags.push(await apiClient.createTag(`SlotName${name}-${runId}`));
    }
  });

  test.afterAll(async ({ apiClient }) => {
    if (resourceId) await apiClient.deleteResource(resourceId).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
    for (const t of tags) await apiClient.deleteTag(t.ID).catch(() => {});
  });

  const toSaved = (slots: Slots) =>
    Array(9).fill(null).map((_, i) => (slots[i] ? slots[i]!.map(t => ({ id: t.ID, name: t.Name })) : null));

  async function openPanel(page: any, panels: Slots[], extra: Record<string, unknown> = {}) {
    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');
    const quickSlots = [0, 1, 2, 3].map(i => toSaved(panels[i] ?? []));
    await page.evaluate(async (value: unknown) => {
      await fetch('/v1/account/settings/quickTags', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ value }),
      });
    }, { version: 3, quickSlots, recentTags: Array(9).fill(null), ...extra });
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
    return { lightbox, panel };
  }

  async function savedQuickTags(page: any) {
    return page.evaluate(async () => {
      const res = await fetch('/v1/account/settings');
      return (await res.json())?.quickTags ?? {};
    });
  }

  test('a named collection shows its name on the tile and in its drawer', async ({ page }) => {
    const [a, b] = tags;
    const { panel } = await openPanel(page, [[[a, b]]]);
    const slot = panel.locator('button[data-quick-slot="0"]');

    await panel.locator('[data-quick-slot-add="0"]').click();
    const nameField = panel.getByLabel('Name', { exact: true });
    await expect(nameField).toBeVisible();
    await nameField.fill('Portraits');
    await page.keyboard.press('Escape');
    await expect(panel.locator('[data-slot-editor]')).toHaveCount(0);

    await expect(slot).toContainText('Portraits');
    await expect(slot).not.toContainText(a.Name);
    await expect(slot).toHaveAttribute('aria-label', `Collection Portraits: ${a.Name}, ${b.Name}`);
    await expect(slot).toHaveAttribute('title', `Portraits: ${a.Name}, ${b.Name}`);
    await expect.poll(async () => (await savedQuickTags(page)).slotNames?.[0]?.[0]).toBe('Portraits');

    await slot.click();
    const drawer = panel.locator('[data-collection-drawer]');
    await expect(drawer.locator('[data-collection-name]')).toHaveText('Portraits');
    await expect(drawer).toHaveAttribute('aria-label', 'Portraits, slot 1 tags');

    // The name stays after a reload, read back from what was saved.
    await page.reload();
    await page.waitForLoadState('load');
    await page.locator('[data-lightbox-item]').first().click();
    await page.keyboard.press('t');
    await expect(page.locator('[data-quick-tag-panel] button[data-quick-slot="0"]')).toContainText('Portraits');
  });

  test('a single-tag slot offers no name until it becomes a collection', async ({ page }) => {
    const [a, b] = tags;
    const { panel } = await openPanel(page, [[[a]]]);

    await panel.locator('[data-quick-slot-add="0"]').click();
    const editor = panel.locator('[data-slot-editor]');
    await expect(editor.getByLabel('Name', { exact: true })).toBeHidden();

    await editor.getByRole('combobox').fill(b.Name);
    await page.locator('#quick-tag-slot-listbox [role="option"]', { hasText: b.Name }).first().click();
    await expect(editor.getByLabel('Name', { exact: true })).toBeVisible();
  });

  test('the Name field follows a name dropped with the slot\'s tags', async ({ page }) => {
    const [a, b] = tags;
    const { panel } = await openPanel(page, [[[a, b]]], { slotNames: [['Portraits']] });
    await panel.locator('[data-quick-slot-add="0"]').click();
    const editor = panel.locator('[data-slot-editor]');
    const nameField = editor.getByLabel('Name', { exact: true });
    await expect(nameField).toHaveValue('Portraits');

    await editor.getByRole('button', { name: `Remove ${a.Name} from slot` }).click();
    await editor.getByRole('button', { name: `Remove ${b.Name} from slot` }).click();
    // Picked with Enter: a mouse pick into a slot just emptied lands its click outside the editor and
    // closes it (on master too), which is not what this test is about.
    for (const t of [a, b]) {
      await editor.getByRole('combobox').fill(t.Name);
      await expect(page.locator('#quick-tag-slot-listbox [role="option"]', { hasText: t.Name }).first()).toBeVisible();
      await page.keyboard.press('Enter');
      await expect(editor.getByRole('button', { name: `Remove ${t.Name} from slot` })).toBeVisible();
    }
    await expect(nameField).toBeVisible();
    await expect(nameField).toHaveValue('');
  });

  test('a renamed panel shows its name on its tab', async ({ page }) => {
    const [a] = tags;
    const { lightbox, panel } = await openPanel(page, [[[a]]]);
    const tab = panel.locator('[data-quick-tab="0"]');
    await expect(tab).toContainText('QUICK 1');
    await expect(panel.getByRole('tabpanel')).toHaveAttribute('aria-label', 'QUICK 1');

    await panel.getByRole('button', { name: 'Rename QUICK 1' }).click();
    const field = panel.getByRole('textbox', { name: 'Name of panel QUICK 1' });
    await expect(field).toBeFocused();
    // Letters and digits typed here are text, not quick-tag shortcuts (1 would tag the image,
    // X would switch panels).
    await page.keyboard.type('Box 1 x');
    await page.keyboard.press('Enter');

    await expect(tab).toContainText('Box 1 x');
    await expect(tab).not.toContainText('QUICK 1');
    await expect(panel.getByRole('tabpanel')).toHaveAttribute('aria-label', 'Box 1 x');
    await expect(panel.getByRole('button', { name: 'Rename Box 1 x' })).toBeFocused();
    await expect(tab).toHaveAttribute('aria-selected', 'true');
    await expect(panel.locator('button[data-quick-slot="0"]')).toHaveAttribute('aria-label', `Add ${a.Name}`);
    await expect.poll(async () => (await savedQuickTags(page)).panelNames?.[0]).toBe('Box 1 x');

    // Escape abandons an edit and leaves the viewer open.
    await panel.getByRole('button', { name: 'Rename Box 1 x' }).click();
    await expect(panel.getByRole('textbox', { name: 'Name of panel QUICK 1' })).toBeFocused();
    await page.keyboard.type('zzz');
    await page.keyboard.press('Escape');
    await expect(lightbox).toBeVisible();
    await expect(tab).toContainText('Box 1 x');

    // RECENT has no Rename button; focus on it moves to the RECENT tab, not out of the panel.
    await expect(panel.getByRole('button', { name: 'Rename Box 1 x' })).toBeFocused();
    await page.keyboard.press('b');
    await expect(panel.locator('[data-quick-tab="4"]')).toBeFocused();
    await page.keyboard.press('z');
    await panel.getByRole('button', { name: 'Rename Box 1 x' }).focus();

    // A held Enter saves once and does not reopen the field.
    await panel.getByRole('button', { name: 'Rename Box 1 x' }).click();
    await expect(panel.getByRole('textbox', { name: 'Name of panel QUICK 1' })).toBeFocused();
    await page.keyboard.down('Enter');
    await page.keyboard.down('Enter');
    await page.keyboard.up('Enter');
    await expect(panel.getByRole('button', { name: 'Rename Box 1 x' })).toBeFocused();

    // A blank name brings QUICK 1 back.
    await expect(panel.getByRole('button', { name: 'Rename Box 1 x' })).toBeFocused();
    await panel.getByRole('button', { name: 'Rename Box 1 x' }).click();
    await expect(panel.getByRole('textbox', { name: 'Name of panel QUICK 1' })).toBeFocused();
    await page.keyboard.press('ControlOrMeta+a');
    await page.keyboard.press('Backspace');
    await page.keyboard.press('Enter');
    await expect(tab).toContainText('QUICK 1');
    await expect.poll(async () => (await savedQuickTags(page)).panelNames?.[0]).toBeNull();
  });

  test('the slot editor offers panels by their names', async ({ page }) => {
    const [a, b] = tags;
    const { panel } = await openPanel(page, [[[a, b]]], { panelNames: [null, 'People'] });
    await expect(panel.locator('[data-quick-tab="1"]')).toContainText('People');

    await panel.locator('[data-quick-slot-add="0"]').click();
    await expect(panel.locator('[data-slot-move-panel="1"]')).toHaveText('People');
  });

  // Scoped to the naming controls: the panel as a whole has older stone-500 contrast findings
  // ("No tags yet", "click to assign") that this feature does not touch.
  test('naming controls pass axe', async ({ page }) => {
    const [a, b] = tags;
    const { panel } = await openPanel(page, [[[a, b]]], { slotNames: [['Portraits']] });
    await expect(panel.locator('button[data-quick-slot="0"]')).toContainText('Portraits');
    // Mid slide-in the panel is still fading, and axe would measure the fade.
    await panel.evaluate((el: HTMLElement) =>
      Promise.allSettled(el.getAnimations({ subtree: true }).map(a => a.finished)));
    await expectComponentNoViolations(page, '[data-panel-name]');
    await panel.locator('[data-quick-slot-add="0"]').click();
    await expect(panel.getByLabel('Name', { exact: true })).toHaveValue('Portraits');
    await expectComponentNoViolations(page, '[data-slot-name]');
    await page.keyboard.press('Escape');
    await panel.getByRole('button', { name: 'Rename QUICK 1' }).click();
    await expect(panel.locator('[data-panel-name-input]')).toBeFocused();
    await expectComponentNoViolations(page, '[data-panel-name]');
  });
});
