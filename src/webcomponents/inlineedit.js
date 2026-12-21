import {
    blankPathDisplayLabel,
    enqueueResourceNameMutation,
    formatLeafAriaLabel,
    formatOpenAriaLabel,
    formatSegmentAriaLabel,
    getCommittedResourceName,
    nextResourceNameMutationSeq,
    parseResourceNamePath,
    recordCommittedResourceName,
    renderResourceNamePath,
    seedCommittedResourceName,
} from './resourceNamePath.js';

const MAX_VISIBLE_PATH_SEGMENTS = 6;
const HEAD_VISIBLE_PATH_SEGMENTS = 2;
const TAIL_VISIBLE_PATH_SEGMENTS = 2;
const MAX_ARIA_PREFIX_RUNES = 160;
const MAX_EXPAND_CHUNK = 64;

function truncateMiddleRunes(s, maxLen) {
    if (maxLen <= 0 || s.length <= maxLen) return s;
    const runes = Array.from(s);
    if (runes.length <= maxLen) return s;
    const head = Math.floor((maxLen - 1) / 2);
    const tail = maxLen - 1 - head;
    return `${runes.slice(0, head).join('')}…${runes.slice(runes.length - tail).join('')}`;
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

function createCardSeparatorSpan(text) {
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

function createCardSegmentLink(text, prefix) {
    const link = document.createElement('a');
    link.setAttribute('href', `/resources?NamePrefix=${encodeURIComponent(prefix)}`);
    const blankLabel = blankPathDisplayLabel(text);
    const displayText = blankLabel || text;
    link.className = blankLabel
        ? 'resource-name-path-link resource-name-path-blank-seg'
        : 'resource-name-path-link';
    link.setAttribute('aria-label', formatSegmentAriaLabel(displayText, prefix));
    link.textContent = displayText;
    return link;
}

function createCardExpandButton(rawPath, start, end) {
    const hiddenCount = end - start;
    const revealCount = Math.min(hiddenCount, MAX_EXPAND_CHUNK);
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'resource-name-path-expand';
    btn.dataset.pathExpand = rawPath;
    btn.dataset.pathBase = '/resources';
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

function buildResourceNamePathLinkNode(name, resourceId, href) {
    const idStr = String(resourceId);
    const resolvedHref = href || `/resource?id=${encodeURIComponent(idStr)}`;
    const tokens = parseResourceNamePath(name);
    if (!tokens) {
        const plainLink = document.createElement('a');
        plainLink.setAttribute('href', resolvedHref);
        plainLink.dataset.resourcePathLinks = 'true';
        plainLink.dataset.resourcePathId = idStr;
        plainLink.dataset.resourceHref = resolvedHref;
        plainLink.setAttribute('title', name);
        plainLink.textContent = name;
        return plainLink;
    }

    let dirTokens = tokens;
    let leafText = '';
    const last = tokens[tokens.length - 1];
    if (last && !last.isSep && !last.prefix) {
        dirTokens = tokens.slice(0, -1);
        leafText = last.text;
    }

    const clickableIndices = [];
    for (let i = 0; i < dirTokens.length; i++) {
        if (dirTokens[i].prefix) clickableIndices.push(i);
    }
    const collapse = clickableIndices.length > MAX_VISIBLE_PATH_SEGMENTS;
    const hideStartClick = collapse ? HEAD_VISIBLE_PATH_SEGMENTS : 0;
    const hideEndClick = collapse ? clickableIndices.length - TAIL_VISIBLE_PATH_SEGMENTS : 0;
    const hideStartTok = collapse ? clickableIndices[hideStartClick] : -1;
    const hideEndTok = collapse ? clickableIndices[hideEndClick - 1] : -1;

    const wrapper = document.createElement('span');
    wrapper.className = 'resource-name-path resource-name-path--card';
    wrapper.dataset.resourcePathLinks = 'true';
    wrapper.dataset.resourcePathId = idStr;
    wrapper.dataset.resourceHref = resolvedHref;

    const dirs = document.createElement('span');
    dirs.className = 'resource-name-path-dirs';
    for (let i = 0; i < dirTokens.length; i++) {
        if (collapse && i === hideStartTok) {
            dirs.appendChild(createCardExpandButton(name, hideStartClick, hideEndClick));
            i = hideEndTok;
            continue;
        }
        const tok = dirTokens[i];
        if (tok.prefix) {
            dirs.appendChild(createCardSegmentLink(tok.text, tok.prefix));
        } else if (tok.isSep) {
            dirs.appendChild(createCardSeparatorSpan(tok.text));
        } else {
            const leaf = document.createElement('span');
            const blankLabel = blankPathDisplayLabel(tok.text);
            leaf.className = blankLabel
                ? 'resource-name-path-leaf resource-name-path-blank-seg'
                : 'resource-name-path-leaf';
            leaf.textContent = blankLabel || tok.text;
            dirs.appendChild(leaf);
        }
    }

    const target = document.createElement('span');
    target.className = 'resource-name-path-target';
    const leafLink = document.createElement('a');
    leafLink.setAttribute('href', resolvedHref);
    if (leafText && !blankPathDisplayLabel(leafText)) {
        leafLink.className = 'resource-name-path-leaf-link';
        leafLink.setAttribute('aria-label', formatLeafAriaLabel(leafText, name));
        leafLink.setAttribute('title', truncateMiddleRunes(name, MAX_ARIA_PREFIX_RUNES));
        leafLink.textContent = leafText;
    } else {
        const openLabel = formatOpenAriaLabel(name);
        leafLink.className = 'resource-name-path-leaf-link resource-name-path-open-link';
        leafLink.setAttribute('aria-label', openLabel);
        leafLink.setAttribute('title', openLabel);
        leafLink.textContent = 'Open';
    }
    target.appendChild(leafLink);
    wrapper.append(dirs, target);
    return wrapper;
}

function formatSimpleTriggerAriaLabel(name) {
    return `Path segments for ${truncateMiddleRunes(name, MAX_ARIA_PREFIX_RUNES)}`;
}

function buildResourceNamePathSimpleTrigger(name, resourceId) {
    const idStr = String(resourceId);
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.setAttribute('popovertarget', `resource-path-popover-${idStr}`);
    btn.className = 'resource-name-path-simple-trigger';
    btn.setAttribute('aria-label', formatSimpleTriggerAriaLabel(name));
    btn.textContent = 'Path';
    return btn;
}

function buildResourceNamePathSimplePopover(name, resourceId, href) {
    const idStr = String(resourceId);
    const popoverId = `resource-path-popover-${idStr}`;
    const titleId = `resource-path-popover-title-${idStr}`;

    const popover = document.createElement('div');
    popover.id = popoverId;
    popover.setAttribute('popover', 'auto');
    popover.className = 'resource-name-path-popover';
    popover.setAttribute('role', 'region');
    popover.setAttribute('aria-labelledby', titleId);

    const header = document.createElement('div');
    header.className = 'resource-name-path-popover-header';

    const title = document.createElement('span');
    title.id = titleId;
    title.className = 'resource-name-path-popover-title';
    title.textContent = 'Path segments';

    const closeBtn = document.createElement('button');
    closeBtn.type = 'button';
    closeBtn.setAttribute('popovertarget', popoverId);
    closeBtn.setAttribute('popovertargetaction', 'hide');
    closeBtn.className = 'resource-name-path-popover-close';
    closeBtn.setAttribute('aria-label', 'Close path segments');
    closeBtn.textContent = 'Close';

    header.append(title, closeBtn);

    const body = document.createElement('div');
    body.className = 'resource-name-path-popover-body';
    body.appendChild(buildResourceNamePathLinkNode(name, idStr, href));

    popover.append(header, body);
    return popover;
}

function replacePathLinkElementPreservingFocus(el, replacement) {
    const active = document.activeElement;
    const hadFocus = Boolean(active && (active === el || el.contains(active)));
    let focusedHref = null;
    let wasExpandBtn = false;
    let wasLeafLink = false;
    if (hadFocus) {
        const pathLink = active.closest?.('a.resource-name-path-link');
        if (pathLink && el.contains(pathLink)) {
            focusedHref = pathLink.getAttribute('href');
        } else {
            const expandBtn = active.closest?.('button.resource-name-path-expand');
            if (expandBtn && el.contains(expandBtn)) {
                wasExpandBtn = true;
            } else if (active === el || active.closest?.('a.resource-name-path-leaf-link')) {
                wasLeafLink = true;
            }
        }
    }

    el.replaceWith(replacement);

    if (!hadFocus) return;

    if (focusedHref) {
        const match = findMatchingPathLink(replacement, focusedHref);
        if (match) {
            match.focus();
            return;
        }
    } else if (wasExpandBtn) {
        const expandBtn = replacement.querySelector('button.resource-name-path-expand');
        if (expandBtn) {
            expandBtn.focus();
            return;
        }
    } else if (wasLeafLink) {
        const leafTarget = replacement.tagName === 'A'
            ? replacement
            : replacement.querySelector('a.resource-name-path-leaf-link');
        if (leafTarget) {
            leafTarget.focus();
            return;
        }
    }

    const fallback = replacement.tagName === 'A'
        ? replacement
        : (replacement.querySelector('a.resource-name-path-leaf-link') || replacement.querySelector('a, button'));
    if (fallback && fallback.isConnected && typeof fallback.focus === 'function') {
        fallback.focus();
    }
}

function hasRawName(el) {
    return el.hasAttribute('data-raw-name-json') || el.hasAttribute('data-raw-name');
}

function readRawName(el) {
    if (el.hasAttribute('data-raw-name-json')) {
        try {
            const parsed = JSON.parse(el.dataset.rawNameJson);
            if (typeof parsed === 'string') {
                return parsed;
            }
        } catch {
            // Fall through to data-raw-name if malformed.
        }
    }
    return el.dataset.rawName ?? '';
}

/** Prefer the API's own explanation over a generic client-side one. */
async function readServerError(response, fallback) {
    try {
        const body = await response.json();
        if (body && typeof body.error === 'string' && body.error.trim()) {
            return body.error;
        }
    } catch {
        // Not JSON — fall through.
    }
    return `${fallback} (HTTP ${response.status})`;
}

function parseInlineEditEntity(el) {
    const attrType = el.dataset?.entityType || el.getAttribute('entity-type');
    const attrId = el.dataset?.entityId || el.getAttribute('entity-id');
    if (attrType && attrId) {
        return { entityType: String(attrType).toLowerCase(), entityId: String(attrId) };
    }
    const post = el.getAttribute('post') || el.postUrl || '';
    if (!post) return null;
    try {
        const url = new URL(post, 'http://localhost');
        const match = url.pathname.match(/^\/v1\/([^/]+)\//);
        const id = url.searchParams.get('id');
        if (match && id) {
            return { entityType: match[1].toLowerCase(), entityId: String(id) };
        }
    } catch {
        // Ignore malformed post URLs.
    }
    return null;
}

function collapseTitleWS(value) {
    return String(value ?? '').replace(/\s+/g, ' ').trim();
}

function replaceTitleSegment(text, oldValue, newValue) {
    const idx = text.lastIndexOf(oldValue);
    if (idx !== -1) {
        return text.slice(0, idx) + collapseTitleWS(newValue) + text.slice(idx + oldValue.length);
    }
    const collapsedOld = collapseTitleWS(oldValue);
    if (!collapsedOld) return null;
    const collapsedIdx = text.lastIndexOf(collapsedOld);
    if (collapsedIdx !== -1) {
        return text.slice(0, collapsedIdx) + collapseTitleWS(newValue) + text.slice(collapsedIdx + collapsedOld.length);
    }
    return null;
}

function updateDocumentTitle(oldValue, newValue) {
    if (!oldValue) return;
    const suffix = ' - mahresources';
    const currentTitle = document.title;
    if (!currentTitle) return;
    // Prefer replacing the entity name portion before the standard " - mahresources"
    // suffix so an entity named "mahresources" cannot clobber the site title.
    if (currentTitle.endsWith(suffix)) {
        const prefix = currentTitle.slice(0, currentTitle.length - suffix.length);
        // The title format varies: "Entity Name - mahresources" or
        // "Type Entity Name - mahresources". Try to replace just the
        // entity name portion (after the last known type prefix).
        const updatedPrefix = replaceTitleSegment(prefix, oldValue, newValue);
        if (updatedPrefix !== null) {
            document.title = updatedPrefix + suffix;
        }
        return;
    }
    const updated = replaceTitleSegment(currentTitle, oldValue, newValue);
    if (updated !== null) {
        document.title = updated;
    }
}

function extractNamePrefixFromHref(href) {
    if (!href) return null;
    try {
        const base = (typeof window !== 'undefined' && window.location?.href) || 'http://localhost';
        return new URL(href, base).searchParams.get('NamePrefix');
    } catch {
        return null;
    }
}

function findMatchingPathLink(container, href) {
    if (!href) return null;
    const targetPrefix = extractNamePrefixFromHref(href);
    for (const link of container.querySelectorAll('a.resource-name-path-link')) {
        const linkHref = link.getAttribute('href');
        if (targetPrefix !== null) {
            if (extractNamePrefixFromHref(linkHref) === targetPrefix) {
                return link;
            }
        } else if (linkHref === href) {
            return link;
        }
    }
    return null;
}

function replaceContainerPreservingFocus(container, replaceFn, fallbackFocusEl = null) {
    const active = document.activeElement;
    const hadFocus = Boolean(active && container.contains(active));
    let focusedHref = null;
    let wasExpandBtn = false;
    if (hadFocus) {
        const pathLink = active.closest?.('a.resource-name-path-link');
        if (pathLink && container.contains(pathLink)) {
            focusedHref = pathLink.getAttribute('href');
        } else {
            const expandBtn = active.closest?.('button.resource-name-path-expand');
            if (expandBtn && container.contains(expandBtn)) {
                wasExpandBtn = true;
            }
        }
    }

    replaceFn();

    if (!hadFocus) return;

    if (focusedHref) {
        const match = findMatchingPathLink(container, focusedHref);
        if (match) {
            match.focus();
            return;
        }
    } else if (wasExpandBtn) {
        const expandBtn = container.querySelector('button.resource-name-path-expand');
        if (expandBtn) {
            expandBtn.focus();
            return;
        }
    }

    if (fallbackFocusEl && fallbackFocusEl.isConnected && typeof fallbackFocusEl.focus === 'function') {
        fallbackFocusEl.focus();
    }
}

function matchesMainEntity(entityType, entityId) {
    if (!entityType && !entityId) return true;
    const normType = entityType ? String(entityType).toLowerCase() : null;
    const normId = entityId != null ? String(entityId) : null;

    const headingEditor = document.querySelector('#page-title inline-edit') || document.querySelector('inline-edit');
    const headingEntity = headingEditor ? parseInlineEditEntity(headingEditor) : null;
    if (headingEntity) {
        if (normType && headingEntity.entityType !== normType) return false;
        if (normId && headingEntity.entityId !== normId) return false;
        return true;
    }

    const preview = document.querySelector('[data-testid="resource-main-preview"]');
    if (preview) {
        if (normType && normType !== 'resource') return false;
        if (preview.dataset.resourceId) {
            return !normId || String(preview.dataset.resourceId) === normId;
        }
        return true;
    }

    return false;
}

const handledInlineEditEvents = new WeakSet();

/**
 * Broadcast a committed inline edit (or lightbox rename) to every other element
 * on the page that displays the same field. The resource detail page renders
 * the name twice — once in the <h1> as this component, once server-side in the
 * METADATA card — and only the first one used to update, so a rename left two
 * different names on screen until a manual reload (UI bug hunt 2026-07-29,
 * finding 151).
 *
 * `data-entity-field` marks a display of the *page's main entity*. Detail pages
 * show exactly one, which is why a document-wide broadcast is safe when scoped
 * to the main entity; anything rendered per card must not carry the attribute.
 */
function handleInlineEditSaved(event) {
    if (handledInlineEditEvents.has(event)) return;
    handledInlineEditEvents.add(event);

    const detail = event.detail || {};
    const { field, value, previous, source } = detail;
    if (!field || typeof value !== 'string') return;

    const entityType = detail.entityType ? String(detail.entityType).toLowerCase() : null;
    const entityId = detail.entityId != null && detail.entityId !== '' ? String(detail.entityId) : null;
    const sourceElement = detail.sourceElement || (event.target instanceof Element ? event.target : null);

    // Sync any matching <inline-edit> components (e.g. when the rename originated
    // from the lightbox edit panel rather than the heading editor itself).
    if (source === 'lightbox' || entityType || entityId || sourceElement) {
        document.querySelectorAll('inline-edit').forEach((el) => {
            if (el === sourceElement) return;
            if ((el.name || el.getAttribute('name') || 'value') !== field) return;
            const elEntity = parseInlineEditEntity(el);
            if (entityType || entityId) {
                if (!elEntity) return;
                if (entityType && elEntity.entityType !== entityType) return;
                if (entityId && elEntity.entityId !== entityId) return;
            } else if (source !== 'lightbox') {
                return;
            }
            if (typeof el._syncExternalValue === 'function') {
                el._syncExternalValue(value, previous);
            }
        });
    }

    if (field === 'name' && (!entityType || entityType === 'resource') && entityId) {
        const escapedId = CSS.escape(entityId);
        const popoverId = `resource-path-popover-${entityId}`;
        const escapedPopoverId = CSS.escape(popoverId);
        const isPath = Boolean(parseResourceNamePath(value));
        const createdPopovers = new Set();

        document.querySelectorAll(`[data-lightbox-item][data-resource-id="${escapedId}"]`).forEach((el) => {
            el.dataset.resourceName = value;
        });

        document.querySelectorAll(`[data-resource-simple-caption="true"][data-resource-path-id="${escapedId}"]`).forEach((caption) => {
            caption.textContent = value;
            if (caption.hasAttribute('title')) {
                caption.setAttribute('title', value);
            }
            const card = caption.closest('article.resource-card, .card') || caption.parentElement;
            const existingTrigger = card?.querySelector(`button.resource-name-path-simple-trigger[popovertarget="${escapedPopoverId}"]`) || null;
            const existingPopover = card?.querySelector(`#${escapedPopoverId}`) || null;

            if (isPath) {
                const href = caption.getAttribute('href') || `/resource?id=${encodeURIComponent(entityId)}`;
                const trigger = existingTrigger || buildResourceNamePathSimpleTrigger(value, entityId);
                if (existingTrigger) {
                    trigger.setAttribute('aria-label', formatSimpleTriggerAriaLabel(value));
                }

                let popover = existingPopover;
                if (popover) {
                    const body = popover.querySelector('.resource-name-path-popover-body');
                    if (body && !body.querySelector(`[data-resource-path-links="true"][data-resource-path-id="${escapedId}"]`)) {
                        body.replaceChildren(buildResourceNamePathLinkNode(value, entityId, href));
                        createdPopovers.add(popover);
                    }
                } else {
                    popover = buildResourceNamePathSimplePopover(value, entityId, href);
                    createdPopovers.add(popover);
                }

                if (!existingTrigger && !existingPopover) {
                    const header = card?.querySelector('header.card-header') || null;
                    if (header) {
                        header.after(trigger, popover);
                    } else if (card) {
                        card.append(trigger, popover);
                    }
                } else if (!existingTrigger && existingPopover) {
                    existingPopover.before(trigger);
                } else if (existingTrigger && !existingPopover) {
                    existingTrigger.after(popover);
                }
            } else {
                const active = document.activeElement;
                const hadFocus = Boolean(
                    active && (
                        (existingTrigger && (active === existingTrigger || existingTrigger.contains(active))) ||
                        (existingPopover && (active === existingPopover || existingPopover.contains(active)))
                    ),
                );
                if (existingPopover && typeof existingPopover.hidePopover === 'function') {
                    try {
                        existingPopover.hidePopover();
                    } catch {
                        // Ignore if popover is not open.
                    }
                }
                if (hadFocus && caption.isConnected && typeof caption.focus === 'function') {
                    caption.focus();
                }
                existingTrigger?.remove();
                existingPopover?.remove();
            }
        });

        document.querySelectorAll(`[data-resource-path-links="true"][data-resource-path-id="${escapedId}"]`).forEach((el) => {
            if (el.closest('inline-edit') || el.hasAttribute('data-entity-field')) return;
            const popoverParent = el.closest('.resource-name-path-popover');
            if (popoverParent && createdPopovers.has(popoverParent)) return;
            const href = el.dataset.resourceHref || `/resource?id=${encodeURIComponent(entityId)}`;
            const replacement = buildResourceNamePathLinkNode(value, entityId, href);
            replacePathLinkElementPreservingFocus(el, replacement);
        });

        if (isPath) {
            document.querySelectorAll(`button.resource-name-path-simple-trigger[popovertarget="${escapedPopoverId}"]`).forEach((trigger) => {
                trigger.setAttribute('aria-label', formatSimpleTriggerAriaLabel(value));
            });
        }
    }

    if (!matchesMainEntity(entityType, entityId)) return;

    const headingEditor = document.querySelector('#page-title inline-edit') || document.querySelector('inline-edit');
    document.querySelectorAll(`[data-entity-field="${CSS.escape(field)}"]`).forEach((el) => {
        // The editor keeps its own text; rewriting it here would fight it.
        if (el.closest('inline-edit')) return;
        if (field === 'name') {
            el.dataset.rawName = value;
            el.dataset.rawNameJson = JSON.stringify(value);
        }
        if (el.hasAttribute('data-resource-path-links')) {
            replaceContainerPreservingFocus(el, () => {
                renderResourceNamePath(el, value);
            }, headingEditor?.editButton ?? null);
        } else {
            el.textContent = value;
        }
    });
    if (field === 'name' && (!entityType || entityType === 'resource')) {
        const preview = document.querySelector('[data-testid="resource-main-preview"]');
        if (preview) {
            preview.dataset.resourceName = value;
            const img = preview.querySelector('[data-resource-preview-img]');
            if (img) {
                img.alt = `Preview of ${value}`;
            }
            const srOnly = preview.querySelector('[data-resource-preview-sr-label]');
            if (srOnly) {
                srOnly.textContent = ` Preview of ${value}`;
            }
        }
        const openOriginal = document.querySelector('[data-testid="resource-open-original"]');
        if (openOriginal) {
            openOriginal.setAttribute('aria-label', `Open original file for ${value}`);
        }
    }
}

document.addEventListener('inline-edit:saved', handleInlineEditSaved);
window.addEventListener('inline-edit:saved', handleInlineEditSaved);

class InlineEdit extends HTMLElement {
    static get observedAttributes() {
        return ['multiline', 'post', 'name', 'label', 'value-is-placeholder'];
    }

    constructor() {
        super();
        this.attachShadow({ mode: 'open' });
        this.isEditing = false;
        this._rejectedDraft = null;
        this._inputDirty = false;

        // Add styles for focus indicator
        const style = document.createElement('style');
        style.textContent = `
            .edit-button:focus {
                outline: 2px solid #4f46e5;
                outline-offset: 2px;
                border-radius: 2px;
            }
            .edit-button:focus:not(:focus-visible) {
                outline: none;
            }
            .edit-button:focus-visible {
                outline: 2px solid #4f46e5;
                outline-offset: 2px;
                border-radius: 2px;
            }
        `;
        this.shadowRoot.appendChild(style);

        // Create container for display mode
        this.displayContainer = document.createElement('span');
        Object.assign(this.displayContainer.style, {
            display: 'inline-flex',
            alignItems: 'center',
        });

        // Create text span
        this.displayText = document.createElement('span');
        this.displayContainer.appendChild(this.displayText);

        // Create edit button wrapper for keyboard accessibility
        this.editButton = document.createElement('button');
        this.editButton.type = 'button';
        this.editButton.className = 'edit-button';
        this.editButton.setAttribute('aria-label', 'Edit');
        Object.assign(this.editButton.style, {
            background: 'none',
            border: 'none',
            padding: '2px',
            cursor: 'pointer',
            display: 'inline-flex',
            alignItems: 'center',
            flexShrink: '0',
            marginLeft: '4px',
        });

        // Create SVG pencil icon
        const svgNS = 'http://www.w3.org/2000/svg';
        this.pencilIcon = document.createElementNS(svgNS, 'svg');
        this.pencilIcon.setAttribute('width', '20');
        this.pencilIcon.setAttribute('height', '20');
        this.pencilIcon.setAttribute('viewBox', '0 0 24 24');
        this.pencilIcon.setAttribute('fill', 'none');
        this.pencilIcon.setAttribute('stroke', 'currentColor');
        this.pencilIcon.setAttribute('stroke-width', '2');
        this.pencilIcon.setAttribute('stroke-linecap', 'round');
        this.pencilIcon.setAttribute('stroke-linejoin', 'round');
        this.pencilIcon.setAttribute('aria-hidden', 'true');

        const path1 = document.createElementNS(svgNS, 'path');
        path1.setAttribute('d', 'M12 20h9');
        const path2 = document.createElementNS(svgNS, 'path');
        path2.setAttribute('d', 'M16.5 3.5l4 4L7 21H3v-4L16.5 3.5z');

        this.pencilIcon.appendChild(path1);
        this.pencilIcon.appendChild(path2);

        this.editButton.appendChild(this.pencilIcon);
        this.displayContainer.appendChild(this.editButton);

        this.editButton.addEventListener('click', (e) => {
            e.preventDefault();
            this.enterEditMode();
        });

        this.shadowRoot.appendChild(this.displayContainer);

        // Visible failure message. Deliberately not a live region: the assertive
        // window.mahAnnounce call already speaks the failure, and a role="alert"
        // here would make screen readers say it twice. The input points at it
        // with aria-describedby instead.
        this.errorElement = document.createElement('div');
        this.errorElement.id = 'inline-edit-error';
        this.errorElement.setAttribute('data-inline-edit-error', '');
        // Not appended until there is something to say: the <h1> that hosts this
        // component must not grow a permanently reserved row.
        Object.assign(this.errorElement.style, {
            marginTop: '4px',
            color: '#b91c1c',
            fontSize: '0.875rem',
            fontWeight: '400',
            lineHeight: '1.25rem',
            whiteSpace: 'normal',
        });

        // Hidden slot consumes light DOM content so it is not rendered alongside
        // the shadow DOM. Without this, both the light DOM text and the shadow
        // DOM span are exposed to assistive technology, causing double announcement.
        const hiddenSlot = document.createElement('slot');
        hiddenSlot.style.display = 'none';
        this.shadowRoot.appendChild(hiddenSlot);

        this.updateProperties();
    }

    connectedCallback() {
        // `value-is-placeholder` means the slot text is a *fallback label*, not the
        // stored value — the server rendered it so the heading is not blank with
        // JS disabled, and the editor must still open empty. See _renderValue.
        // The slotted title is formatted display content. Only the original
        // name belongs in the input, including when a template omits it.
        if (hasRawName(this)) {
            this._value = readRawName(this);
            const displayLabel = this.querySelector('[slot="display"]');
            if (this.hasAttribute('value-is-placeholder') && !this._value) {
                this._placeholder = displayLabel ? displayLabel.textContent.trim() : '';
            } else {
                this._placeholder = '';
            }
            this.displayContainer.style.maxWidth = '100%';
            this.displayText.style.minWidth = '0';
            const slot = document.createElement('slot');
            slot.name = 'display';
            this.displayText.replaceChildren(slot);
            this._syncDisplayPlaceholder();
            return;
        }
        const slotText = this.textContent.trim();
        if (this.hasAttribute('value-is-placeholder')) {
            this._value = '';
            this._placeholder = slotText;
        } else {
            this._value = slotText;
            this._placeholder = '';
        }
        this._renderValue();
    }

    /**
     * Paint the current value, falling back to the `placeholder` attribute when
     * there is none.
     *
     * UI bug hunt 2026-07-29, finding 64/59: a relation created without a Name —
     * which the create form permits — rendered an <h1> containing only an empty
     * <inline-edit>, so the page had a blank top-level heading and did not
     * identify itself, while <title> already computed "Relation from X to Y".
     *
     * The placeholder is display only. `_value` stays empty, so opening the
     * editor does not prefill the fallback as if it were the stored name, and
     * the change check below still sees "" -> "something" as a change.
     *
     * It is signalled by an explicit `value-is-placeholder` attribute rather than
     * inferred from "slot text equals some fallback": for almost every entity the
     * page title *is* the name, so inferring it would make a real name open an
     * empty editor.
     */
    _syncDisplayPlaceholder() {
        if (this._placeholder && !this._value) {
            this.displayText.setAttribute('data-placeholder', 'true');
            this.displayText.style.opacity = '0.75';
        } else {
            this.displayText.removeAttribute('data-placeholder');
            this.displayText.style.opacity = '';
        }
    }

    _updateResourcePathHeading(name) {
        this.dataset.rawName = name;
        this.dataset.rawNameJson = JSON.stringify(name);
        const label = this.querySelector('[slot="display"]');
        if (label) {
            replaceContainerPreservingFocus(label, () => {
                if (name) {
                    renderResourceNamePath(label, name);
                } else if (this._placeholder) {
                    label.textContent = this._placeholder;
                } else {
                    label.textContent = '';
                }
            }, this.editButton);
        }
        this._syncDisplayPlaceholder();
    }

    _renderValue() {
        if (hasRawName(this)) {
            this._syncDisplayPlaceholder();
            return;
        }
        const placeholder = this._placeholder || '';
        if (this._value) {
            this.displayText.textContent = this._value;
            this.displayText.removeAttribute('data-placeholder');
            this.displayText.style.opacity = '';
        } else if (placeholder) {
            this.displayText.textContent = placeholder;
            this.displayText.setAttribute('data-placeholder', 'true');
            // Dimmed, but only to 0.75: this is the page's <h1>, and the text has
            // to keep 4.5:1 against white (WCAG 1.4.3).
            this.displayText.style.opacity = '0.75';
        } else {
            this.displayText.textContent = '';
            this.displayText.removeAttribute('data-placeholder');
            this.displayText.style.opacity = '';
        }
    }

    _hasActiveModalOutside() {
        const ownDialog = typeof this.closest === 'function' ? this.closest('[role="dialog"], dialog') : null;
        if (!ownDialog && typeof window !== 'undefined' && window.Alpine?.store?.('lightbox')?.isOpen) {
            return true;
        }
        if (typeof document === 'undefined' || typeof document.querySelectorAll !== 'function') {
            return false;
        }
        for (const dlg of document.querySelectorAll('[role="dialog"][aria-modal="true"]:not([hidden]), dialog[open]')) {
            if (ownDialog && dlg === ownDialog) continue;
            if (dlg.hidden || (typeof dlg.closest === 'function' && dlg.closest('[hidden]'))) continue;
            if (typeof window !== 'undefined' && typeof window.getComputedStyle === 'function') {
                let cur = dlg;
                let visible = true;
                while (cur && cur.nodeType === 1) {
                    const style = window.getComputedStyle(cur);
                    if (style.display === 'none' || style.visibility === 'hidden') {
                        visible = false;
                        break;
                    }
                    cur = cur.parentElement;
                }
                if (!visible) continue;
            }
            return true;
        }
        return false;
    }

    _normalizeForInput(value) {
        const str = String(value ?? '');
        return this.multiline ? str.replace(/\r\n?/g, '\n') : str.replace(/[\r\n]/g, '');
    }

    _syncExternalValue(value, previous) {
        const prevValue = (typeof previous === 'string' && previous) ? previous : (this._value ?? '');
        const hadRejectedDraft = this._rejectedDraft !== null;
        if (hadRejectedDraft) {
            this._rejectedDraft = null;
            this._inputDirty = false;
            this.clearError();
            if (this.isEditing) {
                this.isEditing = false;
                this._restoreHostLayout();
                if (this.inputElement?.parentNode === this.shadowRoot) {
                    this.shadowRoot.replaceChild(this.displayContainer, this.inputElement);
                }
            }
        }
        this._value = value;
        if (this.isEditing && this.inputElement) {
            this._originalValue = value;
            if (!this._inputDirty && this.inputElement.value === this._initialInputValue) {
                this.inputElement.value = value;
                this._initialInputValue = this.inputElement.value;
            }
        } else if (hadRejectedDraft) {
            this._originalValue = value;
            this._initialInputValue = this._normalizeForInput(value);
        }
        if (value) {
            this._placeholder = '';
            this.removeAttribute('value-is-placeholder');
        }
        if (this.hasAttribute('data-resource-path-heading')) {
            this._updateResourcePathHeading(value);
        } else if (hasRawName(this)) {
            this.refreshTitle(value);
        } else {
            this._renderValue();
            this.textContent = value;
        }
        if (this.name === 'name') {
            updateDocumentTitle(prevValue, value);
        }
    }

    _isResourceNameEditor() {
        const field = String(this.dataset?.field || this.name || this.getAttribute('name') || '').toLowerCase();
        if (field !== 'name') return false;
        const attrType = this.dataset?.entityType || this.getAttribute('entity-type');
        if (attrType) return String(attrType).toLowerCase() === 'resource';
        const entity = parseInlineEditEntity(this);
        if (entity) return entity.entityType === 'resource';
        const post = this.getAttribute('post') || this.postUrl || '';
        if (post) {
            try {
                const url = new URL(post, 'http://localhost');
                return /^\/v1\/resource\//i.test(url.pathname);
            } catch {
                // Ignore malformed post URLs.
            }
        }
        return false;
    }

    // A name can affect any shortcode in the heading. Refresh only its
    // display slot, preserving pencil focus and unsaved edits elsewhere.
    async refreshTitle(name) {
        this.dataset.rawName = name;
        this.dataset.rawNameJson = JSON.stringify(name);
        const label = this.querySelector('[slot="display"]');
        const isResourceName = this._isResourceNameEditor();
        if (label) {
            replaceContainerPreservingFocus(label, () => {
                if (isResourceName && name) {
                    renderResourceNamePath(label, name);
                } else {
                    label.textContent = name;
                }
            }, this.editButton);
        }
        this._syncDisplayPlaceholder();
        this._titleRequest?.abort();
        if (!label) return;
        const request = new AbortController();
        this._titleRequest = request;
        try {
            const response = await fetch(location.href, {
                headers: { Accept: 'text/html' },
                signal: request.signal,
            });
            if (!response.ok) return;
            const doc = new DOMParser().parseFromString(await response.text(), 'text/html');
            const editor = doc.querySelector('#page-title inline-edit[data-raw-name-json], #page-title inline-edit[data-raw-name]');
            const fresh = editor?.querySelector('[slot="display"]');
            if (request === this._titleRequest && fresh && readRawName(editor) === name &&
                editor.getAttribute('post') === this.postUrl) {
                replaceContainerPreservingFocus(label, () => {
                    label.replaceChildren(...fresh.childNodes);
                }, this.editButton);
            }
        } catch {
            // The save succeeded. Keep the saved name (and clickable path
            // segments for resources) if the page read failed.
        }
    }

    disconnectedCallback() {
        this._titleRequest?.abort();
        // If currently editing, cancel without saving
        if (this.isEditing) {
            this.isEditing = false;
            this._rejectedDraft = null;
            this._inputDirty = false;
        }
    }

    attributeChangedCallback() {
        this.updateProperties();
    }

    updateProperties() {
        this.multiline = this.hasAttribute('multiline');
        this.postUrl = this.getAttribute('post');
        this.name = this.getAttribute('name') || 'value';
        this.label = this.getAttribute('label') || this.name || 'value';

        // Update edit button aria-label
        if (this.editButton) {
            this.editButton.setAttribute('aria-label', `Edit ${this.label}`);
        }

        if (
            !this.inputElement ||
            (this.multiline !== (this.inputElement.tagName.toLowerCase() === 'textarea'))
        ) {
            // Create input element based on 'multiline' attribute
            this.inputElement = this.multiline
                ? document.createElement('textarea')
                : document.createElement('input');

            // Set accessibility attributes
            this.inputElement.setAttribute('aria-label', this.label);

            Object.assign(this.inputElement.style, {
                border: '1px solid #ccc',
                borderRadius: '4px',
                padding: '4px',
                fontSize: 'inherit',
                fontFamily: 'inherit',
                color: 'inherit',
                boxSizing: 'border-box',
                width: '100%',
                resize: this.multiline ? 'vertical' : 'none',
            });

            this.inputElement.addEventListener('click', (e) => {
                e.stopPropagation();
                e.preventDefault();
            });
            this.inputElement.addEventListener('input', () => {
                this._rejectedDraft = null;
                this._inputDirty = true;
            });
            this.inputElement.addEventListener('blur', () => this.exitEditMode({ trigger: 'blur' }));
            this.inputElement.addEventListener('keydown', (e) => {
                if (e.key === 'Escape') {
                    e.preventDefault();
                    this._cancelled = true;
                    this._keyboardExit = true;
                    this.exitEditMode({ trigger: 'escape' });
                } else if (!this.multiline && e.key === 'Enter') {
                    e.preventDefault();
                    this._keyboardExit = true;
                    this.exitEditMode({ trigger: 'enter' });
                }
            });
        } else {
            // Update aria-label on existing input
            this.inputElement.setAttribute('aria-label', this.label);
        }
    }

    enterEditMode() {
        if (this.isEditing || this.editButton.hasAttribute('aria-disabled')) return;
        this.clearError();
        this.isEditing = true;
        this._inputDirty = false;
        this._borrowHostLayout();
        this._originalValue = this._value ?? '';
        this.inputElement.value = this._originalValue;
        // Capture what the input actually holds after browser sanitization
        // (single-line <input> strips \r and \n per the HTML spec) so an
        // untouched blur/Enter never mistakes that stripping for a user edit.
        this._initialInputValue = this.inputElement.value;
        this.shadowRoot.replaceChild(this.inputElement, this.displayContainer);
        this.inputElement.focus();
        this.inputElement.select();
    }

    /**
     * Show a rejection where the user can actually see it, and put them back in
     * the field with the text they typed. Before this, the only signals were a
     * 1x1 clipped live region and a one-second red flash, and the typed value
     * was discarded (findings 21 / 88).
     */
    showError(message, keepValue = this.inputElement?.value ?? '') {
        this.errorElement.textContent = message;
        if (!this.errorElement.isConnected) {
            this.shadowRoot.appendChild(this.errorElement);
        }

        this.inputElement.setAttribute('aria-invalid', 'true');
        this.inputElement.setAttribute('aria-describedby', this.errorElement.id);
        this.inputElement.style.borderColor = '#b91c1c';

        this.isEditing = true;
        this._inputDirty = false;
        // exitEditMode() has already restored the host's inline layout by the time a
        // rejection comes back, and this puts the reader into the input again — so the
        // borrowed block layout has to come back with it, or a retry after a failed
        // save is typed into a 166px box (finding 141).
        this._borrowHostLayout();
        this.inputElement.value = keepValue;
        this._rejectedDraft = this.inputElement.value;
        if (this.displayContainer.parentNode === this.shadowRoot) {
            this.shadowRoot.replaceChild(this.inputElement, this.displayContainer);
        }
        // Never steal focus from an active modal dialog (e.g. lightbox): stealing focus
        // triggers the modal focus trap to yank focus back, firing blur on this input.
        if (!this._hasActiveModalOutside()) {
            this.inputElement.focus();
            this.inputElement.select();
        }
    }

    clearError() {
        this._rejectedDraft = null;
        if (this.errorElement.isConnected) {
            this.errorElement.remove();
        }
        this.errorElement.textContent = '';
        this.inputElement.removeAttribute('aria-invalid');
        this.inputElement.removeAttribute('aria-describedby');
        this.inputElement.style.borderColor = '#ccc';
    }

    /**
     * Make the host block-level for the duration of an edit.
     *
     * The host is an inline custom element, so it is only as wide as the text it was
     * displaying, and the shadow input is width:100% of the host — which made the
     * rename field 166px for a 166-character name, scrollWidth 2215, about 9% of the
     * value visible at a time with no wrapping (UI bug hunt 2026-07-29, finding 141).
     * The previous inline styles are remembered rather than assumed empty, so a host
     * that was styled by its own page is put back the way it was.
     */
    _borrowHostLayout() {
        if (this._hostLayoutBorrowed) return;
        this._hostLayoutBorrowed = true;
        this._previousHostDisplay = this.style.display;
        this._previousHostWidth = this.style.width;
        this.style.display = 'block';
        this.style.width = '100%';
    }

    /** Undo the block-level layout _borrowHostLayout() took. */
    _restoreHostLayout() {
        if (!this._hostLayoutBorrowed) return;
        this._hostLayoutBorrowed = false;
        this.style.display = this._previousHostDisplay || '';
        this.style.width = this._previousHostWidth || '';
    }

    exitEditMode(options = {}) {
        if (!this.isEditing) return;
        const trigger = options?.trigger || 'blur';

        // A failed save leaves the rejected draft in the input next to its error.
        // Blurring away (e.g. clicking elsewhere or a modal focus trap reclaiming
        // focus) must NOT automatically resubmit the same rejected value. Only an
        // explicit Enter or a user edit of the draft may submit again.
        if (!this._cancelled && trigger === 'blur' && this._rejectedDraft !== null && this.inputElement.value === this._rejectedDraft) {
            this._keyboardExit = false;
            return;
        }

        this.isEditing = false;
        const wasDirty = this._inputDirty;
        this._inputDirty = false;
        this._restoreHostLayout();

        // Return focus to the edit button only when the edit was dismissed via
        // keyboard (Enter/Escape) — not on blur — so clicking or tabbing away is
        // not yanked back. WCAG 2.4.3.
        const keyboardExit = this._keyboardExit;
        this._keyboardExit = false;

        if (this._cancelled) {
            this._cancelled = false;
            this.clearError();
            this._value = this._originalValue;
            this._renderValue();
            this.shadowRoot.replaceChild(this.displayContainer, this.inputElement);
            if (keyboardExit) this.editButton.focus();
            return;
        }

        // Check raw input value BEFORE trimming:
        // - If the user never edited the input (`!wasDirty`), compare against what
        //   the browser loaded (`_initialInputValue`) so untouched open/blur/Enter
        //   on a stored name with leading/trailing whitespace or CR/LF/CRLF never
        //   POSTs a silent rename.
        // - If the user deliberately edited the input (`wasDirty`), compare against
        //   the latest authoritative committed value normalized for this input so
        //   explicitly renaming back to an earlier value A after an intervening
        //   external commit B still submits A.
        const isUnchanged = wasDirty
            ? this.inputElement.value === this._normalizeForInput(this._originalValue)
            : this.inputElement.value === this._initialInputValue;
        if (isUnchanged) {
            this.clearError();
            this._value = this._originalValue;
            this._renderValue();
            this.shadowRoot.replaceChild(this.displayContainer, this.inputElement);
            if (keyboardExit) this.editButton.focus();
            return;
        }

        this._rejectedDraft = null;
        const rawValue = this.inputElement.value;
        const isRawNameEditor = hasRawName(this) || this.hasAttribute('data-resource-path-heading');
        if (isRawNameEditor && rawValue.trim() === '') {
            const message = 'Name must not be empty';
            this._value = this._originalValue;
            this.showError(message, rawValue);
            window.mahAnnounce?.(message, { assertive: true });
            return;
        }

        const newValue = isRawNameEditor ? rawValue : rawValue.trim();
        const originalValue = this._originalValue;
        this._value = newValue;
        if (newValue) {
            // A real name now exists; the fallback heading must not come back if a
            // later edit is cancelled or rejected.
            this._placeholder = '';
            this.removeAttribute('value-is-placeholder');
        }
        this._renderValue();
        if (!hasRawName(this)) this.textContent = newValue;
        this.shadowRoot.replaceChild(this.displayContainer, this.inputElement);
        if (keyboardExit) this.editButton.focus();

        // Only post if the value actually changed
        if (this.postUrl && newValue !== originalValue) {
            const entity = parseInlineEditEntity(this);
            const isResourceNameSave = this.name.toLowerCase() === 'name'
                && entity?.entityType === 'resource'
                && Boolean(entity.entityId);
            const mutationSeq = isResourceNameSave ? nextResourceNameMutationSeq() : null;
            if (isResourceNameSave) {
                seedCommittedResourceName(entity.entityId, originalValue);
            }

            // Serialize heading saves without moving keyboard focus off the pencil.
            const customTitle = hasRawName(this);
            if (customTitle) this.editButton.setAttribute('aria-disabled', 'true');

            const runSave = async () => {
                const previousValue = isResourceNameSave
                    ? getCommittedResourceName(entity.entityId, originalValue)
                    : originalValue;
                try {
                    const formData = new FormData();
                    formData.append(this.name, newValue);

                    const response = await fetch(this.postUrl, {
                        method: 'POST',
                        body: formData,
                    });
                    if (!response.ok) {
                        // The server explains itself — "a tag named "design" already
                        // exists", "name must not be empty" — and this used to throw
                        // that away in favour of "Could not save name" (finding 152).
                        throw new Error(await readServerError(response, `Could not save ${this.label}`));
                    }
                    if (isResourceNameSave) {
                        recordCommittedResourceName(entity.entityId, newValue);
                    }
                    // Retire any message a previous rejection left behind, or a
                    // corrected name lands under a red error that no longer applies.
                    this.clearError();
                    this._value = newValue;
                    this._originalValue = newValue;
                    // Update document title when the entity name changes
                    if (this.name === 'name') {
                        updateDocumentTitle(previousValue, newValue);
                    }
                    if (this.hasAttribute('data-resource-path-heading')) {
                        this._updateResourcePathHeading(newValue);
                    } else if (customTitle) {
                        this.refreshTitle(newValue);
                    }
                    // Flash success indicator
                    this.displayText.style.transition = 'background-color 0.3s';
                    this.displayText.style.backgroundColor = '#d1fae5';
                    setTimeout(() => { this.displayText.style.backgroundColor = ''; }, 1000);
                    // Announce to assistive tech (the green flash alone is color-only). WCAG 4.1.3.
                    window.mahAnnounce?.(`${this.label} saved`);
                    // Let every other display of this field catch up (finding 151).
                    this.dispatchEvent(new CustomEvent('inline-edit:saved', {
                        bubbles: true,
                        composed: true,
                        detail: {
                            field: this.name,
                            value: newValue,
                            previous: previousValue,
                            post: this.postUrl,
                            ...(entity || {}),
                            source: 'inline-edit',
                            ...(mutationSeq !== null ? { seq: mutationSeq } : {}),
                            sourceElement: this,
                        },
                    }));
                } catch (error) {
                    console.error('Error posting data:', error);
                    const message = (error && error.message) || `Could not save ${this.label}`;
                    const revertValue = isResourceNameSave
                        ? getCommittedResourceName(entity.entityId, originalValue)
                        : originalValue;
                    // The stored value is unchanged, so every *display* of it reverts…
                    this._value = revertValue;
                    this._originalValue = revertValue;
                    this._initialInputValue = this._normalizeForInput(revertValue);
                    this._renderValue();
                    if (!hasRawName(this)) this.textContent = revertValue;
                    this.displayText.style.transition = 'background-color 0.3s';
                    this.displayText.style.backgroundColor = '#fee2e2';
                    setTimeout(() => { this.displayText.style.backgroundColor = ''; }, 1000);
                    // …but the user's attempt is not thrown away: the editor reopens
                    // holding it, next to a visible reason.
                    this.showError(message, newValue);
                    // Announce the failure assertively (the red flash alone is color-only). WCAG 4.1.3.
                    window.mahAnnounce?.(message, { assertive: true });
                } finally {
                    if (customTitle) this.editButton.removeAttribute('aria-disabled');
                }
            };

            if (isResourceNameSave) {
                void enqueueResourceNameMutation(entity.entityId, runSave);
            } else {
                void runSave();
            }
        }
    }
}

customElements.define('inline-edit', InlineEdit);
