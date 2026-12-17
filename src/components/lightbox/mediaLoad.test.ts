import { beforeEach, describe, expect, it, vi } from 'vitest';

import { navigationMethods, navigationState } from './navigation.js';
import { mediaPlaybackMethods, mediaPlaybackState } from './mediaPlayback.js';
import { mediaFallbackMethods, mediaFallbackState } from './mediaFallback.js';

function makeStore(items: any[]) {
  const store: any = {
    ...navigationState,
    ...navigationMethods,
    ...mediaFallbackState,
    ...mediaFallbackMethods,
    ...mediaPlaybackState,
    ...mediaPlaybackMethods,
    items,
    currentIndex: 0,
    loadedPages: new Set<number>(),
    detailsCache: new Map(),
    _suggestedCache: new Map(),
    _preloadedUrls: new Set(),
    _preloadedImages: [],
    quickTagPanelOpen: false,
    editPanelOpen: false,
    versionPanelOpen: false,
    // Collaborators from modules this test does not exercise.
    announce: vi.fn(),
    resetZoom: vi.fn(),
    constrainPan: vi.fn(),
    scheduleMediaCheck: vi.fn(),
    pauseCurrentVideo: vi.fn(),
    _preloadUpcoming: vi.fn(),
    _preloadDetailsUpcoming: vi.fn(),
    onResourceChange: vi.fn(),
    _loadQuickTagsFromStorage: vi.fn(),
  };
  return store;
}

function item(id: number, extra: Record<string, unknown> = {}) {
  return {
    id,
    viewUrl: `/v1/resource/view?id=${id}`,
    contentType: 'image/png',
    name: `image ${id}`,
    hash: '',
    width: 10,
    height: 10,
    ownerName: '',
    ownerId: 0,
    ...extra,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
  (globalThis as any).document = {
    baseURI: 'http://localhost/',
    body: { style: {} },
    querySelector: () => null,
    querySelectorAll: () => [],
    activeElement: null,
  };
  (globalThis as any).window = { innerWidth: 1400, scrollY: 0, scrollTo: () => {} };
  (globalThis as any).requestAnimationFrame = () => 0;
});

describe('lightbox media load arming', () => {
  it('arms the spinner for an item that has not been shown yet', () => {
    const store = makeStore([item(1), item(2)]);

    store.open(1);
    expect(store.loading).toBe(true);
    expect(store.hasMediaError()).toBe(false);

    store.open(0);
    expect(store.loading).toBe(true);
  });

  it('does not arm the spinner for an item whose load already failed', () => {
    const store = makeStore([item(1), item(2), item(3)]);
    store.open(1);
    store.onMediaError({ target: { src: 'http://localhost/v1/resource/view?id=2' } });
    expect(store.hasMediaError()).toBe(true);
    expect(store.loading).toBe(false);

    // The media element is reused and the URL is unchanged on a reopen, so no request goes
    // out and no load or error event arrives. Arming here left the spinner turning on top
    // of the error message for good.
    store.close();
    store.open(1);
    expect(store.loading).toBe(false);
    expect(store.hasMediaError()).toBe(true);

    // Navigating away still re-arms for an item that has not been shown yet.
    store.next();
    expect(store.loading).toBe(true);
    expect(store.hasMediaError()).toBe(false);

    // Coming back re-requests (the URL changed), but the item stays marked as failed until
    // the request answers, so there is no spinner over a message that is already up. A file
    // restored in the meantime clears the failure through the load event.
    store.prev();
    expect(store.loading).toBe(false);
    expect(store.hasMediaError()).toBe(true);
    store.onMediaLoaded({ target: { src: 'http://localhost/v1/resource/view?id=2' } });
    expect(store.hasMediaError()).toBe(false);
  });

  it('never reports loading and a media error for the same item at once', () => {
    const store = makeStore([item(1), item(2)]);

    store.open(0);
    store.onMediaError({ target: { src: 'http://localhost/v1/resource/view?id=1' } });
    expect(store.hasMediaError() && store.loading).toBe(false);

    // A stale event for the item that was left behind must not strand the flag either.
    store.next();
    store.onMediaError({ target: { src: 'http://localhost/v1/resource/view?id=1' } });
    expect(store.hasMediaError() && store.loading).toBe(false);
  });

  it('keys the failure to the displayed URL, so another file of the same item never inherits it', () => {
    const store = makeStore([item(1)]);
    store.open(0);
    store.onMediaError({ target: { src: 'http://localhost/v1/resource/view?id=1' } });
    expect(store.hasMediaError()).toBe(true);
    expect(store.mediaState).toBe('error');

    store.items[0].viewUrl = '/v1/resource/version/file?versionId=7';
    expect(store.hasMediaError()).toBe(false);

    store._setMediaState(store.items[0], 'ready');
    expect(store.hasMediaError()).toBe(false);
    store._resetMediaState();
    expect(store.mediaState).toBe('loading');
  });
});


describe('lightbox audio', () => {
  const audioItem = (id: number) => item(id, { contentType: 'audio/mpeg', name: `track ${id}`, hash: `h${id}` });
  const audioEl = (id: number, readyState: number) => ({
    tagName: 'AUDIO',
    readyState,
    currentSrc: `http://localhost/v1/resource/view?id=${id}`,
  });

  it('clears the spinner once metadata is in (preload="metadata" never reaches loadeddata)', () => {
    const store = makeStore([audioItem(1)]);
    store.open(0);
    expect(store.loading).toBe(true);

    store.checkIfMediaLoaded(audioEl(1, 0));
    expect(store.loading).toBe(true);

    store.checkIfMediaLoaded(audioEl(1, 1));
    expect(store.loading).toBe(false);
    expect(store.mediaState).toBe('ready');
  });

  it('ignores an audio element still showing the previous track', () => {
    const store = makeStore([audioItem(1), audioItem(2)]);
    store.open(1);
    store.checkIfMediaLoaded(audioEl(1, 4));
    expect(store.loading).toBe(true);
  });

  it('looks for the <audio> element and calls it audio', () => {
    const store = makeStore([audioItem(1)]);
    store.open(0);
    expect(store._mediaElementSelector()).toBe('[data-lightbox-media] audio');
    expect(store._mediaTypeLabel(audioItem(1))).toBe('audio');
    store.onMediaError({ target: { currentSrc: 'http://localhost/v1/resource/view?id=1' } });
    expect(store.announce).toHaveBeenCalledWith('Failed to load audio: track 1');
  });

  it('collects audio into the viewer and does not preload it as an image', () => {
    const store = makeStore([audioItem(1), item(2)]);
    expect(store.getCurrentItem().contentType).toBe('audio/mpeg');
    expect(store.isZoomable()).toBe(false);
  });

  it('does not zoom an image that is unplayable or failed to load', () => {
    const store = makeStore([item(1)]);
    store.open(0);
    expect(store.isZoomable()).toBe(true);
    store._setMediaState(store.items[0], 'unplayable');
    expect(store.isZoomable()).toBe(false);
    store._setMediaState(store.items[0], 'error');
    expect(store.isZoomable()).toBe(false);
    store._setMediaState(store.items[0], 'ready');
    expect(store.isZoomable()).toBe(true);
  });

  const answer = (status: number, body: unknown) =>
    vi.fn(async () => ({ ok: status < 400, status, json: async () => body }));

  it('pins a cover only when the server says no-picture, per resource and hash', async () => {
    (globalThis as any).fetch = answer(404, { reason: 'no-picture' });
    const store = makeStore([audioItem(1), audioItem(2)]);
    expect(store.audioCoverMissingFor(store.items[0])).toBe(false);
    await store.onAudioCoverError(store.items[0]);
    expect((globalThis as any).fetch.mock.calls[0][0]).toContain('fallback=none');
    expect(store.audioCoverMissingFor(store.items[0])).toBe(true);
    expect(store.audioCoverMissing[store.audioCoverKey(store.items[0])]).toBe(true);
    expect(store.audioCoverMissingFor(store.items[1])).toBe(false);
    expect(store.audioCoverMissingFor({ ...store.items[0], hash: 'changed' })).toBe(false);
  });

  it('a transient failure shows the placeholder briefly but is not pinned, and is retried later', async () => {
    vi.useFakeTimers();
    try {
      (globalThis as any).fetch = answer(404, { reason: 'unavailable' });
      const store = makeStore([audioItem(1)]);
      const pending = store.onAudioCoverError(store.items[0]);
      expect(store.audioCoverMissingFor(store.items[0])).toBe(true); // no broken image meanwhile
      await pending;
      expect(store.audioCoverMissing[store.audioCoverKey(store.items[0])]).toBeUndefined();
      expect(store.audioCoverMissingFor(store.items[0])).toBe(true);
      vi.advanceTimersByTime(31000);
      expect(store.audioCoverMissingFor(store.items[0])).toBe(false);

      (globalThis as any).fetch = vi.fn(async () => { throw new Error('offline'); });
      await store.onAudioCoverError(store.items[0]);
      expect(store.audioCoverMissing[store.audioCoverKey(store.items[0])]).toBeUndefined();
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('lightbox playback', () => {
  function withPlayer(player: any) {
    const store = makeStore([item(1)]);
    (globalThis as any).document.querySelector = () => player;
    return store;
  }

  it('toggles an audio or video element and announces it', () => {
    const player: any = { paused: true, play: vi.fn(() => Promise.resolve()), pause: vi.fn() };
    const store = withPlayer(player);
    expect(store.togglePlayback()).toBe(true);
    expect(player.play).toHaveBeenCalledTimes(1);
    expect(store.announce).toHaveBeenLastCalledWith('Playing');

    player.paused = false;
    expect(store.togglePlayback()).toBe(true);
    expect(player.pause).toHaveBeenCalledTimes(1);
    expect(store.announce).toHaveBeenLastCalledWith('Paused');
  });

  it('survives a play() that is refused', async () => {
    const player: any = { paused: true, play: vi.fn(() => Promise.reject(new Error('NotAllowedError'))), pause: vi.fn() };
    const store = withPlayer(player);
    expect(store.togglePlayback()).toBe(true);
    await Promise.resolve();
  });

  it('has nothing to toggle on an image', () => {
    const store = withPlayer(null);
    expect(store.togglePlayback()).toBe(false);
    expect(store.announce).not.toHaveBeenCalled();
  });

  it('follows the element, however it was started', () => {
    const store = makeStore([item(1)]);
    store.syncPlaying({ target: { paused: false, ended: false } });
    expect(store.mediaPlaying).toBe(true);
    store.syncPlaying({ target: { paused: true, ended: false } });
    expect(store.mediaPlaying).toBe(false);
    store.syncPlaying({ target: { paused: false, ended: true } });
    expect(store.mediaPlaying).toBe(false);
  });

  it('pauses and resumes position for audio the same as video', () => {
    const audio: any = { paused: false, pause: vi.fn(), currentSrc: 'http://localhost/a.mp3', currentTime: 12, volume: 0.5, muted: false, playbackRate: 1 };
    const store = withPlayer(audio);
    store.pauseCurrentVideo = navigationMethods.pauseCurrentVideo; // makeStore stubs it
    store.pauseCurrentVideo();
    expect(audio.pause).toHaveBeenCalled();

    store._rememberClosedVideo();
    const fresh: any = { currentSrc: 'http://localhost/a.mp3', currentTime: 0, volume: 1, muted: true, playbackRate: 1 };
    store.restoreClosedVideo(fresh);
    expect(fresh.currentTime).toBe(12);
    expect(fresh.volume).toBe(0.5);
    expect(fresh.muted).toBe(false);
  });
});
