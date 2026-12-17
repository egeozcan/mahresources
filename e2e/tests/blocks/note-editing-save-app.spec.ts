/**
 * Note editing UX, milestone 4b follow-up: an app block's failed code save
 * (docs/plans/2026-12-17-note-editing-ux.md, section 4). The app reports its save through the
 * `block-save-status` event, so the block shows the same error line and Retry as any block,
 * and Retry runs the app's own save again.
 */
import { test, expect } from '../../fixtures/note-app.fixture';
import { editBlock } from '../../helpers/block-actions';

const LABELLED = '<h2>Notes app</h2><label for="n">Your name</label><input id="n"><p role="status" id="s"></p>';
const NEXT = '<h2>Notes app v2</h2><label for="n">Your name</label><input id="n"><p role="status" id="s"></p>';

test('an app block whose code save fails shows the error line with Retry, and Retry saves it', async ({ page, appServer }) => {
  const note = await appServer.api.createNote({ name: `App save failure ${Date.now()}` });
  const block = await appServer.api.createBlock(note.ID, 'app', 'a', { title: 'Notes app', html: LABELLED });
  const card = page.locator(`.block-card[data-block-id="${block.id}"]`);
  const view = async () => (await (await appServer.request.get(`/v1/note/app?blockId=${block.id}`)).json()).html;

  let failing = true;
  await page.route(/\/v1\/note\/app\/content/, (route) => {
    if (failing && route.request().method() === 'PUT') {
      return route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: 'disk full' }) });
    }
    return route.fallback();
  });

  await page.goto(`/note?id=${note.ID}`);
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await editBlock(page, card);
  const html = card.getByTestId('app-html-input');
  await expect(html).toHaveValue(LABELLED);
  await html.fill(NEXT);
  await card.getByTestId('app-save-code').click();

  const error = card.locator('[data-block-save-error]');
  await expect(error).toBeVisible();
  await expect(error).toContainText('Not saved.');
  await expect(card).toHaveAttribute('data-save-status', 'error');
  const retry = error.locator('[data-block-save-retry]');
  await expect(retry).toBeVisible();
  // Done holds on a block that did not save.
  await expect(page.getByTestId('note-bar-retry')).toBeVisible();
  expect(await view()).toBe(LABELLED);

  failing = false;
  await retry.click();
  await expect(error).toHaveCount(0);
  await expect(card).toHaveAttribute('data-save-status', /idle|saved/);
  await expect.poll(view).toBe(NEXT);
  await expect(html).toHaveValue(NEXT);
});

test('after a 409, Load current code clears the block failure and Done leaves edit mode', async ({ page, appServer }) => {
  const note = await appServer.api.createNote({ name: `App conflict ${Date.now()}` });
  const block = await appServer.api.createBlock(note.ID, 'app', 'a', { title: 'Notes app', html: LABELLED });
  const card = page.locator(`.block-card[data-block-id="${block.id}"]`);

  let conflict = true;
  await page.route(/\/v1\/note\/app\/content/, (route) => {
    if (conflict && route.request().method() === 'PUT') {
      conflict = false;
      return route.fulfill({ status: 409, contentType: 'application/json', body: JSON.stringify({ error: 'stale' }) });
    }
    return route.fallback();
  });

  await page.goto(`/note?id=${note.ID}`);
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await editBlock(page, card);
  await card.getByTestId('app-html-input').fill(NEXT);
  await card.getByTestId('app-save-code').click();

  await expect(card).toHaveAttribute('data-save-status', 'error');
  await card.getByTestId('app-load-current-code').click();
  await page.getByRole('alertdialog').getByRole('button', { name: 'Load current code' }).click();

  await expect(card.getByTestId('app-html-input')).toHaveValue(LABELLED);
  await expect(card).toHaveAttribute('data-save-status', /idle|saved/);
  await expect(card.locator('[data-block-save-error]')).toHaveCount(0);

  await page.getByRole('button', { name: 'Done' }).click();
  await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
  await expect(page.getByTestId('note-bar-retry')).toHaveCount(0);
});
