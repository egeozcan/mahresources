import { afterEach, describe, expect, it, vi } from 'vitest';
import { templateBundle } from './templateBundle.js';

// setSectionConfig merged parsed JSON straight into the form's config, bypassing
// sectionConfigForm's filtered merge (issue #154 review R1-8).
describe('templateBundle.setSectionConfig', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    delete (Object.prototype as Record<string, unknown>).polluted;
  });

  it('drops unsafe keys at every depth before merging into the form config', () => {
    const config: Record<string, unknown> = { tags: true };
    vi.stubGlobal('document', { querySelector: () => ({}) });
    vi.stubGlobal('window', { Alpine: { $data: () => ({ config, type: 'group' }) } });

    const b = templateBundle({ carrier: 'category' });
    b.setSectionConfig(
      '{"tags":false,"__proto__":{"polluted":"yes"},"ownEntities":{"state":"x","__proto__":{"polluted":"yes"}},"l":[{"__proto__":{}}]}',
    );

    expect(({} as Record<string, unknown>).polluted).toBeUndefined();
    expect(config.tags).toBe(false);
    expect(JSON.stringify(config)).not.toContain('__proto__');
    expect(config.ownEntities).toEqual({ state: 'x', ownNotes: true, ownGroups: true, ownResources: true });
    expect(config.l).toEqual([{}]);
  });

  function applyTo(config: Record<string, unknown>, json: string) {
    vi.stubGlobal('document', { querySelector: () => ({}) });
    vi.stubGlobal('window', { Alpine: { $data: () => ({ config, type: 'group' }) } });
    templateBundle({ carrier: 'category' }).setSectionConfig(json);
  }

  it('resolves a null section to its defaults on a non-default target, keeping omitted sections (R7-3)', () => {
    const config: Record<string, unknown> = {
      ownEntities: { state: 'off', ownNotes: false, ownGroups: true, ownResources: true },
      relations: { state: 'off', forwardRelations: true, reverseRelations: true },
    };
    applyTo(config, '{"ownEntities":null}');
    expect(config.ownEntities).toEqual({ state: 'default', ownNotes: true, ownGroups: true, ownResources: true });
    expect((config.relations as Record<string, unknown>).state).toBe('off');
  });

  it('a differently cased field is applied as the canonical key, as the server reads it (R7-4)', () => {
    const config: Record<string, unknown> = {};
    applyTo(config, '{"ownEntities":{"OwnNotes":false}}');
    expect(config.ownEntities).toEqual({ state: 'default', ownNotes: false, ownGroups: true, ownResources: true });
  });

  it('resolves the omitted keys of a supplied section to the defaults, as the server does (R6-2)', () => {
    const config: Record<string, unknown> = { ownEntities: { state: 'default', ownNotes: true, ownGroups: false } };
    applyTo(config, '{"ownEntities":{"state":"open"}}');
    expect(config.ownEntities).toEqual({ state: 'open', ownNotes: true, ownGroups: true, ownResources: true });
  });

  it('keeps ordinary constructor/prototype keys and leaves absent keys alone', () => {
    const config: Record<string, unknown> = { tags: true, timestamps: false };
    applyTo(config, '{"future":{"prototype":"compact","constructor":1}}');
    expect(config.future).toEqual({ prototype: 'compact', constructor: 1 });
    expect(config.tags).toBe(true);
    expect(config.timestamps).toBe(false);
  });

  // A populated draft: built-in sections plus extension keys the target already has.
  function populated(): Record<string, unknown> {
    return {
      ownEntities: { state: 'default', ownNotes: true, ownGroups: true, ownResources: true },
      tags: true,
      future: { compact: true, old: 1 },
      list: [1, 2],
    };
  }

  it('replaces a populated extension object with null from the bundle', () => {
    const config = populated();
    applyTo(config, '{"future":null}');
    expect(config.future).toBeNull();
  });

  it('replaces a populated extension object without keeping the target-only keys', () => {
    const config = populated();
    applyTo(config, '{"future":{"fresh":2},"list":{"a":1}}');
    expect(config.future).toEqual({ fresh: 2 });
    expect(config.list).toEqual({ a: 1 });
  });

  it('keeps built-in section shape on the same populated draft', () => {
    const config = populated();
    applyTo(config, '{"ownEntities":{"state":"open"},"future":null}');
    expect(config.ownEntities).toEqual({ state: 'open', ownNotes: true, ownGroups: true, ownResources: true });
    applyTo(config, '{"ownEntities":null}');
    expect((config.ownEntities as Record<string, unknown>).state).toBe('default');
  });
});

describe('templateBundle: filling the layout marks the form dirty', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('setSectionConfig and replaceSectionConfig start the hidden input submitting', () => {
    const data: Record<string, unknown> = { config: { tags: true }, type: 'group', dirty: false };
    vi.stubGlobal('document', { querySelector: () => ({}) });
    vi.stubGlobal('window', { Alpine: { $data: () => data } });
    const b = templateBundle({ carrier: 'category' });
    b.setSectionConfig('');
    expect(data.dirty).toBe(false);
    b.setSectionConfig('{"tags":false}');
    expect(data.dirty).toBe(true);
    data.dirty = false;
    b.replaceSectionConfig('{"tags":false}');
    expect(data.dirty).toBe(true);
    data.dirty = false;
    b.replaceSectionConfig('not json');
    expect(data.dirty).toBe(false);
  });
});

describe('templateBundle.setSectionConfig dirty flag (R5-3)', () => {
  afterEach(() => vi.unstubAllGlobals());

  function run(data: Record<string, any>, json: string) {
    vi.stubGlobal('document', { querySelector: () => ({}) });
    vi.stubGlobal('window', { Alpine: { $data: () => data } });
    templateBundle({ carrier: 'category' }).setSectionConfig(json);
  }

  it('a no-op fill (null, {}, same values) leaves the form clean and the hidden input empty', () => {
    for (const json of ['null', '{}', '{"tags":true}']) {
      const data: Record<string, any> = {
        config: { tags: true }, type: 'group', dirty: false,
        serialized() { return this.dirty ? JSON.stringify(this.config) : ''; },
      };
      run(data, json);
      expect(data.dirty).toBe(false);
      expect(data.serialized()).toBe('');
    }
  });

  it('a fill that changes the layout marks it dirty', () => {
    const data: Record<string, any> = { config: { tags: true }, type: 'group', dirty: false };
    run(data, '{"tags":false}');
    expect(data.dirty).toBe(true);
    expect(data.config.tags).toBe(false);
  });
});

describe('templateBundle.setSectionConfig: repeated members (R8-1)', () => {
  afterEach(() => { vi.unstubAllGlobals(); });
  function run(config: Record<string, unknown>, json: string) {
    const data = { config, type: 'group', dirty: false };
    vi.stubGlobal('document', { querySelector: () => ({}) });
    vi.stubGlobal('window', { Alpine: { $data: () => data } });
    const msg = templateBundle({ carrier: 'category' }).setSectionConfig(json);
    return { msg, data };
  }
  it('refuses a repeated switch and leaves the form untouched', () => {
    const config: Record<string, unknown> = { tags: true };
    const { msg, data } = run(config, '{"tags":false,"TAGS":true,"tags":false}');
    expect(msg).toContain('tags');
    expect(config.tags).toBe(true);
    expect(data.dirty).toBe(false);
  });
  it('refuses a repeated section', () => {
    const config: Record<string, unknown> = {};
    const { msg } = run(config, '{"ownEntities":{"ownNotes":false},"ownentities":{"ownGroups":false}}');
    expect(msg).toContain('ownEntities');
    expect(config).toEqual({});
  });
  it('applies a clean layout and returns no message', () => {
    const config: Record<string, unknown> = { tags: true };
    const { msg, data } = run(config, '{"tags":false}');
    expect(msg).toBe('');
    expect(config.tags).toBe(false);
    expect(data.dirty).toBe(true);
  });
});
