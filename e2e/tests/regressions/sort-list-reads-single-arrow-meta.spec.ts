import { test, expect } from '../../fixtures/base.fixture';

// The server accepts meta->'key' as well as meta->>'key' (SortColumnMatcher in
// models/database_scopes/db_utils.go), so a list URL using the single arrow sorts
// correctly. The sort widget only recognised the double arrow and showed an empty
// "-- Column --" row for it.
test.describe('Sort list reflects a single-arrow meta sort in the URL', () => {
  for (const sortBy of ["meta->'score' desc", "meta->>'score' desc"]) {
    test(`/resources?SortBy=${sortBy}`, async ({ page }) => {
      await page.goto(`/resources?SortBy=${encodeURIComponent(sortBy)}`);
      await expect(page.getByLabel('Sort column 1')).toHaveValue('__meta__');
      await expect(page.getByLabel('Custom property name for sort 1')).toHaveValue('score');
      await expect(page.getByLabel('Sort direction: descending')).toBeVisible();
    });
  }
});
