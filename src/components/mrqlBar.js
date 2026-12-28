import { selectorRegistry } from '../selector/selectorRegistry.ts';
import { createLiveRegion } from '../utils/ariaLiveRegion.js';
import { createMRQLHints } from '../utils/mrqlHints.js';
import { closedLiteral, followsFinishedPart, insertText, writtenOption } from '../utils/mrqlSuggestions.js';

// The word currently being typed: a run of field-name characters ending at the
// cursor. Used to filter suggestions and to compute the replacement range when
// applying one (mirrors the CodeMirror completer's matchBefore on /mrql).
const WORD_RE = /[a-zA-Z_.]*$/;

// The sidebar compares a "before" field with the start of that day, so it is <:
// in MRQL, <= "2026-07-14" includes the whole of the 14th.
const FORM_FIELDS = {
    resource: {
        Name: ['name', 'contains'], Description: ['description', 'contains'],
        OriginalName: ['originalName', 'contains'], Hash: ['hash', 'equals'],
        ContentType: ['contentType', 'contains'], OriginalLocation: ['originalLocation', 'contains'],
        ResourceCategoryId: ['category', 'number'],
        CreatedBefore: ['created', '<'], CreatedAfter: ['created', '>='],
        MinWidth: ['width', '>=number'], MaxWidth: ['width', '<=number'],
        MinHeight: ['height', '>=number'], MaxHeight: ['height', '<=number'],
        tags: ['tags', 'relation'], groups: ['groups', 'relation'],
        notes: ['notes', 'relation'], ownerId: ['owner', 'relation'],
    },
    note: {
        Name: ['name', 'contains'], Description: ['description', 'contains'],
        NoteTypeId: ['noteType', 'number'],
        StartDateBefore: ['startDate', '<'], StartDateAfter: ['startDate', '>='],
        EndDateBefore: ['endDate', '<'], EndDateAfter: ['endDate', '>='],
        Shared: ['shared', 'boolean'],
        tags: ['tags', 'relation'], groups: ['groups', 'relation'],
        ownerId: ['owner', 'relation'],
    },
    group: {
        Name: ['name', 'contains'], Description: ['description', 'contains'],
        URL: ['url', 'contains'], CreatedBefore: ['created', '<'], CreatedAfter: ['created', '>='],
        categories: ['category', 'number'], tags: ['tags', 'relation'],
        notes: ['notes', 'relation'], resources: ['resources', 'relation'],
        groups: ['children', 'relation'], ownerId: ['parent', 'relation'],
    },
};

const AUXILIARY_FORM_FIELDS = {
    resource: ['SortBy', 'IncludeSubgroups', 'ShowWithSimilar'],
    note: ['SortBy'],
    group: [
        'SortBy',
        'SearchParentsForName', 'SearchChildrenForName',
        'SearchParentsForTags', 'SearchChildrenForTags',
    ],
};

// These selectors determine which JSON schema the server embeds in the filter
// form. MRQL remains the filter source of truth, but the raw selector must also
// survive navigation so schema-driven metadata controls can be reconstructed
// before the client-side MRQL synchronizer starts.
const SCHEMA_BOOTSTRAP_FORM_FIELDS = {
    resource: ['ResourceCategoryId'],
    note: ['NoteTypeId'],
    group: ['categories'],
};

// SortBy columns and the MRQL fields that order by them: every scalar field in
// mrql/fields.go (MRQL cannot order by a relation).
const SORT_TO_MRQL = {
    common: {
        id: 'id', name: 'name', description: 'description', guid: 'guid',
        created_at: 'created', updated_at: 'updated',
    },
    resource: {
        resource_category_id: 'category', content_type: 'contentType', file_size: 'fileSize',
        width: 'width', height: 'height', original_name: 'originalName',
        original_location: 'originalLocation', hash: 'hash',
    },
    note: { note_type_id: 'noteType', start_date: 'startDate', end_date: 'endDate' },
    group: { category_id: 'category', url: 'url' },
};

function sortToMRQL(entity) {
    return new Map(Object.entries({ ...SORT_TO_MRQL.common, ...SORT_TO_MRQL[entity] }));
}

function sortFromMRQL(entity) {
    return new Map([...sortToMRQL(entity)].map(([raw, mrql]) => [mrql, raw]));
}

const NAME_PREFIX_EDITOR_DISABLED_REASON =
    'Name prefix filter cannot be represented in the MRQL editor.';

function deleteParamCaseInsensitive(params, targetName) {
    const lower = targetName.toLowerCase();
    for (const key of Array.from(params.keys())) {
        if (key.toLowerCase() === lower) {
            params.delete(key);
        }
    }
}

function readNamePrefixFromLocation() {
    if (typeof window === 'undefined' || !window.location?.search) return '';
    const params = new URLSearchParams(window.location.search);
    for (const [key, value] of params.entries()) {
        if (key.toLowerCase() === 'nameprefix' && value !== '') return value;
    }
    return '';
}

function readRawNamePrefixFromElement(el) {
    const rawJson = el?.dataset?.rawNamePrefixJson;
    if (typeof rawJson !== 'string' || rawJson === '') return null;
    try {
        const parsed = JSON.parse(rawJson);
        return typeof parsed === 'string' ? parsed : null;
    } catch (_) {
        return null;
    }
}

function quoteMRQL(value) {
    return `"${String(value).replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"`;
}

function unquoteMRQL(value) {
    if (!value.startsWith('"') || !value.endsWith('"')) return null;
    try { return JSON.parse(value); } catch (_) { return null; }
}

// A sidebar contains filter is a literal substring. In an MRQL ~ pattern a
// backslash makes the next character literal, so escape \, * and ?.
function containsPatternMRQL(value) {
    return quoteMRQL(`*${value.replace(/[\\*?]/g, '\\$&')}*`);
}

// The literal substring a ~ pattern built by containsPatternMRQL matches, or
// null when the pattern is anything richer.
function containsValueFromMRQL(pattern) {
    if (pattern.length < 2 || !pattern.startsWith('*') || !pattern.endsWith('*')) return null;
    let value = '';
    for (let i = 1; i < pattern.length - 1; i++) {
        const ch = pattern[i];
        if (ch === '*' || ch === '?') return null;
        if (ch === '\\') {
            // A backslash before the closing star makes that star literal.
            if (i === pattern.length - 2) return null;
            value += pattern[++i];
        } else value += ch;
    }
    return value;
}

// Group name filters predate MRQL and give a value wrapped in double quotes
// exact-match semantics. Preserve that URL/form contract when building MRQL.
function groupNamePredicate(value) {
    if (value.startsWith('"') && value.endsWith('"')) {
        const exact = value.slice(1, -1).replace(/\\"/g, '"');
        return { operator: '=', literal: quoteMRQL(exact) };
    }
    return { operator: '~', literal: containsPatternMRQL(value) };
}

function exactGroupNameFormValue(value) {
    return `"${value.replace(/"/g, '\\"')}"`;
}

// Build the canonical MRQL subset represented by a sidebar form. Exported so
// the conversion contract can be covered without mounting Alpine.
const META_TO_MRQL_OPERATOR = {
    EQ: '=', LI: '~', NE: '!=', NL: '!~', GT: '>', GE: '>=', LT: '<', LE: '<=',
};
const MRQL_TO_META_OPERATOR = Object.fromEntries(
    Object.entries(META_TO_MRQL_OPERATOR).map(([meta, mrql]) => [mrql, meta]),
);

function parseMetaParam(raw) {
    const match = String(raw).match(/^([^:]+):([A-Z]{2}):(.*)$/s);
    if (!match || !META_TO_MRQL_OPERATOR[match[2]]) return null;
    let value;
    try { value = JSON.parse(match[3]); } catch (_) { value = match[3]; }
    return { name: match[1], operation: match[2], value };
}

function metaFieldToMRQL(entity, name) {
    if (entity === 'group' && name.startsWith('parent.')) return `parent.meta.${name.slice(7)}`;
    if (entity === 'group' && name.startsWith('child.')) return `children.meta.${name.slice(6)}`;
    return `meta.${name}`;
}

function metaFieldFromMRQL(entity, field) {
    if (field.startsWith('meta.')) return field.slice(5);
    if (entity === 'group' && field.startsWith('parent.meta.')) return `parent.${field.slice(12)}`;
    if (entity === 'group' && field.startsWith('children.meta.')) return `child.${field.slice(14)}`;
    return null;
}

function mrqlMetaLiteral(value) {
    if (value === null) return 'NULL';
    if (typeof value === 'number' || typeof value === 'boolean') return String(value);
    return quoteMRQL(value);
}

// freeFields uses a text model and derives JSON scalar types from its text.
// Keep falsy typed values visible, and quote coercible strings so editing an
// unrelated row cannot change or discard their type.
export function metadataRowsForFreeForm(metadata) {
    return metadata.map((entry) => {
        let value;
        if (entry.value === null) value = 'null';
        else if (typeof entry.value === 'string') {
            value = /^(?:true|false|null|-?\d+(?:\.\d+)?)$/i.test(entry.value)
                ? JSON.stringify(entry.value)
                : entry.value;
        } else value = String(entry.value);
        return { ...entry, value };
    });
}

function metadataValuesToMRQL(entity, formData) {
    const entries = [];
    for (const [name, raw] of formData.entries()) {
        if (name !== 'MetaQuery' && !/^MetaQuery\.\d+$/.test(name)) continue;
        const parsed = parseMetaParam(raw);
        if (parsed) entries.push(parsed);
    }

    const groupedEquals = new Map();
    for (const entry of entries) {
        const field = metaFieldToMRQL(entity, entry.name);
        if (!/^[a-zA-Z_][a-zA-Z0-9_.]*$/.test(field)) continue;
        if (entry.operation === 'EQ') {
            const values = groupedEquals.get(field) || [];
            values.push(entry.value);
            groupedEquals.set(field, values);
        }
    }

    const clauses = [];
    const emittedEquals = new Set();
    for (const entry of entries) {
        const field = metaFieldToMRQL(entity, entry.name);
        if (!/^[a-zA-Z_][a-zA-Z0-9_.]*$/.test(field)) continue;
        if (entry.operation === 'EQ') {
            if (emittedEquals.has(field)) continue;
            emittedEquals.add(field);
            const predicates = groupedEquals.get(field).map((value) => value === null
                ? `${field} IS NULL`
                : `${field} = ${mrqlMetaLiteral(value)}`);
            clauses.push(predicates.length > 1 ? `(${predicates.join(' OR ')})` : predicates[0]);
        } else if (entry.value === null) {
            if (entry.operation === 'NE') clauses.push(`${field} IS NOT NULL`);
        } else {
            let value = entry.value;
            if ((entry.operation === 'LI' || entry.operation === 'NL')) value = `*${value}*`;
            clauses.push(`${field} ${META_TO_MRQL_OPERATOR[entry.operation]} ${mrqlMetaLiteral(value)}`);
        }
    }
    return clauses;
}

export function formMetadataIsRepresentable(entity, formData) {
    for (const [name, raw] of formData.entries()) {
        if (name !== 'MetaQuery' && !/^MetaQuery\.\d+$/.test(name)) continue;
        const entry = parseMetaParam(raw);
        if (!entry) return false;
        const field = metaFieldToMRQL(entity, entry.name);
        if (!/^[a-zA-Z_][a-zA-Z0-9_.]*$/.test(field)) return false;
        if (entry.value === null && !['EQ', 'NE'].includes(entry.operation)) return false;
    }
    return true;
}

export function formValuesToMRQL(entity, formData, relationValues = new Map()) {
    const fields = FORM_FIELDS[entity] || {};
    const clauses = [];
    for (const [name, [field, kind]] of Object.entries(fields)) {
        const hasRelationNames = kind === 'relation' && relationValues.has(name);
        const rawValues = hasRelationNames
            ? relationValues.get(name)
            : formData.getAll(name);
        for (const raw of rawValues) {
            // A contains filter matches its value literally, edge whitespace included.
            const value = kind === 'contains' ? String(raw || '') : String(raw || '').trim();
            if (!value) continue;
            if (entity === 'group' && name === 'Name') {
                const fieldsForName = ['name'];
                if (formData.get('SearchParentsForName')) fieldsForName.push('parent.name');
                if (formData.get('SearchChildrenForName')) fieldsForName.push('children.name');
                const { operator, literal } = groupNamePredicate(value);
                const expanded = fieldsForName.map((f) => `${f} ${operator} ${literal}`);
                clauses.push(expanded.length > 1 ? `(${expanded.join(' OR ')})` : expanded[0]);
            } else if (entity === 'group' && name === 'tags') {
                const fieldsForTag = ['tags'];
                if (formData.get('SearchParentsForTags')) fieldsForTag.push('parent.tags');
                if (formData.get('SearchChildrenForTags')) fieldsForTag.push('children.tags');
                const literal = !hasRelationNames && /^\d+$/.test(value)
                    ? Number(value) : quoteMRQL(value);
                const expanded = fieldsForTag.map((f) => `${f} = ${literal}`);
                clauses.push(expanded.length > 1 ? `(${expanded.join(' OR ')})` : expanded[0]);
            } else if (entity === 'resource' && name === 'ownerId' && formData.get('IncludeSubgroups')) {
                const literal = !hasRelationNames && /^\d+$/.test(value)
                    ? Number(value) : quoteMRQL(value);
                const ancestorField = !hasRelationNames && /^\d+$/.test(value)
                    ? 'ancestors.id' : 'ancestors.name';
                clauses.push(`(owner = ${literal} OR ${ancestorField} = ${literal})`);
            } else if (kind === 'contains') clauses.push(`${field} ~ ${containsPatternMRQL(value)}`);
            else if (kind === 'equals') clauses.push(`${field} = ${quoteMRQL(value)}`);
            else if (kind === 'number') clauses.push(`${field} = ${Number(value)}`);
            else if (kind === 'boolean') clauses.push(`${field} = true`);
            else if (kind === 'relation') {
                clauses.push(!hasRelationNames && /^\d+$/.test(value)
                    ? `${field} = ${Number(value)}`
                    : `${field} = ${quoteMRQL(value)}`);
            } else if (kind === '>=number') clauses.push(`${field} >= ${Number(value)}`);
            else if (kind === '<=number') clauses.push(`${field} <= ${Number(value)}`);
            else clauses.push(`${field} ${kind} ${quoteMRQL(value)}`);
        }
    }
    if (entity === 'resource' && formData.get('Untagged')) clauses.push('tags IS EMPTY');
    if (entity === 'resource' && formData.get('ShowWithSimilar')) clauses.push('similarImages IS NOT EMPTY');
    clauses.push(...metadataValuesToMRQL(entity, formData));
    const uniqueClauses = [...new Set(clauses)];
    const orderBy = sortValuesToMRQL(entity, formData.getAll('SortBy'));
    return uniqueClauses.join(' AND ') + (orderBy ? `${uniqueClauses.length ? ' ' : ''}ORDER BY ${orderBy}` : '');
}

function sortValuesToMRQL(entity, sortValues) {
    const columns = sortToMRQL(entity);
    const parts = [];
    for (const rawValue of sortValues) {
        // The server's SortColumnMatcher (Go's \s is [\t\n\f\r ]): it ignores
        // any other value, and a bare column sorts ascending, as in SQL.
        const match = String(rawValue).trim().match(/^(meta->>?'([a-z_]+)'|[a-z_]+)(?:[\t\n\f\r ](asc|desc))?$/);
        if (!match) continue;
        const field = match[2] ? `meta.${match[2]}` : columns.get(match[1]);
        if (!field) continue;
        parts.push(`${field} ${(match[3] || 'asc').toUpperCase()}`);
    }
    return parts.join(', ');
}

function splitOrderBy(query) {
    const leading = query.match(/^ORDER\s+BY\s+/i);
    if (leading) return { filter: '', order: query.slice(leading[0].length).trim() };
    let depth = 0, quoted = false, escaped = false;
    for (let i = 0; i < query.length; i++) {
        const ch = query[i];
        if (quoted) {
            if (escaped) escaped = false;
            else if (ch === '\\') escaped = true;
            else if (ch === '"') quoted = false;
            continue;
        }
        if (ch === '"') quoted = true;
        else if (ch === '(') depth++;
        else if (ch === ')') depth--;
        else if (depth === 0) {
            const match = query.slice(i).match(/^\s+ORDER\s+BY\s+/i);
            if (match) return { filter: query.slice(0, i).trim(), order: query.slice(i + match[0].length).trim() };
        }
    }
    return { filter: query.trim(), order: '' };
}

function parseMRQLSort(entity, order) {
    if (!order) return { compatible: true, values: [] };
    const columns = sortFromMRQL(entity);
    const values = [];
    for (const part of order.split(',')) {
        const match = part.trim().match(/^([a-zA-Z_][a-zA-Z0-9_.]*)(?:\s+(ASC|DESC))?$/i);
        if (!match) return { compatible: false, values: [] };
        let raw;
        if (match[1].startsWith('meta.') && /^[a-z_]+$/.test(match[1].slice(5))) {
            raw = `meta->>'${match[1].slice(5)}'`;
        } else raw = columns.get(match[1]);
        if (!raw) return { compatible: false, values: [] };
        values.push(`${raw} ${(match[2] || 'ASC').toLowerCase()}`);
    }
    return { compatible: true, values };
}

function combineMRQL(query, formQuery) {
    if (!query) return formQuery;
    if (!formQuery) return query;
    const queryParts = splitOrderBy(query);
    const formParts = splitOrderBy(formQuery);
    const queryClauses = queryParts.filter ? splitAnd(queryParts.filter) : [];
    const formClauses = formParts.filter ? splitAnd(formParts.filter) : [];
    const filter = !queryClauses || !formClauses
        ? `(${queryParts.filter}) AND (${formParts.filter})`
        : [...new Set([...queryClauses, ...formClauses])].join(' AND ');
    const order = formParts.order || queryParts.order;
    return filter + (order ? `${filter ? ' ' : ''}ORDER BY ${order}` : '');
}

// withCarriedClauses ANDs clauses the sidebar cannot show onto the page's
// query, wrapping a filter with a top-level OR so the clauses bind to all of
// it, as the server applies them, and keeping any ORDER BY last.
export function withCarriedClauses(query, clauses) {
    if (!clauses.length) return query;
    const { filter, order } = splitOrderBy(query.trim());
    const kept = filter && (hasTopLevelOr(filter) || !splitLogical(filter, 'OR')) ? `(${filter})` : filter;
    return [kept, ...clauses].filter(Boolean).join(' AND ') + (order ? ` ORDER BY ${order}` : '');
}

function removeTagFromMRQL(query, name) {
    const queryParts = splitOrderBy(query);
    const clauses = queryParts.filter ? splitAnd(queryParts.filter) : [];
    if (!clauses) return query;
    const literal = quoteMRQL(name);
    const kept = clauses.filter((clause) => {
        if (clause.trim() === `tags = ${literal}`) return false;
        const expanded = splitLogical(unwrapParens(clause), 'OR');
        if (!expanded || expanded.length < 2) return true;
        return !expanded.every((part) =>
            /^(?:tags|parent\.tags|children\.tags)\s*=\s*/.test(part) &&
            part.replace(/^[^=]+\s*=\s*/, '').trim() === literal);
    });
    const filter = kept.join(' AND ');
    return filter + (queryParts.order ? `${filter ? ' ' : ''}ORDER BY ${queryParts.order}` : '');
}

export function toggleQuickTagInMRQL(entity, query, name) {
    const translated = mrqlToFormValues(entity, query);
    if (!translated.compatible) return query;
    const active = (translated.values.get('tags') || [])
        .some((value) => String(value).toLowerCase() === String(name).toLowerCase());
    return active
        ? removeTagFromMRQL(query, name)
        : combineMRQL(query, `tags = ${quoteMRQL(name)}`);
}

// MRQL's AND binds tighter than OR, so a filter with a top-level OR is a
// single AND operand. Return it whole and parenthesized, so callers that
// rejoin or extend the clauses with AND cannot regroup it.
function splitAnd(query) {
    if (hasTopLevelOr(query)) return [`(${query.trim()})`];
    return splitLogical(query, 'AND');
}

// The lexer reads keywords as whole words, so AND, OR and BETWEEN need no
// whitespace around them: `a OR(b)`, `"x"AND y` and `(a)AND(b)` all count.
// Only call it outside quotes. A keyword glued to a number (`5AND x`) needs
// the lexer's number rules and is not recognized.
function isWordAt(query, i, word) {
    return query.slice(i, i + word.length).toLowerCase() === word &&
        !/[\w.]/.test(query[i + word.length] || '') &&
        !/[\w.$]/.test(query[i - 1] || '');
}

// The one value a BETWEEN bound is: a string, number, relative date,
// parameter, function call or bare identifier.
const BETWEEN_BOUND = /^\s*(?:"(?:[^"\\]|\\[\s\S])*"|[-+]?[\w$][\w.]*(?:\(\))?)\s*$/;

function hasTopLevelOr(query) {
    let depth = 0, quoted = false, escaped = false, found = false;
    for (let i = 0; i < query.length; i++) {
        const ch = query[i];
        if (quoted) {
            if (escaped) escaped = false;
            else if (ch === '\\') escaped = true;
            else if (ch === '"') quoted = false;
            continue;
        }
        if (ch === '"') quoted = true;
        else if (ch === '(') depth++;
        else if (ch === ')') depth--;
        else if (depth === 0 && isWordAt(query, i, 'or')) found = true;
    }
    return found && depth === 0 && !quoted;
}

// splitLogical splits query at its top-level AND or OR operators. The AND of
// `field [NOT] BETWEEN lo AND hi` joins the bounds, so it is no split point.
// Known limit: a lower bound that is the bare word between (`x BETWEEN
// between AND 5`) is read as a new BETWEEN and the AND splits.
function splitLogical(query, operator) {
    const word = operator.toLowerCase();
    const parts = [];
    let start = 0, depth = 0, quoted = false, escaped = false, between = -1;
    for (let i = 0; i < query.length; i++) {
        const ch = query[i];
        if (quoted) {
            if (escaped) escaped = false;
            else if (ch === '\\') escaped = true;
            else if (ch === '"') quoted = false;
            continue;
        }
        if (ch === '"') quoted = true;
        else if (ch === '(') depth++;
        else if (ch === ')') depth--;
        else if (depth === 0 && word === 'and' && isWordAt(query, i, 'between')) between = i + 'between'.length;
        else if (depth === 0 && isWordAt(query, i, word)) {
            // A field named between is followed by an operator, not one bound.
            const bound = between >= 0 && BETWEEN_BOUND.test(query.slice(between, i));
            between = -1;
            if (bound) continue;
            parts.push(query.slice(start, i).trim());
            i += word.length - 1;
            start = i + 1;
        }
    }
    if (depth !== 0 || quoted) return null;
    parts.push(query.slice(start).trim());
    return parts;
}

function unwrapParens(value) {
    const trimmed = value.trim();
    if (!trimmed.startsWith('(') || !trimmed.endsWith(')')) return trimmed;
    const inner = trimmed.slice(1, -1);
    return splitLogical(inner, 'OR') ? inner : trimmed;
}

function parseGroupExpansion(clause, values, nameLookups) {
    const parts = splitLogical(unwrapParens(clause), 'OR');
    if (!parts || parts.length < 2) return false;
    const matches = parts.map((part) => part.match(/^([a-zA-Z.]+)\s*(=|~)\s*(.+)$/));
    if (matches.some((match) => !match)) return false;
    const fields = matches.map((match) => match[1]);
    const operators = new Set(matches.map((match) => match[2]));
    const literals = new Set(matches.map((match) => match[3].trim()));
    if (operators.size !== 1 || literals.size !== 1) return false;

    const literal = matches[0][3].trim();
    if (fields.every((field) => ['name', 'parent.name', 'children.name'].includes(field)) &&
        ['=', '~'].includes(matches[0][2])) {
        const parsed = unquoteMRQL(literal);
        if (parsed === null || !fields.includes('name')) return false;
        if (matches[0][2] === '~') {
            const value = containsValueFromMRQL(parsed);
            if (value === null) return false;
            values.set('Name', [value]);
        } else {
            values.set('Name', [exactGroupNameFormValue(parsed)]);
        }
        if (fields.includes('parent.name')) values.set('SearchParentsForName', ['1']);
        if (fields.includes('children.name')) values.set('SearchChildrenForName', ['1']);
        return true;
    }

    if (fields.every((field) => ['tags', 'parent.tags', 'children.tags'].includes(field)) && matches[0][2] === '=') {
        if (!fields.includes('tags')) return false;
        let parsed;
        if (/^\d+$/.test(literal)) parsed = literal;
        else {
            parsed = unquoteMRQL(literal);
            if (parsed === null) return false;
            nameLookups.add('tags');
        }
        values.set('tags', [...(values.get('tags') || []), parsed]);
        if (fields.includes('parent.tags')) values.set('SearchParentsForTags', ['1']);
        if (fields.includes('children.tags')) values.set('SearchChildrenForTags', ['1']);
        return true;
    }
    return false;
}

function parseResourceOwnerExpansion(clause, values, nameLookups) {
    const parts = splitLogical(unwrapParens(clause), 'OR');
    if (!parts || parts.length !== 2) return false;
    const matches = parts.map((part) => part.match(/^(owner|ancestors\.(?:id|name))\s*=\s*(.+)$/));
    if (matches.some((match) => !match)) return false;
    const byField = new Map(matches.map((match) => [match[1], match[2].trim()]));
    const ancestorField = byField.has('ancestors.id') ? 'ancestors.id' : 'ancestors.name';
    if (!byField.has('owner') || !byField.has(ancestorField) || byField.get('owner') !== byField.get(ancestorField)) return false;
    const literal = byField.get('owner');
    let parsed;
    if (/^\d+$/.test(literal)) parsed = literal;
    else {
        parsed = unquoteMRQL(literal);
        if (parsed === null) return false;
        nameLookups.add('ownerId');
    }
    values.set('ownerId', [parsed]);
    values.set('IncludeSubgroups', ['1']);
    return true;
}

function parseMetaLiteral(raw) {
    const value = raw.trim();
    if (/^-?\d+(?:\.\d+)?$/.test(value)) return Number(value);
    if (/^(true|false)$/i.test(value)) return value.toLowerCase() === 'true';
    const unquoted = unquoteMRQL(value);
    return unquoted === null ? undefined : unquoted;
}

function parseMetadataPredicate(entity, clause) {
    const isMatch = clause.match(/^([a-zA-Z_][a-zA-Z0-9_.]*)\s+IS\s+(NOT\s+)?NULL$/i);
    if (isMatch) {
        const name = metaFieldFromMRQL(entity, isMatch[1]);
        if (!name) return null;
        return [{ name, operation: isMatch[2] ? 'NE' : 'EQ', value: null }];
    }
    const match = clause.match(/^([a-zA-Z_][a-zA-Z0-9_.]*)\s*(!~|!=|>=|<=|=|~|>|<)\s*(.+)$/);
    if (!match) return null;
    const name = metaFieldFromMRQL(entity, match[1]);
    const operation = MRQL_TO_META_OPERATOR[match[2]];
    if (!name || !operation) return null;
    let value = parseMetaLiteral(match[3]);
    if (value === undefined) return null;
    if (operation === 'LI' || operation === 'NL') {
        if (typeof value !== 'string' || !value.startsWith('*') || !value.endsWith('*')) return null;
        value = value.slice(1, -1);
    }
    return [{ name, operation, value }];
}

function parseMetadataClause(entity, clause) {
    const parts = splitLogical(unwrapParens(clause), 'OR');
    if (!parts) return null;
    if (parts.length === 1) return parseMetadataPredicate(entity, parts[0]);
    const parsed = parts.flatMap((part) => parseMetadataPredicate(entity, part) || []);
    if (parsed.length !== parts.length || parsed.some((entry) => entry.operation !== 'EQ')) return null;
    if (new Set(parsed.map((entry) => entry.name)).size !== 1) return null;
    return parsed;
}

export function expandGroupMRQLFromParams(query, formData) {
    if (!query) return query;
    const expandName = formData.get('SearchParentsForName') || formData.get('SearchChildrenForName');
    const expandTags = formData.get('SearchParentsForTags') || formData.get('SearchChildrenForTags');
    if (!expandName && !expandTags) return query;
    const { filter, order } = splitOrderBy(query);
    const clauses = filter ? splitAnd(filter) : [];
    if (!clauses) return query;
    return clauses.map((clause) => {
        if (clause.trim().startsWith('(')) return clause;
        const match = clause.match(/^(name|tags)\s*(=|~)\s*(.+)$/);
        if (!match) return clause;
        const [, field, op, literal] = match;
        const expanded = [`${field} ${op} ${literal}`];
        if (field === 'name' && expandName) {
            if (formData.get('SearchParentsForName')) expanded.push(`parent.name ${op} ${literal}`);
            if (formData.get('SearchChildrenForName')) expanded.push(`children.name ${op} ${literal}`);
        } else if (field === 'tags' && expandTags) {
            if (formData.get('SearchParentsForTags')) expanded.push(`parent.tags ${op} ${literal}`);
            if (formData.get('SearchChildrenForTags')) expanded.push(`children.tags ${op} ${literal}`);
        }
        return expanded.length > 1 ? `(${expanded.join(' OR ')})` : clause;
    }).join(' AND ') + (order ? `${filter ? ' ' : ''}ORDER BY ${order}` : '');
}

export function expandResourceMRQLFromParams(query, formData) {
    if (!query || !formData.get('IncludeSubgroups')) return query;
    const { filter, order } = splitOrderBy(query);
    const clauses = filter ? splitAnd(filter) : [];
    if (!clauses) return query;
    return clauses.map((clause) => {
        if (clause.trim().startsWith('(')) return clause;
        const match = clause.match(/^owner\s*=\s*(.+)$/);
        if (!match) return clause;
        const literal = match[1].trim();
        const ancestorField = /^\d+$/.test(literal) ? 'ancestors.id' : 'ancestors.name';
        return `(owner = ${literal} OR ${ancestorField} = ${literal})`;
    }).join(' AND ') + (order ? `${filter ? ' ' : ''}ORDER BY ${order}` : '');
}

// Translate only expressions whose semantics are exactly available in the
// compact form. A false `compatible` result is deliberately conservative.
export function mrqlToFormValues(entity, query) {
    const reverse = new Map(Object.entries(FORM_FIELDS[entity] || {}).map(([name, spec]) => [spec.join('|'), name]));
    const values = new Map();
    const nameLookups = new Set();
    const metadata = [];
    const queryParts = splitOrderBy(query.trim());
    const sort = parseMRQLSort(entity, queryParts.order);
    if (!sort.compatible) return { compatible: false, values, nameLookups, metadata };
    if (sort.values.length) values.set('SortBy', sort.values);
    const trimmed = queryParts.filter;
    if (!trimmed) return { compatible: true, values, nameLookups, metadata };
    const clauses = splitAnd(trimmed);
    if (!clauses) return { compatible: false, values };
    for (const clause of clauses) {
        const metaEntries = parseMetadataClause(entity, clause);
        if (metaEntries) {
            metadata.push(...metaEntries);
            continue;
        }
        if (entity === 'group' && parseGroupExpansion(clause, values, nameLookups)) continue;
        if (entity === 'resource' && parseResourceOwnerExpansion(clause, values, nameLookups)) continue;
        if (entity === 'resource' && /^similarImages\s+IS\s+NOT\s+EMPTY$/i.test(clause)) {
            values.set('ShowWithSimilar', ['1']);
            continue;
        }
        if (entity === 'resource' && /^tags\s+IS\s+EMPTY$/i.test(clause)) {
            values.set('Untagged', ['1']);
            continue;
        }
        const match = clause.match(/^([a-zA-Z_][a-zA-Z0-9_.]*)\s*(!~|!=|>=|<=|=|~|>|<)\s*(.+)$/);
        if (!match) return { compatible: false, values };
        const [, field, op, literal] = match;
        let kind, value;
        if (op === '~') {
            const pattern = unquoteMRQL(literal.trim());
            value = pattern === null ? null : containsValueFromMRQL(pattern);
            if (value === null) return { compatible: false, values };
            kind = 'contains';
        } else if (/^-?\d+(?:\.\d+)?$/.test(literal.trim())) {
            value = literal.trim();
            kind = op === '=' ? 'number' : `${op}number`;
        } else if (/^(true|false)$/i.test(literal.trim())) {
            value = literal.trim().toLowerCase();
            kind = 'boolean';
        } else {
            value = unquoteMRQL(literal.trim());
            if (value === null) return { compatible: false, values };
            kind = op === '=' ? 'equals' : op;
            // The sidebar's date inputs hold a day, not a month, year or time.
            if ((op === '<' || op === '>=') && !/^\d{4}-\d{2}-\d{2}$/.test(value)) {
                return { compatible: false, values };
            }
        }
        if (entity === 'group' && field === 'name' && kind === 'equals') {
            values.set('Name', [exactGroupNameFormValue(value)]);
            continue;
        }
        let name = reverse.get(`${field}|${kind}`);
        if (!name && kind === 'number') name = reverse.get(`${field}|relation`);
        // Relation controls store IDs, but MRQL also accepts an exact related
        // entity name. Resolve that name through the autocompleter endpoint.
        if (!name && kind === 'equals') {
            name = reverse.get(`${field}|relation`);
            if (name) nameLookups.add(name);
        }
        if (name === 'Shared') {
            const selectsShared = (op === '=' && value === 'true') || (op === '!=' && value === 'false');
            if (!selectsShared) return { compatible: false, values, nameLookups, metadata };
            value = '1';
        }
        if (!name) return { compatible: false, values };
        values.set(name, [...(values.get(name) || []), String(value)]);
    }
    return { compatible: true, values, nameLookups, metadata };
}

// mrqlBar is the list-page MRQL filter bar (package 5). A plain <input> (not
// CodeMirror — the list pages are hot and must not pull the editor chunks) with
// server-driven autocomplete and validation in filter mode, wired as an ARIA
// combobox. Submitting navigates the surrounding list to ?mrql=<expr>.
export function mrqlBar({ entity = 'resource', value = '', error = '', namePrefix = '' } = {}) {
    const fallbackNamePrefix = entity === 'resource' ? String(namePrefix || '') : '';
    const initialNamePrefix = entity === 'resource'
        ? (fallbackNamePrefix || readNamePrefixFromLocation())
        : '';
    return {
        entity,
        query: value,
        // error holds the current inline validation message, seeded from the
        // server fail-closed banner and replaced by client-side validation.
        error,
        // Advice about a valid expression, from the same validation response.
        hints: [],
        _hintState: null,
        // Exact-case resource NamePrefix cannot be expressed in MRQL (whose
        // string predicates are case-insensitive and treat * / ? as wildcards).
        // Track it live so the MRQL editor handoff refuses to broaden the set.
        namePrefix: initialNamePrefix,
        _rawNamePrefix: initialNamePrefix,
        _initialNamePrefixInputValue: null,
        _namePrefixEdited: false,
        _onFormData: null,
        suggestions: [],
        _suggestionsFor: '', // the query the suggestions were fetched for
        selectedIndex: -1,
        open: false,
        _completeTimer: null,
        _validateTimer: null,
        _completeController: null,
        _completeRequestId: 0,
        _validateController: null,
        _validateRequestId: 0,
        _formSyncTimer: null,
        _liveRegion: null,
        filterForm: null,
        _formSyncAttached: false,
        _formSyncChecked: false,
        formCompatible: true,
        _formQuerySnapshot: '',
        _formMutationObserver: null,
        _applyingMRQL: false,

        syncRawNamePrefixFromElement() {
            if (this.entity !== 'resource' || this._namePrefixEdited) return;
            const fromEl = readRawNamePrefixFromElement(this.$el);
            if (fromEl !== null) {
                const resolved = fromEl || fallbackNamePrefix || readNamePrefixFromLocation();
                this._rawNamePrefix = resolved;
                this.namePrefix = resolved;
            }
        },

        init() {
            this.syncRawNamePrefixFromElement();
            this._liveRegion = createLiveRegion();
            this._hintState = createMRQLHints({
                currentText: () => splitOrderBy(this.query.trim()).filter,
                cursor: () => {
                    if (!this.$refs.input || document.activeElement !== this.$refs.input) return null;
                    return this.cursorPos() - (this.query.length - this.query.trimStart().length);
                },
                announce: (message) => this._liveRegion?.announce(message),
            });
            this.$nextTick(() => {
                this.initFormSync();
                // The page answered an expression from the address. Check it
                // once, so an empty list can say why.
                if (value && !this.error) this.validate();
            });
        },

        destroy() {
            this._liveRegion?.destroy();
            this.cancelCompletion();
            clearTimeout(this._validateTimer);
            this._validateController?.abort();
            this._validateRequestId++;
            clearTimeout(this._formSyncTimer);
            this._formMutationObserver?.disconnect();
            if (this.filterForm) {
                this.filterForm.removeEventListener('input', this._formChangeHandler);
                this.filterForm.removeEventListener('change', this._formChangeHandler);
                this.filterForm.removeEventListener('click', this._formChangeHandler);
                this.filterForm.removeEventListener('click', this._quickTagClickHandler);
                this.filterForm.removeEventListener('submit', this._formSubmitHandler);
                if (this._onFormData) {
                    this.filterForm.removeEventListener('formdata', this._onFormData);
                    this._onFormData = null;
                }
            }
        },

        onInput() {
            this.narrowSuggestions();
            this.scheduleComplete();
            this.scheduleValidate();
            clearTimeout(this._formSyncTimer);
            this._formSyncTimer = setTimeout(() => this.syncFormFromMRQL(), 550);
        },

        initFormSync() {
            this.syncRawNamePrefixFromElement();
            this._formSyncChecked = true;
            this.filterForm = typeof document !== 'undefined'
                ? document.querySelector(`form[aria-label="Filter ${this.entity}s"]`)
                : null;
            this._formSyncAttached = Boolean(this.filterForm);
            if (!this.filterForm) return;
            const namePrefixControl = this.entity === 'resource'
                ? this.filterForm.querySelector?.('[name="NamePrefix"]')
                : null;
            this._initialNamePrefixInputValue = namePrefixControl
                ? String(namePrefixControl.value ?? '')
                : null;
            this._namePrefixEdited = false;
            this.syncNamePrefixFromForm();
            // A filter the server applied but the sidebar cannot show arrives as
            // a nameless hidden input carrying its MRQL clause: notes' Shared=false
            // lists only unshared notes, and a "Shared Only" checkbox has no such
            // state (#240). It joins the query once. Having no name, it is never a
            // form value, so "Use form values" drops it like any MRQL-only filter.
            const carried = [...(this.filterForm.querySelectorAll?.('input[data-mrql-clause]') || [])]
                .map((input) => input.dataset.mrqlClause);
            this.query = withCarriedClauses(this.query, carried);
            this._formChangeHandler = (event) => {
                this.syncNamePrefixFromForm(event);
                if (this._applyingMRQL || !this.formCompatible) return;
                clearTimeout(this._formSyncTimer);
                this._formSyncTimer = setTimeout(() => this.syncMRQLFromForm(), 0);
            };
            this._quickTagClickHandler = (event) => this.onQuickTagClick(event);
            this.filterForm.addEventListener('click', this._quickTagClickHandler);
            this.filterForm.addEventListener('input', this._formChangeHandler);
            this.filterForm.addEventListener('change', this._formChangeHandler);
            this.filterForm.addEventListener('click', this._formChangeHandler);
            this._formSubmitHandler = (event) => {
                this.updateHiddenMRQL();
                // The canonical MRQL already contains these predicates. Keep
                // list-only controls (notably SortBy) and schema bootstrap
                // selectors, while avoiding duplicate legacy predicates.
                for (const name of this.synchronizedFormFields()) {
                    if (name === 'SortBy' ||
                        (SCHEMA_BOOTSTRAP_FORM_FIELDS[this.entity] || []).includes(name)) continue;
                    for (const control of this.filterForm.querySelectorAll(`[name="${CSS.escape(name)}"]`)) {
                        control.disabled = true;
                    }
                }
                for (const control of this.filterForm.querySelectorAll('[name="MetaQuery"], [name^="MetaQuery."]')) {
                    control.disabled = true;
                }
                // HTML GET form serialization normalizes lone LF/CR in FormData
                // entries to CRLF (per WHATWG HTML) and <input type="search">
                // strips CR/LF altogether. When an unedited resource NamePrefix
                // contains CR/LF or differs from the input's sanitized value,
                // serialize via URLSearchParams so exact raw bytes survive.
                if (this.entity === 'resource' && !this._namePrefixEdited && !event?.defaultPrevented) {
                    const control = this.filterForm.querySelector?.('[name="NamePrefix"]');
                    const rawPrefix = this.activeNamePrefix();
                    if (control && !control.disabled && rawPrefix !== '' &&
                        (/[\r\n]/.test(rawPrefix) || String(control.value ?? '') !== rawPrefix)) {
                        const submitter = event?.submitter || null;
                        const method = String(
                            submitter?.getAttribute?.('formmethod') ||
                            this.filterForm.getAttribute?.('method') ||
                            'get',
                        ).toLowerCase();
                        const target = String(
                            submitter?.getAttribute?.('formtarget') ||
                            this.filterForm.getAttribute?.('target') ||
                            '',
                        );
                        if (method === 'get' && (!target || target === '_self')) {
                            event?.preventDefault?.();
                            const fd = submitter
                                ? new FormData(this.filterForm, submitter)
                                : new FormData(this.filterForm);
                            const params = new URLSearchParams();
                            let replacedNamePrefix = false;
                            let seenCanonicalMrql = false;
                            for (const [key, val] of fd.entries()) {
                                if (typeof val !== 'string') continue;
                                const lowerKey = key.toLowerCase();
                                if (lowerKey === 'nameprefix') {
                                    if (!replacedNamePrefix) {
                                        deleteParamCaseInsensitive(params, 'NamePrefix');
                                        params.set('NamePrefix', rawPrefix);
                                        replacedNamePrefix = true;
                                    }
                                    continue;
                                }
                                if (lowerKey === 'mrql') {
                                    if (key === 'mrql') {
                                        deleteParamCaseInsensitive(params, 'mrql');
                                        if (val !== '') params.set('mrql', val);
                                        seenCanonicalMrql = true;
                                    } else if (!seenCanonicalMrql && val !== '') {
                                        deleteParamCaseInsensitive(params, 'mrql');
                                        params.set('mrql', val);
                                    }
                                    continue;
                                }
                                params.append(key, val);
                            }
                            if (!replacedNamePrefix) {
                                deleteParamCaseInsensitive(params, 'NamePrefix');
                                params.set('NamePrefix', rawPrefix);
                            }
                            const rawAction =
                                submitter?.getAttribute?.('formaction') ||
                                this.filterForm.getAttribute?.('action') ||
                                window.location.pathname ||
                                '/';
                            const baseHref = window.location.href || `http://localhost${window.location.pathname || '/'}`;
                            const nextUrl = new URL(rawAction, baseHref);
                            const qs = params.toString();
                            window.location.assign(nextUrl.pathname + (qs ? '?' + qs : '') + nextUrl.hash);
                        }
                    }
                }
            };
            this.filterForm.addEventListener('submit', this._formSubmitHandler);
            if (this.entity === 'resource') {
                this._onFormData = (event) => {
                    if (this._namePrefixEdited) return;
                    const control = this.filterForm?.querySelector?.('[name="NamePrefix"]');
                    if (!control || control.disabled) return;
                    const rawPrefix = this.activeNamePrefix();
                    if (rawPrefix === '') return;
                    const currentFormValue = event.formData?.get?.('NamePrefix');
                    if (currentFormValue !== rawPrefix) {
                        event.formData?.set?.('NamePrefix', rawPrefix);
                    }
                };
                this.filterForm.addEventListener('formdata', this._onFormData);
            }
            this._formMutationObserver = new MutationObserver(this._formChangeHandler);
            this._formMutationObserver.observe(this.filterForm, { childList: true, subtree: true });

            const relations = this.relationFormValues();
            if (!relations.compatible) {
                this.formCompatible = false;
                this.setFormDisabled(true);
                return;
            }
            const formQuery = formValuesToMRQL(
                this.entity, new FormData(this.filterForm), relations.values);
            this._formQuerySnapshot = formQuery;
            if (!formMetadataIsRepresentable(this.entity, new FormData(this.filterForm))) {
                this.query = withCarriedClauses(formQuery, carried);
                this.formCompatible = false;
                this.setFormDisabled(true);
                this.updateHiddenMRQL();
                return;
            }
            const explicitQuery = this.entity === 'group'
                ? expandGroupMRQLFromParams(this.query.trim(), new FormData(this.filterForm))
                : this.entity === 'resource'
                    ? expandResourceMRQLFromParams(this.query.trim(), new FormData(this.filterForm))
                    : this.query.trim();
            this.query = combineMRQL(explicitQuery, formQuery);
            if (this.query) {
                this.updateHiddenMRQL();
                this.syncFormFromMRQL();
            } else {
                this.updateHiddenMRQL();
                this.broadcastQuickTags();
            }
        },

        relationFormValues() {
            const values = new Map();
            if (!this.filterForm) return { compatible: true, values };
            for (const [name, [, kind]] of Object.entries(FORM_FIELDS[this.entity] || {})) {
                if (kind !== 'relation') continue;
                if (!this.filterForm.querySelector(`[name="${CSS.escape(name)}"]`)) continue;
                const selector = selectorRegistry.get(this.filterForm, name);
                // A rendered relation control without its scoped adapter cannot
                // be faithfully represented. Do not fall back to DOM/Alpine
                // inspection, which could read another form's selector.
                if (!selector) return { compatible: false, values: new Map() };
                const rawValues = selector.getRawValues();
                if (rawValues.some((item) =>
                    typeof item.Name !== 'string' || item.Name.trim() === '')) {
                    return { compatible: false, values: new Map() };
                }
                values.set(name, rawValues.map((item) => item.Name));
            }
            return { compatible: true, values };
        },

        onQuickTagClick(event) {
            const anchor = event.target.closest?.('[data-filter-tag-name]');
            if (!anchor || !this.filterForm?.contains(anchor)) return;
            event.preventDefault();
            if (!this.formCompatible) return;
            const name = anchor.dataset.filterTagName;
            this.query = toggleQuickTagInMRQL(this.entity, this.query.trim(), name);
            this.updateHiddenMRQL();
            // Quick tags are actions, not merely form edits: apply the new
            // canonical query immediately so the result list changes too.
            this.submit();
        },

        synchronizedFormFields() {
            return [
                ...Object.keys(FORM_FIELDS[this.entity] || {}),
                ...(AUXILIARY_FORM_FIELDS[this.entity] || []),
                'Untagged',
            ];
        },

        syncMetadataForm(metadata) {
            if (!this.filterForm || !window.Alpine?.$data) return;
            const freeRoot = [...this.filterForm.querySelectorAll('[x-data^="freeFields"]')]
                .find((root) => window.Alpine.$data(root).name === 'MetaQuery');
            if (freeRoot) {
                const data = window.Alpine.$data(freeRoot);
                const rows = metadataRowsForFreeForm(metadata);
                if (typeof data.setFields === 'function') {
                    data.setFields(rows);
                } else {
                    data.fields = rows;
                }
            }
            const schema = this.filterForm.querySelector('schema-search-mode');
            schema?.setMetaQueryEntries?.(metadata);
        },

        syncMRQLFromForm() {
            if (!this.filterForm || this._applyingMRQL) return;
            this.syncNamePrefixFromForm();
            const relations = this.relationFormValues();
            if (!relations.compatible || !formMetadataIsRepresentable(this.entity, new FormData(this.filterForm))) {
                this.formCompatible = false;
                this.setFormDisabled(true);
                return;
            }
            const query = formValuesToMRQL(
                this.entity, new FormData(this.filterForm), relations.values);
            this.query = query;
            this._formQuerySnapshot = query;
            this.updateHiddenMRQL();
            this.scheduleValidate();
            this.broadcastQuickTags();
        },

        broadcastQuickTags() {
            const relations = this.relationFormValues();
            if (!relations.compatible) return;
            const names = relations.values.get('tags') || [];
            window.dispatchEvent(new CustomEvent('mrql-tags-change', { detail: { names } }));
        },

        async syncFormFromMRQL() {
            if (!this.filterForm) return;
            const translated = mrqlToFormValues(this.entity, this.query);
            if (!translated.compatible) {
                this.formCompatible = false;
                this.setFormDisabled(true);
                return;
            }
            this.formCompatible = true;
            this.setFormDisabled(false);
            this._applyingMRQL = true;
            try {
                this.syncMetadataForm(translated.metadata || []);
                for (const name of this.synchronizedFormFields()) {
                    const controls = [...this.filterForm.querySelectorAll(`[name="${CSS.escape(name)}"]`)];
                    const isRelation = FORM_FIELDS[this.entity]?.[name]?.[1] === 'relation';
                    if (isRelation) {
                        const selector = selectorRegistry.get(this.filterForm, name);
                        if (!selector) {
                            this.formCompatible = false;
                            this.setFormDisabled(true);
                            return;
                        }
                        const rawValues = translated.values.get(name) || [];
                        if (translated.nameLookups.has(name)) {
                            const resolved = await selector.resolveExactLabels(rawValues, { silent: true });
                            if (!resolved) {
                                this.formCompatible = false;
                                this.setFormDisabled(true);
                                return;
                            }
                        } else {
                            // The adapter preserves existing hydrated values for
                            // matching IDs, avoiding schema-control resets.
                            selector.replaceByKeys(rawValues, { silent: true });
                        }
                        continue;
                    }
                    const sortRoot = controls[0]?.closest('[x-data^="multiSort"]') ||
                        (name === 'SortBy' ? this.filterForm.querySelector('[x-data^="multiSort"]') : null);
                    if (name === 'SortBy' && sortRoot && window.Alpine?.$data) {
                        const data = window.Alpine.$data(sortRoot);
                        const rawValues = translated.values.get(name) || [];
                        data.sortColumns = rawValues.length
                            ? rawValues.map((value) => data.parseSort(value))
                            : [{ column: '', direction: 'desc', metaKey: '' }];
                        continue;
                    }
                    for (const control of controls) {
                        if (control.type === 'checkbox') control.checked = translated.values.has(name);
                        else control.value = translated.values.get(name)?.[0] || '';
                    }
                }
                this._formQuerySnapshot = this.query.trim();
                this.updateHiddenMRQL();
            } catch (_) {
                this.formCompatible = false;
                this.setFormDisabled(true);
            } finally {
                this.$nextTick(() => {
                    this._applyingMRQL = false;
                    this.broadcastQuickTags();
                });
            }
        },

        setFormDisabled(disabled) {
            if (!this.filterForm) return;
            for (const control of this.filterForm.elements) {
                if (control.name === 'mrql') continue;
                control.disabled = disabled;
            }
            this.filterForm.inert = disabled;
            this.filterForm.setAttribute('aria-disabled', disabled ? 'true' : 'false');
        },

        useFormValues() {
            this.query = this._formQuerySnapshot;
            this.formCompatible = true;
            this.setFormDisabled(false);
            this.updateHiddenMRQL();
            this.scheduleValidate();
            // A failed async relation lookup may have partially updated earlier
            // controls. Re-apply the preserved canonical snapshot atomically.
            this.$nextTick(async () => {
                await this.syncFormFromMRQL();
                this.$refs.input?.focus();
            });
        },

        updateHiddenMRQL() {
            if (!this.filterForm) return;
            let hidden = this.filterForm.querySelector('input[type="hidden"][name="mrql"]');
            if (!hidden) {
                hidden = document.createElement('input');
                hidden.type = 'hidden';
                hidden.name = 'mrql';
                this.filterForm.appendChild(hidden);
            }
            hidden.value = splitOrderBy(this.query.trim()).filter;
        },

        scheduleComplete() {
            clearTimeout(this._completeTimer);
            this._completeController?.abort();
            this._completeTimer = setTimeout(() => this.fetchSuggestions(), 150);
        },

        scheduleValidate() {
            clearTimeout(this._validateTimer);
            this._validateController?.abort();
            this._validateTimer = setTimeout(() => this.validate(), 500);
        },

        refreshHints() {
            this.hints = this._hintState?.refresh() ?? [];
        },

        // descriptionIds names the messages under the input that describe it.
        descriptionIds(prefix) {
            const ids = [];
            if (this.error) ids.push(prefix + '-error');
            if (this.hints.length) ids.push(prefix + '-hints');
            return ids.join(' ') || null;
        },

        cursorPos() {
            return this.$refs.input ? this.$refs.input.selectionStart : this.query.length;
        },

        currentWord(cursor) {
            const m = this.query.slice(0, cursor).match(WORD_RE);
            return m ? m[0] : '';
        },

        async fetchSuggestions() {
            const cursor = this.cursorPos();
            const querySnapshot = this.query;
            this._completeController?.abort();
            const controller = new AbortController();
            const requestId = ++this._completeRequestId;
            this._completeController = controller;
            try {
                const resp = await fetch('/v1/mrql/complete', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ query: querySnapshot, cursor, entityType: this.entity, filter: true }),
                    signal: controller.signal,
                });
                if (requestId !== this._completeRequestId || controller.signal.aborted) return;
                if (!resp.ok) { this.closeSuggestions(); return; }
                const data = await resp.json();
                if (requestId !== this._completeRequestId || controller.signal.aborted || this.query !== querySnapshot) return;
                let sugg = data.suggestions || [];
                // Narrow to the token currently being typed (the server returns
                // the full candidate list; the client filters, as /mrql does).
                // Real names carry the range they replace and come matched.
                const word = this.currentWord(cursor);
                if (word) {
                    const lw = word.toLowerCase();
                    sugg = sugg.filter((s) => s.from !== undefined || s.value.toLowerCase().startsWith(lw));
                }
                this._suggestionsFor = querySnapshot;
                this.suggestions = sugg.slice(0, 20);
                this.open = this.suggestions.length > 0;
                this.selectedIndex = followsFinishedPart(sugg, word) ? -1 : this.firstChoice();
                if (this.open) {
                    this._liveRegion?.announce(
                        `${this.suggestions.length} suggestion${this.suggestions.length === 1 ? '' : 's'} available.`);
                }
            } catch (err) {
                if (err?.name !== 'AbortError' && requestId === this._completeRequestId) this.closeSuggestions();
            } finally {
                if (requestId === this._completeRequestId) this._completeController = null;
            }
        },

        async validate() {
            const query = splitOrderBy(this.query.trim()).filter;
            if (!query) {
                this._validateController?.abort();
                this.error = '';
                this.hints = this._hintState?.clear() ?? [];
                return;
            }
            this._validateController?.abort();
            const controller = new AbortController();
            const requestId = ++this._validateRequestId;
            this._validateController = controller;
            try {
                const resp = await fetch('/v1/mrql/validate', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ query, entityType: this.entity, filter: true }),
                    signal: controller.signal,
                });
                if (requestId !== this._validateRequestId || controller.signal.aborted) return;
                if (!resp.ok) return;
                const data = await resp.json();
                if (requestId !== this._validateRequestId || controller.signal.aborted) return;
                this.hints = (data.valid ? this._hintState?.receive(data.hints, query) : this._hintState?.clear()) ?? [];
                if (data.valid) {
                    this.error = '';
                } else if (data.errors && data.errors.length > 0) {
                    this.error = data.errors.map((e) => e.message || 'Invalid filter').join('; ');
                } else {
                    this.error = 'Invalid filter';
                }
            } catch (err) {
                if (err?.name !== 'AbortError') {
                    // Network error — leave the last known state untouched.
                }
            } finally {
                if (requestId === this._validateRequestId) this._validateController = null;
            }
        },

        // The suggestions were made for the query as it was. Until the next list
        // arrives, keep those that still fit the typed text and let their range
        // take it in, so that Enter never replaces something else.
        narrowSuggestions() {
            const previous = this._suggestionsFor;
            this._suggestionsFor = this.query;
            const range = this.suggestions[0];
            if (!range) return;
            if (range.from === undefined) {
                const cursor = this.cursorPos();
                const word = this.currentWord(cursor).toLowerCase();
                // Letters directly behind a number are its unit.
                const unit = /\d/.test(this.query[cursor - word.length - 1] ?? '');
                const kept = word && !unit ? this.suggestions.filter((s) => s.value.toLowerCase().startsWith(word)) : [];
                if (kept.length === 0) this.closeSuggestions();
                this.suggestions = kept;
                this.selectedIndex = this.firstChoice();
                return;
            }
            const { from } = range;
            const to = range.to + this.query.length - previous.length;
            const cursor = this.cursorPos();
            const sameStart = this.query.slice(0, from) === previous.slice(0, from);
            const text = (literal) => literal.replace(/^"/, '').toLowerCase();
            const written = this.query.slice(from, cursor);
            const typed = text(written);
            // The closing quote finishes the value, whatever names go on.
            const kept = sameStart && cursor >= from && to >= cursor && !closedLiteral(written)
                ? this.suggestions.filter((s) => text(s.value).startsWith(typed))
                : [];
            if (kept.length === 0) {
                this.closeSuggestions();
                return;
            }
            this.suggestions = kept.map((s) => ({ ...s, to }));
            this.selectedIndex = this.firstChoice();
        },

        // firstChoice is the option highlighted in a new list: the one that
        // stands in the query already, which Enter passes over, or the first.
        firstChoice() {
            if (!this.open) return -1;
            const { start, end } = this.replacedBy(this.suggestions[0]);
            return Math.max(0, writtenOption(this.suggestions, this.query.slice(start, end)));
        },

        // replacedBy is the part of the query that a suggestion replaces.
        replacedBy(s) {
            const cursor = this.cursorPos();
            return { start: s.from ?? cursor - this.currentWord(cursor).length, end: s.to ?? cursor };
        },

        navigateDown() {
            if (this.suggestions.length === 0) return;
            this.open = true;
            this.selectedIndex = (this.selectedIndex + 1) % this.suggestions.length;
            this.announceOption();
        },

        navigateUp() {
            if (this.suggestions.length === 0 || !this.open) return;
            this.selectedIndex = this.selectedIndex <= 0
                ? this.suggestions.length - 1
                : this.selectedIndex - 1;
            this.announceOption();
        },

        announceOption() {
            const s = this.suggestions[this.selectedIndex];
            if (s) {
                this._liveRegion?.announce(
                    `${s.value}${s.label ? ', ' + s.label : ''}, ${this.selectedIndex + 1} of ${this.suggestions.length}`);
            }
        },

        applySuggestion(i) {
            const s = this.suggestions[i];
            if (!s) return;
            const { start, end } = this.replacedBy(s);
            const text = insertText(s, this.query.slice(0, start));
            this.query = this.query.slice(0, start) + text + this.query.slice(end);
            this.dismissSuggestions();
            this.$nextTick(() => {
                const pos = start + text.length;
                if (this.$refs.input) {
                    this.$refs.input.focus();
                    this.$refs.input.setSelectionRange(pos, pos);
                }
                this.scheduleValidate();
            });
        },

        onEnter(e) {
            // This Enter ends an IME composition; the text is not final yet.
            if (e.isComposing) return;
            // With the suggestion popup open and an option highlighted, Enter
            // accepts it; otherwise, or when the option is what stands there
            // already, it falls through to submit the GET form.
            const s = this.open ? this.suggestions[this.selectedIndex] : undefined;
            if (!s) return;
            const { start, end } = this.replacedBy(s);
            if (s.value !== this.query.slice(start, end)) {
                e.preventDefault();
                this.applySuggestion(this.selectedIndex);
            }
        },

        // cancelCompletion drops a lookup that waits or runs: its answer would
        // open the list again over a choice, after Escape or after a blur.
        cancelCompletion() {
            clearTimeout(this._completeTimer);
            this._completeController?.abort();
            this._completeController = null;
            this._completeRequestId++;
        },

        dismissSuggestions() {
            this.cancelCompletion();
            this.closeSuggestions();
        },

        onBlur() {
            this.refreshHints();
            this.cancelCompletion();
            // Delay so a mousedown on an option registers before the list hides.
            setTimeout(() => this.closeSuggestions(), 150);
        },

        closeSuggestions() {
            this.open = false;
            this.selectedIndex = -1;
            this.suggestions = [];
        },

        hasSidebarFormSync() {
            if (this._formSyncChecked) return this._formSyncAttached;
            if (typeof document !== 'undefined' && typeof document.querySelector === 'function') {
                return Boolean(document.querySelector(`form[aria-label="Filter ${this.entity}s"]`));
            }
            const pathname = typeof window !== 'undefined' ? String(window.location?.pathname || '') : '';
            if (pathname === '/resources/simple') return false;
            return true;
        },

        // submit navigates the current list to ?mrql=<expr>, preserving every
        // existing sidebar parameter and resetting to page 1. Clearing the input
        // and submitting removes the parameter.
        submit() {
            const params = new URLSearchParams(window.location.search);
            const trimmed = this.query.trim();
            const queryParts = splitOrderBy(trimmed);
            const val = queryParts.filter;
            const translated = mrqlToFormValues(this.entity, trimmed);
            const sort = parseMRQLSort(this.entity, queryParts.order);
            const hasSidebarForm = this.hasSidebarFormSync();

            if (hasSidebarForm) {
                const schemaBootstrap = new Map(
                    (SCHEMA_BOOTSTRAP_FORM_FIELDS[this.entity] || [])
                        .map((name) => [name, translated.compatible && !translated.nameLookups.has(name)
                            ? (translated.values.get(name) || []).filter((value) => /^\d+$/.test(value))
                            : []]),
                );
                // MRQL is now the single filter source of truth. Remove sidebar
                // predicates so the same filter is not applied twice on navigation.
                for (const name of this.synchronizedFormFields()) params.delete(name);
                for (const name of [...params.keys()]) {
                    const lower = name.toLowerCase();
                    if (lower === 'metaquery' || lower.startsWith('metaquery.')) {
                        params.delete(name);
                    }
                }
                params.delete('Untagged');
                // The server needs these IDs to render the matching schema-driven
                // controls on the destination page. They mirror MRQL; they are not
                // an additional source of filter state.
                for (const [name, values] of schemaBootstrap) {
                    deleteParamCaseInsensitive(params, name);
                    for (const value of values) params.append(name, value);
                }
            } else if (trimmed !== '' && translated.compatible) {
                // Without an attached sidebar form (e.g. /resources/simple),
                // existing URL predicates were never imported into MRQL. Keep
                // untouched filters intact and only replace parameters that the
                // submitted MRQL expression explicitly specifies.
                const schemaBootstrapFields = SCHEMA_BOOTSTRAP_FORM_FIELDS[this.entity] || [];
                for (const [name, values] of translated.values) {
                    if (!values || values.length === 0 || name === 'SortBy') continue;
                    deleteParamCaseInsensitive(params, name);
                    if (schemaBootstrapFields.includes(name) && !translated.nameLookups.has(name)) {
                        for (const value of values.filter((v) => /^\d+$/.test(v))) {
                            params.append(name, value);
                        }
                    }
                }
                if (translated.metadata && translated.metadata.length > 0) {
                    for (const name of [...params.keys()]) {
                        const lower = name.toLowerCase();
                        if (lower === 'metaquery' || lower.startsWith('metaquery.')) {
                            params.delete(name);
                        }
                    }
                }
            }
            // Exact-case SortBy was already removed with synchronizedFormFields()
            // above when a sidebar form is attached (so clearing an imported
            // ORDER BY removes SortBy). Only replace case-variant sortBy params
            // when MRQL specifies an explicit ORDER BY, preserving unrepresented
            // legacy sortBy on untouched submits.
            if (sort.compatible && sort.values.length > 0) {
                deleteParamCaseInsensitive(params, 'SortBy');
                for (const value of sort.values) params.append('SortBy', value);
            }
            // NamePrefix is not representable in MRQL, so it composes via AND on
            // the server. <input type="search"> strips CR/LF characters from its
            // HTML value attribute, so keep the raw server/URL prefix until the
            // user explicitly edits the sidebar control.
            if (this.entity === 'resource') {
                const namePrefixControl = this.filterForm?.querySelector?.('[name="NamePrefix"]');
                const prefixValue = this.activeNamePrefix();
                if (namePrefixControl || prefixValue !== '') {
                    deleteParamCaseInsensitive(params, 'NamePrefix');
                    if (prefixValue !== '') params.set('NamePrefix', prefixValue);
                }
            }
            deleteParamCaseInsensitive(params, 'mrql');
            if (val) {
                params.set('mrql', val);
            }
            deleteParamCaseInsensitive(params, 'page');
            const qs = params.toString();
            window.location.assign(window.location.pathname + (qs ? '?' + qs : ''));
        },

        activeNamePrefix() {
            if (this.entity !== 'resource') return '';
            // Read reactive fields unconditionally so Alpine tracks changes.
            const tracked = this.namePrefix;
            if (this._namePrefixEdited) {
                const control = this.filterForm?.querySelector?.('[name="NamePrefix"]');
                return control ? String(control.value ?? '') : tracked;
            }
            const fromEl = readRawNamePrefixFromElement(this.$el);
            return fromEl || this._rawNamePrefix || tracked || readNamePrefixFromLocation();
        },

        syncNamePrefixFromForm(event) {
            if (this.entity !== 'resource' || !this.filterForm) return;
            const control = this.filterForm.querySelector?.('[name="NamePrefix"]');
            if (!control) return;
            const currentValue = String(control.value ?? '');
            if (!this._namePrefixEdited) {
                const isUserEditEvent = event?.type === 'input' || event?.type === 'change';
                const targetsControl = !event?.target || event.target === control || event.target === this.filterForm;
                if (!isUserEditEvent || !targetsControl) {
                    if (this._initialNamePrefixInputValue === null) {
                        this._initialNamePrefixInputValue = currentValue;
                    }
                    return;
                }
                const baseline = this._initialNamePrefixInputValue !== null
                    ? this._initialNamePrefixInputValue
                    : String(this._rawNamePrefix || this.namePrefix || '').replace(/[\r\n]/g, '');
                if (currentValue === baseline) return;
                this._namePrefixEdited = true;
            }
            this.namePrefix = currentValue;
        },

        editorLinkDisabled() {
            return this.activeNamePrefix() !== '';
        },

        editorLinkDisabledReason() {
            return this.editorLinkDisabled() ? NAME_PREFIX_EDITOR_DISABLED_REASON : '';
        },

        // editorLink graduates the current filter to the full /mrql editor by
        // wrapping it with the page's implied entity type. Returns null when
        // an active filter cannot be faithfully represented in MRQL (such as
        // exact-case NamePrefix) so the handoff cannot silently broaden the
        // result set.
        editorLink() {
            if (this.editorLinkDisabled()) return null;
            const queryParts = splitOrderBy(this.query.trim());
            const inner = (queryParts.filter
                ? `type = ${this.entity} AND (${queryParts.filter})`
                : `type = ${this.entity}`) + (queryParts.order ? ` ORDER BY ${queryParts.order}` : '');
            return '/mrql?q=' + encodeURIComponent(inner);
        },

        activeDescendant() {
            return this.open && this.selectedIndex >= 0
                ? `${this.$id('mrql-bar')}-opt-${this.selectedIndex}`
                : null;
        },
    };
}
