/**
 * Builds a GIF at test time, so a file whose second frame starts after the viewer's 64 KB
 * sniff window does not have to be committed. LZW is written without any compression: a clear
 * code every 254 literals keeps every code at 9 bits, so the file is about 9/8 of the pixel count.
 */

export interface GifFrame {
  width: number;
  height: number;
  /** One palette index per pixel, row-major. */
  pixels: Uint8Array;
  delayCs?: number;
}

function lzwLiteral(pixels: Uint8Array): number[] {
  const out: number[] = [];
  let acc = 0;
  let bits = 0;
  const put = (code: number) => {
    acc |= code << bits;
    bits += 9;
    while (bits >= 8) {
      out.push(acc & 0xff);
      acc >>>= 8;
      bits -= 8;
    }
  };
  put(256);
  let run = 0;
  for (const p of pixels) {
    put(p);
    if (++run === 254) {
      put(256);
      run = 0;
    }
  }
  put(257);
  if (bits > 0) out.push(acc & 0xff);
  return out;
}

function subBlocks(data: number[]): number[] {
  const out: number[] = [];
  for (let i = 0; i < data.length; i += 255) {
    const chunk = data.slice(i, i + 255);
    out.push(chunk.length, ...chunk);
  }
  out.push(0);
  return out;
}

const le16 = (n: number) => [n & 0xff, (n >> 8) & 0xff];

/** A 256-entry global palette that starts (red, green, blue, yellow); `loop` adds NETSCAPE2.0 (0 = forever). */
export function buildGif(width: number, height: number, frames: GifFrame[], loop: number | null): Buffer {
  const bytes: number[] = [...Buffer.from('GIF89a'), ...le16(width), ...le16(height), 0xf7, 0, 0];
  const palette = [255, 0, 0, 0, 255, 0, 0, 0, 255, 255, 255, 0];
  for (let i = 0; i < 256 * 3; i++) bytes.push(palette[i] ?? 0);
  if (loop !== null) {
    bytes.push(0x21, 0xff, 11, ...Buffer.from('NETSCAPE2.0'), 3, 1, ...le16(loop), 0);
  }
  for (const f of frames) {
    bytes.push(0x21, 0xf9, 4, 0, ...le16(f.delayCs ?? 20), 0, 0);
    bytes.push(0x2c, 0, 0, 0, 0, ...le16(f.width), ...le16(f.height), 0);
    bytes.push(8, ...subBlocks(lzwLiteral(f.pixels)));
  }
  bytes.push(0x3b);
  return Buffer.from(bytes);
}

export const solid = (width: number, height: number, index: number): Uint8Array => new Uint8Array(width * height).fill(index);
