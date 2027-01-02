// The chat with the assistant (docs/architecture/assistant.md): beside the page where there
// is room, over it where there is not. The server holds the chats; this tab keeps which one
// is shown, whether the window is open, and what was not sent yet.
import { blockingModal, refuseOverModal } from '../../utils/modality.js';
import { captureTrigger, focusedElement, focusFirstIn, focusOn, restoreFocus } from '../../utils/focus.js';
import { formatLocalTime } from '../../utils/localTime.js';
import { shrinkPicture } from '../pluginAgent/pictures.js';
import { ask } from './api.js';
import { downloadPage, downloadTable, htmlDocument } from './parts.js';
import { accessWords, countWords, fileSize, kindOf, linkedWords, pageOf } from './words.js';

const WIDE = '(min-width: 1200px)';
const OPEN_CLASS = 'assistant-open';
const KINDS = ['group', 'note', 'resource', 'tag'];
const RETRY_MS = 3000;
const REFUSED_OVER_DIALOG = 'Close this dialog first to open the chat.';

const sameItem = (a, b) => a.kind === b.kind && a.id === b.id;
const nextTask = (ms = 0) => new Promise((resolve) => setTimeout(resolve, ms));

export function assistantPanel() {
    return {
        isOpen: false,
        wide: true,
        page: 'chat', // or 'chats'
        loading: false,
        problem: '',
        signedOut: false,
        said: '', // the last announcement

        destinations: [],
        destination: 0, // the place of the chosen one
        chat: null, // null: a new chat
        live: { html: '', steps: [] },
        running: false,
        connection: '',
        chats: [],

        // What goes with the next message
        text: '',
        items: [], // {kind, id, name}
        files: [], // {key, name, kind, size, id, state: 'sending' | 'ready' | 'failed', problem}
        sending: false,
        adding: false,
        dropping: false,
        goOn: true,

        viewed: null, // {kind, id}: what the page shows
        viewing: null, // {type, id, name, readable}
        review: null, // the access window: {items, added, busy, problem}

        stick: true, // the conversation stays at its end while it grows

        // Declared, because Alpine puts a field that is not on the outermost component.
        _root: null,
        _key: '',
        _opener: null,
        _listeners: null,
        _following: null,
        _load: 0,
        _files: 0,
        _reviewed: null,
        _growing: null,

        pageOf, kindOf, accessWords, linkedWords, countWords, fileSize, formatLocalTime, htmlDocument, downloadTable, downloadPage,

        init() {
            this._root = this.$el;
            const { user, viewedKind, viewedId } = this.$el.dataset;
            this._key = `assistant:${user}`;
            if (KINDS.includes(viewedKind) && Number(viewedId)) this.viewed = { kind: viewedKind, id: Number(viewedId) };

            const width = window.matchMedia(WIDE);
            this.wide = width.matches;
            const { signal } = this._listeners = new AbortController();
            width.addEventListener('change', () => { this.wide = width.matches; }, { signal });
            // Jobs opens in the same place.
            window.addEventListener('jobs-panel-opened', () => { if (this.isOpen) this.close({ focus: false }); }, { signal });
            document.addEventListener('visibilitychange', () => this.visibility(), { signal });

            const kept = this.kept();
            this.text = kept.text || '';
            this.items = kept.items || [];
            this.files = kept.files || [];
            this.goOn = kept.goOn !== false;
            for (const value of ['text', 'items', 'files', 'goOn', 'isOpen']) this.$watch(value, () => this.keep());
            // Where the window covers the page, a new page is there to be seen.
            if (kept.isOpen && this.wide) this.open({ focus: false });
            else this.mark(false);
        },

        destroy() {
            this._listeners.abort();
            this._following?.abort();
            this._growing?.disconnect();
        },

        // The window

        panel() {
            return document.getElementById('assistant-panel');
        },

        toggle(event) {
            if (this.isOpen) {
                this.close();
                return;
            }
            const blocker = blockingModal([this._root, this.panel()]);
            if (blocker) {
                refuseOverModal(blocker, REFUSED_OVER_DIALOG);
                return;
            }
            this._opener = captureTrigger(event) ?? focusedElement();
            // A new chat in which nothing was written gives way to the last one.
            this.open({ chat: this.kept().chat || (this.unsent ? 0 : null) });
        },

        open({ focus = true, chat = this.kept().chat } = {}) {
            this.isOpen = true;
            this.mark(true);
            void this.load(chat);
            if (focus) this.$nextTick(() => (this.wide ? this.focusWriting() : focusFirstIn(this.panel())));
        },

        close({ focus = true } = {}) {
            this._load++;
            this._following?.abort();
            this.closeReview(null);
            this.isOpen = false;
            this.mark(false);
            if (focus) setTimeout(() => restoreFocus(this._opener, this._root.querySelector('button')), 0);
        },

        /** Makes room beside the page; base.tpl does the same before the first paint. */
        mark(open) {
            document.documentElement.classList.toggle(OPEN_CLASS, open);
        },

        focusWriting() {
            focusOn(document.getElementById('assistant-text'));
        },

        say(words) {
            // The same words twice are two announcements.
            this.said = '';
            setTimeout(() => { this.said = words; }, 50);
        },

        kept() {
            try {
                return JSON.parse(sessionStorage.getItem(this._key)) || {};
            } catch {
                return {};
            }
        },

        keep(change = {}) {
            const { isOpen, text, items, goOn } = this;
            const files = this.files.filter((file) => file.state === 'ready');
            try {
                sessionStorage.setItem(this._key, JSON.stringify({ ...this.kept(), isOpen, text, items, files, goOn, ...change }));
            } catch { /* the storage is full or closed: nothing is kept */ }
        },

        // Chats

        async load(wanted) {
            const load = ++this._load;
            this.loading = true;
            this.fail(null);
            try {
                const status = await ask('');
                if (load !== this._load) return;
                this.destinations = status.destinations;
                // 0 is a new chat; undefined, none chosen in this tab yet.
                const id = wanted ?? status.lastChat;
                let chat = id ? await this.read(id) : null;
                if (id && !chat && status.lastChat !== id && status.lastChat) chat = await this.read(status.lastChat);
                if (load !== this._load) return;
                this.show(chat);
            } catch (refusal) {
                if (load === this._load) this.fail(refusal);
            } finally {
                if (load === this._load) this.loading = false;
            }
        },

        /** A chat, or null if it is gone. */
        async read(id, signal) {
            try {
                return await ask(`/chats/${id}`, { signal });
            } catch (refusal) {
                if (refusal.code === 'gone') return null;
                throw refusal;
            }
        },

        show(chat) {
            this._following?.abort();
            this.chat = chat;
            this.live = { html: '', steps: [] };
            this.running = false;
            this.keep({ chat: chat?.id || 0 });
            const target = chat?.target;
            const known = this.destinations.findIndex((d) => d.provider === target?.provider && d.host === target?.host);
            this.destination = Math.max(0, known);
            this.page = 'chat';
            void this.look();
            this.toEnd();
            if (chat?.state === 'running') void this.follow();
        },

        /** Reads the chat again after something in it changed. */
        async refresh() {
            const id = this.chat?.id;
            if (!id) return;
            try {
                const chat = await this.read(id);
                if (this.chat?.id !== id) return;
                if (!chat) {
                    this.show(null);
                    return;
                }
                this.chat = chat;
                void this.look();
                if (chat.state === 'running' && !this.running) void this.follow();
            } catch (refusal) {
                this.fail(refusal);
            }
        },

        /** Shows an answer while it is written. */
        async follow() {
            this._following?.abort();
            const { signal } = this._following = new AbortController();
            const { id } = this.chat;
            this.running = true;
            this.stick = this.atEnd();
            for (let after = 0; ;) {
                let news;
                let chat = null;
                try {
                    news = await ask(`/chats/${id}/updates?after=${after}`, { signal });
                    if (news.stored !== this.chat.revision || (!news.running && this.chat.state === 'running')) chat = await this.read(id, signal);
                    else chat = this.chat;
                } catch (refusal) {
                    if (signal.aborted) return;
                    if (refusal.code !== 'offline' && refusal.code !== 'failed') {
                        this.running = false;
                        this.fail(refusal);
                        return;
                    }
                    this.connection = 'No connection. Trying again…';
                    await nextTask(RETRY_MS);
                    if (signal.aborted) return;
                    continue;
                }
                if (signal.aborted) return;
                this.connection = '';
                if (!chat) {
                    this.show(null);
                    return;
                }
                after = news.revision;
                this.chat = chat;
                this.live = { html: news.html || '', steps: news.steps || [] };
                this.running = news.running;
                if (!news.running) {
                    this.say(this.ending());
                    void this.look();
                    return;
                }
            }
        },

        ending() {
            if (this.chat.state === 'failed' || this.chat.state === 'interrupted') return 'The assistant could not finish.';
            if (this.chat.state === 'stopped') return 'The assistant stopped.';
            const open = this.chat.entries.at(-1)?.parts?.filter((part) => part.card?.status === 'open').length;
            if (open) return open === 1 ? 'The assistant waits for your decision.' : `The assistant waits for ${open} decisions of yours.`;
            return 'The assistant has answered.';
        },

        // A page nobody sees holds no connection.
        visibility() {
            if (!this.isOpen) return;
            if (document.visibilityState === 'hidden') {
                this._following?.abort();
                this.running = false;
            } else {
                void this.refresh();
            }
        },

        newChat() {
            this.show(null);
            this.fail(null);
            this.$nextTick(() => this.focusWriting());
        },

        async openChats() {
            this.fail(null);
            try {
                this.chats = await ask('/chats');
                this.page = 'chats';
                this.$nextTick(() => focusOn(document.getElementById('assistant-chats-title')));
            } catch (refusal) {
                this.fail(refusal);
            }
        },

        async pick(id) {
            this.page = 'chat';
            await this.load(id);
            this.$nextTick(() => focusOn(document.getElementById('assistant-title')));
        },

        back() {
            this.page = 'chat';
            this.toEnd();
            this.$nextTick(() => focusOn(this.panel()?.querySelector('[data-assistant-chats]')));
        },

        async deleteChat(chat, event) {
            const sure = await this.$store.confirmDialog.ask('The chat is deleted with the files you attached to it. What was saved from it stays.', {
                title: `Delete "${chat.title}"?`, confirmLabel: 'Delete', opener: event.currentTarget,
                fallbackFocus: () => document.getElementById('assistant-chats-title'),
            });
            if (!sure) return;
            try {
                await ask(`/chats/${chat.id}`, { method: 'DELETE' });
            } catch (refusal) {
                if (refusal.code !== 'gone') {
                    this.fail(refusal);
                    return;
                }
            }
            this.chats = this.chats.filter((other) => other.id !== chat.id);
            if (this.chat?.id === chat.id) {
                this.show(null);
                this.page = 'chats';
            }
            this.say('The chat is deleted.');
            focusOn(document.getElementById('assistant-chats-title'));
        },

        fail(refusal) {
            this.signedOut = refusal?.code === 'signed_out';
            this.problem = refusal?.message || '';
        },

        get signIn() {
            return `/login?next=${encodeURIComponent(location.pathname + location.search)}`;
        },

        // The conversation's place

        /** What scrolls: the conversation, or in a short window the whole chat (index.css). */
        scroller() {
            const log = document.getElementById('assistant-log');
            return log && log.scrollHeight > log.clientHeight ? log : this.panel();
        },

        atEnd() {
            const box = this.scroller();
            return !box || box.scrollHeight - box.scrollTop - box.clientHeight < 80;
        },

        toEnd() {
            this.stick = true;
            this.$nextTick(() => {
                const box = this.scroller();
                if (box) box.scrollTop = box.scrollHeight;
            });
        },

        /** Text, pictures and charts all grow the conversation after it was put there. */
        watchLog(el) {
            this._growing?.disconnect();
            this._growing = new ResizeObserver(() => { if (this.stick) this.toEnd(); });
            this._growing.observe(el);
        },

        /** Rendered text; the same text again leaves a selection in it alone. */
        setHTML(el, html) {
            if (el._assistantHTML === html) return;
            el._assistantHTML = html;
            el.innerHTML = html;
        },

        // Reading

        async look() {
            this.viewing = null;
            if (!this.viewed) return;
            const id = this.chat?.id || 0;
            try {
                const viewing = await ask(`/viewing?chat=${id}&kind=${this.viewed.kind}&id=${this.viewed.id}`);
                if ((this.chat?.id || 0) === id) this.viewing = viewing;
            } catch { /* nothing to suggest */ }
        },

        get suggestion() {
            const seen = this.viewing;
            if (!seen || seen.readable || this.items.some((item) => sameItem(item, this.viewed))) return null;
            return seen;
        },

        addViewed() {
            this.items.push({ ...this.viewed, name: this.viewing.name });
            this.say(`${this.viewing.name} goes with your next message.`);
            this.focusWriting();
        },

        choose(kind, event) {
            const opener = event.currentTarget;
            this.$store.entityPicker.open({
                entityType: kind,
                existingIds: this.items.filter((item) => item.kind === kind).map((item) => item.id),
                onConfirm: async (ids) => {
                    this.adding = false;
                    for (const id of ids.map(Number)) {
                        if (this.items.some((item) => sameItem(item, { kind, id }))) continue;
                        try {
                            const { name } = await ask(`/viewing?kind=${kind}&id=${id}`);
                            this.items.push({ kind, id, name });
                        } catch (refusal) {
                            this.fail(refusal);
                        }
                    }
                },
                onClose: () => setTimeout(() => restoreFocus(opener, document.getElementById('assistant-text')), 0),
            });
        },

        removeItem(item) {
            this.items = this.items.filter((other) => !sameItem(other, item));
            this.focusWriting();
        },

        async removeAccess(item) {
            await this.change(`/access/${item.accessId}`, `The assistant reads no more of ${item.name}.`);
        },

        async forgetDomain(rule) {
            await this.change(`/domains/${encodeURIComponent(rule.domain)}`, `Links to ${rule.domain} ask you again.`);
        },

        async change(path, done) {
            try {
                await ask(`/chats/${this.chat.id}${path}`, { method: 'DELETE' });
                this.say(done);
            } catch (refusal) {
                this.fail(refusal);
            }
            await this.refresh();
            await this.$nextTick();
            if (!focusOn(document.getElementById('assistant-access-title'))) focusOn(document.getElementById('assistant-title'));
        },

        // Files

        async addFiles(list) {
            this.adding = false;
            await Promise.all([...list].map(async (original) => {
                this._files++;
                this.files.push({ key: `${Date.now()}-${this._files}`, name: original.name || 'Picture', size: original.size, state: 'sending' });
                // The array's own object is the one the page follows.
                const entry = this.files.at(-1);
                try {
                    const form = new FormData();
                    const file = await shrinkPicture(original);
                    form.append('file', file, entry.name);
                    Object.assign(entry, await ask('/files', { method: 'POST', form }), { state: 'ready' });
                    this.keep();
                } catch (refusal) {
                    Object.assign(entry, { state: 'failed', problem: refusal.message });
                }
            }));
        },

        pasted(event) {
            const files = event.clipboardData?.files;
            if (!files?.length) return;
            event.preventDefault();
            void this.addFiles(files);
        },

        dropped(event) {
            this.dropping = false;
            void this.addFiles(event.dataTransfer.files);
        },

        removeFile(file) {
            this.files = this.files.filter((other) => other.key !== file.key);
            // A file that stays there all the same is dropped by the server after a day.
            if (file.id) ask(`/files/${file.id}`, { method: 'DELETE' }).catch(() => {});
            this.focusWriting();
        },

        // Sending

        get target() {
            return this.destinations[this.destination];
        },

        get blocked() {
            if (this.files.some((file) => file.state === 'sending')) return 'Your files are still on their way.';
            if (this.files.some((file) => file.state === 'failed')) return 'Remove the files that could not be attached.';
            return '';
        },

        get unsent() {
            return !!(this.text.trim() || this.items.length || this.files.length);
        },

        get canSend() {
            // While it loads it is not known which chat the message belongs to.
            return !this.sending && !this.running && !this.loading && !!this.target && !this.blocked && this.unsent;
        },

        keySend(event) {
            if (event.isComposing || event.shiftKey || event.altKey) return;
            event.preventDefault();
            void this.send();
        },

        async send() {
            if (!this.canSend) return;
            this.sending = true;
            this.fail(null);
            try {
                let access = [];
                if (this.items.length) {
                    access = await this.reviewAccess();
                    if (!access) return;
                }
                const { provider, model, host, label } = this.target;
                const before = this.chat?.target;
                const moves = !!before && (before.provider !== provider || before.host !== host);
                if (moves && !await this.$store.confirmDialog.ask(`So far this chat went to ${before.host}. If you go on with ${label}, all of it goes to ${host}, with its files and what the assistant has read.`, {
                    title: `Send this chat to ${label}?`, confirmLabel: 'Send', destructive: false, opener: document.getElementById('assistant-text'),
                })) return;
                const { chatId } = await ask('/messages', { method: 'POST', body: {
                    chatId: this.chat?.id || 0, text: this.text, files: this.files.map((file) => file.id), access, target: { provider, model, host }, newTarget: moves,
                } });
                this.text = '';
                this.items = [];
                this.files = [];
                this.show(await this.read(chatId));
            } catch (refusal) {
                this.fail(refusal);
                // Somebody changed the settings, or another tab the chat: show what is so now.
                if (refusal.code === 'destination') await ask('').then((status) => { this.destinations = status.destinations; this.destination = 0; }, () => {});
                if (refusal.code === 'busy') await this.refresh();
            } finally {
                this.sending = false;
                this.$nextTick(() => this.focusWriting());
            }
        },

        async stop() {
            await this.command('/stop');
        },

        async carryOn() {
            await this.command('/continue');
        },

        async command(path) {
            this.fail(null);
            try {
                await ask(`/chats/${this.chat.id}${path}`, { method: 'POST' });
            } catch (refusal) {
                this.fail(refusal);
            }
            await this.refresh();
            this.focusWriting();
        },

        // The access window: what a message that adds access lets the assistant read

        async reviewAccess() {
            const items = this.items.map((item) => ({ ...item, related: false }));
            const preview = await this.previewAccess(items);
            this.review = { items: preview.items, added: preview.added, busy: false, problem: '' };
            const answer = new Promise((resolve) => { this._reviewed = resolve; });
            await this.$nextTick();
            document.getElementById('assistant-access')?.showModal();
            return answer;
        },

        previewAccess(items) {
            return ask('/access/preview', { method: 'POST', body: { chatId: this.chat?.id || 0, items: items.map(({ kind, id, related }) => ({ kind, id, related })) } });
        },

        async setRelated(row, related) {
            const { review } = this;
            row.related = related;
            review.busy = true;
            review.problem = '';
            const count = review.count = (review.count || 0) + 1;
            try {
                const { added } = await this.previewAccess(review.items);
                if (count === review.count) review.added = added;
            } catch (refusal) {
                if (count !== review.count) return;
                row.related = !related;
                review.problem = refusal.message;
            } finally {
                if (count === review.count) review.busy = false;
            }
        },

        confirmReview() {
            if (this.review.busy) return;
            this.closeReview(this.review.items.map(({ kind, id, related }) => ({ kind, id, related })));
        },

        closeReview(answer) {
            if (!this.review) return;
            document.getElementById('assistant-access')?.close();
            this.review = null;
            this._reviewed(answer);
        },

        // Cards

        /** Whether the choice to go on stands under this part: after the last open card of an answer. */
        endsCards(entry, part) {
            return part.card?.status === 'open' && entry.parts.findLast((other) => other.card?.status === 'open') === part;
        },
    };
}
