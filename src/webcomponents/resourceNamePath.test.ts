// @vitest-environment happy-dom
import fs from 'node:fs';
import path from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  blankPathDisplayLabel,
  expandPathSegments,
  formatLeafAriaLabel,
  formatOpenAriaLabel,
  formatSegmentAriaLabel,
  parseResourceNamePath,
  renderResourceNamePath,
} from './resourceNamePath.js';
import './inlineedit.js';

interface SharedFixture {
  positive: Array<{
    name: string;
    input: string;
    links: Array<{ text: string; prefix: string }>;
  }>;
  negative: string[];
}

const sharedFixture: SharedFixture = JSON.parse(
  fs.readFileSync(path.resolve(process.cwd(), 'testdata/resource_name_path_cases.json'), 'utf8'),
);

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.replaceChildren();
});

describe('parseResourceNamePath (shared Go/JS parity fixture)', () => {
  it('matches every positive fixture case losslessly', () => {
    expect(sharedFixture.positive.length).toBeGreaterThan(0);
    for (const tc of sharedFixture.positive) {
      const tokens = parseResourceNamePath(tc.input);
      expect(tokens, tc.name).not.toBeNull();
      expect(tokens!.map(t => t.text).join(''), tc.name).toBe(tc.input);
      expect(
        tokens!.filter(t => t.prefix).map(t => ({ text: t.text, prefix: t.prefix })),
        tc.name,
      ).toEqual(tc.links);
    }
  });

  it('rejects every negative fixture case including numeric dates/ratios', () => {
    expect(sharedFixture.negative.length).toBeGreaterThan(0);
    for (const input of sharedFixture.negative) {
      expect(parseResourceNamePath(input), JSON.stringify(input)).toBeNull();
    }
  });
});

describe('renderResourceNamePath, aria labels, and collapse expansion', () => {
  it('renders clickable links with destination aria-labels and plain text otherwise', () => {
    const el = document.createElement('span');
    renderResourceNamePath(el, '/foo/bar/1.jpg');
    const links = [...el.querySelectorAll('a')];
    expect(links.map(a => [a.textContent, a.getAttribute('href'), a.getAttribute('aria-label')])).toEqual([
      ['foo', '/resources?NamePrefix=%2Ffoo%2F', 'foo — resources starting with /foo/'],
      ['bar', '/resources?NamePrefix=%2Ffoo%2Fbar%2F', 'bar — resources starting with /foo/bar/'],
    ]);
    expect(el.textContent).toBe('/foo/bar/1.jpg');

    expect(formatSegmentAriaLabel('bar', '/foo/bar/')).toBe('bar — resources starting with /foo/bar/');
    expect(formatLeafAriaLabel('1.jpg', '/foo/bar/1.jpg')).toBe('1.jpg — /foo/bar/1.jpg');
    expect(formatOpenAriaLabel('/foo/bar/')).toBe('Open /foo/bar/');

    renderResourceNamePath(el, 'plain.jpg');
    expect(el.querySelectorAll('a')).toHaveLength(0);
    expect(el.textContent).toBe('plain.jpg');
  });

  it('collapses deep paths and expands hidden segments in place on click with focus management', () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    const deep = '/a/b/c/d/e/f/g/file.jpg';
    renderResourceNamePath(host, deep);

    const expandBtn = host.querySelector<HTMLButtonElement>('button.resource-name-path-expand')!;
    expect(expandBtn).not.toBeNull();
    expect(expandBtn.textContent).toBe('Show 3 more');
    expect(expandBtn.getAttribute('aria-label')).toBe('Show 3 more hidden path segments');
    expect(expandBtn.getAttribute('aria-label')!.startsWith(expandBtn.textContent!)).toBe(true);
    expect(expandBtn.getAttribute('aria-expanded')).toBe('false');
    expect([...host.querySelectorAll('a')].map(a => a.textContent)).toEqual(['a', 'b', 'f', 'g']);

    expandBtn.click();

    expect(host.querySelector('button.resource-name-path-expand')).toBeNull();
    const links = [...host.querySelectorAll('a')];
    expect(links.map(a => a.textContent)).toEqual(['a', 'b', 'c', 'd', 'e', 'f', 'g']);
    expect(host.textContent).toBe(deep);
    expect(document.activeElement).toBe(links[2]);
  });

  it('preserves query params and strips .body suffix when expanding active prefix bars', () => {
    document.body.innerHTML = `
      <span class="resource-name-path">
        <span class="resource-name-path-dirs">
          <span class="resource-name-path-sep">/</span><a href="/resources/details?Name=x&amp;NamePrefix=%2Fa%2F" class="resource-name-path-link">a</a><span class="resource-name-path-sep">/</span><a href="/resources/details?Name=x&amp;NamePrefix=%2Fa%2Fb%2F" class="resource-name-path-link">b</a><span class="resource-name-path-sep">/</span><button type="button" class="resource-name-path-expand" data-path-expand="/a/b/c/d/e/f/g/" data-path-base="/resources/details.body" data-path-query="Name=x&amp;OwnerId=7&amp;page=2" data-path-start="2" data-path-end="5" aria-expanded="false">Show 3 more</button><span class="resource-name-path-sep">/</span><a href="/resources/details?Name=x&amp;NamePrefix=%2Fa%2Fb%2Fc%2Fd%2Fe%2Ff%2F" class="resource-name-path-link">f</a>
        </span>
      </span>
    `;
    const btn = document.querySelector<HTMLButtonElement>('.resource-name-path-expand')!;
    expect(expandPathSegments(btn)).toBe(true);
    const dirs = document.querySelector('.resource-name-path-dirs')!;
    expect(dirs.getAttribute('data-path-expanded')).toBe('true');
    const cLink = [...document.querySelectorAll('a')].find(a => a.textContent === 'c')!;
    expect(cLink.getAttribute('href')).toBe('/resources/details?Name=x&NamePrefix=%2Fa%2Fb%2Fc%2F&OwnerId=7');
  });

  it('expands huge paths in bounded chunks without freezing', () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    const huge = 'a/'.repeat(100) + 'file.jpg';
    renderResourceNamePath(host, huge);

    const firstBtn = host.querySelector<HTMLButtonElement>('button.resource-name-path-expand')!;
    expect(firstBtn.textContent).toBe('Show 96 more');
    expect(firstBtn.getAttribute('aria-label')).toBe('Show 96 more hidden path segments');
    firstBtn.click();

    const remainingBtn = host.querySelector<HTMLButtonElement>('button.resource-name-path-expand')!;
    expect(remainingBtn).not.toBeNull();
    expect(remainingBtn.textContent).toBe('Show 32 more');
    expect(remainingBtn.getAttribute('aria-label')).toBe('Show 32 more hidden path segments');
    remainingBtn.click();

    expect(host.querySelector('button.resource-name-path-expand')).toBeNull();
    expect(host.textContent).toBe(huge);
  });

  it('uses singular aria-label when chunked expansion leaves exactly 1 hidden segment', () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    // 69 clickable segments: 2 head + 65 hidden + 2 tail -> first click expands 64, leaving 1.
    const path69 = 'a/'.repeat(69) + 'file.jpg';
    renderResourceNamePath(host, path69);

    const firstBtn = host.querySelector<HTMLButtonElement>('button.resource-name-path-expand')!;
    expect(firstBtn.textContent).toBe('Show 65 more');
    firstBtn.click();

    const lastBtn = host.querySelector<HTMLButtonElement>('button.resource-name-path-expand')!;
    expect(lastBtn).not.toBeNull();
    expect(lastBtn.textContent).toBe('Show 1 more');
    expect(lastBtn.getAttribute('aria-label')).toBe('Show 1 more hidden path segment');
    lastBtn.click();

    expect(host.querySelector('button.resource-name-path-expand')).toBeNull();
    expect(host.textContent).toBe(path69);
  });

  it('classifies blank and invisible Unicode segments identically to Go', () => {
    const cases: Array<[string, string]> = [
      ['', ''],
      [' ', '(space)'],
      ['   ', '(space)'],
      ['\u00A0', '(whitespace)'],
      ['\u2003', '(whitespace)'],
      ['\t', '(whitespace)'],
      ['\n', '(whitespace)'],
      ['\r', '(whitespace)'],
      ['\u0085', '(whitespace)'],
      [' \t ', '(whitespace)'],
      ['\uFEFF', '(invisible)'],
      ['\u200B', '(invisible)'],
      ['\u200C', '(invisible)'],
      ['\u200D', '(invisible)'],
      ['\u200E', '(invisible)'],
      ['\u200F', '(invisible)'],
      ['\u2060', '(invisible)'],
      ['\u00AD', '(invisible)'],
      [' \uFEFF ', '(invisible)'],
      ['\x01', '(invisible)'],
      ['a\uFEFF', ''],
      ['file.jpg', ''],
    ];
    for (const [input, want] of cases) {
      expect(blankPathDisplayLabel(input), JSON.stringify(input)).toBe(want);
    }

    const el = document.createElement('span');
    renderResourceNamePath(el, '/foo/\uFEFF/test/file');
    const bomLinks = [...el.querySelectorAll('a')];
    expect(bomLinks.map(a => [a.textContent, a.className, a.getAttribute('href'), a.getAttribute('aria-label')])).toEqual([
      ['foo', 'resource-name-path-link', '/resources?NamePrefix=%2Ffoo%2F', 'foo — resources starting with /foo/'],
      ['(invisible)', 'resource-name-path-link resource-name-path-blank-seg', '/resources?NamePrefix=%2Ffoo%2F%EF%BB%BF%2F', '(invisible) — resources starting with /foo/\uFEFF/'],
      ['test', 'resource-name-path-link', '/resources?NamePrefix=%2Ffoo%2F%EF%BB%BF%2Ftest%2F', 'test — resources starting with /foo/\uFEFF/test/'],
    ]);
    expect(el.querySelector('.resource-name-path-leaf')!.textContent).toBe('file');

    renderResourceNamePath(el, '/foo/\u200B/bar/\uFEFF');
    const zwLink = el.querySelectorAll('a')[1]!;
    expect(zwLink.textContent).toBe('(invisible)');
    expect(zwLink.classList.contains('resource-name-path-blank-seg')).toBe(true);
    expect(zwLink.getAttribute('href')).toBe('/resources?NamePrefix=%2Ffoo%2F%E2%80%8B%2F');
    expect(zwLink.getAttribute('aria-label')).toBe('(invisible) — resources starting with /foo/\u200B/');
    const zwLeaf = el.querySelector('.resource-name-path-leaf')!;
    expect(zwLeaf.textContent).toBe('(invisible)');
    expect(zwLeaf.classList.contains('resource-name-path-blank-seg')).toBe(true);
  });

  it('renders visible labels for whitespace-only segments and preserves URL queries/fragments in the leaf', () => {
    const el = document.createElement('span');
    renderResourceNamePath(el, '/foo/ /bar/ ');
    const links = [...el.querySelectorAll('a')];
    expect(links.map(a => [a.textContent, a.className, a.getAttribute('href'), a.getAttribute('aria-label')])).toEqual([
      ['foo', 'resource-name-path-link', '/resources?NamePrefix=%2Ffoo%2F', 'foo — resources starting with /foo/'],
      ['(space)', 'resource-name-path-link resource-name-path-blank-seg', '/resources?NamePrefix=%2Ffoo%2F%20%2F', '(space) — resources starting with /foo/ /'],
      ['bar', 'resource-name-path-link', '/resources?NamePrefix=%2Ffoo%2F%20%2Fbar%2F', 'bar — resources starting with /foo/ /bar/'],
    ]);
    const leaf = el.querySelector('.resource-name-path-leaf')!;
    expect(leaf.textContent).toBe('(space)');
    expect(leaf.classList.contains('resource-name-path-blank-seg')).toBe(true);

    // Unicode non-ASCII whitespace renders (whitespace).
    renderResourceNamePath(el, '/foo/\u00a0/bar/\u2003');
    const wsLink = el.querySelectorAll('a')[1]!;
    expect(wsLink.textContent).toBe('(whitespace)');
    expect(wsLink.classList.contains('resource-name-path-blank-seg')).toBe(true);
    expect(wsLink.getAttribute('aria-label')).toBe('(whitespace) — resources starting with /foo/\u00a0/');
    expect(el.querySelector('.resource-name-path-leaf')!.textContent).toBe('(whitespace)');

    // URL query string and fragment slashes stay inside the leaf token.
    renderResourceNamePath(el, 'https://example.org/a.jpg?next=/other/file');
    expect([...el.querySelectorAll('a')].map(a => [a.textContent, a.getAttribute('href')])).toEqual([
      ['example.org', '/resources?NamePrefix=https%3A%2F%2Fexample.org%2F'],
    ]);
    expect(el.querySelector('.resource-name-path-leaf')!.textContent).toBe('a.jpg?next=/other/file');

    renderResourceNamePath(el, 'https://example.org/dir/page#a/b');
    expect([...el.querySelectorAll('a')].map(a => [a.textContent, a.getAttribute('href')])).toEqual([
      ['example.org', '/resources?NamePrefix=https%3A%2F%2Fexample.org%2F'],
      ['dir', '/resources?NamePrefix=https%3A%2F%2Fexample.org%2Fdir%2F'],
    ]);
    expect(el.querySelector('.resource-name-path-leaf')!.textContent).toBe('page#a/b');
  });

  it('groups repeated separator runs into one bounded span while preserving exact prefixes', () => {
    const input = '/foo/' + '/'.repeat(100) + 'bar/x.jpg';
    const tokens = parseResourceNamePath(input);
    expect(tokens).not.toBeNull();
    expect(tokens!.map(t => t.text).join('')).toBe(input);

    const sepTokens = tokens!.filter(t => t.isSep);
    expect(sepTokens).toHaveLength(3);
    expect(sepTokens[1].text).toBe('/'.repeat(101));

    const wantBarPrefix = '/foo' + '/'.repeat(101) + 'bar/';
    const barTok = tokens!.find(t => t.text === 'bar');
    expect(barTok?.prefix).toBe(wantBarPrefix);

    const el = document.createElement('span');
    renderResourceNamePath(el, input);
    const seps = [...el.querySelectorAll('.resource-name-path-sep')];
    expect(seps).toHaveLength(3);
    expect(seps[1].classList.contains('resource-name-path-sep--run')).toBe(true);
    expect(seps[1].textContent).toBe('/'.repeat(101));
    expect(el.textContent).toBe(input);

    const barLink = [...el.querySelectorAll('a')].find(a => a.textContent === 'bar')!;
    expect(barLink.getAttribute('href')).toBe(`/resources?NamePrefix=${encodeURIComponent(wantBarPrefix)}`);

    // URL scheme separator must not be treated as a repeated separator run.
    renderResourceNamePath(el, 'https://example.com/foo/bar.jpg');
    expect(el.querySelector('.resource-name-path-sep--run')).toBeNull();
  });
});

describe('inline-edit:saved synchronization across metadata, copy raw name, and preview', () => {
  it('updates [data-entity-field="name"], data-raw-name, app preview metadata, and open-original label', () => {
    document.body.innerHTML = `
      <span data-entity-field="name" data-resource-path-links="true" data-raw-name="old.jpg">old.jpg</span>
      <a data-testid="resource-main-preview" data-resource-name="old.jpg">
        <img data-resource-preview-img alt="Preview of old.jpg" src="/preview" />
        <span class="sr-only" data-resource-preview-sr-label> Preview of old.jpg</span>
      </a>
      <a data-testid="resource-open-original" aria-label="Open original file for old.jpg">Open original</a>
    `;
    const meta = document.querySelector<HTMLElement>('[data-entity-field="name"]')!;
    const preview = document.querySelector<HTMLElement>('[data-testid="resource-main-preview"]')!;
    const img = preview.querySelector<HTMLImageElement>('[data-resource-preview-img]')!;
    const srOnly = preview.querySelector<HTMLElement>('[data-resource-preview-sr-label]')!;
    const openOriginal = document.querySelector<HTMLElement>('[data-testid="resource-open-original"]')!;

    document.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: { field: 'name', value: '/alpha/beta/pic.jpg' },
    }));
    const links = [...meta.querySelectorAll('a')];
    expect(links.map(a => a.getAttribute('href'))).toEqual([
      '/resources?NamePrefix=%2Falpha%2F',
      '/resources?NamePrefix=%2Falpha%2Fbeta%2F',
    ]);
    expect(meta.textContent).toBe('/alpha/beta/pic.jpg');
    expect(meta.dataset.rawName).toBe('/alpha/beta/pic.jpg');
    expect(meta.dataset.rawNameJson).toBe(JSON.stringify('/alpha/beta/pic.jpg'));
    expect(preview.dataset.resourceName).toBe('/alpha/beta/pic.jpg');
    expect(img.alt).toBe('Preview of /alpha/beta/pic.jpg');
    expect(srOnly.textContent).toBe(' Preview of /alpha/beta/pic.jpg');
    expect(openOriginal.getAttribute('aria-label')).toBe('Open original file for /alpha/beta/pic.jpg');

    document.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: { field: 'name', value: 'plain.jpg' },
    }));
    expect(meta.querySelectorAll('a')).toHaveLength(0);
    expect(meta.textContent).toBe('plain.jpg');
    expect(meta.dataset.rawName).toBe('plain.jpg');
    expect(meta.dataset.rawNameJson).toBe(JSON.stringify('plain.jpg'));
    expect(preview.dataset.resourceName).toBe('plain.jpg');
    expect(img.alt).toBe('Preview of plain.jpg');
    expect(srOnly.textContent).toBe(' Preview of plain.jpg');
    expect(openOriginal.getAttribute('aria-label')).toBe('Open original file for plain.jpg');
  });

  it('does not overwrite author-supplied CustomDetailPreview img alt or .sr-only text on rename', () => {
    document.body.innerHTML = `
      <a data-testid="resource-main-preview" data-resource-name="old.jpg">
        <figure>
          <img alt="Author diagram of turbine" src="/custom.png" />
          <span class="sr-only">Custom author screen-reader note</span>
        </figure>
        <span class="sr-only" data-resource-preview-sr-label> Preview of old.jpg</span>
      </a>
    `;
    const preview = document.querySelector<HTMLElement>('[data-testid="resource-main-preview"]')!;
    const authorImg = preview.querySelector<HTMLImageElement>('figure img')!;
    const authorSr = preview.querySelector<HTMLElement>('figure .sr-only')!;
    const appSr = preview.querySelector<HTMLElement>('[data-resource-preview-sr-label]')!;

    document.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: { field: 'name', value: '/renamed/turbine.png' },
    }));

    expect(preview.dataset.resourceName).toBe('/renamed/turbine.png');
    expect(authorImg.alt).toBe('Author diagram of turbine');
    expect(authorSr.textContent).toBe('Custom author screen-reader note');
    expect(appSr.textContent).toBe(' Preview of /renamed/turbine.png');
  });
});
