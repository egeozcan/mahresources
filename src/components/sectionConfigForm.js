// sectionConfigDefaults returns a fresh copy of the carrier's default config
// ('group', 'note', anything else is a resource).
export function sectionConfigDefaults(type) {
    const groupDefaults = {
        ownEntities: { state: 'default', ownNotes: true, ownGroups: true, ownResources: true },
        relatedEntities: { state: 'default', relatedGroups: true, relatedResources: true, relatedNotes: true },
        relations: { state: 'default', forwardRelations: true, reverseRelations: true },
        tags: true, timestamps: true, metaJson: true, merge: true, clone: true, treeLink: true,
        owner: true, breadcrumb: true, description: true, metaSchemaDisplay: true,
    };
    const resourceDefaults = {
        technicalDetails: { state: 'default' },
        metadataGrid: true, timestamps: true, notes: true, groups: true, series: true,
        similarResources: true, versions: true, tags: true, metaJson: true,
        previewImage: true, imageOperations: true, categoryLink: true,
        fileSize: true, owner: true, breadcrumb: true, description: true, metaSchemaDisplay: true,
    };
    const noteDefaults = {
        content: true, groups: true, resources: true, timestamps: true,
        tags: true, metaJson: true, metaSchemaDisplay: true,
        owner: true, noteTypeLink: true, share: true,
    };
    return JSON.parse(JSON.stringify(type === 'group' ? groupDefaults : type === 'note' ? noteDefaults : resourceDefaults));
}

// buildInitialConfig is the layout the form shows for the stored JSON: the
// carrier defaults with the stored value canonicalized and merged over them.
//
// `resolved` (optional) is the layout the server resolved from the same stored
// JSON (models.Resolve*SectionConfig marshalled). When present it is the
// authority for every built-in switch and every built-in section field, because
// JSON.parse collapses duplicate members before their order can be honored and
// Go applies them in order. The raw JSON still supplies the extension data:
// top-level keys that fold to no built-in name, and unknown keys inside a
// built-in section.
function buildInitialConfig(initialJson, defaults, resolved) {
    let parsed = {};
    try { parsed = initialJson ? JSON.parse(initialJson) : {}; } catch { parsed = {}; }
    if (!isPlainObject(parsed)) parsed = {};
    const config = JSON.parse(JSON.stringify(defaults));
    mergeSectionConfig(config, parsed, defaults);
    if (isPlainObject(resolved)) {
        for (const name of Object.keys(defaults)) {
            if (!Object.hasOwn(resolved, name)) continue;
            const r = resolved[name];
            if (isPlainObject(defaults[name])) {
                if (!isPlainObject(r)) continue;
                const base = isPlainObject(config[name]) ? config[name] : {};
                config[name] = { ...base, ...JSON.parse(JSON.stringify(r)) };
            } else if (typeof r === typeof defaults[name]) {
                config[name] = r;
            }
        }
    }
    return config;
}

export function sectionConfigForm(initialJson, type, resolved) {
    const defaults = sectionConfigDefaults(type);
    const config = buildInitialConfig(initialJson, defaults, resolved);
    return {
        config,
        type,
        // dirty: the author changed the layout (a control, a template bundle or a
        // revision). Until then the form submits nothing for SectionConfig, so a
        // save of an unrelated field keeps the stored column byte for byte: the
        // form's merged view (defaults filled in, a bad section repaired) is for
        // display and never written back by accident.
        dirty: false,
        // serialized is the hidden input's value: '' (the server keeps the stored
        // config) only while the layout is untouched. Once it is edited, a config
        // that cannot be stringified (JSON.stringify throws RangeError on a
        // pathologically nested legacy or bundle value) yields UNSERIALIZABLE, which
        // the server refuses as invalid JSON, so a failed layout edit can never be
        // saved as "keep the stored layout". serializeError and blockSubmit stop the
        // submit on the client first. Both are pure reads of this.config.
        serialized() {
            return this.unsendable() === '' ? (this.dirty ? stringifyConfig(this.config) : '') : UNSERIALIZABLE;
        },
        // unsendable is the reason an EDITED layout cannot be saved, '' when it
        // can (and always '' while untouched, so a form nobody edited stays quiet).
        unsendable() {
            if (!this.dirty) return '';
            if (stringifyConfig(this.config) === '') {
                return 'The section layout is too deeply nested to be saved. Remove the nested extension values or reset the layout, then save again.';
            }
            if (exceedsDepth(this.config, MAX_CONFIG_DEPTH)) {
                return 'The section layout contains data nested too deeply to be saved (more than ' + MAX_CONFIG_DEPTH + ' levels). Remove the nested extension values, then save again.';
            }
            return '';
        },
        // serializeError is the visible message, '' when there is nothing wrong.
        serializeError() {
            return this.unsendable();
        },
        // discardLayoutChanges restores the layout to what the form loaded with
        // (rebuilt from the stored JSON, so it works even when the edited config
        // cannot be cloned or stringified) and goes clean again: the hidden input
        // submits nothing and the stored column is kept. Touches no other field.
        discardLayoutChanges() {
            this.config = buildInitialConfig(initialJson, defaults, resolved);
            this.dirty = false;
        },
        // blockSubmit cancels the submit of the form that holds this fieldset
        // while the edited layout cannot be serialized.
        blockSubmit(event, el) {
            if (this.serializeError() === '') return;
            if (event && event.target && el && event.target.contains && event.target.contains(el)) {
                event.preventDefault();
                event.stopPropagation();
            }
        },
    };
}

// MAX_CONFIG_DEPTH is the deepest nesting of objects and arrays the server
// accepts, counting the top-level object as 1 (application_context/section_config.go).
export const MAX_CONFIG_DEPTH = 64;

// exceedsDepth reports whether value nests objects and arrays deeper than max,
// counting value itself as 1. Iterative, and it stops at the first excess. Only
// call it on a value that already stringified (so it has no cycles).
export function exceedsDepth(value, max) {
    const stack = [[value, 1]];
    while (stack.length) {
        const [cur, depth] = stack.pop();
        if (typeof cur !== 'object' || cur === null) continue;
        if (depth > max) return true;
        for (const child of Array.isArray(cur) ? cur : Object.values(cur)) {
            if (typeof child === 'object' && child !== null) stack.push([child, depth + 1]);
        }
    }
    return false;
}

// UNSERIALIZABLE is submitted for an edited layout that cannot be stringified.
// It is not JSON, so the server's ValidateSectionConfig refuses it.
export const UNSERIALIZABLE = '!unserializable';

// stringifyConfig is JSON.stringify that answers '' instead of throwing.
export function stringifyConfig(config) {
    try { return JSON.stringify(config) ?? ''; } catch { return ''; }
}

// currentSectionConfigJson is the form's effective layout as JSON, whether or
// not it was edited: what a draft preview, a template bundle or the generator
// should see. '' when the page has no section-config form.
export function currentSectionConfigJson() {
    const el = document.querySelector('[x-data^="sectionConfigForm"]');
    const data = el && window.Alpine ? window.Alpine.$data(el) : null;
    return data && data.config ? stringifyConfig(data.config) : '';
}

function isPlainObject(v) {
    return typeof v === 'object' && v !== null && !Array.isArray(v);
}

// JSON.parse makes "__proto__" an ordinary own key, and assigning it back onto
// an object reaches Object.prototype (issue #154). The server rejects it on
// save; a value stored before that must still not pollute the page. Keys such
// as "constructor" and "prototype" become own data properties under [[Set]] on
// these plain objects, and the server accepts them, so they are preserved.
const unsafeKey = '__proto__';

// stripUnsafeKeys removes every own "__proto__" key at every depth (objects and
// arrays) IN PLACE and returns the value. It walks with an explicit stack: the
// server accepts thousands of nested arrays, and recursion would throw a
// RangeError before the form initialized. Only call it on a value we own, such
// as a freshly JSON.parsed one.
export function stripUnsafeKeys(value) {
    const stack = [value];
    while (stack.length) {
        const cur = stack.pop();
        if (Array.isArray(cur)) {
            for (const item of cur) if (typeof item === 'object' && item !== null) stack.push(item);
        } else if (isPlainObject(cur)) {
            if (Object.hasOwn(cur, unsafeKey)) delete cur[unsafeKey];
            for (const k of Object.keys(cur)) {
                const v = cur[k];
                if (typeof v === 'object' && v !== null) stack.push(v);
            }
        }
    }
    return value;
}

// foldKey is the case folding encoding/json uses to match an object key to a
// struct field, restricted to what can match the ASCII field names: ASCII case,
// the long s (U+017F, folds with s) and the Kelvin sign (U+212A, folds with k).
// Every other character, a dotless i included, stays itself, so such a key is
// an extension key exactly as in Go.
function foldKey(k) {
    let out = '';
    for (const c of k) {
        if (c === '\u017f') out += 's';
        else if (c === '\u212a') out += 'k';
        else if (c >= 'A' && c <= 'Z') out += c.toLowerCase();
        else out += c;
    }
    return out;
}

// canonicalKey returns the spelling in `known` (an object whose own keys are the
// recognized names) that Go's decoder would route `key` to: the exact name when
// present, else the first case-insensitive match. undefined for an extension key.
function canonicalKey(known, key) {
    if (Object.hasOwn(known, key)) return key;
    const f = foldKey(key);
    for (const name of Object.keys(known)) if (foldKey(name) === f) return name;
    return undefined;
}

// sameKind reports whether v has the type Go's raw struct field would accept:
// the kind of the default (boolean switch or string state).
function sameKind(def, v) {
    return typeof v === typeof def;
}

// canonicalizeSectionConfig turns supplied JSON (already sanitized) into what Go
// (models/section_config.go Resolve*SectionConfig) resolves it to, as a partial
// object: recognized names in their canonical spelling, extension keys untouched.
//
// Go unmarshals into pointer fields, so: keys match case-insensitively and are
// applied in order (a later duplicate wins; two spellings of one section merge
// their sub-keys, as decoding into an already-allocated pointer does); null
// resets a field to its default, and a null section to all-default.
//
// A value of the wrong type (a number for a switch, false for a section, a
// non-string state) makes Go's json.Unmarshal fail, and the resolver then falls
// back to the ENTIRE default layout. This form does not mirror that all-or-nothing
// fallback: it treats a wrong-typed value as null (that one key or section takes
// its default) and keeps every valid choice, which loses nothing the author
// meant and repairs the bad key the first time the layout is saved. An empty
// state string is the default state, as in Go's stateDefault.
function canonicalizeSectionConfig(parsed, defaults) {
    const out = {};
    for (const [k, v] of Object.entries(parsed)) {
        const name = defaults ? canonicalKey(defaults, k) : undefined;
        if (name === undefined) { out[k] = v; continue; }
        const def = defaults[name];
        if (isPlainObject(def)) {
            if (isPlainObject(v)) {
                if (!isPlainObject(out[name])) out[name] = {};
                for (const [sk, sv] of Object.entries(v)) {
                    const sname = canonicalKey(def, sk);
                    if (sname === undefined) { out[name][sk] = sv; continue; }
                    if (sv === null || !sameKind(def[sname], sv) || sv === '') delete out[name][sname];
                    else out[name][sname] = sv;
                }
            } else {
                out[name] = {};
            }
        } else if (v === null || !sameKind(def, v)) {
            out[name] = def;
        } else {
            out[name] = v;
        }
    }
    return out;
}

// mergeSectionConfig applies parsed JSON (owned by the caller, sanitized in
// place) to config in place, after canonicalizeSectionConfig has resolved it the
// way the server does. A key whose DEFAULT value in `defaults` is a plain object
// is a built-in section: a supplied section (null and a wrong type included, as
// {}) is REPLACED by the carrier's defaults for that section with the supplied
// keys over them, because the server resolves every omitted key of a supplied
// section to its default, not to what the target form currently shows. Every
// other key (booleans, extension keys) is replaced by the incoming value. Keys
// absent from parsed (sections included) keep their current value. Returns true
// when any value actually changed (structural comparison), so a caller can leave
// the form clean after a no-op fill. The form's own initialization starts from
// the defaults, so the same rule gives the same result there.
export function mergeSectionConfig(config, parsed, defaults) {
    if (!isPlainObject(parsed)) return false;
    stripUnsafeKeys(parsed);
    const canon = canonicalizeSectionConfig(parsed, defaults);
    let changed = false;
    for (const [k, v] of Object.entries(canon)) {
        let next = v;
        if (defaults && Object.hasOwn(defaults, k) && isPlainObject(defaults[k])) {
            next = JSON.parse(JSON.stringify(defaults[k]));
            for (const [sk, sv] of Object.entries(v)) next[sk] = sv;
        }
        if (!Object.hasOwn(config, k) || !sameValue(config[k], next)) changed = true;
        config[k] = next;
    }
    return changed;
}

// sameValue is a structural JSON equality that walks with an explicit stack, so
// deeply nested values cannot throw a RangeError.
function sameValue(a, b) {
    const stack = [[a, b]];
    while (stack.length) {
        const [x, y] = stack.pop();
        if (x === y) continue;
        if (typeof x !== 'object' || typeof y !== 'object' || x === null || y === null) return false;
        if (Array.isArray(x) !== Array.isArray(y)) return false;
        if (Array.isArray(x)) {
            if (x.length !== y.length) return false;
            for (let i = 0; i < x.length; i++) stack.push([x[i], y[i]]);
        } else {
            const kx = Object.keys(x);
            if (kx.length !== Object.keys(y).length) return false;
            for (const k of kx) {
                if (!Object.hasOwn(y, k)) return false;
                stack.push([x[k], y[k]]);
            }
        }
    }
    return true;
}

// findDuplicateBuiltinMember scans valid JSON text for object members that Go
// would apply in order but JSON.parse would collapse: two members of the top
// level object that fold to the same built-in name, or two members of one
// built-in section object that fold to the same built-in field. Returns a
// description of the first one ('' when none). Iterative and string-aware.
export function findDuplicateBuiltinMember(text, defaults) {
    const stack = [];
    const n = text.length;
    let i = 0;
    while (i < n) {
        const c = text[i];
        if (c === '"') {
            let j = i + 1;
            while (j < n && text[j] !== '"') j += text[j] === '\\' ? 2 : 1;
            const top = stack[stack.length - 1];
            if (top && top.obj && top.expectKey) {
                let key;
                try { key = JSON.parse(text.slice(i, j + 1)); } catch { key = text.slice(i + 1, j); }
                top.expectKey = false;
                top.key = key;
                const known = top.known;
                if (known) {
                    const name = canonicalKey(known, key);
                    if (name !== undefined) {
                        if (top.seen.has(name)) return top.label ? top.label + '.' + name : name;
                        top.seen.add(name);
                        top.name = name;
                    } else {
                        top.name = undefined;
                    }
                }
            }
            i = j + 1;
            continue;
        }
        if (c === '{' || c === '[') {
            const parent = stack[stack.length - 1];
            const frame = { obj: c === '{', expectKey: c === '{', seen: new Set() };
            if (c === '{') {
                if (stack.length === 0) {
                    frame.known = defaults;
                } else if (stack.length === 1 && parent.obj && parent.name !== undefined && isPlainObject(defaults[parent.name])) {
                    frame.known = defaults[parent.name];
                    frame.label = parent.name;
                }
            }
            stack.push(frame);
        } else if (c === '}' || c === ']') {
            stack.pop();
        } else if (c === ',') {
            const top = stack[stack.length - 1];
            if (top && top.obj) top.expectKey = true;
        }
        i++;
    }
    return '';
}
