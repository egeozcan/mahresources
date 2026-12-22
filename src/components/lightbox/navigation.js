import { abortableFetch } from '../../index.js';
import { captureTrigger, focusedElement, restoreFocus, visibleFocus } from '../../utils/focus.js';
import { selectionForElement } from '../bulkSelection.js';
import { findListContainer, listRendering } from '../../utils/listContainer.js';
import { displayedUrl, isViewerType, mediaKind } from './mediaKind.js';
import { animKindOf } from './mediaPlayback.js';
import { closeOpenResourceNamePathPopovers } from '../../webcomponents/resourceNamePath.js';

/**
 * Navigation and pagination state/methods for the lightbox store.
 * All methods use `this` which is bound to the Alpine store.
 */
/** How long a transient audio-cover failure keeps the placeholder before the cover is asked for again. */
const AUDIO_COVER_RETRY_MS = 30000;

// A container's own gallery links. A self-contained gallery nested in it, such as a [gallery]
// on a card, keeps its links to itself.
function ownLightboxLinks(container) {
  return Array.from(container.querySelectorAll('[data-lightbox-item]')).filter(link => {
    const scope = link.closest('[data-lightbox-scope]');
    return !scope || scope.contains(container);
  });
}

export const navigationState = {
  // Core state
  isOpen: false,
  // Bumped by close(), so background work started in one viewing session cannot land in the next
  _session: 0,
  currentIndex: 0,
  items: [],
  loading: false,
  pageLoading: false,
  // Load state of the media on screen: 'loading' | 'probing' | 'ready' | 'error' | 'converted' |
  // 'unplayable' | 'novideo' (see mediaFallback.js), valid only for the URL
  // in mediaStateUrl (see _mediaStateFor), so a state recorded for one displayed URL can never
  // be read as another's. Reconciliation deliberately keeps entries the DOM no longer lists,
  // because "paged off the first page" and "deleted elsewhere" are indistinguishable there —
  // so a resource deleted from another session stays in the list and 404s when reached.
  // Announcing that was not enough; the viewer showed a broken image with no on-screen
  // explanation. Close does not reset it, so a reopened failed item goes straight back to
  // its overlay or card.
  mediaState: 'loading',
  mediaStateUrl: '',

  // Pagination state
  currentPage: 1,
  hasNextPage: false,
  hasPrevPage: false,
  baseUrl: '',
  pageSize: 50,

  // Track loaded page ranges to avoid re-fetching
  loadedPages: new Set(),

  // Request aborter for canceling in-flight requests
  requestAborter: null,

  // Reference to trigger element for focus restoration
  triggerElement: null,

  // Marker of the history entry open() pushed, so browser Back closes the viewer instead of
  // leaving the page. Null while no entry of ours is on the stack.
  _historyToken: null,
  // close() has called history.back() and its popstate has not arrived yet. An open() in
  // that window defers its push (_historyPushDeferred) until it has, or the late popstate
  // would read as Back and close the new viewer.
  _historyBackPending: false,
  _historyPushDeferred: false,
  // The current marker was written over an entry a previous page load left behind. Going
  // back from it can cross into that older document (a full reload in some browsers), so
  // close() strips the marker in place instead.
  _historyReused: false,
  // Set while Forward reopens the viewer: the token of the entry open() takes over.
  _historyAdopt: null,
  // Counts Forward reopens, so one still waiting on a render knows a later traversal took over.
  _historyReopens: 0,
  // The scoped or sourced gallery the last session was opened from, if any.
  _historyGallery: null,

  // The page's own gallery, parked while a standalone item is open. See
  // openFromClick's fallback branch and the restore in close().
  _itemsBeforeStandalone: null,
  // Its pagination context, parked alongside. Restoring `items` without this leaves the
  // page's gallery holding the standalone item's "one page, no neighbours" cursor.
  _paginationBeforeStandalone: null,

  // True while `items` came from a page's small inline preview (a `[data-lightbox-source]`
  // container) rather than from a page of the paging endpoint. The first fetch must then ask
  // for page 1 and replace the preview, not ask for page 2 and skip everything in between.
  _previewSeeded: false,

  // True while `items` is the page's own gallery, so a DOM re-scan describes the same list.
  // Cleared for the standalone and source-container sessions, whose lists come from
  // elsewhere. See initFromDOM.
  _ownsPageGallery: true,

  // Cache of preloaded image URLs (kept in-memory by the Image objects we hold)
  _preloadedUrls: new Set(),
  _preloadedImages: [],
  _preloadAheadCount: 5,

  // The video or audio a close dropped, for its reopen to resume. See _rememberClosedVideo.
  _closedVideo: null,

  // True while the on-screen <video>/<audio> is playing; drives the toolbar Play/Pause button.
  mediaPlaying: false,

  // Audio items (resource id + hash) whose cover art came back 404: the card shows its
  // music-note placeholder for them without asking again this session.
  audioCoverMissing: {},
  // Transient cover failures: key -> the time the cover may be asked for again.
  audioCoverRetryAt: {},
};

export const navigationMethods = {
  _extractItemsFromLinks(links) {
    return Array.from(links).map(link => {
      const hash = link.dataset.resourceHash || '';
      const versionParam = hash ? `&v=${hash}` : '';
      return {
        id: parseInt(link.dataset.resourceId, 10),
        viewUrl: `/v1/resource/view?id=${link.dataset.resourceId}${versionParam}`,
        contentType: link.dataset.contentType || '',
        name: link.dataset.resourceName || link.querySelector('img')?.alt || '',
        hash: hash,
        width: parseInt(link.dataset.resourceWidth, 10) || 0,
        height: parseInt(link.dataset.resourceHeight, 10) || 0,
        ownerName: link.dataset.ownerName || '',
        ownerId: parseInt(link.dataset.ownerId, 10) || 0,
      };
    }).filter(item => isViewerType(item.contentType));
  },

  initFromDOM() {
    const containers = document.querySelectorAll('.list-container, .gallery, .dashboard-grid');
    if (containers.length === 0) return;

    const allItems = [];
    containers.forEach(container => {
      allItems.push(...this._extractItemsFromLinks(ownLightboxLinks(container)));
    });

    // A background refresh must not take the gallery away from a viewer that is already
    // open. `items` legitimately holds more than the DOM does once loadNextPage has appended
    // a page the document never rendered, and `_extractItemsFromLinks` drops non-media cards,
    // so a wholesale rebuild here can leave the list shorter than a `currentIndex` that was
    // valid a moment ago. getCurrentItem() then returns undefined, every media branch in
    // lightbox.tpl unmounts, and the viewer sits open over nothing until it is reopened.
    // Every caller that can land here mid-session is fire-and-forget: the download-completed
    // listener in main.js (dispatched off an SSE stream, so with no user action at all),
    // plus pasteUpload, timeline and mrqlEditor.
    if (this.isOpen) {
      // Only a viewer that is actually paging the page's own gallery may take this scan.
      // A standalone item and a source-container preview both hold a different list from a
      // different endpoint, so merging these cards in would grow a deliberately narrow
      // viewer with resources the user never opened. Leaving them untouched is also safe:
      // nothing shrinks, so nothing can strand the index.
      if (this._ownsPageGallery) {
        this._reconcileOpenItems(allItems);
      }
      return;
    }

    this.items = allItems;
    this._readPaginationFromDOM(containers);
  },

  _readPaginationFromDOM(containers) {
    const urlParams = new URLSearchParams(window.location.search);
    this.currentPage = parseInt(urlParams.get('page'), 10) || 1;
    this.baseUrl = window.location.pathname + window.location.search;
    this._previewSeeded = false;
    this._ownsPageGallery = true;

    const paginationNav = document.querySelector('nav[aria-label="Pagination"]');
    if (paginationNav) {
      this.hasNextPage = paginationNav.dataset.hasNext === 'true';
      this.hasPrevPage = paginationNav.dataset.hasPrev === 'true';
    } else {
      this.hasPrevPage = this.currentPage > 1;
      this.hasNextPage = false;
    }

    // A fresh Set, not an add. `loadedPages` describes which pages are inside `items`, and
    // `items` was just rebuilt from one page of DOM. Carrying entries over from an earlier
    // paging session makes loadNextPage's already-loaded check fire for a page whose items
    // are no longer there, so Next does nothing at all for one press per stale page.
    this.loadedPages = new Set([this.currentPage]);

    const pageSizeAttr = containers[0].dataset.pageSize;
    if (pageSizeAttr) {
      this.pageSize = parseInt(pageSizeAttr, 10) || 50;
    } else if (window.location.pathname.includes('/simple')) {
      this.pageSize = 200;
    }
  },

  // Merge a fresh DOM scan into the list a live viewer is paging through, without ever
  // shortening it. Entries the scan still shows are patched in place (a crop or rotate
  // rewrites viewUrl and hash), genuinely new cards are inserted where the DOM puts them, and
  // entries the DOM no longer shows are kept: dropping them is what strands currentIndex, and
  // we cannot tell "scrolled off page 1" from "deleted" here anyway. The viewer then
  // re-anchors on the resource it was actually displaying, so an insert above it cannot
  // silently slide the user onto a neighbour.
  _reconcileOpenItems(freshItems) {
    const anchor = this.getCurrentItem();
    const anchorId = anchor?.id;
    const anchorUrl = anchor?.viewUrl;

    const existingIds = new Set(this.items.map(item => item.id));
    const patches = new Map();
    const insertBefore = new Map();
    const trailing = [];

    freshItems.forEach((fresh, index) => {
      if (existingIds.has(fresh.id)) {
        patches.set(fresh.id, fresh);
        return;
      }
      // Anchor each new card to the first card after it that we already hold, so a
      // newest-first list keeps its order instead of collecting arrivals at the tail.
      let successorId = null;
      for (let i = index + 1; i < freshItems.length; i++) {
        if (existingIds.has(freshItems[i].id)) {
          successorId = freshItems[i].id;
          break;
        }
      }
      if (successorId === null) {
        trailing.push(fresh);
        return;
      }
      const bucket = insertBefore.get(successorId);
      if (bucket) bucket.push(fresh);
      else insertBefore.set(successorId, [fresh]);
    });

    const merged = [];
    for (const item of this.items) {
      const pending = insertBefore.get(item.id);
      if (pending) {
        merged.push(...pending);
        insertBefore.delete(item.id);
      }
      const patch = patches.get(item.id);
      const next = patch ? { ...item, ...patch } : item;
      merged.push(this._preserveDisplayedVersion?.(item, next) ?? next);
    }
    merged.push(...trailing);

    this.items = merged;
    this._reanchorIndex(anchorId);

    // Zoom and pan are clamped against the bitmap that was on screen. If the merge put a
    // different resource (or a new version of the same one) under the viewer, a pan that was
    // legal a moment ago can translate the new image clear out of the overflow-hidden media
    // column: loaded, present in the DOM, and invisible. cropPanel drops zoom on its own
    // image swap for exactly this reason.
    const current = this.getCurrentItem();
    if (current?.id !== anchorId || current?.viewUrl !== anchorUrl) {
      this.resetZoom();
    }
  },

  // Keep the viewer on the resource it was showing after `items` is rebuilt or reordered.
  // Clamping alone would silently move the user to a different image, so the clamp is only
  // the fallback for when the resource really has gone.
  _reanchorIndex(anchorId) {
    if (!this.items.length) {
      this.currentIndex = 0;
      return;
    }
    if (anchorId != null) {
      const index = this.items.findIndex(item => item.id === anchorId);
      if (index !== -1) {
        this.currentIndex = index;
        return;
      }
    }
    this.currentIndex = Math.max(0, Math.min(this.currentIndex, this.items.length - 1));
  },

  openFromClick(event, resourceId, contentType) {
    if (!isViewerType(contentType)) {
      window.location.href = event.currentTarget.href;
      return;
    }

    event.preventDefault();
    this.triggerElement = captureTrigger(event);
    this._listSelection = selectionForElement(event.currentTarget);

    // A self-contained gallery: every link inside the marked container, and
    // nothing else. Used by a Resource Reduction's Clusters, where flicking
    // through five candidates must not drag in the rest of the page — and where
    // there is no endpoint to page through, so [data-lightbox-source] below
    // (which builds a pagination URL out of its own dataset) does not fit.
    const scopeContainer = event.currentTarget.closest('[data-lightbox-scope]');
    if (scopeContainer) {
      const scopedItems = this._extractItemsFromLinks(scopeContainer.querySelectorAll('[data-lightbox-item]'));
      const scopedIndex = scopedItems.findIndex(item => item.id === resourceId);
      if (scopedIndex !== -1) {
        this._itemsBeforeStandalone = this.items;
        this._paginationBeforeStandalone = this._capturePaginationContext();
        this.items = scopedItems;
        this.baseUrl = '';
        this.currentPage = 1;
        this.loadedPages = new Set([1]);
        this.hasNextPage = false;
        this.hasPrevPage = false;
        this._previewSeeded = false;
        this._ownsPageGallery = false;
        this.open(scopedIndex);
        return;
      }
    }

    // Check if inside a container with a lightbox source (multi-section pages)
    const sourceContainer = event.currentTarget.closest('[data-lightbox-source]');
    if (sourceContainer) {
      this._openFromSourceContainer(sourceContainer, resourceId);
      return;
    }

    const index = this.items.findIndex(item => item.id === resourceId);
    if (index !== -1) {
      this._ownsPageGallery = true;
      this.open(index);
      return;
    }

    // Not in the page's gallery: open it as a gallery of one.
    //
    // The resource detail page's own main preview is absent from `items` by
    // construction — GetSeriesSiblings excludes the resource itself, and the
    // sidebar is not a scanned lightbox container — so without this branch the
    // preview would call openFromClick, find nothing, and do nothing at all. A
    // dead click is worse than the plain link it replaced.
    const single = this._extractItemsFromLinks([event.currentTarget]);
    if (single.length === 0) return;

    this._itemsBeforeStandalone = this.items;
    this._paginationBeforeStandalone = this._capturePaginationContext();
    this.items = single;
    this.baseUrl = '';
    this.currentPage = 1;
    this.loadedPages = new Set([1]);
    this.hasNextPage = false;
    this.hasPrevPage = false;
    this._previewSeeded = false;
    this._ownsPageGallery = false;
    this.open(0);
  },

  openResourceAtVersion(resourceId, versionId, contentType, width, height) {
    const version = { id: versionId, resourceId, contentType, width, height };
    if (!this.isVersionDisplayable(version)) return;
    this.triggerElement = document.activeElement;
    this._listSelection = null;
    this._itemsBeforeStandalone = this.items;
    this._paginationBeforeStandalone = this._capturePaginationContext();
    this.items = [{ id: resourceId, name: '', viewUrl: `/v1/resource/view?id=${resourceId}`, contentType, width: 0, height: 0 }];
    this.baseUrl = '';
    this.currentPage = 1;
    this.loadedPages = new Set([1]);
    this.hasNextPage = false;
    this.hasPrevPage = false;
    this._previewSeeded = false;
    this._ownsPageGallery = false;
    this.open(0, { deferDetails: true });
    // A virtual v1 (ID zero) represents the Resource itself, not a stored version file.
    if (versionId) this.selectVersion(version);
    return this.openVersionPanel();
  },

  _openFromSourceContainer(container, resourceId) {
    const links = ownLightboxLinks(container);
    const containerItems = this._extractItemsFromLinks(links);
    if (containerItems.length === 0) return;

    // Build pagination URL from container's data attributes
    const basePath = container.dataset.lightboxSource;
    const paramName = container.dataset.lightboxParamName;
    const paramValue = container.dataset.lightboxParamValue;
    const url = new URL(basePath, window.location.origin);
    url.searchParams.set(paramName, paramValue);

    // Configure lightbox for this container's resources
    this.items = containerItems;
    this.baseUrl = url.pathname + url.search;
    this.pageSize = 50;
    // These items came from the page's 5-resource preview (pageLimitCustom(5) server-side),
    // not from a page of the endpoint we are about to page through. Treating them as page 1
    // made the first Next ask for page 2 and skip resources 6..50 outright. `loadedPages`
    // therefore starts empty and loadNextPage fetches page 1, which is a superset of the
    // preview in the same order, and replaces it.
    this.currentPage = 1;
    this.loadedPages = new Set();
    this._previewSeeded = true;
    this._ownsPageGallery = false;
    // Counted BEFORE filtering out non-media. Deriving this from the filtered
    // `containerItems` would hide collection media whenever the preview mixes media and
    // non-media (BH: H1).
    this.hasNextPage = links.length >= 5;
    this.hasPrevPage = false;

    const index = containerItems.findIndex(item => item.id === resourceId);
    if (index !== -1) {
      this.open(index);
    }
  },

  open(index, { deferDetails = false } = {}) {
    // Guard against an empty list or an out-of-bounds index (e.g. a gallery whose
    // clicked thumbnail index does not map 1:1 onto the filtered media list — BH: L1).
    if (!this.items || this.items.length === 0) return;
    const safeIndex = Math.max(0, Math.min(index | 0, this.items.length - 1));

    // Dismiss any open contact-sheet path popover so native top-layer popovers
    // can never remain visible above the lightbox dialog.
    closeOpenResourceNamePathPopovers();

    this._savedScrollY = window.scrollY;
    document.body.style.position = 'fixed';
    document.body.style.top = `-${this._savedScrollY}px`;
    document.body.style.left = '0';
    document.body.style.right = '0';
    document.body.style.overflow = 'hidden';
    // Prevent browser back/forward swipe gesture on Mac trackpads
    this._savedOverscrollBehaviorX = document.body.style.overscrollBehaviorX;
    document.body.style.overscrollBehaviorX = 'none';

    this.currentIndex = safeIndex;
    // Only the first open() of a session pushes. Should open() run on an already-open viewer,
    // a second entry would make Back need two presses to leave it.
    if (!this.isOpen) {
      if (this._historyAdopt) this._adoptHistoryEntry(this._historyAdopt);
      else if (this._historyBackPending) this._historyPushDeferred = true;
      else this._pushHistoryEntry();
    } else {
      this._stampHistoryItem();
    }
    this.isOpen = true;
    this._moveLiveRegion(document.querySelector('[role="dialog"][aria-modal="true"]'));
    this._armMediaLoad();

    // WS4 finding 74. There used to be a pre-emptive
    //   document.activeElement.blur()
    // here, commented "so x-trap can move focus into the lightbox". It is not
    // needed — measured, the trap takes focus with the trigger still focused —
    // and it was actively harmful: x-trap activates on a setTimeout(15) and
    // records whatever has focus at that moment as its return node, so blurring
    // first made it record <body>. close()'s own restore below then ran, landed
    // correctly, and was overwritten when the trap deactivated and "returned"
    // focus to <body>. The trap now carries .noreturn (lightbox.tpl) and this
    // blur is gone, so the restore in close() is the only thing deciding.

    const item = this.getCurrentItem();
    const mediaType = this._mediaTypeLabel(item);
    this.announce(`Opened ${mediaType}: ${item?.name || 'media'}. ${this.currentIndex + 1} of ${this.items.length}${this._unsupportedNote(item)}`);

    this.scheduleMediaCheck();
    this._preloadUpcoming();

    // Restore quick tag panel from localStorage if it was previously open. Forced: whatever
    // is cached predates this session, and the resource may have been edited since.
    if (this.quickTagPanelOpen) {
      if (!deferDetails) this.fetchResourceDetails(undefined, true);
      this.fetchSuggestedTags(undefined, true);
    }
  },

  _preloadUpcoming() {
    const ahead = this._preloadAheadCount || 5;
    const end = Math.min(this.items.length, this.currentIndex + 1 + ahead);
    for (let i = this.currentIndex + 1; i < end; i++) {
      const item = this.items[i];
      if (!item || !this.isImage(item.contentType)) continue;
      if (this._preloadedUrls.has(item.viewUrl)) continue;
      // A preloaded GIF would download and animate off-screen and then download again for the
      // Worker. An animation candidate is preloaded only once it is known to be still.
      if (animKindOf(item.contentType) && !this._animPreloadable(item)) continue;
      this._preloadImage(item);
    }
    // Cap retained references so the cache cannot grow unboundedly during long sessions.
    // Keep _preloadedUrls in lock-step with the retained images: evicting a URL also lets
    // it be re-preloaded later if the user navigates back to it (BH: L6).
    const cap = (this._preloadAheadCount || 5) * 6;
    if (this._preloadedImages.length > cap) {
      const removed = this._preloadedImages.splice(0, this._preloadedImages.length - cap);
      for (const img of removed) {
        this._preloadedUrls.delete(img._viewUrl);
      }
    }

    // Warm tag details for the same upcoming window so navigating to a neighbour
    // paints quick-slot colors instantly instead of round-tripping per image.
    this._preloadDetailsUpcoming();
  },

  _preloadImage(item) {
    if (this._preloadedUrls.has(item.viewUrl)) return;
    this._preloadedUrls.add(item.viewUrl);
    const img = new Image();
    img.decoding = 'async';
    // Track the (relative) viewUrl separately: img.src resolves to an absolute URL,
    // so we cannot use it to delete the matching entry from _preloadedUrls (BH: L6).
    img._viewUrl = item.viewUrl;
    img.src = item.viewUrl;
    this._preloadedImages.push(img);
  },

  _preloadDetailsUpcoming() {
    // Only warm details that the tagging UI will actually display. When no panel is
    // open these fetches would be pure waste (mirrors open()'s panel-gated fetch).
    if (!this.quickTagPanelOpen && !this.editPanelOpen && !this.versionPanelOpen) return;

    const ahead = this._preloadAheadCount || 5;
    const end = Math.min(this.items.length, this.currentIndex + 1 + ahead);
    for (let i = this.currentIndex + 1; i < end; i++) {
      const item = this.items[i];
      if (!item || !item.id) continue;
      // Tags apply to images and videos alike, so unlike bitmap preload this does
      // not filter by content type.
      if (this.detailsCache.has(item.id)) continue;
      if (this._detailsInFlight.has(item.id)) continue;

      this._detailsInFlight.add(item.id);
      const generation = this._detailsGeneration(item.id);
      const session = this._session;
      const { ready } = abortableFetch(`/resource.json?id=${item.id}&slots=lightbox`);
      ready
        .then(response => (response.ok ? response.json() : null))
        .then(data => {
          if (!data) return;
          // close() cleared the cache so the next session never paints old details; a
          // prefetch that resolves after it must not put them back.
          if (session !== this._session) return;
          // A write to this resource landed while the prefetch was in flight, so this
          // response predates it. Caching it would quietly put the pre-write tags back, and
          // the panel would show the user's change undoing itself when they navigate here.
          if (!this._mayCommitDetails(item.id, generation)) return;
          const details = data.resource || data;
          // Respect the same cache cap fetchResourceDetails enforces.
          if (this.detailsCache.size > 100) {
            const oldestId = this.detailsCache.keys().next().value;
            this.detailsCache.delete(oldestId);
            this.versionsCache?.delete(oldestId);
          }
          this.detailsCache.set(item.id, details);
          // An upcoming item may have been re-versioned or renamed since the DOM was rendered;
          // patch it now so arriving there shows the current bitmap and name, not last page
          // load's. Never the on-screen item, so this cannot disturb what is being viewed.
          this._syncItemFromDetails(details);
          this._cacheVersions?.(item.id, data.versions);
        })
        .catch(() => { /* background prefetch: a real navigation will refetch on demand */ })
        // close() cleared the set; a stale prefetch must not delete the next session's marker.
        .finally(() => { if (session === this._session) this._detailsInFlight.delete(item.id); });
    }
  },

  // Same URL, so nothing reloads and a bookmarked or shared link is unchanged; the marker
  // rides on the page's own state so a component that stored something there keeps it.
  // An entry that already carries a marker is one a closed viewer left behind (the page was
  // reloaded, or left through a link inside the viewer, with the viewer open): reuse it rather
  // than stacking another entry Back would have to step through.
  _pushHistoryEntry() {
    this._historyToken = `${Date.now()}:${Math.random()}`;
    try {
      // No state of its own (the usual case) is an empty one, not a value to keep aside.
      const state = history.state ?? {};
      this._historyReused = !!state?.mahLightbox;
      if (this._historyReused) {
        history.replaceState({ ...state, mahLightbox: this._historyToken }, '');
      } else {
        const plain = state && Object.getPrototypeOf(state) === Object.prototype;
        history.pushState(plain ? { ...state, mahLightbox: this._historyToken }
          : { mahLightbox: this._historyToken, previousState: state }, '');
      }
    } catch {
      this._historyToken = null;
    }
    this._stampHistoryItem();
  },

  // Forward onto an entry a closed viewer left ahead of the page: take it over rather than
  // push another, so Back closes this session too.
  _adoptHistoryEntry(token) {
    this._historyToken = token;
    this._historyReused = false;
    this._stampHistoryItem();
  },

  // Records the image on screen in our entry while it is the current one, so Forward back onto
  // it (after Back or Escape) can reopen on that image. Kept current as the reader steps,
  // because Back leaves the entry before close() runs.
  _stampHistoryItem() {
    const id = this.getCurrentItem()?.id;
    if (!this._historyToken || id == null) return;
    try {
      if (history.state?.mahLightbox !== this._historyToken || history.state.mahLightboxItem === id) return;
      history.replaceState({ ...history.state, mahLightboxItem: id }, '');
    } catch { /* history unavailable: Forward then steps back off the entry */ }
  },

  // Reopen as a click on the image's thumbnail would, so its gallery (scope, source container,
  // standalone) is rebuilt the same way. With no such thumbnail on the page (deleted, filtered
  // out, paged past inside the viewer) there is nothing to show, so step back off the entry
  // rather than leave Forward on a page that looks unchanged.
  async _reopenFromHistory(state) {
    const id = state.mahLightboxItem;
    const generation = ++this._historyReopens;
    // A page that renders its list again on this traversal (MRQL re-runs the entry's query)
    // starts that in its own popstate listener, after this one. Look only once it has: the
    // page still shows the other query, which can list this image among other neighbours.
    // A Run started meanwhile replaces the render, so wait for whichever is current.
    await new Promise(resolve => setTimeout(resolve));
    for (let rendering = listRendering(); rendering; rendering = listRendering()) {
      await rendering;
      await new Promise(resolve => setTimeout(resolve));
    }
    // The reader may have opened the viewer, or traversed again (even back onto this entry,
    // which a newer call is now handling), while it rendered.
    if (generation !== this._historyReopens || this.isOpen || history.state?.mahLightbox !== state.mahLightbox) return;
    const thumbnail = this._historyThumbnail(id);
    const contentType = thumbnail?.dataset.contentType ?? '';
    if (isViewerType(contentType)) {
      this._historyAdopt = state.mahLightbox;
      try {
        this.openFromClick({ currentTarget: thumbnail, preventDefault() {} }, id, contentType);
      } finally {
        this._historyAdopt = null;
      }
    }
    if (!this.isOpen) this._goBackOffEntry();
  },

  _historyThumbnail(id) {
    if (id == null) return null;
    const selector = `[data-lightbox-item][data-resource-id="${id}"]`;
    // The gallery the session was opened from first: a resource listed twice (a Group's own
    // and related resources) would otherwise reopen among the other gallery's neighbours.
    const gallery = this._historyGallery?.isConnected ? this._historyGallery : null;
    const list = findListContainer(document);
    // The list's own image before one in a card's [gallery], which has other neighbours.
    const own = list && ownLightboxLinks(list).find(link => link.dataset.resourceId === String(id));
    return gallery?.querySelector(selector) ?? own ?? document.querySelector(selector);
  },

  // Back (or Forward) moved off our entry while the viewer is open: close without touching
  // history again, since the browser already popped it.
  _onHistoryPop() {
    if (this._historyBackPending) {
      // The traversal close() asked for: nothing to close. Now it is safe to push for a
      // viewer opened in the meantime.
      this._historyBackPending = false;
      if (this._historyPushDeferred) {
        this._historyPushDeferred = false;
        if (this.isOpen) this._pushHistoryEntry();
      }
      return;
    }
    if (!this.isOpen) {
      if (history.state?.mahLightbox) this._reopenFromHistory(history.state);
      return;
    }
    if (!this._historyToken) return;
    if (history.state?.mahLightbox === this._historyToken) return;
    this._historyToken = null;
    this.close();
  },

  // Closed from the viewer itself (Escape, the close button, a click beside the image): drop
  // the entry open() pushed, so the next Back leaves the page as the user expects. Skipped
  // when something else has pushed on top of ours since, because going back would undo that.
  _popHistoryEntry() {
    const token = this._historyToken;
    this._historyToken = null;
    if (!token || history.state?.mahLightbox !== token) return;
    if (this._historyReused) {
      const { mahLightbox, mahLightboxItem, ...rest } = history.state;
      history.replaceState(rest, '');
      return;
    }
    this._goBackOffEntry();
  },

  _goBackOffEntry() {
    this._historyBackPending = true;
    history.back();
    // A traversal that never reaches this document (throttled, or nothing to go back to)
    // must not leave every later open() waiting for it.
    clearTimeout(this._historyBackTimer);
    this._historyBackTimer = setTimeout(() => {
      if (!this._historyBackPending) return;
      this._historyBackPending = false;
      if (this._historyPushDeferred) {
        this._historyPushDeferred = false;
        if (this.isOpen) this._pushHistoryEntry();
      }
    }, 1000);
  },

  // Re-parents the live region (same element, so anything that queries it keeps working).
  _moveLiveRegion(parent) {
    const region = this.liveRegion;
    if (region && parent && region.parentNode !== parent) parent.appendChild(region);
  },

  close() {
    // Back closes without moving focus, so a Name or Description edit would only blur once
    // the panel is gone, after the details its save reads have been dropped. Blurring now
    // saves it the way the close button's own focus change does.
    const active = document.activeElement;
    if (active?.closest?.('[data-edit-panel]') && ['INPUT', 'TEXTAREA'].includes(active.tagName)) {
      active.blur();
    }
    this._popHistoryEntry();
    this.resetDisplayedVersion?.(false);
    this.versionPanelOpen = false;
    this.versionsCache?.clear();
    if (this.detailsAborter) {
      this.detailsAborter();
      this.detailsAborter = null;
    }
    this.pauseCurrentVideo();
    this._rememberClosedVideo();
    this.cancelAudioCoverRetries();
    this.dismissFrameCard?.();

    if (this.isFullscreen) {
      if (document.exitFullscreen) {
        document.exitFullscreen().catch(() => {});
      } else if (document.webkitExitFullscreen) {
        document.webkitExitFullscreen();
      }
      this.isFullscreen = false;
    }

    // Back reaches here with the entity picker a quick slot opened still up (Escape cannot:
    // the picker takes it). Left open, it would sit over the page with nothing to confirm into.
    const picker = window.Alpine?.store('entityPicker');
    if (picker?.isOpen) picker.close();

    if (this.editPanelOpen) {
      this.closeEditPanel();
    }

    if (this.quickTagPanelOpen) {
      this.closeQuickTagPanel();
    }

    // Defensive: never leave the crop overlay's focus trap active behind a
    // hidden viewer. Not reachable through the UI today (the overlay covers the
    // close affordances), but keeps close() self-healing like the panels above.
    if (this.cropOpen) {
      this.closeCrop();
    }

    // When an in-place edit (crop/rotate) happened with no panel open, the
    // panel-close paths above never ran, so refresh the underlying gallery here
    // so its now-stale thumbnail reflects the new version.
    if (!this.editPanelOpen && !this.quickTagPanelOpen && this.needsRefreshOnClose) {
      this.needsRefreshOnClose = false;
      this.refreshPageContent();
    }

    // Give the page its own gallery back after a standalone item.
    //
    // Without this, opening the detail page's main preview and closing it leaves
    // `items` holding that one resource — so a later click on a series-sibling
    // card would miss the lookup, take the standalone branch itself, and lose
    // sibling-to-sibling navigation for the rest of the page's life.
    if (this._itemsBeforeStandalone) {
      const restore = this._itemsBeforeStandalone;
      this._itemsBeforeStandalone = null;
      this.items = restore;
    }
    // The items alone are not the whole context: openFromClick also blanked `baseUrl` and
    // collapsed the page cursor to a single page with no neighbours. Restoring only `items`
    // leaves the page's own gallery unable to load any further page for the rest of its life.
    if (this._paginationBeforeStandalone) {
      const parked = this._paginationBeforeStandalone;
      this._paginationBeforeStandalone = null;
      this._restorePaginationContext(parked);
    }

    this.isOpen = false;
    this.loading = false;
    this.resetZoom();

    const savedY = this._savedScrollY;
    document.body.style.position = '';
    document.body.style.top = '';
    document.body.style.left = '';
    document.body.style.right = '';
    document.body.style.overflow = '';
    // Restore overscroll behavior
    document.body.style.overscrollBehaviorX = this._savedOverscrollBehaviorX ?? '';
    window.scrollTo(0, savedY);

    if (this.requestAborter) {
      this.requestAborter();
      this.requestAborter = null;
    }
    // A probe, conversion or poster lookup belongs to this viewing; the stalled-load timer too;
    // so does an animation's Worker and its decoded frames.
    this._animTeardown();
    this._cancelMediaWork();
    this._clearStallWatch();

    // Release the preloaded-image cache so decoded bitmaps are not held between sessions.
    // (`items`/`loadedPages` are reassigned wholesale by every open() path, so they do not
    // leak across sessions; they only grow within a single uninterrupted paging session — BH: L7.)
    this._preloadedUrls.clear();
    // A prefetch still out belongs to this session and will be dropped when it lands; it must
    // not stop the next session from warming the same item.
    this._detailsInFlight?.clear();
    this._preloadedImages = [];

    // Detail and suggestion snapshots describe a moment in time, and the next session can be
    // an hour and a dozen edits later — made on the resource page, in another tab, by a bulk
    // action or by a background job. Revalidation would correct them a round-trip after they
    // were painted; dropping them means the next session never paints them at all.
    // The write-generation maps are deliberately left alone: a write may still be in flight,
    // and clearing its generation is what would let its stale in-flight GET commit.
    this.detailsCache.clear();
    this._session++;
    // Versions can be the only open panel, so neither side-panel close path necessarily
    // cleared this snapshot. A later session must not mistake its old Current for today's.
    this.resourceDetails = null;
    this._suggestedCache.clear();
    this.writeErrors = { name: {}, description: {}, tags: {} };

    // A bare .focus() is silently a no-op on a detached node, and the thumbnail
    // that opened the viewer is often gone by now — an in-place crop or rotate
    // calls refreshPageContent(), which morphs the whole list. restoreFocus
    // checks isConnected and parks on the list instead of dropping to <body>.
    //
    // Deferred, and that is load-bearing: `this.isOpen = false` above only
    // schedules Alpine's teardown, so a synchronous restore lands while the
    // viewer is still mounted and x-trap is still active — the trap's focusin
    // guard pulls focus straight back in and the reader ends on <body> when the
    // subtree finally goes. Measured settling on BODY for 1.6s before this.
    // Two frames, because the trap releases on its own timer.
    // Where Forward looks first to reopen this session (see _reopenFromHistory).
    this._historyGallery = this.triggerElement?.closest?.('[data-lightbox-scope], [data-lightbox-source]') ?? null;
    if (this.triggerElement) {
      const trigger = this.triggerElement;
      this.triggerElement = null;
      const session = this._session;
      const leaving = document.activeElement;
      requestAnimationFrame(() => {
        requestAnimationFrame(() => this._returnFocus(trigger, session, leaving));
      });
    }

    // The region sits inside the modal dialog while it is open (VoiceOver can ignore a live
    // region outside an aria-modal dialog). The dialog is about to be hidden, and a region
    // inside a hidden dialog never speaks, so it goes back to the body before this message.
    this._moveLiveRegion(document.body);
    this.announce('Media viewer closed');

    requestAnimationFrame(() => {
      window.scrollTo(0, savedY);
    });
  },

  // A refresh can be rebuilding the list by now: a save Back made lands within these frames on
  // a fast server, and MRQL's re-run tears the cards down at once. That refresh started while
  // focus was on <body>, so it will not put it back itself. Wait for it, then put the reader on
  // the same resource's new thumbnail, unless they have moved somewhere since. A session the
  // reader has reopened (and perhaps closed) since owns focus instead. So does a Tab or click
  // that put the reader on the page in the frame between x-trap letting go and this return
  // (the trap holds focus in the viewer through the first). Not counted as the reader's doing:
  // focus anywhere in a dialog (the viewer stays painted through a side panel's leave
  // transition, and closing that panel puts focus on its toggle), nor focus close() found on
  // the page (a viewer Forward reopened, which the trap did not move it out of).
  async _returnFocus(trigger, session, leaving = null) {
    const current = () => session === this._session && !this.isOpen;
    const moved = visibleFocus();
    if (!current()) return;
    if (moved && moved !== trigger && moved !== leaving && !moved.closest?.('[role="dialog"]')) return;
    if (!this._pageRefresh) {
      this._refocusInList(trigger);
      return;
    }
    if (trigger.isConnected) restoreFocus(trigger);
    await this._pageRefresh;
    await new Promise(resolve => requestAnimationFrame(resolve));
    if (current() && !focusedElement()) this._refocusInList(trigger);
  },

  async next({ prefix = '', canAdvance } = {}) {
    if (this.pageLoading) return false;
    if (this.currentIndex === this.items.length - 1 && this.hasNextPage) {
      const loaded = await this.loadNextPage();
      // The tagging panel can close during pagination. Keep the fetched page
      // available for manual navigation, but cancel that automatic step.
      if (canAdvance && !canAdvance()) return false;
      if (loaded > 0) prefix += `Loaded ${loaded} more items. `;
    }
    if (this.currentIndex >= this.items.length - 1) return false;
    this._stepTo(this.currentIndex + 1, prefix);
    return true;
  },

  async prev() {
    if (this.pageLoading) return;

    if (this.currentIndex > 0) {
      this._stepTo(this.currentIndex - 1);
    } else if (this.hasPrevPage) {
      const prevItemCount = await this.loadPrevPage();
      if (prevItemCount > 0) {
        // Combine the load status with the position so it isn't clobbered (BH: M9).
        this._stepTo(prevItemCount - 1, `Loaded ${prevItemCount} previous items. `);
      }
    }
  },

  // Pausing and un-zooming happen here, once the index really moves. next()/prev() used to do
  // both up front, so ArrowRight on the last item (or a failed page load) stopped the video
  // and threw away the zoom while the viewer stayed where it was.
  _stepTo(index, announcePrefix = '') {
    this._rescueFocus();
    this.pauseCurrentVideo();
    this.resetZoom();
    this.currentIndex = index;
    this._stampHistoryItem();
    this._armMediaLoad();
    this.announcePosition(announcePrefix);
    this.scheduleMediaCheck();
    this._preloadUpcoming();
    this.onResourceChange();
  },

  _capturePaginationContext() {
    return {
      baseUrl: this.baseUrl,
      currentPage: this.currentPage,
      loadedPages: this.loadedPages,
      hasNextPage: this.hasNextPage,
      hasPrevPage: this.hasPrevPage,
      pageSize: this.pageSize,
      previewSeeded: this._previewSeeded,
      ownsPageGallery: this._ownsPageGallery,
    };
  },

  _restorePaginationContext(parked) {
    this.baseUrl = parked.baseUrl;
    this.currentPage = parked.currentPage;
    this.loadedPages = parked.loadedPages;
    this.hasNextPage = parked.hasNextPage;
    this.hasPrevPage = parked.hasPrevPage;
    this.pageSize = parked.pageSize;
    this._previewSeeded = parked.previewSeeded;
    this._ownsPageGallery = parked.ownsPageGallery;
  },

  // The cursor for growing the buffer is the edge of what is loaded, not `currentPage`.
  // `currentPage` moves backwards when the user pages back across a boundary, which made the
  // next forward press ask for a page already inside `items` and silently do nothing.
  _nextPageNumber() {
    if (!this.loadedPages.size) return (this.currentPage || 1) + 1;
    return Math.max(...this.loadedPages) + 1;
  },

  _prevPageNumber() {
    if (!this.loadedPages.size) return (this.currentPage || 1) - 1;
    return Math.min(...this.loadedPages) - 1;
  },

  announcePosition(prefix = '') {
    const item = this.getCurrentItem();
    this.announce(`${prefix}${item?.name || 'Media'}, ${this.currentIndex + 1} of ${this.items.length}${this._unsupportedNote(item)}`);
  },

  // The card for a type the viewer does not open says so through the live region, not a role of its own.
  _unsupportedNote(item) {
    return mediaKind(item) === 'unsupported' ? '. This file type cannot be displayed in this viewer. Download is available.' : '';
  },

  async loadNextPage() {
    // A preview-seeded buffer holds the page's 5-resource teaser, not a page of the endpoint,
    // so its first fetch is page 1 and it replaces rather than appends.
    const seeded = this._previewSeeded;

    this.pageLoading = true;
    this.announce('Loading more items...');

    try {
      const known = new Set(this.items.map(item => item.id));
      let page = seeded ? 1 : this._nextPageNumber();
      let addedCount = 0;
      let serverHasNext = false;
      let replacedPreview = false;
      let hopsExhausted = true;

      // A whole page can filter down to nothing when its resources are all non-media (PDFs,
      // archives). That is not the end of the gallery, so keep walking while the server still
      // reports a next page, rather than declaring "No more items" over the top of it.
      const MAX_HOPS = 20;
      for (let hop = 0; hop < MAX_HOPS; hop++) {
        const { items: newItems, hasNextPage } = await this.fetchPage(page);
        this.loadedPages.add(page);
        this.currentPage = page;
        serverHasNext = hasNextPage;

        if (seeded && !replacedPreview) {
          // Page 1 usually contains the preview, so replacing beats appending: the user gets
          // the endpoint's real ordering instead of a five-item teaser followed by a jump.
          //
          // "Usually" is doing work there. The preview comes from a bare Limit(5) with no
          // ORDER BY (pageLimitCustom, application_context/context.go:894) while the paging
          // endpoint sorts created_at desc, so on a collection larger than a page the two
          // need not overlap at all. Replacing then throws away the very item the user
          // clicked and drops them somewhere unrelated, so fall back to appending whenever
          // page 1 does not actually contain the anchor.
          const anchorId = this.getCurrentItem()?.id;
          const fresh = newItems.filter(item => !known.has(item.id));
          replacedPreview = true;
          this._previewSeeded = false;

          if (anchorId == null || newItems.some(item => item.id === anchorId)) {
            this.items = newItems;
            this._reanchorIndex(anchorId);
            known.clear();
            newItems.forEach(item => known.add(item.id));
          } else {
            this.items = [...this.items, ...fresh];
            fresh.forEach(item => known.add(item.id));
          }

          addedCount += fresh.length;
          // Only stop if this actually produced a forward step. Page 1 can contain the
          // anchor at its very last position, in which case the caller still cannot advance
          // and the keypress would be wasted; keep hopping to page 2 instead.
          if (fresh.length && this.currentIndex < this.items.length - 1) {
            hopsExhausted = false;
            break;
          }
        } else {
          const added = newItems.filter(item => !known.has(item.id));
          added.forEach(item => known.add(item.id));
          if (added.length) {
            this.items = [...this.items, ...added];
            addedCount += added.length;
            hopsExhausted = false;
            break;
          }
        }

        if (!hasNextPage) {
          hopsExhausted = false;
          break;
        }
        page++;
      }

      this.hasNextPage = serverHasNext;

      // Bounded so a pathological run of non-media pages cannot spin. Say so rather than
      // presenting the give-up as the end of the gallery; hasNextPage is still set above, so
      // pressing again resumes from where this left off.
      if (hopsExhausted) {
        this.announce(`No media found in the next ${MAX_HOPS} pages. Press again to keep looking.`);
        return 0;
      }

      if (addedCount === 0) {
        if (!serverHasNext) this.announce('No more items');
        return 0;
      }

      // The "loaded N more" status is announced (combined with position) by next() so it
      // is not immediately clobbered by the position announcement (BH: M9).
      return addedCount;
    } catch (err) {
      if (err.name !== 'AbortError') {
        console.error('Failed to load next page:', err);
        this.announce('Failed to load more items');
      }
      return 0;
    } finally {
      this.pageLoading = false;
    }
  },

  async loadPrevPage() {
    const prevPage = this._prevPageNumber();
    if (prevPage < 1) {
      this.hasPrevPage = false;
      return 0;
    }

    this.pageLoading = true;
    this.announce('Loading previous items...');

    try {
      const known = new Set(this.items.map(item => item.id));
      const { items: newItems } = await this.fetchPage(prevPage);
      // Page boundaries shift when a resource is added or removed while the viewer is open,
      // so the same resource can come back on two different pages. Prepending it twice would
      // show it twice and put the anchor arithmetic below out by one.
      const added = newItems.filter(item => !known.has(item.id));

      this.loadedPages.add(prevPage);
      // Track the page the user is now viewing, matching loadNextPage. Without this the
      // backward-pagination boundary stalls for one keypress (BH: M1).
      this.currentPage = prevPage;
      this.hasPrevPage = prevPage > 1;

      if (added.length === 0) return 0;

      this.items = [...added, ...this.items];
      this.currentIndex += added.length;

      // Status announced (combined with position) by prev() to avoid clobbering (BH: M9).
      return added.length;
    } catch (err) {
      if (err.name !== 'AbortError') {
        console.error('Failed to load previous page:', err);
        this.announce('Failed to load previous items');
      }
      return 0;
    } finally {
      this.pageLoading = false;
    }
  },

  async fetchPage(pageNum) {
    if (this.requestAborter) {
      this.requestAborter();
    }

    const url = new URL(this.baseUrl, window.location.origin);
    url.searchParams.set('page', pageNum);

    const jsonUrl = url.pathname + '.json' + url.search;

    const { abort, ready } = abortableFetch(jsonUrl);
    this.requestAborter = abort;

    const response = await ready;
    if (!response.ok) {
      throw new Error(`Failed to fetch page: ${response.status}`);
    }
    const data = await response.json();
    this.requestAborter = null;

    const resources = data.resources || [];
    const pagination = data.pagination || {};
    const hasNextPage = pagination.NextLink?.Selected === true;

    const items = resources
      .filter(r => isViewerType(r.ContentType))
      .map(r => {
        const versionParam = r.Hash ? `&v=${r.Hash}` : '';
        return {
          id: r.ID,
          viewUrl: `/v1/resource/view?id=${r.ID}${versionParam}`,
          contentType: r.ContentType,
          name: r.Name || '',
          hash: r.Hash || '',
          width: r.Width || 0,
          height: r.Height || 0,
          ownerName: r.Owner?.Name || '',
          ownerId: r.Owner?.ID || 0
        };
      });

    return { items, hasNextPage };
  },

  // Content type helpers
  isImage(contentType) {
    return mediaKind({ contentType }) === 'image';
  },

  isSvg(contentType) {
    return mediaKind({ contentType }) === 'svg';
  },

  isVideo(contentType) {
    return mediaKind({ contentType }) === 'video';
  },

  // The kind of the item on screen (see mediaKind.js).
  currentMediaKind() {
    return mediaKind(this.getCurrentItem());
  },

  // Zoom, pan and pinch apply to still media only: the <img> and <object> branches. A file the
  // viewer could not show (unplayable card, load error) has no picture to zoom, only the poster
  // or placeholder the card draws.
  isZoomable() {
    const kind = this.currentMediaKind();
    if (kind !== 'image' && kind !== 'svg') return false;
    const state = this._mediaStateFor(this.getCurrentItem());
    return state !== 'unplayable' && state !== 'error';
  },

  // The label the media-error announcement uses for the item's kind.
  _mediaTypeLabel(item) {
    const kind = mediaKind(item);
    return kind === 'video' ? 'video' : kind === 'audio' ? 'audio' : kind === 'svg' ? 'SVG' : 'image';
  },

  getCurrentItem() {
    return this.items[this.currentIndex];
  },

  // True when the item under currentIndex is the one that failed to load. Keyed on the id so
  // it clears by itself the moment the user navigates elsewhere.
  hasMediaError() {
    return this._mediaStateFor(this.getCurrentItem()) === 'error';
  },

  // The recorded state for the item's displayed URL; 'loading' when the record belongs to
  // another URL (another item, or another version of this one).
  _mediaStateFor(item) {
    const url = displayedUrl(item);
    return url && this.mediaStateUrl === url ? this.mediaState : 'loading';
  },

  _setMediaState(item, state) {
    const url = displayedUrl(item);
    // Another file takes the state: the converted copy and cover of the previous one go.
    if (url !== this.mediaStateUrl) this._dropFallbackAssets();
    if (state !== this.mediaState) this._rescueFocus();
    this.mediaState = state;
    this.mediaStateUrl = url;
  },

  // The media loaded. A converted preview or a novideo card is already the presentation, so the
  // state stays; the load only ends the spinner.
  _markMediaReady(item) {
    const state = this._mediaStateFor(item);
    if (state === 'converted' || state === 'novideo') return;
    this._setMediaState(item, 'ready');
    this._animAfterImageLoad?.();
  },

  _resetMediaState() {
    this._dropFallbackAssets();
    this.mediaState = 'loading';
    this.mediaStateUrl = '';
  },

  // Arm the media spinner for the item now on screen, unless that item is the one already
  // known to have failed. "This item is showing" is not the same question as "this item is
  // loading", and the media element is reused across opening and closing the viewer: when the
  // same item is reopened its URL is unchanged, so no request goes out and no @load or @error
  // ever arrives to clear the flag. Arming there left the spinner turning on top of the
  // "Could not load ..." message for good (repro: close and reopen on a deleted file).
  // Navigating away and back does change the URL, so it still re-requests and still retries.
  _armMediaLoad() {
    this._cancelMediaWork();
    const state = this._mediaStateFor(this.getCurrentItem());
    // A state with a presentation of its own needs no spinner: the card has no element left to
    // load, and a converted copy or novideo layout is rebuilt from what was kept.
    this.loading = !['error', 'unplayable', 'converted', 'novideo'].includes(state);
    this._armStallWatch();
    // Whatever is now displayed may be an animation: decide, and start its runtime.
    this._animBegin();
  },

  // The URL a media element is actually showing, as an absolute URL. <object> carries it on
  // `data` rather than `src`, so reading only src/currentSrc left every SVG event unfenced.
  // Use the IDL property, never getAttribute('data'): the attribute is the raw relative
  // string from the template, which never equals the resolved URL we compare it against.
  _mediaEventUrl(event) {
    return this._mediaElementUrl(event?.target);
  },

  _mediaElementUrl(el) {
    if (!el) return '';
    return el.currentSrc || el.src || el.data || '';
  },

  // The media element is reused across navigation, so an event queued for the previous item
  // can run after the swap. Acting on it would clear the new item's spinner early or flag a
  // perfectly good image as broken. Fails open: when either URL is unknown we handle the
  // event, because a stuck spinner is worse than a mis-attributed one.
  _isEventForCurrentMedia(event) {
    const wanted = this.currentDisplayedUrl();
    const actual = this._mediaEventUrl(event);
    if (!wanted || !actual) return true;
    return new URL(wanted, document.baseURI).href === actual;
  },

  onMediaLoaded(event) {
    if (!this._isEventForCurrentMedia(event)) return;
    this.loading = false;
    this._markMediaReady(this.getCurrentItem());
    // Re-clamp against the bitmap that just arrived. Pan bounds come from the live media
    // element, so a pan still holding limits computed for the previous image can translate
    // this one outside the media column and read as a blank viewer.
    this.constrainPan();
  },

  onMediaError(event) {
    if (!this._isEventForCurrentMedia(event)) return;
    const item = this.getCurrentItem();
    // An element the browser cannot decode or play may still be shown another way: probe the
    // file, then convert it or show the fallback card. The spinner stays while that runs.
    if (this._tryRecoverMediaError(event, item)) return;
    // A broken/404 media file otherwise leaves the spinner silently vanishing with no
    // signal to assistive tech that the load failed (BH: M8).
    this.loading = false;
    this._setMediaState(item, 'error');
    const mediaType = this._mediaTypeLabel(item);
    this.announce(`Failed to load ${mediaType}: ${item?.name || 'media'}`);
  },

  // This runs when the element was already complete before any @load could fire (a cached
  // bitmap), so it is a second success path and has to clear the error state too — otherwise
  // an error left by a previous item with the same id shows over media that did load.
  checkIfMediaLoaded(el) {
    if (!el) return;
    if (el.tagName === 'IMG' && el.complete) {
      // Same fence as the event handlers: a complete element may still be showing the
      // previous item's bitmap for a frame after the swap.
      if (!this._isElementShowingCurrentMedia(el)) return;
      const isSvg = this.currentMediaKind() === 'svg';
      if (isSvg || el.naturalWidth > 0) {
        this.loading = false;
        this._markMediaReady(this.getCurrentItem());
        return;
      }
    }
    if (el.tagName === 'OBJECT') {
      // The <object> is reused across navigation, so contentDocument still holds the PREVIOUS
      // SVG while the new one loads; clearing the spinner off that would present the old
      // drawing as the new one. Gate on the element's own `data` rather than on
      // contentDocument.URL: /v1/resource/view redirects to the stored file, so the loaded
      // document's URL is never the viewUrl we would be comparing it to, and that check could
      // only ever reject — which is exactly how it stranded the SVG spinner.
      if (el.contentDocument && this._isElementShowingCurrentMedia(el)) {
        this.loading = false;
        this._markMediaReady(this.getCurrentItem());
      }
      return;
    }
    if (el.tagName === 'VIDEO' && el.readyState >= 3) {
      if (!this._isElementShowingCurrentMedia(el)) return;
      this.loading = false;
      this._markMediaReady(this.getCurrentItem());
    }
    // preload="metadata" stops an audio element at HAVE_METADATA (1): it never fires
    // loadeddata, so metadata is "loaded" for the card.
    if (el.tagName === 'AUDIO' && el.readyState >= 1) {
      if (!this._isElementShowingCurrentMedia(el)) return;
      this.loading = false;
      this._markMediaReady(this.getCurrentItem());
    }
  },

  _isElementShowingCurrentMedia(el) {
    const wanted = this.currentDisplayedUrl();
    const actual = this._mediaElementUrl(el);
    if (!wanted || !actual) return true;
    return new URL(wanted, document.baseURI).href === actual;
  },

  // The element the current item's branch renders. A historical SVG renders in the <img> branch.
  _mediaElementSelector() {
    const kind = this.currentMediaKind();
    const tag = kind === 'video' ? 'video' : kind === 'audio' ? 'audio' : kind === 'svg' && !this.isHistoricalVersion?.() ? 'object' : 'img';
    return `[data-lightbox-media] ${tag}`;
  },

  scheduleMediaCheck() {
    requestAnimationFrame(() => {
      requestAnimationFrame(() => {
        const el = document.querySelector(this._mediaElementSelector());
        if (el) {
          this.checkIfMediaLoaded(el);
        }
      });
    });
  },

  restartVideo() {
    const player = document.querySelector('[role="dialog"] video, [role="dialog"] audio');
    if (!player) return;
    player.currentTime = 0;
    player.play();
  },

  // The viewer's <video> or <audio> on screen, if the current item has one.
  _currentPlayer() {
    return document.querySelector('[x-show="$store.lightbox.isOpen"] video, [x-show="$store.lightbox.isOpen"] audio');
  },

  pauseCurrentVideo() {
    const player = this._currentPlayer();
    if (player && !player.paused) {
      player.pause();
    }
  },

  // Play/Pause for the P key and the toolbar button. Returns false when nothing is playable.
  togglePlayback() {
    if (this.animMode) return this.toggleAnimation();
    const player = this._currentPlayer();
    if (!player) return false;
    this._videoStepSilence?.();
    if (player.paused) {
      // A refused or interrupted play() is not an error worth surfacing; the element's own
      // pause/play events keep mediaPlaying honest either way.
      player.play()?.catch(() => {});
      this.announce('Playing');
    } else {
      player.pause();
      this.announce('Paused');
    }
    return true;
  },

  // @play, @pause, @ended and @emptied on the <video>/<audio>: the toolbar button follows
  // the element, whoever started or stopped it (native controls included).
  syncPlaying(event) {
    const el = event?.target;
    this.mediaPlaying = !!el && !el.paused && !el.ended;
  },

  // The cover art 404s for a file with no embedded picture.
  audioCoverKey(item) {
    return item ? `${item.id}:${item.hash || ''}` : '';
  },

  // The placeholder shows while a cover is pinned as absent (the server said no-picture, which will
  // not change) or while a transient failure is cooling down (so the broken <img> is not left on
  // screen, yet the cover is asked for again after AUDIO_COVER_RETRY_MS).
  audioCoverMissingFor(item) {
    const key = this.audioCoverKey(item);
    if (this.audioCoverMissing[key]) return true;
    const retryAt = this.audioCoverRetryAt[key];
    return !!retryAt && Date.now() < retryAt;
  },

  audioCoverUrl(item) {
    return `/v1/resource/preview?id=${item?.id}&width=600&v=${encodeURIComponent(item?.hash || '')}&fallback=none`;
  },

  // The <img> cannot read the answer's body, so ask again with fetch: only the server's JSON
  // {"reason":"no-picture"} pins the placeholder for the session. A fetch that succeeds means the
  // cover is there now, so the placeholder is lifted at once and the <img> remounts. Anything else
  // (unavailable, a network error, a slow ffmpeg) keeps the placeholder for AUDIO_COVER_RETRY_MS;
  // a timer then drops the entry, which is what re-renders the card (Date.now() is not reactive).
  async onAudioCoverError(item) {
    const key = this.audioCoverKey(item);
    // A cover that fetches fine but still fails to render must not remount forever.
    this._audioCoverLifts = this._audioCoverLifts || {};
    const clear = () => this._clearAudioCoverRetry(key);
    this.audioCoverRetryAt = { ...this.audioCoverRetryAt, [key]: Date.now() + AUDIO_COVER_RETRY_MS };
    this._audioCoverTimers = this._audioCoverTimers || {};
    clearTimeout(this._audioCoverTimers[key]);
    this._audioCoverTimers[key] = setTimeout(clear, AUDIO_COVER_RETRY_MS);
    try {
      const response = await fetch(this.audioCoverUrl(item), { credentials: 'same-origin' });
      if (response.ok) {
        if ((this._audioCoverLifts[key] = (this._audioCoverLifts[key] || 0) + 1) <= 2) clear();
        return;
      }
      const reason = await response.json().then((body) => body?.reason, () => '');
      if (reason === 'no-picture') {
        clearTimeout(this._audioCoverTimers[key]);
        this.audioCoverMissing = { ...this.audioCoverMissing, [key]: true };
      }
    } catch {
      // Offline or aborted: the cool-down above stands.
    }
  },

  _clearAudioCoverRetry(key) {
    clearTimeout(this._audioCoverTimers?.[key]);
    if (!(key in this.audioCoverRetryAt)) return;
    const next = { ...this.audioCoverRetryAt };
    delete next[key];
    this.audioCoverRetryAt = next;
  },

  // Closing drops the cool-downs with the card they belong to; a reopen asks afresh.
  cancelAudioCoverRetries() {
    for (const timer of Object.values(this._audioCoverTimers || {})) clearTimeout(timer);
    this._audioCoverTimers = {};
    this._audioCoverLifts = {};
    this.audioCoverRetryAt = {};
  },

  // The media only renders while the viewer is open (lightbox.tpl), so closing
  // drops the video element and a reopen builds a new one. These carry across
  // what the kept element did: its volume and mute to whatever video opens
  // next, and, reopening the same file, its position and speed too (a media
  // load resets the speed, so another file starts at normal speed as it did).
  _rememberClosedVideo() {
    const video = this._currentPlayer();
    // A saved state that is still here was never restored onto this element
    // (restoreClosedVideo takes it once the element's metadata loads), so the
    // element holds only defaults: keep the saved one. An element merely loading
    // its next file after a navigation has none waiting and holds the live
    // volume and mute. With no video showing there is nothing newer to save.
    if (!video || this._closedVideo) return;
    this._closedVideo = this._mediaElementUrl(video)
      ? {
          url: this._mediaElementUrl(video),
          currentTime: video.currentTime,
          volume: video.volume,
          muted: video.muted,
          playbackRate: video.playbackRate,
        }
      : null;
  },

  restoreClosedVideo(video) {
    const saved = this._closedVideo;
    this._closedVideo = null;
    if (!saved) return;
    video.volume = saved.volume;
    video.muted = saved.muted;
    if (this._mediaElementUrl(video) !== saved.url) return;
    video.playbackRate = saved.playbackRate;
    video.currentTime = saved.currentTime;
  },
};
