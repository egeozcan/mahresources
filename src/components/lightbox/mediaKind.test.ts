import { describe, expect, it } from 'vitest';

import { displayedUrl, isViewerType, mediaKind } from './mediaKind.js';

describe('mediaKind', () => {
  it.each([
    ['image/png', 'image'],
    ['image/jpeg', 'image'],
    ['image/tiff', 'image'],
    ['image/gif', 'image'],
    ['image/svg+xml', 'svg'],
    ['video/mp4', 'video'],
    ['video/x-matroska', 'video'],
    ['audio/mpeg', 'audio'],
    ['audio/ogg', 'audio'],
    ['application/ogg', 'audio'],
    ['application/pdf', 'unsupported'],
    ['text/plain', 'unsupported'],
  ])('%s is %s', (contentType, kind) => {
    expect(mediaKind({ contentType })).toBe(kind);
  });

  it('is null without a content type or item', () => {
    expect(mediaKind({ contentType: '' })).toBeNull();
    expect(mediaKind({})).toBeNull();
    expect(mediaKind(null)).toBeNull();
    expect(mediaKind(undefined)).toBeNull();
  });
});

describe('isViewerType', () => {
  it('accepts exactly the types the viewer opens', () => {
    for (const ct of ['image/png', 'image/svg+xml', 'image/tiff', 'video/mp4', 'audio/mpeg', 'audio/ogg', 'application/ogg']) expect(isViewerType(ct)).toBe(true);
    for (const ct of ['application/pdf', 'text/plain', '', null, undefined]) expect(isViewerType(ct as any)).toBe(false);
  });

});

describe('displayedUrl', () => {
  it('is the item view URL', () => {
    expect(displayedUrl({ viewUrl: '/v1/resource/view?id=1&v=a' })).toBe('/v1/resource/view?id=1&v=a');
  });
  it('is empty without an item or URL', () => {
    expect(displayedUrl(undefined)).toBe('');
    expect(displayedUrl({})).toBe('');
  });
});
