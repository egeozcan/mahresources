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
    // The text stays in the accessibility tree: a keyboard user who lands on Dismiss reads what it dismisses.
    await expect(page.locator('[data-app-toast-text]')).not.toHaveAttribute('aria-hidden', /.*/);
    // A refusal is an alert; the polite status region stays for what the app itself announces.
    await expect(page.locator('[data-app-alert]')).toHaveAttribute('role', 'alert');
    await expect(page.locator('[data-app-alert]')).toHaveText("This app isn't accepting that right now.");
    await expect(page.locator('[data-app-live]')).toHaveText('');
    await expect(page.locator('[data-app-live]')).toHaveAttribute('role', 'status');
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

  test('what the app announces goes to the polite region, not the alert region', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.goto(app.shareUrl);
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    await appFrame(page).evaluate(() => (window as any).mah.announce('Saved your answer'));
    await expect(page.locator('[data-app-live]')).toHaveText('Saved your answer');
    await expect(page.locator('[data-app-alert]')).toHaveText('');
  });

  test('a quiet call shows no toast', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.goto(app.shareUrl);
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    // The refused call settling in the frame is the signal: the host answers the frame
    // and then decides about a toast in the same task, so nothing is pending after it.
    const outcome = await appFrame(page).evaluate(() => (window as any).mah.list('nope', { quiet: true }).then(() => 'resolved', (e: any) => e.code));
    expect(outcome).not.toBe('resolved');
    await expect(page.locator('[data-app-toast]')).toBeHidden();
  });

  test('an app that handles Escape itself keeps the toast', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer, `<label for="x">Anything</label><input id="x">
      <script>
        window.addEventListener('load', function () { mah.list('nope').catch(function () {}); });
        window.addEventListener('keydown', function (e) {
          if (e.key !== 'Escape') return;
          e.preventDefault();
          // Queued after the frame shim's own deferred check of the same key, so the
          // shim has decided (and sent nothing) before the host hears this.
          setTimeout(function () { mah.announce('escape handled by the app'); }, 0);
        });
      </script>`);
    await page.goto(app.shareUrl);
    await expect(page.locator('[data-app-toast]')).toBeVisible();
    await appFrame(page).locator('#x').focus();
    await page.keyboard.press('Escape');
    await expect(page.locator('[data-app-live]')).toHaveText('escape handled by the app');
    await expect(page.locator('[data-app-toast]')).toBeVisible();
  });

  test('past the write budget the rate-limit message reaches the visitor, once, however often the app polls', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.goto(app.shareUrl);
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    await page.evaluate(() => {
      const live = document.querySelector('[data-app-alert]')!;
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
  test('the frame does not start until the host script has attached, and then reaches ready', async ({ page, appServer }) => {
    // The frame carries data-src and the host starts it after wiring its load listener,
    // so a slow host script can never leave the app running with nobody counting its loads.
    const app = await rsvpApp(appServer);
    let release!: () => void;
    const gate = new Promise<void>((r) => { release = r; });
    await page.route('**/public/noteAppHost.js*', async (route) => {
      await gate;
      await route.continue();
    });
    await page.goto(app.shareUrl, { waitUntil: 'commit' });
    const frame = page.locator('iframe[title="RSVP"]');
    await expect(frame).toBeAttached();
    await expect(frame).toHaveAttribute('data-src', /\/app\/\d+\/frame$/);
    await expect(frame).not.toHaveAttribute('src', /.*/);
    release();
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    await expect(page.locator('[data-app-status]')).toHaveText('');
    await expect(frame).toHaveAttribute('src', /\/app\/\d+\/frame$/);
  });

  test('without JavaScript the frame never starts and the page says the app needs it', async ({ browser, appServer }) => {
    const app = await rsvpApp(appServer);
    const context = await browser.newContext({ javaScriptEnabled: false });
    const page = await context.newPage();
    try {
      await page.goto(app.shareUrl);
      // The line sits in <noscript>, which Playwright's text locators skip.
      expect(await page.locator('noscript').first().evaluate((el) => el.textContent)).toContain('This app needs JavaScript.');
      await expect(page.locator('iframe[title="RSVP"]')).not.toHaveAttribute('src', /.*/);
    } finally {
      await context.close();
    }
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

  test('Reload app hands focus to the status line, and then to the app, not to a button that just went away', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.clock.install();
    await page.route('**/app/*/frame', (route) => route.abort());
    await page.goto(app.shareUrl);
    await page.clock.fastForward(30500);
    const reload = page.getByRole('button', { name: 'Reload app' });
    await expect(reload).toBeVisible();
    await page.unroute('**/app/*/frame');
    // The app starts only once the status line has been looked at.
    let start!: () => void;
    const started = new Promise<void>((resolve) => { start = resolve; });
    await page.route('**/app/*/frame', async (route) => { await started; await route.continue(); });
    await reload.focus();
    await expect(reload).toBeFocused();
    await reload.press('Enter');
    const status = page.locator('[data-app-status]');
    await expect(status).toBeFocused();
    await expect(status).toHaveText('Loading app…');
    await expect(reload).toBeHidden();
    start();
    await expect(status).toBeHidden();
    await expect(page.locator('iframe[title="RSVP"]')).toBeFocused();
  });

  test('a host script that fails to load says the app did not start, and Reload app tries again', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.route('**/public/noteAppHost.js*', (route) => route.abort());
    await page.goto(app.shareUrl);
    await expect(page.locator('[data-app-status]')).toHaveText("This app didn't start.");
    const reload = page.getByRole('button', { name: 'Reload app' });
    await expect(reload).toBeVisible();
    // Without the bridge the app is not left running half-connected.
    await expect(page.locator('iframe')).toHaveCount(0);

    await page.unroute('**/public/noteAppHost.js*');
    await reload.click();
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    await expect(page.locator('[data-app-status]')).toHaveText('');
  });

  test('arguments that cannot be sent are refused as invalid instead of leaving the call hanging', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.goto(app.shareUrl);
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    const code = (expr: () => Promise<unknown>) => appFrame(page).evaluate(expr as () => Promise<unknown>);
    // A function cannot be cloned for postMessage: the shim rejects.
    expect(await code(() => (window as any).mah.create('rsvps', { name: () => 1 }, { quiet: true }).then(() => 'ok', (e: any) => e.code))).toBe('invalid');
    // A BigInt clones, but the host cannot turn it into JSON: the host replies invalid.
    expect(await code(() => (window as any).mah.create('rsvps', { name: BigInt(1) }, { quiet: true }).then(() => 'ok', (e: any) => e.code))).toBe('invalid');
    // The bridge still works afterwards.
    expect(await code(() => (window as any).mah.info().then((i: any) => i.grants.length, (e: any) => e.code))).toBe(1);
  });

  test('a frame that navigates itself is replaced by a notice', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer, `<p>going away</p><script>window.addEventListener('load', function () { setTimeout(function () { location.reload(); }, 100); });</script>`);
    await page.goto(app.shareUrl);
    await expect(page.locator('.note-app-stopped')).toHaveText('This app tried to open another page and was stopped. Reload to start it again.');
    await expect(page.locator('iframe')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Reload app' })).toBeVisible();
  });

  test('a frame that navigates itself after a late host attach is still stopped, not trusted again', async ({ page, appServer }) => {
    // The host attaches late and only then starts the frame, so it counts the frame's
    // first load and treats the next one as the app navigating itself.
    const app = await rsvpApp(appServer);
    let release!: () => void;
    const gate = new Promise<void>((r) => { release = r; });
    await page.route('**/public/noteAppHost.js*', async (route) => {
      await gate;
      await route.continue();
    });
    await page.goto(app.shareUrl, { waitUntil: 'commit' });
    await expect(page.locator('iframe[title="RSVP"]')).not.toHaveAttribute('src', /.*/);
    release();
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    await expect(page.locator('[data-app-status]')).toHaveText('');
    await appFrame(page).evaluate(() => { setTimeout(() => location.reload(), 0); });
    await expect(page.locator('.note-app-stopped')).toHaveText('This app tried to open another page and was stopped. Reload to start it again.');
    await expect(page.locator('.note-app-stopped')).toHaveAttribute('role', 'alert');
    await expect(page.locator('iframe')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Reload app' })).toBeVisible();
  });

  test('a message that does not come from the frame is ignored, whatever it claims', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.goto(app.shareUrl);
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    const calls: string[] = [];
    page.on('request', (r) => { if (r.url().includes('/call')) { calls.push(r.url()); } });
    const before = await page.locator('iframe').getAttribute('height');
    // The page itself, not the frame, posts every kind the host understands.
    await page.evaluate(() => {
      const base = { mahNoteApp: 1, doc: 'forged' };
      window.postMessage({ ...base, kind: 'call', id: 1, grant: 'rsvps', op: 'list', args: {} }, '*');
      window.postMessage({ ...base, kind: 'resize', height: 4000 }, '*');
      window.postMessage({ ...base, kind: 'announce', text: 'forged announcement' }, '*');
    });
    // A real call from the frame afterwards proves the host is still listening, and orders after the forged ones.
    await appFrame(page).evaluate(() => (window as any).mah.list('nope').catch(() => undefined));
    await expect(page.locator('[data-app-toast]')).toBeVisible();
    expect(calls).toHaveLength(1);
    await expect(page.locator('iframe')).toHaveAttribute('height', before!);
    await expect(page.locator('[data-app-live]')).not.toHaveText('forged announcement');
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
    // The host decides about the key in a task after every listener has run. A task
    // queued by a listener added after the host's runs after that decision, so the
    // flag it sets says the host has already chosen to leave the toast.
    await page.evaluate(() => {
      (window as any).__afterEscape = false;
      document.addEventListener('keydown', () => setTimeout(() => { (window as any).__afterEscape = true; }, 0), { once: true });
    });
    await page.keyboard.press('Escape');
    await expect(page.locator('#shared-lightbox')).toBeHidden();
    await page.waitForFunction(() => (window as any).__afterEscape === true);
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

// A task board: an update and delete grant over the visitor's own entries, used
// with the keyboard only, and a board that fills up (criterion 3's third flow).
const TASK_BOARD_HTML = `
<form id="add" novalidate>
  <p><label for="title">New task</label><br><input id="title" name="title" autocomplete="off"></p>
  <button type="submit">Add task</button>
</form>
<div id="status" role="status" tabindex="-1" aria-live="polite"></div>
<ul id="tasks"></ul>
<script>
  var tasks = document.getElementById('tasks');
  var statusEl = document.getElementById('status');
  function say(t) { statusEl.textContent = t; }
  function render(entries) {
    tasks.textContent = '';
    entries.forEach(function (e) {
      var li = document.createElement('li');
      var box = document.createElement('input'); box.type = 'checkbox'; box.id = 'done-' + e.id; box.checked = e.fields.done === true;
      var label = document.createElement('label'); label.htmlFor = box.id; label.textContent = e.fields.title;
      var del = document.createElement('button'); del.type = 'button'; del.textContent = 'Delete ' + e.fields.title;
      box.addEventListener('change', function () {
        mah.update('tasks', e.id, { done: box.checked }, { quiet: true }).then(function () { say(label.textContent + ' marked ' + (box.checked ? 'done' : 'not done') + '.'); }, function (err) { say(err.message); });
      });
      del.addEventListener('click', function () {
        mah.remove('tasks', e.id, { quiet: true }).then(function () { say('Deleted ' + label.textContent + '.'); statusEl.focus(); return load(); }, function (err) { say(err.message); });
      });
      li.appendChild(box); li.appendChild(label); li.appendChild(del); tasks.appendChild(li);
    });
  }
  function load() { return mah.list('tasks', {}, { quiet: true }).then(function (r) { render(r.entries); }); }
  document.getElementById('add').addEventListener('submit', function (e) {
    e.preventDefault();
    mah.create('tasks', { title: document.getElementById('title').value }, { quiet: true }).then(function () {
      say('Task added.'); document.getElementById('title').value = ''; return load();
    }, function (err) { say(err.message); });
  });
  load();
</script>`;

test('the task board: add, tick and delete with the keyboard only, and a full board says so', async ({ page, appServer }) => {
  const group = await createEntriesGroup(appServer, 'Board entries');
  const app = await createSharedApp(appServer, {
    title: 'Board', html: TASK_BOARD_HTML,
    grants: [{
      name: 'tasks', kind: 'collection', label: 'Tasks',
      config: {
        groupId: group.ID, titleField: 'title', permissions: ['list', 'create', 'update', 'delete'], listScope: 'own', editScope: 'own', maxEntries: 2,
        fields: [{ name: 'title', type: 'string', required: true, maxLength: 80 }, { name: 'done', type: 'boolean' }],
      },
    }],
  });
  await page.goto(app.shareUrl);
  const frame = page.frameLocator('iframe[title="Board"]');
  await expect(frame.getByLabel('New task')).toBeVisible();

  const add = async (title: string) => {
    await frame.getByLabel('New task').focus();
    await page.keyboard.type(title);
    await page.keyboard.press('Tab'); // Add task
    await page.keyboard.press('Enter');
  };
  await add('Paint the shed');
  await expect(appFrame(page).locator('#status')).toHaveText('Task added.');
  await expect(frame.getByLabel('Paint the shed')).toBeVisible();

  // Tick it: focus the checkbox and press Space.
  await frame.getByLabel('Paint the shed').focus();
  await page.keyboard.press('Space');
  await expect(appFrame(page).locator('#status')).toHaveText('Paint the shed marked done.');
  await expect(frame.getByLabel('Paint the shed')).toBeChecked();

  // A second task fills the board; the third is refused with the limit message.
  await add('Buy rope');
  await expect(frame.getByLabel('Buy rope')).toBeVisible();
  await add('One too many');
  await expect(appFrame(page).locator('#status')).toHaveText("This form has reached its limit and isn't taking more entries.");

  // Delete the first with the keyboard; focus goes to the status message.
  await frame.getByRole('button', { name: 'Delete Paint the shed' }).focus();
  await page.keyboard.press('Enter');
  await expect(frame.getByLabel('Paint the shed')).toHaveCount(0);
  expect(await frameFocus(page)).toBe('status');
  // With room again, adding works.
  await add('One more');
  await expect(frame.getByLabel('One more')).toBeVisible();
});

test('a disabled grant shows the "not accepting" message whatever the app does', async ({ page, appServer }) => {
  const app = await rsvpApp(appServer);
  const off = await appServer.request.post('/v1/note/app/grant/disable', { data: { blockId: app.blockId, names: ['rsvps'] } });
  expect(off.ok(), await off.text()).toBe(true);
  await page.goto(app.shareUrl);
  await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
  await appFrame(page).evaluate(() => (window as any).mah.create('rsvps', { name: 'Nope' }).catch(() => undefined));
  await expect(page.locator('[data-app-toast-text]')).toHaveText("This app isn't accepting that right now.");
});

test.describe('the health report', () => {
  test('is bounded: labels are cut and a flood of distinct errors cannot grow it', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    // The frame's own messages carry the document id the host pins to; keep it so the
    // page can speak as the frame (dispatching an event whose source is the frame).
    await page.addInitScript(() => {
      window.addEventListener('message', (e) => {
        const d = e.data;
        if (d && d.mahNoteApp === 1 && typeof d.doc === 'string') (window as any).__doc = d.doc;
        if (d && d.mahNoteApp === 1 && d.kind === 'a11y') (window as any).__a11ySeen = true;
      });
    });
    const reports: any[] = [];
    await page.route('**/health', async (route) => {
      reports.push(JSON.parse(route.request().postData() || '{}'));
      await route.fulfill({ status: 204, body: '' });
    });
    await page.goto(app.shareUrl);
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    await expect.poll(() => page.evaluate(() => (window as any).__doc)).toBeTruthy();
    // The frame's own first accessibility report replaces any earlier one: forge after it.
    await expect.poll(() => page.evaluate(() => (window as any).__a11ySeen)).toBe(true);

    const took = await page.evaluate(() => {
      const frame = document.querySelector('iframe')!.contentWindow;
      const base = { mahNoteApp: 1, doc: (window as any).__doc };
      const t0 = performance.now();
      for (let i = 0; i < 20000; i++) {
        window.dispatchEvent(new MessageEvent('message', { source: frame, data: { ...base, kind: 'scriptError', class: 'E'.repeat(5000) + i, line: i, col: 0 } }));
      }
      window.dispatchEvent(new MessageEvent('message', {
        source: frame,
        data: { ...base, kind: 'a11y', findings: [{ rule: 'r'.repeat(5000), count: 1 }] },
      }));
      return performance.now() - t0;
    });
    // Twenty thousand distinct errors must not cost a quadratic scan each.
    expect(took).toBeLessThan(3000);
    await expect.poll(() => reports.length, { timeout: 15000 }).toBeGreaterThan(0);
    const report = reports[0];
    expect(report.scriptErrors.length).toBeLessThanOrEqual(10);
    for (const e of report.scriptErrors) expect(String(e.class).length).toBeLessThanOrEqual(64);
    expect(report.a11y.length).toBeGreaterThan(0);
    for (const f of report.a11y) expect(String(f.rule).length).toBeLessThanOrEqual(64);
  });

  test('an accessibility finding is reported once, not again with the next report', async ({ page, appServer }) => {
    const app = await rsvpApp(appServer);
    await page.addInitScript(() => {
      window.addEventListener('message', (e) => {
        const d = e.data;
        if (d && d.mahNoteApp === 1 && typeof d.doc === 'string') (window as any).__doc = d.doc;
        if (d && d.mahNoteApp === 1 && d.kind === 'a11y') (window as any).__a11ySeen = true;
      });
    });
    const reports: any[] = [];
    await page.route('**/health', async (route) => {
      reports.push(JSON.parse(route.request().postData() || '{}'));
      await route.fulfill({ status: 204, body: '' });
    });
    await page.goto(app.shareUrl);
    await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
    await expect.poll(() => page.evaluate(() => (window as any).__doc)).toBeTruthy();
    await expect.poll(() => page.evaluate(() => (window as any).__a11ySeen)).toBe(true);
    const forge = (data: Record<string, unknown>) => page.evaluate((d) => {
      window.dispatchEvent(new MessageEvent('message', {
        source: document.querySelector('iframe')!.contentWindow,
        data: { mahNoteApp: 1, doc: (window as any).__doc, ...d },
      }));
    }, data);

    await forge({ kind: 'a11y', findings: [{ rule: 'label', count: 3 }] });
    await expect.poll(() => reports.length, { timeout: 15000 }).toBe(1);
    expect(reports[0].a11y).toEqual([{ rule: 'label', count: 3 }]);

    await forge({ kind: 'scriptError', class: 'TypeError', line: 7, col: 2 });
    await expect.poll(() => reports.length, { timeout: 20000 }).toBe(2);
    expect(reports[1].scriptErrors).toEqual([{ class: 'TypeError', line: 7, col: 2 }]);
    expect(reports[1].a11y).toEqual([]);
  });
});
