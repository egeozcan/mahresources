import { observeSelectorField } from '../selector/selectorRegistry.ts';
import { parseFormLayout, sectionConfigOf } from './formLayout.js';

/**
 * Parses a MetaSchema string only if it describes an object schema. An entity whose schema is
 * blank, malformed, or a bare scalar falls back to free-form meta fields rather than rendering
 * an editor for something schema-form-mode cannot drive.
 */
function objectSchemaOrNull(rawSchema) {
    if (!rawSchema) return null;
    try {
        const parsed = JSON.parse(rawSchema);
        return parsed && typeof parsed === 'object' ? rawSchema : null;
    } catch {
        return null;
    }
}

/**
 * The entity meta editor on a create/edit form. It follows one category-like selector -- named
 * by `field` and resolved within this element's own form -- and swaps between the schema-driven
 * editor and free-form meta fields as that selection changes.
 *
 * The initial schema and meta arrive as data attributes on the root element so the server can
 * render an already-categorized entity without a round trip through the selector.
 */
export function schemaMetaFields({ field }) {
    return {
        currentSchema: null,
        currentMeta: {},
        // The heading the category's Section Config gives this part, '' for the usual one.
        metaTitle: '',
        metaEdited: false,
        entityType: '',
        entityId: 0,
        currentCategoryId: 0,
        _unobserveField: null,

        init() {
            const ds = this.$el?.dataset || {};
            this.currentSchema = objectSchemaOrNull(ds.initialSchema);
            this.metaTitle = parseFormLayout(ds.initialSectionConfig).title;
            this.entityType = ds.entityType || '';
            this.entityId = Number(ds.entityId) || 0;
            this.currentCategoryId = Number(ds.initialCategoryId) || 0;
            try {
                this.currentMeta = JSON.parse(ds.initialMeta || '{}');
            } catch {
                this.currentMeta = {};
            }
            this._unobserveField = observeSelectorField(this.$el, field, (change) => {
                this.applySelection(change.values);
            });
        },

        applySelection(values) {
            this.currentSchema = objectSchemaOrNull(values?.[0]?.MetaSchema);
            this.metaTitle = parseFormLayout(sectionConfigOf(values?.[0])).title;
            const nextCategoryId = Number(values?.[0]?.ID) || 0;
            if (nextCategoryId !== this.currentCategoryId) {
                this.currentCategoryId = nextCategoryId;
                this.$el?.dispatchEvent?.(
                    new CustomEvent('meta-category-changed', {
                        detail: { categoryId: nextCategoryId },
                        bubbles: false,
                    }),
                );
            }
        },

        handleMetaChange(event) {
            if (event.detail && event.detail.value !== undefined) {
                this.currentMeta = event.detail.value;
                this.metaEdited = true;
            }
        },

        destroy() {
            this._unobserveField?.();
            this._unobserveField = null;
        },
    };
}
