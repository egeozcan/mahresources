import AxeBuilder from '@axe-core/playwright';
import { firefox, webkit, type Browser, type BrowserType } from '@playwright/test';
import { FakeAI, dialog, offerToPlugins, photo, pressSend, review, test, expect } from '../fixtures/agent.fixture';
import { WCAG_AA_TAGS } from '../helpers/accessibility/axe-helper';

// A plugin's request to an AI in Firefox and WebKit: the frame's cookie, its Sec-Fetch-* headers,
// its reload by the page around it and messages from an opaque origin are what the review window
// rests on (docs/plans/2026-12-30-plugin-agent.md). Runs only under the `engines` project, which
// exists when PW_ENGINES=1; the spec launches each engine itself.

test.describe.configure({ mode: 'serial' });

const ENGINES: Array<[string, BrowserType]> = [['firefox', firefox], ['webkit', webkit]];
const PLUGINS = ['contacts', 'test-agent'];
let ai: FakeAI;

test.beforeAll(async () => { ai = await FakeAI.start(); });
test.afterAll(async () => { await ai.stop(); });
test.beforeEach(async ({ apiClient, request, baseURL }) => {
  ai.reset();
  for (const name of PLUGINS) await apiClient.enablePlugin(name, 'agent');
  await offerToPlugins(request, baseURL!, ai);
});

for (const [name, type] of ENGINES) {
  test.describe(name, () => {
    let browser: Browser;
    test.beforeAll(async () => { browser = await type.launch(); });
    test.afterAll(async () => { await browser?.close(); });

    test('from a photo to a filled form', async ({ baseURL, extraHTTPHeaders }) => {
      ai.reply = () => JSON.stringify({ name: 'Ann Example', phone: '+49 30 1234', kind: 'company' });
      const context = await browser.newContext({ baseURL, extraHTTPHeaders });
      const page = await context.newPage();
      await page.goto('/plugins/contacts/new');
      await page.getByLabel('Business card').setInputFiles(photo());
      await page.getByRole('button', { name: 'Read it' }).click();
      await expect(review(page).locator('.picture img')).toBeVisible();
      // The script of the page around it has no way in.
      expect(await page.evaluate(() => (document.querySelector('dialog.agent-window iframe') as HTMLIFrameElement).contentDocument)).toBeNull();
      const { violations } = await new AxeBuilder({ page }).include('dialog.agent-window').withTags(WCAG_AA_TAGS).analyze();
      expect(violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`)).toEqual([]);
      expect(ai.requests).toHaveLength(0);
      await pressSend(page);
      await expect(page.getByLabel('Name')).toHaveValue('Ann Example');
      await expect(page.getByLabel('Kind')).toHaveValue('company');
      expect(ai.requests).toHaveLength(1);
      await context.close();
    });

    test('with the keyboard, over an error, a stop and a second message', async ({ baseURL, extraHTTPHeaders }) => {
      ai.reply = (_, response) => { response.statusCode = 500; response.end('{}'); };
      const context = await browser.newContext({ baseURL, extraHTTPHeaders });
      const page = await context.newPage();
      await page.goto('/plugins/test-agent/ask');
      await page.waitForFunction(() => (window as any).mahAgent);
      const press = async () => {
        await expect(review(page).locator('[data-send]')).toHaveAttribute('aria-disabled', 'false');
        await review(page).locator('[data-send]').focus();
        await page.keyboard.press('Enter');
      };
      await page.getByRole('button', { name: 'Ask', exact: true }).focus();
      await page.keyboard.press('Enter');
      await press();
      // The frame was loaded again by the page, with its cookie.
      await expect(review(page).locator('.outcome:visible')).toContainText('has a problem of its own');
      ai.hold();
      await press();
      await expect.poll(() => ai.requests.length).toBe(2);
      await page.keyboard.press('Escape');
      await expect(review(page).locator('.outcome:visible')).toContainText('This was stopped');
      ai.reply = () => 'A lighthouse.';
      await press();
      await expect(page.getByTestId('agent-answer')).toHaveText('A lighthouse.');
      await page.getByLabel('Correction').fill('Look again.');
      await page.getByRole('button', { name: 'Correct it' }).click();
      await expect(review(page).getByRole('heading', { name: 'What is new' })).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(dialog(page)).toHaveCount(0);
      await context.close();
    });

    test('a page that lies over the window keeps Send off', async ({ baseURL, extraHTTPHeaders }) => {
      const context = await browser.newContext({ baseURL, extraHTTPHeaders });
      const page = await context.newPage();
      await page.goto('/plugins/test-agent/ask');
      await page.getByRole('button', { name: 'Ask', exact: true }).click();
      const send = review(page).locator('[data-send]');
      await expect(send).toHaveAttribute('aria-disabled', 'false');
      // Only Chromium reports what is covered or faded; what is cut off, all of them do.
      await page.addStyleTag({ content: '.agent-window { overflow: hidden !important; height: 200px !important; } .agent-window iframe { flex: none !important; height: 700px !important; margin-top: -500px !important; }' });
      await expect(send).toHaveAttribute('aria-disabled', 'true');
      await expect(review(page).locator('[data-why]')).toHaveText('Part of this window is out of view.');
      await context.close();
    });
  });
}
