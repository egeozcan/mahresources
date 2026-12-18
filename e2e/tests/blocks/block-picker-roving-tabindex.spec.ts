import { test, expect } from '../../fixtures/base.fixture';

/**
 * The add-block picker is a combobox over a listbox. Focus stays in the search
 * input; the highlighted option is named by aria-activedescendant and carries
 * aria-selected. Options are not tab stops, so there is no roving tabindex to
 * go stale: the arrow keys always advance from the highlighted option.
 */
test.describe('Add-block picker active descendant', () => {
  let noteId: number;

  test.beforeAll(async ({ apiClient }) => {
    const category = await apiClient.createCategory(
      `Picker Focus Category ${Date.now()}`,
      'Category for picker focus tests',
    );
    const ownerGroup = await apiClient.createGroup({
      name: `Picker Focus Owner ${Date.now()}`,
      categoryId: category.ID,
    });
    const note = await apiClient.createNote({
      name: 'Picker Focus Note',
      description: 'Note for picker focus tests',
      ownerId: ownerGroup.ID,
    });
    noteId = note.ID;
  });

  test('ArrowDown advances the active descendant and focus stays in the input', async ({ page, baseURL }) => {
    await page.goto(`${baseURL}/note?id=${noteId}`);
    await page.waitForLoadState('load');

    await page.locator('button:has-text("Edit Blocks")').click();
    await expect(page.locator('button:has-text("Done")')).toBeVisible();

    await page.locator('[data-testid="add-block-trigger"]').click();

    const options = page.locator('[role="option"][data-block-type]');
    await expect(options.first()).toBeVisible();
    const input = page.locator('[data-block-picker-input]');
    await expect(input).toBeFocused();

    const count = await options.count();
    expect(count).toBeGreaterThanOrEqual(3);

    await expect(options.first()).toHaveAttribute('aria-selected', 'true');
    await expect(input).toHaveAttribute('aria-activedescendant', (await options.first().getAttribute('id'))!);

    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('ArrowDown');

    await expect(options.nth(2)).toHaveAttribute('aria-selected', 'true');
    await expect(options.first()).toHaveAttribute('aria-selected', 'false');
    await expect(input).toHaveAttribute('aria-activedescendant', (await options.nth(2).getAttribute('id'))!);
    await expect(input).toBeFocused();
    // Options are not tab stops.
    for (let i = 0; i < count; i++) {
      await expect(options.nth(i)).not.toHaveAttribute('tabindex', '0');
    }

    await page.keyboard.press('ArrowUp');
    await expect(options.nth(1)).toHaveAttribute('aria-selected', 'true');
  });
});
