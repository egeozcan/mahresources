/**
 * Static-versus-animated verdict for WebP and AVIF from their first bytes (the viewer reads a
 * 64 KB window). Pure and tolerant: a window too short or odd to decide returns 'unknown', which
 * the viewer treats as "native img with Play/Pause only". GIF is decided by the GIF parser's walk
 * and APNG by its stored type, so neither is sniffed here.
 */

const fourcc = (b, o) => String.fromCharCode(b[o], b[o + 1], b[o + 2], b[o + 3]);
const le32 = (b, o) => (b[o] | (b[o + 1] << 8) | (b[o + 2] << 16) | (b[o + 3] << 24)) >>> 0;
const be32 = (b, o) => ((b[o] << 24) | (b[o + 1] << 16) | (b[o + 2] << 8) | b[o + 3]) >>> 0;

/**
 * @typedef {{ verdict: 'animated'|'static'|'unknown', oriented: boolean }} Sniff
 *   oriented: the file carries orientation metadata (WebP EXIF, AVIF irot/imir), so decoded
 *   frames would not be oriented like the img element: the viewer then stays pause-only.
 */

/** @param {Uint8Array} b @returns {Sniff} */
export function sniffWebp(b) {
  const unknown = { verdict: 'unknown', oriented: false };
  if (b.length < 20 || fourcc(b, 0) !== 'RIFF' || fourcc(b, 8) !== 'WEBP') return unknown;
  let p = 12;
  let oriented = false;
  let animated = false;
  while (p + 8 <= b.length) {
    const id = fourcc(b, p);
    const size = le32(b, p + 4);
    if (id === 'VP8X') {
      if (p + 9 > b.length) return unknown;
      if (b[p + 8] & 0x08) oriented = true;
      animated = !!(b[p + 8] & 0x02);
      if (!animated) return { verdict: 'static', oriented };
    } else if (id === 'ANIM' || id === 'ANMF') {
      return { verdict: 'animated', oriented };
    } else if (id === 'EXIF') {
      oriented = true;
    } else if (id === 'VP8 ' || id === 'VP8L') {
      return { verdict: 'static', oriented };
    }
    p += 8 + size + (size & 1);
  }
  // A VP8X that says animated but no ANIM/ANMF in the window is still decisive.
  return animated ? { verdict: 'animated', oriented } : unknown;
}

/** @param {Uint8Array} b @returns {Sniff} */
export function sniffAvif(b) {
  const unknown = { verdict: 'unknown', oriented: false };
  if (b.length < 16 || fourcc(b, 4) !== 'ftyp') return unknown;
  const size = be32(b, 0);
  const end = Math.min(size, b.length);
  if (size < 16) return unknown;
  let animated = fourcc(b, 8) === 'avis';
  for (let p = 16; p + 4 <= end; p += 4) if (fourcc(b, p) === 'avis') animated = true;
  const known = size <= b.length;
  // irot / imir are item properties inside meta; they sit in the first few hundred bytes.
  let oriented = false;
  for (let p = 0; p + 4 <= b.length; p++) {
    if (b[p] === 0x69 /* i */ && ((b[p + 1] === 0x72 && b[p + 2] === 0x6f && b[p + 3] === 0x74) || (b[p + 1] === 0x6d && b[p + 2] === 0x69 && b[p + 3] === 0x72))) { oriented = true; break; }
  }
  if (animated) return { verdict: 'animated', oriented };
  if (known && (fourcc(b, 8) === 'avif' || fourcc(b, 8) === 'mif1')) return { verdict: 'static', oriented };
  return unknown;
}

/** @param {Uint8Array} b @param {'webp'|'avif'} kind */
export function sniffAnimated(b, kind) {
  return kind === 'webp' ? sniffWebp(b) : sniffAvif(b);
}
