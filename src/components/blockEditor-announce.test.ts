/**
 * Every live-region message goes through one queue that spaces them 150ms
 * apart, so a move followed by another message reads both
 * (docs/plans/2026-12-17-note-editing-ux.md, section 3).
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { blockEditor } from './blockEditor.js';

function editor() {
  const ed: any = blockEditor(1, []);
  ed.$nextTick = (fn: () => void) => fn();
  ed.$refs = { liveRegion: { textContent: '' } };
  return ed;
}

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe('blockEditor announce queue', () => {
  it('delivers back-to-back messages 150ms apart, both reaching the region', () => {
    const ed = editor();
    const seen: string[] = [];
    const region = ed.$refs.liveRegion;
    let value = '';
    Object.defineProperty(region, 'textContent', {
      get: () => value,
      set: (v: string) => { value = v; if (v) seen.push(v); },
    });
    ed.announce('Moved to position 2 of 4');
    ed.announce('All changes saved');
    expect(seen).toEqual(['Moved to position 2 of 4']);
    vi.advanceTimersByTime(149);
    expect(seen).toEqual(['Moved to position 2 of 4']);
    vi.advanceTimersByTime(1);
    expect(seen).toEqual(['Moved to position 2 of 4', 'All changes saved']);
    expect(value).toBe('All changes saved');
  });

  it('announces an identical message again, and goes idle when the queue is empty', () => {
    const ed = editor();
    const seen: string[] = [];
    const region = ed.$refs.liveRegion;
    let value = '';
    Object.defineProperty(region, 'textContent', {
      get: () => value,
      set: (v: string) => { value = v; if (v) seen.push(v); },
    });
    ed.announce('Heading block deleted');
    ed.announce('Heading block deleted');
    vi.advanceTimersByTime(150);
    expect(seen).toEqual(['Heading block deleted', 'Heading block deleted']);
    vi.advanceTimersByTime(150);
    expect(ed._announceTimer).toBeNull();
    ed.announce('Done editing');
    expect(seen[2]).toBe('Done editing');
  });
});
