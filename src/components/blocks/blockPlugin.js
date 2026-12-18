// Plugin blocks mounted in one Alpine pass enqueue into the same microtask, so
// the editor pays one HTTP round trip per note/mode instead of one per block.
import { loadPluginBlockScripts } from '../../utils/pluginBlockScripts.js';

const pendingRenderBatches = new Map();

// How long a prefetched edit render stays usable.
const PREFETCH_MS = 30000;

function enqueueBatchRender(block, mode) {
    if (!block.noteId) return Promise.reject(new Error('Plugin block is missing its note id'));
    const key = `${block.noteId}:${mode}`;
    let batch = pendingRenderBatches.get(key);
    if (!batch) {
        batch = { noteId: block.noteId, mode, requests: new Map() };
        pendingRenderBatches.set(key, batch);
        queueMicrotask(() => flushBatch(key, batch));
    }
    return new Promise((resolve, reject) => {
        const waiters = batch.requests.get(block.id) || [];
        waiters.push({ resolve, reject, type: block.type });
        batch.requests.set(block.id, waiters);
    });
}

async function flushBatch(key, batch) {
    if (pendingRenderBatches.get(key) === batch) pendingRenderBatches.delete(key);
    try {
        const res = await fetch('/v1/plugins/block/render-batch', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                noteId: batch.noteId,
                mode: batch.mode,
                blockIds: [...batch.requests.keys()],
            }),
        });
        if (!res.ok) throw new Error(await res.text());
        const payload = await res.json();
        await Promise.all([...batch.requests].map(async ([id, waiters]) => {
            const rendered = payload.renders?.[id];
            const message = payload.errors?.[id];
            try {
                if (message) throw new Error(message);
                if (typeof rendered !== 'string') throw new Error('Plugin block render was not returned');
                // Install the handlers before publishing markup with clickable
                // controls. An operator may have replaced the taxonomy header.
                await loadPluginBlockScripts(waiters[0].type, payload.scripts?.[id]);
                for (const waiter of waiters) waiter.resolve(rendered);
            } catch (error) {
                for (const waiter of waiters) waiter.reject(error);
            }
        }));
    } catch (err) {
        for (const waiters of batch.requests.values()) {
            for (const waiter of waiters) waiter.reject(err);
        }
    }
}

export function blockPlugin(blockSource, getEditMode, getLabel = null) {
    return {
        get block() { return typeof blockSource === 'function' ? blockSource() : blockSource; },
        renderedHtml: '',
        renderError: null,
        renderLoading: false,
        _lastMode: null,
        _lastContentKey: null,
        _lastStateKey: null,
        _renderGeneration: 0,
        // The edit render fetched ahead of a click: { key, promise, html }.
        _prefetched: null,

        get editMode() {
            return getEditMode();
        },

        get label() {
            return getLabel ? getLabel() : 'plugin block';
        },

        /**
         * Fetch the edit render before the user asks for it (the block's handle or
         * Edit button was hovered or focused), so activating the block finds it ready.
         * One fetch per content and state; one that is not used within PREFETCH_MS is
         * stale and ignored.
         */
        prefetchEdit() {
            const key = this._renderKey();
            const held = this._prefetched;
            if (held && !held.failed && held.key === key && Date.now() - held.at < PREFETCH_MS) return;
            const entry = { key, at: Date.now(), html: undefined, failed: false, promise: null };
            entry.promise = enqueueBatchRender(this.block, 'edit').then((html) => { entry.html = html; return html; });
            entry.promise.catch(() => { entry.failed = true; });
            this._prefetched = entry;
        },

        _renderKey() {
            return JSON.stringify(this.block.content) + '\u0000' + JSON.stringify(this.block.state);
        },

        async loadRender() {
            const mode = this.editMode ? 'edit' : 'view';
            const contentKey = JSON.stringify(this.block.content);
            const stateKey = JSON.stringify(this.block.state);

            // Skip if nothing changed
            if (mode === this._lastMode && contentKey === this._lastContentKey && stateKey === this._lastStateKey) {
                return;
            }
            this._lastMode = mode;
            this._lastContentKey = contentKey;
            this._lastStateKey = stateKey;

            const generation = ++this._renderGeneration;
            const held = mode === 'edit' && this._prefetched && !this._prefetched.failed && this._prefetched.key === this._renderKey()
                && Date.now() - this._prefetched.at < PREFETCH_MS ? this._prefetched : null;
            this._prefetched = null;
            if (held && held.html !== undefined) {
                // Already fetched: no loading state at all.
                this.renderedHtml = held.html;
                this.renderLoading = false;
                this.renderError = null;
                return;
            }
            this.renderLoading = true;
            this.renderError = null;

            try {
                const html = await (held ? held.promise : enqueueBatchRender(this.block, mode));
                if (generation === this._renderGeneration) this.renderedHtml = html;
            } catch (err) {
                if (generation === this._renderGeneration) this.renderError = err.message;
            } finally {
                if (generation === this._renderGeneration) this.renderLoading = false;
            }
        }
    };
}
