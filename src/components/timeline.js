import { abortableFetch } from '../index.js';
import {
    readTimelineState,
    writeTimelineState,
    deleteParamCaseInsensitive,
    TIMELINE_PARAMS,
} from '../utils/timelineState.js';

const TIMELINE_API_PARAMS = ['granularity', 'anchor', 'columns'];
const DATE_ONLY_RE = /^(\d{4})-(\d{2})-(\d{2})$/;
const RFC3339_RE = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:[.,](\d+))?(Z|([+-])(\d{2}):(\d{2}))$/;

function getParamsCaseInsensitive(params, targetName) {
    const lower = targetName.toLowerCase();
    const values = [];
    for (const [key, value] of params.entries()) {
        if (key.toLowerCase() === lower) {
            values.push(value);
        }
    }
    return values;
}

// Parse a date filter bound with the same grammar and UTC semantics as
// models/database_scopes/db_utils.go:parseDateBound.
// Both bare dates (YYYY-MM-DD) and RFC 3339 instants represent UTC instants
// (a bare date is midnight 00:00:00Z of that day; ApplyDateRange compares
// bare dates lexically / as midnight UTC with >= for After and <= for Before).
export function parseDateBound(raw) {
    if (typeof raw !== 'string' || raw === '') return null;

    const dateMatch = DATE_ONLY_RE.exec(raw);
    if (dateMatch) {
        const year = Number(dateMatch[1]);
        const month = Number(dateMatch[2]);
        const day = Number(dateMatch[3]);
        if (month < 1 || month > 12 || day < 1 || day > 31) return null;
        const d = new Date(0);
        d.setUTCFullYear(year, month - 1, day);
        d.setUTCHours(0, 0, 0, 0);
        if (
            d.getUTCFullYear() !== year ||
            d.getUTCMonth() !== month - 1 ||
            d.getUTCDate() !== day
        ) {
            return null;
        }
        return { ms: d.getTime(), subMsNanos: 0, isInstant: false, raw };
    }

    const instantMatch = RFC3339_RE.exec(raw);
    if (instantMatch) {
        const year = Number(instantMatch[1]);
        const month = Number(instantMatch[2]);
        const day = Number(instantMatch[3]);
        const hour = Number(instantMatch[4]);
        const minute = Number(instantMatch[5]);
        const second = Number(instantMatch[6]);
        const frac = instantMatch[7] || '';
        const tz = instantMatch[8];
        const tzSign = instantMatch[9];
        const tzHour = instantMatch[10] ? Number(instantMatch[10]) : 0;
        const tzMinute = instantMatch[11] ? Number(instantMatch[11]) : 0;

        if (
            month < 1 || month > 12 ||
            day < 1 || day > 31 ||
            hour > 23 || minute > 59 || second > 59 ||
            tzHour > 23 || tzMinute > 59
        ) {
            return null;
        }
        const d = new Date(0);
        d.setUTCFullYear(year, month - 1, day);
        d.setUTCHours(hour, minute, second, 0);
        if (
            d.getUTCFullYear() !== year ||
            d.getUTCMonth() !== month - 1 ||
            d.getUTCDate() !== day
        ) {
            return null;
        }
        const paddedFrac = frac.slice(0, 9).padEnd(9, '0');
        const msFrac = Number(paddedFrac.slice(0, 3));
        const subMsNanos = Number(paddedFrac.slice(3, 9));
        let offsetMs = 0;
        if (tz !== 'Z') {
            const sign = tzSign === '+' ? 1 : -1;
            offsetMs = sign * (tzHour * 60 + tzMinute) * 60 * 1000;
        }
        return { ms: d.getTime() + msFrac - offsetMs, subMsNanos, isInstant: true, raw };
    }

    return null;
}

export function compareDateBounds(a, b) {
    if (a.ms !== b.ms) return a.ms < b.ms ? -1 : 1;
    if (a.subMsNanos !== b.subMsNanos) return a.subMsNanos < b.subMsNanos ? -1 : 1;
    return 0;
}

export function intersectAfterBound(bucketStart, existingValues) {
    let best = parseDateBound(bucketStart);
    if (!best) return bucketStart;
    for (const raw of existingValues) {
        if (raw === '') continue;
        const parsed = parseDateBound(raw);
        // Fail closed: if the server accepted a non-empty bound the client
        // cannot parse, preserve it rather than silently widening to the bucket.
        if (!parsed) return raw;
        const cmp = compareDateBounds(parsed, best);
        if (cmp > 0 || (cmp === 0 && parsed.isInstant && !best.isInstant)) {
            best = parsed;
        }
    }
    return best.raw;
}

export function intersectBeforeBound(bucketEnd, existingValues) {
    let best = parseDateBound(bucketEnd);
    if (!best) return bucketEnd;
    for (const raw of existingValues) {
        if (raw === '') continue;
        const parsed = parseDateBound(raw);
        // Fail closed: if the server accepted a non-empty bound the client
        // cannot parse, preserve it rather than silently widening to the bucket.
        if (!parsed) return raw;
        const cmp = compareDateBounds(parsed, best);
        if (cmp < 0) {
            best = parsed;
        }
    }
    return best.raw;
}

export default function timeline({ apiUrl, entityType, defaultView }) {
    return {
        // Configuration (from template params)
        apiUrl,
        entityType,
        defaultView,

        // State
        timelineMode: 'created',
        granularity: 'month',
        anchor: new Date().toISOString().slice(0, 10),
        columns: 12,
        buckets: [],
        hasMore: { left: true, right: false },
        selectedBar: null,
        selectedBarType: null,
        previewHtml: '',
        previewTitle: '',
        previewTotalCount: 0,
        loading: false,
        error: null,
        maxCount: 0,

        // Internal
        _resizeObserver: null,
        _fetchAborter: null,
        _previewAborter: null,
        _selectedBucket: null,
        _previewToken: 0,
        _previewRefreshFn: null,
        _previewRefreshRegistered: false,
        _onInlineEditSaved: null,

        init() {
            Object.assign(this, readTimelineState(window.location.search));
            writeTimelineState(this);
            this.columns = this.calculateColumns();
            this.fetchBuckets();

            if (this._onInlineEditSaved) {
                window.removeEventListener('inline-edit:saved', this._onInlineEditSaved);
            }
            this._onInlineEditSaved = (event) => this._handleInlineEditSaved(event);
            window.addEventListener('inline-edit:saved', this._onInlineEditSaved);

            this._resizeObserver = new ResizeObserver(() => {
                const newCols = this.calculateColumns();
                if (newCols !== this.columns) {
                    this.columns = newCols;
                    this.fetchBuckets();
                }
            });
            this._resizeObserver.observe(this.$el);
        },

        destroy() {
            this._previewToken++;
            this._clearPreviewRefresh();
            if (this._onInlineEditSaved) {
                window.removeEventListener('inline-edit:saved', this._onInlineEditSaved);
                this._onInlineEditSaved = null;
            }
            if (this._resizeObserver) {
                this._resizeObserver.disconnect();
                this._resizeObserver = null;
            }
            if (this._fetchAborter) {
                this._fetchAborter();
                this._fetchAborter = null;
            }
            if (this._previewAborter) {
                this._previewAborter();
                this._previewAborter = null;
            }
        },

        calculateColumns() {
            const width = this.$el ? this.$el.clientWidth : 720;
            const cols = Math.floor(width / 60);
            return Math.max(5, Math.min(30, cols));
        },

        get rangeLabel() {
            if (!this.buckets || this.buckets.length === 0) return '';
            const first = this.buckets[0].label;
            const last = this.buckets[this.buckets.length - 1].label;
            if (first === last) return first;
            return first + ' \u2014 ' + last;
        },

        barHeight(count) {
            if (!this.maxCount || this.maxCount === 0) return '0%';
            return Math.max(2, (count / this.maxCount) * 100) + '%';
        },

        async fetchBuckets({ silent = false } = {}) {
            if (this._fetchAborter) {
                this._fetchAborter();
                this._fetchAborter = null;
            }

            if (!silent) {
                this.loading = true;
            }
            this.error = null;

            const params = new URLSearchParams(window.location.search);
            TIMELINE_PARAMS.forEach(name => deleteParamCaseInsensitive(params, name));
            TIMELINE_API_PARAMS.forEach(name => deleteParamCaseInsensitive(params, name));
            const granularityMap = { year: 'yearly', month: 'monthly', week: 'weekly' };
            params.set('granularity', granularityMap[this.granularity] || 'monthly');
            params.set('anchor', this.anchor);
            params.set('columns', String(this.columns));

            try {
                const { abort, ready } = abortableFetch(this.apiUrl + '?' + params.toString());
                this._fetchAborter = abort;

                const response = await ready;
                if (!response.ok) throw new Error('HTTP ' + response.status);

                const data = await response.json();
                this.buckets = data.buckets || [];
                this.hasMore = data.hasMore || { left: true, right: false };
                this.maxCount = 0;
                const key = this.timelineMode;
                for (const b of this.buckets) {
                    const v = b[key] || 0;
                    if (v > this.maxCount) this.maxCount = v;
                }
                if (this._selectedBucket && this.selectedBarType) {
                    const matchedIndex = this.buckets.findIndex(
                        b => b.start === this._selectedBucket.start && b.end === this._selectedBucket.end,
                    );
                    if (matchedIndex !== -1) {
                        this.selectedBar = matchedIndex;
                        const matched = this.buckets[matchedIndex];
                        this._selectedBucket = { label: matched.label, start: matched.start, end: matched.end };
                        const count = matched[this.selectedBarType] || 0;
                        this.previewTitle = matched.label + ' \u2014 ' + count + ' ' + this.selectedBarType;
                        this.previewTotalCount = count;
                    } else {
                        this.selectedBar = null;
                    }
                }
                this.loading = false;
                this.renderChart();
            } catch (err) {
                if (err.name !== 'AbortError') {
                    this.error = err.message || 'Failed to load timeline data';
                    this.loading = false;
                }
            } finally {
                this._fetchAborter = null;
            }
        },

        setTimelineMode(mode) {
            this.timelineMode = mode;
            writeTimelineState(this);
            this.closePreview();
            // Recompute maxCount for the new mode
            this.maxCount = 0;
            for (const b of this.buckets) {
                const v = b[mode] || 0;
                if (v > this.maxCount) this.maxCount = v;
            }
            this.renderChart();
        },

        setGranularity(g) {
            this.granularity = g;
            this.anchor = new Date().toISOString().slice(0, 10);
            writeTimelineState(this);
            this.closePreview();
            this.fetchBuckets();
        },

        prev() {
            if (this.buckets.length > 0) {
                this.anchor = this.buckets[0].start.slice(0, 10);
            }
            writeTimelineState(this);
            this.closePreview();
            this.fetchBuckets();
        },

        next() {
            if (!this.hasMore.right) return;
            if (this.buckets.length > 0) {
                // Shift forward by the same distance prev() shifts back:
                // prev sets anchor = firstStart, so it moves back by (anchor - firstStart).
                // Mirror that by adding the same offset forward.
                const firstStart = new Date(this.buckets[0].start);
                const anchorDate = new Date(this.anchor + 'T00:00:00Z');
                const shiftMs = anchorDate.getTime() - firstStart.getTime();
                const newAnchor = new Date(anchorDate.getTime() + shiftMs);
                const today = new Date().toISOString().slice(0, 10);
                const candidate = newAnchor.toISOString().slice(0, 10);
                this.anchor = candidate > today ? today : candidate;
            }
            writeTimelineState(this);
            this.closePreview();
            this.fetchBuckets();
        },

        renderChart() {
            const chart = this.$refs?.chart;
            if (!chart) return;

            chart.innerHTML = '';

            if (this.buckets.length === 0 || this.maxCount === 0) {
                chart.innerHTML = '<p class="text-center text-stone-500 py-8 text-sm">No activity in this period.</p>';
                return;
            }

            // Y-axis scale + bars row (fixed height), then labels row below
            const chartRow = document.createElement('div');
            chartRow.className = 'timeline-chart-row';

            // Y-axis with tick marks
            const yAxis = document.createElement('div');
            yAxis.className = 'timeline-y-axis';
            const ticks = this._yAxisTicks(this.maxCount);
            ticks.forEach(tick => {
                const tickEl = document.createElement('div');
                tickEl.className = 'timeline-y-tick';
                tickEl.style.bottom = (tick.value / this.maxCount * 100) + '%';
                const label = document.createElement('span');
                label.className = 'timeline-y-label';
                label.textContent = tick.label;
                tickEl.appendChild(label);
                yAxis.appendChild(tickEl);
            });

            const barsRow = document.createElement('div');
            barsRow.className = 'timeline-bars-row';

            chartRow.appendChild(yAxis);
            chartRow.appendChild(barsRow);

            const labelsRow = document.createElement('div');
            labelsRow.className = 'timeline-labels-row';

            const mode = this.timelineMode;
            const barClass = mode === 'created' ? 'timeline-bar-created' : 'timeline-bar-updated';

            this.buckets.forEach((bucket, index) => {
                const count = bucket[mode] || 0;
                const tooltipText = bucket.label + ' \u2014 ' + count + ' ' + mode;

                // Bar column
                const col = document.createElement('div');
                col.className = 'timeline-bucket-col';
                col.title = tooltipText;

                if (count > 0) {
                    const bar = document.createElement('button');
                    bar.type = 'button';
                    bar.className = 'timeline-bar ' + barClass + (this.selectedBar === index ? ' selected' : '');
                    bar.style.height = this.barHeight(count);
                    bar.setAttribute('aria-label', tooltipText);
                    bar.addEventListener('click', () => this.selectBar(index, mode));
                    col.appendChild(bar);
                } else {
                    const emptyBar = document.createElement('div');
                    emptyBar.className = 'timeline-bar-empty';
                    col.appendChild(emptyBar);
                }

                barsRow.appendChild(col);

                // Label cell (separate row, always visible)
                const labelCell = document.createElement('div');
                labelCell.className = 'timeline-label-cell';
                const label = document.createElement('span');
                label.className = 'timeline-label';
                label.textContent = this._shortLabel(bucket.label, index);
                labelCell.appendChild(label);
                labelsRow.appendChild(labelCell);
            });

            chart.appendChild(chartRow);
            chart.appendChild(labelsRow);
        },

        // Build date filter params from bucket bounds intersected with any
        // existing date bounds for the active barType, so drilling down never
        // widens an existing filter.
        // Bucket end is exclusive (e.g. 2026-03-16 for the Mar 09 week bucket).
        // Pass the exclusive end date directly when it is the tighter upper
        // bound: ApplyDateRange uses `<=` and SQLite string comparison means
        // '2026-03-15T10:00:00Z' < '2026-03-16' so all items within the bucket
        // are correctly included while items on the next bucket's start date
        // are excluded ('2026-03-16T...' > '2026-03-16').
        // Also drops 'page' param so drill-down always starts at page 1.
        _buildDateParams(bucket, barType) {
            const params = new URLSearchParams(window.location.search);
            TIMELINE_PARAMS.forEach(name => deleteParamCaseInsensitive(params, name));
            deleteParamCaseInsensitive(params, 'page');

            const startDate = bucket.start.slice(0, 10);
            const beforeDate = bucket.end.slice(0, 10);

            const afterKey = barType === 'created' ? 'CreatedAfter' : 'UpdatedAfter';
            const beforeKey = barType === 'created' ? 'CreatedBefore' : 'UpdatedBefore';
            const effectiveAfter = intersectAfterBound(startDate, getParamsCaseInsensitive(params, afterKey));
            const effectiveBefore = intersectBeforeBound(beforeDate, getParamsCaseInsensitive(params, beforeKey));

            deleteParamCaseInsensitive(params, afterKey);
            deleteParamCaseInsensitive(params, beforeKey);
            params.set(afterKey, effectiveAfter);
            params.set(beforeKey, effectiveBefore);
            return params;
        },

        get showAllUrl() {
            const bucket = this.selectedBar !== null ? this.buckets[this.selectedBar] : this._selectedBucket;
            if (!bucket || !this.selectedBarType) return '#';
            const params = this._buildDateParams(bucket, this.selectedBarType);
            return this.defaultView + '?' + params.toString();
        },

        _registerPreviewRefresh() {
            const lightbox = window.Alpine?.store?.('lightbox');
            if (typeof lightbox?.setPreviewRefresh !== 'function') {
                this._previewRefreshRegistered = false;
                return;
            }
            if (!this._previewRefreshFn) {
                this._previewRefreshFn = () => this.refreshPreview();
            }
            lightbox.setPreviewRefresh(this._previewRefreshFn);
            this._previewRefreshRegistered = true;
        },

        _clearPreviewRefresh() {
            if (!this._previewRefreshRegistered) return;
            const lightbox = window.Alpine?.store?.('lightbox');
            if (typeof lightbox?.setPreviewRefresh === 'function') {
                if (!('_previewRefresh' in lightbox) || lightbox._previewRefresh === this._previewRefreshFn) {
                    lightbox.setPreviewRefresh(null);
                }
            }
            this._previewRefreshRegistered = false;
        },

        _handleInlineEditSaved(event) {
            if (this.selectedBar === null && !this._selectedBucket) return;
            const isResourceTimeline =
                this.entityType === 'resources' ||
                this.entityType === 'resource' ||
                this.defaultView === '/resources';
            if (!isResourceTimeline) return;

            const detail = event?.detail || {};
            if (detail.entityType && detail.entityType !== 'resource' && detail.entityType !== 'resources') {
                return;
            }

            const lightbox = window.Alpine?.store?.('lightbox');
            if (lightbox?.isOpen) return;
            if (detail.source === 'lightbox' && this._previewRefreshRegistered) return;

            this.refreshPreview();
        },

        async _loadPreview(bucket, barType, { preserveFocus = false } = {}) {
            // Fetch preview via .body suffix (returns body fragment, no full page layout)
            if (this._previewAborter) {
                this._previewAborter();
                this._previewAborter = null;
            }

            const token = ++this._previewToken;
            const previewEl = preserveFocus ? this.$el?.querySelector?.('.timeline-preview') : null;
            const activeEl = preserveFocus && typeof document !== 'undefined' ? document.activeElement : null;
            const hadPreviewFocus = !!(previewEl && activeEl && previewEl.contains(activeEl));
            const focusedResourceId = hadPreviewFocus
                ? activeEl.closest?.('[data-lightbox-item]')?.dataset?.resourceId || null
                : null;

            const params = this._buildDateParams(bucket, barType);
            deleteParamCaseInsensitive(params, 'pageSize');
            params.set('pageSize', '20');

            try {
                const url = this.defaultView + '.body?' + params.toString();
                const { abort, ready } = abortableFetch(url);
                this._previewAborter = abort;

                const response = await ready;
                if (token !== this._previewToken) return;
                if (!response.ok) throw new Error('HTTP ' + response.status);

                const html = await response.text();
                if (token !== this._previewToken) return;
                this.previewHtml = html;

                const afterRender = () => {
                    if (token !== this._previewToken) return;
                    // Re-initialize lightbox so thumbnail clicks open the gallery
                    window.Alpine?.store?.('lightbox')?.initFromDOM?.();
                    if (hadPreviewFocus && typeof document !== 'undefined') {
                        const currentActive = document.activeElement;
                        const lostFocus = !currentActive || currentActive === document.body || !currentActive.isConnected;
                        if (lostFocus) {
                            const updatedPreview = this.$el?.querySelector?.('.timeline-preview');
                            const escapedId = focusedResourceId
                                ? (typeof CSS !== 'undefined' && typeof CSS.escape === 'function'
                                    ? CSS.escape(focusedResourceId)
                                    : String(focusedResourceId).replace(/"/g, '\\"'))
                                : '';
                            const target = (escapedId && updatedPreview?.querySelector?.(
                                `[data-lightbox-item][data-resource-id="${escapedId}"]`
                            )) || updatedPreview?.querySelector?.('[data-lightbox-item], a[href], button') || this.$el;
                            if (typeof target?.focus === 'function') {
                                target.focus();
                            }
                        }
                    }
                };

                if (typeof this.$nextTick === 'function') {
                    await new Promise((resolve) => this.$nextTick(() => {
                        afterRender();
                        resolve();
                    }));
                } else {
                    afterRender();
                }
            } catch (err) {
                if (err.name !== 'AbortError' && token === this._previewToken) {
                    console.error('Failed to load preview:', err);
                    this.previewHtml = '';
                }
            } finally {
                if (token === this._previewToken) {
                    this._previewAborter = null;
                }
            }
        },

        async refreshPreview() {
            const bucket = this._selectedBucket || (this.selectedBar !== null ? this.buckets[this.selectedBar] : null);
            const barType = this.selectedBarType;
            if (!bucket || !barType) return;

            await Promise.all([
                this._loadPreview(bucket, barType, { preserveFocus: true }),
                this.fetchBuckets({ silent: true }),
            ]);
        },

        async selectBar(index, barType) {
            // Toggle off if clicking same bar
            if (this.selectedBar === index && this.selectedBarType === barType) {
                this.closePreview();
                this.renderChart();
                return;
            }

            const bucket = this.buckets[index];
            if (!bucket) return;

            this.selectedBar = index;
            this.selectedBarType = barType;
            this._selectedBucket = { label: bucket.label, start: bucket.start, end: bucket.end };

            const count = bucket[barType] || 0;
            this.previewTitle = bucket.label + ' \u2014 ' + count + ' ' + barType;
            this.previewTotalCount = count;

            this._registerPreviewRefresh();

            // Re-render chart to update selected state
            this.renderChart();

            await this._loadPreview(bucket, barType);
        },

        _yAxisTicks(maxCount) {
            // Generate ~4 nice round tick values from 0 to maxCount
            if (maxCount <= 0) return [];
            const rough = maxCount / 4;
            const magnitude = Math.pow(10, Math.floor(Math.log10(rough)));
            let nice = [1, 2, 5, 10].find(n => n * magnitude >= rough) * magnitude;
            // Counts are always integers, so enforce a minimum step of 1
            nice = Math.max(1, nice);
            const ticks = [];
            for (let v = 0; v <= maxCount; v += nice) {
                if (v === 0) continue;
                ticks.push({ value: v, label: v >= 1000 ? (v / 1000).toFixed(v % 1000 === 0 ? 0 : 1) + 'k' : String(v) });
            }
            return ticks;
        },

        _shortLabel(label, index) {
            if (this.buckets.length <= 10) return label;

            // Monthly format: "YYYY-MM" -> abbreviated
            const monthMatch = label.match(/^(\d{4})-(\d{2})$/);
            if (monthMatch) {
                const year = monthMatch[1];
                const month = monthMatch[2];
                const prevLabel = index > 0 ? this.buckets[index - 1].label : '';
                const prevYear = prevLabel.slice(0, 4);
                if (index === 0 || year !== prevYear) {
                    return year + '-' + month;
                }
                return month;
            }

            return label;
        },

        closePreview() {
            // Abort any in-flight preview fetch so a slow response can't land
            // after the panel has been closed. Centralized here so every close
            // path (toggle-off, navigation, granularity/mode changes) aborts.
            this._previewToken++;
            if (this._previewAborter) {
                this._previewAborter();
                this._previewAborter = null;
            }
            this._clearPreviewRefresh();
            this.selectedBar = null;
            this.selectedBarType = null;
            this._selectedBucket = null;
            this.previewHtml = '';
            this.previewTitle = '';
            this.previewTotalCount = 0;
        },
    };
}
