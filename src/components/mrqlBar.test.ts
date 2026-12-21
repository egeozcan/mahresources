import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { selectorRegistry } from '../selector/selectorRegistry';
import {
    expandGroupMRQLFromParams,
    expandResourceMRQLFromParams,
    formValuesToMRQL,
    formMetadataIsRepresentable,
    metadataRowsForFreeForm,
    toggleQuickTagInMRQL,
    mrqlToFormValues,
    mrqlBar,
} from './mrqlBar.js';

describe('MRQL list form synchronization', () => {
    beforeEach(() => {
        vi.stubGlobal('CSS', { escape: (value: string) => value });
        vi.stubGlobal('window', {
            Alpine: {
                $data: vi.fn(() => {
                    throw new Error('MRQL selector reads must not inspect Alpine state');
                }),
            },
        });
    });

    afterEach(() => {
        vi.unstubAllGlobals();
    });

    test('reads relation names from the selector scoped to the active filter form', () => {
        const tagsControl = (selector: string) => selector.includes('tags') ? {} : null;
        const firstForm = {
            querySelector: vi.fn(tagsControl),
        } as unknown as HTMLFormElement;
        const secondForm = {
            querySelector: vi.fn(tagsControl),
        } as unknown as HTMLFormElement;
        const first = selectorRegistry.register(firstForm, 'tags', {
            getRawValues: () => [{ ID: 1, Name: 'First form tag' }],
            replaceRawValues: vi.fn(),
            replaceByKeys: vi.fn(),
            resolveExactLabels: vi.fn(),
        });
        const second = selectorRegistry.register(secondForm, 'tags', {
            getRawValues: () => [{ ID: 2, Name: 'Second form tag' }],
            replaceRawValues: vi.fn(),
            replaceByKeys: vi.fn(),
            resolveExactLabels: vi.fn(),
        });
        const bar = mrqlBar({ entity: 'resource' });

        bar.filterForm = firstForm;
        expect(bar.relationFormValues()).toEqual({
            compatible: true,
            values: new Map([['tags', ['First form tag']]]),
        });

        bar.filterForm = secondForm;
        expect(bar.relationFormValues()).toEqual({
            compatible: true,
            values: new Map([['tags', ['Second form tag']]]),
        });

        first();
        second();
    });

    test('fails closed when any selected relation value lacks a usable label', () => {
        const form = {
            querySelector: vi.fn((selector: string) => selector.includes('tags') ? {} : null),
        } as unknown as HTMLFormElement;
        const unregister = selectorRegistry.register(form, 'tags', {
            getRawValues: () => [
                { ID: 1, Name: 'Usable tag' },
                { ID: 2 },
                { ID: 3, Name: '   ' },
            ],
            replaceRawValues: vi.fn(),
            replaceByKeys: vi.fn(),
            resolveExactLabels: vi.fn(),
        });
        const bar = mrqlBar({ entity: 'resource' });
        bar.filterForm = form;

        expect(bar.relationFormValues()).toEqual({
            compatible: false,
            values: new Map(),
        });
        unregister();
    });

    test('fails closed when a rendered relation selector is not registered', () => {
        const form = {
            querySelector: vi.fn(() => ({})),
        } as unknown as HTMLFormElement;
        const bar = mrqlBar({ entity: 'resource' });
        bar.filterForm = form;

        expect(bar.relationFormValues()).toEqual({
            compatible: false,
            values: new Map(),
        });
    });

    test('writes identifier relation filters through the scoped selector registry', async () => {
        const control = {} as HTMLInputElement;
        const form = {
            querySelectorAll: vi.fn((selector: string) => selector === '[name="tags"]' ? [control] : []),
            querySelector: vi.fn(() => null),
            elements: [],
        } as unknown as HTMLFormElement;
        const replaceByKeys = vi.fn();
        const unregister = selectorRegistry.register(form, 'tags', {
            getRawValues: () => [{ ID: 1, Name: 'Hydrated tag', MetaSchema: 'preserve me' }],
            replaceRawValues: vi.fn(),
            replaceByKeys,
            resolveExactLabels: vi.fn(),
        });
        const bar = mrqlBar({ entity: 'resource', value: 'tags = 2' });
        Object.assign(bar, {
            filterForm: form,
            $nextTick: (callback: () => void) => callback(),
            syncMetadataForm: vi.fn(),
            setFormDisabled: vi.fn(),
            updateHiddenMRQL: vi.fn(),
            broadcastQuickTags: vi.fn(),
        });

        await bar.syncFormFromMRQL();

        expect(replaceByKeys).toHaveBeenCalledOnce();
        expect(replaceByKeys).toHaveBeenCalledWith(['2'], { silent: true });
        unregister();
    });

    test('resolves name relation filters through the scoped selector registry', async () => {
        const control = {} as HTMLInputElement;
        const form = {
            querySelectorAll: vi.fn((selector: string) => selector === '[name="tags"]' ? [control] : []),
            querySelector: vi.fn(() => null),
            elements: [],
        } as unknown as HTMLFormElement;
        const resolveExactLabels = vi.fn(async () => true);
        const unregister = selectorRegistry.register(form, 'tags', {
            getRawValues: () => [],
            replaceRawValues: vi.fn(),
            replaceByKeys: vi.fn(),
            resolveExactLabels,
        });
        const bar = mrqlBar({ entity: 'resource', value: 'tags = "Holiday"' });
        Object.assign(bar, {
            filterForm: form,
            $nextTick: (callback: () => void) => callback(),
            syncMetadataForm: vi.fn(),
            setFormDisabled: vi.fn(),
            updateHiddenMRQL: vi.fn(),
            broadcastQuickTags: vi.fn(),
        });

        await bar.syncFormFromMRQL();

        expect(resolveExactLabels).toHaveBeenCalledOnce();
        expect(resolveExactLabels).toHaveBeenCalledWith(['Holiday'], { silent: true });
        unregister();
    });

    test('fails closed when a selector cannot resolve every MRQL relation name', async () => {
        const control = {} as HTMLInputElement;
        const form = {
            querySelectorAll: vi.fn((selector: string) => selector === '[name="tags"]' ? [control] : []),
            querySelector: vi.fn(() => null),
            elements: [],
        } as unknown as HTMLFormElement;
        const unregister = selectorRegistry.register(form, 'tags', {
            getRawValues: () => [],
            replaceRawValues: vi.fn(),
            replaceByKeys: vi.fn(),
            resolveExactLabels: vi.fn(async () => false),
        });
        const setFormDisabled = vi.fn();
        const bar = mrqlBar({ entity: 'resource', value: 'tags = "missing"' });
        Object.assign(bar, {
            filterForm: form,
            $nextTick: (callback: () => void) => callback(),
            syncMetadataForm: vi.fn(),
            setFormDisabled,
            updateHiddenMRQL: vi.fn(),
            broadcastQuickTags: vi.fn(),
        });

        await bar.syncFormFromMRQL();

        expect(bar.formCompatible).toBe(false);
        expect(setFormDisabled).toHaveBeenCalledWith(true);
        unregister();
    });

    test('turns resource form values into canonical MRQL', () => {
        const values = new FormData();
        values.set('Name', 'summer "trip"');
        values.append('tags', '12');
        values.append('tags', '19');
        values.set('MinWidth', '800');

        const relations = new Map([['tags', ['vacation', 'favorite']]]);
        expect(formValuesToMRQL('resource', values, relations)).toBe(
            'name ~ "*summer \\"trip\\"*" AND width >= 800 AND tags = "vacation" AND tags = "favorite"',
        );
    });

    test('round-trips the resource original-location form field', () => {
        const values = new FormData();
        values.set('OriginalLocation', '/archive/2026');
        const query = formValuesToMRQL('resource', values);
        expect(query).toBe('originalLocation ~ "*/archive/2026*"');
        expect(mrqlToFormValues('resource', query).values.get('OriginalLocation'))
            .toEqual(['/archive/2026']);
    });

    test('round-trips note schedule dates and shared-only toggle', () => {
        const values = new FormData();
        values.set('StartDateAfter', '2026-07-01');
        values.set('StartDateBefore', '2026-07-31');
        values.set('EndDateAfter', '2026-08-01');
        values.set('EndDateBefore', '2026-08-31');
        values.set('Shared', '1');
        const query = formValuesToMRQL('note', values);
        expect(query).toBe(
            'startDate <= "2026-07-31" AND startDate >= "2026-07-01" AND ' +
            'endDate <= "2026-08-31" AND endDate >= "2026-08-01" AND shared = true',
        );
        const translated = mrqlToFormValues('note', query);
        expect(translated.compatible).toBe(true);
        expect(translated.values.get('StartDateBefore')).toEqual(['2026-07-31']);
        expect(translated.values.get('StartDateAfter')).toEqual(['2026-07-01']);
        expect(translated.values.get('EndDateBefore')).toEqual(['2026-08-31']);
        expect(translated.values.get('EndDateAfter')).toEqual(['2026-08-01']);
        expect(translated.values.get('Shared')).toEqual(['1']);
        expect(mrqlToFormValues('note', 'shared = false').compatible).toBe(false);
    });

    test('deduplicates repeated schema-bootstrap predicates', () => {
        const noteValues = new FormData();
        noteValues.append('NoteTypeId', '4');
        noteValues.append('NoteTypeId', '4');
        expect(formValuesToMRQL('note', noteValues)).toBe('noteType = 4');

        const groupValues = new FormData();
        groupValues.append('categories', '7');
        groupValues.append('categories', '7');
        expect(formValuesToMRQL('group', groupValues)).toBe('category = 7');
    });

    test('translates the canonical subset back to form values', () => {
        const result = mrqlToFormValues(
            'note',
            'name ~ "*meeting*" AND noteType = 4 AND owner = 9',
        );

        expect(result.compatible).toBe(true);
        expect(result.values.get('Name')).toEqual(['meeting']);
        expect(result.values.get('NoteTypeId')).toEqual(['4']);
        expect(result.values.get('ownerId')).toEqual(['9']);
    });

    test('marks exact relation names for ID resolution by the form', () => {
        const result = mrqlToFormValues('resource', 'tags = "vacation"');
        expect(result.compatible).toBe(true);
        expect(result.values.get('tags')).toEqual(['vacation']);
        expect(result.nameLookups.has('tags')).toBe(true);
    });

    test('quotes relation names even when the name is numeric', () => {
        const values = new FormData();
        values.set('tags', '42');
        expect(formValuesToMRQL('resource', values, new Map([['tags', ['2026']]])))
            .toBe('tags = "2026"');
    });

    test('quick tags merge into live MRQL and toggle back out', () => {
        const added = toggleQuickTagInMRQL('group', 'description ~ "*photos*"', 'vacation');
        expect(added).toBe('description ~ "*photos*" AND tags = "vacation"');
        expect(toggleQuickTagInMRQL('group', added, 'vacation'))
            .toBe('description ~ "*photos*"');
        expect(toggleQuickTagInMRQL(
            'group',
            '(tags = "vacation" OR parent.tags = "vacation" OR children.tags = "vacation") ORDER BY name ASC',
            'vacation',
        )).toBe('ORDER BY name ASC');
    });

    test('represents group parent and child search switches in MRQL', () => {
        const values = new FormData();
        values.set('Name', 'alp');
        values.set('SearchParentsForName', '1');
        values.set('SearchChildrenForName', '1');
        values.set('tags', '2');
        values.set('SearchParentsForTags', '1');
        values.set('SearchChildrenForTags', '1');

        expect(formValuesToMRQL('group', values, new Map([['tags', ['vacation']]]))).toBe(
            '(name ~ "*alp*" OR parent.name ~ "*alp*" OR children.name ~ "*alp*") AND ' +
            '(tags = "vacation" OR parent.tags = "vacation" OR children.tags = "vacation")',
        );
    });

    test('preserves quoted group names as exact matches when searching children', () => {
        const values = new FormData();
        values.set('Name', '"sincerelyvitam"');
        values.set('SearchChildrenForName', '1');

        const query = formValuesToMRQL('group', values);
        expect(query).toBe(
            '(name = "sincerelyvitam" OR children.name = "sincerelyvitam")',
        );

        const translated = mrqlToFormValues('group', query);
        expect(translated.compatible).toBe(true);
        expect(translated.values.get('Name')).toEqual(['"sincerelyvitam"']);
        expect(translated.values.get('SearchChildrenForName')).toEqual(['1']);
    });

    test('round-trips a quoted exact group name without hierarchy switches', () => {
        const values = new FormData();
        values.set('Name', '"say \\"hello\\""');

        const query = formValuesToMRQL('group', values);
        expect(query).toBe('name = "say \\"hello\\""');
        expect(mrqlToFormValues('group', query).values.get('Name'))
            .toEqual(['"say \\"hello\\""']);
    });

    test('translates expanded group searches back to their switches', () => {
        const result = mrqlToFormValues(
            'group',
            '(name ~ "*alp*" OR parent.name ~ "*alp*" OR children.name ~ "*alp*") AND ' +
            '(tags = "vacation" OR parent.tags = "vacation" OR children.tags = "vacation")',
        );

        expect(result.compatible).toBe(true);
        expect(result.values.get('Name')).toEqual(['alp']);
        expect(result.values.get('tags')).toEqual(['vacation']);
        expect(result.values.get('SearchParentsForName')).toEqual(['1']);
        expect(result.values.get('SearchChildrenForName')).toEqual(['1']);
        expect(result.values.get('SearchParentsForTags')).toEqual(['1']);
        expect(result.values.get('SearchChildrenForTags')).toEqual(['1']);
    });

    test('absorbs legacy hierarchy URL switches into an existing MRQL filter', () => {
        const values = new FormData();
        values.set('SearchParentsForName', '1');
        values.set('SearchChildrenForName', '1');
        values.set('SearchParentsForTags', '1');
        values.set('SearchChildrenForTags', '1');

        expect(expandGroupMRQLFromParams(
            'name ~ "*alp*" AND tags = "vacation" AND tags = "favorite" AND tags = "work"',
            values,
        )).toBe(
            '(name ~ "*alp*" OR parent.name ~ "*alp*" OR children.name ~ "*alp*") AND ' +
            '(tags = "vacation" OR parent.tags = "vacation" OR children.tags = "vacation") AND ' +
            '(tags = "favorite" OR parent.tags = "favorite" OR children.tags = "favorite") AND ' +
            '(tags = "work" OR parent.tags = "work" OR children.tags = "work")',
        );
    });

    test('represents every resource toggle in MRQL', () => {
        const values = new FormData();
        values.set('ownerId', '4');
        values.set('IncludeSubgroups', '1');
        values.set('ShowWithSimilar', '1');
        values.set('Untagged', '1');

        expect(formValuesToMRQL('resource', values, new Map([['ownerId', ['Alpine Trip']]]))).toBe(
            '(owner = "Alpine Trip" OR ancestors.name = "Alpine Trip") AND ' +
            'tags IS EMPTY AND similarImages IS NOT EMPTY',
        );
    });

    test('translates every resource toggle back to the form', () => {
        const result = mrqlToFormValues(
            'resource',
            '(owner = "Alpine Trip" OR ancestors.name = "Alpine Trip") AND ' +
            'tags IS EMPTY AND similarImages IS NOT EMPTY',
        );
        expect(result.compatible).toBe(true);
        expect(result.values.get('ownerId')).toEqual(['Alpine Trip']);
        expect(result.values.get('IncludeSubgroups')).toEqual(['1']);
        expect(result.values.get('Untagged')).toEqual(['1']);
        expect(result.values.get('ShowWithSimilar')).toEqual(['1']);
    });

    test('absorbs a legacy IncludeSubgroups URL switch into owner MRQL', () => {
        const values = new FormData();
        values.set('IncludeSubgroups', '1');
        expect(expandResourceMRQLFromParams('name ~ "*lake*" AND owner = "Alpine Trip"', values)).toBe(
            'name ~ "*lake*" AND (owner = "Alpine Trip" OR ancestors.name = "Alpine Trip")',
        );
    });

    test('reflects standard and metadata sorts in MRQL', () => {
        const values = new FormData();
        values.set('Name', 'lake');
        values.append('SortBy', 'created_at desc');
        values.append('SortBy', "meta->>'rating' asc");
        expect(formValuesToMRQL('resource', values)).toBe(
            'name ~ "*lake*" ORDER BY created DESC, meta.rating ASC',
        );
    });

    test('translates MRQL ordering back to list sort values', () => {
        const result = mrqlToFormValues(
            'resource', 'name ~ "*lake*" ORDER BY fileSize DESC, updated ASC',
        );
        expect(result.compatible).toBe(true);
        expect(result.values.get('SortBy')).toEqual(['file_size desc', 'updated_at asc']);
        expect(result.values.get('Name')).toEqual(['lake']);
    });

    test('supports a sort-only MRQL representation', () => {
        const result = mrqlToFormValues('resource', 'ORDER BY created DESC');
        expect(result.compatible).toBe(true);
        expect(result.values.get('SortBy')).toEqual(['created_at desc']);
    });

    test('reflects free-field and schema metadata in canonical MRQL', () => {
        const values = new FormData();
        values.append('MetaQuery.0', 'keo:EQ:"meo"');
        values.append('MetaQuery.1', 'rating:GE:4');
        values.append('MetaQuery', 'archived:EQ:true');
        values.append('MetaQuery', 'caption:NL:"draft"');

        expect(formValuesToMRQL('group', values)).toBe(
            'meta.keo = "meo" AND meta.rating >= 4 AND ' +
            'meta.archived = true AND meta.caption !~ "*draft*"',
        );
    });

    test('preserves same-key metadata EQ values as an OR group', () => {
        const values = new FormData();
        values.append('MetaQuery', 'status:EQ:"new"');
        values.append('MetaQuery', 'status:EQ:"done"');

        const query = formValuesToMRQL('resource', values);
        expect(query).toBe('(meta.status = "new" OR meta.status = "done")');
        expect(mrqlToFormValues('resource', query).metadata).toEqual([
            { name: 'status', operation: 'EQ', value: 'new' },
            { name: 'status', operation: 'EQ', value: 'done' },
        ]);
    });

    test('translates MRQL metadata predicates back to form rows', () => {
        const result = mrqlToFormValues(
            'resource',
            'meta.keo = "meo" AND meta.rating >= 4 AND meta.caption !~ "*draft*" AND meta.archived = true',
        );
        expect(result.compatible).toBe(true);
        expect(result.metadata).toEqual([
            { name: 'keo', operation: 'EQ', value: 'meo' },
            { name: 'rating', operation: 'GE', value: 4 },
            { name: 'caption', operation: 'NL', value: 'draft' },
            { name: 'archived', operation: 'EQ', value: true },
        ]);
    });

    test('round-trips parent and child group metadata scopes', () => {
        const values = new FormData();
        values.append('MetaQuery.0', 'parent.region:EQ:"eu"');
        values.append('MetaQuery.1', 'child.priority:GT:2');
        const query = formValuesToMRQL('group', values);
        expect(query).toBe('parent.meta.region = "eu" AND children.meta.priority > 2');
        expect(mrqlToFormValues('group', query).metadata).toEqual([
            { name: 'parent.region', operation: 'EQ', value: 'eu' },
            { name: 'child.priority', operation: 'GT', value: 2 },
        ]);
    });

    test('round-trips null metadata values', () => {
        const values = new FormData();
        values.append('MetaQuery', 'reviewed:EQ:null');
        values.append('MetaQuery', 'deleted:NE:null');
        const query = formValuesToMRQL('note', values);
        expect(query).toBe('meta.reviewed IS NULL AND meta.deleted IS NOT NULL');
        expect(mrqlToFormValues('note', query).metadata).toEqual([
            { name: 'reviewed', operation: 'EQ', value: null },
            { name: 'deleted', operation: 'NE', value: null },
        ]);
    });

    test('keeps null metadata as an editable free-field literal', () => {
        expect(metadataRowsForFreeForm([
            { name: 'missing', operation: 'EQ', value: null },
            { name: 'flag', operation: 'EQ', value: false },
        ])).toEqual([
            { name: 'missing', operation: 'EQ', value: 'null' },
            { name: 'flag', operation: 'EQ', value: 'false' },
        ]);
        expect(metadataRowsForFreeForm([
            { name: 'zero', operation: 'EQ', value: 0 },
            { name: 'code', operation: 'EQ', value: '007' },
        ])).toEqual([
            { name: 'zero', operation: 'EQ', value: '0' },
            { name: 'code', operation: 'EQ', value: '"007"' },
        ]);
    });

    test('rejects metadata form keys MRQL cannot encode', () => {
        const values = new FormData();
        values.append('MetaQuery.0', 'project status:EQ:"active"');
        expect(formMetadataIsRepresentable('group', values)).toBe(false);
        values.set('MetaQuery.0', 'project_status:EQ:"active"');
        expect(formMetadataIsRepresentable('group', values)).toBe(true);
    });

    test('rejects richer MRQL instead of partially changing the form', () => {
        expect(mrqlToFormValues('resource', 'name = "exact"').compatible).toBe(false);
        expect(mrqlToFormValues('resource', 'name ~ "*a*" OR tags = "x"').compatible).toBe(false);
        expect(mrqlToFormValues('resource', 'descendants.category = "Archive"').compatible).toBe(false);
    });

    test('round-trips the untagged resource toggle', () => {
        const values = new FormData();
        values.set('Untagged', '1');
        const query = formValuesToMRQL('resource', values);
        expect(query).toBe('tags IS EMPTY');
        expect(mrqlToFormValues('resource', query).values.get('Untagged')).toEqual(['1']);
    });
});

describe('MRQL editor handoff and NamePrefix handling', () => {
    const NativeFormData = globalThis.FormData;
    const mountedBars: Array<ReturnType<typeof mrqlBar>> = [];

    function mountResourceFilterForm(
        bar: ReturnType<typeof mrqlBar>,
        initialNamePrefixInputValue: string,
    ) {
        const namePrefixControl = {
            name: 'NamePrefix',
            value: initialNamePrefixInputValue,
        } as HTMLInputElement;
        const otherControl = {
            name: 'Name',
            value: '',
        } as HTMLInputElement;
        let hiddenMrql: { type: string; name: string; value: string } | null = null;
        const listeners = new Map<string, Array<(event: unknown) => void>>();
        let mutationCallback: ((mutations: unknown[]) => void) | null = null;

        const form = {
            elements: [namePrefixControl, otherControl],
            querySelector: vi.fn((selector: string) => {
                if (selector === '[name="NamePrefix"]') return namePrefixControl;
                if (selector === 'input[type="hidden"][name="mrql"]') return hiddenMrql;
                return null;
            }),
            querySelectorAll: vi.fn(() => []),
            addEventListener: vi.fn((type: string, handler: (event: unknown) => void) => {
                const list = listeners.get(type) || [];
                list.push(handler);
                listeners.set(type, list);
            }),
            removeEventListener: vi.fn((type: string, handler: (event: unknown) => void) => {
                const list = listeners.get(type) || [];
                listeners.set(type, list.filter((fn) => fn !== handler));
            }),
            appendChild: vi.fn((node: { type: string; name: string; value: string }) => {
                if (node.name === 'mrql') hiddenMrql = node;
                return node;
            }),
            setAttribute: vi.fn(),
        } as unknown as HTMLFormElement;

        vi.stubGlobal('document', {
            querySelector: vi.fn((selector: string) => (
                selector === 'form[aria-label="Filter resources"]' ? form : null
            )),
            createElement: vi.fn(() => ({ type: '', name: '', value: '' })),
        });
        vi.stubGlobal('MutationObserver', class {
            constructor(cb: (mutations: unknown[]) => void) {
                mutationCallback = cb;
            }
            observe() {}
            disconnect() {}
        });
        vi.stubGlobal('FormData', class extends NativeFormData {
            constructor(source?: HTMLFormElement) {
                super();
                if (source?.elements) {
                    for (const el of source.elements as unknown as Array<{ name?: string; value?: string; disabled?: boolean }>) {
                        if (el.name && !el.disabled && el.value !== undefined && el.value !== '') {
                            this.append(el.name, el.value);
                        }
                    }
                }
            }
        });
        (window as unknown as { dispatchEvent: ReturnType<typeof vi.fn> }).dispatchEvent = vi.fn();
        (bar as unknown as { $nextTick: (cb: () => void) => void }).$nextTick = (cb) => cb();

        bar.initFormSync();
        mountedBars.push(bar);

        return {
            form,
            namePrefixControl,
            otherControl,
            dispatch(type: string, target: unknown = namePrefixControl) {
                for (const handler of listeners.get(type) || []) {
                    handler({ type, target });
                }
            },
            triggerMutation() {
                mutationCallback?.([]);
            },
        };
    }

    beforeEach(() => {
        vi.stubGlobal('CSS', { escape: (value: string) => value });
        vi.stubGlobal('window', {
            location: {
                pathname: '/resources',
                search: '',
                assign: vi.fn(),
            },
            dispatchEvent: vi.fn(),
        });
    });

    afterEach(() => {
        while (mountedBars.length > 0) {
            mountedBars.pop()?.destroy();
        }
        vi.unstubAllGlobals();
    });

    test('emits normal editorLink when NamePrefix is empty', () => {
        const bar = mrqlBar({ entity: 'resource', value: '' });
        expect(bar.editorLinkDisabled()).toBe(false);
        expect(bar.editorLinkDisabledReason()).toBe('');
        expect(bar.editorLink()).toBe('/mrql?q=' + encodeURIComponent('type = resource'));

        bar.query = 'tags = "vacation"';
        expect(bar.editorLink()).toBe(
            '/mrql?q=' + encodeURIComponent('type = resource AND (tags = "vacation")'),
        );
    });

    test('disables editorLink when NamePrefix is active from initial options', () => {
        const bar = mrqlBar({ entity: 'resource', value: '', namePrefix: '/foo/bar/' });
        expect(bar.editorLinkDisabled()).toBe(true);
        expect(bar.editorLink()).toBeNull();
        expect(bar.editorLinkDisabledReason()).toContain('Name prefix');

        bar.query = 'tags = "vacation"';
        expect(bar.editorLinkDisabled()).toBe(true);
        expect(bar.editorLink()).toBeNull();
    });

    test('disables editorLink when NamePrefix is active in the URL (any casing)', () => {
        window.location.search = '?NamePrefix=%2Ffoo%2Fbar%2F';
        const exactCase = mrqlBar({ entity: 'resource' });
        expect(exactCase.editorLinkDisabled()).toBe(true);
        expect(exactCase.editorLink()).toBeNull();
        expect(exactCase.editorLinkDisabledReason()).toContain('Name prefix');

        window.location.search = '?nameprefix=%2Ffoo%2Fbar%2F';
        const lowerCase = mrqlBar({ entity: 'resource' });
        expect(lowerCase.editorLinkDisabled()).toBe(true);
        expect(lowerCase.editorLink()).toBeNull();
    });

    test('treats whitespace-only NamePrefix as active without trimming', () => {
        const bar = mrqlBar({ entity: 'resource', namePrefix: ' ' });
        expect(bar.editorLinkDisabled()).toBe(true);
        expect(bar.editorLink()).toBeNull();
    });

    test('re-enables editorLink when NamePrefix is cleared in the sidebar form and disables again when entered', () => {
        window.location.search = '?NamePrefix=%2Ffoo%2Fbar%2F';
        const bar = mrqlBar({ entity: 'resource', value: 'tags = "vacation"', namePrefix: '/foo/bar/' });
        const { namePrefixControl, dispatch } = mountResourceFilterForm(bar, '/foo/bar/');

        expect(bar.editorLinkDisabled()).toBe(true);
        expect(bar.editorLink()).toBeNull();

        // Clearing the sidebar NamePrefix input re-enables the MRQL editor handoff.
        namePrefixControl.value = '';
        dispatch('input', namePrefixControl);
        expect(bar.namePrefix).toBe('');
        expect(bar.editorLinkDisabled()).toBe(false);
        expect(bar.editorLinkDisabledReason()).toBe('');
        expect(bar.editorLink()).toBe(
            '/mrql?q=' + encodeURIComponent('type = resource AND (tags = "vacation")'),
        );

        // Entering a NamePrefix again immediately disables the handoff.
        namePrefixControl.value = '/archive/';
        dispatch('input', namePrefixControl);
        expect(bar.namePrefix).toBe('/archive/');
        expect(bar.editorLinkDisabled()).toBe(true);
        expect(bar.editorLink()).toBeNull();
    });

    test('preserves raw newline NamePrefix when mounted input strips it to empty string', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?NamePrefix=%0A';
        window.location.assign = assign;

        // Simulates <input type="search" name="NamePrefix" value="\n"> normalized to "" by the browser.
        const bar = mrqlBar({ entity: 'resource', value: '', namePrefix: '\n' });
        const { namePrefixControl, otherControl, dispatch, triggerMutation } = mountResourceFilterForm(bar, '');

        expect(bar.namePrefix).toBe('\n');
        expect(bar.editorLinkDisabled()).toBe(true);
        expect(bar.editorLink()).toBeNull();

        // Unrelated form activity or unchanged events must not overwrite the raw prefix.
        triggerMutation();
        dispatch('click', otherControl);
        otherControl.value = 'report';
        dispatch('input', otherControl);
        dispatch('change', namePrefixControl);
        bar.syncMRQLFromForm();
        expect(bar.namePrefix).toBe('\n');
        expect(bar.editorLinkDisabled()).toBe(true);
        expect(bar.editorLink()).toBeNull();

        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const target = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(target.searchParams.get('NamePrefix')).toBe('\n');
        expect(assign.mock.calls[0][0]).toContain('NamePrefix=%0A');
        expect(target.searchParams.get('mrql')).toBe('name ~ "*report*"');
    });

    test('preserves trailing newline in NamePrefix on submit without shortening to browser-normalized input value', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?NamePrefix=%2Ffoo%2Fbar%2F%0A';
        window.location.assign = assign;

        // Simulates <input type="search" name="NamePrefix" value="/foo/bar/\n"> normalized to "/foo/bar/".
        const bar = mrqlBar({ entity: 'resource', value: 'width >= 800', namePrefix: '/foo/bar/\n' });
        mountResourceFilterForm(bar, '/foo/bar/');

        expect(bar.namePrefix).toBe('/foo/bar/\n');
        expect(bar.editorLinkDisabled()).toBe(true);
        expect(bar.editorLink()).toBeNull();

        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const target = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(target.searchParams.get('NamePrefix')).toBe('/foo/bar/\n');
        expect(target.searchParams.get('mrql')).toBe('width >= 800');
    });

    test('updates NamePrefix and re-enables editorLink after a genuine user edit on a newline-normalized input', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?NamePrefix=%2Ffoo%2Fbar%2F%0A';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: 'tags = "vacation"', namePrefix: '/foo/bar/\n' });
        const { namePrefixControl, dispatch } = mountResourceFilterForm(bar, '/foo/bar/');

        // Genuine user clear via input event overrides the initial raw prefix.
        namePrefixControl.value = '';
        dispatch('input', namePrefixControl);
        expect(bar.namePrefix).toBe('');
        expect(bar.editorLinkDisabled()).toBe(false);
        expect(bar.editorLink()).toBe(
            '/mrql?q=' + encodeURIComponent('type = resource AND (tags = "vacation")'),
        );

        bar.submit();
        const clearedTarget = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(clearedTarget.searchParams.has('NamePrefix')).toBe(false);

        // Once edited, typing a new value (even matching the initial normalized string) is authoritative.
        assign.mockClear();
        namePrefixControl.value = '/foo/bar/';
        dispatch('input', namePrefixControl);
        expect(bar.namePrefix).toBe('/foo/bar/');
        expect(bar.editorLinkDisabled()).toBe(true);
        expect(bar.editorLink()).toBeNull();

        bar.submit();
        const editedTarget = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(editedTarget.searchParams.get('NamePrefix')).toBe('/foo/bar/');

        // Starting from ?NamePrefix=%0A (initial input ""), typing then clearing re-enables editorLink.
        window.location.search = '?NamePrefix=%0A';
        const nlBar = mrqlBar({ entity: 'resource', value: '', namePrefix: '\n' });
        const nlForm = mountResourceFilterForm(nlBar, '');
        expect(nlBar.editorLinkDisabled()).toBe(true);

        nlForm.namePrefixControl.value = '/docs/';
        nlForm.dispatch('input', nlForm.namePrefixControl);
        expect(nlBar.namePrefix).toBe('/docs/');
        expect(nlBar.editorLinkDisabled()).toBe(true);

        nlForm.namePrefixControl.value = '';
        nlForm.dispatch('input', nlForm.namePrefixControl);
        expect(nlBar.namePrefix).toBe('');
        expect(nlBar.editorLinkDisabled()).toBe(false);
        expect(nlBar.editorLink()).toBe('/mrql?q=' + encodeURIComponent('type = resource'));
    });

    test('does not disable editorLink for non-resource entities', () => {
        window.location.search = '?NamePrefix=%2Ffoo%2F';
        const noteBar = mrqlBar({ entity: 'note' });
        expect(noteBar.editorLinkDisabled()).toBe(false);
        expect(noteBar.editorLink()).toBe('/mrql?q=' + encodeURIComponent('type = note'));

        const groupBar = mrqlBar({ entity: 'group' });
        expect(groupBar.editorLinkDisabled()).toBe(false);
        expect(groupBar.editorLink()).toBe('/mrql?q=' + encodeURIComponent('type = group'));
    });

    test('submit preserves active NamePrefix in URL params while stripping synchronized fields', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?NamePrefix=%2Ffoo%2Fbar%2F&Name=old&page=3';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: 'tags = "vacation"', namePrefix: '/foo/bar/' });
        mountResourceFilterForm(bar, '/foo/bar/');
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const target = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(target.pathname).toBe('/resources');
        expect(target.searchParams.get('NamePrefix')).toBe('/foo/bar/');
        expect(target.searchParams.get('mrql')).toBe('tags = "vacation"');
        expect(target.searchParams.has('Name')).toBe(false);
        expect(target.searchParams.has('page')).toBe(false);
    });

    test('submit preserves NamePrefix from URL even without a mounted filterForm', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?NamePrefix=%2Ffoo%2Fbar%2F';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: 'width >= 800' });
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const target = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(target.searchParams.get('NamePrefix')).toBe('/foo/bar/');
        expect(target.searchParams.get('mrql')).toBe('width >= 800');
    });

    test('submit reflects sidebar NamePrefix edits and clearing', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?nameprefix=%2Ffoo%2Fbar%2F&mrql=tags+%3D+%22old%22';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: 'tags = "new"', namePrefix: '/foo/bar/' });
        const { namePrefixControl, dispatch } = mountResourceFilterForm(bar, '/foo/bar/');

        namePrefixControl.value = '';
        dispatch('input', namePrefixControl);
        bar.submit();

        const clearedTarget = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(clearedTarget.searchParams.has('NamePrefix')).toBe(false);
        expect(clearedTarget.searchParams.has('nameprefix')).toBe(false);
        expect(clearedTarget.searchParams.get('mrql')).toBe('tags = "new"');

        // Clearing MRQL while NamePrefix is set keeps NamePrefix and removes mrql.
        assign.mockClear();
        window.location.search = '?mrql=tags+%3D+%22new%22';
        namePrefixControl.value = '/foo/baz/';
        dispatch('input', namePrefixControl);
        bar.query = '';
        bar.submit();

        const keptTarget = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(keptTarget.searchParams.get('NamePrefix')).toBe('/foo/baz/');
        expect(keptTarget.searchParams.has('mrql')).toBe(false);
    });
});
