/**
 * A note app on the note page, by role (docs/plans/2026-12-14-note-apps.md,
 * "What a viewer without edit rights sees"): a guest can view the note but not
 * edit it, so the app block is a card and the page makes no call that would be
 * refused. A role that can edit gets the Exposure panel.
 */
import AxeBuilder from '@axe-core/playwright';
import { test, expect, loginAs } from '../../fixtures/auth.fixture';
import { WCAG_AA_TAGS } from '../../helpers/accessibility/axe-helper';

test.describe('auth: a note app on the note page', () => {
  let noteId: number;

  test.beforeAll(async ({ browser, authSeed, authServer }) => {
    const page = await browser.newPage({ baseURL: `http://127.0.0.1:${authServer.port}` });
    await loginAs(page, authSeed.admin);
    const csrf = (await (await page.request.get('/v1/auth/me')).json()).csrfToken as string;
    const res = await page.request.post('/v1/note/app', {
      headers: { 'X-CSRF-Token': csrf },
      data: {
        name: `Viewer app ${Date.now()}`, ownerId: authSeed.scopeGroupId, title: 'Party RSVP',
        html: '<label for="n">Name</label><input id="n">',
      },
    });
    expect(res.ok(), await res.text()).toBe(true);
    noteId = (await res.json()).noteId;
    await page.close();
  });

  test('a guest sees a card, with no preview, no panel and no failed request, and the page is accessible', async ({ page, authSeed }) => {
    await loginAs(page, authSeed.guest);
    // What the page after the login still asks for is cut off here, and not counted below.
    await page.goto('about:blank');
    const failed: string[] = [];
    const appCalls: string[] = [];
    page.on('response', (r) => {
      if (r.status() >= 400) failed.push(`${r.status()} ${r.url()}`);
      if (new URL(r.url()).pathname.startsWith('/v1/note/app')) appCalls.push(r.url());
    });
    // Only this server's own requests count: the live jobs stream is aborted on load and fonts come from elsewhere.
    page.on('requestfailed', (r) => {
      const u = new URL(r.url());
      if (u.origin === new URL(page.url()).origin && !u.pathname.startsWith('/v1/jobs/events')) failed.push(`failed ${r.url()}`);
    });
    await page.goto(`/note?id=${noteId}`);
    const card = page.getByTestId('note-app-card');
    await expect(card).toContainText('Party RSVP');
    await expect(card).toContainText('Only people who can edit this note can open or manage this app');
    await expect(page.getByTestId('app-exposure')).toHaveCount(0);
    await expect(page.locator('iframe[title*="preview" i]')).toHaveCount(0);
    await expect(page.getByRole('link', { name: /entries/i })).toHaveCount(0);
    // The page keeps a live connection open, so networkidle never comes. The signal is
    // Alpine having flushed every effect the card's render queued: a request those
    // effects make is issued by then, and Playwright reports requests in order.
    await page.evaluate(() => new Promise<void>((resolve) => (window as any).Alpine.nextTick(() => resolve())));
    expect(appCalls).toEqual([]);
    expect(failed).toEqual([]);

    const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).analyze();
    expect(results.violations.map((v) => v.id + ': ' + v.nodes.map((n) => n.target.join(' ')).join(' | '))).toEqual([]);
  });

  test('a role that can edit the note gets the Exposure panel', async ({ page, authSeed }) => {
    await loginAs(page, authSeed.user);
    await page.goto(`/note?id=${noteId}`);
    await expect(page.getByTestId('app-exposure')).toBeVisible();
    await expect(page.getByTestId('note-app-card')).toHaveCount(0);
  });
});
