import { describe, expect, test } from 'vitest';
import { registerComparePixelDiffStore, writeComparePixelDiffLabel } from './comparePixelDiffStore.js';

function fakeAlpine() {
  const stores: Record<string, any> = {};
  return {
    stores,
    store(name: string, value?: any) {
      if (arguments.length === 2) stores[name] = value;
      return stores[name];
    },
  };
}

describe('compare pixel-diff store', () => {
  test('registers { label: null } and writes through the registered store', () => {
    const Alpine = fakeAlpine();
    registerComparePixelDiffStore(Alpine);
    expect(Alpine.stores.comparePixelDiff).toEqual({ label: null, pair: null });
    writeComparePixelDiffLabel(Alpine, '50%');
    expect(Alpine.stores.comparePixelDiff.label).toBe('50%');
    writeComparePixelDiffLabel(Alpine, null);
    expect(Alpine.stores.comparePixelDiff.label).toBeNull();
  });

  test('carries the measured pair beside the label, and clears both together', () => {
    const Alpine = fakeAlpine();
    registerComparePixelDiffStore(Alpine);
    expect(Alpine.stores.comparePixelDiff).toEqual({ label: null, pair: null });
    writeComparePixelDiffLabel(Alpine, '12%', 'A vs C');
    expect(Alpine.stores.comparePixelDiff).toEqual({ label: '12%', pair: 'A vs C' });
    writeComparePixelDiffLabel(Alpine, null, 'A vs C');
    expect(Alpine.stores.comparePixelDiff).toEqual({ label: null, pair: null });
    writeComparePixelDiffLabel(Alpine, '50%');
    expect(Alpine.stores.comparePixelDiff).toEqual({ label: '50%', pair: null });
  });

  test('the old window event is no longer handled', () => {
    const Alpine = fakeAlpine();
    const added: string[] = [];
    const originalWindow = (globalThis as any).window;
    (globalThis as any).window = { addEventListener: (type: string) => added.push(type) };
    try {
      registerComparePixelDiffStore(Alpine);
    } finally {
      if (originalWindow === undefined) delete (globalThis as any).window;
      else (globalThis as any).window = originalWindow;
    }
    expect(added).not.toContain('compare-pixel-diff');
  });
});
