// @vitest-environment happy-dom
import { describe, it, expect, vi } from 'vitest';
import { slotStatus, templateSlotCluster, templateSlotGroups } from './templateSlotCluster.js';

describe('slotStatus', () => {
  it('is Custom when the template has content, whatever the CSS', () => {
    expect(slotStatus({ text: '<p>x</p>', css: '.a{}' })).toEqual({ status: 'custom', label: 'Custom' });
  });

  it('is CSS only when only the CSS has content', () => {
    expect(slotStatus({ css: '.a{}' })).toEqual({ status: 'css', label: 'CSS only' });
  });

  it('is Uses Summary when a falling-back slot is empty, and Not set otherwise', () => {
    expect(slotStatus({ usesSummary: true })).toEqual({ status: 'uses-summary', label: 'Uses Summary' });
    expect(slotStatus({})).toEqual({ status: 'not-set', label: 'Not set' });
  });

  it('counts only non-whitespace content', () => {
    expect(slotStatus({ text: ' \n\t ', css: '  ' })).toEqual({ status: 'not-set', label: 'Not set' });
    expect(slotStatus({ text: '  ', css: '.a{}', usesSummary: true })).toEqual({ status: 'css', label: 'CSS only' });
  });

  it('treats Shared CSS as Custom or Not set only', () => {
    expect(slotStatus({ text: '.a{}', cssOnly: true })).toEqual({ status: 'custom', label: 'Custom' });
    expect(slotStatus({ css: '.a{}', cssOnly: true })).toEqual({ status: 'not-set', label: 'Not set' });
  });
});

function mountCluster(options: { slot: string; usesSummary?: boolean; cssOnly?: boolean }, values: Record<string, string>) {
  const root = document.createElement('details');
  root.innerHTML = Object.entries(values).map(([n, v]) => `<input type="hidden" name="${n}" value="${v}">`).join('') + '<details data-slot-css></details>';
  const c = templateSlotCluster(options) as ReturnType<typeof templateSlotCluster> & { $el: HTMLElement };
  c.$el = root;
  c.init();
  return { c, root };
}

describe('templateSlotCluster', () => {
  it('reads its status from the editors on init and on a change', () => {
    const { c, root } = mountCluster({ slot: 'CustomHoverCard', usesSummary: true }, { CustomHoverCard: '', CustomHoverCardCSS: '' });
    expect(c.label).toBe('Uses Summary');
    (root.querySelector('input[name="CustomHoverCard"]') as HTMLInputElement).value = '<b>x</b>';
    c.changed(new CustomEvent('template-slot-changed', { detail: { name: 'CustomHoverCard', value: '<b>x</b>' } }));
    expect(c.status).toBe('custom');
  });

  it('opens its CSS disclosure when CSS lands in it', () => {
    const { c, root } = mountCluster({ slot: 'CustomHeader' }, { CustomHeader: '', CustomHeaderCSS: '.a{}' });
    const nested = root.querySelector('details[data-slot-css]') as HTMLDetailsElement;
    expect(nested.open).toBe(false);
    c.changed(new CustomEvent('template-slot-changed', { detail: { name: 'CustomHeaderCSS', value: '.a{}' } }));
    expect(nested.open).toBe(true);
    expect(c.status).toBe('css');
  });

  it('closes a CSS disclosure the server opened for a whitespace-only value', () => {
    const open = (css: string) => {
      const root = document.createElement('details');
      root.innerHTML = `<input type="hidden" name="CustomHeader" value=""><input type="hidden" name="CustomHeaderCSS" value="${css}"><details data-slot-css open></details>`;
      const c = templateSlotCluster({ slot: 'CustomHeader' }) as ReturnType<typeof templateSlotCluster> & { $el: HTMLElement };
      c.$el = root;
      c.init();
      return { c, nested: root.querySelector('details[data-slot-css]') as HTMLDetailsElement };
    };
    const blank = open('  \n ');
    expect(blank.c.status).toBe('not-set');
    expect(blank.nested.open).toBe(false);
    expect(open('.a{}').nested.open).toBe(true);
  });
});

describe('templateSlotGroups', () => {
  it('opens and closes every cluster and says how many', () => {
    vi.useFakeTimers();
    const root = document.createElement('div');
    root.innerHTML = '<details data-template-cluster="A"></details><details data-template-cluster="B"></details><details data-slot-css></details>';
    const g = templateSlotGroups() as ReturnType<typeof templateSlotGroups> & { $el: HTMLElement };
    g.$el = root;
    g.init();
    g.expandAll();
    expect(Array.from(root.querySelectorAll<HTMLDetailsElement>('[data-template-cluster]')).every((d) => d.open)).toBe(true);
    expect(g.status).toBe('');
    vi.advanceTimersByTime(60);
    expect(g.status).toBe('Opened all 2 slots');
    g.collapseAll();
    vi.advanceTimersByTime(60);
    expect(g.status).toBe('Closed all slots');
    expect(root.querySelectorAll('details[open]').length).toBe(0);
    vi.useRealTimers();
  });
});
