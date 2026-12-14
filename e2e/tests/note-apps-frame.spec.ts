import AxeBuilder from '@axe-core/playwright';
import { test, expect, createSharedApp, createEntriesGroup, rsvpGrant, RSVP_HTML } from '../fixtures/note-app.fixture';
import { WCAG_AA_TAGS } from '../helpers/accessibility/axe-helper';

// The sandboxed frame on a share page: it renders under the share page's CSP, the
// bridge round-trips through the host, and axe reaches inside it and reports what it
// finds there (milestone 0(a) of docs/plans/2026-12-14-note-apps.md).

test.describe.configure({ mode: 'serial' });

test('the frame renders under the share CSP and a call round-trips through the host', async ({ page, appServer }) => {
  const group = await createEntriesGroup(appServer, 'Frame entries');
  const app = await createSharedApp(appServer, {
    title: 'Round trip',
    html: `<p id="out">waiting</p><script>
      mah.info().then(function (i) { document.getElementById('out').textContent = 'grants:' + i.grants.map(function (g) { return g.name; }).join(','); });
    </script>`,
    grants: [rsvpGrant(group.ID)],
  });

  const response = await page.goto(app.shareUrl);
  expect(response!.headers()['x-frame-options']).toBe('DENY');
  expect(response!.headers()['content-security-policy']).toContain("frame-ancestors 'none'");

  const frame = page.frameLocator('iframe[title="Round trip"]');
  // The app's own script ran, called the bridge, and the host relayed the answer.
  await expect(frame.locator('#out')).toHaveText('grants:rsvps');
  // The host cleared "Loading app…" once the frame said it was ready.
  await expect(page.locator('[data-app-status]')).toHaveText('');

  // The frame document itself: opaque origin, its own headers.
  const frameResp = await page.request.get(`${appServer.shareURL}/s/${app.token}/app/${app.blockId}/frame`);
  expect(frameResp.headers()['content-security-policy']).toContain('sandbox allow-scripts allow-forms');
  expect(frameResp.headers()['x-frame-options']).toBeUndefined();
  const origin = await page.frames().find((f) => f.url().includes('/frame'))!.evaluate(() => window.origin);
  expect(origin).toBe('null');

  // Nothing the app can do reaches the network: the CSP has connect-src 'none'.
  const blocked = await page.frames().find((f) => f.url().includes('/frame'))!.evaluate(() =>
    fetch('/s/x/app/1/call').then(() => 'reached', () => 'blocked'));
  expect(blocked).toBe('blocked');
});

test('axe scans inside the frame and reports an unlabelled input it holds', async ({ page, appServer }) => {
  // The input is built by script: static lint would refuse it at save, and the
  // runtime check is what reports controls like this.
  const canary = await createSharedApp(appServer, {
    title: 'Canary',
    html: `<p>canary</p><script>
      var i = document.createElement('input'); i.type = 'text'; document.getElementById('app').appendChild(i);
    </script>`,
  });
  await page.goto(canary.shareUrl);
  await expect(page.frameLocator('iframe[title="Canary"]').locator('input')).toHaveCount(1);
  const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).analyze();
  const label = results.violations.find((v) => v.id === 'label');
  expect(label, 'axe must report the unlabelled input inside the sandboxed frame').toBeTruthy();
  expect(label!.nodes.some((n) => (n.target as string[])[0] === 'iframe' && (n.target as string[]).includes('input'))).toBe(true);
});

test('a real app has no violations, and axe did look inside its frame', async ({ page, appServer }) => {
  const group = await createEntriesGroup(appServer, 'Axe entries');
  const app = await createSharedApp(appServer, { title: 'RSVP', html: RSVP_HTML, grants: [rsvpGrant(group.ID)] });
  await page.goto(app.shareUrl);
  await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
  await expect(page.locator('[data-app-status]')).toHaveText('');

  const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).analyze();
  expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => (n.target as string[]).join(' ')).join(' | ')}`)).toEqual([]);
  const inFrame = results.passes.some((p) => p.nodes.some((n) => (n.target as string[])[0] === 'iframe' && (n.target as string[]).length > 1));
  expect(inFrame, 'at least one passing check must target an element inside the iframe').toBe(true);
});
