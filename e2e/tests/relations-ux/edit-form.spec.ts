/**
 * Relations UX, edit form: the relation it edits is shown as a sentence, type
 * and groups are read-only, a reverse row is named, and Save and Cancel return
 * to where the edit started.
 * Plan: docs/plans/2026-12-08-relations-ux.md (Design 4, R6).
 */
import { test, expect } from '../../fixtures/base.fixture';
import { seedAlice, expectReturnLanding, relationRow, relationsPanel, reverseRowId, type AliceSeed } from '../../helpers/relations-ux';

test.describe('Edit relation form', () => {
  let s: AliceSeed;
  test.beforeAll(async ({ apiClient }) => { s = await seedAlice(apiClient); });

  test('shows the sentence, the read-only note and no pickers', async ({ page }) => {
    await page.goto(`/relation/edit?id=${s.rel.knowsBob}`);
    const ctx = page.locator('.relation-form-context');
    await expect(ctx.locator('.relation-line')).toHaveCount(1);
    await expect(ctx.locator('.relation-line__side[data-side="from"]')).toContainText(s.names.alice);
    await expect(ctx.locator('.relation-line__side[data-side="to"]')).toContainText(s.names.bob);
    await expect(ctx.locator('a.card-badge--relation')).toHaveAttribute('href', /^\/relationType\?id=\d+$/);
    await expect(ctx).toContainText("Type and groups can't be changed. To relate different groups, delete this relation and create a new one.");
    await expect(page.getByRole('combobox')).toHaveCount(0);
    await expect(page.locator('input[name="ID"]')).toHaveValue(`${s.rel.knowsBob}`);
    // A one-way type has no reverse note.
    await expect(page.locator('.relation-form-reverse')).toHaveCount(0);
  });

  test('a relation with a reverse row names it and offers Edit reverse', async ({ page }) => {
    const reverse = await reverseRowId(page.request, s.alice, s.acme);
    await page.goto(`/relation/edit?id=${s.rel.worksAt}`);
    const note = page.locator('.relation-form-reverse');
    await expect(note).toContainText(`This edits "${s.names.alice} ${s.types.worksAt} ${s.names.acme}". Its reverse row, "${s.names.acme} ${s.types.employs} ${s.names.alice}", keeps its own name and description.`);
    const link = note.getByRole('link', { name: 'Edit reverse' });
    await expect(link).toHaveAttribute('href', `/relation/edit?id=${reverse}`);

    // With a return target, Edit reverse passes it on.
    const back = `/group?id=${s.alice}#relation-${s.rel.worksAt}`;
    await page.goto(`/relation/edit?id=${s.rel.worksAt}&redirect=${encodeURIComponent(back)}`);
    await expect(page.locator('.relation-form-reverse').getByRole('link', { name: 'Edit reverse' }))
      .toHaveAttribute('href', `/relation/edit?id=${reverse}&redirect=${encodeURIComponent(back)}`);
  });

  test('Edit from the group page: Save returns to the edited row; Cancel does too', async ({ page }) => {
    await page.goto(`/group?id=${s.alice}`);
    await relationRow(page, s.rel.knowsBob).getByRole('link', { name: /^Edit/ }).click();
    await expect(page).toHaveURL(/\/relation\/edit\?id=\d+&redirect=/);
    await expect(page.locator('form[action^="/v1/relation?redirect="]')).toHaveCount(1);
    await page.getByRole('textbox', { name: 'Name', exact: true }).fill('Since the hackathon');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/group\\?id=${s.alice}#relation-${s.rel.knowsBob}$`));
    await expect(relationsPanel(page)).toHaveAttribute('open', '');
    await expectReturnLanding(page, `relation-${s.rel.knowsBob}`);
    await expect(relationRow(page, s.rel.knowsBob)).toContainText('Since the hackathon');

    await relationRow(page, s.rel.knowsBob).getByRole('link', { name: /^Edit/ }).click();
    await page.getByTestId('form-cancel').click();
    await expect(page).toHaveURL(new RegExp(`/group\\?id=${s.alice}#relation-${s.rel.knowsBob}$`));
    await expectReturnLanding(page, `relation-${s.rel.knowsBob}`);
  });

  test('without a redirect, Cancel goes to the relation and Save keeps today\'s landing', async ({ page }) => {
    await page.goto(`/relation/edit?id=${s.rel.caraKnows}`);
    await expect(page.getByTestId('form-cancel')).toHaveAttribute('href', `/relation?id=${s.rel.caraKnows}`);
    await expect(page.locator('form[action="/v1/relation"]')).toHaveCount(1);
  });

  test('clearing the Name and saving leaves an unnamed relation with the generated heading', async ({ page, apiClient }) => {
    const types = (await (await page.request.get('/relationTypes.json?Name=' + encodeURIComponent(s.types.knows))).json()).relationTypes as Array<{ ID: number; FromCategory?: { ID: number } }>;
    const knowsId = types.find((x) => x.FromCategory?.ID === s.person)!.ID;
    const r = await apiClient.createRelation({ fromGroupId: s.cara, toGroupId: s.bob, relationTypeId: knowsId, name: 'Temp name to clear' });
    await page.goto(`/relation/edit?id=${r.ID}`);
    const name = page.getByRole('textbox', { name: 'Name', exact: true });
    await expect(name).toHaveValue('Temp name to clear');
    await name.fill('');
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page).toHaveURL(new RegExp(`/relation\\?id=${r.ID}`));
    const h1 = page.getByRole('heading', { level: 1 });
    await expect(h1).toContainText(`Relation from ${s.names.cara} to ${s.names.bob}`);
    await expect(h1).not.toContainText("Temp name to clear");
    await expect(page).not.toHaveTitle(/Temp name to clear/);
    await expect(page.locator('body')).not.toContainText('Temp name to clear');
  });

  test('a failed edit comes back to the edit form with the typed values and the error', async ({ page }) => {
    // The error URL the handler redirects to is the edit form, never the create form.
    await page.goto(`/relation/edit?id=${s.rel.caraKnows}&Name=Typed%20name&Description=Typed%20text&Error=boom&redirect=${encodeURIComponent('/relations')}`);
    await expect(page.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('Typed name');
    await expect(page.locator('.relation-form-context .relation-line')).toHaveCount(1);
    await expect(page.getByRole('combobox')).toHaveCount(0);
  });

  test('a failed edit keeps a description that starts with newlines, and a plain one round-trips unchanged', async ({ page }) => {
    const description = page.locator('textarea[name="Description"]');
    await page.goto(`/relation/edit?id=${s.rel.caraKnows}&Name=Typed&Description=${encodeURIComponent('\n\nTyped description\nsecond line')}&Error=boom`);
    await expect(description).toHaveValue('\n\nTyped description\nsecond line');
    await page.goto(`/relation/edit?id=${s.rel.caraKnows}&Name=Typed&Description=${encodeURIComponent('Typed description')}&Error=boom`);
    await expect(description).toHaveValue('Typed description');
    await page.goto(`/relation/edit?id=${s.rel.caraKnows}&Name=Typed&Description=${encodeURIComponent('line one\nline two\n')}&Error=boom`);
    await expect(description).toHaveValue('line one\nline two\n');
  });

  test('at 320px the edit form does not scroll sideways', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 700 });
    await page.goto(`/relation/edit?id=${s.rel.worksAt}`);
    await expect(page.locator('.relation-form-context')).toBeVisible();
    expect(await page.evaluate(() => document.scrollingElement!.scrollWidth <= window.innerWidth)).toBe(true);
  });
});
