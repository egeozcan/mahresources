import { focusedElement, restoreFocus } from '../utils/focus.js';
import { runAgentAction } from './pluginAgent.js';

export function pluginActionModal() {
    return {
        isOpen: false,
        action: null,
        formValues: {},
        errors: {},
        submitting: false,
        result: null,
        // What the run actually did. A sync handler CAN refuse — it returns
        // {success=false}, and mah.abort on the sync path produces the same
        // shape with a 200 — and every refusal used to be announced as
        // "Action completed successfully" in a role="status" box, after which
        // the page reloaded anyway. 'ok' | 'failed' | 'partial'.
        resultState: null,
        // Per-entity failures from a bulk run, so "3 of 50 failed" can say which.
        resultDetails: [],
        // A run that changed something leaves the page stale even when it also
        // failed, so a partial run reloads when the reader dismisses it rather
        // than under them while they are still reading why.
        _reloadOnClose: false,
        // The control the reader pressed to get here. Captured at open, because by
        // the time this modal hands over to the jobs panel its own Run button has
        // focus and is about to be removed by the x-if — see submit().
        _opener: null,
        // Which submission the modal is currently showing. A run is an await away from
        // its own continuation, and the modal is reusable in the meantime.
        _submitSeq: 0,

        init() {
            window.addEventListener('plugin-action-open', (e) => this.open(e.detail));
        },

        open(detail) {
            // `returnFocusTo` when the caller knows better than focus does. A card
            // action menu closes itself before dispatching, so its menu item is still
            // connected but `display:none` — restoring to it silently fails and the
            // reader is dropped somewhere else entirely. The menu's own trigger button
            // is still on screen, and is where they came from.
            this._opener = detail?.returnFocusTo ?? focusedElement();
            // Any request still in flight now belongs to a modal that no longer exists.
            this._submitSeq++;
            const action = {
                plugin: detail.plugin,
                action: detail.action,
                label: detail.label,
                description: detail.description,
                entityIds: detail.entityIds,
                entityType: detail.entityType,
                async: detail.async,
                params: detail.params,
                confirm: detail.confirm,
                filters: detail.filters || {},
                bulk_max: detail.bulk_max,
                agent: detail.agent,
            };
            this.action = action;
            this.selection = detail.selection || null;
            this.errors = {};
            this.result = null;
            this.resultState = null;
            this.resultDetails = [];
            this._reloadOnClose = false;
            this.submitting = false;
            this.formValues = {};
            if (action.params) {
                for (const param of action.params) {
                    // 'info' params render static help text and have no input value.
                    if (param.type === 'info') continue;
                    if (param.type === 'entity_ref') {
                        this.formValues[param.name] = this.resolveEntityRefDefault(param, action);
                        continue;
                    }
                    this.formValues[param.name] = param.default ?? (param.type === 'boolean' ? false : '');
                }
            }
            // Nothing to ask here: the review window is the confirmation.
            if (action.agent && !action.params?.length) {
                this.startAgent({});
                return;
            }
            this.isOpen = true;
            // Focus trap: focus the first input after render
            this.$nextTick(() => {
                const firstInput = this.$root.querySelector('input, textarea, select');
                if (firstInput) firstInput.focus();
            });
        },

        resolveEntityRefDefault(param, action) {
            const def = param.default ?? 'trigger';
            const compatible = param.entity === action.entityType;
            let ids = [];
            if ((def === 'trigger' || def === 'both') && compatible && action.entityIds) {
                // For single-entity placement entityIds has one element; for bulk it has all
                // selected IDs. Spreading the full array is intentional — the caller limits
                // to ids[0] for multi=false params below.
                ids.push(...action.entityIds.map(Number));
            }
            if ((def === 'selection' || def === 'both') && compatible) {
                const sel = this.selection || window.Alpine?.store('bulkSelection');
                if (sel && sel.selectedIds) {
                    for (const id of sel.selectedIds) {
                        const numId = Number(id);
                        if (!ids.includes(numId)) ids.push(numId);
                    }
                }
            }
            if (param.multi) return ids;
            return ids.length > 0 ? ids[0] : null;
        },

        effectiveFilters(param) {
            return param.filters || this.action?.filters || {};
        },

        openPickerFor(param) {
            const existing = param.multi
                ? (this.formValues[param.name] || [])
                : (this.formValues[param.name] != null ? [this.formValues[param.name]] : []);
            const self = this;
            Alpine.store('entityPicker').open({
                entityType: param.entity,
                existingIds: existing,
                lockedFilters: self.effectiveFilters(param),
                multiSelect: param.multi,
                onConfirm: (ids) => {
                    if (param.multi) {
                        const seen = new Set(self.formValues[param.name] || []);
                        const next = [...(self.formValues[param.name] || [])];
                        for (const id of ids) {
                            if (!seen.has(id)) { seen.add(id); next.push(id); }
                        }
                        self.formValues[param.name] = next;
                    } else {
                        self.formValues[param.name] = ids.length > 0 ? ids[0] : null;
                    }
                },
            });
        },

        removeEntityRefId(param, id) {
            if (param.multi) {
                this.formValues[param.name] = (this.formValues[param.name] || []).filter(x => x !== id);
            } else {
                this.formValues[param.name] = null;
            }
        },

        /**
         * Close the modal, and put focus back where the reader came from.
         *
         * `x-trap` returns focus to whatever had it when the trap armed, and for a
         * card action that is a menu item the menu has since hidden — connected,
         * `display:none`, unfocusable — so Cancel and Escape dropped the reader on
         * `<body>`. `_opener` is the menu's own trigger button, which is still on
         * screen.
         *
         * `handOff` is the one caller that must not restore: it is passing the opener
         * to the jobs panel, which will move focus itself once it has mounted.
         */
        close({ handOff = false } = {}) {
            const opener = this._opener;
            const reload = this._reloadOnClose;
            this.isOpen = false;
            this.action = null;
            this._reloadOnClose = false;
            if (handOff) return;
            // A partly-successful run changed something, so the page behind this
            // modal is stale. Reloading on dismissal rather than on a timer is
            // what lets the reader finish reading which entities failed.
            if (reload) {
                if (this.selection?.refresh) { this.selection.deselectAll(); void this.selection.refresh(); } else window.location.reload();
                return;
            }
            this.$nextTick(() => restoreFocus(opener));
        },

        isParamVisible(param) {
            if (!param.show_when) return true;
            for (const key of Object.keys(param.show_when)) {
                const expected = param.show_when[key];
                const actual = this.formValues[key];
                if (Array.isArray(expected)) {
                    if (!expected.includes(actual)) return false;
                } else {
                    if (actual !== expected) return false;
                }
            }
            return true;
        },

        optionLabel(param, opt) {
            return (param?.option_labels && Object.prototype.hasOwnProperty.call(param.option_labels, opt))
                ? param.option_labels[opt]
                : opt;
        },

        ungroupedOptions(param) {
            const opts = param?.options || [];
            const groups = param?.option_groups;
            if (!Array.isArray(groups) || groups.length === 0) return opts;
            const grouped = new Set();
            for (const g of groups) {
                if (Array.isArray(g?.options)) {
                    for (const o of g.options) grouped.add(o);
                }
            }
            return opts.filter(o => !grouped.has(o));
        },

        /**
         * Read a sync run's outcome off the response.
         *
         * The server has always sent it and the modal has always ignored it: a
         * single run answers with the ActionResult itself ({success, message}),
         * a bulk run with {results: [ActionResult, ...]}. Neither carries a job
         * id or a redirect, so both landed in the same branch that announced
         * success unconditionally and reloaded the page 1.5s later — including
         * for a handler that refused, and for a bulk run where every entity
         * failed.
         */
        applyResult(data) {
            this.result = data;
            this.resultDetails = [];

            const entries = Array.isArray(data?.results) ? data.results : null;
            if (!entries) {
                // Single run. `success` is a plain bool on the wire, so it is
                // always present; treat a malformed response as a failure
                // rather than announcing a success nobody reported.
                this.resultState = data?.success === true ? 'ok' : 'failed';
                return;
            }

            const failed = [];
            entries.forEach((entry, i) => {
                if (entry?.success === true) return;
                const id = this.action?.entityIds?.[i];
                failed.push({
                    id: id ?? null,
                    message: entry?.message || 'failed',
                });
            });

            this.resultDetails = failed;
            if (failed.length === 0) {
                this.resultState = 'ok';
            } else if (failed.length === entries.length) {
                this.resultState = 'failed';
            } else {
                this.resultState = 'partial';
                // Some entities were changed, so the page behind us is stale.
                this._reloadOnClose = true;
            }
        },

        /** The headline shown in the result box. */
        resultMessage() {
            const entries = Array.isArray(this.result?.results) ? this.result.results : null;
            if (!entries) {
                return this.result?.message
                    || (this.resultState === 'ok' ? 'Action completed successfully' : 'Action failed');
            }
            const failures = this.resultDetails.length;
            const total = entries.length;
            if (failures === 0) {
                return `Action completed successfully on ${total} ${total === 1 ? 'entity' : 'entities'}`;
            }
            return `${failures} of ${total} failed`;
        },

        /**
         * Hand an action with an agent task over to the review window. This modal closes
         * first and the window opens a tick later, as the jobs panel does below: neither
         * opens over the other.
         */
        startAgent(params) {
            const { plugin, action, label, entityType, entityIds } = this.action;
            const opener = this._opener;
            this.close({ handOff: true });
            this.$nextTick(() => {
                runAgentAction({ plugin, action, label, entityType, entityId: Number(entityIds[0]), params, opener })
                    .catch((error) => console.error(error));
            });
        },

        async submit() {
            if (this.submitting) return;

            this.errors = {};
            if (this.action.params) {
                for (const param of this.action.params) {
                    if (param.type === 'info') continue;
                    if (!this.isParamVisible(param)) continue;
                    const val = this.formValues[param.name];
                    if (param.type === 'entity_ref') {
                        const count = param.multi ? (val || []).length : (val != null ? 1 : 0);
                        if (param.required && count === 0) {
                            this.errors[param.name] = `${param.label} is required`;
                        } else if (param.multi && param.min != null && count < param.min) {
                            this.errors[param.name] = `${param.label}: at least ${param.min} required`;
                        } else if (param.multi && param.max != null && param.max > 0 && count > param.max) {
                            this.errors[param.name] = `${param.label}: at most ${param.max} allowed`;
                        }
                        continue;
                    }
                    if (param.required && !val && val !== 0 && val !== false) {
                        this.errors[param.name] = `${param.label} is required`;
                    }
                }
            }
            if (Object.keys(this.errors).length > 0) return;

            // Strip values for params that are currently hidden by show_when so
            // a stale default (e.g. an aspect_ratio left at "4:3" after toggling
            // enhance_resolution off) doesn't leak into the request body.
            const visibleParams = {};
            if (this.action.params) {
                for (const param of this.action.params) {
                    if (param.type === 'info') continue;
                    if (!this.isParamVisible(param)) continue;
                    visibleParams[param.name] = this.formValues[param.name];
                }
            } else {
                Object.assign(visibleParams, this.formValues);
            }

            if (this.action.agent) {
                this.startAgent(visibleParams);
                return;
            }

            this.submitting = true;
            // The run this continuation speaks for. Cancel stays enabled while a
            // request is in flight, so the reader can close this modal and open another
            // action before the first answer arrives — and the first answer then
            // called close() on the *second* modal, discarding a half-filled form and
            // opening the jobs panel for a run the reader had abandoned.
            const seq = ++this._submitSeq;
            const superseded = () => seq !== this._submitSeq;
            try {
                const resp = await fetch('/v1/jobs/action/run', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({
                        plugin: this.action.plugin,
                        action: this.action.action,
                        entity_ids: this.action.entityIds.map(Number),
                        params: visibleParams,
                    }),
                });

                const data = await resp.json();

                if (superseded()) return;

                if (!resp.ok) {
                    // Two refusal shapes reach here. A single-message failure is
                    // {"error": "..."}; a validation failure — entity refs, and
                    // now the action's own filters — is {"errors": [{field,
                    // message}]}, one entry per offending entity.
                    //
                    // Only the first was read, so every validation refusal
                    // announced itself as a bare "Action failed" while the
                    // server had already said which entities were at fault. On a
                    // bulk run that is the whole diagnosis: the user selected
                    // twenty cards and needs to know which one the action does
                    // not apply to, not that something went wrong.
                    const detailed = Array.isArray(data.errors)
                        ? data.errors.map((e) => e && (e.message || e.field)).filter(Boolean)
                        : [];
                    this.errors._general = detailed.length
                        ? detailed.join('; ')
                        : data.error || 'Action failed';
                    return;
                }

                if (data.job_id || data.job_ids) {
                    // The opener travels with the request to open the panel. Closing
                    // this modal and asking for the panel in the same tick leaves the
                    // panel reading `document.activeElement`, which is this modal's Run
                    // button — still connected for one more tick, then torn down by the
                    // x-if. The panel's restore rejects a detached node and falls back
                    // to its own header trigger, so the reader ended a plugin action
                    // somewhere they had never been.
                    const opener = this._opener;
                    this.close({ handOff: true });
                    // Asked for after this modal has actually gone, not in the same
                    // tick as close(). The panel declines to open underneath an open
                    // dialog — two aria-modal dialogs at once is the defect either way
                    // round — and until Alpine flushes, the x-if still has this one
                    // mounted, so a synchronous request would be refused by the guard
                    // that exists to protect the reader from it.
                    // The canonical ids of the Jobs this run started, so the panel
                    // can show the reader their job rather than whatever group
                    // happens to be at its top.
                    const jobIds = [data.canonicalJobId, ...(Array.isArray(data.jobs) ? data.jobs.map(entry => entry?.canonicalJobId) : [])]
                        .filter((id, index, all) => typeof id === 'string' && id && all.indexOf(id) === index);
                    this.$nextTick(() => {
                        window.dispatchEvent(new CustomEvent('jobs-panel-open', {
                            detail: { returnFocusTo: opener, jobIds },
                        }));
                    });
                } else if (data.redirect && data.success !== false) {
                    // A refusal that also carries a redirect stays here and says
                    // why; navigating away would be the old bug in another
                    // costume, with the reason never shown at all.
                    window.location.href = data.redirect;
                } else {
                    this.applyResult(data);
                    if (this.resultState !== 'ok') return;
                    setTimeout(() => {
                        // Guarded like the rest of the continuation: this fires a
                        // second and a half later, by which time the reader may have
                        // closed this result and opened another action. Closing *that*
                        // modal and reloading the page discards a form they are in the
                        // middle of filling in.
                        if (superseded()) return;
                        this.close();
                        if (this.selection?.refresh) { this.selection.deselectAll(); void this.selection.refresh(); } else window.location.reload();
                    }, 1500);
                }
            } catch (err) {
                if (superseded()) return;
                this.errors._general = err.message;
            } finally {
                // Not unconditionally: clearing it from a superseded run would unlock
                // the Run button of a submission that is still in flight.
                if (!superseded()) this.submitting = false;
            }
        },
    };
}
