const FILTER_MISMATCH = 'Every selected item must meet this action’s requirements.';

export function bulkAction(action) {
    return {
        action,
        unavailableReason() {
            const selection = this.$selection;
            const count = selection.selectedIds.size;
            if (action.Min === action.Max && action.Min > 0 && count !== action.Min) return `Select exactly ${action.Min} ${action.Min === 1 ? 'item' : 'items'} to ${action.Label.toLowerCase()}.`;
            if (count < (action.Min || 1)) return action.Min > 1 ? `Select at least ${action.Min} items.` : 'Select at least one item.';
            if (action.Max > 0 && count > action.Max) return `Select at most ${action.Max} ${action.Max === 1 ? 'item' : 'items'}.`;
            // A Version Comparison of more than two is only for images (CONTEXT.md).
            // Keyed on the ID: the Component reaches the browser as a template path.
            if (action.ID === 'compare' && action.Entities?.includes('resource') && count > 2) {
                const entities = selection.selectedEntities();
                if (entities.length !== count) return 'Selection details are unavailable.';
                if (!entities.every(entity => isComparableImage(entity.ContentType))) return 'Only images can be compared more than two at a time.';
            }
            const filters = action.Filters;
            if (!filters) return '';
            const entities = selection.selectedEntities();
            if (entities.length !== count && Object.values(filters).some(v => v?.length)) return 'Selection details are unavailable.';
            if (entities.some(entity => !matchesActionFilters(entity, filters))) return FILTER_MISMATCH;
            return '';
        },
        // A filter mismatch says the action does not fit what is selected, and
        // every filtered action says it: one non-task note put five identical
        // lines under the bar, one per project-management action. That reason
        // is the disabled button's tooltip and description, not a caption.
        reasonIsQuiet() {
            return this.unavailableReason() === FILTER_MISMATCH;
        },
        compare(entity) {
            if (this.unavailableReason()) return;
            // Selection order: the first selected is slot 1, the comparison's Base
            const prefix = entity === 'resource' ? 'r' : 'g';
            const params = [...this.$selection.selectedIds].map((id, i) => `${prefix}${i + 1}=${id}`);
            window.location.href = `/${entity}/compare?${params.join('&')}`;
        },
        runPlugin() {
            if (this.unavailableReason()) return;
            const plugin = action.Plugin;
            this.$dispatch('plugin-action-open', {
                ...plugin, plugin: plugin.plugin_name, action: plugin.id,
                entityType: plugin.entity, entityIds: [...this.$selection.selectedIds],
                selection: this.$selection,
            });
        },
    };
}

const MIME_TOKEN = "[!#$%&'*+\\-.^_`|~0-9A-Za-z]+";
const MIME_TOKEN_RE = new RegExp(`^${MIME_TOKEN}$`);
// A quoted value may not hold a line break: Go refuses one there
const MIME_PARAM_RE = new RegExp(`^\\s*;\\s*(${MIME_TOKEN})\\s*=\\s*("(?:[^"\\\\\\r\\n]|\\\\[^\\r\\n])*"|${MIME_TOKEN})`);

/**
 * Whether the compare page would show this content type as an image: the
 * browser's copy of contentCategoryFor (compare_template_context.go), which
 * parses with Go's mime.ParseMediaType and refuses what it cannot read.
 * comparableImageCases.json is checked against both.
 */
export function isComparableImage(contentType) {
    if (typeof contentType !== 'string') return false;
    const semi = contentType.indexOf(';');
    const base = (semi < 0 ? contentType : contentType.slice(0, semi)).trim().toLowerCase();
    const parts = base.split('/');
    if (parts.length !== 2 || !MIME_TOKEN_RE.test(parts[0]) || !MIME_TOKEN_RE.test(parts[1])) return false;
    if (semi >= 0) {
        // A parameter may repeat with the same value; a different value is refused
        const seen = new Map();
        let rest = contentType.slice(semi);
        while (rest.trim() !== '' && rest.trim() !== ';') {
            const m = MIME_PARAM_RE.exec(rest);
            if (!m) return false;
            const key = m[1].toLowerCase();
            // Compared decoded, as Go does: x and "x" are the same value
            const value = m[2].startsWith('"') ? m[2].slice(1, -1).replace(/\\(.)/g, '$1') : m[2];
            if (seen.has(key) && seen.get(key) !== value) return false;
            seen.set(key, value);
            rest = rest.slice(m[0].length);
        }
    }
    return parts[0] === 'image' && parts[1] !== 'svg+xml';
}

export function matchesActionFilters(entity, filters) {
    if (filters.category_ids?.length && !filters.category_ids.includes(entity.resourceCategoryId ?? entity.ResourceCategoryId ?? entity.CategoryId)) return false;
    if (filters.note_type_ids?.length && !filters.note_type_ids.includes(entity.NoteTypeId)) return false;
    if (filters.content_types?.length && (!entity.ContentType || !filters.content_types.includes(entity.ContentType))) return false;
    return true;
}
