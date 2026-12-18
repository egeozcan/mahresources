import { describe, it, expect } from 'vitest';
import { createVideoStepper, videoStepMethods } from './videoStep.js';

/**
 * A video element reduced to what the stepper touches. Frame k covers [k/fps, (k+1)/fps).
 * `quantized` is Chromium and WebKit (rVFC mediaTime is the frame's own timestamp); otherwise
 * mediaTime is the seek target, as in Firefox. `skipSameFrame` drops the callback for a seek that
 * stays in the shown frame (WebKit sometimes does).
 */
class FakeVideo {
  paused = true;
  duration: number;
  private t = 0;
  private callbacks: Array<(now: number, md: { mediaTime: number }) => void> = [];
  private seekedListeners: Array<() => void> = [];
  private shown = 0;
  seeks = 0;
  // A seek this close below a frame's start lands on that frame (WebKit snaps to its time scale).
  snap = 0;
  constructor(public fps: number, frames: number, public quantized = true, public skipSameFrame = false, rvfc = true) {
    this.duration = frames / fps;
    if (!rvfc) (this as any).requestVideoFrameCallback = undefined;
    else (this as any).requestVideoFrameCallback = (cb: any) => { this.callbacks.push(cb); return 1; };
  }
  get frameCount() { return Math.round(this.duration * this.fps); }
  get currentTime() { return this.t; }
  set currentTime(v: number) {
    this.seeks++;
    const t = Math.min(Math.max(0, v), this.duration);
    let frame = Math.min(this.frameCount - 1, Math.floor(t * this.fps + 1e-9));
    if (this.snap && (frame + 1) / this.fps - t < this.snap) frame = Math.min(this.frameCount - 1, frame + 1);
    const same = frame === this.shown;
    this.t = t;
    this.shown = frame;
    setTimeout(() => {
      const md = { mediaTime: this.quantized ? frame / this.fps : t };
      if (!(this.skipSameFrame && same)) {
        const cbs = this.callbacks;
        this.callbacks = [];
        for (const cb of cbs) cb(0, md);
      }
      const ls = this.seekedListeners;
      this.seekedListeners = [];
      for (const l of ls) l();
    }, 0);
  }
  get frame() { return this.shown; }
  addEventListener(name: string, fn: () => void) { if (name === 'seeked') this.seekedListeners.push(fn); }
  removeEventListener() {}
  pause() { this.paused = true; }
}

const stepper = (v: FakeVideo) => createVideoStepper(v as any, { hash: () => v.frame });

async function walk(v: FakeVideo, dir: 1 | -1, n: number, s = stepper(v)) {
  const seen = [v.frame];
  for (let i = 0; i < n; i++) { await s.step(dir); seen.push(v.frame); }
  return seen;
}

describe.each([
  ['24 fps', 24],
  ['25 fps', 25],
  ['60 fps', 60],
])('stepping a quantized-mediaTime engine, %s', (_name, fps) => {
  it('visits 12 consecutive frames forward and retraces them back, exactly', async () => {
    const v = new FakeVideo(fps, fps * 3);
    v.currentTime = 0.5;
    await new Promise((r) => setTimeout(r, 5));
    const start = v.frame;
    const s = stepper(v);
    const forward = [start];
    for (let i = 0; i < 12; i++) { await s.step(1); forward.push(v.frame); }
    expect(forward).toEqual(Array.from({ length: 13 }, (_, i) => start + i));
    const back = [v.frame];
    for (let i = 0; i < 12; i++) { await s.step(-1); back.push(v.frame); }
    expect(back).toEqual([...forward].reverse());
  });
});

describe('stepping details', () => {
  it('parks currentTime inside the presented frame after a Next', async () => {
    const v = new FakeVideo(25, 75);
    const s = stepper(v);
    await s.step(1);
    await s.step(1);
    expect(v.currentTime).toBeGreaterThan(2 / 25);
    expect(v.currentTime).toBeLessThan(3 / 25);
  });

  it('reports the presented media time and the frame time', async () => {
    const v = new FakeVideo(25, 75);
    const s = stepper(v);
    const r = await s.step(1);
    expect(r).toMatchObject({ moved: true, edge: null });
    expect(r.time).toBeCloseTo(0.04, 6);
    expect(s.presentedTime()).toBeCloseTo(0.04, 6);
  });

  it('forgets the presented time once the video moved by other means', async () => {
    const v = new FakeVideo(25, 75);
    const s = stepper(v);
    await s.step(1);
    v.currentTime = 1.7;
    expect(s.presentedTime()).toBeNull();
    await s.step(1);
    expect(v.frame).toBe(43);
  });

  it('stays on the first frame and says so', async () => {
    const v = new FakeVideo(25, 75);
    const s = stepper(v);
    expect(await s.step(-1)).toMatchObject({ moved: false, edge: 'first' });
    expect(v.frame).toBe(0);
    await s.step(1);
    await s.step(-1);
    expect(await s.step(-1)).toMatchObject({ moved: false, edge: 'first' });
  });

  it('stays on the last frame and says so, without a long search', async () => {
    const v = new FakeVideo(25, 25);
    v.currentTime = v.duration;
    await new Promise((r) => setTimeout(r, 5));
    const s = stepper(v);
    v.seeks = 0;
    const r = await s.step(1);
    expect(r).toMatchObject({ moved: false, edge: 'last' });
    expect(v.frame).toBe(24);
    expect(v.seeks).toBeLessThan(12);
  });

  it('survives a callback that never comes for a seek inside the same frame (WebKit)', async () => {
    const v = new FakeVideo(25, 75, true, true);
    const s = stepper(v);
    const seen = await walk(v, 1, 4, s);
    expect(seen).toEqual([0, 1, 2, 3, 4]);
    const back = await walk(v, -1, 4, s);
    expect(back).toEqual([4, 3, 2, 1, 0]);
  }, 20000);

  it('steps back from the ended state to the last-but-one frame when the engine skips the callback for a seek inside the same frame (WebKit)', async () => {
    const v = new FakeVideo(25, 75, true, true);
    v.snap = 0.0015;
    v.currentTime = v.duration;
    await new Promise((r) => setTimeout(r, 5));
    expect(v.frame).toBe(74);
    const s = stepper(v);
    // The first step has no callback to learn the frame on screen from: it must not take the end
    // of the clip for that frame's time and report "first frame" from there.
    expect(await s.step(-1)).toMatchObject({ moved: true, edge: null });
    expect(v.frame).toBe(73);
    expect(s.presentedTime()).toBeCloseTo(73 / 25, 6);
    expect(await s.step(1)).toMatchObject({ moved: true, edge: null });
    expect(v.frame).toBe(74);
    expect(await s.step(1)).toMatchObject({ moved: false, edge: 'last' });
  });

  it('learns a variable frame rate by checking every step against the media time', async () => {
    // Alternating 40 and 80 ms frames: frame k starts at the cumulative sum.
    const starts = [0];
    for (let i = 0; i < 20; i++) starts.push(starts[i] + (i % 2 ? 0.08 : 0.04));
    const v = new FakeVideo(25, 75);
    const frameAt = (t: number) => starts.findIndex((s, i) => t >= s - 1e-9 && t < (starts[i + 1] ?? Infinity) - 1e-9);
    let t = 0;
    let shown = 0;
    const cbs: any[] = [];
    const seekedL: any[] = [];
    const fake: any = {
      paused: true, duration: 1.2,
      get currentTime() { return t; },
      set currentTime(x: number) {
        t = Math.min(Math.max(0, x), 1.2);
        shown = frameAt(t);
        setTimeout(() => { const c = cbs.splice(0); c.forEach((f) => f(0, { mediaTime: starts[shown] })); seekedL.splice(0).forEach((f) => f()); }, 0);
      },
      requestVideoFrameCallback: (cb: any) => { cbs.push(cb); },
      addEventListener: (n: string, f: any) => { if (n === 'seeked') seekedL.push(f); },
      removeEventListener() {},
    };
    const s = createVideoStepper(fake, { hash: () => shown });
    const seen = [shown];
    for (let i = 0; i < 10; i++) { await s.step(1); seen.push(shown); }
    expect(seen).toEqual([0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10]);
  });
});

describe('stepping an engine whose mediaTime is not quantized (Firefox), by picture', () => {
  it('visits 12 distinct frames forward and retraces them back', async () => {
    const v = new FakeVideo(25, 75, false);
    v.currentTime = 0.5;
    await new Promise((r) => setTimeout(r, 5));
    const s = stepper(v);
    const forward = [v.frame];
    for (let i = 0; i < 12; i++) { await s.step(1); forward.push(v.frame); }
    expect(forward).toEqual(Array.from({ length: 13 }, (_, i) => 12 + i));
    const back = [v.frame];
    for (let i = 0; i < 12; i++) { await s.step(-1); back.push(v.frame); }
    expect(back).toEqual([...forward].reverse());
  });

  it('is chosen without requestVideoFrameCallback too', async () => {
    const v = new FakeVideo(25, 75, true, false, false);
    const s = stepper(v);
    await s.step(1);
    await s.step(1);
    expect(v.frame).toBe(2);
    expect(s.presentedTime()).toBeNull();
  });

  it('says it is at the first frame, and at the last', async () => {
    const v = new FakeVideo(25, 10, false);
    const s = stepper(v);
    expect(await s.step(-1)).toMatchObject({ moved: false, edge: 'first' });
    v.currentTime = v.duration - 0.001;
    await new Promise((r) => setTimeout(r, 5));
    expect(await s.step(1)).toMatchObject({ moved: false, edge: 'last' });
  });
});

describe('cancelling', () => {
  it('a reset makes a running step end without moving on', async () => {
    const v = new FakeVideo(25, 75);
    const s = stepper(v);
    const p = s.step(1);
    s.reset();
    const r = await p;
    expect(r.cancelled).toBe(true);
  });
});

describe('frameStepDisabled', () => {
  const store = (extra: Record<string, unknown>) => ({ ...videoStepMethods, animMode: null, currentMediaKind: () => 'video', videoFrameReady: true, isNovideo: () => false, isUnplayable: () => false, ...extra }) as any;

  it('is off for a video with a decoded frame and for a decoder-mode animation', () => {
    expect(store({}).frameStepDisabled()).toBe(false);
    expect(store({ animMode: 'decoder', videoFrameReady: false }).frameStepDisabled()).toBe(false);
  });

  it('is on while a video has no frame yet or shows no picture', () => {
    expect(store({ videoFrameReady: false }).frameStepDisabled()).toBe(true);
    expect(store({ isNovideo: () => true }).frameStepDisabled()).toBe(true);
  });
});

describe('a skipped frame callback', () => {
  it('is cancelled when its wait times out, so it cannot fire into a later step', async () => {
    const v = new FakeVideo(24, 24 * 3, true, true);
    const cancelled: number[] = [];
    (v as any).cancelVideoFrameCallback = (h: number) => cancelled.push(h);
    // A seek inside the shown frame never calls back on this engine; the stepper's wait gives up.
    await stepper(v).step(1).catch(() => {});
    expect(cancelled.length).toBeGreaterThan(0);
  });
});

describe('a stepper that throws', () => {
  class FlakyVideo extends FakeVideo {
    boom = false;
    currentSrc = 'blob:flaky';
    get currentTime() {
      if (this.boom) {
        this.boom = false;
        throw new Error('decoder fell over');
      }
      return super.currentTime;
    }
    set currentTime(v: number) { super.currentTime = v; }
  }

  const until = async (fn: () => boolean) => {
    for (let i = 0; i < 200 && !fn(); i++) await new Promise((r) => setTimeout(r, 5));
    expect(fn()).toBe(true);
  };

  it('does not wedge the pump: the next press steps', async () => {
    const v = new FlakyVideo(25, 75);
    const store: any = {
      ...videoStepMethods,
      videoStepBusy: false,
      videoStepText: '',
      animMode: '',
      currentMediaKind: () => 'video',
      videoFrameReady: true,
      isNovideo: () => false,
      isUnplayable: () => false,
      _currentVideoElement: () => v,
      announce() {},
    };
    v.boom = true;
    expect(store.videoStepRequest(1)).toBe(true);
    await until(() => !store.videoStepBusy);
    expect(store.videoStepText).toBe('');

    expect(store.videoStepRequest(1)).toBe(true);
    await until(() => store.videoStepText !== '' && !store.videoStepBusy);
    expect(v.frame).toBe(1);
    store._videoStepReset();
  });
});
