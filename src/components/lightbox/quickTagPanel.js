// src/components/lightbox/quickTagPanel.js

import { abortableFetch } from '../../index.js';
import { FOCUSABLE_IN_CONTAINER, focusFirstIn, focusOn, focusedElement } from '../../utils/focus.js';
import * as userSettings from '../../userSettings.js';

// Letter keys for the tags of an open collection, in order: the home row, A to L.
const COLLECTION_KEYS = ['a', 's', 'd', 'f', 'g', 'h', 'j', 'k', 'l'];

// Tags in a collection are often one family ("Kamera Ölçeği: Yakın", "Kamera Ölçeği: Uzak"),
// so their names only differ past the width a slot or a drawer button can show. This lifts
// the leading words every name shares, so the drawer can print them once as its heading and
// give each button only the part that tells it apart. It cuts only after a separator, and
// never so far that a name is left with nothing of its own. A bare hyphen joins a compound
// ("close-up") rather than separating words, so it is no boundary; " - " still is, by its spaces.
const NAME_SEPARATOR = /[\s:/\\|>·•–—_.,;]/u;
const LEADING_SEPARATORS = /^[\s:/\\|>·•–—_.,;-]+/u;
const TRAILING_SEPARATORS = /[\s:/\\|>·•–—_.,;-]+$/u;

const isSeparator = c => c !== undefined && NAME_SEPARATOR.test(c);

// A word starts at cut when something of its own begins there and the name breaks right
// before it: after a separator ("Kamera Ölçeği"), at a capital after a small letter
// ("KameraÖlçeği"), or at a digit after a letter ("Take2"). Nothing else counts, so a cut
// never lands inside a word, where a suffix would be torn off its stem ("Koltu" over "k").
const LOWER = /\p{Ll}/u;
const UPPER = /\p{Lu}/u;
const LETTER = /\p{L}/u;
const DIGIT = /\p{Nd}/u;

function isWordStart(name, cut) {
  if (cut <= 0 || cut >= name.length || isSeparator(name[cut])) return false;
  const before = name[cut - 1];
  const at = name[cut];
  return isSeparator(before)
    || (LOWER.test(before) && UPPER.test(at))
    || (LETTER.test(before) && DIGIT.test(at));
}

function wordStartAtOrBefore(name, pos) {
  let cut = Math.min(pos, name.length - 1);
  while (cut > 0 && !isWordStart(name, cut)) cut--;
  return cut;
}

// A shared start only counts up to a point where both names break: "Bacak" is no word that
// "Bacaklar" shares with "Bacak Bacak Üstüne".
function breaksAt(name, k) {
  return k === name.length || isSeparator(name[k]) || isSeparator(name[k - 1]) || isWordStart(name, k);
}

function isWordSuffixOf(text, name) {
  if (name === text) return true;
  return name.endsWith(text) && isWordStart(name, name.length - text.length);
}

// Splits each name of a collection into the start it shares with its closest sibling and the
// tail that tells it apart, cutting only at a word start. The drawer fades the shared start and
// lets it give way first, so the tail is what stays readable on a narrow button. Every tail is
// unique in the collection: one that would read the same as another tag ("Kamera Önü Vazo"
// beside "Vazo") grows a word to the left until it does not, up to the whole name.
export function splitAgainstSiblings(names) {
  return names.map((name, i) => {
    let overlap = 0;
    names.forEach((other, j) => {
      if (j === i) return;
      let k = 0;
      while (k < name.length && k < other.length && name[k] === other[k]) k++;
      while (k > 0 && !(breaksAt(name, k) && breaksAt(other, k))) k--;
      overlap = Math.max(overlap, k);
    });
    // Where a sibling ends on a separator ("Cat" beside "Cat food"), the tail starts past it.
    let cut = overlap;
    while (cut < name.length && isSeparator(name[cut])) cut++;
    if (!isWordStart(name, cut)) cut = wordStartAtOrBefore(name, cut);
    const others = names.filter((_, j) => j !== i);
    while (cut > 0 && others.some(other => isWordSuffixOf(name.slice(cut), other))) {
      cut = wordStartAtOrBefore(name, cut - 1);
    }
    if (cut === 0) return { shared: '', tail: name };
    return { shared: name.slice(0, cut).trimEnd(), tail: name.slice(cut) };
  });
}

export function splitSharedPrefix(names) {
  const none = { prefix: '', rests: names.slice() };
  if (names.length < 2) return none;
  const first = names[0];
  let end = 0;
  while (end < first.length && names.every(n => n[end] === first[end])) end++;
  for (; end > 0; end--) {
    if (!NAME_SEPARATOR.test(first[end - 1])) continue;
    const prefix = first.slice(0, end).replace(TRAILING_SEPARATORS, '');
    const rests = names.map(n => n.slice(end).replace(LEADING_SEPARATORS, ''));
    if (prefix && rests.every(Boolean)) return { prefix, rests };
  }
  return none;
}
const COLLECTION_DRAWER_ID = 'quick-tag-collection';

const REVEAL_MARGIN_PX = 8;

// Scrolls the quick-tag panel so `target` (a drawer opened under its slot's row) is in view,
// without pushing `anchor` (the slot that opened it) up under the sticky header: when both do
// not fit, the slot wins and the drawer's top part shows under it.
export function revealInPanel(panel, target, anchor) {
  if (!panel || !target) return;
  const box = panel.getBoundingClientRect();
  const header = panel.firstElementChild;
  const top = box.top + (header && getComputedStyle(header).position === 'sticky' ? header.getBoundingClientRect().height : 0) + REVEAL_MARGIN_PX;
  const bottom = box.bottom - REVEAL_MARGIN_PX;
  const t = target.getBoundingClientRect();
  const a = (anchor ?? target).getBoundingClientRect();
  const delta = Math.min(a.top - top, Math.max(0, t.bottom - bottom));
  // One adjustment before paint. No subsequent frame can undo a wheel scroll.
  if (Math.abs(delta) >= 1) panel.scrollTop += delta;
}

const TAB_LABELS = [
  { name: 'QUICK 1', key: 'Z' },
  { name: 'QUICK 2', key: 'X' },
  { name: 'QUICK 3', key: 'C' },
  { name: 'QUICK 4', key: 'V' },
  { name: 'RECENT',  key: 'B' },
];

function padArray(arr, len) {
  const result = (arr || []).slice(0, len);
  while (result.length < len) result.push(null);
  return result;
}

function cloneSlotValue(slot) {
  if (Array.isArray(slot)) return slot.map(tag => tag && typeof tag === 'object' ? { ...tag } : tag);
  return slot && typeof slot === 'object' ? { ...slot } : slot;
}

function cloneQuickSlots(quickSlots) {
  return [
    padArray(quickSlots?.[0], 9).map(cloneSlotValue),
    padArray(quickSlots?.[1], 9).map(cloneSlotValue),
    padArray(quickSlots?.[2], 9).map(cloneSlotValue),
    padArray(quickSlots?.[3], 9).map(cloneSlotValue),
  ];
}

// A collection's or a panel's name, as typed: trimmed, at most NAME_MAX characters, and
// null for anything else, blank included, so an unnamed one falls back to what it shows now.
const NAME_MAX = 40;
function cleanName(value) {
  if (typeof value !== 'string') return null;
  return value.trim().slice(0, NAME_MAX).trim() || null;
}

function emptySlotNames() {
  return [0, 1, 2, 3].map(() => Array(9).fill(null));
}

function cloneRecentTags(recentTags) {
  return padArray(recentTags, 9).map(cloneSlotValue);
}

function tagKey(tag) {
  return tag?.id ?? tag?.ID;
}

function slotTags(slot) {
  if (!slot) return [];
  return (Array.isArray(slot) ? slot : [slot])
    .filter(Boolean)
    .map(cloneSlotValue);
}

function mergeQuickSlotValues(serverSlot, localSlot) {
  const merged = slotTags(serverSlot);
  const seen = new Set(merged.map(tagKey));
  for (const tag of slotTags(localSlot)) {
    const key = tagKey(tag);
    if (seen.has(key)) continue;
    merged.push(tag);
    seen.add(key);
  }
  return merged.length ? merged : null;
}

function mergeRecentTags(serverRecentTags, localRecentTags) {
  const merged = [];
  const seen = new Set();
  const add = tag => {
    if (!tag) return;
    const key = tagKey(tag);
    if (seen.has(key)) return;
    merged.push(cloneSlotValue(tag));
    seen.add(key);
  };
  cloneRecentTags(localRecentTags).forEach(add);
  cloneRecentTags(serverRecentTags).forEach(add);
  return padArray(merged, 9);
}

/**
 * Quick tag panel state/methods for the lightbox store.
 * All methods use `this` which is bound to the Alpine store.
 */
export const quickTagPanelState = {
  quickTagPanelOpen: false,
  activeTab: 0, // 0-3=QUICK, 4=RECENT
  quickSlots: [
    Array(9).fill(null),
    Array(9).fill(null),
    Array(9).fill(null),
    Array(9).fill(null),
  ],
  lastQuickTab: 0,
  _pendingQuickSlots: new Set(),
  editingSlotIndex: null,
  // The collection (a slot holding several tags) open inline under its row, or null.
  expandedSlotIndex: null,
  _expandedClickOutsideHandler: null,
  // A QUICK slot being dragged ({ tab, index }), the slot or tab under it, the slots a move
  // just filled (pulsed once), and the pending hover-to-open of another panel's tab.
  slotDrag: null,
  slotDropTarget: null,
  slotLanded: [],
  _slotLandedTimer: null,
  _tabSpring: null,
  _slotFocusPending: false,
  recentTags: Array(9).fill(null),
  tabLabels: TAB_LABELS,
  // Names given to QUICK slots ([panel][slot]; shown on collections) and to QUICK panels, or null.
  slotNames: emptySlotNames(),
  panelNames: [null, null, null, null],
  // Gate persistence until the server-backed settings have hydrated the store, so a
  // fresh page's default (empty) state never overwrites the user's saved slots.
  _quickTagsReady: false,
  _quickTagsPendingSave: false,
  _quickTagsDirtySlots: [],
  _quickTagsDirtyRecents: false,
  _quickTagsDirtyFlowMode: false,

  // ---- Batch tagging pipeline (Tier 1) ----
  // Auto-advance to the next image after a successful quick-slot add (Item 5).
  flowModeEnabled: false,
  // One-shot prefix threaded into the next announcePosition() so the flow advance
  // is announced together with the new position in a single live-region message.
  _pendingFlowPrefix: '',
  // Snapshot of the previous image's tags so R can repeat them onto the next (Item 4).
  _carryForwardTags: [],
  _carryForwardName: '',
  // In-memory undo ring of batch tag writes; each entry can be inverted even after
  // the user has navigated away from the affected image (Item 6).
  _undoRing: [],
  _undoRingMax: 20,

  // ---- Context-aware suggested tags (Tier 3) ----
  // One-tap suggestions for the current image, unioned + ranked server-side from
  // similar images, co-occurring tags, and the owner group's popular tags.
  suggestedTags: [],
  suggestedTagsLoading: false,
  // Per-resource cache so paging back to a resource paints instantly.
  _suggestedCache: new Map(),
  // Monotonic token so a late response for a previous resource can't paint.
  _suggestedReq: 0,
  _suggestedDirty: null,
};

export const quickTagPanelMethods = {
  // ==================== Persistence ====================

  // Load quick/recent tags from the server-backed user-settings store. Async: waits for
  // the initial settings fetch, then hydrates the store. The v1→v3 schema migrations are
  // preserved for blobs imported from the old localStorage key. Persistence is enabled
  // only after this settles (_quickTagsReady) so a fresh page's default state can never
  // overwrite the user's saved slots before they load.
  async _loadQuickTagsFromStorage() {
    let pendingEdits = null;
    try {
      await userSettings.whenLoaded();
      const data = userSettings.get('quickTags');
      if (this._quickTagsPendingSave) pendingEdits = this._capturePendingQuickTagEdits();
      if (data && typeof data === 'object') this._applyQuickTagsData(data);
      if (pendingEdits) this._applyPendingQuickTagEdits(pendingEdits);
    } catch (e) {
      console.warn('Failed to load quick tags:', e);
    } finally {
      if (this._quickTagsPendingSave && !pendingEdits) {
        pendingEdits = this._capturePendingQuickTagEdits();
      }
      this._quickTagsReady = true;
      if (pendingEdits) {
        this._resetPendingQuickTagEdits();
        this._saveQuickTagsToStorage();
      }
    }
  },

  _applyQuickTagsData(data) {
    // Migration v1 → v2: flat `slots` array to nested quickSlots
    if (Array.isArray(data.slots) && !Array.isArray(data.quickSlots)) {
      data.quickSlots = [
        padArray(data.slots, 9),
        Array(9).fill(null),
        Array(9).fill(null),
      ];
      data.version = 2;
    }

    // Migration v2 → v3: single-tag slots to multi-tag arrays, 3→4 tabs
    if (!data.version || data.version < 3) {
      if (Array.isArray(data.quickSlots)) {
        // Wrap each non-null single-tag {id, name} in [{ id, name }]
        data.quickSlots = data.quickSlots.map(tab =>
          (tab || []).map(slot => slot && !Array.isArray(slot) ? [slot] : slot)
        );
        // Extend from 3 to 4 inner arrays
        while (data.quickSlots.length < 4) {
          data.quickSlots.push(Array(9).fill(null));
        }
      }
      data.version = 3;
    }

    if (Array.isArray(data.quickSlots)) {
      this.quickSlots = [
        padArray(data.quickSlots[0], 9),
        padArray(data.quickSlots[1], 9),
        padArray(data.quickSlots[2], 9),
        padArray(data.quickSlots[3], 9),
      ];
    }
    if (Array.isArray(data.slotNames)) {
      this.slotNames = [0, 1, 2, 3].map(t =>
        padArray(Array.isArray(data.slotNames[t]) ? data.slotNames[t] : [], 9).map(cleanName));
    }
    if (Array.isArray(data.panelNames)) {
      this.panelNames = [0, 1, 2, 3].map(t => cleanName(data.panelNames[t]));
    }
    if (typeof data.flowMode === 'boolean') this.flowModeEnabled = data.flowMode;
    if (Array.isArray(data.recentTags)) this.recentTags = padArray(data.recentTags, 9);
    // drawerOpen / activeTab are deliberately NOT restored: the load is async, so applying
    // them after the user has opened the panel or switched tabs would clobber that action
    // (e.g. close a panel the user just opened). They stay transient, per-session UI state.
  },

  // Persist durable quick-tag state (fire-and-forget). Transient UI (panel open, active
  // tab) is excluded — it must not be written on every open/tab switch, and restoring it
  // across the async load would race with user interaction. No-ops until the initial load
  // has hydrated the store, so a fresh page's default state cannot overwrite saved slots.
  _saveQuickTagsToStorage(change = {}) {
    if (!this._quickTagsReady) {
      this._markPendingQuickTagEdit(change);
      return;
    }
    userSettings.set('quickTags', {
      version: 3,
      quickSlots: this.quickSlots,
      recentTags: this.recentTags,
      slotNames: this.slotNames,
      panelNames: this.panelNames,
      flowMode: this.flowModeEnabled,
    });
  },

  _markPendingQuickTagEdit({ slot = null, recents = false, flowMode = false } = {}) {
    this._quickTagsPendingSave = true;
    if (slot) {
      const [tabIdx, slotIdx] = slot;
      const key = `${tabIdx}:${slotIdx}`;
      const dirtySlots = Array.isArray(this._quickTagsDirtySlots) ? this._quickTagsDirtySlots : [];
      if (!dirtySlots.includes(key)) this._quickTagsDirtySlots = [...dirtySlots, key];
    }
    if (recents) this._quickTagsDirtyRecents = true;
    if (flowMode) this._quickTagsDirtyFlowMode = true;
  },

  _capturePendingQuickTagEdits() {
    return {
      quickSlots: cloneQuickSlots(this.quickSlots),
      recentTags: cloneRecentTags(this.recentTags),
      flowModeEnabled: this.flowModeEnabled,
      dirtySlots: Array.isArray(this._quickTagsDirtySlots) ? [...this._quickTagsDirtySlots] : [],
      dirtyRecents: this._quickTagsDirtyRecents,
      dirtyFlowMode: this._quickTagsDirtyFlowMode,
    };
  },

  _applyPendingQuickTagEdits(pendingEdits) {
    for (const key of pendingEdits.dirtySlots) {
      const [tabIdx, slotIdx] = key.split(':').map(Number);
      if (!Number.isInteger(tabIdx) || !Number.isInteger(slotIdx)) continue;
      if (tabIdx < 0 || tabIdx >= 4 || slotIdx < 0 || slotIdx >= 9) continue;
      this.quickSlots[tabIdx][slotIdx] = mergeQuickSlotValues(
        this.quickSlots[tabIdx][slotIdx],
        pendingEdits.quickSlots[tabIdx][slotIdx],
      );
    }
    if (pendingEdits.dirtySlots.length) this.quickSlots = [...this.quickSlots];
    if (pendingEdits.dirtyRecents) {
      this.recentTags = mergeRecentTags(this.recentTags, pendingEdits.recentTags);
    }
    if (pendingEdits.dirtyFlowMode) this.flowModeEnabled = pendingEdits.flowModeEnabled;
  },

  _resetPendingQuickTagEdits() {
    this._quickTagsPendingSave = false;
    this._quickTagsDirtySlots = [];
    this._quickTagsDirtyRecents = false;
    this._quickTagsDirtyFlowMode = false;
  },

  // ==================== Tab Management ====================

  switchTab(tabIndex) {
    if (tabIndex < 0 || tabIndex > 4) return;
    if (this.expandedSlotIndex !== null) this.collapseExpanded({ announce: false });
    // A control only the QUICK panels have (a slot's +, Rename) goes when RECENT opens. Focus on it
    // moves to the open tab instead of falling out of the panel; two frames, so the swap has run.
    const panel = document.querySelector?.('[data-quick-tag-panel]');
    const hadFocus = !!panel?.contains(document.activeElement);
    this.activeTab = tabIndex;
    if (this.isQuickTab()) this.lastQuickTab = tabIndex;
    this.editingSlotIndex = null;
    if (hadFocus) {
      requestAnimationFrame(() => requestAnimationFrame(() => {
        const now = focusedElement();
        if (now && now !== document.body && document.contains(now)) return;
        focusOn(panel.querySelector(`[data-quick-tab="${tabIndex}"]`));
      }));
    }
    this.announce(`Switched to ${this.panelName(tabIndex)} tab`);
  },

  getActiveTabSlots() {
    if (this.activeTab < 4) return this.quickSlots[this.activeTab];
    return this.recentTags;
  },

  isQuickTab() {
    return this.activeTab < 4;
  },

  // ==================== Open / Close ====================

  openQuickTagPanel(event) {
    // Responsive exclusivity: close edit panel on narrow viewports
    if (window.innerWidth < 1024 && this.editPanelOpen) {
      this.closeEditPanel();
    }
    // The "Edit Tags" toggle hides as the panel opens. If it had focus, move focus on rather
    // than leave it on <body>; two frames, so x-show has run, and only while still lost.
    // Activated from the keyboard, focus goes into the panel, as openEditPanel does. Clicked
    // (event.detail > 0), it parks on the viewer instead: the panel's first control is its
    // Close button, and Space or Enter pressed to move on after mouse tagging would close it.
    const toggle = document.querySelector('button[title="Edit tags"]');
    if (toggle && document.activeElement === toggle) {
      const pointer = (event?.detail ?? 0) > 0;
      requestAnimationFrame(() => requestAnimationFrame(() => {
        const now = focusedElement();
        if (!this.isOpen || !this.quickTagPanelOpen || (now && now !== toggle)) return;
        if (pointer) focusOn(toggle.closest('[role="dialog"][aria-modal="true"]'));
        else focusFirstIn(document.querySelector('[data-quick-tag-panel]'));
      }));
    }
    this.quickTagPanelOpen = true;
    this.announce('Edit tags panel opened');
    // The panel narrows the media viewport — re-clamp pan so a zoomed image stays on
    // screen (BH: M7). rAF lets the new width class apply first.
    requestAnimationFrame(() => this.constrainPan());

    // Ensure resource details are loaded (reuses editPanel cache), revalidating against
    // the server so a stale cached entry is refreshed on (re)open (BH: L5).
    this.fetchResourceDetails(undefined, true);

    // Load context-aware suggestions for the current image (Tier 3).
    this.fetchSuggestedTags(undefined, true);
  },

  closeQuickTagPanel() {
    this._pendingQuickSlots = new Set();
    this.editingSlotIndex = null;
    this.collapseExpanded({ announce: false, restoreFocus: false });
    // The "Edit Tags" toggle is x-show'd on !quickTagPanelOpen. When focus was inside the
    // panel, hand it back there (as closeEditPanel does) instead of dropping it on <body>.
    const panel = document.querySelector('[data-quick-tag-panel]');
    const hadFocus = !!panel?.contains(document.activeElement);
    this.quickTagPanelOpen = false;
    if (hadFocus) {
      // Two frames: x-show reveals the toggle in a frame of its own, queued after this one.
      // Only if focus is still lost by then, so a focus move made meanwhile is not taken back.
      requestAnimationFrame(() => requestAnimationFrame(() => {
        const now = focusedElement();
        if (!now || panel.contains(now)) focusOn(document.querySelector('button[title="Edit tags"]'));
      }));
    }
    // Drop suggestions so a reopen never flashes the previous image's chips, and drop any
    // response still in flight, which would otherwise repaint them after the close.
    ++this._suggestedReq;
    this.suggestedTagsLoading = false;
    this.suggestedTags = [];
    // The media viewport widens again — re-clamp pan to the new bounds (BH: M7).
    requestAnimationFrame(() => this.constrainPan());

    // Only refresh when both panels are closed — the last panel to close triggers the refresh
    if (!this.editPanelOpen && this.needsRefreshOnClose) {
      this.needsRefreshOnClose = false;
      this.refreshPageContent();
    }

    // Clear resource details if edit panel is also closed
    if (!this.editPanelOpen && !this.versionPanelOpen) {
      if (this.detailsAborter) {
        this.detailsAborter();
        this.detailsAborter = null;
      }
      this.resourceDetails = null;
    }

    this.announce('Edit tags panel closed');
  },

  // ==================== Slot Management ====================

  addTagToSlot(index, tag) {
    if (!this.isQuickTab()) return;
    const tabIdx = this.activeTab;
    // tag = { ID: number, Name: string }
    if (!tag) return;
    const entry = { id: tag.ID, name: tag.Name };
    const current = this.quickSlots[tabIdx][index];
    if (current) {
      // Skip if tag already in slot
      if (current.some(t => t.id === tag.ID)) return;
      current.push(entry);
    } else {
      this.quickSlots[tabIdx][index] = [entry];
    }
    // Force Alpine reactivity
    this.quickSlots = [...this.quickSlots];
    // Remove from recents if this tag was there
    const recentIdx = this.recentTags.findIndex(r => r && r.id === tag.ID);
    if (recentIdx !== -1) {
      this.recentTags[recentIdx] = null;
      this.recentTags = [...this.recentTags];
    }
    this._saveQuickTagsToStorage({ slot: [tabIdx, index], recents: recentIdx !== -1 });

    // Dismiss any open popovers in the quick-tag panel
    document.querySelectorAll('[data-quick-tag-panel] [popover]').forEach(p => {
      try { p.hidePopover(); } catch {}
    });
  },

  removeTagFromSlot(index, tagId) {
    if (!this.isQuickTab()) return;
    const tabIdx = this.activeTab;
    const current = this.quickSlots[tabIdx][index];
    if (!current) return;
    const filtered = current.filter(t => t.id !== tagId);
    this.quickSlots[tabIdx][index] = filtered.length > 0 ? filtered : null;
    this.quickSlots = [...this.quickSlots];
    if (!filtered.length) this._writeSlotName(tabIdx, index, null);
    if (this.expandedSlotIndex === index && filtered.length < 2) this.collapseExpanded({ announce: false });
    this._saveQuickTagsToStorage({ slot: [tabIdx, index] });
  },

  clearQuickTagSlot(index) {
    if (!this.isQuickTab()) return;
    const tabIdx = this.activeTab;
    this.quickSlots[tabIdx][index] = null;
    this.quickSlots = [...this.quickSlots];
    this._writeSlotName(tabIdx, index, null);
    if (this.expandedSlotIndex === index) this.collapseExpanded({ announce: false });
    this._saveQuickTagsToStorage({ slot: [tabIdx, index] });
  },

  // ==================== Moving Slots ====================
  // A QUICK slot (one tag or a collection) moves by dragging, by Alt + arrow on its button, or
  // from the Move controls in its editor (which is also the keyboard's way to another panel). Onto an empty slot it moves; onto a filled one the two trade places, so
  // nothing is ever lost. Dropped on a panel's tab, it takes that panel's first free slot, or
  // trades places with its last slot when the panel is full.

  // Where a slot dropped on panel `tab` lands: its first free slot, or the last one when full.
  panelDropIndex(tab) {
    const free = this.quickSlots[tab]?.indexOf(null) ?? -1;
    return free === -1 ? 8 : free;
  },

  // from/to are { tab, index } with tab 0-3. Returns 'moved', 'swapped', or null when nothing
  // changed (same slot, an empty source, a tab that is not a QUICK panel).
  moveQuickSlot(from, to) {
    const valid = p => p && Number.isInteger(p.tab) && p.tab >= 0 && p.tab < 4
      && Number.isInteger(p.index) && p.index >= 0 && p.index < 9;
    if (!valid(from) || !valid(to)) return null;
    if (from.tab === to.tab && from.index === to.index) return null;
    // Before the saved slots load, a move could only be replayed onto them as two additions.
    if (!this._quickTagsReady) {
      this.announce('Quick tags are still loading. Try again in a moment.');
      return null;
    }
    const moving = this.quickSlots[from.tab][from.index];
    if (!moving) return null;
    const displaced = this.quickSlots[to.tab][to.index];

    // An open collection or editor on either slot would now describe the other slot's tags.
    const onActive = p => p.tab === this.activeTab;
    const touches = i => (onActive(from) && i === from.index) || (onActive(to) && i === to.index);
    if (this.expandedSlotIndex !== null && touches(this.expandedSlotIndex)) {
      this.collapseExpanded({ announce: false, restoreFocus: false });
    }
    if (this.editingSlotIndex !== null && touches(this.editingSlotIndex)) this.editingSlotIndex = null;

    this.quickSlots[to.tab][to.index] = moving;
    this.quickSlots[from.tab][from.index] = displaced ?? null;
    this.quickSlots = [...this.quickSlots];
    // A name belongs to its slot's tags, so it travels with them.
    const movingName = this.slotNames[from.tab]?.[from.index] ?? null;
    const displacedName = this.slotNames[to.tab]?.[to.index] ?? null;
    this._writeSlotName(to.tab, to.index, movingName);
    this._writeSlotName(from.tab, from.index, displaced ? displacedName : null);
    this._saveQuickTagsToStorage({ slot: [to.tab, to.index] });

    const where = p => (p.tab === from.tab ? '' : `${this.panelName(p.tab)} `) + `slot ${p.index + 1}`;
    const result = displaced ? 'swapped' : 'moved';
    if (displaced) {
      this.announce(`Swapped slot ${from.index + 1} ${from.tab === to.tab ? 'and' : 'with'} ${where(to)}`);
    } else {
      const movingTags = Array.isArray(moving) ? moving : [moving];
      const title = (movingTags.length > 1 && movingName) || this.slotTitle(movingTags);
      this.announce(`Moved ${title} to ${where(to)}`);
    }
    this._markSlotsLanded(to, displaced ? from : null);
    return result;
  },

  // ==================== Names ====================
  // A collection (a QUICK slot of two or more tags) can be named, and its tile then shows the
  // name instead of its tags. A QUICK panel can be named, and its tab shows that instead of
  // QUICK N. Names are saved with the slots; RECENT has neither.

  _writeSlotName(tab, index, name) {
    if ((this.slotNames[tab]?.[index] ?? null) === name) return;
    const names = this.slotNames.map(row => [...row]);
    names[tab][index] = name;
    this.slotNames = names;
  },

  // The name a slot of the active panel shows: only while it is a collection, else ''.
  collectionName(index) {
    if (!this.isQuickTab() || this._slotTagCount(index) < 2) return '';
    return this.slotNames[this.activeTab]?.[index] ?? '';
  },

  setSlotName(index, value) {
    if (!this.isQuickTab() || !this._quickTagsReady) return;
    const tab = this.activeTab;
    const name = cleanName(value);
    if ((this.slotNames[tab]?.[index] ?? null) === name) return;
    this._writeSlotName(tab, index, name);
    this._saveQuickTagsToStorage();
  },

  panelName(tab) {
    return this.panelNames[tab] ?? TAB_LABELS[tab]?.name ?? '';
  },

  setPanelName(tab, value) {
    if (!Number.isInteger(tab) || tab < 0 || tab >= 4 || !this._quickTagsReady) return;
    const name = cleanName(value);
    if (this.panelNames[tab] === name) return;
    const names = [...this.panelNames];
    names[tab] = name;
    this.panelNames = names;
    this._saveQuickTagsToStorage();
    this.announce(name ? `Panel renamed to ${name}` : `Panel name reset to ${TAB_LABELS[tab].name}`);
  },

  moveQuickSlotToPanel(from, tab) {
    if (!from || tab === from.tab || tab < 0 || tab >= 4) return null;
    return this.moveQuickSlot(from, { tab, index: this.panelDropIndex(tab) });
  },

  // The slot next to `index` in the numpad grid (7 8 9 / 4 5 6 / 1 2 3), or null at an edge.
  slotIndexInDirection(index, direction) {
    const pos = this._numpadOrder.indexOf(index);
    if (pos === -1) return null;
    const row = Math.floor(pos / 3);
    const col = pos % 3;
    const [dr, dc] = { up: [-1, 0], down: [1, 0], left: [0, -1], right: [0, 1] }[direction] ?? [0, 0];
    const r = row + dr;
    const c = col + dc;
    if ((dr === 0 && dc === 0) || r < 0 || r > 2 || c < 0 || c > 2) return null;
    return this._numpadOrder[r * 3 + c];
  },

  // Alt + arrow moves the focused slot to its neighbour, and focus follows it. There is no chord
  // for another panel: Alt + a letter types another character on a Mac (and QWERTZ swaps Z and
  // Y), and Alt + a digit is the browser's tab switch on Linux. The editor's Move controls do it.
  handleSlotMoveKeydown(index, event) {
    if (!event?.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return false;
    if (!this.isQuickTab()) return false;
    const from = { tab: this.activeTab, index };
    const arrow = { ArrowUp: 'up', ArrowDown: 'down', ArrowLeft: 'left', ArrowRight: 'right' }[event.key];
    if (!arrow) return false;
    // Alt + Left is the browser's Back, which closes the viewer. A held key moved the slot once
    // and is swallowed after; a fresh press with no slot that way is left to the browser.
    if (event.repeat) {
      event.preventDefault();
      event.stopPropagation();
      return true;
    }
    const to = this.slotIndexInDirection(index, arrow);
    if (to === null) return false;
    event.preventDefault();
    event.stopPropagation();
    if (!this.moveQuickSlot(from, { tab: from.tab, index: to })) return true;
    this._focusSlot(to);
    return true;
  },

  // Focus a slot of the open panel (its main button, or the empty tile) once it has re-rendered,
  // scrolled into view: a move can put it below the fold. Returns nothing; best effort.
  _focusSlot(index, { addButton = false } = {}) {
    // Until focus lands, a held Alt + arrow reaches <body>; the panel swallows it (see the template).
    this._slotFocusPending = true;
    requestAnimationFrame(() => {
      this._slotFocusPending = false;
      const root = document.querySelector('[data-quick-tag-panel]');
      const el = (addButton && root?.querySelector(`[data-quick-slot-add="${index}"]`))
        || root?.querySelector(`[data-quick-slot="${index}"]`)
        || root?.querySelector(`[data-quick-slot-empty="${index}"]`);
      if (focusOn(el)) revealInPanel(root, el);
    });
  },

  // The slot editor's Move controls, the way to move a slot without dragging or a keyboard:
  // to another slot of this panel (`slot`), or to another panel (`panel`, same rule as a drop on
  // its tab). The editor closes, and focus goes to the slot's Add button where it landed, or
  // back to its old place when it left the panel.
  moveEditingSlot({ slot = null, panel = null }) {
    const index = this.editingSlotIndex;
    if (index === null || !this.isQuickTab()) return;
    const from = { tab: this.activeTab, index };
    const result = panel !== null
      ? this.moveQuickSlotToPanel(from, panel)
      : this.moveQuickSlot(from, { tab: from.tab, index: slot });
    if (!result) return;
    this.editingSlotIndex = null;
    this._focusSlot(panel !== null ? index : slot, { addButton: true });
  },

  // ---- Dragging ----
  // The drag lives in the store, not in dataTransfer, so every slot and tab can tell while it
  // is under the pointer what a drop would do, and say so before the button is let go.

  startSlotDrag(index, event) {
    if (!this.isQuickTab() || !this.getActiveTabSlots()[index]) {
      event?.preventDefault();
      return;
    }
    this.slotDrag = { tab: this.activeTab, index };
    this.slotDropTarget = null;
    // A plain listener, not Alpine's: when a held-over tab opens its panel the source tile can be
    // removed, Alpine drops its handlers with it, and a dragend then reaches neither them nor the
    // window. One on the node itself still hears it.
    event?.currentTarget?.addEventListener?.('dragend', () => this.endSlotDrag(), { once: true });
    const dt = event?.dataTransfer;
    if (dt) {
      dt.effectAllowed = 'move';
      // A type of its own, not text/plain: dropped on a text field (the Info panel's Description)
      // a slot would type its tag names there, and the field saves on blur.
      dt.setData('application/x-mahresources-quick-slot', String(index));
      const tile = event.currentTarget;
      if (tile?.getBoundingClientRect && dt.setDragImage) {
        const r = tile.getBoundingClientRect();
        dt.setDragImage(tile, event.clientX - r.left, event.clientY - r.top);
      }
    }
  },

  isDraggingSlot(index) {
    return !!this.slotDrag && this.slotDrag.tab === this.activeTab && this.slotDrag.index === index;
  },

  // What dropping on slot `index` of the open panel would do: 'move', 'swap', or null.
  slotDropAction(index) {
    if (!this.slotDrag || !this.isQuickTab() || this.isDraggingSlot(index)) return null;
    return this.getActiveTabSlots()[index] ? 'swap' : 'move';
  },

  // What dropping on panel tab `tab` would do, and where: { action, index } or null.
  panelDropPreview(tab) {
    if (!this.slotDrag || tab >= 4 || tab === this.slotDrag.tab) return null;
    const index = this.panelDropIndex(tab);
    return { action: this.quickSlots[tab][index] ? 'swap' : 'move', index };
  },

  slotDragOver(target, event) {
    if (!this.slotDrag) return;
    const ok = target.kind === 'slot' ? this.slotDropAction(target.index) : this.panelDropPreview(target.tab);
    // Hovering a panel's tab opens it after a moment, so the slot can be dropped on a chosen
    // slot there; dropping on the tab itself takes the panel's next free slot at once.
    if (target.kind === 'tab') this._armTabSpring(target.tab);
    if (!ok) {
      if (this.slotDropTarget) this.slotDropTarget = null;
      return;
    }
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = 'move';
    const same = this.slotDropTarget && this.slotDropTarget.kind === target.kind
      && this.slotDropTarget.index === target.index && this.slotDropTarget.tab === target.tab;
    if (!same) this.slotDropTarget = target;
  },

  // Every dragenter and dragover in the window, after the slot's or tab's own: one that no slot or tab took
  // clears the target, and one off the tabs stops a pending tab from opening. Not dragleave,
  // which also fires on moving between a target's own children.
  slotDragOverAnywhere(event) {
    if (!this.slotDrag) return;
    if (!event.target?.closest?.('[data-quick-tab]')) this._disarmTabSpring();
    if (!event.defaultPrevented && this.slotDropTarget) this.slotDropTarget = null;
  },

  isSlotDropTarget(index) {
    return this.slotDropTarget?.kind === 'slot' && this.slotDropTarget.index === index;
  },

  isTabDropTarget(tab) {
    return this.slotDropTarget?.kind === 'tab' && this.slotDropTarget.tab === tab;
  },

  dropOnSlot(index, event) {
    const from = this.slotDrag;
    if (!from) return;
    event?.preventDefault();
    this.endSlotDrag();
    this.moveQuickSlot(from, { tab: this.activeTab, index });
  },

  dropOnTab(tab, event) {
    const from = this.slotDrag;
    if (!from) return;
    event?.preventDefault();
    this.endSlotDrag();
    this.moveQuickSlotToPanel(from, tab);
  },

  endSlotDrag() {
    this.slotDrag = null;
    this.slotDropTarget = null;
    this._disarmTabSpring();
  },

  _armTabSpring(tab) {
    if (tab === this.activeTab || tab >= 4) return this._disarmTabSpring();
    if (this._tabSpring?.tab === tab) return;
    this._disarmTabSpring();
    const timer = setTimeout(() => {
      this._tabSpring = null;
      if (this.slotDrag) this.switchTab(tab);
    }, 600);
    this._tabSpring = { tab, timer };
  },

  _disarmTabSpring() {
    if (!this._tabSpring) return;
    clearTimeout(this._tabSpring.timer);
    this._tabSpring = null;
  },

  // The slots a move just filled pulse once, so the eye finds where things went.
  _markSlotsLanded(...places) {
    this.slotLanded = places.filter(Boolean).map(p => `${p.tab}:${p.index}`);
    clearTimeout(this._slotLandedTimer);
    this._slotLandedTimer = setTimeout(() => { this.slotLanded = []; }, 700);
  },

  hasSlotLanded(index) {
    return this.slotLanded.includes(`${this.activeTab}:${index}`);
  },

  // ==================== Recent Tags ====================

  // Unlike dropping a slot on a full tab, saving a recent tag never displaces one.
  recentDestination() {
    if (!this._quickTagsReady) return null;
    const tab = this.lastQuickTab;
    const index = this.quickSlots[tab].indexOf(null);
    return index < 0 ? null : { tab, index, key: TAB_LABELS[tab].key + (index + 1) };
  },

  saveRecentTag(index) {
    const tag = this.recentTags[index];
    const to = this.recentDestination();
    if (this.isQuickTab() || !tag || !to) return;
    this.switchTab(to.tab);
    this.addTagToSlot(to.index, { ID: tag.id, Name: tag.name });
    this._markSlotsLanded(to);
    this._focusSlot(to.index);
    this.announce(`Saved ${tag.name} to ${this.panelName(to.tab)} slot ${to.index + 1}`);
  },

  recordRecentTag(tag) {
    // tag = { ID: number, Name: string }
    // Skip if this tag is in any quick-add slot
    if (this.quickSlots.some(slots => slots.some(s => s && s.some(t => t.id === tag.ID)))) return;

    const now = Date.now();

    // If already in recents, update ts in place
    const existingIdx = this.recentTags.findIndex(r => r && r.id === tag.ID);
    if (existingIdx !== -1) {
      this.recentTags[existingIdx] = { id: tag.ID, name: tag.Name, ts: now };
      this.recentTags = [...this.recentTags];
      this._saveQuickTagsToStorage({ recents: true });
      return;
    }

    // Find the position to replace: first null, or oldest ts
    let targetIdx = this.recentTags.indexOf(null);
    if (targetIdx === -1) {
      // All filled — find oldest (smallest ts)
      targetIdx = 0;
      for (let i = 1; i < this.recentTags.length; i++) {
        if (this.recentTags[i].ts < this.recentTags[targetIdx].ts) {
          targetIdx = i;
        }
      }
    }

    this.recentTags[targetIdx] = { id: tag.ID, name: tag.Name, ts: now };
    this.recentTags = [...this.recentTags];
    this._saveQuickTagsToStorage({ recents: true });
  },

  // ==================== Tag Toggle ====================

  // Reads the details ONLY when they describe the image on screen. During a cache-miss
  // navigation window `resourceDetails` still holds the previous image, and answering from it
  // paints that image's slot colors — and answers the add/remove question — about a resource
  // the user is not looking at. Neutral is the honest answer until the details land.
  isTagOnResource(tagId) {
    return (this.displayDetails()?.Tags || []).some(t => t.ID === tagId);
  },

  slotMatchState(index) {
    const slots = this.getActiveTabSlots();
    const slot = slots[index];
    if (!slot) return 'none';
    if (!this.displayDetails()) return 'none';

    // Normalize: RECENT entries are single {id, name, ts}, QUICK entries are arrays
    const tags = Array.isArray(slot) ? slot : [slot];
    if (tags.length === 0) return 'none';

    const presentCount = tags.filter(t => this.isTagOnResource(t.id ?? t.ID)).length;
    if (presentCount === tags.length) return 'all';
    if (presentCount > 0) return 'some';
    return 'none';
  },

  // Wait until resourceDetails authoritatively describes the CURRENT image before an
  // add/remove decision is read from it via slotMatchState()/isTagOnResource(). During a
  // cache-miss navigation load window resourceDetails still holds the PREVIOUS image, so a
  // decision made then can pick the wrong action — e.g. a no-op remove instead of the add the
  // user intended (finding #1, decision path). We passively poll the reactive condition rather
  // than firing our own fetchResourceDetails(): the navigation already has one in flight, and a
  // competing fetch would be aborted by onQuickTagResourceChange's follow-up call (shared
  // detailsAborter) — which is exactly what made an eager await unreliable. Display keeps using
  // the stale details (no color flash); only the decision waits. Returns true once details
  // match, false if the user navigated on or details never arrive within the budget.
  async _ensureCurrentDetailsForDecision(maxWaitMs = 3000) {
    const targetId = this.getCurrentItem()?.id;
    if (!targetId) return false;
    if (this.resourceDetails?.ID === targetId) return true;
    const step = 30;
    for (let waited = 0; waited < maxWaitMs; waited += step) {
      await new Promise(r => setTimeout(r, step));
      if (this.getCurrentItem()?.id !== targetId) return false; // navigated on — abandon
      if (this.resourceDetails?.ID === targetId) return true;
    }
    return this.resourceDetails?.ID === targetId;
  },

  slotPending(index) {
    return this._pendingQuickSlots.has(`${this.activeTab}:${index}`);
  },

  // Both "Add all" and a single slot showing "Add" while details load
  // promise an add, even if the image turns out to have every tag.
  async toggleTabTag(index, { intent = null } = {}) {
    const slots = this.getActiveTabSlots();
    const slot = slots[index];
    if (!slot) return;

    // Each visit has its own pending presses. Returning to the same image
    // must not let an earlier write advance Flow or block a new press.
    const pending = this._pendingQuickSlots;
    if (this.slotPending(index)) return;
    const addOnly = intent === 'add' || !this.displayDetails();
    const key = `${this.activeTab}:${index}`;
    pending.add(key);

    // Normalize: RECENT entries are {id, name, ts}, QUICK entries are [{id, name}, ...].
    // Copied now, before the wait below: the slot array is edited in place, so a tag added
    // to it meanwhile must not join a press made before it was there.
    const tags = (Array.isArray(slot) ? slot : [slot]).map(t => ({
      ID: t.id ?? t.ID,
      Name: t.name ?? t.Name,
    }));

    try {
      // Decide add-vs-remove only against the current image's authoritative tags — never a
      // stale load-window snapshot of the previous image (finding #1, decision path).
      if (this.resourceDetails?.ID !== this.getCurrentItem()?.id) {
        const ready = await this._ensureCurrentDetailsForDecision();
        if (pending !== this._pendingQuickSlots) return;
        if (!ready) {
          this.announce('Image still loading — tag not changed');
          return;
        }
      }

      // Decide from the tags this press captured, not from slotMatchState(index), which
      // re-reads getActiveTabSlots() — a tab switch during the await above points that at a
      // different slot, so the decision would be made about tags the user never pressed.
      const allPresent = tags.length > 0 && tags.every(tag => this.isTagOnResource(tag.ID));

      if (allPresent && addOnly) {
        this.announce(tags.length === 1 ? `${tags[0].Name} is already on this image` : `All ${tags.length} tags are already on this image`);
      } else if (allPresent) {
        await this._batchToggleTags(tags, 'remove');
      } else {
        const missing = tags.filter(tag => !this.isTagOnResource(tag.ID));
        if (missing.length > 0) {
          const ok = await this._batchToggleTags(missing, 'add');
          // Flow mode: only advance on a confirmed add, never on remove or failure.
          if (ok && this.flowModeEnabled && pending === this._pendingQuickSlots) this._advanceFlow(missing);
        }
      }
    } finally {
      pending.delete(key);
    }
  },

  // POST a tag add/remove with a bounded retry on transient failures. Returns the final
  // Response (whose .ok the caller checks). A 4xx is returned immediately (a client error
  // won't fix itself); only 5xx and network throws are retried, since the operation is
  // idempotent. Backoff is short and capped so the optimistic UI is not left hanging.
  // The whole retry loop runs inside the per-tag write chain (see _serializeTagWrite), so a
  // later write to any of these tags waits for the last attempt rather than overtaking it.
  _postTagsWithRetry(endpoint, resourceId, tags, attempts = 3) {
    return this._serializeTagWrite(resourceId, tags.map(tag => tag.ID),
      () => this._postTagsAttempts(endpoint, resourceId, tags, attempts));
  },

  async _postTagsAttempts(endpoint, resourceId, tags, attempts) {
    let lastErr = null;
    for (let attempt = 0; attempt < attempts; attempt++) {
      if (attempt > 0) {
        await new Promise(r => setTimeout(r, 150 * attempt));
      }
      const formData = new FormData();
      formData.append('ID', resourceId);
      for (const tag of tags) {
        formData.append('EditedId', tag.ID);
      }
      try {
        const response = await fetch(endpoint, {
          method: 'POST',
          body: formData,
          headers: { 'Accept': 'application/json' },
        });
        // Retry only transient server-side failures; surface client errors immediately.
        if (response.status >= 500 && attempt < attempts - 1) continue;
        return response;
      } catch (err) {
        lastErr = err;
        if (attempt < attempts - 1) continue;
        throw err;
      }
    }
    if (lastErr) throw lastErr;
  },

  // Toggle a batch of tags on a resource. Defaults to the current image, but accepts an
  // explicit targetResourceId so undo (Item 6) can invert a change on an image the user
  // has since navigated away from. Returns true on success, false on failure, so callers
  // (flow advance, undo) can gate on the result. fromUndo suppresses the undo-ring push so
  // an undo does not record its own inverse and become a toggle loop. targetName is the name
  // undo recorded, so a failure can name an image `items` no longer lists.
  async _batchToggleTags(tags, action, { targetResourceId = null, targetName = null, fromUndo = false } = {}) {
    const resourceId = targetResourceId ?? this.getCurrentItem()?.id;
    if (!resourceId) return false;

    const endpoint = action === 'add' ? '/v1/resources/addTags' : '/v1/resources/removeTags';

    // Any details GET in flight across this write describes the pre-write tags, so neither
    // the panel nor the background prefetch may commit it on top of the change.
    const writeGeneration = this._beginTagWrite(resourceId, tags, action);
    const session = this._session;
    const seq = ++this._writeSeq;
    // Named now: by the time a failure lands, close() may have given `items` back to a page
    // gallery that does not list this image.
    const imageName = this.items.find(i => i.id === resourceId)?.name || targetName;

    // Only mutate the live resourceDetails optimistically when it actually describes the
    // target resource. A non-current target (cross-image undo), a write that lands after the
    // user navigated, OR the cache-miss load window where resourceDetails still holds the
    // PREVIOUS image all yield null here — we then operate server + cache only, so the
    // on-screen resource's cache entry is never poisoned with another image's data (BH: H5).
    const details = this._currentDetails(resourceId);

    // Optimistic UI update on the captured object (current target only)
    if (details) {
      if (!details.Tags) details.Tags = [];
      for (const tag of tags) {
        if (action === 'add') {
          if (!details.Tags.some(t => t.ID === tag.ID)) {
            details.Tags.push(tag);
          }
        } else {
          const idx = details.Tags.findIndex(t => t.ID === tag.ID);
          if (idx !== -1) details.Tags.splice(idx, 1);
        }
      }
    }

    try {
      // addTags/removeTags are idempotent set operations, so a transient failure is safe to
      // retry. Under a high-volume "tag 5000" workload the server can briefly return 5xx
      // (e.g. SQLite write contention / busy) or drop a connection; retrying with a short
      // backoff keeps a tag/undo from silently no-op'ing instead of bailing on the first blip.
      const response = await this._postTagsWithRetry(endpoint, resourceId, tags);

      if (!response.ok) {
        throw new Error(`Failed to ${action} tags: ${response.status}`);
      }

      // A non-current target (cross-image undo, or a write during a cache-miss load window)
      // leaves no trustworthy snapshot, so _settleDetailsCache drops the entry instead and a
      // later view of that resource refetches the authoritative tag set.
      this._settleDetailsCache(resourceId, writeGeneration, details ? { ...details } : null);
      this._refreshOnClose(session);
      this._clearWriteError('tags', resourceId, session, seq, tags.map(t => t.ID));

      // Record an undo-ring entry for every non-undo batch write (Item 6).
      if (!fromUndo) {
        this._pushUndo({
          resourceId,
          tags,
          action,
          name: this.items.find(i => i.id === resourceId)?.name || details?.Name || 'image',
        });
      }

      const names = tags.map(t => t.Name).join(', ');
      this.announce(`${action === 'add' ? 'Added' : 'Removed'} tags: ${names}`);

      // Record each as recent tag
      if (action === 'add') {
        for (const tag of tags) {
          this.recordRecentTag(tag);
        }
      }
      return true;
    } catch (err) {
      console.error(`Failed to ${action} tags:`, err);
      // Roll back the optimistic update on the captured object (the one we mutated),
      // and drop the now-uncertain cache entry for this specific resource.
      if (details) {
        for (const tag of tags) {
          if (action === 'add') {
            const idx = details.Tags ? details.Tags.findIndex(t => t.ID === tag.ID) : -1;
            if (idx !== -1) details.Tags.splice(idx, 1);
          } else {
            if (!details.Tags) details.Tags = [];
            if (!details.Tags.some(t => t.ID === tag.ID)) details.Tags.push(tag);
          }
        }
      }
      this.detailsCache.delete(resourceId);
      // Shown on the image the user is looking at when it fails, which for an undo can be a
      // different one than the write targeted, so the message names that image. So does one
      // that lands after close(), which only the announcement below carries.
      const currentId = this.getCurrentItem()?.id;
      const where = session === this._session && currentId === resourceId ? ''
        : ` ${action === 'add' ? 'to' : 'from'} ${imageName || 'another image'}`;
      // Restated from the tags still unsaved when a later write saves some of them.
      const describe = ids => {
        const unsaved = tags.filter(t => ids.includes(t.ID));
        return `Could not ${action} ${unsaved.length === 1 ? 'tag' : 'tags'} ${unsaved.map(t => t.Name).join(', ')}${where}. Try again.`;
      };
      const tagIds = tags.map(t => t.ID);
      const message = describe(tagIds);
      this._setWriteError('tags', currentId, message, session, seq, resourceId, tagIds, describe);
      // The same words a sighted user reads, not a vaguer summary.
      if (!this._isSuperseded('tags', resourceId, seq, tagIds)) this.announce(message);
      return false;
    } finally {
      this._endDetailsWrite(resourceId);
    }
  },

  // ==================== Batch Pipeline: Carry-forward / Flow / Undo ====================

  // Capture the current resourceDetails' tags so the NEXT image can repeat them. Called at
  // the top of onResourceChange (before the refetch) while resourceDetails still holds the
  // just-left image. Only overwrites when the left image actually had tags, so repeat keeps
  // working across an interleaved untagged image.
  // Reads the RAW resourceDetails on purpose — currentIndex has already advanced, so
  // displayDetails() would be null here and there would be nothing to carry forward.
  _snapshotCarryForward() {
    if (this.resourceDetails?.Tags?.length) {
      this._carryForwardTags = this.resourceDetails.Tags.map(t => ({ ID: t.ID, Name: t.Name }));
      this._carryForwardName = this.resourceDetails.Name || this.getCurrentItem()?.name || '';
    }
  },

  async repeatPreviousTags() {
    if (!this._carryForwardTags.length) {
      this.announce('No previous tags to repeat');
      return;
    }
    // Diff against the CURRENT image's authoritative tags. Wait for the navigation's own
    // details fetch to land rather than firing a competing one (which the shared detailsAborter
    // would let onQuickTagResourceChange abort, leaving isTagOnResource reading the previous
    // image — finding #1, decision path). Skip rather than repeat against stale tags.
    if (!(await this._ensureCurrentDetailsForDecision())) {
      this.announce('Image still loading — tags not repeated');
      return;
    }
    const missing = this._carryForwardTags.filter(t => !this.isTagOnResource(t.ID));
    if (!missing.length) {
      this.announce('All previous tags already applied');
      return;
    }
    const ok = await this._batchToggleTags(missing, 'add');
    // Only override _batchToggleTags' own announce with this count+source message on success;
    // under the 50ms latest-wins live region it is the one a screen reader hears. On failure
    // its failure message must remain the final one rather than being masked by a
    // false "Repeated…" success.
    if (ok) {
      this.announce(`Repeated ${missing.length} tag(s) from ${this._carryForwardName}`);
    }
  },

  toggleFlowMode() {
    this.flowModeEnabled = !this.flowModeEnabled;
    this._saveQuickTagsToStorage({ flowMode: true });
    this.announce(`Flow mode ${this.flowModeEnabled ? 'on' : 'off'}`);
  },

  // Advance to the next image after a flow-mode add. Threads a one-shot prefix into
  // announcePosition so the applied tag(s) and the new position are announced together
  // (the shared single-slot live region would otherwise clobber a separate message).
  async _advanceFlow(addedTags) {
    const names = addedTags.map(t => t.Name).join(', ');
    if (this.currentIndex < this.items.length - 1 || this.hasNextPage) {
      this._pendingFlowPrefix = `Added ${names}. `;
      await this.next();
      // next() consumes the prefix through announcePosition. If it could not advance after
      // all (the next page came back empty), nothing consumed it, and leaving it set would
      // attach this acknowledgement to whatever navigation happens next instead.
      if (this._pendingFlowPrefix) {
        this._pendingFlowPrefix = '';
        this.announce(`Added ${names}. End of list`);
      }
    } else {
      this.announce(`Added ${names}. End of list`);
    }
  },

  _pushUndo(entry) {
    this._undoRing.push({
      resourceId: entry.resourceId,
      tags: entry.tags.map(t => ({ ID: t.ID, Name: t.Name })),
      action: entry.action,
      name: entry.name,
    });
    if (this._undoRing.length > this._undoRingMax) {
      this._undoRing.splice(0, this._undoRing.length - this._undoRingMax);
    }
  },

  async undoLastTagAction() {
    const entry = this._undoRing.pop();
    if (!entry) {
      this.announce('Nothing to undo');
      return;
    }
    const inverse = entry.action === 'add' ? 'remove' : 'add';
    const session = this._session;
    const ok = await this._batchToggleTags(entry.tags, inverse, {
      targetResourceId: entry.resourceId,
      targetName: entry.name,
      fromUndo: true,
    });
    if (ok) {
      const verb = inverse === 'remove' ? 'Removed' : 'Added';
      const prep = entry.action === 'add' ? 'from' : 'to';
      this.announce(`${verb} ${entry.tags.map(t => t.Name).join(', ')} ${prep} ${entry.name}`);
    } else {
      // Restore the entry so a transient failure can be retried.
      this._undoRing.push(entry);
      // Nothing is shown once close() has ended the session, and _batchToggleTags then
      // announced the failure naming its image; a bare "Undo failed" would replace that, and
      // writeError() would read the next session's message.
      const shown = this.writeError('tags');
      if (shown && session === this._session) this.announce(`Undo failed. ${shown}`);
    }
  },

  // ==================== Resource Change Hook ====================

  onQuickTagResourceChange() {
    if (!this.quickTagPanelOpen) return;
    // An open collection was closed when the navigation began (onResourceChange). One open
    // now was opened on this image while its details loaded, and stays.
    // Deliberately NOT forced: onResourceChange has just awaited its own forced fetch, so the
    // cache entry this paints from is the one that fetch just revalidated. Forcing here would
    // fire a second request that the shared detailsAborter would let abort the first.
    this.fetchResourceDetails();
    // Clear immediately so the row never shows the previous image's chips while
    // the new ones load, then refetch for the resource we navigated to (Tier 3).
    // Forced: suggestions are derived from the tag sets of similar resources, so a cached row
    // can suggest a tag the resource already has, or miss one it should.
    this.suggestedTags = [];
    this.fetchSuggestedTags(undefined, true);
  },

  async focusTagEditor() {
    if (!this.quickTagPanelOpen) {
      this.openQuickTagPanel();
    }
    // Wait for resource details to load (input is inside x-if="resourceDetails")
    await this.fetchResourceDetails();
    // Try immediately (e.g. details came from cache), otherwise poll for Alpine to render
    const findAndFocus = () => {
      const panel = document.querySelector('[data-quick-tag-panel]');
      return panel?.querySelector('[data-tag-editor-input]');
    };
    const input = findAndFocus();
    if (input) {
      input.focus();
      return;
    }
    const poll = (attempts) => {
      const el = findAndFocus();
      if (el) {
        el.focus();
      } else if (attempts > 0) {
        requestAnimationFrame(() => poll(attempts - 1));
      }
    };
    requestAnimationFrame(() => poll(10));
  },

  // ==================== Suggested Tags (Tier 3) ====================

  // Fetch context-aware suggestions for a resource. Mirrors fetchResourceDetails:
  // per-resource cache for an instant paint, a monotonic token so a late response
  // for a previous resource can't paint, and a current-id guard before committing.
  // Suggestions are advisory, so any failure degrades to an empty row rather than
  // surfacing an error.
  async fetchSuggestedTags(id, forceRefresh = false) {
    const resourceId = id ?? this.getCurrentItem()?.id;
    if (!resourceId) return;
    if (this._detailsWrites.has(resourceId)) {
      this._queueSuggestedRefresh(resourceId);
      return;
    }
    const generation = this._detailsGeneration(resourceId);

    const cached = this._suggestedCache.get(resourceId);
    if (cached) {
      if (this.getCurrentItem()?.id === resourceId) this.suggestedTags = cached;
      if (!forceRefresh) return;
    }

    const reqId = ++this._suggestedReq;
    this.suggestedTagsLoading = true;

    try {
      const { ready } = abortableFetch(`/v1/resource/suggestedTags?id=${resourceId}`);
      const response = await ready;
      if (!response.ok) throw new Error(`Failed to fetch suggested tags: ${response.status}`);

      const data = await response.json();
      const list = Array.isArray(data?.suggestions) ? data.suggestions : [];

      // A newer request has superseded this one — drop the stale result.
      if (reqId !== this._suggestedReq || !this._mayCommitDetails(resourceId, generation)) return;

      this._suggestedCache.set(resourceId, list);
      if (this.getCurrentItem()?.id === resourceId) {
        this.suggestedTags = list;
      }
    } catch (err) {
      if (err.name !== 'AbortError' && reqId === this._suggestedReq &&
          this._mayCommitDetails(resourceId, generation) && this.getCurrentItem()?.id === resourceId) {
        this.suggestedTags = [];
      }
    } finally {
      if (reqId === this._suggestedReq) this.suggestedTagsLoading = false;
    }
  },

  // The batch pipeline owns pruning, cache invalidation, refresh, and undo.
  // Do not mutate the current row after awaiting: navigation may have changed it.
  async applySuggestedTag(tag) {
    if (!tag) return;
    await this._batchToggleTags([{ ID: tag.ID, Name: tag.Name }], 'add');
  },

  // Shift+1..Shift+8 apply suggestion N. Keyed on event.code (Digit/Numpad) since
  // a shifted digit reports a punctuation event.key. Bare digits 1-9 are reserved
  // for the numpad slots, so the suggested row uses the Shift layer.
  handleSuggestedTagKeydown(event) {
    if (!this.quickTagPanelOpen || event.repeat) return;
    if (!event.shiftKey || event.altKey || event.ctrlKey || event.metaKey) return;
    const m = /^(?:Digit|Numpad)([1-8])$/.exec(event.code || '');
    if (!m) return;
    const tag = this.suggestedTags[parseInt(m[1], 10) - 1];
    if (!tag) return;
    event.preventDefault();
    this.applySuggestedTag(tag);
  },

  // ==================== Numpad Layout ====================

  // Numpad visual order: top row = 7,8,9 → mid = 4,5,6 → bottom = 1,2,3
  _numpadOrder: [6, 7, 8, 3, 4, 5, 0, 1, 2],

  numpadIndex(visualIndex) {
    return this._numpadOrder[visualIndex];
  },

  quickTagKeyLabel(index) {
    // index 0-8 → '1'-'9'
    return String(index + 1);
  },

  _mediaMaxWidthClass() {
    const bothOpen = this.editPanelOpen && this.quickTagPanelOpen;
    const editOnly = this.editPanelOpen && !this.quickTagPanelOpen;
    const tagsOnly = !this.editPanelOpen && this.quickTagPanelOpen;
    if (bothOpen) return 'lg:max-w-[calc(100vw-690px)] max-w-[90vw]';
    if (editOnly || tagsOnly) return 'lg:max-w-[calc(100vw-450px)] max-w-[90vw]';
    return 'max-w-[90vw]';
  },

  // ==================== Tag Collections ====================
  // A slot holding several tags is a collection. One click or one press of its digit opens it
  // inline under its row; the tab bar and the other slots stay where they are. While it is
  // open, the same digit or Enter adds all of its tags and closes it, A to L toggle its tags
  // one at a time and leave it open, and Escape, 0 or a second click close it.

  isExpanded() {
    return this.expandedSlotIndex !== null;
  },

  // Every tag of the open collection. Only the first nine get a letter key.
  expandedTags() {
    if (this.expandedSlotIndex === null) return [];
    const slot = this.getActiveTabSlots()[this.expandedSlotIndex];
    if (!slot) return [];
    return Array.isArray(slot) ? slot : [slot];
  },

  // The open collection's shared leading words and each tag's own remainder (see
  // splitSharedPrefix; the prefix is '' when the names share no whole words), and each
  // remainder split against its siblings for the drawer buttons (see splitAgainstSiblings).
  expandedNameParts() {
    const { prefix, rests } = splitSharedPrefix(this.expandedTags().map(t => t.name ?? t.Name ?? ''));
    return { prefix, rests, parts: splitAgainstSiblings(rests) };
  },

  // What a slot tile prints: a collection whose names share leading words shows just those,
  // since its badge already counts the tags; anything else lists every name.
  slotTitle(tags) {
    const names = tags.map(t => t.name ?? t.Name ?? '');
    return splitSharedPrefix(names).prefix || names.join(', ');
  },

  collectionKeyLabel(index) {
    return COLLECTION_KEYS[index]?.toUpperCase() ?? '';
  },

  // The row (0 top, 2 bottom) and column the open collection sits at in the numpad grid, so
  // the drawer renders under that row with its caret under that column.
  expandedRow() {
    if (this.expandedSlotIndex === null) return -1;
    return Math.floor(this._numpadOrder.indexOf(this.expandedSlotIndex) / 3);
  },

  expandedColumn() {
    if (this.expandedSlotIndex === null) return -1;
    return this._numpadOrder.indexOf(this.expandedSlotIndex) % 3;
  },

  // 'add' when any tag of the open collection is missing from the image, else 'remove': the
  // same decision a slot press makes (toggleTabTag), so the button says what it will do.
  expandedAllAction() {
    const tags = this.expandedTags();
    if (!tags.length || !this.displayDetails()) return 'add';
    return tags.every(t => this.isTagOnResource(t.id ?? t.ID)) ? 'remove' : 'add';
  },

  isCollectionSlot(index) {
    return this._slotTagCount(index) > 1;
  },

  openCollection(index) {
    if (this.expandedSlotIndex === index) return;
    if (this.expandedSlotIndex !== null) this.collapseExpanded({ announce: false });
    this.editingSlotIndex = null;
    this.expandedSlotIndex = index;
    // x-if renders the drawer after this returns; scroll once it has a size.
    if (typeof requestAnimationFrame === 'function' && typeof document !== 'undefined') {
      requestAnimationFrame(() => {
        if (this.expandedSlotIndex !== index) return;
        const panel = document.querySelector('[data-quick-tag-panel]');
        revealInPanel(panel, document.getElementById(COLLECTION_DRAWER_ID),
          panel?.querySelector(`[data-quick-slot-tile="${index}"]`));
      });
    }
    const label = this.quickTagKeyLabel(index);
    this.announce(`Opened slot ${label}: ${this.expandedTags().length} tags. ` +
      `Press ${label} again or Enter to apply all, A to L for single tags, Escape to close.`);
  },

  // Closes the open collection. When focus was inside the drawer, which x-if is about to
  // remove, it goes back to the collection's slot instead of falling to <body>.
  collapseExpanded({ announce = true, restoreFocus = true } = {}) {
    if (this.expandedSlotIndex === null) return;
    const index = this.expandedSlotIndex;
    const drawer = restoreFocus && typeof document !== 'undefined'
      ? document.getElementById?.(COLLECTION_DRAWER_ID) : null;
    const hadFocus = restoreFocus && !!drawer?.contains(document.activeElement);
    this.expandedSlotIndex = null;
    if (this._expandedClickOutsideHandler) {
      document.removeEventListener?.('click', this._expandedClickOutsideHandler, true);
      this._expandedClickOutsideHandler = null;
    }
    if (hadFocus) {
      requestAnimationFrame(() => requestAnimationFrame(() => {
        const now = focusedElement();
        if (now && now !== document.body && document.contains(now)) return;
        const panel = document.querySelector('[data-quick-tag-panel]');
        const slot = panel?.querySelector(`[data-quick-slot="${index}"]`);
        if (focusOn(slot)) revealInPanel(panel, slot);
      }));
    }
    if (announce) this.announce(`Closed slot ${this.quickTagKeyLabel(index)}`);
  },

  // ==================== Slot Editor ====================
  // A QUICK slot's tags are edited in a drawer under the slot's row, full panel width, like an
  // open collection. Both use that spot, so opening one closes the other.

  startEditingSlot(index) {
    if (!this.isQuickTab()) return;
    if (this.expandedSlotIndex !== null) this.collapseExpanded({ announce: false, restoreFocus: false });
    this.editingSlotIndex = index;
  },

  focusSlotEditor(input) {
    if (!input.isConnected || !focusOn(input)) return;
    revealInPanel(input.closest('[data-quick-tag-panel]'), input.closest('[data-slot-editor]'));
  },

  // From the keyboard (Escape, Done), focus goes back to the control that opened the editor
  // instead of falling to <body> as the drawer is removed: a filled slot's Add button (its main
  // button would change the image's tags on the next Enter), or an empty slot's tile.
  stopEditingSlot({ restoreFocus = false } = {}) {
    if (this.editingSlotIndex === null) return;
    const index = this.editingSlotIndex;
    this.editingSlotIndex = null;
    if (!restoreFocus) return;
    requestAnimationFrame(() => requestAnimationFrame(() => {
      // Not when a Tab pressed in between has already put focus on a control. Focus parked on a
      // container (a click on the drawer's text leaves it on the dialog) still comes back.
      const now = focusedElement();
      if (now && document.contains(now) && now.matches(FOCUSABLE_IN_CONTAINER)) return;
      const panel = document.querySelector('[data-quick-tag-panel]');
      const opener = panel?.querySelector(`[data-quick-slot-add="${index}"]`)
        ?? panel?.querySelector(`[data-quick-slot-empty="${index}"]`);
      if (focusOn(opener)) revealInPanel(panel, opener);
    }));
  },

  // Escape while the slot editor is open, when focus is in it or parked on no control (a click
  // on its text leaves focus on the viewer dialog). A field elsewhere keeps its own Escape: the
  // tag search's "Add tag?" prompt, the Info panel's name.
  handleSlotEditorEscape(event, editor) {
    // Escape while an IME is composing dismisses its candidates, and is the IME's to handle.
    if (event.isComposing) return false;
    const focused = focusedElement();
    const parked = !focused || focused === document.body || !focused.matches(FOCUSABLE_IN_CONTAINER);
    if (!parked && !editor.contains(focused)) return false;
    event.preventDefault();
    event.stopPropagation();
    this.stopEditingSlot({ restoreFocus: true });
    return true;
  },

  editingRow() {
    if (this.editingSlotIndex === null || !this.isQuickTab()) return -1;
    return Math.floor(this._numpadOrder.indexOf(this.editingSlotIndex) / 3);
  },

  editingColumn() {
    if (this.editingSlotIndex === null) return -1;
    return this._numpadOrder.indexOf(this.editingSlotIndex) % 3;
  },

  toggleCollection(index) {
    if (this.expandedSlotIndex === index) this.collapseExpanded();
    else this.openCollection(index);
  },

  // Applies the open collection as a whole (adds the missing tags, or removes them all when
  // every one is on) and closes it.
  applyExpandedCollection() {
    const index = this.expandedSlotIndex;
    if (index === null) return;
    const intent = this.expandedAllAction();
    this.collapseExpanded({ announce: false });
    return this.toggleTabTag(index, { intent });
  },

  _slotTagCount(index) {
    const slots = this.getActiveTabSlots();
    const slot = slots[index];
    if (!slot) return 0;
    return Array.isArray(slot) ? slot.length : 1;
  },

  async toggleExpandedTag(index) {
    const tags = this.expandedTags();
    if (index < 0 || index >= tags.length) return;
    const tag = tags[index];
    const tagObj = { ID: tag.id ?? tag.ID, Name: tag.name ?? tag.Name };
    // What the button said when pressed. Before the image's tags load it says Add, and the
    // press must not turn into a remove once they show the tag is already on.
    const intended = this.displayDetails() && this.isTagOnResource(tagObj.ID) ? 'remove' : 'add';
    // Decide add-vs-remove against the current image's authoritative tags, not a stale
    // load-window snapshot of the previous image (finding #1, decision path).
    if (this.resourceDetails?.ID !== this.getCurrentItem()?.id) {
      const pending = this._pendingQuickSlots;
      const ready = await this._ensureCurrentDetailsForDecision();
      if (pending !== this._pendingQuickSlots) return;
      if (!ready) {
        this.announce('Image still loading — tag not changed');
        return;
      }
    }
    const isOn = this.isTagOnResource(tagObj.ID);
    if ((intended === 'add') === isOn) {
      this.announce(`${tagObj.Name} is already ${isOn ? 'on' : 'off'} this image`);
      return;
    }
    await this._batchToggleTags([tagObj], isOn ? 'remove' : 'add');
  },

  // ==================== Keyboard / Mouse Dispatch ====================

  handleSlotKeydown(idx, event) {
    // Never act on held keys.
    if (event?.repeat) return;
    if (this.expandedSlotIndex === idx) {
      this.applyExpandedCollection();
      return;
    }
    // Another slot's digit closes the open collection and acts on its own slot.
    if (this.expandedSlotIndex !== null) this.collapseExpanded({ announce: false });
    if (this.isCollectionSlot(idx)) {
      this.openCollection(idx);
      // Enter applies the open collection only while focus is on no other control: a focused
      // button or link takes Enter itself (another slot, Clear, the drawer just replaced,
      // which stays in the DOM when the new slot shares its row, or the panel's Close). So
      // focus on one moves to the slot just opened.
      const focused = typeof document !== 'undefined' ? document.activeElement : null;
      if (focused?.closest?.('button, a[href], [role="button"]')) {
        focusOn(document.querySelector(`[data-quick-tag-panel] [data-quick-slot="${idx}"]`));
      }
    } else {
      this.toggleTabTag(idx);
    }
  },

  handleSlotClick(idx) {
    if (this.isCollectionSlot(idx)) {
      this.toggleCollection(idx);
      return;
    }
    if (this.expandedSlotIndex !== null) this.collapseExpanded({ announce: false });
    this.toggleTabTag(idx);
  },

  // A to L pick the open collection's tags one at a time. Returns true when the key was used,
  // so the caller can keep it from also reaching that letter's other binding (H opens the
  // version history otherwise).
  handleCollectionLetterKeydown(event) {
    if (this.expandedSlotIndex === null || !event || event.repeat) return false;
    if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return false;
    const index = COLLECTION_KEYS.indexOf((event.key || '').toLowerCase());
    if (index === -1) return false;
    event.preventDefault();
    if (index < this.expandedTags().length) this.toggleExpandedTag(index);
    return true;
  },

  _setupExpandedClickOutside() {
    // Called via x-effect when isExpanded() changes
    if (this._expandedClickOutsideHandler) {
      document.removeEventListener('click', this._expandedClickOutsideHandler, true);
      this._expandedClickOutsideHandler = null;
    }
    if (this.isExpanded()) {
      this._expandedClickOutsideHandler = (e) => {
        const panel = document.querySelector('[data-quick-tag-panel]');
        if (panel && !panel.contains(e.target)) {
          this.collapseExpanded();
        }
      };
      // Use capture + nextTick to avoid triggering on the same click that caused expansion
      setTimeout(() => {
        if (this._expandedClickOutsideHandler) {
          document.addEventListener('click', this._expandedClickOutsideHandler, true);
        }
      }, 0);
    }
  },
};
