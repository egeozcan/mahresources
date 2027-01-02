// The date picker of the calendar view (templates/partials/calendar.tpl): the
// entity's own dates, the metadata keys the server offers, and any other key by
// name. `value` is what the form sends as calendarDate.
export default function calendarDate({ date, keysUrl }) {
    return {
        choice: date,
        key: '',
        keys: [],

        get other() {
            return this.choice === 'other';
        },

        get value() {
            return this.other ? `meta.${this.key.trim()}` : this.choice;
        },

        init() {
            // The key list scans the whole table, so only a reader who asks for
            // another key pays for it.
            this.$watch('choice', () => {
                if (this.other && !this._asked) this.loadKeys();
            });
        },

        async loadKeys() {
            this._asked = true;
            try {
                const response = await fetch(keysUrl);
                if (!response.ok) return;
                const keys = await response.json();
                this.keys = (Array.isArray(keys) ? keys : []).map((k) => k?.key || k?.Key || '').filter(Boolean);
            } catch {
                // Without the list the key can still be typed.
            }
        },
    };
}
