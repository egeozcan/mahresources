// The review window of a plugin's AI request: the host's dialog around the review frame
// (docs/plans/2026-12-30-plugin-agent.md, "The review window" and "After Send").
//
// The frame is a sandboxed document the server renders. It shows what would be sent and holds
// the only Send button; this side cannot read it, press it or put words into it. It tells the
// frame two codes (`sending`, `stopped`), hears a handful of messages from it, and carries the
// one-time token of a press to the send route. Everything that must be there when the frame is
// not (the network is gone, the session ended, the server answered something else) is said by
// this side, in a line of its own above the frame, with a Cancel button.
//
// Nothing is held open while the provider works: the page asks `state` every two seconds, and
// a question that got no answer is asked again. Each of send, state, stop and finish may be
// repeated without harm (the server answers a repeated token with the state as it is), so one
// loop does for all of them.
import { restoreFocus } from '../../utils/focus.js';

const SILENT_MS = 2000;
const POLL_MS = 2000;
const MAX_PAUSE_MS = 30000;
const ANSWER_MS = 15000;
// `done` may take 30 s on the server.
const FINISH_MS = 45000;

const PREPARING = 'Preparing…';
const LOADING = 'Loading…';
const NO_CONNECTION = 'No connection. Trying again…';
const BUSY = 'The server is busy. Trying again…';
const SIGNED_OUT = 'You have been signed out. Sign in and start again.';
const NOT_ALLOWED = 'Your account may not do this. If you have signed in again since, reload the page.';
const ANSWERED = 'The answer is there. One moment…';
const OLD_BROWSER = 'This browser is too old for this.';

/** Refusals of `prepare` that may be over in a moment. */
const PASSING = new Set(['busy', 'limit', 'author']);

const cannotBeShown = (status) => `This cannot be shown (${status}).`;

/** What is wrong with an answer: a sentence, and whether asking again can help. Null when nothing is. */
function trouble({ status, data }) {
    if (status === 0) return { text: NO_CONNECTION, again: true };
    if (status === 503) return { text: BUSY, again: true };
    if (status >= 200 && status < 300 && data) return null;
    if (status === 401) return { text: SIGNED_OUT };
    // The server saw no `Sec-Fetch-*` headers. On a secure page that is the browser's age (Safari before 16.4).
    if (data?.code === 'plain_http' && window.isSecureContext) return { text: OLD_BROWSER };
    if (data?.code && data.error) return { text: data.error };
    if (status === 403) return { text: NOT_ALLOWED };
    return { text: cannotBeShown(status) };
}

function buildDialog() {
    const dialog = document.createElement('dialog');
    dialog.className = 'agent-window';
    dialog.setAttribute('aria-modal', 'true');
    dialog.setAttribute('aria-labelledby', 'agent-window-title');
    dialog.setAttribute('aria-describedby', 'agent-window-status');
    // The tabindex on the panel keeps a click on its text from sending focus to <body>, where
    // Escape would reach the page instead of this window.
    dialog.innerHTML = `
        <div class="agent-window-panel" tabindex="-1">
            <h2 id="agent-window-title" class="agent-window-title" tabindex="-1">Ask an AI</h2>
            <p id="agent-window-status" class="agent-window-status" role="status"></p>
            <div class="agent-window-actions">
                <button type="button" class="agent-window-button" data-agent-retry hidden>Try again</button>
                <button type="button" class="agent-window-button" data-agent-cancel>Cancel</button>
            </div>
        </div>`;
    return dialog;
}

class AgentWindow {
    // 'preparing' (the request is uploaded) → 'loading' (the frame) → 'review' (the person
    // reads) → 'sending' → 'finishing' (the plugin's `done`) → closed; 'ended' when only
    // Close is left.
    phase = 'preparing';
    outcome = { status: 'cancelled' };
    id = '';
    // The token of a press that the server has not confirmed yet.
    token = '';
    stopping = false;
    pause = POLL_MS;
    // The question to repeat at once when the connection or the page comes back.
    again = null;

    constructor({ plugin, body, opener, mount, objection, resolve }) {
        this.base = new URL(`/v1/plugins/${encodeURIComponent(plugin)}/agent/`, window.location.href).href;
        this.body = body;
        this.opener = opener;
        this.objection = objection;
        this.resolve = resolve;

        const dialog = this.dialog = buildDialog();
        this.panel = dialog.querySelector('.agent-window-panel');
        this.title = dialog.querySelector('.agent-window-title');
        this.status = dialog.querySelector('.agent-window-status');
        this.retryButton = dialog.querySelector('[data-agent-retry]');
        this.cancelButton = dialog.querySelector('[data-agent-cancel]');
        this.listen();
        mount.append(dialog);
        dialog.showModal();
        this.title.focus();
        void this.prepare();
    }

    listen() {
        const { signal } = this.listeners = new AbortController();
        const { dialog } = this;
        this.cancelButton.addEventListener('click', () => this.cancel());
        this.retryButton.addEventListener('click', () => this.retry?.());
        // Android's Back arrives as `cancel`, and so does Escape where it was not pressed on
        // one of our own elements.
        dialog.addEventListener('cancel', (event) => { event.preventDefault(); this.escape(); });
        // The browser may close a dialog without asking when it was asked twice in a row.
        dialog.addEventListener('close', () => {
            if (this.closed) return;
            if (this.phase === 'sending' || this.phase === 'finishing') dialog.showModal();
            this.escape();
        });
        // Shortcuts of the page, and the Escape of a dialog this one stands in, are not for
        // keys pressed here.
        dialog.addEventListener('keydown', (event) => {
            event.stopPropagation();
            if (event.key !== 'Escape') return;
            event.preventDefault();
            this.escape();
        });
        dialog.addEventListener('keyup', (event) => event.stopPropagation());
        // A press beside the window must not take the focus out of it.
        dialog.addEventListener('mousedown', (event) => { if (event.target === dialog) event.preventDefault(); });

        const wake = () => { if (document.visibilityState !== 'hidden') this.again?.(); };
        window.addEventListener('message', (event) => this.hear(event), { signal });
        window.addEventListener('online', wake, { signal });
        window.addEventListener('pageshow', wake, { signal });
        document.addEventListener('visibilitychange', wake, { signal });
        window.addEventListener('pagehide', (event) => {
            // A page the browser may bring back finds its request again, stopped; one that is
            // gone for good needs it no more.
            if (!event.persisted) this.tell('discard');
            else if (this.phase === 'sending') this.tell('stop');
        }, { signal });
    }

    // Requests

    /**
     * One question to the server, answered as {status, data}; status 0 when no answer came.
     * Asking replaces the question before it, whose caller gets null and must do nothing.
     */
    async ask(method, path, { body, timeout = ANSWER_MS } = {}) {
        this.question?.abort();
        const question = this.question = new AbortController();
        const timer = timeout && setTimeout(() => question.abort(), timeout);
        const init = { method, signal: question.signal, headers: { Accept: 'application/json' } };
        if (body instanceof FormData) init.body = body;
        else if (body) {
            init.body = JSON.stringify(body);
            init.headers['Content-Type'] = 'application/json';
        }
        const answer = { status: 0, data: null };
        try {
            const response = await fetch(this.base + path, init);
            answer.data = response.status === 204 ? {} : await response.json().catch(() => null);
            answer.status = response.status;
        } catch { /* no answer: status 0 */ }
        clearTimeout(timer);
        if (this.question !== question) return null;
        this.question = null;
        if (answer.data?.code === 'expired') this.outcome = { status: 'expired' };
        return answer;
    }

    askState() {
        return this.ask('GET', `state?id=${encodeURIComponent(this.id)}`);
    }

    /** Says something the server need not answer, in a request that outlives the page. */
    tell(path) {
        if (!this.id) return;
        fetch(this.base + path, {
            method: 'POST',
            keepalive: true,
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ id: this.id }),
        }).catch(() => {});
    }

    later(delay, step) {
        clearTimeout(this.timer);
        this.timer = setTimeout(step, delay);
    }

    /** Asks again after a pause that grows with every answer that did not come. */
    askAgain(step) {
        this.later(this.pause, step);
        this.pause = Math.min(this.pause * 2, MAX_PAUSE_MS);
    }

    // This side's own line

    say(text, { retry = null, cancel = 'Cancel' } = {}) {
        this.panel.hidden = false;
        if (this.status.textContent !== text) this.status.textContent = text;
        if (!retry && document.activeElement === this.retryButton) this.title.focus();
        this.retry = retry;
        this.retryButton.hidden = !retry;
        this.cancelButton.textContent = cancel;
    }

    /** Nothing follows but Close, or `retry` where that can help. */
    end(text, retry = null) {
        this.quiet();
        this.phase = 'ended';
        const hadFocus = this.frame && document.activeElement === this.frame;
        if (this.frame) this.frame.hidden = true;
        this.say(text, { retry, cancel: retry ? 'Cancel' : 'Close' });
        if (hadFocus) this.title.focus();
    }

    /** Drops the question under way and whatever was to follow. */
    quiet() {
        clearTimeout(this.timer);
        this.question?.abort();
        this.question = null;
        this.again = null;
    }

    // Preparing the request

    async prepare() {
        this.phase = 'preparing';
        this.say(PREPARING);
        try {
            // Kept for another try: the pictures are scaled once.
            if (typeof this.body === 'function') this.body = await this.body();
        } catch (error) {
            if (!this.closed) this.end(error.message);
            return;
        }
        if (this.closed) return;
        const answer = await this.ask('POST', 'prepare', { body: this.body, timeout: 0 });
        if (!answer) return;
        const { status, data } = answer;
        if (status >= 200 && status < 300 && data?.id) {
            this.id = String(data.id);
            this.body = null;
            this.load();
            return;
        }
        let text = trouble(answer)?.text ?? cannotBeShown(status);
        // Nothing is tried again by itself here: it would be the whole upload.
        if (status === 0) text = 'No connection.';
        if (status === 503) text = data?.error || 'The server is busy.';
        const passing = status === 0 || status >= 500 || PASSING.has(data?.code);
        this.end(text, passing ? () => this.prepare() : null);
    }

    // The frame

    /** Loads the review: the only way to a new token, and so to a new press. */
    load() {
        this.quiet();
        this.phase = 'loading';
        this.token = '';
        this.stopping = false;
        this.pause = POLL_MS;
        this.loaded = false;
        this.lost = false;
        const url = `${this.base}review?id=${encodeURIComponent(this.id)}`;
        if (this.frame) {
            this.frame.hidden = false;
            // Not `src`: that would add a history entry, and Back would step through old frames.
            this.frame.contentWindow.location.replace(url);
        } else {
            this.frame = document.createElement('iframe');
            this.frame.className = 'agent-window-frame';
            this.frame.title = 'What would be sent';
            this.frame.src = url;
            this.frame.addEventListener('load', () => { this.loaded = true; });
            this.dialog.append(this.frame);
        }
        this.later(SILENT_MS, () => this.silent());
    }

    /**
     * The frame has said nothing for two seconds. One that failed to load is a white rectangle
     * that tells nobody, so ask the server what the matter is: a fetch can read its answer.
     */
    async silent() {
        if (this.panel.hidden) this.say(LOADING);
        const answer = await this.askState();
        if (!answer) return;
        const problem = trouble(answer);
        if (problem?.again) {
            this.lost = true;
            this.frame.hidden = true;
            this.say(problem.text);
            this.again = () => this.silent();
            this.askAgain(this.again);
        } else if (problem) {
            this.end(problem.text);
        } else if (answer.data.error) {
            this.end(answer.data.error);
        } else if (this.lost) {
            this.load();
        } else if (!this.loaded) {
            // The server is there and the frame is on its way: a slow line.
            this.later(SILENT_MS, () => this.silent());
        } else {
            this.end('This cannot be shown.');
        }
    }

    /** A message from the frame; anything else on this page may post here too, and is ignored. */
    hear(event) {
        if (!this.frame || event.source !== this.frame.contentWindow) return;
        const message = event.data;
        if (message?.mahAgent !== 1) return;
        switch (message.type) {
            case 'state': this.reported(message.state); break;
            case 'resize': this.resize(message.height); break;
            case 'send':
                if (this.phase === 'review' && typeof message.token === 'string' && message.token) this.send(message.token);
                break;
            case 'finish':
                if (this.phase === 'review' && this.shown === 'done_failed') this.finish();
                break;
            case 'stop': this.stop(); break;
            case 'cancel': this.escape(); break;
        }
    }

    reported(state) {
        if (this.phase !== 'loading' || !['ready', 'sending', 'answered', 'done_failed', 'gone'].includes(state)) return;
        this.quiet();
        this.shown = state;
        this.frame.hidden = false;
        this.hidePanel();
        if (state === 'answered') this.finish();
        else if (state === 'sending') this.follow();
        else this.phase = 'review';
    }

    hidePanel() {
        if (this.panel.hidden) return;
        const hadFocus = document.activeElement !== this.frame;
        this.panel.hidden = true;
        // It describes the dialog, also while it is hidden.
        this.status.textContent = '';
        // The frame puts its own focus on its heading, but only this side can hand it over.
        if (hadFocus) this.frame.focus();
    }

    /** The frame's document says how high it is; CSS keeps that within the screen. */
    resize(height) {
        if (Number.isFinite(height) && height > 0) this.dialog.style.setProperty('--agent-frame-height', `${Math.ceil(height)}px`);
    }

    post(type) {
        // '*', because a sandboxed document has no origin to name. The two codes tell nobody anything.
        this.frame.contentWindow.postMessage({ mahAgent: 1, type }, '*');
    }

    // The call

    send(token) {
        this.token = token;
        this.post('sending');
        this.follow();
        void this.turn();
    }

    follow() {
        this.phase = 'sending';
        this.pause = POLL_MS;
        this.again = () => this.turn();
        this.later(POLL_MS, this.again);
    }

    /** One question of the loop: a stop, a press the server has not confirmed, or how things stand. */
    async turn() {
        clearTimeout(this.timer);
        const stopping = this.stopping;
        const answer = stopping ? await this.ask('POST', 'stop', { body: { id: this.id } })
            : this.token ? await this.ask('POST', 'send', { body: { id: this.id, token: this.token } })
                : await this.askState();
        if (!answer) return;
        if (this.stopping && !stopping) {
            // Stop was pressed while the send was on its way; whether it arrived or not, the stop ends it.
            void this.turn();
            return;
        }
        const problem = trouble(answer);
        if (problem?.again) {
            this.say(problem.text);
            this.askAgain(this.again);
            return;
        }
        if (problem) {
            this.end(problem.text);
            return;
        }
        const { state, error } = answer.data;
        this.token = '';
        this.pause = POLL_MS;
        if (state === 'gone' && error) this.end(error);
        else if (stopping) this.load();
        else if (state === 'sending') {
            this.hidePanel();
            this.later(POLL_MS, this.again);
        } else if (state === 'answered' || state === 'finished') this.finish();
        // It failed, was refused, stopped elsewhere or is gone: the review says which.
        else this.load();
    }

    stop() {
        if (this.phase !== 'sending' || this.stopping) return;
        this.stopping = true;
        this.post('stopped');
        // A send on its way comes first: a stop that overtook it would stop nothing.
        if (!this.token || !this.question) void this.turn();
    }

    /** The plugin's `done`, on an answer that is kept: asking twice runs it once. */
    async finish() {
        this.phase = 'finishing';
        this.again = () => this.finish();
        this.later(SILENT_MS, () => this.say(ANSWERED));
        const answer = await this.ask('POST', 'finish', { body: { id: this.id }, timeout: FINISH_MS });
        if (!answer) return;
        clearTimeout(this.timer);
        const problem = trouble(answer);
        if (problem?.again) {
            this.say(problem.text);
            this.askAgain(this.again);
            return;
        }
        if (problem) {
            this.end(problem.text, answer.status >= 500 ? () => this.finish() : null);
            return;
        }
        const { gone, next, failed, error, result, conversation } = answer.data;
        if (gone && error) this.end(error);
        else if (gone || next || failed) this.load();
        else {
            const objection = this.objection?.(result);
            if (objection) this.end(objection);
            else this.close({ status: 'done', result, conversation });
        }
    }

    // Leaving

    /** Escape and Back: Stop while a call runs, so that a slip does not throw the photos away too. */
    escape() {
        if (this.phase === 'sending') this.stop();
        // The answer is a moment away, and paid for. Once that takes long, the line with Cancel is there.
        else if (this.phase !== 'finishing' || !this.panel.hidden) this.cancel();
    }

    cancel() {
        this.close(this.outcome);
    }

    close(outcome) {
        if (this.closed) return;
        this.closed = true;
        this.quiet();
        // The page has the result, or wants none: either way the server need not keep the request.
        this.tell('discard');
        this.listeners.abort();
        const mount = this.dialog.parentElement;
        this.dialog.close();
        this.dialog.remove();
        restoreFocus(this.opener, mount === document.body ? null : mount);
        this.resolve(outcome);
    }
}

/**
 * Opens the window and resolves once it is closed: {status: 'done', result, conversation},
 * {status: 'cancelled'} or {status: 'expired'}. Never rejects.
 *
 * @param {object} options
 * @param {string} options.plugin
 * @param {() => Promise<FormData>} options.body the request for `prepare`; may throw a sentence for the person
 * @param {Element | null} options.opener where focus goes back to
 * @param {Element} options.mount the element the dialog stands in
 * @param {(result: any) => string} [options.objection] a sentence when a result is of no use to the caller
 */
export function openAgentWindow(options) {
    return new Promise((resolve) => { new AgentWindow({ ...options, resolve }); });
}
