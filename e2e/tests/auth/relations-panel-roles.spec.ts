/**
 * Relations UX: who sees the controls the group panel adds (plan R5). Editors
 * see Edit, Delete and the Add buttons; the `user` role and a guest see the
 * rows, Details and "See all" only.
 */
import { test, expect, loginAs } from '../../fixtures/auth.fixture';
import type { Page } from '@playwright/test';

async function seedScoped(page: Page, scopeGroupId: number) {
  const csrf = (await (await page.request.get('/v1/auth/me')).json()).csrfToken as string;
  const headers = { 'X-CSRF-Token': csrf };
  const stamp = `${Date.now()}_${Math.floor(Math.random() * 1e6)}`;
  const post = async (url: string, data: Record<string, unknown>) => {
    const r = await page.request.post(url, { headers, data });
    expect(r.ok(), `${url}: ${r.status()} ${await r.text()}`).toBe(true);
    return r.json();
  };
  const cat = (await post('/v1/category', { name: `rolecat_${stamp}` })).ID as number;
  const a = (await post('/v1/group', { name: `RoleA_${stamp}`, categoryId: cat, ownerId: scopeGroupId })).ID as number;
  const b = (await post('/v1/group', { name: `RoleB_${stamp}`, categoryId: cat, ownerId: scopeGroupId })).ID as number;
  const t = (await post('/v1/relationType', { name: `role knows ${stamp}`, FromCategory: cat, ToCategory: cat })).ID as number;
  const rel = (await post('/v1/relation', { FromGroupId: a, ToGroupId: b, GroupRelationTypeId: t })).ID as number;
  return { a, rel, stamp };
}

test.describe('auth: relations panel controls by role', () => {
  let seeded: { a: number; rel: number; stamp: string };

  test.beforeAll(async ({ browser, authSeed, authServer }) => {
    const page = await browser.newPage({ baseURL: `http://127.0.0.1:${authServer.port}` });
    await loginAs(page, authSeed.admin);
    seeded = await seedScoped(page, authSeed.scopeGroupId);
    await page.close();
  });

  test('editor sees Edit, Delete and Add', async ({ page, authSeed }) => {
    await loginAs(page, authSeed.editor);
    await page.goto(`/group?id=${seeded.a}`);
    const panel = page.locator('details#relations');
    const row = panel.locator(`li#relation-${seeded.rel}`);
    await expect(row.getByRole('link', { name: /^Details/ })).toBeVisible();
    await expect(row.getByRole('link', { name: /^Edit/ })).toBeVisible();
    await expect(row.locator('input[type="submit"]')).toBeVisible();
    await expect(panel.getByRole('link', { name: /^Add outgoing/ })).toBeVisible();
    await expect(panel.getByRole('link', { name: /^Add incoming/ })).toBeVisible();
  });

  for (const role of ['user', 'guest'] as const) {
    test(`${role} sees the row and Details but no Edit, Delete or Add`, async ({ page, authSeed }) => {
      await loginAs(page, authSeed[role]);
      await page.goto(`/group?id=${seeded.a}`);
      const panel = page.locator('details#relations');
      const row = panel.locator(`li#relation-${seeded.rel}`);
      await expect(row).toBeVisible();
      await expect(row.getByRole('link', { name: /^Details/ })).toBeVisible();
      await expect(row.getByRole('link', { name: /^Edit/ })).toHaveCount(0);
      await expect(row.locator('input[type="submit"]')).toHaveCount(0);
      await expect(panel.getByRole('link', { name: /^Add (outgoing|incoming)/ })).toHaveCount(0);
      await expect(panel.getByRole('link', { name: /^See all/ }).first()).toBeVisible();
    });
  }

  test('an uncategorised group shows the editor a link and a guest nothing', async ({ page, authSeed }) => {
    await loginAs(page, authSeed.admin);
    const csrf = (await (await page.request.get('/v1/auth/me')).json()).csrfToken as string;
    const r = await page.request.post('/v1/group', { headers: { 'X-CSRF-Token': csrf }, data: { name: `Uncat_${Date.now()}`, ownerId: authSeed.scopeGroupId } });
    expect(r.ok()).toBe(true);
    const id = (await r.json()).ID as number;
    await loginAs(page, authSeed.editor);
    await page.goto(`/group?id=${id}#relations`);
    await expect(page.locator('details#relations')).toContainText('Relations connect groups that have a category.');
    await expect(page.locator('details#relations').getByRole('link', { name: /^Edit this group/ })).toBeVisible();
    await loginAs(page, authSeed.guest);
    await page.goto(`/group?id=${id}#relations`);
    await expect(page.locator('details#relations')).not.toContainText('Relations connect groups that have a category.');
    await expect(page.locator('details#relations').getByRole('link', { name: /^Edit this group/ })).toHaveCount(0);
  });
});
