// src/components/blocks/blockHeading.js
// Note: editMode is accessed from parent scope via $parent.editMode in the template
import { fitField, pasteAsLine, isComposing, HEADING_CLASSES } from '../blockFields.js';

export function blockHeading(block, saveFn, saveDebouncedFn, registerBlockApi, keyOps = null) {
  return {
    block,
    saveFn,
    saveDebouncedFn,
    registerBlockApi,
    keyOps,
    _unregister: null,
    text: block?.content?.text || '',
    level: block?.content?.level || 2,

    init() {
      // The block editor sets the level through this (the block menu, later the
      // block toolbar); the component stays the one owner of `level` and the save.
      if (this.registerBlockApi) {
        this._unregister = this.registerBlockApi(this.block.id, {
          setLevel: (level) => this.setLevel(level),
          // Discard and Restore put the server's (or the draft's) heading back.
          reset: (content) => {
            this.text = content?.text || '';
            this.level = content?.level || 2;
          },
        });
      }
    },

    destroy() {
      this._unregister?.();
    },

    setLevel(level) {
      level = Number(level);
      if (!(level >= 1 && level <= 6) || level === this.level) return;
      this.level = level;
      this.onInput();
    },

    // The view's classes for this level, so the field is as tall as the h1 to h6.
    get levelClasses() {
      return HEADING_CLASSES[this.level] || HEADING_CLASSES[2];
    },

    // A heading has no role while it is empty: an empty heading is an axe violation.
    get hasText() {
      return this.text.trim().length > 0;
    },

    // Called on input for debounced auto-save
    onInput() {
      if (this.saveDebouncedFn) {
        this.saveDebouncedFn(this.block.id, { text: this.text, level: this.level });
      }
    },

    // Called on blur or select change for immediate save
    save() {
      this.saveFn(this.block.id, { text: this.text, level: this.level });
    },

    // A heading is one line of text that wraps: Enter never inserts a newline and never
    // splits it, wherever the caret is. It adds a text block below (a held key adds one).
    // Backspace in an empty heading deletes the block (keyOps.deleteEmpty, which refuses
    // a note's only block). Both yield to an IME composition and to a modifier chord
    // (Mod+Enter is the editor's own insert chord).
    onKeydown(event) {
      if (isComposing(event)) return;
      if (event.key === 'Enter') {
        event.preventDefault();
        if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey || event.repeat) return;
        this.keyOps?.addTextBelow?.();
        return;
      }
      if (event.key === 'Backspace' && !event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey) {
        const el = event.target;
        if (el.value !== '' || el.selectionStart !== 0) return;
        event.preventDefault();
        if (!event.repeat) this.keyOps?.deleteEmpty?.();
      }
    },

    onPaste(event) {
      pasteAsLine(event);
    },

    fit(el) {
      fitField(el);
    },

    // Re-fit when the text or the level (the font size) changes without typing.
    fitLater(el) {
      this.$nextTick(() => fitField(el));
    },
  };
}
