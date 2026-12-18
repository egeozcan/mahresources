// src/components/blockEditor.js
import { stripTemplateComments } from './templateCommentRanges.js';
import * as userSettings from '../userSettings.js';
import { supportsFieldSizing, fitField, caretOnEdgeLine, enterField, isComposing } from './blockFields.js';
import { platformMod, platformModName, keyLabel, menuShortcut, barHint, barHintLead, touchHint, headingHint, todoHint } from './blockShortcuts.js';
import { pickerItems, buildPickerGroups, flattenPickerGroups, pickerStatusText } from './blocks/blockPicker.js';
import { copyText } from './copyText.js';
import { askToConfirm } from './confirmDialog.js';
import {
  DRAFT_TYPES, getStorage, draftKey, writeDraft, removeDraft, sweepDrafts, readNoteDrafts, sameContent, draftText,
} from './blockDrafts.js';
const MIN_CHAR = 'a'.charCodeAt(0); // 97
const MAX_CHAR = 'z'.charCodeAt(0); // 122

const SAVE_DEBOUNCE_MS = 500;
// A local draft is written once this long after the first unwritten edit (not on
// every key); hiding the page and pagehide write it at once.
const DRAFT_WRITE_MS = 500;

// A save that fails with a network error, a 408, 429 or 5xx is retried after
// these waits before the block turns to `error`; meanwhile it stays `saving`.
const RETRY_DELAYS_MS = [2000, 10000];
// The longest Retry-After the save queue waits out on its own.
const RETRY_AFTER_MAX_MS = 60000;

// An upper bound of JSON.stringify(value).length in UTF-16 units, without allocating:
// strings and keys count 6 units a character (the \uXXXX escape), the rest a fixed cost.
function jsonSizeCeiling(value, depth = 0) {
  if (typeof value === 'string') return value.length * 6 + 2;
  if (value === null || typeof value !== 'object') return 32;
  if (depth > 32) return Infinity;
  let total = 2;
  if (Array.isArray(value)) {
    for (const item of value) total += jsonSizeCeiling(item, depth + 1) + 1;
  } else {
    for (const key of Object.keys(value)) total += key.length * 6 + 4 + jsonSizeCeiling(value[key], depth + 1);
  }
  return total;
}
// The gutter dot and the bar's "Saving..." show only once a save has taken this
// long, and the gutter check clears after SAVED_MARK_MS, so continuous typing
// with fast saves shows nothing until the burst settles.
const STATUS_DELAY_MS = 400;
const SAVED_MARK_MS = 2000;
// "All changes saved" is announced once every save has settled and this long
// has passed with no new edit: once per burst, never per autosave.
const SETTLE_ANNOUNCE_MS = 2000;
// A save in flight longer than this arms the beforeunload prompt. Two seconds is
// where a save is slower than the editor's own debounce plus a normal round trip
// on the deployed host (saves there settle in well under 500ms): arming earlier
// would prompt on ordinary edits, arming later would let a stalled save leave
// unprompted.
const SLOW_SAVE_MS = 2000;
// The browser's keepalive quota is 64 KiB of body in flight, shared by every
// keepalive request on the page. 60 KiB leaves 4 KiB for headers and any other
// keepalive request. Pending edits adding up to more than this cannot all be
// trusted to the unload flush, and are covered by the beforeunload prompt.
const KEEPALIVE_BUDGET_BYTES = 60 * 1024;

// A table, calendar or plugin card's own form fields (docs/plans/2026-12-17-note-editing-ux.md,
// section 4, "Scope of the guarantee"): a field that holds data the block would save and that
// no save has sent yet marks the block `unsubmitted`. In a plugin block's markup every input,
// textarea, select or contenteditable counts (plugin markup is not ours to classify); in a
// table or calendar only one inside a <form> or with a name does. An element marked
// data-no-unsaved (a filter, a view switch) is never counted.
const PLUGIN_FIELD = 'input, textarea, select, [contenteditable]:not([contenteditable="false"])';
const NATIVE_FIELD = 'input, textarea, select';
const isFormBlock = (type) => type === 'table' || type === 'calendar' || (typeof type === 'string' && type.startsWith('plugin:'));

// What a new note app block holds: a page that passes the lint (no controls, so
// nothing to label) and says what to do next.
const APP_STARTER_CONTENT = {
  title: 'My app',
  lang: 'en',
  html: '<h2>My app</h2>\n<p>Edit this code in the app code editor on this page, then review and publish it. It can read and write nothing until you add grants and approve them.</p>',
};

// Block types that show their view in edit mode until the user works on them
// (docs/plans/2026-12-17-note-editing-ux.md, section 1). Plugin block types
// (`plugin:...`) are widgets too. Text, heading, to-do and divider blocks are
// content, not widgets.
const WIDGET_TYPES = new Set(['table', 'calendar', 'gallery', 'references', 'spreadsheet', 'app']);

// A click inside one of these in a widget's view does what it does in view mode
// and never activates the widget. Widget views mark their own non-native
// controls with data-no-activate.
// What in a waiting text rendering could take focus: out of the Tab order while it waits.
const WAITING_FOCUSABLE = 'a[href], button, input, select, textarea, summary, iframe, audio[controls], video[controls], [contenteditable]:not([contenteditable="false"]), [tabindex]';
// What keeps its own double-click in a block's reading view (editors, controls, links, widgets).
const DBLCLICK_IGNORE = 'a, button, input, select, textarea, label, summary, iframe, [contenteditable], [role="button"], [tabindex], [data-shortcode-interactive], meta-shortcode[data-editable="true"]';
const NO_ACTIVATE = 'a, button, input, select, textarea, summary, label, [role="button"], [contenteditable], [data-no-activate]';

// What a widget's edit UI can hand focus to first.
const FOCUSABLE = 'input:not([type="hidden"]):not([disabled]), textarea:not([disabled]), select:not([disabled]), button:not([disabled]), a[href], [tabindex="0"]';

const raf = (fn) => (typeof requestAnimationFrame === 'function' ? requestAnimationFrame(fn) : setTimeout(fn, 0));

// A string as it reads back from an HTML attribute: the parser turns CR LF
// and lone CR into LF, and NUL into U+FFFD. renderedSource comes from one.
const asParsed = (str) => str.replace(/\r\n?/g, '\n').replace(/\0/g, '\uFFFD');

export function blockEditor(noteId, initialBlocks = []) {
  // Leave-edit hooks by block id (a spreadsheet block's save, ADR 0013). Kept
  // out of the reactive state: Alpine would wrap the functions in proxies.
  const leaveEditHooks = new Map();
  // What each block's component offers the editor (a heading's setLevel), by
  // block id as a string. The component stays the owner of its own state.
  const blockApis = new Map();
  // The compact editor of each text block (a markdownEditor component), the
  // rendering each shows meanwhile, and the editor's wrapper, by block id. Kept
  // out of the reactive state like the maps above.
  const textEditors = new Map();
  const textRenderings = new Map();
  const textWrappers = new Map();
  // The open insert picker's non-reactive parts: where the block goes, the element
  // that opened it, where focus was, how to place it and its timers. Elements stay
  // out of the reactive state like the maps above.
  let picker = null;
  // Scheduled save retries by key ('c:<id>' content, 's:<id>' state): calling
  // the stored function ends the wait early ('superseded' by a newer edit, or
  // 'now' when Done retries at once). Timers for the status marks, kept out of
  // the reactive state like the maps above.
  const retryWaits = new Map();
  const markTimers = new Map();
  const slowTimers = new Map();
  let barTimer = null;
  let settleTimer = null;
  let draftTimer = null;
  // What a failed structural operation (add, move, delete, load) does when the banner's
  // Try again is pressed. A function, so it stays out of the reactive state.
  let structuralRetry = null;
  // The elements, by block id, whose typed value no save has sent (a table, calendar or
  // plugin block's own form fields), and the retry and discard an app block offers.
  const unsubmittedFields = new Map();
  const appHandlers = new Map();
  let pruneTimer = null;
  return {
    noteId,
    blocks: initialBlocks,
    // The server renders the note's Description as the sheet's lead only while the
    // note has no text block. Once one exists here (added in edit mode), the server
    // has seeded it with that Description, so the lead would show it twice; it stays
    // hidden for the rest of the page's life, since a later Description is no longer
    // what the server rendered.
    leadRetired: (initialBlocks || []).some((b) => b.type === 'text'),
    editMode: false,
    // The block that holds focus (a card's id as it reads in the DOM), or the
    // one a touch pointer last pressed. It drives the active block's
    // highlight; null when focus is outside every block.
    focusBlockId: null,
    // The block whose action menu is open. While it is open the block stays
    // active, so its handle stays drawn behind the popup.
    popupBlockId: null,
    // The block under a mouse pointer. Only drawn into the handle's visibility:
    // the card's own hover highlight is CSS.
    hoverBlockId: null,
    // The one block whose handle is the note's tab stop (roving tabindex): the
    // block that last held focus or was last pressed. Null until one has, when
    // the first block's handle is the stop.
    handleOwnerId: null,
    // The block entry focus landed on this edit session (data-block-anchor).
    anchorBlockId: null,
    // Widget blocks whose edit UI is showing (ids as strings): see blockEditing.
    // The set is reactive, so a template binding that reads it re-runs on a change.
    editingBlocks: new Set(),
    // The block the user is working on: set when focus enters a block's content, a
    // block's content is clicked or a widget is activated, never by focusing a handle.
    // A widget leaves editingBlocks when another block becomes current. It is not
    // cleared by focus leaving the editor, so a modal a widget opened (the entity
    // picker) leaves its block current.
    currentBlockId: null,
    // Text blocks in edit mode (docs/plans/2026-12-17-note-editing-ux.md, section 1),
    // by block id as a string. wanted: the editor component exists (it is
    // created when its block is near the viewport, or something acts on it).
    // shown: the editor replaced the rendering. held: the editor is mounted and
    // parked but would be taller than the rendering by more than 4px, so the
    // rendering stays until the block is worked on.
    textWanted: {},
    textShown: {},
    textHeld: {},
    _viewHeights: {},
    _announceQueue: [],
    _announceTimer: null,
    // "Always show block handles", stored per account (userSettings
    // `blockHandlesAlways`). Off until the store says otherwise.
    handlesAlways: false,
    _handlesToggled: false,
    moreMenuOpen: false, // The below-sm "More" menu in the mode bar
    shortcutsOpen: false, // The mode bar's Shortcuts disclosure
    // The block toolbar is drawn in the mode bar instead of on its block while the
    // block's top edge is scrolled under the bar. toolbarIndex is the roving stop
    // of the text toolbar's buttons.
    toolbarDocked: false,
    toolbarIndex: 0,
    // The insert picker (docs/plans/2026-12-17-note-editing-ux.md, section 2): a
    // non-modal dialog holding a combobox over a grouped listbox. pickerActive is
    // the index of the active option in the flat list the arrow keys walk;
    // pickerOpenerKey names the control that opened it (its aria-expanded);
    // pickerBlockId is the block it was opened from, which stays active meanwhile.
    pickerOpen: false,
    pickerQuery: '',
    pickerActive: 0,
    pickerStatus: '',
    pickerOpenerKey: '',
    pickerBlockId: null,
    loading: false,
    // Blocks that came with the page count as the first load: a reload after a
    // move or insert must not swap the sheet for the spinner.
    _blocksLoadedOnce: (initialBlocks || []).length > 0,
    error: null,
    _pendingUpdates: {}, // Track pending updates for optimistic UI
    _prevContent: {}, // Snapshot of pre-edit content per block for rollback on save failure
    // Per-block save queue: { timer, timerContent, chain, latest }. One PUT in
    // flight per block, and a queued save sends only the newest text. The old
    // single debounce was shared by every block, so typing in one block
    // cancelled another's pending save, and nothing stopped two PUTs for the
    // same block from landing out of order.
    _saves: {},
    // Per-block revision: bumped on every local edit and every completed save.
    // loadBlocks() compares it to the value when its GET started, so a list
    // snapshotted before a save cannot put the old text back.
    _revisions: {},
    // Bumped when an add, delete or reorder completes. A loadBlocks() GET that
    // started before one is discarded and reissued, so it cannot resurrect a
    // deleted block.
    _structuralEpoch: 0,
    _listGeneration: 0,
    _latestLoad: null,
    // Saves and structural mutations still in flight; leaving edit mode waits
    // for all of them.
    _inFlight: new Set(),
    // Blocks whose most recent save failed; cleared by a later successful save.
    _failedSaves: new Set(),
    _discardFailed: new Set(),
    // The same for state PATCHes and for leave hooks (a spreadsheet's flush on
    // Done). A block's status is `error` exactly when it is in one of the three.
    _statePatchFailed: new Set(),
    _failedHooks: new Set(),
    // The HTTP status of each block's latest failure (0 when there was none): a 401 or 403 is
    // permanent, so the tab-visible and online retries leave it for the user's Retry.
    _failHttp: {},
    // Per-block save status for the mark in the gutter, the error line and the
    // mode bar: idle | pending | saving | saved | error. It lives here, never on
    // the block objects, which loadBlocks() replaces. saveError holds the last
    // failure's message; saveRetrying marks a save waiting out a transient
    // failure; saveDot and saveCheck are the gutter marks after their delays.
    saveStatus: {},
    saveError: {},
    saveRetrying: {},
    saveDot: {},
    saveCheck: {},
    failedCount: 0,
    barSaving: false,
    barNotice: '',
    // The block whose failure the barNotice names; the notice goes when it does.
    barNoticeId: null,
    // Blocks whose manual Retry is in flight: still failed until it lands, but
    // shown as saving so the click has a visible answer.
    retrying: {},
    lastSavedAt: null,
    _edited: false,
    _burstOpen: false,
    _wasBusy: false,
    _guardOn: false,
    // Saves in flight per block (content and state together), when the first of
    // them started, and keepalive bytes in flight.
    _sending: {},
    _savingSince: {},
    _keepaliveBytes: 0,
    // State PATCHes: the newest state per block (cleared only by the success of
    // a PATCH carrying it), a counter that says which request that is, the
    // serialising chain and how many are running.
    _statePatchPending: {},
    _stateSeq: {},
    _statePatchChains: {},
    _stateRunning: {},
    _leavingEditMode: false,
    // Typed text kept in localStorage while it is unsaved (blockDrafts.js). drafts holds
    // what the last visit left, by block id: { stale, content, text, savedAt }, offered on
    // the block. _draftBase is the stored content a block's unsaved run started from.
    drafts: {},
    _userId: 0,
    _draftsOff: false,
    _draftBase: {},
    _draftDirty: {},
    // Blocks whose own form fields hold a value no save has sent (set by the card's
    // capture listener), and the blocks Done has already warned about.
    unsubmitted: {},
    _doneWarned: {},
    // A widget's component copies its content when it mounts, so Discard remounts it:
    // bumping a block's nonce changes its x-for key.
    resetNonce: {},
    // The banner's message when its Try again does something (structuralRetry).
    _retryError: '',
    // Text blocks as the server renders them for display (markdown, mentions,
    // shortcodes against the note), by block id. Read from the page on init,
    // refetched from GET /v1/note/renderedTextBlocks after the list reloads and
    // on leaving edit mode. Rendered HTML depends on the viewer, so it is never
    // stored on the block.
    renderedText: {},
    _renderGeneration: 0,
    // The message a failed render put in `error`, so a later successful render
    // clears it and nothing else.
    _renderError: null,
    // The block text each entry of renderedText was rendered from, by block
    // id. A block whose saved text differs is showing a rendering of older
    // text: it is shown inert until its new rendering arrives.
    renderedSource: {},
    _blockTypesLoaded: false,
    // Keyboard moves run one at a time, each computed from the order the
    // previous one's reload produced. _moveRestore is the field a move started
    // in, so focus and caret come back to it after each reload.
    _moveChain: Promise.resolve(),
    _pendingMoves: 0,
    _moveRestore: null,

    async init() {
      // The component root, captured once.
      //
      // UI bug hunt 2026-07-29, finding 6: `this.$el` inside an Alpine component
      // method is the element whose directive is evaluating — not the component
      // root. focusPickerItem() is invoked from @keydown on an <li role="option">,
      // so `this.$el.querySelector('#add-block-listbox')` looked for the listbox
      // *inside one of its own options*, got null, and skipped the .focus() call
      // without erroring. Measured: activePickerIndex walked 0→1→2→1→7→0 and the
      // roving tabindex/aria-selected followed it perfectly, while
      // document.activeElement never left option 0 — so a keyboard user could
      // only ever insert the first block type. The $watch below worked because a
      // watcher registered in init() evaluates with $el === the root.
      //
      // Same trap as descriptionEditor.js and adminExport.js in docs/lessons.md.
      this._root = this.$el;
      this._userId = Number(this._root.dataset?.userId) || 0;
      // With accounts on, a draft keyed to user 0 would be shared by every account on this browser and
      // the cross-account sweep could not tell them apart: write and offer none.
      this._draftsOff = this._root.dataset?.authEnabled !== undefined && !this._userId;
      this._setupModeBar();
      this._setupActiveBlock();
      this._setupFieldSizing();
      this._setupBlockKeys();
      this._setupToolbarDock();
      this._setupTextObserver();
      this._setupUnsubmitted();
      // The app block reports its own saves, which go through its own requests.
      this._root.addEventListener('block-save-status', (event) => this._onAppSaveStatus(event.detail));
      // A block that saves on its own (the spreadsheet) hands over its Retry and Discard here,
      // and takes back the function that unregisters them.
      this._root.addEventListener('block-save-handlers', (event) => {
        const { id, handlers } = event.detail || {};
        if (id !== undefined && handlers) event.detail.unregister = this.registerSaveHandlers(id, handlers);
      });
      const onPage = this._root.querySelector('[data-rendered-text-blocks]');
      this.renderedText = this._readRenderedText(onPage);
      this.renderedSource = this._readRenderedSources(onPage);
      // A rendering the user has touched is theirs: a widget in it may hold a
      // draft or be saving one, by whatever means it saves (a click, a key, a
      // request still in flight). A background render never replaces it; see
      // _applyRenderedText. Leaving edit mode clears the mark (toggleEditMode).
      const touch = (event) => {
        const rendered = event.target.closest?.('[data-text-block-rendered]');
        if (rendered) rendered._touched = true;
      };
      for (const type of ['pointerdown', 'keydown', 'focusin', 'input', 'change', 'click']) {
        this._root.addEventListener(type, touch, true);
      }
      // Events inside an iframe never reach this document, and no browser
      // reliably says when focus enters or leaves one (Firefox fires no window
      // blur, frame to frame fires nothing). So a rendering that has ever held
      // a frame counts as touched, including one arriving later ([lazy]) or
      // one that has since removed itself. By the time records arrive a frame
      // and the nodes around it may be detached or emptied, so a record counts
      // if it added or removed a frame, and the rendering is found from its
      // target: some record of the change has a target still in place. The
      // latch is _heldFrame, which a paint resets for its new content.
      // _applyRenderedText also checks for a frame directly, for a render
      // landing before this observer runs.
      this._frameObserver = new MutationObserver((mutations) => this._latchFrames(mutations));
      this._frameObserver.observe(this._root, { childList: true, subtree: true });

      // Set up the JS bridge for plugin blocks BEFORE the awaits below.
      //
      // This used to sit after them, so window.mahBlock was undefined for the
      // two round-trips loadBlockTypes() and loadBlocks() take. A plugin block's
      // own script runs as soon as its markup is inserted, and the markup can be
      // on the page before either fetch resolves, so the bridge a plugin reaches
      // for first was reliably missing exactly when a plugin would use it.
      //
      // Nothing here touches the awaited state: every method closes over `self`
      // and reads this.blocks at call time.
      const self = this;
      window.mahBlock = {
        saveContent(blockId, content) {
          return self.updateBlockContent(blockId, content);
        },
        updateState(blockId, state) {
          return self.updateBlockState(blockId, state);
        },
        getBlock(blockId) {
          return self.blocks.find(b => b.id === blockId) || null;
        }
      };

      // Load block types from API if not already loaded
      if (!this._blockTypesLoaded) {
        await this.loadBlockTypes();
      }
      if (this.blocks.length === 0 && this.noteId) {
        await this.loadBlocks();
      }

      this._setupPicker();
      this._loadDrafts();

      // Flush pending debounced edits before the page is hidden/unloaded so a
      // fast navigation does not drop the last few seconds of typing. pagehide +
      // visibilitychange(hidden) cover tab close, back/forward, and bfcache.
      // The local draft is written before the keepalive flush, so a tab killed right
      // after still leaves it.
      this._flushPendingUpdates = () => { this._flushDrafts(); this.flushPendingUpdates(); };
      window.addEventListener('pagehide', this._flushPendingUpdates);
      // A failed save is retried once when the network comes back and once when
      // the page becomes visible again; either also changes what the unload
      // prompt must guard (offline, pending edits).
      this._onOnline = () => { this.retryFailedSaves({ auto: true }); this._syncGuard(); };
      this._onOffline = () => this._syncGuard();
      this._onVisible = () => {
        if (document.visibilityState === 'hidden') this.onPageHidden();
        else this.retryFailedSaves({ auto: true });
      };
      window.addEventListener('online', this._onOnline);
      window.addEventListener('offline', this._onOffline);
      document.addEventListener('visibilitychange', this._onVisible);
    },

    destroy() {
      if (this._docClick) document.removeEventListener('click', this._docClick);
      if (this._onPickerOutside) document.removeEventListener('click', this._onPickerOutside, true);
      if (this._onPickerResize) window.removeEventListener('resize', this._onPickerResize);
      if (this._onBodyMoveKey) document.removeEventListener('keydown', this._onBodyMoveKey);
      document.removeEventListener('pointerup', this._onPointerUp, true);
      document.removeEventListener('pointercancel', this._onPointerUp, true);
      this._releaseSheetHold?.();
      if (this._flushPendingUpdates) window.removeEventListener('pagehide', this._flushPendingUpdates);
      if (this._onOnline) window.removeEventListener('online', this._onOnline);
      if (this._onOffline) window.removeEventListener('offline', this._onOffline);
      if (this._onVisible) document.removeEventListener('visibilitychange', this._onVisible);
      if (this._guardOn) window.removeEventListener('beforeunload', this._onBeforeUnload);
      clearTimeout(this._announceTimer);
      clearTimeout(draftTimer);
      clearTimeout(pruneTimer);
      this._barObservers?.forEach((ro) => ro.disconnect());
      this._barObservers = null;
      this._fieldObserver?.disconnect();
      this._textObserver?.disconnect();
      this._dockObserver?.disconnect();
      if (this._onDockResize) window.removeEventListener('resize', this._onDockResize);
      this._cancelEntryHold?.();
      const doc = document.documentElement;
      doc.classList.remove('note-editing');
      doc.style.removeProperty('--note-bar-top');
      doc.style.removeProperty('--note-bar-height');
    },

    /**
     * The mode bar's measurements, written where CSS can read them: the site
     * header's height (--note-bar-top, where the sticky bar docks, which grows
     * when the header's nav wraps on a narrow screen) and the bar's own height
     * (--note-bar-height, which `html.note-editing`'s scroll-padding-top adds
     * so a focus-driven scroll clears both). `html.note-editing` itself follows
     * edit mode.
     */
    _setupModeBar() {
      const doc = document.documentElement;
      this.$watch('editMode', (on) => doc.classList.toggle('note-editing', on));
      // A boolean, not the list: $watch stringifies what it watches on every
      // change, and the list changes on every keystroke.
      this.$watch(() => !this.leadRetired && (this.blocks || []).some((b) => b.type === 'text'), (has) => {
        if (has) this._retireLead();
      });
      const bar = this._root.querySelector('[data-note-mode-bar]');
      const header = document.querySelector('.header');
      const publish = (name, el) => {
        if (el) doc.style.setProperty(name, el.getBoundingClientRect().height + 'px');
      };
      publish('--note-bar-top', header);
      publish('--note-bar-height', bar);
      if (typeof ResizeObserver !== 'function') return;
      this._barObservers = [];
      for (const [name, el] of [['--note-bar-top', header], ['--note-bar-height', bar]]) {
        if (!el) continue;
        const ro = new ResizeObserver(() => publish(name, el));
        ro.observe(el);
        this._barObservers.push(ro);
      }
    },

    /**
     * Heading and to-do fields size themselves with `field-sizing: content`.
     * Where the browser lacks it (Firefox), html gets `no-field-sizing`, the CSS
     * falls back to a fixed height and fitField() sets it from the content. One
     * ResizeObserver on the sheet re-fits every field when its width changes
     * (a window resize, a sidebar toggle re-wraps them); fonts loading late
     * change line widths too.
     */
    _setupFieldSizing() {
      if (supportsFieldSizing()) return;
      document.documentElement.classList.add('no-field-sizing');
      const refit = () => this._root?.querySelectorAll('.block-field').forEach(fitField);
      const sheet = this._root.querySelector('[data-testid="note-sheet"]');
      if (sheet && typeof ResizeObserver === 'function') {
        // Only a change of width re-wraps a field. A refit changes the sheet's height,
        // which the observer reports too, and refitting on that would walk every field
        // on every typing-driven resize.
        let lastWidth = null;
        this._fieldObserver = new ResizeObserver((entries) => {
          const width = entries[entries.length - 1]?.contentRect?.width ?? sheet.clientWidth;
          if (width === lastWidth) return;
          lastWidth = width;
          refit();
        });
        this._fieldObserver.observe(sheet);
      }
      document.fonts?.ready?.then(refit);
    },

    /**
     * Keys that act on the block as a whole, bound once on the root (never on a
     * card): Alt+ArrowUp / Alt+ArrowDown move the current block from its handle,
     * its heading or to-do field or a text block's editor, and a plain ArrowUp
     * or ArrowDown at the first or last visual line of a heading or to-do field
     * crosses into the neighbouring block. Each yields to a handler that already
     * took the key (CodeMirror's own) and to an IME composition.
     */
    _setupBlockKeys() {
      this._root.addEventListener('keydown', (event) => {
        if (!this.editMode || isComposing(event)) return;
        // Mod+Enter is ours even where the field's own Enter handler took the key (a
        // heading or to-do field keeps Enter from inserting a newline).
        if (event.key === 'Enter' && (event.metaKey || event.ctrlKey) && !event.altKey) {
          this._insertChord(event);
          return;
        }
        if (event.defaultPrevented) return;
        if (event.key === 'F10' || event.key === 'ContextMenu') {
          this._contentChord(event);
          return;
        }
        if (event.key !== 'ArrowUp' && event.key !== 'ArrowDown') return;
        const target = event.target;
        const card = target.closest?.('.block-card');
        if (!card || !this._root.contains(card)) return;
        const direction = event.key === 'ArrowUp' ? 'up' : 'down';
        if (event.altKey) {
          if (event.ctrlKey || event.metaKey || event.shiftKey) return;
          if (!target.closest('[data-block-control="menu"], [data-block-input], [data-markdown-editor]')) return;
          event.preventDefault();
          this.moveBlockFromKey(card.dataset.blockId, direction, target);
          return;
        }
        if (event.ctrlKey || event.metaKey || event.shiftKey) return;
        if (!target.matches?.('textarea[data-block-input]') || !caretOnEdgeLine(target, direction)) return;
        if (this.crossBlockEdge(target, direction)) event.preventDefault();
      });
      // While a move's reload hides the list, focus is on <body> and the next
      // press lands there: it still belongs to the field the move started in.
      this._onBodyMoveKey = (event) => {
        const saved = this._moveRestore;
        if (!saved || !this.editMode || event.defaultPrevented) return;
        if (event.target !== document.body || !event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
        if (event.key !== 'ArrowUp' && event.key !== 'ArrowDown') return;
        const card = saved.el.closest?.('.block-card');
        if (!card) return;
        event.preventDefault();
        this.moveBlockFromKey(card.dataset.blockId, event.key === 'ArrowUp' ? 'up' : 'down', saved.el);
      };
      document.addEventListener('keydown', this._onBodyMoveKey);
      // Firefox also fires `contextmenu` for a Shift+F10 the keydown already
      // handled: swallow that one (a keyboard-made event, or one within a second
      // of the handled key), never a real right-click, which keeps the browser's
      // own menu (spellcheck, paste).
      this._root.addEventListener('contextmenu', (event) => {
        if (!this._menuKeyAt) return;
        const fresh = Date.now() - this._menuKeyAt < 1000;
        this._menuKeyAt = 0;
        if (event.button === -1 || fresh) event.preventDefault();
      });
    },

    /**
     * Alt+F10 and Shift+F10 / the ContextMenu key in a block's own input or editor.
     * Alt+F10 goes to the block toolbar (a text block's formatting buttons, a
     * heading's level radiogroup), wherever it is drawn. Shift+F10 opens the
     * block's menu, and Escape in it comes back to where it was opened from.
     */
    _contentChord(event) {
      const target = event.target;
      if (!target.closest?.('[data-block-input], [data-markdown-editor], [data-markdown-field="block-text"] textarea')) return;
      const card = target.closest('.block-card');
      if (!card || !this._root.contains(card)) return;
      const id = card.dataset.blockId;
      const block = this.blocks.find((b) => String(b.id) === String(id));
      if (!block) return;
      if (event.key === 'F10' && event.altKey && !event.shiftKey && !event.ctrlKey && !event.metaKey) {
        if (block.type !== 'text' && block.type !== 'heading') return;
        event.preventDefault();
        this.focusToolbar(id);
        return;
      }
      const menuKey = event.key === 'ContextMenu' || (event.key === 'F10' && event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey);
      if (!menuKey) return;
      event.preventDefault();
      this._menuKeyAt = Date.now();
      this.openBlockMenu(id, 'first', target);
    },

    // Alt+Arrow: move the block, keep the caret where it was. A move from the
    // handle returns focus to the moved handle (focusBlockControls); one from a
    // field restores that field, with its selection, after the reload.
    moveBlockFromKey(blockId, direction, from) {
      const idx = this.blocks.findIndex((b) => String(b.id) === String(blockId));
      if (idx < 0 || (direction === 'up' ? idx === 0 : idx === this.blocks.length - 1)) return;
      this._moveRestore = null;
      if (!from.closest('[data-block-control="menu"]')) {
        const isText = from instanceof HTMLTextAreaElement || from instanceof HTMLInputElement;
        this._moveRestore = { el: from, start: isText ? from.selectionStart : null, end: isText ? from.selectionEnd : null };
      }
      return this.moveBlock(this.blocks[idx].id, direction);
    },

    _restoreMoveFocus() {
      const saved = this._moveRestore;
      this._focusSoon(() => {
        if (!saved.el.isConnected) return null;
        if (saved.start !== null) saved.el.setSelectionRange(saved.start, saved.end);
        return saved.el;
      });
    },

    // The places the caret can cross between, in document order: each heading
    // and to-do field, a text block's editor, a widget's Edit button, and the
    // handle of a block with nothing else (a divider, a widget being edited).
    _blockStops() {
      const shown = (el) => !!el && el.getClientRects().length > 0;
      const stops = [];
      for (const card of this._root.querySelectorAll('.block-card')) {
        const fields = [...card.querySelectorAll('textarea[data-block-input]')].filter(shown);
        const one = [
          '.block-text-editor:not(.is-parked) .cm-content',
          '.block-text-editor:not(.is-parked) textarea',
          '[data-text-block-rendered][tabindex="0"]',
          '[data-block-edit-pill]',
          '[data-block-control="menu"]',
        ].map((selector) => card.querySelector(selector)).find(shown);
        for (const el of fields.length ? fields : [one]) if (el) stops.push(el);
      }
      return stops;
    },

    /**
     * Move the caret across a block edge: from `fromEl` to the next stop below
     * (its start) or above (its end). Returns false when there is none. The
     * CodeMirror side calls this when its caret cannot move vertically.
     */
    crossBlockEdge(fromEl, direction) {
      const stops = this._blockStops();
      const at = stops.indexOf(fromEl);
      const next = at < 0 ? null : stops[at + (direction === 'down' ? 1 : -1)];
      if (!next) return false;
      enterField(next, direction);
      return true;
    },

    // A block's component registers what the editor may call on it. Returns
    // the function that unregisters it.
    registerBlockApi(blockId, api) {
      const key = String(blockId);
      blockApis.set(key, api);
      return () => {
        if (blockApis.get(key) === api) blockApis.delete(key);
      };
    },

    // The heading's newest local level: a failed save rolls blocks[] back while
    // the field keeps what was typed, so the pending content wins.
    headingLevelOf(block) {
      return this._pendingUpdates[block.id]?.level ?? block.content?.level ?? 2;
    },

    requestHeadingLevel(blockId, level) {
      blockApis.get(String(blockId))?.setLevel(level);
    },

    menuSetHeadingLevel(block, level) {
      this.closeBlockMenu(true);
      this.requestHeadingLevel(block.id, level);
      this.announce(`Heading level ${level}`);
    },

    // Block-local controls (a to-do's remove and Add item buttons) draw on the
    // active block, or the hovered one, and take no layout space.
    isControlShown(block) {
      return this.isBlockActive(block) || String(this.hoverBlockId) === String(block.id);
    },

    /**
     * Which block is active, and the "Always show block handles" setting.
     * Focus tracking is on the root, so a block's own descendants need no
     * handlers; the setting is read once the store has loaded, and a toggle
     * pressed before then wins over the stored value.
     */
    _setupActiveBlock() {
      // The docked block toolbar lives in the mode bar, outside every card, but it
      // belongs to the current block: focus in it counts as focus in that block.
      const cardOf = (el) => el?.closest?.('.block-card')
        || (el?.closest?.('[data-note-context-toolbar]') && this.currentBlockId !== null ? this._blockCard(this.currentBlockId) : null);
      this._root.addEventListener('focusin', (event) => {
        const card = cardOf(event.target);
        this.focusBlockId = card ? card.dataset.blockId : null;
        if (card) this.handleOwnerId = card.dataset.blockId;
        if (!card || !this.editMode) return;
        // Focus entering a block's content makes it the block being worked on; its
        // handle or its Edit button does not.
        if (event.target.closest('.block-body')) this._enterBlock(card.dataset.blockId);
        else if (event.target.closest('[data-block-control="menu"], [data-block-edit-pill]')) this.prefetchEdit(card.dataset.blockId);
      });
      this._root.addEventListener('focusout', (event) => {
        // The next focusin sets the new block; this clears focus that left for
        // the page outside every block.
        const card = cardOf(event.relatedTarget);
        this.focusBlockId = card && this._root.contains(card) ? card.dataset.blockId : null;
      });
      // Escape in a block's own input or editor goes to that block's handle. Bound on
      // these targets only (never the card), and it yields to anything that already
      // handled the key (CodeMirror closing a completion) or an IME composition.
      this._root.addEventListener('keydown', (event) => {
        if (event.key !== 'Escape' || event.defaultPrevented || event.isComposing) return;
        if (!event.target.closest?.('[data-block-input], [data-markdown-editor], [data-markdown-field="block-text"] textarea')) return;
        const handle = cardOf(event.target)?.querySelector('[data-block-control="menu"]');
        if (!handle) return;
        event.preventDefault();
        handle.focus({ preventScroll: true });
      });
      // A click anywhere outside the open block menu closes it (focus stays where
      // the click put it).
      this._docClick = (event) => {
        if (this.popupBlockId === null) return;
        const scope = event.target.closest?.('[data-block-menu-scope]');
        if (scope && cardOf(scope)?.dataset.blockId === String(this.popupBlockId)) return;
        this.closeBlockMenu(false);
      };
      document.addEventListener('click', this._docClick);
      // A collapse that a press started is applied once the press is over: the
      // block that was pressed is the block that is clicked (no block moves under
      // the pointer during a click).
      this._onPointerDown = (event) => {
        this._pointerIsDown = true;
        this._pointerAt = { x: event.clientX, y: event.clientY };
      };
      this._onPointerUp = () => {
        if (!this._pointerIsDown) return;
        this._pointerIsDown = false;
        const run = this._afterPointer;
        this._afterPointer = null;
        if (run) raf(run);
      };
      this._root.addEventListener('pointerdown', this._onPointerDown, true);
      document.addEventListener('pointerup', this._onPointerUp, true);
      document.addEventListener('pointercancel', this._onPointerUp, true);
      userSettings.whenLoaded().then(() => {
        if (!this._handlesToggled) this.handlesAlways = userSettings.get('blockHandlesAlways') === true;
      });
    },

    // The first text block took over the description: the lead section goes, but not
    // while its editor is open (the text being typed would vanish with it). It goes
    // when the editor closes, by Save, Cancel or a keyboard exit.
    _retireLead() {
      const lead = this._root?.querySelector('.note-sheet-lead');
      const open = () => !!lead?.querySelector('[data-description-editor]');
      if (!open()) {
        this.leadRetired = true;
        return;
      }
      const observer = new MutationObserver(() => {
        if (open()) return;
        observer.disconnect();
        this.leadRetired = true;
      });
      observer.observe(lead, { childList: true, subtree: true });
    },

    // Before a text block is added, an open lead description editor commits what is in
    // it, so the add never races its save (the first text block feeds the description).
    // It waits out a save already in flight. A failed save leaves the editor open and
    // visible with its message, and the add goes on.
    async _flushLead() {
      if (this.leadRetired) return;
      const editor = this._root?.querySelector('.note-sheet-lead [data-description-editor]');
      const data = editor ? window.Alpine?.$data?.(editor.closest('[x-data^="descriptionEditor"]')) : null;
      if (!data?.editing) return;
      for (let waited = 0; data.saving && waited < 100; waited++) await new Promise((resolve) => setTimeout(resolve, 50));
      if (data.editing && !data.saving) await data.save({ reload: false });
    },

    // A double-click on a text or heading block's reading view enters edit mode with the
    // cursor in that block, as a double-click on the description does. A link, a control,
    // a form field or an interactive shortcode keeps its own double-click.
    onBlockDblClick(event, block) {
      if (this.editMode) return;
      const hit = event.target.closest?.(DBLCLICK_IGNORE);
      if (hit && hit !== event.currentTarget && event.currentTarget.contains(hit)) return;
      // The double-click selected a word; the editor should open without it.
      window.getSelection?.()?.removeAllRanges();
      this.toggleEditMode({ focusBlockId: block.id });
    },

    // Start writing, on a note with no blocks: edit mode, and a text block with the cursor in it.
    async startWriting() {
      if (this.blocks.length > 0) return;
      this._holdKeys();
      try {
        if (!this.editMode) {
          await this.toggleEditMode();
          // Edit mode's own entry focus (the end button) settles first.
          await this.$nextTick();
        }
        await this.addBlock('text');
      } catch (e) {
        // No block is coming for the held keys to land in.
        this._releaseKeys();
        throw e;
      }
    },

    // The block entry focus lands on: the first whose top is at or below the
    // viewport's top, or the first block when the page is scrolled to the top.
    _anchorBlockId() {
      const cards = [...(this._root?.querySelectorAll('.block-card') || [])];
      if (!cards.length) return null;
      const pick = window.scrollY <= 0
        ? cards[0]
        : (cards.find((c) => c.getBoundingClientRect().top >= 0) || cards[cards.length - 1]);
      return pick.dataset.blockId;
    },

    toggleHandlesAlways() {
      this._handlesToggled = true;
      this.handlesAlways = !this.handlesAlways;
      userSettings.saveNow('blockHandlesAlways', this.handlesAlways);
    },

    // The below-sm "More" menu is an APG menu button; its only item today is
    // the handles toggle (a menuitemcheckbox), so Shortcuts joins it later.
    openMoreMenu() {
      this.moreMenuOpen = true;
      this.$nextTick(() => this.moveMoreMenuFocus('first'));
    },

    // Escape closes the Shortcuts panel. Focus inside it goes back to what
    // opened it: the Shortcuts button, or below sm the More button.
    closeShortcuts() {
      if (!this.shortcutsOpen) return;
      const panel = this._root.querySelector('#note-shortcuts');
      const inside = panel?.contains(document.activeElement);
      this.shortcutsOpen = false;
      if (!inside) return;
      const opener = [this._root.querySelector('[data-testid="note-shortcuts-button"]'), this._root.querySelector('[data-testid="note-more-button"]')]
        .find((el) => el && el.getClientRects().length > 0);
      opener?.focus();
    },

    closeMoreMenu(restoreFocus) {
      if (!this.moreMenuOpen) return;
      this.moreMenuOpen = false;
      if (restoreFocus) this._root.querySelector('[data-testid="note-more-button"]')?.focus();
    },

    moveMoreMenuFocus(step) {
      const items = [...this._root.querySelectorAll('#note-more-menu [role^="menuitem"]')];
      if (!items.length) return;
      const at = items.indexOf(document.activeElement);
      let next;
      if (step === 'first') next = 0;
      else if (step === 'last') next = items.length - 1;
      else next = (at + step + items.length) % items.length;
      items[next].focus();
    },

    /**
     * A block body that scrolls sideways (a wide table, a long code line) is a
     * keyboard-reachable group, so arrow keys can scroll it (axe
     * scrollable-region-focusable). A body that fits gets nothing, so it adds
     * no tab stop. A text block's editor wraps and never scrolls sideways, so
     * a text block in edit mode never gets the group either.
     */
    trackBodyScroll(el, type) {
      if (el._scrollWatch || typeof ResizeObserver !== 'function') return;
      const check = () => {
        el._scrollable = el.scrollWidth > el.clientWidth + 1;
        this.syncBodyScroll(el, type, this.editMode);
        if (type === 'text' && this.editMode) this._remeasureParked(el);
      };
      const ro = new ResizeObserver(check);
      const observeKids = () => {
        ro.disconnect();
        ro.observe(el);
        for (const child of el.children) if (child.tagName !== 'TEMPLATE') ro.observe(child);
      };
      const mo = new MutationObserver(() => { observeKids(); check(); });
      mo.observe(el, { childList: true });
      el._scrollWatch = { ro, mo };
      observeKids();
    },

    syncBodyScroll(el, type, editMode) {
      const on = !!el._scrollable && !(type === 'text' && editMode) && getComputedStyle(el).overflowX !== 'visible';
      if (on) {
        el.setAttribute('tabindex', '0');
        el.setAttribute('role', 'group');
        el.setAttribute('aria-label', this.getBlockTypeLabel(type) + ' block content, scrolls sideways');
        el._scrollAttrs = true;
      } else if (el._scrollAttrs) {
        el.removeAttribute('tabindex');
        el.removeAttribute('role');
        el.removeAttribute('aria-label');
        el._scrollAttrs = false;
      }
    },

    // A hidden tab keeps running, so debounced saves go through the ordered
    // queue rather than as independent keepalive PUTs that could land after a
    // newer save.
    onPageHidden() {
      this._flushDrafts();
      this._flushSaveTimers();
    },

    // Best-effort synchronous flush of pending optimistic edits using fetch
    // keepalive so an in-flight navigation does not abort the save. No awaiting
    // and no UI update beyond the block's status: this only runs as the page goes
    // away. Only an edit that was never sent goes out, so this cannot resend older
    // content; queued saves for the block are superseded in case the page is
    // restored. The pending entry is dropped only when the request succeeds, so
    // after a bfcache restore the statuses are right and Retry has the content.
    flushPendingUpdates() {
      const ids = Object.keys(this._pendingUpdates);
      for (const id of ids) {
        const content = this._pendingUpdates[id];
        const save = this._saves[id];
        if (save) {
          if (save.deleted || save.sentEditSeq >= save.editSeq) continue;
          clearTimeout(save.timer);
          save.timer = null;
          save.seq++;
          save.sentEditSeq = save.editSeq;
        }
        const blockId = save ? Number(id) : id;
        this._beginSend(blockId);
        const editSeq = save?.editSeq;
        const settle = (ok, message) => {
          if (ok) {
            if (!save || save.editSeq === editSeq) {
              delete this._pendingUpdates[id];
              delete this._prevContent[id];
              this._dropDraft(blockId);
            }
            this._failedSaves.delete(blockId);
            delete this.saveError[blockId];
          } else {
            this._failedSaves.add(blockId);
            this.saveError[blockId] = message;
          }
          this._endSend(blockId);
        };
        let sent = Promise.resolve();
        try {
          // window.fetch is CSRF-wrapped and preserves keepalive.
          sent = fetch(`/v1/note/block?id=${id}&noteId=${this.noteId}`, {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ content }),
            keepalive: true
          });
        } catch (e) {
          // Best effort on unload; the content stays pending for Retry.
          settle(false, e?.message || 'Save failed');
          continue;
        }
        // If the page comes back from the bfcache, later saves for this block
        // queue behind this one instead of racing it, and a later failed save
        // rolls back to this content once it is known to be saved.
        const outcome = Promise.resolve(sent).then(async (res) => {
          if (res && res.ok) {
            this._prevContent[id] = content;
            settle(true);
          } else {
            const data = res ? await res.json().catch(() => ({})) : {};
            settle(false, this._saveMessage({ status: res?.status, message: data.error || `Failed to update block: ${res?.status}` }));
          }
        }).catch((e) => settle(false, e?.message || 'Save failed'));
        if (save) save.chain = outcome.catch(() => {});
      }
    },

    // ---- The insert picker (docs/plans/2026-12-17-note-editing-ux.md, section 2) ----

    get pickerPlatformMod() {
      return platformMod(navigator.platform);
    },

    // The one-line hints (blockShortcuts.js): the sticky bar and the end button
    // show the first two, the heading and to-do fields point at the others.
    get barHintText() {
      return barHint(this.pickerPlatformMod);
    },

    // The shortcut shown beside a block menu item (aria-hidden: the item's
    // aria-keyshortcuts says the same to a screen reader).
    menuShortcut(kind) {
      return menuShortcut(kind, this.pickerPlatformMod);
    },

    keyLabel(name) {
      return keyLabel(name, this.pickerPlatformMod);
    },

    get barHintLeadText() {
      return barHintLead();
    },

    get touchHintText() {
      return touchHint();
    },

    get headingHintText() {
      return headingHint(platformModName(navigator.platform));
    },

    get todoHintText() {
      return todoHint(platformModName(navigator.platform));
    },

    get pickerItems() {
      return pickerItems(this.allowedBlockTypes, (type) => this.getBlockTypeLabel(type));
    },

    get pickerGroups() {
      return buildPickerGroups(this.pickerItems, this.pickerQuery);
    },

    get pickerOptions() {
      return flattenPickerGroups(this.pickerGroups);
    },

    pickerOptionId(option) {
      return 'add-block-option-' + String(option.type).replace(/[^A-Za-z0-9_-]/g, '_');
    },

    get pickerActiveId() {
      const option = this.pickerOptions[this.pickerActive];
      return option ? this.pickerOptionId(option) : null;
    },

    _setupPicker() {
      // A click outside the picker closes it. Capture phase, so the control that is
      // clicked next (another gap, the end button) sees a closed picker; a click on
      // the control that opened it is that control's own toggle.
      this._onPickerOutside = (event) => {
        if (!this.pickerOpen || !picker) return;
        const target = event.target;
        if (!target?.closest || target.closest('[data-block-picker]')) return;
        if (target.closest(`[data-picker-key="${this.pickerOpenerKey}"]`)) return;
        this.closePicker('lost');
      };
      document.addEventListener('click', this._onPickerOutside, true);
      // Placement is computed on open and on resize only, never while the user types.
      this._onPickerResize = () => { if (this.pickerOpen) this._placePicker(); };
      window.addEventListener('resize', this._onPickerResize);
    },

    /**
     * Open the picker for `target`: { mode: 'after', afterId }, { mode: 'start' } or
     * { mode: 'end' }. `opener` is the element focus comes back to; `key` names the
     * control (its aria-expanded); `anchor()` reads the rectangle the picker hangs
     * from; `blockId` is the block it was opened from, which stays active.
     */
    openPicker(target, { opener = null, key = '', anchor = null, prefer = 'below', blockId = null, replaceId = null } = {}) {
      if (!this.editMode) return;
      this.closeBlockMenu(false);
      const prev = document.activeElement;
      picker = {
        target,
        opener,
        prevFocus: prev && prev !== document.body ? prev : null,
        anchor,
        prefer,
        replaceId,
        statusTimer: null,
      };
      this.pickerQuery = '';
      this.pickerActive = 0;
      this.pickerStatus = '';
      this.pickerOpenerKey = key;
      this.pickerBlockId = blockId;
      this.pickerOpen = true;
      // Shown and focused in this very task, ahead of Alpine's flush, so a key typed
      // straight after the click lands in the search field (the flush's own show
      // and the $nextTick after it run later). The field's text is cleared by hand
      // for the same reason. The placement waits for the options to be drawn,
      // because the picker's height is what it measures.
      const el = this._root?.querySelector('[data-block-picker]');
      const input = el?.querySelector('[data-block-picker-input]');
      if (el && input) {
        el.style.removeProperty('display');
        input.value = '';
        input.focus({ preventScroll: true });
      }
      const place = (tries = 0) => {
        if (!this.pickerOpen || !el) return;
        if (el.querySelectorAll('[role="option"]').length !== this.pickerOptions.length && tries < 10) {
          this.$nextTick(() => place(tries + 1));
          return;
        }
        this._placePicker();
        this._scheduleStatus(0);
      };
      queueMicrotask(() => place());
    },

    // The picker's top and left, from the opener's rectangle, once a size is known. It
    // opens on the preferred side and flips when that side lacks room and the other
    // has more. Only called on open and on window resize.
    _placePicker() {
      const el = this._root?.querySelector('[data-block-picker]');
      const rect = picker?.anchor?.();
      if (!el || !rect) return;
      const host = this._root.getBoundingClientRect();
      const width = el.offsetWidth;
      const height = el.offsetHeight;
      const roomBelow = window.innerHeight - rect.bottom;
      const roomAbove = rect.top;
      const fitsBelow = roomBelow >= height + 8;
      const fitsAbove = roomAbove >= height + 8;
      let above;
      if (picker.prefer === 'above') above = fitsAbove || (!fitsBelow && roomAbove > roomBelow);
      else above = !fitsBelow && (fitsAbove || roomAbove > roomBelow);
      const left = Math.max(0, Math.min(rect.left - host.left, host.width - width));
      const top = above ? rect.top - host.top - height - 4 : rect.bottom - host.top + 4;
      el.style.left = left + 'px';
      el.style.top = Math.max(0, top) + 'px';
      el.dataset.placement = above ? 'above' : 'below';
      const box = el.getBoundingClientRect();
      if (box.top < 0 || box.bottom > window.innerHeight) el.scrollIntoView({ block: 'nearest' });
    },

    // "N block types" 300ms after the last keystroke; "No block type matches" at once.
    _scheduleStatus(delay = 300) {
      if (!picker) return;
      clearTimeout(picker.statusTimer);
      const count = this.pickerOptions.length;
      if (count === 0) {
        this.pickerStatus = pickerStatusText(0, this.pickerQuery);
        return;
      }
      this.pickerStatus = '';
      picker.statusTimer = setTimeout(() => {
        this.pickerStatus = pickerStatusText(this.pickerOptions.length, this.pickerQuery);
      }, delay);
    },

    pickerInput() {
      this.pickerActive = 0;
      this._scheduleStatus();
      this._scrollActiveOption();
    },

    _scrollActiveOption() {
      this.$nextTick(() => {
        const id = this.pickerActiveId;
        if (id) document.getElementById(id)?.scrollIntoView({ block: 'nearest' });
      });
    },

    pickerKeydown(event) {
      if (event.isComposing || event.keyCode === 229) return;
      const count = this.pickerOptions.length;
      const go = (index) => {
        event.preventDefault();
        if (count) {
          this.pickerActive = index;
          this._scrollActiveOption();
        }
      };
      switch (event.key) {
        case 'ArrowDown': go((this.pickerActive + 1) % Math.max(count, 1)); break;
        case 'ArrowUp': go((this.pickerActive - 1 + count) % Math.max(count, 1)); break;
        case 'Home': go(0); break;
        case 'End': go(count - 1); break;
        case 'Enter':
          // A held Mod+Enter that opened this must not insert the first option.
          event.preventDefault();
          if (!event.repeat) this.pickerChoose(this.pickerOptions[this.pickerActive]);
          break;
        case 'Escape':
          event.preventDefault();
          event.stopPropagation();
          this.closePicker('opener');
          break;
        // Tab and Shift+Tab close it like Escape: focus goes where Escape sends it,
        // not on to wherever the browser's order would leave it, far from the user's place.
        case 'Tab':
          event.preventDefault();
          this.closePicker('opener');
          break;
        default: break;
      }
    },

    // Close the picker. `opener` moves focus back by the rule in _returnPickerFocus;
    // `lost` does so only if the click that closed it left focus nowhere; `none` leaves
    // focus alone (an insert is about to move it).
    closePicker(focus = 'opener') {
      if (!this.pickerOpen) return;
      const saved = picker;
      if (saved) clearTimeout(saved.statusTimer);
      this.pickerOpen = false;
      this.pickerBlockId = null;
      this.pickerOpenerKey = '';
      this.pickerQuery = '';
      this.pickerStatus = '';
      if (focus === 'opener') {
        // Escape from a `/` replace picker gives the slash back: a block can still start with one.
        if (saved?.replaceId !== null && saved?.replaceId !== undefined) this._restoreSlash(saved.replaceId);
        this._returnPickerFocus(saved);
      } else if (focus === 'lost') {
        this.$nextTick(() => {
          // The click that closed it opened another picker (a second gap, the end
          // button): that one has the focus now.
          if (this.pickerOpen) return;
          const active = document.activeElement;
          const gone = !active || active === document.body || !!active.closest?.('[data-block-picker]');
          if (gone) this._returnPickerFocus(saved);
        });
      }
    },

    // The `/` that opened a replace picker goes back into the empty block it was typed in.
    _restoreSlash(blockId) {
      const view = textEditors.get(String(blockId))?.view;
      if (!view || view.state.doc.length !== 0) return;
      view.dispatch({ changes: { from: 0, insert: '/' }, selection: { anchor: 1 } });
    },

    // Where focus goes when the picker closes without inserting: the control that
    // opened it, else where focus was before it opened, else the handle of the block
    // after the gap (the end "Add Block" button for the last gap).
    _returnPickerFocus(saved) {
      if (!saved) return;
      const take = (el) => {
        if (!el || !el.isConnected || !el.getClientRects().length) return false;
        el.focus({ preventScroll: true });
        return document.activeElement === el;
      };
      this.$nextTick(() => {
        if (take(saved.opener) || take(saved.prevFocus)) return;
        const target = saved.target;
        let next = null;
        if (target?.mode === 'start') next = this.blocks[0];
        else if (target?.mode === 'after') {
          const at = this.blocks.findIndex((b) => String(b.id) === String(target.afterId));
          next = at >= 0 ? this.blocks[at + 1] : null;
        }
        const handle = next ? this._blockCard(next.id)?.querySelector('[data-block-control="menu"]') : null;
        if (take(handle)) return;
        take(this._root?.querySelector('[data-testid="add-block-trigger"]'));
      });
    },

    // Choose an option: the picker closes and the block is added where it was opened for.
    async pickerChoose(option) {
      if (!option || !picker) return;
      const saved = picker;
      this.closePicker('none');
      this._holdKeys();
      const target = saved.target;
      let id;
      if (target.mode === 'start') id = await this.addBlock(option.type, null, { atStart: true });
      else if (target.mode === 'after') {
        const after = this.blocks.find((b) => String(b.id) === String(target.afterId));
        // The block it was opened beside is gone (deleted elsewhere and reloaded):
        // adding at the end instead would put the block somewhere the user didn't choose.
        if (!after) {
          this.error = 'The block you were inserting next to no longer exists. Nothing was added.';
          this._releaseKeys();
          this._returnPickerFocus(saved);
          return;
        }
        id = await this.addBlock(option.type, after.position);
      } else id = await this.addBlock(option.type);
      // The add failed (its message is in the banner): focus comes back as for Escape.
      if (id === undefined || id === null) {
        this._returnPickerFocus(saved);
        return;
      }
      // A `/` replace: the empty block goes only once its replacement exists. A failed
      // delete leaves it (harmless, Backspace removes it) and the failure shows in the bar.
      if (saved.replaceId !== null && saved.replaceId !== undefined) {
        await this.deleteBlock(saved.replaceId, { focus: false });
      }
    },

    togglePickerFromEnd(trigger) {
      if (this.pickerOpen && this.pickerOpenerKey === 'end') {
        this.closePicker('opener');
        return;
      }
      this.openPicker({ mode: 'end' }, {
        key: 'end',
        opener: trigger,
        anchor: () => trigger.getBoundingClientRect(),
      });
    },

    // The gap above block `index`: the strip is a child of that block's card, and the
    // one above the first block inserts at the start.
    gapKey(index) {
      return 'gap:' + (index === 0 ? 'start' : this.blocks[index - 1]?.id);
    },

    gapLabel(index) {
      return index === 0 ? 'Add block at start' : `Add block after block ${index}`;
    },

    openGapPicker(index, strip) {
      const key = this.gapKey(index);
      if (this.pickerOpen && this.pickerOpenerKey === key) {
        this.closePicker('opener');
        return;
      }
      const target = index === 0 ? { mode: 'start' } : { mode: 'after', afterId: this.blocks[index - 1].id };
      this.openPicker(target, {
        key,
        // The strip cannot hold focus, and a pill that shows only under the pointer is not
        // somewhere to send it: Escape goes back to where focus was.
        opener: null,
        anchor: () => {
          const r = strip.getBoundingClientRect();
          return { top: r.top, bottom: r.bottom, left: r.left + 32 };
        },
      });
    },

    /**
     * Mod+Enter (below) and Mod+Shift+Enter (above) in a block's field or on its
     * handle, and the menu's Insert above and Insert below. The picker hangs from the
     * block's own edge and focus returns to `opener` on Escape.
     */
    openInsertPicker(blockId, where, opener) {
      const idx = this.blocks.findIndex((b) => String(b.id) === String(blockId));
      const card = this._blockCard(blockId);
      if (idx < 0 || !card || !this.editMode) return false;
      const target = where === 'below'
        ? { mode: 'after', afterId: this.blocks[idx].id }
        : (idx > 0 ? { mode: 'after', afterId: this.blocks[idx - 1].id } : { mode: 'start' });
      this.openPicker(target, {
        key: 'insert:' + where + ':' + blockId,
        opener,
        blockId: this.blocks[idx].id,
        prefer: where,
        anchor: () => {
          const r = card.getBoundingClientRect();
          const edge = where === 'below' ? r.bottom : r.top;
          return { top: edge, bottom: edge, left: r.left + 32 };
        },
      });
      return true;
    },

    menuInsert(block, where) {
      const handle = this._blockCard(block.id)?.querySelector('[data-block-control="menu"]');
      this.openInsertPicker(block.id, where, handle);
    },

    // `/` in an empty text block: the picker opens below it in replace mode. The
    // new block goes in after it and the empty block is deleted once that worked.
    openReplacePicker(blockId, opener) {
      const idx = this.blocks.findIndex((b) => String(b.id) === String(blockId));
      const card = this._blockCard(blockId);
      if (idx < 0 || !card || !this.editMode) return false;
      this.openPicker({ mode: 'after', afterId: this.blocks[idx].id }, {
        key: 'replace:' + blockId,
        opener,
        blockId: this.blocks[idx].id,
        replaceId: this.blocks[idx].id,
        prefer: 'below',
        anchor: () => {
          const r = card.getBoundingClientRect();
          return { top: r.bottom, bottom: r.bottom, left: r.left + 32 };
        },
      });
      return true;
    },

    // Mod+Enter and Mod+Shift+Enter, from a heading or to-do field, the plain textarea
    // that stands in while CodeMirror loads, or a handle. A compact editor binds the
    // same chords in its own keymap (markdownEditor); keys inside any other block's
    // controls are never touched.
    _insertChord(event) {
      if (event.repeat || isComposing(event)) return;
      const target = event.target;
      if (!target.closest?.('[data-block-input], [data-markdown-field="block-text"] textarea, [data-block-control="menu"]')) return;
      if (target.closest('[data-markdown-editor], [role="menu"]')) return;
      const card = target.closest('.block-card');
      if (!card || !this._root.contains(card)) return;
      event.preventDefault();
      this.openInsertPicker(card.dataset.blockId, event.shiftKey ? 'above' : 'below', target);
    },

    async loadBlockTypes() {
      try {
        // Asked in the context of this note, so each entry comes back with an
        // `allowed` flag. The matching rules live on the server: a note's
        // owning-group category is not available in the browser, and
        // duplicating the rules here is what let the picker and the write path
        // disagree — a filtered type was offered on every note and errored
        // after the click.
        //
        // The full list is kept: this same list tells the editor how to render
        // the blocks the note already has, so dropping disallowed entries would
        // make an existing block vanish from a note that legitimately contains
        // it. Only the picker filters — see allowedBlockTypes.
        const url = this.noteId
          ? `/v1/note/block/types?noteId=${encodeURIComponent(this.noteId)}`
          : '/v1/note/block/types';
        const res = await fetch(url);
        if (res.ok) {
          const types = await res.json();
          // Update blockTypes with data from server
          this.blockTypes = types.map(bt => ({
            type: bt.type,
            label: bt.label || this._formatLabel(bt.type),
            icon: bt.icon || this._getIconForType(bt.type),
            description: bt.description || '',
            defaultContent: bt.defaultContent,
            plugin: bt.plugin || false,
            pluginName: bt.pluginName || null,
            filters: bt.filters || null,
            // Absent means the server was not asked about a note, which is
            // "no restriction", not "not allowed".
            allowed: bt.allowed !== false
          }));
          this._blockTypesLoaded = true;
        }
      } catch (err) {
        console.warn('Failed to load block types from API, using defaults:', err);
      }
    },

    /**
     * The block types the "+ Add Block" picker may offer for this note.
     *
     * Distinct from `blockTypes`, which stays complete because it also tells
     * the editor how to render the blocks the note already has. A type this
     * note may not *add* can still be one it legitimately *contains* — a block
     * created before its note moved to another category, say — and dropping it
     * from the list would make that block report its plugin as disabled and
     * disappear.
     */
    get allowedBlockTypes() {
      return this.blockTypes.filter(bt => bt.allowed !== false);
    },

    _formatLabel(type) {
      // Capitalize first letter
      return type.charAt(0).toUpperCase() + type.slice(1);
    },

    getBlockTypeLabel(type) {
      const blockType = this.blockTypes.find(bt => bt.type === type);
      return blockType?.label || this._formatLabel(type.split(':').pop() || type);
    },

    _getIconForType(type) {
      const icons = {
        text: '📝',
        heading: '🔤',
        divider: '──',
        gallery: '🖼️',
        references: '📁',
        todos: '☑️',
        table: '📊',
        calendar: '📅',
        spreadsheet: '🧮',
        app: '🧩'
      };
      return icons[type] || '📦';
    },

    // A load that a newer one supersedes settles with the newer one, so a
    // caller awaiting it (a queued move) never goes on from stale positions.
    loadBlocks() {
      const load = this._loadBlocksOnce();
      this._latestLoad = load;
      return load;
    },

    async _loadBlocksOnce() {
      const generation = ++this._listGeneration;
      const epoch = this._structuralEpoch;
      const revisionsAtStart = { ...this._revisions };
      // Only the first load swaps the sheet for the spinner. A reload after a
      // move, insert or delete keeps the cards on screen: hiding the sheet
      // there drops scroll position and focus, and flashes the whole note.
      if (!this._blocksLoadedOnce) this.loading = true;
      this.error = null;
      try {
        const res = await fetch(`/v1/note/blocks?noteId=${this.noteId}`);
        if (!res.ok) {
          throw new Error(`Failed to load blocks: ${res.status}`);
        }
        const loaded = await res.json();
        if (generation !== this._listGeneration) return this._latestLoad;
        if (epoch !== this._structuralEpoch) {
          // An add, delete or reorder completed after this snapshot was taken.
          return this.loadBlocks();
        }
        this.blocks = loaded.map((block) => {
          const local = this.blocks.find((b) => b.id === block.id);
          const moved = (this._revisions[block.id] || 0) !== (revisionsAtStart[block.id] || 0);
          return local && moved ? { ...block, content: local.content } : block;
        });
        this.refreshRenderedText();
      } catch (err) {
        if (generation !== this._listGeneration) return this._latestLoad;
        this.error = err.message;
        // The banner's Try again loads the blocks again.
        structuralRetry = () => this.loadBlocks();
        this._retryError = this.error;
        console.error('Error loading blocks:', err);
      } finally {
        if (generation === this._listGeneration) {
          this.loading = false;
          this._blocksLoadedOnce = true;
        }
      }
    },

    /**
     * Register what leaving edit mode must wait for, for a block that saves
     * on its own (a spreadsheet). Done calls `hook()` before it awaits
     * anything, so the hook's synchronous part runs before any other input,
     * and stays in edit mode if the returned promise rejects. Returns the
     * function that unregisters it.
     */
    registerLeaveEditHook(blockId, hook) {
      leaveEditHooks.set(blockId, hook);
      return () => {
        if (leaveEditHooks.get(blockId) === hook) leaveEditHooks.delete(blockId);
      };
    },

    async toggleEditMode({ focusBlockId = null } = {}) {
      if (!this.editMode) {
        // The anchor is chosen before the mode flips, from where the blocks are now: the
        // block that was double-clicked, or the first one on screen.
        const anchor = focusBlockId !== null ? String(focusBlockId) : this._anchorBlockId();
        this.anchorBlockId = anchor;
        this._doneWarned = {};
        this.editingBlocks.clear();
        this.currentBlockId = null;
        this._edited = false;
        this.lastSavedAt = null;
        // Each text block's rendering keeps its height, and every editor near the
        // viewport is created in the same flush that turns edit mode on.
        this._captureViewHeights();
        this._startEntryHold(anchor);
        this.editMode = true;
        this._wantNearbyText();
        this.announce('Editing blocks');
        const startedFrom = document.activeElement;
        if (focusBlockId !== null) {
          // A double-click: the cursor goes into the block that was double-clicked.
          this.$nextTick(() => {
            this._focusBlockEdge(anchor, 'down');
            raf(() => this._reanchorEntry());
          });
          return;
        }
        this.$nextTick(() => {
          // A field the user already moved into (a click right after Edit Blocks)
          // keeps focus; entry focus only replaces the button that started it.
          const now = document.activeElement;
          if (now && now !== startedFrom && now !== document.body && !now.closest?.('.note-mode-bar, [data-note-mode-bar]')) {
            raf(() => this._reanchorEntry());
            return;
          }
          // Focus on the anchor's handle makes that block active, so it alone shows
          // its handle and highlight; preventScroll keeps entering from moving the
          // page. With no block to land on, the end "Add Block" button is the way in.
          const target = anchor !== null
            ? this._blockCard(anchor)?.querySelector('[data-block-control="menu"]')
            : this._root?.querySelector('[data-testid="add-block-trigger"]');
          target?.focus({ preventScroll: true });
          raf(() => this._reanchorEntry());
        });
        return;
      }
      if (this._leavingEditMode) return;
      // A table, calendar or plugin block's typed fields that no save has sent: the
      // first Done stays and says so, a second leaves without them.
      if (this._warnUnsubmitted()) return;
      // Set before the first await: spreadsheet blocks are inert while it is
      this._leavingEditMode = true;
      try {
        // Blocks that save on their own; started first, awaited last, and
        // always awaited, so no grid is unlocked while its hook still runs
        const hookEntries = [...leaveEditHooks.entries()];
        const hooks = Promise.allSettled(
          hookEntries.map(([, hook]) => {
            try {
              return hook();
            } catch (err) {
              return Promise.reject(err);
            }
          })
        );
        // A retry waiting out a transient failure does not make Done wait: every
        // failed block is retried at once, and if that fails Done refuses.
        this._retryNowAll();
        // Retry saves that failed earlier. Their error may already have been
        // cleared by another block's successful save, and refusing to leave
        // with nothing on screen would look like a dead button.
        for (const blockId of [...this._failedSaves]) {
          const content = this._pendingUpdates[blockId];
          if (this._discardFailed.has(blockId)) this._track(this._discardFetch(blockId));
          else if (content !== undefined) this.updateBlockContent(blockId, content);
          else if (appHandlers.has(String(blockId))) this._track(Promise.resolve(appHandlers.get(String(blockId)).retry()));
        }
        for (const blockId of [...this._statePatchFailed]) {
          if (this._statePatchPending[blockId] !== undefined) this.updateBlockState(blockId, this._statePatchPending[blockId]);
        }
        // Typing can continue while this waits, so send debounced saves and
        // wait again until nothing is left either queued or in flight.
        let ok = true;
        const drain = async () => {
          for (;;) {
            this._flushSaveTimers();
            if (!this._inFlight.size) break;
            const results = await Promise.allSettled([...this._inFlight]);
            if (results.some((r) => r.status === 'rejected')) ok = false;
          }
        };
        await drain();
        const hookResults = await hooks;
        hookResults.forEach((result, i) => {
          const id = hookEntries[i][0];
          if (result.status === 'rejected') {
            ok = false;
            this._failedHooks.add(id);
            this._failHttp[id] = result.reason?.status || 0;
            this.saveError[id] = this._saveMessage(result.reason);
          } else {
            this._failedHooks.delete(id);
            if (!this._failedSaves.has(id) && !this._statePatchFailed.has(id)) delete this.saveError[id];
          }
          this._syncStatus(id);
        });
        // Other blocks' text inputs stay editable while the hooks wait
        await drain();
        if (!ok || this._failedSaves.size || this._statePatchFailed.size || this._failedHooks.size) {
          this._refuseLeaving();
          return;
        }
        this.closePicker('none');
        this.editMode = false;
        this.shortcutsOpen = false;
        for (const id of new Set([...Object.keys(this.unsubmitted), ...unsubmittedFields.keys()])) this._clearUnsubmitted(id);
        this._doneWarned = {};
        // The renderings stay across modes now: what was touched while editing is
        // saved, so the next render may repaint it.
        for (const el of this._root?.querySelectorAll('[data-text-block-rendered]') ?? []) el._touched = false;
        this.editingBlocks.clear();
        this._resetTextBlocks();
        this.currentBlockId = null;
        this.moreMenuOpen = false;
        this.popupBlockId = null;
        this.anchorBlockId = null;
        this.announce('Done editing');
        // Edit Blocks takes Done's place in the bar, so focus stays where the user was.
        this.$nextTick(() => this._root?.querySelector('[data-testid="note-mode-toggle"]')?.focus({ preventScroll: true }));
        // Every text block, not only the edited ones: editing the first one
        // changes the note's Description, which another block may display.
        this.refreshRenderedText();
      } finally {
        this._leavingEditMode = false;
      }
    },

    // Done found failed blocks. Each shows its own alert, so the page banner stays
    // out of it: the bar names the first failed block, focus goes to its Retry
    // and the polite live region says it once.
    _refuseLeaving() {
      const failed = this.blocks.map((b, i) => ({ id: b.id, n: i + 1 })).filter((b) => this.saveStatus[b.id] === 'error');
      if (!failed.length) {
        if (!this.error) this.error = 'Some changes could not be saved. Try again.';
        return;
      }
      const message = `Not saved: block ${failed[0].n}. Retry or discard changes on the block.`;
      this.barNotice = message;
      this.barNoticeId = failed[0].id;
      this.announce(message);
      this.$nextTick(() => this._blockCard(failed[0].id)?.querySelector('[data-block-save-retry]')?.focus());
    },

    _readRenderedText(container) {
      const rendered = {};
      if (!container) return rendered;
      for (const tpl of container.querySelectorAll('template[data-rendered-text-block]')) {
        rendered[tpl.dataset.renderedTextBlock] = tpl.innerHTML;
      }
      return rendered;
    },

    // The block text each rendering was made from, as the server says: the
    // client's copy of a block can hold text not saved yet.
    _readRenderedSources(container) {
      const sources = {};
      if (!container) return sources;
      for (const tpl of container.querySelectorAll('template[data-rendered-text-block]')) {
        sources[tpl.dataset.renderedTextBlock] = tpl.dataset.source ?? '';
      }
      return sources;
    },

    // Until the response arrives the blocks keep their previous rendering; an
    // older response than the latest request is dropped. If rendering fails,
    // the blocks show their saved text rather than a stale rendering, and say so.
    async refreshRenderedText() {
      const generation = ++this._renderGeneration;
      try {
        const res = await fetch(`/v1/note/renderedTextBlocks?noteId=${this.noteId}`);
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const doc = new DOMParser().parseFromString(await res.text(), 'text/html');
        if (generation !== this._renderGeneration) return;
        this._applyRenderedText(this._readRenderedText(doc), this._readRenderedSources(doc));
        if (this.error === this._renderError) this.error = null;
        this._renderError = null;
      } catch (err) {
        if (generation !== this._renderGeneration) return;
        console.error('Error rendering text blocks:', err);
        // Every block falls back to its saved text: a stale rendering would
        // claim to show text it does not.
        this._applyRenderedText({}, {});
        this._renderError = `Could not render the text blocks (${err.message}); showing their text. Reload the page to try again.`;
        this.error = this._renderError;
      }
    },

    // Update the blocks whose rendering changed, except one the user has
    // touched. Replacing a rendering discards whatever a widget in it holds (a
    // draft, an inline [meta] editor mid-save), and comparing HTML cannot tell
    // when that is safe: [reload], [lazy] and [details] mint a fresh token on
    // every render. A touched block was painted from its current text (an
    // outdated one is inert, so it cannot be touched), so it keeps showing a
    // rendering of the right text; what it may miss is a value that changed
    // elsewhere, until its own [reload] or the next time the note leaves
    // edit mode.
    // `next` lacking a block means "no rendering": it shows its saved text.
    _applyRenderedText(next, sources) {
      const ids = new Set([...Object.keys(this.renderedText), ...Object.keys(next)]);
      for (const id of ids) {
        const html = next[id];
        if (this.renderedText[id] === html) {
          // Nothing to repaint, but it is now the rendering of this text (an
          // edit can render identically), so the block is no longer outdated.
          if (html !== undefined && id in sources) this.renderedSource[id] = sources[id];
          continue;
        }
        const el = this._renderedEl(id);
        // Focus inside or a frame counts as touched even if no event said so.
        // An outdated (inert) rendering is always replaced: nobody can be
        // using it.
        if (el && !el.inert && el.querySelector('iframe')) el._heldFrame = true;
        if (el && !el.inert && (el._touched || el._heldFrame || el.contains(document.activeElement))) continue;
        if (html === undefined) {
          delete this.renderedText[id];
          delete this.renderedSource[id];
        } else {
          this.renderedText[id] = html;
          this.renderedSource[id] = sources[id];
        }
      }
    },

    /**
     * Show a text block's rendering in `el`: its server HTML, or its saved text
     * while it has none (not rendered yet, or the render failed). Writes only
     * when that changes, so replacing the block object (a list reload, a state
     * update) leaves a widget someone is typing in alone. Alpine markup in the
     * HTML is initialized the way x-html does it, and no <script> runs: a
     * block re-renders in place, and re-running scripts on each refresh
     * duplicated listeners and let document.write replace the page.
     */
    paintRenderedText(el, html, text, source, stage) {
      this._paintRendered(el, html, text, source);
      this._applyTextStage(el, stage);
    },

    _paintRendered(el, html, text, source) {
      // A rendering of text the block no longer has (edited, its new
      // rendering not here yet) is shown but cannot be used: a widget in it
      // would act on the old text, and its rendering is about to be replaced.
      const outdated = html !== undefined && source !== undefined && asParsed(source) !== asParsed(text || '');
      el.inert = outdated;
      el._outdated = outdated;
      if (outdated) el.setAttribute('aria-busy', 'true');
      else el.removeAttribute('aria-busy');
      el.classList.toggle('opacity-60', outdated);
      // The plain-text fallback shows what the server would: no template comments.
      const painted = html === undefined ? { text: stripTemplateComments(text || '') } : { html };
      if (el._painted && el._painted.html === painted.html && el._painted.text === painted.text) return;
      el._painted = painted;
      const Alpine = window.Alpine;
      Alpine.mutateDom(() => {
        for (const child of [...el.children]) Alpine.destroyTree(child);
        el.replaceChildren();
        // The frames just removed belonged to the replaced content, so its
        // latch goes with them. Other blocks' pending records latch as usual,
        // and so do frames the new content adds, even ones its own
        // initialization replaces at once.
        this._latchFrames(this._frameObserver?.takeRecords() ?? []);
        el._heldFrame = false;
        if (painted.html === undefined) {
          el.classList.add('whitespace-pre-wrap');
          el.textContent = painted.text;
          return;
        }
        el.classList.remove('whitespace-pre-wrap');
        el.innerHTML = painted.html;
        el._x_ignoreSelf = true;
        Alpine.initTree(el);
        delete el._x_ignoreSelf;
      });
    },

    _latchFrames(mutations) {
      const hasFrame = (node) => node.nodeType === 1 && (node.tagName === 'IFRAME' || node.querySelector('iframe') !== null);
      for (const m of mutations) {
        if (![...m.addedNodes, ...m.removedNodes].some(hasFrame)) continue;
        const rendered = m.target.closest?.('[data-text-block-rendered]');
        if (rendered) rendered._heldFrame = true;
      }
    },

    // ---- Text blocks in edit mode (docs/plans/2026-12-17-note-editing-ux.md, section 1, "Text") ----

    /**
     * Where a text block is in edit mode: `view` (not editing), `deferred` (far from
     * the viewport, no editor yet), `loading` (the editor is being created or
     * measured, its rendering still shows), `held` (a mounted editor would be taller
     * than the rendering, so the rendering stays) or `editor`.
     */
    textStage(id) {
      if (!this.editMode) return 'view';
      const key = String(id);
      if (this.textShown[key]) return 'editor';
      if (this.textHeld[key]) return 'held';
      return this.textWanted[key] ? 'loading' : 'deferred';
    },

    // The rendering of a text block calls this when it is created.
    registerTextRendering(el, blockId) {
      const key = String(blockId);
      el._textBlockId = key;
      textRenderings.set(key, el);
      // The arrow keys cross into a block that has no editor yet through this.
      el._enterFrom = (direction) => this.focusTextEditor(key, direction);
      this._textObserver?.observe(el);
      if (this.editMode) this._wantNearbyText();
    },

    // The editor's wrapper calls this when it is created, parked and measuring.
    registerTextEditorEl(el, blockId) {
      textWrappers.set(String(blockId), el);
      this._parkWidth(String(blockId));
    },

    // The rendering the wrapper shows in place of (its width, in a parked editor).
    _parkWidth(key) {
      const wrapper = textWrappers.get(key);
      const rendering = textRenderings.get(key);
      if (!wrapper || !rendering) return false;
      const width = rendering.getBoundingClientRect().width;
      if (!(width > 0) || Math.abs(width - (wrapper._parkedWidth || 0)) < 0.5) return false;
      wrapper._parkedWidth = width;
      wrapper.style.setProperty('--parked-width', width + 'px');
      return true;
    },

    _wantText(key) {
      if (key && !this.textWanted[key]) this.textWanted[key] = true;
    },

    // Editors are created for the text blocks within 1000px of the viewport; the
    // rest wait for an IntersectionObserver to see them approach, or for something
    // to act on them (engageText).
    _wantNearbyText() {
      const height = window.innerHeight;
      for (const [key, el] of textRenderings) {
        if (!el.isConnected) continue;
        const rect = el.getBoundingClientRect();
        if (!this._textObserver || (rect.bottom >= -1000 && rect.top <= height + 1000)) this._wantText(key);
      }
    },

    _setupTextObserver() {
      if (typeof IntersectionObserver !== 'function') return;
      this._textObserver = new IntersectionObserver((entries) => {
        if (!this.editMode) return;
        for (const entry of entries) if (entry.isIntersecting) this._wantText(entry.target._textBlockId);
      }, { rootMargin: '1000px 0px' });
    },

    // Each rendering's height, just before edit mode turns on. A rendering that is
    // still being replaced (aria-busy) is not measured, and its editor gets no
    // minimum height: that can only lose the no-jump promise for that block.
    _captureViewHeights() {
      const heights = {};
      for (const [key, el] of textRenderings) {
        if (el.isConnected && !el.hasAttribute('aria-busy')) heights[key] = this._renderedHeight(el);
      }
      this._viewHeights = heights;
    },

    // How a rendering looks while it waits for its editor, applied in the effect that
    // paints it. Its content stays in the accessibility tree (a screen reader reads
    // the block), but is display-only, as in an editor, which shows source: what in it
    // can take focus is taken out of the Tab order (frames, whose own content cannot
    // be reached that way, are inert) and a click on a link or an interactive
    // shortcode activates the block instead (onTextRenderingClick). A waiting
    // rendering that is not loading is the block's one tab stop.
    _applyTextStage(el, stage) {
      el.style.display = stage === 'editor' ? 'none' : '';
      const waiting = stage === 'loading' || stage === 'deferred' || stage === 'held';
      if (el._outdated || stage === 'loading') el.setAttribute('aria-busy', 'true');
      else el.removeAttribute('aria-busy');
      for (const node of el.querySelectorAll(WAITING_FOCUSABLE)) {
        if (node.tagName === 'IFRAME') {
          node.inert = waiting;
        } else if (waiting) {
          if (!('_tabBefore' in node)) node._tabBefore = node.getAttribute('tabindex');
          node.setAttribute('tabindex', '-1');
        } else if ('_tabBefore' in node) {
          if (node._tabBefore === null) node.removeAttribute('tabindex');
          else node.setAttribute('tabindex', node._tabBefore);
          delete node._tabBefore;
        }
      }
      const stop = waiting;
      if (stop) {
        el.setAttribute('tabindex', '0');
        el.setAttribute('role', 'group');
        el.setAttribute('aria-label', 'Text block ' + (this._textBlockIndex(el._textBlockId) + 1));
        el._stageAttrs = true;
      } else if (el._stageAttrs) {
        el.removeAttribute('tabindex');
        el.removeAttribute('role');
        el.removeAttribute('aria-label');
        el._stageAttrs = false;
      }
    },

    // A click inside a waiting rendering never reaches what it landed on: a link is
    // not followed and a shortcode's button does nothing. It activates the block, the
    // way a click on the rendering does, mapped to where it landed.
    onTextRenderingClick(event, block) {
      if (!this.editMode || event.target === event.currentTarget) return;
      const stage = this.textStage(block.id);
      if (stage !== 'deferred' && stage !== 'held' && stage !== 'loading') return;
      // Anything else bubbles to the card, whose click handler does the same.
      if (!event.target.closest?.(NO_ACTIVATE)) return;
      event.preventDefault();
      event.stopPropagation();
      const card = event.currentTarget.closest('.block-card');
      this.onBlockClick({ target: event.currentTarget, currentTarget: card, clientX: event.clientX, clientY: event.clientY }, block);
    },

    // The same for a middle click, which would open a link in a new tab.
    onTextRenderingAuxClick(event) {
      if (!this.editMode || event.target === event.currentTarget) return;
      if (event.target.closest?.('a[href]') && event.currentTarget.getAttribute('role') === 'group') event.preventDefault();
    },

    // Focus reached something inside a waiting rendering (a widget that arrived after
    // the stage was applied): the block's editor takes over, as it does for the rendering.
    onTextRenderingFocusIn(event, block) {
      if (event.target === event.currentTarget || !this.editMode) return;
      if (event.currentTarget._pressed) return;
      const stage = this.textStage(block.id);
      if (stage === 'deferred' || stage === 'held' || stage === 'loading') this.focusTextEditor(block.id, 'down');
    },

    // The height the block takes while its rendering shows: the block's own box, so
    // the margin of the rendering's last element (an `li` at the end of a list)
    // that collapses through the rendering is counted.
    _renderedHeight(el) {
      return (el.closest('.block-text') || el).getBoundingClientRect().height;
    },

    _textBlockIndex(key) {
      return this.blocks.findIndex((b) => String(b.id) === String(key));
    },

    _blockText(key) {
      return this.blocks.find((b) => String(b.id) === String(key))?.content?.text ?? '';
    },

    // A deferred or held rendering took focus (Tab): its editor takes over, caret at
    // the start.
    onTextRenderingFocus(event, block) {
      if (event.target !== event.currentTarget || !this.editMode) return;
      // Pressing the rendering focuses it first; the click that follows maps where it
      // landed, so a press is not a keyboard arrival.
      if (event.target._pressed) {
        event.target._pressed = false;
        return;
      }
      const stage = this.textStage(block.id);
      if (stage === 'deferred' || stage === 'held' || stage === 'loading') this.focusTextEditor(block.id, 'down');
    },

    onTextRenderingPress(event) {
      event.currentTarget._pressed = true;
    },

    // The compact editor of a text block has mounted (its CodeMirror view exists), in
    // the parked wrapper. If the user already engaged the block (clicked it during
    // the load), it is shown at once; otherwise it is measured first.
    textEditorMounted(blockId, component, { engaged = false } = {}) {
      const key = String(blockId);
      textEditors.set(key, component);
      if (engaged) {
        this._showText(key);
        return;
      }
      this._decideText(key);
    },

    // Lay the parked editor out (fonts loaded, CodeMirror's first measure run, spacing
    // built) and compare it with the rendering: at most 4px taller replaces the
    // rendering in one frame, anything taller is held.
    async _decideText(key) {
      const component = textEditors.get(key);
      const frame = () => new Promise((resolve) => raf(resolve));
      try {
        await document.fonts?.ready;
        component?.remeasure?.();
        await frame();
        component?.view?.requestMeasure();
        await frame();
      } catch (err) { /* measure what is there */ }
      if (!this.editMode || textEditors.get(key) !== component || !component?.view || this.textShown[key]) return;
      const wrapper = textWrappers.get(key);
      const rendering = textRenderings.get(key);
      if (!wrapper || !rendering) return;
      const need = wrapper.getBoundingClientRect().height;
      const have = this._viewHeights[key] ?? this._renderedHeight(rendering);
      if (this._blockText(key).trim() === '' || need <= have + 4) this._showText(key);
      else this.textHeld[key] = true;
    },

    _showText(key) {
      this.textHeld[key] = false;
      this.textShown[key] = true;
      this._applyViewHeight(key);
      this.$nextTick(() => {
        textEditors.get(key)?.view?.requestMeasure();
        this._syncTextCaption(key);
        raf(() => this._reanchorEntry());
      });
    },

    // The editor is as tall as the rendering it replaced while it has focus, so the
    // blocks below do not move.
    _applyViewHeight(key) {
      const wrapper = textWrappers.get(key);
      const height = this._viewHeights[key];
      if (wrapper) wrapper.style.minHeight = height > 0 ? height + 'px' : '';
    },

    // Typing: the caption under a short source in a tall kept box.
    textChanged(blockId) {
      this._syncTextCaption(String(blockId));
    },

    _syncTextCaption(key) {
      const wrapper = textWrappers.get(key);
      const view = textEditors.get(key)?.view;
      const caption = wrapper?.querySelector('[data-text-caption]');
      if (!caption || !view) return;
      const min = parseFloat(wrapper.style.minHeight) || 0;
      caption.hidden = !(min - view.contentDOM.getBoundingClientRect().height > 48);
    },

    // Focus left the block: the kept height goes if the text is now more than a line
    // shorter than it. Never while typing, so nothing shrinks under the user.
    releaseTextHeight(blockId) {
      const key = String(blockId);
      const wrapper = textWrappers.get(key);
      const view = textEditors.get(key)?.view;
      if (!wrapper || !view) return;
      const min = parseFloat(wrapper.style.minHeight) || 0;
      if (min - view.contentDOM.getBoundingClientRect().height > 28) {
        wrapper.style.minHeight = '';
        const caption = wrapper.querySelector('[data-text-caption]');
        if (caption) caption.hidden = true;
      }
    },

    // The width of a parked editor follows its rendering; a held block that fits at a
    // new width is swapped in then (a resize moves things anyway).
    _remeasureParked(body) {
      const key = body.closest('.block-card')?.dataset.blockId;
      const wrapper = key ? textWrappers.get(key) : null;
      if (!wrapper || !wrapper.classList.contains('is-parked')) return;
      if (!this._parkWidth(key)) return;
      const rendering = textRenderings.get(key);
      if (rendering && !rendering.hasAttribute('aria-busy')) this._viewHeights[key] = this._renderedHeight(rendering);
      if (this.textHeld[key]) this._decideText(key);
    },

    /**
     * Make a text block's editor the thing on screen and return its component (null
     * while CodeMirror is still loading: today's plain textarea stands in until it
     * arrives, so typing, IME and paste work natively). A click is mapped from the
     * rendering to the source. Used by every path that acts on a block: a click, Tab,
     * the arrow keys crossing into it, the block menu.
     */
    async engageText(blockId, { event = null } = {}) {
      const key = String(blockId);
      if (!this.editMode) return null;
      let stage = this.textStage(key);
      if (stage === 'editor') return textEditors.get(key) || null;
      const rendering = textRenderings.get(key);
      const probe = event && rendering ? this._probeClick(rendering, event) : null;
      if (stage === 'deferred') {
        this.textWanted[key] = true;
        await this.$nextTick();
      }
      if (!textWrappers.get(key)) await this.$nextTick();
      const wrapper = textWrappers.get(key);
      const component = textEditors.get(key);
      if (!wrapper) return null;
      stage = this.textStage(key);
      const wasHeld = stage === 'held';
      if (component?.view) {
        this.textHeld[key] = false;
        this.textShown[key] = true;
        if (!wasHeld) this._applyViewHeight(key);
        await this.$nextTick();
        component.view.requestMeasure();
        const at = probe ? await this._sourceOffset(component.view, probe) : 0;
        component.view.dispatch({ selection: { anchor: at } });
        component.view.focus();
        this._holdClickedLine(component.view, at, probe);
        this._syncTextCaption(key);
        return component;
      }
      this.textShown[key] = true;
      this._applyViewHeight(key);
      const source = wrapper.querySelector('textarea');
      if (source) {
        source.hidden = false;
        await this.$nextTick();
        // The editor may have mounted during that tick, after the source's focus was
        // last looked at: it then takes the focus itself, not a textarea it replaced.
        const late = textEditors.get(key);
        if (late?.view) {
          late.view.focus();
          return late;
        }
        source.focus();
        source.setSelectionRange(0, 0);
      }
      return null;
    },

    // Focus a text block's editor with the caret at its start (`down`: arriving from
    // above) or end (`up`), mounting it first if it is deferred or held.
    async focusTextEditor(blockId, direction = 'down') {
      const key = String(blockId);
      const component = await this.engageText(key);
      if (component?.view) {
        component._enterFrom(direction);
        return true;
      }
      const source = textWrappers.get(key)?.querySelector('textarea');
      if (!source) return false;
      source.hidden = false;
      source.focus();
      const at = direction === 'down' ? 0 : source.value.length;
      source.setSelectionRange(at, at);
      return true;
    },

    // A formatting button of the text block's toolbar: the editor's own command, then
    // focus back in the editor.
    formatText(blockId, action) {
      const key = String(blockId);
      const component = textEditors.get(key);
      if (!component?.view || this.textStage(key) !== 'editor') return;
      component[action]();
      component.view.focus();
    },

    // A click in the empty part of an editor's kept height puts the caret at its end.
    textWrapperClick(event, blockId) {
      if (event.target === event.currentTarget) this.focusTextEditor(blockId, 'up');
    },

    // Escape in an editor goes to its block's handle.
    escapeToHandle(blockId) {
      const handle = this._blockCard(blockId)?.querySelector('[data-block-control="menu"]');
      if (!handle) return false;
      handle.focus();
      return true;
    },

    // ---- The block toolbar (docs/plans/2026-12-17-note-editing-ux.md, section 1) ----

    /** The block the toolbar acts on: the current text or heading block while it holds focus (or its toolbar does). */
    toolbarBlockId() {
      if (!this.editMode || this.currentBlockId === null) return null;
      const block = this.blocks.find((b) => String(b.id) === String(this.currentBlockId));
      if (!block || (block.type !== 'text' && block.type !== 'heading')) return null;
      return this.isBlockActive(block) ? String(block.id) : null;
    },

    toolbarBlock() {
      const id = this.toolbarBlockId();
      return id === null ? null : this.blocks.find((b) => String(b.id) === id) || null;
    },

    toolbarKind() {
      return this.toolbarBlock()?.type ?? null;
    },

    toolbarBlockNumber() {
      const id = this.toolbarBlockId();
      return this.blocks.findIndex((b) => String(b.id) === id) + 1;
    },

    // On its block's card, unless it is docked in the bar.
    toolbarFloatsOn(block) {
      return !this.toolbarDocked && this.toolbarBlockId() === String(block.id);
    },

    // Dimmed (aria-disabled, never disabled) while the block's editor is still loading.
    toolbarReady() {
      return this.textStage(this.toolbarBlockId() ?? '') === 'editor';
    },

    // The text toolbar's buttons run the current text block's own editor command.
    formatCurrent(action) {
      if (!this.toolbarReady()) return;
      this.formatText(this.toolbarBlockId(), action);
    },

    toolbarTabindex(i) {
      return i === this.toolbarIndex ? 0 : -1;
    },

    toolbarFocusin(event) {
      const buttons = [...event.currentTarget.querySelectorAll('button')];
      const at = buttons.indexOf(event.target.closest('button'));
      if (at >= 0) this.toolbarIndex = at;
      // A toolbar that scrolls sideways (narrow screens) shows the focused button,
      // without scrolling the page.
      const box = event.target.closest('[data-note-bar-toolbar], [data-block-context-toolbar]');
      if (!box || at < 0) return;
      const b = buttons[at].getBoundingClientRect();
      const c = box.getBoundingClientRect();
      if (b.left < c.left) box.scrollLeft -= c.left - b.left;
      else if (b.right > c.right) box.scrollLeft += b.right - c.right;
    },

    // Roving tabindex: arrows move and wrap, Home and End jump, Escape goes back to the block.
    toolbarKeydown(event) {
      if (event.defaultPrevented || event.isComposing) return;
      const buttons = [...event.currentTarget.querySelectorAll('button')];
      const at = buttons.indexOf(document.activeElement);
      let to = null;
      switch (event.key) {
        case 'ArrowRight': to = (at + 1) % buttons.length; break;
        case 'ArrowLeft': to = (at - 1 + buttons.length) % buttons.length; break;
        case 'Home': to = 0; break;
        case 'End': to = buttons.length - 1; break;
        case 'Escape': event.preventDefault(); event.stopPropagation(); this.returnFromToolbar(); return;
        default: return;
      }
      event.preventDefault();
      this.toolbarIndex = to;
      buttons[to]?.focus({ preventScroll: true });
    },

    toolbarHeadingLevel() {
      const block = this.toolbarBlock();
      return block?.type === 'heading' ? this.headingLevelOf(block) : 0;
    },

    setToolbarHeadingLevel(level) {
      const id = this.toolbarBlockId();
      if (id === null || this.toolbarKind() !== 'heading') return;
      this.requestHeadingLevel(id, level);
      this.announce(`Heading level ${level}`);
    },

    // The APG radio group: arrows move focus and select, wrapping at the ends.
    levelToolbarKeydown(event) {
      if (event.defaultPrevented || event.isComposing) return;
      if (event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        this.returnFromToolbar();
        return;
      }
      const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[event.key];
      if (!step) return;
      event.preventDefault();
      const next = ((this.toolbarHeadingLevel() - 1 + step + 6) % 6) + 1;
      this.setToolbarHeadingLevel(next);
      // The radios exist already, so focus moves now: a later Escape must win.
      event.currentTarget.querySelector(`[data-level="${next}"]`)?.focus({ preventScroll: true });
    },

    /** Alt+F10 and the menu item: focus goes to the toolbar's roving stop, first button for text. */
    focusToolbar(blockId) {
      this._enterBlock(blockId);
      this.toolbarIndex = 0;
      const go = (tries) => {
        const bar = this._root?.querySelector('[data-note-context-toolbar]');
        const el = bar?.querySelector('[tabindex="0"]');
        // The docked toolbar is always on screen: focusing it must not scroll the page.
        if (el) el.focus({ preventScroll: !!el.closest('[data-note-bar-toolbar]') });
        else if (tries > 0) setTimeout(() => go(tries - 1), 20);
      };
      this.$nextTick(() => go(10));
    },

    // Escape in the toolbar: back to the block's editor or field, caret where it was.
    returnFromToolbar() {
      const id = this.toolbarBlockId() ?? this.currentBlockId;
      if (id === null) return;
      const key = String(id);
      const view = textEditors.get(key)?.view;
      if (view) view.focus();
      else if (this.blocks.find((b) => String(b.id) === key)?.type === 'text') this.focusTextEditor(key, 'down');
      else this._blockCard(key)?.querySelector('[data-block-input]')?.focus();
    },

    menuFocusToolbar(block) {
      this.closeBlockMenu(false);
      const key = String(block.id);
      // The block becomes current, with its editor focused if focus was elsewhere.
      if (!textEditors.get(key)?.view) this.focusTextEditor(key, 'down');
      this.focusToolbar(key);
    },

    /**
     * Docking: an IntersectionObserver on the current block's zero-height
     * sentinel (its top edge) says when the toolbar's slot, the 24px above that
     * edge, is hidden under the sticky bar. Then the same toolbar renders in the
     * bar. The swap is applied only while focus is not inside the toolbar, so a
     * keyboard user's focus never disappears, and again when focus leaves it.
     */
    _setupToolbarDock() {
      this._dockWanted = false;
      this.$watch(() => this.toolbarBlockId(), (id) => this._observeToolbarBlock(id));
      this.$watch('editMode', () => this._observeToolbarBlock(this.toolbarBlockId()));
      this._root.addEventListener('focusout', (event) => {
        if (!event.target.closest?.('[data-note-context-toolbar]')) return;
        if (event.relatedTarget?.closest?.('[data-note-context-toolbar]')) return;
        requestAnimationFrame(() => this._applyDock());
      });
      this._onDockResize = () => this._observeToolbarBlock(this.toolbarBlockId());
      window.addEventListener('resize', this._onDockResize);
    },

    _observeToolbarBlock(id) {
      this._dockObserver?.disconnect();
      this._dockObserver = null;
      this._dockObserved = id;
      if (id === null || typeof IntersectionObserver !== 'function') {
        this._dockWanted = false;
        this._applyDock();
        return;
      }
      this.$nextTick(() => {
        const sentinel = this._blockCard(id)?.querySelector('[data-block-sentinel]');
        if (!sentinel || this._dockObserved !== id) return;
        const style = document.documentElement.style;
        const barBottom = (parseFloat(style.getPropertyValue('--note-bar-top')) || 36) + (parseFloat(style.getPropertyValue('--note-bar-height')) || 44);
        // The toolbar sits in the 24px above the edge, so it is hidden as soon as
        // that much of the block is still above the bar's bottom.
        this._dockObserver = new IntersectionObserver((entries) => {
          const entry = entries[entries.length - 1];
          this._dockWanted = !entry.isIntersecting && entry.boundingClientRect.bottom < (entry.rootBounds?.top ?? 0);
          this._applyDock();
        }, { rootMargin: `-${Math.ceil(barBottom + 24)}px 0px 0px 0px` });
        this._dockObserver.observe(sentinel);
      });
    },

    _applyDock() {
      if (document.activeElement?.closest?.('[data-note-context-toolbar]')) return;
      this.toolbarDocked = this._dockWanted && this.toolbarBlockId() !== null;
    },

    crossFromEditor(view, direction) {
      return this.crossBlockEdge(view.contentDOM, direction);
    },

    // What a click on a rendering says about the source: which top-level element it
    // landed in, the rendered characters before it and where its line sits on screen.
    _probeClick(rendering, event) {
      const kids = [...rendering.children];
      let node = null;
      let offset = 0;
      try {
        if (document.caretPositionFromPoint) {
          const pos = document.caretPositionFromPoint(event.clientX, event.clientY);
          node = pos?.offsetNode ?? null;
          offset = pos?.offset ?? 0;
        } else if (document.caretRangeFromPoint) {
          const range = document.caretRangeFromPoint(event.clientX, event.clientY);
          node = range?.startContainer ?? null;
          offset = range?.startOffset ?? 0;
        }
      } catch (err) { /* no caret information */ }
      let index = -1;
      if (node && rendering.contains(node)) {
        let at = node.nodeType === 1 ? node : node.parentNode;
        while (at && at.parentNode !== rendering) at = at.parentNode;
        index = kids.indexOf(at);
      }
      if (index < 0) {
        index = kids.findIndex((kid) => {
          const rect = kid.getBoundingClientRect();
          return event.clientY >= rect.top && event.clientY <= rect.bottom;
        });
      }
      let before = '';
      let y = event.clientY;
      if (node && node.nodeType === 3) {
        before = node.data.slice(Math.max(0, offset - 12), offset);
        try {
          const range = document.createRange();
          range.setStart(node, Math.min(offset, node.data.length));
          range.setEnd(node, Math.min(offset, node.data.length));
          const rects = range.getClientRects();
          const rect = rects.length ? rects[0] : null;
          if (rect && rect.height > 0) y = (rect.top + rect.bottom) / 2;
        } catch (err) { /* the click's own y */ }
      }
      return { index, count: kids.length, before, y };
    },

    // The source offset a click maps to: the matching top-level node of the markdown
    // syntax tree, then the first place in its source where the rendered characters
    // before the click appear. Counts of elements and nodes that differ (raw HTML,
    // shortcodes that render several elements) fall back to the start of the block.
    async _sourceOffset(view, probe) {
      const { syntaxTree } = await import('@codemirror/language');
      const nodes = [];
      for (let node = syntaxTree(view.state).topNode.firstChild; node; node = node.nextSibling) {
        if (node.name !== 'LinkReference') nodes.push(node);
      }
      if (probe.index < 0 || nodes.length !== probe.count) return 0;
      const node = nodes[probe.index];
      const source = view.state.doc.sliceString(node.from, node.to);
      // The rendered text omits marks the source shows, so a shorter tail is tried
      // when the whole of it is not found.
      for (const size of [probe.before.length, 8, 5, 3]) {
        const tail = probe.before.slice(-size);
        if (tail.length < 3 || tail.length > probe.before.length) continue;
        const i = source.indexOf(tail);
        if (i >= 0) return node.from + i + tail.length;
      }
      return node.from;
    },

    // After the editor replaced the rendering the clicked line stays where the user
    // pointed: the page scrolls by what the block grew above it.
    _holdClickedLine(view, at, probe) {
      if (!probe || typeof window.scrollBy !== 'function') return;
      // CodeMirror settles its line heights over the next frames, so the hold is
      // applied again until it has.
      const hold = (left) => {
        if (!view.dom.isConnected) return;
        const coords = view.coordsAtPos(at);
        if (coords) {
          const delta = (coords.top + coords.bottom) / 2 - probe.y;
          if (Math.abs(delta) > 0.5) window.scrollBy({ top: delta, left: 0, behavior: 'instant' });
        }
        if (left > 0) raf(() => hold(left - 1));
      };
      hold(3);
    },

    // Entering edit mode holds the block the viewport is anchored on where it is on
    // screen while the blocks around it settle (an editor swapping in a few px
    // different from its rendering). It stops at the user's first input.
    _startEntryHold(anchorKey) {
      this._cancelEntryHold?.();
      const card = anchorKey !== null && anchorKey !== undefined ? this._blockCard(anchorKey) : null;
      if (!card) return;
      this._entryHold = { card, top: card.getBoundingClientRect().top, scrollY: window.scrollY };
      const events = ['wheel', 'touchstart', 'keydown', 'pointerdown'];
      // A scroll the hold did not make (the scrollbar, a script) is the user's.
      const onScroll = () => {
        if (this._entryHold && Math.abs(window.scrollY - this._entryHold.scrollY) > 2) cancel();
      };
      const cancel = () => {
        this._entryHold = null;
        clearTimeout(timer);
        for (const type of events) document.removeEventListener(type, cancel, true);
        window.removeEventListener('scroll', onScroll);
        this._cancelEntryHold = null;
      };
      const timer = setTimeout(cancel, 4000);
      for (const type of events) document.addEventListener(type, cancel, { capture: true, passive: true });
      window.addEventListener('scroll', onScroll, { passive: true });
      this._cancelEntryHold = cancel;
    },

    _reanchorEntry() {
      const hold = this._entryHold;
      if (!hold || !hold.card.isConnected || typeof window.scrollBy !== 'function') return;
      const delta = hold.card.getBoundingClientRect().top - hold.top;
      if (Math.abs(delta) > 0.5) {
        window.scrollBy({ top: delta, left: 0, behavior: 'instant' });
        hold.scrollY = window.scrollY;
      }
    },

    _resetTextBlocks() {
      this._cancelEntryHold?.();
      this.textWanted = {};
      this.textShown = {};
      this.textHeld = {};
      this._viewHeights = {};
      textEditors.clear();
      textWrappers.clear();
    },

    _forgetText(blockId) {
      const key = String(blockId);
      textEditors.delete(key);
      textWrappers.delete(key);
      textRenderings.delete(key);
      delete this.textWanted[key];
      delete this.textShown[key];
      delete this.textHeld[key];
    },

    _renderedEl(id) {
      return this._root?.querySelector(`[data-block-id="${id}"] [data-text-block-rendered]`) || null;
    },

    _track(promise) {
      this._inFlight.add(promise);
      const done = () => this._inFlight.delete(promise);
      promise.then(done, done);
      return promise;
    },

    _bumpRevision(blockId) {
      this._revisions[blockId] = (this._revisions[blockId] || 0) + 1;
    },

    // Per-block save state. `seq` counts queued saves (a queued save that is
    // no longer the newest skips sending); `editSeq` counts local edits (a
    // response is applied only if no edit was made after its content). Both
    // are counters, not `latest !== content`: this state sits behind Alpine's
    // reactive proxy, so a stored object reads back as a proxy and never
    // compares equal to the raw one.
    _saveState(blockId) {
      if (!this._saves[blockId]) {
        this._saves[blockId] = {
          timer: null, timerContent: null, timerEditSeq: 0,
          chain: Promise.resolve(), seq: 0, editSeq: 0, sentEditSeq: 0, deleted: false,
        };
      }
      return this._saves[blockId];
    },

    // Record a local edit and return its edit sequence number.
    _recordEdit(blockId, content) {
      const save = this._saveState(blockId);
      this._bumpRevision(blockId);
      this._pendingUpdates[blockId] = content;
      const seq = ++save.editSeq;
      this._markEdit();
      // A restorable offer made at load is about text this edit now supersedes:
      // from here it can only be copied or dismissed.
      if (this.drafts[blockId] && !this.drafts[blockId].stale) this.drafts[blockId].stale = true;
      this._noteDraft(blockId);
      this._syncStatus(blockId);
      return seq;
    },

    _flushSaveTimers() {
      for (const [blockId, save] of Object.entries(this._saves)) {
        if (!save.timer || save.deleted) continue;
        clearTimeout(save.timer);
        save.timer = null;
        this._enqueueSave(Number(blockId), save.timerContent, save.timerEditSeq).catch(() => {});
      }
    },

    // Queue a PUT behind this block's in-flight one. A save superseded while
    // it waits resolves without sending; the newer one carries its text.
    _enqueueSave(blockId, content, editSeq) {
      const save = this._saveState(blockId);
      const seq = ++save.seq;
      // A retry waiting out a failure gives way to this newer save.
      this._wakeRetry('c:' + blockId, 'superseded');
      const run = save.chain.catch(() => {}).then(() => {
        if (save.seq !== seq || save.deleted) return;
        save.sentEditSeq = Math.max(save.sentEditSeq, editSeq);
        return this._doUpdateBlockContent(blockId, content, save, editSeq);
      });
      save.chain = run;
      return this._track(run);
    },

    // Announce a status message to screen readers via the polite live region.
    // Every message goes through one queue that spaces them 150ms apart (clear,
    // then set the next), so a move followed by another message reads both
    // instead of the second replacing the first. Clearing first also makes an
    // identical consecutive message announce again (a polite region ignores a
    // no-op write of the same text).
    announce(msg) {
      this._announceQueue.push(msg);
      if (this._announceTimer === null) this._drainAnnouncements();
    },

    _drainAnnouncements() {
      const msg = this._announceQueue.shift();
      // Not this.$refs alone: a save started from a block's own x-data runs with
      // that component's $refs, which has no liveRegion.
      const liveRegion = this._root?.querySelector?.('[data-live-region]') || (this.$refs && this.$refs.liveRegion);
      if (msg === undefined || !liveRegion) {
        this._announceTimer = null;
        return;
      }
      liveRegion.textContent = '';
      this.$nextTick(() => { liveRegion.textContent = msg; });
      this._announceTimer = setTimeout(() => this._drainAnnouncements(), 150);
    },

    // Move keyboard focus to the first enabled control of a block after the list
    // is re-rendered, so keyboard users are not dropped to <body> on reorder/add.
    focusBlockControls(blockId) {
      // this._root, not this.$el — see the note in init(). $el here is whichever
      // block control was clicked, and a control contains no [data-block-id].
      // The handle is the card's first control; the menu's items follow it.
      this._focusSoon(() => this._blockCard(blockId)?.querySelector('[data-block-control="menu"]'));
    },

    // Focus an element that a re-render is about to put back. The list hides
    // itself while it reloads (`loading`) and the keyed reorder moves the card's
    // node, so the element may still be undisplayed on the next tick: retry for
    // up to half a second until focus takes.
    // Retries while the list re-renders, but never takes focus back from
    // somewhere the user (or other code) put it in the meantime: a retry only
    // acts while focus is still where it was when the request was made, or
    // has fallen to <body> because the focused element was re-rendered away.
    _focusSoon(getEl, tries = 20, from = document.activeElement) {
      this.$nextTick(() => {
        const active = document.activeElement;
        const lost = !active || active === document.body;
        if (active !== from && !lost) return;
        const el = getEl();
        el?.focus({ preventScroll: true });
        if (el && document.activeElement !== el && tries > 0) {
          const now = document.activeElement;
          setTimeout(() => this._focusSoon(getEl, tries - 1, now), 25);
        }
      });
    },

    // The Shortcuts panel hangs under the sticky bar, so scrolling the page
    // cannot bring its end into view: cap it at the viewport, measured from
    // where it actually starts (the bar is lower until it sticks), and it
    // scrolls itself. Measured a frame later, once x-show has drawn it.
    fitShortcuts(el, tries = 2) {
      requestAnimationFrame(() => {
        if (!this.shortcutsOpen) return;
        const top = el.getBoundingClientRect().top;
        if (!el.getClientRects().length) {
          if (tries > 0) this.fitShortcuts(el, tries - 1);
          return;
        }
        el.style.maxHeight = `${Math.max(96, window.innerHeight - top - 8)}px`;
      });
    },

    /**
     * The failed-save status in the bar is a button: it takes the user to the first
     * block (in document order) that did not save, on its Retry, or on the block's
     * own editor when the failure has no Retry (a bar notice for a block whose
     * error line is not drawn).
     */
    focusFirstFailedBlock() {
      const block = this.blocks.find((b) => this.saveStatus[b.id] === 'error')
        || this.blocks.find((b) => [...this._failedSaves].some((id) => String(id) === String(b.id)));
      if (!block) return;
      const card = this._blockCard(block.id);
      const retry = card?.querySelector('[data-block-save-retry]');
      if (retry) {
        retry.scrollIntoView({ block: 'center' });
        retry.focus({ preventScroll: true });
        return;
      }
      card?.scrollIntoView({ block: 'center' });
      this._focusBlockEdge(block.id, 'down');
    },

    // ---- The block handle and its action menu (docs/plans/2026-12-17-note-editing-ux.md, section 3) ----

    blockOptionsLabel(block, index) {
      return `Actions for block ${index + 1}, ${this.getBlockTypeLabel(block.type)}`;
    },

    isBlockActive(block) {
      const is = (id) => id !== null && id !== undefined && String(id) === String(block.id);
      return is(this.focusBlockId) || is(this.popupBlockId) || is(this.pickerBlockId);
    },

    // Drawn in full on the active block, on the hovered one, and on every block
    // with "Always show block handles"; otherwise clip-hidden but still focusable.
    isHandleShown(block) {
      return this.handlesAlways || this.isBlockActive(block) || String(this.hoverBlockId) === String(block.id);
    },

    // One tab stop for all handles: the owner's. A block with nothing of its own
    // to focus (a divider) keeps its handle tabbable, so Tab still lands on it.
    handleTabindex(block) {
      if (block.type === 'divider') return 0;
      const known = this.blocks.some((b) => String(b.id) === String(this.handleOwnerId));
      const owner = known ? this.handleOwnerId : this.blocks[0]?.id;
      return String(owner) === String(block.id) ? 0 : -1;
    },

    _blockCard(blockId) {
      return this._root?.querySelector(`.block-card[data-block-id="${blockId}"]`) || null;
    },

    _menuItems(blockId) {
      return [...(this._blockCard(blockId)?.querySelectorAll('[role="menuitem"], [role="menuitemradio"]') || [])];
    },

    // Opens the block's menu with focus on its first (or last) item.
    // `where` is 'first', 'last' or 'level' (the checked heading level). `from` is
    // where focus returns on close when it was not the handle (Shift+F10 in a field).
    openBlockMenu(blockId, where = 'first', from = null) {
      this.popupBlockId = blockId;
      this._menuFrom = from;
      this.$nextTick(() => {
        const items = this._menuItems(blockId);
        let item = where === 'last' ? items[items.length - 1] : items[0];
        if (where === 'level') item = items.find((el) => el.getAttribute('aria-checked') === 'true') || items.find((el) => el.dataset.blockControl?.startsWith('heading-level')) || item;
        this._placeBlockMenu(blockId);
        this._focusMenuItem(item);
      });
    },

    // The menu drops below its handle; where that side lacks room and the other has
    // more, it opens above, as the picker does. Only on open: the menu closes on a
    // scroll-away of focus, and a moved page reopens it.
    _placeBlockMenu(blockId) {
      const card = this._blockCard(blockId);
      const popup = card?.querySelector('.block-menu-popup');
      const handle = card?.querySelector('[data-block-control="menu"]');
      if (!popup || !handle) return;
      popup.style.removeProperty('top');
      delete popup.dataset.placement;
      const height = popup.offsetHeight;
      const rect = handle.getBoundingClientRect();
      const bar = document.querySelector('.note-mode-bar')?.getBoundingClientRect();
      const roomBelow = window.innerHeight - rect.bottom;
      const roomAbove = rect.top - Math.max(0, bar?.bottom ?? 0);
      const fitsBelow = roomBelow >= height + 8;
      const fitsAbove = roomAbove >= height + 8;
      if (fitsBelow || !(fitsAbove || roomAbove > roomBelow)) return;
      popup.dataset.placement = 'above';
      popup.style.top = -(height + 4) + 'px';
    },

    // Focus an item and keep it on screen: the page's scroll padding clears the sticky bar.
    _focusMenuItem(item) {
      if (!item) return;
      item.focus({ preventScroll: true });
      item.scrollIntoView?.({ block: 'nearest' });
    },

    closeBlockMenu(restoreFocus = true) {
      const id = this.popupBlockId;
      if (id === null) return;
      if (restoreFocus) {
        const from = this._menuFrom?.isConnected ? this._menuFrom : null;
        (from || this._blockCard(id)?.querySelector('[data-block-control="menu"]'))?.focus({ preventScroll: true });
      }
      this._menuFrom = null;
      this.popupBlockId = null;
    },

    toggleBlockMenu(blockId) {
      if (this.popupBlockId !== null && String(this.popupBlockId) === String(blockId)) this.closeBlockMenu(true);
      else this.openBlockMenu(blockId, 'first');
    },

    // The handle is an APG menu button: Enter and Space (a click) open it, so do
    // ArrowDown (first item), ArrowUp (last item), Shift+F10 and the context-menu key.
    blockHandleKeydown(event, block) {
      if (event.defaultPrevented || event.isComposing) return;
      // Alt+Arrow is the move chord (_setupBlockKeys), not "open the menu".
      if (event.altKey && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) return;
      let where = null;
      if (event.key === 'ArrowDown') where = 'first';
      else if (event.key === 'ArrowUp') where = 'last';
      else if (event.key === 'ContextMenu' || (event.key === 'F10' && event.shiftKey)) where = 'first';
      if (!where) return;
      event.preventDefault();
      this.openBlockMenu(block.id, where);
    },

    blockMenuKeydown(event, block) {
      const items = this._menuItems(block.id);
      const at = items.indexOf(document.activeElement);
      const focusAt = (i) => this._focusMenuItem(items[(i + items.length) % items.length]);
      switch (event.key) {
        case 'ArrowDown': event.preventDefault(); focusAt(at + 1); break;
        case 'ArrowUp': event.preventDefault(); focusAt(at - 1); break;
        case 'Home': event.preventDefault(); focusAt(0); break;
        case 'End': event.preventDefault(); focusAt(items.length - 1); break;
        case 'Escape': event.preventDefault(); this.closeBlockMenu(true); break;
        // Focus goes back to the handle before the browser moves it, so Tab
        // continues from the handle (into the block) and Shift+Tab backwards.
        case 'Tab': this.closeBlockMenu(true); break;
        default: break;
      }
    },

    // A move leaves the menu open, focus on the item that was activated.
    menuMove(block, direction, index) {
      this._moveRestore = null;
      const edge = direction === 'up' ? index === 0 : index === this.blocks.length - 1;
      if (edge) return; // aria-disabled: focusable, announced as dimmed, does nothing
      return this.moveBlock(block.id, direction);
    },

    async menuDelete(block) {
      // Focus goes back to the handle first, so the dialog (and a cancel) return there.
      this.closeBlockMenu(true);
      if (await this.$store.confirmDialog.ask(await this.deletePrompt(block))) this.deleteBlock(block.id);
    },

    // "Edit block": a widget is activated, and focus goes into its edit UI. Text,
    // heading and to-do blocks are editors already, so focus goes to their content.
    menuEditBlock(block) {
      this.closeBlockMenu(false);
      if (this.isWidgetBlock(block)) {
        this.activateBlock(block.id, { focus: true });
        return;
      }
      if (block.type === 'text') {
        this.focusTextEditor(block.id, 'down');
        return;
      }
      const card = this._blockCard(block.id);
      const body = card?.querySelector('.block-body');
      // The block's own input first (a heading's text, not its level select), then
      // whatever else in it takes focus.
      const target = ['[data-block-input]', '[data-markdown-editor] .cm-content', 'textarea', 'input:not([type="checkbox"])', 'select', 'button', '[tabindex="0"]']
        .map((selector) => body?.querySelector(selector))
        .find(Boolean);
      (target || card?.querySelector('[data-block-control="menu"]'))?.focus();
    },

    // ---- Widget blocks show their view until they are worked on (plan section 1) ----

    isWidgetBlock(block) {
      if (!block) return false;
      if (WIDGET_TYPES.has(block.type)) return true;
      return block.type.startsWith('plugin:') && this.blockTypes.some((bt) => bt.type === block.type);
    },

    // A plugin block's edit UI is server-rendered HTML whose drafts live in its DOM
    // and an app block's editor holds unsaved code, with no signal the editor can
    // read: once activated they stay until Done.
    _isStickyWidget(block) {
      return block.type === 'app' || block.type.startsWith('plugin:');
    },

    /**
     * True while a widget's edit UI is showing. Only the widget closures read it
     * (gallery, references, table, calendar, plugin and the app's isEditing); the
     * editor's own `editMode` keeps its meaning for every method that reads it.
     */
    blockEditing(id) {
      return this.editMode && this.editingBlocks.has(String(id));
    },

    blockEditText(block) {
      return 'Edit ' + this.getBlockTypeLabel(block.type).toLowerCase();
    },

    blockEditLabel(block, index) {
      return this.blockEditText(block) + ' block ' + (index + 1);
    },

    /**
     * Start working on a widget: its edit UI shows, it becomes the current block and
     * any other widget leaves. The widget's top holds its place on screen while the
     * layout around it changes. `focus` moves focus into the edit UI (the keyboard
     * routes: the Edit button, the menu item); a click leaves focus where it landed.
     */
    activateBlock(blockId, { focus = false } = {}) {
      const block = this.blocks.find((b) => String(b.id) === String(blockId));
      if (!this.editMode || !this.isWidgetBlock(block)) return false;
      const key = String(block.id);
      const card = this._blockCard(key);
      const before = card?.getBoundingClientRect().top;
      this.editingBlocks.add(key);
      this.currentBlockId = key;
      this.handleOwnerId = block.id;
      const gone = this._collapsible();
      if (gone.length) this._holdSheetHeight();
      for (const k of gone) this.editingBlocks.delete(k);
      this._holdTop(card, before);
      if (focus) this.$nextTick(() => this._focusEditUi(block));
      return true;
    },

    /** A click in a block's content: a widget's view outside interactive content activates it. */
    onBlockClick(event, block) {
      if (!this.editMode) return;
      const body = event.target.closest?.('.block-body');
      if (!body || body.closest('.block-card') !== event.currentTarget) return;
      if (block.type === 'text' && event.target.closest('[data-text-block-rendered]') && this.textStage(block.id) !== 'editor') {
        this._enterBlock(block.id);
        this.engageText(block.id, { event });
        for (const el of event.currentTarget.querySelectorAll('[data-text-block-rendered]')) el._pressed = false;
        return;
      }
      const skip = event.target.closest(NO_ACTIVATE);
      if (this.isWidgetBlock(block) && !this.blockEditing(block.id) && !(skip && body.contains(skip))) {
        this.activateBlock(block.id);
        return;
      }
      this._enterBlock(block.id);
    },

    /** Another block's content took focus or a click: it is now the block being worked on. */
    _enterBlock(blockId) {
      const key = String(blockId);
      if (this.currentBlockId === key) return;
      this.currentBlockId = key;
      this._settleEditing(key);
    },

    // Widgets that should leave editingBlocks now: not the current block, not sticky,
    // and not one whose edit is pending, saving or failed (it stays open in front of
    // the user until that clears).
    _collapsible() {
      const out = [];
      for (const key of this.editingBlocks) {
        if (key === this.currentBlockId) continue;
        const block = this.blocks.find((b) => String(b.id) === key);
        if (!block) { out.push(key); continue; }
        if (this._isStickyWidget(block) || this._blockUnsettled(block.id)) continue;
        out.push(key);
      }
      return out;
    },

    _blockUnsettled(blockId) {
      const save = this._saves[blockId];
      return this._pendingUpdates[blockId] !== undefined || this._failedSaves.has(blockId) || !!save?.timer;
    },

    // Collapse the widgets that no longer belong, keeping `anchorKey`'s block where it
    // is on screen. Applied in the next animation frame, and after the press is over
    // when a pointer is down, so nothing moves between a pointerdown and its click.
    _settleEditing(anchorKey) {
      if (!this._collapsible().length) return;
      const run = () => {
        const gone = this._collapsible();
        if (!gone.length) return;
        const card = this._blockCard(anchorKey);
        const before = card?.getBoundingClientRect().top;
        this._holdSheetHeight();
        for (const k of gone) this.editingBlocks.delete(k);
        this._holdTop(card, before);
      };
      if (this._pointerIsDown) this._afterPointer = run;
      else raf(run);
    },

    // A save that settled may have been what kept a widget open.
    _reconcileEditing() {
      if (this.currentBlockId !== null) this._settleEditing(this.currentBlockId);
    },

    // After the layout has changed, scroll so `card` is where it was on screen.
    _holdTop(card, before) {
      if (!card || before === undefined || typeof window.scrollBy !== 'function') return;
      this.$nextTick(() => raf(() => {
        const delta = card.getBoundingClientRect().top - before;
        if (Math.abs(delta) > 0.5) window.scrollBy({ top: delta, left: 0, behavior: 'instant' });
      }));
    },

    // A block that collapses would shorten the page under a pointer that is resting
    // on it, and near the page's end the browser would then scroll the page. The sheet
    // keeps its height until the pointer moves or a key is pressed.
    _holdSheetHeight() {
      const sheet = this._root?.querySelector('.note-sheet');
      if (!sheet || typeof document === 'undefined') return;
      sheet.style.minHeight = sheet.offsetHeight + 'px';
      if (this._releaseSheetHold) return;
      const release = (event) => {
        if (event.type === 'pointermove' && this._pointerAt && Math.hypot(event.clientX - this._pointerAt.x, event.clientY - this._pointerAt.y) < 4) return;
        sheet.style.minHeight = '';
        document.removeEventListener('pointermove', release, true);
        document.removeEventListener('keydown', release, true);
        this._releaseSheetHold = null;
      };
      document.addEventListener('pointermove', release, true);
      document.addEventListener('keydown', release, true);
      this._releaseSheetHold = () => release({ type: 'release' });
    },

    // The first control of a widget's edit UI. A plugin block's edit HTML is rendered
    // on the server, so it is waited for.
    // Retries until the edit UI is ready, but gives up once the user has put
    // focus somewhere else outside this block in the meantime.
    _focusEditUi(block, tries = 40, from = null) {
      const card = this._blockCard(block.id);
      const active = document.activeElement;
      if (from && active !== from && active && active !== document.body && !card?.contains(active)) return;
      const body = card?.querySelector('.block-body');
      let ready = !!body;
      if (body && block.type.startsWith('plugin:')) {
        const data = window.Alpine?.$data?.(body.querySelector('[x-data^="blockPlugin"]'));
        ready = !!data && data._lastMode === 'edit' && !data.renderLoading;
      }
      const target = ready ? [...body.querySelectorAll(FOCUSABLE)].find((el) => el.getClientRects().length > 0) : null;
      if (target) {
        target.focus({ preventScroll: true });
        return;
      }
      if (tries > 0) {
        const now = document.activeElement;
        setTimeout(() => this._focusEditUi(block, tries - 1, now), 40);
      }
    },

    // A plugin block fetches its edit render ahead of the click that needs it, once
    // its handle or Edit button is hovered or focused.
    prefetchEdit(blockId) {
      if (!this.editMode || this.blockEditing(blockId)) return;
      const block = this.blocks.find((b) => String(b.id) === String(blockId));
      if (!block || !block.type.startsWith('plugin:')) return;
      const root = this._blockCard(blockId)?.querySelector('[x-data^="blockPlugin"]');
      window.Alpine?.$data?.(root)?.prefetchEdit?.();
    },

    /**
     * Add a block of `type` after the block at `afterPosition`, at the start of the note
     * (`atStart`) or, with neither, at the end. Resolves to the new block's id, or to
     * nothing when the add failed (the failure is in the banner). Focus goes into the
     * new block (see _focusNewBlock).
     */
    addBlock(type, afterPosition = null, { atStart = false } = {}) {
      // The hold the caller started for this add (or none): only that one is released when it ends,
      // never one a different add started in the meantime.
      const hold = this._keyHold;
      return this._track(this._addBlock(type, afterPosition, atStart, hold)).catch(() => undefined).finally(() => this._releaseKeys(hold));
    },

    // Keys typed while a key-driven add is in flight. The picker closing, an Enter in a
    // heading and a dropped to-do item all leave focus on nothing (or on a field that is
    // about to be left) until the new block mounts, so those keys would be lost or land
    // in the wrong place. Printable keys and Backspace are held here, in a string, and
    // typed into the new block once it has focus (_replayKeys). Everything else passes
    // through; Escape, Tab and a pointer press mean the user has moved on, so the held
    // text is dropped. A timer bounds it, and addBlock releases it however the add ends.
    _holdKeys() {
      if (this._keyHold || typeof document === 'undefined') return;
      const hold = { text: '', timer: null, off: null };
      const events = ['keydown', 'pointerdown'];
      const onEvent = (event) => {
        if (event.type === 'pointerdown') {
          this._releaseKeys();
          return;
        }
        if (event.isComposing || event.keyCode === 229) return;
        if (event.key === 'Escape' || event.key === 'Tab') {
          this._releaseKeys();
          return;
        }
        if (event.ctrlKey || event.metaKey || event.altKey) return;
        if (event.key === 'Backspace') {
          event.preventDefault();
          event.stopPropagation();
          hold.text = Array.from(hold.text).slice(0, -1).join('');
        } else if (Array.from(event.key).length === 1) {
          event.preventDefault();
          event.stopPropagation();
          hold.text += event.key;
        }
      };
      for (const type of events) document.addEventListener(type, onEvent, true);
      hold.off = () => {
        for (const type of events) document.removeEventListener(type, onEvent, true);
        clearTimeout(hold.timer);
      };
      hold.timer = setTimeout(() => this._releaseKeys(), 30000);
      this._keyHold = hold;
    },

    // Stop holding keys and return what was held. With an argument (a hold, or null for
    // "none") only that hold is released: a different hold, started by another add, stays.
    _releaseKeys(expected) {
      const hold = this._keyHold;
      if (!hold || (arguments.length > 0 && hold !== expected)) return '';
      this._keyHold = null;
      hold.off();
      return hold.text;
    },

    // Type the held keys into the field that has focus inside the new block's card; a
    // block with no field to type in (its handle has focus) drops them.
    _replayKeys(id, hold) {
      const text = this._releaseKeys(hold);
      if (!text) return;
      const active = document.activeElement;
      if (!active || !this._blockCard(id)?.contains(active)) return;
      const view = textEditors.get(String(id))?.view;
      if (view && view.dom.contains(active)) {
        view.dispatch(view.state.replaceSelection(text), { userEvent: 'input.type', scrollIntoView: true });
      } else if (active.tagName === 'TEXTAREA' || active.tagName === 'INPUT') {
        active.setRangeText(text, active.selectionStart, active.selectionEnd, 'end');
        active.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText', data: text }));
      }
    },

    async _addBlock(type, afterPosition, atStart = false, hold = null) {
      this.dismissError();
      // Where focus is as the add starts: if the user has put it on another field by the time
      // the block exists, the new block does not take it back (_focusNewBlock).
      const startFocus = document.activeElement;
      if (type === 'text') await this._flushLead();
      const before = new Set(this.blocks.map((b) => b.id));
      let position;
      try {
        if (atStart) {
          position = this.positionBetween('', this.blocks[0]?.position ?? '');
          if (this.blocks.length && position >= this.blocks[0].position) {
            // No room before the first position (nothing sorts before 'a'): spread the
            // positions out, then ask again.
            await this._rebalanceBlocks();
            position = this.positionBetween('', this.blocks[0]?.position ?? '');
          }
        } else {
          position = this.calculatePosition(afterPosition);
        }
        let res = null;
        let sendError = null;
        try {
          res = await fetch('/v1/note/block', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
              noteId: this.noteId,
              type,
              position,
              content: this.getDefaultContent(type)
            })
          });
        } catch (err) {
          sendError = err;
        }

        if (res && !res.ok) {
          const errorData = await res.json().catch(() => ({}));
          throw new Error(errorData.error || `Failed to add block: ${res.status}`);
        }
        const created = res ? await res.json().catch(() => null) : null;
        let id = created?.id;
        let reloaded = false;
        if (id === undefined || id === null) {
          // The response was lost or unreadable. The add may still have landed: reload,
          // and if a new block of this type sits at the position asked for, that is it.
          await this.loadBlocks();
          reloaded = true;
          const fresh = this.blocks.filter((b) => !before.has(b.id) && b.type === type && b.position === position);
          if (fresh.length === 1) id = fresh[0].id;
          else if (sendError) throw sendError;
        }
        this._structuralEpoch++;
        // A block just inserted is already being worked on: its edit UI shows from the
        // first paint, and any other widget leaves.
        if (id !== undefined && id !== null && this.editMode && (WIDGET_TYPES.has(type) || type.startsWith('plugin:'))) {
          this.editingBlocks.add(String(id));
          this.currentBlockId = String(id);
          this.handleOwnerId = id;
          const gone = this._collapsible();
          if (gone.length) this._holdSheetHeight();
          for (const k of gone) this.editingBlocks.delete(k);
        }
        if (!reloaded) await this.loadBlocks();
        const at = this.blocks.findIndex((b) => b.id === id);
        this.announce(at >= 0
          ? `${this.getBlockTypeLabel(type)} block added, block ${at + 1} of ${this.blocks.length}`
          : `${this.getBlockTypeLabel(type)} block added`);
        if (at >= 0 && this.editMode) await this._focusNewBlock(id, type, startFocus, hold);
        return id;
      } catch (err) {
        // The banner names the add and offers Try again. If a new block of this type sits
        // where it was asked for, the add had landed and only its answer was lost.
        let landedId = null;
        const label = this.getBlockTypeLabel(type);
        const landed = await this._structuralFailure(`Couldn't add a ${label}`, err,
          () => this.addBlock(type, afterPosition, { atStart }),
          () => {
            const fresh = this.blocks.filter((b) => !before.has(b.id) && b.type === type && b.position === position);
            if (fresh.length !== 1) return false;
            landedId = fresh[0].id;
            return true;
          });
        if (!landed) throw err;
        this._structuralEpoch++;
        const at = this.blocks.findIndex((b) => b.id === landedId);
        this.announce(`${label} block added, block ${at + 1} of ${this.blocks.length}`);
        if (this.editMode) await this._focusNewBlock(landedId, type, startFocus, hold);
        return landedId;
      }
    },

    async _rebalanceBlocks() {
      const res = await fetch(`/v1/note/blocks/rebalance?noteId=${encodeURIComponent(this.noteId)}`, { method: 'POST' });
      if (!res.ok) {
        const errorData = await res.json().catch(() => ({}));
        throw new Error(errorData.error || `Failed to make room for the block: ${res.status}`);
      }
      this._structuralEpoch++;
      await this.loadBlocks();
    },

    // Focus lands in the new block's first editable field: a text block's editor (mounted
    // first), a heading's or to-do's field, and for every other type the block's handle
    // (a widget is already active). The new card mounts after the reload, so this waits
    // for the field to be on screen.
    async _focusNewBlock(id, type, startedFrom = document.activeElement, hold = null) {
      let from = startedFrom;
      for (let tries = 0; tries < 60; tries++) {
        await this.$nextTick();
        const card = this._blockCard(id);
        // Focus the user moved on their own, to a field outside the new block, is not
        // taken back (the same rule as _focusEditUi). Focus on nothing, or in the block, is fair game.
        const now = document.activeElement;
        if (now !== from && now && now !== document.body && !card?.contains(now)) {
          this._releaseKeys(hold);
          return;
        }
        from = now;
        const shown = (el) => !!el && el.getClientRects().length > 0;
        if (card && !this.loading) {
          if (type === 'text') {
            // The editor can still be parked (measuring) when this first succeeds, and a
            // hidden element takes no focus: only stop once focus is really in the card.
            if (await this.focusTextEditor(id, 'down') && card.contains(document.activeElement)) {
              this._replayKeys(id, hold);
              return;
            }
          } else {
            const field = type === 'heading' || type === 'todos' ? card.querySelector('textarea[data-block-input]') : null;
            const target = shown(field) ? field : card.querySelector('[data-block-control="menu"]');
            if (shown(target)) {
              target.focus({ preventScroll: false });
              if (document.activeElement === target) {
                this._replayKeys(id, hold);
                return;
              }
            }
          }
          from = document.activeElement;
        }
        await new Promise((resolve) => raf(resolve));
      }
      this._releaseKeys(hold);
    },

    // Enter in a heading, and Enter on an empty last to-do item: a text block directly
    // below the block, with the cursor in it (_addBlock focuses it). A second press
    // while the add is in flight is ignored (the field already swallows the Enter): the
    // keys held for the first add stay held and land in its block.
    addTextBelow(blockId) {
      if (this._keyAdding) return Promise.resolve(undefined);
      const block = this.blocks.find((b) => String(b.id) === String(blockId));
      if (!block || !this.editMode) {
        this._releaseKeys();
        return Promise.resolve(undefined);
      }
      this._keyAdding = true;
      this._holdKeys();
      return this.addBlock('text', block.position).finally(() => { this._keyAdding = false; });
    },

    /**
     * Backspace in an empty heading, text block or to-do list: delete the block (no
     * confirmation, it is empty) and put the cursor at the end of the previous block's
     * last input, or its handle. Returns true when it took the key. A note's only
     * block is never deleted, and a press while a delete is in flight does nothing.
     */
    removeEmptyBlock(blockId) {
      if (!this.editMode || this._removingEmpty || this.blocks.length <= 1) return false;
      const idx = this.blocks.findIndex((b) => String(b.id) === String(blockId));
      if (idx < 0) return false;
      const neighbor = this.blocks[idx - 1] || this.blocks[idx + 1];
      const direction = idx > 0 ? 'up' : 'down';
      this._removingEmpty = true;
      (async () => {
        try {
          await this.deleteBlock(this.blocks[idx].id, { focus: false });
          if (this.blocks.some((b) => String(b.id) === String(blockId))) return;
          await this._focusBlockEdge(neighbor.id, direction);
        } finally {
          this._removingEmpty = false;
        }
      })();
      return true;
    },

    // Put the caret at the end of a block's last input (`up`, arriving from below) or the
    // start of its first (`down`); a block with no input gets its handle.
    async _focusBlockEdge(id, direction) {
      const shown = (el) => !!el && el.getClientRects().length > 0;
      for (let tries = 0; tries < 40; tries++) {
        await this.$nextTick();
        const card = this._blockCard(id);
        const block = this.blocks.find((b) => String(b.id) === String(id));
        if (!card || !block) return false;
        if (block.type === 'text') {
          if (await this.focusTextEditor(id, direction) && card.contains(document.activeElement)) return true;
        } else {
          const fields = [...card.querySelectorAll('textarea[data-block-input]')].filter(shown);
          const field = fields.length ? (direction === 'up' ? fields[fields.length - 1] : fields[0]) : null;
          const target = field || card.querySelector('[data-block-control="menu"]');
          if (shown(target)) {
            enterField(target, direction);
            if (document.activeElement === target) return true;
          }
        }
        await new Promise((resolve) => raf(resolve));
      }
      return false;
    },

    // Debounced content update - use this for text inputs to avoid excessive API calls
    updateBlockContentDebounced(blockId, content) {
      // Optimistic update for immediate UI feedback
      const idx = this.blocks.findIndex(b => b.id === blockId);
      if (idx >= 0) {
        // Snapshot the pre-edit content once so a failed save can roll the
        // optimistic UI back to server truth instead of leaving it diverged.
        if (!Object.prototype.hasOwnProperty.call(this._prevContent, blockId)) {
          this._prevContent[blockId] = this.blocks[idx].content;
        }
        this.blocks[idx] = { ...this.blocks[idx], content };
      }
      if (this._saves[blockId]?.deleted) return;
      const editSeq = this._recordEdit(blockId, content);
      const save = this._saveState(blockId);
      clearTimeout(save.timer);
      save.timerContent = content;
      save.timerEditSeq = editSeq;
      save.timer = setTimeout(() => {
        save.timer = null;
        this._enqueueSave(blockId, content, editSeq).catch(() => {});
      }, SAVE_DEBOUNCE_MS);
    },

    // Immediate content update - use this for blur events or explicit saves.
    // Resolves true once saved, false if the save failed (the error is shown).
    updateBlockContent(blockId, content) {
      // A late caller (a calendar's resource fetch, say) for a deleted block.
      if (this._saves[blockId]?.deleted) return Promise.resolve(true);
      const editSeq = this._recordEdit(blockId, content);
      const save = this._saveState(blockId);
      clearTimeout(save.timer);
      save.timer = null;
      return this._enqueueSave(blockId, content, editSeq)
        .catch(() => {})
        .then(() => this._settled(save))
        .then(() => true, () => false);
    },

    // Wait until the newest save queued for this block has settled; reject if
    // it failed. A superseded save resolves here rather than as soon as it is
    // skipped, so a caller that reads the persisted content (a table's rows)
    // does not read it before the newest save lands.
    async _settled(save) {
      for (;;) {
        const chain = save.chain;
        try {
          await chain;
          if (chain === save.chain) return;
        } catch (err) {
          if (chain === save.chain) throw err;
        }
      }
    },

    // Internal method that performs the actual API call. Throws on failure so
    // the save queue and leaving edit mode can see it. The request itself goes
    // through _sendWithRetry, so a transient failure is retried before the
    // bookkeeping below ever sees it: between attempts nothing is rolled back and
    // the block stays `saving`.
    async _doUpdateBlockContent(blockId, content, save, editSeq) {
      this.error = null;
      this._beginSend(blockId);
      try {
        const body = JSON.stringify({ content });
        const res = await this._sendWithRetry('c:' + blockId, blockId, () => this._putContent(blockId, body));
        // A newer edit took over while a retry was waiting: its save carries on.
        if (res === null) return;
        const updated = await res.json();
        const newerLocalEdit = save.editSeq !== editSeq;
        const idx = this.blocks.findIndex(b => b.id === blockId);
        if (idx >= 0 && !newerLocalEdit) {
          // Field-scoped merge: take the server's content but preserve any
          // locally-newer state so a concurrent state PATCH is not clobbered.
          this.blocks[idx] = { ...this.blocks[idx], content: updated.content, updatedAt: updated.updatedAt };
        }
        // Clear the pending entry unless a newer edit superseded this save, so
        // the unload flush cannot re-PUT content older than what is saved.
        if (!newerLocalEdit) {
          delete this._prevContent[blockId];
          delete this._pendingUpdates[blockId];
          this._dropDraft(blockId);
        } else {
          // A newer edit is still unsaved; if its save fails, roll back to
          // what the server now holds, not to the content before this save.
          this._prevContent[blockId] = updated.content;
          if (this._draftBase[blockId] !== undefined) this._draftBase[blockId] = JSON.parse(JSON.stringify(updated.content ?? {}));
        }
        // Whatever typed field this save sent is sent now.
        if (!newerLocalEdit && this.unsubmitted[blockId]) this._clearUnsubmitted(blockId);
        this._failedSaves.delete(blockId);
        this._discardFailed.delete(blockId);
        delete this.saveError[blockId];
        this._bumpRevision(blockId);
        // A widget kept open while this save was unsettled may leave now.
        if (!newerLocalEdit) this._reconcileEditing();
        // A table or calendar whose own save failed refetches on this. Not
        // announced while a newer edit is unsaved: a refetch now would read
        // a configuration that is about to change.
        if (!newerLocalEdit) {
          window.dispatchEvent(new CustomEvent('mah:block-saved', { detail: { blockId } }));
        }
      } catch (err) {
        // The block was deleted meanwhile: there is nothing left to save to.
        if (save.deleted) return;
        // Roll back the optimistic content so the UI reflects server truth and
        // the user is not misled into thinking an unsaved edit persisted. A
        // newer local edit is left alone: its own save is still to come.
        const newerLocalEdit = save.editSeq !== editSeq;
        const idx = this.blocks.findIndex(b => b.id === blockId);
        if (!newerLocalEdit) {
          if (idx >= 0 && Object.prototype.hasOwnProperty.call(this._prevContent, blockId)) {
            this.blocks[idx] = { ...this.blocks[idx], content: this._prevContent[blockId] };
          }
          delete this._prevContent[blockId];
        }
        // The failure shows on the block (its gutter rule and error line), not in
        // the page banner, which is for structural failures.
        this._failedSaves.add(blockId);
        this._failHttp[blockId] = err?.status || 0;
        this.saveError[blockId] = this._saveMessage(err);
        this._markEdit();
        console.error('Error updating block content:', err);
        throw err;
      } finally {
        this._endSend(blockId);
      }
    },

    _putContent(blockId, body) {
      return this._fetchBlock(`/v1/note/block?id=${blockId}&noteId=${this.noteId}`, 'PUT', body);
    },

    // The request. While the page is hidden the ordered queue's own requests
    // carry keepalive, so a save started as the page goes away survives it, as
    // long as the keepalive bytes in flight stay within the shared quota; a
    // request that would exceed it goes without, and the beforeunload prompt
    // covers that block instead.
    _fetchBlock(url, method, body) {
      const init = { method, headers: { 'Content-Type': 'application/json' }, body };
      let size = 0;
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        size = new TextEncoder().encode(body).length;
        if (this._keepaliveBytes + size <= KEEPALIVE_BUDGET_BYTES) {
          init.keepalive = true;
          this._keepaliveBytes += size;
        } else {
          size = 0;
        }
      }
      const sent = fetch(url, init);
      if (size) {
        const done = () => { this._keepaliveBytes = Math.max(0, this._keepaliveBytes - size); };
        Promise.resolve(sent).then(done, done);
      }
      return sent;
    },

    /**
     * Run a request, retrying a transient failure (a network error, a 408, a 429
     * or a 5xx) after 2s and again after 10s (a 429's Retry-After wins). Resolves
     * to the response once it is ok; to null when a newer edit took over while a
     * retry waited; throws (an Error with `status`) once the failure is permanent
     * or the retries are spent. `key` names the wait so a newer save, or Done, can
     * end it early.
     */
    async _sendWithRetry(key, blockId, send) {
      let attempt = 0;
      let immediate = false;
      try {
        for (;;) {
          let res = null;
          let netErr = null;
          try {
            res = await send();
          } catch (e) {
            netErr = e;
          }
          if (res && res.ok) return res;
          const status = res ? res.status : 0;
          const transient = !res || status === 408 || status === 429 || status >= 500;
          // Done never waits out a retry: a request that fails while leaving is
          // final, and Done refuses with the block's error.
          if (!transient || immediate || this._leavingEditMode || attempt >= RETRY_DELAYS_MS.length) {
            throw await this._failure(res, netErr, 'Failed to update block');
          }
          let delay = RETRY_DELAYS_MS[attempt++];
          if (status === 429) {
            const after = Number(res.headers?.get?.('Retry-After'));
            if (Number.isFinite(after) && after > 0) {
              // A wait this long is not a retry: the block stays failed, with Retry.
              if (after * 1000 > RETRY_AFTER_MAX_MS) throw await this._failure(res, netErr, 'Failed to update block');
              delay = after * 1000;
            }
          }
          this.saveRetrying[blockId] = true;
          const outcome = await new Promise((resolve) => {
            const timer = this._later(() => { retryWaits.delete(key); resolve('timer'); }, delay);
            retryWaits.set(key, (kind) => { clearTimeout(timer); retryWaits.delete(key); resolve(kind); });
          });
          if (outcome === 'superseded') return null;
          if (outcome === 'now') immediate = true;
        }
      } finally {
        delete this.saveRetrying[blockId];
      }
    },

    async _failure(res, netErr, what) {
      let message;
      if (res) {
        const data = await res.json().catch(() => ({}));
        message = data.error || `${what}: ${res.status}`;
      } else {
        message = netErr?.message || 'Network error';
      }
      const err = new Error(message);
      err.status = res ? res.status : 0;
      return err;
    },

    // What the block's error line says. A 401 and a 403 are permanent and say
    // what to do about it.
    _saveMessage(err) {
      if (err?.status === 401) return "You're signed out. Sign in again in another tab, then Retry";
      if (err?.status === 403) return "You can't edit this note any more";
      return err?.message || 'Save failed';
    },

    _wakeRetry(key, kind) {
      retryWaits.get(key)?.(kind);
    },

    // Done retries at once rather than waiting out a scheduled retry.
    _retryNowAll() {
      for (const key of [...retryWaits.keys()]) this._wakeRetry(key, 'now');
    },

    // ---- Local drafts (docs/plans/2026-12-17-note-editing-ux.md, section 4, "Leaving safely") ----

    // A text, heading or to-do block's unsaved content is kept in localStorage with the
    // stored content it was edited from. The write is debounced with the edit (once
    // per DRAFT_WRITE_MS, never per key) and flushed when the page is hidden or goes away.
    _noteDraft(blockId) {
      const block = this.blocks.find((b) => String(b.id) === String(blockId));
      if (!block || !DRAFT_TYPES.has(block.type)) return;
      if (this._draftBase[blockId] === undefined) {
        const base = Object.prototype.hasOwnProperty.call(this._prevContent, blockId) ? this._prevContent[blockId] : block.content;
        this._draftBase[blockId] = JSON.parse(JSON.stringify(base ?? {}));
      }
      this._draftDirty[blockId] = true;
      if (draftTimer === null) {
        draftTimer = this._later(() => { draftTimer = null; this._flushDrafts(); }, DRAFT_WRITE_MS);
      }
    },

    _flushDrafts() {
      clearTimeout(draftTimer);
      draftTimer = null;
      if (this._draftsOff) { this._draftDirty = {}; return; }
      const storage = getStorage();
      for (const id of Object.keys(this._draftDirty)) {
        delete this._draftDirty[id];
        const key = draftKey(this._userId, this.noteId, id);
        const content = this._pendingUpdates[id];
        if (content === undefined) {
          removeDraft(storage, key);
          continue;
        }
        writeDraft(storage, key, { base: this._draftBase[id], content, savedAt: this._now() });
      }
    },

    // A save landed, the user discarded or dismissed it, or the block went: no draft.
    _dropDraft(blockId) {
      delete this._draftDirty[blockId];
      delete this._draftBase[blockId];
      removeDraft(getStorage(), draftKey(this._userId, this.noteId, blockId));
    },

    // The page's load: other accounts' and expired drafts go, and what this account left
    // for this note is offered on its block. A draft that equals the stored content (its
    // keepalive save landed) is dropped without a word; one whose base is no longer the
    // stored content is offered for Copy and Dismiss only, so it never overwrites a newer save.
    _loadDrafts() {
      const storage = getStorage();
      if (!storage || this._draftsOff) return;
      sweepDrafts(storage, this._userId, this._now());
      const offers = {};
      for (const { blockId, key, entry } of readNoteDrafts(storage, this._userId, this.noteId)) {
        const block = this.blocks.find((b) => String(b.id) === String(blockId));
        if (!block || !DRAFT_TYPES.has(block.type) || sameContent(entry.content, block.content)) {
          removeDraft(storage, key);
          continue;
        }
        offers[block.id] = {
          stale: !sameContent(entry.base, block.content),
          content: entry.content,
          text: draftText(block.type, entry.content),
          savedAt: entry.savedAt,
        };
      }
      this.drafts = offers;
    },

    // Restore: the draft goes into the editor and is saved like any edit.
    async restoreDraft(blockId) {
      const offer = this.drafts[blockId];
      const block = this.blocks.find((b) => String(b.id) === String(blockId));
      if (!offer || offer.stale || !block) return;
      delete this.drafts[blockId];
      removeDraft(getStorage(), draftKey(this._userId, this.noteId, block.id));
      this._prevContent[block.id] = block.content;
      this._draftBase[block.id] = JSON.parse(JSON.stringify(block.content ?? {}));
      this._applyLocal(block.id, offer.content);
      this._afterDraftAction(block.id);
      const saved = await this.updateBlockContent(block.id, offer.content);
      // A text block in view mode shows the server's rendering of its text.
      if (saved && !this.editMode) this.refreshRenderedText();
    },

    dismissDraft(blockId) {
      removeDraft(getStorage(), draftKey(this._userId, this.noteId, blockId));
      delete this.drafts[blockId];
      this._afterDraftAction(blockId);
    },

    async copyDraft(blockId) {
      const offer = this.drafts[blockId];
      if (!offer) return;
      this.announce((await copyText(offer.text)) ? 'Copied' : 'Copy failed');
    },

    // The prompt's buttons leave the page: focus goes to the block's handle in edit
    // mode, else to Edit Blocks, so it is never dropped to <body>.
    _afterDraftAction(blockId) {
      if (this.editMode) {
        this.focusBlockControls(blockId);
        return;
      }
      this.$nextTick(() => this._root?.querySelector('[data-testid="note-mode-toggle"]')?.focus({ preventScroll: true }));
    },

    // ---- Discard and Copy (a save the server will never accept) ----

    hasUnsavedText(blockId) {
      return this._pendingUpdates[blockId] !== undefined;
    },

    async copyUnsaved(blockId) {
      const block = this.blocks.find((b) => String(b.id) === String(blockId));
      const content = this._pendingUpdates[blockId];
      if (!block || content === undefined) return;
      this.announce((await copyText(draftText(block.type, content))) ? 'Copied' : 'Copy failed');
    },

    // Put content into what shows a block: blocks[], and the component that copied it
    // when it mounted (heading, to-do list) or the CodeMirror document (text), through the
    // registry. Widgets read it again when their card is built, which resetBlock forces.
    _applyLocal(blockId, content, state) {
      const key = String(blockId);
      const idx = this.blocks.findIndex((b) => String(b.id) === key);
      if (idx < 0) return;
      const next = { ...this.blocks[idx], content };
      if (state !== undefined) next.state = state;
      this.blocks[idx] = next;
      blockApis.get(key)?.reset?.(content, state);
      if (next.type === 'text') textEditors.get(key)?.setValue(content?.text ?? '');
    },

    /**
     * Replace what a block holds with `content` and `state` from the server, and forget
     * every unsaved trace of it: its debounce timer and queued saves, pending content and
     * state, failures, draft, typed form fields. Its status goes to `idle`. The text,
     * heading and to-do components reset through the registry; any other widget is
     * rebuilt (resetNonce changes its x-for key), because its component copied the
     * content when it mounted.
     */
    resetBlock(blockId, content, state) {
      const block = this.blocks.find((b) => String(b.id) === String(blockId));
      if (!block) return;
      const id = block.id;
      const save = this._saves[id];
      if (save) {
        clearTimeout(save.timer);
        save.timer = null;
        save.seq++;
        save.editSeq++;
        save.sentEditSeq = save.editSeq;
      }
      this._wakeRetry('c:' + id, 'superseded');
      this._wakeRetry('s:' + id, 'superseded');
      this._stateSeq[id] = (this._stateSeq[id] || 0) + 1;
      this._applyLocal(id, content, state);
      if (!['text', 'heading', 'todos', 'app'].includes(block.type)) {
        this.resetNonce[id] = (this.resetNonce[id] || 0) + 1;
      }
      delete this._pendingUpdates[id];
      delete this._prevContent[id];
      delete this._statePatchPending[id];
      this._failedSaves.delete(id);
      this._discardFailed.delete(id);
      this._statePatchFailed.delete(id);
      this._failedHooks.delete(id);
      delete this.saveError[id];
      delete this.saveRetrying[id];
      this._bumpRevision(id);
      this._dropDraft(id);
      unsubmittedFields.delete(id);
      delete this.unsubmitted[id];
      delete this._doneWarned[id];
      this._setIdle(id);
    },

    _setIdle(blockId) {
      this.saveStatus[blockId] = 'idle';
      this.saveDot[blockId] = false;
      this.saveCheck[blockId] = false;
      this._syncBar();
      this._syncGuard();
    },

    /**
     * "Discard changes" on a failed block: ask (with Copy text offered in the same
     * dialog), then fetch that block from the server and reset it to what it holds. Nothing
     * is dropped until the fetch succeeds; if it fails the block stays in `error` with its
     * typed text and Retry, and says so. Resolves true when the block was reset.
     */
    async discardBlock(blockId, opener = null) {
      const idx = this.blocks.findIndex((b) => String(b.id) === String(blockId));
      if (idx < 0) return false;
      const block = this.blocks[idx];
      const id = block.id;
      const typed = this.hasUnsavedText(id);
      const handle = () => this._blockCard(id)?.querySelector('[data-block-control="menu"]');
      const ok = await askToConfirm(
        `Discard unsaved changes to block ${idx + 1}? ${typed ? 'The text you typed will be lost.' : 'The change will be lost.'}`,
        {
          title: 'Discard changes',
          confirmLabel: 'Discard changes',
          opener,
          fallbackFocus: handle,
          extra: typed ? {
            label: 'Copy text',
            run: async () => ((await copyText(draftText(block.type, this._pendingUpdates[id]))) ? 'Copied' : 'Copy failed'),
          } : null,
        },
      );
      if (!ok) return false;
      return this._discardFetch(id);
    },

    // The confirmed half of a discard: quiet the block's saves, fetch it, reset it. A failed
    // fetch leaves it in `error` with `_discardFailed` set, so Retry re-runs this and not a
    // save (a block with nothing typed has no content or state save to retry).
    async _discardFetch(id) {
      const app = appHandlers.get(String(id));
      if (app) {
        await app.discard();
        this._failedSaves.delete(id);
        this._failedHooks.delete(id);
        delete this.saveError[id];
        this._setIdle(id);
        this.announce('Changes discarded');
        this.focusBlockControls(id);
        return true;
      }
      // Quiet the block's own saves first: a scheduled retry gives way, a queued save
      // is skipped, and a request already in flight is waited out.
      const save = this._saveState(id);
      this._wakeRetry('c:' + id, 'superseded');
      this._wakeRetry('s:' + id, 'superseded');
      save.seq++;
      this._stateSeq[id] = (this._stateSeq[id] || 0) + 1;
      await save.chain.catch(() => {});
      await this._statePatchChains[id];
      let fresh;
      try {
        const res = await fetch(`/v1/note/block?id=${id}&noteId=${this.noteId}`);
        if (!res.ok) {
          const data = await res.json().catch(() => ({}));
          throw new Error(data.error || `Failed to load block: ${res.status}`);
        }
        fresh = await res.json();
      } catch (err) {
        this.saveError[id] = `Couldn't load the saved version: ${err.message}`;
        this._failedSaves.add(id);
        this._discardFailed.add(id);
        this._syncStatus(id);
        this.$nextTick(() => this._blockCard(id)?.querySelector('[data-block-save-retry]')?.focus());
        return false;
      }
      this.resetBlock(id, fresh.content, fresh.state);
      this.announce('Changes discarded');
      this.focusBlockControls(id);
      return true;
    },

    // ---- A table, calendar or plugin block's own form fields (the `unsubmitted` status) ----

    _setupUnsubmitted() {
      // Capture phase on the root: a plugin script that stops propagation on its own
      // field cannot hide it, since an ancestor's capture listener runs first.
      const onField = (event) => {
        const el = event.target;
        if (!el || el.nodeType !== 1) return;
        const card = el.closest('.block-card');
        if (!card || !this._root.contains(card)) return;
        const type = card.dataset.blockType;
        if (!isFormBlock(type) || el.closest('[data-no-unsaved]')) return;
        const holdsData = type.startsWith('plugin:')
          ? el.matches(PLUGIN_FIELD)
          : el.matches(NATIVE_FIELD) && (!!el.closest('form') || el.hasAttribute('name'));
        if (!holdsData) return;
        const block = this.blocks.find((b) => String(b.id) === card.dataset.blockId);
        // Only a field typed in edit mode counts: in view mode no Done press would clear
        // it. Not blockEditing(): a calendar's Add Event form opens without its edit UI.
        if (block && this.editMode) this._markUnsubmitted(block.id, el);
      };
      this._root.addEventListener('input', onField, true);
      this._root.addEventListener('change', onField, true);
      // A form that resets has nothing typed in it any more.
      this._root.addEventListener('reset', (event) => {
        for (const set of unsubmittedFields.values()) {
          for (const el of set) if (event.target.contains?.(el)) set.delete(el);
        }
        this._pruneUnsubmitted();
      }, true);
      // A cancel control (or Escape) closes a form and removes its fields: look again
      // after an interaction, once the DOM has followed.
      const soon = () => {
        if (!unsubmittedFields.size || pruneTimer !== null) return;
        pruneTimer = this._later(() => { pruneTimer = null; this._pruneUnsubmitted(); }, 0);
      };
      for (const type of ['click', 'keydown', 'submit']) this._root.addEventListener(type, soon, true);
    },

    _markUnsubmitted(blockId, el) {
      let set = unsubmittedFields.get(blockId);
      if (!set) unsubmittedFields.set(blockId, (set = new Set()));
      set.add(el);
      if (!this.unsubmitted[blockId]) {
        this.unsubmitted[blockId] = true;
        this._syncStatus(blockId);
      }
    },

    // Fields that left the page (their form closed) no longer count.
    _pruneUnsubmitted() {
      for (const [id, set] of [...unsubmittedFields]) {
        for (const el of set) if (!el.isConnected) set.delete(el);
        if (!set.size) this._clearUnsubmitted(id);
      }
    },

    _clearUnsubmitted(blockId) {
      // The element sets are keyed by the numeric block id, the flags by its string.
      for (const key of [...unsubmittedFields.keys()]) if (String(key) === String(blockId)) unsubmittedFields.delete(key);
      delete this._doneWarned[blockId];
      if (!this.unsubmitted[blockId]) return;
      delete this.unsubmitted[blockId];
      this._syncStatus(blockId);
    },

    // The first Done with typed fields no save has sent stays in edit mode, focuses the
    // first such block's first field and says so; a second one leaves. Returns true when it
    // stayed. A block whose save is already running is not waited on here: Done waits for it.
    _warnUnsubmitted() {
      this._pruneUnsubmitted();
      const unsent = [];
      this.blocks.forEach((block, i) => {
        if (this.saveStatus[block.id] !== 'unsubmitted') return;
        const field = [...(unsubmittedFields.get(block.id) || [])].find((el) => el.isConnected) || null;
        unsent.push({ id: block.id, n: i + 1, field });
      });
      if (!unsent.length || unsent.every((u) => this._doneWarned[u.id])) return false;
      for (const u of unsent) this._doneWarned[u.id] = true;
      const first = unsent[0];
      first.field?.focus();
      this.announce(`Block ${first.n} has changes that aren't submitted. Submit them, or press Done again to leave without them.`);
      return true;
    },

    // ---- The app block's own saves, and the banner's Try again ----

    // The app block saves its code through its own requests and reports each one, so it
    // shows the same gutter mark, error line and Retry, counts toward "Couldn't save N
    // blocks" and the beforeunload rule, and holds Done while failed.
    _onAppSaveStatus(detail) {
      const block = this.blocks.find((b) => String(b.id) === String(detail?.id));
      if (!block) return;
      const id = block.id;
      this._markEdit();
      if (detail.status === 'saving') {
        this._beginSend(id);
      } else if (detail.status === 'saved' || detail.status === 'idle') {
        this._failedSaves.delete(id);
        delete this.saveError[id];
        this._endSend(id);
      } else if (detail.status === 'error') {
        this._failedSaves.add(id);
        this._failHttp[id] = detail.http || 0;
        this.saveError[id] = detail.message || 'Save failed';
        this._endSend(id);
      }
    },

    // What an app block offers: Retry re-runs its save, Discard reverts it. Registered once
    // when the component starts, through a closure the template passes in (the same way a
    // spreadsheet receives registerLeaveEditHook). Returns the function that unregisters.
    registerSaveHandlers(blockId, handlers) {
      const key = String(blockId);
      appHandlers.set(key, handlers);
      return () => {
        if (appHandlers.get(key) === handlers) appHandlers.delete(key);
      };
    },

    get errorRetryable() {
      return !!this.error && this._retryError === this.error;
    },

    retryStructural() {
      const run = structuralRetry;
      this.dismissError();
      return run?.();
    },

    dismissError() {
      this.error = null;
      this._retryError = '';
      structuralRetry = null;
    },

    /**
     * A structural operation (add, move, delete, load) failed. Reload first, so the
     * screen shows the server's real order, then say which operation failed with a Try
     * again that re-runs it against the reloaded order. `landed()` is asked after the
     * reload: true when the operation had in fact happened and only its answer was
     * lost (a delete that finds the block gone, a move already in place, an add whose
     * block is there), which then counts as done and no banner shows. Resolves to that
     * boolean.
     */
    async _structuralFailure(label, err, retry, landed) {
      console.error(label, err);
      await this.loadBlocks().catch(() => {});
      if (landed?.()) {
        this.error = null;
        return true;
      }
      if (this.error) {
        // The reload failed too: the banner says that, and Try again reloads.
        structuralRetry = () => this.loadBlocks();
      } else {
        this.error = `${label}: ${err.message}`;
        structuralRetry = retry;
      }
      this._retryError = this.error;
      return false;
    },

    // ---- Save status (docs/plans/2026-12-17-note-editing-ux.md, section 4) ----
    // Injectable clock: the tests replace these (or use fake timers).
    _now() {
      return Date.now();
    },
    _later(fn, ms) {
      return setTimeout(fn, ms);
    },

    _markEdit() {
      this._edited = true;
      this._burstOpen = true;
    },

    _beginSend(blockId) {
      const n = this._sending[blockId] || 0;
      this._sending[blockId] = n + 1;
      if (n === 0) {
        this._savingSince[blockId] = this._now();
        // A save still running after SLOW_SAVE_MS arms the beforeunload prompt;
        // the timer only re-runs the check, so a slow save adds the listener
        // without polling.
        slowTimers.set(blockId, this._later(() => { slowTimers.delete(blockId); this._syncGuard(); }, SLOW_SAVE_MS));
      }
      this._syncStatus(blockId);
    },

    _endSend(blockId) {
      const n = (this._sending[blockId] || 1) - 1;
      if (n > 0) {
        this._sending[blockId] = n;
      } else {
        delete this._sending[blockId];
        delete this._savingSince[blockId];
        clearTimeout(slowTimers.get(blockId));
        slowTimers.delete(blockId);
      }
      this._syncStatus(blockId);
    },

    // A block's status, derived from the records that hold the truth, so the
    // `error` invariant (error = _failedSaves + _statePatchFailed + _failedHooks)
    // cannot drift.
    _statusOf(blockId) {
      if (this._failedSaves.has(blockId) || this._statePatchFailed.has(blockId) || this._failedHooks.has(blockId)) return 'error';
      if ((this._sending[blockId] || 0) > 0) return 'saving';
      if (this._pendingUpdates[blockId] !== undefined || this._saves[blockId]?.timer || this._statePatchPending[blockId] !== undefined) return 'pending';
      if (this.unsubmitted[blockId]) return 'unsubmitted';
      const prev = this.saveStatus[blockId];
      return prev === undefined || prev === 'idle' ? 'idle' : 'saved';
    },

    _syncStatus(blockId) {
      const next = this._statusOf(blockId);
      const prev = this.saveStatus[blockId];
      if (next !== prev) {
        this.saveStatus[blockId] = next;
        this._markChanged(blockId, prev, next);
      }
      this._syncBar();
      this._syncGuard();
    },

    // The gutter marks follow the status after their delays: the dot once a save
    // has been busy for 400ms, the check for 2s after the burst settled.
    _markChanged(blockId, prev, next) {
      const busy = (s) => s === 'pending' || s === 'saving';
      if (busy(next) && !busy(prev)) {
        markTimers.set('d' + blockId, this._later(() => {
          markTimers.delete('d' + blockId);
          if (busy(this.saveStatus[blockId])) this.saveDot[blockId] = true;
        }, STATUS_DELAY_MS));
      } else if (!busy(next)) {
        clearTimeout(markTimers.get('d' + blockId));
        markTimers.delete('d' + blockId);
        this.saveDot[blockId] = false;
      }
      clearTimeout(markTimers.get('c' + blockId));
      markTimers.delete('c' + blockId);
      this.saveCheck[blockId] = false;
      if (next === 'saved') {
        this.saveCheck[blockId] = true;
        markTimers.set('c' + blockId, this._later(() => {
          markTimers.delete('c' + blockId);
          this.saveCheck[blockId] = false;
        }, SAVED_MARK_MS));
      }
    },

    // The mode bar's summary and the one "All changes saved" announcement per
    // burst, from the per-block statuses.
    _syncBar() {
      let failed = 0;
      let busy = false;
      let noticeLive = false;
      for (const [id, status] of Object.entries(this.saveStatus)) {
        if (status === 'error') {
          failed++;
          if (String(id) === String(this.barNoticeId)) noticeLive = true;
        } else if (status === 'pending' || status === 'saving') busy = true;
      }
      this.failedCount = failed;
      // The notice names a block; once that block saved it names nothing true.
      if (this.barNotice && !noticeLive) {
        this.barNotice = '';
        this.barNoticeId = null;
      }
      if (busy) {
        if (!this.barSaving && barTimer === null) {
          barTimer = this._later(() => {
            barTimer = null;
            if (this._anyBusy()) this.barSaving = true;
          }, STATUS_DELAY_MS);
        }
      } else {
        clearTimeout(barTimer);
        barTimer = null;
        this.barSaving = false;
      }
      if (!busy && !failed && this._wasBusy && this._edited) this.lastSavedAt = this._clockTime();
      // Unsettled: saving, or failed and so about to be retried.
      this._wasBusy = busy || failed > 0;
      if (busy || failed) {
        clearTimeout(settleTimer);
        settleTimer = null;
      } else if (this._burstOpen && settleTimer === null && !this._unsubmittedCount()) {
        settleTimer = this._later(() => {
          settleTimer = null;
          if (!this._burstOpen || this._anyBusy() || this.failedCount || this._unsubmittedCount()) return;
          this._burstOpen = false;
          this.announce('All changes saved');
        }, SETTLE_ANNOUNCE_MS);
      }
    },

    _unsubmittedCount() {
      return Object.values(this.saveStatus).filter((s) => s === 'unsubmitted').length;
    },

    _anyBusy() {
      return Object.values(this.saveStatus).some((s) => s === 'pending' || s === 'saving');
    },

    _clockTime() {
      const d = new Date(this._now());
      return String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0');
    },

    // The mode bar's text. It is ordinary text, not a live region; the Done
    // button's aria-describedby points at it.
    get saveSummary() {
      const n = this.failedCount;
      if (n > 0) {
        const failedIds = Object.keys(this.saveStatus).filter((id) => this.saveStatus[id] === 'error');
        if (failedIds.every((id) => this.retrying[id])) return 'Saving…';
        return this.barNotice || `Couldn't save ${n} block${n === 1 ? '' : 's'}`;
      }
      if (this.barSaving) return 'Saving…';
      const unsent = this._unsubmittedCount();
      if (unsent > 0) return `${unsent} block${unsent === 1 ? '' : 's'} not submitted`;
      if (this.lastSavedAt) return `All changes saved · ${this.lastSavedAt}`;
      return 'Editing';
    },

    // The beforeunload prompt exists only while a state that the keepalive flush
    // cannot be trusted with does, so an idle page stays eligible for the
    // back/forward cache.
    _unloadWorthy() {
      if (this.failedCount > 0 || Object.values(this.saveStatus).some((status) => status === 'error' || status === 'unsubmitted')) return true;
      const now = this._now();
      for (const since of Object.values(this._savingSince)) {
        if (now - since >= SLOW_SAVE_MS) return true;
      }
      for (const [id, save] of Object.entries(this._saves)) {
        if (!save.deleted && (this._sending[id] || 0) > 0 && save.editSeq > save.sentEditSeq) return true;
      }
      const offline = typeof navigator !== 'undefined' && navigator.onLine === false;
      // A cheap walk gives a ceiling for the serialized size; only content that might
      // be near the budget pays for the exact JSON.stringify below.
      let ceiling = 0;
      for (const [id, content] of Object.entries(this._pendingUpdates)) {
        if (this.saveStatus[id] !== 'pending') continue;
        if (offline) return true;
        ceiling += 16 + jsonSizeCeiling(content);
      }
      if (ceiling <= KEEPALIVE_BUDGET_BYTES) return false;
      let bytes = 0;
      for (const [id, content] of Object.entries(this._pendingUpdates)) {
        if (this.saveStatus[id] !== 'pending') continue;
        const text = JSON.stringify({ content });
        bytes += text.length > KEEPALIVE_BUDGET_BYTES / 3 ? new TextEncoder().encode(text).length : text.length;
        if (bytes > KEEPALIVE_BUDGET_BYTES) return true;
      }
      return false;
    },

    _syncGuard() {
      const want = this._unloadWorthy();
      if (want === this._guardOn) return;
      this._guardOn = want;
      if (!this._onBeforeUnload) {
        this._onBeforeUnload = (event) => {
          event.preventDefault();
          // Older browsers prompt only on returnValue. Some events have no setter for it
          // (Node 20's Event): preventDefault has already asked, so a throw here is dropped.
          try {
            event.returnValue = '';
          } catch {
            // Getter-only returnValue.
          }
          return '';
        };
      }
      if (want) window.addEventListener('beforeunload', this._onBeforeUnload);
      else window.removeEventListener('beforeunload', this._onBeforeUnload);
    },

    // Retry one failed block: its newest content, its newest state, or the leave
    // hook that failed.
    async retrySave(blockId, { restoreFocus = true } = {}) {
      if (this.retrying[blockId]) return [];
      const onRetry = restoreFocus && this._focusOnRetryControl();
      this.retrying[blockId] = true;
      this._syncBar();
      try {
        return await this._retrySave(blockId);
      } finally {
        delete this.retrying[blockId];
        this._syncBar();
        if (onRetry) this._restoreFocusAfterRetry([blockId]);
      }
    },

    // Whether focus is on a Retry control (a block's, the bar's, or the bar's failed
    // status): a retry that succeeds removes it, and focus would drop to <body>.
    _focusOnRetryControl() {
      const active = typeof document === 'undefined' ? null : document.activeElement;
      return !!active?.closest?.('[data-block-save-retry], [data-testid="note-bar-retry"], [data-testid="note-bar-failed"]');
    },

    // After the controls that held focus have gone (Alpine removes them once the block's
    // status leaves error), focus goes where Discard puts it: the block's controls. If a
    // block still failed, to its Retry. Never takes focus the user moved elsewhere.
    _restoreFocusAfterRetry(ids) {
      this._later(() => {
        const active = document.activeElement;
        const lost = !active || active === document.body || !active.isConnected || (active.checkVisibility && !active.checkVisibility());
        if (!lost) return;
        if (ids.some((id) => this.saveStatus[id] === 'error')) {
          this.focusFirstFailedBlock();
          return;
        }
        this._afterDraftAction(ids[0]);
      }, 60);
    },

    _retrySave(blockId) {
      // A discard whose fetch failed: the retry is the discard's fetch (the user already confirmed it).
      if (this._discardFailed.has(blockId)) return Promise.all([this._track(this._discardFetch(blockId))]);
      const jobs = [];
      if (this._failedSaves.has(blockId) && this._pendingUpdates[blockId] !== undefined) {
        jobs.push(this.updateBlockContent(blockId, this._pendingUpdates[blockId]));
      }
      if (this._statePatchFailed.has(blockId) && this._statePatchPending[blockId] !== undefined) {
        jobs.push(this.updateBlockState(blockId, this._statePatchPending[blockId]));
      }
      if (this._failedHooks.has(blockId)) jobs.push(this._runLeaveHook(blockId));
      // An app block saves its code through its own request: it retries that.
      const app = appHandlers.get(String(blockId));
      if (app && this._failedSaves.has(blockId) && this._pendingUpdates[blockId] === undefined) jobs.push(this._track(Promise.resolve(app.retry())));
      return Promise.all(jobs);
    },

    // `auto` is the tab-visible and online retry: it leaves a 401 or 403 alone (signing in
    // again is the user's to do, then Retry), so it does not hit the server on every focus.
    retryFailedSaves({ auto = false } = {}) {
      const permanent = (id) => this._failHttp[id] === 401 || this._failHttp[id] === 403;
      const ids = new Set([...this._failedSaves, ...this._statePatchFailed, ...this._failedHooks].filter((id) => !(auto && permanent(id))));
      const onRetry = this._focusOnRetryControl();
      const all = Promise.all([...ids].map((id) => this.retrySave(id, { restoreFocus: false })));
      if (onRetry && ids.size) all.then(() => this._restoreFocusAfterRetry([...ids]), () => {});
      return all;
    },

    async _runLeaveHook(blockId) {
      const hook = leaveEditHooks.get(blockId);
      if (!hook) return;
      try {
        await hook();
        this._failedHooks.delete(blockId);
        delete this.saveError[blockId];
      } catch (err) {
        this._failedHooks.add(blockId);
        this._failHttp[blockId] = err?.status || 0;
        this.saveError[blockId] = this._saveMessage(err);
      }
      this._syncStatus(blockId);
    },

    // Settled with the outcome of the newest state PATCH queued for the block.
    async _stateSettled(blockId) {
      for (;;) {
        const chain = this._statePatchChains[blockId];
        const result = await chain;
        if (chain === this._statePatchChains[blockId]) return result || { ok: true };
      }
    },

    /**
     * Save a block's state (a to-do tick, a table sort, a calendar view). One
     * PATCH per block is in flight; a queued one superseded before it runs sends
     * nothing, so only the newest state goes out (the server replaces the whole
     * state, and every caller sends the whole of it). Never rejects: it resolves
     * to { ok: true } or { ok: false, error }, and a failure is recorded on the
     * block (status `error`, Retry), not in the banner. A superseded call
     * resolves with the newest state's outcome.
     */
    updateBlockState(blockId, state) {
      this._statePatchPending[blockId] = state;
      const seq = (this._stateSeq[blockId] = (this._stateSeq[blockId] || 0) + 1);
      this._markEdit();
      this._wakeRetry('s:' + blockId, 'superseded');
      const run = () => (seq !== this._stateSeq[blockId] ? undefined : this._doPatchState(blockId, state, seq));
      const chain = this._stateRunning[blockId] ? this._statePatchChains[blockId].then(run) : run();
      this._statePatchChains[blockId] = this._track(Promise.resolve(chain));
      this._syncStatus(blockId);
      return this._stateSettled(blockId);
    },

    async _doPatchState(blockId, state, seq) {
      this._stateRunning[blockId] = (this._stateRunning[blockId] || 0) + 1;
      this._beginSend(blockId);
      let denied = false;
      const newest = () => seq === this._stateSeq[blockId];
      try {
        const body = JSON.stringify({ state });
        const res = await this._sendWithRetry('s:' + blockId, blockId, () => this._fetchBlock(`/v1/note/block/state?id=${blockId}&noteId=${this.noteId}`, 'PATCH', body));
        if (res === null) return undefined;
        const updated = await res.json();
        if (!newest()) return { ok: true };
        const idx = this.blocks.findIndex(b => b.id === blockId);
        if (idx >= 0) {
          // Field-scoped merge: take the server's state but preserve any
          // locally-newer content so a concurrent content PUT is not clobbered.
          this.blocks[idx] = { ...this.blocks[idx], state: updated.state, updatedAt: updated.updatedAt };
        }
        delete this._statePatchPending[blockId];
        this._statePatchFailed.delete(blockId);
        delete this.saveError[blockId];
        if (this.unsubmitted[blockId]) this._clearUnsubmitted(blockId);
        return { ok: true };
      } catch (err) {
        console.error('Error updating block state:', err);
        // An older PATCH failing after a newer one was queued changes nothing.
        if (!newest()) return { ok: false, error: err.message };
        if (!this.editMode && (err?.status === 401 || err?.status === 403)) {
          // A view-mode state change (a calendar month, a tick, a sort) by an account that
          // cannot write: as before, a dismissible notice, not a sticky error that blocks
          // leaving and arms the unload prompt. The block keeps what it shows.
          denied = true;
          delete this._statePatchPending[blockId];
          this._statePatchFailed.delete(blockId);
          delete this.saveError[blockId];
          this._retryError = '';
          this.error = err.message;
          return { ok: false, error: err.message };
        }
        this._statePatchFailed.add(blockId);
        this._failHttp[blockId] = err?.status || 0;
        this.saveError[blockId] = this._saveMessage(err);
        return { ok: false, error: err.message };
      } finally {
        this._stateRunning[blockId] = (this._stateRunning[blockId] || 1) - 1;
        this._endSend(blockId);
        if (denied && !this._sending[blockId] && !this._failedSaves.has(blockId) && !this._failedHooks.has(blockId)) this._setIdle(blockId);
      }
    },

    /**
     * What the delete confirmation says. A live app (shared, with an enabled grant)
     * says that its share link stops working, so deleting it is never a surprise to
     * the people using the link; one whose entries hold private fields says those
     * fields are removed from the entry notes. Any lookup failure falls back to the plain question.
     */
    async deletePrompt(block) {
      const plain = 'Delete this block?';
      if (!block || block.type !== 'app') return plain;
      try {
        const res = await fetch(`/v1/note/app?blockId=${block.id}`);
        if (!res.ok) return plain;
        const view = await res.json();
        const enabled = (view.grants || []).filter(g => g.state === 'enabled').length;
        let text = plain;
        if (view.shared && enabled) {
          text = `Delete this app? ${view.title} is shared at a public link with ${enabled} enabled grant${enabled === 1 ? '' : 's'}. ` +
            'The app stops working at that link as soon as it is deleted. Entries visitors saved stay as notes.';
        }
        // With no other app left the share page would show the whole note, so the
        // delete stops sharing it. Say so for any shared note, enabled grants or not.
        if (view.shared && this.blocks.filter(b => b.type === 'app').length <= 1) {
          text += ' This note is shared. Deleting its last app also stops sharing the note.';
        }
        // The grants are the only marker of which entry fields are private, so the
        // delete removes those fields from the entry notes (the notes stay).
        const priv = Number(view.privateEntryCount) || 0;
        if (priv > 0) {
          text += ` Deleting this app removes the private fields of ${priv} ${priv === 1 ? 'entry' : 'entries'} from their notes. The entry notes stay.`;
        }
        return text;
      } catch (e) {
        return plain;
      }
    },

    // `focus: false` leaves focus where the caller put it (an empty block removed by a
    // key, a `/` replace).
    deleteBlock(blockId, { focus = true } = {}) {
      return this._track(this._deleteBlock(blockId, focus)).catch(() => {});
    },

    async _deleteBlock(blockId, focus = true) {
      this.dismissError();
      const removedIdx = this.blocks.findIndex(b => b.id === blockId);
      const removedLabel = removedIdx >= 0 ? this.getBlockTypeLabel(this.blocks[removedIdx].type) : 'Block';
      try {
        const res = await fetch(`/v1/note/block?id=${blockId}&noteId=${this.noteId}`, {
          method: 'DELETE'
        });

        if (!res.ok) {
          const errorData = await res.json().catch(() => ({}));
          throw new Error(errorData.error || `Failed to delete block: ${res.status}`);
        }
      } catch (err) {
        // A delete that finds the block already gone counts as done.
        const gone = await this._structuralFailure(`Couldn't delete block ${removedIdx + 1}`, err,
          () => this.deleteBlock(blockId, { focus }),
          () => !this.blocks.some((b) => b.id === blockId));
        if (!gone) throw err;
      }
      this._finishDelete(blockId, removedIdx, removedLabel, focus);
    },

    _finishDelete(blockId, removedIdx, removedLabel, focus) {
      this._structuralEpoch++;
      this.blocks = this.blocks.filter(b => b.id !== blockId);
      this.editingBlocks.delete(String(blockId));
      this._forgetText(blockId);
      if (this.currentBlockId === String(blockId)) this.currentBlockId = null;
      // Deleting the first text block changes the note's Description, which
      // another block may display. In edit mode Done refreshes them all.
      if (!this.editMode) this.refreshRenderedText();
      // Drop any pending optimistic state so the unload flush can never re-PUT
      // a now-deleted block (which the server would reject).
      delete this._pendingUpdates[blockId];
      delete this._prevContent[blockId];
      // Kept as a tombstone rather than deleted, so a late save for this
      // block finds it and does nothing instead of recreating fresh state.
      const save = this._saveState(blockId);
      clearTimeout(save.timer);
      save.timer = null;
      save.deleted = true;
      this._failedSaves.delete(blockId);
      this._statePatchFailed.delete(blockId);
      this._failedHooks.delete(blockId);
      delete this._statePatchPending[blockId];
      delete this.saveError[blockId];
      delete this.saveStatus[blockId];
      delete this.saveDot[blockId];
      delete this.saveCheck[blockId];
      delete this.unsubmitted[blockId];
      delete this._doneWarned[blockId];
      unsubmittedFields.delete(blockId);
      delete this.drafts[blockId];
      this._dropDraft(blockId);
      this._syncBar();
      this._syncGuard();
      this.announce(`${removedLabel} block deleted`);
      // Move focus to a sensible neighbor (the block now occupying the deleted
      // slot, else the add-block trigger) so keyboard users are not stranded.
      if (focus) this.$nextTick(() => {
        // this._root, not this.$el: this method is invoked from the deleted block's
        // own Delete button, so $el was that button — querySelectorAll returned an
        // empty list, the trigger lookup returned null, and focus was left on
        // <body> while this comment claimed otherwise. Measured after the finding-6
        // fix exposed the pattern.
        const root = this._root;
        if (!root) return;
        const cards = root.querySelectorAll('[data-block-id]');
        const target = cards[Math.min(removedIdx, cards.length - 1)];
        const btn = target && target.querySelector('[data-block-control="menu"]');
        if (btn) { btn.focus({ preventScroll: true }); return; }
        const trigger = root.querySelector('[data-testid="add-block-trigger"]');
        if (trigger) trigger.focus();
      });
    },

    // Presses queue: each runs after the previous one's reload, from the
    // order that reload produced, so a fast Alt+Arrow never moves from stale
    // positions.
    moveBlock(blockId, direction) {
      this._pendingMoves++;
      const run = this._moveChain.then(() => this._moveBlock(blockId, direction));
      this._moveChain = run.catch(() => {});
      return this._track(run).catch(() => {}).finally(() => {
        if (--this._pendingMoves > 0) return;
        // The saved field outlives the last move briefly: focus is restored a
        // tick after the reload, and a press landing in that gap is still ours.
        clearTimeout(this._moveRestoreTimer);
        this._moveRestoreTimer = setTimeout(() => {
          if (this._pendingMoves === 0) this._moveRestore = null;
        }, 1000);
      });
    },

    async _moveBlock(blockId, direction) {
      const idx = this.blocks.findIndex(b => b.id === blockId);
      if (idx < 0) return;

      const newIdx = direction === 'up' ? idx - 1 : idx + 1;
      if (newIdx < 0 || newIdx >= this.blocks.length) return;

      this.dismissError();
      try {
        const positions = {};
        const movingBlock = this.blocks[idx];
        const targetBlock = this.blocks[newIdx];

        positions[movingBlock.id] = targetBlock.position;
        positions[targetBlock.id] = movingBlock.position;

        const res = await fetch('/v1/note/blocks/reorder', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ noteId: this.noteId, positions })
        });

        if (!res.ok) {
          const errorData = await res.json().catch(() => ({}));
          throw new Error(errorData.error || `Failed to reorder blocks: ${res.status}`);
        }
        this._structuralEpoch++;
        await this.loadBlocks();
      } catch (err) {
        // A move that had landed (the block is where it was going) counts as done.
        const landed = await this._structuralFailure(`Couldn't move block ${idx + 1}`, err,
          () => this.moveBlock(blockId, direction),
          () => this.blocks.findIndex((b) => b.id === blockId) === newIdx);
        if (!landed) throw err;
        this._structuralEpoch++;
      }
      // Announce the destination position (not the pre-move slot) and restore
      // focus to the moved block so repeated reordering stays keyboard-operable.
      this.announce(`Moved to position ${newIdx + 1} of ${this.blocks.length}`);
      if (this.popupBlockId !== null && String(this.popupBlockId) === String(blockId)) {
        // The keyed reorder moved the card's node and blurred the item: put focus back on it.
        this._focusSoon(() => this._blockCard(blockId)?.querySelector(`[data-block-control="move-${direction}"]`));
      } else if (this._moveRestore) {
        this._restoreMoveFocus();
      } else {
        this.focusBlockControls(blockId);
      }
    },

    calculatePosition(afterPosition) {
      if (!afterPosition) {
        if (this.blocks.length === 0) return 'n';
        const last = this.blocks[this.blocks.length - 1];
        return this.positionBetween(last.position, '');
      }

      const idx = this.blocks.findIndex(b => b.position === afterPosition);
      if (idx < 0 || idx === this.blocks.length - 1) {
        return this.positionBetween(afterPosition, '');
      }

      return this.positionBetween(afterPosition, this.blocks[idx + 1].position);
    },

    // Port of Go's lib/position.go algorithm for consistent lexicographic ordering
    positionBetween(before, after) {
      if (before === '' && after === '') {
        return 'n'; // middle of alphabet
      }
      if (before === '') {
        before = String.fromCharCode(MIN_CHAR);
      }
      if (after === '') {
        after = String.fromCharCode(MAX_CHAR + 1); // Conceptually past 'z'
      }
      return this._generateBetween(before, after);
    },

    _generateBetween(before, after) {
      const result = [];
      let i = 0;

      while (true) {
        // Get character at position i, or boundaries if past string length
        let prevChar, nextChar;
        if (i < before.length) {
          prevChar = before.charCodeAt(i);
        } else {
          prevChar = MIN_CHAR;
        }
        if (i < after.length) {
          nextChar = after.charCodeAt(i);
        } else {
          nextChar = MAX_CHAR + 1;
        }

        // Past the end of `before` but still inside `after`: we are already
        // greater than before, so we only need something < after[i:]. Pick a char
        // in [MIN_CHAR, after[i]) when there is room, else append MIN_CHAR and
        // descend. Ported from Go lib/position.go to keep JS/Go parity (without
        // this, e.g. positionBetween("a","aa") returned "aan" > "aa").
        if (i >= before.length && i < after.length) {
          const a = after.charCodeAt(i);
          if (a > MIN_CHAR) {
            let mid = Math.floor((MIN_CHAR + a) / 2);
            if (mid >= a) mid = a - 1;
            if (mid >= MIN_CHAR) {
              result.push(String.fromCharCode(mid));
              return result.join('');
            }
          }
          result.push(String.fromCharCode(MIN_CHAR));
          i++;
          continue;
        }

        // Past BOTH strings: the prefix built so far equals `after`; returning it
        // is the closest we can get for adjacent inputs (Go lib/position.go).
        if (i >= before.length && i >= after.length) {
          if (result.length === 0) return String.fromCharCode(MIN_CHAR);
          return result.join('');
        }

        if (prevChar === nextChar) {
          // Characters are equal, add to result and continue
          result.push(String.fromCharCode(prevChar));
          i++;
          continue;
        }

        // Try to find a character between prevChar and nextChar
        const midChar = Math.floor((prevChar + nextChar) / 2);
        if (midChar > prevChar && midChar < nextChar) {
          result.push(String.fromCharCode(midChar));
          return result.join('');
        }

        // No room between characters
        // Add prevChar and look for space in the next position
        result.push(String.fromCharCode(prevChar));
        i++;

        // Now find something > before[i:] and < after (conceptually 'z...')
        while (true) {
          if (i < before.length) {
            prevChar = before.charCodeAt(i);
          } else {
            prevChar = MIN_CHAR - 1; // Below 'a' conceptually
          }

          // We want something > prevChar
          if (prevChar < MAX_CHAR) {
            const midChar2 = Math.floor((prevChar + 1 + MAX_CHAR + 1) / 2);
            result.push(String.fromCharCode(midChar2));
            return result.join('');
          }

          // prevChar is 'z', we need to extend further
          result.push(String.fromCharCode(prevChar));
          i++;
        }
      }
    },

    getDefaultContent(type) {
      // A new app starts as a small working page, so the preview shows something
      // and the owner has code to change. It has no grants, so it reads and writes
      // nothing until the owner adds and approves some.
      if (type === 'app') return APP_STARTER_CONTENT;
      // First check if we have server-provided defaults
      const blockType = this.blockTypes.find(bt => bt.type === type);
      if (blockType && blockType.defaultContent) {
        return blockType.defaultContent;
      }
      // Fallback to hardcoded defaults if API hasn't loaded yet
      const fallbackDefaults = {
        text: { text: '' },
        heading: { text: '', level: 2 },
        divider: {},
        gallery: { resourceIds: [] },
        references: { groupIds: [] },
        todos: { items: [] },
        table: { columns: [], rows: [] },
        spreadsheet: {
          format: 'y11n-workbook',
          version: 1,
          sheets: [{ id: 'sheet-1', name: 'Sheet1', rows: 20, cols: 8, cells: {} }]
        }
      };
      return fallbackDefaults[type] || {};
    },

    // Default block types (will be replaced by API response)
    blockTypes: [
      { type: 'text', label: 'Text', icon: '📝' },
      { type: 'heading', label: 'Heading', icon: '🔤' },
      { type: 'divider', label: 'Divider', icon: '──' },
      { type: 'gallery', label: 'Gallery', icon: '🖼️' },
      { type: 'references', label: 'References', icon: '📁' },
      { type: 'todos', label: 'Todos', icon: '☑️' },
      { type: 'table', label: 'Table', icon: '📊' },
      { type: 'calendar', label: 'Calendar', icon: '📅' },
      { type: 'spreadsheet', label: 'Spreadsheet', icon: '🧮' }
    ]
  };
}
