/**
 * Plugin navigation under access control: a group-confined guest sees only the
 * plugins opened to it, in the dropdown, in /plugins and in its .json and .body
 * forms; a guest with nothing opened has no Plugins button; an unconfined editor
 * sees every section; and a plugin disabled mid-session leaves the guest's next
 * load.
 */
import { test, expect, loginAs } from '../../fixtures/auth.fixture';
import type { APIRequestContext, Page } from '@playwright/test';

async function csrf(page: Page): Promise<Record<string, string>> {
  const me = await (await page.request.get('/v1/auth/me')).json();
  return { 'X-CSRF-Token': me.csrfToken };
}

async function adminPost(page: Page, path: string, form: Record<string, string>) {
  const res = await page.request.post(path, { headers: await csrf(page), form });
  expect(res.ok(), `${path} ${await res.text()}`).toBe(true);
}

async function setScopedAccess(page: Page, name: string, allowed: boolean) {
  await adminPost(page, '/v1/plugin/scopedAccess', { name, allowed: String(allowed) });
}

async function pluginState(request: APIRequestContext, name: string): Promise<boolean> {
  const res = await request.get('/v1/plugins/manage');
  const rows = await res.json();
  return !!rows.find((r: any) => r.name === name)?.enabled;
}

test.describe('plugin page access', () => {
  test.describe.configure({ mode: 'serial' });

  const before: Record<string, boolean> = {};

  test.beforeEach(async ({ page, authSeed }) => {
    await loginAs(page, authSeed.admin);
    for (const name of ['test-pages', 'test-pages-lite']) {
      before[name] = await pluginState(page.request, name);
      if (!before[name]) await adminPost(page, '/v1/plugin/enable', { name });
    }
  });

  test.afterEach(async ({ page, authSeed }) => {
    await loginAs(page, authSeed.admin);
    for (const name of ['test-pages', 'test-pages-lite']) {
      try {
        await setScopedAccess(page, name, false);
      } catch {
        // The plugin was already disabled by the test.
      }
      if (!before[name] && (await pluginState(page.request, name))) {
        await adminPost(page, '/v1/plugin/disable', { name });
      }
    }
  });

  test('a confined guest sees only the opened plugin in the dropdown and the directory', async ({ page, authSeed }) => {
    await loginAs(page, authSeed.admin);
    await setScopedAccess(page, 'test-pages', true);

    await loginAs(page, authSeed.guest);
    await page.goto('/notes');
    const desktop = page.locator('.navbar-links');
    await desktop.getByRole('button', { name: /^Plugins/ }).click();
    const panel = desktop.locator('#plugins-nav-panel');
    await expect(panel.getByRole('group', { name: 'Test Pages' })).toBeVisible();
    await expect(panel.locator('[role="group"]')).toHaveCount(1);
    await expect(panel.getByRole('link', { name: 'Manage Plugins' })).toHaveCount(0);
    await expect(panel.locator('a[href^="/plugins/test-pages-lite"]')).toHaveCount(0);

    for (const suffix of ['.json', '.body', '']) {
      const res = await page.request.get(`/plugins${suffix}`, suffix === '.json' ? { headers: { Accept: 'application/json' } } : {});
      expect(res.status(), `/plugins${suffix}`).toBe(200);
      const text = await res.text();
      expect(text, `/plugins${suffix}`).toContain('test-pages');
      expect(text, `/plugins${suffix}`).not.toContain('test-pages-lite');
    }
    const json = await (await page.request.get('/plugins.json')).json();
    expect(json.pluginDirectory.map((g: any) => g.name)).toEqual(['test-pages']);

    await page.goto('/plugins');
    await expect(page.getByTestId('plugin-directory').getByRole('heading', { level: 2 })).toHaveCount(1);

    const open = await page.goto('/plugins/test-pages/alpha');
    expect(open?.status()).toBe(200);
    await expect(page.locator('#page-title')).toHaveText('Alpha');

    // The plugin that is not opened is refused, and a plugin that does not exist
    // is refused identically, so nothing leaks about what is installed.
    const closed = await page.request.get('/plugins/test-pages-lite/one');
    const missing = await page.request.get('/plugins/no-such-plugin/one');
    expect(closed.status()).toBe(403);
    expect(missing.status()).toBe(403);
    expect((await closed.text()).replaceAll('test-pages-lite', 'X')).toBe((await missing.text()).replaceAll('no-such-plugin', 'X'));

    const slash = await page.request.get('/plugins/', { maxRedirects: 0 });
    expect(slash.status()).toBe(301);
  });

  test('a guest with nothing opened has no Plugins button', async ({ page, authSeed }) => {
    await loginAs(page, authSeed.admin);
    await setScopedAccess(page, 'test-pages', false);
    await setScopedAccess(page, 'test-pages-lite', false);

    await loginAs(page, authSeed.guest);
    await page.goto('/notes');
    await expect(page.locator('.navbar-links').getByRole('button', { name: /^Plugins/ })).toHaveCount(0);
    await expect(page.locator('#navbar-mobile-panel').getByText('Plugins', { exact: true })).toHaveCount(0);

    const dir = await page.request.get('/plugins.json');
    expect(dir.status()).toBe(200);
    expect((await dir.json()).pluginDirectory).toEqual([]);
  });

  test('an editor outside any scope sees every section', async ({ page, authSeed }) => {
    await loginAs(page, authSeed.editor);
    // An editor's long menu and username fold the links behind the hamburger at 1280px.
    await page.setViewportSize({ width: 1920, height: 1000 });
    await page.goto('/notes');
    const desktop = page.locator('.navbar-links');
    await desktop.getByRole('button', { name: /^Plugins/ }).click();
    const panel = desktop.locator('#plugins-nav-panel');
    await expect(panel.getByRole('group', { name: 'Test Pages' })).toBeVisible();
    await expect(panel.getByRole('group', { name: 'test-pages-lite' })).toBeVisible();
    await expect(panel.getByRole('link', { name: 'Manage Plugins' })).toHaveCount(0);
  });

  test('disabling an opened plugin removes it from the guest next load', async ({ page, authSeed }) => {
    await loginAs(page, authSeed.admin);
    await setScopedAccess(page, 'test-pages', true);

    await loginAs(page, authSeed.guest);
    const first = await page.goto('/plugins/test-pages/alpha');
    expect(first?.status()).toBe(200);

    await loginAs(page, authSeed.admin);
    await adminPost(page, '/v1/plugin/disable', { name: 'test-pages' });

    await loginAs(page, authSeed.guest);
    // A confined caller is refused any plugin that is not opened to it, a disabled
    // one included, and the refusal is the same as for a plugin that never existed.
    const gone = await page.goto('/plugins/test-pages/alpha');
    expect(gone?.status()).toBe(403);
    expect(await page.getByText('Alpha').count()).toBe(0);
    await page.goto('/notes');
    await expect(page.locator('.navbar-links').getByRole('button', { name: /^Plugins/ })).toHaveCount(0);
  });
});
