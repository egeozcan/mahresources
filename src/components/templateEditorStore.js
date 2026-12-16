import { askToConfirm } from './confirmDialog.js';
import { afterDialogTeardown } from './generationDisclosure.js';

// templateEditor is the one shared state of a template carrier editor (category,
// resource category, note type) that lives outside any single component:
//
//   locked  - a revision load has locked the form (it is inert until it arrives)
//   running - the whole-template generator has a request in flight
//   pending - a generated draft waits for Apply or Discard
//
// The generator writes running and pending; the revision loader writes locked.
// Readers outside the form (the nav box's Save and draft line, the leave guard)
// read only this store, because the sidebar is outside every form component.

export function registerTemplateEditorStore(Alpine) {
  Alpine.store('templateEditor', {
    locked: !!document.querySelector('form[data-revision-locked]'),
    running: false,
    pending: false,
  });
}

// guardTemplateEditor wires the page-level behaviours of these editors that
// read the store from outside any component. It does nothing on other pages.
//
// Leaving while a generated draft waits for Apply, or while a whole-template run
// is in flight, asks first with the browser's own prompt.
//
// Saving drops the unapplied draft (or the running generation) too, but Save
// asks in the app's own dialog instead: the browser's prompt says nothing about
// a draft, and a Save whose prompt the reader accepted could not be told apart
// from one they declined, so a second press could post the form again.
//
// The reader's "Save without it" holds until what it was about changes (a run
// becomes a draft, a draft is discarded and another arrives), not for one
// submission: the lint check stops a submit, asks, and submits again later, and
// that retry must not bring the draft question back. "Send again" likewise
// holds until a submission actually goes out.
//
// Save sits both at the end of the form and in the nav box, so a second press
// while the first save is on its way would post the form twice (the second
// answered "a category with that name already exists"). The form takes one
// submission. The browser's Stop button fires nothing a page can hear, so a
// press after SUBMIT_LOCK_MS asks whether to send the save again: silence
// cannot tell a stopped save from a slow one, and the reader can.
//
// A failed save comes back as the form with an error banner (?error=); the
// banner takes focus so the reason is the first thing read.
export const SUBMIT_LOCK_MS = 15000;

export function guardTemplateEditor(Alpine) {
  const form = document.getElementById('template-editor-form');
  if (!form) return;
  let submitting = false;
  let submittedAt = 0;
  let resend = false;
  let confirmedDrop = false;
  let asking = false;
  const state = () => Alpine.store('templateEditor');
  // What "Save without it" was said about: a run, a draft, or nothing. Any
  // change is a new question.
  let consentKind = null;
  Alpine.effect(() => {
    const s = state();
    const kind = s && s.running ? 'running' : s && s.pending ? 'pending' : null;
    if (kind !== consentKind) confirmedDrop = false;
    consentKind = kind;
  });
  const kindNow = () => {
    const s = state();
    return s && s.running ? 'running' : s && s.pending ? 'pending' : null;
  };
  // A save is on its way: sent, and not yet older than the lock.
  const inFlight = () => submitting && Date.now() - submittedAt < SUBMIT_LOCK_MS;
  // The save's own navigation is starting: the leave prompt it would raise was
  // already answered by the draft question. Only that moment counts; a save
  // stopped later must not silence the prompt for a Cancel link or Back.
  const LEAVING_FOR_SAVE_MS = 2000;
  const leavingForSave = () => submitting && Date.now() - submittedAt < LEAVING_FOR_SAVE_MS;
  // Retry once the dialog has handed focus back, so a dialog the retry raises
  // (the lint warning) finds the Save that was pressed as its opener.
  const retry = (submitter) => afterDialogTeardown().then(() => afterDialogTeardown()).then(() => form.requestSubmit(submitter));
  const submitterOf = (event) => (event.submitter && event.submitter.form === form ? event.submitter : null);
  const ask = (event, message, options) => {
    event.preventDefault();
    event.stopImmediatePropagation();
    if (asking) return Promise.resolve(false);
    asking = true;
    // The pressed Save, unless it cannot take focus back (the nav's Save inside
    // a collapsed "On this page", named by an Enter in a field): then the field.
    const submitter = submitterOf(event);
    // A button in a closed <details> still has client rects; checkVisibility does not count it.
    const canFocus = (el) => (typeof el.checkVisibility === 'function' ? el.checkVisibility() : el.getClientRects().length > 0);
    const opener = submitter && canFocus(submitter) ? submitter : document.activeElement;
    return askToConfirm(message, { ...options, opener }).finally(() => { asking = false; });
  };
  // Capture phase, ahead of every other submit handler, so a blocked press
  // opens no lint confirmation either.
  document.addEventListener('submit', (event) => {
    // A submit another guard already cancelled (an unsendable section layout,
    // stopped on the window in the capture phase) is not a save: it neither
    // asks nor counts as sent.
    if (event.target !== form || event.defaultPrevented) return;
    const submitter = submitterOf(event);
    if (submitting && !resend) {
      if (inFlight()) {
        event.preventDefault();
        event.stopImmediatePropagation();
        return;
      }
      ask(event, 'The save sent earlier has not finished. If you stopped it, or it seems stuck, send it again.', { title: 'Send the save again?', confirmLabel: 'Send again', cancelLabel: 'Keep waiting', destructive: false })
        .then((ok) => {
          if (!ok) return;
          resend = true;
          retry(submitter);
        });
      return;
    }
    const s = state();
    if (confirmedDrop || !s || (!s.pending && !s.running)) return;
    const message = s.running
      ? 'Templates are still being generated. Saving now stops waiting for them.'
      : 'A generated draft is not applied. Saving now leaves it out, and it is lost.';
    const askedKind = kindNow();
    ask(event, message, { title: s.running ? 'Save without the generated templates?' : 'Save without the draft?', confirmLabel: 'Save without it', cancelLabel: 'Keep reviewing' })
      .then((ok) => {
        if (!ok) return;
        // The run turned into a draft while the dialog was open: the answer was
        // about the run, so the retry asks about the draft.
        if (kindNow() === askedKind) confirmedDrop = true;
        retry(submitter);
      });
  }, true);
  // Bubble phase, after the form's own handlers: a submit one of them stopped
  // (the lint check stops it, asks, then submits again) is not on its way.
  document.addEventListener('submit', (event) => {
    if (event.target !== form || event.defaultPrevented) return;
    submitting = true;
    resend = false;
    submittedAt = Date.now();
  });
  // A page restored from the back-forward cache starts a fresh submission.
  window.addEventListener('pageshow', (event) => { if (event.persisted) submitting = false; });
  window.addEventListener('beforeunload', (event) => {
    // A save on its way was already asked about (or had nothing to ask about).
    if (leavingForSave()) return;
    const state = Alpine.store('templateEditor');
    if (!state || (!state.pending && !state.running)) return;
    event.preventDefault();
    event.returnValue = '';
  });
  const banner = document.querySelector('[data-testid="form-error-banner"]');
  if (banner) {
    banner.setAttribute('tabindex', '-1');
    // After Alpine has initialised, so no component's own focus moves later.
    document.addEventListener('alpine:initialized', () => setTimeout(() => banner.focus(), 0), { once: true });
  }
}
