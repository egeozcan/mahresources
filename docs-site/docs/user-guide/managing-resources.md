---
sidebar_position: 2
---

# Managing Resources

Resources are files of any type: images, documents, videos, or anything else you want to store and organize.

![Resource detail view](/img/resource-detail-view.png)

## Uploading Resources

### File Upload

![Create resource upload form](/img/upload-form.png)

1. Navigate to **Resources** in the top menu
2. Click the **Create** button
3. Use the file picker to select one or more files
4. Fill in optional metadata:
   - **Name** - Display name (defaults to filename if left empty)
   - **Description** - Text description of the resource. Type `@` to mention and link to notes, groups, or tags (see [Mentions](../features/mentions.md))
   - **Tags** - Labels for organization
   - **Groups** - Associate with groups
   - **Notes** - Link to existing notes
   - **Owner** - The group that owns this resource
   - **Resource Category** - Classify the resource type
   - **Series** - Group related resources into a series
   - **Storage** - Which filesystem to save the file to. Shown only when alternative file systems are configured (`-alt-fs`)
   - **Meta** - Custom key-value metadata
5. Click **Save** to upload

You can upload multiple files at once by selecting them in the file picker.

### Bulk Uploads

A small selection is posted as one request, exactly as it always was. A large one is not: above `upload_widget_file_threshold` files (10 by default) or `upload_widget_size_threshold` bytes (1 GiB by default), the page sends one request per file, `upload_concurrency` at a time (3 by default). A line under the file picker tells you before you click **Save** that the selection has crossed the threshold. See [Runtime Settings](../configuration/runtime-settings.md#bulk-resource-uploads) to change the three values.

While the batch runs, a progress panel replaces the form:

- Progress is aggregated over **bytes**, not files, so one large file among many small ones does not sit at zero and then jump
- Only files that are in flight or have failed get a row of their own; completed files collapse to a count
- **Cancel** stops the batch, leaving the files already uploaded in place
- **Retry failed** re-sends the failures that are worth re-sending. A 409 duplicate, a file the browser refused on size, and any other deterministic 4xx are excluded, because the same bytes would fail the same way; a duplicate's row links to the resource it collided with instead

`max_upload_size` bounds one request, so under this widget it becomes a per-file limit rather than a limit on the batch. Each file is checked against it in the browser before anything is sent.

When every file succeeds, a single-file upload opens that resource and a batch opens the owning group, or the resource list when no owner was chosen. A batch that partially failed stays on the page so you can retry.

### URL Import

Import resources directly from web URLs:

1. Navigate to **Resources** > **Create**
2. Instead of using the file picker, paste a URL into the **URL** field
3. Optionally check **Download in background** for large files
4. Fill in metadata as desired
5. Click **Save**

The URL field accepts multiple URLs (one per line) for batch imports.

### Background Downloads

For large files or slow connections, enable **Download in background**:

- **Save** starts the download and keeps you on the form: the **Jobs panel** opens on the new download, and the form says how many downloads started and lists any URL the server refused with its reason. The URL field is cleared and the other fields are kept for the next download. **Show in the Jobs panel** opens the panel on them again
- You can navigate away; the download carries on
- Progress is tracked in the **Jobs panel**, opened from the header: a bar with the amount downloaded, the speed, the time left and a speed graph
- When the download finishes, **View created resource** in the Jobs panel or the [Job Center](#job-center) opens the new resource
- Failed downloads remain in the [Job Center](#job-center) after restart and can be retried when the Job advertises Retry

### Paste Upload

Paste images or files from the clipboard to create resources:

1. Copy an image or file to the clipboard (e.g., screenshot, copied image from a webpage)
2. Navigate to a group or note detail page, or a list view filtered by a single owner
3. Press **Ctrl+V** / **Cmd+V** -- a modal appears showing a preview of the pasted content
4. Set optional fields: tags, resource category, series
5. Click **Upload**

The paste upload modal supports:

- **Batch uploads** -- paste multiple items and upload them together
- **Duplicate detection** -- if a resource you can see already holds the same content, the modal shows its ID
- **Context awareness** -- when pasting on a group or note detail page, or a list view filtered by a single owner, the uploaded resource is associated with that entity automatically
- **Auto-close** -- the modal closes and the page refreshes after a successful upload

Pasted text is uploaded too: rich text becomes an `.html` resource and plain text a `.txt` resource, each named after the moment it was pasted and previewed in the modal as a text snippet rather than a thumbnail.

### Drag and Drop Upload

Drop files or folders onto a page that accepts a paste (a group or note detail page, or a list view filtered by a single owner) to open the same upload modal. While files are dragged over the page, an overlay names the target. Dropping on any other page leaves the browser's own handling untouched, and a drop while an upload is running is refused with a notice.

Dropped files behave exactly like pasted ones. Dropped folders add two things when the target is a group:

- **Keep folder structure** -- on by default. Each dropped folder becomes a new group inside the current group, and subfolders become groups inside their parent folder's group. Every file is uploaded into the group of the folder it came from. Clear the checkbox to upload every file straight into the current group.
- **Group category** -- optional category applied to every group the upload creates.

The modal lists each file under its folder path and states how many groups the upload will create. Groups are created when you click **Upload**, so cancelling creates nothing.

Rules that are easy to trip over:

- A dropped folder always creates new groups. A group with the same name already in the target is never reused.
- Inside a dropped folder, names starting with `.`, `Thumbs.db` and `desktop.ini` are skipped. A folder that is empty, or holds only skipped names, creates no group.
- If a group cannot be created, the files that belong to it fail with the reason shown, and **Retry** reuses the groups that were already created instead of making duplicates.
- A group stays in place even if every file uploaded into it fails.
- On a note detail page, folders are always flattened.
- Thumbnails are generated for the first 60 images of a drop. The rest show a file icon.

## Viewing Resources

### Resource List

Resources display as cards. Each card shows:

- Thumbnail preview (click to open in lightbox)
- Resource name (click for detail page)
- File size, owner, category with avatar
- Expandable description
- Tags with inline edit button
- Checkbox for bulk selection

### Resource Detail Page

![Resource detail page with tags, groups, and metadata](/img/resource-detail.png)

Click a resource name to view its detail page, showing:

**Main Content**
- Full description
- Metadata panel (name, original name, dimensions, timestamps) with collapsible technical details (ID, hash, location, storage location)
- Related notes
- Related groups
- Series siblings (if the resource belongs to a series)
- Similar resources (when the [hash worker](/features/image-similarity) is running)

**Sidebar**
- File size
- Preview thumbnail
- Tags (with inline editing)
- Image operations (for image files)
- Custom metadata

### Previewing Files

Click a resource thumbnail to open images in the lightbox, view PDFs in the browser, or download other file types. The lightbox supports arrow-key navigation across all visible resources.

### Viewer Media Formats and Controls

The lightbox opens images, SVG, video and audio. It chooses what to show from the resource's content type. Keys for the controls below are in [Keyboard Shortcuts](./navigation.md#lightbox).

#### Audio

An audio resource (`audio/*`, or `application/ogg`) opens a card with the embedded cover art, the file name, the owner group and the browser's own audio player. A file with no embedded picture shows a music note. The cover is extracted with FFmpeg, so without FFmpeg every audio file shows the note. The bottom bar has Play/Pause and a speed menu, and the info, version and tag panels work as for an image. The detail page's sidebar preview of an audio resource opens the viewer, and audio cards in lists show the cover art as their preview. See [Thumbnail Generation](../features/thumbnail-generation.md#audio-cover-art).

#### Animated images

GIF, APNG and animated WebP open playing, in every browser, and on plain `http://` addresses as well as `https://`. The viewer decodes the frames itself in a Web Worker. The bottom bar then has:

- **Play/Pause** (P). Pausing keeps the frame on screen.
- **Previous frame** and **Next frame** (`,` and `.`). The counter reads "Frame 4 / 48", or "Frame 4 / …" while the frame count is still being read. Once all frames are read, a looping animation wraps from the last frame to the first. A non-looping one stops at its ends.
- **Save frame** (S), which saves the frame on screen as a new PNG resource named after the image and the frame number, for example `Spinner (frame 3)`. It inherits the source's owner, tags, resource category and groups, as a saved video frame does. Saving identical pixels twice links to the first copy. When a historical version is shown, the frame is taken from that version. See [Save Video Frame](../api/resources.md#save-video-frame) for the request.

Delays of 10 ms or less play as 100 ms, as Chrome and Firefox do. Rotate and Crop keep only the first frame of an animation, so the viewer pauses it and asks for confirmation first.

Animated AVIF gets the same controls only where the browser has the `ImageDecoder` API, which needs a secure context (`https://` or `localhost`) and is missing in Safari. The viewer reads the whole file before showing the controls. Elsewhere an AVIF animation keeps the browser's own playback, with Play/Pause only.

The viewer falls back to the browser's own playback, with Play/Pause only, when it cannot decode the file itself. Pause then swaps in a still of the first frame (the button tooltip says "Shows the first frame"), and Previous frame, Next frame and Save frame are not shown. This happens when:

- the file is over 64 MB, its canvas is over 16 megapixels or it has over 5000 frames;
- no first frame arrives within 5 seconds, or the decoder fails;
- a WebP file has EXIF or orientation metadata, or an AVIF file has rotation or mirror properties;
- a GIF has a first frame over 64 KB and no looping marker before it, and turns out to be animated (the viewer can only tell after the file has loaded);
- the decoder has failed on two items in a row, after which it stays off until the page is reloaded.

With the operating system's reduced-motion setting on, a decoded animation opens paused on frame 1 and announces "Animation paused on frame 1 of N", and a fallback animation opens as a still image. Turning the setting on while an animation plays pauses it. Video and audio are not affected.

#### Images the browser cannot decode

When a browser cannot decode a TIFF, BMP, HEIC, HEIF, PSD, JPEG XL, JPEG 2000 or AVIF file, the viewer asks the server for a converted copy (`GET /v1/resource/display`) and shows it with a "Converted preview" label. The copy is a JPEG, or a PNG when the image has transparency, with its longer edge at most 2560 px. Zoom percentages still refer to the original file's pixel size, and Crop is hidden because the pixels shown are not the file's.

TIFF and BMP are decoded by the server itself, with ImageMagick as a fallback. HEIC, HEIF, PSD, JPEG XL, JPEG 2000 and AVIF need ImageMagick installed on the server (auto-detected as `magick` or `convert`). Without it, or when the file is over 200 MB or 200 megapixels, or cannot be decoded, the viewer shows the fallback card below. Browsers that decode the format themselves, for example Safari for TIFF, show the original with no conversion. JPEG, PNG, GIF, WebP and SVG are never converted. The limits, headers and status codes are in [Get Converted Image for Display](../api/resources.md#get-converted-image-for-display).

#### Video and audio the browser cannot play

When the browser cannot play a video or audio file (common for AVI, MIDI and many MKV files), or an image cannot be converted, the viewer shows a card with the file's poster, a heading ("Can't play this file here" or "Can't show this image here"), the file type, a **Download** link and an **Open resource page** link. The poster comes from the server's thumbnail, so it needs FFmpeg for video. If a video's picture cannot be decoded but its sound can, the viewer shows the audio card for it, with a note, and the sound plays.

If a file is still loading after 15 seconds, a "Still loading. Download instead" link appears under the spinner. The viewer keeps loading in the background.

#### Video playback controls

The bottom bar has Play/Pause, **Previous frame** and **Next frame** (`,` and `.`) and a **speed** menu. Stepping pauses the video, and the counter then shows the paused position, for example `0:01.040`. Holding a step key queues up to 10 steps. The speed menu offers 0.25x, 0.5x, 0.75x, 1x, 1.25x, 1.5x and 2x, also on audio. The `<` and `>` keys move one entry down or up the same list. **Save frame** works after a step on the frame shown.

In Chrome-based browsers and Safari, stepping uses the timestamp of the frame on screen. Firefox does not report them, so it steps by comparing a small picture of the frame after each seek. Two identical consecutive frames then count as one step.

#### Known limitations

- A video with an audio codec the browser cannot decode plays without sound and shows no error.
- The viewer does not transcode media. A file the browser cannot play is offered for download.
- Previous frame, Next frame and Save frame are not available for animated AVIF without `ImageDecoder`, or for the fallback cases listed above.
- The gallery on a shared page uses a separate, simpler viewer that shows images only.

### Lightbox Tag Editing

Press **T** to open the Edit Tags panel in the lightbox. This panel lets you add/remove tags quickly using two methods:

**Tag Search**: Type in the search field at the top (press **0** to focus it) to find and add tags by name.

**Quick Slots**: The 3x3 grid below provides instant keyboard-driven tag toggling:

- **Tabs**: Four customizable tabs (QUICK 1-4) and a RECENT tab. Switch with **Z/X/C/V/B** keys. A QUICK tab can be renamed with the **Rename** button above its slots.
- **Assigning tags**: Click an empty slot, then search for a tag to assign it. Slots can hold one or multiple tags.
- **Toggling**: Press **1-9** (matching the numpad layout: 7-8-9 top row, 4-5-6 middle, 1-2-3 bottom) to toggle the tags in that slot on/off for the current resource.

**Color indicators** show each slot's state:
- **Green**: All tags in the slot are on the resource (click/press to remove)
- **Amber**: Some tags are on the resource (click/press to add the missing ones)
- **Gray**: No tags from the slot are on the resource (click/press to add all)

#### Tag Collections

A slot holding more than one tag is a collection. It shows a badge with a stack icon and its tag count, so you can tell it from a single-tag slot before you open it.

**Naming a collection**: Open the slot editor with the **+** on the slot and type in its **Name** field. The slot then shows the name instead of its tags, and the open collection shows the name above its tags. Clear the field to show the tags again.

**Opening a collection**: Click it, or press its number key (**1-9**) once. It opens under its own row. The tab bar and the other slots stay where they are and stay usable.

While a collection is open:
- **Add all**: press its number key again, or **Enter**, or click **Add all N**. This adds every tag the image is missing and closes the collection. When the image already has every tag, the button reads **Remove all N** and removes them instead.
- **Single tags**: press **A**, **S**, **D**, **F**, **G**, **H**, **J**, **K**, **L** for the first nine tags in order, or click a tag. Each press adds the tag, or removes it if the image has it. The collection stays open, so you can pick several. A tag on the image shows a check mark.
- **Another slot**: pressing another slot's number key closes the collection and acts on that slot.
- **H** picks a tag, so it does not open the version history until the collection closes.

**Closing a collection**: Press **Escape** or **0**, click the collection again, click **close**, switch tabs (**Z**, **X**, **C**, **V**, **B**), or click outside the panel. Moving to another image closes it too.

:::tip Keyboard shortcuts summary
| Key | Action |
|-----|--------|
| **T** | Toggle Edit Tags panel |
| **1-9** | Toggle a single-tag slot, or open a collection. Pressed again on an open collection: add all |
| **A-L** | Toggle one tag of the open collection |
| **Enter** | Add all tags of the open collection |
| **0** | Focus tag search (or close the open collection) |
| **Z/X/C/V** | Switch to QUICK 1-4 (closes the open collection) |
| **B** | Switch to RECENT tab (closes the open collection) |
| **Escape** | Close the open collection, or close lightbox |
| **Browser Back** | Close lightbox and stay on the page |
| **Browser Forward** | Reopen the lightbox on the image it was closed on |
:::

## Editing Resources

### Edit Page

1. Click **Edit** on any resource detail page
2. Modify fields as needed:
   - Name
   - Description
   - Tags
   - Groups
   - Notes
   - Owner
   - Resource Category
   - Series
   - Custom metadata
3. Click **Save** to apply changes

Note: You cannot replace the file itself when editing. To update a file, upload a new version and use the versioning system.

### Inline Name Editing

On the resource detail page, click the resource name in the header to edit it directly. Changes save automatically when you click away or press Enter.

### Tag Management

Manage tags directly from the resource detail page:
1. Click the **+** button in the Tags section
2. Search for and select tags
3. Tags are added immediately

To remove a tag, click the **x** on the tag label.

## Image Operations

Image resources have their operations in the sidebar under **Image Actions**. Clicking **Image Actions…** opens a dialog with **Recalculate Dimensions**, **Rotate 90°**, and **Crop…**; **Crop…** opens the crop dialog from there.

### Rotate

Rotate an image by a specified number of degrees. The UI provides a **Rotate 90°** button; the API accepts any integer angle:

1. Navigate to the image resource
2. In the sidebar, click **Image Actions…**
3. Click **Rotate 90°**

Rotation creates a new version with the rotated content and clears cached thumbnails.

### Crop

Crop an image to a rectangular region. Cropping is available for raster image files.

1. Navigate to the image resource
2. In the sidebar, click **Image Actions…**, then **Crop…**, to open the crop dialog
3. Under **Save as**, choose **New version** (the default) or **New resource**
4. Drag on the image to select the crop area, or type exact pixel values for **X**, **Y**, **Width**, and **Height**
5. Optionally pick an **Aspect ratio** (Free, 1:1, 16:9, 4:3, or Original) and add a **Comment**
6. Click the button in the dialog footer to apply

The crop is also available from the image viewer (lightbox) through its **Crop image** button, with the same **Save as** choice.

#### Save as new version

The default. The cropped image replaces the resource's current content as a new version and cached thumbnails are cleared. The **Comment** is stored on that version.

#### Save as new resource

The source resource is left completely untouched -- no new version, no dimension change, no thumbnail invalidation. The crop is saved as a separate resource that inherits the source's owner, groups, tags, and resource category, is named `<source name> (cropped)`, and records where it came from in its description along with the **Comment**. The crop dialog stays open with a link to the new resource, so several regions can be lifted out of one image in a row.

Identical content is deduplicated: cropping the exact same rectangle twice reports the resource that already holds it instead of creating a duplicate. The check covers what you can see, so a group-limited user is not told about a match outside their own group subtree.

Either way, JPEG and PNG images keep their format; GIF, WebP, BMP, and TIFF are re-encoded as PNG, and GIF animation is dropped. HEIC and AVIF images are decoded through the ImageMagick fallback (which must be installed) and re-encoded as PNG.

SVG and ICO files cannot be cropped -- re-upload them as PNG or JPEG first.

### Recalculate Dimensions

If image dimensions appear incorrect:

1. Navigate to the image resource
2. In the sidebar, click **Image Actions…**
3. Click **Recalculate Dimensions**

This re-reads the image file and updates the stored width/height values.

## Video Operations

Video resources have a trim operation in the sidebar under **Video Actions**. Clicking **Video Actions…** opens a dialog with the trimmer. Trimming requires FFmpeg.

### Trim Video

Cut a video down to a single time range.

1. Navigate to the video resource
2. In the sidebar, click **Video Actions…**
3. Watch the preview, and either drag the range slider handles to set the start and end or type exact **Start (s)** and **End (s)** values. Moving a handle moves the preview to the frame it would cut from
4. Alternatively, play or scrub the preview and press **Set Start** and **Set End** to mark the range off the playhead wherever it happens to be. **Preview Range** plays just the marked range, stopping where the trim will stop. The preview's own controls are there for scrubbing freely
5. Optionally add a **Comment**
6. Click **Trim Video**

Trimming creates a new version containing only the selected range and clears cached thumbnails. The output is always re-encoded as MP4 (H.264 video, AAC audio), regardless of the source format. Time values accept plain seconds, `MM:SS`, or `HH:MM:SS`.

Closing the dialog without trimming keeps whatever you had dialled in, so you can step away and come back to the same range.

:::note
The range slider needs to know how long the video is. The server probes it with `ffprobe` when the file is on a local filesystem; where it cannot — a network or alternative storage location, or no `ffprobe` on the host — the preview element in the dialog supplies the duration instead, so the slider appears either way. Only the *duration* needs the probe; the times are sent as text and are used exactly as typed.
:::

## Finding Similar Resources

Perceptual hashing finds visually similar images. On any image resource's detail page, the **Similar Resources** section shows matches as thumbnail cards sorted by similarity. Click **Merge Others To This** to combine duplicates into one resource.

This requires the background hash worker (enabled by default).

## Deleting Resources

### Single Resource

1. Navigate to the resource detail page
2. Click the **Delete** button in the header
3. Confirm the deletion

### Bulk Deletion

1. In the resource list, select multiple resources using checkboxes
2. Click the **Delete Selected** button in the bulk editor
3. Confirm the deletion

:::warning

Deleted files are backed up to the `/deleted/` directory before the database record is removed. Files are only physically deleted from primary storage if no other Resources or versions reference the same hash. The backup naming format is `{hash}__{id}__{ownerId}___{basename}`.

:::

## Resource Metadata

### Automatic Metadata

Automatically captured on upload:

- **Original Name** - The filename at upload
- **Original Location** - Source URL for imports
- **Content Type** - MIME type
- **File Size** - Size in bytes
- **Hash** - Content hash for deduplication
- **Dimensions** - Width/height for images
- **Created/Updated** - Timestamps

### Custom Metadata

Add custom key-value pairs using the **Meta Data** section:

1. In the create/edit form, find the **Meta Data** section
2. Enter a key name
3. Enter a value (supports text, numbers, JSON)
4. Click **+** to add more fields
5. Save the resource

Custom metadata is searchable and can be used in filters.

### Free-Form Metadata Fields

The metadata editor renders dynamic key-value input rows. Each row has a key name field and a value field. Values are automatically coerced to typed JSON values:

| Input | Stored As |
|-------|-----------|
| `true` / `false` | Boolean |
| `null` | Null |
| `42`, `3.14` | Number |
| `2026-03-05` | Date string |
| `{"key": "val"}` | JSON object |
| anything else | String |

Existing keys from other entities of the same type appear as autocomplete suggestions in the key name field, helping maintain consistent naming across resources.

## Thumbnails

Thumbnails are generated automatically for supported file types:

| File Type | Requirements |
|-----------|--------------|
| Images | Built-in (HEIC/AVIF require ImageMagick) |
| Audio | Embedded cover art; requires FFmpeg |
| SVGs | Built-in (oksvg rasterizer) |
| Videos | Requires FFmpeg |
| Office documents | Requires LibreOffice |

Thumbnails are generated on demand when first requested and cached in the database. For video files, the background thumbnail worker can pre-generate thumbnails.

### Custom Thumbnails

You can replace the auto-generated thumbnail of any resource with your own image. The **Custom Thumbnail** section appears in the sidebar next to the preview, and opens a dialog:

- **Upload Image** -- pick an image file (PNG, JPEG, WebP, or GIF) to use as the thumbnail
- **Paste** -- with the dialog open, paste an image from the clipboard to upload it as the thumbnail. A paste anywhere else on the page is not accepted
- **Regenerate from Source** -- clear the custom and cached thumbnails so the next view regenerates from the original file

Uploading a custom thumbnail does not create a new version -- it only changes the stored preview. The image is resized so its longest edge is at most 1920px and stored as JPEG. For the full pipeline details, see [Thumbnail Generation](../features/thumbnail-generation.md).

## Job Center

Open the **Jobs** panel in the header, press **Cmd/Ctrl+Shift+D**, or visit
`/jobs` for the full Job Center. The panel is a drawer on the right that
groups active and scheduled work, then work needing attention (collapsed until
you open its heading), then recently finished work that needs nothing more
(**Finished, no attention needed**: succeeded and cancelled Jobs, since failed
ones are under **Needs attention**). A scheduled Job says when it
starts on the Job Center card, and in the panel and on its page also how long
that is from now. Only running work shows a moving progress bar; a Job that is
waiting, paused or stopped shows only what it reported. A running
Job shows its progress bar, speed, time left, any figures it reports and a graph
of its speed; see [Progress, metrics and graphs](../features/job-system.md#progress-metrics-and-graphs). The Job Center lists every Job you can see: downloads, exports,
imports, Resource Reduction, maintenance, and plugin work.

The Job Center is a list page like Notes or Resources. It shows the Jobs you
have not dismissed, newest first, 50 per page, with **Previous** and **Next**
at the bottom. Its pages have no numbers, so a page does not shift while new
Jobs arrive. The list updates in place as Jobs change, without a reload. If the
server's database is restored from a backup or replaced while a page is open,
the Job Center and a Job's page reload themselves, and the Jobs panel on any
other page stops with a **Reload page** button, so you can save your work first.

The **Show** links in the sidebar select **Needs attention** (blocked, failed,
or interrupted), **Active** (scheduled, queued, running, or paused),
**Finished** (succeeded, failed, cancelled, or interrupted), and **Pinned by
me**. A failed or interrupted Job is both Finished and Needs attention. Each count is how many Jobs the list shows with that link selected,
under your other filters. Select an active link again to clear it. The **Filter** form narrows
the list by text, state, Kind, currently available command, origin, owner,
actor, and acceptance time. **Origin** lists where a Job came from: `api` (a
page or an API request), `cli`, `plugin`, `schedule` and `admin`. Times are in
your browser's time zone, and an
**Accepted before** time includes the whole minute it names. **Dismissed** starts
at **Not dismissed**; choose **Any** to include dismissed Jobs, or **Dismissed**
to see only those Jobs. The address always names this choice: opening `/jobs`
without it adds `dismissed=false`, so a copied Job Center address lists the same
Jobs through the API and the CLI, which include dismissed Jobs unless asked not
to. Dismissal does not delete Job history. **Saved searches** keep a filter for reuse.

Below the filters, **Summary of these jobs** reads the figures of the Jobs the
filters select, accepted in the last day, 7, 30 or 90 days: how many there are,
how many succeeded of those finished, how many failed, the median and 95th
percentile of the time they waited and ran, and their failures by class. It is
read only when you open it. **Export a summary** queues a CSV or JSON export of
the same filter for a range of whole days longer than 90 days, and links the
export's Job, whose page offers the file once it is ready. **Mine** is exported
as your account's own Jobs; a filter an export cannot take (the partially
completed state, **Has been**, **Has not been**, a deleted account as owner) is
named instead of the form. An account that cannot write is not offered the
export.

Each card's **Details** lists when the Job was accepted, started and finished,
and the fields of its summary, such as a download's host. Open a Job to see its
progress, when it ran and how long, its timeline, outputs, and related Jobs, each named with how it is related (such as **Retry of**), its
state and when it was accepted; see [The Job page](../features/job-system.md#the-job-page).
Use only the controls displayed on that Job; available commands are checked again when
submitted. Selecting several Jobs offers only commands they all advertise for
bulk use, with a separate result for each Job, named by its title and linked to
its page. A summary such as "Pinned 3 of 3 selected jobs." is shown on the page
and announced, and names the Jobs the command was not done for. Cancel and
Retry work on several Jobs at once: Cancel asks first and says how many Jobs it
stops, in the Kind's own words when every selected Job is of one Kind, and each
Job of a bulk Retry is checked as a Retry of that Job alone would be. A deferred
download's **Download now** is offered for one Job at a time.

A succeeded Job always shows complete progress, including a download whose
size the remote server never reported. Under each bar one line gives the amount,
then the speed and time left while the Job runs or its average speed once it
has ended. A blocked Job's row in the **Jobs** panel says why it is blocked. When a Job created a Resource, Note, or
Group, open it from the **Jobs** panel, the Job Center list, or the Job detail
page. A download shows **View created resource**; a plugin action shows a typed
entity link such as **View resource**. A finished export shows **Download
exported archive**, and the file saves under a name with its date, the end of
the Job's id and its extension. Older plugin Jobs with only a result
summary show **View result** for the entity; their Job detail page also shows
**View JSON result** for the stored summary.

A Retry creates a linked successor. In the Jobs panel, Retry stays on the page
you are on and offers **Open the new job**; the retried failure leaves **Needs
attention**. Dismiss hides a finished Job from your view: in the panel the
notice offers **Undo**, and a dismissed Job's page reads **Dismissed by you**
and offers **Undismiss**. **Dismiss finished** asks first, saying how many Jobs
it dismisses. **Forget saved input** removes the input a Job saved for Retry,
Continue and Repeat and cannot be undone, so it asks for confirmation. A pin keeps Job metadata and its event history from
ordinary retention, while linked Jobs and output artifacts keep their own
retention rules. Pinned Jobs show **Pinned by you** in the list, detail page,
and Jobs panel; **Unpin** removes your pin. Administrators can see Jobs across
accounts; their Jobs panel lists **My jobs** until they choose **Everyone's**,
and remembers the choice. Other accounts see only work allowed by current scope.

Old `/downloads` links redirect to `/jobs` with recognized filters translated,
listing downloads scheduled for later as well as immediate ones. A status
filter lists every state the old page showed under that status: `pending`
includes scheduled work, `paused` includes blocked work, and `failed` includes
interrupted work. A bare date in `CreatedAfter` or `CreatedBefore` names the whole
day in the server's time zone, as a date does on the Job Center, so a range from
one day to the same day lists that day's downloads.
Legacy `/v1/downloads` API routes remain available during the compatibility
window. Download history retention remains configurable on `/admin/settings`;
see [Job System](../features/job-system.md#retention) for canonical Job and
replay retention.
