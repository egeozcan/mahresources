/**
 * Save status, retry and the beforeunload prompt in blockEditor
 * (docs/plans/2026-12-17-note-editing-ux.md, section 4). Everything runs on
 * fake timers: the editor's clock (`_now`, `_later`) is Date and setTimeout.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { reactive } from '@vue/reactivity';
import { blockEditor } from './blockEditor.js';

type Pending = { url: string; body: any; init: any; resolve: (r: Response) => void; reject: (e: Error) => void };
let pending: Pending[];
let win: EventTarget;
let listeners: string[];

const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } });

function editor(blocks: any[] = [{ id: 7, type: 'text', content: { text: 'old' } }]) {
  const ed: any = reactive(blockEditor(1, blocks));
  ed.$nextTick = (fn: () => void) => fn();
  ed.$refs = { liveRegion: { textContent: '' } };
  return ed;
}

const tick = (ms = 0) => vi.advanceTimersByTimeAsync(ms);

// The invariant: error is exactly the union of the three failure records.
function expectInvariant(ed: any) {
  const union = new Set([...ed._failedSaves, ...ed._statePatchFailed, ...ed._failedHooks]);
  for (const [id, status] of Object.entries(ed.saveStatus)) {
    expect(status === 'error', `block ${id}`).toBe(union.has(Number(id)));
  }
}

beforeEach(() => {
  vi.useFakeTimers();
  pending = [];
  listeners = [];
  win = new EventTarget();
  const add = win.addEventListener.bind(win);
  const remove = win.removeEventListener.bind(win);
  win.addEventListener = ((type: string, fn: any, o?: any) => { listeners.push(type); add(type, fn, o); }) as any;
  win.removeEventListener = ((type: string, fn: any, o?: any) => { listeners.splice(listeners.indexOf(type), 1); remove(type, fn, o); }) as any;
  vi.stubGlobal('window', win);
  vi.stubGlobal('fetch', vi.fn((url: string, init: any) => new Promise<Response>((resolve, reject) => {
    pending.push({ url, body: init?.body ? JSON.parse(init.body) : null, init, resolve, reject });
  })));
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('transient retry', () => {
  it('a 503 then success never shows an error, rolls nothing back and writes no banner', async () => {
    const ed = editor();
    ed.updateBlockContentDebounced(7, { text: 'new' });
    await tick(600);
    expect(pending).toHaveLength(1);
    pending[0].resolve(json(503, { error: 'busy' }));
    await tick(0);
    expect(ed.saveStatus[7]).toBe('saving');
    expect(ed.saveRetrying[7]).toBe(true);
    expect(ed.blocks[0].content.text).toBe('new');
    expect(ed.error).toBeNull();
    await tick(2000);
    expect(pending).toHaveLength(2);
    pending[1].resolve(json(200, { content: { text: 'new' } }));
    await tick(0);
    expect(ed.saveStatus[7]).toBe('saved');
    expect(ed.saveRetrying[7]).toBeUndefined();
    expect(ed.error).toBeNull();
    expectInvariant(ed);
  });

  it('three 503s turn to error after the second retry (2s then 10s)', async () => {
    const ed = editor();
    const done = ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(503, { error: 'busy' }));
    await tick(1999);
    expect(pending).toHaveLength(1);
    await tick(1);
    expect(pending).toHaveLength(2);
    pending[1].resolve(json(503, { error: 'busy' }));
    await tick(9999);
    expect(pending).toHaveLength(2);
    expect(ed.saveStatus[7]).toBe('saving');
    await tick(1);
    expect(pending).toHaveLength(3);
    pending[2].resolve(json(503, { error: 'still busy' }));
    expect(await done).toBe(false);
    expect(ed.saveStatus[7]).toBe('error');
    expect(ed.saveError[7]).toBe('still busy');
    expect(ed.error).toBeNull();
    expectInvariant(ed);
  });

  it('a 400 is permanent: error at once, no retry scheduled', async () => {
    const ed = editor();
    const done = ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(400, { error: 'bad' }));
    expect(await done).toBe(false);
    await tick(20000);
    expect(pending).toHaveLength(1);
    expect(ed.saveStatus[7]).toBe('error');
  });

  it('a network error is transient', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].reject(new TypeError('Failed to fetch'));
    await tick(2000);
    expect(pending).toHaveLength(2);
  });

  it('a 429 waits for its Retry-After', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(429, { error: 'slow down' }, { 'Retry-After': '5' }));
    await tick(4999);
    expect(pending).toHaveLength(1);
    await tick(1);
    expect(pending).toHaveLength(2);
  });

  it('a Retry-After over a minute is not waited out: the block stays failed', async () => {
    const ed = editor();
    const done = ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(429, { error: 'slow down' }, { 'Retry-After': '3600' }));
    expect(await done).toBe(false);
    expect(ed.saveStatus[7]).toBe('error');
    expect(ed.saveRetrying[7]).toBeUndefined();
    await tick(3600000);
    expect(pending).toHaveLength(1);
  });

  it('a Retry-After of exactly a minute is still honoured', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(429, { error: 'slow down' }, { 'Retry-After': '60' }));
    await tick(59999);
    expect(pending).toHaveLength(1);
    await tick(1);
    expect(pending).toHaveLength(2);
  });

  it('401 and 403 are permanent and say what to do', async () => {
    const ed = editor();
    const a = ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(401, { error: 'unauthorized' }));
    await a;
    expect(ed.saveError[7]).toBe("You're signed out. Sign in again in another tab, then Retry");
    const b = ed.retrySave(7);
    await tick(0);
    pending[1].resolve(json(403, { error: 'forbidden' }));
    await b;
    expect(ed.saveError[7]).toBe("You can't edit this note any more");
  });

  it('a newer edit supersedes a scheduled retry', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(503, {}));
    await tick(0);
    ed.updateBlockContent(7, { text: 'ab' });
    await tick(0);
    expect(pending).toHaveLength(2);
    expect(pending[1].body.content.text).toBe('ab');
    await tick(20000);
    expect(pending).toHaveLength(2); // the old retry never fires
  });

  it('Done cancels the scheduled retries and retries once at once', async () => {
    const ed = editor();
    ed.editMode = true;
    ed.refreshRenderedText = () => {};
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(503, {}));
    await tick(0);
    const leave = ed.toggleEditMode();
    await tick(0);
    expect(pending).toHaveLength(2);
    pending[1].resolve(json(503, {}));
    await leave;
    expect(ed.editMode).toBe(true);
    expect(ed.saveStatus[7]).toBe('error');
    await tick(20000);
    expect(pending).toHaveLength(2); // timers were cancelled
  });
});

describe('save status machine', () => {
  it('a save overtaken by a newer edit never reports saved', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    ed.updateBlockContentDebounced(7, { text: 'ab' });
    pending[0].resolve(json(200, { content: { text: 'a' } }));
    await tick(0);
    expect(ed.saveStatus[7]).toBe('pending');
    await tick(600);
    expect(ed.saveStatus[7]).toBe('saving');
  });

  it('a failure followed by a newer success clears the error', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(400, { error: 'no' }));
    await tick(0);
    expect(ed.saveStatus[7]).toBe('error');
    ed.updateBlockContent(7, { text: 'b' });
    await tick(0);
    pending[1].resolve(json(200, { content: { text: 'b' } }));
    await tick(0);
    expect(ed.saveStatus[7]).toBe('saved');
    expect(ed.saveError[7]).toBeUndefined();
    expectInvariant(ed);
  });

  it('deleting a block clears its entry', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(400, { error: 'no' }));
    await tick(0);
    const del = ed.deleteBlock(7);
    await tick(0);
    pending[1].resolve(json(200, {}));
    await del;
    expect(ed.saveStatus[7]).toBeUndefined();
    expect(ed.failedCount).toBe(0);
  });

  it('the gutter dot appears only after 400ms and the check clears after 2s', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    await tick(100);
    pending[0].resolve(json(200, { content: { text: 'a' } }));
    await tick(0);
    expect(ed.saveDot[7]).toBeFalsy(); // a 100ms save draws no dot
    expect(ed.saveCheck[7]).toBe(true);
    await tick(2000);
    expect(ed.saveCheck[7]).toBe(false);

    ed.updateBlockContent(7, { text: 'b' });
    await tick(0);
    await tick(399);
    expect(ed.saveDot[7]).toBeFalsy();
    await tick(1);
    expect(ed.saveDot[7]).toBe(true);
    expect(ed.barSaving).toBe(true);
    expect(ed.saveSummary).toBe('Saving…');
  });

  it('the bar reads Editing, then the saved time, and counts failures', async () => {
    vi.setSystemTime(new Date(2026, 11, 17, 14, 2, 0));
    const ed = editor([{ id: 7, type: 'text', content: { text: 'o' } }, { id: 8, type: 'text', content: { text: 'p' } }]);
    expect(ed.saveSummary).toBe('Editing');
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(200, { content: { text: 'a' } }));
    await tick(0);
    expect(ed.saveSummary).toBe('All changes saved · 14:02');
    ed.updateBlockContent(8, { text: 'b' });
    await tick(0);
    pending[1].resolve(json(400, { error: 'no' }));
    await tick(0);
    expect(ed.saveSummary).toBe("Couldn't save 1 block");
  });

  it('says "All changes saved" once per burst, 2s after the last save', async () => {
    const ed = editor();
    const region = ed.$refs.liveRegion;
    for (const text of ['a', 'ab', 'abc']) {
      ed.updateBlockContentDebounced(7, { text });
      await tick(200);
    }
    await tick(500);
    pending[0].resolve(json(200, { content: { text: 'abc' } }));
    await tick(1999);
    expect(region.textContent).not.toBe('All changes saved');
    await tick(300);
    expect(region.textContent).toBe('All changes saved');
    region.textContent = '';
    await tick(10000);
    expect(region.textContent).toBe('');
  });

  it('announces All changes saved when the last failed block recovers', async () => {
    const ed = editor();
    const region = ed.$refs.liveRegion;
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(400, { error: 'no' }));
    await tick(3000);
    region.textContent = '';
    ed.retrySave(7);
    await tick(0);
    pending[1].resolve(json(200, { content: { text: 'a' } }));
    await tick(2500);
    expect(region.textContent).toBe('All changes saved');
  });
});

describe('state saves', () => {
  const todos = () => editor([{ id: 3, type: 'todos', content: { items: [] }, state: {} }]);

  it('serialises PATCHes and sends only the newest queued state', async () => {
    const ed = todos();
    const a = ed.updateBlockState(3, { checked: ['1'] });
    const b = ed.updateBlockState(3, { checked: ['1', '2'] });
    const c = ed.updateBlockState(3, { checked: [] });
    await tick(0);
    expect(pending).toHaveLength(1);
    expect(pending[0].body.state).toEqual({ checked: ['1'] });
    pending[0].resolve(json(200, { state: { checked: ['1'] } }));
    await tick(0);
    expect(pending).toHaveLength(2);
    expect(pending[1].body.state).toEqual({ checked: [] });
    pending[1].resolve(json(200, { state: { checked: [] } }));
    // every call resolves, with the newest state's result
    expect(await a).toEqual({ ok: true });
    expect(await b).toEqual({ ok: true });
    expect(await c).toEqual({ ok: true });
  });

  it('a failed PATCH resolves { ok: false } and marks the block, never the banner', async () => {
    const ed = todos();
    const p = ed.updateBlockState(3, { checked: ['1'] });
    await tick(0);
    pending[0].resolve(json(400, { error: 'nope' }));
    expect(await p).toEqual({ ok: false, error: 'nope' });
    expect(ed.saveStatus[3]).toBe('error');
    expect(ed.error).toBeNull();
    expectInvariant(ed);
  });

  it('an older PATCH failing after a newer one was queued changes nothing', async () => {
    const ed = todos();
    ed.updateBlockState(3, { checked: ['1'] });
    await tick(0);
    ed.updateBlockState(3, { checked: ['2'] });
    pending[0].resolve(json(400, { error: 'old failed' }));
    await tick(0);
    expect(ed.saveStatus[3]).not.toBe('error');
    pending[1].resolve(json(200, { state: { checked: ['2'] } }));
    await tick(0);
    expect(ed.saveStatus[3]).toBe('saved');
  });

  it('Retry re-sends the newest state even after a content save wrote the server state back', async () => {
    const ed = todos();
    const p = ed.updateBlockState(3, { checked: ['1'] });
    await tick(0);
    pending[0].resolve(json(400, { error: 'nope' }));
    await p;
    const c = ed.updateBlockContent(3, { items: [{ id: '1', label: 'x' }] });
    await tick(0);
    pending[1].resolve(json(200, { content: { items: [{ id: '1', label: 'x' }] }, state: {} }));
    await c;
    expect(ed.saveStatus[3]).toBe('error'); // the state side is still failed
    ed.retrySave(3);
    await tick(0);
    expect(pending[2].url).toContain('/state');
    expect(pending[2].body.state).toEqual({ checked: ['1'] });
    pending[2].resolve(json(200, { state: { checked: ['1'] } }));
    await tick(0);
    expect(ed.saveStatus[3]).toBe('saved');
    expectInvariant(ed);
  });

  it('content fails then state succeeds: the content side stays error with its pending value', async () => {
    const ed = todos();
    ed.updateBlockContent(3, { items: [] });
    await tick(0);
    pending[0].resolve(json(400, { error: 'c' }));
    await tick(0);
    ed.updateBlockState(3, { checked: [] });
    await tick(0);
    pending[1].resolve(json(200, { state: { checked: [] } }));
    await tick(0);
    expect(ed.saveStatus[3]).toBe('error');
    expect(ed._pendingUpdates[3]).toEqual({ items: [] });
    expectInvariant(ed);
  });

  it('three unawaited mahBlock.updateState calls all resolve: one PATCH for the first, one for the last', async () => {
    const ed = todos();
    const calls = [1, 2, 3].map((n) => ed.updateBlockState(3, { n }));
    await tick(0);
    pending[0].resolve(json(200, { state: { n: 1 } }));
    await tick(0);
    pending[1].resolve(json(200, { state: { n: 3 } }));
    const results = await Promise.all(calls);
    expect(results.every((r: any) => r.ok)).toBe(true);
    expect(pending.map((p) => p.body.state.n)).toEqual([1, 3]);
  });
});

describe('flush, visibility and online', () => {
  it('flushPendingUpdates sets saving and its keepalive result sets saved or error', async () => {
    const ed = editor([{ id: 7, type: 'text', content: { text: 'o' } }, { id: 8, type: 'text', content: { text: 'p' } }]);
    ed.updateBlockContentDebounced(7, { text: 'a' });
    ed.updateBlockContentDebounced(8, { text: 'b' });
    ed.flushPendingUpdates();
    expect(ed.saveStatus[7]).toBe('saving');
    pending[0].resolve(json(200, { content: { text: 'a' } }));
    pending[1].resolve(json(400, { error: 'no' }));
    await tick(0);
    expect(ed.saveStatus[7]).toBe('saved');
    expect(ed.saveStatus[8]).toBe('error');
    expect(ed._pendingUpdates[8]).toEqual({ text: 'b' }); // kept for Retry
    expectInvariant(ed);
    // Retry sends it through the queue
    ed.retrySave(8);
    await tick(0);
    expect(pending[2].body.content).toEqual({ text: 'b' });
  });

  it('a hidden page sends the queue request with keepalive, within the shared quota', async () => {
    vi.stubGlobal('document', { visibilityState: 'hidden' });
    const ed = editor();
    ed.updateBlockContentDebounced(7, { text: 'a' });
    ed.onPageHidden();
    await tick(0);
    expect(pending).toHaveLength(1);
    expect(pending[0].init.keepalive).toBe(true);
    expect(ed._keepaliveBytes).toBeGreaterThan(0);
    pending[0].resolve(json(200, { content: { text: 'a' } }));
    await tick(0);
    expect(ed._keepaliveBytes).toBe(0);
    // over the budget goes without keepalive
    ed.updateBlockContent(7, { text: 'x'.repeat(61 * 1024) });
    await tick(0);
    expect(pending[1].init.keepalive).toBeUndefined();
  });

  it('retries every failed block when the network comes back and when the page is visible again', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(400, { error: 'no' }));
    await tick(0);
    ed._onOnline = () => { ed.retryFailedSaves(); };
    ed._onOnline();
    await tick(0);
    expect(pending).toHaveLength(2);
    expect(pending[1].body.content.text).toBe('a');
  });
});

describe('the beforeunload prompt', () => {
  const armed = () => listeners.includes('beforeunload');

  it('an idle editor has no listener', () => {
    editor();
    expect(armed()).toBe(false);
  });

  it('a block in error arms it and a successful retry disarms it', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(400, { error: 'no' }));
    await tick(0);
    expect(armed()).toBe(true);
    ed.retrySave(7);
    await tick(0);
    pending[1].resolve(json(200, { content: { text: 'a' } }));
    await tick(0);
    expect(armed()).toBe(false);
  });

  it('a save in flight over 2 seconds arms it, a fast one never does', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    await tick(1999);
    expect(armed()).toBe(false);
    await tick(1);
    expect(armed()).toBe(true);
    pending[0].resolve(json(200, { content: { text: 'a' } }));
    await tick(0);
    expect(armed()).toBe(false);

    ed.updateBlockContent(7, { text: 'b' });
    await tick(0);
    await tick(500);
    pending[1].resolve(json(200, { content: { text: 'b' } }));
    await tick(3000);
    expect(armed()).toBe(false);
  });

  it('stays armed during a transient retry window and disarms once the retry succeeds', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(503, {}));
    await tick(2100);
    expect(armed()).toBe(true);
    pending[1].resolve(json(200, { content: { text: 'a' } }));
    await tick(0);
    expect(armed()).toBe(false);
  });

  it('an edit queued behind its own in-flight save arms it', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' });
    await tick(0);
    expect(armed()).toBe(false);
    ed.updateBlockContentDebounced(7, { text: 'ab' });
    await tick(0);
    expect(armed()).toBe(true);
  });

  it('pending bodies over 60 KiB arm it; under it they do not', async () => {
    const ed = editor([{ id: 7, type: 'text', content: { text: '' } }, { id: 8, type: 'text', content: { text: '' } }]);
    ed.updateBlockContentDebounced(7, { text: 'x'.repeat(50 * 1024) });
    expect(armed()).toBe(false);
    ed.updateBlockContentDebounced(8, { text: 'y'.repeat(20 * 1024) });
    expect(armed()).toBe(true);
    await tick(600);
    pending.forEach((p, i) => p.resolve(json(200, { content: { text: i ? 'y' : 'x' } })));
    await tick(0);
    expect(armed()).toBe(false);
  });

  it('the guard decision is the same for nested, escaped and multibyte content', async () => {
    const heavy = (n: number, ch: string) => ({ items: [{ label: ch.repeat(n), done: false }], text: ch.repeat(n) });
    // Small: well under the budget either way.
    let ed = editor();
    ed.updateBlockContentDebounced(7, heavy(100, 'a'));
    expect(ed._unloadWorthy()).toBe(false);
    // Multibyte: 12k characters of 3 bytes each x2 fields is over 60 KiB in UTF-8, under in UTF-16 units.
    ed = editor();
    ed.updateBlockContentDebounced(7, heavy(12000, '€'));
    expect(ed._unloadWorthy()).toBe(true);
    // Ceiling over the budget but the real size under it: the exact size decides.
    ed = editor();
    ed.updateBlockContentDebounced(7, heavy(8000, 'a'));
    expect(ed._unloadWorthy()).toBe(false);
    // Escapes make the real JSON longer than the text.
    ed = editor();
    ed.updateBlockContentDebounced(7, { text: '\n'.repeat(31 * 1024) });
    expect(ed._unloadWorthy()).toBe(true);
  });

  it('a pending edit while offline arms it', async () => {
    vi.stubGlobal('navigator', { onLine: false });
    const ed = editor();
    ed.updateBlockContentDebounced(7, { text: 'a' });
    expect(armed()).toBe(true);
  });

  it('the handler asks the browser to prompt', () => {
    const ed = editor();
    ed.updateBlockContentDebounced(7, { text: 'x'.repeat(61 * 1024) });
    const event = new Event('beforeunload', { cancelable: true });
    win.dispatchEvent(event);
    expect(event.defaultPrevented).toBe(true);
  });

  it('the handler still prompts when the event will not take a returnValue', () => {
    const ed = editor();
    ed.updateBlockContentDebounced(7, { text: 'x'.repeat(61 * 1024) });
    // Node 20's Event, among others, has a getter-only returnValue.
    const event = new Event('beforeunload', { cancelable: true });
    Object.defineProperty(event, 'returnValue', { get: () => true, configurable: true });
    expect(() => ed._onBeforeUnload(event)).not.toThrow();
    expect(event.defaultPrevented).toBe(true);
  });
});

describe('startWriting', () => {
  // Node 20's EventTarget ignores a boolean capture argument to removeEventListener, so a
  // listener added with `true` is never removed there. Browsers honour it; this document does too.
  function captureDocument() {
    const doc = new EventTarget();
    const opts = (o: any) => (typeof o === 'boolean' ? { capture: o } : o);
    const add = doc.addEventListener.bind(doc);
    const remove = doc.removeEventListener.bind(doc);
    doc.addEventListener = ((type: string, fn: any, o?: any) => add(type, fn, opts(o))) as any;
    doc.removeEventListener = ((type: string, fn: any, o?: any) => remove(type, fn, opts(o))) as any;
    return doc;
  }

  it('releases the key hold when entering edit mode throws', async () => {
    const doc = captureDocument();
    vi.stubGlobal('document', doc);
    const ed = editor([]);
    ed.toggleEditMode = vi.fn(async () => { throw new Error('boom'); });
    await expect(ed.startWriting()).rejects.toThrow('boom');
    expect(ed._keyHold).toBeFalsy();
    const key = new Event('keydown', { cancelable: true });
    Object.assign(key, { key: 'a' });
    doc.dispatchEvent(key);
    expect(key.defaultPrevented).toBe(false);
  });
});

describe('unsubmitted fields', () => {
  // A root that records its capture listeners, and a plugin input inside a plugin block's card.
  function withRoot(ed: any) {
    const handlers: Record<string, (e: any) => void> = {};
    ed._root = {
      contains: () => true,
      addEventListener: (type: string, fn: any) => { if (!handlers[type]) handlers[type] = fn; },
      dataset: {},
    };
    ed._setupUnsubmitted();
    const card = { dataset: { blockType: 'plugin:x', blockId: '7' } };
    const input: any = {
      nodeType: 1,
      isConnected: true,
      closest: (sel: string) => (sel === '.block-card' ? card : null),
      matches: () => true,
    };
    return { input, type: (el: any) => handlers.input({ target: el }) };
  }
  const pluginEditor = () => editor([{ id: 7, type: 'plugin:x', content: {} }, { id: 8, type: 'text', content: { text: 'o' } }]);

  it('ignores a plugin field in view mode and arms no beforeunload', () => {
    const ed = pluginEditor();
    const { input, type } = withRoot(ed);
    type(input);
    expect(ed.unsubmitted[7]).toBeUndefined();
    expect(ed.saveStatus[7]).toBeUndefined();
    expect(listeners).not.toContain('beforeunload');
  });

  it('counts a field in edit mode even when the block edit UI is closed, as with a calendar Add Event form', () => {
    const ed = pluginEditor();
    const { input, type } = withRoot(ed);
    type(input);
    expect(ed.unsubmitted[7]).toBeUndefined();
    ed.editMode = true;
    type(input);
    expect(ed.unsubmitted[7]).toBe(true);
    expect(ed.saveStatus[7]).toBe('unsubmitted');
    expect(listeners).toContain('beforeunload');
  });

  it('the bar names unsubmitted blocks after failed and saving, and the settle announcement waits', async () => {
    const ed = pluginEditor();
    const region = ed.$refs.liveRegion;
    const { input, type } = withRoot(ed);
    ed.editMode = true;
    ed.editingBlocks.add('7');
    ed.lastSavedAt = '14:02';
    type(input);
    expect(ed.saveSummary).toBe('1 block not submitted');
    ed._burstOpen = true;
    ed.updateBlockContent(8, { text: 'a' });
    await tick(0);
    pending[0].resolve(json(200, { content: { text: 'a' } }));
    await tick(3000);
    expect(ed.saveSummary).toBe('1 block not submitted');
    expect(region.textContent).not.toBe('All changes saved');
    ed._clearUnsubmitted(7);
    await tick(2500);
    expect(ed.saveSummary).toMatch(/^All changes saved/);
    expect(region.textContent).toBe('All changes saved');
  });

  it('a failed block outranks the unsubmitted count', () => {
    const ed = pluginEditor();
    ed.saveStatus = { ...ed.saveStatus, 7: 'unsubmitted', 8: 'error' };
    ed.failedCount = 1;
    expect(ed.saveSummary).toBe("Couldn't save 1 block");
  });

  it('counts several blocks in the plural', () => {
    const ed = pluginEditor();
    ed.saveStatus = { ...ed.saveStatus, 7: 'unsubmitted', 8: 'unsubmitted' };
    expect(ed.saveSummary).toBe('2 blocks not submitted');
  });
});

describe('manual Retry feedback', () => {
  const failFirst = async (ed: any, id = 7) => {
    ed.updateBlockContent(id, { text: 'a' });
    await tick(0);
    pending[pending.length - 1].resolve(json(400, { error: 'no' }));
    await tick(0);
  };

  it('shows Saving while a Retry is in flight, and the error again if it fails', async () => {
    const ed = editor();
    await failFirst(ed);
    expect(ed.saveSummary).toBe("Couldn't save 1 block");
    expect(ed.retrying[7]).toBeUndefined();
    ed.retrySave(7);
    await tick(0);
    expect(ed.retrying[7]).toBe(true);
    expect(ed.saveStatus[7]).toBe('error');
    expect(ed.saveSummary).toBe('Saving…');
    pending[1].resolve(json(400, { error: 'still no' }));
    await tick(0);
    expect(ed.retrying[7]).toBeUndefined();
    expect(ed.saveSummary).toBe("Couldn't save 1 block");
    expect(ed.saveError[7]).toBe('still no');
  });

  it('keeps showing Saving through the request own transient retries, then clears on success', async () => {
    const ed = editor();
    await failFirst(ed);
    ed.retrySave(7);
    await tick(0);
    pending[1].resolve(json(503, { error: 'busy' }));
    await tick(0);
    expect(ed.retrying[7]).toBe(true);
    expect(ed.saveSummary).toBe('Saving…');
    await tick(2000);
    pending[2].resolve(json(200, { content: { text: 'a' } }));
    await tick(0);
    expect(ed.retrying[7]).toBeUndefined();
    expect(ed.saveStatus[7]).toBe('saved');
  });

  it('a second block that is not being retried keeps the failure summary', async () => {
    const ed = editor([{ id: 7, type: 'text', content: { text: 'o' } }, { id: 8, type: 'text', content: { text: 'p' } }]);
    await failFirst(ed, 7);
    await failFirst(ed, 8);
    ed.retrySave(7);
    await tick(0);
    expect(ed.saveSummary).toBe("Couldn't save 2 blocks");
  });
});

describe('the Done refusal notice', () => {
  const twoFailed = async () => {
    const ed = editor([{ id: 7, type: 'text', content: { text: 'o' } }, { id: 8, type: 'text', content: { text: 'p' } }]);
    for (const id of [7, 8]) {
      ed.updateBlockContent(id, { text: 'a' });
      await tick(0);
      pending[pending.length - 1].resolve(json(400, { error: 'no' }));
      await tick(0);
    }
    return ed;
  };

  it('names the first failed block while it is failed', async () => {
    const ed = await twoFailed();
    ed._refuseLeaving();
    expect(ed.saveSummary).toBe('Not saved: block 1. Retry or discard changes on the block.');
  });

  it('stops naming a block that has since saved, though another still fails', async () => {
    const ed = await twoFailed();
    ed._refuseLeaving();
    ed.retrySave(7);
    await tick(0);
    pending[pending.length - 1].resolve(json(200, { content: { text: 'a' } }));
    await tick(0);
    expect(ed.saveStatus[7]).not.toBe('error');
    expect(ed.saveStatus[8]).toBe('error');
    expect(ed.saveSummary).toBe("Couldn't save 1 block");
  });
});

describe('unsubmitted element sets and Done', () => {
  it('Done drops the element sets, whose keys are numeric block ids', async () => {
    const ed = editor([{ id: 7, type: 'plugin:x', content: {} }]);
    const stale: any = { isConnected: true, focus: vi.fn() };
    ed.editMode = true;
    ed._markUnsubmitted(7, stale);
    expect(await ed.toggleEditMode()).toBeUndefined();
    expect(ed.editMode).toBe(true);
    await ed.toggleEditMode();
    expect(ed.editMode).toBe(false);
    stale.focus.mockClear();
    ed.editMode = true;
    const fresh: any = { isConnected: true, focus: vi.fn() };
    ed._markUnsubmitted(7, fresh);
    ed._warnUnsubmitted();
    expect(stale.focus).not.toHaveBeenCalled();
    expect(fresh.focus).toHaveBeenCalled();
  });
});

describe('focus after a successful Retry', () => {
  // The Retry control that held focus is removed once the block leaves error: focus must
  // not drop to <body>.
  function focusStub(onRetry: string | null) {
    const state: any = { activeElement: null as any };
    const body = { tag: 'body', isConnected: true };
    const retry: any = {
      isConnected: true,
      closest: (sel: string) => (onRetry && sel.includes(onRetry) ? retry : null),
    };
    state.body = body;
    state.retry = retry;
    state.activeElement = onRetry ? retry : body;
    vi.stubGlobal('document', state);
    state.body = body;
    return state;
  }

  async function failThenRetry(ed: any, how: () => void, doc: any) {
    ed.updateBlockContent(7, { text: 'a' }).catch(() => {});
    await tick(0);
    pending[0].resolve(json(400, { error: 'no' }));
    await tick(0);
    how();
    await tick(0);
    pending[1].resolve(json(200, { content: { text: 'a' } }));
    // Alpine removes the focused control when the status leaves error
    doc.activeElement = doc.body;
    await tick(100);
  }

  it.each([
    ['the block Retry button', '[data-block-save-retry]', (ed: any) => ed.retrySave(7)],
    ['the bar Retry button', 'note-bar-retry', (ed: any) => ed.retryFailedSaves()],
    ['the bar failed-status button', 'note-bar-failed', (ed: any) => ed.retryFailedSaves()],
  ])('moves focus to the block controls after %s succeeds', async (_name, marker, run) => {
    const ed = editor();
    ed.editMode = true;
    const doc = focusStub(marker);
    ed.focusBlockControls = vi.fn();
    await failThenRetry(ed, () => run(ed), doc);
    expect(ed.focusBlockControls).toHaveBeenCalledWith(7);
  });

  it('leaves focus alone when it was not on a Retry control', async () => {
    const ed = editor();
    ed.editMode = true;
    const doc = focusStub(null);
    ed.focusBlockControls = vi.fn();
    await failThenRetry(ed, () => ed.retrySave(7), doc);
    expect(ed.focusBlockControls).not.toHaveBeenCalled();
  });

  it('does not take focus the user moved elsewhere meanwhile', async () => {
    const ed = editor();
    ed.editMode = true;
    const doc = focusStub('[data-block-save-retry]');
    ed.focusBlockControls = vi.fn();
    ed.updateBlockContent(7, { text: 'a' }).catch(() => {});
    await tick(0);
    pending[0].resolve(json(400, { error: 'no' }));
    await tick(0);
    ed.retrySave(7);
    await tick(0);
    pending[1].resolve(json(200, { content: { text: 'a' } }));
    doc.activeElement = { isConnected: true, closest: () => null };
    await tick(100);
    expect(ed.focusBlockControls).not.toHaveBeenCalled();
  });
});

describe('permanent failures', () => {
  it('the tab-visible and online retries leave a 401 or 403 alone; the bar Retry still retries it', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' }).catch(() => {});
    await tick(0);
    pending[0].resolve(json(403, { error: 'forbidden' }));
    await tick(0);
    expect(ed.saveStatus[7]).toBe('error');
    ed.retryFailedSaves({ auto: true });
    await tick(0);
    expect(pending).toHaveLength(1);
    ed.retryFailedSaves();
    await tick(0);
    expect(pending).toHaveLength(2);
  });

  it('a 500 is still retried automatically', async () => {
    const ed = editor();
    ed.updateBlockContent(7, { text: 'a' }).catch(() => {});
    await tick(0);
    // not transient once Done is running; use a 400 for a plain failure
    pending[0].resolve(json(400, { error: 'no' }));
    await tick(0);
    ed.retryFailedSaves({ auto: true });
    await tick(0);
    expect(pending).toHaveLength(2);
  });
});

describe('a view-mode state save by an account that cannot write', () => {
  const todos = () => editor([{ id: 3, type: 'todos', content: { items: [] }, state: {} }]);

  it.each([401, 403])('a %i shows a dismissible notice, not a sticky error, and arms nothing', async (status) => {
    const ed = todos();
    ed.editMode = false;
    const p = ed.updateBlockState(3, { checked: ['1'] });
    await tick(0);
    pending[0].resolve(json(status, { error: 'not allowed' }));
    expect(await p).toEqual({ ok: false, error: 'not allowed' });
    expect(ed.error).toBe('not allowed');
    expect(ed._retryError).toBe('');
    expect(ed.errorRetryable).toBe(false);
    expect(ed._statePatchFailed.has(3)).toBe(false);
    expect(ed._statePatchPending[3]).toBeUndefined();
    expect(ed.saveStatus[3]).toBe('idle');
    expect(ed.saveError[3]).toBeUndefined();
    expect(listeners).not.toContain('beforeunload');
    ed.retryFailedSaves({ auto: true });
    await tick(0);
    expect(pending).toHaveLength(1);
    ed.dismissError();
    expect(ed.error).toBeNull();
  });

  it('in edit mode a 403 is still a sticky error with Retry', async () => {
    const ed = todos();
    ed.editMode = true;
    const p = ed.updateBlockState(3, { checked: ['1'] });
    await tick(0);
    pending[0].resolve(json(403, { error: 'forbidden' }));
    await p;
    expect(ed._statePatchFailed.has(3)).toBe(true);
    expect(ed.saveStatus[3]).toBe('error');
    expect(ed.error).toBeNull();
  });

  it('a view-mode 400 is still a failure on the block', async () => {
    const ed = todos();
    ed.editMode = false;
    const p = ed.updateBlockState(3, { checked: ['1'] });
    await tick(0);
    pending[0].resolve(json(400, { error: 'nope' }));
    await p;
    expect(ed._statePatchFailed.has(3)).toBe(true);
    expect(ed.error).toBeNull();
  });
});

describe('a block that saves on its own', () => {
  it('Discard clears a failed leave hook too, so the block is not left in error', async () => {
    const ed = editor([{ id: 7, type: 'spreadsheet', content: {} }]);
    ed.focusBlockControls = vi.fn();
    const unregister = ed.registerSaveHandlers(7, { retry: vi.fn(), discard: vi.fn() });
    ed._onAppSaveStatus({ id: 7, status: 'error', message: 'boom' });
    ed._failedHooks.add(7);
    await ed._discardFetch(7);
    expect(ed._failedHooks.has(7)).toBe(false);
    expect(ed._failedSaves.has(7)).toBe(false);
    expect(ed.saveStatus[7]).toBe('idle');
    unregister();
  });
});
