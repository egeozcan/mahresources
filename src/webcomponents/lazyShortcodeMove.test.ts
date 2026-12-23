// @vitest-environment happy-dom

// A page of [mrql pager="true"] first lands inside the old host and is then
// moved out of it, so a [lazy] block in a result connects twice.
import { afterEach, beforeAll, expect, it, vi } from 'vitest';

const observed = new Set<Element>();

beforeAll(async () => {
  vi.stubGlobal('IntersectionObserver', class {
    observe(el: Element) { observed.add(el); }
    unobserve(el: Element) { observed.delete(el); }
    disconnect() { observed.clear(); }
  });
  await import('./deferredShortcodes.js');
});

afterEach(() => { document.body.innerHTML = ''; });

it('still waits to be revealed after it was moved', () => {
  document.body.innerHTML = '<div id="old"><lazy-shortcode data-token="t"></lazy-shortcode></div>';
  const lazy = document.querySelector('lazy-shortcode')!;
  expect(observed.has(lazy)).toBe(true);
  document.getElementById('old')!.replaceWith(lazy);
  expect(lazy.isConnected).toBe(true);
  expect(observed.has(lazy)).toBe(true);
});
