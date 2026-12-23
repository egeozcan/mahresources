import { abortableFetch } from '../index.js';
import { selectorRegistry } from '../selector/selectorRegistry.ts';

/**
 * The guide above a create or edit form (CustomFormGuide). The server renders it for the
 * category the page opens with; this follows the form's category selector and loads the guide
 * of a newly chosen one.
 *
 * It sits outside the form, so that a control in a guide cannot submit it, and therefore names
 * the form by id instead of looking for the closest one.
 */
export function formGuide({ type, field }) {
    return {
        _unobserve: null,
        _abort: null,

        init() {
            const form = document.getElementById('entity-form');
            if (!form) return;
            this._unobserve = selectorRegistry.observe(form, field, ({ values }) => {
                this.show(values[0]);
            });
        },

        async show(carrier) {
            this._abort?.();
            this._abort = null;
            // At once: the guide of a category that is no longer chosen must not stay up while
            // the next one loads. Its <style> is inside, so its rules go with it.
            this.replace('');
            // A newer server always sends the field, so an empty one means there is no guide.
            if (!carrier?.ID || carrier.CustomFormGuide === '') return;

            const { abort, ready } = abortableFetch(
                `/formGuide?type=${type}&id=${encodeURIComponent(carrier.ID)}`,
            );
            this._abort = abort;
            let html = '';
            try {
                const response = await ready;
                if (response.ok) html = (await response.text()).trim();
            } catch {
                // An aborted or failed load leaves the guide hidden; the form works without it.
            }
            if (this._abort !== abort) return;
            this._abort = null;
            if (!html) return;
            this.replace(html);
            window.mahAnnounce?.(`Guide for ${carrier.Name} shown above the form`);
        },

        // The selector can be far below the guide. Browsers with scroll anchoring keep it where
        // it is by themselves; the others get the height difference added to the scroll.
        replace(html) {
            const root = this.$root;
            const before = root.offsetHeight;
            const scrolledPast = root.getBoundingClientRect().top < 0;
            root.innerHTML = html;
            root.hidden = !html;
            if (scrolledPast && !window.CSS?.supports?.('overflow-anchor', 'auto')) {
                window.scrollBy(0, root.offsetHeight - before);
            }
        },

        destroy() {
            this._unobserve?.();
            this._abort?.();
            this._unobserve = null;
            this._abort = null;
        },
    };
}
