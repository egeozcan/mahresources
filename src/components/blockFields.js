// src/components/blockFields.js
// Shared helpers for the borderless single-field editors of a note's heading and
// to-do blocks (docs/plans/2026-12-17-note-editing-ux.md, section 1): auto-height
// for browsers without `field-sizing: content`, single-line paste, and the
// caret tests arrow-key crossing between blocks needs.

/** True when the browser sizes a textarea to its content by itself. */
export function supportsFieldSizing() {
  try {
    return !!(typeof CSS !== 'undefined' && CSS.supports && CSS.supports('field-sizing', 'content'));
  } catch (e) {
    return false;
  }
}

/**
 * Where `field-sizing: content` is missing, size a field to its content: the
 * script sets the height (public/index.css switches the CSS to fixed under
 * html.no-field-sizing). A no-op where the browser does it, and for a field that
 * is not laid out (its height would come back as 0).
 */
export function fitField(el) {
  if (!el || !document.documentElement.classList.contains('no-field-sizing')) return;
  if (!el.isConnected || el.clientWidth === 0) return;
  el.style.height = 'auto';
  // scrollHeight counts a glyph that overflows its line box (a 30px heading in
  // a 36px line reads 37), which the rendering does not: whole lines only.
  const line = parseFloat(getComputedStyle(el).lineHeight);
  const content = el.scrollHeight;
  el.style.height = (line > 0 ? Math.max(1, Math.round(content / line)) * line : content) + 'px';
}

/** Paste as one line: newlines in the clipboard text become spaces. */
export function pasteAsLine(event) {
  const text = event.clipboardData?.getData('text/plain');
  if (typeof text !== 'string' || !/[\r\n]/.test(text)) return;
  event.preventDefault();
  const el = event.target;
  const line = text.replace(/\s*[\r\n]+\s*/g, ' ');
  el.setRangeText(line, el.selectionStart, el.selectionEnd, 'end');
  el.dispatchEvent(new Event('input', { bubbles: true }));
}

/** An Enter or Backspace that belongs to an IME composition is never ours. */
export function isComposing(event) {
  return event.isComposing || event.keyCode === 229;
}

/**
 * Whether the caret of a textarea is on its first (`up`) or last (`down`) visual
 * line. A mirror of the field, laid out with the same text metrics and width,
 * measures where the caret falls. A selection is not a caret: false.
 */
export function caretOnEdgeLine(el, direction) {
  if (el.selectionStart !== el.selectionEnd) return false;
  const style = getComputedStyle(el);
  const mirror = document.createElement('div');
  for (const prop of ['boxSizing', 'width', 'fontFamily', 'fontSize', 'fontWeight', 'fontStyle', 'letterSpacing',
    'textTransform', 'wordSpacing', 'textIndent', 'lineHeight', 'paddingTop', 'paddingRight', 'paddingBottom',
    'paddingLeft', 'borderTopWidth', 'borderRightWidth', 'borderBottomWidth', 'borderLeftWidth', 'tabSize']) {
    mirror.style[prop] = style[prop];
  }
  mirror.style.cssText += ';position:absolute;visibility:hidden;top:0;left:-9999px;white-space:pre-wrap;overflow-wrap:break-word;word-break:' + style.wordBreak;
  const caret = el.selectionStart;
  mirror.textContent = el.value.slice(0, caret);
  // The marker is the character after the caret, so a caret at a wrap point is
  // measured on the line it will be drawn on (a trailing space would hang on the
  // previous one).
  const here = document.createElement('span');
  here.textContent = el.value.charAt(caret) || '\u200b';
  mirror.appendChild(here);
  mirror.appendChild(document.createTextNode(el.value.slice(caret + 1)));
  document.body.appendChild(mirror);
  const lineHeight = parseFloat(style.lineHeight) || here.offsetHeight || 1;
  const y = here.offsetTop;
  const total = mirror.scrollHeight - (parseFloat(style.paddingTop) || 0) - (parseFloat(style.paddingBottom) || 0);
  mirror.remove();
  const half = lineHeight / 2;
  return direction === 'up' ? y < half : y + lineHeight > total - half;
}

/**
 * Put the caret into an element that crossing an edge arrived at: the start of
 * a field when moving down, its end when moving up. An editor that is not a
 * native field (CodeMirror) offers `el._enterFrom(direction)`; anything else
 * (an Edit pill, a handle) is just focused.
 */
export function enterField(el, direction) {
  if (typeof el._enterFrom === 'function') {
    el._enterFrom(direction);
    return;
  }
  el.focus({ preventScroll: false });
  if (el instanceof HTMLTextAreaElement || el instanceof HTMLInputElement) {
    const at = direction === 'down' ? 0 : el.value.length;
    el.setSelectionRange(at, at);
  }
}

// What a field's editor shows for each heading level: the view's own classes.
export const HEADING_CLASSES = {
  1: 'text-3xl font-bold',
  2: 'text-2xl font-bold',
  3: 'text-xl font-bold',
  4: 'text-lg font-bold',
  5: 'text-base font-bold',
  6: 'text-sm font-bold uppercase tracking-wide',
};
