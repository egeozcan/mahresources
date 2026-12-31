import { test, expect } from '../fixtures/a11y.fixture';
import path from 'path';

const ASSET = (n: string) => path.join(__dirname, '../test-assets/', n);

test.describe('Group Statistics', () => {
  test('shows direct & subtree counts, storage, links, mobile responsiveness, and passes a11y', async ({ apiClient, page, checkA11y, checkComponentA11y }) => {
    const stamp = Date.now();
    const baseCat = await apiClient.createCategory(`Stats Base Cat ${stamp}`);
    const root = await apiClient.createGroup({ name: `Stats Root ${stamp}`, categoryId: baseCat.ID });
    const child = await apiClient.createGroup({ name: `Stats Child ${stamp}`, categoryId: baseCat.ID, ownerId: root.ID });
    const grand = await apiClient.createGroup({ name: `Stats Grand ${stamp}`, categoryId: baseCat.ID, ownerId: child.ID });
    const tag = await apiClient.createTag(`stats-e2e-tag-${stamp}`);

    const r1 = await apiClient.createResource({ filePath: ASSET('sample-image-21.png'), name: `R1 ${stamp}`, ownerId: root.ID });
    const r2 = await apiClient.createResource({ filePath: ASSET('sample-image-22.png'), name: `R2 ${stamp}`, ownerId: grand.ID });
    await apiClient.createNote({ name: `N1 ${stamp}`, description: 'root note', ownerId: root.ID });
    await apiClient.createNote({ name: `N2 ${stamp}`, description: 'grand note', ownerId: grand.ID });
    await apiClient.addTagsToGroups([root.ID], [tag.ID]);

    // Root group: Statistics auto-opens and shows direct + tree values.
    await page.goto(`/group?id=${root.ID}`);
    const statsSection = page.locator('details#statistics');
    await expect(statsSection).toBeVisible();
    await expect(statsSection).toHaveAttribute('open', '');

    const grid = statsSection.getByTestId('group-statistics-grid');
    await expect(grid).toContainText('1 direct');
    await expect(grid).toContainText('In tree: 2');
    await expect(grid).toContainText('2 in tree');
    await expect(grid).toContainText('depth 2');

    // Tree resources link drills down with includeSubgroups=true.
    const treeResLink = grid.locator(`a[href="/resources?ownerId=${root.ID}&includeSubgroups=true"]`);
    await expect(treeResLink).toHaveText('2');

    // Associations strip shows Tags count.
    const assoc = statsSection.getByTestId('group-statistics-associations');
    await expect(assoc).toContainText('Tags:');
    await expect(assoc).toContainText('1');

    // Keyboard toggle collapses and re-opens the Statistics section.
    const summary = statsSection.locator('summary');
    await summary.focus();
    await page.keyboard.press('Enter');
    await expect(statsSection).not.toHaveAttribute('open', /.*/);
    await page.keyboard.press('Enter');
    await expect(statsSection).toHaveAttribute('open', '');

    await checkComponentA11y('#statistics');

    // Mobile 390px viewport has no horizontal overflow.
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

    // Leaf group (grand) shows "Leaf group" and omits "In tree:", and passes full-page a11y.
    await page.setViewportSize({ width: 1280, height: 720 });
    await page.goto(`/group?id=${grand.ID}`);
    await expect(page.locator('details#statistics')).toHaveAttribute('open', '');
    await expect(page.getByTestId('group-statistics-grid')).toContainText('Leaf group');
    await expect(page.getByTestId('group-statistics-grid')).not.toContainText('In tree:');
    await checkA11y();

    await apiClient.deleteResource(r1.ID);
    await apiClient.deleteResource(r2.ID);
    await apiClient.deleteGroup(grand.ID);
    await apiClient.deleteGroup(child.ID);
    await apiClient.deleteGroup(root.ID);
    await apiClient.deleteCategory(baseCat.ID);
    await apiClient.deleteTag(tag.ID);
  });

  test('supports SectionConfig states (off, collapsed, open) and CustomStatistics override with [stats]', async ({ apiClient, page, checkA11y }) => {
    const stamp = Date.now();
    const cat = await apiClient.createCategory(`Stats Override Cat ${stamp}`, 'custom stats', {
      CustomStatistics:
        '<div class="custom-stats-probe">Tree resources: [stats metric="tree_resources" format="grouped"] · Size: [stats metric="tree_resource_size" format="filesize"] [conditional stat="tree_subgroups" gt="0"]· [stats metric="tree_subgroups" format="plural" one="subgroup" other="subgroups"][/conditional]</div>',
      CustomStatisticsCSS: '.custom-stats-probe { font-style: italic; }',
    });
    const root = await apiClient.createGroup({ name: `Stats Override Root ${stamp}`, categoryId: cat.ID });
    const child = await apiClient.createGroup({ name: `Stats Override Child ${stamp}`, categoryId: cat.ID, ownerId: root.ID });
    const r = await apiClient.createResource({ filePath: ASSET('sample-image-21.png'), name: `OR ${stamp}`, ownerId: child.ID });

    await page.goto(`/group?id=${root.ID}`);
    const statsSection = page.locator('details#statistics');
    await expect(statsSection).toHaveAttribute('open', '');
    await expect(statsSection.getByTestId('group-statistics-grid')).toHaveCount(0);

    const probe = statsSection.locator('.custom-stats-probe');
    await expect(probe).toContainText('Tree resources: 1');
    await expect(probe).toContainText('1 subgroup');
    await expect(probe).toHaveCSS('font-style', 'italic');
    await checkA11y();

    // SectionConfig statistics.state = "off" hides the section even with CustomStatistics set.
    const offCat = await apiClient.createCategory(`Stats Off Cat ${stamp}`, '', {
      CustomStatistics: '<div class="hidden-probe">[stats metric="own_resources"]</div>',
      SectionConfig: JSON.stringify({ statistics: { state: 'off' } }),
    });
    const offGroup = await apiClient.createGroup({ name: `Stats Off Group ${stamp}`, categoryId: offCat.ID });
    await page.goto(`/group?id=${offGroup.ID}`);
    await expect(page.locator('details#statistics')).toHaveCount(0);

    // SectionConfig statistics.state = "collapsed" collapses even with content.
    const collapsedCat = await apiClient.createCategory(`Stats Collapsed Cat ${stamp}`, '', {
      SectionConfig: JSON.stringify({ statistics: { state: 'collapsed' } }),
    });
    const collapsedGroup = await apiClient.createGroup({ name: `Stats Collapsed Group ${stamp}`, categoryId: collapsedCat.ID });
    await page.goto(`/group?id=${collapsedGroup.ID}`);
    await expect(page.locator('details#statistics')).toHaveCount(1);
    await expect(page.locator('details#statistics')).not.toHaveAttribute('open', /.*/);

    await apiClient.deleteResource(r.ID);
    await apiClient.deleteGroup(child.ID);
    await apiClient.deleteGroup(root.ID);
    await apiClient.deleteGroup(offGroup.ID);
    await apiClient.deleteGroup(collapsedGroup.ID);
    await apiClient.deleteCategory(cat.ID);
    await apiClient.deleteCategory(offCat.ID);
    await apiClient.deleteCategory(collapsedCat.ID);
  });
});
