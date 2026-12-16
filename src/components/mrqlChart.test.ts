// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import {
  buildChartModel,
  chartDecision,
  fillDatePeriods,
  formatBytesCompact,
  niceTicks,
  renderChartSVG,
  thinIndices,
  queryHasHaving,
} from './mrqlChart.js';

const MB = 1048576;

const countCol = { name: 'count', role: 'aggregate', kind: 'number', measure: 'count' };
const histInfo = [
  { name: 'bin_fileSize', role: 'key', kind: 'bin', field: 'fileSize', unit: 'bytes', binWidth: 5 * MB, binDecimals: 0 },
  countCol,
];
const monthInfo = [
  { name: 'created.month', role: 'key', kind: 'date', field: 'created', period: 'month' },
  countCol,
];

// The two success-sign fixtures of the plan: files of 1, 4, 6 and 12 MB, and
// rows created 2026-01-15, 2026-01-20 and 2026-03-02.
const histogram = {
  mode: 'aggregated',
  columnInfo: histInfo,
  rows: [
    { bin_fileSize: 0, count: 2 },
    { bin_fileSize: 5 * MB, count: 1 },
    { bin_fileSize: 10 * MB, count: 1 },
  ],
};
const monthly = {
  mode: 'aggregated',
  columnInfo: monthInfo,
  rows: [
    { 'created.month': '2026-01', count: 2 },
    { 'created.month': '2026-03', count: 1 },
  ],
};

describe('formatBytesCompact', () => {
  it.each([
    [0, '0 B'],
    [0.15, '0.15 B'],
    [512, '512 B'],
    [1023, '1023 B'],
    [1024, '1 KB'],
    [1536, '1.5 KB'],
    [MB, '1 MB'],
    [5 * MB, '5 MB'],
    [1.5 * MB, '1.5 MB'],
    [2 ** 30, '1 GB'],
    [-MB, '-1 MB'],
  ])('%d -> %s', (n, text) => {
    expect(formatBytesCompact(n)).toBe(text);
  });

  it('prints round edges where the Go filter prints 5.0 MB and 1024.0 KB', () => {
    // humanReadableSize uses strict > thresholds, so exactly 1 MiB is 1024.0 KB there.
    expect(formatBytesCompact(MB)).not.toBe('1024.0 KB');
    expect(formatBytesCompact(5 * MB)).not.toBe('5.0 MB');
  });
});

describe('niceTicks', () => {
  it('uses integer steps for a count axis', () => {
    expect(niceTicks(2, true)).toEqual([0, 1, 2]);
    expect(niceTicks(1, true)).toEqual([0, 1]);
    expect(niceTicks(0, true)).toEqual([0, 1]);
    expect(niceTicks(5, true)).toEqual([0, 2, 4, 6]);
  });

  it('never steps by 0.5 on a count axis', () => {
    for (const max of [1, 2, 3, 7, 13, 99, 340]) {
      for (const t of niceTicks(max, true)) expect(Number.isInteger(t)).toBe(true);
    }
  });

  it('takes 1-2-5 steps and always covers the maximum', () => {
    expect(niceTicks(340, true)).toEqual([0, 100, 200, 300, 400]);
    expect(niceTicks(0.8, false)).toEqual([0, 0.2, 0.4, 0.6, 0.8]);
    for (const max of [0.3, 7, 12.5, 999, 123456]) {
      const t = niceTicks(max, false);
      expect(t[0]).toBe(0);
      expect(t[t.length - 1]).toBeGreaterThanOrEqual(max);
      expect(t.length).toBeGreaterThanOrEqual(3);
      expect(t.length).toBeLessThanOrEqual(7);
    }
  });

  it('includes zero and extends below it for negative values', () => {
    const t = niceTicks(10, false, -30);
    expect(t).toContain(0);
    expect(t[0]).toBeLessThanOrEqual(-30);
    expect(t[t.length - 1]).toBeGreaterThanOrEqual(10);
  });
});

describe('fillDatePeriods', () => {
  it('fills missing months, across a year boundary', () => {
    expect(fillDatePeriods(['2025-11', '2026-02'], 'month')).toEqual(['2025-11', '2025-12', '2026-01', '2026-02']);
  });
  it('fills years', () => {
    expect(fillDatePeriods(['2023', '2026'], 'year')).toEqual(['2023', '2024', '2025', '2026']);
  });
  it('fills days across a month boundary and a leap day', () => {
    expect(fillDatePeriods(['2024-02-28', '2024-03-02'], 'day')).toEqual(['2024-02-28', '2024-02-29', '2024-03-01', '2024-03-02']);
  });
  it('steps weeks by seven days from the Monday label, across a year boundary', () => {
    expect(fillDatePeriods(['2025-12-22', '2026-01-12'], 'week')).toEqual(['2025-12-22', '2025-12-29', '2026-01-05', '2026-01-12']);
  });
  it('returns null when a key does not parse, so the caller plots the rows as returned', () => {
    expect(fillDatePeriods(['2026-01', 'nope'], 'month')).toBeNull();
  });
  it('refuses to fill past 500 slots', () => {
    expect(fillDatePeriods(['1900-01', '2026-01'], 'month')).toBeNull();
    expect(fillDatePeriods(['1900-01-01', '1900-01-01'], 'day')).toEqual(['1900-01-01']);
  });
});

describe('buildChartModel: the two success-sign charts', () => {
  it('builds the fileSize histogram with exact labels, titles and caption', () => {
    const m = buildChartModel(histogram);
    expect(m.type).toBe('histogram');
    expect(m.points.map(p => p.label)).toEqual(['0 B–5 MB', '5 MB–10 MB', '10 MB–15 MB']);
    expect(m.points.map(p => p.value)).toEqual([2, 1, 1]);
    expect(m.keyTitle).toBe('fileSize (5 MB bins)');
    expect(m.valueTitle).toBe('count');
    expect(m.ticks).toEqual([0, 1, 2]);
    expect(m.caption).toBe('Histogram of count by fileSize (5 MB bins): 3 bins, highest 2 at 0 B–5 MB');
    expect(m.notes).toEqual([]);
  });

  it('builds the monthly series with the gap month filled with 0', () => {
    const m = buildChartModel(monthly);
    expect(m.type).toBe('timeseries');
    expect(m.points.map(p => p.label)).toEqual(['Jan 2026', 'Feb 2026', 'Mar 2026']);
    expect(m.points.map(p => p.value)).toEqual([2, 0, 1]);
    expect(m.keyTitle).toBe('created (month)');
    expect(m.caption).toBe('Time series of count by created (month): 3 months, highest 2 at Jan 2026');
  });

  it('sorts unordered date rows chronologically', () => {
    const m = buildChartModel({ ...monthly, rows: [...monthly.rows].reverse() });
    expect(m.points.map(p => p.label)).toEqual(['Jan 2026', 'Feb 2026', 'Mar 2026']);
  });
});

describe('buildChartModel: histogram bins', () => {
  it('keeps neighbouring byte ranges distinct above a larger unit boundary', () => {
    const rows = [1025, 1030].map(mb => ({ bin_fileSize: mb * MB, count: 1 }));
    const m = buildChartModel({ ...histogram, rows });
    expect(m.points.map(p => p.label)).toEqual(['1025 MB–1030 MB', '1030 MB–1035 MB']);
  });

  it('distinguishes tiny nonzero shares from zero on inspection and the axis', () => {
    const columnInfo = [histInfo[0], { ...countCol, measure: 'percent_if', unit: 'percent' }];
    const rows = [{ bin_fileSize: 0, count: 0 }, { bin_fileSize: 5 * MB, count: 0.000099 }];
    const m = buildChartModel({ columnInfo, rows });
    expect(m.points.map(p => p.valueText)).toEqual(['0%', '0.000099%']);
    expect(new Set(m.ticks.map(m.fmtVal)).size).toBe(m.ticks.length);
  });

  it('fills missing bins with zero for a count measure', () => {
    const m = buildChartModel({ ...histogram, rows: [{ bin_fileSize: 0, count: 2 }, { bin_fileSize: 15 * MB, count: 1 }] });
    expect(m.points.map(p => p.value)).toEqual([2, 0, 0, 1]);
  });

  it('leaves missing bins blank for a value measure, since no rows is not zero', () => {
    const info = [histInfo[0], { name: 'avg_height', role: 'aggregate', kind: 'number', measure: 'value' }];
    const m = buildChartModel({ mode: 'aggregated', columnInfo: info, rows: [{ bin_fileSize: 0, avg_height: 10 }, { bin_fileSize: 10 * MB, avg_height: 30 }] });
    expect(m.points.map(p => p.value)).toEqual([10, null, 30]);
  });

  it('leaves missing bins blank for PERCENT_IF: an absent bin has no rows, so its share is undefined', () => {
    const info = [histInfo[0], { name: 'png_pct', role: 'aggregate', kind: 'number', measure: 'percent_if', unit: 'percent' }];
    const m = buildChartModel({ mode: 'aggregated', columnInfo: info, rows: [{ bin_fileSize: 0, png_pct: 50 }, { bin_fileSize: 10 * MB, png_pct: 20 }] });
    expect(m.points.map(p => p.value)).toEqual([50, null, 20]);
  });

  it('fills missing bins with zero for PERCENT() and PERCENT(field), a share of the whole', () => {
    const info = [histInfo[0], { name: 'percent', role: 'aggregate', kind: 'number', measure: 'percent', unit: 'percent' }];
    const m = buildChartModel({ mode: 'aggregated', columnInfo: info, rows: [{ bin_fileSize: 0, percent: 50 }, { bin_fileSize: 10 * MB, percent: 50 }] });
    expect(m.points.map(p => p.value)).toEqual([50, 0, 50]);
  });

  it('leaves missing bins blank when HAVING removed them, and says so', () => {
    const m = buildChartModel({ ...histogram, rows: [{ bin_fileSize: 0, count: 2 }, { bin_fileSize: 10 * MB, count: 1 }] }, undefined, { hasHaving: true });
    expect(m.points.map(p => p.value)).toEqual([2, null, 1]);
    expect(m.notes).toContain('Bins removed by HAVING are left blank.');
  });

  it('leaves missing bins blank when the response was truncated', () => {
    const m = buildChartModel({ ...histogram, truncated: true, rows: [{ bin_fileSize: 0, count: 2 }, { bin_fileSize: 10 * MB, count: 1 }] });
    expect(m.points.map(p => p.value)).toEqual([2, null, 1]);
    expect(m.notes[0]).toBe('Showing the first 2 rows; more exist. Raise LIMIT to include them.');
  });

  it('labels non-byte bins with binDecimals', () => {
    const info = [{ name: 'bin_rating', role: 'key', kind: 'bin', field: 'meta.rating', binWidth: 0.1, binDecimals: 1 }, countCol];
    const m = buildChartModel({ mode: 'aggregated', columnInfo: info, rows: [{ bin_rating: 0.3, count: 1 }, { bin_rating: 0.5, count: 4 }] });
    expect(m.points.map(p => p.label)).toEqual(['0.3–0.4', '0.4–0.5', '0.5–0.6']);
    expect(m.keyTitle).toBe('meta.rating (0.1 bins)');
  });

  it('leaves a NULL bin off the axis and reports it', () => {
    const m = buildChartModel({ ...histogram, rows: [...histogram.rows, { bin_fileSize: null, count: 7 }] });
    expect(m.points).toHaveLength(3);
    expect(m.notes).toContain('1 bucket with no value (count 7) is in the table');
  });

  it('builds 500 bins', () => {
    const rows = Array.from({ length: 500 }, (_, i) => ({ bin_fileSize: i * 5 * MB, count: i + 1 }));
    const m = buildChartModel({ ...histogram, rows });
    expect(m.points).toHaveLength(500);
    expect(m.points[499].label).toBe('2495 MB–2500 MB');
  });

  it('plots only the returned bins and says so when the span exceeds 500 slots', () => {
    const m = buildChartModel({ ...histogram, rows: [{ bin_fileSize: 0, count: 1 }, { bin_fileSize: 600 * 5 * MB, count: 1 }] });
    expect(m.points).toHaveLength(2);
    expect(m.notes.some(n => n.includes('500'))).toBe(true);
  });
});

describe('buildChartModel: time series', () => {
  it('does not fill an undefined percentage or report a null bucket as zero', () => {
    const columnInfo = [monthInfo[0], { ...countCol, name: 'share', measure: 'percent', unit: 'percent' }];
    const rows = ['2026-01', '2026-03', null].map(month => ({ 'created.month': month, share: null }));
    const m = buildChartModel({ columnInfo, rows });
    expect(m.points.map(p => p.value)).toEqual([null, null, null]);
    expect(m.notes.join(' ')).toContain('no data');
    expect(m.notes.join(' ')).not.toContain('0%');
  });

  it('leaves missing periods blank for PERCENT_IF', () => {
    const info = [monthInfo[0], { name: 'png_pct', role: 'aggregate', kind: 'number', measure: 'percent_if', unit: 'percent' }];
    const m = buildChartModel({ mode: 'aggregated', columnInfo: info, rows: [{ 'created.month': '2026-01', png_pct: 10 }, { 'created.month': '2026-03', png_pct: 30 }] });
    expect(m.points.map(p => p.value)).toEqual([10, null, 30]);
  });

  it('leaves gaps for a value measure and under HAVING', () => {
    const info = [monthInfo[0], { name: 'avg_width', role: 'aggregate', kind: 'number', measure: 'value' }];
    const m = buildChartModel({ mode: 'aggregated', columnInfo: info, rows: [{ 'created.month': '2026-01', avg_width: 5 }, { 'created.month': '2026-03', avg_width: 7 }] });
    expect(m.points.map(p => p.value)).toEqual([5, null, 7]);
    const h = buildChartModel(monthly, undefined, { hasHaving: true });
    expect(h.points.map(p => p.value)).toEqual([2, null, 1]);
    expect(h.notes).toContain('Periods removed by HAVING are left blank.');
  });

  it('tells a truncated date query to add ORDER BY', () => {
    const m = buildChartModel({ ...monthly, truncated: true });
    expect(m.notes[0]).toContain('Showing the first 2 rows; more exist. Raise LIMIT to include them.');
    expect(m.notes[0]).toContain('ORDER BY created.month');
  });

  it('labels years and days as returned and months as "Mon YYYY"', () => {
    const y = buildChartModel({ mode: 'aggregated', columnInfo: [{ ...monthInfo[0], name: 'created.year', period: 'year' }, countCol], rows: [{ 'created.year': '2024', count: 1 }, { 'created.year': '2026', count: 3 }] });
    expect(y.points.map(p => p.label)).toEqual(['2024', '2025', '2026']);
    expect(y.caption).toBe('Time series of count by created (year): 3 years, highest 3 at 2026');
    const d = buildChartModel({ mode: 'aggregated', columnInfo: [{ ...monthInfo[0], name: 'created.day', period: 'day' }, countCol], rows: [{ 'created.day': '2026-01-01', count: 1 }] });
    expect(d.points.map(p => p.label)).toEqual(['2026-01-01']);
    expect(d.caption).toBe('Time series of count by created (day): 1 day, highest 1 at 2026-01-01');
  });

  it('reports a NULL month instead of plotting it', () => {
    const m = buildChartModel({ ...monthly, rows: [...monthly.rows, { 'created.month': null, count: 4 }] });
    expect(m.points).toHaveLength(3);
    expect(m.notes).toContain('1 bucket with no value (count 4) is in the table');
  });
});

describe('buildChartModel: category bars', () => {
  const info = (extra = {}) => [{ name: 'noteType', role: 'key', kind: 'category', field: 'noteType', ...extra }, countCol];

  it('uses taxonomy labels instead of IDs, and #id for a missing one', () => {
    const m = buildChartModel({
      mode: 'aggregated',
      columnInfo: info({ labels: { 3: 'Photo', 5: 'Meeting' } }),
      rows: [{ noteType: 3, count: 4 }, { noteType: 5, count: 2 }, { noteType: 9, count: 1 }],
    });
    expect(m.type).toBe('bars');
    expect(m.points.map(p => p.label)).toEqual(['Photo (#3)', 'Meeting (#5)', '#9']);
    expect(m.caption).toBe('Bar chart of count by noteType: 3 categories, highest 4 at Photo (#3)');
  });

  it('keeps result order and shows text keys as they are', () => {
    const m = buildChartModel({
      mode: 'aggregated',
      columnInfo: [{ name: 'contentType', role: 'key', kind: 'category', field: 'contentType' }, countCol],
      rows: [{ contentType: 'image/png', count: 1 }, { contentType: 'text/plain', count: 9 }],
    });
    expect(m.points.map(p => p.label)).toEqual(['image/png', 'text/plain']);
  });

  it('draws a NULL key as an (null) bar in place', () => {
    const m = buildChartModel({
      mode: 'aggregated',
      columnInfo: [{ name: 'contentType', role: 'key', kind: 'category', field: 'contentType' }, countCol],
      rows: [{ contentType: 'a', count: 1 }, { contentType: null, count: 2 }],
    });
    expect(m.points.map(p => p.label)).toEqual(['a', '(null)']);
  });

  it('shows the first 50 categories with a Showing 50 of N note', () => {
    const rows = Array.from({ length: 73 }, (_, i) => ({ contentType: `t${i}`, count: 100 - i }));
    const m = buildChartModel({ mode: 'aggregated', columnInfo: [{ name: 'contentType', role: 'key', kind: 'category', field: 'contentType' }, countCol], rows });
    expect(m.points).toHaveLength(50);
    expect(m.notes).toContain('Showing 50 of 73.');
  });

  it('skips NULL measure values as gaps instead of drawing 0', () => {
    const m = buildChartModel({
      mode: 'aggregated',
      columnInfo: [{ name: 'contentType', role: 'key', kind: 'category', field: 'contentType' }, { name: 'avg_width', role: 'aggregate', kind: 'number', measure: 'value' }],
      rows: [{ contentType: 'a', avg_width: 3 }, { contentType: 'b', avg_width: null }],
    });
    expect(m.points.map(p => p.value)).toEqual([3, null]);
  });
});

describe('buildChartModel: measures and formatting', () => {
  const info = [
    { name: 'contentType', role: 'key', kind: 'category', field: 'contentType' },
    countCol,
    { name: 'median_fileSize', role: 'aggregate', kind: 'number', measure: 'value', unit: 'bytes', field: 'fileSize' },
    { name: 'png_pct', role: 'aggregate', kind: 'number', measure: 'percent_if', unit: 'percent', label: 'contentType = "image/png"' },
    { name: 'min_created', role: 'aggregate', kind: 'datetime', measure: 'value', field: 'created' },
  ];
  const rows = [{ contentType: 'a', count: 3, median_fileSize: 1.5 * MB, png_pct: 12.5, min_created: '2026-01-02T03:04:00Z' }];
  const res = { mode: 'aggregated', columnInfo: info, rows };

  it('defaults to the first numeric aggregate and lists the numeric ones', () => {
    const m = buildChartModel(res);
    expect(m.measure).toBe('count');
    expect(m.measures).toEqual(['count', 'median_fileSize', 'png_pct']);
  });

  it('formats bytes, percent and plain numbers by unit', () => {
    const b = buildChartModel(res, 'median_fileSize');
    expect(b.valueTitle).toBe('median_fileSize (bytes)');
    expect(b.points[0].valueText).toBe('1.5 MB');
    const p = buildChartModel(res, 'png_pct');
    expect(p.points[0].valueText).toBe('12.5%');
    const c = buildChartModel({ ...res, rows: [{ ...rows[0], count: 1234.56789 }] });
    expect(c.points[0].valueText).toBe('1,234.568');
  });

  it('only integer-ticks a count measure', () => {
    expect(buildChartModel(res).ticks.every(Number.isInteger)).toBe(true);
  });

  it('shows the condition behind a PERCENT_IF alias in the value title', () => {
    expect(buildChartModel(res, 'png_pct').caption).toContain('contentType = "image/png"');
    expect(buildChartModel(res, 'png_pct').valueTitle).toBe('png_pct (contentType = "image/png")');
  });

  it('falls back to the first measure for an unknown name', () => {
    expect(buildChartModel(res, 'nope').measure).toBe('count');
  });

  it('makes a negative value extend below the zero baseline', () => {
    const m = buildChartModel({ mode: 'aggregated', columnInfo: [info[0], { name: 'sum_x', role: 'aggregate', kind: 'number', measure: 'value' }], rows: [{ contentType: 'a', sum_x: -5 }, { contentType: 'b', sum_x: 10 }] });
    expect(m.ticks[0]).toBeLessThan(0);
    expect(m.ticks).toContain(0);
  });

  it('coerces numeric strings from the server', () => {
    const m = buildChartModel({ ...res, rows: [{ ...rows[0], count: '7' }] });
    expect(m.points[0].value).toBe(7);
  });
});

describe('chartDecision: which chart, from columnInfo alone', () => {
  const key = (kind: string, extra = {}) => ({ name: 'k' + kind, role: 'key', kind, field: 'f', ...extra });
  const rowsFor = (info: any[]) => ({ mode: 'aggregated', columnInfo: info, rows: [{}] });

  it.each([
    ['date', { period: 'month' }, 'timeseries'],
    ['bin', { binWidth: 1, binDecimals: 0 }, 'histogram'],
    ['category', {}, 'bars'],
    ['text', {}, 'bars'],
    ['number', {}, 'bars'],
  ])('one %s key -> %s', (kind, extra, type) => {
    expect(chartDecision([key(kind, extra), countCol]).type).toBe(type);
  });

  it('draws nothing, and says nothing, for a summary', () => {
    const d = chartDecision([countCol]);
    expect(d).toEqual({ type: 'none', reason: 'summary', message: '' });
    expect(buildChartModel(rowsFor([countCol])).type).toBe('none');
  });

  it('says why a result with two or more keys has no chart', () => {
    const d2 = chartDecision([key('category'), { ...key('date', { period: 'year' }), name: 'k2' }, countCol]);
    expect(d2.type).toBe('none');
    expect(d2.reason).toBe('multi-key');
    expect(d2.message).toBe('Charts show results grouped by one key; this result has 2. The table below has every row.');
    const d3 = chartDecision([key('category'), { ...key('text'), name: 'k2' }, { ...key('text'), name: 'k3' }, countCol]);
    expect(d3.message).toContain('this result has 3.');
  });

  it('says so when no aggregate is numeric', () => {
    const d = chartDecision([key('category'), { name: 'min_created', role: 'aggregate', kind: 'datetime', measure: 'value' }]);
    expect(d.type).toBe('none');
    expect(d.reason).toBe('no-measure');
    expect(d.message).toMatch(/numeric/);
  });

  it('draws nothing when columnInfo is absent (an older response)', () => {
    expect(buildChartModel({ mode: 'aggregated', rows: [{ a: 1 }] }).type).toBe('none');
  });
});

describe('thinIndices', () => {
  it('keeps every label that fits', () => {
    expect(thinIndices(3, 270, 90)).toEqual([0, 1, 2]);
  });
  it('always keeps the first and last, evenly spaced, with no two closer than the spacing', () => {
    const idx = thinIndices(60, 700, 80);
    expect(idx[0]).toBe(0);
    expect(idx[idx.length - 1]).toBe(59);
    const band = 700 / 60;
    for (let i = 1; i < idx.length; i++) expect((idx[i] - idx[i - 1]) * band).toBeGreaterThanOrEqual(80);
    expect(idx.length).toBeLessThanOrEqual(12);
  });
  it('keeps the first and last even at a tiny width', () => {
    expect(thinIndices(10, 40, 80)).toEqual([0, 9]);
  });
  it('handles one slot', () => {
    expect(thinIndices(1, 100, 80)).toEqual([0]);
  });
});

describe('renderChartSVG', () => {
  const draw = (model: any, active = -1, opts = {}) => {
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    renderChartSVG(svg, model, active, opts);
    return svg;
  };
  const texts = (svg: Element, cls: string) => [...svg.querySelectorAll('text.' + cls)].map(t => t.textContent);

  it('draws one rect per bin, the x labels, and both axis titles', () => {
    const svg = draw(buildChartModel(histogram));
    expect(svg.querySelectorAll('rect')).toHaveLength(3);
    expect(texts(svg, 'mrql-chart__key-label')).toEqual(['0 B–5 MB', '5 MB–10 MB', '10 MB–15 MB']);
    expect(texts(svg, 'mrql-chart__tick')).toEqual(['0', '1', '2']);
    expect(texts(svg, 'mrql-chart__axis-title')).toEqual(['fileSize (5 MB bins)', 'count']);
  });

  it('bar heights are in the ratio 2:1:1', () => {
    const rects = [...draw(buildChartModel(histogram)).querySelectorAll('rect')];
    const h = rects.map(r => Number(r.getAttribute('height')));
    expect(h[0] / h[1]).toBeCloseTo(2, 5);
    expect(h[1]).toBeCloseTo(h[2], 5);
  });

  it('draws the month series as a polyline with a dot per month, and labels the gap month', () => {
    const svg = draw(buildChartModel(monthly));
    expect(svg.querySelectorAll('circle')).toHaveLength(3);
    expect(svg.querySelectorAll('polyline')).toHaveLength(1);
    expect(texts(svg, 'mrql-chart__key-label')).toEqual(['Jan 2026', 'Feb 2026', 'Mar 2026']);
  });

  it('breaks the line at a gap', () => {
    const info = [monthInfo[0], { name: 'avg_width', role: 'aggregate', kind: 'number', measure: 'value' }];
    const svg = draw(buildChartModel({ mode: 'aggregated', columnInfo: info, rows: [{ 'created.month': '2026-01', avg_width: 5 }, { 'created.month': '2026-03', avg_width: 7 }] }));
    expect(svg.querySelectorAll('circle')).toHaveLength(2);
    expect(svg.querySelectorAll('polyline')).toHaveLength(0);
  });

  it('marks the active datum', () => {
    const svg = draw(buildChartModel(histogram), 1);
    const active = svg.querySelectorAll('.mrql-chart__bar--active');
    expect(active).toHaveLength(1);
    expect(active[0].getAttribute('data-index')).toBe('1');
    expect(draw(buildChartModel(monthly), 2).querySelectorAll('circle.mrql-chart__dot--active')).toHaveLength(1);
  });

  it('draws horizontal bars with truncated labels and a value axis at the bottom', () => {
    const long = 'a very long category label that must not run off the card';
    const m = buildChartModel({ mode: 'aggregated', columnInfo: [{ name: 'contentType', role: 'key', kind: 'category', field: 'contentType' }, countCol], rows: [{ contentType: long, count: 5 }, { contentType: 'b', count: 1 }] });
    const svg = draw(m, -1, { width: 343 });
    expect(svg.querySelectorAll('rect')).toHaveLength(2);
    const labels = texts(svg, 'mrql-chart__key-label');
    expect(labels[0]!.endsWith('…')).toBe(true);
    expect(labels[0]!.length).toBeLessThan(long.length);
    expect(labels[1]).toBe('b');
    expect(Number(svg.getAttribute('viewBox')!.split(' ')[2])).toBe(343);
  });

  it('keeps byte ticks apart and omits titles that cannot fit a short axis', () => {
    const key = 'meta.a_really_long_grouping_field';
    const columnInfo = [{ role: 'key', name: key }, { ...countCol, measure: 'value', unit: 'bytes' }];
    const svg = draw(buildChartModel({ columnInfo, rows: [{ [key]: 'a very long category', count: 15 * MB }] }), -1, { width: 240 });
    expect(texts(svg, 'mrql-chart__axis-title')).not.toContain(key);
    const x = [...svg.querySelectorAll('text.mrql-chart__tick')].map(t => Number(t.getAttribute('x')));
    expect(x.length).toBeGreaterThanOrEqual(2);
    expect(x.slice(1).every((v, i) => v - x[i] >= 45)).toBe(true);
  });

  it.each([2, 7, 20])('keeps both ends of a narrow %i-bin histogram legible', n => {
    const rows = Array.from({ length: n }, (_, i) => ({ bin_fileSize: (1025 + i * 5) * MB, count: 1 }));
    const svg = draw(buildChartModel({ ...histogram, rows }), -1, { width: 240 });
    const labels = [...svg.querySelectorAll('text.mrql-chart__key-label')];
    expect(labels.length).toBeGreaterThanOrEqual(2);
    const x = labels.map(el => Number(el.getAttribute('x')));
    expect(x.slice(1).every((v, i) => v - x[i] >= 100)).toBe(true);
    const last = svg.querySelectorAll('rect')[n - 1];
    expect(x.at(-1)).toBeGreaterThanOrEqual(Number(last.getAttribute('x')));
  });

  it('renders 500 bins as 500 rects, labels only the thinned ones, and widens the canvas', () => {
    const rows = Array.from({ length: 500 }, (_, i) => ({ bin_fileSize: i * 5 * MB, count: i % 7 }));
    const svg = draw(buildChartModel({ ...histogram, rows }), -1, { width: 800 });
    expect(svg.querySelectorAll('rect')).toHaveLength(500);
    const labels = texts(svg, 'mrql-chart__key-label');
    expect(labels.length).toBeLessThanOrEqual(30);
    expect(labels[0]).toBe('0 B–5 MB');
    expect(labels[labels.length - 1]).toBe('2495 MB–2500 MB');
    expect(Number(svg.getAttribute('width'))).toBeGreaterThan(800);
  });

  it('re-render replaces the children instead of appending', () => {
    const svg = draw(buildChartModel(histogram));
    const n = svg.childElementCount;
    renderChartSVG(svg, buildChartModel(histogram), 0);
    expect(svg.childElementCount).toBeGreaterThanOrEqual(n);
    expect(svg.querySelectorAll('rect')).toHaveLength(3);
  });
});

// Colour contrast of the two palettes, read from the stylesheet so the numbers
// cannot drift from what ships.
describe('chart palette contrast', () => {
  const css = readFileSync('public/index.css', 'utf8');
  const block = (selector: RegExp) => {
    const m = css.match(selector);
    if (!m) throw new Error(`stylesheet has no block for ${selector}`);
    return m[1];
  };
  const tokens = (body: string) => Object.fromEntries([...body.matchAll(/--chart-([\w-]+):\s*(#[0-9a-fA-F]{6})/g)].map(m => [m[1], m[2]]));
  const light = tokens(block(/\.mrql-chart\s*\{([^}]*)\}/));
  const dark = tokens(block(/:root\[data-theme="dark"\]\s+\.mrql-chart,\s*\.mrql-chart\[data-chart-theme="dark"\]\s*\{([^}]*)\}/));

  const lum = (hex: string) => {
    const [r, g, b] = [1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16) / 255).map(c => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const ratio = (a: string, b: string) => {
    const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
    return (hi + 0.05) / (lo + 0.05);
  };

  for (const [name, p] of [['light', light], ['dark', dark]] as const) {
    describe(name, () => {
      it('defines every token', () => {
        for (const k of ['bg', 'fg', 'muted', 'axis', 'bar', 'bar-active', 'border', 'focus', 'grid']) expect(p[k], k).toBeTruthy();
      });
      it('text is at least 4.5:1 on the card', () => {
        expect(ratio(p.fg, p.bg)).toBeGreaterThanOrEqual(4.5);
        expect(ratio(p.muted, p.bg)).toBeGreaterThanOrEqual(4.5);
      });
      it('bars, the active bar, axes and the focus ring are at least 3:1', () => {
        for (const k of ['bar', 'bar-active', 'axis', 'focus']) expect(ratio(p[k], p.bg), k).toBeGreaterThanOrEqual(3);
      });
    });
  }

  it('the dark card border is at least 3:1 against its own background, so it reads on a light page', () => {
    expect(ratio(dark.border, dark.bg)).toBeGreaterThanOrEqual(3);
  });

  it('the dark palette is a different palette', () => {
    expect(dark.bg).not.toBe(light.bg);
    expect(lum(dark.bg)).toBeLessThan(0.1);
    expect(lum(light.bg)).toBeGreaterThan(0.9);
  });
});

describe('queryHasHaving', () => {
  it('finds the HAVING clause, in any case', () => {
    expect(queryHasHaving('type = resource GROUP BY contentType COUNT() HAVING COUNT() > 2')).toBe(true);
    expect(queryHasHaving('type = resource group by contentType count() having count() > 2')).toBe(true);
  });

  it('ignores the word inside a string literal, escaped quotes included', () => {
    expect(queryHasHaving('type = resource AND name ~ "having" GROUP BY contentType COUNT()')).toBe(false);
    expect(queryHasHaving('type = resource AND name ~ "a \\"having\\" b" GROUP BY contentType COUNT()')).toBe(false);
    expect(queryHasHaving('name ~ "having" GROUP BY contentType COUNT() HAVING COUNT() > 1')).toBe(true);
  });

  it('is false for an empty query', () => {
    expect(queryHasHaving('')).toBe(false);
    expect(queryHasHaving(undefined)).toBe(false);
  });
});
