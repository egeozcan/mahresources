/**
 * E2E tests for block shortcodes in Markdown: a Description and a note's text
 * block. Markdown wraps them in paragraphs, which a browser closes at the first
 * block element inside, so the widgets have to be placed outside of them.
 */
import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/a11y.fixture';

const TEXT = `Tasks: [mrql query='type = note AND name ~ "Md task *" ORDER BY name' scope="global" limit="2" format="list" pager="true"]

[tabs label="Facts"]
[tab label="First"]
first **panel**
[/tab]
[tab label="Second"]

- second panel

[/tab]
[/tabs]

[calendar mrql='type = note AND name ~ "Md task *"' by="meta.due" month="2026-03" scope="global"]

[autorefresh]

**Status:** [meta path="status" inline="true"]

[/autorefresh]

[pills path="status" editable="true" options='["open","done"]']

After the widgets`;

async function useWidgets(page: Page) {
  const reloaded = await page.evaluate(() => ((window as any).__mdNoReload = true));
  expect(reloaded).toBe(true);

  const pager = page.locator('mrql-pager');
  await expect(pager.getByRole('link', { name: 'Md task 1' })).toBeVisible();
  await pager.getByRole('button', { name: 'Next page' }).click();
  await expect(pager.getByRole('link', { name: 'Md task 3' })).toBeVisible();
  await expect(pager.getByRole('link', { name: 'Md task 1' })).toHaveCount(0);
  await expect(pager.getByRole('navigation')).toContainText('Showing 3 of 3');

  const tabs = page.locator('tabs-shortcode');
  await expect(tabs.getByRole('tabpanel')).toHaveText(/first panel/);
  await tabs.getByRole('tab', { name: 'Second' }).click();
  await expect(tabs.getByRole('tabpanel')).toHaveText(/second panel/);

  const calendar = page.locator('calendar-shortcode');
  await expect(calendar.getByRole('table', { name: /March 2026/ })).toBeVisible();
  await calendar.getByRole('button', { name: /Next month/ }).click();
  await expect(calendar.getByRole('table', { name: /April 2026/ })).toBeVisible();

  const status = page.locator('autorefresh-shortcode');
  await expect(status).toHaveText(/Status:\s*open/);
  await page.getByRole('radio', { name: 'done' }).click();
  await expect(status).toHaveText(/Status:\s*done/);

  expect(await page.evaluate(() => (window as any).__mdNoReload)).toBe(true);
  // axe counts a button half under the sticky page header as too small.
  await page.evaluate(() => window.scrollTo(0, 0));
}

test.describe('block shortcodes in Markdown', () => {
  let categoryId: number;
  let groupId: number;
  let noteId: number;
  const taskIds: number[] = [];

  test.beforeEach(async ({ apiClient }) => {
    const meta = '{"status":"open"}';
    categoryId = (await apiClient.createCategory(`Md Groups ${Date.now()}`)).ID;
    groupId = (await apiClient.createGroup({ name: `Md Group ${Date.now()}`, categoryId, description: TEXT, meta })).ID;
    for (let i = 1; i <= 3; i++) {
      taskIds.push((await apiClient.createNote({ name: `Md task ${i}`, ownerId: groupId, meta: '{"due":"2026-03-04"}' })).ID);
    }
    noteId = (await apiClient.createNote({ name: `Md Note ${Date.now()}`, ownerId: groupId, meta })).ID;
    await apiClient.createBlock(noteId, 'text', 'n', { text: TEXT });
  });

  test.afterEach(async ({ apiClient }) => {
    for (const id of [noteId, ...taskIds.splice(0)]) await apiClient.deleteNote(id).catch(() => {});
    await apiClient.deleteGroup(groupId).catch(() => {});
    await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  test('pager, tabs, calendar and autorefresh work in a Description', async ({ page, checkA11y }) => {
    await page.goto(`/group?id=${groupId}`);
    await page.waitForLoadState('load');
    await useWidgets(page);
    await checkA11y();
  });

  for (const view of ['note', 'note/text']) {
    test(`pager, tabs, calendar and autorefresh work in a text block on /${view}`, async ({ page, checkA11y }) => {
      await page.goto(`/${view}?id=${noteId}`);
      await page.waitForLoadState('load');
      await useWidgets(page);
      await checkA11y();
    });
  }
});
