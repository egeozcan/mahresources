/**
 * Playback speed for the viewer's <video> and <audio>
 * (docs/plans/2026-12-17-lightbox-media-compat.md, section E).
 *
 * The `<` and `>` keys and the Speed menu in the bottom bar pick from one table. The element is the
 * source of truth: its `ratechange` event (also fired by the native controls, and by a src change
 * resetting the rate) feeds `mediaRate`, which the button label and the menu's checked item read,
 * so the store never disagrees with what plays. Only a change the user made through this file's
 * methods is announced; a change from the native controls announces itself.
 *
 * All methods use `this` bound to the Alpine store.
 */

export const RATES = Object.freeze([0.25, 0.5, 0.75, 1, 1.25, 1.5, 2]);

const SAME = 1e-6;

/** "1x", "0.25x", "1.5x". */
export function rateLabel(rate) {
  return `${Number(rate)}x`;
}

/** The index of the table entry equal to `rate`, or -1 (a native control can set a rate the table lacks). */
export function nearestRateIndex(rate) {
  return RATES.findIndex((r) => Math.abs(r - rate) < SAME);
}

/**
 * The rate one step from `current` in `direction` (1 faster, -1 slower), from any starting rate.
 * `edge` is 'fastest' or 'slowest' when the step could not go further.
 */
export function nextRate(current, direction) {
  if (direction > 0) {
    const rate = RATES.find((r) => r > current + SAME);
    return rate === undefined ? { rate: RATES[RATES.length - 1], edge: 'fastest' } : { rate, edge: null };
  }
  const slower = RATES.filter((r) => r < current - SAME);
  return slower.length ? { rate: slower[slower.length - 1], edge: null } : { rate: RATES[0], edge: 'slowest' };
}

export const mediaRateState = {
  // The playbackRate of the on-screen <video>/<audio>, as its ratechange events last said.
  mediaRate: 1,
  speedMenuOpen: false,
};

export const mediaRateMethods = {
  speedRates() {
    return RATES;
  },

  rateLabelText() {
    return rateLabel(this.mediaRate);
  },

  // The video or audio on screen, when the bottom bar offers speed for it.
  _ratePlayer() {
    const kind = this.mediaControlsKind?.();
    return kind === 'video' || kind === 'audio' ? this._currentPlayer() : null;
  },

  // @ratechange and @loadedmetadata of the player, and its x-init: follow the element.
  syncRate(eventOrElement) {
    const el = eventOrElement?.target ?? eventOrElement;
    if (!el || typeof el.playbackRate !== 'number') return;
    if (eventOrElement?.target && !this._isEventForCurrentMedia?.(eventOrElement)) return;
    this.mediaRate = el.playbackRate;
  },

  setRate(rate, { announce = true } = {}) {
    const player = this._ratePlayer();
    if (!player) return false;
    player.playbackRate = rate;
    this.mediaRate = player.playbackRate;
    if (announce) {
      this._videoStepSilence?.();
      this.announce(`Speed ${rateLabel(this.mediaRate)}`);
    }
    return true;
  },

  // `<` and `>`. False when nothing on screen has a speed, so the key is left alone.
  stepRate(direction) {
    const player = this._ratePlayer();
    if (!player) return false;
    const { rate, edge } = nextRate(player.playbackRate, direction);
    player.playbackRate = rate;
    this.mediaRate = player.playbackRate;
    this._videoStepSilence?.();
    this.announce(edge === 'fastest' ? `Fastest speed, ${rateLabel(rate)}` : edge === 'slowest' ? `Slowest speed, ${rateLabel(rate)}` : `Speed ${rateLabel(rate)}`);
    return true;
  },

  // ---- the Speed menu (a menu of radio items, opened from the Speed button) ----

  _speedMenuItems() {
    return Array.from(document.querySelectorAll('[data-speed-menu] [role="menuitemradio"]'));
  },

  _speedButton() {
    return document.querySelector('[data-media-speed]');
  },

  toggleSpeedMenu() {
    if (this.speedMenuOpen) this.closeSpeedMenu(true);
    else this.openSpeedMenu();
  },

  openSpeedMenu() {
    if (!this._ratePlayer()) return;
    this.speedMenuOpen = true;
    this._focusSpeedMenuItem(10, document.activeElement);
  },

  // The items exist while the menu is hidden and a hidden element takes no focus, so wait for the
  // display change that this state change causes: try on each frame until focus has landed. If the
  // user moved focus elsewhere in the meantime, it is theirs and the menu does not take it back.
  _focusSpeedMenuItem(triesLeft, origin) {
    if (!this.speedMenuOpen || triesLeft <= 0 || document.activeElement !== origin) return;
    const items = this._speedMenuItems();
    const target = items.find((el) => el.getAttribute('aria-checked') === 'true') || items[0];
    target?.focus();
    if (target && document.activeElement !== target) requestAnimationFrame(() => this._focusSpeedMenuItem(triesLeft - 1, origin));
  },

  // returnFocus: Escape and a selection put focus back on the Speed button; an outside click or
  // focus leaving the menu must not take it from wherever the user went.
  closeSpeedMenu(returnFocus = false) {
    if (!this.speedMenuOpen) return;
    if (returnFocus) this._speedButton()?.focus();
    this.speedMenuOpen = false;
  },

  pickSpeed(rate) {
    this.setRate(rate);
    this.closeSpeedMenu(true);
  },

  // keydown inside the open menu. Everything it handles is stopped here so the viewer's window-level
  // handlers (Space = next item, arrows = navigate) never see it.
  onSpeedMenuKey(event) {
    const items = this._speedMenuItems();
    if (!items.length) return;
    const at = items.indexOf(document.activeElement);
    let target = null;
    switch (event.key) {
      case 'ArrowDown': target = items[(at + 1) % items.length]; break;
      case 'ArrowUp': target = items[(at - 1 + items.length) % items.length]; break;
      case 'Home': target = items[0]; break;
      case 'End': target = items[items.length - 1]; break;
      // Tab leaves the menu. Focus goes back to the button first so the browser's own Tab (or
      // Shift+Tab) moves on from there to the neighbouring control, and the menu closes with it.
      case 'Tab':
        this.closeSpeedMenu(true);
        return;
      // Enter and Space activate the focused item natively (a click, on keydown and keyup). They are
      // neither prevented nor acted on here: moving focus inside the keydown would let the keyup of
      // Space land on the Speed button and open the menu again. Only kept from the window handlers.
      case 'Enter':
      case ' ':
        event.stopPropagation();
        return;
      default: return;
    }
    event.preventDefault();
    event.stopPropagation();
    target?.focus();
  },
};
