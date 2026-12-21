/**
 * Client-side mirror of server/template_handlers/template_filters/resource_name_path.go.
 * Used when an inline rename updates a resource's name in place so clickable path
 * segments stay in sync without a page reload.
 */

function isASCIIAlpha(ch) {
    return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z');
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

export function parseResourceNamePath(name) {
    if (!name || /[\n\r\t\0]/.test(name)) return null;

    const hasSlash = name.includes('/');
    const hasBackslash = name.includes('\\');
    if (hasSlash === hasBackslash) return null;

    const sep = hasBackslash ? '\\' : '/';
    if (name.includes(' ' + sep) || name.includes(sep + ' ')) return null;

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

    let clickableCount = 0;
    while (pos < name.length) {
        if (name[pos] === sep) {
            tokens.push({ text: sep, prefix: '', isSep: true });
            pos++;
            continue;
        }
        let end = pos;
        while (end < name.length && name[end] !== sep) end++;
        const seg = name.slice(pos, end);
        if (end < name.length && name[end] === sep) {
            clickableCount++;
            tokens.push({ text: seg, prefix: name.slice(0, end + 1), isSep: false });
        } else {
            tokens.push({ text: seg, prefix: '', isSep: false });
        }
        pos = end;
    }

    if (clickableCount === 0) return null;
    if (isAbsSlash || isURL || isUNC || isWinDrive) return tokens;
    if (clickableCount >= 2 || name.endsWith(sep)) return tokens;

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

export function renderResourceNamePath(container, name) {
    const tokens = parseResourceNamePath(name);
    if (!tokens) {
        container.textContent = name;
        return;
    }
    const wrapper = document.createElement('span');
    wrapper.className = 'resource-name-path';
    for (const tok of tokens) {
        if (tok.prefix) {
            const link = document.createElement('a');
            link.href = `/resources?NamePrefix=${encodeURIComponent(tok.prefix)}`;
            link.className = 'resource-name-path-link';
            link.title = `Resources starting with ${tok.prefix}`;
            link.textContent = tok.text;
            wrapper.appendChild(link);
        } else if (tok.isSep) {
            const sep = document.createElement('span');
            sep.className = 'resource-name-path-sep';
            sep.textContent = tok.text;
            wrapper.appendChild(sep);
        } else {
            const leaf = document.createElement('span');
            leaf.className = 'resource-name-path-leaf';
            leaf.textContent = tok.text;
            wrapper.appendChild(leaf);
        }
    }
    container.replaceChildren(wrapper);
}
