// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  loadPluginEditorAssets,
  resetPluginEditorAssetsForTests,
} from '../utils/pluginEditorAssets';
import {
  resetMetaEditorsCacheForTests,
  type PluginMetaEditorDescriptor,
} from './meta-editor-registry';
import { initMahMetaEditorsSDK } from './plugin-meta-editor-sdk';
import './plugin-meta-editor-host';
import './modes/form-mode';
import './tree/detail-panel';
import type { PluginMetaEditorHost } from './plugin-meta-editor-host';
import type { SchemaFormMode } from './modes/form-mode';

function descriptor(overrides: Partial<PluginMetaEditorDescriptor> = {}): PluginMetaEditorDescriptor {
  return {
    type: 'plugin:demo:swatch',
    pluginName: 'demo',
    editorName: 'swatch',
    label: 'Color Swatch',
    priority: 10,
    match: { paths: ['color'], value_types: ['string', 'null'] },
    ui: { layout: 'card', accent_color: '#b45309', allow_raw_toggle: true },
    ...overrides,
  };
}

afterEach(() => {
  document.body.replaceChildren();
  document.head.querySelectorAll('script[src*="/plugins/"], link[href*="/plugins/"]').forEach((el) => el.remove());
  resetMetaEditorsCacheForTests();
  resetPluginEditorAssetsForTests();
  window.MahMetaEditors?.unregister('plugin:demo:swatch');
  window.MahMetaEditors?.unregister('plugin:demo:coords');
  vi.restoreAllMocks();
});

describe('loadPluginEditorAssets', () => {
  it('rejects out-of-scope, remote, traversal, query, and wrong-extension asset URLs', async () => {
    const badScripts = [
      'https://evil.example/a.js',
      '/plugins/other/public/a.js',
      '/plugins/demo/public/../secret.js',
      '/plugins/demo/public/a.js?x=1',
      '/plugins/demo/public/a.js#h',
      '/plugins/demo/public/a.css',
      '/plugins/demo/public/a\\b.js',
    ];
    for (const s of badScripts) {
      await expect(loadPluginEditorAssets('plugin:demo:swatch', [s], [])).rejects.toThrow(/Invalid plugin meta editor asset/);
    }

    const badStyles = [
      'https://evil.example/a.css',
      '/plugins/other/public/a.css',
      '/plugins/demo/public/a.js',
    ];
    for (const c of badStyles) {
      await expect(loadPluginEditorAssets('plugin:demo:swatch', [], [c])).rejects.toThrow(/Invalid plugin meta editor asset/);
    }
  });
});

describe('PluginMetaEditorHost & SchemaFormMode integration', () => {
  it('mounts SDK controller, preserves persistent DOM on error, uses square accent border corners, and suppresses self-echoes', async () => {
    const sdk = initMahMetaEditorsSDK();
    const updates: any[] = [];
    let destroyed = false;

    sdk.register('plugin:demo:swatch', {
      mount(root, ctx) {
        const input = root.querySelector<HTMLInputElement>('input')!;
        input.value = String(ctx.value || '');
        input.addEventListener('input', () => ctx.setValue(input.value));
        return {
          update(nextCtx) {
            updates.push(nextCtx.changed);
          },
          validate(val) {
            return val === 'bad' ? 'Invalid hex color' : null;
          },
          focus() {
            input.focus();
          },
          destroy() {
            destroyed = true;
          },
        };
      },
    });

    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        json: async () => ({
          html: '<input type="text" class="demo-hex">',
          scripts: [],
          styles: [],
          ui: { layout: 'card', accent_color: '#b45309', allow_raw_toggle: true },
        }),
      }),
    );

    const host = document.createElement('plugin-meta-editor-host') as PluginMetaEditorHost;
    host.editor = descriptor();
    host.value = '#112233';
    host.fieldPath = 'color';
    host.fieldLabel = 'Color';
    host.meta = { color: '#112233', title: 'A' };

    const emitted: unknown[] = [];
    const mountedPromise = new Promise<void>((resolve) =>
      host.addEventListener('editor-mounted', () => resolve(), { once: true }),
    );
    host.addEventListener('editor-value-change', (e: Event) => {
      emitted.push((e as CustomEvent).detail.value);
    });

    document.body.append(host);
    await mountedPromise;
    await host.updateComplete;

    // Card with accent border keeps left corners square.
    const group = host.querySelector('[role="group"]')!;
    expect(group.className).toContain('border-l-4');
    expect(group.className).toContain('rounded-l-none');
    expect(group.className).toContain('rounded-r-md');

    const inputBefore = host.querySelector<HTMLInputElement>('input.demo-hex')!;
    inputBefore.value = 'bad';
    inputBefore.dispatchEvent(new Event('input'));
    expect(emitted).toEqual(['bad']);

    // Echoing back a freshly parsed object (same value) must NOT trigger update().
    host.value = 'bad';
    host.meta = { color: 'bad', title: 'A' };
    await host.updateComplete;
    expect(updates).toEqual([]);

    // Triggering validation error must keep the exact same input DOM node alive.
    expect(host.runValidation()).toBe('Invalid hex color');
    await host.updateComplete;
    expect(host.querySelector('input.demo-hex')).toBe(inputBefore);
    expect(host.querySelector('[role="alert"]')?.textContent).toBe('Invalid hex color');

    // Sibling meta change fires update with changed.meta=true, changed.value=false.
    host.meta = { color: 'bad', title: 'B' };
    await host.updateComplete;
    expect(updates).toEqual([{ value: false, meta: true, required: false, concrete: false }]);

    host.remove();
    expect(destroyed).toBe(true);
  });

  it('falls back cleanly on HTTP 500 render error and preserves entity saving in schema-form-mode', async () => {
    const desc = descriptor();
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string) => {
        if (url === '/v1/plugin/metaEditors') {
          return Promise.resolve({ ok: true, json: async () => [desc] });
        }
        return Promise.resolve({ ok: false, status: 500, json: async () => ({ error: 'boom' }) });
      }),
    );

    const form = document.createElement('form');
    const fm = document.createElement('schema-form-mode') as SchemaFormMode;
    fm.schema = {
      type: 'object',
      properties: {
        color: { type: 'string', title: 'Accent', description: 'Pick accent' },
      },
    };
    fm.value = { color: '#abcdef' };
    fm.entityType = 'group';
    form.append(fm);
    document.body.append(form);

    await vi.waitFor(() => {
      const status = fm.querySelector('[role="status"]');
      expect(status?.textContent).toContain('Custom editor Color Swatch could not load');
    });

    // Built-in default input is present with the preserved value.
    const fallbackInput = fm.querySelector<HTMLInputElement>('input[type="text"]');
    expect(fallbackInput?.value).toBe('#abcdef');
  });

  it('skips plugin-owned Light-DOM controls in schema-form-mode submit, respects concrete rules, and cleans up _boundForm on disconnect', async () => {
    const sdk = initMahMetaEditorsSDK();
    let invalid = true;
    sdk.register('plugin:demo:swatch', {
      mount(root) {
        const input = root.querySelector<HTMLInputElement>('input')!;
        return {
          validate() {
            return invalid ? 'Must be valid hex' : null;
          },
          focus() {
            input.focus();
          },
        };
      },
    });

    const desc = descriptor();
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string) => {
        if (url === '/v1/plugin/metaEditors') {
          return Promise.resolve({ ok: true, json: async () => [desc] });
        }
        return Promise.resolve({
          ok: true,
          json: async () => ({
            html: '<input id="internal-plugin-input" type="text" aria-required="true" value="">',
            scripts: [],
            styles: [],
            ui: desc.ui,
          }),
        });
      }),
    );

    const form = document.createElement('form');
    const fm = document.createElement('schema-form-mode') as SchemaFormMode;
    fm.schema = {
      type: 'object',
      properties: {
        color: { type: 'string', title: 'Color', 'x-concrete': true },
      },
    };
    fm.value = {};
    fm.entityType = 'resource';
    form.append(fm);
    document.body.append(form);

    await vi.waitFor(() => {
      expect(fm.querySelector('#internal-plugin-input')).not.toBeNull();
    });

    const submitEv1 = new Event('submit', { cancelable: true });
    form.dispatchEvent(submitEv1);
    expect(submitEv1.defaultPrevented).toBe(true);
    const hostEl = fm.querySelector('plugin-meta-editor-host') as PluginMetaEditorHost;
    await hostEl.updateComplete;
    expect(fm.querySelector('[role="alert"]')?.textContent).toBe('Must be valid hex');

    // Removing schema-form-mode cleanly unhooks _boundForm even though closest('form') is null on disconnect.
    fm.remove();
    expect(form.noValidate).toBe(false);
    const submitEv2 = new Event('submit', { cancelable: true });
    form.dispatchEvent(submitEv2);
    expect(submitEv2.defaultPrevented).toBe(false);

    invalid = false;
  });

  it('does not attach outer form validation in preview mode', async () => {
    const form = document.createElement('form');
    const fm = document.createElement('schema-form-mode') as SchemaFormMode;
    fm.editorMode = 'preview';
    fm.schema = { type: 'object', required: ['title'], properties: { title: { type: 'string' } } };
    fm.value = {};
    form.append(fm);
    document.body.append(form);
    await fm.updateComplete;

    expect(form.noValidate).toBe(false);
    const submitEv = new Event('submit', { cancelable: true });
    form.dispatchEvent(submitEv);
    expect(submitEv.defaultPrevented).toBe(false);
  });

  it('renders Editor (x-editor) selector on non-root, non-$defs detail-panel nodes and preserves unknown values', async () => {
    const desc = descriptor();
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({ ok: true, json: async () => [desc] }),
    );

    const panel = document.createElement('schema-detail-panel') as any;
    panel.isRoot = true;
    panel.node = { id: 'root', name: 'root', type: 'object', schema: { type: 'object' }, required: false };
    document.body.append(panel);
    await panel.updateComplete;
    expect(panel.shadowRoot?.querySelector('#prop-x-editor')).toBeNull();

    panel.isRoot = false;
    panel.node = {
      id: 'n1',
      name: 'color',
      type: 'string',
      schema: { type: 'string', 'x-editor': 'plugin:offline:legacy' },
      required: false,
    };
    await panel.updateComplete;
    await vi.waitFor(() => {
      const sel = panel.shadowRoot?.querySelector('#prop-x-editor') as HTMLSelectElement | null;
      expect(sel).not.toBeNull();
      expect(sel!.value).toBe('plugin:offline:legacy');
    });
  });

  it('does not flatten oneOf/anyOf combinators before editor matching (keeps non-matching variant reachable)', async () => {
    const geoDesc = descriptor({
      type: 'plugin:demo:coords',
      editorName: 'coords',
      label: 'Geo Coordinates',
      match: { object_keys: ['lat', 'lng'] },
    });
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({ ok: true, json: async () => [geoDesc] }),
    );

    const fm = document.createElement('schema-form-mode') as SchemaFormMode;
    fm.schema = {
      type: 'object',
      properties: {
        where: {
          title: 'Where',
          oneOf: [
            {
              title: 'Coordinates',
              type: 'object',
              properties: { lat: { type: 'number' }, lng: { type: 'number' } },
            },
            {
              title: 'Address',
              type: 'string',
            },
          ],
        },
      },
    };
    fm.value = { where: '123 Main St' };
    fm.entityType = 'group';
    document.body.append(fm);
    await fm.updateComplete;
    await new Promise((r) => setTimeout(r, 20));
    await fm.updateComplete;

    // Must NOT hijack the oneOf property with geo-coords; variant selector and string value stay intact.
    expect(fm.querySelector('plugin-meta-editor-host')).toBeNull();
    expect(fm.querySelector('select[aria-label*="Select variant"]')).not.toBeNull();
    const textInput = fm.querySelector<HTMLInputElement>('input[type="text"]');
    expect(textInput?.value).toBe('123 Main St');
  });

  it('passes server JSON read_only=true to JS controllers and emits editor-ui-change when reverting dynamic ui', async () => {
    const sdk = initMahMetaEditorsSDK();
    let seenReadOnly = false;
    sdk.register('plugin:demo:swatch', {
      mount(_root, ctx) {
        seenReadOnly = ctx.readOnly;
      },
    });

    let call = 0;
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async () => {
        call++;
        return {
          ok: true,
          json: async () => ({
            html: '<input type="text">',
            scripts: [],
            styles: [],
            read_only: true,
            ui:
              call === 1
                ? { layout: 'card', hide_label: true, allow_raw_toggle: true }
                : { layout: 'card', hide_label: false, allow_raw_toggle: true },
          }),
        };
      }),
    );

    const host = document.createElement('plugin-meta-editor-host') as PluginMetaEditorHost;
    host.editor = descriptor({ ui: { layout: 'card', hide_label: false, allow_raw_toggle: true } });
    host.fieldPath = 'color';
    host.schema = { type: 'string', minLength: 1 };

    const uiEvents: boolean[] = [];
    host.addEventListener('editor-ui-change', (e: Event) => {
      uiEvents.push(Boolean((e as CustomEvent).detail.ui.hide_label));
    });

    const firstMount = new Promise<void>((r) => host.addEventListener('editor-mounted', () => r(), { once: true }));
    document.body.append(host);
    await firstMount;
    expect(seenReadOnly).toBe(true);
    expect(uiEvents).toEqual([true]);

    // Trigger a re-render with a schema change that reverts hide_label back to false.
    const secondMount = new Promise<void>((r) => host.addEventListener('editor-mounted', () => r(), { once: true }));
    host.schema = { type: 'string', minLength: 3 };
    await secondMount;
    expect(uiEvents).toEqual([true, false]);
  });

  it('does not let path-matched editors hijack oneOf combinators, activates on empty string array items, and inherits $ref title/description', async () => {
    const colorDesc = descriptor({
      type: 'plugin:demo:color',
      editorName: 'color',
      label: 'Color Swatch',
      match: { paths: ['color'], value_types: ['string', 'null'] },
    });
    const strictStringColorDesc = descriptor({
      type: 'plugin:demo:strict-color',
      editorName: 'strict-color',
      label: 'Strict Color',
      match: { schema_formats: ['color'], value_types: ['string'] },
    });
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url === '/v1/plugin/metaEditors') {
          return { ok: true, json: async () => [colorDesc, strictStringColorDesc] };
        }
        return {
          ok: true,
          json: async () => ({ html: '<input type="text" class="custom-ed">', scripts: [], styles: [] }),
        };
      }),
    );

    const fm = document.createElement('schema-form-mode') as SchemaFormMode;
    fm.schema = {
      type: 'object',
      $defs: {
        Accent: {
          type: 'string',
          format: 'color',
          title: 'Referenced Accent',
          description: 'Description from $defs',
        },
      },
      properties: {
        color: {
          title: 'Color Variant',
          oneOf: [
            { title: 'Hex String', type: 'string' },
            {
              title: 'RGB Object',
              type: 'object',
              properties: { r: { type: 'number' }, g: { type: 'number' }, b: { type: 'number' } },
            },
          ],
        },
        palette: {
          type: 'array',
          items: { type: 'string', format: 'color' },
        },
        accent: {
          $ref: '#/$defs/Accent',
        },
      },
    };
    fm.value = { color: { r: 255, g: 0, b: 0 }, palette: [''], accent: '#112233' };
    fm.entityType = 'group';
    document.body.append(fm);
    await fm.updateComplete;
    await new Promise((r) => setTimeout(r, 30));
    await fm.updateComplete;

    // oneOf named "color" must NOT be hijacked by path-matched color-swatch.
    const colorField = fm.querySelector('[data-field-path="color"]');
    expect(colorField?.querySelector('plugin-meta-editor-host')).toBeNull();
    expect(fm.querySelector('select[aria-label*="Select variant"]')).not.toBeNull();

    // Empty string array item ("") MUST activate value_types: ['string'] custom editor.
    const paletteItem = fm.querySelector('[data-field-path="palette.0"] plugin-meta-editor-host');
    expect(paletteItem).not.toBeNull();

    // $ref property MUST inherit title and description from $defs.
    const accentWrap = fm.querySelector('[data-field-path="accent"]');
    expect(accentWrap?.textContent).toContain('Referenced Accent');
    expect(accentWrap?.textContent).toContain('Description from $defs');
  });

  it('strips dotted free-form keys cleanly and re-emits dynamic ui on reused hosts after schema change', async () => {
    const sdk = initMahMetaEditorsSDK();
    const metaChanges: boolean[] = [];
    let emitValue: ((v: unknown) => void) | null = null;
    sdk.register('plugin:demo:dotted', {
      mount(_root, ctx) {
        emitValue = ctx.setValue;
        return {
          update(nextCtx) {
            metaChanges.push(nextCtx.changed.meta);
          },
        };
      },
    });

    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        json: async () => ({
          html: '<input type="text">',
          scripts: [],
          styles: [],
          ui: { layout: 'card', hide_label: true, allow_raw_toggle: true },
        }),
      }),
    );

    const host = document.createElement('plugin-meta-editor-host') as PluginMetaEditorHost;
    host.editor = descriptor({
      type: 'plugin:demo:dotted',
      editorName: 'dotted',
      ui: { layout: 'card', hide_label: false, allow_raw_toggle: true },
    });
    host.mode = 'free';
    host.fieldPath = 'theme.color';
    host.value = '#111111';
    host.meta = { 'theme.color': '#111111', sibling: 'ok' };

    const uiEvents: boolean[] = [];
    host.addEventListener('editor-ui-change', (e: Event) => {
      uiEvents.push(Boolean((e as CustomEvent).detail.ui.hide_label));
    });

    const firstMount = new Promise<void>((r) => host.addEventListener('editor-mounted', () => r(), { once: true }));
    document.body.append(host);
    await firstMount;
    expect(uiEvents).toEqual([true]);

    // Self-echo updating dotted free-form key must NOT fire changed.meta=true.
    emitValue!('#222222');
    host.value = '#222222';
    host.meta = { 'theme.color': '#222222', sibling: 'ok' };
    await host.updateComplete;
    expect(metaChanges).toEqual([]);

    // Changing an actual sibling key MUST fire update() with changed.meta=true.
    host.meta = { 'theme.color': '#222222', sibling: 'updated' };
    await host.updateComplete;
    expect(metaChanges).toEqual([true]);

    // Reusing host on a new categoryId re-emits dynamic ui override differing from descriptor baseline.
    const secondMount = new Promise<void>((r) => host.addEventListener('editor-mounted', () => r(), { once: true }));
    host.categoryId = 42;
    await secondMount;
    expect(uiEvents).toEqual([true, true]);
  });

  it('activates value_types-restricted editors on unset schema fields via schema type fallback', async () => {
    const numOnlyDesc = descriptor({
      type: 'plugin:demo:score',
      editorName: 'score',
      label: 'Score Slider',
      match: { paths: ['score'], value_types: ['number'] },
    });
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async (input: RequestInfo | URL) => {
        if (String(input) === '/v1/plugin/metaEditors') {
          return { ok: true, json: async () => [numOnlyDesc] };
        }
        return {
          ok: true,
          json: async () => ({ html: '<input type="range">', scripts: [], styles: [] }),
        };
      }),
    );

    const fm = document.createElement('schema-form-mode') as SchemaFormMode;
    fm.schema = {
      type: 'object',
      properties: {
        score: { type: 'number', title: 'Score' },
      },
    };
    fm.value = {};
    fm.entityType = 'group';
    document.body.append(fm);
    await fm.updateComplete;
    await new Promise((r) => setTimeout(r, 25));
    await fm.updateComplete;

    expect(fm.querySelector('[data-field-path="score"] plugin-meta-editor-host')).not.toBeNull();
  });

  it('clears registered ui defaults (hide_label, accent_color, min_height) when dynamic render ui omits or zeroes them', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        json: async () => ({
          html: '<input type="text">',
          scripts: [],
          styles: [],
          // Server-merged UI clearing hide_label, accent_color, and min_height
          ui: { layout: 'card', allow_raw_toggle: true },
        }),
      }),
    );

    const host = document.createElement('plugin-meta-editor-host') as PluginMetaEditorHost;
    host.editor = descriptor({
      type: 'plugin:demo:clearable',
      editorName: 'clearable',
      ui: {
        layout: 'card',
        hide_label: true,
        hide_description: true,
        allow_raw_toggle: true,
        accent_color: '#0f766e',
        min_height: '120px',
      },
    });
    host.fieldPath = 'note';

    const emitted: any[] = [];
    host.addEventListener('editor-ui-change', (e: Event) => {
      emitted.push((e as CustomEvent).detail.ui);
    });

    const mounted = new Promise<void>((r) => host.addEventListener('editor-mounted', () => r(), { once: true }));
    document.body.append(host);
    await mounted;

    expect(emitted).toHaveLength(1);
    expect(emitted[0]).toEqual({
      layout: 'card',
      hide_label: false,
      hide_description: false,
      allow_raw_toggle: true,
      accent_color: '',
      min_height: '',
    });
  });
});
