import { test, expect } from '../fixtures/base.fixture';
import { uniquifyBuffer } from '../helpers/unique-upload';

/**
 * E2E tests for the paste-to-upload feature.
 *
 * The feature detects paste events globally, extracts clipboard content
 * (images or text), and opens a modal to preview and upload. Context is
 * determined from `data-paste-context` attributes on detail pages, or from
 * the `ownerId` query-param on list pages. When no context is found the
 * user sees an info toast instead.
 */

// ---- helpers ---------------------------------------------------------------

/** 1x1 red PNG encoded as base64 (smallest valid PNG). */
const TINY_PNG_B64 = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC';

/**
 * Dispatch a synthetic paste event containing a tiny PNG image.
 *
 * In Chromium the ClipboardEvent constructor ignores the `clipboardData`
 * option, so we build a plain Event and define a custom `clipboardData`
 * property that mirrors the DataTransfer API surface used by the handler.
 *
 * Returns true if the Alpine store opened as a result.
 */
async function pasteImage(page: import('@playwright/test').Page): Promise<boolean> {
  // Unique bytes per paste: the server dedupes uploads by hash, and other specs
  // on this worker's server paste the same 1x1 PNG under their own names, so
  // the upload came back as their resource and test-paste.png was never found.
  return page.evaluate((b64) => {
    const binary = atob(b64);
    const arr = new Uint8Array(binary.length);
    for (let i = 0; i < binary.length; i++) arr[i] = binary.charCodeAt(i);
    const blob = new Blob([arr], { type: 'image/png' });
    const file = new File([blob], 'test-paste.png', { type: 'image/png' });

    // Build a DataTransfer containing the file
    const dt = new DataTransfer();
    dt.items.add(file);

    // Create a real Event and graft clipboardData onto it, since the
    // ClipboardEvent constructor in Chromium ignores its init dict.
    const event = new Event('paste', { bubbles: true, cancelable: true });
    Object.defineProperty(event, 'clipboardData', {
      value: dt,
      writable: false,
      configurable: true,
    });

    window.dispatchEvent(event);

    const store = (window as any).Alpine?.store('pasteUpload');
    return store?.isOpen === true;
  }, uniquifyBuffer(Buffer.from(TINY_PNG_B64, 'base64')).toString('base64'));
}

/**
 * Dispatch a synthetic paste event containing plain text.
 */
async function pasteText(page: import('@playwright/test').Page, text: string) {
  await page.evaluate((txt) => {
    const fakeClipboard = {
      files: [] as File[],
      items: [] as DataTransferItem[],
      types: ['text/plain'] as string[],
      getData(type: string) {
        return type === 'text/plain' ? txt : '';
      },
    };

    const event = new Event('paste', { bubbles: true, cancelable: true });
    Object.defineProperty(event, 'clipboardData', {
      value: fakeClipboard,
      writable: false,
      configurable: true,
    });

    window.dispatchEvent(event);
  }, text);
}

const MODAL_SELECTOR = '[role="dialog"][aria-labelledby="paste-upload-title"]';
const MODAL_TITLE = '#paste-upload-title';
const INFO_TOAST = '[role="status"][aria-live="polite"]';

// ---- tests -----------------------------------------------------------------

test.describe.serial('Paste Upload', () => {
  const uid = Date.now() + Math.floor(Math.random() * 100000);
  let categoryId: number;
  let groupId: number;
  let groupName: string;
  let noteId: number;
  let noteName: string;
  let tagId: number;
  let tagName: string;
  let resourceCategoryId: number;
  let resourceCategoryName: string;
  // Track resources created by paste-upload so we can clean up
  const createdResourceIds: number[] = [];

  test.beforeAll(async ({ apiClient }) => {
    const category = await apiClient.createCategory(
      `PasteTest Category ${uid}`,
    );
    categoryId = category.ID;

    groupName = `PasteTest Group ${uid}`;
    const group = await apiClient.createGroup({
      name: groupName,
      categoryId,
    });
    groupId = group.ID;

    noteName = `PasteTest Note ${uid}`;
    const note = await apiClient.createNote({
      name: noteName,
      ownerId: groupId,
    });
    noteId = note.ID;

    tagName = `PasteTest Tag ${uid}`;
    const tag = await apiClient.createTag(tagName);
    tagId = tag.ID;

    resourceCategoryName = `PasteTest Resource Category ${uid}`;
    const resourceCategory = await apiClient.createResourceCategory(resourceCategoryName);
    resourceCategoryId = resourceCategory.ID;
  });

  // 1. Paste image on group detail -- modal appears with group name + preview
  test('should open modal with image preview on group detail paste', async ({
    page,
    groupPage,
  }) => {
    await groupPage.gotoDisplay(groupId);

    // Make sure body is focused (not a text input)
    await page.locator('body').click();
    await page.waitForTimeout(200);

    await pasteImage(page);

    // Modal should be visible (Alpine reactivity updates the DOM)
    const modal = page.locator(MODAL_SELECTOR);
    await expect(modal).toBeVisible({ timeout: 5000 });

    // Title should include the group name
    const title = page.locator(MODAL_TITLE);
    await expect(title).toContainText(groupName);

    // Should have an image preview (img inside the modal)
    const preview = modal.locator('img');
    await expect(preview).toBeVisible();

    // Item name input should exist
    const nameInput = modal.locator('input[aria-label^="Name for item"]');
    await expect(nameInput).toHaveCount(1);

    // Close modal for next test
    await modal.locator('button:has-text("Cancel")').click();
    await expect(modal).not.toBeVisible();
  });

  test('should update metadata store values from selector changes', async ({ page, groupPage }) => {
    await groupPage.gotoDisplay(groupId);
    await page.locator('body').click();
    await pasteImage(page);

    const modal = page.locator(MODAL_SELECTOR);
    await expect(modal).toBeVisible({ timeout: 5000 });

    const tagInput = modal.getByLabel('Search tags');
    await tagInput.fill(tagName);
    const tagOption = modal.locator('#paste-upload-tags-listbox [role="option"]', { hasText: tagName });
    await expect(tagOption).toBeVisible({ timeout: 10000 });
    await tagOption.click();

    const categoryInput = modal.getByLabel('Search categories');
    await categoryInput.fill(resourceCategoryName);
    const categoryOption = modal.locator('#paste-upload-category-listbox [role="option"]', { hasText: resourceCategoryName });
    await expect(categoryOption).toBeVisible({ timeout: 10000 });
    await categoryOption.click();

    const seriesName = `PasteTest Series ${uid}`;
    const seriesInput = modal.getByLabel('Search or create series');
    await seriesInput.fill(seriesName);
    const createSeriesOption = modal.locator('#paste-upload-series-listbox [role="option"]', { hasText: `Create "${seriesName}"` });
    await expect(createSeriesOption).toBeVisible({ timeout: 10000 });
    await createSeriesOption.click();

    await expect.poll(() => page.evaluate(() => {
      const store = (window as any).Alpine.store('pasteUpload');
      return {
        tags: [...store.tags],
        categoryId: store.categoryId,
        seriesId: store.seriesId,
      };
    })).toEqual({
      tags: [tagId],
      categoryId: resourceCategoryId,
      seriesId: expect.any(Number),
    });

    await expect(modal.getByText(tagName, { exact: true })).toBeVisible();
    await expect(modal.getByText(resourceCategoryName, { exact: true })).toBeVisible();
    await expect(modal.getByText(seriesName, { exact: true })).toBeVisible();
    await modal.locator('button:has-text("Cancel")').click();
  });

  // 2. Upload via modal -- resource created and owned by group
  test('should upload pasted image and create resource owned by group', async ({
    page,
    groupPage,
    apiClient,
  }) => {
    await groupPage.gotoDisplay(groupId);
    await page.locator('body').click();
    await page.waitForTimeout(200);

    await pasteImage(page);
    await page.waitForTimeout(300);

    const modal = page.locator(MODAL_SELECTOR);
    await expect(modal).toBeVisible({ timeout: 5000 });

    // Click Upload
    await modal.locator('button:has-text("Upload")').click();

    // Modal should auto-close after success (with a short delay)
    await expect(modal).not.toBeVisible({ timeout: 10000 });

    // Verify resource was created via API
    const resources = await apiClient.getResources();
    const pastedResource = resources.find(
      (r) => r.ContentType === 'image/png' && r.Name === 'test-paste.png',
    );
    expect(pastedResource).toBeTruthy();
    if (pastedResource) {
      createdResourceIds.push(pastedResource.ID);
    }
  });

  // 3. Paste on groups list page without owner filter -- info toast
  test('should show info toast when pasting on list page without owner', async ({
    page,
    groupPage,
  }) => {
    await groupPage.gotoList();
    await page.locator('body').click();
    await page.waitForTimeout(200);

    await pasteImage(page);

    // Wait for the store to process the paste (the handler is async)
    await page.waitForFunction(
      () => !!(window as any).Alpine?.store('pasteUpload')?.infoMessage,
      { timeout: 5000 },
    );

    // Modal should NOT appear
    const modal = page.locator(MODAL_SELECTOR);
    await expect(modal).not.toBeVisible();

    // The store has the info message -- verify it via JavaScript to avoid
    // x-show timing issues with Alpine's reactivity cycle
    const infoMessage = await page.evaluate(
      () => (window as any).Alpine?.store('pasteUpload')?.infoMessage || '',
    );
    expect(infoMessage).toContain('navigate to a group');
  });

  // 4. Paste while a text input is focused -- no modal (guard works)
  test('should not open modal when pasting inside a text input', async ({
    page,
    groupPage,
  }) => {
    await groupPage.gotoDisplay(groupId);

    // Focus a text input if present, otherwise use the global search
    // The global search input (Cmd+K) is a good candidate
    // But any <input> on the page works; let's find one
    const anyInput = page.locator('input[type="text"], input[type="search"], textarea').first();
    const hasInput = await anyInput.count();

    if (hasInput > 0) {
      await anyInput.focus();
    } else {
      // Open global search to get a text input focused
      await page.keyboard.press('Meta+k');
      await page.waitForTimeout(300);
    }

    await pasteImage(page);
    await page.waitForTimeout(400);

    // Modal should NOT appear
    const modal = page.locator(MODAL_SELECTOR);
    await expect(modal).not.toBeVisible();
  });

  test('should not open modal when pasting into the group name inline editor', async ({
    page,
    groupPage,
  }) => {
    await groupPage.gotoDisplay(groupId);

    const inlineEdit = page.locator('inline-edit[name="name"]');
    await inlineEdit.locator('button[aria-label^="Edit"]').click();

    await inlineEdit.evaluate((host) => {
      const input = host.shadowRoot?.querySelector('input');
      if (!(input instanceof HTMLInputElement)) {
        throw new Error('Group name inline-edit input was not found');
      }

      const clipboardData = {
        files: [] as File[],
        items: [] as DataTransferItem[],
        types: ['text/plain'] as string[],
        getData: (type: string) => type === 'text/plain' ? 'pasted group name' : '',
      };
      const event = new Event('paste', { bubbles: true, composed: true, cancelable: true });
      Object.defineProperty(event, 'clipboardData', { value: clipboardData });
      input.dispatchEvent(event);
    });

    await expect(page.locator(MODAL_SELECTOR)).not.toBeVisible();
    await expect(inlineEdit.locator('input')).toBeFocused();
  });

  // 5. Paste text content on group detail -- modal shows with text snippet
  test('should open modal with text snippet when pasting text on group detail', async ({
    page,
    groupPage,
  }) => {
    await groupPage.gotoDisplay(groupId);
    await page.locator('body').click();
    await page.waitForTimeout(200);

    const textContent = 'Hello world test content for paste upload';
    await pasteText(page, textContent);
    await page.waitForTimeout(300);

    const modal = page.locator(MODAL_SELECTOR);
    await expect(modal).toBeVisible({ timeout: 5000 });

    // Title should include group name
    await expect(page.locator(MODAL_TITLE)).toContainText(groupName);

    // The snippet should be visible somewhere in the modal
    await expect(modal.locator('text=Hello world')).toBeVisible();

    // Close the modal
    await modal.locator('button:has-text("Cancel")').click();
    await expect(modal).not.toBeVisible();
  });

  // 6. Modal close via Cancel
  test('should close modal when Cancel button is clicked', async ({
    page,
    groupPage,
  }) => {
    await groupPage.gotoDisplay(groupId);
    await page.locator('body').click();
    await page.waitForTimeout(200);

    await pasteImage(page);
    await page.waitForTimeout(300);

    const modal = page.locator(MODAL_SELECTOR);
    await expect(modal).toBeVisible({ timeout: 5000 });

    // Click Cancel
    await modal.locator('button:has-text("Cancel")').click();
    await expect(modal).not.toBeVisible();
  });

  // 7. Modal close via ESC key
  test('should close modal when Escape key is pressed', async ({
    page,
    groupPage,
  }) => {
    await groupPage.gotoDisplay(groupId);
    await page.locator('body').click();
    await page.waitForTimeout(200);

    await pasteImage(page);
    await page.waitForTimeout(300);

    const modal = page.locator(MODAL_SELECTOR);
    await expect(modal).toBeVisible({ timeout: 5000 });

    // Press Escape
    await page.keyboard.press('Escape');
    await expect(modal).not.toBeVisible();
  });

  // 8. Paste image on note detail -- modal appears with note name + ownerId context
  test('should open modal with note context on note detail paste', async ({
    page,
    notePage,
  }) => {
    await notePage.gotoDisplay(noteId);
    await page.locator('body').click();
    await page.waitForTimeout(200);

    await pasteImage(page);

    const modal = page.locator(MODAL_SELECTOR);
    await expect(modal).toBeVisible({ timeout: 5000 });

    // Title should include the note name
    const title = page.locator(MODAL_TITLE);
    await expect(title).toContainText(noteName);

    // Verify the store context has the correct type and ownerId
    const context = await page.evaluate(
      () => {
        const ctx = (window as any).Alpine?.store('pasteUpload')?.context;
        return ctx ? { type: ctx.type, id: ctx.id, ownerId: ctx.ownerId } : null;
      },
    );
    expect(context).toBeTruthy();
    expect(context!.type).toBe('note');
    expect(context!.id).toBe(noteId);
    expect(context!.ownerId).toBe(groupId);

    // Close modal
    await modal.locator('button:has-text("Cancel")').click();
    await expect(modal).not.toBeVisible();
  });

  // 9. Paste on groups list page with ownerId filter -- modal appears
  test('should open modal when pasting on list page with owner filter', async ({
    page,
  }) => {
    await page.goto(`/groups?ownerId=${groupId}`);
    await page.locator('body').click();
    await page.waitForTimeout(200);

    await pasteImage(page);

    const modal = page.locator(MODAL_SELECTOR);
    await expect(modal).toBeVisible({ timeout: 5000 });

    // Title should include the group name (resolved from ownerId)
    const title = page.locator(MODAL_TITLE);
    await expect(title).toContainText(groupName);

    // Close modal
    await modal.locator('button:has-text("Cancel")').click();
    await expect(modal).not.toBeVisible();
  });

  // 10. Paste on a group detail page that also contains an unrelated file input
  //     (e.g. one rendered by a category CustomHeader/CustomSidebar or a plugin
  //     slot). The explicit data-paste-context must win: the modal opens and the
  //     file input must NOT swallow the paste. Regression test for the
  //     "file input hijacks paste" bug.
  test('should open modal on group detail even when a file input is present', async ({
    page,
    groupPage,
  }) => {
    await groupPage.gotoDisplay(groupId);
    await page.locator('body').click();
    await page.waitForTimeout(200);

    // Simulate a category CustomHeader / plugin slot that renders a file input.
    await page.evaluate(() => {
      const inp = document.createElement('input');
      inp.type = 'file';
      inp.id = 'spec-injected-file-input';
      document.body.appendChild(inp);
    });

    await pasteImage(page);

    // The paste-upload modal must open with the group context...
    const modal = page.locator(MODAL_SELECTOR);
    await expect(modal).toBeVisible({ timeout: 5000 });
    await expect(page.locator(MODAL_TITLE)).toContainText(groupName);

    // ...and the unrelated file input must not have received the pasted file.
    const injectedCount = await page.evaluate(
      () =>
        (document.querySelector('#spec-injected-file-input') as HTMLInputElement)
          ?.files?.length ?? -1,
    );
    expect(injectedCount).toBe(0);

    // Clean up: close modal and remove the injected input.
    await modal.locator('button:has-text("Cancel")').click();
    await expect(modal).not.toBeVisible();
    await page.evaluate(() =>
      document.querySelector('#spec-injected-file-input')?.remove(),
    );
  });

  test.afterAll(async ({ apiClient }) => {
    // Clean up resources created during tests
    for (const id of createdResourceIds) {
      try {
        await apiClient.deleteResource(id);
      } catch {
        // ignore cleanup errors
      }
    }
    if (noteId) {
      try {
        await apiClient.deleteNote(noteId);
      } catch {
        // ignore
      }
    }
    if (groupId) {
      try {
        await apiClient.deleteGroup(groupId);
      } catch {
        // ignore
      }
    }
    if (tagId) {
      try {
        await apiClient.deleteTag(tagId);
      } catch {
        // ignore
      }
    }
    if (resourceCategoryId) {
      try {
        await apiClient.deleteResourceCategory(resourceCategoryId);
      } catch {
        // ignore
      }
    }
    if (categoryId) {
      try {
        await apiClient.deleteCategory(categoryId);
      } catch {
        // ignore
      }
    }
  });
});
