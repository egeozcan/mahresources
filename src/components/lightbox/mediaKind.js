/**
 * The one place that decides what kind of media a content type is.
 *
 * Every question of the form "can the viewer show this", "is this a video" or "does zoom
 * apply" goes through here, so the template branches and the guards in the lightbox modules
 * cannot drift apart. src/components/lightbox/mediaKind.guard.test.ts fails on any other
 * module testing a content type's prefix.
 */

// Audio is recognised by mediaKind() but is not yet something the viewer opens. The stage
// that adds the audio card flips this to true; nothing else needs to change for item
// collection (navigation.js, blockGallery.js, editPanel.js) to start accepting audio.
export const AUDIO_IN_VIEWER = false;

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
  return kind === 'image' || kind === 'svg' || kind === 'video' || (AUDIO_IN_VIEWER && kind === 'audio');
}

/** The URL actually on screen for the item (the historical version's file URL once one is shown). */
export function displayedUrl(item) {
  return item?.viewUrl || '';
}
