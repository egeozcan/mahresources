import { describe, expect, it } from 'vitest';
import { diffLines, foldUnchanged } from './lineDiff.js';

const kinds = (ops: { type: string }[]) => ops.map((o) => o.type[0]).join('');

describe('diffLines', () => {
  it('marks identical text as all unchanged', () => {
    expect(kinds(diffLines('a\nb\nc', 'a\nb\nc'))).toBe('sss');
  });

  it('reports an added, a removed and a changed line', () => {
    const ops = diffLines('a\nb\nc', 'a\nB\nc\nd');
    expect(ops.map((o: any) => o.type + ':' + o.text)).toEqual(['same:a', 'del:b', 'add:B', 'same:c', 'add:d']);
  });

  it('numbers lines on each side', () => {
    const ops = diffLines('a\nb', 'a\nx\nb');
    expect(ops.find((o: any) => o.type === 'add')).toMatchObject({ text: 'x', newLine: 2 });
    expect(ops.find((o: any) => o.text === 'b')).toMatchObject({ oldLine: 2, newLine: 3 });
  });

  it('treats an empty side as all added or all removed', () => {
    expect(kinds(diffLines('', 'a\nb'))).toBe('aa');
    expect(kinds(diffLines('a\nb', ''))).toBe('dd');
    expect(diffLines('', '')).toEqual([]);
  });

  it('handles CRLF like LF', () => {
    expect(kinds(diffLines('a\r\nb', 'a\nb'))).toBe('ss');
  });

  it('falls back to a full replacement for a huge middle instead of hanging', () => {
    const a = Array.from({ length: 3000 }, (_, i) => 'a' + i).join('\n');
    const b = Array.from({ length: 3000 }, (_, i) => 'b' + i).join('\n');
    const ops = diffLines(a, b);
    expect(ops.filter((o: any) => o.type === 'del')).toHaveLength(3000);
    expect(ops.filter((o: any) => o.type === 'add')).toHaveLength(3000);
  });
});

describe('foldUnchanged', () => {
  it('keeps context around a change and folds the long runs between', () => {
    const lines = Array.from({ length: 30 }, (_, i) => 'l' + i);
    const changed = lines.slice();
    changed[15] = 'changed';
    const folded = foldUnchanged(diffLines(lines.join('\n'), changed.join('\n')), 2);
    expect(folded.some((o: any) => o.type === 'fold')).toBe(true);
    const fold = folded.find((o: any) => o.type === 'fold') as any;
    expect(fold.count).toBeGreaterThan(5);
    expect(folded.filter((o: any) => o.type === 'del' || o.type === 'add')).toHaveLength(2);
  });

  it('does not fold a run that is not longer than the context it would hide', () => {
    const folded = foldUnchanged(diffLines('a\nb\nc\nd', 'a\nb\nX\nd'), 3);
    expect(folded.some((o: any) => o.type === 'fold')).toBe(false);
  });
});
