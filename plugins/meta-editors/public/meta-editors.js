(function () {
  if (!window.MahMetaEditors || window.__mahMetaEditorsRegistered) {
    return;
  }
  window.__mahMetaEditorsRegistered = true;

  var HEX_RE = /^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/;

  function expandShortHex(hex) {
    if (/^#[0-9a-fA-F]{3}$/.test(hex)) {
      return (
        '#' +
        hex[1] + hex[1] +
        hex[2] + hex[2] +
        hex[3] + hex[3]
      ).toLowerCase();
    }
    return hex.toLowerCase();
  }

  // -------------------------------------------------------------------------
  // 1. star-rating
  // -------------------------------------------------------------------------
  window.MahMetaEditors.register('plugin:meta-editors:star-rating', {
    mount: function (root, ctx) {
      var group = root.querySelector('[role="radiogroup"]');
      var buttons = Array.prototype.slice.call(root.querySelectorAll('.pme-star-btn'));
      var readout = root.querySelector('.pme-star-readout');
      var clearBtn = root.querySelector('.pme-star-clear');
      var max = buttons.length || 5;
      var minVal = typeof ctx.schema?.minimum === 'number' ? ctx.schema.minimum : 1;
      var readOnly = Boolean(ctx.readOnly);
      var required = Boolean(ctx.required);
      var current = typeof ctx.value === 'number' && !Number.isNaN(ctx.value) ? ctx.value : null;
      var hover = 0;

      function renderStars() {
        var display = hover || current || 0;
        var activeTabIdx = current != null && current >= 1 && current <= max ? current - 1 : 0;
        buttons.forEach(function (btn, idx) {
          var starVal = idx + 1;
          var checked = current === starVal;
          btn.setAttribute('aria-checked', checked ? 'true' : 'false');
          btn.setAttribute('data-filled', starVal <= display ? 'true' : 'false');
          btn.tabIndex = idx === activeTabIdx ? 0 : -1;
          btn.disabled = readOnly;
        });
        if (readout) {
          readout.textContent = current != null ? current + ' / ' + max : 'Not rated';
        }
        if (clearBtn) {
          clearBtn.hidden = current == null || readOnly;
        }
      }

      function commit(nextVal) {
        if (readOnly) return;
        current = nextVal;
        renderStars();
        ctx.setValue(nextVal == null ? undefined : nextVal);
      }

      buttons.forEach(function (btn, idx) {
        var starVal = idx + 1;
        btn.addEventListener('click', function () {
          if (readOnly) return;
          if (current === starVal && !required) {
            commit(null);
          } else {
            commit(starVal);
          }
        });
        btn.addEventListener('mouseenter', function () {
          if (readOnly) return;
          hover = starVal;
          renderStars();
        });
        btn.addEventListener('mouseleave', function () {
          hover = 0;
          renderStars();
        });
        btn.addEventListener('keydown', function (ev) {
          if (readOnly) return;
          var target = null;
          if (ev.key === 'ArrowRight' || ev.key === 'ArrowUp') {
            ev.preventDefault();
            target = Math.min(max, (current || 0) + 1);
          } else if (ev.key === 'ArrowLeft' || ev.key === 'ArrowDown') {
            ev.preventDefault();
            target = Math.max(1, (current || 2) - 1);
          } else if (ev.key === 'Home') {
            ev.preventDefault();
            target = 1;
          } else if (ev.key === 'End') {
            ev.preventDefault();
            target = max;
          } else if (ev.key === ' ' || ev.key === 'Enter') {
            ev.preventDefault();
            commit(starVal);
            return;
          } else if ((ev.key === 'Backspace' || ev.key === 'Delete' || ev.key === '0') && !required) {
            ev.preventDefault();
            commit(null);
            return;
          }
          if (target != null) {
            commit(target);
            var nextBtn = buttons[target - 1];
            if (nextBtn) nextBtn.focus();
          }
        });
      });

      if (clearBtn) {
        clearBtn.addEventListener('click', function () {
          if (readOnly) return;
          commit(null);
          if (buttons[0]) buttons[0].focus();
        });
      }

      renderStars();

      return {
        update: function (nextCtx) {
          required = Boolean(nextCtx.required);
          if (nextCtx.changed && nextCtx.changed.value) {
            current = typeof nextCtx.value === 'number' && !Number.isNaN(nextCtx.value) ? nextCtx.value : null;
            renderStars();
          }
        },
        validate: function () {
          if (required && current == null) {
            return 'Please select a rating';
          }
          if (current != null && (current < minVal || current > max)) {
            return 'Rating must be between ' + minVal + ' and ' + max;
          }
          return null;
        },
        focus: function () {
          var idx = current != null && current >= 1 && current <= max ? current - 1 : 0;
          var target = buttons[idx] || group;
          if (target && typeof target.focus === 'function') target.focus();
        },
      };
    },
  });

  // -------------------------------------------------------------------------
  // 2. color-swatch
  // -------------------------------------------------------------------------
  window.MahMetaEditors.register('plugin:meta-editors:color-swatch', {
    mount: function (root, ctx) {
      var swatches = Array.prototype.slice.call(root.querySelectorAll('.pme-swatch-btn'));
      var picker = root.querySelector('.pme-color-picker');
      var hexInput = root.querySelector('.pme-color-hex');
      var preview = root.querySelector('.pme-color-preview');
      var readOnly = Boolean(ctx.readOnly);
      var required = Boolean(ctx.required);

      function syncUI(rawVal, skipHexInput) {
        var str = typeof rawVal === 'string' ? rawVal.trim() : '';
        var valid = HEX_RE.test(str);
        var normalized = valid ? expandShortHex(str) : '';

        if (hexInput && !skipHexInput) {
          hexInput.value = str;
        }
        if (preview) {
          preview.style.backgroundColor = valid ? normalized : '#f5f5f4';
        }
        if (picker && valid) {
          picker.value = normalized;
        }
        swatches.forEach(function (btn) {
          var sw = (btn.getAttribute('data-color') || '').toLowerCase();
          var active = Boolean(normalized && sw === normalized);
          btn.setAttribute('aria-pressed', active ? 'true' : 'false');
          var check = btn.querySelector('svg');
          if (check) check.style.display = active ? '' : 'none';
        });
      }

      function commitHex(rawText, fromHexInput) {
        if (readOnly) return;
        var trimmed = rawText.trim();
        syncUI(trimmed, fromHexInput);
        if (trimmed === '') {
          ctx.setError(null);
          ctx.setValue(undefined);
          return;
        }
        if (HEX_RE.test(trimmed)) {
          ctx.setError(null);
        }
        ctx.setValue(trimmed);
      }

      swatches.forEach(function (btn) {
        btn.disabled = readOnly;
        btn.addEventListener('click', function () {
          var c = btn.getAttribute('data-color') || '';
          commitHex(c, false);
        });
      });

      if (picker) {
        picker.disabled = readOnly;
        picker.addEventListener('input', function () {
          commitHex(picker.value, false);
        });
      }

      if (hexInput) {
        hexInput.readOnly = readOnly;
        hexInput.addEventListener('input', function () {
          commitHex(hexInput.value, true);
        });
      }

      syncUI(ctx.value, false);

      return {
        update: function (nextCtx) {
          required = Boolean(nextCtx.required);
          if (nextCtx.changed && nextCtx.changed.value) {
            syncUI(nextCtx.value, false);
          }
        },
        validate: function () {
          var raw = hexInput ? hexInput.value.trim() : '';
          if (raw === '') {
            return required ? 'Please choose a hex color' : null;
          }
          if (!HEX_RE.test(raw)) {
            return 'Enter a valid hex color such as #b45309';
          }
          return null;
        },
        focus: function () {
          if (hexInput) hexInput.focus();
        },
      };
    },
  });

  // -------------------------------------------------------------------------
  // 3. geo-coords
  // -------------------------------------------------------------------------
  window.MahMetaEditors.register('plugin:meta-editors:geo-coords', {
    mount: function (root, ctx) {
      var latInput = root.querySelector('.pme-geo-lat');
      var lngInput = root.querySelector('.pme-geo-lng');
      var mapLink = root.querySelector('.pme-geo-map-link');
      var readOnly = Boolean(ctx.readOnly);
      var required = Boolean(ctx.required);
      var currentExtras = {};

      function extractExtras(val) {
        var next = {};
        if (val && typeof val === 'object' && !Array.isArray(val)) {
          var keys = Object.keys(val);
          for (var i = 0; i < keys.length; i++) {
            var k = keys[i];
            if (k !== 'lat' && k !== 'lng') {
              next[k] = val[k];
            }
          }
        }
        return next;
      }

      function parseStrictNum(s) {
        if (s === '') return null;
        if (!/^[+-]?(?:\d+\.?\d*|\.\d+)$/.test(s)) return NaN;
        return Number(s);
      }

      function updateMapLink() {
        if (!mapLink || !latInput || !lngInput) return;
        var lat = parseStrictNum(latInput.value.trim());
        var lng = parseStrictNum(lngInput.value.trim());
        if (
          lat !== null && lng !== null &&
          !Number.isNaN(lat) && !Number.isNaN(lng) &&
          lat >= -90 && lat <= 90 &&
          lng >= -180 && lng <= 180
        ) {
          mapLink.href = 'https://www.openstreetmap.org/?mlat=' + encodeURIComponent(String(lat)) + '&mlon=' + encodeURIComponent(String(lng)) + '#map=15/' + encodeURIComponent(String(lat)) + '/' + encodeURIComponent(String(lng));
          mapLink.hidden = false;
        } else {
          mapLink.hidden = true;
        }
      }

      function syncFromValue(val) {
        var obj = val && typeof val === 'object' && !Array.isArray(val) ? val : null;
        currentExtras = extractExtras(obj);
        if (latInput) {
          latInput.value = obj && obj.lat != null ? String(obj.lat) : '';
        }
        if (lngInput) {
          lngInput.value = obj && obj.lng != null ? String(obj.lng) : '';
        }
        updateMapLink();
      }

      function handleEdit() {
        if (readOnly || !latInput || !lngInput) return;
        var latRaw = latInput.value.trim();
        var lngRaw = lngInput.value.trim();
        updateMapLink();

        if (latRaw === '' && lngRaw === '') {
          ctx.setError(null);
          ctx.setValue(undefined);
          return;
        }
        var lat = parseStrictNum(latRaw);
        var lng = parseStrictNum(lngRaw);
        if (
          lat !== null && lng !== null &&
          !Number.isNaN(lat) && !Number.isNaN(lng) &&
          lat >= -90 && lat <= 90 &&
          lng >= -180 && lng <= 180
        ) {
          ctx.setError(null);
          var out = {};
          var extraKeys = Object.keys(currentExtras);
          for (var i = 0; i < extraKeys.length; i++) {
            out[extraKeys[i]] = currentExtras[extraKeys[i]];
          }
          out.lat = lat;
          out.lng = lng;
          ctx.setValue(out);
        }
      }

      function handlePaste(ev) {
        if (readOnly || !latInput || !lngInput) return;
        var text = (ev.clipboardData && ev.clipboardData.getData('text')) || '';
        var match = /^\s*([+-]?(?:\d+\.?\d*|\.\d+))\s*,\s*([+-]?(?:\d+\.?\d*|\.\d+))\s*$/.exec(text);
        if (match) {
          ev.preventDefault();
          latInput.value = match[1];
          lngInput.value = match[2];
          handleEdit();
        }
      }

      if (latInput) {
        latInput.readOnly = readOnly;
        latInput.addEventListener('input', handleEdit);
        latInput.addEventListener('paste', handlePaste);
      }
      if (lngInput) {
        lngInput.readOnly = readOnly;
        lngInput.addEventListener('input', handleEdit);
        lngInput.addEventListener('paste', handlePaste);
      }

      syncFromValue(ctx.value);

      return {
        update: function (nextCtx) {
          required = Boolean(nextCtx.required);
          if (nextCtx.changed && nextCtx.changed.value) {
            syncFromValue(nextCtx.value);
          }
        },
        validate: function () {
          var latRaw = latInput ? latInput.value.trim() : '';
          var lngRaw = lngInput ? lngInput.value.trim() : '';
          if (latRaw === '' && lngRaw === '') {
            return required ? 'Latitude and longitude are required' : null;
          }
          if (latRaw === '' || lngRaw === '') {
            return 'Enter both latitude and longitude';
          }
          var lat = parseStrictNum(latRaw);
          var lng = parseStrictNum(lngRaw);
          if (Number.isNaN(lat) || Number.isNaN(lng)) {
            return 'Latitude and longitude must be valid numbers';
          }
          if (lat < -90 || lat > 90) {
            return 'Latitude must be between -90 and 90';
          }
          if (lng < -180 || lng > 180) {
            return 'Longitude must be between -180 and 180';
          }
          return null;
        },
        focus: function () {
          if (latInput) latInput.focus();
        },
      };
    },
  });

  // -------------------------------------------------------------------------
  // 4. tag-chips
  // -------------------------------------------------------------------------
  window.MahMetaEditors.register('plugin:meta-editors:tag-chips', {
    mount: function (root, ctx) {
      var listEl = root.querySelector('.pme-chips-list');
      var inputEl = root.querySelector('.pme-chips-input');
      var addBtn = root.querySelector('.pme-chips-add');
      var readOnly = Boolean(ctx.readOnly);
      var required = Boolean(ctx.required);
      var minItems = typeof ctx.schema?.minItems === 'number' ? ctx.schema.minItems : null;
      var maxItems = typeof ctx.schema?.maxItems === 'number' ? ctx.schema.maxItems : null;

      function normalizeChips(val) {
        if (!Array.isArray(val)) return [];
        return val
          .map(function (v) { return String(v).trim(); })
          .filter(Boolean);
      }

      var chips = normalizeChips(ctx.value);

      function renderChips(focusIndexAfterRemove) {
        if (!listEl) return;
        listEl.replaceChildren();
        chips.forEach(function (chip, idx) {
          var span = document.createElement('span');
          span.className = 'pme-chip';
          span.setAttribute('role', 'listitem');
          var text = document.createElement('span');
          text.textContent = chip;
          span.appendChild(text);

          if (!readOnly) {
            var removeBtn = document.createElement('button');
            removeBtn.type = 'button';
            removeBtn.className = 'pme-chip-remove';
            removeBtn.setAttribute('aria-label', 'Remove ' + chip);
            removeBtn.textContent = '×';
            removeBtn.addEventListener('click', function () {
              removeAt(idx);
            });
            span.appendChild(removeBtn);
          }
          listEl.appendChild(span);
        });

        if (typeof focusIndexAfterRemove === 'number') {
          var removeButtons = listEl.querySelectorAll('.pme-chip-remove');
          if (removeButtons.length > 0) {
            var targetIdx = Math.min(focusIndexAfterRemove, removeButtons.length - 1);
            removeButtons[targetIdx].focus();
          } else if (inputEl) {
            inputEl.focus();
          }
        }
      }

      function commitChips(focusIndexAfterRemove) {
        renderChips(focusIndexAfterRemove);
        ctx.setValue(chips.slice());
      }

      function addFromInput() {
        if (readOnly || !inputEl) return;
        var raw = inputEl.value;
        var parts = raw.split(',').map(function (s) { return s.trim(); }).filter(Boolean);
        if (parts.length === 0) return;
        var changed = false;
        parts.forEach(function (part) {
          if (chips.indexOf(part) === -1) {
            chips.push(part);
            changed = true;
          }
        });
        inputEl.value = '';
        if (changed) {
          commitChips();
        }
      }

      function removeAt(idx, keepInputFocus) {
        if (readOnly) return;
        chips.splice(idx, 1);
        commitChips(keepInputFocus ? undefined : idx);
      }

      if (inputEl) {
        inputEl.disabled = readOnly;
        inputEl.addEventListener('keydown', function (ev) {
          if (ev.key === 'Enter' || ev.key === ',') {
            ev.preventDefault();
            addFromInput();
          } else if (ev.key === 'Backspace' && inputEl.value === '' && chips.length > 0) {
            ev.preventDefault();
            removeAt(chips.length - 1, true);
          }
        });
      }

      if (addBtn) {
        addBtn.disabled = readOnly;
        addBtn.addEventListener('click', function () {
          addFromInput();
          if (inputEl) inputEl.focus();
        });
      }

      renderChips();

      return {
        update: function (nextCtx) {
          required = Boolean(nextCtx.required);
          if (nextCtx.changed && nextCtx.changed.value) {
            chips = normalizeChips(nextCtx.value);
            renderChips();
          }
        },
        validate: function () {
          if (required && chips.length === 0) {
            return 'Add at least one keyword';
          }
          if (minItems !== null && chips.length < minItems) {
            return 'Add at least ' + minItems + ' keyword' + (minItems === 1 ? '' : 's');
          }
          if (maxItems !== null && chips.length > maxItems) {
            return 'At most ' + maxItems + ' keyword' + (maxItems === 1 ? '' : 's') + ' allowed';
          }
          return null;
        },
        focus: function () {
          if (inputEl) inputEl.focus();
        },
      };
    },
  });
})();
