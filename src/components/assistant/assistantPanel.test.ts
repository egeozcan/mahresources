// @vitest-environment happy-dom

// The chat window without its page: which chat it shows, what it sends and when it asks, how
// an answer is followed, and what the tab keeps.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { assistantPanel } from './assistantPanel.js';
import { chat, fakeAssistant, HERE, mount, THERE } from './fakeAssistant';

let api: ReturnType<typeof fakeAssistant>;
let wide: boolean;
let panel: any;

const settle = () => vi.advanceTimersByTimeAsync(200);

beforeEach(() => {
    vi.useFakeTimers();
    sessionStorage.clear();
    document.documentElement.className = '';
    document.body.innerHTML = `<div id="root" data-user="3" data-viewed-kind="group" data-viewed-id="12"><button>Chat</button></div>
        <textarea id="assistant-text"></textarea><dialog id="assistant-access"></dialog>`;
    wide = true;
    vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} });
    vi.stubGlobal('matchMedia', () => ({ matches: wide, addEventListener: () => {} }));
    api = fakeAssistant();
    api.answer('GET ', { body: { destinations: [HERE, THERE], lastChat: 7 } });
    api.answer('GET /chats/7', { body: chat() });
    api.answer('GET /viewing', { body: { type: 'group', id: 12, name: 'Recipes', readable: false } });
});

afterEach(() => {
    panel?.destroy();
    panel = null;
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    vi.useRealTimers();
});

const keep = (kept: object) => sessionStorage.setItem('assistant:3', JSON.stringify(kept));
const kept = () => JSON.parse(sessionStorage.getItem('assistant:3')!);

async function opened() {
    panel = mount(assistantPanel());
    panel.toggle();
    await settle();
    return panel;
}

describe('which chat it shows', () => {
    it('shows the last one when it is opened', async () => {
        await opened();
        expect(panel.chat.id).toBe(7);
        expect(document.documentElement.classList.contains('assistant-open')).toBe(true);
    });

    it('comes back with the page beside it, in the chat of this tab', async () => {
        keep({ isOpen: true, chat: 9, text: 'Half a thought' });
        api.answer('GET /chats/9', { body: chat({ id: 9 }) });
        panel = mount(assistantPanel());
        await settle();
        expect(panel.isOpen).toBe(true);
        expect(panel.chat.id).toBe(9);
        expect(panel.text).toBe('Half a thought');
    });

    it('stays closed after a page load where it would cover the page', async () => {
        wide = false;
        keep({ isOpen: true, chat: 7, text: 'Half a thought' });
        document.documentElement.classList.add('assistant-open');
        panel = mount(assistantPanel());
        await settle();
        expect(panel.isOpen).toBe(false);
        expect(panel.text).toBe('Half a thought');
        expect(document.documentElement.classList.contains('assistant-open')).toBe(false);
    });

    it('falls back to the last one when this tab\'s was deleted', async () => {
        keep({ chat: 9 });
        await opened();
        expect(panel.chat.id).toBe(7);
    });

    it('keeps a new chat with something in it, and gives an empty one up when it is opened again', async () => {
        await opened();
        panel.newChat();
        panel.text = 'Half a thought';
        panel.close();
        panel.toggle();
        await settle();
        expect(panel.chat).toBeNull();
        panel.text = '';
        panel.close();
        panel.toggle();
        await settle();
        expect(panel.chat.id).toBe(7);
    });

    it('ignores what arrives after it was closed', async () => {
        api.answer('GET /chats/7', { body: chat({ state: 'running' }) });
        panel = mount(assistantPanel());
        panel.toggle();
        panel.close();
        await settle();
        expect(api.routes()).toEqual(['GET ']);
    });

    it('stays with a new chat that was begun while the last one was read', async () => {
        panel = mount(assistantPanel());
        panel.toggle();
        panel.newChat();
        await settle();
        expect(panel.chat).toBeNull();
        expect(panel.loading).toBe(false);
        expect(kept().chat).toBe(0);
    });

    it('opens with the chat after it was closed in the list', async () => {
        await opened();
        api.answer('GET /chats', { body: [] });
        await panel.openChats();
        panel.close();
        panel.toggle();
        await settle();
        expect(panel.page).toBe('chat');
    });

    it('gives way to Jobs', async () => {
        await opened();
        window.dispatchEvent(new Event('jobs-panel-opened'));
        expect(panel.isOpen).toBe(false);
    });
});

describe('what the page shows', () => {
    it('is suggested until it is added or readable', async () => {
        await opened();
        expect(panel.suggestion.name).toBe('Recipes');
        panel.addViewed();
        expect(panel.items).toEqual([{ kind: 'group', id: 12, name: 'Recipes' }]);
        expect(panel.suggestion).toBeNull();
        panel.removeItem(panel.items[0]);
        expect(panel.suggestion).not.toBeNull();
        api.answer('GET /viewing', { body: { type: 'group', id: 12, name: 'Recipes', readable: true } });
        const looking = panel.look();
        expect(panel.suggestion).not.toBeNull(); // its button may have the focus
        await looking;
        expect(panel.suggestion).toBeNull();
    });
});

describe('sending', () => {
    const row = { kind: 'group', id: 12, name: 'Recipes', related: false, counts: { groups: 1, notes: 4, resources: 0 }, linked: {} };

    beforeEach(() => {
        api.answer('POST /messages', { body: { chatId: 7 } });
        api.answer('POST /access/preview', { body: { items: [row], added: { groups: 1, notes: 4, resources: 0 } } });
    });

    it('sends a message that adds nothing at once', async () => {
        await opened();
        panel.text = 'Hello';
        await Promise.all([panel.send(), settle()]);
        expect(api.last('POST /messages')!.body).toEqual({
            chatId: 7, text: 'Hello', files: [], access: [], target: { provider: 'custom', model: 'm', host: 'here.example' }, newTarget: false,
        });
        expect(panel.text).toBe('');
    });

    it('leaves what was written and attached while it was sent', async () => {
        await opened();
        panel.addViewed();
        panel.text = 'Hello';
        void panel.send();
        await settle();
        panel.confirmReview();
        while (!api.last('POST /messages')) await Promise.resolve();
        panel.text = 'Hello again';
        panel.items.push({ kind: 'note', id: 3, name: 'Soup' });
        await settle();
        expect(api.last('POST /messages')!.body.text).toBe('Hello');
        expect(panel.text).toBe('again');
        expect(panel.items.map((item: any) => item.name)).toEqual(['Soup']);
    });

    it('takes back nothing once it was sent, and reads the chat as soon as it can', async () => {
        api.answer('GET ', { body: { destinations: [HERE], lastChat: 0 } });
        api.answer('GET /chats/7', 'offline', { body: chat({ state: 'running', entries: [{ role: 'user' }] }) });
        api.answer('GET /chats/7/updates', { body: { revision: 1, stored: 2, running: true } }, { body: { revision: 1, stored: 2, running: true } }, 'silent');
        await opened();
        expect(panel.chat).toBeNull();
        panel.text = 'Hello';
        await Promise.all([panel.send(), settle()]);
        expect(panel.text).toBe('');
        expect(kept()).toMatchObject({ chat: 7, text: '' });
        expect(panel.problem).toBe('');
        expect(panel.connection).not.toBe('');
        await vi.advanceTimersByTimeAsync(3200);
        expect(panel.chat.entries).toHaveLength(1);
    });

    it('sends nothing once the window was closed or shows another chat, and is ready again', async () => {
        await opened();
        panel.addViewed();
        panel.text = 'Which ones?';
        for (const leave of [() => panel.close(), () => panel.newChat()]) {
            const sending = panel.send();
            leave();
            await Promise.all([sending, settle()]);
            expect(panel.review).toBeNull();
            expect(panel.sending).toBe(false);
            expect(panel.text).toBe('Which ones?');
            if (!panel.isOpen) panel.toggle();
            await settle();
            expect(panel.canSend).toBe(true);
        }
        expect(api.last('POST /messages')).toBeUndefined();
    });

    it('sends nothing before the access window was confirmed, and then what it showed', async () => {
        await opened();
        panel.addViewed();
        panel.text = 'Which ones?';
        void panel.send();
        await settle();
        expect(panel.review.items[0].name).toBe('Recipes');
        expect(api.last('POST /messages')).toBeUndefined();
        await Promise.all([panel.setRelated(panel.review.items[0], true), settle()]);
        expect(api.last('POST /access/preview')!.body.items).toEqual([{ kind: 'group', id: 12, related: true }]);
        panel.confirmReview();
        await settle();
        expect(api.last('POST /messages')!.body.access).toEqual([{ kind: 'group', id: 12, related: true }]);
        expect(panel.items).toEqual([]);
    });

    it('keeps the message when the access window is left', async () => {
        await opened();
        panel.addViewed();
        panel.text = 'Which ones?';
        void panel.send();
        await settle();
        panel.closeReview(null);
        await settle();
        expect(api.last('POST /messages')).toBeUndefined();
        expect(panel.text).toBe('Which ones?');
        expect(panel.items).toHaveLength(1);
        expect(panel.sending).toBe(false);
    });

    it('does not confirm while it counts, and puts a refused choice back', async () => {
        await opened();
        panel.addViewed();
        void panel.send();
        await settle();
        api.answer('POST /access/preview', { status: 400, body: { code: 'limited', error: 'Too many.' } });
        const choosing = panel.setRelated(panel.review.items[0], true);
        panel.confirmReview();
        expect(panel.review).not.toBeNull();
        await Promise.all([choosing, settle()]);
        expect(panel.review.items[0].related).toBe(false);
        expect(panel.review.problem).toBe('Too many.');
    });

    it('asks before the chat goes to another provider, and says so to the server', async () => {
        await opened();
        panel.destination = 1;
        panel.text = 'Hello';
        panel.$store.confirmDialog.ask.mockResolvedValueOnce(false);
        await Promise.all([panel.send(), settle()]);
        expect(api.last('POST /messages')).toBeUndefined();
        expect(panel.$store.confirmDialog.ask.mock.calls[0][0]).toContain('here.example');
        await Promise.all([panel.send(), settle()]);
        expect(api.last('POST /messages')!.body).toMatchObject({ target: { provider: 'openai', host: 'there.example' }, newTarget: true });
    });

    it('remembers the provider that was chosen for a message not sent yet', async () => {
        await opened();
        panel.newChat();
        panel.destination = 1;
        panel.chooseTarget();
        panel.text = 'Half a thought';
        panel.changed();
        panel.destroy();
        panel = mount(assistantPanel());
        await settle();
        expect(panel.target.label).toBe('There');
        await panel.pick(7);
        expect(panel.target.label).toBe('Here');
    });

    it('keeps the message and reads the destinations again when they have changed', async () => {
        await opened();
        panel.text = 'Hello';
        api.answer('POST /messages', { status: 409, body: { code: 'destination', error: 'That changed.' } });
        api.answer('GET ', { body: { destinations: [THERE], lastChat: 7 } });
        await Promise.all([panel.send(), settle()]);
        expect(panel.problem).toBe('That changed.');
        expect(panel.text).toBe('Hello');
        expect(panel.target.label).toBe('There');
    });

    it('sends with Enter, and not with Shift+Enter or while a word is composed', async () => {
        await opened();
        panel.send = vi.fn();
        const press = (more: object) => { const event = new KeyboardEvent('keydown', { key: 'Enter', cancelable: true, ...more }); panel.keySend(event); return event; };
        expect(press({ shiftKey: true }).defaultPrevented).toBe(false);
        press({ isComposing: true });
        expect(panel.send).not.toHaveBeenCalled();
        expect(press({}).defaultPrevented).toBe(true);
        expect(panel.send).toHaveBeenCalledOnce();
    });

    it('does not send before it knows which chat is shown', async () => {
        panel = mount(assistantPanel());
        api.answer('GET /chats/7', 'silent');
        panel.toggle();
        panel.text = 'Hello';
        await settle();
        expect(panel.target).toBeTruthy();
        expect(panel.canSend).toBe(false);
    });

    it('waits for files, and holds the message while one has failed', async () => {
        await opened();
        panel.text = 'Look';
        api.answer('POST /files', { body: { id: 5, name: 'a.txt', kind: 'text', size: 3 } });
        const adding = panel.addFiles([new File(['abc'], 'a.txt', { type: 'text/plain' })]);
        expect(panel.canSend).toBe(false);
        void panel.send();
        vi.advanceTimersByTime(50);
        expect(panel.said).toBe('Your files are still on their way.');
        await Promise.all([adding, settle()]);
        expect(panel.canSend).toBe(true);
        panel.changed();
        expect(kept().files[0].id).toBe(5);
        api.answer('POST /files', { status: 400, body: { code: 'refused', error: 'This kind of file cannot be read.' } });
        await Promise.all([panel.addFiles([new File(['abc'], 'a.zip')]), settle()]);
        expect(panel.canSend).toBe(false);
        expect(panel.files[1].problem).toBe('This kind of file cannot be read.');
        panel.removeFile(panel.files[1]);
        expect(panel.canSend).toBe(true);
    });
});

it('takes files that are dragged over it, and leaves text to the message box', async () => {
    await opened();
    panel.addFiles = vi.fn();
    const drag = (type: string, types: string[]) => {
        const event: any = Object.assign(new Event(type, { cancelable: true }), { dataTransfer: { types, files: ['a file'] } });
        panel.dragged(event);
        return event.defaultPrevented;
    };
    expect(drag('dragover', ['text/plain'])).toBe(false);
    expect(panel.dropping).toBe(false);
    expect(drag('dragenter', ['Files'])).toBe(true);
    expect(panel.dropping).toBe(true);
    window.dispatchEvent(new Event('dragend'));
    expect(panel.dropping).toBe(false);
    expect(drag('drop', ['Files'])).toBe(true);
    expect(panel.addFiles).toHaveBeenCalledWith(['a file']);
});

it('leaves the end only when one scrolls up', async () => {
    await opened();
    const box = { scrollTop: 100 };
    panel.stick = true;
    panel.atEnd = () => false; // the answer has grown since
    panel.scrolled(box);
    expect(panel.stick).toBe(true);
    box.scrollTop = 40;
    panel.scrolled(box);
    expect(panel.stick).toBe(false);
    panel.atEnd = () => true;
    panel.scrolled(box);
    expect(panel.stick).toBe(true);
});

describe('following an answer', () => {
    const running = chat({ state: 'running' });

    it('shows it as it grows and then as it is stored', async () => {
        api.answer('GET /chats/7', { body: running }, { body: chat({ revision: 2, entries: [{ role: 'assistant', parts: [] }] }) });
        api.answer('GET /chats/7/updates',
            { body: { revision: 4, stored: 1, running: true, html: '<p>Hel</p>', steps: ['Read note Lasagne'] } }, 'silent');
        await opened();
        expect(panel.running).toBe(true);
        expect(panel.live).toEqual({ html: '<p>Hel</p>', steps: ['Read note Lasagne'] });
        expect(api.last('GET /chats/7/updates')!.route).toContain('after=4');
        api.answer('GET /chats/7/updates', { body: { revision: 5, stored: 2, running: false, html: '', steps: [] } });
        await Promise.all([panel.refresh(), settle()]);
        void panel.follow();
        await settle();
        expect(panel.running).toBe(false);
        expect(panel.chat.entries).toHaveLength(1);
        expect(panel.said).toBe('The assistant has answered.');
    });

    it('says when cards wait', async () => {
        await opened();
        panel.chat = chat({ entries: [{ parts: [{ card: { status: 'open' } }, { card: { status: 'open' } }] }] });
        expect(panel.ending()).toBe('The assistant waits for 2 decisions of yours.');
        panel.chat = chat({ state: 'failed' });
        expect(panel.ending()).toBe('The assistant could not finish.');
    });

    it('goes on after the connection was lost', async () => {
        api.answer('GET /chats/7', { body: running });
        api.answer('GET /chats/7/updates', 'offline', 'silent');
        await opened();
        expect(panel.connection).not.toBe('');
        await vi.advanceTimersByTimeAsync(3000);
        expect(api.routes().filter((route) => route.includes('/updates'))).toHaveLength(2);
    });

    it('stops asking when the sign-in ended, and says where to sign in', async () => {
        api.answer('GET /chats/7', { body: running });
        api.answer('GET /chats/7/updates', { status: 401, body: {} });
        await opened();
        await vi.advanceTimersByTimeAsync(10000);
        expect(api.routes().filter((route) => route.includes('/updates'))).toHaveLength(1);
        expect(panel.signedOut).toBe(true);
        expect(panel.signIn).toMatch(/^\/login\?next=/);
    });

    it('says how an answer ended that was there before it could be followed', async () => {
        await opened();
        api.answer('GET /chats/7', { body: chat({ revision: 3, entries: [{ parts: [] }] }) });
        await Promise.all([panel.refresh(), settle()]);
        expect(panel.said).toBe('The assistant has answered.');
        panel.said = '';
        await Promise.all([panel.refresh(), settle()]);
        expect(panel.said).toBe('');
        api.answer('POST /chats/7/continue', { body: {} });
        api.answer('GET /chats/7/updates', { body: { revision: 4, stored: 4, running: false } });
        api.answer('GET /chats/7', { body: chat({ revision: 4, state: 'failed' }) });
        await Promise.all([panel.carryOn(), settle()]);
        expect(panel.said).toBe('The assistant could not finish.');
    });

    it('goes on by itself when a tab is looked at again without a connection', async () => {
        api.answer('GET /chats/7', { body: running });
        api.answer('GET /chats/7/updates', 'silent');
        await opened();
        const state = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
        document.dispatchEvent(new Event('visibilitychange'));
        api.answer('GET /chats/7', 'offline', { body: chat({ revision: 2 }) });
        api.answer('GET /chats/7/updates', 'offline', { body: { revision: 9, stored: 2, running: false } });
        state.mockReturnValue('visible');
        document.dispatchEvent(new Event('visibilitychange'));
        await vi.advanceTimersByTimeAsync(6200);
        expect(panel.running).toBe(false);
        expect(panel.chat.revision).toBe(2);
        expect(panel.problem).toBe('');
        // The chat is read again once there is a connection, and the problem goes.
        api.answer('GET /chats/7', 'offline', { body: chat({ revision: 3 }) });
        await Promise.all([panel.refresh(), settle()]);
        expect(panel.problem).not.toBe('');
        window.dispatchEvent(new Event('online'));
        await settle();
        expect(panel.problem).toBe('');
    });

    it('holds no connection in a tab nobody sees', async () => {
        api.answer('GET /chats/7', { body: running });
        api.answer('GET /chats/7/updates', 'silent');
        await opened();
        const state = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
        document.dispatchEvent(new Event('visibilitychange'));
        expect(panel._following.signal.aborted).toBe(true);
        state.mockReturnValue('visible');
        document.dispatchEvent(new Event('visibilitychange'));
        await settle();
        expect(api.routes().filter((route) => route.includes('/updates'))).toHaveLength(2);
    });
});

describe('the list of chats', () => {
    it('deletes after a question, and leaves the chat that was shown', async () => {
        await opened();
        api.answer('GET /chats', { body: [{ id: 7, title: 'Recipes' }, { id: 8, title: 'Other' }] });
        api.answer('DELETE /chats/7', { body: {} });
        await panel.openChats();
        const event = { currentTarget: document.querySelector('button') };
        panel.$store.confirmDialog.ask.mockResolvedValueOnce(false);
        await panel.deleteChat(panel.chats[0], event);
        expect(panel.chats).toHaveLength(2);
        await panel.deleteChat(panel.chats[0], event);
        expect(panel.chats.map((row: any) => row.id)).toEqual([8]);
        expect(panel.chat).toBeNull();
        expect(panel.page).toBe('chats');
    });
});

it('offers the choice to go on once, after the last open card', () => {
    panel = mount(assistantPanel());
    const parts = [{ card: { status: 'open' } }, { card: { status: 'open' } }, { card: { status: 'denied' } }, {}];
    expect(parts.map((part) => panel.endsCards({ parts }, part))).toEqual([false, true, false, false]);
});
