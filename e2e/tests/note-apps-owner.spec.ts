import AxeBuilder from '@axe-core/playwright';
import type { Page } from '@playwright/test';
import { test, expect, appFramesDrawn, createEntriesGroup, RSVP_HTML, type NoteAppServer } from '../fixtures/note-app.fixture';
import { WCAG_AA_TAGS } from '../helpers/accessibility/axe-helper';
import { editBlock } from '../helpers/block-actions';

// The owner's side of a note app on the note page: the Exposure panel, approving,
// narrowing, pausing, rotating and stopping (docs/plans/2026-12-14-note-apps.md,
// "Note page UI", milestone 5a). Each test builds its own app, so none depends on
// another. The suite runs with sign-in off, where the browser is the implicit
// administrator; the read-only viewer card is in tests/auth.

// The whole note is on screen, so no click has to scroll first: see appFramesDrawn.
test.use({ viewport: { width: 1280, height: 3600 } });

interface OwnerApp { noteId: number; blockId: number; groupId: number; }

const rsvpConfig = (groupId: number, extra: Record<string, unknown> = {}) => ({
  groupId, titleField: 'name', permissions: ['list', 'create'], listScope: 'all', editScope: 'own', maxEntries: 500,
  fields: [
    { name: 'name', type: 'string', required: true, maxLength: 80 },
    { name: 'email', type: 'string', format: 'email' },
    { name: 'going', type: 'enum', options: ['yes', 'no', 'maybe'] },
  ],
  ...extra,
});

/** A note holding an RSVP app block with its grants proposed, so they start pending. */
async function proposedApp(server: NoteAppServer, opts: { html?: string; extraGrant?: boolean } = {}): Promise<OwnerApp> {
  const group = await createEntriesGroup(server, 'Party 2027');
  const note = await server.api.createNote({ name: `Owner app ${Date.now()}-${Math.random().toString(36).slice(2, 6)}` });
  const block = await server.api.createBlock(note.ID, 'app', 'a', { title: 'RSVP', html: opts.html ?? RSVP_HTML });
  const grants: unknown[] = [{ name: 'rsvps', kind: 'collection', label: 'Party RSVPs', config: rsvpConfig(group.ID) }];
  if (opts.extraGrant) {
    grants.push({ name: 'guests', kind: 'collection', label: 'Guest book', config: rsvpConfig(group.ID, { listScope: 'own' }) });
  }
  const res = await server.request.put('/v1/note/app/grants', { data: { blockId: block.id, grants, expectedVersions: {} } });
  expect(res.ok(), await res.text()).toBe(true);
  return { noteId: note.ID, blockId: block.id, groupId: group.ID };
}

/** Approve every grant through the REST route, the way a person's click ends up. */
async function approveAll(server: NoteAppServer, app: OwnerApp, share = true) {
  const view = await (await server.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
  const res = await server.request.post('/v1/note/app/grant/enable', {
    data: { blockId: app.blockId, contentHash: view.draftContentHash, grants: view.grants.map((g: any) => ({ id: g.id, version: g.version })), share },
  });
  expect(res.ok(), await res.text()).toBe(true);
  return res.json();
}

const panel = (page: Page) => page.getByTestId('app-exposure');
const grantRow = (page: Page, label: string) => panel(page).getByTestId('app-grant').filter({ has: page.getByRole('heading', { name: label }) });

/** Open the note page and wait for the panel to have loaded. */
async function openNote(page: Page, app: OwnerApp) {
  await page.goto(`/note?id=${app.noteId}`);
  await expect(panel(page)).toBeVisible();
  await appFramesDrawn(page);
}

/** Press a button with the keyboard only: focus it, then Enter. */
async function press(locator: ReturnType<Page['locator']>) {
  await locator.focus();
  await expect(locator).toBeFocused();
  await locator.press('Enter');
}

test.describe('Exposure panel: approving', () => {
  test('a pending grant is approved and shared with the keyboard only, and the app goes live', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await openNote(page, app);

    await expect(panel(page).getByTestId('app-status')).toContainText('Not shared: only people who can edit this note can use it.');
    const row = grantRow(page, 'Party RSVPs');
    await expect(row.getByTestId('app-grant-state')).toHaveText('Pending approval');
    // The summary is the server's: the panel states what visitors can do.
    await expect(row).toContainText('Proposed, not yet approved.');

    // Never published: the draft runs with sample data, inert until the owner chooses.
    const draft = page.getByTestId('app-draft-preview');
    await expect(draft).toContainText('Not published yet: showing your draft with sample data');
    await expect(draft.getByTestId('app-draft-label')).toHaveText("Draft with sample data. Not the live app; don't type real information here.");
    const draftFrame = draft.locator('iframe');
    await expect(draftFrame).toHaveJSProperty('inert', true);
    await expect(draft.frameLocator('iframe').getByLabel('Your name')).toBeAttached();
    await press(draft.getByRole('button', { name: 'Interact with draft' }));
    await expect(draftFrame).toHaveJSProperty('inert', false);

    // Approve, keyboard only.
    await press(row.getByRole('button', { name: 'Approve Party RSVPs' }));
    const dialog = page.getByRole('dialog', { name: 'Approve RSVP' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('heading', { name: 'Approve RSVP' })).toBeFocused();
    // Nothing is published yet, so the dialog opens on the whole draft as added lines.
    await expect(dialog.getByTestId('app-approve-code-warning')).toHaveText('You are approving this code. It sees everything visitors type into it.');
    await expect(dialog.getByTestId('app-approve-step')).toHaveText('Step 1 of 2: what changes in the code');
    await expect(dialog.getByTestId('app-diff')).toContainText('First publish.');
    await expect(dialog.locator('[data-diff-type="add"]').first()).toBeVisible();
    await expect(dialog.locator('[data-diff-type="del"]')).toHaveCount(0);
    await press(dialog.getByTestId('app-approve-continue'));
    // The draft ran in the browser, so the check line fills in by itself.
    await expect(dialog.getByTestId('app-check-line')).toHaveText("Reported by the draft preview: no problems (reported by the app's own page, not verified).");
    await expect(dialog.getByRole('checkbox', { name: 'Party RSVPs' })).toBeChecked();
    await dialog.getByRole('checkbox', { name: /Also share this note publicly/ }).check();
    await press(dialog.getByTestId('app-approve-confirm'));

    await expect(dialog).toBeHidden();
    await expect(panel(page).getByTestId('app-status')).toContainText('Shared publicly at');
    await expect(row.getByTestId('app-grant-state')).toHaveText('Enabled');
    await expect(row).toContainText(/Approved on /);
    await expect(page.getByTestId('app-message')).toHaveText('Approved and shared. The app is live at the link.');
    // Focus came back to a control on the page, not to the removed dialog.
    await expect(panel(page).getByRole('button', { name: 'Exposure' })).toBeFocused();

    // The published preview now runs against live grants, and visitors get the same code.
    await expect(page.locator('iframe[title="Live preview of RSVP"]')).toBeVisible();
    const link = await panel(page).getByTestId('app-status').getByRole('link').getAttribute('href');
    expect(link).toMatch(/\/s\/[a-z0-9]+$/);
    await page.goto(`${appServer.shareURL}${new URL(link!, 'http://x').pathname}`);
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
  });

  test('a code error that blocks publishing, and known accessibility problems, stop Approve until acknowledged', async ({ page, appServer }) => {
    const html = '<div id="slot"></div><script>var i = document.createElement("input"); document.getElementById("slot").appendChild(i);</script>';
    const app = await proposedApp(appServer, { html });
    await openNote(page, app);
    await press(grantRow(page, 'Party RSVPs').getByRole('button', { name: 'Approve Party RSVPs' }));
    const dialog = page.getByRole('dialog', { name: 'Approve RSVP' });
    await press(dialog.getByTestId('app-approve-continue'));
    // An input built in script has no accessible name: the runtime check finds it.
    await expect(dialog.getByTestId('app-check-line')).toContainText('Checked: 1 problem');
    await expect(dialog).toContainText('A form control has no accessible name');
    const approve = dialog.getByTestId('app-approve-confirm');
    await expect(approve).toBeDisabled();
    await dialog.getByRole('checkbox', { name: 'Publish anyway' }).check();
    await expect(approve).toBeEnabled();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByTestId('app-grant').getByRole('button', { name: 'Approve Party RSVPs' })).toBeFocused();
    // The panel lists the warning too.
    await expect(page.getByTestId('app-runtime-warnings')).toContainText('A form control has no accessible name');
  });

  test('the approveUrl deep link opens the dialog with the pending grants selected', async ({ page, appServer }) => {
    const app = await proposedApp(appServer, { extraGrant: true });
    // Approve only the first grant against the current code, then propose a change that
    // sends the second one back: the deep link must select what still needs a person.
    const view = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    const first = view.grants.find((g: any) => g.name === 'rsvps');
    const ok = await appServer.request.post('/v1/note/app/grant/enable', {
      data: { blockId: app.blockId, contentHash: view.draftContentHash, grants: [{ id: first.id, version: first.version }] },
    });
    expect(ok.ok(), await ok.text()).toBe(true);
    expect(view.approveUrl).toBe(`/note?id=${app.noteId}&appApprove=${app.blockId}`);

    await page.goto(view.approveUrl);
    const dialog = page.getByRole('dialog', { name: 'Approve RSVP' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('checkbox', { name: 'Guest book' })).toBeChecked();
    await expect(dialog.getByRole('checkbox', { name: 'Party RSVPs' })).not.toBeChecked();
    // The draft ran automatically on the deep link and reported its check.
    await expect(dialog.getByTestId('app-check-line')).toHaveText("Reported by the draft preview: no problems (reported by the app's own page, not verified).");
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
  });

  test('the approveUrl deep link on an unshared note ticks Also share, so one click publishes and shares', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    const before = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    expect(before.shared).toBe(false);

    await page.goto(before.approveUrl);
    const dialog = page.getByRole('dialog', { name: 'Approve RSVP' });
    await expect(dialog).toBeVisible();
    await press(dialog.getByTestId('app-approve-continue'));
    await expect(dialog.getByRole('checkbox', { name: /Also share this note publicly/ })).toBeChecked();
    await dialog.getByTestId('app-approve-confirm').click();
    await expect(dialog).toBeHidden();

    const after = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    expect(after.shared).toBe(true);
    expect(after.shareUrl).toBeTruthy();
  });

  test('the normal Approve button leaves Also share unticked', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await openNote(page, app);
    await panel(page).getByRole('button', { name: 'Approve Party RSVPs' }).click();
    const dialog = page.getByRole('dialog', { name: 'Approve RSVP' });
    await expect(dialog).toBeVisible();
    await press(dialog.getByTestId('app-approve-continue'));
    await expect(dialog.getByRole('checkbox', { name: /Also share this note publicly/ })).not.toBeChecked();
  });
});

test.describe('Exposure panel: narrowing and controls', () => {
  test('narrowing saves at once and keeps the grant enabled; widening takes it offline', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await approveAll(appServer, app);
    await openNote(page, app);
    const row = grantRow(page, 'Party RSVPs');
    await expect(row.getByTestId('app-grant-state')).toHaveText('Enabled');
    await expect(row.getByTestId('app-grant-count')).toHaveText('0 of 500 used');
    await row.getByText('Narrow this grant').click();

    // Lower the cap, with the plan's words about existing entries.
    const limit = row.getByLabel('Most entries');
    await limit.fill('50');
    await press(row.getByRole('button', { name: 'Lower the limit of Party RSVPs' }));
    await expect(page.getByTestId('app-message')).toContainText('Limit lowered to 50. Existing entries stay; new ones are refused while the count is over the cap.');
    await expect(row.getByTestId('app-grant-count')).toHaveText('0 of 50 used');
    await expect(row.getByTestId('app-grant-state')).toHaveText('Enabled');
    // Raising is refused here, with a pointer to the agent or the editor.
    await limit.fill('900');
    await row.getByRole('button', { name: 'Lower the limit of Party RSVPs' }).click();
    await expect(page.getByTestId('app-message')).toContainText('To raise this limit, ask the agent');
    await expect(limit).toHaveValue('50');

    // Make a field write-only: visitors never see it again.
    const email = row.getByRole('checkbox', { name: /Write-only: email/ });
    await expect(email).not.toBeChecked();
    await email.check();
    await expect(page.getByTestId('app-message')).toContainText("'email' is now write-only");
    await expect(email).toBeChecked();
    await expect(email).toBeDisabled();
    await expect(row).toContainText('email');

    // listScope all -> own.
    await press(row.getByRole('button', { name: 'Show visitors only their own entries' }));
    await expect(row.getByRole('button', { name: 'Show visitors only their own entries' })).toBeHidden();

    // Remove a permission, then remove a field.
    await row.getByRole('checkbox', { name: 'create' }).uncheck();
    await expect(page.getByTestId('app-message')).toContainText("Visitors can no longer create in 'Party RSVPs'.");
    await row.getByRole('button', { name: 'Remove field going from Party RSVPs' }).click();
    await expect(row.getByRole('button', { name: 'Remove field going from Party RSVPs' })).toBeHidden();
    // Every one of those was a narrowing: still enabled.
    await expect(row.getByTestId('app-grant-state')).toHaveText('Enabled');

    // The server agrees with the panel.
    const view = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    const cfg = view.grants[0].config;
    expect(cfg.maxEntries).toBe(50);
    expect(cfg.listScope).toBe('own');
    expect(cfg.permissions).toEqual(['list']);
    expect(cfg.fields.map((f: any) => f.name)).toEqual(['name', 'email']);
    expect(cfg.fields.find((f: any) => f.name === 'email').private).toBe(true);

    // Widening goes through a confirmation and puts the grant back to pending.
    await row.getByRole('checkbox', { name: 'create' }).check();
    const confirm = page.getByRole('alertdialog');
    await expect(confirm).toContainText("Saving this takes 'Party RSVPs' offline for visitors until you approve it again.");
    await confirm.getByRole('button', { name: 'Take offline and save' }).click();
    await expect(row.getByTestId('app-grant-state')).toHaveText('Pending approval');
    await expect(page.getByTestId('app-message')).toContainText('Party RSVPs is offline for visitors until you approve it again.');

    // Disable a grant, and remove one, with the data-keeping words.
    await press(row.getByRole('button', { name: 'Approve Party RSVPs' }));
    await page.getByRole('dialog', { name: 'Approve RSVP' }).getByTestId('app-approve-confirm').click();
    await expect(row.getByTestId('app-grant-state')).toHaveText('Enabled');
    await press(row.getByRole('button', { name: 'Disable Party RSVPs' }));
    await expect(row.getByTestId('app-grant-state')).toHaveText('Disabled');
    await row.getByRole('button', { name: 'Remove Party RSVPs' }).click();
    await expect(page.getByRole('alertdialog')).toContainText('Entries visitors already saved stay as notes: nothing is deleted.');
    await page.getByRole('alertdialog').getByRole('button', { name: 'Remove grant' }).click();
    await expect(page.getByTestId('app-grant')).toHaveCount(0);
  });

  test('a save that races with another editor reloads the panel instead of overwriting', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await approveAll(appServer, app);
    // The first open runs the draft's check, and the panel reads the app again once that is
    // stored: a read landing after the other editor's save would leave nothing to conflict.
    await page.route('**/v1/note/app/check', (route) => route.abort());
    await openNote(page, app);
    const row = grantRow(page, 'Party RSVPs');
    await row.getByText('Narrow this grant').click();
    // Someone else narrows the same grant first.
    const view = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    const g = view.grants[0];
    const other = await appServer.request.put('/v1/note/app/grants', {
      data: { blockId: app.blockId, expectedVersions: { rsvps: g.version },
        grants: [{ name: g.name, kind: g.kind, label: g.label, config: { ...g.config, maxEntries: 400 } }] },
    });
    expect(other.ok(), await other.text()).toBe(true);
    await row.getByLabel('Most entries').fill('50');
    await row.getByRole('button', { name: 'Lower the limit of Party RSVPs' }).click();
    await expect(page.getByTestId('app-message')).toContainText('Someone changed this app a moment ago');
    await expect(row.getByTestId('app-grant-count')).toHaveText('0 of 400 used');
  });

  test('pause refuses visitors and resume restores exactly what was approved', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    const done = await approveAll(appServer, app);
    await openNote(page, app);
    const status = panel(page).getByTestId('app-status');
    await expect(status).toContainText('Shared publicly at');

    await press(panel(page).getByRole('button', { name: 'Pause all' }));
    await expect(status).toContainText('Paused: visitors can view the app but every data request is refused.');
    await expect(page.getByTestId('app-message')).toContainText('Paused.');
    const refused = await appServer.request.post(`${appServer.shareURL}/s/${done.shareToken}/app/${app.blockId}/call`, {
      data: { grant: 'rsvps', op: 'list', args: {} },
    });
    expect(refused.ok()).toBe(false);

    // Resuming asks for a light confirmation that says what visitors regain.
    await press(panel(page).getByRole('button', { name: 'Resume' }));
    const confirm = page.getByRole('alertdialog');
    await expect(confirm).toContainText('Resume the app? Visitors regain exactly what was approved before the pause');
    await confirm.getByRole('button', { name: 'Resume' }).click();
    await expect(status).toContainText('Shared publicly at');
    const back = await appServer.request.post(`${appServer.shareURL}/s/${done.shareToken}/app/${app.blockId}/call`, {
      data: { grant: 'rsvps', op: 'list', args: {} },
    });
    expect(back.ok(), await back.text()).toBe(true);
  });

  test('rotating replaces the link; stopping sharing sends every grant back to pending and deletes nothing', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    const done = await approveAll(appServer, app);
    await openNote(page, app);
    const link = panel(page).getByTestId('app-status').getByRole('link');
    // The panel's link is absolute when a public share URL is configured; the path is what counts.
    const pathOf = async () => new URL((await link.getAttribute('href'))!, 'http://x').pathname;
    const before = await pathOf();
    expect(before).toContain(done.shareToken);

    await press(panel(page).getByRole('button', { name: 'Rotate link' }));
    const confirm = page.getByRole('alertdialog');
    await expect(confirm).toContainText('The old link stops working at once; you stay the sharer, so no grant needs approval again.');
    await confirm.getByRole('button', { name: 'Rotate link' }).click();
    await expect(page.getByTestId('app-message')).toHaveText('The link was replaced. The old one no longer works.');
    const after = await pathOf();
    expect(after).not.toBe(before);
    expect((await appServer.request.get(`${appServer.shareURL}${before}`)).status()).toBe(404);
    expect((await appServer.request.get(`${appServer.shareURL}${after}`)).ok()).toBe(true);
    await expect(grantRow(page, 'Party RSVPs').getByTestId('app-grant-state')).toHaveText('Enabled');

    await press(panel(page).getByRole('button', { name: 'Stop sharing' }));
    await expect(confirm).toContainText('every grant goes back to pending: sharing again needs one approval');
    await expect(confirm).toContainText('nothing is deleted');
    await confirm.getByRole('button', { name: 'Stop sharing' }).click();
    await expect(panel(page).getByTestId('app-status')).toContainText('Not shared');
    await expect(grantRow(page, 'Party RSVPs').getByTestId('app-grant-state')).toHaveText('Pending approval');
    expect((await appServer.request.get(`${appServer.shareURL}${after}`)).status()).toBe(404);
    // The note, the app and its grant are all still there.
    const view = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    expect(view.grants).toHaveLength(1);
    expect(view.shared).toBe(false);
  });

  test('what the share leaves out is listed once', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await approveAll(appServer, app);
    await appServer.api.createBlock(app.noteId, 'todos', 'b', { items: [{ id: 't1', text: 'Buy balloons', completed: false }] });
    await openNote(page, app);
    const share = panel(page).getByTestId('app-share-exposure');
    await expect(share).toContainText('Visitors see the note name and the apps below, nothing else.');
    await expect(share).toContainText('Not shared while this note has an app');
    await expect(share).toContainText('block: todos');
  });

  test('a grant that stopped working opens the panel with a warning first', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await approveAll(appServer, app);
    await appServer.api.deleteGroup(app.groupId);
    await openNote(page, app);
    const banner = page.getByTestId('app-inert-banner');
    await expect(banner).toContainText("1 grant isn't working for visitors:");
    await expect(banner).toContainText('Party RSVPs: The target group no longer exists.');
    await expect(grantRow(page, 'Party RSVPs').getByTestId('app-grant-state')).toHaveText('Enabled, not working');
    // The warning comes before the previews and the panel.
    const order = await page.evaluate(() => {
      const els = [document.querySelector('[data-testid="app-inert-banner"]'), document.querySelector('[data-testid="app-exposure"]')] as Element[];
      return !!(els[0].compareDocumentPosition(els[1]) & Node.DOCUMENT_POSITION_FOLLOWING);
    });
    expect(order).toBe(true);
  });
});

test.describe('accessibility of the note page sections', () => {
  test('the panel, the preview and the Approve dialog have no axe violations', async ({ page, appServer }) => {
    // Tall enough that nothing the scan measures sits under the sticky header or off screen.
    await page.setViewportSize({ width: 1280, height: 3000 });
    const app = await proposedApp(appServer, { extraGrant: true });
    await openNote(page, app);
    await expect(page.getByTestId('app-draft-preview').frameLocator('iframe').getByLabel('Your name')).toBeAttached();
    await grantRow(page, 'Guest book').getByText('Narrow this grant').click();
    const scan = async (label: string) => {
      await page.evaluate(() => window.scrollTo(0, 0));
      const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).analyze();
      expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ') + ' [' + [...n.any, ...n.all].map((c) => c.message).join('; ') + ']').join(' | ')}`), label).toEqual([]);
    };
    await scan('pending panel');
    await press(grantRow(page, 'Party RSVPs').getByRole('button', { name: 'Approve Party RSVPs' }));
    const dialog = page.getByRole('dialog', { name: 'Approve RSVP' });
    await expect(dialog.getByTestId('app-check-line')).toContainText('no problems');
    const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).include('[data-testid="app-approve-dialog"]').analyze();
    expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ') + ' [' + [...n.any, ...n.all].map((c) => c.message).join('; ') + ']').join(' | ')}`), 'approve dialog').toEqual([]);
    await page.keyboard.press('Escape');
    await approveAll(appServer, app);
    await page.reload();
    await expect(panel(page)).toBeVisible();
    await expect(page.locator('iframe[title="Live preview of RSVP"]')).toBeVisible();
    await scan('live panel');
  });
});

test.describe('draft preview: a frame that leaves before the host attaches', () => {
  test('a draft that navigates itself while the host script is still loading is stopped, with a message', async ({ page, appServer }) => {
    // The preview frame starts loading as soon as the note page renders it. Hold the
    // host script back so the frame runs, and navigates away, before the host attaches.
    const app = await proposedApp(appServer, {
      html: `<p>leaving</p><script>if (!window.name) { window.name = 'left'; setTimeout(function () { location.reload(); }, 50); }</script>`,
    });
    let frameLoads = 0;
    page.on('framenavigated', (f) => { if (f !== page.mainFrame() && f.url().includes('/v1/note/app/frame')) frameLoads++; });
    let release!: () => void;
    const gate = new Promise<void>((resolve) => { release = resolve; });
    await page.route('**/public/noteAppHost.js*', async (route) => {
      await gate;
      await route.continue();
    });
    await page.goto(`/note?id=${app.noteId}`, { waitUntil: 'commit' });
    const draft = page.getByTestId('app-draft-preview');
    await expect(draft).toBeVisible();
    // Wait until the frame has had its chance to leave before the host exists: it
    // loaded twice, or it has no source yet (the host sets the source once it is attached,
    // so nothing can run before it).
    await expect.poll(async () => frameLoads >= 2 || (await draft.locator('iframe').getAttribute('src')) === null).toBe(true);
    release();
    await expect(draft.locator('.note-app-stopped')).toHaveText('This app tried to open another page and was stopped. Reload to start it again.');
    await expect(draft.locator('iframe')).toHaveCount(0);
    await expect(draft.getByRole('button', { name: 'Reload app' })).toBeVisible();
  });
});

test.describe('draft preview: what the host leaves on the page', () => {
  test('a refusal toast open in the draft does not leave scroll padding behind when the draft runs again', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await openNote(page, app);
    const draft = page.getByTestId('app-draft-preview');
    await expect(draft.frameLocator('iframe').getByLabel('Your name')).toBeAttached();
    const frame = page.frames().find((f) => f.url().includes('mode=draft'))!;
    await frame.evaluate(() => (window as any).mah.list('nope').catch(() => undefined));
    await expect(draft.locator('[data-app-toast]')).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.style.scrollPaddingBottom)).not.toBe('');

    await draft.getByTestId('app-run-draft').click();
    await expect.poll(() => page.evaluate(() => document.documentElement.style.scrollPaddingBottom)).toBe('');
  });
});

test.describe('Approve dialog: the first publish shows the code', () => {
  test('the approveUrl deep link on a never-published app lists the draft as added lines and marks a hidden character', async ({ page, appServer }) => {
    const app = await proposedApp(appServer, { html: '<h2>Hello</h2>\n<p>admin‮</p>' });
    const before = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    expect(before.publishedContentHash).toBe('');
    await page.goto(before.approveUrl);
    const dialog = page.getByRole('dialog', { name: 'Approve RSVP' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByTestId('app-approve-code-warning')).toHaveText('You are approving this code. It sees everything visitors type into it.');
    await expect(dialog.getByTestId('app-approve-step')).toHaveText('Step 1 of 2: what changes in the code');
    await expect(dialog.getByTestId('app-diff-summary')).toHaveText('2 lines added, 0 lines removed.');
    await expect(dialog.locator('[data-diff-type="add"]')).toHaveCount(2);
    await expect(dialog.locator('[data-diff-type="add"]').nth(1).locator('[data-invisible="true"]')).toHaveText('⟨U+202E⟩');
    // The button that approves is not on this step.
    await expect(dialog.getByTestId('app-approve-confirm')).toBeHidden();
  });
});

test.describe('Approve dialog: while the approval is in flight', () => {
  test('Cancel is disabled and Escape is ignored until the approval answers, then the result shows', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await openNote(page, app);
    let release!: () => void;
    const gate = new Promise<void>((r) => { release = r; });
    await page.route('**/v1/note/app/grant/enable', async (route) => {
      await gate;
      await route.continue();
    });
    await panel(page).getByRole('button', { name: 'Approve Party RSVPs' }).click();
    const dialog = page.getByRole('dialog', { name: 'Approve RSVP' });
    await expect(dialog).toBeVisible();
    await dialog.getByTestId('app-approve-continue').click();
    await dialog.getByTestId('app-approve-confirm').click();

    await expect(dialog.getByTestId('app-approve-cancel')).toBeDisabled();
    await page.keyboard.press('Escape');
    await expect(dialog).toBeVisible();
    await dialog.getByTestId('app-approve-cancel').click({ force: true });
    await expect(dialog).toBeVisible();

    release();
    await expect(dialog).toBeHidden();
    await expect(page.getByTestId('app-message')).toHaveText('Approved. Visitors run the version published just now.');
    await expect(grantRow(page, 'Party RSVPs').getByTestId('app-grant-state')).toHaveText('Enabled');
  });
});

test.describe('Approve dialog: the approve link and late changes', () => {
  test('the approve link is taken out of the address bar once the dialog opens, so a reload does not reopen it', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    const view = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    await page.goto(view.approveUrl);
    const dialog = page.getByRole('dialog', { name: 'Approve RSVP' });
    await expect(dialog).toBeVisible();
    await expect.poll(() => new URL(page.url()).searchParams.has('appApprove')).toBe(false);
    expect(new URL(page.url()).searchParams.get('id')).toBe(String(app.noteId));
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();

    await page.reload();
    await expect(panel(page)).toBeVisible();
    await expect(page.getByTestId('app-grant')).toHaveCount(1);
    await expect(dialog).toBeHidden();
  });

  test('a grant added while the dialog is open is marked and cannot be ticked, and Approve all leaves it out', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await openNote(page, app);
    await panel(page).getByRole('button', { name: 'Approve Party RSVPs' }).click();
    const dialog = page.getByRole('dialog', { name: 'Approve RSVP' });
    await expect(dialog).toBeVisible();
    await dialog.getByTestId('app-approve-continue').click();

    // Someone adds a grant behind the dialog, and the panel hears about it.
    const view = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    const first = view.grants[0];
    const put = await appServer.request.put('/v1/note/app/grants', {
      data: {
        blockId: app.blockId, expectedVersions: { rsvps: first.version },
        grants: [
          { name: first.name, kind: first.kind, label: first.label, config: first.config },
          { name: 'guests', kind: 'collection', label: 'Guest book', config: rsvpConfig(app.groupId, { listScope: 'own' }) },
        ],
      },
    });
    expect(put.ok(), await put.text()).toBe(true);
    await page.evaluate(() => window.dispatchEvent(new CustomEvent('note-share-changed', { detail: { token: '', from: 'sidebar' } })));

    const added = dialog.getByRole('checkbox', { name: 'Guest book' });
    await expect(added).toBeVisible();
    await expect(added).toBeDisabled();
    await expect(added).not.toBeChecked();
    await expect(dialog.locator('[data-testid="app-grant-added-behind"]:visible')).toContainText('Added since you opened this dialog');
    await expect(dialog.getByRole('checkbox', { name: 'Party RSVPs' })).toBeEnabled();

    await dialog.getByRole('button', { name: 'Approve all' }).click();
    await expect(dialog.getByRole('checkbox', { name: 'Party RSVPs' })).toBeChecked();
    await expect(added).not.toBeChecked();
    await dialog.getByTestId('app-approve-confirm').click();
    await expect(dialog).toBeHidden();
    await expect(grantRow(page, 'Party RSVPs').getByTestId('app-grant-state')).toHaveText('Enabled');
    await expect(grantRow(page, 'Guest book').getByTestId('app-grant-state')).toHaveText('Pending approval');
  });
});

test.describe('Exposure panel: focus after an action swaps its control', () => {
  test('pause and resume, share and stop sharing hand focus to the counterpart', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await approveAll(appServer, app, false);
    await openNote(page, app);
    const confirm = page.getByRole('alertdialog');

    await panel(page).getByRole('button', { name: 'Share', exact: true }).click();
    await expect(panel(page).getByRole('button', { name: 'Stop sharing' })).toBeFocused();

    await panel(page).getByRole('button', { name: 'Pause all' }).click();
    await expect(panel(page).getByRole('button', { name: 'Resume' })).toBeFocused();

    await panel(page).getByRole('button', { name: 'Resume' }).click();
    await confirm.getByRole('button', { name: 'Resume' }).click();
    await expect(panel(page).getByRole('button', { name: 'Pause all' })).toBeFocused();

    await panel(page).getByRole('button', { name: 'Stop sharing' }).click();
    await confirm.getByRole('button', { name: 'Stop sharing' }).click();
    await expect(panel(page).getByRole('button', { name: 'Share', exact: true })).toBeFocused();
  });

  test('disabling a grant focuses its Enable button, and removing one lands on the Exposure heading button', async ({ page, appServer }) => {
    const app = await proposedApp(appServer, { extraGrant: true });
    await approveAll(appServer, app, false);
    await openNote(page, app);
    const row = grantRow(page, 'Party RSVPs');

    await row.getByRole('button', { name: 'Disable Party RSVPs' }).click();
    await expect(row.getByTestId('app-grant-state')).toHaveText('Disabled');
    await expect(row.getByRole('button', { name: 'Enable Party RSVPs' })).toBeFocused();

    await row.getByRole('button', { name: 'Remove Party RSVPs' }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Remove grant' }).click();
    await expect(page.getByTestId('app-grant')).toHaveCount(1);
    await expect(panel(page).getByRole('button', { name: 'Exposure' })).toBeFocused();
  });
});

test.describe('Exposure panel: focus stays put through a narrowing save', () => {
  test('Lower, Make private, Remove field and Rotate link keep or hand on focus instead of dropping it to the body', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await approveAll(appServer, app, true);
    await openNote(page, app);
    const row = grantRow(page, 'Party RSVPs');
    await row.getByText('Narrow this grant').click();

    await row.getByLabel('Most entries').fill('50');
    const lower = row.getByRole('button', { name: 'Lower the limit of Party RSVPs' });
    await press(lower);
    await expect(row.getByTestId('app-grant-count')).toHaveText('0 of 50 used');
    await expect(lower).toBeFocused();

    const going = row.getByRole('checkbox', { name: /Write-only: going/ });
    await going.focus();
    await going.press('Space');
    await expect(row.getByRole('checkbox', { name: /Write-only: going/ })).toBeChecked();
    await expect(page.getByTestId('app-message')).toContainText("'going' is now write-only");
    await expect(going).toBeFocused();

    // Removing a field hands focus to the next field's Remove button, else the previous one's.
    await press(row.getByRole('button', { name: 'Remove field email from Party RSVPs' }));
    await expect(row.getByRole('button', { name: 'Remove field email from Party RSVPs' })).toHaveCount(0);
    await expect(row.getByRole('button', { name: 'Remove field going from Party RSVPs' })).toBeFocused();
    await press(row.getByRole('button', { name: 'Remove field going from Party RSVPs' }));
    await expect(row.getByRole('button', { name: 'Remove field going from Party RSVPs' })).toHaveCount(0);
    await expect(row.getByRole('button', { name: 'Remove field name from Party RSVPs' })).toBeFocused();

    // Rotating the link keeps the Rotate button, and focus returns to it.
    const rotate = panel(page).getByRole('button', { name: 'Rotate link' });
    await press(rotate);
    await page.getByRole('alertdialog').getByRole('button', { name: 'Rotate link' }).click();
    await expect(page.getByTestId('app-message')).toContainText('The link was replaced.');
    await expect(rotate).toBeFocused();
  });
});

test.describe('draft preview: where focus goes', () => {
  test('Run draft leaves focus on the new Run draft button, and Interact with draft moves it into the frame', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await openNote(page, app);
    const draft = page.getByTestId('app-draft-preview');
    await expect(draft.frameLocator('iframe').getByLabel('Your name')).toBeAttached();

    // Run draft remounts the whole section, taking the pressed button with it.
    await press(draft.getByTestId('app-run-draft'));
    await expect(draft.getByTestId('app-run-draft')).toBeFocused();

    // Interact with draft hides its own button; the frame it enables takes focus.
    await press(draft.getByRole('button', { name: 'Interact with draft' }));
    await expect(draft.locator('iframe')).toHaveJSProperty('inert', false);
    await expect(draft.locator('iframe')).toBeFocused();
  });
});

/** A second app block on the app's note, with its grant proposed and then approved without sharing. */
async function addSecondApp(server: NoteAppServer, app: OwnerApp, title: string): Promise<OwnerApp> {
  const group = await createEntriesGroup(server, 'Second party');
  const block = await server.api.createBlock(app.noteId, 'app', 'b', { title, html: RSVP_HTML });
  const res = await server.request.put('/v1/note/app/grants', {
    data: { blockId: block.id, grants: [{ name: 'rsvps', kind: 'collection', label: 'Second RSVPs', config: rsvpConfig(group.ID) }], expectedVersions: {} },
  });
  expect(res.ok(), await res.text()).toBe(true);
  return { noteId: app.noteId, blockId: block.id, groupId: group.ID };
}

test.describe('two apps on one note', () => {
  test('sharing in one panel updates the other panel', async ({ page, appServer }) => {
    const first = await proposedApp(appServer);
    const second = await addSecondApp(appServer, first, 'Second app');
    await approveAll(appServer, first, false);
    await approveAll(appServer, second, false);
    await page.goto(`/note?id=${first.noteId}`);
    const panels = page.getByTestId('app-exposure');
    await expect(panels).toHaveCount(2);
    await expect(panels.nth(1).getByRole('button', { name: 'Share', exact: true })).toBeVisible();
    await appFramesDrawn(page);

    await panels.nth(0).getByRole('button', { name: 'Share', exact: true }).click();
    await expect(panels.nth(0).getByRole('button', { name: 'Stop sharing' })).toBeVisible();
    await expect(panels.nth(1).getByRole('button', { name: 'Stop sharing' })).toBeVisible();
    await expect(panels.nth(1).getByTestId('app-status')).not.toContainText('Not shared');
  });

  test('a panel announcing a share reloads every other panel and not itself', async ({ page, appServer }) => {
    const first = await proposedApp(appServer);
    const second = await addSecondApp(appServer, first, 'Second app');
    await approveAll(appServer, first, false);
    await approveAll(appServer, second, false);
    await page.goto(`/note?id=${first.noteId}`);
    const panels = page.getByTestId('app-exposure');
    await expect(panels).toHaveCount(2);
    await expect(panels.nth(0).getByRole('button', { name: 'Share', exact: true })).toBeVisible();
    await expect(panels.nth(1).getByRole('button', { name: 'Share', exact: true })).toBeVisible();

    // The note is shared behind both panels, and the first announces it.
    const shared = await appServer.request.post(`/v1/note/share?noteId=${first.noteId}`);
    expect(shared.ok(), await shared.text()).toBe(true);
    let reloads = 0;
    await page.route('**/v1/note/app?blockId=*', async (route) => { reloads++; await route.continue(); });
    await page.evaluate((blockId) => window.dispatchEvent(new CustomEvent('note-share-changed', { detail: { token: 't', from: 'panel', blockId } })), first.blockId);
    await expect(panels.nth(1).getByRole('button', { name: 'Stop sharing' })).toBeVisible();
    // Only the other panel read the app again.
    expect(reloads).toBe(1);
  });

  test('every landmark of two apps with the same title has its own name, and axe agrees', async ({ page, appServer }) => {
    const first = await proposedApp(appServer);
    const second = await addSecondApp(appServer, first, 'RSVP');
    await approveAll(appServer, first, false);
    await approveAll(appServer, second, false);
    await page.goto(`/note?id=${first.noteId}`);
    await expect(page.getByTestId('app-exposure')).toHaveCount(2);
    // Show both drafts, and open the editors, so every landmark of both apps is on the page.
    await appFramesDrawn(page);
    await page.getByRole('button', { name: 'Show draft preview' }).first().click();
    await appFramesDrawn(page);
    await page.getByRole('button', { name: 'Show draft preview' }).first().click();
    await appFramesDrawn(page);
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    for (const app of await page.locator('.block-card[data-block-type="app"]').all()) await editBlock(page, app);
    await expect(page.getByTestId('app-editors')).toHaveCount(2);
    await expect(page.locator('iframe[title="Live preview of RSVP"]')).toHaveCount(1);
    await expect(page.locator('iframe[title="Live preview of RSVP (2)"]')).toHaveCount(1);

    const regions = await page.getByTestId('note-app-block').first().page().evaluate(() =>
      Array.from(document.querySelectorAll('[data-testid="note-app-block"] section[aria-label], [data-testid="note-app-block"] [role="region"][aria-label]'))
        .filter((e) => (e as HTMLElement).getClientRects().length > 0)
        .map((e) => e.getAttribute('aria-label')));
    expect(new Set(regions).size, regions.join(' | ')).toBe(regions.length);
    for (const base of ['Live preview', 'Draft preview', 'Exposure', 'App code', 'Grants (JSON)']) {
      expect(regions.filter((r) => r!.startsWith(base)).length, base + ': ' + regions.join(' | ')).toBe(2);
    }

    const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).withRules(['landmark-unique']).analyze();
    expect(results.violations.map((v) => v.id + ': ' + v.nodes.map((n) => n.html.slice(0, 140)).join(' | '))).toEqual([]);
    expect(results.passes.some((r) => r.id === 'landmark-unique'), 'landmark-unique must have been evaluated').toBe(true);
  });
});

test.describe('approve dialog: when it also shares', () => {
  test('the button and a sentence say the note becomes public while Also share is ticked', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    const view = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    await page.goto(view.approveUrl);
    const dialog = page.getByRole('dialog', { name: 'Approve RSVP' });
    await expect(dialog).toBeVisible();
    await press(dialog.getByTestId('app-approve-continue'));
    const confirm = dialog.getByTestId('app-approve-confirm');
    const note = dialog.getByTestId('app-approve-share-note');
    const tick = dialog.getByRole('checkbox', { name: /Also share this note publicly/ });

    await expect(tick).toBeChecked();
    await expect(confirm).toHaveText('Approve and share');
    await expect(note).toBeVisible();
    await expect(note).toContainText('becomes public');

    await dialog.getByRole('button', { name: 'Clear' }).click();
    await expect(confirm).toHaveText('Publish code only and share');

    await tick.uncheck();
    await expect(confirm).toHaveText('Publish code only');
    await expect(note).toBeHidden();
    await dialog.getByRole('button', { name: 'Approve all' }).click();
    await expect(confirm).toHaveText('Approve');
  });
});

test.describe('grants panel: a failed save leaves no false state', () => {
  test('the Write-only box unticks again when the save fails', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await approveAll(appServer, app, false);
    await openNote(page, app);
    const row = grantRow(page, 'Party RSVPs');
    await row.getByText('Narrow this grant').click();
    const box = row.getByRole('checkbox', { name: 'Write-only: going (never shown to visitors)' });
    await page.route('**/v1/note/app/grants', async (route) => {
      if (route.request().method() === 'PUT') await route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"internal error"}' });
      else await route.continue();
    });
    // click, not check: the failed save can untick the box before check reads it back.
    await box.click();
    await expect(page.getByTestId('app-message')).toContainText('internal error');
    await expect(box).not.toBeChecked();
    await expect(box).toBeEnabled();
  });
});

test.describe('draft preview: a check that was not stored is reported again', () => {
  test('a failed report does not stop the next identical one from being sent', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    const statuses: number[] = [];
    await page.route('**/v1/note/app/check', async (route) => {
      if (statuses.length === 0) {
        statuses.push(500);
        await route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"internal error"}' });
        return;
      }
      statuses.push(200);
      await route.continue();
    });
    await openNote(page, app);
    const draft = page.getByTestId('app-draft-preview');
    await expect(draft.frameLocator('iframe').getByLabel('Your name')).toBeAttached();
    await expect.poll(() => statuses.length).toBe(1);

    await press(draft.getByTestId('app-run-draft'));
    await expect.poll(() => statuses.length).toBe(2);
    await expect.poll(async () => (await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json()).check).not.toBeNull();
  });
});

test.describe('Exposure panel: visitor health', () => {
  test('shows the counters a visitor report adds up to, in words', async ({ page, appServer }) => {
    const app = await proposedApp(appServer);
    await approveAll(appServer, app, true);
    const view = await (await appServer.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    const healthUrl = `${appServer.shareURL}${view.shareUrl}/app/${app.blockId}/health`;
    for (const data of [
      { scriptErrors: [{ class: 'TypeError', line: 5, col: 1 }] },
      { scriptErrors: [{ class: 'TypeError', line: 12, col: 4 }], a11y: [{ rule: 'label', count: 1 }], refused: { forbidden: 4 } },
    ]) {
      const res = await appServer.request.post(healthUrl, { data });
      expect(res.status(), await res.text()).toBe(204);
    }
    await openNote(page, app);
    await expect(panel(page)).toContainText(
      "Last 24 h (reported by visitors' browsers, not verified): 2 script errors (TypeError at line 12), 4 refused calls, 1 accessibility problem.",
    );
    await expect(panel(page)).not.toContainText('[object Object]');
  });
});
