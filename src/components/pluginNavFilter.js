/**
 * Filter for the Plugins navigation panel (desktop dropdown and mobile panel).
 *
 * Every link's searchable text (page title plus plugin label) is rendered by the
 * server into a data-filter-text attribute, so no plugin-supplied string ever
 * passes through an Alpine expression. Without JavaScript the attributes are
 * inert and every link shows.
 */
const ANNOUNCE_DELAY_MS = 250;

export function pluginNavFilter() {
  return {
    query: '',
    announcement: '',
    _timer: null,

    init() {
      this.$watch('query', () => {
        clearTimeout(this._timer);
        this._timer = setTimeout(() => {
          const n = this.shownCount();
          this.announcement = n === 0 ? 'No pages match' : `${n} ${n === 1 ? 'page' : 'pages'} shown`;
        }, ANNOUNCE_DELAY_MS);
      });
    },

    needle() {
      return this.query.trim().toLowerCase();
    },

    matches(el) {
      const needle = this.needle();
      if (!needle) return true;
      return (el.getAttribute('data-filter-text') || '').toLowerCase().includes(needle);
    },

    groupVisible(el) {
      const needle = this.needle();
      if (!needle) return true;
      return Array.from(el.querySelectorAll('[data-filter-text]')).some((li) => this.matches(li));
    },

    shownCount() {
      return Array.from(this.$root.querySelectorAll('[data-filter-text]')).filter((li) => this.matches(li)).length;
    },

    focusFirst() {
      const li = Array.from(this.$root.querySelectorAll('[data-filter-text]')).find((el) => this.matches(el));
      const link = li && li.querySelector('a');
      if (link) link.focus();
    },
  };
}
