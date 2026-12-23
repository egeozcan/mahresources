// @vitest-environment happy-dom
import { describe, it, expect } from 'vitest';
import { frameDocument, staticFrameDocument } from './templatePreviewRender.js';

// The draft review's frame document: no script, a CSP as the first thing in
// its head, and the draft's CSS kept inside its <style>.

describe('staticFrameDocument', () => {
  const doc = staticFrameDocument('<p>hi</p>', 'p { color: red }', 'http://app.test');

  it('opens its head with the policy, before any stylesheet', () => {
    const head = doc.slice(doc.indexOf('<head>') + 6).trimStart();
    expect(head.startsWith('<meta http-equiv="Content-Security-Policy"')).toBe(true);
    expect(doc).toContain("default-src 'none'");
    expect(doc).toContain("style-src http://app.test/public/ 'unsafe-inline'");
    expect(doc).toContain('font-src http://app.test/public/;');
    expect(doc).toContain('img-src http://app.test/v1/resource/preview http://app.test/v1/resource/view data:');
    expect(doc).toContain("form-action 'none'");
    expect(doc).toContain("base-uri 'none'");
    expect(doc).toContain("frame-src 'none'");
  });

  it('carries no script and no Alpine scope', () => {
    expect(doc).not.toMatch(/<script/i);
    expect(doc).not.toContain('x-data');
    expect(doc).toContain('<p>hi</p>');
  });

  it('makes the body its one Tab stop, so Chrome does not pass over the frame', () => {
    const parsed = new DOMParser().parseFromString(doc, 'text/html');
    expect(parsed.body.getAttribute('tabindex')).toBe('0');
    expect(parsed.querySelectorAll('[tabindex]')).toHaveLength(1);
  });

  it('keeps a stylesheet that says </style inside its element', () => {
    const out = staticFrameDocument('', 'p{}</StYlE><img src=//attacker.example>', 'http://app.test');
    expect(out).not.toMatch(/<\/style><img/i);
    const parsed = new DOMParser().parseFromString(out, 'text/html');
    expect(parsed.querySelector('img')).toBeNull();
  });

  it('is what frameDocument returns when asked for a static frame', () => {
    expect(frameDocument('<p>x</p>', '', null, 'CustomHeader', { static: true, origin: 'http://app.test' }))
      .toBe(staticFrameDocument('<p>x</p>', '', 'http://app.test'));
    expect(frameDocument('<p>x</p>', '', null, 'CustomHeader')).toContain('<script');
  });

  it('wraps a picker result as the picker does, so its CSS selectors match', () => {
    expect(staticFrameDocument('<p>x</p>', '', 'http://app.test', 'CustomEntityPickerResult')).toContain('<div class="entity-picker-result">');
    expect(staticFrameDocument('<p>x</p>', '', 'http://app.test', 'CustomHeader')).not.toContain('entity-picker-result');
  });
});

