// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { selectorRegistry } from '../selector/selectorRegistry';
import { formLayout, parseFormLayout } from './formLayout.js';

let form: HTMLFormElement;
let root: HTMLDetailsElement;
let component: any;
const pickers: Record<string, unknown[]> = {};

const picker = (name: string) => selectorRegistry.register(form, name, {
    getRawValues: () => (pickers[name] ?? []) as any, replaceRawValues() {}, replaceByKeys() {}, resolveExactLabels: async () => true,
});
const field = (key: string) => form.querySelector<HTMLElement>(`[data-form-field="${key}"]`)!;
const folded = (key: string) => root.contains(field(key));
const layout = (fields: unknown, more: object = {}) => ({ form: { fields, ...more } });
function choose(...values: Array<Record<string, unknown>>) {
    pickers.categoryId = values;
    selectorRegistry.notifyChange(form, 'categoryId', { values, added: values, removed: [] } as any);
}
function start(sectionConfig: unknown) {
    root.dataset.initialSectionConfig = typeof sectionConfig === 'string' ? sectionConfig : JSON.stringify(sectionConfig);
    component = formLayout({ field: 'categoryId' });
    component.$root = root;
    component.init();
}

beforeEach(() => {
    for (const key of Object.keys(pickers)) delete pickers[key];
    document.body.innerHTML = `<form id="entity-form">
        <div data-form-field="category"><span data-form-label>Category</span></div>
        <div data-form-field="name"><label><span data-form-label>Name</span> *</label><input name="name"></div>
        <div data-form-field="url"><label data-form-label>URL</label><input name="URL" type="url"></div>
        <div data-form-row id="relations"><span>Relations</span>
            <div data-form-field="tags"><span data-form-label>Tags</span></div>
            <div data-form-field="groups"><span data-form-label>Groups</span></div>
        </div>
        <div data-form-field="owner"><span data-form-label>
            Owner
            </span><div data-selector-title="Owner"><label data-form-label>Owner</label></div></div>
        <div id="meta"></div>
        <details id="more" hidden><summary>More fields<span data-form-more-names></span></summary><div data-form-more></div></details>
    </form>`;
    form = document.querySelector('form')!;
    root = document.querySelector('details')!;
    for (const [name] of [['categoryId'], ['tags'], ['groups'], ['ownerId']]) picker(name);
});
afterEach(() => component?.destroy());

describe('formLayout', () => {
    test('without a layout nothing moves, and More fields stays away', () => {
        const shape = () => [...form.querySelectorAll('*')].map((el) => [el.tagName, el.textContent, el.parentElement?.tagName]);
        const before = shape();
        start('');
        expect(shape()).toEqual(before);
        expect(root.hidden).toBe(true);
        expect(folded('url')).toBe(false);
    });

    test('a field in "more" goes below, and is named on the closed part', () => {
        start(layout({ tags: { state: 'more' } }));
        expect(folded('tags')).toBe(true);
        expect(root.hidden).toBe(false);
        expect(root.open).toBe(false);
        expect(root.querySelector('summary')!.textContent).toBe('More fields: Tags');
        expect(document.getElementById('relations')!.hidden).toBe(false);
    });

    test('a row whose fields have all gone goes too', () => {
        start(layout({ tags: { state: 'more' }, groups: { state: 'off' } }));
        expect(document.getElementById('relations')!.hidden).toBe(true);
        expect(field('groups').hidden).toBe(true);
    });

    test('"off" hides an empty field, but one with a value shows under More fields', () => {
        form.querySelector<HTMLInputElement>('[name=URL]')!.value = 'https://example.org';
        pickers.groups = [{ ID: 3 }];
        start(layout({ url: { state: 'off' }, groups: { state: 'off' }, tags: { state: 'off' } }));
        expect(folded('url')).toBe(true);
        expect(field('url').hidden).toBe(false);
        expect(folded('groups')).toBe(true);
        expect(field('tags').hidden).toBe(true);
        expect(form.elements.namedItem('URL')).not.toBeNull();
    });

    test('every label of a field is renamed, and the name field cannot be put away', () => {
        start(layout({ owner: { label: 'Who does it' }, name: { label: 'What', state: 'off' } }));
        expect([...field('owner').querySelectorAll('[data-form-label]')].map((l) => l.textContent)).toEqual(['Who does it', 'Who does it']);
        expect(field('owner').querySelector('[data-selector-title]')!.getAttribute('data-selector-title')).toBe('Who does it');
        expect(field('name').hidden).toBe(false);
        expect(folded('name')).toBe(false);
        expect(field('name').textContent).toContain('What *');
    });

    test('a category that is not chosen stays where it is', () => {
        start(layout({ category: { state: 'more' } }));
        expect(folded('category')).toBe(false);
    });

    test('another category brings its own layout, and the old one is undone in place', () => {
        const order = () => [...form.querySelectorAll('[data-form-field]')].map((e) => (e as HTMLElement).dataset.formField);
        const original = order();
        start(layout({ url: { state: 'off' }, tags: { state: 'more' }, owner: { label: 'Holder' } }));
        choose({ ID: 2, sectionConfig: layout({ owner: { state: 'more' } }) });
        expect(folded('owner')).toBe(true);
        expect([...field('owner').querySelectorAll('[data-form-label]')].map((l) => l.textContent!.trim())).toEqual(['Owner', 'Owner']);
        expect(root.querySelector('summary')!.textContent).toBe('More fields: Owner');
        expect(folded('tags')).toBe(false);
        // A note type carries its config under the name of the Go field.
        choose({ ID: 3, SectionConfig: layout({ tags: { state: 'more' } }) });
        expect(folded('tags')).toBe(true);
        choose();
        expect(order()).toEqual(original);
        expect(field('url').hidden).toBe(false);
        expect(root.hidden).toBe(true);
    });

    test('the category field does not move while somebody is choosing in it', () => {
        const input = document.createElement('input');
        field('category').append(input);
        start('');
        input.focus();
        choose({ ID: 2, sectionConfig: layout({ category: { state: 'more', label: 'Kind' } }) });
        expect(folded('category')).toBe(false);
        expect(field('category').textContent).toBe('Kind');
        expect(document.activeElement).toBe(input);
    });

    test('a category field that is folded stays so when another category is chosen', () => {
        pickers.categoryId = [{ ID: 1 }];
        start(layout({ category: { state: 'off' }, tags: { state: 'more' } }));
        expect(folded('category')).toBe(true);
        root.open = true;
        choose();
        expect(folded('category')).toBe(true);
        expect(root.hidden).toBe(false);
        expect(root.open).toBe(true);
        expect(root.querySelector('summary')!.textContent).toBe('More fields: Category');
    });

    test('a field that says it has a value counts as filled', () => {
        field('owner').innerHTML = '<span data-form-label>Owner</span><p data-form-filled>outside your access</p>';
        start(layout({ owner: { state: 'off' } }));
        expect(folded('owner')).toBe(true);
    });

    test('a folded field that the browser refuses opens More fields', () => {
        start(layout({ url: { state: 'more' } }));
        form.querySelector('[name=URL]')!.dispatchEvent(new Event('invalid', { cancelable: true }));
        expect(root.open).toBe(true);
    });

    test('junk in the stored config is no layout', () => {
        for (const junk of ['', 'null', '{', '[]', '{"form":5}', '{"form":{"fields":[1]}}', '{"form":{"fields":{"url":7,"tags":{"state":"gone","label":4}}}}']) {
            const parsed = parseFormLayout(junk);
            expect(parsed.title).toBe('');
            expect(parsed.field('url')).toEqual({ state: 'show', label: '' });
            expect(parsed.field('tags')).toEqual({ state: 'show', label: '' });
            expect(parsed.field('constructor')).toEqual({ state: 'show', label: '' });
        }
    });
});
