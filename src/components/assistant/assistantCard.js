// A card: something the assistant asks for, which a person decides. What it shows is what the
// server stored; nothing is carried out before the person's own request says so.
import { focusAfter, focusedElement, focusOn } from '../../utils/focus.js';
import { ask } from './api.js';
import { kindOf } from './words.js';

const STATES = {
    working: 'Being carried out…', allowed: 'Allowed', denied: 'Denied', answered: 'Answered', skipped: 'Skipped',
};

/** One card of an answer; `part` and the panel's own fields are in scope. */
export function assistantCard() {
    return {
        answers: [],
        owner: null, // {id, name}: the group chosen here
        ownerChosen: false,
        deciding: false,
        refused: '',
        _root: null, // declared, or Alpine would set the chat's own

        init() {
            // $root is looked up from the pressed button, which may be gone by then.
            this._root = this.$root;
            if (this.card.kind !== 'questions' || ['answered', 'skipped'].includes(this.card.status)) return;
            // With the window's own things, which outlast this card on the page.
            this.drafts[this.card.id] ||= this.card.questions.map(() => ({ options: [], text: '' }));
            this.answers = this.drafts[this.card.id];
        },

        get card() {
            return this.part.card;
        },

        get isOpenCard() {
            return this.card.status === 'open';
        },

        get title() {
            const { kind, subject, questions } = this.card;
            if (kind === 'questions') return questions.length === 1 ? 'A question for you' : 'Questions for you';
            if (kind === 'url') return 'May I open this link?';
            const what = kindOf(subject).toLowerCase();
            return subject.id ? `Change this ${what}?` : `Save a new ${what}?`;
        },

        get state() {
            return STATES[this.card.status] || '';
        },

        get group() {
            return this.ownerChosen ? this.owner : this.card.owner;
        },

        get ready() {
            return !this.deciding && !this.running;
        },

        get allowable() {
            return this.ready && !(this.card.ownerNeeded && !this.group);
        },

        setOption(question, option, chosen) {
            const answer = this.answers[question];
            if (!this.card.questions[question].multiple) answer.options = [option];
            else answer.options = chosen ? [...answer.options, option] : answer.options.filter((other) => other !== option);
        },

        get answered() {
            return this.answers.some((answer) => answer.options.length || answer.text.trim());
        },

        /** The words of an answer that was given. */
        reply(i) {
            const answer = this.card.answers?.[i];
            const words = (answer?.options || []).map((option) => this.card.questions[i].options[option]);
            if (answer?.text) words.push(answer.text);
            return words.join(', ') || 'Not answered';
        },

        chooseOwner(event) {
            const opener = event.currentTarget;
            this.$store.entityPicker.open({
                entityType: 'group', multiSelect: false,
                existingIds: this.group ? [this.group.id] : [],
                onConfirm: async ([id]) => {
                    if (!id) return;
                    try {
                        const { name } = await ask(`/viewing?kind=group&id=${id}`);
                        this.owner = { type: 'group', id: Number(id), name };
                        this.ownerChosen = true;
                    } catch (refusal) {
                        this.refused = refusal.message;
                    }
                },
                onClose: () => setTimeout(() => focusOn(opener), 0),
            });
        },

        dropOwner() {
            this.owner = null;
            this.ownerChosen = true;
        },

        // The buttons stay where focus is when they cannot be used: each of these looks itself.

        answer() {
            if (!this.answered) return undefined;
            return this.decide('answer', { answers: this.answers });
        },

        allow(domain = false) {
            if (!this.allowable) return undefined;
            return this.decide('allow', { domain, ...(this.ownerChosen ? { ownerId: this.owner?.id || 0 } : {}) });
        },

        async decide(action, more = {}) {
            if (!this.ready) return;
            const from = focusedElement();
            this.deciding = true;
            this.refused = '';
            try {
                await ask(`/chats/${this.chat.id}/requests/${this.card.id}`, { method: 'POST', body: { action, goOn: this.goOn, ...more } });
            } catch (refusal) {
                this.refused = refusal.message;
            }
            await this.refresh();
            this.deciding = false;
            if (this.refused && this.refused === this.card.problem) this.refused = '';
            if (!this.isOpenCard) delete this.drafts[this.card.id];
            // The buttons are gone, or the card shows something new.
            this.$nextTick(() => focusAfter(from, this._root.querySelector('[data-card-title]')));
        },
    };
}

/** Saving an answer, or one thing in it, as a note. `entry` is in scope; `part` only for one thing. */
export function assistantSave(part = null) {
    return {
        saving: false, // the form is open
        busy: false,
        name: '',
        place: null, // {id, name}
        warning: '',
        refused: '',
        saved: null,
        _root: null,

        init() {
            this._root = this.$root;
        },

        start() {
            this.name = part?.title || this.chat.title;
            this.warning = this.refused = '';
            this.saved = null;
            this.saving = true;
            this.$nextTick(() => focusOn(this._root.querySelector('input')));
        },

        cancel() {
            this.saving = false;
            this.$nextTick(() => focusOn(this._root.querySelector('button')));
        },

        choosePlace(event) {
            const opener = event.currentTarget;
            this.$store.entityPicker.open({
                entityType: 'group', multiSelect: false, existingIds: this.place ? [this.place.id] : [],
                onConfirm: async ([id]) => {
                    if (!id) return;
                    try {
                        this.place = { id: Number(id), name: (await ask(`/viewing?kind=group&id=${id}`)).name };
                    } catch (refusal) {
                        this.refused = refusal.message;
                    }
                },
                onClose: () => setTimeout(() => focusOn(opener), 0),
            });
        },

        async save() {
            if (this.busy) return;
            this.busy = true;
            this.refused = '';
            try {
                this.saved = await ask(`/chats/${this.chat.id}/save`, { method: 'POST', body: {
                    messageId: this.entry.messageId, callId: part?.callId || '', name: this.name, ownerId: this.place?.id || 0, anyway: !!this.warning,
                } });
                this.saving = false;
                this.$nextTick(() => focusOn(this._root.querySelector('[data-saved] a')));
            } catch (refusal) {
                if (refusal.code === 'confirm') this.warning = refusal.message;
                else this.refused = refusal.message;
            } finally {
                this.busy = false;
            }
        },
    };
}
