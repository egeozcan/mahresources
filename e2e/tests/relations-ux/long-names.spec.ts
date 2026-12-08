/**
 * Relations UX, long user-authored names: every relation surface keeps a long
 * unbroken name inside its own container at 320px (the page clips overflow-x,
 * so a document-width check alone cannot see it), and the shared confirm dialog
 * keeps its buttons on screen when the message is long.
 * Plan: docs/plans/2026-12-08-relations-ux.md (R2-1, R2-2).
 */
import { test, expect } from '../../fixtures/base.fixture';
import { confirmDialog, dismissConfirm } from '../../helpers/confirm-dialog';
import { overflowingBoxes } from '../../helpers/relations-ux';

const LONG = 'W'.repeat(192);

test.describe('Long names stay inside their containers', () => {
  let ids: { fromCat: number; toCat: number; typeId: number; relId: number; revId: number; from: number; to: number; nocat: number };
  test.beforeAll(async ({ apiClient, request }) => {
    const stamp = Math.random().toString(36).slice(2, 6);
    const fromCat = (await apiClient.createCategory(`${LONG}F${stamp}`)).ID;
    const toCat = (await apiClient.createCategory(`${LONG}T${stamp}`)).ID;
    const from = (await apiClient.createGroup({ name: `${LONG}a${stamp}`, categoryId: fromCat })).ID;
    const to = (await apiClient.createGroup({ name: `${LONG}b${stamp}`, categoryId: toCat })).ID;
    const t = await apiClient.createRelationType({ name: `${LONG}t${stamp}`, fromCategoryId: fromCat, toCategoryId: toCat, reverseName: `${LONG}r${stamp}` });
    const rel = await apiClient.createRelation({ fromGroupId: from, toGroupId: to, relationTypeId: t.ID });
    const rev = (await (await request.get(`/relations.json?FromGroupId=${to}&ToGroupId=${from}`)).json()).relations[0].ID as number;
    const nocat = (await (await request.post('/v1/group', { form: { name: `${LONG}n${stamp}` } })).json()).ID as number;
    ids = { fromCat, toCat, typeId: t.ID, relId: rel.ID, revId: rev, from, to, nocat };
  });

  const pages: Array<[string, () => string]> = [
    ['relation type list', () => `/relationTypes?FromCategory=${ids.fromCat}`],
    ['relation type detail', () => `/relationType?id=${ids.typeId}`],
    ['relation type edit form', () => `/relationType/edit?id=${ids.typeId}`],
    ['relation detail', () => `/relation?id=${ids.relId}`],
    ['relation edit form', () => `/relation/edit?id=${ids.relId}`],
    ['relation create form with an uncategorised group', () => `/relation/new?FromGroupId=${ids.nocat}`],
    ['relations list', () => `/relations?FromGroupId=${ids.from}`],
    ['group page panel', () => `/group?id=${ids.from}`],
  ];
  for (const [name, url] of pages) {
    test(`${name}: no box is laid out wider than its container at 320px`, async ({ page }) => {
      await page.setViewportSize({ width: 320, height: 800 });
      await page.goto(url());
      await page.locator('main, body').first().waitFor();
      if (name === 'group page panel') await page.locator('details#relations > summary').click();
      expect(await overflowingBoxes(page)).toEqual([]);
    });
  }
});

test.describe('Confirm dialog with a long message', () => {
  test('a long wrapped message scrolls inside the dialog and keeps both buttons on screen (320x700)', async ({ page, apiClient }) => {
    await page.setViewportSize({ width: 320, height: 700 });
    const cat = (await apiClient.createCategory(`Cd ${Date.now()}`)).ID;
    const name = ('wordy '.repeat(400)).trim();
    const t = await apiClient.createRelationType({ name, fromCategoryId: cat, toCategoryId: cat });
    await page.goto(`/relationType?id=${t.ID}`);
    await page.locator('section.title input[type="submit"][value="Delete"]').first().click();
    const dialog = confirmDialog(page);
    await expect(dialog).toBeVisible();
    const box = (await dialog.boundingBox())!;
    expect(box.y).toBeGreaterThanOrEqual(0);
    expect(box.y + box.height).toBeLessThanOrEqual(700);
    for (const b of await dialog.getByRole('button').all()) {
      await expect(b).toBeInViewport({ ratio: 1 });
      await b.click({ trial: true });
    }
    await dismissConfirm(page);
  });

  test('a long unbroken token wraps inside the dialog instead of being clipped', async ({ page, apiClient }) => {
    await page.setViewportSize({ width: 320, height: 700 });
    const cat = (await apiClient.createCategory(`Cu ${Date.now()}`)).ID;
    const t = await apiClient.createRelationType({ name: 'U'.repeat(250), fromCategoryId: cat, toCategoryId: cat });
    await page.goto(`/relationType?id=${t.ID}`);
    await page.locator('section.title input[type="submit"][value="Delete"]').first().click();
    const dialog = confirmDialog(page);
    await expect(dialog).toBeVisible();
    const msg = dialog.locator('#confirm-dialog-message');
    expect(await msg.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
    const title = dialog.locator('#confirm-dialog-title');
    expect(await title.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
    for (const b of await dialog.getByRole('button').all()) await expect(b).toBeInViewport({ ratio: 1 });
    await dismissConfirm(page);
  });
});
