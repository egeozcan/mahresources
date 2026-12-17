import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { navigationMethods, navigationState } from './navigation.js';

function makeStore() {
  return { ...navigationState, ...navigationMethods } as any;
}

const track = { id: 7, hash: 'abc' };
const flush = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve();
};
const res = (status: number, body: unknown = {}) => ({ ok: status < 300, status, json: async () => body });

describe('audio cover retry', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('a transient failure shows the placeholder, then the cover is asked for again after the cool-down', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(res(503, { reason: 'unavailable' })));
    const store = makeStore();
    await store.onAudioCoverError(track);
    expect(store.audioCoverMissingFor(track)).toBe(true);
    // Nothing else touches the store: the entry has to expire on its own, reactively.
    await vi.advanceTimersByTimeAsync(30_001);
    expect(store.audioCoverMissingFor(track)).toBe(false);
    expect(store.audioCoverRetryAt[store.audioCoverKey(track)]).toBeUndefined();
  });

  it('a retry fetch that succeeds clears the placeholder at once', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(res(200)));
    const store = makeStore();
    await store.onAudioCoverError(track);
    expect(store.audioCoverMissingFor(track)).toBe(false);
  });

  it('a successful retry that keeps failing to render does not loop forever', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(res(200)));
    const store = makeStore();
    for (let i = 0; i < 5; i++) await store.onAudioCoverError(track);
    expect(store.audioCoverMissingFor(track)).toBe(true);
  });

  it('no-picture pins the placeholder and schedules no retry', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(res(404, { reason: 'no-picture' })));
    const store = makeStore();
    await store.onAudioCoverError(track);
    await vi.advanceTimersByTimeAsync(60_000);
    await flush();
    expect(store.audioCoverMissingFor(track)).toBe(true);
  });

  it('closing the viewer cancels pending retry timers', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(res(503, {})));
    const store = makeStore();
    await store.onAudioCoverError(track);
    store.cancelAudioCoverRetries();
    expect(vi.getTimerCount()).toBe(0);
  });
});
