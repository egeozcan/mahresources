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

- Click **Edit Blocks** in the top-right corner of the block editor to enter edit mode.
- The button changes to **Done**. Click it to return to view mode. Focus goes back to **Edit Blocks**.
- Changes to block content are saved automatically. See each block type below for when.

On entering edit mode, focus goes to the handle of the block you were looking at, without scrolling. On a note with no blocks, it goes to the **+ Add Block** button.

In edit mode the page shows a sticky bar under the site header, labelled "Note editing". It holds:

- **Editing**, the mode label.
- A one-line hint from medium screens up, except on touch screens: "Hover between blocks to insert · Ctrl Enter adds a block" (on a Mac, the Command symbol replaces Ctrl). From the 2xl breakpoint up, it starts with "Click a table or other widget to edit it · ". The hint gives way to the block toolbar while the toolbar is docked in the bar (see [The Block Toolbar](#the-block-toolbar)). Where the bar hint is not shown (below medium screens, and on touch screens), the wording for touch shows under **+ Add Block**: "Tap a table or other widget to edit it · Tap Add Block to insert".
- **Shortcuts**, which opens a list of the block editor's keys.
- **Always show block handles**, a toggle. Off, a block's handle is drawn only on the block you are working on or hovering. On, every handle is drawn. The setting is stored per account.
- **Done**.

Below the small breakpoint, **Always show block handles** and **Shortcuts** move into a **More** menu in the bar.

The editor lays out blocks the same way in both modes, so entering edit mode does not move them. Text blocks look like their rendering, and headings, to-dos and widgets keep the view's size and spacing.


### Saving

Every change to a block shows its state in the sticky bar and in the block's gutter: Saving, All changes saved, or Not saved with a reason. A save that fails because the server was busy or the network dropped is tried again on its own, then shown as Not saved. A failed block shows an error line with **Retry**, **Copy text** (for text, heading and to-do blocks) and **Discard changes**. **Done** does not leave while a save has failed. Retry it, or discard the change.

**Discard changes** asks for confirmation, then puts the block back to the version last saved on the server. The confirmation also offers **Copy text**, so you can keep what you typed before it goes.

Text typed into a text, heading or to-do block is also kept as a draft in this browser's local storage while it is unsaved. If you reload or the page crashes before the save lands, the block offers **Restore**, **Copy text** and **Dismiss** the next time you open the note. If the block changed on the server in the meantime, **Restore** is not offered, so it cannot overwrite the newer version; copy the text instead. A draft is removed when its save succeeds, when you discard it, and when you log out. Drafts older than 30 days, or belonging to another account, are removed when a note opens. Anyone using the same browser profile while you are logged in can read a draft, so on a shared machine log out when you finish.

Table, calendar and plugin blocks hold some fields that are sent only when you submit them, such as a new calendar event. If such a field has text in it, the block shows a hollow dot ("Not submitted"), the first **Done** stays in edit mode and moves focus to the field, and a second **Done** leaves without it. These fields are not drafted, so a crash loses them.

Two tabs editing the same block do not merge. The last save wins.

### Block Types

The block editor supports ten built-in block types. Plugins can register additional types.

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
| **App** | A small web page that can read and write the note's data |

### Adding Blocks

In edit mode, every gap between blocks is an insertion point, and so are the gap above the first block and the **+ Add Block** button below the last.

- **Hover between two blocks.** A line and an **Add block** button appear. Click anywhere on the gap to open the picker. Next to the block you are working on, a **+** mark in the gutter shows where a gap is, even at rest. On a touch screen the button shows in the two gaps next to the block you tapped.
- **Click + Add Block** at the bottom of the list to add at the end.
- **Press Ctrl/Cmd + Enter** in a text, heading or to-do field, or on a block's handle, to insert below that block. **Ctrl/Cmd + Shift + Enter** inserts above it. The block menu's **Insert above...** and **Insert below...** do the same.
- **Type `/`** in an empty text block. The block you choose replaces the empty text block. Escape closes the picker and types the slash.

All of these open the same picker, a small dialog with a search field ("Type to find a block") over a list of block types in groups: Write, Media & links, Data, Build and Plugins. Focus stays in the search field.

| Key | Action |
|-----|--------|
| Type | Filter the list. Matches on the label rank first, then the type name and the description. A filter with no match says so. |
| Up / Down arrow | Move through the list |
| Enter | Add the highlighted type |
| Escape | Close the picker and return focus to what opened it |
| Tab, Shift + Tab | Close the picker and move focus like Escape |

Clicking outside the picker closes it and adds nothing. The picker lists only the types this note may add.

The new block is added next to the one you chose. For a text, heading or to-do block, focus goes to its field. For any other type, focus goes to the block's handle. A new table, calendar, gallery, references, spreadsheet, plugin or app block opens already in its edit UI.

### Editing Block Content

Each block type has its own editing interface:

**Text blocks**: A Markdown source editor laid out like the block's rendering, with @-mention and shortcode autocomplete and a formatting toolbar ([The block toolbar](#the-block-toolbar)). The editor shows source, so shortcodes and images appear as text until you click **Done**. Changes save 500 ms after you stop typing. See [Editing Descriptions](./editing-descriptions.md#text-blocks).

**Heading blocks**: A text field in the heading's own size, so it is as tall as when it is read. Set the level (H1-H6) from the block menu's **Heading level** items, from the block toolbar, or with the chip that shows the current level (for example **H2**) in the sheet's right margin beside the heading you are working on. The chip opens the block menu at the level items. It is hidden on screens narrower than the small breakpoint. A heading holds one line: pasted line breaks become spaces. While it has text, a heading field is exposed to screen readers as a heading, so heading navigation works in edit mode too. An empty one exposes none.

**Divider blocks**: No content to edit - displays as a horizontal line.

**Widgets** (table, calendar, gallery, references, plugin and app blocks): In edit mode a widget shows its view, the same as outside edit mode, until you work on it. Click it, or focus its **Edit** button and press Enter. The button reads "Edit" plus the block type, for example **Edit table**, and its accessible name adds the position, for example "Edit table block 3". It is drawn above the block while the block is active, hovered or focused, or when **Always show block handles** is on, and is visually hidden otherwise. The block menu's **Edit block** does the same. Activating a widget shows its edit UI and keeps the block's top where it was on screen. Clicks on links, buttons and fields inside the view do not activate it.

A **spreadsheet** is the exception: its grid is editable as soon as edit mode starts. Activating it adds its toolbar and linking controls.

- A widget you are not working on goes back to its view when another block becomes the one you are working on, unless it has a change that is unsaved or failing to save. Then it stays open.
- A plugin block or an app block stays in its edit UI once activated, until you click **Done**. Their edit UIs hold drafts the editor cannot see, so they are never closed for you.
- Hovering a plugin block loads its edit UI ahead of time, so activating it does not show a loading state.
- A block you just added is already active.

**Gallery blocks**: Click the add button to open the entity picker, then browse or search for resources to include. Selected resources display as thumbnails.

**References blocks**: Click the add button to open the entity picker, then browse or search for groups to reference. Selected groups display as linked cards.

**Todos blocks**:
- Edit item labels in place. Items keep the view's checkbox and spacing.
- **Enter** splits the item at the caret into a new, unchecked item below. On an empty last item, Enter leaves the list and adds a text block below.
- Pasting several lines into an item makes an item of each line.
- **Backspace** in an empty item removes it and puts the caret at the end of the item before. In the first item of a longer list it does nothing. In a list with one empty item it deletes the block, if the note has other blocks.
- **+ Add item** and the remove (**x**) buttons show on the block you are working on or hovering. They are pointer shortcuts and are not tab stops: use Enter and Backspace from the keyboard.
- Items left blank are dropped when you click **Done**.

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

### The Block Handle and Menu

Each block has a handle, a six-dot button in the gutter to its left. It is drawn in full on the block you are working on, on the block you hover, and on every block when **Always show block handles** is on. Otherwise it is visually hidden but still focusable and named for screen readers ("Actions for block 2, Heading"), so every block can be reached from the keyboard. All handles share one tab stop, which follows focus and clicks. A divider has its own, because it has nothing else to focus. On a touch screen, tap a block to show its handle.

Click the handle, or press Enter, Space, Down arrow (first item) or Up arrow (last item) on it, to open the block menu. Shift+F10 or the ContextMenu key opens it from the handle, from a heading or to-do field, or from a text block's editor. It does not open from inside a widget's body.

| Menu item | Action |
|-----------|--------|
| **Move up**, **Move down** | Move the block one place. The menu stays open, so repeating moves the block further. The first block's **Move up** and the last block's **Move down** are dimmed and do nothing. |
| **Insert above...**, **Insert below...** | Open the [picker](#adding-blocks) for a new block next to this one |
| **Edit block** | Activate a widget and move focus into its edit UI. For a text, heading or to-do block, move focus to its content. |
| **Formatting toolbar** | Text blocks only. Move focus to the block's formatting toolbar. |
| **H1** to **H6** (group **Heading level**) | Headings only. Set the level. The current level is checked. |
| **Delete block** | Ask for confirmation, then delete the block |

In the menu, Up and Down arrow move between items, Home and End go to the first and last, Escape closes it and returns focus to the handle, and Tab closes it and continues from the handle.

### Reordering Blocks

- Use **Move up** and **Move down** in the block menu, or
- press **Alt+Up** or **Alt+Down** in a block's field or on its handle. The block moves and keeps focus. Alt+Shift+Up and Alt+Shift+Down are left to the browser in every field. On ChromeOS, where Alt+Arrow is taken, use the menu.

### Deleting Blocks

1. Enter edit mode.
2. Open the block's menu and choose **Delete block**, or press **Backspace** in an empty heading or text block.
3. For **Delete block**, confirm in the dialog that appears.

After **Delete block**, focus goes to the handle of the block now in that position, or of the last block if the deleted one was last, or to **+ Add Block** if no block remains.

Backspace in an empty heading or text block deletes it with no dialog and puts the caret at the end of the block before, or at the start of the next block if the deleted block was first. A held key deletes one block, and a note's only block stays.

:::warning

A deletion cannot be undone once it is made.

:::

### The Block Toolbar

The block toolbar appears for the block you are working on when it is a text or heading block. It floats in the gap above the block and moves no block.

- **Text blocks**: **Bold**, **Italic**, **Link**, **Heading**, **Bulleted list**, **Numbered list** and **Code**, with the same effect as in [Editing Descriptions](./editing-descriptions.md#toolbar). The buttons format the block's editor and leave focus in it.
- **Heading blocks**: a group of **H1** to **H6** buttons that sets the level.

When a tall block is scrolled so its top edge is under the sticky bar, the toolbar docks in the bar and returns to the block when you scroll back.

The toolbar is one tab stop. Tab from a block's handle goes to the toolbar first, then to the editor. **Alt+F10** in a text block moves focus to its toolbar, or to the level buttons in a heading, and **Escape** returns focus to where it was. Where Alt+F10 is taken (GNOME) or needs Fn (a Mac laptop), use **Formatting toolbar** in the block menu.

### Keyboard Reference

The **Shortcuts** button in the sticky bar lists the same keys. **Ctrl/Cmd** is Command on a Mac.

| Key | Where | Action |
|-----|-------|--------|
| Shift+Tab | In a block's editor | Move back one stop at a time, through the block's toolbar (or a to-do's checkbox), to the block's handle. Enter there opens the block's menu. |
| Escape | In a heading, a to-do item or a text editor | Move to the block's handle. In a text block with selected text, or with an autocomplete open, press it twice. |
| Shift+F10, ContextMenu | On a handle, in a heading or to-do field, or in a text editor | Open the block menu. Escape returns focus to the field. |
| Ctrl/Cmd + Enter | In a text, heading or to-do field, or on a handle | Open the picker to insert below |
| Ctrl/Cmd + Shift + Enter | The same | Open the picker to insert above |
| Enter | In a heading | Add a text block below, with the caret in it, wherever the caret was |
| Enter | In a to-do item | Split the item at the caret. On an empty last item, leave the list for a text block below. |
| Backspace | In an empty heading, text block or to-do item | Delete it and put the caret at the end of the block or item before |
| `/` | In an empty text block | Open the picker; the type you choose replaces the block |
| Alt+Up, Alt+Down | In a field or on a handle | Move the block |
| Alt+F10 | In a text block or heading | Move to the block toolbar |

In a spreadsheet cell, the grid's own keys apply and Ctrl/Cmd + Enter opens no picker.

Arrow keys cross from one block's editor to the next, including into a text block whose editor is not yet created, and a to-do or heading field walks wrapped lines before leaving.

### Text Blocks and the Rendering

In edit mode a text block keeps its rendering on screen until its editor is ready, and the editor is created only for blocks near the viewport (about 1000 px). A text block whose source would be noticeably taller than its rendering (more than a few pixels) stays rendered, so the page does not jump. An empty block always shows its editor. Click a held block to open its editor with the caret where you clicked. Focusing it with Tab, the arrow keys or the block menu opens it too. These keys also reach a block whose editor does not exist yet, and create it. While a text block waits, links and buttons inside its rendering are display-only: they are skipped by Tab, and clicking one opens the block's editor instead.

When the source is much shorter than the rendering it replaced (more than 48 px), the block keeps the rendering's height while you type and shows the caption "Rendered output (shortcodes, images) shows after Done". When focus leaves the block, it gives up the extra height if that is more than one line (28 px).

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
- If you clear the Description, that text block is emptied and the Description takes the text of the next text block with text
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
