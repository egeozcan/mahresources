// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { selectorRegistry } from '../selector/selectorRegistry';
import { formGuide } from './formGuide.js';

let form: HTMLFormElement;
let root: HTMLElement;
let component: any;
let requests: Array<{ url: string; signal: AbortSignal; respond: (html: string, ok?: boolean) => void; fail: () => void }>;

function choose(...values: Array<Record<string, unknown>>) {
    selectorRegistry.notifyChange(form, 'categoryId', { values, added: values, removed: [] } as any);
}
const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

beforeEach(() => {
    document.body.innerHTML = '<div id="mount"><style>.old{}</style><div>Old guide</div></div><form id="entity-form"></form>';
    form = document.querySelector('form')!;
    root = document.getElementById('mount')!;
    requests = [];
    vi.stubGlobal('fetch', vi.fn((url: string, { signal }: { signal: AbortSignal }) => new Promise((resolve, reject) => {
        signal.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')));
        requests.push({
            url, signal,
            respond: (html, ok = true) => resolve({ ok, text: async () => html }),
            fail: () => reject(new TypeError('offline')),
        });
    })));
    (window as any).mahAnnounce = vi.fn();
    component = formGuide({ type: 'group', field: 'categoryId' });
    component.$root = root;
    component.init();
});

afterEach(() => {
    component.destroy();
    vi.unstubAllGlobals();
});

describe('formGuide', () => {
    test('loads the guide of the chosen category, though it sits outside the form', async () => {
        choose({ ID: 7, Name: 'Books', CustomFormGuide: 'x' });
        expect(root.innerHTML).toBe('');
        expect(root.hidden).toBe(true);
        expect(requests[0].url).toBe('/formGuide?type=group&id=7');
        requests[0].respond('\n<div>New guide</div>\n');
        await settle();
        expect(root.innerHTML).toBe('<div>New guide</div>');
        expect(root.hidden).toBe(false);
        expect((window as any).mahAnnounce).toHaveBeenCalledWith('Guide for Books shown above the form');
    });

    test('an empty selection or a category without a guide clears it and loads nothing', () => {
        choose();
        expect(root.hidden).toBe(true);
        expect(root.innerHTML).toBe('');
        choose({ ID: 7, Name: 'Books', CustomFormGuide: '' });
        expect(requests).toHaveLength(0);
    });

    test('a newer choice wins over an older answer', async () => {
        choose({ ID: 7, Name: 'Books', CustomFormGuide: 'x' });
        choose({ ID: 8, Name: 'Films', CustomFormGuide: 'x' });
        expect(requests[0].signal.aborted).toBe(true);
        requests[1].respond('<p>Films</p>');
        requests[0].respond('<p>Books</p>');
        await settle();
        expect(root.innerHTML).toBe('<p>Films</p>');
        expect((window as any).mahAnnounce).toHaveBeenCalledTimes(1);
    });

    test('clearing the selection stops a load in progress', async () => {
        choose({ ID: 7, Name: 'Books', CustomFormGuide: 'x' });
        choose();
        requests[0].respond('<p>Books</p>');
        await settle();
        expect(root.innerHTML).toBe('');
        expect(root.hidden).toBe(true);
    });

    test.each([
        ['a failed request', (r: any) => r.fail()],
        ['an error status', (r: any) => r.respond('<p>Error page</p>', false)],
        ['an empty fragment', (r: any) => r.respond('  \n')],
    ])('%s leaves the guide hidden and says nothing', async (_name, answer) => {
        choose({ ID: 7, Name: 'Books', CustomFormGuide: 'x' });
        answer(requests[0]);
        await settle();
        expect(root.hidden).toBe(true);
        expect(root.innerHTML).toBe('');
        expect((window as any).mahAnnounce).not.toHaveBeenCalled();
    });

    // happy-dom lays nothing out, so the form's position is given: it moves by the guide's height.
    test.each([
        ['scrolled past the top of the form, the scroll follows the form', -300, [[{ top: 120, behavior: 'instant' }]]],
        ['with the top of the form in view, the page is left alone', 40, []],
    ])('%s', async (_name, top, calls) => {
        choose({ ID: 7, Name: 'Books', CustomFormGuide: 'x' });
        form.getBoundingClientRect = () => ({ top: top + (root.hidden ? 0 : 120) }) as DOMRect;
        const scrollBy = vi.spyOn(window, 'scrollBy').mockImplementation(() => {});
        requests[0].respond('<p>Books</p>');
        await settle();
        expect(scrollBy.mock.calls).toEqual(calls);
        expect(document.documentElement.style.overflowAnchor).toBe('');
        scrollBy.mockRestore();
    });

    test('a guide scrolled past in part takes the form along when it goes', () => {
        root.getBoundingClientRect = () => ({ top: -80 }) as DOMRect;
        form.getBoundingClientRect = () => ({ top: root.hidden ? -80 : 40 }) as DOMRect;
        const scrollBy = vi.spyOn(window, 'scrollBy').mockImplementation(() => {});
        choose();
        expect(scrollBy.mock.calls).toEqual([[{ top: -120, behavior: 'instant' }]]);
        scrollBy.mockRestore();
    });

    test('the login page of an expired session is no guide', async () => {
        vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, redirected: true, text: async () => '<p>Sign in</p>' })));
        choose({ ID: 7, Name: 'Books', CustomFormGuide: 'x' });
        await settle();
        expect(root.innerHTML).toBe('');
        expect((window as any).mahAnnounce).not.toHaveBeenCalled();
    });

    test('a link beside the selector names the guide while there is one', async () => {
        form.innerHTML = '<p data-form-guide-link hidden><a href="#form-guide">Guide for <span></span>, above the form</a></p>';
        const cue = form.querySelector('p')!;
        choose({ ID: 7, Name: 'Books <b>', CustomFormGuide: 'x' });
        expect(cue.hidden).toBe(true);
        requests[0].respond('<p>Books</p>');
        await settle();
        expect(cue.hidden).toBe(false);
        expect(cue.textContent).toBe('Guide for Books <b>, above the form');
        choose();
        expect(cue.hidden).toBe(true);
    });

    test('stops following the selector once it is gone', () => {
        component.destroy();
        choose({ ID: 7, Name: 'Books', CustomFormGuide: 'x' });
        expect(requests).toHaveLength(0);
    });
});
