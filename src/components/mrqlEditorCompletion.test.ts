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

  it('has no result without suggestions', () => {
    expect(completionResult([], 0)).toBeNull();
    expect(completionResult(undefined, 0)).toBeNull();
  });
});
