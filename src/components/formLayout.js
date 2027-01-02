import { selectorRegistry } from '../selector/selectorRegistry.ts';

const STATES = ['show', 'more', 'off'];

// The selectors of a field, by the key it has in the layout. The other fields hold their value
// in an input of their own.
const SELECTORS = {
    category: ['categoryId', 'NoteTypeId', 'ResourceCategoryId'],
    tags: ['tags'],
    groups: ['groups'],
    notes: ['notes'],
    owner: ['ownerId'],
    series: ['SeriesId'],
};

/** The stored Section Config of a chosen category. A note type carries it under its Go name. */
export const sectionConfigOf = (carrier) => carrier?.sectionConfig ?? carrier?.SectionConfig;

const isPlainObject = (value) => typeof value === 'object' && value !== null && !Array.isArray(value);
// An own property or undefined. It is read before it is checked: Alpine notices a read of a missing
// key, and so its later arrival, but not a hasOwn.
function own(object, key) {
    if (!isPlainObject(object)) return undefined;
    const value = object[key];
    return Object.hasOwn(object, key) ? value : undefined;
}

/**
 * The `form` part of a Section Config: what the create and edit forms call themselves and do with
 * the entity's own fields. Takes the stored JSON text or the object a selector carries. Anything
 * that is not understood counts as not said, like the rest of a Section Config.
 */
export function parseFormLayout(sectionConfig) {
    let config = sectionConfig;
    if (typeof config === 'string') {
        try { config = JSON.parse(config); } catch { config = null; }
    }
    const form = own(config, 'form');
    const fields = own(form, 'fields');
    const text = (value) => (typeof value === 'string' ? value.trim() : '');
    return {
        title: text(own(form, 'title')),
        field(key) {
            const entry = own(fields, key);
            const state = own(entry, 'state');
            return { state: STATES.includes(state) ? state : 'show', label: text(own(entry, 'label')) };
        },
    };
}

/**
 * Lays out a create or edit form the way the Section Config of its category says, and again when
 * another category is chosen. Sits on the "More fields" part of the form.
 *
 * Fields are moved and hidden, never taken out of the form, so a save sends what it always sent.
 * A field that is off but holds a value shows under More fields: nobody should save, or keep, a
 * value the form does not show.
 */
export function formLayout({ field }) {
    return {
        _unobserve: null,
        _form: null,
        _places: null,
        _onInvalid: null,

        init() {
            const root = this.$root;
            const form = root.closest('form');
            if (!form) return;
            this._form = form;
            // Where each field stood, so that the next category starts from the form as it was.
            this._places = [...form.querySelectorAll('[data-form-field]')].map((el) => {
                const place = document.createComment('');
                el.before(place);
                const labels = [...el.querySelectorAll('[data-form-label]')].map((label) => [label, label.textContent]);
                return { el, place, labels, key: el.dataset.formField };
            });
            this._apply(root.dataset.initialSectionConfig);
            this._unobserve = selectorRegistry.observe(form, field, ({ values }) => {
                this._apply(sectionConfigOf(values[0]), true);
            });
            // The browser cannot focus what is folded away. `invalid` does not bubble.
            this._onInvalid = (event) => { if (root.contains(event.target)) root.open = true; };
            form.addEventListener('invalid', this._onInvalid, true);
        },

        // `choosing` is a change of category. That field then stays where it is: somebody is in
        // it, and moving it would take the focus away.
        _apply(sectionConfig, choosing = false) {
            const layout = parseFormLayout(sectionConfig);
            const root = this.$root;
            const more = root.querySelector('[data-form-more]');
            for (const { el, place, labels, key } of this._places) {
                const { state, label } = layout.field(key);
                for (const [node, original] of labels) {
                    node.textContent = label || original;
                    // What a selector calls itself in a message of its own.
                    node.closest('[data-selector-title]')?.setAttribute('data-selector-title', (label || original).trim());
                }
                if (choosing && key === 'category') continue;
                const filled = this._filled(el, key);
                const stays = state === 'show' || key === 'name' || (key === 'category' && !filled);
                const folds = !stays && (state === 'more' || filled);
                el.hidden = !stays && !folds;
                if (folds) more.append(el);
                else if (place.nextSibling !== el) place.after(el);
            }
            for (const row of this._form.querySelectorAll('[data-form-row]')) {
                row.hidden = !row.querySelector('[data-form-field]:not([hidden])');
            }
            const names = [...more.children].map((el) => el.querySelector('[data-form-label]')?.textContent.trim());
            root.querySelector('[data-form-more-names]').textContent = names.length ? `: ${names.join(', ')}` : '';
            root.hidden = names.length === 0;
        },

        _filled(el, key) {
            if (el.querySelector('[data-form-filled]')) return true;
            for (const name of SELECTORS[key] || []) {
                const selector = selectorRegistry.get(this._form, name);
                if (selector) return selector.getRawValues().length > 0;
            }
            return [...el.querySelectorAll('input[name], textarea[name]')].some((input) => input.value.trim() !== '');
        },

        destroy() {
            this._unobserve?.();
            this._unobserve = null;
            if (this._onInvalid) this._form.removeEventListener('invalid', this._onInvalid, true);
            this._onInvalid = null;
        },
    };
}
