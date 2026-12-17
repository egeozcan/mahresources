/**
 * Touch, mouse drag, and wheel gesture handling for the lightbox store.
 * All methods use `this` which is bound to the Alpine store.
 */
export const gestureState = {
  // Touch handling
  touchStartX: null,
  touchStartY: null,

  // Pinch tracking
  pinchStartDistance: null,
  pinchStartZoom: null,
  pinchStartCenterX: null,
  pinchStartCenterY: null,
  pinchCenterX: null,
  pinchCenterY: null,
  // True once the two-finger distance changed materially, i.e. it was a real pinch-zoom
  // rather than a flat two-finger swipe — used to suppress accidental swipe-nav (BH: H6).
  _pinchScaleDeviated: false,

  // Pinch zoom-toward-center tracking
  pinchOriginX: null,
  pinchOriginY: null,
  pinchImageX: null,
  pinchImageY: null,

  // Mouse drag tracking
  isDragging: false,
  dragStartX: null,
  dragStartY: null,
  dragStartPanX: null,
  dragStartPanY: null,
  dragVelocityX: 0,
  dragVelocityY: 0,
  lastDragTime: null,
  lastDragX: null,
  lastDragY: null,

  // Shared navigation debounce — prevents touch→synthesized-mouse double-fire
  _navDebounce: false,

  // Set when a drag ends far enough from where it began that the click the browser
  // synthesizes on top of it is a leftover, not an intent. See consumeDragClick.
  _suppressNextClick: false,
};

// Below this the pointer barely moved, so the click really is a click.
const DRAG_CLICK_SUPPRESSION_PX = 5;

// Height of the band at the bottom of a video taken to be its native control bar.
const VIDEO_CONTROLS_BAND_PX = 48;

export const gestureMethods = {
  getPinchDistance(touches) {
    const dx = touches[0].clientX - touches[1].clientX;
    const dy = touches[0].clientY - touches[1].clientY;
    return Math.sqrt(dx * dx + dy * dy);
  },

  // The native controls are not in the DOM, so the bottom band of the video stands in for them.
  // A native <audio> element is nothing but controls (about 54 px tall), so all of it counts:
  // dragging its seek bar must not swipe to the next item.
  _touchOnVideoControls(event) {
    const media = event.target.closest?.('video, audio');
    if (!media || !event.touches?.length) return false;
    if (media.tagName === 'AUDIO') return true;
    const rect = media.getBoundingClientRect();
    return event.touches[0].clientY > rect.bottom - VIDEO_CONTROLS_BAND_PX;
  },

  getPinchCenter(touches) {
    return {
      x: (touches[0].clientX + touches[1].clientX) / 2,
      y: (touches[0].clientY + touches[1].clientY) / 2
    };
  },

  handleTouchStart(event) {
    // Ignore touches that start on a surface with its own gestures: the side panels (a
    // sideways scroll in the full-screen mobile tags panel changed the image underneath),
    // the zoom popover's slider (dragging it panned the image), and a video's native control
    // bar, where scrubbing the seek bar changed the item. The rest of the video still swipes.
    if (event.target.closest('[data-edit-panel], [data-quick-tag-panel], #zoom-preset-popover') ||
        this._touchOnVideoControls(event)) {
      this.touchStartX = null;
      this.touchStartY = null;
      return;
    }

    // Three or more fingers: reset all gesture state and bail so leftover single/pinch
    // coordinates cannot drive a phantom swipe when fingers lift (BH: M6).
    if (event.touches.length > 2) {
      this.touchStartX = null;
      this.touchStartY = null;
      this.pinchStartDistance = null;
      this._pinchScaleDeviated = false;
      return;
    }

    if (event.touches.length === 2) {
      // Pinch gesture start
      event.preventDefault();
      // Clear any single-finger swipe coordinate so the leftover value cannot be used as a
      // swipe origin once the pinch decays back to one finger (BH: M5).
      this.touchStartX = null;
      this.touchStartY = null;
      this._pinchScaleDeviated = false;
      this.pinchStartDistance = this.getPinchDistance(event.touches);
      this.pinchStartZoom = this.zoomLevel;
      const center = this.getPinchCenter(event.touches);
      this.pinchStartCenterX = center.x;
      this.pinchStartCenterY = center.y;
      this.pinchCenterX = center.x;
      this.pinchCenterY = center.y;

      const media = this.getMediaElement();
      if (media) {
        const rect = media.rect;
        const rectCenterX = rect.left + rect.width / 2;
        const rectCenterY = rect.top + rect.height / 2;
        this.pinchOriginX = rectCenterX - this.zoomLevel * this.panX;
        this.pinchOriginY = rectCenterY - this.zoomLevel * this.panY;
        this.pinchImageX = (center.x - this.pinchOriginX) / this.zoomLevel - this.panX;
        this.pinchImageY = (center.y - this.pinchOriginY) / this.zoomLevel - this.panY;
      } else {
        this.pinchOriginX = null;
        this.pinchOriginY = null;
        this.pinchImageX = null;
        this.pinchImageY = null;
      }
    } else if (event.touches.length === 1) {
      this.touchStartX = event.touches[0].clientX;
      this.touchStartY = event.touches[0].clientY;
      if (this.isZoomed()) {
        this.dragStartPanX = this.panX;
        this.dragStartPanY = this.panY;
      }
    }
  },

  handleTouchMove(event) {
    if (!this.isZoomable()) return;

    if (event.touches.length === 2) {
      event.preventDefault();

      const center = this.getPinchCenter(event.touches);

      if (this.pinchStartDistance !== null) {
        this.disableAnimations();
        const currentDistance = this.getPinchDistance(event.touches);
        const scale = currentDistance / this.pinchStartDistance;
        // Record whether the finger distance changed materially: a true pinch-zoom, vs a
        // flat two-finger swipe where the fingers stay roughly equidistant (BH: H6).
        if (Math.abs(scale - 1) > 0.15) {
          this._pinchScaleDeviated = true;
        }
        this.setZoomLevel(this.pinchStartZoom * scale);

        if (this.pinchOriginX !== null) {
          this.panX = (center.x - this.pinchOriginX) / this.zoomLevel - this.pinchImageX;
          this.panY = (center.y - this.pinchOriginY) / this.zoomLevel - this.pinchImageY;
          this.constrainPan();
        }

        this.pinchCenterX = center.x;
        this.pinchCenterY = center.y;
      }
    } else if (event.touches.length === 1 && this.isZoomed()) {
      if (this.touchStartX !== null) {
        event.preventDefault();
        this.disableAnimations();
        const dx = event.touches[0].clientX - this.touchStartX;
        const dy = event.touches[0].clientY - this.touchStartY;
        this.panX = (this.dragStartPanX || 0) + dx / this.zoomLevel;
        this.panY = (this.dragStartPanY || 0) + dy / this.zoomLevel;
        this.constrainPan();
      }
    }
  },

  handleTouchEnd(event) {
    // Handle pinch/two-finger gesture end
    if (this.pinchStartDistance !== null) {
      if (this.zoomLevel < this.minZoom) {
        this.setZoomLevel(this.minZoom);
      }

      // Only treat the two-finger gesture as a navigation swipe when the fingers stayed
      // roughly equidistant (a real two-finger swipe). A pinch-zoom that happens to drift
      // sideways and end back at <= 1x must NOT navigate (BH: H6).
      if (!this.isZoomed() && !this._pinchScaleDeviated &&
          this.pinchStartCenterX !== null && this.pinchCenterX !== null) {
        const diffX = this.pinchStartCenterX - this.pinchCenterX;
        if (Math.abs(diffX) > 50 && !this._navDebounce) {
          this._navDebounce = true;
          setTimeout(() => { this._navDebounce = false; }, 300);
          if (diffX > 0) {
            this.next();
          } else {
            this.prev();
          }
        }
      }

      const startZoom = this.pinchStartZoom;
      this.pinchStartDistance = null;
      this.pinchStartZoom = null;
      this.pinchStartCenterX = null;
      this.pinchStartCenterY = null;
      this.pinchCenterX = null;
      this.pinchCenterY = null;
      this.pinchOriginX = null;
      this.pinchOriginY = null;
      this.pinchImageX = null;
      this.pinchImageY = null;
      this._pinchScaleDeviated = false;
      // Clear any stale single-finger swipe origin so a follow-on one-finger drag does not
      // measure against a pre-pinch coordinate (BH: M5).
      this.touchStartX = null;
      this.touchStartY = null;
      // Only a gesture that changed the zoom has anything to say; announcing after a
      // two-finger swipe overwrote the position message next()/prev() had just made.
      if (this.zoomLevel !== startZoom) this.announceZoom();
      return;
    }

    // If fingers are still on the screen, this is not a completed single-finger swipe —
    // do not navigate from an arbitrary lifted finger (BH: M6).
    if (event.touches.length > 0) {
      this.touchStartX = null;
      this.touchStartY = null;
      return;
    }

    if (this.touchStartX === null) return;

    const touchEndX = event.changedTouches[0].clientX;
    const touchEndY = event.changedTouches[0].clientY;
    const diffX = this.touchStartX - touchEndX;
    const diffY = this.touchStartY - touchEndY;

    if (Math.abs(diffX) > Math.abs(diffY) && Math.abs(diffX) > 50) {
      if (this.isZoomed()) {
        // Pan is handled by handleTouchMove, swipe ignored when zoomed
      } else {
        if (this._navDebounce) return;
        this._navDebounce = true;
        setTimeout(() => { this._navDebounce = false; }, 300);

        if (diffX > 0) {
          this.next();
        } else {
          this.prev();
        }
      }
    }

    this.touchStartX = null;
    this.touchStartY = null;
  },

  /**
   * Wheel handling:
   * - Ctrl/pinch-wheel zooms the image toward the cursor (images only).
   * - When zoomed, the wheel pans the image.
   * - Otherwise the wheel navigates between items, one step per wheel event
   *   with no momentum throttle. This also drives navigation while a video is
   *   shown, since videos are never zoomable.
   */
  handleWheel(event) {
    // Always prevent default for wheel events in the lightbox to stop
    // browser back/forward swipe gestures on Mac trackpads.
    event.preventDefault();

    const zoomable = this.isZoomable();

    if (event.ctrlKey && zoomable) {
      this.disableAnimations();

      const media = this.getMediaElement();
      const oldZoom = this.zoomLevel;
      const oldPanX = this.panX;
      const oldPanY = this.panY;

      const factor = Math.pow(1.002, -event.deltaY);
      this.setZoomLevel(this.zoomLevel * factor);
      const newZoom = this.zoomLevel;

      if (newZoom !== oldZoom && media) {
        const rect = media.rect;
        const rectCenterX = rect.left + rect.width / 2;
        const rectCenterY = rect.top + rect.height / 2;
        const originX = rectCenterX - oldZoom * oldPanX;
        const originY = rectCenterY - oldZoom * oldPanY;
        const cursorRelX = event.clientX - originX;
        const cursorRelY = event.clientY - originY;
        this.panX = oldPanX + cursorRelX * (1 / newZoom - 1 / oldZoom);
        this.panY = oldPanY + cursorRelY * (1 / newZoom - 1 / oldZoom);
        this.constrainPan();
      }

      if (!this._zoomAnnounceDebounce) {
        this._zoomAnnounceDebounce = true;
        setTimeout(() => {
          this.announceZoom();
          this._zoomAnnounceDebounce = false;
        }, 500);
      }
      return;
    }

    if (zoomable && this.isZoomed()) {
      this.disableAnimations();
      this.panX -= event.deltaX / this.zoomLevel;
      this.panY -= event.deltaY / this.zoomLevel;
      this.constrainPan();
      return;
    }

    // Navigate between items — one step per wheel event, no throttling.
    const absX = Math.abs(event.deltaX);
    const absY = Math.abs(event.deltaY);
    const navDelta = absY > absX ? event.deltaY : event.deltaX;

    if (Math.abs(navDelta) > 10) {
      if (navDelta > 0) {
        this.next();
      } else {
        this.prev();
      }
    }
  },

  handleDoubleClick(event) {
    if (!this.isZoomable()) return;

    event.preventDefault();

    if (this.zoomLevel === 1) {
      const media = this.getMediaElement();
      if (!media) return;

      const el = media.element;
      const displayedWidth = el.clientWidth;
      const displayedHeight = el.clientHeight;
      // A still-loading or zero-dimension image would make nativeZoom NaN (BH: C1).
      if (!displayedWidth || !displayedHeight) return;

      const nativeWidth = el.naturalWidth || displayedWidth;
      const nativeHeight = el.naturalHeight || displayedHeight;
      const nativeZoom = Math.max(nativeWidth / displayedWidth, nativeHeight / displayedHeight);
      const targetZoom = Math.max(this.minZoom + 0.01, Math.min(this.maxZoom, nativeZoom));

      const rect = media.rect;
      const clickRelX = event.clientX - (rect.left + rect.width / 2);
      const clickRelY = event.clientY - (rect.top + rect.height / 2);

      this.panX = -clickRelX;
      this.panY = -clickRelY;

      this.setZoomLevel(targetZoom);
      this.constrainPan();
      this.announceZoom();
    } else {
      this.setZoomLevel(1);
      this.announceZoom();
    }
  },

  handleMouseDown(event) {
    // Primary button only: a right-click (context menu) drag must not pan or navigate.
    if (event.button !== 0) return;
    if (!this.isZoomable()) return;
    if (event.target.closest('button')) return;
    if (event.target.closest('[data-edit-panel]')) return;

    event.preventDefault();
    this._suppressNextClick = false;
    this.isDragging = true;
    this.dragStartX = event.clientX;
    this.dragStartY = event.clientY;
    this.dragStartPanX = this.panX;
    this.dragStartPanY = this.panY;
    this.lastDragX = event.clientX;
    this.lastDragY = event.clientY;
    this.lastDragTime = performance.now();
    this.dragVelocityX = 0;
    this.dragVelocityY = 0;
  },

  handleMouseMove(event) {
    if (!this.isDragging) return;

    const now = performance.now();
    const dt = now - this.lastDragTime;

    if (dt > 0) {
      this.dragVelocityX = (event.clientX - this.lastDragX) / dt;
      this.dragVelocityY = (event.clientY - this.lastDragY) / dt;
    }

    this.lastDragX = event.clientX;
    this.lastDragY = event.clientY;
    this.lastDragTime = now;

    if (this.isZoomed()) {
      this.disableAnimations();
      const dx = event.clientX - this.dragStartX;
      const dy = event.clientY - this.dragStartY;
      this.panX = this.dragStartPanX + dx / this.zoomLevel;
      this.panY = this.dragStartPanY + dy / this.zoomLevel;
      this.constrainPan();
    }
  },

  handleMouseUp(event) {
    if (!this.isDragging) return;

    const dx = event.clientX - this.dragStartX;
    const dy = event.clientY - this.dragStartY;
    const distance = Math.sqrt(dx * dx + dy * dy);
    const speed = Math.sqrt(this.dragVelocityX ** 2 + this.dragVelocityY ** 2);

    this.isDragging = false;
    // mousedown, move, mouseup on the same element still synthesizes a click, and the
    // letterbox area around the image closes the viewer on @click.self. Panning a zoomed
    // image or swiping to the next one therefore dismissed the lightbox outright whenever
    // the pointer happened to be released over the background.
    this._suppressNextClick = distance > DRAG_CLICK_SUPPRESSION_PX;

    if (!this.isZoomed()) {
      const threshold = 0.3;
      const minDistance = 30;

      // The whole drag must be mostly horizontal too: the last mousemove's velocity alone let
      // a long vertical drag that ended in a small sideways flick change the item.
      if (Math.abs(this.dragVelocityX) > Math.abs(this.dragVelocityY) && Math.abs(dx) > Math.abs(dy)) {
        if ((speed > threshold || distance > minDistance) && !this._navDebounce) {
          this._navDebounce = true;
          setTimeout(() => { this._navDebounce = false; }, 300);
          if (dx < 0) {
            this.next();
          } else if (dx > 0) {
            this.prev();
          }
        }
      }
    }

    this.dragStartX = null;
    this.dragStartY = null;

    const dialog = document.querySelector('[role="dialog"][aria-modal="true"]');
    if (dialog) dialog.focus();
  },

  // True when the click about to be handled is the tail of a drag the user just finished.
  // One-shot: a genuine click that follows is unaffected.
  consumeDragClick() {
    const suppress = this._suppressNextClick;
    this._suppressNextClick = false;
    return suppress;
  },
};
