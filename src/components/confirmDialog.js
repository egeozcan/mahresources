import { focusedElement, restoreFocus } from '../utils/focus.js';
import { containFocus } from '../utils/containFocus.js';

/**
 * The app's destructive-confirmation dialog.
 *
 * This replaces `window.confirm` at every destructive site. `window.confirm` is
 * modal to the *browser*, not to the page, and that bought three properties for
 * free which a replacement has to re-earn or it is a downgrade:
 *
 *   1. It cannot be missed — no z-index, stacking context or scroll position hides it.
 *   2. It cannot be dismissed by accident — no stray click, no click-through.
 *   3. It traps focus by construction and returns focus where it came from.
 *
 * So: the dialog lives in `.overlays` (z-index 41, above the `.header` stacking
 * context at 40), it keeps focus inside with `containFocus` (it used `x-trap`
 * until a confirm answered within x-trap's 15ms arming delay was found to leave
 * an armed trap behind), a backdrop click does **not** dismiss it,
 * and `_applyInert` makes the rest of the page genuinely inert rather than merely
 * covered. `x-trap.inert` is *not* enough for that last one — it sets
 * `aria-hidden="true"` on siblings, which hides the page from the accessibility
 * tree but leaves it clickable and focusable.
 *
 * The 2026-07-29 UI bug hunt found two focus-trap defects in this app's own
 * modals, which is why the focus return is owned here rather than by `x-trap`:
 * `x-trap` restores to whatever had focus when it armed, and for an action inside
 * a menu that has since closed, that node is unfocusable and the reader lands on
 * `<body>`. `.noreturn` plus a component-owned restore is the pattern this
 * codebase settled on (see `templates/partials/pluginActionModal.tpl`).
 */

const DEFAULT_TITLE = 'Confirm';
const DEFAULT_CONFIRM_LABEL = 'Confirm';
const DEFAULT_CANCEL_LABEL = 'Cancel';
// The dismiss label when the confirm button already reads "Cancel", as a Job's
// Cancel command does: two buttons with one name cannot be told apart by ear, by
// voice control, or at a glance.
const DISTINCT_CANCEL_LABEL = 'Go back';

// Outside the store on purpose: Alpine wraps store objects in a reactive proxy,
// and a native ResizeObserver reached through one throws "Illegal invocation".
let scrollWatch = null;
function stopScrollWatch() {
    scrollWatch?.disconnect();
    scrollWatch = null;
}

export function registerConfirmDialogStore(Alpine) {
    Alpine.store('confirmDialog', {
        isOpen: false,
        message: '',
        title: DEFAULT_TITLE,
        confirmLabel: DEFAULT_CONFIRM_LABEL,
        cancelLabel: DEFAULT_CANCEL_LABEL,
        // Whether the confirming button is styled as destructive. Most callers
        // confirm a deletion, so it is the default; a confirmation for work that
        // destroys nothing (starting a download now, dismissing from a list)
        // passes false and gets the ordinary accent instead of the warning red.
        destructive: true,
        // An optional third button between Cancel and Confirm that does something and
        // leaves the dialog open (the note editor's Discard offers Copy text), and what
        // it said when it finished (a polite status line).
        extraLabel: '',
        extraNote: '',
        _extraRun: null,

        _resolve: null,
        _opener: null,
        // Where focus goes when the opener is gone by the time the dialog closes
        // (a live update removed it underneath): an element, or a function
        // answering one then.
        _fallback: null,
        // Only the elements *this* dialog made inert, so an element that was
        // already inert for another reason is left exactly as it was found.
        _inerted: [],
        _containment: null,

        /**
         * Ask the reader to confirm, and resolve true only if they accept.
         *
         * Resolves false for every other outcome — Escape, the Cancel button, or a
         * second `ask()` arriving while one is already open. False meaning "do not
         * proceed" is the safe default for a destructive action: the failure mode
         * of a bug here must be that nothing happens, never that something is
         * destroyed without being confirmed.
         */
        ask(message, { title, confirmLabel, cancelLabel, destructive = true, fallbackFocus = null, opener = null, extra = null } = {}) {
            if (this.isOpen) return Promise.resolve(false);

            this.extraLabel = extra?.label || '';
            this._extraRun = extra?.run || null;
            this.extraNote = '';
            this.destructive = destructive !== false;
            this.message = message || 'Are you sure?';
            this.title = title || DEFAULT_TITLE;
            this.confirmLabel = confirmLabel || DEFAULT_CONFIRM_LABEL;
            this.cancelLabel = cancelLabel || DEFAULT_CANCEL_LABEL;
            if (this.cancelLabel.trim().toLowerCase() === this.confirmLabel.trim().toLowerCase()) {
                this.cancelLabel = DISTINCT_CANCEL_LABEL;
            }
            // No trigger event to capture: `ask` is reached from a submit handler,
            // not from a click, so `captureTrigger` has no `currentTarget` to read.
            // After a click on a submit button that button is the active element,
            // which is exactly the control to come back to.
            //
            // An explicit `opener` wins: WebKit does not focus a button on a
            // pointer click, so the active element is <body> there and Cancel
            // would strand focus. A submit handler passes SubmitEvent.submitter.
            this._opener = opener?.nodeType === 1 ? opener : focusedElement();
            this._fallback = fallbackFocus;
            this.isOpen = true;

            return new Promise((resolve) => {
                this._resolve = resolve;
            });
        },

        accept() {
            this._settle(true);
        },

        // The extra button: run it, show what it reports, keep the dialog open.
        async runExtra() {
            if (!this._extraRun) return;
            this.extraNote = (await this._extraRun()) || '';
        },

        cancel() {
            this._settle(false);
        },

        _settle(value) {
            if (!this.isOpen) return;
            const resolve = this._resolve;
            const opener = this._opener;
            const fallback = this._fallback;

            this.isOpen = false;
            this.extraLabel = '';
            this.extraNote = '';
            this._extraRun = null;
            this._resolve = null;
            this._opener = null;
            this._fallback = null;
            this._containment?.stop();
            this._containment = null;
            stopScrollWatch();
            this._releaseInert();

            // Restore focus only once Alpine has torn the dialog down.
            //
            // Measured, not assumed (when this dialog used x-trap): restoring
            // synchronously left the reader on <body>, because the dialog was still
            // mounted and focus moved now was pulled back inside, and then `x-if`
            // removed the subtree and focus fell to <body>. A macrotask runs after
            // Alpine's microtask-flushed effects, so by then the subtree is gone.
            setTimeout(() => {
                if (restoreFocus(opener, null) || !fallback) return;
                const target = typeof fallback === 'function' ? fallback() : fallback;
                if (target) restoreFocus(null, target);
            }, 0);

            if (resolve) resolve(value);
        },

        /**
         * Mount: the rest of the page inert, focus kept inside (containFocus,
         * not x-trap; see templates/partials/confirmDialog.tpl), and focus on
         * the autofocus button, which is Cancel.
         */
        _mount(dialogRoot) {
            this._applyInert(dialogRoot);
            this._containment?.stop();
            this._containment = containFocus(dialogRoot);
            dialogRoot?.querySelector('[autofocus]')?.focus();
            this._watchScroll(dialogRoot);
        },

        /**
         * Keep the message area keyboard-scrollable. A long user-authored name
         * makes it overflow and scroll with a pointer, but an element that only
         * scrolls is not a tab stop, so a keyboard reader could not reach the end
         * of a warning before confirming. While it overflows it becomes a labelled
         * region with tabindex 0 (containFocus visits it, after Confirm); when
         * nothing overflows it is left alone, so a short message adds no stop.
         * Observed, not measured once: x-text fills the message after _mount runs,
         * and a resize or rotation changes whether it overflows.
         */
        _watchScroll(dialogRoot) {
            stopScrollWatch();
            const region = dialogRoot?.querySelector('[data-confirm-scroll]');
            if (!region) return;
            const sync = () => {
                if (region.scrollHeight > region.clientHeight + 1) {
                    region.setAttribute('tabindex', '0');
                    region.setAttribute('role', 'region');
                    region.setAttribute('aria-labelledby', 'confirm-dialog-title');
                } else {
                    region.removeAttribute('tabindex');
                    region.removeAttribute('role');
                    region.removeAttribute('aria-labelledby');
                }
            };
            sync();
            if (typeof ResizeObserver !== 'function') return;
            scrollWatch = new ResizeObserver(sync);
            scrollWatch.observe(region);
            for (const child of region.children) scrollWatch.observe(child);
        },

        /**
         * Make everything except this dialog inert.
         *
         * Walks `<body>`'s children, and descends into the one that contains the
         * dialog (`.overlays`) so that a modal the confirm was opened *from* — the
         * block editor, the jobs panel — goes inert too. Without that descent the
         * confirm would be a dialog floating over a still-interactive dialog.
         */
        _applyInert(dialogRoot) {
            if (!dialogRoot) return;
            this._releaseInert();

            const ancestors = new Set();
            for (let el = dialogRoot; el && el !== document.body; el = el.parentElement) {
                ancestors.add(el);
            }

            const mark = (el) => {
                // Already inert for another reason: leave it alone, and leave it out
                // of the restore list so releasing does not clear someone else's.
                if (ancestors.has(el) || el.inert) return;
                el.inert = true;
                this._inerted.push(el);
            };

            for (const child of document.body.children) {
                if (ancestors.has(child)) {
                    for (const grandchild of child.children) mark(grandchild);
                } else {
                    mark(child);
                }
            }
        },

        _releaseInert() {
            for (const el of this._inerted) el.inert = false;
            this._inerted = [];
        },
    });
}

/**
 * Ask for confirmation from a plain module, outside an Alpine expression.
 *
 * Fails **closed**: if the store is missing the answer is "no". Every page layout
 * extends `layouts/base.tpl`, which includes the dialog, so a missing store means
 * something is broken — and the right behaviour when the confirmation mechanism is
 * broken is that the destructive action does not happen.
 */
export function askToConfirm(message, options) {
    // globalThis, not window: identical in the browser, and it keeps this reachable
    // from the unit suite, which runs in node with no `window` defined.
    const store = globalThis.Alpine?.store('confirmDialog');
    if (!store) {
        console.error('confirmDialog store is not registered; refusing to confirm', message);
        return Promise.resolve(false);
    }
    return store.ask(message, options);
}
