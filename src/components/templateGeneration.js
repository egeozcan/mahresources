import { askToConfirm } from './confirmDialog.js';
import { announceApplied } from './revisionApplied.js';
import { afterDialogTeardown, returnFocusToGenerate, makeRedisclose, approvedFields, reviewDisclosure } from './generationDisclosure.js';
import { runHost } from './templateRun.js';
import { withheldFields } from './privacyLegend.js';
import { changedSince, changeSummary, diffRows, draftSegments, draftWarnings, notAppliedSummary } from './templateDraftReview.js';
import { dismissGenerationNotice, noticeGenerationEnd } from './generationEndNotice.js';
import { currentSectionConfigJson } from './sectionConfigForm.js';

// The CodeMirror view behind a field's editor container, or a promise of it: the editor
// mounts from a lazy import, and a prompt can be submitted before that lands. Settles null
// for an editor that could not be built.
function editorFor(container) {
  return Promise.resolve(container?._cmView || container?._cmReady || null);
}

// A field of the pending draft with what Apply does to it: before is the field
// as it stood when Generate was pressed. Only a changed field that had content
// gets a line view; a new field's draft text is the whole change, and a field
// Apply will not write (blocked or withheld) changes nothing.
function reviewField(field, before) {
  if (field.blocked || field.withheld) return { ...field, summary: notAppliedSummary(before), diff: [] };
  const summary = changeSummary(before, field.text);
  const diff = summary.status === 'changed' || summary.status === 'cleared' ? diffRows(before, field.text) : [];
  return { ...field, summary, diff };
}

// Shared generation state for a template/CSS pair or a standalone schema/CSS editor.
export function templateGeneration({ fieldName = '', mode = 'html' } = {}) {
  return {
    ...runHost(),
    mode,
    // One prompt and draft state shared by all fields this control generates.
    generationPrompt: '',
    generating: false,
    generationError: '',
    generationStatus: '',
    generatedContent: '',
    generatedSlots: null,
    _generatedForm: null,
    generatedValid: null,
    generatedIssues: [],
    // The pending draft, one { name, text, css } per field it would write. It is
    // shown as text in the review panel and reaches no editor before Apply.
    generatedFields: [],
    _draftSnapshot: {},
    // The send was refused with 409: what would be sent changed after review.
    groundingChanged: false,
    _generationRequestId: 0,

    // The cluster host's teardown. codeEditor spreads this object into its own and
    // defines its own destroy, which calls stopGeneration too.
    destroy() {
      this.stopGeneration();
    },

    // A method, not a getter: codeEditor spreads this object into its own, and a
    // spread copies a getter's value once instead of the getter.
    hasDraft() {
      return this.generatedFields.length > 0;
    },

    // How the pending draft ended: 'ready' to apply, or 'review' when it has
    // issues or cannot be applied as it stands.
    draftOutcome() {
      return this.generatedValid === false || this.draftBlocked() || this.draftWithheld().length ? 'review' : 'ready';
    },

    // Signal the end of a sent request: a notice when its result is out of
    // sight, a tab-title mark when the page is in the background. A cancelled
    // run ends at the reader's own word and is not signalled.
    _noticeEnd(label) {
      const status = (this.$refs || {}).generateStatus;
      const host = status?.closest('[data-generation-host]');
      const locate = () => host?.querySelector('[data-generation-review]') || status || null;
      // A failure clears the status line (hidden when empty); its message is in the error line.
      const locateError = () => host?.querySelector('[data-generation-error]') || (this.$refs || {}).generatePrompt || null;
      if (this.hasDraft()) {
        const ready = this.draftOutcome() === 'ready';
        noticeGenerationEnd({
          kind: ready ? 'ready' : 'review',
          heading: ready ? 'Template draft ready' : 'Template draft needs review',
          detail: `${label}: see what changes, then Apply or Discard.`,
          locate,
        });
      } else if (this.generationError) {
        noticeGenerationEnd({ kind: 'failed', heading: 'Template generation failed', detail: `${label}: ${this.generationError}`, locate: locateError });
      } else if (this.groundingChanged) {
        noticeGenerationEnd({ kind: 'review', heading: 'Generation needs another review', detail: `${label}: the data to be sent changed.`, locate });
      }
    },

    // A draft holding half a pair (a reply cut off before the companion
    // arrived) is shown for review but cannot be applied.
    draftBlocked() {
      return this.generatedFields.some((field) => field.blocked);
    },

    // Fields Privacy mode withheld; the draft (a pair applies whole) cannot be applied.
    draftWithheld() {
      return this.generatedFields.filter((field) => field.withheld).map((field) => field.name);
    },

    // Pair controls resolve the HTML editor by name; standalone controls use
    // their own CodeMirror component. Both share the same generation workflow.
    generationContext() {
      const form = fieldName ? this.$el.closest('form') : this.$refs.editorContainer.closest('form');
      const input = fieldName ? form?.querySelector(`input[name="${fieldName}"]`) : this.$refs.hiddenInput;
      const container = fieldName
        ? input?.closest('[x-data]')?.querySelector('[x-ref="editorContainer"]')
        : this.$refs.editorContainer;
      const view = fieldName ? container?._cmView : this.view;
      return { form, name: fieldName || input?.getAttribute('name') || '', view, container };
    },

    // generateFromPrompt asks the server to draft this slot (or MetaSchema) from
    // the natural-language prompt, grounded on the carrier + a sample entity read
    // from the shared templatePreview store. Every draft, valid or not, is held
    // for review as text and reaches the editors only on Apply: an applied draft
    // refreshes the live preview, which runs its scripts against the entity.
    async generateFromPrompt() {
      // Every submission replaces whatever came before it, including one about to be
      // refused below: a request still waiting for its editors, or still in flight, must
      // not land a draft after the reader has asked for something else.
      // A new run supersedes the previous one: abort it and any open review first.
      this.stopGeneration();
      dismissGenerationNotice();
      const requestId = ++this._generationRequestId;
      // Created before the dry run: teardown or supersession while preparing aborts it.
      const requestSignal = this.beginRequest();
      // Set once the reader approves the send: only a sent request's end is signalled.
      let sentLabel = '';
      this.generating = false;
      this.run = null;
      const prompt = (this.generationPrompt || '').trim();
      this.generationError = '';
      this.generationStatus = '';
      this.generatedContent = '';
      this.generatedSlots = null;
      this.generatedValid = null;
      this.generatedIssues = [];
      this.generatedFields = [];
      this._draftSnapshot = {};
      this.groundingChanged = false;

      if (!prompt) {
        this.generationError = 'Describe what you want first.';
        return;
      }

      const store = (window.Alpine && window.Alpine.store('templatePreview')) || {};
      const generatePath = store.generatePath || '';
      if (!generatePath) {
        this.generationError = 'Generation is unavailable on this form.';
        return;
      }

      const { form, name: fieldName, container } = this.generationContext();
      let target = fieldName === 'MetaSchema' ? 'metaschema' : 'slot';
      const base = fieldName.endsWith('CSS') ? fieldName.slice(0, -3) : fieldName;
      const pair = [base, `${base}CSS`];
      if (base !== 'Custom' && pair.every((name) => form?.querySelector(`input[name="${name}"]`))) target = 'cluster';

      // Every editor the draft will be written into has to exist before the request goes
      // out: the snapshot Apply checks for edits made meanwhile is read from them. A pair
      // needs its CSS editor too, or the draft would be dropped at apply. A prompt
      // submitted while they are still mounting waits for them rather than being refused,
      // and says so. The control stays usable while it waits, so a load that stalls reads
      // as a wait rather than as a generation in progress, and submitting again replaces
      // the waiting request.
      const editors = target === 'cluster'
        ? pair.map((name) => form.querySelector(`input[name="${name}"]`)?.closest('[x-data]')?.querySelector('[x-ref="editorContainer"]'))
        : [container];
      let views = editors.map((editor) => editor?._cmView || null);
      if (views.some((editorView) => !editorView)) {
        this.generationStatus = 'Waiting for the editor to load…';
        views = await Promise.all(editors.map(editorFor));
        if (requestId !== this._generationRequestId) return;
        if (views.some((editorView) => !editorView)) {
          this.generationError = 'The editor could not be loaded. Reload the page to try again.';
          this.generationStatus = '';
          return;
        }
      }
      const view = target === 'cluster' ? views[pair.indexOf(fieldName)] : views[0];
      const pairSnapshot = Object.fromEntries(pair.map((name) => [name, form?.querySelector(`input[name="${name}"]`)?.value || '']));
      this._generatedForm = form;
      const metaSchema = (form && form.querySelector('input[name="MetaSchema"]')?.value) || '';
      const snapshot = view.state.doc.toString();
      const body = {
        target,
        slot: target === 'metaschema' ? '' : fieldName,
        mode: this.mode,
        content: target === 'cluster' ? JSON.stringify(pairSnapshot) : snapshot,
        metaSchema,
        prompt,
        categoryId: store.categoryId || 0,
        entityId: store.entityId || 0,
        // The category's unsaved identity, layout and other slots ground the
        // draft; the server falls back to the saved values and leaves out
        // the slots this request writes.
        name: form?.querySelector('[name="name"]')?.value || '',
        description: form?.querySelector('[name="Description"]')?.value || '',
        sectionConfig: currentSectionConfigJson(),
        siblingSlots: JSON.stringify(Object.fromEntries(
          [...(form?.querySelectorAll('input[name^="Custom"]') || [])].map((input) => [input.name, input.value]),
        )),
      };
      // The frozen body: every request of this generation, dry runs included, is this
      // plus the fields the call adds.
      const frozen = Object.freeze({ ...body });
      const post = (extra, { signal, stream = false } = {}) => fetch(generatePath, {
        method: 'POST',
        headers: stream ? { 'Content-Type': 'application/json', Accept: 'text/event-stream' } : { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ...frozen, ...extra }),
        signal,
      });
      // Missing refs (a test fixture, a partial render) only cost the focus moves.
      const { generateButton, generateStatus, generatePrompt } = this.$refs || {};

      try {
        // A dry run assembles exactly what would be sent and sends nothing; the
        // reader approves it before the real request goes out with its hash.
        this.generating = true;
        this.generationStatus = 'Preparing what will be sent…';
        const dryResp = await post({ dryRun: true }, { signal: requestSignal });
        const disclosure = await dryResp.json().catch(() => null);
        if (requestId !== this._generationRequestId) return;
        if (!dryResp.ok || !disclosure?.groundingHash) {
          this.generationError = (disclosure && (disclosure.error || disclosure.Error)) || `Generation failed (${dryResp.status})`;
          this.generationStatus = '';
          return;
        }
        // Generate is enabled while the dialog is open, so Cancel can return to it.
        this.generating = false;
        this.generationStatus = '';
        // A harness disclosure carries the opt-ins; toggling one repeats the dry run.
        const harness = !!disclosure.optIns;
        const owner = {};
        this._reviewOwner = owner;
        const approval = await reviewDisclosure(disclosure, [generateButton, generateStatus, generatePrompt], {
          owner,
          redisclose: makeRedisclose(post, () => requestId === this._generationRequestId, harness),
        });
        if (this._reviewOwner === owner) this._reviewOwner = null;
        if (requestId !== this._generationRequestId || !approval) return;
        sentLabel = target === 'cluster' ? base : fieldName;

        this.generating = true;
        this.generationStatus = 'Generating…';
        // Generate is disabled while the request runs, so the status region holds
        // focus until it settles; the dialog has to be gone first or its trap
        // pulls focus back.
        afterDialogTeardown().then(() => {
          if (requestId === this._generationRequestId && this.generating) generateStatus?.focus();
        });
        const sent = approvedFields(approval, harness);
        let resp;
        let data;
        if (harness) {
          const outcome = await this.streamRun((signal) => post(sent, { signal, stream: true }), `${generatePath}/finish`);
          if (requestId !== this._generationRequestId) return;
          if (outcome.kind === 'json') {
            resp = outcome.resp;
            data = await resp.json().catch(() => null);
            // A body that was still decoding when this request was superseded is not adopted.
            if (requestId !== this._generationRequestId) return;
            this.adoptJsonResult(resp, data);
          } else if (outcome.kind === 'result') {
            resp = { ok: true, status: 200 };
            data = outcome.data;
            this.endRun('done', { transcript: data?.transcript, stopReason: data?.stopReason, legend: data?.legend });
          } else {
            const message = outcome.kind === 'error'
              ? (outcome.data?.error || outcome.data?.Error || 'Generation failed.')
              : 'The connection closed before the run finished.';
            this.endRun(outcome.kind === 'error' ? 'error' : 'closed', { transcript: outcome.data?.transcript, stopReason: outcome.data?.stopReason, legend: outcome.data?.legend, error: message });
            this.generationError = message;
            this.generationStatus = '';
            return;
          }
        } else {
          resp = await post(sent);
          data = await resp.json().catch(() => null);
        }
        if (requestId !== this._generationRequestId) return;
        if (resp.status === 409) {
          // Never reopen the dialog by itself: another modal may be open by now.
          this.groundingChanged = true;
          this.generationStatus = 'The data to be sent changed.';
          return;
        }
        if (!resp.ok) {
          this.generationError = (data && (data.error || data.Error)) || `Generation failed (${resp.status})`;
          this.generationStatus = '';
          return;
        }

        const withheld = withheldFields(data);
        // Issues are read first: a truncated reply can arrive with half a pair or
        // nothing at all, and its diagnostic is what the reader needs to see.
        this.generatedIssues = data && Array.isArray(data.issues) ? data.issues : [];
        const issueText = this.generatedIssues.map((i) => i.message).filter(Boolean).join('; ');
        const completePair = target === 'cluster' && data?.slots && pair.every((name) => typeof data.slots[name] === 'string');
        if (target === 'cluster' && !completePair && !issueText) {
          this.generationError = 'The model must return both the template and its CSS.';
          this.generationStatus = '';
          return;
        }
        if (completePair) {
          this.generatedSlots = Object.fromEntries(pair.map((name) => [name, data.slots[name]]));
        } else if (target === 'cluster') {
          // Half a pair with its diagnostic: listed for review, never applied.
          this.generatedFields = pair
            .filter((name) => typeof data?.slots?.[name] === 'string')
            .map((name) => reviewField({ name, text: data.slots[name], css: name.endsWith('CSS'), blocked: true }, pairSnapshot[name]));
          this.generationError = issueText;
          this.generationStatus = '';
          return;
        }
        this.generatedContent = this.generatedSlots ? this.generatedSlots[fieldName] : (target !== 'cluster' && data && data.content) || '';
        this.generatedValid = !!(data && data.valid);

        // A harness run can submit an empty standalone field on purpose ("content":""),
        // which is a reviewable draft that clears the editor only on Apply. Classic
        // output with no content is still a failure.
        const submittedEmpty = harness && target !== 'cluster' && !this.generatedContent
          && typeof data?.content === 'string' && Array.isArray(data.submitted) && data.submitted.includes(fieldName);
        if (!this.generatedContent && !this.generatedSlots && !submittedEmpty && !withheld.size) {
          this.generationError = issueText || 'The model returned no content.';
          this.generationStatus = '';
          return;
        }

        const fields = this.generatedSlots ? pair : [fieldName];
        this._draftSnapshot = this.generatedSlots ? pairSnapshot : { [fieldName]: snapshot };
        this.generatedFields = fields.map((name) => reviewField({
          name,
          text: this.generatedSlots ? this.generatedSlots[name] : this.generatedContent,
          css: name.endsWith('CSS') || this.mode === 'css',
          // Privacy mode withheld it (it carried a Placeholder): never applicable.
          withheld: withheld.has(name),
          blocked: fields.some((f) => withheld.has(f)),
        }, this._draftSnapshot[name]));
        // Display only: the repaired note is for the reader, and Apply depends on
        // the pending draft, never on this text.
        const repairedNote = data?.repair?.applied ? ' (auto-repaired)' : '';
        if (!this.generatedValid) {
          this.generationStatus = `Generated draft needs review${repairedNote}. Read it below; Apply writes it anyway.`;
          this.generationError = issueText || 'Generated content has issues.';
          return;
        }
        this.generationStatus = `Generated draft is ready${repairedNote}. Read it below, then Apply.`;
      } catch (err) {
        if (requestId !== this._generationRequestId) return;
        if (err?.name === 'AbortError') {
          this.endRun('cancelled');
          this.generationStatus = 'Run cancelled. Nothing was changed.';
          return;
        }
        this.generationError = err.message || 'Network error';
        this.generationStatus = '';
      } finally {
        if (requestId === this._generationRequestId) {
          this.generating = false;
          // Measured after focus has settled: returning focus to Generate can
          // scroll the result into view, and then no notice is needed.
          const settled = returnFocusToGenerate(this, generateStatus, generateButton, [generatePrompt]);
          if (sentLabel) {
            Promise.resolve(settled).then(() => {
              if (requestId === this._generationRequestId) this._noticeEnd(sentLabel);
            });
          }
        }
      }
    },

    // The editor view a draft field would be written into.
    _viewFor(name) {
      if (!this.generatedSlots) return this.generationContext().view;
      const input = this._generatedForm?.querySelector(`input[name="${name}"]`);
      return input?.closest('[x-data]')?.querySelector('[x-ref="editorContainer"]')?._cmView || null;
    },

    // applyGenerated writes the pending draft. A field edited since the request
    // started (typing, a preset, another generation) is named and the user asked
    // first; cancelling keeps their text.
    async applyGenerated() {
      if (!this.hasDraft() || this.draftBlocked()) return;
      const draft = this.generatedFields;
      const edits = draft.map(({ name, text }) => ({ name, text, view: this._viewFor(name) }));
      if (edits.some(({ view }) => !view)) return;
      const views = Object.fromEntries(edits.map(({ name, view }) => [name, view]));
      const changed = changedSince(this._draftSnapshot, edits.map(({ name }) => name), (name) => views[name].state.doc.toString());
      if (changed.length) {
        const confirmed = await askToConfirm(
          `${changed.join(' and ')} changed since you asked for this draft. Replace ${changed.length === 1 ? 'it' : 'them'} with the draft?`,
          // Apply is removed with the panel once the draft is written, so the
          // dialog's own focus return needs somewhere stable to land.
          { title: 'Replace your edits?', confirmLabel: 'Replace', cancelLabel: 'Keep my edits', fallbackFocus: () => this._focusChain().find((el) => el?.isConnected && !el.disabled && el.getClientRects().length > 0) },
        );
        if (!confirmed || this.generatedFields !== draft) return;
      }
      for (const { view, text } of edits) view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } });
      announceApplied('generated');
      dismissGenerationNotice();
      this.discardGenerated();
      this.generationStatus = 'Generated draft applied.';
      this._focusAfterPanelCloses();
    },

    // Discard from the panel's button: the panel goes, and focus with it.
    discardFromPanel() {
      dismissGenerationNotice();
      this.discardGenerated();
      this._focusAfterPanelCloses();
    },

    // Apply and Discard live in the panel they remove; once Alpine has torn it
    // down, focus would be on <body>, so it goes back to Generate.
    _focusAfterPanelCloses() {
      const [button, ...fallbacks] = this._focusChain();
      returnFocusToGenerate(this, null, button, fallbacks);
    },

    // Where focus goes when the control's own button cannot take it: Generate,
    // then its status region, then its prompt.
    _focusChain() {
      const refs = this.$refs || {};
      return [refs.generateButton, refs.generateStatus, refs.generatePrompt];
    },

    discardGenerated() {
      this.generatedFields = [];
      this._draftSnapshot = {};
      this.generatedContent = '';
      this.generatedSlots = null;
      this.generatedValid = null;
      this.generatedIssues = [];
      this.generationError = '';
      this.generationStatus = '';
    },

    draftSegments,
    draftWarnings,
  };
}
