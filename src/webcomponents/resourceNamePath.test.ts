// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { parseResourceNamePath, renderResourceNamePath } from './resourceNamePath.js';
import './inlineedit.js';

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.replaceChildren();
});

describe('parseResourceNamePath', () => {
  it('parses Unix, Windows, UNC, relative, and URL paths losslessly', () => {
    const cases: Array<[string, Array<[string, string]>]> = [
      ['/foo/bar/fizz/buzz/1.jpg', [
        ['foo', '/foo/'],
        ['bar', '/foo/bar/'],
        ['fizz', '/foo/bar/fizz/'],
        ['buzz', '/foo/bar/fizz/buzz/'],
      ]],
      ['photos/1.jpg', [['photos', 'photos/']]],
      ['C:\\Users\\alice\\1.jpg', [
        ['C:', 'C:\\'],
        ['Users', 'C:\\Users\\'],
        ['alice', 'C:\\Users\\alice\\'],
      ]],
      ['\\\\server\\share\\1.jpg', [
        ['server', '\\\\server\\'],
        ['share', '\\\\server\\share\\'],
      ]],
      ['https://example.com/a/b.png', [
        ['example.com', 'https://example.com/'],
        ['a', 'https://example.com/a/'],
      ]],
    ];

    for (const [input, expectedLinks] of cases) {
      const tokens = parseResourceNamePath(input);
      expect(tokens, input).not.toBeNull();
      expect(tokens!.map(t => t.text).join('')).toBe(input);
      expect(tokens!.filter(t => t.prefix).map(t => [t.text, t.prefix])).toEqual(expectedLinks);
    }
  });

  it('ignores non-path strings and prose with slashes', () => {
    for (const s of ['', 'plain.jpg', '/1.jpg', 'Before / After', 'yes/no', 'AC/DC', '10/10', '1/2.5', 'https://example.com']) {
      expect(parseResourceNamePath(s), s).toBeNull();
    }
  });
});

describe('renderResourceNamePath and inline-edit sync', () => {
  it('renders clickable links for path names and plain text otherwise', () => {
    const el = document.createElement('span');
    renderResourceNamePath(el, '/foo/bar/1.jpg');
    const links = [...el.querySelectorAll('a')];
    expect(links.map(a => [a.textContent, a.getAttribute('href')])).toEqual([
      ['foo', '/resources?NamePrefix=%2Ffoo%2F'],
      ['bar', '/resources?NamePrefix=%2Ffoo%2Fbar%2F'],
    ]);
    expect(el.textContent).toBe('/foo/bar/1.jpg');

    renderResourceNamePath(el, 'plain.jpg');
    expect(el.querySelectorAll('a')).toHaveLength(0);
    expect(el.textContent).toBe('plain.jpg');
  });

  it('updates [data-entity-field="name"][data-resource-path-links] on inline-edit:saved', () => {
    document.body.innerHTML = '<span data-entity-field="name" data-resource-path-links="true">old.jpg</span>';
    const meta = document.querySelector('[data-entity-field="name"]')!;

    document.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: { field: 'name', value: '/alpha/beta/pic.jpg' },
    }));
    const links = [...meta.querySelectorAll('a')];
    expect(links.map(a => a.getAttribute('href'))).toEqual([
      '/resources?NamePrefix=%2Falpha%2F',
      '/resources?NamePrefix=%2Falpha%2Fbeta%2F',
    ]);
    expect(meta.textContent).toBe('/alpha/beta/pic.jpg');

    document.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: { field: 'name', value: 'plain.jpg' },
    }));
    expect(meta.querySelectorAll('a')).toHaveLength(0);
    expect(meta.textContent).toBe('plain.jpg');
  });
});
