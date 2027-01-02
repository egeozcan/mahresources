// What the chat says about items of the library.

const PAGES = {
    group: '/group', note: '/note', resource: '/resource', tag: '/tag',
    category: '/category', resource_category: '/resourceCategory', note_type: '/noteType',
};
const KINDS = {
    group: 'Group', note: 'Note', resource: 'Resource', tag: 'Tag',
    category: 'Category', resource_category: 'Resource category', note_type: 'Note type',
};

export const pageOf = (item) => `${PAGES[item.type]}?id=${item.id}`;
export const kindOf = (item) => KINDS[item.type] || '';

const number = (n) => n.toLocaleString('en-US');

/** "1 group, 340 notes and 1,204 resources", or "nothing". */
export function countWords(counts) {
    const words = [['groups', 'group'], ['notes', 'note'], ['resources', 'resource']]
        .filter(([key]) => counts?.[key])
        .map(([key, one]) => `${number(counts[key])} ${counts[key] === 1 ? one : key}`);
    if (words.length < 2) return words[0] || 'nothing';
    return `${words.slice(0, -1).join(', ')} and ${words.at(-1)}`;
}

/** What becomes readable when a person adds an item (a row of the access preview). */
export function accessWords(row) {
    if (row.kind === 'group') return `The group and all that is in it: ${countWords(row.counts)}.`;
    if (row.kind === 'tag') return `All that has this tag: ${countWords(row.counts)}. Of a group only the group itself, not what is in it.`;
    return `This ${row.kind} alone.`;
}

export function linkedWords(row) {
    if (row.linkedTooMany) return 'Relations and references: these are more than a chat can take in.';
    if (countWords(row.linked) === 'nothing') return 'Relations and references: there are none now.';
    return `Relations and references too: ${countWords(row.linked)} more. Of these, only the items themselves.`;
}

/** "a.txt, 12 KB" */
export function fileSize(bytes) {
    if (bytes >= 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
    return `${Math.max(1, Math.round(bytes / 1024))} KB`;
}
