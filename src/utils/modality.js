/**
 * Whether another modal dialog is already open.
 *
 * Two `aria-modal` dialogs open at once is a defect whichever way it paints: each
 * arms its own `x-trap`, and the reader ends up held by one while looking at the
 * other. This app has ten dialogs across `downloadCockpit.tpl`, `globalSearch.tpl`,
 * `pluginActionModal.tpl`, `pasteUpload.tpl`, `entityPicker.tpl`, `mrql.tpl`,
 * `json.tpl`, `menu.tpl`, `blockEditor.tpl` and `schemaEditorModal.tpl`.
 *
 * This lives here rather than on a component because it was on a component once.
 * The jobs cockpit grew the guard, and its own comment named `globalSearch.tpl` as a
 * dialog it could collide with — but the guard stayed on the cockpit, so Cmd+K with
 * the panel open still mounted a second dialog and a second trap. A rule that only
 * one side enforces is not a rule; sharing the implementation is what keeps the next
 * dialog from re-learning this.
 *
 * Note what this deliberately does not do: it does not decide a winner. The global
 * search dialog is `fixed inset-0 z-[60]` inside `.header`, which is itself a
 * stacking context at `z-index: 40`, so that `z-[60]` orders it against its header
 * siblings and not against the page. The jobs panel used to be in the same position
 * and is now teleported into `.overlays`, so the two are not even in the same
 * stacking context. "Who wins" is an accident of structure either way, which is
 * exactly why the rule is that neither opens over the other.
 */

/**
 * Whether an element is actually painted.
 *
 * Several of this app's overlays use `x-show`, so they stay in the document with
 * `display: none`. Querying for `[aria-modal]` alone would find them and refuse to
 * open anything, forever.
 */
export function isRendered(el) {
    if (!el || !el.isConnected) return false;
    if (typeof el.checkVisibility === 'function') return el.checkVisibility();
    return !!(el.offsetWidth || el.offsetHeight || el.getClientRects?.().length);
}

/**
 * The first painted `aria-modal` dialog, or null.
 *
 * `ignoreWithin` is the caller's own root, or several of them: on the paths that can
 * be reached while a component is already open, finding its own dialog would make it
 * refuse to do anything — including close.
 *
 * It takes a list because a component's dialog need not be inside its component root
 * any more. The jobs cockpit teleports its panel into `.overlays` while its `x-data`
 * root stays in the header, so "the caller's own markup" is two disjoint subtrees.
 * Nullish entries are dropped, which is what lets a caller pass an `$refs` entry
 * that exists only while it is open.
 */
/**
 * @param {Element | null | Array<Element | null | undefined>} [ignoreWithin]
 * @returns {Element | null}
 */
export function blockingModal(ignoreWithin = null) {
    const roots = (Array.isArray(ignoreWithin) ? ignoreWithin : [ignoreWithin]).filter(Boolean);
    const ignored = (el) => roots.some((root) => containsAcrossShadow(root, el));
    for (const el of document.querySelectorAll('[aria-modal="true"]')) {
        if (ignored(el)) continue;
        if (isRendered(el)) return el;
    }
    // A modal inside an open shadow root holding focus: the document scan above cannot see it.
    // Walk up from the deepest focused element, crossing shadow boundaries (focus sits on a control
    // inside the dialog, so checking only the element at each boundary would miss it).
    for (let node = deepActiveElement(); node; node = parentAcrossShadow(node)) {
        if (node.nodeType === 1 && typeof node.getAttribute === 'function' && isOpenModal(node) && !ignored(node)) return node;
    }
    // The image comparison's Help (y11n-image-compare, ADR 0012) blocks whatever has focus: a click
    // on the scripted fallback's backdrop can leave focus on <body> while Help stays open.
    for (const host of document.querySelectorAll('[data-compare-image] y11n-image-compare')) {
        const help = host.shadowRoot?.querySelector('dialog');
        if (help && isOpenModal(help) && !ignored(help)) return help;
    }
    return null;
}

/**
 * The open modal dialogs `el` stands in, innermost first. A native dialog raised from inside one
 * mounts in the innermost, so that dialog's focus trap still sees focus inside its own markup.
 *
 * @param {Element | null} el
 * @returns {Element[]}
 */
export function enclosingModals(el) {
    const modals = [];
    for (let node = el; node; node = parentAcrossShadow(node)) {
        if (node.nodeType === 1 && isOpenModal(node)) modals.push(node);
    }
    return modals;
}

/** `Node.contains()` that also looks inside open shadow roots below `root` */
function containsAcrossShadow(root, el) {
    for (let node = el; node; node = parentAcrossShadow(node)) {
        if (node === root) return true;
    }
    return false;
}

function parentAcrossShadow(node) {
    if (node.parentNode && node.parentNode.nodeType === 11 && node.parentNode.host) return node.parentNode.host;
    return node.parentNode && node.parentNode.nodeType !== 9 ? node.parentNode : null;
}

function deepActiveElement() {
    let el = document.activeElement;
    while (el && el.shadowRoot && el.shadowRoot.activeElement) el = el.shadowRoot.activeElement;
    return el;
}

/** A dialog shown modally (`:modal`, else `dialog[open]` where `:modal` is unsupported), or a rendered `[aria-modal]` */
function isOpenModal(el) {
    if (el.localName === 'dialog') {
        try {
            if (el.matches(':modal')) return true;
            if (el.getAttribute('aria-modal') === 'true' && el.hasAttribute('open')) return isRendered(el);
            return false;
        } catch {
            return el.hasAttribute('open') && isRendered(el);
        }
    }
    return el.getAttribute('aria-modal') === 'true' && isRendered(el);
}

/**
 * Tells a reader inside `modal` why what they asked for did not open over it,
 * shown and spoken inside that dialog.
 *
 * A live region outside an `aria-modal` dialog may go unheard while the dialog is
 * open, and a refusal that is only spoken leaves a sighted keyboard user with a
 * shortcut that simply did nothing. The notice is a status region at the end of
 * the dialog's markup, drawn at the bottom of the viewport (index.css
 * .modal-refusal) so it is seen however the dialog is scrolled. It is emptied and written a moment later, so the region exists
 * before its words change and the same refusal twice is heard twice. It leaves
 * when focus leaves the dialog for somewhere else on the page, as it does when
 * the dialog closes, and otherwise once it has been read (REFUSAL_SHOWN_MS): a
 * dialog that is hidden rather than removed would show it again when it next
 * opens.
 */
const REFUSAL_SHOWN_MS = 10000;

export function refuseOverModal(modal, message) {
    if (typeof modal?.querySelector !== 'function' || typeof document?.createElement !== 'function') return;
    let notice = modal.querySelector(':scope > [data-modal-refusal]');
    if (!notice) {
        notice = document.createElement('p');
        notice.setAttribute('data-modal-refusal', '');
        notice.setAttribute('role', 'status');
        notice.className = 'modal-refusal';
        // index.css does not reach into a shadow root (y11n's Help): carry the styles inline
        if (typeof ShadowRoot !== 'undefined' && modal.getRootNode?.() instanceof ShadowRoot) {
            notice.style.cssText =
                'position:sticky;bottom:0;margin:0.75rem 0 0;padding:0.5rem 1rem;border:1px solid #b45309;' +
                'border-radius:0.375rem;background:#fffbeb;color:#78350f;font-size:0.875rem;line-height:1.25rem;';
        }
        modal.append(notice);
        // Focus lost to nowhere (a click on the dialog's own background) is
        // not leaving it; focus handed to the page outside is.
        const leave = event => {
            if (!event.relatedTarget || modal.contains(event.relatedTarget)) return;
            modal.removeEventListener('focusout', leave);
            clearTimeout(notice._refusalTimer);
            notice.remove();
        };
        modal.addEventListener('focusout', leave);
        notice._refusalLeave = leave;
    }
    clearTimeout(notice._refusalTimer);
    notice.textContent = '';
    notice._refusalTimer = setTimeout(() => {
        if (!notice.isConnected) return;
        notice.textContent = message;
        notice._refusalTimer = setTimeout(() => {
            modal.removeEventListener('focusout', notice._refusalLeave);
            notice.remove();
        }, REFUSAL_SHOWN_MS);
    }, 50);
}
