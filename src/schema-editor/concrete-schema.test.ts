// @vitest-environment happy-dom
import { describe, it, expect, afterEach, vi } from 'vitest';
import { hasConcreteRules, keywordValueValid } from './schema-core';
import { schemaToTree, treeToSchema } from './schema-tree-model';
import { schemaConflictStatus } from '../components/schemaConflictStatus.js';
import './modes/edit-mode';
import './modes/form-mode';

describe('x-concrete schema-core helpers', () => {
  it('validates x-concrete as boolean in keywordValueValid', () => {
    expect(keywordValueValid('x-concrete', true)).toBe(true);
    expect(keywordValueValid('x-concrete', false)).toBe(true);
    expect(keywordValueValid('x-concrete', 'yes')).toBe(false);
    expect(keywordValueValid('x-concrete', 1)).toBe(false);
  });

  it('detects concrete rules on root, properties, and reachable $defs', () => {
    expect(hasConcreteRules(null)).toBe(false);
    expect(hasConcreteRules({ type: 'object', properties: { a: { type: 'string' } } })).toBe(false);
    expect(hasConcreteRules({ type: 'object', 'x-concrete': true })).toBe(true);
    expect(hasConcreteRules({
      type: 'object',
      properties: { status: { type: 'string', 'x-concrete': true } },
    })).toBe(true);

    // Reachable $def with x-concrete: true
    expect(hasConcreteRules({
      type: 'object',
      $defs: { Status: { type: 'string', 'x-concrete': true } },
      properties: { status: { $ref: '#/$defs/Status' } },
    })).toBe(true);

    // Unreferenced $def with x-concrete: true must NOT trigger a false positive
    expect(hasConcreteRules({
      type: 'object',
      $defs: { Unused: { type: 'string', 'x-concrete': true } },
      properties: { title: { type: 'string' } },
    })).toBe(false);

    // Explicitly opted-out $ref wrapper targeting a concrete $def must NOT trigger a false positive
    expect(hasConcreteRules({
      type: 'object',
      $defs: { Address: { type: 'object', 'x-concrete': true, required: ['city'] } },
      properties: { shipping: { $ref: '#/$defs/Address', 'x-concrete': false } },
    })).toBe(false);

    // Cyclic $ref terminates without infinite recursion
    expect(hasConcreteRules({
      type: 'object',
      $defs: {
        Node: {
          type: 'object',
          properties: { child: { $ref: '#/$defs/Node' } },
        },
      },
      properties: { root: { $ref: '#/$defs/Node' } },
    })).toBe(false);
  });

  it('round-trips x-concrete through schemaToTree and treeToSchema and marks $defs folder', () => {
    const input = {
      type: 'object',
      'x-concrete': true,
      $defs: {
        Tag: { type: 'string', 'x-concrete': true },
      },
      properties: {
        title: { type: 'string' },
        notes: { type: 'string', 'x-concrete': false },
      },
      required: ['title'],
    };
    const tree = schemaToTree(input);
    const defsFolder = (tree.children || []).find((c) => c.name === '$defs');
    expect(defsFolder?.isDefsFolder).toBe(true);
    expect(defsFolder?.children?.[0]?.isDef).toBe(true);
    expect(defsFolder?.children?.[0]?.isDefsFolder).toBeUndefined();

    const out = treeToSchema(tree);
    expect(out['x-concrete']).toBe(true);
    expect(out.properties.notes['x-concrete']).toBe(false);
    expect(out.$defs.Tag['x-concrete']).toBe(true);
  });

  afterEach(() => {
    document.body.innerHTML = '';
  });

  it('resets concrete checkbox .checked across node selection and refreshes tree badges immediately', async () => {
    const el = document.createElement('schema-edit-mode') as any;
    el.schema = {
      type: 'object',
      properties: {
        status: { type: 'string', enum: ['draft', 'published'] },
        priority: { type: 'integer', minimum: 1, maximum: 5 },
      },
    };
    document.body.appendChild(el);
    await el.updateComplete;

    const treePanel = el.shadowRoot!.querySelector('schema-tree-panel') as any;
    const detailPanel = el.shadowRoot!.querySelector('schema-detail-panel') as any;
    await treePanel.updateComplete;
    await detailPanel.updateComplete;

    // Select `status` and mark it concrete
    const findTreeItem = (name: string) =>
      Array.from(treePanel.shadowRoot!.querySelectorAll('[role="treeitem"]')).find((n: any) =>
        n.textContent?.includes(name)
      ) as HTMLElement;

    findTreeItem('status').click();
    await el.updateComplete;
    await detailPanel.updateComplete;

    const cb = detailPanel.shadowRoot!.querySelector('[data-testid="concrete-checkbox"]') as HTMLInputElement;
    expect(cb.checked).toBe(false);
    cb.checked = true;
    cb.dispatchEvent(new Event('change'));
    await el.updateComplete;
    await treePanel.updateComplete;
    expect(findTreeItem('status').querySelector('.badge-concrete')?.textContent).toBe('Concrete');

    // Switch to `priority`: live .checked property MUST reset to false!
    findTreeItem('priority').click();
    await el.updateComplete;
    await detailPanel.updateComplete;
    const cb2 = detailPanel.shadowRoot!.querySelector('[data-testid="concrete-checkbox"]') as HTMLInputElement;
    expect(cb2.checked).toBe(false);

    // Mark `priority` concrete too -> badge appears immediately
    cb2.checked = true;
    cb2.dispatchEvent(new Event('change'));
    await el.updateComplete;
    await treePanel.updateComplete;
    expect(findTreeItem('priority').querySelector('.badge-concrete')?.textContent).toBe('Concrete');
  });

  it('treats backend status "pending" as scanning and starts polling in schemaConflictStatus', () => {
    vi.useFakeTimers();
    try {
      const comp = schemaConflictStatus({
        carrierApi: 'category',
        carrierId: 7,
        initialStatus: 'pending',
        hasConcrete: true,
        totalConflicts: 0,
      });
      expect(comp.isScanning).toBe(true);
      expect(comp.progressText).toBe('Queued for scanning...');
      comp.init();
      expect(comp._pollTimer).not.toBeNull();
      comp.destroy();
      expect(comp._pollTimer).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('does not block form submission on an opted-out x-concrete:false child inside a concrete parent', async () => {
    const form = document.createElement('form');
    const el = document.createElement('schema-form-mode') as any;
    el.schema = {
      type: 'object',
      'x-concrete': true,
      properties: {
        strictCode: { type: 'string', minLength: 2 },
        advisoryNote: { type: 'string', 'x-concrete': false },
      },
      required: ['strictCode', 'advisoryNote'],
    };
    el.value = JSON.stringify({ strictCode: 'OK' });
    el.name = 'Meta';
    form.appendChild(el);
    document.body.appendChild(form);
    await el.updateComplete;

    // Submit with valid concrete `strictCode` and empty opted-out `advisoryNote` -> NOT prevented!
    const okEvent = new Event('submit', { bubbles: true, cancelable: true });
    form.dispatchEvent(okEvent);
    expect(okEvent.defaultPrevented).toBe(false);

    // Clear concrete `strictCode` -> MUST be prevented!
    el.value = JSON.stringify({ strictCode: '' });
    await el.updateComplete;
    const badEvent = new Event('submit', { bubbles: true, cancelable: true });
    form.dispatchEvent(badEvent);
    expect(badEvent.defaultPrevented).toBe(true);
  });

  it('traverses array items in _isPropertyConcrete for both opted-out and concrete item objects', async () => {
    const form = document.createElement('form');
    const el = document.createElement('schema-form-mode') as any;
    el.schema = {
      type: 'object',
      'x-concrete': true,
      properties: {
        entries: {
          type: 'array',
          items: {
            type: 'object',
            'x-concrete': false,
            properties: {
              label: { type: 'string' },
            },
            required: ['label'],
          },
        },
      },
    };
    el.value = JSON.stringify({ entries: [{ label: '' }] });
    el.name = 'Meta';
    form.appendChild(el);
    document.body.appendChild(form);
    await el.updateComplete;

    // Opted-out array items must NOT block submission even though parent object is concrete.
    const ev = new Event('submit', { bubbles: true, cancelable: true });
    form.dispatchEvent(ev);
    expect(ev.defaultPrevented).toBe(false);
  });
});
