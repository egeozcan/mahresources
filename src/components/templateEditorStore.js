import { askToConfirm } from './confirmDialog.js';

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
// Save sits both at the end of the form and in the nav box, so a second press
// while the first save is on its way would post the form twice (the second
// answered "a category with that name already exists"). The form takes one
// submission. The browser's Stop button fires nothing a page can hear, so the
// lock lapses after SUBMIT_LOCK_MS: a stopped save leaves Save working again.
//
// A failed save comes back as the form with an error banner (?error=); the
// banner takes focus so the reason is the first thing read.
export const SUBMIT_LOCK_MS = 15000;

export function guardTemplateEditor(Alpine) {
  const form = document.getElementById('template-editor-form');
  if (!form) return;
  let submitting = false;
  let lockTimer = null;
  let confirmedDrop = false;
  const unlock = () => {
    submitting = false;
    clearTimeout(lockTimer);
    lockTimer = null;
  };
  // Capture phase, ahead of every other submit handler, so a blocked press
  // opens no lint confirmation either.
  document.addEventListener('submit', (event) => {
    if (event.target !== form) return;
    if (submitting) {
      event.preventDefault();
      event.stopImmediatePropagation();
      return;
    }
    const state = Alpine.store('templateEditor');
    if (confirmedDrop || !state || (!state.pending && !state.running)) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    const submitter = event.submitter && event.submitter.form === form ? event.submitter : null;
    const message = state.running
      ? 'Templates are still being generated. Saving now stops waiting for them.'
      : 'A generated draft is not applied. Saving now leaves it out, and it is lost.';
    askToConfirm(message, { title: state.running ? 'Save without the generated templates?' : 'Save without the draft?', confirmLabel: 'Save without it', cancelLabel: 'Keep reviewing' })
      .then((ok) => {
        if (!ok) return;
        confirmedDrop = true;
        try { form.requestSubmit(submitter); } finally { confirmedDrop = false; }
      });
  }, true);
  // Bubble phase, after the form's own handlers: a submit one of them stopped
  // (the lint check stops it, asks, then submits again) is not on its way.
  document.addEventListener('submit', (event) => {
    if (event.target !== form || event.defaultPrevented) return;
    submitting = true;
    clearTimeout(lockTimer);
    lockTimer = setTimeout(unlock, SUBMIT_LOCK_MS);
  });
  // A page restored from the back-forward cache starts a fresh submission.
  window.addEventListener('pageshow', (event) => { if (event.persisted) unlock(); });
  window.addEventListener('beforeunload', (event) => {
    // A save on its way was already asked about (or had nothing to ask about).
    if (submitting) return;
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
