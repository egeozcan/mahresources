// markdownCompact: what the `compact` markdownEditor adds so a text block's source
// sits where its rendering was (docs/plans/2026-12-17-note-editing-ux.md, section 1,
// "Text"): inherited prose metrics, a highlight style that keeps the marks light,
// and paragraph and list spacing copied from the prose rendering onto the source
// lines. The spacing is a StateField over the whole document, not a ViewPlugin,
// whose decorations cover only the drawn viewport, so CodeMirror's height map never
// has to estimate undrawn lines without the spacing.
import { EditorView, Decoration } from '@codemirror/view';
import { StateField, StateEffect } from '@codemirror/state';
import { HighlightStyle } from '@codemirror/language';
import { tags } from '@lezer/highlight';

const px = (value) => {
  const n = parseFloat(value);
  return Number.isFinite(n) ? n : 0;
};

// The prose margins a rendering has, per kind. Used when no probe is available
// (a unit test); a page reads the real ones from a probe.
export const DEFAULT_METRICS = {
  p: { mt: 20, mb: 20 },
  list: { mt: 20, mb: 20 },
  li: { mt: 8 },
  h: {
    1: { fs: '36px', fw: '800', lh: '40px', mt: 0, mb: 32 },
    2: { fs: '24px', fw: '700', lh: '32px', mt: 48, mb: 24 },
    3: { fs: '20px', fw: '600', lh: '32px', mt: 32, mb: 12 },
    4: { fs: '16px', fw: '600', lh: '28px', mt: 24, mb: 8 },
    5: { fs: '16px', fw: '400', lh: '28px', mt: 0, mb: 0 },
    6: { fs: '16px', fw: '400', lh: '28px', mt: 0, mb: 0 },
  },
};

/**
 * Read the margins of a prose rendering from a hidden probe appended to `host`
 * (the note's own sheet, so a note type's custom_css applies to it as it does to
 * the rendering). The measured elements are neither first nor last child: the
 * prose `:first-child` and `:last-child` rules zero their margins.
 */
export function measureProse(host) {
  const probe = document.createElement('div');
  probe.className = 'prose max-w-none font-sans';
  probe.setAttribute('aria-hidden', 'true');
  probe.style.cssText = 'position:absolute;visibility:hidden;pointer-events:none;left:0;top:0;width:200px;contain:layout';
  probe.innerHTML = '<p>s</p><p data-k="p">x</p><ul data-k="ul"><li>x</li><li data-k="li">x</li></ul>'
    + [1, 2, 3, 4, 5, 6].map((n) => `<h${n} data-k="h${n}">x</h${n}>`).join('')
    + '<p>s</p>';
  host.appendChild(probe);
  try {
    const cs = (key) => getComputedStyle(probe.querySelector(`[data-k="${key}"]`));
    const m = { p: {}, list: {}, li: {}, h: {} };
    m.p = { mt: px(cs('p').marginTop), mb: px(cs('p').marginBottom) };
    m.list = { mt: px(cs('ul').marginTop), mb: px(cs('ul').marginBottom) };
    m.li = { mt: px(cs('li').marginTop) };
    for (const n of [1, 2, 3, 4, 5, 6]) {
      const c = cs('h' + n);
      m.h[n] = { fs: c.fontSize, fw: c.fontWeight, lh: c.lineHeight, mt: px(c.marginTop), mb: px(c.marginBottom) };
    }
    return m;
  } finally {
    probe.remove();
  }
}

const HEADING = /^(#{1,6})\s/;
const LIST_ITEM = /^\s*([-*+]|\d{1,9}[.)])\s/;
const INDENTED = /^(\s{2,}|\t)\S/;

/**
 * What a source line is, for spacing: blank, a heading (`h1` to `h6`), a list item
 * (`li`), a continuation of one (`lc`, indented under a list line) or a paragraph
 * line (`p`). `prev` is the previous line's kind.
 */
export function lineKind(text, prev) {
  if (text.trim() === '') return 'blank';
  const h = HEADING.exec(text);
  if (h) return 'h' + h[1].length;
  if (LIST_ITEM.test(text)) return 'li';
  if (INDENTED.test(text) && (prev === 'li' || prev === 'lc')) return 'lc';
  return 'p';
}

// The margin family a kind collapses with.
const family = (kind) => (kind === 'li' || kind === 'lc' ? 'list' : kind[0] === 'h' ? 'h' : 'p');

const mt = (m, kind) => (family(kind) === 'h' ? m.h[kind[1]].mt : m[family(kind)].mt);
const mb = (m, kind) => (family(kind) === 'h' ? m.h[kind[1]].mb : m[family(kind)].mb);

/**
 * The spacing decorations for lines first..last (1-based) of `doc` (anything with
 * `lines`, and `line(n)` returning `{ text, from }`). Returns `[from, spec]` pairs.
 * The spacing of a line depends only on the line before it and, for the first of a
 * run of blank lines, on the next line with text, which is what makes a recompute of
 * the lines a change touched (plus their neighbours, see `affectedLines`) enough.
 */
export function spacingDecorations(doc, first, last, m) {
  const out = [];
  // The kind of the line before `first`. A continuation line needs the kind before
  // it, and that chain ends at a list item, so a short look back settles it.
  let prevKind = 'blank';
  for (let n = Math.max(1, first - 30); n < first; n++) prevKind = lineKind(doc.line(n).text, prevKind);
  for (let n = first; n <= last; n++) {
    const line = doc.line(n);
    const kind = lineKind(line.text, prevKind);
    if (kind === 'blank') {
      if (n > 1 && prevKind === 'blank') {
        out.push([line.from, { class: 'cm-md-blank cm-md-blank-0', style: 'height:0;overflow:hidden' }]);
      } else if (n > 1) {
        // The collapsed margin between the text before and the text after.
        let next = null;
        for (let j = n + 1; j <= doc.lines; j++) {
          const t = doc.line(j).text;
          if (t.trim() !== '') { next = lineKind(t, 'blank'); break; }
        }
        const gap = Math.max(mb(m, prevKind), next ? mt(m, next) : 0);
        out.push([line.from, { class: 'cm-md-blank', style: `height:${gap}px;overflow:hidden` }]);
      }
      prevKind = kind;
      continue;
    }
    const style = [];
    let cls;
    if (kind[0] === 'h') {
      const h = m.h[kind[1]];
      cls = 'cm-md-h cm-md-' + kind;
      style.push(`font-size:${h.fs}`, `font-weight:${h.fw}`, `line-height:${h.lh}`);
    } else if (kind === 'li') {
      cls = 'cm-md-li';
    }
    // Text straight under other text: the gap the rendering puts between the two.
    // A paragraph line under paragraph or list text is the same paragraph.
    if (prevKind !== 'blank') {
      let gap = 0;
      if (kind === 'li' && family(prevKind) === 'list') gap = m.li.mt;
      else if (kind === 'p') gap = family(prevKind) === 'h' ? Math.max(mb(m, prevKind), m.p.mt) : 0;
      else if (kind !== 'lc') gap = Math.max(mb(m, prevKind), mt(m, kind));
      if (gap > 0) style.push(`padding-top:${gap}px`);
    }
    if (cls || style.length) out.push([line.from, { class: cls, style: style.join(';') || undefined }]);
    prevKind = kind;
  }
  return out;
}

/**
 * The lines a change can affect: those it touched, the run of blank lines around
 * them (the first blank of a run reads the next line with text) and one line on
 * each side (a line's gap reads the line before it).
 */
export function affectedLines(doc, firstLine, lastLine) {
  let first = firstLine;
  while (first > 1 && doc.line(first - 1).text.trim() === '') first--;
  first = Math.max(1, first - 1);
  let last = lastLine;
  while (last < doc.lines && doc.line(last + 1).text.trim() === '') last++;
  last = Math.min(doc.lines, last + 1);
  return [first, last];
}

function build(doc, first, last, m) {
  return spacingDecorations(doc, first, last, m).map(([from, spec]) => {
    const attributes = spec.style ? { style: spec.style } : {};
    return Decoration.line({ attributes, class: spec.class }).range(from);
  });
}

/**
 * The spacing field. `getMetrics` is read when the field is created and again by
 * `remeasure` (the web font arrived late and the margins changed).
 */
export function spacingField(getMetrics) {
  let metrics = getMetrics();
  const field = StateField.define({
    create(state) {
      return Decoration.set(build(state.doc, 1, state.doc.lines, metrics), true);
    },
    update(decos, tr) {
      if (tr.effects.some((e) => e.is(remeasureEffect))) {
        metrics = getMetrics();
        return Decoration.set(build(tr.state.doc, 1, tr.state.doc.lines, metrics), true);
      }
      if (!tr.docChanged) return decos;
      decos = decos.map(tr.changes);
      const ranges = [];
      tr.changes.iterChangedRanges((_fa, _ta, fromB, toB) => {
        const doc = tr.state.doc;
        const [a, b] = affectedLines(doc, doc.lineAt(fromB).number, doc.lineAt(Math.min(toB, doc.length)).number);
        ranges.push([a, b]);
      });
      ranges.sort((x, y) => x[0] - y[0]);
      const merged = [];
      for (const r of ranges) {
        const top = merged[merged.length - 1];
        if (top && r[0] <= top[1] + 1) top[1] = Math.max(top[1], r[1]);
        else merged.push([...r]);
      }
      for (const [a, b] of merged) {
        const from = tr.state.doc.line(a).from;
        const to = tr.state.doc.line(b).to;
        decos = decos.update({
          filterFrom: from,
          filterTo: to,
          filter: () => false,
          add: build(tr.state.doc, a, b, metrics),
        });
      }
      return decos;
    },
    provide: (f) => EditorView.decorations.from(f),
  });
  return field;
}

export const remeasureEffect = StateEffect.define();

// The marks are stone-500 (4.8:1 on white, WCAG 1.4.3) and what they mark is styled
// as in prose, through @lezer/highlight tags.
const MARK = '#78716c';
export const compactHighlight = HighlightStyle.define([
  { tag: tags.processingInstruction, color: MARK },
  { tag: tags.meta, color: MARK },
  { tag: tags.contentSeparator, color: MARK },
  { tag: tags.url, color: MARK },
  { tag: tags.heading, fontWeight: 'bold' },
  { tag: tags.strong, fontWeight: 'bold' },
  { tag: tags.emphasis, fontStyle: 'italic' },
  { tag: tags.strikethrough, textDecoration: 'line-through' },
  { tag: tags.link, color: '#b45309', textDecoration: 'underline' },
  { tag: tags.quote, color: '#57534e' },
]);

/** The theme of a text block's compact editor: the rendering's metrics. */
export function compactTheme() {
  return EditorView.theme({
    '&': { fontSize: '1rem' },
    '.cm-scroller': { fontFamily: 'inherit', lineHeight: '1.75', minHeight: '1.75rem', overflow: 'visible' },
    '.cm-content': { padding: '0', fontFamily: 'inherit' },
    // CodeMirror wraps with break-spaces, where a space at the end of a line takes room
    // and can push the last word of that line down. The rendering hangs it (normal
    // wrapping), so a paragraph wrapped at the same width gained a line in the editor.
    '.cm-content.cm-lineWrapping': { whiteSpace: 'pre-wrap' },
    '.cm-line': { padding: '0' },
  });
}

/** The page's clearance for the caret: below the site header and the sticky mode bar. */
export function barScrollMargin() {
  return EditorView.scrollMargins.of(() => {
    const cs = getComputedStyle(document.documentElement);
    const top = px(cs.getPropertyValue('--note-bar-top')) + px(cs.getPropertyValue('--note-bar-height'));
    return top > 0 ? { top: top + 8 } : null;
  });
}
