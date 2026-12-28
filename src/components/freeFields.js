import { isUndef, isNumeric } from '../index.js';
import { loadMetaEditors, resolveMetaEditor } from '../schema-editor/meta-editor-registry.ts';

let nextFreeFieldRowUid = 1;

function normalizeBool(v) {
  return v === true || v === 'true' || v === 'True';
}

function unwrapRaw(val) {
  if (typeof window !== 'undefined' && window.Alpine?.raw) {
    return window.Alpine.raw(val);
  }
  return val;
}

function makeRow(row = {}) {
  const name = row.name ?? '';
  const value = row.value ?? '';
  return {
    _uid: row._uid ?? nextFreeFieldRowUid++,
    name,
    operation: row.operation ?? '',
    value,
    _resolvedKey: name,
    _latchedEditor: null,
    _rawOverride: false,
    _failedLabel: '',
    _dynamicUI: null,
    _untouchedEmpty: Boolean(row._untouchedEmpty),
    _cleared: Boolean(row._cleared),
    _focusOnMount: false,
  };
}

export function freeFields({ fields, name, url, jsonOutput, id, title, fromJSON }) {
  const isJsonOutput = normalizeBool(jsonOutput);
  return {
    fields: Array.isArray(fields) ? fields.map((f) => makeRow(f)) : [],
    name,
    url,
    jsonOutput: isJsonOutput,
    isJsonOutput,
    id,
    title,
    fromJSON,
    remoteFields: [],
    jsonText: "",
    entityType: "",
    entityId: 0,
    categoryId: 0,
    _pluginEditors: [],
    _keyTimers: {},
    // Declared so they stay per instance: an undeclared field written from init() lands on
    // the outermost x-data scope. The create forms rebuild this component whenever the
    // category changes, so destroy() takes back what init() put on the window.
    _removedBySchema: [],
    _onSchemaFieldsClaimed: null,
    _onCategoryChanged: null,
    _categoryHostEl: null,
    _jsonEffect: null,

    async init() {
      // Listen for schema fields claiming MetaQuery paths — must be registered
      // before any async work to avoid missing events from schemaSearchFields init().
      // Only search-sidebar freeFields (name="MetaQuery") should respond; bulk-edit
      // and create/edit forms (name="Meta", jsonOutput=true) must not be affected.
      this._removedBySchema = [];
      this._onSchemaFieldsClaimed = (e) => {
        if (this.name !== 'MetaQuery') return;
        const claimed = new Set(e.detail.paths || []);
        if (!this.fields) return;

        // Restore previously removed entries back into the current list
        if (this._removedBySchema.length > 0) {
          this.fields = this.fields.concat(this._removedBySchema);
          this._removedBySchema = [];
        }

        // Remove newly claimed entries from the current list
        if (claimed.size > 0) {
          const kept = [];
          for (const f of this.fields) {
            if (claimed.has(f.name)) {
              this._removedBySchema.push(f);
            } else {
              kept.push(f);
            }
          }
          this.fields = kept;
        }
      };
      window.addEventListener('schema-fields-claimed', this._onSchemaFieldsClaimed);

      // Read entity/category context from enclosing schemaMetaFields wrapper.
      // Non-entity freeFields call sites (MetaQuery, bulkActions, massEdit, series)
      // carry no [data-entity-type] and never activate plugin metadata editors.
      const entityHost = this.$el?.closest?.('[data-entity-type]');
      if (entityHost) {
        this.entityType = entityHost.dataset.entityType || '';
        this.entityId = Number(entityHost.dataset.entityId) || 0;
        const rawCat = entityHost.dataset.categoryId ?? entityHost.dataset.initialCategoryId;
        this.categoryId = Number(rawCat) || 0;
        this._categoryHostEl = entityHost;
        this._onCategoryChanged = (ev) => {
          const nextCat = Number(ev.detail?.categoryId) || 0;
          if (nextCat !== this.categoryId) {
            this.categoryId = nextCat;
            this.resetAllRowEditors();
          }
        };
        entityHost.addEventListener('meta-category-changed', this._onCategoryChanged);
      }

      if (this.isJsonOutput) {
        this._jsonEffect = window.Alpine.effect(() => {
          this.jsonText = JSON.stringify(
            Object.fromEntries(
              this.fields
                .filter((x) => {
                  if (x.name === '') return false;
                  if (x._cleared) return false;
                  if (x._untouchedEmpty && x._latchedEditor && !x._rawOverride && !x._failedLabel) {
                    return false;
                  }
                  return true;
                })
                .map((field) => [
                  field.name,
                  getJSONOrObjValue(field.value),
                ])
            )
          );
          // Sync edits back to parent so currentMeta stays current
          // when switching between freeFields and schema-form-mode.
          try {
            this.$el.dispatchEvent(new CustomEvent('value-change', {
              detail: { value: JSON.parse(this.jsonText) },
              bubbles: true,
            }));
          } catch { /* ignore parse errors from empty/partial state */ }
        });
      }

      if (this.fields) {
        this.fields = this.fields.map((field) => {
          try {
            field.value = JSON.stringify(JSON.parse(field.value));
          } catch (e) {
            // no op
          }

          return field;
        });
      }

      // Prefer dynamically-passed currentMeta (from parent wrapper's data attribute)
      // over the static server-rendered fromJSON, so that edits made in
      // schema-form-mode are preserved when switching to freeFields.
      // An empty string means "no edits yet" (use fromJSON); a non-empty string
      // (including "{}") means the user has edited and this value is intentional.
      const currentMetaEl = this.$el?.closest?.('[data-current-meta]');
      const currentMetaAttr = currentMetaEl?.dataset.currentMeta;
      let initSource = this.fromJSON;
      if (currentMetaAttr) {
        try {
          const parsed = JSON.parse(currentMetaAttr);
          if (parsed && typeof parsed === 'object') {
            initSource = parsed;
          }
        } catch { /* fall through to fromJSON */ }
      }

      if (initSource) {
        try {
          this.fields = Object.entries(initSource).map((x) =>
            makeRow({
              name: x[0],
              value: JSON.stringify(x[1]),
              _untouchedEmpty: false,
            })
          );
        } catch (e) {
          console.error(e);
          // do not care, you get no prefill
        }
      }

      const editorsPromise = this.isJsonOutput && this.entityType
        ? loadMetaEditors().then((editors) => {
            this._pluginEditors = editors;
            this.resolveAllRowEditors();
          })
        : Promise.resolve();

      if (this.url) {
        try {
          this.remoteFields = await fetch(this.url).then((x) => x.json());
        } catch (err) {
          console.error('Failed to fetch remote fields:', err);
        }
      }

      await editorsPromise;
    },

    addField() {
      this.fields.push(makeRow({ name: '', operation: '', value: '', _untouchedEmpty: true }));
    },

    setFields(rows) {
      for (const timer of Object.values(this._keyTimers)) {
        clearTimeout(timer);
      }
      this._keyTimers = {};
      this.fields = Array.isArray(rows) ? rows.map((f) => makeRow(f)) : [];
      if (this.isJsonOutput && this.entityType && this._pluginEditors.length > 0) {
        this.resolveAllRowEditors();
      }
    },

    removeField(row) {
      if (this._keyTimers[row._uid]) {
        clearTimeout(this._keyTimers[row._uid]);
        delete this._keyTimers[row._uid];
      }
      this.fields = this.fields.filter((f) => f._uid !== row._uid);
    },

    onKeyInput(row) {
      if (!this.isJsonOutput || !this.entityType) return;
      if (this._keyTimers[row._uid]) {
        clearTimeout(this._keyTimers[row._uid]);
      }
      this._keyTimers[row._uid] = setTimeout(() => {
        delete this._keyTimers[row._uid];
        this.resolveRowEditor(row, { focusIfTargetValue: true });
      }, 200);
    },

    onKeyBlur(row, event) {
      if (!this.isJsonOutput || !this.entityType) return;
      if (this._keyTimers[row._uid]) {
        clearTimeout(this._keyTimers[row._uid]);
        delete this._keyTimers[row._uid];
      }
      this.resolveRowEditor(row, {
        focusIfTargetValue: true,
        relatedTarget: event?.relatedTarget || null,
      });
    },

    onRawValueInput(row) {
      row._untouchedEmpty = false;
      row._cleared = false;
    },

    resolveAllRowEditors() {
      for (const row of this.fields) {
        this.resolveRowEditor(row);
      }
    },

    resetAllRowEditors() {
      for (const row of this.fields) {
        row._latchedEditor = null;
        row._rawOverride = false;
        row._failedLabel = '';
        row._dynamicUI = null;
        this.resolveRowEditor(row);
      }
    },

    resolveRowEditor(row, { focusIfTargetValue = false, relatedTarget = null } = {}) {
      if (!this.isJsonOutput || !this.entityType) return;
      const key = (row.name || '').trim();
      const keyChanged = key !== row._resolvedKey;
      if (keyChanged) {
        row._resolvedKey = key;
        row._latchedEditor = null;
        row._rawOverride = false;
        row._failedLabel = '';
        row._dynamicUI = null;
      }
      if (!key) {
        row._latchedEditor = null;
        return;
      }
      const valueInputId = `${this.id}-field-${row._uid}-value`;
      const isRawValueInput = (el) => {
        if (!el || el.id !== valueInputId) return false;
        // Guard against matching an already-mounted plugin editor element that reused fieldId.
        if (typeof Element !== 'undefined' && el instanceof Element) {
          return el.getAttribute('data-freefield-raw-value') === '1';
        }
        return true;
      };
      const activeIsValue =
        typeof document !== 'undefined' && isRawValueInput(document.activeElement);
      const relatedIsValue = isRawValueInput(relatedTarget);

      // Once latched for this (key, categoryId), keep the editor mounted across
      // intermediate edits/clears so shape-matched editors (e.g. geo-coords) never
      // unmount mid-edit. If blur arrives before Alpine has swapped out the raw
      // value input, still flag focus handoff for when the custom editor mounts.
      if (row._latchedEditor) {
        if (focusIfTargetValue && !row._rawOverride && !row._failedLabel && (activeIsValue || relatedIsValue)) {
          row._focusOnMount = true;
        }
        return;
      }

      const rawEmpty = row.value === '' || row._untouchedEmpty || row._cleared;
      const parsedVal = rawEmpty ? undefined : getJSONOrObjValue(row.value);
      const matched = resolveMetaEditor(this._pluginEditors, {
        path: key,
        rawSchema: null,
        schema: null,
        value: parsedVal,
        rawEmpty,
        entityType: this.entityType,
        categoryId: this.categoryId,
        mode: 'free',
      });
      if (matched) {
        if (focusIfTargetValue && (activeIsValue || relatedIsValue)) {
          row._focusOnMount = true;
        }
        row._latchedEditor = matched;
      }
    },

    activeEditorFor(row) {
      if (!this.isJsonOutput || !this.entityType) return null;
      if (!row._resolvedKey || row._rawOverride || row._failedLabel) return null;
      return row._latchedEditor ? unwrapRaw(row._latchedEditor) : null;
    },

    isStackedRow(row) {
      const ed = this.activeEditorFor(row);
      if (!ed) return false;
      const ui = row._dynamicUI || ed.ui || {};
      return ui.layout === 'card' || ui.layout === 'full';
    },

    parsedValueFor(row) {
      if (row.value === '' || row._untouchedEmpty || row._cleared) {
        return undefined;
      }
      return getJSONOrObjValue(row.value);
    },

    plainMetaSnapshot() {
      try {
        const parsed = JSON.parse(this.jsonText || '{}');
        return parsed && typeof parsed === 'object' ? parsed : {};
      } catch {
        return {};
      }
    },

    syncHostProps(el, row) {
      if (!el) return;
      el.editor = this.activeEditorFor(row);
      el.value = this.parsedValueFor(row);
      el.schema = null;
      el.fieldPath = row._resolvedKey || '';
      el.fieldLabel = row._resolvedKey || '';
      el.required = false;
      el.concrete = false;
      el.entityType = this.entityType;
      el.entityId = this.entityId;
      el.categoryId = this.categoryId;
      el.meta = this.plainMetaSnapshot();
      el.fieldId = `${this.id}-field-${row._uid}-value`;
    },

    handleCustomValueChange(row, event) {
      const nextVal = event.detail?.value;
      row._untouchedEmpty = false;
      if (nextVal === undefined) {
        row._cleared = true;
        row.value = '';
      } else {
        row._cleared = false;
        row.value = JSON.stringify(nextVal);
      }
    },

    handleCustomUIChange(row, event) {
      if (event.detail?.ui) {
        row._dynamicUI = event.detail.ui;
      }
    },

    handleCustomFallback(row, event) {
      if (event.detail?.error) {
        row._failedLabel = event.detail.label || row._latchedEditor?.label || 'Custom editor';
        return;
      }
      row._rawOverride = true;
      if (event.detail?.restoreFocus) {
        this.$nextTick(() => {
          document.getElementById(`${this.id}-field-${row._uid}-value`)?.focus();
        });
      }
    },

    switchToCustom(row) {
      row._rawOverride = false;
      row._focusOnMount = true;
    },

    handleCustomMounted(row, event) {
      if (row._focusOnMount) {
        row._focusOnMount = false;
        event.currentTarget?.focusEditor?.();
      }
    },

    destroy() {
      for (const timer of Object.values(this._keyTimers)) {
        clearTimeout(timer);
      }
      this._keyTimers = {};
      if (this._onSchemaFieldsClaimed) {
        window.removeEventListener('schema-fields-claimed', this._onSchemaFieldsClaimed);
        this._onSchemaFieldsClaimed = null;
      }
      if (this._categoryHostEl && this._onCategoryChanged) {
        this._categoryHostEl.removeEventListener('meta-category-changed', this._onCategoryChanged);
        this._categoryHostEl = null;
        this._onCategoryChanged = null;
      }
      if (this._jsonEffect) {
        window.Alpine.release(this._jsonEffect);
        this._jsonEffect = null;
      }
    },

    inputEvents: {},
  };
}

export function generateParamNameForMeta({ name, value, operation } = {}) {
  if (isUndef(name) || isUndef(value)) {
    return "";
  }

  const realValue = getJSONValue(value);
  const valueStr =
    typeof realValue === "string"
      ? `"${realValue.replace(/\\/g, "\\\\").replace(/"/g, '\\"')}"`
      : realValue == null
      ? "null"
      : realValue.toString();

  if (!operation) {
    return `${name}:EQ:${valueStr}`;
  }

  return `${name}:${operation}:${valueStr}`;
}

/**
 * Get the JSON value for string
 *
 * @param {string} x
 * @returns {string|boolean|number|null}
 */
export function getJSONValue(x) {
  if (typeof x !== "string") {
    return x;
  }

  if (x.match(/^\d\d\d\d-\d\d?-\d\d?$/)) {
    const dateCast = new Date(x);

    if (!isNaN(dateCast.getFullYear())) {
      return dateCast.toISOString().split("T")[0];
    }
  }

  if (isNumeric(x)) {
    return parseFloat(x);
  }

  if (x === "true" || x === "false") {
    return x === "true";
  }

  if (typeof x === "string" && x.toLowerCase() === "null") {
    return null;
  }

  if (x.startsWith('"') && x.endsWith('"')) {
    try {
      const parsed = JSON.parse(x);
      if (typeof parsed === "string") {
        return parsed;
      }
    } catch {
      // fall through to legacy quote strip
    }
    return x.substring(1, x.length - 1);
  }

  return x;
}

/**
 * Get the JSON value for string
 *
 * @param {string} x
 * @returns {string|boolean|number|Object|null}
 */
export function getJSONOrObjValue(x) {
  if (x === "null") {
    return null;
  }

  const value = getJSONValue(x);

  if (typeof value !== "string") {
    return value;
  }

  try {
    return JSON.parse(x);
  } catch (e) {
    return value;
  }
}
