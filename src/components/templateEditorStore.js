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
