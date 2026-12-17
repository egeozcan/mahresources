import { describe, it, expect } from 'vitest';
import { animKindOf, stepTarget, frameCounterText, frameSpeech, mediaPlaybackMethods, mediaPlaybackState } from './mediaPlayback.js';
import { frameCaptureMethods } from './frameCapture.js';

describe('animKindOf', () => {
  it('names the animated-capable types, APNG under both spellings', () => {
    expect(animKindOf('image/gif')).toBe('gif');
    expect(animKindOf('image/webp; charset=binary')).toBe('webp');
    expect(animKindOf('image/avif')).toBe('avif');
    expect(animKindOf('image/vnd.mozilla.apng')).toBe('apng');
    expect(animKindOf('image/apng')).toBe('apng');
  });
  it('is null for everything else', () => {
    for (const t of ['image/png', 'image/jpeg', 'video/mp4', '', undefined]) expect(animKindOf(t as string)).toBeNull();
  });
});

describe('stepTarget', () => {
  const loop = { count: 4, final: true, loop: Infinity };
  it('steps within range', () => {
    expect(stepTarget(1, 1, loop)).toEqual({ index: 2, edge: null });
    expect(stepTarget(2, -1, loop)).toEqual({ index: 1, edge: null });
  });
  it('wraps only a looping animation whose count is final', () => {
    expect(stepTarget(3, 1, loop)).toEqual({ index: 0, edge: null });
    expect(stepTarget(0, -1, loop)).toEqual({ index: 3, edge: null });
  });
  it('clamps finite and still-streaming animations and names the edge', () => {
    expect(stepTarget(3, 1, { count: 4, final: true, loop: 1 })).toEqual({ index: 3, edge: 'last' });
    expect(stepTarget(0, -1, { count: 4, final: true, loop: 1 })).toEqual({ index: 0, edge: 'first' });
    expect(stepTarget(3, 1, { count: 4, final: false, loop: Infinity })).toEqual({ index: 3, edge: null });
  });
  it('does nothing without frames', () => {
    expect(stepTarget(0, 1, { count: 0, final: false, loop: Infinity })).toEqual({ index: 0, edge: null });
  });
});

describe('frame text', () => {
  it('shows an ellipsis until the count is final', () => {
    expect(frameCounterText(3, 48, true)).toBe('Frame 4 / 48');
    expect(frameCounterText(3, 10, false)).toBe('Frame 4 / …');
    expect(frameCounterText(0, 0, false)).toBe('');
    expect(frameSpeech(3, 48, true)).toBe('Frame 4 of 48');
    expect(frameSpeech(3, 10, false)).toBe('Frame 4');
  });
});

describe('canCaptureFrame / hasFrameSource', () => {
  const store = (o: Record<string, unknown>) => ({ ...mediaPlaybackState, currentMediaKind: () => (o.kind ?? 'image'), videoFrameReady: false, ...o }) as any;
  it('a video needs its own ready flag, not the animation one', () => {
    expect(frameCaptureMethods.canCaptureFrame.call(store({ kind: 'video', videoFrameReady: true, animFrameReady: false }))).toBe(true);
    expect(frameCaptureMethods.hasFrameSource.call(store({ kind: 'image' }))).toBe(false);
  });
  it('needs a decoded frame in decoder mode for an animation', () => {
    const base = { items: [{ contentType: 'image/gif' }], currentIndex: 0 };
    expect(frameCaptureMethods.canCaptureFrame.call(store({ ...base, animMode: 'decoder', animFrameReady: true }))).toBe(true);
    expect(frameCaptureMethods.canCaptureFrame.call(store({ ...base, animMode: 'decoder', animFrameReady: false }))).toBe(false);
    expect(frameCaptureMethods.canCaptureFrame.call(store({ ...base, animMode: 'pauseOnly', animFrameReady: true }))).toBe(false);
  });
});
