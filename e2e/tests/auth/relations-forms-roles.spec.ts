/**
 * Relations UX: who sees the controls the relation forms and the relation type
 * pages add (plan R5). Editors get Edit reverse, the Edit link in the
 * uncategorised notice, "Add relation of this type" and the counts in the type
 * delete confirm; a scoped user and a guest get the plain forms.
 */
import { test, expect, loginAs } from '../../fixtures/auth.fixture';
import { confirmMessage, dismissConfirm } from '../../helpers/confirm-dialog';
import type { Page } from '@playwright/test';

async function seed(page: Page, scopeGroupId: number) {
  const csrf = (await (await page.request.get('/v1/auth/me')).json()).csrfToken as string;
  const headers = { 'X-CSRF-Token': csrf };
  const stamp = `${Date.now()}_${Math.floor(Math.random() * 1e6)}`;
  const post = async (url: string, data: Record<string, unknown>) => {
    const r = await page.request.post(url, { headers, data });
    expect(r.ok(), `${url}: ${r.status()} ${await r.text()}`).toBe(true);
    return r.json();
  };
  const person = (await post('/v1/category', { name: `fp_${stamp}` })).ID as number;
  const company = (await post('/v1/category', { name: `fc_${stamp}` })).ID as number;
  const a = (await post('/v1/group', { name: `FA_${stamp}`, categoryId: person, ownerId: scopeGroupId })).ID as number;
  const b = (await post('/v1/group', { name: `FB_${stamp}`, categoryId: company, ownerId: scopeGroupId })).ID as number;
  const nocat = (await post('/v1/group', { name: `FNoCat_${stamp}`, ownerId: scopeGroupId })).ID as number;
  const typeName = `f works ${stamp}`;
  const reverseName = `f employs ${stamp}`;
  const t = (await post('/v1/relationType', { name: typeName, FromCategory: person, ToCategory: company, ReverseName: reverseName })).ID as number;
  const rel = (await post('/v1/relation', { FromGroupId: a, ToGroupId: b, GroupRelationTypeId: t })).ID as number;
  return { stamp, a, b, nocat, t, rel, typeName, reverseName };
}

test.describe('auth: relation forms and type pages by role', () => {
  let d: Awaited<ReturnType<typeof seed>>;

  test.beforeAll(async ({ browser, authSeed, authServer }) => {
    const page = await browser.newPage({ baseURL: `http://127.0.0.1:${authServer.port}` });
    await loginAs(page, authSeed.admin);
    d = await seed(page, authSeed.scopeGroupId);
    await page.close();
  });

  test('editor: Edit reverse, the Edit link in the notice, Add of this type and counted delete confirm', async ({ page, authSeed }) => {
    await loginAs(page, authSeed.editor);

    await page.goto(`/relation/edit?id=${d.rel}`);
    await expect(page.locator('.relation-form-reverse').getByRole('link', { name: 'Edit reverse' })).toBeVisible();

    await page.goto(`/relation/new?FromGroupId=${d.nocat}`);
    await expect(page.locator('.relation-form-notice').getByRole('link', { name: `Edit FNoCat_${d.stamp}` }))
      .toHaveAttribute('href', `/group/edit?id=${d.nocat}`);
    await expect(page.locator('.relation-form-notice')).not.toContainText('Ask an editor');

    await page.goto(`/relationType?id=${d.t}`);
    const shape = page.locator('.relation-shape');
    await expect(shape.getByRole('link', { name: 'Add relation of this type' })).toBeVisible();
    await expect(shape.locator('.relation-shape__count')).toHaveText('1 relation');
    await page.locator('section.title input[type="submit"][value="Delete"]').first().click();
    expect(await dismissConfirm(page)).toBe(`Delete the relation type "${d.typeName}"? Its 1 relation is deleted too, and so is the 1 relation of its reverse type "${d.reverseName}"; the reverse type itself is kept.`);
  });

  for (const role of ['user', 'guest'] as const) {
    test(`${role}: no Edit reverse, "Ask an editor", no Add of this type, no counts, plain delete confirm`, async ({ page, authSeed }) => {
      await loginAs(page, authSeed[role]);

      await page.goto(`/relation/edit?id=${d.rel}`);
      await expect(page.locator('.relation-form-reverse')).toBeVisible();
      await expect(page.locator('.relation-form-reverse').getByRole('link', { name: 'Edit reverse' })).toHaveCount(0);

      await page.goto(`/relation/new?FromGroupId=${d.nocat}`);
      const notice = page.locator('.relation-form-notice');
      await expect(notice).toContainText(`FNoCat_${d.stamp} has no category, so no relation type fits it.`);
      await expect(notice).toContainText('Ask an editor to set one.');
      await expect(notice.getByRole('link')).toHaveCount(0);

      await page.goto(`/relationType?id=${d.t}`);
      const shape = page.locator('.relation-shape');
      await expect(shape.getByRole('link', { name: /^See relations of this type/ })).toBeVisible();
      await expect(shape.getByRole('link', { name: 'Add relation of this type' })).toHaveCount(0);
      // Scoped principals get no counts: counting would need the subtree's IDs.
      await expect(shape.locator('.relation-shape__count')).toHaveCount(0);
      const del = page.locator('section.title input[type="submit"][value="Delete"]').first();
      if (await del.count()) {
        await del.click();
        expect(await confirmMessage(page)).toBe(`Delete the relation type "${d.typeName}" and its relations?`);
        await dismissConfirm(page);
      }
    });
  }
});
