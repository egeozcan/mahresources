// @vitest-environment happy-dom
import { describe, it, expect, beforeEach, vi } from 'vitest';
import timeline from './timeline.js';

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
        window.history.replaceState(null, '', '/resources/timeline');
        component = timeline({
            apiUrl: mockApiUrl,
            entityType: mockEntityType,
            defaultView: mockDefaultView
        });
        // Mock $el
        component.$el = { clientWidth: 1200 };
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
});
