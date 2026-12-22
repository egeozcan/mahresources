// @vitest-environment happy-dom

import { afterEach, describe, expect, it, vi } from 'vitest';
import { navigationMethods, navigationState } from './navigation.js';

const link = (id: number) =>
  `<a href="#${id}" data-lightbox-item data-resource-id="${id}" data-content-type="image/png" data-resource-name="r${id}"></a>`;

function makeStore() {
  return { ...navigationState, ...navigationMethods, items: [] as any[], open: vi.fn() } as any;
}

const ids = (store: any) => store.items.map((item: any) => item.id);
const tile = (id: number) => document.querySelector(`[data-lightbox-scope] [data-resource-id="${id}"]`)!;
const click = (el: Element) => ({ currentTarget: el, preventDefault: vi.fn() });

afterEach(() => { document.body.innerHTML = ''; });

describe('a self-contained gallery inside a list', () => {
  it('stays out of the page gallery', () => {
    document.body.innerHTML =
      `<div class="list-container"><article>${link(1)}<div data-lightbox-scope>${link(8)}${link(9)}</div></article>${link(2)}</div>`;
    const store = makeStore();
    store.initFromDOM();
    expect(ids(store)).toEqual([1, 2]);
  });

  it('opens on the clicked tile with its own images only', () => {
    document.body.innerHTML =
      `<div class="list-container">${link(1)}<div data-lightbox-scope>${link(8)}${link(1)}${link(9)}</div>${link(2)}</div>`;
    const store = makeStore();
    store.initFromDOM();
    store.openFromClick(click(tile(1)), 1, 'image/png');
    expect(ids(store)).toEqual([8, 1, 9]);
    expect(store.open).toHaveBeenCalledWith(1);
    expect(store.hasNextPage).toBe(false);
  });

  it('is not counted in a preview section it sits in', () => {
    document.body.innerHTML =
      `<div data-lightbox-source="/resources" data-lightbox-param-name="ownerId" data-lightbox-param-value="3">` +
      `${link(1)}${link(2)}<div data-lightbox-scope>${link(7)}${link(8)}${link(9)}</div></div>`;
    const store = makeStore();
    store.openFromClick(click(document.querySelector('[data-resource-id="2"]')!), 2, 'image/png');
    expect(ids(store)).toEqual([1, 2]);
    expect(store.hasNextPage).toBe(false);
  });

  it('keeps a container that lies inside the scope, or carries it', () => {
    document.body.innerHTML =
      `<div data-lightbox-scope><div class="gallery">${link(1)}</div></div><div class="list-container" data-lightbox-scope>${link(2)}</div>`;
    const store = makeStore();
    store.initFromDOM();
    expect(ids(store)).toEqual([1, 2]);
  });

  it('does not take over the list image a Forward reopens', () => {
    document.body.innerHTML =
      `<div class="list-container"><div data-lightbox-scope>${link(8)}${link(2)}</div>${link(1)}${link(2)}</div>`;
    const store = makeStore();
    expect(store._historyThumbnail(2)).toBe(document.querySelector('.list-container > [data-resource-id="2"]'));
    // An image that only a nested gallery shows is still found.
    expect(store._historyThumbnail(8)).toBe(tile(8));
  });
});
