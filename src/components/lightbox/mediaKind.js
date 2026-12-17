/**
 * The one place that decides what kind of media a content type is.
 *
 * Every question of the form "can the viewer show this", "is this a video" or "does zoom
 * apply" goes through here, so the template branches and the guards in the lightbox modules
 * cannot drift apart. src/components/lightbox/mediaKind.guard.test.ts fails on any other
 * module testing a content type's prefix.
 */

const SVG_TYPE = 'image/svg+xml';

/**
 * @param {{ contentType?: string | null } | null | undefined} item
 * @returns {'image' | 'svg' | 'video' | 'audio' | 'unsupported' | null} null when there is no content type
 */
export function mediaKind(item) {
  const ct = item?.contentType;
  if (!ct) return null;
  if (ct === SVG_TYPE) return 'svg';
  if (ct.startsWith('image/')) return 'image';
  if (ct.startsWith('video/')) return 'video';
  if (ct.startsWith('audio/') || ct === 'application/ogg') return 'audio';
  return 'unsupported';
}

/** True for the content types the viewer opens (item collection, version switching). */
export function isViewerType(contentType) {
  const kind = mediaKind({ contentType });
  return kind === 'image' || kind === 'svg' || kind === 'video' || kind === 'audio';
}

// Image types browsers may not decode, which /v1/resource/display converts. It mirrors the
// server's allow-list (application_context/resource_display_context.go); everything else
// (JPEG, PNG, GIF, WebP) keeps today's error overlay when it fails, so a transient network
// error can never pin a normal image to a downscaled copy.
const CONVERTIBLE_TYPES = new Set([
  'image/tiff',
  'image/heic',
  'image/heif',
  'image/vnd.adobe.photoshop',
  'image/x-photoshop',
  'image/jxl',
  'image/jp2',
  'image/avif',
  'image/bmp',
]);

/** True when a failed <img> of this content type may be shown through the server's converted preview. */
export function isConvertibleImage(contentType) {
  const base = (contentType || '').split(';')[0].trim().toLowerCase();
  return CONVERTIBLE_TYPES.has(base);
}

/**
 * The URL the item's file is requested from (the historical version's file URL once one is
 * shown). The runtime state is keyed by it; the URL a converted preview shows is the store's
 * currentDisplayedUrl().
 */
export function displayedUrl(item) {
  return item?.viewUrl || '';
}
