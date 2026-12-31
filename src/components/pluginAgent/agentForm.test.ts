// @vitest-environment happy-dom

// Reading a data-mah-agent form, and filling one with an answer that came off a photo.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fillForm, readAgentForm, serverAddress } from './agentForm.js';

let warn: ReturnType<typeof vi.spyOn>;
let announce: ReturnType<typeof vi.fn>;

beforeEach(() => {
    warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
    announce = vi.fn();
    (window as any).mahAnnounce = announce;
});

afterEach(() => {
    document.body.innerHTML = '';
    vi.restoreAllMocks();
    vi.useRealTimers();
});

function form(html: string, attributes = '') {
    document.body.innerHTML = `<form id="f" ${attributes}>${html}</form>`;
    return document.getElementById('f') as HTMLFormElement;
}

function choose(input: Element, ...files: File[]) {
    const list = new DataTransfer();
    files.forEach((file) => list.items.add(file));
    (input as HTMLInputElement).files = list.files;
}

describe('reading a form', () => {
    it('turns named fields into params, lists for [] and repeated names, and leaves the CSRF token out', () => {
        const read = readAgentForm(form(`
            <input name="csrf_token" value="secret">
            <input name="note" value="a card">
            <input name="tag" value="one"><input name="tag" value="two">
            <input name="only[]" value="alone">
            <input name="__proto__" value="odd">
            <input name="off" value="x" disabled><input value="unnamed">
            <input type="checkbox" name="unticked" value="1">
        `));
        expect(Object.keys(read.params).sort()).toEqual(['__proto__', 'note', 'only[]', 'tag']);
        expect(read.params.note).toBe('a card');
        expect(read.params.tag).toEqual(['one', 'two']);
        expect(read.params['only[]']).toEqual(['alone']);
        expect(JSON.stringify(read)).not.toContain('secret');
    });

    it('takes files in document order with the name of their input, and none for an empty input', () => {
        const element = form(`
            <input type="file" name="front" multiple>
            <input type="file" name="empty">
            <input type="file" name="back">
        `);
        const [front, , back] = element.querySelectorAll('input');
        choose(back, new File(['3'], 'c.pdf'));
        choose(front, new File(['1'], 'a.jpg'), new File(['2'], 'b.jpg'));
        const { files, params } = readAgentForm(element);
        expect(files.map(({ field, file }: any) => [field, file.name])).toEqual([['front', 'a.jpg'], ['front', 'b.jpg'], ['back', 'c.pdf']]);
        expect(params).toEqual({});
    });

    it('takes the button that was pressed, resources and the conversation', () => {
        const element = form('<button name="mode" value="short">Short</button>',
            'data-mah-agent-resources="12, 15" data-mah-agent-conversation="c1"');
        const read = readAgentForm(element, element.querySelector('button'));
        expect(read).toEqual({ params: { mode: 'short' }, files: [], resources: [12, 15], conversation: 'c1' });
        expect(readAgentForm(form('')).conversation).toBeUndefined();
    });
});

describe('filling a form', () => {
    const value = (name: string) => (document.getElementsByName(name)[0] as HTMLInputElement).value;
    beforeEach(() => { vi.useFakeTimers(); });
    /** Fills in, and gives the page's script and the form the time they take. */
    const fill = (element: HTMLFormElement, fields: object) => { fillForm(element, fields); vi.runAllTimers(); };

    it('does not mix two answers, and keeps what the person changed', () => {
        const element = form(`<input name="name"><input name="phone" value="+49"><input name="mail"><input type="checkbox" name="vip">
            <select name="kind"><option value="person">P</option><option value="company">C</option></select>`);
        fill(element, { name: 'Ann', phone: '111', mail: 'ann@example.org', vip: true, kind: 'company' });
        (document.getElementsByName('mail')[0] as HTMLInputElement).value = 'mine@example.org';
        const seen = vi.fn();
        document.getElementsByName('phone')[0].addEventListener('change', seen);
        fill(element, { name: 'Bob', vip: null });
        expect(Object.fromEntries(new FormData(element))).toEqual({ name: 'Bob', phone: '+49', mail: 'mine@example.org', kind: 'person' });
        expect(seen).toHaveBeenCalledTimes(1);
        fill(element, { phone: '222' });
        expect(Object.fromEntries(new FormData(element))).toEqual({ name: '', phone: '222', mail: 'mine@example.org', kind: 'person' });
    });

    it('sets values and never markup, shows the form, focuses the first field that took one, and says so', () => {
        const element = form('<input name="other"><input name="name"><input name="phone"><textarea name="note"></textarea>', 'hidden');
        const seen = vi.fn();
        element.addEventListener('input', seen);
        element.addEventListener('change', seen);
        fill(element, { note: ['one', 'two'], phone: 4912, name: '<img src=x onerror=alert(1)>' });
        expect(element.hidden).toBe(false);
        expect(value('name')).toBe('<img src=x onerror=alert(1)>');
        expect(element.querySelector('img')).toBeNull();
        expect(value('phone')).toBe('4912');
        expect(value('note')).toBe('one\ntwo');
        expect(document.activeElement).toBe(document.getElementsByName('name')[0]);
        expect(announce).toHaveBeenCalledWith('Filled in. Check it before you save.');
        expect(seen).toHaveBeenCalledTimes(6);
        expect(warn).not.toHaveBeenCalled();
    });

    it.each([
        ['hidden', '<input type="hidden" name="id" value="7">'],
        ['not displayed', '<div style="display:none"><input name="id" value="7"></div>'],
        ['invisible', '<input style="visibility:hidden" name="id" value="7">'],
        ['disabled', '<input name="id" value="7" disabled>'],
        ['in a disabled fieldset', '<fieldset disabled><input name="id" value="7"></fieldset>'],
        ['inert', '<div inert><input name="id" value="7"></div>'],
        ['read-only', '<input name="id" value="7" readonly>'],
        ['a password', '<input type="password" name="id" value="7">'],
        ['a button', '<input type="submit" name="id" value="7">'],
    ])('leaves out a control that is %s, with a line on the console', (_what, html) => {
        fill(form(`${html}<input name="name">`), { id: '99', name: 'Ada' });
        expect(value('id')).toBe('7');
        expect(value('name')).toBe('Ada');
        expect(warn).toHaveBeenCalledOnce();
        expect(warn.mock.calls[0][0]).toContain('"id"');
    });

    it('fills in a field that another one shows, and takes both back', () => {
        const element = form(`<div style="display:none"><input name="address"></div>
            <select name="kind"><option value="person">Person</option><option value="company">Company</option></select>`);
        const kind = document.getElementsByName('kind')[0] as HTMLSelectElement;
        // As Alpine does it: not at once.
        kind.addEventListener('change', () => setTimeout(() => { element.querySelector('div')!.style.display = kind.value === 'company' ? '' : 'none'; }));
        fill(element, { address: '1 Example Road', kind: 'company' });
        expect(value('address')).toBe('1 Example Road');
        expect(document.activeElement).toBe(document.getElementsByName('address')[0]);
        expect(warn).not.toHaveBeenCalled();
        fill(element, { kind: 'person' });
        expect(value('address')).toBe('');
        // An answer that comes meanwhile counts, and not what was left of the one before.
        fillForm(element, { address: '2 Example Road', kind: 'company' });
        fill(element, { kind: 'company' });
        expect(value('address')).toBe('');
    });

    /** A form whose script follows a moment later, as Alpine does: what `shows` says for each box. */
    const following = (html: string, shows: Record<string, () => boolean>) => {
        const element = form(html);
        const follow = () => Object.entries(shows).forEach(([id, on]) => { document.getElementById(id)!.style.display = on() ? '' : 'none'; });
        follow();
        element.addEventListener('change', () => setTimeout(follow));
        return element;
    };

    it('leaves nothing behind in a field that the answer itself hides', () => {
        const contact = (kind: string) => following(`<select name="kind"><option value="person">P</option><option value="company" ${kind}>C</option></select>
            <p id="where"><input name="address" value="mine"></p>`, { where: () => value('kind') === 'company' });
        let element = contact('selected');
        fill(element, { kind: 'person', address: '9 Road' });
        expect(value('address')).toBe('mine');
        expect(warn.mock.calls.map(([line]: any) => line)).toEqual([expect.stringContaining('"address" of the answer was not filled in')]);

        // The second answer does not say which kind: taking back the first hides the address.
        element = contact('');
        fill(element, { kind: 'company', address: '1 Road' });
        expect(value('address')).toBe('1 Road');
        fill(element, { address: '2 Road' });
        expect([value('kind'), value('address')]).toEqual(['person', 'mine']);
        expect(announce).toHaveBeenLastCalledWith('Nothing was found to fill in.');
    });

    it('follows one field that shows another that shows a third, and one that is made only then', () => {
        const ticked = (name: string) => (document.getElementsByName(name)[0] as HTMLInputElement).checked;
        const element = following(`<input type="checkbox" name="company">
            <p id="a"><input type="checkbox" name="branch"></p><p id="b"><input name="country"></p><p id="c"></p>`, {
            a: () => ticked('company'), b: () => ticked('branch'),
            c: () => { if (ticked('company')) document.getElementById('c')!.innerHTML ||= '<input name="made">'; return true; },
        });
        fill(element, { made: 'yes', country: 'Iceland', branch: true, company: true });
        expect([value('country'), value('made')]).toEqual(['Iceland', 'yes']);
        expect(warn).not.toHaveBeenCalled();
        expect(announce).toHaveBeenCalledExactlyOnceWith('Filled in. Check it before you save.');
    });

    it('leaves out a file input and a name the form does not have', () => {
        fill(form('<input type="file" name="doc"><input name="name">'), { doc: 'x', nothere: 'y' });
        expect(warn).toHaveBeenCalledTimes(2);
        expect(announce).toHaveBeenCalledWith('Nothing was found to fill in.');
        expect(document.activeElement).toBe(document.getElementsByName('name')[0]);
    });

    it('ticks boxes: a boolean for one, a list for several', () => {
        const element = form(`
            <input type="hidden" name="yes" value="0"><input type="checkbox" name="yes" value="1">
            <input type="checkbox" name="no" checked>
            <input type="checkbox" name="day" value="mo" checked><input type="checkbox" name="day" value="tu"><input type="checkbox" name="day" value="we">
            <input type="radio" name="kind" value="a" checked><input type="radio" name="kind" value="b">
        `);
        fill(element, { yes: true, no: false, day: ['tu', 'we'], kind: 'b' });
        const ticked = [...element.querySelectorAll<HTMLInputElement>(':checked')].map((box) => `${box.name}=${box.value}`);
        expect(ticked).toEqual(['yes=1', 'day=tu', 'day=we', 'kind=b']);
        expect(warn).not.toHaveBeenCalled();
    });

    it('tells of every box that changed, and of radios only which one is chosen now, as a browser does', () => {
        const element = form(`<input type="checkbox" name="day" value="mo" checked><input type="checkbox" name="day" value="tu"><input type="checkbox" name="day" value="we">
            <input type="radio" name="kind" value="a"><input type="radio" name="kind" value="b"><input name="phone">`);
        const told: string[] = [];
        element.addEventListener('change', ({ target }) => { const { value, checked } = target as HTMLInputElement; told.push(`${value}:${checked}`); });
        fill(element, { day: ['tu', 'we'], kind: 'a' });
        expect(told).toEqual(['mo:false', 'tu:true', 'we:true', 'a:true']);
        fill(element, { kind: 'b' });
        expect(told.slice(4)).toEqual(['mo:true', 'tu:false', 'we:false', 'b:true']);
    });

    it('takes back what the first answer put into a field that is hidden by now, and the choice of radios in the model', () => {
        const element = form('<p><input name="phone"></p><input name="name"><input type="radio" name="kind" value="a"><input type="radio" name="kind" value="b">');
        const [, , a] = element.querySelectorAll('input');
        const set = vi.fn();
        Object.assign(a, { _x_model: { set } });
        fill(element, { phone: '111', name: 'Ann', kind: 'a' });
        element.querySelector('p')!.hidden = true;
        fill(element, { name: 'Bob' });
        expect(Object.fromEntries(new FormData(element))).toEqual({ phone: '', name: 'Bob' });
        expect(set).toHaveBeenCalledExactlyOnceWith('');
    });

    it('sets the options of a select, and leaves it alone where it does not have the value', () => {
        const element = form(`
            <select name="kind"><option value="person">P</option><option value="company">C</option><option value="old" disabled>O</option></select>
            <select name="many" multiple><option selected>1</option><option>2</option><option>3</option></select>
        `);
        const [kind, many] = element.querySelectorAll('select');
        const selected = () => [...many.options].filter((option) => option.selected).map((option) => option.value); // jsdom keeps an old selectedOptions
        fill(element, { kind: 'company', many: ['2', 3] });
        expect(kind.value).toBe('company');
        expect(selected()).toEqual(['2', '3']);
        expect(warn).not.toHaveBeenCalled();
        kind.value = 'person';
        many.options[2].selected = false;
        fill(element, { kind: 'robot', many: ['9'] });
        fill(element, { kind: 'old' });
        fill(element, { kind: ['company'] });
        expect(kind.value).toBe('person');
        expect(selected()).toEqual(['2']);
        expect(warn).toHaveBeenCalledTimes(4);
    });

    it('leaves a field as it is for null, silently, and for what it cannot hold, with a line', () => {
        const element = form('<input name="name" value="Ada"><input name="age" type="number" value="36"><input name="tags" value="x">');
        fill(element, { name: null });
        expect(warn).not.toHaveBeenCalled();
        fill(element, { name: { a: 1 }, tags: ['a', 'b'] });
        expect([value('name'), value('tags')]).toEqual(['Ada', 'x']);
        const age = document.getElementsByName('age')[0] as HTMLInputElement;
        // What a browser does with a number field: it empties itself.
        let held = '36';
        Object.defineProperty(age, 'value', { get: () => held, set: (next) => { held = /^\d*$/.test(next) ? next : ''; } });
        fill(element, { age: 'thirty' });
        expect(age.value).toBe('36');
        expect(warn).toHaveBeenCalledTimes(3);
    });

    it('speaks inside the dialog the form stands in, where the page\'s live region is not heard', async () => {
        document.body.innerHTML = '<div role="dialog" aria-modal="true"><form id="f"><input name="name"></form></div>';
        fillForm(document.getElementById('f') as HTMLFormElement, { name: 'Ada' });
        await vi.advanceTimersByTimeAsync(100);
        expect(announce).not.toHaveBeenCalled();
        expect(document.querySelector('[role="dialog"] [role="status"]')!.textContent).toBe('Filled in. Check it before you save.');
    });
});

describe('a redirect', () => {
    it('is a path of this server', () => {
        const { origin } = window.location;
        expect(serverAddress('/plugins/pictures/draft?id=1#top')).toBe(`${origin}/plugins/pictures/draft?id=1#top`);
        // A path by the letter, and another server if it were read a second time.
        expect(serverAddress('/.//example.org')).toBe(`${origin}//example.org`);
    });

    it.each(['//example.org', '/\\example.org', '/\t/example.org', 'javascript:alert(1)', 'https://example.org/', 'plugins/x', '', ' /x', null, undefined, 7, ['/x']])(
        'is refused: %j', (path) => { expect(serverAddress(path as any)).toBeNull(); });
});
