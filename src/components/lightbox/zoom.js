/**
 * Zoom and pan state/methods for the lightbox store.
 * All methods use `this` which is bound to the Alpine store.
 */
export const zoomState = {
  // Fullscreen state
  isFullscreen: false,

  // Zoom state
  zoomLevel: 1,
  minZoom: 1,
  maxZoom: 5,
  panX: 0,
  panY: 0,

  // Image dimensions for pan bounds
  imageRect: null,
  containerRect: null,

  // Mirrors the zoom preset popover's open state for the trigger's aria-expanded
  zoomPresetsOpen: false,

  // Track when to disable CSS transitions for smooth real-time interaction
  animationsDisabled: false,
  animationTimeout: null,
};

export const zoomMethods = {
  fullscreenSupported() {
    return !!(document.fullscreenEnabled || document.webkitFullscreenEnabled);
  },

  async toggleFullscreen() {
    if (!this.fullscreenSupported()) return;

    const container = document.querySelector('[role="dialog"][aria-modal="true"]');
    if (!container) return;

    try {
      if (!this.isFullscreen) {
        if (container.requestFullscreen) {
          await container.requestFullscreen();
        } else if (container.webkitRequestFullscreen) {
          await container.webkitRequestFullscreen();
        }
      } else {
        if (document.exitFullscreen) {
          await document.exitFullscreen();
        } else if (document.webkitExitFullscreen) {
          await document.webkitExitFullscreen();
        }
      }
    } catch (err) {
      console.error('Fullscreen toggle failed:', err);
    }
  },

  isZoomed() {
    return this.zoomLevel > 1;
  },

  setZoomLevel(level) {
    const oldLevel = this.zoomLevel;
    this.zoomLevel = Math.max(this.minZoom, Math.min(this.maxZoom, level));

    if (this.zoomLevel !== oldLevel) {
      if (this.zoomLevel === 1) {
        this.panX = 0;
        this.panY = 0;
      }
    }
  },

  resetZoom() {
    this.zoomLevel = 1;
    this.panX = 0;
    this.panY = 0;
    this.hideZoomPresets();
  },

  hideZoomPresets() {
    const p = document.getElementById('zoom-preset-popover');
    if (p?.matches(':popover-open')) p.hidePopover();
  },

  showZoomPresets(btn) {
    const p = document.getElementById('zoom-preset-popover');
    if (!p) return;

    if (p.matches(':popover-open')) {
      p.hidePopover();
      return;
    }

    const metrics = this.nativeZoomMetrics();
    const presets = this.zoomPresets();
    if (!presets.length) return;

    const self = this;
    p.innerHTML = '';
    // Property handlers, not addEventListener: the popover element outlives every open.
    p.ontoggle = (e) => { self.zoomPresetsOpen = e.newState === 'open'; };
    // Escape closes only the popover. Without this it bubbled to the viewer's window
    // handler and closed the whole lightbox.
    p.onkeydown = (e) => {
      if (e.key !== 'Escape') return;
      e.preventDefault();
      e.stopPropagation();
      p.hidePopover();
      btn.focus();
    };
    Object.assign(p.style, {
      background: 'rgba(0,0,0,0.8)',
      backdropFilter: 'blur(8px)',
      border: '1px solid rgba(255,255,255,0.1)',
      borderRadius: '0.375rem',
      padding: '0.25rem 0',
      margin: '0',
      minWidth: '13rem',
      textAlign: 'center',
      color: 'white',
      fontSize: '0.875rem',
    });

    if (metrics) {
      const sliderWrap = document.createElement('div');
      sliderWrap.style.cssText = 'display:flex;align-items:center;gap:0.625rem;padding:0.5rem 0.75rem 0.375rem;';
      sliderWrap.addEventListener('click', (e) => e.stopPropagation());
      sliderWrap.addEventListener('pointerdown', (e) => e.stopPropagation());
      sliderWrap.addEventListener('mousedown', (e) => e.stopPropagation());

      const slider = document.createElement('input');
      slider.type = 'range';
      slider.min = String(metrics.fitNativePct);
      slider.max = String(metrics.maxNativePct);
      slider.step = '1';
      slider.value = String(metrics.currentNativePct);
      slider.setAttribute('aria-label', 'Zoom level');
      slider.setAttribute('aria-valuetext', metrics.currentNativePct + '%');
      slider.style.cssText = 'width:8.5rem;cursor:pointer;accent-color:white;';

      const readout = document.createElement('span');
      readout.style.cssText = 'min-width:3rem;text-align:right;font-variant-numeric:tabular-nums;color:white;';

      const updateReadout = () => {
        const rounded = Math.round(Number(slider.value));
        readout.textContent = rounded + '%';
        slider.setAttribute('aria-valuetext', rounded + '%');
      };
      updateReadout();

      slider.addEventListener('keydown', (e) => {
        // Escape goes on to the popover's own handler, which closes it and refocuses the trigger.
        if (e.key !== 'Escape') e.stopPropagation();
      });
      slider.addEventListener('input', (e) => {
        e.stopPropagation();
        self.setNativeZoom(Number(slider.value), {
          closePopover: false,
          announce: false,
          resetPan: false,
        });
        updateReadout();
      });
      slider.addEventListener('change', (e) => {
        e.stopPropagation();
        self.setNativeZoom(Number(slider.value), {
          closePopover: false,
          announce: true,
          resetPan: false,
        });
        updateReadout();
      });

      sliderWrap.appendChild(slider);
      sliderWrap.appendChild(readout);
      p.appendChild(sliderWrap);
    }

    for (const preset of presets) {
      const item = document.createElement('button');
      item.type = 'button';
      item.textContent = preset.label;
      item.style.cssText = 'display:block;width:100%;padding:0.375rem 0.75rem;transition:background 150ms;font-variant-numeric:tabular-nums;background:none;border:none;color:inherit;cursor:pointer;font-size:inherit;';
      item.addEventListener('mouseenter', () => item.style.background = 'rgba(255,255,255,0.2)');
      item.addEventListener('mouseleave', () => item.style.background = 'none');
      item.addEventListener('click', (e) => {
        e.stopPropagation();
        self.setNativeZoom(preset.nativePct);
        // The preset closes the popover and takes the focused button with it.
        btn.focus();
      });
      p.appendChild(item);
    }

    // Position above the button, centered
    const rect = btn.getBoundingClientRect();
    p.showPopover();
    const popRect = p.getBoundingClientRect();
    p.style.position = 'fixed';
    p.style.left = (rect.left + rect.width / 2 - popRect.width / 2) + 'px';
    p.style.top = (rect.top - popRect.height - 4) + 'px';
    p.style.bottom = 'auto';
    p.style.right = 'auto';
    // Move focus in, so a keyboard user can reach the controls they just opened.
    p.querySelector('input, button')?.focus();
  },

  announceZoom() {
    if (this.zoomLevel === 1) {
      this.announce('Zoom reset to 100%');
    } else {
      this.announce(`Zoomed to ${Math.round(this.zoomLevel * 100)}%`);
    }
  },

  nativeZoomPercent() {
    // Read reactive properties so Alpine re-evaluates when they change
    const loading = this.loading;

    const item = this.getCurrentItem();
    if (!item || !this.isZoomable() || loading) return null;

    const metrics = this.nativeZoomMetrics();
    if (!metrics) return null;

    return metrics.currentNativePct + '%';
  },

  nativeZoomMetrics() {
    const media = this.getMediaElement();
    if (!media) return null;

    const el = media.element;
    // A converted preview is smaller than the file it stands for: 100% means the original's pixels.
    const naturalW = this.convertedOriginalSize()?.width || el.naturalWidth;
    const displayedW = el.clientWidth;
    const displayedH = el.clientHeight;
    if (!naturalW || !displayedW || !displayedH) return null;

    const fitNativePct = Math.max(1, Math.round((displayedW / naturalW) * 100));
    const maxNativePct = Math.max(
      fitNativePct,
      Math.round((this.maxZoom * displayedW / naturalW) * 100)
    );
    const rawCurrentNativePct = Math.round((this.zoomLevel * displayedW / naturalW) * 100);
    const currentNativePct = Math.max(fitNativePct, Math.min(maxNativePct, rawCurrentNativePct));

    return {
      displayedW,
      displayedH,
      naturalW,
      fitNativePct,
      maxNativePct,
      currentNativePct,
    };
  },

  zoomPresets() {
    const metrics = this.nativeZoomMetrics();
    if (!metrics) return [];

    const { displayedW, displayedH, naturalW, fitNativePct } = metrics;
    const candidates = [25, 50, 100, 200, 300, 500];

    const presets = [{label: 'Fit (' + fitNativePct + '%)', nativePct: null}];

    // Add "Stretch" option when the image at fit size is smaller than the available space
    const availW = window.innerWidth * 0.9;
    const availH = window.innerHeight * 0.9;
    if (displayedW && displayedH) {
      const stretchZoom = Math.min(availW / displayedW, availH / displayedH);
      if (stretchZoom > 1.01 && stretchZoom <= this.maxZoom) {
        const stretchNativePct = Math.round(stretchZoom * displayedW / naturalW * 100);
        presets.push({label: 'Stretch (' + stretchNativePct + '%)', nativePct: 'stretch'});
      }
    }

    for (const pct of candidates) {
      const zoomForPct = (pct / 100) * (naturalW / displayedW);
      if (zoomForPct >= this.minZoom && zoomForPct <= this.maxZoom && pct !== fitNativePct) {
        presets.push({label: pct + '%', nativePct: pct});
      }
    }

    return presets;
  },

  setNativeZoom(nativePct, options = {}) {
    const {
      closePopover = true,
      announce = true,
      resetPan = true,
    } = options;

    if (closePopover) this.hideZoomPresets();

    if (nativePct === null) {
      this.setZoomLevel(1);
      if (announce) this.announceZoom();
      return;
    }

    const metrics = this.nativeZoomMetrics();
    if (!metrics) return;

    let targetZoom;
    if (nativePct === 'stretch') {
      const availW = window.innerWidth * 0.9;
      const availH = window.innerHeight * 0.9;
      targetZoom = Math.min(availW / metrics.displayedW, availH / metrics.displayedH);
    } else {
      const numericPct = Number(nativePct);
      if (!Number.isFinite(numericPct)) return;
      const clampedPct = Math.max(metrics.fitNativePct, Math.min(metrics.maxNativePct, numericPct));
      targetZoom = (clampedPct / 100) * (metrics.naturalW / metrics.displayedW);
    }

    if (resetPan) {
      this.panX = 0;
      this.panY = 0;
    }
    this.setZoomLevel(targetZoom);
    this.constrainPan();
    if (announce) this.announceZoom();
  },

  getMediaElement() {
    // Only still media is measured: the audio card's cover art and a video never count.
    if (!this.isZoomable()) return null;
    const el = document.querySelector('[data-lightbox-media] img, [data-lightbox-media] object');
    if (!el) return null;
    return { element: el, rect: el.getBoundingClientRect() };
  },

  getContainerRect() {
    const container = document.querySelector('[role="dialog"] .relative.max-h-\\[90vh\\]');
    return container?.getBoundingClientRect() || null;
  },

  constrainPan() {
    if (this.zoomLevel <= 1) {
      this.panX = 0;
      this.panY = 0;
      return;
    }

    const media = this.getMediaElement();
    const containerRect = this.getContainerRect();
    if (!media || !containerRect) return;

    const el = media.element;
    const displayedWidth = el.clientWidth;
    const displayedHeight = el.clientHeight;
    const zoomedWidth = displayedWidth * this.zoomLevel;
    const zoomedHeight = displayedHeight * this.zoomLevel;
    const maxPanX = Math.max(0, (zoomedWidth - containerRect.width) / 2 / this.zoomLevel);
    const maxPanY = Math.max(0, (zoomedHeight - containerRect.height) / 2 / this.zoomLevel);

    this.panX = Math.max(-maxPanX, Math.min(maxPanX, this.panX));
    this.panY = Math.max(-maxPanY, Math.min(maxPanY, this.panY));
  },

  // True while a pan or zoom gesture is in flight. The media binds will-change to it.
  isGesturing() {
    return this.animationsDisabled || this.isDragging || this.pinchStartDistance !== null;
  },

  disableAnimations() {
    this.animationsDisabled = true;

    if (this.animationTimeout) {
      clearTimeout(this.animationTimeout);
    }

    this.animationTimeout = setTimeout(() => {
      this.animationsDisabled = false;
      this.animationTimeout = null;
    }, 100);
  },
};
