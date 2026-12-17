import { describe, expect, it } from 'vitest';
import { FRAME_CACHE_BYTES, FRAME_CACHE_MAX, FRAME_CACHE_MIN, FIRST_FRAME_TIMEOUT_MS, MAX_BYTES, MAX_FRAMES, MAX_PIXELS, SNAPSHOT_BUDGET_BYTES, SNAPSHOT_INTERVAL, frameCacheCapacity, normalizeDelay, snapshotSlots, snapshotSpacing } from './guards.js';

describe('the plan\'s numbers', () => {
  it('are the documented ones', () => {
    expect(MAX_BYTES).toBe(64 * 1024 * 1024);
    expect(MAX_PIXELS).toBe(16_000_000);
    expect(MAX_FRAMES).toBe(5000);
    expect(SNAPSHOT_BUDGET_BYTES).toBe(64 * 1024 * 1024);
    expect(SNAPSHOT_INTERVAL).toBe(16);
    expect(FRAME_CACHE_BYTES).toBe(128 * 1024 * 1024);
    expect([FRAME_CACHE_MIN, FRAME_CACHE_MAX]).toEqual([2, 8]);
    expect(FIRST_FRAME_TIMEOUT_MS).toBe(5000);
  });
});

describe('frameCacheCapacity', () => {
  it('holds eight small frames and two 16 MP frames, never fewer than two', () => {
    expect(frameCacheCapacity(160, 90)).toBe(8);
    expect(frameCacheCapacity(1280, 720)).toBe(8);
    expect(frameCacheCapacity(4000, 4000)).toBe(2);
    expect(frameCacheCapacity(5000, 5000)).toBe(2);
    expect(frameCacheCapacity(2000, 2000)).toBe(8); // 16 MB each: 8 fit in 128 MB
    expect(frameCacheCapacity(3000, 3000)).toBe(3); // 36 MB each
  });
});

describe('snapshot budget', () => {
  it('snapshots every 16 frames while they fit, and widens for long animations', () => {
    expect(snapshotSpacing(1280, 720, 120)).toBe(16);
    expect(snapshotSpacing(160, 90, 5000)).toBe(16);
    // 4000x4000 leaves room for a single snapshot (counted as two canvases): spacing grows with the count
    expect(snapshotSlots(4000, 4000)).toBe(1);
    expect(snapshotSpacing(4000, 4000, 5000)).toBe(5000);
    expect(snapshotSlots(1280, 720)).toBe(Math.floor(SNAPSHOT_BUDGET_BYTES / (1280 * 720 * 8)));
    const slots = snapshotSlots(1920, 1080);
    expect(snapshotSpacing(1920, 1080, slots * 40)).toBe(40);
  });
});

describe('normalizeDelay', () => {
  it('plays 10 ms or less as 100 ms', () => {
    expect([0, 10, 11, 40, 100, 5000].map(normalizeDelay)).toEqual([100, 100, 11, 40, 100, 5000]);
  });
});
