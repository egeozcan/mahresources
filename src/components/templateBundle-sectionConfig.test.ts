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
});
