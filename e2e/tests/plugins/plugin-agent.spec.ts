import type { Browser, Page } from '@playwright/test';
import { FakeAI, dialog, offerToPlugins, photo, png, pressSend, review, sendButton, test, expect } from '../../fixtures/agent.fixture';

// Plugins' requests to an AI (docs/plans/2026-12-30-plugin-agent.md) against a provider in this
// process. What a plugin cannot do is in tests/auth/plugin-agent-hostile.spec.ts, where people sign in.

const PLUGINS = ['contacts', 'test-agent'];
let ai: FakeAI;

test.beforeAll(async () => { ai = await FakeAI.start(); });
test.afterAll(async () => { await ai.stop(); });
test.beforeEach(async ({ apiClient, request, baseURL }) => {
  ai.reset();
  for (const name of PLUGINS) await apiClient.enablePlugin(name, 'agent');
  await offerToPlugins(request, baseURL!, ai);
});

async function ask(page: Page, question: string) {
  await page.goto('/plugins/test-agent/ask');
  await page.getByLabel('Question').first().fill(question);
  await page.getByRole('button', { name: 'Ask', exact: true }).click();
}

test('a photo fills in a form, and nothing is sent before Send', async ({ page }) => {
  ai.reply = () => JSON.stringify({ name: '<img src=x onerror="document.title=1">Ann Example', phone: '+49 30 1234', kind: 'company', id: 99 });
  await page.goto('/plugins/contacts/new');
  await expect(page.locator('#contact')).toBeHidden();
  await page.getByLabel('Business card').setInputFiles(photo());
  await page.getByLabel('Anything to add?').fill('Met at the fair');
  await page.getByRole('button', { name: 'Read it' }).click();

  const frame = review(page);
  await expect(frame.getByRole('heading', { level: 1 })).toHaveText('Contacts wants to ask an AI');
  await expect(frame.getByRole('heading', { level: 1 })).toBeFocused();
  await expect(frame.locator('main')).toContainText('To your own model, fake, 127.0.0.1');
  await expect(frame.locator('main')).toContainText('Met at the fair');
  await expect(frame.locator('.picture img')).toBeVisible();
  await expect(frame.getByRole('heading', { level: 2 })).toHaveText(/^What is sent: 1 file, \d+ characters$/);
  await expect(frame.locator('main')).toContainText('card.png');
  await expect(sendButton(page)).toHaveAttribute('aria-disabled', 'false');
  expect(ai.requests).toHaveLength(0);

  await sendButton(page).click();
  await expect(dialog(page)).toHaveCount(0);
  expect(ai.requests).toHaveLength(1);
  expect(ai.requests[0].messages.at(-1)!.content).toContainEqual(expect.objectContaining({ type: 'image_url' }));
  // Values, never markup.
  await expect(page.getByLabel('Name')).toHaveValue('<img src=x onerror="document.title=1">Ann Example');
  await expect(page.getByLabel('Name')).toBeFocused();
  await expect(page.getByLabel('Phone')).toHaveValue('+49 30 1234');
  await expect(page.getByLabel('Kind')).toHaveValue('company');
  await expect(page.locator('#contact img')).toHaveCount(0);

  await page.getByLabel('Name').fill('Ann Example');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText('Saved: Ann Example')).toBeVisible();
});

test('a correction goes out with what was said before', async ({ page }) => {
  ai.reply = () => 'A lighthouse.';
  await ask(page, 'What stands on the cliff?');
  await pressSend(page);
  await expect(page.getByTestId('agent-answer')).toHaveText('A lighthouse.');

  ai.reply = () => 'A mill.';
  await page.getByLabel('Correction').fill('Look again.');
  await page.getByRole('button', { name: 'Correct it' }).click();
  const frame = review(page);
  await expect(frame.getByRole('heading', { name: 'What is new' })).toBeVisible();
  await frame.getByText('Sent before in this conversation').click();
  await expect(frame.locator('details').first()).toContainText('What stands on the cliff?');
  await expect(frame.locator('details').first()).toContainText('A lighthouse.');
  await pressSend(page);
  await expect(page.getByTestId('agent-answer')).toHaveText('A mill.');
  expect(ai.requests[1].messages.map((m) => m.role)).toEqual(['system', 'user', 'assistant', 'user']);
});

test('an error of the provider is told, and Send works again with the same file', async ({ page }) => {
  ai.reply = (_, response) => { response.statusCode = 500; response.end('{}'); };
  await page.goto('/plugins/test-agent/ask');
  await page.getByLabel('File').setInputFiles(photo('view.png'));
  await page.getByRole('button', { name: 'Ask', exact: true }).click();
  await pressSend(page);
  const outcome = review(page).locator('.outcome:visible');
  await expect(outcome).toContainText('Your own model has a problem of its own at the moment (500)');
  await expect(outcome).toBeFocused();
  await expect(review(page).locator('.picture img')).toBeVisible();

  ai.reply = () => 'A view.';
  await pressSend(page);
  await expect(page.getByTestId('agent-answer')).toHaveText('A view.');
  expect(ai.requests).toHaveLength(2);
});

test('the one that was chosen stays chosen after a failure, and its address is in view on a phone', async ({ page, request, baseURL }) => {
  const settings = await request.put(`${baseURL}/v1/admin/settings`, {
    data: { values: { ai_openai_api_key: 'fake-key-for-e2e', ai_plugin_openai_model: 'never-asked', ai_plugin_provider: 'openai', ai_plugin_also_offer: 'custom' } },
  });
  expect(settings.ok()).toBeTruthy();
  await page.setViewportSize({ width: 390, height: 844 });
  await ask(page, 'Who reads this?');
  const frame = review(page);
  const to = frame.getByLabel('To', { exact: true });
  await expect(sendButton(page)).toHaveText('Send to OpenAI');
  await expect(to).toHaveAccessibleDescription('never-asked, api.openai.com');
  await to.selectOption('custom');
  await expect(sendButton(page)).toHaveText('Send to your own model');
  await expect(to).toHaveAccessibleDescription(/^fake, 127\.0\.0\.1:/);
  expect(await frame.locator('.sheet').evaluate((sheet) => sheet.scrollWidth <= sheet.clientWidth)).toBe(true);

  const release = ai.hold();
  await pressSend(page);
  await expect(to).toBeDisabled();
  release('');
  await expect(frame.locator('.outcome:visible')).toContainText('Your own model');
  await expect(to).toHaveValue('custom');
  await expect(sendButton(page)).toHaveText('Send to your own model');
  ai.hold();
  await pressSend(page);
  await frame.getByRole('button', { name: 'Stop' }).click();
  await expect(frame.locator('.outcome:visible')).toContainText('This was stopped');
  await expect(sendButton(page)).toHaveText('Send to your own model');
});

test('refusals of the plugin and its mistakes', async ({ page }) => {
  await page.goto('/plugins/test-agent/ask');
  const run = (params: object) => page.evaluate((p) => { (window as any).ended = (window as any).mahAgent.run('test-agent:ask', { params: p }); }, params);
  await run({ refuse: true });
  await expect(dialog(page)).toContainText('Ask something shorter.');
  await dialog(page).getByRole('button', { name: 'Close' }).click();
  expect(await page.evaluate(() => (window as any).ended)).toEqual({ status: 'cancelled' });
  await run({ broken: true });
  await expect(dialog(page)).toContainText('Agent fixture could not prepare this.');
  await expect(dialog(page)).not.toContainText("a mistake of the author's");
  await dialog(page).getByRole('button', { name: 'Cancel' }).click();
  expect(ai.requests).toHaveLength(0);
});

test('a plugin that asks again is reviewed again, and one that stumbles costs no second call', async ({ page }) => {
  await page.goto('/plugins/test-agent/ask');
  const run = (task: string) => page.evaluate((t) => { (window as any).ended = (window as any).mahAgent.run(t); }, `test-agent:${task}`);
  ai.reply = () => '{"n": 3}';
  await run('twice');
  await pressSend(page);
  await expect(review(page).locator('main')).toContainText('and after 3?');
  expect(ai.requests).toHaveLength(1);
  await pressSend(page);
  expect(await page.evaluate(() => (window as any).ended)).toMatchObject({ status: 'done', result: { total: 3 } });

  ai.reset();
  ai.reply = () => 'Hello.';
  await run('stumble');
  await pressSend(page);
  await expect(review(page).locator('.outcome:visible')).toContainText('Agent fixture could not use the answer');
  await expect(sendButton(page)).toHaveCount(0);
  await review(page).getByRole('button', { name: 'Try again' }).click();
  expect(await page.evaluate(() => (window as any).ended)).toMatchObject({ status: 'done', result: { reply: 'Hello.' } });
  expect(ai.requests).toHaveLength(1);
});

test('Stop, Escape and leaving end the call', async ({ page }) => {
  ai.hold();
  await ask(page, 'How long?');
  await pressSend(page);
  await expect(review(page).getByText(/^Waiting for your own model/i)).toBeVisible();
  await review(page).getByRole('button', { name: 'Stop' }).click();
  await expect(review(page).locator('.outcome:visible')).toContainText('This was stopped');
  await expect.poll(() => ai.dropped).toBe(1);

  await pressSend(page);
  await expect.poll(() => ai.requests.length).toBe(2);
  // Escape while it runs is Stop; the window and what is in it stay.
  await page.keyboard.press('Escape');
  await expect(review(page).locator('.outcome:visible')).toContainText('This was stopped');
  await expect.poll(() => ai.dropped).toBe(2);

  await pressSend(page);
  await expect.poll(() => ai.requests.length).toBe(3);
  await page.reload();
  await expect.poll(() => ai.dropped).toBe(3);

  await ask(page, 'Again');
  await expect(sendButton(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Ask', exact: true })).toBeFocused();
  expect(ai.requests).toHaveLength(3);
});

test('a line that breaks while the answer is on its way costs nothing', async ({ page, context }) => {
  const release = ai.hold();
  await ask(page, 'Still there?');
  await pressSend(page);
  await expect.poll(() => ai.requests.length).toBe(1);
  await context.setOffline(true);
  await expect(dialog(page)).toContainText('No connection. Trying again…');
  release('Yes.');
  await context.setOffline(false);
  await expect(page.getByTestId('agent-answer')).toHaveText('Yes.');
  expect(ai.requests).toHaveLength(1);
});

test('from an action of a resource to a page of the plugin', async ({ page, apiClient, request }) => {
  const upload = await request.post('/v1/resource', {
    headers: { Accept: 'application/json' },
    multipart: { resource: { name: 'harbour.png', mimeType: 'image/png', buffer: png(64, 48, [20, 90, Date.now() % 200]) }, Name: 'harbour.png' },
  });
  expect(upload.ok(), await upload.text()).toBe(true);
  const body = await upload.json();
  const id = (Array.isArray(body) ? body[0] : body).ID;
  ai.reply = () => 'A harbour.';
  await page.goto(`/resource?id=${id}`);
  await page.getByRole('button', { name: 'Describe with AI' }).first().click();
  await page.getByLabel('Sentences').fill('three');
  await page.getByRole('dialog').getByRole('button', { name: 'Run' }).click();
  await expect(review(page).locator('main')).toContainText('harbour.png');
  await expect(review(page).locator('main')).toContainText('from your library');
  await pressSend(page);
  await expect(page.getByTestId('agent-draft')).toHaveText('A harbour.');
  expect(ai.text(0)).toContain('Describe the picture in three sentences.');

  // Without a provider the action is not offered.
  await request.put('/v1/admin/settings', { data: { values: { ai_plugin_provider: 'off' } } });
  await page.goto(`/resource?id=${id}`);
  await expect(page.getByRole('heading', { name: 'harbour.png' }).first()).toBeVisible();
  await expect(page.getByRole('button', { name: 'Describe with AI' })).toHaveCount(0);
  await apiClient.deleteResource(id);
});

test('a request from a dialog of the page opens on top of it', async ({ page }) => {
  ai.reply = () => 'Inside.';
  await page.goto('/plugins/test-agent/ask');
  await page.getByRole('button', { name: 'Open a dialog' }).click();
  await page.getByRole('button', { name: 'Ask from here' }).click();
  await expect(review(page).locator('main')).toContainText('From a dialog');
  await pressSend(page);
  await expect(dialog(page)).toHaveCount(0);
  await expect(page.locator('#own')).toHaveAttribute('open', '');
  await expect(page.getByRole('button', { name: 'Ask from here' })).toBeFocused();
});

test('a press before the scripts are there is not lost', async ({ page }) => {
  await page.route('**/public/dist/main.js*', async (route) => {
    await new Promise((resolve) => { setTimeout(resolve, 1500); });
    await route.continue();
  });
  await page.goto('/plugins/contacts/new', { waitUntil: 'commit' });
  await page.getByLabel('Business card').setInputFiles(photo());
  await page.getByRole('button', { name: 'Read it' }).click();
  await expect(review(page).locator('.picture img')).toBeVisible();
  expect(new URL(page.url()).pathname).toBe('/plugins/contacts/new');
});

// A phone, the same at 200 %, and two laptops at 400 %: few CSS pixels, each of many real ones.
// Playwright's own deviceScaleFactor does not reach a sandboxed frame, which has a process of
// its own: it would be laid out four times smaller than it is. So the browser is started with it.
for (const [width, height, scale] of [[390, 844, 2], [195, 330, 4], [341, 160, 4], [384, 182, 4]]) {
  test(`Send can be reached at ${width} × ${height}`, async ({ playwright, launchOptions, baseURL }) => {
    const browser = await playwright.chromium.launch({
      ...launchOptions,
      args: [...(launchOptions.args ?? []), `--force-device-scale-factor=${scale}`],
    });
    try {
      const page = await browser.newPage({ baseURL, viewport: null, deviceScaleFactor: undefined });
      const cdp = await page.context().newCDPSession(page);
      const { windowId } = await cdp.send('Browser.getWindowForTarget');
      const size = (bounds: { width: number; height: number }) => cdp.send('Browser.setWindowBounds', { windowId, bounds });
      ai.reply = () => 'Small.';
      await page.goto('/plugins/test-agent/ask');
      await size({ width: 600, height: 900 });
      await expect.poll(() => page.evaluate(() => innerWidth)).toBe(600);
      // The window's own bars.
      await size({ width, height: height + 900 - await page.evaluate(() => innerHeight) });
      await expect.poll(() => page.evaluate(() => [innerWidth, innerHeight, devicePixelRatio])).toEqual([width, height, scale]);
      await page.evaluate(() => {
        void (window as any).mahAgent.run('test-agent:ask', { params: { question: 'Can you read this? '.repeat(12) } })
          .then((r: any) => { (window as any).ended = r; });
      });
      const frame = review(page);
      await expect(frame.getByRole('heading', { level: 1 })).toBeVisible();
      expect(await frame.locator('html').evaluate((root) => root.scrollWidth <= root.clientWidth)).toBe(true);
      // Past what is sent, as a person scrolls.
      await frame.getByRole('heading', { name: 'What is sent' }).scrollIntoViewIfNeeded();
      await page.waitForTimeout(300);
      await sendButton(page).scrollIntoViewIfNeeded();
      await pressSend(page);
      await expect.poll(() => page.evaluate(() => (window as any).ended?.result?.reply)).toBe('Small.');
    } finally {
      await browser.close();
    }
  });
}

test.describe('over plain HTTP', () => {
  // A name that is not this machine: only there a browser leaves its Sec-Fetch-* headers out.
  const HOST = 'nas.test';
  let browser: Browser;
  test.beforeEach(async ({ playwright, launchOptions }) => {
    browser = await playwright.chromium.launch({
      ...launchOptions,
      args: [...(launchOptions.args ?? []), `--host-resolver-rules=MAP ${HOST} 127.0.0.1`],
    });
  });
  test.afterEach(async ({ request }) => {
    await browser.close();
    await request.put('/v1/admin/settings', { data: { reset: ['ai_plugin_allow_plain_http'] } });
  });

  test('it is refused until an administrator allows it, and then says what it cannot do', async ({ baseURL, request }) => {
    ai.reply = () => 'Yes.';
    const page = await browser.newPage({ baseURL: `http://${HOST}:${new URL(baseURL!).port}` });
    await page.goto('/plugins/test-agent/ask');
    await expect(page.getByTestId('agent-status')).toContainText('"plain_http"');
    await page.getByRole('button', { name: 'Ask', exact: true }).click();
    await expect(dialog(page)).toContainText('Asking an AI needs a secure connection (https). An administrator can set one up or allow it without.');
    await dialog(page).getByRole('button', { name: 'Close' }).click();

    await page.goto('/admin/settings');
    await expect(page.getByTestId('ai-plugin-profile')).toContainText(/not on a secure connection|plain HTTP/i);
    const allowed = await request.put('/v1/admin/settings', { data: { values: { ai_plugin_allow_plain_http: '1' } } });
    expect(allowed.ok(), await allowed.text()).toBe(true);
    await page.goto('/plugins/test-agent/ask');
    await page.getByRole('button', { name: 'Ask', exact: true }).click();
    await expect(review(page).locator('main')).toContainText('this window cannot keep the plugin from pressing Send itself');
    await pressSend(page);
    await expect(page.getByTestId('agent-answer')).toHaveText('Yes.');
    expect(ai.requests).toHaveLength(1);
  });
});
