export function sectionConfigForm(initialJson, type) {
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
    const defaults = type === 'group' ? groupDefaults : type === 'note' ? noteDefaults : resourceDefaults;
    let parsed = {};
    try { parsed = initialJson ? JSON.parse(initialJson) : {}; } catch { parsed = {}; }
    if (!isPlainObject(parsed)) parsed = {};
    // Drop the unsafe keys at every depth, so none reaches the hidden JSON input
    // (the server rejects "__proto__" at any depth) and the user need not remove it.
    parsed = stripUnsafeKeys(parsed);
    // Deep merge: defaults first, then parsed overrides
    const config = JSON.parse(JSON.stringify(defaults));
    for (const [k, v] of Object.entries(parsed)) {
        if (isPlainObject(config[k])) {
            // A section object stays an object: a stored null (or any other
            // non-object) resolves to the defaults on the server, and the
            // template reads config.<section>.state.
            if (isPlainObject(v)) {
                for (const [sk, sv] of Object.entries(v)) config[k][sk] = sv;
            }
        } else {
            config[k] = v;
        }
    }
    return { config, type };
}

function isPlainObject(v) {
    return typeof v === 'object' && v !== null && !Array.isArray(v);
}

// JSON.parse makes "__proto__" an ordinary own key, and assigning it back onto
// an object reaches Object.prototype (issue #154). The server rejects these
// keys on save; a value stored before that must still not pollute the page.
const unsafeKeys = new Set(['__proto__', 'constructor', 'prototype']);

// stripUnsafeKeys returns a copy of parsed JSON with the own keys __proto__,
// constructor and prototype removed at every depth (nested objects and arrays).
export function stripUnsafeKeys(value) {
    if (Array.isArray(value)) return value.map(stripUnsafeKeys);
    if (isPlainObject(value)) {
        const out = {};
        for (const [k, v] of Object.entries(value)) {
            if (!unsafeKeys.has(k)) out[k] = stripUnsafeKeys(v);
        }
        return out;
    }
    return value;
}
