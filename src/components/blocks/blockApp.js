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

const PERMISSION_ORDER = ['list', 'create', 'update', 'delete'];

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
        draftOpen: false,
        draftInteractive: false,
        limitDrafts: {},
        approve: {
            open: false, selected: {}, share: false, ack: false, busy: false, error: '',
            findings: null, samples: {}, opener: null, containment: null, takeoverNote: '',
        },
        _ready: null,
        _lastCheckKey: '',

        get block() { return typeof blockSource === 'function' ? blockSource() : blockSource; },
        get blockId() { return this.block.id; },
        get frameBase() { return '/v1/note/app/frame?blockId=' + this.blockId; },
        get hasPublished() { return !!(this.view && this.view.publishedContentHash); },
        get authOff() { return !!this.view && !this.view.actingUserId; },
        get shareLink() {
            if (!this.view || !this.view.shareUrl) return '';
            return (this.cfg.shareUrlConfigured ? this.cfg.shareBaseUrl : '') + this.view.shareUrl;
        },

        init() {
            if (!this.cfg.canEdit) return;
            this._ready = this.reload(true).then(() => {
                // Not awaited: openApprove waits for _ready, which is this very chain.
                if (this.view && this.isDeepLink()) this.openApprove({ names: null });
            });
        },

        // ---- Loading ---------------------------------------------------------

        async reload(first = false) {
            const r = await send('GET', '/v1/note/app?blockId=' + this.blockId);
            this.loading = false;
            if (!r.ok) {
                this.loadError = describeError(r);
                return;
            }
            this.loadError = '';
            this.view = r.data;
            const drafts = {};
            for (const g of this.view.grants) {
                const cap = this.limitKey(g);
                if (cap) drafts[g.name] = g.config[cap];
            }
            this.limitDrafts = drafts;
            if (first) {
                const deep = this.isDeepLink();
                // Unreviewed code runs automatically so its accessibility check has a
                // result before anyone approves; it only ever sees sample data.
                this.draftLoaded = !this.hasPublished || deep || !this.view.check;
                this.draftOpen = !this.hasPublished || deep;
            }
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
            const frame = section.querySelector('iframe');
            if (!frame) return;
            host.attach(frame, '/v1/note/app/call', 'preview');
            if (mode === 'draft') {
                section.addEventListener('noteapp:a11y', (e) => this.recordCheck(e.detail && e.detail.findings));
            }
        },

        showDraft() {
            this.draftLoaded = true;
            this.draftOpen = true;
        },

        async recordCheck(findings) {
            if (!Array.isArray(findings)) return;
            await this._ready;
            if (!this.view) return;
            const hash = this.view.draftContentHash;
            const list = findings.map((f) => ({
                rule: f.rule,
                kind: STRUCTURAL_RULES.has(f.rule) ? 'structural' : 'contrast',
                count: f.count,
            }));
            const key = hash + JSON.stringify(list);
            if (key === this._lastCheckKey) return;
            this._lastCheckKey = key;
            const r = await send('POST', '/v1/note/app/check', { blockId: this.blockId, contentHash: hash, findings: list });
            if (r.ok) await this.reload();
        },

        ruleText(rule) { return RULE_TEXT[rule] || rule; },

        // ---- Panel text ------------------------------------------------------

        get statusHeading() {
            const v = this.view;
            if (!v) return '';
            if (v.paused) return 'Paused: visitors can view the app but every data request is refused.';
            if (!v.shared) return 'Not shared: only people who can edit this note can use it.';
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
            const c = h.counters || {};
            const errs = c.scriptErrors || 0;
            const refused = c.refused || 0;
            const a11y = c.a11y || 0;
            if (!errs && !refused && !a11y) return '';
            const recent = (h.recentErrors || [])[0];
            const at = recent ? ' (' + recent.class + ' at line ' + recent.line + ')' : '';
            return 'Last 24 h (reported by visitors\' browsers, not verified): ' + errs + ' script errors' + at +
                ', ' + refused + ' refused calls, ' + a11y + ' accessibility problems.';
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

        // ---- Narrowing: every control is one versioned save -------------------

        isCollection(g) { return g.kind === 'collection'; },
        permits(g, perm) { return (g.config.permissions || []).includes(perm); },
        limitKey(g) { return g.kind === 'collection' ? 'maxEntries' : (g.kind === 'query' ? 'limit' : ''); },
        limitLabel(g) { return g.kind === 'collection' ? 'Most entries' : 'Rows per page'; },

        /** Save the whole grant set with `mutate` applied; true when it saved. */
        async saveGrants(mutate, done) {
            const v = this.view;
            const grants = v.grants.map((g) => ({ name: g.name, kind: g.kind, label: g.label, config: clone(g.config) }));
            const out = mutate(grants);
            const expectedVersions = {};
            for (const g of v.grants) expectedVersions[g.name] = g.version;
            this.busy = true;
            const r = await send('PUT', '/v1/note/app/grants', { blockId: this.blockId, grants: out || grants, expectedVersions });
            this.busy = false;
            if (r.status === 409) {
                await this.reload();
                this.say('Someone changed this app a moment ago. The panel now shows the latest version; try again.', true);
                return false;
            }
            if (!r.ok) {
                this.say(describeError(r), true);
                return false;
            }
            await this.reload();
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

        async makeFieldPrivate(g, name) {
            await this.saveGrants((grants) => {
                const f = grants.find((x) => x.name === g.name).config.fields.find((x) => x.name === name);
                f.private = true;
                f.searchable = false;
            }, '\'' + name + '\' is now write-only: visitors never see it.');
        },

        async removeField(g, name) {
            await this.saveGrants((grants) => {
                const c = grants.find((x) => x.name === g.name).config;
                // A collection's fields are objects; a query's are projected names.
                c.fields = c.fields.filter((x) => (typeof x === 'string' ? x : x.name) !== name);
            }, 'Removed \'' + name + '\' from \'' + g.label + '\'.');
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
            await this.saveGrants((grants) => grants.filter((x) => x.name !== g.name), 'Removed \'' + g.label + '\'. Its entries are still notes.');
        },

        async disableGrant(g) {
            this.busy = true;
            const r = await send('POST', '/v1/note/app/grant/disable', { blockId: this.blockId, names: [g.name] });
            this.busy = false;
            if (!r.ok) { this.say(describeError(r), true); return; }
            await this.reload();
            this.say('\'' + g.label + '\' is disabled. Turning it on again needs approval.');
        },

        // ---- Pause, share, rotate, stop ---------------------------------------

        async pause() {
            this.busy = true;
            const r = await send('POST', '/v1/note/app/pause', { blockId: this.blockId });
            this.busy = false;
            if (!r.ok) { this.say(describeError(r), true); return; }
            await this.reload();
            this.say('Paused. Every visitor data request is refused until you resume.');
        },

        async resume() {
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
        },

        async share() {
            this.busy = true;
            const r = await send('POST', '/v1/note/share?noteId=' + this.view.noteId);
            this.busy = false;
            if (!r.ok) { this.say(describeError(r), true); return; }
            this.announceShare(r.data.shareToken);
            await this.reload();
            this.say('Shared. Only grants you have approved are live.');
        },

        async rotate() {
            const takeover = this.view.approvingTakesOverShare
                ? ' You are not the current sharer (' + (this.view.sharerName || 'someone else') + '): after rotating, visitors act as you, and the grants ' +
                  'they approved go back to pending until you approve them.'
                : ' The old link stops working at once; you stay the sharer, so no grant needs approval again.';
            if (!(await this.askConfirm('Replace this note\'s share link?' + takeover + ' Entries visitors saved stay as notes.', 'Rotate link'))) return;
            this.busy = true;
            const r = await send('POST', '/v1/note/share/rotate', { noteId: this.view.noteId });
            this.busy = false;
            if (!r.ok) { this.say(describeError(r), true); return; }
            this.announceShare(r.data.shareToken);
            await this.reload();
            this.say('The link was replaced. The old one no longer works.');
        },

        async stopSharing() {
            const ok = await this.askConfirm('Stop sharing this note? The link stops working for everyone who has it, and every grant goes back to pending: ' +
                'sharing again needs one approval. Entries visitors saved, and the app\'s code, stay: nothing is deleted.', 'Stop sharing');
            if (!ok) return;
            this.busy = true;
            const r = await send('DELETE', '/v1/note/share?noteId=' + this.view.noteId);
            this.busy = false;
            if (!r.ok) { this.say(describeError(r), true); return; }
            this.announceShare('');
            await this.reload();
            this.say('Sharing stopped. Every grant is pending again.');
        },

        announceShare(token) {
            window.dispatchEvent(new CustomEvent('note-share-changed', { detail: { token } }));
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
        askConfirm(text, confirmLabel, destructive = true) {
            return askToConfirm(text, { confirmLabel, destructive, opener: focusedElement() });
        },

        // ---- Approve ----------------------------------------------------------

        get selectedGrants() {
            return this.view ? this.view.grants.filter((g) => this.approve.selected[g.name]) : [];
        },

        get checkLine() {
            const c = this.view && this.view.check;
            if (!c) return 'This code has not been run in a browser yet, so it has not been checked for accessibility problems. Not checked yet: run the draft preview first.';
            const total = c.findings.reduce((n, f) => n + (f.count || 1), 0);
            if (!total) return 'Reported by the draft preview: no problems.';
            return 'Checked: ' + total + (total === 1 ? ' problem' : ' problems') + ' (reported by the draft preview, which the app\'s own code could influence).';
        },

        get approveBlockedBy() {
            const v = this.view;
            if (!v) return '';
            if (v.lint.errors.length) return 'The draft has errors that block publishing.';
            if (!this.selectedGrants.length) return 'Choose at least one grant to approve.';
            if (v.check && v.check.structural > 0 && !this.approve.ack) return 'Tick "Publish anyway" to publish code with known accessibility problems.';
            return '';
        },

        async openApprove({ names = null, opener = null } = {}) {
            await this._ready;
            await this.reload();
            const a = this.approve;
            a.opener = opener || focusedElement();
            a.error = '';
            a.findings = null;
            a.ack = false;
            a.share = false;
            a.samples = {};
            const selected = {};
            for (const g of this.view.grants) {
                const want = names
                    ? names.includes(g.name)
                    : (g.state === 'pending' || (g.state === 'enabled' && !g.approvedForPublished));
                selected[g.name] = want;
            }
            a.selected = selected;
            a.open = true;
            this.loadSamples();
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
            if (!a.open) return null;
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
            for (const g of this.view.grants) s[g.name] = on;
            this.approve.selected = s;
        },

        async doApprove() {
            const a = this.approve;
            if (this.approveBlockedBy || a.busy) return;
            const body = {
                blockId: this.blockId,
                contentHash: this.view.draftContentHash,
                grants: this.selectedGrants.map((g) => ({ id: g.id, version: g.version })),
            };
            if (a.ack) body.acknowledgeCheck = 'problems';
            if (a.share && !this.view.shared) body.share = true;
            a.busy = true;
            a.error = '';
            const r = await send('POST', '/v1/note/app/grant/enable', body);
            a.busy = false;
            if (r.ok) {
                if (r.data.shareToken) this.announceShare(r.data.shareToken);
                // Focus returns only after the reload: it hides the Approve button this
                // dialog was opened from, and focus parked on a hidden control is lost.
                const opener = this.closeApprove(false);
                await this.reload();
                this.returnFocus(opener);
                this.say(r.data.shared
                    ? 'Approved and shared. The app is live at the link.'
                    : 'Approved. Visitors run the version published just now.');
                return;
            }
            if (r.data.error === 'a11y_problems') {
                a.findings = r.data.findings || [];
                a.error = 'The draft preview reported accessibility problems. Fix them, or tick "Publish anyway".';
                await this.reload();
                return;
            }
            if (r.status === 409) {
                await this.reload();
                a.error = 'The app changed while you were reviewing it. What is shown now is the latest; review it again.';
                for (const g of this.view.grants) {
                    if (a.selected[g.name] && g.state === 'enabled' && g.approvedForPublished) a.selected[g.name] = false;
                }
                return;
            }
            a.error = describeError(r);
        },
    };
}
