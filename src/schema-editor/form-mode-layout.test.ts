// @vitest-environment happy-dom
// "x-form" and "readOnly": how a schema lays out its own form. See
// docs/plans/2027-01-02-edit-forms.md.
import { afterEach, describe, expect, it } from 'vitest';
import './modes/form-mode';

afterEach(() => document.body.replaceChildren());

async function mount(schema: any, value: any = {}) {
  const form = document.createElement('form');
  const el = document.createElement('schema-form-mode') as any;
  el.schema = schema;
  el.value = value;
  form.append(el);
  document.body.append(form);
  await settle(el);
  return { el: el as HTMLElement & { updateComplete: Promise<unknown> }, form, sent: () => JSON.parse((el.querySelector('input[type=hidden]') as HTMLInputElement).value) };
}
async function settle(el: any) {
  for (let i = 0; i < 4; i++) { await el.updateComplete; await new Promise(r => setTimeout(r, 0)); }
}
const row = (el: Element, path: string) => el.querySelector<HTMLElement>(`[data-field-path="${path}"]`);
const group = (el: Element, key: string) => el.querySelector<HTMLDetailsElement>(`details[data-form-group="${key}"]`);
const submit = (form: HTMLFormElement) => form.dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));
const text = (e: Element | null) => (e?.textContent ?? '').replace(/\s+/g, ' ').trim();

const string = (form?: any, more: any = {}) => ({ type: 'string', ...(form ? { 'x-form': form } : {}), ...more });

describe('x-form groups', () => {
  const schema = {
    type: 'object',
    'x-form': { groups: [{ key: 'repeat', title: 'More about repeating' }, { key: 'facts', title: 'Facts', open: true }, { key: 'none', title: 'Nobody uses it' }] },
    properties: {
      until: string({ group: 'repeat' }), what: string(), skips: string({ group: 'repeat' }), size: string({ group: 'facts' }), odd: string({ group: 'gone' }),
    },
  };

  it('draws the ungrouped fields first, then each group in the order it is declared', async () => {
    const { el } = await mount(schema);
    expect([...el.querySelectorAll('[data-field-path]')].map(e => (e as HTMLElement).dataset.fieldPath)).toEqual(['what', 'odd', 'until', 'skips', 'size']);
    expect([...el.querySelectorAll('details')].map(d => d.dataset.formGroup)).toEqual(['repeat', 'facts']);
    expect([group(el, 'repeat')!.open, group(el, 'facts')!.open]).toEqual([false, true]);
    expect(group(el, 'repeat')!.contains(row(el, 'until'))).toBe(true);
  });

  it('counts the filled fields on the heading, and follows an edit without closing', async () => {
    const { el, sent } = await mount(schema, { until: '2027-02-01', skips: '' });
    const repeat = group(el, 'repeat')!;
    expect(text(repeat.querySelector('summary'))).toBe('More about repeating (1 filled)');
    expect(text(group(el, 'facts')!.querySelector('summary'))).toBe('Facts');
    repeat.open = true;
    const input = row(el, 'skips')!.querySelector('input')!;
    input.value = 'x';
    input.dispatchEvent(new Event('input', { bubbles: true }));
    input.dispatchEvent(new Event('change', { bubbles: true }));
    await settle(el);
    expect(sent()).toEqual({ until: '2027-02-01', skips: 'x' });
    expect(text(repeat.querySelector('summary'))).toBe('More about repeating (2 filled)');
    expect(repeat.open).toBe(true);
  });

  it('opens the closed group of a field that blocks the save, and goes to it', async () => {
    const { el, form } = await mount({
      type: 'object', required: ['code'], 'x-form': { groups: [{ key: 'g', title: 'G' }, { key: 'h', title: 'H' }] },
      properties: { code: string({ group: 'g' }), other: string({ group: 'h' }) },
    });
    expect(submit(form)).toBe(false);
    await settle(el);
    expect([group(el, 'g')!.open, group(el, 'h')!.open]).toEqual([true, false]);
    expect(document.activeElement).toBe(row(el, 'code')!.querySelector('input'));
  });

  it('puts undeclared keys and Add Field into a closed part with extra: more', async () => {
    const { el, sent } = await mount({ type: 'object', 'x-form': { extra: 'more' }, properties: { a: string() } }, { a: '1', legacy: 'kept' });
    const extra = el.querySelector<HTMLDetailsElement>('details[data-form-extra]')!;
    expect(extra.open).toBe(false);
    expect(text(extra.querySelector('summary'))).toBe('Other fields (1 filled)');
    expect(extra.querySelector('button[aria-label="Add new custom field"]')).not.toBeNull();
    expect(sent()).toEqual({ a: '1', legacy: 'kept' });
  });

  it('pairs halves and leaves the others on a line of their own', async () => {
    const { el } = await mount({ type: 'object', properties: { due: string({ width: 'half' }), time: string({ width: 'half' }), note: string() } });
    expect(row(el, 'due')!.parentElement!.className).toContain('sm:grid-cols-2');
    expect(row(el, 'due')!.className).not.toContain('col-span');
    expect(row(el, 'note')!.className).toContain('sm:col-span-2');
  });

  it('lays out a nested object by its own x-form', async () => {
    const { el } = await mount({ type: 'object', properties: { box: { type: 'object', 'x-form': { groups: [{ key: 'g', title: 'Inner' }] }, properties: { w: string({ group: 'g' }) } } } }, { box: { w: '1' } });
    expect(group(el, 'g')!.contains(row(el, 'box.w'))).toBe(true);
  });
});

describe('hidden and read-only fields', () => {
  it('does not draw a hidden field, and keeps its value through an edit', async () => {
    const { el, sent } = await mount({ type: 'object', properties: { undo: string({ hidden: true }), a: string() } }, { undo: 'u', a: '1' });
    expect(row(el, 'undo')).toBeNull();
    const input = row(el, 'a')!.querySelector('input')!;
    input.value = '2';
    input.dispatchEvent(new Event('input', { bubbles: true }));
    await settle(el);
    expect(sent()).toEqual({ undo: 'u', a: '2' });
  });

  it('draws a read-only field as text, and not at all without a value', async () => {
    const { el, form, sent } = await mount({
      type: 'object', 'x-form': { groups: [{ key: 'hub', title: 'Filled in' }] },
      properties: {
        done: { type: 'string', title: 'Last done', format: 'date', readOnly: true },
        state: { title: 'State', readOnly: true, oneOf: [{ const: 'a', title: 'Active' }] },
        list: { type: 'array', items: { type: 'string' }, readOnly: true },
        ok: { type: 'boolean', readOnly: true },
        raw: { type: 'object', readOnly: true },
        empty: { type: 'string', readOnly: true }, gone: { type: 'string', readOnly: true, 'x-form': { group: 'hub' } },
      },
    }, { done: '2026-12-31', state: 'a', list: ['x', 'y'], ok: false, raw: { k: 1 }, empty: '' });
    const expected = new Date(2026, 11, 31).toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' });
    expect(text(row(el, 'done'))).toBe(`Last done ${expected}`);
    expect(text(row(el, 'state'))).toBe('State Active');
    expect(text(row(el, 'list'))).toBe('list x, y');
    expect(text(row(el, 'ok'))).toBe('ok No');
    expect(text(row(el, 'raw'))).toBe('raw {"k":1}');
    expect(row(el, 'empty')).toBeNull();
    expect(group(el, 'hub')).toBeNull();
    expect(el.querySelectorAll('[data-field-path] input, [data-field-path] select').length).toBe(0);
    expect(submit(form)).toBe(true);
    expect(sent()).toEqual({ done: '2026-12-31', state: 'a', list: ['x', 'y'], ok: false, raw: { k: 1 }, empty: '' });
  });

  it('takes readOnly from a $ref target', async () => {
    const { el } = await mount({ type: 'object', $defs: { stamp: { type: 'string', readOnly: true } }, properties: { at: { $ref: '#/$defs/stamp' } } }, { at: 'now' });
    expect(row(el, 'at')!.querySelector('input')).toBeNull();
  });

  it('ignores both on a required field, so that the form can be saved', async () => {
    const { el } = await mount({ type: 'object', required: ['a', 'b'], properties: { a: string({ hidden: true }), b: string(undefined, { readOnly: true }) } });
    expect(row(el, 'a')!.querySelector('input')).not.toBeNull();
    expect(row(el, 'b')!.querySelector('input')).not.toBeNull();
  });
});

describe('without the keywords, or with junk in them', () => {
  const shape = (el: Element) => [...el.querySelectorAll('*')].map(e => `${e.tagName}.${e.className}`);
  const plain = { type: 'object', properties: { a: string(), b: { type: 'number' } } };

  it('changes nothing', async () => {
    const before = shape((await mount(plain, { a: '1', x: 2 })).el);
    for (const junk of [null, 7, 'x', [], { groups: 'x' }, { groups: [null, 5, {}, { key: 3, title: 'T' }], extra: 'yes' }]) {
      document.body.replaceChildren();
      const { el } = await mount({ ...plain, 'x-form': junk, properties: { a: { type: 'string', 'x-form': junk, readOnly: 'yes' }, b: { type: 'number', 'x-form': { hidden: 'true', width: 'third', group: 9 } } } }, { a: '1', x: 2 });
      expect(shape(el)).toEqual(before);
    }
  });
});
