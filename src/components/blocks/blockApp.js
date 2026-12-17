// The note page's side of a note app (docs/plans/2026-12-14-note-apps.md, "Note
// page UI"): the preview, the Exposure panel, the Approve dialog and the one-click
// narrowing controls. Everything the panel says about a grant comes from the
// server's summary (GET /v1/note/app); nothing here works out what a grant allows.
//
// The sandboxed iframe talks to /v1/note/app/call through public/noteAppHost.js,
// the same bridge the share page loads, so the two hosts cannot drift.
import { focusedElement, restoreFocus } from '../../utils/focus.js';
import { containFocus } from '../../utils/containFocus.js';
import { askToConfirm } from '../confirmDialog.js';
import { diffLines, foldUnchanged } from '../../utils/lineDiff.js';
import { markInvisible } from '../../utils/invisibleChars.js';

const PERMISSION_ORDER = ['list', 'create', 'update', 'delete'];
const MAX_DIFF_ROWS = 1500;

// Runtime accessibility rules the frame reports. The first three are exact and
// block publishing until a person acknowledges them; contrast is a heuristic.
const RULE_TEXT = {
    label: 'A form control has no accessible name',
    'image-alt': 'An image has no alt text',
    'button-name': 'A button has no accessible name',
    'color-contrast': 'Text with low color contrast (a warning that does not block publishing)',
};
const STRUCTURAL_RULES = new Set(['label', 'image-alt', 'button-name']);

let hostScript = null;

/** Load public/noteAppHost.js once and resolve with window.mahNoteAppHost. */
function loadHost(version) {
    if (window.mahNoteAppHost) return Promise.resolve(window.mahNoteAppHost);
    if (!hostScript) {
        hostScript = new Promise((resolve, reject) => {
            const el = document.createElement('script');
            el.src = '/public/noteAppHost.js' + (version ? '?v=' + encodeURIComponent(version) : '');
            el.onload = () => resolve(window.mahNoteAppHost);
            el.onerror = () => { hostScript = null; reject(new Error('The app host did not load')); };
            document.head.appendChild(el);
        });
    }
    return hostScript;
}

async function send(method, url, body) {
    const init = { method, headers: {} };
    if (body !== undefined) {
        init.headers['Content-Type'] = 'application/json';
        init.body = JSON.stringify(body);
    }
    let res;
    try {
        res = await fetch(url, init);
    } catch (e) {
        return { ok: false, status: 0, data: { error: 'The server did not answer.' } };
    }
    let data = null;
    try { data = await res.json(); } catch (e) { data = null; }
    return { ok: res.ok, status: res.status, data: data || {} };
}

/** The sentence an owner route's refusal carries, with validator paths when it has them. */
function describeError(r) {
    const d = r.data || {};
    let text = d.message || (typeof d.error === 'string' ? d.error : '') || 'Something went wrong.';
    if (Array.isArray(d.errors) && d.errors.length) {
        text += ' ' + d.errors.slice(0, 3).map((e) => (e.path ? e.path + ': ' : '') + e.message).join(' ');
    }
    return text;
}

function clone(v) { return JSON.parse(JSON.stringify(v)); }

/** What changes when the draft's accessibility check is replaced, so the dialog's tick can be cleared. */
function checkSignature(view) {
    return view ? view.draftContentHash + '|' + JSON.stringify(view.check || null) : '';
}

/** The question a 409 private_entries asks: the save would leave private values on notes nothing marks private. */
function privateEntriesText(d) {
    const n = Number(d && d.entries) || 0;
    const what = n ? n + (n === 1 ? ' entry note' : ' entry notes') : 'entry notes';
    return 'Saving this leaves ' + what + ' holding private fields, and nothing would mark those fields private any more, so a query could return them. ' +
        'Also remove the private fields from ' + (n ? (n === 1 ? 'that note' : 'those ' + n + ' notes') : 'those notes') +
        '? The notes themselves stay, with their other fields.';
}

/** The question a 409 grant_has_entries asks: removing or renaming a grant unlinks its entry notes from the app. */
function dropEntriesText(d) {
    const n = Number(d && d.entries) || 0;
    const names = Array.isArray(d && d.grants) && d.grants.length ? d.grants.join(', ') : 'a grant';
    const what = n ? n + (n === 1 ? ' entry' : ' entries') : 'its entries';
    return 'Saving this removes ' + names + ', which holds ' + what + '. The entry notes stay, but they lose their link to the app: ' +
        'they leave your entries view, visitors can no longer edit their own, and they stop counting toward the entry limit. ' +
        '(Renaming a grant removes the old name.) Remove the grant and unlink the entries?';
}

const MAX_HTML_BYTES = 512 << 10;
const byteLength = (text) => new TextEncoder().encode(text || '').length;

/** The editable form of the grants: what a PUT takes, from what GET returned. */
function grantsAsEditable(grants) {
    return JSON.stringify(grants.map((g) => ({ name: g.name, kind: g.kind, label: g.label, config: g.config })), null, 2);
}

function blankFieldForm() {
    return { name: '', type: 'string', required: false, private: false, maxLength: '', options: '', min: '', max: '', limit: '' };
}

/** A field value as one line of table text. */
function cellText(v) {
    if (v === undefined || v === null || v === '') return '';
    if (typeof v === 'object') return JSON.stringify(v);
    return String(v);
}

export function blockApp(blockSource, cfg) {
    return {
        cfg,
        view: null,
        loading: true,
        loadError: '',
        // One line for the live region and the visible message under the panel.
        message: '',
        messageIsError: false,
        busy: false,
        panelOpen: true,
        draftLoaded: false,
        liveShown: true,
        draftOpen: false,
        draftInteractive: false,
        // Maps keyed by grant name have no prototype: a grant may be named
        // `constructor`, and a plain object would answer for it with a function.
        limitDrafts: Object.create(null),
        // The code editor (edit mode): the draft's title and html as typed, and the
        // lint errors the last save was refused with.
        editor: { title: '', html: '', savedTitle: '', savedHtml: '', baseHash: '', conflict: false, busy: false, errors: [], status: '', statusIsError: false },
        // The grants editor: the grants as JSON, the versions it was loaded at (so a
        // concurrent change is a 409, never overwritten), and the dry-run result.
        grantsEditor: { text: '', savedText: '', versions: {}, conflict: false, busy: false, review: null, reviewedText: null, strip: null, drop: null, errors: [], status: '', statusIsError: false },
        // The widening forms, one per grant: add a field, raise the limit.
        widen: Object.create(null),
        publishedCode: null,
        approve: {
            open: false, step: 'grants', selected: {}, contentHash: '', picks: {}, share: false, ack: false, busy: false, error: '',
            findings: null, samples: {}, opener: null, containment: null, takeoverNote: '', diffError: '', diff: [], diffHidden: 0, diffRest: [], diffStats: null, metaChanges: [],
        },
        entries: {
            open: false, grant: null, data: null, page: 1, loading: false, error: '', busy: false, opener: null, containment: null, message: '',
        },
        _ready: null,
        _root: null,
        _unregisterSave: null,
        _lastCheckKey: '',
        _reloadSeq: 0,
        _reloadLatest: null,
        _wantPublished: false,
        _needFirst: false,
        _ownGrantSave: false,
        _entriesSeq: 0,
        _detach: {},

        get block() { return typeof blockSource === 'function' ? blockSource() : blockSource; },
        get blockId() { return this.block.id; },
        /**
         * The name this app's landmarks and frames go by: its title, and "Title (2)" for
         * the second app of the note with that title, as on the share page. Axe's
         * landmark-unique and frame-title-unique rules need names that differ.
         */
        get appLabel() {
            const titleOf = (b) => (b.content && b.content.title) || 'App';
            const title = this.view ? this.view.title : titleOf(this.block);
            const apps = this.cfg.appBlocks ? this.cfg.appBlocks() : [];
            let n = 1;
            for (const b of apps) {
                if (b.id === this.blockId) break;
                if (titleOf(b) === title) n++;
            }
            return n > 1 ? title + ' (' + n + ')' : title;
        },
        get frameBase() { return '/v1/note/app/frame?blockId=' + this.blockId; },
        get editing() { return !!this.cfg.isEditing && !!this.cfg.isEditing(); },
        get hasPublished() { return !!(this.view && this.view.publishedContentHash); },
        get authOff() { return !!this.view && !this.view.actingUserId; },
        get shareLink() {
            if (!this.view || !this.view.shareUrl) return '';
            return (this.cfg.shareUrlConfigured ? this.cfg.shareBaseUrl : '') + this.view.shareUrl;
        },

        init() {
            // The component's own element, kept for the save-status event: $el inside a
            // method is whichever element called it.
            this._root = this.$el;
            // The block editor shows this block's code saves like any block's: Retry
            // re-runs the save, Discard puts the saved code back.
            if (this.cfg.registerSaveHandlers) {
                this._unregisterSave = this.cfg.registerSaveHandlers({
                    retry: () => this.saveCode(),
                    discard: () => this.discardCode(),
                });
            }
            if (!this.cfg.canEdit) return;
            this._ready = this.reload(true).then(() => {
                // Not awaited: openApprove waits for _ready, which is this very chain.
                if (this.view && this.isDeepLink()) this.openApprove({ names: null, fromLink: true });
            });
        },

        // ---- Loading ---------------------------------------------------------

        /**
         * Read the app again. Reads can overlap (a save, the check report and the
         * dialog each reload), so the newest one wins: an older answer that arrives
         * last is dropped, and its caller gets the newest read's outcome. A read
         * that wants the published code (include=diff) makes any read after it ask
         * for it too, until one has landed, so the code is never cleared by a read
         * that did not ask for it.
         */
        reload(first = false, withPublished = false) {
            if (first) this._needFirst = true;
            if (withPublished) this._wantPublished = true;
            const include = this._wantPublished;
            const seq = ++this._reloadSeq;
            const run = this._applyReload(seq, include);
            this._reloadLatest = run;
            return run;
        },

        async _applyReload(seq, include) {
            const r = await send('GET', '/v1/note/app?blockId=' + this.blockId + (include ? '&include=diff' : ''));
            if (seq !== this._reloadSeq) return this._reloadLatest;
            this.loading = false;
            if (!r.ok) {
                this.loadError = describeError(r);
                return;
            }
            this.loadError = '';
            const savedCaps = Object.create(null);
            for (const g of this.view?.grants || []) {
                const cap = this.limitKey(g);
                if (cap) savedCaps[g.name] = g.config[cap];
            }
            const before = checkSignature(this.view);
            this.view = r.data;
            if (include) {
                this.publishedCode = r.data.published || null;
                this._wantPublished = false;
            }
            // A tick given for one check result does not carry to another.
            if (checkSignature(this.view) !== before) this.approve.ack = false;
            this.syncEditors();
            const drafts = Object.create(null);
            for (const g of this.view.grants) {
                const cap = this.limitKey(g);
                if (!cap) continue;
                // A limit the owner is typing survives a read that did not come from
                // their own save (the draft check reports and reloads on its own), as
                // typed text in the grants editor does.
                const typed = this.limitDrafts[g.name];
                const editing = typed !== undefined && g.name in savedCaps && typed !== savedCaps[g.name];
                drafts[g.name] = editing ? typed : g.config[cap];
            }
            this.limitDrafts = drafts;
            if (this._needFirst) {
                this._needFirst = false;
                const deep = this.isDeepLink();
                // Unreviewed code runs automatically so its accessibility check has a
                // result before anyone approves; it only ever sees sample data.
                this.draftLoaded = !this.hasPublished || deep || !this.view.check;
                this.draftOpen = !this.hasPublished || deep;
            }
        },

        /** Bring the code and grants editors up to date unless the owner is mid-edit. */
        syncEditors() {
            const v = this.view;
            const e = this.editor;
            if (e.title === e.savedTitle && e.html === e.savedHtml) {
                e.title = e.savedTitle = v.title;
                e.html = e.savedHtml = v.html;
                e.baseHash = v.draftContentHash;
                e.conflict = false;
            } else {
                e.savedTitle = v.title;
                e.savedHtml = v.html;
            }
            const ge = this.grantsEditor;
            const text = grantsAsEditable(v.grants);
            const versions = Object.create(null);
            for (const g of v.grants) versions[g.name] = g.version;
            if (ge.text === ge.savedText) {
                ge.text = text;
                ge.review = null;
                ge.reviewedText = null;
                ge.strip = null;
                ge.drop = null;
                ge.errors = [];
                ge.versions = versions;
                ge.conflict = false;
            } else if (this._ownGrantSave) {
                // This panel's own save moved the versions. Typed text stays, and it
                // is saved against them, not refused for a change the owner just made.
                ge.versions = versions;
            }
            ge.savedText = text;
            const forms = Object.create(null);
            for (const g of v.grants) forms[g.name] = this.widen[g.name] || blankFieldForm();
            this.widen = forms;
        },

        isDeepLink() {
            return new URLSearchParams(window.location.search).get('appApprove') === String(this.blockId);
        },

        say(text, isError = false) {
            this.message = text;
            this.messageIsError = isError;
        },

        // ---- Previews --------------------------------------------------------

        async attachPreview(section, mode) {
            let host;
            try { host = await loadHost(this.cfg.assetVersion); } catch (e) { this.say('The preview could not start.', true); return; }
            // The section can be unmounted while the script loads (Run draft, a remount).
            if (!section.isConnected) return;
            const frame = section.querySelector('iframe');
            if (!frame) return;
            this.detachPreview(mode);
            // The frame carries data-src, not src: attach starts it once it is counting
            // the frame's loads, so the app cannot navigate away before the host watches.
            // The draft this frame is about to run. Its check is a result for that
            // code, whatever the draft is by the time the report arrives.
            const ranHash = this.view && this.view.draftContentHash;
            this._detach[mode] = host.attach(frame, '/v1/note/app/call', 'preview');
            if (mode === 'draft') {
                section.addEventListener('noteapp:a11y', (e) => this.recordCheck(e.detail && e.detail.findings, ranHash));
            }
        },

        /** Take a preview's page-level listeners off the page, before its section goes or is mounted again. */
        detachPreview(mode) {
            const detach = this._detach[mode];
            delete this._detach[mode];
            if (detach) detach();
        },

        destroy() {
            this._unregisterSave?.();
            this.detachPreview('published');
            this.detachPreview('draft');
        },

        /**
         * Tell the block editor how a code save is going (it handles this event on its
         * root): status is saving, saved, idle or error, and an error carries the message the
         * block's error line shows. idle means there is no unsaved code any more (discarded,
         * loaded from the server, or reverted by hand), which clears an earlier error.
         */
        reportSave(status, message) {
            this._root?.dispatchEvent(new CustomEvent('block-save-status', {
                bubbles: true,
                detail: { id: this.blockId, status, message },
            }));
        },

        showDraft() {
            this.draftLoaded = true;
            this.draftOpen = true;
        },

        /**
         * Store the accessibility check of the draft preview. ranHash is the draft
         * the frame ran; a report that arrives after the draft changed describes
         * code that is no longer the draft, so it is dropped (the next Run draft
         * reports on the current one).
         */
        async recordCheck(findings, ranHash) {
            if (!Array.isArray(findings) || !ranHash) return;
            await this._ready;
            if (!this.view || this.view.draftContentHash !== ranHash) return;
            const hash = ranHash;
            const list = findings.map((f) => ({
                rule: f.rule,
                kind: STRUCTURAL_RULES.has(f.rule) ? 'structural' : 'contrast',
                count: f.count,
            }));
            const key = hash + JSON.stringify(list);
            if (key === this._lastCheckKey) return;
            const r = await send('POST', '/v1/note/app/check', { blockId: this.blockId, contentHash: hash, findings: list });
            // Only a stored report counts as sent: after a failure the next run reports again.
            if (r.ok) {
                this._lastCheckKey = key;
                await this.reload();
            }
        },

        ruleText(rule) { return RULE_TEXT[rule] || rule; },

        // ---- Panel text ------------------------------------------------------

        get statusHeading() {
            const v = this.view;
            if (!v) return '';
            if (v.paused) return 'Paused: visitors can view the app but every data request is refused.';
            if (!v.shared) return 'Not shared: only people who can edit this note can use it.';
            if (!this.shareLink) return 'Shared by another account; the link is not shown to you.';
            return 'Shared publicly at';
        },

        get inertGrants() {
            return this.view ? this.view.grants.filter((g) => g.state === 'enabled' && g.problem) : [];
        },

        get pendingGrants() {
            return this.view ? this.view.grants.filter((g) => g.state === 'pending') : [];
        },

        get publishedOn() {
            if (!this.view || !this.view.publishedAt) return '';
            return new Date(this.view.publishedAt).toLocaleDateString();
        },

        get healthLine() {
            const h = this.view && this.view.health;
            if (!h) return '';
            // The server counts per class / rule / code; a plain number is tolerated.
            const total = (v) => (v && typeof v === 'object'
                ? Object.values(v).reduce((n, x) => n + (Number(x) || 0), 0)
                : Number(v) || 0);
            const c = h.counters || {};
            const errs = total(c.scriptErrors);
            const refused = total(c.refused);
            const a11y = total(c.a11y);
            if (!errs && !refused && !a11y) return '';
            const recents = h.recentErrors || [];
            const recent = recents[recents.length - 1];
            const at = recent ? ' (' + recent.class + ' at line ' + recent.line + ')' : '';
            const n = (count, one, many) => count + ' ' + (count === 1 ? one : many);
            return 'Last 24 h (reported by visitors\' browsers, not verified): ' + n(errs, 'script error', 'script errors') + at +
                ', ' + n(refused, 'refused call', 'refused calls') + ', ' + n(a11y, 'accessibility problem', 'accessibility problems') + '.';
        },

        grantStateText(g) {
            if (g.state === 'enabled') return g.problem ? 'Enabled, not working' : 'Enabled';
            if (g.state === 'disabled') return 'Disabled';
            return 'Pending approval';
        },

        approvalText(g) {
            if (g.state !== 'enabled' || !g.approvedAt) return 'Proposed, not yet approved.';
            const when = new Date(g.approvedAt).toLocaleDateString();
            const who = g.approvedByName ? ' by ' + g.approvedByName : (g.approvedByUserId ? ' by user ' + g.approvedByUserId : '');
            return 'Approved' + who + ' on ' + when + '.';
        },

        entryCountText(g) {
            if (g.entryCount === undefined || g.entryCount === null) return '';
            const cfg = g.config || {};
            if (g.overCap) return g.entryCount + ' of ' + cfg.maxEntries + ' (over the cap; new entries are refused)';
            return g.entryCount + ' of ' + cfg.maxEntries + ' used';
        },

        // ---- The code editor (edit mode) ---------------------------------------

        get htmlBytes() { return byteLength(this.editor.html); },
        get htmlTooLarge() { return this.htmlBytes > MAX_HTML_BYTES; },
        get htmlSizeText() {
            return this.htmlBytes.toLocaleString('en-US') + ' of ' + MAX_HTML_BYTES.toLocaleString('en-US') + ' bytes';
        },
        get codeDirty() { return this.editor.title !== this.editor.savedTitle || this.editor.html !== this.editor.savedHtml; },

        async saveCode() {
            const e = this.editor;
            if (e.busy || this.htmlTooLarge) return;
            // Nothing to save (reverted by hand, or loaded from the server): a failure
            // reported earlier no longer applies, so Done must not keep refusing.
            if (!this.codeDirty) { this.reportSave('idle'); return; }
            // What is sent is what gets recorded as saved: typing while the request is
            // in flight leaves the editor dirty instead of being marked saved.
            const title = e.title;
            const html = e.html;
            const body = { blockId: this.blockId, baseHash: e.baseHash };
            if (title !== e.savedTitle) body.title = title;
            if (html !== e.savedHtml) body.html = html;
            e.busy = true;
            this.reportSave('saving');
            const r = await send('PUT', '/v1/note/app/content', body);
            e.busy = false;
            if (r.status === 422 && Array.isArray(r.data.errors) && r.data.errors.length) {
                e.errors = r.data.errors;
                e.status = r.data.errors.length === 1 ? 'Not saved: 1 problem to fix.' : 'Not saved: ' + r.data.errors.length + ' problems to fix.';
                e.statusIsError = true;
                this.reportSave('error', r.data.errors.length === 1 ? '1 problem to fix in the code' : r.data.errors.length + ' problems to fix in the code');
                return;
            }
            if (r.status === 409) {
                // Keep what was typed. Reloading refreshes the saved copy and the panel,
                // but not the base hash, so a second Save is refused until the owner chooses.
                e.errors = [];
                e.conflict = true;
                await this.reload();
                e.status = 'The code changed somewhere else after you opened it, so this was not saved. Your text is still here. Load the current code to see what changed (this discards what you typed), or copy your text first.';
                e.statusIsError = true;
                this.reportSave('error', 'The code changed somewhere else after you opened it');
                return;
            }
            if (!r.ok) {
                e.errors = [];
                e.status = describeError(r);
                e.statusIsError = true;
                this.reportSave('error', e.status);
                return;
            }
            e.errors = [];
            e.savedTitle = title;
            e.savedHtml = html;
            if (r.data.contentHash) e.baseHash = r.data.contentHash;
            this.reportSave('saved');
            await this.reload();
            e.status = this.hasPublished
                ? 'Code saved as a draft. Visitors keep running the published version until you publish.'
                : 'Code saved as a draft.';
            e.statusIsError = false;
            this.runDraft();
        },

        /** After a conflict: replace the typed text with the saved draft, once the owner agrees. */
        async loadCurrentCode() {
            const ok = await this.askConfirm('Load the current code? This discards what you typed in the code editor.', 'Load current code', true);
            if (!ok) return;
            await this.discardCode();
        },

        /** Put the saved draft's code back in the editor (the block editor's Discard changes). */
        async discardCode() {
            const e = this.editor;
            await this.reload();
            e.title = e.savedTitle = this.view.title;
            e.html = e.savedHtml = this.view.html;
            e.baseHash = this.view.draftContentHash;
            e.conflict = false;
            e.errors = [];
            e.status = 'Loaded the current code.';
            e.statusIsError = false;
            // The typed text that failed to save is gone, so the block has nothing left to retry.
            this.reportSave('idle');
        },

        /** Remount the published preview so it runs the code just published. */
        async restartLive() {
            this.detachPreview('published');
            this.liveShown = false;
            await new Promise((resolve) => setTimeout(resolve, 0));
            this.liveShown = true;
        },

        /** Run the saved draft again, in a fresh frame, against sample data. */
        async runDraft() {
            this.detachPreview('draft');
            this.draftLoaded = false;
            this.draftInteractive = false;
            // The section is an x-if: unmounting and mounting it again gives a new
            // frame and a new attach, which a frame reload would not.
            await new Promise((resolve) => setTimeout(resolve, 0));
            this.showDraft();
            // The button that was pressed went with the section; focus the new one,
            // unless the person has moved on (a save or typing keeps its own focus).
            this.focusWhenShown(() => document.querySelector('#note-app-draft-' + this.blockId + ' [data-testid="app-run-draft"]'));
        },

        /** Make the draft preview usable. The button that did it hides itself, so the frame takes focus. */
        interactWithDraft() {
            this.draftInteractive = true;
            this.focusWhenShown(() => document.querySelector('#note-app-draft-' + this.blockId + ' iframe'));
        },

        // ---- The grants editor (edit mode) -------------------------------------

        get grantsDirty() { return this.grantsEditor.text !== this.grantsEditor.savedText; },
        get grantsReviewIsCurrent() {
            const ge = this.grantsEditor;
            return !!ge.review && ge.reviewedText === ge.text;
        },

        reviewLabel(name) {
            const labels = this.grantsEditor.labels;
            return (labels && Object.hasOwn(labels, name) && labels[name]) || name;
        },

        /** Parse the textarea; on a mistake, list it and return null. */
        parseGrantsText(text = this.grantsEditor.text) {
            const ge = this.grantsEditor;
            let parsed;
            try {
                parsed = JSON.parse(text);
            } catch (err) {
                ge.errors = [{ path: '', message: 'The grants are not valid JSON: ' + err.message }];
                ge.review = null;
                return null;
            }
            if (!Array.isArray(parsed)) {
                ge.errors = [{ path: '', message: 'The grants must be a JSON list of {name, kind, label, config}.' }];
                ge.review = null;
                return null;
            }
            ge.labels = Object.create(null);
            for (const g of parsed) {
                if (g && typeof g === 'object' && typeof g.name === 'string') ge.labels[g.name] = typeof g.label === 'string' && g.label ? g.label : g.name;
            }
            return parsed;
        },

        /** The dry run: what saving these grants would do, with nothing written. */
        async reviewGrants() {
            const ge = this.grantsEditor;
            // The text the review is about: edits made while the dry run is in flight
            // are not covered by it, so saving them reviews again.
            const text = ge.text;
            const grants = this.parseGrantsText(text);
            if (!grants) return null;
            ge.busy = true;
            const dry = { blockId: this.blockId, grants, expectedVersions: ge.versions, dryRun: true };
            let r = await send('PUT', '/v1/note/app/grants', dry);
            ge.strip = null;
            ge.drop = null;
            // The dry run reports what a save would refuse; ask again as if the
            // private fields may go and the entries may be unlinked, so the review
            // still lists everything else. Saving asks the owner about each.
            const flags = {};
            for (let i = 0; i < 2 && r.status === 409; i++) {
                if (r.data.error === 'private_entries' && !flags.stripPrivateFields) {
                    ge.strip = { entries: r.data.entries, grants: r.data.grants };
                    flags.stripPrivateFields = true;
                } else if (r.data.error === 'grant_has_entries' && !flags.dropEntries) {
                    ge.drop = { entries: r.data.entries, grants: r.data.grants };
                    flags.dropEntries = true;
                } else break;
                r = await send('PUT', '/v1/note/app/grants', { ...dry, ...flags });
            }
            ge.busy = false;
            if (r.status === 409) {
                await this.grantsChangedUnderneath();
                return null;
            }
            if (!r.ok) {
                ge.strip = null;
                ge.drop = null;
                ge.errors = Array.isArray(r.data.errors) && r.data.errors.length ? r.data.errors : [{ path: '', message: describeError(r) }];
                ge.review = null;
                ge.reviewedText = null;
                ge.status = ge.errors.length === 1 ? 'Review found 1 problem.' : 'Review found ' + ge.errors.length + ' problems.';
                ge.statusIsError = true;
                return null;
            }
            ge.errors = [];
            ge.review = r.data;
            ge.reviewedText = text;
            ge.status = 'Review done: nothing has been saved yet.';
            ge.statusIsError = false;
            return r.data;
        },

        /**
         * A 409: the grants changed after the editor read them. With nothing typed the
         * editor just shows the current grants. With typed text it keeps it, and the
         * owner chooses when to drop it (loadCurrentGrants), as the code editor does.
         */
        async grantsChangedUnderneath() {
            const ge = this.grantsEditor;
            const typed = ge.text !== ge.savedText;
            await this.reload();
            if (!typed) {
                ge.status = 'Someone changed this app\'s grants after you opened the editor. It now shows the current grants; your edit was not saved.';
            } else {
                ge.conflict = true;
                ge.review = null;
                ge.reviewedText = null;
                ge.status = 'Someone changed this app\'s grants after you opened the editor, so your text was not saved and is still here. Load the current grants to carry on; that discards your text.';
            }
            ge.statusIsError = true;
        },

        /** After a conflict: replace the typed grants with the saved ones, once the owner agrees. */
        async loadCurrentGrants() {
            const ge = this.grantsEditor;
            const ok = await this.askConfirm('Load the current grants? This discards what you typed in the grants editor.', 'Load current grants', true);
            if (!ok) return;
            await this.reload();
            const text = grantsAsEditable(this.view.grants);
            const versions = Object.create(null);
            for (const g of this.view.grants) versions[g.name] = g.version;
            ge.text = ge.savedText = text;
            ge.versions = versions;
            ge.conflict = false;
            ge.review = null;
            ge.reviewedText = null;
            ge.strip = null;
            ge.errors = [];
            ge.status = 'Loaded the current grants.';
            ge.statusIsError = false;
        },

        async saveGrantsText() {
            const ge = this.grantsEditor;
            if (ge.busy) return;
            // One snapshot: the review, the confirmations and the save all use it.
            const text = ge.text;
            const review = ge.review && ge.reviewedText === text ? ge.review : await this.reviewGrants();
            if (!review) return;
            if ((review.takenOffline || []).length) {
                const names = review.takenOffline.map((n) => '\'' + this.reviewLabel(n) + '\'').join(', ');
                const ok = await this.askConfirm('Saving this takes ' + names + ' offline for visitors until you approve ' +
                    (review.takenOffline.length === 1 ? 'it' : 'them') + ' again.', 'Take offline and save', false);
                if (!ok) return;
            }
            let strip = false;
            if (ge.strip) {
                if (!(await this.askConfirm(privateEntriesText(ge.strip), 'Also remove the private fields', true))) return this.grantsNotConfirmed();
                strip = true;
            }
            let drop = false;
            if (ge.drop) {
                if (!(await this.askConfirm(dropEntriesText(ge.drop), 'Remove grant and unlink entries', true))) return this.grantsNotConfirmed();
                drop = true;
            }
            const grants = this.parseGrantsText(text);
            if (!grants) return;
            ge.busy = true;
            const body = { blockId: this.blockId, grants, expectedVersions: ge.versions };
            if (strip) body.stripPrivateFields = true;
            if (drop) body.dropEntries = true;
            const { r, cancelled } = await this.putGrants(body);
            ge.busy = false;
            if (cancelled) return this.grantsNotConfirmed();
            if (r.status === 409) {
                await this.grantsChangedUnderneath();
                return;
            }
            if (!r.ok) {
                ge.errors = Array.isArray(r.data.errors) && r.data.errors.length ? r.data.errors : [{ path: '', message: describeError(r) }];
                ge.status = 'Not saved.';
                ge.statusIsError = true;
                return;
            }
            // What was sent is what is saved. Text typed while the request ran stays
            // in the editor as an unsaved edit, against the versions just written.
            ge.errors = [];
            ge.savedText = text;
            ge.review = null;
            ge.reviewedText = null;
            ge.strip = null;
            ge.drop = null;
            const versions = Object.create(null);
            for (const g of r.data.grants || []) versions[g.name] = g.version;
            ge.versions = versions;
            await this.reload();
            const parts = ['Grants saved.'];
            if ((r.data.takenOffline || []).length) {
                parts.push(r.data.takenOffline.map((n) => this.reviewLabel(n)).join(', ') + ' is offline for visitors until you approve it again.');
            }
            if ((r.data.removed || []).length) parts.push('Removed grants leave their entries as ordinary notes' + ((r.data.drops || []).length ? ', no longer linked to the app.' : '.'));
            ge.status = parts.join(' ');
            ge.statusIsError = false;
        },

        grantsNotConfirmed() {
            this.grantsEditor.status = 'Not saved: you did not confirm.';
            this.grantsEditor.statusIsError = true;
        },

        /**
         * PUT the grants. A 409 private_entries (the save would leave private entry
         * fields with nothing marking them private) is put to the owner, and only an
         * explicit yes sends the request again with stripPrivateFields.
         */
        async putGrants(body) {
            let r = await send('PUT', '/v1/note/app/grants', body);
            // Each question is asked at most once: a save can need both answers.
            for (let i = 0; i < 2 && r.status === 409 && !body.dryRun; i++) {
                if (r.data.error === 'private_entries' && !body.stripPrivateFields) {
                    if (!(await this.askConfirm(privateEntriesText(r.data), 'Also remove the private fields', true))) return { r, cancelled: true };
                    body = { ...body, stripPrivateFields: true };
                } else if (r.data.error === 'grant_has_entries' && !body.dropEntries) {
                    if (!(await this.askConfirm(dropEntriesText(r.data), 'Remove grant and unlink entries', true))) return { r, cancelled: true };
                    body = { ...body, dropEntries: true };
                } else break;
                r = await send('PUT', '/v1/note/app/grants', body);
            }
            return { r, cancelled: false };
        },

        changeText(change) {
            return {
                added: 'New, pending approval',
                widened: 'Widened: pending approval',
                narrowed: 'Narrowed: keeps its state',
                neutral: 'Label only: keeps its state',
                unchanged: 'Unchanged',
                removed: 'Removed',
            }[change] || change;
        },

        // ---- Narrowing: every control is one versioned save -------------------

        isCollection(g) { return g.kind === 'collection'; },
        permits(g, perm) { return (g.config.permissions || []).includes(perm); },
        limitKey(g) { return g.kind === 'collection' ? 'maxEntries' : (g.kind === 'query' ? 'limit' : ''); },
        limitLabel(g) { return g.kind === 'collection' ? 'Most entries' : 'Rows per page'; },

        /** Save the whole grant set with `mutate` applied; true when it saved. */
        async saveGrants(mutate, done) {
            // The controls use aria-disabled so a focused one keeps focus while a save runs;
            // that means a press still arrives, and it is ignored here.
            if (this.busy) return false;
            const v = this.view;
            const grants = v.grants.map((g) => ({ name: g.name, kind: g.kind, label: g.label, config: clone(g.config) }));
            const out = mutate(grants);
            const expectedVersions = {};
            for (const g of v.grants) expectedVersions[g.name] = g.version;
            this.busy = true;
            const { r, cancelled } = await this.putGrants({ blockId: this.blockId, grants: out || grants, expectedVersions });
            this.busy = false;
            if (cancelled) {
                this.say('Not saved: you did not confirm. Nothing was changed.', true);
                return false;
            }
            if (r.status === 409) {
                await this.reload();
                this.say('Someone changed this app a moment ago. The panel now shows the latest version; try again.', true);
                return false;
            }
            if (!r.ok) {
                this.say(describeError(r), true);
                return false;
            }
            this._ownGrantSave = true;
            try { await this.reload(); } finally { this._ownGrantSave = false; }
            const offline = (r.data.takenOffline || []).map((n) => {
                const g = this.view.grants.find((x) => x.name === n);
                return g ? g.label : n;
            });
            if (offline.length) {
                this.say(offline.join(', ') + ' is offline for visitors until you approve it again.');
            } else {
                this.say(done || 'Saved.');
            }
            return true;
        },

        async togglePermission(g, perm, box) {
            const checked = box.checked;
            const saved = async () => {
                // The checkbox shows what is saved, not what was clicked.
                const now = this.view.grants.find((x) => x.name === g.name);
                box.checked = !!now && this.permits(now, perm);
            };
            if (checked && g.state === 'enabled' &&
                !(await this.askConfirm('Saving this takes \'' + g.label + '\' offline for visitors until you approve it again.', 'Take offline and save', false))) {
                await saved();
                return;
            }
            await this.saveGrants((grants) => {
                const c = grants.find((x) => x.name === g.name).config;
                const set = new Set(c.permissions || []);
                if (checked) set.add(perm); else set.delete(perm);
                c.permissions = PERMISSION_ORDER.filter((p) => set.has(p));
            }, checked ? 'Saved. Approve it to turn the new permission on.' : 'Visitors can no longer ' + perm + ' in \'' + g.label + '\'.');
            await saved();
        },

        async makeFieldPrivate(g, name, box) {
            // aria-disabled keeps focus on the box once the field is write-only, so a press
            // on an already private field (or during a save) only puts the box back.
            const current = g.config.fields.find((x) => typeof x !== 'string' && x.name === name);
            if (this.busy || (current && current.private)) {
                if (box) box.checked = !!(current && current.private);
                return;
            }
            const ok = await this.saveGrants((grants) => {
                const f = grants.find((x) => x.name === g.name).config.fields.find((x) => x.name === name);
                f.private = true;
                f.searchable = false;
            }, '\'' + name + '\' is now write-only: visitors never see it.');
            // The checkbox shows what is saved, not what was clicked: a failed save puts it back.
            if (!ok && box) {
                const now = this.view && this.view.grants.find((x) => x.name === g.name);
                const field = now && (now.config.fields || []).find((x) => typeof x !== 'string' && x.name === name);
                box.checked = !!(field && field.private);
            }
        },

        async removeField(g, name) {
            const names = (g.config.fields || []).map((x) => (typeof x === 'string' ? x : x.name));
            const at = names.indexOf(name);
            const saved = await this.saveGrants((grants) => {
                const c = grants.find((x) => x.name === g.name).config;
                // A collection's fields are objects; a query's are projected names.
                c.fields = c.fields.filter((x) => (typeof x === 'string' ? x : x.name) !== name);
            }, 'Removed \'' + name + '\' from \'' + g.label + '\'.');
            if (!saved) return;
            // The pressed button left with its row: the next field's Remove button takes focus,
            // else the previous one's, else the Narrow summary the list sat under.
            const rest = names.filter((n) => n !== name);
            const next = rest[at] !== undefined ? rest[at] : rest[at - 1];
            this.focusWhenShown(() => {
                const row = [...document.querySelectorAll('#note-app-exposure-body-' + this.blockId + ' [data-testid="app-grant"]')]
                    .find((li) => li.dataset.grantName === g.name);
                if (!row) return null;
                const btn = next === undefined ? null : [...row.querySelectorAll('[data-app-field-remove]')].find((b) => b.dataset.appFieldRemove === next);
                return btn || row.querySelector('details > summary');
            });
        },

        // ---- Widening: saved as pending, live once approved --------------------

        /** The permissions the grant does not have yet. */
        missingPermissions(g) { return PERMISSION_ORDER.filter((p) => !this.permits(g, p)); },

        /** Ask first when saving would take an enabled grant offline. */
        confirmOffline(g) {
            if (g.state !== 'enabled') return Promise.resolve(true);
            return this.askConfirm('Saving this takes \'' + g.label + '\' offline for visitors until you approve it again.', 'Take offline and save', false);
        },

        async addField(g) {
            const f = this.widen[g.name];
            const name = f.name.trim();
            if (!name) {
                this.say('Enter a name for the new field.', true);
                return;
            }
            const field = { name, type: f.type };
            if (f.required) field.required = true;
            if (f.private) field.private = true;
            if ((f.type === 'string' || f.type === 'text') && String(f.maxLength).trim() !== '') field.maxLength = Number(f.maxLength);
            if (f.type === 'enum') field.options = f.options.split(',').map((o) => o.trim()).filter(Boolean);
            if (f.type === 'number') {
                if (String(f.min).trim() !== '') field.min = Number(f.min);
                if (String(f.max).trim() !== '') field.max = Number(f.max);
            }
            if (!(await this.confirmOffline(g))) return;
            const ok = await this.saveGrants((grants) => {
                grants.find((x) => x.name === g.name).config.fields.push(field);
            }, 'Added \'' + name + '\' to \'' + g.label + '\'. Approve it to turn the new field on.');
            if (ok) this.widen[g.name] = blankFieldForm();
        },

        async raiseLimit(g) {
            const key = this.limitKey(g);
            const have = g.config[key];
            const want = Number(this.widen[g.name].limit);
            if (!Number.isInteger(want) || want <= have) {
                this.say('Enter a whole number above the current limit of ' + have + '. To lower it, use Narrow this grant.', true);
                return;
            }
            if (!(await this.confirmOffline(g))) return;
            const ok = await this.saveGrants((grants) => {
                grants.find((x) => x.name === g.name).config[key] = want;
            }, 'Limit raised to ' + want + '. Approve it to turn the new limit on.');
            if (ok) this.widen[g.name] = blankFieldForm();
        },

        async lowerLimit(g) {
            const key = this.limitKey(g);
            const want = Number(this.limitDrafts[g.name]);
            const have = g.config[key];
            if (!Number.isInteger(want) || want < 1) {
                this.say('Enter a whole number of at least 1.', true);
                return;
            }
            if (want === have) return;
            if (want > have) {
                this.say('To raise this limit, ask the agent or edit the grant: raising it widens the grant and needs approval. Here you can only lower it.', true);
                this.limitDrafts[g.name] = have;
                return;
            }
            await this.saveGrants((grants) => {
                grants.find((x) => x.name === g.name).config[key] = want;
            }, key === 'maxEntries'
                ? 'Limit lowered to ' + want + '. Existing entries stay; new ones are refused while the count is over the cap.'
                : 'Limit lowered to ' + want + '.');
        },

        async narrowScope(g, key) {
            await this.saveGrants((grants) => {
                grants.find((x) => x.name === g.name).config[key] = 'own';
            }, 'Visitors now ' + (key === 'listScope' ? 'see only their own entries.' : 'change only their own entries.'));
        },

        async hideTotal(g) {
            await this.saveGrants((grants) => {
                grants.find((x) => x.name === g.name).config.total = false;
            }, 'The total is no longer shown to visitors.');
        },

        async removeGrant(g) {
            const ok = await this.askConfirm('Remove \'' + g.label + '\'? Visitors lose it at once. Entries visitors already saved stay as notes: nothing is deleted.', 'Remove grant');
            if (!ok) return;
            const saved = await this.saveGrants((grants) => grants.filter((x) => x.name !== g.name), 'Removed \'' + g.label + '\'. Its entries are still notes.');
            // The grant's row is gone with its buttons: the panel's heading button takes focus.
            if (saved) this.focusWhenShown(() => document.querySelector('#note-app-exposure-' + this.blockId + ' button'));
        },

        async disableGrant(g) {
            if (this.busy) return;
            this.busy = true;
            const r = await send('POST', '/v1/note/app/grant/disable', { blockId: this.blockId, names: [g.name] });
            this.busy = false;
            if (!r.ok) { this.say(describeError(r), true); return; }
            await this.reload();
            this.say('\'' + g.label + '\' is disabled. Turning it on again needs approval.');
            this.focusGrantAction(g.name, 'enable');
        },

        // ---- Pause, share, rotate, stop ---------------------------------------

        async pause() {
            if (this.busy) return;
            this.busy = true;
            const r = await send('POST', '/v1/note/app/pause', { blockId: this.blockId });
            this.busy = false;
            if (!r.ok) { this.say(describeError(r), true); return; }
            await this.reload();
            this.say('Paused. Every visitor data request is refused until you resume.');
            this.focusPanelAction('resume');
        },

        async resume() {
            if (this.busy) return;
            const lines = this.view.grants.filter((g) => g.state === 'enabled').map((g) => g.summary.firstLine);
            const text = 'Resume the app? Visitors regain exactly what was approved before the pause' +
                (lines.length ? ': ' + lines.join(' ') : '.');
            if (!(await this.askConfirm(text, 'Resume', false))) return;
            this.busy = true;
            const r = await send('POST', '/v1/note/app/resume', { blockId: this.blockId });
            this.busy = false;
            if (!r.ok) { this.say(describeError(r), true); return; }
            await this.reload();
            this.say('Resumed.');
            this.focusPanelAction('pause');
        },

        async share() {
            if (this.busy) return;
            this.busy = true;
            const r = await send('POST', '/v1/note/share?noteId=' + this.view.noteId);
            this.busy = false;
            if (!r.ok) { this.say(describeError(r), true); return; }
            this.announceShare(r.data.shareToken, true);
            await this.reload();
            this.say('Shared. Only grants you have approved are live.');
            this.focusPanelAction('stop-sharing');
        },

        async rotate() {
            if (this.busy) return;
            const takeover = this.view.approvingTakesOverShare
                ? ' You are not the current sharer (' + (this.view.sharerName || 'someone else') + '): after rotating, visitors act as you, and every enabled grant on this note ' +
                  'that you did not approve goes back to pending until you approve it.'
                : ' The old link stops working at once; you stay the sharer, so no grant needs approval again.';
            if (!(await this.askConfirm('Replace this note\'s share link?' + takeover + ' Entries visitors saved stay as notes.', 'Rotate link'))) return;
            this.busy = true;
            const r = await send('POST', '/v1/note/share/rotate', { noteId: this.view.noteId });
            this.busy = false;
            if (!r.ok) { this.say(describeError(r), true); return; }
            this.announceShare(r.data.shareToken, true);
            await this.reload();
            this.say('The link was replaced. The old one no longer works.');
            // The Rotate button survives the reload; focus returns to it from the dialog or the page.
            this.focusPanelAction('rotate');
        },

        async stopSharing() {
            if (this.busy) return;
            const ok = await this.askConfirm('Stop sharing this note? The link stops working for everyone who has it, and every grant goes back to pending: ' +
                'sharing again needs one approval. Entries visitors saved, and the app\'s code, stay: nothing is deleted.', 'Stop sharing');
            if (!ok) return;
            this.busy = true;
            const r = await send('DELETE', '/v1/note/share?noteId=' + this.view.noteId);
            this.busy = false;
            if (!r.ok) { this.say(describeError(r), true); return; }
            this.announceShare('', false);
            await this.reload();
            this.say('Sharing stopped. Every grant is pending again.');
            this.focusPanelAction('share');
        },

        /**
         * After an action swaps one control for its counterpart (Pause for Resume,
         * Share for Stop sharing) the control that had focus is hidden and focus would
         * fall to <body>. The counterpart takes it once Alpine has shown it, which can
         * be a few frames after the reload resolves; a person who has already moved
         * focus somewhere else is left alone.
         */
        focusPanelAction(action) {
            this.focusWhenShown(() => document.querySelector('#note-app-exposure-body-' + this.blockId + ' [data-app-action="' + action + '"]'));
        },

        focusGrantAction(grantName, action) {
            this.focusWhenShown(() => {
                const row = [...document.querySelectorAll('#note-app-exposure-body-' + this.blockId + ' [data-testid="app-grant"]')]
                    .find((li) => li.dataset.grantName === grantName);
                return row?.querySelector('[data-app-grant-action="' + action + '"]');
            });
        },

        focusWhenShown(find, frames = 30) {
            const attempt = (left) => {
                const active = document.activeElement;
                if (active && active !== document.body && active.isConnected && active.getClientRects().length) return;
                const el = find();
                if (el && !el.disabled && el.getClientRects().length) {
                    el.focus();
                    return;
                }
                if (left > 0) requestAnimationFrame(() => attempt(left - 1));
            };
            setTimeout(() => attempt(frames), 0);
        },

        /**
         * shared says whether the note is shared after the change. It does not come from the
         * token, which a scoped principal is not given, so the sidebar badge can still follow.
         */
        announceShare(token, shared = !!token) {
            window.dispatchEvent(new CustomEvent('note-share-changed', { detail: { token, shared, from: 'panel', blockId: this.blockId } }));
        },

        /**
         * The sidebar's Share and Unshare say so with the same event, and so does every
         * panel. A panel has already reloaded for its own announcement, so it skips that
         * one; the other apps on the note have not.
         */
        async shareChangedElsewhere(event) {
            const d = event.detail || {};
            if (!this.view || (d.from === 'panel' && d.blockId === this.blockId)) return;
            await this.reload();
        },

        async copyLink() {
            try {
                await navigator.clipboard.writeText(this.shareLink.startsWith('/') ? window.location.origin + this.shareLink : this.shareLink);
                this.say('Link copied.');
            } catch (e) {
                this.say('Copy the link from the field.', true);
            }
        },

        /** The app's one destructive-confirmation dialog, resolved true on accept. */
        askConfirm(text, confirmLabel, destructive = true, fallbackFocus = null) {
            return askToConfirm(text, { confirmLabel, destructive, opener: focusedElement(), fallbackFocus });
        },

        // ---- Entries ------------------------------------------------------------

        get entriesTotalPages() {
            const d = this.entries.data;
            return d ? Math.max(1, Math.ceil(d.total / d.pageSize)) : 1;
        },

        get entriesNotesLink() {
            const d = this.entries.data;
            if (!d) return '';
            return '/notes?ownerId=' + d.groupId + (d.noteTypeId ? '&noteTypeId=' + d.noteTypeId : '');
        },

        get searchableFieldNames() {
            const d = this.entries.data;
            return d ? d.fields.filter((f) => f.searchable && !f.private).map((f) => f.name) : [];
        },

        entryCell(entry, field) { return cellText((entry.fields || {})[field.name]); },

        entryWhen(entry) { return new Date(entry.createdAt).toLocaleString(); },

        async openEntries(g, opener = null) {
            const e = this.entries;
            e.opener = opener || focusedElement();
            e.grant = { name: g.name, label: g.label };
            e.data = null;
            e.error = '';
            e.message = '';
            e.page = 1;
            e.open = true;
            await this.loadEntries(1);
        },

        async loadEntries(page) {
            const e = this.entries;
            // Pages and grants can be asked for faster than the server answers: only
            // the newest ask for the grant the dialog shows may land.
            const seq = ++this._entriesSeq;
            const name = e.grant && e.grant.name;
            e.loading = true;
            const r = await send('GET', '/v1/note/app/entries?blockId=' + this.blockId + '&grant=' + encodeURIComponent(name) + '&page=' + page);
            if (seq !== this._entriesSeq || !e.open || !e.grant || e.grant.name !== name) return false;
            e.loading = false;
            if (r.status === 403) {
                e.error = 'These entries are notes in a group outside the part of the app your account can see, so they are not shown here.';
                return false;
            }
            if (!r.ok) {
                e.error = describeError(r);
                return false;
            }
            e.error = '';
            e.data = r.data;
            e.page = r.data.page;
            return true;
        },

        mountEntries(root) {
            this.entries.containment?.stop();
            this.entries.containment = containFocus(root);
            root.querySelector('[data-entries-heading]')?.focus();
        },

        /** Escape closes the dialog, unless a confirmation on top of it is the one answering. */
        entriesEscape() {
            if (globalThis.Alpine?.store('confirmDialog')?.isOpen) return;
            this.closeEntries();
        },

        closeEntries() {
            const e = this.entries;
            if (!e.open) return;
            e.containment?.stop();
            e.containment = null;
            e.open = false;
            e.loading = false;
            this._entriesSeq++;
            const opener = e.opener;
            e.opener = null;
            this.returnFocus(opener);
            // The panel's counts may have moved while the dialog was open.
            this.reload();
        },

        /** Delete the grant's entry notes (every one, or just the owner's tests) through the bulk note delete. */
        async deleteEntries(kind) {
            const e = this.entries;
            const d = e.data;
            if (!d || e.busy) return;
            const preview = kind === 'preview';
            if (!(preview ? d.previewCount : d.total)) return;
            // The ids are read first and the confirmation counts them: exactly the notes
            // the owner agreed to delete are deleted, even when visitors added more
            // entries while the dialog was open.
            e.busy = true;
            e.message = '';
            const ids = await send('GET', '/v1/note/app/entries?blockId=' + this.blockId + '&grant=' + encodeURIComponent(e.grant.name) +
                '&idsOnly=true' + (preview ? '&source=preview' : ''));
            e.busy = false;
            if (!ids.ok) {
                e.error = describeError(ids);
                return;
            }
            const list = ids.data.noteIds || [];
            if (!list.length) {
                await this.loadEntries(1);
                e.message = 'Nothing to delete: there are no ' + (preview ? 'test entries' : 'entries') + ' left.';
                return;
            }
            const count = list.length;
            const noun = preview ? (count === 1 ? 'test entry' : 'test entries') : (count === 1 ? 'entry' : 'entries');
            const text = 'Delete ' + count + ' ' + noun + ' from \'' + (d.groupName || e.grant.label) + '\'? ' +
                (preview ? 'Entries visitors made are not touched. ' : 'They are notes, and this deletes those notes. ') +
                'This cannot be undone.';
            const ok = await this.askConfirm(text, preview ? 'Delete test entries' : 'Delete all entries', true,
                () => document.querySelector('#note-app-entries-' + this.blockId + ' [data-entries-heading]'));
            if (!ok) return;
            e.busy = true;
            const del = await send('POST', '/v1/notes/delete', { ID: list });
            if (!del.ok) {
                e.busy = false;
                e.error = describeError(del);
                return;
            }
            e.busy = false;
            await this.loadEntries(1);
            await this.reload();
            e.message = 'Deleted ' + count + ' ' + (count === 1 ? (preview ? 'test entry' : 'entry') : (preview ? 'test entries' : 'entries')) + '.';
        },

        // ---- Approve ----------------------------------------------------------

        get selectedGrants() {
            return this.view ? this.view.grants.filter((g) => this.approve.selected[g.name]) : [];
        },

        get checkLine() {
            const c = this.view && this.view.check;
            if (!c) return 'This code has not been run in a browser yet, so it has not been checked for accessibility problems. Not checked yet: run the draft preview first.';
            const total = c.findings.reduce((n, f) => n + (f.count || 1), 0);
            if (!total) return 'Reported by the draft preview: no problems (reported by the app\'s own page, not verified).';
            return 'Checked: ' + total + (total === 1 ? ' problem' : ' problems') + ' (reported by the draft preview, which the app\'s own code could influence).';
        },

        /** True when the draft is not what visitors run, so publishing alone is a change. */
        get hasCodeToPublish() {
            return !!this.view && (!this.hasPublished || this.view.draftDiffersFromPublished);
        },

        /**
         * The enabled grants left unticked while new code is published: each stays
         * enabled but is approved only for the old code, so visitors lose it until
         * it is approved again.
         */
        get offlineOnPublish() {
            const v = this.view;
            if (!v || !this.hasPublished || !v.draftDiffersFromPublished) return [];
            return v.grants.filter((g) => g.state === 'enabled' && g.approvedForPublished && !this.approve.selected[g.name]);
        },

        /** True while the Also share tick will make the note public with this approval. */
        get sharesOnApprove() {
            return !!this.view && !this.view.shared && this.approve.share;
        },

        get approveConfirmLabel() {
            const label = this.selectedGrants.length ? 'Approve' : 'Publish code only';
            return this.sharesOnApprove ? label + ' and share' : label;
        },

        get approveBlockedBy() {
            const v = this.view;
            if (!v) return '';
            if (this.approve.diffError) return this.approve.diffError;
            if (v.lint.errors.length) return 'The draft has errors that block publishing.';
            if (this.approve.diffHidden > 0) return 'Show the whole diff before approving.';
            if (!this.selectedGrants.length && !this.hasCodeToPublish) return 'Choose at least one grant to approve.';
            if (v.check && v.check.structural > 0 && !this.approve.ack) return 'Tick "Publish anyway" to publish code with known accessibility problems.';
            return '';
        },

        async openApprove({ names = null, opener = null, fromLink = false } = {}) {
            await this._ready;
            await this.reload(false, true);
            const a = this.approve;
            a.opener = opener || focusedElement();
            a.error = '';
            a.findings = null;
            a.ack = false;
            // The approve link is what an agent hands over after proposing an app, and
            // approving is meant to make it live: an unshared note arrives ticked.
            a.share = fromLink && !this.view.shared;
            a.samples = {};
            const selected = {};
            // Publishing new code leaves every grant approved for the old code waiting,
            // so a code change selects the enabled grants too: leaving one out would
            // take it offline.
            const codeChanges = this.hasPublished && this.view.draftDiffersFromPublished;
            for (const g of this.view.grants) {
                const want = names
                    ? names.includes(g.name)
                    : (g.state === 'pending' || (g.state === 'enabled' && (!g.approvedForPublished || codeChanges)));
                selected[g.name] = want;
            }
            a.selected = selected;
            this.captureReviewed();
            this.buildDiff();
            a.open = true;
            this.clearDeepLink();
            this.loadSamples();
        },

        /**
         * The approve link has done its job once the dialog is open. Left in the
         * address bar it would open the dialog again on every reload, long after the
         * owner approved or declined.
         */
        clearDeepLink() {
            if (!this.isDeepLink()) return;
            const url = new URL(window.location.href);
            url.searchParams.delete('appApprove');
            window.history.replaceState(window.history.state, '', url.pathname + url.search + url.hash);
        },

        /**
         * A grant that was not in the app when the dialog opened (an agent or a second
         * tab added it): the dialog never captured its id and version, so ticking it
         * would approve nothing the owner has read. It is shown, marked, and cannot be
         * ticked until the dialog is opened again.
         */
        grantAddedBehind(g) {
            const pick = this.approve.picks[g.name];
            return !pick || pick.id !== g.id;
        },

        /**
         * Remember what the dialog is about to show: the draft's hash and each grant's
         * id and version. Approving sends these, never whatever is current at the
         * click, so a change behind the open dialog is a 409 and not an approval of
         * something the owner has not read.
         */
        captureReviewed() {
            const a = this.approve;
            a.contentHash = this.view.draftContentHash;
            const picks = {};
            for (const g of this.view.grants) picks[g.name] = { id: g.id, version: g.version };
            a.picks = picks;
        },

        /**
         * The app changed behind the open dialog: load what it is now with its diff,
         * capture that as the reviewed state, and start again from the diff step with
         * the "Publish anyway" tick cleared.
         */
        async rereview(message) {
            const a = this.approve;
            const prev = a.selected;
            const prevPicks = a.picks;
            await this.reload(false, true);
            if (this.loadError) {
                a.error = this.loadError;
                return;
            }
            // A tick carries over only for a grant that is the same row at the same
            // version the owner reviewed: a grant that was replaced or edited behind
            // the dialog needs a fresh tick after its new summary is read. A grant the
            // new code does not need approving again (already live for it) is cleared too.
            const codeChanges = this.hasPublished && this.view.draftDiffersFromPublished;
            const selected = {};
            for (const g of this.view.grants) {
                const pick = prevPicks[g.name];
                const unchanged = !!pick && pick.id === g.id && pick.version === g.version;
                selected[g.name] = !!prev[g.name] && unchanged && !(g.state === 'enabled' && g.approvedForPublished && !codeChanges);
            }
            a.selected = selected;
            a.ack = false;
            this.captureReviewed();
            this.buildDiff();
            a.error = message;
            this.loadSamples();
            setTimeout(() => document.querySelector('#note-app-approve-' + this.blockId + ' [data-approve-heading]')?.focus(), 0);
        },

        /**
         * After a code change the dialog opens on the diff of the draft against what
         * visitors run now, and only then lists the grants it would re-enable.
         */
        buildDiff() {
            const a = this.approve;
            a.step = 'grants';
            a.diff = [];
            a.diffHidden = 0;
            a.diffRest = [];
            a.diffStats = null;
            a.metaChanges = [];
            a.diffError = '';
            let ops;
            if (!this.hasPublished) {
                // Nothing is published yet, so the whole draft is what the owner approves:
                // shown as added lines, through the same invisible-character marking.
                ops = diffLines('', this.view.html);
                a.metaChanges.push('First publish. The title is \'' + this.view.title + '\' and the language is ' + this.view.lang + '.');
            } else {
                if (!this.view.draftDiffersFromPublished) return;
                const pub = this.publishedCode;
                if (!pub) {
                    // Approving without the diff would publish code nobody was shown the change to.
                    a.diffError = 'The code visitors run now could not be loaded, so what this approval changes cannot be shown. Close this dialog and open it again.';
                    return;
                }
                ops = diffLines(pub.html, this.view.html);
                if (pub.title !== this.view.title) a.metaChanges.push('The title changes from \'' + pub.title + '\' to \'' + this.view.title + '\'.');
                if (pub.lang !== this.view.lang) a.metaChanges.push('The language changes from ' + pub.lang + ' to ' + this.view.lang + '.');
            }
            const added = ops.filter((o) => o.type === 'add').length;
            const removed = ops.filter((o) => o.type === 'del').length;
            if (!added && !removed && !a.metaChanges.length) return;
            const folded = foldUnchanged(ops, 3);
            a.diff = folded.slice(0, MAX_DIFF_ROWS);
            a.diffRest = folded.slice(MAX_DIFF_ROWS);
            a.diffHidden = a.diffRest.reduce((n, op) => n + (op.type === 'fold' ? op.count : 1), 0);
            a.diffStats = { added, removed };
            a.step = 'diff';
        },

        /** Reading all of a long diff is the owner's call; until then Approve stays off. */
        showWholeDiff() {
            const a = this.approve;
            a.diff = a.diff.concat(a.diffRest);
            a.diffRest = [];
            a.diffHidden = 0;
            // The button hides with the note; the code region takes focus instead.
            setTimeout(() => document.querySelector('#note-app-approve-' + this.blockId + ' [aria-label="Code changes"]')?.focus(), 0);
        },

        /** A line's text as segments, with hidden characters shown by code point. */
        segments(text) { return markInvisible(text); },

        diffMarker(op) {
            if (op.type === 'add') return 'Added line ' + op.newLine + ': ';
            if (op.type === 'del') return 'Removed line ' + op.oldLine + ': ';
            return '';
        },

        get diffSummary() {
            const st = this.approve.diffStats;
            if (!st) return '';
            const plural = (n, w) => n + ' ' + w + (n === 1 ? '' : 's');
            return plural(st.added, 'line') + ' added, ' + plural(st.removed, 'line') + ' removed.';
        },

        continueToGrants() {
            this.approve.step = 'grants';
            setTimeout(() => document.querySelector('#note-app-approve-' + this.blockId + ' [data-approve-heading]')?.focus(), 0);
        },

        backToDiff() {
            this.approve.step = 'diff';
            setTimeout(() => document.querySelector('#note-app-approve-' + this.blockId + ' [data-approve-heading]')?.focus(), 0);
        },

        async loadSamples() {
            // A dry run of the unchanged set answers with each query grant's first rows,
            // run as the caller.
            if (!this.view.grants.some((g) => g.kind === 'query')) return;
            const expectedVersions = {};
            for (const g of this.view.grants) expectedVersions[g.name] = g.version;
            const grants = this.view.grants.map((g) => ({ name: g.name, kind: g.kind, label: g.label, config: clone(g.config) }));
            const r = await send('PUT', '/v1/note/app/grants', { blockId: this.blockId, grants, expectedVersions, dryRun: true });
            if (!r.ok) return;
            const samples = {};
            for (const g of r.data.grants || []) {
                if (g.sample !== undefined) samples[g.name] = JSON.stringify(g.sample, null, 2).slice(0, 1500);
            }
            this.approve.samples = samples;
        },

        mountApprove(root) {
            this.approve.containment?.stop();
            this.approve.containment = containFocus(root);
            root.querySelector('[data-approve-heading]')?.focus();
        },

        closeApprove(restore = true) {
            const a = this.approve;
            // While the approval request is in flight the dialog cannot be dismissed:
            // closing it would hide the outcome of a call that may still succeed.
            if (!a.open || a.busy) return null;
            a.containment?.stop();
            a.containment = null;
            a.open = false;
            const opener = a.opener;
            a.opener = null;
            if (restore) this.returnFocus(opener);
            return opener;
        },

        /**
         * Send focus back to the control that opened a dialog, one macrotask after
         * Alpine tears the dialog down. When that control has gone (Approve is hidden
         * once its grant is enabled) the Exposure heading's button takes it instead of
         * <body>.
         */
        returnFocus(opener) {
            const fallback = document.querySelector('#note-app-exposure-' + this.blockId + ' button');
            setTimeout(() => { restoreFocus(opener, fallback); }, 0);
        },

        selectAll(on) {
            const s = {};
            for (const g of this.view.grants) s[g.name] = on && !this.grantAddedBehind(g);
            this.approve.selected = s;
        },

        async doApprove() {
            const a = this.approve;
            if (this.approveBlockedBy || a.busy) return;
            const body = {
                blockId: this.blockId,
                contentHash: a.contentHash,
                grants: Object.keys(a.picks).filter((name) => a.selected[name]).map((name) => a.picks[name]),
            };
            if (a.ack) body.acknowledgeCheck = 'problems';
            // The dialog says visitors will act as the approver when the note is shared
            // by someone else, so the request must carry the takeover it announced.
            if ((a.share && !this.view.shared) || this.view.approvingTakesOverShare) body.share = true;
            a.busy = true;
            a.error = '';
            const r = await send('POST', '/v1/note/app/grant/enable', body);
            a.busy = false;
            if (r.ok) {
                if (r.data.shareToken) this.announceShare(r.data.shareToken, true);
                // The Approve button this dialog was opened from is about to be hidden
                // (its grant is enabled now). The view already says so when focus
                // returns, but the button's x-show has not run yet, so the button still
                // takes focus and then loses it to <body> when it is hidden. Focus goes
                // to the Exposure heading's button instead, which stays, and is
                // retried until it is shown.
                this.closeApprove(false);
                await this.reload();
                this.restartLive();
                this.focusWhenShown(() => document.querySelector('#note-app-exposure-' + this.blockId + ' button'));
                this.say(r.data.shared
                    ? 'Approved and shared. The app is live at the link.'
                    : 'Approved. Visitors run the version published just now.');
                return;
            }
            if (r.data.error === 'a11y_problems') {
                const findings = r.data.findings || [];
                await this.rereview('The draft preview reported accessibility problems. Fix them, or tick "Publish anyway".');
                a.findings = findings;
                return;
            }
            if (r.status === 409) {
                await this.rereview('The app changed while you were reviewing it. What is shown now is the latest; review it again.');
                return;
            }
            a.error = describeError(r);
        },
    };
}
