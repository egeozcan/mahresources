// Custom element backing [mrql pager="true"]: the server renders one page of
// results with a "Result pages" bar under them, and Previous/Next swap in the
// page before or after it (sealedSwap.js).

import { SealedSwapElement } from './sealedSwap.js';

const TAG = 'mrql-pager';
const LABEL = 'Result pages';

export class MRQLPager extends SealedSwapElement {
  static navAttr = 'data-mrql-page';

  static failure = 'Could not load these results';

  connectedCallback() {
    const first = !this._init;
    super.connectedCallback();
    if (first && this._init) nameBars();
  }

  statusText() {
    return this.dataset.status || '';
  }

  focusTarget() {
    return this._bar() || this;
  }

  _bar() {
    return this.querySelector(':scope > nav');
  }

  // A morph gives the bar the server's name back, after this call.
  refreshFromMorph() {
    queueMicrotask(nameBars);
  }
}

// Each block is rendered on its own, so the server gives every bar the same
// name. Two landmarks with one name cannot be told apart in a list of them, so
// a later one is numbered.
function nameBars() {
  const taken = new Set();
  for (const bar of document.querySelectorAll(`${TAG} > nav`)) {
    if (!bar.parentElement._init) continue;
    let label = bar.getAttribute('aria-label');
    for (let n = 2; taken.has(label); n++) label = `${LABEL} (${n})`;
    taken.add(label);
    if (label !== bar.getAttribute('aria-label')) bar.setAttribute('aria-label', label);
  }
}

if (typeof customElements !== 'undefined' && !customElements.get(TAG)) {
  customElements.define(TAG, MRQLPager);
}
