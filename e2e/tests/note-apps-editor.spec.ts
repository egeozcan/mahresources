import AxeBuilder from '@axe-core/playwright';
import type { Locator, Page } from '@playwright/test';
import { test, expect, appFramesDrawn, createEntriesGroup, RSVP_HTML, type NoteAppServer } from '../fixtures/note-app.fixture';
import { WCAG_AA_TAGS } from '../helpers/accessibility/axe-helper';
import { blockAction } from '../helpers/block-actions';
import { editBlock } from '../helpers/block-actions';

// The owner's editing side of a note app (docs/plans/2026-12-14-note-apps.md, milestone 5b): adding
// an app from the block picker, the code editor with its lint errors, the grants editor with its
// dry-run review, the diff-first Approve dialog and the widening form. Sign-in is off, so the
// browser is the implicit administrator.

// The whole note is on screen, so no click has to scroll first: see appFramesDrawn.
test.use({ viewport: { width: 1280, height: 3600 } });

const LABELLED = '<h2>Notes app</h2><label for="n">Your name</label><input id="n"><p role="status" id="s"></p>';
const UNLABELLED = '<h2>Notes app</h2><input id="n"><p role="status" id="s"></p>';

const grantsJSON = (groupId: number, extra: Record<string, unknown> = {}) => JSON.stringify([{
  name: 'rsvps', kind: 'collection', label: 'Party RSVPs',
  config: {
    groupId, titleField: 'name', permissions: ['list', 'create'], listScope: 'own', editScope: 'own', maxEntries: 200,
    fields: [{ name: 'name', type: 'string', required: true, maxLength: 80 }], ...extra,
  },
}], null, 2);

interface EditorApp { noteId: number; blockId: number; groupId: number; }

/** A note with one app block holding `html`, and no grants. */
async function plainApp(server: NoteAppServer, html = LABELLED): Promise<EditorApp> {
  const group = await createEntriesGroup(server, 'Editor entries');
  const note = await server.api.createNote({ name: `Editor app ${Date.now()}-${Math.random().toString(36).slice(2, 6)}` });
  const block = await server.api.createBlock(note.ID, 'app', 'a', { title: 'Notes app', html });
  return { noteId: note.ID, blockId: block.id, groupId: group.ID };
}

/** A published app with one enabled grant, ready to be edited. */
async function liveApp(server: NoteAppServer): Promise<EditorApp & { hash: string }> {
  const app = await plainApp(server);
  const put = await server.request.put('/v1/note/app/grants', { data: { blockId: app.blockId, expectedVersions: {}, grants: JSON.parse(grantsJSON(app.groupId)) } });
  expect(put.ok(), await put.text()).toBe(true);
  const view = await (await server.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
  const en = await server.request.post('/v1/note/app/grant/enable', {
    data: { blockId: app.blockId, contentHash: view.draftContentHash, grants: view.grants.map((g: any) => ({ id: g.id, version: g.version })), share: true },
  });
  expect(en.ok(), await en.text()).toBe(true);
  return { ...app, hash: view.draftContentHash };
}

/** A live app whose one entry holds a private field (email), so removing the field or the app has something to protect. */
async function appWithPrivateEntry(server: NoteAppServer): Promise<EditorApp> {
  const app = await plainApp(server);
  const fields = [{ name: 'name', type: 'string', required: true, maxLength: 80 }, { name: 'email', type: 'string', maxLength: 200, private: true }];
  const put = await server.request.put('/v1/note/app/grants', { data: { blockId: app.blockId, expectedVersions: {}, grants: JSON.parse(grantsJSON(app.groupId, { fields })) } });
  expect(put.ok(), await put.text()).toBe(true);
  const view = await (await server.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
  const en = await server.request.post('/v1/note/app/grant/enable', {
    data: { blockId: app.blockId, contentHash: view.draftContentHash, grants: view.grants.map((g: any) => ({ id: g.id, version: g.version })) },
  });
  expect(en.ok(), await en.text()).toBe(true);
  const made = await server.request.post('/v1/note/app/call', {
    data: { blockId: app.blockId, mode: 'published', grant: 'rsvps', op: 'create', args: { fields: { name: 'Ann', email: 'ann-private@example.com' } } },
  });
  expect(made.ok(), await made.text()).toBe(true);
  return app;
}

const panel = (page: Page) => page.getByTestId('app-exposure');
const editors = (page: Page) => page.getByTestId('app-editors');
const grantRow = (page: Page, label: string) => panel(page).getByTestId('app-grant').filter({ has: page.getByRole('heading', { name: label }) });

async function openNote(page: Page, app: EditorApp, edit = false) {
  await page.goto(`/note?id=${app.noteId}`);
  await expect(panel(page)).toBeVisible();
  await appFramesDrawn(page);
  if (edit) {
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await editBlock(page, page.locator('.block-card[data-block-type="app"]').first());
    await expect(editors(page)).toBeVisible();
  }
}

async function press(locator: Locator) {
  // A hidden button takes no focus, and the dialog shows its buttons a moment after its heading.
  await expect(locator).toBeVisible();
  await locator.focus();
  await expect(locator).toBeFocused();
  await locator.press('Enter');
}

const viewOf = async (server: NoteAppServer, app: EditorApp) => (await server.request.get(`/v1/note/app?blockId=${app.blockId}&include=diff`)).json();

test.describe('adding an app from the block picker', () => {
  test('a new app block starts as a working page with no grants, and the picker offers it', async ({ page, appServer }) => {
    const note = await appServer.api.createNote({ name: `Picker app ${Date.now()}` });
    await page.goto(`/note?id=${note.ID}`);
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await page.getByTestId('add-block-trigger').click();
    const option = page.locator('[role="option"][data-block-type="app"]');
    await expect(option).toBeVisible();
    await page.getByRole('combobox', { name: /search block types/i }).fill('app');
    await page.keyboard.press('Enter');

    await expect(panel(page)).toBeVisible();
    await expect(editors(page).getByTestId('app-title-input')).toHaveValue('My app');
    await expect(editors(page).getByTestId('app-html-input')).toHaveValue(/<h2>My app<\/h2>/);
    await expect(page.getByTestId('app-draft-preview').frameLocator('iframe').getByRole('heading', { name: 'My app' })).toBeVisible();
    await expect(panel(page)).toContainText('No grants: visitors can look at the app but it reads and writes nothing.');
    const blocks = await (await appServer.request.get(`/v1/note/blocks?noteId=${note.ID}`)).json();
    expect(blocks).toHaveLength(1);
    expect(blocks[0].type).toBe('app');
  });
});

test.describe('the code editor', () => {
  test('a lint error is shown, the fix saves as a draft, and publishing shows the diff first', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    await openNote(page, app, true);
    const html = editors(page).getByTestId('app-html-input');
    await expect(html).toHaveValue(LABELLED);
    await expect(editors(page).getByTestId('app-html-size')).toContainText(`${LABELLED.length.toLocaleString('en-US')} of 524,288 bytes`);

    // An unlabelled control cannot be saved, and the error says where.
    await html.fill(UNLABELLED);
    await press(editors(page).getByTestId('app-save-code'));
    const errors = editors(page).getByTestId('app-lint-errors');
    await expect(errors).toBeVisible();
    await expect(errors).toContainText('Line 1:');
    await expect(html).toHaveAttribute('aria-invalid', 'true');
    await expect(html).toHaveAttribute('aria-describedby', /note-app-html-errors-/);
    expect((await viewOf(appServer, app)).html).toBe(LABELLED);

    // Fix it: it saves as a draft, visitors keep the old version.
    const fixed = '<h2>Notes app v2</h2><label for="n">Your name</label><input id="n"><p role="status" id="s"></p>';
    await html.fill(fixed);
    await press(editors(page).getByTestId('app-save-code'));
    await expect(editors(page).getByTestId('app-code-status')).toHaveText('Code saved as a draft. Visitors keep running the published version until you publish.');
    await expect(errors).toBeHidden();
    const saved = await viewOf(appServer, app);
    expect(saved.html).toBe(fixed);
    expect(saved.publishedContentHash).toBe(app.hash);
    expect(saved.draftContentHash).not.toBe(app.hash);
    // The draft preview re-ran the saved code.
    await expect(page.getByTestId('app-draft-preview').frameLocator('iframe').getByRole('heading', { name: 'Notes app v2' })).toBeVisible();

    // Review changes: the dialog opens on the diff, before the grants.
    await page.getByTestId('app-draft-note').getByRole('button', { name: 'Review and publish' }).focus();
    await page.keyboard.press('Enter');
    const dialog = page.getByRole('dialog', { name: 'Approve Notes app' });
    await expect(dialog.getByTestId('app-diff')).toBeVisible();
    await expect(dialog.getByTestId('app-diff-summary')).toHaveText('1 line added, 1 line removed.');
    await expect(dialog.locator('[data-diff-type="del"]')).toContainText('Notes app</h2>');
    await expect(dialog.locator('[data-diff-type="add"]')).toContainText('Notes app v2</h2>');
    await expect(dialog.getByTestId('app-check-line')).toBeHidden();
    await expect(dialog.getByTestId('app-approve-confirm')).toBeHidden();

    // Continue shows the grants it would re-enable, then Approve puts it live.
    await press(dialog.getByTestId('app-approve-continue'));
    await expect(dialog.getByTestId('app-check-line')).toBeVisible();
    await expect(dialog.getByRole('checkbox', { name: 'Party RSVPs' })).toBeChecked();
    await press(dialog.getByTestId('app-approve-confirm'));
    await expect(dialog).toBeHidden();
    await expect(page.getByTestId('app-message')).toHaveText('Approved. Visitors run the version published just now.');
    const live = await viewOf(appServer, app);
    expect(live.publishedContentHash).toBe(live.draftContentHash);
    expect(live.grants[0].state).toBe('enabled');
    expect(live.grants[0].approvedForPublished).toBe(true);
    await expect(page.locator('iframe[title="Live preview of Notes app"]').contentFrame().getByRole('heading', { name: 'Notes app v2' })).toBeVisible();
  });

  test('saving over code that changed elsewhere is refused, keeps the typed text and offers to load the new code', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    await openNote(page, app, true);
    const html = editors(page).getByTestId('app-html-input');
    await html.fill('<h2>My edit</h2>');
    // Someone else (an agent over the API) saves the draft first.
    const other = '<h2>Their edit</h2>';
    const put = await appServer.request.put('/v1/note/app/content', { data: { blockId: app.blockId, html: other } });
    expect(put.ok(), await put.text()).toBe(true);

    await press(editors(page).getByTestId('app-save-code'));
    const status = editors(page).getByTestId('app-code-status');
    await expect(status).toContainText('The code changed somewhere else after you opened it');
    await expect(html).toHaveValue('<h2>My edit</h2>');
    expect((await viewOf(appServer, app)).html).toBe(other);

    // Loading the new code asks first, because it discards the typed text.
    await press(editors(page).getByTestId('app-load-current-code'));
    const confirm = page.getByRole('alertdialog');
    await expect(confirm).toContainText('discards what you typed');
    await confirm.getByRole('button', { name: 'Load current code' }).click();
    await expect(html).toHaveValue(other);
    await expect(editors(page).getByTestId('app-load-current-code')).toBeHidden();

    // From the loaded base a save goes through.
    await html.fill('<h2>Third</h2>');
    await press(editors(page).getByTestId('app-save-code'));
    await expect(status).toContainText('Code saved as a draft.');
    expect((await viewOf(appServer, app)).html).toBe('<h2>Third</h2>');
  });

  test('when the published code cannot be loaded for the diff, the dialog says so and approval stays off', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    const put = await appServer.request.put('/v1/note/app/content', { data: { blockId: app.blockId, html: '<h2>Changed</h2>' } });
    expect(put.ok(), await put.text()).toBe(true);
    await page.route('**/v1/note/app?*include=diff*', async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      delete body.published;
      await route.fulfill({ response: res, json: body });
    });
    await openNote(page, app);
    await page.getByTestId('app-draft-note').getByRole('button', { name: 'Review and publish' }).click();
    const dialog = page.getByRole('dialog', { name: 'Approve Notes app' });
    await expect(dialog.getByTestId('app-diff-error')).toHaveText('The code visitors run now could not be loaded, so what this approval changes cannot be shown. Close this dialog and open it again.');
    await expect(dialog.getByTestId('app-diff-error')).toHaveAttribute('role', 'alert');
    await expect(dialog.getByTestId('app-approve-confirm')).toBeDisabled();
    await expect(dialog.getByTestId('app-approve-continue')).toBeHidden();
    expect((await viewOf(appServer, app)).publishedContentHash).toBe(app.hash);
  });

  test('a bidi override or zero-width character in the code is shown by its code point in the diff', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    const tricky = '<h2>Notes app</h2>\n<p>safe\u202E gnirts\u200B</p>';
    // The title is refused the same characters, so only the code carries them.
    const badTitle = await appServer.request.put('/v1/note/app/content', { data: { blockId: app.blockId, title: 'Notes\u202Eapp' } });
    expect(badTitle.status()).toBe(422);
    const put = await appServer.request.put('/v1/note/app/content', { data: { blockId: app.blockId, html: tricky } });
    expect(put.ok(), await put.text()).toBe(true);
    await openNote(page, app);
    await page.getByTestId('app-draft-note').getByRole('button', { name: 'Review and publish' }).click();
    const dialog = page.getByTestId('app-approve-dialog');
    const added = dialog.locator('[data-diff-type="add"]').filter({ hasText: 'safe' });
    await expect(added).toHaveCount(1);
    const marks = added.locator('[data-invisible="true"]');
    await expect(marks).toHaveText(['\u27E8U+202E\u27E9', '\u27E8U+200B\u27E9']);
    // The raw characters are gone from the rendered text, so nothing reorders it.
    expect(await added.evaluate((el) => /[\u202E\u200B]/.test(el.textContent || ''))).toBe(false);
  });

  test('with no grants ticked, an approval publishes the code and enables nothing', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    const edited = '<h2>Only the code changed</h2>';
    const put = await appServer.request.put('/v1/note/app/content', { data: { blockId: app.blockId, html: edited } });
    expect(put.ok(), await put.text()).toBe(true);
    await openNote(page, app);
    await page.getByTestId('app-draft-note').getByRole('button', { name: 'Review and publish' }).click();
    const dialog = page.getByRole('dialog', { name: 'Approve Notes app' });
    await press(dialog.getByTestId('app-approve-continue'));
    const approve = dialog.getByTestId('app-approve-confirm');
    await expect(approve).toHaveText('Approve');
    await dialog.getByRole('button', { name: 'Clear' }).click();
    await expect(approve).toHaveText('Publish code only');
    await expect(approve).toBeEnabled();
    await expect(dialog.getByTestId('app-publish-only')).toHaveText('No grants are selected: this publishes the code only.');
    // Publishing new code leaves every grant approved for the old code waiting, so the dialog names what goes offline.
    await expect(dialog.getByTestId('app-offline-on-publish')).toHaveText("Publishing takes 'Party RSVPs' offline for visitors until you approve it again.");
    await dialog.getByRole('checkbox', { name: 'Party RSVPs' }).check();
    await expect(dialog.getByTestId('app-offline-on-publish')).toBeHidden();
    await dialog.getByRole('button', { name: 'Clear' }).click();
    await press(approve);
    await expect(dialog).toBeHidden();
    const live = await viewOf(appServer, app);
    expect(live.publishedContentHash).toBe(live.draftContentHash);
    // The grant was left alone: still enabled, but approved for the older code, so it waits.
    expect(live.grants[0].state).toBe('enabled');
    expect(live.grants[0].approvedForPublished).toBe(false);
  });

  test('a draft changed while the dialog is open is refused, re-reviewed from its new diff, and never approved unseen', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    const v2 = '<h2>Reviewed v2</h2>';
    const v3 = '<h2>Swapped in v3</h2>';
    const put2 = await appServer.request.put('/v1/note/app/content', { data: { blockId: app.blockId, html: v2 } });
    expect(put2.ok(), await put2.text()).toBe(true);
    await openNote(page, app);
    await page.getByTestId('app-draft-note').getByRole('button', { name: 'Review and publish' }).click();
    const dialog = page.getByRole('dialog', { name: 'Approve Notes app' });
    await expect(dialog.locator('[data-diff-type="add"]')).toContainText('Reviewed v2');
    await press(dialog.getByTestId('app-approve-continue'));
    // Continue moves focus to the step heading a tick later; wait for it, or it lands after the next focus.
    await expect(dialog.getByRole('heading', { name: 'Approve Notes app' })).toBeFocused();

    // The draft changes behind the open dialog.
    const put3 = await appServer.request.put('/v1/note/app/content', { data: { blockId: app.blockId, html: v3 } });
    expect(put3.ok(), await put3.text()).toBe(true);
    const sent: string[] = [];
    page.on('request', (r) => { if (r.url().includes('/v1/note/app/grant/enable')) sent.push(r.postData() || ''); });

    await press(dialog.getByTestId('app-approve-confirm'));
    await expect(dialog).toContainText('The app changed while you were reviewing it');
    await expect(dialog.getByRole('heading', { name: 'Approve Notes app' })).toBeFocused();
    // Back on the diff step, showing the draft as it is now.
    await expect(dialog.getByTestId('app-diff')).toBeVisible();
    await expect(dialog.locator('[data-diff-type="add"]')).toContainText('Swapped in v3');
    expect(sent).toHaveLength(1);
    expect((await viewOf(appServer, app)).publishedContentHash).toBe(app.hash);

    // Approving from the re-opened review sends the hash of what was just shown.
    await press(dialog.getByTestId('app-approve-continue'));
    await expect(dialog.getByRole('heading', { name: 'Approve Notes app' })).toBeFocused();
    await press(dialog.getByTestId('app-approve-confirm'));
    await expect(dialog).toBeHidden();
    const live = await viewOf(appServer, app);
    expect(live.publishedContentHash).toBe(live.draftContentHash);
    expect(live.html).toBe(v3);
    expect(sent).toHaveLength(2);
    expect(JSON.parse(sent[1]).contentHash).toBe(live.draftContentHash);
    expect(JSON.parse(sent[0]).contentHash).not.toBe(live.draftContentHash);
  });

  test('after a 409 only the grants that did not change stay ticked; a changed one needs a fresh tick', async ({ page, appServer }) => {
    const app = await plainApp(appServer);
    const second = await createEntriesGroup(appServer, 'Second entries');
    const both = [
      ...JSON.parse(grantsJSON(app.groupId)),
      { ...JSON.parse(grantsJSON(second.ID))[0], name: 'extras', label: 'Extra RSVPs' },
    ];
    const put = await appServer.request.put('/v1/note/app/grants', { data: { blockId: app.blockId, expectedVersions: {}, grants: both } });
    expect(put.ok(), await put.text()).toBe(true);
    const view = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    const en = await appServer.request.post('/v1/note/app/grant/enable', {
      data: { blockId: app.blockId, contentHash: view.draftContentHash, grants: view.grants.map((g: any) => ({ id: g.id, version: g.version })), share: true },
    });
    expect(en.ok(), await en.text()).toBe(true);
    const put2 = await appServer.request.put('/v1/note/app/content', { data: { blockId: app.blockId, html: '<h2>Two grants v2</h2>' } });
    expect(put2.ok(), await put2.text()).toBe(true);

    await openNote(page, app);
    await page.getByTestId('app-draft-note').getByRole('button', { name: 'Review and publish' }).click();
    const dialog = page.getByRole('dialog', { name: 'Approve Notes app' });
    await press(dialog.getByTestId('app-approve-continue'));
    await expect(dialog.getByRole('heading', { name: 'Approve Notes app' })).toBeFocused();
    await expect(dialog.getByRole('checkbox', { name: 'Party RSVPs' })).toBeChecked();
    await expect(dialog.getByRole('checkbox', { name: 'Extra RSVPs' })).toBeChecked();

    // One grant is narrowed behind the open dialog: its version moves, the other's does not.
    const now = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    const edited = now.grants.map((g: any) => ({ name: g.name, kind: g.kind, label: g.label, config: g.name === 'rsvps' ? { ...g.config, maxEntries: 100 } : g.config }));
    const put3 = await appServer.request.put('/v1/note/app/grants', {
      data: { blockId: app.blockId, expectedVersions: Object.fromEntries(now.grants.map((g: any) => [g.name, g.version])), grants: edited },
    });
    expect(put3.ok(), await put3.text()).toBe(true);

    await press(dialog.getByTestId('app-approve-confirm'));
    await expect(dialog).toContainText('The app changed while you were reviewing it');
    await expect(dialog.getByRole('heading', { name: 'Approve Notes app' })).toBeFocused();
    await press(dialog.getByTestId('app-approve-continue'));
    await expect(dialog.getByRole('heading', { name: 'Approve Notes app' })).toBeFocused();
    await expect(dialog.getByRole('checkbox', { name: 'Party RSVPs' })).not.toBeChecked();
    await expect(dialog.getByRole('checkbox', { name: 'Extra RSVPs' })).toBeChecked();
  });

  test('a pending grant edited behind the dialog is unticked after the 409, so it is never approved unread', async ({ page, appServer }) => {
    const app = await plainApp(appServer);
    const put = await appServer.request.put('/v1/note/app/grants', { data: { blockId: app.blockId, expectedVersions: {}, grants: JSON.parse(grantsJSON(app.groupId)) } });
    expect(put.ok(), await put.text()).toBe(true);
    await page.goto(`/note?id=${app.noteId}&appApprove=${app.blockId}`);
    const dialog = page.getByRole('dialog', { name: 'Approve Notes app' });
    const box = dialog.getByRole('checkbox', { name: 'Party RSVPs' });
    await press(dialog.getByTestId('app-approve-continue'));
    await expect(box).toBeChecked();

    const now = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    const wider = now.grants.map((g: any) => ({ name: g.name, kind: g.kind, label: g.label, config: { ...g.config, maxEntries: 900 } }));
    const put2 = await appServer.request.put('/v1/note/app/grants', {
      data: { blockId: app.blockId, expectedVersions: { rsvps: now.grants[0].version }, grants: wider },
    });
    expect(put2.ok(), await put2.text()).toBe(true);

    await press(dialog.getByTestId('app-approve-confirm'));
    await expect(dialog).toContainText('The app changed while you were reviewing it');
    await expect(dialog.getByRole('heading', { name: 'Approve Notes app' })).toBeFocused();
    await press(dialog.getByTestId('app-approve-continue'));
    await expect(box).not.toBeChecked();
    // The deep link ticks Also share, so the button says the note becomes public too.
    await expect(dialog.getByTestId('app-approve-confirm')).toHaveText('Publish code only and share');
    expect((await viewOf(appServer, app)).grants[0].state).toBe('pending');
  });

  test('a truncated diff must be expanded before Approve is enabled', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    const lines = Array.from({ length: 1700 }, (_, i) => `<p>Line ${i}</p>`).join('\n');
    const put = await appServer.request.put('/v1/note/app/content', { data: { blockId: app.blockId, html: lines } });
    expect(put.ok(), await put.text()).toBe(true);
    await openNote(page, app);
    await page.getByTestId('app-draft-note').getByRole('button', { name: 'Review and publish' }).click();
    const dialog = page.getByRole('dialog', { name: 'Approve Notes app' });
    const note = dialog.getByTestId('app-diff-truncated');
    await expect(note).toContainText('more lines are not shown');
    await expect(note).not.toContainText('sections');
    const heading = dialog.getByRole('heading', { name: 'Approve Notes app' });
    await press(dialog.getByTestId('app-approve-continue'));
    await expect(heading).toBeFocused();
    const approve = dialog.getByTestId('app-approve-confirm');
    await expect(approve).toBeDisabled();
    await expect(dialog).toContainText('Show the whole diff before approving.');
    await press(dialog.getByTestId('app-approve-back'));
    await expect(heading).toBeFocused();
    await press(dialog.getByRole('button', { name: 'Show the whole diff' }));
    await expect(dialog.getByTestId('app-diff-truncated')).toBeHidden();
    await expect(dialog.getByRole('region', { name: 'Code changes' })).toBeFocused();
    await expect(dialog.locator('[data-diff-type="add"]').last()).toContainText('Line 1699');
    await press(dialog.getByTestId('app-approve-continue'));
    await expect(approve).toBeEnabled();
  });

  test('with nothing to publish and no grant ticked there is nothing to approve', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    await page.goto(`/note?id=${app.noteId}&appApprove=${app.blockId}`);
    const dialog = page.getByRole('dialog', { name: 'Approve Notes app' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByTestId('app-diff')).toBeHidden();
    await expect(dialog.getByRole('checkbox', { name: 'Party RSVPs' })).not.toBeChecked();
    await expect(dialog.getByTestId('app-approve-confirm')).toBeDisabled();
    await expect(dialog).toContainText('Choose at least one grant to approve.');
  });
});

test.describe('sharing from the sidebar', () => {
  test('unsharing and sharing in the sidebar update the Exposure panel without a reload', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    await openNote(page, app);
    await expect(panel(page).getByTestId('app-status')).toContainText('Shared publicly at');
    const loads: string[] = [];
    page.on('framenavigated', (f) => { if (f === page.mainFrame()) loads.push(f.url()); });

    await page.getByRole('button', { name: 'Unshare' }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Confirm' }).click();
    await expect(panel(page).getByTestId('app-status')).toContainText('Not shared: only people who can edit this note can use it.');
    expect((await viewOf(appServer, app)).shared).toBe(false);

    await page.getByRole('button', { name: 'Share Note' }).click();
    await expect(panel(page).getByTestId('app-status')).toContainText('Shared publicly at');
    expect(loads).toHaveLength(0);
  });
});

test.describe('deleting an app block', () => {
  test('a live app warns that its share link stops working; an app nobody can reach just asks', async ({ page, appServer }) => {
    const live = await liveApp(appServer);
    await openNote(page, live, true);
    await blockAction(page, page.locator('.block-card').first(), 'delete');
    const confirm = page.getByRole('alertdialog');
    await expect(confirm).toContainText('Notes app is shared at a public link with 1 enabled grant');
    await expect(confirm).toContainText('The app stops working at that link');
    await expect(confirm).toContainText('Entries visitors saved stay as notes');
    await expect(confirm).toContainText('This note is shared. Deleting its last app also stops sharing the note.');
    await confirm.getByRole('button', { name: 'Cancel' }).click();
    await expect(panel(page)).toBeVisible();
    expect((await viewOf(appServer, live)).shared).toBe(true);

    const quiet = await plainApp(appServer);
    await openNote(page, quiet, true);
    await blockAction(page, page.locator('.block-card').first(), 'delete');
    await expect(page.getByRole('alertdialog')).toContainText('Delete this block?');
    await expect(page.getByRole('alertdialog')).not.toContainText('share');
    await page.getByRole('alertdialog').getByRole('button', { name: 'Cancel' }).click();
  });

  test('deleting the last app of a shared note stops sharing the note, so its link no longer shows the rest', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    const text = await appServer.api.createBlock(app.noteId, 'text', 'b', { text: 'Private words' });
    expect(text.id).toBeGreaterThan(0);
    const shareUrl = (await viewOf(appServer, app)).shareUrl as string;
    expect(shareUrl).toMatch(/^\/s\//);
    await openNote(page, app, true);
    await blockAction(page, page.locator('.block-card').first(), 'delete');
    const confirm = page.getByRole('alertdialog');
    await expect(confirm).toContainText('This note is shared. Deleting its last app also stops sharing the note.');
    await confirm.getByRole('button', { name: 'Confirm' }).click();
    await expect(panel(page)).toBeHidden();
    const gone = await appServer.request.get(`${appServer.shareURL}${shareUrl}`);
    expect(gone.status(), 'the old link must not serve the rest of the note').toBe(404);
  });

  test('an app whose entries hold private fields says they are removed from those notes, and the delete does it', async ({ page, appServer }) => {
    const app = await appWithPrivateEntry(appServer);
    await openNote(page, app, true);
    await blockAction(page, page.locator('.block-card').first(), 'delete');
    const confirm = page.getByRole('alertdialog');
    await expect(confirm).toContainText('Deleting this app removes the private fields of 1 entry from their notes. The entry notes stay.');
    await confirm.getByRole('button', { name: 'Confirm' }).click();
    await expect(panel(page)).toBeHidden();

    const notes = await (await appServer.request.get(`/v1/notes?ownerId=${app.groupId}`)).json();
    expect(JSON.stringify(notes)).toContain('Ann');
    expect(JSON.stringify(notes)).not.toContain('ann-private@example.com');
  });
});

test.describe('removing a private field that entries hold', () => {
  test('asks before stripping the values from the entry notes, and does nothing when declined', async ({ page, appServer }) => {
    const app = await appWithPrivateEntry(appServer);
    await openNote(page, app);
    const row = grantRow(page, 'Party RSVPs');
    await row.getByText('Narrow this grant').click();
    await row.getByRole('button', { name: 'Remove field email from Party RSVPs' }).click();
    const confirm = page.getByRole('alertdialog');
    await expect(confirm).toContainText('Also remove the private fields from that note');
    await confirm.getByRole('button', { name: 'Cancel' }).click();
    await expect(page.getByTestId('app-message')).toContainText('Not saved: you did not confirm.');
    expect((await viewOf(appServer, app)).grants[0].config.fields.map((f: any) => f.name)).toContain('email');

    await row.getByRole('button', { name: 'Remove field email from Party RSVPs' }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Also remove the private fields' }).click();
    await expect(page.getByTestId('app-message')).toContainText("Removed 'email' from 'Party RSVPs'.");
    expect((await viewOf(appServer, app)).grants[0].config.fields.map((f: any) => f.name)).not.toContain('email');
    const notes = JSON.stringify(await (await appServer.request.get(`/v1/notes?ownerId=${app.groupId}`)).json());
    expect(notes).toContain('Ann');
    expect(notes).not.toContain('ann-private@example.com');
  });

  test('the grants editor review says the save strips them, and saving asks once', async ({ page, appServer }) => {
    const app = await appWithPrivateEntry(appServer);
    await openNote(page, app, true);
    const without = JSON.parse(grantsJSON(app.groupId));
    await editors(page).getByTestId('app-grants-input').fill(JSON.stringify(without));
    await press(editors(page).getByTestId('app-review-grants'));
    await expect(editors(page).getByTestId('app-review-strip')).toContainText('remove the private fields from 1 entry notes');
    await press(editors(page).getByTestId('app-save-grants'));
    await page.getByRole('alertdialog').getByRole('button', { name: 'Also remove the private fields' }).click();
    await expect(editors(page).getByTestId('app-grants-status')).toContainText('Grants saved.');
    const notes = JSON.stringify(await (await appServer.request.get(`/v1/notes?ownerId=${app.groupId}`)).json());
    expect(notes).not.toContain('ann-private@example.com');
  });
});

test.describe('removing a grant that holds entries', () => {
  test('the review says the entries are unlinked, saving asks, and a no changes nothing', async ({ page, appServer }) => {
    const app = await appWithPrivateEntry(appServer);
    await openNote(page, app, true);
    await editors(page).getByTestId('app-grants-input').fill('[]');
    await press(editors(page).getByTestId('app-review-grants'));
    await expect(editors(page).getByTestId('app-review-drop')).toContainText('unlink 1 entries from the app');

    // The save asks about the private fields first, then about the unlinking; a no to the second saves nothing.
    await press(editors(page).getByTestId('app-save-grants'));
    await page.getByRole('alertdialog').getByRole('button', { name: 'Also remove the private fields' }).click();
    const drop = page.getByRole('alertdialog');
    await expect(drop).toContainText('lose their link to the app');
    await expect(drop).toContainText('rsvps');
    await drop.getByRole('button', { name: 'Cancel' }).click();
    await expect(editors(page).getByTestId('app-grants-status')).toContainText('Not saved: you did not confirm.');
    expect((await viewOf(appServer, app)).grants.map((g: any) => g.name)).toContain('rsvps');
    expect((await viewOf(appServer, app)).grants[0].entryCount).toBe(1);

    await press(editors(page).getByTestId('app-save-grants'));
    await page.getByRole('alertdialog').getByRole('button', { name: 'Also remove the private fields' }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Remove grant and unlink entries' }).click();
    await expect(editors(page).getByTestId('app-grants-status')).toContainText('Grants saved.');
    expect((await viewOf(appServer, app)).grants).toHaveLength(0);
    const notes = JSON.stringify(await (await appServer.request.get(`/v1/notes?ownerId=${app.groupId}`)).json());
    expect(notes).toContain('Ann');
  });
});

test.describe('the grants editor', () => {
  test('Review changes names what saving does, including the grants it takes offline, before anything is saved', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    await openNote(page, app, true);
    // Slow every grants call, so a press that does not wait for the review it follows cannot pass by luck.
    await page.route('**/v1/note/app/grants', async (route) => { await new Promise((r) => setTimeout(r, 400)); await route.continue(); });
    const text = editors(page).getByTestId('app-grants-input');
    const original = JSON.parse(await text.inputValue());
    expect(original[0].name).toBe('rsvps');

    // Invalid JSON is listed, linked to the textarea, and nothing is sent.
    await text.fill('[{"name": ');
    await press(editors(page).getByTestId('app-review-grants'));
    const errs = editors(page).getByTestId('app-grants-errors');
    await expect(errs).toContainText('The grants are not valid JSON');
    await expect(text).toHaveAttribute('aria-describedby', /note-app-grants-errors-/);

    // A server-side validation error carries its JSON path.
    const bad = structuredClone(original);
    bad[0].config.maxEntries = 0;
    await text.fill(JSON.stringify(bad));
    await press(editors(page).getByTestId('app-review-grants'));
    await expect(errs).toContainText('config.maxEntries');

    // A widening is reviewed with its consequence, and still not saved.
    const wider = structuredClone(original);
    wider[0].config.maxEntries = 900;
    await text.fill(JSON.stringify(wider));
    await press(editors(page).getByTestId('app-review-grants'));
    const review = editors(page).getByTestId('app-grants-review');
    await expect(review.getByTestId('app-review-change')).toHaveText('Widened: pending approval');
    await expect(review.getByTestId('app-review-offline')).toHaveText("Saving this takes 'Party RSVPs' offline for visitors until you approve it again.");
    expect((await viewOf(appServer, app)).grants[0].config.maxEntries).toBe(200);

    // Saving asks first, and the grant is pending afterwards.
    await press(editors(page).getByTestId('app-save-grants'));
    const confirm = page.getByRole('alertdialog');
    await expect(confirm).toContainText("Saving this takes 'Party RSVPs' offline for visitors until you approve it again.");
    await confirm.getByRole('button', { name: 'Take offline and save' }).click();
    await expect(editors(page).getByTestId('app-grants-status')).toContainText('Party RSVPs is offline for visitors until you approve it again.');
    await expect(grantRow(page, 'Party RSVPs').getByTestId('app-grant-state')).toHaveText('Pending approval');
    expect((await viewOf(appServer, app)).grants[0].config.maxEntries).toBe(900);

    // A narrowing keeps the state.
    const narrower = JSON.parse(await text.inputValue());
    narrower[0].config.maxEntries = 100;
    await text.fill(JSON.stringify(narrower));
    await press(editors(page).getByTestId('app-review-grants'));
    // Editing the text discards the old review at once, so "no offline line" is true before the new review
    // arrives; wait for the narrowed review itself. Save is disabled while the dry run is in flight.
    await expect(review.getByTestId('app-review-change')).toHaveText('Narrowed: keeps its state');
    await expect(review.getByTestId('app-review-offline')).toHaveCount(0);
    await press(editors(page).getByTestId('app-save-grants'));
    await expect(editors(page).getByTestId('app-grants-status')).toHaveText('Grants saved.');
    expect((await viewOf(appServer, app)).grants[0].config.maxEntries).toBe(100);
  });

  test('a grant set written for a new app is reviewed, saved as pending and approved', async ({ page, appServer }) => {
    const app = await plainApp(appServer, RSVP_HTML);
    await openNote(page, app, true);
    await editors(page).getByTestId('app-grants-input').fill(grantsJSON(app.groupId));
    await press(editors(page).getByTestId('app-review-grants'));
    await expect(editors(page).getByTestId('app-review-change')).toHaveText('New, pending approval');
    await press(editors(page).getByTestId('app-save-grants'));
    await expect(grantRow(page, 'Party RSVPs').getByTestId('app-grant-state')).toHaveText('Pending approval');
    await press(grantRow(page, 'Party RSVPs').getByRole('button', { name: 'Approve Party RSVPs' }));
    const dialog = page.getByRole('dialog', { name: 'Approve Notes app' });
    // First publish: the whole draft is listed as added lines before the grants.
    await expect(dialog.getByTestId('app-diff')).toBeVisible();
    await expect(dialog.locator('[data-diff-type="add"]').first()).toBeVisible();
    await press(dialog.getByTestId('app-approve-continue'));
    await expect(dialog.getByRole('heading', { name: 'Approve Notes app' })).toBeFocused();
    await press(dialog.getByTestId('app-approve-confirm'));
    await expect(grantRow(page, 'Party RSVPs').getByTestId('app-grant-state')).toHaveText('Enabled');
  });
});

test.describe('the widening form', () => {
  test('adding a field saves the grant as pending, and Approve puts it live', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    await openNote(page, app);
    const row = grantRow(page, 'Party RSVPs');
    await expect(row.getByTestId('app-grant-state')).toHaveText('Enabled');
    await row.getByText('Widen this grant').click();

    await row.getByLabel('New field name').fill('diet');
    await row.getByLabel('New field type').selectOption('string');
    await row.getByLabel('Longest allowed, in characters').fill('40');
    await row.getByLabel('New field is write-only').check();
    await press(row.getByRole('button', { name: 'Add the field to Party RSVPs' }));
    const confirm = page.getByRole('alertdialog');
    await expect(confirm).toContainText("Saving this takes 'Party RSVPs' offline for visitors until you approve it again.");
    await confirm.getByRole('button', { name: 'Take offline and save' }).click();

    await expect(row.getByTestId('app-grant-state')).toHaveText('Pending approval');
    const pending = (await viewOf(appServer, app)).grants[0];
    expect(pending.state).toBe('pending');
    expect(pending.config.fields.find((f: any) => f.name === 'diet')).toMatchObject({ type: 'string', private: true, maxLength: 40 });

    await press(row.getByRole('button', { name: 'Approve Party RSVPs' }));
    const dialog = page.getByRole('dialog', { name: 'Approve Notes app' });
    await expect(dialog).toContainText('diet');
    await press(dialog.getByTestId('app-approve-confirm'));
    await expect(row.getByTestId('app-grant-state')).toHaveText('Enabled');
    expect((await viewOf(appServer, app)).grants[0].state).toBe('enabled');
  });

  test('an enum field, a higher limit and a new permission each save as pending', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    await openNote(page, app);
    const row = grantRow(page, 'Party RSVPs');
    await row.getByText('Widen this grant').click();

    await row.getByLabel('New field name').fill('going');
    await row.getByLabel('New field type').selectOption('enum');
    await row.getByLabel('Options, separated by commas').fill('yes, no, maybe');
    await row.getByRole('button', { name: 'Add the field to Party RSVPs' }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Take offline and save' }).click();
    await expect(row.getByTestId('app-grant-state')).toHaveText('Pending approval');
    expect((await viewOf(appServer, app)).grants[0].config.fields.find((f: any) => f.name === 'going').options).toEqual(['yes', 'no', 'maybe']);

    // A pending grant needs no "offline" confirmation: the save is immediate.
    await row.getByLabel('Raise the entry cap above 200').fill('150');
    await row.getByRole('button', { name: 'Raise the limit of Party RSVPs' }).click();
    await expect(page.getByTestId('app-message')).toContainText('Enter a whole number above the current limit of 200.');
    await row.getByLabel('Raise the entry cap above 200').fill('600');
    await row.getByRole('button', { name: 'Raise the limit of Party RSVPs' }).click();
    await expect(page.getByTestId('app-message')).toContainText('Limit raised to 600.');
    expect((await viewOf(appServer, app)).grants[0].config.maxEntries).toBe(600);

    await row.getByRole('checkbox', { name: 'Allow visitors to update' }).check();
    await expect(page.getByTestId('app-message')).toContainText('Saved. Approve it to turn the new permission on.');
    expect((await viewOf(appServer, app)).grants[0].config.permissions).toEqual(['list', 'create', 'update']);
    await expect(row.getByRole('checkbox', { name: 'Allow visitors to update' })).toBeHidden();

    // A bad name is the server's refusal, shown with its path.
    await row.getByLabel('New field name').fill('bad name!');
    await row.getByRole('button', { name: 'Add the field to Party RSVPs' }).click();
    await expect(page.getByTestId('app-message')).toContainText('fields');
    expect((await viewOf(appServer, app)).grants[0].config.fields.map((f: any) => f.name)).toEqual(['name', 'going']);
  });
});

test.describe('keyboard and accessibility', () => {
  test('the editors and the diff step have no axe violations, and the diff dialog is keyboard operable', async ({ page, appServer }) => {
    await page.setViewportSize({ width: 1280, height: 3600 });
    const app = await liveApp(appServer);
    const put = await appServer.request.put('/v1/note/app/content', { data: { blockId: app.blockId, html: LABELLED.replace('Notes app', 'Notes app, edited') } });
    expect(put.ok(), await put.text()).toBe(true);
    await openNote(page, app, true);
    await editors(page).getByTestId('app-review-grants').click();
    await expect(editors(page).getByTestId('app-grants-review')).toBeVisible();
    await grantRow(page, 'Party RSVPs').getByText('Widen this grant').click();
    await page.evaluate(() => window.scrollTo(0, 0));
    const scan = async (label: string, include?: string) => {
      let b = new AxeBuilder({ page }).withTags(WCAG_AA_TAGS);
      if (include) b = b.include(include);
      const results = await b.analyze();
      expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`), label).toEqual([]);
    };
    await scan('editors and the widening form');

    await page.getByTestId('app-draft-note').getByRole('button', { name: 'Review and publish' }).focus();
    await page.keyboard.press('Enter');
    const dialog = page.getByRole('dialog', { name: 'Approve Notes app' });
    await expect(dialog.getByTestId('app-diff')).toBeVisible();
    // Focus lands on the heading and Tab stays inside the dialog.
    await expect(dialog.getByRole('heading', { name: 'Approve Notes app' })).toBeFocused();
    for (let i = 0; i < 6; i++) {
      await page.keyboard.press('Tab');
      expect(await dialog.evaluate((d) => d.contains(document.activeElement))).toBe(true);
    }
    await scan('diff step', '[data-testid="app-approve-dialog"]');
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    // Focus returns to the control that opened it.
    await expect(page.getByTestId('app-draft-note').getByRole('button', { name: 'Review and publish' })).toBeFocused();
  });
});

test.describe('the grants editor and concurrent changes', () => {
  test('a change made elsewhere is refused, keeps the typed grants and offers to load the current ones', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    await openNote(page, app, true);
    const text = editors(page).getByTestId('app-grants-input');
    const typed = JSON.parse(await text.inputValue());
    typed[0].label = 'My label';
    await text.fill(JSON.stringify(typed));

    // An agent saves the grants first.
    const view = await viewOf(appServer, app);
    const theirs = JSON.parse(grantsJSON(app.groupId));
    theirs[0].label = 'Their label';
    const put = await appServer.request.put('/v1/note/app/grants', { data: { blockId: app.blockId, expectedVersions: { rsvps: view.grants[0].version }, grants: theirs } });
    expect(put.ok(), await put.text()).toBe(true);

    await press(editors(page).getByTestId('app-save-grants'));
    const status = editors(page).getByTestId('app-grants-status');
    await expect(status).toContainText('Load the current grants');
    expect(JSON.parse(await text.inputValue())[0].label).toBe('My label');
    expect((await viewOf(appServer, app)).grants[0].label).toBe('Their label');

    await press(editors(page).getByTestId('app-load-current-grants'));
    const confirm = page.getByRole('alertdialog');
    await expect(confirm).toContainText('discards what you typed');
    await confirm.getByRole('button', { name: 'Load current grants' }).click();
    await expect.poll(async () => JSON.parse(await text.inputValue())[0].label).toBe('Their label');
    await expect(editors(page).getByTestId('app-load-current-grants')).toBeHidden();
  });

  // The draft preview reports its check on its own and the panel reads the app
  // again; a limit the owner is typing must survive that read.
  test('a background read keeps a limit the owner is typing', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    await openNote(page, app);
    const row = grantRow(page, 'Party RSVPs');
    await row.getByText('Narrow this grant').click();
    const limit = row.getByLabel('Most entries');
    await limit.fill('100');
    await limit.evaluate((el) => (window as any).Alpine.$data(el).reload());
    await expect(limit).toHaveValue('100');
    await press(row.getByRole('button', { name: 'Lower the limit of Party RSVPs' }));
    await expect(page.getByTestId('app-message')).toContainText('Limit lowered to 100.');
    expect((await viewOf(appServer, app)).grants[0].config.maxEntries).toBe(100);
  });

  test('a save made from the panel does not make the typed grants stale', async ({ page, appServer }) => {
    const app = await liveApp(appServer);
    await openNote(page, app, true);
    const text = editors(page).getByTestId('app-grants-input');
    const typed = JSON.parse(await text.inputValue());
    typed[0].label = 'Typed label';
    await text.fill(JSON.stringify(typed));

    // The Lower button on the panel saves the grants itself.
    const row = grantRow(page, 'Party RSVPs');
    await row.getByText('Narrow this grant').click();
    await row.getByLabel('Most entries').fill('100');
    await press(row.getByRole('button', { name: 'Lower the limit of Party RSVPs' }));
    await expect(page.getByTestId('app-message')).toContainText('Limit lowered to 100.');
    expect((await viewOf(appServer, app)).grants[0].config.maxEntries).toBe(100);

    // The typed text is still there, and saving it is not refused as a conflict.
    // It still says the limit is 200, so the review says it widens the grant.
    expect(JSON.parse(await text.inputValue())[0].label).toBe('Typed label');
    await press(editors(page).getByTestId('app-save-grants'));
    await page.getByRole('alertdialog').getByRole('button', { name: 'Take offline and save' }).click();
    await expect(editors(page).getByTestId('app-grants-status')).not.toContainText('Load the current grants');
    await expect.poll(async () => (await viewOf(appServer, app)).grants[0].label).toBe('Typed label');
  });
});
