/**
 * APNG and animated WebP demuxers. Each walks the container and rebuilds every frame as a
 * standalone single-frame PNG or WebP, so the browser decodes the pixels (createImageBitmap) and
 * the Worker only composites. Pure functions on bytes: no DOM, no imports beyond ./guards.js.
 * Ported from the spike pixel-checked against Chromium's ImageDecoder in Chromium, Firefox and
 * WebKit (docs/plans/2026-12-17-lightbox-media-compat.md, eighth spike).
 *
 * Both splitters throw AnimParseError for malformed or over-limit input. A file cut off after a
 * complete frame returns the complete frames with `truncated: true`.
 *
 * @typedef {object} RepackedFrame
 * @property {number} x
 * @property {number} y
 * @property {number} w
 * @property {number} h
 * @property {number} delay milliseconds, normalized (<= 10 ms plays as 100 ms)
 * @property {'none'|'background'|'previous'} dispose
 * @property {'source'|'over'} blend
 * @property {Uint8Array} bytes a standalone PNG / WebP of this frame's rectangle
 * @property {'image/png'|'image/webp'} type
 *
 * @typedef {object} RepackedAnimation
 * @property {number} width
 * @property {number} height
 * @property {number} loop total plays, Infinity for forever
 * @property {boolean} truncated
 * @property {boolean} oriented the file carries orientation metadata the frames would lose
 * @property {RepackedFrame[]} frames
 */
import { AnimParseError, MAX_BYTES, MAX_FRAMES, MAX_OUTPUT_FACTOR, MAX_PIXELS, normalizeDelay } from './guards.js';

const CRC = (() => {
  const t = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    t[n] = c >>> 0;
  }
  return t;
})();

function crc32(bytes, from, to) {
  let c = 0xffffffff;
  for (let i = from; i < to; i++) c = CRC[(c ^ bytes[i]) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}

const be32 = (b, o) => ((b[o] << 24) | (b[o + 1] << 16) | (b[o + 2] << 8) | b[o + 3]) >>> 0;
const be16 = (b, o) => (b[o] << 8) | b[o + 1];
const le24 = (b, o) => b[o] | (b[o + 1] << 8) | (b[o + 2] << 16);
const le32 = (b, o) => (b[o] | (b[o + 1] << 8) | (b[o + 2] << 16) | (b[o + 3] << 24)) >>> 0;
const fourcc = (b, o) => String.fromCharCode(b[o], b[o + 1], b[o + 2], b[o + 3]);

function concat(parts) {
  let n = 0;
  for (const p of parts) n += p.length;
  const out = new Uint8Array(n);
  let k = 0;
  for (const p of parts) { out.set(p, k); k += p.length; }
  return out;
}

function pngChunk(type, data) {
  const out = new Uint8Array(12 + data.length);
  const dv = new DataView(out.buffer);
  dv.setUint32(0, data.length);
  for (let i = 0; i < 4; i++) out[4 + i] = type.charCodeAt(i);
  out.set(data, 8);
  dv.setUint32(8 + data.length, crc32(out, 4, 8 + data.length));
  return out;
}

const PNG_SIG = [137, 80, 78, 71, 13, 10, 26, 10];
// Chunks every frame needs to decode and colour-match like the file's own image.
const PNG_SHARED = new Set(['PLTE', 'tRNS', 'gAMA', 'cHRM', 'sRGB', 'iCCP', 'sBIT']);

function checkRect(x, y, w, h, W, H) {
  if (w === 0 || h === 0) throw new AnimParseError('bad-frame');
  if (x + w > W || y + h > H) throw new AnimParseError('frame-outside-canvas');
}

/**
 * @param {Uint8Array} b
 * @param {{ maxBytes?: number, maxPixels?: number, maxFrames?: number }} [limits]
 * @returns {RepackedAnimation}
 */
export function splitApng(b, limits = {}) {
  const maxBytes = limits.maxBytes ?? MAX_BYTES;
  const maxPixels = limits.maxPixels ?? MAX_PIXELS;
  const maxFrames = limits.maxFrames ?? MAX_FRAMES;
  const maxOutput = limits.maxOutputBytes ?? maxBytes * MAX_OUTPUT_FACTOR;
  if (b.length > maxBytes) throw new AnimParseError('too-large');
  if (b.length < 8 || PNG_SIG.some((v, i) => b[i] !== v)) throw new AnimParseError('not-png');
  let p = 8;
  let ihdr = null;
  const pre = [];
  const frames = [];
  let cur = null;
  let loop = Infinity;
  let animated = false;
  let seenIdat = false;
  let oriented = false;
  let truncated = false;
  let ended = false;
  while (p < b.length) {
    if (p + 12 > b.length) { truncated = true; break; }
    const len = be32(b, p);
    if (p + 12 + len > b.length) { truncated = true; break; }
    const type = fourcc(b, p + 4);
    const data = b.subarray(p + 8, p + 8 + len);
    p += 12 + len;
    if (type === 'IHDR') {
      if (len !== 13) throw new AnimParseError('bad-ihdr');
      ihdr = data;
      if (be32(data, 0) * be32(data, 4) > maxPixels) throw new AnimParseError('too-large');
    } else if (!ihdr) {
      throw new AnimParseError('bad-ihdr');
    } else if (type === 'acTL') {
      animated = true;
      const plays = len >= 8 ? be32(data, 4) : 1;
      loop = plays === 0 ? Infinity : plays;
    } else if (type === 'fcTL') {
      if (len < 26) throw new AnimParseError('bad-fctl');
      if (frames.length >= maxFrames) throw new AnimParseError('too-many-frames');
      const w = be32(data, 4);
      const h = be32(data, 8);
      const x = be32(data, 12);
      const y = be32(data, 16);
      checkRect(x, y, w, h, be32(ihdr, 0), be32(ihdr, 4));
      cur = { w, h, x, y, delay: normalizeDelay((be16(data, 20) / (be16(data, 22) || 100)) * 1000), dispose: data[24], blend: data[25], parts: [] };
      frames.push(cur);
    } else if (type === 'IDAT') {
      seenIdat = true;
      if (cur) cur.parts.push(data);
    } else if (type === 'fdAT') {
      if (!cur || len < 4) throw new AnimParseError('bad-fdat');
      cur.parts.push(data.subarray(4));
    } else if (type === 'IEND') {
      ended = true;
      break;
    } else if (type === 'eXIf' && !seenIdat) {
      oriented = true;
    } else if (!seenIdat && !frames.length && PNG_SHARED.has(type)) {
      pre.push([type, data]);
    }
  }
  if (!ihdr) throw new AnimParseError('bad-ihdr');
  if (!animated) throw new AnimParseError('not-animated');
  if (!ended) truncated = true;
  // A file cut off mid-frame: the frame in progress is incomplete.
  if (truncated && frames.length) frames.pop();
  if (frames.some((f) => f.parts.length === 0)) throw new AnimParseError('empty-frame');
  if (frames.length === 0) throw new AnimParseError(truncated ? 'truncated' : 'no-frames');
  const W = be32(ihdr, 0);
  const H = be32(ihdr, 4);
  // Every frame repeats the shared pre-IDAT chunks, so a large iCCP times the frame count can dwarf
  // the input. Refuse before building anything.
  const sharedBytes = pre.reduce((n, [, d]) => n + 12 + d.length, 0);
  let outputBytes = 0;
  for (const f of frames) outputBytes += 8 + 25 + 12 + sharedBytes + f.parts.reduce((n, d) => n + 12 + d.length, 0);
  if (outputBytes > maxOutput) throw new AnimParseError('too-large');
  const sig = new Uint8Array(PNG_SIG);
  const iend = pngChunk('IEND', new Uint8Array(0));
  const out = frames.map((f, i) => {
    const h = ihdr.slice();
    new DataView(h.buffer).setUint32(0, f.w);
    new DataView(h.buffer).setUint32(4, f.h);
    const bytes = concat([sig, pngChunk('IHDR', h), ...pre.map(([t, d]) => pngChunk(t, d)), ...f.parts.map((d) => pngChunk('IDAT', d)), iend]);
    // APNG: a "previous" disposal on the first frame behaves as "background".
    const dispose = f.dispose === 1 || (f.dispose === 2 && i === 0) ? 'background' : f.dispose === 2 ? 'previous' : 'none';
    return { x: f.x, y: f.y, w: f.w, h: f.h, delay: f.delay, dispose, blend: f.blend === 1 ? 'over' : 'source', bytes, type: 'image/png' };
  });
  return { width: W, height: H, loop, truncated, oriented, frames: out };
}

function riff(chunks) {
  const body = concat(chunks);
  const out = new Uint8Array(12 + body.length);
  const dv = new DataView(out.buffer);
  out.set([82, 73, 70, 70]);
  dv.setUint32(4, 4 + body.length, true);
  out.set([87, 69, 66, 80], 8);
  out.set(body, 12);
  return out;
}

function webpChunk(id, data) {
  const o = new Uint8Array(8 + data.length + (data.length & 1));
  for (let i = 0; i < 4; i++) o[i] = id.charCodeAt(i);
  new DataView(o.buffer).setUint32(4, data.length, true);
  o.set(data, 8);
  return o;
}

/**
 * @param {Uint8Array} b
 * @param {{ maxBytes?: number, maxPixels?: number, maxFrames?: number, copyIccp?: boolean }} [limits]
 *   copyIccp (default true): copy the file's ICCP chunk into every frame. Engines disagree on
 *   colour-managing animated WebP, so the caller may calibrate both variants.
 * @returns {RepackedAnimation}
 */
export function splitWebp(b, limits = {}) {
  const maxBytes = limits.maxBytes ?? MAX_BYTES;
  const maxPixels = limits.maxPixels ?? MAX_PIXELS;
  const maxFrames = limits.maxFrames ?? MAX_FRAMES;
  const copyIccp = limits.copyIccp ?? true;
  const maxOutput = limits.maxOutputBytes ?? maxBytes * MAX_OUTPUT_FACTOR;
  let outputBytes = 0;
  if (b.length > maxBytes) throw new AnimParseError('too-large');
  if (b.length < 12 || fourcc(b, 0) !== 'RIFF' || fourcc(b, 8) !== 'WEBP') throw new AnimParseError('not-webp');
  let p = 12;
  let W = 0;
  let H = 0;
  let loop = Infinity;
  let animated = false;
  let oriented = false;
  let truncated = false;
  let iccp = null;
  const frames = [];
  let seenVp8x = false;
  while (p < b.length) {
    if (p + 8 > b.length) { truncated = true; break; }
    const id = fourcc(b, p);
    const size = le32(b, p + 4);
    if (p + 8 + size > b.length) { truncated = true; break; }
    const d = b.subarray(p + 8, p + 8 + size);
    p += 8 + size + (size & 1);
    if (id === 'VP8X') {
      if (size < 10) throw new AnimParseError('bad-vp8x');
      seenVp8x = true;
      animated = !!(d[0] & 0x02);
      if (d[0] & 0x08) oriented = true;
      W = le24(d, 4) + 1;
      H = le24(d, 7) + 1;
      if (W * H > maxPixels) throw new AnimParseError('too-large');
    } else if (id === 'ICCP') {
      iccp = d;
    } else if (id === 'EXIF') {
      oriented = true;
    } else if (id === 'ANIM') {
      if (size < 6) throw new AnimParseError('bad-anim');
      const lc = d[4] | (d[5] << 8);
      loop = lc === 0 ? Infinity : lc;
    } else if (id === 'ANMF') {
      if (!seenVp8x) throw new AnimParseError('bad-vp8x');
      if (size < 16) throw new AnimParseError('bad-anmf');
      if (frames.length >= maxFrames) throw new AnimParseError('too-many-frames');
      const x = le24(d, 0) * 2;
      const y = le24(d, 3) * 2;
      const w = le24(d, 6) + 1;
      const h = le24(d, 9) + 1;
      const delay = le24(d, 12);
      const flags = d[15];
      checkRect(x, y, w, h, W, H);
      let q = 16;
      const sub = [];
      let hasImage = false;
      while (q + 8 <= d.length) {
        const sid = fourcc(d, q);
        const ss = le32(d, q + 4);
        if (q + 8 + ss > d.length) throw new AnimParseError('bad-anmf');
        sub.push([sid, d.subarray(q + 8, q + 8 + ss)]);
        if (sid === 'VP8 ' || sid === 'VP8L') hasImage = true;
        q += 8 + ss + (ss & 1);
      }
      if (!hasImage) throw new AnimParseError('empty-frame');
      // Each frame repeats the ICCP chunk: bound the total before copying it again.
      outputBytes += 12 + 18 + (iccp && copyIccp ? 8 + iccp.length + 1 : 0) + d.length;
      if (outputBytes > maxOutput) throw new AnimParseError('too-large');
      // The alpha flag is always set: Chromium treats a lossless frame whose alpha lives in the
      // bitstream as opaque without it (spike).
      const x8 = new Uint8Array(10);
      x8[0] = 0x10 | (iccp && copyIccp ? 0x20 : 0);
      x8[4] = (w - 1) & 255; x8[5] = ((w - 1) >> 8) & 255; x8[6] = ((w - 1) >> 16) & 255;
      x8[7] = (h - 1) & 255; x8[8] = ((h - 1) >> 8) & 255; x8[9] = ((h - 1) >> 16) & 255;
      const parts = [webpChunk('VP8X', x8)];
      if (iccp && copyIccp) parts.push(webpChunk('ICCP', iccp));
      for (const [sid, sd] of sub) parts.push(webpChunk(sid, sd));
      frames.push({ x, y, w, h, delay: normalizeDelay(delay), blend: flags & 2 ? 'source' : 'over', dispose: flags & 1 ? 'background' : 'none', bytes: riff(parts), type: 'image/webp' });
    }
  }
  if (!seenVp8x || !animated) throw new AnimParseError('not-animated');
  if (frames.length === 0) throw new AnimParseError(truncated ? 'truncated' : 'no-frames');
  return { width: W, height: H, loop, truncated, oriented, frames };
}
