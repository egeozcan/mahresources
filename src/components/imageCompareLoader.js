/**
 * Mounts the `<y11n-image-compare>` component on the compare page (ADR 0012).
 *
 * `templates/partials/compareImage.tpl` renders no custom element. It renders a
 * plain placeholder whose attributes hold the escaped inputs: two to six version
 * ids and their titles. This loader imports the package as its own chunk, only when
 * such a placeholder exists, and mounts the component into it only after checking
 * that the registered `y11n-image-compare` is the package's own class. A plugin
 * script may register the tag first, and the package silently keeps an existing
 * registration; an element created then would paint the plugin's UI. In that case
 * no element is created and the placeholder's fallback shows instead.
 *
 * The sequence per placeholder is fixed: import, verify the registration, create
 * the element and its figures with DOM setters (never HTML strings), bind the
 * banner listener, insert, then read `diffSummary`. No event before the listener
 * exists can write the banner, and the listener accepts only events whose
 * `composedPath()[0]` is that element, so a bubbling `y11n-diff-change` from a
 * descendant is ignored.
 *
 * The mount is tied to the DOM. Paste/drop upload morphs `.main`, which removes
 * the client-mounted element when the incoming markup holds only the placeholder.
 * One MutationObserver watches the document: a placeholder that appears is
 * mounted (all sharing one import), and a mounted element that leaves is
 * disposed, clearing the banner.
 */

const TAG = 'y11n-image-compare';
const SLOT_SELECTOR = '.compare-page .compare-image-slot[data-compare-image]';
const FILE_URL = '/v1/resource/version/file?versionId=';

/** What y11n-image-compare shows at once */
const MAX_IMAGES = 6;

/**
 * Valid placeholder inputs, or null. The set must be whole: versions and titles
 * numbered 1 to N with no gap, 2 ≤ N ≤ 6. A broken set is refused rather than
 * mounted as the valid prefix it starts with.
 */
function readSlot(slot) {
    const numbers = new Set();
    for (const { name } of slot.attributes) {
        const m = /^data-(?:version|title)-(\d+)$/.exec(name);
        if (m) numbers.add(Number(m[1]));
    }
    const count = numbers.size;
    if (count < 2 || count > MAX_IMAGES) return null;
    const versions = [];
    const titles = [];
    for (let i = 1; i <= count; i++) {
        const version = slot.getAttribute(`data-version-${i}`);
        const title = slot.getAttribute(`data-title-${i}`);
        if (!/^\d+$/.test(version ?? '') || title === null) return null;
        versions.push(version);
        titles.push(title);
    }
    return {
        versions,
        titles,
        label: slot.getAttribute('data-label') || 'Image comparison',
    };
}

/**
 * The pair a Changed Pixels result describes, by title, for a comparison of more
 * than two; null for a pair, where the banner needs no names. Read from the
 * result itself, never from a selection event: Toggle's displayed image is not
 * necessarily Base.
 */
function pairOf(detail, titles) {
    if (titles.length <= 2) return null;
    const base = titles[detail?.baseIndex];
    const compare = titles[detail?.compareIndex];
    return base !== undefined && compare !== undefined ? `${base} vs ${compare}` : null;
}

function buildFigure(doc, versionId, title) {
    const figure = doc.createElement('figure');
    const img = doc.createElement('img');
    img.setAttribute('src', FILE_URL + versionId);
    img.setAttribute('alt', title);
    const caption = doc.createElement('figcaption');
    caption.textContent = title;
    figure.append(img, caption);
    return figure;
}

/**
 * The failure notice: written into the placeholder's status paragraph, which is
 * present and empty from the first render so the words are announced. Download
 * links sit beside it, because the file route serves an attachment.
 */
function showFailure(doc, slot, inputs) {
    const status = slot.querySelector('.compare-image-failure');
    const message = 'The image comparison could not load.';
    // Only writes what is missing, so re-showing after a morph never loops the observer
    if (status && status.textContent !== message) status.textContent = message;
    if (!inputs || slot.querySelector('.compare-image-downloads')) return;
    const links = doc.createElement('p');
    links.className = 'compare-image-downloads';
    inputs.versions.forEach((id, i) => {
        const a = doc.createElement('a');
        a.setAttribute('href', FILE_URL + id);
        a.textContent = `Download ${inputs.titles[i]}`;
        links.append(a);
    });
    slot.append(links);
}

/**
 * Starts the loader. `writeLabel(label|null, pair|null)` receives Changed
 * Pixels: the component's settled `label` while it is `ready`, null for `stale`,
 * `unavailable`, or a host that went away. `pair` names the measured Base and
 * Compare ("A vs B") when more than two images are compared.
 *
 * Returns a function that stops observing (tests).
 */
/**
 * @param {Document} [doc]
 * @param {() => Promise<any>} [importer]
 * @param {(label: string | null, pair: string | null) => void} [writeLabel]
 * @returns {() => void}
 */
export function loadImageCompare(doc = document, importer = () => import('y11n-image-compare'), writeLabel = () => {}) {
    /** placeholder → its mounted element */
    const mounted = new Map();
    /** placeholders with a mount in flight */
    const pending = new WeakSet();
    /**
     * Placeholders that showed the fallback. Writing the notice is itself a DOM mutation, so
     * without this the observer would retry the mount forever. A morph that empties the notice
     * gets it back (from the slot's current attributes).
     */
    const failed = new WeakSet();
    let modulePromise = null;
    let failedImport = false;

    const ensureImport = () => {
        if (!modulePromise) {
            modulePromise = Promise.resolve()
                .then(importer)
                .catch((err) => {
                    failedImport = true;
                    console.error('The image comparison component could not load.', err);
                    return null;
                });
        }
        return modulePromise;
    };

    const dispose = (slot) => {
        const el = mounted.get(slot);
        mounted.delete(slot);
        if (el) el.remove();
        writeLabel(null, null);
    };

    const mount = async (slot) => {
        if (mounted.has(slot) || pending.has(slot)) return;
        const inputs = readSlot(slot);
        if (!inputs) {
            failed.add(slot);
            showFailure(doc, slot, null);
            return;
        }
        pending.add(slot);
        const mod = await ensureImport();
        pending.delete(slot);
        // Removed while the import was pending: never mounted
        if (!slot.isConnected || mounted.has(slot)) return;
        // A morph during the import may have updated the attributes: use what is there now
        const current = readSlot(slot);
        if (!current) {
            failed.add(slot);
            showFailure(doc, slot, null);
            return;
        }
        Object.assign(inputs, current);
        if (!mod || failedImport) {
            failed.add(slot);
            showFailure(doc, slot, inputs);
            return;
        }
        const registry = doc.defaultView?.customElements;
        const Exported = mod.Y11nImageCompare;
        if (!registry || !Exported || registry.get(TAG) !== Exported) {
            console.error(
                `<${TAG}> is registered by another script, not by the y11n-image-compare package; the image comparison is not shown.`,
            );
            failed.add(slot);
            showFailure(doc, slot, inputs);
            return;
        }

        const el = doc.createElement(TAG);
        el.setAttribute('theme', 'light');
        el.setAttribute('measure-diff', '');
        el.setAttribute('fit', 'none');
        el.setAttribute('fit-reference', 'largest');
        el.setAttribute('label', inputs.label);
        el.append(...inputs.versions.map((version, i) => buildFigure(doc, version, inputs.titles[i])));
        const titles = inputs.titles.slice();
        el.addEventListener('y11n-diff-change', (e) => {
            if (e.composedPath()[0] !== el || mounted.get(slot) !== el) return;
            const detail = e.detail;
            if (detail && detail.status === 'ready') writeLabel(detail.label, pairOf(detail, titles));
            else writeLabel(null, null);
        });
        mounted.set(slot, el);
        slot.append(el);
        const summary = el.diffSummary;
        if (summary && summary.status === 'ready') writeLabel(summary.label, pairOf(summary, titles));
    };

    const scan = () => {
        for (const [slot, el] of [...mounted]) {
            if (!slot.isConnected || !el.isConnected || el.parentNode !== slot) dispose(slot);
        }
        // The compare page renders one placeholder; only the first owns the banner, so a copy of
        // the markup elsewhere (a plugin slot) can neither mount a second writer nor clear it
        const slot = doc.querySelector(SLOT_SELECTOR);
        if (!slot) return;
        if (failed.has(slot)) showFailure(doc, slot, readSlot(slot));
        else if (!mounted.has(slot)) void mount(slot);
    };

    scan();
    let observer = null;
    const MO = doc.defaultView?.MutationObserver;
    if (typeof MO === 'function') {
        observer = new MO(scan);
        observer.observe(doc.documentElement, { childList: true, subtree: true });
    }
    return () => observer?.disconnect();
}
