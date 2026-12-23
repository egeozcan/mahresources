/**
 * Accessibility of [mrql format="table"]: column and row headers, and a scroll
 * area that a keyboard user can reach and scroll when the table is wider than
 * the page.
 */
import { test, expect } from '../../fixtures/a11y.fixture';

test.describe('[mrql format="table"] accessibility', () => {
  const stamp = Date.now();
  let categoryId: number;
  let ownerId: number;
  let childId: number;
  let tagId: number;

  test.beforeAll(async ({ apiClient }) => {
    const tag = await apiClient.createTag(`table-tag-${stamp}`);
    tagId = tag.ID;
    const category = await apiClient.createCategory(`Table A11y ${stamp}`, 'table a11y', {
      CustomHeader: `[mrql query='type = group' format="table" columns="name, created, updated, parent, category, tags, children.count, guid, id" labels="Task"]
        <div class="plain">[mrql query='type = group' format="table"]</div>`,
    });
    categoryId = category.ID;
    const owner = await apiClient.createGroup({ name: `Table Owner ${stamp}`, categoryId });
    ownerId = owner.ID;
    const child = await apiClient.createGroup({ name: `Table Child ${stamp}`, categoryId, ownerId, tags: [tagId] });
    childId = child.ID;
  });

  test.afterAll(async ({ apiClient }) => {
    if (childId) await apiClient.deleteGroup(childId).catch(() => {});
    if (ownerId) await apiClient.deleteGroup(ownerId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
    if (tagId) await apiClient.deleteTag(tagId).catch(() => {});
  });

  test('tables have headers and a named scroll area, and no violations', async ({ page, checkA11y }) => {
    await page.goto(`/group?id=${ownerId}`);
    await page.waitForLoadState('load');

    const scrollAreas = page.getByRole('group', { name: 'Results' });
    await expect(scrollAreas).toHaveCount(2);
    const table = scrollAreas.first().getByRole('table');
    await expect(table.getByRole('columnheader')).toHaveText(['Task', 'Created', 'Updated', 'Parent', 'Category', 'Tags', 'Children count', 'GUID', 'ID']);
    const child = table.getByRole('row').filter({ has: page.getByRole('rowheader', { name: `Table Child ${stamp}` }) });
    await expect(child.getByRole('cell').nth(2)).toHaveText(`Table Owner ${stamp}`);
    await expect(child.getByRole('cell').nth(4)).toHaveText(`table-tag-${stamp}`);
    await expect(page.locator('.plain').getByRole('columnheader')).toHaveText(['Name', 'Type', 'Description']);
    await checkA11y();
  });

  test('a wide table scrolls from the keyboard', async ({ page }) => {
    await page.setViewportSize({ width: 480, height: 800 });
    await page.goto(`/group?id=${ownerId}`);
    await page.waitForLoadState('load');
    const scrollArea = page.getByRole('group', { name: 'Results' }).first();
    await scrollArea.focus();
    await expect(scrollArea).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect.poll(() => scrollArea.evaluate((el) => el.scrollLeft)).toBeGreaterThan(0);
  });
});
