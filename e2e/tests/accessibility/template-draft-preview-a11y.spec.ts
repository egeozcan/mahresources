/**
 * Accessibility of the whole-template draft review: sections as disclosures,
 * a static preview frame per changed section, and "Show code" open.
 */
import type { Page, Route } from '@playwright/test';
import { test, expect } from '../../fixtures/a11y.fixture';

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

// The draft frames are sandbox="" with no scripts, so axe cannot run inside
// them (it waits on each frame until the test times out). What they hold is
// the author's own draft, not the app; the frame element itself (its title,
// its focus ring) is still checked as part of the page.
const draftFrames = { exclude: ['[data-testid^="template-bundle-draft-preview-"] iframe'] };

async function stubBundle(page: Page, header = '<h1>Card</h1><p x-show="open">More</p>') {
  await page.route('**/v1/category/generateTemplate', async (route: Route) => {
    const reply = {
      target: 'bundle', valid: true, explanation: 'A card.',
      slots: {
        CustomHeader: header, CustomHeaderCSS: 'h1{color:#7c2d12}',
        CustomSummary: '<span>Summary</span>', CustomSummaryCSS: '',
        CustomSidebar: '', CustomSidebarCSS: '',
        CustomCSS: '.card{padding:1rem}',
      },
    };
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(route.request().postDataJSON()?.dryRun ? stubDisclosure : reply) });
  });
}

test('the draft review with previews and code open has no violations', async ({ page, apiClient, checkA11y }) => {
  const cat = await apiClient.createCategory(`Draft A11y ${Date.now()}`);
  await apiClient.createGroup({ name: `Draft A11y group ${Date.now()}`, categoryId: cat.ID });
  await stubBundle(page);
  await page.goto(`/category/edit?id=${cat.ID}`);
  await page.getByTestId('template-bundle-generate-prompt').fill('a card');
  await page.getByTestId('template-bundle-generate-button').click();
  await page.getByTestId('generation-disclosure-send').click();
  const review = page.getByTestId('template-bundle-review');
  await expect(review).toBeVisible({ timeout: 10000 });
  const frame = page.frameLocator('[data-testid="template-bundle-draft-preview-CustomHeader"] iframe');
  await expect(frame.locator('h1')).toHaveText('Card');
  await checkA11y(draftFrames);

  // Every disclosure open, code included.
  await page.locator('[data-testid^="template-bundle-show-code-"] > summary').evaluateAll((summaries) => summaries.forEach((s) => (s.parentElement as HTMLDetailsElement).open = true));
  await page.locator('[data-testid^="template-bundle-section-details-"]').evaluateAll((all) => all.forEach((d) => (d as HTMLDetailsElement).open = true));
  await page.evaluate(() => window.scrollTo(0, 0));
  await checkA11y(draftFrames);
});

test('the draft preview frame is one Tab stop between its Taller button and Show code', async ({ page, apiClient }) => {
  const cat = await apiClient.createCategory(`Draft Tab ${Date.now()}`);
  await apiClient.createGroup({ name: `Draft Tab group ${Date.now()}`, categoryId: cat.ID });
  await stubBundle(page);
  await page.goto(`/category/edit?id=${cat.ID}`);
  await page.getByTestId('template-bundle-generate-prompt').fill('a card');
  await page.getByTestId('template-bundle-generate-button').click();
  await page.getByTestId('generation-disclosure-send').click();
  await expect(page.getByTestId('template-bundle-review')).toBeVisible({ timeout: 10000 });
  const frame = page.frameLocator('[data-testid="template-bundle-draft-preview-CustomHeader"] iframe');
  await expect(frame.locator('h1')).toHaveText('Card');

  await page.getByTestId('template-bundle-section-details-CustomHeader').locator('> summary').focus();
  await page.keyboard.press('Tab');
  await expect(page.getByTestId('template-bundle-draft-taller-CustomHeader')).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(page.getByTestId('template-bundle-draft-preview-CustomHeader').locator('iframe')).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(page.getByTestId('template-bundle-show-code-CustomHeader').locator('> summary')).toBeFocused();
});

test('a draft longer than its frame scrolls with the keyboard, with a visible focus ring', async ({ page, apiClient }) => {
  const cat = await apiClient.createCategory(`Draft Scroll ${Date.now()}`);
  await apiClient.createGroup({ name: `Draft Scroll group ${Date.now()}`, categoryId: cat.ID });
  await stubBundle(page, `<div style="position:relative;z-index:50;margin:-1rem;background:#fff"><h1>Card</h1>${'<p>Line</p>'.repeat(60)}</div>`);
  await page.goto(`/category/edit?id=${cat.ID}`);
  await page.getByTestId('template-bundle-generate-prompt').fill('a card');
  await page.getByTestId('template-bundle-generate-button').click();
  await page.getByTestId('generation-disclosure-send').click();
  await expect(page.getByTestId('template-bundle-review')).toBeVisible({ timeout: 10000 });
  const body = page.frameLocator('[data-testid="template-bundle-draft-preview-CustomHeader"] iframe').locator('body');
  await expect(body.locator('h1')).toHaveText('Card');

  await page.getByTestId('template-bundle-draft-taller-CustomHeader').focus();
  await page.keyboard.press('Tab');
  await expect(body).toBeFocused();
  await expect.poll(() => body.evaluate((b) => getComputedStyle(b, '::after').outlineColor)).toBe('rgb(217, 119, 6)');
  // On screen, over a draft that reaches the edge: the left edge of the frame has the ring's color.
  const frame = page.locator('[data-testid="template-bundle-draft-preview-CustomHeader"] iframe');
  const png = (await frame.screenshot()).toString('base64');
  const edge = await page.evaluate(async (data) => {
    const img = new Image();
    img.src = `data:image/png;base64,${data}`;
    await img.decode();
    const ctx = Object.assign(document.createElement('canvas'), { width: img.width, height: img.height }).getContext('2d')!;
    ctx.drawImage(img, 0, 0);
    return [...ctx.getImageData(1, Math.floor(img.height / 3), 1, 1).data].slice(0, 3);
  }, png);
  expect(edge).toEqual([217, 119, 6]);
  await page.keyboard.press('PageDown');
  await expect.poll(() => body.evaluate(() => window.scrollY)).toBeGreaterThan(0);
  await page.keyboard.press('Shift+Tab');
  await expect(page.getByTestId('template-bundle-draft-taller-CustomHeader')).toBeFocused();
});
