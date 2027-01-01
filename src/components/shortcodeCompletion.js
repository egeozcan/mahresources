// Shortcode autocomplete + hover docs for the CodeMirror template editors.
// Fed by a once-per-page-cached fetch of /v1/shortcodes/docs, it completes
// shortcode names, attribute names, and closed-enum / meta-path values, and
// shows a hover doc card over a shortcode name.
import { hoverTooltip, EditorView } from '@codemirror/view';
import { startCompletion } from '@codemirror/autocomplete';
import { htmlCompletionSource } from '@codemirror/lang-html';
import { cssCompletionSource } from '@codemirror/lang-css';

let _docsPromise = null;

// loadDocs fetches the shortcode catalogue once per page and caches it.
export function loadDocs() {
  if (!_docsPromise) {
    _docsPromise = fetch('/v1/shortcodes/docs')
      .then((r) => (r.ok ? r.json() : []))
      .catch(() => []);
  }
  return _docsPromise;
}

// For tests: reset the cache.
export function _resetDocsCache() {
  _docsPromise = null;
}

function findDoc(docs, name) {
  return docs.find((d) => d.name === name) || null;
}

// schemaPaths walks a JSON Schema string and returns dot-notation paths from
// nested `properties`. Best-effort: returns [] on invalid JSON.
function schemaPaths(schemaStr) {
  if (!schemaStr) return [];
  let schema;
  try {
    schema = JSON.parse(schemaStr);
  } catch (e) {
    return [];
  }
  const paths = [];
  const walk = (node, prefix, depth) => {
    if (!node || typeof node !== 'object' || depth > 12) return;
    const props = node.properties;
    if (props && typeof props === 'object') {
      for (const key of Object.keys(props)) {
        const path = prefix ? `${prefix}.${key}` : key;
        paths.push(path);
        walk(props[key], path, depth + 1);
      }
    }
  };
  walk(schema, '', 0);
  return paths;
}

function attrInfo(attr) {
  const bits = [];
  if (attr.required) bits.push('required');
  if (attr.type) bits.push(attr.type);
  if (attr.default) bits.push(`default: ${attr.default}`);
  const head = bits.length ? `(${bits.join(', ')}) ` : '';
  return head + (attr.description || '');
}

// shortcodeOverrideSource composes the shortcode completion with the editor's
// language completion into a single override source: inside a shortcode bracket
// it returns shortcode completions only (so HTML tag suggestions don't clutter);
// everywhere else it delegates to the html/css completion so normal editing is
// unaffected. This is used as autocompletion({ override: [...] }) — the only
// reliable way to keep the two source sets from cross-contaminating, since they
// anchor completions at different offsets.
export function shortcodeOverrideSource(mode, schemaProvider) {
  const scSource = shortcodeCompletionSource(schemaProvider);
  const langSource = mode === 'css' ? cssCompletionSource : mode === 'html' ? htmlCompletionSource : null;
  return async (context) => {
    const sc = await scSource(context);
    if (sc && sc.options && sc.options.length) return sc;
    return langSource ? langSource(context) : null;
  };
}

// shortcodeCompletionSource returns a CodeMirror completion source. schemaProvider
// is an optional () => string returning the MetaSchema JSON of the form being
// edited, used for [meta]/[conditional] path=... value completion.
export function shortcodeCompletionSource(schemaProvider) {
  return async (context) => {
    const before = context.state.sliceDoc(0, context.pos);
    const lastOpen = before.lastIndexOf('[');
    const lastClose = before.lastIndexOf(']');
    if (lastOpen < 0 || lastOpen < lastClose) {
      return null; // not inside an open bracket — let other sources handle it
    }
    const seg = before.slice(lastOpen); // "[name attr=\"v" up to cursor

    const docs = await loadDocs();
    if (!docs.length) return null;

    // 1) Completing the shortcode name: "[na" (no space yet, not a closing tag).
    const nameMatch = /^\[([a-zA-Z0-9:_-]*)$/.exec(seg);
    if (nameMatch) {
      const partial = nameMatch[1];
      const from = context.pos - partial.length;
      return {
        from,
        to: context.pos,
        options: docs.map((d) => nameOption(d)),
        validFor: /^[a-zA-Z0-9:_-]*$/,
      };
    }

    // Resolve the shortcode name for attribute/value completion.
    const scMatch = /^\[([a-zA-Z][a-zA-Z0-9:_-]*)\s/.exec(seg);
    if (!scMatch) return null;
    const doc = findDoc(docs, scMatch[1]);
    if (!doc) return null;

    // 2) Completing an attribute VALUE inside quotes: attr="par|
    const valMatch = /([\w-]+)=("|')([^"']*)$/.exec(seg);
    if (valMatch) {
      const [, attrName, , partial] = valMatch;
      const from = context.pos - partial.length;
      const values = valueOptionsFor(doc, attrName, schemaProvider, () => seg + openerRest(context, valMatch[2]));
      if (!values.length) return null;
      return {
        from,
        to: context.pos,
        options: values.map((v) => ({ label: v, type: 'enum' })),
        validFor: /^[\w.\-:]*$/,
      };
    }

    // 3) Completing an attribute NAME: after whitespace, partial word.
    const attrMatch = /\s([\w-]*)$/.exec(seg);
    if (attrMatch) {
      const partial = attrMatch[1];
      const from = context.pos - partial.length;
      const options = (doc.attrs || [])
        .filter((a) => !a.wildcard)
        .map((a) => attrOption(a));
      if (!options.length) return null;
      return {
        from,
        to: context.pos,
        options,
        validFor: /^[\w-]*$/,
      };
    }

    return null;
  };
}

function nameOption(d) {
  const isBlockRequired = d.isBlock === 'required';
  const opt = {
    label: d.name,
    type: 'keyword',
    detail: isBlockRequired ? 'block' : '',
    info: d.description || d.syntax,
  };
  if (isBlockRequired) {
    opt.apply = (view, _completion, from, to) => {
      const head = `${d.name}]\n  `;
      const insert = `${head}\n[/${d.name}]`;
      view.dispatch({
        changes: { from, to, insert },
        selection: { anchor: from + head.length },
      });
    };
  } else {
    opt.apply = `${d.name} `;
  }
  return opt;
}

function attrOption(attr) {
  return {
    label: attr.name,
    type: 'property',
    detail: attr.required ? 'required' : '',
    boost: attr.required ? 1 : 0,
    info: attrInfo(attr),
    apply: (view, _completion, from, to) => {
      const insert = `${attr.name}=""`;
      view.dispatch({
        changes: { from, to, insert },
        selection: { anchor: from + attr.name.length + 2 },
      });
    },
  };
}

// openerRest is the text after the caret up to the end of the current opener,
// so the whole opener's attributes are known. openQuote is the quote the caret
// sits inside, if any.
//
// The server's opener pattern prefers a quoted run ("…" or '…') but treats a
// quote that never closes as a plain character, and ends at the first ]
// outside a quoted run. The look-ahead is bounded: an opener longer than
// OPENER_LOOKAHEAD after the caret reads as if it ended there.
const OPENER_LOOKAHEAD = 1 << 16;
const OPENER_CHUNK = 4096;
function openerRest(context, openQuote = null) {
  const docLen = context.state.doc ? context.state.doc.length : context.pos + OPENER_LOOKAHEAD;
  const end = Math.min(docLen, context.pos + OPENER_LOOKAHEAD);
  // Read in chunks, so text past a short opener is never copied.
  let rest = '';
  const grow = () => {
    const from = context.pos + rest.length;
    if (from >= end) return false;
    const chunk = context.state.sliceDoc(from, Math.min(from + OPENER_CHUNK, end));
    if (!chunk) return false;
    rest += chunk;
    return true;
  };
  // A quote with no later match is plain text; once one is missing, every
  // later quote of that kind is too.
  const unclosed = { '"': false, "'": false };
  const closer = (q, from) => {
    if (unclosed[q]) return -1;
    let at = rest.indexOf(q, from);
    while (at < 0) {
      const searched = rest.length;
      if (!grow()) {
        unclosed[q] = true;
        return -1;
      }
      at = rest.indexOf(q, Math.max(from, searched));
    }
    return at;
  };
  let i = 0;
  if (openQuote) {
    const at = closer(openQuote, 0);
    if (at >= 0) i = at + 1;
  }
  for (;;) {
    if (i >= rest.length && !grow()) return backtrackedOpener(rest, openQuote);
    const ch = rest[i];
    if (ch === '"' || ch === "'") {
      const at = closer(ch, i + 1);
      if (at >= 0) i = at;
    } else if (ch === ']') {
      return rest.slice(0, i);
    }
    i++;
  }
}

// backtrackedOpener is openerRest's answer once the preferred path (every
// quote paired with its next match) found no ]: like the server's regex, it
// backtracks, treating a quote as plain text where pairing it leads to no ].
// end[i] is where the opener ends when the scan reaches i outside a quote,
// or -1; filled right to left, so the whole thing is linear.
function backtrackedOpener(rest, openQuote) {
  const n = rest.length;
  const next = { '"': new Int32Array(n + 1), "'": new Int32Array(n + 1) };
  next['"'][n] = -1;
  next["'"][n] = -1;
  for (let i = n - 1; i >= 0; i--) {
    next['"'][i] = rest[i] === '"' ? i : next['"'][i + 1];
    next["'"][i] = rest[i] === "'" ? i : next["'"][i + 1];
  }
  const end = new Int32Array(n + 1);
  end[n] = -1;
  for (let i = n - 1; i >= 0; i--) {
    const ch = rest[i];
    if (ch === ']') {
      end[i] = i;
    } else if (ch === '"' || ch === "'") {
      const c = next[ch][i + 1];
      const paired = c >= 0 ? end[c + 1] : -1;
      end[i] = paired >= 0 ? paired : end[i + 1];
    } else {
      end[i] = end[i + 1];
    }
  }
  let at = -1;
  if (openQuote) {
    const c = next[openQuote][0];
    if (c >= 0) at = end[c + 1];
  }
  if (at < 0) at = end[0];
  return at >= 0 ? rest.slice(0, at) : rest;
}

// decodeEntities decodes HTML character references with the browser's
// parser, the same table Go's html.UnescapeString uses. < is escaped first,
// so the text is never parsed as markup.
let entityDecoder = null;
function decodeEntities(text) {
  if (!text.includes('&')) return text;
  text = goNumericRefs(text);
  if (typeof document === 'undefined') {
    return text.replace(/&(?:#0*(\d{1,8})|#x0*([0-9a-f]{1,7}));?|&(quot|apos|amp);/gi, (m, dec, hex, name) => {
      if (name) return { quot: '"', apos: "'", amp: '&' }[name.toLowerCase()];
      const code = dec !== undefined ? parseInt(dec, 10) : parseInt(hex, 16);
      return code > 0 && code <= 0x10ffff ? String.fromCodePoint(code) : m;
    });
  }
  if (!entityDecoder) {
    entityDecoder = document.implementation.createHTMLDocument('').createElement('textarea');
  }
  entityDecoder.innerHTML = text.replace(/</g, '&lt;');
  return entityDecoder.value;
}

// goNumericRefs rewrites each numeric character reference the way Go's
// html.UnescapeString reads it (unescapeEntity), as a canonical &#xN; the
// browser decodes the same way, or as &amp;… where Go leaves it literal. Go
// accumulates the value in an int32 that wraps (&#4294967305; is a tab),
// refuses a reference with fewer than 3 bytes after it starts (&#9 at the
// end), and needs a digit (&#x; still decodes, to U+FFFD). Named
// references are left to the browser, whose table is the same.
function goNumericRefs(text) {
  let out = '';
  let from = 0;
  for (let p = text.indexOf('&#'); p >= 0; p = text.indexOf('&#', from)) {
    out += text.slice(from, p);
    const rest = text.length - p;
    let i = 2;
    let x = 0;
    let ok = rest > 3;
    if (ok) {
      const hex = text[p + 2] === 'x' || text[p + 2] === 'X';
      if (hex) i++;
      while (p + i < text.length) {
        const c = text[p + i];
        i++;
        const d = hex ? parseInt(c, 16) : c >= '0' && c <= '9' ? c.charCodeAt(0) - 48 : NaN;
        if (!Number.isNaN(d) && (hex || c >= '0')) {
          x = ((hex ? x * 16 : x * 10) + d) | 0;
          continue;
        }
        if (c !== ';') i--;
        break;
      }
      ok = i > 3;
    }
    if (!ok) {
      out += '&amp;#';
      from = p + 2;
      continue;
    }
    if (!(x >= 0x80 && x <= 0x9f) && (x <= 0 || (x >= 0xd800 && x <= 0xdfff) || x > 0x10ffff)) x = 0xfffd;
    out += `&#x${x.toString(16)};`;
    from = p + i;
  }
  return out + text.slice(from);
}

// goTrimSpace trims what Go's strings.TrimSpace does: Unicode White_Space
// (unicode.IsSpace), which differs from String.prototype.trim (no U+FEFF).
// Index loops, not a /\s+$/ regex, which is quadratic on a long inner run.
function isGoSpace(c) {
  return (c >= 0x09 && c <= 0x0d) || c === 0x20 || c === 0x85 || c === 0xa0 || c === 0x1680 ||
    (c >= 0x2000 && c <= 0x200a) || c === 0x2028 || c === 0x2029 || c === 0x202f || c === 0x205f || c === 0x3000;
}
function goTrimSpace(text) {
  let start = 0;
  let end = text.length;
  while (start < end && isGoSpace(text.charCodeAt(start))) start++;
  while (end > start && isGoSpace(text.charCodeAt(end - 1))) end--;
  return text.slice(start, end);
}

// openerAttrs parses name="value", name='value' and unquoted name=value
// pairs from an opener (the text before its ]); a quoted value is consumed whole, so value= inside a
// query string is not an attribute. The last duplicate wins, as in the
// server's parser.
function openerAttrs(text) {
  // The server trims the raw opener (Go's strings.TrimSpace, Unicode
  // whitespace), then decodes entities (html.UnescapeString) before
  // splitting attributes: a raw trailing NBSP is gone, value=&quot;&quot; is
  // an empty value=, and value&equals;"count" is a value=.
  text = decodeEntities(goTrimSpace(text));
  // The server's grammar (shortcodes/parser.go attrPattern): a name starts
  // with an ASCII letter, and an unquoted value runs to ASCII whitespace
  // (RE2's \s), so an NBSP stays inside it. A failed match at a name's first
  // letter fails for the rest of that name too, so the scan skips it whole
  // and stays linear on a long word with no =.
  const attrs = {};
  const attr = /([a-zA-Z][a-zA-Z0-9_-]*)=(?:"([^"]*)"|'([^']*)'|([^\t\n\f\r ]+))/y;
  const nameRun = /[a-zA-Z0-9_-]+/y;
  let i = 0;
  while (i < text.length) {
    const c = text.charCodeAt(i);
    if ((c >= 65 && c <= 90) || (c >= 97 && c <= 122)) {
      attr.lastIndex = i;
      const m = attr.exec(text);
      if (m) {
        attrs[m[1]] = m[2] !== undefined ? m[2] : m[3] !== undefined ? m[3] : m[4];
        i = attr.lastIndex;
        continue;
      }
      nameRun.lastIndex = i;
      nameRun.exec(text);
      i = nameRun.lastIndex;
      continue;
    }
    i++;
  }
  return attrs;
}

// opener returns the whole opener's text; it is read only for an attribute
// whose choices depend on the rest of the opener (valueModeEnum).
function valueOptionsFor(doc, attrName, schemaProvider, opener = () => '') {
  const attr = (doc.attrs || []).find((a) => a.name === attrName);

  // [mrql value="…" format="…"] formats a single value, so format offers the
  // value formats there rather than the result layouts. The renderer's rule:
  // the last value= in the whole opener, non-empty.
  if (attr && Array.isArray(attr.valueModeEnum) && attr.valueModeEnum.length && (openerAttrs(opener()).value || '') !== '') {
    return attr.valueModeEnum;
  }

  // unit= is shared: a length for duration (ms, s, min, h, d), a timestamp
  // unit (s or ms) everywhere else (another format, or layout= alone), as the
  // renderer and lint read it.
  if (attrName === 'unit' && attr && Array.isArray(attr.enum)) {
    // Only [calc] and [stats] trim format= on the server; elsewhere " duration "
    // is an unknown format, so layout= reads unit as a timestamp unit.
    const rawFormat = openerAttrs(opener()).format || '';
    const format = (doc.name === 'calc' || doc.name === 'stats') ? goTrimSpace(rawFormat) : rawFormat;
    if (format !== 'duration') {
      return attr.enum.filter((u) => u === 's' || u === 'ms');
    }
  }

  // Closed enum from the registry (scope, format, boolean attrs, …).
  if (attr && Array.isArray(attr.enum) && attr.enum.length) {
    return attr.enum;
  }
  // Boolean fallback.
  if (attr && attr.type === 'boolean') {
    return ['true', 'false'];
  }
  // Meta-path completion for [meta]/[conditional]/[each]/[excerpt] path from the live schema.
  if (attrName === 'path' && ['meta', 'datetime', 'pills', 'conditional', 'each', 'excerpt'].includes(doc.name) && typeof schemaProvider === 'function') {
    return schemaPaths(schemaProvider());
  }
  return [];
}

// shortcodeAutoTrigger opens the completion popup while the caret sits inside an
// open shortcode bracket. A global languageData completion source does not
// auto-activate on typing the way a language-scoped one does, so we nudge it
// explicitly. Deferred to a microtask to avoid dispatching during an update.
export function shortcodeAutoTrigger() {
  return EditorView.updateListener.of((update) => {
    if (!update.docChanged || update.state.selection.ranges.length !== 1) return;
    if (!update.state.selection.main.empty) return;

    // Only react to inserts (typing/paste), not deletions.
    let inserted = false;
    update.changes.iterChanges((_fromA, _toA, fromB, toB) => {
      if (toB > fromB) inserted = true;
    });
    if (!inserted) return;

    const pos = update.state.selection.main.head;
    const before = update.state.sliceDoc(Math.max(0, pos - 300), pos);
    const lastOpen = before.lastIndexOf('[');
    const lastClose = before.lastIndexOf(']');
    if (lastOpen >= 0 && lastOpen > lastClose && !before.slice(lastOpen).startsWith('[/')) {
      const view = update.view;
      setTimeout(() => startCompletion(view), 0);
    }
  });
}

// shortcodeHoverTooltip returns a hover source showing a doc card over a
// shortcode name token.
export function shortcodeHoverTooltip() {
  return hoverTooltip(async (view, pos) => {
    const text = view.state.doc.toString();
    const re = /\[\/?([a-zA-Z][a-zA-Z0-9:_-]*)/g;
    let m;
    let hit = null;
    while ((m = re.exec(text)) !== null) {
      const nameStart = m.index + (m[0].startsWith('[/') ? 2 : 1);
      const nameEnd = nameStart + m[1].length;
      if (pos >= nameStart && pos <= nameEnd) {
        hit = { name: m[1], start: nameStart, end: nameEnd };
        break;
      }
    }
    if (!hit) return null;

    const docs = await loadDocs();
    const doc = findDoc(docs, hit.name);
    if (!doc) return null;

    return {
      pos: hit.start,
      end: hit.end,
      above: true,
      create() {
        return { dom: buildDocCard(doc) };
      },
    };
  });
}

function buildDocCard(doc) {
  const wrap = document.createElement('div');
  wrap.className = 'sc-hover-card';
  wrap.style.cssText = 'max-width:22rem;padding:8px 10px;font-size:12px;line-height:1.4;';

  const syntax = document.createElement('div');
  syntax.style.cssText = 'font-family:monospace;font-weight:600;margin-bottom:4px;';
  syntax.textContent = doc.syntax || `[${doc.name}]`;
  wrap.appendChild(syntax);

  if (doc.description) {
    const desc = document.createElement('div');
    desc.style.cssText = 'margin-bottom:4px;';
    desc.textContent = doc.description;
    wrap.appendChild(desc);
  }

  const attrs = (doc.attrs || []).filter((a) => !a.wildcard);
  if (attrs.length) {
    const ul = document.createElement('ul');
    ul.style.cssText = 'margin:0;padding-left:1rem;';
    attrs.forEach((a) => {
      const li = document.createElement('li');
      li.style.fontFamily = 'monospace';
      li.textContent = a.name + (a.required ? '*' : '');
      ul.appendChild(li);
    });
    wrap.appendChild(ul);
  }

  return wrap;
}
