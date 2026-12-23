import { linter, lintGutter, forEachDiagnostic } from '@codemirror/lint';

// byteOffsetMapper returns a function that converts a UTF-8 byte offset (as
// produced by the Go linter) into a UTF-16 character index (as used by
// CodeMirror). ASCII content — the common case for templates — takes an
// identity fast path.
export function byteOffsetMapper(doc) {
  let ascii = true;
  for (let i = 0; i < doc.length; i++) {
    if (doc.charCodeAt(i) > 127) {
      ascii = false;
      break;
    }
  }
  if (ascii) {
    return (byteOffset) => Math.min(byteOffset, doc.length);
  }

  const map = new Map([[0, 0]]);
  let bytePos = 0;
  for (let i = 0; i < doc.length; ) {
    const cp = doc.codePointAt(i);
    const charLen = cp > 0xffff ? 2 : 1;
    bytePos += cp < 0x80 ? 1 : cp < 0x800 ? 2 : cp < 0x10000 ? 3 : 4;
    i += charLen;
    map.set(bytePos, i);
  }
  return (byteOffset) => {
    if (map.has(byteOffset)) return map.get(byteOffset);
    return Math.min(byteOffset, doc.length);
  };
}

function toCmSeverity(severity) {
  if (severity === 'warning') return 'warning';
  if (severity === 'info') return 'info';
  return 'error';
}

// shortcodeLintExtensions returns CodeMirror extensions that lint shortcode
// markup against the server-side linter (/v1/shortcodes/lint). The linter is
// debounced by CodeMirror (delay) and fails open — a network or server error
// yields no diagnostics rather than blocking editing.
// mode is the editor's language for the slot being edited. A CustomCSS slot is
// a stylesheet with no <style> wrapper of its own, so nothing in its text tells
// the linter that an inline [meta] there lands in CSS — this does. slot is the
// form field's name: a list header or footer has no current entity. entityType
// is what the template renders for: group, resource or note.
export function shortcodeLintExtensions(mode = 'html', slot = '', entityType = '') {
  const source = async (view) => {
    const doc = view.state.doc.toString();
    if (!doc.trim()) return [];

    let issues = [];
    try {
      const resp = await fetch('/v1/shortcodes/lint', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ content: doc, mode, slot, entityType }),
      });
      if (!resp.ok) return [];
      const data = await resp.json();
      issues = data.issues || [];
    } catch (e) {
      return [];
    }

    const toChar = byteOffsetMapper(doc);
    const len = doc.length;
    return issues.map((iss) => {
      const from = Math.min(toChar(iss.start), len);
      const to = Math.min(Math.max(toChar(iss.end), from), len);
      return {
        from,
        to,
        severity: toCmSeverity(iss.severity),
        message: iss.message,
      };
    });
  };

  return [linter(source, { delay: 500 }), lintGutter()];
}

// installSubmitGuard registers view with its containing form and, once per form,
// installs a submit handler that soft-warns when any shortcode editor holds
// error-severity diagnostics. It never hard-blocks: the trust model allows
// arbitrary HTML, so false positives must not prevent saves.
export function installSubmitGuard(form, view) {
  if (!form) return;
  (form.__shortcodeViews || (form.__shortcodeViews = [])).push(view);
  if (form.__shortcodeLintGuard) return;
  form.__shortcodeLintGuard = true;

  form.addEventListener('submit', async (e) => {
    // The re-submit issued after the reader says "save anyway" passes straight
    // through, or the guard would ask again forever.
    if (form.__shortcodeLintConfirmed) {
      form.__shortcodeLintConfirmed = false;
      return;
    }

    let errors = 0;
    for (const v of form.__shortcodeViews) {
      try {
        forEachDiagnostic(v.state, (d) => {
          if (d.severity === 'error') errors++;
        });
      } catch (err) {
        /* view torn down — ignore */
      }
    }
    if (errors === 0) return;

    // Fails OPEN, unlike every other confirmation in the app. This is a soft warn
    // on a save, not a destructive action: the trust model allows arbitrary HTML,
    // so a false positive must never cost someone their work. If the dialog is
    // unreachable there is no question to ask, and the save proceeds.
    const store = globalThis.Alpine?.store('confirmDialog');
    if (!store) return;

    // Asking is asynchronous, so this submit has to stop before the answer exists.
    e.preventDefault();
    e.stopPropagation();

    const msg = `This template has ${errors} issue${errors === 1 ? '' : 's'} that may break rendering. Save anyway?`;
    if (!await store.ask(msg, { title: 'Save anyway?', confirmLabel: 'Save anyway' })) return;

    form.__shortcodeLintConfirmed = true;
    try {
      form.requestSubmit();
    } finally {
      form.__shortcodeLintConfirmed = false;
    }
  });
}
