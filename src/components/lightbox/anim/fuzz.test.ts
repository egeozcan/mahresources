import { describe, expect, it } from 'vitest';
import { createGifCompositor, createGifParser } from './gifDecoder.js';
import { splitApng, splitWebp } from './repack.js';
import { AnimParseError, MAX_BYTES, MAX_FRAMES, MAX_PIXELS } from './guards.js';
import { APNGS, GIFS, MALFORMED_GIFS, WEBPS, fixture } from './__fixtures__/load';

// docs/plans/2026-12-17-lightbox-media-compat.md, Delivery: every GIF/APNG/WebP fixture is mutated
// 2000 times (seeded random byte flips, truncations and chunk-length corruptions); each parse must
// return frames or report an error within BUDGET_MS, never throw anything but the parser's own
// AnimParseError, never loop, and never allocate past the guards.

const CASES = 2000;
// 1000 ms, not the plan's 200: one GC pause under a parallel vitest run took a case to 268 ms. A loop
// or runaway allocation still fails it by orders of magnitude.
const BUDGET_MS = 1000;

function mulberry32(seed: number) {
  return () => {
    seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

type Kind = 'gif' | 'apng' | 'webp';

/** Offsets of the fields that say how long something is (sub-block sizes, chunk lengths). */
function lengthFields(b: Uint8Array, kind: Kind): Array<{ at: number; width: 1 | 4; be: boolean }> {
  const out: Array<{ at: number; width: 1 | 4; be: boolean }> = [];
  const dv = new DataView(b.buffer, b.byteOffset, b.length);
  if (kind === 'gif') {
    const p = createGifParser();
    p.push(b);
    for (const f of p.frames) for (let i = 0; i < f.parts.length; i += 2) out.push({ at: f.parts[i] - 1, width: 1, be: false });
    for (let i = 6; i < 13; i++) out.push({ at: i, width: 1, be: false });
  } else if (kind === 'apng') {
    for (let p = 8; p + 12 <= b.length; p += 12 + dv.getUint32(p)) out.push({ at: p, width: 4, be: true });
  } else {
    out.push({ at: 4, width: 4, be: false });
    for (let p = 12; p + 8 <= b.length; ) { out.push({ at: p + 4, width: 4, be: false }); const s = dv.getUint32(p + 4, true); p += 8 + s + (s & 1); }
  }
  return out;
}

function mutate(orig: Uint8Array, kind: Kind, i: number, rnd: () => number): Uint8Array {
  const pick = (n: number) => Math.floor(rnd() * n);
  const mode = i % 3;
  if (mode === 1) return orig.slice(0, pick(orig.length));
  const b = orig.slice();
  if (mode === 0) {
    const n = 1 + pick(8);
    for (let k = 0; k < n; k++) b[pick(b.length)] = pick(256);
    return b;
  }
  const fields = lengthFields(orig, kind);
  const f = fields[pick(fields.length)];
  const dv = new DataView(b.buffer);
  const cur = f.width === 1 ? b[f.at] : dv.getUint32(f.at, !f.be);
  const max = f.width === 1 ? 255 : 0xffffffff;
  const value = [0, 1, max, cur + 1, Math.max(0, cur - 1), Math.floor(max / 2), pick(max)][pick(7)] >>> 0;
  if (f.width === 1) b[f.at] = value & 255; else dv.setUint32(f.at, value, !f.be);
  return b;
}

// How the mutations came out, so a harness that only ever errors (or never does) cannot pass.
const outcomes = { framesOut: 0, errorOut: 0 };
function runGif(bytes: Uint8Array): string | null {
  const parser = createGifParser();
  parser.push(bytes);
  parser.end();
  if (parser.length > MAX_BYTES) return 'buffered past the byte guard';
  if (parser.frames.length > MAX_FRAMES) return 'frames past the guard';
  for (const f of parser.frames) if (f.w * f.h > MAX_PIXELS) return 'frame past the pixel guard';
  if (parser.status === 'error') { outcomes.errorOut++; return null; }
  outcomes.framesOut++;
  if (parser.width * parser.height > MAX_PIXELS) return 'screen past the pixel guard';
  if (parser.frames.length === 0) return 'done without frames';
  const frame = createGifCompositor(parser);
  // Compositing every frame of a mutated 16 MP screen would measure the guard, not the decoder.
  const all = parser.width * parser.height * parser.frames.length <= 8e6;
  for (const i of all ? parser.frames.keys() : [0]) {
    if (frame(i).length !== parser.width * parser.height * 4) return 'wrong frame size';
  }
  return null;
}

function runSplit(split: typeof splitApng, bytes: Uint8Array): string | null {
  try {
    const a = split(bytes);
    outcomes.framesOut++;
    if (a.width * a.height > MAX_PIXELS) return 'canvas past the pixel guard';
    if (a.frames.length > MAX_FRAMES || a.frames.length === 0) return 'bad frame count';
    for (const f of a.frames) if (f.x + f.w > a.width || f.y + f.h > a.height) return 'frame outside the canvas';
    return null;
  } catch (e) {
    if (e instanceof AnimParseError) { outcomes.errorOut++; return null; }
    return `threw ${(e as Error).name}: ${(e as Error).message}`;
  }
}

const SUITES: Array<[string, Kind]> = [...[...GIFS, ...MALFORMED_GIFS].map((n) => [n, 'gif'] as [string, Kind]), ...APNGS.map((n) => [n, 'apng'] as [string, Kind]), ...WEBPS.map((n) => [n, 'webp'] as [string, Kind])];

describe('decoder fuzz', () => {
  for (const [name, kind] of SUITES) {
    it(`${name}: ${CASES} seeded mutations return frames or an error within ${BUDGET_MS} ms`, () => {
      const orig = fixture(name);
      const rnd = mulberry32([...name].reduce((a, c) => (a * 31 + c.charCodeAt(0)) | 0, 7));
      outcomes.framesOut = 0;
      outcomes.errorOut = 0;
      const failures: string[] = [];
      let slowest = 0;
      let ok = 0;
      for (let i = 0; i < CASES; i++) {
        const input = mutate(orig, kind, i, rnd);
        const t0 = performance.now();
        let problem: string | null;
        try {
          problem = kind === 'gif' ? runGif(input) : runSplit(kind === 'apng' ? splitApng : splitWebp, input);
        } catch (e) {
          problem = `threw ${(e as Error).name}: ${(e as Error).message}`;
        }
        const ms = performance.now() - t0;
        slowest = Math.max(slowest, ms);
        if (!problem && ms > BUDGET_MS) problem = `took ${ms.toFixed(0)} ms`;
        if (problem) failures.push(`case ${i} (mode ${i % 3}): ${problem}`);
        else ok++;
      }
      expect(outcomes.framesOut, 'mutations that still decode').toBeGreaterThan(CASES * 0.2);
      expect(outcomes.errorOut, 'mutations reported as errors').toBeGreaterThan(CASES * 0.1);
      outcomes.framesOut = 0;
      outcomes.errorOut = 0;
      expect(failures.slice(0, 5)).toEqual([]);
      expect(ok).toBe(CASES);
      expect(slowest).toBeLessThan(BUDGET_MS);
    }, 60_000);
  }

  it('the unmutated fixtures pass the same harness (the harness itself is sound)', () => {
    for (const [name, kind] of SUITES) {
      const bytes = fixture(name);
      expect(kind === 'gif' ? runGif(bytes) : runSplit(kind === 'apng' ? splitApng : splitWebp, bytes)).toBeNull();
    }
  });
});
