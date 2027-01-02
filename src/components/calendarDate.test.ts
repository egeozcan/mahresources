import { describe, it, expect, vi, afterEach } from 'vitest';
import calendarDate from './calendarDate.js';

function mount(date: string) {
    const watchers: Array<() => void> = [];
    const c: any = calendarDate({ date, keysUrl: '/v1/notes/meta/keys' });
    c.$watch = (_name: string, fn: () => void) => watchers.push(fn);
    c.init();
    return { c, choose: (v: string) => { c.choice = v; watchers.forEach((fn) => fn()); } };
}

describe('calendarDate', () => {
    afterEach(() => vi.unstubAllGlobals());

    it('sends the chosen date, or the typed metadata key', () => {
        vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('offline')));
        const { c, choose } = mount('created');
        expect(c.value).toBe('created');
        choose('meta.due');
        expect(c.value).toBe('meta.due');
        expect(c.other).toBe(false);
        choose('other');
        c.key = ' event.date ';
        expect(c.value).toBe('meta.event.date');
    });

    it('loads the key suggestions once, and only for another key', async () => {
        const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => [{ key: 'due' }, { key: '' }, { key: 'event' }] });
        vi.stubGlobal('fetch', fetchMock);
        const { c, choose } = mount('created');
        choose('updated');
        expect(fetchMock).not.toHaveBeenCalled();
        choose('other');
        await vi.waitFor(() => expect(c.keys).toEqual(['due', 'event']));
        choose('created');
        choose('other');
        expect(fetchMock).toHaveBeenCalledTimes(1);
        expect(fetchMock).toHaveBeenCalledWith('/v1/notes/meta/keys');
    });

    it('can do without suggestions', async () => {
        vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false }));
        const { c } = mount('other');
        await c.loadKeys();
        expect(c.keys).toEqual([]);
    });
});
