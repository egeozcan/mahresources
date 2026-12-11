// @vitest-environment happy-dom
import { describe, it, expect, vi, afterEach } from 'vitest';
import { schemaIsEmpty, templateBundle } from './templateBundle.js';
import { REVISION_APPLIED_EVENT } from './revisionApplied.js';

// The category editors mount templateBundle twice: role 'reuse' on the reuse
// panel and role 'generate' on the generator in the Templates section. The
// generate mount must start nothing the reuse mount owns, or each page would
// fetch sources and presets twice and record every revisionApplied entry twice.

type Bundle = ReturnType<typeof templateBundle> & {
  $root: HTMLElement;
  $watch: (expr: string, cb: (v: unknown) => void) => void;
};

function mount(role?: 'reuse' | 'generate') {
  const tb = templateBundle(role ? { carrier: 'category', role } : { carrier: 'category' }) as Bundle;
  tb.$root = document.createElement('div');
  const watched: Record<string, (v: unknown) => void> = {};
  tb.$watch = (expr, cb) => { watched[expr] = cb; };
  return { tb, watched };
}

afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = '';
  delete (window as unknown as { Alpine?: unknown }).Alpine;
});

describe('templateBundle roles', () => {
  it("defaults to the 'reuse' role", () => {
    expect(templateBundle({ carrier: 'category' }).role).toBe('reuse');
  });

  it('the generate role fetches nothing and listens for no revision events', async () => {
    document.body.innerHTML = '<input name="CustomHeader"><input name="MetaSchema" value="">';
    const fetchSpy = vi.spyOn(globalThis, 'fetch');
    const listen = vi.spyOn(document, 'addEventListener');
    const { tb } = mount('generate');
    await tb.init();
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(listen.mock.calls.map((c) => c[0])).not.toContain(REVISION_APPLIED_EVENT);
    expect(tb.sections.map((s: { field: string }) => s.field)).toContain('CustomHeader');
  });

  it('the reuse role does not list generation sections', async () => {
    document.body.innerHTML = '<input name="CustomHeader">';
    vi.spyOn(globalThis, 'fetch').mockResolvedValue({ ok: true, json: async () => [] } as Response);
    const { tb } = mount('reuse');
    await tb.init();
    expect(tb.sections).toEqual([]);
  });

  it('the generate role mirrors a pending draft and a run into the templateEditor store', async () => {
    const store = { locked: false, running: false, pending: false };
    (window as unknown as { Alpine: unknown }).Alpine = { store: (name: string) => (name === 'templateEditor' ? store : undefined) };
    document.body.innerHTML = '<input name="MetaSchema" value="">';
    const { tb, watched } = mount('generate');
    await tb.init();
    watched.pendingDraft({ fields: [] });
    expect(store.pending).toBe(true);
    watched.pendingDraft(null);
    expect(store.pending).toBe(false);
    watched.generating(true);
    expect(store.running).toBe(true);
  });

  it('the generate role reads the schema to decide the empty-schema notice', async () => {
    document.body.innerHTML = '<input name="MetaSchema" value="">';
    const { tb } = mount('generate');
    await tb.init();
    expect(tb.schemaEmpty).toBe(true);
    (document.querySelector('[name="MetaSchema"]') as HTMLInputElement).value = '{"properties":{"a":{"type":"string"}}}';
    tb.refreshSchemaNotice();
    expect(tb.schemaEmpty).toBe(false);
  });
});

describe('schemaIsEmpty', () => {
  it.each([
    ['', true],
    ['   ', true],
    ['{}', true],
    ['{"type":"object"}', true],
    ['{"type":"object","properties":{}}', true],
    ['{"type":"object","properties":{"a":{"type":"number"}}}', false],
    ['{ not json', false],
    ['[]', false],
  ])('%j -> %s', (text, empty) => {
    expect(schemaIsEmpty(text)).toBe(empty);
  });
});

// A preset, copy or import applied while CodeMirror is still loading used to
// write only the hidden input; the editor then mounted from the value it read
// before the write and the next keystroke replaced the preset.
describe('applyBundle waits for the code editors', () => {
  afterEach(() => { document.body.innerHTML = ''; });

  it('writes nothing until every editor it fills has mounted, then writes through the view', async () => {
    document.body.innerHTML = '<div x-data><input type="hidden" name="CustomHeader" value=""><div x-ref="editorContainer"></div></div>';
    const container = document.querySelector('[x-ref="editorContainer"]') as HTMLElement & { _cmReady?: Promise<unknown>; _cmView?: unknown };
    const writes: string[] = [];
    let mount!: () => void;
    container._cmReady = new Promise((resolve) => {
      mount = () => {
        container._cmView = { state: { doc: { length: 0 } }, dispatch: (tr: { changes: { insert: string } }) => writes.push(tr.changes.insert) };
        resolve(container._cmView);
      };
    });
    const tb = templateBundle({ carrier: 'category' }) as Bundle;
    const applying = tb.applyBundle({ carrier: 'category', slots: { header: '<h1>Preset</h1>' } });
    await new Promise((r) => setTimeout(r, 120));
    expect(writes).toEqual([]);
    expect((document.querySelector('[name="CustomHeader"]') as HTMLInputElement).value).toBe('');
    mount();
    expect(await applying).toBe(true);
    expect(writes).toEqual(['<h1>Preset</h1>']);
  });
});
