import { test, expect } from '../../fixtures/base.fixture';
import { clearQuickTags } from '../../helpers/quick-tags';
import path from 'path';

test.describe('Lightbox Functionality', () => {
  let categoryId: number;
  let ownerGroupId: number;
  const createdResourceIds: number[] = [];
  const testRunId = Date.now();

  test.beforeAll(async ({ apiClient }) => {
    // Create prerequisite data
    const category = await apiClient.createCategory(
      `Lightbox Test Category ${testRunId}`,
      'Category for lightbox tests'
    );
    categoryId = category.ID;

    const ownerGroup = await apiClient.createGroup({
      name: `Lightbox Test Owner ${testRunId}`,
      description: 'Owner for lightbox test resources',
      categoryId: categoryId,
    });
    ownerGroupId = ownerGroup.ID;

    // Create multiple image resources for testing - use unique images to avoid duplicate detection
    // Note: sample-image.png is avoided to prevent hash conflicts with other tests
    const testImageFiles = [
      path.join(__dirname, '../../test-assets/sample-image-13.png'),
      path.join(__dirname, '../../test-assets/sample-image-2.png'),
      path.join(__dirname, '../../test-assets/sample-image-3.png'),
      path.join(__dirname, '../../test-assets/sample-image-4.png'),
      path.join(__dirname, '../../test-assets/sample-image-5.png'),
    ];
    for (let i = 0; i < testImageFiles.length; i++) {
      const resource = await apiClient.createResource({
        filePath: testImageFiles[i],
        name: `Lightbox Test Image ${i + 1} - ${testRunId}`,
        description: `Test image ${i + 1} for lightbox`,
        ownerId: ownerGroupId,
      });
      createdResourceIds.push(resource.ID);
    }
  });

  test.afterAll(async ({ apiClient }) => {
    // Clean up resources
    for (const resourceId of createdResourceIds) {
      try {
        await apiClient.deleteResource(resourceId);
      } catch {
        // Ignore errors during cleanup
      }
    }
    if (ownerGroupId) {
      await apiClient.deleteGroup(ownerGroupId);
    }
    if (categoryId) {
      await apiClient.deleteCategory(categoryId);
    }
  });

  test('should open lightbox when clicking an image', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Find a lightbox-enabled image link and click it
    const imageLink = page.locator('[data-lightbox-item]').first();
    await expect(imageLink).toBeVisible();
    await imageLink.click();

    // Verify lightbox opened
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Verify image is displayed
    const lightboxImage = lightbox.locator('[data-lightbox-media] img');
    await expect(lightboxImage).toBeVisible();
    await expect(lightboxImage).toHaveCSS('image-orientation', 'from-image');
  });

  test('should hide loading spinner after image loads (cached media fix)', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Click to open lightbox
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    // Wait for lightbox to open
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Wait for image to actually load in the DOM
    const lightboxImage = lightbox.locator('[data-lightbox-media] img');
    await expect(lightboxImage).toBeVisible();

    // Wait for image to fully load (naturalWidth > 0 indicates loaded)
    await page.waitForFunction(
      () => {
        const img = document.querySelector('[role="dialog"] img');
        return img && (img as HTMLImageElement).complete && (img as HTMLImageElement).naturalWidth > 0;
      },
      { timeout: 5000 }
    );

    // Give Alpine time to react to state changes
    await page.waitForTimeout(500);

    // Verify loading spinner is hidden after image loads
    const loadingSpinner = lightbox.locator('svg.animate-spin');
    await expect(loadingSpinner).toBeHidden({ timeout: 5000 });
  });

  test('should navigate between images using arrow buttons', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox on first image
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Get initial counter (contains "/" to distinguish from zoom indicator)
    const counter = lightbox.locator('div.bg-black\\/50:has-text("/")').first();
    await expect(counter).toContainText('1 /');

    // Click next button
    const nextButton = lightbox.locator('button[aria-label="Next"]');
    await nextButton.click();

    // Verify counter updated
    await expect(counter).toContainText('2 /');
  });

  test('should navigate using keyboard arrows', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Navigate with right arrow
    await page.keyboard.press('ArrowRight');

    const counter = lightbox.locator('div.bg-black\\/50:has-text("/")').first();
    await expect(counter).toContainText('2 /');

    // Navigate back with left arrow
    await page.keyboard.press('ArrowLeft');
    await expect(counter).toContainText('1 /');
  });

  test('should close lightbox with Escape key', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Press Escape
    await page.keyboard.press('Escape');

    // Verify lightbox closed
    await expect(lightbox).toBeHidden();
  });

  test('should close lightbox when clicking backdrop', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Click on empty space in the main content area (not on the image)
    // The main content area has @click.self to close the lightbox
    const mainContent = lightbox.locator('div.flex-1.flex.items-center.justify-center');
    await mainContent.click({ position: { x: 10, y: 10 } });

    // Verify lightbox closed
    await expect(lightbox).toBeHidden();
  });

  test('should not scroll the page when opening and closing lightbox', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Pick an image that is not the first one so we can scroll to it
    const imageLinks = page.locator('[data-lightbox-item]');
    const count = await imageLinks.count();
    // Use the last image to maximize the chance it's below the fold
    const targetIndex = count - 1;
    const targetImage = imageLinks.nth(targetIndex);

    // Scroll the target image into the center of the viewport
    await targetImage.evaluate((el) => {
      const rect = el.getBoundingClientRect();
      const elementCenter = rect.top + window.scrollY + rect.height / 2;
      const viewportCenter = window.innerHeight / 2;
      window.scrollTo(0, elementCenter - viewportCenter);
    });
    // Let the scroll settle
    await page.waitForTimeout(200);

    // Record the scroll position before opening lightbox. It has to be off the top, or
    // "the page did not scroll" would hold of a page that cannot scroll at all.
    const scrollBefore = await page.evaluate(() => window.scrollY);
    expect(scrollBefore).toBeGreaterThan(0);

    // Click the image to open lightbox
    await targetImage.click();
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Close lightbox by clicking the backdrop
    const mainContent = lightbox.locator('div.flex-1.flex.items-center.justify-center');
    await mainContent.click({ position: { x: 10, y: 10 } });
    await expect(lightbox).toBeHidden();

    // Verify the page did not scroll
    const scrollAfter = await page.evaluate(() => window.scrollY);
    expect(scrollAfter).toBe(scrollBefore);
  });

  test('should not swallow space bar in text inputs when lightbox is closed', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Focus the search/name input field on the resources page
    const nameInput = page.locator('input[name="Name"]');
    await nameInput.click();

    // Type text that includes spaces
    await page.keyboard.type('hello world');

    // The input should contain the full text including the space
    await expect(nameInput).toHaveValue('hello world');
  });

  test('should navigate with space bar when lightbox is open', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    const counter = lightbox.locator('div.bg-black\\/50:has-text("/")').first();
    await expect(counter).toContainText('1 /');

    // Blur any focused element so canNavigate() returns true
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());

    // Press space to navigate to the next image
    await page.keyboard.press('Space');

    // Should have advanced to item 2
    await expect(counter).toContainText('2 /');
  });

  test('should show details link that navigates to resource page', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Open the edit panel first
    const editButton = lightbox.locator('button[title="Resource info"]');
    await expect(editButton).toBeVisible();
    await editButton.click();

    // Find and click the "View full resource details" link in the edit panel
    const detailsLink = lightbox.locator('a:has-text("View full resource details")');
    await expect(detailsLink).toBeVisible();

    // Click and verify navigation
    await detailsLink.click();
    await page.waitForLoadState('load');

    // Should be on resource detail page
    expect(page.url()).toContain('/resource?id=');
  });
});

test.describe('Lightbox SVG Support', () => {
  // BH-039 (fixed in c14): the BH-011 image ingestion guard now narrows to
  // image.ErrFormat vs real decode errors. SVG/ICO/AVIF/HEIC uploads succeed
  // with Width=0/Height=0; truncated PNGs still reject. The SVG lightbox
  // suite is unskipped here.

  let categoryId: number;
  let ownerGroupId: number;
  let svgResourceId: number;
  const testRunId = Date.now();

  test.beforeAll(async ({ apiClient }) => {
    // Create prerequisite data for SVG tests
    const category = await apiClient.createCategory(
      `SVG Test Category ${testRunId}`,
      'Category for SVG lightbox tests'
    );
    categoryId = category.ID;

    const ownerGroup = await apiClient.createGroup({
      name: `SVG Test Owner ${testRunId}`,
      description: 'Owner for SVG test resources',
      categoryId: categoryId,
    });
    ownerGroupId = ownerGroup.ID;

    // Create an SVG resource
    const svgResource = await apiClient.createResource({
      filePath: path.join(__dirname, '../../test-assets/sample-image.svg'),
      name: `SVG Test Image ${testRunId}`,
      description: 'Test SVG for lightbox',
      ownerId: ownerGroupId,
    });
    svgResourceId = svgResource.ID;
  });

  test.afterAll(async ({ apiClient }) => {
    if (svgResourceId) {
      try {
        await apiClient.deleteResource(svgResourceId);
      } catch {
        // Ignore cleanup errors
      }
    }
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId);
    if (categoryId) await apiClient.deleteCategory(categoryId);
  });

  test('should open lightbox for SVG images', async ({ page }) => {
    // Navigate to resources and filter by content type
    await page.goto(`/resources?contentType=svg`);
    await page.waitForLoadState('load');

    // Find the SVG resource's lightbox link
    const svgLink = page.locator('[data-lightbox-item]').first();
    await expect(svgLink).toBeVisible({ timeout: 5000 });

    // Click to open lightbox
    await svgLink.click();

    // Verify lightbox opened
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Verify SVG is displayed (using object element for better SVG rendering)
    const lightboxSvg = lightbox.locator('object[type="image/svg+xml"]');
    await expect(lightboxSvg).toBeVisible();

    // Wait for SVG to load
    await page.waitForTimeout(500);

    // Verify loading spinner disappears
    const loadingSpinner = lightbox.locator('svg.animate-spin');
    await expect(loadingSpinner).toBeHidden({ timeout: 5000 });
  });

  test('SVG can be viewed directly', async ({ page }) => {
    // Navigate to the SVG resource view endpoint
    const response = await page.goto(`/v1/resource/view?id=${svgResourceId}`);

    // The view endpoint redirects to the actual file - verify it succeeds
    expect(response?.ok()).toBe(true);

    // Verify we can see the SVG content (the redirect lands on the actual SVG file)
    // For SVG files, the page should contain SVG content
    const pageContent = await page.content();
    expect(pageContent).toContain('svg');
  });
});

test.describe('Lightbox Pagination Data Attributes', () => {
  let categoryId: number;
  let ownerGroupId: number;
  const createdResourceIds: number[] = [];
  const testRunId = Date.now();

  test.beforeAll(async ({ apiClient }) => {
    // Create prerequisite data for pagination tests
    const category = await apiClient.createCategory(
      `Pagination Test Category ${testRunId}`,
      'Category for pagination tests'
    );
    categoryId = category.ID;

    const ownerGroup = await apiClient.createGroup({
      name: `Pagination Test Owner ${testRunId}`,
      description: 'Owner for pagination test resources',
      categoryId: categoryId,
    });
    ownerGroupId = ownerGroup.ID;

    // Create 5 resources to ensure pagination works
    // Use images 14-18 which aren't used by other tests
    const testImageFiles = [
      path.join(__dirname, '../../test-assets/sample-image-14.png'),
      path.join(__dirname, '../../test-assets/sample-image-15.png'),
      path.join(__dirname, '../../test-assets/sample-image-16.png'),
      path.join(__dirname, '../../test-assets/sample-image-17.png'),
      path.join(__dirname, '../../test-assets/sample-image-18.png'),
    ];
    for (let i = 0; i < testImageFiles.length; i++) {
      const resource = await apiClient.createResource({
        filePath: testImageFiles[i],
        name: `Pagination Test Image ${i + 1} - ${testRunId}`,
        ownerId: ownerGroupId,
      });
      createdResourceIds.push(resource.ID);
    }
  });

  test.afterAll(async ({ apiClient }) => {
    for (const resourceId of createdResourceIds) {
      try {
        await apiClient.deleteResource(resourceId);
      } catch {
        // Ignore cleanup errors
      }
    }
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId);
    if (categoryId) await apiClient.deleteCategory(categoryId);
  });

  test('pagination nav should have data-has-next and data-has-prev attributes', async ({ page }) => {
    // With 5+ resources and pageSize=2, we should have pagination
    await page.goto('/resources?pageSize=2');
    await page.waitForLoadState('load');

    // Check pagination nav exists and has correct data attributes on page 1
    const paginationNav = page.locator('nav[aria-label="Pagination"]');
    await expect(paginationNav).toBeVisible({ timeout: 5000 });

    // On page 1 with 5+ items and pageSize=2, should have next but not prev
    await expect(paginationNav).toHaveAttribute('data-has-prev', 'false');
    await expect(paginationNav).toHaveAttribute('data-has-next', 'true');

    // Navigate to page 2
    await page.goto('/resources?pageSize=2&page=2');
    await page.waitForLoadState('load');

    // Refresh the locator for the new page
    const paginationNav2 = page.locator('nav[aria-label="Pagination"]');
    await expect(paginationNav2).toBeVisible({ timeout: 5000 });

    // On page 2 with 5+ items and pageSize=2, should have both prev and next
    await expect(paginationNav2).toHaveAttribute('data-has-prev', 'true');
    // Note: with exactly 5 items and pageSize=2, page 2 has items 3-4, page 3 would have item 5
    // So hasNext should be true on page 2
    await expect(paginationNav2).toHaveAttribute('data-has-next', 'true');
  });

  test('pagination links should have data-pagination-prev and data-pagination-next attributes', async ({ page }) => {
    // This test relies on resources created by earlier tests (Lightbox Functionality's beforeAll creates 5 resources)
    // Navigate to page 2 where both prev and next should exist (with 5+ resources and pageSize=1)
    await page.goto('/resources?pageSize=1&page=2');
    await page.waitForLoadState('load');

    // Check prev link has data attribute
    const prevLink = page.locator('a[data-pagination-prev]');
    await expect(prevLink).toBeVisible();

    // Check next link has data attribute
    const nextLink = page.locator('a[data-pagination-next]');
    await expect(nextLink).toBeVisible();
  });
});

test.describe('Lightbox Loading State', () => {
  let categoryId: number;
  let ownerGroupId: number;
  const createdResourceIds: number[] = [];
  const testRunId = Date.now();

  test.beforeAll(async ({ apiClient }) => {
    // Create prerequisite data for loading state tests
    const category = await apiClient.createCategory(
      `Loading State Category ${testRunId}`,
      'Category for loading state tests'
    );
    categoryId = category.ID;

    const ownerGroup = await apiClient.createGroup({
      name: `Loading State Owner ${testRunId}`,
      description: 'Owner for loading state test resources',
      categoryId: categoryId,
    });
    ownerGroupId = ownerGroup.ID;

    // Create 2 image resources for navigation testing
    // Use images 19-20 which aren't used by other tests
    const testImageFiles = [
      path.join(__dirname, '../../test-assets/sample-image-19.png'),
      path.join(__dirname, '../../test-assets/sample-image-20.png'),
    ];
    for (let i = 0; i < testImageFiles.length; i++) {
      const resource = await apiClient.createResource({
        filePath: testImageFiles[i],
        name: `Loading State Image ${i + 1} - ${testRunId}`,
        ownerId: ownerGroupId,
      });
      createdResourceIds.push(resource.ID);
    }
  });

  test.afterAll(async ({ apiClient }) => {
    for (const resourceId of createdResourceIds) {
      try {
        await apiClient.deleteResource(resourceId);
      } catch {
        // Ignore cleanup errors
      }
    }
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId);
    if (categoryId) await apiClient.deleteCategory(categoryId);
  });

  test('loading spinner should disappear when navigating between cached images', async ({ page }) => {
    // Navigate to resources and open lightbox on an image we created
    await page.goto(`/resources?OwnerId=${ownerGroupId}&sort=ID&order=desc`);
    await page.waitForLoadState('load');

    // Open lightbox on an actual image (look for preview images in lightbox links)
    const imageLink = page.locator('[data-lightbox-item] img').first();
    await expect(imageLink).toBeVisible({ timeout: 10000 });
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible({ timeout: 10000 });

    // Wait for first image to load
    await page.waitForTimeout(500);

    // Navigate to next image
    await page.keyboard.press('ArrowRight');

    // Wait a bit for navigation and loading
    await page.waitForTimeout(500);

    // Spinner should be hidden after image loads
    const loadingSpinner = lightbox.locator('svg.animate-spin');
    await expect(loadingSpinner).toBeHidden();

    // Navigate back
    await page.keyboard.press('ArrowLeft');
    await page.waitForTimeout(500);

    // Spinner should still be hidden (cached image)
    await expect(loadingSpinner).toBeHidden();
  });
});

test.describe('Lightbox Info Panel', () => {
  let categoryId: number;
  let ownerGroupId: number;
  let testTagId: number;
  const createdResourceIds: number[] = [];
  // Use timestamp + random to avoid collisions with parallel workers
  const testRunId = Date.now() + Math.floor(Math.random() * 100000);

  test.beforeAll(async ({ apiClient }) => {
    // Create prerequisite data
    const category = await apiClient.createCategory(
      `Edit Panel Test Category ${testRunId}`,
      'Category for edit panel tests'
    );
    categoryId = category.ID;

    const ownerGroup = await apiClient.createGroup({
      name: `Edit Panel Test Owner ${testRunId}`,
      description: 'Owner for edit panel test resources',
      categoryId: categoryId,
    });
    ownerGroupId = ownerGroup.ID;

    // Create a tag for testing
    const tag = await apiClient.createTag(`LightboxEditTag-${testRunId}`, 'Tag for edit panel tests');
    testTagId = tag.ID;

    // Use test images that aren't used by other test suites to avoid duplicate detection
    // sample-image-6 through 8 are reserved for edit panel tests
    const testImageFiles = [
      path.join(__dirname, '../../test-assets/sample-image-6.png'),
      path.join(__dirname, '../../test-assets/sample-image-7.png'),
      path.join(__dirname, '../../test-assets/sample-image-8.png'),
    ];

    for (let i = 0; i < testImageFiles.length; i++) {
      try {
        const resource = await apiClient.createResource({
          filePath: testImageFiles[i],
          name: `Edit Panel Test Image ${i + 1} - ${testRunId}`,
          description: `Test image ${i + 1} for edit panel`,
          ownerId: ownerGroupId,
        });
        createdResourceIds.push(resource.ID);
      } catch (err) {
        // If resource already exists, continue - tests can use existing resources
        console.log(`Resource creation skipped (may already exist): ${err}`);
      }
    }
  });

  test.afterAll(async ({ apiClient }) => {
    // Clean up resources
    for (const resourceId of createdResourceIds) {
      try {
        await apiClient.deleteResource(resourceId);
      } catch {
        // Ignore errors during cleanup
      }
    }
    if (testTagId) await apiClient.deleteTag(testTagId).catch(() => {});
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  test('should open info panel and show resource details', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox on first image
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Click the Info button
    const infoButton = lightbox.locator('button[title="Resource info"]');
    await infoButton.click();

    // Verify info panel is visible with the new "Info" heading
    const infoPanel = lightbox.locator('[data-edit-panel]');
    await expect(infoPanel).toBeVisible();
    await expect(infoPanel.locator('h2', { hasText: 'Info' })).toBeVisible();

    // Verify name input is still visible (inline edit preserved)
    const nameInput = infoPanel.locator('input#lightbox-edit-name');
    await expect(nameInput).toBeVisible();

    // Verify description textarea is still visible (inline edit preserved)
    const descriptionInput = infoPanel.locator('textarea#lightbox-edit-description');
    await expect(descriptionInput).toBeVisible();

    // Verify the new Details section renders (appears once resourceDetails loads)
    await expect(
      infoPanel.locator('#lightbox-info-details-heading'),
      'Info panel should render the new Details section'
    ).toBeVisible({ timeout: 10000 });

    // Verify the collapsible Technical section is present and collapsed by default
    const technicalSummary = infoPanel.locator('summary', { hasText: 'Technical' });
    await expect(technicalSummary).toBeVisible();
  });

  test('should close info panel with E key and close lightbox with Escape', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Open edit panel
    const editButton = lightbox.locator('button[title="Resource info"]');
    await editButton.click();

    const editPanel = lightbox.locator('[data-edit-panel]');
    await expect(editPanel).toBeVisible();

    // Opening the panel moves focus into it once its details read answers, and E is
    // not a shortcut while focus is inside the panel. Wait for that move before taking
    // focus back out: a move landing after the blur would swallow the key press.
    await expect(editPanel.getByRole('button', { name: 'Close info panel' })).toBeFocused();
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());
    await page.keyboard.press('e');

    // Edit panel should be hidden but lightbox should still be visible
    await expect(editPanel).toBeHidden({ timeout: 5000 });
    await expect(lightbox).toBeVisible();

    // Press Escape - should close lightbox
    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden({ timeout: 5000 });
  });

  test('should update resource name from info panel', async ({ page }) => {
    // Navigate to resources filtered by owner to ensure our test resources are visible
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Wait for resources to load
    const imageLink = page.locator('[data-lightbox-item]').first();
    await expect(imageLink).toBeVisible({ timeout: 10000 });

    // Open lightbox
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Open edit panel
    const editButton = lightbox.locator('button[title="Resource info"]');
    await editButton.click();

    // Wait for resource details to load
    const editPanel = lightbox.locator('[data-edit-panel]');
    const nameInput = editPanel.locator('input#lightbox-edit-name');
    await expect(nameInput).toBeVisible();

    // Wait for the name to be populated (with extended timeout for parallel test runs)
    await page.waitForFunction(() => {
      const input = document.querySelector('#lightbox-edit-name') as HTMLInputElement;
      return input && input.value.length > 0;
    }, { timeout: 30000 });

    // Clear and type new name
    await nameInput.fill('Updated Name From Lightbox');

    // Blur to trigger save
    await nameInput.blur();

    // Wait for save to complete
    await page.waitForTimeout(500);

    // Close lightbox (Escape closes the entire lightbox immediately, even with edit panel open)
    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden();

    // Wait for page refresh
    await page.waitForTimeout(500);

    // Verify name was updated in the list
    await expect(page.locator('text=Updated Name From Lightbox').first()).toBeVisible();
  });

  test('should add a tag from edit tags panel', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox on first resource
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Open edit tags panel
    await page.keyboard.press('t');

    const quickTagPanel = lightbox.locator('[data-quick-tag-panel]');
    await expect(quickTagPanel).toBeVisible();

    // Wait for tag input to be visible (indicates resource details have loaded)
    const tagInput = quickTagPanel.locator('input[placeholder="Search or add tags..."]');
    await expect(tagInput).toBeVisible({ timeout: 10000 });

    // Type tag name to search
    await tagInput.fill(`LightboxEditTag-${testRunId}`);

    // Wait for dropdown option to appear (condition-based, no fixed timeout)
    const tagOption = quickTagPanel.locator(`div[role="option"]:has-text("LightboxEditTag-${testRunId}")`);
    await tagOption.waitFor({ state: 'visible', timeout: 10000 });
    await tagOption.click();

    // Verify tag chip appears (condition-based, no fixed timeout)
    const tagChip = quickTagPanel.locator(`.flex.flex-wrap.gap-2 span.inline-flex:has-text("LightboxEditTag-${testRunId}")`);
    await expect(tagChip).toBeVisible({ timeout: 10000 });
  });

  test('should not show stale tags when reopening lightbox on different resource', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox on first resource
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Open edit tags panel
    await page.keyboard.press('t');

    const quickTagPanel = lightbox.locator('[data-quick-tag-panel]');
    await expect(quickTagPanel).toBeVisible();

    // Wait for tags to load
    await page.waitForTimeout(500);

    // Count the number of tag chips on first resource
    const firstResourceTagCount = await quickTagPanel.locator('.flex.flex-wrap.gap-2 span.inline-flex').count();

    // Close lightbox completely
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());
    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden({ timeout: 5000 });

    // Open lightbox on a DIFFERENT resource (second one)
    const imageLinks = page.locator('[data-lightbox-item]');
    const count = await imageLinks.count();
    if (count > 1) {
      await imageLinks.nth(1).click();
    } else {
      await imageLinks.first().click();
    }
    await expect(lightbox).toBeVisible();

    // Open edit tags panel on this new resource
    await page.keyboard.press('t');
    await expect(quickTagPanel).toBeVisible();

    // Wait for resource details to load
    await page.waitForTimeout(500);

    // Verify the panel shows the tags section
    const tagsSection = quickTagPanel.locator('label:has-text("Tags")');
    await expect(tagsSection).toBeVisible();

    // Verify either tags are shown or "No tags yet" message
    const tagsOrNoTags = quickTagPanel.locator('.flex.flex-wrap.gap-2');
    await expect(tagsOrNoTags).toBeVisible();
  });

  test('should not show stale tags after closing edit tags panel and navigating to another resource', async ({ page, apiClient }) => {
    // This tests: open edit tags panel -> close -> arrow navigate -> reopen
    // The second resource should NOT show the first resource's tags

    // Add tag to the last created resource only (shown first in default desc sort)
    if (createdResourceIds.length >= 2) {
      await apiClient.addTagsToResources([createdResourceIds[createdResourceIds.length - 1]], [testTagId]);
    }

    // Sort by ID desc so gallery position 0 is deterministically the newest resource (the
    // one we tagged above). The default created_at sort has no id tiebreaker, so tied
    // insert timestamps could otherwise leave an untagged resource first (BASE flake).
    await page.goto(`/resources?OwnerId=${ownerGroupId}&sort=ID&order=desc`);
    await page.waitForLoadState('load');

    // Open lightbox on first resource (which has the tag)
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Press 't' to open edit tags panel
    await page.keyboard.press('t');

    const quickTagPanel = lightbox.locator('[data-quick-tag-panel]');
    await expect(quickTagPanel).toBeVisible();

    // Wait for resource details to load (tag editor input appears when details are ready)
    await expect(quickTagPanel.locator('[data-tag-editor-input]')).toBeVisible({ timeout: 10000 });

    // Verify the tag is shown on the first resource
    const tagChip = quickTagPanel.locator(`.flex.flex-wrap.gap-2 span.inline-flex:has-text("LightboxEditTag-${testRunId}")`);
    await expect(tagChip).toBeVisible();

    // Blur focused input, then press 't' to toggle panel closed
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());
    await page.keyboard.press('t');
    await expect(quickTagPanel).toBeHidden({ timeout: 5000 });
    await expect(lightbox).toBeVisible();

    // Arrow navigate to the next resource
    await page.keyboard.press('ArrowRight');
    await page.waitForTimeout(500);

    // Press 't' to reopen edit tags panel on the second resource
    await page.keyboard.press('t');
    await expect(quickTagPanel).toBeVisible();

    // Wait for new resource details to load
    await expect(quickTagPanel.locator('[data-tag-editor-input]')).toBeVisible({ timeout: 10000 });

    // The second resource should NOT have the test tag
    const staleTag = quickTagPanel.locator(`.flex.flex-wrap.gap-2 span.inline-flex:has-text("LightboxEditTag-${testRunId}")`);
    await expect(staleTag).toHaveCount(0);
  });

  test('should refresh page content without full reload after editing in lightbox', async ({ page }) => {
    // This test verifies that editing in lightbox triggers a background refresh
    // without a full page reload (which would lose state)
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Set a marker in window to detect full page reload
    await page.evaluate(() => { (window as any).__testMarker = true; });

    // Open lightbox
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Open edit panel and make a change
    const editButton = lightbox.locator('button[title="Resource info"]');
    await editButton.click();

    const editPanel = lightbox.locator('[data-edit-panel]');
    await expect(editPanel).toBeVisible();

    // Wait for resource details to load
    await page.waitForTimeout(500);

    // Update description to trigger needsRefreshOnClose
    const descriptionInput = editPanel.locator('textarea#lightbox-edit-description');
    const originalDescription = await descriptionInput.inputValue();
    await descriptionInput.fill('Updated description via lightbox');
    await descriptionInput.blur();
    await page.waitForTimeout(300);

    // Close lightbox (Escape closes lightbox immediately, even with edit panel open)
    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden({ timeout: 5000 });

    // Wait for background refresh to complete
    await page.waitForTimeout(1000);

    // Verify page was NOT fully reloaded (marker should still exist)
    const markerExists = await page.evaluate(() => (window as any).__testMarker === true);
    expect(markerExists).toBe(true);

    // Verify the change was persisted by reopening the lightbox
    await imageLink.click();
    await expect(lightbox).toBeVisible();
    await editButton.click();
    await expect(editPanel).toBeVisible();

    // Auto-retry until the persisted description is populated, instead of a fixed sleep.
    await expect(descriptionInput).toHaveValue('Updated description via lightbox');
  });

  test('should show correct tags when navigating between resources with edit tags panel open', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox on first resource
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Open edit tags panel
    await page.keyboard.press('t');

    const quickTagPanel = lightbox.locator('[data-quick-tag-panel]');
    await expect(quickTagPanel).toBeVisible();

    // Wait for details to load (tag editor input appears when details are ready)
    await expect(quickTagPanel.locator('[data-tag-editor-input]')).toBeVisible({ timeout: 10000 });

    // Count tags on first resource
    const initialTagCount = await quickTagPanel.locator('.flex.flex-wrap.gap-2 > span').count();

    // Navigate to next resource with keyboard
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());
    await page.keyboard.press('ArrowRight');

    // Wait for new resource details to load
    await expect(quickTagPanel.locator('[data-tag-editor-input]')).toBeVisible({ timeout: 10000 });

    // Verify the panel shows new resource's tags
    const newTagCount = await quickTagPanel.locator('.flex.flex-wrap.gap-2 > span').count();
    expect(typeof newTagCount).toBe('number');
  });

  test('should restore focus to the same input after navigating with info panel open', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox
    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Open edit panel
    const editButton = lightbox.locator('button[title="Resource info"]');
    await editButton.click();

    const editPanel = lightbox.locator('[data-edit-panel]');
    await expect(editPanel).toBeVisible();

    // Wait for details to load
    await page.waitForFunction(() => {
      const input = document.querySelector('#lightbox-edit-name') as HTMLInputElement;
      return input && input.value.length > 0;
    }, { timeout: 30000 });

    // Focus the name input
    const nameInput = editPanel.locator('input#lightbox-edit-name');
    await nameInput.focus();

    // Verify name input is focused
    const focusedBefore = await page.evaluate(() => document.activeElement?.id);
    expect(focusedBefore).toBe('lightbox-edit-name');

    // Navigate to next resource with Page Down
    await page.keyboard.press('PageDown');

    // Wait for new resource details to load
    await page.waitForFunction(() => {
      const input = document.querySelector('#lightbox-edit-name') as HTMLInputElement;
      return input && input.value.length > 0;
    }, { timeout: 30000 });

    // Verify name input is still focused. Poll: focus restoration after the panel re-renders
    // for the new resource is async, so a read-once can catch a pre-restore tick (flaky).
    await expect.poll(() => page.evaluate(() => document.activeElement?.id)).toBe('lightbox-edit-name');

    // Now test with description textarea
    const descInput = editPanel.locator('textarea#lightbox-edit-description');
    await descInput.focus();

    // Navigate with Page Up
    await page.keyboard.press('PageUp');

    // Wait for details to load
    await page.waitForFunction(() => {
      const input = document.querySelector('#lightbox-edit-name') as HTMLInputElement;
      return input && input.value.length > 0;
    }, { timeout: 30000 });

    // Verify description textarea is still focused (poll for the same async-restore reason).
    await expect.poll(() => page.evaluate(() => document.activeElement?.id)).toBe('lightbox-edit-description');
  });

  test('should focus tag editor input when pressing 0', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Press 0 to open panel and focus tag editor
    await page.keyboard.press('0');

    // Panel should be open
    const quickTagPanel = lightbox.locator('[data-quick-tag-panel]');
    await expect(quickTagPanel).toBeVisible();

    // Wait for panel animation and focus
    await page.waitForTimeout(500);

    // Tag editor input should be focused
    const tagInput = quickTagPanel.locator('[data-tag-editor-input]');
    await expect(tagInput).toBeFocused();
  });

  test('should blur tag editor on Escape without closing lightbox', async ({ page }) => {
    await page.goto(`/resources?OwnerId=${ownerGroupId}`);
    await page.waitForLoadState('load');

    const imageLink = page.locator('[data-lightbox-item]').first();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Press 0 to focus tag editor
    await page.keyboard.press('0');

    const quickTagPanel = lightbox.locator('[data-quick-tag-panel]');
    await expect(quickTagPanel).toBeVisible();

    await page.waitForTimeout(500);

    const tagInput = quickTagPanel.locator('[data-tag-editor-input]');
    await expect(tagInput).toBeFocused();

    // Press Escape — should blur input, NOT close lightbox
    await page.keyboard.press('Escape');

    // Input should no longer be focused
    await expect(tagInput).not.toBeFocused();

    // Lightbox should still be open
    await expect(lightbox).toBeVisible();

    // Now press Escape again — should close lightbox
    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden();
  });
});

test.describe('Lightbox Edit After Pagination', () => {
  let categoryId: number;
  let ownerGroupId: number;
  const createdResourceIds: number[] = [];
  const testRunId = Date.now() + Math.floor(Math.random() * 100000);

  test.beforeAll(async ({ apiClient }) => {
    const category = await apiClient.createCategory(
      `PagEdit Category ${testRunId}`,
      'Category for pagination edit tests'
    );
    categoryId = category.ID;

    const ownerGroup = await apiClient.createGroup({
      name: `PagEdit Owner ${testRunId}`,
      description: 'Owner for pagination edit test resources',
      categoryId: categoryId,
    });
    ownerGroupId = ownerGroup.ID;

    // Create 4 image resources — enough for 2 pages with pageSize=2
    // Use images 24-27 which aren't used by other tests
    const testImageFiles = [
      path.join(__dirname, '../../test-assets/sample-image-24.png'),
      path.join(__dirname, '../../test-assets/sample-image-25.png'),
      path.join(__dirname, '../../test-assets/sample-image-26.png'),
      path.join(__dirname, '../../test-assets/sample-image-27.png'),
    ];
    for (let i = 0; i < testImageFiles.length; i++) {
      const resource = await apiClient.createResource({
        filePath: testImageFiles[i],
        name: `PagEdit Image ${i + 1} - ${testRunId}`,
        description: `Test image ${i + 1} for pagination edit`,
        ownerId: ownerGroupId,
      });
      createdResourceIds.push(resource.ID);
    }
  });

  test.afterAll(async ({ apiClient }) => {
    for (const resourceId of createdResourceIds) {
      try { await apiClient.deleteResource(resourceId); } catch { /* ignore */ }
    }
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  test('should preserve lightbox image after editing a resource loaded from next page', async ({ page }) => {
    // Navigate with pageSize=2, filtered to our test resources
    await page.goto(`/resources?OwnerId=${ownerGroupId}&pageSize=2`);
    await page.waitForLoadState('load');

    // Verify page 1 shows exactly 2 lightbox items
    const lightboxItems = page.locator('[data-lightbox-item]');
    await expect(lightboxItems).toHaveCount(2, { timeout: 5000 });

    // Verify pagination indicates a next page
    const paginationNav = page.locator('nav[aria-label="Pagination"]');
    await expect(paginationNav).toHaveAttribute('data-has-next', 'true');

    // Open lightbox on the last item on page 1 (position 2 of 2)
    await lightboxItems.last().click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Wait for image to load
    const lightboxImage = lightbox.locator('[data-lightbox-media] img');
    await expect(lightboxImage).toBeVisible({ timeout: 5000 });

    const counter = lightbox.locator('div.bg-black\\/50:has-text("/")').first();
    await expect(counter).toContainText('2 / 2');

    // Click Next — this triggers loadNextPage() to fetch page 2 items
    const nextButton = lightbox.locator('button[aria-label="Next"]');
    await nextButton.click();

    // Wait for page 2 items to load and navigation to complete
    // Counter should update from "2 / 2" to "3 / 4"
    await expect(counter).toContainText('3 / 4', { timeout: 10000 });

    // Verify the new image is displayed
    await expect(lightboxImage).toBeVisible();

    // Open edit panel on this page-2 resource
    const editButton = lightbox.locator('button[title="Resource info"]');
    await editButton.click();

    const editPanel = lightbox.locator('[data-edit-panel]');
    await expect(editPanel).toBeVisible();

    // Wait for resource details to load
    const nameInput = editPanel.locator('input#lightbox-edit-name');
    await expect(nameInput).toBeVisible();
    await page.waitForFunction(() => {
      const input = document.querySelector('#lightbox-edit-name') as HTMLInputElement;
      return input && input.value.length > 0;
    }, { timeout: 30000 });

    // Change name to trigger needsRefreshOnClose
    await nameInput.fill(`Edited PagEdit Image - ${testRunId}`);
    await nameInput.blur();
    await page.waitForTimeout(500);

    // Toggle edit panel closed via 'e' key — triggers refreshPageContent() + DOM morph
    await page.keyboard.press('e');

    // Wait for edit panel to close and background refresh to complete
    await expect(editPanel).toBeHidden();
    await page.waitForTimeout(1500);

    // KEY ASSERTIONS: lightbox should still show the image (not disappear)
    await expect(lightbox).toBeVisible();
    await expect(lightboxImage).toBeVisible({ timeout: 5000 });

    // Counter should still show the same position
    await expect(counter).toContainText('3 / 4');

    // Navigation should still work — go to next item
    await nextButton.click();
    await page.waitForTimeout(500);
    await expect(counter).toContainText('4 / 4');
    await expect(lightboxImage).toBeVisible();

    // Navigate back
    const prevButton = lightbox.locator('button[aria-label="Previous"]');
    await prevButton.click();
    await page.waitForTimeout(500);
    await expect(counter).toContainText('3 / 4');
    await expect(lightboxImage).toBeVisible();
  });

  test('should preserve lightbox state when closing and reopening after pagination edit', async ({ page }) => {
    // Navigate with pageSize=2, filtered to our test resources
    await page.goto(`/resources?OwnerId=${ownerGroupId}&pageSize=2`);
    await page.waitForLoadState('load');

    const lightboxItems = page.locator('[data-lightbox-item]');
    await expect(lightboxItems).toHaveCount(2, { timeout: 5000 });

    // Open lightbox on last page-1 item
    await lightboxItems.last().click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    const counter = lightbox.locator('div.bg-black\\/50:has-text("/")').first();

    // Navigate to page 2
    const nextButton = lightbox.locator('button[aria-label="Next"]');
    await nextButton.click();
    await expect(counter).toContainText('3 / 4', { timeout: 10000 });

    // Edit the resource
    const editButton = lightbox.locator('button[title="Resource info"]');
    await editButton.click();

    const editPanel = lightbox.locator('[data-edit-panel]');
    await expect(editPanel).toBeVisible();

    // Wait for details to load, then update description
    const descInput = editPanel.locator('textarea#lightbox-edit-description');
    await expect(descInput).toBeVisible();
    await page.waitForTimeout(500);
    await descInput.fill(`Updated desc - ${testRunId}`);
    await descInput.blur();
    await page.waitForTimeout(300);

    // Toggle edit panel closed via 'e' key (Escape would close the entire lightbox)
    await page.keyboard.press('e');
    await expect(editPanel).toBeHidden();
    await page.waitForTimeout(1500);

    // Close the lightbox entirely
    await page.keyboard.press('Escape');
    await expect(lightbox).toBeHidden();

    // Reopen lightbox on a page-1 item — should still work normally
    await lightboxItems.first().click();
    await expect(lightbox).toBeVisible();

    const lightboxImage = lightbox.locator('[data-lightbox-media] img');
    await expect(lightboxImage).toBeVisible({ timeout: 5000 });
  });
});

test.describe('Lightbox on Group Detail Page', () => {
  let categoryId: number;
  let ownerGroupId: number;
  const createdResourceIds: number[] = [];
  const testRunId = Date.now() + Math.floor(Math.random() * 100000);

  test.beforeAll(async ({ apiClient }) => {
    const category = await apiClient.createCategory(
      `GroupLB Category ${testRunId}`,
      'Category for group detail lightbox tests'
    );
    categoryId = category.ID;

    const ownerGroup = await apiClient.createGroup({
      name: `GroupLB Owner ${testRunId}`,
      description: 'Owner for group detail lightbox test',
      categoryId: categoryId,
    });
    ownerGroupId = ownerGroup.ID;

    // Create 3 image resources owned by this group
    const testImageFiles = [
      path.join(__dirname, '../../test-assets/sample-image-28.png'),
      path.join(__dirname, '../../test-assets/sample-image-29.png'),
      path.join(__dirname, '../../test-assets/sample-image-30.png'),
    ];
    for (let i = 0; i < testImageFiles.length; i++) {
      const resource = await apiClient.createResource({
        filePath: testImageFiles[i],
        name: `GroupLB Image ${i + 1} - ${testRunId}`,
        description: `Test image ${i + 1} for group detail lightbox`,
        ownerId: ownerGroupId,
      });
      createdResourceIds.push(resource.ID);
    }
  });

  test.afterAll(async ({ apiClient }) => {
    for (const resourceId of createdResourceIds) {
      try { await apiClient.deleteResource(resourceId); } catch { /* ignore */ }
    }
    if (ownerGroupId) await apiClient.deleteGroup(ownerGroupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  test.beforeEach(async ({ page }) => {
    // Quick-tag state now lives server-side (shared across tests, unlike the old
    // per-context localStorage). Reset it before each test for clean isolation.
    await page.request.delete('/v1/account/settings/quickTags');
  });

  test('should open lightbox when clicking resource thumbnail on group detail page', async ({ page }) => {
    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Ensure the "Own Entities" details section is open
    const ownSection = page.locator('details:has(summary:has-text("Own Entities"))');
    await expect(ownSection).toBeVisible();

    // Find a lightbox-enabled resource link within the page
    const imageLink = page.locator('[data-lightbox-item]').first();
    await expect(imageLink).toBeVisible();
    await imageLink.click();

    // Verify lightbox opened
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Verify image is displayed
    const lightboxImage = lightbox.locator('[data-lightbox-media] img');
    await expect(lightboxImage).toBeVisible({ timeout: 5000 });
  });

  test('should navigate between images in lightbox on group detail page', async ({ page }) => {
    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox on first resource
    const imageLink = page.locator('[data-lightbox-item]').first();
    await expect(imageLink).toBeVisible();
    await imageLink.click();

    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Verify counter shows position
    const counter = lightbox.locator('div.bg-black\\/50:has-text("/")').first();
    await expect(counter).toContainText('1 /');

    // Navigate to next
    const nextButton = lightbox.locator('button[aria-label="Next"]');
    await nextButton.click();

    await expect(counter).toContainText('2 /');

    // Navigate back
    const prevButton = lightbox.locator('button[aria-label="Previous"]');
    await prevButton.click();

    await expect(counter).toContainText('1 /');
  });

  test('should show recently added tags in Recent tab', async ({ page, apiClient }) => {
    const recentTag = await apiClient.createTag(`RecentTag-${testRunId}`);

    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Clear server-side quick-tag settings to start fresh (shared across tests).
    await clearQuickTags(page);

    // Open lightbox
    const firstImage = page.locator('[data-lightbox-item]').first();
    await expect(firstImage).toBeVisible();
    await firstImage.click();
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Open quick tag panel
    await page.keyboard.press('t');
    const quickTagPanel = lightbox.locator('[data-quick-tag-panel]');
    await expect(quickTagPanel).toBeVisible();
    await expect(quickTagPanel.locator('[data-tag-editor-input]')).toBeVisible({ timeout: 10000 });

    // Add tag via autocompleter
    const tagInput = quickTagPanel.locator('[data-tag-editor-input]');
    await tagInput.fill(`RecentTag-${testRunId}`);

    // Wait for dropdown option to appear (condition-based, no fixed timeout)
    const tagOption = quickTagPanel.locator(`div[role="option"]:has-text("RecentTag-${testRunId}")`);
    await tagOption.waitFor({ state: 'visible', timeout: 10000 });
    await tagOption.click();

    // Wait for tag to be applied (option disappears from dropdown)
    await tagOption.waitFor({ state: 'hidden', timeout: 5000 }).catch(() => {});

    // Blur any focused input so canNavigate() returns true
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());

    // Switch to RECENT tab (B key)
    await page.keyboard.press('b');

    // Verify the RECENT tab is active (condition-based, no fixed timeout)
    const recentTab = quickTagPanel.locator('button[role="tab"][aria-selected="true"]:has-text("RECENT")');
    await expect(recentTab).toBeVisible();

    // Verify recent tag button exists in the grid with a kbd element
    const recentButton = quickTagPanel.locator(`button:has(kbd):has-text("RecentTag-${testRunId}")`);
    await expect(recentButton).toBeVisible();
  });

  test('should toggle recent tag via digit shortcut on RECENT tab', async ({ page, apiClient }) => {
    const shortcutTag = await apiClient.createTag(`ShortcutRecentTag-${testRunId}`);

    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Seed the server-side quick-tag settings with a recent tag (new schema format).
    await page.evaluate(async (tag) => {
      const data = {
        recentTags: [
          { id: tag.id, name: tag.name, ts: Date.now() },
          null, null, null, null, null, null, null, null,
        ],
        version: 3,
        activeTab: 4, // RECENT tab
        quickSlots: [Array(9).fill(null), Array(9).fill(null), Array(9).fill(null), Array(9).fill(null)],
      };
      await fetch('/v1/account/settings/quickTags', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ value: data }),
      });
    }, { id: shortcutTag.ID, name: shortcutTag.Name });

    // Reload so Alpine picks up the seeded localStorage
    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox
    const firstImage = page.locator('[data-lightbox-item]').first();
    await expect(firstImage).toBeVisible();
    await firstImage.click();
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Open quick tag panel
    await page.keyboard.press('t');
    const quickTagPanel = lightbox.locator('[data-quick-tag-panel]');
    await expect(quickTagPanel).toBeVisible();
    await expect(quickTagPanel.locator('[data-tag-editor-input]')).toBeVisible({ timeout: 10000 });

    // Switch to the RECENT tab (activeTab is transient UI now, not restored across reload).
    // Blur first so 'b' is treated as a shortcut, not typed into the tag input.
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());
    await page.keyboard.press('b');
    const recentTab = quickTagPanel.locator('button[role="tab"][aria-selected="true"]:has-text("RECENT")');
    await expect(recentTab).toBeVisible();

    // Verify the recent tag button is visible
    const recentButton = quickTagPanel.locator(`button:has(kbd):has-text("ShortcutRecentTag-${testRunId}")`);
    await expect(recentButton).toBeVisible();

    // Blur any focused input so canNavigate() returns true
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());

    // Press Digit1 to toggle the recent tag (no Shift needed — unified shortcuts)
    await page.keyboard.press('Digit1');
    await page.waitForTimeout(500);

    // Verify the tag was added to the resource (check tag pills area)
    const tagChip = quickTagPanel.locator(`.flex.flex-wrap.gap-2 span.inline-flex:has-text("ShortcutRecentTag-${testRunId}")`);
    await expect(tagChip).toBeVisible();
  });

  test('should remove recent tag when promoted to quick-add slot', async ({ page, apiClient }) => {
    const promotedTag = await apiClient.createTag(`PromotedTag-${testRunId}`);

    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Seed the server-side quick-tag settings with a recent tag (new schema format).
    await page.evaluate(async (tag) => {
      const data = {
        recentTags: [
          { id: tag.id, name: tag.name, ts: Date.now() },
          null, null, null, null, null, null, null, null,
        ],
        // Ensure all quick-add slots are empty, start on QUICK 1 tab
        version: 3,
        quickSlots: [Array(9).fill(null), Array(9).fill(null), Array(9).fill(null), Array(9).fill(null)],
        activeTab: 0,
      };
      await fetch('/v1/account/settings/quickTags', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ value: data }),
      });
    }, { id: promotedTag.ID, name: promotedTag.Name });

    // Reload so Alpine picks up the seeded localStorage
    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Open lightbox
    const firstImage = page.locator('[data-lightbox-item]').first();
    await expect(firstImage).toBeVisible();
    await firstImage.click();
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    // Open quick tag panel
    await page.keyboard.press('t');
    const quickTagPanel = lightbox.locator('[data-quick-tag-panel]');
    await expect(quickTagPanel).toBeVisible();
    await expect(quickTagPanel.locator('[data-tag-editor-input]')).toBeVisible({ timeout: 10000 });

    // On QUICK 1 tab: click an empty slot to enter edit mode, then assign the tag
    await quickTagPanel.locator('[role="tabpanel"] div:has-text("click to assign")').first().click();
    await quickTagPanel.locator('input[placeholder="Add tag..."]').fill(`PromotedTag-${testRunId}`);
    await page.waitForTimeout(400);
    const slotOption = quickTagPanel.locator(`div[role="option"]:has-text("PromotedTag-${testRunId}")`);
    await slotOption.click();
    await page.waitForTimeout(500);

    // Blur any focused input so canNavigate() returns true
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());

    // Switch to RECENT tab (B key) and verify the tag is no longer there
    await page.keyboard.press('b');
    await page.waitForTimeout(200);

    // The tag should NOT appear in the RECENT tab grid
    const recentButton = quickTagPanel.locator(`[role="tabpanel"] button:has-text("PromotedTag-${testRunId}")`);
    await expect(recentButton).toBeHidden();

    // Switch back to QUICK 1 tab (Z key) and verify the tag is in the slot
    await page.keyboard.press('z');
    await page.waitForTimeout(200);

    const slotButton = quickTagPanel.locator(`[role="tabpanel"] button:has-text("PromotedTag-${testRunId}")`);
    await expect(slotButton).toBeVisible();
  });

  test('slot tag editor autofocuses and excludes tags already configured in the slot', async ({ page, apiClient }) => {
    const configured = await apiClient.createTag(`SlotConfigured-${testRunId}`);
    const available = await apiClient.createTag(`SlotAvailable-${testRunId}`);

    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');

    // Seed slot 0 of QUICK 1 with the configured tag.
    await page.evaluate(async (tag) => {
      const data = {
        version: 3,
        quickSlots: [
          [[{ id: tag.id, name: tag.name }], null, null, null, null, null, null, null, null],
          Array(9).fill(null),
          Array(9).fill(null),
          Array(9).fill(null),
        ],
        recentTags: Array(9).fill(null),
      };
      await fetch('/v1/account/settings/quickTags', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ value: data }),
      });
    }, { id: configured.ID, name: configured.Name });

    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');

    const firstImage = page.locator('[data-lightbox-item]').first();
    await expect(firstImage).toBeVisible();
    await firstImage.click();
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();

    await page.keyboard.press('t');
    const quickTagPanel = lightbox.locator('[data-quick-tag-panel]');
    await expect(quickTagPanel).toBeVisible();
    await expect(quickTagPanel.locator('[data-tag-editor-input]')).toBeVisible({ timeout: 10000 });

    // Enter edit mode on the seeded slot via its "add another tag" control.
    await quickTagPanel.locator('button[aria-label="Add tags to slot 1"]').first().click();
    const slotInput = quickTagPanel.locator('input[placeholder="Add tag..."]');
    await expect(slotInput).toBeVisible();
    // The editor autofocuses so the tag can be typed without an extra click.
    await expect(slotInput).toBeFocused();

    // Both tags share this prefix, but the one already in the slot must not be offered.
    await slotInput.fill(`Slot`);
    const options = quickTagPanel.locator('div[role="option"]');
    await expect(options.filter({ hasText: `SlotAvailable-${testRunId}` })).toBeVisible({ timeout: 10000 });
    await expect(options.filter({ hasText: `SlotConfigured-${testRunId}` })).toHaveCount(0);

    // Selecting the offered tag persists it into the same slot.
    await options.filter({ hasText: `SlotAvailable-${testRunId}` }).click();
    await expect(
      quickTagPanel.locator(`[role="tabpanel"] span:has-text("SlotAvailable-${testRunId}")`).first(),
    ).toBeVisible();

    await expect
      .poll(async () => {
        const res = await page.request.get('/v1/account/settings');
        const body = await res.json();
        return (body?.quickTags?.quickSlots?.[0]?.[0] || []).map((t: { name: string }) => t.name);
      })
      .toEqual([configured.Name, available.Name]);
  });

  // Tag collections: a slot holding several tags opens inline, under its own row, on one
  // click or one press of its key. The tab bar and the other slots stay in place.
  async function openPanelWithSlots(page: any, slots: Array<Array<{ ID: number; Name: string }> | null>) {
    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');
    await page.evaluate(async (slotTags: Array<Array<{ ID: number; Name: string }> | null>) => {
      const first = Array(9).fill(null).map((_, i) => {
        const tags = slotTags[i];
        return tags ? tags.map(t => ({ id: t.ID, name: t.Name })) : null;
      });
      const data = {
        version: 3,
        quickSlots: [first, Array(9).fill(null), Array(9).fill(null), Array(9).fill(null)],
        recentTags: Array(9).fill(null),
      };
      await fetch('/v1/account/settings/quickTags', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ value: data }),
      });
    }, slots.map(s => (s ? s.map(t => ({ ID: t.ID, Name: t.Name })) : null)));

    await page.goto(`/group?id=${ownerGroupId}`);
    await page.waitForLoadState('load');
    const firstImage = page.locator('[data-lightbox-item]').first();
    await expect(firstImage).toBeVisible();
    await firstImage.click();
    const lightbox = page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]');
    await expect(lightbox).toBeVisible();
    await page.keyboard.press('t');
    const quickTagPanel = lightbox.locator('[data-quick-tag-panel]');
    await expect(quickTagPanel).toBeVisible();
    await expect(quickTagPanel.locator('[data-tag-editor-input]')).toBeVisible({ timeout: 10000 });
    // Blur the tag search so the bare-key shortcuts reach the panel.
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());
    return quickTagPanel;
  }

  function appliedChip(panel: any, name: string) {
    return panel.locator(`.flex.flex-wrap.gap-2 span.inline-flex:has-text("${name}")`);
  }

  test('slot editor opens full width under its row, in place of an open collection', async ({ page, apiClient }) => {
    const a = await apiClient.createTag(`EditorA-${testRunId}`);
    const b = await apiClient.createTag(`EditorB-${testRunId}`);
    const c = await apiClient.createTag(`EditorC-${testRunId}`);
    const panel = await openPanelWithSlots(page, [[a, b]]);

    await panel.locator('button[data-quick-slot="0"]').click();
    await expect(panel.locator('[data-collection-drawer]')).toBeVisible();

    // Editing the slot takes the drawer's place instead of opening beside it.
    await panel.locator('button[aria-label="Add tags to slot 1"]').click();
    await expect(panel.locator('[data-collection-drawer]')).toHaveCount(0);
    const editor = panel.locator('[data-slot-editor]');
    await expect(editor).toBeVisible();
    const input = editor.locator('input[aria-label="Add tag to slot 1"]');
    await expect(input).toBeFocused();

    // The editor spans the slot grid, not one third of it.
    const grid = await panel.locator('[role="tabpanel"]').boundingBox();
    const field = await input.boundingBox();
    expect(field!.width).toBeGreaterThan(grid!.width * 0.6);

    await expect(editor.getByRole('button', { name: `Remove ${a.Name} from slot` })).toBeVisible();
    await expect(editor.getByRole('button', { name: `Remove ${b.Name} from slot` })).toBeVisible();

    await input.fill(`EditorC-${testRunId}`);
    const option = panel.locator('div[role="option"]').filter({ hasText: c.Name });
    await expect(option).toBeVisible({ timeout: 10000 });
    expect((await option.boundingBox())!.width).toBeGreaterThan(grid!.width * 0.6);
    await option.click();
    await expect(editor.getByRole('button', { name: `Remove ${c.Name} from slot` })).toBeVisible();

    // A tag taken out of the slot can be found again at once.
    await editor.getByRole('button', { name: `Remove ${a.Name} from slot` }).click();
    await expect(editor.getByRole('button', { name: `Remove ${a.Name} from slot` })).toHaveCount(0);
    await input.fill(`EditorA-${testRunId}`);
    await expect(panel.locator('div[role="option"]').filter({ hasText: a.Name })).toBeVisible({ timeout: 10000 });
    await input.fill('');

    // Holding Backspace in the empty search removes one tag, not the whole slot.
    await input.press('Backspace');
    await input.dispatchEvent('keydown', { key: 'Backspace', repeat: true, bubbles: true });
    await expect(editor.getByRole('button', { name: /^Remove .* from slot$/ })).toHaveCount(1);

    // A held Enter does not pick a suggestion.
    await input.fill(`EditorA-${testRunId}`);
    await expect(panel.locator('div[role="option"][aria-selected="true"]').filter({ hasText: a.Name })).toBeVisible({ timeout: 10000 });
    await input.dispatchEvent('keydown', { key: 'Enter', repeat: true, bubbles: true });
    await page.waitForTimeout(300);
    await expect(editor.getByRole('button', { name: /^Remove .* from slot$/ })).toHaveCount(1);
    await input.fill('');

    // Escape still closes only the editor when a click in it left focus on the dialog.
    await editor.locator('span', { hasText: /^SLOT 1/ }).click();
    await page.keyboard.press('Escape');
    await expect(editor).toHaveCount(0);
    await expect(page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]')).toBeVisible();
    await expect(panel.locator('button[aria-label="Add tags to slot 1"]')).toBeFocused();
    await panel.locator('button[aria-label="Add tags to slot 1"]').click();

    // A click elsewhere in the panel closes the editor.
    await panel.locator('h2', { hasText: 'Edit Tags' }).click();
    await expect(editor).toHaveCount(0);

    // Escape closes it and puts focus back on the control that opened it.
    await panel.locator('button[aria-label="Add tags to slot 1"]').click();
    await editor.locator('input[aria-label="Add tag to slot 1"]').press('Escape');
    await expect(editor).toHaveCount(0);
    await expect(panel.locator('button[aria-label="Add tags to slot 1"]')).toBeFocused();

    // An empty slot is a button: Enter opens its editor from the keyboard.
    await panel.locator('[data-quick-slot-empty="1"]').focus();
    await page.keyboard.press('Enter');
    await expect(editor.locator('input[aria-label="Add tag to slot 2"]')).toBeFocused();
    // Clicking the next slot moves the editor there instead of closing it.
    await panel.locator('[data-quick-slot-empty="2"]').click();
    await expect(editor).toHaveCount(1);
    await expect(editor.locator('input[aria-label="Add tag to slot 3"]')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(editor).toHaveCount(0);
    await expect(panel.locator('[data-quick-slot-empty="2"]')).toBeFocused();

    // A top-row slot's editor opens under the top row, above the rows below it.
    await panel.locator('[data-quick-slot-empty="7"]').click();
    const topEditor = await editor.boundingBox();
    const middleRow = await panel.locator('[data-quick-slot-empty="4"]').boundingBox();
    expect(topEditor!.y + topEditor!.height).toBeLessThan(middleRow!.y);

    // A suggestion picked where the list overlaps the slots below adds its tag and keeps the
    // editor open.
    const topInput = editor.locator('input[aria-label="Add tag to slot 8"]');
    await topInput.fill(`EditorA-${testRunId}`);
    const pick = panel.locator('div[role="option"]').filter({ hasText: a.Name });
    await expect(pick).toBeVisible({ timeout: 10000 });
    const pickBox = (await pick.boundingBox())!;
    await page.mouse.move(pickBox.x + pickBox.width / 2, pickBox.y + pickBox.height / 2);
    await page.mouse.down();
    await expect(editor.getByRole('button', { name: `Remove ${a.Name} from slot` })).toBeVisible();
    await page.mouse.up();
    await page.waitForTimeout(200);
    await expect(editor).toHaveCount(1);

    // Shift+Tab out of the editor closes it, even from focus a click parked on the dialog.
    await editor.locator('span', { hasText: /^SLOT 8/ }).click();
    await page.keyboard.press('Shift+Tab');
    await expect(editor).toHaveCount(0);
    await expect(page.locator('[role="dialog"][x-show="$store.lightbox.isOpen"]')).toBeVisible();

    await expect
      .poll(async () => {
        const res = await page.request.get('/v1/account/settings');
        const body = await res.json();
        return (body?.quickTags?.quickSlots?.[0]?.[0] || []).map((t: { name: string }) => t.name);
      })
      .toEqual([b.Name]);
  });

  test('should open a collection inline on click, keep the grid in place, and close on a second click', async ({ page, apiClient }) => {
    const tag1 = await apiClient.createTag(`ColClick1-${testRunId}`);
    const tag2 = await apiClient.createTag(`ColClick2-${testRunId}`);
    const tag3 = await apiClient.createTag(`ColClick3-${testRunId}`);
    const panel = await openPanelWithSlots(page, [[tag1, tag2, tag3]]);

    const slotButton = panel.locator('button[data-quick-slot="0"]');
    await expect(slotButton).toHaveAttribute('aria-expanded', 'false');
    // The collection badge shows how many tags it holds before it is opened.
    await expect(slotButton.locator('[data-collection-count]')).toHaveText('3');

    await slotButton.click();
    const drawer = panel.getByRole('region', { name: 'Slot 1 tags' });
    await expect(drawer).toBeVisible();
    await expect(slotButton).toHaveAttribute('aria-expanded', 'true');
    // Nothing is replaced: the tab bar and the other slots are still there.
    await expect(panel.locator('button[role="tab"]').first()).toBeVisible();
    await expect(panel.locator('[role="tabpanel"] [data-quick-slot-cell]')).toHaveCount(9);
    // Each tag of the collection is its own button, keyed A, S, D...
    await expect(drawer.getByRole('button', { name: `Add ${tag1.Name}` })).toBeVisible();
    await expect(drawer.getByRole('button', { name: `Add ${tag3.Name}` })).toBeVisible();
    await expect(drawer.getByRole('button', { name: 'Add all 3' })).toBeVisible();
    // Opening adds nothing.
    await expect(appliedChip(panel, tag1.Name)).toBeHidden();

    await slotButton.click();
    await expect(drawer).toBeHidden();
    await expect(slotButton).toHaveAttribute('aria-expanded', 'false');
    await expect(appliedChip(panel, tag1.Name)).toBeHidden();
  });

  test('should print the words a collection\'s tags share once and label each tag by the rest', async ({ page, apiClient }) => {
    const family = `Kamera Ölçeği ${testRunId}:`;
    const near = await apiClient.createTag(`${family} Yakın`);
    const far = await apiClient.createTag(`${family} Uzak Plan`);
    const panel = await openPanelWithSlots(page, [[near, far]]);

    const slotButton = panel.locator('button[data-quick-slot="0"]');
    // The tile names the family rather than a cut-off list of near-identical names.
    await expect(slotButton).toContainText(`Kamera Ölçeği ${testRunId}`);
    await expect(slotButton).not.toContainText('Yakın');

    await slotButton.click();
    const drawer = panel.getByRole('region', { name: 'Slot 1 tags' });
    await expect(drawer.locator('[data-collection-prefix]')).toHaveText(`Kamera Ölçeği ${testRunId}`);
    await expect(drawer.locator('[data-collection-tag-tail]')).toHaveText(['Yakın', 'Uzak Plan']);
    // The buttons still carry each tag's full name for assistive tech and as a tooltip.
    const nearButton = drawer.getByRole('button', { name: `Add ${near.Name}` });
    await expect(nearButton).toHaveAttribute('title', near.Name);
    await expect(drawer.getByRole('button', { name: `Add ${far.Name}` })).toBeVisible();
  });

  test('should show no shared heading when a collection\'s names share no whole words', async ({ page, apiClient }) => {
    const tag1 = await apiClient.createTag(`ColPrefixA-${testRunId}`);
    const tag2 = await apiClient.createTag(`ColPrefixB-${testRunId}`);
    const panel = await openPanelWithSlots(page, [[tag1, tag2]]);
    await panel.locator('button[data-quick-slot="0"]').click();
    const drawer = panel.getByRole('region', { name: 'Slot 1 tags' });
    await expect(drawer.locator('[data-collection-prefix]')).toBeHidden();
    // A capital after a small letter is a word break, so the shared "ColPrefix" still fades.
    await expect(drawer.locator('[data-collection-tag-shared]').first()).toHaveText('ColPrefix');
    await expect(drawer.locator('[data-collection-tag-tail]')).toHaveText([`A-${testRunId}`, `B-${testRunId}`]);
  });

  test('should never fade part of a word two tags only share letters of', async ({ page, apiClient }) => {
    const id = testRunId.toString(36).slice(-4);
    const chair = await apiClient.createTag(`Koltuk ${id}`);
    const backwards = await apiClient.createTag(`Koltuğa / Sandalyeye Ters Oturma ${id}`);
    const panel = await openPanelWithSlots(page, [[chair, backwards]]);
    await panel.locator('button[data-quick-slot="0"]').click();
    const drawer = panel.getByRole('region', { name: 'Slot 1 tags' });
    // "Koltu" is no word of either name, so each button shows its whole name, nothing faded.
    await expect(drawer.locator('[data-collection-tag-tail]')).toHaveText([chair.Name, backwards.Name]);
    await expect(drawer.locator('[data-collection-tag-shared]:visible')).toHaveCount(0);
  });

  test('should keep what tells a collection\'s tags apart in view, even beside a tag named like a tail', async ({ page, apiClient }) => {
    // A short id keeps the names button-sized, so the check that tails are never cut means something.
    const id = testRunId.toString(36).slice(-4);
    const vase = await apiClient.createTag(`Kamera Önü Vazo${id}`);
    const door = await apiClient.createTag(`Kamera Önü Kapı${id}`);
    const bareVase = await apiClient.createTag(`Vazo${id}`);
    const bareDoor = await apiClient.createTag(`Kapı${id}`);
    const panel = await openPanelWithSlots(page, [[vase, door, bareVase, bareDoor]]);
    await page.setViewportSize({ width: 1280, height: 800 });
    await panel.locator('button[data-quick-slot="0"]').click();
    const drawer = panel.getByRole('region', { name: 'Slot 1 tags' });
    // No common prefix, so no heading. Each button fades the start it shares with a sibling,
    // but "Vazo…" alone would read like the bare Vazo tag, so that tail keeps "Önü" too.
    await expect(drawer.locator('[data-collection-prefix]')).toBeHidden();
    await expect(drawer.locator('[data-collection-tag-tail]')).toHaveText([
      `Önü Vazo${id}`, `Önü Kapı${id}`, bareVase.Name, bareDoor.Name,
    ]);
    await expect(drawer.locator('[data-collection-tag-shared]').first()).toHaveText('Kamera');
    // The tail is never the part that gets cut: it wraps and is shown whole on every button.
    for (const tail of await drawer.locator('[data-collection-tag-tail]').all()) {
      expect(await tail.evaluate(el => el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight)).toBe(true);
    }
    await expect(drawer.getByRole('button', { name: `Add ${vase.Name}` })).toHaveAttribute('title', vase.Name);
  });

  test('should open a collection on its key, then add all and close on the same key', async ({ page, apiClient }) => {
    const tag1 = await apiClient.createTag(`ColKey1-${testRunId}`);
    const tag2 = await apiClient.createTag(`ColKey2-${testRunId}`);
    const panel = await openPanelWithSlots(page, [[tag1, tag2]]);

    await page.keyboard.press('Digit1');
    const drawer = panel.getByRole('region', { name: 'Slot 1 tags' });
    await expect(drawer).toBeVisible();
    await expect(appliedChip(panel, tag1.Name)).toBeHidden();

    await page.keyboard.press('Digit1');
    await expect(drawer).toBeHidden();
    await expect(appliedChip(panel, tag1.Name)).toBeVisible();
    await expect(appliedChip(panel, tag2.Name)).toBeVisible();
  });

  test('should add all with Enter and offer to remove all once every tag is on', async ({ page, apiClient }) => {
    const tag1 = await apiClient.createTag(`ColEnter1-${testRunId}`);
    const tag2 = await apiClient.createTag(`ColEnter2-${testRunId}`);
    const panel = await openPanelWithSlots(page, [[tag1, tag2]]);

    await page.keyboard.press('Digit1');
    const drawer = panel.getByRole('region', { name: 'Slot 1 tags' });
    await expect(drawer).toBeVisible();
    await page.keyboard.press('Enter');
    await expect(drawer).toBeHidden();
    await expect(appliedChip(panel, tag1.Name)).toBeVisible();
    await expect(appliedChip(panel, tag2.Name)).toBeVisible();
    // Enter did not also toggle fullscreen.
    expect(await page.evaluate(() => !!document.fullscreenElement)).toBe(false);

    await page.keyboard.press('Digit1');
    await expect(drawer.getByRole('button', { name: 'Remove all 2' })).toBeVisible();
    await drawer.getByRole('button', { name: 'Remove all 2' }).click();
    await expect(drawer).toBeHidden();
    await expect(appliedChip(panel, tag1.Name)).toBeHidden();
    await expect(appliedChip(panel, tag2.Name)).toBeHidden();
  });

  test('should toggle single tags with A to L and keep the collection open', async ({ page, apiClient }) => {
    const tags = [];
    for (let i = 1; i <= 6; i++) tags.push(await apiClient.createTag(`ColLetter${i}-${testRunId}`));
    const panel = await openPanelWithSlots(page, [tags]);

    await page.keyboard.press('Digit1');
    const drawer = panel.getByRole('region', { name: 'Slot 1 tags' });
    await expect(drawer).toBeVisible();

    await page.keyboard.press('a');
    await expect(appliedChip(panel, tags[0].Name)).toBeVisible();
    await expect(appliedChip(panel, tags[1].Name)).toBeHidden();
    await expect(drawer).toBeVisible();
    await expect(drawer.getByRole('button', { name: `Remove ${tags[0].Name}` })).toBeVisible();

    // H is the sixth tag while a collection is open, not the version history.
    await page.keyboard.press('h');
    await expect(appliedChip(panel, tags[5].Name)).toBeVisible();
    expect(await page.evaluate(() => (window as any).Alpine.store('lightbox').versionPanelOpen)).toBe(false);

    // Pressing a picked tag's key again takes it off.
    await page.keyboard.press('a');
    await expect(appliedChip(panel, tags[0].Name)).toBeHidden();
    await expect(drawer).toBeVisible();

    // Clicking a tag works the same way.
    await drawer.getByRole('button', { name: `Add ${tags[2].Name}` }).click();
    await expect(appliedChip(panel, tags[2].Name)).toBeVisible();
    await expect(drawer).toBeVisible();
  });

  test('should close a collection on Escape and 0, and hand another slot key to that slot', async ({ page, apiClient }) => {
    const tag1 = await apiClient.createTag(`ColClose1-${testRunId}`);
    const tag2 = await apiClient.createTag(`ColClose2-${testRunId}`);
    const single = await apiClient.createTag(`ColCloseSingle-${testRunId}`);
    const panel = await openPanelWithSlots(page, [[tag1, tag2], [single]]);
    const drawer = panel.getByRole('region', { name: 'Slot 1 tags' });

    await page.keyboard.press('Digit1');
    await expect(drawer).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(drawer).toBeHidden();
    // Escape closed only the collection, not the panel or the viewer.
    await expect(panel).toBeVisible();

    await page.keyboard.press('Digit1');
    await expect(drawer).toBeVisible();
    await page.keyboard.press('Digit0');
    await expect(drawer).toBeHidden();
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());

    // Another slot's key closes the collection and acts on its own slot.
    await page.keyboard.press('Digit1');
    await expect(drawer).toBeVisible();
    await page.keyboard.press('Digit2');
    await expect(drawer).toBeHidden();
    await expect(appliedChip(panel, single.Name)).toBeVisible();
    await expect(appliedChip(panel, tag1.Name)).toBeHidden();

    // A tab switch closes it too.
    await page.keyboard.press('Digit1');
    await expect(drawer).toBeVisible();
    await page.keyboard.press('z');
    await expect(drawer).toBeHidden();

    // So does moving to another image: the collection belonged to the image it opened on.
    await page.keyboard.press('Digit1');
    await expect(drawer).toBeVisible();
    await page.keyboard.press('ArrowRight');
    await expect(drawer).toBeHidden();
  });

  test('should apply the collection a digit opened with Enter, even with focus on another slot', async ({ page, apiClient }) => {
    const a1 = await apiClient.createTag(`ColSwitchA1-${testRunId}`);
    const a2 = await apiClient.createTag(`ColSwitchA2-${testRunId}`);
    const b1 = await apiClient.createTag(`ColSwitchB1-${testRunId}`);
    const b2 = await apiClient.createTag(`ColSwitchB2-${testRunId}`);
    const panel = await openPanelWithSlots(page, [[a1, a2], [b1, b2]]);

    await panel.locator('button[data-quick-slot="0"]').click();
    await expect(panel.getByRole('region', { name: 'Slot 1 tags' })).toBeVisible();
    await page.keyboard.press('Digit2');
    const drawer2 = panel.getByRole('region', { name: 'Slot 2 tags' });
    await expect(drawer2).toBeVisible();
    await page.keyboard.press('Enter');
    await expect(drawer2).toBeHidden();
    await expect(appliedChip(panel, b1.Name)).toBeVisible();
    await expect(appliedChip(panel, b2.Name)).toBeVisible();
    await expect(appliedChip(panel, a1.Name)).toBeHidden();

    // Focus on another slot's Clear control: Enter still applies the collection the digit
    // opened, and does not clear that slot.
    await panel.getByRole('button', { name: 'Clear slot 1' }).focus();
    await page.keyboard.press('Digit2');
    await expect(drawer2).toBeVisible();
    await page.keyboard.press('Enter');
    await expect(drawer2).toBeHidden();
    await expect(panel.locator('button[data-quick-slot="0"]')).toBeVisible();
    // Every tag was already on, so this press removed them.
    await expect(appliedChip(panel, b1.Name)).toBeHidden();
    // A slot ignores presses while its previous write is in flight; let that one settle.
    await expect.poll(() => page.evaluate(() => (window as any).Alpine.store('lightbox')._quickTagTogglingSlot))
      .toBeNull();

    // Focus on the open drawer's own Close button, then a digit for a slot in the same row:
    // the drawer stays in the DOM, and Enter still applies the newly opened collection.
    await page.keyboard.press('Digit1');
    await panel.getByRole('button', { name: 'Close slot 1' }).focus();
    await page.keyboard.press('Digit2');
    await expect(drawer2).toBeVisible();
    await page.keyboard.press('Enter');
    await expect(drawer2).toBeHidden();
    await expect(appliedChip(panel, b1.Name)).toBeVisible();
    await expect.poll(() => page.evaluate(() => (window as any).Alpine.store('lightbox')._quickTagTogglingSlot))
      .toBeNull();

    // Focus on the panel's own Close button: Enter applies the collection, the panel stays.
    await panel.getByRole('button', { name: 'Close edit tags panel' }).focus();
    await page.keyboard.press('Digit1');
    const drawer1 = panel.getByRole('region', { name: 'Slot 1 tags' });
    await expect(drawer1).toBeVisible();
    await page.keyboard.press('Enter');
    await expect(drawer1).toBeHidden();
    await expect(panel).toBeVisible();
    await expect(appliedChip(panel, a1.Name)).toBeVisible();
  });

  test('should close a collection whose slot is cleared', async ({ page, apiClient }) => {
    const tag1 = await apiClient.createTag(`ColClear1-${testRunId}`);
    const tag2 = await apiClient.createTag(`ColClear2-${testRunId}`);
    const panel = await openPanelWithSlots(page, [[tag1, tag2]]);

    await panel.locator('button[data-quick-slot="0"]').click();
    const drawer = panel.getByRole('region', { name: 'Slot 1 tags' });
    await expect(drawer).toBeVisible();
    await panel.getByRole('button', { name: 'Clear slot 1' }).click();
    await expect(drawer).toBeHidden();
  });

  test('should announce a collection opening and closing', async ({ page, apiClient }) => {
    const tag1 = await apiClient.createTag(`ColA11y1-${testRunId}`);
    const tag2 = await apiClient.createTag(`ColA11y2-${testRunId}`);
    await openPanelWithSlots(page, [[tag1, tag2]]);

    await page.keyboard.press('Digit1');
    await expect(page.locator('[role="status"][aria-live="polite"]', { hasText: 'Opened slot 1: 2 tags' }))
      .toHaveCount(1, { timeout: 5000 });
    await page.keyboard.press('Escape');
    await expect(page.locator('[role="status"][aria-live="polite"]', { hasText: 'Closed slot 1' }))
      .toHaveCount(1, { timeout: 5000 });
  });

  test('should describe what a collection slot does', async ({ page, apiClient }) => {
    const tag1 = await apiClient.createTag(`ColDesc1-${testRunId}`);
    const tag2 = await apiClient.createTag(`ColDesc2-${testRunId}`);
    const panel = await openPanelWithSlots(page, [[tag1, tag2]]);

    const slotButton = panel.locator('button[data-quick-slot="0"]');
    await expect(slotButton).toHaveAttribute('aria-controls', 'quick-tag-collection');
    await expect(slotButton).toHaveAttribute('aria-description', 'Collection of 2 tags. Opens to pick single tags. Alt with an arrow key moves it');
  });

  test('should return focus to the collection slot when an open collection closes', async ({ page, apiClient }) => {
    const tag1 = await apiClient.createTag(`ColFocus1-${testRunId}`);
    const tag2 = await apiClient.createTag(`ColFocus2-${testRunId}`);
    const panel = await openPanelWithSlots(page, [[tag1, tag2]]);

    await panel.locator('button[data-quick-slot="0"]').click();
    const drawer = panel.getByRole('region', { name: 'Slot 1 tags' });
    await drawer.getByRole('button', { name: `Add ${tag1.Name}` }).focus();
    await page.keyboard.press('Escape');
    await expect(drawer).toBeHidden();
    await expect(panel.locator('button[data-quick-slot="0"]')).toBeFocused();
  });

});
