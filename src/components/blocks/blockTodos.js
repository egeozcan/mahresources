// src/components/blocks/blockTodos.js
// editMode is passed as a getter function to maintain reactivity with parent scope
// The keys follow docs/plans/2026-12-17-note-editing-ux.md, section 2, "To-do keys".
import { fitField, isComposing } from '../blockFields.js';

const blank = (item) => String(item?.label ?? '').trim() === '';

// crypto.randomUUID exists only in secure contexts: a note opened over plain
// http (a LAN host) still gets item ids.
const newItemId = () => (globalThis.crypto?.randomUUID
  ? globalThis.crypto.randomUUID()
  : `todo-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`);

export function blockTodos(block, saveContentFn, saveStateFn, getEditMode, saveContentDebouncedFn, registerLeaveEditHook = null, keyOps = null, registerBlockApi = null) {
  return {
    block,
    saveContentFn,
    saveStateFn,
    getEditMode,
    saveContentDebouncedFn,
    registerLeaveEditHook,
    keyOps,
    registerBlockApi,
    _unregisterLeave: null,
    _unregisterApi: null,
    items: [...(block?.content?.items || [])],
    checked: [...(block?.state?.checked || [])],

    init() {
      // Leaving edit mode drops the items left blank, so none reaches view mode.
      if (this.registerLeaveEditHook) this._unregisterLeave = this.registerLeaveEditHook(() => this.dropBlankItems());
      // Discard and Restore put the server's (or the draft's) list and ticks back.
      if (this.registerBlockApi) {
        this._unregisterApi = this.registerBlockApi(this.block.id, {
          reset: (content, state) => {
            this.items = JSON.parse(JSON.stringify(content?.items || []));
            if (state !== undefined) this.checked = [...(state?.checked || [])];
          },
        });
      }
    },

    destroy() {
      this._unregisterLeave?.();
      this._unregisterApi?.();
    },

    get editMode() {
      return this.getEditMode ? this.getEditMode() : false;
    },

    // View mode skips blank items, in case an older client saved one.
    get viewItems() {
      return this.items.filter((item) => !blank(item));
    },

    // A label is one line of text that wraps. Enter never inserts a newline: it splits
    // the item at the caret. On an empty last item it leaves the list instead. Backspace
    // in an empty item removes it and goes to the end of the one before; in the first
    // item of a longer list it does nothing, and in a list with no other item it deletes
    // the (empty) block. Each yields to an IME composition and to a modifier chord, and
    // none repeats: a held key acts once.
    onKeydown(event, idx) {
      if (isComposing(event)) return;
      if (event.key === 'Enter') {
        event.preventDefault();
        if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey || event.repeat) return;
        if (idx === undefined || idx < 0) return; // the empty-list row: nothing to split
        this.enter(event.target, idx);
        return;
      }
      if (event.key === 'Backspace' && !event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey) {
        const el = event.target;
        if (el.value !== '') return;
        if (event.repeat) {
          event.preventDefault();
          return;
        }
        const only = idx === undefined || idx < 0 || this.items.length === 1;
        if (only) {
          if (this.keyOps?.deleteEmpty?.()) event.preventDefault();
          return;
        }
        if (idx === 0) return;
        event.preventDefault();
        this.removeEmptyItem(el, idx);
      }
    },

    // Enter at the caret: the text after it moves into a new, unchecked item after this
    // one, which takes focus with the caret at its start. On an empty last item the item
    // goes and a text block is added below the list.
    async enter(el, idx) {
      const item = this.items[idx];
      if (!item) return;
      if (blank(item) && idx === this.items.length - 1) {
        // The item goes first and the save is awaited, with focus on nothing: the keys typed
        // meanwhile are held for the text block that follows.
        this.keyOps?.holdKeys?.();
        try {
          await this._drop(idx);
        } catch (err) {
          this.keyOps?.releaseKeys?.();
          throw err;
        }
        this.keyOps?.addTextBelow?.();
        return;
      }
      const label = el.value;
      const start = el.selectionStart;
      const end = el.selectionEnd;
      const fresh = { id: newItemId(), label: label.slice(end) };
      item.label = label.slice(0, start);
      this.items = [...this.items.slice(0, idx + 1), fresh, ...this.items.slice(idx + 1)];
      this._focusItem(el.closest('.block-card'), idx + 1, 0);
      await this.saveContentFn(this.block.id, { items: this._snapshot() });
    },

    // Several lines pasted into an item: the first goes in at the caret, each further
    // non-blank line becomes an item after it. A single-line paste is ordinary text. In
    // the empty-list row every non-blank line is an item.
    onPaste(event, idx) {
      const text = event.clipboardData?.getData('text/plain');
      if (typeof text !== 'string' || !/[\r\n]/.test(text)) return;
      const el = event.target;
      const row = idx === undefined || idx < 0;
      const lines = text.split(/\r\n|\r|\n/);
      const first = row ? '' : lines[0];
      const rest = (row ? lines : lines.slice(1)).map((line) => line.trim()).filter(Boolean);
      event.preventDefault();
      if (!rest.length) {
        if (first) {
          el.setRangeText(first, el.selectionStart, el.selectionEnd, 'end');
          el.dispatchEvent(new Event('input', { bubbles: true }));
        }
        return;
      }
      const start = row ? 0 : el.selectionStart;
      const end = row ? 0 : el.selectionEnd;
      const label = row ? '' : el.value;
      const fresh = rest.map((line) => ({ id: newItemId(), label: line }));
      const caret = fresh[fresh.length - 1].label.length;
      fresh[fresh.length - 1].label += label.slice(end);
      if (row) {
        this.items = fresh;
      } else {
        this.items[idx].label = label.slice(0, start) + first;
        this.items = [...this.items.slice(0, idx + 1), ...fresh, ...this.items.slice(idx + 1)];
      }
      this._focusItem(el.closest('.block-card'), (row ? 0 : idx + 1) + fresh.length - 1, caret);
      this.saveContentFn(this.block.id, { items: this._snapshot() });
    },

    // Typing into the empty-list row makes its text the first item; focus moves to that
    // item at once, with the caret where it was typed. The row itself is never saved.
    // Swapping the row for an item (and moving focus) while an IME composition is open
    // would break the composition, so it waits for compositionend (the template calls
    // this on that too) or the first input that is not composing.
    startList(event) {
      const el = event.target;
      if (event.isComposing || el.value === '' || this.items.length > 0) return;
      const label = el.value;
      this.items = [{ id: newItemId(), label }];
      this._focusItem(el.closest('.block-card'), 0, label.length);
      this.saveContentDebounced();
    },

    // Put the caret into item `index` of the list in `card`, once it is drawn (the
    // empty-list row does not count, and the list is drawn when it has as many fields as items).
    _focusItem(card, index, caret, tries = 0) {
      if (!card) return;
      const fields = card.querySelectorAll('textarea[data-block-input]:not([data-todo-row])');
      const field = fields[index];
      if (field && fields.length === this.items.length && field.getClientRects().length > 0) {
        field.focus({ preventScroll: false });
        const at = caret === 'end' ? field.value.length : caret;
        field.setSelectionRange(at, at);
        return;
      }
      if (tries < 30) {
        const next = () => this._focusItem(card, index, caret, tries + 1);
        // The first retry is a microtask queued after the mutation that queued Alpine's flush,
        // so it runs right behind it and before the next key event: a key typed straight after
        // the split or paste lands in the new field ($nextTick is a macrotask, too late).
        if (tries === 0) Promise.resolve().then(next);
        else if (typeof requestAnimationFrame === 'function') requestAnimationFrame(next);
        else setTimeout(next, 0);
      }
    },

    _snapshot() {
      return JSON.parse(JSON.stringify(this.items));
    },

    fit(el) {
      fitField(el);
    },

    fitLater(el) {
      this.$nextTick(() => fitField(el));
    },

    isChecked(itemId) {
      return this.checked.includes(itemId);
    },

    toggleCheck(itemId) {
      if (this.isChecked(itemId)) {
        this.checked = this.checked.filter(id => id !== itemId);
      } else {
        this.checked = [...this.checked, itemId];
      }
      this.saveStateFn(this.block.id, { checked: this.checked });
    },

    saveContent() {
      this.saveContentFn(this.block.id, { items: this.items });
    },

    // Called on input for debounced auto-save. Without it an item label typed
    // and never blurred was discarded on navigation (finding 50).
    saveContentDebounced() {
      if (this.saveContentDebouncedFn) {
        this.saveContentDebouncedFn(this.block.id, { items: JSON.parse(JSON.stringify(this.items)) });
      }
    },

    // The "+ Add item" button: a new, empty item with the caret in it.
    addItem(event) {
      const newItem = { id: newItemId(), label: '' };
      this.items = [...this.items, newItem];
      if (event?.currentTarget) this._focusItem(event.currentTarget.closest('.block-card'), this.items.length - 1, 0);
      this.saveContentFn(this.block.id, { items: this._snapshot() });
    },

    // Backspace in an empty item: the caret goes to the end of the one before, then the
    // item is removed.
    async removeEmptyItem(el, idx) {
      const prev = el.closest('.block-card')?.querySelectorAll('textarea[data-block-input]:not([data-todo-row])')[idx - 1];
      if (prev) {
        prev.focus({ preventScroll: false });
        prev.setSelectionRange(prev.value.length, prev.value.length);
      }
      await this._drop(idx);
    },

    // Remove item `idx` and save, without waiting for the checked state unless it changed.
    async _drop(idx) {
      const removed = this.items[idx];
      this.items = this.items.filter((_, i) => i !== idx);
      const wasChecked = !!removed && this.checked.includes(removed.id);
      if (wasChecked) this.checked = this.checked.filter(id => id !== removed.id);
      await this.saveContentFn(this.block.id, { items: this._snapshot() });
      if (wasChecked) await this.saveStateFn(this.block.id, { checked: this.checked });
    },

    // Leaving edit mode: items left blank go, and the list is saved if any did. Rejects
    // when the save fails, so Done does not close on a list the server still holds.
    async dropBlankItems() {
      const gone = this.items.filter(blank);
      if (!gone.length) return;
      const ids = new Set(gone.map((item) => item.id));
      this.items = this.items.filter((item) => !ids.has(item.id));
      const wasChecked = this.checked.some((id) => ids.has(id));
      if (wasChecked) this.checked = this.checked.filter((id) => !ids.has(id));
      if ((await this.saveContentFn(this.block.id, { items: this._snapshot() })) === false) {
        throw new Error('The to-do list could not be saved');
      }
      if (wasChecked) await this.saveStateFn(this.block.id, { checked: this.checked });
    },

    async removeItem(idx) {
      const removedItem = this.items[idx];
      this.items = this.items.filter((_, i) => i !== idx);
      if (removedItem) {
        this.checked = this.checked.filter(id => id !== removedItem.id);
      }
      // Sequence the two writes. The content PUT and the state PATCH hit the
      // same row, and each server response carries both fields, so firing them
      // concurrently lets the later response clobber the earlier field
      // (last-write-wins). Awaiting content before state keeps them ordered.
      await this.saveContentFn(this.block.id, { items: this.items });
      await this.saveStateFn(this.block.id, { checked: this.checked });
    }
  };
}
