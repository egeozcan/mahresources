/**
 * "Save frame" for videos in the lightbox.
 *
 * The frame is taken from the <video> element itself, drawn onto a canvas at the
 * video's native size, so what is saved is exactly the picture on screen. The
 * server's ffmpeg was the alternative and was rejected: a paused player sits
 * between two frame timestamps and `ffmpeg -ss` returns the first frame at or
 * after the time it is given, which is usually the next one.
 *
 * The PNG goes to POST /v1/resources/frame, which files it as a new resource
 * carrying the video's owner, groups, tags and category. The video is untouched.
 *
 * Captures do not wait for each other: grabbing several frames in a row is the
 * point. The result card shows the latest capture only, and an older upload that
 * finishes later is announced without taking the card back.
 *
 * All methods use `this` bound to the Alpine store.
 */

// How long a "saved" card stays up when nothing is hovering or focusing it.
// Errors stay until dismissed.
const SAVED_CARD_MS = 6000;

export const frameCaptureState = {
  // Whether the video on screen has a decoded frame to draw. Driven by the
  // element's loadeddata/emptied events.
  videoFrameReady: false,
  // Uploads still out, for the button's busy state.
  frameUploads: 0,
  // The card for the latest capture: { seq, status: 'saving'|'saved'|'duplicate'|'error',
  // label, thumbUrl, resourceId, message }, or null.
  frameCard: null,
  _frameSeq: 0,
  _frameCardTimer: null,
  // The pointer is over the card, or focus is inside it: either holds it open.
  _frameCardHover: false,
  _frameCardFocus: false,
};

/**
 * A position in a video to the millisecond: "1:23.457", "1:02:03.040".
 * Mirrors formatFrameTime on the server, which names the saved resource.
 */
export function formatFrameTime(seconds) {
  const ms = Math.round(Math.max(0, seconds) * 1000);
  const h = Math.floor(ms / 3_600_000);
  const m = Math.floor(ms / 60_000) % 60;
  const s = Math.floor(ms / 1000) % 60;
  const frac = String(ms % 1000).padStart(3, '0');
  const ss = String(s).padStart(2, '0');
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}.${frac}` : `${m}:${ss}.${frac}`;
}

export const frameCaptureMethods = {
  _currentVideoElement() {
    return document.querySelector('[data-lightbox-media] video');
  },

  // Save frame has a source: a video with a decoded frame, or a decoder-mode animation with a
  // composited current frame. The button and the S key both read this.
  canCaptureFrame() {
    return this.currentMediaKind() === 'video' ? this.videoFrameReady : this.animFrameReady && this.animMode === 'decoder';
  },

  // Whether the viewer offers Save frame for the item on screen at all.
  hasFrameSource() {
    return this.currentMediaKind() === 'video' || this.animMode === 'decoder';
  },

  // Called from the video's loadeddata, emptied and error events, and once when
  // the element mounts. The element is reused across navigation, so an event
  // queued for the previous video is ignored (see _isEventForCurrentMedia).
  onVideoFrameReadiness(event) {
    if (!this._isEventForCurrentMedia(event)) return;
    const video = event.target;
    this.videoFrameReady = video.readyState >= 2 && video.videoWidth > 0;
  },

  // Where the pixels of the next capture come from, read now before any await: the canvas, the
  // label that names it on the card, and the form fields that tell the server what it is a frame of.
  // Null (after announcing why) when there is nothing to capture.
  _captureSource(item) {
    if (this.animMode === 'decoder') {
      const frame = this._animCurrentFrame();
      if (!frame) {
        this.announce('The animation has no frame to save yet');
        return null;
      }
      const canvas = document.createElement('canvas');
      canvas.width = frame.width;
      canvas.height = frame.height;
      canvas.getContext('2d').drawImage(frame.bitmap, 0, 0);
      const fields = { frameIndex: String(frame.index + 1) };
      const versionId = item.displayedVersion?.id;
      if (versionId) fields.versionId = String(versionId);
      return { canvas, label: `Frame ${frame.index + 1}`, fields, saved: `Frame ${frame.index + 1} saved as a new image` };
    }
    const video = this._currentVideoElement();
    if (!video || video.readyState < 2 || !video.videoWidth || !video.videoHeight) {
      this.announce('The video has no frame to save yet');
      return null;
    }
    const canvas = document.createElement('canvas');
    canvas.width = video.videoWidth;
    canvas.height = video.videoHeight;
    canvas.getContext('2d').drawImage(video, 0, 0, canvas.width, canvas.height);
    // After a step the presented frame's own timestamp names it; otherwise wherever the video sits.
    const time = this.videoPresentedTime?.(video) ?? video.currentTime;
    const label = formatFrameTime(time);
    // A historical version names its own file: without versionId the server judges the capture by the
    // resource's current type (a PNG now, or a different video).
    const fields = { time: String(time) };
    const versionId = item.displayedVersion?.id;
    if (versionId) fields.versionId = String(versionId);
    return { canvas, label, fields, saved: `Frame at ${label} saved as a new image` };
  },

  async captureFrame() {
    const item = this.getCurrentItem();
    if (!item || !this.hasFrameSource()) return;

    // Everything that describes this capture is read now, before any await:
    // the video keeps playing and the viewer can move on while the upload is out.
    const sourceId = item.id;
    const historical = this.isHistoricalVersion?.() ? this.displayedVersionLabel?.() : '';
    const seq = ++this._frameSeq;

    let source;
    try {
      source = this._captureSource(item);
    } catch (err) {
      console.error('Failed to capture frame:', err);
      this._setFrameCard({ seq, status: 'error', label: '', message: 'This frame could not be captured.' });
      this.announce('Could not capture the frame');
      return;
    }
    if (!source) return;
    const { canvas, label, fields } = source;
    this._playShutter();
    // The card is claimed now, in click order. Encoding takes a moment and two
    // encodes can finish out of order; everything after this only patches the
    // card while it still belongs to this capture, and closing the viewer
    // drops it, so a late result never brings a card back.
    this._setFrameCard({ seq, status: 'saving', label });

    let blob;
    try {
      blob = await new Promise((resolve, reject) => {
        canvas.toBlob(b => (b ? resolve(b) : reject(new Error('The browser could not encode the frame'))), 'image/png');
      });
    } catch (err) {
      console.error('Failed to encode video frame:', err);
      this._finishFrameCard(seq, { status: 'error', message: 'This frame could not be captured.' });
      this.announce('Could not capture the frame');
      return;
    }
    if (this.frameCard?.seq === seq) {
      this.frameCard = { ...this.frameCard, thumbUrl: URL.createObjectURL(blob) };
    }

    this.frameUploads++;
    try {
      const body = new FormData();
      body.set('id', String(sourceId));
      for (const [name, value] of Object.entries(fields)) body.set(name, value);
      if (historical) body.set('comment', `Captured from ${historical}.`);
      body.set('frame', blob, 'frame.png');

      const response = await fetch('/v1/resources/frame', {
        method: 'POST',
        headers: { 'Accept': 'application/json' },
        body,
      });
      let data = null;
      try { data = await response.json(); } catch (_) { /* the status still says what happened */ }

      if (response.ok) {
        // The gallery behind the viewer gained a resource. Refresh it on close,
        // or now if the viewer was closed while the upload was out.
        if (this.isOpen) this.needsRefreshOnClose = true;
        else this.refreshPageContent?.();
        this._finishFrameCard(seq, { status: 'saved', resourceId: Number(data?.id) || 0 });
        this.announce(source.saved);
      } else if (response.status === 409 && data?.existingId) {
        this._finishFrameCard(seq, { status: 'duplicate', resourceId: Number(data.existingId) });
        this.announce(`This frame is already saved as resource ${data.existingId}`);
      } else {
        const message = data?.error || `Saving the frame failed (HTTP ${response.status})`;
        this._finishFrameCard(seq, { status: 'error', message });
        this.announce(`Could not save the frame: ${message}`);
      }
    } catch (err) {
      console.error('Failed to save video frame:', err);
      this._finishFrameCard(seq, { status: 'error', message: 'The frame could not be sent to the server.' });
      this.announce('Could not save the frame');
    } finally {
      this.frameUploads--;
    }
  },

  // A white flash over the video, the camera-shutter cue that a frame was
  // taken. Skipped under reduced motion; the result card still says so.
  _playShutter() {
    const flash = document.querySelector('[data-lightbox-media] [data-frame-flash]');
    if (!flash?.animate || window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return;
    flash.animate([{ opacity: 0.6 }, { opacity: 0 }], { duration: 300, easing: 'ease-out' });
  },

  _setFrameCard(card) {
    clearTimeout(this._frameCardTimer);
    this._frameCardTimer = null;
    this._frameCardHover = false;
    this._frameCardFocus = false;
    if (this.frameCard?.thumbUrl) URL.revokeObjectURL(this.frameCard.thumbUrl);
    this.frameCard = card;
  },

  // An upload that finishes after a newer capture started, or after the card
  // was dismissed, only announces: the card is not its to change.
  _finishFrameCard(seq, patch) {
    if (this.frameCard?.seq !== seq) return;
    this.frameCard = { ...this.frameCard, ...patch };
    if (patch.status === 'saved' || patch.status === 'duplicate') this._scheduleFrameCardHide();
  },

  _scheduleFrameCardHide() {
    clearTimeout(this._frameCardTimer);
    this._frameCardTimer = null;
    const card = this.frameCard;
    if (!card || this._frameCardHover || this._frameCardFocus) return;
    if (card.status !== 'saved' && card.status !== 'duplicate') return;
    this._frameCardTimer = setTimeout(() => {
      if (this.frameCard?.seq === card.seq) this.dismissFrameCard();
    }, SAVED_CARD_MS);
  },

  // kind is 'hover' or 'focus'. The card stays while either holds it, so moving
  // the pointer away never removes a link that still has focus.
  holdFrameCard(kind, held) {
    if (kind === 'hover') this._frameCardHover = held;
    else this._frameCardFocus = held;
    this._scheduleFrameCardHide();
  },

  // focusTarget: where focus goes when the card is dismissed from the keyboard.
  // The Save frame button is hidden once the viewer has moved on to an image,
  // so the dialog takes focus then rather than letting it fall to the body.
  dismissFrameCard(focusTarget = null) {
    clearTimeout(this._frameCardTimer);
    this._frameCardTimer = null;
    this._frameCardHover = false;
    this._frameCardFocus = false;
    if (this.frameCard?.thumbUrl) URL.revokeObjectURL(this.frameCard.thumbUrl);
    this.frameCard = null;
    if (!focusTarget) return;
    const target = focusTarget.getClientRects?.().length ? focusTarget : focusTarget.closest?.('[role="dialog"]');
    target?.focus?.();
  },

  frameCardResourceUrl() {
    return this.frameCard?.resourceId ? `/resource?id=${this.frameCard.resourceId}` : '';
  },
};
