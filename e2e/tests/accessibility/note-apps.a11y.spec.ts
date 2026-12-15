import AxeBuilder from '@axe-core/playwright';
import { request as playwrightRequest, type Page } from '@playwright/test';
import { test, expect, createSharedApp, createEntriesGroup, seedApp, rsvpGrant, RSVP_HTML } from '../../fixtures/note-app.fixture';
import { WCAG_AA_TAGS } from '../../helpers/accessibility/axe-helper';

// Accessibility of a note app on a share page, beyond the states share-page.a11y.spec.ts
// scans: zoom, blocked cookies, the write-timeout message and two apps that share a
// title. The owner Exposure panel and the entries dialog are scanned in
// note-apps-owner.spec.ts and note-apps-entries.spec.ts; the frame canary is in
// note-apps-frame.spec.ts (docs/plans/2026-12-14-note-apps.md, criterion 3).

const violations = async (page: Page) => {
  const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).analyze();
  return results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => (n.target as string[]).join(' ')).join(' | ')}`);
};

const rsvp = async (appServer: Parameters<typeof createSharedApp>[0], title = 'RSVP') => {
  const group = await createEntriesGroup(appServer, 'A11y entries');
  return createSharedApp(appServer, { title, html: RSVP_HTML, grants: [rsvpGrant(group.ID)] });
};

test('a canary frame reports its unlabelled input, with a target that starts at the iframe', async ({ page, appServer }) => {
  const canary = await createSharedApp(appServer, {
    title: 'Canary',
    html: `<p>canary</p><script>var i = document.createElement('input'); i.type = 'text'; document.getElementById('app').appendChild(i);</script>`,
  });
  await page.goto(canary.shareUrl);
  await expect(page.frameLocator('iframe[title="Canary"]').locator('input')).toHaveCount(1);
  const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).analyze();
  const label = results.violations.find((v) => v.id === 'label');
  expect(label).toBeTruthy();
  expect(label!.nodes.some((n) => String((n.target as string[])[0]).startsWith('iframe') && (n.target as string[]).length > 1)).toBe(true);
});

test('at 200% zoom the frame resizes, nothing is cut off, and axe finds nothing', async ({ browser, appServer }) => {
  // 200% zoom of a 1280x800 window is a 640x400 CSS viewport at twice the density.
  const context = await browser.newContext({ viewport: { width: 640, height: 400 }, deviceScaleFactor: 2 });
  const page = await context.newPage();
  const app = await rsvp(appServer);
  await page.goto(app.shareUrl);
  const frame = page.frameLocator('iframe[title="RSVP"]');
  await expect(frame.getByLabel('Your name')).toBeVisible();
  await expect(page.locator('[data-app-status]')).toHaveText('');

  const fit = async () => page.evaluate(() => {
    const el = document.querySelector('iframe[title="RSVP"]') as HTMLIFrameElement;
    const inner = el.contentDocument; // null: the frame has an opaque origin
    return { frameW: el.getBoundingClientRect().width, frameH: el.getBoundingClientRect().height, inner: !!inner,
      pageOverflow: document.documentElement.scrollWidth > document.documentElement.clientWidth };
  });
  const before = await fit();
  expect(before.pageOverflow).toBe(false);
  expect(before.frameW).toBeLessThanOrEqual(640);

  // The frame's own content fits the frame: its document is as tall as the frame
  // the host sized for it, and it does not scroll sideways.
  const inner = page.frames().find((f) => f.url().includes('/frame'))!;
  await expect.poll(async () => {
    const m = await inner.evaluate(() => ({ h: document.documentElement.scrollHeight, w: document.documentElement.scrollWidth, cw: document.documentElement.clientWidth }));
    const outer = (await fit()).frameH;
    return m.w <= m.cw && outer >= m.h - 1;
  }).toBe(true);

  // The submit button stays reachable: it can be scrolled to and clicked.
  await frame.getByLabel('Your name').fill('Zoomed Zed');
  await frame.getByRole('button', { name: 'Send RSVP' }).click();
  await expect(frame.locator('#status')).toHaveText('Thanks, Zoomed Zed. Your RSVP is saved.');
  expect(await violations(page)).toEqual([]);
  await context.close();
});

test('with cookies blocked the app still works and the page scans clean', async ({ page, appServer }) => {
  const app = await rsvp(appServer);
  // The host never gets a cookie back: strip Set-Cookie from the page and the calls.
  const strip = async (route: import('@playwright/test').Route) => {
    // A separate request context, so the stripped cookie does not land in the
    // browser context's jar through route.fetch.
    const api = await playwrightRequest.newContext();
    const response = await api.fetch(route.request());
    const body = await response.body();
    await api.dispose();
    const headers = { ...response.headers() };
    delete headers['set-cookie'];
    await route.fulfill({ status: response.status(), headers, body });
  };
  await page.route(`**/s/${app.token}`, strip);
  await page.route('**/call', strip);
  await page.context().clearCookies();
  await page.goto(app.shareUrl);
  const frame = page.frameLocator('iframe[title="RSVP"]');
  await expect(frame.getByLabel('Your name')).toBeVisible();
  await frame.getByLabel('Your name').fill('No Cookie');
  await frame.getByRole('button', { name: 'Send RSVP' }).click();
  await expect(frame.locator('#status')).toHaveText('Thanks, No Cookie. Your RSVP is saved.');
  expect(await page.context().cookies()).toEqual([]);
  // A blocked cookie means the visitor cannot edit later; the page does not claim otherwise.
  const inner = page.frames().find((f) => f.url().includes('/frame'))!;
  const info = await inner.evaluate(() => (window as any).mah.info());
  expect(info.visitorKnown).toBe(false);
  expect(await violations(page)).toEqual([]);
});

test('a write that gets no answer shows the "couldn\'t confirm" message in the app, with no violations', async ({ page, appServer }) => {
  const app = await rsvp(appServer);
  await page.clock.install();
  await page.goto(app.shareUrl);
  const frame = page.frameLocator('iframe[title="RSVP"]');
  await expect(frame.getByLabel('Your name')).toBeVisible();
  // The call never returns: the host gives up after its own timeout.
  let asked!: () => void;
  const reached = new Promise<void>((r) => { asked = r; });
  await page.route('**/call', () => { asked(); /* never answered */ });
  await frame.getByLabel('Your name').fill('Slow Sam');
  await frame.getByRole('button', { name: 'Send RSVP' }).click();
  await reached;
  // The host arms its 12 s timer before it sends, so the request reaching the route
  // means the timer exists on the fake clock.
  await page.clock.fastForward(13000);
  const text = "We couldn't confirm this was saved. Check before trying again.";
  await expect(frame.locator('#status')).toHaveText(text);
  expect(await violations(page)).toEqual([]);
});

test('two apps with the same title get distinct frame titles and landmarks', async ({ page, appServer }) => {
  const group = await createEntriesGroup(appServer, 'Twin entries');
  const first = await createSharedApp(appServer, { title: 'Twin', html: RSVP_HTML, grants: [rsvpGrant(group.ID)] });
  const second = await appServer.api.createBlock(first.noteId, 'app', 'b', { title: 'Twin', html: '<p>The second app</p>' });
  await seedApp(appServer, second.id, { publish: true, grants: [] });
  await page.goto(first.shareUrl);
  await expect(page.locator('iframe')).toHaveCount(2);
  await expect(page.frameLocator('iframe').first().getByLabel('Your name')).toBeVisible();
  const titles = await page.locator('iframe').evaluateAll((els) => els.map((e) => e.getAttribute('title')));
  expect(new Set(titles).size).toBe(2);
  const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).analyze();
  expect(results.violations.map((v) => v.id)).toEqual([]);
  for (const rule of ['landmark-unique', 'frame-title-unique']) {
    const ran = results.passes.concat(results.incomplete).some((r) => r.id === rule) || results.inapplicable.some((r) => r.id === rule);
    expect(ran, `${rule} must have been evaluated`).toBe(true);
  }
});
