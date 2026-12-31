// /admin/settings: settingsPage() runs search, the "Only changed" filter and
// the section nav; settingRow() edits one runtime setting. The AI section keeps
// its own component (aiSettings.js) and reports readiness with
// `settings:ai-ready`.
import { restoreFocus } from '../utils/focus.js';
import {
  describeBounds, displayValue, formatBytesHuman, formatBytesInput, formatDurationInput, formatRelativeTime,
  humanizeDuration, normalizeBytesInput, normalizeDurationInput, parseBytesForEcho, parseDurationForEcho,
} from './settingValues.js';
import { matches, needsDetails, resultMessage, tokenize } from './settingsSearch.js';

const SETTLE_MS = 150;
const SIZE_HELP = 'Not a size we recognise. Try 512MB or 2GB.';
const DURATION_HELP = 'Not a duration we recognise. Try 30s, 5m, 2h or 7d.';

function kindOf(row) {
  if (row.format === 'bytes' || row.format === 'flag') return row.format;
  if (row.type === 'duration') return 'duration';
  if (row.type === 'string') return 'string';
  return 'count';
}

function timeNow() {
  return new Date().toLocaleTimeString();
}

export function settingRow(initial) {
  const kind = kindOf(initial);
  const formatInput = (value) => {
    if (value == null) return '';
    if (kind === 'bytes') return formatBytesInput(value);
    if (kind === 'duration') return formatDurationInput(Number(value));
    if (kind === 'flag') return Number(value) ? '1' : '0';
    return String(value);
  };
  const normalize = (text) => {
    if (kind === 'bytes') return normalizeBytesInput(text).trim();
    if (kind === 'duration') return normalizeDurationInput(text).trim();
    if (kind === 'count') return String(text ?? '').trim();
    return String(text ?? '');
  };

  return {
    key: initial.key,
    label: initial.label,
    type: initial.type,
    kind,
    row: initial,
    value: '',
    checked: false,
    // The server's current value in the form this row sends; never what was
    // typed, so a save that changes nothing leaves the row clean.
    saved: '',
    current: null,
    bootDefault: initial.bootDefault,
    overridden: false,
    updatedAt: null,
    lastReason: '',
    reason: '',
    flash: '',
    error: '',
    busy: false,
    now: Date.now(),

    init() {
      this.adopt(initial);
    },

    adopt(view) {
      this.current = view.current;
      this.bootDefault = view.bootDefault;
      this.overridden = !!view.overridden;
      this.updatedAt = view.updatedAt || null;
      this.lastReason = view.reason || '';
      this.value = formatInput(view.current);
      this.checked = kind === 'flag' && Number(view.current) === 1;
      this.saved = kind === 'flag' ? this.value : normalize(this.value);
      this.now = Date.now();
    },

    // A duration is typed as "30s"/"5m" and a size as "2 GB", so only plain
    // counts become spinbuttons; everything else stays a text box.
    get inputType() {
      return kind === 'count' ? 'number' : 'text';
    },
    get inputMin() {
      if (this.inputType !== 'number') return null;
      if (initial.minNumeric != null) return String(initial.minNumeric);
      return this.type === 'uint64' ? '0' : null;
    },
    get inputMax() {
      if (this.inputType !== 'number' || initial.maxNumeric == null) return null;
      return String(initial.maxNumeric);
    },

    get sendText() {
      return kind === 'flag' ? (this.checked ? '1' : '0') : normalize(this.value);
    },
    get dirty() {
      return this.sendText !== this.saved;
    },
    get showReason() {
      return this.dirty || this.overridden;
    },

    get currentText() {
      return displayValue(initial, this.current);
    },
    get defaultText() {
      return displayValue(initial, this.bootDefault);
    },
    get changedAgo() {
      return this.updatedAt ? formatRelativeTime(new Date(this.updatedAt), new Date(this.now)) : '';
    },
    get boundsText() {
      return describeBounds(initial);
    },

    // What the typed text means, shown while the row is edited.
    get echo() {
      if (!this.dirty || kind === 'flag' || kind === 'string' || kind === 'count') return '';
      const text = String(this.value ?? '').trim();
      if (text === '') return '';
      if (kind === 'bytes') {
        const bytes = parseBytesForEcho(text);
        if (bytes === null) return SIZE_HELP;
        if (bytes === 0n && initial.zeroMeans) return `= ${initial.zeroMeans}`;
        const human = formatBytesHuman(Number(bytes));
        let out = bytes > -1024n && bytes < 1024n ? `= ${human}` : `= ${human} (${bytes.toLocaleString('en-US')} bytes)`;
        if (initial.maxNumeric != null && bytes > BigInt(initial.maxNumeric)) {
          out += ` (above the maximum of ${formatBytesHuman(initial.maxNumeric)})`;
        }
        return out;
      }
      const ns = parseDurationForEcho(text);
      if (ns === null) return DURATION_HELP;
      return `= ${humanizeDuration(ns)}`;
    },

    describeError(message) {
      const text = String(message || '');
      if (/out of bounds/i.test(text)) {
        const bounds = describeBounds(initial);
        return bounds ? `Out of bounds: allowed ${bounds}.` : text;
      }
      if (kind === 'bytes' && /too large/i.test(text)) {
        const bounds = describeBounds(initial);
        return bounds ? `Too large: allowed ${bounds}.` : text;
      }
      if (kind === 'bytes' && /strconv\.ParseInt|invalid syntax/i.test(text)) return SIZE_HELP;
      if (kind === 'duration' && /invalid duration|unknown unit|missing unit/i.test(text)) return DURATION_HELP;
      return text;
    },

    async _send(method, body) {
      this.error = '';
      this.flash = '';
      this.busy = true;
      try {
        let res;
        try {
          res = await fetch('/v1/admin/settings/' + encodeURIComponent(this.key), {
            method,
            headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
            body: JSON.stringify(body),
          });
        } catch (e) {
          this.error = 'Network error: ' + e.message;
          return null;
        }
        let data = null;
        try { data = await res.json(); } catch { data = { error: 'HTTP ' + res.status }; }
        if (!res.ok) {
          this.error = this.describeError((data && (data.error || data.message)) || 'HTTP ' + res.status);
          return null;
        }
        return data;
      } finally {
        this.busy = false;
      }
    },

    async save() {
      if (this.busy) return;
      const data = await this._send('PUT', { value: this.sendText, reason: this.reason });
      if (!data) return;
      this.adopt(data);
      this.flash = `Saved at ${timeNow()}. ${initial.takesEffect || ''}`.trim();
    },

    async reset() {
      if (this.busy) return;
      const data = await this._send('DELETE', { reason: this.reason });
      if (!data) return;
      this.adopt(data);
      this.flash = `Reset to the startup default at ${timeNow()}.`;
      // Reset (which had focus) disappears with the override; put focus back on
      // the value control once Alpine has re-rendered.
      if (!globalThis.document) return;
      const control = document.getElementById('setting-' + this.key);
      this.$nextTick?.(() => restoreFocus(control));
    },
  };
}

// AI wrappers count only once the AI section has loaded (it is x-show'n).
function isAIItem(el) {
  return el.hasAttribute('data-ai-item');
}

export function settingsPage() {
  return {
    query: '',
    onlyChanged: false,
    navOpen: false,
    message: '',
    aiReady: false,
    aiFailed: false,
    filtering: false,
    hasResult: false,
    counts: {},
    _timer: null,
    _userMoved: false,
    _rescrolled: false,

    init() {
      const moved = () => { this._userMoved = true; };
      for (const type of ['wheel', 'pointerdown', 'keydown', 'touchstart']) {
        window.addEventListener(type, moved, { once: true, passive: true });
      }
      this.apply();
    },

    destroy() {
      clearTimeout(this._timer);
    },

    // One settled step per input burst.
    schedule() {
      clearTimeout(this._timer);
      this._timer = setTimeout(() => this.apply(), SETTLE_MS);
    },

    // Run any pending step now, so a fast typist never acts on stale results.
    flush() {
      if (this._timer !== null) {
        clearTimeout(this._timer);
        this._timer = null;
        this.apply();
      }
    },

    items() {
      return Array.from(this.$root.querySelectorAll('[data-settings-item]'));
    },

    apply() {
      this._timer = null;
      const tokens = tokenize(this.query);
      const active = tokens.length > 0 || this.onlyChanged;
      this.filtering = active;
      const counts = {};
      let count = 0;
      let opened = 0;
      for (const item of this.items()) {
        const section = item.closest('[data-settings-section]')?.dataset.settingsSection;
        let show = true;
        if (active) {
          show = (!isAIItem(item) || this.aiReady)
            && matches(tokens, item.dataset.searchText)
            && (!this.onlyChanged || item.dataset.changed === 'true');
        }
        item.toggleAttribute('data-filtered-out', !show);
        if (isAIItem(item)) counts[item.id] = show && this.aiReady ? 1 : 0;
        if (show && (!isAIItem(item) || this.aiReady)) {
          counts[section] = (counts[section] || 0) + 1;
          if (active) count++;
        }
        opened += this._applyDetails(item, show && tokens.length > 0 ? tokens : []);
      }
      for (const section of this.$root.querySelectorAll('[data-settings-section]')) {
        const id = section.dataset.settingsSection;
        section.toggleAttribute('data-filtered-out', active && !counts[id]);
      }
      this.counts = counts;
      this.hasResult = !active || count > 0;
      this.say(resultMessage({ query: this.query, onlyChanged: this.onlyChanged, count, opened }));
    },

    // Opens an item's More detail when the match is only in there, and closes
    // what an earlier step opened. Returns 1 when it opened something.
    _applyDetails(item, tokens) {
      let opened = 0;
      const wantMore = tokens.length > 0 && needsDetails(tokens, item.dataset.searchVisible, item.dataset.searchMore);
      const wantAdvanced = tokens.length > 0 && item.dataset.searchDetails
        && tokens.some(token => item.dataset.searchDetails.includes(token));
      for (const details of item.querySelectorAll('details[data-more-detail], details[data-advanced]')) {
        const want = details.hasAttribute('data-advanced') ? wantAdvanced : wantMore;
        if (want) {
          if (!details.open) {
            details.open = true;
            details.setAttribute('data-search-opened', '');
          }
          if (details.hasAttribute('data-search-opened')) opened = 1;
        } else if (details.hasAttribute('data-search-opened')) {
          details.open = false;
          details.removeAttribute('data-search-opened');
        }
      }
      return opened;
    },

    // A click on a summary hands the disclosure back to the reader.
    releaseDetails(event) {
      event.target.closest('details')?.removeAttribute('data-search-opened');
    },

    // Writes the live region; an identical message is cleared and set again so
    // it is announced again.
    say(text) {
      if (text && text === this.message) {
        this.message = '';
        requestAnimationFrame(() => { this.message = text; });
        return;
      }
      this.message = text;
    },

    onSearchInput() {
      this.schedule();
    },

    clearSearch(focusSearch = true) {
      this.query = '';
      clearTimeout(this._timer);
      this.apply();
      if (focusSearch) document.getElementById('settings-search')?.focus();
    },

    onEscape() {
      if (this.query === '') return;
      this.query = '';
      clearTimeout(this._timer);
      this.apply();
      if (!this.onlyChanged) this.say('Showing all settings');
    },

    showAll() {
      this.onlyChanged = false;
      this.apply();
      document.getElementById('settings-search')?.focus();
    },

    toggleChanged() {
      clearTimeout(this._timer);
      this.apply();
    },

    firstResult() {
      return this.items().find(item => !item.hasAttribute('data-filtered-out')
        && (!isAIItem(item) || this.aiReady) && item.offsetParent !== null) || null;
    },

    // Enter in the search field and "Jump to first result".
    focusFirstResult() {
      this.flush();
      if (!this.filtering) return;
      const item = this.firstResult();
      if (!item) return;
      const control = item.querySelector('input:not([type=hidden]):not([disabled]), select:not([disabled]), textarea:not([disabled])');
      (control || item).focus();
    },

    // Section nav: jump, then focus the section's heading (or the AI card).
    jump(event, targetId) {
      const target = document.getElementById(targetId);
      if (!target) return;
      event.preventDefault();
      history.replaceState(null, '', '#' + targetId);
      const labelId = target.getAttribute('aria-labelledby');
      const focusTarget = (labelId && document.getElementById(labelId)) || target;
      focusTarget.focus();
      if (document.activeElement !== focusTarget) target.scrollIntoView();
    },

    backToSections() {
      this.navOpen = true;
      this.$nextTick(() => {
        document.querySelector('#settings-nav-list a')?.focus();
      });
    },

    onAIReady(event) {
      this.aiReady = !!event.detail?.loaded;
      this.aiFailed = !this.aiReady;
      if (this.filtering) this.apply();
      else this.counts = { ...this.counts, ...this._aiCounts() };
      this._rescroll();
    },

    _aiCounts() {
      if (!this.aiReady) return {};
      const items = Array.from(this.$root.querySelectorAll('[data-ai-item]'));
      return { ai: items.length, ...Object.fromEntries(items.map(item => [item.id, 1])) };
    },

    // A fragment at or below the async AI section is laid out before it grows;
    // take the reader there once more, unless they have already moved.
    _rescroll() {
      if (this._rescrolled || this._userMoved || !location.hash) return;
      this._rescrolled = true;
      let id;
      try {
        id = decodeURIComponent(location.hash.slice(1));
      } catch {
        return;
      }
      // Some of its fields are drawn only once their values are there.
      this.$nextTick(() => requestAnimationFrame(() => {
        let target = document.getElementById(id);
        const ai = document.getElementById('section-ai');
        if (!target || !ai) return;
        const atOrAfterAI = target === ai || ai.contains(target)
          || (ai.compareDocumentPosition(target) & Node.DOCUMENT_POSITION_FOLLOWING);
        if (!atOrAfterAI) return;
        if (this.aiFailed && ai.contains(target)) target = ai;
        const labelId = target.getAttribute('aria-labelledby');
        const focusTarget = (labelId && document.getElementById(labelId)) || target;
        if (focusTarget.matches('[tabindex], a, input, select, textarea, button')) focusTarget.focus();
        if (document.activeElement !== focusTarget) target.scrollIntoView();
      }));
    },

    navCount(id, total) {
      if (this.filtering) {
        const n = this.counts[id] || 0;
        return `${n} result${n === 1 ? '' : 's'}`;
      }
      return total ? `${total} setting${total === 1 ? '' : 's'}` : '';
    },

    navVisible(id) {
      return !this.filtering || (this.counts[id] || 0) > 0;
    },
  };
}
