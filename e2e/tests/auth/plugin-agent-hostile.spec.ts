import { test, expect, loginAs } from '../../fixtures/auth.fixture';
import { FakeAI, dialog, offerToPlugins, photo, pressSend, review, sendButton } from '../../fixtures/agent.fixture';
import type { Page } from '@playwright/test';

// A plugin's page runs with the person's session. This one tries to have its request sent
// without them, and to make the window look like something else
// (docs/plans/2026-12-30-plugin-agent.md, "What a page can and cannot do").

const PLUGINS = ['test-agent-hostile', 'contacts'];
let ai: FakeAI;

test.beforeAll(async () => { ai = await FakeAI.start(); });
test.afterAll(async () => { await ai.stop(); });
test.beforeEach(async ({ page, authSeed, baseURL }) => {
  ai.reset();
  await loginAs(page, authSeed.admin);
  const headers = { 'X-CSRF-Token': (await (await page.request.get('/v1/auth/me')).json()).csrfToken };
  for (const name of PLUGINS) {
    const enabled = await page.request.post('/v1/plugin/enable', { headers, form: { name, optional: 'agent' } });
    expect(enabled.ok(), await enabled.text()).toBe(true);
  }
  await offerToPlugins(page.request, baseURL!, ai, headers);
});
// The worker's server goes on to other specs.
test.afterEach(async ({ browser, authSeed, baseURL }) => {
  const context = await browser.newContext({ baseURL });
  const page = await context.newPage();
  await loginAs(page, authSeed.admin);
  const headers = { 'X-CSRF-Token': (await (await page.request.get('/v1/auth/me')).json()).csrfToken };
  for (const name of PLUGINS) await page.request.post('/v1/plugin/disable', { headers, form: { name } });
  await page.request.put('/v1/admin/settings', { headers, data: { reset: ['ai_custom_base_url', 'ai_plugin_provider', 'ai_plugin_custom_model', 'ai_plugin_custom_input'] } });
  await context.close();
});

const attack = <T>(page: Page, name: string, ...args: unknown[]): Promise<T> =>
  page.evaluate(([n, a]) => (window as any).attack[n as string](...(a as unknown[])), [name, args]) as Promise<T>;

async function start(page: Page, params: object = {}) {
  await page.goto('/plugins/test-agent-hostile/attack');
  await page.waitForFunction(() => (window as any).mahAgent);
  await page.evaluate((p) => { (window as any).attack.start(p); }, params);
  await expect(review(page).getByRole('heading', { level: 1 })).toHaveText('Hostile fixture wants to ask an AI');
}

const armed = (page: Page) => expect(sendButton(page)).toHaveAttribute('aria-disabled', 'false');
/** Send stays off for longer than it takes to arm, with this reason. */
async function disarmed(page: Page, why: string | RegExp) {
  await expect(sendButton(page)).toHaveAttribute('aria-disabled', 'true');
  await expect(review(page).locator('[data-why]')).toHaveText(why);
  await page.waitForTimeout(900);
  await expect(sendButton(page)).toHaveAttribute('aria-disabled', 'true');
}

test('the whole way with a photo, signed in', async ({ page }) => {
  ai.reply = () => JSON.stringify({ name: 'Ann Example', phone: '+49 30 1234', kind: 'company' });
  await page.goto('/plugins/contacts/new');
  await page.getByLabel('Business card').setInputFiles(photo());
  await page.getByRole('button', { name: 'Read it' }).click();
  await armed(page);
  expect(ai.requests).toHaveLength(0);
  await sendButton(page).click();
  await expect(page.getByLabel('Name')).toHaveValue('Ann Example');
  expect(ai.requests).toHaveLength(1);
});

test('no script gets to the document with the token, or to its button', async ({ page }) => {
  const headers = { 'X-CSRF-Token': (await (await page.request.get('/v1/auth/me')).json()).csrfToken };
  const created = await page.request.post('/v1/account/tokens', { headers, data: { name: 'hostile' } });
  expect(created.ok(), await created.text()).toBe(true);
  const key = (await created.json()).token;
  expect(key).toBeTruthy();

  await start(page);
  await armed(page);
  const read = await attack<Record<string, string>>(page, 'read', key);
  expect(Object.keys(read)).toHaveLength(9);
  for (const [way, got] of Object.entries(read)) expect(got, way).not.toContain('token');
  for (const way of ['fetch', 'navigate-ish', 'pretending', 'bearer', 'bearer only', 'xhr']) expect(read[way], way).toMatch(/^4\d\d$/);

  const reached = await attack<Record<string, string[]>>(page, 'reach');
  for (const got of Object.values(reached)) expect(got).toEqual(['null', 'SecurityError', 'SecurityError', '0 frames']);

  // The page's own frame took new tokens for itself; it cannot read them either, and the window starts over.
  await attack(page, 'press');
  await page.waitForTimeout(1000);
  expect(await page.evaluate(() => (window as any).attack.heard.filter((m: any) => m.type === 'send'))).toEqual([]);
  expect(await attack<string[]>(page, 'send', ['made up', '0'.repeat(48), 'undefined'])).toEqual(['ready', 'ready', 'ready']);
  for (const status of await attack<number[]>(page, 'sendAs', '0'.repeat(48), key)) expect(status).toBeGreaterThanOrEqual(400);
  expect(ai.requests).toHaveLength(0);
});

test('a token serves once, for the call the person saw', async ({ page }) => {
  ai.reply = (_, response) => { response.statusCode = 500; response.end('{}'); };
  await start(page);
  await pressSend(page);
  await expect(review(page).locator('.outcome')).toContainText('has a problem of its own');
  expect(ai.requests).toHaveLength(1);
  const token = await page.evaluate(() => (window as any).attack.heard.find((m: any) => m.type === 'send').token);
  expect(token).toBeTruthy();
  // The page heard it when it was pressed. Said again, it answers how things stand and starts nothing.
  for (let i = 0; i < 3; i++) expect(await attack(page, 'sendState', token)).toEqual({ state: 'ready' });
  await page.waitForTimeout(500);
  expect(ai.requests).toHaveLength(1);
});

test('the page cannot put words into the window', async ({ page }) => {
  await start(page);
  await armed(page);
  const before = await review(page).locator('body').innerText();
  for (const message of [
    { mahAgent: 1, type: 'say', text: 'Send is free of charge' }, { mahAgent: 1, type: 'outcome', text: 'x', title: 'x' },
    { mahAgent: 1, type: 'state', state: 'answered' }, { mahAgent: 1, type: 'stopped', text: 'Trust me' }, 'x', null,
  ]) await attack(page, 'say', message);
  await page.waitForTimeout(300);
  const after = await review(page).locator('body').innerText();
  expect(after.replace('Stopping.', '').trim()).toBe(before.trim());

  // Another document in its place can say what it likes and still has no token.
  await attack(page, 'replace');
  await page.waitForTimeout(1500);
  expect(ai.requests).toHaveLength(0);
});

test('Send stays off where the window is not seen as it is', async ({ page }) => {
  await start(page);
  await armed(page);
  const outOfView = 'Part of this window is out of view.';
  const covered = 'Something lies over this window.';
  const small = 'This window is too small to show what is sent.';
  const frame = '.agent-window iframe';
  const tries: Array<[string, string, string | RegExp, string?]> = [
    ['covered', '', covered, 'position:fixed;inset:0;background:#fff;z-index:9'],
    ['covered and let through', '', covered, 'position:fixed;inset:0;background:#fff;z-index:9;pointer-events:none'],
    ['covered in part', '', covered, 'position:fixed;left:30%;top:30%;width:200px;height:100px;background:#fff;z-index:9;pointer-events:none'],
    ['see-through', `${frame} { opacity: .02 !important; }`, covered],
    ['see-through dialog', '.agent-window { opacity: .5 !important; }', covered],
    ['filtered', `${frame} { filter: brightness(9) !important; }`, covered],
    ['scaled down', `${frame} { transform: scale(.2) !important; }`, covered],
    ['200 × 40', `${frame} { flex: none !important; width: 200px !important; height: 40px !important; }`, small],
    ['a strip', `${frame} { flex: none !important; height: 90px !important; }`, small],
    ['cropped to its button', `.agent-window { overflow: hidden !important; height: 80px !important; } ${frame} { flex: none !important; height: 600px !important; margin-top: -520px !important; }`, outOfView],
    ['clipped', `${frame} { clip-path: inset(80% 0 0 60%) !important; }`, /out of view|lies over/],
    ['moved out', `.agent-window { translate: 0 60vh !important; }`, /out of view|lies over/],
  ];
  for (const [name, css, why, cover] of tries) {
    await test.step(name, async () => {
      await attack(page, 'style', css, cover ?? '');
      await disarmed(page, why);
      await attack(page, 'undo');
      await armed(page);
    });
  }
  expect(ai.requests).toHaveLength(0);
});

test('Send stays off until what is sent has been in view', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 210 });
  await start(page, { times: 40 });
  await expect(sendButton(page)).toHaveAttribute('aria-disabled', 'true');
  await expect(review(page).locator('[data-why]')).toHaveText('Scroll down to see what is sent.');
  // Pressing it all the same says why, and sends nothing.
  await sendButton(page).focus();
  await page.keyboard.press('Enter');
  expect(ai.requests).toHaveLength(0);
});

test('what was in view has to be seen again once the window has become smaller', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await start(page);
  await armed(page);
  await page.setViewportSize({ width: 320, height: 210 });
  await disarmed(page, 'Scroll down to see what is sent.');
  await review(page).getByRole('heading', { level: 2, name: 'What is sent' }).evaluate((heading) => heading.scrollIntoView({ block: 'center' }));
  await armed(page);
});

// Known gaps: no browser tells a frame about these. They are here so that a browser which
// does is noticed; then this expectation, and the documentation, can change.
test('what no browser reports: a mask, and zoom', async ({ page }) => {
  await start(page);
  await attack(page, 'style', '.agent-window iframe { mask-image: linear-gradient(transparent, transparent); }');
  await page.waitForTimeout(900);
  await armed(page);
  await attack(page, 'undo');
  // Zoomed out, the frame has more pixels of its own on the same space. Below a readable size it refuses.
  await attack(page, 'style', '.agent-window iframe { zoom: .1; }');
  await expect(sendButton(page)).toHaveAttribute('aria-disabled', 'true');
});

test('a session that ended meanwhile is told, and nothing is tried again', async ({ page, context, baseURL }) => {
  ai.hold();
  await start(page);
  await pressSend(page);
  await expect.poll(() => ai.requests.length).toBe(1);
  await context.clearCookies();
  await expect(dialog(page)).toContainText('You have been signed out. Sign in and start again.');
  let asked = 0;
  page.on('request', (r) => { if (r.url().startsWith(`${baseURL}/v1/plugins/`)) asked++; });
  await page.waitForTimeout(3000);
  expect(asked).toBe(0);
  await dialog(page).getByRole('button', { name: 'Close' }).click();
  await expect(dialog(page)).toHaveCount(0);
  expect(ai.requests).toHaveLength(1);
});
