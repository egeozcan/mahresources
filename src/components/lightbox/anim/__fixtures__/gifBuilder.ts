// A tiny GIF encoder for tests: literal-code LZW (a clear code every 200 codes keeps the code size
// fixed), so any pixel pattern, frame geometry and extension can be built without a library.

export interface BuiltFrame {
  x?: number; y?: number; w: number; h: number;
  pixels: Uint8Array; // palette indices, row-major
  delay?: number; // centiseconds
  disposal?: number;
  trans?: number; // transparent index
  localPalette?: Uint8Array;
}

export interface BuiltGif {
  width: number; height: number;
  palette?: Uint8Array | null; // global colour table, RGB triplets, 256 entries; null = none
  loop?: number | null; // NETSCAPE loop count (0 = forever); null/undefined = no extension
  frames: BuiltFrame[];
  trailer?: boolean;
}

export function defaultPalette(): Uint8Array {
  const p = new Uint8Array(768);
  for (let i = 0; i < 256; i++) { p[i * 3] = i; p[i * 3 + 1] = (i * 7) & 255; p[i * 3 + 2] = 255 - i; }
  return p;
}

function lzw(pixels: Uint8Array): Uint8Array {
  const minSize = 8;
  const clear = 256, eoi = 257;
  const out: number[] = [];
  let acc = 0, bits = 0;
  const emit = (code: number) => {
    acc |= code << bits; bits += 9;
    while (bits >= 8) { out.push(acc & 255); acc >>>= 8; bits -= 8; }
  };
  emit(clear);
  for (let i = 0; i < pixels.length; i++) {
    if (i > 0 && i % 200 === 0) emit(clear);
    emit(pixels[i]);
  }
  emit(eoi);
  if (bits) out.push(acc & 255);
  void minSize;
  return Uint8Array.from(out);
}

function subBlocks(data: Uint8Array): number[] {
  const out: number[] = [];
  for (let i = 0; i < data.length; i += 255) {
    const n = Math.min(255, data.length - i);
    out.push(n, ...data.subarray(i, i + n));
  }
  out.push(0);
  return out;
}

const le16 = (v: number) => [v & 255, (v >> 8) & 255];

export function buildGif(g: BuiltGif): Uint8Array {
  const out: number[] = [...'GIF89a'].map((c) => c.charCodeAt(0));
  const pal = g.palette === undefined ? defaultPalette() : g.palette;
  out.push(...le16(g.width), ...le16(g.height), pal ? 0xf7 : 0x07, 0, 0);
  if (pal) out.push(...pal);
  if (g.loop !== undefined && g.loop !== null) {
    out.push(0x21, 0xff, 11, ...[...'NETSCAPE2.0'].map((c) => c.charCodeAt(0)), 3, 1, ...le16(g.loop), 0);
  }
  for (const f of g.frames) {
    if (f.delay !== undefined || f.disposal !== undefined || f.trans !== undefined) {
      out.push(0x21, 0xf9, 4, ((f.disposal ?? 0) << 2) | (f.trans !== undefined ? 1 : 0), ...le16(f.delay ?? 0), f.trans ?? 0, 0);
    }
    out.push(0x2c, ...le16(f.x ?? 0), ...le16(f.y ?? 0), ...le16(f.w), ...le16(f.h), f.localPalette ? 0x87 : 0);
    if (f.localPalette) out.push(...f.localPalette);
    out.push(8, ...subBlocks(lzw(f.pixels)));
  }
  if (g.trailer !== false) out.push(0x3b);
  return Uint8Array.from(out);
}

export function solid(w: number, h: number, index: number): Uint8Array {
  return new Uint8Array(w * h).fill(index);
}
