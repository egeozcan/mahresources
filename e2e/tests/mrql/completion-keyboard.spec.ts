import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';
import { MRQLPage } from '../../pages/MRQLPage';

// What the keyboard does in the MRQL inputs while suggestions are open, load or
// come too late.
test.describe('MRQL completion by keyboard', () => {
  let runId: string;
  let tagName: string;
  let tagId: number;
  let categoryId: number;
  let groupId: number;
  let taggedName: string;
  let otherName: string;
  const noteIds: number[] = [];

  test.beforeAll(async ({ apiClient }) => {
    runId = Math.random().toString(36).substring(2, 8);
    tagName = `kbtag${runId}`;
    taggedName = `Keyboard note ${runId}`;
    otherName = `Unrelated note ${runId}`;
    tagId = (await apiClient.createTag(tagName)).ID;
    categoryId = (await apiClient.createCategory(`kbcat ${runId}`, 'keyboard completion')).ID;
    groupId = (await apiClient.createGroup({ name: `Kbgroup${runId} One`, categoryId })).ID;
    noteIds.push((await apiClient.createNote({ name: taggedName, tags: [tagId], ownerId: groupId })).ID);
    noteIds.push((await apiClient.createNote({ name: otherName })).ID);
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
    await apiClient.deleteGroup(groupId);
    await apiClient.deleteCategory(categoryId);
    await apiClient.deleteTag(tagId);
  });

  const barInput = (page: Page) => page.locator('.mrql-bar input[role="combobox"]');
  const barOptions = (page: Page) => page.locator('.mrql-bar [role="listbox"] [role="option"]');
  const editorOptions = (page: Page) => page.locator('.cm-tooltip-autocomplete [role="option"]');
  const editorText = (page: Page) => page.locator('.cm-content').innerText();

  // completion answers only after release() is called.
  async function holdCompletion(page: Page) {
    let release = () => {};
    const gate = new Promise<void>((resolve) => { release = resolve; });
    let waiting = 0;
    await page.route('**/v1/mrql/complete', async (route) => {
      waiting++;
      await gate;
      await route.continue().catch(() => {}); // aborted meanwhile
    });
    return { release, waiting: () => waiting };
  }

  test('Enter after a finished condition filters the list', async ({ page }) => {
    await page.goto('/notes');
    const input = barInput(page);
    await input.click();
    await input.pressSequentially(`tags = "${tagName}"`);
    await expect(barOptions(page).first()).toContainText('AND');
    await expect(barOptions(page).and(page.locator('[aria-selected="true"]'))).toHaveCount(0);

    await input.press('Enter');
    await page.waitForURL(/mrql=/);
    await expect(input).toHaveValue(`tags = "${tagName}"`);
    await expect(page.getByRole('link', { name: taggedName }).first()).toBeVisible();
    await expect(page.getByRole('link', { name: otherName })).toHaveCount(0);
  });

  test('Enter right after the closing quote filters, with the old list still there', async ({ page }) => {
    await page.goto('/notes');
    const input = barInput(page);
    await input.click();
    await input.pressSequentially(`tags = "${tagName}`);
    await expect(barOptions(page)).toHaveCount(1);
    await expect(barOptions(page)).toHaveAttribute('aria-selected', 'true');
    // No answer comes between the quote and Enter.
    await holdCompletion(page);
    await input.press('"');
    await input.press('Enter');
    await page.waitForURL(/mrql=/);
    await expect(input).toHaveValue(`tags = "${tagName}"`);
    await expect(page.getByRole('link', { name: otherName })).toHaveCount(0);
  });

  test('Enter filters when the last word is written already', async ({ page }) => {
    await page.goto('/notes');
    const input = barInput(page);
    await input.click();
    await input.pressSequentially(`tags = "${tagName}" ORDER BY name`);
    const answered = page.waitForResponse('**/v1/mrql/complete');
    await answered;
    await page.waitForTimeout(100);
    await input.press('Enter');
    await page.waitForURL(/mrql=/);
    await expect(page.getByRole('link', { name: taggedName }).first()).toBeVisible();
  });

  test('two quick letters and Enter still accept the highlighted field', async ({ page }) => {
    await page.goto('/notes');
    const input = barInput(page);
    await input.click();
    await input.pressSequentially('d');
    await expect(barOptions(page).first()).toContainText('description');
    await holdCompletion(page);
    await input.pressSequentially('es');
    await input.press('Enter');
    await expect(input).toHaveValue('description');
  });

  test('the unit of a number is not completed', async ({ page }) => {
    await page.goto('/notes');
    const input = barInput(page);
    await input.click();
    await input.pressSequentially('id > 5');
    await expect(barOptions(page).first()).toBeVisible();
    await input.press('m');
    await expect(barOptions(page)).toHaveCount(0);
    await input.fill('');
    await input.pressSequentially('created > -1m');
    await page.waitForTimeout(600);
    await expect(barOptions(page)).toHaveCount(0);
    await input.press('Enter');
    await page.waitForURL(/mrql=/);
    await expect(input).toHaveValue('created > -1m');

    await page.goto('/mrql');
    await page.locator('.cm-content').click();
    await page.keyboard.type('type = resource AND fileSize > 5m', { delay: 15 });
    await page.waitForTimeout(600);
    await expect(editorOptions(page)).toHaveCount(0);
    await page.keyboard.press('Enter');
    expect((await editorText(page)).split('\n')[0]).toBe('type = resource AND fileSize > 5m');
  });

  for (const query of ['type = note ORDER BY name', 'type = note GROUP BY noteType', 'type = note GROUP BY created.month']) {
    test(`Enter starts a line in the editor after ${query}`, async ({ page }) => {
      await new MRQLPage(page).navigate();
      await page.locator('.cm-content').click();
      await page.keyboard.type(query, { delay: 15 });
      await page.waitForTimeout(600);
      await page.keyboard.press('Enter');
      await expect(page.locator('.cm-content .cm-line')).toHaveCount(2);
      await expect(page.locator('.cm-content .cm-line').first()).toHaveText(query);
    });
  }

  test('an arrow key chooses AND, with a space before it', async ({ page }) => {
    await page.goto('/notes');
    const input = barInput(page);
    await input.click();
    await input.pressSequentially(`tags = "${tagName}"`);
    await expect(barOptions(page).first()).toContainText('AND');
    await input.press('ArrowDown');
    await input.press('Enter');
    await expect(input).toHaveValue(`tags = "${tagName}" AND`);
  });

  test('scope leads to a valid filter in the bar', async ({ page }) => {
    await page.goto('/notes');
    const input = barInput(page);
    await input.click();
    await input.pressSequentially('scope ');
    await expect(barOptions(page)).toHaveCount(4);
    await expect(barOptions(page).first()).toContainText('=');
    await input.press('Enter');
    await expect(input).toHaveValue('scope =');
    await input.pressSequentially(` "Kbgroup${runId}`);
    await expect(barOptions(page)).toHaveCount(1);
    await input.press('Enter');
    await expect(input).toHaveValue(`scope = "Kbgroup${runId} One"`);
    await input.press('Enter');
    await page.waitForURL(/mrql=/);
    await expect(page.getByRole('link', { name: taggedName }).first()).toBeVisible();
    await expect(page.getByRole('link', { name: otherName })).toHaveCount(0);
  });

  for (const leave of ['Escape', 'blur'] as const) {
    test(`a late answer does not reopen the bar's list after ${leave}`, async ({ page }) => {
      await page.goto('/notes');
      const held = await holdCompletion(page);
      const input = barInput(page);
      await input.click();
      await input.pressSequentially(`tags = "${tagName.slice(0, -1)}`);
      await expect.poll(held.waiting).toBeGreaterThan(0);
      if (leave === 'Escape') await input.press('Escape');
      else await input.evaluate((el: HTMLInputElement) => el.blur());
      held.release();
      await page.waitForTimeout(700);
      await expect(barOptions(page)).toHaveCount(0);
      await expect(input).toHaveAttribute('aria-expanded', 'false');
    });
  }

  test('the editor opens no list after the focus has gone', async ({ page }) => {
    await new MRQLPage(page).navigate();
    const held = await holdCompletion(page);
    await page.locator('.cm-content').click();
    await page.keyboard.type(`tags = "${tagName.slice(0, -1)}`);
    await expect.poll(held.waiting).toBeGreaterThan(0);
    await page.locator('.cm-content').evaluate((el: HTMLElement) => el.blur());
    held.release();
    await page.waitForTimeout(700);
    await expect(editorOptions(page)).toHaveCount(0);
  });

  test('fields of linked items are offered and filter', async ({ page }) => {
    await page.goto('/notes');
    const input = barInput(page);
    await input.click();
    await input.pressSequentially('owner.cat');
    await expect(barOptions(page)).toHaveCount(1);
    await expect(barOptions(page)).toContainText('owner.category');
    await input.press('Enter');
    await expect(input).toHaveValue('owner.category');

    await page.goto('/mrql');
    await page.locator('.cm-content').click();
    await page.keyboard.type('type = note AND resources.con', { delay: 15 });
    await expect(editorOptions(page)).toHaveCount(1);
    await page.waitForTimeout(150);
    await page.keyboard.press('Enter');
    expect(await editorText(page)).toBe('type = note AND resources.contentType');
  });

  test('the editor offers dates for a letter and keeps the order of the server', async ({ page }) => {
    await new MRQLPage(page).navigate();
    await page.locator('.cm-content').click();
    await page.keyboard.type('type = note AND created > ', { delay: 15 });
    await expect(editorOptions(page).first()).toBeVisible();
    const relative = (await editorOptions(page).locator('.cm-completionLabel').allInnerTexts())
      .filter((label) => label.startsWith('-'));
    expect(relative[0]).toBe('-7d');
    expect(relative.at(-1)).toBe('-1y');

    await page.keyboard.type('T', { delay: 15 });
    await expect(editorOptions(page).first()).toContainText('TODAY()');
    await expect(editorOptions(page).filter({ hasText: 'TEXT' })).toHaveCount(0);
    await expect(editorOptions(page).filter({ hasText: 'tags' })).toHaveCount(0);
    await page.waitForTimeout(150);
    await page.keyboard.press('Enter');
    expect(await editorText(page)).toBe('type = note AND created > TODAY()');
  });

  test('Enter does not break the line inside a string while names load', async ({ page }) => {
    await new MRQLPage(page).navigate();
    await page.locator('.cm-content').click();
    await page.keyboard.type(`tags = "${tagName.slice(0, -2)}`, { delay: 15 });
    await expect(editorOptions(page)).toHaveCount(1);

    const held = await holdCompletion(page);
    await page.keyboard.type(tagName.slice(-2, -1));
    await expect.poll(held.waiting).toBeGreaterThan(0);
    await page.keyboard.press('Enter');
    expect(await editorText(page)).toBe(`tags = "${tagName.slice(0, -1)}"`);

    held.release();
    await page.waitForTimeout(400);
    await expect(editorOptions(page)).toHaveCount(1);
    await page.keyboard.press('Enter');
    expect(await editorText(page)).toBe(`tags = "${tagName}"`);
  });

  test('Enter after a finished condition starts a line in the editor', async ({ page }) => {
    await new MRQLPage(page).navigate();
    await page.locator('.cm-content').click();
    await page.keyboard.type('type = note AND id > 5 ', { delay: 15 });
    await expect(editorOptions(page).first()).toBeVisible();
    await expect(editorOptions(page).and(page.locator('[aria-selected]'))).toHaveCount(0);
    await page.waitForTimeout(150);
    await page.keyboard.press('Enter');
    await page.keyboard.type('O', { delay: 15 });
    await expect(editorOptions(page).first()).toBeVisible();
    await page.keyboard.press('Escape');
    expect((await editorText(page)).split('\n').map((line) => line.trimEnd())).toEqual(['type = note AND id > 5', 'O']);
  });

  test('a hint shows once the cursor is behind the space after the name', async ({ page }) => {
    await page.goto('/notes');
    const input = barInput(page);
    await input.click();
    await input.pressSequentially(`tags = "no such ${runId}"`);
    const hints = page.getByTestId('mrql-bar-hints');
    await page.waitForTimeout(1000);
    await expect(hints).toBeHidden();
    await input.press('Space');
    await expect(hints).toContainText('No tag named');
  });
});
