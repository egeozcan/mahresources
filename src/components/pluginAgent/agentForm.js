// The declarative side of a plugin's AI request: reading a `data-mah-agent` form, and filling
// the form its `data-mah-agent-fill` names with the answer.
import { createLiveRegion } from '../../utils/ariaLiveRegion.js';
import { enclosingModals, isRendered } from '../../utils/modality.js';

const FILLABLE = new Set(['INPUT', 'SELECT', 'TEXTAREA']);
const BUTTONS = new Set(['submit', 'button', 'reset', 'image']);

/** The form's data as the browser would send it, with the button that was pressed. */
function formData(form, submitter) {
    if (!submitter?.name) return new FormData(form);
    try {
        return new FormData(form, submitter);
    } catch {
        // Browsers before 2023 take no submitter.
        const data = new FormData(form);
        data.append(submitter.name, submitter.value);
        return data;
    }
}

/**
 * What a form asks with: `params` (strings; a list for a name that ends in [] or stands there
 * more than once), `files` in document order with the name of their input, `resources` and
 * `conversation` from its attributes.
 */
export function readAgentForm(form, submitter = null) {
    const values = new Map();
    const files = [];
    for (const [name, value] of formData(form, submitter)) {
        if (typeof value !== 'string') {
            // An empty file input still sends one file, without a name and without bytes.
            if (value.name || value.size) files.push({ field: name, file: value });
        } else if (name !== 'csrf_token') {
            values.set(name, [...(values.get(name) || []), value]);
        }
    }
    const params = Object.fromEntries([...values].map(
        ([name, all]) => [name, all.length > 1 || name.endsWith('[]') ? all : all[0]],
    ));
    const resources = (form.dataset.mahAgentResources || '').split(',').map((id) => id.trim()).filter(Boolean).map(Number);
    return { params, files, resources, conversation: form.dataset.mahAgentConversation || undefined };
}

/** Why a control is not filled in: the person has to be able to see it and to change it. */
function refusal(control) {
    const seen = typeof control.checkVisibility === 'function'
        ? control.checkVisibility({ checkVisibilityCSS: true, visibilityProperty: true })
        : isRendered(control);
    if (control.type === 'hidden' || !seen) return 'the field is hidden';
    if (control.type === 'password' || control.type === 'file') return `it is a ${control.type} field`;
    if (control.matches(':disabled') || control.closest('fieldset[disabled], [inert]')) return 'the field is disabled';
    if (control.readOnly) return 'the field is read-only';
    return '';
}

/** Ticks or selects what `wanted` names among `choices`; nothing changes when it names none of them. */
function choose(choices, wanted, set) {
    const missing = wanted.filter((value) => !choices.some((choice) => choice.value === value));
    if (missing.length && missing.length === wanted.length) return { kept: true, why: `there is no choice "${missing[0]}"` };
    for (const choice of choices) set(choice, wanted.includes(choice.value));
    return { why: missing.length ? `there is no choice "${missing.join('", "')}"` : '' };
}

/**
 * Sets the control, or the group of boxes, of one name. `why` says what did not fit, `kept`
 * that the control stays as it was.
 */
function setControls(controls, value) {
    const [first] = controls;
    const isList = Array.isArray(value);
    const items = (isList ? value : [value]).filter((item) => item !== null);
    const wanted = items.map(String);
    if (items.some((item) => typeof item === 'object')) {
        return { kept: true, why: 'it is neither a text, a number, a yes or no, nor a list of them' };
    }
    if (first.type === 'checkbox' && typeof value === 'boolean') {
        if (controls.length > 1) return { kept: true, why: 'a group of boxes takes a list' };
        first.checked = value;
        return { why: '' };
    }
    if (isList && !(first.type === 'checkbox' || first.multiple || first.tagName === 'TEXTAREA')) {
        return { kept: true, why: 'the field takes one value and not a list' };
    }
    if (first.type === 'checkbox' || first.type === 'radio') {
        return choose(controls, wanted, (box, on) => { box.checked = on; });
    }
    if (controls.length > 1) return { kept: true, why: 'more than one field has this name' };
    if (first.tagName === 'SELECT') {
        return choose([...first.options].filter((option) => !option.disabled), wanted, (option, on) => { option.selected = on; });
    }
    const text = wanted.join('\n');
    const before = first.value;
    first.value = text;
    // A date or a number field empties itself over what it cannot read.
    if (first.value === '' && text !== '') {
        first.value = before;
        return { kept: true, why: 'the field cannot hold such a value' };
    }
    return { why: '' };
}

const isBox = (control) => control.type === 'checkbox' || control.type === 'radio';

/** What a control holds, as a text that `restore` takes. */
function held(control) {
    if (isBox(control)) return String(control.checked);
    if (control.tagName === 'SELECT') return [...control.options].map((option) => (option.selected ? '1' : '0')).join('');
    return control.value;
}

function restore(control, value) {
    if (isBox(control)) control.checked = value === 'true';
    else if (control.tagName === 'SELECT') [...control.options].forEach((option, at) => { option.selected = value[at] === '1'; });
    else control.value = value;
}

/** For script that follows the form, such as x-model. Of radios a browser names only the one that is chosen. */
function tellOfChange(control) {
    if (control.type === 'radio' && !control.checked) return;
    control.dispatchEvent(new Event('input', { bubbles: true }));
    control.dispatchEvent(new Event('change', { bubbles: true }));
}

// What the last answer put into the controls of each form, and what they held before.
const fills = new WeakMap();

/**
 * Takes back what the last answer filled in and nobody has changed since. The second card has
 * no phone number, and must not be saved with that of the first.
 */
function takeBack(form) {
    for (const [control, { before, after }] of fills.get(form) || []) {
        if (held(control) === after) giveBack(control, before);
    }
    fills.delete(form);
}

function giveBack(control, before) {
    restore(control, before);
    tellOfChange(control);
    // No event says that none of the radios is chosen any more.
    if (control.type === 'radio' && !control.checked) control._x_model?.set('');
}

/** The controls of a form that take a value, as they are now: a page's script may make more. */
const fillable = (form) => [...form.elements].filter((control) => FILLABLE.has(control.tagName) && !BUTTONS.has(control.type));

// How often the page is given time to follow: "company" may show the box for a branch, and that its address.
const FILL_ROUNDS = 5;

/**
 * Puts the answer's fields into a form as values, never as markup, shows the form and moves
 * focus to the first control that took one. What the person cannot see or change is left
 * out: a card that says "id: 99" must not steer what they save. The page's script follows a
 * change only a moment later, so the form is looked at again until it stays as it is: a field
 * that is shown by then is filled in, and one that is hidden by then gets back what it held.
 */
export function fillForm(form, fields) {
    form.removeAttribute('hidden');
    takeBack(form);
    const fill = new Map();
    fills.set(form, fill);
    const filled = new Set();
    let waiting = Object.entries(fields).filter(([, value]) => value !== null);

    const say = (name, what, why) => console.warn(`mah-agent: "${name}" of the answer was ${what}: ${why}.`);
    const put = ([name, value]) => {
        const open = fillable(form).filter((control) => control.name === name && !refusal(control));
        if (!open.length) return true;
        const were = open.map(held);
        const { kept, why } = setControls(open, value);
        if (why) say(name, kept ? 'not filled in' : 'not wholly filled in', why);
        if (kept) return false;
        filled.add(open.find((box) => box.checked) || open[0]);
        const changed = open.filter((control, at) => held(control) !== were[at]);
        open.forEach((control, at) => { if (changed.includes(control)) fill.set(control, { before: were[at], after: held(control) }); });
        for (const control of changed.length ? changed : [open[0]]) tellOfChange(control);
        return false;
    };
    const takeOutHidden = () => {
        for (const [control, { before, after }] of fill) {
            const why = held(control) === after && refusal(control);
            if (!why) continue;
            fill.delete(control);
            filled.delete(control);
            giveBack(control, before);
            say(control.name, 'not filled in', why);
        }
    };

    const round = (left) => {
        if (fills.get(form) !== fill) return; // another answer came
        const were = [waiting.length, fill.size];
        takeOutHidden();
        waiting = waiting.filter(put);
        if (left && (left === FILL_ROUNDS || waiting.length !== were[0] || fill.size !== were[1])) {
            setTimeout(() => round(left - 1), 50);
            return;
        }
        for (const [name] of waiting) {
            const control = fillable(form).find((one) => one.name === name);
            say(name, 'not filled in', control ? refusal(control) : 'the form has no such field');
        }
        const open = fillable(form).filter((control) => !refusal(control));
        (open.find((control) => filled.has(control)) || open[0])?.focus();
        announceNear(form, filled.size ? 'Filled in. Check it before you save.' : 'Nothing was found to fill in.');
    };
    round(FILL_ROUNDS);
}

const regions = new WeakMap();

/** Says it through the page's live region, or, inside a modal dialog, through one that is heard there. */
function announceNear(element, message) {
    const [modal] = enclosingModals(element);
    if (!modal) {
        window.mahAnnounce?.(message);
        return;
    }
    let region = regions.get(modal);
    if (!region?.element.isConnected) regions.set(modal, region = createLiveRegion(modal));
    region.announce(message);
}

/** The full address of a path of this server, or null: `//host`, `/\host` and `javascript:` are none. */
export function serverAddress(path) {
    if (typeof path !== 'string' || !path.startsWith('/')) return null;
    try {
        const url = new URL(path, window.location.href);
        // The address and not the path goes to the browser: "/.//host" is a path here and would
        // be another server when read again.
        return url.origin === window.location.origin ? url.href : null;
    } catch {
        return null;
    }
}
