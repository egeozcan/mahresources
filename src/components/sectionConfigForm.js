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
    // Deep merge: defaults first, then parsed overrides. "__proto__" is dropped
    // at every depth (the server rejects it too); other keys are kept as data.
    const config = JSON.parse(JSON.stringify(defaults));
    mergeSectionConfig(config, parsed);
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

// stripUnsafeKeys returns a copy of parsed JSON with every own "__proto__" key
// removed at every depth (nested objects and arrays).
export function stripUnsafeKeys(value) {
    if (Array.isArray(value)) return value.map(stripUnsafeKeys);
    if (isPlainObject(value)) {
        const out = {};
        for (const [k, v] of Object.entries(value)) {
            if (k !== unsafeKey) out[k] = stripUnsafeKeys(v);
        }
        return out;
    }
    return value;
}

// mergeSectionConfig merges parsed JSON into config in place. A key whose
// current value is an own plain object (a section) stays an object: a plain
// object merges its keys over it, anything else (null, a scalar) keeps the
// current section, since the server resolves such a value to the defaults and
// the template reads config.<section>.state. Other keys are assigned. Keys
// absent from parsed keep their current value.
export function mergeSectionConfig(config, parsed) {
    if (!isPlainObject(parsed)) return;
    for (const [k, v] of Object.entries(stripUnsafeKeys(parsed))) {
        if (Object.hasOwn(config, k) && isPlainObject(config[k])) {
            if (isPlainObject(v)) {
                for (const [sk, sv] of Object.entries(v)) config[k][sk] = sv;
            }
        } else {
            config[k] = v;
        }
    }
}
