// @vitest-environment happy-dom
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';

vi.mock('../tableMaker.js', () => ({
    renderResultSetTable: vi.fn(() => document.createElement('table')),
}));

import { savedQueryRunner, setStatus } from './savedQueryRunner.js';
import { parseQueryParams } from '../index.js';

const DATA_KEYS = ['columns', 'error', 'loading', 'paramValues', 'queryParams', 'resultTable', 'results', 'rows', 'ui', 'updated'];
const METHODS = ['copyCsv', 'copySql', 'exportCsv', 'init', 'jumpToResults', 'onKeydown', 'query'];

function makeRunner(params: string[] = [], search = '') {
    history.replaceState(null, '', '/query?id=7' + search);
    const el = document.createElement('div');
    el.dataset.queryId = '7';
    el.dataset.queryName = 'My query';
    el.dataset.canRun = 'true';
    el.dataset.queryParams = JSON.stringify(params);
    document.body.appendChild(el);
    const r: any = savedQueryRunner();
    r.$el = el;
    r.$nextTick = (fn: () => void) => fn();
    r.init();
    return r;
}

function respond(body: unknown, ok = true, status = 200) {
    const text = JSON.stringify(body);
    return Promise.resolve({ ok, status, statusText: '', json: () => Promise.resolve(body), text: () => Promise.resolve(text) });
}

async function settle(r: any) {
    for (let i = 0; i < 20 && r.loading; i++) await new Promise(res => setTimeout(res, 0));
}

function keySets(r: any) {
    const own = Object.keys(r).filter(k => !k.startsWith('$'));
    return {
        data: own.filter(k => typeof r[k] !== 'function').sort(),
        methods: own.filter(k => typeof r[k] === 'function').sort(),
    };
}

beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn());
});
afterEach(() => {
    vi.unstubAllGlobals();
    document.body.innerHTML = '';
});

describe('savedQueryRunner scope', () => {
    it('declares exactly the planned data keys and methods, before and after runs', async () => {
        const r = makeRunner(['a']);
        expect(keySets(r)).toEqual({ data: DATA_KEYS, methods: METHODS });
        (fetch as any).mockReturnValueOnce(respond({ columns: ['x'], rows: [[1]] }));
        r.query();
        await settle(r);
        expect(keySets(r)).toEqual({ data: DATA_KEYS, methods: METHODS });
        (fetch as any).mockReturnValueOnce(respond({ error: 'boom' }, false, 400));
        r.query();
        await settle(r);
        expect(r.error).toEqual({ message: 'boom' });
        expect(keySets(r)).toEqual({ data: DATA_KEYS, methods: METHODS });
    });

    it('keeps queryParams as getJSONValue of each input, "" when untouched', async () => {
        const r = makeRunner(['n', 'flag', 's']);
        expect(r.queryParams).toEqual({ n: '', flag: '', s: '' });
        r.paramValues[0] = '5';
        r.paramValues[1] = 'true';
        (fetch as any).mockReturnValueOnce(respond({ columns: [], rows: [] }));
        r.query();
        await settle(r);
        expect(r.queryParams).toEqual({ n: 5, flag: true, s: '' });
        expect(JSON.parse((fetch as any).mock.calls[0][1].body)).toEqual({ n: 5, flag: true, s: '' });
    });

    it('sends __proto__ and constructor as plain parameter names', async () => {
        // happy-dom's URLSearchParams drops these keys; the address half is in the E2E spec.
        const r = makeRunner(['__proto__', 'constructor', 'hint']);
        expect(r.paramValues).toEqual(['', '', '']);
        r.paramValues[0] = 'x';
        r.paramValues[1] = 'y';
        (fetch as any).mockReturnValueOnce(respond({ columns: [], rows: [] }));
        r.query();
        await settle(r);
        expect(JSON.parse((fetch as any).mock.calls[0][1].body)).toEqual(JSON.parse('{"__proto__":"x","constructor":"y","hint":""}'));
        expect(Object.prototype.hasOwnProperty.call(r.queryParams, '__proto__')).toBe(true);
    });
});

describe('status line', () => {
    it('says the row count and counts empty values', async () => {
        const r = makeRunner(['a', 'b']);
        r.paramValues[0] = '1';
        (fetch as any).mockReturnValueOnce(respond({ columns: ['x'], rows: [[1], [2]] }));
        r.query();
        expect(r.ui.status).toBe('Running… Press Escape to cancel.');
        await settle(r);
        expect(r.ui.status).toMatch(/^2 rows · \d+\.\d\d s · 1 empty value$/);
        expect(r.ui.statusDetail).toMatch(/^ round trip · /);
    });

    it('says no rows returned for an empty result', async () => {
        const r = makeRunner();
        (fetch as any).mockReturnValueOnce(respond({ columns: ['x'], rows: [] }));
        r.query();
        await settle(r);
        expect(r.ui.status).toMatch(/^No rows returned · /);
    });

    it('re-announces identical text on the next frame', () => {
        const frames: Array<() => void> = [];
        vi.stubGlobal('requestAnimationFrame', (cb: () => void) => { frames.push(cb); return 1; });
        const r = makeRunner();
        setStatus(r, 'Run cancelled.', '');
        expect(r.ui.status).toBe('Run cancelled.');
        expect(frames).toHaveLength(0);
        setStatus(r, 'Run cancelled.', '');
        expect(r.ui.status).toBe('');
        frames[0]();
        expect(r.ui.status).toBe('Run cancelled.');
    });

    it('clears the status on failure (the alert speaks)', async () => {
        const r = makeRunner();
        (fetch as any).mockReturnValueOnce(respond({ error: 'no such table' }, false, 400));
        r.query();
        await settle(r);
        expect(r.ui.status).toBe('');
        expect(r.error).toEqual({ message: 'no such table' });
        expect(r.results).toEqual([]);
    });

    it('cancels on abort and keeps the previous results', async () => {
        const r = makeRunner();
        (fetch as any).mockReturnValueOnce(respond({ columns: ['x'], rows: [[1]] }));
        r.query();
        await settle(r);
        (fetch as any).mockImplementationOnce((_: string, opts: any) => new Promise((_res, rej) => {
            opts.signal.addEventListener('abort', () => rej(Object.assign(new Error('aborted'), { name: 'AbortError' })));
        }));
        r.query();
        expect(r.loading).toBe(true);
        r.ui.abort.abort();
        await settle(r);
        expect(r.ui.status).toBe('Run cancelled.');
        expect(r.error).toBeNull();
        expect(r.results).toEqual([{ x: 1 }]);
    });
});

describe('keyboard', () => {
    function key(target: EventTarget, init: KeyboardEventInit) {
        const e = new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init });
        Object.defineProperty(e, 'target', { value: target });
        return e;
    }

    it('runs on Ctrl/Cmd+Enter from the body or the run form only', () => {
        const r = makeRunner();
        const form = document.createElement('form');
        form.className = 'query-run-form';
        const input = document.createElement('input');
        form.appendChild(input);
        r.ui._root.appendChild(form);
        const outside = document.createElement('button');
        document.body.appendChild(outside);
        const spy = vi.spyOn(r, 'query').mockImplementation(() => {});
        r.onKeydown(key(input, { key: 'Enter', ctrlKey: true }));
        r.onKeydown(key(document.body, { key: 'Enter', metaKey: true }));
        r.onKeydown(key(outside, { key: 'Enter', ctrlKey: true }));
        r.onKeydown(key(input, { key: 'Enter' }));
        expect(spy).toHaveBeenCalledTimes(2);
    });
});

describe('parameter names', () => {
    // The page now gets names from the server (models.ScanQueryParameters).
    // These are the only rows where the old browser regex disagreed.
    it('documents where the old regex differed', () => {
        expect(Object.keys(parseQueryParams('SELECT :id::int'))).toEqual(['i']);
        expect(Object.keys(parseQueryParams('SELECT :abc:def'))).toEqual(['ab', 'def']);
        expect(Object.keys(parseQueryParams('SELECT :a.b'))).toEqual(['a']);
        expect(Object.keys(parseQueryParams('SELECT :ê x'))).toEqual([]);
        expect(Object.keys(parseQueryParams('SELECT :a, :b_2'))).toEqual(['a', 'b_2']);
    });
});
