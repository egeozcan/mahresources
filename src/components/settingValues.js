// Formatting and input normalization for /admin/settings rows. Pure functions;
// nothing here blocks a save: the server judges every value.

const BYTE_UNITS = ['KB', 'MB', 'GB', 'TB'];
const BYTE_SUFFIX = { K: 1n << 10n, M: 1n << 20n, G: 1n << 30n, T: 1n << 40n };
const NUMBER = new Intl.NumberFormat('en-US');

function plural(n, word) {
  return `${NUMBER.format(n)} ${word}${n === 1 ? '' : 's'}`;
}

// 1024-based, like the server's K/M/G/T suffixes. May round: never sent back.
export function formatBytesHuman(n) {
  const value = Number(n);
  if (!Number.isFinite(value) || Math.abs(value) < 1024) return plural(value, 'byte');
  let scaled = value;
  let unit = -1;
  while (Math.abs(scaled) >= 1024 && unit < BYTE_UNITS.length - 1) {
    scaled /= 1024;
    unit++;
  }
  let rounded = Math.round(scaled * 10) / 10;
  // 1048575 bytes rounds to 1024 KB; step up so it reads 1 MB.
  if (Math.abs(rounded) >= 1024 && unit < BYTE_UNITS.length - 1) {
    rounded = Math.round((rounded / 1024) * 10) / 10;
    unit++;
  }
  return `${NUMBER.format(rounded)} ${BYTE_UNITS[unit]}`;
}

// What a bytes input shows: the largest exact unit ("2 GB"), else plain bytes,
// so the field always holds something that can be typed back.
export function formatBytesInput(n) {
  const value = Number(n);
  if (!Number.isFinite(value) || value === 0) return String(n ?? '');
  for (let unit = BYTE_UNITS.length - 1; unit >= 0; unit--) {
    const size = 1024 ** (unit + 1);
    if (value % size === 0) return `${value / size} ${BYTE_UNITS[unit]}`;
  }
  return String(value);
}

const BYTES_INPUT = /^\s*([+-]?\d+)\s*([KMGT])(?:i?B)?\s*$/i;

// "2GB", "2 gb", "2GiB" -> "2G", the form parseIntWithByteSuffix accepts.
export function normalizeBytesInput(text) {
  const raw = String(text ?? '');
  const match = raw.match(BYTES_INPUT);
  if (match) return match[1] + match[2].toUpperCase();
  if (/^\s*[+-]?\d+\s*$/.test(raw)) return raw.trim();
  return raw;
}

// Echo only: the byte count the server would store, or null.
export function parseBytesForEcho(text) {
  const normalized = normalizeBytesInput(text).trim();
  const match = normalized.match(/^([+-]?\d+)([KMGT])?$/);
  if (!match) return null;
  return BigInt(match[1]) * (match[2] ? BYTE_SUFFIX[match[2]] : 1n);
}

// The Go twin of this function is ShortDuration in
// server/template_handlers/template_context_providers/admin_settings_template_context.go,
// which /admin/export uses so the two pages cannot disagree (finding 104).
// Change one and change the other.
export function nanosToShort(n) {
  if (typeof n !== 'number' || n === 0) return '0s';
  const ms = Math.floor(n / 1e6);
  if (ms < 1000) return ms + 'ms';
  const s = Math.floor(ms / 1000);
  if (s < 60) return s + 's';
  const m = Math.floor(s / 60);
  if (m < 60) return m + 'm' + (s % 60 ? (s % 60) + 's' : '');
  const h = Math.floor(m / 60);
  return h + 'h' + (m % 60 ? (m % 60) + 'm' : '');
}

const DAY_NS = 24 * 3600 * 1e9;

// What a duration input shows: whole days as "7d", otherwise nanosToShort.
export function formatDurationInput(ns) {
  const value = Number(ns);
  if (value > 0 && value % DAY_NS === 0) return `${value / DAY_NS}d`;
  if (!Number.isFinite(value) || value === 0) return '0s';
  // Every non-zero unit, so the field round-trips exactly (nanosToShort drops
  // seconds under an hour count and would truncate on an unchanged Save).
  let rest = Math.abs(value);
  let out = value < 0 ? '-' : '';
  for (const [size, unit] of [[3600e9, 'h'], [60e9, 'm'], [1e9, 's'], [1e6, 'ms'], [1e3, 'us'], [1, 'ns']]) {
    const count = Math.floor(rest / size);
    if (count > 0) {
      out += count + unit;
      rest -= count * size;
    }
  }
  return out;
}

const DURATION_UNITS = { ns: 1, us: 1e3, 'µs': 1e3, 'μs': 1e3, ms: 1e6, s: 1e9, m: 60e9, h: 3600e9, d: DAY_NS };
const DURATION_INPUT = /^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:ns|us|µs|μs|ms|s|m|h|d)(?:(?:\d+(?:\.\d*)?|\.\d+)(?:ns|us|µs|μs|ms|s|m|h|d))*$/;

// "7d" -> "168h" (Go's ParseDuration has no day unit). Anything else is
// returned trimmed, or unchanged when it is not a duration at all.
export function normalizeDurationInput(text) {
  const raw = String(text ?? '');
  const trimmed = raw.trim();
  if (!DURATION_INPUT.test(trimmed)) return raw;
  return trimmed.replace(/(\d+(?:\.\d*)?|\.\d+)d/g, (_, n) => `${Math.round(Number(n) * 24 * 1e6) / 1e6}h`);
}

// Echo only: nanoseconds, or null when the text is not a duration.
export function parseDurationForEcho(text) {
  const trimmed = String(text ?? '').trim();
  if (trimmed === '0' || trimmed === '+0' || trimmed === '-0') return 0;
  if (!DURATION_INPUT.test(trimmed)) return null;
  const sign = trimmed.startsWith('-') ? -1 : 1;
  let total = 0;
  for (const [, num, unit] of trimmed.replace(/^[+-]/, '').matchAll(/(\d+(?:\.\d*)?|\.\d+)(ns|us|µs|μs|ms|s|m|h|d)/g)) {
    total += Number(num) * DURATION_UNITS[unit];
  }
  return sign * total;
}

// "1 hour 30 minutes": the two largest non-zero units.
export function humanizeDuration(ns) {
  let rest = Math.abs(Number(ns) || 0);
  if (rest === 0) return '0 seconds';
  const parts = [];
  for (const [size, word] of [[DAY_NS, 'day'], [3600e9, 'hour'], [60e9, 'minute'], [1e9, 'second'], [1e6, 'millisecond']]) {
    const count = Math.floor(rest / size);
    if (count > 0) {
      parts.push(plural(count, word));
      rest -= count * size;
    }
    if (parts.length === 2) break;
  }
  if (parts.length === 0) return `${rest} nanoseconds`;
  return (Number(ns) < 0 ? '-' : '') + parts.join(' ');
}

export function formatRelativeTime(date, now = new Date()) {
  const seconds = Math.round((new Date(date).getTime() - now.getTime()) / 1000);
  const rtf = new Intl.RelativeTimeFormat('en', { numeric: 'auto' });
  const abs = Math.abs(seconds);
  if (abs < 45) return rtf.format(0, 'second');
  if (abs < 3600) return rtf.format(Math.round(seconds / 60), 'minute');
  if (abs < 86400) return rtf.format(Math.round(seconds / 3600), 'hour');
  return rtf.format(Math.round(seconds / 86400), 'day');
}

function kindOf(row) {
  if (row.format === 'bytes' || row.format === 'flag') return row.format;
  if (row.type === 'duration') return 'duration';
  if (row.type === 'string') return 'string';
  return 'count';
}

// One value as a person reads it: "1 GB", "7 days", "On", "4 files at once".
export function displayValue(row, value) {
  const kind = kindOf(row);
  if (kind === 'string') {
    if (value === '' || value == null) return row.emptyMeans ? `empty, so ${row.emptyMeans}` : 'empty';
    return String(value);
  }
  if (value == null) return '';
  const n = Number(value);
  if (kind === 'flag') return n ? 'On' : 'Off';
  if (n === 0 && row.zeroMeans) return row.zeroMeans;
  if (kind === 'bytes') return formatBytesHuman(n);
  if (kind === 'duration') return humanizeDuration(n);
  return row.unit ? `${NUMBER.format(n)} ${row.unit}` : NUMBER.format(n);
}

// The allowed range in human units, or '' when there is nothing to say.
export function describeBounds(row) {
  const kind = kindOf(row);
  if (kind === 'flag' || kind === 'string' || row.minNumeric == null || row.maxNumeric == null) return '';
  if (row.rangeText) return row.rangeText;
  const one = (v) => (kind === 'bytes' ? formatBytesHuman(v) : kind === 'duration' ? humanizeDuration(v) : NUMBER.format(v));
  const unit = kind === 'count' && row.unit ? ` ${row.unit}` : '';
  const range = `${one(row.minNumeric)} to ${one(row.maxNumeric)}${unit}`;
  if (!row.zeroMeans) return range;
  return Number(row.minNumeric) > 0 ? `${range}, or 0 for ${row.zeroMeans}` : `${range} (0 = ${row.zeroMeans})`;
}
