# Upright previews of photos with an EXIF orientation

A phone stores a portrait photo as a landscape JPEG plus an EXIF orientation tag. The browser turns the original, but `GET /v1/resource/preview` decoded the pixels and ignored the tag, so cards, albums, hover cards and lightbox placeholders showed the photo on its side.

## Success criteria

- For orientation 2 to 8 the preview is upright and has the upright shape, for a request with a width, a height, both or neither. A version preview and an uploaded custom thumbnail are upright too.
- A preview cached before the fix is replaced on the next request the server gets for it, also where the wrong and the right picture have the same size (squares, 2, 3 and 4, and requests that name both axes). The 0x0 row of a custom thumbnail survives.
- A cached preview is served with one indexed lookup, without opening the file. Nothing runs over all resources at startup.
- `Resource.Width` and `Resource.Height` stay the raw pixel size.
- A missing or broken EXIF block changes nothing. A HEIC or AVIF, which only ImageMagick decodes, is not turned.

## Decisions

- [x] **A preview row records the orientation it was made with (`previews.orientation`).** Rows from before the fix, or from an import, have none. Such a row is checked once against the file's header: with orientation 1 it is kept and marked, otherwise it is deleted and made again. Deleting every preview at the upgrade would make every deployment decode every picture again, and the file's orientation cannot be found in SQL.
- [x] **The lookup asks for both shapes.** The row's own orientation says which shape is right, so nothing has to be stored on the resource, where each writer of a new file would have to reset it. `previews` has no index that starts with `resource_id`; both shapes are found through `idx_preview_lookup`.
- [x] **The preview ETag goes from `v2` to `v3`, and the version preview's gets a `v2`.** The cheap 304 path compares only sizes and row ids, so an old tag would have confirmed a sideways picture.
- [x] **The preview URLs stay.** A browser that already holds a sideways preview keeps it until its `max-age` (30 days; one year for version previews) ends or the page is loaded without the cache. A new `v=` in every template, script and plugin would make every browser load every preview again.
- [x] **Only JPEG and TIFF are read for a tag.** Go and ImageMagick both return their pixels as stored. libheif turns a HEIC itself, so turning by the tag could turn it twice.
- [x] **The tag is read without goexif.** `application_context`'s reader used it for the converted display copy. It follows every tag directory, so a crafted file whose directories name each other keeps it busy for ever, and a preview request must not run into that. The reader now looks at the first directory only.
- [x] **Rotate and crop turn the picture upright first.** The new file has no tag. Without this, *Rotate 90°* on an orientation-6 photo gave the picture the user already saw, and the crop dialog, which measures in the browser's upright pixels, cut the wrong part.

## Verification

- [x] Go tests with written EXIF for orientation 1 to 8, stale rows, custom thumbnail, cached hit without the file, version preview, rotate and crop. Those for a turned picture fail without the change.
- [x] All of `application_context`, `models`, `groupio`, `internal/arch`, `server/api_handlers`, `server/openapi` and `server/mcpserver`, and the image tests of `server/api_tests`, on SQLite.
- [x] A database filled by the old server and opened with the new one: orientation 6 (3:4, square and TIFF) and 3 come back upright, the previews of orientation 1 keep their rows. The resource list, the detail page and the crop dialog in Chromium.
- [ ] Not run: Postgres, the browser E2E suite, a real HEIC.

## Review

A legacy preview costs one read of the file's header (a TIFF is read whole) and one small write, once for each size. Resources with unknown dimensions still miss the cache on every request that names one axis or none, as before.
