/**
 * Frame-by-frame stepping of the viewer's <video> (docs/plans/2026-12-17-lightbox-media-compat.md,
 * section E), on the same `,` `.` keys and Previous/Next frame buttons as an animation.
 *
 * A browser exposes no "next frame" call and no frame rate, so a step is a seek whose result is
 * verified. Two ways to tell which frame is on screen, both exercised end to end in the plan's fifth
 * spike (24/25/60 fps VP9, 30 fps H.264 with B-frames, in Chromium, Firefox and WebKit):
 *
 *   mediaTime  requestVideoFrameCallback reports the presented frame's own timestamp (Chromium,
 *              WebKit). Previous seeks just before it; Next seeks one frame duration ahead (learned,
 *              1/24 s as a first guess), growing the reach until a new frame appears, then walks back
 *              to the first frame past the start. About two seeks per step.
 *   picture    Firefox reports the seek target as mediaTime, so it cannot identify a frame. The step
 *              seeks in 1/240 s increments until a 32x18 picture hash changes. Consecutive identical
 *              pictures cannot be told apart and step as one frame.
 *
 * The mode is detected once per stepper: seek to a time off the frame grid and see whether the exact
 * time comes back (not quantized: picture mode). Without requestVideoFrameCallback it is picture mode.
 *
 * Native objects (the stepper and the video) live in the module-level `rtv`, never on the Alpine
 * store. The store holds primitives the template reads.
 *
 * All store methods use `this` bound to the Alpine store.
 */
import { formatFrameTime } from './frameCapture.js';

const EPS = 1e-6;
const FRAME_CALLBACK_WAIT_MS = 150;
const BASE_CALLBACK_WAIT_MS = 400;
// How far to leave the frame on screen to learn its time (see ensureBase), tried in turn.
const BASE_AWAY = [0.05, 0.25, 1];
// How far before the presented frame's start Previous seeks, tried in turn.
const PREVIOUS_REACH = [0.001, 0.003, 0.008];
const SEEKED_WAIT_MS = 500;
const PICTURE_SEEK_STEP = 1 / 240;
const PICTURE_MAX_SEEKS = 120;
const FIRST_GUESS_DURATION = 1 / 24;
const MAX_REACH = 1;
const MAX_PENDING = 10;
const ANNOUNCE_MS = 250;

const CANCELLED = Symbol('cancelled');

/** A hash of the frame on screen: the video drawn into 32x18, every 8-bit channel. */
export function createFrameHasher(video) {
  const canvas = document.createElement('canvas');
  canvas.width = 32;
  canvas.height = 18;
  const ctx = canvas.getContext('2d', { willReadFrequently: true });
  return () => {
    ctx.drawImage(video, 0, 0, 32, 18);
    const d = ctx.getImageData(0, 0, 32, 18).data;
    let h = 2166136261;
    for (let i = 0; i < d.length; i += 4) {
      h = Math.imul(h ^ d[i], 16777619);
      h = Math.imul(h ^ d[i + 1], 16777619);
      h = Math.imul(h ^ d[i + 2], 16777619);
    }
    return h;
  };
}

/**
 * A stepper for one <video>. `step(direction)` resolves
 * { moved, edge: 'first'|'last'|null, time, cancelled? } and never rejects. `hash` is injectable for
 * tests; by default it draws the video. Run one step at a time.
 */
export function createVideoStepper(video, { hash } = {}) {
  let gen = 0;
  let mt = null; // mediaTime of the presented frame, when known
  let duration = 0; // learned frame duration
  let quantized = null; // null: not detected yet
  let parked = null; // currentTime the last step left the video at: a different one means somebody moved it
  let frameHash = hash || null;
  const hasFrameCallback = typeof video.requestVideoFrameCallback === 'function';

  const check = (g) => {
    if (g !== gen) throw CANCELLED;
  };

  // Seek and wait for the frame callback; resolves { fired, mt }. A callback can be skipped (WebKit
  // does it when a seek stays inside the shown frame), hence the timeout.
  const seekFrame = (g, t, wait = FRAME_CALLBACK_WAIT_MS) =>
    new Promise((resolve) => {
      let done = false;
      let handle;
      const timer = setTimeout(() => {
        if (!done) {
          done = true;
          // A skipped callback must not fire later into a step that has moved on.
          if (handle !== undefined) video.cancelVideoFrameCallback?.(handle);
          resolve({ fired: false });
        }
      }, wait);
      handle = video.requestVideoFrameCallback((_now, metadata) => {
        if (done) return;
        done = true;
        clearTimeout(timer);
        resolve({ fired: true, mt: metadata.mediaTime });
      });
      video.currentTime = Math.max(0, t);
    }).then((r) => { check(g); return r; });

  const seekAndWait = (g, t) =>
    new Promise((resolve) => {
      let done = false;
      const finish = () => { if (!done) { done = true; clearTimeout(timer); resolve(); } };
      const timer = setTimeout(finish, SEEKED_WAIT_MS);
      video.addEventListener('seeked', finish, { once: true });
      video.currentTime = Math.max(0, t);
    }).then(() => check(g));

  const currentHash = () => {
    frameHash ||= createFrameHasher(video);
    return frameHash();
  };

  async function ensureBase(g) {
    if (mt !== null) return;
    if (!hasFrameCallback) {
      mt = video.currentTime;
      return;
    }
    const at = video.currentTime;
    const r = await seekFrame(g, at, BASE_CALLBACK_WAIT_MS);
    if (r.fired) {
      mt = r.mt;
      return;
    }
    // WebKit drops the callback for a seek that stays inside the frame on screen, and currentTime is
    // not that frame's time: after playing through, the video sits at its duration while the last
    // frame starts a frame earlier, and Previous from there would seek inside the same frame and
    // report "first frame". Leave the frame and come back: the return seek must present it again.
    const total = video.duration;
    for (const away of BASE_AWAY) {
      const t = at - away >= 0 ? at - away : Number.isFinite(total) && at + away <= total ? at + away : null;
      if (t === null) continue;
      if (!(await seekFrame(g, t, BASE_CALLBACK_WAIT_MS)).fired) continue;
      const back = await seekFrame(g, at, BASE_CALLBACK_WAIT_MS);
      mt = back.fired ? back.mt : at;
      return;
    }
    mt = at;
  }

  async function detect(g) {
    if (quantized !== null) return;
    if (!hasFrameCallback) {
      quantized = false;
      return;
    }
    const total = video.duration;
    let probe = mt + 0.0123;
    if (Number.isFinite(total) && probe > total - 0.02) probe = mt - 0.0123;
    if (probe < 0) {
      quantized = true;
      return;
    }
    const r = await seekFrame(g, probe, BASE_CALLBACK_WAIT_MS);
    quantized = !(r.fired && Math.abs(r.mt - probe) < 1e-4);
    await seekFrame(g, mt, BASE_CALLBACK_WAIT_MS);
  }

  const parkedResult = (moved, edge) => {
    parked = video.currentTime;
    return { moved, edge, time: quantized ? mt : video.currentTime };
  };

  async function previousByTime(g) {
    if (mt <= EPS) return parkedResult(false, 'first');
    // WebKit snaps a seek this close below a frame's start back onto that frame and fires no callback
    // (it does when the video is parked just inside the frame, as after a Next, but not at its exact
    // start, as after the first step's learning seeks). A longer reach, still well under a frame,
    // gets past it; only a miss at every reach is the first frame.
    for (const reach of PREVIOUS_REACH) {
      const r = await seekFrame(g, mt - reach);
      if (!r.fired || r.mt >= mt - EPS) continue;
      mt = r.mt;
      return parkedResult(true, null);
    }
    return parkedResult(false, 'first');
  }

  async function nextByTime(g) {
    const start = mt;
    const total = video.duration;
    let reach = duration ? duration + 0.0005 : FIRST_GUESS_DURATION + 0.0005;
    let r;
    for (;;) {
      let target = start + reach;
      const atEnd = Number.isFinite(total) && target >= total;
      if (atEnd) target = total;
      r = await seekFrame(g, target);
      if (r.fired && r.mt > start + EPS) break;
      if (atEnd || reach > MAX_REACH) {
        // No frame after this one. Leave currentTime inside it (at the very end the element is 'ended').
        await seekFrame(g, start + 0.0005);
        return parkedResult(false, 'last');
      }
      reach += duration ? 1 / 240 : reach;
    }
    // The seek may have skipped frames (a long reach): walk back to the first one past the start.
    let cur = r.mt;
    for (;;) {
      const back = await seekFrame(g, cur - 0.001);
      if (back.fired && back.mt > start + EPS) cur = back.mt;
      else break;
    }
    await seekFrame(g, cur + 0.0005);
    if (!duration) duration = cur - start;
    mt = cur;
    return parkedResult(true, null);
  }

  async function nextByPicture(g) {
    const before = currentHash();
    const total = video.duration;
    let t = video.currentTime;
    for (let i = 0; i < PICTURE_MAX_SEEKS; i++) {
      t += PICTURE_SEEK_STEP;
      if (Number.isFinite(total) && t > total) break;
      await seekAndWait(g, t);
      if (currentHash() !== before) return parkedResult(true, null);
    }
    return parkedResult(false, 'last');
  }

  async function previousByPicture(g) {
    const before = currentHash();
    let t = video.currentTime;
    for (let i = 0; i < PICTURE_MAX_SEEKS; i++) {
      t -= PICTURE_SEEK_STEP;
      if (t < 0) break;
      await seekAndWait(g, t);
      if (currentHash() !== before) return parkedResult(true, null);
    }
    return parkedResult(false, 'first');
  }

  return {
    async step(direction) {
      const g = gen;
      try {
        if (parked === null || Math.abs(video.currentTime - parked) > EPS) mt = null;
        if (quantized !== false) {
          await ensureBase(g);
          await detect(g);
        }
        if (quantized) return await (direction > 0 ? nextByTime(g) : previousByTime(g));
        return await (direction > 0 ? nextByPicture(g) : previousByPicture(g));
      } catch (error) {
        // Never rejects: a failure of the engine is a step that did not move, so a caller's queue
        // ends instead of wedging.
        if (error !== CANCELLED) console.error('video step failed', error);
        let time = 0;
        try { time = video.currentTime; } catch { /* the element is what failed */ }
        return { moved: false, edge: null, time, cancelled: error === CANCELLED, failed: error !== CANCELLED };
      }
    },

    // The presented frame's own timestamp, while a step's result is still what the video shows
    // and the engine reports one (picture mode does not).
    presentedTime() {
      return quantized && mt !== null && parked !== null && Math.abs(video.currentTime - parked) < EPS ? mt : null;
    },

    // Cancels a running step and forgets everything learned about this video.
    reset() {
      gen++;
      mt = null;
      parked = null;
    },
  };
}

/** The one stepper on screen. Never reactive. */
let rtv = null;

export const videoStepState = {
  // True while steps are running or queued.
  videoStepBusy: false,
  // The counter's time while paused: "0:01.040". Empty while playing or before the first pause.
  videoStepText: '',
};

export const videoStepMethods = {
  // The video on screen has a decoded frame and is a real picture.
  videoStepAvailable() {
    return this.currentMediaKind() === 'video' && this.videoFrameReady && !this.isNovideo?.() && !this.isUnplayable?.();
  },

  // The frame-step buttons are shown for a video but inert until it has a decoded frame to step.
  frameStepDisabled() {
    return this.animMode ? false : !this.videoStepAvailable();
  },

  // The `,` `.` keys and the Previous/Next frame buttons. False (key left alone) when nothing steps.
  frameStep(direction) {
    if (this.animMode) return this.animStep(direction);
    return this.videoStepRequest(direction);
  },

  videoStepRequest(direction) {
    if (!this.videoStepAvailable()) return false;
    const video = this._currentVideoElement();
    if (!video) return false;
    if (!rtv || rtv.video !== video || rtv.src !== video.currentSrc) {
      this._videoStepReset();
      rtv = { video, src: video.currentSrc, stepper: createVideoStepper(video), pending: 0, dir: 0, running: false, announceTimer: null, silenced: false };
    }
    clearTimeout(rtv.announceTimer);
    rtv.silenced = false;
    if (!video.paused) video.pause();
    // A direction change drops what was queued the other way; the step in flight finishes.
    if (rtv.dir !== direction) rtv.pending = 0;
    rtv.dir = direction;
    rtv.pending = Math.min(MAX_PENDING, rtv.pending + 1);
    if (!rtv.running) this._videoStepPump(rtv);
    return true;
  },

  async _videoStepPump(run) {
    run.running = true;
    this.videoStepBusy = true;
    let last = null;
    try {
      while (run.pending > 0 && rtv === run) {
        run.pending--;
        const result = await run.stepper.step(run.dir);
        if (rtv !== run || result.cancelled) return;
        if (result.failed) {
          run.pending = 0;
          break;
        }
        last = result;
        this.videoStepText = formatFrameTime(result.time);
        // Past either end, more presses in that direction have nowhere to go.
        if (result.edge) run.pending = 0;
      }
    } finally {
      // Whatever ended the burst, a later press must be able to start the next one.
      if (rtv === run) {
        run.running = false;
        this.videoStepBusy = false;
      }
    }
    if (rtv !== run) return;
    // Only the frame the burst ended on is spoken, once the keys stop, unless something else was
    // announced while the steps ran.
    if (run.silenced) return;
    run.announceTimer = setTimeout(() => {
      if (rtv !== run || !last) return;
      this.announce(last.edge === 'first' ? 'First frame' : last.edge === 'last' ? 'Last frame' : `Frame at ${formatFrameTime(last.time)}`);
    }, ANNOUNCE_MS);
  },

  // A frame announcement still waiting out its coalescing delay is dropped when another message is
  // about to be spoken (a rate change, play or pause): the later action must be the last word.
  _videoStepSilence() {
    if (!rtv) return;
    clearTimeout(rtv.announceTimer);
    rtv.silenced = true;
  },

  // The presented frame's timestamp for Save frame, or null to use currentTime.
  videoPresentedTime(video) {
    return rtv && rtv.video === video ? rtv.stepper.presentedTime() : null;
  },

  // @seeked and @pause of the <video>: the counter follows the paused position, except while steps
  // are seeking through intermediate times.
  syncVideoTime(event) {
    const video = event?.target;
    if (!video || this.videoStepBusy || !video.paused || !this._isEventForCurrentMedia?.(event)) return;
    this.videoStepText = formatFrameTime(this.videoPresentedTime(video) ?? video.currentTime);
  },

  // @play of the <video>: the counter is for a paused picture.
  clearVideoTime() {
    this.videoStepText = '';
  },

  // One counter for both kinds of frame stepping.
  frameCounterShown() {
    if (this.animMode === 'decoder') return true;
    return this.mediaControlsKind?.() === 'video' && !this.mediaPlaying && this.videoStepText !== '';
  },

  frameCounterLabel() {
    return this.animMode === 'decoder' ? this.animCounterText() : this.videoStepText;
  },

  _videoStepReset() {
    if (rtv) {
      clearTimeout(rtv.announceTimer);
      rtv.stepper.reset();
      rtv = null;
    }
    this.videoStepBusy = false;
    this.videoStepText = '';
  },
};
