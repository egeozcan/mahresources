import { describe, expect, it } from 'vitest';
import { deflateSync } from 'node:zlib';
import { splitApng, splitWebp } from './repack.js';
import { AnimParseError, MAX_FRAMES, normalizeDelay } from './guards.js';
import { APNGS, WEBPS, fixture, references } from './__fixtures__/load';

// ---- a minimal APNG writer (node zlib) ------------------------------------------------------

const CRC = (() => {
  const t = new Uint32Array(256);
  for (let n = 0; n < 256; n++) { let c = n; for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1; t[n] = c >>> 0; }
  return t;
})();
const crc = (b: Uint8Array) => { let c = 0xffffffff; for (const v of b) c = CRC[(c ^ v) & 255] ^ (c >>> 8); return (c ^ 0xffffffff) >>> 0; };
const u32 = (v: number) => [(v >>> 24) & 255, (v >>> 16) & 255, (v >>> 8) & 255, v & 255];
function chunk(type: string, data: number[] | Uint8Array): number[] {
  const body = [...type].map((c) => c.charCodeAt(0)).concat(Array.from(data));
  return [...u32(data.length), ...body, ...u32(crc(Uint8Array.from(body)))];
}
const SIG = [137, 80, 78, 71, 13, 10, 26, 10];
const idat = (w: number, h: number) => {
  const raw = new Uint8Array(h * (1 + w * 4));
  for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) raw.set([200, 10 * y, 10 * x, 255], y * (1 + w * 4) + 1 + x * 4);
  return deflateSync(raw);
};
const ihdr = (w: number, h: number) => chunk('IHDR', [...u32(w), ...u32(h), 8, 6, 0, 0, 0]);
const fctl = (seq: number, w: number, h: number, x: number, y: number, num: number, den: number, dispose: number, blend: number) =>
  chunk('fcTL', [...u32(seq), ...u32(w), ...u32(h), ...u32(x), ...u32(y), (num >> 8) & 255, num & 255, (den >> 8) & 255, den & 255, dispose, blend]);
const fdat = (seq: number, data: Uint8Array) => chunk('fdAT', [...u32(seq), ...data]);

function apng(opts: { plays?: number; defaultImageOutsideAnimation?: boolean; frames: Array<{ w: number; h: number; x?: number; y?: number; dispose?: number; blend?: number; num?: number; den?: number }>; extra?: number[]; iend?: boolean; W?: number; H?: number }) {
  const W = opts.W ?? 8, H = opts.H ?? 8;
  const out = [...SIG, ...ihdr(W, H), ...(opts.extra ?? []), ...chunk('acTL', [...u32(opts.frames.length), ...u32(opts.plays ?? 0)])];
  let seq = 0;
  if (opts.defaultImageOutsideAnimation) out.push(...chunk('IDAT', idat(W, H)));
  opts.frames.forEach((f, i) => {
    out.push(...fctl(seq++, f.w, f.h, f.x ?? 0, f.y ?? 0, f.num ?? 1, f.den ?? 10, f.dispose ?? 0, f.blend ?? 0));
    if (i === 0 && !opts.defaultImageOutsideAnimation) out.push(...chunk('IDAT', idat(f.w, f.h)));
    else out.push(...fdat(seq++, idat(f.w, f.h)));
  });
  if (opts.iend !== false) out.push(...chunk('IEND', []));
  return Uint8Array.from(out);
}

function pngChunks(b: Uint8Array) {
  const types: string[] = [];
  let p = 8;
  while (p < b.length) {
    const len = new DataView(b.buffer, b.byteOffset).getUint32(p);
    const type = String.fromCharCode(...b.subarray(p + 4, p + 8));
    const stored = new DataView(b.buffer, b.byteOffset).getUint32(p + 8 + len);
    expect(stored, `CRC of ${type}`).toBe(crc(b.subarray(p + 4, p + 8 + len)));
    types.push(type);
    p += 12 + len;
  }
  return types;
}

describe('splitApng', () => {
  for (const name of APNGS) {
    it(`${name}: frame geometry, delays and loop match the browser's decode`, () => {
      const ref = references[name];
      const a = splitApng(fixture(name));
      expect([a.width, a.height]).toEqual([ref.width, ref.height]);
      expect(a.frames.length).toBe(ref.frames.length);
      expect(a.frames.map((f) => f.delay)).toEqual(ref.frames.map((f) => normalizeDelay(f.delay)));
      expect(a.loop).toBe(ref.loop === 'infinite' ? Infinity : ref.loop);
      expect(a.truncated).toBe(false);
      for (const f of a.frames) {
        const types = pngChunks(f.bytes);
        expect(types[0]).toBe('IHDR');
        expect(types.at(-1)).toBe('IEND');
        expect(types).not.toContain('fdAT');
        const dv = new DataView(f.bytes.buffer, f.bytes.byteOffset);
        expect([dv.getUint32(16), dv.getUint32(20)]).toEqual([f.w, f.h]);
      }
    });
  }

  it('carries the colour chunks (iCCP) into every frame, and only the colour chunks', () => {
    for (const f of splitApng(fixture('taicc.png')).frames) {
      const types = pngChunks(f.bytes);
      expect(types).toContain('iCCP');
      expect(types).not.toContain('pHYs');
    }
    expect(pngChunks(splitApng(fixture('ta.png')).frames[0].bytes)).not.toContain('iCCP');
  });

  it('skips a default image that is not part of the animation (IDAT before the first fcTL)', () => {
    const a = splitApng(apng({ defaultImageOutsideAnimation: true, frames: [{ w: 8, h: 8 }, { w: 4, h: 4, x: 2, y: 2 }] }));
    expect(a.frames.length).toBe(2);
    expect(a.frames.map((f) => [f.w, f.h])).toEqual([[8, 8], [4, 4]]);
  });

  it('reads num_plays, dispose and blend; a first-frame "previous" becomes "background"', () => {
    const a = splitApng(apng({ plays: 2, frames: [{ w: 8, h: 8, dispose: 2 }, { w: 4, h: 4, dispose: 1, blend: 1 }, { w: 4, h: 4, dispose: 2, num: 0 }] }));
    expect(a.loop).toBe(2);
    expect(a.frames.map((f) => f.dispose)).toEqual(['background', 'background', 'previous']);
    expect(a.frames.map((f) => f.blend)).toEqual(['source', 'over', 'source']);
    expect(a.frames.map((f) => f.delay)).toEqual([100, 100, 100]); // 100 ms, 100 ms, 0 -> 100
    expect(splitApng(apng({ plays: 0, frames: [{ w: 8, h: 8 }] })).loop).toBe(Infinity);
  });

  it('flags orientation metadata (eXIf)', () => {
    expect(splitApng(apng({ frames: [{ w: 8, h: 8 }] })).oriented).toBe(false);
    expect(splitApng(apng({ extra: chunk('eXIf', [1, 2, 3, 4]), frames: [{ w: 8, h: 8 }] })).oriented).toBe(true);
  });

  it('keeps the complete frames of a truncated file', () => {
    const whole = apng({ frames: [{ w: 8, h: 8 }, { w: 8, h: 8 }, { w: 8, h: 8 }] });
    const a = splitApng(whole.subarray(0, whole.length - 20));
    expect(a.truncated).toBe(true);
    expect(a.frames.length).toBe(2);
  });

  it('rejects malformed and over-limit input with an AnimParseError', () => {
    const reason = (f: () => unknown) => { try { f(); } catch (e) { expect(e).toBeInstanceOf(AnimParseError); return (e as AnimParseError).reason; } return 'no error'; };
    expect(reason(() => splitApng(new Uint8Array(20)))).toBe('not-png');
    expect(reason(() => splitApng(Uint8Array.from([...SIG, ...ihdr(8, 8), ...chunk('IDAT', idat(8, 8)), ...chunk('IEND', [])])))).toBe('not-animated');
    expect(reason(() => splitApng(apng({ frames: [{ w: 8, h: 8, x: 4 }] })))).toBe('frame-outside-canvas');
    expect(reason(() => splitApng(apng({ frames: [{ w: 0, h: 8 }] })))).toBe('bad-frame');
    expect(reason(() => splitApng(apng({ W: 5000, H: 5000, frames: [{ w: 8, h: 8 }] })))).toBe('too-large');
    expect(reason(() => splitApng(fixture('ta.png'), { maxBytes: 1000 }))).toBe('too-large');
    expect(reason(() => splitApng(apng({ frames: Array.from({ length: MAX_FRAMES + 1 }, () => ({ w: 1, h: 1 })) })))).toBe('too-many-frames');
  });
});

// ---- WebP -------------------------------------------------------------------------------------

function webpChunks(b: Uint8Array) {
  const out: Array<[string, Uint8Array]> = [];
  const dv = new DataView(b.buffer, b.byteOffset);
  expect(dv.getUint32(4, true)).toBe(b.length - 8);
  let p = 12;
  while (p < b.length) {
    const size = dv.getUint32(p + 4, true);
    out.push([String.fromCharCode(...b.subarray(p, p + 4)), b.subarray(p + 8, p + 8 + size)]);
    p += 8 + size + (size & 1);
  }
  expect(p).toBe(b.length);
  return out;
}

describe('splitWebp', () => {
  for (const name of WEBPS) {
    it(`${name}: frame geometry, delays and loop match the browser's decode`, () => {
      const ref = references[name];
      const a = splitWebp(fixture(name));
      expect([a.width, a.height]).toEqual([ref.width, ref.height]);
      expect(a.frames.length).toBe(ref.frames.length);
      expect(a.frames.map((f) => f.delay)).toEqual(ref.frames.map((f) => normalizeDelay(f.delay)));
      expect(a.loop).toBe(ref.loop === 'infinite' ? Infinity : ref.loop);
      for (const f of a.frames) {
        const chunks = webpChunks(f.bytes);
        expect(chunks[0][0]).toBe('VP8X');
        expect(chunks[0][1][0] & 0x10, 'alpha flag always set').toBe(0x10);
        const d = chunks[0][1];
        expect([(d[4] | (d[5] << 8) | (d[6] << 16)) + 1, (d[7] | (d[8] << 8) | (d[9] << 16)) + 1]).toEqual([f.w, f.h]);
        expect(chunks.some(([id]) => id === 'VP8 ' || id === 'VP8L')).toBe(true);
        expect(chunks.some(([id]) => id === 'ANMF')).toBe(false);
      }
    });
  }

  it('copies the ICCP chunk by default and omits it (and its flag) when asked', () => {
    const f = splitWebp(fixture('twicc.webp')).frames[0];
    const chunks = webpChunks(f.bytes);
    expect(chunks.map(([id]) => id).slice(0, 2)).toEqual(['VP8X', 'ICCP']);
    expect(chunks[0][1][0] & 0x20).toBe(0x20);
    const bare = webpChunks(splitWebp(fixture('twicc.webp'), { copyIccp: false }).frames[0].bytes);
    expect(bare.map(([id]) => id)).not.toContain('ICCP');
    expect(bare[0][1][0] & 0x20).toBe(0);
    expect(webpChunks(splitWebp(fixture('tw.webp')).frames[0].bytes).map(([id]) => id)).not.toContain('ICCP');
  });

  it('keeps the complete frames of a truncated file and flags orientation', () => {
    const b = fixture('tw.webp');
    const t = splitWebp(b.subarray(0, b.length - 100));
    expect(t.truncated).toBe(true);
    expect(t.frames.length).toBe(9);
    const exif = b.slice();
    exif[20] |= 0x08; // VP8X flags byte
    expect(splitWebp(exif).oriented).toBe(true);
    expect(splitWebp(b).oriented).toBe(false);
  });

  it('rejects malformed and over-limit input with an AnimParseError', () => {
    const reason = (f: () => unknown) => { try { f(); } catch (e) { expect(e).toBeInstanceOf(AnimParseError); return (e as AnimParseError).reason; } return 'no error'; };
    expect(reason(() => splitWebp(new Uint8Array(30)))).toBe('not-webp');
    const still = fixture('tw.webp').slice();
    still[20] &= ~0x02;
    expect(reason(() => splitWebp(still))).toBe('not-animated');
    const huge = fixture('tw.webp').slice();
    huge.set([255, 255, 255, 255, 255, 255], 24); // canvas 16M x 16M
    expect(reason(() => splitWebp(huge))).toBe('too-large');
    expect(reason(() => splitWebp(fixture('tw.webp'), { maxBytes: 1000 }))).toBe('too-large');
  });
});

describe('repacked output budget', () => {
  const reason = (f: () => unknown) => { try { f(); } catch (e) { expect(e).toBeInstanceOf(AnimParseError); return (e as AnimParseError).reason; } return 'no error'; };

  it('APNG: a large shared chunk repeated into every frame is refused, not materialised', () => {
    const frames = Array.from({ length: 20 }, () => ({ w: 2, h: 2 }));
    const big = apng({ frames, extra: chunk('iCCP', new Uint8Array(300 * 1024)) });
    // 300 KB x 20 frames = 6 MB of output from a ~300 KB file; the default budget is 2x maxBytes.
    expect(reason(() => splitApng(big, { maxBytes: 1024 * 1024 }))).toBe('too-large');
    const small = apng({ frames, extra: chunk('iCCP', new Uint8Array(100)) });
    expect(splitApng(small, { maxBytes: 1024 * 1024 }).frames).toHaveLength(20);
  });

  it('WebP: the ICCP chunk repeated into every frame counts against the budget; copyIccp:false does not', () => {
    const b = fixture('twicc.webp');
    expect(splitWebp(b).frames.length).toBeGreaterThan(1);
    expect(reason(() => splitWebp(b, { maxOutputBytes: b.length / 2 }))).toBe('too-large');
    expect(splitWebp(b, { maxOutputBytes: b.length * 4 }).frames.length).toBeGreaterThan(1);
  });
});
