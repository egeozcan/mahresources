import AxeBuilder from '@axe-core/playwright';
import * as fs from 'fs';
import * as path from 'path';
import { test, expect } from '../fixtures/base.fixture';
import { WCAG_AA_TAGS } from '../helpers/accessibility/axe-helper';
import { StdioClient, assertBinaryIsFresh } from '../helpers/mcp-bridge-client';

// An agent builds the two apps the guide teaches (an RSVP form and a read-only
// dashboard) through a scripted `mr mcp` session, answers the one confirmation
// each app costs, and a browser then uses the share links the agent got back.
// The examples are the guide's own files, so the guide cannot drift from the
// validator without this spec failing.

test.describe.configure({ mode: 'serial' });

const ROOT = path.resolve(__dirname, '../..');
const BINARY = process.env.CLI_PATH || path.join(ROOT, 'mr');
const EXAMPLES = path.join(ROOT, 'server/mcpserver/appexamples');
const example = (name: string) => fs.readFileSync(path.join(EXAMPLES, name), 'utf-8');

test.beforeAll(() => {
  if (!process.env.CLI_PATH) assertBinaryIsFresh(BINARY, path.join(ROOT, 'cmd/mr'));
});

function pairs(view: any) {
  return view.grants.map((g: any) => ({ id: g.id, version: g.version }));
}

async function scan(page: import('@playwright/test').Page) {
  const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).analyze();
  return results.violations.flatMap((v) => v.nodes.map((n) => ({ rule: v.id, target: n.target })));
}

test('an agent builds the RSVP app, and a visitor RSVPs by keyboard', async ({ page, workerServer, shareBaseUrl }) => {
  test.setTimeout(180_000);
  const client = new StdioClient(BINARY, `http://127.0.0.1:${workerServer.port}`, 'accept');
  try {
    await client.initialize();
    const guide = await client.call('app_guide');
    expect(guide.text).toContain('mah.create');

    const title = `RSVP ${Date.now()}`;
    const app = await client.json('create_app', {
      title, name: title, html: example('rsvp.html'), grants: JSON.parse(example('rsvp.grants.json')),
    });
    expect(app.lint.warnings ?? []).toEqual([]);
    expect(app.render.problems).toEqual([]);

    const approved = await client.json('approve_app_grants', {
      blockId: app.blockId, contentHash: app.contentHash, grants: pairs(app), share: true,
    });
    expect(client.elicitations).toHaveLength(1);
    expect(approved.shareUrl).toMatch(/^http:\/\/127\.0\.0\.1:\d+\/s\//);
    expect(approved.shareUrl.startsWith(shareBaseUrl)).toBe(true);

    await page.goto(approved.shareUrl);
    const frame = page.frameLocator(`iframe[title="${title}"]`);
    await expect(frame.getByLabel('Your name')).toBeVisible();
    expect(await scan(page)).toEqual([]);

    // Keyboard only: focus the first field, type, tab through, submit with Enter.
    await frame.getByLabel('Your name').focus();
    await page.keyboard.type('Grace Hopper');
    await page.keyboard.press('Tab'); // email
    await page.keyboard.press('Tab'); // going
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('Tab'); // guests
    await page.keyboard.press('Enter');
    await expect(frame.getByRole('status')).toContainText('Thanks, Grace Hopper');
    await expect(frame.getByRole('listitem').filter({ hasText: 'Grace Hopper' })).toBeVisible();

    // The agent sees the entry the visitor made.
    const entries = await client.json('list_app_entries', { blockId: app.blockId, grant: 'rsvps' });
    expect(JSON.stringify(entries)).toContain('Grace Hopper');
    expect(client.elicitations).toHaveLength(1);
  } finally {
    client.close();
  }
});

test('an agent builds the dashboard app, and a visitor sees the rows', async ({ page, workerServer, apiClient }) => {
  test.setTimeout(180_000);
  const stamp = Date.now();
  const category = await apiClient.createCategory(`Dash ${stamp}`);
  const scope = await apiClient.createGroup({ name: `Tasks ${stamp}`, categoryId: category.ID });
  const todo = await apiClient.createTag('todo');
  for (const [name, priority] of [['Write the guide', 'high'], ['Fix the typo', 'low'], ['Ship it', 'high']]) {
    await apiClient.createNote({ name: `${name} ${stamp}`, ownerId: scope.ID, tags: [todo.ID], meta: JSON.stringify({ priority }) });
  }

  const client = new StdioClient(BINARY, `http://127.0.0.1:${workerServer.port}`, 'accept');
  try {
    await client.initialize();
    const grants = example('dashboard.grants.json').replace('"scopeGroupId": 42', `"scopeGroupId": ${scope.ID}`);
    expect(grants).toContain(`"scopeGroupId": ${scope.ID}`);
    const title = `Dashboard ${stamp}`;
    const app = await client.json('create_app', { title, name: title, html: example('dashboard.html'), grants: JSON.parse(grants) });
    expect(app.lint.warnings ?? []).toEqual([]);

    const approved = await client.json('approve_app_grants', {
      blockId: app.blockId, contentHash: app.contentHash, grants: pairs(app), share: true,
    });
    expect(client.elicitations).toHaveLength(1);

    await page.goto(approved.shareUrl);
    const frame = page.frameLocator(`iframe[title="${title}"]`);
    await expect(frame.getByRole('row').filter({ hasText: `Write the guide ${stamp}` })).toBeVisible();
    await expect(frame.getByRole('status')).toContainText('open tasks');
    expect(await frame.getByRole('row').count()).toBeGreaterThanOrEqual(4); // header plus three
    expect(await scan(page)).toEqual([]);

    // The search box narrows the table.
    await frame.getByLabel('Search open tasks').fill(`Ship it ${stamp}`);
    await frame.getByLabel('Search open tasks').press('Enter');
    await expect(frame.getByRole('row').filter({ hasText: `Fix the typo ${stamp}` })).toHaveCount(0);
    await expect(frame.getByRole('row').filter({ hasText: `Ship it ${stamp}` })).toBeVisible();
  } finally {
    client.close();
  }
});
