// Regenerates e2e/test-assets/anim/references.json: per frame of every animation fixture, the
// pixels Chromium's own ImageDecoder produces (SHA-256 of the canvas RGBA, plus a coarse 16x16
// block-mean grid for engines without ImageDecoder), and its frame duration.
//
//   cd e2e && node scripts/gen-anim-references.mjs
//
// Only Chromium is used: it is the reference decoder the in-house demuxers are pinned to.
import { chromium } from '@playwright/test';
import { readFileSync, writeFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const dir = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', 'test-assets', 'anim');
const TYPES = { gif: 'image/gif', png: 'image/png', webp: 'image/webp', avif: 'image/avif' };
const files = readdirSync(dir).filter((f) => /\.(gif|png|webp|avif)$/.test(f)).sort();

const browser = await chromium.launch();
const page = await browser.newPage();
await page.route('http://localhost/', (r) => r.fulfill({ contentType: 'text/html', body: '<!doctype html><title>ref</title>' }));
await page.goto('http://localhost/');
const out = {};
for (const f of files) {
  const bytes = readFileSync(path.join(dir, f));
  out[f] = await page.evaluate(async ([b64, type]) => {
    const buf = Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
    const d = new ImageDecoder({ data: buf, type });
    await d.tracks.ready; await d.completed;
    const track = d.tracks.selectedTrack;
    const frames = [];
    let width = 0, height = 0, ctx;
    for (let i = 0; i < track.frameCount; i++) {
      const { image } = await d.decode({ frameIndex: i });
      if (!ctx) { width = image.displayWidth; height = image.displayHeight; ctx = new OffscreenCanvas(width, height).getContext('2d', { willReadFrequently: true }); }
      ctx.clearRect(0, 0, width, height); ctx.drawImage(image, 0, 0);
      const delay = image.duration / 1000;
      image.close();
      const px = ctx.getImageData(0, 0, width, height).data;
      const sha = Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', px))).map((x) => x.toString(16).padStart(2, '0')).join('');
      const gx = Math.min(8, width), gy = Math.min(8, height), grid = [];
      for (let cy = 0; cy < gy; cy++) for (let cx = 0; cx < gx; cx++) {
        const x0 = Math.floor((cx * width) / gx), x1 = Math.floor(((cx + 1) * width) / gx), y0 = Math.floor((cy * height) / gy), y1 = Math.floor(((cy + 1) * height) / gy);
        const s = [0, 0, 0, 0]; let n = 0;
        for (let y = y0; y < y1; y++) for (let x = x0; x < x1; x++) { const o = (y * width + x) * 4; for (let c = 0; c < 4; c++) s[c] += px[o + c]; n++; }
        grid.push(...s.map((v) => Math.round(v / n)));
      }
      frames.push({ sha, delay, grid });
    }
    return { width, height, loop: track.repetitionCount, frames };
  }, [bytes.toString('base64'), TYPES[f.split('.').pop()]]);
  out[f].loop = out[f].loop === Infinity ? 'infinite' : out[f].loop;
  console.log(f, out[f].width + 'x' + out[f].height, out[f].frames.length, 'frames');
}
await browser.close();
writeFileSync(path.join(dir, 'references.json'), JSON.stringify(out) + '\n');
