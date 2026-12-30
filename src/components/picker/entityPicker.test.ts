import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { registerEntityPickerStore } from './entityPicker.js';

interface FilterStore {
    config: unknown;
    openField: (options: unknown, opener: unknown) => void;
    destroy: () => void;
    filterValues: Record<string, unknown>;
    loadResults: () => void;
    applyFilterChange: (key: string, multiple: boolean, change: unknown) => void;
    setFilter: (key: string, value: unknown) => void;
}

function option(id: number, name: string) {
    return { key: id, label: name, raw: { ID: id, Name: name } };
}

function createStore(): FilterStore {
    let store: FilterStore | null = null;
    registerEntityPickerStore({
        store: (_name: string, value?: FilterStore) => {
            if (value) store = value;
            return store;
        },
    }, { debounceMs: 0, source: {
        search: async () => ({ items: [], page: 1, hasNext: false, styles: [], warnings: [] }),
        resolve: async () => [],
    } });
    const created = store as FilterStore | null;
    if (!created) throw new Error('entityPicker store was not registered');
    created.openField({ browse: { entity: 'group', multiple: true, parameters: () => ({}), excludedKeys: () => [] }, existing: [], onConfirm: () => true }, null);
    created.loadResults = vi.fn();
    return created;
}

describe('entity picker filter changes', () => {
    let store: FilterStore;

    beforeEach(() => {
        store = createStore();
    });

    afterEach(() => store.destroy());

    test('a single-value filter takes the replacement selection in one reload', () => {
        store.applyFilterChange('group', false, {
            previous: [option(1, 'Alpha')],
            current: [option(2, 'Beta')],
            removed: [option(1, 'Alpha')],
            added: [option(2, 'Beta')],
            reason: 'select',
        });

        expect(store.filterValues).toEqual({ group: 2 });
        expect(store.loadResults).toHaveBeenCalledTimes(1);
    });

    test('clearing a single-value filter removes the key', () => {
        store.setFilter('group', 5);
        store.applyFilterChange('group', false, {
            previous: [option(5, 'Alpha')],
            current: [],
            removed: [option(5, 'Alpha')],
            added: [],
            reason: 'remove',
        });

        expect(store.filterValues).toEqual({});
    });

    test('a multi-value filter accumulates additions and drops removals', () => {
        store.applyFilterChange('tags', true, {
            previous: [],
            current: [option(1, 'Alpha')],
            removed: [],
            added: [option(1, 'Alpha')],
            reason: 'select',
        });
        store.applyFilterChange('tags', true, {
            previous: [option(1, 'Alpha')],
            current: [option(1, 'Alpha'), option(2, 'Beta')],
            removed: [],
            added: [option(2, 'Beta')],
            reason: 'select',
        });
        expect(store.filterValues).toEqual({ tags: [1, 2] });

        store.applyFilterChange('tags', true, {
            previous: [option(1, 'Alpha'), option(2, 'Beta')],
            current: [option(2, 'Beta')],
            removed: [option(1, 'Alpha')],
            added: [],
            reason: 'remove',
        });
        expect(store.filterValues).toEqual({ tags: [2] });
    });
});

// How mahAgent.pickResources asks: a limit, and word when it is over, confirmed or not.
describe('entity picker opened for its ids', () => {
    async function pick(steps: (store: any) => Promise<void> | void) {
        let store: any = null;
        const values = [1, 2, 3].map((ID) => ({ ID, Name: `r${ID}` }));
        registerEntityPickerStore({
            store: (_name: string, value?: unknown) => (value ? (store = value) : store),
        }, { debounceMs: 0, source: {
            search: async () => ({ items: values.map((value) => ({ value, html: '' })), page: 1, hasNext: false, styles: [], warnings: [] }),
            resolve: async ({ ids }: { ids: number[] }) => values.filter(({ ID }) => ids.includes(ID)),
        } });
        const heard: unknown[] = [];
        store.open({
            entityType: 'resource', maximum: 2,
            onConfirm: (ids: number[]) => { heard.push(ids); }, onClose: () => { heard.push('closed'); },
        });
        await new Promise((resolve) => setTimeout(resolve, 5));
        await steps(store);
        store.destroy();
        return heard;
    }

    test('takes no more than the maximum, and closes once with the ids', async () => {
        const heard = await pick(async (store) => {
            for (const id of [1, 2, 3]) store.toggleSelection(id);
            expect(store.selectionCount).toBe(2);
            await store.confirm();
        });
        expect(heard).toEqual([[1, 2], 'closed']);
    });

    test('closes without ids when it is cancelled', async () => {
        expect(await pick((store) => store.close())).toEqual(['closed']);
    });
});
