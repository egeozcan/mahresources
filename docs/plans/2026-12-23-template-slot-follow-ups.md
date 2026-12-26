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

- [x] 1. Failing tests for all three.
- [x] 2. Recovery.
- [x] 3. Previews.
- [x] 4. Guide link, docs.
- [x] 5. Review and fix until no P0 or P1 is left; full suites.

## Review

Two independent reviewers looked at the first version, one at the recovery and one
at the browser side. A third looked at the result. None of them found a P0.

Two P1s, both older than this work and both fixed.

The Markdown preview stayed blank now and then in desktop
Chrome, because pressing Preview blanked the frame's document and set the new one a few
milliseconds later (6 of 40 previews; none of 80 after the fix). The frame is now hidden
while it loads and its document is set once.

In the inline description editor, Tab from Preview towards the preview saved the text and
closed the editor. Focus takes some tens of milliseconds to reach a frame in another
process, and the editor took the gap for leaving. It now waits 250 ms when the browser does
not say where focus went.

Known limits:

- A guide whose shortcodes render nothing still gets its region and its link.
- On short live and draft previews, the fade at the bottom washes out that edge of the
  focus ring.
- After a second Preview the old text can show for as long as the new document's
  stylesheets take to load, if the browser does not have them cached.
- Escape and Ctrl/Cmd+Enter do nothing while focus is inside the Markdown preview.
- Recovery can miss a process whose remaining threads all end and are replaced while they
  are being read. It then stays quarantined until the next scan, five minutes later.
- Checked in Chrome only, not in Firefox, Safari or with a screen reader.
