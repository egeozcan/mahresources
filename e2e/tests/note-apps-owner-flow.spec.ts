import type { Page } from '@playwright/test';
import { test, expect, appFramesDrawn, createEntriesGroup, RSVP_HTML, type NoteAppServer } from '../fixtures/note-app.fixture';

// The criterion-4 sign (docs/plans/2026-12-14-note-apps.md, "Verification per criterion"):
// the owner reviews a grant, narrows it, revokes it, and still finds what visitors
// submitted through global search and MRQL, and does not find a non-searchable
// field's value by search. Also the /admin/shares badges.

// The whole note is on screen, so no click has to scroll first: see appFramesDrawn.
test.use({ viewport: { width: 1280, height: 3600 } });

const SEARCHABLE_WORD = 'zinfandel';
const SECRET_WORD = 'quokkaburrow';

const panel = (page: Page) => page.getByTestId('app-exposure');
const row = (page: Page) => panel(page).getByTestId('app-grant').first();
const press = async (loc: ReturnType<Page['locator']>) => { await loc.focus(); await loc.press('Enter'); };

async function build(server: NoteAppServer, resources: number[] = []) {
  const group: any = await createEntriesGroup(server, 'Owner flow entries');
  const note = await server.api.createNote({ name: `Owner flow ${Date.now()}-${Math.random().toString(36).slice(2, 6)}`, resources });
  const block = await server.api.createBlock(note.ID, 'app', 'a', { title: 'RSVP', html: RSVP_HTML });
  const config = {
    groupId: group.ID, titleField: 'name', permissions: ['list', 'create'], listScope: 'all', editScope: 'own', maxEntries: 200,
    fields: [
      { name: 'name', type: 'string', required: true, maxLength: 80 },
      { name: 'email', type: 'string', maxLength: 120, private: true },
      { name: 'diet', type: 'string', maxLength: 80 },
      { name: 'going', type: 'string', maxLength: 80, searchable: true },
    ],
  };
  const put = await server.request.put('/v1/note/app/grants', {
    data: { blockId: block.id, expectedVersions: {}, grants: [{ name: 'rsvps', kind: 'collection', label: 'Party RSVPs', config }] },
  });
  expect(put.ok(), await put.text()).toBe(true);
  const view = await (await server.request.get(`/v1/note/app?blockId=${block.id}`)).json();
  const enable = await server.request.post('/v1/note/app/grant/enable', {
    data: { blockId: block.id, contentHash: view.draftContentHash, grants: view.grants.map((g: any) => ({ id: g.id, version: g.version })), share: true },
  });
  expect(enable.ok(), await enable.text()).toBe(true);
  const { shareToken } = await enable.json();
  return { noteId: note.ID, blockId: block.id, groupId: group.ID as number, token: shareToken as string };
}

const visitorCall = (server: NoteAppServer, a: { token: string; blockId: number }, op: string, args: unknown) =>
  server.request.post(`${server.shareURL}/s/${a.token}/app/${a.blockId}/call`, { data: { grant: 'rsvps', op, args } });

const searchNames = async (server: NoteAppServer, q: string): Promise<string[]> => {
  const res = await server.request.get(`/v1/search?q=${encodeURIComponent(q)}&limit=50`);
  expect(res.ok()).toBe(true);
  const body = await res.json();
  const hits = Array.isArray(body) ? body : body.results ?? body.Results ?? [];
  return hits.map((h: any) => h.name ?? h.Name ?? h.title ?? '');
};

const mrqlNames = async (server: NoteAppServer, query: string): Promise<string[]> => {
  const res = await server.request.post('/v1/mrql', { data: { query } });
  expect(res.ok(), await res.text()).toBe(true);
  const body = await res.json();
  return (body.notes ?? []).map((n: any) => n.name ?? n.Name);
};

test('the owner reviews, narrows and revokes a grant, then still finds what visitors submitted', async ({ page, appServer }) => {
  const app = await build(appServer);

  // A visitor submits through the live link.
  const sent = await visitorCall(appServer, app, 'create', {
    fields: { name: 'Mina Quillfeather', email: 'mina@example.com', diet: SECRET_WORD, going: SEARCHABLE_WORD },
  });
  expect(sent.ok(), await sent.text()).toBe(true);

  // Review: the panel states what visitors can do and see.
  await page.goto(`/note?id=${app.noteId}`);
  await expect(panel(page)).toBeVisible();
  await appFramesDrawn(page);
  await expect(panel(page).getByTestId('app-status')).toContainText('Shared publicly at');
  await expect(row(page).getByTestId('app-grant-state')).toHaveText('Enabled');

  // Narrow: make diet write-only and stop listing; the grant stays enabled.
  await row(page).getByText('Narrow this grant').click();
  await row(page).getByRole('checkbox', { name: /Write-only: diet/ }).check();
  await expect(page.getByTestId('app-message')).toContainText("'diet' is now write-only");
  await row(page).getByRole('checkbox', { name: 'list' }).uncheck();
  // The save has answered in the browser (the controls are busy until then), not only on the server.
  await expect(page.getByTestId('app-message')).toContainText('Visitors can no longer list');
  await expect(row(page).getByTestId('app-grant-state')).toHaveText('Enabled');
  const refusedList = await visitorCall(appServer, app, 'list', {});
  expect(refusedList.status()).toBe(403);

  // Revoke: disable, then stop sharing. The link dies.
  await press(row(page).getByRole('button', { name: 'Disable Party RSVPs' }));
  await expect(row(page).getByTestId('app-grant-state')).toHaveText('Disabled');
  expect((await visitorCall(appServer, app, 'create', { fields: { name: 'Late' } })).status()).toBe(403);
  await press(panel(page).getByRole('button', { name: 'Stop sharing' }));
  await page.getByRole('alertdialog').getByRole('button', { name: 'Stop sharing' }).click();
  await expect(panel(page).getByTestId('app-status')).toContainText('Not shared');
  expect((await appServer.request.get(`${appServer.shareURL}/s/${app.token}`)).status()).toBe(404);

  // The submission survives the revoke: global search finds it by its title and by
  // the searchable value, polled while the index catches up.
  await expect.poll(() => searchNames(appServer, 'Quillfeather'), { timeout: 10_000 }).toContain('Mina Quillfeather');
  await expect.poll(() => searchNames(appServer, SEARCHABLE_WORD), { timeout: 10_000 }).toContain('Mina Quillfeather');
  // The negative: a non-searchable field's value is not searchable.
  expect(await searchNames(appServer, SECRET_WORD)).not.toContain('Mina Quillfeather');
  expect(await searchNames(appServer, 'mina@example.com')).not.toContain('Mina Quillfeather');

  // MRQL lists the entries through the group they landed in.
  expect(await mrqlNames(appServer, `type = note AND owner = ${app.groupId}`)).toContain('Mina Quillfeather');
});

test('/admin/shares badges an app share with its live grants and whether it collects data', async ({ page, appServer }) => {
  const app = await build(appServer);
  await page.goto('/admin/shares');
  const shareRow = page.locator(`[data-share-note-id="${app.noteId}"]`);
  await expect(shareRow.getByTestId('admin-share-app-live')).toHaveText('1 live grant');
  await expect(shareRow.getByTestId('admin-share-app-collects')).toHaveText('collects data');

  // A plain shared note has neither badge.
  const plain = await appServer.api.createNote({ name: `Plain share ${Date.now()}` });
  await appServer.api.shareNote(plain.ID);
  await page.reload();
  const plainRow = page.locator(`[data-share-note-id="${plain.ID}"]`);
  await expect(plainRow).toBeVisible();
  await expect(plainRow.getByTestId('admin-share-app-live')).toHaveCount(0);

  // Pausing leaves no live grants and the page says so.
  const paused = await appServer.request.post('/v1/note/app/pause', { data: { blockId: app.blockId } });
  expect(paused.ok(), await paused.text()).toBe(true);
  await page.reload();
  await expect(shareRow.getByTestId('admin-share-app-live')).toHaveText('0 live grants');
  await expect(shareRow.getByTestId('admin-share-app-collects')).toHaveCount(0);
});

test("the panel lists a shared app note's extra todos block and attached file as left out of the share", async ({ page, appServer }) => {
  const file = await appServer.api.createResource({ filePath: require('node:path').join(__dirname, '../test-assets/sample-image-21.png'), name: `owner flow file ${Date.now()}` });
  const app = await build(appServer, [file.ID]);
  await appServer.api.createBlock(app.noteId, 'todos', 'b', { items: [{ id: 't1', text: 'Buy balloons', completed: false }] });
  await page.goto(`/note?id=${app.noteId}`);
  const share = panel(page).getByTestId('app-share-exposure');
  await expect(share).toContainText('Not shared while this note has an app');
  await expect(share).toContainText('block: todos');
  await expect(share).toContainText(`resource: ${file.Name}`);
});
