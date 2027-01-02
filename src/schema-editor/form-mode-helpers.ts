import type { JSONSchema } from './schema-core';
import { resolveRef, ownValue, mergeSchemas, unescapeJsonPointer, isLabeledEnum, withinDepth, onRefPath, followingSteps, expansionStep, mergeAllOf } from './schema-core';

/**
 * Determines whether a JSON Schema represents a "leaf" field -- one that
 * renders as a single form control (input, select, textarea, checkbox).
 *
 * Container types (object, array) and composition keywords (oneOf, anyOf,
 * if/then/else) render nested sub-forms, so the first descendant form
 * control found inside them is NOT the control for the container itself.
 * Applying `id`, `required`, `aria-required`, and `aria-describedby` to
 * that random child input is incorrect.
 *
 * However, `$ref` and `allOf` may resolve to a simple primitive type, in
 * which case the schema IS a leaf. This function resolves those before
 * checking.
 */
export function isLeafSchema(schema: JSONSchema, rootSchema?: JSONSchema): boolean {
  // A $ref cycle is not a single control.
  return withinDepth(false, () => isLeafSchemaUnguarded(schema, rootSchema));
}

function isLeafSchemaUnguarded(schema: JSONSchema, rootSchema?: JSONSchema): boolean {
  // $ref: resolve and check the resolved schema
  if (schema.$ref) {
    if (!rootSchema) return false; // cannot resolve without root
    if (onRefPath(schema)) return false; // a cycle
    const resolved = resolveRef(schema.$ref, rootSchema);
    if (!resolved) return false;
    const siblings: JSONSchema = { ...schema };
    delete siblings.$ref;
    const merged = mergeSchemas(resolved, siblings);
    return followingSteps([expansionStep(schema)], () => isLeafSchema(merged, rootSchema));
  }

  // Labeled enum (oneOf with const+title) renders as a simple dropdown — it's a leaf
  if (isLabeledEnum(schema)) return true;

  // oneOf / anyOf render variant selectors with nested sub-forms — never a leaf
  if (schema.oneOf && Array.isArray(schema.oneOf)) return false;
  if (schema.anyOf && Array.isArray(schema.anyOf)) return false;

  // allOf: merge all entries and check the merged result
  if (schema.allOf && Array.isArray(schema.allOf)) {
    const { merged, followed } = mergeAllOf(schema, rootSchema);
    return followingSteps(followed, () => isLeafSchema(merged, rootSchema));
  }

  // Conditional schemas render nested sub-forms
  if (schema.if) return false;

  // Check type
  let type = schema.type;

  // Handle type arrays like ["string", "null"]
  if (Array.isArray(type)) {
    // If any non-null type is a container, it's not a leaf
    const nonNullTypes = type.filter((t: string) => t !== 'null');
    if (nonNullTypes.some((t: string) => t === 'object' || t === 'array')) return false;
    // All non-null types are primitive — it's a leaf
    return true;
  }

  // Scalar type check
  if (type === 'object' || type === 'array') return false;

  // Everything else: string, number, integer, boolean, null, enum, const
  return true;
}

// ─── Recursive stale-key stripping ──────────────────────────────────────────

/**
 * Recursively strips keys from `data` that are not declared in the schema's
 * properties when `additionalProperties` is false.  Handles `$ref` and
 * `allOf` composition so that nested schemas with strict additional-properties
 * rules also get cleaned.
 */
export function stripStaleKeys(data: any, schema: JSONSchema, rootSchema?: JSONSchema): void {
  if (!data || typeof data !== 'object' || Array.isArray(data)) return;

  // Resolve $ref if present
  let resolved = schema;
  if (schema.$ref && rootSchema) {
    const r = resolveRef(schema.$ref, rootSchema);
    if (r) {
      const siblings: JSONSchema = { ...schema };
      delete siblings.$ref;
      resolved = mergeSchemas(r, siblings);
    }
  }

  // Merge composition keywords if present
  for (const keyword of ['allOf', 'oneOf', 'anyOf'] as const) {
    if (resolved[keyword] && Array.isArray(resolved[keyword])) {
      let merged: JSONSchema = { ...resolved };
      delete merged[keyword];
      const owned = new WeakSet<object>([merged]);
      for (const sub of resolved[keyword]) {
        let s: JSONSchema;
        if (sub.$ref && rootSchema) {
          const refResult = resolveRef(sub.$ref, rootSchema);
          const siblings = { ...sub };
          delete siblings.$ref;
          s = refResult ? mergeSchemas(refResult, siblings) : siblings;
        } else {
          s = sub;
        }
        merged = mergeSchemas(merged, s, 'intersect', owned);
      }
      resolved = merged;
      break; // Only process the first composition keyword found
    }
  }

  // Strip keys not in declared properties when additionalProperties is false
  if (resolved.additionalProperties === false) {
    const allowed = new Set(Object.keys(resolved.properties || {}));
    for (const key of Object.keys(data)) {
      if (!allowed.has(key)) delete data[key];
    }
  }

  // Recurse into declared properties
  if (resolved.properties) {
    for (const [key, propSchema] of Object.entries(resolved.properties)) {
      if (data[key] && typeof data[key] === 'object' && !Array.isArray(data[key])) {
        stripStaleKeys(data[key], propSchema as JSONSchema, rootSchema || schema);
      }
    }
  }
}

// ─── Form layout (x-form, readOnly) ─────────────────────────────────────────

/** One property on the form. `half` shares its line with another half. */
export interface FormRow { key: string; half: boolean; readOnly: boolean }

export interface FormPlan {
  /** The properties that are in no group, in schema order. */
  rows: FormRow[];
  /** The groups that have something to draw, in the order the schema declares them. */
  groups: Array<{ key: string; title: string; open: boolean; rows: FormRow[]; filled: number }>;
  /** Undeclared keys and Add Field go into a closed part. */
  foldExtra: boolean;
}

/** Whether a stored value says nothing: absent, '', or an empty list or object. */
export function isEmptyValue(value: unknown): boolean {
  if (value === undefined || value === null || value === '') return true;
  return typeof value === 'object' && Object.keys(value).length === 0;
}

/**
 * Where each property of an object schema goes on the form, from the schema's
 * "x-form" and its properties' "x-form" and "readOnly" (their own, or that of
 * the definition a $ref names). Annotations that are not understood count as
 * absent. A required property is always drawn with its input, whatever they
 * say: a form that hides what it needs could not be saved.
 */
export function planObjectForm(schema: JSONSchema, data: any, rootSchema: JSONSchema): FormPlan {
  const layout = ownValue(schema, 'x-form');
  const required = new Set<string>(Array.isArray(schema.required) ? schema.required : []);
  const declared = ownValue(layout, 'groups');
  const plan: FormPlan = { rows: [], groups: [], foldExtra: ownValue(layout, 'extra') === 'more' };
  const groups = new Map<string, FormPlan['groups'][number]>();
  for (const g of Array.isArray(declared) ? declared : []) {
    const key = ownValue(g, 'key');
    const title = ownValue(g, 'title');
    if (typeof key !== 'string' || typeof title !== 'string' || !key || !title || groups.has(key)) continue;
    groups.set(key, { key, title, open: ownValue(g, 'open') === true, rows: [], filled: 0 });
  }
  for (const [key, prop] of Object.entries<any>(schema.properties ?? {})) {
    const target = typeof prop?.$ref === 'string' ? resolveRef(prop.$ref, rootSchema) : null;
    const own = (name: string) => ownValue(prop, name) ?? ownValue(target, name);
    const place = own('x-form');
    const empty = isEmptyValue(ownValue(data, key));
    const readOnly = own('readOnly') === true && !required.has(key);
    if (!required.has(key) && (ownValue(place, 'hidden') === true || (readOnly && empty))) continue;
    const row = { key, half: ownValue(place, 'width') === 'half', readOnly };
    const group = groups.get(ownValue(place, 'group'));
    if (!group) { plan.rows.push(row); continue; }
    group.rows.push(row);
    if (!empty) group.filled++;
  }
  plan.groups = [...groups.values()].filter(g => g.rows.length > 0);
  return plan;
}
