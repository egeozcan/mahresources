import { describe, it, expect } from 'vitest';
import { RATES, rateLabel, nextRate, nearestRateIndex } from './mediaRate.js';

describe('playback rates', () => {
  it('are the plan table, ascending, with normal speed in it', () => {
    expect(RATES).toEqual([0.25, 0.5, 0.75, 1, 1.25, 1.5, 2]);
  });

  it('are labelled without trailing zeros', () => {
    expect(rateLabel(1)).toBe('1x');
    expect(rateLabel(0.25)).toBe('0.25x');
    expect(rateLabel(1.5)).toBe('1.5x');
    expect(rateLabel(2)).toBe('2x');
  });

  it('step to the neighbouring table entry', () => {
    expect(nextRate(1, 1)).toEqual({ rate: 1.25, edge: null });
    expect(nextRate(1, -1)).toEqual({ rate: 0.75, edge: null });
    expect(nextRate(1.5, 1)).toEqual({ rate: 2, edge: null });
  });

  it('clamp at both ends and name the edge', () => {
    expect(nextRate(2, 1)).toEqual({ rate: 2, edge: 'fastest' });
    expect(nextRate(0.25, -1)).toEqual({ rate: 0.25, edge: 'slowest' });
  });

  it('step from a rate the table lacks (a native control can set one) to the next entry in that direction', () => {
    expect(nextRate(1.1, 1)).toEqual({ rate: 1.25, edge: null });
    expect(nextRate(1.1, -1)).toEqual({ rate: 1, edge: null });
    expect(nextRate(3, 1)).toEqual({ rate: 2, edge: 'fastest' });
    expect(nextRate(0.1, -1)).toEqual({ rate: 0.25, edge: 'slowest' });
  });

  it('find the checked entry only for an exact rate', () => {
    expect(nearestRateIndex(1.25)).toBe(4);
    expect(nearestRateIndex(1.1)).toBe(-1);
    expect(nearestRateIndex(NaN)).toBe(-1);
  });
});
