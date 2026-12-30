// @vitest-environment happy-dom

// The review window: which messages it hears, what it says when the frame says nothing, and
// how a call is followed, stopped, finished and left.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { openAgentWindow } from './agentWindow.js';
import { fakeAgent, seconds, settle, theButton, theDialog, theLine } from './fakeAgent';

let agent: ReturnType<typeof fakeAgent>;
let opener: HTMLButtonElement;
let ended: any;

beforeEach(() => {
    vi.useFakeTimers();
    document.body.innerHTML = '<button id="opener">Read it</button>';
    opener = document.getElementById('opener') as HTMLButtonElement;
    opener.focus();
    agent = fakeAgent();
    agent.answer('prepare', { body: { id: 'r1' } });
    ended = undefined;
});

afterEach(async () => {
    // A window a test left open would go on listening.
    window.dispatchEvent(new Event('pagehide'));
    theDialog()?.querySelector<HTMLButtonElement>('[data-agent-cancel]')?.click();
    await settle();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    vi.useRealTimers();
});

function open(options: any = {}) {
    void openAgentWindow({
        plugin: 'contacts', body: async () => new FormData(), opener, mount: document.body, ...options,
    }).then((outcome: any) => { ended = outcome; });
}

/** Up to the frame showing the request, ready to be sent. */
async function review(options: any = {}) {
    open(options);
    await settle();
    agent.say({ type: 'state', state: 'ready' });
}

async function sending() {
    agent.answer('send', { body: { state: 'sending' } });
    agent.answer('state', { body: { state: 'sending', seconds: 2 } });
    await review();
    agent.say({ type: 'send', token: 't1' });
    await settle();
}

const escape = (target: Element = theDialog()) => {
    const event = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true });
    target.dispatchEvent(event);
    return event;
};

describe('opening', () => {
    it('is there at once, labelled, modal, with a line and Cancel, before anything is uploaded', () => {
        const show = vi.spyOn(HTMLDialogElement.prototype, 'showModal');
        open({ body: () => new Promise(() => {}) });
        const dialog = theDialog();
        expect(show).toHaveBeenCalledOnce();
        expect(dialog.getAttribute('aria-modal')).toBe('true');
        expect(document.getElementById(dialog.getAttribute('aria-labelledby')!)!.textContent).toBe('Ask an AI');
        expect(document.getElementById(dialog.getAttribute('aria-describedby')!)!.textContent).toBe('Preparing…');
        expect(theLine()).toBe('Preparing…');
        expect(theButton('Cancel')).toBeTruthy();
        expect(agent.calls).toHaveLength(0);
        // Not on Cancel: the key that opened the window would press it.
        expect(document.activeElement!.textContent).toBe('Ask an AI');
    });

    it('loads the review once the request is prepared, and gives way to it', async () => {
        open();
        await settle();
        expect(agent.frame.src).toContain('/v1/plugins/contacts/agent/review?id=r1');
        expect(agent.frame.title).not.toBe('');
        expect(theLine()).toBe('Preparing…');
        agent.say({ type: 'state', state: 'ready' });
        expect(theLine()).toBeNull();
        expect(document.activeElement).toBe(agent.frame);
    });

    it('says what the server refuses, as it stands, and ends as cancelled', async () => {
        agent.answer('prepare', { status: 403, body: { error: 'Asking an AI needs a secure connection.', code: 'plain_http' } });
        open();
        await settle();
        expect(theLine()).toBe('Asking an AI needs a secure connection.');
        expect(agent.frame).toBeUndefined();
        expect(theButton('Try again')).toBeUndefined();
        theButton('Close').click();
        await settle();
        expect(ended).toEqual({ status: 'cancelled' });
        expect(agent.count('discard')).toBe(0);
    });

    it('blames the browser where the page is secure all the same', async () => {
        vi.stubGlobal('isSecureContext', true);
        agent.answer('prepare', { status: 403, body: { error: 'Asking an AI needs a secure connection.', code: 'plain_http' } });
        open();
        await settle();
        expect(theLine()).toBe('This browser is too old for this.');
    });

    it('says a sentence of its own when the body cannot be made', async () => {
        open({ body: async () => { throw new Error('These files are too large.'); } });
        await settle();
        expect(theLine()).toBe('These files are too large.');
        expect(agent.count('prepare')).toBe(0);
    });

    it('offers to upload again after a lost connection, without making the body twice', async () => {
        const body = vi.fn(async () => new FormData());
        agent.answer('prepare', 'offline', { body: { id: 'r1' } });
        open({ body });
        await settle();
        expect(theLine()).toBe('No connection.');
        await seconds(60);
        expect(agent.count('prepare')).toBe(1);
        theButton('Try again').click();
        await settle();
        expect(agent.count('prepare')).toBe(2);
        expect(body).toHaveBeenCalledOnce();
        expect(agent.frame.src).toContain('id=r1');
    });

    it('ends as expired when the conversation is no longer kept', async () => {
        const gone = 'This conversation is no longer kept. Start again from the beginning.';
        agent.answer('prepare', { status: 410, body: { error: gone, code: 'expired' } });
        open();
        await settle();
        expect(theLine()).toBe(gone);
        theButton('Close').click();
        await settle();
        expect(ended).toEqual({ status: 'expired' });
    });
});

describe('messages', () => {
    it('hears only its own frame', async () => {
        open();
        await settle();
        agent.say({ type: 'state', state: 'ready' }, window);
        agent.say({ type: 'state', state: 'ready' }, null);
        expect(theLine()).toBe('Preparing…');
        agent.say({ type: 'state', state: 'ready' });
        agent.say({ type: 'send', token: 'forged' }, window);
        agent.say({ type: 'cancel' }, window);
        await settle();
        expect(agent.count('send')).toBe(0);
        expect(theDialog()).toBeTruthy();
    });

    it.each([
        ['another protocol', { mahAgent: 2, type: 'send', token: 't1' }],
        ['no token', { type: 'send' }],
        ['an empty token', { type: 'send', token: '' }],
        ['a token that is no string', { type: 'send', token: { a: 1 } }],
        ['a finish nobody asked for', { type: 'finish' }],
        ['a type that does not exist', { type: 'approve' }],
    ])('ignores %s', async (_what, message) => {
        await review();
        const before = agent.calls.length;
        agent.say(message);
        await settle();
        expect(agent.calls.length).toBe(before);
        expect(theDialog()).toBeTruthy();
    });

    it('survives data that is no message at all', async () => {
        await review();
        const event = new Event('message');
        Object.assign(event, { data: null, source: agent.frameWindow });
        window.dispatchEvent(event);
        expect(theDialog()).toBeTruthy();
    });

    it('hears nothing once it is closed', async () => {
        await review();
        agent.say({ type: 'cancel' });
        await settle();
        expect(ended).toEqual({ status: 'cancelled' });
        const before = agent.calls.length;
        agent.say({ type: 'send', token: 't1' });
        agent.say({ type: 'state', state: 'answered' });
        await seconds(5);
        expect(agent.calls.length).toBe(before);
    });

    it('takes one press and not a second', async () => {
        await sending();
        agent.say({ type: 'send', token: 't2' });
        await settle();
        expect(agent.count('send')).toBe(1);
    });

    it('takes the height the frame reports, if it is one', async () => {
        await review();
        const height = () => theDialog().style.getPropertyValue('--agent-frame-height');
        agent.say({ type: 'resize', height: 612.4 });
        expect(height()).toBe('613px');
        for (const wrong of [-1, 0, NaN, Infinity, '900px', null]) agent.say({ type: 'resize', height: wrong });
        expect(height()).toBe('613px');
    });
});

describe('a frame that says nothing', () => {
    it.each([
        [{ status: 401, body: { error: 'not authenticated' } }, 'You have been signed out. Sign in and start again.'],
        [{ status: 403, body: {} }, 'Your account may not do this. If you have signed in again since, reload the page.'],
        [{ status: 500, body: { error: 'x' } }, 'This cannot be shown (500).'],
        [{ status: 404 }, 'This cannot be shown (404).'],
    ])('says why, and does not try again: %j', async (answer, sentence) => {
        agent.answer('state', answer as any);
        open();
        await settle();
        await seconds(1.9);
        expect(agent.count('state')).toBe(0);
        await seconds(0.2);
        expect(theLine()).toBe(sentence);
        expect(agent.frame.hidden).toBe(true);
        await seconds(120);
        expect(agent.count('state')).toBe(1);
        theButton('Close').click();
        await settle();
        expect(ended).toEqual({ status: 'cancelled' });
    });

    it.each([
        ['offline', 'No connection. Trying again…'],
        [{ status: 503, body: { error: 'busy', code: 'busy' } }, 'The server is busy. Trying again…'],
    ])('tries again while it is %j, with growing pauses, and then loads the frame anew', async (answer, sentence) => {
        agent.answer('state', answer as any);
        open();
        await settle();
        await seconds(2);
        expect(theLine()).toBe(sentence);
        expect(theButton('Cancel')).toBeTruthy();
        const at = [];
        for (let second = 1; second <= 14; second++) {
            const before = agent.count('state');
            await seconds(1);
            if (agent.count('state') > before) at.push(second);
        }
        expect(at).toEqual([2, 6, 14]);
        agent.answer('state', { body: { state: 'ready' } });
        window.dispatchEvent(new Event('online'));
        await settle();
        expect(agent.frameWindow.location.replace).toHaveBeenCalledOnce();
        expect(agent.frame.hidden).toBe(false);
        agent.say({ type: 'state', state: 'ready' });
        expect(theLine()).toBeNull();
    });

    it('waits for a frame that is still loading, and gives up on one that loaded and is mute', async () => {
        agent.answer('state', { body: { state: 'ready' } });
        open();
        await settle();
        await seconds(6);
        expect(theLine()).toBe('Preparing…');
        agent.frame.dispatchEvent(new Event('load'));
        await seconds(2);
        expect(theLine()).toBe('This cannot be shown.');
    });

    it('can be cancelled meanwhile', async () => {
        agent.answer('state', 'offline');
        open();
        await settle();
        await seconds(2);
        theButton('Cancel').click();
        await settle();
        expect(ended).toEqual({ status: 'cancelled' });
        expect(agent.count('discard')).toBe(1);
    });
});

describe('the call', () => {
    it('sends the token of the press, tells the frame, and asks every two seconds until there is an answer', async () => {
        await sending();
        expect(agent.last('send')!.body).toEqual({ id: 'r1', token: 't1' });
        expect(agent.frameWindow.postMessage).toHaveBeenCalledWith({ mahAgent: 1, type: 'sending' }, '*');
        await seconds(6);
        expect(agent.count('state')).toBe(3);
        agent.answer('state', { body: { state: 'answered' } });
        agent.answer('finish', { body: { result: { fields: { name: 'Ada' } }, conversation: 'c1' } });
        await seconds(2);
        expect(ended).toEqual({ status: 'done', result: { fields: { name: 'Ada' } }, conversation: 'c1' });
        expect(theDialog()).toBeNull();
        expect(document.activeElement).toBe(opener);
        expect(agent.last('discard')).toMatchObject({ body: { id: 'r1' }, keepalive: true });
        await seconds(30);
        expect(agent.count('state')).toBe(4);
    });

    it('sends the same token again when the answer to it is lost', async () => {
        agent.answer('send', 'offline', { body: { state: 'sending' } });
        await review();
        agent.say({ type: 'send', token: 't1' });
        await settle();
        expect(theLine()).toBe('No connection. Trying again…');
        await seconds(2);
        expect(agent.calls.filter((call) => call.route === 'send').map((call) => call.body.token)).toEqual(['t1', 't1']);
        expect(theLine()).toBeNull();
    });

    it('goes on asking through a lost connection, and at once when it or the page is back', async () => {
        await sending();
        agent.answer('state', 'offline');
        await seconds(2);
        expect(theLine()).toBe('No connection. Trying again…');
        expect(agent.frame.hidden).toBe(false);
        await seconds(2 + 4 + 8);
        const before = agent.count('state');
        agent.answer('state', { body: { state: 'sending', seconds: 20 } });
        window.dispatchEvent(new Event('online'));
        await settle();
        expect(agent.count('state')).toBe(before + 1);
        expect(theLine()).toBeNull();
        document.dispatchEvent(new Event('visibilitychange'));
        await settle();
        expect(agent.count('state')).toBe(before + 2);
        // Back to every two seconds.
        await seconds(2);
        expect(agent.count('state')).toBe(before + 3);
    });

    it('takes a question that hangs for a lost connection', async () => {
        await sending();
        agent.answer('state', 'silent');
        await seconds(2);
        await seconds(15);
        expect(theLine()).toBe('No connection. Trying again…');
    });

    it('loads the review again when the call failed, without a history entry', async () => {
        await sending();
        const src = agent.frame.src;
        agent.answer('state', { body: { state: 'ready' } });
        await seconds(2);
        expect(agent.frame.src).toBe(src);
        expect(agent.frames).toHaveLength(1);
        expect(agent.frameWindow.location.replace).toHaveBeenCalledWith(src);
        agent.say({ type: 'state', state: 'ready' });
        agent.answer('send', { body: { state: 'sending' } });
        agent.say({ type: 'send', token: 't2' });
        await settle();
        expect(agent.last('send')!.body.token).toBe('t2');
    });

    it('loads the review again when the token is no longer good', async () => {
        agent.answer('send', { body: { state: 'ready' } });
        await review();
        agent.say({ type: 'send', token: 'old' });
        await settle();
        expect(agent.frameWindow.location.replace).toHaveBeenCalledOnce();
    });

    it('says why a request is gone, or lets the review say it', async () => {
        await sending();
        agent.answer('state', { body: { state: 'gone' } });
        await seconds(2);
        expect(agent.frameWindow.location.replace).toHaveBeenCalledOnce();
        agent.say({ type: 'state', state: 'sending' });
        agent.answer('state', { body: { state: 'gone', error: 'Contacts was updated. Start again.' } });
        await seconds(2);
        expect(theLine()).toBe('Contacts was updated. Start again.');
        expect(theButton('Close')).toBeTruthy();
    });

    it('ends as expired when that is why it cannot be sent', async () => {
        agent.answer('send', { status: 409, body: { error: 'That provider is no longer on offer.', code: 'expired' } });
        await review();
        agent.say({ type: 'send', token: 't1' });
        await settle();
        expect(theLine()).toBe('That provider is no longer on offer.');
        theButton('Close').click();
        await settle();
        expect(ended).toEqual({ status: 'expired' });
    });

    it('follows a call that was already running when the frame loaded', async () => {
        agent.answer('state', { body: { state: 'sending', seconds: 5 } });
        open();
        await settle();
        agent.say({ type: 'state', state: 'sending' });
        await seconds(4);
        expect(agent.count('state')).toBe(2);
    });
});

describe('stopping', () => {
    it.each([
        ['the frame\'s Stop', () => agent.say({ type: 'stop' })],
        ['the frame\'s Escape', () => agent.say({ type: 'cancel' })],
        ['Escape in the window', () => escape()],
        ['Back', () => theDialog().dispatchEvent(new Event('cancel', { cancelable: true }))],
    ])('%s stops the call and keeps the request', async (_what, press) => {
        await sending();
        agent.answer('stop', { body: { state: 'ready' } });
        press();
        await settle();
        expect(agent.count('stop')).toBe(1);
        expect(agent.count('discard')).toBe(0);
        expect(agent.frameWindow.postMessage).toHaveBeenLastCalledWith({ mahAgent: 1, type: 'stopped' }, '*');
        expect(agent.frameWindow.location.replace).toHaveBeenCalledOnce();
        expect(theDialog()).toBeTruthy();
        expect(ended).toBeUndefined();
    });

    it('waits for a send that is on its way: a stop that overtook it would stop nothing', async () => {
        agent.answer('send', 'silent');
        agent.answer('stop', { body: { state: 'ready' } });
        await review();
        agent.say({ type: 'send', token: 't1' });
        await settle();
        agent.say({ type: 'stop' });
        await settle();
        expect(agent.count('stop')).toBe(0);
        await seconds(15);
        expect(agent.count('stop')).toBe(1);
        expect(agent.count('send')).toBe(1);
    });

    it('goes on trying to stop without a connection', async () => {
        await sending();
        agent.answer('stop', 'offline', { body: { state: 'ready' } });
        agent.say({ type: 'stop' });
        agent.say({ type: 'stop' });
        await settle();
        expect(agent.count('stop')).toBe(1);
        expect(theLine()).toBe('No connection. Trying again…');
        await seconds(2);
        expect(agent.count('stop')).toBe(2);
        expect(agent.frameWindow.location.replace).toHaveBeenCalledOnce();
    });

    it('takes an answer that came before the stop', async () => {
        await sending();
        agent.answer('stop', { body: { state: 'answered' } });
        agent.answer('finish', { body: { result: { reply: 'x' }, conversation: 'c1' } });
        agent.say({ type: 'stop' });
        await settle();
        agent.say({ type: 'state', state: 'answered' });
        await settle();
        expect(ended.status).toBe('done');
    });

    it('stays when the browser closes the dialog by itself during a call', async () => {
        await sending();
        agent.answer('stop', { body: { state: 'ready' } });
        theDialog().close();
        expect(theDialog().open).toBe(true);
        await settle();
        expect(agent.count('stop')).toBe(1);
        expect(ended).toBeUndefined();
    });
});

describe('finishing', () => {
    async function answered(...finish: any[]) {
        agent.answer('finish', ...finish);
        open();
        await settle();
        agent.say({ type: 'state', state: 'answered' });
        await settle();
    }

    it('tries again after a lost connection', async () => {
        await answered('offline', { status: 503 }, { body: { result: { reply: 'x' }, conversation: 'c1' } });
        expect(theLine()).toBe('No connection. Trying again…');
        await seconds(2);
        expect(theLine()).toBe('The server is busy. Trying again…');
        await seconds(4);
        expect(ended).toEqual({ status: 'done', result: { reply: 'x' }, conversation: 'c1' });
    });

    it.each([[{ next: true }], [{ failed: true }], [{ gone: true }]])('loads the review again on %j', async (body) => {
        await answered({ body });
        expect(agent.frameWindow.location.replace).toHaveBeenCalledOnce();
        expect(theDialog()).toBeTruthy();
    });

    it('runs `done` again when the person asks for it, and only then', async () => {
        await answered({ body: { failed: true } }, { body: { result: { reply: 'x' }, conversation: 'c1' } });
        agent.say({ type: 'state', state: 'done_failed' });
        await seconds(30);
        expect(agent.count('finish')).toBe(1);
        agent.say({ type: 'finish' });
        await settle();
        expect(ended.status).toBe('done');
        expect(agent.count('send')).toBe(0);
    });

    it('does not fall for a slip of Escape, and says so with a Cancel when it takes long', async () => {
        await answered('silent');
        escape();
        expect(theDialog()).toBeTruthy();
        await seconds(2);
        expect(theLine()).toBe('The answer is there. One moment…');
        theButton('Cancel').click();
        await settle();
        expect(ended).toEqual({ status: 'cancelled' });
    });

    it('does not ask for ever where the server fails', async () => {
        await answered({ status: 500 }, { body: { result: { reply: 'x' }, conversation: 'c1' } });
        expect(theLine()).toBe('This cannot be shown (500).');
        await seconds(120);
        expect(agent.count('finish')).toBe(1);
        theButton('Try again').click();
        await settle();
        expect(ended.status).toBe('done');
    });

    it('shows what the caller has against a result', async () => {
        agent.answer('finish', { body: { result: { reply: 'x' }, conversation: 'c1' } });
        open({ objection: (result: any) => (result.redirect ? '' : 'It names no page.') });
        await settle();
        agent.say({ type: 'state', state: 'answered' });
        await settle();
        expect(theLine()).toBe('It names no page.');
        theButton('Close').click();
        await settle();
        expect(ended).toEqual({ status: 'cancelled' });
    });
});

describe('leaving', () => {
    it('Cancel at each stage ends as cancelled, forgets the request and gives focus back', async () => {
        const stages: [string, () => Promise<void>, number][] = [
            ['the pictures are scaled', async () => { open({ body: () => new Promise(() => {}) }); await settle(); }, 0],
            ['the upload', async () => { agent.answer('prepare', 'silent'); open(); await settle(); }, 0],
            ['the frame loads', async () => { open(); await settle(); }, 1],
            ['the review', async () => { await review(); }, 1],
        ];
        for (const [stage, go, discards] of stages) {
            agent.answer('prepare', { body: { id: 'r1' } });
            agent.calls.length = 0;
            ended = undefined;
            opener.focus();
            await go();
            if (stage === 'the review') agent.say({ type: 'cancel' });
            else theButton('Cancel').click();
            await settle();
            expect(ended, stage).toEqual({ status: 'cancelled' });
            expect(agent.count('discard'), stage).toBe(discards);
            expect(theDialog(), stage).toBeNull();
            expect(document.activeElement, stage).toBe(opener);
        }
    });

    it('does nothing with an upload that ends after Cancel', async () => {
        let finish: (body: FormData) => void = () => {};
        open({ body: () => new Promise((resolve) => { finish = resolve; }) });
        theButton('Cancel').click();
        finish(new FormData());
        await settle();
        expect(agent.calls).toHaveLength(0);
    });

    it('keeps its keys from the page and from a dialog it stands in', async () => {
        await review();
        const outside = vi.fn();
        document.addEventListener('keydown', outside);
        const event = escape();
        document.removeEventListener('keydown', outside);
        expect(outside).not.toHaveBeenCalled();
        expect(event.defaultPrevented).toBe(true);
        await settle();
        expect(ended).toEqual({ status: 'cancelled' });
    });

    it('stops the call when the page goes, in a request that outlives it', async () => {
        await sending();
        const hide = (persisted: boolean) => window.dispatchEvent(Object.assign(new Event('pagehide'), { persisted }));
        hide(true);
        expect(agent.last('stop')).toMatchObject({ body: { id: 'r1' }, keepalive: true, method: 'POST' });
        // The page came back from the browser's cache: ask at once how things stand.
        agent.answer('state', { body: { state: 'ready' } });
        window.dispatchEvent(new Event('pageshow'));
        await settle();
        expect(agent.frameWindow.location.replace).toHaveBeenCalledOnce();
        hide(false);
        expect(agent.last('discard')).toMatchObject({ body: { id: 'r1' }, keepalive: true });
    });

    it('takes no focus out of the window for a press beside it', async () => {
        await review();
        const press = new MouseEvent('mousedown', { bubbles: true, cancelable: true });
        theDialog().dispatchEvent(press);
        expect(press.defaultPrevented).toBe(true);
    });
});
