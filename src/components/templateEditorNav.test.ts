import { describe, it, expect } from 'vitest';
import { currentIndex } from './templateEditorNav.js';

describe('currentIndex', () => {
  const base = { viewport: 1000, atTop: false, atBottom: false };

  it('marks the first section at the top of the page', () => {
    expect(currentIndex([10, 600, 1400], { ...base, atTop: true })).toBe(0);
  });

  it('marks the last section whose top passed the reading line, not one peeking in below', () => {
    // Line at 250px: the second section (top 200) has passed it; the third (top 700) has not.
    expect(currentIndex([-900, 200, 700], base)).toBe(1);
  });

  it('marks the last section in view at the bottom of the page', () => {
    expect(currentIndex([-900, 200, 700], { ...base, atBottom: true })).toBe(2);
  });

  it('keeps the line below where a jump lands, so a short screen marks the section it jumped to', () => {
    // 420px tall: the 25% line is 105px, but a jump lands at 112px (7rem of
    // scroll padding) and the section's heading margin puts its top at 160px.
    const short = { viewport: 420, atTop: false, atBottom: false };
    expect(currentIndex([-500, 160, 900], short)).toBe(0);
    expect(currentIndex([-500, 160, 900], { ...short, landing: 112 })).toBe(1);
  });

  it('returns -1 with no sections', () => {
    expect(currentIndex([], base)).toBe(-1);
  });
});
