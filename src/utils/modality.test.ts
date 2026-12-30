// @vitest-environment happy-dom

import { afterEach, describe, expect, test } from 'vitest';
import { blockingModal, enclosingModals, refuseOverModal } from './modality.js';

afterEach(() => {
    document.body.innerHTML = '';
});

/**
 * A compare-page image comparison whose Help dialog lives in an open shadow root, like
 * y11n-image-compare's. `form`: 'native' (an open modal <dialog>) or 'fallback' (the
 * scripted `[aria-modal="true"]` form). happy-dom lays nothing out and has no `:modal`,
 * so the dialog is told it is painted and `:modal` follows the `open` attribute.
 */
function compareHelp(form: 'native' | 'fallback', open = true) {
    document.body.innerHTML = '<div class="compare-page"><div class="compare-image-slot" data-compare-image><y11n-image-compare></y11n-image-compare></div></div>';
    const host = document.querySelector('y11n-image-compare') as HTMLElement;
    const root = host.attachShadow({ mode: 'open' });
    root.innerHTML = '<div class="root"><button class="stage">stage</button></div><dialog><button class="close">Close</button></dialog>';
    const dialog = root.querySelector('dialog') as HTMLDialogElement;
    (dialog as any).checkVisibility = () => true;
    const matches = dialog.matches.bind(dialog);
    (dialog as any).matches = (sel: string) =>
        sel === ':modal' ? form === 'native' && dialog.hasAttribute('open') : matches(sel);
    if (open) {
        dialog.setAttribute('open', '');
        if (form === 'fallback') dialog.setAttribute('aria-modal', 'true');
    }
    return { host, root, dialog };
}

describe('blockingModal sees a Help dialog inside a shadow root', () => {
    for (const form of ['native', 'fallback'] as const) {
        test(`${form}: returned while focus is inside it`, () => {
            const { root, dialog } = compareHelp(form);
            (root.querySelector('.close') as HTMLElement).focus();
            expect(blockingModal()).toBe(dialog);
        });

        test(`${form}: returned while focus is on <body> (backdrop click)`, () => {
            const { dialog } = compareHelp(form);
            (document.activeElement as HTMLElement | null)?.blur();
            expect(blockingModal()).toBe(dialog);
        });

        test(`${form}: ignoreWithin excludes it through the host and through an outer ancestor`, () => {
            const { host, dialog } = compareHelp(form);
            expect(blockingModal(host)).toBeNull();
            expect(blockingModal(host.closest('.compare-page') as HTMLElement)).toBeNull();
            expect(blockingModal(dialog)).toBeNull();
        });
    }

    test('a closed Help does not block', () => {
        compareHelp('native', false);
        expect(blockingModal()).toBeNull();
    });

    test('a plugin y11n-image-compare outside the compare placeholder is not consulted unless focused', () => {
        document.body.innerHTML = '<y11n-image-compare></y11n-image-compare>';
        const host = document.querySelector('y11n-image-compare') as HTMLElement;
        const root = host.attachShadow({ mode: 'open' });
        root.innerHTML = '<dialog open aria-modal="true"></dialog>';
        (root.querySelector('dialog') as any).checkVisibility = () => true;
        expect(blockingModal()).toBeNull();
    });

    test('document modals still block, and the existing scan keeps ignoreWithin', () => {
        document.body.innerHTML = '<div id="m" role="dialog" aria-modal="true"><input></div>';
        const m = document.getElementById('m') as HTMLElement;
        (m as any).checkVisibility = () => true;
        expect(blockingModal()).toBe(m);
        expect(blockingModal(m)).toBeNull();
    });

    test('the refusal notice inside a shadow-root dialog carries its own styles', async () => {
        const { dialog } = compareHelp('native');
        refuseOverModal(dialog, 'Close Help first to open Search.');
        const notice = dialog.querySelector('[data-modal-refusal]') as HTMLElement;
        expect(notice.getAttribute('role')).toBe('status');
        expect(notice.style.position).toBe('sticky');
        await new Promise((r) => setTimeout(r, 80));
        expect(notice.textContent).toBe('Close Help first to open Search.');
    });
});

describe('enclosingModals', () => {
    test('names the open dialogs an element stands in, innermost first, across a shadow root', () => {
        document.body.innerHTML = `
            <div id="closed" aria-modal="true" style="display:none"><button id="hidden"></button></div>
            <div id="outer" aria-modal="true"><section><div id="inner" aria-modal="true"><x-host></x-host></div></section></div>
            <button id="page"></button>`;
        const root = document.querySelector('x-host')!.attachShadow({ mode: 'open' });
        root.innerHTML = '<button></button>';
        expect(enclosingModals(root.querySelector('button')).map((el) => el.id)).toEqual(['inner', 'outer']);
        expect(enclosingModals(document.getElementById('page'))).toEqual([]);
        expect(enclosingModals(document.getElementById('hidden'))).toEqual([]);
        expect(enclosingModals(null)).toEqual([]);
    });
});
