/**
 * The Section Visibility form is a map of the detail page: switches sit where
 * their section renders, collapsible sections carry an Auto / Open / Collapsed /
 * Hidden switch, and a list card preview follows the card-affecting switches.
 */
import { test, expect } from '../../fixtures/base.fixture';

test.describe('Section Visibility page map', () => {
  test('a collapsible state round-trips, and Hidden disables its inner switches', async ({ page, apiClient, categoryPage }) => {
    const cat = await apiClient.createCategory(`SV Map ${Date.now()}`, 'map');
    await categoryPage.gotoEdit(cat.ID);
    const map = page.locator('fieldset').filter({ has: page.locator('legend:text-is("Section Visibility")') });

    const own = map.getByRole('radiogroup', { name: 'Own Entities visibility' });
    const relations = map.getByRole('radiogroup', { name: 'Relations visibility' });
    await expect(own.getByRole('radio', { name: 'Auto' })).toBeChecked();

    const ownPanel = map.getByRole('group', { name: 'Own Entities' });
    const subGroups = ownPanel.getByLabel('Sub-groups', { exact: true });
    await expect(subGroups).toBeEnabled();
    await own.getByText('Hidden', { exact: true }).click();
    await expect(own.getByRole('radio', { name: 'Hidden' })).toBeChecked();
    await expect(subGroups).toBeDisabled();
    await own.getByText('Open', { exact: true }).click();
    await expect(subGroups).toBeEnabled();
    await subGroups.uncheck();

    // Arrow keys move within one radio group: the radios share a name.
    await relations.getByRole('radio', { name: 'Auto' }).focus();
    await page.keyboard.press('ArrowRight');
    await page.keyboard.press('ArrowRight');
    await expect(relations.getByRole('radio', { name: 'Collapsed' })).toBeChecked();

    // Only the hidden SectionConfig input posts; the radios have no form owner.
    const posted = page.waitForRequest((r) => r.method() === 'POST' && /\/v1\/category\b/.test(r.url()));
    await categoryPage.save();
    const body = new URLSearchParams((await posted).postData() ?? '');
    expect([...body.keys()].filter((k) => k.startsWith('sv-'))).toEqual([]);
    const config = JSON.parse(body.get('SectionConfig') ?? '{}');
    expect(config.ownEntities).toMatchObject({ state: 'open', ownGroups: false });
    expect(config.relations).toMatchObject({ state: 'collapsed' });

    await categoryPage.gotoEdit(cat.ID);
    await expect(own.getByRole('radio', { name: 'Open' })).toBeChecked();
    await expect(relations.getByRole('radio', { name: 'Collapsed' })).toBeChecked();
    await expect(ownPanel.getByLabel('Sub-groups', { exact: true })).not.toBeChecked();

    await apiClient.deleteCategory(cat.ID);
  });

  test('the list card preview follows the switches marked Card', async ({ page, apiClient, categoryPage }) => {
    const cat = await apiClient.createCategory(`SV Card ${Date.now()}`, 'card');
    await categoryPage.gotoEdit(cat.ID);
    const map = page.locator('fieldset').filter({ has: page.locator('legend:text-is("Section Visibility")') });
    const description = map.getByLabel('Description', { exact: true });
    await expect(description).toHaveAccessibleDescription(/Also changes list cards/);

    const preview = map.locator('.sv-card .sv-card-text');
    await expect(preview).not.toHaveClass(/sv-card-part--off/);
    await description.uncheck();
    await expect(preview).toHaveClass(/sv-card-part--off/);
    // A section that does not reach cards says nothing about them.
    await expect(map.getByLabel('Merge', { exact: true })).not.toHaveAccessibleDescription(/list cards/);

    await apiClient.deleteCategory(cat.ID);
  });

  for (const [path, sidebarOnly] of [
    ['/resourceCategory/new', 'Preview Image'],
    ['/noteType/new', 'Share & Actions'],
  ] as const) {
    test(`${path} places its own sections in the sidebar`, async ({ page }) => {
      await page.goto(path);
      await page.waitForLoadState('load');
      const sidebar = page.getByRole('group', { name: 'Sidebar' });
      await expect(sidebar.getByLabel(sidebarOnly, { exact: true })).toBeChecked();
      await expect(page.getByRole('group', { name: 'Main column' }).getByLabel(sidebarOnly, { exact: true })).toHaveCount(0);
    });
  }
});
