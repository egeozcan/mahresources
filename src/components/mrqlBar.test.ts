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
    withCarriedClauses,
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

    // Issue #239: a sidebar contains filter is a literal substring, so MRQL
    // wildcards in it are escaped and edge whitespace is kept.
    test('round-trips literal contains values with wildcards and edge whitespace', () => {
        for (const [raw, expected] of [
            ['*.jpg', 'name ~ "*\\\\*.jpg*"'],
            [' a.jpg ', 'name ~ "* a.jpg *"'],
            [' ', 'name ~ "* *"'],
            ['a?b\\c', 'name ~ "*a\\\\?b\\\\\\\\c*"'],
        ]) {
            const values = new FormData();
            values.set('Name', raw);
            const query = formValuesToMRQL('resource', values);
            expect(query).toBe(expected);
            const translated = mrqlToFormValues('resource', query);
            expect(translated.compatible).toBe(true);
            expect(translated.values.get('Name')).toEqual([raw]);
        }

        const group = new FormData();
        group.set('Name', '*.jpg');
        group.set('SearchParentsForName', '1');
        const groupQuery = formValuesToMRQL('group', group);
        expect(groupQuery).toBe('(name ~ "*\\\\*.jpg*" OR parent.name ~ "*\\\\*.jpg*")');
        expect(mrqlToFormValues('group', groupQuery).values.get('Name')).toEqual(['*.jpg']);
        expect(mrqlToFormValues('group', 'name ~ "*\\\\*.jpg*"').values.get('Name')).toEqual(['*.jpg']);
    });

    test('leaves a scope condition to MRQL, because no form field means a subtree', () => {
        for (const query of ['scope = "Work"', 'scope != 5', 'tags = "a" AND scope IN ("Work", "Home")']) {
            expect(mrqlToFormValues('resource', query).compatible).toBe(false);
        }
    });

    test('rejects contains patterns that are not a literal substring', () => {
        expect(mrqlToFormValues('resource', 'name ~ "*foo*bar*"').compatible).toBe(false);
        expect(mrqlToFormValues('resource', 'name ~ "*fo?o*"').compatible).toBe(false);
        expect(mrqlToFormValues('resource', 'name ~ "*foo\\\\*"').compatible).toBe(false);
        expect(mrqlToFormValues('group', '(name ~ "*a*b*" OR parent.name ~ "*a*b*")').compatible).toBe(false);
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
            'startDate < "2026-07-31" AND startDate >= "2026-07-01" AND ' +
            'endDate < "2026-08-31" AND endDate >= "2026-08-01" AND shared = true',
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

    test('a "before" date leaves its own day out, as the sidebar does', () => {
        for (const entity of ['resource', 'group']) {
            const values = new FormData();
            values.set('CreatedBefore', '2026-07-14');
            expect(formValuesToMRQL(entity, values)).toBe('created < "2026-07-14"');
            expect(mrqlToFormValues(entity, 'created < "2026-07-14"').values.get('CreatedBefore')).toEqual(['2026-07-14']);
        }
        // The sidebar has no field for these.
        for (const query of [
            'created <= "2026-07-14"', 'created > "2026-07-14"', 'created = "2026-07-14"',
            'created < "2026-07"', 'created >= "2026"', 'created >= "2026-07-14T10:00"',
            'created >= TODAY()', 'created < +7d',
        ]) {
            expect(mrqlToFormValues('resource', query).compatible, query).toBe(false);
        }
        expect(mrqlToFormValues('note', 'endDate < "2026-07-14" AND startDate >= "2026-07-01"').compatible).toBe(true);
    });

    // Issue #240: /notes?Shared=false lists only unshared notes, which the
    // "Shared Only" checkbox cannot show, so the page carries the clause to
    // the bar. It must bind to the whole query, as the server applies it.
    test('ANDs carried clauses onto the whole query', () => {
        const carried = ['shared = false'];
        expect(withCarriedClauses('name ~ "*a*"', [])).toBe('name ~ "*a*"');
        expect(withCarriedClauses('', carried)).toBe('shared = false');
        expect(withCarriedClauses('name ~ "*a*" AND tags = 1', carried))
            .toBe('name ~ "*a*" AND tags = 1 AND shared = false');
        expect(withCarriedClauses('name = "a" OR name = "b"', carried))
            .toBe('(name = "a" OR name = "b") AND shared = false');
        expect(withCarriedClauses('(name = "a" OR name = "b")', carried))
            .toBe('(name = "a" OR name = "b") AND shared = false');
        expect(withCarriedClauses('name = "a" OR name = "b" ORDER BY name ASC', carried))
            .toBe('(name = "a" OR name = "b") AND shared = false ORDER BY name ASC');
        expect(withCarriedClauses('ORDER BY name ASC', carried))
            .toBe('shared = false ORDER BY name ASC');
        // #245: the lexer reads OR without surrounding whitespace too.
        expect(withCarriedClauses('name = "a" OR(name = "b")', carried))
            .toBe('(name = "a" OR(name = "b")) AND shared = false');
        // Unbalanced input is wrapped too, so the server reports it as invalid
        // rather than the clause attaching to part of it.
        expect(withCarriedClauses('(name = "a"', carried)).toBe('((name = "a") AND shared = false');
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

    // MRQL's AND binds tighter than OR (#245): a filter with a top-level OR is
    // one AND operand, so nothing may be joined to or split out of it bare.
    test('a quick tag keeps a top-level OR filter grouped', () => {
        const added = toggleQuickTagInMRQL('resource', 'meta.rating = 1 OR meta.rating = 2', 'vacation');
        expect(added).toBe('(meta.rating = 1 OR meta.rating = 2) AND tags = "vacation"');
        expect(toggleQuickTagInMRQL('resource', added, 'vacation'))
            .toBe('(meta.rating = 1 OR meta.rating = 2)');
    });

    test('a quick tag still removes a bare top-level OR tag expansion', () => {
        expect(toggleQuickTagInMRQL(
            'group', 'tags = "vacation" OR parent.tags = "vacation" ORDER BY name ASC', 'vacation',
        )).toBe('ORDER BY name ASC');
    });

    test('does not read a tag out of one OR branch as a filter on the whole query', () => {
        // Parses as meta.rating = 1 OR (meta.rating = 2 AND tags = "vacation").
        expect(mrqlToFormValues(
            'resource', 'meta.rating = 1 OR meta.rating = 2 AND tags = "vacation"',
        ).compatible).toBe(false);
        // Control: the same OR on its own is still a representable metadata group.
        const pure = mrqlToFormValues('resource', 'meta.rating = 1 OR meta.rating = 2');
        expect(pure.compatible).toBe(true);
        expect(pure.metadata).toEqual([
            { name: 'rating', operation: 'EQ', value: 1 },
            { name: 'rating', operation: 'EQ', value: 2 },
        ]);
    });

    test('groups an OR the lexer reads without surrounding whitespace', () => {
        const values = new FormData();
        values.set('IncludeSubgroups', '1');
        expect(expandResourceMRQLFromParams('owner = 1 AND tags = "a" OR(tags = "b")', values))
            .toBe('(owner = 1 AND tags = "a" OR(tags = "b"))');
        // Controls: "or" inside a word, a dotted path or a string is no operator.
        expect(expandResourceMRQLFromParams(
            'owner = 1 AND meta.order = "x OR y" AND meta.orbit = 2 AND oracle = 3', values,
        )).toBe('(owner = 1 OR ancestors.id = 1) AND meta.order = "x OR y" AND meta.orbit = 2 AND oracle = 3');
    });

    // #257: the lexer reads AND as a whole word, so it needs no whitespace.
    test('splits an AND the lexer reads without surrounding whitespace', () => {
        const values = new FormData();
        values.set('IncludeSubgroups', '1');
        expect(expandResourceMRQLFromParams('owner = 5 AND(width > 1)', values))
            .toBe('(owner = 5 OR ancestors.id = 5) AND (width > 1)');
        expect(expandResourceMRQLFromParams('name = "x"AND owner = 5', values))
            .toBe('name = "x" AND (owner = 5 OR ancestors.id = 5)');
        expect(expandResourceMRQLFromParams('(width > 1)AND(height > 2)AND owner = 5', values))
            .toBe('(width > 1) AND (height > 2) AND (owner = 5 OR ancestors.id = 5)');

        const groupValues = new FormData();
        groupValues.set('SearchParentsForName', '1');
        expect(expandGroupMRQLFromParams('description ~ "*d*"AND name ~ "*a*"', groupValues))
            .toBe('description ~ "*d*" AND (name ~ "*a*" OR parent.name ~ "*a*")');

        // Controls: "and" inside a word, a dotted path or a string is no
        // operator, and neither is one after an escaped quote.
        expect(expandResourceMRQLFromParams(
            'meta.brand = "x AND owner = 3" AND meta.and = 1 AND android = 2 AND owner = 5', values,
        )).toBe('meta.brand = "x AND owner = 3" AND meta.and = 1 AND android = 2 AND (owner = 5 OR ancestors.id = 5)');
        expect(expandResourceMRQLFromParams(String.raw`name = "a\"AND owner = 3" AND owner = 5`, values))
            .toBe(String.raw`name = "a\"AND owner = 3" AND (owner = 5 OR ancestors.id = 5)`);
    });

    test('reads clauses joined by an AND without whitespace back into the form (#257)', () => {
        const plain = mrqlToFormValues('note', 'name ~ "*meeting*"AND noteType = 4');
        expect(plain.compatible).toBe(true);
        expect(plain.values.get('Name')).toEqual(['meeting']);
        expect(plain.values.get('NoteTypeId')).toEqual(['4']);

        expect(toggleQuickTagInMRQL('group', 'description ~ "*p*"AND tags = "vacation"', 'vacation'))
            .toBe('description ~ "*p*"');
        expect(toggleQuickTagInMRQL(
            'group', 'description ~ "*p*"AND(tags = "vacation" OR parent.tags = "vacation")', 'vacation',
        )).toBe('description ~ "*p*"');
    });

    // #256: the AND of `x [NOT] BETWEEN lo AND hi` joins the bounds. The
    // helpers rejoin clauses with ' AND ', so only the lowercase case shows a
    // split; the rest are controls. The dedupe cases are in the init tests.
    test('keeps a BETWEEN predicate whole when expanding legacy switches', () => {
        const values = new FormData();
        values.set('IncludeSubgroups', '1');
        expect(expandResourceMRQLFromParams('width BETWEEN 1 AND 5 AND owner = 5', values))
            .toBe('width BETWEEN 1 AND 5 AND (owner = 5 OR ancestors.id = 5)');
        expect(expandResourceMRQLFromParams('owner = 5 AND width not between 1 and 5', values))
            .toBe('(owner = 5 OR ancestors.id = 5) AND width not between 1 and 5');
        expect(mrqlToFormValues('resource', 'width BETWEEN 1 AND 5').compatible).toBe(false);
        // Controls: a field named between, or "between" in a string, does not
        // take the next AND.
        expect(expandResourceMRQLFromParams('between = 1 AND owner = 5', values))
            .toBe('between = 1 AND (owner = 5 OR ancestors.id = 5)');
        expect(expandResourceMRQLFromParams('between IN (1, 2) AND owner = 5', values))
            .toBe('between IN (1, 2) AND (owner = 5 OR ancestors.id = 5)');
        expect(expandResourceMRQLFromParams('name = "x between" AND owner = 5', values))
            .toBe('name = "x between" AND (owner = 5 OR ancestors.id = 5)');
        expect(expandResourceMRQLFromParams('between BETWEEN 1 AND 5 AND owner = 5', values))
            .toBe('between BETWEEN 1 AND 5 AND (owner = 5 OR ancestors.id = 5)');
    });

    test('legacy hierarchy switches do not regroup a top-level OR filter', () => {
        const groupValues = new FormData();
        groupValues.set('SearchParentsForName', '1');
        // (description AND name) OR tags: expanding name inside the split-out
        // "name ~ ... OR tags = ..." would have moved the OR under the AND.
        expect(expandGroupMRQLFromParams(
            'description ~ "*d*" AND name ~ "*alp*" OR tags = "x"', groupValues,
        )).toBe('(description ~ "*d*" AND name ~ "*alp*" OR tags = "x")');

        const resourceValues = new FormData();
        resourceValues.set('IncludeSubgroups', '1');
        expect(expandResourceMRQLFromParams(
            'width >= 10 AND owner = "Alpine Trip" OR name ~ "*b*"', resourceValues,
        )).toBe('(width >= 10 AND owner = "Alpine Trip" OR name ~ "*b*")');

        // ORDER BY stays outside the group, where the parser expects it.
        expect(expandResourceMRQLFromParams(
            'tags = "a" OR tags = "b" ORDER BY name ASC', resourceValues,
        )).toBe('(tags = "a" OR tags = "b") ORDER BY name ASC');
        expect(expandGroupMRQLFromParams(
            'name ~ "*a*" OR tags = "x" ORDER BY name ASC', groupValues,
        )).toBe('(name ~ "*a*" OR tags = "x") ORDER BY name ASC');
        expect(expandResourceMRQLFromParams('owner = 5 ORDER BY name ASC', resourceValues))
            .toBe('(owner = 5 OR ancestors.id = 5) ORDER BY name ASC');
        expect(expandGroupMRQLFromParams('ORDER BY name ASC', groupValues)).toBe('ORDER BY name ASC');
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

    // Issue #241: every sort the server applies survives an unchanged submit.
    test('a bare sort column is ascending, as the server applies it', () => {
        const values = new FormData();
        values.append('SortBy', 'name');
        expect(formValuesToMRQL('note', values)).toBe('ORDER BY name ASC');
    });

    test('round-trips id and other scalar columns MRQL can order by', () => {
        const values = new FormData();
        values.append('SortBy', 'created_at desc');
        values.append('SortBy', 'id asc');
        values.append('SortBy', 'content_type asc');
        expect(formValuesToMRQL('resource', values)).toBe(
            'ORDER BY created DESC, id ASC, contentType ASC',
        );
        expect(mrqlToFormValues('resource', 'ORDER BY created DESC, id ASC, contentType ASC')
            .values.get('SortBy')).toEqual(['created_at desc', 'id asc', 'content_type asc']);
        expect(mrqlToFormValues('note', 'ORDER BY startDate DESC, guid').values.get('SortBy'))
            .toEqual(['start_date desc', 'guid asc']);
        expect(mrqlToFormValues('group', 'ORDER BY category').values.get('SortBy'))
            .toEqual(['category_id asc']);
    });

    test('drops sort values the server ignores or the entity lacks', () => {
        const values = new FormData();
        values.append('SortBy', 'name ASC');
        values.append('SortBy', 'name\u00a0asc');
        values.append('SortBy', 'content_type asc');
        values.append('SortBy', 'updated_at desc');
        expect(formValuesToMRQL('note', values)).toBe('ORDER BY updated DESC');
        expect(mrqlToFormValues('note', 'ORDER BY contentType').compatible).toBe(false);
    });

    test('submit replaces a case-variant sort key instead of adding a second one', () => {
        const assign = vi.fn();
        vi.stubGlobal('window', {
            location: { search: '?sortBy=name+asc&page=2', pathname: '/notes', assign },
        });
        const bar = mrqlBar({ entity: 'note', value: 'ORDER BY name ASC' });
        bar.submit();
        const url = new URL(assign.mock.calls[0][0], 'http://x');
        expect([...url.searchParams.entries()]).toEqual([['SortBy', 'name asc']]);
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
    const mountedCleanups: Array<() => void> = [];

    function mountResourceFilterForm(
        bar: ReturnType<typeof mrqlBar>,
        initialNamePrefixInputValue: string,
        options?: { rawNamePrefixJson?: string; callInit?: boolean; sortByValues?: string[]; nameValue?: string },
    ) {
        const namePrefixControl = {
            name: 'NamePrefix',
            value: initialNamePrefixInputValue,
            disabled: false,
            closest: () => null,
        } as unknown as HTMLInputElement;
        const otherControl = {
            name: 'Name',
            value: options?.nameValue ?? '',
            disabled: false,
            closest: () => null,
        } as unknown as HTMLInputElement;
        const sortByControls = (options?.sortByValues || []).map((val) => ({
            name: 'SortBy',
            value: val,
            disabled: false,
            closest: () => null,
        } as unknown as HTMLInputElement));
        let hiddenMrql: { type: string; name: string; value: string } | null = null;
        const listeners = new Map<string, Array<(event: unknown) => void>>();
        let mutationCallback: ((mutations: unknown[]) => void) | null = null;

        const form = {
            elements: [namePrefixControl, otherControl, ...sortByControls],
            querySelector: vi.fn((selector: string) => {
                if (selector === '[name="NamePrefix"]') return namePrefixControl;
                if (selector === 'input[type="hidden"][name="mrql"]') return hiddenMrql;
                return null;
            }),
            querySelectorAll: vi.fn((selector: string) => {
                if (selector === '[name="Name"]') return [otherControl];
                if (selector === '[name="SortBy"]') return sortByControls;
                return [];
            }),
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
            body: {
                appendChild: vi.fn((node: { parentNode?: unknown }) => {
                    node.parentNode = { removeChild: vi.fn() };
                    return node;
                }),
            },
            querySelector: vi.fn((selector: string) => (
                selector === 'form[aria-label="Filter resources"]' ? form : null
            )),
            createElement: vi.fn(() => ({
                type: '',
                name: '',
                value: '',
                style: {},
                setAttribute: vi.fn(),
                parentNode: null,
            })),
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
                        if (el.name && !el.disabled && el.value !== undefined) {
                            this.append(el.name, el.value);
                        }
                    }
                    if (source === form) {
                        for (const handler of listeners.get('formdata') || []) {
                            handler({ type: 'formdata', target: form, formData: this });
                        }
                    }
                }
            }
        });
        (window as unknown as { dispatchEvent: ReturnType<typeof vi.fn> }).dispatchEvent = vi.fn();
        (bar as unknown as { $nextTick: (cb: () => void) => void }).$nextTick = (cb) => cb();
        if (options?.rawNamePrefixJson !== undefined) {
            (bar as unknown as { $el: { dataset: { rawNamePrefixJson: string } } }).$el = {
                dataset: { rawNamePrefixJson: options.rawNamePrefixJson },
            };
        }

        for (const relation of ['tags', 'groups', 'notes', 'ownerId']) {
            mountedCleanups.push(selectorRegistry.register(form, relation, {
                getRawValues: () => [],
                replaceRawValues: vi.fn(),
                replaceByKeys: vi.fn(),
                resolveExactLabels: vi.fn(async () => true),
            }));
        }

        if (options?.callInit) {
            bar.init();
        } else {
            bar.initFormSync();
        }
        mountedBars.push(bar);

        return {
            form,
            namePrefixControl,
            otherControl,
            listeners,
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
        while (mountedCleanups.length > 0) {
            mountedCleanups.pop()?.();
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

    test.each([
        { label: 'U+FFFD replacement character', raw: '/a\uFFFD/', fallbackOpt: '/a/', inputVal: '/a\uFFFD/' },
        { label: 'embedded LF', raw: '/a\nb/', fallbackOpt: '/a\nb/', inputVal: '/ab/' },
        { label: 'embedded CRLF', raw: '/a\r\nb/', fallbackOpt: '/a\r\nb/', inputVal: '/ab/' },
        { label: 'lone LF', raw: '\n', fallbackOpt: '\n', inputVal: '' },
    ])('reads lossless data-raw-name-prefix-json for $label and preserves it on activeNamePrefix and submit', ({ raw, fallbackOpt, inputVal }) => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = `?NamePrefix=${encodeURIComponent(raw)}`;
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: 'width >= 800', namePrefix: fallbackOpt });
        mountResourceFilterForm(bar, inputVal, {
            rawNamePrefixJson: JSON.stringify(raw),
            callInit: true,
        });

        expect(bar._rawNamePrefix).toBe(raw);
        expect(bar.activeNamePrefix()).toBe(raw);
        expect(bar.formCompatible).toBe(true);
        expect(bar.editorLinkDisabled()).toBe(true);
        expect(bar.editorLink()).toBeNull();

        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const target = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(target.searchParams.get('NamePrefix')).toBe(raw);
        expect(target.searchParams.get('mrql')).toBe('width >= 800');
    });

    test('falls back to opts.namePrefix and URL when data-raw-name-prefix-json is absent or malformed', () => {
        const withMalformed = mrqlBar({ entity: 'resource', namePrefix: '/from-opt/' });
        (withMalformed as unknown as { $el: { dataset: { rawNamePrefixJson: string } } }).$el = {
            dataset: { rawNamePrefixJson: '{not-valid-json' },
        };
        withMalformed.syncRawNamePrefixFromElement();
        expect(withMalformed._rawNamePrefix).toBe('/from-opt/');
        expect(withMalformed.activeNamePrefix()).toBe('/from-opt/');

        window.location.search = '?NamePrefix=%2Ffrom-url%2F';
        const withUrlFallback = mrqlBar({ entity: 'resource' });
        (withUrlFallback as unknown as { $el: { dataset: { rawNamePrefixJson: string } } }).$el = {
            dataset: { rawNamePrefixJson: '""' },
        };
        withUrlFallback.syncRawNamePrefixFromElement();
        expect(withUrlFallback._rawNamePrefix).toBe('/from-url/');
        expect(withUrlFallback.activeNamePrefix()).toBe('/from-url/');
    });

    test('native sidebar formdata restores unedited raw NamePrefix with embedded LF, lone LF, CRLF, and U+FFFD', () => {
        const cases = [
            { raw: '/a\nb/', inputVal: '/ab/', encoded: 'NamePrefix=%2Fa%0Ab%2F' },
            { raw: '\n', inputVal: '', encoded: 'NamePrefix=%0A' },
            { raw: '/a\r\nb/', inputVal: '/ab/', encoded: 'NamePrefix=%2Fa%0D%0Ab%2F' },
            { raw: '/a\uFFFD/', inputVal: '/a\uFFFD/', encoded: 'NamePrefix=%2Fa%EF%BF%BD%2F' },
            { raw: '/a\uFFFD/', inputVal: '/a/', encoded: 'NamePrefix=%2Fa%EF%BF%BD%2F' },
        ];

        for (const { raw, inputVal, encoded } of cases) {
            window.location.search = `?NamePrefix=${encodeURIComponent(raw)}`;
            const bar = mrqlBar({ entity: 'resource', value: '' });
            const { form, otherControl, dispatch } = mountResourceFilterForm(bar, inputVal, {
                rawNamePrefixJson: JSON.stringify(raw),
                callInit: true,
            });

            // Editing another sidebar field and triggering native submit keeps raw NamePrefix intact.
            otherControl.value = 'report';
            dispatch('input', otherControl);
            bar.syncMRQLFromForm();
            dispatch('submit', form);

            const formData = new FormData(form);
            expect(formData.get('NamePrefix')).toBe(raw);
            const params = new URLSearchParams(
                Array.from(formData.entries(), ([k, v]) => [k, String(v)]),
            );
            expect(params.toString()).toContain(encoded);
        }
    });

    test('native sidebar formdata does not override NamePrefix after user edits or clears it', () => {
        window.location.search = '?NamePrefix=%2Fa%0Ab%2F';
        const bar = mrqlBar({ entity: 'resource', value: '' });
        const { form, namePrefixControl, dispatch } = mountResourceFilterForm(bar, '/ab/', {
            rawNamePrefixJson: JSON.stringify('/a\nb/'),
            callInit: true,
        });

        // Clearing NamePrefix must submit empty string rather than restoring raw prefix.
        namePrefixControl.value = '';
        dispatch('input', namePrefixControl);
        expect(new FormData(form).get('NamePrefix')).toBe('');

        // Entering a new NamePrefix must submit the edited value.
        namePrefixControl.value = '/other/';
        dispatch('input', namePrefixControl);
        expect(new FormData(form).get('NamePrefix')).toBe('/other/');
    });

    test('destroy removes the sidebar formdata listener cleanly', () => {
        window.location.search = '?NamePrefix=%2Fa%0Ab%2F';
        const bar = mrqlBar({ entity: 'resource', value: '' });
        const { form, listeners } = mountResourceFilterForm(bar, '/ab/', {
            rawNamePrefixJson: JSON.stringify('/a\nb/'),
            callInit: true,
        });

        expect(listeners.get('formdata')?.length).toBe(1);
        expect(new FormData(form).get('NamePrefix')).toBe('/a\nb/');

        bar.destroy();

        expect(form.removeEventListener).toHaveBeenCalledWith('formdata', expect.any(Function));
        expect(listeners.get('formdata')?.length).toBe(0);
        // Without the listener, FormData sees the raw DOM input's stripped value.
        expect(new FormData(form).get('NamePrefix')).toBe('/ab/');
    });

    test('native sidebar formdata skips disabled NamePrefix control when form is disabled', () => {
        window.location.search = '?NamePrefix=%2Fa%0Ab%2F';
        const bar = mrqlBar({ entity: 'resource', value: '' });
        const { form } = mountResourceFilterForm(bar, '/ab/', {
            rawNamePrefixJson: JSON.stringify('/a\nb/'),
            callInit: true,
        });

        bar.setFormDisabled(true);
        expect(new FormData(form).has('NamePrefix')).toBe(false);

        bar.setFormDisabled(false);
        expect(new FormData(form).get('NamePrefix')).toBe('/a\nb/');
    });

    test('submit removes uppercase MRQL parameter when editing and submitting a query', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?MRQL=name+%7E+%22foo%22&NamePrefix=%2Ffoo%2F';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: 'name ~ "foo"', namePrefix: '/foo/' });
        bar.query = 'name ~ "bar"';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const urlStr = assign.mock.calls[0][0];
        const target = new URL(urlStr, 'http://localhost');
        expect(target.searchParams.has('MRQL')).toBe(false);
        expect(target.searchParams.getAll('mrql')).toEqual(['name ~ "bar"']);
        expect(target.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(urlStr).toBe('/resources?NamePrefix=%2Ffoo%2F&mrql=name+%7E+%22bar%22');
    });

    test('submit removes uppercase MRQL parameter completely when clearing query while preserving NamePrefix', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?MRQL=name+%7E+%22foo%22&NamePrefix=%2Ffoo%2F';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: 'name ~ "foo"', namePrefix: '/foo/' });
        bar.query = '';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const urlStr = assign.mock.calls[0][0];
        const target = new URL(urlStr, 'http://localhost');
        expect(target.searchParams.has('MRQL')).toBe(false);
        expect(target.searchParams.has('mrql')).toBe(false);
        expect(target.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(urlStr).toBe('/resources?NamePrefix=%2Ffoo%2F');
    });

    test('submit removes exact-case synchronized fields and case-variant MRQL, NamePrefix, and PAGE parameters', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?Name=old&nameprefix=%2Ffoo%2F&PAGE=2&Untagged=1&MetaQuery.0=k%3AEQ%3A%22v%22&MetaQuery=x%3AEQ%3A1&MrQl=stale';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: 'width >= 800', namePrefix: '/foo/' });
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const target = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect([...target.searchParams.keys()]).toEqual(['NamePrefix', 'mrql']);
        expect(target.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(target.searchParams.get('mrql')).toBe('width >= 800');
    });

    test('submit preserves unrecognized uppercase filter params like NAME alongside NamePrefix', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?NamePrefix=%2Ffoo%2F&NAME=a.jpg&PAGE=4&MRQL=old';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: '', namePrefix: '/foo/' });
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const target = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(target.searchParams.get('NAME')).toBe('a.jpg');
        expect(target.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(target.searchParams.has('PAGE')).toBe(false);
        expect(target.searchParams.has('MRQL')).toBe(false);
        expect(target.searchParams.has('mrql')).toBe(false);
    });

    test('sidebar GET form submit deduplicates case-variant NamePrefix and MRQL keys when preserving raw NamePrefix', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?NamePrefix=%2Fa%0Ab%2F&MRQL=old';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: 'width >= 800' });
        const { form, listeners } = mountResourceFilterForm(bar, '/ab/', {
            rawNamePrefixJson: JSON.stringify('/a\nb/'),
            callInit: true,
        });
        // Add duplicate case-variant controls to the form elements list.
        (form.elements as unknown as Array<{ name: string; value: string; disabled: boolean }>).push(
            { name: 'MRQL', value: 'stale-upper', disabled: false },
            { name: 'mrql', value: 'width >= 800', disabled: false },
            { name: 'nameprefix', value: '/stale/', disabled: false },
        );
        (form as unknown as { getAttribute: (name: string) => string | null }).getAttribute = (name: string) => {
            if (name === 'method') return 'get';
            if (name === 'action') return '/resources';
            return null;
        };

        const preventDefault = vi.fn();
        for (const handler of listeners.get('submit') || []) {
            handler({ type: 'submit', target: form, defaultPrevented: false, preventDefault });
        }

        expect(preventDefault).toHaveBeenCalledOnce();
        expect(assign).toHaveBeenCalledOnce();
        const target = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(target.searchParams.has('MRQL')).toBe(false);
        expect(target.searchParams.has('nameprefix')).toBe(false);
        expect(target.searchParams.getAll('NamePrefix')).toEqual(['/a\nb/']);
        expect(target.searchParams.getAll('mrql')).toEqual(['width >= 800']);
    });

    test('submit removes lowercase and indexed metaquery params when editing or clearing MRQL', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?NamePrefix=%2Fa%2F&metaquery=color:EQ:red';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: 'meta.color = "red"', namePrefix: '/a/' });
        bar.query = 'meta.color = "blue"';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const edited = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(edited.searchParams.get('NamePrefix')).toBe('/a/');
        expect(edited.searchParams.get('mrql')).toBe('meta.color = "blue"');
        expect(Array.from(edited.searchParams.keys()).some((k) => k.toLowerCase().startsWith('metaquery'))).toBe(false);

        assign.mockClear();
        bar.query = '';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const cleared = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect([...cleared.searchParams.keys()]).toEqual(['NamePrefix']);
        expect(cleared.searchParams.get('NamePrefix')).toBe('/a/');

        assign.mockClear();
        window.location.search = '?NamePrefix=%2Fa%2F&metaquery.0.key=color&metaquery.0.operation=EQ&metaquery.0.value=red&METAQUERY.1=size:GT:10';
        bar.query = 'meta.color = "green"';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const editedIndexed = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect([...editedIndexed.searchParams.keys()]).toEqual(['NamePrefix', 'mrql']);
        expect(editedIndexed.searchParams.get('NamePrefix')).toBe('/a/');
        expect(editedIndexed.searchParams.get('mrql')).toBe('meta.color = "green"');

        assign.mockClear();
        bar.query = '';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const clearedIndexed = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect([...clearedIndexed.searchParams.keys()]).toEqual(['NamePrefix']);
    });

    test('submit removes case-variant schema bootstrap params when changing or clearing category/noteType', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?NamePrefix=%2Fa%2F&resourceCategoryId=1&NAME=keep.jpg';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: 'category = 1', namePrefix: '/a/' });
        bar.query = 'category = 2';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const changed = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(changed.searchParams.has('resourceCategoryId')).toBe(false);
        expect(changed.searchParams.getAll('ResourceCategoryId')).toEqual(['2']);
        expect(changed.searchParams.get('NamePrefix')).toBe('/a/');
        expect(changed.searchParams.get('NAME')).toBe('keep.jpg');
        expect(changed.searchParams.get('mrql')).toBe('category = 2');

        assign.mockClear();
        bar.query = '';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const cleared = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(cleared.searchParams.has('resourceCategoryId')).toBe(false);
        expect(cleared.searchParams.has('ResourceCategoryId')).toBe(false);
        expect(cleared.searchParams.get('NamePrefix')).toBe('/a/');
        expect(cleared.searchParams.get('NAME')).toBe('keep.jpg');

        // Also cover note and group schema bootstrap fields.
        assign.mockClear();
        window.location.pathname = '/notes';
        window.location.search = '?noteTypeId=3';
        const noteBar = mrqlBar({ entity: 'note', value: 'noteType = 4' });
        noteBar.submit();
        const noteTarget = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(noteTarget.searchParams.has('noteTypeId')).toBe(false);
        expect(noteTarget.searchParams.getAll('NoteTypeId')).toEqual(['4']);

        assign.mockClear();
        window.location.pathname = '/groups';
        window.location.search = '?Categories=5';
        const groupBar = mrqlBar({ entity: 'group', value: 'category = 6' });
        groupBar.submit();
        const groupTarget = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(groupTarget.searchParams.has('Categories')).toBe(false);
        expect(groupTarget.searchParams.getAll('categories')).toEqual(['6']);
    });

    test('submit replaces case-variant sortBy/SORTBY when MRQL specifies ORDER BY, and preserves unrepresented sortBy when untouched', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?NamePrefix=%2Ffoo%2F&sortBy=name+asc';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: 'ORDER BY name ASC', namePrefix: '/foo/' });
        bar.query = 'ORDER BY created DESC';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const replaced = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(replaced.pathname).toBe('/resources');
        expect(replaced.searchParams.has('sortBy')).toBe(false);
        expect(replaced.searchParams.getAll('SortBy')).toEqual(['created_at desc']);
        expect(replaced.searchParams.get('NamePrefix')).toBe('/foo/');
        expect([...replaced.searchParams.keys()].sort()).toEqual(['NamePrefix', 'SortBy']);

        // Mixed-case SORTBY is also cleanly replaced with canonical SortBy.
        assign.mockClear();
        window.location.search = '?NamePrefix=%2Ffoo%2F&SORTBY=name+asc';
        bar.query = 'ORDER BY created DESC';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const replacedUpper = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(replacedUpper.searchParams.has('SORTBY')).toBe(false);
        expect(replacedUpper.searchParams.getAll('SortBy')).toEqual(['created_at desc']);
        expect(replacedUpper.searchParams.get('NamePrefix')).toBe('/foo/');

        // Untouched legacy case-variant sortBy is preserved when MRQL ORDER BY is incompatible.
        assign.mockClear();
        window.location.search = '?NamePrefix=%2Ffoo%2F&sortBy=name+asc';
        bar.query = 'ORDER BY unsupportedField DESC';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const incompatible = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(incompatible.searchParams.getAll('sortBy')).toEqual(['name asc']);
        expect(incompatible.searchParams.has('SortBy')).toBe(false);
        expect(incompatible.searchParams.get('NamePrefix')).toBe('/foo/');
    });

    test('init from lowercase sortBy preserves it on untouched submit and replaces it when MRQL adds ORDER BY', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?NamePrefix=%2F&sortBy=name+desc';
        window.location.assign = assign;

        // Mirrors multiSort.js: lowercase sortBy is not read into SortBy form controls,
        // so mrqlBar initializes with an empty MRQL query.
        const bar = mrqlBar({ entity: 'resource', value: '', namePrefix: '/' });
        mountResourceFilterForm(bar, '/', { callInit: true });

        expect(bar.query).toBe('');

        // 1. Untouched submit preserves sortBy=name+desc and NamePrefix=/.
        bar.submit();
        expect(assign).toHaveBeenCalledOnce();
        const untouched = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(untouched.pathname).toBe('/resources');
        expect(untouched.searchParams.getAll('sortBy')).toEqual(['name desc']);
        expect(untouched.searchParams.has('SortBy')).toBe(false);
        expect(untouched.searchParams.get('NamePrefix')).toBe('/');

        // 2. Adding an explicit ORDER BY in MRQL replaces lowercase sortBy with canonical SortBy.
        assign.mockClear();
        bar.query = 'ORDER BY created DESC';
        bar.submit();
        expect(assign).toHaveBeenCalledOnce();
        const edited = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(edited.pathname).toBe('/resources');
        expect(edited.searchParams.has('sortBy')).toBe(false);
        expect(edited.searchParams.getAll('SortBy')).toEqual(['created_at desc']);
        expect(edited.searchParams.get('NamePrefix')).toBe('/');
    });

    test('init keeps a top-level OR URL filter grouped when adding sidebar filters (#245)', () => {
        window.location.pathname = '/resources';
        window.location.search = '?Name=x';
        const bar = mrqlBar({ entity: 'resource', value: 'tags = "a" OR tags = "b"' });
        mountResourceFilterForm(bar, '', { nameValue: 'x' });
        // The server applies (tags = "a" OR tags = "b") AND name ~ "*x*"; the
        // bar must show the same query, not tags = "a" OR (tags = "b" AND ...).
        expect(bar.query).toBe('(tags = "a" OR tags = "b") AND name ~ "*x*"');
    });

    test('init groups an OR the lexer reads without surrounding whitespace', () => {
        window.location.pathname = '/resources';
        window.location.search = '?Name=x';
        for (const value of ['tags = "a" OR(tags = "b")', '(tags = "a")OR(tags = "b")', 'tags="a"OR tags="b"']) {
            const bar = mrqlBar({ entity: 'resource', value });
            mountResourceFilterForm(bar, '', { nameValue: 'x' });
            expect(bar.query).toBe(`(${value}) AND name ~ "*x*"`);
        }
    });

    test('an OR, quote or escape inside an escaped contains value is not a top-level OR', () => {
        window.location.pathname = '/resources';
        window.location.search = '';
        // The sidebar value x" OR "y*\ is escaped for ~ (#239) and quoted. Its
        // quotes are balanced, so only escape handling keeps the OR inside it.
        const pattern = String.raw`name ~ "*x\" OR \"y\\*\\\\*"`;
        const plain = mrqlBar({ entity: 'resource', value: 'tags = "a"' });
        mountResourceFilterForm(plain, '', { nameValue: 'x" OR "y*\\' });
        expect(plain.query).toBe(`tags = "a" AND ${pattern}`);

        const grouped = mrqlBar({ entity: 'resource', value: 'tags = "a" OR tags = "b"' });
        mountResourceFilterForm(grouped, '', { nameValue: 'x" OR "y*\\' });
        expect(grouped.query).toBe(`(tags = "a" OR tags = "b") AND ${pattern}`);
    });

    test('a name filter inside one OR branch is not taken for the sidebar\'s own', () => {
        window.location.pathname = '/resources';
        window.location.search = '?Name=x';
        const bar = mrqlBar({ entity: 'resource', value: 'tags = "a" OR tags = "b" AND name ~ "*x*"' });
        mountResourceFilterForm(bar, '', { nameValue: 'x' });
        // The name clause belongs to the second OR branch only, so the
        // sidebar's own name filter is a separate AND operand, not a duplicate.
        expect(bar.query).toBe('(tags = "a" OR tags = "b" AND name ~ "*x*") AND name ~ "*x*"');

        const again = mrqlBar({ entity: 'resource', value: '(tags = "a" OR tags = "b") AND name ~ "*x*"' });
        mountResourceFilterForm(again, '', { nameValue: 'x' });
        expect(again.query).toBe('(tags = "a" OR tags = "b") AND name ~ "*x*"');
    });

    test('init keeps BETWEEN bounds whole when adding sidebar filters (#256)', () => {
        window.location.pathname = '/resources';
        window.location.search = '?Name=x';
        // Split at the inner AND, the two shared upper bounds "5" deduplicated
        // into one and the query no longer parsed.
        for (const value of [
            'width BETWEEN 1 AND 5 AND height BETWEEN 2 AND 5',
            'width NOT BETWEEN 1 AND 5 AND height not between 2 and 5',
            'created Between -7d AND NOW() AND updated BETWEEN -30d AND NOW()',
            'meta.due BETWEEN +1d AND +7d AND meta.start BETWEEN +2d AND +7d',
            'name BETWEEN "a" AND "m" AND meta.code BETWEEN "b"AND"m"',
            String.raw`name BETWEEN "a\" AND" AND "m" AND meta.code BETWEEN "b" AND "m"`,
            'meta.n BETWEEN $lo AND $hi AND meta.m BETWEEN 0 AND $hi',
        ]) {
            const bar = mrqlBar({ entity: 'resource', value });
            mountResourceFilterForm(bar, '', { nameValue: 'x' });
            expect(bar.query).toBe(`${value} AND name ~ "*x*"`);
        }

        // A whole repeated BETWEEN, or a sidebar duplicate next to one, still
        // deduplicates.
        const repeated = mrqlBar({ entity: 'resource', value: 'width BETWEEN 1 AND 5 AND width BETWEEN 1 AND 5' });
        mountResourceFilterForm(repeated, '', { nameValue: 'x' });
        expect(repeated.query).toBe('width BETWEEN 1 AND 5 AND name ~ "*x*"');
        const duplicate = mrqlBar({ entity: 'resource', value: 'width BETWEEN 1 AND 5 AND name ~ "*x*"' });
        mountResourceFilterForm(duplicate, '', { nameValue: 'x' });
        expect(duplicate.query).toBe('width BETWEEN 1 AND 5 AND name ~ "*x*"');
        // Control: a field named between takes no AND of its own.
        const field = mrqlBar({ entity: 'resource', value: 'between = 5 AND name ~ "*x*"' });
        mountResourceFilterForm(field, '', { nameValue: 'x' });
        expect(field.query).toBe('between = 5 AND name ~ "*x*"');
    });

    test('init deduplicates clauses joined by an AND without whitespace (#257)', () => {
        window.location.pathname = '/resources';
        window.location.search = '?Name=x';
        for (const [value, expected] of [
            ['name ~ "*x*"AND tags = "a"', 'name ~ "*x*" AND tags = "a"'],
            ['tags = "a" AND(name ~ "*x*")', 'tags = "a" AND (name ~ "*x*") AND name ~ "*x*"'],
            ['(tags = "a")AND name ~ "*x*"', '(tags = "a") AND name ~ "*x*"'],
            // Control: an AND inside an escaped contains value is not split.
            [String.raw`name ~ "*a\"AND name ~ \"*"`, String.raw`name ~ "*a\"AND name ~ \"*" AND name ~ "*x*"`],
        ]) {
            const bar = mrqlBar({ entity: 'resource', value });
            mountResourceFilterForm(bar, '', { nameValue: 'x' });
            expect(bar.query).toBe(expected);
        }
    });

    test('init keeps an OR-mixed URL filter whole when adding sidebar filters (#245)', () => {
        window.location.pathname = '/resources';
        window.location.search = '?Name=x';
        const bar = mrqlBar({ entity: 'resource', value: 'width >= 10 AND tags = "a" OR tags = "b" ORDER BY name ASC' });
        mountResourceFilterForm(bar, '', { nameValue: 'x' });
        expect(bar.query).toBe(
            '(width >= 10 AND tags = "a" OR tags = "b") AND name ~ "*x*" ORDER BY name ASC');
    });

    test('init from canonical SortBy removes SortBy when user clears ORDER BY', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources';
        window.location.search = '?NamePrefix=%2F&SortBy=name+desc';
        window.location.assign = assign;

        // Mirrors multiSort.js reading exact-case SortBy into the filter form.
        const bar = mrqlBar({ entity: 'resource', value: '', namePrefix: '/' });
        mountResourceFilterForm(bar, '/', { callInit: true, sortByValues: ['name desc'] });

        expect(bar.query).toBe('ORDER BY name DESC');

        // Clearing ORDER BY and submitting removes canonical SortBy while keeping NamePrefix.
        bar.query = '';
        bar.submit();
        expect(assign).toHaveBeenCalledOnce();
        const cleared = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(cleared.pathname).toBe('/resources');
        expect(cleared.searchParams.has('SortBy')).toBe(false);
        expect(cleared.searchParams.has('sortBy')).toBe(false);
        expect(cleared.searchParams.get('NamePrefix')).toBe('/');
    });

    function mountWithoutSidebarForm(bar: ReturnType<typeof mrqlBar>) {
        vi.stubGlobal('document', {
            body: {
                appendChild: vi.fn((node: { parentNode?: unknown }) => {
                    node.parentNode = { removeChild: vi.fn() };
                    return node;
                }),
            },
            querySelector: vi.fn(() => null),
            createElement: vi.fn(() => ({
                type: '',
                name: '',
                value: '',
                style: {},
                setAttribute: vi.fn(),
                parentNode: null,
            })),
        });
        (bar as unknown as { $nextTick: (cb: () => void) => void }).$nextTick = (cb) => cb();
        bar.init();
        mountedBars.push(bar);
    }

    test('contact-sheet (/resources/simple) untouched submit preserves NamePrefix and metaquery when no sidebar form exists (R12-6)', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources/simple';
        window.location.search = '?NamePrefix=%2Ffoo%2F&metaquery=color:EQ:red&page=2';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: '', namePrefix: '/foo/' });
        mountWithoutSidebarForm(bar);

        expect(bar._formSyncAttached).toBe(false);

        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const target = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(target.pathname).toBe('/resources/simple');
        expect(target.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(target.searchParams.get('metaquery')).toBe('color:EQ:red');
        expect(target.searchParams.has('page')).toBe(false);
        expect(target.searchParams.has('mrql')).toBe(false);
    });

    test('contact-sheet (/resources/simple) untouched submit preserves NamePrefix and resourceCategoryId when no sidebar form exists (R12-6)', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources/simple';
        window.location.search = '?NamePrefix=%2Ffoo%2F&resourceCategoryId=44';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: '', namePrefix: '/foo/' });
        mountWithoutSidebarForm(bar);

        expect(bar._formSyncAttached).toBe(false);

        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const target = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(target.pathname).toBe('/resources/simple');
        expect(target.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(target.searchParams.get('resourceCategoryId')).toBe('44');
        expect(target.searchParams.has('mrql')).toBe(false);
    });

    test('contact-sheet (/resources/simple) ORDER BY submit preserves metaquery and adds canonical SortBy (R12-6)', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources/simple';
        window.location.search = '?NamePrefix=%2Ffoo%2F&metaquery=color:EQ:red&sortBy=name+asc';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: '', namePrefix: '/foo/' });
        mountWithoutSidebarForm(bar);

        bar.query = 'ORDER BY created DESC';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const target = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(target.pathname).toBe('/resources/simple');
        expect(target.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(target.searchParams.get('metaquery')).toBe('color:EQ:red');
        expect(target.searchParams.has('sortBy')).toBe(false);
        expect(target.searchParams.getAll('SortBy')).toEqual(['created_at desc']);
        expect(target.searchParams.has('mrql')).toBe(false);
    });

    test('contact-sheet (/resources/simple) MRQL filter preserves unrelated URL filters while replacing only matching predicates (R12-6)', () => {
        const assign = vi.fn();
        window.location.pathname = '/resources/simple';
        window.location.search = '?NamePrefix=%2Ffoo%2F&metaquery=color:EQ:red&resourceCategoryId=44';
        window.location.assign = assign;

        const bar = mrqlBar({ entity: 'resource', value: '', namePrefix: '/foo/' });
        mountWithoutSidebarForm(bar);

        bar.query = 'tags = "vacation"';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const withTags = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(withTags.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(withTags.searchParams.get('metaquery')).toBe('color:EQ:red');
        expect(withTags.searchParams.get('resourceCategoryId')).toBe('44');
        expect(withTags.searchParams.get('mrql')).toBe('tags = "vacation"');

        assign.mockClear();
        bar.query = 'category = 7';
        bar.submit();

        expect(assign).toHaveBeenCalledOnce();
        const withCategory = new URL(assign.mock.calls[0][0], 'http://localhost');
        expect(withCategory.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(withCategory.searchParams.get('metaquery')).toBe('color:EQ:red');
        expect(withCategory.searchParams.has('resourceCategoryId')).toBe(false);
        expect(withCategory.searchParams.getAll('ResourceCategoryId')).toEqual(['7']);
        expect(withCategory.searchParams.get('mrql')).toBe('category = 7');
    });
});
