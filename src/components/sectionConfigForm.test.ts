import { afterEach, describe, expect, it } from 'vitest';
import { sectionConfigForm } from './sectionConfigForm.js';

// Issue #154: JSON.parse makes "__proto__" an ordinary own key, Object.entries
// returns it, and config['__proto__'] is Object.prototype, so the merge ran
// Object.assign(Object.prototype, ...) for a stored SectionConfig.
describe('sectionConfigForm', () => {
  afterEach(() => {
    delete (Object.prototype as Record<string, unknown>).polluted;
  });

  for (const type of ['group', 'resource', 'note']) {
    it(`does not pollute Object.prototype (${type})`, () => {
      const { config } = sectionConfigForm('{"__proto__":{"polluted":"yes"},"tags":false}', type);
      expect(({} as Record<string, unknown>).polluted).toBeUndefined();
      expect(config.tags).toBe(false);
      expect(config.timestamps).toBe(true);
      expect(Object.getPrototypeOf(config)).toBe(Object.prototype);
    });
  }

  it('does not replace a nested section prototype', () => {
    const { config } = sectionConfigForm(
      '{"ownEntities":{"__proto__":{"polluted":"yes"},"state":"collapsed"},"constructor":{"prototype":{"polluted":"yes"}}}',
      'group',
    );
    expect(({} as Record<string, unknown>).polluted).toBeUndefined();
    expect(config.ownEntities.polluted).toBeUndefined();
    expect(config.ownEntities.state).toBe('collapsed');
    expect(config.ownEntities.ownNotes).toBe(true);
    expect(Object.hasOwn(config, 'constructor')).toBe(false);
  });

  it('keeps an unknown key so a save does not drop it', () => {
    const { config } = sectionConfigForm('{"futureSection":{"a":1}}', 'note');
    expect(config.futureSection).toEqual({ a: 1 });
  });

  it('falls back to the defaults for a value that is not an object', () => {
    for (const raw of ['not json', '[1,2]', '"text"', 'null', '']) {
      const { config } = sectionConfigForm(raw, 'note');
      expect(config.content).toBe(true);
      expect(Object.hasOwn(config, '0')).toBe(false);
    }
  });
});
