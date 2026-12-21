/**
 * Client-side mirror of server/template_handlers/template_filters/resource_name_path.go.
 * Used when an inline rename updates a resource's name in place so clickable path
 * segments stay in sync without a page reload, and to expand collapsed deep paths.
 */

const MAX_VISIBLE_PATH_SEGMENTS = 6;
const HEAD_VISIBLE_PATH_SEGMENTS = 2;
const TAIL_VISIBLE_PATH_SEGMENTS = 2;
const MAX_ARIA_PREFIX_RUNES = 160;
const MAX_EXPAND_CHUNK = 64;

const _resourceNameQueues = new Map();
const _committedResourceNames = new Map();
let _resourceNameSeq = 0;

export function nextResourceNameMutationSeq() {
    return ++_resourceNameSeq;
}

export function seedCommittedResourceName(resourceId, name) {
    if (resourceId == null || resourceId === '') return;
    const key = String(resourceId);
    if (!_committedResourceNames.has(key)) {
        _committedResourceNames.set(key, name);
    }
}

export function recordCommittedResourceName(resourceId, name) {
    if (resourceId == null || resourceId === '') return;
    _committedResourceNames.set(String(resourceId), name);
}

export function getCommittedResourceName(resourceId, fallback) {
    const key = String(resourceId ?? '');
    return _committedResourceNames.has(key) ? _committedResourceNames.get(key) : fallback;
}

export function enqueueResourceNameMutation(resourceId, task) {
    const key = String(resourceId ?? '');
    const run = () => {
        try {
            return Promise.resolve(task());
        } catch (err) {
            return Promise.reject(err);
        }
    };
    const prev = _resourceNameQueues.get(key);
    const next = prev ? prev.then(run, run) : run();
    const clear = () => {
        if (_resourceNameQueues.get(key) === cleanup) {
            _resourceNameQueues.delete(key);
            _committedResourceNames.delete(key);
        }
    };
    const cleanup = next.then(clear, clear);
    _resourceNameQueues.set(key, cleanup);
    return next;
}

export function resetResourceNameMutationQueues() {
    _resourceNameQueues.clear();
    _committedResourceNames.clear();
    _resourceNameSeq = 0;
}

function isASCIIAlpha(ch) {
    return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z');
}

function isAllASCIIDigits(s) {
    if (!s) return false;
    for (let i = 0; i < s.length; i++) {
        const c = s[i];
        if (c < '0' || c > '9') return false;
    }
    return true;
}

function isURLScheme(s) {
    if (!s || !isASCIIAlpha(s[0])) return false;
    for (let i = 1; i < s.length; i++) {
        const c = s[i];
        if (!(isASCIIAlpha(c) || (c >= '0' && c <= '9') || c === '+' || c === '-' || c === '.')) {
            return false;
        }
    }
    return true;
}

function looksLikeFilename(s) {
    const dot = s.lastIndexOf('.');
    if (dot <= 0 || dot === s.length - 1) return false;
    const ext = s.slice(dot + 1);
    if (ext.length > 10) return false;
    let hasLetter = false;
    for (let i = 0; i < ext.length; i++) {
        const c = ext[i];
        if (isASCIIAlpha(c)) {
            hasLetter = true;
        } else if (c < '0' || c > '9') {
            return false;
        }
    }
    return hasLetter;
}

function canonicalResourceListPath(basePath) {
    let cleaned = typeof basePath === 'string' ? basePath : '';
    if (cleaned.endsWith('.body')) cleaned = cleaned.slice(0, -5);
    if (cleaned.endsWith('.json')) cleaned = cleaned.slice(0, -5);
    if (!cleaned || !cleaned.startsWith('/resources')) {
        return '/resources';
    }
    return cleaned;
}

function buildPrefixHref(basePath, baseQuery, prefix) {
    const cleanPath = canonicalResourceListPath(basePath);
    if (!baseQuery) {
        return `${cleanPath}?NamePrefix=${encodeURIComponent(prefix)}`;
    }
    const params = new URLSearchParams(baseQuery);
    for (const key of [...params.keys()]) {
        const lower = key.toLowerCase();
        if (lower === 'nameprefix' || lower === 'page' || lower === 'maxresults') {
            params.delete(key);
        }
    }
    params.set('NamePrefix', prefix);
    params.sort();
    return `${cleanPath}?${params.toString()}`;
}

function truncateMiddleRunes(s, maxLen) {
    if (maxLen <= 0 || s.length <= maxLen) return s;
    const runes = Array.from(s);
    if (runes.length <= maxLen) return s;
    const head = Math.floor((maxLen - 1) / 2);
    const tail = maxLen - 1 - head;
    return `${runes.slice(0, head).join('')}…${runes.slice(runes.length - tail).join('')}`;
}

const ALL_BLANK_OR_INVISIBLE_RE = /^[\s\p{Cf}\p{Cc}\p{Default_Ignorable_Code_Point}\u2800]+$/u;
const HAS_INVISIBLE_RE = /[\p{Cf}\p{Default_Ignorable_Code_Point}\u2800]/u;
const NON_WS_CONTROL_RE = /[\p{Cc}]/u;

export function blankPathDisplayLabel(s) {
    if (!s || !ALL_BLANK_OR_INVISIBLE_RE.test(s)) return '';
    if (/^ +$/.test(s)) return '(space)';
    if (HAS_INVISIBLE_RE.test(s) || NON_WS_CONTROL_RE.test(s.replace(/[\t\n\v\f\r\u0085]/g, ''))) {
        return '(invisible)';
    }
    return '(whitespace)';
}

export function formatSegmentAriaLabel(segText, prefix) {
    return `${segText} — resources starting with ${truncateMiddleRunes(prefix, MAX_ARIA_PREFIX_RUNES)}`;
}

export function formatLeafAriaLabel(leafText, fullName) {
    return `${leafText} — ${truncateMiddleRunes(fullName, MAX_ARIA_PREFIX_RUNES)}`;
}

export function formatOpenAriaLabel(fullName) {
    return `Open ${truncateMiddleRunes(fullName, MAX_ARIA_PREFIX_RUNES)}`;
}

export function parseResourceNamePath(name) {
    if (!name || /[\n\r\t\0]/.test(name)) return null;

    const hasSlash = name.includes('/');
    const hasBackslash = name.includes('\\');
    if (hasSlash === hasBackslash) return null;

    const sep = hasBackslash ? '\\' : '/';

    const tokens = [];
    let pos = 0;
    let isAbsSlash = false;
    let isURL = false;
    let isUNC = false;
    let isWinDrive = false;

    if (sep === '/') {
        const schemeIdx = name.indexOf('://');
        if (schemeIdx > 0 && isURLScheme(name.slice(0, schemeIdx))) {
            isURL = true;
            pos = schemeIdx + 3;
            tokens.push({ text: name.slice(0, pos), prefix: '', isSep: true });
        } else if (name[0] === '/') {
            isAbsSlash = true;
        }
    } else if (name.startsWith('\\\\')) {
        isUNC = true;
        pos = 2;
        tokens.push({ text: name.slice(0, pos), prefix: '', isSep: true });
    } else if (name.length >= 3 && isASCIIAlpha(name[0]) && name[1] === ':' && name[2] === '\\') {
        isWinDrive = true;
    }

    if (!isAbsSlash && !isURL && !isUNC && !isWinDrive) {
        if (name.includes(' ' + sep) || name.includes(sep + ' ')) return null;
    }

    let pathEnd = name.length;
    if (isURL) {
        for (let i = pos; i < name.length; i++) {
            if (name[i] === '?' || name[i] === '#') {
                pathEnd = i;
                break;
            }
        }
    }

    let clickableCount = 0;
    while (pos < pathEnd) {
        if (name[pos] === sep) {
            let sepEnd = pos;
            while (sepEnd < pathEnd && name[sepEnd] === sep) sepEnd++;
            tokens.push({ text: name.slice(pos, sepEnd), prefix: '', isSep: true });
            pos = sepEnd;
            continue;
        }
        let end = pos;
        while (end < pathEnd && name[end] !== sep) end++;
        if (end < pathEnd && name[end] === sep) {
            clickableCount++;
            tokens.push({ text: name.slice(pos, end), prefix: name.slice(0, end + 1), isSep: false });
            pos = end;
        } else {
            tokens.push({ text: name.slice(pos), prefix: '', isSep: false });
            pos = name.length;
        }
    }
    if (pos < name.length) {
        tokens.push({ text: name.slice(pos), prefix: '', isSep: false });
    }

    if (clickableCount === 0) return null;
    if (isAbsSlash || isURL || isUNC || isWinDrive) return tokens;
    if (name.endsWith(sep)) return tokens;

    // Exclude unanchored pure-numeric dates and ratios like "2026/12/21" or "1/2/3".
    let allNumeric = true;
    for (const tok of tokens) {
        if (!tok.isSep && !isAllASCIIDigits(tok.text)) {
            allNumeric = false;
            break;
        }
    }
    if (allNumeric) return null;

    if (clickableCount >= 2) return tokens;

    let firstSeg = '';
    let lastLeaf = '';
    for (const tok of tokens) {
        if (!tok.isSep && !firstSeg) firstSeg = tok.text;
        if (!tok.isSep && !tok.prefix) lastLeaf = tok.text;
    }
    if (firstSeg === '.' || firstSeg === '..' || firstSeg === '~' || looksLikeFilename(lastLeaf)) {
        return tokens;
    }
    return null;
}

function isRepeatedSeparatorRun(s) {
    if (!s || s.length <= 2) return false;
    const first = s[0];
    if (first !== '/' && first !== '\\') return false;
    for (let i = 1; i < s.length; i++) {
        if (s[i] !== first) return false;
    }
    return true;
}

function createSeparatorSpan(text) {
    const sep = document.createElement('span');
    if (isRepeatedSeparatorRun(text)) {
        sep.className = 'resource-name-path-sep resource-name-path-sep--run';
        sep.title = truncateMiddleRunes(text, MAX_ARIA_PREFIX_RUNES);
    } else {
        sep.className = 'resource-name-path-sep';
    }
    sep.textContent = text;
    return sep;
}

function createSegmentLink(basePath, baseQuery, text, prefix) {
    const link = document.createElement('a');
    link.href = buildPrefixHref(basePath, baseQuery, prefix);
    const blankLabel = blankPathDisplayLabel(text);
    const displayText = blankLabel || text;
    link.className = blankLabel
        ? 'resource-name-path-link resource-name-path-blank-seg'
        : 'resource-name-path-link';
    link.setAttribute('aria-label', formatSegmentAriaLabel(displayText, prefix));
    link.textContent = displayText;
    return link;
}

function createExpandButton({ rawPath, basePath, baseQuery, start, end }) {
    const hiddenCount = end - start;
    const revealCount = Math.min(hiddenCount, MAX_EXPAND_CHUNK);
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'resource-name-path-expand';
    btn.dataset.pathExpand = rawPath;
    btn.dataset.pathBase = canonicalResourceListPath(basePath);
    if (baseQuery) {
        btn.dataset.pathQuery = baseQuery;
    }
    btn.dataset.pathStart = String(start);
    btn.dataset.pathEnd = String(end);
    btn.setAttribute('aria-expanded', 'false');
    let ariaLabel;
    if (hiddenCount > revealCount) {
        ariaLabel = `Show ${revealCount} more of ${hiddenCount} hidden path segments`;
    } else if (revealCount === 1) {
        ariaLabel = 'Show 1 more hidden path segment';
    } else {
        ariaLabel = `Show ${revealCount} more hidden path segments`;
    }
    btn.setAttribute('aria-label', ariaLabel);
    btn.textContent = `Show ${revealCount} more`;
    return btn;
}

export function renderResourceNamePath(container, name) {
    const tokens = parseResourceNamePath(name);
    if (!tokens) {
        container.textContent = name;
        return;
    }

    const clickableIndices = [];
    for (let i = 0; i < tokens.length; i++) {
        if (tokens[i].prefix) clickableIndices.push(i);
    }

    const collapse = clickableIndices.length > MAX_VISIBLE_PATH_SEGMENTS;
    const hideStartClick = collapse ? HEAD_VISIBLE_PATH_SEGMENTS : 0;
    const hideEndClick = collapse ? clickableIndices.length - TAIL_VISIBLE_PATH_SEGMENTS : 0;
    const hideStartTok = collapse ? clickableIndices[hideStartClick] : -1;
    const hideEndTok = collapse ? clickableIndices[hideEndClick - 1] : -1;

    const wrapper = document.createElement('span');
    wrapper.className = 'resource-name-path';
    for (let i = 0; i < tokens.length; i++) {
        if (collapse && i === hideStartTok) {
            wrapper.appendChild(createExpandButton({
                rawPath: name,
                basePath: '/resources',
                baseQuery: '',
                start: hideStartClick,
                end: hideEndClick,
            }));
            i = hideEndTok;
            continue;
        }

        const tok = tokens[i];
        if (tok.prefix) {
            wrapper.appendChild(createSegmentLink('/resources', '', tok.text, tok.prefix));
        } else if (tok.isSep) {
            wrapper.appendChild(createSeparatorSpan(tok.text));
        } else {
            const leaf = document.createElement('span');
            const blankLabel = blankPathDisplayLabel(tok.text);
            leaf.className = blankLabel
                ? 'resource-name-path-leaf resource-name-path-blank-seg'
                : 'resource-name-path-leaf';
            leaf.textContent = blankLabel || tok.text;
            wrapper.appendChild(leaf);
        }
    }
    container.replaceChildren(wrapper);
}

export function expandPathSegments(btn) {
    const rawPath = btn.dataset.pathExpand;
    if (!rawPath) return false;
    const tokens = parseResourceNamePath(rawPath);
    if (!tokens) return false;

    const clickableIndices = [];
    for (let i = 0; i < tokens.length; i++) {
        if (tokens[i].prefix) clickableIndices.push(i);
    }

    const start = Number.parseInt(btn.dataset.pathStart ?? '', 10);
    const end = Number.parseInt(btn.dataset.pathEnd ?? '', 10);
    if (!Number.isInteger(start) || !Number.isInteger(end) || start < 0 || end <= start || end > clickableIndices.length) {
        return false;
    }

    const basePath = canonicalResourceListPath(btn.dataset.pathBase);
    const baseQuery = btn.dataset.pathQuery || '';
    const chunkEnd = Math.min(end, start + MAX_EXPAND_CHUNK);
    const tokStart = clickableIndices[start];
    const tokEndExclusive = chunkEnd < end
        ? clickableIndices[chunkEnd]
        : clickableIndices[end - 1] + 1;

    const fragment = document.createDocumentFragment();
    let firstLink = null;
    for (let i = tokStart; i < tokEndExclusive; i++) {
        const tok = tokens[i];
        if (tok.prefix) {
            const link = createSegmentLink(basePath, baseQuery, tok.text, tok.prefix);
            if (!firstLink) firstLink = link;
            fragment.appendChild(link);
        } else if (tok.isSep) {
            fragment.appendChild(createSeparatorSpan(tok.text));
        }
    }

    if (chunkEnd < end) {
        fragment.appendChild(createExpandButton({
            rawPath,
            basePath,
            baseQuery,
            start: chunkEnd,
            end,
        }));
    }

    const dirsContainer = btn.closest('.resource-name-path-dirs');
    if (dirsContainer) {
        dirsContainer.dataset.pathExpanded = 'true';
    }
    btn.replaceWith(fragment);
    firstLink?.focus();
    return true;
}

function escapeAttrValue(value) {
    if (typeof CSS !== 'undefined' && typeof CSS.escape === 'function') {
        return CSS.escape(value);
    }
    return String(value).replace(/["\\]/g, '\\$&');
}

function getOpenPathPopovers() {
    if (typeof document === 'undefined' || typeof document.querySelectorAll !== 'function') {
        return [];
    }
    try {
        const nativeOpen = [...document.querySelectorAll('.resource-name-path-popover:popover-open')];
        if (nativeOpen.length > 0) {
            return nativeOpen;
        }
        if (typeof HTMLElement !== 'undefined' && typeof HTMLElement.prototype.showPopover === 'function') {
            return [];
        }
    } catch {
        // Unsupported :popover-open pseudo-class in older engines or test DOMs.
    }
    return [...document.querySelectorAll('.resource-name-path-popover')].filter((el) => {
        try {
            if (typeof el.matches === 'function' && el.matches(':popover-open')) {
                return true;
            }
        } catch {
            // Ignore unsupported pseudo-class
        }
        return false;
    });
}

export function closeOpenResourceNamePathPopovers(keepForTarget = null) {
    const openPopovers = getOpenPathPopovers();
    const hasTarget = typeof Node !== 'undefined' && keepForTarget instanceof Node;
    for (const popover of openPopovers) {
        if (hasTarget) {
            if (popover.contains(keepForTarget)) continue;
            const id = popover.id;
            if (id && typeof document.querySelectorAll === 'function') {
                const triggers = document.querySelectorAll(`[popovertarget="${escapeAttrValue(id)}"]`);
                let isTrigger = false;
                for (const trigger of triggers) {
                    if (trigger === keepForTarget || trigger.contains(keepForTarget)) {
                        isTrigger = true;
                        break;
                    }
                }
                if (isTrigger) continue;
            }
        }
        if (typeof popover.hidePopover === 'function') {
            try {
                popover.hidePopover();
            } catch {
                /* already closed */
            }
        }
    }
}

function isElementVisible(el) {
    if (!el || el.hidden) return false;
    if (typeof el.closest === 'function' && el.closest('[hidden]')) return false;
    if (typeof window !== 'undefined' && typeof window.getComputedStyle === 'function') {
        let cur = el;
        while (cur && cur.nodeType === 1) {
            const style = window.getComputedStyle(cur);
            if (style.display === 'none' || style.visibility === 'hidden') {
                return false;
            }
            cur = cur.parentElement;
        }
    }
    return true;
}

function hasVisibleDialog() {
    if (typeof document === 'undefined' || typeof document.querySelectorAll !== 'function') {
        return false;
    }
    for (const dlg of document.querySelectorAll('[role="dialog"]:not([hidden]), dialog[open]')) {
        if (isElementVisible(dlg)) return true;
    }
    return false;
}

const hoveredSimpleCards = new Set();
let focusedSimpleCard = null;

function clearDismissedSimpleCard(card, { keepHovered = false } = {}) {
    card.classList.remove('path-trigger-dismissed');
    if (!keepHovered) {
        hoveredSimpleCards.delete(card);
    }
}

function getActiveSimpleCards() {
    if (typeof document === 'undefined' || typeof document.querySelectorAll !== 'function') {
        return [];
    }
    if (!document.querySelector('.simple')) return [];
    const cards = new Set();
    for (const selector of ['.simple .card:hover', '.simple .card:focus-within']) {
        try {
            for (const card of document.querySelectorAll(selector)) {
                cards.add(card);
            }
        } catch {
            // Ignore unsupported pseudo-classes in non-browser DOMs.
        }
    }
    const active = document.activeElement;
    const focusedCard = active && typeof active.closest === 'function'
        ? active.closest('.simple .card')
        : null;
    if (focusedCard) {
        cards.add(focusedCard);
    }
    if (focusedSimpleCard) {
        if (!focusedSimpleCard.isConnected) {
            focusedSimpleCard = null;
        } else {
            cards.add(focusedSimpleCard);
        }
    }
    for (const card of [...hoveredSimpleCards]) {
        if (!card.isConnected) {
            hoveredSimpleCards.delete(card);
            continue;
        }
        cards.add(card);
    }
    return [...cards];
}

function dismissActiveSimpleCards() {
    for (const card of getActiveSimpleCards()) {
        card.classList.add('path-trigger-dismissed');
    }
}

let handlersInstalled = false;
function installResourceNamePathHandlers() {
    if (handlersInstalled || typeof document === 'undefined' || typeof document.addEventListener !== 'function') {
        return;
    }
    handlersInstalled = true;
    const trackHover = (event) => {
        const target = event.target;
        const card = target && typeof target.closest === 'function'
            ? target.closest('.simple .card')
            : null;
        if (card) {
            hoveredSimpleCards.add(card);
        }
    };
    const clearHoverOnOut = (event) => {
        const target = event.target;
        const card = target && typeof target.closest === 'function'
            ? target.closest('.simple .card')
            : null;
        if (!card) return;
        const related = event.relatedTarget;
        if (related && typeof Node !== 'undefined' && related instanceof Node && card.contains(related)) {
            return;
        }
        clearDismissedSimpleCard(card);
    };
    const clearHoverOnLeave = (event) => {
        const target = event.target;
        if (!target || typeof target.matches !== 'function' || !target.matches('.simple .card')) {
            return;
        }
        clearDismissedSimpleCard(target);
    };
    document.addEventListener('click', (event) => {
        const target = event.target;
        const btn = target && typeof target.closest === 'function'
            ? target.closest('.resource-name-path-expand')
            : null;
        if (!btn) return;
        event.preventDefault();
        event.stopPropagation();
        expandPathSegments(btn);
    });
    document.addEventListener('focusin', (event) => {
        closeOpenResourceNamePathPopovers(event.target);
        const target = event.target;
        focusedSimpleCard = target && typeof target.closest === 'function'
            ? target.closest('.simple .card')
            : null;
    });
    document.addEventListener('focusout', (event) => {
        const target = event.target;
        const card = target && typeof target.closest === 'function'
            ? target.closest('.simple .card')
            : null;
        if (!card) return;
        const related = event.relatedTarget;
        if (related && typeof Node !== 'undefined' && related instanceof Node && card.contains(related)) {
            return;
        }
        if (focusedSimpleCard === card) {
            focusedSimpleCard = null;
        }
        clearDismissedSimpleCard(card, { keepHovered: true });
    });
    document.addEventListener('pointerover', trackHover);
    document.addEventListener('mouseover', trackHover);
    document.addEventListener('pointerenter', trackHover, true);
    document.addEventListener('mouseenter', trackHover, true);
    document.addEventListener('pointerout', clearHoverOnOut);
    document.addEventListener('mouseout', clearHoverOnOut);
    document.addEventListener('pointerleave', clearHoverOnLeave, true);
    document.addEventListener('mouseleave', clearHoverOnLeave, true);
    document.addEventListener('keydown', (event) => {
        if (event.key !== 'Escape' || event.defaultPrevented) return;
        if (getOpenPathPopovers().length > 0 || hasVisibleDialog()) return;
        dismissActiveSimpleCards();
    });
}

installResourceNamePathHandlers();
