# Follow-ups to the new template slots

Three gaps found while building `2026-12-23-more-template-slots.md`.

## 1. Say near the picker that a guide opened

On the note and resource forms the category picker is far down, so a form guide
opens above the screen and a sighted reader gets no sign of it.

A link "Guide for <category>, above the form" sits under the picker of these two
forms while there is a guide. It is a plain fragment link to the guide's region,
which takes focus. The group form has its picker right under the guide and gets no
link. The server renders it for a category the page opens with; `formGuide.js`
keeps it in step with the picker.

## 2. Let the keyboard reach every template and Markdown preview

Desktop Chrome runs a sandboxed frame in its own process, and Tab passes over one
that holds nothing focusable, so a preview longer than its frame cannot be scrolled
with the keyboard. The draft preview has a focusable body with its own focus ring.
The live slot preview, the revision render and the Markdown preview get the same.

These can hold links, which then come after the body: one Tab stop more. Making the
body focusable only when nothing else is was rejected. Scripts in a live preview
show and hide controls at any time, and a stop that comes and goes is worse than
one that is always there.

## 3. Recover a command whose main thread has exited

After a server crash, recovery kills a command's process group only when a member's
environment names the run. Linux has no `/proc/PID/environ` for a process whose main
thread has exited, so such a group stays quarantined until it ends by itself. The
other threads share the environment: read it from `/proc/PID/task/*/environ`.

## Steps

- [ ] 1. Failing tests for all three.
- [ ] 2. Recovery.
- [ ] 3. Previews.
- [ ] 4. Guide link, docs.
- [ ] 5. Review and fix until no P0 or P1 is left; full suites.
