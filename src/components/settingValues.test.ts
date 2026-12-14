import { describe, expect, test } from 'vitest';
import {
  describeBounds, displayValue, formatBytesHuman, formatBytesInput, formatDurationInput, formatRelativeTime,
  humanizeDuration, nanosToShort, normalizeBytesInput, normalizeDurationInput, parseBytesForEcho, parseDurationForEcho,
} from './settingValues.js';

const S = 1e9;
const H = 3600 * S;

describe('bytes', () => {
  test('formatBytesHuman uses 1024-based units and may round', () => {
    expect(formatBytesHuman(0)).toBe('0 bytes');
    expect(formatBytesHuman(512)).toBe('512 bytes');
    expect(formatBytesHuman(1024)).toBe('1 KB');
    expect(formatBytesHuman(1.5 * 1024 * 1024)).toBe('1.5 MB');
    expect(formatBytesHuman(2 ** 30)).toBe('1 GB');
    expect(formatBytesHuman(2 ** 40)).toBe('1 TB');
    expect(formatBytesHuman(1048575)).toBe('1 MB');
  });
  test('formatBytesInput shows only exact, re-typable forms', () => {
    expect(formatBytesInput(2 * 2 ** 30)).toBe('2 GB');
    expect(formatBytesInput(512 * 2 ** 20)).toBe('512 MB');
    expect(formatBytesInput(1.5 * 2 ** 20)).toBe('1536 KB');
    expect(formatBytesInput(1000)).toBe('1000');
    expect(formatBytesInput(0)).toBe('0');
  });
  test('normalizeBytesInput turns people-style sizes into server suffixes', () => {
    expect(normalizeBytesInput('2GB')).toBe('2G');
    expect(normalizeBytesInput(' 2 gb ')).toBe('2G');
    expect(normalizeBytesInput('2GiB')).toBe('2G');
    expect(normalizeBytesInput('512m')).toBe('512M');
    expect(normalizeBytesInput(' 1048576 ')).toBe('1048576');
    expect(normalizeBytesInput('1.5GB')).toBe('1.5GB');
    expect(normalizeBytesInput('lots')).toBe('lots');
  });
  test('parseBytesForEcho reads what the server would accept', () => {
    expect(parseBytesForEcho('2G')).toBe(2n * 2n ** 30n);
    expect(parseBytesForEcho('2 GB')).toBe(2n * 2n ** 30n);
    expect(parseBytesForEcho('9999999999T')).toBe(9999999999n * 2n ** 40n);
    expect(parseBytesForEcho('1.5GB')).toBeNull();
    expect(parseBytesForEcho('')).toBeNull();
  });
});

describe('durations', () => {
  test('nanosToShort matches the Go ShortDuration rules', () => {
    expect(nanosToShort(0)).toBe('0s');
    expect(nanosToShort(500e6)).toBe('500ms');
    expect(nanosToShort(90 * S)).toBe('1m30s');
    expect(nanosToShort(24 * H)).toBe('24h');
    expect(nanosToShort(1.5 * H)).toBe('1h30m');
  });
  test('formatDurationInput writes whole days with d', () => {
    expect(formatDurationInput(7 * 24 * H)).toBe('7d');
    expect(formatDurationInput(24 * H)).toBe('1d');
    expect(formatDurationInput(36 * H)).toBe('36h');
    expect(formatDurationInput(30 * S)).toBe('30s');
    // Exact, so an unchanged Save never truncates the stored value.
    expect(formatDurationInput(3630 * S)).toBe('1h30s');
    expect(formatDurationInput(1500.5e6)).toBe('1s500ms500us');
  });
  test('normalizeDurationInput expands days into hours', () => {
    expect(normalizeDurationInput('7d')).toBe('168h');
    expect(normalizeDurationInput(' 1d12h ')).toBe('24h12h');
    expect(normalizeDurationInput('1.5d')).toBe('36h');
    expect(normalizeDurationInput('.5d')).toBe('12h');
    expect(normalizeDurationInput('5m')).toBe('5m');
    expect(normalizeDurationInput('5 minutes')).toBe('5 minutes');
  });
  test('parseDurationForEcho follows the Go grammar plus d', () => {
    expect(parseDurationForEcho('1h30m')).toBe(1.5 * H);
    expect(parseDurationForEcho('7d')).toBe(7 * 24 * H);
    expect(parseDurationForEcho('1.5s')).toBe(1.5 * S);
    expect(parseDurationForEcho('100ms')).toBe(100e6);
    expect(parseDurationForEcho('0')).toBe(0);
    expect(parseDurationForEcho('5 minutes')).toBeNull();
    expect(parseDurationForEcho('')).toBeNull();
  });
  test('humanizeDuration names up to two units', () => {
    expect(humanizeDuration(0)).toBe('0 seconds');
    expect(humanizeDuration(7 * 24 * H)).toBe('7 days');
    expect(humanizeDuration(1.5 * H)).toBe('1 hour 30 minutes');
    expect(humanizeDuration(S)).toBe('1 second');
    expect(humanizeDuration(100e6)).toBe('100 milliseconds');
  });
});

describe('relative time', () => {
  test('formatRelativeTime', () => {
    const now = new Date('2026-12-14T12:00:00Z');
    expect(formatRelativeTime(new Date('2026-12-14T11:57:00Z'), now)).toBe('3 minutes ago');
    expect(formatRelativeTime(new Date('2026-12-12T12:00:00Z'), now)).toBe('2 days ago');
    expect(formatRelativeTime(new Date('2026-12-14T11:59:58Z'), now)).toBe('now');
  });
});

describe('display and bounds', () => {
  const upload = { type: 'int64', format: 'bytes', minNumeric: 1024, maxNumeric: 2 ** 40, allowZero: true, zeroMeans: 'unlimited', unit: '' };
  test('displayValue', () => {
    expect(displayValue(upload, 2 ** 30)).toBe('1 GB');
    expect(displayValue(upload, 0)).toBe('unlimited');
    expect(displayValue({ type: 'int', format: 'flag' }, 1)).toBe('On');
    expect(displayValue({ type: 'int', format: 'flag' }, 0)).toBe('Off');
    expect(displayValue({ type: 'duration' }, 7 * 24 * H)).toBe('7 days');
    expect(displayValue({ type: 'int', unit: 'files at once' }, 4)).toBe('4 files at once');
    expect(displayValue({ type: 'int', unit: 'rows' }, 100000)).toBe('100,000 rows');
    expect(displayValue({ type: 'string', emptyMeans: 'a browser-like default' }, '')).toBe('empty, so a browser-like default');
    expect(displayValue({ type: 'string' }, '')).toBe('empty');
  });
  test('describeBounds', () => {
    expect(describeBounds(upload)).toBe('1 KB to 1 TB, or 0 for unlimited');
    expect(describeBounds({ type: 'duration', minNumeric: S, maxNumeric: 600 * S })).toBe('1 second to 10 minutes');
    expect(describeBounds({ type: 'int', unit: 'files at once', minNumeric: 1, maxNumeric: 16 })).toBe('1 to 16 files at once');
    expect(describeBounds({ type: 'uint64', unit: 'bits', minNumeric: 0, maxNumeric: 64, allowZero: true, zeroMeans: 'off' })).toBe('0 to 64 bits (0 = off)');
    expect(describeBounds({ type: 'int', format: 'flag', minNumeric: 0, maxNumeric: 1 })).toBe('');
    expect(describeBounds({ type: 'string' })).toBe('');
  });
});
