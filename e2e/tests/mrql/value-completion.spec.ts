import { test, expect } from '../../fixtures/base.fixture';
import { MRQLPage } from '../../pages/MRQLPage';

// Real names while typing a value: `tags = "va` offers the tags that start with
// "va", a keyboard choice completes the literal, and the query runs as it stands.
test.describe('MRQL value completion', () => {
  let tagName: string;
  let typed: string;
  let taggedName: string;
  let otherName: string;
  let tagId: number;
  const noteIds: number[] = [];

  test.beforeAll(async ({ apiClient }) => {
    const runId = Math.random().toString(36).substring(2, 8);
    // The umlaut before the cursor, and the quotes in the name, are both part of
    // what the replaced range has to get right.
    typed = `va${runId}`;
    tagName = `Va${runId} "Übersee" trip`;
    taggedName = `Completed note ${runId}`;
    otherName = `Other note ${runId}`;
    tagId = (await apiClient.createTag(tagName)).ID;
    noteIds.push((await apiClient.createNote({ name: taggedName, tags: [tagId] })).ID);
    noteIds.push((await apiClient.createNote({ name: otherName })).ID);
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
    await apiClient.deleteTag(tagId);
  });

  const literal = () => `"${tagName.replace(/"/g, '\\"')}"`;

  test('the editor completes a tag by keyboard and runs the query', async ({ page }) => {
    const mrql = new MRQLPage(page);
    await mrql.navigate();
    await mrql.editorContainer.locator('.cm-content').click();
    await page.keyboard.type(`type = note AND name != "ü" AND tags = "${typed}`, { delay: 15 });

    const option = page.locator('.cm-tooltip-autocomplete [role="option"]');
    await expect(option).toHaveCount(1);
    await expect(option).toContainText(literal());
    await expect(option).toHaveAttribute('aria-selected', 'true');
    // CodeMirror ignores keys for a moment after the list opens.
    await page.waitForTimeout(150);
    await page.keyboard.press('Enter');

    // The editor had closed the quote already; it is replaced, not doubled.
    await expect(mrql.editorContainer.locator('.cm-content'))
      .toHaveText(`type = note AND name != "ü" AND tags = ${literal()}`);
    await page.keyboard.press('Control+Enter');
    await expect(mrql.resultsSection.getByText(taggedName).first()).toBeVisible();
    await expect(mrql.resultsSection.getByText(otherName)).toHaveCount(0);
  });

  test('the list filter bar completes a tag by keyboard and filters', async ({ page }) => {
    await page.goto('/notes');
    const input = page.locator('.mrql-bar input[role="combobox"]');
    await input.click();
    await input.pressSequentially(`name != "ü" AND tags = "${typed}`, { delay: 15 });

    const option = page.locator('.mrql-bar [role="listbox"] [role="option"]');
    await expect(option).toHaveCount(1);
    await expect(option).toContainText(literal());
    await expect(input).toHaveAttribute('aria-activedescendant', (await option.getAttribute('id'))!);
    await input.press('ArrowDown');
    await input.press('Enter');

    await expect(input).toHaveValue(`name != "ü" AND tags = ${literal()}`);
    await expect(input).toBeFocused();
    await expect(option).toHaveCount(0);
    await input.press('Enter');
    await page.waitForURL(/tags|mrql/i);
    await expect(page.getByRole('link', { name: taggedName }).first()).toBeVisible();
    await expect(page.getByRole('link', { name: otherName })).toHaveCount(0);
  });
});
