// @vitest-environment happy-dom

import { afterEach, expect, test, vi } from 'vitest';
import { sharedCalendar } from './sharedCalendar.js';

afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
});

// #181: the share server refuses calendar state writes (only todos may write
// through a share token), so the shared calendar keeps its view and date in
// the page and never POSTs them. Navigation still fetches events.
const pad = (n: number) => String(n).padStart(2, '0');
const ymd = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;

// The visible 6-week grid for the month containing `d`: Sunday on or before
// the 1st through the Saturday on or after the last day.
function monthGrid(d: Date) {
    const first = new Date(d.getFullYear(), d.getMonth(), 1);
    const last = new Date(d.getFullYear(), d.getMonth() + 1, 0);
    const start = new Date(first);
    start.setDate(first.getDate() - first.getDay());
    const end = new Date(last);
    end.setDate(last.getDate() + (6 - last.getDay()));
    return { start: ymd(start), end: ymd(end) };
}

function agendaRange() {
    const start = new Date();
    start.setHours(0, 0, 0, 0);
    const end = new Date(start);
    end.setFullYear(end.getFullYear() + 1);
    return { start: ymd(start), end: ymd(end) };
}

function eventCalls(fetchMock: any) {
    return fetchMock.mock.calls
        .map((call: any[]) => new URL(String(call[0]), 'http://x'))
        .filter((u: URL) => u.pathname === '/s/tok/block/7/calendar/events');
}

test('navigating a shared calendar fetches events and sends no state write', async () => {
    // Only Date is faked (promises and timers stay real). A fixed mid-month day
    // keeps month arithmetic from depending on the day the suite runs: from the
    // 31st, one month back overflows into the 3rd of the month before.
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date(2026, 5, 15, 12, 0, 0));
    const fetchMock = vi.fn(async () => ({ ok: true, json: async () => ({ events: [], calendars: [], errors: [] }) }));
    vi.stubGlobal('fetch', fetchMock);

    const cal: any = sharedCalendar(7, { calendars: [{ id: 'c1', name: 'Work', color: '#f00' }] }, { view: 'month' }, 'tok');
    await cal.init();
    expect(eventCalls(fetchMock)).toHaveLength(1); // init itself fetches

    const base = new Date(cal.currentDate);

    // Previous month: exactly one GET covering the previous month's grid.
    fetchMock.mockClear();
    cal.prevMonth();
    await Promise.resolve();
    let calls = eventCalls(fetchMock);
    expect(calls).toHaveLength(1);
    expect(fetchMock.mock.calls[0][1]?.method ?? 'GET').toBe('GET');
    let want = monthGrid(new Date(base.getFullYear(), base.getMonth() - 1, 1));
    expect(calls[0].searchParams.get('start')).toBe(want.start);
    expect(calls[0].searchParams.get('end')).toBe(want.end);

    // Next month: back to the original month's grid.
    fetchMock.mockClear();
    cal.nextMonth();
    await Promise.resolve();
    calls = eventCalls(fetchMock);
    expect(calls).toHaveLength(1);
    want = monthGrid(base);
    expect(calls[0].searchParams.get('start')).toBe(want.start);
    expect(calls[0].searchParams.get('end')).toBe(want.end);

    // View toggle to agenda: one GET covering today through a year ahead.
    fetchMock.mockClear();
    cal.setView('agenda');
    await Promise.resolve();
    calls = eventCalls(fetchMock);
    expect(calls).toHaveLength(1);
    const agenda = agendaRange();
    expect(calls[0].searchParams.get('start')).toBe(agenda.start);
    expect(calls[0].searchParams.get('end')).toBe(agenda.end);
    expect(cal.view).toBe('agenda');

    // Jumping from the agenda to an event's month refetches nothing.
    fetchMock.mockClear();
    cal.goToEventMonth({ start: '2026-03-04T10:00:00Z' });
    await Promise.resolve();
    expect(fetchMock).not.toHaveBeenCalled();
    expect(cal.view).toBe('month');
});

test('a shared calendar never writes state through the share token', async () => {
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
    expect(urls.length).toBeGreaterThan(1);
    expect(urls.filter(u => u.includes('/state'))).toEqual([]);
    expect(fetchMock.mock.calls.filter((call: any[]) => call[1]?.method && call[1].method !== 'GET')).toEqual([]);
});

test('getCalendarColor rejects non-hex values to prevent inline style injection', async () => {
    const fetchMock = vi.fn(async () => ({ ok: true, json: async () => ({ events: [], calendars: [], errors: [] }) }));
    vi.stubGlobal('fetch', fetchMock);

    const cal: any = sharedCalendar(7, {
        calendars: [
            { id: 'good3', name: 'Short', color: '#f0a' },
            { id: 'good6', name: 'Full', color: '#3b82f6' },
            { id: 'bad', name: 'Injected', color: 'red; background: url(https://evil.example)' },
        ]
    }, { view: 'month' }, 'tok');
    await cal.init();

    expect(cal.getCalendarColor('good3')).toBe('#f0a');
    expect(cal.getCalendarColor('good6')).toBe('#3b82f6');
    expect(cal.getCalendarColor('bad')).toBe('#6b7280');
});
