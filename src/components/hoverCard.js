// hoverCard — a popover preview shown when hovering or focusing an entity link
// (group / resource / note). It fetches the /hovercard fragment (which reuses the
// list-card CustomAvatar + CustomSummary machinery) and positions a popover next
// to the trigger.
//
// Accessibility (WCAG 1.4.13, content on hover or focus):
//   - Dismissible: Escape closes the popover without moving the pointer.
//   - Hoverable:   the popover itself can be hovered without it disappearing.
//   - Persistent:  it stays until hover/focus leaves BOTH trigger and popover.
// The trigger gets role/aria wiring (aria-describedby → the tooltip) while open.
// A finger cannot hover: after a touch, mouseover and focus open nothing until a
// mouse or pen really moves or a key is pressed.
// Nor does a mouse that lies still: after a click or a key, a link that the page moves
// under it opens nothing until the mouse moves.
// The appear transition is suppressed under prefers-reduced-motion.

import { abortableFetch } from '../index.js';

const TRIGGER_SELECTOR =
  'a[href^="/group?id="], a[href^="/resource?id="], a[href^="/note?id="]';
const HREF_RE = /^\/(group|resource|note)\?id=(\d+)/;

const HOVER_DELAY = 500; // hover-intent delay (ms)
const FOCUS_DELAY = 120; // shorter delay for keyboard focus
const CLOSE_DELAY = 200; // grace period to move pointer trigger → popover
const POPOVER_ID = 'hovercard-popover';
const GAP = 8; // px between trigger and popover

/**
 * Whether hover previews are enabled. Reads the server-backed "showHoverPreviews"
 * UI setting, defaulting to on (including before the settings store hydrates).
 */
function previewsEnabled() {
  try {
    const store = window.Alpine && window.Alpine.store('savedSetting');
    const v = store && store.localSettings ? store.localSettings.showHoverPreviews : undefined;
    // Stored as boolean or "true"/"false" string; undefined → default on.
    if (v === undefined || v === null) return true;
    return v === true || v === 'true';
  } catch (e) {
    return true;
  }
}

function parseTrigger(el) {
  const href = el.getAttribute('href') || '';
  const m = href.match(HREF_RE);
  if (!m) return null;
  return { type: m[1], id: m[2] };
}

function entityFromSavedDetail(detail) {
  if (!detail) return null;
  if (detail.entityType && detail.entityId != null && detail.entityId !== '') {
    return { type: String(detail.entityType).toLowerCase(), id: String(detail.entityId) };
  }
  if (typeof detail.post === 'string' && detail.post) {
    try {
      const url = new URL(detail.post, window.location?.href || 'http://localhost');
      const match = url.pathname.match(/^\/v1\/(group|resource|note)\//i);
      const id = url.searchParams.get('id');
      if (match && id) {
        return { type: match[1].toLowerCase(), id: String(id) };
      }
    } catch {
      // Ignore malformed post URLs.
    }
  }
  return null;
}

// Exclude links that are part of the lightbox, or that live inside the popover
// itself (its own title link), from triggering a preview.
function isExcluded(el) {
  return (
    el.hasAttribute('data-lightbox-item') ||
    el.closest('[data-lightbox-item]') !== null ||
    el.closest('#' + POPOVER_ID) !== null ||
    el.closest('#shared-lightbox') !== null ||
    el.closest('[data-version-panel]') !== null
  );
}

// The part of the trigger that is actually on screen. An inline link around a
// long unbroken name (a URL, as resource names often are) wraps to many lines,
// and a line-clamped .card-title shows two of them: the link's bounding box
// still spans every hidden line, so the popover opened far below the visible
// title. Each ancestor that clips its overflow cuts the box down to what it
// shows. A trigger clipped away entirely keeps its own box.
export function visibleRect(trigger) {
  const r = trigger.getBoundingClientRect();
  let { top, bottom, left, right } = r;
  for (let p = trigger.parentElement; p && p !== document.body; p = p.parentElement) {
    const cs = getComputedStyle(p);
    if (cs.overflowX === 'visible' && cs.overflowY === 'visible') continue;
    const pr = p.getBoundingClientRect();
    if (cs.overflowY !== 'visible') {
      top = Math.max(top, pr.top);
      bottom = Math.min(bottom, pr.bottom);
    }
    if (cs.overflowX !== 'visible') {
      left = Math.max(left, pr.left);
      right = Math.min(right, pr.right);
    }
  }
  if (bottom <= top || right <= left) return r;
  return { top, bottom, left, right };
}

export function setupHoverCard() {
  // Announces that the delegated listeners are attached. A hover that lands before
  // that point is simply lost — nothing retries it — and `window.Alpine` being defined
  // is not a usable signal for that: it is assigned before Alpine.start() walks the
  // document, and this runs after. Waited on by e2e/tests/accessibility/20-a11y-hover-cards.spec.ts.
  document.documentElement.dataset.hovercardReady = '1';

  const reducedMotion =
    window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;

  const cache = new Map(); // "type:id" -> html string
  const versions = new Map(); // "type:id" -> monotonic invalidation count
  let popover = null;
  let openTimer = null;
  let closeTimer = null;
  let aborter = null;
  let currentTrigger = null; // the trigger the popover is currently displayed for
  let currentKey = null; // the "type:id" we are showing or pending to show
  let displayedKey = null; // the "type:id" whose HTML is currently painted in the popover

  function ensurePopover() {
    if (popover) return popover;
    popover = document.createElement('div');
    popover.id = POPOVER_ID;
    popover.className = 'hovercard-popover';
    popover.setAttribute('role', 'tooltip');
    // Base styles kept inline so the feature works without a CSS build step.
    Object.assign(popover.style, {
      position: 'fixed',
      zIndex: '9998',
      maxWidth: '320px',
      width: 'max-content',
      background: '#fff',
      border: '1px solid #e7e5e4',
      borderRadius: '0.5rem',
      boxShadow: '0 10px 25px -5px rgba(0,0,0,0.15), 0 8px 10px -6px rgba(0,0,0,0.1)',
      padding: '0.75rem',
      pointerEvents: 'auto',
      display: 'none',
      opacity: reducedMotion ? '1' : '0',
      transition: reducedMotion ? 'none' : 'opacity 120ms ease-out',
    });
    // Hoverable + persistent: hovering the popover keeps it open.
    popover.addEventListener('mouseenter', cancelClose);
    popover.addEventListener('mouseleave', scheduleClose);
    document.body.appendChild(popover);
    return popover;
  }

  function positionPopover(trigger) {
    const el = ensurePopover();
    const r = visibleRect(trigger);
    // Measure after content is set.
    const pw = el.offsetWidth;
    const ph = el.offsetHeight;
    const vw = window.innerWidth;
    const vh = window.innerHeight;

    // Prefer below; flip above if it would overflow the bottom.
    let top = r.bottom + GAP;
    if (top + ph > vh && r.top - GAP - ph >= 0) {
      top = r.top - GAP - ph;
    }
    // Left-align to the trigger; shift left if it would overflow the right edge.
    let left = r.left;
    if (left + pw > vw - 4) {
      left = Math.max(4, vw - 4 - pw);
    }
    if (left < 4) left = 4;

    el.style.top = Math.max(4, top) + 'px';
    el.style.left = left + 'px';
  }

  function clearDisplayed() {
    displayedKey = null;
    if (currentTrigger) {
      currentTrigger.removeAttribute('aria-describedby');
      currentTrigger = null;
    }
    if (popover) {
      popover.style.display = 'none';
      popover.style.opacity = reducedMotion ? '1' : '0';
      popover.innerHTML = '';
    }
  }

  function show(trigger, key, html) {
    const el = ensurePopover();
    if (currentTrigger && currentTrigger !== trigger) {
      currentTrigger.removeAttribute('aria-describedby');
    }
    el.innerHTML = html;
    el.style.display = 'block';
    displayedKey = key;
    // Hydrate Alpine directives / custom elements in the injected fragment.
    if (window.Alpine && typeof window.Alpine.initTree === 'function') {
      try {
        window.Alpine.initTree(el);
      } catch (e) {
        /* non-fatal */
      }
    }
    positionPopover(trigger);
    // Fade in on the next frame so the transition applies.
    if (!reducedMotion) {
      requestAnimationFrame(() => {
        if (displayedKey === key) {
          el.style.opacity = '1';
        }
      });
    }
    // A11y: associate the trigger with the tooltip while open.
    trigger.setAttribute('aria-describedby', POPOVER_ID);
    currentTrigger = trigger;
  }

  function fetchAndShow(trigger, key, type, id) {
    if (cache.has(key)) {
      show(trigger, key, cache.get(key));
      return;
    }
    if (aborter) aborter();
    const startVersion = versions.get(key) || 0;
    const { abort, ready } = abortableFetch(
      `/hovercard?type=${encodeURIComponent(type)}&id=${encodeURIComponent(id)}`,
    );
    aborter = abort;
    ready
      .then((r) => (r.ok ? r.text() : null))
      .then((html) => {
        if (aborter === abort) aborter = null;
        if (html == null) return;
        // Entity was mutated while this preview was in flight: never populate
        // the cache or paint stale HTML.
        if ((versions.get(key) || 0) !== startVersion) return;
        cache.set(key, html);
        // Only show if this is still the intended trigger (no newer hover won).
        if (currentKey === key) show(trigger, key, html);
      })
      .catch((err) => {
        if (err && err.name !== 'AbortError') {
          /* swallow: a failed preview must never disrupt the page */
        }
      });
  }

  function scheduleOpen(trigger, delay) {
    if (!previewsEnabled()) return;
    const info = parseTrigger(trigger);
    if (!info) return;
    const key = info.type + ':' + info.id;
    // Already open for this trigger — keep it and cancel any pending switch.
    if (displayedKey === key && popover && popover.style.display === 'block') {
      cancelOpen();
      cancelClose();
      if (aborter) {
        aborter();
        aborter = null;
      }
      currentKey = key;
      return;
    }
    cancelOpen();
    cancelClose();
    currentKey = key;
    openTimer = setTimeout(() => {
      openTimer = null;
      fetchAndShow(trigger, key, info.type, info.id);
    }, delay);
  }

  function cancelOpen() {
    if (openTimer) {
      clearTimeout(openTimer);
      openTimer = null;
    }
  }

  function cancelClose() {
    if (closeTimer) {
      clearTimeout(closeTimer);
      closeTimer = null;
    }
  }

  function close() {
    cancelOpen();
    cancelClose();
    if (aborter) {
      aborter();
      aborter = null;
    }
    currentKey = null;
    clearDisplayed();
  }

  function scheduleClose() {
    cancelClose();
    closeTimer = setTimeout(close, CLOSE_DELAY);
  }

  // --- Delegated listeners -------------------------------------------------

  // After a tap the browser sends a mouseover too, and the page may put the focus on
  // the next link of a list. The preview then covered what the next tap was for.
  // Only pointermove says that a mouse is back: pointerover comes with those as well.
  let touched = false;
  // The mouse has not moved since the last press or key, so what comes under it now was
  // moved there by the page, as when a form is saved and a list redraws.
  let still = false;

  function onPointer(e) {
    if (e.pointerType === 'touch') {
      touched = true;
      cancelOpen();
    } else {
      touched = false;
      still = e.type === 'pointerdown';
    }
  }

  function triggerFrom(target) {
    if (!target || typeof target.closest !== 'function') return null;
    const el = target.closest(TRIGGER_SELECTOR);
    if (!el || isExcluded(el)) return null;
    return el;
  }

  function onMouseOver(e) {
    if (touched || still) return;
    const t = triggerFrom(e.target);
    if (t) scheduleOpen(t, HOVER_DELAY);
  }

  function onMouseOut(e) {
    const t = triggerFrom(e.target);
    if (!t) return;
    // Ignore moves between the trigger's own child nodes (mouseout bubbles and
    // fires on every internal boundary) — only act on a real exit.
    if (e.relatedTarget && t.contains(e.relatedTarget)) return;
    // Leaving the trigger: if the pointer is heading into the popover, the
    // popover's own mouseenter cancels the close (hoverable). Otherwise close.
    if (openTimer) cancelOpen();
    scheduleClose();
  }

  function onFocusIn(e) {
    if (touched) return;
    const t = triggerFrom(e.target);
    if (t) scheduleOpen(t, FOCUS_DELAY);
  }

  function onFocusOut(e) {
    const t = triggerFrom(e.target);
    if (t) scheduleClose();
  }

  function onKeyDown(e) {
    touched = false;
    still = true;
    if (e.key === 'Escape' && (currentKey || displayedKey)) close();
  }

  function onScroll() {
    if (currentKey || displayedKey) close();
  }

  function onClick(e) {
    // A click on the trigger navigates; a click elsewhere dismisses.
    if (!e.target.closest || !e.target.closest('#' + POPOVER_ID)) close();
  }

  function onInlineEditSaved(e) {
    const entity = entityFromSavedDetail(e?.detail);
    if (!entity) return;
    const key = entity.type + ':' + entity.id;
    cache.delete(key);
    versions.set(key, (versions.get(key) || 0) + 1);
    if (currentKey === key) {
      close();
    } else if (displayedKey === key) {
      // Resource A is still painted on screen while another trigger B's hover
      // is pending: immediately clear A's stale HTML without cancelling B.
      clearDisplayed();
    }
  }

  document.addEventListener('pointerdown', onPointer, true);
  document.addEventListener('pointermove', onPointer, true);
  document.addEventListener('mouseover', onMouseOver);
  document.addEventListener('mouseout', onMouseOut);
  // Keyboard focus opens (shorter delay); blur closes with the same grace.
  document.addEventListener('focusin', onFocusIn, true);
  document.addEventListener('focusout', onFocusOut, true);
  // Dismissible: Escape closes without moving the pointer.
  document.addEventListener('keydown', onKeyDown);
  // Detached popovers are worse than none: close on scroll and on navigation.
  window.addEventListener('scroll', onScroll, true);
  document.addEventListener('click', onClick);
  // Inline edits (and lightbox renames) invalidate cached preview HTML and
  // reject any in-flight preview fetch started before the edit settled.
  window.addEventListener('inline-edit:saved', onInlineEditSaved);

  return function teardownHoverCard() {
    close();
    document.removeEventListener('pointerdown', onPointer, true);
    document.removeEventListener('pointermove', onPointer, true);
    document.removeEventListener('mouseover', onMouseOver);
    document.removeEventListener('mouseout', onMouseOut);
    document.removeEventListener('focusin', onFocusIn, true);
    document.removeEventListener('focusout', onFocusOut, true);
    document.removeEventListener('keydown', onKeyDown);
    window.removeEventListener('scroll', onScroll, true);
    document.removeEventListener('click', onClick);
    window.removeEventListener('inline-edit:saved', onInlineEditSaved);
    if (popover && popover.parentNode) {
      popover.parentNode.removeChild(popover);
      popover = null;
    }
  };
}
