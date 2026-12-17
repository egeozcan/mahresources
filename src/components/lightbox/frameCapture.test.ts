import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { formatFrameTime, frameCaptureMethods, frameCaptureState } from './frameCapture.js';

describe('formatFrameTime', () => {
  it('matches the server names', () => {
    expect(formatFrameTime(0)).toBe('0:00.000');
    expect(formatFrameTime(83.4567)).toBe('1:23.457');
    expect(formatFrameTime(3723.04)).toBe('1:02:03.040');
    expect(formatFrameTime(59.9996)).toBe('1:00.000');
  });
});

describe('frame card', () => {
  let store: any;

  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal('URL', { ...URL, createObjectURL: vi.fn(), revokeObjectURL: vi.fn() });
    store = { ...frameCaptureState, ...frameCaptureMethods };
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('a dismissed card is not brought back by a late result', () => {
    store._setFrameCard({ seq: 1, status: 'saving', label: '0:01.000' });
    store.dismissFrameCard();
    store._finishFrameCard(1, { status: 'error', message: 'late' });
    expect(store.frameCard).toBeNull();
  });

  it('a slower, older upload does not take the card back from a newer capture', () => {
    store._setFrameCard({ seq: 1, status: 'saving', label: '0:01.000', thumbUrl: 'blob:1' });
    store._setFrameCard({ seq: 2, status: 'saving', label: '0:02.000', thumbUrl: 'blob:2' });
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:1');

    store._finishFrameCard(1, { status: 'saved', resourceId: 10 });
    expect(store.frameCard).toMatchObject({ seq: 2, status: 'saving' });

    store._finishFrameCard(2, { status: 'saved', resourceId: 11 });
    expect(store.frameCard).toMatchObject({ seq: 2, status: 'saved', resourceId: 11 });
    expect(store.frameCardResourceUrl()).toBe('/resource?id=11');
  });

  it('a saved card hides itself unless held; an error stays', () => {
    store._setFrameCard({ seq: 1, status: 'saving', label: '0:01.000' });
    store._finishFrameCard(1, { status: 'saved', resourceId: 10 });
    store.holdFrameCard('hover', true);
    store.holdFrameCard('focus', true);
    store.holdFrameCard('hover', false);
    vi.advanceTimersByTime(60_000);
    expect(store.frameCard).not.toBeNull();
    store.holdFrameCard('focus', false);
    vi.advanceTimersByTime(6_000);
    expect(store.frameCard).toBeNull();

    store._setFrameCard({ seq: 2, status: 'saving', label: '0:02.000' });
    store._finishFrameCard(2, { status: 'error', message: 'nope' });
    vi.advanceTimersByTime(60_000);
    expect(store.frameCard).toMatchObject({ status: 'error' });
  });
});

describe('_captureSource for a video', () => {
  const video = { readyState: 4, videoWidth: 4, videoHeight: 3, currentTime: 1.5 };
  const make = () => ({
    ...frameCaptureState,
    ...frameCaptureMethods,
    animMode: null,
    announce: vi.fn(),
    _currentVideoElement: () => video,
  });

  beforeEach(() => {
    vi.stubGlobal('document', { createElement: () => ({ width: 0, height: 0, getContext: () => ({ drawImage() {} }) }) });
  });
  afterEach(() => vi.unstubAllGlobals());

  it('names a displayed historical version so the server does not judge it by the current file', () => {
    const src = make()._captureSource({ id: 7, displayedVersion: { id: 42 } });
    expect(src.fields).toEqual({ time: '1.5', versionId: '42' });
  });

  it('sends no versionId when no version is displayed', () => {
    expect(make()._captureSource({ id: 7 }).fields).toEqual({ time: '1.5' });
  });
});
