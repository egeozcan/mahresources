---
sidebar_position: 5
title: Meta Schemas
---

# Meta Schemas

Categories, Resource Categories, and Note Types can define a JSON Schema in their `metaSchema` field. The schema validates the `meta` field of entities in that category and drives structured form generation in the UI.

## How It Works

1. An administrator creates a Category, Resource Category, or Note Type with a `metaSchema` field containing a JSON Schema document
2. When creating or editing a Group (or Resource) in that Category, the UI renders form fields matching the schema instead of free-form key-value inputs
3. The schema validates metadata on save

## Which Entity Types Support It

| Entity Type | MetaSchema Field | Validates |
|-------------|-----------------|-----------|
| Category | `metaSchema` | Group `meta` fields |
| Resource Category | `metaSchema` | Resource `meta` fields |
| Note Type | `metaSchema` | Note `meta` fields |

All three entity types support MetaSchema. When set, the UI renders structured form fields and a schema-aware metadata panel on the entity detail page.

## Schema Format

The `metaSchema` field stores a standard JSON Schema document as a string:

```json
{
  "type": "object",
  "properties": {
    "email": {
      "type": "string",
      "format": "email",
      "description": "Primary email address"
    },
    "phone": {
      "type": "string",
      "pattern": "^\\+?[0-9-]+$"
    },
    "birthday": {
      "type": "string",
      "format": "date"
    }
  },
  "required": ["email"]
}
```

## Concrete Schemas (Enforced Parts & Conflict Detection)

By default, a `metaSchema` is **advisory**: it guides form inputs and display formatting without rejecting arbitrary API writes. You can mark the whole schema — or only specific properties and nested subtrees — as **concrete** using `"x-concrete": true`:

```json
{
  "type": "object",
  "properties": {
    "status": {
      "type": "string",
      "enum": ["draft", "published"],
      "x-concrete": true
    },
    "notes": {
      "type": "string"
    }
  },
  "required": ["status"]
}
```

### Inheritance and Opt-Out

- Setting `"x-concrete": true` on a node enforces that node and all of its descendants on every write path (forms, REST API, inline `[meta editable]`, bulk `addMeta`, mass edit, series updates, merges, uploads, imports, plugins, and MCP).
- Unmarked sibling fields (like `notes` above) stay advisory and accept any value.
- Setting `"x-concrete": false` on a descendant inside a concrete parent opts that branch back out to advisory.
- In the **Visual Schema Editor**, toggle **Concrete (enforce on writes)** on the root or any property to manage `"x-concrete"` without editing raw JSON.

### Rejected Writes

Non-conforming writes are rejected atomically with **HTTP 400** and a structured JSON payload (`code: "concrete_schema_violation"`, `violations: [{ path, keyword, message }]`).

### Existing-Record Conflict Detection

When a Category, Resource Category, or Note Type adds or tightens concrete rules (or restores a template revision), Mahresources checks existing records automatically — inline for smaller collections and as a canonical background Job for larger ones:

- **Carrier detail pages** show a **Concrete Schema Conflicts** panel listing conflicting records, field-level violations, direct **Fix** links, a **Filter conflicting ...** link, and a **Recheck** button (for authorized roles).
- **Entity detail and edit pages** display a conflict callout listing the failing paths and messages; saving conforming metadata (or re-categorizing / relaxing the schema) clears the conflict automatically.
- **List pages & API** support `HasSchemaConflict=true` (and batch-loaded **Schema conflict** card badges) while strictly respecting RBAC and group-subtree scoping.

## Common Schema Patterns

### Contact Information (Person Category)

```json
{
  "type": "object",
  "properties": {
    "email": {"type": "string", "format": "email"},
    "phone": {"type": "string"},
    "birthday": {"type": "string", "format": "date"},
    "social": {
      "type": "object",
      "properties": {
        "twitter": {"type": "string"},
        "linkedin": {"type": "string"}
      }
    }
  },
  "required": ["email"]
}
```

### Project Tracking (Project Category)

```json
{
  "type": "object",
  "properties": {
    "status": {
      "type": "string",
      "enum": ["planning", "active", "on-hold", "completed"]
    },
    "deadline": {"type": "string", "format": "date"},
    "budget": {"type": "number"},
    "lead": {"type": "string"}
  }
}
```

### Receipt Classification (Receipt Resource Category)

```json
{
  "type": "object",
  "properties": {
    "vendor": {"type": "string"},
    "amount": {"type": "number"},
    "currency": {
      "type": "string",
      "enum": ["USD", "EUR", "GBP"]
    },
    "date": {"type": "string", "format": "date"},
    "category": {
      "type": "string",
      "enum": ["office", "travel", "software", "other"]
    }
  },
  "required": ["vendor", "amount"]
}
```

## Setting a Schema

### Via the UI

1. Navigate to **Categories**, **Resource Categories**, or **Note Types**
2. Create or edit a Category
3. Enter the JSON Schema in the **Meta Schema** field, or click **Visual Editor** to build the schema interactively
4. Save

### Via the API

```bash
curl -X POST http://localhost:8181/v1/category \
  -H "Content-Type: application/json" \
  -H "Accept: application/json" \
  -d '{
    "Name": "Person",
    "Description": "Individual contacts",
    "MetaSchema": "{\"type\":\"object\",\"properties\":{\"email\":{\"type\":\"string\",\"format\":\"email\"}},\"required\":[\"email\"]}"
  }'
```

## Form Generation

When a Category has a schema defined, the Group, Resource, or Note create/edit form replaces free-form metadata inputs with structured fields:

- `string` properties render as text inputs
- `string` with `format: "email"` renders as an email input
- `string` with `format: "date"` renders as a date picker
- `string` with `enum` renders as a dropdown select
- `number` properties render as numeric inputs
- `integer` properties render as numeric inputs (whole numbers)
- `boolean` properties render as checkboxes
- `array` properties render as repeatable field groups
- `object` properties render as nested fieldsets
- `required` fields are marked as mandatory

The form component also supports `$ref` for reusable schema definitions, `oneOf`/`anyOf`/`allOf` for schema composition, `if/then/else` for conditional fields, and `additionalProperties` for free-form key-value editing within an object.

## Visual Schema Editor

Instead of writing JSON Schema by hand, you can use the visual editor to build schemas interactively.

### Opening the Editor

1. Navigate to **Categories**, **Resource Categories**, or **Note Types**
2. Create or edit a Category
3. Click the **Visual Editor** button next to the Meta Schema field
4. The editor opens in a modal with three tabs

### Editor Tabs

**Edit Schema**: The visual builder with a tree view on the left and a property editor on the right. Click nodes in the tree to edit their type, constraints, and metadata. Use the "+ Property" button to add new fields.

![Schema Editor Modal](/img/schema-editor-modal.png)

**Preview Form**: Shows a live preview of the form that will be generated from your schema. This is exactly what users will see when creating or editing entities in this category.

![Schema Editor Preview](/img/schema-editor-preview.png)

**Raw JSON**: The full JSON Schema as editable text. Changes here sync with the visual editor. Use this for advanced schemas that the visual editor does not fully support.

### Building a Schema

1. Click **+ Property** in the tree toolbar
2. Select the new property in the tree
3. Set its name, type, and constraints in the detail panel
4. Check **Required** if the field is mandatory
5. For enum fields: choose "string" type, then add enum values in the Enum Values section
6. For nested objects: choose "object" type, then add child properties
7. Click **Preview Form** to verify the form looks right
8. Click **Apply Schema** to save

### Composition Keywords

The editor supports `oneOf`, `anyOf`, `allOf`, and `$ref` for advanced schema patterns:

- Use `$defs` to define reusable schema fragments
- Use `$ref` to reference definitions
- Use `oneOf`/`anyOf` for variant types (e.g., a "contact" field that can be email or phone)

![Schema Composition](/img/schema-editor-composition.png)

## Detail View Display

When a Category has a schema defined and a Group (or Resource) has metadata, the detail page renders a structured metadata panel just below the description. This replaces the need to scroll to the sidebar JSON table.

### Smart Hybrid Layout

Fields are displayed in a responsive grid layout:

- **Short values** (strings, numbers, booleans, enums) appear in a multi-column grid
- **Long values** (text exceeding ~80 characters, arrays, and nested objects) appear in full-width rows below the grid
- **Empty/null fields** are hidden by default, with a "Show N hidden fields" toggle at the bottom

### Type-Aware Rendering

Each field renders according to its schema type:

| Schema Type | Display |
|-------------|---------|
| `string` | Plain text |
| `string` with `format: "email"` | Clickable `mailto:` link |
| `string` with `format: "uri"` or `"url"` | Clickable link |
| `string` with `format: "date"` or `"date-time"` | Formatted date. A value that is not an ISO 8601 date or date-time that exists, such as `2024-02-30`, is shown as its text |
| `string` with `enum` | Colored pill/badge |
| `string` with labeled enum (`oneOf` + `const` + `title`) | Pill showing the human-readable title |
| `integer` / `number` | Monospace text |
| `boolean` | "Yes" / "No"; a stored value that is not a boolean is shown as itself |
| `array` of scalars | Inline pills |
| Nested `object` | Flattened with a labeled path (e.g., "Address › City") |

Nested objects are flattened up to four levels deep; properties below that do not appear in the structured panel and remain visible only in the sidebar JSON table.

### Labels and Tooltips

- If a property has a `title` field, it is used as the display label (falling back to the raw key name)
- If a property has a `description` field, it appears as a tooltip on hover over the label
- Clicking a label copies the dot-notation meta path (e.g., `address.city`)
- Clicking a value copies the value to the clipboard

### Built-in Shape Detection

Object values are automatically detected and rendered as smart widgets when they match well-known shapes:

| Shape | Detection Keys | Display |
|-------|---------------|---------|
| **URL / Location** | `href` + `host` or `hostname` | Clickable link with host subtitle |
| **GeoLocation** | `latitude` + `longitude` (or `lat` + `lng`) | Coordinates with OpenStreetMap link |
| **Date Range** | `start` + `end` (both ISO 8601 dates or date-times that exist) | Formatted range "Mar 15, 2024 -- Apr 1, 2024" |
| **Dimensions** | `width` + `height` (both numbers) | "1920 × 1080" |

Shape detection runs automatically. To override it, use the `x-display` annotation (see below).

### The `x-display` Schema Annotation

Add `x-display` to any schema property to control how it renders in the detail view:

```json
{
  "type": "object",
  "properties": {
    "location": {
      "type": "object",
      "x-display": "geo",
      "properties": { "lat": { "type": "number" }, "lng": { "type": "number" } }
    },
    "raw_data": {
      "type": "object",
      "x-display": "raw",
      "properties": { "href": { "type": "string" }, "host": { "type": "string" } }
    }
  }
}
```

**Built-in values:**

| Value | Effect |
|-------|--------|
| `"url"` | Force URL renderer |
| `"geo"` | Force GeoLocation renderer |
| `"daterange"` | Force Date Range renderer |
| `"dimensions"` | Force Dimensions renderer |
| `"raw"` or `"none"` | Opt out of shape detection; show as key-value grid |

**Plugin values:** `x-display` values starting with `plugin:` route to a plugin's custom renderer. See [Plugin Lua API](./plugin-lua-api.md#mahdisplay_type----custom-display-renderers) for details.

```json
{
  "images": {
    "type": "object",
    "x-display": "plugin:my-plugin:image-grid"
  }
}
```

When `x-display` is set on an object property, the object is NOT flattened into individual fields. Instead, the entire object is passed to the renderer as a whole.

### The `x-editor` Schema Annotation & Automatic Plugin Editors

Plugins can register custom metadata editors via `mah.meta_editor` that activate automatically on Resource, Note, and Group create/edit forms whenever a field matches their pattern rules (by path glob, regex, object shape, schema type/format, or category).

To force a specific plugin editor or disable automatic activation on a schema property, set `x-editor` (or choose it from the **Editor (`x-editor`)** dropdown in the Visual Schema Editor):

```json
{
  "type": "object",
  "properties": {
    "accent": {
      "type": "string",
      "x-editor": "plugin:meta-editors:color-swatch"
    },
    "raw_color": {
      "type": "string",
      "x-editor": "raw"
    }
  }
}
```

Use `"raw"`, `"none"`, or `"default"` to opt a field out of automatic plugin editors. Every active custom editor also provides a **Default editor** toggle (unless disabled by the plugin) so you can inspect or edit the raw value without losing unsaved changes. See [Plugin Lua API](./plugin-lua-api.md#mahmeta_editor----pattern-matched-custom-metadata-editors) for details.

### Form Layout: `x-form` and `readOnly`

A schema with many fields makes a long form. `x-form` says where each field goes. It changes the create and edit form only, never the detail page or what is stored.

```json
{
  "type": "object",
  "x-form": {
    "groups": [
      { "key": "repeat", "title": "More about repeating" },
      { "key": "auto", "title": "Filled in", "open": true }
    ],
    "extra": "more"
  },
  "properties": {
    "due": { "type": "string", "format": "date", "x-form": { "width": "half" } },
    "time": { "type": "string", "x-form": { "width": "half" } },
    "every": { "type": "integer", "x-form": { "group": "repeat" } },
    "last_done": { "type": "string", "format": "date", "readOnly": true, "x-form": { "group": "auto" } },
    "undo": { "type": "object", "x-form": { "hidden": true } }
  }
}
```

On an object schema (the root, or a nested object for its own fields):

| Key | Effect |
|---|---|
| `groups` | Folding groups after the fields that are in none, in this order. Each needs a `key` and a `title`; `open: true` starts it open. The heading counts the fields that have a value. A group with nothing to draw is left out. |
| `extra: "more"` | Keys that the schema does not declare, and **Add Field**, go into a closed part named "Other fields". |

On a property:

| Key | Effect |
|---|---|
| `x-form.group` | The `key` of the group that the field goes into. A key that no group has leaves the field where it is. |
| `x-form.width: "half"` | Two halves share a line from a width of 640 px. |
| `x-form.hidden: true` | The field is not drawn. A save keeps its value, and a `default` is not filled in. |
| `readOnly: true` | The value is shown as text. Without a value the field is not drawn. A save keeps the value. |

- A required property is always drawn with its input: `hidden` and `readOnly` are ignored on it, because a form that hides what it needs could not be saved.
- When a field in a closed group blocks the save, the group opens and the field gets the focus.
- Neither keyword protects a value: it can still be changed through the API, the CLI, a plugin or mass edit.

The form's own fields (name, description, tags, owner and so on) are laid out by the [Section Config](./custom-templates.md#create-and-edit-form) of the category.

### The `x-color` Schema Annotation

A labeled-enum entry (`oneOf` plus `const` plus `title`) may carry `x-color`, a CSS color, to set the color of its pill in the structured metadata panel. The visual editor writes and round-trips it through a color picker, so hand-written values should be hex.

```json
{
  "status": {
    "oneOf": [
      { "const": "active", "title": "Active", "x-color": "#16a34a" },
      { "const": "archived", "title": "Archived", "x-color": "#78716c" }
    ]
  }
}
```

### Sidebar JSON Table

The raw JSON table in the sidebar remains available for power users and for fields not covered by the schema. The structured metadata panel does not replace it.

## Search Integration

When a Category has a schema defined, the list page search form automatically renders typed filter fields based on the schema properties.

![Schema Search Fields](/img/schema-search-fields.png)

- **String fields** render as text inputs with a LIKE operator by default
- **Number fields** render as numeric inputs with comparison operators (`=`, `≠`, `>`, `≥`, `<`, `≤`)
- **Enum fields** render as checkboxes (≤6 values) or multi-select dropdowns (>6 values)
- **Boolean fields** render as three-state radio buttons (Any / Yes / No)

When multiple categories are selected, only fields common to all selected categories are shown. Fields that exist in some but not all categories are hidden.

Schema-driven filter fields appear alongside the existing free-form metadata filters. The free-form filters are automatically adjusted to exclude fields already covered by the schema filters.

### Known Limitations

**Variant scoring does not penalize extra properties**: When the form renders `oneOf`/`anyOf` variants, it picks the best-matching branch by scoring discriminator fields (`const`, `enum`) and key overlap. Extra properties beyond what a variant declares do not reduce its score, even if the variant has `additionalProperties: false`. This is intentional: the scoring function selects the correct *variant*, not validates data. Extra keys are handled separately by `stripStaleKeys` on schema switch and by server-side validation.

**Conditional branch data cleanup with `additionalProperties: true`**: When a schema uses `if/then/else` and the user switches between branches, data from the inactive branch is automatically removed for fields declared exclusively in that branch. For nested objects under shared keys, stale nested keys are only cleaned up when the nested schema sets `additionalProperties: false`. If both branches share an object property whose schema allows additional properties (the default), keys introduced by one branch will persist after switching to the other. To ensure clean branch transitions for nested objects, set `additionalProperties: false` on nested object schemas that differ between branches.

## Free-Form Metadata

Groups without a Category (or with a Category that has no schema) display a free-form metadata editor. This editor renders dynamic key-value fields where you can add, remove, and edit metadata entries. Each field has a key name and a value. The editor handles type coercion for numeric, boolean, null, and date values automatically.

Unless a schema explicitly sets `additionalProperties: false`, the form includes a free-form key-value section below the structured fields. This lets users add metadata beyond what the schema specifies. Setting `additionalProperties: false` removes that section, restricting metadata to the declared properties.

The free-form editor can also load field suggestions from a remote URL, providing autocomplete for key names based on existing metadata patterns in the database.

## Note Type Detail Page

A Note Type's own detail page (the page for the type itself, not for a note) surfaces both the notes that use the type and the type's configuration.

### Notes Using the Type

The page lists a bounded page of notes whose Note Type is this one, alongside a true total count, with a link to the full filtered note list. This makes it easy to see what a type is actually applied to. A Resource Category's detail page uses the same true-total pattern for its resources. A Category's detail page also lists a bounded page of its groups with a link to the full list, but its group figure is the length of that capped preload rather than a true total count.

### Configuration Summary

A summary strip reports the type's own configuration at a glance:

- **Schema** -- whether a `metaSchema` is `Defined` or `None`.
- **Sections** -- whether section visibility is `Custom` (a `sectionConfig` is set) or `Default`.
- **Custom templates** -- which template slots are populated, listed by name: Header, Sidebar, Summary, Avatar, MRQL, and CSS (`CustomCSS`). See [Custom Templates](./custom-templates.md) for what each slot does.

The strip only lists the **Custom templates** entry when at least one slot is set.


## Indexed metadata keys

Each resource-category, group-category, and note-type editor has an **Indexed
metadata keys** section beside its metadata schema. Click **Add indexed key**,
enter `score` or a nested path such as `camera.iso`, choose **Numeric**, **Text
equality**, or **Boolean equality**, and save the category/type. Use the key
without the `meta.` prefix.
Keys can be indexed even when no JSON Schema is defined.

For `type = resource AND meta.score = 10 ORDER BY RANDOM() LIMIT 50`, add
**score / Numeric** in the relevant resource-category editor. MRQL syntax stays
the same, and the database planner can use the index once its build finishes.
Queries on keys without a completed index keep their original numeric execution
path.

- **Numeric** supports numeric equality and range filters. It uses MRQL's safe
  numeric conversion on PostgreSQL and native JSON extraction on SQLite,
  preserving each engine's existing handling of mixed metadata types. PostgreSQL
  uses a bounded numeric index plus a small companion index for long values;
  MRQL checks those long values with its original numeric comparison. This keeps
  long metadata writable without changing numeric equality or range results.
- **Text equality** supports case-insensitive equality such as
  `meta.camera.model = "X100"`. PostgreSQL uses a hash index so long text values
  remain writable; SQLite uses an expression B-tree. Substring searches,
  regular expressions, and metadata ordering are not the purpose of these indexes.
- **Boolean equality** supports native JSON boolean comparisons such as
  `meta.flags.active = true` while keeping the boolean `true` distinct from the
  string `"true"` and the number `1`. Both databases index a type-checked
  boolean expression derived from the JSON path.

Declarations belong to categories/types, while physical indexes cover the whole
entity type. Categories requesting the same key and kind share the same physical indexes. This
also accelerates queries without a category filter. Removing a declaration or
deleting a category keeps the shared index until its last requester disappears.
All three index kinds can coexist for a mixed-type key.

Builds run in the background after saving. **Admin → Settings → Metadata index
builds** shows progress and failures. PostgreSQL builds and removes indexes
concurrently. SQLite builds hold a write lock and may delay writes on large
databases. Indexes add storage and write cost, so choose frequently queried keys.
The database maintains them automatically as metadata changes, including inherited
metadata updates. Ordinary missing keys and nonnumeric values remain valid.

Each category/type supports up to 32 declarations. Paths contain up to eight
segments of letters, digits, or underscores, and at most 128 characters total.
Duplicate declarations and invalid paths are rejected.

The category/type create and update APIs accept `MetadataIndexes` as a JSON-encoded
string, for example:

```json
{
  "MetadataIndexes": "[{\"key\":\"score\",\"kind\":\"numeric\"}]"
}
```

Omitting the field on an update preserves it. Set it to `"[]"` to remove that
category's declarations. The entity type comes from the category/type being
edited. Index declarations are included in category export/import. Existing
manually created database indexes are not managed or removed by this feature.

MRQL's native Explain shows whether the optimizer chooses an index for a query.
Broad filters may still favor a table scan, and exact random sampling still
considers every matching row.
