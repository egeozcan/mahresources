/**
 * Local drafts of typed block text are keyed by the signed-in account
 * (docs/plans/2026-12-17-note-editing-ux.md, section 4). The key must carry the
 * real user id: keyed 0, every account shares one namespace and the sweep of
 * other accounts' drafts is a no-op.
 */
import { test, expect, loginAs } from '../../fixtures/auth.fixture';
import type { Page } from '@playwright/test';
import { fillCodeMirror } from '../../helpers/codemirror';

const draftKeys = (page: Page) =>
  page.evaluate(() => Object.keys(localStorage).filter((k) => k.startsWith('mah-block-draft:')));

async function me(page: Page) {
  return (await (await page.request.get('/v1/auth/me')).json()) as { userId: number; csrfToken: string };
}

test.describe('auth: block drafts are per account', () => {
  let noteId: number;
  let blockId: number;

  test.beforeAll(async ({ browser, authSeed, authServer }) => {
    const page = await browser.newPage({ baseURL: `http://127.0.0.1:${authServer.port}` });
    await loginAs(page, authSeed.admin);
    const csrf = (await me(page)).csrfToken;
    const note = await page.request.post('/v1/note', {
      headers: { 'X-CSRF-Token': csrf },
      form: { Name: `Draft note ${Date.now()}`, ownerId: String(authSeed.scopeGroupId) },
    });
    expect(note.ok(), await note.text()).toBe(true);
    noteId = (await note.json()).ID;
    const block = await page.request.post('/v1/note/block', {
      headers: { 'X-CSRF-Token': csrf },
      data: { noteId, type: 'text', position: 'd', content: { text: 'saved text' } },
    });
    expect(block.ok(), await block.text()).toBe(true);
    blockId = (await block.json()).id;
    await page.close();
  });

  test('a draft is keyed to the signed-in user, and another account is not offered it', async ({ page, authSeed }) => {
    await loginAs(page, authSeed.user);
    const userId = (await me(page)).userId;
    expect(userId).toBeGreaterThan(0);

    // The save fails, so the typed text stays a draft (a save would remove it).
    await page.route(/\/v1\/note\/block\?/, (route) => route.request().method() === 'PUT'
      ? route.fulfill({ status: 400, contentType: 'application/json', body: JSON.stringify({ error: 'no' }) })
      : route.fallback());
    await page.goto(`/note?id=${noteId}`);
    await page.getByText('Edit Blocks').click();
    const editor = page.locator(`[data-block-id="${blockId}"] .cm-content`);
    await editor.click();
    await fillCodeMirror(editor, 'first account draft');
    await expect(page.locator(`[data-block-id="${blockId}"] [data-block-save-error]`)).toBeVisible();
    await page.evaluate(() => window.dispatchEvent(new Event('pagehide')));
    await expect.poll(() => draftKeys(page)).toEqual([`mah-block-draft:${userId}:${noteId}:${blockId}`]);

    // Another account on the same browser: the first account's draft is neither offered nor kept.
    await page.unroute(/\/v1\/note\/block\?/);
    await page.context().clearCookies();
    await loginAs(page, authSeed.admin);
    expect((await me(page)).userId).not.toBe(userId);
    await page.goto(`/note?id=${noteId}`);
    await expect(page.locator('[data-block-draft]')).toHaveCount(0);
    await expect.poll(() => draftKeys(page)).toEqual([]);
  });
});
