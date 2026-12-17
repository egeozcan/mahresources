// src/components/blocks/blockPicker.js
// The insert picker's data: which block types it lists, in which groups, and in
// what order for a query (docs/plans/2026-12-17-note-editing-ux.md, section 2,
// "Picker"). Pure functions with no imports from the main chunk, so a vitest
// can drive them directly.
import catalog from './blockCatalog.json';

export const PICKER_GROUPS = [
  { id: 'write', label: 'Write' },
  { id: 'media', label: 'Media & links' },
  { id: 'data', label: 'Data' },
  { id: 'build', label: 'Build' },
  { id: 'plugins', label: 'Plugins' },
];

const CATALOG_INDEX = new Map(catalog.map((entry, i) => [entry.type, i]));
const CATALOG = new Map(catalog.map((entry) => [entry.type, entry]));

/**
 * The picker's items for the block types a note may add. The catalog only
 * decorates: it never adds a type to the list. Built-in types take their group,
 * description and icon path from it (the label stays the editor's own, from
 * getBlockTypeLabel); plugin types keep the label, icon and description the
 * server sent. Built-ins come first in catalog order, then other types in the
 * order given, so ties in a ranking read as the catalog does.
 */
export function pickerItems(types, labelOf) {
  const items = types.map((bt, order) => {
    const entry = CATALOG.get(bt.type);
    return {
      type: bt.type,
      label: labelOf(bt.type),
      description: (entry ? entry.description : bt.description) || '',
      iconPath: entry ? entry.icon : '',
      icon: entry ? '' : (bt.icon || ''),
      group: entry ? entry.group : 'plugins',
      order,
    };
  });
  items.sort((a, b) => {
    const ai = CATALOG_INDEX.has(a.type) ? CATALOG_INDEX.get(a.type) : Infinity;
    const bi = CATALOG_INDEX.has(b.type) ? CATALOG_INDEX.get(b.type) : Infinity;
    if (ai !== bi) return ai < bi ? -1 : 1;
    return a.order - b.order;
  });
  return items;
}

const words = (text) => text.toLowerCase().split(/[^a-z0-9]+/).filter(Boolean);

/**
 * How well an item matches a query, lower is better, null for no match: the label
 * starts with it (0), a word in the label does (1), the label contains it (2), the
 * type name does (3), the description does (4). Case-insensitive.
 */
export function matchRank(item, query) {
  const q = query.trim().toLowerCase();
  if (q === '') return 0;
  const label = item.label.toLowerCase();
  if (label.startsWith(q)) return 0;
  if (words(item.label).some((w) => w.startsWith(q))) return 1;
  if (label.includes(q)) return 2;
  if (String(item.type).toLowerCase().includes(q)) return 3;
  if ((item.description || '').toLowerCase().includes(q)) return 4;
  return null;
}

/** The items matching a query, best first; ties keep the order given. */
export function rankBlockTypes(items, query) {
  const ranked = [];
  items.forEach((item, i) => {
    const rank = matchRank(item, query);
    if (rank !== null) ranked.push({ item, rank, i });
  });
  ranked.sort((a, b) => a.rank - b.rank || a.i - b.i);
  return ranked.map((r) => r.item);
}

/**
 * The groups the picker draws for a query, each with its matching items, a group
 * with none left out. With no query the groups and their items are in catalog
 * order; with one, each group's items are best first and the groups are ordered by
 * their best item, so the first option drawn is the best match. Every item
 * carries its `index` in the flat list the arrow keys walk.
 */
export function buildPickerGroups(items, query) {
  const ranked = rankBlockTypes(items, query);
  const searching = query.trim() !== '';
  const groups = PICKER_GROUPS.map((group, gi) => {
    const mine = ranked.filter((item) => item.group === group.id);
    return { ...group, gi, items: mine, best: mine.length ? ranked.indexOf(mine[0]) : Infinity };
  }).filter((group) => group.items.length > 0);
  if (searching) groups.sort((a, b) => a.best - b.best || a.gi - b.gi);
  let index = 0;
  return groups.map(({ id, label, items: mine }) => ({
    id,
    label,
    items: mine.map((item) => ({ ...item, index: index++ })),
  }));
}

/** The flat list of options in the order the picker draws them. */
export function flattenPickerGroups(groups) {
  return groups.flatMap((group) => group.items);
}

/** What the picker's status line says: the matches, or that there are none. */
export function pickerStatusText(count, query) {
  if (count === 0) return `No block type matches \u201c${query.trim()}\u201d`;
  return count === 1 ? '1 block type' : `${count} block types`;
}
