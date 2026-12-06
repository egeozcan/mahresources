// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { _resetDocsCache, shortcodeCompletionSource } from './shortcodeCompletion.js';

// Shaped like GET /v1/shortcodes/docs; server/api_tests/shortcode_docs_formats_test.go
// pins that the live catalogue has these fields.
const docs = [
  { name: 'property', attrs: [{ name: 'format', type: 'enum', enum: ['date', 'currency', 'upper'] }] },
  {
    name: 'mrql',
    attrs: [
      { name: 'value', type: 'string' },
      { name: 'format', type: 'enum', enum: ['table', 'list', 'compact', 'custom'], valueModeEnum: ['date', 'currency', 'compact'] },
    ],
  },
];

async function complete(text: string) {
  const context = { pos: text.length, state: { sliceDoc: (from: number, to: number) => text.slice(from, to) } };
  return shortcodeCompletionSource(() => '{}')(context as never);
}

const labels = (r: { options: { label: string }[] } | null) => r?.options.map((o) => o.label);

describe('format= completion', () => {
  afterEach(() => {
    _resetDocsCache();
    vi.unstubAllGlobals();
  });

  it('offers the value formats on [property]', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    expect(labels(await complete('[property path="Price" format="'))).toContain('currency');
  });

  it('offers layouts on [mrql] without value=', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    expect(labels(await complete(`[mrql query='type = note' format="`))).toEqual(['table', 'list', 'compact', 'custom']);
  });

  it('offers value formats on [mrql] with value=', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    expect(labels(await complete(`[mrql query='type = note' value="count" format="`))).toEqual(['date', 'currency', 'compact']);
  });
});

describe('[mrql] format= mode follows the whole opener', () => {
  afterEach(() => {
    _resetDocsCache();
    vi.unstubAllGlobals();
  });

  async function completeAt(text: string, caret: number) {
    const context = { pos: caret, state: { doc: { length: text.length }, sliceDoc: (from: number, to: number) => text.slice(from, to) } };
    return shortcodeCompletionSource(() => '{}')(context as never);
  }

  it('sees value= after the caret', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql query='type = note' format="" value="count"]`;
    expect(labels(await completeAt(text, text.indexOf('format="') + 8))).toEqual(['date', 'currency', 'compact']);
  });

  it('ignores value= inside a quoted query and an empty value=', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql query='x value="y"' value="" format="`;
    expect(labels(await completeAt(text, text.length))).toEqual(['table', 'list', 'compact', 'custom']);
  });
  it('stops at the current opener when the caret is inside a quote', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql query="type = note" format=""] [mrql query="type = note" value="count"]`;
    expect(labels(await completeAt(text, text.indexOf('format="') + 8))).toEqual(['table', 'list', 'compact', 'custom']);
  });

  it('reads an unquoted value=', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql value=count format="`;
    expect(labels(await completeAt(text, text.length))).toEqual(['date', 'currency', 'compact']);
  });
  it('decodes entities as the server does', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql query='type = note' value=&quot;&quot; format="`;
    expect(labels(await completeAt(text, text.length))).toEqual(['table', 'list', 'compact', 'custom']);
  });
  it('decodes numeric entities with leading zeros', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql query='type = note' value=&#034;&#034; format="`;
    expect(labels(await completeAt(text, text.length))).toEqual(['table', 'list', 'compact', 'custom']);
  });

  it('sees value= after a long query', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql format="" query="${'name = x OR '.repeat(200)}name = y" value="count"]`;
    expect(labels(await completeAt(text, text.indexOf('format="') + 8))).toEqual(['date', 'currency', 'compact']);
  });
  it('decodes numeric entities without a semicolon', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    for (const v of ['&#34&#34', '&#00000034;&#00000034;']) {
      const text = `[mrql query='type = note' value=${v} format="`;
      expect(labels(await completeAt(text, text.length))).toEqual(['table', 'list', 'compact', 'custom']);
    }
  });

  it('does not read past the caret for an ordinary enum', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[property path="Name" format=""]` + 'x'.repeat(1 << 20);
    const caret = text.indexOf('format="') + 8;
    let widest = 0;
    const context = {
      pos: caret,
      state: { doc: { length: text.length }, sliceDoc: (from: number, to: number) => { widest = Math.max(widest, to - from); return text.slice(from, to); } },
    };
    expect(labels(await shortcodeCompletionSource(() => '{}')(context as never))).toContain('currency');
    expect(widest).toBeLessThanOrEqual(caret);
  });
  it('decodes named entities the way the server does', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    // &Tab; is whitespace, so there is no value= attribute.
    let text = `[mrql query='type = note' format="" value=&Tab;]`;
    expect(labels(await completeAt(text, text.indexOf('format="') + 8))).toEqual(['table', 'list', 'compact', 'custom']);
    // &equals; is =, so the server reads value="count".
    text = `[mrql query='type = note' format="" value&equals;"count"]`;
    expect(labels(await completeAt(text, text.indexOf('format="') + 8))).toEqual(['date', 'currency', 'compact']);
  });

  it('reads only near the caret when the opener ends soon', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql query='type = note' format="" value="count"]` + 'x'.repeat(1 << 20);
    const caret = text.indexOf('format="') + 8;
    let widest = 0;
    const context = {
      pos: caret,
      state: { doc: { length: text.length }, sliceDoc: (from: number, to: number) => { widest = Math.max(widest, to - from); return text.slice(from, to); } },
    };
    expect(labels(await shortcodeCompletionSource(() => '{}')(context as never))).toEqual(['date', 'currency', 'compact']);
    expect(widest).toBeLessThan(1 << 16);
  });
  it('reads attributes like the server: an NBSP stays inside an unquoted value', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql query='type = note AND name = $label' format="" param-label=Office&nbsp;value=count]`;
    expect(labels(await completeAt(text, text.indexOf('format="') + 8))).toEqual(['table', 'list', 'compact', 'custom']);
  });

  it('stays linear on an unfinished opener before a long word', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql format="` + 'x'.repeat(80000);
    const started = performance.now();
    expect(labels(await completeAt(text, text.indexOf('format="') + 8))).toEqual(['table', 'list', 'compact', 'custom']);
    expect(performance.now() - started).toBeLessThan(500);
  });
  it('ends the opener like the server when a quote never closes', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql query='type = note AND name = $label' format="" param-label=O'Reilly] value=count`;
    expect(labels(await completeAt(text, text.indexOf('format="') + 8))).toEqual(['table', 'list', 'compact', 'custom']);
  });

  it('bounds the look-ahead of an unfinished opener', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql format="` + 'x'.repeat(1 << 20);
    const caret = text.indexOf('format="') + 8;
    let total = 0;
    const context = {
      pos: caret,
      state: { doc: { length: text.length }, sliceDoc: (from: number, to: number) => { if (from >= caret) total += to - from; return text.slice(from, to); } },
    };
    expect(labels(await shortcodeCompletionSource(() => '{}')(context as never))).toEqual(['table', 'list', 'compact', 'custom']);
    expect(total).toBeLessThanOrEqual(1 << 16);
  });
  it('trims the opener like the server before decoding', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    // A raw trailing NBSP is trimmed away, so value= is unset.
    let text = `[mrql query='type = note' format="" value=\u00a0]`;
    expect(labels(await completeAt(text, text.indexOf('format="') + 8))).toEqual(['table', 'list', 'compact', 'custom']);
    // An encoded one is decoded after the trim, so value= is set.
    text = `[mrql query='type = note' format="" value=&nbsp;]`;
    expect(labels(await completeAt(text, text.indexOf('format="') + 8))).toEqual(['date', 'currency', 'compact']);
  });
  it('backtracks a quote pairing that never reaches a ], as the server does', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql query='type = note AND name = $label' format="" param-label=O'Reilly] David's value=count`;
    expect(labels(await completeAt(text, text.indexOf('format="') + 8))).toEqual(['table', 'list', 'compact', 'custom']);
  });

  it('leaves a one-digit decimal reference without ; literal, as Go does', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const text = `[mrql query='type = note' format="" value=&#9]`;
    expect(labels(await completeAt(text, text.indexOf('format="') + 8))).toEqual(['date', 'currency', 'compact']);
  });
  it('offers only timestamp units outside duration', async () => {
    const unitDocs = [{ name: 'meta', attrs: [{ name: 'format', type: 'enum', enum: ['unix', 'duration'] }, { name: 'unit', type: 'enum', enum: ['ms', 's', 'min', 'h', 'd'] }] }];
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => unitDocs })));
    let text = `[meta path="v" inline="true" format="unix" unit="`;
    expect(labels(await completeAt(text, text.length))).toEqual(['ms', 's']);
    _resetDocsCache();
    text = `[meta path="v" inline="true" format="duration" unit="`;
    expect(labels(await completeAt(text, text.length))).toEqual(['ms', 's', 'min', 'h', 'd']);
  });
  it('decodes numeric references with Go\'s int32 wraparound and quirks', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => docs })));
    const layouts = ['table', 'list', 'compact', 'custom'];
    const scalars = ['date', 'currency', 'compact'];
    const cases: [string, string[]][] = [
      ['&#4294967305;', layouts], // wraps to 9, a tab: no value=
      ['&#9', scalars], // Go leaves a short reference at the end literal
      ['&#x;', scalars], // Go decodes it to U+FFFD
      ['&#38;quot;&#38;quot;', scalars], // one decoding pass: &quot;&quot; stays text
    ];
    for (const [v, want] of cases) {
      const text = `[mrql query='type = note' format="" value=${v}]`;
      expect(labels(await completeAt(text, text.indexOf('format="') + 8)), v).toEqual(want);
    }
  });

  it('offers timestamp units for a layout-only time', async () => {
    const unitDocs = [{ name: 'meta', attrs: [{ name: 'layout', type: 'string' }, { name: 'unit', type: 'enum', enum: ['ms', 's', 'min', 'h', 'd'] }] }];
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => unitDocs })));
    const text = `[meta path="v" inline="true" layout="2006" unit="`;
    expect(labels(await completeAt(text, text.length))).toEqual(['ms', 's']);
  });
  it('does not trim format= outside [calc] when choosing units', async () => {
    const unitDocs = [{ name: 'meta', attrs: [{ name: 'format', type: 'enum', enum: ['duration'] }, { name: 'unit', type: 'enum', enum: ['ms', 's', 'min', 'h', 'd'] }] }];
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => unitDocs })));
    const text = `[meta path="v" inline="true" format=" duration " layout="2006" unit="`;
    expect(labels(await completeAt(text, text.length))).toEqual(['ms', 's']);
  });
  it('trims a [calc] format= the way Go does', async () => {
    const unitDocs = [{ name: 'calc', attrs: [{ name: 'format', type: 'enum', enum: ['duration'] }, { name: 'unit', type: 'enum', enum: ['ms', 's', 'min', 'h', 'd'] }] }];
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => unitDocs })));
    const text = `[calc expr="2" format="\u0085duration\u0085" unit="`;
    expect(labels(await completeAt(text, text.length))).toEqual(['ms', 's', 'min', 'h', 'd']);
  });
});
