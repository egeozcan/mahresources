// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';

vi.mock('../../index.js', () => ({ abortableFetch: vi.fn() }));
vi.mock('../../userSettings.js', () => ({ whenLoaded: vi.fn().mockResolvedValue(undefined), get: vi.fn(), set: vi.fn() }));

import { editPanelMethods, editPanelState } from './editPanel.js';
import { resetResourceNameMutationQueues } from '../../webcomponents/resourceNamePath.js';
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
    initFromDOM: vi.fn(),
  };
  return { store, details, item };
}

afterEach(() => {
  resetResourceNameMutationQueues();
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

  it('does not dispatch inline-edit:saved on failure and serializes overlapping lightbox renames in FIFO order', async () => {
    const sentNames: string[] = [];
    let resolveFirst!: (res: Response) => void;
    let resolveSecond!: (res: Response) => void;
    const fetchSpy = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
      const name = (init?.body as FormData | undefined)?.get('Name');
      if (typeof name === 'string') sentNames.push(name);
      if (sentNames.length === 1) return Promise.resolve(new Response('bad', { status: 500 }));
      if (sentNames.length === 2) return new Promise<Response>(r => { resolveFirst = r; });
      return new Promise<Response>(r => { resolveSecond = r; });
    });
    vi.stubGlobal('fetch', fetchSpy);

    const received: CustomEvent[] = [];
    const onSaved = (ev: Event) => { received.push(ev as CustomEvent); };
    window.addEventListener('inline-edit:saved', onSaved);

    try {
      const { store } = makeStore(12, 'initial.jpg');

      // Failed save must not dispatch inline-edit:saved.
      await store.updateName('/fail/name.jpg');
      expect(received).toHaveLength(0);

      // Overlapping renames on the same resource serialize in strict FIFO order.
      const first = store.updateName('/older/first.jpg');
      const second = store.updateName('/latest/second.jpg');

      await vi.waitFor(() => expect(sentNames).toEqual(['/fail/name.jpg', '/older/first.jpg']));
      // Second request MUST NOT be dispatched while first is still in flight.
      expect(fetchSpy).toHaveBeenCalledTimes(2);

      resolveFirst(new Response('{}', { status: 200 }));
      await first;
      await vi.waitFor(() => expect(sentNames).toEqual(['/fail/name.jpg', '/older/first.jpg', '/latest/second.jpg']));

      resolveSecond(new Response('{}', { status: 200 }));
      await second;
      expect(received.map(ev => ev.detail.value)).toEqual(['/older/first.jpg', '/latest/second.jpg']);
      expect(received.map(ev => ev.detail.previous)).toEqual(['initial.jpg', '/older/first.jpg']);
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

  it('serializes delayed lightbox rename before concurrent heading rename so DB and UI both end at the later rename (R8-1)', async () => {
    const sentNames: string[] = [];
    let resolveLightbox!: (res: Response) => void;
    let resolveHeading!: (res: Response) => void;
    const fetchSpy = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
      const body = init?.body as FormData;
      const value = String(body.get('Name') ?? body.get('name') ?? '');
      sentNames.push(value);
      if (sentNames.length === 1) {
        return new Promise<Response>(r => { resolveLightbox = r; });
      }
      return new Promise<Response>(r => { resolveHeading = r; });
    });
    vi.stubGlobal('fetch', fetchSpy);

    document.title = 'old.jpg - mahresources';
    document.body.innerHTML = `
      <h1 id="page-title">
        <inline-edit name="name" post="/v1/resource/editName?id=55" data-raw-name="old.jpg" data-raw-name-json="&quot;old.jpg&quot;" data-resource-path-heading="true">
          <span slot="display">old.jpg</span>
        </inline-edit>
      </h1>
      <span data-entity-field="name" data-resource-path-links="true" data-raw-name="old.jpg" data-raw-name-json="&quot;old.jpg&quot;">old.jpg</span>
      <a data-lightbox-item data-testid="resource-main-preview" data-resource-id="55" data-resource-name="old.jpg">
        <img data-resource-preview-img alt="Preview of old.jpg" src="/preview" />
        <span class="sr-only" data-resource-preview-sr-label> Preview of old.jpg</span>
      </a>
      <a data-testid="resource-open-original" aria-label="Open original file for old.jpg">Open original</a>
    `;

    const { store } = makeStore(55, 'old.jpg');
    const editor = document.querySelector<HTMLElement>('inline-edit')!;
    const root = editor.shadowRoot!;
    const pencil = root.querySelector('button')!;
    const display = editor.querySelector('[slot="display"]')!;
    const meta = document.querySelector<HTMLElement>('[data-entity-field="name"]')!;
    const preview = document.querySelector<HTMLElement>('[data-testid="resource-main-preview"]')!;

    // 1. Delayed lightbox rename starts first.
    const slowLightbox = store.updateName('/older/second.png');
    await vi.waitFor(() => expect(sentNames).toEqual(['/older/second.png']));

    // 2. Heading rename starts while lightbox rename is still pending.
    pencil.click();
    const input = root.querySelector('input')!;
    input.value = '/later/third.png';
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));

    // Fetch #2 MUST NOT be sent until fetch #1 resolves.
    await Promise.resolve();
    expect(fetchSpy).toHaveBeenCalledTimes(1);
    expect(sentNames).toEqual(['/older/second.png']);

    // 3. Resolve lightbox rename -> heading fetch #2 now fires strictly after #1.
    resolveLightbox(new Response('{}', { status: 200 }));
    await slowLightbox;
    await vi.waitFor(() => expect(sentNames).toEqual(['/older/second.png', '/later/third.png']));

    // 4. Resolve heading rename -> UI, metadata, Copy Name, preview, and title all settle at /later/third.png.
    resolveHeading(new Response('{}', { status: 200 }));
    await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

    expect(sentNames).toEqual(['/older/second.png', '/later/third.png']);
    expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
      '/resources?NamePrefix=%2Flater%2F',
    ]);
    expect(editor.dataset.rawName).toBe('/later/third.png');
    expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('/later/third.png');
    expect([...meta.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
      '/resources?NamePrefix=%2Flater%2F',
    ]);
    expect(JSON.parse(meta.dataset.rawNameJson!)).toBe('/later/third.png');
    expect(preview.dataset.resourceName).toBe('/later/third.png');
    expect(document.title).toBe('/later/third.png - mahresources');
  });

  it('serializes delayed heading rename before concurrent lightbox rename so DB and UI both end at the later rename (R8-1)', async () => {
    const sentNames: string[] = [];
    let resolveHeading!: (res: Response) => void;
    let resolveLightbox!: (res: Response) => void;
    const fetchSpy = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
      const body = init?.body as FormData;
      const value = String(body.get('Name') ?? body.get('name') ?? '');
      sentNames.push(value);
      if (sentNames.length === 1) {
        return new Promise<Response>(r => { resolveHeading = r; });
      }
      return new Promise<Response>(r => { resolveLightbox = r; });
    });
    vi.stubGlobal('fetch', fetchSpy);

    document.title = 'old.jpg - mahresources';
    document.body.innerHTML = `
      <h1 id="page-title">
        <inline-edit name="name" post="/v1/resource/editName?id=56" data-raw-name="old.jpg" data-raw-name-json="&quot;old.jpg&quot;" data-resource-path-heading="true">
          <span slot="display">old.jpg</span>
        </inline-edit>
      </h1>
      <span data-entity-field="name" data-resource-path-links="true" data-raw-name="old.jpg" data-raw-name-json="&quot;old.jpg&quot;">old.jpg</span>
      <a data-lightbox-item data-testid="resource-main-preview" data-resource-id="56" data-resource-name="old.jpg">
        <img data-resource-preview-img alt="Preview of old.jpg" src="/preview" />
        <span class="sr-only" data-resource-preview-sr-label> Preview of old.jpg</span>
      </a>
      <a data-testid="resource-open-original" aria-label="Open original file for old.jpg">Open original</a>
    `;

    const { store } = makeStore(56, 'old.jpg');
    const editor = document.querySelector<HTMLElement>('inline-edit')!;
    const root = editor.shadowRoot!;
    const pencil = root.querySelector('button')!;
    const display = editor.querySelector('[slot="display"]')!;
    const meta = document.querySelector<HTMLElement>('[data-entity-field="name"]')!;
    const preview = document.querySelector<HTMLElement>('[data-testid="resource-main-preview"]')!;

    // 1. Delayed inline heading rename starts first.
    pencil.click();
    const input = root.querySelector('input')!;
    input.value = '/older/heading.jpg';
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
    await vi.waitFor(() => expect(sentNames).toEqual(['/older/heading.jpg']));

    // 2. Lightbox rename starts while heading rename is still pending.
    const lightboxSave = store.updateName('/newer/lightbox.jpg');
    await Promise.resolve();
    expect(fetchSpy).toHaveBeenCalledTimes(1);

    // 3. Resolve heading rename -> lightbox fetch now fires second.
    resolveHeading(new Response('{}', { status: 200 }));
    await vi.waitFor(() => expect(sentNames).toEqual(['/older/heading.jpg', '/newer/lightbox.jpg']));

    // 4. Resolve lightbox rename -> final state everywhere is /newer/lightbox.jpg.
    resolveLightbox(new Response('{}', { status: 200 }));
    await lightboxSave;
    await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

    expect(sentNames).toEqual(['/older/heading.jpg', '/newer/lightbox.jpg']);
    expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
      '/resources?NamePrefix=%2Fnewer%2F',
    ]);
    expect(editor.dataset.rawName).toBe('/newer/lightbox.jpg');
    expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('/newer/lightbox.jpg');
    expect([...meta.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
      '/resources?NamePrefix=%2Fnewer%2F',
    ]);
    expect(JSON.parse(meta.dataset.rawNameJson!)).toBe('/newer/lightbox.jpg');
    expect(preview.dataset.resourceName).toBe('/newer/lightbox.jpg');
    expect(document.title).toBe('/newer/lightbox.jpg - mahresources');
  });

  it('commits delayed valid lightbox rename even when a queued heading rename fails with HTTP 400 (R8-2)', async () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    const announceSpy = vi.fn();
    vi.stubGlobal('mahAnnounce', announceSpy);

    const sentNames: string[] = [];
    let resolveLightbox!: (res: Response) => void;
    let resolveHeading!: (res: Response) => void;
    const fetchSpy = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
      const body = init?.body as FormData;
      const value = String(body.get('Name') ?? body.get('name') ?? '');
      sentNames.push(value);
      if (sentNames.length === 1) {
        return new Promise<Response>(r => { resolveLightbox = r; });
      }
      return new Promise<Response>(r => { resolveHeading = r; });
    });
    vi.stubGlobal('fetch', fetchSpy);

    document.title = 'old.jpg - mahresources';
    document.body.innerHTML = `
      <h1 id="page-title">
        <inline-edit name="name" post="/v1/resource/editName?id=57" data-raw-name="old.jpg" data-raw-name-json="&quot;old.jpg&quot;" data-resource-path-heading="true">
          <span slot="display">old.jpg</span>
        </inline-edit>
      </h1>
      <span data-entity-field="name" data-resource-path-links="true" data-raw-name="old.jpg" data-raw-name-json="&quot;old.jpg&quot;">old.jpg</span>
      <a data-lightbox-item data-testid="resource-main-preview" data-resource-id="57" data-resource-name="old.jpg">
        <img data-resource-preview-img alt="Preview of old.jpg" src="/preview" />
        <span class="sr-only" data-resource-preview-sr-label> Preview of old.jpg</span>
      </a>
      <a data-testid="resource-open-original" aria-label="Open original file for old.jpg">Open original</a>
    `;

    try {
      const { store } = makeStore(57, 'old.jpg');
      const editor = document.querySelector('inline-edit') as HTMLElement & { _value: string; isEditing: boolean };
      const root = editor.shadowRoot!;
      const pencil = root.querySelector('button')!;
      const display = editor.querySelector('[slot="display"]')!;
      const meta = document.querySelector<HTMLElement>('[data-entity-field="name"]')!;
      const preview = document.querySelector<HTMLElement>('[data-testid="resource-main-preview"]')!;

      // 1. Valid delayed lightbox rename starts first.
      const lightboxSave = store.updateName('/good/name.png');
      await vi.waitFor(() => expect(sentNames).toEqual(['/good/name.png']));

      // 2. Failing heading rename queues behind it.
      pencil.click();
      const input = root.querySelector('input')!;
      input.value = '/rejected/name.png';
      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));

      // 3. Lightbox rename succeeds -> commits /good/name.png everywhere.
      resolveLightbox(new Response('{}', { status: 200 }));
      await lightboxSave;
      await vi.waitFor(() => expect(sentNames).toEqual(['/good/name.png', '/rejected/name.png']));

      // 4. Heading rename fails with HTTP 400 -> shows error without reverting committed /good/name.png to old.jpg.
      resolveHeading(new Response(JSON.stringify({ error: 'invalid resource name' }), {
        status: 400,
        headers: { 'Content-Type': 'application/json' },
      }));
      await vi.waitFor(() => expect(root.querySelector('[data-inline-edit-error]')?.textContent).toBe('invalid resource name'));

      expect(editor._value).toBe('/good/name.png');
      expect(editor.dataset.rawName).toBe('/good/name.png');
      expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('/good/name.png');
      expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
        '/resources?NamePrefix=%2Fgood%2F',
      ]);
      expect(meta.dataset.rawName).toBe('/good/name.png');
      expect(JSON.parse(meta.dataset.rawNameJson!)).toBe('/good/name.png');
      expect([...meta.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
        '/resources?NamePrefix=%2Fgood%2F',
      ]);
      expect(preview.dataset.resourceName).toBe('/good/name.png');
      expect(document.title).toBe('/good/name.png - mahresources');
      expect(announceSpy).toHaveBeenCalledWith('invalid resource name', { assertive: true });

      // Cancelling the failed heading edit with Escape keeps /good/name.png (not stale old.jpg).
      root.querySelector('input')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
      expect(editor.isEditing).toBe(false);
      expect(editor._value).toBe('/good/name.png');
      expect(editor.dataset.rawName).toBe('/good/name.png');
    } finally {
      errorSpy.mockRestore();
    }
  });

  it('commits delayed valid heading rename even when a queued lightbox rename fails with HTTP 400 (R8-2)', async () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    const sentNames: string[] = [];
    let resolveHeading!: (res: Response) => void;
    let resolveLightbox!: (res: Response) => void;
    const fetchSpy = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
      const body = init?.body as FormData;
      const value = String(body.get('Name') ?? body.get('name') ?? '');
      sentNames.push(value);
      if (sentNames.length === 1) {
        return new Promise<Response>(r => { resolveHeading = r; });
      }
      return new Promise<Response>(r => { resolveLightbox = r; });
    });
    vi.stubGlobal('fetch', fetchSpy);

    document.title = 'old.jpg - mahresources';
    document.body.innerHTML = `
      <h1 id="page-title">
        <inline-edit name="name" post="/v1/resource/editName?id=58" data-raw-name="old.jpg" data-raw-name-json="&quot;old.jpg&quot;" data-resource-path-heading="true">
          <span slot="display">old.jpg</span>
        </inline-edit>
      </h1>
      <span data-entity-field="name" data-resource-path-links="true" data-raw-name="old.jpg" data-raw-name-json="&quot;old.jpg&quot;">old.jpg</span>
      <a data-lightbox-item data-testid="resource-main-preview" data-resource-id="58" data-resource-name="old.jpg">
        <img data-resource-preview-img alt="Preview of old.jpg" src="/preview" />
        <span class="sr-only" data-resource-preview-sr-label> Preview of old.jpg</span>
      </a>
      <a data-testid="resource-open-original" aria-label="Open original file for old.jpg">Open original</a>
    `;

    try {
      const { store, details, item } = makeStore(58, 'old.jpg');
      const editor = document.querySelector<HTMLElement>('inline-edit')!;
      const root = editor.shadowRoot!;
      const pencil = root.querySelector('button')!;
      const display = editor.querySelector('[slot="display"]')!;
      const meta = document.querySelector<HTMLElement>('[data-entity-field="name"]')!;
      const preview = document.querySelector<HTMLElement>('[data-testid="resource-main-preview"]')!;

      // 1. Valid delayed heading rename starts first.
      pencil.click();
      const input = root.querySelector('input')!;
      input.value = '/good/name.png';
      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
      await vi.waitFor(() => expect(sentNames).toEqual(['/good/name.png']));

      // 2. Failing lightbox rename queues behind it.
      const lightboxSave = store.updateName('/rejected/lightbox.png');

      // 3. Heading rename succeeds -> commits /good/name.png everywhere.
      resolveHeading(new Response('{}', { status: 200 }));
      await vi.waitFor(() => expect(sentNames).toEqual(['/good/name.png', '/rejected/lightbox.png']));

      // 4. Lightbox rename fails with HTTP 400 -> reverts lightbox to /good/name.png (not stale old.jpg) and keeps page at /good/name.png.
      resolveLightbox(new Response('bad', { status: 400 }));
      await lightboxSave;
      await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

      expect(details.Name).toBe('/good/name.png');
      expect(item.name).toBe('/good/name.png');
      expect(store.writeError('name')).toBe('Could not save the name "/rejected/lightbox.png". The previous name is back.');
      expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
        '/resources?NamePrefix=%2Fgood%2F',
      ]);
      expect(editor.dataset.rawName).toBe('/good/name.png');
      expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('/good/name.png');
      expect([...meta.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
        '/resources?NamePrefix=%2Fgood%2F',
      ]);
      expect(JSON.parse(meta.dataset.rawNameJson!)).toBe('/good/name.png');
      expect(preview.dataset.resourceName).toBe('/good/name.png');
      expect(document.title).toBe('/good/name.png - mahresources');
    } finally {
      errorSpy.mockRestore();
    }
  });

  it('calls registered _previewRefresh instead of fetching .body in _refreshPageContentOnce', async () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal('fetch', fetchSpy);

    document.body.innerHTML = '<div class="list-container"></div>';
    const { store } = makeStore(60, 'item.jpg');
    const updateSpy = vi.spyOn(store, 'updateItemsFromDOM');
    const previewRefresh = vi.fn().mockResolvedValue(undefined);

    store.setPreviewRefresh(previewRefresh);
    await store._refreshPageContentOnce();

    expect(previewRefresh).toHaveBeenCalledTimes(1);
    expect(updateSpy).toHaveBeenCalledTimes(1);
    expect(store.initFromDOM).toHaveBeenCalledTimes(1);
    expect(fetchSpy).not.toHaveBeenCalled();

    // Clearing the callback restores null state cleanly.
    store.setPreviewRefresh(null);
    expect(store._previewRefresh).toBeNull();
  });

  it('does not steal focus or auto-resubmit failed heading rename A when lightbox commits rename B (R9-1)', async () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    const sentNames: string[] = [];
    let resolveHeadingA!: (res: Response) => void;
    let resolveLightboxB!: (res: Response) => void;
    const fetchSpy = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
      const body = init?.body as FormData;
      const value = String(body.get('Name') ?? body.get('name') ?? '');
      sentNames.push(value);
      if (sentNames.length === 1) {
        return new Promise<Response>(r => { resolveHeadingA = r; });
      }
      return new Promise<Response>(r => { resolveLightboxB = r; });
    });
    vi.stubGlobal('fetch', fetchSpy);

    document.title = 'orig.jpg - mahresources';
    document.body.innerHTML = `
      <h1 id="page-title">
        <inline-edit name="name" post="/v1/resource/editName?id=61" data-raw-name="orig.jpg" data-raw-name-json="&quot;orig.jpg&quot;" data-resource-path-heading="true">
          <span slot="display">orig.jpg</span>
        </inline-edit>
      </h1>
      <span data-entity-field="name" data-resource-path-links="true" data-raw-name="orig.jpg" data-raw-name-json="&quot;orig.jpg&quot;">orig.jpg</span>
      <a data-lightbox-item data-testid="resource-main-preview" data-resource-id="61" data-resource-name="orig.jpg">
        <img data-resource-preview-img alt="Preview of orig.jpg" src="/preview" />
        <span class="sr-only" data-resource-preview-sr-label> Preview of orig.jpg</span>
      </a>
      <a data-testid="resource-open-original" aria-label="Open original file for orig.jpg">Open original</a>
      <div id="lightbox-dialog" role="dialog" aria-modal="true" hidden>
        <input id="lightbox-edit-name" type="text" value="orig.jpg" />
      </div>
    `;

    const { store } = makeStore(61, 'orig.jpg');
    const lightboxState = { isOpen: false };
    (window as unknown as { Alpine?: unknown }).Alpine = {
      store: (name: string) => (name === 'lightbox' ? lightboxState : undefined),
    };

    // Simulate x-trap pulling focus back into the lightbox dialog whenever it is open.
    const lightboxDialog = document.querySelector<HTMLElement>('#lightbox-dialog')!;
    const lightboxInput = document.querySelector<HTMLInputElement>('#lightbox-edit-name')!;
    const onFocusIn = (e: Event) => {
      if (!lightboxState.isOpen) return;
      const target = e.target as Node | null;
      if (target && !lightboxDialog.contains(target)) {
        lightboxInput.focus();
      }
    };
    document.addEventListener('focusin', onFocusIn);

    try {
      const editor = document.querySelector('inline-edit') as HTMLElement & { isEditing: boolean; _value: string };
      const root = editor.shadowRoot!;
      const pencil = root.querySelector('button')!;
      const display = editor.querySelector('[slot="display"]')!;
      const meta = document.querySelector<HTMLElement>('[data-entity-field="name"]')!;
      const preview = document.querySelector<HTMLElement>('[data-testid="resource-main-preview"]')!;

      // 1. User submits heading rename A (pending).
      pencil.click();
      const headingInput = root.querySelector('input')!;
      headingInput.value = '/failed/a.jpg';
      headingInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
      await vi.waitFor(() => expect(sentNames).toEqual(['/failed/a.jpg']));

      // 2. User opens lightbox with focus inside and submits rename B (queued behind A).
      lightboxState.isOpen = true;
      lightboxDialog.hidden = false;
      lightboxInput.focus();
      expect(document.activeElement).toBe(lightboxInput);
      const lightboxSaveB = store.updateName('/committed/b.jpg');
      await Promise.resolve();
      expect(fetchSpy).toHaveBeenCalledTimes(1);

      // 3. Heading rename A fails -> must NOT steal focus from lightbox and must NOT auto-resubmit A on blur.
      resolveHeadingA(new Response(JSON.stringify({ error: 'rejected A' }), {
        status: 400,
        headers: { 'Content-Type': 'application/json' },
      }));
      await vi.waitFor(() => expect(sentNames).toEqual(['/failed/a.jpg', '/committed/b.jpg']));
      expect(document.activeElement).toBe(lightboxInput);

      // Even if a stray blur fires on the heading input, it must NOT queue A again.
      headingInput.dispatchEvent(new Event('blur'));
      await Promise.resolve();

      // 4. Lightbox rename B succeeds -> final server requests are ONLY [A, B], and everything settles at B.
      resolveLightboxB(new Response('{}', { status: 200 }));
      await lightboxSaveB;
      await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

      expect(sentNames).toEqual(['/failed/a.jpg', '/committed/b.jpg']);
      expect(fetchSpy).toHaveBeenCalledTimes(2);
      expect(editor.isEditing).toBe(false);
      expect(root.querySelector('[data-inline-edit-error]')).toBeNull();
      expect(editor._value).toBe('/committed/b.jpg');
      expect(editor.dataset.rawName).toBe('/committed/b.jpg');
      expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('/committed/b.jpg');
      expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
        '/resources?NamePrefix=%2Fcommitted%2F',
      ]);
      expect(meta.dataset.rawName).toBe('/committed/b.jpg');
      expect(JSON.parse(meta.dataset.rawNameJson!)).toBe('/committed/b.jpg');
      expect([...meta.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
        '/resources?NamePrefix=%2Fcommitted%2F',
      ]);
      expect(preview.dataset.resourceName).toBe('/committed/b.jpg');
      expect(document.title).toBe('/committed/b.jpg - mahresources');
      expect(document.activeElement).toBe(lightboxInput);
    } finally {
      document.removeEventListener('focusin', onFocusIn);
      delete (window as unknown as { Alpine?: unknown }).Alpine;
      errorSpy.mockRestore();
    }
  });

  it('preserves a focused unsaved draft across overlapping queued lightbox renames and saves it on blur (R9-2)', async () => {
    const sentNames: string[] = [];
    const resolvers: Array<(res: Response) => void> = [];
    const fetchSpy = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
      const value = String((init?.body as FormData).get('Name') ?? '');
      sentNames.push(value);
      return new Promise<Response>(resolve => { resolvers.push(resolve); });
    });
    vi.stubGlobal('fetch', fetchSpy);

    const { store, details, item } = makeStore(62, '/orig/a.jpg');
    const input = document.createElement('input');
    input.type = 'text';
    input.id = 'lightbox-edit-name';
    input.addEventListener('focus', () => store.beginNameEdit(input.value));
    input.addEventListener('input', () => store.markNameDraftDirty());
    input.addEventListener('blur', () => {
      void store.updateName(input.value);
      store.syncNameInput(input);
    });
    document.body.appendChild(input);

    // Initial mount sync (mirrors Alpine x-effect="$store.lightbox.syncNameInput($el)").
    store.syncNameInput(input);
    expect(input.value).toBe('/orig/a.jpg');

    // 1. Queue /first/a.jpg (#1) and /second/a.jpg (#2).
    const first = store.updateName('/first/a.jpg');
    store.syncNameInput(input);
    const second = store.updateName('/second/a.jpg');
    store.syncNameInput(input);
    expect(details.Name).toBe('/second/a.jpg');
    expect(item.name).toBe('/second/a.jpg');
    expect(input.value).toBe('/second/a.jpg');

    // 2. User focuses #lightbox-edit-name and types /third/a.jpg while #1 is in flight.
    input.focus();
    input.value = '/third/a.jpg';
    input.dispatchEvent(new Event('input'));
    expect(store._nameDraftDirty).toBe(true);
    expect(document.activeElement).toBe(input);

    // 3. /first/a.jpg resolves (200) -> focused input stays /third/a.jpg, details.Name stays /second/a.jpg.
    await vi.waitFor(() => expect(sentNames).toEqual(['/first/a.jpg']));
    resolvers[0](new Response('{}', { status: 200 }));
    await first;
    store.syncNameInput(input);

    expect(input.value).toBe('/third/a.jpg');
    expect(details.Name).toBe('/second/a.jpg');
    expect(item.name).toBe('/second/a.jpg');

    // 4. /second/a.jpg resolves (200) -> focused input STILL stays /third/a.jpg, details.Name is /second/a.jpg.
    await vi.waitFor(() => expect(sentNames).toEqual(['/first/a.jpg', '/second/a.jpg']));
    resolvers[1](new Response('{}', { status: 200 }));
    await second;
    store.syncNameInput(input);

    expect(input.value).toBe('/third/a.jpg');
    expect(details.Name).toBe('/second/a.jpg');
    expect(item.name).toBe('/second/a.jpg');

    // 5. User blurs -> submits /third/a.jpg cleanly.
    input.blur();
    await vi.waitFor(() => expect(sentNames).toEqual(['/first/a.jpg', '/second/a.jpg', '/third/a.jpg']));
    expect(store._nameDraftDirty).toBe(false);
    resolvers[2](new Response('{}', { status: 200 }));
    await vi.waitFor(() => expect(store.announce).toHaveBeenLastCalledWith('Name updated'));
    store.syncNameInput(input);

    expect(details.Name).toBe('/third/a.jpg');
    expect(item.name).toBe('/third/a.jpg');
    expect(input.value).toBe('/third/a.jpg');
  });

  it('keeps focused unsaved draft intact and rolls details.Name back to /first/a.jpg when #1 succeeds and #2 fails (R9-2)', async () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    const sentNames: string[] = [];
    const resolvers: Array<(res: Response) => void> = [];
    const fetchSpy = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
      const value = String((init?.body as FormData).get('Name') ?? '');
      sentNames.push(value);
      return new Promise<Response>(resolve => { resolvers.push(resolve); });
    });
    vi.stubGlobal('fetch', fetchSpy);

    try {
      const { store, details, item } = makeStore(63, '/orig/a.jpg');
      const input = document.createElement('input');
      input.type = 'text';
      input.id = 'lightbox-edit-name';
      input.addEventListener('focus', () => store.beginNameEdit(input.value));
      input.addEventListener('input', () => store.markNameDraftDirty());
      input.addEventListener('blur', () => {
        void store.updateName(input.value);
        store.syncNameInput(input);
      });
      document.body.appendChild(input);
      store.syncNameInput(input);

      // Queue #1 and #2.
      const first = store.updateName('/first/a.jpg');
      store.syncNameInput(input);
      const second = store.updateName('/second/a.jpg');
      store.syncNameInput(input);

      // User focuses and types /third/a.jpg.
      input.focus();
      input.value = '/third/a.jpg';
      input.dispatchEvent(new Event('input'));

      // #1 succeeds (200).
      await vi.waitFor(() => expect(sentNames).toEqual(['/first/a.jpg']));
      resolvers[0](new Response('{}', { status: 200 }));
      await first;
      store.syncNameInput(input);
      expect(input.value).toBe('/third/a.jpg');
      expect(details.Name).toBe('/second/a.jpg');

      // #2 fails (500) -> details.Name rolls back to /first/a.jpg (NOT /orig/a.jpg), focused draft stays /third/a.jpg!
      await vi.waitFor(() => expect(sentNames).toEqual(['/first/a.jpg', '/second/a.jpg']));
      resolvers[1](new Response('err', { status: 500 }));
      await second;
      store.syncNameInput(input);

      expect(input.value).toBe('/third/a.jpg');
      expect(details.Name).toBe('/first/a.jpg');
      expect(item.name).toBe('/first/a.jpg');
      expect(store.writeError('name')).toBe('Could not save the name "/second/a.jpg". The previous name is back.');

      // Submitting /third/a.jpg on blur succeeds and clears the earlier error.
      input.blur();
      await vi.waitFor(() => expect(sentNames).toEqual(['/first/a.jpg', '/second/a.jpg', '/third/a.jpg']));
      resolvers[2](new Response('{}', { status: 200 }));
      await vi.waitFor(() => expect(store.writeError('name')).toBe(''));
      store.syncNameInput(input);

      expect(details.Name).toBe('/third/a.jpg');
      expect(item.name).toBe('/third/a.jpg');
      expect(input.value).toBe('/third/a.jpg');
    } finally {
      errorSpy.mockRestore();
    }
  });

  it('clears dirty draft flag on resource change and updates #lightbox-edit-name for the newly viewed resource (R9-2)', async () => {
    const { store } = makeStore(64, '/img1/a.jpg');
    store.items.push({ id: 65, name: '/img2/b.jpg' });
    const input = document.createElement('input');
    input.type = 'text';
    input.id = 'lightbox-edit-name';
    document.body.appendChild(input);

    store.syncNameInput(input);
    expect(input.value).toBe('/img1/a.jpg');

    input.focus();
    input.value = '/img1/unsaved.jpg';
    store.markNameDraftDirty();
    expect(store._nameDraftDirty).toBe(true);

    // Navigating to resource 65 clears _nameDraftDirty and updates the input even if focused.
    store.currentIndex = 1;
    store.resourceDetails = { ID: 65, Name: '/img2/b.jpg' };
    await store.onResourceChange();
    expect(store._nameDraftDirty).toBe(false);

    store.syncNameInput(input);
    expect(input.value).toBe('/img2/b.jpg');
  });

  it('syncs open lightbox items, detailsCache, resourceDetails, and #lightbox-edit-name when heading inline-edit:saved completes (R10-2)', async () => {
    const fetchSpy = vi.fn().mockResolvedValue(new Response('{}', { status: 200 }));
    vi.stubGlobal('fetch', fetchSpy);

    const { store, details, item } = makeStore(70, '/old/a.jpg');
    const parkedItem = { id: 70, name: '/old/a.jpg' };
    (store as unknown as { _itemsBeforeStandalone: Array<{ id: number; name: string }> })._itemsBeforeStandalone = [parkedItem];
    const cachedDetails = { ID: 70, Name: '/old/a.jpg' };
    store.detailsCache.set(70, cachedDetails);

    // Expose via window.Alpine.store('lightbox') just like the real app.
    (window as unknown as { Alpine?: unknown }).Alpine = {
      store: (name: string) => (name === 'lightbox' ? store : undefined),
    };

    const input = document.createElement('input');
    input.type = 'text';
    input.id = 'lightbox-edit-name';
    input.addEventListener('focus', () => store.beginNameEdit(input.value));
    input.addEventListener('input', () => store.markNameDraftDirty());
    input.addEventListener('blur', () => {
      void store.updateName(input.value);
      store.syncNameInput(input);
    });
    document.body.appendChild(input);
    store.syncNameInput(input);
    expect(input.value).toBe('/old/a.jpg');

    try {
      // External heading rename completes while lightbox is already open.
      window.dispatchEvent(new CustomEvent('inline-edit:saved', {
        detail: {
          entityType: 'resource',
          entityId: '70',
          field: 'name',
          value: '/new/a.jpg',
          previous: '/old/a.jpg',
          source: 'inline-edit',
          seq: 1,
        },
      }));

      expect(item.name).toBe('/new/a.jpg');
      expect(parkedItem.name).toBe('/new/a.jpg');
      expect(cachedDetails.Name).toBe('/new/a.jpg');
      expect(details.Name).toBe('/new/a.jpg');
      expect(input.value).toBe('/new/a.jpg');

      // Focusing #lightbox-edit-name without typing (pristine), receiving another heading rename, and blurring sends ZERO POSTs.
      input.focus();
      window.dispatchEvent(new CustomEvent('inline-edit:saved', {
        detail: {
          entityType: 'resource',
          entityId: '70',
          field: 'name',
          value: '/newer/a.jpg',
          previous: '/new/a.jpg',
          source: 'inline-edit',
          seq: 2,
        },
      }));
      expect(input.value).toBe('/newer/a.jpg');
      input.blur();
      await Promise.resolve();
      expect(fetchSpy).not.toHaveBeenCalled();
    } finally {
      delete (window as unknown as { Alpine?: unknown }).Alpine;
    }
  });

  it('updates lightbox metadata on external heading rename while preserving a focused dirty draft in #lightbox-edit-name (R10-2)', async () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal('fetch', fetchSpy);

    const { store, details, item } = makeStore(71, '/old/a.jpg');
    const cachedDetails = { ID: 71, Name: '/old/a.jpg' };
    store.detailsCache.set(71, cachedDetails);
    store.installExternalNameSync();

    const input = document.createElement('input');
    input.type = 'text';
    input.id = 'lightbox-edit-name';
    input.addEventListener('focus', () => store.beginNameEdit(input.value));
    input.addEventListener('input', () => store.markNameDraftDirty());
    input.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        store.cancelNameEdit(input);
      }
    });
    document.body.appendChild(input);
    store.syncNameInput(input);

    try {
      // User focuses #lightbox-edit-name and types an unsaved draft.
      input.focus();
      input.value = '/unsaved/draft.jpg';
      input.dispatchEvent(new Event('input'));
      expect(store._nameDraftDirty).toBe(true);

      // External heading rename completes.
      window.dispatchEvent(new CustomEvent('inline-edit:saved', {
        detail: {
          entityType: 'resource',
          entityId: '71',
          field: 'name',
          value: '/new/a.jpg',
          previous: '/old/a.jpg',
          source: 'inline-edit',
          seq: 1,
        },
      }));

      // Underlying lightbox state updates to /new/a.jpg, while the focused dirty draft stays intact.
      expect(item.name).toBe('/new/a.jpg');
      expect(cachedDetails.Name).toBe('/new/a.jpg');
      expect(details.Name).toBe('/new/a.jpg');
      expect(input.value).toBe('/unsaved/draft.jpg');

      // Pressing Escape cancels cleanly to the newly committed /new/a.jpg with zero POSTs.
      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
      await Promise.resolve();
      expect(input.value).toBe('/new/a.jpg');
      expect(fetchSpy).not.toHaveBeenCalled();
    } finally {
      store.destroyExternalNameSync();
    }
  });

  it('does not let an older external heading event overwrite a pending or already-committed newer lightbox rename (R10-2)', async () => {
    let resolveLightbox!: (res: Response) => void;
    const fetchSpy = vi.fn().mockImplementationOnce(() => new Promise<Response>(r => { resolveLightbox = r; }));
    vi.stubGlobal('fetch', fetchSpy);

    const { store, details, item } = makeStore(72, '/old/a.jpg');
    const cachedDetails = { ID: 72, Name: '/old/a.jpg' };
    store.detailsCache.set(72, cachedDetails);
    store.installExternalNameSync();

    const input = document.createElement('input');
    input.type = 'text';
    input.id = 'lightbox-edit-name';
    document.body.appendChild(input);
    store.syncNameInput(input);

    try {
      // 1. Start a pending lightbox rename to /lightbox-newer/a.jpg (gets seq = 1).
      const pendingSave = store.updateName('/lightbox-newer/a.jpg');
      store.syncNameInput(input);
      expect(item.name).toBe('/lightbox-newer/a.jpg');
      expect(details.Name).toBe('/lightbox-newer/a.jpg');

      // While lightbox save is still pending, an external event arrives -> MUST NOT overwrite pending lightbox state.
      window.dispatchEvent(new CustomEvent('inline-edit:saved', {
        detail: {
          entityType: 'resource',
          entityId: '72',
          field: 'name',
          value: '/stale-during-pending/a.jpg',
          previous: '/old/a.jpg',
          source: 'inline-edit',
          seq: 1,
        },
      }));
      expect(item.name).toBe('/lightbox-newer/a.jpg');
      expect(details.Name).toBe('/lightbox-newer/a.jpg');
      expect(input.value).toBe('/lightbox-newer/a.jpg');

      // 2. Commit the lightbox rename.
      resolveLightbox(new Response('{}', { status: 200 }));
      await pendingSave;
      store.syncNameInput(input);
      expect(item.name).toBe('/lightbox-newer/a.jpg');
      expect(details.Name).toBe('/lightbox-newer/a.jpg');
      expect(store.detailsCache.get(72)?.Name).toBe('/lightbox-newer/a.jpg');

      // 3. An older external event (seq <= committed lightbox seq) arrives after commit -> MUST NOT overwrite.
      window.dispatchEvent(new CustomEvent('inline-edit:saved', {
        detail: {
          entityType: 'resource',
          entityId: '72',
          field: 'name',
          value: '/older-external/a.jpg',
          previous: '/old/a.jpg',
          source: 'inline-edit',
          seq: 1,
        },
      }));
      expect(item.name).toBe('/lightbox-newer/a.jpg');
      expect(details.Name).toBe('/lightbox-newer/a.jpg');
      expect(store.detailsCache.get(72)?.Name).toBe('/lightbox-newer/a.jpg');
      expect(input.value).toBe('/lightbox-newer/a.jpg');

      // 4. A genuinely newer external heading rename (seq > committed lightbox seq) DOES update lightbox.
      window.dispatchEvent(new CustomEvent('inline-edit:saved', {
        detail: {
          entityType: 'resource',
          entityId: '72',
          field: 'name',
          value: '/genuinely-newer-heading/a.jpg',
          previous: '/lightbox-newer/a.jpg',
          source: 'inline-edit',
          seq: 2,
        },
      }));
      expect(item.name).toBe('/genuinely-newer-heading/a.jpg');
      expect(details.Name).toBe('/genuinely-newer-heading/a.jpg');
      expect(store.detailsCache.get(72)?.Name).toBe('/genuinely-newer-heading/a.jpg');
      expect(input.value).toBe('/genuinely-newer-heading/a.jpg');
    } finally {
      store.destroyExternalNameSync();
    }
  });

  it('syncs open lightbox from a real delayed <inline-edit> heading rename end-to-end (R10-2)', async () => {
    let resolveHeading!: (res: Response) => void;
    const fetchSpy = vi.fn().mockImplementationOnce(() => new Promise<Response>(r => { resolveHeading = r; }));
    vi.stubGlobal('fetch', fetchSpy);

    document.body.innerHTML = `
      <h1 id="page-title">
        <inline-edit name="name" post="/v1/resource/editName?id=73" data-raw-name="/old/a.jpg" data-raw-name-json="&quot;/old/a.jpg&quot;" data-resource-path-heading="true">
          <span slot="display">/old/a.jpg</span>
        </inline-edit>
      </h1>
      <input id="lightbox-edit-name" type="text" />
    `;

    const { store, details, item } = makeStore(73, '/old/a.jpg');
    store.detailsCache.set(73, details);
    (window as unknown as { Alpine?: unknown }).Alpine = {
      store: (name: string) => (name === 'lightbox' ? store : undefined),
    };
    const lbInput = document.getElementById('lightbox-edit-name') as HTMLInputElement;
    store.syncNameInput(lbInput);

    try {
      const editor = document.querySelector('inline-edit')!;
      const root = editor.shadowRoot!;
      const pencil = root.querySelector('button')!;

      // 1. User starts heading rename -> POST pending.
      pencil.click();
      const headingInput = root.querySelector('input')!;
      headingInput.value = '/heading-committed/a.jpg';
      headingInput.dispatchEvent(new Event('input'));
      headingInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
      await vi.waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(1));

      // Lightbox currently holds the pre-rename /old/a.jpg.
      expect(item.name).toBe('/old/a.jpg');
      expect(details.Name).toBe('/old/a.jpg');
      expect(lbInput.value).toBe('/old/a.jpg');

      // 2. Heading rename completes -> bubbles inline-edit:saved to window -> updates open lightbox in place.
      resolveHeading(new Response('{}', { status: 200 }));
      await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

      expect(item.name).toBe('/heading-committed/a.jpg');
      expect(details.Name).toBe('/heading-committed/a.jpg');
      expect(store.detailsCache.get(73)?.Name).toBe('/heading-committed/a.jpg');
      expect(lbInput.value).toBe('/heading-committed/a.jpg');
    } finally {
      delete (window as unknown as { Alpine?: unknown }).Alpine;
    }
  });

  it('does not let a stale in-flight fetchResourceDetails response revert a heading rename committed mid-fetch (R10-2)', async () => {
    const { abortableFetch } = await import('../../index.js');
    let resolveDetailsGet!: (res: unknown) => void;
    vi.mocked(abortableFetch).mockImplementationOnce(() => ({
      abort: vi.fn(),
      ready: new Promise(resolve => { resolveDetailsGet = resolve; }),
    }));

    const { store, item } = makeStore(74, '/old/a.jpg');
    Object.assign(item, {
      hash: 'h74',
      viewUrl: '/v1/resource/view?id=74&v=h74',
      contentType: 'image/jpeg',
      width: 100,
      height: 100,
    });
    Object.assign(store, {
      resetZoom: vi.fn(),
      _armMediaLoad: vi.fn(),
      scheduleMediaCheck: vi.fn(),
    });
    store.resourceDetails = null;
    store.installExternalNameSync();

    try {
      // 1. Lightbox starts fetching /resource.json?id=74 while heading rename is still in flight.
      const fetchPromise = store.fetchResourceDetails(74, true);

      // 2. External heading rename commits /new/a.jpg before the GET resolves.
      window.dispatchEvent(new CustomEvent('inline-edit:saved', {
        detail: {
          entityType: 'resource',
          entityId: '74',
          field: 'name',
          value: '/new/a.jpg',
          previous: '/old/a.jpg',
          source: 'inline-edit',
          seq: 1,
        },
      }));
      expect(item.name).toBe('/new/a.jpg');

      // 3. Stale GET response arrives with pre-rename Name: '/old/a.jpg' and fresh Tags.
      resolveDetailsGet({
        ok: true,
        status: 200,
        json: async () => ({
          resource: {
            ID: 74,
            Name: '/old/a.jpg',
            Hash: 'h74',
            ContentType: 'image/jpeg',
            Tags: [{ ID: 9, Name: 'tag9' }],
          },
        }),
      });
      await fetchPromise;

      // Fresh Tags are populated, while Name stays at the newer /new/a.jpg everywhere.
      expect(store.resourceDetails?.Name).toBe('/new/a.jpg');
      expect(store.resourceDetails?.Tags).toEqual([{ ID: 9, Name: 'tag9' }]);
      expect(store.detailsCache.get(74)?.Name).toBe('/new/a.jpg');
      expect(store.items[0].name).toBe('/new/a.jpg');
    } finally {
      store.destroyExternalNameSync();
    }
  });

  it('updates a reopened viewer holding fresh item objects when a delayed lightbox rename resolves (R11-6)', async () => {
    let resolveDelayedSave!: (res: Response) => void;
    const fetchSpy = vi.fn().mockImplementationOnce(() => new Promise<Response>(r => { resolveDelayedSave = r; }));
    vi.stubGlobal('fetch', fetchSpy);

    const { store } = makeStore(75, '/before/old.jpg');

    // 1. Start a delayed lightbox rename POST.
    const pendingSave = store.updateName('/after/committed.jpg');
    await vi.waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(1));

    // 2. Close the viewer (bumping session, clearing cache & resourceDetails) and reopen
    //    the same resource, allocating brand-new items/parked items with the pre-commit name.
    store._session += 1;
    store.detailsCache.clear();
    store.resourceDetails = null;
    store.editPanelOpen = false;
    const reopenedItem = { id: 75, name: '/before/old.jpg' };
    const reopenedParkedItem = { id: 75, name: '/before/old.jpg' };
    store.items = [reopenedItem];
    (store as unknown as { _itemsBeforeStandalone: Array<{ id: number; name: string }> })._itemsBeforeStandalone = [reopenedParkedItem];
    store.currentIndex = 0;

    // Simulate reopened details state (e.g. reopened info panel holding pre-commit snapshot).
    const reopenedDetails = { ID: 75, Name: '/before/old.jpg' };
    store.resourceDetails = reopenedDetails;

    // 3. Delayed POST resolves -> reopened viewer's new items, parked items, cache, and resourceDetails ALL update.
    resolveDelayedSave(new Response('{}', { status: 200 }));
    await pendingSave;

    expect(store.getCurrentItem()?.name).toBe('/after/committed.jpg');
    expect(store.items[0].name).toBe('/after/committed.jpg');
    expect(reopenedParkedItem.name).toBe('/after/committed.jpg');
    expect(store.detailsCache.get(75)?.Name).toBe('/after/committed.jpg');
    expect(store.resourceDetails?.Name).toBe('/after/committed.jpg');
  });

  it('prevents an in-flight fetchResourceDetails on a reopened viewer from overwriting a delayed lightbox rename (R11-6)', async () => {
    const { abortableFetch } = await import('../../index.js');
    let resolveDelayedSave!: (res: Response) => void;
    let resolveReopenGet!: (res: unknown) => void;
    const fetchSpy = vi.fn().mockImplementationOnce(() => new Promise<Response>(r => { resolveDelayedSave = r; }));
    vi.stubGlobal('fetch', fetchSpy);
    vi.mocked(abortableFetch).mockImplementationOnce(() => ({
      abort: vi.fn(),
      ready: new Promise(resolve => { resolveReopenGet = resolve; }),
    }));

    const { store } = makeStore(76, '/before/old.jpg');
    Object.assign(store, {
      resetZoom: vi.fn(),
      _armMediaLoad: vi.fn(),
      scheduleMediaCheck: vi.fn(),
    });

    // 1. Start delayed lightbox rename.
    const pendingSave = store.updateName('/after/committed.jpg');
    await vi.waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(1));

    // 2. Close and reopen the viewer with a new item object (edit panel closed).
    store._session += 1;
    store.detailsCache.clear();
    store.resourceDetails = null;
    store.items = [{
      id: 76,
      name: '/before/old.jpg',
      hash: 'h76',
      viewUrl: '/v1/resource/view?id=76&v=h76',
      contentType: 'image/jpeg',
      width: 100,
      height: 100,
    }];
    store.currentIndex = 0;

    // 3. Start a details fetch on the reopened viewer while the save is still pending.
    const detailsFetch = store.fetchResourceDetails(76, true);

    // 4. Delayed lightbox save resolves first.
    resolveDelayedSave(new Response('{}', { status: 200 }));
    await pendingSave;
    expect(store.getCurrentItem()?.name).toBe('/after/committed.jpg');
    expect(store.detailsCache.get(76)?.Name).toBe('/after/committed.jpg');

    // 5. Stale GET response resolves with old name -> MUST NOT overwrite the committed lightbox name.
    resolveReopenGet({
      ok: true,
      status: 200,
      json: async () => ({
        resource: {
          ID: 76,
          Name: '/before/old.jpg',
          Hash: 'h76',
          ContentType: 'image/jpeg',
        },
      }),
    });
    await detailsFetch;

    expect(store.getCurrentItem()?.name).toBe('/after/committed.jpg');
    expect(store.items[0].name).toBe('/after/committed.jpg');
    expect(store.detailsCache.get(76)?.Name).toBe('/after/committed.jpg');
  });

  it('submits an explicitly edited lightbox rename back to original value A after an intervening heading commit B (R11-7)', async () => {
    const sentNames: string[] = [];
    const fetchSpy = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
      const value = String((init?.body as FormData).get('Name') ?? '');
      sentNames.push(value);
      return Promise.resolve(new Response('{}', { status: 200 }));
    });
    vi.stubGlobal('fetch', fetchSpy);

    const { store, details, item } = makeStore(77, '/orig/a.jpg');
    store.detailsCache.set(77, { ID: 77, Name: '/orig/a.jpg' });
    store.installExternalNameSync();

    const input = document.createElement('input');
    input.type = 'text';
    input.id = 'lightbox-edit-name';
    input.addEventListener('focus', () => store.beginNameEdit(input.value));
    input.addEventListener('input', () => store.markNameDraftDirty());
    input.addEventListener('blur', () => {
      void store.updateName(input.value);
      store.syncNameInput(input);
    });
    document.body.appendChild(input);
    store.syncNameInput(input);

    try {
      // 1. Focus #lightbox-edit-name on A and type draft C (dirty = true).
      input.focus();
      input.value = '/draft/c.jpg';
      input.dispatchEvent(new Event('input'));
      expect(store._nameDraftDirty).toBe(true);

      // 2. External heading rename commits B -> underlying store updates to B while draft C stays.
      window.dispatchEvent(new CustomEvent('inline-edit:saved', {
        detail: {
          entityType: 'resource',
          entityId: '77',
          field: 'name',
          value: '/external/b.jpg',
          previous: '/orig/a.jpg',
          source: 'inline-edit',
          seq: 1,
        },
      }));
      expect(details.Name).toBe('/external/b.jpg');
      expect(item.name).toBe('/external/b.jpg');
      expect(input.value).toBe('/draft/c.jpg');

      // 3. User explicitly types A back and blurs/submits -> MUST POST A (not silently discard!).
      input.value = '/orig/a.jpg';
      input.dispatchEvent(new Event('input'));
      input.blur();

      await vi.waitFor(() => expect(sentNames).toEqual(['/orig/a.jpg']));
      await vi.waitFor(() => expect(store.announce).toHaveBeenLastCalledWith('Name updated'));
      store.syncNameInput(input);

      expect(fetchSpy).toHaveBeenCalledTimes(1);
      expect(details.Name).toBe('/orig/a.jpg');
      expect(item.name).toBe('/orig/a.jpg');
      expect(store.detailsCache.get(77)?.Name).toBe('/orig/a.jpg');
      expect(input.value).toBe('/orig/a.jpg');

      // 4. Editing and returning to the ALREADY-committed value sends 0 extra POSTs.
      input.focus();
      input.value = '/temp/d.jpg';
      input.dispatchEvent(new Event('input'));
      input.value = '/orig/a.jpg';
      input.dispatchEvent(new Event('input'));
      input.blur();
      await Promise.resolve();
      expect(fetchSpy).toHaveBeenCalledTimes(1);
    } finally {
      store.destroyExternalNameSync();
    }
  });
});
