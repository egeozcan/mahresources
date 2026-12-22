---
sidebar_position: 2
---

# Resources API

A resource is a file -- image, document, video, or anything else -- stored with metadata, tags, and relationships to other entities.

## List Resources

Retrieve a paginated list of resources with optional filtering.

```
GET /v1/resources
```

### Query Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `page` | integer | Page number (default: 1) |
| `Name` | string | Filter by name (partial match) |
| `NamePrefix` | string | Filter by literal, case-sensitive name prefix (URL-encoded, e.g., `NamePrefix=%2Fphotos%2F`; SQL wildcards `%` and `_` are matched literally). Backed by a prefix index on UTF-8 SQLite and UTF-8 PostgreSQL; UTF-16 SQLite and non-UTF-8 PostgreSQL databases fall back to exact substring matching |
| `ExactName` | string | Filter by whole name, case-insensitively |
| `Description` | string | Filter by description (partial match) |
| `ContentType` | string | Filter by MIME type (partial match, e.g., `image/jpeg`) |
| `ContentTypes` | string[] | Filter by MIME type (exact match, repeatable) |
| `OwnerId` | integer | Filter by owner group ID |
| `IncludeSubgroups` | boolean | Widen `OwnerId` to the owner group and all of its descendants |
| `Groups` | integer[] | Filter by associated group IDs |
| `Tags` | integer[] | Filter by tag IDs |
| `Notes` | integer[] | Filter by associated note IDs |
| `Ids` | integer[] | Filter by specific resource IDs |
| `CreatedBefore` | string | Filter by creation date (ISO 8601) |
| `CreatedAfter` | string | Filter by creation date (ISO 8601) |
| `UpdatedBefore` | string | Filter by last-updated date (ISO 8601) |
| `UpdatedAfter` | string | Filter by last-updated date (ISO 8601) |
| `OriginalName` | string | Filter by original filename |
| `OriginalLocation` | string | Filter by original file path/URL |
| `Hash` | string | Filter by file hash |
| `ShowWithoutOwner` | boolean | Only show resources without an owner |
| `ShowWithSimilar` | boolean | Only show resources with similar images |
| `ShowDhashZero` | boolean | Only show resources whose perceptual DHash is zero |
| `Untagged` | boolean | Only show resources with no tags |
| `MinWidth` | integer | Minimum image width in pixels |
| `MaxWidth` | integer | Maximum image width in pixels |
| `MinHeight` | integer | Minimum image height in pixels |
| `MaxHeight` | integer | Maximum image height in pixels |
| `ResourceCategoryId` | integer | Filter by resource category ID |
| `SeriesId` | integer | Filter by series ID |
| `MetaQuery` | string[] | Filter by metadata conditions (`key:value` or `key:OP:value`) |
| `MRQL` | string | Filter with an [MRQL](/features/mrql) expression (type `resource` is implied) |
| `MaxResults` | integer | Limit the number of results returned |
| `SortBy` | string[] | Sort order |

### Example

```bash
# List all resources
curl http://localhost:8181/v1/resources

# Filter by literal case-sensitive name prefix
curl "http://localhost:8181/v1/resources?NamePrefix=%2Fphotos%2F"

# Filter by content type
curl "http://localhost:8181/v1/resources?ContentType=image/jpeg"

# Filter by owner group
curl "http://localhost:8181/v1/resources?OwnerId=5"

# Filter by tags (multiple)
curl "http://localhost:8181/v1/resources?Tags=1&Tags=2"

# Filter images by dimensions
curl "http://localhost:8181/v1/resources?MinWidth=1920&MinHeight=1080"
```

### Response

```json
[
  {
    "ID": 1,
    "Name": "photo.jpg",
    "Description": "A sample photo",
    "ContentType": "image/jpeg",
    "Hash": "abc123...",
    "FileSize": 1024000,
    "Width": 1920,
    "Height": 1080,
    "OriginalName": "IMG_0001.jpg",
    "OriginalLocation": "/Users/photos/IMG_0001.jpg",
    "OwnerId": 5,
    "CreatedAt": "2024-01-15T10:30:00Z",
    "UpdatedAt": "2024-01-15T10:30:00Z",
    "Tags": [...],
    "Owner": {...},
    "resourceCategory": {...},
    "series": {...}
  }
]
```

## Get Single Resource

Retrieve details for a specific resource.

```
GET /v1/resource?id={id}
```

### Example

```bash
curl http://localhost:8181/v1/resource?id=123
```

## Upload Resource (File)

Upload one or more files as new resources.

```
POST /v1/resource
Content-Type: multipart/form-data
```

### Form Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `resource` | file | File(s) to upload (can be multiple) |
| `Name` | string | Display name for the resource |
| `Description` | string | Description text |
| `OwnerId` | integer | Owner group ID |
| `Groups` | integer[] | Associated group IDs |
| `Tags` | integer[] | Tag IDs to apply |
| `Notes` | integer[] | Note IDs to associate |
| `Meta` | string | JSON metadata object |
| `Category` | string | Legacy category string |
| `ContentCategory` | string | High-level content category label |
| `ResourceCategoryId` | integer | Resource Category ID |
| `OriginalName` | string | Original filename |
| `OriginalLocation` | string | Original URL/path |
| `Width` | integer | Manual width override |
| `Height` | integer | Manual height override |
| `SeriesSlug` | string | Assign to Series by slug (creates if needed) |
| `SeriesId` | integer | Assign to Series by ID |
| `PathName` | string | Storage location key configured via `-alt-fs` or `FILE_ALT_NAME_N`. Omit it, or send an empty string, to store into the main filesystem |

### Example

```bash
# Upload a single file
curl -X POST http://localhost:8181/v1/resource \
  -H "Accept: application/json" \
  -F "resource=@/path/to/file.jpg" \
  -F "Name=My Photo" \
  -F "OwnerId=5" \
  -F "Tags=1" \
  -F "Tags=2"

# Upload multiple files
curl -X POST http://localhost:8181/v1/resource \
  -H "Accept: application/json" \
  -F "resource=@/path/to/file1.jpg" \
  -F "resource=@/path/to/file2.jpg" \
  -F "OwnerId=5"
```

### Response

A file upload always answers with an array, one element per uploaded file, even when a single file was sent:

```json
[
  {"ID": 124, "Name": "file1.jpg", ...},
  {"ID": 125, "Name": "file2.jpg", ...}
]
```

This handler also accepts a `URL` field. When it is non-empty the request behaves as `POST /v1/resource/remote` described below, and the response is a single resource object rather than an array.

## Upload Resource (URL)

Create a resource by downloading from a remote URL.

```
POST /v1/resource/remote
```

### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `URL` | string | **Required.** URL to download from |
| `FileName` | string | Override the filename |
| `Name` | string | Display name |
| `Description` | string | Description text |
| `OwnerId` | integer | Owner group ID |
| `Groups` | integer[] | Associated group IDs |
| `Tags` | integer[] | Tag IDs |
| `Notes` | integer[] | Note IDs to associate |
| `Meta` | string | JSON metadata |
| `Category` | string | Legacy category string |
| `ContentCategory` | string | High-level content category label |
| `ResourceCategoryId` | integer | Resource Category ID |
| `SeriesSlug` | string | Assign to Series by slug (creates if needed) |
| `GroupCategoryName` | string | Auto-create owner group with this category |
| `GroupName` | string | Auto-create owner group with this name |
| `GroupMeta` | string | Metadata for auto-created group |
| `PathName` | string | Alternative filesystem key to store into (empty = default filesystem) |

`OriginalName` and `OriginalLocation` are set from the source URL on this endpoint, so supplying them has no effect, and `SeriesId` is ignored here (use `SeriesSlug`).

### Example

```bash
# Download from URL (synchronous)
curl -X POST http://localhost:8181/v1/resource/remote \
  -H "Content-Type: application/json" \
  -H "Accept: application/json" \
  -d '{
    "URL": "https://example.com/image.jpg",
    "Name": "Downloaded Image",
    "OwnerId": 5,
    "Tags": [1, 2]
  }'
```

Pass `background=true` (query or form field) to queue the download instead of blocking. The request then goes through the same submission path as `POST /v1/jobs/download/submit`: each URL is accepted as a durable `remote-download` Job before its transfer starts, and the response is `202 Accepted` with `{"queued": true, "jobs": [...]}` rather than the created resource. Each row in `jobs` names its Job in `canonicalJobId`. A URL the server refuses is listed under `refused` with its `reason` and does not fail the rest of the batch. When no URL is accepted, the request answers `400` for an empty URL list or a refused header and `503` otherwise. `POST /v1/jobs/download/submit` always queues in the background. The URL field accepts multiple URLs separated by newlines for batch imports; a synchronous multi-URL request returns only the first created resource, so use `background=true` when you need a per-URL result. Legacy alias: `POST /v1/download/submit`.

## Add Local Resource

Add a file that already exists on the server's filesystem.

`LocalPath` is resolved inside the selected filesystem, not on the host: the
main filesystem is rooted at `-file-save-path`, and an alternative one at the
path its `-alt-fs` entry names. A file staged at `<root>/incoming/photo.jpg` is
therefore `/incoming/photo.jpg` here.

With authentication enabled this endpoint is **admin only**: it reads any file
under the storage root, outside every group subtree, so other roles get `403`.
Paths reserved for private application storage are refused for everyone,
admins included, with `403`: any top-level entry whose name starts with `_` or
`.` (such as `_exports/`, `_imports/`, `_plugin_commands/` and
`_job_replay_key`), anything that resolves into the plugin command staging
root or one of those roots through a symlink or alternative filesystem, and
any path with a `..` segment.

```
POST /v1/resource/local
```

### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `LocalPath` | string | **Required.** Path to the file, relative to the root of the selected filesystem |
| `PathName` | string | Storage location key configured via `-alt-fs` or `FILE_ALT_NAME_N`. Omit it, or send an empty string, to read from the main filesystem |
| `Name` | string | Display name. Defaults to the file's base name |
| `Description` | string | Description text |
| `Meta` | string | JSON object. Defaults to `{}` |
| `OwnerId` | integer | Owner group ID |
| `Groups` | integer[] | Associated group IDs |
| `Tags` | integer[] | Tag IDs |
| `Notes` | integer[] | Note IDs to associate |
| `Category` | string | Legacy category string |
| `ContentCategory` | string | High-level content category label |
| `ResourceCategoryId` | integer | Resource Category ID |
| `OriginalName` | string | Original filename. Defaults to `Name`, or to the file's base name when `Name` is omitted |
| `OriginalLocation` | string | Original URL/path |

### Example

```bash
curl -X POST http://localhost:8181/v1/resource/local \
  -H "Content-Type: application/json" \
  -H "Accept: application/json" \
  -d '{
    "LocalPath": "/incoming/existing-file.pdf",
    "Name": "Imported Document",
    "OwnerId": 5
  }'
```

To read from an alternative filesystem instead, name it with `PathName`:

```bash
curl -X POST http://localhost:8181/v1/resource/local \
  -H "Content-Type: application/json" \
  -H "Accept: application/json" \
  -d '{
    "PathName": "archive",
    "LocalPath": "/existing-file.pdf"
  }'
```

## Edit Resource

Update an existing resource's metadata.

```
POST /v1/resource/edit
```

### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `ID` | integer | **Required.** Resource ID |
| `Name` | string | New name |
| `Description` | string | New description |
| `OwnerId` | integer | New owner group ID |
| `Groups` | integer[] | Replace associated groups |
| `Tags` | integer[] | Replace tags |
| `Notes` | integer[] | Replace associated notes |
| `Meta` | string | Replace metadata JSON |
| `Width` | integer | Set width (for images) |
| `Height` | integer | Set height (for images) |
| `ResourceCategoryId` | integer | Resource Category ID |
| `Category` | string | Legacy category string |
| `ContentCategory` | string | High-level content category label |
| `OriginalName` | string | Original filename |
| `OriginalLocation` | string | Original URL/path |
| `SeriesSlug` | string | Assign to Series by slug (creates if needed) |
| `SeriesId` | integer | Assign to Series by ID |

### Example

```bash
curl -X POST http://localhost:8181/v1/resource/edit \
  -H "Content-Type: application/json" \
  -H "Accept: application/json" \
  -d '{
    "ID": 123,
    "Name": "Updated Name",
    "Description": "New description",
    "Tags": [1, 2, 3]
  }'
```

## Delete Resource

Delete a resource and its file.

```
POST /v1/resource/delete?Id={id}
```

### Example

```bash
curl -X POST "http://localhost:8181/v1/resource/delete?Id=123" \
  -H "Accept: application/json"
```

## View Resource Content

Returns a `302 Found` redirect (`Location` header) to the matched resource's stored file (e.g., `/files/ab/cd/abcdef1234...`). The browser or HTTP client follows the redirect to retrieve the file.

You can select the resource either directly by `id` or, when `id` is omitted, using the resource search query parameters from [List Resources](#list-resources) (`NamePrefix`, `Name`, `ExactName`, `Tags`, `OwnerId`, `MetaQuery`, `MRQL`, `SortBy`, etc., excluding `MaxResults`). When searching, the server selects the **first matching resource** in the requested sort order (or the default list sort when `SortBy` is omitted) and redirects to its file.

```
GET /v1/resource/view?id={id}
GET /v1/resource/view?NamePrefix=%2Fphotos%2F
```

### Query Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Resource ID. Optional when at least one resource search parameter is supplied |
| `v` | string | Expected file hash. When it matches the resource's current hash and authentication is off, the redirect response is cached for a day (`private, max-age=86400`) |
| *Search parameters* | various | Any [List Resources](#list-resources) filter or `SortBy` parameter (except `MaxResults`) when `id` is omitted; the first matching resource is selected |

### Status Codes

| Status | When |
|--------|------|
| `302` | Redirect (`Location` header) to the matched resource's stored file |
| `400` | Invalid `id`, neither `id` nor any search criterion supplied, or invalid/conflicting query parameters (such as malformed `MRQL`, `SortBy`, or date filter) |
| `404` | No matching resource found, or the resource is outside the caller's group scope |

### Example

```bash
# Follow the redirect to download a resource by ID
curl -L http://localhost:8181/v1/resource/view?id=123 -o downloaded-file.jpg

# Redirect to the first resource whose name starts with "/photos/"
curl -L "http://localhost:8181/v1/resource/view?NamePrefix=%2Fphotos%2F" -o first-photo.jpg
```

## Get Resource Preview

Get a thumbnail preview of a resource (for images, videos, office documents, and audio files with embedded cover art).

```
GET /v1/resource/preview?ID={id}
```

### Query Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `ID` | integer | **Required.** Resource ID |
| `Width` | integer | Desired thumbnail width |
| `Height` | integer | Desired thumbnail height |
| `Fallback` | string | `none` answers `404` (with `Cache-Control: no-cache`) instead of redirecting to the generic placeholder when the resource has no preview. The body is JSON with a `reason`, described below |

### Fallback `none` response

With `Fallback=none` a resource that has no preview gets `404`, `Content-Type: application/json` and one of two bodies:

| Body | Meaning |
|------|---------|
| `{"reason":"no-picture"}` | The file has no picture: ffmpeg ran and found none (an audio file with no embedded cover, or an audio-only file labelled `video/*`), or the content type has no preview. Asking again gives the same answer. |
| `{"reason":"unavailable"}` | The preview could not be generated: ffmpeg is missing, timed out or failed. Asking again later may succeed. |

The server remembers both outcomes in memory, so a repeat request does not run ffmpeg again: 24 hours for `no-picture` and 10 minutes for `unavailable`. This applies to video files as well as audio files.

### Example

```bash
# Get default thumbnail
curl http://localhost:8181/v1/resource/preview?ID=123 -o thumb.jpg

# Get specific size
curl "http://localhost:8181/v1/resource/preview?ID=123&Width=200&Height=200" -o thumb.jpg
```

A JPEG or TIFF with an EXIF orientation gets an upright preview, and an omitted `Width` or `Height` is derived from the upright shape. See [EXIF orientation](../features/thumbnail-generation.md#exif-orientation).

## Get Converted Image for Display

Get a resource's image, or one of its versions, converted to a JPEG or PNG that a browser can decode. The lightbox uses it for image types that some browsers cannot display.

```
GET /v1/resource/display?id={id}
```

### Query Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | **Required.** Resource ID |
| `v` | string | The file's hash. Without sign-in, a value equal to the hash of the file being converted makes the response cacheable for a year |
| `versionId` | integer | Convert this version's file instead of the current file. The version must belong to the resource |

### Convertible Types

| Stored content type | Decoded by |
|---------------------|------------|
| `image/tiff`, `image/bmp` | Go first; ImageMagick (`tiff:` or `bmp:` coder) when Go cannot read the file |
| `image/heic`, `image/heif`, `image/vnd.adobe.photoshop`, `image/x-photoshop`, `image/jxl`, `image/jp2`, `image/avif` | ImageMagick only |

Every other content type answers `415`, including JPEG, PNG, GIF, WebP and SVG, which browsers decode themselves.

The result is the first frame or page, upright (EXIF orientation applied), as 8-bit sRGB, scaled so the longer edge is at most 2560 px (never enlarged). It is a JPEG at quality 85, or a PNG when the image has an alpha channel. An embedded CMYK profile is not applied, so CMYK colors are approximate. ImageMagick reads the file from standard input with an explicit coder chosen from the content type, with memory, disk, area, time and thread limits and a 30 second timeout. At most two conversions run at once; a request waits for a slot until the client disconnects.

### Response Headers

| Header | Value |
|--------|-------|
| `Content-Type` | `image/jpeg` or `image/png` |
| `X-Content-Type-Options` | `nosniff` |
| `X-Original-Width`, `X-Original-Height` | Pixel size of the stored file, upright. Listed in `Access-Control-Expose-Headers`. The database often lacks these dimensions for the formats converted here |
| `Content-Length` | Size of the body |
| `ETag` | Names the file's hash and the conversion settings |
| `Cache-Control` | `private, max-age=31536000, immutable` when authentication is off and `v` equals the file's hash; otherwise `private, no-cache`. Error responses carry `no-store` |

A request whose `If-None-Match` matches the `ETag` answers `304` only after the same lookup as `/v1/resource/view` has passed, so an account confined to another group subtree still gets `404`. With authentication on, the response is never cached without revalidation, because a browser's cache is shared by every account that signs in on it.

### Status Codes

| Status | When |
|--------|------|
| `200` | The converted image |
| `304` | `If-None-Match` matched |
| `400` | `id` is missing or not a number |
| `404` | No such resource or version, outside the caller's group scope, the version belongs to another resource, or the file is missing or in private storage |
| `415` | The content type is not in the convertible list |
| `422` | The file is over 200 MB, over 200 megapixels, cannot be decoded, or needs ImageMagick and the server has none |

### Example

```bash
curl -D - "http://localhost:8181/v1/resource/display?id=123" -o display.jpg
```

## Get Resource Meta Keys

Get all unique metadata keys used across resources.

```
GET /v1/resources/meta/keys
```

### Example

```bash
curl http://localhost:8181/v1/resources/meta/keys
```

### Response

Each key is returned as an object with a `key` field:

```json
[{"key": "author"}, {"key": "source"}, {"key": "date_taken"}, {"key": "location"}]
```

## Bulk Operations

### Bulk Add Tags

Add tags to multiple resources at once.

```
POST /v1/resources/addTags
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `ID` | integer[] | Resource IDs to modify |
| `EditedId` | integer[] | Tag IDs to add |

#### Example

```bash
curl -X POST http://localhost:8181/v1/resources/addTags \
  -H "Content-Type: application/json" \
  -d '{
    "ID": [1, 2, 3],
    "EditedId": [10, 11]
  }'
```

### Bulk Remove Tags, Replace Tags, Add Groups

These endpoints follow the same pattern as Bulk Add Tags, using `ID` for the resource IDs and `EditedId` for the entity IDs to add or remove:

| Endpoint | Description |
|----------|-------------|
| `POST /v1/resources/removeTags` | Remove tags from multiple resources |
| `POST /v1/resources/replaceTags` | Replace all tags on multiple resources with a new set |
| `POST /v1/resources/addGroups` | Add groups to multiple resources |

### Bulk Add Metadata

Add or merge metadata to multiple resources.

```
POST /v1/resources/addMeta
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `ID` | integer[] | Resource IDs to modify |
| `Meta` | string | JSON metadata to merge |


### Mass Edit

Apply several edits — tags, related groups, related notes, owner and metadata — to many
resources in **one transaction**. The target set is either an explicit id list or every
resource matching a list page's filter (the raw query string of `/resources`, re-run
server-side and scoped to the caller like any other request).

```
POST /v1/resources/massEdit
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `ID` | integer[] | Explicit selection (target `ids`, the default). Duplicates are removed. |
| `Target` | string | `""`/`ids` (default) or `filter` |
| `Filter` | string | The list page's raw query string, e.g. `tags=3&ownerId=9&mrql=...`. An empty string means every resource visible to you — the set the unfiltered list page shows. |
| `ExpectedCount` | integer | Required when `Target=filter`. The server re-counts the filtered set and refuses with **409** unless the count matches exactly. |
| `TagsOp` | string | `add`, `remove` or `replace`; empty = leave tags unchanged |
| `TagIds` | integer[] | tag ids for the tags op |
| `GroupsOp` / `GroupIds` | string / integer[] | add/remove/replace the resources' related groups |
| `NotesOp` / `NoteIds` | string / integer[] | add/remove/replace the resources' related notes |
| `OwnerOp` | string | `set` or `clear` |
| `OwnerId` | integer | the new owner group, for `OwnerOp=set` |
| `MetaOp` | string | `merge`, `replace` or `removeKeys` |
| `Meta` | string | JSON object, for `merge` and `replace` |
| `MetaKeys` | string[] | top-level keys to remove, for `removeKeys` |
| `DryRun` | boolean | resolve the target set and echo the parsed ops, committing nothing (the far-endpoint and cycle checks run on the real submit) |

An unrecognised verb is refused, never defaulted. Every op runs inside one transaction: if
any op fails, nothing changes. A group-limited principal may only reference far endpoints
(group/note/resource ids) inside its subtree: `add` and `replace` validate the named ids,
`remove` refuses to break a link to an entity the caller cannot see, and `replace` spares
existing links to out-of-subtree entities instead of deleting them — while still clearing
dangling join rows whose far entity no longer exists. Validated rows are locked for the
transaction on Postgres, so a concurrent delete cannot leave a dangling join row behind. For resources in a series, `merge` with an explicit `null`
value and `removeKeys` write the explicit-null override into the resource's own meta, so the
series does not re-inherit the removed key. Setting the owner always runs last, because
re-parenting changes what a group-limited caller can see.

#### Response

```json
{
  "entity": "resource",
  "matched": 4211,
  "affected": 4211,
  "ops": [
    {"op": "tags.add", "rowsAffected": 8410},
    {"op": "owner.set", "rowsAffected": 4211}
  ],
  "dryRun": false
}
```

`matched` is what targeting resolved to; `affected` is the number of resources the ops were
applied to; `ops[].rowsAffected` sums join rows for relation ops and entity rows for owner
and meta ops.

#### Example

```bash
curl -X POST http://localhost:8181/v1/resources/massEdit \
  -H "Content-Type: application/json" \
  -d '{
    "Target": "filter",
    "Filter": "tags=3",
    "ExpectedCount": 12,
    "TagsOp": "add",
    "TagIds": [10],
    "OwnerOp": "set",
    "OwnerId": 2
  }'
```

#### Errors

| Status | Meaning |
|--------|---------|
| 400 | malformed request, unknown verb, a filter matching more than the configured ceiling, or a malformed `mrql=` expression inside `Filter` |
| 403 | a group-limited principal asked to clear the owner |
| 404 | a named id or far endpoint is missing or outside the caller's subtree |
| 409 | the filter's re-count did not match `ExpectedCount`, or a group re-parent would create an ownership cycle |

The same endpoint exists as `POST /v1/notes/massEdit` and `POST /v1/groups/massEdit`, with
the entity-appropriate relation ops: notes take Tags/Groups/Resources, groups take
Tags/RelatedGroups (`RelatedGroupsOp`/`RelatedGroupIds`)/Notes/Resources. For groups the
owner op re-parents, and self-ownership and ownership cycles are refused rather than
repaired.

### Bulk Delete

Delete multiple resources.

```
POST /v1/resources/delete
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `ID` | integer[] | Resource IDs to delete |

#### Example

```bash
curl -X POST http://localhost:8181/v1/resources/delete \
  -H "Content-Type: application/json" \
  -d '{"ID": [1, 2, 3]}'
```

### Merge Resources

Merge multiple resources into one, combining their metadata and relationships.

```
POST /v1/resources/merge
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `Winner` | integer | Resource ID to keep |
| `Losers` | integer[] | Resource IDs to merge and delete |
| `KeepAsVersion` | boolean | When true, each loser's file is saved as a new older version on the winner before the loser is deleted |

#### Example

```bash
curl -X POST http://localhost:8181/v1/resources/merge \
  -H "Content-Type: application/json" \
  -d '{
    "Winner": 1,
    "Losers": [2, 3, 4]
  }'
```

### Rotate Image

Rotate an image resource. A JPEG or TIFF with an EXIF orientation is rotated from its upright picture, as a browser shows it. The new version has no EXIF data.

```
POST /v1/resources/rotate
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `ID` | integer | Resource ID |
| `Degrees` | integer | Rotation angle in degrees (any integer; the image is rotated and its bounds resized to fit). 90, 180, and 270 are the common right-angle cases |

#### Example

```bash
curl -X POST http://localhost:8181/v1/resources/rotate \
  -H "Content-Type: application/json" \
  -d '{"ID": 123, "Degrees": 90}'
```

### Recalculate Dimensions

Recalculate width/height for one or more image/video resources.

```
POST /v1/resource/recalculateDimensions
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `ID` | integer[] | Resource IDs to recalculate |

#### Example

```bash
curl -X POST http://localhost:8181/v1/resource/recalculateDimensions \
  -H "Content-Type: application/json" \
  -d '{"ID": [123, 456]}'
```

### Set Dimensions

Manually set dimensions for a resource.

```
POST /v1/resources/setDimensions
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `ID` | integer | Resource ID |
| `Width` | integer | Width in pixels |
| `Height` | integer | Height in pixels |

### Crop Image

Crop an image resource to a rectangle, saving the result either as a new version of that resource or as a separate resource.

```
POST /v1/resources/crop
```

The rectangle is measured on the upright picture, as a browser shows it. For a JPEG or TIFF with an EXIF orientation of 5 to 8, that is the resource's `Width` and `Height` swapped.

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `ID` | integer | Resource ID |
| `X` | integer | Left edge of the crop rectangle in pixels |
| `Y` | integer | Top edge of the crop rectangle in pixels |
| `Width` | integer | Crop width in pixels |
| `Height` | integer | Crop height in pixels |
| `Comment` | string | Optional comment. Stored on the new version, or in the new resource's description when `AsNewResource` is set |
| `AsNewResource` | boolean | Save the crop as a separate resource and leave the source untouched. Defaults to `false`, which versions the source in place |

#### Response

Versioning the source in place returns `{"ok": true}`. With `AsNewResource=true` the response also carries the id of the resource the crop was saved as:

```json
{"ok": true, "id": 4211}
```

The new resource inherits the source's owner, groups, tags, and resource category. Content that already exists is deduplicated: an identical crop responds `409 Conflict` naming the resource that already holds those bytes. The check runs against what the caller can see, so for a group-limited user a match outside their subtree is neither reported nor reused.

### Trim Video

Trim a video resource to a time range and save the result as a new version. Requires ffmpeg.

```
POST /v1/resources/trim
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `ID` | integer | Resource ID |
| `Start` | string | Start timestamp (e.g., `00:00:05` or seconds) |
| `End` | string | End timestamp |
| `Comment` | string | Optional comment stored on the new version |

### Save Video Frame

Save a frame captured from a video or an animated image as a new image resource. The caller supplies the frame's pixels; the lightbox draws the paused video, or the animation frame on screen, onto a canvas, so the saved image is exactly what was shown. The source is not changed, and no ffmpeg is needed.

```
POST /v1/resources/frame
Content-Type: multipart/form-data
```

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | **Required.** ID of the video or animated image resource |
| `time` | number | The frame's position in the video, in seconds. **Required for a video.** Used in the new resource's name and description. Ignored for an animated image |
| `frameIndex` | integer | The frame's 1-based position in an animated GIF, WebP, AVIF or APNG, from 1 to 100000. **Required for an animated image**, rejected for a video. It only names the new resource: the server does not check it against the animation |
| `versionId` | integer | Optional. Capture from this version of the resource instead of its current file. The version must belong to the resource. Its content type, not the resource's current one, decides whether the source is a video or an animated image |
| `frame` | file | **Required.** The frame as a PNG or JPEG image |
| `comment` | string | Optional text appended to the new resource's description |

Whether a source counts as an animated image depends on its content type: `image/gif`, `image/webp`, `image/avif`, `image/apng` or `image/vnd.mozilla.apng`.

#### Response

```json
{"ok": true, "id": 4212}
```

A video frame is named after the video and the timestamp (`Beach walk (frame 1:23.457)`, file name `Beach walk-frame-1m23.457s.png`), with the description `Frame at 1:23.457 of Beach walk.webm (#4210)`. An animation frame is named after the image and the frame number (`Spinner (frame 3)`, file name `Spinner-frame-3.png`), with the description `Frame 3 of Spinner.gif (#4210)`. Like a crop saved with `AsNewResource`, the new resource inherits the source's owner, tags, resource category and the groups the caller can see.

#### Errors

- 400: Missing `id`, `time` or `frameIndex`; a negative or non-numeric `time` for a video (an animated image ignores `time`); a `frameIndex` that is not a whole number from 1 to 100000, or that is sent for a video; a `versionId` that is not a positive whole number or belongs to another resource; a frame that is not a PNG or JPEG image; or a source that is neither a video nor an animated image
- 404: Resource not found or outside the caller's scope, or no version with that `versionId`
- 409: A resource with identical content already exists. The JSON body names it: `{"error": "...", "existingId": 4212}`

### Set Custom Thumbnail

Replace a resource's thumbnail with a user-uploaded image.

```
POST /v1/resource/preview?ID={id}
Content-Type: multipart/form-data
```

| Parameter | Type | Description |
|-----------|------|-------------|
| `ID` | integer | **Required.** Resource ID (query param) |
| `thumbnail` | file | **Required.** Image file to use as the thumbnail |

On success the response is `204 No Content`.

#### Errors

- 400: Missing or invalid ID, a body that is not multipart, no `thumbnail` field, or an image that cannot be decoded
- 404: Resource not found, or outside the caller's scope

### Clear Custom Thumbnail

Remove stored thumbnails so the next preview request regenerates them from the source file.

```
DELETE /v1/resource/preview?ID={id}
```

Or using POST: `POST /v1/resource/preview/clear?ID={id}`.

On success the response is `204 No Content`.

### Suggested Tags

Get up to eight suggested tags, excluding tags already applied. Suggestions blend:

- **50% visual similarity:** up to 50 accessible neighbors within the configured hash
  thresholds. Each tagged neighbor has weight `2^(-distance/3)`; legacy exact-dHash
  matches without a comparable distance have weight `0.25`. A candidate's score is
  its supporting weight divided by total tagged-neighbor weight plus 2.
- **30% co-occurrence:** how strongly a candidate goes with each currently applied
  tag, taking the strongest. Use the exact owner group when at least five other
  resources carry an applied tag; otherwise use all tagged resources the caller can
  access. Ownerless resources use this wider population directly. Resources with no
  tags skip this signal.
- **20% group association:** how strongly a candidate goes with the exact owner
  group's tagged resources, excluding subgroups, against all tagged resources the
  caller can access.
  Ownerless resources skip this signal.

Both association scores compare a candidate's rate in the evidence with its rate in
a background population. Co-occurrence evidence is the resources carrying one
applied tag, against the tagged resources of the owner group (local) or of
everything the caller can access (wider). Group evidence is the owner group's
tagged resources, against everything the caller can access. With `n` evidence
resources, `k` of them carrying the candidate, and background rate `p`, the score is
`max(0, (k + 5p) / (n + 5) - 0.75p)`. The evidence rate is pulled toward `p` when
`n` is small, then three quarters of `p` is subtracted, so a tag no more frequent in
the evidence than elsewhere keeps at most a quarter of its base rate. All counts are
read from one database snapshot. A source scores only tags it has seen:
co-occurrence needs at least one resource carrying both the applied tag and the
candidate, and the group signal needs the candidate in the group.

The target resource is excluded from all evidence counts. The co-occurrence and
group sources each shortlist their 20 highest scores above `1e-12`, excluding
applied tags. Every tag from a similar resource is a candidate, and the 200 with the
most similarity weight (ties by ID) join the shortlisted tags; each of those is then
scored by every available source, and only scores above `1e-12` count. Other tags
from similar resources keep their similarity score alone. A tag outside both
shortlists and without a similar-resource match is not suggested, even if its
blended score would place it. Ties sort by name in byte order, then ID.
Missing or failed sources contribute zero without redistributing their weights;
a failed local co-occurrence lookup does not trigger wider fallback.

The response is `{ "suggestions": [{ "ID": 12, "Name": "beach", "score": 0.25,
"sources": ["similar", "cooccurrence", "group"] }] }`. Source entries are included
only when they contribute, in the order shown. Scores are advisory ranking values,
not probabilities. The lightbox refreshes recommendations after tag edits settle.

```
GET /v1/resource/suggestedTags?id={id}
```

## Inline Editing

Edit resource name, description, or a single metadata field with minimal payload.

### Edit Name

```
POST /v1/resource/editName?id={id}
```

### Edit Description

```
POST /v1/resource/editDescription?id={id}
```

These endpoints accept the new value in the request body.

### Edit Meta

Edit a single metadata field at a dot-notation path using deep merge.

```
POST /v1/resource/editMeta?id={id}
```

#### Query Parameters

| Parameter | Description |
|-----------|-------------|
| `id` | **Required.** Resource ID |

#### Form Fields

| Field | Description |
|-------|-------------|
| `path` | Dot-notation path into the Meta field (e.g., `author`, `location.city`) |
| `value` | JSON-encoded value to set at that path |

#### Response

```json
{"ok": true, "id": 123, "meta": {"author": "Alice", "location": {"city": "London"}}}
```

#### Behavior

- Creates intermediate objects as needed
- Preserves sibling fields at every nesting level
- If the path does not exist, it is created
- If an intermediate key holds a scalar, it is overwritten to become an object
- Returns the full updated meta in the response

#### Errors

- 400: Missing ID, missing path, missing value, invalid JSON, malformed path (empty segments), or corrupt existing meta
- 404: Resource not found

---

## Resource Versions API

Each resource keeps historical copies of its file. When a new file is uploaded, the previous file is saved as a version.

### List Versions

Get all versions for a resource.

```
GET /v1/resource/versions?resourceId={id}
```

#### Query Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `resourceId` | integer | **Required.** The resource ID |

#### Example

```bash
curl "http://localhost:8181/v1/resource/versions?resourceId=123"
```

### Get Single Version

```
GET /v1/resource/version?id={versionId}
```

#### Query Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | **Required.** The version ID |

### Upload New Version

Upload a new file as a version of a resource.

```
POST /v1/resource/versions?resourceId={id}
Content-Type: multipart/form-data
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `resourceId` | integer | **Required.** The resource ID (query param) |
| `file` | file | **Required.** The file to upload |
| `comment` | string | Optional comment describing the change |

#### Example

```bash
curl -X POST "http://localhost:8181/v1/resource/versions?resourceId=123" \
  -H "Accept: application/json" \
  -F "file=@/path/to/new-version.jpg" \
  -F "comment=Updated resolution"
```

### Restore Version

Restore a previous version as the current resource file.

```
POST /v1/resource/version/restore
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `resourceId` | integer | **Required.** The resource ID |
| `versionId` | integer | **Required.** The version ID to restore |
| `comment` | string | Optional comment for the restore |

#### Example

```bash
curl -X POST http://localhost:8181/v1/resource/version/restore \
  -H "Content-Type: application/json" \
  -H "Accept: application/json" \
  -d '{"resourceId": 123, "versionId": 5, "comment": "Reverting to original"}'
```

### Fork Version

Create a new resource from a version. The new resource's only version holds that version's file, which is shared on disk rather than copied. It copies the source's name, description, meta, categories, owner, tags, groups and notes, but not its Series. The source resource is not changed.

```
POST /v1/resource/version/fork
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `resourceId` | integer | **Required.** The resource ID |
| `versionId` | integer | **Required.** The version ID to fork. It must belong to `resourceId` |

Returns the new resource. A form post with `Accept: text/html` redirects to the new resource's page. A version of another resource returns 400; a missing version, or one the caller cannot see, returns 404.

#### Example

```bash
curl -X POST http://localhost:8181/v1/resource/version/fork \
  -H "Content-Type: application/json" \
  -H "Accept: application/json" \
  -d '{"resourceId": 123, "versionId": 5}'
```

### Delete Version

Delete a specific version.

```
DELETE /v1/resource/version?resourceId={resourceId}&versionId={versionId}
```

Or using POST:

```
POST /v1/resource/version/delete?resourceId={resourceId}&versionId={versionId}
```

#### Query Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `resourceId` | integer | **Required.** The resource ID |
| `versionId` | integer | **Required.** The version ID |

#### Response

```json
{"status": "deleted"}
```

#### Errors

- 409: The version is the resource's current version, or its last remaining version
- 400: The version belongs to a different resource
- 404: The version does not exist

### Get Version File

Download the file content of a specific version.

```
GET /v1/resource/version/file?versionId={versionId}
```

#### Query Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `versionId` | integer | **Required.** The version ID |
| `disposition` | string | Optional. `inline` asks the browser to render the file in place instead of downloading it, and relaxes `X-Frame-Options` to `SAMEORIGIN` so it can be framed. Honoured for `application/pdf` only; every other content type is served as an attachment whatever this says, because a version file is an arbitrary upload and rendering one inline and same-origin would execute whatever it contains. |

#### Example

```bash
curl "http://localhost:8181/v1/resource/version/file?versionId=5" -o version-file.jpg
```

### Cleanup Versions

Remove old versions for a specific resource based on age or count criteria.

```
POST /v1/resource/versions/cleanup
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `resourceId` | integer | **Required.** The resource ID |
| `keepLast` | integer | Number of most recent versions to keep |
| `olderThanDays` | integer | Delete versions older than N days |
| `dryRun` | boolean | If true, return what would be deleted without deleting |

#### Example

```bash
# Preview what would be cleaned up
curl -X POST http://localhost:8181/v1/resource/versions/cleanup \
  -H "Content-Type: application/json" \
  -d '{"resourceId": 123, "keepLast": 5, "dryRun": true}'
```

#### Response

```json
{
  "deletedVersionIds": [1, 2, 3],
  "count": 3
}
```

### Bulk Cleanup Versions

Remove old versions across multiple resources.

```
POST /v1/resources/versions/cleanup
```

#### Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `keepLast` | integer | Number of most recent versions to keep per resource |
| `olderThanDays` | integer | Delete versions older than N days |
| `ownerId` | integer | Only clean up versions for resources owned by this group |
| `dryRun` | boolean | If true, return what would be deleted without deleting |

#### Response

```json
{
  "deletedByResource": {"123": [1, 2], "456": [3]},
  "totalDeleted": 3
}
```

### Compare Versions

Compare two versions of a resource.

```
GET /v1/resource/versions/compare?resourceId={id}&v1={versionId1}&v2={versionId2}
```

#### Same-Resource Comparison

| Parameter | Type | Description |
|-----------|------|-------------|
| `resourceId` | integer | **Required.** The resource ID |
| `v1` | integer | **Required.** First version ID |
| `v2` | integer | **Required.** Second version ID |

```bash
curl "http://localhost:8181/v1/resource/versions/compare?resourceId=123&v1=1&v2=5"
```

#### Cross-Resource Comparison

Cross-resource comparison is available through the UI at `/resource/compare`, not through the `/v1/` API:

```
/resource/compare?r1=123&v1=1&r2=456&v2=1
```

On `/resource/compare`, `v1` and `v2` are per-resource version numbers rather than the version IDs the `/v1/` endpoint takes, and `r2` defaults to `r1` when omitted.

#### Response

```json
{
  "version1": { ... },
  "version2": { ... },
  "sizeDelta": -1024,
  "sameHash": false,
  "sameType": true,
  "dimensionsDiff": true,
  "crossResource": false
}
```

| Field | Type | Description |
|-------|------|-------------|
| `version1` | object | The full version record for the first side |
| `version2` | object | The full version record for the second side |
| `resource1` | object | The first resource, present only when `crossResource` is true |
| `resource2` | object | The second resource, present only when `crossResource` is true |
| `sizeDelta` | integer | Size difference in bytes (version2 - version1) |
| `sameHash` | boolean | Whether file hashes match |
| `sameType` | boolean | Whether content types match |
| `dimensionsDiff` | boolean | Whether dimensions differ (width or height) |
| `crossResource` | boolean | Whether versions belong to different resources |
