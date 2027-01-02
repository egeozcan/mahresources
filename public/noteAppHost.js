/* Host bridge for note apps. Plain JS, not part of the Vite bundle: the share page
   loads it as a static file (with ?v= from assetVersion), and the owner's note page
   loads the same file, so the two hosts cannot drift.

   window.mahNoteAppHost.attach(iframe, callUrl, mode) -> detach()
     mode 'visitor': callUrl is /s/{token}/app/{blockId}/call on the share server.
     mode 'preview': callUrl is /v1/note/app/call on the main server; the request
                     also carries blockId and mode from the iframe's data attributes.

   The host decides nothing on the server. It relays a fixed set of keys from the
   frame to callUrl and the reply back, shows every refusal in a toast that lives in
   the page (the frame can be scrolled far out of view), and sends a small health
   report. A message counts only if event.source is this iframe's window.

   A frame that carries data-src and no src is started by attach, after its load
   listener is wired, so the host counts every document the frame ever loads and a
   frame cannot navigate itself away before the host is watching. detach() removes the
   listeners the host put on the page, for a section that is being unmounted. */
(function () {
  'use strict';
  if (window.mahNoteAppHost) { return; }

  var NS = 'mahNoteApp';
  var CALL_TIMEOUT_MS = 12000;
  var REPEAT_MS = 3000;
  var RATE_LIMIT_QUIET_MS = 30000;
  var MIN_HEIGHT = 120;
  var MAX_HEIGHT = 20000;

  var MESSAGES = {
    forbidden: "This app isn't accepting that right now.",
    not_found: "That entry doesn't exist or can't be changed from here.",
    invalid: 'Some fields need attention.',
    unavailable: 'This app is temporarily unavailable.',
    timeout: "The server didn't answer in time. Try again.",
    timeout_write: "We couldn't confirm this was saved. Check before trying again."
  };
  var CODES = ['not_found', 'forbidden', 'invalid', 'rate_limited', 'limit_reached', 'unavailable', 'too_large', 'timeout'];

  var host = {
    // The one clock. Tests replace it; page.clock also stubs Date.
    now: function () { return Date.now(); },
    attach: attach
  };
  window.mahNoteAppHost = host;

  function attach(iframe, callUrl, mode) {
    if (!iframe) { return function () {}; }
    var section = iframe.closest('[data-note-app]') || iframe.parentElement;
    var doc = iframe.ownerDocument;
    var state = section.getAttribute('data-app-state') || 'live';
    var statusEl = section.querySelector('[data-app-status]');
    var reloadBtn = section.querySelector('[data-app-reload]');
    var liveEl = section.querySelector('[data-app-live]');
    // Refusals are urgent and the visitor did not ask for them: an assertive alert
    // region of their own, so the polite status region only carries what the app announces.
    var alertEl = section.querySelector('[data-app-alert]') || liveEl;
    var toastEl = section.querySelector('[data-app-toast]');
    var toastText = section.querySelector('[data-app-toast-text]');
    var dismissBtn = section.querySelector('[data-app-toast-dismiss]');
    var visitor = mode !== 'preview';
    var healthUrl = visitor ? callUrl.replace(/\/call$/, '/health') : '';
    var idleText = state === 'paused' ? 'Paused: this app is not accepting data right now.' : '';
    var stoppedNotice = null;

    var loads = 0;
    var ready = false;
    // The shim's per-document id, taken from the first message. A message from any
    // other document means the frame navigated itself, even when its first load
    // happened before this script attached and so was never counted.
    var docId = null;
    var t10 = null, t30 = null;

    // ---- Loading status. An unpublished app serves a fixed page that runs no
    // script, so there is nothing to wait for.
    function setStatus(text) { if (statusEl) { statusEl.textContent = text; } }
    function clearTimers() { clearTimeout(t10); clearTimeout(t30); t10 = t30 = null; }
    function startTimers() {
      clearTimers();
      if (state === 'unpublished') { return; }
      setStatus('Loading app…');
      if (reloadBtn) { reloadBtn.hidden = true; }
      t10 = setTimeout(function () { if (!ready) { setStatus('Still loading…'); } }, 10000);
      t30 = setTimeout(function () {
        if (ready) { return; }
        setStatus("This app didn't start.");
        if (reloadBtn) { reloadBtn.hidden = false; }
      }, 30000);
    }
    function markReady() {
      if (ready) { return; }
      ready = true;
      clearTimers();
      // The status line holds the focus after Reload. Empty, it is hidden, and the
      // focus would be lost with it: it goes on to the app that was asked for.
      var hadFocus = !!statusEl && doc.activeElement === statusEl;
      if (state !== 'unpublished') { setStatus(idleText); }
      if (reloadBtn) { reloadBtn.hidden = true; }
      if (hadFocus && !statusEl.textContent) { iframe.focus(); }
    }

    // ---- Handshake: the frame posts ready on DOMContentLoaded and answers every
    // hello, so a frame that finished before this script ran is still counted.
    function hello() {
      var w = iframe.contentWindow;
      if (w) { try { w.postMessage(msg('hello'), '*'); } catch (e) { /* frame gone */ } }
    }
    function msg(kind, extra) {
      var m = { kind: kind };
      m[NS] = 1;
      if (extra) { for (var k in extra) { m[k] = extra[k]; } }
      return m;
    }

    function wireIframe() {
      iframe.addEventListener('load', function () {
        loads++;
        if (loads > 1) { stopped(); return; }
        hello();
      });
    }

    // A frame given data-src instead of src starts here, once something is
    // counting its loads. Returns true when it started the frame.
    function startFrame() {
      var deferred = iframe.getAttribute('data-src');
      if (!deferred || iframe.getAttribute('src')) { return false; }
      iframe.setAttribute('src', deferred);
      return true;
    }

    // A sandboxed frame can still navigate itself. After its first load, any other
    // load replaces it with a notice.
    function stopped() {
      clearTimers();
      var p = doc.createElement('p');
      p.className = 'note-app-stopped';
      p.setAttribute('role', 'alert');
      p.textContent = 'This app tried to open another page and was stopped. Reload to start it again.';
      stoppedNotice = p;
      iframe.replaceWith(p);
      setStatus('');
      if (reloadBtn) { reloadBtn.hidden = false; }
    }

    function rebuild() {
      // The button hides while the app restarts; focus on a hidden control is lost,
      // so it moves to the status line, which then announces "Loading app…".
      var hadFocus = !!reloadBtn && doc.activeElement === reloadBtn;
      var fresh = (stoppedNotice ? null : iframe.cloneNode(false));
      if (stoppedNotice) {
        fresh = iframeTemplate.cloneNode(false);
        stoppedNotice.replaceWith(fresh);
        stoppedNotice = null;
      } else {
        iframe.replaceWith(fresh);
      }
      iframe = fresh;
      loads = 0;
      ready = false;
      docId = null;
      wireIframe();
      startTimers();
      startFrame();
      if (hadFocus && statusEl) {
        statusEl.setAttribute('tabindex', '-1');
        statusEl.focus();
      }
    }
    var iframeTemplate = iframe.cloneNode(false);

    if (reloadBtn) { reloadBtn.addEventListener('click', rebuild); }

    // ---- Health (visitor mode only): fixed codes and counts, never text.
    // The frame's app code can send any text and as many messages as it likes, so what
    // is kept between reports is bounded: labels are cut, the list stops growing, and
    // a repeat is found by key rather than by scanning the list.
    var HEALTH_LABEL_MAX = 64;
    var HEALTH_ERRORS_MAX = 50;
    var health = { errors: [], seen: new Set(), a11y: [], refused: {}, timer: null, last: 0 };
    function healthDirty() {
      if (!visitor || health.timer) { return; }
      var wait = Math.max(2000, 10000 - (host.now() - health.last));
      health.timer = setTimeout(flushHealth, wait);
    }
    function flushHealth() {
      health.timer = null;
      var codes = Object.keys(health.refused);
      if (!health.errors.length && !health.a11y.length && !codes.length) { return; }
      var report = { scriptErrors: health.errors.slice(0, 10), a11y: health.a11y.slice(0, 10), refused: {} };
      codes.slice(0, 10).forEach(function (c) { report.refused[c] = health.refused[c]; });
      // Everything sent is cleared: a finding left in place would go out again with the
      // next report and inflate the owner's counter.
      health.errors = []; health.seen = new Set(); health.a11y = []; health.refused = {};
      health.last = host.now();
      try {
        window.fetch(healthUrl, {
          method: 'POST', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(report), keepalive: true
        }).catch(function () { /* a report that fails is not worth another */ });
      } catch (e) { /* no fetch */ }
    }
    function noteScriptError(d) {
      var line = d.line | 0, col = d.col | 0;
      var cls = typeof d.class === 'string' ? d.class.slice(0, HEALTH_LABEL_MAX) : 'other';
      var key = cls + '\u0000' + line + '\u0000' + col;
      if (health.seen.has(key) || health.errors.length >= HEALTH_ERRORS_MAX) { return; }
      health.seen.add(key);
      health.errors.push({ class: cls, line: line, col: col });
      healthDirty();
    }
    function noteA11y(d) {
      var out = [];
      if (Array.isArray(d.findings)) {
        d.findings.slice(0, 10).forEach(function (f) {
          if (f && typeof f.rule === 'string') { out.push({ rule: f.rule.slice(0, HEALTH_LABEL_MAX), count: Math.max(1, f.count | 0) }); }
        });
      }
      health.a11y = out;
      // The owner's note page listens for this on the section to record the draft's
      // accessibility check; a visitor page has no listener.
      try { section.dispatchEvent(new CustomEvent('noteapp:a11y', { detail: { findings: out } })); } catch (e) { /* no CustomEvent */ }
      if (out.length) { healthDirty(); }
    }

    // ---- The toast and its announcements.
    var toastOpen = false;
    var toastKey = '';
    var toastShownAt = 0;
    var lastRateLimitAt = -Infinity;
    function announceInto(el, text) {
      if (!el) { return; }
      el.textContent = '';
      setTimeout(function () { el.textContent = text; }, 50);
    }
    function announceText(text) { announceInto(liveEl, text); }
    function alertText(text) { announceInto(alertEl, text); }
    function padScroll() {
      doc.documentElement.style.scrollPaddingBottom = toastOpen && toastEl ? toastEl.offsetHeight + 'px' : '';
    }
    function showToast(text) {
      if (!toastEl) { return; }
      toastText.textContent = text;
      toastEl.hidden = false;
      toastOpen = true;
      padScroll();
    }
    function dismissToast() {
      if (!toastOpen) { return; }
      var hadFocus = toastEl.contains(doc.activeElement);
      toastEl.hidden = true;
      toastOpen = false;
      toastKey = '';
      padScroll();
      if (hadFocus && iframe.isConnected) { iframe.focus(); }
    }
    if (dismissBtn) { dismissBtn.addEventListener('click', dismissToast); }

    function refusal(code, text) {
      var now = host.now();
      if (code === 'rate_limited' && toastOpen && toastKey.indexOf('rate_limited') === 0) {
        // A polling app keeps hitting the limit: update the open toast in place and
        // announce again only after a quiet spell.
        toastText.textContent = text;
        var quiet = now - lastRateLimitAt > RATE_LIMIT_QUIET_MS;
        lastRateLimitAt = now;
        if (quiet) { alertText(text); }
        return;
      }
      if (code === 'rate_limited') { lastRateLimitAt = now; }
      var key = code + '|' + text;
      if (toastOpen && key === toastKey && now - toastShownAt < REPEAT_MS) {
        // The same refusal again: no second toast, but it is announced again.
        alertText(text);
        return;
      }
      toastKey = key;
      toastShownAt = now;
      showToast(text);
      alertText(text);
    }

    // Escape dismisses the toast. A lightbox, or an app's own dialog, that handled
    // the key called preventDefault; the flag is read in a later task, after every
    // listener has run, so the order listeners were added in does not matter.
    function onKeydown(e) {
      if (e.key !== 'Escape' || !toastOpen) { return; }
      setTimeout(function () { if (!e.defaultPrevented) { dismissToast(); } }, 0);
    }
    doc.addEventListener('keydown', onKeydown);

    // ---- Calls.
    function reply(source, id, ok, payload) {
      var m = msg('reply', { id: id, ok: ok });
      if (ok) { m.result = payload; } else { m.error = payload; }
      try { source.postMessage(m, '*'); } catch (e) { /* frame gone */ }
    }
    function failure(code, message, fieldErrors, retryAfter) {
      var e = { code: code, message: message };
      if (fieldErrors) { e.fieldErrors = fieldErrors; }
      if (retryAfter) { e.retryAfter = retryAfter; }
      return e;
    }

    function handleCall(source, d) {
      var id = d.id;
      // The request is rebuilt from a fixed key set, so nothing else the frame
      // sent (a __proto__ key, a stray field) travels to the server.
      if (typeof d.grant !== 'string' || typeof d.op !== 'string') {
        reply(source, id, false, failure('invalid', MESSAGES.invalid));
        return;
      }
      var body = { grant: d.grant, op: d.op, args: d.args === undefined ? {} : d.args };
      if (!visitor) {
        body.blockId = Number(iframe.getAttribute('data-block-id'));
        body.mode = iframe.getAttribute('data-preview-mode') || 'published';
      }
      // Arguments the frame could post but JSON cannot carry (a BigInt, say) are
      // refused here: letting the exception out would leave the call unanswered.
      var payload;
      try {
        payload = JSON.stringify(body);
      } catch (e) {
        reply(source, id, false, failure('invalid', MESSAGES.invalid));
        return;
      }
      var quiet = d.quiet === true;
      var isWrite = d.op === 'create' || d.op === 'update' || d.op === 'delete';
      var ctl = typeof AbortController === 'function' ? new AbortController() : null;
      var timer = setTimeout(function () { if (ctl) { ctl.abort(); } }, CALL_TIMEOUT_MS);
      var done = false;
      function fail(err) {
        if (done) { return; }
        done = true;
        clearTimeout(timer);
        if (visitor) {
          var k = CODES.indexOf(err.code) >= 0 ? err.code : 'other';
          health.refused[k] = (health.refused[k] || 0) + 1;
          healthDirty();
        }
        reply(source, id, false, err);
        if (!quiet) { refusal(err.code, err.message); }
      }
      window.fetch(callUrl, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: payload,
        credentials: 'same-origin',
        signal: ctl ? ctl.signal : undefined
      }).then(function (res) {
        return res.text().then(function (text) {
          var json = null;
          try { json = JSON.parse(text); } catch (e) { json = null; }
          if (res.ok && json && typeof json === 'object') {
            if (done) { return; }
            done = true;
            clearTimeout(timer);
            reply(source, id, true, json);
            return;
          }
          var er = json && json.error;
          if (er && typeof er.code === 'string' && CODES.indexOf(er.code) >= 0) {
            fail(failure(er.code, typeof er.message === 'string' ? er.message : MESSAGES[er.code] || MESSAGES.unavailable, er.fieldErrors, er.retryAfter));
          } else {
            fail(failure('unavailable', MESSAGES.unavailable));
          }
        });
      }).catch(function (err) {
        if (err && err.name === 'AbortError') {
          fail(failure('timeout', isWrite ? MESSAGES.timeout_write : MESSAGES.timeout));
        } else {
          fail(failure('unavailable', MESSAGES.unavailable));
        }
      });
    }

    function setHeight(h) {
      var n = Math.round(Number(h));
      if (!isFinite(n)) { return; }
      n = Math.min(MAX_HEIGHT, Math.max(MIN_HEIGHT, n));
      iframe.style.height = n + 'px';
      iframe.setAttribute('height', String(n));
    }

    function onMessage(event) {
      if (!iframe.contentWindow || event.source !== iframe.contentWindow) { return; }
      var d = event.data;
      if (!d || typeof d !== 'object' || d[NS] !== 1) { return; }
      if (typeof d.doc !== 'string') { return; }
      if (docId === null) { docId = d.doc; }
      else if (d.doc !== docId) { stopped(); return; }
      switch (d.kind) {
        case 'ready': markReady(); break;
        case 'call': handleCall(event.source, d); break;
        case 'resize': setHeight(d.height); break;
        case 'announce': if (typeof d.text === 'string') { announceText(d.text.slice(0, 500)); } break;
        case 'escape': dismissToast(); break;
        case 'scriptError': noteScriptError(d); break;
        case 'a11y': noteA11y(d); break;
      }
    }
    window.addEventListener('message', onMessage);

    // The section is being unmounted (or mounted again): take the page-level
    // listeners and the padding the open toast added off the page.
    function detach() {
      doc.removeEventListener('keydown', onKeydown);
      window.removeEventListener('message', onMessage);
      clearTimers();
      clearTimeout(health.timer);
      if (toastOpen) { toastOpen = false; padScroll(); }
    }

    wireIframe();
    startTimers();
    if (!startFrame()) { hello(); }
    return detach;
  }
})();
