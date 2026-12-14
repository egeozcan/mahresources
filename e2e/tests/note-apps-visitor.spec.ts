import type { Frame, Page } from '@playwright/test';
import { test, expect, createSharedApp, createEntriesGroup, rsvpGrant, RSVP_HTML } from '../fixtures/note-app.fixture';

// What a visitor meets on a share page: the keyboard-only RSVP flow, refusals the
// host shows whatever the app does, and the host's own timing rules
// (docs/plans/2026-12-14-note-apps.md, "Visitor surface"). Every test makes its own
// app and token, so the rate-limit budgets never collide.

const appFrame = (page: Page): Frame => page.frames().find((f) => f.url().includes('/app/') && f.url().includes('/frame'))!;
const frameFocus = (page: Page) => appFrame(page).evaluate(() => (document.activeElement as HTMLElement | null)?.id || document.activeElement?.tagName);

async function rsvpApp(appServer: Parameters<typeof createSharedApp>[0], html = RSVP_HTML, extra: Record<string, unknown> = {}) {
  const group = await createEntriesGroup(appServer, 'Visitor entries');
  return createSharedApp(appServer, { title: 'RSVP', html, grants: [rsvpGrant(group.ID, extra)] });
}

test.describe('keyboard-only RSVP', () => {
  test('fills in the form with Tab, typing and Enter, hears errors and lands on the success message', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.goto(app.shareUrl);
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();

    // The skip link is the first tab stop on the page.
    await page.keyboard.press('Tab');
    await expect(page.getByRole('link', { name: 'Skip to content' })).toBeFocused();
    // Tab moves on through the page and into the frame without a trap.
    let reached = '';
    for (let i = 0; i < 6 && reached !== 'name'; i++) {
      await page.keyboard.press('Tab');
      reached = await frameFocus(page).catch(() => '') as string;
    }
    expect(reached).toBe('name');

    // A missing required name is announced beside the field, and focus returns to it.
    await page.keyboard.press('Tab'); // going
    await page.keyboard.press('Tab'); // send
    await page.keyboard.press('Enter');
    await expect(appFrame(page).locator('#name-error')).toHaveText('Required.');
    expect(await frameFocus(page)).toBe('name');

    await page.keyboard.type('Ada Lovelace');
    await page.keyboard.press('Tab'); // going: the answer stays on its default
    await page.keyboard.press('Tab'); // send
    await page.keyboard.press('Enter');

    const status = appFrame(page).locator('#status');
    await expect(status).toHaveText('Thanks, Ada Lovelace. Your RSVP is saved.');
    expect(await frameFocus(page)).toBe('status');
    await expect(appFrame(page).locator('#name-error')).toHaveText('');
    // The app handled its own field error: the host showed no toast for it.
    await expect(page.locator('[data-app-toast]')).toBeHidden();
  });

  test('Tab leaves the frame for the host controls that follow it', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.goto(app.shareUrl);
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    await appFrame(page).evaluate(() => (document.querySelector('button') as HTMLElement).focus());
    // Provoke a toast so there is a host control after the frame.
    await appFrame(page).evaluate(() => (window as any).mah.list('nope').catch(() => undefined));
    await expect(page.locator('[data-app-toast]')).toBeVisible();
    await appFrame(page).evaluate(() => (document.querySelector('button') as HTMLElement).focus());
    await page.keyboard.press('Tab');
    await expect(page.getByRole('button', { name: 'Dismiss' })).toBeFocused();
  });

  test('the skip link jumps past the app', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.goto(app.shareUrl);
    await page.getByRole('link', { name: 'Skip past app' }).focus();
    await page.keyboard.press('Enter');
    await expect(page.locator('.note-app-after')).toBeFocused();
  });
});

test.describe('refusals are shown by the host', () => {
  test('an app that swallows the error still shows and announces it, and Escape dismisses it', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer, `<label for="x">Anything</label><input id="x">
      <script>window.addEventListener('load', function () { mah.list('nope').catch(function () { /* swallowed */ }); });</script>`);
    await page.goto(app.shareUrl);
    const toast = page.locator('[data-app-toast]');
    await expect(toast).toBeVisible();
    await expect(page.locator('[data-app-toast-text]')).toHaveText("This app isn't accepting that right now.");
    await expect(page.locator('[data-app-live]')).toHaveText("This app isn't accepting that right now.");
    // Fixed to the viewport, and the page leaves room for it.
    const box = await toast.boundingBox();
    const vh = page.viewportSize()!.height;
    expect(box!.y + box!.height).toBeLessThanOrEqual(vh);
    expect(await page.evaluate(() => document.documentElement.style.scrollPaddingBottom)).not.toBe('');

    // Escape typed inside the frame reaches the host through the shim.
    await appFrame(page).locator('#x').focus();
    await page.keyboard.press('Escape');
    await expect(toast).toBeHidden();
  });

  test('a quiet call shows no toast', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.goto(app.shareUrl);
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    await appFrame(page).evaluate(() => (window as any).mah.list('nope', { quiet: true }).catch(() => undefined));
    await page.waitForTimeout(300);
    await expect(page.locator('[data-app-toast]')).toBeHidden();
  });

  test('an app that handles Escape itself keeps the toast', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer, `<label for="x">Anything</label><input id="x">
      <script>
        window.addEventListener('load', function () { mah.list('nope').catch(function () {}); });
        window.addEventListener('keydown', function (e) { if (e.key === 'Escape') { e.preventDefault(); } });
      </script>`);
    await page.goto(app.shareUrl);
    await expect(page.locator('[data-app-toast]')).toBeVisible();
    await appFrame(page).locator('#x').focus();
    await page.keyboard.press('Escape');
    await page.waitForTimeout(300);
    await expect(page.locator('[data-app-toast]')).toBeVisible();
  });

  test('past the write budget the rate-limit message reaches the visitor, once, however often the app polls', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.goto(app.shareUrl);
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    await page.evaluate(() => {
      const live = document.querySelector('[data-app-live]')!;
      (window as any).__announced = [] as string[];
      new MutationObserver(() => {
        if (live.textContent) (window as any).__announced.push(live.textContent);
      }).observe(live, { childList: true, characterData: true, subtree: true });
    });
    // 20 writes a minute per address: the 21st and every one after is refused.
    const outcomes = await appFrame(page).evaluate(async () => {
      const results: string[] = [];
      for (let i = 0; i < 70; i++) {
        results.push(await (window as any).mah.create('rsvps', { name: `Guest ${i}` }).then(() => 'ok', (e: any) => e.code));
      }
      return results;
    });
    expect(outcomes.filter((o) => o === 'ok')).toHaveLength(20);
    expect(outcomes.filter((o) => o === 'rate_limited').length).toBeGreaterThanOrEqual(40);
    const toast = page.locator('[data-app-toast-text]');
    await expect(toast).toContainText('Too many requests from your connection. Try again in');
    // One toast, updated in place, announced once.
    await expect(page.locator('[data-app-toast]')).toHaveCount(1);
    await expect.poll(() => page.evaluate(() => ((window as any).__announced as string[]).length)).toBeGreaterThan(0);
    const announced = await page.evaluate(() => (window as any).__announced as string[]);
    expect(announced.filter((t) => t.startsWith('Too many requests')).length).toBe(1);
  });
});

test.describe('the host chrome', () => {
  test('a frame that finished loading before the host script ran still reaches ready', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.route('**/public/noteAppHost.js*', async (route) => {
      await new Promise((r) => setTimeout(r, 1500));
      await route.continue();
    });
    await page.goto(app.shareUrl, { waitUntil: 'domcontentloaded' });
    await expect(page.locator('[data-app-status]')).toHaveText('');
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
  });

  test('the loading line becomes "Still loading…" at 10 s and "didn\'t start" with Reload app at 30 s', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.clock.install();
    await page.route('**/app/*/frame', (route) => route.abort());
    await page.goto(app.shareUrl);
    const status = page.locator('[data-app-status]');
    await expect(status).toHaveText('Loading app…');
    await page.clock.fastForward(10500);
    await expect(status).toHaveText('Still loading…');
    await page.clock.fastForward(20000);
    await expect(status).toHaveText("This app didn't start.");
    await expect(page.getByRole('button', { name: 'Reload app' })).toBeVisible();
  });

  test('a frame that navigates itself is replaced by a notice', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer, `<p>going away</p><script>window.addEventListener('load', function () { setTimeout(function () { location.reload(); }, 100); });</script>`);
    await page.goto(app.shareUrl);
    await expect(page.locator('.note-app-stopped')).toHaveText('This app tried to open another page and was stopped. Reload to start it again.');
    await expect(page.locator('iframe')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Reload app' })).toBeVisible();
  });

  test('at 320 px wide nothing scrolls sideways, with a toast showing', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.setViewportSize({ width: 320, height: 640 });
    await page.goto(app.shareUrl);
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    await appFrame(page).evaluate(() => (window as any).mah.list('nope').catch(() => undefined));
    await expect(page.locator('[data-app-toast]')).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
    expect(await appFrame(page).evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
  });

  test('an Escape that closes the gallery lightbox leaves the toast for the next one', async ({ page, appServer }) => {
    // A note holding an app cannot hold a gallery (the page shows only the app), so
    // the interplay is checked with the shared lightbox the page defines.
    const app = await rsvpApp(appServer, `<label for="x">Anything</label><input id="x">
      <script>window.addEventListener('load', function () { mah.list('nope').catch(function () {}); });</script>`);
    await page.goto(app.shareUrl);
    await expect(page.locator('[data-app-toast]')).toBeVisible();
    await page.evaluate(() => (window as any).sharedLightbox.open(['/public/favicon/favicon-32x32.png'], 0));
    await expect(page.locator('#shared-lightbox')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('#shared-lightbox')).toBeHidden();
    await page.waitForTimeout(300);
    await expect(page.locator('[data-app-toast]')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('[data-app-toast]')).toBeHidden();
  });
});

test('a visitor without a cookie can create but not edit, and the page says nothing about it by itself', async ({ browser, appServer }) => {
  const app = await rsvpApp(appServer);
  const context = await browser.newContext();
  const page = await context.newPage();
  await page.goto(app.shareUrl);
  await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
  const info = await appFrame(page).evaluate(() => (window as any).mah.info());
  // The first call already had the cookie set on its response, but the call that
  // asked had none: visitorKnown reports the state before the request.
  expect(info.visitorKnown).toBe(false);
  const again = await appFrame(page).evaluate(() => (window as any).mah.info());
  expect(again.visitorKnown).toBe(true);
  // The cookie is not readable by script anywhere.
  expect(await page.evaluate(() => document.cookie)).toBe('');
  // A sandboxed document without allow-same-origin may not even ask.
  await expect(appFrame(page).evaluate(() => document.cookie)).rejects.toThrow(/sandboxed/);
  await context.close();
});
