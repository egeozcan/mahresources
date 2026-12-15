import AxeBuilder from '@axe-core/playwright';
import { firefox, webkit, type Browser, type BrowserType, type Frame, type Page } from '@playwright/test';
import { test, expect, createSharedApp, createEntriesGroup, rsvpGrant, RSVP_HTML } from '../fixtures/note-app.fixture';
import { WCAG_AA_TAGS } from '../helpers/accessibility/axe-helper';

// Firefox and WebKit run the frame canary and the keyboard RSVP flow, the two
// places where sandboxed-frame behaviour differs most between engines
// (docs/plans/2026-12-14-note-apps.md, criterion 3). This file runs only under the
// `engines` project, which exists when PW_ENGINES=1: the default project ignores it.
// The spec launches each engine itself, so one project covers both.

test.describe.configure({ mode: 'serial' });

const ENGINES: Array<[string, BrowserType]> = [['firefox', firefox], ['webkit', webkit]];

const appFrame = (page: Page): Frame => page.frames().find((f) => f.url().includes('/app/') && f.url().includes('/frame'))!;
const frameFocus = (page: Page) => appFrame(page).evaluate(() => (document.activeElement as HTMLElement | null)?.id || document.activeElement?.tagName);

for (const [name, type] of ENGINES) {
  test.describe(name, () => {
    let browser: Browser;
    test.beforeAll(async () => { browser = await type.launch(); });
    test.afterAll(async () => { await browser?.close(); });

    test('axe reports an unlabelled input inside the frame and passes a real app', async ({ appServer }) => {
      const context = await browser.newContext();
      const page = await context.newPage();
      const canary = await createSharedApp(appServer, {
        title: 'Canary',
        html: `<p>canary</p><script>var i = document.createElement('input'); i.type = 'text'; document.getElementById('app').appendChild(i);</script>`,
      });
      await page.goto(canary.shareUrl);
      await expect(page.frameLocator('iframe[title="Canary"]').locator('input')).toHaveCount(1);
      const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).analyze();
      const label = results.violations.find((v) => v.id === 'label');
      expect(label, `axe must see inside the frame in ${name}`).toBeTruthy();
      expect(label!.nodes.some((n) => (n.target as string[])[0] === 'iframe' && (n.target as string[]).includes('input'))).toBe(true);

      const group = await createEntriesGroup(appServer, `Engines axe ${name}`);
      const app = await createSharedApp(appServer, { title: 'RSVP', html: RSVP_HTML, grants: [rsvpGrant(group.ID)] });
      await page.goto(app.shareUrl);
      await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();
      await expect(page.locator('[data-app-status]')).toHaveText('');
      const real = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).analyze();
      expect(real.violations.map((v) => `${v.id}: ${v.nodes.map((n) => (n.target as string[]).join(' ')).join(' | ')}`)).toEqual([]);
      expect(real.passes.some((p) => p.nodes.some((n) => (n.target as string[])[0] === 'iframe' && (n.target as string[]).length > 1))).toBe(true);
      await context.close();
    });

    test('the frame is sandboxed under the share CSP and a call round-trips', async ({ appServer }) => {
      const context = await browser.newContext();
      const page = await context.newPage();
      const group = await createEntriesGroup(appServer, `Engines frame ${name}`);
      const app = await createSharedApp(appServer, {
        title: 'Round trip',
        html: `<p id="out">waiting</p><script>mah.info().then(function (i) { document.getElementById('out').textContent = 'grants:' + i.grants.map(function (g) { return g.name; }).join(','); });</script>`,
        grants: [rsvpGrant(group.ID)],
      });
      const response = await page.goto(app.shareUrl);
      expect(response!.headers()['x-frame-options']).toBe('DENY');
      await expect(page.frameLocator('iframe[title="Round trip"]').locator('#out')).toHaveText('grants:rsvps');
      expect(await appFrame(page).evaluate(() => window.origin)).toBe('null');
      expect(await appFrame(page).evaluate(() => fetch('/s/x/app/1/call').then(() => 'reached', () => 'blocked'))).toBe('blocked');
      await context.close();
    });

    test('the keyboard-only RSVP flow works', async ({ appServer }) => {
      const context = await browser.newContext();
      const page = await context.newPage();
      const group = await createEntriesGroup(appServer, `Engines rsvp ${name}`);
      const app = await createSharedApp(appServer, { title: 'RSVP', html: RSVP_HTML, grants: [rsvpGrant(group.ID)] });
      await page.goto(app.shareUrl);
      await expect(page.frameLocator('iframe[title="RSVP"]').getByLabel('Your name')).toBeVisible();

      // Tab order is engine specific: WebKit skips links unless told otherwise, so
      // focus the skip link directly and then move with Tab.
      await page.getByRole('link', { name: 'Skip to content' }).focus();
      await expect(page.getByRole('link', { name: 'Skip to content' })).toBeFocused();
      let reached = '';
      for (let i = 0; i < 8 && reached !== 'name'; i++) {
        await page.keyboard.press('Tab');
        reached = (await frameFocus(page).catch(() => '')) as string;
      }
      expect(reached).toBe('name');

      await page.keyboard.press('Tab'); // going
      await page.keyboard.press('Tab'); // send
      await page.keyboard.press('Enter');
      await expect(appFrame(page).locator('#name-error')).toHaveText('Required.');
      expect(await frameFocus(page)).toBe('name');

      await page.keyboard.type('Ada Lovelace');
      await page.keyboard.press('Tab');
      await page.keyboard.press('Tab');
      await page.keyboard.press('Enter');
      await expect(appFrame(page).locator('#status')).toHaveText('Thanks, Ada Lovelace. Your RSVP is saved.');
      expect(await frameFocus(page)).toBe('status');
      await expect(page.locator('[data-app-toast]')).toBeHidden();
      await context.close();
    });
  });
}
