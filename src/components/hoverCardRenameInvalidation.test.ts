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
    link.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, pointerType: 'mouse' }));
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

    link.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, pointerType: 'mouse' }));
    link.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    vi.advanceTimersByTime(500);
    await flushMicrotasks();

    expect(abortableFetchMock).toHaveBeenCalledTimes(1);
    expect(document.getElementById('hovercard-popover')!.innerHTML).toContain('keep-me.jpg');
  });

  it('clears displayed preview A immediately on inline-edit:saved while B fetch is pending and stays hidden if B fails', async () => {
    let rejectB!: (err: Error) => void;
    const abortB = vi.fn();
    abortableFetchMock
      .mockReturnValueOnce({
        abort: vi.fn(),
        ready: Promise.resolve(new Response('<div class="hc-name">stale-a.jpg</div>', { status: 200 })),
      })
      .mockReturnValueOnce({
        abort: abortB,
        ready: new Promise<Response>((_resolve, reject) => { rejectB = reject; }),
      });

    const linkA = addResourceLink('101');
    const linkB = addResourceLink('202');

    // Hover A and display A's preview.
    linkA.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    vi.advanceTimersByTime(500);
    await flushMicrotasks();

    const popover = document.getElementById('hovercard-popover')!;
    expect(popover.style.display).toBe('block');
    expect(popover.innerHTML).toContain('stale-a.jpg');
    expect(linkA.getAttribute('aria-describedby')).toBe('hovercard-popover');

    // Move pointer from A to B so B's fetch starts while A is still displayed.
    linkA.dispatchEvent(new MouseEvent('mouseout', { bubbles: true, relatedTarget: linkB }));
    linkB.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    vi.advanceTimersByTime(500);
    expect(abortableFetchMock).toHaveBeenCalledTimes(2);
    expect(popover.style.display).toBe('block');
    expect(popover.innerHTML).toContain('stale-a.jpg');

    // Resource A is renamed while B's fetch is still pending: A's displayed HTML
    // must be cleared/hidden immediately without cancelling B's pending fetch.
    window.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: {
        entityType: 'resource',
        entityId: '101',
        field: 'name',
        value: 'renamed-a.jpg',
      },
    }));

    expect(popover.style.display).toBe('none');
    expect(popover.innerHTML).toBe('');
    expect(linkA.hasAttribute('aria-describedby')).toBe(false);
    expect(abortB).not.toHaveBeenCalled();

    // B's fetch fails -> A's stale preview must NOT remain visible.
    rejectB(new Error('network failure'));
    await flushMicrotasks();

    expect(popover.style.display).toBe('none');
    expect(popover.innerHTML).toBe('');
  });

  it('clears displayed preview A on inline-edit:saved while B fetch is pending and still renders B when B succeeds', async () => {
    let resolveB!: (res: Response) => void;
    const abortB = vi.fn();
    abortableFetchMock
      .mockReturnValueOnce({
        abort: vi.fn(),
        ready: Promise.resolve(new Response('<div class="hc-name">stale-a.jpg</div>', { status: 200 })),
      })
      .mockReturnValueOnce({
        abort: abortB,
        ready: new Promise<Response>((resolve) => { resolveB = resolve; }),
      });

    const linkA = addResourceLink('301');
    const linkB = addResourceLink('302');

    // Display A.
    linkA.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    vi.advanceTimersByTime(500);
    await flushMicrotasks();

    const popover = document.getElementById('hovercard-popover')!;
    expect(popover.style.display).toBe('block');
    expect(popover.innerHTML).toContain('stale-a.jpg');

    // Move to B and start B's pending fetch.
    linkA.dispatchEvent(new MouseEvent('mouseout', { bubbles: true, relatedTarget: linkB }));
    linkB.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    vi.advanceTimersByTime(500);
    expect(abortableFetchMock).toHaveBeenCalledTimes(2);

    // Invalidate A while B's fetch is in flight -> A disappears, B is not aborted.
    window.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: {
        entityType: 'resource',
        entityId: '301',
        field: 'name',
        value: 'renamed-a.jpg',
      },
    }));
    expect(popover.style.display).toBe('none');
    expect(popover.innerHTML).toBe('');
    expect(abortB).not.toHaveBeenCalled();

    // B's fetch resolves -> B renders cleanly.
    resolveB(new Response('<div class="hc-name">fresh-b.jpg</div>', { status: 200 }));
    await flushMicrotasks();

    expect(popover.style.display).toBe('block');
    expect(popover.innerHTML).toContain('fresh-b.jpg');
    expect(linkB.getAttribute('aria-describedby')).toBe('hovercard-popover');
    expect(linkA.hasAttribute('aria-describedby')).toBe(false);
  });
});
