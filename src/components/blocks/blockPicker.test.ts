import { describe, it, expect } from 'vitest';
import { readFileSync } from 'fs';
import { resolve, dirname } from 'path';
import { fileURLToPath } from 'url';
import {
  pickerItems,
  rankBlockTypes,
  buildPickerGroups,
  flattenPickerGroups,
  pickerStatusText,
  matchRank,
} from './blockPicker.js';

const __dirname = dirname(fileURLToPath(import.meta.url));

// What the server sends for the built-ins (no label: the editor formats the type)
// and for the block types of the bundled and e2e test plugins, in the server's order
// (alphabetical by type).
const labels: Record<string, string> = {
  app: 'App',
  calendar: 'Calendar',
  divider: 'Divider',
  gallery: 'Gallery',
  heading: 'Heading',
  references: 'References',
  spreadsheet: 'Spreadsheet',
  table: 'Table',
  text: 'Text',
  todos: 'Todos',
  'plugin:test-blocks:counter': 'Counter',
  'plugin:test-blocks:restricted': 'Restricted Block',
  'plugin:project-management:subtasks': 'Subtasks',
  'plugin:project-management:dependencies': 'Dependencies',
  'plugin:project-management:time-log': 'Time log',
  'plugin:project-management:acceptance-criteria': 'Acceptance criteria',
  'plugin:project-management:status-update': 'Status update',
  'plugin:example-blocks:counter': 'Counter',
};
const pluginTypes = Object.keys(labels).filter((t) => t.startsWith('plugin:'));
const serverTypes = [
  ...['app', 'calendar', 'divider', 'gallery', 'heading', 'references', 'spreadsheet', 'table', 'text', 'todos'].map((type) => ({ type })),
  ...pluginTypes.map((type) => ({
    type,
    plugin: true,
    icon: 'P',
    description: type.includes('subtasks') ? 'A checklist of up to 100 subtask rows.' : 'A plugin block',
  })),
];
const items = pickerItems(serverTypes, (type: string) => labels[type]);
const order = (query: string) => rankBlockTypes(items, query).map((i) => i.type);

describe('rankBlockTypes', () => {
  it('puts Heading first for "h" with the test plugins loaded', () => {
    expect(order('h')[0]).toBe('heading');
  });

  it('ranks "hea" and "tab" onto Heading and Table', () => {
    expect(order('hea')).toEqual(['heading']);
    expect(order('tab')[0]).toBe('table');
  });

  it('ranks a label prefix before a word prefix, a substring, the type name and the description', () => {
    const things = [
      { type: 'zdesc', label: 'Zed', description: 'has a needle inside' },
      { type: 'needle-type', label: 'Other', description: '' },
      { type: 'a', label: 'Haystack needle', description: '' },
      { type: 'b', label: 'Aneedle', description: '' },
      { type: 'c', label: 'Needle', description: '' },
    ];
    expect(rankBlockTypes(things, 'needle').map((i) => i.type)).toEqual(['c', 'a', 'b', 'needle-type', 'zdesc']);
    expect(things.map((i) => matchRank(i, 'needle'))).toEqual([4, 3, 1, 2, 0]);
  });

  it('puts To-dos first for "to" and ties keep catalog order for "list"', () => {
    expect(order('to')[0]).toBe('todos');
    const list = order('list');
    expect(list.slice(0, 2)).toEqual(['text', 'todos']);
    expect(list).toContain('plugin:project-management:subtasks');
  });

  it('matches nothing for "img" and everything for an empty query', () => {
    expect(order('img')).toEqual([]);
    expect(order('')).toHaveLength(items.length);
    expect(order('   ')).toHaveLength(items.length);
  });

  it('is case-insensitive', () => {
    expect(order('HEAD')[0]).toBe('heading');
  });
});

describe('pickerItems and buildPickerGroups', () => {
  it('lists built-ins in catalog order, then plugin types in the order given', () => {
    expect(items.map((i) => i.type).slice(0, 10)).toEqual([
      'text', 'heading', 'todos', 'divider', 'gallery', 'references', 'table', 'spreadsheet', 'calendar', 'app',
    ]);
    expect(items.slice(10).map((i) => i.type)).toEqual(pluginTypes);
  });

  it('groups with headings, descriptions and icons, hiding empty groups', () => {
    const groups = buildPickerGroups(items, '');
    expect(groups.map((g) => g.label)).toEqual(['Write', 'Media & links', 'Data', 'Build', 'Plugins']);
    expect(groups[0].items.map((i) => i.type)).toEqual(['text', 'heading', 'todos', 'divider']);
    for (const item of flattenPickerGroups(groups).filter((i) => !i.type.includes(':'))) {
      expect(item.description, item.type).not.toBe('');
      expect(item.iconPath, item.type).not.toBe('');
    }
    const plugin = flattenPickerGroups(groups).find((i) => i.type === 'plugin:test-blocks:counter')!;
    expect(plugin.icon).toBe('P');
    expect(plugin.group).toBe('plugins');
    expect(buildPickerGroups(items, 'hea').map((g) => g.label)).toEqual(['Write']);
  });

  it('indexes the flat list in the order the groups draw it', () => {
    const flat = flattenPickerGroups(buildPickerGroups(items, ''));
    expect(flat.map((i) => i.index)).toEqual(flat.map((_, i) => i));
  });

  it('orders the groups by their best match so the first option drawn is the best', () => {
    const groups = buildPickerGroups(items, 'tab');
    expect(flattenPickerGroups(groups)[0].type).toBe('table');
    expect(groups[0].label).toBe('Data');
  });

  it('never adds a type the server did not list', () => {
    const only = pickerItems([{ type: 'text' }, { type: 'divider' }], (t: string) => labels[t]);
    expect(flattenPickerGroups(buildPickerGroups(only, '')).map((i) => i.type)).toEqual(['text', 'divider']);
  });

  it('puts an unknown non-plugin type under Plugins rather than dropping it', () => {
    const odd = pickerItems([{ type: 'brand-new' }], () => 'Brand new');
    expect(flattenPickerGroups(buildPickerGroups(odd, '')).map((i) => i.type)).toEqual(['brand-new']);
  });
});

describe('pickerStatusText', () => {
  it('counts the matches and names a query with none', () => {
    expect(pickerStatusText(10, '')).toBe('10 block types');
    expect(pickerStatusText(1, 'h')).toBe('1 block type');
    expect(pickerStatusText(0, ' zzz ')).toBe('No block type matches \u201czzz\u201d');
  });
});

describe('the picker module', () => {
  it('imports nothing from the main chunk', () => {
    const src = readFileSync(resolve(__dirname, './blockPicker.js'), 'utf-8');
    const imports = [...src.matchAll(/^import .* from '(.*)';/gm)].map((m) => m[1]);
    expect(imports).toEqual(['./blockCatalog.json']);
  });
});
