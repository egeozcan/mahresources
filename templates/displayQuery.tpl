{% extends "/layouts/base.tpl" %}

{% block body %}
    {% include "/partials/savedSQLWarning.tpl" %}
    <div x-data="{
            resultTable: document.createElement('div'),
            error: null,
            updated: null,
            loading: false,
            results: [],
            columns: [],
            rows: [],
            queryParams: {},
            paramValues: [],
            ui: { paramNames: [], status: 'Not run yet.' },
            init() {
                this.ui.paramNames = JSON.parse(this.$el.dataset.queryParams || '[]');
                const address = new URLSearchParams(location.search);
                this.paramValues = this.ui.paramNames.map(n => address.get('p.' + n) ?? '');
                this.ui.paramNames.forEach((n, i) => this.queryParams[n] = getJSONValue(this.paramValues[i]));
            },
            query() {
                if (this.loading) return;
                this.ui.paramNames.forEach((n, i) => this.queryParams[n] = getJSONValue(this.paramValues[i]));
                this.loading = true
                this.ui.status = 'Running…'
                fetch('/v1/query/run?id={{ query.ID }}', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(this.queryParams) })
                .then(x => x.ok
                    ? x.json().then(json => {
                        // Finding 147: the response is {columns, rows} — the SELECT
                        // list in its own order and one array of values per row. The
                        // header comes from the server's array rather than from
                        // Object.keys() over row objects, which is what could not
                        // carry column order (integer-like keys enumerate first, in
                        // numeric order, whatever the server wrote).
                        const columns = json.columns || [];
                        const rows = json.rows || [];
                        this.resultTable = renderResultSetTable(columns, rows);
                        this.error = null;
                        this.updated = new Date();
                        this.columns = columns;
                        // `results` stays an array of row objects: a saved query's
                        // Template is user-authored HTML that iterates it, and those
                        // templates predate this endpoint's shape. It is a lossy
                        // convenience view — a repeated column name keeps only its
                        // last value — so anything that needs the exact result set
                        // reads `columns` and `rows`.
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
                        this.resultTable = document.createElement('div')
                        this.ui.status = ''
                    }))
                .catch(e => { this.error = e; this.ui.status = '' })
                .finally(() => this.loading = false)
            }
        }"
        data-query-params='{{ query.Parameters|json }}'>
        {# The description spans the column at body size here: prose's 65ch cap and lg:prose-xl made a one-line summary narrower than and twice the size of the panels below. #}
        <div class="query-description">
            {% include "/partials/description.tpl" with description=query.Description descriptionEntity=query descriptionEditUrl="/v1/query/editDescription" descriptionEditId=query.ID preview=false %}
        </div>
        <div class="query-sql-header flex items-center justify-between gap-2 mt-4 mb-2">
            <span class="text-xs font-mono uppercase tracking-wide text-stone-600">SQL</span>
        </div>
        {# No whitespace around the value: the block is pre-wrap, so an indent or newline here shows as a blank first line. #}
        <code x-ref="query" class="query-code">{{ query.Text }}</code>
        {% if !query.HasText %}
        <p role="note" class="rounded-md bg-amber-50 border border-amber-200 p-3 text-sm text-amber-800 font-mono mb-4">This query has no SQL yet. Use Edit to add it.</p>
        {% elif !canRunQueries %}
        <p role="note" class="rounded-md bg-amber-50 border border-amber-200 p-3 text-sm text-amber-800 font-mono mb-4">This account can't run saved SQL: {{ cannotRunReason }}.</p>
        {% else %}
        {# A plain GET form, so Enter submits natively; before Alpine loads it reloads the page with the values filled. The hidden id input shadows form.id. #}
        <form class="query-run-form bg-white border border-stone-200 rounded-md p-4 mb-4" method="get" action="/query"
              @submit.prevent="query()"
              @input="ui.paramNames.forEach((n, i) => queryParams[n] = getJSONValue(paramValues[i]))">
            <input type="hidden" name="id" value="{{ query.ID }}">
            {% if paramFields %}
            <fieldset class="min-w-0" aria-describedby="query-run-help">
                <legend class="text-xs font-mono uppercase tracking-wide text-stone-600 mb-2">Parameters</legend>
                <div class="grid gap-3 sm:grid-cols-2">
                    {% for field in paramFields %}
                    <div class="min-w-0">
                        <label for="query-param-input-{{ forloop.Counter0 }}" class="block text-sm font-mono font-medium text-stone-800 mb-1 wrap-anywhere">{{ field.Name }}</label>
                        <input type="text" id="query-param-input-{{ forloop.Counter0 }}" name="p.{{ field.Name }}" value="{{ field.Value }}"
                               x-model="paramValues[{{ forloop.Counter0 }}]"
                               autocomplete="off" spellcheck="false" autocapitalize="none"
                               class="w-full border border-stone-300 rounded-md px-3 py-2 text-sm font-mono focus:ring-amber-600 focus:border-amber-600">
                    </div>
                    {% endfor %}
                </div>
                <p id="query-run-help" class="mt-3 text-xs text-stone-600">Numbers, true/false and null are converted; write dates as YYYY-MM-DD; wrap a value in double quotes to send it as text. Values are kept in the page address, so a bookmark reopens them.</p>
            </fieldset>
            {% endif %}
            <div class="flex flex-wrap items-center gap-x-3 gap-y-2{% if paramFields %} mt-4{% endif %}">
                <button type="submit" id="query-run-button"
                        :aria-disabled="loading ? 'true' : null"
                        class="inline-flex items-center px-4 py-2 border border-stone-300 rounded-md shadow-sm text-sm font-mono font-medium text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600 cursor-pointer">Run</button>
                <p class="query-status text-sm text-stone-700 font-mono" role="status"><span x-text="ui.status">Not run yet.</span></p>
            </div>
        </form>
        {% endif %}
        <template x-if="!loading">
            <div>
                {# Runs first in every freshly mounted block, before the Template below, as it did from the Run button that used to live here. #}
                <span hidden x-effect="$refs.output.replaceChildren(resultTable)"></span>
                <template x-if="!error && results && results.length > 0">
                    <div class="result-container mt-2 mb-2">
                        {% autoescape off %}
                        {{ query.Template }}
                        {% endautoescape %}
                    </div>
                </template>
                {# Finding 24: this box was overflow-x:visible around a table  #}
                {# with width:100%, so 16 columns were crushed into 790px —    #}
                {# header cells wrapped to one character per line, 269px tall — #}
                {# while a third of the page sat empty. It scrolls now, and per #}
                {# the finding-13 pattern the scroller is reachable by Tab and  #}
                {# named, but only once it holds a table: a permanently         #}
                {# focusable empty box is a tab stop that leads nowhere.        #}
                {# Gated on columns, not rows: finding 147's shape names the    #}
                {# columns even for an empty result, so a header-only table is  #}
                {# drawn — and a wide one still needs to scroll.                #}
                <div class="query-results output mt-2"
                     x-ref="output"
                     :tabindex="columns && columns.length > 0 ? '0' : null"
                     :role="columns && columns.length > 0 ? 'region' : null"
                     :aria-label="columns && columns.length > 0 ? 'Query results table, scrolls horizontally' : null"></div>
                <p class="mt-2 text-sm text-stone-600 font-mono" x-show="columns && columns.length > 0 && rows.length === 0">No rows returned.</p>
                <template x-if="error">
                    <div class="query-error rounded-md bg-red-50 p-4 mt-2" role="alert">
                        <div class="flex">
                            <div class="flex-shrink-0">
                                <svg class="h-5 w-5 text-red-400" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true">
                                    <path fill-rule="evenodd" d="M10 18a8 8 0 100-16 8 8 0 000 16zM8.707 7.293a1 1 0 00-1.414 1.414L8.586 10l-1.293 1.293a1 1 0 101.414 1.414L10 11.414l1.293 1.293a1 1 0 001.414-1.414L11.414 10l1.293-1.293a1 1 0 00-1.414-1.414L10 8.586 8.707 7.293z" clip-rule="evenodd" />
                                </svg>
                            </div>
                            <div class="ml-3 min-w-0">
                                <p class="text-sm font-medium text-red-800">Query failed</p>
                                <p class="text-sm text-red-700 font-mono wrap-anywhere" x-text="(error.message || 'unknown error')"></p>
                            </div>
                        </div>
                    </div>
                </template>
            </div>
        </template>

        <template x-if="loading">
            <div class="flex items-center justify-start space-x-2 motion-safe:animate-pulse" aria-hidden="true">
                <div class="w-8 h-8 bg-amber-400 rounded-full"></div>
                <div class="w-8 h-8 bg-amber-400 rounded-full"></div>
                <div class="w-8 h-8 bg-amber-400 rounded-full"></div>
            </div>
        </template>
    </div>
{% endblock %}

{% block sidebar %}

{% endblock %}
