import { test, expect } from '../fixtures/base.fixture';
import path from 'path';
import { uniqueAssetFile } from '../helpers/unique-upload';
import { expectNoViolations } from '../helpers/accessibility/axe-helper';

test.describe('Clickable path segments on path-like resource names', () => {
  const createdIds: number[] = [];
  let prefixRoot: string;
  let deepId: number;
  let siblingId: number;
  let otherBranchId: number;
  let plainId: number;

  test.beforeAll(async ({ apiClient }) => {
    const runId = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
    prefixRoot = `/path-${runId}`;
    const sample = path.join(__dirname, '../test-assets/sample-image.png');

    const deep = await apiClient.createResource({
      filePath: uniqueAssetFile(sample),
      name: `${prefixRoot}/bar/fizz/buzz/1.jpg`,
    });
    deepId = deep.ID;
    createdIds.push(deepId);

    const sibling = await apiClient.createResource({
      filePath: uniqueAssetFile(sample),
      name: `${prefixRoot}/bar/other/2.jpg`,
    });
    siblingId = sibling.ID;
    createdIds.push(siblingId);

    const otherBranch = await apiClient.createResource({
      filePath: uniqueAssetFile(sample),
      name: `${prefixRoot}/baz/3.jpg`,
    });
    otherBranchId = otherBranch.ID;
    createdIds.push(otherBranchId);

    const plain = await apiClient.createResource({
      filePath: uniqueAssetFile(sample),
      name: `plain-${runId}.jpg`,
    });
    plainId = plain.ID;
    createdIds.push(plainId);
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of createdIds) {
      try {
        await apiClient.deleteResource(id);
      } catch {
        // Ignore cleanup errors
      }
    }
  });

  test('clicking a path segment on detail page filters resources by prefix and allows navigating up and down', async ({ page }) => {
    await page.goto(`/resource?id=${deepId}`);
    await page.waitForLoadState('load');

    // Full path is displayed in both <h1> and metadata Name card, with clickable segments.
    const heading = page.locator('h1#page-title');
    await expect(heading).toContainText(`${prefixRoot}/bar/fizz/buzz/1.jpg`);
    const barLink = heading.locator('a.resource-name-path-link', { hasText: 'bar' });
    await expect(barLink).toBeVisible();
    await expect(barLink).toHaveAttribute('href', `/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}`);

    // Detail page passes axe accessibility checks.
    await expectNoViolations(page);

    // Click "bar" -> lands on /resources?NamePrefix=<prefixRoot>/bar/
    await barLink.click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).searchParams.get('NamePrefix')).toBe(`${prefixRoot}/bar/`);

    // Sidebar NamePrefix input and active prefix bar reflect the filter.
    await expect(page.locator('input[name="NamePrefix"]')).toHaveValue(`${prefixRoot}/bar/`);
    const prefixBar = page.getByTestId('name-prefix-bar');
    await expect(prefixBar).toBeVisible();

    // Only resources starting with <prefixRoot>/bar/ are listed.
    await expect(page.locator(`.card-title a[href="/resource?id=${deepId}"]`)).toBeVisible();
    await expect(page.locator(`.card-title a[href="/resource?id=${siblingId}"]`)).toBeVisible();
    await expect(page.locator(`.card-title a[href="/resource?id=${otherBranchId}"]`)).toHaveCount(0);
    await expect(page.locator(`.card-title a[href="/resource?id=${plainId}"]`)).toHaveCount(0);

    // Filtered list page passes axe accessibility checks.
    await expectNoViolations(page);

    // Click parent segment in active prefix bar to widen to <prefixRoot>/
    const rootSegmentName = prefixRoot.slice(1);
    await prefixBar.locator('a.resource-name-path-link', { hasText: rootSegmentName }).click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).searchParams.get('NamePrefix')).toBe(`${prefixRoot}/`);
    await expect(page.locator(`.card-title a[href="/resource?id=${otherBranchId}"]`)).toBeVisible();
    await expect(page.locator(`.card-title a[href="/resource?id=${plainId}"]`)).toHaveCount(0);

    // Click "buzz" directly on the resource card to drill down to <prefixRoot>/bar/fizz/buzz/
    const deepCard = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${deepId}"]`),
    });
    await deepCard.locator('.card-title a.resource-name-path-link', { hasText: 'buzz' }).click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).searchParams.get('NamePrefix')).toBe(`${prefixRoot}/bar/fizz/buzz/`);
    await expect(page.locator(`.card-title a[href="/resource?id=${deepId}"]`)).toBeVisible();
    await expect(page.locator(`.card-title a[href="/resource?id=${siblingId}"]`)).toHaveCount(0);

    // Clicking the leaf filename on the card still opens the resource detail page.
    await page.locator(`.card-title a[href="/resource?id=${deepId}"]`).click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).pathname).toBe('/resource');
    expect(new URL(page.url()).searchParams.get('id')).toBe(String(deepId));
  });

  test('inline rename updates clickable path links in heading and metadata card without reload', async ({ page, apiClient }) => {
    const sample = path.join(__dirname, '../test-assets/sample-image.png');
    const renameRun = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
    const created = await apiClient.createResource({
      filePath: uniqueAssetFile(sample),
      name: `/rename-a-${renameRun}/old/item.jpg`,
    });
    createdIds.push(created.ID);

    await page.goto(`/resource?id=${created.ID}`);
    await page.waitForLoadState('load');

    const inlineEdit = page.locator('h1 inline-edit').first();
    await inlineEdit.locator('button.edit-button').click();
    const input = inlineEdit.locator('input');
    const renamed = `/rename-b-${renameRun}/next/item.jpg`;
    await input.fill(renamed);
    await input.press('Enter');

    await expect
      .poll(async () => (await apiClient.getResource(created.ID)).Name, { timeout: 10000 })
      .toBe(renamed);

    const expectedHref = `/resources?NamePrefix=${encodeURIComponent(`/rename-b-${renameRun}/next/`)}`;
    await expect(page.locator('h1 a.resource-name-path-link', { hasText: 'next' })).toHaveAttribute('href', expectedHref);
    const metaCell = page.locator('[aria-label="Resource metadata"] dt:text-is("Name") + dd');
    await expect(metaCell.locator('a.resource-name-path-link', { hasText: 'next' })).toHaveAttribute('href', expectedHref);
  });
});
