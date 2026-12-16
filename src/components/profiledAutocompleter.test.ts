import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { selectorRegistry } from '../selector/selectorRegistry';
import {
    creatableEntitySelector,
    dynamicEntitySelector,
    multiEntitySelector,
    singleEntitySelector,
    tagEditorSelector,
    tagFieldSelector,
} from './profiledAutocompleter.js';

type ProfiledSelector = ReturnType<typeof singleEntitySelector> & {
    $el: HTMLElement;
    $refs: Record<string, HTMLElement>;
    $watch: (name: string, callback: (...args: unknown[]) => void) => void;
    $nextTick: (callback?: () => void) => Promise<void> | void;
    $dispatch: ReturnType<typeof vi.fn>;
};

function createNode() {
    return {
        style: {},
        parentNode: null as ReturnType<typeof createNode> | null,
        setAttribute: vi.fn(),
        appendChild(child: ReturnType<typeof createNode>) {
            child.parentNode = this;
        },
        removeChild(child: ReturnType<typeof createNode>) {
            child.parentNode = null;
        },
    };
}

function createForm() {
    return {
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
    } as unknown as HTMLFormElement;
}

function mount(selector: ProfiledSelector, form: HTMLFormElement | null = null): ProfiledSelector {
    const root = createNode() as unknown as HTMLElement & {
        closest: (query: string) => HTMLFormElement | null;
    };
    root.closest = vi.fn(() => form);
    selector.$el = root;
    selector.$refs = {};
    selector.$watch = vi.fn();
    selector.$nextTick = (callback) => callback ? callback() : Promise.resolve();
    selector.$dispatch = vi.fn();
    selector.init();
    return selector;
}

describe('profiled autocompleter bridge', () => {
    beforeEach(() => {
        vi.stubGlobal('document', {
            activeElement: null,
            createElement: vi.fn(() => createNode()),
            body: createNode(),
            querySelectorAll: vi.fn(() => []),
        });
        vi.stubGlobal('window', {
            addEventListener: vi.fn(),
            removeEventListener: vi.fn(),
            dispatchEvent: vi.fn(),
        });
        vi.stubGlobal('fetch', vi.fn());
    });

    afterEach(() => {
        vi.restoreAllMocks();
        vi.unstubAllGlobals();
    });

    test('single-entity callers receive one atomic replacement change without custom window events', () => {
        const alpha = { ID: 1, Name: 'Alpha' };
        const beta = { ID: 2, Name: 'Beta' };
        const onChange = vi.fn();
        const selector = mount(singleEntitySelector({
            entity: 'resource',
            selected: [alpha],
            onChange,
        }) as ProfiledSelector);

        selector._core.dispatch({
            type: 'select-option',
            option: { key: beta.ID, label: beta.Name, raw: beta },
        });

        expect(onChange).toHaveBeenCalledTimes(1);
        expect(onChange).toHaveBeenCalledWith(expect.objectContaining({
            previous: [{ key: 1, label: 'Alpha', raw: alpha }],
            current: [{ key: 2, label: 'Beta', raw: beta }],
            removed: [{ key: 1, label: 'Alpha', raw: alpha }],
            added: [{ key: 2, label: 'Beta', raw: beta }],
            reason: 'select',
        }));
        expect(window.dispatchEvent).not.toHaveBeenCalled();
        selector.destroy();
    });

    test('block editor query selector translates one atomic change into selected or cleared events', () => {
        const markup = readFileSync(
            new URL('../../templates/partials/blockEditor.tpl', import.meta.url),
            'utf8',
        );

        expect(markup).toContain('singleEntitySelector({');
        expect(markup).toContain("entity: 'query'");
        expect(markup).toContain('onChange: (change) =>');
        expect(markup).toContain("$dispatch('table-query-selected', change.added[0].raw)");
        expect(markup).toContain("$dispatch('table-query-cleared')");
        expect(markup).not.toContain('onSelect: (q)');
        expect(markup).not.toContain('onRemove: ()');
        expect(markup).not.toContain("url: '/v1/queries'");
        expect(markup).not.toContain('standalone: true');
    });

    test('paste upload uses explicit profiles and derives store values from atomic changes', () => {
        const markup = readFileSync(
            new URL('../../templates/partials/pasteUpload.tpl', import.meta.url),
            'utf8',
        );

        expect(tagFieldSelector).toBeTypeOf('function');
        expect(creatableEntitySelector).toBeTypeOf('function');
        expect(markup).toContain('tagFieldSelector({');
        expect(markup).toContain("usage: 'resource'");
        expect(markup).toContain('singleEntitySelector({');
        expect(markup).toContain("entity: 'resourceCategory'");
        expect(markup).toContain('creatableEntitySelector({');
        expect(markup).toContain("entity: 'series'");
        expect(markup.match(/onChange: \(change\) =>/g)).toHaveLength(4);
        expect(markup).toContain('$store.pasteUpload.tags = change.current.map');
        expect(markup).toContain('$store.pasteUpload.categoryId = change.current[0]?.raw.ID || null');
        expect(markup).toContain('$store.pasteUpload.seriesId = change.current[0]?.raw.ID || null');
        expect(markup).toContain("entity: 'category'");
        expect(markup).toContain('$store.pasteUpload.groupCategoryId = change.current[0]?.raw.ID || null');
        expect(markup).not.toContain('x-effect="$store.pasteUpload');
        expect(markup).not.toContain('selectedResults: []');
        expect(markup).not.toContain('standalone: true');
    });

    test('entity picker filters use the dynamic profile and translate changes through the store', () => {
        const markup = readFileSync(
            new URL('../../templates/partials/entityPickerFilters.tpl', import.meta.url),
            'utf8',
        );

        expect(markup).toContain('dynamicEntitySelector({');
        expect(markup).toContain('searchUrl: filter.endpoint');
        expect(markup).toContain('multiple: filter.multiple');
        expect(markup).toContain('$store.entityPicker.applyFilterChange(filter.key, filter.multiple, change, view.id)');
        // A nested confirmation targets its retained parent's identity. Closing
        // the session destroys its views instead of broadcasting a child reset.
        expect(markup).not.toContain('@entity-picker-closed.window');
        expect(markup).not.toContain('standalone: true');
        expect(markup).not.toContain('onSelect: (item)');
        expect(markup).not.toContain('onRemove: (item)');
        expect(markup).not.toContain('selectedResults: []');
        expect(markup).not.toContain('url: filter.endpoint');
    });

    test('a dynamic single-value filter selector replaces its selection atomically', () => {
        const alpha = { ID: 1, Name: 'Alpha' };
        const beta = { ID: 2, Name: 'Beta' };
        const onChange = vi.fn();
        const selector = mount(dynamicEntitySelector({
            searchUrl: '/v1/categories',
            entity: 'category',
            multiple: false,
            onChange,
        }) as ProfiledSelector);

        expect(selector.max).toBe(1);

        selector._core.dispatch({
            type: 'select-option',
            option: { key: alpha.ID, label: alpha.Name, raw: alpha },
        });
        selector._core.dispatch({
            type: 'select-option',
            option: { key: beta.ID, label: beta.Name, raw: beta },
        });

        expect(onChange).toHaveBeenCalledTimes(2);
        expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({
            current: [{ key: 2, label: 'Beta', raw: beta }],
            removed: [{ key: 1, label: 'Alpha', raw: alpha }],
            added: [{ key: 2, label: 'Beta', raw: beta }],
        }));
        // Runtime filters never serialize into a form, so no aggregate form event is dispatched.
        expect(selector.$dispatch).not.toHaveBeenCalled();
        selector.destroy();
    });

    test('a dynamic multi-value filter selector accumulates and clears through commands', () => {
        const alpha = { ID: 1, Name: 'Alpha' };
        const beta = { ID: 2, Name: 'Beta' };
        const onChange = vi.fn();
        const selector = mount(dynamicEntitySelector({
            searchUrl: '/v1/tags',
            entity: 'tag',
            multiple: true,
            onChange,
        }) as ProfiledSelector);

        expect(selector.max).toBe(0);

        for (const raw of [alpha, beta]) {
            selector._core.dispatch({
                type: 'select-option',
                option: { key: raw.ID, label: raw.Name, raw },
            });
        }
        expect(selector.selectedResults).toEqual([alpha, beta]);

        // The picker's close-time reset is silent: it clears state without re-notifying filters.
        onChange.mockClear();
        selector.clearSelection();
        expect(selector.selectedResults).toEqual([]);
        expect(onChange).not.toHaveBeenCalled();
        selector.destroy();
    });

    test('lightbox quick slots use the non-creatable multi-tag profile', () => {
        const markup = readFileSync(
            new URL('../../templates/partials/lightbox.tpl', import.meta.url),
            'utf8',
        );

        expect(markup).toContain('multiEntitySelector({');
        expect(markup).toContain("tagSuggestions: { usage: 'resource' }");
        expect(markup).toContain('selected: tags.map(t => ({ID: t.id, Name: t.name}))');
        expect(markup).toContain('change.added.forEach(option => $store.lightbox.addTagToSlot(idx, option.raw))');
        expect(markup).not.toContain('onSelect: (tag) => { $store.lightbox.addTagToSlot(idx, tag); }');
        expect(markup).not.toContain('selectedResults: tags.map');
    });

    test('lightbox tag editor uses the tag-editor profile and its association adapter', () => {
        const markup = readFileSync(
            new URL('../../templates/partials/lightbox.tpl', import.meta.url),
            'utf8',
        );

        expect(markup).toContain('tagEditorSelector({');
        expect(markup).toContain("usage: 'resource'");
        expect(markup).toContain('association: $store.lightbox.tagAssociationAdapter()');
        expect(markup).toContain('pendingIds.has(String(tag.ID))');
        expect(markup).toContain('failedIds.has(String(tag.ID))');
        expect(markup).not.toContain('$store.lightbox.saveTagAddition(tag)');
        expect(markup).not.toContain('$store.lightbox.saveTagRemoval(tag)');
        expect(markup).not.toContain('standalone: true');
    });

    test('tag editor selection persists through the association adapter and exposes pending keys', async () => {
        const alpha = { ID: 1, Name: 'Alpha' };
        let resolveAdd: () => void = () => undefined;
        const add = vi.fn(() => new Promise<void>((resolve) => { resolveAdd = resolve; }));
        const remove = vi.fn(() => Promise.resolve());
        const selector = mount(tagEditorSelector({
            usage: 'resource',
            association: { add, remove },
        }) as ProfiledSelector);

        selector._core.dispatch({
            type: 'select-option',
            option: { key: alpha.ID, label: alpha.Name, raw: alpha },
        });

        expect(add).toHaveBeenCalledWith(alpha, expect.any(AbortSignal));
        expect([...selector.pendingIds]).toEqual(['1']);
        // The adapter's accessors must survive the bridge composition.
        expect(Object.getOwnPropertyDescriptor(selector, 'optionCount')?.get).toBeTypeOf('function');

        resolveAdd();
        await Promise.resolve();
        await Promise.resolve();
        expect([...selector.pendingIds]).toEqual([]);
        selector.destroy();
    });

    test('tag editor syncEntityTags resets across resources and reconciles within one', () => {
        const alpha = { ID: 1, Name: 'Alpha' };
        const beta = { ID: 2, Name: 'Beta' };
        let resolveAdd: () => void = () => undefined;
        const add = vi.fn(() => new Promise<void>((resolve) => { resolveAdd = resolve; }));
        const selector = mount(tagEditorSelector({
            usage: 'resource',
            selected: [alpha],
            association: { add, remove: vi.fn(() => Promise.resolve()) },
        }) as ProfiledSelector);

        // First effect run adopts the current resource without discarding its seeded tags.
        selector.syncEntityTags(10, [alpha]);
        expect(selector.selectedResults).toEqual([alpha]);

        // Another surface applied Beta to the same resource: reconciled, and the untouched
        // in-flight write for a different key would survive.
        selector.syncEntityTags(10, [alpha, beta]);
        expect(selector.selectedResults).toEqual([alpha, beta]);

        // Navigating to another resource replaces the whole selection.
        selector.syncEntityTags(11, [beta]);
        expect(selector.selectedResults).toEqual([beta]);
        expect(add).not.toHaveBeenCalled();
        void resolveAdd;
        selector.destroy();
    });

    test('tag editor syncEntityTags drops a query typed for the previous entity', () => {
        const selector = mount(tagEditorSelector({
            usage: 'resource',
            selected: [],
            association: { add: vi.fn(() => Promise.resolve()), remove: vi.fn(() => Promise.resolve()) },
        }) as ProfiledSelector);
        const input = { value: '', dispatchEvent: vi.fn() };
        selector.$refs.autocompleter = input as unknown as HTMLElement;

        selector.syncEntityTags(10, []);
        input.value = 'fo';
        selector._core.dispatch({ type: 'open' });
        expect(selector._core.getSnapshot().isOpen).toBe(true);

        // Re-syncing the same entity leaves the query alone.
        selector.syncEntityTags(10, []);
        expect(input.value).toBe('fo');

        // Navigating to another entity clears it, in the core too, and closes its results.
        selector.syncEntityTags(11, []);
        expect(input.value).toBe('');
        expect(selector._core.getSnapshot().query).toBe('');
        expect(selector._core.getSnapshot().isOpen).toBe(false);

        // While the field is being typed in, the list stays open, so the next keystroke
        // still shows results.
        (document as unknown as { activeElement: unknown }).activeElement = input;
        input.value = 'su';
        selector._core.dispatch({ type: 'open' });
        selector._core.dispatch({ type: 'set-query', query: 'su' });
        selector.syncEntityTags(12, []);
        expect(input.value).toBe('');
        expect(selector._core.getSnapshot().query).toBe('');
        expect(selector._core.getSnapshot().isOpen).toBe(true);
        selector.destroy();
    });

    test('association writes for one tag are serialized so the last transition wins', async () => {
        const alpha = { ID: 1, Name: 'Alpha' };
        const calls: string[] = [];
        let releaseFirst!: () => void;
        const first = new Promise<void>((resolve) => { releaseFirst = resolve; });
        (globalThis.fetch as unknown as ReturnType<typeof vi.fn>).mockImplementation((url: string) => {
            calls.push(url);
            // Hold the add open so the remove that supersedes it has to wait.
            return calls.length === 1
                ? first.then(() => ({ ok: true, status: 200 }))
                : Promise.resolve({ ok: true, status: 200 });
        });

        const selector = mount(tagEditorSelector({
            usage: 'resource',
            addUrl: '/v1/resources/addTags',
            removeUrl: '/v1/resources/removeTags',
            entityId: 7,
        }) as ProfiledSelector);

        selector._core.dispatch({
            type: 'select-option',
            option: { key: alpha.ID, label: alpha.Name, raw: alpha },
        });
        selector._core.dispatch({ type: 'remove-option', key: alpha.ID });

        // The adapter owns the transport: the remove must not race the add it
        // supersedes, or the server keeps whichever lands last rather than what
        // the reader last chose.
        await vi.waitFor(() => expect(calls).toEqual(['/v1/resources/addTags']));
        releaseFirst();
        await vi.waitFor(() =>
            expect(calls).toEqual(['/v1/resources/addTags', '/v1/resources/removeTags']),
        );

        selector.destroy();
    });

    test('the built-in URL adapter announces a failed write, but a caller adapter does not', async () => {
        const alpha = { ID: 1, Name: 'Alpha' };
        const ROLLBACK = 'Could not update tags; the change was undone.';
        const text = (component: ProfiledSelector) =>
            (component as unknown as { _liveRegion: { element: { textContent: string } } })
                ._liveRegion.element.textContent;
        const dispatchSelect = (component: ProfiledSelector) =>
            component._core.dispatch({
                type: 'select-option',
                option: { key: alpha.ID, label: alpha.Name, raw: alpha },
            });

        (globalThis.fetch as unknown as ReturnType<typeof vi.fn>).mockImplementation(() =>
            Promise.resolve({ ok: false, status: 500 }),
        );

        const sidebar = mount(tagEditorSelector({
            usage: 'resource',
            addUrl: '/v1/resources/addTags',
            removeUrl: '/v1/resources/removeTags',
            entityId: 7,
        }) as ProfiledSelector);
        dispatchSelect(sidebar);
        await vi.waitFor(() => expect(text(sidebar)).toBe(ROLLBACK));
        sidebar.destroy();

        // A caller-supplied adapter (the lightbox) announces its own failure, so
        // the generic rollback message must not be spoken a second time. Wait for
        // the rollback itself first, so the assertion is not passing because the
        // failure has not been processed yet.
        const caller = mount(tagEditorSelector({
            usage: 'resource',
            association: {
                add: () => Promise.reject(new Error('nope')),
                remove: () => Promise.resolve(),
            },
        }) as ProfiledSelector);
        dispatchSelect(caller);
        await vi.waitFor(() => expect(caller.selectedResults).toEqual([]));
        await new Promise((resolve) => setTimeout(resolve, 60));
        expect(text(caller)).not.toBe(ROLLBACK);
        caller.destroy();
    });

    test('a zero maximum keeps a multi-value field unlimited rather than blocking selection', () => {
        const alpha = { ID: 1, Name: 'Alpha' };
        const beta = { ID: 2, Name: 'Beta' };
        for (const selector of [
            mount(multiEntitySelector({
                entity: 'group',
                maximum: 0,
                form: { name: 'groups' },
            }) as ProfiledSelector),
            mount(tagFieldSelector({
                usage: 'group',
                maximum: 0,
                form: { name: 'tags' },
            }) as ProfiledSelector),
        ]) {
            for (const raw of [alpha, beta]) {
                selector._core.dispatch({
                    type: 'select-option',
                    option: { key: raw.ID, label: raw.Name, raw },
                });
            }

            expect(selector.selectedResults).toEqual([alpha, beta]);
            selector.destroy();
        }
    });

    test('a profiled form field resolves exact labels against its own catalog endpoint', async () => {
        const form = createForm();
        const selector = mount(singleEntitySelector({
            entity: 'group',
            form: { name: 'ownerId' },
        }) as ProfiledSelector, form);
        vi.mocked(fetch).mockResolvedValueOnce({
            ok: true,
            json: async () => [{ ID: 7, Name: 'Alpha' }],
        } as Response);

        const handle = selectorRegistry.get(form, 'ownerId')!;
        await expect(handle.resolveExactLabels(['alpha'], { silent: true })).resolves.toBe(true);

        expect(fetch).toHaveBeenCalledWith('/v1/groups?ExactName=alpha');
        expect(selector.selectedResults).toEqual([{ ID: 7, Name: 'Alpha' }]);
        selector.destroy();
    });

    test('a lean tag profile resolves exact labels against the suggestion endpoint', async () => {
        const form = createForm();
        const selector = mount(tagFieldSelector({
            usage: 'group',
            form: { name: 'tags' },
        }) as ProfiledSelector, form);
        vi.mocked(fetch).mockResolvedValueOnce({
            ok: true,
            json: async () => [{ ID: 3, Name: 'Beta' }],
        } as Response);

        const handle = selectorRegistry.get(form, 'tags')!;
        await expect(handle.resolveExactLabels(['beta'], { silent: true })).resolves.toBe(true);

        expect(fetch).toHaveBeenCalledWith('/v1/tags/suggest?ExactName=beta');
        expect(selector.selectedResults).toEqual([{ ID: 3, Name: 'Beta' }]);
        selector.destroy();
    });

    test('compare templates use single-entity profiles and local atomic listeners', () => {
        const resourceCompare = readFileSync(
            new URL('../../templates/compare.tpl', import.meta.url),
            'utf8',
        );
        const groupCompare = readFileSync(
            new URL('../../templates/groupCompare.tpl', import.meta.url),
            'utf8',
        );

        // The resource page reaches the profile through the shared field partial,
        // which supplies the chips and the combobox pattern; the group page still
        // declares it inline. Either way it is the single-entity profile with a
        // local change callback, never the withdrawn window-event approach.
        expect(resourceCompare).toMatch(/autocompleter\.tpl.*profile='single'/);
        expect(resourceCompare).toMatch(/onChange='onResource[12]Selected'/);
        expect(groupCompare).toContain('singleEntitySelector({');
        expect(groupCompare).toContain('onChange: (change) =>');

        // The partial wires the callback through an arrow, so the method name is
        // resolved when the change happens rather than while the x-data is being
        // evaluated — which is before the enclosing scope is necessarily on
        // Alpine's data stack, and a bare identifier silently reads undefined there.
        const fieldPartial = readFileSync(
            new URL('../../templates/partials/form/autocompleter.tpl', import.meta.url),
            'utf8',
        );
        expect(fieldPartial).toContain('onChange: (change) => {{ onChange }}(change)');

        for (const markup of [resourceCompare, groupCompare]) {
            expect(markup).not.toContain('standalone:');
            expect(markup).not.toContain('dispatchOnSelect');
            expect(markup).not.toMatch(/@[a-z0-9-]+\.window=/);
        }
    });
});
