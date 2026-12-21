// @vitest-environment happy-dom
import { beforeEach, describe, expect, it } from 'vitest';
import { readTimelineState, syncNamePrefixBarTimelineLinks, writeTimelineState } from './timelineState.js';

describe('timeline URL state', () => {
    beforeEach(() => {
        window.history.replaceState(null, '', '/tags/timeline?Name=applied&SortBy=Name');
        document.body.innerHTML = '<aside><form aria-label="Filter tags"><input name="Name" value="unsaved"></form></aside>';
    });

    it('restores all chart settings', () => {
        expect(readTimelineState('?timelineMode=updated&timelineGranularity=week&timelineAnchor=2026-08-01')).toEqual({
            timelineMode: 'updated', granularity: 'week', anchor: '2026-08-01',
        });
    });

    it('uses defaults for invalid settings and impossible dates', () => {
        for (const anchor of ['2026-02-30', 'garbage', '2026-13-01']) {
            expect(readTimelineState(`?timelineMode=bad&timelineGranularity=bad&timelineAnchor=${anchor}`, '2026-09-07')).toEqual({
                timelineMode: 'created', granularity: 'month', anchor: '2026-09-07',
            });
        }
    });

    it('updates the URL and GET form without applying pending edits or duplicating fields', () => {
        const state = { timelineMode: 'updated', granularity: 'year', anchor: '2025-01-01' };
        writeTimelineState(state);
        writeTimelineState({ ...state, granularity: 'week' });
        const params = new URLSearchParams(window.location.search);
        expect(params.get('Name')).toBe('applied');
        expect(params.get('SortBy')).toBe('Name');
        expect(readTimelineState(window.location.search)).toEqual({ ...state, granularity: 'week' });
        const form = document.querySelector('form')!;
        expect(form.querySelectorAll('input[type="hidden"]')).toHaveLength(3);
        const submitted = new FormData(form);
        expect(submitted.get('Name')).toBe('unsaved');
        expect(submitted.get('timelineGranularity')).toBe('week');
        expect(submitted.get('timelineAnchor')).toBe('2025-01-01');
    });

    it('reads and canonicalizes case-variant timeline URL parameters without duplicates', () => {
        expect(
            readTimelineState('?TimelineMode=updated&TIMELINEGRANULARITY=week&timelineanchor=2026-08-01'),
        ).toEqual({
            timelineMode: 'updated',
            granularity: 'week',
            anchor: '2026-08-01',
        });

        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Fa%2F&TimelineMode=updated&TimelineGranularity=year&TIMELINEANCHOR=2025-01-01',
        );
        writeTimelineState({ timelineMode: 'created', granularity: 'week', anchor: '2026-08-01' });

        const params = new URLSearchParams(window.location.search);
        expect([...params.keys()]).toEqual(['NamePrefix', 'timelineMode', 'timelineGranularity', 'timelineAnchor']);
        expect(params.get('NamePrefix')).toBe('/a/');
        expect(params.get('timelineMode')).toBe('created');
        expect(params.get('timelineGranularity')).toBe('week');
        expect(params.get('timelineAnchor')).toBe('2026-08-01');
    });

    it('synchronizes name-prefix-bar links when timeline state changes', () => {
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Fa%2Fb%2F&SortBy=name&timelineMode=created&timelineGranularity=month&timelineAnchor=2026-09-01',
        );
        document.body.innerHTML = `
            <div class="name-prefix-bar" data-testid="name-prefix-bar">
                <span class="name-prefix-bar-value">
                    <a id="parent-a" href="/resources/timeline?NamePrefix=%2Fa%2F&amp;SortBy=name&amp;TimelineMode=created&amp;timelineGranularity=month&amp;timelineAnchor=2026-09-01&amp;page=2">a</a>
                </span>
                <a id="clear-link" href="/resources/timeline?SortBy=name&amp;timelineMode=created&amp;PAGE=3" class="name-prefix-bar-clear">Clear</a>
            </div>
        `;

        writeTimelineState({ timelineMode: 'updated', granularity: 'week', anchor: '2026-08-15' });

        const parentUrl = new URL(document.getElementById('parent-a')!.getAttribute('href')!, 'http://localhost');
        expect(parentUrl.pathname).toBe('/resources/timeline');
        expect(parentUrl.searchParams.get('NamePrefix')).toBe('/a/');
        expect(parentUrl.searchParams.get('SortBy')).toBe('name');
        expect(parentUrl.searchParams.getAll('timelineMode')).toEqual(['updated']);
        expect(parentUrl.searchParams.has('TimelineMode')).toBe(false);
        expect(parentUrl.searchParams.getAll('timelineGranularity')).toEqual(['week']);
        expect(parentUrl.searchParams.getAll('timelineAnchor')).toEqual(['2026-08-15']);
        expect(parentUrl.searchParams.has('page')).toBe(false);

        const clearUrl = new URL(document.getElementById('clear-link')!.getAttribute('href')!, 'http://localhost');
        expect(clearUrl.pathname).toBe('/resources/timeline');
        expect(clearUrl.searchParams.has('NamePrefix')).toBe(false);
        expect(clearUrl.searchParams.get('SortBy')).toBe('name');
        expect(clearUrl.searchParams.getAll('timelineMode')).toEqual(['updated']);
        expect(clearUrl.searchParams.getAll('timelineGranularity')).toEqual(['week']);
        expect(clearUrl.searchParams.getAll('timelineAnchor')).toEqual(['2026-08-15']);
        expect(clearUrl.searchParams.has('PAGE')).toBe(false);
    });

    it('synchronizes data-path-query on collapsed name-prefix-bar expansion buttons', () => {
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Fa%2Fb%2Fc%2Fd%2Fe%2Ff%2Fg%2Fh%2F&Name=foo&timelineMode=created&timelineGranularity=month&timelineAnchor=2026-09-01',
        );
        document.body.innerHTML = `
            <div class="name-prefix-bar" data-testid="name-prefix-bar">
                <span class="name-prefix-bar-value">
                    <span class="resource-name-path">
                        <button
                            id="expand-with-query"
                            type="button"
                            class="resource-name-path-expand"
                            data-path-expand="/a/b/c/d/e/f/g/h/"
                            data-path-base="/resources/timeline"
                            data-path-query="Name=foo&amp;TimelineMode=created&amp;timelineGranularity=month&amp;TIMELINEANCHOR=2026-09-01&amp;PAGE=4"
                            data-path-start="2"
                            data-path-end="6"
                        >Show 4 more</button>
                        <button
                            id="expand-no-query"
                            type="button"
                            class="resource-name-path-expand"
                            data-path-expand="/a/b/c/d/e/f/g/h/"
                            data-path-base="/resources/timeline"
                            data-path-start="2"
                            data-path-end="6"
                        >Show 4 more</button>
                    </span>
                </span>
            </div>
        `;

        writeTimelineState({ timelineMode: 'updated', granularity: 'week', anchor: '2026-08-15' });

        const withQueryRaw = document.getElementById('expand-with-query')!.getAttribute('data-path-query')!;
        expect(withQueryRaw.startsWith('?')).toBe(false);
        const withQueryParams = new URLSearchParams(withQueryRaw);
        expect(withQueryParams.get('Name')).toBe('foo');
        expect(withQueryParams.getAll('timelineMode')).toEqual(['updated']);
        expect(withQueryParams.has('TimelineMode')).toBe(false);
        expect(withQueryParams.getAll('timelineGranularity')).toEqual(['week']);
        expect(withQueryParams.getAll('timelineAnchor')).toEqual(['2026-08-15']);
        expect(withQueryParams.has('TIMELINEANCHOR')).toBe(false);
        expect(withQueryParams.has('PAGE')).toBe(false);

        const noQueryRaw = document.getElementById('expand-no-query')!.getAttribute('data-path-query')!;
        expect(noQueryRaw.startsWith('?')).toBe(false);
        const noQueryParams = new URLSearchParams(noQueryRaw);
        expect([...noQueryParams.keys()]).toEqual(['timelineMode', 'timelineGranularity', 'timelineAnchor']);
        expect(noQueryParams.get('timelineMode')).toBe('updated');
        expect(noQueryParams.get('timelineGranularity')).toBe('week');
        expect(noQueryParams.get('timelineAnchor')).toBe('2026-08-15');

        // Clearing timeline params removes data-path-query when no other params remain,
        // while keeping unrelated params on the button that had them.
        syncNamePrefixBarTimelineLinks({});
        expect(document.getElementById('expand-no-query')!.hasAttribute('data-path-query')).toBe(false);
        expect(document.getElementById('expand-with-query')!.getAttribute('data-path-query')).toBe('Name=foo');
    });
});
