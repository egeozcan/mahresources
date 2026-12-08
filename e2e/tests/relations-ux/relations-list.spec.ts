/**
 * Relations UX, /relations: rows are sentences with Details, Edit and Delete,
 * and every action returns to the same filtered page.
 * Plan: docs/plans/2026-12-08-relations-ux.md (Design 5, R6).
 */
import { test, expect } from '../../fixtures/base.fixture';
import { acceptConfirm, dismissConfirm } from '../../helpers/confirm-dialog';
import { seedAlice, expectNamesStartWithVisibleText, editRelationText, reverseRowId, expectFocusRingUnclipped, expectActionable, setShowDescriptions, expectControlsBreakpoint, expectTextPainted, holdMainBundle, pressAtCentre, saveShowDescriptionsOff, clearSavedSettings, type AliceSeed } from '../../helpers/relations-ux';

const row = (page: import('@playwright/test').Page, id: number) =>
  page.locator('ul.relation-list > li.relation-row').filter({ has: page.locator(`a[href="/relation?id=${id}"]`) }).first();

test.describe('Relations list', () => {
  let s: AliceSeed;
  test.beforeAll(async ({ apiClient }) => { s = await seedAlice(apiClient); });

  test('each row is a linked sentence with its Name, description and actions', async ({ page }) => {
    await page.goto(`/relations?FromGroupId=${s.alice}`);
    const list = page.locator('ul.relation-list');
    await expect(list).toHaveAttribute('role', 'list');
    const rows = list.locator('> li.relation-row.relation-card');
    await expect(rows).toHaveCount(3);
    const worksAt = row(page, s.rel.worksAt);
    await expect(worksAt.locator('.relation-line__side[data-side="from"] a')).toHaveAttribute('href', `/group?id=${s.alice}`);
    await expect(worksAt.locator('.relation-line__side[data-side="to"] a')).toHaveAttribute('href', `/group?id=${s.acme}`);
    await expect(worksAt.locator('a.card-badge--relation')).toHaveAttribute('href', /^\/relationType\?id=\d+$/);
    await expect(worksAt).toContainText('Since 2021, robotics division');
    await expect(worksAt.locator('.relation-row__paired')).toContainText(`paired with: ${s.types.employs}`);
    // From precedes To in the DOM.
    const order = await worksAt.locator('.relation-line__side').evaluateAll((els) => els.map((e) => e.getAttribute('data-side')));
    expect(order).toEqual(['from', 'to']);
    // One-way rows have no paired line.
    await expect(row(page, s.rel.knowsBob).locator('.relation-row__paired')).toHaveCount(0);
  });

  test('a named relation shows its Name as a link to the relation', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    await page.goto(`/relations?FromGroupId=${x.cara}`);
    const r = row(page, x.rel.caraKnows);
    await expect(r.getByRole('link', { name: 'College friends', exact: true })).toHaveAttribute('href', `/relation?id=${x.rel.caraKnows}`);
    await expect(r).toContainText('Met at KTH');
  });

  test('the orientation sentence appears only when a row has a reverse row', async ({ page }) => {
    const text = 'A relation and its reverse are listed as separate rows when both match the current filters.';
    await page.goto(`/relations?FromGroupId=${s.alice}`);
    await expect(page.locator('p.relation-list-note')).toHaveText(text);
    // The note comes before the list and is not a live region.
    await expect(page.locator('p.relation-list-note')).not.toHaveAttribute('role', /.+/);
    // `knows` has no reverse type: nothing to orient.
    await page.goto(`/relations?FromGroupId=${s.cara}`);
    await expect(page.locator('ul.relation-list > li')).toHaveCount(1);
    await expect(page.locator('p.relation-list-note')).toHaveCount(0);
  });

  test('control names start with their visible text and name the sentence', async ({ page }) => {
    await page.goto(`/relations?FromGroupId=${s.alice}`);
    const r = row(page, s.rel.worksAt);
    const controls = r.locator('.relation-row__controls').locator('a, input[type="submit"]');
    expect(await expectNamesStartWithVisibleText(controls)).toBe(3);
    const sentence = `${s.names.alice} ${s.types.worksAt} ${s.names.acme}`;
    await expect(r.getByRole('link', { name: /^Details/ })).toHaveAccessibleName(`Details relation: ${sentence}`);
    await expect(r.locator('input[type="submit"]')).toHaveAccessibleName(`Delete relation: ${sentence}`);
  });

  test('Edit and Save return to the same filtered page', async ({ page }) => {
    const url = `/relations?FromGroupId=${s.alice}&GroupRelationTypeId=0`;
    await page.goto(url);
    await row(page, s.rel.knowsBob).getByRole('link', { name: /^Edit/ }).click();
    await expect(page).toHaveURL(/\/relation\/edit\?id=\d+&redirect=/);
    await page.getByRole('textbox', { name: 'Name', exact: true }).fill('Listed edit');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/relations\\?FromGroupId=${s.alice}&GroupRelationTypeId=0$`));
    await expect(row(page, s.rel.knowsBob)).toContainText('Listed edit');
  });

  test('Delete confirms with the reverse named, and returns to the filtered page', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    await page.goto(`/relations?FromGroupId=${x.alice}`);
    const r = row(page, x.rel.worksAt);
    await r.locator('input[type="submit"]').click();
    expect(await dismissConfirm(page)).toBe(`Delete "${x.names.alice} ${x.types.worksAt} ${x.names.acme}"? This also deletes its reverse, "${x.names.acme} ${x.types.employs} ${x.names.alice}".`);
    await r.locator('input[type="submit"]').click();
    await acceptConfirm(page);
    await expect(page).toHaveURL(new RegExp(`/relations\\?FromGroupId=${x.alice}$`));
    await expect(page.locator('ul.relation-list > li')).toHaveCount(2);
  });

  test('with descriptions saved as off, a held bundle shows no reverse description and no description separator', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    const reverse = await reverseRowId(page.request, x.alice, x.acme);
    await editRelationText(page.request, reverse, { name: 'Employment', description: 'Full time' });
    await editRelationText(page.request, x.rel.worksAt, { name: 'Tenure' });
    await saveShowDescriptionsOff(page);
    try {
      const release = await holdMainBundle(page);
      await page.goto(`/relations?FromGroupId=${x.alice}`, { waitUntil: 'commit' });
      const r = row(page, x.rel.worksAt);
      const link = r.locator('.relation-row__paired a');
      await expect(link).toBeVisible();
      await expect(r.locator('.relation-row__reverse-text')).toContainText('Employment', { useInnerText: true });
      await expect(r.locator('.relation-row__reverse-text')).not.toContainText('Full time', { useInnerText: true });
      await expect(r.locator('.relation-row__reverse-text span[x-show]')).toBeHidden();
      await expect(r.locator('.relation-row__text span[x-show]')).toBeHidden();
      release();
      await page.waitForLoadState('load');
      await expect(r.locator('.relation-row__reverse-text')).not.toContainText('Full time', { useInnerText: true });
      await expect(link).toBeVisible();
    } finally {
      await clearSavedSettings(page);
    }
  });

  test('row Delete is disabled until the bundle attaches: a click before it deletes nothing, Shift bypasses after it', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    const release = await holdMainBundle(page);
    await page.goto(`/relations?FromGroupId=${x.alice}`, { waitUntil: 'commit' });
    const del = row(page, x.rel.worksAt).locator('input[type="submit"]');
    await expect(del).toBeVisible();
    await expect(del).toBeDisabled();
    await expect(del).toHaveValue('Delete');
    expect(Number(await del.evaluate((e) => getComputedStyle(e).opacity))).toBeGreaterThanOrEqual(0.5);
    await pressAtCentre(page, del);
    await page.waitForTimeout(500);
    await expect(page).toHaveURL(new RegExp(`/relations\\?FromGroupId=${x.alice}$`));
    const reverse = await reverseRowId(page.request, x.alice, x.acme);
    const listed = ((await (await page.request.get(`/relations.json?FromGroupId=${x.alice}`)).json()).relations as Array<{ ID: number }>).map((r) => r.ID);
    expect(listed).toContain(x.rel.worksAt);
    expect(reverse).toBeGreaterThan(0);
    release();
    await expect(del).toBeEnabled();
    // confirmAction tracks Shift through document keydown. The key event is dispatched rather
    // than pressed: a real Shift held during a mouse click makes the browser open the
    // submission in a new window, which is the browser's behaviour and not the bypass.
    await page.evaluate(() => document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Shift' })));
    await del.click();
    await expect(row(page, x.rel.worksAt)).toHaveCount(0);
    await expect(page.locator('[role="alertdialog"]')).toBeHidden();
  });

  test.describe('without JavaScript', () => {
    test.use({ javaScriptEnabled: false });
    test('row Delete stays disabled and a click deletes nothing', async ({ page, apiClient }) => {
      const x = await seedAlice(apiClient);
      await page.goto(`/relations?FromGroupId=${x.alice}`);
      const del = row(page, x.rel.worksAt).locator('input[type="submit"]');
      await expect(del).toBeDisabled();
      await pressAtCentre(page, del);
      await page.waitForTimeout(500);
      await expect(page).toHaveURL(new RegExp(`/relations\\?FromGroupId=${x.alice}$`));
      const listed = ((await (await page.request.get(`/relations.json?FromGroupId=${x.alice}`)).json()).relations as Array<{ ID: number }>).map((r) => r.ID);
      expect(listed).toContain(x.rel.worksAt);
    });
  });

  test('deleting the only row on the last page goes to the previous page with the filter kept', async ({ page, apiClient }) => {
    const stamp = Date.now();
    const cat = (await apiClient.createCategory(`RUX Page ${stamp}`)).ID;
    const hub = (await apiClient.createGroup({ name: `Hub ${stamp}`, categoryId: cat })).ID;
    const t = await apiClient.createRelationType({ name: `pages ${stamp}`, fromCategoryId: cat, toCategoryId: cat });
    let last = 0;
    for (let i = 0; i < 51; i++) {
      const g = (await apiClient.createGroup({ name: `Spoke ${stamp} ${i}`, categoryId: cat })).ID;
      last = (await apiClient.createRelation({ fromGroupId: hub, toGroupId: g, relationTypeId: t.ID })).ID;
    }
    await page.goto(`/relations?GroupRelationTypeId=${t.ID}&page=2`);
    await expect(page.locator('ul.relation-list > li')).toHaveCount(1);
    await page.locator('ul.relation-list input[type="submit"]').click();
    await acceptConfirm(page);
    await expect(page).toHaveURL(new RegExp(`/relations\\?GroupRelationTypeId=${t.ID}&page=1$`));
    await expect(page.locator('ul.relation-list > li')).toHaveCount(50);
    void last;
  });

  test('deleting the only match shows the empty state on the same URL', async ({ page, apiClient }) => {
    const stamp = Date.now();
    const cat = (await apiClient.createCategory(`RUX One ${stamp}`)).ID;
    const a = (await apiClient.createGroup({ name: `One A ${stamp}`, categoryId: cat })).ID;
    const b = (await apiClient.createGroup({ name: `One B ${stamp}`, categoryId: cat })).ID;
    const t = await apiClient.createRelationType({ name: `only ${stamp}`, fromCategoryId: cat, toCategoryId: cat });
    await apiClient.createRelation({ fromGroupId: a, toGroupId: b, relationTypeId: t.ID });
    const url = `/relations?GroupRelationTypeId=${t.ID}`;
    await page.goto(url);
    await page.locator('ul.relation-list input[type="submit"]').click();
    await acceptConfirm(page);
    await expect(page).toHaveURL(new RegExp(`${url.replace('?', '\\?')}$`));
    await expect(page.locator('ul.relation-list')).toHaveCount(0);
    await expect(page.locator('.detail-empty')).toContainText('No relations match these filters.');
  });

  test('a reverse row with its own text shows it on the pair line and links to it', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    const reverse = await reverseRowId(page.request, x.alice, x.acme);
    await editRelationText(page.request, reverse, { name: 'Employment', description: 'Full time' });
    await page.goto(`/relations?FromGroupId=${x.alice}`);
    const link = row(page, x.rel.worksAt).locator('.relation-row__paired a');
    await expect(link).toHaveAttribute('href', `/relation?id=${reverse}`);
    // Name: the visible "paired with" label first, the reverse sentence last.
    // (The sr-only span is its own box, so the browser may put a space before its comma.)
    const reverseSentence = `${x.names.acme} ${x.types.employs} ${x.names.alice}`;
    await expect(link).toHaveAccessibleName(new RegExp(`^paired with: ${x.types.employs} ?, ${reverseSentence}$`));
    await expect(row(page, x.rel.worksAt).locator('.relation-row__reverse-text')).toBeVisible();
    await expect(row(page, x.rel.worksAt).locator('.relation-row__reverse-text')).toContainText('Full time', { useInnerText: true });
    // The linked label is a 24px-high target at 320px (WCAG 2.5.8), outside the text clamp.
    await page.setViewportSize({ width: 320, height: 800 });
    const box = (await link.boundingBox())!;
    expect(box.height).toBeGreaterThanOrEqual(24);
  });

  test('the paired line keeps its preview and tooltip in step with the descriptions setting, and strips [comment]', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    const reverse = await reverseRowId(page.request, x.alice, x.acme);
    await editRelationText(page.request, reverse, { name: 'Employment', description: 'Visible[comment]hidden note[/comment] part' });
    await page.goto(`/relations?FromGroupId=${x.alice}`);
    const text = row(page, x.rel.worksAt).locator('.relation-row__reverse-text');
    await expect(text).toContainText('Employment', { useInnerText: true });
    await expect(text).toContainText('Visible', { useInnerText: true });
    await expectTextPainted(text, 'Visible');
    await expect(text).not.toContainText('hidden note', { useInnerText: true });
    await expect(text).toHaveAttribute('title', 'Employment: Visible part');
    await setShowDescriptions(page, false);
    await expect(text).not.toContainText('Visible', { useInnerText: true });
    await expect(text).toContainText('Employment', { useInnerText: true });
    await expect(text).toHaveAttribute('title', 'Employment');
    await setShowDescriptions(page, true);
    await expect(text).toContainText('Visible', { useInnerText: true });
    await expectTextPainted(text, 'Visible');
    await expect(text).toHaveAttribute('title', 'Employment: Visible part');
  });

  test('a comment-only description leaves no dangling separator or tooltip colon', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    const reverse = await reverseRowId(page.request, x.alice, x.acme);
    await editRelationText(page.request, reverse, { name: 'Employment', description: '[comment]only a note[/comment]' });
    await editRelationText(page.request, x.rel.worksAt, { name: 'Tenure', description: '[comment]only a note[/comment]' });
    await page.goto(`/relations?FromGroupId=${x.alice}`);
    const r = row(page, x.rel.worksAt);
    await expect(r.locator('.relation-row__text')).toBeVisible();
    expect((await r.locator('.relation-row__text').innerText()).trim()).toBe('Tenure');
    const text = r.locator('.relation-row__reverse-text');
    await expect(text).toHaveAttribute('title', 'Employment');
    expect((await text.innerText()).trim()).toBe('· \u201cEmployment\u201d');
  });

  test('a long Name link keeps its text and focus ring outside the description clamp, at 320px', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    const long = 'Longname'.repeat(14);
    await editRelationText(page.request, x.rel.worksAt, { name: long, description: 'A fairly long description that goes on and on '.repeat(6) });
    await page.setViewportSize({ width: 320, height: 800 });
    await page.goto(`/relations?FromGroupId=${x.alice}`);
    const link = row(page, x.rel.worksAt).getByRole('link', { name: long, exact: true });
    await expectFocusRingUnclipped(link);
    // The whole name is laid out, not cut to the clamp's height.
    const box = await link.boundingBox();
    expect(box!.height).toBeGreaterThan(36);
    await expect(link).toBeInViewport();
    expect(await page.evaluate(() => document.scrollingElement!.scrollWidth <= window.innerWidth)).toBe(true);
  });

  test('the layout changes below 28rem and nothing scrolls sideways at 320px', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 800 });
    await page.goto(`/relations?FromGroupId=${s.alice}`);
    await expect(page.locator('ul.relation-list > li').first()).toBeVisible();
    expect(await page.evaluate(() => document.scrollingElement!.scrollWidth <= window.innerWidth)).toBe(true);
    const typeBox = await page.locator('ul.relation-list > li').first().locator('.relation-line__type').boundingBox();
    const fromBox = await page.locator('ul.relation-list > li').first().locator('.relation-line__side[data-side="from"]').boundingBox();
    // The type takes its own line, below the From side.
    expect(typeBox!.y).toBeGreaterThanOrEqual(fromBox!.y + fromBox!.height - 1);
    // Nothing is covered or clipped: the row's links and buttons pass Playwright's actionability checks.
    const first = page.locator('ul.relation-list > li').first();
    await page.locator('ul.relation-list > li').first().scrollIntoViewIfNeeded();
    for (const c of await first.locator('a, input[type="submit"]').all()) await expectActionable(c);
  });

  test('row actions: stacked as equal-width 44px targets below 32rem, one line beside the content above it', async ({ page }) => {
    await page.setViewportSize({ width: 1400, height: 900 });
    await page.goto(`/relations?FromGroupId=${s.alice}`);
    const list = page.locator('ul.relation-list');
    await expectControlsBreakpoint(list);
  });

  test('short link labels are 24x24px targets (A, B, n)', async ({ page, apiClient }) => {
    const stamp = Math.random().toString(36).slice(2, 6);
    const cat = (await apiClient.createCategory(`Short ${stamp}`)).ID;
    const a = (await apiClient.createGroup({ name: 'A', categoryId: cat })).ID;
    const b = (await apiClient.createGroup({ name: 'B', categoryId: cat })).ID;
    const t = await apiClient.createRelationType({ name: 'r', fromCategoryId: cat, toCategoryId: cat });
    const rel = await apiClient.createRelation({ name: 'n', fromGroupId: a, toGroupId: b, relationTypeId: t.ID });
    await page.goto(`/relations?GroupRelationTypeId=${t.ID}`);
    const li = page.locator('ul.relation-list > li').first();
    await expect(li).toBeVisible();
    for (const link of [li.getByRole('link', { name: 'A', exact: true }), li.getByRole('link', { name: 'B', exact: true }), li.getByRole('link', { name: 'n', exact: true })]) {
      const box = (await link.boundingBox())!;
      expect(box.width).toBeGreaterThanOrEqual(24);
      expect(box.height).toBeGreaterThanOrEqual(24);
    }
    void rel;
  });
});
