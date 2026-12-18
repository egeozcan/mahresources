import { expect, type Locator } from '@playwright/test';

/**
 * Replace the text of a CodeMirror editor, given its `.cm-content`.
 *
 * Use this instead of `content.fill(text)`. For a contenteditable, `fill` focuses
 * the element and selects its contents in one call, then inserts the text in a
 * second one. CodeMirror reads that selection (and the inserted text) from the
 * DOM later. Focus also schedules a CodeMirror update 10 ms later, and an update
 * discards whatever it has not read yet (`EditorView.update` calls
 * `observer.clear()`), then writes its own selection back into the DOM. When that
 * update lands between the two calls, the text goes in at the caret instead of
 * replacing the document: "other" filled with "other changed" became
 * "otherother changed".
 *
 * So focus first and wait for CodeMirror to show it has handled the focus (the
 * `cm-focused` class comes from that update). `fill` then focuses an element that
 * already has focus, which schedules nothing.
 */
export async function fillCodeMirror(content: Locator, text: string): Promise<void> {
  const editor = content.locator('xpath=ancestor::*[contains(concat(" ", normalize-space(@class), " "), " cm-editor ")][1]');
  await expect(content).toBeVisible();
  // An editor that has only just been revealed can refuse focus for a moment
  // (its wrapper is still inert), so focusing is retried until it takes.
  await expect(async () => {
    await content.focus();
    await expect(editor).toHaveClass(/(^|\s)cm-focused(\s|$)/, { timeout: 1000 });
  }).toPass();
  await content.fill(text);
}
