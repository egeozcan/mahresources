import { compilePattern, hasOwn, type JSONSchema } from './schema-core';

export type MetaEditorLayout = 'inline' | 'full' | 'card' | 'seamless';

export interface PluginMetaEditorMatch {
  paths?: string[];
  path_regex?: string;
  entity_types?: string[];
  category_ids?: number[];
  schema_types?: string[];
  schema_formats?: string[];
  object_keys?: string[];
  value_types?: string[];
}

export interface PluginMetaEditorUI {
  layout: MetaEditorLayout;
  hide_label?: boolean;
  hide_description?: boolean;
  allow_raw_toggle: boolean;
  accent_color?: string;
  min_height?: string;
}

export interface PluginMetaEditorDescriptor {
  type: string;
  pluginName: string;
  editorName: string;
  label: string;
  description?: string;
  priority: number;
  match: PluginMetaEditorMatch;
  ui: PluginMetaEditorUI;
}

export interface MetaEditorMatchContext {
  path: string;
  rawSchema?: JSONSchema | null;
  schema?: JSONSchema | null;
  value?: unknown;
  rawEmpty?: boolean;
  entityType?: string;
  categoryId?: number;
  mode?: 'schema' | 'free' | 'preview';
}

export const EDITOR_OPT_OUT: readonly string[] = ['raw', 'none', 'default'];

const FAILURE_COOLDOWN_MS = 5000;
let cachedPromise: Promise<PluginMetaEditorDescriptor[]> | null = null;
let failedAt = 0;

export function loadMetaEditors(forceRefresh = false): Promise<PluginMetaEditorDescriptor[]> {
  if (typeof fetch !== 'function') {
    return Promise.resolve([]);
  }
  if (!forceRefresh) {
    if (cachedPromise) return cachedPromise;
    if (failedAt > 0 && Date.now() - failedAt < FAILURE_COOLDOWN_MS) {
      return Promise.resolve([]);
    }
  }
  failedAt = 0;
  const req = fetch('/v1/plugin/metaEditors', {
    headers: { Accept: 'application/json' },
  })
    .then(async (resp) => {
      if (!resp.ok) {
        throw new Error(`HTTP ${resp.status}`);
      }
      const data = await resp.json();
      if (!Array.isArray(data)) return [];
      return data.filter(
        (item): item is PluginMetaEditorDescriptor =>
          item != null &&
          typeof item === 'object' &&
          typeof item.type === 'string' &&
          typeof item.pluginName === 'string' &&
          typeof item.editorName === 'string',
      );
    })
    .catch(() => {
      failedAt = Date.now();
      cachedPromise = null;
      return [] as PluginMetaEditorDescriptor[];
    });

  cachedPromise = req;
  return req;
}

export function resetMetaEditorsCacheForTests(): void {
  cachedPromise = null;
  failedAt = 0;
}

export function xEditorOf(schema: unknown): string {
  if (!schema || typeof schema !== 'object' || Array.isArray(schema)) return '';
  const val = (schema as Record<string, unknown>)['x-editor'];
  return typeof val === 'string' ? val.trim() : '';
}

/**
 * Matches a single dot-delimited segment against a pattern segment supporting
 * `*` wildcards in linear time (two-pointer algorithm, no backtracking).
 */
function matchSegment(pattern: string, segment: string): boolean {
  let p = 0;
  let s = 0;
  let star = -1;
  let matchIdx = 0;

  while (s < segment.length) {
    if (p < pattern.length && pattern[p] === segment[s]) {
      p++;
      s++;
    } else if (p < pattern.length && pattern[p] === '*') {
      star = p++;
      matchIdx = s;
    } else if (star !== -1) {
      p = star + 1;
      s = ++matchIdx;
    } else {
      return false;
    }
  }

  while (p < pattern.length && pattern[p] === '*') {
    p++;
  }
  return p === pattern.length;
}

/**
 * Linear-time dot-path glob matcher:
 * - Exact segment match (`rating`)
 * - Single-segment wildcard (`*`, `*_color`, `color_*`)
 * - Multi-segment wildcard (`**`, matches zero or more dot segments)
 */
export function matchGlobPath(pattern: string, path: string): boolean {
  if (!pattern || !path) return false;
  const pSegs = pattern.split('.');
  const sSegs = path.split('.');

  let dp = new Array<boolean>(sSegs.length + 1).fill(false);
  dp[0] = true;

  for (let i = 0; i < pSegs.length; i++) {
    const pSeg = pSegs[i];
    const next = new Array<boolean>(sSegs.length + 1).fill(false);
    if (pSeg === '**') {
      let seen = false;
      for (let j = 0; j <= sSegs.length; j++) {
        if (dp[j]) seen = true;
        next[j] = seen;
      }
    } else {
      for (let j = 0; j < sSegs.length; j++) {
        if (dp[j] && matchSegment(pSeg, sSegs[j])) {
          next[j + 1] = true;
        }
      }
    }
    dp = next;
  }

  return dp[sSegs.length];
}

function hasAnyMatchRule(match: PluginMetaEditorMatch | undefined): boolean {
  if (!match) return false;
  return Boolean(
    (match.paths && match.paths.length > 0) ||
    (match.path_regex && match.path_regex.length > 0) ||
    (match.entity_types && match.entity_types.length > 0) ||
    (match.category_ids && match.category_ids.length > 0) ||
    (match.schema_types && match.schema_types.length > 0) ||
    (match.schema_formats && match.schema_formats.length > 0) ||
    (match.object_keys && match.object_keys.length > 0) ||
    (match.value_types && match.value_types.length > 0),
  );
}

function schemaTypesOf(schema: JSONSchema | null | undefined): string[] {
  if (!schema || typeof schema !== 'object') return [];
  if (typeof schema.type === 'string') return [schema.type];
  if (Array.isArray(schema.type)) {
    return schema.type.filter((t): t is string => typeof t === 'string');
  }
  if (schema.properties && typeof schema.properties === 'object') return ['object'];
  if (schema.items) return ['array'];
  return [];
}

function matchesRuntimeValueType(
  allowed: string[],
  value: unknown,
  rawEmpty: boolean,
  schema: JSONSchema | null | undefined,
  mode: 'schema' | 'free' | 'preview' | undefined,
): boolean {
  if (rawEmpty || value === null) {
    return allowed.includes('null');
  }
  if (value === undefined) {
    if (mode === 'free') {
      return allowed.includes('null');
    }
    // In schema/preview mode, an unset field still activates if its schema type
    // (or null) is accepted by value_types.
    const st = schemaTypesOf(schema);
    if (st.length > 0) {
      return st.some((t) => allowed.includes(t) || (t === 'integer' && allowed.includes('number')));
    }
    return allowed.includes('null');
  }
  if (Array.isArray(value)) return allowed.includes('array');
  const t = typeof value;
  if (t === 'object') return allowed.includes('object');
  if (t === 'boolean') return allowed.includes('boolean');
  if (t === 'string') return allowed.includes('string');
  if (t === 'number') {
    if (Number.isInteger(value)) {
      return allowed.includes('integer') || allowed.includes('number');
    }
    return allowed.includes('number');
  }
  return false;
}

export function matchesMetaEditor(
  desc: PluginMetaEditorDescriptor,
  ctx: MetaEditorMatchContext,
): boolean {
  const m = desc.match;
  if (!hasAnyMatchRule(m)) return false;

  if (m.paths && m.paths.length > 0) {
    if (!ctx.path || !m.paths.some((p) => matchGlobPath(p, ctx.path))) {
      return false;
    }
  }

  if (m.path_regex) {
    const re = compilePattern(m.path_regex);
    if (!re || !ctx.path || !re.test(ctx.path)) {
      return false;
    }
  }

  if (m.entity_types && m.entity_types.length > 0) {
    if (!ctx.entityType || !m.entity_types.includes(ctx.entityType)) {
      return false;
    }
  }

  if (m.category_ids && m.category_ids.length > 0) {
    const cid = Number(ctx.categoryId) || 0;
    if (cid <= 0 || !m.category_ids.includes(cid)) {
      return false;
    }
  }

  if (m.schema_types && m.schema_types.length > 0) {
    const st = schemaTypesOf(ctx.schema);
    if (st.length === 0) return false;
    const nonNull = st.filter((t) => t !== 'null');
    const candidates = nonNull.length > 0 ? nonNull : st;
    if (!candidates.some((t) => m.schema_types!.includes(t))) {
      return false;
    }
  }

  if (m.schema_formats && m.schema_formats.length > 0) {
    const fmt = typeof ctx.schema?.format === 'string' ? ctx.schema.format : '';
    if (!fmt || !m.schema_formats.includes(fmt)) {
      return false;
    }
  }

  if (m.object_keys && m.object_keys.length > 0) {
    const schemaProps =
      ctx.schema?.properties && typeof ctx.schema.properties === 'object' && !Array.isArray(ctx.schema.properties)
        ? ctx.schema.properties
        : null;
    const valObj =
      ctx.value != null && typeof ctx.value === 'object' && !Array.isArray(ctx.value)
        ? (ctx.value as Record<string, unknown>)
        : null;

    const schemaHasAll = schemaProps !== null && m.object_keys.every((k) => hasOwn(schemaProps, k));
    const valueHasAll = valObj !== null && m.object_keys.every((k) => hasOwn(valObj, k));
    if (!schemaHasAll && !valueHasAll) {
      return false;
    }
  }

  if (m.value_types && m.value_types.length > 0) {
    if (!matchesRuntimeValueType(m.value_types, ctx.value, !!ctx.rawEmpty, ctx.schema, ctx.mode)) {
      return false;
    }
  }

  return true;
}

function specificityScore(match: PluginMetaEditorMatch, path: string): number {
  let score = 0;
  if (match.paths && match.paths.length > 0) {
    score += 2;
    if (path && match.paths.includes(path)) {
      score += 2; // exact path beats wildcard
    }
  }
  if (match.path_regex) score += 2;
  if (match.entity_types && match.entity_types.length > 0) score += 1;
  if (match.category_ids && match.category_ids.length > 0) score += 2;
  if (match.schema_types && match.schema_types.length > 0) score += 1;
  if (match.schema_formats && match.schema_formats.length > 0) score += 2;
  if (match.object_keys && match.object_keys.length > 0) score += 2 + match.object_keys.length;
  if (match.value_types && match.value_types.length > 0) score += 1;
  return score;
}

export function resolveMetaEditor(
  editors: readonly PluginMetaEditorDescriptor[],
  ctx: MetaEditorMatchContext,
): PluginMetaEditorDescriptor | null {
  const xEditor = xEditorOf(ctx.rawSchema) || xEditorOf(ctx.schema);
  if (xEditor) {
    if (EDITOR_OPT_OUT.includes(xEditor)) {
      return null;
    }
    if (xEditor.startsWith('plugin:')) {
      return editors.find((e) => e.type === xEditor) ?? null;
    }
  }

  if (editors.length === 0) return null;

  const matched = editors.filter((ed) => matchesMetaEditor(ed, ctx));
  if (matched.length === 0) return null;

  matched.sort((a, b) => {
    if (b.priority !== a.priority) return b.priority - a.priority;
    const specDiff = specificityScore(b.match, ctx.path) - specificityScore(a.match, ctx.path);
    if (specDiff !== 0) return specDiff;
    return a.type < b.type ? -1 : a.type > b.type ? 1 : 0;
  });

  return matched[0];
}
