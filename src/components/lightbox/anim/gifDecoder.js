/**
 * In-house GIF decoder: a resumable block walker, an LZW decoder and a compositor.
 *
 * Pure module (no DOM, no imports beyond ./guards.js) so the Worker bundles it and vitest runs it
 * in node. Ported from the spike that was pixel-checked against Chromium's and Firefox's
 * ImageDecoder (docs/plans/2026-12-17-lightbox-media-compat.md, "Spike results", sixth spike).
 *
 * The parser never throws for malformed or over-limit input: it sets `status = 'error'` and
 * `error` to a short reason, and frames parsed before the problem stay usable. Any other
 * exception is a bug and propagates.
 */
import { AnimParseError, MAX_BYTES, MAX_FRAMES, MAX_PIXELS, normalizeDelay, snapshotSlots, snapshotSpacing } from './guards.js';

const NETSCAPE = 'NETSCAPE2.0';

/**
 * @typedef {object} GifFrame
 * @property {number} x
 * @property {number} y
 * @property {number} w
 * @property {number} h
 * @property {boolean} interlaced
 * @property {Uint8Array|null} palette RGB triplets (local table, else the global one, else null: drawn black)
 * @property {number} lzwMin
 * @property {number[]} parts [offset, length, ...] of the LZW sub-blocks inside parser.buf
 * @property {number} delay milliseconds, already normalized (<= 10 ms plays as 100 ms)
 * @property {number} disposal
 * @property {number} transIndex -1 when the frame has no transparent colour
 */

/**
 * @param {{ maxBytes?: number, maxPixels?: number, maxFrames?: number }} [limits]
 */
export function createGifParser(limits = {}) {
  const maxBytes = limits.maxBytes ?? MAX_BYTES;
  const maxPixels = limits.maxPixels ?? MAX_PIXELS;
  const maxFrames = limits.maxFrames ?? MAX_FRAMES;

  let buf = new Uint8Array(0);
  let len = 0;
  let pos = 0;
  let headerDone = false;
  let gct = null;
  /** @type {{ delay: number, disposal: number, transIndex: number } | null} */
  let gce = null;

  const parser = {
    /** 'parsing' until the trailer (or end()), then 'done'; 'error' on malformed or over-limit input */
    status: /** @type {'parsing'|'done'|'error'} */ ('parsing'),
    error: /** @type {string|null} */ (null),
    /** true when end() found the file cut off after at least one complete frame */
    truncated: false,
    width: 0,
    height: 0,
    /** total plays: 1 without NETSCAPE2.0, Infinity for loop count 0 */
    loop: 1,
    /** the first decision of the block walk: NETSCAPE2.0 or a second image descriptor -> 'animated' */
    verdict: /** @type {'animated'|'static'|null} */ (null),
    /** @type {GifFrame[]} */
    frames: [],
    /** the bytes received so far (frames keep offsets into it; it may be replaced as it grows) */
    get buf() { return buf; },
    get length() { return len; },
    push,
    end,
  };

  function fail(reason) {
    parser.status = 'error';
    parser.error = reason;
  }

  /** @param {Uint8Array} chunk */
  function push(chunk) {
    if (parser.status !== 'parsing' || chunk.length === 0) return;
    if (len + chunk.length > maxBytes) { fail('too-large'); return; }
    if (len + chunk.length > buf.length) {
      const grown = new Uint8Array(Math.min(maxBytes, Math.max(len + chunk.length, buf.length * 2, 4096)));
      grown.set(buf.subarray(0, len));
      buf = grown;
    }
    buf.set(chunk, len);
    len += chunk.length;
    try {
      walk();
    } catch (e) {
      if (e instanceof AnimParseError) fail(e.reason);
      else throw e;
    }
  }

  /** Signals EOF. A file cut off after a complete frame keeps its frames and is marked truncated. */
  function end() {
    if (parser.status !== 'parsing') return;
    if (!headerDone) { fail('truncated'); return; }
    if (parser.frames.length === 0) { fail('no-frames'); return; }
    parser.truncated = true;
    parser.verdict ??= parser.frames.length > 1 ? 'animated' : 'static';
    parser.status = 'done';
  }

  const u16 = (o) => buf[o] | (buf[o + 1] << 8);

  /** Position just past the terminator of the sub-block chain starting at p, or -1 when incomplete. */
  function scanSub(p) {
    for (;;) {
      if (p >= len) return -1;
      const n = buf[p];
      if (n === 0) return p + 1;
      p += 1 + n;
    }
  }

  /** [offset, length, ...] of the data of every non-empty sub-block of a complete chain. */
  function collect(p) {
    const parts = [];
    for (;;) {
      const n = buf[p];
      if (n === 0) return parts;
      parts.push(p + 1, n);
      p += 1 + n;
    }
  }

  function walk() {
    if (!headerDone) {
      if (len < 13) return;
      const sig = String.fromCharCode(buf[0], buf[1], buf[2], buf[3], buf[4], buf[5]);
      if (sig !== 'GIF87a' && sig !== 'GIF89a') throw new AnimParseError('not-gif');
      const flags = buf[10];
      const gctLen = flags & 0x80 ? 3 << ((flags & 7) + 1) : 0;
      if (len < 13 + gctLen) return;
      const w = u16(6);
      const h = u16(8);
      if (w * h > maxPixels) throw new AnimParseError('too-large');
      parser.width = w;
      parser.height = h;
      gct = gctLen ? buf.slice(13, 13 + gctLen) : null;
      pos = 13 + gctLen;
      headerDone = true;
    }
    for (;;) {
      if (pos >= len) return;
      const t = buf[pos];
      if (t === 0x3b) {
        pos++;
        if (parser.frames.length === 0) throw new AnimParseError('no-frames');
        parser.verdict ??= parser.frames.length > 1 ? 'animated' : 'static';
        parser.status = 'done';
        return;
      }
      if (t === 0x21) {
        if (len - pos < 2) return;
        const label = buf[pos + 1];
        const end = scanSub(pos + 2);
        if (end < 0) return;
        extension(label, pos + 2);
        pos = end;
        continue;
      }
      if (t === 0x2c) {
        if (parser.frames.length >= 1) parser.verdict ??= 'animated';
        if (len - pos < 10) return;
        const flags = buf[pos + 9];
        const lctLen = flags & 0x80 ? 3 << ((flags & 7) + 1) : 0;
        if (len - pos < 11 + lctLen) return;
        const dataStart = pos + 11 + lctLen;
        const end = scanSub(dataStart);
        if (end < 0) return;
        image(flags, lctLen, dataStart);
        pos = end;
        continue;
      }
      throw new AnimParseError('bad-block');
    }
  }

  function extension(label, p) {
    if (label === 0xf9) {
      if (buf[p] >= 4) {
        const f = buf[p + 1];
        gce = { delay: normalizeDelay(u16(p + 2) * 10), disposal: (f >> 2) & 7, transIndex: f & 1 ? buf[p + 4] : -1 };
      }
    } else if (label === 0xff) {
      if (buf[p] === 11 && String.fromCharCode(...buf.subarray(p + 1, p + 12)) === NETSCAPE) {
        parser.verdict ??= 'animated';
        const q = p + 12;
        if (buf[q] >= 3 && buf[q + 1] === 1) {
          const c = u16(q + 2);
          parser.loop = c === 0 ? Infinity : c + 1;
        }
      }
    }
  }

  function image(flags, lctLen, dataStart) {
    if (parser.frames.length >= maxFrames) throw new AnimParseError('too-many-frames');
    const x = u16(pos + 1);
    const y = u16(pos + 3);
    const w = u16(pos + 5);
    const h = u16(pos + 7);
    if (w === 0 || h === 0) throw new AnimParseError('bad-frame');
    if (w * h > maxPixels) throw new AnimParseError('too-large');
    const lzwMin = buf[dataStart - 1];
    if (lzwMin < 1 || lzwMin > 8) throw new AnimParseError('bad-lzw');
    const palette = lctLen ? buf.slice(pos + 10, pos + 10 + lctLen) : gct;
    parser.frames.push({
      x, y, w, h,
      interlaced: !!(flags & 0x40),
      palette,
      lzwMin,
      parts: collect(dataStart),
      delay: gce ? gce.delay : 100,
      disposal: gce ? gce.disposal : 0,
      transIndex: gce ? gce.transIndex : -1,
    });
    gce = null;
    if (parser.width === 0 || parser.height === 0) {
      // A zero logical screen size: browsers use the first frame's size.
      parser.width = w;
      parser.height = h;
    }
  }

  return parser;
}

/** Convenience for a whole file: push + end. */
export function parseGif(bytes, limits) {
  const parser = createGifParser(limits);
  parser.push(bytes);
  parser.end();
  return parser;
}

/**
 * GIF's variable-width LZW. Returns one palette index per pixel; data that ends early or is
 * invalid leaves the rest 0. Never loops past the 4096-entry table.
 * @param {number} minSize
 * @param {Uint8Array} buf
 * @param {number[]} parts [offset, length, ...] into buf
 * @param {number} pixelCount
 */
export function lzwDecode(minSize, buf, parts, pixelCount) {
  const out = new Uint8Array(pixelCount);
  const clear = 1 << minSize;
  const eoi = clear + 1;
  const prefix = new Int16Array(4096);
  const suffix = new Uint8Array(4096);
  const stack = new Uint8Array(4097);
  let codeSize = minSize + 1;
  let next = eoi + 1;
  let old = -1;
  let first = 0;
  let op = 0;
  let bits = 0;
  let acc = 0;
  for (let i = 0; i < clear; i++) { prefix[i] = -1; suffix[i] = i; }
  outer: for (let pi = 0; pi < parts.length; pi += 2) {
    const end = parts[pi] + parts[pi + 1];
    for (let i = parts[pi]; i < end; i++) {
      acc |= buf[i] << bits;
      bits += 8;
      while (bits >= codeSize) {
        const code = acc & ((1 << codeSize) - 1);
        acc >>>= codeSize;
        bits -= codeSize;
        if (code === clear) { codeSize = minSize + 1; next = eoi + 1; old = -1; continue; }
        if (code === eoi) break outer;
        if (old === -1) {
          if (code >= clear) break outer;
          out[op++] = suffix[code];
          old = code;
          first = code;
          if (op >= pixelCount) break outer;
          continue;
        }
        if (code > next) break outer;
        let c = code;
        let sp = 0;
        if (code === next) { stack[sp++] = first; c = old; }
        while (c >= clear && sp < 4096) { stack[sp++] = suffix[c]; c = prefix[c]; }
        first = c;
        stack[sp++] = c;
        if (next < 4096) {
          prefix[next] = old;
          suffix[next] = first;
          next++;
          if (next === 1 << codeSize && codeSize < 12) codeSize++;
        }
        old = code;
        while (sp && op < pixelCount) out[op++] = stack[--sp];
        if (op >= pixelCount) break outer;
      }
    }
  }
  return out;
}

/** Row k of an interlaced frame of height h is stored at row interlaceRows(h)[k]. */
function interlaceRows(h) {
  const rows = new Int32Array(h);
  let k = 0;
  for (const [start, step] of [[0, 8], [4, 8], [2, 4], [1, 2]]) {
    for (let r = start; r < h; r += step) rows[k++] = r;
  }
  return rows;
}

/**
 * Composites frames sequentially onto an RGBA canvas (disposal 0/1 keep, 2 clear the frame's
 * rectangle to transparent, 3 restore the previous canvas). Snapshots every 16 frames (wider for
 * long animations, 64 MB budget) so a backward step re-composites at most one interval.
 * Returns frame(i): a fresh Uint8ClampedArray (width*height*4, non-premultiplied RGBA).
 * @param {ReturnType<typeof createGifParser>} parser
 */
export function createGifCompositor(parser) {
  const frames = parser.frames;
  const W = parser.width;
  const H = parser.height;
  let canvas = new Uint8ClampedArray(W * H * 4);
  let cursor = -1;
  let prevSave = null;
  /** @type {Map<number, { canvas: Uint8ClampedArray, prevSave: Uint8ClampedArray|null }>} */
  const snapshots = new Map();
  const slots = snapshotSlots(W, H);

  function apply(fr) {
    if (fr.disposal === 3) prevSave = canvas.slice();
    const idx = lzwDecode(fr.lzwMin, parser.buf, fr.parts, fr.w * fr.h);
    const rows = fr.interlaced ? interlaceRows(fr.h) : null;
    const pal = fr.palette;
    const cols = Math.min(fr.w, W - fr.x);
    for (let k = 0; k < fr.h; k++) {
      const yy = fr.y + (rows ? rows[k] : k);
      if (yy >= H) continue;
      for (let xx = 0; xx < cols; xx++) {
        const ci = idx[k * fr.w + xx];
        if (ci === fr.transIndex) continue;
        const o = (yy * W + fr.x + xx) * 4;
        const pi = ci * 3;
        canvas[o] = pal ? pal[pi] | 0 : 0;
        canvas[o + 1] = pal ? pal[pi + 1] | 0 : 0;
        canvas[o + 2] = pal ? pal[pi + 2] | 0 : 0;
        canvas[o + 3] = 255;
      }
    }
  }

  function dispose(fr) {
    if (fr.disposal === 2) {
      const x1 = Math.min(W, fr.x + fr.w);
      for (let yy = fr.y; yy < Math.min(H, fr.y + fr.h); yy++) canvas.fill(0, (yy * W + fr.x) * 4, (yy * W + x1) * 4);
    } else if (fr.disposal === 3 && prevSave) {
      canvas = prevSave;
    }
  }

  function remember(k) {
    if (k === 0 || snapshots.has(k) || k % snapshotSpacing(W, H, frames.length) !== 0) return;
    snapshots.set(k, { canvas: canvas.slice(), prevSave: frames[k].disposal === 3 && prevSave ? prevSave.slice() : null });
    if (snapshots.size > slots) snapshots.delete(snapshots.keys().next().value);
  }

  function rewind(i) {
    let best = -1;
    for (const k of snapshots.keys()) if (k <= i && k > best) best = k;
    if (best < 0) {
      canvas = new Uint8ClampedArray(W * H * 4);
      prevSave = null;
      cursor = -1;
    } else {
      const s = snapshots.get(best);
      canvas = s.canvas.slice();
      prevSave = s.prevSave ? s.prevSave.slice() : null;
      cursor = best;
    }
  }

  return (/** @type {number} */ i) => {
    if (!Number.isInteger(i) || i < 0 || i >= frames.length) throw new RangeError(`no frame ${i}`);
    if (i < cursor) rewind(i);
    while (cursor < i) {
      if (cursor >= 0) dispose(frames[cursor]);
      cursor++;
      apply(frames[cursor]);
      remember(cursor);
    }
    return canvas.slice();
  };
}
