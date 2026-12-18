/**
 * The animation Worker: one per displayed animation (docs/plans/2026-12-17-lightbox-media-compat.md,
 * section B, "Worker protocol"). It fetches the file itself, demuxes it, composites frames and
 * hands the UI thread transferable ImageBitmaps.
 *
 * UI -> Worker
 *   {type:'open', kind:'gif'|'apng'|'webp'|'avif', url | bytes, maxBytes?, useImageDecoder?, copyIccp?}
 *   {type:'frame', index, seq}
 *   {type:'close'}
 * Worker -> UI
 *   {type:'verdict', animated}                       GIF only: the first decision of the block walk
 *   {type:'meta', width, height, loop, oriented}
 *   {type:'count', count, delays, final}             again whenever streaming adds frames
 *   {type:'frame', index, seq, bitmap, delay?}       bitmap is null when the request was skipped as stale
 *   {type:'loaded'}                                  APNG/WebP/AVIF: the whole body has arrived (starts the first-frame clock)
 *   {type:'original', bytes}                         the whole file, once held: the UI hands it to the hidden <img>
 *                                                    so "Save image as" / "Copy image" / drag-out yield the original animation
 *   {type:'error', reason}
 *
 * Messages run strictly in order through one promise queue, so a frame request never races a
 * stream chunk. A request for a GIF frame whose bytes have not arrived is parked and answered when
 * they do. Only the pure demuxers (gifDecoder.js, repack.js) and guards.js are imported.
 */
import { createGifCompositor, createGifParser } from './gifDecoder.js';
import { splitApng, splitWebp } from './repack.js';
import { AnimParseError, MAX_BYTES, MAX_FRAMES, MAX_PIXELS, normalizeDelay, snapshotSlots, snapshotSpacing } from './guards.js';

const post = (message, transfer) => self.postMessage(message, transfer || []);

let ctrl = null;
/** @type {any} */
let session = null;
let latestSeq = 0;
let queue = Promise.resolve();
/** Hands the UI a copy of the complete file (the parsers keep views into their own buffers). */
function postOriginal(bytes) {
  const copy = bytes.slice().buffer;
  post({ type: 'original', bytes: copy }, [copy]);
}

const enqueue = (fn) => { queue = queue.then(fn).catch(fail); return queue; };

self.onmessage = (e) => {
  const m = e.data;
  if (m.type === 'frame') latestSeq = Math.max(latestSeq, m.seq);
  enqueue(() => handle(m));
};

function fail(err) {
  if (session) session.dead = true;
  const reason = err instanceof AnimParseError ? err.reason : `worker: ${err && err.message ? err.message : err}`;
  try { ctrl && ctrl.abort(); } catch { /* already aborted */ }
  try { session && session.decoder && session.decoder.close(); } catch { /* already closed */ }
  post({ type: 'error', reason });
}

async function handle(m) {
  if (m.type === 'open') return open(m);
  if (m.type === 'frame') return frameRequest(m);
  if (m.type === 'close') {
    if (session) session.dead = true;
    ctrl && ctrl.abort();
    session && session.decoder && session.decoder.close();
    self.close();
  }
}

async function open(m) {
  if (session) return;
  session = { kind: m.kind, dead: false, maxBytes: m.maxBytes ?? MAX_BYTES, parked: [] };
  ctrl = new AbortController();
  if (m.kind === 'gif') return openGif(m);
  if (m.kind === 'avif') return openAvif(m);
  if (m.kind === 'apng' || m.kind === 'webp') return openContainer(m);
  throw new AnimParseError('bad-kind');
}

async function response(m) {
  const r = await fetch(m.url, { signal: ctrl.signal, credentials: 'same-origin' });
  if (!r.ok) throw new AnimParseError(`http-${r.status}`);
  const declared = Number(r.headers.get('content-length'));
  if (declared > session.maxBytes) throw new AnimParseError('too-large');
  return r;
}

/**
 * Feeds the body to onChunk and resolves once every chunk was processed. `direct` runs the chunks
 * right here (for callers that are themselves a queue task and so must not wait on the queue);
 * otherwise each chunk is a queue task, ordered with frame requests.
 */
async function readBody(m, onChunk, direct = false) {
  if (m.bytes) {
    const bytes = new Uint8Array(m.bytes);
    if (bytes.length > session.maxBytes) throw new AnimParseError('too-large');
    return onChunk(bytes);
  }
  const reader = (await response(m)).body.getReader();
  let total = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) return;
    total += value.length;
    if (total > session.maxBytes) throw new AnimParseError('too-large');
    if (session.dead) return;
    if (direct) await onChunk(value);
    else await enqueue(() => !session.dead && onChunk(value));
  }
}

// GIF -------------------------------------------------------------------------------------------

async function openGif(m) {
  const parser = createGifParser({ maxBytes: session.maxBytes });
  session.parser = parser;
  session.sent = { verdict: false, meta: false, count: -1, final: false };
  const announce = async () => {
    if (parser.status === 'error') throw new AnimParseError(parser.error);
    const sent = session.sent;
    if (parser.verdict && !sent.verdict) { sent.verdict = true; post({ type: 'verdict', animated: parser.verdict === 'animated' }); }
    if (!sent.meta && parser.width > 0 && parser.height > 0) { sent.meta = true; post({ type: 'meta', width: parser.width, height: parser.height, loop: parser.loop, oriented: false }); }
    const final = parser.status === 'done';
    if (sent.meta && (parser.frames.length !== sent.count || final !== sent.final)) {
      sent.count = parser.frames.length;
      sent.final = final;
      post({ type: 'count', count: parser.frames.length, delays: parser.frames.map((f) => f.delay), final });
    }
    const parked = session.parked.splice(0);
    for (const req of parked) await frameRequest(req);
  };
  session.announce = announce;
  const chunks = [];
  const reading = readBody(m, async (chunk) => { chunks.push(chunk); parser.push(chunk); await announce(); });
  // The first chunk is queued behind this task, so the stream is awaited outside the queue.
  reading.then(() => enqueue(async () => {
    if (session.dead) return;
    parser.end();
    await announce();
    if (parser.status === 'done') {
      const whole = new Uint8Array(chunks.reduce((n, c) => n + c.length, 0));
      let o = 0;
      for (const c of chunks) { whole.set(c, o); o += c.length; }
      chunks.length = 0;
      post({ type: 'original', bytes: whole.buffer }, [whole.buffer]);
    }
  })).catch((e) => enqueue(() => fail(e)));
}

async function gifFrame(m) {
  const parser = session.parser;
  if (m.index >= parser.frames.length) {
    if (parser.status === 'done') throw new AnimParseError('frame-out-of-range');
    session.parked.push(m);
    return;
  }
  session.composite ??= createGifCompositor(parser);
  const rgba = session.composite(m.index);
  const bitmap = await createImageBitmap(new ImageData(rgba, parser.width, parser.height));
  post({ type: 'frame', index: m.index, seq: m.seq, bitmap }, [bitmap]);
}

// APNG and animated WebP --------------------------------------------------------------------------

async function openContainer(m) {
  const bytes = m.bytes ? new Uint8Array(m.bytes) : await readAll(m);
  post({ type: 'loaded' });
  const split = m.kind === 'apng' ? splitApng : splitWebp;
  const anim = split(bytes, { maxBytes: session.maxBytes, copyIccp: m.copyIccp !== false });
  const canvas = new OffscreenCanvas(anim.width, anim.height);
  const ctx = canvas.getContext('2d', { willReadFrequently: true });
  session.canvas = { anim, canvas, ctx, cursor: -1, saved: null, snapshots: new Map() };
  post({ type: 'meta', width: anim.width, height: anim.height, loop: anim.loop, oriented: anim.oriented });
  post({ type: 'count', count: anim.frames.length, delays: anim.frames.map((f) => f.delay), final: true });
  postOriginal(bytes);
}

function disposeFrame(st, f) {
  if (f.dispose === 'background') st.ctx.clearRect(f.x, f.y, f.w, f.h);
  else if (f.dispose === 'previous' && st.saved) st.ctx.putImageData(st.saved, 0, 0);
}

function rewind(st, i) {
  let best = -1;
  for (const k of st.snapshots.keys()) if (k <= i && k > best) best = k;
  const { width, height } = st.anim;
  st.ctx.clearRect(0, 0, width, height);
  if (best < 0) {
    st.cursor = -1;
    st.saved = null;
  } else {
    const s = st.snapshots.get(best);
    st.ctx.putImageData(s.image, 0, 0);
    st.saved = s.saved;
    st.cursor = best;
  }
}

async function containerFrame(m) {
  const st = session.canvas;
  const { anim, ctx } = st;
  if (m.index >= anim.frames.length) throw new AnimParseError('frame-out-of-range');
  if (m.index < st.cursor) rewind(st, m.index);
  while (st.cursor < m.index) {
    if (st.cursor >= 0) disposeFrame(st, anim.frames[st.cursor]);
    st.cursor++;
    const f = anim.frames[st.cursor];
    st.saved = f.dispose === 'previous' ? ctx.getImageData(0, 0, anim.width, anim.height) : null;
    const bm = await createImageBitmap(new Blob([f.bytes], { type: f.type }));
    if (f.blend === 'source') ctx.clearRect(f.x, f.y, f.w, f.h);
    ctx.drawImage(bm, f.x, f.y);
    bm.close();
    const k = st.cursor;
    if (k > 0 && k % snapshotSpacing(anim.width, anim.height, anim.frames.length) === 0 && !st.snapshots.has(k)) {
      st.snapshots.set(k, { image: ctx.getImageData(0, 0, anim.width, anim.height), saved: st.saved });
      if (st.snapshots.size > snapshotSlots(anim.width, anim.height)) st.snapshots.delete(st.snapshots.keys().next().value);
    }
  }
  const bitmap = await createImageBitmap(st.canvas);
  post({ type: 'frame', index: m.index, seq: m.seq, bitmap }, [bitmap]);
}

// AVIF --------------------------------------------------------------------------------------------

/** The whole body as one Uint8Array (guarded by maxBytes). Callers are queue tasks, so chunks run directly. */
async function readAll(m) {
  const chunks = [];
  let total = 0;
  await readBody(m, (c) => { chunks.push(c); total += c.length; }, true);
  const bytes = new Uint8Array(total);
  let o = 0;
  for (const c of chunks) { bytes.set(c, o); o += c.length; }
  return bytes;
}

// The file is read whole rather than streamed into ImageDecoder: Firefox hands back a broken frame when
// a frame index is decoded a second time on the same decoder (stepping back, rewinds), and the recovery
// is a fresh decoder, which needs the bytes again.
function newAvifDecoder() {
  if (session.decoder) { try { session.decoder.close(); } catch { /* already closed */ } }
  session.decoder = new ImageDecoder({ data: session.avifBytes, type: 'image/avif' });
  return session.decoder;
}

async function decodeAvif(index) {
  for (let attempt = 0; attempt < 2; attempt++) {
    const decoder = attempt === 0 ? session.decoder : newAvifDecoder();
    const { image } = await decoder.decode({ frameIndex: index });
    if (image.displayWidth > 0) return image;
    image.close();
  }
  throw new AnimParseError('avif-frame-broken');
}

async function openAvif(m) {
  if (!m.useImageDecoder || typeof ImageDecoder !== 'function') throw new AnimParseError('no-imagedecoder');
  session.avifBytes = m.bytes ? new Uint8Array(m.bytes) : await readAll(m);
  if (session.avifBytes.length > session.maxBytes) throw new AnimParseError('too-large');
  post({ type: 'loaded' });
  const decoder = newAvifDecoder();
  await decoder.tracks.ready;
  await decoder.completed;
  const track = decoder.tracks.selectedTrack;
  if (track.frameCount > MAX_FRAMES) throw new AnimParseError('too-many-frames');
  const first = await decodeAvif(0);
  const width = first.displayWidth;
  const height = first.displayHeight;
  first.close();
  if (width * height > MAX_PIXELS) throw new AnimParseError('too-large');
  session.avifCanvas = new OffscreenCanvas(width, height);
  session.avifCtx = session.avifCanvas.getContext('2d');
  const rc = track.repetitionCount;
  post({ type: 'meta', width, height, loop: rc === Infinity ? Infinity : rc + 1, oriented: false });
  // Delays are only known as frames are decoded (they come with each frame message).
  post({ type: 'count', count: track.frameCount, delays: new Array(track.frameCount).fill(null), final: true });
  postOriginal(session.avifBytes);
}

async function avifFrame(m) {
  const image = await decodeAvif(m.index);
  const delay = image.duration ? normalizeDelay(image.duration / 1000) : null;
  // Firefox's createImageBitmap rejects a decoded VideoFrame in a Worker; drawing it works everywhere.
  session.avifCtx.clearRect(0, 0, session.avifCanvas.width, session.avifCanvas.height);
  session.avifCtx.drawImage(image, 0, 0);
  image.close();
  const bitmap = await createImageBitmap(session.avifCanvas);
  post({ type: 'frame', index: m.index, seq: m.seq, bitmap, delay }, [bitmap]);
}

// frame requests ----------------------------------------------------------------------------------

async function frameRequest(m) {
  if (!session || session.dead) return;
  // A newer request exists: the UI would drop this frame, so skip the work and just answer.
  if (m.seq < latestSeq) { post({ type: 'frame', index: m.index, seq: m.seq, bitmap: null }); return; }
  if (session.kind === 'gif') return gifFrame(m);
  if (session.kind === 'avif') return avifFrame(m);
  return containerFrame(m);
}
