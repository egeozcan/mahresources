import { request as pwRequest } from '@playwright/test';
import { test, expect, loginAs, RoleCreds } from '../../fixtures/auth.fixture';
import { AUTH_ADMIN_USERNAME, AUTH_ADMIN_PASSWORD } from '../../fixtures/server-manager';

// #104: a group-limited user saving its own scope group through the ordinary
// edit page must keep the group's parent, which lies outside the user's subtree.
// The page used to render an empty Owner picker and post ownerId=, which
// detached the scope group from its parent.
test.describe('auth: saving the scope group keeps its parent', () => {
  test('a scoped user renames its scope group without detaching it', async ({ page, baseURL }) => {
    const admin = await pwRequest.newContext({ baseURL });
    const login = await admin.post('/v1/auth/login', {
      data: { username: AUTH_ADMIN_USERNAME, password: AUTH_ADMIN_PASSWORD },
    });
    expect(login.ok()).toBeTruthy();
    const csrf = (await (await admin.get('/v1/auth/me')).json()).csrfToken as string;
    const headers = { 'X-CSRF-Token': csrf, Accept: 'application/json' };
    const stamp = `${Date.now()}_${Math.floor(Math.random() * 1e6)}`;

    const mkGroup = async (name: string, ownerId?: number): Promise<number> => {
      const form: Record<string, string> = { name };
      if (ownerId !== undefined) form.ownerId = String(ownerId);
      const res = await admin.post('/v1/group', { headers, form });
      expect(res.ok(), `create group ${name}`).toBeTruthy();
      return (await res.json()).ID as number;
    };
    const parentId = await mkGroup(`sr_parent_${stamp}`);
    const rootId = await mkGroup(`sr_root_${stamp}`, parentId);

    const user: RoleCreds = { username: `sr_user_${stamp}`, password: 'password1', role: 'user' };
    const created = await admin.post('/v1/users', { headers, data: { ...user, scopeGroupId: rootId } });
    expect(created.ok(), await created.text()).toBeTruthy();

    await loginAs(page, user);
    await page.goto(`/group/edit?id=${rootId}`);
    await expect(page.getByTestId('owner-outside-access')).toBeVisible();
    await page.fill('input[name="name"]', `sr_root_renamed_${stamp}`);
    await Promise.all([
      page.waitForURL((url) => url.pathname === '/group' && url.searchParams.get('id') === String(rootId)),
      page.locator('form[action="/v1/group"] button[type="submit"]').first().click(),
    ]);

    const after = await (await admin.get(`/v1/group?id=${rootId}`, { headers })).json();
    expect(after.Name).toBe(`sr_root_renamed_${stamp}`);
    expect(after.OwnerId).toBe(parentId);
    await admin.dispose();
  });
});
