---
sidebar_position: 15
title: Thumbnail Generation
---

# Thumbnail Generation

Thumbnails are generated on demand and cached in the database. The system handles images (including SVG, HEIC, AVIF), videos (via FFmpeg), and office documents (via LibreOffice) through a multi-strategy pipeline.

## Thumbnail Pipeline

When a thumbnail is requested for a Resource:

1. **Lock** -- Acquires a per-Resource lock to prevent duplicate generation
2. **Dimension capping** -- Requested width and height are each capped at 600px. When you request only one axis, the other is derived from the resource's aspect ratio and is not capped
3. **Null thumbnail check** -- Looks for a canonical full-size preview (stored at width=0, height=0). If one exists it becomes the resize source for every size and the automatic pipeline is bypassed. This is how an uploaded custom thumbnail takes precedence (see [Custom Thumbnails](#custom-thumbnails)); it also drives the target-dimension calculation from the resource's aspect ratio.
4. **Cache check** -- Looks for an existing thumbnail at the exact target dimensions and returns it if present
5. **Generate** -- Creates the thumbnail based on content type. Images and SVGs always decode from the original file; videos and office documents extract or render a full-size frame once and cache it as their own null thumbnail (width=0, height=0) so later sizes resize from it without re-running FFmpeg or LibreOffice
6. **Resize** -- Scales to the requested dimensions using Lanczos filtering
7. **Store** -- Saves as JPEG in the database (Preview table)

## Image Thumbnails

Content types with native Go decoders: `image/jpeg`, `image/png`, `image/gif`, `image/webp`, `image/bmp`, `image/tiff`. This list is not an allowlist -- any `image/*` type is attempted, and formats the Go decoders reject fall back to ImageMagick (see below).

The image is decoded, resized, and encoded as JPEG with adaptive quality:

| Max Dimension | JPEG Quality |
|--------------|-------------|
| 100px | 70 |
| 200px | 75 |
| 400px | 80 |
| > 400px | 85 |

### EXIF orientation

A camera or phone often stores a photo as the sensor saw it, plus an EXIF orientation tag that says how to turn it. The preview of a JPEG or TIFF is made upright, as a browser shows the original, and its size is computed from the upright shape. The resource's `Width` and `Height` stay the stored pixel size, so a portrait photo can be listed as 4000 × 3000. The orientation of HEIC and AVIF is left to ImageMagick. An orientation tag in a PNG or WebP is not read.

Each stored preview records the orientation it was made with. A preview without that record (made by an older version, or imported) is checked against the file the first time it is requested: it is kept if the file needs no turn, and made again if it does. A custom thumbnail is never replaced. A browser that cached a preview from an older version may show that copy for up to 30 days (a version preview for up to a year) unless the page is reloaded without the cache.

When the native Go decoders cannot handle an `image/*` file (HEIC, AVIF, and other formats), the system falls back to ImageMagick, re-encoding the decoded frame as PNG before resizing. ImageMagick is auto-detected on `PATH` (`magick` or `convert`); there is no configuration flag for its location. If it is not installed, these formats cannot be thumbnailed.

## SVG Thumbnails

Content type: `image/svg+xml`

1. The SVG is read and preprocessed (percentage-based width/height attributes are removed to prevent rendering issues)
2. Parsed with `oksvg` and rasterized with `rasterx`
3. Rendered at the SVG's viewBox dimensions (default 800x600 if no viewBox is defined, capped at 2000px)
4. Drawn onto a white background
5. Resized and encoded as JPEG

## Audio Cover Art

Content types: `audio/*` and `application/ogg`

The thumbnail is the picture embedded in the file (for example the cover in an MP3's ID3 tag). FFmpeg copies it out once and the result is cached as the resource's null thumbnail (width=0, height=0), like a video frame, so later sizes resize from it. The same per-Resource lock, `-video-thumb-timeout` and `-video-thumb-lock-timeout` apply as for videos.

A file with no embedded picture gets no preview, so list pages show the generic placeholder and the lightbox shows a music note. That outcome is remembered only in memory, for 24 hours; an FFmpeg that is missing, times out or fails is remembered for 10 minutes. Nothing is written to the database for it, so after a restart a coverless file costs one more FFmpeg run on its next preview. `GET /v1/resource/preview` accepts `fallback=none` to get a `404` instead of the placeholder redirect.

## Video Thumbnails

Content types: `video/*`

| Flag | Env Variable | Default | Description |
|------|-------------|---------|-------------|
| `-ffmpeg-path` | `FFMPEG_PATH` | auto-detect | Path to FFmpeg binary |

FFmpeg extracts a single frame using a three-tier fallback strategy:

1. **Direct file path** -- Fast seeking with `-ss` flag (local filesystems only). Tries at 1 second, then falls back to 0 seconds.
2. **Stdin piping** -- Streams the file to FFmpeg via stdin (for non-local filesystems or if direct access failed). Tries at 1 and 0 seconds. Analyzes FFmpeg error output for seek-related failures.
3. **Temp file** -- Copies the file to a temporary location for formats that require seeking (e.g., MOV files with moov atom at end).

FFmpeg parameters: `-vframes 1 -vf scale=640:-1 -c:v mjpeg -q:v 3`

### Null Thumbnail Pattern

The full-size extracted frame is stored as a "null thumbnail" (width=0, height=0). Subsequent requests at any size resize from this cached frame without re-running FFmpeg.

### Video Thumbnail Configuration

| Flag | Env Variable | Default | Description |
|------|-------------|---------|-------------|
| `-video-thumb-timeout` | `VIDEO_THUMB_TIMEOUT` | `30s` | Timeout per FFmpeg extraction |
| `-video-thumb-lock-timeout` | `VIDEO_THUMB_LOCK_TIMEOUT` | `60s` | Timeout waiting for per-Resource lock |
| `-video-thumb-concurrency` | `VIDEO_THUMB_CONCURRENCY` | `4` | Max concurrent video thumbnail jobs |

## Office Document Thumbnails

Supported content types:
- Microsoft OpenXML: `.docx`, `.xlsx`, `.pptx`
- OpenDocument: `.odt`, `.ods`, `.odp`
- Legacy Microsoft: `.doc`, `.xls`, `.ppt`

Process:
1. Locate LibreOffice (configured path, or auto-detect `soffice`/`libreoffice` in PATH)
2. Copy the file to a temporary directory
3. Run LibreOffice headless: `--convert-to png`
4. Decode the generated PNG, resize, and encode as JPEG

Per-Resource lock with a fixed 30-second timeout. Unlike the video thumbnail lock (`-video-thumb-lock-timeout`), this timeout is hardcoded and has no configuration flag.

### LibreOffice Configuration

| Flag | Env Variable | Default | Description |
|------|-------------|---------|-------------|
| `-libreoffice-path` | `LIBREOFFICE_PATH` | auto-detect | Path to LibreOffice binary |

On macOS, LibreOffice is typically at `/Applications/LibreOffice.app/Contents/MacOS/soffice`.

## Background Thumbnail Worker

A background worker pre-generates thumbnails for video Resources so they are available without waiting for the first request.

| Flag | Env Variable | Default | Description |
|------|-------------|---------|-------------|
| `-thumb-worker-count` | `THUMB_WORKER_COUNT` | `2` | Concurrent thumbnail workers |
| `-thumb-worker-disabled` | `THUMB_WORKER_DISABLED=1` | `false` | Disable the thumbnail worker |
| `-thumb-batch-size` | `THUMB_BATCH_SIZE` | `10` | Videos per backfill cycle |
| `-thumb-poll-interval` | `THUMB_POLL_INTERVAL` | `1m` | Time between backfill cycles |
| `-thumb-backfill` | `THUMB_BACKFILL=1` | `false` | Backfill thumbnails for existing videos |

The worker operates in two modes:
- **Queue-based** -- Newly uploaded videos are queued for immediate thumbnail generation
- **Backfill** -- When enabled, scans for existing videos without thumbnails and processes them in batches. After an initial scan following server startup, it repeats on the `-thumb-poll-interval` schedule for the life of the process.

The worker creates null thumbnails (width=0, height=0) so any size can be derived from the cached frame.

## Custom Thumbnails

In addition to the automatic pipeline, you can upload your own image to use as the thumbnail for any resource. A custom thumbnail overrides the generated one.

From the resource detail page, the **Custom Thumbnail** button in the sidebar opens a dialog that lets you:

- **Upload Image** -- choose an image file; the file picker accepts PNG, JPEG, WebP, and GIF
- **Paste** -- paste an image from the clipboard while the dialog is open. The paste is deliberately not page-wide: the dialog owns it, so an image pasted anywhere else on the page is not silently turned into a thumbnail
- **Regenerate from Source** -- clear the stored thumbnails so the next request regenerates them automatically

### How a custom thumbnail is stored

The uploaded image is decoded, resized so its longest edge is at most 1920px, and turned upright by its EXIF orientation, and re-encoded as JPEG at quality 85. It is stored as a canonical null thumbnail (width=0, height=0), replacing any existing previews for that resource.

Because the custom image is stored as the null thumbnail, every later request at any size is derived from it -- the automatic pipeline (FFmpeg, LibreOffice, or decoding the original image) is bypassed entirely. This is how a custom thumbnail takes precedence for images, videos, and office documents alike.

The upload body is bounded by the per-upload size limit:

| Flag | Env Variable | Default | Description |
|------|-------------|---------|-------------|
| `-max-upload-size` | `MAX_UPLOAD_SIZE` | `2 GB` | Maximum per-upload body size in bytes for resource and version uploads. Runtime-editable at `/admin/settings` |

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/v1/resource/preview?id={resourceId}` | Fetch the thumbnail (optional `width` and `height`) |
| `POST` | `/v1/resource/preview?id={resourceId}` | Upload a custom thumbnail (multipart form field `thumbnail`) |
| `DELETE` | `/v1/resource/preview?id={resourceId}` | Clear stored thumbnails so the next request regenerates from source |
| `POST` | `/v1/resource/preview/clear?id={resourceId}` | Alias of the DELETE above, for form clients that cannot issue DELETE |

`GET /v1/resource/preview` serves a stored preview only when its content type is a raster image type (`image/jpeg`, `image/png`, `image/gif`, `image/webp`, `image/bmp`, `image/tiff`, `image/heic`, `image/heif`, or `image/avif`). It sends the `Content-Type` header as that base media type, with any parameters removed, and an `ETag` of the form `"v3-<hash>-<width>-<height>-<previewVersion>"`. When the stored preview is not a raster image, or no thumbnail can be produced, the endpoint answers `307` with a redirect to `/public/placeholders/file.jpg`, sends no `ETag`, and sets `Cache-Control: no-cache`, so a client does not cache the placeholder as the preview. Previews the application generates are always JPEG; a non-raster preview can only come from an older import.

Uploading a custom thumbnail does not create a new resource version -- it only changes the stored preview.

The reverse does not hold: a custom thumbnail is cleared whenever the resource's file changes, that is by a new version upload, a version restore, or an in-place rotate, crop, or trim. Re-upload it afterwards.

## Resource Version Thumbnails

`GET /v1/resource/version/preview?versionId=N&height=64&v=HASH` renders a JPEG from a Resource Version's stored image. Width and height are optional and capped at 600; an omitted axis is derived from the image. The version's content type determines eligibility, including images whose recorded dimensions are zero. SVG rendering and the existing ImageMagick fallback are supported.

These previews persist nothing: they create no database Preview rows and ignore a Resource's custom thumbnail. Requests for versions of the same Resource serialize image decoding. The endpoint uses the same authorization scope as the version file endpoint.

Include the version's hash as `v` for a content-addressed URL. Successful responses carry `Cache-Control: max-age=31536000, immutable` and an ETag containing the hash and requested dimensions. Conditional requests can return 304. Non-images and undecodable images redirect to the file placeholder with `Cache-Control: no-cache`.

Per-version video frames are not generated. Version panels use video icons; the viewer plays the version's file directly.

## Troubleshooting

### Video thumbnails not generating

1. Verify FFmpeg is installed: `ffmpeg -version`
2. Set the path explicitly if not in PATH: `-ffmpeg-path=/usr/bin/ffmpeg`
3. Check logs for FFmpeg error output
4. Some video formats require the moov atom at the start of the file; the temp file fallback handles this automatically

### Office document thumbnails not generating

1. Verify LibreOffice is installed: `libreoffice --version` or `soffice --version`
2. Set the path explicitly: `-libreoffice-path=/usr/bin/soffice`
3. Check that the temp directory is writable
4. LibreOffice headless conversion may fail on certain complex documents

### Thumbnails appear but are wrong size

The pipeline caps each requested axis at 600px, so requesting more returns 600px on that axis. When you request only one axis, the other is derived from the aspect ratio and is not capped, so an extreme aspect ratio can exceed 600px on that side. The cache stores exact dimensions, so different sizes are generated and cached independently.
