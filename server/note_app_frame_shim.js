/* Note app shim: runs first in every app frame. It is the only code in the frame
   that talks to the host page, and the host is the only thing that talks to the
   server. The frame has an opaque origin and connect-src 'none'. */
(function () {
  'use strict';
  var NS = 'mahNoteApp';
  var parentWin = window.parent;
  var standalone = parentWin === window;
  var pending = Object.create(null);
  var nextId = 1;
  var hostSeen = false;
  var readyWaiters = [];
  var override = null;

  var CODES = ['not_found', 'forbidden', 'invalid', 'rate_limited', 'limit_reached', 'unavailable', 'too_large', 'timeout'];

  // One id per document. The host keeps the first it hears and stops the frame when
  // a message carries another one: the app navigated itself to a fresh document.
  var DOC = String(Math.random()).slice(2) + String(Date.now());

  // post reports why a message could not be sent, or null when it was: most
  // messages do not care (the host is gone), but a call must not wait for a reply
  // to a message that never left.
  function post(msg) {
    msg[NS] = 1;
    msg.doc = DOC;
    try { parentWin.postMessage(msg, '*'); } catch (e) { return e || new Error('postMessage failed'); }
    return null;
  }

  function MahError(code, message, fieldErrors, retryAfter) {
    var e = new Error(message);
    Object.setPrototypeOf(e, MahError.prototype);
    e.name = 'MahError';
    e.code = CODES.indexOf(code) >= 0 ? code : 'unavailable';
    e.fieldErrors = fieldErrors || {};
    if (retryAfter) { e.retryAfter = retryAfter; }
    return e;
  }
  MahError.prototype = Object.create(Error.prototype, { constructor: { value: MahError } });

  function unavailable() {
    return MahError('unavailable', 'This app is temporarily unavailable.');
  }

  function call(op, grant, args, quiet) {
    if (standalone) { return Promise.reject(unavailable()); }
    // A call made before the host has attached (the frame can load first) waits for
    // the host's hello instead of being posted into nothing.
    return api.ready().then(function () {
      return new Promise(function (resolve, reject) {
        var id = nextId++;
        pending[id] = { resolve: resolve, reject: reject };
        var failed = post({ kind: 'call', id: id, grant: grant == null ? '' : String(grant), op: op, args: args || {}, quiet: !!quiet });
        if (failed) {
          delete pending[id];
          // A value that cannot be cloned (a function, a DOM node) is the app's mistake.
          reject(failed.name === 'DataCloneError'
            ? MahError('invalid', 'Some fields need attention.')
            : unavailable());
        }
      });
    });
  }

  function opts(o) { return o && typeof o === 'object' ? o : {}; }

  var api = {
    ready: function () {
      if (standalone) { return Promise.reject(unavailable()); }
      if (hostSeen) { return Promise.resolve(); }
      return new Promise(function (resolve) {
        readyWaiters.push(resolve);
        post({ kind: 'ready' });
      });
    },
    info: function () { return call('info', '', {}, true); },
    list: function (grant, o) {
      o = opts(o);
      var args = {};
      if (o.page !== undefined) { args.page = o.page; }
      if (o.where !== undefined) { args.where = o.where; }
      return call('list', grant, args, o.quiet);
    },
    create: function (grant, data, o) { return call('create', grant, { fields: data }, opts(o).quiet); },
    update: function (grant, id, data, o) { return call('update', grant, { id: id, fields: data }, opts(o).quiet); },
    remove: function (grant, id, o) { return call('delete', grant, { id: id }, opts(o).quiet); },
    query: function (grant, params, o) {
      o = opts(o);
      var args = {};
      if (params !== undefined) { args.params = params; }
      if (o.page !== undefined) { args.page = o.page; }
      return call('query', grant, args, o.quiet);
    },
    resize: function (px) {
      var n = Math.round(Number(px));
      if (!isFinite(n)) { return; }
      override = Math.min(20000, Math.max(120, n));
      post({ kind: 'resize', height: override });
    },
    announce: function (text) { post({ kind: 'announce', text: String(text) }); }
  };
  try {
    Object.defineProperty(window, 'MahError', { value: MahError });
    Object.defineProperty(window, 'mah', { value: Object.freeze(api) });
  } catch (e) { window.mah = api; window.MahError = MahError; }

  // ---- Messages from the host: only the parent window is believed.
  window.addEventListener('message', function (event) {
    if (event.source !== parentWin) { return; }
    var d = event.data;
    if (!d || typeof d !== 'object' || d[NS] !== 1) { return; }
    if (d.kind === 'hello') {
      hostSeen = true;
      post({ kind: 'ready' });
      var waiters = readyWaiters; readyWaiters = [];
      for (var i = 0; i < waiters.length; i++) { waiters[i](); }
    } else if (d.kind === 'reply') {
      var p = pending[d.id];
      if (!p) { return; }
      delete pending[d.id];
      if (d.ok) { p.resolve(d.result); }
      else {
        var er = d.error || {};
        p.reject(MahError(er.code, typeof er.message === 'string' ? er.message : '', er.fieldErrors, er.retryAfter));
      }
    }
  });

  // ---- ready on load, whatever the host's state.
  function sayReady() { post({ kind: 'ready' }); }
  if (document.readyState === 'loading') { document.addEventListener('DOMContentLoaded', sayReady); } else { sayReady(); }

  // ---- A native submit never navigates. The app's own handlers still run.
  document.addEventListener('submit', function (e) { e.preventDefault(); }, true);

  // ---- Escape: forwarded only when nothing in the app handled it. The flag is read
  // in a later task, after every listener on any target has run.
  window.addEventListener('keydown', function (e) {
    if (e.key !== 'Escape') { return; }
    setTimeout(function () { if (!e.defaultPrevented) { post({ kind: 'escape' }); } }, 0);
  });

  // ---- Height.
  var frameQueued = false;
  function postHeight() {
    frameQueued = false;
    if (override !== null) { return; }
    var h = Math.ceil(document.documentElement.getBoundingClientRect().height);
    post({ kind: 'resize', height: h });
  }
  function queueHeight() {
    if (frameQueued) { return; }
    frameQueued = true;
    requestAnimationFrame(postHeight);
  }
  if (typeof ResizeObserver === 'function') {
    new ResizeObserver(queueHeight).observe(document.documentElement);
  }
  window.addEventListener('load', queueHeight);

  // ---- Script errors, as a class from a fixed list plus a position.
  var CLASSES = ['SyntaxError', 'TypeError', 'ReferenceError', 'RangeError', 'Error'];
  function classOf(err) {
    var n = err && err.name;
    return CLASSES.indexOf(n) >= 0 ? n : 'other';
  }
  window.addEventListener('error', function (e) {
    if (e && e.target && e.target !== window) { return; }
    post({ kind: 'scriptError', class: classOf(e && e.error), line: (e && e.lineno) | 0, col: (e && e.colno) | 0 });
  });
  window.addEventListener('unhandledrejection', function (e) {
    var r = e && e.reason;
    if (r && r.name === 'MahError') { return; }
    post({ kind: 'scriptError', class: classOf(r), line: 0, col: 0 });
  });

  // ---- Runtime accessibility check: the blocking lint rules against the live DOM,
  // plus a contrast heuristic. Findings are rule ids and counts only.
  function textOf(el) { return (el.textContent || '').replace(/\s+/g, ' ').trim(); }
  function hasName(el) {
    if ((el.getAttribute('aria-label') || '').trim()) { return true; }
    var by = el.getAttribute('aria-labelledby');
    if (by) {
      var ids = by.split(/\s+/);
      for (var i = 0; i < ids.length; i++) {
        var t = document.getElementById(ids[i]);
        if (t && textOf(t)) { return true; }
      }
    }
    if ((el.getAttribute('title') || '').trim()) { return true; }
    return false;
  }
  function controlHasName(el) {
    if (hasName(el)) { return true; }
    if (el.id) {
      var labels = document.querySelectorAll('label[for]');
      for (var i = 0; i < labels.length; i++) {
        if (labels[i].getAttribute('for') === el.id && textOf(labels[i])) { return true; }
      }
    }
    var wrap = el.closest('label');
    return !!(wrap && textOf(wrap));
  }
  function parseColor(s) {
    var m = /rgba?\(([^)]+)\)/.exec(s || '');
    if (!m) { return null; }
    var p = m[1].split(/[ ,\/]+/).filter(Boolean).map(Number);
    return { r: p[0], g: p[1], b: p[2], a: p.length > 3 ? p[3] : 1 };
  }
  function lum(c) {
    function f(v) { v /= 255; return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }
    return 0.2126 * f(c.r) + 0.7152 * f(c.g) + 0.0722 * f(c.b);
  }
  function backgroundOf(el) {
    for (var n = el; n && n.nodeType === 1; n = n.parentElement) {
      var cs = getComputedStyle(n);
      if (cs.backgroundImage && cs.backgroundImage !== 'none') { return null; }
      var c = parseColor(cs.backgroundColor);
      if (c && c.a >= 1) { return c; }
      if (c && c.a > 0) { return null; }
    }
    return { r: 255, g: 255, b: 255, a: 1 };
  }
  function lowContrast(el) {
    var direct = false;
    for (var i = 0; i < el.childNodes.length; i++) {
      var n = el.childNodes[i];
      if (n.nodeType === 3 && n.nodeValue.trim()) { direct = true; break; }
    }
    if (!direct) { return false; }
    var cs = getComputedStyle(el);
    if (cs.visibility === 'hidden' || cs.display === 'none') { return false; }
    var fg = parseColor(cs.color), bg = backgroundOf(el);
    if (!fg || !bg || fg.a < 1) { return false; }
    var l1 = lum(fg), l2 = lum(bg);
    var ratio = (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
    var size = parseFloat(cs.fontSize), bold = parseInt(cs.fontWeight, 10) >= 700;
    var large = size >= 24 || (size >= 18.66 && bold);
    return ratio < (large ? 3 : 4.5);
  }
  var lastA11y = '';
  function checkA11y() {
    var counts = { 'label': 0, 'image-alt': 0, 'button-name': 0, 'color-contrast': 0 };
    var controls = document.querySelectorAll('input, select, textarea');
    for (var i = 0; i < controls.length; i++) {
      var c = controls[i];
      var type = (c.getAttribute('type') || '').toLowerCase();
      if (c.tagName === 'INPUT' && ['hidden', 'submit', 'button', 'reset', 'image'].indexOf(type) >= 0) { continue; }
      if (!controlHasName(c)) { counts['label']++; }
    }
    var imgs = document.querySelectorAll('img');
    for (var j = 0; j < imgs.length; j++) { if (!imgs[j].hasAttribute('alt') && imgs[j].getAttribute('role') !== 'presentation') { counts['image-alt']++; } }
    var buttons = document.querySelectorAll('button, [role=button]');
    for (var k = 0; k < buttons.length; k++) { if (!textOf(buttons[k]) && !hasName(buttons[k])) { counts['button-name']++; } }
    var all = document.querySelectorAll('#app *');
    for (var m = 0; m < all.length && m < 500; m++) { if (lowContrast(all[m])) { counts['color-contrast']++; } }
    var findings = [];
    for (var rule in counts) { if (counts[rule] > 0) { findings.push({ rule: rule, count: counts[rule] }); } }
    var key = JSON.stringify(findings);
    if (key !== lastA11y) { lastA11y = key; post({ kind: 'a11y', findings: findings }); }
  }
  var a11yTimer = null;
  function scheduleA11y() {
    if (a11yTimer) { clearTimeout(a11yTimer); }
    a11yTimer = setTimeout(function () { a11yTimer = null; try { checkA11y(); } catch (e) { /* a heuristic must never break the app */ } }, 400);
  }
  window.addEventListener('load', scheduleA11y);
  if (typeof MutationObserver === 'function') {
    var started = false;
    document.addEventListener('DOMContentLoaded', function () {
      if (started) { return; }
      started = true;
      new MutationObserver(scheduleA11y).observe(document.body, { childList: true, subtree: true, attributes: true, characterData: true });
    });
  }
})();
