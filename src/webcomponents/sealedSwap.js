// Base of the shortcode blocks that page through themselves in place: a month
// of [calendar], a page of [mrql pager="true"].
//
// The server renders the block inside a host element carrying two sealed
// tokens, data-prev-token and data-next-token: the same shortcode for the
// previous and the next page. A button with the element's navAttr set to "prev"
// or "next" re-renders through /v1/shortcodes/deferred, the endpoint [lazy] and
// [reload] use, and the response is itself a whole host, which replaces this
// one.
//
// The swap goes through reloadInto, so the response first lands inside this
// host for a moment, as its direct child. That inner copy must do nothing when
// it connects there. A block nested on purpose, in a result of a pager, always
// has other markup in between.

import { reloadInto } from './deferredShortcodes.js';
import { focusedElement, parkFocus } from '../utils/focus.js';

function announce(message, assertive = false) {
  if (typeof window.mahAnnounce === 'function') window.mahAnnounce(message, { assertive });
}

export class SealedSwapElement extends HTMLElement {
  /** The attribute of a navigation button, whose value is "prev" or "next". */
  static navAttr = '';

  /** What the reader is told when the round trip failed. */
  static failure = '';

  /** What the reader is told about the page now shown. */
  statusText() {
    return '';
  }

  /** Where focus goes when the button that had it is gone. */
  focusTarget() {
    return this;
  }

  connectedCallback() {
    if (this._init) return;
    if (this.parentElement?.localName === this.localName) return;
    this._init = true;
    this._busy = false;
    this.addEventListener('click', (event) => this._onClick(event));
  }

  _onClick(event) {
    const { navAttr } = this.constructor;
    const button = event.target?.closest?.(`button[${navAttr}]`);
    if (!button || button.closest(this.localName) !== this || this._busy) return;
    const direction = button.getAttribute(navAttr);
    const token = direction === 'prev' ? this.dataset.prevToken : this.dataset.nextToken;
    if (!token) return;
    this._busy = true;
    return this._navigate(token, direction, button);
  }

  // The old page is still on screen.
  _failed(button) {
    this._busy = false;
    if (button.isConnected && !focusedElement()) button.focus();
    announce(this.constructor.failure, true);
  }

  async _navigate(token, direction, button) {
    let refused = false;
    let applied;
    // A reader who moved on while the page was loading keeps their place.
    let hadFocus = false;
    try {
      // A page morph keeps this host but rewrites its tokens; the response for
      // the old page must not land over the new one.
      const attr = direction === 'prev' ? 'data-prev-token' : 'data-next-token';
      const isStale = () => this.getAttribute(attr) !== token;
      applied = await reloadInto(this, this, token, isStale, (html) => {
        // An error marker or an "unavailable" comment: keep the page the reader
        // was looking at rather than replace it with that.
        const response = document.createElement('template');
        response.innerHTML = html;
        refused = !Array.from(response.content.children).some((el) => el.localName === this.localName);
        const focused = focusedElement();
        hadFocus = !focused || this.contains(focused);
        return !refused;
      });
    } catch (e) {
      this._failed(button);
      return;
    }
    if (refused) {
      this._failed(button);
      return;
    }
    if (applied === false) {
      // Something else took the content over (a page morph, an enclosing
      // [reload]); it owns what the reader sees now.
      this._busy = false;
      return;
    }

    const fresh = this.querySelector(`:scope > ${this.localName}`);
    this.replaceWith(fresh);
    if (hadFocus) {
      const same = Array.from(fresh.querySelectorAll(`button[${this.constructor.navAttr}="${direction}"]`)).find(
        (b) => b.closest(this.localName) === fresh,
      );
      if (same) same.focus();
      else parkFocus(fresh.focusTarget());
    }
    const status = fresh.statusText();
    if (status) announce(status);
  }
}
