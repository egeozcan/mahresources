// @vitest-environment happy-dom
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import timeline, { parseDateBound, compareDateBounds } from './timeline.js';
import { expandPathSegments } from '../webcomponents/resourceNamePath.js';

// Mock ResizeObserver to be constructable
global.ResizeObserver = vi.fn(function () {
    return {
        observe: vi.fn(),
        unobserve: vi.fn(),
        disconnect: vi.fn(),
    };
});

describe('timeline component', () => {
    let component;
    const mockApiUrl = '/v1/test/timeline';
    const mockEntityType = 'test';
    const mockDefaultView = '/test';

    beforeEach(() => {
        vi.clearAllMocks();
        vi.restoreAllMocks();
        document.body.innerHTML = '';
        delete (window as any).Alpine;
        window.history.replaceState(null, '', '/resources/timeline');
        component = timeline({
            apiUrl: mockApiUrl,
            entityType: mockEntityType,
            defaultView: mockDefaultView
        });
        // Mock $el
        component.$el = { clientWidth: 1200 };
    });

    afterEach(() => {
        component?.destroy?.();
        vi.unstubAllGlobals();
    });

    it('should calculate columns without mutating state in calculateColumns', () => {
        component.columns = 10;
        const result = component.calculateColumns();

        expect(result).toBe(20); // 1200 / 60 = 20
        expect(component.columns).toBe(10); // State should not have changed
    });

    it('should update columns in init', () => {
        // Mock fetchBuckets
        component.fetchBuckets = vi.fn();

        component.init();
        expect(component.columns).toBe(20);
        expect(component.fetchBuckets).toHaveBeenCalled();
        expect(global.ResizeObserver).toHaveBeenCalled();
    });

    it('should respect min/max column bounds', () => {
        component.$el.clientWidth = 100;
        expect(component.calculateColumns()).toBe(5); // Math.max(5, floor(100/60))

        component.$el.clientWidth = 3000;
        expect(component.calculateColumns()).toBe(30); // Math.min(30, floor(3000/60))
    });

    it('should update columns on resize if they change', () => {
        component.fetchBuckets = vi.fn();
        component.init();

        const resizeCallback = (global.ResizeObserver as any).mock.calls[0][0];

        // Change width to trigger new column count
        component.$el.clientWidth = 600; // should be 10 cols

        resizeCallback();

        expect(component.columns).toBe(10);
        expect(component.fetchBuckets).toHaveBeenCalledTimes(2); // once in init, once on resize
    });

    it('should NOT update buckets on resize if columns stay same', () => {
        component.fetchBuckets = vi.fn();
        component.init();

        const resizeCallback = (global.ResizeObserver as any).mock.calls[0][0];

        // Change width but keep cols same
        component.$el.clientWidth = 1210; // still 20 cols

        resizeCallback();

        expect(component.columns).toBe(20);
        expect(component.fetchBuckets).toHaveBeenCalledTimes(1); // only once in init
    });

    it('deduplicates case-variant createdAfter/createdBefore and page params on drill-down', () => {
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Ffoo%2F&createdAfter=2026-01-01&createdBefore=2026-12-31&PAGE=3&timelineMode=created',
        );
        component = timeline({
            apiUrl: '/v1/resources/timeline',
            entityType: 'resource',
            defaultView: '/resources',
        });
        component.buckets = [
            { label: '2026-03', start: '2026-03-01T00:00:00Z', end: '2026-04-01T00:00:00Z', created: 5, updated: 2 },
        ];
        component.selectedBar = 0;
        component.selectedBarType = 'created';

        const drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.pathname).toBe('/resources');
        expect([...drillUrl.searchParams.keys()]).toEqual(['NamePrefix', 'CreatedAfter', 'CreatedBefore']);
        expect(drillUrl.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-03-01']);
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2026-04-01']);
        expect(drillUrl.searchParams.has('createdAfter')).toBe(false);
        expect(drillUrl.searchParams.has('createdBefore')).toBe(false);
        expect(drillUrl.searchParams.has('PAGE')).toBe(false);
        expect(drillUrl.searchParams.has('timelineMode')).toBe(false);
    });

    it('deduplicates case-variant updatedAfter/updatedBefore and page params on updated drill-down', () => {
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Ffoo%2F&updatedAfter=2026-01-01&UPDATEDBEFORE=2026-12-31&Page=2',
        );
        component = timeline({
            apiUrl: '/v1/resources/timeline',
            entityType: 'resource',
            defaultView: '/resources',
        });
        component.buckets = [
            { label: '2026-03', start: '2026-03-01T00:00:00Z', end: '2026-04-01T00:00:00Z', created: 1, updated: 4 },
        ];
        component.selectedBar = 0;
        component.selectedBarType = 'updated';

        const drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect([...drillUrl.searchParams.keys()]).toEqual(['NamePrefix', 'UpdatedAfter', 'UpdatedBefore']);
        expect(drillUrl.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(drillUrl.searchParams.getAll('UpdatedAfter')).toEqual(['2026-03-01']);
        expect(drillUrl.searchParams.getAll('UpdatedBefore')).toEqual(['2026-04-01']);
        expect(drillUrl.searchParams.has('updatedAfter')).toBe(false);
        expect(drillUrl.searchParams.has('UPDATEDBEFORE')).toBe(false);
        expect(drillUrl.searchParams.has('Page')).toBe(false);
    });

    it('canonicalizes case-variant Columns, Granularity, Anchor, and TimelineMode in fetchBuckets and init', async () => {
        const fetchMock = vi.fn(async () => ({
            ok: true,
            json: async () => ({ buckets: [], hasMore: { left: false, right: false } }),
        }));
        vi.stubGlobal('fetch', fetchMock);

        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Fa%2F&Columns=12&Granularity=yearly&Anchor=2025-01-01&TimelineMode=updated&TimelineGranularity=week&TimelineAnchor=2026-08-01',
        );
        component = timeline({
            apiUrl: '/v1/resources/timeline',
            entityType: 'resources',
            defaultView: '/resources',
        });
        component.$el = { clientWidth: 1200 };
        component.$refs = { chart: document.createElement('div') };

        component.init();
        await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledOnce());

        // URL state is canonicalized to lowercase timeline* params without duplicates.
        const pageParams = new URLSearchParams(window.location.search);
        expect(pageParams.has('TimelineMode')).toBe(false);
        expect(pageParams.has('TimelineGranularity')).toBe(false);
        expect(pageParams.has('TimelineAnchor')).toBe(false);
        expect(pageParams.getAll('timelineMode')).toEqual(['updated']);
        expect(pageParams.getAll('timelineGranularity')).toEqual(['week']);
        expect(pageParams.getAll('timelineAnchor')).toEqual(['2026-08-01']);

        // API request deduplicates Columns/Granularity/Anchor and drops Timeline* page params.
        const apiUrl = new URL(fetchMock.mock.calls[0][0], 'http://localhost');
        expect(apiUrl.pathname).toBe('/v1/resources/timeline');
        expect(apiUrl.searchParams.has('Columns')).toBe(false);
        expect(apiUrl.searchParams.has('Granularity')).toBe(false);
        expect(apiUrl.searchParams.has('Anchor')).toBe(false);
        expect(apiUrl.searchParams.has('TimelineMode')).toBe(false);
        expect(apiUrl.searchParams.has('timelineMode')).toBe(false);
        expect(apiUrl.searchParams.getAll('columns')).toEqual(['20']);
        expect(apiUrl.searchParams.getAll('granularity')).toEqual(['weekly']);
        expect(apiUrl.searchParams.getAll('anchor')).toEqual(['2026-08-01']);
        expect(apiUrl.searchParams.get('NamePrefix')).toBe('/a/');
    });

    it('registers preview refresh with lightbox store and re-fetches /resources.body and chart buckets', async () => {
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Fa%2F&timelineMode=created&timelineGranularity=month&timelineAnchor=2026-03-31',
        );

        let registeredRefresh: (() => Promise<void>) | null = null;
        const initFromDOM = vi.fn();
        const setPreviewRefresh = vi.fn((fn: (() => Promise<void>) | null) => {
            registeredRefresh = fn;
            lightboxStore._previewRefresh = fn;
        });
        const lightboxStore: Record<string, any> = {
            isOpen: false,
            _previewRefresh: null,
            initFromDOM,
            setPreviewRefresh,
        };
        (window as any).Alpine = {
            store: (name: string) => (name === 'lightbox' ? lightboxStore : null),
        };

        let previewCall = 0;
        const fetchMock = vi.fn(async (url: string) => {
            if (url.startsWith('/resources.body?')) {
                previewCall++;
                return {
                    ok: true,
                    text: async () => previewCall === 1
                        ? '<div data-list-container><a data-lightbox-item data-resource-id="1">/a/old.jpg</a></div>'
                        : '<div data-list-container><a data-lightbox-item data-resource-id="2">/a/remaining.jpg</a></div>',
                };
            }
            if (url.startsWith('/v1/resources/timeline?')) {
                return {
                    ok: true,
                    json: async () => ({
                        buckets: [
                            { label: '2026-03', start: '2026-03-01T00:00:00Z', end: '2026-04-01T00:00:00Z', created: 1, updated: 1 },
                        ],
                        hasMore: { left: false, right: false },
                    }),
                };
            }
            throw new Error(`Unexpected fetch URL: ${url}`);
        });
        vi.stubGlobal('fetch', fetchMock);

        const chartEl = document.createElement('div');
        component = timeline({
            apiUrl: '/v1/resources/timeline',
            entityType: 'resources',
            defaultView: '/resources',
        });
        component.$el = document.createElement('section');
        component.$refs = { chart: chartEl };
        component.$nextTick = (cb: () => void) => cb();
        component.buckets = [
            { label: '2026-03', start: '2026-03-01T00:00:00Z', end: '2026-04-01T00:00:00Z', created: 2, updated: 1 },
        ];

        await component.selectBar(0, 'created');
        expect(setPreviewRefresh).toHaveBeenCalledTimes(1);
        expect(typeof registeredRefresh).toBe('function');
        expect(component.previewHtml).toContain('/a/old.jpg');
        expect(component.previewTotalCount).toBe(2);

        fetchMock.mockClear();
        initFromDOM.mockClear();

        // Simulate lightbox calling the registered preview refresh callback after rename + close.
        await registeredRefresh!();

        const requestedUrls = fetchMock.mock.calls.map(([u]) => String(u));
        expect(requestedUrls.some((u) => u.startsWith('/resources/timeline.body'))).toBe(false);
        const bodyReq = requestedUrls.find((u) => u.startsWith('/resources.body?'));
        const timelineReq = requestedUrls.find((u) => u.startsWith('/v1/resources/timeline?'));
        expect(bodyReq).toBeDefined();
        expect(timelineReq).toBeDefined();

        const bodyUrl = new URL(bodyReq!, 'http://localhost');
        expect(bodyUrl.searchParams.get('NamePrefix')).toBe('/a/');
        expect(bodyUrl.searchParams.get('CreatedAfter')).toBe('2026-03-01');
        expect(bodyUrl.searchParams.get('CreatedBefore')).toBe('2026-04-01');
        expect(bodyUrl.searchParams.get('pageSize')).toBe('20');

        expect(component.previewHtml).toContain('/a/remaining.jpg');
        expect(component.previewHtml).not.toContain('/a/old.jpg');
        expect(component.buckets[0].created).toBe(1);
        expect(component.previewTotalCount).toBe(1);
        expect(component.previewTitle).toBe('2026-03 \u2014 1 created');
        expect(initFromDOM).toHaveBeenCalledTimes(1);

        // Closing preview unregisters the lightbox callback.
        component.closePreview();
        expect(setPreviewRefresh).toHaveBeenLastCalledWith(null);
        expect(registeredRefresh).toBeNull();
    });

    it('refreshes open bucket preview on direct inline-edit:saved without double-fetching while lightbox is open', async () => {
        window.history.replaceState(null, '', '/resources/timeline?NamePrefix=%2Fa%2F');

        const lightboxStore: Record<string, any> = {
            isOpen: false,
            _previewRefresh: null,
            initFromDOM: vi.fn(),
            setPreviewRefresh: vi.fn((fn: any) => {
                lightboxStore._previewRefresh = fn;
            }),
        };
        (window as any).Alpine = {
            store: (name: string) => (name === 'lightbox' ? lightboxStore : null),
        };

        const fetchMock = vi.fn(async (url: string) => {
            if (url.startsWith('/resources.body?')) {
                return { ok: true, text: async () => '<div>updated preview</div>' };
            }
            return {
                ok: true,
                json: async () => ({
                    buckets: [
                        { label: '2026-03', start: '2026-03-01T00:00:00Z', end: '2026-04-01T00:00:00Z', created: 1, updated: 0 },
                    ],
                    hasMore: { left: false, right: false },
                }),
            };
        });
        vi.stubGlobal('fetch', fetchMock);

        component = timeline({
            apiUrl: '/v1/resources/timeline',
            entityType: 'resources',
            defaultView: '/resources',
        });
        component.$el = document.createElement('section');
        component.$refs = { chart: document.createElement('div') };
        component.$nextTick = (cb: () => void) => cb();

        component.init();
        await vi.waitFor(() => expect(component.buckets).toHaveLength(1));
        await component.selectBar(0, 'created');
        fetchMock.mockClear();

        // While lightbox is open, inline-edit:saved must not double-fetch.
        lightboxStore.isOpen = true;
        window.dispatchEvent(new CustomEvent('inline-edit:saved', {
            detail: { entityType: 'resource', entityId: '1', field: 'name', value: '/b/new.jpg', source: 'lightbox' },
        }));
        expect(fetchMock).not.toHaveBeenCalled();

        // Even after close, lightbox-sourced event skips because setPreviewRefresh handles it.
        lightboxStore.isOpen = false;
        window.dispatchEvent(new CustomEvent('inline-edit:saved', {
            detail: { entityType: 'resource', entityId: '1', field: 'name', value: '/b/new.jpg', source: 'lightbox' },
        }));
        expect(fetchMock).not.toHaveBeenCalled();

        // Direct inline-edit outside lightbox refreshes preview and buckets immediately.
        window.dispatchEvent(new CustomEvent('inline-edit:saved', {
            detail: { entityType: 'resource', entityId: '1', field: 'name', value: '/b/direct.jpg' },
        }));
        await vi.waitFor(() => {
            const urls = fetchMock.mock.calls.map(([u]) => String(u));
            expect(urls.some((u) => u.startsWith('/resources.body?'))).toBe(true);
            expect(urls.some((u) => u.startsWith('/v1/resources/timeline?'))).toBe(true);
        });

        // Destroy removes the listener and clears the registered lightbox refresh hook.
        fetchMock.mockClear();
        component.destroy();
        expect(lightboxStore.setPreviewRefresh).toHaveBeenLastCalledWith(null);
        window.dispatchEvent(new CustomEvent('inline-edit:saved', {
            detail: { entityType: 'resource', entityId: '1', field: 'name', value: '/c/after-destroy.jpg' },
        }));
        expect(fetchMock).not.toHaveBeenCalled();
    });

    it('updates name-prefix-bar parent and clear links when timelineMode and granularity change', () => {
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Fa%2Fb%2F&SortBy=name&timelineMode=created&timelineGranularity=month&timelineAnchor=2026-09-01',
        );
        document.body.innerHTML = `
            <div class="name-prefix-bar" data-testid="name-prefix-bar">
                <span class="name-prefix-bar-value">
                    <a id="prefix-parent" href="/resources/timeline?NamePrefix=%2Fa%2F&amp;SortBy=name&amp;timelineMode=created&amp;timelineGranularity=month&amp;timelineAnchor=2026-09-01&amp;page=2">a</a>
                </span>
                <a id="prefix-clear" href="/resources/timeline?SortBy=name&amp;timelineMode=created&amp;timelineGranularity=month&amp;timelineAnchor=2026-09-01&amp;page=4" class="name-prefix-bar-clear">Clear</a>
            </div>
        `;

        component = timeline({
            apiUrl: '/v1/resources/timeline',
            entityType: 'resources',
            defaultView: '/resources',
        });
        component.$el = { clientWidth: 1200 };
        component.$refs = { chart: document.createElement('div') };
        component.fetchBuckets = vi.fn();

        component.setTimelineMode('updated');
        component.setGranularity('week');

        const parentUrl = new URL(document.getElementById('prefix-parent')!.getAttribute('href')!, 'http://localhost');
        expect(parentUrl.pathname).toBe('/resources/timeline');
        expect(parentUrl.searchParams.get('NamePrefix')).toBe('/a/');
        expect(parentUrl.searchParams.get('SortBy')).toBe('name');
        expect(parentUrl.searchParams.get('timelineMode')).toBe('updated');
        expect(parentUrl.searchParams.get('timelineGranularity')).toBe('week');
        expect(parentUrl.searchParams.get('timelineAnchor')).toBe(component.anchor);
        expect(parentUrl.searchParams.has('page')).toBe(false);

        const clearUrl = new URL(document.getElementById('prefix-clear')!.getAttribute('href')!, 'http://localhost');
        expect(clearUrl.pathname).toBe('/resources/timeline');
        expect(clearUrl.searchParams.has('NamePrefix')).toBe(false);
        expect(clearUrl.searchParams.get('SortBy')).toBe('name');
        expect(clearUrl.searchParams.get('timelineMode')).toBe('updated');
        expect(clearUrl.searchParams.get('timelineGranularity')).toBe('week');
        expect(clearUrl.searchParams.get('timelineAnchor')).toBe(component.anchor);
        expect(clearUrl.searchParams.has('page')).toBe(false);
    });

    it('synchronizes data-path-query on collapsed name-prefix-bar expansion buttons across mode, granularity, and anchor changes', () => {
        const deepPath = '/d1/d2/d3/d4/d5/d6/d7/d8/';
        window.history.replaceState(
            null,
            '',
            `/resources/timeline?NamePrefix=${encodeURIComponent(deepPath)}&Name=foo&timelineMode=created&timelineGranularity=month&timelineAnchor=2026-09-01`,
        );
        document.body.innerHTML = `
            <div class="name-prefix-bar" data-testid="name-prefix-bar">
                <span class="name-prefix-bar-value">
                    <span class="resource-name-path">
                        <a href="/resources/timeline?Name=foo&amp;NamePrefix=%2Fd1%2F&amp;timelineMode=created">d1</a>
                        <button
                            id="expand-filtered"
                            type="button"
                            class="resource-name-path-expand"
                            data-path-expand="${deepPath}"
                            data-path-base="/resources/timeline"
                            data-path-query="Name=foo&amp;timelineMode=created&amp;timelineGranularity=month&amp;timelineAnchor=2026-09-01&amp;page=2"
                            data-path-start="2"
                            data-path-end="6"
                        >Show 4 more</button>
                        <button
                            id="expand-bare"
                            type="button"
                            class="resource-name-path-expand"
                            data-path-expand="${deepPath}"
                            data-path-base="/resources/timeline"
                            data-path-start="2"
                            data-path-end="6"
                        >Show 4 more</button>
                    </span>
                </span>
                <a href="/resources/timeline?Name=foo&amp;timelineMode=created" class="name-prefix-bar-clear">Clear</a>
            </div>
        `;

        component = timeline({
            apiUrl: '/v1/resources/timeline',
            entityType: 'resources',
            defaultView: '/resources',
        });
        component.$el = { clientWidth: 1200 };
        component.$refs = { chart: document.createElement('div') };
        component.fetchBuckets = vi.fn();
        component.buckets = [
            { label: '2026-07', start: '2026-07-01T00:00:00Z', end: '2026-08-01T00:00:00Z', created: 1, updated: 2 },
        ];

        component.setTimelineMode('updated');
        component.setGranularity('week');
        component.prev();
        expect(component.anchor).toBe('2026-07-01');

        const filteredBtn = document.getElementById('expand-filtered') as HTMLButtonElement;
        const filteredQuery = filteredBtn.getAttribute('data-path-query')!;
        expect(filteredQuery.startsWith('?')).toBe(false);
        const filteredParams = new URLSearchParams(filteredQuery);
        expect(filteredParams.get('Name')).toBe('foo');
        expect(filteredParams.getAll('timelineMode')).toEqual(['updated']);
        expect(filteredParams.getAll('timelineGranularity')).toEqual(['week']);
        expect(filteredParams.getAll('timelineAnchor')).toEqual([component.anchor]);
        expect(filteredParams.has('page')).toBe(false);

        const bareBtn = document.getElementById('expand-bare') as HTMLButtonElement;
        const bareQuery = bareBtn.getAttribute('data-path-query')!;
        expect(bareQuery.startsWith('?')).toBe(false);
        const bareParams = new URLSearchParams(bareQuery);
        expect(bareParams.getAll('timelineMode')).toEqual(['updated']);
        expect(bareParams.getAll('timelineGranularity')).toEqual(['week']);
        expect(bareParams.getAll('timelineAnchor')).toEqual([component.anchor]);

        // Expanding the button after switching timeline state produces links with the updated timeline state.
        expect(expandPathSegments(filteredBtn)).toBe(true);
        const expandedLink = document.querySelector<HTMLAnchorElement>(
            '[data-testid="name-prefix-bar"] a[href*="NamePrefix=%2Fd1%2Fd2%2Fd3%2F"]',
        );
        expect(expandedLink).not.toBeNull();
        const expandedUrl = new URL(expandedLink!.getAttribute('href')!, 'http://localhost');
        expect(expandedUrl.pathname).toBe('/resources/timeline');
        expect(expandedUrl.searchParams.get('Name')).toBe('foo');
        expect(expandedUrl.searchParams.get('NamePrefix')).toBe('/d1/d2/d3/');
        expect(expandedUrl.searchParams.get('timelineMode')).toBe('updated');
        expect(expandedUrl.searchParams.get('timelineGranularity')).toBe('week');
        expect(expandedUrl.searchParams.get('timelineAnchor')).toBe(component.anchor);
        expect(expandedUrl.searchParams.has('page')).toBe(false);
    });

    it('intersects narrower existing createdAfter/createdBefore filters with bucket bounds on drill-down', () => {
        const marchBucket = {
            label: '2026-03',
            start: '2026-03-01T00:00:00Z',
            end: '2026-04-01T00:00:00Z',
            created: 3,
            updated: 1,
        };

        // Narrower after bound inside March bucket: keeps 2026-03-15, uses bucket end 2026-04-01.
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Ffoo%2F&createdAfter=2026-03-15',
        );
        component = timeline({
            apiUrl: '/v1/resources/timeline',
            entityType: 'resource',
            defaultView: '/resources',
        });
        component.buckets = [marchBucket];
        component.selectedBar = 0;
        component.selectedBarType = 'created';

        let drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(drillUrl.searchParams.has('createdAfter')).toBe(false);
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-03-15']);
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2026-04-01']);

        // Narrower before bound inside March bucket: uses bucket start 2026-03-01, keeps 2026-03-10.
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Ffoo%2F&createdBefore=2026-03-10',
        );
        drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.has('createdBefore')).toBe(false);
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-03-01']);
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2026-03-10']);

        // Both bounds narrower than March bucket: keeps both 2026-03-10 and 2026-03-20.
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Ffoo%2F&createdAfter=2026-03-10&createdBefore=2026-03-20',
        );
        drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.has('createdAfter')).toBe(false);
        expect(drillUrl.searchParams.has('createdBefore')).toBe(false);
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-03-10']);
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2026-03-20']);

        // Wider bounds than March bucket: narrows to March bucket.
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Ffoo%2F&createdAfter=2026-01-01&createdBefore=2026-12-31',
        );
        drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-03-01']);
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2026-04-01']);
    });

    it('handles RFC3339 instant vs calendar-date boundary comparisons accurately on drill-down', () => {
        const marchBucket = {
            label: '2026-03',
            start: '2026-03-01T00:00:00Z',
            end: '2026-04-01T00:00:00Z',
            created: 2,
            updated: 0,
        };
        const weekEndingMar15 = {
            label: 'Mar 08',
            start: '2026-03-08T00:00:00Z',
            end: '2026-03-15T00:00:00Z',
            created: 2,
            updated: 0,
        };

        component = timeline({
            apiUrl: '/v1/resources/timeline',
            entityType: 'resource',
            defaultView: '/resources',
        });
        component.selectedBar = 0;
        component.selectedBarType = 'created';

        // createdAfter=2026-03-01T08:00:00Z is later than bucket start 2026-03-01 (00:00:00Z).
        // createdBefore=2026-03-15T12:00:00Z is earlier than March bucket end 2026-04-01 (00:00:00Z).
        component.buckets = [marchBucket];
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?createdAfter=2026-03-01T08:00:00Z&createdBefore=2026-03-15T12:00:00Z',
        );
        let drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-03-01T08:00:00Z']);
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2026-03-15T12:00:00Z']);

        // createdBefore=2026-03-15T12:00:00Z vs bucket end 2026-03-15 (exclusive midnight 2026-03-15T00:00:00Z):
        // bucket end 2026-03-15 is earlier than noon on March 15, so bucket end wins (no widening!).
        component.buckets = [weekEndingMar15];
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?createdBefore=2026-03-15T12:00:00Z',
        );
        drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-03-08']);
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2026-03-15']);

        // Timezone offset comparison: 2026-03-01T00:00:00+02:00 (= 2026-02-28T22:00:00Z) is earlier than
        // 2026-03-01 (bucket start wins), while 2026-03-01T00:00:00-02:00 (= 2026-03-01T02:00:00Z) is later (existing wins).
        component.buckets = [marchBucket];
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?createdAfter=2026-03-01T00:00:00%2B02:00&createdBefore=2026-04-01T00:00:00Z',
        );
        drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-03-01']);
        // On tie at 2026-04-01T00:00:00Z, bare date 2026-04-01 stays tighter on SQLite.
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2026-04-01']);

        window.history.replaceState(
            null,
            '',
            '/resources/timeline?createdAfter=2026-03-01T00:00:00-02:00',
        );
        drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-03-01T00:00:00-02:00']);

        // Unparseable non-empty existing bounds fail closed and are preserved
        // rather than silently widened to the bucket bounds.
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?createdAfter=not-a-date&createdBefore=2026-02-30',
        );
        drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['not-a-date']);
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2026-02-30']);

        // Empty existing bounds are treated as unset and narrow to the bucket bounds.
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?createdAfter=&createdBefore=',
        );
        drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-03-01']);
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2026-04-01']);
    });

    it('handles Go-accepted >9-digit RFC3339 fractional seconds, nanosecond precision, and truncation past 9 digits', () => {
        const decBucket = {
            label: '2026-12',
            start: '2026-12-01T00:00:00Z',
            end: '2027-01-01T00:00:00Z',
            created: 4,
            updated: 2,
        };

        component = timeline({
            apiUrl: '/v1/resources/timeline',
            entityType: 'resource',
            defaultView: '/resources',
        });
        component.buckets = [decBucket];
        component.selectedBar = 0;
        component.selectedBarType = 'created';

        // 10 fractional digits on CreatedAfter inside December bucket must NOT widen to 2026-12-01.
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?CreatedAfter=2026-12-01T01:00:00.1234567890Z',
        );
        let drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-12-01T01:00:00.1234567890Z']);
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2027-01-01']);

        // 12 fractional digits on CreatedBefore inside December bucket preserves the tighter upper bound.
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?CreatedBefore=2026-12-15T23:59:59.999999999999Z',
        );
        drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-12-01']);
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2026-12-15T23:59:59.999999999999Z']);

        // Wider >9-digit bound outside December bucket still narrows cleanly to the bucket bound.
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?CreatedAfter=2026-11-15T01:00:00.1234567890Z&CreatedBefore=2027-02-01T00:00:00,1234567890Z',
        );
        drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-12-01']);
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2027-01-01']);

        // Sub-millisecond instants differing only at nanosecond digit 9 order accurately.
        const ns1 = parseDateBound('2026-12-01T00:00:00.000000001Z');
        const ns2 = parseDateBound('2026-12-01T00:00:00.000000002Z');
        expect(ns1).not.toBeNull();
        expect(ns2).not.toBeNull();
        expect(compareDateBounds(ns1!, ns2!)).toBe(-1);
        expect(compareDateBounds(ns2!, ns1!)).toBe(1);

        // Digits past the 9th fractional digit are truncated to match Go's time.Parse.
        const trunc0 = parseDateBound('2026-12-01T01:00:00.1234567890Z');
        const trunc9 = parseDateBound('2026-12-01T01:00:00.1234567899Z');
        expect(trunc0).not.toBeNull();
        expect(trunc9).not.toBeNull();
        expect(compareDateBounds(trunc0!, trunc9!)).toBe(0);

        // Duplicate params differing at digit 9 pick the tighter nanosecond instant.
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?createdAfter=2026-12-01T00:00:00.000000001Z&CreatedAfter=2026-12-01T00:00:00.000000002Z&createdBefore=2026-12-01T00:00:00.000000002Z&CreatedBefore=2026-12-01T00:00:00.000000001Z',
        );
        drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual(['2026-12-01T00:00:00.000000002Z']);
        expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual(['2026-12-01T00:00:00.000000001Z']);
    });

    it('intersects updatedAfter/updatedBefore in updated mode without modifying unrelated createdAfter filters and applies to preview fetch', async () => {
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Ffoo%2F&createdAfter=2026-01-15&updatedAfter=2026-03-15&UPDATEDBEFORE=2026-03-20T18:30:00Z',
        );

        const fetchMock = vi.fn(async () => ({
            ok: true,
            text: async () => '<div>preview</div>',
        }));
        vi.stubGlobal('fetch', fetchMock);

        component = timeline({
            apiUrl: '/v1/resources/timeline',
            entityType: 'resources',
            defaultView: '/resources',
        });
        component.$el = document.createElement('section');
        component.$refs = { chart: document.createElement('div') };
        component.$nextTick = (cb: () => void) => cb();
        component.buckets = [
            { label: '2026-03', start: '2026-03-01T00:00:00Z', end: '2026-04-01T00:00:00Z', created: 1, updated: 4 },
        ];

        await component.selectBar(0, 'updated');

        const drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(drillUrl.searchParams.get('createdAfter')).toBe('2026-01-15');
        expect(drillUrl.searchParams.has('updatedAfter')).toBe(false);
        expect(drillUrl.searchParams.has('UPDATEDBEFORE')).toBe(false);
        expect(drillUrl.searchParams.getAll('UpdatedAfter')).toEqual(['2026-03-15']);
        expect(drillUrl.searchParams.getAll('UpdatedBefore')).toEqual(['2026-03-20T18:30:00Z']);

        expect(fetchMock).toHaveBeenCalledOnce();
        const previewUrl = new URL(String(fetchMock.mock.calls[0][0]), 'http://localhost');
        expect(previewUrl.pathname).toBe('/resources.body');
        expect(previewUrl.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(previewUrl.searchParams.get('createdAfter')).toBe('2026-01-15');
        expect(previewUrl.searchParams.getAll('UpdatedAfter')).toEqual(['2026-03-15']);
        expect(previewUrl.searchParams.getAll('UpdatedBefore')).toEqual(['2026-03-20T18:30:00Z']);
        expect(previewUrl.searchParams.get('pageSize')).toBe('20');
    });
});
