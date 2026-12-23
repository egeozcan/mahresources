// Custom element backing the [calendar] category-template shortcode: the server
// renders the month as a table, and Prev/Next swap in the month before or after
// it (sealedSwap.js).

import { SealedSwapElement } from './sealedSwap.js';

const TAG = 'calendar-shortcode';

export class CalendarShortcode extends SealedSwapElement {
  static navAttr = 'data-calendar-nav';

  static failure = 'Could not load the month';

  statusText() {
    return (this.querySelector('caption')?.textContent || '').replace(/\s+/g, ' ').trim();
  }
}

if (typeof customElements !== 'undefined' && !customElements.get(TAG)) {
  customElements.define(TAG, CalendarShortcode);
}
