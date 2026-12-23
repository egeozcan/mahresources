import { describe, expect, it } from 'vitest';
import { closedLiteral, stillTyping } from './mrqlSuggestions.js';

describe('stillTyping', () => {
    it.each([
        ['tags = "vac', '"vacation"', true],
        ['tags = "a \\"vac', '"vacation"', true],
        ['tags = "vac"', '"vacation"', false],
        ['ORDER BY nam', 'name', true],
        ['ORDER BY NAM', 'name', true],
        ['ORDER BY name', 'name', false],
        ['width > 5', 'width', false],
        ['ORDER BY name ', 'name', false],
    ])('%s towards %s: %s', (before, label, want) => {
        expect(stillTyping(before, label)).toBe(want);
    });
});

describe('closedLiteral', () => {
    it.each([['"a"', true], ['"a', false], ['"', false], ['""', true], ['"a\\"', false], ['"a\\\\"', true], ['a', false]])('%s: %s', (text, want) => {
        expect(closedLiteral(text)).toBe(want);
    });
});
