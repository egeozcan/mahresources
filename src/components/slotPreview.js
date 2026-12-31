// slotPreview renders one Custom* template slot, the one its cluster edits,
// against the entity the shared "Preview against" picker chose
// (templatePreview.js), into a sandboxed iframe at the end of that cluster.
//
// It renders lazily: the first time it comes into view, and after an edit to
// its own slot or to any CSS field while it is in view. An edit or an entity
// change while it is off screen only marks it stale, and it renders when it is
// next seen. Every invalidation bumps a generation and aborts the request in
// flight, so only the newest render may touch the preview.

import {
  cssCascade,
  ensurePreviewStore,
  frameDocument,
  isCarrierSlot,
  previewBody,
  renderErrorsFrom,
} from './templatePreviewRender.js';
import { cleanDraftHtml } from './draftPreviewClean.js';
import { REFRESH_ALL_EVENT } from './templatePreview.js';

const EDIT_DEBOUNCE_MS = 700;

/**
 * @typedef {object} SlotPreviewMagics
 * @property {{ frame?: HTMLIFrameElement }} $refs The x-ref registry.
 * @property {HTMLElement} $root The element carrying this component's x-data.
 * @property {(expr: string, cb: (value: unknown) => void) => void} $watch Alpine's watcher.
 */

/**
 * @param {object} [options]
 * @param {string} [options.entityType] Carrier entity type: group, resource or note.
 * @param {string} [options.slot] The slot this preview renders.
 * @param {string} [options.previewPath] Endpoint that renders one slot.
 * @param {number|string|null} [options.categoryId] The category/type being edited; null on the create form.
 * @param {Record<string, unknown>|null} [options.fields] Fixed field values to render instead of the form's,
 *   as the History page does for each side of a compare.
 * @param {boolean} [options.static] Render a generated draft nobody has applied: the request asks for
 *   draft:true (no plugin code), the HTML is rebuilt by cleanDraftHtml, and the frame document has no
 *   script and a CSP. The frame itself must be sandbox="".
 * @param {number|string|null} [options.entityId] Pin the entity instead of following the shared picker,
 *   so a draft stays shown against the entity it was generated for.
 */
// Slots that fill a large part of a page start in a taller frame, so the common
// case (a whole header) shows without a click.
export const LARGE_SLOTS = new Set(['CustomHeader', 'CustomSidebar', 'CustomPreview', 'CustomDetailPreview', 'CustomDetailDescription', 'CustomLightbox', 'CustomOwnEntities', 'CustomStatistics', 'CustomDetailFooter', 'CustomDetailBody', 'CustomRelatedEntities', 'CustomFormGuide', 'CustomShareHeader']);

export function slotPreview({ entityType = 'group', slot = 'CustomHeader', previewPath = '', categoryId = null, fields = null, static: isStatic = false, entityId: pinnedEntityId = null } = {}) {
  const pinned = pinnedEntityId !== null && pinnedEntityId !== undefined;
  const component = {
    entityType,
    slot,
    previewPath,
    categoryId: categoryId || null,
    fields,
    isStatic,
    // Alpine attributes the static render dropped, and whether the dropped
    // ones change what is shown (x-text, x-html, x-for, x-if).
    alpineCount: 0,
    // A Refresh pressed after an error stays shown while it holds focus, so a
    // retry that clears the error does not hide the focused button.
    keepRefresh: false,
    // The frame is short by default; its content cannot always be measured (sandbox="" has no script), so the reader asks for more.
    tall: false,
    large: LARGE_SLOTS.has(slot),
    // Shortcode components the static render could not draw (tabs, lazy, calendar …).
    componentCount: 0,
    incomplete: false,
    /** @type {number|string|null} */
    entityId: null,
    // False until the shared picker has settled on an entity (or on none).
    entityReady: false,
    // Shown as "Choosing an entity..." while the picker has not settled.
    waiting: false,
    loading: false,
    error: '',
    /** @type {{ severity: string, message: string, start?: number, end?: number }[]} */
    issues: [],
    /** @type {{ label: string, detail: string, count: number }[]} */
    renderErrors: [],
    visible: false,
    stale: true,
    _refreshSeq: 0,
    /** @type {AbortController|null} */
    _abort: null,
    /** @type {ReturnType<typeof setTimeout>|null} */
    _timer: null,
    /** @type {HTMLFormElement|null} */
    _form: null,
    /** @type {IntersectionObserver|null} */
    _observer: null,
    /** @type {(() => void)|null} */
    _onRefreshAll: null,
    /** @type {((e: Event) => void)|null} */
    _onSlotChanged: null,

    init() {
      this._form = this.$root.closest('form');
      if (pinned) {
        this.entityId = Number(pinnedEntityId) || null;
        this.entityReady = true;
      } else {
        const store = ensurePreviewStore();
        if (store) this._syncEntity(store);
        this.$watch('$store.templatePreview.entityGen', () => {
          const s = ensurePreviewStore();
          if (s) this._syncEntity(s);
          this.invalidate(false);
        });
      }
      // Fixed fields do not follow the editors.
      if (!this.fields) {
        this._onSlotChanged = (e) => {
          const changed = /** @type {CustomEvent} */ (e).detail?.name;
          if (changed === this.slot || changed?.endsWith('CSS')) this.invalidate(true);
        };
        this._form?.addEventListener('template-slot-changed', this._onSlotChanged);
      }
      // Off a form (the History page) the picker's Refresh all fires on the document.
      this._onRefreshAll = () => this.invalidate(false);
      (this._form || document).addEventListener(REFRESH_ALL_EVENT, this._onRefreshAll);
      if (typeof IntersectionObserver === 'function') {
        this._observer = new IntersectionObserver(
          (entries) => {
            this.visible = entries.some((entry) => entry.isIntersecting);
            if (this.visible && this.stale) this.refresh();
          },
          { rootMargin: '200px 0px' },
        );
        this._observer.observe(this.$root);
      } else {
        this.visible = true;
        this.refresh();
      }
    },

    destroy() {
      // A draft preview is removed with its review while the form stays.
      (this._form || document).removeEventListener(REFRESH_ALL_EVENT, this._onRefreshAll);
      if (this._onSlotChanged) this._form?.removeEventListener('template-slot-changed', this._onSlotChanged);
      this._observer?.disconnect();
      this._abort?.abort();
      if (this._timer) clearTimeout(this._timer);
    },

    _syncEntity(store) {
      this.entityId = store.entityId || null;
      this.entityReady = !!store.ready;
    },

    // invalidate retires the render in flight and either schedules a new one
    // (in view) or leaves the preview stale until it is seen.
    invalidate(debounce) {
      this._refreshSeq++;
      this._abort?.abort();
      this._abort = null;
      this.stale = true;
      if (this._timer) clearTimeout(this._timer);
      this._timer = null;
      if (!this.visible) return;
      // Rechecked when the pause ends: a preview scrolled away meanwhile stays
      // stale and renders when it is next seen.
      if (debounce) this._timer = setTimeout(() => this.visible && this.refresh(), EDIT_DEBOUNCE_MS);
      else this.refresh();
    },

    _readField(name) {
      if (this.fields) return String(this.fields[name] ?? '');
      if (!this._form) return '';
      const input = this._form.querySelector(`input[name="${name}"]`);
      return input ? input.value : '';
    },

    // _refuse answers without a request: it explains, blanks the frame, and
    // retires anything in flight, whose response would otherwise land after it.
    _refuse(message) {
      this.waiting = false;
      this.error = message;
      this.issues = [];
      this.renderErrors = [];
      this.loading = false;
      this._renderFrame('', '', null);
    },

    async refresh() {
      if (!this.previewPath) return;
      const seq = ++this._refreshSeq;
      this._abort?.abort();
      this._abort = null;
      if (this._timer) clearTimeout(this._timer);
      this._timer = null;
      this.stale = false;
      if (isCarrierSlot(this.slot)) {
        // A list or form slot renders against the category itself, which must
        // already exist. On the create form there is no carrier yet.
        if (!this.categoryId) {
          this._refuse('Save this category first, then reopen the form to preview this slot.');
          return;
        }
      } else if (!this.entityReady) {
        // The picker publishes once it settles, and that renders this again.
        this._refuse('');
        this.waiting = true;
        this.stale = true;
        return;
      } else if (!this.entityId) {
        // Nothing to render against, and nothing said about it otherwise
        // (WS6, finding 29).
        this._refuse(
          'Nothing to preview against yet: this category has no ' +
            `${this.entityType}s, and none exist to borrow. Pick one above, or create one first.`,
        );
        return;
      }
      this.waiting = false;
      this.loading = true;
      this.error = '';
      const body = previewBody({
        slot: this.slot,
        content: this._readField(this.slot),
        css: cssCascade(this.entityType, this.slot, (name) => this._readField(name)),
        categoryId: this.categoryId,
        entityId: this.entityId,
      });
      if (this.isStatic) body.draft = true;
      const abort = typeof AbortController === 'function' ? new AbortController() : null;
      this._abort = abort;
      try {
        const resp = await fetch(this.previewPath, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
          signal: abort?.signal,
        });
        if (seq !== this._refreshSeq) return;
        if (!resp.ok) {
          const err = await resp.json().catch(() => ({}));
          if (seq !== this._refreshSeq) return;
          this.error = err.error || `Preview failed (${resp.status})`;
          this.renderErrors = [];
          this.loading = false;
          return;
        }
        const data = await resp.json();
        if (seq !== this._refreshSeq) return;
        // Two lists because a lint issue's offsets index one buffer or the
        // other; the preview shows severity and message, so it reads them as one.
        this.issues = [...(data.issues || []), ...(data.cssIssues || [])];
        // A shortcode failing in a stylesheet buffer renders its marker there too.
        this.renderErrors = renderErrorsFrom((data.html || '') + (data.css || ''));
        let html = data.html || '';
        if (this.isStatic) {
          const cleaned = cleanDraftHtml(html);
          html = cleaned.html;
          this.alpineCount = cleaned.alpineCount;
          this.componentCount = cleaned.componentCount;
          this.incomplete = cleaned.incomplete;
        }
        this._renderFrame(html, data.css || '', data.entity);
      } catch (e) {
        if (seq !== this._refreshSeq) return;
        this.error = 'Preview request failed.';
        this.renderErrors = [];
      }
      this.loading = false;
    },

    // A list or form slot renders against the category, not the picked entity.
    rendersAgainstCarrier() {
      return isCarrierSlot(this.slot);
    },

    // The one line under a static preview: what the frame does not run.
    staticNote() {
      const missing = [];
      if (this.alpineCount) missing.push(`Alpine (${this.alpineCount} ${this.alpineCount === 1 ? 'attribute' : 'attributes'})`);
      if (this.componentCount) missing.push(`interactive shortcodes (${this.componentCount})`);
      if (!missing.length) return 'Static preview: scripts, links and plugin shortcodes run after Apply.';
      return `Static preview: it does not run ${missing.join(', ')}, scripts, links or plugin shortcodes. ` +
        "Apply, then check the slot's live preview; nothing is saved until Save.";
    },

    _renderFrame(html, css, entity) {
      const frame = this.$refs.frame;
      if (!frame) return;
      frame.srcdoc = frameDocument(html, css, entity, this.slot, { static: this.isStatic });
    },
  };
  return /** @type {typeof component & SlotPreviewMagics} */ (component);
}
