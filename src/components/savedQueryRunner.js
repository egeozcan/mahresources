import { errorMessageFromResponse } from '../index.js';
import { getJSONValue } from './freeFields.js';
import { renderResultSetTable } from '../tableMaker.js';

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
            queryId: '',
            status: 'Not run yet.',
        },

        init() {
            const data = this.$el.dataset;
            this.ui.queryId = data.queryId || '';
            this.ui.paramNames = JSON.parse(data.queryParams || '[]');
            const address = new URLSearchParams(location.search);
            this.paramValues = this.ui.paramNames.map(n => address.get('p.' + n) ?? '');
            syncQueryParams(this);
        },

        query() {
            if (this.loading) return;
            syncQueryParams(this);
            this.loading = true;
            this.ui.status = 'Running…';
            fetch('/v1/query/run?id=' + encodeURIComponent(this.ui.queryId), {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify(this.queryParams),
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
                        this.ui.status = rows.length === 0 ? 'No rows returned.' : rows.length + (rows.length === 1 ? ' row' : ' rows');
                    })
                    : errorMessageFromResponse(x).then(message => {
                        this.results = [];
                        this.columns = [];
                        this.rows = [];
                        this.error = { message };
                        this.updated = null;
                        this.resultTable = document.createElement('div');
                        this.ui.status = '';
                    }))
                .catch(e => {
                    this.error = e;
                    this.ui.status = '';
                })
                .finally(() => { this.loading = false; });
        },
    };
}

// syncQueryParams refreshes queryParams from the inputs.
export function syncQueryParams(runner) {
    runner.ui.paramNames.forEach((n, i) => { runner.queryParams[n] = getJSONValue(runner.paramValues[i]); });
}
