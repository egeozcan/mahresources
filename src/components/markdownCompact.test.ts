// The compact markdown editor's pieces (docs/plans/2026-12-17-note-editing-ux.md,
// section 1, "Text"): the spacing a source line gets from its neighbours, the lines
// a change touches, and the block keys' conditions.
import { describe, it, expect, vi } from 'vitest';
import { spacingDecorations, affectedLines, lineKind, DEFAULT_METRICS } from './markdownCompact.js';
import { markdownEditor } from './markdownEditor.js';

function docOf(text: string) {
  const rows = text.split('\n');
  const starts: number[] = [];
  let at = 0;
  for (const row of rows) {
    starts.push(at);
    at += row.length + 1;
  }
  return {
    lines: rows.length,
    line: (n: number) => ({ text: rows[n - 1], from: starts[n - 1] }),
  };
}

const M = DEFAULT_METRICS;
const byLine = (text: string) => {
  const doc = docOf(text);
  const out: Record<number, any> = {};
  for (const [from, spec] of spacingDecorations(doc, 1, doc.lines, M) as any[]) {
    for (let n = 1; n <= doc.lines; n++) if (doc.line(n).from === from) out[n] = spec;
  }
  return out;
};

describe('lineKind', () => {
  it('tells headings, list items, continuations and paragraphs apart', () => {
    expect(lineKind('', 'p')).toBe('blank');
    expect(lineKind('## Title', 'blank')).toBe('h2');
    expect(lineKind('- item', 'blank')).toBe('li');
    expect(lineKind('1. item', 'blank')).toBe('li');
    expect(lineKind('  more of it', 'li')).toBe('lc');
    expect(lineKind('  indented', 'p')).toBe('p');
    expect(lineKind('####### seven', 'blank')).toBe('p');
  });
});

describe('spacingDecorations', () => {
  it('gives a blank line the collapsed margin of its neighbours, and later blank lines none', () => {
    const lines = byLine('First\n\nSecond\n\n\nThird');
    expect(lines[2].style).toContain('height:20px');
    expect(lines[4].style).toContain('height:20px');
    expect(lines[5].style).toContain('height:0');
  });

  it('pads a list item that follows another, not the first item', () => {
    const lines = byLine('Intro\n\n- a\n- b\n- c');
    // The first item takes its gap from the blank line before it, not from padding.
    expect(lines[3].style).toBeUndefined();
    expect(lines[4].style).toContain('padding-top:8px');
    expect(lines[5].style).toContain('padding-top:8px');
  });

  it('copies a heading level onto its line, and takes its margin from the blank lines around it', () => {
    const lines = byLine('Text\n\n## Title\n\nBody');
    expect(lines[2].style).toContain('height:48px');
    expect(lines[3].class).toContain('cm-md-h2');
    expect(lines[3].style).toContain('font-size:24px');
    expect(lines[4].style).toContain('height:24px');
  });

  it('pads text that sits straight under other text with the margin the rendering has there', () => {
    const lines = byLine('A paragraph\n## Heading\nAnd a paragraph');
    expect(lines[2].style).toContain('padding-top:48px');
    expect(lines[3].style).toContain('padding-top:24px');
    // A paragraph line under paragraph text is the same paragraph.
    expect(byLine('one\ntwo')[2]).toBeUndefined();
  });

  it('a trailing blank line keeps the previous margin so the caret stays visible', () => {
    const lines = byLine('Text\n');
    expect(lines[2].style).toContain('height:20px');
  });
});

describe('affectedLines', () => {
  it('covers the touched lines, the blank run around them and one neighbour each side', () => {
    const doc = docOf('a\n\n\nb\nc\n\nd');
    expect(affectedLines(doc, 4, 4)).toEqual([1, 5]);
    expect(affectedLines(doc, 7, 7)).toEqual([5, 7]);
  });
});

describe('the compact block keys', () => {
  const keys = (hooks: any = {}) => {
    const component: any = markdownEditor({ compact: true, ...hooks });
    return Object.fromEntries(component._blockKeys((state: any) => state.completion ?? null).map((k: any) => [k.key, k.run]));
  };
  const view = (over: any = {}) => ({
    state: { selection: { main: { empty: true, head: 3 } }, completion: null, ...over.state },
    moveVertically: () => ({ head: 3 }),
    coordsAtPos: () => ({ top: 0 }),
    ...over,
  });

  it('Escape goes to the block only with an empty selection and no completion', () => {
    const onEscape = vi.fn(() => true);
    const run = keys({ onEscape }).Escape;
    expect(run(view({ state: { selection: { main: { empty: false, head: 3 } } } }))).toBe(false);
    expect(run(view({ state: { selection: { main: { empty: true, head: 3 } }, completion: 'active' } }))).toBe(false);
    expect(onEscape).not.toHaveBeenCalled();
    expect(run(view())).toBe(true);
    expect(onEscape).toHaveBeenCalledTimes(1);
  });

  it('the arrows cross a block edge only when the caret cannot move to another line', () => {
    const onCrossEdge = vi.fn(() => true);
    const { ArrowDown } = keys({ onCrossEdge });
    // moveVertically returns the same position: no line to move to.
    expect(ArrowDown(view())).toBe(true);
    expect(onCrossEdge).toHaveBeenCalledWith(expect.anything(), 'down');
    // It moved to a line with another top: the editor handles the key.
    onCrossEdge.mockClear();
    const moved = view({ moveVertically: () => ({ head: 20 }), coordsAtPos: (pos: number) => ({ top: pos > 5 ? 28 : 0 }) });
    expect(ArrowDown(moved)).toBe(false);
    // It slid along the same visual line (the last line): cross.
    const slid = view({ moveVertically: () => ({ head: 20 }), coordsAtPos: () => ({ top: 0 }) });
    expect(ArrowDown(slid)).toBe(true);
    // A selection or an open completion is the editor's.
    expect(ArrowDown(view({ state: { selection: { main: { empty: false, head: 3 } } } }))).toBe(false);
    expect(ArrowDown(view({ state: { selection: { main: { empty: true, head: 3 } }, completion: 'active' } }))).toBe(false);
    expect(onCrossEdge).toHaveBeenCalledTimes(1);
  });

  it('Alt+Arrow moves the block', () => {
    const onMoveBlock = vi.fn(() => true);
    const k = keys({ onMoveBlock });
    expect(k['Alt-ArrowUp'](view())).toBe(true);
    expect(onMoveBlock).toHaveBeenCalledWith(expect.anything(), 'up');
  });
});
