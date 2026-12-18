/**
 * Main-thread client of the animation Worker (animWorker.js; protocol in its header and in
 * docs/plans/2026-12-17-lightbox-media-compat.md, section B).
 *
 * - Seq-fenced: request() bumps a sequence number; a frame that arrives with an older one is
 *   closed and dropped, so a burst of key presses never shows a stale frame.
 * - Transfer-based: frames are transferred ImageBitmaps; the caller owns (and must close) every
 *   bitmap handed to onFrame.
 * - At most two requests in flight (the current one plus one decode-ahead). A current request
 *   made while both slots are busy waits in a one-entry queue and a newer one replaces it.
 * - Every failure channel (constructor throw, worker.onerror, onmessageerror, an {type:'error'}
 *   message, the first-frame timeout) ends in the same onError call, once, and feeds the session
 *   circuit breaker.
 * Native objects stay in plain fields here, never in Alpine state (a proxied native object
 * breaks transfer): the caller keeps this controller in a module-level Map, not on the store.
 */
import { DOWNLOAD_TIMEOUT_MS, FIRST_FRAME_TIMEOUT_MS, MAX_BYTES } from './guards.js';

const MAX_IN_FLIGHT = 2;
const BREAKER_LIMIT = 2;

let consecutiveFailures = 0;

/**
 * Only environment failures trip the breaker: the Worker could not start or crashed, or it stalled
 * after the whole file arrived. A content error (too-large, too-many-frames, bad-*, truncated,
 * http-*, not-animated, ...) says something about one file, not about whether the decoder works
 * here, so a run of oversized files must not switch decoder mode off for the session.
 */
export function isEnvironmentFailure(reason) {
  return /^(worker-|worker:|timeout$)/.test(String(reason));
}

/** False once two consecutive items failed in the Worker: the viewer then skips decoder mode for the session. */
export function animDecoderEnabled() {
  return consecutiveFailures < BREAKER_LIMIT;
}

/** @param {boolean} ok */
export function recordAnimResult(ok) {
  consecutiveFailures = ok ? 0 : consecutiveFailures + 1;
}

export function resetAnimBreaker() {
  consecutiveFailures = 0;
}

/** A module Worker, emitted by Vite as its own asset (the literal pattern below is what it looks for). */
function defaultCreateWorker() {
  return new Worker(new URL('./animWorker.js', import.meta.url), { type: 'module' });
}

/**
 * @typedef {object} OpenOptions
 * @property {'gif'|'apng'|'webp'|'avif'} kind
 * @property {string} [url] fetched by the Worker (same origin, cookies sent)
 * @property {ArrayBuffer} [bytes] the file already in hand (transferred; no request is made)
 * @property {number} [maxBytes]
 * @property {boolean} [useImageDecoder] decided on the UI side: ImageDecoder exists and the context is secure
 * @property {boolean} [copyIccp] WebP only: copy the ICCP chunk into every frame (default true)
 * @property {() => Worker} [createWorker] injectable for tests
 * @property {number} [firstFrameTimeoutMs] measured from the first request (GIF) or from the Worker's 'loaded' message (whole-file kinds)
 * @property {number} [downloadTimeoutMs] whole-file kinds: the longest the body may take after the first request
 * @property {(animated: boolean) => void} [onVerdict]
 * @property {(meta: { width: number, height: number, loop: number, oriented: boolean }) => void} [onMeta]
 * @property {(count: { count: number, delays: Array<number|null>, final: boolean }) => void} [onCount]
 * @property {(frame: { index: number, seq: number, bitmap: ImageBitmap, delay: number|null|undefined, ahead: boolean }) => void} [onFrame]
 * @property {(bytes: ArrayBuffer) => void} [onOriginal] the complete file, once the Worker holds it
 * @property {(reason: string) => void} [onError]
 */

/** @param {OpenOptions} o */
export function openAnimation(o) {
  let seq = 0;
  let inFlight = 0;
  let queued = null;
  let closed = false;
  let failed = false;
  let gotFrame = false;
  let timer = null;
  let downloadTimer = null;
  // Whole-file kinds (APNG, WebP, AVIF) deliver nothing until the body is complete, so the
  // first-frame clock must not include the download: it starts on the Worker's 'loaded' message.
  let loaded = o.kind === 'gif' || !!o.bytes;
  /** @type {Set<string>} seq:index of in-flight decode-ahead requests */
  const ahead = new Set();
  /** @type {Worker | null} */
  let worker = null;

  function shutdown() {
    closed = true;
    queued = null;
    if (timer) { clearTimeout(timer); timer = null; }
    if (downloadTimer) { clearTimeout(downloadTimer); downloadTimer = null; }
    if (worker) {
      try { worker.postMessage({ type: 'close' }); } catch { /* already gone */ }
      worker.terminate();
      worker = null;
    }
  }

  function fail(reason) {
    if (closed || failed) return;
    failed = true;
    shutdown();
    if (isEnvironmentFailure(reason)) recordAnimResult(false);
    o.onError?.(reason);
  }

  function startTimers() {
    if (gotFrame || seq === 0) return;
    if (loaded) {
      if (downloadTimer) { clearTimeout(downloadTimer); downloadTimer = null; }
      if (!timer) timer = setTimeout(() => fail('timeout'), o.firstFrameTimeoutMs ?? FIRST_FRAME_TIMEOUT_MS);
    } else if (!downloadTimer) {
      downloadTimer = setTimeout(() => fail('download-timeout'), o.downloadTimeoutMs ?? DOWNLOAD_TIMEOUT_MS);
    }
  }

  function send(index, isAhead) {
    inFlight++;
    if (isAhead) ahead.add(`${seq}:${index}`);
    worker.postMessage({ type: 'frame', index, seq });
  }

  function flush() {
    if (queued && inFlight < MAX_IN_FLIGHT) {
      const q = queued;
      queued = null;
      send(q.index, false);
    }
  }

  function onMessage(e) {
    if (closed) {
      if (e.data && e.data.bitmap) e.data.bitmap.close();
      return;
    }
    const m = e.data;
    switch (m.type) {
      case 'verdict': o.onVerdict?.(m.animated); break;
      case 'meta': o.onMeta?.(m); break;
      case 'count': o.onCount?.(m); break;
      case 'original': o.onOriginal?.(m.bytes); break;
      case 'loaded': loaded = true; startTimers(); break;
      case 'error': fail(m.reason); break;
      case 'frame': {
        inFlight = Math.max(0, inFlight - 1);
        const wasAhead = ahead.delete(`${m.seq}:${m.index}`);
        if (m.bitmap) {
          if (m.seq !== seq) {
            m.bitmap.close();
          } else {
            if (!gotFrame) {
              gotFrame = true;
              if (timer) { clearTimeout(timer); timer = null; }
              recordAnimResult(true);
            }
            o.onFrame?.({ index: m.index, seq: m.seq, bitmap: m.bitmap, delay: m.delay, ahead: wasAhead });
          }
        }
        flush();
        break;
      }
      default: break;
    }
  }

  try {
    worker = (o.createWorker || defaultCreateWorker)();
  } catch (e) {
    // A throwing constructor (an opaque-origin iframe, a restrictive embedder): same fallback.
    queueMicrotask(() => fail(`worker-unavailable: ${e && e.message ? e.message : e}`));
    return { request: () => 0, prefetch() {}, close: shutdown, get seq() { return seq; } };
  }
  worker.onmessage = onMessage;
  worker.onerror = (e) => fail(`worker-error: ${e && e.message ? e.message : 'failed to load'}`);
  worker.onmessageerror = () => fail('worker-messageerror');
  const open = { type: 'open', kind: o.kind, url: o.url, maxBytes: o.maxBytes ?? MAX_BYTES, useImageDecoder: !!o.useImageDecoder, copyIccp: o.copyIccp !== false };
  if (o.bytes) { open.bytes = o.bytes; worker.postMessage(open, [o.bytes]); } else worker.postMessage(open);

  return {
    /**
     * Asks for frame `index` as the current frame; any earlier outstanding request becomes stale.
     * @returns {number} the new seq
     */
    request(index) {
      if (closed) return seq;
      seq++;
      startTimers();
      if (inFlight < MAX_IN_FLIGHT) { queued = null; send(index, false); } else queued = { index };
      return seq;
    },
    /** Decode-ahead for the frame after the current one; dropped when both slots are busy. */
    prefetch(index) {
      if (closed || queued || inFlight >= MAX_IN_FLIGHT || ahead.has(`${seq}:${index}`)) return;
      send(index, true);
    },
    close: shutdown,
    get seq() { return seq; },
  };
}
