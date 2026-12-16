---
sidebar_position: 1
title: Group Export / Import
---

# Group Export / Import

Export and import move groups and their associated entities between mahresources instances as self-contained tar archives. A single export captures groups, resources (with file bytes), notes, tags, categories, series, and typed group relations into a portable archive. The feature is available through the web UI (group detail page), the REST API, and the `mr` CLI.

Each accepted group export, import parse, and import apply also has a durable
Job record. Parse and apply are separate Jobs linked by lineage, so their
outcomes and commands can be inspected independently. Their staged input,
review plan, and output artifacts have retention rules separate from Job
history. The compatibility endpoints below remain available during the Job
Center rollout; see the [Job System](./job-system.md) for canonical controls
and the release-gated Job APIs.

## Export

An export starts from one or more root groups and walks outward according to three sets of toggles: scope, fidelity, and schema definitions.

### Scope Toggles

Control which entities the export collects.

| Toggle | Field | Default | Description |
|--------|-------|---------|-------------|
| Subtree | `subtree` | on | Include all descendant subgroups |
| Owned Resources | `owned_resources` | on | Include resources owned by in-scope groups |
| Owned Notes | `owned_notes` | on | Include notes owned by in-scope groups |
| Related M2M | `related_m2m` | on | Include many-to-many related entities (resources, notes, groups linked via join tables) |
| Group Relations | `group_relations` | on | Include typed group-to-group relations |

### Fidelity Toggles

Control how much data each resource carries.

| Toggle | Field | Default | Description |
|--------|-------|---------|-------------|
| Resource Blobs | `resource_blobs` | on | Include actual file bytes for resources |
| Resource Versions | `resource_versions` | off | Include version history files |
| Resource Previews | `resource_previews` | off | Include generated preview/thumbnail files |
| Resource Series | `resource_series` | on | Preserve Series membership |

### Schema Definition Toggles

Control whether the archive embeds full definitions for schema objects referenced by exported entities.

| Toggle | Field | Default | Description |
|--------|-------|---------|-------------|
| Categories and Types | `categories_and_types` | on | Include Category, NoteType, and ResourceCategory definitions |
| Tags | `tags` | on | Include Tag definitions with description and meta |
| Group Relation Types | `group_relation_types` | on | Include GroupRelationType definitions |

When a schema definition toggle is off, entities still carry the referenced name (e.g. `category_name`), so the importer can match by name. Including the full definition allows the importer to create an identical copy when no match exists on the destination.

### Related depth and shell groups

`--related-depth N` (default 0, off) runs a breadth-first walk that follows many-to-many edges N hops past the owned scope. Groups discovered that way are recorded as **shell groups**: they carry `shell: true` in the manifest, are counted separately in `counts.shell_groups`, and their own owned resources and notes are deliberately not collected. The import plan carries the same flag per item.

### Dangling References

When an entity inside the export scope references an entity outside the scope (e.g. a group relation pointing to a group that was not selected for export), the export records a **dangling reference** in the manifest. Dangling references carry the original source ID, name, kind, and reason. During import, the user can choose to drop each dangling reference or map it to a local entity.

Five kinds of dangling references exist:

| Kind | Description |
|------|-------------|
| `related_group` | M2M group link pointing outside the export |
| `related_resource` | M2M resource link pointing outside |
| `related_note` | M2M note link pointing outside |
| `group_relation` | Typed group relation where the target group is outside |
| `resource_series_sibling` | Series contains resources not in the export |

### Estimate

Before committing to a full export, you can request an estimate. The estimate walks the same scope as a real export but reads no file bytes and writes no tar. It returns:

- Entity counts (groups, resources, notes, series)
- Unique blob count and estimated byte total
- Dangling reference counts by kind

This is useful for large exports where you want to verify scope before waiting for the archive to build.

### CLI Export Examples

```bash
# Export a single group (waits for completion, writes to the file given with -o)
mr group export 42 -o backup.tar

# Export multiple groups with gzip
mr group export 1 2 3 --gzip -o groups.tar.gz

# Metadata-only export (no file bytes)
mr group export 42 --no-blobs -o metadata.tar

# Include version history and previews
mr group export 42 --include-versions --include-previews -o full.tar

# Skip schema definitions
mr group export 42 --schema-defs=none -o slim.tar

# Fire-and-forget (returns job ID immediately)
mr group export 42 --no-wait

# Custom polling and timeout
mr group export 42 --poll-interval 5s --timeout 1h -o large.tar

# Follow m2m relationships two hops out (discovered groups become shells)
mr group export 42 --related-depth 2 -o wide.tar
```

All scope and fidelity toggles support `--include-X` and `--no-X` flag pairs:

```bash
# Export without notes or group relations
mr group export 42 --no-notes --no-group-relations -o partial.tar

# Export with only categories (skip tags and relation type defs)
mr group export 42 --no-tag-defs --no-group-relation-type-defs -o cats-only.tar
```

## Import

Import is a multi-step workflow: upload the tar, review the parsed plan, supply decisions, then apply.

Group-limited users and guests cannot import; every import route refuses them, and so do the import Jobs: a user confined to a group after starting an import cannot retry it, its waiting import is blocked instead of run, and its import plans and reports are no longer offered on the Job page. Export is unaffected and works within their subtree.

### Workflow

1. **Upload and parse** -- Upload the tar file to the server. A background job extracts the manifest and entity JSON, identifies hash collisions with existing resources, builds schema definition mappings, and produces a plan.
2. **Review** -- The plan lists every entity that will be created, counts the resources the GUID and resource collision policies each decide, shows schema definition mapping suggestions, and flags dangling references. The web UI renders this as an interactive review screen; the CLI prints a summary. The review is kept on the server with the plan, so it can be left and resumed: `/admin/import?job={handle}` restores it while the plan waits to be applied, and the upload puts that address in the browser's address bar. The parse's Job links there as **View import review**. Once an apply has taken the plan, the same address shows the report, the groups it lists and the outcome only when the report's actual producing Apply is still verifiable and visible to the current reader. If the producer record is missing, expired, forgotten, malformed, mismatched to this parse or invisible to the reader, the outcome is shown as unknown; the flat report remains available and may describe a partial import. A later Retry or fresh Apply cannot lend its outcome to an earlier report, and an older visible Apply cannot lend its outcome to a later report. The link from the Job goes away when the import's files are removed. The page reads everything through the import routes, so a viewer who may not see the import gets the same "could not be found" as for an address that names no import.
3. **Decide** -- Supply decisions: resource collision policy, schema definition mappings, dangling reference handling, optional parent group, and any items to exclude.
4. **Apply** -- A background job creates entities in dependency order (schema defs, then groups top-down, then resources, then notes), wiring up all cross-references by export ID.

### GUID Collision Policy

Groups, notes, and resources each carry a stable GUID assigned on create and written into the archive. On import, a GUID that already exists on the destination is checked **before** the content hash, and `guid_collision_policy` decides what happens:

| Policy | Behavior |
|--------|----------|
| `merge` (default) | Update the existing row from the archive payload |
| `skip` | Leave the existing row untouched, including its many-to-many links |
| `replace` | Replace the existing row's content from the archive payload |

A note's blocks are written when the note is created and when it is replaced (`merge` and `skip` leave them alone), and each block is validated as the block editor would validate it. A block whose state fails validation keeps its content and gets its type's default state, with a warning. A block of an unknown type (its plugin is not enabled) or whose content its type rejects is never stored. On a newly created note it is skipped with a warning, and the note and the rest of the archive import normally; to restore the block later, enable the plugin (or fix the block at the source and export again) and re-import with the `replace` policy, since `merge` leaves the existing note's blocks alone. On a replaced note it fails the apply before the note's existing blocks are deleted, so a replace never loses a block; enable the plugin, or fix the block at the source and export again.

A plugin block type can declare filters that limit it to notes of some note types, or to notes owned by a group of some categories. Import judges each block by the note as it lands, with its note type and owner here. A newly created note the filters do not admit skips the block with a warning, as the block editor would refuse to add it. A replaced note keeps the block, with a warning: changing a note's type or owner leaves such blocks in place in the app too, and a replace must not lose them.

Each block carries its `source_id`, its id on the exporting instance. A spreadsheet's linked sheet names a table block of its note by id, and import gives the table a new one, so import rewrites each link to the new id. A link is rewritten only when exactly one block of the note in the archive carries that `source_id`, and it is a table block that was imported. Any other link (a table outside the archive, a skipped table, a duplicated or missing `source_id`) becomes an ordinary empty sheet with the same name, so formulas still find a sheet, and the import warns about it. If the new ids would make a workbook invalid (longer ids can push it past 1 MiB), all its links become ordinary sheets, with a warning. Versions of mahresources from before linked sheets reject them: importing such an archive there skips each spreadsheet block with a linked sheet when it creates a note, and refuses the replace of a note.

GUID matching is what makes re-importing the same archive idempotent. The plan reports `guid_match` per item, `guid_conflict` per schema mapping, and `conflicts.resource_guid_matches` for the resources this policy decides. The CLI flag is `--guid-collision-policy`.

### Resource Collision Policy

When a resource in the archive has the same SHA1 hash as an existing resource on the destination, and no resource there carries its GUID (a GUID match is decided by the GUID collision policy above, whatever the content). The plan counts these resources as `conflicts.resource_hash_matches`:

| Policy | Behavior |
|--------|----------|
| `skip` (default) | Do not create a new resource; reuse the existing one for relationship wiring |
| `duplicate` | Create a new resource even though the file content already exists |

### Schema Definition Mapping

For each schema definition in the archive (categories, note types, resource categories, tags, group relation types), the parser compares against local definitions:

| Scenario | Suggestion | Description |
|----------|------------|-------------|
| Exact name match (unique) | `map` | Map to the existing local definition |
| No match | `create` | Create a new definition from the archive payload |
| Multiple name matches | ambiguous | User must choose which local definition to map to, or create a new one |

The `--auto-map` CLI flag (on by default) accepts all unambiguous suggestions automatically. Set `--auto-map=false` to require a `--decisions` file with explicit choices for every mapping.

A `create` of a Category or Resource Category keeps its templates, CSS, Meta schema, section config, indexed metadata keys and auto-detect rules only when an admin applies the import; a Note Type keeps them, and its "apply templates to shares" setting, when an editor or admin does. For any other role the definition is created with its name and description only, and the apply result lists a warning for it. Kept content is validated as it would be in the editor. A Meta schema, indexed metadata key list or rule set that fails (one saved before the editor validated it this strictly, for instance) is cleared on the created definition, with a warning naming the definition and the field, and the rest of the archive imports normally; fix it in the editor afterwards. See [Authentication](./authentication.md#the-four-roles).

Typed group relations (the archive's own and dangling `group_relation` references mapped to a group here) are created only when an editor or admin applies the import, as on every other surface that creates a relation. For any other role each such relation is skipped and the apply result lists a warning naming its type and its two groups; the rest of the archive imports. A created relation must also fit its relation type's category constraints, as when you add one by hand: when the type requires a category for its From or To side (for example, after you map the archive's relation type onto an existing one) and that group is in another category or none, the relation is skipped with a warning naming the side and the required category. A side the type leaves unconstrained imports as the archive held it. Group relation types themselves are created by any unscoped principal that may write; a group-limited account cannot import at all.

### Manifest-Only Imports

When an archive was exported with `resource_blobs` off, resources have metadata but no file bytes. The plan flags these as "missing hashes." To proceed, you must explicitly acknowledge this:

- Web UI: a checkbox in the review screen
- CLI: `--acknowledge-missing-hashes`
- API: `acknowledge_missing_hashes: true` in the decisions JSON

Resources with missing bytes are created as metadata-only records (no file on disk).

### Series Reconciliation

Series are matched by slug. If a series with the same slug exists on the destination, the importer reuses it. Otherwise a new series is created. The plan's `series_info` array shows the action (`reuse_existing` or `create`) for each series.

### CLI Import Examples

```bash
# Full import (parse, auto-map, apply)
mr group import backup.tar

# Dry run (parse and print plan, do not apply)
mr group import backup.tar --dry-run

# Save plan to a file for inspection
mr group import backup.tar --dry-run --plan-output plan.json

# Import into a specific parent group
mr group import backup.tar --parent-group 10

# Duplicate resources instead of skipping hash matches
mr group import backup.tar --on-resource-conflict duplicate

# Leave rows that already exist by GUID untouched
mr group import backup.tar --guid-collision-policy skip

# Supply explicit decisions from a file
mr group import backup.tar --decisions decisions.json

# Disable auto-mapping (requires --decisions)
mr group import backup.tar --auto-map=false --decisions decisions.json

# Acknowledge missing bytes in a manifest-only archive
mr group import metadata.tar --acknowledge-missing-hashes

# JSON output for scripting
mr group import backup.tar --json
```

## API Endpoints

### Export

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/v1/groups/export/estimate` | Estimate the size and shape of a proposed export |
| `POST` | `/v1/groups/export` | Enqueue a group export job; returns a job ID |
| `GET` | `/v1/exports/{jobId}/download` | Download the completed export tar (409 if not ready, 410 if expired) |

### Import

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/v1/groups/import/parse` | Upload an import tar (multipart) and start the parse job |
| `GET` | `/v1/imports/{jobId}/plan` | Get the parsed import plan |
| `POST` | `/v1/imports/{jobId}/apply` | Submit decisions and start the apply job |
| `GET` | `/v1/imports/{jobId}/result` | Get the apply result (created counts, warnings) |
| `DELETE` | `/v1/imports/{jobId}` | Cancel and clean up a pending import (deletes staged tar and plan) |

Export and import jobs run through the shared [job system](./job-system). Poll `/v1/jobs/events` for real-time progress, or use the CLI's built-in polling (`--poll-interval`, `--timeout`).

Once canonical Job routes are enabled, group archives appear as typed Job
outputs. Opening an output rechecks current visibility and authorization; a
visible Job does not itself grant access to its files. `EXPORT_RETENTION`
controls how long export bytes remain available, independently of the Job's
history retention. Import Retry is offered only when the adapter's durable
staging and apply evidence prove that replay is safe.

A parse that fails because the archive itself cannot be read says why: the
reader's own message, such as that the file is not a mahresources export
archive or names an unsupported `schema_version`. Its Job fails with the class
`validation` and the code `import-archive-invalid`, or
`import-archive-unsupported` for a schema version this server does not read.
`import-archive-invalid` offers no Retry, because bytes that are not an archive
never will be: upload a corrected archive instead. `import-archive-unsupported`
offers Retry while the staged archive remains, because a later release may read
that schema version. A parse that fails for any
other reason keeps the code `import-parse-failed`, the class `internal` and the
message "the archive could not be read", writes the underlying error to the
server log, and offers Retry while the staged archive remains.

## Configuration

| Flag | Env Variable | Default | Description |
|------|--------------|---------|-------------|
| `-export-retention` | `EXPORT_RETENTION` | `24h` | How long completed group-export and Job summary-export artifacts stay on disk before cleanup. Once a legacy group export expires, `GET /v1/exports/{jobId}/download` returns **410 Gone** |
| `-max-import-size` | `MAX_IMPORT_SIZE` | `10 GB` | Maximum size of an import tar uploaded to `POST /v1/groups/import/parse` |

Both settings are runtime-editable at `/admin/settings`, so neither needs a restart: the import size limit is read on every parse upload and the export retention on every cleanup sweep.

## Archive Format

The export produces a standard tar (optionally gzipped). The first entry is always `manifest.json`.

### Tar Layout

```
manifest.json
schemas/
  categories.json
  note_types.json
  resource_categories.json
  tags.json
  group_relation_types.json
groups/
  g0001.json
  g0002.json
notes/
  n0001.json
resources/
  r0001.json
  r0002.json
series/
  s0001.json
blobs/
  <sha1_hash>
previews/
  <resource_export_id>-p0001
```

Each schema type is written as a single JSON array file under `schemas/` (for example, every exported category lives in `schemas/categories.json`).

Entity JSON files use export IDs (e.g. `g0001`, `r0042`) for all internal cross-references instead of database IDs. This makes the archive portable across instances.

There is no separate `versions/` directory. Version file bytes are content-addressed into the same `blobs/<sha1_hash>` directory as current-file bytes (identical content is stored once regardless of how many resources or versions reference it), and each version's own metadata travels inside its resource's JSON payload. Preview files are named `<resource_export_id>-p<NNNN>`. On import, a preview whose content type is not a raster image type (see [Thumbnail Generation](./thumbnail-generation.md)) is dropped and the apply result lists a warning for it. A kept preview is stored with its base media type, without parameters.

### Manifest Contract

The manifest (`manifest.json`) is schema version 1. It contains:

- **Creation metadata**: `created_at`, `created_by`, and an optional `source_instance_id`
- **Export options** -- The exact scope, fidelity, and schema-def toggles used, plus `gzip` and `related_depth`
- **Roots** -- The export IDs of the root groups
- **Counts** -- Totals for groups, shell groups, notes, resources, series, blobs, previews, versions
- **Entries** -- An index of every entity with its export ID, optional GUID, name, source ID, and path in the tar (group entries also carry `shell`)
- **Schema defs** -- An index of every schema definition with its export ID, name, and path
- **Dangling references** -- References that point outside the export scope
- **Warnings** -- Non-fatal issues encountered during export

Forward compatibility rules:

- Importers must ignore unknown top-level keys in `manifest.json`
- Importers must ignore unknown keys in entity payloads
- Importers accept only `schema_version` values they explicitly support (currently the exact set `{1}`) and reject anything else, including an absent field
- The `schema_version` increments only for breaking changes to existing fields
