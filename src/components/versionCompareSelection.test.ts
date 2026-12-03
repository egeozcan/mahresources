import { describe, expect, it } from 'vitest';
import { versionCompareSelection } from './versionCompareSelection.js';

// Versions 1-4 are images, 5 is a PDF
const panel = () => {
    const c: any = versionCompareSelection({ resourceId: 7, versionNumbers: [5, 4, 3, 2, 1], imageVersionNumbers: [4, 3, 2, 1] });
    c.open();
    return c;
};

describe('version panel: compare two of anything, or three to six images', () => {
    it('allows any two, then blocks the rest when one of them is not an image', () => {
        const c = panel();
        c.toggle(5);
        expect(c.canTick(1)).toBe(true);
        c.toggle(1);
        expect(c.valid()).toBe(true);
        expect([2, 3, 4].map((n) => c.canTick(n))).toEqual([false, false, false]);
        expect(c.reason()).toBe('Only images can be compared more than two at a time.');
    });

    it('blocks a non-image once two images are ticked', () => {
        const c = panel();
        c.toggle(1);
        expect(c.canTick(5)).toBe(true);
        c.toggle(2);
        expect(c.canTick(5)).toBe(false);
        expect(c.canTick(3)).toBe(true);
        expect(c.reason()).toBe('Only images can be compared more than two at a time.');
    });

    it('links in ascending version order, resource repeated per slot', () => {
        const c = panel();
        for (const n of [3, 1, 2]) c.toggle(n);
        expect(c.href()).toBe('/resource/compare?r1=7&r2=7&r3=7&v1=1&v2=2&v3=3');
    });

    it('keeps the two-version link as it was', () => {
        const c = panel();
        c.toggle(4);
        c.toggle(2);
        expect(c.href()).toBe('/resource/compare?r1=7&r2=7&v1=2&v2=4');
    });

    it('caps at six', () => {
        const c: any = versionCompareSelection({ resourceId: 7, versionNumbers: [1, 2, 3, 4, 5, 6, 7], imageVersionNumbers: [1, 2, 3, 4, 5, 6, 7] });
        c.open();
        for (const n of [1, 2, 3, 4, 5, 6]) c.toggle(n);
        expect(c.canTick(7)).toBe(false);
        expect(c.reason()).toBe('Up to 6 versions can be compared at once.');
        c.toggle(7);
        expect(c.selected).toHaveLength(6);
    });

    it('pre-ticks only a resource with exactly two versions', () => {
        const two: any = versionCompareSelection({ resourceId: 7, versionNumbers: [2, 1], imageVersionNumbers: [2, 1] });
        two.open();
        expect(two.selected).toEqual([2, 1]);
        const three: any = versionCompareSelection({ resourceId: 7, versionNumbers: [3, 2, 1], imageVersionNumbers: [3, 2, 1] });
        three.open();
        expect(three.selected).toEqual([]);
        three.close();
        expect(three.compareMode).toBe(false);
    });
});
