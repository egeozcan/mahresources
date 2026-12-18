/**
 * Animated images in the viewer: GIF, APNG, animated WebP and animated AVIF
 * (docs/plans/2026-12-17-lightbox-media-compat.md, section B).
 *
 * An animation candidate is first decided: a 64 KB Range read says static or animated, and the
 * session remembers the answer by URL. A static file takes today's path untouched. An animated one
 * opens in one of two modes:
 *
 *   decoder     a Worker (anim/animWorker.js) hands over composited frames; they are drawn on a
 *               <canvas> laid over the <img>, which stays in layout at opacity 0 (it keeps the hit
 *               testing, the alt text and the natural size every zoom and crop calculation reads).
 *               Play/Pause, Previous/Next frame, the counter and Save frame work.
 *   pause-only  the native <img> animates; Pause swaps in a still of frame 1. Used whenever the
 *               decoder cannot be (AVIF without ImageDecoder, a guard trip, a Worker failure,
 *               the session circuit breaker) and for a GIF whose confirming read of the whole file
 *               (confirmGifVerdict) ends 'unknown'. A sniff verdict of 'unknown' is not pause-only: it
 *               starts decoder mode like 'animated', the Worker decides, and a one-frame result
 *               drops back to the plain image.
 *
 * Native objects (the Worker client, ImageBitmaps, the canvas, timers) live in the module-level
 * `rt`, never on the Alpine store: a proxied native object breaks transfer. The store holds only
 * primitives, which the template reads. Everything asynchronous is fenced by `_animToken`, bumped
 * by every teardown, so an answer for an item that is no longer on screen is dropped.
 *
 * All methods use `this` bound to the Alpine store.
 */
import { animDecoderEnabled, openAnimation } from './anim/animClient.js';
import { createGifParser } from './anim/gifDecoder.js';
import { MAX_BYTES, frameCacheCapacity } from './anim/guards.js';
import { sniffAnimated } from './anim/sniff.js';
import { askToConfirm } from '../confirmDialog.js';
import { displayedUrl, mediaKind } from './mediaKind.js';

const SNIFF_BYTES = 64 * 1024;
const FRAME_ANNOUNCE_MS = 250;
const DEFAULT_DELAY_MS = 100;

/** The animation kind a content type may be, or null for a type that never animates. */
export function animKindOf(contentType) {
  switch ((contentType || '').split(';')[0].trim().toLowerCase()) {
    case 'image/gif':
      return 'gif';
    case 'image/webp':
      return 'webp';
    case 'image/avif':
      return 'avif';
    case 'image/apng':
    case 'image/vnd.mozilla.apng':
      return 'apng';
    default:
      return null;
  }
}

/**
 * The frame to show after a step. Looping animations (forever) wrap once the count is final;
 * finite ones, and animations still streaming, clamp. `edge` names the end that was hit.
 * @returns {{ index: number, edge: 'first'|'last'|null }}
 */
export function stepTarget(current, direction, { count, final, loop }) {
  const target = current + direction;
  if (count <= 0) return { index: current, edge: null };
  if (target < 0) {
    if (final && loop === Infinity) return { index: count - 1, edge: null };
    return { index: 0, edge: 'first' };
  }
  if (target >= count) {
    if (final && loop === Infinity) return { index: 0, edge: null };
    return { index: count - 1, edge: final ? 'last' : null };
  }
  return { index: target, edge: null };
}

/** "Frame 4 / 48" for the counter; "Frame 4" while the count is not final. */
export function frameCounterText(index, count, final) {
  if (count <= 0) return '';
  return final ? `Frame ${index + 1} / ${count}` : `Frame ${index + 1} / …`;
}

/** What a screen reader hears for a step ("of", not the counter's slash). */
export function frameSpeech(index, count, final) {
  return final ? `Frame ${index + 1} of ${count}` : `Frame ${index + 1}`;
}

/** Per-session verdicts by displayed URL: { verdict: 'static' | 'animated' | 'unknown', oriented }. */
const verdicts = new Map();

/** Test hook: forgets every verdict. */
export function resetAnimVerdicts() {
  verdicts.clear();
}

/**
 * Reads the first 64 KB of the file with a Range request and decides. Resolves
 * { verdict, oriented, bytes } where bytes is the whole file when it fit in the window (so a
 * small animated GIF is not downloaded twice); { verdict: null } means "leave it to the plain
 * <img>" (a network failure, an error status, or a GIF still undecided at 64 KB).
 */
export async function sniffUrl(url, kind, signal) {
  let response;
  try {
    response = await fetch(url, { headers: { Range: `bytes=0-${SNIFF_BYTES - 1}` }, signal, credentials: 'same-origin' });
  } catch {
    return { verdict: null };
  }
  if (!response.ok) {
    response.body?.cancel?.().catch(() => {});
    return { verdict: null };
  }
  const chunks = [];
  let total = 0;
  let ended = false;
  try {
    const reader = response.body.getReader();
    while (total < SNIFF_BYTES) {
      const { done, value } = await reader.read();
      if (done) { ended = true; break; }
      chunks.push(value);
      total += value.length;
    }
    if (!ended) reader.cancel().catch(() => {});
  } catch {
    return { verdict: null };
  }
  const bytes = new Uint8Array(total);
  let o = 0;
  for (const c of chunks) { bytes.set(c, o); o += c.length; }
  // A 206 carries the file's size; a 200 that ended inside the window is the whole file.
  const range = /\/(\d+)\s*$/.exec(response.headers.get('Content-Range') || '');
  const whole = response.status === 206 ? !!range && Number(range[1]) === total : ended;

  if (kind === 'gif') {
    const parser = createGifParser();
    parser.push(bytes);
    if (whole) parser.end();
    if (parser.status === 'error') return { verdict: 'unknown', oriented: false };
    if (parser.verdict === 'static') return { verdict: 'static', oriented: false };
    if (parser.verdict === 'animated') return { verdict: 'animated', oriented: false, bytes: whole ? bytes : null };
    // A first frame bigger than the window, and no looping extension before it: a still, or a
    // non-looping animation. Only the whole file can say; the caller confirms after the <img> loaded.
    return whole ? { verdict: 'static', oriented: false } : { verdict: null, undecided: true };
  }
  const sniff = sniffAnimated(bytes, kind);
  return { verdict: sniff.verdict, oriented: sniff.oriented };
}

/**
 * Decides a GIF the 64 KB window left open by reading the whole file (the <img> has just loaded
 * it, so this is normally an HTTP-cache hit; with auth on it is a cheap revalidation) and stopping
 * at the first verdict. Resolves 'animated', 'static', 'unknown' (a parse error or a file over
 * the size guard: it may animate, so it gets pause-only controls) or null (the read failed).
 */
export async function confirmGifVerdict(url, signal) {
  let response;
  try {
    response = await fetch(url, { signal, credentials: 'same-origin' });
  } catch {
    return null;
  }
  if (!response.ok || !response.body) {
    response.body?.cancel?.().catch(() => {});
    return null;
  }
  const parser = createGifParser();
  const reader = response.body.getReader();
  let total = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) {
        parser.end();
        break;
      }
      total += value.length;
      if (total > MAX_BYTES) {
        reader.cancel().catch(() => {});
        return 'unknown';
      }
      parser.push(value);
      if (parser.status === 'error' || parser.verdict) {
        reader.cancel().catch(() => {});
        break;
      }
    }
  } catch {
    return null;
  }
  if (parser.status === 'error') return 'unknown';
  return parser.verdict === 'animated' ? 'animated' : 'static';
}

/** The one runtime on screen. Never reactive. */
let rt = null;

const reducedMotionQuery = () => (typeof matchMedia === 'function' ? matchMedia('(prefers-reduced-motion: reduce)') : null);

export const mediaPlaybackState = {
  // '' none | 'sniffing' (deciding static or animated) | 'starting' (decoder opened, no frame yet) | 'ready'
  animPhase: '',
  // '' | 'decoder' | 'pause-only'
  animMode: '',
  animPlaying: false,
  animFrameIndex: 0,
  animFrameCount: 0,
  animCountFinal: false,
  // True while decoder mode has a composited current frame: Save frame's readiness.
  animFrameReady: false,
  // What the <img> shows instead of the file's URL: the frame-1 blob (decoder mode) or a still (pause-only, paused).
  animImgSrc: '',
  // True while the <img> was rendered before the verdict (normal motion only; see animHoldsImg).
  animImgEarly: false,
  // The complete original file as a blob URL, swapped onto the hidden <img> in decoder mode once the
  // Worker holds every byte, so "Save image as", "Copy image" and drag-out yield the real animation.
  animOriginalSrc: '',
  _animToken: 0,
  _animKey: '',
  _animPreloading: new Set(),
};

export const mediaPlaybackMethods = {
  // The animation client, reachable from the page so a test can drive the built Worker directly.
  _openAnimation: openAnimation,

  // ---- what the template reads ----

  animActive() {
    return this.animMode !== '';
  },

  // Whether the <img> is withheld while the verdict or the first frame is pending. Under reduced
  // motion it is, so a file that may animate is never shown moving before its still exists. Under
  // normal motion the <img> renders from the first moment (animImgEarly): a still file is on screen
  // without waiting for the 64 KB verdict, and an animated one keeps playing natively until the
  // decoder's first frame replaces it, so the stage never collapses and re-opens. The cost is a
  // second download of an animated file (the element's, then the Worker's).
  animHoldsImg() {
    return (this.animPhase === 'sniffing' || this.animPhase === 'starting') && !this.animImgEarly;
  },

  // 'video' | 'audio' | 'animation' | null: which control group the bottom bar shows.
  mediaControlsKind() {
    if (this.cropOpen || this.isUnplayable?.()) return null;
    const kind = this.currentMediaKind();
    if (kind === 'video' || kind === 'audio') return kind;
    return this.animMode ? 'animation' : null;
  },

  animCounterText() {
    return frameCounterText(this.animFrameIndex, this.animFrameCount, this.animCountFinal);
  },

  // Shared by the <img> and the <canvas>: one source for the zoom and pan transform.
  mediaTransformStyle() {
    return {
      transform: `scale(${this.zoomLevel}) translate(${this.panX}px, ${this.panY}px)`,
      transformOrigin: 'center center',
      willChange: this.isGesturing() ? 'transform' : 'auto',
    };
  },

  // The transition list of the stage image. An animation's excludes opacity so the img/canvas
  // hand-over is instant.
  mediaTransitionClass() {
    if (this.animationsDisabled) return '';
    return this.animMode ? 'transition-[max-width,width,height,transform] duration-300 motion-reduce:transition-none' : 'transition-all duration-300 motion-reduce:transition-none';
  },

  // The composited frame on screen in decoder mode, for Save frame.
  _animCurrentFrame() {
    const bitmap = rt?.bitmaps.get(rt.shown);
    return bitmap ? { bitmap, index: rt.shown, width: bitmap.width, height: bitmap.height } : null;
  },

  // The still the cropper opens on, so it never animates or re-downloads the file.
  cropSourceUrl() {
    const item = this.getCurrentItem();
    return this.animImgSrc || item?.viewUrl;
  },

  // Whether an upcoming animation candidate may be preloaded with new Image(): only when its verdict
  // is already 'static'. Otherwise the verdict is resolved in the background (the same 64 KB Range
  // read the display uses), so a gallery of still WebP/GIF/AVIF files still preloads, and an
  // animated one is never downloaded off-screen.
  _animPreloadable(item) {
    const kind = animKindOf(item.contentType);
    if (kind === 'apng') return false;
    const key = displayedUrl(item);
    const known = verdicts.get(key);
    if (known) return known.verdict === 'static';
    if (this._animPreloading.has(key)) return false;
    this._animPreloading.add(key);
    const session = this._session;
    sniffUrl(key, kind).then((result) => {
      this._animPreloading.delete(key);
      if (!result.verdict) return;
      verdicts.set(key, { verdict: result.verdict, oriented: !!result.oriented });
      if (result.verdict === 'static' && session === this._session && this.isOpen) this._preloadImage(item);
    });
    return false;
  },

  // ---- lifecycle ----

  // Called wherever what is displayed may have changed (open, navigation, version switch, a
  // refreshed item). Tears the previous runtime down and, for an animation candidate, starts a new one.
  _animBegin() {
    this._animTeardown();
    const item = this.getCurrentItem();
    const kind = animKindOf(item?.contentType);
    if (!this.isOpen || !kind || mediaKind(item) !== 'image') return;
    if (['error', 'unplayable', 'converted', 'novideo'].includes(this._mediaStateFor(item))) return;
    const key = displayedUrl(item);
    if (!key) return;
    const token = this._animToken;
    this._animKey = key;

    const known = kind === 'apng' ? { verdict: 'animated', oriented: false } : verdicts.get(key);
    if (known?.verdict === 'static') return;
    if (known) {
      this._animStart(item, kind, token, known);
      return;
    }
    this.animPhase = 'sniffing';
    this.animImgEarly = !reducedMotionQuery()?.matches;
    const abort = new AbortController();
    rt = { token, abort };
    sniffUrl(key, kind, abort.signal).then((result) => {
      if (token !== this._animToken) return;
      if (rt?.abort === abort) rt.abort = null;
      if (!result.verdict) {
        // Unreachable, or a GIF the window could not decide: the plain <img> takes over, except
        // under reduced motion, where an unreadable file that may animate shows its still instead.
        if (result.undecided) {
          this.animPhase = '';
          this._animUndecided(token, key);
        } else if (reducedMotionQuery()?.matches) {
          this._animPauseOnly(token, true);
        } else {
          this.animPhase = '';
        }
        return;
      }
      verdicts.set(key, { verdict: result.verdict, oriented: !!result.oriented });
      if (result.verdict === 'static') {
        this.animPhase = '';
        return;
      }
      this._animStart(item, kind, token, result);
    });
  },

  // A GIF whose first frame outgrew the sniff window with no looping extension: it may be a large
  // still or a non-looping animation. Normal motion lets the <img> paint progressively and
  // confirms once it has loaded (_animAfterImageLoad); reduced motion must not show motion first,
  // so the confirming read runs now, with the <img> not yet rendered.
  _animUndecided(token, key) {
    if (!rt || rt.token !== token) rt = { token, abort: null };
    rt.undecided = { key };
    if (reducedMotionQuery()?.matches) {
      this.animImgEarly = false;
      this.animPhase = 'sniffing';
      this._animConfirmUndecided(token);
    } else if (this._mediaStateFor(this.getCurrentItem()) === 'ready') {
      // The <img> rendered during the sniff and has already loaded: its load event came too early
      // to start the confirming read.
      this._animConfirmUndecided(token);
    }
  },

  // Called when the plain <img> of the current item is ready (see _markMediaReady).
  _animAfterImageLoad() {
    if (rt?.undecided && !rt.undecided.started) this._animConfirmUndecided(rt.token);
  },

  _animConfirmUndecided(token) {
    const pending = rt?.undecided;
    if (!pending || pending.started || token !== this._animToken) return;
    pending.started = true;
    const abort = new AbortController();
    rt.abort = abort;
    confirmGifVerdict(pending.key, abort.signal).then((verdict) => {
      if (token !== this._animToken || !rt) return;
      rt.abort = null;
      rt.undecided = null;
      if (!verdict || verdict === 'static') {
        if (verdict) verdicts.set(pending.key, { verdict: 'static', oriented: false });
        if (!verdict && reducedMotionQuery()?.matches) {
          // The read failed and the file may animate: never let the plain <img> play it.
          this._animPauseOnly(token, true);
          return;
        }
        this.animPhase = '';
        return;
      }
      verdicts.set(pending.key, { verdict, oriented: false });
      // Animated (or unknown, which may be): the native image keeps playing with Play/Pause.
      this._animPauseOnly(token, !!reducedMotionQuery()?.matches);
    });
  },

  _animTeardown() {
    // Whatever was on screen takes its speed menu and any queued video steps with it.
    this._videoStepReset?.();
    this.speedMenuOpen = false;
    this._animToken++;
    const old = rt;
    rt = null;
    if (old) {
      old.abort?.abort();
      old.ctrl?.close();
      clearTimeout(old.playTimer);
      clearTimeout(old.announceTimer);
      for (const bitmap of old.bitmaps?.values() ?? []) bitmap.close();
      old.bitmaps?.clear();
      if (old.mq) old.mq.removeEventListener('change', old.onMotionChange);
      if (old.stillImage) {
        old.stillImage.onload = old.stillImage.onerror = null;
        // A detached Image keeps downloading; dropping its source stops it.
        old.stillImage.removeAttribute('src');
      }
      if (old.firstBlobUrl) URL.revokeObjectURL(old.firstBlobUrl);
      if (old.stillUrl) URL.revokeObjectURL(old.stillUrl);
      if (old.originalUrl) URL.revokeObjectURL(old.originalUrl);
    }
    this.animOriginalSrc = '';
    this.animPhase = '';
    this.animImgEarly = false;
    this.animMode = '';
    this.animPlaying = false;
    // The toolbar button follows the item on screen; a video or audio element reports its own
    // state through syncPlaying once it exists, and nothing is playing before that.
    this.mediaPlaying = false;
    this.animFrameIndex = 0;
    this.animFrameCount = 0;
    this.animCountFinal = false;
    this.animFrameReady = false;
    this.animImgSrc = '';
    this._animKey = '';
  },

  // A message about the animation on screen; dropped once another item is displayed.
  _animAnnounce(token, message) {
    if (token === this._animToken) this.announce(message);
  },

  _animStart(item, kind, token, sniffed) {
    const reduced = !!reducedMotionQuery()?.matches;
    if (reduced) this.animImgEarly = false;
    const imageDecoderOk = typeof ImageDecoder === 'function' && typeof isSecureContext !== 'undefined' && isSecureContext;
    const decoder = animDecoderEnabled() && !sniffed.oriented && (kind !== 'avif' || imageDecoderOk);
    if (!decoder) {
      this._animPauseOnly(token, reduced);
      return;
    }
    const base = { token, reduced, bitmaps: new Map(), delays: [], count: 0, final: false, loop: 1, playsDone: 0, shown: -1, want: 0, width: 0, height: 0, cap: 2, kind };
    rt = base;
    this.animPhase = 'starting';
    base.mq = reducedMotionQuery();
    base.onMotionChange = (e) => { if (e.matches) this._animPauseForMotion(token); };
    base.mq?.addEventListener('change', base.onMotionChange);
    const url = displayedUrl(item);
    base.ctrl = openAnimation({
      kind,
      url: sniffed.bytes ? undefined : url,
      bytes: sniffed.bytes ? sniffed.bytes.buffer.slice(sniffed.bytes.byteOffset, sniffed.bytes.byteOffset + sniffed.bytes.byteLength) : undefined,
      useImageDecoder: imageDecoderOk,
      onMeta: (m) => {
        if (token !== this._animToken) return;
        base.width = m.width;
        base.height = m.height;
        base.loop = m.loop;
        base.cap = frameCacheCapacity(m.width, m.height);
        if (m.oriented) this._animFallback(token, 'oriented');
      },
      onCount: (c) => this._animOnCount(token, c),
      onFrame: (f) => this._animOnFrame(token, f),
      onOriginal: (buffer) => this._animOnOriginal(token, item, buffer),
      onError: (reason) => this._animFallback(token, reason),
    });
    base.ctrl.request(0);
  },

  // The Worker holds the whole file. The swap is internal: the state stays 'ready', the size is the
  // same as the frame-1 blob's, and the extra load event only re-confirms it.
  _animOnOriginal(token, item, buffer) {
    if (token !== this._animToken || !rt) return;
    rt.originalBlob = new Blob([buffer], { type: (item.contentType || '').split(';')[0] || 'application/octet-stream' });
    this._animApplyOriginal();
  },

  _animApplyOriginal() {
    if (!rt?.originalBlob || this.animMode !== 'decoder' || rt.originalUrl) return;
    rt.originalUrl = URL.createObjectURL(rt.originalBlob);
    this.animOriginalSrc = rt.originalUrl;
  },

  _animOnCount(token, { count, delays, final }) {
    if (token !== this._animToken || !rt) return;
    rt.count = count;
    rt.delays = delays;
    rt.final = final;
    this.animFrameCount = count;
    this.animCountFinal = final;
    if (final && count === 1 && rt.kind !== 'avif') {
      // NETSCAPE2.0 on a one-frame file: it is a still after all.
      verdicts.set(this._animKey, { verdict: 'static', oriented: false });
      this._animBeStatic(token);
      return;
    }
    if (final && !rt.announcedReady && this.animMode === 'decoder') this._animAnnounceReady();
    if (rt.waiting && count > rt.shown + 1) {
      rt.waiting = false;
      this._animAdvance(token);
    }
  },

  _animAnnounceReady() {
    rt.announcedReady = true;
    this._animAnnounce(rt.token, rt.reduced ? `Animation paused on frame 1 of ${rt.count}` : `Animation ready, ${rt.count} frames`);
  },

  // The file turned out to hold one frame: drop to the plain image, no controls.
  _animBeStatic(token) {
    if (token !== this._animToken) return;
    const before = this.currentDisplayedUrl();
    this._animTeardown();
    // An <img> already on screen with the file's own URL has loaded and will not load again: the
    // spinner would never clear. Re-arm it only when the element will (re)load, that is when it was
    // held out of sight (reduced motion) or showed a frame-1 blob and now returns to the URL.
    const el = document.querySelector('[data-lightbox-media] img');
    if (el && el.complete && before === this.currentDisplayedUrl()) {
      this.checkIfMediaLoaded(el);
      return;
    }
    this.loading = true;
  },

  _animOnFrame(token, { index, bitmap, delay }) {
    if (token !== this._animToken || !rt) {
      bitmap.close();
      return;
    }
    if (delay) rt.delays[index] = delay;
    rt.bitmaps.get(index)?.close();
    rt.bitmaps.delete(index);
    rt.bitmaps.set(index, bitmap);
    this._animEvict();
    if (index === rt.want) this._animShow(index);
  },

  // Keeps the cache within its bound, never dropping the frame on screen or the one wanted.
  _animEvict() {
    for (const key of rt.bitmaps.keys()) {
      if (rt.bitmaps.size <= rt.cap) break;
      if (key === rt.shown || key === rt.want) continue;
      rt.bitmaps.get(key).close();
      rt.bitmaps.delete(key);
    }
  },

  _animShow(index) {
    const first = rt.shown < 0;
    rt.shown = index;
    const bitmap = rt.bitmaps.get(index);
    // Most recently used goes last.
    rt.bitmaps.delete(index);
    rt.bitmaps.set(index, bitmap);
    this._animPaint();
    this.animFrameIndex = index;
    this.animFrameReady = true;
    if (first) {
      this._animFirstFrame(rt.token);
      return;
    }
    if (rt.playing) this._animSchedule();
    this._animPrefetch();
  },

  _animPaint() {
    if (!rt?.canvas || rt.canvasToken !== rt.token) return;
    const bitmap = rt.bitmaps.get(rt.shown);
    if (!bitmap) return;
    const { canvas } = rt;
    if (canvas.width !== bitmap.width || canvas.height !== bitmap.height) {
      canvas.width = bitmap.width;
      canvas.height = bitmap.height;
    }
    const ctx = canvas.getContext('2d');
    ctx.clearRect(0, 0, canvas.width, canvas.height);
    ctx.drawImage(bitmap, 0, 0);
    canvas.dataset.animFrame = String(rt.shown + 1);
  },

  // The canvas registers itself from its x-init. `$el` there is the canvas; this only stores it.
  _animAttachCanvas(canvas, token) {
    if (!rt || token !== this._animToken) return;
    rt.canvas = canvas;
    rt.canvasToken = token;
    this._animPaint();
    // Frame 1 is on the canvas: the spinner's job is done.
    this.loading = false;
    this._markMediaReady(this.getCurrentItem());
  },

  _animFirstFrame(token) {
    const bitmap = rt.bitmaps.get(rt.shown);
    const canvas = document.createElement('canvas');
    canvas.width = bitmap.width;
    canvas.height = bitmap.height;
    canvas.getContext('2d').drawImage(bitmap, 0, 0);
    canvas.toBlob((blob) => {
      if (token !== this._animToken || !rt) return;
      if (!blob) {
        this._animFallback(token, 'first-frame-blob');
        return;
      }
      rt.firstBlobUrl = URL.createObjectURL(blob);
      this.animImgSrc = rt.firstBlobUrl;
      this.animMode = 'decoder';
      this.animPhase = 'ready';
      this._animApplyOriginal();
      // The tag-and-store order matters: the canvas x-if mounts after this and paints frame 1.
      if (rt.final && !rt.announcedReady) this._animAnnounceReady();
      if (!rt.reduced) this._animPlay(false);
    }, 'image/png');
  },

  // ---- playback (decoder mode) ----

  _animPlay(announce = true) {
    if (!rt || this.animMode !== 'decoder') return;
    if (rt.finished) {
      rt.playsDone = 0;
      rt.finished = false;
      this._animGoto(0);
    }
    rt.playing = true;
    this.animPlaying = true;
    this.mediaPlaying = true;
    this._animSchedule();
    if (announce) {
      clearTimeout(rt.announceTimer);
      this.announce('Playing');
    }
  },

  _animPause(announce = true) {
    if (!rt) return;
    rt.playing = false;
    clearTimeout(rt.playTimer);
    this.animPlaying = false;
    this.mediaPlaying = false;
    if (announce) {
      clearTimeout(rt.announceTimer);
      this.announce(`Paused on frame ${rt.shown + 1}${rt.final ? ` of ${rt.count}` : ''}`);
    }
  },

  _animSchedule() {
    clearTimeout(rt.playTimer);
    if (!rt.playing) return;
    const token = rt.token;
    const delay = rt.delays[rt.shown] || DEFAULT_DELAY_MS;
    rt.playTimer = setTimeout(() => this._animAdvance(token), delay);
  },

  _animAdvance(token) {
    if (token !== this._animToken || !rt || !rt.playing) return;
    let next = rt.shown + 1;
    if (next >= rt.count) {
      if (!rt.final) {
        // The rest is still streaming; continue when the count grows.
        rt.waiting = true;
        return;
      }
      rt.playsDone++;
      if (rt.playsDone >= rt.loop) {
        rt.finished = true;
        this._animPause(false);
        return;
      }
      next = 0;
    }
    this._animGoto(next);
  },

  _animGoto(index) {
    rt.want = index;
    if (rt.bitmaps.has(index)) this._animShow(index);
    else rt.ctrl.request(index);
  },

  _animPrefetch() {
    const next = rt.shown + 1;
    if (rt.playing && next < rt.count && !rt.bitmaps.has(next)) rt.ctrl.prefetch(next);
  },

  toggleAnimation() {
    if (!this.animMode) return false;
    if (this.animMode === 'pause-only') {
      this._animTogglePauseOnly();
      return true;
    }
    if (this.animPlaying) this._animPause();
    else this._animPlay();
    return true;
  },

  animStep(direction) {
    if (this.animMode !== 'decoder' || !rt || rt.shown < 0) return false;
    if (this.animPlaying) this._animPause(false);
    const current = rt.want >= 0 ? rt.want : rt.shown;
    const { index, edge } = stepTarget(current, direction, rt);
    const token = rt.token;
    rt.finished = false;
    if (index !== current) this._animGoto(index);
    clearTimeout(rt.announceTimer);
    rt.announceTimer = setTimeout(() => {
      this._animAnnounce(token, edge === 'first' ? 'First frame' : edge === 'last' ? 'Last frame' : frameSpeech(index, rt?.count ?? 0, rt?.final ?? false));
    }, FRAME_ANNOUNCE_MS);
    return true;
  },

  // The native <img> animation: Pause swaps in a still of frame 1, Play swaps the file back.
  _animTogglePauseOnly() {
    if (this.animPlaying) {
      this._animMakeStill(rt?.token ?? this._animToken, true);
    } else {
      this.animImgSrc = '';
      this.animPlaying = true;
      this.mediaPlaying = true;
      this.announce('Playing');
    }
  },

  // Frame 1 as a blob, from the visible <img> when it has loaded, else from a detached copy.
  _animMakeStill(token, announce) {
    const draw = (source) => {
      const canvas = document.createElement('canvas');
      canvas.width = source.naturalWidth;
      canvas.height = source.naturalHeight;
      if (!canvas.width || !canvas.height) return null;
      canvas.getContext('2d').drawImage(source, 0, 0);
      return canvas;
    };
    const finish = (canvas) => {
      canvas.toBlob((blob) => {
        if (token !== this._animToken || !blob) return;
        const url = URL.createObjectURL(blob);
        if (rt?.stillUrl) URL.revokeObjectURL(rt.stillUrl);
        if (rt) rt.stillUrl = url;
        this.animImgSrc = url;
        this.animPhase = 'ready';
        this.animPlaying = false;
        this.mediaPlaying = false;
        if (announce) this.announce('Paused on first frame');
      }, 'image/png');
    };
    const el = document.querySelector('[data-lightbox-media] img[data-anim-mode]');
    let canvas = null;
    if (el && el.complete && this._isElementShowingCurrentMedia(el)) {
      try { canvas = draw(el); } catch { canvas = null; }
    }
    if (canvas) {
      finish(canvas);
      return;
    }
    const image = new Image();
    if (rt) rt.stillImage = image;
    image.onload = () => {
      if (token !== this._animToken) return;
      try {
        const c = draw(image);
        if (c) finish(c);
      } catch { /* the plain image stays */ }
    };
    image.onerror = () => {
      // No still to show: let the plain <img> report the failure the usual way.
      if (token !== this._animToken) return;
      this.animPhase = 'ready';
    };
    image.src = displayedUrl(this.getCurrentItem());
  },

  _animPauseOnly(token, reduced) {
    if (token !== this._animToken) return;
    rt = rt && rt.token === token ? rt : { token };
    this.animMode = 'pause-only';
    this.animImgSrc = '';
    if (reduced) this.animImgEarly = false;
    const mq = reducedMotionQuery();
    rt.mq = mq;
    rt.onMotionChange = (e) => { if (e.matches) this._animPauseForMotion(token); };
    mq?.addEventListener('change', rt.onMotionChange);
    if (reduced) {
      // Held out of sight until the still exists, so no motion is ever shown.
      this.animPhase = 'starting';
      this.animPlaying = false;
      this.mediaPlaying = false;
      this._animMakeStill(token, false);
      this.announce('Showing a still image');
    } else {
      this.animPhase = 'ready';
      this.animPlaying = true;
      this.mediaPlaying = true;
    }
  },

  _animPauseForMotion(token) {
    if (token !== this._animToken) return;
    if (!this.animMode && rt?.token === token) {
      // The decoder is still opening: remember the preference so its first frame opens paused, and
      // take the early <img> off screen so the file is not left playing natively meanwhile.
      rt.reduced = true;
      this.animImgEarly = false;
      return;
    }
    if (!this.animMode || !this.animPlaying) return;
    if (this.animMode === 'decoder') this._animPause();
    else this._animMakeStill(token, true);
  },

  // A decoder failure of any kind: the plain image with Play/Pause only.
  _animFallback(token) {
    if (token !== this._animToken) return;
    const reduced = !!reducedMotionQuery()?.matches;
    const wasDecoder = this.animMode === 'decoder';
    const old = rt;
    rt = null;
    if (old) {
      old.ctrl?.close();
      clearTimeout(old.playTimer);
      clearTimeout(old.announceTimer);
      for (const bitmap of old.bitmaps?.values() ?? []) bitmap.close();
      if (old.mq) old.mq.removeEventListener('change', old.onMotionChange);
      if (old.firstBlobUrl) URL.revokeObjectURL(old.firstBlobUrl);
      if (old.originalUrl) URL.revokeObjectURL(old.originalUrl);
    }
    this.animOriginalSrc = '';
    this.animMode = '';
    this.animFrameReady = false;
    this.animFrameCount = 0;
    this.animCountFinal = false;
    this.animImgSrc = '';
    rt = { token };
    if (wasDecoder) this.loading = true;
    this._animPauseOnly(token, reduced);
  },

  // ---- keys and the crop/rotate interplay ----

  animControlsActive() {
    return this.animMode !== '';
  },

  // True while the item on screen is, or may be, an animation: Rotate and Crop would drop its frames.
  animationWouldBeLost() {
    if (this.animMode !== '' || this.animPhase !== '') return true;
    const item = this.getCurrentItem();
    const known = verdicts.get(displayedUrl(item));
    return !!known && known.verdict !== 'static';
  },

  // Rotate and Crop keep only the first frame. For an animation (or a candidate that may be one)
  // the viewer pauses and asks first. Resolves true to go on.
  async confirmLoseAnimation(action, fallbackFocus = null) {
    if (!this.animationWouldBeLost()) return true;
    if (this.animPlaying) this.toggleAnimation();
    // WebKit does not focus a button on a pointer click, so the active element is <body> there:
    // name the control that asked so Cancel returns to it.
    const trigger = (typeof fallbackFocus === 'function' ? fallbackFocus() : fallbackFocus) || document.activeElement;
    const ok = await askToConfirm(`${action} keeps only the first frame (not the frame on screen). The animation will be lost. Continue?`, {
      title: `${action} an animation`,
      confirmLabel: 'Continue',
      destructive: true,
      opener: trigger,
      fallbackFocus,
    });
    return ok;
  },
};
