// @vitest-environment happy-dom

// A card's own state: what may be pressed when, and what a decision says to the server.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { assistantCard, assistantSave } from './assistantCard.js';
import { chat, fakeAssistant, mount } from './fakeAssistant';

let api: ReturnType<typeof fakeAssistant>;
beforeEach(() => {
    document.body.innerHTML = '<div id="root"><h5 data-card-title>Title</h5><button>Save</button></div>';
    api = fakeAssistant();
});
afterEach(() => vi.unstubAllGlobals());

const ROUTE = 'POST /chats/7/requests/3';
const card = (card: any, more: any = {}) => mount(assistantCard(), {
    part: { card: { id: 3, status: 'open', ...card } }, chat: chat(), goOn: true, running: false, drafts: {}, refresh: vi.fn(async () => {}), ...more,
});

describe('questions', () => {
    const questions = [{ question: 'Which?', options: ['A', 'B', 'C'], multiple: true }, { question: 'One?', options: ['X', 'Y'] }, { question: 'Why?', free_text: true }];

    it('sends the places of what was chosen, and its words', async () => {
        const it = card({ kind: 'questions', questions });
        expect(it.answered).toBe(false);
        it.setOption(0, 0, true);
        it.setOption(0, 2, true);
        it.setOption(0, 0, false);
        it.setOption(1, 0, true);
        it.setOption(1, 1, true);
        it.answers[2].text = 'Because';
        expect(it.answered).toBe(true);
        api.answer(ROUTE, { body: {} });
        await it.answer();
        expect(api.last(ROUTE)!.body).toEqual({
            action: 'answer', goOn: true, answers: [{ options: [2], text: '' }, { options: [1], text: '' }, { options: [], text: 'Because' }],
        });
    });

    it('keeps what was typed while the list of chats is shown, until it is answered', async () => {
        const drafts = {};
        card({ kind: 'questions', questions }, { drafts }).answers[2].text = 'Because';
        const again = card({ kind: 'questions', questions }, { drafts });
        expect(again.answers[2].text).toBe('Because');
        api.answer(ROUTE, { body: {} });
        again.refresh.mockImplementation(async () => { again.card.status = 'answered'; });
        await again.answer();
        expect(drafts).toEqual({});
    });

    it('shows an answer that was given in words', () => {
        const it = card({ kind: 'questions', status: 'answered', questions, answers: [{ options: [0, 2], text: 'and D' }, {}, {}] });
        expect([it.reply(0), it.reply(1)]).toEqual(['A, C, and D', 'Not answered']);
    });
});

describe('a change', () => {
    const create = { kind: 'create', subject: { type: 'note', id: 0, name: 'Lasagne' } };

    it('sends the quiet choice with the decision', async () => {
        const it = card(create, { goOn: false });
        api.answer(ROUTE, { body: {} });
        await it.decide('deny');
        expect(api.last(ROUTE)!.body).toEqual({ action: 'deny', goOn: false });
        expect(it.refresh).toHaveBeenCalledOnce();
        expect(document.activeElement!.textContent).toBe('Title');
    });

    it('waits for a group where the account needs one, and sends the one chosen', async () => {
        const it = card({ ...create, ownerNeeded: true });
        expect(it.allowable).toBe(false);
        await it.allow();
        expect(api.calls).toHaveLength(0);
        api.answer('GET /viewing', { body: { name: 'Mine' } });
        api.answer(ROUTE, { body: {} });
        it.chooseOwner({ currentTarget: document.querySelector('button') });
        await it.$store.entityPicker.open.mock.calls[0][0].onConfirm(['21']);
        expect(it.group.name).toBe('Mine');
        expect(it.allowable).toBe(true);
        await it.allow();
        expect(api.last(ROUTE)!.body).toMatchObject({ action: 'allow', ownerId: 21 });
    });

    it('can be denied without choosing a group', async () => {
        const it = card({ ...create, ownerNeeded: true });
        api.answer(ROUTE, { body: {} });
        await it.decide('deny');
        expect(api.last(ROUTE)!.body).toMatchObject({ action: 'deny' });
    });

    it('leaves the focus where the person has gone while it was carried out', async () => {
        const it = card(create);
        const [allow, elsewhere] = [document.querySelector('button')!, document.body.appendChild(document.createElement('input'))];
        api.answer(ROUTE, { body: {} });
        allow.focus();
        const deciding = it.allow();
        elsewhere.focus();
        await deciding;
        expect(document.activeElement).toBe(elsewhere);
        allow.focus();
        await it.allow();
        expect(document.activeElement!.textContent).toBe('Title');
    });

    it('takes the proposed group away', async () => {
        const it = card({ ...create, owner: { type: 'group', id: 5, name: 'Recipes' } });
        api.answer(ROUTE, { body: {} });
        await it.allow();
        expect(api.last(ROUTE)!.body).not.toHaveProperty('ownerId');
        it.dropOwner();
        expect(it.group).toBeNull();
        await it.allow();
        expect(api.last(ROUTE)!.body.ownerId).toBe(0);
    });

    it('is pressed once, not while an answer is written, and says what was refused', async () => {
        await card(create, { running: true }).allow();
        expect(api.calls).toHaveLength(0);
        const it = card(create);
        api.answer(ROUTE, { status: 409, body: { code: 'decided', error: 'This was decided already.' } });
        await Promise.all([it.allow(), it.allow()]);
        expect(api.calls).toHaveLength(1);
        expect(it.refused).toBe('This was decided already.');
        expect(it.ready).toBe(true);
    });

    it('is named after what it does', () => {
        expect(card(create).title).toBe('Save a new note?');
        expect(card({ kind: 'definition', subject: { type: 'resource_category', id: 2, name: 'Photos' } }).title).toBe('Change this resource category?');
    });
});

describe('saving as a note', () => {
    const SAVE = 'POST /chats/7/save';

    it('asks again when something needs a second look', async () => {
        const it = mount(assistantSave({ title: 'Times', callId: 'c1' }), { chat: chat(), entry: { messageId: 11 } });
        it.start();
        expect(it.name).toBe('Times');
        api.answer(SAVE, { status: 409, body: { code: 'confirm', error: 'It loads a picture from elsewhere.' } }, { body: { type: 'note', id: 31 } });
        await it.save();
        expect(it.warning).toBe('It loads a picture from elsewhere.');
        expect(api.last(SAVE)!.body).toEqual({ messageId: 11, callId: 'c1', name: 'Times', ownerId: 0, anyway: false });
        await it.save();
        expect(api.last(SAVE)!.body.anyway).toBe(true);
        expect(it.saved).toEqual({ type: 'note', id: 31 });
        expect(it.saving).toBe(false);
    });

    it('takes the name of the chat for a whole answer', () => {
        const it = mount(assistantSave(), { chat: chat(), entry: { messageId: 11 } });
        it.start();
        expect(it.name).toBe('Recipes');
    });
});
