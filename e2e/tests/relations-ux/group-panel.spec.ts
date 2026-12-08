/**
 * Relations UX, group page: the Relations panel reads relations as sentences,
 * shows a mirrored pair once, and acts on a relation where it is listed.
 * Plan: docs/plans/2026-12-08-relations-ux.md (R3, R4, R6, Design 1).
 */
import { test, expect } from '../../fixtures/base.fixture';
import { acceptConfirm, confirmMessage, dismissConfirm, expectNoConfirm } from '../../helpers/confirm-dialog';
import {
  seedAlice, relationsPanel, relationRow, reverseRowId, editRelationText, setSectionConfig,
  expectNamesStartWithVisibleText, visibleText, expectActionable, expectFocusRingUnclipped, setShowDescriptions, expectControlsBreakpoint, expectTextPainted, holdMainBundle, pressAtCentre, saveShowDescriptionsOff, clearSavedSettings, expectReturnLanding, expectReturnToSummary, type AliceSeed,
} from '../../helpers/relations-ux';


test.describe('Relations panel on the group page', () => {
  let s: AliceSeed;
  test.beforeAll(async ({ apiClient }) => { s = await seedAlice(apiClient); });

  test('Alice: counts, sections, one row per fact, incoming wording', async ({ page }) => {
    await page.goto(`/group?id=${s.alice}`);
    const panel = relationsPanel(page);
    await expect(panel).toHaveAttribute('open', '');
    await expect(panel.locator('summary')).toHaveText('Relations');
    await expect(panel.locator('.relation-panel__count')).toHaveText('4 relations');

    const out = panel.locator('section[data-direction="outgoing"]');
    const inc = panel.locator('section[data-direction="incoming"]');
    await expect(out.getByRole('heading', { level: 2 })).toHaveText('Outgoing (3)');
    await expect(inc.getByRole('heading', { level: 2 })).toHaveText('Incoming (1)');
    await expect(out.locator('li.relation-row')).toHaveCount(3);
    await expect(inc.locator('li.relation-row')).toHaveCount(1);
    await expect(inc).toContainText('2 more incoming relations are paired with outgoing ones above.');

    // Sorted by type name, then far group: contributes to, knows, works at.
    await expect(out.locator('li.relation-row')).toHaveText([
      new RegExp(`contributes to.*${s.names.orion}`, 's'),
      new RegExp(`knows.*${s.names.bob}`, 's'),
      new RegExp(`works at.*${s.names.acme}`, 's'),
    ]);

    // Each row is one sentence with this group as the near side, and one far-group link.
    const worksAt = relationRow(page, s.rel.worksAt);
    await expect(worksAt.locator('.relation-line__side[data-side="from"]')).toContainText('this group');
    await expect(worksAt.locator('.relation-line__side[data-side="from"] a')).toHaveCount(0);
    await expect(worksAt.locator('.relation-line__side[data-side="to"] a')).toHaveText(s.names.acme);
    await expect(worksAt.locator('.relation-line__side[data-side="to"] a')).toHaveAttribute('href', `/group?id=${s.acme}`);
    // Screen readers hear the near group's name where the page says "this group".
    await expect(worksAt.locator('.relation-line__side[data-side="from"] .sr-only')).toContainText(s.names.alice);
    await expect(worksAt).toContainText('Since 2021, robotics division');

    // The incoming row: Cara knows this group, with its Name and Description.
    const cara = relationRow(page, s.rel.caraKnows);
    await expect(cara.locator('.relation-line__side[data-side="from"] a')).toHaveText(s.names.cara);
    await expect(cara.locator('.relation-line__side[data-side="to"]')).toContainText('this group');
    await expect(cara.locator('.relation-row__text')).toContainText('College friends');
    await expect(cara.locator('.relation-row__text')).toContainText('Met at KTH');
    await expect(cara.locator('.relation-row__text strong')).toHaveText('College friends');
  });

  test('a paired row names its pair; the link appears only when the reverse row has its own text', async ({ page, apiClient }) => {
    await page.goto(`/group?id=${s.alice}`);
    const worksAt = relationRow(page, s.rel.worksAt);
    const paired = worksAt.locator('.relation-row__paired');
    await expect(paired).toContainText(`paired with: ${s.types.employs}`);
    // The reverse row has no text of its own: a plain line, no link.
    await expect(paired.locator('a')).toHaveCount(0);
    // A row with no reverse type has no paired line at all.
    await expect(relationRow(page, s.rel.knowsBob).locator('.relation-row__paired')).toHaveCount(0);

    const reverse = await reverseRowId(page.request, s.alice, s.acme);
    await editRelationText(page.request, reverse, { name: 'Employment', description: 'Full time' });
    await page.goto(`/group?id=${s.alice}`);
    const link = relationRow(page, s.rel.worksAt).locator('.relation-row__paired a');
    expect(await visibleText(link)).toBe(`paired with: ${s.types.employs}`);
    await expect(link).toHaveAttribute('href', `/relation?id=${reverse}`);
    // Its accessible name starts with the visible text and adds the reverse sentence.
    await expect(link).toHaveAccessibleName(new RegExp(`^paired with: ${s.types.employs}.*${s.names.acme} ${s.types.employs} ${s.names.alice}`));
    const text = relationRow(page, s.rel.worksAt).locator('.relation-row__reverse-text');
    await expect(text).toBeVisible();
    await expect(text).toContainText('Employment', { useInnerText: true });
    await expect(text).toContainText('Full time', { useInnerText: true });
    await expectTextPainted(text, 'Full time');
    // The reverse description follows [comment] stripping.
    await editRelationText(page.request, reverse, { description: 'Visible[comment]hidden note[/comment] part' });
    await page.goto(`/group?id=${s.alice}`);
    const t2 = relationRow(page, s.rel.worksAt).locator('.relation-row__reverse-text');
    await expect(t2).toContainText('Visible', { useInnerText: true });
    await expectTextPainted(t2, 'Visible');
    await expect(t2).not.toContainText('hidden note', { useInnerText: true });
    // The tooltip carries the Name and the stripped description.
    await expect(t2).toHaveAttribute('title', 'Employment: Visible part');
    // Hide descriptions through the user setting: the description text goes, the link stays.
    await setShowDescriptions(page, false);
    await expect(t2).not.toContainText('Visible', { useInnerText: true });
    await expect(t2).toContainText('Employment', { useInnerText: true });
    await expect(t2).toHaveAttribute('title', 'Employment');
    await setShowDescriptions(page, true);
    await expect(t2).toContainText('Visible', { useInnerText: true });
    await expectTextPainted(t2, 'Visible');
    await expect(t2).toHaveAttribute('title', 'Employment: Visible part');
    await setShowDescriptions(page, false);
    await expect(relationRow(page, s.rel.worksAt).locator('.relation-row__paired a')).toBeVisible();
    // The linked label is a 24px-high target at 320px (WCAG 2.5.8), outside the text clamp.
    await page.setViewportSize({ width: 320, height: 800 });
    const box = (await relationRow(page, s.rel.worksAt).locator('.relation-row__paired a').boundingBox())!;
    expect(box.height).toBeGreaterThanOrEqual(24);
  });

  test('a comment-only description leaves no dangling separator or tooltip colon', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    const reverse = await reverseRowId(page.request, x.alice, x.acme);
    await editRelationText(page.request, reverse, { name: 'Employment', description: '[comment]only a note[/comment]' });
    await editRelationText(page.request, x.rel.worksAt, { name: 'Tenure', description: '[comment]only a note[/comment]' });
    await page.goto(`/group?id=${x.alice}`);
    const r = relationRow(page, x.rel.worksAt);
    expect((await r.locator('.relation-row__text').innerText()).trim()).toBe('Tenure');
    const text = r.locator('.relation-row__reverse-text');
    await expect(text).toHaveAttribute('title', 'Employment');
    expect((await text.innerText()).trim()).toBe('· \u201cEmployment\u201d');
  });

  test('nothing focusable sits inside a clamped box, and a long Name keeps its full height at 320px', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    const long = 'Longname'.repeat(14);
    await editRelationText(page.request, x.rel.caraKnows, { name: long, description: 'A fairly long description that goes on and on '.repeat(6) });
    await page.setViewportSize({ width: 320, height: 800 });
    await page.goto(`/group?id=${x.alice}`);
    const r = relationRow(page, x.rel.caraKnows);
    await expect(r.locator('.relation-row__text strong')).toHaveText(long);
    const box = await r.locator('.relation-row__text strong').boundingBox();
    expect(box!.height).toBeGreaterThan(36);
    for (const c of await r.locator('a, button, input, [tabindex]').all()) {
      const inClamp = await c.evaluate((el) => {
        for (let p = el.parentElement; p; p = p.parentElement) {
          const cs = getComputedStyle(p);
          if (cs.overflowY !== 'visible' && p.matches('.relation-row *')) return true;
        }
        return false;
      });
      expect(inClamp, 'a control inside an overflow-clipping box').toBe(false);
    }
  });

  test('a user scroll before the page finishes loading is not overridden', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    let release: () => void = () => {};
    const held = new Promise<void>((resolve) => { release = resolve; });
    await page.route('https://fonts.googleapis.com/**', async (route) => { await held; await route.abort(); });
    await page.setViewportSize({ width: 900, height: 400 });
    await page.goto(`/group?id=${x.alice}#relations`, { waitUntil: 'domcontentloaded' });
    await expect(relationsPanel(page)).toHaveAttribute('open', '');
    await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(0);
    // A real wheel gesture away from the fragment.
    await page.mouse.move(450, 200);
    await page.mouse.wheel(0, -100000);
    await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(0);
    release();
    await page.waitForLoadState('load');
    await page.evaluate(() => new Promise((r) => setTimeout(r, 300)));
    expect(await page.evaluate(() => window.scrollY), 'the scroll position the reader chose').toBe(0);
  });

  test('closing the panel and scrolling to the top before the bundle attaches is not undone by it', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    const release = await holdMainBundle(page);
    await page.setViewportSize({ width: 900, height: 400 });
    await page.goto(`/group?id=${x.alice}#relations`, { waitUntil: 'commit' });
    const panel = relationsPanel(page);
    await expect(panel).toHaveAttribute('open', '');
    // The reader closes the native disclosure and scrolls to the top with the wheel.
    await panel.locator(':scope > summary').click();
    await expect(panel).not.toHaveAttribute('open', '');
    await page.mouse.move(450, 200);
    await page.mouse.wheel(0, -100000);
    await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(0);
    release();
    await page.waitForLoadState('load');
    await page.evaluate(() => new Promise((r) => setTimeout(r, 300)));
    await expect(panel).not.toHaveAttribute('open', '');
    expect(await page.evaluate(() => window.scrollY), 'scrollY stays near the top').toBeLessThan(20);
  });

  test('the four flag states', async ({ page, apiClient }) => {
    const set = (forwardRelations: boolean, reverseRelations: boolean) =>
      setSectionConfig(apiClient, s.person, `RUX Person ${s.stamp}`, { state: 'open', forwardRelations, reverseRelations });
    const panel = relationsPanel(page);

    await set(true, false);
    await page.goto(`/group?id=${s.alice}`);
    await expect(panel.locator('section[data-direction="outgoing"]')).toBeVisible();
    await expect(panel.locator('section[data-direction="incoming"]')).toHaveCount(0);
    // Nothing is folded away with Incoming off, and the pair is still named.
    await expect(panel.locator('.relation-panel__count')).toHaveText('3 relations');
    await expect(relationRow(page, s.rel.worksAt).locator('.relation-row__paired')).toContainText(s.types.employs);

    await set(false, true);
    await page.goto(`/group?id=${s.alice}`);
    await expect(panel.locator('section[data-direction="outgoing"]')).toHaveCount(0);
    await expect(panel.locator('section[data-direction="incoming"] li.relation-row')).toHaveCount(3);
    await expect(panel.locator('.relation-panel__count')).toHaveText('3 relations');
    await expect(panel.locator('section[data-direction="incoming"]')).not.toContainText('are paired with outgoing');

    await set(false, false);
    await page.goto(`/group?id=${s.alice}`);
    await expect(panel).toContainText("This category's section settings hide both relation lists.");
    await expect(panel.locator('section')).toHaveCount(0);

    await set(true, true);
    await page.goto(`/group?id=${s.alice}`);
    await expect(panel.locator('.relation-panel__count')).toHaveText('4 relations');
  });

  test('Incoming with every row paired shows only the paired line', async ({ page, apiClient }) => {
    const stamp = Date.now();
    const cat = (await apiClient.createCategory(`RUX Solo ${stamp}`)).ID;
    const other = (await apiClient.createCategory(`RUX SoloOther ${stamp}`)).ID;
    const a = (await apiClient.createGroup({ name: `Solo A ${stamp}`, categoryId: cat })).ID;
    const b = (await apiClient.createGroup({ name: `Solo B ${stamp}`, categoryId: other })).ID;
    const t = await apiClient.createRelationType({ name: `solo of ${stamp}`, fromCategoryId: cat, toCategoryId: other, reverseName: `solo by ${stamp}` });
    await apiClient.createRelation({ fromGroupId: a, toGroupId: b, relationTypeId: t.ID });
    await page.goto(`/group?id=${a}`);
    const inc = relationsPanel(page).locator('section[data-direction="incoming"]');
    await expect(inc).toContainText('1 more incoming relation is paired with an outgoing one above.');
    await expect(inc).not.toContainText('No incoming relations.');
    await expect(inc.locator('li.relation-row')).toHaveCount(0);
    await expect(relationsPanel(page).locator('.relation-panel__count')).toHaveText('1 relation');
  });

  test('a group with no relations says so in both directions', async ({ page, apiClient }) => {
    const cat = (await apiClient.createCategory(`RUX Empty ${Date.now()}`)).ID;
    const g = (await apiClient.createGroup({ name: `Empty ${Date.now()}`, categoryId: cat })).ID;
    // An empty panel is collapsed by default; the fragment opens it.
    await page.goto(`/group?id=${g}#relations`);
    const panel = relationsPanel(page);
    await expect(panel.locator('.relation-panel__count')).toHaveText('0 relations');
    await expect(panel).toContainText('No outgoing relations.');
    await expect(panel).toContainText('No incoming relations.');
    // No "See all" without rows to see.
    await expect(panel.getByRole('link', { name: /^See all/ })).toHaveCount(0);
    await expect(panel.getByRole('link', { name: /^Add outgoing/ })).toHaveAttribute('href', `/relation/new?FromGroupId=${g}&redirect=${encodeURIComponent(`/group?id=${g}#relations`)}`);
    await expect(panel.getByRole('link', { name: /^Add incoming/ })).toHaveAttribute('href', `/relation/new?ToGroupId=${g}&redirect=${encodeURIComponent(`/group?id=${g}#relations`)}`);
  });

  test('a group with no category offers no Add and says why', async ({ page, apiClient }) => {
    const stamp = Date.now();
    const g = (await apiClient.createGroup({ name: `Uncategorised ${stamp}`, categoryId: 0 })).ID;
    await page.goto(`/group?id=${g}#relations`);
    const panel = relationsPanel(page);
    await expect(panel.getByRole('link', { name: /^Add (outgoing|incoming)/ })).toHaveCount(0);
    await expect(panel).toContainText('Relations connect groups that have a category.');
    await expect(panel.getByRole('link', { name: /^Edit this group/ })).toHaveAttribute('href', `/group/edit?id=${g}`);
  });

  test('row controls: names start with their visible text; Details/Edit/Delete target the row', async ({ page }) => {
    await page.goto(`/group?id=${s.alice}`);
    const row = relationRow(page, s.rel.worksAt);
    const controls = row.locator('.relation-row__controls').locator('a, input[type="submit"]');
    expect(await expectNamesStartWithVisibleText(controls)).toBe(3);
    await expect(row.getByRole('link', { name: /^Details/ })).toHaveAttribute('href', `/relation?id=${s.rel.worksAt}`);
    const back = encodeURIComponent(`/group?id=${s.alice}#relation-${s.rel.worksAt}`);
    await expect(row.getByRole('link', { name: /^Edit/ })).toHaveAttribute('href', `/relation/edit?id=${s.rel.worksAt}&redirect=${back}`);
    await expect(row.getByRole('link', { name: /^Edit/ })).toHaveAccessibleName(`Edit relation: ${s.names.alice} ${s.types.worksAt} ${s.names.acme}`);
    const del = row.locator('input[type="submit"]');
    await expect(del).toHaveAccessibleName(`Delete relation: ${s.names.alice} ${s.types.worksAt} ${s.names.acme}`);
    const action = await row.locator('form').getAttribute('action');
    expect(action).toBe(`/v1/relation/delete?Id=${s.rel.worksAt}&redirect=${encodeURIComponent(`/group?id=${s.alice}#relations`)}`);
    // Every control is at least 24px square and visible.
    for (let i = 0; i < 3; i++) {
      const box = await controls.nth(i).boundingBox();
      expect(box!.height).toBeGreaterThanOrEqual(24);
      expect(box!.width).toBeGreaterThanOrEqual(24);
    }
  });

  test('delete: the dialog names the row and its reverse; cancel keeps it; confirm returns to the panel', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    await page.goto(`/group?id=${x.alice}`);
    const row = relationRow(page, x.rel.worksAt);
    await row.locator('input[type="submit"]').click();
    const msg = await dismissConfirm(page);
    expect(msg).toBe(`Delete "${x.names.alice} ${x.types.worksAt} ${x.names.acme}"? This also deletes its reverse, "${x.names.acme} ${x.types.employs} ${x.names.alice}".`);
    await expect(row).toBeVisible();
    // A one-way relation has no suffix.
    await relationRow(page, x.rel.knowsBob).locator('input[type="submit"]').click();
    expect(await dismissConfirm(page)).toBe(`Delete "${x.names.alice} ${x.types.knows} ${x.names.bob}"?`);

    await row.locator('input[type="submit"]').click();
    await acceptConfirm(page);
    await expect(page).toHaveURL(new RegExp(`/group\\?id=${x.alice}#relations$`));
    await expect(relationRow(page, x.rel.worksAt)).toHaveCount(0);
    await expect(relationsPanel(page)).toHaveAttribute('open', '');
    // The row that had focus is gone: the panel's summary is in view.
    await expectReturnToSummary(page);
    // The pair went together: Acme's employs row is not in Incoming either.
    await expect(relationsPanel(page).locator('.relation-panel__count')).toHaveText('3 relations');
  });

  test('with descriptions saved as off, a held bundle shows no reverse description and no description separator', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    const reverse = await reverseRowId(page.request, x.alice, x.acme);
    await editRelationText(page.request, reverse, { name: 'Employment', description: 'Full time' });
    await editRelationText(page.request, x.rel.worksAt, { name: 'Tenure' });
    await saveShowDescriptionsOff(page);
    try {
      const release = await holdMainBundle(page);
      await page.goto(`/group?id=${x.alice}`, { waitUntil: 'commit' });
      const r = relationRow(page, x.rel.worksAt);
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
    await page.goto(`/group?id=${x.alice}`, { waitUntil: 'commit' });
    const del = relationRow(page, x.rel.worksAt).locator('input[type="submit"]');
    await expect(del).toBeVisible();
    await expect(del).toBeDisabled();
    // Still a Delete button: its value shows and it is painted.
    await expect(del).toHaveValue('Delete');
    expect(Number(await del.evaluate((e) => getComputedStyle(e).opacity))).toBeGreaterThanOrEqual(0.5);
    await pressAtCentre(page, del);
    await page.waitForTimeout(500);
    expect(page.url()).toBe(new URL(`/group?id=${x.alice}`, page.url()).toString());
    const reverse = await reverseRowId(page.request, x.alice, x.acme);
    const listed = ((await (await page.request.get(`/relations.json?FromGroupId=${x.alice}`)).json()).relations as Array<{ ID: number }>).map((r) => r.ID);
    expect(listed).toContain(x.rel.worksAt);
    expect(reverse).toBeGreaterThan(0);
    release();
    await expect(del).toBeEnabled();
    // The intentional Shift bypass still works once the handler is attached.
    // confirmAction tracks Shift through document keydown. The key event is dispatched rather
    // than pressed: a real Shift held during a mouse click makes the browser open the
    // submission in a new window, which is the browser's behaviour and not the bypass.
    await page.evaluate(() => document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Shift' })));
    await del.click();
    await expect(page).toHaveURL(new RegExp(`/group\\?id=${x.alice}#relations$`));
    await expect(relationRow(page, x.rel.worksAt)).toHaveCount(0);
    await expectNoConfirm(page);
  });

  test('a confirm that contains {count} and an emoji is shown literally', async ({ page, apiClient }) => {
    const stamp = Date.now();
    const cat = (await apiClient.createCategory(`RUX Lit ${stamp}`)).ID;
    const weird = `Q{count} 🎉 ${stamp}`;
    const a = (await apiClient.createGroup({ name: `Lit A ${stamp}`, categoryId: cat })).ID;
    const b = (await apiClient.createGroup({ name: weird, categoryId: cat })).ID;
    const t = await apiClient.createRelationType({ name: `lit ${stamp}`, fromCategoryId: cat, toCategoryId: cat });
    const rel = await apiClient.createRelation({ fromGroupId: a, toGroupId: b, relationTypeId: t.ID });
    await page.goto(`/group?id=${a}`);
    await relationRow(page, rel.ID).locator('input[type="submit"]').click();
    expect(await confirmMessage(page)).toBe(`Delete "Lit A ${stamp} lit ${stamp} ${weird}"?`);
    await dismissConfirm(page);
    // The title-bar Delete of the detail page reads the same text literally.
    await page.goto(`/relation?id=${rel.ID}`);
    await page.getByRole('button', { name: 'Delete' }).or(page.locator('section.title input[type="submit"][value="Delete"]')).first().click();
    expect(await confirmMessage(page)).toBe(`Delete "Lit A ${stamp} lit ${stamp} ${weird}"?`);
    await dismissConfirm(page);
  });

  test('return paths: #relations and #relation-id open the panel and leave the browser at the target', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    // A collapsed panel opens for a row fragment.
    await setSectionConfig(apiClient, x.person, `RUX Person ${x.stamp}`, { state: 'collapsed', forwardRelations: true, reverseRelations: true });
    await page.goto(`/group?id=${x.alice}`);
    await expect(relationsPanel(page)).not.toHaveAttribute('open', '');
    await page.goto('about:blank');
    await page.goto(`/group?id=${x.alice}#relation-${x.rel.knowsBob}`);
    await expect(relationsPanel(page)).toHaveAttribute('open', '');
    await expectReturnLanding(page, `relation-${x.rel.knowsBob}`);

    // A fragment-only change is not a navigation; start each load from a blank page.
    await page.goto('about:blank');
    await page.goto(`/group?id=${x.alice}#relations`);
    await expectReturnLanding(page, 'relations');

    // A row that no longer exists falls back to the summary.
    await page.goto('about:blank');
    await page.goto(`/group?id=${x.alice}#relation-99999999`);
    await expectReturnToSummary(page);

    // Deleting the last relation leaves the opened panel on its empty text.
    const cat = (await apiClient.createCategory(`RUX Last ${x.stamp}`)).ID;
    const a = (await apiClient.createGroup({ name: `Last A ${x.stamp}`, categoryId: cat })).ID;
    const b = (await apiClient.createGroup({ name: `Last B ${x.stamp}`, categoryId: cat })).ID;
    const t = await apiClient.createRelationType({ name: `last ${x.stamp}`, fromCategoryId: cat, toCategoryId: cat });
    const rel = await apiClient.createRelation({ fromGroupId: a, toGroupId: b, relationTypeId: t.ID });
    await setSectionConfig(apiClient, cat, `RUX Last ${x.stamp}`, { state: 'collapsed', forwardRelations: true, reverseRelations: true });
    await page.goto(`/group?id=${a}#relation-${rel.ID}`);
    await relationRow(page, rel.ID).locator('input[type="submit"]').click();
    await acceptConfirm(page);
    await expect(page).toHaveURL(new RegExp(`#relations$`));
    await expect(relationsPanel(page)).toHaveAttribute('open', '');
    await expect(relationsPanel(page)).toContainText('No outgoing relations.');
    await expectReturnToSummary(page);
  });

  test('a pair whose subject is past the cap keeps its incoming row', async ({ page, apiClient }) => {
    const stamp = Date.now();
    const cat = (await apiClient.createCategory(`RUX Cap ${stamp}`)).ID;
    const other = (await apiClient.createCategory(`RUX CapOther ${stamp}`)).ID;
    const hub = (await apiClient.createGroup({ name: `Hub ${stamp}`, categoryId: cat })).ID;
    const one = await apiClient.createRelationType({ name: `aaa ${stamp}`, fromCategoryId: cat, toCategoryId: other });
    const paired = await apiClient.createRelationType({ name: `zzz ${stamp}`, fromCategoryId: cat, toCategoryId: other, reverseName: `zzz back ${stamp}` });
    // 50 rows of the first type sort before the paired one, which is past the cap.
    const far: number[] = [];
    try {
      for (let i = 0; i < 50; i++) {
        const g = (await apiClient.createGroup({ name: `Far ${String(i).padStart(2, '0')} ${stamp}`, categoryId: other })).ID;
        far.push(g);
        await apiClient.createRelation({ fromGroupId: hub, toGroupId: g, relationTypeId: one.ID });
      }
      const tail = (await apiClient.createGroup({ name: `Tail ${stamp}`, categoryId: other })).ID;
      far.push(tail);
      await apiClient.createRelation({ fromGroupId: hub, toGroupId: tail, relationTypeId: paired.ID });
      await page.goto(`/group?id=${hub}`);
      const panel = relationsPanel(page);
      await expect(panel.locator('section[data-direction="outgoing"] li.relation-row')).toHaveCount(50);
      await expect(panel.locator('section[data-direction="outgoing"]')).toContainText('Showing 50 of 51.');
      await expect(panel.locator('section[data-direction="incoming"] li.relation-row')).toHaveCount(1);
      await expect(panel.locator('.relation-panel__count')).toHaveText('52 relations');
    } finally {
      // 101 relation rows would push other specs' rows off page one of /relations on this worker's server.
      for (const g of [hub, ...far]) {
        try { await apiClient.deleteGroup(g); } catch { /* ignore cleanup errors */ }
      }
    }
  });

  test('a category CSS and panel summary reach a relation row, inside the far group binding', async ({ page, apiClient }) => {
    const stamp = Date.now();
    const cls = `rux-css-${stamp}`;
    const near = (await apiClient.createCategory(`RUX CssNear ${stamp}`)).ID;
    const far = (await apiClient.createCategory(`RUX CssFar ${stamp}`, undefined, {
      CustomCSS: `.${cls} { color: rgb(1, 2, 3); }`,
      CustomPanelSummary: `<span class="${cls}" data-probe="panel">P:[property path="Name"]</span>`,
      CustomSummary: '<span data-probe="summary">S</span>',
    })).ID;
    const a = (await apiClient.createGroup({ name: `Css A ${stamp}`, categoryId: near })).ID;
    const farName = `Css Far ${stamp}`;
    const b = (await apiClient.createGroup({ name: farName, categoryId: far })).ID;
    const t = await apiClient.createRelationType({ name: `css ${stamp}`, fromCategoryId: near, toCategoryId: far });
    const rel = await apiClient.createRelation({ fromGroupId: a, toGroupId: b, relationTypeId: t.ID });
    await page.goto(`/group?id=${a}`);
    const probe = relationRow(page, rel.ID).locator('[data-probe="panel"]');
    await expect(probe).toHaveText(`P:${farName}`);
    await expect(relationRow(page, rel.ID).locator('[data-probe="summary"]')).toHaveCount(0);
    await expect(probe).toHaveCSS('color', 'rgb(1, 2, 3)');
  });

  test('layout: one line at 1400px, type on its own line under 28rem, no overflow at 320px, row height budget', async ({ page, apiClient }) => {
    // A fresh seed: the heights are for the default rows, with no reverse text.
    const s = await seedAlice(apiClient);
    const sides = async () => {
      const row = relationRow(page, s.rel.worksAt);
      const from = await row.locator('.relation-line__side[data-side="from"]').boundingBox();
      const to = await row.locator('.relation-line__side[data-side="to"]').boundingBox();
      const type = await row.locator('.relation-line__type').boundingBox();
      return { from: from!, to: to!, type: type! };
    };
    await page.setViewportSize({ width: 1400, height: 900 });
    await page.goto(`/group?id=${s.alice}`);
    let b = await sides();
    expect(b.to.y).toBeLessThan(b.from.y + b.from.height); // same line
    for (const id of Object.values(s.rel)) {
      const box = await relationRow(page, id).boundingBox();
      expect(box!.height, `row ${id} at 1400px`).toBeLessThanOrEqual(96 * 1.1);
    }

    await page.setViewportSize({ width: 390, height: 900 });
    await page.goto(`/group?id=${s.alice}`);
    b = await sides();
    expect(b.type.y).toBeGreaterThanOrEqual(b.from.y + b.from.height - 1); // type under the From side
    expect(b.to.y).toBeGreaterThanOrEqual(b.type.y + b.type.height - 1); // To under the type
    for (const id of Object.values(s.rel)) {
      const box = await relationRow(page, id).boundingBox();
      expect(box!.height, `row ${id} at 390px`).toBeLessThanOrEqual(150 * 1.1);
    }

    await page.setViewportSize({ width: 320, height: 900 });
    await page.goto(`/group?id=${s.alice}`);
    await expect(relationsPanel(page)).toHaveAttribute('open', '');
    expect(await page.evaluate(() => document.scrollingElement!.scrollWidth <= window.innerWidth)).toBe(true);
    const controls = relationRow(page, s.rel.worksAt).locator('.relation-row__controls').locator('a, input[type="submit"]');
    for (let i = 0; i < 3; i++) {
      const box = await controls.nth(i).boundingBox();
      expect(box!.x).toBeGreaterThanOrEqual(0);
      expect(box!.x + box!.width).toBeLessThanOrEqual(320);
    }
    // Not covered or clipped either: Playwright's actionability checks pass.
    for (let i = 0; i < 3; i++) await expectActionable(controls.nth(i));
    const panelLinks = relationsPanel(page).locator('.detail-panel-actions a');
    for (const l of await panelLinks.all()) await expectActionable(l);
  });

  test('320px: the far-group link and a linked "paired with" line are actionable', async ({ page, apiClient }) => {
    // A separate seed: this one gives the reverse row text, so the paired line renders as a link.
    const x = await seedAlice(apiClient);
    const reverse = await reverseRowId(page.request, x.alice, x.acme);
    await editRelationText(page.request, reverse, { name: 'Employment', description: 'Full time' });
    await page.setViewportSize({ width: 320, height: 900 });
    await page.goto(`/group?id=${x.alice}`);
    await expect(relationsPanel(page)).toHaveAttribute('open', '');
    const row = relationRow(page, x.rel.worksAt);
    const far = row.locator('.relation-line__side[data-side="to"] a.relation-line__name');
    const paired = row.locator('.relation-row__paired a');
    await expect(far).toHaveCount(1);
    await expect(far).toHaveAttribute('href', `/group?id=${x.acme}`);
    await expect(paired).toHaveCount(1);
    await expectActionable(far);
    await expectActionable(paired);
    expect(await page.evaluate(() => document.scrollingElement!.scrollWidth <= window.innerWidth)).toBe(true);
  });

  test('row actions switch at 32rem on the panel itself: stacked 44px targets below, beside the content above', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    await page.setViewportSize({ width: 1400, height: 900 });
    await page.goto(`/group?id=${x.alice}`);
    await expectControlsBreakpoint(relationsPanel(page).locator('section[data-direction="outgoing"] ul.relation-list'));
  });
});
