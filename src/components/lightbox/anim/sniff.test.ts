import { describe, expect, it } from 'vitest';
import { sniffAnimated, sniffAvif, sniffWebp } from './sniff.js';
import { fixture } from './__fixtures__/load';
import { readFileSync } from 'node:fs';

const ascii = (s: string) => [...s].map((c) => c.charCodeAt(0));
const le32 = (v: number) => [v & 255, (v >> 8) & 255, (v >> 16) & 255, (v >>> 24) & 255];
const be32 = (v: number) => [(v >>> 24) & 255, (v >> 16) & 255, (v >> 8) & 255, v & 255];
const riff = (...chunks: number[][]) => { const body = chunks.flat(); return Uint8Array.from([...ascii('RIFF'), ...le32(4 + body.length), ...ascii('WEBP'), ...body]); };
const wc = (id: string, data: number[]) => [...ascii(id), ...le32(data.length), ...data, ...(data.length & 1 ? [0] : [])];

describe('sniffWebp', () => {
  it('decides animated files from VP8X, ANIM or ANMF', () => {
    expect(sniffWebp(fixture('tw.webp')).verdict).toBe('animated');
    expect(sniffWebp(fixture('w.webp')).verdict).toBe('animated');
    // only the first 64 KB are read in practice; a few hundred bytes decide
    expect(sniffWebp(fixture('twicc.webp').subarray(0, 700)).verdict).toBe('animated');
  });
  it('decides static files from a plain bitstream or a VP8X without the animation flag', () => {
    expect(sniffWebp(riff(wc('VP8L', new Array(20).fill(0)))).verdict).toBe('static');
    expect(sniffWebp(riff(wc('VP8X', [0x10, 0, 0, 0, 1, 0, 0, 1, 0, 0]), wc('VP8 ', new Array(10).fill(0)))).verdict).toBe('static');
  });
  it('says unknown for a truncated or odd header', () => {
    expect(sniffWebp(new Uint8Array(0)).verdict).toBe('unknown');
    expect(sniffWebp(fixture('tw.webp').subarray(0, 14)).verdict).toBe('unknown');
    expect(sniffWebp(riff(wc('JUNK', [1, 2, 3, 4]))).verdict).toBe('unknown');
    expect(sniffWebp(Uint8Array.from([...ascii('RIFX'), ...new Array(30).fill(0)])).verdict).toBe('unknown');
  });
  it('flags orientation (the EXIF flag or chunk)', () => {
    expect(sniffWebp(riff(wc('VP8X', [0x08 | 0x02, 0, 0, 0, 1, 0, 0, 1, 0, 0]), wc('ANIM', [0, 0, 0, 0, 0, 0]))).oriented).toBe(true);
    expect(sniffWebp(fixture('tw.webp')).oriented).toBe(false);
  });
});

describe('sniffAvif', () => {
  const ftyp = (major: string, ...compat: string[]) => [...be32(16 + compat.length * 4), ...ascii('ftyp'), ...ascii(major), 0, 0, 0, 0, ...compat.flatMap(ascii)];
  it('animated by the avis brand', () => {
    expect(sniffAvif(fixture('ag.avif')).verdict).toBe('animated');
    expect(sniffAvif(Uint8Array.from(ftyp('avis', 'avif', 'miaf'))).verdict).toBe('animated');
    expect(sniffAvif(Uint8Array.from(ftyp('avif', 'avis', 'miaf'))).verdict).toBe('animated');
  });
  it('static for a complete ftyp without avis', () => {
    const still = readFileSync(new URL('../../../../e2e/test-assets/compare-avif-400x300.avif', import.meta.url));
    expect(sniffAvif(new Uint8Array(still.subarray(0, 65536))).verdict).toBe('static');
  });
  it('unknown for a truncated or foreign header', () => {
    expect(sniffAvif(new Uint8Array(0)).verdict).toBe('unknown');
    expect(sniffAvif(Uint8Array.from(ftyp('avif', 'miaf')).subarray(0, 14)).verdict).toBe('unknown');
    expect(sniffAvif(Uint8Array.from([...be32(20), ...ascii('mdat'), ...new Array(30).fill(1)])).verdict).toBe('unknown');
  });
  it('flags irot and imir', () => {
    expect(sniffAvif(Uint8Array.from([...ftyp('avif', 'miaf'), ...be32(9), ...ascii('irot'), 1])).oriented).toBe(true);
    expect(sniffAvif(Uint8Array.from([...ftyp('avif', 'miaf'), ...be32(9), ...ascii('imir'), 1])).oriented).toBe(true);
  });
  it('dispatches on kind', () => {
    expect(sniffAnimated(fixture('tw.webp'), 'webp').verdict).toBe('animated');
    expect(sniffAnimated(Uint8Array.from(ftyp('avis')), 'avif').verdict).toBe('animated');
  });
});
