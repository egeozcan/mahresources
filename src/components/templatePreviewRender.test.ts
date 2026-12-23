import { describe, expect, it } from 'vitest';
import { cssCascade, frameDocument, isCarrierSlot, isShareSlot } from './templatePreviewRender.js';

const read = (values: Record<string, string>) => (name: string) => values[name] ?? '';

const css = {
  CustomCSS: '.shared{}',
  CustomHeaderCSS: '.header{}',
  CustomSidebarCSS: '.sidebar{}',
  CustomShareHeaderCSS: '.share-header{}',
  CustomShareFooterCSS: '.share-footer{}',
};

// The share page loads the shared styles, the companion of the header it shows
// and the footer's. Anything else in the preview would promise a look the page
// does not have.
describe('cssCascade of a share slot', () => {
  it('uses the share companions when both share slots are set', () => {
    const text = cssCascade('note', 'CustomShareHeader', read({ ...css, CustomShareHeader: '<p>h</p>', CustomShareFooter: '<p>f</p>' }));
    expect(text).toBe('.shared{}\n.share-header{}\n.share-footer{}');
  });

  it('falls back to the header companion, and drops the footer companion, when they are empty', () => {
    expect(cssCascade('note', 'CustomShareFooter', read({ ...css, CustomShareHeader: '  ' }))).toBe('.shared{}\n.header{}');
  });

  it('keeps share companions out of every other preview', () => {
    const text = cssCascade('note', 'CustomHeader', read({ ...css, CustomShareHeader: '<p>h</p>' }));
    expect(text).toBe('.shared{}\n.header{}\n.sidebar{}');
  });
});

describe('frameDocument', () => {
  it('makes the body of a live preview a Tab stop, so Chrome does not pass over the frame', () => {
    const doc = frameDocument('<b>x</b>', '', null, 'CustomHeader');
    expect(doc).toContain('<body tabindex="0">');
    expect(doc).toContain('body:focus-visible::after');
  });

  it('gives a carrier slot no entity scope, since its page has none', () => {
    for (const slot of ['CustomListHeader', 'CustomFormGuide', 'CustomCellHeader']) {
      expect(frameDocument('<b>x</b>', '', { Name: 'n' }, slot)).not.toContain('x-data="{ entity');
    }
    expect(frameDocument('<b>x</b>', '', { Name: 'n' }, 'CustomFormGuide')).toContain('<div x-data>');
  });

  it('gives a share slot no entity scope, since the share page has none', () => {
    expect(frameDocument('<b>x</b>', '', { Name: 'n' }, 'CustomShareHeader')).not.toContain('x-data="{ entity');
    expect(frameDocument('<b>x</b>', '', { Name: 'n' }, 'CustomHeader')).toContain('x-data="{ entity');
  });
});

describe('slot kinds', () => {
  it('covers a slot and its CSS companion', () => {
    for (const slot of ['CustomListHeader', 'CustomListFooter', 'CustomListEmpty', 'CustomFormGuide', 'CustomCellHeader']) {
      expect(isCarrierSlot(slot)).toBe(true);
      expect(isCarrierSlot(`${slot}CSS`)).toBe(true);
    }
    expect(isCarrierSlot('CustomCell')).toBe(false);
    expect(isShareSlot('CustomShareFooterCSS')).toBe(true);
    expect(isShareSlot('CustomHeader')).toBe(false);
  });
});
