// Charts for aggregated results on /mrql and in [chart] shortcodes.
//
// Two halves. The pure half (formatBytesCompact, niceTicks, fillDatePeriods,
// chartDecision, buildChartModel, thinIndices) turns a response's `columnInfo`
// and rows into a model and is unit-tested without a browser. The DOM half
// (renderChartSVG, mrqlChart) draws the model as inline SVG and runs the
// keyboard overlay. Design: docs/plans, "Chart view on /mrql".

const MAX_SLOTS = 500; // gap-filled date periods and bins stop at this many
const MAX_BARS = 50; // category bars shown
const MAX_KEY_LABELS = 12; // key-axis labels after thinning
const CHAR_PX = 6.2; // conservative width of one 11px label character

const BYTE_UNITS = [['EB', 2 ** 60], ['PB', 2 ** 50], ['TB', 2 ** 40], ['GB', 2 ** 30], ['MB', 2 ** 20], ['KB', 2 ** 10]];

// Same 1024 base and unit names as MRQL's `5mb` (5 * 1024 * 1024), but `>=`
// thresholds, so a round bin edge prints as `5 MB` and not `5.0 MB`, and a
// trailing `.0` is trimmed.
export function formatBytesCompact(n) {
  if (n < 0) return '-' + formatBytesCompact(-n);
  for (const [unit, size] of BYTE_UNITS) {
    if (n >= size) return (n / size).toFixed(1).replace(/\.0$/, '') + ' ' + unit;
  }
  return `${n < 1 ? formatNumber(n) : +Number(n).toFixed(1)} B`;
}

function formatNumber(v) {
  if (v !== 0 && Math.abs(v) < 0.01) return String(+v.toPrecision(3));
  return Number(v).toLocaleString('en-US', { maximumFractionDigits: 3 });
}

// "Nice" 1-2-5 ticks that always include zero. A count axis only takes integer
// steps. `min` (<= 0) extends the axis below zero for negative values.
export function niceTicks(max, integer, min = 0) {
  const hi = Math.max(0, max);
  const lo = Math.min(0, min);
  if (hi <= 0 && lo >= 0) return [0, 1];
  const raw = (hi - lo) / 4;
  const p = 10 ** Math.floor(Math.log10(raw));
  let step = [1, 2, 5, 10].map(s => s * p).find(s => s >= raw - raw * 1e-12);
  if (integer) step = Math.max(1, Math.round(step));
  const first = Math.floor(lo / step + 1e-9);
  const last = Math.ceil(hi / step - 1e-9);
  const ticks = [];
  for (let i = first; i <= last; i++) ticks.push(+(i * step).toPrecision(12));
  return ticks;
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const pad2 = n => String(n).padStart(2, '0');

const PERIOD_PATTERN = { month: /^(\d{4})-(\d{2})$/, year: /^(\d{4})$/, day: /^(\d{4})-(\d{2})-(\d{2})$/, week: /^(\d{4})-(\d{2})-(\d{2})$/ };

// Every period label from the first to the last of `keys` (UTC string math on
// the YYYY / YYYY-MM / YYYY-MM-DD labels; a week is stepped 7 days from its
// Monday label). Null when a key does not parse or the span is over 500 slots,
// so the caller plots only the rows it was given.
export function fillDatePeriods(keys, period) {
  const pattern = PERIOD_PATTERN[period];
  if (!pattern || keys.length === 0 || !keys.every(k => pattern.test(k))) return null;
  const sorted = [...keys].sort();
  const first = sorted[0];
  const last = sorted[sorted.length - 1];
  const out = [];
  if (period === 'year') {
    for (let y = Number(first); y <= Number(last); y++) {
      if (out.length >= MAX_SLOTS) return null;
      out.push(String(y).padStart(4, '0'));
    }
    return out;
  }
  if (period === 'month') {
    let [y, m] = first.split('-').map(Number);
    while (`${String(y).padStart(4, '0')}-${pad2(m)}` <= last) {
      if (out.length >= MAX_SLOTS) return null;
      out.push(`${String(y).padStart(4, '0')}-${pad2(m)}`);
      if (++m > 12) { m = 1; y++; }
    }
    return out;
  }
  const [fy, fm, fd] = first.split('-').map(Number);
  const stepDays = period === 'week' ? 7 : 1;
  const d = new Date(Date.UTC(fy, fm - 1, fd));
  for (;;) {
    const label = `${String(d.getUTCFullYear()).padStart(4, '0')}-${pad2(d.getUTCMonth() + 1)}-${pad2(d.getUTCDate())}`;
    if (label > last) return out;
    if (out.length >= MAX_SLOTS) return null;
    out.push(label);
    d.setUTCDate(d.getUTCDate() + stepDays);
  }
}

function dateLabel(key, period) {
  if (period === 'month') {
    const [y, m] = key.split('-').map(Number);
    return `${MONTHS[m - 1]} ${y}`;
  }
  return key;
}

// Which chart a result gets, from columnInfo alone.
export function chartDecision(columnInfo) {
  const keys = columnInfo.filter(c => c.role === 'key');
  const measures = columnInfo.filter(c => c.role === 'aggregate' && c.kind === 'number');
  if (keys.length === 0) return { type: 'none', reason: 'summary', message: '' };
  if (keys.length > 1) {
    return { type: 'none', reason: 'multi-key', message: `Charts show results grouped by one key; this result has ${keys.length}. The table below has every row.` };
  }
  if (measures.length === 0) {
    return { type: 'none', reason: 'no-measure', message: 'No numeric aggregate to chart. The table below has every row.' };
  }
  const key = keys[0];
  const type = key.kind === 'bin' && key.binWidth > 0 ? 'histogram' : key.kind === 'date' && key.period ? 'timeseries' : 'bars';
  return { type, key, measures };
}

function numberOrNull(v) {
  if (v === null || v === undefined || v === '') return null;
  const n = Number(v);
  return Number.isFinite(n) ? n : null;
}

// buildChartModel(result, measureName?, {hasHaving}) -> model
//   result      an aggregated response ({columnInfo, rows, truncated})
//   measureName which numeric aggregate to plot; the first when absent or unknown
//   hasHaving   the query has HAVING, so a missing bin or period may have been
//               filtered out rather than empty
export function buildChartModel(result, measureName, { hasHaving = false, truncationShown = false } = {}) {
  const info = result.columnInfo;
  if (!Array.isArray(info)) return { type: 'none', reason: 'no-column-info', message: '' };
  const decision = chartDecision(info);
  if (decision.type === 'none') return decision;
  const { key, measures: measureCols } = decision;
  const measureCol = measureCols.find(c => c.name === measureName) || measureCols[0];
  const rows = Array.isArray(result.rows) ? result.rows : [];
  const truncated = !!result.truncated;
  const notes = [];

  const fmtBytes = measureCol.unit === 'bytes';
  const fmtVal = v => {
    if (v === null || v === undefined) return '–';
    if (measureCol.unit === 'bytes') return formatBytesCompact(v);
    if (measureCol.unit === 'percent') return `${formatNumber(v)}%`;
    return formatNumber(v);
  };
  const valueOf = row => numberOrNull(row[measureCol.name]);
  // A missing slot means "zero" only for a measure where no rows is zero (a
  // count, or PERCENT's share of the whole; PERCENT_IF is a share within the
  // group, undefined for a group with no rows), and only when nothing could
  // have removed or cut the slot.
  // A zero denominator makes the whole series undefined, including gaps.
  const share = measureCol.measure === 'percent' && rows.some(row => valueOf(row) !== null);
  const zeroFill = (measureCol.measure === 'count' || share) && !hasHaving && !truncated;

  let points = [];
  let keyTitle = key.field || key.name;
  const nullRows = [];

  if (decision.type === 'histogram') {
    const width = key.binWidth;
    const dec = key.binDecimals ?? 0;
    // A compact 1 GB label can hide both edges of a 5 MB bin. Choose the
    // largest exact unit for the width and use it for the entire axis.
    const [unit, scale] = BYTE_UNITS.find(([, size]) => width % size === 0) || ['B', 1];
    const fmtEdge = key.unit === 'bytes'
      ? v => v === 0 ? '0 B' : `${v / scale} ${unit}`
      : v => v.toFixed(dec);
    keyTitle = `${key.field} (${key.unit === 'bytes' ? fmtEdge(width) : width} bins)`;
    const bins = [];
    for (const row of rows) {
      const lo = numberOrNull(row[key.name]);
      if (lo === null) nullRows.push(row); else bins.push({ lo, value: valueOf(row) });
    }
    bins.sort((a, b) => a.lo - b.lo);
    let slots = bins.map(b => ({ lo: b.lo, value: b.value }));
    if (bins.length) {
      const first = bins[0].lo;
      const span = Math.round((bins[bins.length - 1].lo - first) / width) + 1;
      if (span <= MAX_SLOTS) {
        const byIndex = new Map(bins.map(b => [Math.round((b.lo - first) / width), b.value]));
        slots = Array.from({ length: span }, (_, i) => ({
          lo: +(first + i * width).toFixed(Math.max(dec, 0) + 6),
          value: byIndex.has(i) ? byIndex.get(i) : (zeroFill ? 0 : null),
        }));
        if (hasHaving && slots.some(s => s.value === null && !byIndex.has(Math.round((s.lo - first) / width)))) {
          notes.push('Bins removed by HAVING are left blank.');
        }
      } else {
        notes.push(`The bins span more than ${MAX_SLOTS} slots, so only the bins that have rows are plotted.`);
      }
    }
    points = slots.map(s => ({ label: `${fmtEdge(s.lo)}–${fmtEdge(+(s.lo + width).toFixed(Math.max(dec, 0) + 6))}`, value: s.value }));
  } else if (decision.type === 'timeseries') {
    keyTitle = `${key.field} (${key.period})`;
    const byKey = new Map();
    for (const row of rows) {
      const k = row[key.name];
      if (k === null || k === undefined) nullRows.push(row); else byKey.set(String(k), valueOf(row));
    }
    const sorted = [...byKey.keys()].sort();
    const filled = fillDatePeriods(sorted, key.period);
    const labels = filled || sorted;
    if (!filled && sorted.length) notes.push(`The dates span more than ${MAX_SLOTS} periods or are not regular, so only the periods that have rows are plotted.`);
    points = labels.map(k => ({
      label: dateLabel(k, key.period),
      value: byKey.has(k) ? byKey.get(k) : (zeroFill ? 0 : null),
    }));
    if (hasHaving && labels.some(k => !byKey.has(k))) notes.push('Periods removed by HAVING are left blank.');
  } else {
    const labelMap = key.labels && typeof key.labels === 'object' ? key.labels : null;
    const labelFor = v => {
      if (v === null || v === undefined) return '(null)';
      if (!labelMap) return String(v);
      const name = labelMap[String(v)];
      return name ? `${name} (#${v})` : `#${v}`;
    };
    const all = rows.map(row => ({ label: labelFor(row[key.name]), value: valueOf(row) }));
    points = all.slice(0, MAX_BARS);
    if (all.length > MAX_BARS) notes.push(`Showing ${MAX_BARS} of ${all.length}.`);
  }

  if (truncated && !truncationShown) {
    const hint = decision.type === 'timeseries' ? ` Add ORDER BY ${key.name} to choose which rows are kept.` : '';
    notes.unshift(`Showing the first ${rows.length} rows; more exist. Raise LIMIT to include them.${hint}`);
  }
  if (nullRows.length) {
    const value = valueOf(nullRows[0]);
    notes.push(nullRows.length === 1
      ? `1 bucket with no value (${measureCol.name} ${value === null ? 'no data' : fmtVal(value)}) is in the table`
      : `${nullRows.length} buckets with no value are in the table`);
  }

  for (const p of points) p.valueText = fmtVal(p.value);

  const values = points.map(p => p.value).filter(v => v !== null);
  const max = values.length ? Math.max(0, ...values) : 0;
  const min = values.length ? Math.min(0, ...values) : 0;
  const ticks = niceTicks(max, measureCol.measure === 'count', min);

  let valueTitle = measureCol.name;
  if (fmtBytes) valueTitle += ' (bytes)';
  else if (measureCol.label) valueTitle += ` (${measureCol.label})`;

  const kindWord = { histogram: 'Histogram', timeseries: 'Time series', bars: 'Bar chart' }[decision.type];
  const unitWord = decision.type === 'histogram' ? ['bin', 'bins'] : decision.type === 'timeseries' ? [key.period, key.period + 's'] : ['category', 'categories'];
  // Only the editor supplies a condition. Keep it readable in the caption
  // even when the value axis has too little room for its title.
  const title = `${kindWord} of ${measureCol.label ? valueTitle : measureCol.name} by ${keyTitle}`;
  let summary;
  if (values.length === 0) {
    summary = 'no data';
  } else {
    let hi = null;
    for (const p of points) if (p.value !== null && (hi === null || p.value > hi.value)) hi = p;
    summary = `${points.length} ${points.length === 1 ? unitWord[0] : unitWord[1]}${hi ? `, highest ${fmtVal(hi.value)} at ${hi.label}` : ''}`;
  }

  return {
    type: decision.type,
    points,
    ticks,
    keyTitle,
    valueTitle,
    fmtVal,
    measure: measureCol.name,
    measures: measureCols.map(c => c.name),
    notes,
    title,
    caption: `${title}: ${summary}`,
  };
}

// Indices of the key-axis labels to draw: all when they fit, otherwise evenly
// spaced, never more than MAX_KEY_LABELS, always including the first and last.
// Whether the query text has a HAVING clause. String literals are blanked
// first so `name ~ "having"` does not count; MRQL strings are double-quoted
// with backslash escapes.
export function queryHasHaving(query) {
  const bare = String(query || '').replace(/"(?:[^"\\]|\\.)*"/g, '""');
  return /\bHAVING\b/i.test(bare);
}

export function thinIndices(n, plotWidth, spacing) {
  if (n <= 1) return n === 1 ? [0] : [];
  const band = plotWidth / n;
  const stride = Math.max(1, Math.ceil(spacing / band));
  let m = Math.min(Math.floor((n - 1) / stride) + 1, MAX_KEY_LABELS);
  if (m >= n) return Array.from({ length: n }, (_, i) => i);
  m = Math.max(2, m);
  const out = [];
  for (let j = 0; j < m; j++) {
    const i = Math.round((j * (n - 1)) / (m - 1));
    if (out[out.length - 1] !== i) out.push(i);
  }
  return out;
}

const NS = 'http://www.w3.org/2000/svg';
function el(tag, attrs, text) {
  const e = document.createElementNS(NS, tag);
  for (const k in attrs) e.setAttribute(k, attrs[k]);
  if (text !== undefined && text !== null) e.textContent = text;
  return e;
}
const r2 = v => Math.round(v * 100) / 100;

// Draws the model into `svg` (replacing its children) and returns the layout
// the pointer and tooltip code needs. `opts.width` is the available width in
// px, so text keeps its size at any viewport; past ~120 slots the canvas is
// wider than that and scrolls inside its own container.
export function renderChartSVG(svg, model, active = -1, opts = {}) {
  svg.replaceChildren();
  const horizontal = model.type === 'bars';
  const n = model.points.length;
  const availW = Math.max(opts.width || 640, 240);
  const tickMin = model.ticks[0];
  const tickMax = model.ticks[model.ticks.length - 1];
  const span = tickMax - tickMin || 1;
  const T = 12;
  const tickPx = Math.max(...model.ticks.map(t => model.fmtVal(t).length), 1) * CHAR_PX;
  const keySpacing = Math.max(...model.points.map(p => p.label.length), 1) * 7 + 8;
  let R;
  let W;
  let H;
  let L;
  let pw;
  let ph;
  let band;
  let maxChars = 0;
  if (horizontal) {
    // Give even a short category code room for wide glyphs before eliding it.
    const labelPx = Math.max(64, Math.min(keySpacing, 200, availW * 0.4));
    R = Math.max(24, Math.ceil(tickPx / 2) + 4);
    L = Math.round(labelPx + 34);
    maxChars = Math.max(4, Math.floor(labelPx / CHAR_PX));
    band = Math.max(16, Math.min(28, Math.floor(224 / Math.max(n, 1))));
    W = Math.max(availW, L + tickPx + 12 + R);
    pw = W - L - R;
    ph = band * n;
    H = T + ph + 50;
  } else {
    // Keep endpoint labels over their own bins. Their centers must be at
    // least one label apart, with enough room outside the plot for the rest.
    const minBand = Math.max(model.type === 'histogram' ? 6 : 8, keySpacing / Math.max(1, n - 1));
    const margin = Math.ceil((keySpacing - minBand) / 2);
    L = Math.round(Math.max(44, tickPx + 34, margin));
    R = Math.max(24, margin);
    W = Math.max(availW, L + Math.ceil(n * minBand) + R);
    pw = W - L - R;
    H = 272;
    ph = H - T - 56;
    band = pw / Math.max(n, 1);
  }
  svg.setAttribute('viewBox', `0 0 ${W} ${H}`);
  svg.setAttribute('width', String(W));
  svg.setAttribute('height', String(H));

  // value -> pixel on the value axis
  const vpos = horizontal
    ? v => L + ((v - tickMin) / span) * pw
    : v => T + ph - ((v - tickMin) / span) * ph;
  const zero = vpos(0);

  // The caption also names both axes. Skip titles that would be clipped
  // on a short axis and keep the endpoints when value labels crowd together.
  const ticks = horizontal
    ? thinIndices(model.ticks.length, pw, tickPx + 12).map(i => model.ticks[i])
    : model.ticks;
  for (const t of ticks) {
    const p = vpos(t);
    if (horizontal) {
      svg.append(el('line', { x1: r2(p), x2: r2(p), y1: T, y2: T + ph, class: 'mrql-chart__grid' }));
      svg.append(el('text', { x: r2(p), y: T + ph + 16, 'text-anchor': 'middle', class: 'mrql-chart__tick' }, model.fmtVal(t)));
    } else {
      svg.append(el('line', { x1: L, x2: L + pw, y1: r2(p), y2: r2(p), class: 'mrql-chart__grid' }));
      svg.append(el('text', { x: L - 8, y: r2(p + 4), 'text-anchor': 'end', class: 'mrql-chart__tick' }, model.fmtVal(t)));
    }
  }

  const center = i => (horizontal ? T + band * i + band / 2 : L + band * i + band / 2);
  const activeClass = (base, i) => `${base}${i === active ? ` ${base}--active` : ''}`;

  if (active >= 0 && active < n) {
    svg.append(horizontal
      ? el('line', { x1: L, x2: L + pw, y1: r2(center(active)), y2: r2(center(active)), class: 'mrql-chart__cursor' })
      : el('line', { x1: r2(center(active)), x2: r2(center(active)), y1: T, y2: T + ph, class: 'mrql-chart__cursor' }));
  }

  if (model.type === 'histogram' || horizontal) {
    model.points.forEach((p, i) => {
      if (p.value === null) return;
      const v = vpos(p.value);
      const attrs = horizontal
        ? { x: r2(Math.min(v, zero)), y: r2(T + band * i + band * 0.15), width: r2(Math.abs(v - zero)), height: r2(band * 0.7) }
        : { x: r2(L + band * i + (band > 3 ? 0.5 : 0)), y: r2(Math.min(v, zero)), width: r2(Math.max(1, band - (band > 3 ? 1 : 0))), height: r2(Math.abs(v - zero)) };
      svg.append(el('rect', { ...attrs, 'data-index': i, class: activeClass('mrql-chart__bar', i) }));
    });
  } else {
    // time series: a line broken at gaps, and a dot on every real value
    let run = [];
    const flush = () => {
      if (run.length > 1) svg.append(el('polyline', { points: run.map(q => `${r2(q[0])},${r2(q[1])}`).join(' '), class: 'mrql-chart__line' }));
      run = [];
    };
    model.points.forEach((p, i) => {
      if (p.value === null) { flush(); return; }
      run.push([center(i), vpos(p.value)]);
    });
    flush();
    model.points.forEach((p, i) => {
      if (p.value === null) return;
      svg.append(el('circle', { cx: r2(center(i)), cy: r2(vpos(p.value)), r: i === active ? 6 : n > 120 ? 2 : 4, 'data-index': i, class: activeClass('mrql-chart__dot', i) }));
    });
  }

  // axes
  if (horizontal) {
    svg.append(el('line', { x1: r2(zero), x2: r2(zero), y1: T, y2: T + ph, class: 'mrql-chart__axis' }));
    const labels = model.points.map((p, i) => {
      const text = p.label.length > maxChars ? p.label.slice(0, maxChars - 1) + '…' : p.label;
      const label = el('text', { x: L - 8, y: r2(center(i) + 4), 'text-anchor': 'end', class: 'mrql-chart__key-label' }, text);
      svg.append(label);
      return label;
    });
    // The character estimate can be too short for wide glyphs. Read all
    // widths before writing, so a pointer move only needs one SVG layout.
    const fitted = labels.map(label => {
      if (!(label.getComputedTextLength?.() > L - 32)) return null;
      let end = label.getNumberOfChars();
      while (end && label.getSubStringLength(0, end) > L - 44) end--;
      return label.textContent.slice(0, end) + '…';
    });
    fitted.forEach((text, i) => { if (text) labels[i].textContent = text; });
  } else {
    svg.append(el('line', { x1: L, x2: L + pw, y1: r2(zero), y2: r2(zero), class: 'mrql-chart__axis' }));
    for (const i of thinIndices(n, pw, keySpacing)) {
      svg.append(el('text', { x: r2(center(i)), y: T + ph + 18, 'text-anchor': 'middle', class: 'mrql-chart__key-label' }, model.points[i].label));
    }
  }

  const bottomWidth = Math.min(pw, availW - L - R);
  const bottom = el('text', { x: L + bottomWidth / 2, y: H - (horizontal ? 8 : 10), 'text-anchor': 'middle', class: 'mrql-chart__axis-title' }, horizontal ? model.valueTitle : model.keyTitle);
  const side = el('text', { x: 14, y: T + ph / 2, 'text-anchor': 'middle', transform: `rotate(-90 14 ${T + ph / 2})`, class: 'mrql-chart__axis-title mrql-chart__axis-title--side' }, horizontal ? model.keyTitle : model.valueTitle);
  svg.append(bottom, side);
  // A hidden or detached chart has no text metrics until its first resize.
  const titleWidth = node => node.getComputedTextLength?.() || node.textContent.length * CHAR_PX;
  const bottomFits = titleWidth(bottom) <= bottomWidth;
  const sideFits = titleWidth(side) <= ph;
  if (!bottomFits) bottom.remove();
  if (!sideFits) side.remove();

  const anchor = i => {
    const v = model.points[i].value ?? 0;
    return horizontal ? [vpos(v), center(i)] : [center(i), vpos(v)];
  };
  return { W, H, L, T, pw, ph, band, horizontal, n, center, anchor };
}

// The datum under a point given in viewBox coordinates, or -1.
export function datumAt(layout, vx, vy) {
  const { L, T, pw, ph, band, horizontal, n } = layout;
  const along = horizontal ? vy - T : vx - L;
  const extent = horizontal ? ph : pw;
  const across = horizontal ? vx : vy;
  if (along < 0 || along >= extent || across < 0) return -1;
  const i = Math.floor(along / band);
  return i >= 0 && i < n ? i : -1;
}

const DARK_KEY = 'mrql-chart-dark';

function readDark() {
  try { return window.localStorage.getItem(DARK_KEY) === '1'; } catch { return false; }
}
function writeDark(on) {
  try { window.localStorage.setItem(DARK_KEY, on ? '1' : '0'); } catch { /* storage may be unavailable */ }
}

// Alpine.data('mrqlChart'). Nested under mrqlEditor's results block, it reads
// `pageResult` through the scope chain. Every property it writes is declared
// here: an undeclared `this.x =` in a nested x-data would land on the
// outermost scope. DOM nodes and the layout live in the closure.
export function mrqlChart() {
  let embedded = null;
  let root = null;
  let svg = null;
  let plot = null;
  let layout = null;
  let observer = null;
  let lastWidth = 0;
  return {
    model: null,
    measureName: '',
    activeIndex: -1,
    tooltipOpen: false,
    tooltipText: '',
    tooltipLeft: '0px',
    tooltipTop: '0px',
    tooltipTransform: 'translate(-50%, -100%)',
    liveText: '',
    darkChart: false,

    init() {
      root = this.$el;
      svg = root.querySelector('svg');
      plot = root.querySelector('[data-chart-plot]');
      // A shortcode owns its data even inside a custom result in the editor.
      if (root.hasAttribute('data-chart-result')) {
        embedded = JSON.parse(root.dataset.chartResult);
        // x-html initializes its children inside its own reactive effect.
        // Reading activeIndex or measureName here would make each interaction
        // replace the entire panel, losing the chart and its keyboard focus.
        const model = buildChartModel(embedded, undefined, { hasHaving: embedded.hasHaving, truncationShown: true });
        this.model = model;
        this.measureName = model.measure;
        queueMicrotask(() => this.paint());
      } else {
        this.darkChart = readDark();
        this.draw();
        this.$watch('pageResult', () => this.draw());
      }
      if (typeof ResizeObserver !== 'undefined' && plot) {
        observer = new ResizeObserver(() => {
          const w = Math.round(plot.clientWidth);
          if (w && w !== lastWidth && this.model && this.model.type !== 'none') { lastWidth = w; this.paint(); }
        });
        observer.observe(plot);
      }
    },

    destroy() {
      if (observer) observer.disconnect();
      observer = null;
    },

    // $watch fires before x-if tears the card down, so a flat result can
    // arrive here with no columnInfo: do nothing then.
    draw() {
      const r = embedded || this.pageResult;
      if (!embedded && (!r || r.mode !== 'aggregated' || !r.columnInfo)) return;
      const hasHaving = embedded ? r.hasHaving : queryHasHaving(this.executedQuery?.query);
      this.model = buildChartModel(r, this.measureName, { hasHaving, truncationShown: !!embedded });
      if (this.model.type !== 'none') this.measureName = this.model.measure;
      this.activeIndex = -1;
      this.tooltipOpen = false;
      this.liveText = '';
      this.paint();
    },

    paint() {
      if (!svg || !this.model || this.model.type === 'none') return;
      layout = renderChartSVG(svg, this.model, this.activeIndex, { width: plot ? plot.clientWidth : 0 });
      if (!embedded) this.placeTooltip();
    },

    setMeasure() {
      this.draw();
    },

    toggleDark() {
      this.darkChart = !this.darkChart;
      writeDark(this.darkChart);
    },

    activate(i, { announce = true } = {}) {
      const n = this.model ? this.model.points.length : 0;
      if (i < 0 || i >= n) return;
      this.activeIndex = i;
      const p = this.model.points[i];
      this.tooltipText = `${p.label}: ${p.value === null ? 'no data' : p.valueText}`;
      this.tooltipOpen = true;
      if (announce) this.liveText = this.tooltipText;
      this.paint();
    },

    clear() {
      this.activeIndex = -1;
      this.tooltipOpen = false;
      this.liveText = '';
      this.paint();
    },

    key(e) {
      if (!this.model || this.model.type === 'none') return;
      const n = this.model.points.length;
      const at = this.activeIndex;
      let next;
      switch (e.key) {
        case 'ArrowRight': case 'ArrowDown': next = Math.min(n - 1, at + 1); break;
        case 'ArrowLeft': case 'ArrowUp': next = Math.max(0, at < 0 ? 0 : at - 1); break;
        case 'Home': next = 0; break;
        case 'End': next = n - 1; break;
        case 'Escape':
          if (at >= 0 || this.tooltipOpen) {
            e.preventDefault();
            if (embedded) e.stopPropagation();
            this.clear();
          }
          return;
        default: return;
      }
      e.preventDefault();
      if (embedded) e.stopPropagation();
      this.activate(next);
      // Scrolling during pointer selection can move a different mark under
      // the synthetic click that follows a tap.
      this.scrollToActive();
    },

    // Pointer hover and tap select the datum under the pointer. The tooltip is
    // a child of the plot, so moving onto it keeps it open (WCAG 1.4.13).
    pointer(e) {
      if (!svg || !layout || e.target.closest('[data-chart-tooltip]')) return;
      const m = svg.getScreenCTM && svg.getScreenCTM();
      if (!m) return;
      const pt = new DOMPoint(e.clientX, e.clientY).matrixTransform(m.inverse());
      const i = datumAt(layout, pt.x, pt.y);
      if (i >= 0 && i !== this.activeIndex) this.activate(i);
    },

    leave() {
      const overlay = root && root.querySelector('[role="group"]');
      if (overlay && document.activeElement === overlay) return;
      this.clear();
    },

    blur() {
      this.clear();
    },

    // Above the datum, below it when it is near the top of the plot; to the
    // right of a horizontal bar's end, left of it near the right edge.
    placeTooltip() {
      if (!layout || this.activeIndex < 0) return;
      const [ax, ay] = layout.anchor(this.activeIndex);
      let left;
      let top;
      let transform;
      if (layout.horizontal) {
        const right = ax + 8 + 140 <= layout.W;
        left = right ? ax + 8 : ax - 8;
        top = ay;
        transform = right ? 'translate(0, -50%)' : 'translate(-100%, -50%)';
      } else {
        left = Math.min(Math.max(ax, 60), layout.W - 60);
        const below = ay < 40;
        top = below ? ay + 10 : ay - 8;
        transform = below ? 'translate(-50%, 0)' : 'translate(-50%, -100%)';
      }
      this.tooltipLeft = `${Math.round(left)}px`;
      this.tooltipTop = `${Math.round(top)}px`;
      this.tooltipTransform = transform;
    },

    scrollToActive() {
      if (!plot || !layout || layout.horizontal === undefined) return;
      const c = layout.center(this.activeIndex);
      if (layout.horizontal) {
        if (c < plot.scrollTop + 8 || c > plot.scrollTop + plot.clientHeight - 40) plot.scrollTop = Math.max(0, c - plot.clientHeight / 2);
      } else if (c < plot.scrollLeft + layout.L || c > plot.scrollLeft + plot.clientWidth - 16) {
        plot.scrollLeft = Math.max(0, c - plot.clientWidth / 2);
      }
    },

    get visible() {
      return !!this.model && (this.model.type !== 'none' || !!this.model.message);
    },
  };
}
