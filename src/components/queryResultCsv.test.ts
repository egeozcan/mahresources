import { describe, it, expect } from 'vitest';
import { buildCsv, slugify } from './queryResultCsv.js';

describe('buildCsv', () => {
    it('writes a header and one line per row, CRLF-terminated', () => {
        expect(buildCsv(['a', 'b'], [[1, 'x'], [2, 'y']])).toBe('a,b\r\n1,x\r\n2,y\r\n');
    });
    it('quotes commas, quotes and line breaks, doubling quotes', () => {
        expect(buildCsv(['v'], [['a,b'], ['say "hi"'], ['two\nlines'], ['cr\r']])).toBe(
            'v\r\n"a,b"\r\n"say ""hi"""\r\n"two\nlines"\r\n"cr\r"\r\n',
        );
    });
    it('writes null and undefined as empty and objects as JSON', () => {
        expect(buildCsv(['n', 'u', 'o', 'arr'], [[null, undefined, { a: 1 }, [1, 'x']]])).toBe(
            'n,u,o,arr\r\n,,"{""a"":1}","[1,""x""]"\r\n',
        );
    });
    it('keeps a header-only file for zero rows', () => {
        expect(buildCsv(['id', 'name'], [])).toBe('id,name\r\n');
    });
    it('quotes a header that needs it and adds no BOM or formula escaping', () => {
        const csv = buildCsv(['a,b', '=x'], [['=SUM(1)', '+1']]);
        expect(csv).toBe('"a,b",=x\r\n=SUM(1),+1\r\n');
        expect(csv.charCodeAt(0)).not.toBe(0xfeff);
    });
    it('writes booleans and numbers as text', () => {
        expect(buildCsv(['b', 'n'], [[true, 1.5], [false, 0]])).toBe('b,n\r\ntrue,1.5\r\nfalse,0\r\n');
    });
});

describe('slugify', () => {
    it('lowercases and joins words with hyphens', () => {
        expect(slugify('Tags created since', 'query-1')).toBe('tags-created-since');
    });
    it('drops accents and symbols', () => {
        expect(slugify('Café: “owners” & files!', 'query-1')).toBe('cafe-owners-files');
    });
    it('falls back when nothing usable is left', () => {
        expect(slugify('★★★', 'query-7')).toBe('query-7');
        expect(slugify('', 'query-7')).toBe('query-7');
    });
    it('caps the length', () => {
        expect(slugify('a'.repeat(200), 'q').length).toBe(80);
    });
});
