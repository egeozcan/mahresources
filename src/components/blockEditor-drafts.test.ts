/**
 * Local drafts of typed text and the Restore, Copy and Dismiss offers
 * (docs/plans/2026-12-17-note-editing-ux.md, section 4, "Leaving safely").
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { reactive } from '@vue/reactivity';
import { blockEditor } from './blockEditor.js';
import { DRAFT_MAX_AGE_MS, DRAFT_MAX_BYTES, draftKey, clearAllDrafts, isLogoutForm, installLogoutDraftClear, resetLoggingOutForTests } from './blockDrafts.js';

type Pending = { url: string; body: any; init: any; resolve: (r: Response) => void };
let pending: Pending[];
let store: Map<string, string>;

const storage = () => ({
  get length() { return store.size; },
  key: (i: number) => [...store.keys()][i] ?? null,
  getItem: (k: string) => (store.has(k) ? store.get(k)! : null),
  setItem: (k: string, v: string) => { store.set(k, String(v)); },
  removeItem: (k: string) => { store.delete(k); },
});

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

function editor(blocks: any[] = [{ id: 7, type: 'text', content: { text: 'old' } }], userId = 5) {
  const ed: any = reactive(blockEditor(1, blocks));
  ed.$nextTick = (fn: () => void) => fn();
  ed.$refs = { liveRegion: { textContent: '' } };
  ed._userId = userId;
  return ed;
}

const tick = (ms = 0) => vi.advanceTimersByTimeAsync(ms);
const key = (id: number, user = 5) => draftKey(user, 1, id);
const read = (k: string) => JSON.parse(store.get(k)!);

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date(2026, 11, 17, 12, 0, 0));
  pending = [];
  store = new Map();
  vi.stubGlobal('localStorage', storage());
  vi.stubGlobal('window', new EventTarget());
  vi.stubGlobal('fetch', vi.fn((url: string, init: any) => new Promise<Response>((resolve) => {
    pending.push({ url, body: init?.body ? JSON.parse(init.body) : null, init, resolve });
  })));
});

afterEach(() => {
  resetLoggingOutForTests();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('writing drafts', () => {
  it('keeps unsaved text with the content it was edited from, written once per half second', async () => {
    const ed = editor();
    ed.updateBlockContentDebounced(7, { text: 'a' });
    ed.updateBlockContentDebounced(7, { text: 'ab' });
    expect(store.size).toBe(0);
    await tick(500);
    expect(read(key(7))).toMatchObject({ base: { text: 'old' }, content: { text: 'ab' } });
    ed.updateBlockContentDebounced(7, { text: 'abc' });
    await tick(500);
    // The base stays the stored content the unsaved run started from.
    expect(read(key(7))).toMatchObject({ base: { text: 'old' }, content: { text: 'abc' } });
  });

  it('a successful save removes the draft; a failed one keeps it', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(600);
    expect(store.has(key(7))).toBe(true);
    pending[0].resolve(json(400, { error: 'no' }));
    await tick(0);
    expect(ed.saveStatus[7]).toBe('error');
    expect(store.has(key(7))).toBe(true);
    ed.retrySave(7);
    await tick(0);
    pending[1].resolve(json(200, { content: { text: 'a' } }));
    await tick(0);
    expect(store.has(key(7))).toBe(false);
  });

  it('a save overtaken by a newer edit keeps the draft, now based on what was saved', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    ed.updateBlockContentDebounced(7, { text: 'ab' });
    pending[0].resolve(json(200, { content: { text: 'a' } }));
    await tick(600);
    expect(read(key(7))).toMatchObject({ base: { text: 'a' }, content: { text: 'ab' } });
  });

  it('hiding the page and pagehide write it at once, before the keepalive flush', () => {
    const ed = editor();
    ed.updateBlockContentDebounced(7, { text: 'x' });
    ed.onPageHidden();
    expect(read(key(7)).content).toEqual({ text: 'x' });
    store.clear();
    ed.updateBlockContentDebounced(7, { text: 'y' });
    ed.flushPendingUpdates = vi.fn(() => expect(store.has(key(7))).toBe(true));
    ed._flushPendingUpdates = () => { ed._flushDrafts(); ed.flushPendingUpdates(); };
    ed._flushPendingUpdates();
    expect(ed.flushPendingUpdates).toHaveBeenCalled();
  });

  it('writes nothing for other block types, over 256 KiB, or with no storage', async () => {
    const ed = editor([{ id: 7, type: 'text', content: { text: 'o' } }, { id: 8, type: 'table', content: { columns: [] } }]);
    ed.updateBlockContent(8, { columns: [{ id: 'a' }] });
    ed.updateBlockContent(7, { text: 'x'.repeat(DRAFT_MAX_BYTES + 10) });
    await tick(600);
    expect(store.size).toBe(0);
    vi.stubGlobal('localStorage', { get length() { throw new Error('off'); }, setItem() { throw new Error('full'); }, removeItem() {}, getItem() { return null; }, key() { return null; } });
    ed.updateBlockContent(7, { text: 'small' });
    await expect(tick(600)).resolves.not.toThrow();
  });

  it('deleting a block drops its draft', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(600);
    expect(store.has(key(7))).toBe(true);
    const del = ed.deleteBlock(7);
    await tick(0);
    pending.find((p) => p.init.method === 'DELETE')!.resolve(json(200, {}));
    await del;
    expect(store.has(key(7))).toBe(false);
  });
});

describe('offering drafts on load', () => {
  const put = (id: number, entry: Record<string, unknown>, user = 5, note = 1) =>
    store.set(draftKey(user, note, id), JSON.stringify({ savedAt: Date.now(), ...entry }));

  it('offers Restore when the base is still the stored content and the text differs', () => {
    put(7, { base: { text: 'old' }, content: { text: 'typed' } });
    const ed = editor();
    ed._loadDrafts();
    expect(ed.drafts[7]).toMatchObject({ stale: false, text: 'typed', content: { text: 'typed' } });
  });

  it('compares structurally, so key order does not matter (jsonb)', () => {
    put(7, { base: { b: 1, text: 'old' }, content: { text: 'typed' } });
    const ed = editor([{ id: 7, type: 'text', content: { text: 'old', b: 1 } }]);
    ed._loadDrafts();
    expect(ed.drafts[7].stale).toBe(false);
  });

  it('offers Copy and Dismiss only when the block changed since', () => {
    put(7, { base: { text: 'older' }, content: { text: 'typed' } });
    const ed = editor();
    ed._loadDrafts();
    expect(ed.drafts[7].stale).toBe(true);
    ed.restoreDraft(7);
    expect(pending).toHaveLength(0);
    expect(ed.blocks[0].content.text).toBe('old');
  });

  it('drops, silently, a draft the save already wrote and one for a block that is gone', () => {
    put(7, { base: { text: 'older' }, content: { text: 'old' } });
    put(99, { base: { text: 'a' }, content: { text: 'b' } });
    const ed = editor();
    ed._loadDrafts();
    expect(ed.drafts).toEqual({});
    expect(store.size).toBe(0);
  });

  it("drops another account's drafts and ones older than 30 days, keeps other notes' of this account", () => {
    put(7, { base: { text: 'old' }, content: { text: 'mine' } }, 6);
    put(7, { base: { text: 'old' }, content: { text: 'ancient' }, savedAt: Date.now() - DRAFT_MAX_AGE_MS - 1 });
    put(3, { base: { text: 'old' }, content: { text: 'other note' } }, 5, 2);
    const ed = editor();
    ed._loadDrafts();
    expect(ed.drafts).toEqual({});
    expect([...store.keys()]).toEqual([draftKey(5, 2, 3)]);
  });

  it('Restore puts the text in the editor, saves it and removes the draft; Dismiss only removes it', async () => {
    put(7, { base: { text: 'old' }, content: { text: 'typed' } });
    const ed = editor();
    const reset = vi.fn();
    ed.registerBlockApi(7, { reset });
    ed._loadDrafts();
    const restored = ed.restoreDraft(7);
    expect(reset).toHaveBeenCalledWith({ text: 'typed' }, undefined);
    expect(ed.drafts[7]).toBeUndefined();
    await tick(0);
    expect(pending[0].body).toEqual({ content: { text: 'typed' } });
    pending[0].resolve(json(200, { content: { text: 'typed' } }));
    await restored;
    expect(store.size).toBe(0);

    put(7, { base: { text: 'typed' }, content: { text: 'another' } });
    const second = editor([{ id: 7, type: 'text', content: { text: 'typed' } }]);
    second._loadDrafts();
    second.dismissDraft(7);
    expect(second.drafts[7]).toBeUndefined();
    expect(store.size).toBe(0);
    expect(pending.filter((p) => p.init?.method === 'PUT')).toHaveLength(1);
  });

  it('a failed Restore rolls back to the stored text and keeps what was typed for Retry', async () => {
    put(7, { base: { text: 'old' }, content: { text: 'typed' } });
    const ed = editor();
    ed._loadDrafts();
    const restored = ed.restoreDraft(7);
    await tick(0);
    pending[0].resolve(json(400, { error: 'no' }));
    await restored;
    expect(ed.saveStatus[7]).toBe('error');
    expect(ed.blocks[0].content.text).toBe('old');
    expect(ed._pendingUpdates[7]).toEqual({ text: 'typed' });
  });
});

describe('logout', () => {
  it('removes every draft, whoever it belonged to', () => {
    store.set(draftKey(5, 1, 7), '{}');
    store.set(draftKey(6, 2, 8), '{}');
    store.set('unrelated', 'x');
    clearAllDrafts();
    expect([...store.keys()]).toEqual(['unrelated']);
  });

  it('recognises a form that posts to /logout', () => {
    const form = (action: string | null) => ({ getAttribute: () => action }) as any;
    expect(isLogoutForm(form('/logout'), 'http://x.test/note?id=1')).toBe(true);
    expect(isLogoutForm(form('http://x.test/logout?next=1'), 'http://x.test/note')).toBe(true);
    expect(isLogoutForm(form('/logouts'), 'http://x.test/note')).toBe(false);
    expect(isLogoutForm(form(null), 'http://x.test/note')).toBe(false);
  });

  it('a capturing submit listener clears them before the POST', () => {
    store.set(draftKey(5, 1, 7), '{}');
    vi.stubGlobal('location', { href: 'http://x.test/note?id=1' });
    const doc = new EventTarget();
    installLogoutDraftClear(doc as any);
    const event: any = new Event('submit');
    Object.defineProperty(event, 'target', { value: { getAttribute: () => '/logout' } });
    doc.dispatchEvent(event);
    expect(store.size).toBe(0);
  });

  it('a pagehide flush after the logout submit writes no draft back', () => {
    vi.stubGlobal('location', { href: 'http://x.test/note?id=1' });
    const doc = new EventTarget();
    installLogoutDraftClear(doc as any);
    const ed = editor();
    ed.updateBlockContentDebounced(7, { text: 'typed' });
    const event: any = new Event('submit');
    Object.defineProperty(event, 'target', { value: { getAttribute: () => '/logout' } });
    doc.dispatchEvent(event);
    ed._flushDrafts();
    ed.onPageHidden();
    ed.updateBlockContentDebounced(7, { text: 'typed more' });
    ed._flushDrafts();
    expect([...store.keys()].filter((k) => k.startsWith('mah-block-draft:'))).toEqual([]);
  });
});

describe('a draft offer and a later edit', () => {
  const put = (id: number, entry: Record<string, unknown>) =>
    store.set(draftKey(5, 1, id), JSON.stringify({ savedAt: Date.now(), ...entry }));

  it('turns a restorable offer into Copy and Dismiss only once the block is edited', () => {
    put(7, { base: { text: 'old' }, content: { text: 'typed last visit' } });
    const ed = editor();
    ed._loadDrafts();
    expect(ed.drafts[7].stale).toBe(false);
    ed.updateBlockContentDebounced(7, { text: 'typed now' });
    expect(ed.drafts[7].stale).toBe(true);
    pending.length = 0;
    ed.restoreDraft(7);
    expect(pending).toHaveLength(0);
    expect(ed.blocks[0].content.text).not.toBe('typed last visit');
  });
});

describe('an app block reporting that it has nothing left to save', () => {
  it('idle clears an earlier error so Done is not held', () => {
    const ed = editor([{ id: 7, type: 'app', content: {} }]);
    ed._onAppSaveStatus({ id: 7, status: 'saving' });
    ed._onAppSaveStatus({ id: 7, status: 'error', message: 'The code changed somewhere else after you opened it' });
    expect(ed._failedSaves.has(7)).toBe(true);
    expect(ed.saveError[7]).toBeTruthy();
    ed._onAppSaveStatus({ id: 7, status: 'idle' });
    expect(ed._failedSaves.has(7)).toBe(false);
    expect(ed.saveError[7]).toBeUndefined();
    expect(ed._sending[7]).toBeUndefined();
  });
});
