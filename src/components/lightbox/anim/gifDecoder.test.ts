import { describe, expect, it } from 'vitest';
import { createGifCompositor, createGifParser, lzwDecode, parseGif } from './gifDecoder.js';
import { MAX_FRAMES, normalizeDelay } from './guards.js';
import { buildGif, defaultPalette, solid } from './__fixtures__/gifBuilder';
import { GIFS, MALFORMED_GIFS, fixture, references, sha256 } from './__fixtures__/load';

function allFrames(bytes: Uint8Array, chunk?: number) {
  const parser = createGifParser();
  if (!chunk) parser.push(bytes);
  else for (let i = 0; i < bytes.length; i += chunk) parser.push(bytes.subarray(i, i + chunk));
  parser.end();
  const frame = createGifCompositor(parser);
  return { parser, shas: parser.frames.map((_, i) => sha256(frame(i))) };
}

describe('GIF decoder against the browser reference', () => {
  for (const name of [...GIFS, ...MALFORMED_GIFS]) {
    it(`${name}: every frame is byte-identical to Chromium's ImageDecoder`, () => {
      const ref = references[name];
      const { parser, shas } = allFrames(fixture(name));
      expect(parser.status).toBe('done');
      expect([parser.width, parser.height]).toEqual([ref.width, ref.height]);
      expect(shas).toEqual(ref.frames.map((f) => f.sha));
      expect(parser.frames.map((f) => f.delay)).toEqual(ref.frames.map((f) => normalizeDelay(f.delay)));
      expect(parser.loop).toBe(ref.loop === 'infinite' ? Infinity : ref.loop + 1);
    });
  }

  it('covers disposal 2 and 3, offsets, transparency and interlacing among the fixtures', () => {
    const dispose = new Set<number>();
    let offsets = 0, transparent = 0, interlaced = 0;
    for (const name of GIFS) {
      const { parser } = allFrames(fixture(name));
      for (const f of parser.frames) {
        dispose.add(f.disposal);
        if (f.x || f.y || f.w !== parser.width || f.h !== parser.height) offsets++;
        if (f.transIndex >= 0) transparent++;
        if (f.interlaced) interlaced++;
      }
    }
    expect(dispose.has(2)).toBe(true);
    expect(dispose.has(3)).toBe(true);
    expect(offsets).toBeGreaterThan(0);
    expect(transparent).toBeGreaterThan(0);
    expect(interlaced).toBeGreaterThan(0);
  });
});

describe('chunked feeding', () => {
  for (const [name, chunks] of [['g.gif', [1, 7, 4096]], ['d.gif', [1, 7, 4096]], ['i.gif', [1, 7]], ['t1.gif', [7, 4096]], ['t2.gif', [4096]]] as const) {
    for (const chunk of chunks) {
      it(`${name} in ${chunk}-byte chunks gives the same frames`, () => {
        const whole = allFrames(fixture(name));
        const chunked = allFrames(fixture(name), chunk);
        expect(chunked.parser.status).toBe('done');
        expect(chunked.shas).toEqual(whole.shas);
        expect(chunked.parser.verdict).toBe(whole.parser.verdict);
      });
    }
  }

  it('announces frames as they arrive and decodes the ones already complete', () => {
    const bytes = fixture('t1.gif');
    const parser = createGifParser();
    let last = 0;
    for (let i = 0; i < bytes.length; i += 4096) {
      parser.push(bytes.subarray(i, i + 4096));
      expect(parser.frames.length).toBeGreaterThanOrEqual(last);
      last = parser.frames.length;
    }
    expect(parser.status).toBe('done');
    const whole = allFrames(bytes);
    expect(parser.frames.length).toBe(whole.parser.frames.length);
  });
});

describe('truncation and malformed input', () => {
  it('keeps the frames decoded so far when the file is cut off, and never throws', () => {
    const bytes = fixture('t1.gif');
    const full = allFrames(bytes).parser.frames.length;
    for (const cut of [20, 100, 1000, 20000, bytes.length - 1]) {
      const parser = createGifParser();
      parser.push(bytes.subarray(0, cut));
      parser.end();
      expect(parser.frames.length).toBeLessThanOrEqual(full);
      if (parser.frames.length) {
        expect(parser.status).toBe('done');
        expect(parser.truncated).toBe(true);
        const frame = createGifCompositor(parser);
        expect(frame(parser.frames.length - 1).length).toBe(parser.width * parser.height * 4);
      } else {
        expect(parser.status).toBe('error');
      }
    }
  });

  it('reports an unknown block as an error and keeps the frames before it', () => {
    const good = buildGif({ width: 4, height: 4, loop: 0, frames: [{ w: 4, h: 4, pixels: solid(4, 4, 3) }, { w: 4, h: 4, pixels: solid(4, 4, 5) }], trailer: false });
    const bytes = new Uint8Array([...good, 0x99, 0x00]);
    const parser = parseGif(bytes);
    expect(parser.status).toBe('error');
    expect(parser.error).toBe('bad-block');
    expect(parser.frames.length).toBe(2);
  });

  it('rejects a non-GIF', () => {
    const parser = parseGif(new TextEncoder().encode('GIF90a not really a gif at all'));
    expect([parser.status, parser.error]).toEqual(['error', 'not-gif']);
    expect(parseGif(new Uint8Array(0)).status).toBe('error');
  });

  it('LZW data containing the block bytes 0x2C and 0x3B decodes (they are not block starts)', () => {
    const pixels = new Uint8Array(40 * 4);
    for (let i = 0; i < pixels.length; i++) pixels[i] = i % 2 ? 0x2c : 0x3b;
    const bytes = buildGif({ width: 40, height: 4, frames: [{ w: 40, h: 4, pixels }] });
    const parser = parseGif(bytes);
    expect(parser.status).toBe('done');
    expect(parser.frames.length).toBe(1);
    const out = createGifCompositor(parser)(0);
    const pal = defaultPalette();
    for (let i = 0; i < pixels.length; i++) {
      expect([out[i * 4], out[i * 4 + 1], out[i * 4 + 2], out[i * 4 + 3]]).toEqual([pal[pixels[i] * 3], pal[pixels[i] * 3 + 1], pal[pixels[i] * 3 + 2], 255]);
    }
  });

  it('survives LZW streams that would make a naive decoder loop or overrun', () => {
    // Hand-made garbage under every minimum code size, with and without clear codes.
    for (let min = 1; min <= 8; min++) {
      const data = new Uint8Array(600);
      for (let i = 0; i < data.length; i++) data[i] = (i * 37 + 11) & 255;
      const out = lzwDecode(min, data, [0, 255, 255, 255, 510, 90], 64 * 64);
      expect(out.length).toBe(64 * 64);
    }
  });
});

describe('animation metadata', () => {
  const two = [{ w: 2, h: 2, pixels: solid(2, 2, 1) }, { w: 2, h: 2, pixels: solid(2, 2, 2) }];

  it('reads the NETSCAPE loop count', () => {
    expect(parseGif(buildGif({ width: 2, height: 2, loop: 0, frames: two })).loop).toBe(Infinity);
    expect(parseGif(buildGif({ width: 2, height: 2, loop: 3, frames: two })).loop).toBe(4);
    expect(parseGif(buildGif({ width: 2, height: 2, frames: two })).loop).toBe(1);
  });

  it('decides the verdict at NETSCAPE2.0 or a second image, and static at the trailer after one', () => {
    const p = createGifParser();
    const looping = buildGif({ width: 2, height: 2, loop: 0, frames: [two[0]], trailer: false });
    p.push(looping);
    expect(p.verdict).toBe('animated');
    expect(parseGif(buildGif({ width: 2, height: 2, frames: two })).verdict).toBe('animated');
    expect(parseGif(buildGif({ width: 2, height: 2, frames: [two[0]] })).verdict).toBe('static');
    const early = createGifParser();
    early.push(buildGif({ width: 2, height: 2, frames: [two[0]], trailer: false }));
    expect(early.verdict).toBeNull();
  });

  it('normalizes delays: 10 ms or less plays as 100 ms', () => {
    expect([0, 1, 2, 5, 10, 11, 100].map(normalizeDelay)).toEqual([100, 100, 100, 100, 100, 11, 100]);
    const parser = parseGif(buildGif({ width: 2, height: 2, frames: two.map((f, i) => ({ ...f, delay: [0, 1][i] })).concat([{ ...two[0], delay: 7 }]) }));
    expect(parser.frames.map((f) => f.delay)).toEqual([100, 100, 70]);
  });
});

describe('compositor', () => {
  it('a snapshot rewind equals the sequential decode (random access over 30 frames)', () => {
    const bytes = fixture('t1.gif');
    const sequential = allFrames(bytes).shas;
    const parser = parseGif(bytes);
    const frame = createGifCompositor(parser);
    for (const i of [29, 3, 17, 0, 20, 16, 15, 17, 28, 1, 29, 16]) expect(sha256(frame(i))).toBe(sequential[i]);
  });

  it('handles disposal 3 across a snapshot boundary (random access, fixture with disposal 3)', () => {
    const bytes = fixture('d.gif');
    const sequential = allFrames(bytes).shas;
    const frame = createGifCompositor(parseGif(bytes));
    for (const i of [5, 0, 4, 2, 5, 1, 3]) expect(sha256(frame(i))).toBe(sequential[i]);
  });

  it('rejects an out-of-range frame', () => {
    const frame = createGifCompositor(parseGif(fixture('g.gif')));
    expect(() => frame(99)).toThrow(RangeError);
    expect(() => frame(-1)).toThrow(RangeError);
  });

  it('a missing palette draws opaque black; a zero screen size takes the first frame size; overhang is clipped', () => {
    const noPalette = parseGif(buildGif({ width: 3, height: 2, palette: null, frames: [{ w: 3, h: 2, pixels: solid(3, 2, 9) }] }));
    expect(Array.from(createGifCompositor(noPalette)(0).slice(0, 4))).toEqual([0, 0, 0, 255]);

    const zero = parseGif(buildGif({ width: 0, height: 0, frames: [{ w: 5, h: 3, pixels: solid(5, 3, 1) }] }));
    expect([zero.width, zero.height]).toEqual([5, 3]);

    const clipped = parseGif(buildGif({ width: 4, height: 4, frames: [{ x: 2, y: 2, w: 6, h: 6, pixels: solid(6, 6, 1) }] }));
    const out = createGifCompositor(clipped)(0);
    expect(out.length).toBe(4 * 4 * 4);
    expect(out[(2 * 4 + 2) * 4 + 3]).toBe(255);
    expect(out[(1 * 4 + 1) * 4 + 3]).toBe(0);
  });
});

describe('guards', () => {
  it('refuses a logical screen over 16 MP before allocating anything for it', () => {
    const parser = parseGif(buildGif({ width: 65535, height: 65535, frames: [] }));
    expect([parser.status, parser.error]).toEqual(['error', 'too-large']);
    const ok = parseGif(buildGif({ width: 4000, height: 4000, frames: [{ w: 1, h: 1, pixels: solid(1, 1, 0) }] }));
    expect(ok.status).toBe('done');
    const over = parseGif(buildGif({ width: 4001, height: 4000, frames: [{ w: 1, h: 1, pixels: solid(1, 1, 0) }] }));
    expect(over.error).toBe('too-large');
  });

  it('refuses a frame over 16 MP', () => {
    const parser = parseGif(buildGif({ width: 10, height: 10, frames: [{ w: 5000, h: 5000, pixels: new Uint8Array(0) }] }));
    expect(parser.error).toBe('too-large');
  });

  it('stops at 5000 frames', () => {
    const frames = Array.from({ length: MAX_FRAMES + 1 }, () => ({ w: 1, h: 1, pixels: solid(1, 1, 1) }));
    const parser = parseGif(buildGif({ width: 1, height: 1, loop: 0, frames }));
    expect([parser.status, parser.error]).toEqual(['error', 'too-many-frames']);
    expect(parser.frames.length).toBe(MAX_FRAMES);
    expect(parseGif(buildGif({ width: 1, height: 1, loop: 0, frames: frames.slice(0, MAX_FRAMES) })).status).toBe('done');
  });

  it('refuses a file over the byte limit without buffering past it', () => {
    const bytes = fixture('t1.gif');
    const parser = createGifParser({ maxBytes: 10000 });
    for (let i = 0; i < bytes.length; i += 4096) parser.push(bytes.subarray(i, i + 4096));
    expect([parser.status, parser.error]).toEqual(['error', 'too-large']);
    expect(parser.buf.length).toBeLessThanOrEqual(10000);
    expect(parser.length).toBeLessThanOrEqual(10000);
  });
});
