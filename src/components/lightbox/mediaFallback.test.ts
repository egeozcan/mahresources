import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { navigationMethods, navigationState } from './navigation.js';
import { mediaPlaybackMethods, mediaPlaybackState } from './mediaPlayback.js';
import { formatName, mediaFallbackMethods, mediaFallbackState, probeExists } from './mediaFallback.js';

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
    isOpen: true,
    loadedPages: new Set<number>(),
    detailsCache: new Map(),
    _suggestedCache: new Map(),
    _preloadedUrls: new Set(),
    _preloadedImages: [],
    quickTagPanelOpen: false,
    editPanelOpen: false,
    versionPanelOpen: false,
    announce: vi.fn(),
    resetZoom: vi.fn(),
    constrainPan: vi.fn(),
    scheduleMediaCheck: vi.fn(),
    pauseCurrentVideo: vi.fn(),
    _preloadUpcoming: vi.fn(),
    onResourceChange: vi.fn(),
    isHistoricalVersion: () => false,
  };
  return store;
}

function item(id: number, contentType: string, extra: Record<string, unknown> = {}) {
  return {
    id,
    viewUrl: `/v1/resource/view?id=${id}&v=h${id}`,
    contentType,
    name: `file ${id}`,
    hash: `h${id}`,
    width: 0,
    height: 0,
    ownerName: '',
    ownerId: 0,
    ...extra,
  };
}

const flush = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve();
};

function response(status: number, init: { headers?: Record<string, string>; body?: unknown } = {}) {
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: { get: (name: string) => init.headers?.[name] ?? null },
    body: { cancel: () => Promise.resolve() },
    blob: async () => new Blob(['x']),
    json: async () => init.body,
  };
}

let fetchMock: any;
const revoked: string[] = [];

beforeEach(() => {
  vi.useFakeTimers();
  revoked.length = 0;
  fetchMock = vi.fn();
  (globalThis as any).fetch = fetchMock;
  (globalThis as any).URL.createObjectURL = vi.fn(() => `blob:http://localhost/${Math.random()}`);
  (globalThis as any).URL.revokeObjectURL = vi.fn((u: string) => revoked.push(u));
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

afterEach(() => {
  vi.useRealTimers();
});

describe('formatName', () => {
  it('names the formats people know', () => {
    expect(formatName('video/x-msvideo')).toBe('AVI');
    expect(formatName('image/vnd.adobe.photoshop')).toBe('PSD');
    expect(formatName('audio/midi')).toBe('MIDI');
    expect(formatName('video/x-something-new')).toBe('SOMETHING-NEW');
  });
});

describe('probeExists', () => {
  it('asks for one byte and treats a 2xx as existing', async () => {
    fetchMock.mockResolvedValue(response(206));
    expect(await probeExists('/v1/resource/view?id=1')).toBe(true);
    expect(fetchMock.mock.calls[0][1].headers.Range).toBe('bytes=0-0');
  });

  it('treats 404, 403 and a network failure as gone', async () => {
    fetchMock.mockResolvedValueOnce(response(404)).mockResolvedValueOnce(response(403)).mockRejectedValueOnce(new Error('offline'));
    expect(await probeExists('/a')).toBe(false);
    expect(await probeExists('/b')).toBe(false);
    expect(await probeExists('/c')).toBe(false);
  });
});

describe('an image the browser cannot decode', () => {
  it('is probed, converted and shown as a blob with its original size', async () => {
    const tiff = item(1, 'image/tiff');
    const store = makeStore([tiff]);
    store.open(0);
    fetchMock
      .mockResolvedValueOnce(response(206))
      .mockResolvedValueOnce(response(200, { headers: { 'X-Original-Width': '3000', 'X-Original-Height': '2000' } }));

    store.onMediaError({ target: { src: 'http://localhost' + tiff.viewUrl } });
    expect(store.currentMediaState()).toBe('probing');
    expect(store.loading).toBe(true);
    expect(store.hasMediaError()).toBe(false);
    await flush();

    expect(fetchMock.mock.calls[1][0]).toBe('/v1/resource/display?id=1&v=h1');
    expect(store.currentMediaState()).toBe('converted');
    expect(store.currentDisplayedUrl()).toMatch(/^blob:/);
    expect(store.convertedOriginalSize()).toEqual({ width: 3000, height: 2000 });
    expect(store.zoomButtonTitle()).toContain('original 3000x2000');
    expect(store.announce).toHaveBeenLastCalledWith(expect.stringContaining('converted preview'));
    // The spinner stays until the converted <img> itself loads.
    expect(store.loading).toBe(true);

    // The blob's own load event is for the current media; the state keeps its presentation.
    store.onMediaLoaded({ target: { currentSrc: store.currentDisplayedUrl() } });
    expect(store.loading).toBe(false);
    expect(store.currentMediaState()).toBe('converted');
  });

  it('asks for the version file conversion with versionId and the version hash', async () => {
    const tiff = item(1, 'image/tiff', { displayedVersion: { id: 7, hash: 'vh7' }, viewUrl: '/v1/resource/version/file?versionId=7' });
    const store = makeStore([tiff]);
    store.open(0);
    fetchMock.mockResolvedValueOnce(response(206)).mockResolvedValueOnce(response(200));
    store.onMediaError({ target: {} });
    await flush();
    expect(fetchMock.mock.calls[1][0]).toBe('/v1/resource/display?id=1&v=vh7&versionId=7');
  });

  it('shows the fallback card when the conversion is refused', async () => {
    const store = makeStore([item(1, 'image/heic')]);
    store.open(0);
    fetchMock.mockResolvedValueOnce(response(206)).mockResolvedValueOnce(response(422));
    store.onMediaError({ target: {} });
    await flush();
    expect(store.currentMediaState()).toBe('unplayable');
    expect(store.loading).toBe(false);
    expect(store.fallbackHeading(store.getCurrentItem())).toBe("Can't show this image here");
    expect(store.fallbackText(store.getCurrentItem())).toBe("This browser can't show HEIC (image/heic) files.");
    expect(store.announce).toHaveBeenLastCalledWith(expect.stringContaining("Can't show file 1"));
  });

  it('shows the fallback card when the converted copy will not display', async () => {
    const store = makeStore([item(1, 'image/tiff')]);
    store.open(0);
    fetchMock.mockResolvedValueOnce(response(206)).mockResolvedValueOnce(response(200));
    store.onMediaError({ target: {} });
    await flush();
    expect(store.currentMediaState()).toBe('converted');
    store.onMediaError({ target: { currentSrc: store.currentDisplayedUrl() } });
    expect(store.currentMediaState()).toBe('unplayable');
  });

  it('shows the deleted overlay when the file is gone, and never converts', async () => {
    const store = makeStore([item(1, 'image/tiff')]);
    store.open(0);
    fetchMock.mockResolvedValueOnce(response(404));
    store.onMediaError({ target: {} });
    await flush();
    expect(store.hasMediaError()).toBe(true);
    expect(store.loading).toBe(false);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('leaves a normal image on today\'s overlay with no probe', () => {
    const store = makeStore([item(1, 'image/png')]);
    store.open(0);
    store.onMediaError({ target: {} });
    expect(store.hasMediaError()).toBe(true);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('drops an answer that arrives after the viewer moved on', async () => {
    const store = makeStore([item(1, 'image/tiff'), item(2, 'image/png')]);
    store.open(0);
    let answer: (r: unknown) => void = () => {};
    fetchMock.mockReturnValueOnce(new Promise((resolve) => (answer = resolve)));
    store.onMediaError({ target: {} });
    store._stepTo(1);
    answer(response(206));
    await flush();
    expect(fetchMock).toHaveBeenCalledTimes(1); // no conversion request for the item left behind
    expect(store.currentMediaState()).toBe('loading');
  });

  it('turns an unfinished probe back into loading when the viewer closes', () => {
    const store = makeStore([item(1, 'image/tiff')]);
    store.open(0);
    fetchMock.mockReturnValueOnce(new Promise(() => {}));
    store.onMediaError({ target: {} });
    expect(store.currentMediaState()).toBe('probing');
    store.close();
    expect(store.currentMediaState()).toBe('loading');
  });

  it('keeps a converted preview across close and reopen, without a spinner', async () => {
    const store = makeStore([item(1, 'image/tiff')]);
    store.open(0);
    fetchMock.mockResolvedValueOnce(response(206)).mockResolvedValueOnce(response(200));
    store.onMediaError({ target: {} });
    await flush();
    store.close();
    store.open(0);
    expect(store.currentMediaState()).toBe('converted');
    expect(store.loading).toBe(false);
  });

  it('revokes the blob when another item takes the state', async () => {
    const store = makeStore([item(1, 'image/tiff'), item(2, 'image/png')]);
    store.open(0);
    fetchMock.mockResolvedValueOnce(response(206)).mockResolvedValueOnce(response(200));
    store.onMediaError({ target: {} });
    await flush();
    const blobUrl = store.currentDisplayedUrl();
    store._stepTo(1);
    store.onMediaLoaded({ target: { currentSrc: 'http://localhost/v1/resource/view?id=2&v=h2' } });
    expect(revoked).toContain(blobUrl);
  });
});

describe('video and audio the browser cannot play', () => {
  const player = (code: number, extra: Record<string, unknown> = {}) => ({
    target: { error: { code }, currentTime: 0, readyState: 0, ...extra },
  });

  it('probes on error 4 and shows the card when the file exists', async () => {
    const store = makeStore([item(1, 'video/x-msvideo')]);
    store.open(0);
    fetchMock.mockResolvedValueOnce(response(206));
    store.onMediaError(player(4));
    expect(store.currentMediaState()).toBe('probing');
    await flush();
    expect(store.currentMediaState()).toBe('unplayable');
    expect(store.loading).toBe(false);
    expect(store.fallbackText(store.getCurrentItem())).toBe("This browser can't play AVI (video/x-msvideo) files.");
  });

  it('treats a decode error (3) the same way', async () => {
    const store = makeStore([item(1, 'audio/midi')]);
    store.open(0);
    fetchMock.mockResolvedValueOnce(response(206));
    store.onMediaError(player(3, { readyState: 1 }));
    await flush();
    expect(store.currentMediaState()).toBe('unplayable');
  });

  it('shows the deleted overlay when the probe says the file is gone', async () => {
    const store = makeStore([item(1, 'video/mp4')]);
    store.open(0);
    fetchMock.mockResolvedValueOnce(response(404));
    store.onMediaError(player(4));
    await flush();
    expect(store.hasMediaError()).toBe(true);
  });

  it('keeps the overlay for a network error (2) and probes nothing', () => {
    const store = makeStore([item(1, 'video/mp4')]);
    store.open(0);
    store.onMediaError(player(2));
    expect(store.hasMediaError()).toBe(true);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('announces "Playback error" for an error after frames were presented', () => {
    const store = makeStore([item(1, 'video/mp4')]);
    store.open(0);
    store.onMediaError(player(3, { currentTime: 12, readyState: 4 }));
    expect(store.hasMediaError()).toBe(true);
    expect(store.announce).toHaveBeenLastCalledWith(expect.stringContaining('Playback error'));
    expect(fetchMock).not.toHaveBeenCalled();
  });
});

describe('a video whose picture cannot be decoded', () => {
  const metadata = (videoWidth = 0) => ({ target: { videoWidth, currentSrc: 'http://localhost/v1/resource/view?id=1&v=h1' } });

  it('enters the novideo layout with the poster and the picture note', async () => {
    const store = makeStore([item(1, 'video/x-matroska')]);
    store.open(0);
    fetchMock.mockResolvedValueOnce(response(200));
    store.onVideoMetadata(metadata());
    expect(store.currentMediaState()).toBe('novideo');
    expect(store.loading).toBe(false);
    await flush();
    expect(fetchMock.mock.calls[0][0]).toBe('/v1/resource/preview?id=1&width=600&v=h1&fallback=none');
    expect(store.novideoNoteText(store.getCurrentItem())).toBe("This browser can't show the picture of this MKV file. The sound still plays.");
    expect(store.novideoFor(store.getCurrentItem()).coverUrl).toMatch(/^blob:/);
    expect(store.announce).toHaveBeenLastCalledWith(expect.stringContaining('The sound still plays'));
  });

  it('is a plain audio card when the server finds no picture', async () => {
    const store = makeStore([item(1, 'video/webm')]);
    store.open(0);
    fetchMock.mockResolvedValueOnce(response(404, { body: { reason: 'no-picture' } }));
    store.onVideoMetadata(metadata());
    await flush();
    expect(store.currentMediaState()).toBe('novideo');
    expect(store.novideoNoteText(store.getCurrentItem())).toBe('');
    expect(store.announce).not.toHaveBeenCalledWith(expect.stringContaining('sound'));
  });

  it('is neutral when the server could not tell', async () => {
    const store = makeStore([item(1, 'video/x-matroska')]);
    store.open(0);
    fetchMock.mockResolvedValueOnce(response(404, { body: { reason: 'unavailable' } }));
    store.onVideoMetadata(metadata());
    await flush();
    expect(store.novideoNoteText(store.getCurrentItem())).toBe("If this file has a picture, this browser can't show it. The sound plays.");
  });

  it('does nothing for a video that has a picture', () => {
    const store = makeStore([item(1, 'video/mp4')]);
    store.open(0);
    store.onVideoMetadata(metadata(640));
    expect(store.currentMediaState()).not.toBe('novideo');
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('keeps the state through the load that follows, and does not look the poster up twice on reopen', async () => {
    const store = makeStore([item(1, 'video/x-matroska')]);
    store.open(0);
    fetchMock.mockResolvedValueOnce(response(200));
    store.onVideoMetadata(metadata());
    await flush();
    store.onMediaLoaded({ target: { currentSrc: 'http://localhost/v1/resource/view?id=1&v=h1' } });
    expect(store.currentMediaState()).toBe('novideo');
    store.close();
    store.open(0);
    store.onVideoMetadata(metadata());
    await flush();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});

describe('the stalled-load watchdog', () => {
  it('offers Download after the timeout, announced once, and never on a prompt load', () => {
    const store = makeStore([item(1, 'image/png'), item(2, 'image/png')]);
    store.stallTimeoutMs = 500;
    store.open(0);
    vi.advanceTimersByTime(499);
    expect(store.stalled).toBe(false);
    vi.advanceTimersByTime(2);
    expect(store.stalled).toBe(true);
    expect(store.announce).toHaveBeenLastCalledWith(expect.stringContaining('Still loading'));

    // The next item re-arms the watch and clears the flag.
    store._stepTo(1);
    expect(store.stalled).toBe(false);
    store.onMediaLoaded({ target: { currentSrc: 'http://localhost/v1/resource/view?id=2&v=h2' } });
    store.announce.mockClear();
    vi.advanceTimersByTime(2000);
    expect(store.stalled).toBe(false);
    expect(store.announce).not.toHaveBeenCalledWith(expect.stringContaining('Still loading'));
  });

  it('does not fire for a viewer that closed', () => {
    const store = makeStore([item(1, 'image/png')]);
    store.stallTimeoutMs = 500;
    store.open(0);
    store.close();
    vi.advanceTimersByTime(2000);
    expect(store.stalled).toBe(false);
  });
});
