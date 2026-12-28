import { LitElement, html, css, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { live } from 'lit/directives/live.js';
import { sharedStyles } from '../styles';
import type { SchemaNode } from '../schema-tree-model';
import { isLabeledEnum, safeColor, inputText, typeChoice } from '../schema-core';
import { loadMetaEditors, type PluginMetaEditorDescriptor } from '../meta-editor-registry';
import type { EnumEntry } from './node-editors/enum-editor';

// Import all node editors (registers them as custom elements)
import './node-editors/string-editor';
import './node-editors/number-editor';
import './node-editors/boolean-editor';
import './node-editors/object-editor';
import './node-editors/array-editor';
import './node-editors/enum-editor';
import './node-editors/composition-editor';
import './node-editors/conditional-editor';
import './node-editors/ref-editor';

@customElement('schema-detail-panel')
export class SchemaDetailPanel extends LitElement {
  static override styles = [
    sharedStyles,
    css`
      :host { display: block; padding: 20px; overflow-y: auto; height: 100%; }
      .header { margin-bottom: 16px; }
      .header h3 { margin: 0; font-size: 16px; }
      .grid { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; margin-bottom: 16px; }
      .grid-full { grid-column: span 2; }
      .flags {
        display: flex; flex-wrap: wrap; gap: 16px; padding: 12px;
        background: #f9fafb; border-radius: 6px; margin-bottom: 16px;
      }
      .flags label { display: flex; align-items: center; gap: 6px; font-size: 12px; color: #374151; font-weight: normal; }
      .concrete-hint { font-size: 11px; color: #6b7280; margin-left: 2px; }
      .concrete-disabled { opacity: 0.6; cursor: not-allowed; }
      .type-section { border: 1px solid #e5e7eb; border-radius: 6px; padding: 16px; margin-bottom: 16px; }
      .type-section h4 { margin: 0 0 12px; font-size: 13px; font-weight: 600; }
      .actions {
        display: flex; gap: 8px; padding-top: 12px;
        border-top: 1px solid #e5e7eb;
      }
    `,
  ];

  @property({ type: Object }) node: SchemaNode | null = null;
  @property({ type: Array }) breadcrumb: string[] = [];
  @property({ type: Array }) defsNames: string[] = [];
  @property({ type: String }) defsPrefix = '$defs';
  @property({ type: Boolean }) isRoot = false;
  @property({ type: Boolean }) inheritedConcrete = false;
  @property({ type: Boolean }) insideCombinator = false;

  @state() private _pluginEditors: PluginMetaEditorDescriptor[] = [];

  override connectedCallback() {
    super.connectedCallback();
    void loadMetaEditors().then((editors) => {
      if (this.isConnected) {
        this._pluginEditors = editors;
      }
    });
  }

  private _renderEditorOverrideField() {
    if (!this.node || this.isRoot || this.node.isDefsFolder) return nothing;
    const raw = this.node.schema?.['x-editor'];
    const rawStr = typeof raw === 'string' ? raw.trim() : '';
    const isOptOut = rawStr === 'raw' || rawStr === 'none' || rawStr === 'default';
    const current = isOptOut ? 'raw' : rawStr;
    const known = new Set(['', 'raw', ...this._pluginEditors.map((e) => e.type)]);
    const hasUnknown = current !== '' && !known.has(current);

    return html`
      <div class="grid-full">
        <label for="prop-x-editor">Editor (x-editor)</label>
        <select
          id="prop-x-editor"
          .value=${live(current)}
          @change=${(e: Event) => {
            const val = (e.target as HTMLSelectElement).value;
            this._dispatchChange('x-editor', val === '' ? undefined : val);
          }}
        >
          <option value="" ?selected=${current === ''}>(Auto-match)</option>
          <option value="raw" ?selected=${current === 'raw'}>Default / Raw (disable auto)</option>
          ${this._pluginEditors.map(
            (ed) => html`<option value=${ed.type} ?selected=${current === ed.type}>${ed.label} (${ed.type})</option>`,
          )}
          ${hasUnknown
            ? html`<option value=${current} ?selected=${true}>${current} (unavailable)</option>`
            : nothing}
        </select>
      </div>
    `;
  }
  @property({ type: Number }) revision = 0;

  private _dispatchChange(field: string, value: any) {
    this.dispatchEvent(new CustomEvent('node-change', {
      detail: { field, value },
      bubbles: true,
      composed: true,
    }));
  }

  private _dispatchDelete() {
    this.dispatchEvent(new CustomEvent('node-delete', { bubbles: true, composed: true }));
  }

  private _dispatchDuplicate() {
    this.dispatchEvent(new CustomEvent('node-duplicate', { bubbles: true, composed: true }));
  }

  private _renderActions() {
    if (this.isRoot) return nothing;
    return html`
      <div class="actions">
        <button class="btn btn-danger" @click=${this._dispatchDelete}>Delete Property</button>
        <button class="btn" @click=${this._dispatchDuplicate}>Duplicate</button>
      </div>
    `;
  }

  /**
   * Shared header + metadata fields rendered for ALL node types: regular
   * properties, $ref nodes, composition nodes, and conditional nodes.
   *
   * Includes: breadcrumb, property name input, title, description, and
   * the required checkbox (when not root).
   */
  private _renderCommonFields() {
    if (!this.node) return nothing;
    const node = this.node;
    const schema = node.schema;

    return html`
      <div class="header">
        <div class="breadcrumb">${this.breadcrumb.slice(0, -1).join(' → ')}${this.breadcrumb.length > 1 ? ' → ' : ''}<span class="current">${this.breadcrumb.at(-1) || 'root'}</span></div>
        <h3>${this.isRoot ? 'Root Schema' : `Property: ${node.name}`}</h3>
      </div>

      <div class="grid">
        ${!this.isRoot ? html`
          <div>
            <label for="prop-name">Property Name</label>
            <input id="prop-name" .value=${node.name} @change=${(e: Event) => this._dispatchChange('name', (e.target as HTMLInputElement).value)}>
          </div>
        ` : ''}
        <div>
          <label for="prop-title">Title</label>
          <input id="prop-title" .value=${inputText(schema.title)} @change=${(e: Event) => this._dispatchChange('title', (e.target as HTMLInputElement).value)}>
        </div>
        <div>
          <label for="prop-desc">Description</label>
          <input id="prop-desc" .value=${inputText(schema.description)} @change=${(e: Event) => this._dispatchChange('description', (e.target as HTMLInputElement).value)}>
        </div>
        ${this._renderEditorOverrideField()}
      </div>

      <div class="flags">
        ${!this.isRoot ? html`
          <label><input type="checkbox" ?checked=${node.required} @change=${(e: Event) => this._dispatchChange('required', (e.target as HTMLInputElement).checked)}> Required</label>
        ` : ''}
        <label><input type="checkbox" ?checked=${schema.readOnly} @change=${(e: Event) => this._dispatchChange('readOnly', (e.target as HTMLInputElement).checked)}> Read Only</label>
        <label><input type="checkbox" ?checked=${schema.writeOnly} @change=${(e: Event) => this._dispatchChange('writeOnly', (e.target as HTMLInputElement).checked)}> Write Only</label>
        ${this._renderConcreteFlag()}
      </div>
    `;
  }

  private _renderTypeEditor() {
    if (!this.node) return nothing;
    const schema = this.node.schema;

    // Labeled enum: oneOf with const+title entries
    if (isLabeledEnum(schema)) {
      const entries: EnumEntry[] = (schema.oneOf as any[]).map((e: any) => ({
        value: e.const,
        label: inputText(e.title),
        ...(safeColor(e['x-color']) ? { color: e['x-color'] } : {}),
      }));
      return html`<schema-enum-editor
        .entries=${entries}
        .labeled=${true}
        .valueType=${this.node.type}
        @enum-change=${(e: CustomEvent) => {
          if (e.detail.labeled) {
            this._dispatchChange('labeledEnum', e.detail.entries);
          } else {
            this._dispatchChange('enum', e.detail.values);
          }
        }}
      ></schema-enum-editor>`;
    }

    // Plain enum editor (any type can have enum)
    if (schema.enum) {
      return html`<schema-enum-editor
        .values=${schema.enum}
        .valueType=${this.node.type}
        @enum-change=${(e: CustomEvent) => {
          if (e.detail.labeled) {
            this._dispatchChange('labeledEnum', e.detail.entries);
          } else {
            this._dispatchChange('enum', e.detail.values);
          }
        }}
      ></schema-enum-editor>`;
    }

    switch (this.node.type) {
      case 'string':
        return html`<schema-string-editor .schema=${schema} @constraint-change=${(e: CustomEvent) => this._dispatchChange(e.detail.field, e.detail.value)}></schema-string-editor>`;
      case 'number':
      case 'integer':
        return html`<schema-number-editor .schema=${schema} .integerOnly=${this.node.type === 'integer'} @constraint-change=${(e: CustomEvent) => this._dispatchChange(e.detail.field, e.detail.value)}></schema-number-editor>`;
      case 'boolean':
        return html`<schema-boolean-editor .schema=${schema} @constraint-change=${(e: CustomEvent) => this._dispatchChange(e.detail.field, e.detail.value)}></schema-boolean-editor>`;
      case 'object':
        return html`<schema-object-editor .schema=${schema} @constraint-change=${(e: CustomEvent) => this._dispatchChange(e.detail.field, e.detail.value)}></schema-object-editor>`;
      case 'array':
        return html`<schema-array-editor .schema=${schema} @constraint-change=${(e: CustomEvent) => this._dispatchChange(e.detail.field, e.detail.value)}></schema-array-editor>`;
      default:
        return nothing;
    }
  }

  override render() {
    if (!this.node) {
      return html`<div style="display:flex;align-items:center;justify-content:center;height:100%;color:#9ca3af;">Select a node from the tree</div>`;
    }

    const node = this.node;
    const schema = node.schema;

    // $ref nodes get a special editor
    if (node.ref) {
      return html`
        ${this._renderCommonFields()}
        <schema-ref-editor .ref=${node.ref} .defsNames=${this.defsNames} .defsPrefix=${this.defsPrefix} @ref-change=${(e: CustomEvent) => this._dispatchChange('$ref', e.detail.ref)}></schema-ref-editor>
        ${this._renderActions()}
      `;
    }

    // Composition nodes
    if (node.compositionKeyword) {
      return html`
        ${this._renderCommonFields()}
        <schema-composition-editor .keyword=${node.compositionKeyword} .variants=${node.variants || []}></schema-composition-editor>
        ${this._renderActions()}
      `;
    }

    // Conditional nodes
    if (schema.if) {
      return html`
        ${this._renderCommonFields()}
        <schema-conditional-editor .schema=${schema}></schema-conditional-editor>
        ${this._renderActions()}
      `;
    }

    const allTypes = ['string', 'integer', 'number', 'boolean', 'object', 'array', 'null'];

    return html`
      <div class="header">
        <div class="breadcrumb">${this.breadcrumb.slice(0, -1).join(' → ')}${this.breadcrumb.length > 1 ? ' → ' : ''}<span class="current">${this.breadcrumb.at(-1) || 'root'}</span></div>
        <h3>${this.isRoot ? 'Root Schema' : `Property: ${node.name}`}</h3>
      </div>

      <div class="grid">
        ${!this.isRoot ? html`
          <div>
            <label for="prop-name">Property Name</label>
            <input id="prop-name" .value=${node.name} @change=${(e: Event) => this._dispatchChange('name', (e.target as HTMLInputElement).value)}>
          </div>
        ` : ''}
        <div>
          <label for="prop-type">Type</label>
          <select id="prop-type" .value=${typeChoice(node.type)} @change=${(e: Event) => this._dispatchChange('type', (e.target as HTMLSelectElement).value)}>
            ${allTypes.map(t => html`<option .value=${t} ?selected=${t === node.type}>${t}</option>`)}
          </select>
        </div>
        <div>
          <label for="prop-title">Title</label>
          <input id="prop-title" .value=${inputText(schema.title)} @change=${(e: Event) => this._dispatchChange('title', (e.target as HTMLInputElement).value)}>
        </div>
        <div>
          <label for="prop-desc">Description</label>
          <input id="prop-desc" .value=${inputText(schema.description)} @change=${(e: Event) => this._dispatchChange('description', (e.target as HTMLInputElement).value)}>
        </div>
        ${this._renderEditorOverrideField()}
      </div>

      <div class="flags">
        ${!this.isRoot ? html`
          <label><input type="checkbox" ?checked=${node.required} @change=${(e: Event) => this._dispatchChange('required', (e.target as HTMLInputElement).checked)}> Required</label>
        ` : ''}
        <label><input type="checkbox" ?checked=${schema.readOnly} @change=${(e: Event) => this._dispatchChange('readOnly', (e.target as HTMLInputElement).checked)}> Read Only</label>
        <label><input type="checkbox" ?checked=${schema.writeOnly} @change=${(e: Event) => this._dispatchChange('writeOnly', (e.target as HTMLInputElement).checked)}> Write Only</label>
        ${!this.isRoot && node.type !== 'null' ? html`
          <label><input type="checkbox" ?checked=${Array.isArray(node.schema.type) && node.schema.type.includes('null')} @change=${(e: Event) => this._dispatchChange('nullable', (e.target as HTMLInputElement).checked)}> Nullable</label>
        ` : ''}
        ${this._renderConcreteFlag()}
      </div>

      ${this._renderTypeEditor()}

      ${this._renderActions()}
    `;
  }

  private _renderConcreteFlag() {
    if (!this.node || this.node.isDefsFolder) return nothing;
    const schema = this.node.schema || {};
    const own = schema['x-concrete'];
    const isEffective = own === true || (this.inheritedConcrete && own !== false);
    const unsupported = this.insideCombinator;

    if (unsupported) {
      return html`
        <label class="concrete-disabled">
          <input
            type="checkbox"
            aria-disabled="true"
            aria-describedby="concrete-unsupported-hint"
            .checked=${isEffective}
            @click=${(e: Event) => e.preventDefault()}
            @keydown=${(e: KeyboardEvent) => { if (e.key === ' ') e.preventDefault(); }}
          >
          Concrete (enforce on writes)
          <span id="concrete-unsupported-hint" class="concrete-hint">(set on the enclosing property instead)</span>
        </label>
      `;
    }

    const onToggle = (e: Event) => {
      const checked = (e.target as HTMLInputElement).checked;
      if (this.inheritedConcrete) {
        this._dispatchChange('x-concrete', checked ? undefined : false);
      } else {
        this._dispatchChange('x-concrete', checked ? true : undefined);
      }
    };

    const hint = this.inheritedConcrete && own === undefined
      ? '(inherited)'
      : this.inheritedConcrete && own === false
      ? '(advisory override)'
      : '';

    return html`
      <label>
        <input
          type="checkbox"
          data-testid="concrete-checkbox"
          .checked=${isEffective}
          @change=${onToggle}
        >
        Concrete (enforce on writes)
        ${hint ? html`<span class="concrete-hint">${hint}</span>` : nothing}
      </label>
    `;
  }
}
