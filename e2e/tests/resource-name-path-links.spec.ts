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
  let longPathId: number;
  let trailingSlashId: number;
  let singleTrailingId: number;
  let trailingSpaceId: number;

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

    const longPath = await apiClient.createResource({
      filePath: uniqueAssetFile(sample),
      name: `${prefixRoot}/a-very-long-folder-name/an-even-longer-directory-quite-long-yes/mid-one/mid-two/mid-three/then-others/then-a-fifth/the-leaf.jpg`,
    });
    longPathId = longPath.ID;
    createdIds.push(longPathId);

    const trailingSlash = await apiClient.createResource({
      filePath: uniqueAssetFile(sample),
      name: `${prefixRoot}/trailing-dir/sub-dir/`,
    });
    trailingSlashId = trailingSlash.ID;
    createdIds.push(trailingSlashId);

    const singleTrailing = await apiClient.createResource({
      filePath: uniqueAssetFile(sample),
      name: `/single-trailing-${runId}/`,
    });
    singleTrailingId = singleTrailing.ID;
    createdIds.push(singleTrailingId);

    const trailingSpace = await apiClient.createResource({
      filePath: uniqueAssetFile(sample),
      name: `${prefixRoot}/space-dir/keep-space.jpg `,
    });
    trailingSpaceId = trailingSpace.ID;
    createdIds.push(trailingSpaceId);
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

  test('clicking a path segment on detail page filters resources by prefix and preserves filters when navigating up', async ({ page }) => {
    await page.goto(`/resource?id=${deepId}`);
    await page.waitForLoadState('load');

    const heading = page.locator('h1#page-title');
    await expect(heading).toContainText(`${prefixRoot}/bar/fizz/buzz/1.jpg`);
    const barLink = heading.locator('a.resource-name-path-link', { hasText: 'bar' });
    await expect(barLink).toBeVisible();
    await expect(barLink).toHaveAttribute('href', `/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}`);
    await expect(barLink).toHaveAttribute('aria-label', `bar — resources starting with ${prefixRoot}/bar/`);

    await expectNoViolations(page);

    // Click "bar" -> lands on /resources?NamePrefix=<prefixRoot>/bar/
    await barLink.click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).searchParams.get('NamePrefix')).toBe(`${prefixRoot}/bar/`);

    // Sidebar NamePrefix input, active prefix bar, and disabled MRQL editor handoff reflect the filter.
    await expect(page.locator('input[name="NamePrefix"]')).toHaveValue(`${prefixRoot}/bar/`);
    const prefixBar = page.getByTestId('name-prefix-bar');
    await expect(prefixBar).toBeVisible();
    const mrqlEditorControl = page.locator('.mrql-bar [role="link"]', { hasText: 'Edit in MRQL editor' });
    await expect(mrqlEditorControl).toHaveAttribute('aria-disabled', 'true');
    await expect(mrqlEditorControl).not.toHaveAttribute('href', /.+/);

    // Only resources starting with <prefixRoot>/bar/ are listed.
    await expect(page.locator(`.card-title a[href="/resource?id=${deepId}"]`)).toBeVisible();
    await expect(page.locator(`.card-title a[href="/resource?id=${siblingId}"]`)).toBeVisible();
    await expect(page.locator(`.card-title a[href="/resource?id=${otherBranchId}"]`)).toHaveCount(0);
    await expect(page.locator(`.card-title a[href="/resource?id=${plainId}"]`)).toHaveCount(0);

    await expectNoViolations(page);

    // With an unrelated filter (?Name=other), clicking parent segment preserves Name and widens NamePrefix.
    await page.goto(`/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}&Name=other&page=1`);
    await page.waitForLoadState('load');
    const rootSegmentName = prefixRoot.slice(1);
    const parentHref = await prefixBar.locator('a.resource-name-path-link', { hasText: rootSegmentName }).getAttribute('href');
    expect(parentHref).toBeTruthy();
    const parsedParent = new URL(parentHref!, page.url());
    expect(parsedParent.searchParams.get('NamePrefix')).toBe(`${prefixRoot}/`);
    expect(parsedParent.searchParams.get('Name')).toBe('other');
    expect(parsedParent.searchParams.has('page')).toBe(false);

    // Navigate directly to <prefixRoot>/ and verify drill-down on a card.
    await page.goto(`/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/`)}`);
    await page.waitForLoadState('load');
    await expect(page.locator(`.card-title a[href="/resource?id=${otherBranchId}"]`)).toBeVisible();
    await expect(page.locator(`.card-title a[href="/resource?id=${plainId}"]`)).toHaveCount(0);

    const deepCard = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${deepId}"]`),
    });
    await deepCard.locator('.card-title a.resource-name-path-link', { hasText: 'buzz' }).click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).searchParams.get('NamePrefix')).toBe(`${prefixRoot}/bar/fizz/buzz/`);
    await expect(page.locator(`.card-title a[href="/resource?id=${deepId}"]`)).toBeVisible();
    await expect(page.locator(`.card-title a[href="/resource?id=${siblingId}"]`)).toHaveCount(0);

    // Clicking the leaf filename on the card opens the resource detail page.
    await page.locator(`.card-title a[href="/resource?id=${deepId}"]`).click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).pathname).toBe('/resource');
    expect(new URL(page.url()).searchParams.get('id')).toBe(String(deepId));
  });

  test('long paths keep direct resource link visible and expandable in thumbnails, details, and contact sheet', async ({ page }) => {
    const query = `NamePrefix=${encodeURIComponent(`${prefixRoot}/a-very-long-folder-name/`)}`;

    // 1. Thumbnails view (including narrow 390px viewport and forced-colors mode)
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`/resources?${query}`);
    await page.waitForLoadState('load');

    const thumbLeaf = page.locator(`.card-title a[href="/resource?id=${longPathId}"]`);
    await expect(thumbLeaf).toBeVisible();
    await expect(thumbLeaf).toHaveText('the-leaf.jpg');

    // Collapsed hidden segments button expands on click and moves focus to first revealed segment.
    const expandBtn = page.locator('article.resource-card button.resource-name-path-expand').first();
    await expect(expandBtn).toBeVisible();
    await expandBtn.click();
    await expect(page.locator('article.resource-card a.resource-name-path-link', { hasText: 'mid-one' }).first()).toBeVisible();

    // Forced colors emulation passes axe checks with visible focusable links.
    await page.emulateMedia({ forcedColors: 'active' });
    await thumbLeaf.focus();
    await expect(thumbLeaf).toBeFocused();
    await page.emulateMedia({ forcedColors: 'none' });

    // 2. Details table view: leaf link must lie inside its table cell bounds (not clipped at x=768px).
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`/resources/details?${query}`);
    await page.waitForLoadState('load');
    const cell = page.locator('td.detail-table-name', {
      has: page.locator(`a[href="/resource?id=${longPathId}"]`),
    });
    const detailsLeaf = cell.locator(`a[href="/resource?id=${longPathId}"]`);
    await expect(detailsLeaf).toBeVisible();
    const cellBox = await cell.boundingBox();
    const leafBox = await detailsLeaf.boundingBox();
    expect(cellBox).not.toBeNull();
    expect(leafBox).not.toBeNull();
    expect(leafBox!.x).toBeGreaterThanOrEqual(cellBox!.x - 1);
    expect(leafBox!.x + leafBox!.width).toBeLessThanOrEqual(cellBox!.x + cellBox!.width + 2);

    // 3. Contact-sheet (/resources/simple) view: leaf link is visible and clickable when focused/hovered.
    await page.goto(`/resources/simple?${query}`);
    await page.waitForLoadState('load');
    const simpleLeaf = page.locator(`.card-title a[href="/resource?id=${longPathId}"]`);
    await simpleLeaf.focus();
    await expect(simpleLeaf).toBeVisible();
    await expect(simpleLeaf).toBeFocused();
  });

  test('trailing-slash names keep directory destinations consistent and expose a direct resource link', async ({ page }) => {
    await page.goto(`/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/trailing-dir/`)}`);
    await page.waitForLoadState('load');

    const card = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${trailingSlashId}"]`),
    });
    const subDirLink = card.locator('.card-title a.resource-name-path-link', { hasText: 'sub-dir' });
    await expect(subDirLink).toHaveAttribute('href', `/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/trailing-dir/sub-dir/`)}`);

    const openLink = card.locator(`.card-title a.resource-name-path-open-link[href="/resource?id=${trailingSlashId}"]`);
    await expect(openLink).toBeVisible();
    await openLink.click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).pathname).toBe('/resource');
    expect(new URL(page.url()).searchParams.get('id')).toBe(String(trailingSlashId));

    // Single-segment trailing-slash resource also exposes both its directory prefix link and Open link.
    await page.goto(`/resources?NamePrefix=${encodeURIComponent('/single-trailing-')}`);
    await page.waitForLoadState('load');
    const singleCard = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${singleTrailingId}"]`),
    });
    await expect(singleCard.locator('.card-title a.resource-name-path-link')).toHaveCount(1);
    await expect(singleCard.locator(`.card-title a.resource-name-path-open-link[href="/resource?id=${singleTrailingId}"]`)).toBeVisible();
  });

  test('timeline preview fragment does not emit /resources.body prefix links', async ({ page }) => {
    await page.goto(`/resources/timeline?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}`);
    await page.waitForLoadState('load');

    // Main timeline page shows the active prefix bar linking to /resources/timeline.
    const prefixBar = page.getByTestId('name-prefix-bar');
    await expect(prefixBar).toBeVisible();
    const parentHref = await prefixBar.locator('a.resource-name-path-link').first().getAttribute('href');
    expect(parentHref).toContain('/resources/timeline?');
    expect(parentHref).not.toContain('.body');

    // Directly fetching the .body fragment used by timeline previews must not emit /resources.body links.
    const bodyResp = await page.request.get(`/resources.body?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}`);
    expect(bodyResp.ok()).toBe(true);
    const bodyHtml = await bodyResp.text();
    expect(bodyHtml).not.toContain('/resources.body?');
    expect(bodyHtml).not.toContain('data-testid="name-prefix-bar"');
  });

  test('inline rename supports plain -> path -> plain -> path, updates copy/preview metadata, and no-ops on unchanged whitespace', async ({ page, apiClient }) => {
    // 1. Opening and blurring the editor on a name with trailing whitespace must send zero POSTs.
    let editNamePosts = 0;
    page.on('request', (req) => {
      if (req.method() === 'POST' && req.url().includes('/v1/resource/editName')) {
        editNamePosts++;
      }
    });

    await page.goto(`/resource?id=${trailingSpaceId}`);
    await page.waitForLoadState('load');
    const spaceEditor = page.locator('h1 inline-edit').first();
    await spaceEditor.locator('button.edit-button').click();
    await spaceEditor.locator('input').press('Tab');
    await page.waitForTimeout(300);
    expect(editNamePosts).toBe(0);
    expect((await apiClient.getResource(trailingSpaceId)).Name).toBe(`${prefixRoot}/space-dir/keep-space.jpg `);

    // 2. Plain -> path -> plain -> path without reload, plus preview & copy metadata sync.
    const sample = path.join(__dirname, '../test-assets/sample-image.png');
    const renameRun = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
    const created = await apiClient.createResource({
      filePath: uniqueAssetFile(sample),
      name: `plain-start-${renameRun}.jpg`,
    });
    createdIds.push(created.ID);

    await page.goto(`/resource?id=${created.ID}`);
    await page.waitForLoadState('load');

    const heading = page.locator('h1#page-title');
    const inlineEdit = heading.locator('inline-edit').first();
    const metaName = page.locator('[aria-label="Resource metadata"] [data-entity-field="name"]');
    const previewLink = page.getByTestId('resource-main-preview');
    const openOriginal = page.getByTestId('resource-open-original');

    const renameTo = async (nextName: string) => {
      await inlineEdit.locator('button.edit-button').click();
      const input = inlineEdit.locator('input');
      await input.fill(nextName);
      await input.press('Enter');
      await expect
        .poll(async () => (await apiClient.getResource(created.ID)).Name, { timeout: 10000 })
        .toBe(nextName);
    };

    // plain -> path
    const path1 = `/rename-a-${renameRun}/dir1/item.jpg`;
    await renameTo(path1);
    const href1 = `/resources?NamePrefix=${encodeURIComponent(`/rename-a-${renameRun}/dir1/`)}`;
    await expect(heading.locator('a.resource-name-path-link', { hasText: 'dir1' })).toHaveAttribute('href', href1);
    await expect(metaName.locator('a.resource-name-path-link', { hasText: 'dir1' })).toHaveAttribute('href', href1);
    await expect(metaName).toHaveAttribute('data-raw-name', path1);
    await expect(previewLink).toHaveAttribute('data-resource-name', path1);
    await expect(openOriginal).toHaveAttribute('aria-label', `Open original file for ${path1}`);

    // path -> plain
    const plain2 = `plain-mid-${renameRun}.jpg`;
    await renameTo(plain2);
    await expect(heading.locator('a.resource-name-path-link')).toHaveCount(0);
    await expect(heading).toContainText(plain2);
    await expect(metaName.locator('a.resource-name-path-link')).toHaveCount(0);
    await expect(metaName).toHaveAttribute('data-raw-name', plain2);
    await expect(previewLink).toHaveAttribute('data-resource-name', plain2);

    // plain -> path again
    const path3 = `/rename-b-${renameRun}/dir2/final.jpg`;
    await renameTo(path3);
    const href3 = `/resources?NamePrefix=${encodeURIComponent(`/rename-b-${renameRun}/dir2/`)}`;
    await expect(heading.locator('a.resource-name-path-link', { hasText: 'dir2' })).toHaveAttribute('href', href3);
    await expect(metaName.locator('a.resource-name-path-link', { hasText: 'dir2' })).toHaveAttribute('href', href3);
    await expect(previewLink).toHaveAttribute('data-resource-name', path3);

    // Lightbox opens with the updated name immediately without reloading.
    await previewLink.click();
    await expect(page.locator('[role="dialog"]').first()).toHaveAttribute('aria-label', path3);
  });
});
