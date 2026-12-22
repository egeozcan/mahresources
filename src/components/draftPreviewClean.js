// cleanDraftHtml rebuilds a rendered draft template from an allow-list before
// the draft review shows it in a static frame.
//
// The frame is sandbox="" (no scripts, forms, popups or top navigation) with a
// CSP that stops requests. Neither stops a frame navigating itself: a clicked
// link, a meta refresh, or an SVG <set> that writes a link after any cleaning
// would all send a URL to wherever the draft points. Nothing outside the lists
// below survives, so a construct nobody thought of is dropped by default.
//
// The input is parsed with DOMParser, which is inert: nothing loads or runs
// while it is parsed. Alpine attributes are counted before they are dropped,
// for the note under the preview.

const HTML_NS = 'http://www.w3.org/1999/xhtml';
const SVG_NS = 'http://www.w3.org/2000/svg';
const XLINK_NS = 'http://www.w3.org/1999/xlink';

const HTML_ELEMENTS = new Set([
  'div', 'span', 'p', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'ul', 'ol', 'li', 'dl', 'dt', 'dd',
  'table', 'thead', 'tbody', 'tfoot', 'tr', 'th', 'td', 'caption', 'colgroup', 'col',
  'section', 'article', 'header', 'footer', 'aside', 'nav', 'main', 'figure', 'figcaption',
  'blockquote', 'pre', 'code', 'em', 'strong', 'b', 'i', 'u', 's', 'small', 'sub', 'sup',
  'mark', 'abbr', 'time', 'br', 'hr', 'img', 'picture', 'source', 'details', 'summary', 'a',
  'label', 'progress', 'meter', 'q', 'cite', 'kbd', 'samp', 'var', 'del', 'ins', 'wbr', 'button',
]);

const SVG_ELEMENTS = new Set([
  'svg', 'g', 'path', 'rect', 'circle', 'ellipse', 'line', 'polyline', 'polygon', 'text', 'tspan',
  'defs', 'use', 'symbol', 'title', 'desc', 'linearGradient', 'radialGradient', 'stop', 'clipPath', 'mask',
]);

// Dropped together with everything inside them: their content is code, a
// document of its own, or text that only made sense as a control's value.
const DROP_WITH_CONTENT = new Set([
  'script', 'style', 'template', 'noscript', 'iframe', 'frame', 'frameset', 'object', 'embed',
  'textarea', 'select', 'option', 'title', 'xmp', 'noembed', 'noframes', 'plaintext', 'math',
  'set', 'animate', 'animateMotion', 'animateTransform', 'foreignObject', 'audio', 'video', 'canvas',
]);

const HTML_ATTRS = new Set([
  'class', 'id', 'style', 'title', 'lang', 'dir', 'role', 'alt', 'width', 'height',
  'colspan', 'rowspan', 'span', 'datetime', 'open', 'value', 'max', 'min', 'low', 'high', 'optimum', 'cite',
]);

const SVG_ATTRS = new Set([
  'class', 'id', 'style', 'lang', 'role', 'viewBox', 'preserveAspectRatio', 'width', 'height',
  'd', 'x', 'y', 'x1', 'y1', 'x2', 'y2', 'cx', 'cy', 'r', 'rx', 'ry', 'fx', 'fy', 'dx', 'dy', 'points',
  'fill', 'fill-opacity', 'fill-rule', 'stroke', 'stroke-width', 'stroke-linecap', 'stroke-linejoin',
  'stroke-dasharray', 'stroke-dashoffset', 'stroke-opacity', 'stroke-miterlimit', 'transform', 'opacity',
  'offset', 'stop-color', 'stop-opacity', 'gradientUnits', 'gradientTransform', 'spreadMethod',
  'clip-path', 'clip-rule', 'clipPathUnits', 'mask', 'maskUnits', 'maskContentUnits',
  'font-size', 'font-family', 'font-weight', 'font-style', 'text-anchor', 'dominant-baseline',
  'letter-spacing', 'textLength', 'lengthAdjust', 'rotate', 'pathLength', 'vector-effect', 'visibility', 'display',
]);

// Shortcode web components that draw themselves with scripts, which the static
// frame never runs. Their server-rendered children are kept; the preview is
// marked incomplete. <meta-shortcode> is not here: its value travels in
// data-value, so it is shown as text (metaShortcodeText).
const SCRIPTED_COMPONENTS = new Set([
  'lazy-shortcode', 'details-shortcode', 'reload-shortcode', 'autorefresh-shortcode',
  'calendar-shortcode', 'mrql-pager', 'tabs-shortcode', 'action-shortcode', 'inline-edit', 'expandable-text',
]);

// As schema-core's titleCase, which <meta-shortcode> labels an empty value with.
/** @param {string} key */
function titleCase(key) {
  return key.replace(/([a-z])([A-Z])/g, '$1 $2').replace(/[_-]/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
}

/**
 * The text <meta-shortcode> shows when it is not editing, for the plain cases:
 * the value (JSON for an object or array), else its default, else
 * "Label: —", and nothing at all with data-hide-empty="true". Formats a script
 * would add (dates, enum labels, x-display renderers) are not applied.
 * @param {Element} el
 */
function metaShortcodeText(el) {
  const raw = el.getAttribute('data-value') || '';
  let value;
  if (raw) {
    try { value = JSON.parse(raw); } catch { value = raw; }
  }
  const empty = value === undefined || value === null || (typeof value === 'string' && value.trim() === '');
  if (!empty) return value !== null && typeof value === 'object' ? JSON.stringify(value) : String(value);
  if (el.getAttribute('data-hide-empty') === 'true') return '';
  const fallback = el.getAttribute('data-default') || '';
  if (fallback) return fallback;
  let title = '';
  try { title = JSON.parse(el.getAttribute('data-schema') || 'null')?.title || ''; } catch { /* no title */ }
  const path = (el.getAttribute('data-path') || '').split('.');
  return `${title || titleCase(path[path.length - 1])}: —`;
}

// The Alpine directives that change what is shown, so a static render of them
// is incomplete rather than merely inert.
const SHAPING_DIRECTIVES = /^x-(text|html|for|if)$/;

/** @param {string} name */
function isAlpineAttribute(name) {
  return name.startsWith('x-') || name.startsWith('@') || name.startsWith(':');
}

/**
 * @param {Element} el
 * @param {boolean} svg
 * @param {string} name
 * @param {string} value
 */
function keepAttribute(el, svg, name, value) {
  const lower = name.toLowerCase();
  if (lower.startsWith('on') || isAlpineAttribute(lower)) return false;
  if (lower.startsWith('aria-') || lower.startsWith('data-')) return true;
  if (lower === 'href' || lower === 'xlink:href') return svg && el.localName === 'use' && value.startsWith('#');
  if (svg) return SVG_ATTRS.has(name);
  if (lower === 'src' || lower === 'srcset') return el.localName === 'img' || el.localName === 'source';
  return HTML_ATTRS.has(lower);
}

/**
 * Counts Alpine attributes in a parsed subtree, template contents included.
 * @param {ParentNode} root
 * @param {{ count: number, shaping: boolean }} tally
 */
function countAlpine(root, tally) {
  for (const el of root.querySelectorAll('*')) {
    for (const attr of el.attributes) {
      if (!isAlpineAttribute(attr.name)) continue;
      tally.count++;
      if (SHAPING_DIRECTIVES.test(attr.name)) tally.shaping = true;
    }
    if (el.localName === 'template') countAlpine(/** @type {HTMLTemplateElement} */ (el).content, tally);
  }
}

/**
 * @param {string} html
 * @returns {{ html: string, alpineCount: number, componentCount: number, incomplete: boolean }}
 */
export function cleanDraftHtml(html) {
  const source = new DOMParser().parseFromString(`<!doctype html><html><body>${html || ''}</body></html>`, 'text/html');
  const tally = { count: 0, shaping: false };
  let componentCount = 0;
  countAlpine(source.body, tally);

  const out = document.implementation.createHTMLDocument('');
  const container = out.createElement('div');

  /**
   * @param {Node} node
   * @param {Node} parent
   */
  const copy = (node, parent) => {
    if (node.nodeType === Node.TEXT_NODE) {
      parent.appendChild(out.createTextNode(node.textContent || ''));
      return;
    }
    if (node.nodeType !== Node.ELEMENT_NODE) return; // comments, processing instructions
    const el = /** @type {Element} */ (node);
    const svg = el.namespaceURI === SVG_NS;
    const html = el.namespaceURI === HTML_NS || el.namespaceURI === null;
    const name = el.localName;
    // An SVG <title> is a tooltip and kept; an HTML one is document metadata.
    if (DROP_WITH_CONTENT.has(name) && !(svg && SVG_ELEMENTS.has(name))) return;
    if (html && name === 'meta-shortcode') {
      const text = metaShortcodeText(el);
      if (!text) return;
      const span = out.createElement('span');
      span.setAttribute('class', 'meta-shortcode');
      span.textContent = text;
      parent.appendChild(span);
      return;
    }
    if (html && SCRIPTED_COMPONENTS.has(name)) componentCount++;
    const allowed = (svg && SVG_ELEMENTS.has(name)) || (html && HTML_ELEMENTS.has(name));
    if (!allowed) {
      // An unlisted container keeps its text and listed descendants.
      for (const child of el.childNodes) copy(child, parent);
      return;
    }
    const clone = svg ? out.createElementNS(SVG_NS, name) : out.createElement(name);
    for (const attr of el.attributes) {
      if (!keepAttribute(el, svg, attr.name, attr.value)) continue;
      if (attr.name === 'xlink:href') clone.setAttributeNS(XLINK_NS, 'xlink:href', attr.value);
      else clone.setAttribute(attr.name, attr.value);
    }
    // Nothing inside the frame takes focus on its own: the frame is one Tab stop.
    if (name === 'summary' || name === 'button' || el.hasAttribute('tabindex')) clone.setAttribute('tabindex', '-1');
    // With no form in the frame and no script, a button only looks like one.
    if (name === 'button') clone.setAttribute('type', 'button');
    parent.appendChild(clone);
    for (const child of el.childNodes) copy(child, clone);
  };

  for (const child of source.body.childNodes) copy(child, container);
  return { html: container.innerHTML, alpineCount: tally.count, componentCount, incomplete: tally.shaping || componentCount > 0 };
}
