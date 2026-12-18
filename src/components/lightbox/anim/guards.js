/**
 * Limits and small pure helpers shared by the animation demuxers, the Worker and its client.
 * Pure module with no imports, so the Worker bundle and the main bundle can both include it.
 * Numbers are the ones in docs/plans/2026-12-17-lightbox-media-compat.md (section B, Delivery).
 */

/** A file larger than this is never decoded in the Worker. */
export const MAX_BYTES = 64 * 1024 * 1024;
/** Logical screen / canvas width * height above this is refused (16 MP). */
export const MAX_PIXELS = 16 * 1000 * 1000;
export const MAX_FRAMES = 5000;
/** Memory the Worker may spend on composition snapshots. */
export const SNAPSHOT_BUDGET_BYTES = 64 * 1024 * 1024;
/** A snapshot every this many frames (wider for long animations, see snapshotSpacing). */
export const SNAPSHOT_INTERVAL = 16;
/** The UI-side bitmap cache: pixel memory, and the entry count bounds. */
export const FRAME_CACHE_BYTES = 128 * 1024 * 1024;
export const FRAME_CACHE_MIN = 2;
export const FRAME_CACHE_MAX = 8;
/** The Worker has this long to deliver its first frame before the viewer falls back. */
export const FIRST_FRAME_TIMEOUT_MS = 5000;
/** Whole-file kinds (APNG, WebP, AVIF): the body must finish arriving within this, then FIRST_FRAME_TIMEOUT_MS applies. */
export const DOWNLOAD_TIMEOUT_MS = 120000;
/** Repacked APNG/WebP frames (each a standalone file) may total at most this many times the input cap. */
export const MAX_OUTPUT_FACTOR = 2;

/** Thrown by the demuxers for malformed or over-limit input; anything else is a bug. */
export class AnimParseError extends Error {
  /** @param {string} reason short machine-readable reason, e.g. 'too-large' */
  constructor(reason) {
    super(reason);
    this.name = 'AnimParseError';
    this.reason = reason;
  }
}

/** Delays of 10 ms or less play as 100 ms, matching Blink and Firefox. */
export function normalizeDelay(ms) {
  return ms <= 10 ? 100 : ms;
}

/** How many entries of width*height*4 bytes the UI-side frame cache may hold: 2..8 within 128 MB. */
export function frameCacheCapacity(width, height) {
  const per = Math.max(1, width * height * 4);
  return Math.max(FRAME_CACHE_MIN, Math.min(FRAME_CACHE_MAX, Math.floor(FRAME_CACHE_BYTES / per)));
}

/**
 * Frames between composition snapshots. Every 16 frames while the snapshots fit the budget; wider
 * for animations too long for that. Each snapshot is counted as two canvases (the canvas plus the
 * disposal-3 save buffer).
 */
export function snapshotSpacing(width, height, frameCount) {
  const slots = Math.max(1, Math.floor(SNAPSHOT_BUDGET_BYTES / (Math.max(1, width * height) * 4 * 2)));
  return Math.max(SNAPSHOT_INTERVAL, Math.ceil(frameCount / slots));
}

/** The most snapshots snapshotSpacing's budget allows. */
export function snapshotSlots(width, height) {
  return Math.max(1, Math.floor(SNAPSHOT_BUDGET_BYTES / (Math.max(1, width * height) * 4 * 2)));
}
