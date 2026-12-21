// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { abortableFetchMock } = vi.hoisted(() => ({
  abortableFetchMock: vi.fn(),
}));

vi.mock('../index.js', () => ({
  abortableFetch: abortableFetchMock,
}));

import { setupHoverCard } from './hoverCard.js';

describe('hoverCard cache invalidation on inline-edit:saved', () => {
  let teardown: (() => void) | null = null;

  beforeEach(() => {
    vi.useFakeTimers();
    abortableFetchMock.mockReset();
    document.body.replaceChildren();
    teardown = setupHoverCard();
  });

  afterEach(() => {
    teardown?.();
    teardown = null;
    vi.useRealTimers();
    document.body.replaceChildren();
  });

  async function flushMicrotasks() {
    for (let i = 0; i < 6; i++) {
      await Promise.resolve();
    }
  }

  function addResourceLink(id: string) {
    const link = document.createElement('a');
    link.href = `/resource?id=${id}`;
    link.textContent = `Resource ${id}`;
    document.body.appendChild(link);
    return link;
  }

  it('evicts cached hovercard HTML on inline-edit:saved and refetches fresh HTML on next hover', async () => {
    abortableFetchMock
      .mockReturnValueOnce({
        abort: vi.fn(),
        ready: Promise.resolve(new Response('<div class="hc-name">old-name.jpg</div>', { status: 200 })),
      })
      .mockReturnValueOnce({
        abort: vi.fn(),
        ready: Promise.resolve(new Response('<div class="hc-name">new-name.jpg</div>', { status: 200 })),
      });

    const link = addResourceLink('42');

    // First hover populates cache.
    link.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    vi.advanceTimersByTime(500);
    await flushMicrotasks();

    const popover = document.getElementById('hovercard-popover')!;
    expect(popover).not.toBeNull();
    expect(popover.innerHTML).toContain('old-name.jpg');
    expect(abortableFetchMock).toHaveBeenCalledTimes(1);

    // Dismiss popover and hover again -> served from cache without refetch.
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    link.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    vi.advanceTimersByTime(500);
    await flushMicrotasks();
    expect(abortableFetchMock).toHaveBeenCalledTimes(1);
    expect(popover.innerHTML).toContain('old-name.jpg');

    // Rename settles -> cache for resource:42 is evicted and open popover closes.
    window.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: {
        entityType: 'resource',
        entityId: '42',
        field: 'name',
        value: 'new-name.jpg',
        previous: 'old-name.jpg',
        source: 'lightbox',
      },
    }));
    expect(popover.style.display).toBe('none');

    // Next hover refetches fresh HTML instead of serving stale cache.
    link.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    vi.advanceTimersByTime(500);
    await flushMicrotasks();

    expect(abortableFetchMock).toHaveBeenCalledTimes(2);
    expect(popover.innerHTML).toContain('new-name.jpg');
  });

  it('does not repopulate cache with stale HTML when an in-flight fetch resolves after inline-edit:saved', async () => {
    let resolveStale!: (res: Response) => void;
    const staleAbort = vi.fn();
    abortableFetchMock
      .mockReturnValueOnce({
        abort: staleAbort,
        ready: new Promise<Response>((resolve) => { resolveStale = resolve; }),
      })
      .mockReturnValueOnce({
        abort: vi.fn(),
        ready: Promise.resolve(new Response('<div class="hc-name">fresh-after-rename.jpg</div>', { status: 200 })),
      });

    const link = addResourceLink('77');

    // Hover starts an in-flight preview fetch.
    link.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    vi.advanceTimersByTime(500);
    expect(abortableFetchMock).toHaveBeenCalledTimes(1);

    // Rename completes while the preview fetch is still in flight.
    window.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: {
        entityType: 'resource',
        entityId: '77',
        field: 'name',
        value: 'fresh-after-rename.jpg',
      },
    }));
    expect(staleAbort).toHaveBeenCalled();

    // Even if the stale response resolves anyway (e.g. response already arrived
    // before abort took effect), it must not populate the cache or render.
    resolveStale(new Response('<div class="hc-name">stale-before-rename.jpg</div>', { status: 200 }));
    await flushMicrotasks();

    const popover = document.getElementById('hovercard-popover');
    expect(popover?.innerHTML || '').not.toContain('stale-before-rename.jpg');

    // Next hover must fetch fresh HTML (proving stale HTML was NOT cached).
    link.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    vi.advanceTimersByTime(500);
    await flushMicrotasks();

    expect(abortableFetchMock).toHaveBeenCalledTimes(2);
    expect(document.getElementById('hovercard-popover')!.innerHTML).toContain('fresh-after-rename.jpg');
  });

  it('keeps unrelated entities cached when another entity fires inline-edit:saved', async () => {
    abortableFetchMock.mockReturnValueOnce({
      abort: vi.fn(),
      ready: Promise.resolve(new Response('<div class="hc-name">keep-me.jpg</div>', { status: 200 })),
    });

    const link = addResourceLink('10');
    link.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    vi.advanceTimersByTime(500);
    await flushMicrotasks();
    expect(abortableFetchMock).toHaveBeenCalledTimes(1);

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));

    // Save for a different resource does not evict resource:10.
    window.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: {
        entityType: 'resource',
        entityId: '99',
        field: 'name',
        value: 'other.jpg',
      },
    }));

    link.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    vi.advanceTimersByTime(500);
    await flushMicrotasks();

    expect(abortableFetchMock).toHaveBeenCalledTimes(1);
    expect(document.getElementById('hovercard-popover')!.innerHTML).toContain('keep-me.jpg');
  });
});
