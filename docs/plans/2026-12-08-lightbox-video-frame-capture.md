# Lightbox: save the current video frame as an image

## Goal

While a video plays (or sits paused) in the lightbox, one click or the `S` key
saves the frame on screen as a new image Resource. The video is untouched.

## Decisions

- **The browser grabs the pixels, the server files them.** The lightbox draws
  the `<video>` element onto a canvas at its native size and uploads the PNG.
  Extracting server-side with ffmpeg was rejected: a paused `currentTime` sits
  between two frame timestamps, and `ffmpeg -ss t` returns the first frame at or
  after `t`, so the saved image would usually be the frame *after* the one on
  screen. The canvas is exactly what the user sees, needs no ffmpeg, and works
  for every codec the browser can play.
- **A dedicated endpoint, not the generic upload.** `POST /v1/resources/frame`
  (multipart: `id`, `time`, `frame`, optional `comment`) shares the
  crop-as-new-resource path: owner, groups, tags, resource category and storage
  location carry over from the video, and a byte-identical frame is refused with
  409 naming the existing resource. Doing the carry-over in the browser would
  duplicate it and would hit `AddResource`'s different-owner collision branch,
  which hands back an unrelated resource.
- **Scope:** the video is loaded through the request's scoped handle, so a
  subtree-confined user can only capture from videos they can see, and the new
  resource keeps only the groups they can see (same as crop and fork). Guests
  are refused by the existing write policy.
- PNG, lossless. The server accepts PNG or JPEG and rejects anything else.

## UX

- A camera button ("Save frame", `S`) in the bottom bar, shown only for videos.
  Disabled until the video has a decoded frame.
- On capture: a short shutter flash over the video (skipped under
  `prefers-reduced-motion`), playback continues.
- A result card near the bar shows the captured thumbnail, the timestamp and an
  "Open" link to the new resource; a duplicate shows "Already saved as #N" with
  the same link; a failure shows the error with a Dismiss button. Each outcome
  is announced through the lightbox live region.
- Rapid captures are allowed; each upload is independent, and the card shows
  the latest result.
- The gallery behind the viewer refreshes on close.

## Verification

- [x] API tests: happy path (carry-over, name, description), duplicate 409 with
  id, non-video source 400, bad frame bytes 400, scope (outside subtree 404,
  inside keeps visible groups only, guest 403).
- [x] E2E: capture from a real video in the lightbox, the new resource exists
  with image content, the card links to it, the `S` shortcut works.
- [x] Go unit, E2E browser + CLI, Postgres suites.

## Review

- Shipped as planned. The shutter flash first used `x-show` with a leave
  transition; toggling it on and off inside two animation frames left the
  overlay stuck at 60% white. It is a Web Animations one-shot now.
- pi (gpt-6.2-sol:high) review, acted on: the frame is capped at 256 MB and
  16384x16384 pixels independently of the upload limit (it is held in memory);
  the card is claimed in click order before encoding, so a slow encode cannot
  take it from a newer capture; a result arriving after close no longer brings
  the card back, and a save that lands after close refreshes the gallery right
  away; hover and focus hold the card separately; dismissing from an image item
  focuses the dialog instead of the hidden button.
- Not acted on: two byte-identical frames of differently owned videos saved at
  the same moment can both pass the duplicate check. This is the race the crop
  path already documents in `addDerivedResource`. A historical version that is
  a video while the current version is not is refused with a 400 naming the
  content type.
- Suites: Go unit, vitest, E2E browser + CLI (1 unrelated flaky), Postgres Go,
  Postgres E2E (the Queries viewport sweep and the `mr query` doctests fail
  there, the two known Postgres failures on master).
