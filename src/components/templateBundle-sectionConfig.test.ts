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
    vi.stubGlobal('window', { Alpine: { $data: () => ({ config }) } });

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
    vi.stubGlobal('window', { Alpine: { $data: () => ({ config }) } });
    templateBundle({ carrier: 'category' }).setSectionConfig(json);
  }

  it('keeps a section object when the bundle carries null for it', () => {
    const config: Record<string, unknown> = { ownEntities: { state: 'default', ownNotes: true } };
    applyTo(config, '{"ownEntities":null}');
    expect(config.ownEntities).toEqual({ state: 'default', ownNotes: true });
  });

  it('keeps nested defaults when the bundle carries a partial section', () => {
    const config: Record<string, unknown> = { ownEntities: { state: 'default', ownNotes: true } };
    applyTo(config, '{"ownEntities":{"state":"open"}}');
    expect(config.ownEntities).toEqual({ state: 'open', ownNotes: true });
  });

  it('keeps ordinary constructor/prototype keys and leaves absent keys alone', () => {
    const config: Record<string, unknown> = { tags: true, timestamps: false };
    applyTo(config, '{"future":{"prototype":"compact","constructor":1}}');
    expect(config.future).toEqual({ prototype: 'compact', constructor: 1 });
    expect(config.tags).toBe(true);
    expect(config.timestamps).toBe(false);
  });
});
