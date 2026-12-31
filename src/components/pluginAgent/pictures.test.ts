// @vitest-environment happy-dom

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { shrinkPicture, tooLarge } from './pictures.js';

const MB = 1024 * 1024;

function file(size: number, type = 'image/jpeg', name = 'photo.jpg') {
    const made = new File(['x'], name, { type });
    Object.defineProperty(made, 'size', { value: size });
    return made;
}

describe('the size check', () => {
    const named = (...sizes: number[]) => sizes.map((size) => ({ field: 'f', file: file(size) }));

    it('adds the files up', () => {
        expect(tooLarge([])).toBe('');
        expect(tooLarge(named(12 * MB, 11 * MB))).toBe('');
        expect(tooLarge(named(12 * MB, 12 * MB))).toMatch(/together more than 24 MB/);
        expect(tooLarge(named(25 * MB))).toMatch(/^This file is too large/);
    });
});

describe('scaling', () => {
    // What this browser makes of the picture, and what it drew.
    let decoded: { width: number; height: number } | null;
    let drawn: any[];
    let encodedSize: number;
    let canvas: any;

    beforeEach(() => {
        drawn = [];
        encodedSize = 400 * 1024;
        vi.stubGlobal('Image', class {
            src = '';
            naturalWidth = 0;
            naturalHeight = 0;
            async decode() {
                if (!decoded) throw new DOMException('cannot decode', 'EncodingError');
                this.naturalWidth = decoded.width;
                this.naturalHeight = decoded.height;
            }
        });
        const create = document.createElement.bind(document);
        vi.spyOn(document, 'createElement').mockImplementation(((tag: string) => {
            if (tag !== 'canvas') return create(tag);
            canvas = {
                getContext: () => ({
                    fillRect: (...rect: number[]) => drawn.push(['fill', ...rect]),
                    drawImage: (_image: unknown, ...rect: number[]) => drawn.push(['draw', ...rect]),
                }),
                toBlob: (done: (blob: Blob) => void, type: string) => done(file(encodedSize, type) as Blob),
            };
            return canvas;
        }) as any);
    });

    afterEach(() => {
        vi.restoreAllMocks();
        vi.unstubAllGlobals();
    });

    it('makes a large picture at most 2048 on its longer side, on white, under its own name', async () => {
        // As the browser reports it: already turned the way its EXIF orientation says.
        decoded = { width: 6000, height: 8000 };
        const small = await shrinkPicture(file(9 * MB));
        expect([canvas.width, canvas.height]).toEqual([1536, 2048]);
        expect(drawn).toEqual([['fill', 0, 0, 1536, 2048], ['draw', 0, 0, 1536, 2048]]);
        expect(small.name).toBe('photo.jpg');
        expect(small.type).toBe('image/jpeg');
    });

    it('leaves alone what is small, no picture, not decodable here or would only grow', async () => {
        decoded = { width: 3000, height: 2000 };
        const unchanged = [file(2 * MB), file(9 * MB, 'application/pdf'), file(9 * MB, '')];
        for (const one of unchanged) expect(await shrinkPicture(one)).toBe(one);

        const heic = file(9 * MB, 'image/heic');
        decoded = null;
        expect(await shrinkPicture(heic)).toBe(heic);

        decoded = { width: 0, height: 0 };
        expect(await shrinkPicture(heic)).toBe(heic);

        decoded = { width: 1000, height: 1000 };
        encodedSize = 10 * MB;
        const dense = file(9 * MB);
        expect(await shrinkPicture(dense)).toBe(dense);
    });
});
