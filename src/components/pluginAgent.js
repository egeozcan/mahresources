// A plugin's AI request, from the page's side (docs/plans/2026-12-30-plugin-agent.md): the
// `data-mah-agent` form, `window.mahAgent` for a page's own script, and the entry the action
// modal and the [action] button use. The review window itself is pluginAgent/agentWindow.js.
//
// A TypeError is a mistake of the page's author. Everything the person sees (refusals,
// provider errors, retries) happens inside the window and ends as `cancelled`.
import { focusedElement } from '../utils/focus.js';
import { blockingModal, enclosingModals } from '../utils/modality.js';
import { openAgentWindow } from './pluginAgent/agentWindow.js';
import { fillForm, readAgentForm, serverAddress } from './pluginAgent/agentForm.js';
import { shrinkPicture, tooLarge } from './pluginAgent/pictures.js';

let open = false;
// Safari does not focus a button that is clicked, so a request started from script would not
// know where it came from.
let lastPressed = null;

/** The multipart body of `prepare`. Throws a sentence for the person when the files are too much. */
async function requestBody({ target, params, files, resources, conversation }) {
    const ready = [];
    // One after the other: a phone cannot hold several decoded photos at once.
    for (const { field, file } of files) ready.push({ field, file: await shrinkPicture(file) });
    const tooMuch = tooLarge(ready);
    if (tooMuch) throw new Error(tooMuch);

    const body = new FormData();
    for (const [name, value] of Object.entries(target)) body.append(name, value);
    if (conversation) body.append('conversation', conversation);
    body.append('params', JSON.stringify(params));
    if (resources.length) body.append('resources', resources.join(','));
    if (ready.length) body.append('file_fields', JSON.stringify(ready.map(({ field }) => field)));
    for (const { file } of ready) body.append('file', file, file.name || 'file');
    return body;
}

/**
 * Opens the review window for a request. `target` is {task} or {action, entity}. Throws a
 * TypeError when nothing can be opened, and otherwise answers what openAgentWindow does.
 */
function start({ plugin, opener = null, objection, ...request }) {
    if (open) throw new TypeError('mahAgent: another request is still open on this page');
    const from = opener || focusedElement() || lastPressed;
    // On top of the dialog the button stands in, and inside it: its focus trap then sees focus
    // where it expects it.
    const around = enclosingModals(from);
    if (blockingModal(around.at(-1))) throw new TypeError('mahAgent: another modal dialog is open on this page');
    open = true;
    return openAgentWindow({
        plugin,
        body: () => requestBody(request),
        opener: from,
        mount: around[0] || document.body,
        objection,
    }).finally(() => { open = false; });
}

function taskName(name) {
    const [, plugin, task] = /^([^:\s]+):([^:\s]+)$/.exec(name) || [];
    if (!plugin) throw new TypeError(`mahAgent: "${name}" is not a task; write "plugin:task"`);
    return { plugin, target: { task } };
}

function resourceIds(ids) {
    const wrong = ids.find((id) => !Number.isSafeInteger(id) || id < 1);
    if (wrong !== undefined) throw new TypeError(`mahAgent: "${wrong}" is not a resource id`);
    return ids;
}

const RUN_OPTIONS = ['params', 'files', 'resources', 'conversation'];

function checkOptions(options, known) {
    const unknown = Object.keys(options).find((key) => !known.includes(key));
    if (unknown) throw new TypeError(`mahAgent: unknown option "${unknown}"`);
}

/** mahAgent.run('plugin:task', {params, files, resources, conversation}) */
async function run(name, options = {}) {
    checkOptions(options, RUN_OPTIONS);
    const { params = {}, files = [], resources = [], conversation } = options;
    if (!params || typeof params !== 'object' || Array.isArray(params)) throw new TypeError('mahAgent: params is an object');
    const list = files instanceof Blob ? [files] : [...files];
    if (list.some((file) => !(file instanceof Blob))) throw new TypeError('mahAgent: files is a list of files');
    return start({
        ...taskName(name),
        params,
        files: list.map((file) => ({ field: '', file })),
        resources: resourceIds([...resources]),
        conversation,
    });
}

// The picker filters by exact type. Text carries the charset it was recognized with.
const text = (...types) => types.flatMap((type) => [type, `${type}; charset=utf-8`]);
const PICKER_TYPES = {
    image: ['image/jpeg', 'image/png', 'image/webp', 'image/gif', 'image/heic', 'image/heif', 'image/avif', 'image/tiff', 'image/bmp', 'image/jxl'],
    pdf: ['application/pdf'],
    text: text('text/plain', 'text/markdown', 'text/csv', 'text/tab-separated-values', 'text/html', 'text/xml', 'text/calendar', 'text/vcard', 'application/json'),
};

/** mahAgent.pickResources({accept, max}): the host's resource picker; ids, none when it was closed. */
async function pickResources(options = {}) {
    checkOptions(options, ['accept', 'max']);
    const { accept, max } = options;
    const kinds = accept === undefined ? [] : [accept].flat();
    const wrong = kinds.find((kind) => !Object.hasOwn(PICKER_TYPES, kind));
    if (wrong !== undefined) throw new TypeError(`mahAgent: accept takes image, pdf and text, not "${wrong}"`);
    if (max !== undefined && (!Number.isSafeInteger(max) || max < 1)) throw new TypeError('mahAgent: max is a number from 1');
    // The picker is an ordinary overlay: it would open below a native dialog, and fight any other for the focus.
    if (open || blockingModal()) throw new TypeError('mahAgent: another modal dialog is open on this page');
    return new Promise((resolve) => {
        let picked = [];
        // Alpine takes the overlay away a frame later, and what a page does next is mostly to
        // run a task with these ids, which refuses to open beside another dialog.
        const settle = () => { if (blockingModal()) setTimeout(settle, 20); else resolve(picked); };
        window.Alpine.store('entityPicker').open({
            entityType: 'resource',
            lockedFilters: { content_types: kinds.flatMap((kind) => PICKER_TYPES[kind]) },
            multiSelect: max !== 1,
            maximum: max,
            onConfirm: (ids) => { picked = ids; },
            onClose: () => setTimeout(settle),
        });
    });
}

const goTo = (address) => window.location.assign(address);

/** What a form does with its result, unless a listener of `mah-agent-done` takes it. */
function deliver(form, result, conversation) {
    const done = new CustomEvent('mah-agent-done', { bubbles: true, cancelable: true, detail: { result, conversation } });
    if (!form.dispatchEvent(done)) return;
    const { redirect, fields } = result || {};
    const address = serverAddress(redirect);
    if (address) {
        goTo(address);
        return;
    }
    if (redirect !== undefined) console.error('mah-agent: redirect has to be a path of this server, not', redirect);
    if (fields && typeof fields === 'object') {
        const selector = form.dataset.mahAgentFill;
        const target = selector && document.querySelector(selector);
        if (target instanceof HTMLFormElement) fillForm(target, fields);
        else console.error('mah-agent: data-mah-agent-fill names no form on this page:', selector);
    } else if (redirect === undefined) {
        console.error('mah-agent: the result has neither fields nor redirect, so nothing happens on the page', result);
    }
}

async function submitForm(form, submitter) {
    const request = readAgentForm(form, submitter);
    resourceIds(request.resources);
    const { status, result, conversation } = await start({
        ...taskName(form.dataset.mahAgent),
        ...request,
        opener: submitter || focusedElement() || form,
    });
    if (status === 'done') deliver(form, result, conversation);
    else if (status === 'expired') form.dispatchEvent(new CustomEvent('mah-agent-expired', { bubbles: true }));
}

/**
 * Starts the task of a plugin action (`agent` in its definition) on one entity and follows its
 * redirect. An action has no page of the plugin's to hand another result to, so one without a
 * redirect is told in the window.
 */
export async function runAgentAction({ plugin, action, label, entityType, entityId, params, opener }) {
    const { status, result } = await start({
        plugin,
        target: { action, entity: `${entityType}:${entityId}` },
        params,
        files: [],
        resources: [],
        opener,
        objection: (answer) => {
            if (serverAddress(answer?.redirect)) return '';
            console.error(`mah-agent: the task of action "${action}" of ${plugin} has to return a redirect to a path of this server`, answer);
            return `The answer is there, but “${label}” names no page to show it on. This is a mistake in the plugin.`;
        },
    });
    if (status === 'done') goTo(serverAddress(result.redirect));
}

/** Installs window.mahAgent and the forms, and takes up a press the layout's inline script held back. */
export function setupPluginAgent() {
    window.mahAgent = Object.freeze({ run, pickResources });
    document.addEventListener('click', (event) => {
        lastPressed = event.target instanceof Element ? event.target.closest('button, a[href], input, summary, [tabindex]') : null;
    }, true);
    const take = (form, submitter) => {
        submitForm(form, submitter).catch((error) => console.error(error));
    };
    // Not in the capture phase: a page's own listener on the form may still say no.
    document.addEventListener('submit', (event) => {
        if (event.defaultPrevented || !event.target.hasAttribute?.('data-mah-agent')) return;
        event.preventDefault();
        take(event.target, event.submitter);
    });
    const held = window.mahAgentHeld;
    if (held?.form.isConnected) take(held.form, held.submitter);
    delete window.mahAgentHeld;
}
