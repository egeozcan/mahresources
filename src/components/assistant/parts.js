// The pieces of an answer that are more than text.
import { cleanDraftHtml } from '../draftPreviewClean.js';
import { mrqlChart } from '../mrqlChart.js';
import { buildCsv, slugify } from '../queryResultCsv.js';
import { staticFrameDocument } from '../templatePreviewRender.js';

/** The mrqlChart of a chart part: its rows are arrays in the order of their columns. */
export function assistantChart() {
    const chart = mrqlChart();
    const init = chart.init;
    chart.init = function () {
        const { chart: columnInfo, rows } = this.part;
        this.$el.dataset.chartResult = JSON.stringify({
            columnInfo,
            rows: rows.map((row) => Object.fromEntries(columnInfo.map((column, i) => [column.name, row[i]]))),
        });
        init.call(this);
    };
    return chart;
}

/** A table whose headings sort it. */
export function assistantTable(of) {
    return {
        by: -1,
        down: false,

        sort(column) {
            this.down = this.by === column && !this.down;
            this.by = column;
        },

        order(column) {
            if (this.by !== column) return 'none';
            return this.down ? 'descending' : 'ascending';
        },

        get sorted() {
            if (this.by < 0) return of.rows;
            return of.rows.toSorted((a, b) => compareCells(a[this.by], b[this.by]) * (this.down ? -1 : 1));
        },
    };
}

/** Numbers by their value, all else as text; empty cells come first. */
export function compareCells(a, b) {
    if (typeof a === 'number' && typeof b === 'number') return a - b;
    return String(a ?? '').localeCompare(String(b ?? ''), undefined, { numeric: true });
}

/**
 * The document of a page of HTML the assistant wrote, for a frame without scripts. The page
 * is rebuilt from an allow-list and its frame may load nothing from outside.
 */
export function htmlDocument(source) {
    const css = [...new DOMParser().parseFromString(source, 'text/html').querySelectorAll('style')].map((style) => style.textContent).join('\n');
    return staticFrameDocument(cleanDraftHtml(source).html, css);
}

function download(name, type, text) {
    const link = document.createElement('a');
    link.href = URL.createObjectURL(new Blob([text], { type }));
    link.download = name;
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href), 1000);
}

export function downloadTable(part) {
    download(`${slugify(part.title, 'table')}.csv`, 'text/csv', buildCsv(part.columns, part.rows));
}

export function downloadPage(part) {
    download(`${slugify(part.title, 'page')}.html`, 'text/html', part.source);
}
