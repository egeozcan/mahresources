---
sidebar_position: 3
---

# Managing Notes

Create, edit, and organize text content with date ranges, block-based editing, metadata, and type-specific templates.

![Notes list view](/img/note-list.png)

## Creating Notes

### Basic Note Creation

1. Navigate to **Notes** in the top menu
2. Click the **Create** button
3. Fill in the note fields:
   - **Title** - The note's display name (required)
   - **Text** - The main content of the note. Type `@` to mention and link to resources, groups, or tags (see [Mentions](../features/mentions.md))
   - **Start Date** - Optional start date/time
   - **End Date** - Optional end date/time
4. Click **Save**

### Adding Relationships

When creating or editing a note, you can link it to other entities:

- **Tags** - Labels for categorization and filtering
- **Groups** - Associate with one or more groups
- **Owner** - Set the group that owns this note
- **Note Type** - Apply a note type for custom formatting

### From a Group

Create notes directly owned by a group:

1. Navigate to a group's detail page
2. In the **Own Entities** section, find **Notes**
3. Click **New**
4. The owner is pre-filled with the current group

## Viewing Notes

### Notes List

The notes list displays cards for each note, showing:

- **Checkbox** - For bulk selection
- **Avatar** - Note type custom avatar or default initial
- **Title** - Note name (click to view details)
- **Description** - Text preview (truncated)
- **Tags** - Assigned tags

### Note Detail Page

The detail page shows:

**Header**
- Note title (inline editable)
- Edit and Delete buttons

**Main Content**
- Note type custom header (if configured)
- Start/End dates (if set), shown in a meta strip
- Wide display link for full-screen reading
- Full text content with formatting preserved
- Block editor (if blocks exist)
- Related groups
- Attached resources

**Sidebar**
- Note type custom sidebar (if configured)
- Owner group
- Note type link
- Tags
- Custom metadata
- Sharing controls (if sharing is enabled)

## Editing Notes

1. Click **Edit** on any note detail page
2. Modify fields as needed
3. Click **Save**

### Inline Title Editing

Click the note title in the header to edit it directly. Changes save automatically.

## Note Types

Note types add custom templates and styling to notes.

### Note Type Properties

| Property | Description |
|----------|-------------|
| `name` | Identifier for the type |
| `description` | Description of the note type |
| `customHeader` | HTML template displayed above Note content |
| `customSidebar` | HTML template displayed in the sidebar |
| `customSummary` | HTML template for list views |
| `customAvatar` | HTML template for Note avatars |
| `customDetailFooter` | HTML template rendered at the bottom of the note detail page, below every built-in section |
| `customHoverCard` | HTML template for the hover card shown when a note link is hovered; falls back to `customSummary` when empty |
| `customPanelSummary` | HTML template replacing `customSummary` on note cards inside another entity's detail page panels, such as a group's Own Entities; falls back to `customSummary` when empty |
| `customListHeader` | HTML template rendered at the top of note list pages filtered to this one type |
| `customListFooter` | HTML template rendered at the bottom of note list pages filtered to this one type, below the results |
| `applyTemplatesToShares` | Render this type's `customHeader` and `customCSS` on public `/s/<token>` share pages |
| `customMRQLResult` | HTML template for rendering notes of this type in `[mrql]` query results |
| `customCSS` | Page-level `<style>` block injected on pages that render this type's templates |
| `metaSchema` | JSON Schema for the metadata of notes of this type |
| `sectionConfig` | Controls which sections are visible on note detail pages |

For fuller descriptions of the template slots and metadata schema, see [Notes](../concepts/notes.md).

### Using Note Types

1. Create a note type in **Note Types** > **Add**
2. Define the name and optional custom HTML
3. When creating/editing notes, select the type from the **Note Type** field

### Custom Templates

Note type templates are processed server-side with the shortcode language, not with a general-purpose template engine. Read a note's fields with `[property]`:

```html
<h2>[property path="Name"]</h2>
<p>[property path="Description"]</p>
```

See [Shortcodes](../features/shortcodes.md) for the full set.

Templates also have access to Alpine.js for client-side interactivity via the `entity` JavaScript object:

```html
<div x-data>
  <span x-text="entity.Meta.status"></span>
</div>
```

### Creating a Note Type

1. Navigate to **Note Types** in the menu
2. Click **Add**
3. Enter a name
4. Optionally add:
   - **Description** - Description of the note type
   - **Custom Header** - HTML displayed above note content
   - **Custom Sidebar** - HTML displayed in the sidebar
   - **Custom Summary** - HTML for list views
   - **Custom Avatar** - HTML for note avatars
5. Click **Save**

## Wide Display Mode

Wide display mode shows the Note text in a full-width prose layout:

1. Navigate to a note detail page
2. Click **Wide display** link below the title
3. The note content displays in a full-width layout


## Attaching Resources

Link resources (files) to notes for reference:

### From Note Detail

1. Navigate to the note detail page
2. In the **Resources** section, click **New**
3. Upload or import a new resource
4. The resource is automatically linked to the note

### From Resource Creation

1. When creating a new resource
2. In the **Notes** field, search for and select notes
3. The resource is linked to selected notes

### Viewing Attached Resources

Attached resources appear in the **Resources** section of the note detail page:
- Thumbnail previews (for images)
- Click to view resource details
- Click thumbnail to open in lightbox

## Date Ranges

Notes support optional date ranges useful for:
- Event documentation
- Time-bounded information
- Historical records

### Setting Dates

1. In the note create/edit form
2. Find the **Start Date** and **End Date** fields
3. Use the datetime picker to select dates
4. Both fields are optional and independent

### Date Display

When set, dates appear in the meta strip above the note content:
- **Started:** [date]
- **Ended:** [date]

## Note Metadata

### Custom Metadata

Add key-value pairs using the **Meta Data** section:

1. Enter a key name
2. Enter a value
3. Click **+** for additional fields
4. Save the note

### Metadata Keys

Existing keys from other notes appear as autocomplete suggestions.

## Deleting Notes

### Single Note

1. Navigate to the note detail page
2. Click **Delete** in the header
3. Confirm deletion

### Bulk Deletion

From the notes list:
1. Select multiple notes using checkboxes
2. Use the bulk delete operation

:::warning

Note deletion is permanent. Related resources are not deleted but the link to them is removed.

:::

## Using the Block Editor

![Note with heading, text, and todo blocks](/img/note-blocks.png)

The block editor appears below the main content area on note detail pages. It lets you organize note content using different block types.

### Entering and Exiting Edit Mode

- Click the **Edit Blocks** button in the top-right corner of the block editor to enter edit mode
- The button changes to **Done** when in edit mode
- Click **Done** to exit edit mode and return to view mode
- Changes to block content are saved automatically when you click away from a field

### Block Types

The block editor supports nine built-in block types. Plugins can register additional types.

| Block Type | Description |
|------------|-------------|
| **Text** | Rich text content |
| **Heading** | Section heading (H1-H6) |
| **Divider** | Horizontal separator line |
| **Gallery** | Resource thumbnails in a grid layout |
| **References** | Linked group cards |
| **Todos** | Checklist with interactive checkboxes |
| **Table** | Data table (manual data or driven by a saved Query) |
| **Calendar** | Calendar view from iCal sources or custom events |
| **Spreadsheet** | A workbook of one or more sheets whose cells hold values or formulas |

### Adding Blocks

1. Enter edit mode by clicking **Edit Blocks**
2. Click the **+ Add Block** button at the bottom of the block list
3. Select a block type from the dropdown menu
4. The new block appears at the end of the list

### Editing Block Content

Each block type has its own editing interface:

**Text blocks**: A Markdown editor with a formatting toolbar, @-mention and shortcode autocomplete. Changes save 500 ms after you stop typing. See [Editing Descriptions](./editing-descriptions.md#text-blocks).

**Heading blocks**: A dropdown to select the heading level (H1-H6) and a text input for the heading text.

**Divider blocks**: No content to edit - displays as a horizontal line.

**Gallery blocks**: Click the add button to open the entity picker, then browse or search for resources to include. Selected resources display as thumbnails.

**References blocks**: Click the add button to open the entity picker, then browse or search for groups to reference. Selected groups display as linked cards.

**Todos blocks**:
- Edit item labels in text inputs
- Click **+ Add item** to add new todo items
- Click the **x** button to remove items

**Table blocks**:
- Add/remove columns with labels
- Add/remove rows with values for each column
- Click **+ Add column** or **+ Add row** to expand the table

**Spreadsheet blocks**: A spreadsheet grid with a toolbar, a formula bar and sheet tabs. A new block has one sheet, "Sheet1", with 20 rows and 8 columns. Cells take values or formulas (`=SUM(A1:A3)`, `=Sheet2!A1`); a formula can refer to other sheets of the same block, never to another block. Each change is saved 500 ms after the last one, and **Done** waits until everything is saved; if a save fails, the block shows why and stays in edit mode. Only what you typed is stored. Computed values are worked out in the browser each time the block is shown, so nothing on the server (search, MRQL, plugins) ever sees them, and search and MRQL do not look inside the block at all. The block shows up to 15 rows before it scrolls, and a sheet wider than the note scrolls sideways. For keyboard shortcuts, see the [y11n-spreadsheet keyboard reference](https://github.com/egeozcan/accessible-spreadsheet-component#keyboard-shortcuts).

A workbook is at most 1 MiB and 64 sheets. A change the grid could not load again (a cell over 32,767 characters, say) is not saved: the block shows the reason, and the next change tries again. Two people editing the same block overwrite each other's whole workbook, as with every block type.

#### Linking a table to a spreadsheet

A spreadsheet can show a table block of the same note as a sheet of its own, so formulas can use the table's data. In edit mode, click **Link a table** above the grid and pick a table. Tables are listed by their place among the note's tables, their first four column labels and their row count, for example "Table 2: Item, Month, Amount (12 rows)", or "Table 3: saved query" for a query table. The new sheet is named after that place ("Table 2", or "Table 2 (2)" when that name is taken) and shown; rename it from its tab (double-click or F2) like any sheet. Formulas refer to it like any other sheet: `=SUM('Table 2'!B:B)`. The button is disabled, with the reason next to it, when the note has no table, when every table is linked already, or when the workbook's structure is protected. Under the grid, a list names each linked sheet and its table, and says when something is wrong with the link.

What the sheet holds:

- Row 1 holds the column labels, as text. Each table row follows in the order it is stored; a sort chosen by clicking a table header does not apply. Only the table's columns are read.
- In a typed table, a cell is read as if you had typed it into the grid: `1200` becomes a number; `1,200`, `15%`, `$3.50`, `2026-01-05` and `14:30` become numbers with the format they imply; and `TRUE` becomes a boolean. A cell that starts with `=` stays text: a table cell never runs a formula.
- In a query table, each value keeps its type: a number stays a number, and text stays text even when it looks like a number (`00123`, `TRUE`).
- A value longer than 32,767 characters shows `#VALUE!`. A sheet holds at most 16,384 columns and 250,000 cells; past that, the list under the grid says how many rows (and columns) the sheet shows.

The workbook stores only the link, never the table's rows, and the linked sheet is read-only: typing, sorting, filtering and inserting rows there are refused, and its tab is marked protected. An edit to a typed table shows in the sheet at once. A query table runs its saved query, as you and with its saved parameters, when you link it, when the page loads, when the table's settings are saved, and after **Done**. The table's own refresh button does not refresh the sheet; reloading the page does. An account confined to a group gets no rows from a saved query, so its sheet stays empty and the list says why.

When the page loads, the spreadsheet waits up to 3 seconds for its query rows, so a filter saved on another sheet is computed with them. When linked data changes after that, a filter on another sheet keeps hiding the rows it hid until you reapply it (Ctrl+Alt+L, or the toolbar), as after any other change.

Deleting the sheet's tab removes the link, and the table is offered again. Deleting the table empties the sheet, and the list says "The table linked as ‘Expenses’ is no longer in this note." Adding a link cannot be undone with Ctrl+Z; delete the tab instead. Frozen panes and column widths set on a linked sheet last only until the page reloads.

### Reordering Blocks

In edit mode, each block displays control buttons in its header:

- Click the **up arrow** to move the block up one position
- Click the **down arrow** to move the block down one position
- The up arrow is disabled for the first block
- The down arrow is disabled for the last block

### Deleting Blocks

1. Enter edit mode
2. Click the **trash icon** on the block you want to delete
3. Confirm the deletion in the dialog that appears

:::warning

Block deletion is immediate and cannot be undone.

:::

### Interactive Features (View Mode)

Some blocks have interactive features available in view mode:

**Todos**: Click checkboxes to mark items as complete or incomplete. Completed items show strikethrough text. Checkbox state is saved automatically.

**Tables**: Click column headers to sort the table by that column. Click again to toggle between ascending and descending order. The sort is saved on the block, so it survives a reload and applies for everyone who views the note.

**Spreadsheets**: The grid is read-only. You can still move around it, filter it and resize columns, but those changes are not saved: entering edit mode shows the saved workbook again. Linked sheets follow their tables in view mode too.

**Gallery**: Click thumbnails to open the lightbox viewer.

**References**: Click group links to navigate to the group detail page.

### Description Field Synchronization

The note's **Description** field (shown in the main content area and note lists) automatically stays synchronized with the first text block in the block editor that has any text. Empty text blocks are skipped; if every text block is empty, the first one is used.

- When you edit that text block, the Description field updates to match
- When you type into an empty text block above it, that block becomes the one the Description follows
- If you delete that text block, the next text block with text becomes the Description
- If you delete the last text block, the Description is cleared
- An empty text block inserted above it leaves the Description as it is, and is not pre-filled
- When a note that has a Description but no text blocks gets its first text block, the block starts with the Description's text
- This ensures backward compatibility with notes that do not use the block editor

## Notes in Context

Notes appear in several contexts:

### On Resource Pages

Resources show their linked notes in the **Notes** section, providing context and documentation for files.

### In Groups

Groups can own notes (in **Own Entities**) or be related to notes. Owned notes typically document the group itself, while related notes provide cross-references.

### Search Results

Notes appear in global search results, searchable by title and text content.
