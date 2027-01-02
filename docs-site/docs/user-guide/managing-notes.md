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
| `customDetailBody` | HTML template in the main column of the note detail page, before the built-in lists |
| `customRelatedEntities` | HTML template replacing the Groups and Resources panels of the detail page |
| `customSidebarFooter` | HTML template at the bottom of the detail page sidebar |
| `customCardFooter` | HTML template at the bottom of note cards, below the tags |
| `customCalendarEntry` | HTML template that replaces a note's linked name on a day of the calendar view |
| `customListHeader` | HTML template rendered at the top of note list pages filtered to this one type |
| `customListFooter` | HTML template rendered at the bottom of note list pages filtered to this one type, below the results |
| `customListEmpty` | HTML template shown when a list filtered to this one type matches nothing |
| `customFormGuide` | HTML template above the forms that create or edit a note of this type |
| `customShareHeader` | HTML template replacing `customHeader` on the public share page |
| `customShareFooter` | HTML template at the bottom of the public share page |
| `applyTemplatesToShares` | Render this type's `customShareHeader` (or `customHeader` when it is empty), `customShareFooter` and `customCSS` on public `/s/<token>` share pages |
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
- Double-click a text block or a heading while you are reading the note. Edit mode starts with the caret at the start of the block you double-clicked. The double-click's word selection is cleared. These blocks show "Double-click to edit" as a tooltip. A double-click on a link, button, form field, label, disclosure summary, embedded frame, editable element, interactive shortcode or editable `[meta]` value, or on an element with a `tabindex` or the button role, keeps its own behaviour and does not enter edit mode. Other block types do not respond to a double-click. In edit mode a double-click does nothing extra.
- On a note with no blocks, click **Start writing**. It enters edit mode, adds a text block and puts the caret in it. See [Empty notes](#empty-notes).
- The button changes to **Done**. Click it to return to view mode. Focus goes back to **Edit Blocks**.
- Changes to block content are saved automatically. See each block type below for when.

When you enter edit mode with the **Edit Blocks** button, focus goes to the handle of the block you were looking at, without scrolling. On a note with no blocks, it goes to the **+ Add Block** button.

In edit mode the page shows a sticky bar under the site header, labelled "Note editing". It holds:

- The save status. It reads "Editing" until the first save, then "Saving…" while a save is running and "All changes saved" with the clock time when every save has finished. See [Saving](#saving).
- A one-line hint from medium screens up, except on touch screens: "Hover between blocks to insert · Ctrl Enter adds a block" (on a Mac, the Command symbol replaces Ctrl). From the 2xl breakpoint up, it starts with "Click a table or other widget to edit it · ". The hint gives way to the block toolbar while the toolbar is docked in the bar (see [The Block Toolbar](#the-block-toolbar)). Where the bar hint is not shown (below medium screens, and on touch screens), the wording for touch shows under **+ Add Block**: "Tap a table or other widget to edit it · Tap Add Block to insert".
- **Shortcuts**, which opens a list of the block editor's keys. See [Keyboard Reference](#keyboard-reference).
- **Always show block handles**, a toggle. Off, a block's handle is drawn only on the block you are working on or hovering. On, every handle is drawn. The setting is stored per account. On a touch screen, and when the browser forces colors, the page also says so under **+ Add Block**.
- **Done**.

Below the small breakpoint, **Always show block handles** and **Shortcuts** move into a **More** menu in the bar.

The editor lays out blocks the same way in both modes, so entering edit mode does not move them. Text blocks look like their rendering, and headings, to-dos and widgets keep the view's size and spacing.

### Empty notes

A note with no blocks shows a line instead of the blocks: "This note has no content yet." when it has no Description, or "No blocks yet." when it has one (the Description shows above it, see [The Description Lead](#the-description-lead)). While you are reading, the line has a **Start writing** button. It enters edit mode, adds a text block and puts the caret in it. If the note has a Description, the new block starts with its text. Printable keys you type while the block is being added are kept and typed into it, and Escape, Tab or a click drops them. In edit mode the line reads "Add a block below to get started." and **+ Add Block** is the way in.

### Saving

Edit mode shows every block's save state in the sticky bar and in the block's gutter.

**In the bar**

| Text | Meaning |
|------|---------|
| Editing | Nothing has been saved since you entered edit mode |
| Saving… | A block has had unsaved or unanswered changes for more than 0.4 s |
| 1 block not submitted | A block has a field you typed into or changed but have not submitted yet (see Not submitted fields below). Failures and saves in progress take precedence. |
| All changes saved · 14:32 | Every save has finished. The time is when the last one did. |
| Couldn't save 2 blocks | One or more blocks failed to save. The text is a button that scrolls to the first failed block and focuses its **Retry**. A **Retry** button beside it retries every failed block. |

**In the gutter**, under the block's handle: an amber dot once the block's changes have waited more than 0.4 s to be saved, a check for 2 s after a save lands, a hollow dot when the block is "Not submitted" (see below), and a red rule while the block's last save failed. A state save, such as ticking a to-do or sorting a table, shows a failure on the block in view mode too.

**Retries.** A save that fails with a network error, a 408, a 429 or a 5xx response is tried again on its own after 2 s, and once more after 10 s (a 429 with a `Retry-After` header waits that long, up to 60 s; a longer wait shows the failure at once). The block shows "Retrying…" meanwhile. Any other failure shows at once. A failed block is also retried when the browser comes back online and when the tab becomes visible again. **Done** does not wait for a scheduled retry: it retries failed blocks once at once.

**A failed block** shows a red line, "Not saved." and the reason, with these buttons:

- **Retry** sends the newest content again.
- **Copy text** copies what you typed: the text of a text or heading block, one line per item for a to-do list, the content as JSON for other types. It shows only while the block holds unsaved content.
- **Discard changes** shows only in edit mode. It asks for confirmation, and the dialog also offers **Copy text** when there is unsaved content. On confirming, the block goes back to the version last saved on the server. If that version cannot be loaded, the block stays failed and keeps your text.

A 401 reads "You're signed out. Sign in again in another tab, then Retry", and a 403 reads "You can't edit this note any more". **Done** does not leave while a block is failed: the bar reads "Not saved: block N. Retry or discard changes on the block." and focus goes to that block's **Retry**.

A failure to add, move or delete a block shows in a banner above the blocks instead, with **Try again** where it can be repeated.

**Local drafts.** Text typed into a text, heading or to-do block is also kept as a draft in this browser's local storage while it is unsaved (written 500 ms after the first unsaved edit, and when the page is hidden or closed). A draft over 256 KiB is not kept. If you reload or the page crashes before the save lands, the block shows "Unsaved text from your last visit" with **Restore**, **Copy text** and **Dismiss** the next time you open the note. If the block changed on the server in the meantime, **Restore** is not offered, so it cannot overwrite the newer version; copy the text instead. A draft is removed when its save succeeds, when you discard or dismiss it, and when you log out. Drafts older than 30 days, or belonging to another account, are removed when a note opens. Anyone using the same browser profile while you are logged in can read a draft, so on a shared machine log out when you finish.

**Not submitted fields.** Table, calendar and plugin blocks hold some fields that are sent only when you submit them, such as a new calendar event. In a plugin block every `input`, `textarea`, `select` and editable element counts. In a table or calendar a field counts when it is inside a form or has a name. A field marked `data-no-unsaved`, or inside an element marked so, never counts. Once you type into or change such a field in edit mode, the block shows a hollow dot ("Not submitted") until it next saves. The first **Done** stays in edit mode and moves focus to the field, and a second **Done** leaves without it. These fields are not drafted, so a crash loses them.

**Leaving the page.** When you close, reload or leave the page, edits that have not been sent yet are sent as it goes. The browser asks you to confirm leaving only while one of these holds:

- a block failed to save, or is marked "Not submitted";
- a save has been running for more than 2 s;
- you edited a block while an earlier save of it was still running;
- you have unsent edits and the browser is offline;
- the unsent edits add up to more than 60 KiB, close to the 64 KiB a closing page may send.

Otherwise the page leaves without a prompt.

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

- **Hover between two blocks.** A line and an **Add block** button appear. Click anywhere on the gap to open the picker. Next to the block you are working on, a **+** mark in the gutter shows where a gap is, even at rest. On a touch screen the button shows in the two gaps next to the block you tapped. The button is not a tab stop: from the keyboard, use the chords below or the block menu.
- **Click + Add Block** at the bottom of the list to add at the end.
- **Press Ctrl+Enter** (⌘+Enter on a Mac) in a text, heading or to-do field, or on a block's handle, to insert below that block. **Ctrl+Shift+Enter** (⌘+Shift+Enter) inserts above it. The block menu's **Insert above...** and **Insert below...** do the same. In a spreadsheet cell the chords open no picker.
- **Type `/`** in an empty text block. The block you choose replaces the empty text block. Escape closes the picker and types the slash.

All of these open the same picker, a small dialog with a search field ("Type to find a block") over a list of block types in groups: Write, Media & links, Data, Build and Plugins. Focus stays in the search field. Each entry has an icon, a name and a one-line description. The picker lists only the types this note may add.

| Key | Action |
|-----|--------|
| Type | Filter the list. A name that starts with what you typed ranks first, then a word in the name, then the name containing it, then the type identifier, then the description. The groups reorder to put the best match first. A filter with no match says so. |
| Up / Down arrow | Move through the list, wrapping at the ends |
| Home / End | Go to the first or last match |
| Enter | Add the highlighted type |
| Escape | Close the picker and return focus to what opened it |
| Tab, Shift + Tab | Close the picker and move focus like Escape |

Clicking outside the picker closes it and adds nothing.

The new block is added next to the one you chose. For a text, heading or to-do block, focus goes to its field. For any other type, focus goes to the block's handle. A new table, calendar, gallery, references, spreadsheet, plugin or app block opens already in its edit UI. A new heading starts at level H2. Printable keys you type after choosing a type, before the new block has focus, are kept and typed into it.

### Editing Block Content

Each block type has its own editing interface:

**Text blocks**: A Markdown source editor laid out like the block's rendering, with @-mention and shortcode autocomplete and a formatting toolbar ([The block toolbar](#the-block-toolbar)). The editor shows source, so shortcodes and images appear as text until you click **Done**. Changes save 500 ms after you stop typing. See [Editing Descriptions](./editing-descriptions.md#text-blocks).

**Heading blocks**: A text field in the heading's own size, so it is as tall as when it is read. A new heading is level H2. Set the level (H1-H6) from the block menu's **Heading level** items, from the **H1** to **H6** buttons in the block toolbar, or with the chip that shows the current level (for example **H2**) in the sheet's right margin beside the heading. The chip opens the block menu at the level items. It is not drawn while the heading's level buttons are showing in the toolbar, nor on screens narrower than the small breakpoint. A heading holds one line: pasted line breaks become spaces. **Enter** adds a text block below. Changes save 500 ms after you stop typing, and when focus leaves the field. While a heading has text, its field is exposed to screen readers as a heading, so heading navigation works in edit mode too. An empty one exposes none.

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
- Label changes save 500 ms after you stop typing, and when focus leaves the item. A checkbox saves when you tick it, in edit mode and in view mode.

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
2. Open the block's menu and choose **Delete block**, or press **Backspace** in an empty heading or text block, or in the only item of an empty to-do list.
3. For **Delete block**, confirm in the dialog that appears.

After **Delete block**, focus goes to the handle of the block now in that position, or of the last block if the deleted one was last, or to **+ Add Block** if no block remains.

Backspace in an empty heading, text block or one-item to-do list deletes it with no dialog and puts the caret at the end of the block before, or at the start of the next block if the deleted block was first. A held key deletes one block, and a note's only block stays.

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

The **Shortcuts** button in the sticky bar opens a list of the same keys. Escape or a click outside closes it. Where a key below says Ctrl, a Mac uses Command (⌘), and the list shows the key for your platform.

| Keys | What they do |
|------|--------------|
| `Shift+Tab` | Reach the block's handle from its editor; `Enter` there opens its menu. |
| `Shift+F10`, `ContextMenu` | Open the block's menu from inside it. |
| `Ctrl+Enter`, `Ctrl+Shift+Enter` | Open the insert picker below or above the block, then `Enter` adds the type you found. |
| `Enter` | In a heading, add a text block below. In a to-do item, split it or start a new one. |
| `Backspace` | In an empty heading, text block or to-do item, delete it and go back one. |
| `/`, `Escape` | In an empty text block, open the picker to change its type; Escape types the slash instead. |
| `Alt+Up`, `Alt+Down` | Move the block up or down. |
| `Alt+F10`, `Escape` | Reach the block's toolbar; Escape comes back. |
| `Escape` | Move from a block to its handle. |

More about these keys:

- The first key of the insert chords is Ctrl on Windows and Linux and Command on a Mac. They work in a text, heading or to-do field and on a block's handle; the block menu's **Insert above...** and **Insert below...** do the same.
- `Enter` in a heading adds a text block below, wherever the caret is. In a to-do item it splits the item at the caret; on an empty last item it leaves the list for a text block below. Pasting several lines into an item makes an item of each.
- `Backspace` in an empty item deletes it and puts the caret at the end of the one before. A held key deletes one, and a note's only block stays.
- On ChromeOS, use **Move up** and **Move down** in the block's menu, since `Alt+Up` and `Alt+Down` are taken.
- Where `Alt+F10` is taken (GNOME) or needs Fn (a Mac laptop), the menu's **Formatting toolbar** item does the same for a text block. In a heading, `Alt+F10` reaches the level buttons and the menu has no such item.
- In a text block with selected text, or with an autocomplete open, press `Escape` twice to reach the handle.

Other keys:

- `Alt+Shift+Up` and `Alt+Shift+Down` are left to the browser in every field.
- In a spreadsheet cell, the grid's own keys apply and `Ctrl+Enter` opens no picker.
- Arrow keys cross from one block's editor to the next, including into a text block whose editor is not yet created, and a to-do or heading field walks wrapped lines before leaving.
- The picker's keys are under [Adding Blocks](#adding-blocks), and the block menu's under [The Block Handle and Menu](#the-block-handle-and-menu).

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

### The Description Lead

The note's Description is drawn as the first section of the sheet, above the blocks, when the note has no text block. This is the lead. It is the same text the first text block shows once there is one.

- On the note detail page the lead is editable in place: double-click it to open the Description editor, as in [Editing Descriptions](./editing-descriptions.md#editing-in-place). The wide display page shows it in larger type and does not edit it.
- A note with no Description shows the lead as a small, muted "No description" line, above the [empty note](#empty-notes) line when it has no blocks. Double-click it to add a Description.
- If the note's type has a custom description template, that template renders above the blocks and there is no lead.
- The **Show Descriptions** preference in the settings menu hides the lead on the detail page.
- Once the note has a text block, the lead is gone. When you add the first text block in edit mode, the lead stays on screen while its own editor is open and goes when that editor closes. An open lead editor is saved before the block is added, so the new block starts with what you typed. If that save fails, the editor stays open with its message and the block is still added.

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
