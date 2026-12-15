/**
 * Approving a note app with sign-in on (docs/plans/2026-12-14-note-apps.md,
 * "Verification per criterion"): who may approve, what a bearer token can and
 * cannot do, and what rotating or taking over a share does to approvals.
 */
import * as fs from 'fs';
import * as path from 'path';
import { request as pwRequest, type APIRequestContext, type Page } from '@playwright/test';
import { test, expect, loginAs, type RoleCreds } from '../../fixtures/auth.fixture';
import { StdioClient, assertBinaryIsFresh } from '../../helpers/mcp-bridge-client';

test.describe.configure({ mode: 'serial' });

const ROOT = path.resolve(__dirname, '../../..');
const BINARY = process.env.CLI_PATH || path.join(ROOT, 'mr');
const EXAMPLES = path.join(ROOT, 'server/mcpserver/appexamples');
const example = (name: string) => fs.readFileSync(path.join(EXAMPLES, name), 'utf-8');

test.beforeAll(() => {
  if (!process.env.CLI_PATH) assertBinaryIsFresh(BINARY, path.join(ROOT, 'cmd/mr'));
});

const RSVP = `<form id="f"><label for="n">Your name</label><input id="n" name="name"><button type="submit">Send</button></form>
<div id="status" role="status"></div><script>
document.getElementById('f').addEventListener('submit', function (e) { e.preventDefault();
  mah.create('rsvps', { name: document.getElementById('n').value }, { quiet: true }).then(function () { document.getElementById('status').textContent = 'saved'; }); });
</script>`;

const rsvpGrants = (groupId: number) => [{
  name: 'rsvps', kind: 'collection', label: 'Party RSVPs',
  config: {
    groupId, titleField: 'name', permissions: ['list', 'create'], listScope: 'own', editScope: 'own', maxEntries: 100,
    fields: [{ name: 'name', type: 'string', required: true, maxLength: 80 }],
  },
}];

async function csrfOf(page: Page): Promise<string> {
  return (await (await page.request.get('/v1/auth/me')).json()).csrfToken as string;
}

/** A note holding an RSVP app with proposed grants, created as the logged-in page's account. */
async function proposeApp(page: Page, groupId: number, ownerId?: number) {
  const csrf = await csrfOf(page);
  const res = await page.request.post('/v1/note/app', {
    headers: { 'X-CSRF-Token': csrf },
    data: { name: `Approve ${Date.now()}-${Math.random().toString(36).slice(2, 6)}`, ownerId, title: 'RSVP', html: RSVP, grants: rsvpGrants(groupId) },
  });
  expect(res.ok(), await res.text()).toBe(true);
  return (await res.json()) as { noteId: number; blockId: number; contentHash: string; grants: Array<{ id: number; version: number }> };
}

async function newGroup(page: Page, name: string): Promise<number> {
  const csrf = await csrfOf(page);
  const cats = await (await page.request.get('/v1/categories')).json();
  const res = await page.request.post('/v1/group', { headers: { 'X-CSRF-Token': csrf }, form: { name, categoryId: String(cats[0].ID) } });
  expect(res.ok(), await res.text()).toBe(true);
  return (await res.json()).ID;
}

async function tokenFor(page: Page): Promise<string> {
  const csrf = await csrfOf(page);
  const res = await page.request.post('/v1/account/tokens', { headers: { 'X-CSRF-Token': csrf }, data: { name: `e2e ${Date.now()}` } });
  expect(res.ok(), await res.text()).toBe(true);
  return (await res.json()).token as string;
}

const visitor = async (shareURL: string, token: string, blockId: number, op: string, args: unknown, grant = 'rsvps') => {
  const ctx = await pwRequest.newContext();
  try {
    const res = await ctx.post(`${shareURL}/s/${token}/app/${blockId}/call`, { data: { grant, op, args } });
    const body = await res.text();
    return { ok: () => res.ok(), status: () => res.status(), text: async () => body };
  } finally {
    await ctx.dispose();
  }
};

const dialogApprove = async (page: Page, noteId: number, blockId: number) => {
  await page.goto(`/note?id=${noteId}&appApprove=${blockId}`);
  const dialog = page.getByRole('dialog', { name: /Approve/ });
  await expect(dialog).toBeVisible();
  // Never-published code opens on its listing as added lines, before the grants.
  const next = dialog.getByTestId('app-approve-continue');
  if (await next.isVisible()) await next.click();
  await expect(dialog.getByTestId('app-check-line')).toContainText(/no problems|Checked/);
  return dialog;
};

async function adminCreateUser(page: Page, creds: RoleCreds) {
  const csrf = await csrfOf(page);
  const res = await page.request.post('/v1/users', { headers: { 'X-CSRF-Token': csrf }, data: creds });
  expect(res.ok(), await res.text()).toBe(true);
}

test('a signed-in owner approves in the browser, and a visitor can then submit', async ({ page, authSeed, authServer }) => {
  const shareURL = `http://127.0.0.1:${authServer.sharePort}`;
  await loginAs(page, authSeed.editor);
  const groupId = await newGroup(page, `Approve entries ${Date.now()}`);
  const app = await proposeApp(page, groupId);

  // CSRF is in effect: the same call without the header is refused.
  const noCsrf = await page.request.post('/v1/note/app/grant/enable', {
    data: { blockId: app.blockId, contentHash: app.contentHash, grants: app.grants.map((g) => ({ id: g.id, version: g.version })), share: true },
  });
  expect(noCsrf.status()).toBe(403);

  const dialog = await dialogApprove(page, app.noteId, app.blockId);
  await dialog.getByRole('checkbox', { name: /Also share this note publicly/ }).check();
  await dialog.getByTestId('app-approve-confirm').click();
  await expect(dialog).toBeHidden();
  const link = await page.getByTestId('app-exposure').getByTestId('app-status').getByRole('link').getAttribute('href');
  const token = new URL(link!, 'http://x').pathname.split('/').pop()!;
  const sent = await visitor(shareURL, token, app.blockId, 'create', { fields: { name: 'Browser Bea' } });
  expect(sent.ok(), await sent.text()).toBe(true);
});

test('a bearer token cannot enable grants, and is told where to approve', async ({ page, authSeed }) => {
  await loginAs(page, authSeed.editor);
  const groupId = await newGroup(page, `Bearer entries ${Date.now()}`);
  const app = await proposeApp(page, groupId);
  const token = await tokenFor(page);
  const ctx: APIRequestContext = await pwRequest.newContext({ baseURL: page.url().split('/').slice(0, 3).join('/'), extraHTTPHeaders: { Authorization: `Bearer ${token}` } });
  try {
    const res = await ctx.post('/v1/note/app/grant/enable', {
      data: { blockId: app.blockId, contentHash: app.contentHash, grants: app.grants.map((g) => ({ id: g.id, version: g.version })), share: true },
    });
    expect(res.status()).toBe(403);
    const body = await res.json();
    expect(JSON.stringify(body)).toContain(`/note?id=${app.noteId}&appApprove=${app.blockId}`);
    // Nothing changed: the grants are still pending.
    const view = await (await ctx.get(`/v1/note/app?blockId=${app.blockId}`)).json();
    expect(view.grants.map((g: any) => g.state)).toEqual(['pending']);
  } finally {
    await ctx.dispose();
  }
});

test('an admin who rotates an editor-approved app link leaves the grants asking to be approved again', async ({ browser, page, authSeed, authServer }) => {
  const shareURL = `http://127.0.0.1:${authServer.sharePort}`;
  await loginAs(page, authSeed.editor);
  const groupId = await newGroup(page, `Rotate entries ${Date.now()}`);
  const app = await proposeApp(page, groupId);
  const dialog = await dialogApprove(page, app.noteId, app.blockId);
  await dialog.getByRole('checkbox', { name: /Also share this note publicly/ }).check();
  await dialog.getByTestId('app-approve-confirm').click();
  await expect(dialog).toBeHidden();

  const adminPage = await (await browser.newContext({ baseURL: `http://127.0.0.1:${authServer.port}` })).newPage();
  await loginAs(adminPage, authSeed.admin);
  await adminPage.goto(`/note?id=${app.noteId}`);
  const panel = adminPage.getByTestId('app-exposure');
  await panel.getByRole('button', { name: 'Rotate link' }).click();
  const confirm = adminPage.getByRole('alertdialog');
  await confirm.getByRole('button', { name: 'Rotate link' }).click();
  await expect(adminPage.getByTestId('app-message')).toContainText('The link was replaced');
  const row = panel.getByTestId('app-grant').first();
  // A sharer change moves every enabled grant the new sharer did not approve to pending.
  await expect(row.getByTestId('app-grant-state')).toHaveText('Pending approval');
  await expect(row).toContainText('Proposed, not yet approved.');
  const link = await panel.getByTestId('app-status').getByRole('link').getAttribute('href');
  const token = new URL(link!, 'http://x').pathname.split('/').pop()!;
  const refused = await visitor(shareURL, token, app.blockId, 'create', { fields: { name: 'Too soon' } });
  expect(refused.status()).toBe(403);
  await adminPage.context().close();
});

test('takeover: editor B approves what editor A shared, the link keeps working, and the panel names B', async ({ browser, page, authSeed, authServer }) => {
  const shareURL = `http://127.0.0.1:${authServer.sharePort}`;
  const b: RoleCreds = { username: `editorb_${Date.now()}`, password: 'password1', role: 'editor' };
  await loginAs(page, authSeed.admin);
  await adminCreateUser(page, b);

  // A shares and approves.
  const aCtx = await browser.newContext({ baseURL: `http://127.0.0.1:${authServer.port}` });
  const aPage = await aCtx.newPage();
  await loginAs(aPage, authSeed.editor);
  const groupId = await newGroup(aPage, `Takeover entries ${Date.now()}`);
  const app = await proposeApp(aPage, groupId);
  const aDialog = await dialogApprove(aPage, app.noteId, app.blockId);
  await aDialog.getByRole('checkbox', { name: /Also share this note publicly/ }).check();
  await aDialog.getByTestId('app-approve-confirm').click();
  await expect(aDialog).toBeHidden();
  const link = await aPage.getByTestId('app-exposure').getByTestId('app-status').getByRole('link').getAttribute('href');
  const token = new URL(link!, 'http://x').pathname.split('/').pop()!;
  expect((await visitor(shareURL, token, app.blockId, 'create', { fields: { name: 'Before takeover' } })).ok()).toBe(true);
  await aCtx.close();

  // B opens the same note.
  const bCtx = await browser.newContext({ baseURL: `http://127.0.0.1:${authServer.port}` });
  const bPage = await bCtx.newPage();
  await loginAs(bPage, b);
  await bPage.goto(`/note?id=${app.noteId}&appApprove=${app.blockId}`);
  const dialog = bPage.getByRole('dialog', { name: /Approve/ });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByTestId('app-takeover')).toContainText(`Visitors will act as you (currently ${authSeed.editor.username})`);
  // A's grant is enabled, so it is not pre-selected: B picks it to take it over.
  await dialog.getByRole('checkbox', { name: 'Party RSVPs' }).check();
  await dialog.getByTestId('app-approve-confirm').click();
  await expect(dialog).toBeHidden();

  // The link keeps working, and the panel says B shares and approved it.
  const after = await visitor(shareURL, token, app.blockId, 'create', { fields: { name: 'After takeover' } });
  expect(after.ok(), await after.text()).toBe(true);
  const view = await (await bPage.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
  // B is now the sharer: approving again would take nothing over, and the grant is B's.
  expect(view.approvingTakesOverShare).toBe(false);
  expect(view.grants[0].approvedByName).toBe(b.username);
  expect(view.grants[0].problem ?? '').toBe('');
  // Anyone else sees B named as the account visitors act as.
  const adminView = await (await page.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
  expect(adminView.sharerName).toBe(b.username);
  expect(adminView.approvingTakesOverShare).toBe(true);
  const row = bPage.getByTestId('app-exposure').getByTestId('app-grant').first();
  await expect(row.getByTestId('app-grant-state')).toHaveText('Enabled');
  await bCtx.close();
});

test.describe('an agent over a bearer token', () => {
  test('accept: it builds the RSVP app, approves with share, and a visitor submits', async ({ page, authSeed, authServer }) => {
    test.setTimeout(120_000);
    const shareURL = `http://127.0.0.1:${authServer.sharePort}`;
    await loginAs(page, authSeed.editor);
    const token = await tokenFor(page);
    const client = new StdioClient(BINARY, `http://127.0.0.1:${authServer.port}`, 'accept', { MR_TOKEN: token });
    try {
      await client.initialize();
      const title = `Agent RSVP ${Date.now()}`;
      const app = await client.json('create_app', { title, name: title, html: example('rsvp.html'), grants: JSON.parse(example('rsvp.grants.json')) });
      const approved = await client.json('approve_app_grants', {
        blockId: app.blockId, contentHash: app.contentHash, grants: app.grants.map((g: any) => ({ id: g.id, version: g.version })), share: true,
      });
      expect(client.elicitations).toHaveLength(1);
      expect(approved.shareUrl).toContain(`${shareURL}/s/`);
      const t = approved.shareUrl.split('/s/')[1];
      const sent = await visitor(shareURL, t, app.blockId, 'create', { fields: { name: 'Agent Ada', going: 'yes' } });
      expect(sent.ok(), await sent.text()).toBe(true);
    } finally {
      client.close();
    }
  });

  test('decline: every grant stays pending and nothing is shared', async ({ page, authSeed, authServer }) => {
    test.setTimeout(120_000);
    await loginAs(page, authSeed.editor);
    const token = await tokenFor(page);
    const client = new StdioClient(BINARY, `http://127.0.0.1:${authServer.port}`, 'decline', { MR_TOKEN: token });
    try {
      await client.initialize();
      const title = `Declined RSVP ${Date.now()}`;
      const app = await client.json('create_app', { title, name: title, html: example('rsvp.html'), grants: JSON.parse(example('rsvp.grants.json')) });
      const res = await client.call('approve_app_grants', {
        blockId: app.blockId, contentHash: app.contentHash, grants: app.grants.map((g: any) => ({ id: g.id, version: g.version })), share: true,
      });
      expect(res.text).not.toContain('shareUrl');
      expect(res.text).toContain('nothing was changed');
      expect(client.elicitations).toHaveLength(1);
      const view = await (await page.request.get(`/v1/note/app?blockId=${app.blockId}`)).json();
      expect(view.grants.map((g: any) => g.state)).toEqual(['pending']);
      expect(view.shared).toBe(false);
    } finally {
      client.close();
    }
  });

  test('a scoped editor builds the dashboard with scopeGroupId, and a visitor sees the rows', async ({ page, authSeed, authServer }) => {
    test.setTimeout(120_000);
    const shareURL = `http://127.0.0.1:${authServer.sharePort}`;
    const stamp = Date.now();
    // Notes inside the scoped account's group, tagged todo, made by the admin.
    const adminCtx = await pwRequest.newContext({ baseURL: `http://127.0.0.1:${authServer.port}` });
    await adminCtx.post('/v1/auth/login', { data: { username: authSeed.admin.username, password: authSeed.admin.password } });
    const csrf = (await (await adminCtx.get('/v1/auth/me')).json()).csrfToken as string;
    const tag = await (await adminCtx.post('/v1/tag', { headers: { 'X-CSRF-Token': csrf }, form: { name: 'todo' } })).json();
    const tagId = tag.ID ?? (await (await adminCtx.get('/v1/tags?name=todo')).json())[0].ID;
    for (const [name, priority] of [['Write the guide', 'high'], ['Ship it', 'low']]) {
      const made = await adminCtx.post('/v1/note', {
        headers: { 'X-CSRF-Token': csrf },
        form: { Name: `${name} ${stamp}`, ownerId: String(authSeed.scopeGroupId), tags: String(tagId), Meta: JSON.stringify({ priority }) },
      });
      expect(made.ok(), await made.text()).toBe(true);
    }
    await adminCtx.dispose();

    await loginAs(page, authSeed.user);
    const token = await tokenFor(page);
    const client = new StdioClient(BINARY, `http://127.0.0.1:${authServer.port}`, 'accept', { MR_TOKEN: token });
    try {
      await client.initialize();
      const grants = example('dashboard.grants.json').replace('"scopeGroupId": 42', `"scopeGroupId": ${authSeed.scopeGroupId}`);
      const title = `Scoped dashboard ${stamp}`;
      const app = await client.json('create_app', { title, name: title, ownerId: authSeed.scopeGroupId, html: example('dashboard.html'), grants: JSON.parse(grants) });
      const approved = await client.json('approve_app_grants', {
        blockId: app.blockId, contentHash: app.contentHash, grants: app.grants.map((g: any) => ({ id: g.id, version: g.version })), share: true,
      });
      const t = approved.shareUrl.split('/s/')[1];
      const rows = await visitor(shareURL, t, app.blockId, 'query', { params: { q: '' } }, 'open_tasks');
      expect(rows.ok(), await rows.text()).toBe(true);
      const text = await rows.text();
      expect(text).toContain(`Write the guide ${stamp}`);
      expect(text).toContain(`Ship it ${stamp}`);
    } finally {
      client.close();
    }
  });
});
