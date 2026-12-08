import { selectorRegistry } from '../selector/selectorRegistry';

/**
 * Reads dependent search parameters off the surrounding form controls, given a parameter-name
 * -> control-name mapping. Called from inside a selector's `parameters` callback, so every
 * search re-reads the live DOM. Used by the relation form, where the type and the from/to group
 * searches each depend on what the other controls currently hold.
 *
 * With `scopeEl` (the selector's own element) the lookup is confined to `scopeEl.closest('form')`:
 *  - a name that belongs to a selector field in that form (`selectorRegistry.get(form, name)`)
 *    contributes the first selected item's ID as a string, or '' with no selection, so a search
 *    narrows while a value is picked and widens again when it is removed;
 *  - any other name contributes the value of the first matching input in the form (a plain
 *    hidden input such as RelationSideFrom);
 *  - a name that matches nothing contributes no key, so the parameter is omitted from the
 *    request rather than sent empty.
 * Narrowing never clears or invalidates a selection the user already made.
 *
 * A `scopeEl` that is not inside a form contributes nothing: it never falls back to the
 * document, where another form's controls could narrow it.
 *
 * Without `scopeEl` the old document-level behaviour is kept for any other caller: every control
 * with that name is visited and the last one wins. That includes the empty companion control a
 * selector renders, so such a caller is never narrowed.
 */
export function selectorFormParameters(mapping, scopeEl) {
    const form = scopeEl && typeof scopeEl.closest === 'function' ? scopeEl.closest('form') : null;
    const parameters = {};
    if (scopeEl && !form) return parameters;

    for (const [parameter, controlName] of Object.entries(mapping)) {
        if (!form) {
            document.querySelectorAll(`input[name=${controlName}]`).forEach((input) => {
                parameters[parameter] = input.value;
            });
            continue;
        }

        const handle = selectorRegistry.get(form, controlName);
        if (handle) {
            const first = handle.getRawValues()[0];
            parameters[parameter] = first && first.ID != null ? String(first.ID) : '';
            continue;
        }

        const input = form.querySelector(`input[name="${controlName}"]`);
        if (input) parameters[parameter] = input.value;
    }
    return parameters;
}
