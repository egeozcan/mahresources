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

export function templateEditorNav() {
  return {
    _root: null,
    _observer: null,
    _visible: null,
    // The link last clicked stays current while its own jump scrolls the page;
    // the reader's next scroll gesture hands marking back to the observer.
    _pinned: null,
    _unpin: null,

    init() {
      if (!('IntersectionObserver' in window)) return;
      const root = this.$root;
      this._root = root;
      const links = Array.from(root.querySelectorAll('a[data-nav-target]'));
      this._visible = new Set();
      const targets = links
        .map((link) => document.getElementById(link.dataset.navTarget))
        .filter(Boolean);
      if (!targets.length) return;
      this._observer = new IntersectionObserver((entries) => {
        for (const entry of entries) {
          if (entry.isIntersecting) this._visible.add(entry.target.id);
          else this._visible.delete(entry.target.id);
        }
        if (this._pinned) return;
        // The deepest link whose target is in view, in document order.
        let current = null;
        for (const link of links) {
          if (this._visible.has(link.dataset.navTarget)) current = link;
        }
        for (const link of links) {
          const on = link === current;
          if (on) link.setAttribute('aria-current', 'location');
          else link.removeAttribute('aria-current');
        }
      }, { rootMargin: '-48px 0px -40% 0px' });
      targets.forEach((target) => this._observer.observe(target));
      this._unpin = () => { this._pinned = null; };
      for (const type of ['wheel', 'touchmove', 'keydown']) window.addEventListener(type, this._unpin, { passive: true });
    },

    destroy() {
      if (this._observer) this._observer.disconnect();
      if (this._unpin) for (const type of ['wheel', 'touchmove', 'keydown']) window.removeEventListener(type, this._unpin);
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
    },

    _markNow(link) {
      this._pinned = link;
      (this._root || this.$root).querySelectorAll('a[data-nav-target]').forEach((other) => {
        if (other === link) other.setAttribute('aria-current', 'location');
        else other.removeAttribute('aria-current');
      });
    },
  };
}
