import { abortableFetch } from '../index.js';
import { selectorRegistry } from '../selector/selectorRegistry.ts';

/**
 * The guide above a create or edit form (CustomFormGuide). The server renders it for the
 * category the page opens with; this follows the form's category selector and loads the guide
 * of a newly chosen one.
 *
 * It sits outside the form, so that a control in a guide cannot submit it, and therefore names
 * the form by id instead of looking for the closest one. A guide with Alpine attributes of its
 * own reads this scope, hence the underscores.
 */
export function formGuide({ type, field }) {
    return {
        _unobserve: null,
        _abort: null,
        _form: null,

        init() {
            const form = document.getElementById('entity-form');
            if (!form) return;
            this._form = form;
            this._unobserve = selectorRegistry.observe(form, field, ({ values }) => {
                this._show(values[0]);
            });
        },

        async _show(carrier) {
            this._abort?.();
            this._abort = null;
            // At once: the guide of a category that is no longer chosen must not stay up while
            // the next one loads. Its <style> is inside, so its rules go with it.
            this._replace('');
            this._link('');
            // A newer server always sends the field, so an empty one means there is no guide.
            if (!carrier?.ID || carrier.CustomFormGuide === '') return;

            const { abort, ready } = abortableFetch(
                `/formGuide?type=${type}&id=${encodeURIComponent(carrier.ID)}`,
            );
            this._abort = abort;
            let html = '';
            try {
                const response = await ready;
                // A redirect is the login page of an expired session.
                if (response.ok && !response.redirected) html = (await response.text()).trim();
            } catch {
                // An aborted or failed load leaves the guide hidden; the form works without it.
            }
            if (this._abort !== abort) return;
            this._abort = null;
            if (!html) return;
            this._replace(html);
            this._link(carrier.Name);
            window.mahAnnounce?.(`Guide for ${carrier.Name} shown above the form`);
        },

        // Beside a selector that is far below the guide: a link that says there is one.
        _link(name) {
            const cue = this._form?.querySelector('[data-form-guide-link]');
            if (!cue) return;
            cue.querySelector('span').textContent = name;
            cue.hidden = !name;
        },

        // The selector can be far below the guide. Once the reader has scrolled past the top of the
        // guide, or of the form where there is no guide, the scroll moves by as much as the form
        // does, so the selector stays where it is. With that top in view the guide opens in view.
        // The browser's own scroll anchoring does not do this reliably on these pages; it is off
        // meanwhile so that the two cannot both correct. The form is measured, not the guide,
        // because a hidden element has no position.
        _replace(html) {
            const root = this.$root;
            const top = () => this._form?.getBoundingClientRect().top ?? 0;
            const before = top();
            const scrolledPast = (root.hidden ? before : root.getBoundingClientRect().top) < 0;
            const page = document.documentElement;
            const anchoring = page.style.overflowAnchor;
            page.style.overflowAnchor = 'none';
            root.innerHTML = html;
            root.hidden = !html;
            const moved = top() - before;
            if (scrolledPast && moved) window.scrollBy({ top: moved, behavior: 'instant' });
            page.style.overflowAnchor = anchoring;
        },

        destroy() {
            this._unobserve?.();
            this._abort?.();
            this._unobserve = null;
            this._abort = null;
        },
    };
}
