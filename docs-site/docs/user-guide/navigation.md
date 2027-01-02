---
sidebar_position: 1
---

# Navigation

Mahresources uses a top navigation bar, sidebar filters, and keyboard shortcuts across all pages.

## Top Navigation Bar

The navigation bar appears at the top of every page.

### Desktop View

On larger screens, the navigation displays as a two-tier horizontal menu:

**Main menu links:**
- **Dashboard** - Overview and recent activity
- **Notes** - Text notes and documentation
- **Resources** - File uploads and management
- **Tags** - Labels for categorization
- **Groups** - Hierarchical organization
- **MRQL** - MRQL query language interface

**Admin dropdown** (click to expand):
- **Overview** - Admin dashboard
- **Queries** - Saved database queries
- **Categories** - Group type definitions
- **Resource Categories** - Resource classification types
- **Relations** - Group-to-group relationships
- **Relation Types** - Relationship type definitions
- **Note Types** - Note type definitions
- **Template Partials** - Reusable category-template snippets
- **Export** - Group export jobs
- **Import** - Group import jobs
- **Shares** - Public note shares
- **Settings** - Runtime system settings
- **Downloads** - Stored history of background downloads, with retry and delete
- **Logs** - System activity log viewer
- **Users** - User account administration (admin only, or when auth is disabled)

With authentication enabled, the Admin dropdown is visible to editors and admins only, and the Users entry inside it is admin-only.

**Plugins dropdown** (appears when the plugin system is enabled: for admins, or when auth is disabled, and for anyone else who can reach at least one plugin page listed in navigation):
- **Manage Plugins** - Plugin enable/disable and settings (admin only, or when auth is disabled)
- One section per plugin, headed by the plugin's label, listing the pages it offers in navigation. When the sections hold more than 12 pages between them, a filter field appears above the plugin sections.
- **All plugin pages** - Opens `/plugins`, a directory of every plugin you can reach and its pages

Each plugin page shows a breadcrumb (Home › Plugins › plugin › page, with the parent page before the page for a page that has one), its title and description, and, when the plugin has two or more entries (listed pages, links and its documentation), a row of links to them (the page strip). See [Plugin Hooks, Injections, Pages & Menus](../features/plugin-hooks.md) for how plugins declare pages.

The currently active section is highlighted in bold. If the current page belongs to the Admin dropdown, the dropdown button is also highlighted.

### Mobile View

On smaller screens, the navigation collapses into a hamburger menu. Tap the menu icon to reveal a dropdown list of all sections. Its Plugins section holds the same plugin groups as the desktop Plugins dropdown, with the same filter field when they hold more than 12 pages, followed by **All plugin pages**.

### Settings

The gear icon in the top-right corner opens a settings dropdown with display preferences:

- **Show Descriptions** - Toggle whether entity descriptions appear in list views
- **Show Hover Previews** - Toggle the popover preview shown when you hover or focus a group, resource, or note link. On by default. The preview reuses the entity type's Custom Avatar, and its Custom Hover Card template when set, falling back to Custom Summary. The preview is dismissible (Escape), hoverable, and keyboard-accessible. A tap on a touch screen opens the link and no preview. After a click or a key press, no preview opens until the mouse moves again.

- **Single-key viewer shortcuts** - On by default. When off, the image viewer ignores every shortcut that is a single letter, digit, comma, period, angle bracket or Space: E, H, T, S, U, P, `,` `.` `<` `>`, 1-9, the quick-tag keys and Space for the next item. Arrow keys, Page Up/Down, Enter (fullscreen), F2, Escape, Ctrl/Cmd + Z (undo) and every on-screen button keep working. Use it if a speech-input or screen-reader key conflicts with the letter shortcuts. See [Lightbox](#lightbox).

All three toggles are saved to your account, so they persist across devices and sessions.

### Account Menu

With authentication enabled, an account menu sits to the right of the gear icon, labelled with the signed-in username. It contains:

- The account's role
- **Account** - Opens `/account`
- **Sign out** - Ends the session

The menu appears only when a real account is signed in, so it is absent when authentication is disabled.

## Global Search

Open the search dialog by clicking **Search** in the header or pressing **Cmd+K** (macOS) / **Ctrl+K** (Windows/Linux).

![Global search modal showing results](/img/global-search.png)

Type at least 2 characters. Results appear as a flat list ranked by relevance, each showing a type badge (Resource, Note, Group, Tag, etc.), the item name, and a description preview.

When what you typed is a valid MRQL query, a pinned **Run MRQL query** row appears above the results and opens it in the `/mrql` editor. When more matches exist than are shown, a trailing **See all N results** row appears and opens `/search`, which groups every match by entity type. Both rows are reachable with the same arrow keys and Enter.

### Keyboard Navigation

| Key | Action |
|-----|--------|
| Arrow Up/Down | Move through results |
| Enter | Open selected result |
| Escape | Close search dialog |

Results are cached server-side for 60 seconds. The default result limit is 20 (server max: 50). The frontend requests 15 by default.

## List Views

![Resource grid view with thumbnails and tag filters](/img/grid-view.png)

### Card Layout

Entity list views render each item as a card showing:

- Checkbox for bulk selection
- Name (links to detail page)
- Description preview
- Assigned tags (resources, notes, groups)
- Preview thumbnail (for resources)

`/resources/details` is the one entity list that renders a table instead. Its columns are Select, ID, Name, Preview, Size, Created, Updated, Original Name, and Original Location, plus a Custom column when the list is filtered to a single resource category whose Custom Cell template is set.

### Display Options

List views offer alternative display modes. Use the selector at the top of the list to switch between them.

**Resources:**
- **Thumbnails** (default) - Card grid with thumbnail previews
- **Details** - Full table with all columns
- **Simple** - Compact list with essential information
- **Timeline** - Chronological timeline view
- **[Calendar](../features/calendar-view.md)** - One month, each resource on the day of one of its dates

**Groups:**
- **List** (default) - Standard list view
- **Text** - Text-focused view
- **Tree** - Hierarchical tree visualization
- **Timeline** - Chronological timeline view
- **Calendar** - One month, each group on the day of one of its dates

**Notes, Tags, Categories, Queries:**
- **List** (default) - Standard list view
- **Timeline** - Chronological timeline view
- **Calendar** - Notes only. One month, each note on the day of one of its dates

### Sidebar Filters

The sidebar on list pages contains filter controls:

- **Popular Tags** - Quick-filter buttons for frequently-used tags
- **Sort Options** - Multi-column sort builder (see below)
- **Text Filters** - Search within name, description, etc.
- **Autocomplete Filters** - Filter by tags, groups, or owner
- **Date Filters** - Filter by creation or modification date
- **Dimension Filters** - Filter images by width/height (resources only)

Click **Search** to apply. The URL updates to reflect your filters, so you can bookmark or share filtered views.

Below 900px the sidebar collapses behind a **Filters and details** disclosure placed above the results. Open it to reach the filters.

### Multi-Sort Builder

The sort options section in the sidebar contains a multi-column sort builder:

1. Click **+ Add Sort** to add a sort criterion
2. Select a column from the dropdown (available columns depend on the entity type)
3. Choose ascending or descending direction
4. Add more criteria -- the first criterion is primary; subsequent criteria break ties
5. Reorder criteria with the up/down arrows
6. Remove criteria with the remove button

Sort by metadata values by selecting the **Custom Property** option and entering a JSON key name (e.g., `priority`). The sort builder initializes from URL query parameters, so bookmarked sorted views restore the sort criteria on page load.

### Pagination

When results exceed a single page, pagination controls appear at the bottom:

- **Previous/Next** arrows for sequential navigation
- **Page numbers** for direct access to specific pages
- Current page is highlighted

## Detail Views

### Page Header

Every detail page includes:

- **Breadcrumb** - Navigate back to the list view
- **Entity Name** - Inline editable by clicking (changes save automatically)
- **Action Buttons** - Edit, Delete, or entity-specific actions
- **Timestamps** - Created and Updated dates in the sidebar

### Main Content Area

- **Description** - Full text, with expandable sections for long content
- **Related Entities** - Connected items (notes on a resource, resources in a group, etc.)
- **Entity-Specific Data** - Metadata, file info, or type-specific content

### Sidebar

- **Owner** - The group that owns this entity
- **Tags** - Assigned tags (inline editable)
- **Metadata** - Custom key-value pairs
- **Quick Actions** - Entity-specific operations

### Related Entity Sections

Related entities appear in expandable sections:

- **Own Entities** (for groups) - Items directly owned by this group
- **Related Entities** (for groups) - Items associated but not owned
- **Relations** - Custom typed relationships to other groups

Each section includes:
- Thumbnails or previews where applicable
- A **See All** button that opens the full list
- A **New** button to create a related item

## Responsive Design

Navigation and page layout share one breakpoint, 900px.

- **900px and wider** - Horizontal navigation, with the sidebar open beside the content
- **Below 900px** - Hamburger menu, stacked layout, and the sidebar collapsed behind the **Filters and details** disclosure above the results

## Keyboard Shortcuts

### Global

| Shortcut | Context | Action |
|----------|---------|--------|
| Cmd/Ctrl + K | Any page | Open/close global search |
| Cmd/Ctrl + Shift + D | Any page | Open or close the Jobs panel |
| Cmd/Ctrl + V | Any page with upload context | Open paste upload modal (requires group/note detail page, or list filtered by owner) |
| Escape | Any page | Close dialogs, dropdowns, modals, and inline editors |

### Global Search

| Shortcut | Action |
|----------|--------|
| Arrow Up / Arrow Down | Move through results |
| Enter | Open selected result |
| Escape | Close search dialog |

### List Views (Bulk Selection)

| Shortcut | Action |
|----------|--------|
| Click checkbox | Toggle single item selection |
| Shift + Click | Select range from last-clicked to current item |
| Right-click | Range select/deselect from last-selected to right-clicked item |
| Space | Toggle selection on items within a text selection range |
| Shift + Submit (on delete) | Bypass the confirmation dialog |

### Lightbox

| Shortcut | Action |
|----------|--------|
| Arrow Left / Arrow Right | Previous/next image (while a video has focus, they seek it instead) |
| Page Up / Page Down | Previous/next image, also from a focused video or the tag search |
| Space | Next image. While an audio or video player has focus, Space is the player's own play/pause instead |
| Enter | Toggle fullscreen (adds all tags while a tag collection is open) |
| E or F2 | Toggle info panel |
| T | Toggle the Edit Tags panel |
| Double-click | Toggle native resolution zoom |
| Ctrl + Scroll | Zoom toward cursor position |
| 1-9 | Toggle tag slot on active tab, or open a slot holding several tags (requires the Edit Tags panel open) |
| Alt + arrow | With a filled QUICK slot's button focused: move it to the next slot that way, swapping with a filled one |
| A-L, Enter | With a tag collection open: toggle one of its tags (A-L), or add all of them (Enter) |
| Z / X / C / V / B | Switch to QUICK 1 / QUICK 2 / QUICK 3 / QUICK 4 / RECENT tab (requires the Edit Tags panel open) |
| R | Apply the previous image's tags (requires the Edit Tags panel open) |
| U or Cmd/Ctrl + Z | Undo the last tag change |
| S | Save the frame on screen as a new image (videos and animated images with frame controls; while a tag collection is open, S picks one of its tags instead) |
| P | Play or pause the audio, video or animated image. Also works while the native player has focus |
| `,` / `.` | Previous / next frame of a video or of an animated GIF, APNG or WebP (and of an animated AVIF where the browser can decode it). Pauses a playing video first. Does nothing on audio and on images that are not animated |
| `<` / `>` | Slower / faster playback speed of a video or audio file, one step in 0.25x, 0.5x, 0.75x, 1x, 1.25x, 1.5x, 2x. Does nothing on images |
| 0 | Focus tag editor |
| Escape | Close lightbox |
| Browser Back (button, Alt + Left, Cmd + [, mouse back button, phone back gesture) | Close lightbox and stay on the page |
| Browser Forward, after the lightbox was closed | Reopen the lightbox on the image it was closed on, if that image is still on the page |

Opening the lightbox adds a history entry, as running an MRQL query does, so any pages ahead of the current one in the browser's Forward history are dropped.

The media keys P, `,` `.`, `<` and `>` act only while keyboard focus is inside the viewer and not in a text field, the Info panel or the tag-confirmation prompt. They are ignored with Ctrl, Alt or Cmd held, so browser shortcuts stay intact (AltGr is allowed, because some layouts type `<` and `>` with it). `,` and `.` match the character the key types, so they work on layouts where `.` needs Shift. P ignores key repeat. They are also ignored while a tag collection is open and while the crop or a confirmation dialog is open. Each key repeats a button in the bottom bar, and the button's tooltip names the key. The Single-key viewer shortcuts setting under [Settings](#settings) turns them off, together with the other letter and digit shortcuts.

### Markdown Editor

| Shortcut | Action |
|----------|--------|
| Ctrl/Cmd + B | Bold |
| Ctrl/Cmd + I | Italic |
| Ctrl/Cmd + Shift + K | Insert a link |
| Ctrl/Cmd + Enter | Save (when editing a Description in place on a detail page) |
| Escape | Close the autocomplete popup; with none open, cancel an in-place edit |

Type `@` in a Description field or text block to search and link entities. See [Editing Descriptions](./editing-descriptions.md) and [Mentions](../features/mentions.md).

### Block Editor

In a note's edit mode (**Edit Blocks**), Ctrl/Cmd + Enter inserts a block below instead of saving. The full list is in [Keyboard Reference](./managing-notes.md#keyboard-reference), and under **Shortcuts** in the editor's bar.

| Shortcut | Action |
|----------|--------|
| Ctrl/Cmd + Enter, Ctrl/Cmd + Shift + Enter | Open the picker to insert a block below, or above |
| Alt + Up, Alt + Down | Move the block |
| Alt + F10 | Move to the block toolbar |
| Shift + F10 | Open the block menu |
| Shift + Tab | Move back, stop by stop, from a block's editor to its handle |
| Escape | Move from a block's field to its handle |

### Autocomplete Dropdowns

| Shortcut | Action |
|----------|--------|
| Arrow Up / Arrow Down | Navigate suggestions |
| Enter | Select highlighted item |
| Tab | Close dropdown and advance to next field |
| Backspace | Remove the last selected item when the input is empty |
| Comma | Commit the typed value |
| Escape | Close dropdown |

### Inline Editing

| Shortcut | Action |
|----------|--------|
| Enter | Save changes (single-line fields) |
| Escape | Cancel and revert |

## Lightbox

Click any image or media preview to open the lightbox viewer.

- **Navigate** - Arrow keys, swipe, or drag between images. The lightbox loads additional pages of results automatically as you browse.
- **Zoom** - Scroll wheel or pinch to zoom. Double-click to toggle native resolution.
- **Zoom Presets** - Click the zoom percentage indicator for presets (Fit, Stretch, 25%-500%) calculated from the image's native resolution.
- **Pan** - Drag or swipe to move around a zoomed image.
- **Info Panel** - View resource details (size, dimensions, type, timestamps, owner, category, counts, hash, and more) in a side panel without leaving the lightbox. Name and description are inline editable directly in the panel.
- **Video** - Play video files directly in the viewer. The bottom bar adds Play/Pause, Previous frame, Next frame and a speed menu. See [Viewer media formats](./managing-resources.md#viewer-media-formats-and-controls).
- **Audio** - Audio files open a card with the embedded cover art (a music note when the file has none), the file name, its owner group and the browser's player. The same panels and navigation work as for images. The card shows the hint "P play/pause · Space next item".
- **Animated images** - GIF, APNG, WebP and AVIF animations open playing, with Play/Pause. Where the viewer can decode the frames it also adds Previous frame, Next frame and a "Frame 4 / 48" counter.
- **Native player focus** - With a video or audio player focused, the arrow keys seek in it and Space plays or pauses it, as in any browser. Page Up and Page Down still move to the previous and next item. P, `,` `.` `<` `>` act on the focused player too.
- **Save Frame** - On a video, the **Save frame** button (or S) saves the frame on screen, paused or playing, as a new PNG resource named after the video and the timestamp, for example `Beach walk (frame 1:23.457)`. On an animated image with frame controls it saves the frame on screen, named after the image and the frame number, for example `Spinner (frame 3)`. It takes the video's owner, tags, resource category and the groups you can see. A card at the top of the viewer shows the captured frame with an **Open** link to the new resource. Saving the same frame twice links to the first copy instead of creating a duplicate. The video is not changed.
- **Fullscreen** - Enter fullscreen mode to hide all other UI.
- **Touch** - Pinch-to-zoom, swipe to navigate, two-finger pan.
- **Close** - Press Escape or click outside the image.

### Edit Tags Panel

The Edit Tags panel is a side panel in the lightbox for rapid tag assignment while browsing images.

The panel has five tabs:

| Tab | Key | Behavior |
|-----|-----|----------|
| QUICK 1 | Z | 9 manually assigned tag slots |
| QUICK 2 | X | 9 manually assigned tag slots |
| QUICK 3 | C | 9 manually assigned tag slots |
| QUICK 4 | V | 9 manually assigned tag slots |
| RECENT | B | Auto-populated with the 9 most recently used tags |

Total configurable capacity: 36 slots across the four QUICK tabs.

**Setup:**

1. Open the lightbox on any image
2. Open the panel with the **Edit Tags** button
3. On a QUICK tab, assign tags to the 9 slots -- each maps to a number key (1-9)
4. Slot assignments are saved to your account, so they follow you across browsers and devices

**Usage:**

- Press **Z/X/C/V** to switch QUICK tabs, **B** for RECENT
- Press **1** through **9** to toggle the tag in that slot on the active tab
- Click a tag slot button to toggle the tag
- A slot with several tags opens inline instead; see [Tag Collections](./managing-resources.md#tag-collections)
- Tags are applied or removed immediately via API calls
- Browse to the next image with arrow keys and continue tagging

**Rearranging slots:**

A QUICK slot, with one tag or several, can move to another slot or another QUICK tab. Nothing is lost: a move onto a slot that is already filled swaps the two.

- **Drag** a slot onto another slot. An empty slot shows **Move here**, a filled one shows **Swap**.
- **Drag** a slot onto another QUICK tab to put it in that tab's first free slot. When the tab is full, the slot swaps with its slot 9. The tab shows where the slot will land, for example **→ slot 3**.
- **Hold** a dragged slot over a QUICK tab for a moment to open that tab, then drop it on the slot you want.
- **Alt + arrow key** with a filled slot's button focused moves it one slot in that direction on the number-pad grid. Focus follows the slot. When there is no slot that way, the key is left to the browser, so on the left column Alt + Left is still the browser's Back.
- **Move to**, in the slot editor (the **+** on a slot), moves the slot without dragging: pick a slot number, or another QUICK tab.

Where a browser cannot drag, as on many touch screens, use **Move to**.

**Naming tabs and collections:**

- **Rename** a QUICK tab with the **Rename** button above its slots. Type a name and press **Enter**, or leave the field. **Escape** keeps the old name. The tab then shows the name instead of QUICK 1-4, and its key (**Z/X/C/V**) stays the same. Clear the name to go back to QUICK 1-4.
- **Name** a collection (a slot with two or more tags) in its slot editor (the **+** on the slot), in the **Name** field under the tag search. The slot then shows the name instead of its tags. Hovering the slot lists the name and the tags. The name moves with the slot, and is dropped when the slot is cleared. When a named collection drops to one tag, the slot shows that tag. The name comes back if the slot becomes a collection again.
- A name is up to 40 characters. Names are saved to your account with the slots. The RECENT tab and its slots cannot be named.
