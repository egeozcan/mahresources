# Lightbox media compatibility

Worktree: /Users/egecan/Code/mahresources-lightbox-media (branch feat/lightbox-media-compat, base 6440cd2df)

## Executive summary (read first; the sections below are the detailed spec)

What the user gets in the lightbox:
- Music: an audio card (embedded cover art or a music-note placeholder, title, native player), panels and
  navigation as for any item, speed control.
- Animated GIF / APNG / WebP: they open playing (paused on frame 1 under reduced motion) with Play/Pause,
  Previous/Next frame, a "Frame 3 / 48" counter and the existing Save frame button, in Chromium, Firefox and
  WebKit, over https AND plain-http LAN origins. Animated AVIF gets the same where ImageDecoder exists, else
  Play/Pause.
- Images browsers can't decode (TIFF, HEIC, PSD, JXL...): a server-converted preview with a "Converted preview"
  pill and true-size zoom; if conversion is impossible, a clear card with poster and Download.
- Video/audio the browser can't play (AVI, MIDI, many MKVs): a card with poster, Download and Open resource page;
  sound-only playback when only the picture is undecodable.
- Video: frame-exact Previous/Next frame stepping and a speed menu (0.25x-2x).
- Keyboard: P play/pause, `,`/`.` frame step, `<`/`>` speed; every key duplicates a labelled toolbar button.

Architecture in one picture:

    item -> mediaKind(item) ---- image/svg ----> <img>/<object> (today) --img error--> probe -> /display or card
                       |-------- video ------> <video> + stepping/speed --error--> probe -> card / novideo
                       |-------- audio ------> audio card + <audio>     --error--> probe -> card
                       |-------- animation candidate (gif/apng/webp/avif)
                       |            verdict (64 KB hint, cached) -> static: <img> as today
                       |                                         -> animated: Worker (GIF decoder | APNG/WebP
                       |                                            split + browser decode | ImageDecoder AVIF)
                       |                                            -> ImageBitmaps -> <canvas> over hidden <img>
                       |                                         -> failure: native <img> + Play/Pause only
                       '-------- unsupported -> existing card + Download

Key decisions, each with its evidence (Spike results section):
| decision | why | evidence |
|---|---|---|
| in-house GIF decoder + APNG/WebP container split, not ImageDecoder alone | ImageDecoder is absent on plain-http origins (all engines) and in WebKit; the app is usually self-hosted over http | 0 differing pixels vs ImageDecoder on 3 GIF fixtures (Chromium, Firefox) and 6 APNG/WebP fixtures (all 3 engines), plus ICC-tagged APNG/WebP matching each engine's own img (disposal 2/3, offsets, interlace, alpha, blend modes); 3.7 ms per 720p frame |
| decoding in a Worker with a seq-fenced, transfer-based protocol | large frames must not block the UI | protocol prototype ran in all 3 engines incl. rewinds; Vite emits the worker asset; WebKit has OffscreenCanvas in workers |
| canvas over a hidden img, img keeps hit-testing and alt | zero change to gestures, zoom, crop math, accessibility tree | media box shrink-wraps the img; pixel-comparison E2E for letterboxing |
| video stepping by rVFC mediaTime, picture-hash where mediaTime isn't quantized | no fps metadata needed, exact frames | 12/12 engine x clip runs stepped 12 frames forward and back exactly (24/25/60 fps VP9, H.264 B-frames) |
| controls in the existing bottom bar, keys through the existing keydown attribute | consistency; nothing overlays media | key disjointness vitest; quick-tag specs before/after their own commit |
| /display conversion only for non-web image types, explicit ImageMagick coders | security + no surprise downscaling of normal images | Go tests with a fake magick (IM6/IM7) + Docker run against real ImageMagick |

Risk register:
| risk | mitigation |
|---|---|
| hand-written decoders regress ordinary GIF display | any failure -> today's native img + Pause; session circuit breaker; fuzz suite; browser parity E2E |
| dispatcher refactor regresses existing viewer | first commit, behavior-neutral, whole vitest + lightbox E2E green before any feature code |
| key-handler restructure breaks quick-tagging | its own commit; quick-tag specs run before and after; vitest evaluates the expression per key class |
| reopen / navigation races (spinner, stale frames) | one `_displayedUrlChanged()` teardown; display tokens; state table; reopen E2Es |
| ImageMagick absent on most installs | HEIC/PSD land on a clear card with Download (criterion's fallback); stated in docs and PR |

How each criterion is verified (details under Tests):
1. Format coverage: per-format E2E (MP3/OGG/MIDI, GIF/APNG/WebP/AVIF, TIFF/HEIC/PSD incl. undecodable and
   over-cap, AVI/MKV, network failure), each asserting a non-blank stage state; screenshots per state.
2. Animation & frame control: pause a GIF, step 3, Save frame -> saved resource pixels equal the shown frame, in
   Chromium, Firefox and WebKit and with ImageDecoder removed; same for APNG and WebP; video step/speed E2E with
   frame-numbered clips.
3. Consistency: existing lightbox suite green at every commit; panels/navigation E2E on each new type; toolbar
   class reuse; geometry and selector assertions.
4. Accessibility: keyboard-only E2E for every control and the speed menu, focus-visible, announce() text per
   state, reduced-motion (open and mid-session), forced colors, axe and ariaSnapshot per state.

## Request
"improve the media compatibility of the lightbox. supporting music formats, extracting frames and pausing other
animated formats like gif perhaps, and others you see as doable"

## Agreed criteria (fixed)
1. FORMAT COVERAGE: a music file, an animated GIF/WebP/APNG, a TIFF/HEIC/PSD, and a video the browser can't play
   (.mkv/.avi) each opens in the lightbox and shows something useful (player, server-converted preview, or clear
   fallback with poster + download), never a blank or broken stage.
2. ANIMATION & FRAME CONTROL: animated images can be paused/resumed, stepped frame by frame, and the visible frame
   saved as a new resource through the existing Save-frame flow; videos gain frame stepping and speed control.
   Check: pause a GIF, step 3 frames, save; the new resource matches the shown frame.
3. CONSISTENCY: new controls reuse the viewer's toolbar, card and shortcut patterns; navigation, edit/quick-tag/
   version panels work on new types; existing lightbox E2E stays green.
4. ACCESSIBILITY: every new control keyboard-operable with visible focus and labels, state changes announced,
   prefers-reduced-motion opens animated images paused, axe passes.

## Current state (verified against the code)
- Store `Alpine.store('lightbox')` composed from src/components/lightbox/*.js; template templates/partials/lightbox.tpl.
  Stage x-if branches: raster <img> (l.193, also historical SVG), SVG <object> (l.209), <video> (l.237),
  "cannot be displayed" (l.257, driven by `isVersionDisplayable`), no-item (l.268), media-error overlay.
- `image/|video/` prefix filters: navigation.js l.104 (`_extractItemsFromLinks`), l.260 (`openFromClick`), l.591
  (thumbnail opener), l.1097-1103 (page-fetch item mapping); versionPanel.js l.15 (`isVersionDisplayable`);
  editPanel.js l.423.
- `isVideo` hard-wired guards: gestures.js l.139/273/333/371 (zoom/pan/wheel/dblclick skip video), zoom.js l.222
  (`nativeZoomPercent`). Element-tag helpers keyed on IMG/OBJECT/VIDEO: `getMediaElement`, `_mediaElementUrl`,
  `_isEventForCurrentMedia`, `checkIfMediaLoaded`/`scheduleMediaCheck` (navigation.js ~1150-1262),
  `_rememberClosedVideo`/`restoreClosedVideo` (l.1269-1300), `_mediaMaxWidthClass`.
- `canShortcut()` (tpl l.26-39) bails on INPUT/TEXTAREA/SELECT/BUTTON/VIDEO, not AUDIO.
- Keys taken: Space=next, Enter, Esc, arrows, PageUp/Down, 1-9, B C E H R S T U V X Z F2, Ctrl/Cmd+Z; quick-tag
  collection letters a s d f g h j k l are consumed while the quick-tag panel is open (quickTagPanel.js l.8,
  tpl l.121). Free and collision-free: P , . < >
- Save frame (frameCapture.js): canvas from <video> -> POST /v1/resources/frame; server SaveVideoFrameAsResource
  (resource_media_context.go ~1914) rejects non-video sources, names results `base + " (frame " + label + ")"`,
  dedups by hash (duplicate -> card "Frame already saved").
- /v1/resource/view (GetResourceContentHandler, resource_api_handlers.go l.125-191) answers 302 to
  `/files/<path>`, served by `http.FileServer` over afero (server.go l.50-60) behind the subtree guard: Range is
  honored (206), and fetch() keeps same-origin headers across the redirect. All byte-reading code nevertheless
  reads at most N bytes from the body stream and then cancels it, so a 200 full response never downloads more.
- /v1/resource/preview answers a nil thumbnail with a 307 to /public/placeholders/file.jpg (l.708-719).
- Thumbnails: MaxThumbWidth 600; type switch in LoadOrCreateThumbnailForResource has image/svg/video/office; audio
  hits `default: return nil, nil`. A user-uploaded custom thumbnail ((0,0) row) already works for any type.
  Only a per-resource ThumbnailGenerationLock exists (no global semaphore).
- Item collection only sees cards whose category shows the preview image (resource.tpl l.14); same for audio.
- Playwright runs one Chromium project. Probed in this environment (2026-12-17): Playwright Chromium plays H.264
  (`canPlayType` "probably"; the existing sample-video.mp4 specs rely on it), not HEVC (""), rVFC present;
  Firefox has ImageDecoder + rVFC; WebKit has rVFC but no ImageDecoder. So the existing H.264 specs
  (keyboard-focus-fixes l.246, closed-viewer-loads-nothing) never enter the 'unplayable' path.
- Browser support: ImageDecoder ships in Chromium 94+ and Firefox 133+ (secure contexts only); Safari/WebKit: absent.

## Spike results (run 2026-12-17 in Playwright Chromium, Firefox, WebKit against a Range-capable local server,
## with ffmpeg-generated 25 fps / 60 fps VP9, the repo's H.264 sample-video.mp4, mpeg4+Opus MKV, mpeg4+MP3 AVI,
## and a 4-frame red/green/blue/yellow GIF)
- requestVideoFrameCallback on a PAUSED video fires after every seek in Chromium, Firefox and WebKit (WebKit
  occasionally skips the callback when the seek stays in the same frame -> the 150 ms timeout path is needed).
- `metadata.mediaTime` is the presented frame's timestamp in Chromium and WebKit (seek 0.5 on 25 fps -> 0.48;
  seek 0.499 -> 0.48; seek 0.5417 -> 0.52; 60 fps -> 0.5/0.483/0.533; H.264 -> 0.5/0.4583/0.5417), so the
  frame-identity stepping algorithm works there, H.264 included.
- Firefox reports the seek TARGET as mediaTime (0.504, 0.499, 0.5422), so frame identity is unavailable:
  Firefox gets picture-hash stepping (fifth spike, below). Hash stepping is frame-exact except across runs of
  pixel-identical adjacent frames (a held still in a slideshow, a fade's flat start), which it steps over as one
  frame because they cannot be told apart by picture; the counter there shows the time, not a frame number, and
  the docs state this Firefox limitation.
- Without Range support Chromium cannot seek at all; /files is Range-capable (http.FileServer), so production is fine.
- mpeg4+Opus MKV: Chromium and Firefox load it with videoWidth 0 and no error (-> 'novideo', audio plays); WebKit
  raises error 4 (-> 'unplayable'). AVI: error 4 in all three. Both paths are therefore real and both get E2E
  coverage (Chromium 'novideo'; 'unplayable' via AVI; WebKit MKV in media-engines).
- ImageDecoder exists on http://localhost in Chromium and Firefox (WebKit: undefined). On the GIF it reports
  frameCount 4, animated true, repetitionCount Infinity, duration 200000 us, and frame index 2 draws pure blue.
- Fourth spike (Chromium + Firefox, 2 MB / 300-frame GIF served in 64 KB chunks every 100 ms, ~3 s total):
  `new ImageDecoder({data: response.body})` -> tracks.ready at 2 ms / 25 ms with frameCount 10 / 9 and growing,
  decode(frameIndex 0) and 5 resolve immediately, `completed` at ~3060 ms with frameCount 300. Streaming decode
  therefore shows frame 1 long before the download ends. AAC .m4a plays in both (Playwright Chromium has the
  proprietary codecs).
- Third spike (ffmpeg 8.0.1 here): ffmpeg decodes APNG frames (4 frames, frame 2 correct) but NOT animated WebP
  ("image data not found"); Go's image/gif decodes GIF. Docker 29.8.2 is available, so ImageMagick-dependent
  paths get real-binary verification in a container (see Tests) without installing anything on the host.
- Second spike (Chromium + Firefox): animated WebP (img2webp, 4 frames) decodes identically (frameCount 4,
  Infinity loop, 200 ms, frame 2 = orange). APNG decodes with type `image/png` or `image/apng`, but
  `ImageDecoder.isTypeSupported('image/vnd.mozilla.apng')` is false in both, so the client normalizes the stored
  type before decoding: image/vnd.mozilla.apng|image/apng -> image/png (tried first), then image/apng. Fixtures are
  generated from per-frame PNGs (`img2webp`, `ffmpeg -framerate 5 -i f%d.png -plays 0 -f apng`) because ffmpeg's
  lavfi concat merged identical-duration color frames (the first APNG attempt came out with 2 frames).
- Fifth spike (frame stepping end to end, spike/step.html + step.cjs): frame-numbered 160x90 clips (luma =
  3 x frame number) at 24, 25, 60 fps VP9 and 30 fps H.264 with 3 B-frames, in Chromium, Firefox and WebKit. From
  a seek to 0.5 s, 12 Next then 12 Previous steps: every one of the 12 engine x clip runs visited 12 consecutive
  distinct frames forward and retraced them exactly back to the start (strictly monotonic pixel values, symmetric
  sequence). Chromium/WebKit use mediaTime (~2 seeks/step; WebKit 25 fps ~4); Firefox auto-detected as
  non-quantized and used picture hashing (4-10 seeks/step). Pitfalls found: a 64x36 VP9 clip fails to decode in
  Firefox (error 3), and a hash on 5-bit-truncated channels missed single-frame changes (use full 8-bit).
- Seventh spike: (a) a module Worker through this repo's real `vite build` (temporary edit, reverted): the
  worker is emitted as `public/dist/assets/gifWorker-<hash>.js` (2.67 kB, IIFE, decoder bundled in, no shared
  chunk), main.js references it via `new URL(..., import.meta.url)` (base /public/dist/), the
  checkLazyPackageChunk guards pass, and the built file decodes d.gif when loaded with `{type: 'module'}` in
  Chromium, Firefox and WebKit. The main app sets no Content-Security-Policy (only share_server.go and the
  note-app frame do), so no worker-src change is needed. (b) drawImage and createImageBitmap of an <img> that has
  been animating for 650 ms return frame 1 for GIF, WebP and APNG in all three engines.
- Eighth spike (spike/repack.mjs + rp.cjs, animWorker.mjs + wp.cjs): APNG/WebP container split + browser decode
  + OffscreenCanvas composite matched Chromium's ImageDecoder with 0 differing pixels on six fixtures in Chromium,
  Firefox and WebKit (lossy alpha WebP included). The planned Worker protocol (Worker fetches, meta/count,
  frame requests with seq, transferred ImageBitmaps) ran in all three engines for GIF, APNG and WebP, including
  out-of-order requests that force a rewind: 0 differing pixels. OffscreenCanvas 2D and createImageBitmap work
  inside a WebKit Worker.
- Ninth spike (cpu.cjs, cpu2.cjs): main-thread cost of a hidden animating 1280x720 15 fps GIF. Chromium CDP
  Performance.TaskDuration over 4 s: none 0.0 ms/s, opacity 0 0.0 ms/s, visible 0.1 ms/s. All three engines, a
  main-thread availability probe (1 ms busy slices completed in 3 s via MessageChannel, plus setTimeout lag):
  Chromium 2997/2999/2999 slices, Firefox 2995/3000/2999, WebKit 2996/2999/2998 for none/opacity-0/visible, timer
  lag unchanged within noise. GIF frame decoding runs off the main thread in every engine.
- Sixth spike (in-house GIF decoder, spike/gifdec.mjs + cmp.mjs + xb.cjs): 0 differing pixels against Chromium's and
  Firefox's ImageDecoder frames for a disposal-2/3 + offsets + transparency GIF (Go-generated), an ffmpeg
  sub-rectangle/transparency GIF and an interlaced GIF; 0 differing pixels against ffmpeg for four more GIFs (up to
  300 frames); on the interlaced file ffmpeg's second frame was wrong and ours matched the generating pattern.
  Speed: 1280x720x120-frame 5.6 MB GIF parses in 1.7 ms, composites at 3.7 ms/frame; full rewind 411 ms (hence
  16-frame snapshots).

## Design

### 0. One media-kind dispatcher (consistency backbone)
- `mediaKind(item)` -> 'image' | 'svg' | 'video' | 'audio' | 'unsupported' | null, from contentType + historical
  flag; plus per-item runtime state `mediaState[itemKey]`: 'converted' (image fell back to /display),
  'unplayable' (audio/video can't play). Every template branch and every guard listed above switches on it, so
  branches are mutually exclusive by construction; the l.257 "cannot be displayed" branch becomes
  `mediaKind === 'unsupported'`. `isVersionDisplayable` = kind in image/svg/video/audio.
- All prefix filters above (incl. editPanel.js l.423) go through one `isViewerType(ct)` (image|video|audio, plus
  `application/ogg` treated as audio). Also src/components/blocks/blockGallery.js l.91-92, which builds
  `lightbox.items` for note gallery blocks with its own `image/`|`video/` filter: it switches to `isViewerType`, so
  audio in a gallery block opens in the viewer too (E2E: a gallery block with an MP3 opens the audio card).
- `displayedUrl(item)` returns the URL actually on screen (viewUrl, the historical version's file URL, or the
  `/v1/resource/display` URL in 'converted' state). `_isEventForCurrentMedia`/`_isElementShowingCurrentMedia`/
  `checkIfMediaLoaded` compare against it instead of `item.viewUrl`, so the converted image's load event clears
  the spinner and stale events from the original stay ignored (vitest in mediaLoad.test.ts).
- `mediaErrorId` (navigation.js l.1137, keyed by item id) becomes part of `mediaState[displayedUrl]` ('error'),
  with `hasMediaError()` reading it; media-error.spec.ts and mediaLoad.test.ts pin the unchanged behavior.
- Runtime state, one table (the store field `mediaState` replaces `mediaErrorId`; it describes ONLY the item on
  screen and is reset to 'loading' whenever the displayed URL changes: navigation, version switch. It is NOT reset
  on close, preserving today's `_armMediaLoad` semantics (navigation.js ~l.1139-1148): every media branch is
  `x-if`-gated on isOpen (tpl l.190, l.237), so close destroys the element and reopen rebuilds it and re-requests
  (the function's comment about a reused element predates that; `_rememberClosedVideo` already says "closing
  drops the video element"). Keeping the state means an 'error'/'unplayable'/'converted'/'novideo' item reopens
  straight into its overlay/card with no spinner flash while the rebuilt element re-fires its error, exactly as
  `hasMediaError()` behaves today. Animation
  candidates are the one exception that re-runs on reopen: close tore down the Worker and revoked its blob URLs,
  so reopening an animated item re-runs its display flow (verdict cached, bytes from the HTTP cache), with the
  spinner armed until frame 1 is drawn. E2E (media-error.spec gains both): reopen the same deleted item -> overlay,
  no spinner; reopen the same animated GIF -> frame 1 drawn, spinner cleared, controls back):

  | state | entered when | stage shows | left when |
  |---|---|---|---|
  | loading | displayed URL set | spinner (after 15 s with no load, loadedmetadata or error: plus a "Still loading. Download instead" link, announced once) | load/loadedmetadata -> ready; error -> probing |
  | probing | <img>/<audio>/<video> error (allow-listed image types, or media code 3/4) | spinner, no overlay | probe answer |
  | ready | media loaded | media | URL change |
  | error | probe says gone, NETWORK error, or a non-allow-listed image error | existing "may have been deleted" overlay | URL change (navigating away and back retries, as today) |
  | converted | image probe says exists, type in /display allow-list | /display img + pill | URL change; /display error -> unplayable |
  | unplayable | media probe says exists, or /display failed | fallback card | URL change |
  | novideo | video loadedmetadata with videoWidth 0 | audio-card layout + note | URL change |

  Keying by displayed URL (with the reset) means a version switch never inherits another file's verdict and an
  event from a previous URL can never change the current state (the `displayedUrl` fence). The animation verdict
  cache (static/animated by hash) is separate and persists for the session.
- `pauseCurrentVideo`/`restartVideo` (navigation.js l.1257-1265; callers l.681, l.871, versionPanel.js l.90) are
  generalized to "current playable" (video, audio, animation). Other `isVideo`/`isImage` sites updated through the
  dispatcher: navigation.js l.430 (the media-error announcement names the type: gains "audio" and
  "animation"), l.449 (the preload loop `_preloadUpcoming`, l.447-458: animation candidates (gif/webp/avif/apng)
  are EXCLUDED from `new Image()` preloading, because a preloaded GIF would download and animate off-screen and
  then download again through the Worker; audio is not preloaded either; E2E counts requests for a GIF next to
  the current item),
  tpl l.115 (S key), l.237, l.511 (Save frame button x-show), cropPanel.js l.103 (Rotate uses isImage),
  zoom toolbar visibility; consumers of `data-lightbox-item` (resource.tpl, listResourcesDetails.tpl,
  reductionMember.tpl, displayResource.tpl, MRQL CustomMRQLResult via the generation prompt) all pass ContentType
  through `openFromClick`, so they inherit audio support; the generation prompt's "(it opens image/* and video/*
  in the app viewer and follows href for other types)" (template_generation_prompt.go l.373) gains audio/*, and
  its line "Keep a real href for
  non-image/video files" (template_generation_prompt.go l.375-376) becomes "non-image/video/audio" with its drift
  guard updated. Behavior change, intended and tested: on the resource page, the sidebar preview link of an audio
  resource (displayResource.tpl l.320) now opens the lightbox audio card instead of navigating to the raw file
  (the page has no audio player of its own; video already behaves this way). displayResource.tpl l.476 (`isVideo` server flag) is unrelated (page player) and unchanged; existing vitest mocks in mediaLoad.test.ts,
  staleness.test.ts and versionPanel.test.ts are updated.
- A vitest guard scans all of `src/**/*.js` (not just the lightbox files; this is how blockGallery.js was found)
  and fails on `startsWith('image/')`/`startsWith('video/')`/`startsWith('audio/')` and `/^(image|video)\//`-style
  tests outside the dispatcher module, with an explicit allow-list of non-viewer uses (each entry commented), so no
  viewer type check escapes it later.
- After the dispatcher stage the WHOLE vitest suite runs (any stub store calling isVideo/isImage breaks, not just
  the three named files).
- Implementation order: dispatcher refactor first with the
  existing vitest + lightbox E2E green, then features.
- Element-tag helpers route by mediaKind instead of by a mixed selector: `getMediaElement()` returns the img/
  object for image/svg, null for audio/video (zoom never runs on them), so the audio card's cover <img> (marked
  `data-audio-cover`) is never mistaken for media; `scheduleMediaCheck`/`checkIfMediaLoaded` pick `audio` for
  kind audio; `_mediaElementUrl` learns AUDIO; `canShortcut()` adds AUDIO to its bail list, and `canNavigate()` (tpl
  l.14) gets AUDIO with exactly VIDEO's existing semantics (it returns `paging` for a focused VIDEO, i.e. arrows
  belong to the player while PageUp/PageDown still page), so a focused audio player seeks without also navigating; gestures/zoom guards become
  `!this.isZoomable()` (true only for image/svg): wheel on audio navigates exactly like wheel on video today
  (the wheel handler documented at gestures.js l.261-325), dblclick/pinch on audio do nothing, animated images zoom/pan like images; swipe navigation
  still works on audio. `_touchOnVideoControls` (gestures.js l.59-65) today treats a touch inside the bottom 48 px
  band (`VIDEO_CONTROLS_BAND_PX`) of a <video> as a controls touch; it gains an <audio> branch where the WHOLE
  element counts as controls (a native audio element is about 54 px tall and is nothing but controls), so dragging
  the audio seek bar never swipes; the video band rule is unchanged. E2E: a touch drag across the audio element
  does not navigate; a swipe on the cover art does.
- `_rememberClosedVideo`/`restoreClosedVideo` generalized to the current <video>|<audio> (resume position and rate
  on reopen; never resumes playback: the element stays paused, as video does today; E2E for audio).

### A. Audio ("music formats")
- The existing "The Current Version cannot be displayed" card (tpl l.257, kind 'unsupported') gains a Download
  button next to "Open resource page", so every non-viewable item also has a useful action.
- Branch for kind 'audio': a centered "now playing" card (w-[min(28rem,90vw)], solid stone-900 bg, ring like the
  frame card): square cover art, title, owner link text, native `<audio controls preload="metadata">` full width.
  Cover: `/v1/resource/preview?id=&width=600&v=hash&fallback=none`; the new `fallback=none` query flag makes the
  preview handler answer 404 (no-cache) instead of the placeholder redirect, both for a nil thumbnail and for a
  generation error (l.708-719 redirect on either), so img @error reliably swaps to an
  inline music-note SVG placeholder (aria-hidden). Missing ffmpeg/no art still renders cleanly. The version panel
  keeps its existing per-version preview image (generic placeholder for audio), and lightboxVersionPanel.tpl
  l.29-36 labels audio versions "Audio" instead of the raw content type.
- Loading: the audio branch clears the spinner on `loadedmetadata` (readyState >= 1), because with
  preload="metadata" Chromium stops at HAVE_METADATA and never fires `loadeddata`; checkIfMediaLoaded treats AUDIO
  readyState >= 1 as loaded.
- Server: new `case isAudio:` in LoadOrCreateThumbnailForResource mirroring the video canonical-source pattern:
  `ffmpeg -i <file> -map 0:v:0 -frames:v 1 -c:v png -f image2pipe pipe:1` (PNG output: no pix_fmt
  range errors for PNG/alpha covers; the thumbnail pipeline decodes and resizes it) (temp-file input like video, since
  many containers need seeking), run under the same VideoThumbnailGenerationLock + configured timeout as video
  thumbnails (l.765-790); success decodes the PNG in Go and stores the (0,0) canonical row as JPEG (q90, alpha
  flattened onto black) with ContentType image/jpeg, exactly like the video path (l.836-846 hard-codes
  image/jpeg for that row), so later sizes resize from it and the stored bytes match their content type.
  No cover -> `return nil, nil`. The answer is NOT written to the preview table: the (0,0) row is the custom
  thumbnail's canonical row, an empty-Data (0,0) row is treated as poisoned and deleted (l.72-90), and group
  export/import copies that row, so a marker there would collide with all three. Instead both outcomes use one
  in-memory negative cache keyed by (resource id, file hash): "no cover" entries live 24 h, "unavailable"
  (ffmpeg missing, timeout, generation error) entries live 10 min, bounded at 65,536 entries with oldest-first
  eviction (about 5 MB). Documented cost: after a restart or eviction a coverless file runs one ffmpeg again on
  its next preview (a stream-copy probe, tens of ms, under the same lock); there is no unbounded repeat because
  the next answer is cached again. A Go test asserts no (0,0) row is created for a coverless file and that a
  second preview within the TTL does not invoke ffmpeg (counted through the existing command seam). Classification does not
  parse stderr wording: a non-zero exit with empty output, with ffmpeg present and not caused by context
  cancellation/timeout, counts as "no cover"; the TTL bounds the cost of misclassifying a transient failure.
- List pages with many audio files: each first preview runs one ffmpeg (stream copy of the attached picture,
  tens of ms) under VideoThumbnailGenerationLock's concurrency limit; a request that times out gets the placeholder
  with no-cache and is retried on a later view, never an error page; afterwards the (0,0) row or the negative
  cache answers instantly. A Go test loads 20 audio previews concurrently and asserts all complete.
- This intentionally changes list pages: audio cards now show embedded cover art instead of the generic
  placeholder (one ffmpeg run per file, then the cached (0,0) row; coverless files are negative-cached in memory). Existing
  The surfaces that request /v1/resource/preview and so start showing covers (grep of templates and src):
  partials/resource.tpl (cards), listResourcesDetails.tpl, displayResource.tpl, createResource.tpl,
  partials/entityPickerResult.tpl, partials/hovercard.tpl, partials/reductionMember.tpl,
  partials/versionPanel.tpl, partials/blockEditor.tpl, and in JS lightbox/versionPanel.js, customThumbnail.js,
  reductionReview.js, templatePreviewRender.js and utils/renderMentions.js. All of them already handle a JPEG
  preview or the placeholder for any type, so none needs code changes; the E2E sweep opens a card, the detail
  page, a hover card and the entity picker for an audio resource with a cover and checks the img loads (naturalWidth > 0).
  Existing
  Go and E2E tests asserting the placeholder for audio are searched for and updated (`grep -rn "placeholders/file"
  e2e server application_context`).
- Audio with `loadedmetadata` but duration NaN/0 still shows the card (streams/odd containers); only an `error`
  changes state.
- Playback stops on navigate/close (element unmount) and resumes position on reopen (generalized restore).
- Keyboard: Space stays "next item" unless the <audio>/<video> has focus (canShortcut AUDIO fix), deliberately
  consistent with the rest of the viewer; the audio card shows a hint line "P play/pause · Space next item"; P toggles
  play/pause of the current audio/video/animation, gated like S (`!isExpanded()`, `canPanelShortcut`, no
  ctrl/meta/alt, not repeat). Rate keys and frame keys match on `event.key` in `handleMediaKeydown($event)`, called
  from the EXISTING bare `@keydown.window` attribute (tpl l.121; a second identical attribute would be dropped by
  the HTML parser). That expression is currently gated entirely on `quickTagPanelOpen`, so it is restructured to
  `$store.lightbox.isOpen && ($store.lightbox.handleMediaKeydown($event) || ($store.lightbox.quickTagPanelOpen &&
  canPanelShortcut($event) && (<existing collection/suggested handlers>)))`: media keys work with or without the
  panel, and the quick-tag behavior is unchanged (its existing specs pin it). `handleMediaKeydown` runs its own
  gate first, `canMediaShortcut($event)`, a new predicate next to canPanelShortcut in the template's x-data
  (tpl l.40-60) that shares its element checks but not its modifier rule: false if single-key shortcuts are
  turned off (see Accessibility), if `isExpanded()`, cropOpen or
  confirmDialog.isOpen; false if the active element is outside the viewer dialog (the 2.1.4 focus gate below), is
  INPUT/TEXTAREA/SELECT or contenteditable, or sits in `[data-edit-panel]`/`[data-tag-confirm-ui]`; false if
  metaKey, or if ctrlKey/altKey are set WITHOUT `getModifierState('AltGraph')` (so browser chords stay browser
  chords, while AltGr-produced '<'/'>' pass; canPanelShortcut itself, which rejects any ctrl/alt, is unchanged);
  P additionally ignores `event.repeat`. It returns true ONLY when it consumed one of P , . < >; those keys are
  disjoint from the quick-tag keys (a s d f g h j k l, z x c v b r, 1-9; a vitest asserts the disjointness), so
  the short-circuit can never swallow a quick-tag key. Vitest covers the restructured expression by evaluating it
  against a stub store for each key class;
  P likewise goes through it rather than a new `@keydown.p.window`
  (matching ONLY on the produced character `event.key` in `'<' '>' ',' '.' 'p' 'P'`, regardless of Shift, so
  AZERTY's Shift-produced '.' and US Shift+',' = '<' both work: the character, not the physical key, decides;
  ctrl/meta/alt combinations are rejected EXCEPT AltGr (`event.getModifierState('AltGraph')`, which Windows also
  reports as ctrl+alt), so layouts that need AltGr for '<'/'>' work), never on Alpine's .comma/.period modifiers; rate applies to video and audio. Native controls
  keep their own keys when focused (canShortcut/canNavigate bail on AUDIO/VIDEO, so Space and the arrows stay
  the player's). P , . < > are deliberately NOT blocked while a native control has focus: `handleMediaKeydown`'s
  gate is `canMediaShortcut`, which does not bail on VIDEO/AUDIO, and no engine's native media
  controls use those keys, so P toggles, `,`/`.` step and `<`/`>` change the rate of the very element that has
  focus. E2E pins it: with the <video> focused, `.` steps one frame and ArrowRight still seeks (not navigates).
- The speed menu's keydown handler stops propagation of everything except Tab, so P , . < > and Escape act on the
  menu (Escape closes it), never on the viewer.

### B. Animated images (GIF, animated WebP, APNG, animated AVIF)
Why in-house demuxers and not ImageDecoder alone (the trade-off, on record): ImageDecoder exists only in secure
contexts and not at all in WebKit. This app is typically self-hosted and opened over plain http on a LAN, where
ImageDecoder is absent in EVERY engine; an ImageDecoder-only design would make criterion 2's own check (pause a
GIF, step 3 frames, save) fail for those users, leaving pause-only everywhere there. The demuxers are the
smallest code that meets the criterion on every origin: ~200 lines of GIF decoding and ~150 lines of APNG/WebP
container splitting (pixel decoding of PNG/WebP stays in the browser), all pure functions covered by parity,
unit and fuzz tests. agents.md's minimum-code rule is honoured in that nothing beyond what the criterion needs is
built (no AVIF demuxer: AV1 sequences stay on ImageDecoder).

One animation Worker, three demuxers, no server work, no npm dependency. GIF, APNG and animated WebP get full
controls (play/pause, step, counter, Save frame) in Chromium, Firefox AND WebKit, on https AND plain-http LAN
origins; none of them needs ImageDecoder. Only animated AVIF depends on ImageDecoder (see below).
- **Worker**: `src/components/lightbox/anim/animWorker.js`, created per displayed animation with
  `new Worker(new URL('./anim/animWorker.js', import.meta.url), {type: 'module'})` (seventh spike: Vite emits it as
  its own asset and it runs in all three engines). It imports only `anim/gifDecoder.js` and `anim/repack.js`
  (pure modules, no imports from main modules). The eighth spike ran this exact protocol in all three engines.
- **GIF (the user's named example): an in-house streaming GIF decoder.** `anim/gifDecoder.js` (block walker + LZW
  + compositor, ~200 lines, pure functions) decodes in the Worker, so a large frame never blocks the UI
  thread. Spike evidence (spike/gifdec.mjs, the reference implementation):
  - pixel-identical (0 differing pixels) to Chromium's AND Firefox's ImageDecoder output on: a Go-built GIF with
    disposal 2 and 3, partial-frame rectangles and transparency (d.gif); an ffmpeg-optimized GIF with 29/30
    sub-rectangle frames and transparency (t1.gif); an interlaced GIF (i.gif, also matched against its known
    generating pattern);
  - pixel-identical to ffmpeg on g.gif, t1.gif, t2.gif (diff_mode=rectangle palette), and big.gif (300 frames,
    285 sub-rectangles, transparency);
  - cost: parse 1.7 ms for a 5.6 MB 1280x720 120-frame GIF; 3.7 ms per composited 720p frame; 188 ms for all 300
    frames of big.gif.
  These fixtures (and their generators) become the vitest suite `gifDecoder.test.ts`: each frame of each fixture is
  compared with checked-in reference RGBA hashes produced by the browser ImageDecoder in the spike (so the
  reference is a browser's rendering, not our own output); plus chunked feeding (1-byte, 7-byte, 4 KB chunks give
  identical frames), truncated files (frames decoded so far stay usable, no throw), a malformed block (decoder
  reports 'error' -> pause-only), NETSCAPE loop count, and delay normalization.
  - Streaming: the Worker receives the response body chunks as they arrive (one `fetch` with the per-item
    AbortController), the block walker resumes at the last complete block, and each frame's compressed data is
    kept as byte views (memory ~ file size). The first verdict comes from the same walk: NETSCAPE2.0 or a second
    image descriptor -> animated; the trailer after one image -> static.
  - Composition: sequential cursor (RGBA canvas after frame k + the disposal-3 save buffer), with snapshots every
    16 frames (total snapshot budget 64 MB, spacing widened for longer GIFs), so Previous re-composites at most 16
    frames (<= 60 ms at 720p measured) instead of rewinding from frame 0 (411 ms worst case measured).
  - Frames are posted to the UI thread as ImageBitmaps (transferable); the UI keeps the current one plus an 8-frame
    LRU for instant back-and-forth stepping.
  - Guards for every demuxer (-> pause-only mode): file > 64 MB, width*height > 16 MP, frames > 5000, or a
    decode/parse error.
  - Repacker edge fixtures, each in the parity E2E against Chromium's ImageDecoder: an APNG whose default image is
    NOT part of the animation (IDAT before the first fcTL; the splitter skips it, as browsers' animations do), an
    APNG with num_plays=2 (plays twice, then stops on the last frame), and an animated WebP with a non-transparent
    ANIM background color plus dispose-to-background on offset frames (browsers dispose to transparent; the
    fixture pins whatever the engine's own decoder does).
  - Malformed-input behavior matches the browser's rendering, pinned by fixtures in the browser parity E2E: no
    global or local palette (browsers draw a default black palette), a zero logical screen size (use the first
    frame's size), and frames extending past the logical screen (clipped).
- **APNG and animated WebP: container split + browser decode + composite** (`anim/repack.js`, ~150 lines). The
  Worker walks the container (APNG: IHDR/acTL/fcTL/IDAT/fdAT chunks; WebP: VP8X/ANIM/ANMF), rebuilds each frame as
  a standalone single-frame PNG (IHDR with the frame size, the shared PLTE/tRNS/gAMA/cHRM/sRGB/iCCP/sBIT chunks,
  the frame's IDAT/fdAT data as IDAT, CRCs recomputed) or WebP (RIFF with the ANMF sub-chunks; a VP8X with the
  alpha flag when an ALPH chunk is present), lets the browser decode it with `createImageBitmap(blob)` (pixel
  decoding stays the browser's job, so color types, bit depths, Adam7 and lossy/lossless VP8/VP8L all just work),
  and composites onto an OffscreenCanvas with the format's ops (APNG dispose none/background/previous with a
  frame-0 'previous' treated as background, blend source/over; WebP dispose none/background, blend/no-blend).
  Eighth spike: on six fixtures (full-frame APNG/WebP; ffmpeg APNG with sub-rectangles; APNG with alpha; img2webp
  lossless WebP with sub-rectangles and over-blending; lossy WebP with alpha, background disposal and both blend
  modes) every composited frame equals Chromium's ImageDecoder frame with 0 differing pixels in Chromium, Firefox
  AND WebKit; 1-11 ms for 10 frames at 160x90.
- **Animated AVIF**: ImageDecoder (Chromium 94+, Firefox 133+, secure contexts; available inside Workers) in the
  same Worker, `data: response.body` streaming (spiked on the main thread: a throttled 2 MB file reports ready +
  frame 0 at 2 ms/25 ms). Without ImageDecoder (WebKit, plain-http origins) animated AVIF uses pause-only mode.
  This is the one remaining documented gap of criterion 2 (an AV1 sequence cannot be split into stills the way
  PNG/WebP frames can); animated AVIF is rare in practice.
- **Worker protocol** (eighth spike ran it in all three engines: open, count, sequential frames, then random-order
  frames with rewinds, 0 differing pixels against the reference compositor):
  - UI -> Worker: `{type:'open', url, kind:'gif'|'apng'|'webp'|'avif', maxBytes}`, `{type:'frame', index, seq}`,
    `{type:'close'}`. The Worker fetches the URL itself (same-origin, cookies sent like the page's fetch), so
    nothing is copied through the UI thread; `close` aborts the fetch and calls `self.close()`; the UI also
    `terminate()`s the Worker on cleanup as a backstop.
  - Worker -> UI: `{type:'verdict', animated:boolean}` (GIF only: the first decision of the block walk),
    `{type:'meta', width, height, loop}`, `{type:'count', count, delays, final}` (sent again as streaming adds
    frames; `final` once the trailer/IEND/end of RIFF is seen), `{type:'frame', index, seq, bitmap}` with the
    ImageBitmap transferred, `{type:'error', reason}`.
  - Messages are handled strictly in order (a promise queue in the Worker), so a frame request never races a
    stream chunk. A request for a frame whose bytes have not arrived is parked and answered when they arrive.
  - At most two frame requests in flight: the current one and one decode-ahead (playback asks for k+1 as soon as k
    is drawn). Stepping bumps `seq`; any frame message with an older seq is closed (`bitmap.close()`) on arrival
    and dropped, so a burst of key presses never shows a stale frame.
  - Ownership: the UI owns every received bitmap. It draws it, then keeps it in an LRU bounded by pixel memory
    (128 MB of width*height*4, at least 2 entries, at most 8: eight 160x90 frames, two 16 MP frames), for instant
    back-and-forth stepping; the Worker's snapshot budget is separate (64 MB); vitest pins the budget math; eviction, stale arrival, navigation and close all call `bitmap.close()`. Save frame
    draws the current LRU bitmap to a canvas at native size.
  - Reactivity: the Worker, ImageBitmaps, ImageDecoder, AbortControllers, the canvas element and the
    ResizeObserver live in a plain module-level `Map` keyed by the per-display token, never on the Alpine store (a
    proxied native object breaks transfer and leaks); the store holds only primitives (state, mode, frameIndex,
    frameCount, countFinal), which the template reads.
  - Canvas ownership: the canvas is declared in the template inside `<template x-if="animMode === 'decoder'">`
    (never inserted imperatively, so Alpine owns its lifecycle and morphing can't orphan it) and registers itself
    with `x-init="$store.lightbox._animAttachCanvas($el, displayToken)"` (in an x-init expression `$el` IS the
    canvas; the method only stores the reference passed to it, never reads `$el`/`$refs` itself). The runtime
    draws only if the attached token equals the current display token; x-if teardown plus token change detach it.
    On attach it immediately paints the current frame from the LRU (frame 1 is usually decoded before x-if
    renders the canvas), so the canvas is never blank when it appears.
  - Worker failures are caught on every channel: the constructor's try/catch, `worker.onerror` (a module Worker
    that fails to load reports asynchronously, not by throwing), `worker.onmessageerror`, `{type:'error'}`
    messages, and the 5 s first-frame timeout; each routes to the same pause-only fallback. Only environment
    failures (worker-unavailable, worker-error, worker-messageerror, an unexpected `worker:` exception, the
    first-frame timeout) count toward the circuit breaker; a content error (too-large, bad-*, truncated, http-*)
    says something about one file and does not. For APNG, WebP and AVIF the Worker reads the whole body before it
    can answer, so the 5 s clock starts at its `loaded` message, with a separate 120 s download limit
    (`download-timeout`, not an environment failure). The repacked per-frame files of an APNG or WebP are bounded
    to twice the input cap in total (`too-large`), since each frame repeats the shared iCCP/PLTE chunks.
  - The hit-target img's transition list excludes opacity (an explicit `transition-[max-width,width,height,
    transform]` replaces `transition-all` while an animation is displayed), so the opacity flip between modes is
    instant, and it carries `motion-reduce:transition-none` like the other stage media.
  - A GIF whose final frame count is 1 although it carried NETSCAPE2.0 drops to the static UX: controls hidden,
    the img shows the original-bytes blob, verdict cached as 'static'.
    E2E: 30 rapid ArrowRight/ArrowLeft presses across GIF/PNG/video leave exactly one canvas, showing the current
    item's frame.
  - Color: APNG frames carry the file's iCCP chunk (copied with the other shared chunks), and every engine then
    matches its own <img> rendering (eighth spike, AdobeRGB-tagged APNG: 0 differing pixels in all three engines).
    Animated WebP with an ICCP chunk is engine-dependent (spike: Chromium does NOT color-manage animated WebP in
    <img>/ImageDecoder but does for a still WebP with ICCP; WebKit does; Firefox renders both the same): the first
    ICC-tagged animated WebP of a session is calibrated once, building frame 1 with and without the copied ICCP and
    comparing both against drawImage of the <img> of the same URL (an HTTP-cache hit after the Worker's fetch), and
    the matching variant is remembered for the session. Every rebuilt WebP frame sets the VP8X alpha flag (the
    spike found that a lossless VP8L frame with alpha inside the bitstream is treated as opaque by Chromium
    without it). Fixtures: AdobeRGB-tagged APNG and WebP in the parity E2E, run in all three engines.
- Candidates: image/gif, image/webp, image/avif, image/apng, image/vnd.mozilla.apng. Plain image/png and
  image/jpeg are NOT candidates: the upload detector (gabriel-vasile/mimetype v1.4.13, which defines
  image/vnd.mozilla.apng and checks for acTL) already separates APNG, so the bulk of every gallery takes exactly
  today's code path. Residual: a PNG stored as image/png by a path that bypassed detection animates natively
  without controls (documented).
- One download per file, no double fetch, and no 'unknown' for well-formed GIFs:
  - GIF with no cached verdict: a main-thread streamed GET walks the blocks and stops at the first verdict or at
    64 KB (the same walker the preloader uses):
    - whole file read within 64 KB (small GIFs) -> decided from those bytes; static -> img src = blob of the bytes
      (one download); animated -> the bytes are handed to the Worker (transferred, no second request).
    - NETSCAPE2.0 or a second image descriptor within 64 KB (nearly every animated GIF: the looping extension sits
      in the first few hundred bytes) -> stream cancelled, Worker fetches the file (the wasted part is at most
      64 KB), img src = frame-1 blob.
    - undecided at 64 KB (a big first frame, i.e. almost always a large static GIF) -> stream cancelled and the img
      gets the normal URL, so large static GIFs keep today's progressive paint and get no controls. After the img's
      `load`, the Worker confirms from the (now HTTP-cached; /files is immutable without auth and a cheap 304 with
      auth) bytes: static -> verdict cached, nothing changes; animated (rare: a non-looping GIF whose first frame
      exceeds 64 KB) -> pause-only controls attach. Under reduced motion the img stays at opacity 0 until that
      confirmation; at the img's `load` the frame-1 still (drawImage) is shown at once, which for the static
      case is the whole image, so reduced-motion users never wait on a blank stage beyond the image's own load.
    Only a parse error, a guard trip, or the rare case above ends in pause-only.
  - WebP/AVIF with no cached verdict: a `Range: bytes=0-65535` read decides (`sniffAnimated()`: VP8X animation flag
    or ANIM chunk; `ftyp` brand `avis`; these sit in the first few hundred bytes, so the window is always
    decisive for well-formed files). Static -> img gets the normal URL. Animated -> the Worker fetches the full
    file (the extra cost is at most the 64 KB window); img src = frame-1 blob. APNG: animated by type, no sniff.
  - Verdict cache: a per-session Map keyed by hash (or versionId) makes revisits instant with no request; a cached
    'static' GIF/WebP/AVIF takes exactly today's path (img gets the normal URL, no Worker, no sniff).
  - 'unknown' (a malformed header, a sniff/parse error, a guard trip such as a file > 64 MB, the Worker
    constructor throwing, or ImageDecoder unavailable for an animated AVIF) -> pause-only mode: normal motion
    reveals the native img with Play/Pause; reduced motion shows the frame-1 still first. ImageDecoder availability is decided on the UI side (`typeof window.ImageDecoder ===
    'function' && isSecureContext`) and sent in the open message as `useImageDecoder`; the Worker uses it only if
    its own scope also has it, so tests that delete window.ImageDecoder exercise the real fallback.
  - `new Worker(...)` is wrapped in try/catch: it can throw in the sandboxed opaque-origin iframe the template
    live-preview pane uses (server.go notes the bundle runs there) or under a restrictive embedder; a throw means
    pause-only, never a broken stage. Vitest stubs a throwing Worker constructor.
  - While waiting, the existing spinner shows (announced once as "Loading media").
  - Preloading keeps today's behavior for static media: `_preloadUpcoming` (navigation.js l.447-458) still
    preloads plain images, and for upcoming animation candidates it first resolves the verdict ahead of time (WebP/
    AVIF: the same 64 KB range sniff; GIF: a main-thread streamed walk that stops at the first verdict, capped at
    64 KB, and is only a hint), then preloads with `new Image()` only when the verdict is 'static', so galleries of
    static WebP/AVIF/GIF still get next-item preloading. Animated upcoming items are not preloaded (they would
    download and animate off-screen); their verdict is cached so their display starts the Worker immediately.
    E2E: with a static WebP next, the next item's image request happens before navigation; with an animated GIF
    next, no full request happens before navigation.
- The viewer owns the clock from the first painted frame (frame 1 is the first thing shown), so there is never a
  visible restart and the frame number is always exact.
- Pause-only mode: the img gets the normal URL and animates natively; Play/Pause is the only media control. Pause
  draws the img onto a canvas with drawImage, turns it into a blob URL and swaps the img src to it (`displayedUrl`
  follows, so load fencing stays correct); Play swaps the URL back (restarts, acceptable in this mode). The still
  is always frame 1: the HTML spec makes drawImage of an animated <img> use the default/first frame, and the
  seventh spike confirmed it in Chromium, Firefox and WebKit for GIF, WebP and APNG mid-animation, so Pause shows
  frame 1 deterministically (the button label says "Pause (shows first frame)" in this mode, and the announcement
  is "Paused on first frame"). Reduced motion, including every 'unknown' verdict: the img is held at opacity 0,
  and the frame-1 still is produced the same way before anything is revealed. It never routes to
  /v1/resource/display, so a normal WebP/AVIF on a server without ImageMagick can never end on the fallback card.
  Crop in this mode shows the same frame-1 still, which is exactly what the server's crop keeps.
  `data-anim-state`/`data-anim-mode="pause-only"` sit on the img in this mode (on the canvas in decoder mode) for
  deterministic tests.
- Rendering: the canvas is a sibling of the img inside the existing media box (tpl l.180: `relative max-h-[90vh]
  max-w-[90vw] flex items-center justify-center`). That box has no size of its own: it shrink-wraps its only
  in-flow child, the img, and the zoom/pan transform is applied to the img (tpl l.199), and transforms do not
  affect layout, so the box always equals the img's layout box, through panel transitions, window resizes and
  fullscreen. The canvas is therefore simply `absolute inset-0 w-full h-full` (no ResizeObserver, no box copying,
  nothing to drift when the img moves without resizing) and binds the same transform/transition through one
  shared `mediaTransformStyle()` helper used by both elements. The img is
  `object-contain` (tpl l.198) inside a box that `_mediaMaxWidthClass` and `max-h-[90vh]` can make larger than the
  picture, so the canvas carries the same `object-contain` class (object-fit applies to <canvas>, a replaced
  element) with its backing store at the intrinsic frame size: both letterbox identically. A known trap in this
  codebase is that object-fit letterboxing is invisible to box geometry, so the test compares PIXELS: E2E with a
  wide GIF in a tall viewport and a tall GIF in a wide one, plus at 200% zoom: a screenshot of the stage in decoder
  mode equals the screenshot of the frame-1 still shown in the plain img (pause-only rendering of the same
  frame). Pixel comparison is defined precisely: the fixtures are smaller than the stage at 100% zoom, so
  neither element is resampled and equality is exact; the letterbox geometry case (wide and tall fixtures scaled
  down to fit) compares the bounding box of non-background pixels, which must agree within 1 px on each edge,
  rather than every pixel (canvas and img downscaling filters may differ). The img stays in
  layout at opacity 0 as the hit-test target (clicks, drag, dblclick, `@click.self` close unchanged), the alt-text
  carrier, and the source of naturalWidth/zoom/crop math; the canvas is `aria-hidden` and `pointer-events-none`.
  `getMediaElement()` keeps returning the img.
- Orientation: GIF has none. For WebP/AVIF/APNG the sniff reads orientation signals (VP8X EXIF flag, AVIF
  irot/imir, APNG eXIf); any present -> pause-only, since decoded frames would not be oriented like the img.
  Plus a dims guard: decoded frame size must equal the img's natural size, else pause-only.
- Playback: setTimeout per frame using its delay (delays <= 10 ms are treated as 100 ms, matching Blink and
  Firefox); loop count honored (finite loops end paused on the last frame; Play restarts from frame 1); playback
  waits for a frame whose bytes have not arrived yet. Stepping pauses; Next wraps last -> 1 and Previous 1 -> last
  for looping animations once the frame count is final (while still streaming the counter reads "Frame 3 / …" and
  Previous does not wrap); finite-loop animations clamp.
- Controls (see "Controls" under E for the shared group): Play/Pause (P), Previous frame (,), Next frame (.),
  counter "Frame 12 / 48" as `<output aria-live="off">`. Save frame is the existing toolbar button (and S), now
  visible for animations in decoder mode, so `video-frame-capture.spec.ts` still finds exactly one.
- Save frame readiness: today `canCaptureFrame()` (frameCapture.js ~l.59-60) is `videoFrameReady && isVideo(...)`,
  and `videoFrameReady` is set only by `onVideoFrameReadiness` for video. It becomes
  `mediaKind === 'video' ? videoFrameReady : animFrameReady`, where `animFrameReady` is true while decoder mode has
  a composited current frame (false in pause-only mode, while pending, and after cleanup). The button's x-show
  and the S key both read `canCaptureFrame()`, so one predicate gates both; vitest covers each kind/mode.
- Save frame: frameCapture.js gets `_captureSource()` returning {canvas, label, fields} for video (unchanged path)
  or animation (the current composited frame drawn at native size). Server: SaveVideoFrameAsResource accepts
  video/* or the five candidate types; image captures send `frameIndex` (1-based, 1..100000, required for images,
  rejected for video) and optional `versionId` (must belong to the resource; its content type is validated, so a
  historical GIF of a resource that is now a JPEG can be captured); `time` stays required for video only
  (GetSaveVideoFrameHandler ~l.1168; SaveVideoFrameQuery.Time loses `openapi:"required"`, documented as "required
  for video"); name `base + " (frame 12)"`. Duplicate frames keep the 409 existingId path; the card says "Frame
  already saved" plus "This exact image already exists as" and a link to the existing resource (dedup is global by
  hash, so it may be another resource, not an earlier save of yours; this is also what happens when two different
  frames have identical pixels, e.g. two solid-color frames: the card says "identical pixels" so it does not look
  like a failure). OpenAPI, MCP catalog classification and docs updated.
- Reduced motion: `matchMedia('(prefers-reduced-motion: reduce)')` read on each display, and its `change` listener
  pauses a running animation; animations open paused on frame 1; stage media get `motion-reduce:transition-none`;
  the capture flash is skipped.
- Original bytes for save/copy/drag: as soon as the Worker holds the complete file, it posts a copy of the
  original bytes back and the hidden hit-target img's src switches from the frame-1 blob to a blob URL of those
  bytes with the original type (no network request). Doing it eagerly, not on the first pointerdown, avoids a race
  with macOS context menus that open on mousedown. The cost of the hidden img's native animation was measured
  (ninth spike, Chromium CDP Performance metrics over 4 s with a 1280x720, 15 fps, 120-frame GIF): main-thread
  task time 0.0 ms/s at opacity 0, the same as no image at all (0.1 ms/s when visible); GIF frame decoding runs
  off the main thread. Before completion (a large file still streaming) the img holds the frame-1 blob. Right-click "Save image as", "Copy image" and drag-out therefore produce the
  original animated GIF/APNG/WebP, exactly as with today's <img src=viewUrl>. The swap is internal: `displayedUrl`
  is updated before `src` changes and the store's state stays 'ready' (the extra load event only re-confirms it,
  never re-arms the spinner); the intrinsic size is identical, so naturalWidth, zoom level, pan offset and crop
  math are unaffected. E2E: zoom to 200% and pan on a large GIF while it is still downloading; after the swap the
  zoom percentage, pan offset and the canvas/img boxes are unchanged. Its pixels are never read (the canvas and
  the frame-1 still come from the Worker). E2E: once `countFinal`, fetching the img's src yields bytes whose hash
  equals the resource hash; in Chromium, a drag from the stage (`page.dragAndDrop` into a drop zone that records
  the DataTransfer) carries an image whose bytes equal the original file.
- Crop/rotate on an animated item: available as today (cropPanel RASTER_EDITABLE, cropPanel.js l.26-36, includes
  gif/webp/avif; it does NOT include APNG, so APNG keeps having no Rotate/Crop, unchanged, and the confirm below
  never applies to it). For a
  detected animation (or a candidate type whose verdict is 'unknown', i.e. pause-only, since it may animate) they first pause and open the existing confirmDialog "Rotating (or cropping) keeps only the
  first frame (not the frame on screen). The animation will be lost. Continue?"; Cancel returns focus to the button.
  - The crop overlay (tpl l.1731-1790) mounts `imageCropper({imageUrl: getCurrentItem()?.viewUrl})`, which renders
    its OWN <img :src="imageUrl"> of the original file, so it would animate (and re-download) the file. For every
    animation candidate the overlay instead gets `imageUrl: cropSourceUrl()`, the frame-1 still blob URL (decoder
    mode: the composited frame 1; pause-only mode: the drawImage still, which the seventh spike showed is frame 1
    in every engine). It has the same intrinsic size as the original, so crop coordinates are unchanged. Static
    items keep viewUrl. E2E: the cropper's <img> src is a blob: URL for a GIF and stays still (two screenshots 1 s
    apart are identical under normal motion).
  - Server: RotateResource and CropResource decode with `image.Decode` (resource_media_context.go ~l.1401, crop
    ~l.1679), which for a GIF returns only the first frame's own rectangle, so a GIF whose first frame is offset or
    smaller than the logical screen is rotated/cropped at the wrong size today (pre-existing). A small
    `decodeFirstFrame` helper fixes it for image/gif: `gif.DecodeAll`, then draw frame 0 onto a transparent RGBA
    canvas of the logical screen size. Go tests with the offset-first-frame GIF fixture for both rotate and crop
    (result size = logical screen size; crop coordinates match what the cropper showed).
- Async hygiene: per-display token (the displayDetails fence pattern) drops stale Worker/decoder results. Every
  path that changes what is displayed goes through ONE `_displayedUrlChanged(item)` that bumps the token, tears
  down the animation runtime and resets `mediaState`: navigation, close, version switch,
  `_preserveDisplayedVersion`, a details refresh that changes `viewUrl`/hash, and rotate/crop-as-replacement
  (which change the file's hash). E2E: rotate an animated GIF (confirm), the stage reloads the new file, its new
  hash is sniffed afresh and found static (the rotate kept one frame), so no media controls remain. Cleanup: Worker terminate (one Worker per displayed animation), decoder.close(),
  abort fetches, clear timers, disconnect ResizeObserver, revoke blob URLs. Callbacks hold element references
  captured at setup, never `$el`/`$root`; no x-if wraps an x-teleport; focus rescue one macrotask after a control
  disappears.
- Module: `src/components/lightbox/mediaPlayback.js`, keys prefixed `anim`/`playback`/`media` (a vitest asserts
  no key collisions across composed modules, e.g. with `animationsDisabled`).

### C. Images the browser can't decode (TIFF, HEIC/HEIF, PSD, JPEG XL, ...)
- New endpoint `GET /v1/resource/display?id=&v=<hash>[&versionId=]` (scopedAPI; reads the file through the same
  scoped resource/version lookup as /v1/resource/view and /v1/resource/version files, so subtree and version access
  match). Rejects with 422 files over 200 MB, or over 200 MP measured before decoding: `image.DecodeConfig` for Go
  formats, `magick identify -ping -format "%w %h"` for ImageMagick formats (DB dims are often 0 for exactly these
  files); memory: Go-decodable formats are capped at 100 MP (RGBA <= 400 MB per conversion, semaphore 2);
  ImageMagick formats are never decoded into Go at full size. ImageMagick runs through the existing detection in
  decodeWithImageMagick (resource_media_context.go ~l.532: `magick`, else IM6 `convert`/`identify`), always reading
  stdin (works for every afero backend), always with an explicit coder chosen from a content-type allow-list
  (image/tiff->`tiff:`, image/heic|heif->`heic:`, image/vnd.adobe.photoshop|image/x-photoshop->`psd:`,
  image/jxl->`jxl:`, image/jp2->`jp2:`, image/avif->`avif:`, image/bmp->`bmp:`), so format
  auto-detection can never reach MVG/MSL/SVG/text/ephemeral coders; types outside the list are never handed to
  ImageMagick (422). Pixel bound first: `identify -ping -format "%w %h" <coder>:-[0]` (IM7 `magick identify`), then
  `<coder>:-[0] -auto-orient -colorspace sRGB -depth 8 -resize "2560x2560>" png:-` (CMYK PSD/TIFF and 16-bit
  files come out as 8-bit sRGB; an embedded CMYK ICC profile is not applied, so CMYK colors are approximate,
  documented), each with `-limit memory 256MiB -limit map 512MiB
  -limit disk 1GiB -limit area 128MP -limit time 30 -limit thread 2` and an exec.CommandContext timeout of 30 s;
  Go only re-encodes the <= 2560 px result (output dims are therefore bounded before encoding). Responses carry an
  explicit `Content-Type: image/jpeg|image/png` and `X-Content-Type-Options: nosniff`. The thumbnail path is
  unchanged; applies EXIF orientation; scales long edge to <= 2560
  (no upscale); JPEG q85, PNG if the image has alpha. Decode order for TIFF (and BMP): Go's decoder first; on a Go
  decode error (e.g. JPEG-compressed or tiled TIFF variants Go rejects) the ImageMagick path with the `tiff:` coder
  takes over; other allow-listed types go straight to ImageMagick. Go-decoded TIFFs: CMYK (image.CMYK) and 16-bit
  (image.RGBA64/Gray16) are converted to 8-bit sRGB by the encoder's color model; Go tests with a CMYK TIFF and a
  16-bit TIFF check a known pixel. Mislabelled files (e.g. application/ogg holding video, application/octet-stream
  MKV/AVI) keep the existing "cannot be displayed" card, now with Download (documented). A process-wide semaphore (2 concurrent conversions, waits
  honor the request context). Caching mirrors `cacheStoredFiles` (static_delivery.go) and the PR #81 rule that a cached
  guarded response must never skip auth for the next account: auth off -> `private, max-age=31536000, immutable`
  when `v` matches the hash; auth on -> `private, no-cache` + ETag (hash + display params), so every reuse
  revalidates through the scoped handler (304 only after the guard passes). Go test for both modes, plus a scoped
  principal outside the subtree getting 404 even with a matching If-None-Match. 415 for non-image types, 404 missing, 422 undecodable (ImageMagick absent).
- Existence probe (shared helper `probeExists(url)`): `GET url` with `Range: bytes=0-0` (the view route is
  GET-only, routes.go l.829, so HEAD would 405; ServeContent answers 206). 2xx -> exists; 401/403/404/410 -> gone;
  anything else/network error -> treat as gone (existing overlay; never worse than today).
- Conversion is only attempted for types browsers may not decode: the /display allow-list (tiff, heic, heif,
  psd, jxl, jp2, bmp, avif). A JPEG/PNG/GIF/WebP <img> error keeps today's error overlay, so a transient network
  error can never pin a normal image to a downscaled copy. WebP is therefore not in the coder map either (every
  supported browser decodes it). Order for AVIF, which is both an animation candidate and convertible: the <img>
  loads first; if it errors (a browser without AVIF support) the item goes to probing and then to 'converted',
  which shows frame 1 as a still with the existing "Converted preview" pill and no animation controls; if it
  loads, the animation path runs. E2E covers the error branch by routing the AVIF /files request to a 415.
  /display requests share the stalled-load watchdog: after 15 s the "Still loading. Download instead" link shows.
- Verdicts are not sticky across items: `mediaState` is reset when the displayed URL changes (navigation, version
  switch) and deliberately kept on close/reopen of the same item (see the state table in 0), matching today's
  single-slot `mediaErrorId` and its comment (navigation.js ~l.1140-1146): navigating away and back retries,
  reopening the same item does not re-arm the spinner. Only the animation verdict cache (static/animated, derived from file bytes
  keyed by hash) persists for the session.
- Client: on raster <img> error -> probeExists: gone -> existing "may have been deleted" overlay
  (media-error.spec stays green); 2xx -> mediaState 'converted', img src becomes the display URL (with versionId
  for historical versions) and a pill "Converted preview" appears (announced once). If the converted preview also
  errors -> fallback card (D) with Download. The pill renders only in 'converted' state, so no flash on normal
  images.
- Zoom in 'converted' state needs the ORIGINAL pixel size, and the DB width/height is often 0 for exactly these
  files. /v1/resource/display therefore returns it in `X-Original-Width`/`X-Original-Height` (from DecodeConfig or
  the identify probe it already runs), and the client loads the converted image with fetch() (same HTTP caching),
  reads those headers, and shows it through a blob URL (`displayedUrl` follows). `nativeZoomPercent`/presets use
  that size, so 100% means original pixels; the zoom readout is "Converted, original 6000x4000". Go test for the
  headers; E2E: a 3000x2000 TIFF converted to <= 2560 px shows 100% as the original size.
- Crop is hidden in 'converted' state (the crop UI needs browser-decodable pixels); Rotate stays visible (it runs
  server-side and works for these formats today).

### D. Video/audio the browser can't play
- Decided only by the element's `error` event (no `canPlayType` shortcut: Chromium answers '' for some types it
  does play, e.g. H.264 .mov). On `error` with code 4 (SRC_NOT_SUPPORTED) or 3 (DECODE) -> probeExists; exists ->
  'unplayable', gone -> existing deleted overlay; code 2 (NETWORK) -> existing overlay. An .mkv Chromium can play
  (VP9/Opus) stays playable since no error fires.
- Mid-playback errors (an `error` after frames were presented) keep the existing error overlay and announce
  "Playback error"; only errors before the first presented frame are treated as 'unplayable'.
- The poster negative cache (fallback=none 404s) applies to video thumbnails too, so an audio-only file labelled
  video/* doesn't re-run ffmpeg per request.
- Browsers that decode TIFF/HEIC natively (Safari) simply show the original; the converted path only runs on an
  <img> error.
- Audio is matched by prefix (`audio/*`, plus application/ogg), so every detector audio type is included: mp3
  audio/mpeg, flac audio/flac, wav audio/wav, aac audio/aac, m4a audio/x-m4a, ogg/opus audio/ogg, midi
  audio/midi (Chromium and Firefox can't play MIDI -> error 4 -> 'unplayable' card; the spec asserts that in
  those engines and, in media-webkit, accepts either the player or the card, never a blank stage).
- MIME types as the upload detector stores them (gabriel-vasile/mimetype, verified by a Go test that uploads each
  fixture): .mkv video/x-matroska, .avi video/x-msvideo, .m4a audio/x-m4a, .heic image/heic, .psd
  image/vnd.adobe.photoshop, APNG image/vnd.mozilla.apng; the allow-lists are keyed on those. Files stored as
  application/octet-stream stay 'unsupported' (unchanged).
- Picture can't decode but audio can (common: HEVC/mpeg4 video with AAC/Opus audio; Chromium plays the sound over
  a black box, no error event): on `loadedmetadata`, kind video with `videoWidth === 0` -> presentation switches to
  the audio card layout (the same <video> element stays mounted as a 3rem-high control bar via a class switch, so
  sound, P and speed keep working). The server poster decides the wording, since server ffmpeg decodes codecs the
  browser can't: the cover is fetched with fetch() (then shown via a blob URL) from
  `/v1/resource/preview?...&fallback=none`, whose 404 body is JSON `{"reason":"no-picture"|"unavailable"}`
  ("unavailable" = ffmpeg missing, timeout or generation error). 200 -> the file has a picture -> 'novideo' note
  "This browser can't show the picture of this <EXT> file. The sound still plays." + Download/Open resource page;
  "no-picture" -> audio-only (e.g. an .m4a labelled video/mp4) -> plain audio card, no warning; "unavailable" ->
  audio card with the neutral note "If this file has a picture, this browser can't show it. The sound plays."
  The card renders immediately with the placeholder and the note appears when the answer arrives; the note's
  arrival is itself announced through `announce()` (token-fenced, so a note for an item already left is dropped).
- Fallback card (no focus move, consistent with existing overlays). It extends the existing "cannot be displayed"
  card (tpl l.257-262). One announcement pattern for the whole card family: the existing card's `role="status"` is
  removed (no existing spec queries the card's role: the lightbox specs that use `[role="status"]` target the
  viewer's live region, e.g. lightbox.spec.ts l.2104, quick-tag-slot-move.spec.ts l.108), and entering any card state (unsupported, unplayable, novideo, converted) calls `announce()`, the
  viewer's always-mounted live region (a status element rendered in the same x-if pass as its text is not
  reliably announced, and keeping both would risk double announcements). E2E asserts the announce() text for
  each state. Card content: poster
  (/v1/resource/preview width 600 for video; cover/placeholder for audio; for images whose conversion failed,
  the same preview endpoint, which shows the generic file placeholder when the server cannot thumbnail the type,
  e.g. HEIC/PSD without ImageMagick; stated, not hidden), heading "Can't play this file here",
  text "This browser can't play <EXT> (<content type>) files.", buttons "Download" (`<a :href="viewUrl" :download="item.name">`, so the
  saved file gets the resource's name, not the hash-based /files name)
  and "Open resource page". Panels and navigation keep working. Server transcoding out of scope.

### E. Video additions
- Controls (shared by animation, video and audio): a "media controls" group in the EXISTING bottom bar
  (templates/partials/lightbox.tpl ~l.403, the `flex-wrap justify-between` row with Versions, zoom, Rotate, Crop and
  Save frame), placed right before Save frame: `<div role="group" aria-label="Animation controls|Video
  controls|Audio controls">` of buttons with the exact neighbouring classes (`bg-black/50 px-3 py-1.5 rounded
  hover:bg-white/20 focus:outline-hidden focus:ring-2 focus:ring-white/50`). Play/Pause, Previous frame and Next
  frame are icon-only (aria-label + title naming the shortcut), only the counter and Speed show text, so the group
  adds about 170 px. Nothing is overlaid on the media, so the media box, `max-h-[90vh]`, native video controls,
  loading pill, gestures and the Save-frame card are untouched. The group is hidden while crop is open. Animation:
  Play/Pause, Previous, Next, counter. Video: Previous, Next, Speed. Audio: Speed. (Video/audio play/pause stays on
  the native controls; P toggles them too.) Play/Pause's label switches between "Play animation" and "Pause
  animation" (no aria-pressed, to avoid double announcements).
- Speed: a button opening a menu (0.25, 0.5, 0.75, 1, 1.25, 1.5, 2) using the zoom popover pattern
  (`role="menu"`, `menuitemradio` + `aria-checked`, focus first item, ArrowUp/Down, Enter, Escape closes the menu
  and returns focus without closing the viewer via `@keydown.escape.stop.prevent`, like the zoom popover);
  `<`/`>` step the rate.
- Frame stepping (`,`/`.`, buttons; pauses first). Spiked end to end (spike/step.html, the reference
  implementation) on frame-numbered clips (luma encodes the frame number) at 24, 25 and 60 fps VP9 and 30 fps
  H.264 with 3 B-frames, in Chromium, Firefox and WebKit: 12 Next steps then 12 Previous steps visited 12
  consecutive distinct frames and returned to the starting frame in all 12 engine x clip runs. The algorithm:
  - Frame identity in Chromium and WebKit: `requestVideoFrameCallback` `mediaTime` (frame PTS; quantized). Each
    seek waits for the rVFC callback with a 150 ms timeout ("no new frame").
  - Previous: seek to `mediaTime - 0.001`; the callback's mediaTime is the previous frame.
  - Next: seek to `mediaTime + d + 0.0005`, where d is the learned frame duration, or 1/24 s before it is known;
    if no new frame is presented, grow the offset (doubling while d is unknown, +1/240 s after) up to 1 s; then
    walk back with Previous-style seeks while the result is still after the start frame; the last one after the
    start is the next frame; a final seek to its `mediaTime + 0.0005` parks currentTime inside it. d = its
    mediaTime minus the start's. Measured cost: ~2 seeks per step (50 seeks per 24 steps), 105 in WebKit at 25
    fps where some callbacks time out.
  - Engines whose mediaTime is not quantized (Firefox; detected once per item by seeking to a non-grid time and
    getting that exact value back): identity is a hash of the frame drawn into a 32x18 canvas (full 8-bit
    channels); Next/Previous seek in 1/240 s increments (awaiting `seeked`) until the hash changes, capped at
    0.5 s. Measured: 4-10 seeks per step. Consecutive visually identical frames are stepped over as one in this
    mode (stated limitation). Without rVFC at all, the hash method is used too.
  - Save frame on video sends the presented `mediaTime` when a step set it, otherwise `currentTime` as today (the
    existing video-frame-capture label assertions are unaffected).
  - First/last frame: no-op, announced "First frame"/"Last frame".
  - Key repeat and bursts: one step runs at a time (each costs 1-10 seeks); presses during a running step add to a
    pending count (capped at 10, held keys included via `event.repeat`), which is consumed one step after another;
    a direction change clears the pending count; navigation or close cancels it. Only the final frame is
    announced. E2E: 5 rapid `.` presses on the 25 fps clip advance exactly 5 frames.
  - Fixtures: the frame-numbered generator (ffmpeg `nullsrc` + `geq=lum=N*3`, 160x90: Firefox rejected a 64x36
    VP9 clip with a decode error in the spike) at 24/25/60 fps VP9, plus the existing H.264 sample-video.mp4 and
    VP9 clip. The E2E reads the frame number back from a pixel, with per-engine tolerance (WebKit converts with
    full range, so it maps luma differently; steps are asserted as strictly monotonic distinct values, not exact
    numbers).
- A `ratechange` listener keeps the store's rate and the menu's checked item in sync with the element (native
  controls can change it, and a src change resets it). Rate: a different item starts at 1 (store rate reset on
  currentIndex change); reopening the same file
  keeps today's `_rememberClosedVideo` behavior, which already restores position and playbackRate. Native controls
  remain.

### Accessibility specifics
- `<audio>` gets `aria-label="Audio: <name>"`.
- Single-key shortcuts (WCAG 2.1.4, "active only on focus"): `handleMediaKeydown` acts only when
  `document.activeElement` is inside the viewer dialog element (an explicit `dialogEl.contains(activeElement)`
  check, not just "the viewer is open"), so the new keys are literally active only while the viewer component
  has focus; never in text inputs or selects (canPanelShortcut). The existing keys (S E T ...) are not changed by
  this feature. Every shortcut duplicates a visible, labelled button, which is also the reliable path for screen
  reader users in browse mode (where NVDA/JAWS may consume letter keys). E2E: with focus moved outside the dialog
  programmatically (e.g. a toast), P does nothing.
- WCAG 2.1.4 "turn off": a new checkbox "Single-key viewer shortcuts" (`name="lightboxSingleKeys"`, default on)
  in the existing header Settings menu (templates/layouts/base.tpl l.67-75, next to Show Hover Previews, using
  the same `x-data x-init="$store.savedSetting.registerEl($root)"`, so it is server-backed in "uiSettings" like
  its neighbours). A helper `singleKeysOn()` in the viewer's x-data reads
  `$store.savedSetting.localSettings.lightboxSingleKeys` exactly like hoverCard.js previewsEnabled() (undefined
  or null means on; boolean or "true"/"false" string). When off, every character-key shortcut of the viewer, old
  and new, does nothing: canPanelShortcut(event) returns false when an event is passed (that covers H E T S U,
  digits, z x c v b r, collection and suggested-tag letters; the Cmd/Ctrl+Z bindings pass no event and keep
  working), the Space binding (tpl l.89) gains `singleKeysOn() &&`, and canMediaShortcut returns false (P , . < >).
  Arrows, Page Up/Down, Enter, F2 and Escape are not character keys and keep working, as do all buttons.
  E2E: turn the setting off from the header menu, open the viewer on a GIF, press T, E, P, `.` and Space: no panel
  opens, the frame and item do not change; the toolbar buttons still work; turn it on again and T opens the panel.
  The shortcut help (docs page and button tooltips) mentions the setting.
- The <audio> element gets an explicit focus-visible outline (`focus-visible:outline-2 outline-white
  outline-offset-2`) so its focus is visible on the dark card in every engine; the hint line uses stone-300 on
  stone-900 (>= 9:1).
- Speed button: `aria-haspopup="menu"`, `aria-expanded`; menu `role="menu"` with `role="menuitemradio"` items and
  `aria-checked` on the current rate; Arrow/Home/End move, Enter/Space select.
- Speed menu closes on outside click (`@click.outside`) and when focus leaves it (focusout to outside), returning
  focus to the Speed button only for Escape/selection; its `@keydown.escape.stop.prevent` stops the event before
  the window-level Escape handler (tpl l.80), the same mechanism the zoom popover uses.
- Audio cover <img> alt "Cover art for <name>"; the music-note placeholder is aria-hidden with the card title as
  the accessible content.
- Reduced-motion fallback to a still image announces "Showing a still image" once.
- Every new button also has a visible tooltip with its shortcut (`title`, e.g. "Pause (P)", "Next frame (.)").
- The lightbox live region is created in `document.body` today (lightbox.js l.37, ariaLiveRegion.js default
  parent) while the dialog is `aria-modal="true"` (tpl l.127); VoiceOver can ignore content outside a modal, so
  on open the region element is moved INTO the dialog element (appendChild moves it; same element, so the
  existing specs that query `[role="status"][aria-live="polite"]` keep working). `close()` hides the dialog
  (x-show) and then announces "Media viewer closed" (navigation.js ~l.807); a region left inside a hidden
  dialog would never speak that, so `close()` moves the region back to `document.body` BEFORE that announce,
  and the next open moves it in again. E2E in media-webkit: while open the region is a descendant of the dialog
  and receives the announcement text; after Escape it is a child of body and holds "Media viewer closed".
- Streaming animations announce their state: "Loading animation" when decoder mode starts and "Animation ready,
  48 frames" (or "paused on frame 1 of 48" under reduced motion) when the count becomes final.
- `aria-keyshortcuts` uses the KeyboardEvent.key values ARIA specifies: "P", ",", ".", "<", ">" (one key per
  button, so no separator ambiguity); the ariaSnapshot pins them.
- Every new button: aria-label (+ aria-keyshortcuts), the toolbar's existing classes and focus-visible ring,
  (focus styling is deliberately identical to the neighbouring toolbar buttons, which also show the ring after a
  mouse click; the <audio> element's focus outline is asserted in media-firefox and media-webkit as well)
  (the toolbar's exact focus classes, `focus:ring-2 focus:ring-white/50` with the transparent-outline rule the
  forced-colors arch test enforces) plus `pointer-coarse:min-h-11 pointer-coarse:min-w-11` so touch targets are 44px while desktop matches the
  toolbar's density (>= 24px, WCAG 2.2 target size).
- Focus: when a media control, a menu or the fallback card is removed while it holds focus (navigation, type change),
  focus moves to the dialog container (the same target the existing panels use on close), never to body.
- The visible frame counter is `<output aria-live="off">`; screen readers get frames via `announce()`:
- Announcements through `announce()`, throttled: frame-step announcements coalesce to the last value 250 ms after
  the last keypress; play/pause/speed/converted/unplayable announced once per user action or state change;
  automatic frame advances during playback are never announced.
- Every state change in this feature (converted, can't play, novideo, paused/playing, frame, rate) is announced
  only through `announce()` (the existing, always-mounted live region), never through a live region rendered with
  the content; E2E asserts the live region's text for each.
- Tab order follows the DOM, which the plan keeps: the media area (`[data-lightbox-media]`, ~tpl l.146; it holds
  the <audio>/<video> controls and the fallback card's Download and Open resource page links) comes BEFORE the
  bottom bar (~l.403, with the media controls group), which comes before the side panels. So from the top bar,
  Tab reaches media, then the toolbar including the media controls, then the open panel.
- Toolbar buttons keep the toolbar's existing bg-black/50 contrast; the pill uses solid bg-stone-900/95 with white/stone-100 text (contrast >= 12:1 regardless of media),
  verified by axe color-contrast on each state.

## Tests (TDD: failing E2E first)
- Codec policy for fixtures: only non-proprietary codecs (VP9, Opus, Vorbis, MP3, FLAC) are relied on, because
  Linux Playwright Chromium builds may lack H.264/AAC; the one existing H.264 fixture keeps its existing specs, and
  any new assertion that touches it is guarded by `canPlayType` with a skip.
- Fixtures (generated by a committed script with ffmpeg/img2webp/Go, each < 60 KB except the 300-frame GIF, under e2e/test-assets):
  4-frame GIF 64x48 (red, green, blue, yellow; 200 ms; infinite loop), 4-frame animated WebP 72x48 (cyan,
  magenta, orange, purple) and APNG 80x48 (white, black, teal, pink): distinct sizes/colors so saved frames never
  hash-collide across formats; static PNG; MP3 with embedded cover + OGG without; a new decodable TIFF (Go's tiff
  decoder, so no ImageMagick needed); MKV with mpeg4 Part 2 video + Opus audio ('novideo' case); AVI (mpeg4 + mp3; Chromium can't demux AVI ->
  error 4 -> 'unplayable'); VP9 webm existing plus frame-numbered 24/25/60 fps VP9 clips (160x90), and the GIF decoder fixtures
  (d.gif disposal 2/3 + offsets + transparency built by a Go generator, t1/t2 ffmpeg-optimized, i.gif interlaced). The existing
  compare-*-undecodable TIFF/HEIC stay for the "conversion fails -> fallback card" test. HEIC/PSD success tests
  are guarded with a skip when ImageMagick is absent. The E2E fixtures do not configure ffmpeg (the server finds it
  on PATH), so a new `e2e/helpers/mediaTools.ts` (`hasFfmpeg()`, `hasImageMagick()` via `which`) guards the
  audio-cover and video-poster assertions with `test.skip(!hasFfmpeg(), ...)`; the card/placeholder paths run
  either way. This machine and the default dev setup have ffmpeg, so these run here.
- All probes/sniffs/decoders start only when the viewer is open (gated on isOpen); closed-viewer-loads-nothing.spec
  is extended with an audio card and an animated GIF in the list.
- E2E split into six spec files to keep each fast and isolate flakes: media-audio, media-animation (decoder mode),
  media-animation-fallback (no-ImageDecoder, pause-only, reduced motion), media-convert-fallback,
  media-video-controls, media-a11y (keyboard-only, focus, ariaSnapshot, axe); plus the opt-in media-engines
  project. The canvas exposes `data-anim-state="pending|playing|paused"` and `data-anim-frame`, so tests wait on
  state instead of time:
  - audio: opens from list; cover + player visible; arrows navigate image<->audio<->video; edit, quick-tag and
    version panels open on audio; spinner clears; Space with audio focused doesn't navigate; P toggles playback.
  - GIF (and WebP, APNG): opens on frame 1 (reduced motion emulated -> paused; normal -> playing); P pauses;
    `.` x3 -> counter "Frame 4 / 4", canvas center pixel yellow; `,` -> blue; Save frame -> new resource; its pixels
    (fetch + decode in page) equal the shown color within +-2 per channel (color management tolerance); name ends "(frame 4)"; saving the same frame again shows
    "Frame already saved".
  - static PNG: no media controls, img visible, no extra full download (only the 64 KB window).
  - no-ImageDecoder path (`addInitScript` deletes window.ImageDecoder, simulating WebKit and plain-http origins):
    GIF, APNG and WebP keep full controls (P, `.` x3, Save frame -> saved pixels equal the shown frame, for each
    format); an animated AVIF (svt-av1 fixture) shows only Play/Pause.
  - reduced motion + sniff failure (route the range request to 500) -> the img shows the frame-1 still (pixel =
    frame 1 color), no /v1/resource/display request is made, and no fallback card appears.
  - stale sniff: open GIF, immediately ArrowRight to a PNG -> no media controls/canvas on the PNG.
  - historical version of an animated GIF animates/controls on that version's file.
  - rotate on an animated GIF: Cancel keeps the file (hash) unchanged and returns focus to the Rotate button.
  - audio cover: MP3 with art shows the cover (img naturalWidth > 0, src has fallback=none); OGG without art shows
    the music-note placeholder; spinner hidden after loadedmetadata.
  - Arrow keys with the <audio> focused do not navigate; PageDown does.
  - TIFF -> img src contains /v1/resource/display, pill visible, zoom 100% uses original dims.
  - deleted image still shows the existing overlay (existing spec) + deleted video does too (new).
  - AVI -> 'unplayable' fallback card with Download (href = view URL) and poster.
  - MKV (mpeg4 + Opus) -> 'novideo' card, the <video> control bar plays (currentTime advances after P).
  - undecodable TIFF (existing fixture) -> conversion 422 (response not cached: `Cache-Control: no-store`) ->
    fallback card with Download.
  - a TIFF over the pixel cap (generated 16000x14000 1-bit, small on disk) -> 422 -> fallback card.
  - resource page: clicking an audio resource's sidebar preview opens the audio card.
  - large GIF (generated ~3 MB, 300 frames) served slowly via page.route: frame 1 appears on the canvas before
    the download completes, and the counter starts at 1 (no restart).
  - revisiting a static PNG sends no second sniff request (session verdict cache).
  - version panel: switching to a historical version of a TIFF uses /display with versionId; audio item shows its
    versions.
  - animated GIF: Rotate and Crop open the "animation will be lost" confirm first; static PNG: no confirm.
  - focus: navigate away while a media control is focused (GIF -> PNG) -> focus lands on the dialog container (no
    focus loss to body); media control bounding boxes >= 44x44 on a touch viewport.
  - video: `>` -> playbackRate 1.25, speed menu keyboard flow (Escape closes menu, viewer stays open);
    on the never-played 25 fps and 24 fps clips each `.` advances the presented frame index (rVFC mediaTime *
    true fps, rounded) by exactly 1, five times in a row, and `,` goes back by exactly 1; `,` at 0 stays 0; `.` at
    the end stays within duration.
  - click on an animated GIF (canvas shown) does not close the viewer; drag-pan and dblclick-zoom work on it and
    the canvas follows the transform.
  - keyboard-only: Tab through the toolbar to the media controls, Play/Pause by Enter, `,`/`.` stepping, Save frame by S,
    speed menu opened by Enter, ArrowDown + Enter picks 1.5x, Escape closes only the menu.
  - focus-visible: each media control/menu button shows a non-transparent box-shadow ring when focused by keyboard
    (computed style assertion), and the Play/Pause label flip is announced once per press.
  - reduced motion toggled mid-session (emulateMedia) pauses a playing GIF.
  - historical GIF version (current version JPEG): Save frame succeeds with versionId.
  - audio-only file labelled video/* (an Opus-only WebM uploaded as video/webm, non-proprietary) -> plain audio
    card, no warning.
  - 60 fps clip: five `.` presses advance exactly five frames.
  - parity fixtures also include a GIF whose first frame is smaller than the logical screen (offset) and one whose
    first frame is fully transparent.
  - parity in the real browser: for the disposal/transparency/interlace fixtures (d.gif, t1.gif, i.gif), every
    frame the in-house decoder shows equals Chromium's ImageDecoder frame exactly (the spike's check, kept as an
    E2E so a browser upgrade cannot silently diverge).
  - Worker: the GIF decoder runs off the main thread (a 720p GIF plays while a long task probe on the main thread
    stays under 50 ms).
  - 'unknown' sniff (a WebP whose RIFF header is truncated/odd, crafted fixture) -> pause-only Play/Pause shown.
  - APNG/WebP parity in the real browser: for the eighth-spike fixtures (sub-rectangles, alpha, both blend modes,
    background disposal), every frame the Worker shows equals Chromium's ImageDecoder frame exactly.
  - Worker lifecycle: navigating away from a GIF terminates its Worker (no further messages; the request log shows
    the fetch aborted), and 20 rapid ArrowRight presses across animated items leave at most one live Worker.
  - opening a PNG and a JPEG triggers no request besides the image itself (request log), and the media element is
    visible immediately (no opacity hold).
  - zoom-pan-layer spec gains an assertion that the canvas box and transform equal the img's after zoom and pan,
    including at the pan clamps (`getContainerRect()`'s `.relative.max-h-[90vh]` box and `constrainPan` still
    measure the img, which the canvas mirrors; dragging past each edge leaves the canvas exactly over the img).
  - geometry: video and GIF items keep exactly the media bounding box they have on master (no layout change), and
    the toolbar at 375 px width has no horizontal overflow, and at 1280 px with the edit panel open the media group
    stays fully visible; zoom-pan-layer and keyboard-focus-fixes specs run
    unchanged and green.
  - non-US layouts: key '<' with code 'IntlBackslash' (German) changes the rate; key '.' with shiftKey true
    (AZERTY) steps; key '>' with ctrlKey+altKey and getModifierState('AltGraph') true changes the rate; key '.' with
    ctrlKey only does nothing (browser shortcut space).
  - network failures (page.route aborting the request): an image, an audio file and a video whose file request
    fails with a network error show the existing "Could not load" overlay (state 'error'), never a blank stage or
    a fallback card; the same for the Worker's fetch of an animated GIF (-> native img path, which then errors
    into the same overlay).
  - auth-on request counts: in the `auth` project (auth enabled, `/files` answers `private, no-cache`), opening an
    animated GIF makes exactly one full-body response for the file (the 64 KB hint stream aside); the post-load
    confirmation of a large static GIF is a 304 revalidation, not a second body (asserted via response status and
    transferred size).
  - video stepping edge cases: `.` at `ended` stays on the last frame (announced "Last frame"); `.` pressed while a
    `<`/`>` rate change is applying still steps exactly one frame; a variable-frame-rate clip (ffmpeg setpts with
    alternating 40/80 ms frame durations, VP9) steps through every frame once (the learned duration is only a
    first guess; every step is verified by mediaTime).
  - focus gate: click on the stage (focus moves to the dialog container, tabindex -1, tpl l.126-128) then P
    toggles; with focus moved outside the dialog programmatically, P does nothing.
  - quick-tag keys unaffected by the restructured `@keydown.window`: with the quick-tag panel open, a letter key
    toggles its tag and a digit selects its slot exactly as before, and with the panel closed they do nothing,
    while P , . < > work in both states.
  - stale announcements: announce() calls made by an item's media flow carry its display token and are dropped once
    another item is displayed; after 10 rapid ArrowRight presses across GIF/audio/TIFF items the live region holds
    only the current item's messages.
  - WebKit native decode: in media-webkit, a TIFF (Safari decodes TIFF natively) opens with no
    /v1/resource/display request.
  - bottom bar density: screenshots of the bar at 1280 px for image, GIF, video and audio items are reviewed
    as a milestone picture, and a fresh design reviewer checks them before the PR.
  - Firefox video stepping: the exact "+1 frame per press" assertion runs in Chromium (default project) and
    WebKit; in media-firefox the same specs assert strictly increasing distinct frames (every frame of the
    frame-numbered fixtures differs, so hash mode cannot merge any).
  - stalled load: a test route that accepts the /files request and never sends a byte (route.fulfill withheld via
    page.route) with the watchdog shortened through a test hook: the spinner stays, and the "Still loading.
    Download instead" link appears, is focusable and is announced; it never appears on a normal load.
  - announcements read naturally: after `.` the live region says "Frame 4 of 4" (counter text uses "/", speech
    uses "of").
  - DOM order and selectors: inside `[data-lightbox-media]` the media img precedes the audio cover, the frame-card
    thumbnail and the pill, so `getMediaElement()`'s querySelector can never pick the wrong img; and
    `getContainerRect()`'s `.relative.max-h-[90vh]` selector (zoom.js l.334) matches exactly one element in every
    state (image, GIF decoder, pause-only, converted, audio card, fallback card, novideo), because the new cards
    never use that class pair (asserted per state).
  - accessibility tree: for an animation in decoder mode, ariaSnapshot shows exactly one image (the img with its
    alt; the canvas is aria-hidden).
  - axe runs with the same configuration as the existing lightbox axe specs; the caption rules report media
    without tracks as "incomplete" (needs review), which is expected for user files; the spec asserts zero
    violations, not zero incompletes.
  - a rate change made through the native controls updates the menu's aria-checked but does NOT call announce()
    (the native control announces itself), so there is no double announcement.
  - the dialog container is focusable (tabindex -1) and receives focus when a focused media control is removed.
  - speed menu inside the viewer's x-trap: Tab out of the open menu closes it and focus lands on the next
    control in the trap (not the page); Shift+Tab likewise; with the edit and quick-tag panels open, Tab order
    is media (audio/video controls, fallback links) -> toolbar (incl. media controls) -> panel.
  - announce(): rapid frame step then mode change -> the live region's last message is the mode change.
  - an MRQL CustomMRQLResult card linking an audio resource opens the audio card.
  - accessibility-tree snapshots (Playwright ariaSnapshot) of the media controls, speed menu, audio card and fallback card
    pin roles, names and states.
  - pause-only mode: with ImageDecoder deleted, pausing an animated AVIF keeps the visible pixels unchanged over
    1 s (img hidden, canvas still); reduced motion opens it still with no frame of motion (img opacity 0 until the
    still is drawn).
  - axe color-contrast on the audio card both with cover art and with the placeholder.
  - forced colors (emulated `forcedColors: 'active'`): media control buttons, the speed menu and the pill remain
    visible with system colors (screenshot + non-transparent border/outline assertion).
  - no autoplay: opening an audio item and a video leaves both paused (`paused === true` after 1 s).
  - every new CSS transition carries `motion-reduce:transition-none` (asserted by computed transition-duration 0s
    under emulated reduced motion for the canvas, pill and menu).
  - axe on: audio card, animation controls, speed menu open, fallback card, converted pill.
- Vitest (vite.config.mjs `test.include` is `src/**/*.test.ts`, so every new test file is a `.test.ts` under
  src/; the guard test reads templates/ by path from there): sniffAnimated for WebP/AVIF (animated/static/unknown, truncated header); gifDecoder.test.ts (see B:
  browser-reference frame hashes for d/t1/t2/i/big fixtures, chunked feeding, truncation, malformed block,
  LZW data containing 0x2C and 0x3B bytes, snapshot rewind equals sequential decode); a guard test that scans
  `src/components/**` and `templates/**` for raw `startsWith('image/'|'video/'|'audio/')` and `^(image|video)`
  media filters outside the dispatcher (allow-list for non-viewer uses).
- Go: /v1/resource/display (TIFF -> JPEG dims <= 2560, scoped principal outside subtree 404, non-image 415, cache
  headers), frame endpoint with GIF source + `frameIndex`, versionId of another resource rejected, scoped principal with a
  versionId outside the subtree 404, missing frameIndex for image 400, frameIndex on video 400, PDF source rejected, audio cover
  extraction + negative cache (skip without ffmpeg).
  preview `fallback=none` -> 404 (no ETag) for a coverless audio file, a request carrying a stale If-None-Match
  still gets the 404, unchanged redirect without the flag.
  The 404 body: `{"reason":"no-picture"}` for a coverless audio file (ffmpeg present), `{"reason":"unavailable"}`
  with ffmpeg removed from PATH (test sets an empty PATH via the configured ffmpeg path) and on a generation
  timeout (a fake ffmpeg that sleeps), `Content-Type: application/json`, `Cache-Control: no-store`; the negative
  cache answers the second request without running ffmpeg (counted through the fake ffmpeg's invocation log), and
  expires after the TTL (clock injected).
- Cross-engine: two new opt-in projects in playwright.config.ts, `media-firefox` and `media-webkit` (`use:
  devices['Desktop Firefox']` / `devices['Desktop Safari']`, `testMatch` = the media specs, enabled by
  PW_MEDIA_ENGINES=1; unlike the existing single-spec `engines` project, which launches the engines itself, these
  run the normal fixture-based specs with the same per-worker ephemeral server fixtures as the default project) run the
  animation/audio/video-stepping specs in Firefox and WebKit (both installed locally), exercising real
  ImageDecoder for AVIF (Firefox), the Worker demuxers with full controls for GIF/APNG/WebP and the pause-only
  AVIF path (WebKit), hash-mode video stepping (Firefox), and native audio playback. In CI they run in
  .github/workflows/engines.yml as a second job, `media-engines`, triggered on pull requests touching
  src/components/lightbox/**, templates/partials/lightbox.tpl, e2e/tests/lightbox/media-*.spec.ts or the
  playwright config (plus the weekly schedule), installing firefox and webkit with `--with-deps`. The default
  Chromium project already runs on ubuntu in ci.yml, so every stepping and decoder spec also runs on Linux
  Chromium on each PR (the macOS spikes are therefore re-checked on Linux by CI before merge).
- Go: a fake `magick` shim (a test script placed first on PATH that records its argv/stdin and writes a fixed PNG)
  proves the full /display pipeline for HEIC and PSD (coder, limits, stdin, pixel probe, re-encode, headers)
  on machines without ImageMagick, in two variants: IM7 (`magick`, `magick identify`) and IM6 (`convert`,
  `identify`), matching decodeWithImageMagick's detection order.
- Go: ImageMagick argument construction is unit-tested (explicit coder per allowed type, refusal of others,
  limits present, `<coder>:-[0]` input) without ImageMagick; a second test runs the real binary when present
  (skips otherwise) on a 2-page TIFF to prove `[0]` on stdin selects the first page.
- Real ImageMagick in CI: the Go test job in .github/workflows/ci.yml already apt-installs ffmpeg (l.25-26); it
  also installs `imagemagick libheif1` so the ImageMagick-tagged Go tests run against the real binary on every
  PR (Ubuntu's IM6: `convert`/`identify`, the second detection branch). Each format test checks
  `identify -list format` first and skips only a format the installed build lacks (e.g. JXL), never silently the
  whole suite. Locally (no ImageMagick on macOS here) the same tests run once in a throwaway Docker container
  (golang image + apt imagemagick libheif1 libwebp) for IM7 coverage: HEIC, PSD, AVIF, JXL conversion via
  /display; the explicit-coder refusal of an MVG/SVG payload disguised as image/tiff.
- HEIC/PSD conversion needs ImageMagick (absent on this dev machine): their success tests skip without it and the
  PR states it; TIFF (Go decoder) and the undecodable fixtures always run.
- Final verification includes Postgres api tests and the opt-in media-engines project, not just SQLite + Chromium.
- Runs: existing lightbox specs first (video-frame-capture, zoom-pan-layer, media-error, version-panel), then
  `go test --tags 'json1 fts5' ./...`, Postgres api tests, full E2E (browser + CLI), `npm run build`, OpenAPI
  regeneration/validate, css-scan-test, internal/arch tests.

## Verification of criteria
1. E2E per format + screenshots of each stage state.
2. Deterministic GIF pause/step/save E2E with pixel equality; video step/speed E2E.
3. Existing lightbox suite green; panels on audio; mediaKind dispatcher means one place per decision; visual review.
4. Keyboard-only E2E for all new controls, aria/role checks, reduced-motion E2E, axe on every new state.

## Wiring
- `/v1/resource/display` added to routes_openapi with metadata (read capability; not a system path) and to the
  MCP catalog classification (server/mcpserver/catalog.go, as an image response; catalog_test.go enforces it);
  OpenAPI regenerated.
- contracts/resource_interfaces.go l.72 (SaveVideoFrameAsResource) gains frameIndex/versionId; its mocks and the
  MCP catalog/OpenAPI drift tests for the frame endpoint are updated.
- `SaveVideoFrameQuery.Time` (models/query_models/resource_query.go l.145) loses `openapi:"required"`, gains
  `FrameIndex` and `VersionId`; the routes_openapi.go l.1896 description is rewritten and states that frameIndex
  only names the result (the server does not verify it against the animation).
- Docs surfaces enumerated (there is no dedicated lightbox page; the viewer is documented in two places):
  docs-site/docs/user-guide/managing-resources.md (formats, conversion, fallbacks, limitations incl. HEIC/PSD
  needing ImageMagick), the docs-site API reference for /v1/resource/display and the frame endpoint, docs-site/docs/user-guide/navigation.md (where the viewer's shortcuts are documented; it gains P , . < > and the
  audio/animation/fallback behavior, including that an audio resource's sidebar preview now opens the viewer), OpenAPI, MCP catalog.
- No animation endpoints: GIF decoding is client-side; the only new route is /display.
- No new npm dependencies.


## Docs
- docs-site/docs/user-guide/navigation.md (shortcuts P , . < >, the audio Space/P rule, the new "Single-key
  viewer shortcuts" setting in the header Settings menu) and
  docs-site/docs/user-guide/managing-resources.md (formats, conversion, fallbacks, limitations); OpenAPI for
  /v1/resource/display and the frame endpoint's `frameIndex`/`versionId` fields.
- This plan is committed as docs/plans/2026-12-17-lightbox-media-compat.md (then
  `./docs/plans/generate-index.sh`), its items ticked as they land and a review section added at the end, per
  agents.md.

## Delivery
- Risk control for the hand-written decoders: every demuxer failure (exception, guard trip, timeout of 5 s for
  the first frame) degrades to the native img with pause-only controls, i.e. today's display plus a Pause button,
  never a broken stage; a session circuit breaker turns decoder mode off for the rest of the session after two
  consecutive items fail in the Worker, so a systematic problem (a browser change, an unexpected deployment
  constraint) degrades every GIF to today's native display instead of failing item by item (E2E with a Worker
  stubbed to throw: the third GIF opens natively with Play/Pause and no spinner delay); a vitest fuzz suite mutates every GIF/APNG/WebP
  fixture (2000 seeded random byte flips, truncations and chunk-length corruptions per fixture) and asserts the
  parsers either return frames or report an error within 200 ms each, never throw uncaught, never loop, and never
  allocate past the guards; the browser parity E2E pins pixel equality against the engine's own decoder so a
  browser upgrade or a decoder change cannot silently diverge.
- Merge gates, in order: (1) the dispatcher commit lands with every existing vitest and lightbox E2E green before
  any feature code; (2) the Worker path is wired into the viewer only after the decoder fuzz suite and the
  three-engine parity E2E are green; (3) /display ships only after its Go tests pass against the real
  ImageMagick in CI (pixel cap, memory limits, coder allow-list).
- Drift guards run in every stage, not only at the end: internal/arch tests, OpenAPI generate+validate, the MCP
  catalog test, the generation-prompt drift guard, css-scan-test.
- One PR, built in staged commits (dispatcher refactor with existing tests green -> `@keydown.window` restructure
  alone, with the quick-tag specs run before and after it -> audio -> conversion/fallbacks -> animation -> video
  controls -> docs), each commit leaving the suite green and each independently revertable (later stages only
  add branches to the dispatcher). The PR body calls out the two intended behavior changes (audio sidebar preview
  opens the viewer; audio list cards show embedded cover art).
- Bottom bar: the media group is one `flex` unit with `whitespace-nowrap` inside the existing `flex-wrap` row, so
  when the bar wraps (it already wraps today at narrow widths and with a side panel open) the group moves as a
  whole to the next row and never splits; the bar is in normal flow (tpl l.402: "in flow, does not cover
  media"), so a wrapped bar takes one more row from the stage exactly as today's wrap does. E2E at 1280 px with
  the edit panel open and at 375 px: the bar's and the media's bounding boxes do not intersect for image, GIF,
  video and audio items. Screenshots at 1280
  px with and without the edit panel are part of the milestone review.

## Out of scope / limitations
- Follow-ups recorded in the PR body (not done here): harden the EXISTING thumbnail-path `decodeWithImageMagick`
  (l.532: no coder allow-list, no -limit flags; pre-existing, unchanged by this PR, while the new /display path
  has both).
- Server transcoding of unplayable video/audio; PDFs in the lightbox; waveforms; playlist auto-advance; frame
  stepping/Save frame for animated AVIF on browsers without ImageDecoder (WebKit/Safari, plain-http origins):
  pause-only there. GIF, APNG and WebP have full controls everywhere.
- Silent video: a playable video track with an audio codec the browser can't decode plays without sound and
  fires no error, so it cannot be detected client-side (no change from today).
- The shared-page lightbox (templates/shared/base.tpl `#shared-lightbox`, a separate minimal viewer for share
  links) is unchanged: it keeps today's image-only behavior. Only the main app viewer is in scope.
- Remappable single-key shortcuts (turning them off is in scope, see Accessibility).
- Audio/animated items on cards whose category hides the preview image are not collected (same as images today).

## Implementation notes

All stages shipped as staged commits on feat/lightbox-media-compat (dispatcher, key gating and setting, audio, conversion and fallbacks, animation decoding, animation controls, video stepping and speed, E2E, docs). The plan has no checklist items to tick. Where the code differs from the text above, the code is the reference:

- The video counter shows the paused time (`0:01.040`) in every engine, not only in Firefox's picture-hash mode. It is hidden while the video plays. An animation's counter is "Frame 4 / 48".
- Play/Pause is in the bottom bar's media group for video and audio too, not only for animations. The plan left video and audio play/pause to the native controls.
- Animated AVIF reads the whole file and gives it to `ImageDecoder` as bytes. The plan streamed `response.body`; Firefox returned a broken frame that way, and the worker retries a broken frame once with a fresh decoder.
- The Speed button and its menu items have no `aria-keyshortcuts`. The other media buttons have one each (P, `,`, `.`).
- The converted preview is fetched with `fetch()` and shown from a `blob:` URL, so the image's `src` is a blob URL, not the `/v1/resource/display` URL. Original-size zoom reads `X-Original-Width` and `X-Original-Height`.
- The 5 s first-frame timeout, the circuit breaker after two consecutive Worker failures, the 64 MB, 16 megapixel and 5000-frame guards, and the 15 s stalled-load link are as planned.
- `/v1/resource/preview?fallback=none` answers a JSON `reason` (`no-picture` or `unavailable`), and a video that has no video stream shares the in-memory miss cache with audio (24 h and 10 min). The plan only described this for audio.
- The WebKit stepper needed two fixes the spike did not show (no `requestVideoFrameCallback` for a seek inside the frame on screen, and a 1 ms undershoot snapping back onto the same frame). They are in `videoStep.js` with unit tests.
- The Save frame button takes the touch minimum size (`pointer-coarse`), and the speed menu and converted pill have a transparent border so forced colors keeps their edge. Neither was in the plan.
- `e2e/tests/lightbox/media-error.spec.ts:68` ("a failed media load shows the error without the loading spinner") fails in WebKit on master as well. It is not caused by this branch.
- Docs: `navigation.md` (shortcuts, setting), `managing-resources.md` (new "Viewer Media Formats and Controls" section), `api/resources.md` (preview `Fallback`, `/v1/resource/display`, frame endpoint `frameIndex` and `versionId`), `features/thumbnail-generation.md` (audio cover art). `openapi.yaml` was regenerated in the stages that changed the routes and matches the generator output.
- An APNG is stored as `image/vnd.mozilla.apng` and is treated like a PNG everywhere except the viewer's animation detection: it is in `models.RasterImageContentTypes` (so it is inline-safe in `storedfile`, croppable and rotatable on the server) and in `hash_worker.HashableContentTypes`, and `cropPanel.js` offers Crop and Rotate for it, with the same "keeps only the first frame" confirmation as an animated GIF (this supersedes the earlier "APNG has no Rotate/Crop" line in the crop/rotate section). Without this, a newly uploaded APNG was served with `Content-Security-Policy: sandbox` and got no similarity hash. A rotated or cropped APNG is re-sniffed and stored as a still `image/png`. Existing APNGs stored as `image/png` are not migrated: they open as stills, as before.
- The upload path finds an APNG's `acTL` by walking chunk headers up to the first `IDAT` (bounded at 16 MB of scanned bytes) instead of reading a flat 64 KB prefix, so an `acTL` behind a large `iCCP` profile is found, like on the `AddLocalResource` path.
- The audio cover goes through the same global bound as video thumbnails: `VideoThumbnailGenerationLock` is built with `VideoThumbnailConcurrency` (default 4) slots, and `TestAudioCover_GlobalConcurrencyBoundHolds` pins it. A local file is read in place (copied to a temp file only on a non-local file system), ffmpeg's stdout is capped at 64 MB, and the cover's header must report at most 40 megapixels before it is decoded; an overflow is "unavailable" (10 minute cache), not "no cover". `cappedBuffer` now also overrides `ReadFrom`, because `io.Copy` used the embedded `bytes.Buffer`'s and skipped the cap, which also left the ImageMagick output cap in `runMagick` unenforced.
- An audio cover that fails with a transient error shows the placeholder for 30 s; a timer then drops the entry so the card re-renders and asks again (`Date.now()` is not reactive). A retry fetch that succeeds lifts the placeholder at once, at most twice per cover per viewer session so a cover that fetches but cannot render does not remount forever. Closing the viewer cancels the timers.
- `decodeFirstFrame` decodes one GIF frame (`image.Decode` plus the header's logical screen size) instead of `gif.DecodeAll`.
- A historical version's display source still uses the raw `version.Location`: there is no clean-location helper for versions and every other version reader (`version_api_handlers`, thumbnails, fork) uses the raw value too.
- A detached still `Image` drops its `src` on teardown, and a frame callback that timed out is cancelled with `cancelVideoFrameCallback` when the engine has it.
- The Go TIFF/BMP decode is bounded in bytes, not pixels: `displayMaxGoDecodedBytes` (128 MB) against pixels times the color model's bytes per pixel from `DecodeConfig` (RGBA 4, RGBA64 8, Gray16 2). One conversion also holds the file (up to 200 MB) and the scaled copy, so it peaks near file + 2 x the budget, times the 2 slots. A source over the budget is not refused (that replaced the 100 MP "limit for this format" 422): it falls through to ImageMagick, which runs with `-limit memory` and is still held to the 200 MP cap.
- Under normal motion the viewer's `<img>` renders while the 64 KB verdict read is pending (`animImgEarly`), so a still WebP/GIF/AVIF is on screen without waiting for it; an animated one plays natively until the decoder's first frame replaces it, at the cost of a second download of the file (the element's, then the Worker's). Under reduced motion the `<img>` is still withheld until the verdict, which is what keeps "opens paused" true. A GIF left undecided by the window starts its confirming read as soon as the early `<img>` has loaded.
- `isZoomable()` is false for an image in the `unplayable` or `error` state, so the fallback card's poster has no zoom readout, preset, double-click or wheel zoom.
- `createVideoStepper().step()` never rejects (an engine failure is a result with `failed: true`), and `_videoStepPump` resets `running` and `videoStepBusy` in a `finally`, so a throwing step cannot wedge later presses.
- A one-frame animated file (a GIF with NETSCAPE2.0, an animated WebP with one frame) loads its early `<img>` before the Worker reports the final count. `_animBeStatic` then keeps that loaded `<img>` and marks the media ready instead of re-arming the spinner; it re-arms only when the element will load again (held under reduced motion, or switching from the frame-1 blob back to the URL).
- Reduced motion never lets the plain `<img>` play a file that may animate. A failed 64 KB verdict read, or a failed confirming read of a GIF the window could not decide, takes the pause-only path and shows a drawn still of frame 1 (Play/Pause remains, since the file may animate). If that still cannot be fetched either, the plain `<img>` reports the failure as before. Turning reduced motion on while the decoder is still opening (`animPhase` `starting`) is remembered, so the first frame opens paused and the early `<img>` is withdrawn.
- `ProbeMedia` and `ProbeVideoDuration` pass the same `-protocol_whitelist file,crypto` to ffprobe as the ffmpeg calls do.
- `POST /v1/resources/frame`: `time` is ignored for an animated image, even when it is not a number. A video still answers 400 for a non-numeric `time` (`FrameSource.TimeInvalid`).
