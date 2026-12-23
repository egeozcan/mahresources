import { test, expect } from '../../fixtures/base.fixture';
import path from 'path';

test.describe('MRQL hints and the scope condition', () => {
  const runId = `${Date.now()}-${Math.random().toString(36).substring(2, 8)}`;
  const tag = `hinted-${runId}`;
  const typo = `hinteb-${runId}`;
  const home = `scope-home-${runId}`;
  const trash = `scope-trash-${runId}`;
  let homeId: number;

  test.beforeAll(async ({ apiClient }) => {
    await apiClient.createTag(tag);
    const category = await apiClient.createCategory(`scope-cat-${runId}`, '');
    homeId = (await apiClient.createGroup({ name: home, categoryId: category.ID })).ID;
    const trashId = (await apiClient.createGroup({ name: trash, categoryId: category.ID, ownerId: homeId })).ID;
    for (const [name, ownerId, file] of [
      [`kept-${runId}`, homeId, 'sample-image-12.png'], [`junk-${runId}`, trashId, 'sample-image-13.png'],
    ] as const) {
      await apiClient.createResource({ filePath: path.join(__dirname, '../../test-assets', file), name, ownerId });
    }
  });

  test('the editor hints at an unknown tag once the cursor has left it, without an error', async ({ page }) => {
    await page.goto('/mrql');
    const editor = page.locator('[data-testid="mrql-input"] .cm-content');
    const hints = page.getByTestId('mrql-hints');
    await editor.click();
    const validated = page.waitForResponse(r => r.url().includes('/v1/mrql/validate') && r.ok());
    await page.keyboard.insertText(`type = resource AND tags = "${typo}"`);
    // The cursor still touches the literal: it may be unfinished.
    await validated;
    await expect(hints).toBeHidden();

    await page.keyboard.insertText(' LIMIT 5');
    await expect(hints).toContainText(`No tag named "${typo}". Did you mean "${tag}"?`);

    await page.keyboard.press('Control+Enter');
    const results = page.locator('section[aria-label="Query results"]');
    await expect(results).toContainText(`No tag named "${typo}"`);
  });

  test('the filter bar shows the hint and describes the input with it', async ({ page }) => {
    await page.goto(`/resources?${new URLSearchParams({ mrql: `tags = "${typo}"` })}`);
    const hints = page.getByTestId('mrql-bar-hints');
    await expect(hints).toContainText(`Did you mean "${tag}"?`);
    const input = page.locator('.mrql-bar input[role="combobox"]');
    const id = await hints.getAttribute('id');
    await expect(input).toHaveAttribute('aria-describedby', new RegExp(id!));
    await expect(input).not.toHaveAttribute('aria-invalid', 'true');

    await input.fill(`tags = "${tag}" `);
    await expect(hints).toBeHidden();
  });

  test('the filter bar leaves out a group with everything below it', async ({ page }) => {
    await page.goto(`/resources?${new URLSearchParams({ mrql: `scope = ${homeId} AND scope != "${trash}"` })}`);
    await expect(page.locator(`a[title="kept-${runId}"]`)).toBeVisible();
    await expect(page.locator(`a[title="junk-${runId}"]`)).toHaveCount(0);
  });

  test('an unknown group in a scope condition is an error with a suggestion, and shows no rows', async ({ page }) => {
    await page.goto(`/resources?${new URLSearchParams({ mrql: `scope != "${trash}x"` })}`);
    await expect(page.locator('.mrql-bar')).toContainText(`scope group not found: "${trash}x". Did you mean "${trash}"?`);
    await expect(page.locator(`a[title="kept-${runId}"]`)).toHaveCount(0);
  });
});
