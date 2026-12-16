// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest';
import { sectionConfigForm } from './sectionConfigForm.js';
import { guardTemplateEditor } from './templateEditorStore.js';

// R6-6: the layout check runs on the window in the capture phase, ahead of the
// editor's document listeners, so a refused save is never counted as sent and
// the first corrected retry is a real, unprompted request.
describe('unsendable layout vs the template editor submit guard', () => {
  afterEach(() => { document.body.innerHTML = ''; });

  it('a blocked save is not counted as sent: the corrected retry goes out once, unprompted', () => {
    document.body.innerHTML = '<form id="template-editor-form"><fieldset id="fs"></fieldset></form>';
    const form = document.getElementById('template-editor-form') as HTMLFormElement;
    const fs = document.getElementById('fs') as HTMLElement;
    const store = { pending: false, running: false, locked: false };
    guardTemplateEditor({ store: () => store, effect: () => {} } as any);

    const f = sectionConfigForm('{}', 'group');
    // What @submit.window.capture="blockSubmit($event, $el)" registers.
    window.addEventListener('submit', (e) => f.blockSubmit(e, fs), true);

    const sent: boolean[] = [];
    form.addEventListener('submit', (e) => { sent.push(!e.defaultPrevented); e.preventDefault(); });
    const press = () => {
      const ev = new Event('submit', { bubbles: true, cancelable: true });
      form.dispatchEvent(ev);
      return ev;
    };

    f.dirty = true;
    f.config.future = { n: 10n };
    const blocked = press();
    expect(blocked.defaultPrevented).toBe(true);
    expect(sent).toEqual([]);

    delete f.config.future;
    // The form's own listener above cancels (no navigation in jsdom), so look at
    // what the guard did: the first retry reaches the form and is not stopped by
    // the in-flight lock or a resend dialog.
    press();
    expect(sent).toEqual([true]);
    expect(document.querySelector('[role="dialog"], dialog')).toBeNull();
  });
});
