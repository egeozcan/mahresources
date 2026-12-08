/**
 * Relations UX, long user-authored names: every relation surface keeps a long
 * unbroken name inside its own container at 320px (the page clips overflow-x,
 * so a document-width check alone cannot see it), and the shared confirm dialog
 * keeps its buttons on screen when the message is long.
 * Plan: docs/plans/2026-12-08-relations-ux.md (R2-1, R2-2).
 */
import { test, expect } from '../../fixtures/base.fixture';
import { confirmDialog, dismissConfirm } from '../../helpers/confirm-dialog';
import { overflowingBoxes, expectActionable } from '../../helpers/relations-ux';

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

  // [name, url, the row or card under test: asserted visible before measuring]
  const pages: Array<[string, () => string, string]> = [
    ['relation type list', () => `/relationTypes?FromCategory=${ids.fromCat}`, 'article.relation-type-card'],
    ['relation type detail', () => `/relationType?id=${ids.typeId}`, 'main .relation-line'],
    ['relation type edit form', () => `/relationType/edit?id=${ids.typeId}`, 'form'],
    ['relation detail', () => `/relation?id=${ids.relId}`, 'h2.relation-sentence .relation-line'],
    ['relation edit form', () => `/relation/edit?id=${ids.relId}`, 'form'],
    ['relation create form with an uncategorised group', () => `/relation/new?FromGroupId=${ids.nocat}`, 'form'],
    ['relations list', () => `/relations?FromGroupId=${ids.from}`, 'li.relation-row'],
    ['group page panel', () => `/group?id=${ids.from}`, 'details#relations li.relation-row'],
  ];
  for (const [name, url, subject] of pages) {
    test(`${name}: no box is laid out wider than its container at 320px`, async ({ page }) => {
      await page.setViewportSize({ width: 320, height: 800 });
      await page.goto(url());
      await page.locator('main, body').first().waitFor();
      if (name === 'group page panel') {
        // The panel may already be open; toggling it would close it before measuring.
        const panel = page.locator('details#relations');
        if (!(await panel.evaluate((el) => (el as HTMLDetailsElement).open))) await panel.locator('> summary').click();
      }
      await expect(page.locator(subject).first(), `${name}: the surface under test is on the page`).toBeVisible();
      if (name === 'relation detail') {
        // The Type pill and the reverse sentence live in the sidebar, which is a closed disclosure at 320px.
        const disclosure = page.locator('#sidebar-disclosure');
        if (!(await disclosure.evaluate((el) => (el as HTMLDetailsElement).open))) await disclosure.locator('> summary').click();
        const typeBlock = page.locator('h2.sidebar-group-title', { hasText: /^\s*Type\s*$/ }).locator('xpath=..');
        const reverseBlock = page.locator('h2.sidebar-group-title', { hasText: /^\s*Reverse row\s*$/ }).locator('xpath=..');
        await expect(typeBlock.locator('a.card-badge--relation')).toBeVisible();
        await expect(reverseBlock.locator('.relation-line')).toBeVisible();
        await expectActionable(typeBlock.locator('a.card-badge--relation'));
        await expectActionable(reverseBlock.getByRole('link', { name: 'Open reverse relation' }));
      }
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

  test('a keyboard reader can scroll a long warning to its end; initial focus stays on Cancel (320x700)', async ({ page, apiClient }) => {
    await page.setViewportSize({ width: 320, height: 700 });
    const cat = (await apiClient.createCategory(`Ck ${Date.now()}`)).ID;
    const t = await apiClient.createRelationType({ name: ('wordy '.repeat(400)).trim(), fromCategoryId: cat, toCategoryId: cat });
    await page.goto(`/relationType?id=${t.ID}`);
    await page.locator('section.title input[type="submit"][value="Delete"]').first().click();
    const dialog = confirmDialog(page);
    await expect(dialog).toBeVisible();
    const region = dialog.locator('[data-confirm-scroll]');
    await expect(region).toHaveAttribute('tabindex', '0');
    await expect(region).toHaveAttribute('role', 'region');
    await expect(region).toHaveAccessibleName(/./);
    // The region is a tab stop only while the message overflows, and the dialog's own
    // ResizeObserver decides that on every layout change. Tab only once the layout has
    // stopped moving: the same overflowing geometry on two consecutive frames, with the
    // tab stop still there.
    await expect.poll(() => region.evaluate((el) => new Promise<boolean>((resolve) => {
      const read = () => `${el.scrollHeight}x${el.clientHeight}x${el.getAttribute('tabindex')}`;
      const first = read();
      requestAnimationFrame(() => requestAnimationFrame(() => resolve(read() === first && el.scrollHeight > el.clientHeight + 1 && el.getAttribute('tabindex') === '0')));
    }))).toBe(true);
    await expect(dialog.getByRole('button').first()).toBeFocused();
    // Cancel -> Confirm -> the scroll region.
    await page.keyboard.press('Tab');
    await expect(dialog.getByRole('button').nth(1)).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(region).toBeFocused();
    expect(await region.evaluate((el) => el.scrollTop)).toBe(0);
    await expect(region).toHaveCSS('box-shadow', /rgb/);
    // Forced colours remove the inset box-shadow ring, so the outline is the only indicator.
    // It must be painted (not none, 2px or more) and sit inside the region's own box, or the
    // dialog's overflow clipping hides it.
    await page.emulateMedia({ forcedColors: 'active' });
    const outline = await region.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { style: cs.outlineStyle, width: parseFloat(cs.outlineWidth), offset: parseFloat(cs.outlineOffset) };
    });
    expect(outline.style).not.toBe('none');
    expect(outline.width).toBeGreaterThanOrEqual(2);
    expect(outline.offset).toBeLessThan(0);
    await page.emulateMedia({ forcedColors: 'none' });
    // PageDown scrolls with an animation, so read the position by polling rather than
    // assuming it moved by the time the key press returns.
    await expect.poll(async () => {
      await page.keyboard.press('PageDown');
      return region.evaluate((el) => el.scrollTop + el.clientHeight >= el.scrollHeight - 1);
    }, { timeout: 20000, intervals: [50] }).toBe(true);
    await expect(region).toBeFocused();
    // Focus is still contained.
    await page.keyboard.press('Tab');
    await expect(dialog.getByRole('button').first()).toBeFocused();
    await dismissConfirm(page);
  });

  test('a short message adds no tab stop', async ({ page, apiClient }) => {
    await page.setViewportSize({ width: 1024, height: 800 });
    const cat = (await apiClient.createCategory(`Cs ${Date.now()}`)).ID;
    const t = await apiClient.createRelationType({ name: `short-${Date.now()}`, fromCategoryId: cat, toCategoryId: cat });
    await page.goto(`/relationType?id=${t.ID}`);
    await page.locator('section.title input[type="submit"][value="Delete"]').first().click();
    const dialog = confirmDialog(page);
    await expect(dialog).toBeVisible();
    const region = dialog.locator('[data-confirm-scroll]');
    await expect(region).not.toHaveAttribute('tabindex', /.*/);
    await expect(region).not.toHaveAttribute('role', /.*/);
    await page.keyboard.press('Tab');
    await expect(dialog.getByRole('button').nth(1)).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(dialog.getByRole('button').first()).toBeFocused();
    await dismissConfirm(page);
  });
});
