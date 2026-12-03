/**
 * The compare page's summary banner is server-rendered above every comparator
 * and outside the image comparison, so Changed Pixels reaches it through this
 * store instead of through a scope.
 *
 * The only writer is the image comparison loader (imageCompareLoader.js). It
 * binds one listener to the `<y11n-image-compare>` element it mounted and writes
 * the component's settled `label` while the result is `ready` (`12.3%`,
 * `~12.3% (sampled)` or `Sampled ~0% (inconclusive)`), and null when it goes
 * `stale` or `unavailable` or the element is removed. There is no window event:
 * no other host, descendant or document-wide event can write the page's result.
 *
 * Writes go through `Alpine.store(...)` — the registered reactive proxy — and
 * never through the raw object it was declared with: a write to the raw target
 * updates every later read but triggers no reactive effect, so the banner would
 * silently keep the last rendered value.
 */
export function registerComparePixelDiffStore(Alpine) {
  Alpine.store('comparePixelDiff', {
    label: null,
  });
}

/** The loader's writer: through the registered store */
export function writeComparePixelDiffLabel(Alpine, label) {
  const store = Alpine.store('comparePixelDiff');
  if (store) store.label = typeof label === 'string' ? label : null;
}
