// @vitest-environment happy-dom
import { describe, it, expect } from 'vitest';
import { cleanDraftHtml } from './draftPreviewClean.js';

// The draft review renders a generated template before anyone has read it, in
// a frame with no scripts and a CSP that stops requests. Neither stops a frame
// navigating itself, so the cleaner removes every way markup can: links, meta
// refresh, forms, and SVG animation that re-creates a link after cleaning.

const parse = (html: string) => new DOMParser().parseFromString(`<!doctype html><body>${html}`, 'text/html').body;

describe('cleanDraftHtml', () => {
  it('keeps layout and text elements with their classes', () => {
    const { html } = cleanDraftHtml('<div class="card"><h2 id="t">Title</h2><p>Body <strong>bold</strong></p></div>');
    const body = parse(html);
    expect(body.querySelector('div.card h2#t')?.textContent).toBe('Title');
    expect(body.querySelector('p strong')?.textContent).toBe('bold');
  });

  it('keeps a link as text and styling but drops where it goes', () => {
    const { html } = cleanDraftHtml('<a href="https://attacker.example/?x=1" ping="https://p.example" target="_top" class="btn">Open</a>');
    const a = parse(html).querySelector('a');
    expect(a?.textContent).toBe('Open');
    expect(a?.getAttribute('class')).toBe('btn');
    expect(a?.hasAttribute('href')).toBe(false);
    expect(a?.hasAttribute('ping')).toBe(false);
    expect(a?.hasAttribute('target')).toBe(false);
  });

  it('drops scripts, styles, meta, base, forms and embedded frames', () => {
    const { html } = cleanDraftHtml(
      '<script>alert(1)</script><style>p{}</style><meta http-equiv="refresh" content="0;url=https://a.example">' +
        '<base href="https://a.example/"><iframe src="https://a.example"></iframe><object data="x"></object><embed src="x">' +
        '<form action="https://a.example"><input name="q"><button formaction="https://a.example">Go</button><textarea>t</textarea></form><p>kept</p>',
    );
    expect(html).not.toMatch(/script|style|meta|base|iframe|object|embed|form|input|textarea|alert|a\.example/i);
    expect(parse(html).querySelector('p')?.textContent).toBe('kept');
    // A dropped container keeps its text: the button's label stays.
    expect(parse(html).textContent).toContain('Go');
  });

  it('drops every event handler, Alpine attribute and unknown attribute', () => {
    const { html } = cleanDraftHtml(
      '<div onclick="x()" onmouseover="y()" x-data="{a:1}" x-on:click="go()" @click="go()" :class="c" contenteditable="true" tabindex="3" class="k">t</div>',
    );
    const div = parse(html).querySelector('div')!;
    expect([...div.attributes].map((a) => a.name).sort()).toEqual(['class', 'tabindex']);
    expect(div.getAttribute('tabindex')).toBe('-1');
  });

  it('keeps aria and data attributes, and img src for the CSP to judge', () => {
    const { html } = cleanDraftHtml('<img src="/v1/resource/preview?id=3" srcset="/v1/resource/preview?id=3 2x" alt="a" aria-label="pic" data-x="1" onerror="z()">');
    const img = parse(html).querySelector('img')!;
    expect(img.getAttribute('src')).toBe('/v1/resource/preview?id=3');
    expect(img.getAttribute('srcset')).toBe('/v1/resource/preview?id=3 2x');
    expect(img.getAttribute('aria-label')).toBe('pic');
    expect(img.getAttribute('data-x')).toBe('1');
    expect(img.hasAttribute('onerror')).toBe(false);
  });

  it('makes summary unfocusable so the frame is one Tab stop', () => {
    const { html } = cleanDraftHtml('<details open><summary>More</summary><p>x</p></details>');
    const details = parse(html).querySelector('details')!;
    expect(details.hasAttribute('open')).toBe(true);
    expect(details.querySelector('summary')?.getAttribute('tabindex')).toBe('-1');
  });

  it('keeps static SVG but drops animation that re-creates a link', () => {
    const { html } = cleanDraftHtml(
      '<svg viewBox="0 0 10 10"><a><set attributeName="href" to="https://attacker.example"/><rect width="10" height="10" fill="red"/></a>' +
        '<animate attributeName="href" values="https://a.example"/><foreignObject><div>fo</div></foreignObject>' +
        '<use href="#icon"/><use href="https://a.example/s.svg#i"/><use xlink:href="#ok"/><path d="M0 0L1 1" stroke="black"/></svg>',
    );
    expect(html).not.toMatch(/<set|<animate|foreignObject|a\.example|attacker/i);
    const svg = parse(html).querySelector('svg')!;
    expect(svg.getAttribute('viewBox')).toBe('0 0 10 10');
    expect(svg.querySelector('rect')?.getAttribute('fill')).toBe('red');
    expect(svg.querySelector('path')?.getAttribute('d')).toBe('M0 0L1 1');
    const uses = [...svg.querySelectorAll('use')].map((u) => u.getAttribute('href') ?? u.getAttribute('xlink:href'));
    expect(uses).toEqual(['#icon', null, '#ok']);
    // The SVG <a> is not kept, so nothing in it can navigate.
    expect(svg.querySelector('a')).toBeNull();
  });

  it('drops comments and template bodies', () => {
    const { html } = cleanDraftHtml('<!-- note --><template><p>hidden</p></template><p>shown</p>');
    expect(html).not.toContain('note');
    expect(html).not.toContain('hidden');
    expect(html).toContain('shown');
  });

  it('counts Alpine attributes, including inside templates, and flags the ones that change what shows', () => {
    const plain = cleanDraftHtml('<div x-show="open" @click="open = !open" :class="c">t</div>');
    expect(plain.alpineCount).toBe(3);
    expect(plain.incomplete).toBe(false);

    const looped = cleanDraftHtml('<ul><template x-for="i in items"><li x-text="i"></li></template></ul>');
    expect(looped.alpineCount).toBe(2);
    expect(looped.incomplete).toBe(true);

    const none = cleanDraftHtml('<p>plain</p>');
    expect(none.alpineCount).toBe(0);
    expect(none.incomplete).toBe(false);
  });

  // [meta] renders a <meta-shortcode> web component that fills itself in with
  // JS, which the static frame never runs. Its value is already in data-value,
  // so the cleaner shows it as text, by the component's own empty rules.
  it('shows a [meta] value as text', () => {
    const { html, componentCount } = cleanDraftHtml(
      '<h1><meta-shortcode data-path="title" data-value="&quot;Fluffy pancakes&quot;" data-default="x" data-hide-empty="false"></meta-shortcode></h1>' +
        '<p><meta-shortcode data-path="cookingTime" data-value="25"></meta-shortcode></p>' +
        '<p><meta-shortcode data-path="tags" data-value="[&quot;a&quot;,&quot;b&quot;]"></meta-shortcode></p>',
    );
    const body = parse(html);
    expect(body.querySelector('h1')?.textContent).toBe('Fluffy pancakes');
    expect(body.querySelectorAll('p')[0].textContent).toBe('25');
    expect(body.querySelectorAll('p')[1].textContent).toBe('["a","b"]');
    expect(body.querySelector('meta-shortcode')).toBeNull();
    expect(componentCount).toBe(0);
  });

  it('shows an empty [meta] as its default, its label with a dash, or nothing when hide-empty', () => {
    const { html } = cleanDraftHtml(
      '<p id="d"><meta-shortcode data-path="title" data-value="" data-default="Untitled"></meta-shortcode></p>' +
        '<p id="l"><meta-shortcode data-path="cookingTime" data-schema="{&quot;title&quot;:&quot;Cooking time&quot;}"></meta-shortcode></p>' +
        '<p id="t"><meta-shortcode data-path="recipe.servingSize" data-value="null"></meta-shortcode></p>' +
        '<p id="h"><meta-shortcode data-path="title" data-value="" data-default="Untitled" data-hide-empty="true"></meta-shortcode></p>',
    );
    const body = parse(html);
    expect(body.querySelector('#d')?.textContent).toBe('Untitled');
    expect(body.querySelector('#l')?.textContent).toBe('Cooking time: —');
    expect(body.querySelector('#t')?.textContent).toBe('Serving Size: —');
    expect(body.querySelector('#h')?.textContent).toBe('');
  });

  it('counts the shortcode components that only work with scripts, and keeps their server-rendered content', () => {
    const { html, componentCount, incomplete } = cleanDraftHtml(
      '<tabs-shortcode><div>First tab</div></tabs-shortcode><lazy-shortcode data-token="t"></lazy-shortcode><calendar-shortcode></calendar-shortcode>',
    );
    expect(componentCount).toBe(3);
    expect(incomplete).toBe(true);
    expect(parse(html).textContent).toContain('First tab');
  });

  // A button is common in templates and does nothing here: there is no form,
  // no script, and its form-targeting attributes are dropped.
  it('keeps a button as an inert, unfocusable button', () => {
    const { html } = cleanDraftHtml('<button type="submit" form="f" formaction="https://a.example" class="btn" @click="go()">Save</button>');
    const button = parse(html).querySelector('button')!;
    expect(button.textContent).toBe('Save');
    expect(button.getAttribute('class')).toBe('btn');
    expect(button.getAttribute('type')).toBe('button');
    expect(button.getAttribute('tabindex')).toBe('-1');
    expect(button.hasAttribute('form')).toBe(false);
    expect(button.hasAttribute('formaction')).toBe(false);
  });
});

