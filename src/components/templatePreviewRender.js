// Pure pieces of the template slot preview, shared by the per-slot previews on
// the category / resource category / note type edit forms (slotPreview.js) and
// the slot history dialog (slotHistory.js): the slot list, the CSS cascade, the
// request body, the frame document, and the render-error scan.

import * as userSettings from '../userSettings.js';
import { stripTemplateComments } from './templateCommentRanges.js';

// `only` restricts a slot to one carrier: the surface it renders on exists for
// that carrier alone (there is no group table view, no note lightbox), so the
// field is not on the other two models and offering it would preview nothing.
const SLOTS = [
  { name: 'CustomHeader', label: 'Header' },
  { name: 'CustomHeaderCSS', label: 'Header CSS' },
  { name: 'CustomDetailBody', label: 'Detail Body' },
  { name: 'CustomDetailBodyCSS', label: 'Detail Body CSS' },
  { name: 'CustomDetailFooter', label: 'Detail Footer' },
  { name: 'CustomDetailFooterCSS', label: 'Detail Footer CSS' },
  { name: 'CustomSidebar', label: 'Sidebar' },
  { name: 'CustomSidebarCSS', label: 'Sidebar CSS' },
  { name: 'CustomSidebarFooter', label: 'Sidebar Footer' },
  { name: 'CustomSidebarFooterCSS', label: 'Sidebar Footer CSS' },
  { name: 'CustomPreview', label: 'Preview', only: 'resource' },
  { name: 'CustomPreviewCSS', label: 'Preview CSS', only: 'resource' },
  { name: 'CustomLightbox', label: 'Lightbox', only: 'resource' },
  { name: 'CustomLightboxCSS', label: 'Lightbox CSS', only: 'resource' },
  { name: 'CustomSummary', label: 'Summary' },
  { name: 'CustomSummaryCSS', label: 'Summary CSS' },
  { name: 'CustomAvatar', label: 'Avatar' },
  { name: 'CustomAvatarCSS', label: 'Avatar CSS' },
  { name: 'CustomHoverCard', label: 'Hover Card' },
  { name: 'CustomHoverCardCSS', label: 'Hover Card CSS' },
  { name: 'CustomPanelSummary', label: 'Panel Summary' },
  { name: 'CustomPanelSummaryCSS', label: 'Panel Summary CSS' },
  { name: 'CustomCardFooter', label: 'Card Footer' },
  { name: 'CustomCardFooterCSS', label: 'Card Footer CSS' },
  { name: 'CustomRelatedEntities', label: 'Related Entities' },
  { name: 'CustomRelatedEntitiesCSS', label: 'Related Entities CSS' },
  { name: 'CustomCell', label: 'Table Cell', only: 'resource' },
  { name: 'CustomCellCSS', label: 'Table Cell CSS', only: 'resource' },
  { name: 'CustomCellHeader', label: 'Table Cell Header', only: 'resource' },
  { name: 'CustomCellHeaderCSS', label: 'Table Cell Header CSS', only: 'resource' },
  { name: 'CustomOwnEntities', label: 'Own Entities', only: 'group' },
  { name: 'CustomOwnEntitiesCSS', label: 'Own Entities CSS', only: 'group' },
  { name: 'CustomListHeader', label: 'List Header' },
  { name: 'CustomListHeaderCSS', label: 'List Header CSS' },
  { name: 'CustomListFooter', label: 'List Footer' },
  { name: 'CustomListFooterCSS', label: 'List Footer CSS' },
  { name: 'CustomListEmpty', label: 'List Empty' },
  { name: 'CustomListEmptyCSS', label: 'List Empty CSS' },
  { name: 'CustomFormGuide', label: 'Form Guide' },
  { name: 'CustomFormGuideCSS', label: 'Form Guide CSS' },
  { name: 'CustomMRQLResult', label: 'MRQL Result' },
  { name: 'CustomMRQLResultCSS', label: 'MRQL Result CSS' },
  { name: 'CustomEntityPickerResult', label: 'Entity Picker Result' },
  { name: 'CustomEntityPickerResultCSS', label: 'Entity Picker Result CSS' },
  { name: 'CustomDetailTitle', label: 'Detail Title' },
  { name: 'CustomDetailTitleCSS', label: 'Detail Title CSS' },
  { name: 'CustomDetailDescription', label: 'Detail Description' },
  { name: 'CustomDetailDescriptionCSS', label: 'Detail Description CSS' },
  { name: 'CustomCardTitle', label: 'Card Title' },
  { name: 'CustomCardTitleCSS', label: 'Card Title CSS' },
  { name: 'CustomCardDescription', label: 'Card Description' },
  { name: 'CustomCardDescriptionCSS', label: 'Card Description CSS' },
  { name: 'CustomDetailPreview', label: 'Detail Preview', only: 'resource' },
  { name: 'CustomDetailPreviewCSS', label: 'Detail Preview CSS', only: 'resource' },
  { name: 'CustomCardPreview', label: 'Card Preview', only: 'resource' },
  { name: 'CustomCardPreviewCSS', label: 'Card Preview CSS', only: 'resource' },
  { name: 'CustomShareHeader', label: 'Share Header', only: 'note' },
  { name: 'CustomShareHeaderCSS', label: 'Share Header CSS', only: 'note' },
  { name: 'CustomShareFooter', label: 'Share Footer', only: 'note' },
  { name: 'CustomShareFooterCSS', label: 'Share Footer CSS', only: 'note' },
  { name: 'CustomCSS', label: 'CSS' },
];

// The shared stylesheet. Production has three sinks for it and every one of
// them renders it as stylesheet content and nothing else: the {% custom_css %}
// tag on detail and list pages
// (server/template_handlers/template_filters/custom_css_tag.go), the per-card
// block the /mrql API and the inline [mrql] shortcode prepend (mrqlCategoryCSS,
// renderResultCSS), and the share page's own head block (shared/displayNote.tpl).
// None of them ever puts the buffer in body flow, so it has no preview of its own.
export const CSS_SLOT = 'CustomCSS';

const PICKER_SLOT = 'CustomEntityPickerResult';
const PICKER_CSS = 'CustomEntityPickerResultCSS';

export function slotsForEntityType(entityType) {
  return SLOTS.filter((s) => !s.only || s.only === entityType);
}

// Carrier slots render against the category/type itself (not a member entity),
// so the preview uses carrier mode: no member entity picked, categoryId required.
const CARRIER_SLOTS = new Set(['CustomListHeader', 'CustomListFooter', 'CustomListEmpty', 'CustomFormGuide', 'CustomCellHeader']);

export function isCarrierSlot(slot) {
  return CARRIER_SLOTS.has(slot.replace(/CSS$/, ''));
}

export function isPickerSlot(slot) {
  return slot === PICKER_SLOT || slot === PICKER_CSS;
}

// Share slots render on a note's public share page and nowhere else.
const SHARE_SLOTS = new Set(['CustomShareHeader', 'CustomShareFooter']);

export function isShareSlot(slot) {
  return SHARE_SLOTS.has(slot.replace(/CSS$/, ''));
}

// shareCSSFields lists what a share page loads: the shared styles, the companion
// of the header it shows (NoteType.ShareHeader), and the footer's when it has one.
function shareCSSFields(read) {
  const isSet = (name) => (read(name) || '').trim() !== '';
  return [
    CSS_SLOT,
    isSet('CustomShareHeader') ? 'CustomShareHeaderCSS' : 'CustomHeaderCSS',
    ...(isSet('CustomShareFooter') ? ['CustomShareFooterCSS'] : []),
  ];
}

// cssCascade matches the production cascade (TemplateCSSParts joined by
// JoinCSS): shared styles, then companion styles, each field's template
// comments removed on their own so an unclosed one cannot hide the next field.
// The entity picker loads only the shared styles and its own companion, and a
// share page its own set.
// `read` answers a field's current text.
export function cssCascade(entityType, slot, read) {
  const fields = isPickerSlot(slot)
    ? [CSS_SLOT, PICKER_CSS]
    : isShareSlot(slot)
    ? shareCSSFields(read)
    : [
        CSS_SLOT,
        ...slotsForEntityType(entityType)
          .filter((s) => s.name !== CSS_SLOT && s.name !== PICKER_CSS && !isShareSlot(s.name) && s.name.endsWith('CSS'))
          .map((s) => s.name),
      ];
  return fields.map((name) => stripTemplateComments(read(name) || '')).filter(Boolean).join('\n');
}

// previewBody is the JSON the preview endpoint takes. The slot names which
// buffer `content` is, so the server lints it as markup or as a stylesheet.
export function previewBody({ slot, content, css, categoryId, entityId }) {
  return isCarrierSlot(slot)
    ? { carrier: true, slot, content, css, categoryId: Number(categoryId) }
    : { entityId: Number(entityId), slot, content, css, categoryId: categoryId ? Number(categoryId) : 0 };
}

// The server's failure markers, exactly as shortcodes/markers.go,
// mrql_handler.go and conditional_handler.go write them. They are matched in
// the raw text rather than in a parsed document, because a marker can land
// where a parser does not see elements: inside a <style> (a raw-text element),
// a <template> body, or a CSS buffer. Their text and title are HTML-escaped by
// the server, so neither can contain "<" or '"'.
const MARKER_PATTERN =
  /<span class="shortcode-error[^"]*" title="([^"]*)">⚠ ([^<]*)<\/span>|<(?:div|span) class="(?:mrql-results )?mrql-error[^"]*">([^<]*)<\/(?:div|span)>/g;

function decodeEntities(text) {
  return new DOMParser().parseFromString(`<!doctype html><body>${text}`, 'text/html').body.textContent || '';
}

// renderErrorsFrom lists the shortcode failures in a rendered slot. A failing
// shortcode renders a short marker in place with the reason only in its title
// attribute, a tooltip an author has to find by hovering, so the preview spells
// each one out under the frame. MRQL errors carry their whole message as text.
// Repeats collapse with a count, since an [each] loop repeats the same failure
// once per item.
export function renderErrorsFrom(html) {
  // Most renders are clean; skip the scan unless a marker could be present.
  if (!html || !html.includes('-error')) return [];
  /** @type {Map<string, { label: string, detail: string, count: number }>} */
  const seen = new Map();
  for (const [, title, label, mrql] of html.matchAll(MARKER_PATTERN)) {
    const err =
      mrql !== undefined
        ? { label: 'mrql', detail: decodeEntities(mrql) }
        : { label: decodeEntities(label), detail: decodeEntities(title) };
    const key = `${err.label}\u0000${err.detail}`;
    const prev = seen.get(key);
    if (prev) prev.count++;
    else seen.set(key, { ...err, count: 1 });
  }
  return [...seen.values()];
}

// frameDocument builds the sandboxed frame's srcdoc for one rendered slot.
//
// Self-contained document: the same stylesheets base.tpl ships, the returned
// CustomCSS, and the app JS bundle (so [meta] web components and Alpine widgets
// hydrate; /public/ is served with a CORS header because module scripts are
// CORS-fetched from this frame's opaque origin).
//
// The frame's own body reset is preview chrome with no counterpart on a real
// page, so it is emitted BEFORE the author's CSS rather than after: base.tpl
// links the app stylesheets and only then renders {% block head %}, where the
// custom_css tag writes its <style>, so nothing of the page's own outranks the
// author at equal specificity. That is the whole of what the ordering fixes:
// production's body carries `class="site bg-stone-50"`, and a class beats a bare
// `body` selector, so padding and background are the page's whichever way this
// frame is ordered. The classes are deliberately not copied here: `.site` is a
// four-row page grid written for the full shell, and this frame holds one slot
// fragment.
//
// The rendered slot is wrapped in the same x-data="{ entity: ... }" scope the
// display pages provide, so Alpine expressions like x-text="entity.Name" behave
// as they will on the real page; the picker result gets its own wrapper class
// and no Alpine, as the picker renders it, and a share slot or a carrier slot
// gets no entity, as its page has none there (a form guide still runs Alpine). sandbox="allow-scripts" (no
// allow-same-origin) keeps the frame origin-isolated.
//
// Finding 95: the bundle's user-settings module used to GET
// /v1/account/settings from inside here, which is cross-origin from an opaque
// origin and produced console errors per render. The host page already holds
// those values, so it hands them over in the document instead.
export function frameDocument(html, css, entity, slot, { static: isStatic = false, origin = '' } = {}) {
  if (isStatic) return staticFrameDocument(html, css, origin, slot);
  // Escape "<" inside the JSON so entity content containing "</script>" cannot
  // break out of the inline script block.
  const entityJson = JSON.stringify(entity ?? null).replace(/</g, '\\u003c');
  const settingsJson = JSON.stringify(userSettings.snapshot()).replace(/</g, '\\u003c');
  const wrapper = isPickerSlot(slot) ? 'class="entity-picker-result" x-ignore' : slot === 'CustomFormGuide' ? 'x-data' : isShareSlot(slot) || isCarrierSlot(slot) ? '' : 'x-data="{ entity: window.__previewEntity }"';
  return `<!doctype html><html><head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<link rel="stylesheet" href="/public/index.css">
<link rel="stylesheet" href="/public/tailwind.css">
<link rel="stylesheet" href="/public/jsonTable.css">
<style>body{margin:0;padding:1rem;background:#fff;color:#1c1917;}</style>
<style>${css}</style>
<script>window.__previewEntity = ${entityJson};
window.__mahUserSettings = ${settingsJson};</script>
</head><body>
<div ${wrapper}>
${html}
</div>
<script type="module" src="/public/dist/main.js"></script>
</body></html>`;
}

// staticFrameDocument is the draft review's frame: a generated template shown
// before anyone has applied it. The frame is sandbox="" and this document
// carries no script. Its Content-Security-Policy is the first element of its
// head, so it governs every request the markup and CSS below could make:
// images only from the two thumbnail endpoints the live previews use, styles
// and fonts only from /public/, nothing else. `html` has already been through
// cleanDraftHtml, which removed every way the frame could navigate itself.
// The CSS is the draft's own text, so a "</style" in it is escaped to keep it
// inside its element.
// The body is focusable because nothing else in the document need be: Chrome runs a
// sandboxed frame in its own process and Tab passes over one with no focusable
// element, which left a render longer than its frame out of keyboard reach. The
// focus ring is drawn here, fixed to the frame's edge, as Chrome does not match
// :focus-within on the wrapper while focus is inside the frame.
export function staticFrameDocument(html, css, origin = '', slot = '') {
  const base = origin || (typeof location !== 'undefined' ? location.origin : '');
  const policy = [
    "default-src 'none'",
    `style-src ${base}/public/ 'unsafe-inline'`,
    `font-src ${base}/public/`,
    `img-src ${base}/v1/resource/preview ${base}/v1/resource/view data:`,
    "form-action 'none'",
    "base-uri 'none'",
    "frame-src 'none'",
  ].join('; ');
  const safeCss = String(css || '').replace(/<\/(style)/gi, '<\\/$1');
  return `<!doctype html><html><head>
<meta http-equiv="Content-Security-Policy" content="${policy}">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<link rel="stylesheet" href="${base}/public/index.css">
<link rel="stylesheet" href="${base}/public/tailwind.css">
<link rel="stylesheet" href="${base}/public/jsonTable.css">
<style>body{margin:0;padding:1rem;background:#fff;color:#1c1917;}a{color:#92400e;text-decoration:underline;cursor:default;}
body:focus-visible{outline:2px solid transparent;}
body:focus-visible::after{content:"";position:fixed;inset:0;z-index:2147483647;outline:2px solid #d97706;outline-offset:-2px;pointer-events:none;}</style>
<style>${safeCss}</style>
</head><body tabindex="0">
<div${isPickerSlot(slot) ? ' class="entity-picker-result"' : ''}>
${html}
</div>
</body></html>`;
}

// ensurePreviewStore returns the store the shared entity picker publishes and
// every preview reads: the carrier, the chosen entity, and `entityGen`, bumped
// on every entity change so a preview can watch one value. `ready` turns true
// once the picker has settled on an entity, or on none.
export function ensurePreviewStore() {
  const A = window.Alpine;
  if (!A || typeof A.store !== 'function') return null;
  if (!A.store('templatePreview')) {
    A.store('templatePreview', {
      entityType: '',
      categoryId: 0,
      entityId: 0,
      entityLabel: '',
      generatePath: '',
      entityGen: 0,
      ready: false,
    });
  }
  return A.store('templatePreview');
}
