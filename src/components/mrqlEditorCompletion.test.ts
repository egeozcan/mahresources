import { describe, expect, it } from 'vitest';
import { completionResult } from './mrqlEditor.js';

describe('mrqlEditor completion result', () => {
  it('uses the range of real names and leaves their order and matching alone', () => {
    expect(completionResult([
      { value: '"Acme"', type: 'value', label: 'in Clients', from: 8, to: 13 },
      { value: '"Big Acme"', type: 'value', from: 8, to: 13 },
    ], 11)).toEqual({
      from: 8,
      to: 13,
      filter: false,
      options: [
        { label: '"Acme"', apply: '"Acme"', detail: 'in Clients', type: 'text' },
        { label: '"Big Acme"', apply: '"Big Acme"', detail: undefined, type: 'text' },
      ],
    });
  });

  it('accepts a range at the start of the query', () => {
    expect(completionResult([{ value: 'meta.status', type: 'field', from: 0, to: 5 }], 0))
      .toMatchObject({ from: 0, to: 5, filter: false });
  });

  it('lets CodeMirror match the static suggestions against the word', () => {
    const result = completionResult([{ value: 'tags', type: 'field', label: 'x' }], 4)!;
    expect(result.from).toBe(4);
    expect(result).not.toHaveProperty('to');
    expect(result).not.toHaveProperty('filter');
  });

  it('keeps the order of the server where CodeMirror would sort by label', () => {
    const options = completionResult([
      { value: '-7d', type: 'value' }, { value: '-30d', type: 'value' }, { value: '-1y', type: 'value' },
    ], 10)!.options as { boost: number }[];
    expect(options[0].boost).toBeGreaterThan(options[1].boost);
    expect(options[1].boost).toBeGreaterThan(options[2].boost);
  });

  it('separates a keyword from a finished condition and marks it as optional', () => {
    const query = 'tags = "a"';
    const and = { value: 'AND', type: 'keyword' };
    expect(completionResult([and], 10, query)!.options[0]).toMatchObject({ apply: ' AND', optional: true });
    expect(completionResult([and], 11, `${query} `)!.options[0]).toMatchObject({ apply: 'AND', optional: true });
    // A typed letter asks for the keyword.
    expect(completionResult([and], 11, `${query} A`)!.options[0]).not.toHaveProperty('optional');
    expect(completionResult([{ value: 'tags', type: 'field' }], 0, '')!.options[0]).not.toHaveProperty('optional');
  });

  it('marks a list as optional once the text is one of its options', () => {
    const optional = (before: string, from: number, ...suggestions: object[]) =>
      Boolean((completionResult(suggestions as never, from, before)!.options[0] as { optional?: boolean }).optional);
    const field = (value: string) => ({ value, type: 'field' });
    expect(optional('ORDER BY name', 9, field('name'))).toBe(true);
    expect(optional('ORDER BY nam', 9, field('name'))).toBe(false);
    expect(optional('x GROUP BY created.month', 11, { ...field('created.month'), from: 11, to: 24 })).toBe(true);
    // The cursor stands before the closing quote: accepting still moves it.
    expect(optional('tags = "vacation', 8, { value: '"vacation"', type: 'value', from: 7, to: 17 })).toBe(false);
  });

  it('has no result without suggestions', () => {
    expect(completionResult([], 0)).toBeNull();
    expect(completionResult(undefined, 0)).toBeNull();
  });
});
