// @vitest-environment happy-dom
import { describe, it, expect, afterEach } from 'vitest';
import { fillSentence, groupSections, joinNames, reportFill, slotOfField, writtenClusters } from './templateSlotFill.js';

afterEach(() => { document.body.innerHTML = ''; });

function page(slots: [string, string][]) {
  document.body.innerHTML = slots
    .map(([slot, label]) => `<details data-template-cluster="${slot}" data-template-label="${label}"></details>`)
    .join('');
}

describe('slotOfField', () => {
  it('maps a CSS companion to its slot and leaves CustomCSS alone', () => {
    expect(slotOfField('CustomHeaderCSS')).toBe('CustomHeader');
    expect(slotOfField('CustomHeader')).toBe('CustomHeader');
    expect(slotOfField('CustomCSS')).toBe('CustomCSS');
    expect(slotOfField('CustomMRQLResultCSS')).toBe('CustomMRQLResult');
  });
});

describe('sentences', () => {
  it('joins names with commas and a final "and"', () => {
    expect(joinNames([])).toBe('');
    expect(joinNames(['A'])).toBe('A');
    expect(joinNames(['A', 'B'])).toBe('A and B');
    expect(joinNames(['A', 'B', 'C'])).toBe('A, B and C');
  });

  it('says it filled, and agrees with one or several', () => {
    expect(fillSentence([])).toBe('');
    expect(fillSentence(['Header'])).toBe('Filled Header. Press Save to keep it.');
    expect(fillSentence(['Header', 'Summary', 'Hover Card'])).toBe('Filled Header, Summary and Hover Card. Press Save to keep them.');
  });
});

describe('reportFill', () => {
  const slots: [string, string][] = [
    ['CustomHeader', 'Header'],
    ['CustomSidebar', 'Sidebar'],
    ['CustomSummary', 'Summary'],
    ['CustomHoverCard', 'Hover Card'],
    ['CustomListFooter', 'List Footer'],
  ];

  it('lists the written clusters in page order, whatever order the fields come in', () => {
    page(slots);
    const found = writtenClusters(['CustomListFooter', 'CustomSummaryCSS', 'CustomHeader']);
    expect(found.map((el) => el.getAttribute('data-template-cluster'))).toEqual(['CustomHeader', 'CustomSummary', 'CustomListFooter']);
  });

  it('opens only the first three, names every one, and leaves the others closed', () => {
    page(slots);
    const { labels, sentence } = reportFill(['CustomHoverCard', 'CustomListFooter', 'CustomSummary', 'CustomHeader', 'CustomSidebarCSS']);
    expect(labels).toEqual(['Header', 'Sidebar', 'Summary', 'Hover Card', 'List Footer']);
    expect(sentence).toBe('Filled Header, Sidebar, Summary, Hover Card and List Footer. Press Save to keep them.');
    const open = Array.from(document.querySelectorAll<HTMLDetailsElement>('details')).filter((d) => d.open).map((d) => d.dataset.templateCluster);
    expect(open).toEqual(['CustomHeader', 'CustomSidebar', 'CustomSummary']);
  });

  it('ignores a field with no cluster on this form, and says nothing when nothing was written', () => {
    page(slots);
    const { labels, sentence } = reportFill(['MetaSchema', 'CustomLightbox']);
    expect(labels).toEqual([]);
    expect(sentence).toBe('');
    expect(document.querySelectorAll('details[open]').length).toBe(0);
  });
});

describe('groupSections', () => {
  it('groups the picker by heading in first-seen order', () => {
    const groups = groupSections([
      { field: 'CustomHeader', label: 'Header', group: 'Detail page' },
      { field: 'CustomSummary', label: 'Summary', group: 'Cards and previews' },
      { field: 'CustomSidebar', label: 'Sidebar', group: 'Detail page' },
    ]);
    expect(groups.map((g) => g.name)).toEqual(['Detail page', 'Cards and previews']);
    expect(groups[0].sections.map((s) => s.field)).toEqual(['CustomHeader', 'CustomSidebar']);
  });
});
