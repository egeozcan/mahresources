import { Page, Locator, expect } from '@playwright/test';
import { acceptConfirm } from '../helpers/confirm-dialog';

export class BasePage {
  readonly page: Page;
  readonly saveButton: Locator;
  readonly nameInput: Locator;
  readonly descriptionInput: Locator;

  constructor(page: Page) {
    this.page = page;
    this.saveButton = page.locator('input[type="submit"][value="Save"], button[type="submit"]:not([form="template-editor-form"]):has-text("Save")');
    this.nameInput = page.locator('input[name="name"]');
    // The Description field is a CodeMirror markdown editor; fill() and
    // clear() work on its contenteditable element.
    this.descriptionInput = page.locator('[data-markdown-field="Description"] .cm-content');
  }

  async fillName(name: string) {
    await this.nameInput.fill(name);
  }

  async fillDescription(description: string) {
    await this.descriptionInput.fill(description);
  }

  /** Set a CodeMirror editor's content by field name, updating both the editor and hidden input */
  async fillCodeEditor(fieldName: string, text: string) {
    const hiddenInput = this.page.locator(`input[type="hidden"][name="${fieldName}"]`);
    await hiddenInput.waitFor({ state: 'attached' });
    const container = hiddenInput.locator('..');
    // Template slot editors sit in clusters that load collapsed; open the
    // enclosing one the way an author would, by its summary.
    const cluster = this.page.locator('details[data-template-cluster]', { has: hiddenInput });
    if ((await cluster.count()) > 0 && !(await cluster.evaluate((d: HTMLDetailsElement) => d.open))) {
      await cluster.locator('> summary').click();
    }
    await container.locator('.cm-editor').first().waitFor({ state: 'visible' });

    await this.page.evaluate(({ name, value }) => {
      const input = document.querySelector(`input[type="hidden"][name="${name}"]`) as HTMLInputElement;
      if (!input) return;
      input.value = value;
      const editorContainer = input.parentElement?.querySelector('.cm-editor')?.parentElement as any;
      if (editorContainer?._cmView) {
        const view = editorContainer._cmView;
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: value }
        });
      }
    }, { name: fieldName, value: text });
  }

  async save() {
    // Use extended timeout for form submission + server processing + redirect
    await this.saveButton.click({ timeout: 30000 });
    await this.page.waitForLoadState('load');
  }

  async selectFromAutocomplete(
    labelText: string,
    searchText: string,
    optionText?: string
  ) {
    // Strategy 1: Use getByRole('combobox') with name to find the input
    let input = this.page.getByRole('combobox', { name: labelText });
    let inputCount = await input.count();

    if (inputCount === 0) {
      // Strategy 2: Find the grid row containing the label and look for combobox within
      // This handles cases where the label is in a span/label and the input is in a sibling div
      const gridRow = this.page.locator(`div.sm\\:grid:has(span:has-text("${labelText}"), label:has-text("${labelText}"))`).first();
      if (await gridRow.count() > 0) {
        input = gridRow.locator('input[role="combobox"]').first();
        inputCount = await input.count();
      }
    }

    if (inputCount === 0) {
      // Strategy 3: Look for container with the label text and find combobox inside
      const container = this.page.locator(`div:has(> span:has-text("${labelText}"), > label:has-text("${labelText}"))`).first();
      if (await container.count() > 0) {
        // Look deeper for the combobox
        input = container.locator('input[role="combobox"]').first();
        inputCount = await input.count();
      }
    }

    if (inputCount === 0) {
      // Strategy 4: Find any combobox in a div that contains the label text
      input = this.page.locator(`div:has-text("${labelText}"):has(input[role="combobox"]) input[role="combobox"]`).first();
      inputCount = await input.count();
    }

    if (inputCount === 0) {
      throw new Error(`Could not find autocomplete input for label: ${labelText}`);
    }

    if (inputCount > 1) {
      input = input.first();
    }

    await input.click();
    // Clear any existing text first
    await input.fill('');
    // Small delay to let any filters apply
    await this.page.waitForTimeout(100);
    await input.fill(searchText);

    // Wait for dropdown to appear and click the matching option.
    // Use :visible to avoid picking hidden options from other autocompleter popovers on the page.
    const option = this.page.locator(`div[role="option"]:visible:has-text("${optionText || searchText}")`).first();
    await option.waitFor({ timeout: 10000 });
    await option.click();

    // Wait for dropdown to close (indicates selection was registered)
    await option.waitFor({ state: 'hidden', timeout: 3000 }).catch(() => {
      // Dropdown might already be hidden, which is fine
    });
  }

  async getPageTitle(): Promise<string> {
    const titleElement = this.page.locator('h1').first();
    return await titleElement.textContent() || '';
  }

  async verifyRedirectContains(pattern: string | RegExp) {
    await expect(this.page).toHaveURL(pattern);
  }

  extractIdFromUrl(): number {
    const url = this.page.url();
    const match = url.match(/[?&]id=(\d+)/);
    return match ? parseInt(match[1]) : 0;
  }

  async verifyElementVisible(text: string) {
    await expect(this.page.locator(`text=${text}`).first()).toBeVisible();
  }

  async verifyElementNotVisible(text: string) {
    await expect(this.page.locator(`text=${text}`)).toHaveCount(0);
  }

  async clickLink(text: string) {
    await this.page.locator(`a:has-text("${text}")`).first().click();
    await this.page.waitForLoadState('load');
  }

  async submitDelete() {
    // The confirmation is the in-app alertdialog now, not window.confirm, so it
    // is answered as ordinary DOM rather than through page.on('dialog').
    const deleteButton = this.page.locator('input[type="submit"][value="Delete"], button:has-text("Delete")').first();
    await deleteButton.click();
    await acceptConfirm(this.page);
    await this.page.waitForLoadState('load');
  }
}
