import AxeBuilder from '@axe-core/playwright';
import path from 'node:path';
import { test, expect, createSharedApp, createEntriesGroup, rsvpGrant, RSVP_HTML } from '../../fixtures/note-app.fixture';
import { WCAG_AA_TAGS } from '../../helpers/accessibility/axe-helper';
import baseline from '../../fixtures/share-page-axe-baseline.json';

// The first full-page axe scan of a share page (no .include()). The baseline file
// is what the scan reported on today's page before the landmark fixes: an app note
// must now scan clean, and a note without an app keeps only the heading-order
// finding its owner's level-2 heading block causes (the block shift is left as it is).

type Finding = { rule: string; target: string[] };

async function scan(page: import('@playwright/test').Page): Promise<Finding[]> {
  const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).analyze();
  return results.violations
    .flatMap((v) => v.nodes.map((n) => ({ rule: v.id, target: n.target as string[] })))
    .sort((a, b) => (a.rule + a.target.join()).localeCompare(b.rule + b.target.join()));
}

test('a note without an app keeps only the baseline findings', async ({ page, appServer }) => {
  const note = await appServer.api.createNote({
    name: `Plain share ${Date.now()}`,
    description: '## About\n\nSome *markdown* with a [link](https://example.com).',
  });
  const image = await appServer.api.createResource({
    filePath: path.join(__dirname, '../../test-assets/sample-image-21.png'),
    name: `share image ${Date.now()}`,
  });
  await appServer.api.createBlock(note.ID, 'text', 'a', { text: 'Some text.' });
  await appServer.api.createBlock(note.ID, 'heading', 'b', { text: 'A level two heading', level: 2 });
  await appServer.api.createBlock(note.ID, 'todos', 'c', { items: [{ id: 't1', label: 'Buy milk' }] });
  await appServer.api.createBlock(note.ID, 'gallery', 'd', { resourceIds: [image.ID] });
  const { token } = await appServer.api.shareNote(note.ID);
  await page.goto(`${appServer.shareURL}/s/${token}`);
  await expect(page.locator('main#content h1')).toBeVisible();
  expect(await scan(page)).toEqual(baseline.nonAppNote);
});

test('an app note scans clean in every state the host chrome shows', async ({ page, appServer }) => {
  expect(baseline.appNote).toEqual([]);
  const group = await createEntriesGroup(appServer, 'Axe states');
  const app = await createSharedApp(appServer, { title: 'RSVP', html: RSVP_HTML, grants: [rsvpGrant(group.ID)] });

  // Loading: the frame has not answered yet.
  let release!: () => void;
  const gate = new Promise<void>((r) => { release = r; });
  await page.route('**/app/*/frame', async (route) => {
    await gate;
    await route.continue();
  });
  await page.goto(app.shareUrl, { waitUntil: 'commit' });
  await expect(page.locator('[data-app-status]')).toHaveText('Loading app…');
  expect(await scan(page)).toEqual(baseline.appNote);
  release();
  await expect(page.locator('[data-app-status]')).toHaveText('');
  await page.unroute('**/app/*/frame');

  // Ready, then a toast over the page with a form control focused.
  await page.goto(app.shareUrl);
  const frame = page.frameLocator('iframe[title="RSVP"]');
  await expect(frame.getByLabel('Your name')).toBeVisible();
  const inner = page.frames().find((f) => f.url().includes('/frame'))!;
  await inner.evaluate(() => Promise.allSettled(Array.from({ length: 25 }, () => (window as any).mah.create('rsvps', { name: 'x' }))));
  await expect(page.locator('[data-app-toast]')).toBeVisible();
  await frame.getByLabel('Your name').focus();
  expect(await scan(page)).toEqual(baseline.appNote);

  // The app did not start: the frame never answers.
  const app2 = await createSharedApp(appServer, { title: 'Stuck', html: '<p>never ready</p>', grants: [] });
  await page.clock.install();
  await page.route('**/app/*/frame', (route) => route.abort());
  await page.goto(app2.shareUrl);
  await page.clock.fastForward(31000);
  await expect(page.locator('[data-app-status]')).toHaveText("This app didn't start.");
  await expect(page.getByRole('button', { name: 'Reload app' })).toBeVisible();
  expect(await scan(page)).toEqual(baseline.appNote);
});
