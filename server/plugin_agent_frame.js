// The review frame of a plugin's AI request. This document is sandboxed: the page around it
// can neither read it nor press its button. It hands out a one-time token when a person presses
// Send, and only while the window looks as it should
// (docs/plans/2026-12-30-plugin-agent.md, "The review window").
(() => {
    'use strict';
    const page = window.parent;
    // The document's own origin is opaque; its address is that of the page.
    const pageOrigin = location.origin;
    const one = (selector) => document.querySelector(selector);
    const all = (selector) => [...document.querySelectorAll(selector)];
    const { body } = document;
    const post = (type, more) => page.postMessage({ mahAgent: 1, type, ...more }, pageOrigin);
    const said = one('[data-said]');
    // A browser refuses the focus to a frame the person has not been in yet. The page around
    // it moves the focus here once this document is loaded, and then it goes on to its place.
    const focus = (element) => {
        if (document.hasFocus()) element.focus();
        else addEventListener('focus', () => element.focus({ preventScroll: true }), { once: true });
    };

    // Which destination, and what it alone gets

    const to = one('[data-to]');
    const chosen = () => (to?.tagName === 'SELECT' ? to.selectedOptions[0] : to);
    const choose = () => {
        const provider = to.tagName === 'SELECT' ? to.value : to.dataset.value;
        for (const name of all('[data-name]')) if (name.tagName === 'SPAN' && name !== to) name.textContent = chosen().dataset.name;
        for (const part of all('[data-for]')) part.hidden = part.dataset.for !== provider;
    };
    if (to?.tagName === 'SELECT') {
        to.addEventListener('change', choose);
        choose();
    }

    // Long texts and pictures

    for (const text of all('[data-long]')) {
        const { length } = [...text.textContent];
        if (length <= 600 && text.textContent.split('\n').length <= 8) continue;
        const more = document.createElement('button');
        more.type = 'button';
        more.className = 'more';
        const fold = (folded) => {
            text.classList.toggle('folded', folded);
            more.setAttribute('aria-expanded', String(!folded));
            more.textContent = folded ? `Show all ${length.toLocaleString('en')} characters` : 'Show less';
        };
        more.addEventListener('click', () => fold(!text.classList.contains('folded')));
        fold(true);
        text.append(more);
    }
    for (const picture of all('[data-picture]')) {
        picture.addEventListener('click', () => picture.setAttribute('aria-expanded', String(picture.getAttribute('aria-expanded') !== 'true')));
    }

    // Waiting

    let started = 0;
    const wait = (seconds) => {
        body.dataset.state = 'sending';
        // It has gone out to this one.
        if (to?.tagName === 'SELECT') to.disabled = true;
        for (const row of all('[data-row]')) row.hidden = row.dataset.row !== 'sending';
        // What became of an earlier try is over.
        for (const outcome of all('.outcome')) outcome.hidden = true;
        focus(one('[data-waiting]'));
        said.textContent = `Sent to ${chosen()?.dataset.name ?? 'the AI'}. Waiting for the answer.`;
        started = Date.now() - seconds * 1000;
        const count = one('[data-count]');
        let told = Math.floor(seconds / 30);
        const tick = () => {
            const now = Math.floor((Date.now() - started) / 1000);
            count.textContent = `${now} s`;
            if (Math.floor(now / 30) > told) {
                told = Math.floor(now / 30);
                said.textContent = `Still waiting, ${now} seconds.`;
            }
        };
        tick();
        setInterval(tick, 1000);
    };

    // Send is armed only while this window is large enough, in view, uncovered, and what it is
    // about has been seen, all of it for a moment without a change.

    const send = one('[data-send]');
    const why = one('[data-why]');
    if (send) {
        const hint = why.textContent;
        const SETTLE_MS = 600;
        const unseen = new Set(all('[data-must-see]'));
        let ratio = 0;
        let covered = false;
        let timer = 0;
        const objection = () => {
            if (innerWidth < 120 || innerHeight < 120 || innerWidth * devicePixelRatio < 240 || innerHeight * devicePixelRatio < 200) {
                return 'This window is too small to show what is sent.';
            }
            if (covered) return 'Something lies over this window.';
            if (ratio < 0.98) return 'Part of this window is out of view.';
            if (unseen.size > 0) return 'Scroll down to see what is sent.';
            return '';
        };
        const settle = () => {
            clearTimeout(timer);
            const reason = objection();
            if (send.getAttribute('aria-disabled') !== 'true') send.setAttribute('aria-disabled', 'true');
            if (why.textContent !== (reason || hint)) why.textContent = reason || hint;
            if (!reason) timer = setTimeout(() => send.setAttribute('aria-disabled', 'false'), SETTLE_MS);
        };
        const whole = new IntersectionObserver((entries) => {
            const entry = entries.at(-1);
            const nowCovered = entry.isVisible === false && entry.intersectionRatio > 0;
            if (entry.intersectionRatio === ratio && nowCovered === covered) return;
            const before = objection();
            ratio = entry.intersectionRatio;
            covered = nowCovered;
            if (objection() !== before || ratio < 0.98) settle();
        }, { threshold: [0, 0.25, 0.5, 0.75, 0.9, 0.98, 1], trackVisibility: true, delay: 100 });
        whole.observe(document.documentElement);
        // The row with Send lies over the end of the content. Not every browser says what it covers.
        const foot = one('[data-row="ready"]');
        const behindTheRow = (part) => part.getBoundingClientRect().top > Math.min(innerHeight, foot.getBoundingClientRect().top) - 12;
        const parts = new IntersectionObserver((entries) => {
            for (const entry of entries) {
                if (behindTheRow(entry.target)) continue;
                // Half of it, or half a window full of it where it is longer than that.
                const enough = entry.intersectionRatio >= 0.5 || entry.intersectionRect.height >= innerHeight / 2;
                if (!entry.isIntersecting || !enough || entry.isVisible === false) continue;
                unseen.delete(entry.target);
                parts.unobserve(entry.target);
            }
            settle();
        }, { threshold: [0, 0.1, 0.2, 0.3, 0.4, 0.5, 1], trackVisibility: true, delay: 100 });
        for (const part of unseen) parts.observe(part);
        one('[data-sheet]').addEventListener('scroll', () => {
            for (const part of unseen) {
                if (behindTheRow(part)) continue;
                parts.unobserve(part);
                parts.observe(part);
            }
        }, { passive: true });
        addEventListener('resize', () => {
            // What was in view and is now below it has to be seen again.
            for (const part of all('[data-must-see]')) {
                if (unseen.has(part) || !behindTheRow(part)) continue;
                unseen.add(part);
                parts.observe(part);
            }
            settle();
        });
        settle();

        send.addEventListener('click', (event) => {
            if (!event.isTrusted || body.dataset.state !== 'ready') return;
            if (send.getAttribute('aria-disabled') === 'true') {
                said.textContent = '';
                requestAnimationFrame(() => { said.textContent = objection() || 'One moment.'; });
                return;
            }
            const { token } = chosen().dataset;
            wait(0);
            post('send', { token });
        });
    }

    // Everything else that can be pressed, and what the page says

    const leave = () => post(body.dataset.state === 'sending' ? 'stop' : 'cancel');
    for (const button of all('[data-post]')) {
        button.addEventListener('click', (event) => {
            if (!event.isTrusted) return;
            if (button.dataset.post === 'finish') {
                button.setAttribute('aria-disabled', 'true');
                said.textContent = 'Trying again.';
            }
            if (button.dataset.post === 'stop') said.textContent = 'Stopping.';
            post(button.dataset.post);
        });
    }
    addEventListener('keydown', (event) => {
        if (event.key !== 'Escape') return;
        event.preventDefault();
        const open = one('[data-picture][aria-expanded="true"]');
        if (open) {
            open.setAttribute('aria-expanded', 'false');
            open.focus();
        } else leave();
    });
    addEventListener('message', (event) => {
        if (event.source !== page || event.origin !== pageOrigin || event.data?.mahAgent !== 1) return;
        if (event.data.type === 'sending' && body.dataset.state === 'ready') wait(0);
        if (event.data.type === 'stopped' && said) said.textContent = 'Stopping.';
    });

    // As high as its content, where the page has the room

    const main = one('main');
    new ResizeObserver(() => post('resize', { height: main.offsetHeight })).observe(main);

    if (body.dataset.state === 'sending') wait(Number(body.dataset.seconds) || 0);
    else if (one('[data-focus]')) focus(one('[data-focus]'));
    post('state', { state: body.dataset.state });
})();
