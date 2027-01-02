import { announceDiscarded } from './revisionApplied.js';
import { parseFormLayout } from './formLayout.js';

// sectionConfigDefaults returns a fresh copy of the carrier's default config
// ('group', 'note', anything else is a resource).
export function sectionConfigDefaults(type) {
    const groupDefaults = {
        statistics: { state: 'default' },
        ownEntities: { state: 'default', ownNotes: true, ownGroups: true, ownResources: true },
        relatedEntities: { state: 'default', relatedGroups: true, relatedResources: true, relatedNotes: true },
        relations: { state: 'default', forwardRelations: true, reverseRelations: true },
        tags: true, timestamps: true, metaJson: true, merge: true, clone: true, treeLink: true,
        owner: true, breadcrumb: true, description: true, metaSchemaDisplay: true,
        calendarDate: '',
    };
    const resourceDefaults = {
        technicalDetails: { state: 'default' },
        metadataGrid: true, timestamps: true, notes: true, groups: true, series: true,
        similarResources: true, versions: true, tags: true, metaJson: true,
        previewImage: true, imageOperations: true, categoryLink: true,
        fileSize: true, owner: true, breadcrumb: true, description: true, metaSchemaDisplay: true,
        calendarDate: '',
    };
    const noteDefaults = {
        content: true, groups: true, resources: true, timestamps: true,
        tags: true, metaJson: true, metaSchemaDisplay: true,
        owner: true, noteTypeLink: true, share: true,
        calendarDate: '',
    };
    return JSON.parse(JSON.stringify(type === 'group' ? groupDefaults : type === 'note' ? noteDefaults : resourceDefaults));
}

// mergeSectionConfig applies parsed JSON (owned by the caller) to config in
// place, the way the form has always merged a stored layout: a plain object over
// a plain object is assigned key by key; anything else replaces the value, except
// that a built-in section (a plain object in `defaults`) keeps its current value
// when the incoming one is not a plain object (null or a scalar would break the
// editor's bindings, and the server resolves null to the default). "__proto__"
// members are stripped first (issue #154). Returns true when config changed.
//
// With replace=true (a template bundle being applied) each supplied top-level
// value replaces the current one wholesale, like master's Object.assign, so the
// members the bundle omits fall back to the server's defaults instead of keeping
// the destination's values. The non-object guard for built-in sections is the same.
export function mergeSectionConfig(config, parsed, defaults, replace = false) {
    if (!isPlainObject(parsed)) return false;
    stripUnsafeKeys(parsed);
    const before = cloneValue(config);
    for (const [k, v] of Object.entries(parsed)) {
        const cur = Object.hasOwn(config, k) ? config[k] : undefined;
        if (!replace && isPlainObject(cur) && isPlainObject(v)) {
            Object.assign(cur, v);
        } else if (defaults && Object.hasOwn(defaults, k) && isPlainObject(defaults[k]) && !isPlainObject(v)) {
            if (!isPlainObject(cur)) config[k] = JSON.parse(JSON.stringify(defaults[k]));
        } else {
            config[k] = v;
        }
    }
    return !deepEqual(before, config);
}

// cloneValue copies a JSON-shaped value without serializing it, so values JSON
// cannot carry (Infinity from a legacy "1e400") survive for the comparison.
// Iterative: the server accepts deeply nested values.
function cloneValue(value) {
    if (typeof value !== 'object' || value === null) return value;
    const root = Array.isArray(value) ? [] : {};
    const stack = [[value, root]];
    while (stack.length) {
        const [src, dst] = stack.pop();
        for (const k of Object.keys(src)) {
            const v = src[k];
            let out = v;
            if (typeof v === 'object' && v !== null) {
                out = Array.isArray(v) ? [] : {};
                stack.push([v, out]);
            }
            Object.defineProperty(dst, k, { value: out, writable: true, enumerable: true, configurable: true });
        }
    }
    return root;
}

// deepEqual is a structural comparison with Object.is for primitives (so
// Infinity differs from null and NaN equals NaN; 0 and -0 are equal, as they
// serialize alike). Iterative, for deep values.
function deepEqual(a, b) {
    const stack = [[a, b]];
    while (stack.length) {
        const [x, y] = stack.pop();
        const xo = typeof x === 'object' && x !== null;
        const yo = typeof y === 'object' && y !== null;
        if (xo !== yo) return false;
        if (!xo) {
            if (x !== y && !Object.is(x, y)) return false;
            continue;
        }
        if (Array.isArray(x) !== Array.isArray(y)) return false;
        const xk = Object.keys(x);
        if (xk.length !== Object.keys(y).length) return false;
        for (const k of xk) {
            if (!Object.hasOwn(y, k)) return false;
            stack.push([x[k], y[k]]);
        }
    }
    return true;
}

// hasNonFinite reports whether any number in value is NaN or +-Infinity (which
// JSON.stringify would silently turn into null). Iterative.
export function hasNonFinite(value) {
    const stack = [value];
    while (stack.length) {
        const cur = stack.pop();
        if (typeof cur === 'number') {
            if (!Number.isFinite(cur)) return true;
        } else if (typeof cur === 'object' && cur !== null) {
            for (const child of Array.isArray(cur) ? cur : Object.values(cur)) stack.push(child);
        }
    }
    return false;
}

function buildInitialConfig(initialJson, defaults) {
    let parsed = {};
    try { parsed = initialJson ? JSON.parse(initialJson) : {}; } catch { parsed = {}; }
    if (!isPlainObject(parsed)) parsed = {};
    const config = JSON.parse(JSON.stringify(defaults));
    mergeSectionConfig(config, parsed, defaults);
    return config;
}

export function sectionConfigForm(initialJson, type) {
    const defaults = sectionConfigDefaults(type);
    const config = buildInitialConfig(initialJson, defaults);
    return {
        config,
        type,
        // dirty: the author changed the layout (a control, a template bundle or a
        // revision). Until then the form submits nothing for SectionConfig, so a
        // save of an unrelated field keeps the stored column byte for byte: the
        // form's merged view (defaults filled in, a bad section repaired) is for
        // display and never written back by accident.
        dirty: false,
        // The create and edit form (config.form). It has no defaults: what it does not
        // say stays as the form is, so these read and write it with care for what is
        // not there, and leave nothing behind when everything is back to normal.
        formTitle() {
            return parseFormLayout(this.config).title;
        },
        formState(key) {
            return parseFormLayout(this.config).field(key).state;
        },
        formLabel(key) {
            return parseFormLayout(this.config).field(key).label;
        },
        setFormTitle(value) {
            const form = isPlainObject(this.config.form) ? this.config.form : {};
            this._writeForm(assignOrDrop(form, 'title', value.trim()));
        },
        // part is 'state' or 'label'.
        setFormField(key, part, value) {
            const form = isPlainObject(this.config.form) ? this.config.form : {};
            const fields = isPlainObject(form.fields) ? form.fields : {};
            const field = isPlainObject(fields[key]) ? fields[key] : {};
            assignOrDrop(field, part, value === 'show' && part === 'state' ? '' : value.trim());
            assignOrDrop(fields, key, field);
            this._writeForm(assignOrDrop(form, 'fields', fields));
        },
        _writeForm(form) {
            assignOrDrop(this.config, 'form', form);
            this.dirty = true;
        },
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
                return 'The section layout is too deeply nested to be saved. Use Discard layout changes to save your other edits, or replace the stored layout through the API or CLI before editing it.';
            }
            if (exceedsDepth(this.config, MAX_CONFIG_DEPTH)) {
                return 'The section layout contains data nested too deeply to be saved (more than ' + MAX_CONFIG_DEPTH + ' levels). Use Discard layout changes to save your other edits, or replace the stored layout through the API or CLI before editing it.';
            }
            if (hasNonFinite(this.config)) {
                return 'The section layout contains a number too large to be saved (such as 1e400, which is not finite) and the server refuses it. Use Discard layout changes to save your other edits, or replace that value with a finite number or null.';
            }
            return '';
        },
        // serializeError is the visible message, '' when there is nothing wrong.
        serializeError() {
            return this.unsendable();
        },
        // calendarDateIgnored: the calendar view cannot read this date, so it would
        // open on Created (ParseCalendarDate in models/database_scopes/calendar.go).
        calendarDateIgnored() {
            const date = this.config.calendarDate;
            const named = type === 'note' ? ['', 'created', 'updated', 'startDate', 'endDate'] : ['', 'created', 'updated'];
            if (typeof date !== 'string') return date != null;
            if (named.includes(date)) return false;
            return !date.startsWith('meta.') || date.slice(5).split('.').some((key) => key.trim() === '' || /["\\]/.test(key));
        },
        // discardLayoutChanges restores the layout to what the form loaded with
        // (rebuilt from the stored JSON, so it works even when the edited config
        // cannot be cloned or stringified) and goes clean again: the hidden input
        // submits nothing and the stored column is kept. Touches no other field.
        // The button hides itself with the dirty flag, so focus moves to the
        // first enabled checkbox of the form once Alpine has rendered that.
        discardLayoutChanges(root) {
            this.config = buildInitialConfig(initialJson, defaults);
            this.dirty = false;
            announceDiscarded('SectionConfig');
            const fieldset = root || (this.$el && this.$el.closest ? this.$el.closest('fieldset') : null);
            const focus = () => {
                const target = fieldset && fieldset.querySelector('input[type="checkbox"]:not(:disabled), input[type="radio"]:not(:disabled)');
                if (target && target.focus) target.focus();
            };
            if (typeof this.$nextTick === 'function') this.$nextTick(focus); else focus();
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

// assignOrDrop sets object[key], or removes it when the value is '' or an empty object.
function assignOrDrop(object, key, value) {
    if (value === '' || (isPlainObject(value) && Object.keys(value).length === 0)) delete object[key];
    else object[key] = value;
    return object;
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
