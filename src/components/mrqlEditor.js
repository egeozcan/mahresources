import { replaceMRQLSort } from '../utils/mrqlListQuery.js';
import * as userSettings from '../userSettings.js';
import { focusOn, parkFocus } from '../utils/focus.js';
import { noteListRender } from '../utils/listContainer.js';
import { askToConfirm } from './confirmDialog.js';
import { createLiveRegion } from '../utils/ariaLiveRegion.js';
import { createMRQLHints } from '../utils/mrqlHints.js';
import { followsFinishedPart, insertText, stillTyping, writtenOption } from '../utils/mrqlSuggestions.js';

// The CodeMirror completion result for the server's suggestions. wordFrom is
// where the word at the cursor starts, before the text up to the cursor.
export function completionResult(suggestions, wordFrom, before = '') {
  if (!suggestions || suggestions.length === 0) return null;
  // Inside the closing quote a finished name is still a choice: accepting it
  // takes the cursor behind the quote.
  const optional = followsFinishedPart(suggestions, before.slice(wordFrom))
    || writtenOption(suggestions, before.slice(suggestions[0].from ?? wordFrom)) >= 0;
  const result = {
    from: wordFrom,
    // Findings 22 and 160: this used to be `label: s.label || s.value`.
    // The server's `label` is a human *description* ("relation count",
    // "full-text search"), so the list showed four indistinguishable
    // "relation count" rows, activating one inserted a token that had
    // never been displayed, and, because CodeMirror filters options by
    // their label, typing `tags.c` matched nothing at all and the
    // popup refused to open (finding 160 is the same defect, not a
    // separate one). The label is the token that will be inserted; the
    // description is secondary detail.
    options: suggestions.map((s) => ({
      label: s.value,
      apply: insertText(s, before.slice(0, s.from ?? wordFrom)),
      detail: s.label || undefined,
      type: s.type === 'keyword' ? 'keyword'
        : s.type === 'field' ? 'property'
        : s.type === 'operator' ? 'operator'
        : s.type === 'entity_type' ? 'type'
        : 'text',
      ...(optional && { optional }), // not to be chosen by Enter alone
    })),
  };
  // Real names carry the range they replace, the same for all of them, and
  // come matched and ranked: CodeMirror must not filter them again.
  const { from, to } = suggestions[0];
  if (from !== undefined && to !== undefined) {
    Object.assign(result, { from, to, filter: false });
  } else {
    // Among equal matches CodeMirror sorts by label; the server's order means
    // something (-7d before -30d). The boost only breaks ties.
    result.options.forEach((option, i) => { option.boost = -i / 1000; });
  }
  return result;
}

// A number with an optional unit suffix (MB, KB, GB), or a relative date: -7d, +2w.
export const MRQL_NUMBER = /^[-+]?\d+(\.\d+)?\s*(MB|KB|GB|TB|ms|[smhdwy])?/i;

export function mrqlEditor() {
  return {
    view: null,
    langCompartment: null,

    // UI state
    showDocs: false,
    showSaveDialog: false,
    executing: false,
    validationError: '',
    // Advice about a valid query, from the same validation response.
    hints: [],
    _hintState: null,
    _hintRegion: null,
    error: '',
    generationPrompt: '',
    generating: false,
    generationError: '',
    generationStatus: '',
    generatedQuery: '',
    generatedExplanation: '',
    generatedValid: null,
    generatedErrors: [],

    // Results
    result: null,
    executedQuery: null,
    displayPage: 1,
    // Selected ids a refresh will put back once its cards register (see execute).
    _keptSelection: null,
    bucketOffsets: {1:0},
    bucketItemOffsets: {1:0},
    sortOrder: '',
    queryOrderQuery: null,
    displaySize: 25,
    listLayout: 'cards',

    entitiesFor(type) {
      if (!this.result || this.result.mode) return [];
      return this.result[type === 'resource' ? 'resources' : type === 'note' ? 'notes' : 'groups'] || [];
    },
    hasEntityResults(type) {
      return this.result?.mode === 'bucketed' ? this.result.entityType === type : this.entitiesFor(type).length > 0;
    },
    resetSelections() {
      if (typeof window === 'undefined') return;
      for (const type of ['resource','note','group']) window.Alpine?.store('selection:mrql-' + type)?.reset?.();
    },
    selectedIdsByType() {
      const kept = {};
      for (const type of ['resource','note','group']) {
        const ids = window.Alpine?.store('selection:mrql-' + type)?.selectedIds;
        if (ids?.size) kept[type] = [...ids];
      }
      return kept;
    },
    mergeSelections(a, b) {
      const merged = {...(a || {})};
      for (const [type, ids] of Object.entries(b)) merged[type] = [...new Set([...(merged[type] || []), ...ids])];
      return merged;
    },
    restoreSelections(kept) {
      for (const [type, ids] of Object.entries(kept)) window.Alpine?.store('selection:mrql-' + type)?.restoreSelection?.(ids);
    },
    refreshForCompletedAction(job) {
      if (!this.executedQuery || !this.executedEntityTypes?.includes(job?.entityType)) return;
      const snapshot = this.executedQuery;
      const stamp = JSON.stringify([snapshot.query, snapshot.params]);
      clearTimeout(this._actionRefreshTimer);
      const refresh = () => {
        if (JSON.stringify([this.executedQuery?.query, this.executedQuery?.params]) !== stamp) return;
        // A later query takes precedence. If the same query is already being
        // refreshed, let it finish before collecting the last job's changes.
        if (this.executing) {
          if (this._inflightExecuteStamp === stamp) this._actionRefreshTimer = setTimeout(refresh, 100);
          return;
        }
        void this.execute({pushState:false, snapshot:this.executedQuery, displayPage:this.displayPage});
      };
      this._actionRefreshTimer = setTimeout(refresh, 100);
    },
    connectSelections() {
      if (typeof window === 'undefined') return;
      const snapshot = this.executedQuery;
      for (const type of ['resource','note','group']) {
        const selection = window.Alpine?.store('selection:mrql-' + type);
        if (!selection) continue;
        selection.queryTarget = snapshot;
        selection.refresh = () => {
          // A mutation can finish after the reader has started another Run or
          // page request. Its old callback must never abort that newer request.
          if (this.executedQuery !== snapshot || this.executing) return;
          // A refresh (the media viewer's, after a save that landed once it closed) must not
          // take away cards the reader has selected since.
          return this.execute({pushState:false, snapshot, displayPage:this.displayPage, preserveSelection:true});
        };
      }
    },
    async executeFromResultControl(options) {
      const control = typeof document === 'undefined' ? null : document.activeElement?.dataset.mrqlResultControl;
      const pending = this.execute(options);
      const requestId = this._executeRequestId;
      await pending;
      if (!control) return;
      this.$nextTick(() => {
        // Do not steal focus if the reader moved elsewhere during the request,
        // or if another request has taken over the results.
        if (requestId !== this._executeRequestId || document.activeElement !== document.body) return;
        const target = document.querySelector(`[data-mrql-result-control="${control}"]`);
        if (!focusOn(target)) parkFocus(document.querySelector('[data-mrql-page-status], [data-testid="mrql-execution-error"]'));
      });
    },
    changePage(page) {
      return this.executeFromResultControl({pushState:false, snapshot:this.executedQuery, displayPage:page, reuseResult:true});
    },
    changePageSize(size) {
      this.displaySize = size;
      this.bucketOffsets = {1:0};
      this.bucketItemOffsets = {1:0};
      return this.changePage(1);
    },
    sortResults(order) {
      if (!this.executedQuery) return;
      this.queryOrderQuery ??= this.executedQuery.query;
      this.sortOrder = order;
      const snapshot = {query: order ? replaceMRQLSort(this.queryOrderQuery, order) : this.queryOrderQuery, params: this.executedQuery.params};
      this.setQuery(snapshot.query);
      this.bucketOffsets = {1:0};
      this.bucketItemOffsets = {1:0};
      return this.executeFromResultControl({snapshot});
    },

    get pageEntries() {
      const total = this.result?.mode === 'bucketed'
        ? Math.max(this.displayPage, ...Object.keys(this.bucketOffsets).map(Number))
        : Math.max(1, Math.ceil((this.result?.listPage?.total || 0) / this.displaySize));
      const pages = [...new Set([1, total, this.displayPage-2, this.displayPage-1, this.displayPage, this.displayPage+1, this.displayPage+2])]
        .filter(page => page >= 1 && page <= total).sort((a,b) => a-b);
      return pages.flatMap((page,index) => index && page > pages[index-1]+1 ? [null,page] : [page]);
    },

    // Package 4: parameter placeholders ($name) derived from the validate
    // response, plus their current values. paramValues is preserved while the
    // placeholder set is unchanged.
    params: [],
    paramValues: {},

    // Package 4: EXPLAIN panel state.
    explainResult: null,
    showExplain: false,
    explaining: false,

    // Package 4: export in-flight flag.
    exporting: false,

    // BH-013: banner state, driven by the response's default_limit_applied flag.
    defaultLimitApplied: false,
    appliedLimit: 0,

    // Findings 23/46: the stamp of the request each panel belongs to — see
    // panelStamp(), which is the query text *and* the parameter values it was
    // bound with. Neither panel was ever invalidated, so an Explain of one query
    // sat above the results of another and nothing on screen said which was
    // which. Whichever panel does not describe the request going out is cleared
    // before it does.
    resultQuery: '',
    explainQuery: '',

    // Save dialog
    saveName: '',
    saveDescription: '',
    saveError: '',

    // BH-012: tracks the saved query currently loaded into the editor so Save
    // can branch between PUT (update) and POST (create). Cleared when the
    // editor content diverges from the loaded query (handled via watcher).
    loadedSavedQueryId: null,
    loadedSavedQueryName: '',

    // Saved queries (initialized from server-rendered JSON, or fetched)
    savedQueries: [],

    // Query history (server-backed user setting "mrqlHistory")
    history: [],
    // Gate persistence until the server history has hydrated, so queries run before the
    // load resolves are merged with — not overwritten onto — the saved history.
    _historyLoaded: false,

    // Validation debounce timer
    _validateTimer: null,
    _validateController: null,
    _validateRequestId: 0,
    _executeController: null,
    _executeRequestId: 0,
    _explainController: null,
    _explainRequestId: 0,
    // The panelStamp() each in-flight request was started for, so the other
    // operation can tell whether it describes the same request — see
    // abandonStaleCompanionRequest.
    _inflightExecuteStamp: '',
    _inflightExplainStamp: '',
    _generationRequestId: 0,
    _generationEditorSnapshot: '',

    get totalCount() {
      if (!this.result) return 0;
      if (this.result.mode === 'aggregated') return this.result.rows?.length || 0;
      if (this.result.mode === 'bucketed') {
        return (this.result.groups || []).reduce((sum, g) => sum + (g.items?.length || 0), 0);
      }
      return (this.result.resources?.length || 0)
        + (this.result.notes?.length || 0)
        + (this.result.groups?.length || 0);
    },

    // Findings 125/158: the heading always used the plural form, so a one-row
    // result read "Results (1 items)".
    get resultCountLabel() {
      if (!this.result) return '';
      const n = !this.result.mode && this.result.listPage ? this.result.listPage.total : this.totalCount;
      if (this.result.mode === 'aggregated') return `(${n} ${n === 1 ? 'row' : 'rows'})`;
      if (this.result.mode === 'bucketed') {
        const g = this.result.listPage?.total ?? this.result.groups?.length ?? 0;
        if (this.result.listPage) return `(${g} ${g === 1 ? 'group' : 'groups'}, ${n} ${n === 1 ? 'item' : 'items'} on this page)`;
        return `(${g} ${g === 1 ? 'group' : 'groups'}, ${n} ${n === 1 ? 'item' : 'items'})`;
      }
      return `(${n} ${n === 1 ? 'item' : 'items'})`;
    },

    // The bucket key badges used to render `x-for="(val, key) in bucket.key"`,
    // which is Object.keys over an object Go wrote from a map — and
    // encoding/json sorts map keys. So `GROUP BY width, height` and
    // `GROUP BY height, width` produced byte-identical badge rows, discarding
    // the order the author wrote. `result.keyColumns` carries that order now,
    // the same list the CSV export's header has always led with.
    //
    // Ordering, not filtering: a bucket keyed on a relation field also carries a
    // `<field>_id` entry the server adds so two same-named groups stay
    // distinguishable, and that is not a group-by column. Named columns come
    // first, in the author's order; anything else keeps its place after them, so
    // no badge that used to be shown disappears.
    bucketKeyOrder(bucket) {
      const key = bucket?.key;
      if (!key) return [];
      const present = Object.keys(key);
      const named = Array.isArray(this.result?.keyColumns) ? this.result.keyColumns : [];
      const ordered = named.filter((k) => present.includes(k));
      return [...ordered, ...present.filter((k) => !ordered.includes(k))];
    },

    // Finding 125: the default-limit banner fired whenever the server applied a
    // default LIMIT, which is *every* query without an explicit one — so a
    // full-width yellow warning saying "add LIMIT / OFFSET to paginate" sat over
    // a single-row result that had not been truncated. The limit can only have
    // cut something off when the row count actually reached it.
    get resultsTruncated() {
      if (!this.defaultLimitApplied || !this.appliedLimit) return false;
      return (this.result?.listPage && !this.result.mode ? this.result.listPage.total : this.totalCount) >= this.appliedLimit;
    },

    // BH-012: surface the Update affordance only when a saved query is loaded
    // and the editor has a non-empty, valid query.
    get canUpdate() {
      if (!this.loadedSavedQueryId) return false;
      if (this.validationError) return false;
      return this.getQuery().trim().length > 0;
    },

    async init() {
      this._actionCompletedHandler = (event) => this.refreshForCompletedAction(event.detail);
      window.addEventListener('plugin-action-completed', this._actionCompletedHandler);
      // Load MRQL history from the server-backed user-settings store (non-blocking so the
      // editor renders immediately; history fills in reactively when it resolves).
      userSettings.whenLoaded().then(() => {
        const stored = userSettings.get('mrqlHistory');
        if (Array.isArray(stored) && stored.length) {
          // Merge any queries run before load with the stored history (current first).
          this.history = [...this.history, ...stored]
            .filter((q, i, a) => a.indexOf(q) === i)
            .slice(0, 20);
        }
        this._historyLoaded = true;
        // Persist the merge if the user already ran a query before load resolved.
        if (this.history.length) userSettings.set('mrqlHistory', this.history);
      });

      // Fetch saved queries
      this.fetchSavedQueries();

      const container = this.$refs.editorContainer;

      // Lazy-load CodeMirror core modules
      const [
        { EditorView, keymap, lineNumbers, highlightActiveLine, highlightActiveLineGutter, drawSelection },
        { EditorState, Compartment },
        { defaultKeymap, history, historyKeymap, indentWithTab },
        { syntaxHighlighting, defaultHighlightStyle, bracketMatching, indentOnInput, StreamLanguage },
        { autocompletion, closeBrackets, closeBracketsKeymap, currentCompletions, selectedCompletionIndex, setSelectedCompletion },
      ] = await Promise.all([
        import('@codemirror/view'),
        import('@codemirror/state'),
        import('@codemirror/commands'),
        import('@codemirror/language'),
        import('@codemirror/autocomplete'),
      ]);

      this.langCompartment = new Compartment();

      // MRQL keywords and operators for syntax highlighting
      const mrqlKeywords = new Set([
        'AND', 'OR', 'NOT', 'IN', 'IS', 'EMPTY', 'NULL',
        'ORDER', 'BY', 'ASC', 'DESC', 'LIMIT', 'OFFSET',
        'TEXT', 'TYPE', 'BETWEEN', 'GROUP', 'HAVING', 'SCOPE',
        'SIMILAR', 'TO', 'WITHIN', 'RANDOM', 'RANK', 'DISTINCT',
      ]);
      // Aggregate and group-key function names. Like the server lexer, they
      // are keywords only when the next non-space character is "(", so a
      // field called `median` or `bin` stays an ordinary name.
      const mrqlFunctionWords = new Set([
        'COUNT', 'SUM', 'AVG', 'MIN', 'MAX', 'MEDIAN', 'PERCENTILE', 'IQR',
        'STDDEV', 'STDDEV_POP', 'VARIANCE', 'VARIANCE_POP',
        'PERCENT', 'COUNT_IF', 'PERCENT_IF', 'BIN',
      ]);

      const mrqlLang = StreamLanguage.define({
        token(stream) {
          // Skip whitespace
          if (stream.eatSpace()) return null;

          // Quoted strings
          if (stream.match('"')) {
            while (!stream.eol()) {
              if (stream.next() === '"') break;
            }
            return 'string';
          }

          if (stream.match(MRQL_NUMBER)) {
            return 'number';
          }

          // Operators
          if (stream.match(/^[!~]=?|^[><=]+/)) {
            return 'operator';
          }

          // Parentheses / brackets
          if (stream.match(/^[()]/)) {
            return 'bracket';
          }

          // Comma
          if (stream.match(',')) {
            return 'punctuation';
          }

          // Words — check if keyword
          if (stream.match(/^[a-zA-Z_][a-zA-Z0-9_.]*/, true)) {
            const word = stream.current();
            if (mrqlKeywords.has(word.toUpperCase())) {
              return 'keyword';
            }
            if (mrqlFunctionWords.has(word.toUpperCase()) && stream.match(/^\s*\(/, false)) {
              return 'keyword';
            }
            return 'variableName';
          }

          // Fallback: advance one character
          stream.next();
          return null;
        },
      });

      // Autocompletion source that calls the server
      const mrqlCompletion = async (context) => {
        const pos = context.pos;
        const doc = context.state.doc.toString();

        // Find the word being typed
        const word = context.matchBefore(/[a-zA-Z_.]*/);
        if (!word && !context.explicit) return null;

        const controller = new AbortController();
        context.addEventListener('abort', () => controller.abort());
        try {
          const resp = await fetch('/v1/mrql/complete', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ query: doc, cursor: pos }),
            signal: controller.signal,
          });
          if (controller.signal.aborted || !resp.ok) return null;
          const data = await resp.json();
          // A list must not open once the reader has gone elsewhere.
          if (controller.signal.aborted || !self.view?.hasFocus) return null;
          return completionResult(data.suggestions, word ? word.from : pos, doc.slice(0, pos));
        } catch (err) {
          if (err?.name !== 'AbortError') return null;
          return null;
        }
      };

      const self = this;

      const extensions = [
        lineNumbers(),
        highlightActiveLine(),
        highlightActiveLineGutter(),
        drawSelection(),
        indentOnInput(),
        bracketMatching(),
        closeBrackets(),
        history(),
        syntaxHighlighting(defaultHighlightStyle, { fallback: true }),
        autocompletion({
          override: [mrqlCompletion],
          activateOnTyping: true,
        }),
        keymap.of([
          {
            key: 'Mod-Enter',
            run() {
              self.execute();
              return true;
            },
          },
          {
            key: 'Ctrl-Enter',
            run() {
              self.execute();
              return true;
            },
          },
          {
            key: 'Mod-Shift-Enter',
            run() {
              self.explain();
              return true;
            },
          },
          {
            key: 'Ctrl-Shift-Enter',
            run() {
              self.explain();
              return true;
            },
          },
          {
            // The completion keymap comes first, but declines while a newer list
            // loads or has only just opened. A line break is not what Enter on a
            // highlighted option means, unless the text has moved on from it.
            key: 'Enter',
            run(view) {
              const option = view.dom.querySelector('.cm-tooltip-autocomplete [aria-selected]');
              if (!option) return false;
              if (!option.closest('.cm-tooltip-autocomplete-disabled')) return true;
              return stillTyping(view.state.sliceDoc(0, view.state.selection.main.head),
                option.querySelector('.cm-completionLabel').textContent);
            },
          },
          ...closeBracketsKeymap,
          ...defaultKeymap,
          ...historyKeymap,
          indentWithTab,
        ]),
        this.langCompartment.of(mrqlLang),
        EditorView.updateListener.of((update) => {
          const options = currentCompletions(update.state);
          if (options[0]?.optional && options !== currentCompletions(update.startState)
            && selectedCompletionIndex(update.state) === 0) {
            // CodeMirror highlights the first option of every new list. Enter
            // after a finished condition or word starts a line; the arrow keys
            // choose.
            queueMicrotask(() => self.view?.dispatch({ effects: setSelectedCompletion(-1) }));
          }
          if (update.docChanged) {
            self.cancelStaleQueryRequests();
            self.scheduleValidation();
          } else if (update.selectionSet || update.focusChanged) {
            self.hints = self._hintState.refresh();
          }
        }),
        EditorView.contentAttributes.of({
          'aria-label': 'MRQL query',
          'aria-describedby': 'mrql-query-hints',
          'data-language': 'mrql',
        }),
        EditorView.theme({
          '&': { minHeight: '120px', maxHeight: '40vh' },
          '.cm-scroller': { overflow: 'auto', minHeight: '120px' },
          '.cm-content': { minHeight: '120px' },
        }),
      ];

      this._hintRegion = createLiveRegion();
      this._hintState = createMRQLHints({
        currentText: () => this.getQuery().trim(),
        cursor: () => {
          if (!this.view?.hasFocus) return null;
          const text = this.getQuery();
          return this.view.state.selection.main.head - (text.length - text.trimStart().length);
        },
        announce: (message) => this._hintRegion.announce(message),
      });

      this.view = new EditorView({
        state: EditorState.create({ doc: '', extensions }),
        parent: container,
      });

      // Expose the view on the container for test automation
      container._cmView = this.view;

      // Load query from URL if present, and auto-execute
      const params = new URLSearchParams(window.location.search);
      const urlQuery = params.get('q');
      const savedId = params.get('saved');
      if (urlQuery) {
        this.setQuery(urlQuery);
        this.execute({ pushState: false });
      } else if (savedId) {
        // Package 5c: ?saved=<id> loads a saved query (found via global search).
        // loadSavedQuery handles parameterized queries (focuses the first empty
        // param input instead of auto-running).
        this.loadSavedQueryById(savedId);
      }

      // Handle back/forward navigation. Entries that share the URL (the media viewer pushes
      // one while it is open, and Back closes it) change nothing here, and re-running the
      // query for them would rebuild the results under the reader.
      this._historySearch = window.location.search;
      this._popstateHandler = () => {
        if (window.location.search === this._historySearch) return;
        this._historySearch = window.location.search;
        const q = new URLSearchParams(window.location.search).get('q');
        if (q) {
          this.setQuery(q);
          this.execute({ pushState: false });
        } else {
          this._executeController?.abort();
          // Null it as cancelStaleQueryRequests does: the aborted request's own
          // finally will not, because the id was just bumped past it, and
          // abandonStaleCompanionRequest reads this field to decide whether a
          // request is still open.
          this._executeController = null;
          this._executeRequestId++;
          this.executing = false;
          this.setQuery('');
          this.clearResult();
          this.clearExplain();
          this.error = '';
        }
      };
      window.addEventListener('popstate', this._popstateHandler);
    },

    getQuery() {
      return this.view ? this.view.state.doc.toString() : '';
    },

    setQuery(text) {
      if (!this.view) return;
      this.view.dispatch({
        changes: { from: 0, to: this.view.state.doc.length, insert: text },
      });
    },

    cancelStaleQueryRequests() {
      this._executeController?.abort();
      this._executeController = null;
      this._executeRequestId++;
      this.executing = false;
      this._explainController?.abort();
      this._explainController = null;
      this._explainRequestId++;
      this.explaining = false;
    },

    scheduleValidation() {
      if (this._validateTimer) clearTimeout(this._validateTimer);
      this._validateController?.abort();
      this._validateTimer = setTimeout(() => this.validate(), 500);
    },

    async validate() {
      const query = this.getQuery().trim();
      if (!query) {
        this._validateController?.abort();
        this.validationError = '';
        this.hints = this._hintState?.clear() ?? [];
        return;
      }

      this._validateController?.abort();
      const controller = new AbortController();
      const requestId = ++this._validateRequestId;
      this._validateController = controller;
      try {
        const resp = await fetch('/v1/mrql/validate', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ query }),
          signal: controller.signal,
        });
        if (requestId !== this._validateRequestId || controller.signal.aborted) return;
        if (!resp.ok) {
          this.validationError = 'Validation request failed';
          return;
        }
        const data = await resp.json();
        if (requestId !== this._validateRequestId || controller.signal.aborted) return;
        this.syncParams(data.params || []);
        this.hints = (data.valid ? this._hintState?.receive(data.hints, query) : this._hintState?.clear()) ?? [];
        if (data.valid) {
          this.validationError = '';
        } else if (data.errors && data.errors.length > 0) {
          this.validationError = data.errors.map((e) => e.message || JSON.stringify(e)).join('; ');
        } else {
          this.validationError = 'Invalid query';
        }
      } catch (err) {
        if (err?.name !== 'AbortError') {
          // Network error — leave the last known validation state untouched.
        }
      } finally {
        if (requestId === this._validateRequestId) this._validateController = null;
      }
    },

    // syncParams reconciles the placeholder list from a validate response with
    // the current param inputs, preserving already-entered values while the
    // placeholder set is unchanged.
    syncParams(names) {
      names = Array.isArray(names) ? names : [];
      const unchanged = names.length === this.params.length
        && names.every((n, i) => n === this.params[i]);
      if (unchanged) return;
      const next = {};
      for (const n of names) {
        next[n] = Object.prototype.hasOwnProperty.call(this.paramValues, n)
          ? this.paramValues[n] : '';
      }
      this.paramValues = next;
      this.params = names;
    },

    // paramsPayload builds the params object to send with execute/explain/export.
    // Empty inputs are omitted so the server reports them as missing (400) rather
    // than binding an empty string.
    paramsPayload() {
      const out = {};
      for (const n of this.params) {
        const v = this.paramValues[n];
        if (v !== undefined && v !== null && v !== '') out[n] = v;
      }
      return out;
    },

    // focusFirstEmptyParam moves focus to the first param input without a value.
    focusFirstEmptyParam() {
      this.$nextTick(() => {
        for (const n of this.params) {
          if (!this.paramValues[n]) {
            const el = document.getElementById('mrql-param-' + n);
            if (el) { el.focus(); return; }
          }
        }
      });
    },

    async generateFromPrompt() {
      const prompt = this.generationPrompt.trim();
      this.generationError = '';
      this.generationStatus = '';
      this.generatedQuery = '';
      this.generatedExplanation = '';
      this.generatedValid = null;
      this.generatedErrors = [];

      if (!prompt) {
        this.generationError = 'Describe what results you want first.';
        this.$nextTick(() => this.$refs.generationPrompt?.focus());
        return;
      }

      const requestId = ++this._generationRequestId;
      const editorSnapshot = this.getQuery();
      this._generationEditorSnapshot = editorSnapshot;
      this.generating = true;
      this.generationStatus = 'Generating...';

      try {
        const resp = await fetch('/v1/mrql/generate', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ prompt }),
        });
        const data = await resp.json().catch(() => null);
        if (requestId !== this._generationRequestId) return;
        if (!resp.ok) {
          this.generationError = data?.error || data?.Error || `Generation failed (${resp.status})`;
          this.generationStatus = '';
          return;
        }

        this.generatedQuery = data?.query || '';
        this.generatedExplanation = data?.explanation || '';
        this.generatedValid = !!data?.valid;
        this.generatedErrors = Array.isArray(data?.errors) ? data.errors : [];

        if (!this.generatedValid) {
          this.generationStatus = 'Generated query needs review.';
          this.generationError = this.generatedErrors.map((e) => e.message || JSON.stringify(e)).join('; ') || 'Generated query is invalid.';
          return;
        }

        if (this.getQuery() !== editorSnapshot) {
          this.generationStatus = 'Generated query is ready.';
          return;
        }

        this.applyGeneratedQuery();
        this.generationStatus = 'Generated query is ready.';
      } catch (err) {
        if (requestId !== this._generationRequestId) return;
        this.generationError = err.message || 'Network error';
        this.generationStatus = '';
      } finally {
        if (requestId === this._generationRequestId) this.generating = false;
      }
    },

    // Findings 23/46: what a panel describes is the query *and* the parameter
    // values it was run with, not the query text alone. A parameterised query is
    // one query text and any number of result sets: explain `type = resource AND
    // tags.name = $t` with t=photo, change t to video, Run, and the text is
    // unchanged — so a text-only stamp kept the photo plan beside the video rows,
    // which is finding 23 exactly, unfixed for every query with a parameter.
    //
    // Only bound values count. paramsPayload() drops empty inputs (the server
    // rejects those with a 400 rather than binding an empty string), so a panel is
    // not invalidated by a keystroke in a box the request never carried.
    panelStamp(query) {
      return JSON.stringify([query, this.paramsPayload()]);
    },

    // Findings 23/46: one place each panel is reset, so every caller clears the
    // same state. The panels are addressed by their own stamp, not by a
    // generation counter, because "Explain then Run the same query" must keep
    // both — that is the workflow the Explain button exists for.
    clearResult({ preserveExecution = false } = {}) {
      this.resetSelections();
      this.result = null;
      this.resultQuery = '';
      this.defaultLimitApplied = false;
      this.appliedLimit = 0;
      if (!preserveExecution) {
        this.executedQuery = null;
        this.executedEntityTypes = [];
        this._keptSelection = null;
        clearTimeout(this._actionRefreshTimer);
      }
    },

    clearExplain() {
      this.explainResult = null;
      this.explainQuery = '';
      this.showExplain = false;
    },

    // Findings 23/46, round 3: the two panels can be made stale by each other
    // while both requests are still open, and each operation only ever validated
    // its own request id. Explain(A) still in flight when Run(B) completes ends
    // with A's plan installed beside B's rows; Run(A) still in flight when
    // Explain(B) completes is the mirror, and it slips through because the two
    // operations count requests on separate counters.
    //
    // Whichever operation the reader starts *last* names the request they are
    // asking about, so an operation still in flight for a different one is
    // abandoned here rather than allowed to land. Aborting the controller is
    // enough: the fetch rejects with an AbortError, which the catch already
    // ignores, and the finally still settles the busy flag and the controller.
    //
    // Same request on both sides means Explain-then-Run of one query, which is
    // the workflow the Explain button exists for and must keep both panels.
    abandonStaleCompanionRequest(stamp) {
      if (this._executeController && this._inflightExecuteStamp !== stamp) {
        this._executeController.abort();
        this.clearResult();
      }
      if (this._explainController && this._inflightExplainStamp !== stamp) {
        this._explainController.abort();
        this.clearExplain();
      }
    },

    applyGeneratedQuery() {
      if (!this.generatedQuery) return;
      this.setQuery(this.generatedQuery);
      this.clearLoadedSaved();
      this.clearResult();
      this.clearExplain();
      this.error = '';
      this.scheduleValidation();
    },

    async execute({ pushState = true, snapshot = null, displayPage = 1, reuseResult = false, preserveSelection = false } = {}) {
      const query = snapshot?.query || this.getQuery().trim();
      const params = snapshot?.params || this.paramsPayload();
      if (!query) return;
      if (!snapshot) {
        this.bucketOffsets = {1:0};
        this.bucketItemOffsets = {1:0};
        this.sortOrder = '';
        this.queryOrderQuery = query;
      }

      this._executeController?.abort();
      // The media viewer reopening on Forward waits for the cards and its own gallery (see
      // noteListRender): settled on the tick below that collects them, or in finally.
      let rendered;
      let renderedOnTick = false;
      noteListRender(new Promise(resolve => { rendered = resolve; }));
      const controller = new AbortController();
      const requestId = ++this._executeRequestId;
      this._executeController = controller;
      this.executing = true;
      this.error = '';
      // Read before clearResult() resets the stores; put back once the new cards register.
      // A refresh that replaces one whose cards have not registered yet carries its ids on,
      // since the stores are empty by now. Any other run starts from no selection.
      this._keptSelection = preserveSelection ? this.mergeSelections(this._keptSelection, this.selectedIdsByType()) : null;
      // BH-013: clears the banner state at the start of each request too.
      this.clearResult({ preserveExecution: snapshot !== null && snapshot === this.executedQuery });
      // Findings 23/46: an Explain of a different query must not survive this
      // run. Explaining and then running the *same* query with the *same*
      // parameter values is a normal workflow, so that plan is kept.
      const stamp = JSON.stringify([query, params]);
      this._inflightExecuteStamp = stamp;
      this.abandonStaleCompanionRequest(stamp);
      if (this.explainQuery !== stamp) this.clearExplain();

      try {
        const resp = await fetch('/v1/mrql?render=list', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ query, params, snapshot:reuseResult ? snapshot?.snapshot : undefined, displayPage, displaySize:this.displaySize, displayOffset:this.bucketOffsets[displayPage], displayItemOffset:this.bucketItemOffsets[displayPage] || 0 }),
          signal: controller.signal,
        });
        if (requestId !== this._executeRequestId || controller.signal.aborted) return;

        if (!resp.ok) {
          const errData = await resp.json().catch(() => null);
          if (requestId !== this._executeRequestId || controller.signal.aborted) return;
          this.error = errData?.error || errData?.Error || `Request failed (${resp.status})`;
          return;
        }

        const result = await resp.json();
        if (requestId !== this._executeRequestId || controller.signal.aborted) return;
        this.result = result;
        this.executedQuery = {query, params, ...(result.snapshot ? {snapshot:result.snapshot} : {})};
        this.executedEntityTypes = ['resource','note','group'].filter(type => this.hasEntityResults(type));
        this.displayPage = result.listPage?.page || displayPage;
        if (result.mode === 'bucketed' && result.listPage?.nextOffset != null) {
          this.bucketOffsets[this.displayPage+1] = result.listPage.nextOffset;
          this.bucketItemOffsets[this.displayPage+1] = result.listPage.nextItemOffset || 0;
        }
        this.resultQuery = stamp;
        // BH-013: capture the default-limit signal from the response payload.
        this.defaultLimitApplied = !!(this.result && this.result.default_limit_applied);
        this.appliedLimit = (this.result && this.result.applied_limit) || 0;
        this.addToHistory(query);

        // Rebind the selections' refresh to this result now, not only on the tick below.
        // Alpine runs $nextTick a macrotask later, and a refresh asked for in between (the
        // lightbox's trailing page refresh) would reach the handler bound to the query this
        // run replaced, which refuses it. The tick still reaches a selection store that the
        // new cards create as they render.
        this.connectSelections();

        // Re-collect lightbox items once the result cards have rendered, so
        // clicking a default-card thumbnail opens the lightbox.
        renderedOnTick = true;
        this.$nextTick(() => {
          try {
            window.Alpine?.store('lightbox')?.initFromDOM();
            this.connectSelections();
            // Only the run that is still current: a newer Run or page has replaced these cards.
            if (requestId === this._executeRequestId && this._keptSelection) {
              this.restoreSelections(this._keptSelection);
              this._keptSelection = null;
            }
          } finally {
            rendered();
          }
        });

        // Update URL so back/forward works (skip if already the same query)
        if (pushState) {
          const currentQ = new URLSearchParams(window.location.search).get('q');
          if (currentQ !== query) {
            const url = new URL(window.location);
            url.searchParams.set('q', query);
            window.history.pushState({ q: query }, '', url);
            this._historySearch = window.location.search;
          }
        }
      } catch (err) {
        if (err?.name !== 'AbortError' && requestId === this._executeRequestId) {
          this.error = err.message || 'Network error';
        }
      } finally {
        if (requestId === this._executeRequestId) {
          this.executing = false;
          this._executeController = null;
        }
        if (!renderedOnTick) rendered();
      }
    },

    // explain calls /v1/mrql/explain and shows the SQL panel. Bound to the
    // Explain button and Mod-Shift-Enter (Run stays Mod-Enter).
    async explain() {
      const query = this.getQuery().trim();
      if (!query) return;

      this._explainController?.abort();
      const controller = new AbortController();
      const requestId = ++this._explainRequestId;
      this._explainController = controller;
      this.explaining = true;
      this.error = '';
      this.explainQuery = '';
      // Findings 23/46, the other direction: the report saw a fresh plan sitting
      // on top of a previous query's result rows too.
      const stamp = this.panelStamp(query);
      this._inflightExplainStamp = stamp;
      this.abandonStaleCompanionRequest(stamp);
      if (this.resultQuery !== stamp) this.clearResult();
      try {
        const resp = await fetch('/v1/mrql/explain', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ query, params: this.paramsPayload() }),
          signal: controller.signal,
        });
        if (requestId !== this._explainRequestId || controller.signal.aborted) return;
        if (!resp.ok) {
          const errData = await resp.json().catch(() => null);
          if (requestId !== this._explainRequestId || controller.signal.aborted) return;
          this.error = errData?.error || errData?.Error || `Explain failed (${resp.status})`;
          return;
        }
        const explainResult = await resp.json();
        if (requestId !== this._explainRequestId || controller.signal.aborted) return;
        this.explainResult = explainResult;
        this.explainQuery = stamp;
        this.showExplain = true;
      } catch (err) {
        if (err?.name !== 'AbortError' && requestId === this._explainRequestId) {
          this.error = err.message || 'Network error';
        }
      } finally {
        if (requestId === this._explainRequestId) {
          this.explaining = false;
          this._explainController = null;
        }
      }
    },

    // Validate first so client-visible limit/parse errors are not hidden inside
    // the download frame, then use the browser's native streaming download path
    // instead of duplicating the whole export in a JavaScript Blob.
    async exportResults(format) {
      const query = this.getQuery().trim();
      if (!query) return;

      this.exporting = true;
      this.error = '';
      const params = this.paramsPayload();
      try {
        const preflight = await fetch('/v1/mrql/export?format=' + encodeURIComponent(format) + '&preflight=1', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ query, params }),
        });
        if (!preflight.ok) {
          const data = await preflight.json().catch(() => null);
          this.error = data?.error || data?.Error || `Export failed (${preflight.status})`;
          return;
        }
        if (this.getQuery().trim() !== query) return;

        const frame = document.createElement('iframe');
        frame.name = 'mrql-export-' + Date.now();
        frame.style.display = 'none';
        let submitted = false;
        const cleanupTimer = window.setTimeout(() => frame.remove(), 10 * 60_000);
        frame.addEventListener('load', () => {
          if (!submitted) return;
          // Successful attachment responses do not create a readable document.
          // A same-origin JSON error does, so surface it if execution failed
          // after the successful preflight (for example, a database error).
          try {
            const text = frame.contentDocument?.body?.innerText?.trim();
            if (text) {
              const data = JSON.parse(text);
              this.error = data?.error || data?.Error || 'Export failed';
              window.clearTimeout(cleanupTimer);
              frame.remove();
            }
          } catch (_) { /* attachment or non-JSON response */ }
        });
        document.body.appendChild(frame);

        const form = document.createElement('form');
        form.method = 'POST';
        form.target = frame.name;
        form.action = '/v1/mrql/export?format=' + encodeURIComponent(format);
        form.style.display = 'none';
        const add = (name, value) => {
          const input = document.createElement('input');
          input.type = 'hidden';
          input.name = name;
          input.value = value;
          form.appendChild(input);
        };
        add('query', query);
        const csrf = document.querySelector('meta[name="csrf-token"]')?.content;
        if (csrf) add('csrf_token', csrf);
        for (const [name, value] of Object.entries(params)) {
          add('param.' + name, String(value));
        }
        document.body.appendChild(form);
        submitted = true;
        form.submit();
        form.remove();
      } catch (err) {
        this.error = err?.message || 'Export failed';
      } finally {
        this.exporting = false;
      }
    },

    // copyText copies a statement's SQL to the clipboard (best-effort).
    async copyText(text) {
      try {
        await navigator.clipboard.writeText(text);
      } catch (_) { /* clipboard unavailable — ignore */ }
    },

    addToHistory(query) {
      // Remove duplicate if exists, prepend
      this.history = [query, ...this.history.filter((h) => h !== query)].slice(0, 20);
      // Persist only after the server history has loaded, so an early query cannot
      // overwrite saved history (it is merged in on load instead).
      if (this._historyLoaded) userSettings.set('mrqlHistory', this.history);
    },

    loadFromHistory(query) {
      this.setQuery(query);
      this.execute();
    },

    async fetchSavedQueries() {
      try {
        const resp = await fetch('/v1/mrql/saved?all=1');
        if (resp.ok) {
          this.savedQueries = await resp.json();
          if (!Array.isArray(this.savedQueries)) this.savedQueries = [];
        }
      } catch (_) { /* ignore */ }
    },

    // loadSavedQueryById fetches a single saved query by id and loads it,
    // used for the ?saved=<id> deep link from global search (package 5c).
    async loadSavedQueryById(id) {
      try {
        const resp = await fetch('/v1/mrql/saved?id=' + encodeURIComponent(id));
        if (!resp.ok) return;
        const q = await resp.json();
        if (q && (q.query || q.Query)) {
          this.loadSavedQuery(q);
        }
      } catch (_) { /* ignore */ }
    },

    loadSavedQuery(q) {
      this.setQuery(q.query);
      // BH-012: remember which saved query we loaded so Save can branch to PUT.
      this.loadedSavedQueryId = q.id ?? q.ID ?? null;
      this.loadedSavedQueryName = q.name ?? q.Name ?? '';
      // Package 4: a parameterized saved query is not auto-run (that would 400
      // on the unbound params); instead surface the inputs and focus the first.
      const names = q.params ?? q.Params ?? [];
      this.syncParams(names);
      if (names.length > 0) {
        this.focusFirstEmptyParam();
      } else {
        this.execute();
      }
    },

    // BH-012: reset loaded-saved-query tracking so the next Save acts as a
    // fresh create (POST) rather than an update of the previously loaded row.
    clearLoadedSaved() {
      this.loadedSavedQueryId = null;
      this.loadedSavedQueryName = '';
    },

    // BH-012: PUT branch — reuses the loaded saved-query id. Does NOT open
    // the dialog; the name is preserved.
    async updateQuery() {
      if (!this.loadedSavedQueryId) return;
      const query = this.getQuery().trim();
      if (!query) return;
      if (this.validationError) {
        this.saveError = 'Fix syntax errors before updating';
        return;
      }
      this.saveError = '';

      try {
        const resp = await fetch('/v1/mrql/saved?id=' + encodeURIComponent(this.loadedSavedQueryId), {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            name: this.loadedSavedQueryName,
            query: query,
            description: '',
          }),
        });
        if (!resp.ok) {
          const errData = await resp.json().catch(() => null);
          this.saveError = errData?.error || errData?.Error || `Update failed (${resp.status})`;
          return;
        }
        await this.fetchSavedQueries();
      } catch (err) {
        this.saveError = err.message || 'Network error';
      }
    },

    async saveQuery() {
      const query = this.getQuery().trim();
      if (!query || !this.saveName.trim()) return;

      if (this.validationError) {
        this.saveError = 'Fix syntax errors before saving';
        return;
      }

      this.saveError = '';

      try {
        const resp = await fetch('/v1/mrql/saved', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            name: this.saveName.trim(),
            query: query,
            description: this.saveDescription.trim(),
          }),
        });

        if (!resp.ok) {
          const errData = await resp.json().catch(() => null);
          this.saveError = errData?.error || errData?.Error || `Save failed (${resp.status})`;
          return;
        }

        // BH-012: save-as-new means the current editor contents are now a
        // brand-new saved query — clear the loaded-id so the next Update
        // button reference targets nothing (UI hides the button).
        this.clearLoadedSaved();

        this.showSaveDialog = false;
        this.saveName = '';
        this.saveDescription = '';
        this.saveError = '';
        await this.fetchSavedQueries();
      } catch (err) {
        this.saveError = err.message || 'Network error';
      }
    },

    async deleteSavedQuery(id, name) {
      if (!await askToConfirm('Delete saved query "' + (name || id) + '"?')) return;
      // Recorded before the delete: fetchSavedQueries() replaces the array
      // wholesale, so the x-for rebuilds every <li> and the captured button is
      // a disconnected node by the time it matters (WS4 finding 124).
      const removedIndex = this.savedQueries.findIndex((q) => Number(q.id) === Number(id));
      try {
        const resp = await fetch('/v1/mrql/saved/delete?id=' + id, {
          method: 'POST',
        });

        if (resp.ok) {
          // BH-012: if the deleted row is the one currently loaded into the
          // editor, clear the loaded-id so Update no longer offers to PUT
          // against a non-existent row.
          if (this.loadedSavedQueryId && Number(this.loadedSavedQueryId) === Number(id)) {
            this.clearLoadedSaved();
          }
          await this.fetchSavedQueries();
          this._focusAfterSavedDelete(removedIndex);
        }
      } catch (_) { /* ignore */ }
    },

    // WS4 finding 124. The Delete button that was activated is destroyed by the
    // x-for rebuild, dropping the reader on <body> — and back through the nav,
    // the search box, the NL box and the editor to get to the list again. Land
    // on the row that took the deleted one's place, else the one before it,
    // else the section itself when the list is now empty.
    _focusAfterSavedDelete(removedIndex) {
      this.$nextTick(() => {
        const rows = Array.from(document.querySelectorAll('[data-saved-id]'));
        if (rows.length === 0) {
          parkFocus(document.querySelector('[data-saved-queries]'));
          return;
        }
        const idx = Math.min(Math.max(removedIndex, 0), rows.length - 1);
        const target = rows[idx].querySelector('[aria-label^="Delete saved query"]');
        if (!focusOn(target)) parkFocus(rows[idx]);
      });
    },

    destroy() {
      clearTimeout(this._actionRefreshTimer);
      if (this._actionCompletedHandler) window.removeEventListener('plugin-action-completed', this._actionCompletedHandler);
      if (this._validateTimer) clearTimeout(this._validateTimer);
      this._validateController?.abort();
      this._executeController?.abort();
      this._explainController?.abort();
      this._validateRequestId++;
      this._executeRequestId++;
      this._explainRequestId++;
      if (this._popstateHandler) {
        window.removeEventListener('popstate', this._popstateHandler);
      }
      this._hintRegion?.destroy();
      if (this.view) {
        this.view.destroy();
        this.view = null;
      }
    },
  };
}
