import { afterEach, describe, expect, it, vi } from 'vitest';
import { sectionConfigForm, stripUnsafeKeys, mergeSectionConfig, sectionConfigDefaults, currentSectionConfigJson, UNSERIALIZABLE, exceedsDepth, findDuplicateBuiltinMember } from './sectionConfigForm.js';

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
    // "constructor" is ordinary data once __proto__ is dropped, so it is kept.
    expect(config.constructor).toEqual({ prototype: { polluted: 'yes' } });
    expect(Object.getPrototypeOf(config)).toBe(Object.prototype);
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

describe('sectionConfigForm: deep unsafe keys and non-object sections', () => {
  it('removes __proto__ at every depth, keeping constructor/prototype as data, including in arrays', () => {
    const { config } = sectionConfigForm(
      '{"future":{"a":{"__proto__":{"x":1},"keep":2},"list":[{"__proto__":{"y":1},"ok":true}]},"ownEntities":{"state":"open","deep":{"prototype":{"z":1},"k":1}}}',
      'group',
    );
    const json = JSON.stringify(config);
    expect(json).not.toContain('__proto__');
    expect(config.future.a).toEqual({ keep: 2 });
    expect(config.future.list).toEqual([{ ok: true }]);
    expect(config.ownEntities.deep).toEqual({ prototype: { z: 1 }, k: 1 });
    expect(config.ownEntities.state).toBe('open');
  });

  it('keeps the default section object when the stored value is not an object', () => {
    for (const bad of ['null', '"x"', '5', '[1]', 'true']) {
      const { config } = sectionConfigForm(`{"ownEntities":${bad},"tags":false}`, 'group');
      expect(config.ownEntities.state).toBe('default');
      expect(config.ownEntities.ownNotes).toBe(true);
      expect(config.tags).toBe(false);
    }
  });
});

describe('sectionConfigForm: round trip keeps accepted data', () => {
  afterEach(() => {
    delete (Object.prototype as Record<string, unknown>).polluted;
  });

  it('preserves ordinary constructor and prototype keys through a save', () => {
    const { config } = sectionConfigForm(
      '{"future":{"prototype":"compact","constructor":1},"tags":false}',
      'group',
    );
    const saved = JSON.parse(JSON.stringify(config));
    expect(saved.future.prototype).toBe('compact');
    expect(saved.future.constructor).toBe(1);
    expect(saved.tags).toBe(false);
  });

  it('stays safe for a __proto__ payload at every depth', () => {
    sectionConfigForm(
      '{"__proto__":{"polluted":1},"future":{"__proto__":{"polluted":2},"a":[{"__proto__":{"polluted":3}}]},"ownEntities":{"__proto__":{"polluted":4}}}',
      'group',
    );
    expect(({} as Record<string, unknown>).polluted).toBeUndefined();
  });
});

describe('stripUnsafeKeys', () => {
  it('leaves primitives and clean structures alone', () => {
    expect(stripUnsafeKeys(null)).toBeNull();
    expect(stripUnsafeKeys(3)).toBe(3);
    expect(stripUnsafeKeys({ a: [1, { b: 2 }] })).toEqual({ a: [1, { b: 2 }] });
  });
});

describe('mergeSectionConfig', () => {
  it('resolves a supplied null or non-object section to its defaults, as Go does (R7-3)', () => {
    const d = sectionConfigDefaults('group');
    const config: Record<string, any> = { ...JSON.parse(JSON.stringify(d)), ownEntities: { state: 'off', ownNotes: false, ownGroups: true, ownResources: true }, relatedEntities: { state: 'off', relatedGroups: false, relatedResources: true, relatedNotes: true } };
    const changed = mergeSectionConfig(config, JSON.parse('{"ownEntities":null,"relatedEntities":false,"tags":false}'), d);
    expect(changed).toBe(true);
    expect(config.ownEntities).toEqual(d.ownEntities);
    expect(config.relatedEntities).toEqual(d.relatedEntities);
    expect(config.tags).toBe(false);
    // An omitted section keeps the target's value.
    const keep: Record<string, any> = { ...JSON.parse(JSON.stringify(d)), relations: { state: 'off', forwardRelations: false, reverseRelations: true } };
    mergeSectionConfig(keep, JSON.parse('{"ownEntities":null}'), d);
    expect(keep.relations.state).toBe('off');
  });

  it('matches recognized keys case-insensitively and lets a later duplicate win (R7-4)', () => {
    const d = sectionConfigDefaults('group');
    const config = JSON.parse(JSON.stringify(d));
    mergeSectionConfig(config, JSON.parse('{"ownEntities":{"OwnNotes":false,"future":1},"TAGS":false}'), d);
    expect(config.ownEntities).toEqual({ state: 'default', ownNotes: false, ownGroups: true, ownResources: true, future: 1 });
    expect(config.tags).toBe(false);
    expect(Object.hasOwn(config, 'TAGS')).toBe(false);
    const c2 = JSON.parse(JSON.stringify(d));
    // Two spellings of one section merge, and a later spelling wins per key.
    mergeSectionConfig(c2, JSON.parse('{"ownEntities":{"ownNotes":false,"ownGroups":false},"OWNENTITIES":{"OWNGROUPS":true}}'), d);
    expect(c2.ownEntities).toEqual({ state: 'default', ownNotes: false, ownGroups: true, ownResources: true });
    // Go folds the long s and the Kelvin sign to s and k.
    const c3 = JSON.parse(JSON.stringify(d));
    mergeSectionConfig(c3, JSON.parse('{"tag\u017f":false,"relatedEntities":{"relatedNotes":false}}'), d);
    expect(c3.tags).toBe(false);
  });

  it('a null or wrong-typed sub-key or switch resolves to its default (R7-3, documented per-key choice)', () => {
    const d = sectionConfigDefaults('group');
    const config = JSON.parse(JSON.stringify(d));
    config.tags = false;
    mergeSectionConfig(config, JSON.parse('{"tags":null,"metaJson":"no","ownEntities":{"ownNotes":null,"ownGroups":0,"state":"","ownResources":false}}'), d);
    expect(config.tags).toBe(true);
    expect(config.metaJson).toBe(true);
    expect(config.ownEntities).toEqual({ state: 'default', ownNotes: true, ownGroups: true, ownResources: false });
  });

  it('form init canonicalizes the stored spellings too (R7-4)', () => {
    const { config } = sectionConfigForm('{"ownEntities":{"OwnNotes":false},"Tags":false,"ownEntities2":1}', 'group');
    expect(config.ownEntities.ownNotes).toBe(false);
    expect(Object.hasOwn(config.ownEntities, 'OwnNotes')).toBe(false);
    expect(config.tags).toBe(false);
    expect(config.ownEntities2).toBe(1);
  });

  it('discardLayoutChanges restores the loaded layout and clears dirty (R7-6)', () => {
    const f = sectionConfigForm('{"tags":false}', 'group');
    f.dirty = true;
    f.config.tags = true;
    f.config.future = { a: 1 };
    f.config.future.self = f.config.future; // unserializable
    expect(f.serializeError()).not.toBe('');
    f.discardLayoutChanges();
    expect(f.dirty).toBe(false);
    expect(f.config.tags).toBe(false);
    expect(Object.hasOwn(f.config, 'future')).toBe(false);
    expect(f.serializeError()).toBe('');
    expect(f.serialized()).toBe('');
  });

  it('replaces a supplied section by the defaults plus the supplied keys, not the current values (R6-2)', () => {
    const config: Record<string, any> = { ownEntities: { state: 'default', ownNotes: true, ownGroups: false }, tags: true };
    const changed = mergeSectionConfig(config, JSON.parse('{"ownEntities":{"state":"open"}}'), sectionConfigDefaults('group'));
    expect(changed).toBe(true);
    expect(config.ownEntities).toEqual({ state: 'open', ownNotes: true, ownGroups: true, ownResources: true });
    expect(config.tags).toBe(true);
  });

  it('keeps sections omitted at the top level, and reports no change when the replacement equals the current section (R6-2)', () => {
    const d = sectionConfigDefaults('group');
    const config: Record<string, any> = { ...d, relations: { state: 'off', forwardRelations: false, reverseRelations: true } };
    expect(mergeSectionConfig(config, { tags: false }, d)).toBe(true);
    expect(config.relations.forwardRelations).toBe(false);
    expect(mergeSectionConfig(config, JSON.parse('{"ownEntities":{"state":"default"}}'), d)).toBe(false);
  });

  it('form init gives the same result for a partial section as the replacement rule (R6-2)', () => {
    const { config } = sectionConfigForm('{"ownEntities":{"state":"open"}}', 'group');
    expect(config.ownEntities).toEqual({ state: 'open', ownNotes: true, ownGroups: true, ownResources: true });
  });

  it('does not treat an inherited property as a section', () => {
    const config: Record<string, any> = {};
    mergeSectionConfig(config, JSON.parse('{"constructor":{"a":1},"toString":2}'), sectionConfigDefaults('group'));
    expect(Object.hasOwn(config, 'constructor')).toBe(true);
    expect(config.constructor).toEqual({ a: 1 });
    expect(config.toString).toBe(2);
    expect(({} as any).a).toBeUndefined();
  });
});

describe('extension keys are replaced, built-in sections keep their shape', () => {
  it('form init: an extension null or object replaces nothing stale and is kept as supplied', () => {
    const { config } = sectionConfigForm('{"future":null,"other":{"a":1}}', 'group');
    expect(config.future).toBeNull();
    expect(config.other).toEqual({ a: 1 });
  });

  it('replaces a populated extension value with null, a scalar or a smaller object', () => {
    const config: Record<string, any> = { ...sectionConfigForm('{}', 'group').config, future: { compact: true }, wide: { a: 1, b: 2 } };
    mergeSectionConfig(config, JSON.parse('{"future":null,"wide":{"a":9}}'), sectionConfigDefaults('group'));
    expect(config.future).toBeNull();
    expect(config.wide).toEqual({ a: 9 });
    expect(config.ownEntities.state).toBe('default');
  });

  it('known switches resolve null and wrong types to the default; extension keys are kept', () => {
    const defaults = sectionConfigDefaults('note');
    const config: Record<string, any> = JSON.parse(JSON.stringify(defaults));
    config.tags = false;
    mergeSectionConfig(config, JSON.parse('{"content":{"x":1},"tags":null,"future":null}'), defaults);
    // Go cannot read an object for a switch or a null: both resolve to the default.
    expect(config.content).toBe(true);
    expect(config.tags).toBe(true);
    expect(config.future).toBeNull();
  });

  it('does not mutate the defaults it is given', () => {
    const defaults = sectionConfigDefaults('group');
    const snap = JSON.stringify(defaults);
    const config: Record<string, any> = JSON.parse(snap);
    mergeSectionConfig(config, JSON.parse('{"ownEntities":{"state":"open"}}'), defaults);
    expect(JSON.stringify(defaults)).toBe(snap);
  });
});

describe('stripUnsafeKeys: deep nesting', () => {
  function deepArray(n: number): string {
    return '['.repeat(n) + '1' + ']'.repeat(n);
  }
  function deepObject(n: number): string {
    return '{"a":'.repeat(n) + '1' + '}'.repeat(n);
  }

  it('walks 5000-deep arrays and objects without a stack overflow, keeping the data', () => {
    for (const raw of [deepArray(5000), deepObject(5000)]) {
      const parsed = JSON.parse(raw);
      expect(() => stripUnsafeKeys(parsed)).not.toThrow();
      expect(JSON.stringify(stripUnsafeKeys(parsed))).toBe(raw);
    }
  });

  it('drops __proto__ deep inside the nesting', () => {
    const raw = '{"x":' + deepObject(3000).replace('1}', '1,"__proto__":{"p":1}}') + '}';
    const out = stripUnsafeKeys(JSON.parse(raw));
    expect(JSON.stringify(out)).not.toContain('__proto__');
    expect(JSON.stringify(out)).toBe('{"x":' + deepObject(3000) + '}');
  });

  it('initializes the form with a deeply nested extension value and serializes it intact', () => {
    const ext = deepArray(2500);
    const { config } = sectionConfigForm(`{"future":${ext},"tags":false}`, 'group');
    expect(config.tags).toBe(false);
    expect(JSON.stringify(config.future)).toBe(ext);
  });
});

describe('sectionConfigForm: submission is gated on an edit', () => {
  it('submits nothing until the layout is edited, then the merged config', () => {
    const form = sectionConfigForm('{"ownEntities":false,"tags":false}', 'group');
    expect(form.dirty).toBe(false);
    expect(form.serialized()).toBe('');
    form.dirty = true;
    expect(JSON.parse(form.serialized())).toEqual(form.config);
  });

  it('keeps the stored text out of the submission on an untouched save of an escaped newline', () => {
    const stored = '{"future":"a\\nb","tags":false}';
    const form = sectionConfigForm(stored, 'group');
    expect(form.config.future).toBe('a\nb');
    expect(form.config.tags).toBe(false);
    expect(form.serialized()).toBe('');
  });

  it('answers the refused marker instead of throwing for an edited config JSON.stringify cannot serialize', () => {
    const form = sectionConfigForm('{}', 'group');
    // JSON.stringify throws on a BigInt (and a RangeError on a nesting past the
    // engine's stack); both must come back as '' rather than break the form.
    form.config.future = { n: 10n };
    form.dirty = true;
    expect(form.serialized()).toBe(UNSERIALIZABLE);
  });
});

describe('currentSectionConfigJson', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('reads the form layout whether or not it was edited', () => {
    const form = sectionConfigForm('{"tags":false}', 'note');
    vi.stubGlobal('document', { querySelector: () => ({}) });
    vi.stubGlobal('window', { Alpine: { $data: () => form } });
    expect(JSON.parse(currentSectionConfigJson()).tags).toBe(false);
  });

  it('is empty without a form on the page', () => {
    vi.stubGlobal('document', { querySelector: () => null });
    vi.stubGlobal('window', {});
    expect(currentSectionConfigJson()).toBe('');
  });
});

describe('serialized: untouched vs failed (R5-1)', () => {
  // JSON.stringify throws on a BigInt (and a RangeError on extreme nesting).
  function nest(_n: number): any {
    return { n: 10n };
  }

  it('is empty while untouched and the JSON once dirty', () => {
    const f = sectionConfigForm('{}', 'note');
    expect(f.serialized()).toBe('');
    expect(f.serializeError()).toBe('');
    f.dirty = true;
    expect(JSON.parse(f.serialized()).tags).toBe(true);
    expect(f.serializeError()).toBe('');
  });

  it('a dirty layout that cannot be stringified submits the marker, not the empty keep-value', () => {
    const f = sectionConfigForm('{}', 'note');
    f.config.future = nest(200000);
    f.dirty = true;
    expect(f.serialized()).toBe(UNSERIALIZABLE);
    expect(f.serialized()).not.toBe('');
    expect(() => JSON.parse(f.serialized())).toThrow();
    expect(f.serializeError()).toMatch(/too deeply nested/);
  });

  it('an untouched deep legacy value stays quiet and keeps the stored column', () => {
    const f = sectionConfigForm('{}', 'note');
    f.config.future = nest(200000);
    expect(f.serialized()).toBe('');
    expect(f.serializeError()).toBe('');
  });

  it('blockSubmit cancels the submit of the form holding the fieldset only on failure', () => {
    const f = sectionConfigForm('{}', 'note');
    const el = {};
    const mk = () => ({ target: { contains: (x: unknown) => x === el }, preventDefault: vi.fn(), stopPropagation: vi.fn() });
    let ev = mk();
    f.blockSubmit(ev, el);
    expect(ev.preventDefault).not.toHaveBeenCalled();
    f.config.future = nest(200000);
    f.dirty = true;
    ev = mk();
    f.blockSubmit(ev, el);
    expect(ev.preventDefault).toHaveBeenCalled();
    ev = { ...mk(), target: { contains: () => false } };
    f.blockSubmit(ev, el);
    expect(ev.preventDefault).not.toHaveBeenCalled();
  });
});

describe('mergeSectionConfig reports whether it changed anything (R5-3)', () => {
  it('false for {} and for identical values, true for a real change', () => {
    const d = sectionConfigDefaults('group');
    const config: Record<string, any> = JSON.parse(JSON.stringify(d));
    config.future = { a: [1, { b: 2 }] };
    expect(mergeSectionConfig(config, {}, d)).toBe(false);
    expect(mergeSectionConfig(config, JSON.parse('{"tags":true,"ownEntities":{"state":"default"},"future":{"a":[1,{"b":2}]}}'), d)).toBe(false);
    expect(mergeSectionConfig(config, JSON.parse('{"ownEntities":{"state":"open"}}'), d)).toBe(true);
    expect(mergeSectionConfig(config, JSON.parse('{"future":{"a":[1,{"b":3}]}}'), d)).toBe(true);
    expect(mergeSectionConfig(config, JSON.parse('{"brandNew":null}'), d)).toBe(true);
    expect(mergeSectionConfig(config, null, d)).toBe(false);
  });

  it('compares 5000-deep values without throwing', () => {
    const raw = '['.repeat(5000) + '1' + ']'.repeat(5000);
    const config: Record<string, any> = { future: JSON.parse(raw) };
    expect(mergeSectionConfig(config, { future: JSON.parse(raw) }, {})).toBe(false);
  });
});

describe('serialized: nesting past the server limit (R6-5)', () => {
  function deep(levels: number): any {
    // The result has `levels` levels of objects and arrays (a scalar inside is not one).
    let v: any = 1;
    for (let i = 1; i <= levels; i++) v = i % 2 ? { k: v } : [v];
    return v;
  }

  it('exceedsDepth counts the value as depth 1, objects and arrays', () => {
    expect(exceedsDepth(deep(64), 64)).toBe(false);
    expect(exceedsDepth(deep(65), 64)).toBe(true);
    expect(exceedsDepth({ a: [1, { b: 2 }] }, 3)).toBe(false);
    expect(exceedsDepth({ a: [1, { b: 2 }] }, 2)).toBe(true);
  });

  it('an edited layout of depth 65 is unsendable with a message about nesting, depth 64 is fine', () => {
    const f = sectionConfigForm('{}', 'group');
    f.dirty = true;
    f.config.future = deep(63); // the top-level config is level 1, so this reaches level 64
    expect(JSON.parse(f.serialized()).future).toBeDefined();
    expect(f.serializeError()).toBe('');
    f.config.future = deep(64); // level 65 overall
    expect(f.serialized()).toBe(UNSERIALIZABLE);
    expect(f.serializeError()).toMatch(/nested too deeply/);
  });

  it('an untouched deep stored layout stays quiet', () => {
    const f = sectionConfigForm('{}', 'group');
    f.config.future = deep(80);
    expect(f.serialized()).toBe('');
    expect(f.serializeError()).toBe('');
  });
});

describe('sectionConfigForm: duplicate members and Go folding (R8)', () => {
  it('a repeated switch takes the server-resolved value, not the last JSON.parse value (R8-1)', () => {
    const raw = '{"tags":false,"TAGS":true,"tags":false}';
    const resolved = { ...sectionConfigDefaults('group'), tags: false };
    const f = sectionConfigForm(raw, 'group', resolved);
    expect(f.config.tags).toBe(false);
    f.dirty = true;
    expect(JSON.parse(f.serialized()).tags).toBe(false);
    f.config.tags = true;
    f.discardLayoutChanges();
    expect(f.config.tags).toBe(false);
  });

  it('a repeated section takes the resolved sub-fields and keeps extension data (R8-1)', () => {
    const raw = '{"ownEntities":{"ownNotes":false,"future":1},"OWNENTITIES":{"ownGroups":false}}';
    const defaults = sectionConfigDefaults('group') as Record<string, any>;
    const resolved = { ...defaults, ownEntities: { state: 'default', ownNotes: false, ownGroups: false, ownResources: true } };
    const f = sectionConfigForm(raw, 'group', resolved);
    expect(f.config.ownEntities).toEqual({ state: 'default', ownNotes: false, ownGroups: false, ownResources: true, future: 1 });
  });

  it('keeps extension keys from the raw JSON when a resolved layout is given', () => {
    const f = sectionConfigForm('{"future":{"a":1}}', 'group', sectionConfigDefaults('group'));
    expect(f.config.future).toEqual({ a: 1 });
  });

  it('versıons (dotless i) is an extension key and leaves Versions alone (R8-2)', () => {
    const f = sectionConfigForm('{"versıons":false}', 'resource');
    expect(f.config.versions).toBe(true);
    expect(f.config['versıons']).toBe(false);
    expect(JSON.parse(stringifyForTest(f.config))['versıons']).toBe(false);
  });

  it('the long s and the Kelvin sign still fold like Go', () => {
    const f = sectionConfigForm('{"verſions":false,"Key":1}', 'resource');
    expect(f.config.versions).toBe(false);
    expect(f.config['Key']).toBe(1);
    const g = sectionConfigForm('{"tagſ":false}', 'group');
    expect(g.config.tags).toBe(false);
    const h = sectionConfigForm('{"Ke":1}', 'group');
    expect(h.config['Ke']).toBe(1);
  });
});

describe('findDuplicateBuiltinMember', () => {
  const d = sectionConfigDefaults('group');
  it('finds a repeated switch under any spelling', () => {
    expect(findDuplicateBuiltinMember('{"tags":false,"TAGS":true}', d)).toBe('tags');
    expect(findDuplicateBuiltinMember('{"tags":false,"tags":true}', d)).toBe('tags');
  });
  it('finds a repeated section and a repeated sub-field', () => {
    expect(findDuplicateBuiltinMember('{"ownEntities":{},"OWNENTITIES":{}}', d)).toBe('ownEntities');
    expect(findDuplicateBuiltinMember('{"ownEntities":{"ownNotes":true,"OWNNOTES":false}}', d)).toBe('ownEntities.ownNotes');
  });
  it('ignores extension repeats, strings holding braces and clean input', () => {
    expect(findDuplicateBuiltinMember('{"x":1,"x":2,"s":"{\\"tags\\":1,\\"tags\\":2}","l":[{"tags":1,"tags":2}],"tags":false}', d)).toBe('');
    expect(findDuplicateBuiltinMember('{"ownEntities":{"ownNotes":true},"relations":{"state":"x"}}', d)).toBe('');
  });
  it('handles escaped key names', () => {
    expect(findDuplicateBuiltinMember('{"t\\u0061gs":false,"tags":true}', d)).toBe('tags');
  });
});

function stringifyForTest(v: unknown) { return JSON.stringify(v); }
