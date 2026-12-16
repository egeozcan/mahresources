// @vitest-environment happy-dom

import { afterEach, expect, test, vi } from 'vitest';
import { sharedCalendar } from './sharedCalendar.js';

afterEach(() => {
    vi.unstubAllGlobals();
});

// #181: the share server refuses calendar state writes (only todos may write
// through a share token), so the shared calendar keeps its view and date in
// the page and never POSTs them. Navigation still fetches events.
test('navigating a shared calendar sends no state write', async () => {
    const fetchMock = vi.fn(async () => ({ ok: true, json: async () => ({ events: [], calendars: [], errors: [] }) }));
    vi.stubGlobal('fetch', fetchMock);

    const cal: any = sharedCalendar(7, { calendars: [{ id: 'c1', name: 'Work', color: '#f00' }] }, { view: 'month' }, 'tok');
    await cal.init();
    cal.prevMonth();
    cal.nextMonth();
    cal.setView('agenda');
    cal.goToEventMonth({ start: '2026-03-04T10:00:00Z' });
    await Promise.resolve();

    const urls = fetchMock.mock.calls.map((call: any[]) => String(call[0]));
    expect(urls.some(u => u.includes('/calendar/events'))).toBe(true);
    expect(urls.filter(u => u.includes('/state'))).toEqual([]);
    expect(fetchMock.mock.calls.filter((call: any[]) => call[1]?.method === 'POST')).toEqual([]);
    expect(cal.view).toBe('month');
});
