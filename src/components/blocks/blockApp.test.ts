/**
 * The owner's note app panel (blockApp.js): the races between its reads and saves,
 * the first-publish diff and the answers the server gives to a grant save.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { reactive } from '@vue/reactivity';
import { blockApp } from './blockApp.js';

beforeEach(() => {
  vi.stubGlobal('window', Object.assign(new EventTarget(), { location: { search: '' } }));
  // focusWhenShown looks for the control to focus; nothing is rendered here.
  const body = {};
  vi.stubGlobal('document', { body, activeElement: body, querySelector: () => null });
  vi.stubGlobal('requestAnimationFrame', () => 0);
});
afterEach(() => vi.unstubAllGlobals());

const flush = () => new Promise((r) => setTimeout(r, 0));

function gate<T = void>() {
  let open!: (v: T) => void;
  const promise = new Promise<T>((r) => { open = r; });
  return { promise, open };
}

const json = (status: number, data: unknown) => ({ ok: status >= 200 && status < 300, status, json: async () => data }) as Response;

function grant(over: Record<string, unknown> = {}) {
  return {
    id: 1, name: 'rsvps', kind: 'collection', label: 'RSVPs', version: 3, state: 'enabled',
    config: { groupId: 9, titleField: 'name', permissions: ['list'], maxEntries: 10, fields: [{ name: 'name', type: 'string' }] },
    summary: { lines: [], firstLine: '' }, ...over,
  };
}

function view(over: Record<string, unknown> = {}) {
  return {
    blockId: 7, noteId: 1, title: 'App', lang: 'en', html: '<p>x</p>', shared: true, paused: false,
    draftContentHash: 'h1', publishedContentHash: 'p1', draftDiffersFromPublished: false,
    grants: [grant()], lint: { errors: [], warnings: [] }, check: null, health: null, exposure: { notShared: [] },
    ...over,
  };
}

function panel(v: any = view()) {
  const c: any = reactive(blockApp(() => ({ id: 7 }), { canEdit: true, assetVersion: '' }));
  c.view = v;
  c.loading = false;
  c.syncEditors();
  c.askConfirm = vi.fn(async () => true);
  return c;
}

describe('saving code', () => {
  it('text typed while the save is in flight stays an unsaved edit, against the new base hash', async () => {
    const c = panel();
    c.editor.html = '<p>one</p>';
    const put = gate<Response>();
    vi.stubGlobal('fetch', vi.fn((url: string, init: any) => {
      if (init.method === 'PUT') return put.promise;
      return Promise.resolve(json(200, view({ html: '<p>one</p>', draftContentHash: 'h2' })));
    }));
    const saving = c.saveCode();
    await flush();
    c.editor.html = '<p>one two</p>';
    put.open(json(200, { contentHash: 'h2' }));
    await saving;
    expect(c.editor.html).toBe('<p>one two</p>');
    expect(c.editor.savedHtml).toBe('<p>one</p>');
    expect(c.codeDirty).toBe(true);
    expect(c.editor.baseHash).toBe('h2');
  });
});

describe('reporting save status to the block editor', () => {
  const statuses = () => {
    const seen: string[] = [];
    return { seen, root: Object.assign(new EventTarget(), {}) as EventTarget, listen(root: EventTarget) { root.addEventListener('block-save-status', (e: any) => seen.push(e.detail.status)); } };
  };

  it('a 409, then Load current code, ends with idle so the failure clears', async () => {
    const c = panel();
    const s = statuses();
    s.listen(s.root);
    c._root = s.root;
    c.editor.html = '<p>mine</p>';
    vi.stubGlobal('fetch', vi.fn((url: string, init: any) =>
      Promise.resolve(init.method === 'PUT' ? json(409, { error: 'stale' }) : json(200, view({ html: '<p>theirs</p>', draftContentHash: 'h9' })))));
    await c.saveCode();
    expect(s.seen).toEqual(['saving', 'error']);
    await c.loadCurrentCode();
    expect(s.seen).toEqual(['saving', 'error', 'idle']);
    expect(c.codeDirty).toBe(false);
  });

  it('a save with nothing to save reports idle (Retry or Done after a hand revert)', async () => {
    const c = panel();
    const s = statuses();
    s.listen(s.root);
    c._root = s.root;
    await c.saveCode();
    expect(s.seen).toEqual(['idle']);
  });

  it('a save already running reports nothing', async () => {
    const c = panel();
    const s = statuses();
    s.listen(s.root);
    c._root = s.root;
    c.editor.busy = true;
    await c.saveCode();
    expect(s.seen).toEqual([]);
  });
});

describe('the grants editor', () => {
  it('text typed while a dry run is in flight is not covered by the review, and saving reviews again', async () => {
    const c = panel();
    const dry = gate<Response>();
    const calls: any[] = [];
    vi.stubGlobal('fetch', vi.fn((url: string, init: any) => {
      const body = JSON.parse(init.body);
      calls.push(body);
      if (body.dryRun && calls.filter((b) => b.dryRun).length === 1) return dry.promise;
      if (body.dryRun) return Promise.resolve(json(200, { takenOffline: [], removed: [], grants: [] }));
      return Promise.resolve(json(200, { grants: [{ name: 'rsvps', version: 4 }], takenOffline: [], removed: [] }));
    }));
    const first = c.reviewGrants();
    await flush();
    const typed = JSON.stringify(JSON.parse(c.grantsEditor.text).map((g: any) => ({ ...g, label: 'Renamed' })));
    c.grantsEditor.text = typed;
    dry.open(json(200, { takenOffline: [], removed: [], grants: [] }));
    await first;
    expect(c.grantsEditor.reviewedText).not.toBe(typed);
    expect(c.grantsReviewIsCurrent).toBe(false);

    await c.saveGrantsText();
    expect(calls.filter((b) => b.dryRun)).toHaveLength(2);
    const saved = calls.find((b) => !b.dryRun);
    expect(saved.grants[0].label).toBe('Renamed');
  });

  it('typing during the save stays dirty and the next save uses the versions just written', async () => {
    const c = panel();
    const put = gate<Response>();
    const bodies: any[] = [];
    vi.stubGlobal('fetch', vi.fn((url: string, init: any) => {
      if (init.method === 'PUT') {
        const b = JSON.parse(init.body);
        bodies.push(b);
        if (b.dryRun) return Promise.resolve(json(200, { takenOffline: [], removed: [], grants: [] }));
        return bodies.filter((x) => !x.dryRun).length === 1 ? put.promise : Promise.resolve(json(200, { grants: [{ name: 'rsvps', version: 5 }] }));
      }
      return Promise.resolve(json(200, view({ grants: [grant({ version: 4 })] })));
    }));
    const original = c.grantsEditor.text;
    const sent = original.replace('RSVPs', 'First');
    c.grantsEditor.text = sent;
    const saving = c.saveGrantsText();
    await flush();
    await flush();
    const later = sent.replace('First', 'Second');
    c.grantsEditor.text = later;
    put.open(json(200, { grants: [{ name: 'rsvps', version: 4 }] }));
    await saving;
    expect(c.grantsEditor.text).toBe(later);
    expect(c.grantsDirty).toBe(true);
    expect(c.grantsEditor.versions).toEqual({ rsvps: 4 });
  });

  it('a save refused with private_entries asks, and resends with stripPrivateFields only on a yes', async () => {
    const c = panel();
    const bodies: any[] = [];
    vi.stubGlobal('fetch', vi.fn((url: string, init: any) => {
      if (init.method === 'PUT') {
        const b = JSON.parse(init.body);
        bodies.push(b);
        if (!b.stripPrivateFields) return Promise.resolve(json(409, { error: 'private_entries', grants: ['rsvps'], entries: 2 }));
        return Promise.resolve(json(200, { grants: [], takenOffline: [], removed: ['rsvps'] }));
      }
      return Promise.resolve(json(200, view({ grants: [] })));
    }));
    c.askConfirm = vi.fn(async () => false);
    expect(await c.saveGrants((g: any[]) => g.filter((x) => x.name !== 'rsvps'))).toBe(false);
    expect(bodies).toHaveLength(1);
    expect(c.askConfirm.mock.calls[0][0]).toContain('2 entry notes');
    expect(c.message).toContain('Not saved');

    c.askConfirm = vi.fn(async () => true);
    expect(await c.saveGrants((g: any[]) => g.filter((x) => x.name !== 'rsvps'))).toBe(true);
    expect(bodies.at(-1).stripPrivateFields).toBe(true);
  });

  it('the review of a removal that would orphan private fields says so, and saving confirms before stripping', async () => {
    const c = panel();
    const bodies: any[] = [];
    vi.stubGlobal('fetch', vi.fn((url: string, init: any) => {
      if (init.method === 'PUT') {
        const b = JSON.parse(init.body);
        bodies.push(b);
        if (!b.stripPrivateFields) return Promise.resolve(json(409, { error: 'private_entries', grants: ['rsvps'], entries: 1 }));
        return Promise.resolve(json(200, { grants: [], takenOffline: [], removed: [] }));
      }
      return Promise.resolve(json(200, view()));
    }));
    c.grantsEditor.text = '[]';
    await c.reviewGrants();
    expect(c.grantsEditor.review).not.toBeNull();
    expect(c.grantsEditor.strip.entries).toBe(1);
    await c.saveGrantsText();
    expect(c.askConfirm).toHaveBeenCalledTimes(1);
    expect(bodies.filter((b) => !b.dryRun)).toHaveLength(1);
    expect(bodies.find((b) => !b.dryRun).stripPrivateFields).toBe(true);
  });
});

describe('removing a grant that holds entries', () => {
  it('a save refused with grant_has_entries asks, and resends with dropEntries only on a yes', async () => {
    const c = panel();
    const bodies: any[] = [];
    vi.stubGlobal('fetch', vi.fn((url: string, init: any) => {
      if (init.method === 'PUT') {
        const b = JSON.parse(init.body);
        bodies.push(b);
        if (!b.dropEntries) return Promise.resolve(json(409, { error: 'grant_has_entries', grants: ['rsvps'], entries: 3 }));
        return Promise.resolve(json(200, { grants: [], takenOffline: [], removed: ['rsvps'], drops: [{ grant: 'rsvps', entries: 3 }] }));
      }
      return Promise.resolve(json(200, view({ grants: [] })));
    }));
    c.askConfirm = vi.fn(async () => false);
    expect(await c.saveGrants((g: any[]) => g.filter((x) => x.name !== 'rsvps'))).toBe(false);
    expect(bodies).toHaveLength(1);
    expect(c.askConfirm.mock.calls[0][0]).toContain('3 entries');
    expect(c.askConfirm.mock.calls[0][0]).toContain('rsvps');
    expect(c.message).toContain('Not saved');

    c.askConfirm = vi.fn(async () => true);
    expect(await c.saveGrants((g: any[]) => g.filter((x) => x.name !== 'rsvps'))).toBe(true);
    expect(bodies.at(-1).dropEntries).toBe(true);
    expect(bodies.at(-1).stripPrivateFields).toBeUndefined();
  });

  it('a removal that needs both answers asks both, in order', async () => {
    const c = panel();
    const bodies: any[] = [];
    vi.stubGlobal('fetch', vi.fn((url: string, init: any) => {
      if (init.method === 'PUT') {
        const b = JSON.parse(init.body);
        bodies.push(b);
        if (!b.stripPrivateFields) return Promise.resolve(json(409, { error: 'private_entries', grants: ['rsvps'], entries: 2 }));
        if (!b.dropEntries) return Promise.resolve(json(409, { error: 'grant_has_entries', grants: ['rsvps'], entries: 2 }));
        return Promise.resolve(json(200, { grants: [], takenOffline: [], removed: ['rsvps'] }));
      }
      return Promise.resolve(json(200, view({ grants: [] })));
    }));
    c.askConfirm = vi.fn(async () => true);
    expect(await c.saveGrants((g: any[]) => g.filter((x) => x.name !== 'rsvps'))).toBe(true);
    expect(c.askConfirm).toHaveBeenCalledTimes(2);
    expect(bodies.at(-1).stripPrivateFields).toBe(true);
    expect(bodies.at(-1).dropEntries).toBe(true);
  });

  it('the review reports the removal and saving confirms before unlinking', async () => {
    const c = panel();
    const bodies: any[] = [];
    vi.stubGlobal('fetch', vi.fn((url: string, init: any) => {
      if (init.method === 'PUT') {
        const b = JSON.parse(init.body);
        bodies.push(b);
        if (!b.dropEntries) return Promise.resolve(json(409, { error: 'grant_has_entries', grants: ['rsvps'], entries: 1 }));
        return Promise.resolve(json(200, { grants: [], takenOffline: [], removed: ['rsvps'] }));
      }
      return Promise.resolve(json(200, view()));
    }));
    c.grantsEditor.text = '[]';
    await c.reviewGrants();
    expect(c.grantsEditor.review).not.toBeNull();
    expect(c.grantsEditor.drop.entries).toBe(1);
    await c.saveGrantsText();
    expect(c.askConfirm).toHaveBeenCalledTimes(1);
    expect(bodies.find((b) => !b.dryRun).dropEntries).toBe(true);
  });
});

describe('a grant named like an Object property', () => {
  const named = (name: string) => view({ grants: [grant({ name, label: 'Ctor' })] });

  it('gets its own widening form, limit draft and label, never an inherited member', () => {
    const c = panel(named('constructor'));
    expect(c.widen.constructor).toEqual({ name: '', type: 'string', required: false, private: false, maxLength: '', options: '', min: '', max: '', limit: '' });
    expect(typeof c.widen.constructor).toBe('object');
    c.grantsEditor.text = JSON.stringify([{ name: 'constructor', kind: 'collection', label: 'Ctor', config: {} }]);
    expect(c.parseGrantsText()).not.toBeNull();
    expect(c.reviewLabel('constructor')).toBe('Ctor');
    // A name that is not in the editor falls back to itself, not to Object.prototype.
    expect(c.reviewLabel('toString')).toBe('toString');
    expect(c.reviewLabel('hasOwnProperty')).toBe('hasOwnProperty');
  });

  it('a limit draft is stored under the name, and an absent one reads as undefined', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(200, view({ grants: [grant({ name: 'constructor' })] }))));
    const c = panel(named('constructor'));
    await c.reload();
    expect(c.limitDrafts.constructor).toBe(10);
    const q = grant({ name: 'constructor', kind: 'query', config: { mrql: 'type = note', fields: ['name'], limit: 5 } });
    vi.stubGlobal('fetch', vi.fn(async () => json(200, view({ grants: [q] }))));
    await c.reload();
    expect(c.limitDrafts.constructor).toBe(5);
    expect(c.limitDrafts.valueOf).toBeUndefined();
    expect(c.limitDrafts.toString).toBeUndefined();
  });
});

describe('reading the app', () => {
  it('an older answer that arrives last does not replace the newer one', async () => {
    const c = panel();
    const slow = gate<Response>();
    let n = 0;
    vi.stubGlobal('fetch', vi.fn(() => (++n === 1 ? slow.promise : Promise.resolve(json(200, view({ title: 'Newer' }))))));
    const older = c.reload();
    const newer = c.reload();
    await newer;
    expect(c.view.title).toBe('Newer');
    slow.open(json(200, view({ title: 'Older' })));
    await older;
    expect(c.view.title).toBe('Newer');
  });

  it('a read that did not ask for the published code does not clear it, and one in flight that did still lands it', async () => {
    const c = panel();
    c.publishedCode = { html: '<p>pub</p>', title: 'App', lang: 'en' };
    vi.stubGlobal('fetch', vi.fn(async () => json(200, view())));
    await c.reload();
    expect(c.publishedCode).toEqual({ html: '<p>pub</p>', title: 'App', lang: 'en' });

    const slow = gate<Response>();
    const urls: string[] = [];
    let n = 0;
    vi.stubGlobal('fetch', vi.fn((url: string) => {
      urls.push(url);
      return ++n === 1 ? slow.promise : Promise.resolve(json(200, view({ published: { html: '<p>new</p>', title: 'App', lang: 'en' } })));
    }));
    const withCode = c.reload(false, true);
    const plain = c.reload();
    slow.open(json(200, view({ published: { html: '<p>new</p>', title: 'App', lang: 'en' } })));
    await Promise.all([withCode, plain]);
    expect(urls[1]).toContain('include=diff');
    expect(c.publishedCode.html).toBe('<p>new</p>');
  });

  it('a new accessibility check result clears the tick given for the old one', async () => {
    const c = panel(view({ check: { findings: [], structural: 1 } }));
    c.approve.ack = true;
    vi.stubGlobal('fetch', vi.fn(async () => json(200, view({ check: { findings: [{ rule: 'label', kind: 'structural', count: 2 }], structural: 2 } }))));
    await c.reload();
    expect(c.approve.ack).toBe(false);
  });
});

describe('the entries dialog', () => {
  it('an answer for a page the owner has moved on from is dropped', async () => {
    const c = panel();
    c.entries.open = true;
    c.entries.grant = { name: 'rsvps', label: 'RSVPs' };
    const slow = gate<Response>();
    let n = 0;
    vi.stubGlobal('fetch', vi.fn(() => (++n === 1 ? slow.promise : Promise.resolve(json(200, { page: 2, total: 30, pageSize: 10, entries: [], fields: [] })))));
    const first = c.loadEntries(1);
    await c.loadEntries(2);
    slow.open(json(200, { page: 1, total: 30, pageSize: 10, entries: [], fields: [] }));
    await first;
    expect(c.entries.page).toBe(2);
  });

  it('a group outside the account gets a plain message, and a grant without a count shows none', async () => {
    const c = panel();
    c.entries.open = true;
    c.entries.grant = { name: 'rsvps', label: 'RSVPs' };
    vi.stubGlobal('fetch', vi.fn(async () => json(403, { error: 'you cannot see the group this grant collects entries in' })));
    expect(await c.loadEntries(1)).toBe(false);
    expect(c.entries.error).toContain('outside the part of the app your account can see');
    expect(c.entryCountText(grant())).toBe('');
  });

  it('Delete all deletes exactly the notes the confirmation counted', async () => {
    const c = panel();
    c.entries.open = true;
    c.entries.grant = { name: 'rsvps', label: 'RSVPs' };
    c.entries.data = { total: 2, previewCount: 0, groupName: 'Party', page: 1, pageSize: 10, entries: [], fields: [] };
    const deleted: any[] = [];
    vi.stubGlobal('fetch', vi.fn(async (url: string, init: any) => {
      if (url.includes('idsOnly')) return json(200, { noteIds: [11, 12, 13] });
      if (url === '/v1/notes/delete') { deleted.push(JSON.parse(init.body)); return json(200, {}); }
      if (url.includes('/entries')) return json(200, { page: 1, total: 0, pageSize: 10, entries: [], fields: [] });
      return json(200, view());
    }));
    await c.deleteEntries('all');
    expect(c.askConfirm.mock.calls[0][0]).toContain('Delete 3 entries');
    expect(deleted).toEqual([{ ID: [11, 12, 13] }]);
  });
});

describe('the Approve dialog before anything is published', () => {
  const unpublished = (html: string) => view({ publishedContentHash: '', html, draftDiffersFromPublished: true });

  it('shows the whole draft as added lines and marks hidden characters', () => {
    const c = panel(unpublished('<p>one</p>\n<p>two‮</p>'));
    c.buildDiff();
    expect(c.approve.step).toBe('diff');
    expect(c.approve.diffStats).toEqual({ added: 2, removed: 0 });
    expect(c.approve.diff.map((o: any) => o.type)).toEqual(['add', 'add']);
    const marked = c.segments(c.approve.diff[1].text).filter((s: any) => s.mark);
    expect(marked).toHaveLength(1);
    expect(marked[0].text).toContain('202E');
    expect(c.approve.diffError).toBe('');
  });

  it('an empty draft still opens on step one with the title line', () => {
    const c = panel(unpublished(''));
    c.buildDiff();
    expect(c.approve.step).toBe('diff');
    expect(c.approve.metaChanges[0]).toContain('First publish');
  });
});

describe('the Approve dialog while it works', () => {
  it('cannot be closed while the approval is in flight, and closes once it has answered', () => {
    const c = panel();
    c.approve.open = true;
    c.approve.busy = true;
    expect(c.closeApprove()).toBeNull();
    expect(c.approve.open).toBe(true);
    c.approve.busy = false;
    c.closeApprove(false);
    expect(c.approve.open).toBe(false);
  });

  it('a grant that was not there when the dialog opened is marked, and Approve all leaves it unticked', () => {
    const c = panel(view({ grants: [grant({ id: 1, name: 'rsvps' }), grant({ id: 2, name: 'guests' })] }));
    c.approve.picks = { rsvps: { id: 1, version: 3 } };
    expect(c.grantAddedBehind(c.view.grants[0])).toBe(false);
    expect(c.grantAddedBehind(c.view.grants[1])).toBe(true);
    // A grant removed and added again under the same name is a different row.
    expect(c.grantAddedBehind(grant({ id: 5, name: 'rsvps' }))).toBe(true);
    c.selectAll(true);
    expect(c.approve.selected).toEqual({ rsvps: true, guests: false });
  });

  it('takes the approve link out of the address bar and keeps the rest of the URL', () => {
    const replaceState = vi.fn();
    vi.stubGlobal('window', Object.assign(new EventTarget(), {
      location: { search: '?id=4&appApprove=7', href: 'http://x/note?id=4&appApprove=7#top' },
      history: { state: null, replaceState },
    }));
    const c = panel();
    c.clearDeepLink();
    expect(replaceState).toHaveBeenCalledWith(null, '', '/note?id=4#top');
    // Another block's link is not this panel's to remove.
    replaceState.mockClear();
    vi.stubGlobal('window', Object.assign(new EventTarget(), {
      location: { search: '?id=4&appApprove=8', href: 'http://x/note?id=4&appApprove=8' },
      history: { state: null, replaceState },
    }));
    c.clearDeepLink();
    expect(replaceState).not.toHaveBeenCalled();
  });
});

describe('the draft preview check', () => {
  function section() {
    const listeners: Record<string, (e: any) => void> = {};
    return {
      isConnected: true,
      querySelector: () => ({}),
      addEventListener: (name: string, fn: (e: any) => void) => { listeners[name] = fn; },
      fire: (findings: unknown[]) => listeners['noteapp:a11y']({ detail: { findings } }),
    };
  }

  it('reports the hash of the code the frame ran, and drops a report for a draft that has since changed', async () => {
    (window as any).mahNoteAppHost = { attach: vi.fn(() => () => {}) };
    const c = panel(view({ draftContentHash: 'h1' }));
    c._ready = Promise.resolve();
    const posts: any[] = [];
    vi.stubGlobal('fetch', vi.fn(async (url: string, init: any) => {
      if (init.method === 'POST') posts.push(JSON.parse(init.body));
      return json(200, view({ draftContentHash: 'h1' }));
    }));
    const s = section();
    await c.attachPreview(s, 'draft');

    // The draft is saved while the frame still runs the old code.
    c.view.draftContentHash = 'h2';
    s.fire([{ rule: 'label', count: 1 }]);
    await flush();
    expect(posts).toEqual([]);

    // A frame that ran the current draft reports it, under the hash it ran.
    c.view.draftContentHash = 'h1';
    s.fire([{ rule: 'label', count: 1 }]);
    await flush();
    expect(posts).toHaveLength(1);
    expect(posts[0].contentHash).toBe('h1');
  });
});

describe('the grants editor and concurrent changes', () => {
  it('a 409 keeps the typed text, says so, and offers the current grants instead of discarding it', async () => {
    const c = panel();
    const typed = c.grantsEditor.text.replace('RSVPs', 'My edit');
    c.grantsEditor.text = typed;
    vi.stubGlobal('fetch', vi.fn(async (url: string, init: any) => {
      if (init.method === 'PUT') return json(409, { error: 'stale' });
      return json(200, view({ grants: [grant({ version: 9, label: 'Theirs' })] }));
    }));
    await c.saveGrantsText();
    expect(c.grantsEditor.text).toBe(typed);
    expect(c.grantsEditor.conflict).toBe(true);
    expect(c.grantsEditor.status).toContain('Load the current grants');
    expect(c.grantsEditor.statusIsError).toBe(true);

    await c.loadCurrentGrants();
    expect(c.grantsEditor.text).toContain('Theirs');
    expect(c.grantsEditor.versions).toEqual({ rsvps: 9 });
    expect(c.grantsEditor.conflict).toBe(false);
    expect(c.grantsDirty).toBe(false);
  });

  it('declining the load keeps the typed text', async () => {
    const c = panel();
    const typed = c.grantsEditor.text.replace('RSVPs', 'My edit');
    c.grantsEditor.text = typed;
    c.grantsEditor.conflict = true;
    c.askConfirm = vi.fn(async () => false);
    await c.loadCurrentGrants();
    expect(c.grantsEditor.text).toBe(typed);
    expect(c.grantsEditor.conflict).toBe(true);
  });

  it('with nothing typed, a 409 just shows the current grants', async () => {
    const c = panel();
    vi.stubGlobal('fetch', vi.fn(async (url: string, init: any) => {
      if (init.method === 'PUT') return json(409, { error: 'stale' });
      return json(200, view({ grants: [grant({ version: 9, label: 'Theirs' })] }));
    }));
    await c.reviewGrants();
    expect(c.grantsEditor.text).toContain('Theirs');
    expect(c.grantsEditor.conflict).toBe(false);
  });

  it('a save made from the panel moves the editor to the new versions, so the typed text is not refused for it', async () => {
    const c = panel();
    const typed = c.grantsEditor.text.replace('RSVPs', 'My edit');
    c.grantsEditor.text = typed;
    vi.stubGlobal('fetch', vi.fn(async (url: string, init: any) => {
      if (init.method === 'PUT') return json(200, { grants: [{ name: 'rsvps', version: 4 }], takenOffline: [], removed: [] });
      return json(200, view({ grants: [grant({ version: 4 })] }));
    }));
    await c.saveGrants((grants: any[]) => { grants[0].config.maxEntries = 5; }, 'Saved.');
    expect(c.grantsEditor.text).toBe(typed);
    expect(c.grantsEditor.versions).toEqual({ rsvps: 4 });
  });
});

describe('the exposure panel health line', () => {
  it('sums the per-class maps the server sends and names the newest error', () => {
    const c = panel(view({
      health: {
        counters: { scriptErrors: { TypeError: 1, RangeError: 1 }, a11y: { label: 1 }, refused: { forbidden: 3, rate: 1 } },
        recentErrors: [{ class: 'RangeError', line: 3, col: 1 }, { class: 'TypeError', line: 12, col: 4 }],
      },
    }));
    expect(c.healthLine).toBe(
      "Last 24 h (reported by visitors' browsers, not verified): 2 script errors (TypeError at line 12), 4 refused calls, 1 accessibility problem.",
    );
    expect(c.healthLine).not.toContain('[object Object]');
  });

  it('still accepts plain numbers and says nothing when every counter is empty', () => {
    expect(panel(view({ health: { counters: { scriptErrors: 2, refused: 0, a11y: 0 }, recentErrors: [] } })).healthLine)
      .toContain('2 script errors, 0 refused calls, 0 accessibility problems');
    expect(panel(view({ health: { counters: { scriptErrors: {}, a11y: {}, refused: {} }, recentErrors: [] } })).healthLine).toBe('');
  });
});

describe('controls that stay focusable while a save runs (aria-disabled)', () => {
  it('a press that arrives while a save is in flight is ignored, not sent twice', async () => {
    const c = panel();
    const put = gate<Response>();
    const puts: any[] = [];
    vi.stubGlobal('fetch', vi.fn((url: string, init: any) => {
      if (init.method === 'PUT') { puts.push(JSON.parse(init.body)); return put.promise; }
      return Promise.resolve(json(200, view()));
    }));
    c.limitDrafts.rsvps = 5;
    const first = c.lowerLimit(c.view.grants[0]);
    await flush();
    expect(c.busy).toBe(true);
    await c.lowerLimit(c.view.grants[0]);
    await c.narrowScope(c.view.grants[0], 'listScope');
    expect(puts).toHaveLength(1);
    put.open(json(200, { grants: [], takenOffline: [], removed: [] }));
    await first;
    await flush();
    expect(c.busy).toBe(false);
  });

  it('a pause pressed twice sends one request', async () => {
    const c = panel();
    const post = gate<Response>();
    const fetchMock = vi.fn((url: string, init: any) => (init.method === 'POST' ? post.promise : Promise.resolve(json(200, view()))));
    vi.stubGlobal('fetch', fetchMock);
    const first = c.pause();
    await flush();
    await c.pause();
    expect(fetchMock.mock.calls.filter(([, i]: any) => i.method === 'POST')).toHaveLength(1);
    post.open(json(200, {}));
    await first;
    await flush();
  });
});

describe('share status for a principal who is not given the link (#156)', () => {
  it('says the link is withheld instead of "Shared publicly at" with no URL', () => {
    const c = panel(view({ shared: true }));
    expect(c.statusHeading).toBe('Shared by another account; the link is not shown to you.');
  });

  it('keeps the plain heading when the link is shown', () => {
    const c = panel(view({ shared: true, shareUrl: '/s/tok' }));
    expect(c.statusHeading).toBe('Shared publicly at');
  });

  it('announces whether the note is shared without needing the token', () => {
    const c = panel();
    const seen: any[] = [];
    const on = (e: Event) => seen.push((e as CustomEvent).detail);
    window.addEventListener('note-share-changed', on);
    c.announceShare('', false);
    c.announceShare(undefined, true);
    window.removeEventListener('note-share-changed', on);
    expect(seen.map((d) => d.shared)).toEqual([false, true]);
  });
});
