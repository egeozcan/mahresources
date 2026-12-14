import { errorMessageFromResponse } from '../index.js';
import { getJSONValue } from './freeFields.js';
import { renderResultSetTable } from '../tableMaker.js';
import { copyText } from './copyText.js';
import { buildCsv, slugify } from './queryResultCsv.js';

// savedQueryRunner runs a saved SQL query from its page (displayQuery.tpl).
//
// A saved query's Template is user HTML rendered inside this scope after every
// successful run, so the names it can read are a contract: resultTable, error,
// updated, loading, results, columns, rows and queryParams keep the names,
// shapes and timing they had in the inline runner this replaced. Everything the
// page adds lives under `ui` (plus the inputs' `paramValues`), so a Template's
// scope grows by two names.
export function savedQueryRunner() {
    return {
        resultTable: document.createElement('div'),
        error: null,
        updated: null,
        loading: false,
        results: [],
        columns: [],
        rows: [],
        // name -> getJSONValue(input), "" before any input, as the inline
        // runner's @input kept it.
        queryParams: {},
        // One entry per parameter input, by index: names may be `constructor`
        // or `__proto__`, which must never become object keys here.
        paramValues: [],
        ui: {
            paramNames: [],
            canRun: false,
            queryId: '',
            queryName: '',
            // Spoken by the role=status line; statusDetail beside it is for the eye.
            status: 'Not run yet.',
            statusDetail: '',
            copyStatus: '',
            copyTimer: null,
            csvStatus: '',
            csvTimer: null,
            autoRunDone: false,
            abort: null,
            _root: null,
        },

        init() {
            this.ui._root = this.$el;
            const data = this.$el.dataset;
            this.ui.queryId = data.queryId || '';
            this.ui.queryName = data.queryName || '';
            this.ui.canRun = data.canRun === 'true';
            this.ui.paramNames = JSON.parse(data.queryParams || '[]');
            const address = new URLSearchParams(location.search);
            this.paramValues = this.ui.paramNames.map(n => address.get('p.' + n) ?? '');
            syncQueryParams(this);
            if (address.get('run') === '1') this.$nextTick(() => arrive(this, address));
        },

        query() {
            if (this.loading || !this.ui.canRun) return;
            syncQueryParams(this);
            const empties = this.paramValues.filter(v => String(v ?? '') === '').length;
            const controller = new AbortController();
            this.ui.abort = controller;
            this.error = null;
            this.loading = true;
            setStatus(this, 'Running… Press Escape to cancel.', '');
            const started = performance.now();
            let outcome = 'failed';
            let done = ['', ''];
            fetch('/v1/query/run?id=' + encodeURIComponent(this.ui.queryId), {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify(this.queryParams),
                signal: controller.signal,
            })
                .then(x => x.ok
                    ? x.json().then(json => {
                        // Finding 147: the response is {columns, rows}, the SELECT
                        // list in its own order and one array of values per row.
                        // The header comes from the server's array rather than
                        // from Object.keys() over row objects, which could not
                        // carry column order.
                        const columns = json.columns || [];
                        const rows = json.rows || [];
                        this.resultTable = renderResultSetTable(columns, rows);
                        this.error = null;
                        this.updated = new Date();
                        this.columns = columns;
                        // `results` stays an array of row objects: Templates
                        // iterate it and predate this endpoint's shape. A repeated
                        // column name keeps only its last value there, so anything
                        // that needs the exact result set reads columns and rows.
                        this.rows = rows;
                        this.results = rows.map(row => Object.fromEntries(columns.map((c, i) => [c, row[i]])));
                        window.results = this.results;
                        outcome = 'ok';
                        const seconds = ((performance.now() - started) / 1000).toFixed(2);
                        let text = rows.length === 0
                            ? 'No rows returned · ' + seconds + ' s'
                            : rows.length + (rows.length === 1 ? ' row' : ' rows') + ' · ' + seconds + ' s';
                        if (empties > 0) text += ' · ' + empties + (empties === 1 ? ' empty value' : ' empty values');
                        done = [text, ' round trip · ' + this.updated.toLocaleTimeString([], { hour12: false })];
                    })
                    : errorMessageFromResponse(x).then(message => {
                        this.results = [];
                        this.columns = [];
                        this.rows = [];
                        this.error = { message };
                        this.updated = null;
                        this.resultTable = document.createElement('div');
                    }))
                .catch(e => {
                    if (e && e.name === 'AbortError') {
                        outcome = 'cancelled';
                        return;
                    }
                    this.error = e;
                })
                .finally(() => {
                    this.loading = false;
                    this.ui.abort = null;
                    if (outcome !== 'cancelled') rememberValues(this);
                    if (outcome === 'cancelled') {
                        setStatus(this, 'Run cancelled.', '');
                    } else if (outcome === 'failed') {
                        // The alert speaks for a failure.
                        setStatus(this, '', '');
                    } else {
                        // Said once loading is off, so the toolbar and Jump to
                        // results exist by the time the count is announced.
                        setStatus(this, done[0], done[1]);
                        this.$nextTick(() => revealResults(this.ui._root));
                    }
                });
        },

        // Cmd/Ctrl+Enter runs and Escape cancels, from the page body or the run
        // form only: in an editor, a dialog or the results toolbar the keys keep
        // their own meaning.
        onKeydown(e) {
            if (e.defaultPrevented) return;
            const t = e.target;
            const here = t === document.body
                || (t instanceof Element && this.ui._root && this.ui._root.contains(t) && t.closest('form.query-run-form'));
            if (!here) return;
            if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && !e.isComposing) {
                if (!this.ui.canRun) return;
                e.preventDefault();
                this.query();
            } else if (e.key === 'Escape' && this.loading && this.ui.abort) {
                e.preventDefault();
                this.ui.abort.abort();
            }
        },

        copySql() {
            const code = this.ui._root.querySelector('code.query-code');
            copyText(code ? code.textContent : '').then(ok => flash(this.ui, 'copy', ok ? 'SQL copied' : 'Copy failed'));
        },

        copyCsv() {
            copyText(buildCsv(this.columns, this.rows)).then(ok => flash(this.ui, 'csv', ok ? 'CSV copied' : 'Copy failed'));
        },

        exportCsv() {
            const blob = new Blob([buildCsv(this.columns, this.rows)], { type: 'text/csv;charset=utf-8' });
            const url = URL.createObjectURL(blob);
            const a = document.createElement('a');
            a.href = url;
            a.download = slugify(this.ui.queryName, 'query-' + this.ui.queryId) + '.csv';
            document.body.appendChild(a);
            a.click();
            a.remove();
            setTimeout(() => URL.revokeObjectURL(url), 1000);
        },

        jumpToResults() {
            const box = this.ui._root.querySelector('#query-output');
            if (box) box.focus();
        },
    };
}

// arrive handles a link with run=1 (a card's Run): with a value for every
// parameter it runs at once; otherwise it focuses the first input the link
// left out and says what to do. It runs once per page load.
function arrive(runner, address) {
    if (runner.ui.autoRunDone || !runner.ui.canRun) return;
    runner.ui.autoRunDone = true;
    const missing = runner.ui.paramNames.findIndex(n => !address.has('p.' + n));
    if (missing < 0) {
        const button = runner.ui._root.querySelector('#query-run-button');
        if (button && (document.activeElement === document.body || document.activeElement === null)) button.focus();
        runner.query();
        return;
    }
    const input = runner.ui._root.querySelector('#query-param-input-' + missing);
    if (input) input.focus();
    setStatus(runner, 'Enter a value for ' + runner.ui.paramNames[missing] + ', then press Enter.', '');
}

// rememberValues writes the values just run into the page address (p.NAME),
// so reload, Back and bookmarks reopen them. It drops run=1, so neither ever
// runs the query again by itself, and keeps any #fragment.
function rememberValues(runner) {
    const address = new URLSearchParams();
    address.set('id', runner.ui.queryId);
    runner.ui.paramNames.forEach((n, i) => address.append('p.' + n, String(runner.paramValues[i] ?? '')));
    history.replaceState(history.state, '', location.pathname + '?' + address.toString() + location.hash);
}

// setStatus sets the spoken status line. Text equal to what it already says is
// cleared and set again on the next frame, so a repeated run is announced.
export function setStatus(runner, text, detail) {
    runner.ui.statusDetail = detail;
    if (text !== '' && text === runner.ui.status) {
        runner.ui.status = '';
        requestAnimationFrame(() => { runner.ui.status = text; });
        return;
    }
    runner.ui.status = text;
}

function flash(ui, which, text) {
    clearTimeout(ui[which + 'Timer']);
    ui[which + 'Status'] = text;
    ui[which + 'Timer'] = setTimeout(() => { ui[which + 'Status'] = ''; }, 2000);
}

// revealResults scrolls the Results header into view when it is off screen,
// without moving focus.
function revealResults(root) {
    const header = root && root.querySelector('.query-toolbar');
    if (!header) return;
    const box = header.getBoundingClientRect();
    if (box.top >= 0 && box.bottom <= window.innerHeight) return;
    const reduce = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    header.scrollIntoView({ block: 'nearest', behavior: reduce ? 'auto' : 'smooth' });
}

// syncQueryParams refreshes queryParams from the inputs. Object.fromEntries
// makes every name an own key, `__proto__` included, which a plain assignment
// would turn into a prototype change and drop from the request body.
export function syncQueryParams(runner) {
    runner.queryParams = Object.fromEntries(runner.ui.paramNames.map((n, i) => [n, getJSONValue(runner.paramValues[i])]));
}
