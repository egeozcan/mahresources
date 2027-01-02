// @vitest-environment happy-dom

import { describe, expect, it } from 'vitest';
import { assistantTable, compareCells, htmlDocument } from './parts.js';
import { accessWords, countWords, fileSize, linkedWords, pageOf } from './words.js';

describe('a page of HTML', () => {
    it('keeps its look and loses what runs, loads or leads away', () => {
        const page = htmlDocument(`<style>h1{color:teal}</style><h1 onclick="a()">Lasagne</h1><script>steal()</script>
            <a href="https://evil.example/">go</a><meta http-equiv="refresh" content="0;url=https://evil.example/"><form action="https://evil.example"><input></form>`);
        expect(page).toContain('h1{color:teal}');
        expect(page).toContain('>Lasagne</h1>');
        expect(page).toContain("default-src 'none'");
        expect(page).not.toMatch(/steal|onclick|evil\.example/);
    });
});

describe('a table', () => {
    it('sorts by a column, back and forth, and leaves its rows alone', () => {
        const rows = [['b', 10], ['a', 9], [null, 100]];
        const table = assistantTable({ rows });
        expect(table.sorted).toBe(rows);
        table.sort(1);
        expect(table.sorted.map((row: any) => row[1])).toEqual([9, 10, 100]);
        table.sort(1);
        expect(table.sorted.map((row: any) => row[1])).toEqual([100, 10, 9]);
        expect([table.order(1), table.order(0)]).toEqual(['descending', 'none']);
        table.sort(0);
        expect(table.sorted.map((row: any) => row[0])).toEqual([null, 'a', 'b']);
        expect(rows[0][0]).toBe('b');
    });

    it('takes numbers in text by their value', () => {
        expect(compareCells('Step 2', 'Step 10')).toBeLessThan(0);
    });
});

describe('words', () => {
    it('counts', () => {
        expect(countWords({ groups: 1, notes: 340, resources: 1204 })).toBe('1 group, 340 notes and 1,204 resources');
        expect(countWords({ groups: 0, notes: 1, resources: 0 })).toBe('1 note');
        expect(countWords({ groups: 0, notes: 0, resources: 0 })).toBe('nothing');
    });

    it('says what an item opens', () => {
        expect(accessWords({ kind: 'group', counts: { groups: 2, notes: 1, resources: 0 } })).toBe('The group and all that is in it: 2 groups and 1 note.');
        expect(accessWords({ kind: 'tag', counts: { groups: 1, notes: 0, resources: 0 } })).toContain('not what is in it');
        expect(accessWords({ kind: 'note', counts: {} })).toBe('This note alone.');
        expect(linkedWords({ linked: { notes: 2 } })).toContain('2 notes more');
        expect(linkedWords({ linkedTooMany: true })).toContain('more than a chat can take in');
    });

    it('sizes files and finds pages', () => {
        expect([fileSize(10), fileSize(12 * 1024), fileSize(3.25 * 1024 * 1024)]).toEqual(['1 KB', '12 KB', '3.3 MB']);
        expect(pageOf({ type: 'resource_category', id: 4 })).toBe('/resourceCategory?id=4');
    });
});
