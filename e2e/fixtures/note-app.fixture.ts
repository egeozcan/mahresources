import { test as base, request as playwrightRequest, type APIRequestContext, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { ApiClient } from '../helpers/api-client';
import { ServerDatabase, ServerInfo, startServer, stopServer } from './server-manager';

const PROJECT_ROOT = path.resolve(__dirname, '../..');

/**
 * A worker's own server on an addressable database, so a spec can publish an app
 * and store enabled grants for it without the owner routes (which are a later
 * milestone). The seeding goes through the note-app store, the same code the
 * approve route will call, via e2e/helpers/seed-note-app.
 */
export interface NoteAppServer extends ServerInfo {
  baseURL: string;
  shareURL: string;
  database: ServerDatabase;
  seedBin: string;
  tempDir: string;
  api: ApiClient;
  request: APIRequestContext;
}

export interface GrantSpec {
  name: string;
  kind: 'collection' | 'query';
  label: string;
  config: Record<string, unknown>;
}

export interface AppSpec {
  title: string;
  html: string;
  /** Publish the draft (default true). */
  publish?: boolean;
  grants?: GrantSpec[];
  noteName?: string;
  /** Position of the block, for notes with several apps. */
  position?: string;
}

export interface AppHandle {
  noteId: number;
  blockId: number;
  token: string;
  shareUrl: string;
}

export const test = base.extend<{}, { appServer: NoteAppServer }>({
  appServer: [async ({}, use) => {
    const tempDir = mkdtempSync(path.join(tmpdir(), 'mahresources-noteapp-e2e-'));
    const server = await startServer(3, { sqliteDsn: path.join(tempDir, 'noteapp.db') });
    if (!server.database) {
      throw new Error('managed server did not expose its database target');
    }
    const seedBin = path.join(tempDir, 'seed-note-app');
    execFileSync('go', ['build', '-tags=json1,fts5,postgres', '-o', seedBin, './e2e/helpers/seed-note-app'], {
      cwd: PROJECT_ROOT, stdio: 'pipe',
    });
    const baseURL = `http://127.0.0.1:${server.port}`;
    const request = await playwrightRequest.newContext({ baseURL });
    await use({
      ...server,
      database: server.database,
      baseURL,
      shareURL: `http://127.0.0.1:${server.sharePort}`,
      seedBin,
      tempDir,
      api: new ApiClient(request, baseURL),
      request,
    });
    await request.dispose();
    await stopServer(server.proc);
    rmSync(tempDir, { recursive: true, force: true });
  }, { scope: 'worker', auto: true }],

  baseURL: async ({ appServer }, use) => {
    await use(appServer.baseURL);
  },
});

export { expect } from '@playwright/test';

/**
 * Wait until the note page's app previews have their final height and that layout is drawn.
 * Desktop Chrome runs a sandboxed frame in its own process and routes a click by the last
 * picture it drew. A click sent in the same moment as a layout shift or a scroll therefore
 * goes to what was there before it, which is often the preview above the panel. A person
 * clicks what is drawn, so only a script can be that fast.
 */
export async function appFramesDrawn(page: Page) {
  await page.waitForFunction(() => {
    const shown = [...document.querySelectorAll<HTMLElement>('[data-testid="note-app-block"] iframe')].filter((f) => f.getClientRects().length > 0);
    return shown.length > 0 && shown.every((f) => f.style.height !== '');
  });
  await page.evaluate(() => new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done()))));
}

/** Create a note holding one app block, share it, publish the code and store the grants. */
export async function createSharedApp(server: NoteAppServer, spec: AppSpec): Promise<AppHandle> {
  const note = await server.api.createNote({ name: spec.noteName ?? `${spec.title} ${Date.now()}-${Math.random().toString(36).slice(2, 6)}` });
  const block = await server.api.createBlock(note.ID, 'app', spec.position ?? 'a', { title: spec.title, html: spec.html });
  const { token } = await server.api.shareNote(note.ID);
  await seedApp(server, block.id, spec);
  return { noteId: note.ID, blockId: block.id, token, shareUrl: `${server.shareURL}/s/${token}` };
}

export async function seedApp(server: NoteAppServer, blockId: number, spec: Pick<AppSpec, 'publish' | 'grants'>) {
  const specPath = path.join(server.tempDir, `seed-${blockId}.json`);
  writeFileSync(specPath, JSON.stringify({ blockId, publish: spec.publish !== false, grants: spec.grants ?? [] }));
  execFileSync(server.seedBin, [server.database.type === 'postgres' ? 'POSTGRES' : 'SQLITE', server.database.dsn, specPath], {
    cwd: PROJECT_ROOT, stdio: 'pipe',
  });
}

/** A collection grant like the guide's RSVP example. */
export function rsvpGrant(groupId: number, overrides: Record<string, unknown> = {}): GrantSpec {
  return {
    name: 'rsvps', kind: 'collection', label: 'Party RSVPs',
    config: {
      groupId, titleField: 'name', permissions: ['list', 'create'], listScope: 'own', editScope: 'own', maxEntries: 200,
      fields: [
        { name: 'name', type: 'string', required: true, maxLength: 80 },
        { name: 'going', type: 'enum', options: ['yes', 'no', 'maybe'] },
      ],
      ...overrides,
    },
  };
}

/**
 * An accessible RSVP form: labelled controls, field errors beside the inputs
 * (quiet), a status region that takes focus after a send, and a script that uses
 * only the bridge.
 */
export const RSVP_HTML = `
<form id="form" novalidate>
  <p>You can change your answer from this browser.</p>
  <p><label for="name">Your name</label><br>
  <input id="name" name="name" autocomplete="name" aria-describedby="name-error"></p>
  <p id="name-error" class="error"></p>
  <p><label for="going">Are you coming?</label><br>
  <select id="going"><option value="yes">Yes</option><option value="no">No</option><option value="maybe">Maybe</option></select></p>
  <button type="submit">Send RSVP</button>
</form>
<div id="status" role="status" tabindex="-1" aria-live="polite"></div>
<script>
  var form = document.getElementById('form');
  var statusEl = document.getElementById('status');
  var nameError = document.getElementById('name-error');
  form.addEventListener('submit', function (e) {
    e.preventDefault();
    nameError.textContent = '';
    mah.create('rsvps', { name: form.elements.name.value, going: form.elements.going.value }, { quiet: true })
      .then(function () {
        statusEl.textContent = 'Thanks, ' + form.elements.name.value + '. Your RSVP is saved.';
        statusEl.focus();
        form.reset();
      })
      .catch(function (err) {
        if (err.fieldErrors && err.fieldErrors['name']) { nameError.textContent = err.fieldErrors['name']; form.elements.name.focus(); }
        statusEl.textContent = err.message;
      });
  });
</script>`;

/** A group for entries to land in. */
export async function createEntriesGroup(server: NoteAppServer, name: string) {
  const category = await server.api.createCategory(`Entries category ${Date.now()}-${Math.random().toString(36).slice(2, 6)}`, 'for note app entries');
  return server.api.createGroup({ name: `${name} ${Date.now()}`, categoryId: category.ID });
}
