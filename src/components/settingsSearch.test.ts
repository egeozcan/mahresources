import { describe, expect, test } from 'vitest';
import { matches, needsDetails, resultMessage, tokenize } from './settingsSearch.js';

describe('settingsSearch', () => {
  test('tokenize lower-cases, splits on whitespace and drops 1-character tokens', () => {
    expect(tokenize('  Upload  SIZE ')).toEqual(['upload', 'size']);
    expect(tokenize('a b')).toEqual([]);
    expect(tokenize('403')).toEqual(['403']);
    expect(tokenize('')).toEqual([]);
  });
  test('matches needs every token as a substring', () => {
    expect(matches(['upload', 'size'], 'max upload size bytes')).toBe(true);
    expect(matches(['upload', 'timeout'], 'max upload size bytes')).toBe(false);
    expect(matches([], 'anything')).toBe(true);
  });
  test('needsDetails is true when a token is found only outside the visible text', () => {
    expect(needsDetails(['coalesce'], 'hash similarity', 'hash similarity coalesce(p_distance)')).toBe(true);
    expect(needsDetails(['hash'], 'hash similarity', 'hash similarity coalesce')).toBe(false);
    // A word only in hidden keywords finds the row but opens nothing.
    expect(needsDetails(['forbidden'], 'remote fetch user-agent', 'user-agent the server fetches send')).toBe(false);
    expect(needsDetails([], 'x', 'x y')).toBe(false);
  });
  test('resultMessage', () => {
    expect(resultMessage({ query: '', onlyChanged: false, count: 30, opened: 0 })).toBe('');
    expect(resultMessage({ query: 'timeout', onlyChanged: false, count: 5, opened: 0 })).toBe('5 results for “timeout”');
    expect(resultMessage({ query: '403', onlyChanged: false, count: 1, opened: 1 })).toBe('1 result for “403”; details expanded in 1');
    expect(resultMessage({ query: 'xyz', onlyChanged: false, count: 0, opened: 0 })).toBe('No settings match “xyz”');
    expect(resultMessage({ query: '', onlyChanged: true, count: 0, opened: 0 })).toBe('No settings are changed from their startup default');
    expect(resultMessage({ query: '', onlyChanged: true, count: 2, opened: 0 })).toBe('2 settings changed from their startup default');
    expect(resultMessage({ query: 'upload', onlyChanged: true, count: 1, opened: 0 })).toBe('1 changed result for “upload”');
  });
});
