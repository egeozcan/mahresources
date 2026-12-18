// src/components/blockDrafts.js
// Local drafts of typed text in a note's text, heading and to-do blocks
// (docs/plans/2026-12-17-note-editing-ux.md, section 4, "Leaving safely"). While
// a block's edit is unsaved its content is also kept in localStorage, with the
// stored content it was edited from, so a crash, a killed tab or a confirmed
// beforeunload prompt does not lose it: the next visit offers to Restore it.
//
// Every storage call is wrapped: a full or disabled storage only means no draft.
// Drafts never leave the browser.

export const DRAFT_PREFIX = 'mah-block-draft:';
// Over this a draft is not written (the beforeunload prompt covers the block).
export const DRAFT_MAX_BYTES = 256 * 1024;
// Older than this and a draft is dropped when the page loads.
export const DRAFT_MAX_AGE_MS = 30 * 24 * 60 * 60 * 1000;

// Block types whose typed content is drafted.
export const DRAFT_TYPES = new Set(['text', 'heading', 'todos']);

export function getStorage() {
  try {
    return globalThis.localStorage || null;
  } catch {
    return null;
  }
}

export const draftKey = (userId, noteId, blockId) => `${DRAFT_PREFIX}${userId}:${noteId}:${blockId}`;

// A key's parts, or null when it is not a draft key of this shape.
export function parseDraftKey(key) {
  if (typeof key !== 'string' || !key.startsWith(DRAFT_PREFIX)) return null;
  const [userId, noteId, blockId] = key.slice(DRAFT_PREFIX.length).split(':');
  if (userId === undefined || noteId === undefined || blockId === undefined) return null;
  return { userId, noteId, blockId };
}

// Structural equality that ignores object key order: Postgres jsonb does not
// keep it, so a stored block can come back with its keys reordered.
export function sameContent(a, b) {
  if (a === b) return true;
  if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null) return false;
  if (Array.isArray(a) !== Array.isArray(b)) return false;
  if (Array.isArray(a)) return a.length === b.length && a.every((v, i) => sameContent(v, b[i]));
  const keys = Object.keys(a);
  if (keys.length !== Object.keys(b).length) return false;
  return keys.every((k) => Object.prototype.hasOwnProperty.call(b, k) && sameContent(a[k], b[k]));
}

// What "Copy text" puts on the clipboard: the plain text of a text or heading
// block, a to-do list's labels one per line, otherwise the JSON.
export function draftText(type, content) {
  if (content === undefined || content === null) return '';
  if ((type === 'text' || type === 'heading') && typeof content.text === 'string') return content.text;
  if (type === 'todos' && Array.isArray(content.items)) return content.items.map((item) => String(item?.label ?? '')).join('\n');
  return JSON.stringify(content, null, 2);
}

// Set by the logout form's submit listener. From then on nothing writes a draft,
// so the pagehide flush cannot bring back what the logout just cleared.
let loggingOut = false;
export const isLoggingOut = () => loggingOut;
export function resetLoggingOutForTests() {
  loggingOut = false;
}

// Returns true when the draft was written.
export function writeDraft(storage, key, entry) {
  if (!storage || loggingOut) return false;
  try {
    const text = JSON.stringify(entry);
    if (text.length > DRAFT_MAX_BYTES / 4 && new TextEncoder().encode(text).length > DRAFT_MAX_BYTES) {
      storage.removeItem(key);
      return false;
    }
    storage.setItem(key, text);
    return true;
  } catch {
    return false;
  }
}

export function removeDraft(storage, key) {
  try {
    storage?.removeItem(key);
  } catch {
    // Nothing to do: the draft stays until it expires.
  }
}

function draftKeys(storage) {
  const keys = [];
  try {
    for (let i = 0; i < storage.length; i++) {
      const key = storage.key(i);
      if (typeof key === 'string' && key.startsWith(DRAFT_PREFIX)) keys.push(key);
    }
  } catch {
    // An unreadable storage has no drafts to list.
  }
  return keys;
}

// Logging out: every draft goes, whoever's it was.
export function clearAllDrafts(storage = getStorage()) {
  if (!storage) return;
  for (const key of draftKeys(storage)) removeDraft(storage, key);
}

// The load-time pass: drops drafts of any other account (an expired session cannot
// run code, so the previous user's drafts are still here at the next sign-in) and
// drafts past their age. A draft that cannot be parsed goes too.
export function sweepDrafts(storage, userId, now) {
  if (!storage) return;
  for (const key of draftKeys(storage)) {
    const parts = parseDraftKey(key);
    let entry = null;
    try {
      entry = JSON.parse(storage.getItem(key));
    } catch {
      entry = null;
    }
    const expired = !entry || typeof entry.savedAt !== 'number' || now - entry.savedAt > DRAFT_MAX_AGE_MS;
    if (!parts || String(parts.userId) !== String(userId) || expired) removeDraft(storage, key);
  }
}

// This account's drafts for one note: [{ blockId, key, entry }].
export function readNoteDrafts(storage, userId, noteId) {
  if (!storage) return [];
  const found = [];
  for (const key of draftKeys(storage)) {
    const parts = parseDraftKey(key);
    if (!parts || String(parts.userId) !== String(userId) || String(parts.noteId) !== String(noteId)) continue;
    try {
      const entry = JSON.parse(storage.getItem(key));
      if (entry && typeof entry === 'object' && entry.content !== undefined) found.push({ blockId: parts.blockId, key, entry });
    } catch {
      removeDraft(storage, key);
    }
  }
  return found;
}

// The submit capture listener's test: does this form post to /logout?
export function isLogoutForm(form, base = globalThis.location?.href) {
  try {
    const action = form?.getAttribute?.('action') ?? form?.action;
    if (action === null || action === undefined) return false;
    return new URL(action, base).pathname === '/logout';
  } catch {
    return false;
  }
}

// One capturing submit listener on the document: a form that posts to /logout
// clears every draft before the POST (the account menu and the confirmation page
// both post that way).
export function installLogoutDraftClear(doc = globalThis.document) {
  doc?.addEventListener('submit', (event) => {
    if (!isLogoutForm(event.target)) return;
    loggingOut = true;
    clearAllDrafts();
  }, true);
}
