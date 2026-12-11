/**
 * Leaving a category editor while a generated draft waits for Apply, or while a
 * whole-template run is in flight, asks first (the browser's own prompt). Saving
 * navigates too, so it asks as well: saving drops the unapplied draft. A page
 * with nothing pending leaves without a prompt. A failed save re-renders the form
 * with its error banner focused.
 */
import type { Page, Route } from '@playwright/test';
import { test, expect } from '../fixtures/base.fixture';

const stubDisclosure = {
  groundingHash: 'stub-hash',
  destination: { endpoint: 'https://api.deepseek.com/chat/completions', host: 'api.deepseek.com', profiles: [{ kind: 'pair', model: 'deepseek-v4-flash', thinking: false, maxTokens: 4000, maxCalls: 1 }] },
  transport: { stream: false, responseFormat: 'json_object', contentType: 'application/json', authorization: 'Bearer (your API key, not shown)' },
  continuationRule: { version: 1, text: "Only the model's own output and the server's validation messages ever fill a placeholder, never further user or entity data." },
  sections: [
    { call: 0, role: 'system', key: 'system', label: 'System prompt', bytes: 12, text: 'System text.', constant: true },
    { call: 0, role: 'user', key: 'request', label: 'Your request', bytes: 20, text: 'User request: stub', constant: false },
  ],
};

async function stubBundle(page: Page, hold?: Promise<void>) {
  await page.route('**/v1/category/generateTemplate', async (route: Route) => {
    if (route.request().postDataJSON()?.dryRun) {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(stubDisclosure) });
      return;
    }
    if (hold) await hold;
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ target: 'bundle', valid: true, explanation: 'x', slots: { CustomHeader: '<h1>x</h1>', CustomHeaderCSS: '' } }) });
  });
}

async function startGeneration(page: Page) {
  await page.getByTestId('template-bundle-generate-prompt').fill('a header');
  await page.getByTestId('template-bundle-generate-button').click();
  await page.getByTestId('generation-disclosure-send').click();
}

// Navigating away answers whether a beforeunload prompt was shown, dismissing it.
async function promptsOnLeave(page: Page, leave: () => Promise<unknown>) {
  let prompted = false;
  const onDialog = async (dialog: import('@playwright/test').Dialog) => {
    if (dialog.type() === 'beforeunload') prompted = true;
    await dialog.dismiss();
  };
  page.on('dialog', onDialog);
  await leave().catch(() => {});
  await page.waitForTimeout(300);
  page.off('dialog', onDialog);
  return prompted;
}

test('a pending draft asks before leaving, and Apply clears it', async ({ page }) => {
  await stubBundle(page);
  await page.goto('/category/new');
  // A fresh page leaves freely. (A user gesture is needed before beforeunload may prompt.)
  await page.getByTestId('template-bundle-generate-prompt').click();
  expect(await promptsOnLeave(page, () => page.goto('/category/new'))).toBe(false);

  await startGeneration(page);
  await expect(page.getByTestId('template-bundle-review')).toBeVisible({ timeout: 10000 });
  expect(await promptsOnLeave(page, () => page.goto('/categories'))).toBe(true);
  await expect(page).toHaveURL(/\/category\/new/);

  await page.getByTestId('template-bundle-apply').click();
  expect(await promptsOnLeave(page, () => page.goto('/categories'))).toBe(false);
  await expect(page).toHaveURL(/\/categories/);
});

test('a run in flight asks before leaving', async ({ page }) => {
  let release!: () => void;
  await stubBundle(page, new Promise<void>((resolve) => { release = resolve; }));
  await page.goto('/category/new');
  await startGeneration(page);
  await expect.poll(() => page.evaluate(() => (window as any).Alpine.store('templateEditor').running)).toBe(true);
  expect(await promptsOnLeave(page, () => page.goto('/categories'))).toBe(true);
  release();
});

// Saving with a draft waiting asks in the app's own dialog, not the browser's
// leave prompt: a confirmed Save is then one submission like any other, so a
// second press while it is on its way cannot post the form again.
test('Save with a pending draft asks first, and a confirmed Save posts once', async ({ page }) => {
  let posts = 0;
  let release!: () => void;
  const held = new Promise<void>((resolve) => { release = resolve; });
  await stubBundle(page);
  await page.route('**/v1/category', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    posts++;
    await held;
    await route.continue();
  });
  let leavePrompts = 0;
  page.on('dialog', async (dialog) => { if (dialog.type() === 'beforeunload') leavePrompts++; await dialog.dismiss(); });
  await page.goto('/category/new');
  await page.locator('#template-editor-form input[name="name"]').fill(`Guard ${Date.now()}`);
  await startGeneration(page);
  await expect(page.getByTestId('template-bundle-review')).toBeVisible({ timeout: 10000 });

  const formSave = page.locator('#template-editor-form').getByRole('button', { name: 'Save', exact: true });
  const confirm = page.getByRole('alertdialog').or(page.getByRole('dialog')).filter({ hasText: 'not applied' });
  await formSave.click();
  await expect(confirm).toBeVisible();
  await confirm.getByRole('button', { name: 'Keep reviewing' }).click();
  await expect(confirm).toBeHidden();
  expect(posts).toBe(0);

  await formSave.click();
  await confirm.getByRole('button', { name: 'Save without it' }).click({ noWaitAfter: true });
  await expect.poll(() => posts).toBe(1);
  await page.getByTestId('template-editor-nav').getByRole('button', { name: 'Save', exact: true }).click({ noWaitAfter: true }).catch(() => {});
  await page.waitForTimeout(300);
  expect(posts).toBe(1);
  expect(leavePrompts).toBe(0);
  release();
});

// A save the reader stops (the browser's Stop) leaves the page where it was; the
// form takes a new submission once the lock lapses instead of staying dead.
test('a stopped save does not leave Save dead: a later press asks to send it again', async ({ page }) => {
  await page.clock.install();
  let posts = 0;
  await page.route('**/v1/category', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    posts++;
    // The reader stops the first one: an aborted navigation leaves the page as it was.
    if (posts === 1) return route.abort('aborted');
    await route.fulfill({ status: 200, contentType: 'text/html', body: '<p>saved</p>' });
  });
  await page.goto('/category/new');
  await page.locator('#template-editor-form input[name="name"]').fill(`Guard Stop ${Date.now()}`);
  const formSave = page.locator('#template-editor-form').getByRole('button', { name: 'Save', exact: true });
  await formSave.click({ noWaitAfter: true });
  await expect.poll(() => posts).toBe(1);
  await expect(page).toHaveURL(/\/category\/new/);
  // Within the lock a press does nothing; after it, the reader is asked, since
  // silence cannot tell a stopped save from a slow one.
  await formSave.click({ noWaitAfter: true });
  await page.waitForTimeout(200);
  expect(posts).toBe(1);
  await page.clock.fastForward(20_000);
  await formSave.click({ noWaitAfter: true });
  const again = page.getByRole('alertdialog').or(page.getByRole('dialog')).filter({ hasText: 'has not finished' });
  await expect(again).toBeVisible();
  await again.getByRole('button', { name: 'Send again' }).click({ noWaitAfter: true });
  await expect.poll(() => posts).toBe(2);
});

test('a failed save focuses the error banner', async ({ page }) => {
  // The server redirects a failed save back to the form with ?error=.
  await page.goto('/category/new?error=Name%20is%20taken');
  const banner = page.getByTestId('form-error-banner');
  await expect(banner).toContainText('Name is taken');
  await expect(banner).toBeFocused();
});

test('a second Save while the first is on its way does not post the form again', async ({ page }) => {
  let posts = 0;
  let release!: () => void;
  const held = new Promise<void>((resolve) => { release = resolve; });
  await page.route('**/v1/category', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    posts++;
    await held;
    await route.continue();
  });
  await page.goto('/category/new');
  await page.locator('#template-editor-form input[name="name"]').fill(`Guard Twice ${Date.now()}`);
  await page.locator('#template-editor-form').getByRole('button', { name: 'Save', exact: true }).click({ noWaitAfter: true });
  await expect.poll(() => posts).toBe(1);
  await page.getByTestId('template-editor-nav').getByRole('button', { name: 'Save', exact: true }).click({ noWaitAfter: true }).catch(() => {});
  await page.waitForTimeout(300);
  expect(posts).toBe(1);
  release();
});

// The draft question and the lint warning each stop a submit and retry it later.
// An answer holds until what it was about changes: the lint retry does not bring
// the draft question back, and consent given while templates were generating
// does not cover the draft they turn into.
test('the draft question and the lint warning do not loop, and a run\'s consent does not cover its draft', async ({ page }) => {
  let posts = 0;
  let releaseRun!: () => void;
  await stubBundle(page, new Promise<void>((resolve) => { releaseRun = resolve; }));
  await page.route('**/v1/shortcodes/lint', (route) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ issues: [{ start: 0, end: 3, severity: 'error', message: 'Broken shortcode' }] }) }));
  let releasePost!: () => void;
  const heldPost = new Promise<void>((resolve) => { releasePost = resolve; });
  await page.route('**/v1/category', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    posts++;
    await heldPost;
    await route.continue();
  });
  await page.goto('/category/new');
  await page.locator('#template-editor-form input[name="name"]').fill(`Guard Lint ${Date.now()}`);
  await page.locator('details[data-template-cluster="CustomHeader"] > summary').click();
  const editor = page.locator('details[data-template-cluster="CustomHeader"] .cm-content').first();
  await editor.click();
  await page.keyboard.type('[meta');
  await expect(page.locator('details[data-template-cluster="CustomHeader"] .cm-lint-marker-error').first()).toBeVisible({ timeout: 10000 });

  const dialog = (text: string) => page.getByRole('alertdialog').or(page.getByRole('dialog')).filter({ hasText: text });
  const formSave = page.locator('#template-editor-form').getByRole('button', { name: 'Save', exact: true });

  // While templates generate: "Save without it", then keep the lint issues for now.
  await startGeneration(page);
  await expect.poll(() => page.evaluate(() => (window as any).Alpine.store('templateEditor').running)).toBe(true);
  await formSave.click();
  await dialog('still being generated').getByRole('button', { name: 'Save without it' }).click();
  await dialog('may break rendering').getByRole('button', { name: 'Cancel' }).click();
  expect(posts).toBe(0);

  // The run becomes a draft: a new question.
  releaseRun();
  await expect(page.getByTestId('template-bundle-review')).toBeVisible({ timeout: 10000 });
  // The end-of-run notice sits over the form's own Save; the nav Save is the same submit.
  await page.getByTestId('template-editor-nav').getByRole('button', { name: 'Save', exact: true }).click();
  await dialog('not applied').getByRole('button', { name: 'Save without it' }).click();
  await dialog('may break rendering').getByRole('button', { name: 'Save anyway' }).click({ noWaitAfter: true });
  await expect.poll(() => posts).toBe(1);
  releasePost();
});

// The answer was about the run; a draft that arrived while the dialog was open
// is a new question.
test('a run that becomes a draft while the dialog is open asks again about the draft', async ({ page }) => {
  let posts = 0;
  let releaseRun!: () => void;
  await stubBundle(page, new Promise<void>((resolve) => { releaseRun = resolve; }));
  await page.route('**/v1/category', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    posts++;
    await route.abort('aborted');
  });
  await page.goto('/category/new');
  await page.locator('#template-editor-form input[name="name"]').fill(`Guard Turn ${Date.now()}`);
  await startGeneration(page);
  await expect.poll(() => page.evaluate(() => (window as any).Alpine.store('templateEditor').running)).toBe(true);
  const dialog = (text: string) => page.getByRole('alertdialog').or(page.getByRole('dialog')).filter({ hasText: text });
  await page.getByTestId('template-editor-nav').getByRole('button', { name: 'Save', exact: true }).click();
  await expect(dialog('still being generated')).toBeVisible();
  releaseRun();
  await expect.poll(() => page.evaluate(() => (window as any).Alpine.store('templateEditor').pending)).toBe(true);
  await dialog('still being generated').getByRole('button', { name: 'Save without it' }).click();
  await expect(dialog('not applied')).toBeVisible();
  expect(posts).toBe(0);
});

// On a narrow screen the nav's Save sits in a collapsed "On this page"; an Enter
// in a field names it as the submitter, but it cannot take focus back.
test('Keep reviewing returns focus to the field when the pressed Save is hidden', async ({ page }) => {
  await stubBundle(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/category/new');
  const name = page.locator('#template-editor-form input[name="name"]');
  await name.fill(`Guard Narrow ${Date.now()}`);
  await startGeneration(page);
  await expect(page.getByTestId('template-bundle-review')).toBeVisible({ timeout: 10000 });
  await name.focus();
  await page.keyboard.press('Enter');
  const dialog = page.getByRole('alertdialog').or(page.getByRole('dialog')).filter({ hasText: 'not applied' });
  await dialog.getByRole('button', { name: 'Keep reviewing' }).click();
  await expect(dialog).toBeHidden();
  await expect(name).toBeFocused();
});
