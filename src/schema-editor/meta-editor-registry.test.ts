// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  loadMetaEditors,
  matchGlobPath,
  matchesMetaEditor,
  resetMetaEditorsCacheForTests,
  resolveMetaEditor,
  xEditorOf,
  type PluginMetaEditorDescriptor,
} from './meta-editor-registry';

function makeDescriptor(overrides: Partial<PluginMetaEditorDescriptor> = {}): PluginMetaEditorDescriptor {
  return {
    type: 'plugin:demo:ed',
    pluginName: 'demo',
    editorName: 'ed',
    label: 'Demo Editor',
    priority: 0,
    match: {},
    ui: { layout: 'inline', allow_raw_toggle: true },
    ...overrides,
  };
}

afterEach(() => {
  resetMetaEditorsCacheForTests();
  vi.restoreAllMocks();
});

describe('matchGlobPath', () => {
  it('supports exact paths, single-segment wildcards, intra-segment globs, and multi-segment **', () => {
    expect(matchGlobPath('rating', 'rating')).toBe(true);
    expect(matchGlobPath('rating', 'review.rating')).toBe(false);
    expect(matchGlobPath('*.rating', 'review.rating')).toBe(true);
    expect(matchGlobPath('*.rating', 'a.b.rating')).toBe(false);
    expect(matchGlobPath('**.rating', 'rating')).toBe(true);
    expect(matchGlobPath('**.rating', 'a.b.c.rating')).toBe(true);
    expect(matchGlobPath('*_color', 'accent_color')).toBe(true);
    expect(matchGlobPath('*_color', 'theme.accent_color')).toBe(false);
    expect(matchGlobPath('**.*_color', 'theme.accent_color')).toBe(true);
    expect(matchGlobPath('color_*', 'color_primary')).toBe(true);
    expect(matchGlobPath('', 'rating')).toBe(false);
    expect(matchGlobPath('rating', '')).toBe(false);
  });
});

describe('matchesMetaEditor & resolveMetaEditor', () => {
  it('does not auto-match an editor with an empty match table, but allows explicit x-editor', () => {
    const explicitOnly = makeDescriptor({ type: 'plugin:demo:manual', match: {} });
    expect(matchesMetaEditor(explicitOnly, { path: 'anything' })).toBe(false);
    expect(resolveMetaEditor([explicitOnly], { path: 'anything' })).toBeNull();
    expect(
      resolveMetaEditor([explicitOnly], {
        path: 'anything',
        schema: { type: 'string', 'x-editor': 'plugin:demo:manual' },
      }),
    ).toBe(explicitOnly);
  });

  it('respects x-editor opt-out values raw, none, and default', () => {
    const auto = makeDescriptor({ match: { paths: ['color'] } });
    for (const optOut of ['raw', 'none', 'default']) {
      expect(
        resolveMetaEditor([auto], {
          path: 'color',
          rawSchema: { type: 'string', 'x-editor': optOut },
          schema: { type: 'string' },
        }),
      ).toBeNull();
    }
    expect(xEditorOf({ 'x-editor': 123 })).toBe('');
  });

  it('evaluates AND across match criteria including object_keys, regex, entity_types, category_ids, and value_types', () => {
    const geo = makeDescriptor({
      type: 'plugin:meta-editors:geo-coords',
      match: { object_keys: ['lat', 'lng'] },
    });
    expect(
      matchesMetaEditor(geo, {
        path: 'location',
        schema: { type: 'object', properties: { lat: { type: 'number' }, lng: { type: 'number' } } },
      }),
    ).toBe(true);
    expect(
      matchesMetaEditor(geo, {
        path: 'where',
        schema: null,
        value: { lat: 48.8, lng: 2.3 },
        mode: 'free',
      }),
    ).toBe(true);
    expect(
      matchesMetaEditor(geo, {
        path: 'where',
        schema: null,
        value: { lat: 48.8 },
        mode: 'free',
      }),
    ).toBe(false);

    const scoped = makeDescriptor({
      match: {
        path_regex: '(?i)(?:^|\\.)hex$',
        entity_types: ['resource'],
        category_ids: [7],
        schema_formats: ['color'],
      },
    });
    expect(
      matchesMetaEditor(scoped, {
        path: 'theme.HEX',
        entityType: 'resource',
        categoryId: 7,
        schema: { type: 'string', format: 'color' },
      }),
    ).toBe(true);
    expect(
      matchesMetaEditor(scoped, {
        path: 'theme.HEX',
        entityType: 'note',
        categoryId: 7,
        schema: { type: 'string', format: 'color' },
      }),
    ).toBe(false);
  });

  it('treats empty free-form rows as null for value_types matching so new rows activate immediately', () => {
    const star = makeDescriptor({
      type: 'plugin:meta-editors:star-rating',
      match: { paths: ['rating'], value_types: ['number', 'integer', 'null'] },
    });
    expect(
      matchesMetaEditor(star, {
        path: 'rating',
        schema: null,
        value: '',
        rawEmpty: true,
        mode: 'free',
      }),
    ).toBe(true);
    expect(
      matchesMetaEditor(star, {
        path: 'rating',
        schema: null,
        value: 'text-value',
        rawEmpty: false,
        mode: 'free',
      }),
    ).toBe(false);
  });

  it('ranks multiple matches deterministically by priority, then specificity, then type name', () => {
    const low = makeDescriptor({ type: 'plugin:a:low', priority: 5, match: { paths: ['rating'] } });
    const high = makeDescriptor({ type: 'plugin:b:high', priority: 10, match: { paths: ['*'] } });
    expect(resolveMetaEditor([low, high], { path: 'rating' })?.type).toBe('plugin:b:high');

    const wildcard = makeDescriptor({ type: 'plugin:a:wild', priority: 10, match: { paths: ['*'] } });
    const exact = makeDescriptor({ type: 'plugin:z:exact', priority: 10, match: { paths: ['rating'] } });
    expect(resolveMetaEditor([wildcard, exact], { path: 'rating' })?.type).toBe('plugin:z:exact');

    const tieB = makeDescriptor({ type: 'plugin:b:ed', priority: 10, match: { paths: ['rating'] } });
    const tieA = makeDescriptor({ type: 'plugin:a:ed', priority: 10, match: { paths: ['rating'] } });
    expect(resolveMetaEditor([tieB, tieA], { path: 'rating' })?.type).toBe('plugin:a:ed');
  });

  it('memoizes loadMetaEditors and applies failure cooldown', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => [makeDescriptor()],
    });
    vi.stubGlobal('fetch', fetchMock);

    const first = await loadMetaEditors();
    const second = await loadMetaEditors();
    expect(first).toHaveLength(1);
    expect(second).toHaveLength(1);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    resetMetaEditorsCacheForTests();
    const failMock = vi.fn().mockRejectedValue(new Error('offline'));
    vi.stubGlobal('fetch', failMock);

    expect(await loadMetaEditors()).toEqual([]);
    expect(await loadMetaEditors()).toEqual([]); // cooled down, no repeat fetch
    expect(failMock).toHaveBeenCalledTimes(1);
  });
});
