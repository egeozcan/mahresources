{# with noteId= blocks= note= [leadDescription=true | leadDescriptionWide=true]. leadDescription renders the note's own Description as the sheet's first section (so a note with no text block shows one surface, not two); leadDescriptionWide does the same with the wide display page's larger prose. A note type's CustomDetailDescription template is never moved: the page renders it above the sheet, as before. #}
<div x-data="blockEditor({{ noteId }}, {{ blocks|json }})" class="block-editor relative" :class="{ 'show-handles': handlesAlways }" data-user-id="{% if currentUser %}{{ currentUser.UserID }}{% else %}0{% endif %}"{% if authEnabled %} data-auth-enabled{% endif %}>
    {# Text blocks rendered on the server for display; blockEditor.js reads them on init and refetches them after edits. #}
    <div hidden data-rendered-text-blocks>{% include "/partials/renderedTextBlocks.tpl" with note=note blocks=blocks %}</div>
    {# The mode bar: one row, 2.75rem tall in both modes. In edit mode it is a sticky labelled region under the site header (public/index.css, .note-mode-bar). The save status keeps today's wording; milestone 4 of docs/plans/2026-12-17-note-editing-ux.md changes it. #}
    <div class="note-mode-bar"
         data-note-mode-bar
         @keydown.escape="closeShortcuts()"
         @click.outside="shortcutsOpen = false"
         :class="{ 'is-editing': editMode }"
         :role="editMode ? 'region' : null"
         :aria-label="editMode ? 'Note editing' : null">
        <div x-show="editMode" x-cloak class="note-bar-status text-xs text-stone-600 font-sans flex items-center gap-1.5 min-w-0" data-testid="note-bar-status">
            {# Ordinary text, not a live region: "All changes saved" is announced once per burst through the polite region instead, and Done's aria-describedby reads this when it takes focus. Exactly one of the two variants is in the DOM, so the id is never doubled. #}
            <template x-if="failedCount === 0">
                <span class="flex items-center gap-1.5 min-w-0">
                    <svg class="w-4 h-4 shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15.232 5.232l3.536 3.536M9 13l6.5-6.5a2.5 2.5 0 013.5 3.5L12.5 16.5 8 18l1-5z"/></svg>
                    <span id="note-save-status" data-testid="note-save-status" class="truncate" x-text="saveSummary">Editing</span>
                </span>
            </template>
            {# A failed save leads with the warning and is a button: it scrolls to the first block that did not save and focuses its Retry. #}
            <template x-if="failedCount > 0">
                <button type="button" data-testid="note-bar-failed"
                        @click="focusFirstFailedBlock()"
                        title="Go to the first block that did not save"
                        class="note-bar-failed inline-flex items-center gap-1.5 min-w-0 min-h-6 px-1 -mx-1 rounded font-semibold text-red-700 hover:bg-red-50 focus-visible:ring-2 ring-amber-600 focus:outline-hidden">
                    <svg class="w-4 h-4 shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v4m0 4h.01M10.29 3.86L1.82 18a2 2 0 001.71 3h16.94a2 2 0 001.71-3L13.71 3.86a2 2 0 00-3.42 0z"/></svg>
                    <span id="note-save-status" data-testid="note-save-status" class="truncate" x-text="saveSummary"></span>
                </button>
            </template>
            <button type="button" x-show="failedCount > 0" x-cloak
                    @click="retryFailedSaves()"
                    data-testid="note-bar-retry"
                    class="shrink-0 px-2 min-h-6 text-xs rounded border border-red-300 bg-white text-red-700 hover:bg-red-50 focus-visible:ring-2 ring-amber-600 focus:outline-hidden">Retry</button>
        </div>
        {# The one-line hint, from md up and not on a touch screen, while the block toolbar is not docked in this slot (blockShortcuts.js, barHint; its widget lead only from 2xl, where the bar has room for it). Under the end button the touch wording shows wherever this does not, so the hint is never on screen twice. The full list is under Shortcuts. #}
        <p x-show="editMode && !toolbarDocked" x-cloak class="note-bar-hint hidden md:block flex-1 min-w-0 text-xs leading-snug text-stone-600 font-sans" data-testid="note-bar-hint"><span class="hidden 2xl:inline" x-text="barHintLeadText"></span><span x-text="barHintText"></span></p>
        {# The block toolbar docks here while its block's top edge is scrolled under this bar (blockEditor.js, "The block toolbar"). #}
        <div class="note-bar-toolbar" data-note-bar-toolbar x-show="editMode && toolbarDocked" x-cloak>
            <template x-if="editMode && toolbarDocked && toolbarBlockId() !== null">
                <div class="note-bar-toolbar-inner">
                    {% include "/partials/blockContextToolbar.tpl" %}
                </div>
            </template>
        </div>
        <div class="note-bar-actions">
            {# A disclosure listing the chords. Below sm it moves into the More menu. #}
            <button type="button"
                    x-show="editMode" x-cloak
                    x-ref="shortcutsButton"
                    @click="shortcutsOpen = !shortcutsOpen"
                    :aria-expanded="shortcutsOpen.toString()"
                    aria-controls="note-shortcuts"
                    data-testid="note-shortcuts-button"
                    class="hidden sm:inline-flex items-center px-2 min-h-6 text-xs rounded border focus-visible:ring-2 ring-amber-600 focus:outline-hidden"
                    :class="shortcutsOpen ? 'bg-stone-100 text-stone-800 border-stone-400' : 'bg-white text-stone-700 border-stone-300 hover:bg-stone-50'">
                Shortcuts
            </button>
            {# From sm up the handles toggle sits in the bar; below it, in the More menu. #}
            <button type="button"
                    x-show="editMode" x-cloak
                    @click="toggleHandlesAlways()"
                    :aria-pressed="handlesAlways.toString()"
                    data-testid="note-handles-toggle"
                    class="hidden sm:inline-flex items-center px-2 min-h-6 text-xs rounded border focus-visible:ring-2 ring-amber-600 focus:outline-hidden"
                    :class="handlesAlways ? 'bg-stone-700 text-white border-stone-700' : 'bg-white text-stone-700 border-stone-300 hover:bg-stone-50'">
                Always show block handles
            </button>
            <div x-show="editMode" x-cloak class="relative sm:hidden" @keydown.escape="closeMoreMenu(true)" @click.outside="closeMoreMenu(false)">
                <button type="button"
                        x-ref="moreButton"
                        data-testid="note-more-button"
                        aria-haspopup="menu"
                        :aria-expanded="moreMenuOpen.toString()"
                        aria-controls="note-more-menu"
                        @click="moreMenuOpen ? closeMoreMenu(true) : openMoreMenu()"
                        @keydown.arrow-down.prevent="openMoreMenu()"
                        class="inline-flex items-center px-2 min-h-6 text-xs rounded border bg-white text-stone-700 border-stone-300 hover:bg-stone-50 focus-visible:ring-2 ring-amber-600 focus:outline-hidden">
                    More
                </button>
                <div id="note-more-menu"
                     role="menu"
                     aria-label="More"
                     x-show="moreMenuOpen" x-cloak
                     @keydown.arrow-down.prevent="moveMoreMenuFocus(1)"
                     @keydown.arrow-up.prevent="moveMoreMenuFocus(-1)"
                     @keydown.home.prevent="moveMoreMenuFocus('first')"
                     @keydown.end.prevent="moveMoreMenuFocus('last')"
                     @keydown.tab="closeMoreMenu(false)"
                     class="absolute right-0 top-full mt-1 z-30 min-w-56 py-1 bg-white border border-stone-200 rounded-md shadow-lg font-sans">
                    <button type="button"
                            role="menuitemcheckbox"
                            :aria-checked="handlesAlways.toString()"
                            tabindex="-1"
                            data-testid="note-handles-menuitem"
                            @click="toggleHandlesAlways()"
                            class="w-full min-h-8 px-3 text-left text-sm text-stone-700 hover:bg-stone-50 focus-visible:ring-2 ring-inset ring-amber-600 focus:outline-hidden flex items-center gap-2">
                        <span aria-hidden="true" class="inline-block w-4" x-text="handlesAlways ? '✓' : ''"></span>
                        <span>Always show block handles</span>
                    </button>
                    <button type="button"
                            role="menuitem"
                            tabindex="-1"
                            data-testid="note-shortcuts-menuitem"
                            @click="closeMoreMenu(true); shortcutsOpen = true"
                            class="w-full min-h-8 px-3 text-left text-sm text-stone-700 hover:bg-stone-50 focus-visible:ring-2 ring-inset ring-amber-600 focus:outline-hidden flex items-center gap-2">
                        <span aria-hidden="true" class="inline-block w-4"></span>
                        <span>Shortcuts</span>
                    </button>
                </div>
            </div>
            <button
                type="button"
                x-ref="modeToggle"
                data-testid="note-mode-toggle"
                :aria-describedby="editMode ? 'note-save-status' : null"
                @click="toggleEditMode()"
                class="px-3 py-1 text-sm rounded border focus-visible:ring-2 ring-amber-600 focus:outline-hidden"
                :class="editMode ? 'bg-amber-700 text-white border-amber-700' : 'bg-white text-stone-700 border-stone-300 hover:bg-stone-50'"
            >
                <span x-text="editMode ? 'Done' : 'Edit Blocks'"></span>
            </button>
        </div>
        {# Focusable so the keyboard can scroll it when it is taller than the viewport. #}
        <div id="note-shortcuts" class="note-shortcuts-panel font-sans focus:outline-hidden focus-visible:ring-2 ring-amber-600"
             x-show="editMode && shortcutsOpen" x-cloak tabindex="0"
             x-effect="shortcutsOpen && fitShortcuts($el)"
             @scroll.window.passive="shortcutsOpen && fitShortcuts($el)"
             @resize.window="shortcutsOpen && fitShortcuts($el)"
             role="region" aria-label="Keyboard shortcuts"
             data-testid="note-shortcuts">
            {# One list item per entry of BLOCK_SHORTCUTS (src/components/blockShortcuts.js), two columns (keys, what they do), each key name in a kbd whose text is the data module's name: blockShortcuts.test.ts compares them. keyLabel() swaps Mod for the platform's key. The longer notes sit under the details element. #}
            <ul class="note-shortcut-list">
                <li data-shortcut="handle" class="note-shortcut-row"><span class="note-shortcut-keys"><kbd class="note-kbd" x-text="keyLabel('Shift+Tab')">Shift+Tab</kbd></span><span>Reach the block's handle from its editor; <kbd class="note-kbd" x-text="keyLabel('Enter')">Enter</kbd> there opens its menu.</span></li>
                <li data-shortcut="menu" class="note-shortcut-row"><span class="note-shortcut-keys"><kbd class="note-kbd" x-text="keyLabel('Shift+F10')">Shift+F10</kbd> <kbd class="note-kbd" x-text="keyLabel('ContextMenu')">ContextMenu</kbd></span><span>Open the block's menu from inside it.</span></li>
                <li data-shortcut="insert" class="note-shortcut-row"><span class="note-shortcut-keys"><kbd class="note-kbd" x-text="keyLabel('Mod+Enter')">Mod+Enter</kbd> <kbd class="note-kbd" x-text="keyLabel('Mod+Shift+Enter')">Mod+Shift+Enter</kbd></span><span>Open the insert picker below or above the block, then <kbd class="note-kbd" x-text="keyLabel('Enter')">Enter</kbd> adds the type you found.</span></li>
                <li data-shortcut="enter" class="note-shortcut-row"><span class="note-shortcut-keys"><kbd class="note-kbd" x-text="keyLabel('Enter')">Enter</kbd></span><span>In a heading, add a text block below. In a to-do item, split it or start a new one.</span></li>
                <li data-shortcut="backspace" class="note-shortcut-row"><span class="note-shortcut-keys"><kbd class="note-kbd" x-text="keyLabel('Backspace')">Backspace</kbd></span><span>In an empty heading, text block or to-do item, delete it and go back one.</span></li>
                <li data-shortcut="slash" class="note-shortcut-row"><span class="note-shortcut-keys"><kbd class="note-kbd" x-text="keyLabel('/')">/</kbd> <kbd class="note-kbd" x-text="keyLabel('Escape')">Escape</kbd></span><span>In an empty text block, open the picker to change its type; Escape types the slash instead.</span></li>
                <li data-shortcut="move" class="note-shortcut-row"><span class="note-shortcut-keys"><kbd class="note-kbd" x-text="keyLabel('Alt+Up')">Alt+Up</kbd> <kbd class="note-kbd" x-text="keyLabel('Alt+Down')">Alt+Down</kbd></span><span>Move the block up or down.</span></li>
                <li data-shortcut="toolbar" class="note-shortcut-row"><span class="note-shortcut-keys"><kbd class="note-kbd" x-text="keyLabel('Alt+F10')">Alt+F10</kbd> <kbd class="note-kbd" x-text="keyLabel('Escape')">Escape</kbd></span><span>Reach the block's toolbar; Escape comes back.</span></li>
                <li data-shortcut="escape" class="note-shortcut-row"><span class="note-shortcut-keys"><kbd class="note-kbd" x-text="keyLabel('Escape')">Escape</kbd></span><span>Move from a block to its handle.</span></li>
            </ul>
            <details class="note-shortcuts-notes">
                <summary class="cursor-pointer text-xs text-stone-600 focus:outline-hidden focus-visible:ring-2 ring-amber-600">More about these keys</summary>
                <div class="mt-1.5 space-y-1.5 text-xs text-stone-600">
                    <p>The first key of the insert chords is Ctrl on Windows and Linux and Command on a Mac. They work in a text, heading or to-do field and on a block's handle; the block menu's Insert above and Insert below do the same.</p>
                    <p>Enter in a heading adds a text block below, wherever the caret is. In a to-do item it splits the item at the caret; on an empty last item it leaves the list for a text block below. Pasting several lines into an item makes an item of each.</p>
                    <p>Backspace in an empty item deletes it and puts the cursor at the end of the one before. A held key deletes one, and a note's only block stays.</p>
                    <p>On ChromeOS, use Move up and Move down in the block's menu, since Alt+Up and Alt+Down are taken.</p>
                    <p>Where Alt+F10 is taken (GNOME) or needs Fn (a Mac laptop), a text block's menu has a Formatting toolbar item that does the same; a heading's menu lists its levels.</p>
                    <p>In a text block with selected text, press Escape twice to reach the handle.</p>
                </div>
            </details>
        </div>
    </div>

    {# Loading state #}
    <div x-show="loading" class="text-center py-8 text-stone-500">
        Loading blocks...
    </div>

    {# The page banner: structural failures only (add, move, delete, load). A failed content or state save shows on its block, so this leaves the DOM when empty and never doubles a block's own alert. #}
    <template x-if="error">
        <div role="alert" class="mb-4 p-3 bg-red-50 border border-red-200 rounded-lg text-red-700 text-sm font-sans">
            <div class="flex items-center justify-between gap-3">
                <span x-text="error"></span>
                <span class="flex items-center gap-2 shrink-0">
                    {# Re-runs the failed add, move, delete or load against the order the editor has just reloaded. #}
                    <button type="button" x-show="errorRetryable" @click="retryStructural()" data-testid="note-banner-retry"
                            class="px-2 min-h-6 text-xs rounded border border-red-300 bg-white text-red-700 hover:bg-red-50 focus-visible:ring-2 ring-amber-600 focus:outline-hidden">Try again</button>
                    <button @click="dismissError()" aria-label="Dismiss error" class="remove-target text-red-500 hover:text-red-800">&times;</button>
                </span>
            </div>
        </div>
    </template>

    {# The sheet: every block lives on one surface that reads as a page. Its left padding is the gutter, reserved in both modes (public/index.css, .note-sheet). #}
    <div x-show="!loading" class="note-sheet" :class="{ 'is-editing': editMode, 'has-block-focus': focusBlockId !== null }" data-testid="note-sheet">
        {% if leadDescription %}
        <div class="note-sheet-lead" data-testid="note-sheet-description" x-show="!leadRetired">
            {% include "/partials/description.tpl" with description=note.Description descriptionEntity=note customDescription=note.NoteType.CustomDetailDescription descriptionEditUrl="/v1/note/editDescription" descriptionEditId=note.ID preview=false inSheet=true %}
        </div>
        {% elif leadDescriptionWide %}
        {% autoescape off %}
        <div class="note-sheet-lead prose lg:prose-xl max-w-full font-sans" data-testid="note-sheet-description" x-show="!leadRetired">
        {{ note.Description|strip_template_comments|markdown2|sanitize_under_auth:authEnabled }}
        </div>
        {% endautoescape %}
        {% endif %}
        {# In edit mode the blocks are a list: its only children are the cards (listitems); the picker, the empty state and the end button stay outside it. #}
        <div :role="editMode ? 'list' : null" :aria-label="editMode ? 'Blocks' : null">
        <template x-for="(block, index) in blocks" :key="block.id + '.' + (resetNonce[block.id] || 0)">
            {# No overflow clipping on the card: a block body scrolls on its own (per type, in index.css), and a spreadsheet's menus open past its edges. #}
            <div class="block-card"
                 :data-block-id="block.id"
                 :data-block-type="block.type"
                 :data-block-anchor="anchorBlockId !== null && String(anchorBlockId) === String(block.id) ? 'true' : null"
                 :data-save-status="saveStatus[block.id] || 'idle'"
                 :class="{ 'is-active': isBlockActive(block) }"
                 :role="editMode ? 'listitem' : null"
                 @pointerenter="if ($event.pointerType === 'mouse') { hoverBlockId = block.id; prefetchEdit(block.id) }"
                 @pointerleave="if (String(hoverBlockId) === String(block.id)) hoverBlockId = null"
                 @pointerdown="handleOwnerId = block.id; if ($event.pointerType !== 'mouse') focusBlockId = block.id"
                 @click="onBlockClick($event, block)">
                {# The gutter: the block's handle (and its menu), in the card's reserved left padding. Mounted only in edit mode. #}
                <div class="block-gutter" data-block-gutter data-block-menu-scope>
                    {# The block's save status, under the handle: an amber dot once a save has taken 400ms, a check for 2s after it landed. aria-hidden: the bar and the block's alert carry the status for a screen reader. A failed block's red rule is the block-save-rule below. #}
                    <span class="block-save-mark" aria-hidden="true" data-block-save-mark>
                        <span x-show="saveDot[block.id] && saveStatus[block.id] !== 'error'" x-cloak class="block-save-dot" data-save-mark="saving" title="Saving"></span>
                        <span x-show="saveStatus[block.id] === 'unsubmitted'" x-cloak class="block-save-hollow" data-save-mark="unsubmitted" title="Not submitted"></span>
                        <svg x-show="saveCheck[block.id] && saveStatus[block.id] === 'saved'" x-cloak class="block-save-check" data-save-mark="saved" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"><title>Saved</title><path d="M5 12l5 5L19 7"/></svg>
                    </span>
                    {# An APG menu button. Drawn in full on the active or hovered block; otherwise clip-hidden (public/index.css, .block-handle) but still focusable and named, so keyboard and screen reader users reach every block. Focusing it makes its block active, which draws it before the ring paints. #}
                    <button type="button"
                            x-show="editMode" x-cloak
                            class="block-handle focus-visible:ring-2 ring-amber-600 focus:outline-hidden"
                            :class="{ 'is-shown': isHandleShown(block) }"
                            data-block-control="menu"
                            aria-haspopup="menu"
                            :aria-expanded="(popupBlockId !== null && String(popupBlockId) === String(block.id)).toString()"
                            :aria-controls="'block-menu-' + block.id"
                            :aria-label="blockOptionsLabel(block, index)"
                            :tabindex="handleTabindex(block)"
                            @click="toggleBlockMenu(block.id)"
                            @keydown="blockHandleKeydown($event, block)"
                            @contextmenu.prevent>
                        <svg class="w-4 h-4" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                            <circle cx="9" cy="6" r="1.6"/><circle cx="15" cy="6" r="1.6"/>
                            <circle cx="9" cy="12" r="1.6"/><circle cx="15" cy="12" r="1.6"/>
                            <circle cx="9" cy="18" r="1.6"/><circle cx="15" cy="18" r="1.6"/>
                        </svg>
                    </button>
                    {# The popup: a header naming the block, then the menu, whose only children are menu items. #}
                    <div class="block-menu-popup font-sans"
                         x-show="editMode && popupBlockId !== null && String(popupBlockId) === String(block.id)" x-cloak
                         :id="'block-menu-' + block.id">
                        <div class="block-menu-title" :id="'block-menu-title-' + block.id" x-text="blockOptionsLabel(block, index)"></div>
                        <div role="menu" :aria-labelledby="'block-menu-title-' + block.id" @keydown="blockMenuKeydown($event, block)">
                            <button type="button" role="menuitem" tabindex="-1"
                                    data-block-control="move-up"
                                    aria-keyshortcuts="Alt+ArrowUp"
                                    :aria-label="'Move up, block ' + (index + 1)"
                                    :aria-disabled="index === 0 ? 'true' : null"
                                    @click="menuMove(block, 'up', index)"
                                    class="block-menu-item">Move up<span class="block-menu-shortcut" data-menu-shortcut aria-hidden="true" x-text="menuShortcut('move-up')"></span></button>
                            <button type="button" role="menuitem" tabindex="-1"
                                    data-block-control="move-down"
                                    aria-keyshortcuts="Alt+ArrowDown"
                                    :aria-label="'Move down, block ' + (index + 1)"
                                    :aria-disabled="index === blocks.length - 1 ? 'true' : null"
                                    @click="menuMove(block, 'down', index)"
                                    class="block-menu-item">Move down<span class="block-menu-shortcut" data-menu-shortcut aria-hidden="true" x-text="menuShortcut('move-down')"></span></button>
                            {# Insert opens the picker anchored at this block; the chords are Mod+Enter and Mod+Shift+Enter in a field or on the handle. aria-keyshortcuts lists both modifier spellings. #}
                            <button type="button" role="menuitem" tabindex="-1"
                                    data-block-control="insert-above"
                                    aria-keyshortcuts="Control+Shift+Enter Meta+Shift+Enter"
                                    :aria-label="'Insert above, block ' + (index + 1)"
                                    @click="menuInsert(block, 'above')"
                                    class="block-menu-item">Insert above&hellip;<span class="block-menu-shortcut" data-menu-shortcut aria-hidden="true" x-text="menuShortcut('insert-above')"></span></button>
                            <button type="button" role="menuitem" tabindex="-1"
                                    data-block-control="insert-below"
                                    aria-keyshortcuts="Control+Enter Meta+Enter"
                                    :aria-label="'Insert below, block ' + (index + 1)"
                                    @click="menuInsert(block, 'below')"
                                    class="block-menu-item">Insert below&hellip;<span class="block-menu-shortcut" data-menu-shortcut aria-hidden="true" x-text="menuShortcut('insert-below')"></span></button>
                            {# Activates a widget into its edit view, or focuses a text, heading or to-do block's own field (menuEditBlock). #}
                            <button type="button" role="menuitem" tabindex="-1"
                                    data-block-control="edit"
                                    :aria-label="'Edit block ' + (index + 1)"
                                    @click="menuEditBlock(block)"
                                    class="block-menu-item">Edit block</button>
                            <template x-if="block.type === 'text'">
                                <button type="button" role="menuitem" tabindex="-1"
                                        data-block-control="toolbar"
                                        aria-keyshortcuts="Alt+F10"
                                        :aria-label="'Formatting toolbar, block ' + (index + 1)"
                                        @click="menuFocusToolbar(block)"
                                        class="block-menu-item">Formatting toolbar<span class="block-menu-shortcut" data-menu-shortcut aria-hidden="true" x-text="menuShortcut('toolbar')"></span></button>
                            </template>
                            {# A heading's level, also in the block toolbar: menuitemradio items in a labelled group, the current level checked. #}
                            <template x-if="block.type === 'heading'">
                                <div role="group" aria-label="Heading level">
                                    <template x-for="n in [1, 2, 3, 4, 5, 6]" :key="n">
                                        <button type="button" role="menuitemradio" tabindex="-1"
                                                :data-block-control="'heading-level-' + n"
                                                :aria-label="'H' + n + ', heading level ' + n"
                                                :aria-checked="(headingLevelOf(block) === n).toString()"
                                                @click="menuSetHeadingLevel(block, n)"
                                                class="block-menu-item"
                                                x-text="'H' + n"></button>
                                    </template>
                                </div>
                            </template>
                            <div role="separator" class="block-menu-separator"></div>
                            <button type="button" role="menuitem" tabindex="-1"
                                    data-block-control="delete"
                                    :aria-label="'Delete block ' + (index + 1)"
                                    @click="menuDelete(block)"
                                    class="block-menu-item block-menu-item-danger">Delete block</button>
                        </div>
                    </div>
                </div>
                {# The active heading's level, in the right margin beside the block (the 32px of sheet padding from sm up): a pointer shortcut (tabindex -1) that opens the menu at its Heading level items. It is in the menu's scope so a click on it does not close the menu it just opened. Not drawn below sm. #}
                <button type="button"
                        x-show="editMode && block.type === 'heading' && isBlockActive(block) && toolbarBlockId() !== String(block.id)" x-cloak
                        tabindex="-1"
                        class="block-level-chip focus-visible:ring-2 ring-amber-600 focus:outline-hidden"
                        data-block-level-chip data-block-menu-scope
                        :aria-label="'Change heading level, currently H' + headingLevelOf(block)"
                        @click="openBlockMenu(block.id, 'level', $el)"
                        x-text="'H' + headingLevelOf(block)"></button>

                {# The inserter for the gap above this block (above the first block: the start of the note). An always-present hit strip filling the gap, with no role and nothing focusable: a click anywhere on it opens the picker, and mousedown is prevented so focus stays where it was. At rest it draws nothing but the gutter plus mark beside the active block; under the pointer (or, on touch, in the two gaps next to the active block) it shows a hairline and the pill. The pill is a pointer shortcut (tabindex -1, display: none until shown), so no invisible control is ever focusable; the keyboard routes are Mod+Enter and the handle menu. public/index.css, .block-gap. #}
                <template x-if="editMode">
                    <div class="block-gap"
                         data-block-gap
                         :data-gap="index === 0 ? 'start' : 'after-' + blocks[index - 1].id"
                         :class="{ 'has-toolbar': toolbarFloatsOn(block) }"
                         :data-picker-key="gapKey(index)"
                         @mousedown.prevent
                         @click="openGapPicker(index, $el)">
                        <span class="block-gap-plus" aria-hidden="true">
                            <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"><path d="M12 6v12M6 12h12"/></svg>
                        </span>
                        <button type="button"
                                tabindex="-1"
                                class="block-gap-pill"
                                data-block-gap-pill
                                aria-haspopup="dialog"
                                aria-controls="note-block-picker"
                                :aria-expanded="(pickerOpen && pickerOpenerKey === gapKey(index)).toString()"
                                :aria-label="gapLabel(index)"><span aria-hidden="true">+</span> Add block</button>
                    </div>
                </template>

                {# A widget shows its view in edit mode until it is worked on. This native button starts that: Enter (or a click) shows the edit UI. Clip-hidden until it is focused or its block is active (public/index.css, .block-edit-pill), then drawn in the gap above the block where a text block's toolbar sits; focus alone changes nothing. It leaves once the block is being edited. #}
                <button type="button"
                        x-show="editMode && isWidgetBlock(block) && !blockEditing(block.id)" x-cloak
                        class="block-edit-pill focus-visible:ring-2 ring-amber-600 focus:outline-hidden"
                        :class="{ 'is-shown': isHandleShown(block) }"
                        data-block-edit-pill
                        :aria-label="blockEditLabel(block, index)"
                        @click="activateBlock(block.id, { focus: true })"
                        x-text="blockEditText(block)"></button>

                {# The block toolbar floats in the gap above the current text or heading block. It is rendered here, between the handle and the body, so focus order matches drawing order, and nowhere while it is docked in the mode bar. The sentinel is what the dock observer watches: the card's top edge. #}
                <template x-if="editMode && (block.type === 'text' || block.type === 'heading')">
                    <div class="block-toolbar-sentinel" data-block-sentinel aria-hidden="true"></div>
                </template>
                <template x-if="toolbarFloatsOn(block)">
                    <div class="block-context-toolbar font-sans" data-block-context-toolbar>
                        {% include "/partials/blockContextToolbar.tpl" %}
                    </div>
                </template>

                {# Block content by type #}
                <div class="block-body" x-init="trackBodyScroll($el, block.type)" x-effect="syncBodyScroll($el, block.type, editMode)">
                    {# Text block. Its rendering stays on screen in edit mode until its editor is ready (public/index.css, .block-text-editor): a compact CodeMirror editor laid out like the rendering, created when the block is near the viewport, measured in a parked wrapper and swapped in when it is no taller than the rendering by more than 4px. Otherwise the rendering stays (held) until the block is worked on. See blockEditor.js, "Text blocks in edit mode". #}
                    <template x-if="block.type === 'text'">
                        <div class="block-text" data-text-block :data-text-stage="textStage(block.id)">
                            {# paintRenderedText, not x-html: x-html rebuilds whenever anything it reads changes, the block object included, which discards a widget someone is typing in. It initializes Alpine markup like x-html and, like it, runs no <script>. The stage argument makes it re-run when the block's editor takes over or is waited for. #}
                            <div class="prose max-w-none font-sans" data-text-block-rendered
                                 :title="editMode ? null : 'Double-click to edit'"
                                 @dblclick="onBlockDblClick($event, block)"
                                 x-init="registerTextRendering($el, block.id)"
                                 x-effect="paintRenderedText($el, renderedText[block.id], block.content?.text, renderedSource[block.id], textStage(block.id))"
                                 @pointerdown="onTextRenderingPress($event)"
                                 @click.capture="onTextRenderingClick($event, block)"
                                 @auxclick.capture="onTextRenderingAuxClick($event)"
                                 @focusin="onTextRenderingFocusIn($event, block)"
                                 @focus="onTextRenderingFocus($event, block)"></div>
                            <template x-if="editMode && textWanted[block.id]">
                                {# Saves at once when focus leaves the block's editor, not when it moves into the block toolbar (floating or docked: [data-note-context-toolbar]; the debounced save still runs) or a completion popup (inside the editor). The kept height is released then too. While the editor is parked it is clip-hidden, inert and out of the accessibility tree. #}
                                <div class="block-text-editor font-sans"
                                     :class="{ 'is-parked': !textShown[block.id] }"
                                     :inert="!textShown[block.id]"
                                     :aria-hidden="textShown[block.id] ? null : 'true'"
                                     x-init="registerTextEditorEl($el, block.id)"
                                     x-data="blockText(block, (id, content) => updateBlockContent(id, content), (id, content) => updateBlockContentDebounced(id, content), (id, api) => registerBlockApi(id, api))"
                                     @click="textWrapperClick($event, block.id)"
                                     @focusout="if (!$el.contains($event.relatedTarget) && !$event.relatedTarget?.closest?.('[data-note-context-toolbar]')) { saveBlock(); releaseTextHeight(block.id) }">
                                    {# The markup of partials/form/markdownEditorCore.tpl, minus the preview pane: leaving edit mode is the preview. CodeMirror's own listbox ids are unique per editor. #}
                                    <div x-data="markdownEditor({ shortcodes: true, compact: true,
                                                                  onMounted: (component, info) => textEditorMounted(block.id, component, info),
                                                                  onEscape: () => escapeToHandle(block.id),
                                                                  onCrossEdge: (view, direction) => crossFromEditor(view, direction),
                                                                  onMoveBlock: (view, direction) => moveBlockFromKey(block.id, direction, view.contentDOM),
                                                                  onInsertBlock: (view, where) => openInsertPicker(block.id, where === 'above' ? 'above' : 'below', view.contentDOM),
                                                                  onSlash: (view) => openReplacePicker(block.id, view.contentDOM),
                                                                  onDeleteEmpty: (view) => removeEmptyBlock(block.id) })"
                                         data-markdown-field="block-text">
                                        <textarea
                                            x-ref="source"
                                            x-model="text"
                                            @input="onBlockInput(); textChanged(block.id)"
                                            :aria-label="'Text block ' + (index + 1)"
                                            placeholder="Type / to choose a block"
                                            rows="1"
                                            hidden
                                            class="block-text-source font-sans"
                                        ></textarea>
                                        <div x-ref="mdContainer" data-markdown-editor></div>
                                    </div>
                                    <div class="block-text-caption" data-text-caption hidden>Rendered output (shortcodes, images) shows after Done</div>
                                </div>
                            </template>
                        </div>
                    </template>

                    {# Heading block #}
                    <template x-if="block.type === 'heading'">
                        <div>
                            <template x-if="!editMode">
                                <div title="Double-click to edit" @dblclick="onBlockDblClick($event, block)">
                                    <h1 x-show="block.content?.level === 1" x-text="block.content?.text || ''" class="text-3xl font-bold"></h1>
                                    <h2 x-show="block.content?.level === 2 || !block.content?.level" x-text="block.content?.text || ''" class="text-2xl font-bold"></h2>
                                    <h3 x-show="block.content?.level === 3" x-text="block.content?.text || ''" class="text-xl font-bold"></h3>
                                    <h4 x-show="block.content?.level === 4" x-text="block.content?.text || ''" class="text-lg font-bold"></h4>
                                    <h5 x-show="block.content?.level === 5" x-text="block.content?.text || ''" class="text-base font-bold"></h5>
                                    <h6 x-show="block.content?.level === 6" x-text="block.content?.text || ''" class="text-sm font-bold uppercase tracking-wide"></h6>
                                </div>
                            </template>
                            <template x-if="editMode">
                                {# A borderless textarea in the view's own heading classes (public/index.css, .block-field), so the heading is as tall as when it is read. Wrapped in a role=heading div while it has text, so heading navigation finds it in edit mode too; an empty one exposes no heading. The level is set from the block menu (Heading level). #}
                                <div x-data="blockHeading(block, (id, content) => updateBlockContent(id, content), (id, content) => updateBlockContentDebounced(id, content), (id, api) => registerBlockApi(id, api), { addTextBelow: () => addTextBelow(block.id), deleteEmpty: () => removeEmptyBlock(block.id) })"
                                     :role="hasText ? 'heading' : null"
                                     :aria-level="hasText ? level : null">
                                    <textarea
                                        rows="1"
                                        data-block-input
                                        x-model="text"
                                        x-init="fit($el)"
                                        x-effect="text; level; fitLater($el)"
                                        @input="onInput(); fit($el)"
                                        @blur="save()"
                                        @keydown="onKeydown($event)"
                                        @paste="onPaste($event)"
                                        :aria-label="'Heading, level ' + level"
                                        aria-describedby="note-block-hint-heading"
                                        :class="levelClasses"
                                        class="block-field"
                                        placeholder="Heading text..."
                                    ></textarea>
                                </div>
                            </template>
                        </div>
                    </template>

                    {# Divider block #}
                    <template x-if="block.type === 'divider'">
                        <hr class="border-t-2 border-stone-300 my-0">
                    </template>

                    {# Todos block #}
                    <template x-if="block.type === 'todos'">
                        <div x-data="blockTodos(block, (id, content) => updateBlockContent(id, content), (id, state) => updateBlockState(id, state), () => editMode, (id, content) => updateBlockContentDebounced(id, content), (hook) => registerLeaveEditHook(block.id, hook), { addTextBelow: () => addTextBelow(block.id), deleteEmpty: () => removeEmptyBlock(block.id), holdKeys: () => _holdKeys(), releaseKeys: () => _releaseKeys() }, (id, api) => registerBlockApi(id, api))">
                            {# WS6 finding 126: with no items this rendered an empty <ul>, so the #}
                            {# whole card collapsed to its padding — a zero-height blank box, while #}
                            {# gallery, references and table each say what is missing. Two sibling  #}
                            {# x-if templates, not one wrapping div: Alpine allows only a single    #}
                            {# root element inside a <template x-if>, which is the shape the        #}
                            {# gallery block at the "No resources selected" branch already uses.    #}
                            <template x-if="!editMode && viewItems.length > 0">
                                <ul class="space-y-1">
                                    <template x-for="item in viewItems" :key="item.id">
                                        <li class="pr-7">
                                            {# Wrap input + label text in a single <label> so the task text is the checkbox's accessible name (WCAG 4.1.2 / 1.3.1). #}
                                            <label class="flex items-center gap-2 cursor-pointer">
                                                <input
                                                    type="checkbox"
                                                    :checked="isChecked(item.id)"
                                                    @change="toggleCheck(item.id)"
                                                    class="h-4 w-4 rounded border-stone-300"
                                                >
                                                <span :class="{ 'line-through text-stone-400': isChecked(item.id) }" x-text="item.label"></span>
                                            </label>
                                        </li>
                                    </template>
                                </ul>
                            </template>
                            <template x-if="!editMode && viewItems.length === 0">
                                <p class="text-stone-400 text-sm font-sans">No items yet</p>
                            </template>
                            <template x-if="editMode">
                                {# The rows keep the view's checkbox, text size and spacing; each label is a borderless textarea (.block-field). The remove and Add item buttons are positioned over reserved space and show only on the active block, so the list is as tall as when it is read. #}
                                <div class="relative">
                                    {# Hidden by class, not x-show: x-show shows an element a frame late, and the keys typed into the first item in that frame would be lost. #}
                                    <ul class="space-y-1" :class="{ 'hidden': items.length === 0 }">
                                        <template x-for="(item, idx) in items" :key="item.id">
                                            <li class="relative pr-7">
                                                <div class="flex items-center gap-2">
                                                    <input
                                                        type="checkbox"
                                                        :checked="isChecked(item.id)"
                                                        @change="toggleCheck(item.id)"
                                                        :aria-label="'Done: to-do item ' + (idx + 1)"
                                                        class="h-4 w-4 shrink-0 rounded border-stone-300"
                                                    >
                                                    {# Finding 48: the name is positional because the value is what is being edited. #}
                                                    <textarea
                                                        rows="1"
                                                        data-block-input
                                                        x-model="item.label"
                                                        x-init="fit($el)"
                                                        x-effect="item.label; fitLater($el)"
                                                        @input="saveContentDebounced(); fit($el)"
                                                        @blur="saveContent()"
                                                        @keydown="onKeydown($event, idx)"
                                                        @paste="onPaste($event, idx)"
                                                        :aria-label="'To-do item ' + (idx + 1)"
                                                        aria-describedby="note-block-hint-todo"
                                                        placeholder="To-do"
                                                        :class="{ 'line-through text-stone-400': isChecked(item.id) }"
                                                        class="block-field min-w-0 flex-1"
                                                    ></textarea>
                                                </div>
                                                <button type="button"
                                                        tabindex="-1"
                                                        x-show="isControlShown(block)" x-cloak
                                                        @click="removeItem(idx)"
                                                        :aria-label="'Remove to-do item ' + (idx + 1) + (item.label ? ': ' + item.label : '')"
                                                        class="remove-target absolute right-0 top-0 h-6 w-6 inline-flex items-center justify-center text-red-700 hover:text-red-800 focus-visible:ring-2 ring-amber-600 focus:outline-hidden">&times;</button>
                                            </li>
                                        </template>
                                    </ul>
                                    {# The empty list's UI-only row: not an item and never saved. Typing in it makes its text the first item. #}
                                    <template x-if="items.length === 0">
                                        <div class="relative pr-7">
                                            <div class="flex items-center gap-2">
                                                <input type="checkbox" disabled tabindex="-1" aria-hidden="true" class="h-4 w-4 shrink-0 rounded border-stone-300">
                                                <textarea
                                                    rows="1"
                                                    data-block-input
                                                    data-todo-row
                                                    x-init="fit($el)"
                                                    @input="startList($event)"
                                                    @compositionend="startList($event)"
                                                    @keydown="onKeydown($event, -1)"
                                                    @paste="onPaste($event, -1)"
                                                    aria-label="To-do item 1"
                                                    aria-describedby="note-block-hint-todo"
                                                    placeholder="To-do"
                                                    class="block-field min-w-0 flex-1"
                                                ></textarea>
                                            </div>
                                        </div>
                                    </template>
                                    <button type="button"
                                            tabindex="-1"
                                            x-show="isControlShown(block)" x-cloak
                                            @click.stop="addItem($event)"
                                            class="absolute left-0 top-full z-10 min-h-6 inline-flex items-center text-sm text-amber-700 hover:underline focus-visible:ring-2 ring-amber-600 focus:outline-hidden">+ Add item</button>
                                </div>
                            </template>
                        </div>
                    </template>

                    {# Gallery block #}
                    <template x-if="block.type === 'gallery'">
                        <div x-data="blockGallery(block, (id, content) => updateBlockContent(id, content), () => blockEditing(block.id), noteId)" x-init="init()">
                            <template x-if="!editMode && resourceIds.length > 0">
                                <div class="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-4 gap-2">
                                    <template x-for="(resId, idx) in resourceIds" :key="resId">
                                        <div class="block aspect-square bg-stone-100 rounded overflow-hidden">
                                            {# Deleted / out-of-scope resources render a placeholder instead of a broken-image tile linking to a 404. #}
                                            <template x-if="!resourceMeta[resId]?.__unavailable">
                                                <a :href="'/v1/resource/view?id=' + resId"
                                                   @click.prevent="openGalleryLightbox(resId, $event)"
                                                   class="block w-full h-full cursor-pointer hover:opacity-90 transition-opacity">
                                                    <img :src="'/v1/resource/preview?id=' + resId"
                                                         :alt="(resourceMeta[resId]?.name) || ('Resource ' + resId)"
                                                         class="w-full h-full object-cover" loading="lazy" decoding="async">
                                                </a>
                                            </template>
                                            <template x-if="resourceMeta[resId]?.__unavailable">
                                                <div class="w-full h-full flex flex-col items-center justify-center text-stone-400 text-xs text-center p-2"
                                                     role="img" :aria-label="'Resource ' + resId + ' unavailable'">
                                                    <svg class="w-6 h-6 mb-1" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M4 16l4.586-4.586a2 2 0 012.828 0L16 16m-2-2l1.586-1.586a2 2 0 012.828 0L20 14M4 6h16M4 6v12a2 2 0 002 2h12a2 2 0 002-2V6M4 6L20 18"/>
                                                    </svg>
                                                    <span>Unavailable</span>
                                                </div>
                                            </template>
                                        </div>
                                    </template>
                                </div>
                            </template>
                            <template x-if="!editMode && resourceIds.length === 0">
                                <p class="text-stone-400 text-sm font-sans">No resources selected</p>
                            </template>
                            <template x-if="editMode">
                                <div class="space-y-3">
                                    {# Selected resources preview #}
                                    <template x-if="resourceIds.length > 0">
                                        <div class="grid grid-cols-4 md:grid-cols-6 gap-2">
                                            <template x-for="(resId, idx) in resourceIds" :key="resId">
                                                <div class="relative group aspect-square bg-stone-100 rounded overflow-hidden">
                                                    <img :src="'/v1/resource/preview?id=' + resId"
                                                         :alt="(resourceMeta[resId]?.name) || ('Resource ' + resId)"
                                                         class="w-full h-full object-cover" loading="lazy" decoding="async">
                                                    {# Finding 48/99: named "Remove" with no object, and a 20x20 target #}
                                                    {# revealed only on hover — unreachable on a touch device.          #}
                                                    {# Deferred-work item 8: only the hit-area half of that was fixed.  #}
                                                    {# The button was still `opacity-0 group-hover:opacity-100`, and a  #}
                                                    {# touch device has neither hover nor :focus-visible before the     #}
                                                    {# tap, so removing a gallery item had no visible affordance at     #}
                                                    {# all. .touch-reachable (public/index.css) now owns the opacity.   #}
                                                    <button
                                                        @click="removeResource(resId)"
                                                        :aria-label="'Remove ' + ((resourceMeta[resId]?.name) || ('resource ' + resId))"
                                                        class="remove-target touch-reachable absolute top-1 right-1 bg-red-700 text-white rounded-full text-xs"
                                                    >&times;</button>
                                                </div>
                                            </template>
                                        </div>
                                    </template>
                                    {# Add resources button #}
                                    <button
                                        @click="openPicker()"
                                        type="button"
                                        class="w-full py-2 px-4 border-2 border-dashed border-stone-300 rounded-lg text-stone-500 hover:border-amber-400 hover:text-amber-700 transition-colors text-sm"
                                    >
                                        + Select Resources
                                    </button>
                                </div>
                            </template>
                        </div>
                    </template>

                    {# References block #}
                    <template x-if="block.type === 'references'">
                        <div x-data="blockReferences(block, (id, content) => updateBlockContent(id, content), () => blockEditing(block.id))" x-init="init()">
                            <template x-if="!editMode && groupIds.length > 0">
                                <div class="flex flex-wrap gap-2">
                                    <template x-for="gId in groupIds" :key="gId">
                                        {# Deleted / out-of-scope groups render as a muted, non-clickable chip instead of a broken link to a 404/permission-denied page. #}
                                        <a :href="getGroupDisplay(gId).unavailable ? null : ('/group?id=' + gId)"
                                           @click="if (getGroupDisplay(gId).unavailable) $event.preventDefault()"
                                           :aria-disabled="getGroupDisplay(gId).unavailable ? 'true' : null"
                                           :class="getGroupDisplay(gId).unavailable
                                               ? 'inline-flex items-center gap-1 px-3 py-1.5 bg-stone-100 text-stone-400 rounded-lg text-sm border border-stone-200 line-through cursor-not-allowed'
                                               : 'inline-flex items-center gap-1 px-3 py-1.5 bg-amber-50 text-amber-700 rounded-lg text-sm hover:bg-amber-100 border border-amber-200'">
                                            <svg class="w-4 h-4 text-amber-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M3 7v10a2 2 0 002 2h14a2 2 0 002-2V9a2 2 0 00-2-2h-6l-2-2H5a2 2 0 00-2 2z"/>
                                            </svg>
                                            <span class="font-medium" x-text="getGroupDisplay(gId).name"></span>
                                            <span x-show="!getGroupDisplay(gId).unavailable && getGroupDisplay(gId).breadcrumb" class="text-amber-400 text-xs" x-text="'in ' + getGroupDisplay(gId).breadcrumb"></span>
                                        </a>
                                    </template>
                                </div>
                            </template>
                            <template x-if="!editMode && groupIds.length === 0">
                                <p class="text-stone-400 text-sm font-sans">No groups selected</p>
                            </template>
                            <template x-if="editMode">
                                <div class="space-y-3">
                                    {# Selected groups preview #}
                                    <template x-if="groupIds.length > 0">
                                        <div class="flex flex-wrap gap-2">
                                            <template x-for="gId in groupIds" :key="gId">
                                                <div class="inline-flex items-center gap-1 px-3 py-1.5 bg-amber-50 text-amber-700 rounded-lg text-sm border border-amber-200">
                                                    <svg class="w-4 h-4 text-amber-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M3 7v10a2 2 0 002 2h14a2 2 0 002-2V9a2 2 0 00-2-2h-6l-2-2H5a2 2 0 00-2 2z"/>
                                                    </svg>
                                                    <span class="font-medium" x-text="getGroupDisplay(gId).name"></span>
                                                    <button @click="removeGroup(gId)"
                                                            :aria-label="'Remove ' + getGroupDisplay(gId).name"
                                                            class="remove-target ml-1 rounded-full bg-amber-200 text-amber-700 hover:bg-amber-300 text-xs">&times;</button>
                                                </div>
                                            </template>
                                        </div>
                                    </template>
                                    {# Add groups button #}
                                    <button
                                        @click="openPicker()"
                                        type="button"
                                        class="w-full py-2 px-4 border-2 border-dashed border-stone-300 rounded-lg text-stone-500 hover:border-amber-400 hover:text-amber-700 transition-colors text-sm"
                                    >
                                        + Select Groups
                                    </button>
                                </div>
                            </template>
                        </div>
                    </template>

                    {# Spreadsheet block (ADR 0013): the grid saves on its own; Done waits for it. Linked sheets: ADR 0014 #}
                    <template x-if="block.type === 'spreadsheet'">
                        <div x-data="blockSpreadsheet(block, noteId, (id, hook) => registerLeaveEditHook(id, hook), { tables: () => blocks.filter(b => b.type === 'table'), leaving: () => _leavingEditMode })"
                             x-effect="setEditMode(editMode); setToolbarShown(blockEditing(block.id))"
                             class="p-2 font-sans">
                            {# The Note's table blocks: a linked manual table's edits show at once #}
                            <span hidden x-effect="setLinkedTables(blocks.filter(b => b.type === 'table'))"></span>
                            <p x-show="status === 'loading'" class="text-sm text-stone-500">Loading the spreadsheet…</p>
                            <p x-show="status === 'failed'" x-cloak x-text="loadError" role="status" class="text-sm text-stone-700"></p>
                            <template x-if="error"><p x-text="error" role="alert" class="mb-2 p-2 bg-red-50 border border-red-200 rounded text-sm text-red-700"></p></template>
                            {# inert while Done saves, like the grid: a link added then would not be saved #}
                            <div x-show="blockEditing(block.id) && status === 'ready'" x-cloak class="mb-2 flex flex-wrap items-start gap-2"
                                 :inert="_leavingEditMode"
                                 @keydown.escape="if (linkMenuOpen) { linkMenuOpen = false; $el.querySelector('[data-link-table-button]').focus() }">
                                <div class="relative" @click.outside="linkMenuOpen = false">
                                    <button type="button" data-link-table-button
                                            class="px-3 py-1.5 text-sm border border-stone-300 rounded bg-white text-stone-700 hover:border-amber-400 hover:text-amber-800 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 disabled:opacity-60 disabled:cursor-not-allowed"
                                            :aria-expanded="linkMenuOpen.toString()"
                                            :aria-controls="'link-tables-' + block.id"
                                            :aria-describedby="linkControl.reason ? 'link-tables-reason-' + block.id : null"
                                            :disabled="!!linkControl.reason || linkBusy"
                                            @click="linkMenuOpen = !linkMenuOpen">Link a table</button>
                                    <ul x-show="linkMenuOpen" x-cloak :id="'link-tables-' + block.id"
                                        class="absolute z-20 mt-1 min-w-64 max-w-md bg-white border border-stone-300 rounded shadow-md py-1"
                                        aria-label="Tables to link">
                                        <template x-for="option in linkControl.options" :key="option.id">
                                            <li>
                                                <button type="button"
                                                        class="w-full text-left px-3 py-1.5 text-sm text-stone-800 hover:bg-amber-50 focus:outline-hidden focus-visible:bg-amber-50 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-amber-600"
                                                        :aria-busy="linkBusy.toString()"
                                                        @click="linkTable(option.id)"
                                                        x-text="option.label"></button>
                                            </li>
                                        </template>
                                    </ul>
                                </div>
                                <p x-show="linkControl.reason" :id="'link-tables-reason-' + block.id" x-text="linkControl.reason" class="py-1.5 text-sm text-stone-600"></p>
                                <template x-if="linkError"><p x-text="linkError" role="alert" class="py-1.5 text-sm text-red-700"></p></template>
                            </div>
                            {# inert while Done saves, so nothing changes the grid it is saving #}
                            <div data-spreadsheet-host class="spreadsheet-block-host" :inert="_leavingEditMode"></div>
                            <p class="sr-only" aria-live="polite" x-text="linkAnnouncement"></p>
                            <ul x-show="linkedSheets.length" x-cloak class="mt-2 text-sm text-stone-600 space-y-0.5" aria-label="Linked sheets">
                                <template x-for="link in linkedSheets" :key="link.id">
                                    <li><span x-text="link.name + ': ' + link.table"></span><span x-show="link.message" class="text-stone-700" x-text="' ' + link.message"></span></li>
                                </template>
                            </ul>
                        </div>
                    </template>

                    {# Table block #}
                    <template x-if="block.type === 'table'">
                        <div x-data="blockTable(block, (id, content) => updateBlockContent(id, content), (id, state) => updateBlockState(id, state), () => blockEditing(block.id), (id, content) => updateBlockContentDebounced(id, content))" x-init="init()">
                            {# Display mode - Table view #}
                            <template x-if="!editMode">
                                <div>
                                    {# Query mode loading state #}
                                    <template x-if="isQueryMode && queryLoading && !isRefreshing">
                                        <div class="flex items-center justify-center py-8 text-stone-500">
                                            <svg class="animate-spin h-5 w-5 mr-2" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24">
                                                <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                                                <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
                                            </svg>
                                            Loading data...
                                        </div>
                                    </template>

                                    {# Query mode error state #}
                                    <template x-if="isQueryMode && queryError">
                                        <div class="p-3 bg-red-50 border border-red-200 rounded-lg text-sm">
                                            <div class="flex items-center justify-between text-red-700">
                                                <span x-text="queryError"></span>
                                                <button @click="manualRefresh()" class="ml-2 px-2 py-1 bg-red-100 hover:bg-red-200 rounded text-xs">
                                                    Retry
                                                </button>
                                            </div>
                                        </div>
                                    </template>

                                    {# Table header with refresh controls for query mode #}
                                    <template x-if="isQueryMode && !queryLoading && !queryError && displayColumns.length > 0">
                                        <div class="flex items-center justify-between mb-2 text-xs text-stone-500">
                                            <div class="flex items-center gap-2">
                                                <span x-show="lastFetchTime" x-text="'Updated ' + lastFetchTimeFormatted"></span>
                                                <template x-if="isRefreshing">
                                                    <span class="flex items-center">
                                                        <svg class="animate-spin h-3 w-3 mr-1" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24">
                                                            <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                                                            <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
                                                        </svg>
                                                        Refreshing...
                                                    </span>
                                                </template>
                                                <span x-show="isStatic" class="px-1.5 py-0.5 bg-stone-100 rounded text-stone-600" title="Data is not refreshed in the background; it still reloads when the page loads.">No auto-refresh</span>
                                            </div>
                                            <button @click="manualRefresh()" :disabled="queryLoading" class="px-2 py-1 text-amber-700 hover:text-amber-800 disabled:opacity-50" title="Refresh data">
                                                <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"/>
                                                </svg>
                                            </button>
                                        </div>
                                    </template>

                                    {# Table display #}
                                    <template x-if="displayColumns.length > 0 && !queryLoading">
                                        <div class="overflow-x-auto">
                                            <table class="min-w-full divide-y divide-stone-200">
                                                <thead class="bg-stone-50">
                                                    <tr>
                                                        <template x-for="col in displayColumns" :key="col.id">
                                                            <th
                                                                data-no-activate
                                                                scope="col"
                                                                @click="toggleSort(col.id)"
                                                                @keydown.enter.prevent="toggleSort(col.id)"
                                                                @keydown.space.prevent="toggleSort(col.id)"
                                                                tabindex="0"
                                                                :aria-sort="sortColumn === col.id ? (sortDirection === 'asc' ? 'ascending' : 'descending') : 'none'"
                                                                class="px-3 py-2 text-left text-xs font-medium text-stone-500 uppercase tracking-wider cursor-pointer hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-amber-400"
                                                            >
                                                                <span x-text="col.label"></span>
                                                                <span x-show="sortColumn === col.id" x-text="sortDirection === 'asc' ? ' ▲' : ' ▼'"></span>
                                                                <span x-show="sortColumn === col.id" class="sr-only" x-text="sortDirection === 'asc' ? ', sorted ascending' : ', sorted descending'"></span>
                                                            </th>
                                                        </template>
                                                    </tr>
                                                </thead>
                                                <tbody class="bg-white divide-y divide-stone-200">
                                                    <template x-for="(row, rowIdx) in displayRows" :key="row.id != null ? 'id:' + JSON.stringify(row.id) : 'idx:' + rowIdx">
                                                        <tr>
                                                            <template x-for="col in displayColumns" :key="col.id">
                                                                <td class="px-3 py-2 text-sm text-stone-900" x-text="row[col.id] ?? ''"></td>
                                                            </template>
                                                        </tr>
                                                    </template>
                                                </tbody>
                                            </table>
                                        </div>
                                    </template>

                                    {# Empty state #}
                                    <template x-if="displayColumns.length === 0 && !queryLoading && !queryError">
                                        <p class="text-stone-400 text-sm">No table data</p>
                                    </template>
                                </div>
                            </template>

                            {# Edit mode #}
                            <template x-if="editMode">
                                <div class="space-y-4">
                                    {# Data Source Section #}
                                    <div class="p-3 bg-stone-50 rounded-lg border border-stone-200"
                                         @table-query-selected="selectQuery($event.detail)"
                                         @table-query-cleared="clearQuery()">
                                        <div class="flex items-center gap-3 flex-wrap">
                                            <label class="text-sm font-medium text-stone-700">Data Source:</label>
                                            {# Query autocomplete or Manual indicator #}
                                            <div class="w-48"
                                                 x-data="singleEntitySelector({
                                                     entity: 'query',
                                                     selected: queryId ? [{ ID: queryId, Name: selectedQueryName || ('Query #' + queryId) }] : [],
                                                     onChange: (change) => {
                                                         if (change.added[0]) {
                                                             $dispatch('table-query-selected', change.added[0].raw);
                                                         } else if (change.removed.length && !change.current.length) {
                                                             $dispatch('table-query-cleared');
                                                         }
                                                     }
                                                 })"
                                                 class="relative">
                                                <template x-if="!addModeForTag">
                                                    <div>
                                                        <div class="flex items-center gap-1">
                                                        <input
                                                            x-ref="autocompleter"
                                                            aria-label="Query"
                                                            type="text"
                                                            x-bind="inputEvents"
                                                            class="w-full px-2 py-1 text-sm border border-stone-300 rounded focus:ring-amber-600 focus:border-amber-600"
                                                            :placeholder="selectedResults.length ? '' : 'Search queries...'"
                                                            autocomplete="off"
                                                        >
                                                        {% include "/partials/form/entityBrowseButton.tpl" %}
                                                        </div>
                                                        {# Dropdown results #}
                                                        <template x-if="dropdownActive && results.length > 0">
                                                            <div class="absolute z-20 mt-1 w-48 bg-white border border-stone-200 rounded shadow-lg max-h-48 overflow-y-auto">
                                                                <template x-for="(result, index) in results" :key="result.ID">
                                                                    <div
                                                                        class="px-3 py-1.5 cursor-pointer text-sm truncate"
                                                                        :class="{'bg-amber-700 text-white': index === selectedIndex, 'hover:bg-stone-50': index !== selectedIndex}"
                                                                        @mousedown="setActiveIndex(index); pushVal($event)"
                                                                        {# mousemove, not mouseover: a list opening under a resting pointer gets a hover update with no movement, which must not take the active option from the keyboard. #}
                                                                        @mousemove="setActiveIndex(index)"
                                                                        x-text="result.Name"
                                                                    ></div>
                                                                </template>
                                                            </div>
                                                        </template>
                                                        {# Selected query chip #}
                                                        <template x-if="selectedResults.length > 0">
                                                            <div class="flex flex-wrap gap-1 mt-1">
                                                                <template x-for="item in selectedResults" :key="item.ID">
                                                                    <span class="inline-flex items-center gap-1 px-2 py-0.5 bg-amber-100 text-amber-800 rounded text-xs">
                                                                        <span x-text="item.Name" class="truncate max-w-[150px]"></span>
                                                                        <button type="button" @click="removeItem(item)"
                                                                                :aria-label="'Remove ' + item.Name"
                                                                                class="remove-target hover:text-amber-700">&times;</button>
                                                                    </span>
                                                                </template>
                                                            </div>
                                                        </template>
                                                    </div>
                                                </template>
                                            </div>
                                            <template x-if="isQueryMode">
                                                <label class="flex items-center gap-1.5 text-sm text-stone-600" title="Don't refresh the query result in the background. Data still reloads when the page is opened.">
                                                    <input type="checkbox" x-model="isStatic" @change="saveContent()" class="rounded border-stone-300">
                                                    <span>No auto-refresh</span>
                                                </label>
                                            </template>
                                        </div>

                                        {# Query mode: parameters and preview #}
                                        <template x-if="isQueryMode">
                                            <div class="mt-3 pt-3 border-t border-stone-200 space-y-2">
                                                {# Query parameters #}
                                                <div class="flex items-start gap-2 flex-wrap">
                                                    <span class="text-xs text-stone-500 pt-1">Params:</span>
                                                    <template x-for="row in queryParamRows" :key="row.id">
                                                        <span class="inline-flex items-center gap-1 px-2 py-0.5 bg-stone-100 rounded text-xs">
                                                            <input type="text" :value="row.key" @input="updateParamKey(row.id, $event.target.value, { refetch: false })" @change="updateParamKey(row.id, $event.target.value)"
                                                                   class="font-mono w-20 px-1 bg-white border border-stone-300 rounded" placeholder="name"
                                                                   aria-label="Parameter name">
                                                            <span class="text-stone-400">=</span>
                                                            <input type="text" :value="row.value" @input="updateParamValue(row.id, $event.target.value, { refetch: false })" @change="updateParamValue(row.id, $event.target.value)"
                                                                   class="font-mono w-24 px-1 bg-white border border-stone-300 rounded" placeholder="value"
                                                                   aria-label="Parameter value">
                                                            <button @click="removeQueryParam(row.id)" class="text-stone-400 hover:text-red-500" aria-label="Remove parameter">&times;</button>
                                                        </span>
                                                    </template>
                                                    <button @click="addQueryParam()" class="text-xs text-amber-700 hover:underline">+ param</button>
                                                </div>
                                                {# Preview info #}
                                                <div class="flex items-center gap-2 text-xs text-stone-500">
                                                    <span x-text="queryColumns.length + ' cols, ' + queryRows.length + ' rows'"></span>
                                                    <button @click="manualRefresh()" :disabled="queryLoading" class="text-amber-700 hover:underline disabled:opacity-50">
                                                        <span x-show="!queryLoading">refresh</span>
                                                        <span x-show="queryLoading">...</span>
                                                    </button>
                                                    <span x-show="queryError" class="text-red-500" x-text="queryError"></span>
                                                </div>
                                            </div>
                                        </template>
                                    </div>

                                    {# Manual mode editor #}
                                    <template x-if="!isQueryMode">
                                        <div class="space-y-3">
                                            <div>
                                                <p class="text-sm font-medium text-stone-700 mb-1">Columns</p>
                                                <div class="space-y-1">
                                                    <template x-for="(col, idx) in columns" :key="col.id">
                                                        <div class="flex items-center gap-2">
                                                            <input
                                                                type="text"
                                                                x-model="col.label"
                                                                @input="saveContentDebounced()"
                                                                @blur="saveContent()"
                                                                class="flex-1 p-1 border border-stone-300 rounded text-sm"
                                                                placeholder="Column label"
                                                                :aria-label="'Label for column ' + (idx + 1)"
                                                            >
                                                            <button @click="removeColumn(idx)"
                                                                    :aria-label="'Remove column ' + (idx + 1) + (col.label ? ': ' + col.label : '')"
                                                                    class="remove-target text-red-700 hover:text-red-800 text-sm">&times;</button>
                                                        </div>
                                                    </template>
                                                    <button @click="addColumn()" class="text-sm text-amber-700 hover:underline">+ Add column</button>
                                                </div>
                                            </div>
                                            <div>
                                                <p class="text-sm font-medium text-stone-700 mb-1">Rows</p>
                                                <div class="space-y-1">
                                                    <template x-for="(row, rowIdx) in rows" :key="row.id != null ? 'id:' + JSON.stringify(row.id) : 'idx:' + rowIdx">
                                                        <div class="flex items-center gap-2">
                                                            <template x-for="col in columns" :key="col.id">
                                                                <input
                                                                    type="text"
                                                                    x-model="row[col.id]"
                                                                    @input="saveContentDebounced()"
                                                                    @blur="saveContent()"
                                                                    class="flex-1 p-1 border border-stone-300 rounded text-sm"
                                                                    :placeholder="col.label"
                                                                    :aria-label="(col.label || 'Column') + ', row ' + (rowIdx + 1)"
                                                                >
                                                            </template>
                                                            <button @click="removeRow(rowIdx)"
                                                                    :aria-label="'Remove row ' + (rowIdx + 1)"
                                                                    class="remove-target text-red-700 hover:text-red-800 text-sm">&times;</button>
                                                        </div>
                                                    </template>
                                                    <button @click="addRow()" class="text-sm text-amber-700 hover:underline">+ Add row</button>
                                                </div>
                                            </div>
                                        </div>
                                    </template>

                                </div>
                            </template>
                        </div>
                    </template>

                    {# Calendar block #}
                    <template x-if="block.type === 'calendar'">
                        <div x-data="blockCalendar(block, (id, content) => updateBlockContent(id, content), (id, state) => updateBlockState(id, state), () => blockEditing(block.id), noteId, (id, content) => updateBlockContentDebounced(id, content))" x-init="init()">
                            {# View mode #}
                            <template x-if="!editMode">
                                <div class="calendar-block">
                                    {# Header #}
                                    {# Finding 55: this row did not wrap, so at 390px the Month and #}
                                    {# Agenda buttons were laid out at x=343-407 and x=407-479 —     #}
                                    {# both past the viewport, inside an overflow-x:hidden ancestor  #}
                                    {# (clientWidth 110 against scrollWidth 136) and with the        #}
                                    {# document not scrolling horizontally, so neither could ever be #}
                                    {# reached or tapped on a phone.                                 #}
                                    <div class="flex flex-wrap items-center justify-between gap-2 mb-4">
                                        <div class="flex flex-wrap items-center gap-2">
                                            {# Month navigation - only shown in month view #}
                                            <template x-if="view === 'month'">
                                                <div class="flex items-center gap-2">
                                                    <button @click="prevMonth()" class="p-1 hover:bg-stone-100 rounded" title="Previous">
                                                        <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 19l-7-7 7-7"/>
                                                        </svg>
                                                    </button>
                                                    <span class="text-lg font-semibold w-36 text-center" x-text="currentMonth + ' ' + currentYear"></span>
                                                    <button @click="nextMonth()" class="p-1 hover:bg-stone-100 rounded" title="Next">
                                                        <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7"/>
                                                        </svg>
                                                    </button>
                                                </div>
                                            </template>
                                            {# Agenda title #}
                                            <template x-if="view === 'agenda'">
                                                <span class="text-lg font-semibold">Upcoming Events</span>
                                            </template>
                                        </div>
                                        <div class="flex flex-wrap items-center gap-2">
                                            <template x-if="isRefreshing">
                                                <span class="text-xs text-stone-400 flex items-center">
                                                    <svg class="animate-spin h-3 w-3 mr-1" fill="none" viewBox="0 0 24 24">
                                                        <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                                                        <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z"></path>
                                                    </svg>
                                                </span>
                                            </template>
                                            <button @click="openEventModalForDay(currentDate)"
                                                    class="px-3 py-1 text-sm bg-amber-700 text-white rounded hover:bg-amber-800">
                                                + Add Event
                                            </button>
                                            <div class="flex border border-stone-200 rounded overflow-hidden text-sm">
                                                <button @click="setView('month')" class="px-3 py-1" :class="view === 'month' ? 'bg-amber-700 text-white' : 'bg-white hover:bg-stone-50'">Month</button>
                                                <button @click="setView('agenda')" class="px-3 py-1" :class="view === 'agenda' ? 'bg-amber-700 text-white' : 'bg-white hover:bg-stone-50'">Agenda</button>
                                            </div>
                                        </div>
                                    </div>

                                    {# Error #}
                                    <template x-if="error">
                                        <div class="p-3 bg-red-50 border border-red-200 rounded text-red-700 text-sm mb-4">
                                            <span x-text="error"></span>
                                            <button @click="fetchEvents(true)" class="ml-2 underline">Retry</button>
                                        </div>
                                    </template>

                                    {# Month view - show even while loading to prevent layout jump #}
                                    <template x-if="view === 'month'">
                                        <div class="relative" :class="{ 'opacity-60': loading }">
                                            <div class="grid grid-cols-7 gap-px bg-stone-200 rounded overflow-hidden">
                                                <template x-for="day in ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']">
                                                    <div class="bg-stone-50 py-2 text-center text-xs font-medium text-stone-500" x-text="day"></div>
                                                </template>
                                                {# Finding 49: all 35 day cells were bare <div>s with a click handler —   #}
                                                {# 0 focusable, 0 with a role — so the only keyboard route to "add an     #}
                                                {# event on this day" did not exist; the generic "+ Add Event" button     #}
                                                {# cannot target a day.                                                   #}
                                                {#                                                                        #}
                                                {# The cell itself must NOT become the button. It contains the event      #}
                                                {# chips, the "+N more" toggle and the expanded-day popover with its own  #}
                                                {# close and "add" buttons — a <button> (or role=button) may not contain  #}
                                                {# interactive descendants, and the parser hoists a nested <button> out   #}
                                                {# of its parent entirely. So the *day number* is the control, the chips  #}
                                                {# and the toggle become buttons in their own right, and the cell keeps   #}
                                                {# its click handler purely as a redundant mouse affordance.              #}
                                                {# type=button throughout: a bare <button> submits the enclosing form.    #}
                                                <template x-for="day in monthDays" :key="day.date.toISOString()">
                                                    <div class="bg-white min-h-[80px] p-1 relative cursor-pointer hover:bg-amber-50 transition-colors"
                                                         data-no-activate
                                                         @click="openEventModalForDay(day.date)"
                                                         :class="{ 'bg-stone-50 hover:bg-stone-100': !day.isCurrentMonth, 'ring-2 ring-amber-600 ring-inset': isToday(day.date) }">
                                                        <button type="button"
                                                                @click.stop="openEventModalForDay(day.date)"
                                                                :aria-label="'Add an event on ' + day.date.toLocaleDateString('default', { weekday: 'long', month: 'long', day: 'numeric' })"
                                                                class="calendar-day-number text-xs"
                                                                :class="day.isCurrentMonth ? 'text-stone-700' : 'text-stone-400'"
                                                                x-text="day.date.getDate()"></button>
                                                        <div class="mt-1 space-y-0.5">
                                                            <template x-for="event in getEventsForDay(day.date).slice(0, 3)" :key="event.id">
                                                                <button type="button"
                                                                     @click.stop="isCustomEvent(event) ? openEventModalForEdit(event) : null"
                                                                     :disabled="!isCustomEvent(event)"
                                                                     class="text-xs px-1 py-0.5 rounded truncate block w-full text-left"
                                                                     :class="isCustomEvent(event) ? 'cursor-pointer hover:opacity-80' : 'cursor-default'"
                                                                     :style="'background-color: ' + getCalendarColor(event.calendarId) + '20; color: ' + getCalendarColor(event.calendarId)"
                                                                     :title="event.title + (event.location ? ' @ ' + event.location : '') + (isCustomEvent(event) ? ' (click to edit)' : '')"
                                                                     x-text="event.allDay ? event.title : formatEventTime(event) + ' ' + event.title">
                                                                </button>
                                                            </template>
                                                            <template x-if="getEventsForDay(day.date).length > 3">
                                                                <button type="button"
                                                                     @click.stop="toggleExpandedDay(day.date)"
                                                                     :aria-expanded="isExpanded(day.date)"
                                                                     :aria-label="'Show all ' + getEventsForDay(day.date).length + ' events on ' + day.date.toLocaleDateString('default', { month: 'long', day: 'numeric' })"
                                                                     class="text-xs text-amber-700 hover:text-amber-800 px-1 cursor-pointer"
                                                                     x-text="'+' + (getEventsForDay(day.date).length - 3) + ' more'"></button>
                                                            </template>
                                                        </div>
                                                        {# Expanded events popover #}
                                                        <template x-if="isExpanded(day.date)">
                                                            <div class="absolute z-20 left-0 top-full mt-1 w-64 bg-white border border-stone-200 rounded-lg shadow-lg p-2"
                                                                 @click.stop
                                                                 @click.away="closeExpandedDay()">
                                                                <div class="flex justify-between items-center mb-2 pb-1 border-b">
                                                                    <span class="text-sm font-medium" x-text="day.date.toLocaleDateString('default', { weekday: 'short', month: 'short', day: 'numeric' })"></span>
                                                                    <button type="button" @click="closeExpandedDay()" aria-label="Close day details" class="remove-target text-stone-400 hover:text-stone-600">
                                                                        <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                                                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"/>
                                                                        </svg>
                                                                    </button>
                                                                </div>
                                                                <div class="space-y-1 max-h-48 overflow-y-auto">
                                                                    <template x-for="event in getEventsForDay(day.date)" :key="event.id">
                                                                        <button type="button"
                                                                             @click.stop="if (isCustomEvent(event)) { openEventModalForEdit(event); closeExpandedDay(); }"
                                                                             :disabled="!isCustomEvent(event)"
                                                                             class="text-xs px-2 py-1 rounded block w-full text-left"
                                                                             :class="isCustomEvent(event) ? 'cursor-pointer hover:opacity-80' : 'cursor-default'"
                                                                             :style="'background-color: ' + getCalendarColor(event.calendarId) + '20; color: ' + getCalendarColor(event.calendarId)">
                                                                            <div class="font-medium" x-text="event.title"></div>
                                                                            <div class="opacity-75" x-text="formatEventTime(event)"></div>
                                                                        </button>
                                                                    </template>
                                                                </div>
                                                                <button type="button" @click="openEventModalForDay(day.date); closeExpandedDay()"
                                                                        class="w-full mt-2 pt-1 border-t text-xs text-amber-700 hover:text-amber-800">
                                                                    + Add event
                                                                </button>
                                                            </div>
                                                        </template>
                                                    </div>
                                                </template>
                                            </div>
                                        </div>
                                    </template>

                                    {# Agenda view - show even while loading to prevent layout jump #}
                                    <template x-if="view === 'agenda'">
                                        <div class="space-y-4 relative" :class="{ 'opacity-60': loading }">
                                            <template x-if="agendaEvents.length === 0">
                                                <div class="text-center py-8 text-stone-400">No upcoming events</div>
                                            </template>
                                            <template x-for="group in agendaEvents" :key="group.date.toISOString()">
                                                <div>
                                                    <div class="text-sm font-medium text-stone-600 mb-2" x-text="formatAgendaDate(group.date)"></div>
                                                    <div class="space-y-2">
                                                        <template x-for="event in group.events" :key="event.id">
                                                            <div data-no-activate @click="isCustomEvent(event) ? openEventModalForEdit(event) : goToEventMonth(event)"
                                                                 class="flex items-start gap-3 p-2 rounded hover:bg-stone-50 cursor-pointer"
                                                                 :title="isCustomEvent(event) ? 'Click to edit' : 'Click to view in month'">
                                                                <div class="w-1 h-full min-h-[40px] rounded" :style="'background-color: ' + getCalendarColor(event.calendarId)"></div>
                                                                <div class="flex-1 min-w-0">
                                                                    <div class="font-medium text-sm flex items-center gap-1">
                                                                        <span x-text="event.title"></span>
                                                                        <template x-if="isCustomEvent(event)">
                                                                            <svg class="w-3 h-3 text-stone-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                                                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15.232 5.232l3.536 3.536m-2.036-5.036a2.5 2.5 0 113.536 3.536L6.5 21.036H3v-3.572L16.732 3.732z"/>
                                                                            </svg>
                                                                        </template>
                                                                    </div>
                                                                    <div class="text-xs text-stone-500">
                                                                        <span x-text="formatEventTime(event)"></span>
                                                                        <span x-show="event.location" class="ml-2">@ <span x-text="event.location"></span></span>
                                                                    </div>
                                                                    <div x-show="event.description" class="text-xs text-stone-400 mt-1 line-clamp-2" x-text="event.description"></div>
                                                                </div>
                                                                <div class="text-xs px-2 py-0.5 rounded"
                                                                     :style="'background-color: ' + getCalendarColor(event.calendarId) + '20; color: ' + getCalendarColor(event.calendarId)"
                                                                     x-text="getCalendarName(event.calendarId)">
                                                                </div>
                                                            </div>
                                                        </template>
                                                    </div>
                                                </div>
                                            </template>
                                        </div>
                                    </template>

                                    {# Empty state #}
                                    <template x-if="calendars.length === 0 && customEvents.length === 0 && !loading">
                                        <div class="text-center py-8 text-stone-400">
                                            <p>No calendars or events yet.</p>
                                            <p class="text-sm mt-1">Click "+ Add Event" to create an event or "Edit Blocks" to add calendars.</p>
                                        </div>
                                    </template>

                                    {# Event Modal #}
                                    <template x-if="showEventModal">
                                        <div class="fixed inset-0 z-50 flex items-center justify-center" data-no-activate role="dialog" aria-modal="true" aria-labelledby="event-modal-heading" x-trap.noscroll="showEventModal" @keydown.escape.window="closeEventModal()">
                                            <div class="absolute inset-0 bg-black/50" @click="closeEventModal()"></div>
                                            <div class="relative bg-white rounded-lg shadow-xl w-full max-w-md mx-4 p-6">
                                                <h3 id="event-modal-heading" class="text-lg font-semibold mb-4" x-text="editingEvent ? 'Edit Event' : 'New Event'"></h3>

                                                <form @submit.prevent="saveEvent()">
                                                    {# Title #}
                                                    <div class="mb-4">
                                                        <label for="event-title" class="block text-sm font-medium font-mono text-stone-700 mb-1">Title</label>
                                                        <input id="event-title" type="text" x-model="eventForm.title" required
                                                               class="w-full px-3 py-2 border border-stone-300 rounded focus:ring-amber-600 focus:border-amber-600">
                                                    </div>

                                                    {# All Day toggle #}
                                                    <label class="flex items-center gap-2 mb-4 cursor-pointer">
                                                        <input type="checkbox" x-model="eventForm.allDay" class="rounded border-stone-300 text-amber-700 focus:ring-amber-600">
                                                        <span class="text-sm">All day event</span>
                                                    </label>

                                                    {# Start date/time #}
                                                    <div class="grid grid-cols-2 gap-3 mb-4">
                                                        <div>
                                                            <label for="event-start-date" class="block text-sm font-medium font-mono text-stone-700 mb-1">Start Date</label>
                                                            <input id="event-start-date" type="date" x-model="eventForm.startDate" required
                                                                   class="w-full px-3 py-2 border border-stone-300 rounded focus:ring-amber-600 focus:border-amber-600">
                                                        </div>
                                                        <div x-show="!eventForm.allDay">
                                                            <label for="event-start-time" class="block text-sm font-medium font-mono text-stone-700 mb-1">Start Time</label>
                                                            <input id="event-start-time" type="time" x-model="eventForm.startTime"
                                                                   class="w-full px-3 py-2 border border-stone-300 rounded focus:ring-amber-600 focus:border-amber-600">
                                                        </div>
                                                    </div>

                                                    {# End date/time #}
                                                    <div class="grid grid-cols-2 gap-3 mb-4">
                                                        <div>
                                                            <label for="event-end-date" class="block text-sm font-medium font-mono text-stone-700 mb-1">End Date</label>
                                                            <input id="event-end-date" type="date" x-model="eventForm.endDate" required
                                                                   :min="eventForm.startDate"
                                                                   class="w-full px-3 py-2 border border-stone-300 rounded focus:ring-amber-600 focus:border-amber-600">
                                                        </div>
                                                        <div x-show="!eventForm.allDay">
                                                            <label for="event-end-time" class="block text-sm font-medium font-mono text-stone-700 mb-1">End Time</label>
                                                            <input id="event-end-time" type="time" x-model="eventForm.endTime"
                                                                   class="w-full px-3 py-2 border border-stone-300 rounded focus:ring-amber-600 focus:border-amber-600">
                                                        </div>
                                                    </div>

                                                    {# Location #}
                                                    <div class="mb-4">
                                                        <label for="event-location" class="block text-sm font-medium font-mono text-stone-700 mb-1">Location (optional)</label>
                                                        <input id="event-location" type="text" x-model="eventForm.location"
                                                               class="w-full px-3 py-2 border border-stone-300 rounded focus:ring-amber-600 focus:border-amber-600">
                                                    </div>

                                                    {# Description #}
                                                    <div class="mb-4">
                                                        <label for="event-description" class="block text-sm font-medium font-mono text-stone-700 mb-1">Description (optional)</label>
                                                        <textarea id="event-description" x-model="eventForm.description" rows="2"
                                                                  class="w-full px-3 py-2 border border-stone-300 rounded resize-none focus:ring-amber-600 focus:border-amber-600"></textarea>
                                                    </div>

                                                    {# Actions #}
                                                    <div class="flex justify-between pt-2">
                                                        <div>
                                                            <button x-show="editingEvent" type="button" @click="deleteEvent()"
                                                                    class="px-4 py-2 text-red-700 hover:text-red-800 text-sm">
                                                                Delete
                                                            </button>
                                                        </div>
                                                        <div class="flex gap-2">
                                                            <button type="button" @click="closeEventModal()"
                                                                    class="px-4 py-2 border border-stone-300 rounded hover:bg-stone-50 text-sm">Cancel</button>
                                                            <button type="submit"
                                                                    class="px-4 py-2 bg-amber-700 text-white rounded hover:bg-amber-800 text-sm">Save</button>
                                                        </div>
                                                    </div>
                                                </form>
                                            </div>
                                        </div>
                                    </template>
                                </div>
                            </template>

                            {# Edit mode #}
                            <template x-if="editMode">
                                <div class="space-y-4">
                                    {# Configured calendars #}
                                    <div>
                                        <p class="text-sm font-medium text-stone-700 mb-2">Calendars</p>
                                        <template x-if="calendars.length === 0">
                                            <p class="text-sm text-stone-400">No calendars configured</p>
                                        </template>
                                        <div class="space-y-2">
                                            <template x-for="cal in calendars" :key="cal.id">
                                                <div class="flex items-center gap-2 p-2 bg-stone-50 rounded">
                                                    <div class="relative">
                                                        <button @click="showColorPicker = showColorPicker === cal.id ? null : cal.id"
                                                                class="w-6 h-6 rounded border border-stone-300 cursor-pointer"
                                                                :style="'background-color: ' + cal.color">
                                                        </button>
                                                        <template x-if="showColorPicker === cal.id">
                                                            <div class="absolute top-8 left-0 z-10 p-2 bg-white border rounded shadow-lg flex flex-wrap gap-1 w-32">
                                                                <template x-for="color in ['#3b82f6', '#10b981', '#f59e0b', '#ef4444', '#8b5cf6', '#ec4899', '#06b6d4', '#f97316']">
                                                                    <button @click="updateCalendarColor(cal.id, color)"
                                                                            class="w-6 h-6 rounded border"
                                                                            :style="'background-color: ' + color"
                                                                            :class="cal.color === color ? 'ring-2 ring-offset-1 ring-stone-400' : ''">
                                                                    </button>
                                                                </template>
                                                            </div>
                                                        </template>
                                                    </div>
                                                    <input type="text" :value="cal.name"
                                                           @input="updateCalendarName(cal.id, $event.target.value, { debounced: true })"
                                                           @blur="updateCalendarName(cal.id, $event.target.value)"
                                                           class="flex-1 px-2 py-1 text-sm border border-stone-300 rounded">
                                                    <span class="text-xs text-stone-400" x-text="cal.source.type === 'url' ? 'URL' : 'File'"></span>
                                                    <button @click="removeCalendar(cal.id)" class="text-red-700 hover:text-red-800 p-1" title="Remove">
                                                        <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"/>
                                                        </svg>
                                                    </button>
                                                </div>
                                            </template>
                                        </div>
                                    </div>

                                    {# Add calendar #}
                                    <div class="pt-2 border-t border-stone-200">
                                        <p class="text-sm font-medium text-stone-700 mb-2">Add Calendar</p>
                                        <div class="space-y-2">
                                            <div class="flex gap-2">
                                                <input type="url" x-model="newUrl"
                                                       @keydown.enter="addCalendarFromUrl()"
                                                       placeholder="Paste ICS calendar URL..."
                                                       class="flex-1 px-3 py-2 text-sm border border-stone-300 rounded">
                                                <button @click="addCalendarFromUrl()"
                                                        :disabled="!newUrl.trim()"
                                                        class="px-3 py-2 bg-amber-700 text-white text-sm rounded hover:bg-amber-800 disabled:opacity-50 disabled:cursor-not-allowed">
                                                    Add URL
                                                </button>
                                            </div>
                                            <button @click="openResourcePicker()"
                                                    class="w-full py-2 px-4 border-2 border-dashed border-stone-300 rounded-lg text-stone-500 hover:border-amber-400 hover:text-amber-700 transition-colors text-sm">
                                                + Select ICS File from Resources
                                            </button>
                                        </div>
                                    </div>
                                </div>
                            </template>
                        </div>
                    </template>

                    {# Note app: preview, Exposure panel and Approve dialog (blockApp.js) #}
                    <template x-if="block.type === 'app'">
                        <div>{% include "/partials/blockApp.tpl" %}</div>
                    </template>

                    {# Plugin block (enabled) #}
                    <template x-if="block.type.startsWith('plugin:') && blockTypes.find(bt => bt.type === block.type)">
                        <div x-data="blockPlugin(() => block, () => blockEditing(block.id), () => getBlockTypeLabel(block.type))"
                             x-effect="loadRender()">
                            <template x-if="renderLoading && !renderedHtml">
                                <div class="text-stone-500 text-sm py-4 text-center" role="status" x-text="'Loading ' + label + '…'"></div>
                            </template>
                            <template x-if="renderError">
                                <div class="p-3 bg-red-50 border border-red-200 rounded text-red-700 text-sm" x-text="renderError"></div>
                            </template>
                            <template x-if="renderedHtml">
                                <div x-html="renderedHtml" class="plugin-block-content"
                                     :inert="renderLoading || !!renderError"
                                     :aria-busy="renderLoading"></div>
                            </template>
                        </div>
                    </template>

                    {# Plugin block (unavailable - plugin disabled, or not opened to this account) #}
                    <template x-if="block.type.startsWith('plugin:') && !blockTypes.find(bt => bt.type === block.type)">
                        <div class="p-4 bg-stone-50 border border-stone-200 rounded text-stone-500 text-sm">
                            This block requires the "<span x-text="block.type.split(':')[1]"></span>" plugin, which is not available.
                        </div>
                    </template>
                </div>
                {# A failed save shows here, in both modes (a state save fails in view mode too): a red rule in the gutter (a border, so it survives forced colors) and one line with the reason and Retry. The alert is inserted when the status enters error, so it is announced once; it is the only announcement of a failure. #}
                <template x-if="saveStatus[block.id] === 'error'">
                    <div class="block-save-error font-sans" role="alert" data-block-save-error>
                        <span class="block-save-rule" aria-hidden="true"></span>
                        <span><span class="font-semibold">Not saved.</span> <span data-block-save-detail x-text="saveError[block.id] || 'save failed'"></span></span>
                        <button type="button" data-block-save-retry
                                :aria-label="(retrying[block.id] ? 'Retrying, block ' : 'Retry, block ') + (index + 1)"
                                :aria-disabled="retrying[block.id] ? 'true' : null"
                                :class="retrying[block.id] && 'opacity-60 cursor-progress'"
                                @click="retrySave(block.id)"
                                class="block-save-retry focus-visible:ring-2 ring-amber-600 focus:outline-hidden"><span x-text="retrying[block.id] ? 'Retrying…' : 'Retry'">Retry</span></button>
                        {# The typed text can always be taken out: it is only in the editor, and in the local draft. #}
                        <button type="button" data-block-save-copy
                                x-show="hasUnsavedText(block.id)"
                                :aria-label="'Copy text, block ' + (index + 1)"
                                @click="copyUnsaved(block.id)"
                                class="block-save-retry focus-visible:ring-2 ring-amber-600 focus:outline-hidden">Copy text</button>
                        {# The way out of a save the server will never accept. In view mode (a state save: a tick, a sort) there is no typed text to give up, so only Retry shows. #}
                        <button type="button" data-block-save-discard
                                x-show="editMode"
                                :aria-label="'Discard changes, block ' + (index + 1)"
                                @click="discardBlock(block.id, $el)"
                                class="block-save-retry focus-visible:ring-2 ring-amber-600 focus:outline-hidden">Discard changes</button>
                    </div>
                </template>
                <template x-if="saveRetrying[block.id] && saveStatus[block.id] !== 'error'">
                    <p class="block-save-retrying font-sans" data-block-save-retrying>Retrying&hellip;</p>
                </template>
                {# Text typed on the last visit that never reached the server (a crash, a killed tab, a confirmed leave), kept in this browser. Restore puts it back and saves it; a draft whose block has changed since offers Copy text and Dismiss only, so it never overwrites a newer save. #}
                <template x-if="drafts[block.id]">
                    <div class="block-draft font-sans" role="group" aria-label="Unsaved text from your last visit" data-block-draft>
                        <p class="block-draft-title" x-text="drafts[block.id].stale ? 'Unsaved text from your last visit. This block has changed since, so it can only be copied.' : 'Unsaved text from your last visit'"></p>
                        <p class="block-draft-text" data-block-draft-text x-text="drafts[block.id].text"></p>
                        <div class="block-draft-actions">
                            <button type="button" data-block-draft-restore x-show="!drafts[block.id].stale"
                                    :aria-label="'Restore, block ' + (index + 1)"
                                    @click="restoreDraft(block.id)"
                                    class="block-save-retry focus-visible:ring-2 ring-amber-600 focus:outline-hidden">Restore</button>
                            <button type="button" data-block-draft-copy
                                    :aria-label="'Copy text, block ' + (index + 1)"
                                    @click="copyDraft(block.id)"
                                    class="block-save-retry focus-visible:ring-2 ring-amber-600 focus:outline-hidden">Copy text</button>
                            <button type="button" data-block-draft-dismiss
                                    :aria-label="'Dismiss, block ' + (index + 1)"
                                    @click="dismissDraft(block.id)"
                                    class="block-save-retry focus-visible:ring-2 ring-amber-600 focus:outline-hidden">Dismiss</button>
                        </div>
                    </div>
                </template>
            </div>
        </template>
        </div>

        {# Empty state. A note with a description says "No blocks yet." (the description above it is content); without one the whole note is empty. In view mode "Start writing" enters edit mode and adds a text block; in edit mode the end inserter below is the way in. #}
        <div x-show="blocks.length === 0 && !loading" class="text-center py-4 text-stone-600" data-testid="note-empty-state">
            <p>{% if note.Description %}No blocks yet.{% else %}This note has no content yet.{% endif %}</p>
            <button type="button"
                    x-show="!editMode"
                    @click="startWriting()"
                    data-testid="note-start-writing"
                    class="mt-3 px-3 py-1 text-sm font-sans rounded border bg-white text-stone-700 border-stone-300 hover:bg-stone-50 focus-visible:ring-2 ring-amber-600 focus:outline-hidden">Start writing</button>
            <p x-show="editMode" class="text-sm mt-2">Add a block below to get started.</p>
        </div>

        {# The end inserter (edit mode only). The picker it opens is rendered once, at the end of .block-editor. #}
        <div x-show="editMode" class="mt-6">
            <button
                data-testid="add-block-trigger"
                data-picker-key="end"
                type="button"
                :aria-expanded="(pickerOpen && pickerOpenerKey === 'end').toString()"
                aria-haspopup="dialog"
                aria-controls="note-block-picker"
                @click="togglePickerFromEnd($el)"
                class="w-full py-2 border-2 border-dashed border-stone-300 rounded-lg text-stone-500 hover:border-amber-400 hover:text-amber-700 transition-colors focus-visible:ring-2 ring-amber-600 focus:outline-hidden"
            >
                + Add Block
            </button>
            {# The hint under the button, worded for touch: shown where the bar's hint is not (below md, and on a touch screen; public/index.css, .note-end-hint). #}
            <p class="note-end-hint text-xs text-stone-600 font-sans mt-2" data-testid="note-end-hint" x-text="touchHintText"></p>
            {# On a touch screen, or with forced colors on, nothing is hovered to reveal a block's handle: say how to get them all (shown by index.css only there). #}
            <p class="note-handles-hint text-xs text-stone-600 font-sans mt-2" data-testid="note-handles-hint">
                Tap a block to edit it. To see every block's handle, turn on Always show block handles<span class="sm:hidden"> (under More)</span>.
            </p>
        </div>
    </div>

    {# The insert picker (docs/plans/2026-12-17-note-editing-ux.md, section 2): one non-modal dialog, a direct child of .block-editor and outside every card, placed from the control that opened it (blockEditor.js, _placePicker). A search combobox with aria-activedescendant over a grouped listbox: focus stays in the input, so the options are not tab stops. Tab and Escape close it. #}
    <div id="note-block-picker"
         data-block-picker
         role="dialog"
         aria-modal="false"
         aria-label="Insert block"
         x-show="editMode && pickerOpen" x-cloak
         class="block-picker font-sans">
        <div class="block-picker-search">
            <svg class="w-4 h-4 shrink-0 text-stone-500" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><circle cx="11" cy="11" r="6"/><path d="M20 20l-4-4"/></svg>
            <input type="text"
                   data-block-picker-input
                   role="combobox"
                   :aria-expanded="(pickerOptions.length > 0).toString()"
                   aria-autocomplete="list"
                   aria-controls="add-block-listbox"
                   :aria-activedescendant="pickerActiveId"
                   aria-label="Search block types"
                   placeholder="Type to find a block"
                   autocomplete="off"
                   autocapitalize="off"
                   spellcheck="false"
                   x-model="pickerQuery"
                   @input="pickerInput()"
                   @keydown="pickerKeydown($event)"
                   class="block-picker-input focus:outline-hidden">
        </div>
        <div role="status" data-block-picker-status :class="pickerOptions.length === 0 ? 'block-picker-empty' : 'sr-only'" x-text="pickerStatus"></div>
        {# allowedBlockTypes, not blockTypes: the full list also drives rendering of blocks the note already has, and a type this note may not ADD can still be one it CONTAINS. The catalog only decorates it. #}
        <div id="add-block-listbox" role="listbox" aria-label="Block types" class="block-picker-list" x-show="pickerOptions.length > 0">
            <template x-for="group in pickerGroups" :key="group.id">
                <div role="group" :aria-labelledby="'add-block-group-' + group.id" class="block-picker-group">
                    <div :id="'add-block-group-' + group.id" class="block-picker-group-heading" x-text="group.label"></div>
                    <template x-for="opt in group.items" :key="opt.type">
                        <div role="option"
                             :id="pickerOptionId(opt)"
                             :aria-selected="(opt.index === pickerActive).toString()"
                             :data-block-type="opt.type"
                             :class="{ 'is-active': opt.index === pickerActive }"
                             class="block-picker-option"
                             @mousedown.prevent
                             @mousemove="pickerActive = opt.index"
                             @click="pickerChoose(opt)">
                            <span class="block-picker-icon" aria-hidden="true">
                                <template x-if="opt.iconPath">
                                    <svg class="w-5 h-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path :d="opt.iconPath"/></svg>
                                </template>
                                <template x-if="!opt.iconPath">
                                    <span x-text="opt.icon"></span>
                                </template>
                            </span>
                            <span class="block-picker-label" x-text="opt.label"></span>
                            <span class="block-picker-desc" x-text="opt.description"></span>
                        </div>
                    </template>
                </div>
            </template>
        </div>
        <p class="block-picker-footer"><span x-text="pickerPlatformMod"></span> Enter opens this from any text, heading or to-do &middot; Esc closes</p>
    </div>

    {# What Enter and the move chord do in a heading or to-do field, read when focus lands there (aria-describedby). #}
    <span id="note-block-hint-heading" class="sr-only" x-text="headingHintText">Enter adds a text block below. Alt+Up or Alt+Down moves the block.</span>
    <span id="note-block-hint-todo" class="sr-only" x-text="todoHintText">Enter adds an item. Alt+Up or Alt+Down moves the block.</span>

    {# Live region for screen reader announcements #}
    <div x-ref="liveRegion" data-live-region class="sr-only" aria-live="polite" aria-atomic="true"></div>


</div>
