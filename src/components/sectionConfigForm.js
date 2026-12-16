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

export function sectionConfigForm(initialJson, type) {
    const defaults = sectionConfigDefaults(type);
    let parsed = {};
    try { parsed = initialJson ? JSON.parse(initialJson) : {}; } catch { parsed = {}; }
    if (!isPlainObject(parsed)) parsed = {};
    // Deep merge: defaults first, then parsed overrides. "__proto__" is dropped
    // at every depth (the server rejects it too); other keys are kept as data.
    const config = JSON.parse(JSON.stringify(defaults));
    mergeSectionConfig(config, parsed, defaults);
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
            if (!this.dirty) return '';
            const json = stringifyConfig(this.config);
            return json === '' ? UNSERIALIZABLE : json;
        },
        // serializeError is the visible message, '' when there is nothing wrong.
        serializeError() {
            if (!this.dirty || stringifyConfig(this.config) !== '') return '';
            return 'The section layout is too deeply nested to be saved. Remove the nested extension values or reset the layout, then save again.';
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

// mergeSectionConfig merges parsed JSON (owned by the caller, sanitized in
// place) into config in place. A key whose DEFAULT value in `defaults` is a
// plain object is a built-in section: it stays an object, a plain-object
// incoming value merges its keys over the current section, and anything else
// (null, a scalar) keeps the current section, since the server resolves such a
// value to the defaults and the template reads config.<section>.state. Every
// other key (booleans, extension keys) is replaced by the sanitized incoming
// value, null and objects included. Keys absent from parsed keep their value.
// Returns true when any value actually changed (structural comparison), so a
// caller can leave the form clean after a no-op fill.
export function mergeSectionConfig(config, parsed, defaults) {
    if (!isPlainObject(parsed)) return false;
    stripUnsafeKeys(parsed);
    let changed = false;
    for (const [k, v] of Object.entries(parsed)) {
        const isSection = defaults && Object.hasOwn(defaults, k) && isPlainObject(defaults[k])
            && Object.hasOwn(config, k) && isPlainObject(config[k]);
        if (isSection) {
            if (isPlainObject(v)) {
                for (const [sk, sv] of Object.entries(v)) {
                    if (!Object.hasOwn(config[k], sk) || !sameValue(config[k][sk], sv)) changed = true;
                    config[k][sk] = sv;
                }
            }
        } else {
            if (!Object.hasOwn(config, k) || !sameValue(config[k], v)) changed = true;
            config[k] = v;
        }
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
