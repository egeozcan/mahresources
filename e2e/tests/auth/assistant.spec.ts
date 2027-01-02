import { test, expect, loginAs } from '../../fixtures/auth.fixture';
import { FakeAI } from '../../fixtures/agent.fixture';
import { addViewed, answered, box, cards, log, offerAssistant, openNewChat, panel, press, say, sayWithAccess, script, told, trigger } from '../../fixtures/assistant.fixture';
import type { Browser } from '@playwright/test';

// The chat where people sign in: who has it, whose chats are whose, and what a person who is
// limited to a group is offered. The roles over HTTP: server/api_tests/assistant_test.go.

let ai: FakeAI;
test.beforeAll(async () => { ai = await FakeAI.start(); });
test.afterAll(async () => { await ai.stop(); });

const token = async (page: any) => ({ 'X-CSRF-Token': (await (await page.request.get('/v1/auth/me')).json()).csrfToken });
async function asAdmin(browser: Browser, baseURL: string, authSeed: any, run: (page: any, headers: Record<string, string>) => Promise<void>) {
  const context = await browser.newContext({ baseURL });
  const page = await context.newPage();
  await loginAs(page, authSeed.admin);
  await run(page, await token(page));
  await context.close();
}
test.beforeEach(async ({ browser, baseURL, authSeed }) => {
  ai.reset();
  await asAdmin(browser, baseURL!, authSeed, (page, headers) => offerAssistant(page.request, baseURL!, ai, headers));
});
// The worker's server goes on to other specs.
test.afterEach(async ({ browser, baseURL, authSeed }) => {
  await asAdmin(browser, baseURL!, authSeed, async (page, headers) => {
    await page.request.put('/v1/admin/settings', { headers, data: { reset: ['ai_custom_base_url', 'ai_assistant_provider', 'ai_assistant_custom_model', 'ai_assistant_custom_input'] } });
  });
});

test('a guest has no chat', async ({ page, authSeed }) => {
  await loginAs(page, authSeed.guest);
  await page.goto('/notes');
  await expect(page.locator('.job-panel-trigger')).toBeVisible();
  await expect(trigger(page)).toHaveCount(0);
  expect((await page.request.get('/v1/assistant/chats')).status()).toBe(403);
});

test('leaves the account menu its place on a narrow screen', async ({ page, authSeed }) => {
  await page.setViewportSize({ width: 320, height: 600 });
  await loginAs(page, authSeed.admin);
  await page.goto('/notes');
  await expect(trigger(page)).toHaveAccessibleName('Chat');
  const menu = (await page.getByRole('button', { name: 'Account menu' }).boundingBox())!;
  expect(menu.x + menu.width).toBeLessThanOrEqual(320);
});

test('a person limited to a group chooses a place in it, and keeps the chat to themselves', async ({ page, authSeed, browser, baseURL }) => {
  const name = `Lasagne ${Date.now()}`;
  script(ai, { text: 'I can keep it.', calls: [['propose_create', { type: 'note', name }]] }, { text: 'Kept.' });
  await loginAs(page, authSeed.user);
  await page.goto('/notes');
  await openNewChat(page);
  await say(page, 'Keep this recipe');
  await answered(page);
  const card = cards(page);
  await expect(card).toContainText('Choose a group of yours first');
  await expect(card.getByRole('button', { name: 'Allow', exact: true })).toBeDisabled();
  await press(card, 'Choose group');
  const picker = page.locator('[aria-labelledby="entity-picker-title"]');
  await picker.getByRole('radio', { name: `Select ${authSeed.scopeGroupName}` }).check();
  await picker.getByRole('button', { name: /^(Confirm|Add|Select)/ }).last().click();
  await expect(card).toContainText(authSeed.scopeGroupName);
  await press(card, 'Allow');
  await expect(log(page)).toContainText('Kept.');
  const [note] = await (await page.request.get(`/v1/notes?Name=${encodeURIComponent(name)}`)).json();
  expect(note.OwnerId).toBe(authSeed.scopeGroupId);

  await asAdmin(browser, baseURL!, authSeed, async (other) => {
    await other.goto(`/group?id=${authSeed.outsideGroupId}`);
    await trigger(other).click();
    await expect(box(other)).toBeVisible();
    await panel(other).getByRole('button', { name: 'Chats' }).click();
    await expect(other.getByTestId('assistant-chats')).not.toContainText('Keep this recipe');
  });
});

test('who was signed out is told so, and finds the message again', async ({ page, authSeed }) => {
  script(ai, { text: 'Hello.' });
  await loginAs(page, authSeed.editor);
  await page.goto(`/group?id=${authSeed.scopeGroupId}`);
  await openNewChat(page);
  await addViewed(page);
  await sayWithAccess(page, 'Hi');
  await answered(page);
  expect(told(ai)).toContain(authSeed.scopeGroupName);
  await box(page).fill('A long thought');
  await page.request.post('/v1/auth/logout', { headers: await token(page) });
  await box(page).press('Enter');
  await expect(page.getByTestId('assistant-problem')).toContainText('You were signed out.');
  await page.getByTestId('assistant-problem').getByRole('link', { name: 'Sign in' }).click();
  await page.fill('input[name="username"]', authSeed.editor.username);
  await page.fill('input[name="password"]', authSeed.editor.password);
  await page.click('button[type="submit"]');
  await expect(box(page)).toHaveValue('A long thought');
  await expect(log(page)).toContainText('Hello.');
});
