import { test, expect } from '../../fixtures/base.fixture';
import { expectNoViolations } from '../../helpers/accessibility/axe-helper';

test.describe('Concrete Category Schema end-to-end flow', () => {
  test('visual editor authoring, blocked write, conflict detection, resolution, and a11y', async ({
    page,
    apiClient,
    request,
    baseURL,
  }) => {
    const suffix = Date.now();
    const advisorySchema = JSON.stringify({
      type: 'object',
      properties: {
        status: { type: 'string', enum: ['draft', 'published'] },
        notes: { type: 'string' },
      },
      required: ['status'],
    });

    // 1. Create an advisory Category and a legacy non-conforming Group + conforming Group.
    const cat = await apiClient.createCategory(`ConcreteCat-${suffix}`, 'Concrete schema test', {
      MetaSchema: advisorySchema,
    });
    const badGroup = await apiClient.createGroup({
      name: `BadGroup-${suffix}`,
      categoryId: cat.ID,
      meta: JSON.stringify({ status: 'legacy-invalid', notes: 42 }),
    });
    const goodGroup = await apiClient.createGroup({
      name: `GoodGroup-${suffix}`,
      categoryId: cat.ID,
      meta: JSON.stringify({ status: 'published', notes: 'ok' }),
    });

    // 2. Open Category edit page, launch Visual Schema Editor, mark `status` as Concrete via checkbox.
    await page.goto(`/category/edit?id=${cat.ID}`);
    await page.waitForLoadState('load');
    await page.locator('.visual-editor-btn').click();

    const dialog = page.getByRole('dialog', { name: 'Meta JSON Schema Editor' });
    await expect(dialog).toBeVisible();

    const treeStatusNode = dialog.locator('schema-tree-panel [role="treeitem"]', { hasText: 'status' }).first();
    await expect(treeStatusNode).toBeVisible();
    await treeStatusNode.click();

    const concreteCheckbox = dialog.locator('schema-detail-panel [data-testid="concrete-checkbox"]');
    await expect(concreteCheckbox).toBeVisible();
    await concreteCheckbox.check();

    // Tree shows the Concrete badge immediately.
    await expect(treeStatusNode.locator('.badge-concrete')).toHaveText('Concrete');

    // Apply modal changes and save the Category.
    await dialog.getByRole('button', { name: 'Apply Schema' }).click();
    await expect(dialog).toBeHidden();
    await page.locator('#template-editor-form button[type="submit"]').first().click();
    await page.waitForURL(new RegExp(`/category\\?id=${cat.ID}`));

    // 3. Category detail shows the Concrete Schema Conflicts panel with BadGroup flagged.
    const conflictsPanel = page.getByTestId('schema-conflicts-panel');
    await expect(conflictsPanel).toBeVisible();
    await expect(conflictsPanel).toContainText(`BadGroup-${suffix}`);
    await expect(conflictsPanel).not.toContainText(`GoodGroup-${suffix}`);

    // Axe WCAG check on Category detail page with conflicts panel visible.
    await expectNoViolations(page);

    // 4. Non-conforming API write is rejected with HTTP 400 + concrete_schema_violation.
    const badResp = await request.post(`${baseURL}/v1/group`, {
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      data: {
        Name: `Rejected-${suffix}`,
        CategoryId: cat.ID,
        Meta: JSON.stringify({ status: 'not-allowed', notes: 123 }),
      },
    });
    expect(badResp.status()).toBe(400);
    const badJson = await badResp.json();
    expect(badJson.code).toBe('concrete_schema_violation');
    expect(Array.isArray(badJson.violations)).toBe(true);
    expect(badJson.violations.length).toBeGreaterThan(0);

    // Conforming concrete field + arbitrary advisory field succeeds.
    const okResp = await request.post(`${baseURL}/v1/group`, {
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      data: {
        Name: `Accepted-${suffix}`,
        CategoryId: cat.ID,
        Meta: JSON.stringify({ status: 'draft', notes: 9999 }),
      },
    });
    expect(okResp.status()).toBe(200);

    // 5. Groups list with HasSchemaConflict=true shows BadGroup with badge and hides GoodGroup.
    await page.goto(`/groups?categories=${cat.ID}&HasSchemaConflict=true`);
    await expect(page.getByText(`BadGroup-${suffix}`)).toBeVisible();
    await expect(page.getByTestId('schema-conflict-badge').first()).toHaveText('Schema conflict');
    await expect(page.getByText(`GoodGroup-${suffix}`)).toHaveCount(0);

    // 6. Group detail shows the entity conflict callout banner and passes axe WCAG check.
    await page.goto(`/group?id=${badGroup.ID}`);
    const entityBanner = page.getByTestId('entity-schema-conflict-banner');
    await expect(entityBanner).toBeVisible();
    await expect(entityBanner).toContainText('Concrete schema conflict');
    await expectNoViolations(page);

    // 7. Fix BadGroup via edit form -> conflict clears on Group detail and Category detail.
    await page.goto(`/group/edit?id=${badGroup.ID}`);
    await expect(page.getByTestId('entity-schema-conflict-banner')).toBeVisible();
    const statusSelect = page.locator('#field-status');
    await statusSelect.selectOption({ label: 'published' });
    await page.locator('#entity-form button[type="submit"]').first().click();
    await page.waitForURL(new RegExp(`/group\\?id=${badGroup.ID}`));

    await expect(page.getByTestId('entity-schema-conflict-banner')).toHaveCount(0);
    await page.goto(`/category?id=${cat.ID}`);
    await expect(page.getByTestId('schema-conflicts-panel')).toContainText('All conforming');
  });
});
