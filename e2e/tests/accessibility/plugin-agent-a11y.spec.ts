import { FakeAI, dialog, offerToPlugins, photo, pressSend, review, test, expect } from '../../fixtures/agent.fixture';
import { expectNoViolations } from '../../helpers/accessibility/axe-helper';

// axe goes into the sandboxed frame too, so these cover the page, the dialog and the review.

const PLUGINS = ['contacts', 'test-agent'];
let ai: FakeAI;

test.beforeAll(async () => { ai = await FakeAI.start(); });
test.afterAll(async () => { await ai.stop(); });
test.beforeEach(async ({ apiClient, request, baseURL }) => {
  ai.reset();
  for (const name of PLUGINS) await apiClient.enablePlugin(name, 'agent');
  await offerToPlugins(request, baseURL!, ai);
});

test('the review of a photo, folded and unfolded', async ({ page }) => {
  await page.goto('/plugins/contacts/new');
  await expectNoViolations(page);
  await page.getByLabel('Business card').setInputFiles(photo());
  await page.getByRole('button', { name: 'Read it' }).click();
  const frame = review(page);
  await expect(frame.locator('.picture img')).toBeVisible();
  await expectNoViolations(page);
  for (const summary of await frame.locator('summary:visible').all()) await summary.click();
  await frame.locator('.picture').click();
  await expect(frame.locator('.picture')).toHaveAttribute('aria-expanded', 'true');
  await expectNoViolations(page);
  // Focus stays in the window however far Tab goes.
  for (let i = 0; i < 12; i++) await page.keyboard.press('Tab');
  expect(await page.evaluate(() => document.activeElement!.closest('dialog.agent-window') !== null || document.activeElement === document.body)).toBe(true);
});

test('waiting, an error, and a refusal', async ({ page }) => {
  ai.hold();
  await page.goto('/plugins/test-agent/ask');
  await page.getByRole('button', { name: 'Ask', exact: true }).click();
  await pressSend(page);
  await expect(review(page).locator('[data-waiting]')).toBeFocused();
  await expect(review(page).getByRole('status')).toContainText('Waiting for the answer.');
  await expectNoViolations(page);
  await review(page).getByRole('button', { name: 'Stop' }).click();
  await expect(review(page).locator('.outcome:visible')).toBeFocused();
  await expectNoViolations(page);
  await review(page).getByRole('button', { name: 'Cancel' }).click();
  await expect(dialog(page)).toHaveCount(0);

  await page.evaluate(() => { void (window as any).mahAgent.run('test-agent:ask', { params: { refuse: true } }); });
  await expect(dialog(page).getByRole('status')).toHaveText('Ask something shorter.');
  await expectNoViolations(page);
});

test('the settings and the plugin page that belong to it', async ({ page, apiClient }) => {
  await page.goto('/admin/settings');
  await expect(page.getByTestId('ai-plugin-profile')).toBeVisible();
  await expectNoViolations(page);
  await page.goto('/plugins/manage');
  await expectNoViolations(page);
  await apiClient.enablePlugin('contacts', '');
  await page.reload();
  await expectNoViolations(page);
});
