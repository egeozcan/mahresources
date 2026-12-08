/**
 * Relations UX, create form: sentence order, pickers that narrow each other,
 * the uncategorised-group notice, and return paths.
 * Plan: docs/plans/2026-12-08-relations-ux.md (Design 3, R6).
 */
import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';
import { seedAlice, relationsPanel, expectActionable, expectReturnLanding, type AliceSeed } from '../../helpers/relations-ux';

/** The options of one combobox's own list (the other pickers keep stale, hidden ones). */
async function comboOptions(page: Page, combo: string) {
  const id = await page.getByRole('combobox', { name: combo, exact: true }).getAttribute('id');
  return page.locator(`[role="option"][id^="${id}-result-"]`);
}

async function pick(page: Page, combo: string, query: string, within: string): Promise<void> {
  const input = page.getByRole('combobox', { name: combo, exact: true });
  await input.fill(query);
  const option = (await comboOptions(page, combo)).filter({ hasText: within }).first();
  await expect(option).toBeVisible();
  await option.click();
}

/** The names the combobox lists for a query, read after that query's own response has arrived. */
async function listed(page: Page, combo: string, query: string): Promise<string[]> {
  const input = page.getByRole('combobox', { name: combo, exact: true });
  await input.fill('');
  const answered = page.waitForResponse((r) => r.url().includes('/v1/') && new URL(r.url()).searchParams.get('name') === query);
  await input.fill(query);
  await answered;
  const options = await comboOptions(page, combo);
  // Let the render settle on a stable list.
  let last: string | null = null;
  await expect.poll(async () => {
    const now = (await options.allInnerTexts()).join('|');
    const stable = now === last;
    last = now;
    return stable;
  }, { intervals: [200] }).toBe(true);
  return (await options.allInnerTexts()).map((t) => t.replace(/\s+/g, ' ').trim());
}

async function removeChip(page: Page, name: string): Promise<void> {
  await page.getByRole('button', { name: new RegExp(`^Remove ${name}`) }).first().click();
}

test.describe('Create relation form', () => {
  let s: AliceSeed;
  let typeFromPerson: string;
  let typeFromPersonId: number;
  let typeFromCompany: string;
  let typeFromCompanyId: number;
  test.beforeAll(async ({ apiClient }) => {
    s = await seedAlice(apiClient);
    typeFromPerson = `rux-fp-${s.stamp}`;
    typeFromCompany = `rux-fc-${s.stamp}`;
    typeFromPersonId = (await apiClient.createRelationType({ name: typeFromPerson, fromCategoryId: s.person, toCategoryId: s.company })).ID;
    typeFromCompanyId = (await apiClient.createRelationType({ name: typeFromCompany, fromCategoryId: s.company, toCategoryId: s.person })).ID;
  });

  test('fields are in sentence order, with placeholders and the Type help wired to the combobox', async ({ page }) => {
    await page.goto('/relation/new');
    const form = page.locator('form[action^="/v1/relation"]');
    const order = await form.locator('label').evaluateAll((els) =>
      els.map((e) => (e.textContent ?? '').replace(/[*]/g, '').replace(/\s+/g, ' ').trim()));
    const wanted = ['From Group', 'Type', 'To Group', 'Name', 'Description'];
    expect(order.filter((t) => wanted.includes(t))).toEqual(wanted);

    await expect(page.getByRole('combobox', { name: 'From Group', exact: true })).toHaveAttribute('placeholder', 'Choose the From group');
    await expect(page.getByRole('combobox', { name: 'Type', exact: true })).toHaveAttribute('placeholder', 'Choose a relation type');
    await expect(page.getByRole('combobox', { name: 'To Group', exact: true })).toHaveAttribute('placeholder', 'Choose the To group');

    const type = page.getByRole('combobox', { name: 'Type', exact: true });
    const id = await type.getAttribute('id');
    const describedBy = (await type.getAttribute('aria-describedby')) ?? '';
    expect(describedBy.split(/\s+/)).toEqual([`${id}-required`, `${id}-help`]);
    const help = page.locator(`#${id}-help`);
    await expect(help).toContainText("Only types that fit the chosen groups' categories are listed");
    await expect(help).toContainText('also creates the reverse relation');
    // The other pickers keep today's single-id description.
    const from = page.getByRole('combobox', { name: 'From Group', exact: true });
    expect((await from.getAttribute('aria-describedby')) ?? '').toBe(`${await from.getAttribute('id')}-required`);

    await expect(form.locator('input[type="hidden"][name="RelationSideFrom"]')).toHaveValue('0');
    await expect(form.locator('input[type="hidden"][name="RelationSideTo"]')).toHaveValue('1');
  });

  test('a rejected submit with Type empty puts the error id first in the Type description', async ({ page }) => {
    await page.goto(`/relation/new?FromGroupId=${s.alice}&ToGroupId=${s.acme}`);
    const type = page.getByRole('combobox', { name: 'Type', exact: true });
    const id = await type.getAttribute('id');
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(type).toHaveAttribute('aria-invalid', 'true');
    const error = page.locator(`#${id}-error`);
    await expect(error).toBeVisible();
    await expect(error).not.toBeEmpty();
    await expect(type).toHaveAttribute('aria-describedby', `${id}-error ${id}-required ${id}-help`);
    await expect(page.locator(`#${id}-required`)).toHaveCount(1);
    await expect(page.locator(`#${id}-help`)).toHaveCount(1);
  });

  test('picking a From group narrows Type; removing it widens Type again', async ({ page }) => {
    await page.goto('/relation/new');
    const both = await listed(page, 'Type', `rux-f`);
    expect(both.some((t) => t.includes(typeFromPerson))).toBe(true);
    expect(both.some((t) => t.includes(typeFromCompany))).toBe(true);

    await pick(page, 'From Group', s.names.alice, s.stamp);
    const narrowed = await listed(page, 'Type', `rux-f`);
    expect(narrowed.some((t) => t.includes(typeFromPerson))).toBe(true);
    expect(narrowed.some((t) => t.includes(typeFromCompany))).toBe(false);

    await removeChip(page, s.names.alice);
    const widened = await listed(page, 'Type', `rux-f`);
    expect(widened.some((t) => t.includes(typeFromCompany))).toBe(true);
  });

  test('picking a To group narrows Type the other way', async ({ page }) => {
    await page.goto('/relation/new');
    await pick(page, 'To Group', s.names.acme, s.stamp);
    const narrowed = await listed(page, 'Type', `rux-f`);
    // Person -> Company fits a Company To group; Company -> Person does not.
    expect(narrowed.some((t) => t.includes(typeFromPerson))).toBe(true);
    expect(narrowed.some((t) => t.includes(typeFromCompany))).toBe(false);
  });

  test('a picked Type narrows the group pickers by side, and removing it widens them', async ({ page }) => {
    await page.goto('/relation/new');
    await pick(page, 'Type', typeFromPerson, typeFromPerson);
    const from = await listed(page, 'From Group', 'Acme Robotics');
    expect(from.filter((t) => t.includes(s.stamp))).toEqual([]);
    const fromOk = await listed(page, 'From Group', 'Alice Moreau');
    expect(fromOk.some((t) => t.includes(s.stamp))).toBe(true);
    const to = await listed(page, 'To Group', 'Alice Moreau');
    expect(to.filter((t) => t.includes(s.stamp))).toEqual([]);
    const toOk = await listed(page, 'To Group', 'Acme Robotics');
    expect(toOk.some((t) => t.includes(s.stamp))).toBe(true);

    await removeChip(page, typeFromPerson);
    const widened = await listed(page, 'From Group', 'Acme Robotics');
    expect(widened.some((t) => t.includes(s.stamp))).toBe(true);
  });

  test('a Browse selection narrows the same way as a typed one', async ({ page }) => {
    await page.goto('/relation/new');
    await page.getByRole('button', { name: 'Browse From Group', exact: true }).click();
    const picker = page.locator('[aria-labelledby="entity-picker-title"]');
    await picker.getByRole('textbox', { name: 'Name', exact: true }).fill(s.names.alice);
    await picker.locator(`[data-picker-id="${s.alice}"]`).getByRole('radio').check();
    await picker.getByRole('button', { name: 'Confirm selection', exact: true }).click();
    await expect(page.locator(`input[name="FromGroupId"][value="${s.alice}"]`)).toHaveCount(1);
    const narrowed = await listed(page, 'Type', 'rux-f');
    expect(narrowed.some((t) => t.includes(typeFromPerson))).toBe(true);
    expect(narrowed.some((t) => t.includes(typeFromCompany))).toBe(false);
  });

  test('a Type selected through Browse narrows both group pickers, and removing it widens them', async ({ page }) => {
    await page.goto('/relation/new');
    await page.getByRole('button', { name: 'Browse Type', exact: true }).click();
    const picker = page.locator('[aria-labelledby="entity-picker-title"]');
    await picker.getByRole('textbox', { name: 'Name', exact: true }).fill(typeFromPerson);
    await picker.locator(`[data-picker-id="${typeFromPersonId}"]`).getByRole('radio').check();
    await picker.getByRole('button', { name: 'Confirm selection', exact: true }).click();
    await expect(page.locator(`input[name="GroupRelationTypeId"][value="${typeFromPersonId}"]`)).toHaveCount(1);

    // Person -> Company: a Company is not a From group, and a Person is not a To group.
    expect((await listed(page, 'From Group', 'Acme Robotics')).filter((t) => t.includes(s.stamp))).toEqual([]);
    expect((await listed(page, 'From Group', 'Alice Moreau')).some((t) => t.includes(s.stamp))).toBe(true);
    expect((await listed(page, 'To Group', 'Alice Moreau')).filter((t) => t.includes(s.stamp))).toEqual([]);
    expect((await listed(page, 'To Group', 'Acme Robotics')).some((t) => t.includes(s.stamp))).toBe(true);

    await removeChip(page, typeFromPerson);
    await expect(page.locator(`input[name="GroupRelationTypeId"][value="${typeFromPersonId}"]`)).toHaveCount(0);
    expect((await listed(page, 'From Group', 'Acme Robotics')).some((t) => t.includes(s.stamp))).toBe(true);
    expect((await listed(page, 'To Group', 'Alice Moreau')).some((t) => t.includes(s.stamp))).toBe(true);
  });

  test('narrowing never clears a selection already made, even an incompatible one', async ({ page }) => {
    // typeFromCompany needs a Company From group; Alice (a Person) is incompatible with it.
    await page.goto(`/relation/new?FromGroupId=${s.alice}&GroupRelationTypeId=${typeFromCompanyId}`);
    await expect(page.locator('input[name="FromGroupId"]:not([value=""])')).toHaveValue(`${s.alice}`);
    await expect(page.locator('input[name="GroupRelationTypeId"]:not([value=""])')).toHaveCount(1);
    // Change the opposite endpoint: pick a To group (a Person fits typeFromCompany's To side).
    await pick(page, 'To Group', s.names.bob, s.stamp);
    await expect(page.locator('input[name="ToGroupId"]:not([value=""])')).toHaveValue(`${s.bob}`);
    // The incompatible From group and the Type are both still selected.
    await expect(page.locator('input[name="FromGroupId"]:not([value=""])')).toHaveValue(`${s.alice}`);
    await expect(page.locator('input[name="GroupRelationTypeId"]:not([value=""])')).toHaveCount(1);
    await expect(page.getByRole('button', { name: new RegExp(`^Remove ${typeFromCompany}`) })).toHaveCount(1);
    await expect(page.getByRole('button', { name: new RegExp(`^Remove ${s.names.alice}`) })).toHaveCount(1);
  });

  test('a prefilled uncategorised group gets the notice, with an Edit link for an editor', async ({ page, request }) => {
    const r = await request.post('/v1/group', { form: { name: `Nocat ${s.stamp}` } });
    expect(r.ok()).toBe(true);
    const nocat = (await r.json()).ID as number;
    await page.goto(`/relation/new?FromGroupId=${nocat}`);
    const notice = page.locator('.relation-form-notice');
    await expect(notice).toHaveCount(1);
    await expect(notice).toContainText(`Nocat ${s.stamp} has no category, so no relation type fits it.`);
    const edit = notice.getByRole('link', { name: `Edit Nocat ${s.stamp}`, exact: true });
    await expect(edit).toHaveAttribute('href', `/group/edit?id=${nocat}`);
    // Not an alert: no live region, and a categorised prefill shows nothing.
    await expect(notice).not.toHaveAttribute('role', /alert|status/);
    await page.goto(`/relation/new?FromGroupId=${s.alice}`);
    await expect(page.locator('.relation-form-notice')).toHaveCount(0);

    // Both groups lack a category: both are named in the one paragraph.
    const r2 = await request.post('/v1/group', { form: { name: `Nocat2 ${s.stamp}` } });
    const nocat2 = (await r2.json()).ID as number;
    await page.goto(`/relation/new?FromGroupId=${nocat}&ToGroupId=${nocat2}`);
    const both = page.locator('.relation-form-notice');
    await expect(both).toHaveCount(1);
    await expect(both).toContainText(`Nocat ${s.stamp} has no category`);
    await expect(both).toContainText(`Nocat2 ${s.stamp} has no category`);
    await expect(both.getByRole('link', { name: /^Edit Nocat/ })).toHaveCount(2);
  });

  test('without a redirect, Cancel goes to the list; with one, Cancel and Save return to it', async ({ page }) => {
    await page.goto('/relation/new');
    await expect(page.getByTestId('form-cancel')).toHaveAttribute('href', '/relations');
    await expect(page.locator('form[action^="/v1/relation"]')).toHaveAttribute('action', '/v1/relation');

    const back = `/group?id=${s.alice}#relations`;
    await page.goto(`/relation/new?FromGroupId=${s.alice}&redirect=${encodeURIComponent(back)}`);
    await expect(page.getByTestId('form-cancel')).toHaveAttribute('href', back);
    await page.getByTestId('form-cancel').click();
    await expect(page).toHaveURL(new RegExp(`/group\\?id=${s.alice}#relations$`));

    // An unsafe redirect is ignored.
    await page.goto(`/relation/new?redirect=${encodeURIComponent('https://evil.example/x')}`);
    await expect(page.getByTestId('form-cancel')).toHaveAttribute('href', '/relations');
  });

  test('Add outgoing from the group page: Save lands on the opened panel', async ({ page, apiClient }) => {
    const dave = (await apiClient.createGroup({ name: `Dave ${s.stamp}`, categoryId: s.person })).ID;
    await page.goto(`/group?id=${s.alice}`);
    await relationsPanel(page).getByRole('link', { name: /^Add outgoing/ }).click();
    await expect(page).toHaveURL(/\/relation\/new\?FromGroupId=\d+&redirect=/);
    await expect(page.locator(`input[name="FromGroupId"][value="${s.alice}"]`)).toHaveCount(1);
    await pick(page, 'Type', 'knows', 'knows');
    await pick(page, 'To Group', `Dave ${s.stamp}`, s.stamp);
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/group\\?id=${s.alice}#relations$`));
    await expect(relationsPanel(page)).toHaveAttribute('open', '');
    await expect(relationsPanel(page)).toContainText(`Dave ${s.stamp}`);
    await expectReturnLanding(page, 'relations');
    void dave;
  });

  test('Add incoming prefills the To group and returns to the panel', async ({ page, apiClient }) => {
    const erin = (await apiClient.createGroup({ name: `Erin ${s.stamp}`, categoryId: s.person })).ID;
    await page.goto(`/group?id=${s.alice}`);
    await relationsPanel(page).getByRole('link', { name: /^Add incoming/ }).click();
    await expect(page.locator(`input[name="ToGroupId"][value="${s.alice}"]`)).toHaveCount(1);
    await pick(page, 'Type', 'knows', 'knows');
    await pick(page, 'From Group', `Erin ${s.stamp}`, s.stamp);
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/group\\?id=${s.alice}#relations$`));
    await expect(relationsPanel(page).locator('section[data-direction="incoming"]')).toContainText(`Erin ${s.stamp}`);
    await expectReturnLanding(page, 'relations');
    void erin;
  });

  test('a stale Type: Save after a group changed category returns the form with every field and the mismatch', async ({ page, apiClient }) => {
    const from = (await apiClient.createGroup({ name: `Stale From ${s.stamp}`, categoryId: s.person })).ID;
    const to = (await apiClient.createGroup({ name: `Stale To ${s.stamp}`, categoryId: s.company })).ID;
    await page.goto('/relation/new');
    await pick(page, 'From Group', `Stale From ${s.stamp}`, s.stamp);
    await pick(page, 'Type', typeFromPerson, typeFromPerson);
    await pick(page, 'To Group', `Stale To ${s.stamp}`, s.stamp);
    await page.getByRole('textbox', { name: 'Name', exact: true }).fill('Keep this name');
    await page.getByRole('textbox', { name: 'Description', exact: true }).fill('Keep this description too');
    // The From group moves to another category while the form is open.
    const moved = await page.request.post('/v1/group', { form: { ID: String(from), name: `Stale From ${s.stamp}`, categoryId: String(s.project) } });
    expect(moved.ok()).toBe(true);
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page).toHaveURL(/\/relation\/new\?/);
    // The message names the changed From group, the type, and the category the type requires.
    await expect(page.locator('body')).toContainText(`category mismatch: "Stale From ${s.stamp}" is the From group and relation type "${typeFromPerson}" requires its From group to be in category "RUX Person ${s.stamp}"`);
    await expect(page.locator(`input[name="FromGroupId"][value="${from}"]`)).toHaveCount(1);
    await expect(page.locator(`input[name="ToGroupId"][value="${to}"]`)).toHaveCount(1);
    await expect(page.locator(`input[name="GroupRelationTypeId"][value="${typeFromPersonId}"]`)).toHaveCount(1);
    await expect(page.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('Keep this name');
    await expect(page.locator('textarea[name="Description"]')).toHaveValue('Keep this description too');
  });

  test('at 320px the form does not scroll sideways', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 700 });
    await page.goto(`/relation/new?FromGroupId=${s.alice}`);
    await expect(page.getByRole('combobox', { name: 'Type', exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.scrollingElement!.scrollWidth <= window.innerWidth)).toBe(true);
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeVisible();
    // Not covered or clipped: the form's controls pass actionability checks.
    await expectActionable(page.getByRole('combobox', { name: 'Type', exact: true }));
    await expectActionable(page.getByRole('textbox', { name: 'Name', exact: true }));
    await expectActionable(page.getByRole('button', { name: 'Save', exact: true }));
    // The group pickers, their Browse buttons and Cancel too.
    await expectActionable(page.getByRole('combobox', { name: 'From Group', exact: true }));
    await expectActionable(page.getByRole('combobox', { name: 'To Group', exact: true }));
    for (const name of ['Browse From Group', 'Browse To Group', 'Browse Type']) {
      await expectActionable(page.getByRole('button', { name, exact: true }));
    }
    await expectActionable(page.getByTestId('form-cancel'));
    // The prefilled state: the selected chip's remove button is actionable as well.
    const chipRemove = page.getByRole('button', { name: new RegExp(`^Remove ${s.names.alice}`) });
    await expect(chipRemove).toHaveCount(1);
    await expectActionable(chipRemove);
  });
});
