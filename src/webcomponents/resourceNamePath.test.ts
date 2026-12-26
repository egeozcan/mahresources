// @vitest-environment happy-dom
import fs from 'node:fs';
import path from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  blankPathDisplayLabel,
  closeOpenResourceNamePathPopovers,
  expandPathSegments,
  formatLeafAriaLabel,
  formatOpenAriaLabel,
  formatSegmentAriaLabel,
  parseResourceNamePath,
  renderResourceNamePath,
} from './resourceNamePath.js';
import { navigationMethods, navigationState } from '../components/lightbox/navigation.js';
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
  document.body.style.cssText = '';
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

  it('preserves query params and strips .body suffix, page, and MaxResults when expanding active prefix bars', () => {
    document.body.innerHTML = `
      <span class="resource-name-path">
        <span class="resource-name-path-dirs">
          <span class="resource-name-path-sep">/</span><a href="/resources/details?Name=x&amp;NamePrefix=%2Fa%2F" class="resource-name-path-link">a</a><span class="resource-name-path-sep">/</span><a href="/resources/details?Name=x&amp;NamePrefix=%2Fa%2Fb%2F" class="resource-name-path-link">b</a><span class="resource-name-path-sep">/</span><button type="button" class="resource-name-path-expand" data-path-expand="/a/b/c/d/e/f/g/" data-path-base="/resources/details.body" data-path-query="Name=x&amp;OwnerId=7&amp;Tags=1&amp;pageSize=25&amp;page=2&amp;MaxResults=500&amp;maxresults=999" data-path-start="2" data-path-end="5" aria-expanded="false">Show 3 more</button><span class="resource-name-path-sep">/</span><a href="/resources/details?Name=x&amp;NamePrefix=%2Fa%2Fb%2Fc%2Fd%2Fe%2Ff%2F" class="resource-name-path-link">f</a>
        </span>
      </span>
    `;
    const btn = document.querySelector<HTMLButtonElement>('.resource-name-path-expand')!;
    expect(expandPathSegments(btn)).toBe(true);
    const dirs = document.querySelector('.resource-name-path-dirs')!;
    expect(dirs.getAttribute('data-path-expanded')).toBe('true');
    const cLink = [...document.querySelectorAll('a')].find(a => a.textContent === 'c')!;
    expect(cLink.getAttribute('href')).toBe('/resources/details?Name=x&NamePrefix=%2Fa%2Fb%2Fc%2F&OwnerId=7&Tags=1&pageSize=25');
  });

  it('advertises exact reveal count for moderate paths (10 directories -> Show 6 more)', () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    const ten = 'a/'.repeat(10) + 'file.jpg';
    renderResourceNamePath(host, ten);

    const btn = host.querySelector<HTMLButtonElement>('button.resource-name-path-expand')!;
    expect(btn).not.toBeNull();
    expect(btn.textContent).toBe('Show 6 more');
    expect(btn.getAttribute('aria-label')).toBe('Show 6 more hidden path segments');
    expect(btn.getAttribute('aria-label')!.startsWith(btn.textContent!)).toBe(true);
    btn.click();

    expect(host.querySelector('button.resource-name-path-expand')).toBeNull();
    expect(host.textContent).toBe(ten);
  });

  it('expands deep paths (104 directories) in bounded chunks and advertises per-click reveal count', () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    // 104 clickable segments: 2 head + 100 hidden + 2 tail.
    const huge = 'a/'.repeat(104) + 'file.jpg';
    renderResourceNamePath(host, huge);

    const firstBtn = host.querySelector<HTMLButtonElement>('button.resource-name-path-expand')!;
    expect(firstBtn.textContent).toBe('Show 64 more');
    expect(firstBtn.getAttribute('aria-label')).toBe('Show 64 more of 100 hidden path segments');
    expect(firstBtn.getAttribute('aria-label')!.startsWith(firstBtn.textContent!)).toBe(true);
    firstBtn.click();

    // First click reveals 64 segments, leaving 36 hidden.
    expect(host.querySelectorAll('a')).toHaveLength(2 + 64 + 2);
    const remainingBtn = host.querySelector<HTMLButtonElement>('button.resource-name-path-expand')!;
    expect(remainingBtn).not.toBeNull();
    expect(remainingBtn.textContent).toBe('Show 36 more');
    expect(remainingBtn.getAttribute('aria-label')).toBe('Show 36 more hidden path segments');
    expect(remainingBtn.getAttribute('aria-label')!.startsWith(remainingBtn.textContent!)).toBe(true);
    remainingBtn.click();

    expect(host.querySelector('button.resource-name-path-expand')).toBeNull();
    expect(host.querySelectorAll('a')).toHaveLength(104);
    expect(host.textContent).toBe(huge);
  });

  it('caps continuation buttons at MAX_EXPAND_CHUNK when >64 segments still remain', () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    // 138 clickable segments: 2 head + 134 hidden + 2 tail -> 64, then 64 of 70, then 6.
    const deep = 'a/'.repeat(138) + 'file.jpg';
    renderResourceNamePath(host, deep);

    const btn1 = host.querySelector<HTMLButtonElement>('button.resource-name-path-expand')!;
    expect(btn1.textContent).toBe('Show 64 more');
    expect(btn1.getAttribute('aria-label')).toBe('Show 64 more of 134 hidden path segments');
    btn1.click();

    const btn2 = host.querySelector<HTMLButtonElement>('button.resource-name-path-expand')!;
    expect(btn2.textContent).toBe('Show 64 more');
    expect(btn2.getAttribute('aria-label')).toBe('Show 64 more of 70 hidden path segments');
    expect(btn2.getAttribute('aria-label')!.startsWith(btn2.textContent!)).toBe(true);
    btn2.click();

    const btn3 = host.querySelector<HTMLButtonElement>('button.resource-name-path-expand')!;
    expect(btn3.textContent).toBe('Show 6 more');
    expect(btn3.getAttribute('aria-label')).toBe('Show 6 more hidden path segments');
    btn3.click();

    expect(host.querySelector('button.resource-name-path-expand')).toBeNull();
    expect(host.textContent).toBe(deep);
  });

  it('uses singular aria-label when chunked expansion leaves exactly 1 hidden segment', () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    // 69 clickable segments: 2 head + 65 hidden + 2 tail -> first click expands 64, leaving 1.
    const path69 = 'a/'.repeat(69) + 'file.jpg';
    renderResourceNamePath(host, path69);

    const firstBtn = host.querySelector<HTMLButtonElement>('button.resource-name-path-expand')!;
    expect(firstBtn.textContent).toBe('Show 64 more');
    expect(firstBtn.getAttribute('aria-label')).toBe('Show 64 more of 65 hidden path segments');
    expect(firstBtn.getAttribute('aria-label')!.startsWith(firstBtn.textContent!)).toBe(true);
    firstBtn.click();

    const lastBtn = host.querySelector<HTMLButtonElement>('button.resource-name-path-expand')!;
    expect(lastBtn).not.toBeNull();
    expect(lastBtn.textContent).toBe('Show 1 more');
    expect(lastBtn.getAttribute('aria-label')).toBe('Show 1 more hidden path segment');
    expect(lastBtn.getAttribute('aria-label')!.startsWith(lastBtn.textContent!)).toBe(true);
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
      ['\uFE0F', '(invisible)'],
      ['\u034F', '(invisible)'],
      ['\u2800', '(invisible)'],
      [' \uFEFF ', '(invisible)'],
      [' \uFE0F ', '(invisible)'],
      [' \u2800 ', '(invisible)'],
      ['\u200B\uFE0F', '(invisible)'],
      ['\x01', '(invisible)'],
      ['a\uFEFF', ''],
      ['a\uFE0F', ''],
      ['a\u2800', ''],
      ['\u2764\uFE0F', ''],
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

    // Variation Selector-16 directory segment renders visible (invisible) label.
    renderResourceNamePath(el, '/foo/\uFE0F/bar.jpg');
    const vsLinks = [...el.querySelectorAll('a')];
    expect(vsLinks.map(a => [a.textContent, a.className, a.getAttribute('href'), a.getAttribute('aria-label')])).toEqual([
      ['foo', 'resource-name-path-link', '/resources?NamePrefix=%2Ffoo%2F', 'foo — resources starting with /foo/'],
      ['(invisible)', 'resource-name-path-link resource-name-path-blank-seg', '/resources?NamePrefix=%2Ffoo%2F%EF%B8%8F%2F', '(invisible) — resources starting with /foo/\uFE0F/'],
    ]);
    expect(el.querySelector('.resource-name-path-leaf')!.textContent).toBe('bar.jpg');

    // Combining Grapheme Joiner directory & Variation Selector leaf both render (invisible).
    renderResourceNamePath(el, '/foo/\u034F/bar/\uFE0F');
    const cgjLink = el.querySelectorAll('a')[1]!;
    expect(cgjLink.textContent).toBe('(invisible)');
    expect(cgjLink.classList.contains('resource-name-path-blank-seg')).toBe(true);
    expect(cgjLink.getAttribute('href')).toBe('/resources?NamePrefix=%2Ffoo%2F%CD%8F%2F');
    const cgjLeaf = el.querySelector('.resource-name-path-leaf')!;
    expect(cgjLeaf.textContent).toBe('(invisible)');
    expect(cgjLeaf.classList.contains('resource-name-path-blank-seg')).toBe(true);

    // Braille Pattern Blank (U+2800) directory segment renders visible (invisible) label.
    renderResourceNamePath(el, '/foo/\u2800/file.jpg');
    const brailleLinks = [...el.querySelectorAll('a')];
    expect(brailleLinks.map(a => [a.textContent, a.className, a.getAttribute('href'), a.getAttribute('aria-label')])).toEqual([
      ['foo', 'resource-name-path-link', '/resources?NamePrefix=%2Ffoo%2F', 'foo — resources starting with /foo/'],
      ['(invisible)', 'resource-name-path-link resource-name-path-blank-seg', '/resources?NamePrefix=%2Ffoo%2F%E2%A0%80%2F', '(invisible) — resources starting with /foo/\u2800/'],
    ]);
    expect(el.querySelector('.resource-name-path-leaf')!.textContent).toBe('file.jpg');

    // Braille Pattern Blank directory & leaf both render (invisible).
    renderResourceNamePath(el, '/foo/\u2800/bar/\u2800');
    const brailleBothLinks = [...el.querySelectorAll('a')];
    expect(brailleBothLinks.map(a => [a.textContent, a.className, a.getAttribute('href'), a.getAttribute('aria-label')])).toEqual([
      ['foo', 'resource-name-path-link', '/resources?NamePrefix=%2Ffoo%2F', 'foo — resources starting with /foo/'],
      ['(invisible)', 'resource-name-path-link resource-name-path-blank-seg', '/resources?NamePrefix=%2Ffoo%2F%E2%A0%80%2F', '(invisible) — resources starting with /foo/\u2800/'],
      ['bar', 'resource-name-path-link', '/resources?NamePrefix=%2Ffoo%2F%E2%A0%80%2Fbar%2F', 'bar — resources starting with /foo/\u2800/bar/'],
    ]);
    const brailleLeaf = el.querySelector('.resource-name-path-leaf')!;
    expect(brailleLeaf.textContent).toBe('(invisible)');
    expect(brailleLeaf.classList.contains('resource-name-path-blank-seg')).toBe(true);

    // Legitimate emoji with Variation Selector stays visible and does not get blank-seg class.
    renderResourceNamePath(el, '/emoji/\u2764\uFE0F/pic.jpg');
    const emojiLink = el.querySelectorAll('a')[1]!;
    expect(emojiLink.textContent).toBe('\u2764\uFE0F');
    expect(emojiLink.className).toBe('resource-name-path-link');
    expect(emojiLink.getAttribute('href')).toBe('/resources?NamePrefix=%2Femoji%2F%E2%9D%A4%EF%B8%8F%2F');
    expect(el.querySelector('.resource-name-path-blank-seg')).toBeNull();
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

describe('contact-sheet path popover dismissal on focus leave and lightbox open', () => {
  function setupOpenPopoverFixture() {
    document.body.innerHTML = `
      <div class="card-1">
        <a id="thumb-1" href="/resource?id=1">Thumb 1</a>
        <button id="trigger-1" type="button" popovertarget="resource-path-popover-1" class="resource-name-path-simple-trigger"><span>Path</span></button>
        <div id="resource-path-popover-1" popover="auto" class="resource-name-path-popover">
          <button id="close-1" type="button" popovertarget="resource-path-popover-1" popovertargetaction="hide">Close</button>
          <a id="seg-1" href="/resources?NamePrefix=%2Ffoo%2F">foo</a>
        </div>
      </div>
      <div class="card-2">
        <a id="thumb-2" href="/resource?id=2">Thumb 2</a>
        <button id="trigger-2" type="button" popovertarget="resource-path-popover-2" class="resource-name-path-simple-trigger">Path</button>
      </div>
    `;
    const popover = document.getElementById('resource-path-popover-1') as HTMLElement & {
      hidePopover?: ReturnType<typeof vi.fn>;
    };
    let isOpen = true;
    const origMatches = popover.matches.bind(popover);
    popover.matches = (sel: string) => (sel === ':popover-open' ? isOpen : origMatches(sel));
    popover.hidePopover = vi.fn(() => {
      isOpen = false;
    });
    return {
      popover,
      isOpen: () => isOpen,
      trigger1: document.getElementById('trigger-1') as HTMLButtonElement,
      trigger1Span: document.querySelector('#trigger-1 span') as HTMLElement,
      close1: document.getElementById('close-1') as HTMLButtonElement,
      seg1: document.getElementById('seg-1') as HTMLAnchorElement,
      thumb2: document.getElementById('thumb-2') as HTMLAnchorElement,
      trigger2: document.getElementById('trigger-2') as HTMLButtonElement,
    };
  }

  it('keeps the popover open when focus moves inside it or onto its trigger, and closes it when focus leaves', () => {
    const { popover, isOpen, trigger1, trigger1Span, close1, seg1, thumb2 } = setupOpenPopoverFixture();

    // Focus inside the popover keeps it open.
    close1.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    seg1.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    expect(popover.hidePopover).not.toHaveBeenCalled();
    expect(isOpen()).toBe(true);

    // Focus on its own trigger (or a child of its trigger) keeps it open.
    trigger1.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    trigger1Span.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    expect(popover.hidePopover).not.toHaveBeenCalled();
    expect(isOpen()).toBe(true);

    // Tabbing past the popover onto the next card's thumbnail closes it.
    thumb2.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    expect(popover.hidePopover).toHaveBeenCalledTimes(1);
    expect(isOpen()).toBe(false);
  });

  it('closes the popover when focus moves to another card trigger', () => {
    const { popover, isOpen, trigger2 } = setupOpenPopoverFixture();

    trigger2.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    expect(popover.hidePopover).toHaveBeenCalledTimes(1);
    expect(isOpen()).toBe(false);
  });

  it('closes any open path popover when the lightbox opens', () => {
    const { popover, isOpen } = setupOpenPopoverFixture();

    const store: any = {
      ...navigationState,
      ...navigationMethods,
      items: [{ id: 2, name: '/foo/bar.jpg', viewUrl: '/v1/resource/view?id=2', contentType: 'image/jpeg', width: 10, height: 10 }],
      currentIndex: 0,
      loadedPages: new Set([1]),
      _preloadedUrls: new Set(),
      _preloadedImages: [],
      quickTagPanelOpen: false,
      announce: vi.fn(),
      scheduleMediaCheck: vi.fn(),
      _preloadUpcoming: vi.fn(),
      _armMediaLoad: vi.fn(),
      _moveLiveRegion: vi.fn(),
      _mediaTypeLabel: () => 'image',
      _unsupportedNote: () => '',
      getCurrentItem() {
        return this.items[this.currentIndex];
      },
      _pushHistoryEntry: vi.fn(),
    };

    store.open(0);
    expect(popover.hidePopover).toHaveBeenCalledTimes(1);
    expect(isOpen()).toBe(false);

    // Direct helper also closes open popovers unconditionally.
    closeOpenResourceNamePathPopovers();
    expect(popover.hidePopover).toHaveBeenCalledTimes(1);
  });
});

describe('contact-sheet hover overlay dismissal on Escape (WCAG 1.4.13)', () => {
  it('adds path-trigger-dismissed to a hovered .simple .card on Escape via real pointer/mouse events without scanning all cards (R10-12)', () => {
    document.body.innerHTML = `
      <div class="simple">
        <div id="card-1" class="card">
          <div class="card-image"><a href="/resource?id=1">Thumb 1</a></div>
          <button type="button" class="resource-name-path-simple-trigger">Path</button>
          <div class="card-header"><div class="card-title">Title 1</div></div>
        </div>
        <div id="card-2" class="card">
          <div class="card-image"><a href="/resource?id=2">Thumb 2</a></div>
          <button type="button" class="resource-name-path-simple-trigger">Path</button>
        </div>
      </div>
    `;

    const card1 = document.getElementById('card-1')!;
    const card2 = document.getElementById('card-2')!;
    const qsaSpy = vi.spyOn(document, 'querySelectorAll');

    try {
      // Hover card-1 via real pointerenter event.
      card1.dispatchEvent(new Event('pointerenter'));

      // Pressing Escape while pointer remains stationary over card-1 dismisses its hover overlay
      // without scanning every .simple .card on the page.
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
      expect(card1.classList.contains('path-trigger-dismissed')).toBe(true);
      expect(card2.classList.contains('path-trigger-dismissed')).toBe(false);
      expect(qsaSpy.mock.calls.map(([sel]) => sel)).not.toContain('.simple .card');

      // Moving the pointer out of card-1 clears the dismissed class so the next hover reveals it normally.
      card1.dispatchEvent(new Event('pointerleave'));
      expect(card1.classList.contains('path-trigger-dismissed')).toBe(false);

      // Verify mouseenter / mouseleave path as well.
      card2.dispatchEvent(new Event('mouseenter'));
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
      expect(card2.classList.contains('path-trigger-dismissed')).toBe(true);
      expect(card1.classList.contains('path-trigger-dismissed')).toBe(false);
      expect(qsaSpy.mock.calls.map(([sel]) => sel)).not.toContain('.simple .card');

      card2.dispatchEvent(new Event('mouseleave'));
      expect(card2.classList.contains('path-trigger-dismissed')).toBe(false);
    } finally {
      qsaSpy.mockRestore();
    }
  });

  it('does not dismiss hovered card when a path popover or visible dialog is open, but does when dialogs are hidden', () => {
    document.body.innerHTML = `
      <div class="simple">
        <div id="card-1" class="card">
          <button type="button" class="resource-name-path-simple-trigger">Path</button>
        </div>
      </div>
      <div id="path-popover" popover="auto" class="resource-name-path-popover"></div>
      <div id="modal" role="dialog" aria-modal="true" style="display: none;"></div>
    `;

    const card1 = document.getElementById('card-1')!;
    const popover = document.getElementById('path-popover')!;
    const modal = document.getElementById('modal') as HTMLElement;

    // Hover card-1 via real pointerover event.
    card1.dispatchEvent(new Event('pointerover', { bubbles: true }));

    const origPopoverMatches = popover.matches.bind(popover);
    let popoverOpen = true;
    popover.matches = (sel: string) => (sel === ':popover-open' ? popoverOpen : origPopoverMatches(sel));

    // Open path popover blocks card overlay dismissal.
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(card1.classList.contains('path-trigger-dismissed')).toBe(false);

    // Closed popover + visible dialog still blocks card overlay dismissal.
    popoverOpen = false;
    modal.style.display = 'flex';
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(card1.classList.contains('path-trigger-dismissed')).toBe(false);

    // Hidden dialog (e.g. closed Alpine x-show lightbox) allows Escape to dismiss the hover overlay.
    modal.style.display = 'none';
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(card1.classList.contains('path-trigger-dismissed')).toBe(true);

    card1.dispatchEvent(new Event('pointerleave'));
    expect(card1.classList.contains('path-trigger-dismissed')).toBe(false);
  });

  it('dismisses keyboard-triggered (:focus-within) card overlays on Escape via focus/focusin without scanning all cards and clears only on genuine focusout', () => {
    document.body.innerHTML = `
      <div class="simple">
        <div id="card-1" class="card">
          <div class="card-image"><a id="thumb-1" href="/resource?id=1" data-lightbox-item>Thumb 1</a></div>
          <button id="path-1" type="button" class="resource-name-path-simple-trigger">Path</button>
          <div class="card-header"><div class="card-title"><a id="title-1" href="/resource?id=1">Title 1</a></div></div>
        </div>
        <div id="card-2" class="card">
          <div class="card-image"><a id="thumb-2" href="/resource?id=2" data-lightbox-item>Thumb 2</a></div>
          <button id="path-2" type="button" class="resource-name-path-simple-trigger">Path</button>
        </div>
      </div>
    `;

    const card1 = document.getElementById('card-1')!;
    const card2 = document.getElementById('card-2')!;
    const thumb1 = document.getElementById('thumb-1') as HTMLAnchorElement;
    const path1 = document.getElementById('path-1') as HTMLButtonElement;
    const thumb2 = document.getElementById('thumb-2') as HTMLAnchorElement;
    const qsaSpy = vi.spyOn(document, 'querySelectorAll');

    try {
      // Focus thumbnail inside card-1 (no hover) and emit focusin.
      thumb1.focus();
      thumb1.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      expect(document.activeElement).toBe(thumb1);

      // Pressing Escape dismisses overlays on focused card-1 only, without scanning every .simple .card.
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
      expect(card1.classList.contains('path-trigger-dismissed')).toBe(true);
      expect(card2.classList.contains('path-trigger-dismissed')).toBe(false);
      expect(qsaSpy.mock.calls.map(([sel]) => sel)).not.toContain('.simple .card');

      // Moving focus to another control inside card-1 must NOT clear path-trigger-dismissed.
      thumb1.dispatchEvent(new FocusEvent('focusout', { bubbles: true, relatedTarget: path1 }));
      path1.focus();
      path1.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      expect(card1.classList.contains('path-trigger-dismissed')).toBe(true);

      // Genuine focusout leaving card-1 clears path-trigger-dismissed.
      path1.dispatchEvent(new FocusEvent('focusout', { bubbles: true, relatedTarget: thumb2 }));
      thumb2.focus();
      thumb2.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      expect(card1.classList.contains('path-trigger-dismissed')).toBe(false);
    } finally {
      qsaSpy.mockRestore();
    }
  });
});
