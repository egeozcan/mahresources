/**
 * Keyboard shortcuts for the viewer's media controls (play/pause, frame step, speed).
 *
 * They are matched on the character the key produced (`event.key`), not its physical key, so
 * AZERTY's Shift-produced '.' and a US Shift+',' = '<' both work. Each key duplicates a
 * labelled toolbar button; this file only maps keys to action names.
 *
 * The keys must stay disjoint from the quick-tag keys (see mediaKeys.test.ts): the template
 * runs handleMediaKeydown first and stops at the first handler that consumes the key.
 */

export const MEDIA_KEY_ACTIONS = Object.freeze({
  p: 'togglePlay',
  P: 'togglePlay',
  ',': 'framePrev',
  '.': 'frameNext',
  '<': 'rateDown',
  '>': 'rateUp',
});

/** @returns {string | null} the action a keydown maps to, or null for any other key */
export function mediaKeyAction(event) {
  const key = event?.key;
  if (typeof key !== 'string') return null;
  return Object.prototype.hasOwnProperty.call(MEDIA_KEY_ACTIONS, key) ? MEDIA_KEY_ACTIONS[key] : null;
}

export const mediaKeysMethods = {
  /**
   * Called first from the viewer's window keydown attribute (templates/partials/lightbox.tpl).
   *
   * `allowed` is the template's canMediaShortcut($event). That predicate lives in the
   * template's x-data beside canPanelShortcut because it reads the viewer's own DOM and
   * Alpine scope; the template passes its result in, so the store never reaches back into
   * the component. Returns true only when the key was consumed; a true return
   * short-circuits the quick-tag handlers after it.
   */
  handleMediaKeydown(event, allowed) {
    if (!allowed) return false;
    const action = mediaKeyAction(event);
    if (!action) return false;
    return this._runMediaKey(action, event);
  },

  // Each case returns true after preventDefault() when it consumed the key.
  _runMediaKey(action, event) {
    switch (action) {
      case 'togglePlay': {
        if (!this.togglePlayback()) return false;
        event.preventDefault?.();
        return true;
      }
      case 'framePrev':
      case 'frameNext': {
        if (!this.frameStep(action === 'frameNext' ? 1 : -1)) return false;
        event.preventDefault?.();
        return true;
      }
      case 'rateDown':
      case 'rateUp': {
        if (!this.stepRate(action === 'rateUp' ? 1 : -1)) return false;
        event.preventDefault?.();
        return true;
      }
      default:
        return false;
    }
  },
};
