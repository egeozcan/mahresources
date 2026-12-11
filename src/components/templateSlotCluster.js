// One slot cluster of the template editors: a disclosure whose summary says what
// the slot holds. The server renders the first status from the saved values
// (templates/partials/form/templateSlotCluster.tpl); this keeps it current as
// the editors change, whether by typing, a preset, a copy, an import, a revision
// load or an Apply, all of which end in a template-slot-changed event.

// "Has content" means non-empty after trimming whitespace.
const has = (value) => String(value ?? '').trim() !== '';

/**
 * The status a cluster's summary shows.
 * @param {{ text?: string, css?: string, usesSummary?: boolean, cssOnly?: boolean }} slot
 * @returns {{ status: 'custom' | 'css' | 'uses-summary' | 'not-set', label: string }}
 */
export function slotStatus({ text = '', css = '', usesSummary = false, cssOnly = false } = {}) {
  if (has(text)) return { status: 'custom', label: 'Custom' };
  if (!cssOnly && has(css)) return { status: 'css', label: 'CSS only' };
  if (!cssOnly && usesSummary) return { status: 'uses-summary', label: 'Uses Summary' };
  return { status: 'not-set', label: 'Not set' };
}

/**
 * @param {{ slot: string, usesSummary?: boolean, cssOnly?: boolean }} options
 */
export function templateSlotCluster({ slot, usesSummary = false, cssOnly = false }) {
  return {
    status: '',
    label: '',
    // Declared: a nested x-data writing an undeclared property would reach the outermost scope.
    /** @type {HTMLElement|null} */
    _root: null,

    init() {
      // $el in init is this component's element; in a handler it is the caller.
      this._root = this.$el;
      this.refresh();
      // The server opens the nested CSS disclosure for any non-empty saved value, whitespace included; the pill (above) treats that as empty, so the disclosure follows it.
      if (!cssOnly && !has(this._value(`${slot}CSS`))) {
        const nested = this._root?.querySelector('details[data-slot-css]');
        if (nested) /** @type {HTMLDetailsElement} */ (nested).open = false;
      }
    },

    _value(name) {
      const input = this._root?.querySelector(`input[name="${name}"]`);
      return input ? /** @type {HTMLInputElement} */ (input).value : '';
    },

    refresh() {
      const next = slotStatus({ text: this._value(slot), css: cssOnly ? '' : this._value(`${slot}CSS`), usesSummary, cssOnly });
      this.status = next.status;
      this.label = next.label;
    },

    // The cluster's Format button sits in the toolbar, outside the editor's own
    // component, so it asks that component to format.
    formatSlot() {
      const input = this._root?.querySelector(`input[name="${slot}"]`);
      const host = input?.closest('[x-data]');
      const data = host && window.Alpine?.$data(host);
      if (data && typeof data.formatContent === 'function') data.formatContent();
    },

    // A change from the editors. Typing in an editor opens its own cluster (the
    // @input listener on the element); content that lands in a closed CSS
    // disclosure opens it, since hidden changes are the thing to avoid.
    changed(event) {
      this.refresh();
      const name = event?.detail?.name;
      if (!cssOnly && name === `${slot}CSS` && has(event.detail.value)) {
        const nested = this._root?.querySelector('details[data-slot-css]');
        if (nested) /** @type {HTMLDetailsElement} */ (nested).open = true;
      }
    },
  };
}

/**
 * Expand all and Collapse all, and the one status line that says what they did.
 */
export function templateSlotGroups() {
  return {
    status: '',
    _timer: null,
    /** @type {HTMLElement|null} */
    _root: null,

    init() {
      this._root = this.$el;
    },

    _clusters() {
      return /** @type {HTMLDetailsElement[]} */ (Array.from((this._root || document).querySelectorAll('details[data-template-cluster]')));
    },

    // Cleared first, so pressing the same button twice announces twice.
    _say(text) {
      this.status = '';
      if (this._timer) clearTimeout(this._timer);
      this._timer = setTimeout(() => { this.status = text; }, 50);
    },

    expandAll() {
      const all = this._clusters();
      all.forEach((el) => { el.open = true; });
      this._say(`Opened all ${all.length} slots`);
    },

    collapseAll() {
      this._clusters().forEach((el) => { el.open = false; });
      this._say('Closed all slots');
    },

    destroy() {
      if (this._timer) clearTimeout(this._timer);
    },
  };
}
