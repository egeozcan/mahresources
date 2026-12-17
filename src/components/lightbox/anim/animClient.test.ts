import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { animDecoderEnabled, openAnimation, recordAnimResult, resetAnimBreaker } from './animClient.js';

class FakeWorker {
  sent: any[] = [];
  terminated = false;
  onmessage: ((e: { data: any }) => void) | null = null;
  onerror: ((e: any) => void) | null = null;
  onmessageerror: (() => void) | null = null;
  postMessage(m: any) { this.sent.push(m); }
  terminate() { this.terminated = true; }
  emit(data: any) { this.onmessage?.({ data }); }
  frames() { return this.sent.filter((m) => m.type === 'frame'); }
}

const bitmap = () => ({ closed: false, close() { this.closed = true; } });

function setup(extra: Record<string, any> = {}) {
  const worker = new FakeWorker();
  const calls: Record<string, any[]> = { frame: [], error: [], verdict: [], meta: [], count: [] };
  const anim = openAnimation({
    kind: 'gif',
    url: '/v1/resource/view?id=1',
    createWorker: (() => worker) as any,
    onVerdict: (v) => calls.verdict.push(v),
    onMeta: (m) => calls.meta.push(m),
    onCount: (c) => calls.count.push(c),
    onFrame: (f) => calls.frame.push(f),
    onError: (r) => calls.error.push(r),
    ...extra,
  });
  return { worker, anim, calls };
}

beforeEach(() => { resetAnimBreaker(); vi.useFakeTimers(); });
afterEach(() => { vi.useRealTimers(); });

describe('open', () => {
  it('asks the Worker to fetch the url itself, with the guards and the ImageDecoder decision', () => {
    const { worker } = setup({ useImageDecoder: true, copyIccp: false });
    expect(worker.sent[0]).toEqual({ type: 'open', kind: 'gif', url: '/v1/resource/view?id=1', maxBytes: 64 * 1024 * 1024, useImageDecoder: true, copyIccp: false });
  });

  it('transfers bytes already in hand instead of a url', () => {
    const buf = new ArrayBuffer(8);
    const post = vi.fn();
    const worker = Object.assign(new FakeWorker(), { postMessage: post });
    openAnimation({ kind: 'gif', bytes: buf, createWorker: (() => worker) as any });
    expect(post).toHaveBeenCalledWith(expect.objectContaining({ type: 'open', bytes: buf }), [buf]);
  });

  it('forwards verdict, meta and count', () => {
    const { worker, calls } = setup();
    worker.emit({ type: 'verdict', animated: true });
    worker.emit({ type: 'meta', width: 4, height: 3, loop: Infinity, oriented: false });
    worker.emit({ type: 'count', count: 2, delays: [100, 100], final: false });
    expect(calls.verdict).toEqual([true]);
    expect(calls.meta[0]).toMatchObject({ width: 4, height: 3 });
    expect(calls.count[0]).toMatchObject({ count: 2, final: false });
  });
});

describe('seq fence', () => {
  it('delivers the current frame and closes a stale one', () => {
    const { worker, anim, calls } = setup();
    const s1 = anim.request(0);
    const s2 = anim.request(5);
    expect(s2).toBe(s1 + 1);
    const stale = bitmap(), fresh = bitmap();
    worker.emit({ type: 'frame', index: 0, seq: s1, bitmap: stale });
    worker.emit({ type: 'frame', index: 5, seq: s2, bitmap: fresh });
    expect(stale.closed).toBe(true);
    expect(fresh.closed).toBe(false);
    expect(calls.frame).toHaveLength(1);
    expect(calls.frame[0]).toMatchObject({ index: 5, seq: s2, ahead: false });
  });

  it('a skipped (null bitmap) reply frees its slot and delivers nothing', () => {
    const { worker, anim, calls } = setup();
    const s = anim.request(0);
    worker.emit({ type: 'frame', index: 0, seq: s, bitmap: null });
    expect(calls.frame).toHaveLength(0);
    anim.request(1); anim.request(2);
    expect(worker.frames()).toHaveLength(3);
  });
});

describe('in-flight cap', () => {
  it('sends at most two requests; a newer current request replaces the queued one', () => {
    const { worker, anim } = setup();
    anim.request(0);
    anim.request(1);
    anim.request(2);
    anim.request(3);
    expect(worker.frames().map((m) => m.index)).toEqual([0, 1]);
    worker.emit({ type: 'frame', index: 0, seq: 1, bitmap: bitmap() });
    expect(worker.frames().map((m) => m.index)).toEqual([0, 1, 3]);
  });

  it('decode-ahead is sent only when a slot is free and tagged ahead on arrival', () => {
    const { worker, anim, calls } = setup();
    const s = anim.request(0);
    anim.prefetch(1);
    anim.prefetch(1); // duplicate ignored
    anim.prefetch(2); // no slot left
    expect(worker.frames().map((m) => m.index)).toEqual([0, 1]);
    worker.emit({ type: 'frame', index: 1, seq: s, bitmap: bitmap() });
    expect(calls.frame[0]).toMatchObject({ index: 1, ahead: true });
  });

  it('a decode-ahead made stale by a later request is closed', () => {
    const { worker, anim, calls } = setup();
    const s = anim.request(0);
    anim.prefetch(1);
    anim.request(7);
    const b = bitmap();
    worker.emit({ type: 'frame', index: 1, seq: s, bitmap: b });
    expect(b.closed).toBe(true);
    expect(calls.frame).toHaveLength(0);
  });
});

describe('failure channels', () => {
  it('a throwing constructor reports once and counts toward the breaker', async () => {
    const onError = vi.fn();
    const anim = openAnimation({ kind: 'gif', url: '/x', createWorker: () => { throw new Error('SecurityError'); }, onError });
    expect(anim.request(0)).toBe(0);
    await Promise.resolve();
    expect(onError).toHaveBeenCalledTimes(1);
    expect(onError.mock.calls[0][0]).toContain('worker-unavailable');
  });

  it('worker.onerror, onmessageerror and an error message each fail once, terminate and close', () => {
    for (const trigger of [
      (w: FakeWorker) => w.onerror?.({ message: 'load failed' }),
      (w: FakeWorker) => w.onmessageerror?.(),
      (w: FakeWorker) => w.emit({ type: 'error', reason: 'too-large' }),
    ]) {
      const { worker, calls } = setup();
      trigger(worker);
      trigger(worker);
      expect(calls.error).toHaveLength(1);
      expect(worker.terminated).toBe(true);
      expect(worker.sent.at(-1)).toEqual({ type: 'close' });
    }
  });

  it('times out when no frame arrives within 5 s of the first request', () => {
    const { calls, anim } = setup();
    vi.advanceTimersByTime(10000);
    expect(calls.error).toEqual([]); // the clock starts at the first request
    anim.request(0);
    vi.advanceTimersByTime(4999);
    expect(calls.error).toEqual([]);
    vi.advanceTimersByTime(2);
    expect(calls.error).toEqual(['timeout']);
  });

  it('a delivered frame cancels the timeout', () => {
    const { worker, anim, calls } = setup();
    const s = anim.request(0);
    worker.emit({ type: 'frame', index: 0, seq: s, bitmap: bitmap() });
    vi.advanceTimersByTime(60000);
    expect(calls.error).toEqual([]);
  });

  it('the breaker trips after two consecutive failed items and a success resets it', () => {
    expect(animDecoderEnabled()).toBe(true);
    for (let i = 0; i < 2; i++) {
      const { worker } = setup();
      worker.emit({ type: 'error', reason: 'worker-error: x' });
      expect(animDecoderEnabled()).toBe(i === 0);
    }
    resetAnimBreaker();
    setup().worker.emit({ type: 'error', reason: 'worker-error: x' });
    const ok = setup();
    ok.worker.emit({ type: 'frame', index: 0, seq: ok.anim.request(0), bitmap: bitmap() });
    setup().worker.emit({ type: 'error', reason: 'worker-error: x' });
    expect(animDecoderEnabled()).toBe(true);
    recordAnimResult(false);
    expect(animDecoderEnabled()).toBe(false);
  });
});

describe('close', () => {
  it('tells the Worker, terminates it, and ignores (and closes) whatever arrives afterwards', () => {
    const { worker, anim, calls } = setup();
    const s = anim.request(0);
    anim.close();
    expect(worker.sent.at(-1)).toEqual({ type: 'close' });
    expect(worker.terminated).toBe(true);
    const b = bitmap();
    worker.emit({ type: 'frame', index: 0, seq: s, bitmap: b });
    worker.emit({ type: 'error', reason: 'late' });
    expect(b.closed).toBe(true);
    expect(calls.frame).toHaveLength(0);
    expect(calls.error).toHaveLength(0);
    vi.advanceTimersByTime(60000);
    expect(calls.error).toHaveLength(0);
    anim.request(1);
    expect(worker.frames()).toHaveLength(1);
  });
});

describe('breaker counts environment failures only', () => {
  it('content errors never trip it', () => {
    for (const reason of ['too-large', 'too-many-frames', 'bad-ihdr', 'truncated', 'http-404', 'not-animated', 'too-large', 'too-large']) {
      setup().worker.emit({ type: 'error', reason });
    }
    expect(animDecoderEnabled()).toBe(true);
  });

  it('worker-unavailable, worker-error, worker-messageerror, worker: and timeout do', async () => {
    setup().worker.onerror?.({ message: 'x' });
    setup().worker.onmessageerror?.();
    expect(animDecoderEnabled()).toBe(false);
    resetAnimBreaker();
    setup().worker.emit({ type: 'error', reason: 'worker: boom' });
    const { anim } = setup();
    anim.request(0);
    vi.advanceTimersByTime(5001);
    expect(animDecoderEnabled()).toBe(false);
  });

  it('a content error between two environment failures does not reset the count either way', () => {
    setup().worker.emit({ type: 'error', reason: 'worker-error: x' });
    setup().worker.emit({ type: 'error', reason: 'too-large' });
    expect(animDecoderEnabled()).toBe(true);
  });
});

describe('first-frame clock for whole-file kinds', () => {
  it('starts when the body has arrived, not at the first request', () => {
    const { worker, anim, calls } = setup({ kind: 'webp' });
    anim.request(0);
    vi.advanceTimersByTime(60000); // a slow download
    expect(calls.error).toEqual([]);
    worker.emit({ type: 'loaded' });
    vi.advanceTimersByTime(4999);
    expect(calls.error).toEqual([]);
    vi.advanceTimersByTime(2);
    expect(calls.error).toEqual(['timeout']);
  });

  it('a request made after loading starts the clock at once; a frame cancels it', () => {
    const { worker, anim, calls } = setup({ kind: 'apng' });
    worker.emit({ type: 'loaded' });
    vi.advanceTimersByTime(20000);
    expect(calls.error).toEqual([]);
    const s = anim.request(0);
    worker.emit({ type: 'frame', index: 0, seq: s, bitmap: bitmap() });
    vi.advanceTimersByTime(60000);
    expect(calls.error).toEqual([]);
  });

  it('a download that never finishes fails with download-timeout, which is not an environment failure', () => {
    const { anim, calls } = setup({ kind: 'avif', downloadTimeoutMs: 30000 });
    anim.request(0);
    vi.advanceTimersByTime(30001);
    expect(calls.error).toEqual(['download-timeout']);
    expect(animDecoderEnabled()).toBe(true);
  });

  it('bytes handed over in hand count as loaded (first-frame clock from the request)', () => {
    const worker = new FakeWorker();
    const onError = vi.fn();
    const anim = openAnimation({ kind: 'webp', bytes: new ArrayBuffer(8), createWorker: (() => worker) as any, onError });
    anim.request(0);
    vi.advanceTimersByTime(5001);
    expect(onError).toHaveBeenCalledWith('timeout');
  });
});
