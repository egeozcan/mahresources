import { templateGeneration } from './templateGeneration.js';
import { templateCommentRanges } from './templateCommentRanges.js';

// The mounted editor's minimum height in pixels, and its maximum.
const MIN_EDITOR_HEIGHT = 200;
const MAX_EDITOR_HEIGHT = '60vh';

// The editor's minimum height for a number of lines, at the metrics the placeholder
// below describes (14px text, 1.4 line height, 4px of padding above and below).
const heightForLines = (lines) => Math.ceil(lines * 1.4 * 14 + 8);

// The id of the one line that says how to leave a code editor with the keyboard.
const TAB_HELP_ID = 'editor-tab-help';

export function codeEditor({ mode = 'sql', dbType = 'SQLITE', label = '', shortcodes = false, generate = false, minLines = 0, entityType = '' } = {}) {
  const minHeight = minLines ? heightForLines(minLines) : MIN_EDITOR_HEIGHT;
  return {
    view: null,
    langCompartment: null,
    formatError: '',
    _formatErrorTimer: null,

    // Findings 17/93, a11y half: the automatic JSON lint was gutter markers and an
    // underlined range and nothing else — no aria-invalid on the editor, nothing
    // for aria-describedby to point at, no announcement. lintError carries the
    // parse message to a polite live region (polite, not alert: it fires while
    // typing) and drives aria-invalid on the editor's own content element.
    lintError: '',
    _lintTimer: null,
    _lintMessage: null,

    generate,
    ...templateGeneration({ mode }),

    init() {
      const container = this.$refs.editorContainer;

      // The editor mounts only once mountEditor's imports land, which is after the page's
      // load event, and until then its container is an empty two-pixel border. Every
      // editor then grew to its full size at once: a category form has two dozen, and
      // everything under them moved about 3,400px a few frames after load, under a
      // click already aimed at it. A placeholder holds the size the editor is about to
      // take, which mountEditor swaps for the editor in the same task: its minimum, or
      // the initial text at the editor's metrics, up to the same maximum. The metrics are
      // the .cm-editor font size in index.css, CodeMirror's 1.4 line height and the 4px
      // of padding above and below its content; lines do not wrap.
      const lines = (this.$refs.hiddenInput.value.match(/\n/g) || []).length + 1;
      // The stylesheet's .cm-editor minimum reads this, so a shorter editor is not stretched to 200px.
      if (minLines) container.style.setProperty('--cm-min-height', `${minHeight}px`);
      const placeholder = document.createElement('div');
      placeholder.setAttribute('aria-hidden', 'true');
      placeholder.dataset.editorPlaceholder = '';
      Object.assign(placeholder.style, {
        fontSize: '0.875rem',
        height: `calc(${lines} * 1.4em + 8px)`,
        minHeight: `${minHeight}px`,
        maxHeight: MAX_EDITOR_HEIGHT,
      });
      container.appendChild(placeholder);

      // What acts on the editor, generation above all, waits on this instead of finding
      // no view while CodeMirror is still loading. It settles null if the editor could not
      // be built, so a waiter is told rather than left waiting.
      container._cmReady = this.mountEditor().then(
        () => container._cmView || null,
        (err) => {
          console.error('code editor failed to load', err);
          return null;
        },
      );
    },

    async mountEditor() {
      this.mode = mode;
      this.shortcodes = shortcodes;
      const hiddenInput = this.$refs.hiddenInput;
      const container = this.$refs.editorContainer;
      const initialValue = hiddenInput.value || '';
      const fieldName = hiddenInput.getAttribute('name') || '';
      const ariaLabel = label || fieldName;

      // Lazy-load CodeMirror core modules
      const [
        { EditorView, keymap, lineNumbers, highlightActiveLine, highlightActiveLineGutter, drawSelection },
        { EditorState, Compartment },
        { defaultKeymap, history, historyKeymap, indentWithTab },
        { syntaxHighlighting, defaultHighlightStyle, bracketMatching, indentOnInput },
        { autocompletion, closeBrackets, closeBracketsKeymap },
      ] = await Promise.all([
        import('@codemirror/view'),
        import('@codemirror/state'),
        import('@codemirror/commands'),
        import('@codemirror/language'),
        import('@codemirror/autocomplete'),
      ]);

      // Findings 17/93: a JSON editor (the Meta JSON Schema field) lints its
      // content so an unparseable schema is marked where it breaks, and it joins
      // the same pre-save confirm the shortcode editors use rather than adding a
      // second warning mechanism.
      let jsonExtensions = [];
      if (mode === 'json') {
        try {
          const jsonLintMod = await import('./jsonLint.js');
          jsonExtensions = jsonLintMod.jsonLintExtensions();
          this._lintMessage = jsonLintMod.jsonLintMessage;
        } catch (e) {
          console.error('json lint failed to load', e);
        }
      }

      // Shortcode editor tooling (lint + autocomplete + hover) — loaded only for
      // template slots that carry shortcodes, so plain SQL/JSON editors stay lean.
      // Built here (after the core import) because it needs EditorState.
      let shortcodeExtensions = [];
      let shortcodeMod = null;
      if (shortcodes) {
        try {
          const [lintMod, completionMod, commentMod] = await Promise.all([
            import('./shortcodeLint.js'),
            import('./shortcodeCompletion.js'),
            import('./templateComments.js'),
          ]);
          shortcodeMod = lintMod;
          // Meta-path autocomplete reads the MetaSchema being edited in the same form.
          const form = container.closest('form');
          const schemaProvider = () => {
            const el = form && form.querySelector('input[name="MetaSchema"]');
            return el ? el.value : '';
          };
          shortcodeExtensions = [
            ...lintMod.shortcodeLintExtensions(mode, fieldName, entityType),
            ...commentMod.templateCommentExtensions(templateCommentRanges),
            // Override completion with a combined source: shortcode completions
            // inside [ ... ] brackets, delegating to the html/css source elsewhere.
            autocompletion({ override: [completionMod.shortcodeOverrideSource(mode, schemaProvider)] }),
            completionMod.shortcodeAutoTrigger(),
            completionMod.shortcodeHoverTooltip(),
          ];
        } catch (e) {
          console.error('shortcode editor tooling failed to load', e);
          shortcodeExtensions = [];
        }
      }

      this.langCompartment = new Compartment();

      // Start with an empty language compartment — will be filled async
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
        autocompletion(),
        keymap.of([
          ...closeBracketsKeymap,
          ...defaultKeymap,
          ...historyKeymap,
          indentWithTab,
        ]),
        this.langCompartment.of([]),
        ...jsonExtensions,
        ...shortcodeExtensions,
        EditorView.updateListener.of((update) => {
          if (update.docChanged) {
            hiddenInput.value = update.state.doc.toString();
            // Same 400ms as the linter's own delay, so the announcement and the
            // gutter marker land together rather than the reader being told
            // "invalid" about a document mid-keystroke.
            this.scheduleLint(update.state.doc.toString());
            // Notify a live preview pane (if present) that this slot changed.
            if (shortcodes) {
              container.dispatchEvent(
                new CustomEvent('template-slot-changed', {
                  bubbles: true,
                  detail: { name: fieldName, value: hiddenInput.value },
                }),
              );
            }
          }
        }),
        EditorView.contentAttributes.of({
          'aria-label': ariaLabel,
          'data-language': mode,
        }),
        EditorView.theme({
          '&': { minHeight: `${minHeight}px`, maxHeight: MAX_EDITOR_HEIGHT },
          '.cm-scroller': { overflow: 'auto', minHeight: `${minHeight}px` },
          '.cm-content': { minHeight: `${minHeight}px` },
        }),
      ];

      container.querySelector('[data-editor-placeholder]')?.remove();
      this.view = new EditorView({
        state: EditorState.create({ doc: initialValue, extensions }),
        parent: container,
      });

      // Make the scrollable region keyboard-focusable (axe: scrollable-region-focusable)
      this.view.scrollDOM.tabIndex = 0;

      // Expose the view on the container for test automation
      container._cmView = this.view;

      // Findings 17/93, a11y half. The editor's content element is the thing a
      // screen reader lands on, so aria-invalid and the description belong there —
      // not on the wrapper. The description id is derived from the field name on
      // both sides (here and in createFormCodeEditorInput.tpl) so it stays a
      // pointer to a real element without either side inventing an id.
      if (this._lintMessage) {
        this._lintDescriptionId = `json-lint-${fieldName}`;
        this.view.contentDOM.setAttribute('aria-describedby', this._lintDescriptionId);
        this.applyLint(initialValue);
      }
      // Tab indents in a code editor, so every one says how to leave it. The line is
      // on pages that have the Templates section; elsewhere there is nothing to point at.
      if (document.getElementById(TAB_HELP_ID)) {
        const current = this.view.contentDOM.getAttribute('aria-describedby');
        this.view.contentDOM.setAttribute('aria-describedby', current ? `${current} ${TAB_HELP_ID}` : TAB_HELP_ID);
      }

      // Soft-warn on submit when a shortcode template — or, findings 17/93, a
      // JSON editor — holds error diagnostics.
      if (shortcodes && shortcodeMod) {
        shortcodeMod.installSubmitGuard(container.closest('form'), this.view);
      } else if (jsonExtensions.length) {
        try {
          const guardMod = await import('./shortcodeLint.js');
          guardMod.installSubmitGuard(container.closest('form'), this.view);
        } catch (e) {
          console.error('submit guard failed to load', e);
        }
      }

      // Load language extension asynchronously
      if (mode === 'sql') {
        this.loadSQL(dbType);
      } else if (mode === 'html') {
        this.loadHTML();
      } else if (mode === 'json') {
        this.loadJSON();
      } else if (mode === 'css') {
        this.loadCSS();
      }
    },

    async loadSQL(dbType) {
      const { sql, SQLite, PostgreSQL } = await import('@codemirror/lang-sql');
      const dialect = dbType === 'POSTGRES' ? PostgreSQL : SQLite;

      // Fetch schema for autocompletion
      let schema = undefined;
      try {
        const resp = await fetch('/v1/query/schema');
        if (resp.ok) {
          schema = await resp.json();
        }
      } catch (e) {
        // Schema fetch failed — proceed without it
      }

      this.view.dispatch({
        effects: this.langCompartment.reconfigure(sql({ dialect, schema })),
      });
    },

    async loadHTML() {
      const { html } = await import('@codemirror/lang-html');
      this.view.dispatch({
        effects: this.langCompartment.reconfigure(html({ autoCloseTags: false })),
      });
    },

    async loadJSON() {
      const { json } = await import('@codemirror/lang-json');
      this.view.dispatch({
        effects: this.langCompartment.reconfigure(json()),
      });
    },

    async loadCSS() {
      const { css } = await import('@codemirror/lang-css');
      this.view.dispatch({
        effects: this.langCompartment.reconfigure(css()),
      });
    },

    // Findings 17/93, a11y half. scheduleLint debounces to the linter's own 400ms
    // so the announcement and the gutter marker land together; applyLint is the
    // state change, separated out so it can be driven directly from init() for the
    // value the server rendered (a schema that was already broken before this
    // editor opened must announce itself too).
    scheduleLint(doc) {
      if (!this._lintMessage) return;
      if (this._lintTimer) clearTimeout(this._lintTimer);
      this._lintTimer = setTimeout(() => this.applyLint(doc), 400);
    },

    applyLint(doc) {
      if (!this._lintMessage) return;
      this.lintError = this._lintMessage(doc);
      if (this.view) {
        // aria-invalid is set and removed, never left as "false" on an element
        // that has no validity to report.
        if (this.lintError) {
          this.view.contentDOM.setAttribute('aria-invalid', 'true');
        } else {
          this.view.contentDOM.removeAttribute('aria-invalid');
        }
      }
    },

    async formatContent() {
      if (!this.view) return;
      const content = this.view.state.doc.toString();
      if (!content.trim()) return;

      this.formatError = '';
      let formatted;

      try {
        if (this.mode === 'json') {
          formatted = JSON.stringify(JSON.parse(content), null, 2);
        } else if (this.mode === 'html') {
          const { formatHtml } = await import('../utils/formatHtml.js');
          formatted = formatHtml(content);
        } else {
          return;
        }
      } catch (err) {
        this.formatError = err.message || 'Formatting failed';
        if (this._lintTimer) clearTimeout(this._lintTimer);
      if (this._formatErrorTimer) clearTimeout(this._formatErrorTimer);
        this._formatErrorTimer = setTimeout(() => { this.formatError = ''; }, 4000);
        return;
      }

      if (formatted === content) return;

      this.view.dispatch({
        changes: { from: 0, to: this.view.state.doc.length, insert: formatted },
      });
    },

    destroy() {
      // This object replaces templateGeneration's destroy, so it ends the run itself.
      this.stopGeneration();
      if (this._formatErrorTimer) clearTimeout(this._formatErrorTimer);
      if (this.view) {
        this.view.destroy();
        this.view = null;
      }
    },
  };
}
