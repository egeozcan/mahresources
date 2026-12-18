import { displayedUrl, isConvertibleImage, mediaKind } from './mediaKind.js';

/**
 * What the viewer does when the browser cannot show or play the item on screen.
 *
 * Runtime state, one value for the item on screen (store.mediaState, keyed by the URL the item's
 * file is requested from, see navigation.js):
 *
 *   loading     the displayed URL is set; the spinner shows
 *   probing     the element failed and the file is being checked (a Range request), spinner stays
 *   ready       the media loaded
 *   error       the file is gone, the network failed, or a normal image failed: the "may have been
 *               deleted" overlay
 *   converted   an image the browser cannot decode is shown through GET /v1/resource/display
 *   unplayable  media the browser cannot play, or a conversion that failed: the fallback card
 *   novideo     video whose picture cannot be decoded but whose sound plays: the audio-card layout
 *
 * Each state ends when the displayed URL changes. Everything asynchronous here is fenced by a
 * token and the viewing session, so an answer that lands after the item was left is dropped.
 */

const FORMAT_NAMES = {
  'video/x-msvideo': 'AVI',
  'video/x-matroska': 'MKV',
  'video/quicktime': 'MOV',
  'video/mp4': 'MP4',
  'video/webm': 'WebM',
  'video/mpeg': 'MPEG',
  'video/x-flv': 'FLV',
  'video/x-ms-wmv': 'WMV',
  'video/3gpp': '3GP',
  'audio/midi': 'MIDI',
  'audio/x-midi': 'MIDI',
  'audio/mpeg': 'MP3',
  'audio/flac': 'FLAC',
  'audio/x-m4a': 'M4A',
  'audio/aac': 'AAC',
  'audio/wav': 'WAV',
  'audio/ogg': 'Ogg',
  'image/tiff': 'TIFF',
  'image/heic': 'HEIC',
  'image/heif': 'HEIF',
  'image/vnd.adobe.photoshop': 'PSD',
  'image/x-photoshop': 'PSD',
  'image/jxl': 'JPEG XL',
  'image/jp2': 'JPEG 2000',
  'image/avif': 'AVIF',
  'image/bmp': 'BMP',
};

/** The short name people know a content type by: "AVI" for video/x-msvideo. */
export function formatName(contentType) {
  const base = (contentType || '').split(';')[0].trim().toLowerCase();
  if (FORMAT_NAMES[base]) return FORMAT_NAMES[base];
  const subtype = (base.split('/')[1] || 'media').replace(/^(x-|vnd\.)/, '');
  return subtype.toUpperCase();
}

/**
 * Does the file still exist? A one-byte Range GET: the view route answers GET only (HEAD would
 * be a 405) and ServeContent answers 206. A 2xx is "exists"; any other status, and a network
 * failure, is "gone", which lands on the deleted overlay and is never worse than before.
 */
export async function probeExists(url, signal) {
  try {
    const response = await fetch(url, { headers: { Range: 'bytes=0-0' }, signal, credentials: 'same-origin' });
    response.body?.cancel?.().catch(() => {});
    return response.ok;
  } catch {
    return false;
  }
}

export const mediaFallbackState = {
  // The converted preview of one item: { sourceUrl, blobUrl, width, height } (the original size
  // comes from the response's X-Original-Width/Height headers, since the database often has none
  // for exactly these files). Single slot; the blob is revoked when another URL takes the state.
  _converted: null,
  // The audio-card layout of one video: { sourceUrl, note: '' | 'picture' | 'unknown', coverUrl, resolved }.
  _novideo: null,
  // Set by the watchdog when a load has not finished in stallTimeoutMs; tests shorten the timeout.
  stalled: false,
  stallTimeoutMs: 15000,
  _stallTimer: null,
  _mediaWork: null,
  _mediaWorkToken: 0,
};

export const mediaFallbackMethods = {
  // The state of the item on screen.
  currentMediaState() {
    return this._mediaStateFor(this.getCurrentItem());
  },
  isProbing() {
    return this.currentMediaState() === 'probing';
  },
  isConverted() {
    return this.currentMediaState() === 'converted';
  },
  isUnplayable() {
    return this.currentMediaState() === 'unplayable';
  },
  isNovideo() {
    return this.currentMediaState() === 'novideo';
  },

  // The URL the media element shows: the item's file, or its converted copy as a blob.
  currentDisplayedUrl() {
    const item = this.getCurrentItem();
    // An animation shows the frame-1 blob or a still of it, then the original bytes once the Worker has them (the runtime is keyed by the item's URL).
    if (this._animKey && this._animKey === displayedUrl(item)) {
      const shown = this.animOriginalSrc || this.animImgSrc;
      if (shown) return shown;
    }
    const converted = this._convertedFor(item);
    return converted && this.isConverted() ? converted.blobUrl : displayedUrl(item);
  },

  _convertedFor(item) {
    const url = displayedUrl(item);
    return url && this._converted?.sourceUrl === url ? this._converted : null;
  },

  // The original pixel width of a converted preview, so 100% zoom means original pixels.
  convertedOriginalSize() {
    const converted = this.isConverted() ? this._convertedFor(this.getCurrentItem()) : null;
    return converted?.width && converted?.height ? { width: converted.width, height: converted.height } : null;
  },

  zoomButtonTitle() {
    const size = this.convertedOriginalSize();
    return size ? `Choose zoom level (Converted, original ${size.width}x${size.height})` : 'Choose zoom level';
  },

  novideoFor(item) {
    const url = displayedUrl(item);
    return url && this._novideo?.sourceUrl === url ? this._novideo : null;
  },

  novideoNoteText(item) {
    const note = this.novideoFor(item)?.note;
    if (note === 'picture') return `This browser can't show the picture of this ${formatName(item?.contentType)} file. The sound still plays.`;
    if (note === 'unknown') return "If this file has a picture, this browser can't show it. The sound plays.";
    return '';
  },

  // The card's poster: the server's frame or cover for the resource or its displayed version.
  posterUrl(item, width = 600) {
    if (!item) return '';
    const version = item.displayedVersion;
    return version
      ? `/v1/resource/version/preview?versionId=${version.id}&width=${width}&v=${encodeURIComponent(version.hash || '')}`
      : `/v1/resource/preview?id=${item.id}&width=${width}&v=${encodeURIComponent(item.hash || '')}`;
  },

  _displayUrl(item) {
    const version = item.displayedVersion;
    const hash = version ? version.hash : item.hash;
    return `/v1/resource/display?id=${item.id}&v=${encodeURIComponent(hash || '')}${version ? `&versionId=${version.id}` : ''}`;
  },

  fallbackHeading(item) {
    return mediaKind(item) === 'image' ? "Can't show this image here" : "Can't play this file here";
  },

  fallbackText(item) {
    const verb = mediaKind(item) === 'image' ? 'show' : 'play';
    const type = item?.contentType || 'unknown type';
    return `This browser can't ${verb} ${formatName(type)} (${type}) files.`;
  },

  /**
   * An element of the item on screen failed. Returns true when the failure is being handled here
   * (a probe is out, or the item moved to a state of its own); false leaves it to the "could not
   * load" overlay.
   */
  _tryRecoverMediaError(event, item) {
    const kind = mediaKind(item);
    const state = this._mediaStateFor(item);

    // The converted copy itself would not display.
    if (state === 'converted') {
      this._enterUnplayable(item);
      return true;
    }
    if (state === 'probing') return true;

    const asImage = kind === 'image' || (kind === 'svg' && this.isHistoricalVersion?.());
    if (asImage) {
      if (!isConvertibleImage(item?.contentType)) return false;
      this._probeThen(item, (live, signal) => this._convert(item, live, signal));
      return true;
    }

    if (kind === 'video' || kind === 'audio') {
      const el = event?.target;
      const code = el?.error?.code;
      // 4 is SRC_NOT_SUPPORTED and 3 is DECODE; 2 (NETWORK) and the rest keep the overlay.
      if (code !== 3 && code !== 4) return false;
      if (el.currentTime > 0 || el.readyState >= 2) {
        // An error after frames were presented is a playback failure, not an unsupported file.
        this.loading = false;
        this._setMediaState(item, 'error');
        this.announce(`Playback error: ${item?.name || 'media'}`);
        return true;
      }
      this._probeThen(item, () => this._enterUnplayable(item));
      return true;
    }
    return false;
  },

  // Checks that the file exists, then runs onExists. A file that is gone is the deleted overlay.
  _probeThen(item, onExists) {
    const url = displayedUrl(item);
    this._cancelMediaWork();
    const work = new AbortController();
    this._mediaWork = work;
    const token = ++this._mediaWorkToken;
    const session = this._session;
    const live = () =>
      token === this._mediaWorkToken && session === this._session && this.isOpen && displayedUrl(this.getCurrentItem()) === url;

    this._setMediaState(item, 'probing');
    probeExists(url, work.signal).then((exists) => {
      if (!live()) return;
      if (!exists) {
        this._enterError(item);
        return;
      }
      return onExists(live, work.signal);
    });
  },

  _enterError(item) {
    this.loading = false;
    this._setMediaState(item, 'error');
    this.announce(`Failed to load ${this._mediaTypeLabel(item)}: ${item?.name || 'media'}`);
  },

  async _convert(item, live, signal) {
    try {
      const response = await fetch(this._displayUrl(item), { signal, credentials: 'same-origin' });
      if (!live()) return;
      if (!response.ok) {
        this._enterUnplayable(item);
        return;
      }
      const blob = await response.blob();
      if (!live()) return;
      this._dropFallbackAssets();
      this._converted = {
        sourceUrl: displayedUrl(item),
        blobUrl: URL.createObjectURL(blob),
        width: parseInt(response.headers.get('X-Original-Width') || '', 10) || 0,
        height: parseInt(response.headers.get('X-Original-Height') || '', 10) || 0,
      };
      // The spinner stays until the converted <img> loads (onMediaLoaded).
      this._setMediaState(item, 'converted');
      this.announce(`Showing a converted preview of ${item?.name || 'this image'}. This browser cannot display the original format.`);
    } catch {
      if (live()) this._enterUnplayable(item);
    }
  },

  _enterUnplayable(item) {
    this.loading = false;
    this._setMediaState(item, 'unplayable');
    const verb = mediaKind(item) === 'image' ? 'show' : 'play';
    this.announce(
      `Can't ${verb} ${item?.name || 'this file'}. This browser can't ${verb} ${formatName(item?.contentType)} files. Download and the resource page are available.`
    );
  },

  // loadedmetadata of the <video>: no picture dimensions means the sound plays over nothing.
  onVideoMetadata(event) {
    const el = event?.target;
    const item = this.getCurrentItem();
    if (!el || el.videoWidth !== 0 || mediaKind(item) !== 'video') return;
    if (!this._isEventForCurrentMedia(event)) return;
    this._enterNovideo(item);
  },

  async _enterNovideo(item) {
    const url = displayedUrl(item);
    this.loading = false;
    this._setMediaState(item, 'novideo');
    if (this.novideoFor(item)?.resolved) return;

    this._cancelMediaWork();
    const work = new AbortController();
    this._mediaWork = work;
    const token = ++this._mediaWorkToken;
    const session = this._session;
    const live = () =>
      token === this._mediaWorkToken && session === this._session && this.isOpen && displayedUrl(this.getCurrentItem()) === url;

    this._dropFallbackAssets();
    this._novideo = { sourceUrl: url, note: '', coverUrl: '', resolved: false };
    let note = 'unknown';
    let coverUrl = '';
    // The server decodes codecs the browser cannot, so its poster says whether a picture exists.
    // A historical version has no such lookup, so it gets the neutral note.
    if (!item.displayedVersion) {
      try {
        const response = await fetch(`/v1/resource/preview?id=${item.id}&width=600&v=${encodeURIComponent(item.hash || '')}&fallback=none`, {
          signal: work.signal,
          credentials: 'same-origin',
        });
        if (!live()) return;
        if (response.ok) {
          const blob = await response.blob();
          if (!live()) return;
          coverUrl = URL.createObjectURL(blob);
          note = 'picture';
        } else {
          const reason = await response.json().then((body) => body?.reason, () => '');
          if (!live()) return;
          note = reason === 'no-picture' ? 'none' : 'unknown';
        }
      } catch {
        if (!live()) return;
      }
    }
    this._novideo = { sourceUrl: url, note: note === 'none' ? '' : note, coverUrl, resolved: true };
    const text = this.novideoNoteText(item);
    if (text) this.announce(text);
  },

  // Cancels the probe, conversion or poster lookup in flight. A probe that had not answered is
  // not a verdict: the state goes back to loading, and the element, rebuilt on reopen, re-fires.
  _cancelMediaWork() {
    this._mediaWork?.abort();
    this._mediaWork = null;
    this._mediaWorkToken++;
    if (this.mediaState === 'probing') this._resetMediaState();
  },

  // Frees the blobs of a state that no longer applies.
  _dropFallbackAssets() {
    if (this._converted?.blobUrl) URL.revokeObjectURL(this._converted.blobUrl);
    if (this._novideo?.coverUrl) URL.revokeObjectURL(this._novideo.coverUrl);
    this._converted = null;
    this._novideo = null;
  },

  // Stalled-load watchdog: when the spinner is still up after stallTimeoutMs, offer Download.
  _armStallWatch() {
    clearTimeout(this._stallTimer);
    this._stallTimer = null;
    this.stalled = false;
    if (!this.loading) return;
    const session = this._session;
    const url = displayedUrl(this.getCurrentItem());
    this._stallTimer = setTimeout(() => {
      this._stallTimer = null;
      if (session !== this._session || !this.isOpen || !this.loading) return;
      if (url !== displayedUrl(this.getCurrentItem())) return;
      this.stalled = true;
      this.announce('Still loading. Download instead, or keep waiting.');
    }, this.stallTimeoutMs);
  },

  _clearStallWatch() {
    clearTimeout(this._stallTimer);
    this._stallTimer = null;
    this.stalled = false;
  },

  // A focused control (a card link, the stalled-load link, a player) can disappear when the item
  // changes. Focus would fall to <body>, outside the modal; it goes to the dialog instead.
  _rescueFocus() {
    if (typeof document === 'undefined') return;
    const dialog = document.querySelector('[role="dialog"][aria-modal="true"]');
    const focused = document.activeElement;
    if (!dialog || !focused || focused === dialog || !dialog.contains(focused)) return;
    const session = this._session;
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        if (session !== this._session || !this.isOpen) return;
        const now = document.activeElement;
        if (!now || now === document.body) dialog.focus();
      })
    );
  },
};
