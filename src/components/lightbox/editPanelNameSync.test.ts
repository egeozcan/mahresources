// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';

vi.mock('../../index.js', () => ({ abortableFetch: vi.fn() }));
vi.mock('../../userSettings.js', () => ({ whenLoaded: vi.fn().mockResolvedValue(undefined), get: vi.fn(), set: vi.fn() }));

import { editPanelMethods, editPanelState } from './editPanel.js';
import '../../webcomponents/inlineedit.js';

function makeStore(resourceId: number, initialName: string) {
  const details = { ID: resourceId, Name: initialName };
  const item = { id: resourceId, name: initialName };
  const store = {
    ...editPanelState,
    ...editPanelMethods,
    _session: 1,
    _detailsGen: new Map(),
    _detailsWrites: new Map(),
    _detailsSeq: 0,
    detailsCache: new Map(),
    writeErrors: { name: {}, description: {}, tags: {} },
    _writeSeq: 0,
    items: [item],
    currentIndex: 0,
    resourceDetails: details,
    getCurrentItem() {
      return this.items[this.currentIndex];
    },
    announce: vi.fn(),
    refreshPageContent: vi.fn(),
  };
  return { store, details, item };
}

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.replaceChildren();
  document.title = '';
});

describe('editPanel updateName synchronization', () => {
  it('dispatches inline-edit:saved on window and syncs detail heading, metadata, Copy Name source, and preview', async () => {
    const fetchSpy = vi.fn().mockResolvedValue(new Response('{}', { status: 200 }));
    vi.stubGlobal('fetch', fetchSpy);

    document.title = 'old.jpg - mahresources';
    document.body.innerHTML = `
      <h1 id="page-title">
        <inline-edit name="name" post="/v1/resource/editName?id=7" data-raw-name="old.jpg" data-raw-name-json="&quot;old.jpg&quot;" data-resource-path-heading="true">
          <span slot="display">old.jpg</span>
        </inline-edit>
      </h1>
      <span data-entity-field="name" data-resource-path-links="true" data-raw-name="old.jpg" data-raw-name-json="&quot;old.jpg&quot;">old.jpg</span>
      <a data-lightbox-item data-testid="resource-main-preview" data-resource-id="7" data-resource-name="old.jpg">
        <img data-resource-preview-img alt="Preview of old.jpg" src="/preview" />
        <span class="sr-only" data-resource-preview-sr-label> Preview of old.jpg</span>
      </a>
      <a data-lightbox-item data-testid="gallery-lightbox-card" data-resource-id="7" data-resource-name="old.jpg">Card</a>
      <a data-testid="resource-open-original" aria-label="Open original file for old.jpg">Open original</a>
    `;

    const received: CustomEvent[] = [];
    const onSaved = (ev: Event) => { received.push(ev as CustomEvent); };
    window.addEventListener('inline-edit:saved', onSaved);

    try {
      const { store } = makeStore(7, 'old.jpg');
      const nextName = '/photos/2026/sunset.jpg';
      await store.updateName(nextName);

      expect(fetchSpy).toHaveBeenCalledTimes(1);
      expect(fetchSpy).toHaveBeenCalledWith('/v1/resource/editName?id=7', expect.objectContaining({ method: 'POST' }));

      expect(received).toHaveLength(1);
      expect(received[0].detail).toEqual({
        entityType: 'resource',
        entityId: '7',
        field: 'name',
        value: nextName,
        previous: 'old.jpg',
        source: 'lightbox',
      });

      const editor = document.querySelector<HTMLElement>('inline-edit')!;
      const display = editor.querySelector('[slot="display"]')!;
      const meta = document.querySelector<HTMLElement>('[data-entity-field="name"]')!;
      const preview = document.querySelector<HTMLElement>('[data-testid="resource-main-preview"]')!;
      const galleryCard = document.querySelector<HTMLElement>('[data-testid="gallery-lightbox-card"]')!;
      const img = preview.querySelector<HTMLImageElement>('[data-resource-preview-img]')!;
      const srOnly = preview.querySelector<HTMLElement>('[data-resource-preview-sr-label]')!;
      const openOriginal = document.querySelector<HTMLElement>('[data-testid="resource-open-original"]')!;

      expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
        '/resources?NamePrefix=%2Fphotos%2F',
        '/resources?NamePrefix=%2Fphotos%2F2026%2F',
      ]);
      expect(editor.dataset.rawName).toBe(nextName);
      expect(JSON.parse(editor.dataset.rawNameJson!)).toBe(nextName);

      expect([...meta.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
        '/resources?NamePrefix=%2Fphotos%2F',
        '/resources?NamePrefix=%2Fphotos%2F2026%2F',
      ]);
      expect(meta.dataset.rawName).toBe(nextName);
      expect(JSON.parse(meta.dataset.rawNameJson!)).toBe(nextName);

      expect(preview.dataset.resourceName).toBe(nextName);
      expect(galleryCard.dataset.resourceName).toBe(nextName);
      expect(img.alt).toBe(`Preview of ${nextName}`);
      expect(srOnly.textContent).toBe(` Preview of ${nextName}`);
      expect(openOriginal.getAttribute('aria-label')).toBe(`Open original file for ${nextName}`);
      expect(document.title).toBe(`${nextName} - mahresources`);
    } finally {
      window.removeEventListener('inline-edit:saved', onSaved);
    }
  });

  it('does not dispatch inline-edit:saved when save fails or when a response is superseded by a newer rename', async () => {
    let resolveFirst!: (res: Response) => void;
    let resolveSecond!: (res: Response) => void;
    const fetchSpy = vi.fn()
      .mockResolvedValueOnce(new Response('bad', { status: 500 }))
      .mockReturnValueOnce(new Promise<Response>(r => { resolveFirst = r; }))
      .mockReturnValueOnce(new Promise<Response>(r => { resolveSecond = r; }));
    vi.stubGlobal('fetch', fetchSpy);

    const received: CustomEvent[] = [];
    const onSaved = (ev: Event) => { received.push(ev as CustomEvent); };
    window.addEventListener('inline-edit:saved', onSaved);

    try {
      const { store } = makeStore(12, 'initial.jpg');

      // Failed save must not dispatch inline-edit:saved.
      await store.updateName('/fail/name.jpg');
      expect(received).toHaveLength(0);

      // Concurrent saves where the newer rename completes first: the older
      // superseded response must not broadcast its stale name afterward.
      const first = store.updateName('/stale/first.jpg');
      const second = store.updateName('/latest/second.jpg');
      resolveSecond(new Response('{}', { status: 200 }));
      await second;
      expect(received).toHaveLength(1);
      expect(received[0].detail.value).toBe('/latest/second.jpg');

      resolveFirst(new Response('{}', { status: 200 }));
      await first;
      expect(received).toHaveLength(1);
    } finally {
      window.removeEventListener('inline-edit:saved', onSaved);
    }
  });

  it.each([
    ['CR', '/photos/line1\rline2.jpg'],
    ['LF', '/photos/line1\nline2.jpg'],
    ['CRLF', '/photos/line1\r\nline2.jpg'],
  ])('does not persist stripped name on untouched focus+blur or Escape for %s name, and saves real edits', async (_label, storedName) => {
    const fetchSpy = vi.fn().mockResolvedValue(new Response('{}', { status: 200 }));
    vi.stubGlobal('fetch', fetchSpy);

    const { store, details } = makeStore(19, storedName);
    const input = document.createElement('input');
    input.type = 'text';
    input.id = 'lightbox-edit-name';

    // Mirror real-browser single-line <input type="text"> stripping of CR/LF.
    const nativeValueDesc = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!;
    Object.defineProperty(input, 'value', {
      configurable: true,
      get() {
        return nativeValueDesc.get!.call(this);
      },
      set(v: string) {
        nativeValueDesc.set!.call(this, String(v).replace(/[\r\n]/g, ''));
      },
    });

    input.value = store.displayDetails()?.Name || '';
    const stripped = storedName.replace(/[\r\n]/g, '');
    expect(input.value).toBe(stripped);

    // Wire handlers matching templates/partials/lightbox.tpl.
    input.addEventListener('focus', () => store.beginNameEdit(input.value));
    input.addEventListener('blur', () => { void store.updateName(input.value); });
    input.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        store.cancelNameEdit(input);
      }
    });
    document.body.appendChild(input);

    const received: CustomEvent[] = [];
    const onSaved = (ev: Event) => { received.push(ev as CustomEvent); };
    window.addEventListener('inline-edit:saved', onSaved);

    try {
      // 1. Focus + blur without editing -> ZERO fetch calls.
      input.focus();
      input.blur();
      await Promise.resolve();
      expect(fetchSpy).not.toHaveBeenCalled();
      expect(received).toHaveLength(0);
      expect(details.Name).toBe(storedName);

      // 2. Focus + type + Escape -> ZERO fetch calls, input restored, stored name untouched.
      input.focus();
      input.value = '/photos/typed-draft.jpg';
      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
      await Promise.resolve();
      expect(fetchSpy).not.toHaveBeenCalled();
      expect(received).toHaveLength(0);
      expect(input.value).toBe(stripped);
      expect(details.Name).toBe(storedName);

      // 3. Focus + edit to a new name + blur -> POSTs /v1/resource/editName and dispatches inline-edit:saved.
      input.focus();
      input.value = '/photos/renamed.jpg';
      input.blur();
      await vi.waitFor(() => expect(received).toHaveLength(1));

      expect(fetchSpy).toHaveBeenCalledTimes(1);
      expect(fetchSpy).toHaveBeenCalledWith('/v1/resource/editName?id=19', expect.objectContaining({ method: 'POST' }));
      expect(details.Name).toBe('/photos/renamed.jpg');
      expect(received[0].detail).toEqual({
        entityType: 'resource',
        entityId: '19',
        field: 'name',
        value: '/photos/renamed.jpg',
        previous: storedName,
        source: 'lightbox',
      });
    } finally {
      window.removeEventListener('inline-edit:saved', onSaved);
    }
  });
});
