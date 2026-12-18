/**
 * Note editing UX, milestone 1c: the bundled example-blocks plugin (plugins/, not
 * the e2e copy) on a note with one of its blocks. Activate the block, type into its
 * edit UI, activate another block: the typing is still there and the edit HTML was
 * re-rendered through loadRender. (The bundled project-management plugin is held byte
 * for byte equal to its e2e copy, so plugin-project-management.spec.ts covers it.)
 */
import { test as base, expect } from '../../fixtures/base.fixture';
import { ServerInfo, startServer, stopServer } from '../../fixtures/server-manager';
import { editBlock } from '../../helpers/block-actions';

const test = base.extend<{}, { bundled: ServerInfo }>({
  bundled: [async ({}, use) => {
    const server = await startServer(3, { pluginPath: './plugins' });
    await use(server);
    await stopServer(server.proc);
  }, { scope: 'worker', auto: true }],
  baseURL: async ({ bundled }, use) => {
    await use(`http://127.0.0.1:${bundled.port}`);
  },
});

test('example-blocks: typing in an activated block survives activating another, and its edit HTML re-renders', async ({ page, apiClient }) => {
  await apiClient.enablePlugin('example-blocks');
  const note = await apiClient.createNote({ name: `Example blocks ${Date.now()}` });
  const counter = await apiClient.createBlock(note.ID, 'plugin:example-blocks:counter', 'a', { label: 'Count me' });
  await apiClient.createBlock(note.ID, 'text', 'b', { text: 'Another block.' });
  try {
    await page.goto(`/note?id=${note.ID}`);
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    const card = page.locator(`.block-card[data-block-id="${counter.id}"]`);
    const field = card.locator('input[type="text"]');
    await editBlock(page, card, field);
    const rerender = page.waitForResponse((r) => r.url().includes('/render-batch') && (r.request().postData() ?? '').includes('"edit"'));
    await field.fill('Typed label');
    await field.blur();
    await rerender;
    await page.locator('.block-card[data-block-type="text"] .cm-content').first().click();
    await expect(field).toHaveValue('Typed label');
    await expect.poll(async () => (await apiClient.getBlock(counter.id)).content.label).toBe('Typed label');
  } finally {
    await apiClient.deleteNote(note.ID);
  }
});

test('example-blocks: a slow edit render does not pull focus back once the user has moved on', async ({ page, apiClient }) => {
  await apiClient.enablePlugin('example-blocks');
  const note = await apiClient.createNote({ name: `Example blocks slow ${Date.now()}` });
  const counter = await apiClient.createBlock(note.ID, 'plugin:example-blocks:counter', 'a', { label: 'Count me' });
  await apiClient.createBlock(note.ID, 'text', 'b', { text: 'Another block.' });
  try {
    await page.route('**/v1/plugins/block/render-batch', async (route) => {
      if ((route.request().postData() ?? '').includes('"edit"')) await new Promise((r) => setTimeout(r, 800));
      await route.continue();
    });
    await page.goto(`/note?id=${note.ID}`);
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    const card = page.locator(`.block-card[data-block-id="${counter.id}"]`);
    const pill = card.locator('[data-block-edit-pill]');
    await expect(pill).toBeVisible();
    await pill.focus();
    await page.keyboard.press('Enter');
    // The user moves on before the edit render arrives.
    const other = page.locator('.block-card[data-block-type="text"] .cm-content').first();
    await other.click();
    await expect(other).toBeFocused();
    await expect(card.locator('input[type="text"]')).toBeVisible();
    await page.waitForTimeout(300);
    await expect(other).toBeFocused();
  } finally {
    await page.unroute('**/v1/plugins/block/render-batch');
    await apiClient.deleteNote(note.ID);
  }
});
