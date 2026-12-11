/**
 * Alpine.js component for managing version comparison UI state.
 * Handles URL state for resource and version selection parameters.
 */
export function compareView(initialState) {
  return {
    // A pointer is pressed on the metadata region (revealInRegion)
    pointerHeld: false,
    r1: initialState.r1,
    v1: initialState.v1,
    r2: initialState.r2,
    v2: initialState.v2,

    /**
     * Updates the URL with current comparison state and navigates to it.
     * This triggers a full page reload to fetch new comparison data.
     */
    updateUrl() {
      const url = new URL(window.location);
      url.searchParams.set('r1', this.r1);
      url.searchParams.set('v1', this.v1);
      url.searchParams.set('r2', this.r2);
      url.searchParams.set('v2', this.v2);
      window.location.href = url.toString();
    },

    /**
     * Handles a selection in a resource picker.
     *
     * The new side's version is left at 0 rather than resolved here: the server
     * fills a missing version in and redirects, and it picks the version matching
     * `CurrentVersionID` rather than the highest number, because a merge can
     * transfer versions whose numbers are higher but describe different files.
     * Resolving it a second time in the browser is the same decision made twice,
     * and the two would drift — which is how a picker could land on a version the
     * server would not have chosen.
     *
     * Only the side that changed moves. Changing one side of a same-resource
     * comparison turns it into a cross-resource one, which is deliberate: it is
     * how you start one from a version panel, and the page now says so — the
     * heading, the breadcrumb and both pane labels name the two resources, and
     * the summary carries the cross-resource badge.
     *
     * @param {'left'|'right'} side - which picker fired
     * @param {object} change - the selector's change record
     */
    onSideSelected(side, change) {
      const added = change && change.added && change.added[0];
      if (!added || !added.raw) {
        // The page always compares two resources, so a side cannot be emptied.
        // Clearing the chip left an empty picker sitting over the comparison it
        // still described; reloading puts back what the page is actually showing.
        if (change && change.removed && change.removed.length) window.location.reload();
        return;
      }

      const resourceId = added.raw.ID;
      const currentId = side === 'left' ? this.r1 : this.r2;
      if (String(resourceId) === String(currentId)) return;

      // Only the side that changed loses its version. A version number means
      // something relative to its own resource, and the other side's resource has
      // not moved — so its number is as valid as it was, including when the pick
      // has brought both sides onto one resource. Clearing both there threw away
      // a choice the reader had already made and answered with the page's default
      // instead.
      if (side === 'left') {
        this.r1 = resourceId;
        this.v1 = 0;
      } else {
        this.r2 = resourceId;
        this.v2 = 0;
      }

      this.updateUrl();
    },

    onResource1Selected(change) {
      this.onSideSelected('left', change);
    },

    onResource2Selected(change) {
      this.onSideSelected('right', change);
    },

    /**
     * A comparison of three to six images: one slot's version picker changed.
     * Only that slot's `v<i>` moves; every other parameter, including a way back
     * to a Resource Reduction, is kept as it is.
     *
     * @param {number} slot - 1-based slot number
     * @param {string|number} version - the picked version number
     */
    setSlotVersion(slot, version) {
      const url = new URL(window.location.href);
      url.searchParams.set(`v${slot}`, String(version));
      window.location.href = url.toString();
    },

    /**
     * Scroll a control focused from the keyboard fully into a horizontal
     * scroll region. Chromium's own focus scroll leaves a control that is
     * already partly in view where it is, half clipped. Only the region
     * scrolls, never the page, and only for keyboard focus: a mouse focuses
     * on mousedown, and moving the target then would lose the click. A pointer
     * press is ruled out on its own (pointerHeld), since some browsers can be
     * set to draw a focus ring on mouse focus too.
     *
     * @param {HTMLElement} region - the scroll container
     * @param {Element} target - the element that took focus
     */
    revealInRegion(region, target) {
      if (target === region || this.pointerHeld || !target.matches(':focus-visible')) return;
      const box = region.getBoundingClientRect();
      const left = box.left + region.clientLeft;
      const right = left + region.clientWidth;
      const rect = target.getBoundingClientRect();
      // Wider than the region and already spanning it: nothing more would show
      if (rect.left < left && rect.right > right) return;
      if (rect.right > right) region.scrollLeft += Math.min(rect.right - right, rect.left - left);
      else if (rect.left < left) region.scrollLeft -= left - rect.left;
    },

    swapSides() {
      [this.r1, this.r2] = [this.r2, this.r1];
      [this.v1, this.v2] = [this.v2, this.v1];
      this.updateUrl();
    },

    /** Best-effort clipboard write. Reports whether it landed. */
    async copyText(value) {
      try {
        await navigator.clipboard.writeText(value);
        return true;
      } catch (e) {
        return false;
      }
    },
  };
}
