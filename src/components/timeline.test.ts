// @vitest-environment happy-dom
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import timeline from './timeline.js';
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

    it('keeps the list\'s own created bounds verbatim and drops case-variant page params on drill-down', () => {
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

        // #242: the server ANDs the list's own bounds with the bar, as the
        // chart does, so the drill-down passes them on untouched.
        const drillUrl = new URL(component.showAllUrl, 'http://localhost');
        expect(drillUrl.pathname).toBe('/resources');
        expect([...drillUrl.searchParams.keys()]).toEqual([
            'NamePrefix', 'createdAfter', 'createdBefore', 'TimelineBucket', 'TimelineBucketStart', 'TimelineBucketEnd',
        ]);
        expect(drillUrl.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(drillUrl.searchParams.get('createdAfter')).toBe('2026-01-01');
        expect(drillUrl.searchParams.get('createdBefore')).toBe('2026-12-31');
        expect(drillUrl.searchParams.get('TimelineBucket')).toBe('created');
        expect(drillUrl.searchParams.get('TimelineBucketStart')).toBe('2026-03-01T00:00:00Z');
        expect(drillUrl.searchParams.get('TimelineBucketEnd')).toBe('2026-04-01T00:00:00Z');
        expect(drillUrl.searchParams.has('CreatedAfter')).toBe(false);
        expect(drillUrl.searchParams.has('CreatedBefore')).toBe(false);
        expect(drillUrl.searchParams.has('PAGE')).toBe(false);
        expect(drillUrl.searchParams.has('timelineMode')).toBe(false);
    });

    it('keeps the list\'s own updated bounds verbatim and drops case-variant page params on updated drill-down', () => {
        window.history.replaceState(
            null,
            '',
            '/resources/timeline?NamePrefix=%2Ffoo%2F&updatedAfter=2026-01-01&UPDATEDBEFORE=2026-12-31&Page=2&timelinebucket=created',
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
        expect([...drillUrl.searchParams.keys()]).toEqual([
            'NamePrefix', 'updatedAfter', 'UPDATEDBEFORE', 'TimelineBucket', 'TimelineBucketStart', 'TimelineBucketEnd',
        ]);
        expect(drillUrl.searchParams.get('updatedAfter')).toBe('2026-01-01');
        expect(drillUrl.searchParams.get('UPDATEDBEFORE')).toBe('2026-12-31');
        expect(drillUrl.searchParams.getAll('TimelineBucket')).toEqual(['updated']);
        expect(drillUrl.searchParams.has('timelinebucket')).toBe(false);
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
        expect(bodyUrl.searchParams.get('TimelineBucket')).toBe('created');
        expect(bodyUrl.searchParams.get('TimelineBucketStart')).toBe('2026-03-01T00:00:00Z');
        expect(bodyUrl.searchParams.get('TimelineBucketEnd')).toBe('2026-04-01T00:00:00Z');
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

    it('leaves the list\'s own date bounds, in whatever form, for the server to AND with the bar', () => {
        component = timeline({
            apiUrl: '/v1/resources/timeline',
            entityType: 'resource',
            defaultView: '/resources',
        });
        component.buckets = [
            { label: '2026-03', start: '2026-03-01T00:00:00Z', end: '2026-04-01T00:00:00Z', created: 3, updated: 1 },
        ];
        component.selectedBar = 0;
        component.selectedBarType = 'created';

        for (const [after, before] of [
            ['2026-03-15', '2026-03-20'],
            ['2026-01-01', '2026-12-31'],
            ['2026-03-01T00:00:00+02:00', '2026-03-15T12:00:00.1234567890Z'],
            ['not-a-date', '2026-02-30'],
        ]) {
            window.history.replaceState(
                null,
                '',
                '/resources/timeline?' + new URLSearchParams({ CreatedAfter: after, CreatedBefore: before }).toString(),
            );
            const drillUrl = new URL(component.showAllUrl, 'http://localhost');
            expect(drillUrl.searchParams.getAll('CreatedAfter')).toEqual([after]);
            expect(drillUrl.searchParams.getAll('CreatedBefore')).toEqual([before]);
            expect(drillUrl.searchParams.get('TimelineBucketStart')).toBe('2026-03-01T00:00:00Z');
            expect(drillUrl.searchParams.get('TimelineBucketEnd')).toBe('2026-04-01T00:00:00Z');
        }
    });

    it('sends the updated bar with the list\'s own filters untouched to the preview fetch', async () => {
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
        expect(drillUrl.searchParams.get('updatedAfter')).toBe('2026-03-15');
        expect(drillUrl.searchParams.get('UPDATEDBEFORE')).toBe('2026-03-20T18:30:00Z');
        expect(drillUrl.searchParams.get('TimelineBucket')).toBe('updated');

        expect(fetchMock).toHaveBeenCalledOnce();
        const previewUrl = new URL(String(fetchMock.mock.calls[0][0]), 'http://localhost');
        expect(previewUrl.pathname).toBe('/resources.body');
        expect(previewUrl.searchParams.get('NamePrefix')).toBe('/foo/');
        expect(previewUrl.searchParams.get('createdAfter')).toBe('2026-01-15');
        expect(previewUrl.searchParams.get('updatedAfter')).toBe('2026-03-15');
        expect(previewUrl.searchParams.get('UPDATEDBEFORE')).toBe('2026-03-20T18:30:00Z');
        expect(previewUrl.searchParams.get('TimelineBucket')).toBe('updated');
        expect(previewUrl.searchParams.get('TimelineBucketStart')).toBe('2026-03-01T00:00:00Z');
        expect(previewUrl.searchParams.get('TimelineBucketEnd')).toBe('2026-04-01T00:00:00Z');
        expect(previewUrl.searchParams.get('pageSize')).toBe('20');
    });

    // #242: a bar's drill-down lists exactly the rows the bar counts. It names
    // the bucket itself, and the server applies the chart's own predicate.
    describe('drill-down parameters', () => {
        const bucket = {
            label: '2026-03',
            start: '2026-03-01T00:00:00Z',
            end: '2026-04-01T00:00:00Z',
            created: 2,
            updated: 1,
        };

        it('names the bar as a bucket with its exact instants', () => {
            for (const mode of ['created', 'updated']) {
                const params = component._buildDateParams(bucket, mode);
                expect(params.get('TimelineBucket')).toBe(mode);
                expect(params.get('TimelineBucketStart')).toBe(bucket.start);
                expect(params.get('TimelineBucketEnd')).toBe(bucket.end);
            }
        });

        it("keeps the list's own date filters instead of overwriting them", () => {
            window.history.replaceState(null, '', '/resources/timeline?CreatedAfter=2026-03-15&UpdatedBefore=2026-12-31&Name=x&page=3&timelineMode=updated');
            const params = component._buildDateParams(bucket, 'created');
            expect(params.get('CreatedAfter')).toBe('2026-03-15');
            expect(params.get('UpdatedBefore')).toBe('2026-12-31');
            expect(params.has('CreatedBefore')).toBe(false);
            expect(params.has('UpdatedAfter')).toBe(false);
            expect(params.get('Name')).toBe('x');
            expect(params.has('page')).toBe(false);
            expect(params.has('timelineMode')).toBe(false);
        });

        it('replaces a bucket the page URL already carries', () => {
            window.history.replaceState(null, '', '/resources/timeline?TimelineBucket=updated&TimelineBucketStart=2025-01-01T00:00:00Z&TimelineBucketEnd=2025-02-01T00:00:00Z');
            const params = component._buildDateParams(bucket, 'created');
            expect(params.getAll('TimelineBucket')).toEqual(['created']);
            expect(params.getAll('TimelineBucketStart')).toEqual([bucket.start]);
            expect(params.getAll('TimelineBucketEnd')).toEqual([bucket.end]);
        });

        it('does not narrow the chart to a bucket the page URL carries', async () => {
            window.history.replaceState(null, '', '/resources/timeline?Name=x&TimelineBucket=updated&TimelineBucketStart=2025-01-01T00:00:00Z&TimelineBucketEnd=2025-02-01T00:00:00Z&calendarDate=created&calendarDay=2025-01-02');
            const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
                new Response(JSON.stringify({ buckets: [], hasMore: { left: false, right: false } }), { status: 200 }),
            );
            component.renderChart = vi.fn();
            await component.fetchBuckets();
            const requested = new URL(String(fetchSpy.mock.calls[0][0]), 'http://localhost');
            expect(requested.searchParams.get('Name')).toBe('x');
            expect(requested.searchParams.has('TimelineBucket')).toBe(false);
            expect(requested.searchParams.has('TimelineBucketStart')).toBe(false);
            expect(requested.searchParams.has('TimelineBucketEnd')).toBe(false);
            expect(requested.searchParams.has('calendarDay')).toBe(false); // a day of the calendar view
            fetchSpy.mockRestore();
        });
    });
});
