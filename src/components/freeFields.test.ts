import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { freeFields, getJSONOrObjValue } from './freeFields.js';
import { resetMetaEditorsCacheForTests } from '../schema-editor/meta-editor-registry.ts';

// The create forms render freeFields inside `x-if="!currentSchema"`, so switching the
// category destroys and rebuilds it. Whatever init() hangs on the window has to come off
// again, or every rebuild leaves the old component alive behind a listener and an effect.
describe('freeFields lifecycle', () => {
  const runner = () => {};
  let alpine: { effect: ReturnType<typeof vi.fn>; release: ReturnType<typeof vi.fn> };

  beforeEach(() => {
    resetMetaEditorsCacheForTests();
    alpine = { effect: vi.fn(() => runner), release: vi.fn() };
    vi.stubGlobal('window', {
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      Alpine: alpine,
    });
  });

  afterEach(() => {
    resetMetaEditorsCacheForTests();
    vi.unstubAllGlobals();
  });

  function mount(opts: Record<string, any> = {}) {
    const field = freeFields({ name: 'Meta', url: '', jsonOutput: true, id: 'f1', title: 'Meta', fromJSON: { a: 1 }, ...opts }) as any;
    field.$el = { closest: () => null, dispatchEvent: vi.fn() };
    return field;
  }

  it('init() assigns only fields the component declares', async () => {
    const field = mount();
    const declared = new Set(Object.keys(field));
    await field.init();
    expect(Object.keys(field).filter(key => !declared.has(key))).toEqual([]);
  });

  it('destroy() removes the window listener and releases the effect init() created', async () => {
    const field = mount();
    await field.init();
    const [[type, listener]] = vi.mocked(window.addEventListener).mock.calls;
    expect(type).toBe('schema-fields-claimed');
    expect(alpine.effect).toHaveBeenCalledOnce();

    field.destroy();
    expect(window.removeEventListener).toHaveBeenCalledWith('schema-fields-claimed', listener);
    expect(alpine.release).toHaveBeenCalledWith(runner);
  });

  it('normalizes string jsonOutput, latches editors across clear, omits untouched/cleared rows, and hands off focus on fast Tab', async () => {
    const editors = [
      {
        type: 'plugin:meta-editors:color-swatch',
        pluginName: 'meta-editors',
        editorName: 'color-swatch',
        label: 'Color Swatch',
        priority: 10,
        match: { paths: ['color'], value_types: ['string', 'null'] },
        ui: { layout: 'card', allow_raw_toggle: true },
      },
      {
        type: 'plugin:meta-editors:geo-coords',
        pluginName: 'meta-editors',
        editorName: 'geo-coords',
        label: 'Geo Coordinates',
        priority: 20,
        match: { object_keys: ['lat', 'lng'] },
        ui: { layout: 'card', allow_raw_toggle: true },
      },
    ];
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, json: async () => editors }));

    let effectFn: (() => void) | null = null;
    alpine.effect = vi.fn((fn: () => void) => {
      effectFn = fn;
      fn();
      return runner;
    });

    const listeners: Record<string, (ev: any) => void> = {};
    const hostEl = {
      dataset: { entityType: 'group', entityId: '9', categoryId: '4' },
      addEventListener: vi.fn((type: string, cb: (ev: any) => void) => { listeners[type] = cb; }),
      removeEventListener: vi.fn(),
    };

    const field = freeFields({
      name: 'Meta',
      url: '',
      jsonOutput: 'true',
      id: 'ff1',
      title: 'Meta',
      fromJSON: { place: { lat: 10, lng: 20 } },
    }) as any;
    field.$el = {
      closest: (sel: string) => (sel === '[data-entity-type]' ? hostEl : null),
      dispatchEvent: vi.fn(),
    };

    await field.init();
    expect(field.isJsonOutput).toBe(true);
    expect(field.categoryId).toBe(4);
    expect(field.activeEditorFor(field.fields[0])?.type).toBe('plugin:meta-editors:geo-coords');

    // Clearing a shape-matched row keeps geo-coords latched and omits the cleared key from jsonText.
    field.handleCustomValueChange(field.fields[0], { detail: { value: undefined } });
    expect(field.activeEditorFor(field.fields[0])?.type).toBe('plugin:meta-editors:geo-coords');
    effectFn!();
    expect(JSON.parse(field.jsonText)).toEqual({});

    // Fast-Tab from newly added key input ("color") to its value input sets _focusOnMount = true,
    // even if a prior synchronous resolution already latched the editor before blur arrived.
    field.addField();
    const row2 = field.fields[1];
    row2.name = 'color';
    field.resolveRowEditor(row2);
    expect(row2._focusOnMount).toBe(false);
    field.onKeyBlur(row2, { relatedTarget: { id: `ff1-field-${row2._uid}-value` } });
    expect(field.activeEditorFor(row2)?.type).toBe('plugin:meta-editors:color-swatch');
    expect(row2._focusOnMount).toBe(true);

    // Untouched empty custom row is omitted from jsonText until user sets a value.
    effectFn!();
    expect(JSON.parse(field.jsonText)).toEqual({});

    // Category change event updates categoryId and resets row state.
    listeners['meta-category-changed']({ detail: { categoryId: 7 } });
    expect(field.categoryId).toBe(7);

    // Escaped JSON strings round-trip without losing escapes.
    expect(getJSONOrObjValue('"a\\"b\\nc"')).toBe('a"b\nc');

    // setFields normalizes external rows (e.g. mrqlBar sync) so every row gets a distinct _uid.
    field.setFields([
      { name: 'a', operation: 'EQ', value: '1' },
      { name: 'b', operation: 'EQ', value: '2' },
    ]);
    expect(field.fields).toHaveLength(2);
    expect(field.fields[0]._uid).toBeTypeOf('number');
    expect(field.fields[1]._uid).toBeTypeOf('number');
    expect(field.fields[0]._uid).not.toBe(field.fields[1]._uid);
  });
});
