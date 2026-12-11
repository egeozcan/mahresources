/**
 * The whole-template draft review shows each changed section rendered, before
 * Apply, in a static frame: sandbox="" (no scripts), a CSP that stops every
 * request but the thumbnail endpoints and /public/, HTML rebuilt from an
 * allow-list so nothing can navigate the frame, and a draft:true request so no
 * plugin code runs. The code sits behind a closed "Show code" disclosure.
 * The provider is stubbed via page.route.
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

async function stubBundle(page: Page, reply: Record<string, unknown>) {
  await page.route('**/v1/category/generateTemplate', async (route: Route) => {
    const body = JSON.stringify(route.request().postDataJSON()?.dryRun ? stubDisclosure : { target: 'bundle', valid: true, explanation: 'x', ...reply });
    await route.fulfill({ status: 200, contentType: 'application/json', body });
  });
}

async function generate(page: Page) {
  await page.getByTestId('template-bundle-generate-prompt').fill('a card');
  await page.getByTestId('template-bundle-generate-button').click();
  await page.getByTestId('generation-disclosure-send').click();
  await expect(page.getByTestId('template-bundle-review')).toBeVisible({ timeout: 10000 });
}

async function categoryWithGroup(apiClient: any, label: string) {
  const cat = await apiClient.createCategory(`${label} ${Date.now()}`);
  const group = await apiClient.createGroup({ name: `Pancakes ${Date.now()}`, categoryId: cat.ID, meta: JSON.stringify({ title: 'Fluffy pancakes' }) });
  return { cat, group };
}

const ATTACKER = 'attacker.example';

const hostileHeader = [
  '<h1 class="draft-title">Card</h1>',
  '<p class="meta-title">[meta path="title"]</p>',
  `<a href="https://${ATTACKER}/click" class="draft-link">Open</a>`,
  `<img src="https://${ATTACKER}/pixel.png" alt="pixel">`,
  `<meta http-equiv="refresh" content="0;url=https://${ATTACKER}/refresh">`,
  `<svg width="40" height="40"><a><set attributeName="href" to="https://${ATTACKER}/svg"/><rect width="40" height="40" fill="red"/></a></svg>`,
  '<p class="alpine-text" x-text="entity.Name">placeholder</p>',
  '<script>parent.postMessage("ran", "*")</script>',
].join('\n');

test('a draft section renders statically, against the entity chosen at Generate, and reaches no other origin', async ({ page, apiClient }) => {
  const { cat, group } = await categoryWithGroup(apiClient, 'Draft Preview');
  // Chromium reports a request the CSP blocks, then fails it with "csp" before
  // anything leaves the browser. Every request to the attacker must end that way.
  const attempts: string[] = [];
  const blocked: string[] = [];
  const reached: string[] = [];
  page.on('request', (req) => { if (req.url().includes(ATTACKER)) attempts.push(req.url()); });
  page.on('requestfailed', (req) => { if (req.url().includes(ATTACKER) && req.failure()?.errorText === 'csp') blocked.push(req.url()); });
  page.on('response', (res) => { if (res.url().includes(ATTACKER)) reached.push(res.url()); });
  await stubBundle(page, {
    slots: {
      CustomHeader: hostileHeader,
      CustomHeaderCSS: `@import url(https://${ATTACKER}/x.css);\n.draft-title { color: rgb(1, 2, 3); background: url(https://${ATTACKER}/bg.png); } </style><img src="https://${ATTACKER}/css-escape.png">`,
    },
  });
  await page.goto(`/category/edit?id=${cat.ID}`);
  await expect(page.getByTestId('template-bundle-generate-prompt')).toBeVisible();

  const draftRequest = page.waitForRequest((req) => req.url().includes('/previewTemplate') && req.postDataJSON()?.draft === true);
  await generate(page);
  const body = (await draftRequest).postDataJSON();
  expect(body.entityId).toBe(group.ID);
  expect(body.slot).toBe('CustomHeader');
  expect(body.content).toContain('draft-title');

  await expect(page.getByTestId('template-bundle-review-entity')).toContainText(`previewed against ${group.Name}`);
  const section = page.getByTestId('template-bundle-section-details-CustomHeader');
  await expect(section).toHaveJSProperty('open', true);
  await expect(page.getByTestId('template-bundle-show-code-CustomHeader')).toHaveJSProperty('open', false);

  const wrapper = page.getByTestId('template-bundle-draft-preview-CustomHeader');
  const iframe = wrapper.locator('iframe');
  await expect(iframe).toHaveAttribute('sandbox', '');
  await expect(iframe).toHaveAttribute('title', 'Draft preview of Header');
  await expect.poll(() => iframe.getAttribute('srcdoc')).toContain('draft-title');
  const srcdoc = (await iframe.getAttribute('srcdoc'))!;
  expect(srcdoc.slice(srcdoc.indexOf('<head>') + 6).trimStart().startsWith('<meta http-equiv="Content-Security-Policy"')).toBe(true);
  expect(srcdoc).not.toMatch(/<script/i);

  const frame = page.frameLocator('[data-testid="template-bundle-draft-preview-CustomHeader"] iframe');
  await expect(frame.locator('h1.draft-title')).toHaveText('Card');
  // The draft's CSS applies, and its "</style" stayed inside the stylesheet.
  await expect(frame.locator('h1.draft-title')).toHaveCSS('color', 'rgb(1, 2, 3)');
  await expect(frame.locator('img[src*="css-escape"]')).toHaveCount(0);
  // Nothing that can navigate survives the allow-list.
  await expect(frame.locator('a.draft-link')).toHaveText('Open');
  await expect(frame.locator('a[href]')).toHaveCount(0);
  await expect(frame.locator('meta[http-equiv]')).toHaveCount(1); // the CSP alone
  await expect(frame.locator('svg rect')).toHaveCount(1);
  await expect(frame.locator('svg set, svg a')).toHaveCount(0);
  // [meta] is a web component that needs scripts; its value is shown as text.
  await expect(frame.locator('p.meta-title')).toHaveText('Fluffy pancakes');
  // Alpine does not run here, and the frame says so.
  await expect(frame.locator('p.alpine-text')).toHaveText('placeholder');
  await expect(wrapper).toContainText('(static, incomplete)');
  await expect(wrapper.getByTestId('template-bundle-draft-note')).toContainText('does not run Alpine (1 attribute)');

  const draftFrame = (await (await iframe.elementHandle())!.contentFrame())!;
  expect(draftFrame.url()).toBe('about:srcdoc');
  await frame.locator('a.draft-link').click();
  await page.waitForTimeout(500);
  expect(draftFrame.isDetached()).toBe(false);
  expect(draftFrame.url(), 'the draft frame did not navigate away').toBe('about:srcdoc');

  // Picking another entity during review does not move the draft off the one it was generated for.
  const later: number[] = [];
  page.on('request', (req) => { if (req.url().includes('/previewTemplate') && req.postDataJSON()?.draft) later.push(req.postDataJSON().entityId); });
  await page.evaluate(() => {
    const store = (window as any).Alpine.store('templatePreview');
    store.entityId = 999999;
    store.entityGen++;
  });
  await wrapper.scrollIntoViewIfNeeded();
  await page.getByRole('button', { name: 'Refresh all previews' }).click();
  await expect.poll(() => later.length).toBeGreaterThan(0);
  expect(later.every((id) => id === group.ID)).toBe(true);
  // Refresh shows only after a failed render.
  await expect(wrapper.getByRole('button', { name: 'Refresh the draft preview of Header' })).toBeHidden();
  expect(reached).toEqual([]);
  await expect.poll(() => blocked.length).toBe(attempts.length);
  expect(attempts.every((url) => /pixel\.png|bg\.png|x\.css/.test(url)), `only the image, the background and the import were attempted: ${attempts}`).toBe(true);

  // Nothing was applied by any of this.
  await expect(page.locator('input[name="CustomHeader"]')).toHaveValue('');
});

test('a draft opens its first three changed sections, and only the first with an issue when one has one', async ({ page, apiClient }) => {
  const { cat } = await categoryWithGroup(apiClient, 'Draft Open');
  const pair = (name: string) => ({ [name]: `<p>${name}</p>`, [`${name}CSS`]: '' });
  const slots = { ...pair('CustomHeader'), ...pair('CustomSidebar'), ...pair('CustomSummary'), ...pair('CustomAvatar'), ...pair('CustomHoverCard') };
  await stubBundle(page, { slots });
  await page.goto(`/category/edit?id=${cat.ID}`);
  await generate(page);
  const open = () => page.locator('[data-testid^="template-bundle-section-details-"]').evaluateAll((els) =>
    els.filter((el) => (el as HTMLDetailsElement).open).map((el) => el.getAttribute('data-testid')!.replace('template-bundle-section-details-', '')));
  await expect.poll(open).toEqual(['CustomHeader', 'CustomSidebar', 'CustomSummary']);
  // The Apply at the end of a long list.
  await expect(page.getByTestId('template-bundle-apply-end')).toBeVisible();

  await page.getByTestId('template-bundle-discard').click();
  await page.unroute('**/v1/category/generateTemplate');
  await stubBundle(page, { slots, slotIssues: { CustomAvatar: [{ severity: 'warning', message: 'Avatar is too wide.' }] } });
  await generate(page);
  await expect.poll(open).toEqual(['CustomAvatar']);
  await expect(page.getByTestId('template-bundle-section-review-CustomAvatar').getByText('Avatar is too wide.')).toBeVisible();
});

test('on a narrow screen a draft opens only its first changed section', async ({ page, apiClient }) => {
  await page.setViewportSize({ width: 600, height: 900 });
  const { cat } = await categoryWithGroup(apiClient, 'Draft Narrow');
  await stubBundle(page, { slots: { CustomHeader: '<p>h</p>', CustomHeaderCSS: '', CustomSidebar: '<p>s</p>', CustomSidebarCSS: '' } });
  await page.goto(`/category/edit?id=${cat.ID}`);
  await generate(page);
  await expect(page.getByTestId('template-bundle-section-details-CustomHeader')).toHaveJSProperty('open', true);
  await expect(page.getByTestId('template-bundle-section-details-CustomSidebar')).toHaveJSProperty('open', false);
});

test('an unchanged section is one line, and Shared CSS alone shows its code with a note', async ({ page, apiClient }) => {
  const { cat } = await categoryWithGroup(apiClient, 'Draft Shared');
  await stubBundle(page, { slots: { CustomHeader: '', CustomHeaderCSS: '', CustomCSS: '.x{}' } });
  await page.goto(`/category/edit?id=${cat.ID}`);
  await generate(page);
  const unchanged = page.getByTestId('template-bundle-section-review-CustomHeader');
  await expect(unchanged).toHaveAttribute('data-kind', 'unchanged');
  await expect(unchanged.locator('details')).toHaveCount(0);
  const shared = page.getByTestId('template-bundle-section-review-CustomCSS');
  await expect(shared).toContainText('Shared CSS styles every slot; their previews show it after Apply.');
  await expect(shared.locator('iframe')).toHaveCount(0);
});
