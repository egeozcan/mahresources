// markdownEditor: a CodeMirror markdown editor over a Description textarea
// (docs/plans/2026-10-19-markdown-description-editor-design.md).
//
// The textarea is the field the form submits. It stays usable while
// CodeMirror loads, the editor mounts with whatever it holds once the imports
// land (so nothing typed meanwhile is lost), and every edit is written back
// to it. If loading fails the textarea simply stays.
import * as commands from './markdownCommands.js';
import { createLiveRegion } from '../utils/ariaLiveRegion.js';
import { PREVIEW_BODY_ATTRS, PREVIEW_FOCUS_CSS } from '../utils/previewFrame.js';
import { templateCommentRanges } from './templateCommentRanges.js';

// About six lines of the editor's text, then up to 60% of the viewport.
const MIN_HEIGHT = '9rem';
const MAX_HEIGHT = '60vh';

const DEFAULT_MENTION_TYPES = 'resource,note,group,tag';

// The entity types whose Descriptions run shortcodes on their detail page:
// the ones the server can build a shortcode context for
// (BuildMetaContextForEntity in shortcode_tag.go). Forms pass the same choice
// from the template; inline editing derives it from the entity type.
// CodeMirror default bindings the editor leaves out; see the keymap below.
const DROPPED_DEFAULT_KEYS = new Set(['Ctrl-k', 'Mod-Enter']);

export const SHORTCODE_ENTITY_TYPES = new Set(['group', 'note', 'resource', 'category', 'resourceCategory', 'noteType']);

// The stylesheets base.tpl ships, so the preview frame looks like the page.
const PREVIEW_STYLESHEETS = ['/public/index.css', '/public/tailwind.css', '/public/jsonTable.css'];

export function markdownEditor({
  mentionTypes = DEFAULT_MENTION_TYPES,
  shortcodes = false,
  previewUrl = '',
  previewId = '',
  autofocus = false,
  // A text block's editor (docs/plans/2026-12-17-note-editing-ux.md, section 1):
  // the rendering's own metrics, no maximum height, no scroller tab stop. The
  // description forms keep the default.
  compact = false,
  // Compact only. onMounted(component, { engaged }) runs once the view exists; the
  // owner decides when it replaces the rendering. The block keys return true when
  // they took the key: onEscape(view), onCrossEdge(view, 'up' | 'down'),
  // onMoveBlock(view, 'up' | 'down'), onInsertBlock(view, 'above' | 'below'),
  // onSlash(view) for `/` in an empty block, onDeleteEmpty(view) for Backspace in one.
  onMounted = null,
  onEscape = null,
  onCrossEdge = null,
  onMoveBlock = null,
  onInsertBlock = null,
  onSlash = null,
  onDeleteEmpty = null,
} = {}) {
  // Kept out of the reactive state: Alpine would wrap the effect type in a proxy
  // and `effect.is(type)` compares identities.
  let remeasureEffect = null;
  // The annotation setValue() tags its transaction with, and the history flag, for the
  // same reason: both are compared by identity.
  let resetAnnotation = null;
  let noHistory = null;
  return {
    view: null,
    ready: false,
    failed: false,
    previewing: false,
    previewLoading: false,
    previewError: '',
    _previewGeneration: 0,
    _frame: null,
    _destroyed: false,
    _source: null,
    _container: null,
    _labelId: '',
    _liveRegion: null,

    init() {
      // Captured here: inside a method reached from a toolbar @click, $el is
      // the button and $refs may not resolve (docs/lessons.md).
      this._source = this.$refs.source;
      this._container = this.$refs.mdContainer;
      this._frame = this.$refs.previewFrame || null;
      this._labelId = this._source.dataset.labelId || '';
      // Mention result counts, as mentionTextarea.js announced them: CodeMirror
      // wires the listbox but says nothing about how many results came back.
      this._liveRegion = createLiveRegion();
      // Opened on purpose (double-click to edit): focus the textarea now, so
      // typing during the load lands in it and the mount carries focus over.
      if (autofocus) this._source.focus();
      this._mount().catch((err) => {
        console.error('markdown editor failed to load', err);
        this.failed = true;
      });
    },

    async _mount() {
      const [
        { EditorView, keymap, drawSelection, placeholder },
        { EditorState, Prec, Annotation, Transaction },
        { defaultKeymap, history, historyKeymap },
        { syntaxHighlighting, defaultHighlightStyle },
        { autocompletion, completionKeymap, completionStatus },
        { markdown },
        { mentionCompletionSource },
        shortcodeMod,
        commentMod,
        compactMod,
      ] = await Promise.all([
        import('@codemirror/view'),
        import('@codemirror/state'),
        import('@codemirror/commands'),
        import('@codemirror/language'),
        import('@codemirror/autocomplete'),
        import('@codemirror/lang-markdown'),
        import('./markdownMentions.js'),
        shortcodes ? import('./shortcodeCompletion.js') : Promise.resolve(null),
        shortcodes ? import('./templateComments.js') : Promise.resolve(null),
        compact ? import('./markdownCompact.js') : Promise.resolve(null),
      ]);
      // Closed (an inline editor cancelled) before the imports landed.
      if (this._destroyed) return;

      this._completionStatus = completionStatus;
      // Tags the transaction setValue() dispatches, so the update listener below does not
      // take it for typing.
      resetAnnotation = Annotation.define();
      noHistory = Transaction.addToHistory.of(false);
      const source = this._source;
      const sources = [mentionCompletionSource(mentionTypes, (msg) => this._liveRegion?.announce(msg))];
      const shortcodeExtensions = [];
      if (shortcodeMod) {
        sources.push(shortcodeMod.shortcodeCompletionSource(() => ''));
        shortcodeExtensions.push(shortcodeMod.shortcodeAutoTrigger(), shortcodeMod.shortcodeHoverTooltip());
      }
      if (commentMod) shortcodeExtensions.push(...commentMod.templateCommentExtensions(templateCommentRanges));

      const contentAttributes = { 'aria-multiline': 'true' };
      if (this._labelId) contentAttributes['aria-labelledby'] = this._labelId;
      if (source.getAttribute('aria-describedby')) contentAttributes['aria-describedby'] = source.getAttribute('aria-describedby');
      // The name is read from the textarea on every update, not once: a text
      // block's label carries its position, which a move or insert changes
      // (the observer below asks for that update).
      const liveAttributes = () => {
        const label = !this._labelId && source.getAttribute('aria-label');
        return label ? { ...contentAttributes, 'aria-label': label } : contentAttributes;
      };

      // Read now, not before the imports: text typed into the textarea while
      // CodeMirror loaded is part of the document.
      const doc = source.value;
      const hadFocus = document.activeElement === source;
      const selStart = source.selectionStart;
      const selEnd = source.selectionEnd;
      const backward = source.selectionDirection === 'backward';

      const extensions = [
        history(),
        drawSelection(),
        markdown(),
        // Compact: the marks stay light and no default underline on headings; see
        // markdownCompact.js.
        compactMod
          ? syntaxHighlighting(compactMod.compactHighlight)
          : syntaxHighlighting(defaultHighlightStyle, { fallback: true }),
        EditorView.lineWrapping,
        autocompletion({ override: sources, icons: false }),
        ...shortcodeExtensions,
        // No indentWithTab: Tab moves focus out of the field, as in a textarea.
        // Without macOS's Emacs-style Ctrl-k (delete to line end): Ctrl/Cmd+K
        // belongs to global search, and it would also delete the line's text.
        keymap.of([
          ...commands.markdownKeymap,
          ...completionKeymap,
          // Nor Mod-Enter (insert blank line): Ctrl/Cmd+Enter saves an inline
          // edit (descriptionEditor), and a form has no use for it.
          ...defaultKeymap.filter((binding) => !DROPPED_DEFAULT_KEYS.has(binding.key) && binding.mac !== 'Ctrl-k'),
          ...historyKeymap,
        ]),
        EditorView.contentAttributes.of(liveAttributes),
        EditorView.updateListener.of((update) => {
          if (!update.docChanged) return;
          // A reset (Discard, Restore) replaces the document and has already set the
          // textarea: it is not an edit, so it starts no save.
          if (update.transactions.some((tr) => tr.annotation(resetAnnotation))) return;
          source.value = update.state.doc.toString();
          source.dispatchEvent(new Event('input', { bubbles: true }));
        }),
        compactMod
          ? compactMod.compactTheme()
          : EditorView.theme({
            '&': { minHeight: MIN_HEIGHT, maxHeight: MAX_HEIGHT, fontSize: '0.875rem' },
            // The same metrics as the textarea underneath (createFormMarkdownInput.tpl).
            '.cm-scroller': { overflow: 'auto', fontFamily: 'inherit', lineHeight: '1.5', minHeight: MIN_HEIGHT },
            '.cm-content': { padding: '0.5rem 0.75rem' },
            // Focus: the global .cm-editor.cm-focused ring (index.css), whose
            // transparent outline still shows in forced-colors mode.
          }),
      ];
      if (compactMod) {
        remeasureEffect = compactMod.remeasureEffect;
        const host = this._container.closest('.note-sheet') || document.body;
        extensions.push(
          compactMod.spacingField(() => compactMod.measureProse(host)),
          compactMod.barScrollMargin(),
          Prec.highest(keymap.of(this._blockKeys(completionStatus))),
          Prec.highest(EditorView.domEventHandlers({
            keydown: (event, view) => this._emptyBlockKey(event, view, completionStatus),
          })),
        );
      }
      if (source.placeholder) extensions.push(placeholder(source.placeholder));

      this.view = new EditorView({
        state: EditorState.create({ doc, extensions }),
        parent: this._container,
      });
      this._container._cmView = this.view;
      if (!this._labelId) {
        this._labelObserver = new MutationObserver(() => this.view?.dispatch({}));
        this._labelObserver.observe(source, { attributes: true, attributeFilter: ['aria-label'] });
      }
      if (compactMod) {
        // A compact editor never scrolls (no maximum height, lines wrap), so it is
        // one tab stop, not two: no scroller tab stop. The caret-crossing helpers
        // (blockFields.enterField) find the stop by its content element.
        this._container.classList.add('cm-compact');
        this._container.dataset.compact = 'true';
        const enter = (direction) => this._enterFrom(direction);
        this.view.contentDOM._enterFrom = enter;
        this._container._enterFrom = enter;
        this._compactMounted(doc.length, { selStart, selEnd, backward, hadFocus });
        return;
      }
      // axe scrollable-region-focusable, as in codeEditor.js.
      this.view.scrollDOM.tabIndex = 0;

      // Shown and the textarea hidden in the same task, before focusing: a
      // focus() on a still-hidden editor would drop focus to <body> and lose
      // the keystrokes of someone typing as it mounts.
      this._container.hidden = false;
      source.hidden = true;
      this.ready = true;
      if (hadFocus) {
        const clamp = (n) => Math.min(n ?? doc.length, doc.length);
        const [from, to] = [clamp(selStart), clamp(selEnd)];
        this.view.dispatch({ selection: backward ? { anchor: to, head: from } : { anchor: from, head: to } });
        this.view.focus();
      }
    },

    // Compact editors: the plain textarea may already be on show because the user
    // clicked the rendering during the load, and then the editor takes over from it
    // at once (focus and selection carried over, as for the description forms).
    // Otherwise the owner is told and decides when the editor replaces the rendering.
    _compactMounted(length, { selStart, selEnd, backward, hadFocus }) {
      const source = this._source;
      const engaged = !source.hidden;
      source.hidden = true;
      this.ready = true;
      if (engaged) {
        if (hadFocus) {
          const clamp = (n) => Math.min(n ?? length, length);
          const [from, to] = [clamp(selStart), clamp(selEnd)];
          this.view.dispatch({ selection: backward ? { anchor: to, head: from } : { anchor: from, head: to } });
          this.view.focus();
        }
      }
      onMounted?.(this, { engaged });
    },

    /**
     * Replace the whole document without it counting as typing: one transaction tagged
     * with the reset annotation (the update listener skips its write-back and its
     * `input` event) and kept out of the undo history. Before the editor has mounted
     * the textarea holds the document, so setting it is enough.
     */
    setValue(text) {
      if (this._source) this._source.value = text;
      const view = this.view;
      if (!view || view.state.doc.toString() === text) return;
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: text },
        annotations: [resetAnnotation.of(true), noHistory],
      });
    },

    // Whether a completion popup is open (it keeps Enter-family keys to itself).
    isCompleting() {
      return !!this._completionStatus && !!this.view && this._completionStatus(this.view.state) !== null;
    },

    // The prose margins the spacing copies changed (the web font arrived late).
    remeasure() {
      if (this.view && remeasureEffect) this.view.dispatch({ effects: remeasureEffect.of(null) });
    },

    // Put the caret at the start of the text (arriving from above) or its end
    // (from below) and focus the editor.
    _enterFrom(direction) {
      if (!this.view) return;
      const at = direction === 'down' ? 0 : this.view.state.doc.length;
      this.view.dispatch({ selection: { anchor: at }, scrollIntoView: true });
      this.view.focus();
    },

    // `/` and Backspace in an EMPTY block act on the block, not the text (a keymap binding
    // gets no event, and Backspace must ignore auto-repeat). Both yield to an IME
    // composition, an open completion and any modifier but Shift (Shift+7 is `/` on
    // some layouts, and `event.key` is the produced character).
    _emptyBlockKey(event, view, completionStatus) {
      if (event.defaultPrevented || event.isComposing || event.keyCode === 229) return false;
      if (event.ctrlKey || event.metaKey || event.altKey) return false;
      if (view.state.doc.length !== 0 || completionStatus(view.state) !== null) return false;
      if (event.key === 'Backspace' && !event.shiftKey) {
        // A held key deletes at most one block: a repeat is swallowed, not acted on.
        if (event.repeat) return true;
        return onDeleteEmpty?.(view) === true;
      }
      if (event.key === '/' && !event.repeat) return onSlash?.(view) === true;
      return false;
    },

    // The keys that act on the block as a whole (a compact editor, wrapped in
    // Prec.highest). Each returns false when its condition does not hold, so
    // CodeMirror's own binding runs.
    _blockKeys(completionStatus) {
      const crossing = (forward) => (view) => {
        if (completionStatus(view.state) !== null) return false;
        const sel = view.state.selection.main;
        if (!sel.empty) return false;
        const moved = view.moveVertically(sel, forward);
        let stuck = moved.head === sel.head;
        if (!stuck) {
          // No line to move to: the caret already sits on the last (first) visual
          // line, and the move only slid it along that line.
          const a = view.coordsAtPos(sel.head);
          const b = view.coordsAtPos(moved.head);
          stuck = !!a && !!b && Math.abs(a.top - b.top) < 1;
        }
        return stuck && onCrossEdge?.(view, forward ? 'down' : 'up') === true;
      };
      // Alt+Arrow always belongs to the block (the move is a no-op at the first
      // or last block): CodeMirror's own moveLineUp/Down never runs here.
      const moveBlock = (direction) => (view) => {
        if (!onMoveBlock) return false;
        onMoveBlock(view, direction);
        return true;
      };
      // CodeMirror's own Mod-Enter is dropped (DROPPED_DEFAULT_KEYS), and nothing binds
      // Mod-Shift-Enter; an open completion keeps both keys to itself.
      const insertBlock = (where) => (view) => completionStatus(view.state) === null && onInsertBlock?.(view, where) === true;
      return [
        {
          key: 'Escape',
          run: (view) => {
            // A selection or an open completion takes Escape first; only the next
            // one reaches the block's handle.
            if (!view.state.selection.main.empty || completionStatus(view.state) !== null) return false;
            return onEscape?.(view) === true;
          },
        },
        { key: 'ArrowUp', run: crossing(false) },
        { key: 'ArrowDown', run: crossing(true) },
        { key: 'Alt-ArrowUp', run: moveBlock('up') },
        { key: 'Alt-ArrowDown', run: moveBlock('down') },
        { key: 'Mod-Enter', run: insertBlock('below') },
        { key: 'Mod-Shift-Enter', run: insertBlock('above') },
      ];
    },

    // What the preview pane says about shortcodes: they run only against a
    // saved entity, and widgets need scripts the sandboxed frame does not run.
    get shortcodeHint() {
      if (!shortcodes) return '';
      return previewId ? 'Interactive widgets do not work in preview.' : 'Shortcodes render after saving.';
    },

    get canPreview() {
      return Boolean(previewUrl) && this.ready;
    },

    // Preview: the server renders the text exactly as the detail page would
    // (POST /v1/<entity>/previewDescription) into a sandboxed frame. The frame
    // has no allow-same-origin and no scripts, so raw HTML in a Description
    // cannot reach this page or join its form.
    async showPreview() {
      if (!this.canPreview) return;
      const generation = ++this._previewGeneration;
      this.previewing = true;
      this._container.hidden = true;
      this.previewLoading = true;
      this.previewError = '';
      // Blank until this request succeeds: a failed refresh must not leave the
      // previous text on show as if it were the preview of the current text.
      if (this._frame) this._frame.srcdoc = '';
      const url = previewId ? `${previewUrl}?id=${encodeURIComponent(previewId)}` : previewUrl;
      const body = new FormData();
      body.append('text', this._source.value);
      try {
        const response = await fetch(url, { method: 'POST', body, headers: { Accept: 'application/json' } });
        const data = await response.json().catch(() => ({}));
        if (!response.ok) throw new Error(data.error || `Preview failed (${response.status})`);
        if (generation !== this._previewGeneration) return;
        this._renderFrame(data.html || '');
      } catch (err) {
        if (generation !== this._previewGeneration) return;
        this.previewError = err.message || 'Could not render the preview';
      } finally {
        if (generation === this._previewGeneration) this.previewLoading = false;
      }
    },

    showWrite() {
      this._previewGeneration++;
      this.previewing = false;
      this.previewLoading = false;
      this.previewError = '';
      if (!this.view) return;
      this._container.hidden = false;
      this.view.focus();
    },

    _renderFrame(html) {
      if (!this._frame) return;
      const links = PREVIEW_STYLESHEETS.map((href) => `<link rel="stylesheet" href="${href}">`).join('\n');
      // <base target="_blank">: a link in the preview opens a tab rather than
      // navigating the frame.
      this._frame.srcdoc = `<!doctype html><html><head>
<meta charset="utf-8">
<base target="_blank">
${links}
<style>body{margin:0;padding:1rem;background:#fff;color:#1c1917;}
${PREVIEW_FOCUS_CSS}</style>
</head><body ${PREVIEW_BODY_ATTRS}><div class="prose lg:prose-xl max-w-none font-sans">${html}</div></body></html>`;
    },

    focusEditor(event) {
      if (!this.view) return;
      event?.preventDefault();
      this.view.focus();
    },

    _run(command) {
      if (this.view && !this.previewing) command(this.view);
    },
    bold() { this._run(commands.bold); },
    italic() { this._run(commands.italic); },
    link() { this._run(commands.insertLink); },
    heading() { this._run(commands.heading); },
    bulletList() { this._run(commands.bulletList); },
    numberedList() { this._run(commands.numberedList); },
    inlineCode() { this._run(commands.inlineCode); },

    destroy() {
      this._destroyed = true;
      this._labelObserver?.disconnect();
      this._liveRegion?.destroy();
      if (this.view) {
        this.view.destroy();
        this.view = null;
      }
    },
  };
}
