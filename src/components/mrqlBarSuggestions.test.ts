import { afterEach, describe, expect, test, vi } from 'vitest';
import { mrqlBar } from './mrqlBar.js';

type Suggestion = { value: string; type: string; label?: string; from?: number; to?: number };

const ranged = (from: number, to: number, ...names: string[]): Suggestion[] =>
    names.map((name) => ({ value: JSON.stringify(name), type: 'value', from, to }));

function barWithInput(query: string, cursor: number) {
    const bar = mrqlBar({ entity: 'resource' }) as any;
    const input = {
        selectionStart: cursor,
        focus: vi.fn(),
        setSelectionRange(pos: number) { this.selectionStart = pos; },
    };
    bar.$refs = { input };
    bar.$nextTick = (callback: () => void) => callback();
    bar._liveRegion = { announce: vi.fn() };
    bar.scheduleValidate = vi.fn();
    bar.query = query;
    const type = (text: string) => {
        bar.query = bar.query.slice(0, input.selectionStart) + text + bar.query.slice(input.selectionStart);
        input.selectionStart += text.length;
        bar.onInput();
    };
    return { bar, input, type };
}

function serve(suggestions: Suggestion[]) {
    const fetch = vi.fn(async (_url: string, _init: RequestInit) => ({ ok: true, json: async () => ({ suggestions }) }));
    vi.stubGlobal('fetch', fetch);
    return fetch;
}

afterEach(() => {
    vi.unstubAllGlobals();
    vi.useRealTimers();
});

describe('MRQL bar value suggestions', () => {
    test('replaces the range the server gives, quotes included', async () => {
        const query = 'name = "Ü" AND tags = "va" AND width > 5';
        const { bar, input } = barWithInput(query, query.indexOf('va"') + 2);
        const start = query.indexOf('"va"');
        const fetch = serve(ranged(start, start + 4, 'vacation', 'a "van"'));

        await bar.fetchSuggestions();

        // The cursor goes out as the browser counts it, in UTF-16 units.
        expect(JSON.parse(fetch.mock.calls[0][1].body as string).cursor).toBe(start + 3);
        // The word at the cursor does not filter what the server matched.
        expect(bar.suggestions).toHaveLength(2);
        bar.applySuggestion(1);
        expect(bar.query).toBe('name = "Ü" AND tags = "a \\"van\\"" AND width > 5');
        expect(input.selectionStart).toBe(start + '"a \\"van\\""'.length);
        expect(bar.open).toBe(false);
    });

    test('text typed before the next list arrives narrows the list and is replaced with it', async () => {
        vi.useFakeTimers();
        const { bar, type } = barWithInput('tags = "va', 10);
        serve(ranged(7, 10, 'vacation', 'valuation'));
        await bar.fetchSuggestions();

        type('l');
        expect(bar.suggestions.map((s: Suggestion) => s.value)).toEqual(['"valuation"']);
        expect(bar.open).toBe(true);
        bar.onEnter({ preventDefault: vi.fn() });
        expect(bar.query).toBe('tags = "valuation"');
    });

    test('Enter never replaces typed text with a name that does not fit it', async () => {
        vi.useFakeTimers();
        const { bar, type } = barWithInput('tags = ', 7);
        serve(ranged(7, 7, 'vacation'));
        await bar.fetchSuggestions();
        expect(bar.open).toBe(true);

        type('"beach"');
        const preventDefault = vi.fn();
        bar.onEnter({ preventDefault });
        expect(bar.query).toBe('tags = "beach"');
        expect(preventDefault).not.toHaveBeenCalled();
    });

    test('a request still waiting does not reopen the list after a choice', async () => {
        vi.useFakeTimers();
        const { bar, type } = barWithInput('tags = "va', 10);
        const fetch = serve(ranged(7, 10, 'vacation'));
        await bar.fetchSuggestions();
        type('c');
        bar.applySuggestion(0);
        await vi.advanceTimersByTimeAsync(1000);
        expect(fetch).toHaveBeenCalledTimes(1);
        expect(bar.open).toBe(false);
    });

    test('Enter submits a finished condition instead of continuing it', async () => {
        const { bar } = barWithInput('tags = "vacation"', 17);
        serve([{ value: 'AND', type: 'keyword' }, { value: 'OR', type: 'keyword' }]);
        await bar.fetchSuggestions();
        expect(bar.open).toBe(true);
        expect(bar.selectedIndex).toBe(-1);
        const preventDefault = vi.fn();
        bar.onEnter({ preventDefault });
        expect(preventDefault).not.toHaveBeenCalled();
        expect(bar.query).toBe('tags = "vacation"');

        // The arrow keys still choose, and the keyword stands apart.
        bar.navigateDown();
        expect(bar.selectedIndex).toBe(0);
        bar.onEnter({ preventDefault });
        expect(preventDefault).toHaveBeenCalledTimes(1);
        expect(bar.query).toBe('tags = "vacation" AND');
    });

    test('Enter right after the closing quote submits, whatever the old list holds', async () => {
        vi.useFakeTimers();
        for (const [names, last] of [[['vacation', 'vacation home'], '"vacation'], [['vac"ation'], '"vac\\"ation'], [['Vacation'], '"vacation']] as const) {
            const { bar, type } = barWithInput(`tags = ${last}`, 7 + last.length);
            serve(ranged(7, 7 + last.length, ...names));
            await bar.fetchSuggestions();
            expect(bar.selectedIndex).toBe(0);
            type('"');
            const preventDefault = vi.fn();
            bar.onEnter({ preventDefault });
            expect(preventDefault).not.toHaveBeenCalled();
            expect(bar.query).toBe(`tags = ${last}"`);
        }
    });

    test('a list opened after a number does not complete its unit', async () => {
        vi.useFakeTimers();
        const { bar, type } = barWithInput('fileSize > 5', 12);
        serve([{ value: 'AND', type: 'keyword' }, { value: 'MIN(field)', type: 'function' }]);
        await bar.fetchSuggestions();
        type('m');
        expect(bar.open).toBe(false);
    });

    test.each([
        ['tags', undefined, ['tags', 'tags.count']],
        ['group', undefined, ['groups', 'group']],
        ['created.month', 0, ['created.month']],
    ])('Enter submits when %s is written already', async (word, from, values) => {
        const { bar } = barWithInput(word, word.length);
        serve(values.map((value) => ({ value, type: 'field', ...(from !== undefined && { from, to: word.length }) })));
        await bar.fetchSuggestions();
        expect(bar.open).toBe(true);
        expect(bar.selectedIndex).toBe(values.indexOf(word));
        const preventDefault = vi.fn();
        bar.onEnter({ preventDefault });
        expect(preventDefault).not.toHaveBeenCalled();
        expect(bar.query).toBe(word);
    });

    test('two letters and Enter accept the option of the list still open', async () => {
        vi.useFakeTimers();
        const { bar, type } = barWithInput('', 0);
        serve([{ value: 'tags', type: 'field' }, { value: 'width', type: 'field' }]);
        await bar.fetchSuggestions();
        type('w');
        type('i');
        const preventDefault = vi.fn();
        bar.onEnter({ preventDefault });
        expect(preventDefault).toHaveBeenCalled();
        expect(bar.query).toBe('width');
    });

    test('ArrowUp from a finished condition chooses the last option', async () => {
        const { bar } = barWithInput('width > 5 ', 10);
        serve([{ value: 'AND', type: 'keyword' }, { value: 'OR', type: 'keyword' }]);
        await bar.fetchSuggestions();
        bar.navigateUp();
        expect(bar.selectedIndex).toBe(1);
    });

    test('a list without a range follows the word until the next one arrives', async () => {
        vi.useFakeTimers();
        const { bar, type } = barWithInput('', 0);
        serve([{ value: 'tags', type: 'field' }, { value: 'width', type: 'field' }]);
        await bar.fetchSuggestions();
        type('w');
        expect(bar.suggestions.map((s: Suggestion) => s.value)).toEqual(['width']);
        type('idth > 5');
        expect(bar.open).toBe(false);
        const preventDefault = vi.fn();
        bar.onEnter({ preventDefault });
        expect(preventDefault).not.toHaveBeenCalled();
    });

    test.each(['dismissSuggestions', 'onBlur'])('%s drops a lookup that waits or runs', async (leave) => {
        vi.useFakeTimers();
        const { bar, type } = barWithInput('tags = "v', 9);
        // A request that runs. The answer arrives although it was aborted.
        let answer = (_: unknown) => {};
        const fetch = vi.fn((_url: string, _init: RequestInit) => new Promise((resolve) => { answer = resolve; }));
        vi.stubGlobal('fetch', fetch);
        const running = bar.fetchSuggestions();
        bar[leave]();
        expect((fetch.mock.calls[0][1].signal as AbortSignal).aborted).toBe(true);
        answer({ ok: true, json: async () => ({ suggestions: ranged(7, 9, 'vacation') }) });
        await running;
        expect(bar.open).toBe(false);

        // One that has not started yet.
        type('a');
        bar[leave]();
        await vi.advanceTimersByTimeAsync(1000);
        expect(fetch).toHaveBeenCalledTimes(1);
        expect(bar.open).toBe(false);
    });

    test('suggestions without a range still replace the word being typed', async () => {
        const { bar } = barWithInput('ta', 2);
        serve([{ value: 'tags', type: 'field' }, { value: 'width', type: 'field' }]);
        await bar.fetchSuggestions();
        expect(bar.suggestions.map((s: Suggestion) => s.value)).toEqual(['tags']);
        bar.applySuggestion(0);
        expect(bar.query).toBe('tags');
    });

    test('Enter that ends an IME composition is left to the composition', async () => {
        const { bar } = barWithInput('tags = "東', 9);
        serve(ranged(7, 9, '東京'));
        await bar.fetchSuggestions();
        const preventDefault = vi.fn();
        bar.onEnter({ isComposing: true, preventDefault });
        expect(bar.query).toBe('tags = "東');
        expect(preventDefault).not.toHaveBeenCalled();
        expect(bar.open).toBe(true);
    });
});
