import { afterEach, describe, expect, it, vi } from 'vitest';
import { templateBundle } from './templateBundle.js';
import { sectionConfigForm, stripUnsafeKeys, mergeSectionConfig, sectionConfigDefaults, currentSectionConfigJson, UNSERIALIZABLE, exceedsDepth } from './sectionConfigForm.js';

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

describe('mergeSectionConfig and form init (master merge semantics)', () => {
  const d = () => sectionConfigDefaults('group');

  it('a plain object over a built-in section assigns key by key, keeping omitted keys', () => {
    const f = sectionConfigForm('{"ownEntities":{"state":"open"}}', 'group');
    expect(f.config.ownEntities).toEqual({ state: 'open', ownNotes: true, ownGroups: true, ownResources: true });
  });

  it('a null or scalar for a built-in section keeps the default section', () => {
    const config: Record<string, any> = JSON.parse(JSON.stringify(d()));
    config.ownEntities.state = 'off';
    mergeSectionConfig(config, JSON.parse('{"ownEntities":null,"relations":5}'), d());
    expect(config.ownEntities.state).toBe('off');
    expect(config.relations.state).toBe('default');
  });

  it('extension keys are replaced or merged as master did', () => {
    const f = sectionConfigForm('{"future":null,"other":{"a":1}}', 'group');
    expect(f.config.future).toBeNull();
    expect(f.config.other).toEqual({ a: 1 });
    const config: Record<string, any> = { future: { compact: true } };
    mergeSectionConfig(config, JSON.parse('{"future":null}'), d());
    expect(config.future).toBeNull();
  });

  it('does not mutate the defaults it is given', () => {
    const defaults = d();
    const snap = JSON.stringify(defaults);
    const config: Record<string, any> = JSON.parse(snap);
    mergeSectionConfig(config, JSON.parse('{"ownEntities":{"state":"open"}}'), defaults);
    expect(JSON.stringify(defaults)).toBe(snap);
  });

  it('extension keys survive edit and serialize, both spellings kept as stored', () => {
    const f = sectionConfigForm('{"ownEntities":{"futureFlag":true},"OWNENTITIES":null,"tags":false}', 'group');
    expect(f.config.ownEntities.futureFlag).toBe(true);
    expect(f.config.OWNENTITIES).toBeNull();
    f.config.tags = true;
    f.dirty = true;
    const out = JSON.parse(f.serialized());
    expect(out.ownEntities.futureFlag).toBe(true);
    expect(Object.hasOwn(out, 'OWNENTITIES')).toBe(true);
    expect(out.OWNENTITIES).toBeNull();
    const g = sectionConfigForm('{"ownEntities":{"futureFlag":true},"OWNENTITIES":null}', 'group');
    g.dirty = true;
    const o2 = JSON.parse(g.serialized());
    expect(o2.ownEntities.futureFlag).toBe(true);
    expect(o2.OWNENTITIES).toBeNull();
  });

  it('reports whether anything changed', () => {
    const config: Record<string, any> = JSON.parse(JSON.stringify(d()));
    config.future = { a: [1, { b: 2 }] };
    expect(mergeSectionConfig(config, {}, d())).toBe(false);
    expect(mergeSectionConfig(config, JSON.parse('{"tags":true,"ownEntities":{"state":"default"},"future":{"a":[1,{"b":2}]}}'), d())).toBe(false);
    expect(mergeSectionConfig(config, JSON.parse('{"ownEntities":{"state":"open"}}'), d())).toBe(true);
    expect(mergeSectionConfig(config, JSON.parse('{"brandNew":null}'), d())).toBe(true);
    expect(mergeSectionConfig(config, null, d())).toBe(false);
    expect(mergeSectionConfig(config, JSON.parse('{"ownEntities":null}'), d())).toBe(false);
  });

  it('treats a config that cannot be stringified as changed', () => {
    const config: Record<string, any> = { future: { n: 10n } };
    expect(mergeSectionConfig(config, { x: 1 }, {})).toBe(true);
  });

  it('keeps ordinary constructor and prototype keys as data', () => {
    const f = sectionConfigForm('{"constructor":{"prototype":1},"prototype":"p"}', 'group');
    expect(f.config.constructor).toEqual({ prototype: 1 });
    expect(f.config.prototype).toBe('p');
    expect(Object.getPrototypeOf(f.config)).toBe(Object.prototype);
  });

  it('discardLayoutChanges restores the loaded layout and clears dirty', () => {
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

  it('discardLayoutChanges removes only the SectionConfig provenance the form would report', () => {
    const listeners: Record<string, (e: any) => void> = {};
    const doc = {
      addEventListener: (name: string, fn: (e: any) => void) => { listeners[name] = fn; },
      dispatchEvent: (e: any) => { listeners[e.type]?.(e); return true; },
      querySelector: () => null,
    };
    vi.stubGlobal('document', doc);
    vi.stubGlobal('CustomEvent', class { type: string; detail: unknown; constructor(t: string, i: any) { this.type = t; this.detail = i.detail; } });
    try {
      const tb: any = templateBundle({ carrier: 'category' });
      tb.sections = [];
      tb.loadSources = async () => {};
      tb.loadPresets = async () => {};
      tb.loadRevisionFromUrl = () => {};
      tb.$watch = () => {};
      tb.$root = {};
      tb.init();
      tb.recordApplied('loaded:7:SectionConfig');
      tb.recordApplied('loaded:7:CustomHeader');
      tb.recordApplied('loaded:8');
      tb.recordApplied('preset:x');
      const f = sectionConfigForm('{"tags":false}', 'group');
      f.dirty = true;
      f.discardLayoutChanges();
      expect(tb.appliedEntries).toEqual(['loaded:7:CustomHeader', 'loaded:8', 'preset:x']);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('discardLayoutChanges focuses the first enabled checkbox after the next tick', () => {
    const f: any = sectionConfigForm('{}', 'group');
    const focus = vi.fn();
    const querySelector = vi.fn(() => ({ focus }));
    let tick: (() => void) | null = null;
    f.$nextTick = (fn: () => void) => { tick = fn; };
    f.discardLayoutChanges({ querySelector });
    expect(focus).not.toHaveBeenCalled();
    tick!();
    expect(querySelector).toHaveBeenCalledWith(expect.stringContaining('checkbox'));
    expect(focus).toHaveBeenCalledTimes(1);
  });

  it('mergeSectionConfig with replace=true replaces supplied top-level values', () => {
    const defaults = sectionConfigDefaults('group');
    const config: any = sectionConfigDefaults('group');
    config.ownEntities.ownNotes = false;
    mergeSectionConfig(config, JSON.parse('{"ownEntities":{"state":"open"}}'), defaults, true);
    expect(config.ownEntities).toEqual({ state: 'open' });
  });
});

describe('__proto__ in stored layouts (issue #154)', () => {
  afterEach(() => {
    delete (Object.prototype as Record<string, unknown>).polluted;
  });

  it('is dropped at the top level, in a section and deep inside an extension without polluting', () => {
    const f = sectionConfigForm(
      '{"__proto__":{"polluted":1},"ownEntities":{"__proto__":{"polluted":2},"state":"open"},"future":{"a":{"b":[{"__proto__":{"polluted":3}}],"__proto__":{"polluted":4}}}}',
      'group',
    );
    expect(({} as Record<string, unknown>).polluted).toBeUndefined();
    expect(JSON.stringify(f.config)).not.toContain('__proto__');
    expect(f.config.ownEntities.state).toBe('open');
    expect(f.config.future).toEqual({ a: { b: [{}] } });
  });
});


describe('stripUnsafeKeys: deep nesting', () => {
  // JSON.stringify recurses, and a CI runner's stack overflows on 5000 levels
  // before the code under test is involved; serialize iteratively instead.
  function iterStringify(value: unknown): string {
    const out: string[] = [];
    const stack: Array<{ lit?: string; v?: unknown }> = [{ v: value }];
    while (stack.length) {
      const f = stack.pop()!;
      if (f.lit !== undefined) { out.push(f.lit); continue; }
      const x = f.v;
      if (Array.isArray(x)) {
        out.push('[');
        stack.push({ lit: ']' });
        for (let i = x.length - 1; i >= 0; i--) {
          stack.push({ v: x[i] });
          if (i > 0) stack.push({ lit: ',' });
        }
      } else if (x !== null && typeof x === 'object') {
        out.push('{');
        stack.push({ lit: '}' });
        const keys = Object.keys(x as object);
        for (let i = keys.length - 1; i >= 0; i--) {
          stack.push({ v: (x as Record<string, unknown>)[keys[i]] });
          stack.push({ lit: JSON.stringify(keys[i]) + ':' });
          if (i > 0) stack.push({ lit: ',' });
        }
      } else {
        out.push(JSON.stringify(x));
      }
    }
    return out.join('');
  }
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
      expect(iterStringify(stripUnsafeKeys(parsed))).toBe(raw);
    }
  });

  it('drops __proto__ deep inside the nesting', () => {
    const raw = '{"x":' + deepObject(3000).replace('1}', '1,"__proto__":{"p":1}}') + '}';
    const out = stripUnsafeKeys(JSON.parse(raw));
    expect(iterStringify(out)).not.toContain('__proto__');
    expect(iterStringify(out)).toBe('{"x":' + deepObject(3000) + '}');
  });

  it('initializes the form with a deeply nested extension value and serializes it intact', () => {
    const ext = deepArray(2500);
    const { config } = sectionConfigForm(`{"future":${ext},"tags":false}`, 'group');
    expect(config.tags).toBe(false);
    expect(iterStringify(config.future)).toBe(ext);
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
  // A generic stringify failure: JSON.stringify throws a TypeError on a BigInt.
  function unstringifiable(): any {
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
    f.config.future = unstringifiable();
    f.dirty = true;
    expect(f.serialized()).toBe(UNSERIALIZABLE);
    expect(f.serialized()).not.toBe('');
    expect(() => JSON.parse(f.serialized())).toThrow();
    expect(f.serializeError()).toMatch(/too deeply nested/);
  });

  it('an untouched unstringifiable value stays quiet and keeps the stored column', () => {
    const f = sectionConfigForm('{}', 'note');
    f.config.future = unstringifiable();
    expect(f.serialized()).toBe('');
    expect(f.serializeError()).toBe('');
  });

  it('a real 100-level nested stored layout loads untouched, submits nothing, and is refused as too deep after an edit', () => {
    const stored = '{"tags":false,"future":' + '{"a":'.repeat(100) + '1' + '}'.repeat(100) + '}';
    const f = sectionConfigForm(stored, 'group');
    expect(f.config.tags).toBe(false);
    expect(f.dirty).toBe(false);
    expect(f.serialized()).toBe('');
    expect(f.serializeError()).toBe('');
    f.dirty = true;
    expect(f.serialized()).toBe(UNSERIALIZABLE);
    expect(f.serializeError()).toMatch(/nested too deeply/);
  });

  it('blockSubmit cancels the submit of the form holding the fieldset only on failure', () => {
    const f = sectionConfigForm('{}', 'note');
    const el = {};
    const mk = () => ({ target: { contains: (x: unknown) => x === el }, preventDefault: vi.fn(), stopPropagation: vi.fn() });
    let ev = mk();
    f.blockSubmit(ev, el);
    expect(ev.preventDefault).not.toHaveBeenCalled();
    f.config.future = unstringifiable();
    f.dirty = true;
    ev = mk();
    f.blockSubmit(ev, el);
    expect(ev.preventDefault).toHaveBeenCalled();
    ev = { ...mk(), target: { contains: () => false } };
    f.blockSubmit(ev, el);
    expect(ev.preventDefault).not.toHaveBeenCalled();
  });
});

describe('mergeSectionConfig: deep values', () => {
  it('compares 5000-deep values without throwing', () => {
    const raw = '['.repeat(5000) + '1' + ']'.repeat(5000);
    const config: Record<string, any> = { future: JSON.parse(raw) };
    expect(() => mergeSectionConfig(config, { future: JSON.parse(raw) }, {})).not.toThrow();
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

});

// A legacy "1e400" parses to Infinity, which JSON.stringify writes as null, so a
// text comparison missed a bundle replacing it with null, and an edit that kept
// it would have been saved as null silently.
describe('non-finite numbers in a layout', () => {
  it('a bundle replacing a stored 1e400 extension with null is a change and serializes null', () => {
    const form = sectionConfigForm('{"ext":1e400}', 'group');
    expect(form.config.ext).toBe(Infinity);
    expect(mergeSectionConfig(form.config, { ext: null }, sectionConfigDefaults('group'), true)).toBe(true);
    form.dirty = true;
    expect(form.unsendable()).toBe('');
    expect(JSON.parse(form.serialized()).ext).toBeNull();
  });

  it('re-applying the same finite or non-finite value is not a change', () => {
    const form = sectionConfigForm('{"ext":1e400,"deep":{"a":[1,2]}}', 'group');
    expect(mergeSectionConfig(form.config, { deep: { a: [1, 2] } }, sectionConfigDefaults('group'), true)).toBe(false);
    expect(mergeSectionConfig(form.config, { deep: { a: [1, 3] } }, sectionConfigDefaults('group'), true)).toBe(true);
  });

  it('refuses a dirty layout that still holds Infinity, with a message', () => {
    const form = sectionConfigForm('{"ext":{"n":[1e400]}}', 'group');
    expect(form.unsendable()).toBe('');
    form.dirty = true;
    expect(form.unsendable()).toMatch(/not finite/);
    expect(form.serializeError()).toMatch(/Discard layout changes/);
    expect(form.serialized()).toBe(UNSERIALIZABLE);
    form.discardLayoutChanges({ querySelector: () => null });
    expect(form.unsendable()).toBe('');
  });
});

describe('the create and edit form part', () => {
  it('reads what is stored, and junk as not said', () => {
    const f = sectionConfigForm('{"form":{"title":"Details","fields":{"url":{"state":"off"},"owner":{"label":"Who"},"tags":{"state":"gone","label":3}}}}', 'group');
    expect(f.formTitle()).toBe('Details');
    expect([f.formState('url'), f.formState('owner'), f.formState('tags')]).toEqual(['off', 'show', 'show']);
    expect([f.formLabel('owner'), f.formLabel('tags')]).toEqual(['Who', '']);
    for (const junk of ['{"form":null}', '{"form":[1]}', '{"form":{"fields":"x"}}', '{"form":{"fields":{"url":false}}}']) {
      const g = sectionConfigForm(junk, 'note');
      expect([g.formTitle(), g.formState('url'), g.formLabel('url')]).toEqual(['', 'show', '']);
      g.setFormField('url', 'state', 'more');
      expect(g.config.form.fields.url).toEqual({ state: 'more' });
    }
  });

  it('an edit makes the layout dirty and is sent', () => {
    const f = sectionConfigForm('', 'group');
    expect(f.config.form).toBeUndefined();
    f.setFormField('owner', 'label', 'Holder');
    f.setFormField('url', 'state', 'off');
    f.setFormTitle('Details');
    expect(f.dirty).toBe(true);
    expect(JSON.parse(f.serialized()).form).toEqual({ title: 'Details', fields: { owner: { label: 'Holder' }, url: { state: 'off' } } });
  });

  it('taking everything back leaves no trace, and keeps keys it does not know', () => {
    const f = sectionConfigForm('{"form":{"fields":{"url":{"state":"off","label":"Link"}}}}', 'group');
    f.setFormField('url', 'state', 'show');
    f.setFormField('url', 'label', '  ');
    expect('form' in f.config).toBe(false);
    const g = sectionConfigForm('{"form":{"later":1,"fields":{"url":{"state":"off","x":2}}}}', 'group');
    g.setFormField('url', 'state', 'show');
    expect(g.config.form).toEqual({ later: 1, fields: { url: { x: 2 } } });
  });
});

describe('sectionConfigForm: the calendar date', () => {
  it('starts empty, keeps a stored one and saves an edit', () => {
    for (const type of ['group', 'resource', 'note']) expect(sectionConfigForm('{}', type).config.calendarDate).toBe('');
    const form = sectionConfigForm('{"calendarDate":"meta.due"}', 'group');
    expect(form.config.calendarDate).toBe('meta.due');
    form.config.calendarDate = 'updated';
    form.dirty = true;
    expect(JSON.parse(form.serialized()).calendarDate).toBe('updated');
  });

  it('says when the calendar would ignore it', () => {
    const ignored = (value: unknown, type: string) => {
      const form = sectionConfigForm('{}', type);
      form.config.calendarDate = value;
      return form.calendarDateIgnored();
    };
    for (const ok of ['', 'created', 'updated', 'meta.due', 'meta.event.date']) expect(ignored(ok, 'group')).toBe(false);
    for (const bad of ['due', 'Created', 'meta.', 'meta.a..b', 'meta. ', 'meta.a"b', 5]) expect(ignored(bad, 'group')).toBe(true);
    for (const typed of ['startDate', 'endDate']) {
      expect(ignored(typed, 'note')).toBe(false);
      expect(ignored(typed, 'resource')).toBe(true);
    }
  });
});
