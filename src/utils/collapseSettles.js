import collapse from '@alpinejs/collapse';

/**
 * @alpinejs/collapse, with the overflow cleared once an open completes.
 *
 * The plugin opens a panel with overflow: hidden and clears it in the
 * transition's after callback, but only if the panel's measured height has
 * reached its full height. Alpine runs that callback on a timer of the
 * transition's length, while the CSS transition advances once per frame. When
 * the timer runs before the frame that ends the transition, the height is
 * still short and the panel keeps overflow: hidden for good (2026-12-11, the
 * Reference panel on Linux CI; upstream 3.17.6 is the same).
 *
 * The measurement was there to tell an open that ran to its end from one a
 * close cut short. This tells them apart by which transition ran last: a close
 * or a second open starts a newer transition before it cancels the older one.
 */
export default function collapseSettles(Alpine) {
  const latest = new WeakMap();

  function transition(el, setFunction, stages, before, after) {
    const run = {};
    latest.set(el, run);
    Alpine.transition(el, setFunction, stages, before, () => {
      after();
      // A close's after has just set _x_isShown to false
      if (latest.get(el) === run && el._x_isShown) el.style.overflow = null;
    });
  }

  collapse(Object.create(Alpine, { transition: { value: transition } }));
}
