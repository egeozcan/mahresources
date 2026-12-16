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
    return { config, type };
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
export function mergeSectionConfig(config, parsed, defaults) {
    if (!isPlainObject(parsed)) return;
    stripUnsafeKeys(parsed);
    for (const [k, v] of Object.entries(parsed)) {
        const isSection = defaults && Object.hasOwn(defaults, k) && isPlainObject(defaults[k])
            && Object.hasOwn(config, k) && isPlainObject(config[k]);
        if (isSection) {
            if (isPlainObject(v)) {
                for (const [sk, sv] of Object.entries(v)) config[k][sk] = sv;
            }
        } else {
            config[k] = v;
        }
    }
}
