// One way for any form control to say where content it just wrote came from.
// The templateBundle component on the carrier form listens and posts the
// entries as revisionApplied with the save (see recordApplied there).
export const REVISION_APPLIED_EVENT = 'revision-applied';

export function announceApplied(entry) {
  document.dispatchEvent(new CustomEvent(REVISION_APPLIED_EVENT, { detail: { entry } }));
}

// Dispatched when content that announceApplied reported is thrown away again
// (the Section Visibility "Discard layout changes"). Every entry whose slot
// matches is dropped from what the save reports; entries for other fields stay.
export const REVISION_DISCARDED_EVENT = 'revision-discarded';

export function announceDiscarded(slot) {
  if (typeof document === 'undefined') return;
  document.dispatchEvent(new CustomEvent(REVISION_DISCARDED_EVENT, { detail: { slot } }));
}

// entryIsForSlot reports whether a `loaded:<n>:<slot>` entry names the slot. A
// whole-revision `loaded:<n>` entry names no slot and is kept.
export function entryIsForSlot(entry, slot) {
  return typeof entry === 'string' && /^loaded:[^:]+:/.test(entry) && entry.endsWith(':' + slot);
}
