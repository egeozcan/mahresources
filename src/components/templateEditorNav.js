// "On this page" for the template carrier editors: moves focus to the heading a
// link points at (the links are plain anchors, so they also work without JS) and
// marks the link of the section in view with aria-current="location".

// The heading a section link stands for: the h2 its aria-labelledby names, or the
// target itself when it is already a heading (the generator's h3).
function headingFor(target) {
  if (!target) return null;
  const labelledBy = target.getAttribute('aria-labelledby');
  return (labelledBy && document.getElementById(labelledBy)) || target;
}

// The reading line: a section is current once its top has passed this far down
// the viewport, so the section filling the screen is the one marked, not the
// next one peeking in at the bottom.
const READING_LINE = 0.25;

// The gestures that mean the reader is moving the page themselves: the next
// mark follows the scroll position again. pointerdown covers a scrollbar drag;
// hashchange covers the browser's Back and Forward between section links.
const UNPIN_EVENTS = ['wheel', 'touchmove', 'keydown', 'pointerdown', 'hashchange', 'popstate'];

// currentIndex picks the link to mark from the targets' top edges (viewport
// coordinates, in link order): the last one at or above the reading line, the
// first one at the top of the page, and at the bottom of the page the last one
// in view, since the final sections may never reach the line.
// The line never sits above where a jump lands, heading margin included (the page's scroll padding,
// which grows while a sticky review bar is on the page), or a section reached by
// its own link would read as not yet current.
export function currentIndex(tops, { viewport, atTop, atBottom, landing = 0 }) {
  if (!tops.length) return -1;
  if (atTop) return 0;
  // 64px past the landing point covers a section heading's own top margin.
  const line = Math.max(viewport * READING_LINE, landing + 64);
  let current = 0;
  tops.forEach((top, i) => { if (top <= line) current = i; });
  if (atBottom) {
    tops.forEach((top, i) => { if (top < viewport) current = Math.max(current, i); });
  }
  return current;
}

export function templateEditorNav() {
  return {
    _root: null,
    _links: null,
    _onScroll: null,
    _frame: 0,
    // The link last clicked stays current while its own jump scrolls the page;
    // the reader's next gesture hands marking back to the scroll position.
    _pinned: null,
    _unpin: null,

    init() {
      const root = this.$root;
      this._root = root;
      this._links = Array.from(root.querySelectorAll('a[data-nav-target]'))
        .filter((link) => document.getElementById(link.dataset.navTarget));
      if (!this._links.length) return;
      this._onScroll = () => {
        if (this._frame) return;
        this._frame = requestAnimationFrame(() => { this._frame = 0; this._markFromScroll(); });
      };
      window.addEventListener('scroll', this._onScroll, { passive: true });
      window.addEventListener('resize', this._onScroll, { passive: true });
      this._unpin = (event) => {
        if (event.type === 'pointerdown' && root.contains(event.target)) return;
        // The clicked link's own fragment jump fires hashchange too; that one
        // keeps the pin, or a short screen would mark the section above it.
        if ((event.type === 'hashchange' || event.type === 'popstate') && this._pinned
            && location.hash === `#${this._pinned.dataset.navTarget}`) return;
        this._pinned = null;
        if (event.type === 'hashchange' || event.type === 'popstate') this._onScroll();
      };
      for (const type of UNPIN_EVENTS) window.addEventListener(type, this._unpin, { passive: true });
      this._markFromScroll();
    },

    destroy() {
      if (this._onScroll) {
        window.removeEventListener('scroll', this._onScroll);
        window.removeEventListener('resize', this._onScroll);
      }
      if (this._frame) cancelAnimationFrame(this._frame);
      if (this._unpin) for (const type of UNPIN_EVENTS) window.removeEventListener(type, this._unpin);
    },

    _markFromScroll() {
      if (this._pinned || !this._links) return;
      // A link whose target is hidden (a collapsed panel) has no box to measure.
      const visible = this._links.filter((link) => document.getElementById(link.dataset.navTarget)?.getClientRects().length);
      const tops = visible.map((link) => document.getElementById(link.dataset.navTarget).getBoundingClientRect().top);
      const doc = document.documentElement;
      const i = currentIndex(tops, {
        viewport: window.innerHeight,
        atTop: window.scrollY <= 1,
        atBottom: window.scrollY + window.innerHeight >= doc.scrollHeight - 2,
        landing: parseFloat(getComputedStyle(doc).scrollPaddingTop) || 0,
      });
      this._setCurrent(i >= 0 ? visible[i] : null);
    },

    _setCurrent(current) {
      for (const link of this._links || []) {
        if (link === current) link.setAttribute('aria-current', 'location');
        else link.removeAttribute('aria-current');
      }
    },

    // The anchor scrolls (scroll-padding keeps it clear of the header); focus only
    // moves, so a screen reader lands on the heading without a second jump. The
    // browser's own fragment navigation runs after this click handler and would
    // clear focus from a target that is not focusable (the section), so focus moves
    // one task later.
    go(event) {
      // A modified click opens the link elsewhere; this tab stays as it is.
      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
      const link = event.currentTarget;
      const target = document.getElementById(link.dataset.navTarget);
      const heading = headingFor(target);
      if (!heading) return;
      setTimeout(() => heading.focus({ preventScroll: true }), 0);
      this._markNow(link);
    },

    goReview(event) {
      const heading = document.getElementById('tb-review-heading');
      if (!heading) return;
      event.preventDefault();
      if (!heading.hasAttribute('tabindex')) heading.setAttribute('tabindex', '-1');
      heading.scrollIntoView({ block: 'start', behavior: 'auto' });
      heading.focus({ preventScroll: true });
      // The review sits in the generator: its link is the one marked.
      const generate = (this._root || this.$root).querySelector('a[data-nav-target="editor-generate"]');
      if (generate) this._markNow(generate);
      else { this._pinned = null; this._markFromScroll(); }
    },

    _markNow(link) {
      this._pinned = link;
      if (!this._links) this._links = Array.from((this._root || this.$root).querySelectorAll('a[data-nav-target]'));
      this._setCurrent(link);
    },
  };
}
