import { LitElement, html, nothing, type PropertyValues } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { sameValue, type JSONSchema } from './schema-core';
import type { PluginMetaEditorDescriptor, PluginMetaEditorUI } from './meta-editor-registry';
import {
  initMahMetaEditorsSDK,
  mahMetaEditorsSDK,
  type MetaEditorInstance,
  type MetaEditorMountContext,
} from './plugin-meta-editor-sdk';
import { loadPluginEditorAssets } from '../utils/pluginEditorAssets';

const MAX_POST_META_BYTES = 128 * 1024;
const ACCENT_COLOR_RE = /^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/;
const MIN_HEIGHT_RE = /^([1-9][0-9]{0,2})(px|rem|em)$/;

let nextEditorSeq = 1;

interface FreeFormValidatorEntry {
  hosts: Set<PluginMetaEditorHost>;
  handler: (ev: Event) => void;
}

const formValidators = new WeakMap<HTMLFormElement, FreeFormValidatorEntry>();

function registerFreeFormHost(form: HTMLFormElement, host: PluginMetaEditorHost): void {
  let entry = formValidators.get(form);
  if (!entry) {
    const hosts = new Set<PluginMetaEditorHost>();
    const handler = (ev: Event) => {
      const ordered = [...hosts]
        .filter((h) => h.isConnected)
        .sort((a, b) => {
          const pos = a.compareDocumentPosition(b);
          if (pos & Node.DOCUMENT_POSITION_FOLLOWING) return -1;
          if (pos & Node.DOCUMENT_POSITION_PRECEDING) return 1;
          return 0;
        });
      let firstInvalid: PluginMetaEditorHost | null = null;
      for (const h of ordered) {
        const err = h.runValidation();
        if (err && !firstInvalid) {
          firstInvalid = h;
        }
      }
      if (firstInvalid) {
        ev.preventDefault();
        ev.stopPropagation();
        firstInvalid.focusEditor();
      }
    };
    entry = { hosts, handler };
    formValidators.set(form, entry);
    form.addEventListener('submit', handler);
  }
  entry.hosts.add(host);
}

function unregisterFreeFormHost(form: HTMLFormElement, host: PluginMetaEditorHost): void {
  const entry = formValidators.get(form);
  if (!entry) return;
  entry.hosts.delete(host);
  if (entry.hosts.size === 0) {
    form.removeEventListener('submit', entry.handler);
    formValidators.delete(form);
  }
}

function sanitizeMinHeight(value: string | undefined): string {
  if (!value) return '';
  const m = MIN_HEIGHT_RE.exec(value.trim());
  if (!m) return '';
  const num = Number(m[1]);
  const unit = m[2];
  if (unit === 'px' && num > 600) return '';
  if ((unit === 'rem' || unit === 'em') && num > 40) return '';
  return `${num}${unit}`;
}

function sanitizeAccentColor(value: string | undefined): string {
  if (!value) return '';
  const trimmed = value.trim();
  return ACCENT_COLOR_RE.test(trimmed) ? trimmed : '';
}

function capMetaForPost(meta: Record<string, unknown> | null | undefined): Record<string, unknown> {
  if (!meta || typeof meta !== 'object' || Array.isArray(meta)) return {};
  try {
    const full = JSON.stringify(meta);
    if (full.length <= MAX_POST_META_BYTES) return meta;
  } catch {
    return {};
  }
  // Keep smaller sibling keys up to budget so large unrelated fields never trigger HTTP 413.
  const trimmed: Record<string, unknown> = {};
  let used = 2;
  for (const [k, v] of Object.entries(meta)) {
    try {
      const piece = JSON.stringify(k) + ':' + JSON.stringify(v);
      if (used + piece.length + 1 <= MAX_POST_META_BYTES) {
        trimmed[k] = v;
        used += piece.length + 1;
      }
    } catch {
      // skip unserializable entry
    }
  }
  return trimmed;
}

function stripPath(
  meta: Record<string, unknown> | null | undefined,
  path: string,
  flatOnly = false,
): Record<string, unknown> {
  if (!meta || typeof meta !== 'object' || Array.isArray(meta)) return {};
  if (!path) return meta;
  if (flatOnly || Object.prototype.hasOwnProperty.call(meta, path)) {
    const copy: Record<string, unknown> = { ...meta };
    delete copy[path];
    return copy;
  }
  const segments = path.split('.');
  const cloneAt = (obj: unknown, idx: number): unknown => {
    if (!obj || typeof obj !== 'object') return obj;
    if (Array.isArray(obj)) {
      const copy = [...obj];
      const num = Number(segments[idx]);
      if (idx === segments.length - 1) {
        if (Number.isInteger(num) && num >= 0 && num < copy.length) copy[num] = undefined;
      } else if (Number.isInteger(num) && num >= 0 && num < copy.length) {
        copy[num] = cloneAt(copy[num], idx + 1);
      }
      return copy;
    }
    const copy: Record<string, unknown> = { ...(obj as Record<string, unknown>) };
    const seg = segments[idx];
    if (idx === segments.length - 1) {
      delete copy[seg];
    } else if (Object.prototype.hasOwnProperty.call(copy, seg)) {
      copy[seg] = cloneAt(copy[seg], idx + 1);
    }
    return copy;
  };
  return cloneAt(meta, 0) as Record<string, unknown>;
}

function isEmptyForRequired(value: unknown): boolean {
  return (
    value === undefined ||
    value === null ||
    value === '' ||
    (typeof value === 'number' && Number.isNaN(value))
  );
}

@customElement('plugin-meta-editor-host')
export class PluginMetaEditorHost extends LitElement {
  @property({ attribute: false }) editor: PluginMetaEditorDescriptor | null = null;
  @property({ attribute: false }) value: unknown = undefined;
  @property({ attribute: false }) schema: JSONSchema | null = null;
  @property({ type: String, attribute: 'field-path' }) fieldPath = '';
  @property({ type: String, attribute: 'field-label' }) fieldLabel = '';
  @property({ type: Boolean }) required = false;
  @property({ type: Boolean }) concrete = false;
  @property({ type: String, attribute: 'entity-type' }) entityType = '';
  @property({ type: Number, attribute: 'entity-id' }) entityId = 0;
  @property({ type: Number, attribute: 'category-id' }) categoryId = 0;
  @property({ attribute: false }) meta: Record<string, unknown> = {};
  @property({ type: String }) mode: 'schema' | 'free' | 'preview' = 'schema';
  @property({ type: String, attribute: 'field-id' }) fieldId = '';
  @property({ type: String, attribute: 'label-id' }) labelId = '';
  @property({ type: String, attribute: 'description-id' }) descriptionId = '';

  @state() private _loading = true;
  @state() private _error = '';
  @state() private _ui: PluginMetaEditorUI = { layout: 'inline', allow_raw_toggle: true };
  @state() private _readOnly = false;

  private _editorId = `pme_${nextEditorSeq++}`;
  private _mountContainer: HTMLDivElement = document.createElement('div');
  private _instance: MetaEditorInstance | null = null;
  private _renderKey = '';
  private _fetchVersion = 0;
  private _abortController: AbortController | null = null;
  private _mounted = false;
  private _hasEmitted = false;
  private _lastEmittedValue: unknown = undefined;
  private _lastSyncedValue: unknown = undefined;
  private _lastSyncedSiblingMeta: Record<string, unknown> = {};
  private _lastSyncedRequired = false;
  private _lastSyncedConcrete = false;
  private _lastEmittedUI: PluginMetaEditorUI | null = null;
  private _customError = '';
  private _boundForm: HTMLFormElement | null = null;

  private _onDeclarativeChange = (ev: Event) => {
    const detail = (ev as CustomEvent).detail;
    if (detail && 'value' in detail) {
      ev.stopPropagation();
      this._handleSetValue(detail.value);
    }
  };

  private _onDeclarativeValidate = (ev: Event) => {
    const detail = (ev as CustomEvent).detail;
    if (!detail) return;
    ev.stopPropagation();
    const message = detail.valid === false ? (typeof detail.error === 'string' && detail.error ? detail.error : 'Invalid value') : null;
    this._handleSetError(message);
  };

  override createRenderRoot() {
    return this;
  }

  override connectedCallback() {
    super.connectedCallback();
    initMahMetaEditorsSDK();
    this._mountContainer.className = 'plugin-meta-editor-mount';
    this._mountContainer.addEventListener('mah-meta-editor-change', this._onDeclarativeChange);
    this._mountContainer.addEventListener('mah-meta-editor-validate', this._onDeclarativeValidate);

    if (this.mode !== 'preview' && !this.closest('schema-form-mode')) {
      const form = this.closest('form');
      if (form instanceof HTMLFormElement) {
        this._boundForm = form;
        registerFreeFormHost(form, this);
      }
    }

    if (this.editor && !this._renderKey) {
      this.requestUpdate();
    }
  }

  override disconnectedCallback() {
    this._abortController?.abort();
    this._abortController = null;
    this._fetchVersion++;
    this._renderKey = '';
    this._destroyInstance();
    this._mountContainer.removeEventListener('mah-meta-editor-change', this._onDeclarativeChange);
    this._mountContainer.removeEventListener('mah-meta-editor-validate', this._onDeclarativeValidate);
    if (this._boundForm) {
      unregisterFreeFormHost(this._boundForm, this);
      this._boundForm = null;
    }
    super.disconnectedCallback();
  }

  override willUpdate(changed: PropertyValues) {
    if (changed.has('mode')) {
      if (this.mode === 'preview' && this._boundForm) {
        unregisterFreeFormHost(this._boundForm, this);
        this._boundForm = null;
      } else if (this.mode !== 'preview' && !this._boundForm && this.isConnected && !this.closest('schema-form-mode')) {
        const form = this.closest('form');
        if (form instanceof HTMLFormElement) {
          this._boundForm = form;
          registerFreeFormHost(form, this);
        }
      }
    }

    if (!this.editor) return;

    const nextKey = this._computeRenderKey();
    if (nextKey !== this._renderKey) {
      this._renderKey = nextKey;
      this._ui = {
        layout: this.editor.ui?.layout || 'inline',
        hide_label: !!this.editor.ui?.hide_label,
        hide_description: !!this.editor.ui?.hide_description,
        allow_raw_toggle: this.editor.ui?.allow_raw_toggle !== false,
        accent_color: sanitizeAccentColor(this.editor.ui?.accent_color),
        min_height: sanitizeMinHeight(this.editor.ui?.min_height),
      };
      this._error = '';
      this._customError = '';
      this._hasEmitted = false;
      this._lastEmittedValue = undefined;
      void this._fetchAndMount();
      return;
    }

    if (
      this._mounted &&
      (changed.has('value') || changed.has('meta') || changed.has('required') || changed.has('concrete'))
    ) {
      this._syncExternalChanges();
    }
  }

  private _computeRenderKey(): string {
    if (!this.editor) return '';
    let schemaSig = '';
    if (this.schema) {
      try {
        schemaSig = JSON.stringify(this.schema);
      } catch {
        schemaSig = 'unserializable';
      }
    }
    return [
      this.editor.type,
      this.fieldPath,
      this.entityType,
      String(this.entityId || 0),
      String(this.categoryId || 0),
      this.mode,
      schemaSig,
    ].join('|');
  }

  private get _errorId(): string {
    return `${this.fieldId || this._editorId}-plugin-error`;
  }

  private _buildMountContext(): MetaEditorMountContext {
    return {
      value: this.value,
      schema: this.schema,
      fieldPath: this.fieldPath,
      fieldLabel: this.fieldLabel || this.fieldPath,
      required: this.required,
      concrete: this.concrete,
      readOnly: this._readOnly,
      entityType: this.entityType,
      entityId: Number(this.entityId) || 0,
      categoryId: Number(this.categoryId) || 0,
      meta: this.meta && typeof this.meta === 'object' ? this.meta : {},
      mode: this.mode,
      fieldId: this.fieldId || this._editorId,
      labelId: this.labelId,
      descriptionId: this.descriptionId,
      errorId: this._errorId,
      editorId: this._editorId,
      setValue: (nextVal: unknown) => this._handleSetValue(nextVal),
      setError: (msg: string | null) => this._handleSetError(msg),
      requestRawFallback: () => this._emitFallback('user', false, true),
    };
  }

  private _handleSetValue(nextValue: unknown): void {
    this._hasEmitted = true;
    this._lastEmittedValue = nextValue;
    this._lastSyncedValue = nextValue;
    this.value = nextValue;
    if (this._error || this._customError) {
      this._error = '';
      this._customError = '';
    }
    this.dispatchEvent(
      new CustomEvent('editor-value-change', {
        detail: { value: nextValue },
        bubbles: false,
      }),
    );
  }

  private _handleSetError(message: string | null): void {
    const trimmed = typeof message === 'string' ? message.trim() : '';
    this._customError = trimmed;
    this._error = trimmed;
  }

  private _syncExternalChanges(): void {
    const isEcho = this._hasEmitted && sameValue(this.value, this._lastEmittedValue);
    const valueChanged = !isEcho && !sameValue(this.value, this._lastSyncedValue);
    const siblingMeta = stripPath(this.meta, this.fieldPath, this.mode === 'free');
    const metaChanged = !sameValue(siblingMeta, this._lastSyncedSiblingMeta);
    const requiredChanged = this.required !== this._lastSyncedRequired;
    const concreteChanged = this.concrete !== this._lastSyncedConcrete;

    if (!valueChanged && !metaChanged && !requiredChanged && !concreteChanged) {
      return;
    }

    if (valueChanged) {
      this._error = '';
      this._customError = '';
      this._hasEmitted = false;
    }

    this._lastSyncedValue = this.value;
    this._lastSyncedSiblingMeta = siblingMeta;
    this._lastSyncedRequired = this.required;
    this._lastSyncedConcrete = this.concrete;

    const updateCtx = {
      ...this._buildMountContext(),
      changed: {
        value: valueChanged,
        meta: metaChanged,
        required: requiredChanged,
        concrete: concreteChanged,
      },
    };

    try {
      this._instance?.update?.(updateCtx);
    } catch (err) {
      console.error('plugin-meta-editor-host: update() error', err);
    }

    this._mountContainer.dispatchEvent(
      new CustomEvent('mah-meta-editor-sync', {
        detail: {
          value: this.value,
          meta: updateCtx.meta,
          required: this.required,
          concrete: this.concrete,
          changed: updateCtx.changed,
        },
        bubbles: false,
      }),
    );
  }

  private _destroyInstance(): void {
    this._mounted = false;
    if (this._instance) {
      try {
        this._instance.destroy?.();
      } catch (err) {
        console.error('plugin-meta-editor-host: destroy() error', err);
      }
      this._instance = null;
    }
    this._mountContainer.replaceChildren();
  }

  private async _fetchAndMount(): Promise<void> {
    const editor = this.editor;
    if (!editor) return;

    const version = ++this._fetchVersion;
    this._abortController?.abort();
    const controller = new AbortController();
    this._abortController = controller;

    this._destroyInstance();
    this._loading = true;

    try {
      const resp = await fetch(`/v1/plugins/${encodeURIComponent(editor.pluginName)}/meta-editor/render`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          Accept: 'application/json',
        },
        signal: controller.signal,
        body: JSON.stringify({
          type: editor.editorName,
          value: this.value,
          schema: this.schema || {},
          field_path: this.fieldPath,
          field_label: this.fieldLabel || this.fieldPath,
          required: this.required,
          concrete: this.concrete,
          entity_type: this.entityType,
          entity_id: Number(this.entityId) || 0,
          category_id: Number(this.categoryId) || 0,
          meta: capMetaForPost(this.meta),
          mode: this.mode,
          editor_id: this._editorId,
          field_id: this.fieldId || this._editorId,
          label_id: this.labelId,
          description_id: this.descriptionId,
          error_id: this._errorId,
        }),
      });

      if (version !== this._fetchVersion || !this.isConnected) return;
      if (!resp.ok) {
        throw new Error(`HTTP ${resp.status}`);
      }

      const payload = (await resp.json()) as {
        html?: unknown;
        scripts?: unknown;
        styles?: unknown;
        ui?: Partial<PluginMetaEditorUI>;
        read_only?: unknown;
      };

      if (typeof payload?.html !== 'string') {
        throw new Error('Malformed meta editor render response');
      }

      const scripts = Array.isArray(payload.scripts)
        ? payload.scripts.filter((s): s is string => typeof s === 'string')
        : [];
      const styles = Array.isArray(payload.styles)
        ? payload.styles.filter((s): s is string => typeof s === 'string')
        : [];

      await loadPluginEditorAssets(editor.type, scripts, styles);
      if (version !== this._fetchVersion || !this.isConnected) return;

      const hasPayloadUI = Boolean(payload.ui && typeof payload.ui === 'object');
      const mergedUI: PluginMetaEditorUI = hasPayloadUI
        ? {
            layout: payload.ui!.layout || this._ui.layout || 'inline',
            hide_label: Boolean(payload.ui!.hide_label),
            hide_description: Boolean(payload.ui!.hide_description),
            allow_raw_toggle: payload.ui!.allow_raw_toggle !== false,
            accent_color: sanitizeAccentColor(payload.ui!.accent_color),
            min_height: sanitizeMinHeight(payload.ui!.min_height),
          }
        : { ...this._ui };

      const uiDiffers = (a: PluginMetaEditorUI, b: PluginMetaEditorUI): boolean =>
        a.layout !== b.layout ||
        a.hide_label !== b.hide_label ||
        a.hide_description !== b.hide_description ||
        a.allow_raw_toggle !== b.allow_raw_toggle ||
        a.accent_color !== b.accent_color ||
        a.min_height !== b.min_height;

      const prevEmitted = this._lastEmittedUI ?? this._ui;
      const uiChanged = uiDiffers(mergedUI, prevEmitted) || uiDiffers(mergedUI, this._ui);

      this._ui = mergedUI;
      if (uiChanged) {
        this._lastEmittedUI = mergedUI;
        this.dispatchEvent(
          new CustomEvent('editor-ui-change', {
            detail: { path: this.fieldPath, ui: mergedUI },
            bubbles: false,
          }),
        );
      }

      this._mountContainer.innerHTML = payload.html;
      this._readOnly =
        payload.read_only === true ||
        Boolean(this._mountContainer.querySelector('[data-me-read-only="true"]'));

      this._lastSyncedValue = this.value;
      this._lastSyncedSiblingMeta = stripPath(this.meta, this.fieldPath, this.mode === 'free');
      this._lastSyncedRequired = this.required;
      this._lastSyncedConcrete = this.concrete;

      const regController = mahMetaEditorsSDK.get(editor.type);
      if (regController) {
        const inst = regController.mount(this._mountContainer, this._buildMountContext());
        this._instance = inst ?? null;
      }

      this._mounted = true;
      this._loading = false;

      await this.updateComplete;
      if (version !== this._fetchVersion || !this.isConnected) return;
      this.dispatchEvent(
        new CustomEvent('editor-mounted', {
          detail: { path: this.fieldPath },
          bubbles: false,
        }),
      );
    } catch (err) {
      if (controller.signal.aborted || version !== this._fetchVersion || !this.isConnected) {
        return;
      }
      this._destroyInstance();
      this._loading = false;
      const reason = err instanceof Error ? err.message : 'Unable to load custom editor';
      this._emitFallback(reason, true, false);
    }
  }

  private _emitFallback(reason: string, error: boolean, restoreFocus: boolean): void {
    this.dispatchEvent(
      new CustomEvent('editor-fallback', {
        detail: { reason, error, restoreFocus, label: this.editor?.label || '' },
        bubbles: false,
      }),
    );
  }

  public runValidation(): string {
    if (!this._mounted) return '';
    let err = '';
    if (this._instance?.validate) {
      try {
        const res = this._instance.validate(this.value, this._buildMountContext());
        if (typeof res === 'string' && res.trim()) {
          err = res.trim();
        }
      } catch (e) {
        console.error('plugin-meta-editor-host: validate() threw', e);
      }
    }
    if (!err && this._customError) {
      err = this._customError;
    }
    if (!err && this.required && isEmptyForRequired(this.value)) {
      err = 'This field is required';
    }
    this._error = err;
    return err;
  }

  public focusEditor(): void {
    if (this._instance?.focus) {
      try {
        this._instance.focus();
        return;
      } catch {
        // fall through to DOM focus
      }
    }
    const focusable = this._mountContainer.querySelector<HTMLElement>(
      'input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), button:not([disabled]), [tabindex="0"]',
    );
    focusable?.focus();
  }

  private _wrapperClasses(): string {
    const layout = this._ui.layout || 'inline';
    const hasAccent = Boolean(this._ui.accent_color);
    switch (layout) {
      case 'card':
        return hasAccent
          ? 'w-full mt-1.5 bg-white border border-stone-200 border-l-4 rounded-l-none rounded-r-md p-3 shadow-xs'
          : 'w-full mt-1.5 bg-white border border-stone-200 rounded-md p-3 shadow-xs';
      case 'full':
        return 'w-full mt-1.5';
      case 'seamless':
        return 'w-full mt-1';
      default:
        return 'w-full mt-1';
    }
  }

  override render() {
    if (!this.editor) return nothing;

    const layout = this._ui.layout || 'inline';
    const accentColor = layout === 'card' ? sanitizeAccentColor(this._ui.accent_color) : '';
    const minHeight = sanitizeMinHeight(this._ui.min_height);
    const useLabelledBy = !this._ui.hide_label && Boolean(this.labelId);
    const describedByParts = [
      !this._ui.hide_description && this.descriptionId ? this.descriptionId : '',
      this._error ? this._errorId : '',
    ].filter(Boolean);
    const describedBy = describedByParts.join(' ');
    const showHeaderBar =
      this._ui.allow_raw_toggle !== false || (this.concrete && this._ui.hide_label);

    return html`
      <div
        role="group"
        data-plugin-meta-editor=${this.editor.type}
        data-plugin-meta-layout=${layout}
        aria-labelledby=${useLabelledBy ? this.labelId : nothing}
        aria-label=${!useLabelledBy ? (this.fieldLabel || this.fieldPath || this.editor.label) : nothing}
        aria-describedby=${describedBy || nothing}
        aria-invalid=${this._error ? 'true' : nothing}
        class=${this._wrapperClasses()}
        style=${accentColor ? `border-left-color: ${accentColor}` : nothing}
      >
        ${showHeaderBar ? html`
          <div class="flex items-center justify-between gap-2 mb-1.5">
            <div class="flex items-center gap-1.5 min-w-0">
              ${this.concrete && this._ui.hide_label ? html`
                <span class="inline-flex items-center px-1.5 py-0.5 rounded text-[10px] font-medium bg-amber-100 text-amber-800" data-testid="concrete-badge">Concrete</span>
              ` : nothing}
              ${layout === 'card' || layout === 'full' ? html`
                <span class="text-[11px] font-mono text-stone-500 truncate">${this.editor.label}</span>
              ` : nothing}
            </div>
            ${this._ui.allow_raw_toggle !== false ? html`
              <button
                type="button"
                data-meta-editor-toggle="raw"
                class="text-xs font-mono text-stone-500 hover:text-amber-700 underline underline-offset-2 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 rounded px-1 shrink-0"
                @click=${() => this._emitFallback('user', false, true)}
              >Default editor</button>
            ` : nothing}
          </div>
        ` : nothing}

        ${this._loading ? html`
          <div
            role="status"
            aria-live="polite"
            class="flex items-center text-xs text-stone-500 animate-pulse py-2"
            style=${minHeight ? `min-height: ${minHeight}` : nothing}
          >Loading ${this.editor.label}…</div>
        ` : nothing}

        <div ?hidden=${this._loading}>${this._mountContainer}</div>

        ${this._error ? html`
          <p id=${this._errorId} role="alert" class="schema-form-error block text-sm text-red-600 mt-1.5">${this._error}</p>
        ` : nothing}
      </div>
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'plugin-meta-editor-host': PluginMetaEditorHost;
  }
}
