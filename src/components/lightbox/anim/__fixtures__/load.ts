import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';

const dir = new URL('../../../../../e2e/test-assets/anim/', import.meta.url);

export const GIFS = ['g.gif', 'd.gif', 'i.gif', 't1.gif', 't2.gif'];
// Hand-built GIFs for what browsers do with malformed input: no palette, a zero logical screen,
// frames past the screen, a transparent first frame, a first frame smaller than the screen.
export const MALFORMED_GIFS = ['m-nopalette.gif', 'm-zerosize.gif', 'm-overhang.gif', 'm-transparent-first.gif', 'm-offset-first.gif'];
export const APNGS = ['a4.png', 'ta.png', 'taa.png', 'taicc.png'];
export const WEBPS = ['w.webp', 'tw.webp', 'twa.webp', 'twicc.webp'];

export function fixture(name: string): Uint8Array {
  return new Uint8Array(readFileSync(new URL(name, dir)));
}

export interface Reference {
  width: number; height: number; loop: 'infinite' | number;
  frames: Array<{ sha: string; delay: number; grid: number[] }>;
}

/** Per-frame pixels as Chromium's ImageDecoder drew them (e2e/scripts/gen-anim-references.mjs). */
export const references: Record<string, Reference> = JSON.parse(readFileSync(new URL('references.json', dir), 'utf8'));

export function sha256(bytes: Uint8Array | Uint8ClampedArray): string {
  return createHash('sha256').update(bytes).digest('hex');
}
