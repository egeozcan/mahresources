/**
 * Relations UX, relation type pages: the list and detail show a type's shape
 * (Person -> Company, its reverse, how many relations use it) and the forms
 * read in sentence order.
 * Plan: docs/plans/2026-12-08-relations-ux.md (Design 6).
 */
import { test, expect } from '../../fixtures/base.fixture';
import { dismissConfirm } from '../../helpers/confirm-dialog';
import { seedAlice, expectActionable, type AliceSeed } from '../../helpers/relations-ux';

test.describe('Relation type pages', () => {
  let s: AliceSeed;
  let worksAtId: number;
  let employsId: number;
  let knowsId: number;
  test.beforeAll(async ({ apiClient, request }) => {
    s = await seedAlice(apiClient);
    const types = (await (await request.get('/relationTypes.json?Name=' + encodeURIComponent(s.types.worksAt))).json()).relationTypes as Array<{ ID: number; Name: string; FromCategory?: { ID: number } }>;
    worksAtId = types.find((t) => t.FromCategory?.ID === s.person)!.ID;
    const emp = (await (await request.get('/relationTypes.json?Name=' + encodeURIComponent(s.types.employs))).json()).relationTypes as Array<{ ID: number; FromCategory?: { ID: number } }>;
    employsId = emp.find((t) => t.FromCategory?.ID === s.company)!.ID;
    const kn = (await (await request.get('/relationTypes.json?Name=' + encodeURIComponent(s.types.knows))).json()).relationTypes as Array<{ ID: number; FromCategory?: { ID: number } }>;
    knowsId = kn.find((t) => t.FromCategory?.ID === s.person)!.ID;
  });

  test('list cards show the type as a line, with its reverse', async ({ page }) => {
    await page.goto(`/relationTypes?Name=${encodeURIComponent(s.types.worksAt)}`);
    const card = page.locator('article.relation-type-card').filter({ has: page.locator(`a[href="/relationType?id=${worksAtId}"]`) });
    await expect(card).toHaveCount(1);
    const line = card.locator('.relation-line');
    await expect(line.locator('.relation-line__side[data-side="from"]')).toContainText(`RUX Person ${s.stamp}`);
    await expect(line.locator('.relation-line__side[data-side="to"]')).toContainText(`RUX Company ${s.stamp}`);
    // The card is a link to the type only; category names are plain text here.
    await expect(line.locator('.relation-line__side a')).toHaveCount(0);
    await expect(line.locator('a.card-badge--relation')).toHaveAttribute('href', `/relationType?id=${worksAtId}`);
    await expect(card.locator('.relation-type-card__reverse')).toHaveText(`reverse: ${s.types.employs}`);
    // Categories are not chips on a type line.
    await expect(line.locator('.relation-line__category')).toHaveCount(0);
    // A one-way type shows no reverse line.
    await page.goto(`/relationTypes?Name=${encodeURIComponent(s.types.knows)}`);
    const knows = page.locator('article.relation-type-card').filter({ has: page.locator(`a[href="/relationType?id=${knowsId}"]`) });
    await expect(knows.locator('.relation-type-card__reverse')).toHaveCount(0);
  });

  test('detail: the Shape panel replaces Category Flow, with counts and the Add link', async ({ page }) => {
    await page.goto(`/relationType?id=${worksAtId}`);
    await expect(page.getByRole('heading', { name: 'Category Flow' })).toHaveCount(0);
    const shape = page.locator('.detail-panel').filter({ has: page.getByRole('heading', { name: 'Shape', exact: true }) });
    await expect(shape).toHaveCount(1);
    await expect(shape.locator('.relation-line').first().locator('.relation-line__side[data-side="from"] a')).toHaveAttribute('href', `/category?id=${s.person}`);
    // The reverse type's line is linked to the reverse type.
    await expect(shape.locator(`a[href="/relationType?id=${employsId}"]`)).toHaveCount(1);
    await expect(shape.locator('.relation-shape__count')).toHaveText('1 relation');
    await expect(shape.getByRole('link', { name: /^See relations of this type/ })).toHaveAttribute('href', `/relations?GroupRelationTypeId=${worksAtId}`);
    await expect(shape.getByRole('link', { name: 'Add relation of this type' })).toHaveAttribute('href', `/relation/new?GroupRelationTypeId=${worksAtId}`);
    // The reverse type has one relation too (Acme employs Alice): its own count shows.
    await expect(shape).toContainText('1 relation of its reverse type');

    // A one-way type says so.
    await page.goto(`/relationType?id=${knowsId}`);
    await expect(page.locator('.detail-panel').filter({ has: page.getByRole('heading', { name: 'Shape' }) })).toContainText('No reverse type');
  });

  test('the type page title-bar Delete names the relations it deletes', async ({ page }) => {
    await page.goto(`/relationType?id=${worksAtId}`);
    await page.locator('section.title input[type="submit"][value="Delete"]').first().click();
    expect(await dismissConfirm(page)).toBe(`Delete the relation type "${s.types.worksAt}"? Its 1 relation is deleted too, and so is the 1 relation of its reverse type "${s.types.employs}"; the reverse type itself is kept.`);
  });

  test('create form: From Category, Name, To Category, Reverse Relation Name, Description, with the reverse help', async ({ page }) => {
    await page.goto('/relationType/new');
    const labels = await page.locator('form label').evaluateAll((els) =>
      els.map((e) => (e.textContent ?? '').replace(/[*]/g, '').replace(/\s+/g, ' ').trim()));
    const wanted = ['From Category', 'Name', 'To Category', 'Reverse Relation Name', 'Description'];
    expect(labels.filter((t) => wanted.includes(t))).toEqual(wanted);
    const reverse = page.getByRole('textbox', { name: 'Reverse Relation Name', exact: true });
    const id = await reverse.getAttribute('id');
    await expect(reverse).toHaveAttribute('aria-describedby', `${id}-description`);
    await expect(page.locator(`#${id}-description`)).toHaveText('How it reads from the To side, e.g. "employs" for "works at". The same name with the same category on both sides makes a two-way type like "knows". Leave empty for one-way.');
  });

  test('edit form shows the type line and a link to the reverse type, read-only', async ({ page }) => {
    await page.goto(`/relationType/edit?id=${worksAtId}`);
    const ctx = page.locator('.relation-form-context');
    await expect(ctx.locator('.relation-line__side[data-side="from"]')).toContainText(`RUX Person ${s.stamp}`);
    await expect(ctx.locator('.relation-line__side[data-side="to"]')).toContainText(`RUX Company ${s.stamp}`);
    await expect(ctx.getByRole('link', { name: s.types.employs })).toHaveAttribute('href', `/relationType?id=${employsId}`);
    await expect(page.getByRole('combobox')).toHaveCount(0);
  });

  test('at 320px the type detail page does not scroll sideways', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 800 });
    await page.goto(`/relationType?id=${worksAtId}`);
    await expect(page.getByRole('heading', { name: 'Shape', exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.scrollingElement!.scrollWidth <= window.innerWidth)).toBe(true);
    // Not covered or clipped: the page's links and buttons pass actionability checks.
    const main = page.locator('section.title, .detail-panel, .items-container').locator('a, input[type="submit"], button');
    for (const c of await main.all()) await expectActionable(c);
  });
});
