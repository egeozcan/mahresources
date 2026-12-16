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
    expect(config.ownEntities).toEqual({ state: 'x' });
    expect(config.l).toEqual([{}]);
  });

  function applyTo(config: Record<string, unknown>, json: string) {
    vi.stubGlobal('document', { querySelector: () => ({}) });
    vi.stubGlobal('window', { Alpine: { $data: () => ({ config, type: 'group' }) } });
    templateBundle({ carrier: 'category' }).setSectionConfig(json);
  }

  it('a null or scalar for a built-in section keeps the current section, omitted sections stay', () => {
    const config: Record<string, unknown> = {
      ownEntities: { state: 'off', ownNotes: false, ownGroups: true, ownResources: true },
      relations: { state: 'off', forwardRelations: true, reverseRelations: true },
    };
    applyTo(config, '{"ownEntities":null,"relations":5}');
    expect(config.ownEntities).toEqual({ state: 'off', ownNotes: false, ownGroups: true, ownResources: true });
    expect((config.relations as Record<string, unknown>).state).toBe('off');
  });

  it('an object for a built-in section replaces the current one, omitted members are dropped', () => {
    const config: Record<string, unknown> = { ownEntities: { state: 'default', ownNotes: false, ownGroups: false }, future: { keep: 1, drop: 2 } };
    applyTo(config, '{"ownEntities":{"state":"open"},"future":{"keep":3}}');
    expect(config.ownEntities).toEqual({ state: 'open' });
    expect(config.future).toEqual({ keep: 3 });
  });

  it('keeps ordinary constructor/prototype keys and leaves absent keys alone', () => {
    const config: Record<string, unknown> = { tags: true, timestamps: false };
    applyTo(config, '{"future":{"prototype":"compact","constructor":1}}');
    expect(config.future).toEqual({ prototype: 'compact', constructor: 1 });
    expect(config.tags).toBe(true);
    expect(config.timestamps).toBe(false);
  });

  it('replaces a populated extension object with null from the bundle', () => {
    const config: Record<string, unknown> = { future: { compact: true, old: 1 } };
    applyTo(config, '{"future":null}');
    expect(config.future).toBeNull();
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
