/**
 * The category, resource category and note type editors share one page skeleton:
 * five sections (each an h2 named by aria-labelledby), an "On this page" nav in
 * the layout's sidebar with a Save that follows the form's revision lock, and a
 * line that shows while a generated draft is pending.
 */
import type { Page, Route } from '@playwright/test';
import { test, expect } from '../fixtures/base.fixture';

const SECTIONS = [
  { id: 'editor-details', name: 'Details' },
  { id: 'editor-start', name: 'Reuse a template' },
  { id: 'editor-templates', name: 'Templates' },
  { id: 'editor-metadata', name: 'Metadata' },
  { id: 'editor-layout', name: 'Section visibility' },
];

const NEW_PAGES = ['/category/new', '/resourceCategory/new', '/noteType/new'];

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

async function stubBundle(page: Page, reply: Record<string, unknown>) {
  await page.route('**/v1/category/generateTemplate', async (route: Route) => {
    const body = JSON.stringify(route.request().postDataJSON()?.dryRun ? stubDisclosure : { target: 'bundle', valid: true, explanation: 'x', ...reply });
    await route.fulfill({ status: 200, contentType: 'application/json', body });
  });
}

async function expectSkeleton(page: Page) {
  const form = page.locator('#template-editor-form');
  await expect(form).toHaveCount(1);
  let previous = -1;
  for (const s of SECTIONS) {
    const section = form.locator(`section#${s.id}`);
    await expect(section, `${s.id} is a section inside the form`).toHaveCount(1);
    const labelledby = await section.getAttribute('aria-labelledby');
    expect(labelledby, `${s.id} aria-labelledby`).toBeTruthy();
    const h2 = section.locator(`h2#${labelledby}`);
    await expect(h2).toHaveText(s.name);
    await expect(h2).toHaveAttribute('tabindex', '-1');
    const index = await section.evaluate((el) => Array.from(el.closest('form')!.querySelectorAll('section[id^="editor-"]')).indexOf(el));
    expect(index, `${s.id} comes after the previous section`).toBeGreaterThan(previous);
    previous = index;
  }
  // The inner schema row keeps its inputs; the id moved onto the section.
  await expect(page.locator('#editor-metadata')).toHaveCount(1);
  // No heading level is skipped inside the form: h2 sections, h3 and below within.
  expect(await form.locator('h1').count()).toBe(0);
}

for (const path of NEW_PAGES) {
  test(`${path}: five sections in order, each an h2 named by aria-labelledby`, async ({ page }) => {
    await page.goto(path);
    await expectSkeleton(page);
  });
}

test('an edit page has the same skeleton', async ({ page, apiClient }) => {
  const cat = await apiClient.createCategory(`Nav Skeleton ${Date.now()}`);
  await page.goto(`/category/edit?id=${cat.ID}`);
  await expectSkeleton(page);
});

test('resource categories keep Auto-Detect Rules in Details', async ({ page }) => {
  await page.goto('/resourceCategory/new');
  await expect(page.locator('#editor-details textarea[name="AutoDetectRules"]')).toHaveCount(1);
  await expect(page.locator('#editor-metadata textarea[name="AutoDetectRules"]')).toHaveCount(0);
});

for (const path of NEW_PAGES) {
  test(`${path}: the nav links point at the sections and the generator`, async ({ page }) => {
    await page.goto(path);
    const nav = page.getByRole('navigation', { name: 'On this page' });
    await expect(nav).toBeVisible();
    for (const s of SECTIONS) {
      await expect(nav.getByRole('link', { name: s.name, exact: true })).toHaveAttribute('href', `#${s.id}`);
    }
    await expect(nav.getByRole('link', { name: 'Generate with AI' })).toHaveAttribute('href', '#editor-generate');
    await expect(page.getByRole('link', { name: 'Skip to the editor' })).toHaveAttribute('href', '#editor-details-h');
    await expect(page.locator('#sidebar-disclosure > summary')).toHaveText('On this page');
  });
}

test('clicking a nav link moves focus to the heading and marks it current', async ({ page }) => {
  await page.goto('/category/new');
  const nav = page.getByRole('navigation', { name: 'On this page' });
  await nav.getByRole('link', { name: 'Section visibility' }).click();
  await expect(page.locator('#editor-layout h2')).toBeFocused();
  await expect(nav.getByRole('link', { name: 'Section visibility' })).toHaveAttribute('aria-current', 'location');
  await expect(nav.locator('[aria-current="location"]')).toHaveCount(1);

  await nav.getByRole('link', { name: 'Generate with AI' }).click();
  await expect(page.locator('#editor-generate')).toBeFocused();
});

test('on load the first section is current, and scrolling marks the section filling the screen', async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 1000 });
  await page.goto('/category/new');
  const nav = page.getByRole('navigation', { name: 'On this page' });
  await expect(nav.getByRole('link', { name: 'Details', exact: true })).toHaveAttribute('aria-current', 'location');
  await expect(nav.locator('[aria-current="location"]')).toHaveCount(1);

  // Scroll by hand so the Templates heading sits near the top of the screen.
  await page.mouse.move(400, 500);
  const top = await page.locator('#editor-templates').evaluate((el) => el.getBoundingClientRect().top + window.scrollY);
  await page.mouse.wheel(0, top - 120 - (await page.evaluate(() => window.scrollY)));
  await expect(nav.getByRole('link', { name: 'Templates', exact: true })).toHaveAttribute('aria-current', 'location');
  await expect(nav.locator('[aria-current="location"]')).toHaveCount(1);
});

test('Back after two nav jumps marks the section it returns to', async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 1000 });
  await page.goto('/category/new');
  const nav = page.getByRole('navigation', { name: 'On this page' });
  await nav.getByRole('link', { name: 'Details', exact: true }).click();
  await nav.getByRole('link', { name: 'Metadata', exact: true }).click();
  await expect(nav.getByRole('link', { name: 'Metadata', exact: true })).toHaveAttribute('aria-current', 'location');
  await page.goBack();
  await expect(page).toHaveURL(/#editor-details$/);
  await expect(nav.getByRole('link', { name: 'Details', exact: true })).toHaveAttribute('aria-current', 'location');
  await expect(nav.locator('[aria-current="location"]')).toHaveCount(1);
});

test('the nav Save submits the form and creates the category', async ({ page }) => {
  const name = `Nav Save ${Date.now()}`;
  await page.goto('/category/new');
  await page.locator('input[name="name"]').fill(name);
  const save = page.getByRole('navigation', { name: 'On this page' }).locator('xpath=..').getByRole('button', { name: 'Save' });
  await expect(save).toHaveAttribute('form', 'template-editor-form');
  await expect(save).toBeEnabled();
  await save.click();
  await expect(page).toHaveURL(/\/category\?id=\d+/);
  await expect(page.getByRole('heading', { level: 1 })).toContainText(name);
});

test('the nav Save is disabled while a revision load locks the form', async ({ page, apiClient }) => {
  const cat = await apiClient.createCategory(`Nav Lock ${Date.now()}`);
  let release!: () => void;
  const gate = new Promise<void>((resolve) => { release = resolve; });
  await page.route(`**/v1/category/revisions/1?id=${cat.ID}`, async (route) => {
    await gate;
    await route.continue();
  });
  await page.goto(`/category/edit?id=${cat.ID}&loadRevision=1`);
  await expect(page.locator('form[data-revision-locked]')).toHaveCount(1);
  const save = page.locator('button[type="submit"][form="template-editor-form"]');
  await expect(save).toBeDisabled();
  release();
  await expect(page.getByTestId('revision-load-notice')).toContainText('Loaded revision #1');
  await expect(save).toBeEnabled();
});

test('the draft line appears while a generated draft is pending and links to the review', async ({ page, apiClient }) => {
  const cat = await apiClient.createCategory(`Nav Draft ${Date.now()}`);
  await apiClient.createGroup({ name: `Nav Draft Group ${Date.now()}`, categoryId: cat.ID });
  await stubBundle(page, { slots: { CustomHeader: '<h1>Card</h1>', CustomHeaderCSS: 'h1 { color: red; }' } });
  await page.goto(`/category/edit?id=${cat.ID}`);
  const status = page.locator('#sidebar-disclosure [role="status"]');
  await expect(status).toBeEmpty();
  await page.getByTestId('template-bundle-generate-prompt').fill('a card');
  await page.getByTestId('template-bundle-generate-button').click();
  await page.getByTestId('generation-disclosure-send').click();
  await expect(page.getByTestId('template-bundle-review')).toBeVisible({ timeout: 10000 });
  const link = status.getByRole('link', { name: 'Generated draft not applied' });
  await expect(link).toHaveAttribute('href', '#tb-review-heading');
  await link.click();
  await expect(page.locator('#tb-review-heading')).toBeInViewport();
});

test.describe('at 390px', () => {
  test.use({ viewport: { width: 390, height: 844 } });
  test('the sidebar disclosure is closed and the form still ends with Save', async ({ page }) => {
    await page.goto('/category/new');
    await expect(page.locator('#sidebar-disclosure')).not.toHaveAttribute('open', '');
    await expect(page.locator('#template-editor-form').getByRole('button', { name: 'Save', exact: true })).toHaveCount(1);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  });
});
