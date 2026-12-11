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

// guardTemplateEditor wires the two page-level behaviours of these editors that
// read the store from outside any component. It does nothing on other pages.
//
// Leaving while a generated draft waits for Apply, or while a whole-template run
// is in flight, asks first with the browser's own prompt. Saving navigates, so it
// asks too: saving drops the unapplied draft, which exists nowhere else.
//
// A failed save comes back as the form with an error banner (?error=); the
// banner takes focus so the reason is the first thing read.
//
// Save sits both at the end of the form and in the nav box, so a second press
// while the first save is still on its way would post the form twice (the
// second answered "a category with that name already exists"). The form takes
// one submission; when a pending draft makes the browser ask first, no flag is
// set, since the reader may choose to stay and save again later.
export function guardTemplateEditor(Alpine) {
  const form = document.getElementById('template-editor-form');
  if (!form) return;
  let submitting = false;
  // Capture phase, ahead of every other submit handler, so a blocked second
  // press opens no lint confirmation either.
  document.addEventListener('submit', (event) => {
    if (event.target !== form || !submitting) return;
    event.preventDefault();
    event.stopImmediatePropagation();
  }, true);
  // Bubble phase, after the form's own handlers: a submit one of them stopped
  // (the lint check stops it, asks, then submits again) is not on its way.
  document.addEventListener('submit', (event) => {
    if (event.target !== form || event.defaultPrevented) return;
    const state = Alpine.store('templateEditor');
    if (state && (state.pending || state.running)) return;
    submitting = true;
  });
  // A page restored from the back-forward cache starts a fresh submission.
  window.addEventListener('pageshow', (event) => { if (event.persisted) submitting = false; });
  window.addEventListener('beforeunload', (event) => {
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
