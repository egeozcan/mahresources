import { test, expect, getWorkerBaseUrl } from '../../fixtures/base.fixture';

/**
 * Bug: When creating a relation fails with a validation error (the round trip
 * below uses a duplicate relation), the server
 * redirects back to /relation/new with FromGroupId, ToGroupId, and
 * GroupRelationTypeId preserved in the URL query parameters. However, the
 * Name and Description text fields are NOT included in the redirect URL,
 * so the user's typed text is silently lost.
 *
 * Expected: After a relation creation error, the Name and Description values
 * the user typed should be preserved so they can fix the issue and resubmit
 * without retyping.
 */
test.describe('Relation creation error preserves Name field', () => {
  let groupAId: number;
  let groupBId: number;
  let nocatId: number;
  let dupFromName: string;
  let dupToName: string;
  let dupTypeName: string;

  test.beforeAll(async ({ request, apiClient }) => {
    const baseUrl = getWorkerBaseUrl();
    const runId = Date.now();

    // An uncategorised group, made through the API directly: apiClient.createGroup
    // requires a category.
    const resA = await request.post(`${baseUrl}/v1/group`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: `name=NoCatGroupA-${runId}&Description=Group+without+category`,
    });
    nocatId = (await resA.json()).ID;

    // A duplicate relation is a failure reachable after valid picks, which the
    // form's narrowing no longer lets an uncategorised group reach.
    const cat = await apiClient.createCategory(`DupCat ${runId}`);
    dupFromName = `DupFrom ${runId}`;
    dupToName = `DupTo ${runId}`;
    dupTypeName = `dup type ${runId}`;
    groupAId = (await apiClient.createGroup({ name: dupFromName, categoryId: cat.ID })).ID;
    groupBId = (await apiClient.createGroup({ name: dupToName, categoryId: cat.ID })).ID;
    const type = await apiClient.createRelationType({ name: dupTypeName, fromCategoryId: cat.ID, toCategoryId: cat.ID });
    await apiClient.createRelation({ fromGroupId: groupAId, toGroupId: groupBId, relationTypeId: type.ID });
  });

  test('an uncategorised prefill is explained instead of failing late', async ({ page }) => {
    await page.goto(`/relation/new?FromGroupId=${nocatId}`);
    await expect(page.locator('.relation-form-notice')).toContainText('has no category, so no relation type fits it.');
    // With the From group picked, the Type picker lists nothing for it.
    const typeInput = page.getByRole('combobox', { name: 'Type', exact: true });
    const answered = page.waitForResponse((r) => r.url().includes('/v1/relationTypes') && r.url().includes(`ForFromGroup=${nocatId}`));
    await typeInput.fill('dup');
    // The search was narrowed by the prefilled group, and nothing fits it.
    expect(await (await answered).json()).toEqual([]);
    await expect(page.getByRole('option')).toHaveCount(0);
  });

  test('Name and Description are preserved after a relation creation error', async ({
    page,
  }) => {
    await page.goto('/relation/new');
    await page.waitForLoadState('load');

    const pick = async (combo: string, query: string, hasText: string) => {
      const input = page.getByRole('combobox', { name: combo, exact: true });
      await input.fill(query);
      const id = await input.getAttribute('id');
      await page.locator(`[role="option"][id^="${id}-result-"]`).filter({ hasText }).first().click();
    };
    await pick('From Group', dupFromName, dupFromName);
    await pick('Type', dupTypeName, dupTypeName);
    await pick('To Group', dupToName, dupToName);

    const nameInput = page.getByRole('textbox', { name: 'Name', exact: true });
    await nameInput.fill('My Important Relation');
    const descInput = page.getByRole('textbox', { name: 'Description' });
    await descInput.fill('Detailed description of this relation');

    // Submit the form: the same relation already exists, so the save fails.
    await page.getByRole('button', { name: 'Save' }).click();
    await page.waitForURL(/relation\/new.*Error=/);

    // The Name field should still contain the user's input.
    await expect(nameInput).toHaveValue('My Important Relation');
    // The Description field too (a markdown editor, so its text rather than an input value).
    await expect(descInput).toHaveText('Detailed description of this relation');
  });

  test.afterAll(async ({ request }) => {
    const baseUrl = getWorkerBaseUrl();
    for (const id of [groupAId, groupBId, nocatId]) {
      try {
        await request.delete(`${baseUrl}/v1/group?id=${id}`);
      } catch {
        /* ignore */
      }
    }
  });
});
