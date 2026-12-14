import { test, expect } from '../fixtures/base.fixture';

test.describe('/admin/settings', () => {
  test('renders every registered setting inside a task section with a nav link', async ({ page }) => {
    await page.goto('/admin/settings');
    // Level 2, not 1: /admin/settings rendered two <h1>s — partials/title.tpl's
    // "Settings" plus this "Runtime Settings" — and heading navigation reported two
    // page titles (UI bug hunt 2026-07-29, finding 110). The body heading is the one
    // that was demoted; title.tpl's h1 is every page's, and there is now exactly one.
    await expect(page.getByRole('heading', { name: 'Runtime Settings', level: 2 })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Settings', level: 1 })).toBeVisible();
    // Every runtime row sits in one of the page's task sections, and every
    // section has exactly one link in the section nav.
    const outsideSection = await page.locator('[data-testid^="setting-row-"]').evaluateAll(
      rows => rows.filter(row => !row.closest('[data-settings-section]')).length);
    expect(outsideSection).toBe(0);
    const sectionIds = await page.locator('section[data-settings-section]').evaluateAll(
      sections => sections.map(section => section.id));
    expect(sectionIds.length).toBeGreaterThanOrEqual(8);
    const nav = page.getByRole('navigation', { name: 'Settings sections' });
    for (const id of sectionIds) await expect(nav.locator(`a[href="#${id}"]`)).toHaveCount(1);

    // Compared against the registry rather than a literal: the claim is that the
    // page renders one row per registered setting, and a hardcoded number only
    // ever fails later for the uninteresting reason that a setting was added.
    const registered = await (await page.request.get('/v1/admin/settings')).json();
    const rowCount = await page.locator('[data-testid^="setting-row-"]').count();
    expect(rowCount).toBe(registered.filter((setting: any) => setting.group !== 'ai').length);
    await expect(page.getByRole('heading', { name: 'AI generation', level: 2 })).toBeVisible();
  });

  test('max_upload_size save + reset roundtrip', async ({ page, request }) => {
    await page.goto('/admin/settings');
    const row = page.locator('[data-testid="setting-row-max_upload_size"]');
    await expect(row).toBeVisible();

    // Save a 1 MiB override
    // Located by id, not by input type: WS3 finding 115 made numeric settings
    // type="number", so `input[type="text"]` now matches the Reason box first,
    // and this test would fill that instead — saving the value unchanged and
    // passing for the wrong reason.
    await row.locator('#setting-max_upload_size').fill('1048576');
    await row.getByPlaceholder('Reason (optional)').fill('e2e-save');
    await row.getByRole('button', { name: 'Save' }).click();
    // "Saved at <time>. <when it takes effect>": the old "took effect" was wrong
    // for settings that apply at the next sweep or render.
    await expect(row.getByText(/Saved at .*On the next upload\./)).toBeVisible({ timeout: 5000 });
    await expect(row.getByText('Changed from default')).toBeVisible();
    await expect(row.locator('#setting-max_upload_size')).toHaveValue('1 MB');

    // Verify via API
    const listResp = await request.get('/v1/admin/settings');
    expect(listResp.ok()).toBeTruthy();
    const list = await listResp.json();
    const mus = list.find((s: any) => s.key === 'max_upload_size');
    expect(mus).toBeTruthy();
    expect(mus.overridden).toBe(true);

    // Reset
    await row.getByRole('button', { name: 'Reset' }).click();
    await expect(row.getByText(/Reset to the startup default/)).toBeVisible({ timeout: 5000 });
    await expect(row.getByText('Changed from default')).not.toBeVisible();
    // Reset disappears with the override, so focus goes back to the value.
    await expect(row.locator('#setting-max_upload_size')).toBeFocused();
  });

  test('out-of-bounds value shows inline error; nothing persisted', async ({ page, request }) => {
    await page.goto('/admin/settings');
    const row = page.locator('[data-testid="setting-row-max_upload_size"]');

    // First ensure it's not overridden from a prior test
    const listRespBefore = await request.get('/v1/admin/settings');
    const listBefore = await listRespBefore.json();
    const musBefore = listBefore.find((s: any) => s.key === 'max_upload_size');
    if (musBefore?.overridden) {
      await request.delete('/v1/admin/settings/max_upload_size', {
        data: { reason: 'cleanup' },
      });
    }

    await page.reload();
    await row.locator('#setting-max_upload_size').fill('1');
    await row.getByRole('button', { name: 'Save' }).click();

    // The status region (role=status, aria-live=polite) shows the error
    const status = row.getByRole('status');
    await expect(status).toContainText('Out of bounds: allowed 1 KB to 1 TB, or 0 for unlimited.', { timeout: 5000 });

    // Nothing persisted — verify via API
    const listResp = await request.get('/v1/admin/settings');
    const list = await listResp.json();
    const mus = list.find((s: any) => s.key === 'max_upload_size');
    expect(mus.overridden).toBe(false);
  });

  test('requires-restart section lists restart-required settings and how to change them', async ({ page }) => {
    await page.goto('/admin/settings');
    const restart = page.locator('#section-restart');
    await expect(restart.getByRole('heading', { name: 'Requires restart' })).toBeVisible();
    await expect(restart.getByTestId('boot-row-bind-address')).toContainText('Bind address');
    await expect(restart.getByTestId('boot-row-bind-address')).toContainText('-bind-address or BIND_ADDRESS');
    await expect(restart.getByTestId('boot-row-file-save-path')).toContainText('File save path');
  });
});
