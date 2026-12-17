import { describe, it, expect, vi, afterEach } from 'vitest';
import { animKindOf, sniffUrl, confirmGifVerdict, stepTarget, frameCounterText, frameSpeech, mediaPlaybackMethods, mediaPlaybackState } from './mediaPlayback.js';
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

describe('confirmGifVerdict and the undecided sniff', () => {
  // A GIF whose first frame is bigger than the sniff window and carries no NETSCAPE2.0: header, one
  // image descriptor, `fill` bytes of LZW data in sub-blocks, then optionally a second frame.
  const header = [...new TextEncoder().encode('GIF89a'), 2, 0, 2, 0, 0xf7, 0, 0, ...new Array(768).fill(0)];
  const frame = (fill: number) => {
    const out = [0x2c, 0, 0, 0, 0, 2, 0, 2, 0, 0, 8];
    for (let left = fill; left > 0; left -= 255) out.push(Math.min(255, left), ...new Array(Math.min(255, left)).fill(1));
    out.push(0);
    return out;
  };
  const gif = (frames: number) => new Uint8Array([...header, ...Array.from({ length: frames }, () => frame(80000)).flat(), 0x3b]);
  const respond = (bytes: Uint8Array, init: ResponseInit = {}) =>
    vi.stubGlobal('fetch', vi.fn(async () => new Response(bytes, { status: 200, ...init })));

  afterEach(() => vi.unstubAllGlobals());

  it('a big first frame and no looping extension is undecided, not static', async () => {
    respond(gif(2).slice(0, 65536), { status: 206, headers: { 'Content-Range': 'bytes 0-65535/200000' } });
    expect(await sniffUrl('/x.gif', 'gif')).toEqual({ verdict: null, undecided: true });
  });

  it('the whole file settles it: two frames are animated, one is static', async () => {
    respond(gif(2));
    expect(await confirmGifVerdict('/x.gif')).toBe('animated');
    respond(gif(1));
    expect(await confirmGifVerdict('/x.gif')).toBe('static');
  });

  it('a broken file may still animate, so it is unknown; a failed read decides nothing', async () => {
    respond(new Uint8Array([...header, 0x99, 0x99]));
    expect(await confirmGifVerdict('/x.gif')).toBe('unknown');
    vi.stubGlobal('fetch', vi.fn(async () => new Response('no', { status: 500 })));
    expect(await confirmGifVerdict('/x.gif')).toBeNull();
  });
});
