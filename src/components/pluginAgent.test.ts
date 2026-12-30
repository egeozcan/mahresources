// @vitest-environment happy-dom

// A plugin's AI request from the page's side: the data-mah-agent form, window.mahAgent, the
// press before the bundle has run, and what becomes of a result.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { runAgentAction, setupPluginAgent } from './pluginAgent.js';
import { fakeAgent, settle, theButton, theDialog, theLine } from './pluginAgent/fakeAgent';

const mahAgent = () => (window as any).mahAgent;

/** The layout's inline script, as the page runs it before the bundle. */
const inlineScript = () => {
    const layout = readFileSync(join(__dirname, '../../templates/layouts/base.tpl'), 'utf8');
    return layout.split('<script>').map((part) => part.split('</script>')[0]).find((script) => script.includes('mahAgentHeld'))!;
};

let agent: ReturnType<typeof fakeAgent>;
let error: ReturnType<typeof vi.spyOn>;
let assign: ReturnType<typeof vi.spyOn>;

beforeAll(() => {
    // Both listen for as long as the page lives, so once for all tests.
    new Function(inlineScript())();
});

beforeEach(() => {
    vi.useFakeTimers();
    document.body.innerHTML = '';
    (window as any).mahAnnounce = vi.fn();
    agent = fakeAgent();
    agent.answer('prepare', { body: { id: 'r1' } });
    error = vi.spyOn(console, 'error').mockImplementation(() => {});
    assign = vi.spyOn(window.location, 'assign').mockImplementation(() => {});
});

afterEach(async () => {
    theDialog()?.querySelector<HTMLButtonElement>('[data-agent-cancel]')?.click();
    await settle();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    vi.useRealTimers();
});

function submit(form: HTMLFormElement, submitter: HTMLElement | null = form.querySelector('button')) {
    submitter?.focus();
    const event = Object.assign(new Event('submit', { bubbles: true, cancelable: true }), { submitter });
    form.dispatchEvent(event);
    return event;
}

/** The answer is there, and `done` gave this. */
async function answer(result: unknown, conversation = 'c1') {
    agent.answer('finish', { body: { result, conversation } });
    await settle();
    agent.say({ type: 'state', state: 'answered' });
    await settle();
}

const page = (attributes = 'data-mah-agent-fill="#contact"') => {
    document.body.innerHTML = `
        <form id="ask" data-mah-agent="contacts:business-card" ${attributes}>
            <input type="file" name="card"><input name="note" value="hello"><button>Read it</button>
        </form>
        <form id="contact" hidden><input type="hidden" name="id" value="7"><input name="name"><input name="phone"></form>`;
    return document.getElementById('ask') as HTMLFormElement;
};

const sent = (route = 'prepare') => agent.last(route)!.body as FormData;

describe('a press before the bundle has run', () => {
    // First, while window.mahAgent does not exist yet.
    it('is held, and taken up with the button and the file', async () => {
        const form = page();
        const card = new DataTransfer();
        card.items.add(new File(['x'], 'card.jpg', { type: 'image/jpeg' }));
        form.querySelector<HTMLInputElement>('[type=file]')!.files = card.files;
        expect(mahAgent()).toBeUndefined();
        expect(submit(form).defaultPrevented).toBe(true);
        expect(submit(document.getElementById('contact') as HTMLFormElement, null).defaultPrevented).toBe(false);
        expect(theDialog()).toBeNull();

        setupPluginAgent();
        await settle();
        expect(theDialog()).toBeTruthy();
        expect(sent().getAll('file')).toHaveLength(1);
        expect((window as any).mahAgentHeld).toBeUndefined();
        theButton('Cancel').click();
        expect(document.activeElement).toBe(form.querySelector('button'));
    });

    it('is no longer held once the bundle is there, and starts one request', async () => {
        submit(page());
        await settle();
        expect((window as any).mahAgentHeld).toBeUndefined();
        expect(agent.count('prepare')).toBe(1);
    });
});

describe('a form', () => {
    it('sends the fields, files, resources and the conversation of the task', async () => {
        const form = page('data-mah-agent-resources="12,15" data-mah-agent-conversation="c0"');
        const card = new DataTransfer();
        card.items.add(new File(['x'], 'card.jpg', { type: 'image/jpeg' }));
        form.querySelector<HTMLInputElement>('[type=file]')!.files = card.files;
        expect(submit(form).defaultPrevented).toBe(true);
        await settle();
        expect(agent.last('prepare')!.url).toContain('/v1/plugins/contacts/agent/prepare');
        const body = sent();
        // The fields come before the files, so that the server can refuse without reading those.
        expect([...body.keys()]).toEqual(['task', 'conversation', 'params', 'resources', 'file_fields', 'file']);
        expect(body.get('task')).toBe('business-card');
        expect(body.get('conversation')).toBe('c0');
        expect(JSON.parse(body.get('params') as string)).toEqual({ note: 'hello' });
        expect(body.get('resources')).toBe('12,15');
        expect(JSON.parse(body.get('file_fields') as string)).toEqual(['card']);
        expect((body.get('file') as File).name).toBe('card.jpg');
    });

    it('leaves a submit alone that a listener of the page refused, and other forms', async () => {
        const form = page();
        form.addEventListener('submit', (event) => event.preventDefault(), { once: true });
        submit(form);
        expect(submit(document.getElementById('contact') as HTMLFormElement, null).defaultPrevented).toBe(false);
        await settle();
        expect(theDialog()).toBeNull();
    });

    it('fills the other form, focuses it and says so', async () => {
        submit(page());
        await answer({ fields: { id: '99', name: 'Ada', phone: null } });
        const contact = document.getElementById('contact') as HTMLFormElement;
        expect(contact.hidden).toBe(false);
        expect([...contact.querySelectorAll('input')].map((input) => input.value)).toEqual(['7', 'Ada', '']);
        // Once the page's script has had time to follow.
        await vi.waitFor(() => expect(document.activeElement).toBe(contact.querySelector('[name=name]')));
        expect((window as any).mahAnnounce).toHaveBeenCalledWith('Filled in. Check it before you save.');
        expect(assign).not.toHaveBeenCalled();
        expect(error).not.toHaveBeenCalled();
    });

    it('fires mah-agent-done first, and does nothing itself when that is taken', async () => {
        const form = page();
        const heard: any[] = [];
        const listen = (event: Event) => { heard.push((event as CustomEvent).detail); event.preventDefault(); };
        document.addEventListener('mah-agent-done', listen);
        submit(form);
        await answer({ fields: { name: 'Ada' }, redirect: '/x' });
        document.removeEventListener('mah-agent-done', listen);
        expect(heard).toEqual([{ result: { fields: { name: 'Ada' }, redirect: '/x' }, conversation: 'c1' }]);
        expect((document.getElementById('contact') as HTMLFormElement).hidden).toBe(true);
        expect(assign).not.toHaveBeenCalled();
    });

    it('follows a redirect to a path of this server', async () => {
        submit(page());
        await answer({ redirect: '/plugins/contacts/draft?id=1' });
        expect(assign).toHaveBeenCalledWith(`${window.location.origin}/plugins/contacts/draft?id=1`);
        expect(error).not.toHaveBeenCalled();
    });

    it.each(['//example.org', '/\\example.org', 'javascript:alert(1)', 'https://example.org/x'])('refuses a redirect to %s', async (redirect) => {
        submit(page());
        await answer({ redirect });
        expect(assign).not.toHaveBeenCalled();
        expect(error).toHaveBeenCalledOnce();
    });

    it.each([[{ reply: 'x' }], [null], [{ fields: 'x' }]])('says on the console that nothing happens with %j', async (result) => {
        submit(page());
        await answer(result);
        expect(error).toHaveBeenCalledOnce();
    });

    it.each(['', 'data-mah-agent-fill="#nothing"'])('says on the console that there is no form to fill: %s', async (attributes) => {
        submit(page(attributes));
        await answer({ fields: { name: 'Ada' } });
        expect(error).toHaveBeenCalledOnce();
    });

    it('fires mah-agent-expired when the conversation is no longer kept', async () => {
        const form = page('data-mah-agent-conversation="old"');
        const expired = vi.fn();
        document.addEventListener('mah-agent-expired', expired, { once: true });
        agent.answer('prepare', { status: 410, body: { error: 'This conversation is no longer kept.', code: 'expired' } });
        submit(form);
        await settle();
        expect(theLine()).toBe('This conversation is no longer kept.');
        theButton('Close').click();
        await settle();
        expect(expired).toHaveBeenCalledOnce();
        expect(document.activeElement).toBe(form.querySelector('button'));
    });

    it('fires nothing when it was cancelled', async () => {
        const form = page();
        const heard = vi.fn();
        form.addEventListener('mah-agent-done', heard);
        form.addEventListener('mah-agent-expired', heard);
        submit(form);
        await settle();
        agent.say({ type: 'state', state: 'ready' });
        agent.say({ type: 'cancel' });
        await settle();
        expect(heard).not.toHaveBeenCalled();
        expect(document.activeElement).toBe(form.querySelector('button'));
    });

    it('says before any upload that the files are too large', async () => {
        const form = page();
        const big = new File(['x'], 'scan.pdf', { type: 'application/pdf' });
        Object.defineProperty(big, 'size', { value: 25 * 1024 * 1024 });
        const card = new DataTransfer();
        card.items.add(big);
        form.querySelector<HTMLInputElement>('[type=file]')!.files = card.files;
        submit(form);
        await settle();
        expect(theLine()).toMatch(/too large/);
        expect(agent.calls).toHaveLength(0);
    });

    it('reports a task that is written wrongly', async () => {
        const form = page();
        form.dataset.mahAgent = 'business-card';
        expect(submit(form).defaultPrevented).toBe(true);
        await settle();
        expect(error.mock.calls[0][0]).toBeInstanceOf(TypeError);
        expect(theDialog()).toBeNull();
    });
});

describe('a form in a dialog of the plugin', () => {
    const inModal = () => {
        const form = page();
        document.body.innerHTML = `<div id="modal" role="dialog" aria-modal="true">${form.outerHTML}</div><div id="other"></div>`;
        return document.getElementById('ask') as HTMLFormElement;
    };

    it('opens the window on top of that dialog, inside it', async () => {
        const form = inModal();
        submit(form);
        await settle();
        expect(theDialog().parentElement!.id).toBe('modal');
        theButton('Cancel').click();
        expect(document.activeElement).toBe(form.querySelector('button'));
    });

    it('opens nothing beside another dialog', async () => {
        const form = inModal();
        document.getElementById('other')!.innerHTML = '<div role="dialog" aria-modal="true"></div>';
        submit(form);
        await settle();
        expect(theDialog()).toBeNull();
        expect(error.mock.calls[0][0]).toBeInstanceOf(TypeError);
    });
});

describe('mahAgent.run', () => {
    const run = (...args: any[]) => mahAgent().run(...args);

    it('answers status, result and conversation', async () => {
        const button = document.body.appendChild(document.createElement('button'));
        button.focus();
        const files = [new File(['x'], 'a.jpg'), new File(['y'], 'b.txt')];
        const outcome = run('contacts:business-card', { params: { note: 'n', deep: [1] }, files, resources: [12], conversation: 'c0' });
        await answer({ fields: { name: 'Ada' } });
        await expect(outcome).resolves.toEqual({ status: 'done', result: { fields: { name: 'Ada' } }, conversation: 'c1' });
        const body = sent();
        expect(JSON.parse(body.get('params') as string)).toEqual({ note: 'n', deep: [1] });
        expect(body.get('file_fields')).toBe('["",""]');
        expect(body.getAll('file').map((file) => (file as File).name)).toEqual(['a.jpg', 'b.txt']);
        // The page's script decides what becomes of it.
        expect(assign).not.toHaveBeenCalled();
        expect(document.activeElement).toBe(button);
    });

    it('sends no more than it was given', async () => {
        const outcome = run('contacts:business-card');
        await settle();
        expect([...sent().keys()]).toEqual(['task', 'params']);
        theButton('Cancel').click();
        await expect(outcome).resolves.toEqual({ status: 'cancelled' });
    });

    it('does not reject for what the person saw', async () => {
        agent.answer('prepare', { status: 422, body: { error: 'Contacts could not prepare this.', code: 'author' } });
        const outcome = run('contacts:business-card');
        await settle();
        expect(theButton('Try again')).toBeTruthy();
        theButton('Cancel').click();
        await expect(outcome).resolves.toEqual({ status: 'cancelled' });
    });

    it.each([
        ['an unknown option', ['a:b', { param: {} }]],
        ['a name without a task', ['contacts']],
        ['no name', []],
        ['params that are no object', ['a:b', { params: [1] }]],
        ['a file that is none', ['a:b', { files: ['x.jpg'] }]],
        ['a resource that is no id', ['a:b', { resources: ['12'] }]],
    ])('rejects %s with a TypeError and opens nothing', async (_what, args) => {
        await expect(run(...args)).rejects.toBeInstanceOf(TypeError);
        expect(theDialog()).toBeNull();
    });

    it('rejects a second one while the first is open, and takes one after it', async () => {
        const first = run('contacts:business-card');
        await expect(run('contacts:business-card')).rejects.toBeInstanceOf(TypeError);
        await settle();
        expect(agent.count('prepare')).toBe(1);
        theButton('Cancel').click();
        await first;
        const second = run('contacts:business-card');
        expect(theDialog()).toBeTruthy();
        theButton('Cancel').click();
        await expect(second).resolves.toEqual({ status: 'cancelled' });
    });

    it('rejects while another dialog is open, and opens on the one its button stands in', async () => {
        document.body.innerHTML = '<div id="modal" role="dialog" aria-modal="true"><button>Ask</button></div>';
        await expect(run('contacts:business-card')).rejects.toBeInstanceOf(TypeError);
        // Safari does not focus the button of a click.
        const button = document.querySelector('button')!;
        button.dispatchEvent(new MouseEvent('click', { bubbles: true }));
        (document.activeElement as HTMLElement | null)?.blur?.();
        const outcome = run('contacts:business-card');
        expect(theDialog().parentElement!.id).toBe('modal');
        theButton('Cancel').click();
        await outcome;
        expect(document.activeElement).toBe(button);
    });
});

describe('mahAgent.pickResources', () => {
    let opened: any;

    beforeEach(() => {
        opened = null;
        (window as any).Alpine = { store: () => ({ open: (options: any) => { opened = options; } }) };
    });

    it('opens the resource picker for what the task takes, and answers the ids', async () => {
        const picked = mahAgent().pickResources({ accept: ['image', 'pdf'], max: 2 });
        expect(opened).toMatchObject({ entityType: 'resource', multiSelect: true, maximum: 2 });
        expect(opened.lockedFilters.content_types).toEqual(expect.arrayContaining(['image/jpeg', 'application/pdf']));
        expect(opened.lockedFilters.content_types.join()).not.toContain('text/');
        opened.onConfirm([12, 15]);
        opened.onClose();
        await vi.advanceTimersByTimeAsync(1);
        await expect(picked).resolves.toEqual([12, 15]);
    });

    it('answers none when it was closed, takes one where one is wanted, and filters nothing by itself', async () => {
        const picked = mahAgent().pickResources({ max: 1 });
        expect(opened.multiSelect).toBe(false);
        expect(opened.lockedFilters.content_types).toEqual([]);
        opened.onClose();
        await vi.advanceTimersByTimeAsync(1);
        await expect(picked).resolves.toEqual([]);
    });

    it('answers only once the picker is off the screen, so that the page can go on with run', async () => {
        const picked = mahAgent().pickResources();
        document.body.innerHTML = '<div id="picker" role="dialog" aria-modal="true"></div>';
        opened.onConfirm([3]);
        opened.onClose();
        const settled = vi.fn();
        void picked.then(settled);
        await vi.advanceTimersByTimeAsync(100);
        expect(settled).not.toHaveBeenCalled();
        document.getElementById('picker')!.style.display = 'none';
        await vi.advanceTimersByTimeAsync(20);
        expect(settled).toHaveBeenCalledWith([3]);
    });

    it.each([[{ accept: 'video' }], [{ accept: ['image/png'] }], [{ max: 0 }], [{ max: '2' }], [{ type: 'note' }]])(
        'rejects %j with a TypeError', async (options) => {
            await expect(mahAgent().pickResources(options)).rejects.toBeInstanceOf(TypeError);
            expect(opened).toBeNull();
        });

    it('rejects from within a dialog, where the picker would open below', async () => {
        document.body.innerHTML = '<dialog open aria-modal="true"><button>From the library</button></dialog>';
        document.querySelector('button')!.focus();
        await expect(mahAgent().pickResources()).rejects.toBeInstanceOf(TypeError);
        expect(opened).toBeNull();
    });
});

describe('an action with an agent task', () => {
    const start = () => {
        document.body.innerHTML = '<button>Plugin actions</button>';
        const opener = document.querySelector('button')!;
        const ended = runAgentAction({
            plugin: 'pictures', action: 'describe', label: 'Describe with AI', entityType: 'resource', entityId: 12, params: { long: true }, opener,
        });
        return { ended, opener };
    };

    it('names the action and the entity instead of a task, and follows the redirect', async () => {
        const { ended } = start();
        await answer({ redirect: '/plugins/pictures/draft?id=c1' });
        await ended;
        expect(agent.last('prepare')!.url).toContain('/v1/plugins/pictures/agent/prepare');
        const body = sent();
        expect([...body.keys()]).toEqual(['action', 'entity', 'params']);
        expect(body.get('action')).toBe('describe');
        expect(body.get('entity')).toBe('resource:12');
        expect(JSON.parse(body.get('params') as string)).toEqual({ long: true });
        expect(assign).toHaveBeenCalledWith(`${window.location.origin}/plugins/pictures/draft?id=c1`);
    });

    it.each([[{ reply: 'A cat.' }], [{ redirect: '//example.org' }], [null]])('says in the window that %j leads nowhere', async (result) => {
        const { ended, opener } = start();
        await answer(result);
        expect(theLine()).toContain('names no page to show it on');
        expect(error).toHaveBeenCalledOnce();
        theButton('Close').click();
        await ended;
        expect(assign).not.toHaveBeenCalled();
        expect(document.activeElement).toBe(opener);
    });

    it('goes nowhere when it was cancelled', async () => {
        const { ended } = start();
        theButton('Cancel').click();
        await ended;
        expect(assign).not.toHaveBeenCalled();
    });
});
