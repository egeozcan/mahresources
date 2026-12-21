<div
    x-data="{
        rendered: false,
        // WCAG 2.1.4 'turn off': the header Settings menu's 'Single-key viewer shortcuts'.
        // Read like hoverCard.js previewsEnabled(): unset or null is on, and the value is a
        // boolean or a 'true'/'false' string.
        singleKeysOn() {
            const v = this.$store.savedSetting?.localSettings?.lightboxSingleKeys;
            if (v === undefined || v === null) return true;
            return v === true || v === 'true';
        },
        canNavigate(paging = false) {
            // A nested modal owns the keyboard while open.
            if (this.$store.lightbox.cropOpen || this.$store.confirmDialog.isOpen) return false;
            // Allow navigation unless focus is on a field, or on a video or audio element,
            // whose native controls seek with the arrow keys. PageUp/PageDown (paging) are not used by the
            // video controls or the tag search, so they stay a way to move on from both; the
            // Name and Description fields still block them, since navigating drops the edit.
            const activeEl = document.activeElement;
            if (!activeEl) return true;
            if (activeEl.isContentEditable) return false;
            if (activeEl.tagName === 'VIDEO' || activeEl.tagName === 'AUDIO') return paging;
            if (paging && activeEl.matches('[data-tag-editor-input]')) return true;
            // Leave Left/Right to scroll regions in the custom Info content, even at their edge.
            const customContent = !paging && activeEl.closest('[data-lightbox-custom-content]');
            if (customContent) {
                for (let el = activeEl; el !== customContent; el = el.parentElement) {
                    if (el.getAttribute('role') === 'region' && el.tabIndex === 0) return false;
                    if (el.scrollWidth > el.clientWidth && ['auto', 'scroll'].includes(getComputedStyle(el).overflowX)) return false;
                }
            }
            return !['INPUT', 'TEXTAREA', 'SELECT'].includes(activeEl.tagName);
        },
        canShortcut() {
            // For Space/Enter, which ACTIVATE the focused control: bail when focus is on a
            // button, video or audio element so they don't hijack button activation (BH: M3) or
            // play/pause (BH: H2), and bail inside a panel (BH: H3).
            if (this.$store.lightbox.cropOpen || this.$store.confirmDialog.isOpen) return false;
            const el = document.activeElement;
            if (!el) return true;
            if (['INPUT', 'TEXTAREA', 'SELECT', 'BUTTON', 'VIDEO', 'AUDIO'].includes(el.tagName)) return false;
            if (el.isContentEditable) return false;
            // A focused link: Enter follows it, and must not also toggle fullscreen.
            if (el.closest && el.closest('a[href]')) return false;
            if (el.closest && el.closest('[data-quick-tag-panel], [data-edit-panel]')) return false;
            return true;
        },
        canPanelShortcut(event) {
            // For the global letter/digit quick-tag shortcuts: still fire when a toolbar
            // or quick-tag-panel button is focused (so the keyboard tagging workflow works
            // right after a click, e.g. Cmd/Ctrl+Z right after clicking a quick-slot button),
            // but bail in a text field, the edit panel, or the auto-focused 'Add tag?' confirm
            // UI — which would otherwise eat the keystroke (BH: H3).
            if (this.$store.lightbox.cropOpen || this.$store.confirmDialog.isOpen) return false;
            // Single-key shortcuts turned off in Settings. The Cmd/Ctrl+Z bindings pass no
            // event, so they stay available.
            if (event && !this.singleKeysOn()) return false;
            // A bare letter/digit must not fire as part of a browser chord: Cmd/Ctrl+R
            // re-applied the previous image's tags on every page reload, and Ctrl+U undid a
            // tag change on view-source. The bindings that ARE chords (the meta/ctrl+z undo)
            // pass no event, so they still work. Alt too: Alt + 2 is a browser tab switch on Linux,
            // and with a slot focused, Alt chords move slots; neither may tag the image.
            if (event && (event.metaKey || event.ctrlKey || event.altKey)) return false;
            const el = document.activeElement;
            if (!el) return true;
            if (['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName)) return false;
            if (el.isContentEditable) return false;
            if (el.closest && el.closest('[data-edit-panel]')) return false;
            if (el.closest && el.closest('[data-tag-confirm-ui]')) return false;
            return true;
        },
        canMediaShortcut(event) {
            // Gate for the media keys (P , . < >), passed to $store.lightbox.handleMediaKeydown.
            // Shares canPanelShortcut's element checks, not its modifier rule.
            if (!this.singleKeysOn()) return false;
            if (this.$store.lightbox.cropOpen || this.$store.confirmDialog.isOpen) return false;
            if (this.$store.lightbox.isExpanded()) return false;
            if (event.metaKey) return false;
            // Browser chords stay browser chords, but AltGr (Windows reports it as ctrl+alt)
            // produces '<' and '>' on some layouts.
            if ((event.ctrlKey || event.altKey) && !event.getModifierState?.('AltGraph')) return false;
            if (event.repeat && (event.key === 'p' || event.key === 'P')) return false;
            // Active only while the viewer itself has focus (WCAG 2.1.4, 'active only on focus'),
            // and never inside a field, the edit panel or the confirm UI. A focused native
            // player is allowed: no engine's media controls use P , . < >, so they act on it.
            const el = document.activeElement;
            if (!el || !this.$root.contains(el)) return false;
            if (['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName)) return false;
            if (el.isContentEditable) return false;
            if (el.closest('[data-edit-panel], [data-tag-confirm-ui]')) return false;
            return true;
        },
        canCollectionEnter(event) {
            // Enter applies the open collection, except where it already means something:
            // a focused control activates itself. The open collection's own slot is the one
            // control that defers, since clicking it would close the collection unapplied.
            if (!this.canPanelShortcut(event) || event.repeat || event.shiftKey || event.altKey) return false;
            const el = document.activeElement;
            if (!el || el === document.body) return true;
            const slot = el.closest && el.closest('[data-quick-slot]');
            if (slot) return Number(slot.dataset.quickSlot) === this.$store.lightbox.expandedSlotIndex;
            return !(el.closest && el.closest('button, a[href], input, textarea, select, video, [contenteditable]'));
        }
    }"
    x-effect="if ($store.lightbox.isOpen) rendered = true"
    x-show="$store.lightbox.isOpen"
    x-cloak
    {# .noreturn (WS4 finding 74): the trap records whatever had focus when it #}
    {# activated and restores to it on release, which raced and then beat     #}
    {# close()'s own restore. close() owns that decision now.                 #}
    x-trap.noreturn="$store.lightbox.isOpen && !$store.lightbox.cropOpen && !$store.entityPicker.isOpen && !$store.confirmDialog.isOpen"
    @keydown.escape.window="$store.lightbox.isOpen && ($store.lightbox.cropOpen ? $store.lightbox.closeCrop() : ($store.lightbox.isExpanded() ? $store.lightbox.collapseExpanded() : $store.lightbox.handleEscape()))"
    {# Alt/Cmd + arrow is the browser's Back/Forward, which closes the viewer; Alpine's #}
    {# single-key listeners fire through those modifiers, so skip them here.            #}
    @keydown.arrow-left.window="$store.lightbox.isOpen && !$event.defaultPrevented && !$event.altKey && !$event.metaKey && canNavigate() && $store.lightbox.prev()"
    @keydown.arrow-right.window="$store.lightbox.isOpen && !$event.defaultPrevented && !$event.altKey && !$event.metaKey && canNavigate() && $store.lightbox.next()"
    {# canNavigate, like the arrows: PageUp/PageDown scroll a textarea, and navigating #}
    {# from inside the Description field threw the edit away.                         #}
    @keydown.page-up.window="$store.lightbox.isOpen && canNavigate(true) && ($event.preventDefault(), $store.lightbox.prev())"
    @keydown.page-down.window="$store.lightbox.isOpen && canNavigate(true) && ($event.preventDefault(), $store.lightbox.next())"
    @keydown.space.window="$store.lightbox.isOpen && singleKeysOn() && canShortcut() && ($event.preventDefault(), $store.lightbox.next())"
    {# With a tag collection open, Enter applies all of its tags instead of toggling fullscreen. A held #}
    {# Enter toggles nothing: its repeats would flip fullscreen right after applying a collection. #}
    @keydown.enter.window="$store.lightbox.isOpen && ($store.lightbox.isExpanded() ? (canCollectionEnter($event) && ($event.preventDefault(), $store.lightbox.applyExpandedCollection())) : (!$event.repeat && canShortcut() && $store.lightbox.toggleFullscreen()))"
    {# While a tag collection is open, A to L pick its tags, so H is not the version history then. #}
    @keydown.h.window="$store.lightbox.isOpen && !$store.lightbox.isExpanded() && !$event.repeat && canPanelShortcut($event) && $store.lightbox.toggleVersionPanel()"
    @keydown.e.window="$store.lightbox.isOpen && !$event.repeat && canPanelShortcut($event) && ($store.lightbox.editPanelOpen ? $store.lightbox.closeEditPanel() : $store.lightbox.openEditPanel())"
    @keydown.f2.window="$store.lightbox.isOpen && !$store.lightbox.cropOpen && !$store.confirmDialog.isOpen && !$event.repeat && ($event.preventDefault(), $store.lightbox.editPanelOpen ? $store.lightbox.closeEditPanel() : $store.lightbox.openEditPanel())"
    @keydown.t.window="$store.lightbox.isOpen && !$event.repeat && canPanelShortcut($event) && ($store.lightbox.quickTagPanelOpen ? $store.lightbox.closeQuickTagPanel() : $store.lightbox.openQuickTagPanel())"
    @keydown.1.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && $store.lightbox.handleSlotKeydown(0, $event)"
    @keydown.2.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && $store.lightbox.handleSlotKeydown(1, $event)"
    @keydown.3.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && $store.lightbox.handleSlotKeydown(2, $event)"
    @keydown.4.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && $store.lightbox.handleSlotKeydown(3, $event)"
    @keydown.5.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && $store.lightbox.handleSlotKeydown(4, $event)"
    @keydown.6.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && $store.lightbox.handleSlotKeydown(5, $event)"
    @keydown.7.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && $store.lightbox.handleSlotKeydown(6, $event)"
    @keydown.8.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && $store.lightbox.handleSlotKeydown(7, $event)"
    @keydown.9.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && $store.lightbox.handleSlotKeydown(8, $event)"
    @keyup.0.window="$store.lightbox.isOpen && canPanelShortcut($event) && ($store.lightbox.isExpanded() ? $store.lightbox.collapseExpanded() : $store.lightbox.focusTagEditor())"
    @keydown.z.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && !$event.repeat && !$event.metaKey && !$event.ctrlKey && $store.lightbox.switchTab(0)"
    @keydown.x.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && !$event.repeat && $store.lightbox.switchTab(1)"
    @keydown.c.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && !$event.repeat && $store.lightbox.switchTab(2)"
    @keydown.v.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && !$event.repeat && $store.lightbox.switchTab(3)"
    @keydown.b.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && !$event.repeat && $store.lightbox.switchTab(4)"
    @keydown.r.window="$store.lightbox.isOpen && $store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && !$event.repeat && $store.lightbox.repeatPreviousTags()"
    {# S saves the video frame on screen. Not while a tag collection is open, where S picks a tag. #}
    @keydown.s.window="$store.lightbox.isOpen && !$store.lightbox.isExpanded() && !$event.repeat && !$event.shiftKey && !$event.altKey && canPanelShortcut($event) && $store.lightbox.hasFrameSource() && ($event.preventDefault(), $store.lightbox.captureFrame())"
    @keydown.u.window="$store.lightbox.isOpen && canPanelShortcut($event) && !$event.repeat && $store.lightbox.undoLastTagAction()"
    {# These two ARE the chord, so they pass no event: canPanelShortcut would otherwise #}
    {# reject them for holding the very modifier they are bound to.                     #}
    @keydown.meta.z.window="$store.lightbox.isOpen && canPanelShortcut() && !$event.repeat && ($event.preventDefault(), $store.lightbox.undoLastTagAction())"
    @keydown.ctrl.z.window="$store.lightbox.isOpen && canPanelShortcut() && !$event.repeat && ($event.preventDefault(), $store.lightbox.undoLastTagAction())"
    {# Media keys first (they work with or without the quick-tag panel); handleMediaKeydown returns true only when it consumed the key. #}
    @keydown.window="$store.lightbox.isOpen && ($store.lightbox.handleMediaKeydown($event, canMediaShortcut($event)) || ($store.lightbox.quickTagPanelOpen && canPanelShortcut($event) && ($store.lightbox.handleCollectionLetterKeydown($event) || $store.lightbox.handleSuggestedTagKeydown($event))))"
    @touchstart="$store.lightbox.handleTouchStart($event)"
    @touchmove="$store.lightbox.handleTouchMove($event)"
    @touchend="$store.lightbox.handleTouchEnd($event)"
    class="fixed inset-0 z-50 flex h-dvh w-dvw"
    role="dialog"
    aria-modal="true"
    tabindex="-1"
    :aria-label="$store.lightbox.getCurrentItem()?.name || 'Media viewer'"
>
    {# The viewer's contents are rendered on its first open, not with the page:    #}
    {# hidden by x-show alone, they were ~300 bindings Alpine set up on every page  #}
    {# that never opened it. Once rendered they stay, hidden by x-show as before.    #}
    {# display:contents keeps the children flex items of the root, as before.       #}
    <template x-if="rendered"><div class="contents">
    <!-- Backdrop -->
    <div
        class="absolute inset-0 h-full w-full bg-black/90"
        @click="$store.lightbox.close()"
    ></div>

    <!-- Main content area (shrinks when edit panel opens on desktop) -->
    <div
        class="relative flex-1 flex flex-col transition-all duration-300 ease-in-out overflow-hidden"
        :class="[
            $store.lightbox.editPanelOpen ? ($store.lightbox.quickTagPanelOpen ? 'lg:mr-[320px]' : 'lg:mr-[400px]') : '',
            $store.lightbox.quickTagPanelOpen ? ($store.lightbox.editPanelOpen ? 'lg:ml-[320px]' : 'lg:ml-[400px]') : ''
        ]"
    >
    {% include "partials/lightboxVersionPanel.tpl" %}
    <!-- Media area (centered, fills available space) -->
    <div
        data-lightbox-media
        style="container-type: size"
        class="flex-1 flex items-center justify-center min-h-0 relative"
        :class="$store.lightbox.isDragging ? 'cursor-grabbing' : 'cursor-grab'"
        {# consumeDragClick first: a pan or swipe that happens to end over the letterbox #}
        {# still synthesizes a click here, which used to close the viewer mid-gesture.   #}
        @click.self="$store.lightbox.consumeDragClick() || $store.lightbox.close()"
        @mousedown="$store.lightbox.handleMouseDown($event)"
        @mousemove="$store.lightbox.handleMouseMove($event)"
        @mouseup="$store.lightbox.handleMouseUp($event)"
        @mouseleave="$store.lightbox.handleMouseUp($event)"
    >
        <!-- Loading spinner (shown while media is loading) -->
        <div
            x-show="$store.lightbox.loading"
            :aria-busy="$store.lightbox.loading ? 'true' : 'false'"
            role="status"
            class="absolute inset-0 flex items-center justify-center pointer-events-none z-10"
        >
            <svg aria-hidden="true" class="w-12 h-12 text-white animate-spin" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24">
                <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
            </svg>
            <span class="sr-only">Loading media</span>
        </div>
        {# After the watchdog (15 s without a load, loadedmetadata or error) the file is still on its #}
        {# way or never will be: offer the way out. Announced once through announce().                 #}
        <div x-show="$store.lightbox.loading && $store.lightbox.stalled" x-cloak class="absolute inset-x-0 bottom-6 flex justify-center z-20 px-4">
            <a
                data-stalled-link
                :href="$store.lightbox.getCurrentItem()?.viewUrl"
                :download="$store.lightbox.getCurrentItem()?.name"
                class="px-3 py-1.5 rounded bg-stone-900/95 text-amber-300 underline ring-1 ring-white/15 focus:outline-hidden focus:ring-2 focus:ring-white/50"
            >Still loading. Download instead</a>
        </div>

        <!-- Media content -->
        <div class="relative max-h-[90vh] max-w-[90vw] flex items-center justify-center" @click.self="$store.lightbox.consumeDragClick() || $store.lightbox.close()" @dblclick="$store.lightbox.handleDoubleClick($event)">
            {# Each media branch is gated on isOpen: the viewer is in every list page, its  #}
            {# items are collected when the page loads, and an x-if renders while the      #}
            {# outer x-show only hides it, so a closed viewer downloaded the first item's   #}
            {# full original on every page view, however large.                            #}
            {# Historical SVG files are attachments: render them as images rather than #}
            {# embedded documents, which the browser refuses to display as attachments. #}
            <!-- Image display -->
            {# will-change only while a gesture runs: the image gets its own layer and a pan or  #}
            {# zoom just moves that texture. Without it every move re-rastered the whole image,  #}
            {# and a 48 MP original cost ~28 raster tasks per mousemove. Kept permanently, the   #}
            {# layer would stay rastered at its old scale and a zoomed image would look blurry,  #}
            {# so it is dropped when the gesture settles and the image re-rasters sharp.         #}
            {# A file the browser cannot decode would show a broken-image box while it is probed and converted: #}
            {# invisible, not display:none, so the zoom readout still measures the element once it is shown.   #}
            {# Under reduced motion an animation candidate renders no <img> while its verdict or first frame is pending (animHoldsImg), #}
            {# so it is never shown moving first; under normal motion it renders at once. In decoder mode the <img> stays in layout at opacity 0: it is #}
            {# the hit target, the alt text and the source of the natural size, and a <canvas> draws the frames. #}
            <template x-if="$store.lightbox.isOpen && !$store.lightbox.isUnplayable() && !$store.lightbox.animHoldsImg() && ($store.lightbox.currentMediaKind() === 'image' || ($store.lightbox.isHistoricalVersion() && $store.lightbox.currentMediaKind() === 'svg'))">
                <img
                    :src="$store.lightbox.currentDisplayedUrl()"

                    :alt="$store.lightbox.getCurrentItem()?.name || 'Image'"
                    tabindex="-1"
                    class="max-h-[90vh] object-contain"
                    :class="[$store.lightbox._mediaMaxWidthClass(), $store.lightbox.mediaTransitionClass(), $store.lightbox.isProbing() ? 'invisible' : '', $store.lightbox.animMode === 'decoder' ? 'opacity-0' : '']"
                    :style="{ imageOrientation: 'from-image', ...$store.lightbox.mediaTransformStyle() }"
                    :data-anim-mode="$store.lightbox.animMode || null"
                    :data-anim-state="$store.lightbox.animMode === 'pause-only' ? ($store.lightbox.animPlaying ? 'playing' : 'paused') : null"
                    x-init="$nextTick(() => $store.lightbox.checkIfMediaLoaded($el))"
                    @load="$store.lightbox.onMediaLoaded($event)"
                    @error="$store.lightbox.onMediaError($event)"
                >
            </template>

            {# Decoder mode's frames. A sibling of the <img> inside the shrink-wrapping media box, so #}
            {# inset-0 is exactly the img's layout box; it shares the img's transform through one helper. #}
            <template x-if="$store.lightbox.isOpen && $store.lightbox.animMode === 'decoder'">
                <canvas
                    data-anim-canvas
                    aria-hidden="true"
                    :data-anim-state="$store.lightbox.animPlaying ? 'playing' : 'paused'"
                    class="absolute inset-0 w-full h-full object-contain pointer-events-none transition-[transform] duration-300 motion-reduce:transition-none"
                    :class="$store.lightbox.animationsDisabled ? '!transition-none' : ''"
                    :style="$store.lightbox.mediaTransformStyle()"
                    x-init="$store.lightbox._animAttachCanvas($el, $store.lightbox._animToken)"
                ></canvas>
            </template>

            {# The converted preview says what it is. After the <img>, outside the zoom transform. #}
            <template x-if="$store.lightbox.isOpen && $store.lightbox.isConverted()">
                <div
                    data-converted-pill
                    class="absolute top-2 left-2 z-10 pointer-events-none px-2 py-1 rounded border border-transparent bg-stone-900/95 text-stone-100 text-xs font-medium ring-1 ring-white/15"
                >Converted preview</div>
            </template>

            <!-- SVG display - use object tag for better SVG rendering with proper sizing -->
            <!-- Wrapped in a div with overlay to prevent the embedded SVG from stealing focus -->
            <template x-if="$store.lightbox.isOpen && $store.lightbox.currentMediaKind() === 'svg' && !$store.lightbox.isHistoricalVersion()">
                <div class="relative">
                    <object
                        :data="$store.lightbox.getCurrentItem()?.viewUrl"
                        type="image/svg+xml"
                        :aria-label="$store.lightbox.getCurrentItem()?.name || 'SVG Image'"
                        tabindex="-1"
                        class="max-h-[90vh] max-w-[90vw] min-h-[50vh] min-w-[50vw] pointer-events-none"
                        :class="[$store.lightbox._mediaMaxWidthClass(), $store.lightbox.animationsDisabled ? '' : 'transition-all duration-300']"
                        :style="{ transform: `scale(${$store.lightbox.zoomLevel}) translate(${$store.lightbox.panX}px, ${$store.lightbox.panY}px)`, transformOrigin: 'center center', willChange: $store.lightbox.isGesturing() ? 'transform' : 'auto' }"
                        x-init="$nextTick(() => $store.lightbox.checkIfMediaLoaded($el))"
                        @load="$store.lightbox.onMediaLoaded($event)"
                        @error="$store.lightbox.onMediaError($event)"
                    >
                        <!-- Fallback to img if object fails -->
                        <img
                            :src="$store.lightbox.getCurrentItem()?.viewUrl"
                            :alt="$store.lightbox.getCurrentItem()?.name || 'SVG Image'"
                            tabindex="-1"
                            class="max-h-[90vh] max-w-[90vw]"
                        >
                    </object>
                    <!-- Transparent overlay to capture clicks without stealing focus -->
                    <div class="absolute inset-0" tabindex="-1"></div>
                </div>
            </template>

            <!-- Video display -->
            {# A video whose picture the browser cannot decode keeps its sound: the same <video> stays #}
            {# mounted as a control bar inside the audio-card layout (the 'novideo' state).           #}
            <template x-if="$store.lightbox.isOpen && $store.lightbox.currentMediaKind() === 'video' && !$store.lightbox.isUnplayable()">
                <div
                    :data-novideo="$store.lightbox.isNovideo()"
                    :data-audio-card="$store.lightbox.isNovideo()"
                    :class="$store.lightbox.isNovideo() ? 'w-[min(28rem,90vw)] max-h-[90vh] overflow-y-auto flex flex-col gap-3 p-4 rounded-xl bg-stone-900 text-white shadow-lg ring-1 ring-white/15' : 'contents'"
                >
                    <template x-if="$store.lightbox.isNovideo()">
                        <div class="flex flex-col gap-3">
                            <template x-if="$store.lightbox.novideoFor($store.lightbox.getCurrentItem())?.coverUrl">
                                <img
                                    data-novideo-cover
                                    :src="$store.lightbox.novideoFor($store.lightbox.getCurrentItem())?.coverUrl"
                                    :alt="'Poster for ' + ($store.lightbox.getCurrentItem()?.name || 'this video')"
                                    class="w-full aspect-video object-contain rounded-lg bg-black"
                                >
                            </template>
                            <template x-if="!$store.lightbox.novideoFor($store.lightbox.getCurrentItem())?.coverUrl">
                                <div data-audio-placeholder aria-hidden="true" class="w-full aspect-video rounded-lg bg-stone-800 flex items-center justify-center">
                                    <svg class="w-1/4 h-1/4 text-stone-300" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M9 19V6l12-3v13M9 19a3 3 0 11-6 0 3 3 0 016 0zm12-3a3 3 0 11-6 0 3 3 0 016 0z"></path>
                                    </svg>
                                </div>
                            </template>
                            <p class="font-medium truncate" x-text="$store.lightbox.getCurrentItem()?.name"></p>
                        </div>
                    </template>
                    <video
                        :src="$store.lightbox.getCurrentItem()?.viewUrl"
                        :key="$store.lightbox.getCurrentItem()?.id"
                        controls
                        class="transition-all duration-300 motion-reduce:transition-none"
                        :class="$store.lightbox.isNovideo() ? 'w-full h-12' : ['max-h-[90vh]', $store.lightbox._mediaMaxWidthClass()]"
                        x-init="$store.lightbox.videoFrameReady = false; $store.lightbox.mediaPlaying = false; $store.lightbox.syncRate($el); $nextTick(() => { $store.lightbox.checkIfMediaLoaded($el); $store.lightbox.onVideoFrameReadiness({ target: $el }) })"
                        @play="$store.lightbox.syncPlaying($event); $store.lightbox.clearVideoTime()"
                        @pause="$store.lightbox.syncPlaying($event); $store.lightbox.syncVideoTime($event)"
                        @seeked="$store.lightbox.syncVideoTime($event)"
                        @ratechange="$store.lightbox.syncRate($event)"
                        @ended="$store.lightbox.syncPlaying($event)"
                        @loadedmetadata="$store.lightbox.restoreClosedVideo($el); $store.lightbox.syncRate($el); $store.lightbox.onVideoMetadata($event)"
                        @loadeddata="$store.lightbox.onMediaLoaded($event); $store.lightbox.onVideoFrameReadiness($event)"
                        @emptied="$store.lightbox.onVideoFrameReadiness($event); $store.lightbox.syncPlaying($event)"
                        @error="$store.lightbox.onMediaError($event); $store.lightbox.onVideoFrameReadiness($event)"
                    >
                        Your browser does not support video playback.
                    </video>
                    <template x-if="$store.lightbox.isNovideo() && $store.lightbox.novideoNoteText($store.lightbox.getCurrentItem())">
                        <div class="flex flex-col gap-2">
                            <p data-novideo-note class="text-sm text-stone-200" x-text="$store.lightbox.novideoNoteText($store.lightbox.getCurrentItem())"></p>
                            <div class="flex gap-4 text-sm">
                                <a :href="$store.lightbox.getCurrentItem()?.viewUrl" :download="$store.lightbox.getCurrentItem()?.name" class="text-amber-300 underline">Download</a>
                                <a :href="'/resource?id=' + $store.lightbox.getCurrentItem()?.id" class="text-amber-300 underline">Open resource page</a>
                            </div>
                        </div>
                    </template>
                </div>
            </template>

            {# Audio: a "now playing" card. The cover is the embedded picture (404 when there is none,   #}
            {# via fallback=none), swapped for an inline music note once the load fails. The failure    #}
            {# is remembered per resource and hash in the store, so it never leaks to the next track. #}
            <template x-if="$store.lightbox.isOpen && $store.lightbox.currentMediaKind() === 'audio' && !$store.lightbox.isUnplayable()">
                <div data-audio-card class="w-[min(28rem,90vw)] max-h-[90vh] overflow-y-auto flex flex-col gap-3 p-4 rounded-xl bg-stone-900 text-white shadow-lg ring-1 ring-white/15">
                    <template x-if="!$store.lightbox.audioCoverMissingFor($store.lightbox.getCurrentItem())">
                        <img
                            data-audio-cover
                            :src="$store.lightbox.audioCoverUrl($store.lightbox.getCurrentItem())"
                            :alt="'Cover art for ' + ($store.lightbox.getCurrentItem()?.name || 'this track')"
                            class="w-full aspect-square object-cover rounded-lg bg-black"
                            @error="$store.lightbox.onAudioCoverError($store.lightbox.getCurrentItem())"
                        >
                    </template>
                    <template x-if="$store.lightbox.audioCoverMissingFor($store.lightbox.getCurrentItem())">
                        <div data-audio-placeholder aria-hidden="true" class="w-full aspect-square rounded-lg bg-stone-800 flex items-center justify-center">
                            <svg class="w-1/3 h-1/3 text-stone-300" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M9 19V6l12-3v13M9 19a3 3 0 11-6 0 3 3 0 016 0zm12-3a3 3 0 11-6 0 3 3 0 016 0z"></path>
                            </svg>
                        </div>
                    </template>
                    <div class="min-w-0">
                        <p class="font-medium truncate" x-text="$store.lightbox.getCurrentItem()?.name"></p>
                        <p x-show="$store.lightbox.getCurrentItem()?.ownerName" class="text-sm text-stone-300 truncate" x-text="$store.lightbox.getCurrentItem()?.ownerName"></p>
                    </div>
                    <audio
                        :src="$store.lightbox.getCurrentItem()?.viewUrl"
                        :aria-label="'Audio: ' + ($store.lightbox.getCurrentItem()?.name || 'untitled')"
                        controls
                        preload="metadata"
                        class="w-full focus-visible:outline-2 focus-visible:outline-white focus-visible:outline-offset-2"
                        x-init="$store.lightbox.mediaPlaying = false; $store.lightbox.syncRate($el); $nextTick(() => $store.lightbox.checkIfMediaLoaded($el))"
                        @loadedmetadata="$store.lightbox.restoreClosedVideo($el); $store.lightbox.syncRate($el); $store.lightbox.onMediaLoaded($event)"
                        @ratechange="$store.lightbox.syncRate($event)"
                        @play="$store.lightbox.syncPlaying($event)"
                        @pause="$store.lightbox.syncPlaying($event)"
                        @ended="$store.lightbox.syncPlaying($event)"
                        @emptied="$store.lightbox.syncPlaying($event)"
                        @error="$store.lightbox.onMediaError($event)"
                    ></audio>
                    <p x-show="singleKeysOn()" class="text-xs text-stone-300">P play/pause &middot; Space next item</p>
                </div>
            </template>

            {# Shutter flash for Save frame. Covers the media box only, never takes a click. #}
            <div data-frame-flash aria-hidden="true" class="absolute inset-0 bg-white opacity-0 pointer-events-none"></div>

            {# Media the browser cannot play, or an image that could not be converted: a poster, what #}
            {# happened, and the two ways out. No role of its own: announce() speaks it when it is  #}
            {# entered, because a status element rendered together with its text is not reliably   #}
            {# announced. Focus is left where it is, as with the other overlays.                    #}
            <template x-if="$store.lightbox.isOpen && $store.lightbox.isUnplayable()">
                <div data-fallback-card class="w-[min(28rem,90vw)] max-h-[90vh] overflow-y-auto flex flex-col items-center gap-3 p-4 rounded-xl bg-stone-900 text-white text-center shadow-lg ring-1 ring-white/15">
                    <img
                        data-fallback-poster
                        :src="$store.lightbox.posterUrl($store.lightbox.getCurrentItem())"
                        alt=""
                        class="w-full max-h-60 object-contain rounded-lg bg-black"
                        @error="$el.hidden = true"
                    >
                    <h2 class="font-medium text-lg" x-text="$store.lightbox.fallbackHeading($store.lightbox.getCurrentItem())"></h2>
                    <p class="text-sm text-stone-200" x-text="$store.lightbox.fallbackText($store.lightbox.getCurrentItem())"></p>
                    <div class="flex gap-4 text-sm">
                        <a :href="$store.lightbox.getCurrentItem()?.viewUrl" :download="$store.lightbox.getCurrentItem()?.name" class="text-amber-300 underline">Download</a>
                        <a :href="'/resource?id=' + $store.lightbox.getCurrentItem()?.id" class="text-amber-300 underline">Open resource page</a>
                    </div>
                </div>
            </template>

            <template x-if="$store.lightbox.currentMediaKind() && !$store.lightbox.isVersionDisplayable($store.lightbox.getCurrentItem())">
                <div class="text-white/70 text-center px-6 py-12 max-w-md">
                    <p>The Current Version cannot be displayed in this viewer.</p>
                    <a :href="$store.lightbox.getCurrentItem()?.viewUrl" :download="$store.lightbox.getCurrentItem()?.name" class="text-amber-300 underline mr-4">Download</a>
                    <a :href="'/resource?id=' + $store.lightbox.getCurrentItem()?.id" class="text-amber-300 underline">Open resource page</a>
                </div>
            </template>

            {# The three branches above are mutually exclusive and all of them evaluate     #}
            {# falsy when there is nothing at currentIndex, which used to leave the viewer   #}
            {# open over an empty black rectangle with no spinner and nothing announced.     #}
            {# The store now re-anchors instead of stranding the index, so this is a         #}
            {# backstop: any future path that empties the list says so out loud.             #}
            <template x-if="!$store.lightbox.getCurrentItem()?.contentType">
                <div role="status" class="text-white/70 text-center px-6 py-12 max-w-md">
                    <svg aria-hidden="true" class="w-10 h-10 mx-auto mb-3 opacity-60" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M3 3l18 18M10.5 10.5L3 18h13.5M21 16V6a2 2 0 00-2-2H8"></path>
                    </svg>
                    <p>This item is no longer available. Close the viewer to return to the list.</p>
                </div>
            </template>

            {# A resource deleted from another session stays in the list (see initFromDOM) #}
            {# and 404s when the user reaches it. The announcement alone left a broken     #}
            {# image on screen with no explanation of what happened.                       #}
            <template x-if="$store.lightbox.hasMediaError()">
                <div role="status" data-media-error class="absolute inset-0 flex flex-col items-center justify-center text-white/80 text-center px-6 bg-black/60">
                    <svg aria-hidden="true" class="w-10 h-10 mb-3 opacity-60" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M12 9v4m0 4h.01M10.29 3.86L1.82 18a2 2 0 001.71 3h16.94a2 2 0 001.71-3L13.71 3.86a2 2 0 00-3.42 0z"></path>
                    </svg>
                    <p x-text="'Could not load ' + ($store.lightbox.getCurrentItem()?.name || 'this item') + '. It may have been deleted.'"></p>
                </div>
            </template>
        </div>

        <!-- Save frame result: the latest capture, its thumbnail and a link to the new resource -->
        <template x-if="$store.lightbox.frameCard">
            <div
                data-frame-card
                :data-status="$store.lightbox.frameCard?.status"
                @click.stop
                @mouseenter="$store.lightbox.holdFrameCard('hover', true)"
                @mouseleave="$store.lightbox.holdFrameCard('hover', false)"
                @focusin="$store.lightbox.holdFrameCard('focus', true)"
                @focusout="$el.contains($event.relatedTarget) || $store.lightbox.holdFrameCard('focus', false)"
                x-transition:enter="transition ease-out duration-200"
                x-transition:enter-start="opacity-0 -translate-y-2"
                x-transition:enter-end="opacity-100 translate-y-0"
                class="absolute top-4 left-1/2 -translate-x-1/2 z-20 flex items-center gap-3 max-w-[calc(100%-7rem)] pl-2 pr-2 py-2 rounded-lg bg-stone-900/90 backdrop-blur-sm text-white text-sm shadow-lg ring-1"
                :class="$store.lightbox.frameCard?.status === 'error' ? 'ring-red-400/60' : 'ring-white/15'"
            >
                <template x-if="$store.lightbox.frameCard?.thumbUrl">
                    <img :src="$store.lightbox.frameCard?.thumbUrl" alt="" class="h-12 w-auto max-w-[6rem] rounded object-cover bg-black shrink-0">
                </template>
                <div class="min-w-0">
                    <p class="font-medium truncate" x-text="{
                        saving: 'Saving frame\u2026',
                        saved: 'Frame saved',
                        duplicate: 'Frame already saved',
                        error: 'Frame not saved'
                    }[$store.lightbox.frameCard?.status]"></p>
                    <p class="text-stone-300 text-xs truncate">
                        <span class="tabular-nums" x-text="$store.lightbox.frameCard?.label"></span>
                        <span x-show="$store.lightbox.frameCard?.status === 'duplicate'">&middot; identical pixels already exist as</span>
                        <template x-if="$store.lightbox.frameCard?.status === 'error' && $store.lightbox.frameCard?.message">
                            <span x-text="'\u00b7 ' + $store.lightbox.frameCard?.message"></span>
                        </template>
                        <template x-if="$store.lightbox.frameCard?.resourceId && $store.lightbox.frameCard?.status !== 'error'">
                            <span x-text="'\u00b7 #' + $store.lightbox.frameCard?.resourceId"></span>
                        </template>
                    </p>
                </div>
                <svg x-show="$store.lightbox.frameCard?.status === 'saving'" aria-hidden="true" class="w-4 h-4 animate-spin text-stone-300 shrink-0" fill="none" viewBox="0 0 24 24">
                    <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                    <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z"></path>
                </svg>
                <a
                    x-show="$store.lightbox.frameCardResourceUrl()"
                    :href="$store.lightbox.frameCardResourceUrl()"
                    data-frame-card-open
                    class="shrink-0 px-2.5 py-1 rounded bg-white/10 hover:bg-white/20 focus:outline-hidden focus:ring-2 focus:ring-white/50"
                >Open</a>
                <button
                    type="button"
                    data-frame-card-dismiss
                    @click="$store.lightbox.dismissFrameCard($el.closest('[role=dialog]')?.querySelector('[data-capture-frame]'))"
                    class="shrink-0 p-1 rounded-full hover:bg-white/10 focus:outline-hidden focus:ring-2 focus:ring-white/50"
                    aria-label="Dismiss frame notice"
                >
                    <svg aria-hidden="true" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
                    </svg>
                </button>
            </div>
        </template>

        <!-- Previous button -->
        <button
            @click.stop="$store.lightbox.prev()"
            {# >= / <= rather than ===: an out-of-range index would otherwise leave the #}
            {# button looking enabled while doing nothing.                              #}
            :disabled="$store.lightbox.pageLoading || ($store.lightbox.currentIndex <= 0 && !$store.lightbox.hasPrevPage)"
            class="absolute left-4 top-1/2 -translate-y-1/2 p-3 bg-white/10 hover:bg-white/20 disabled:opacity-30 disabled:cursor-not-allowed rounded-full text-white transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50 z-10"
            aria-label="Previous"
        >
            <svg class="w-6 h-6" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 19l-7-7 7-7"></path>
            </svg>
        </button>

        <!-- Next button -->
        <button
            @click.stop="$store.lightbox.next()"
            :disabled="$store.lightbox.pageLoading || ($store.lightbox.currentIndex >= $store.lightbox.items.length - 1 && !$store.lightbox.hasNextPage)"
            class="absolute right-4 top-1/2 -translate-y-1/2 p-3 bg-white/10 hover:bg-white/20 disabled:opacity-30 disabled:cursor-not-allowed rounded-full text-white transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50 z-10"
            aria-label="Next"
        >
            <svg class="w-6 h-6" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7"></path>
            </svg>
        </button>

        <!-- Close button -->
        <button
            @click.stop="$store.lightbox.close()"
            class="absolute top-4 right-4 p-2 bg-white/10 hover:bg-white/20 rounded-full text-white transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50 z-20"
            aria-label="Close"
        >
            <svg class="w-6 h-6" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
            </svg>
        </button>
    </div>

    <!-- A failed tag write (an Undo, or a batch still retrying when the panel closed) while the
         Tags panel, which shows these itself, is closed. Not a live region: the store already
         announced it. Dismiss hands focus to the Edit tags button below. -->
    <div x-show="!$store.lightbox.quickTagPanelOpen && $store.lightbox.writeError('tags')" x-cloak
         class="flex items-center justify-center gap-2 px-4 pt-2 z-20">
        <p id="lightbox-tag-viewer-error" data-write-error="tags-viewer"
           class="text-sm text-red-300 text-center" x-text="$store.lightbox.writeError('tags')"></p>
        <button type="button" data-dismiss-write-error="tags-viewer"
                @click="$store.lightbox.dismissWriteError('tags', $el.closest('[role=dialog]')?.querySelector('[data-edit-tags-toggle]'))"
                class="shrink-0 px-2 py-0.5 rounded text-xs text-white bg-white/10 hover:bg-white/20 focus:outline-hidden focus:ring-2 focus:ring-white/50"
                aria-label="Dismiss tag error">Dismiss</button>
    </div>

    <!-- Bottom bar with counter, resolution, and controls (in flow, does not cover media) -->
    <div class="flex flex-wrap justify-between items-center gap-1 px-4 py-2 text-white text-sm z-20">
        <!-- Quick Tag button (hidden when panel is open — panel has its own close button) -->
        <button
            x-show="!$store.lightbox.quickTagPanelOpen"
            @click.stop="$store.lightbox.openQuickTagPanel($event)"
            data-edit-tags-toggle
            class="bg-black/50 px-3 py-1.5 rounded hover:bg-white/20 transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50 flex items-center gap-1.5"
            title="Edit tags"
            :aria-describedby="!$store.lightbox.quickTagPanelOpen && $store.lightbox.writeError('tags') ? 'lightbox-tag-viewer-error' : null"
        >
            <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M7 7h.01M7 3h5c.512 0 1.024.195 1.414.586l7 7a2 2 0 010 2.828l-7 7a2 2 0 01-2.828 0l-7-7A2 2 0 013 12V7a4 4 0 014-4z"></path>
            </svg>
            <span>Edit Tags</span>
        </button>

        <!-- Counter -->
        <div class="bg-black/50 px-3 py-1 rounded">
            <span x-text="$store.lightbox.currentIndex + 1"></span>
            /
            <span x-text="$store.lightbox.items.length"></span>
            <span x-show="$store.lightbox.hasNextPage" class="text-stone-400">+</span>
        </div>

        <!-- Native resolution -->
        <div
            x-show="$store.lightbox.getCurrentItem()?.width && $store.lightbox.getCurrentItem()?.height"
            class="bg-black/50 px-3 py-1 rounded tabular-nums"
            x-text="($store.lightbox.getCurrentItem()?.width || '') + ' \u00d7 ' + ($store.lightbox.getCurrentItem()?.height || '')"
        ></div>

        <div x-show="$store.lightbox.isHistoricalVersion()" data-version-badge class="bg-amber-900 text-amber-100 px-3 py-1 rounded flex items-center gap-2">
            <span x-text="$store.lightbox.displayedVersionLabel()"></span>
            <button type="button" @click="$store.lightbox.resetDisplayedVersion()" class="underline focus:ring-2 focus:ring-white">Back to current</button>
        </div>
        <button type="button" @click.stop="$store.lightbox.toggleVersionPanel()"
                :aria-expanded="$store.lightbox.versionPanelOpen" aria-controls="lightbox-version-panel"
                title="Version history (H)" class="bg-black/50 px-3 py-1.5 rounded hover:bg-white/20 focus:ring-2 focus:ring-white/50">Versions</button>

        <!-- Native zoom percentage with preset picker -->
        <div x-show="$store.lightbox.nativeZoomPercent()">
            <button
                @click.stop="$store.lightbox.showZoomPresets($el)"
                class="bg-black/50 px-3 py-1 rounded tabular-nums hover:bg-white/30 transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50"
                x-text="$store.lightbox.nativeZoomPercent()"
                :title="$store.lightbox.zoomButtonTitle()"
                :aria-label="'Zoom level ' + $store.lightbox.nativeZoomPercent() + ', choose zoom level' + ($store.lightbox.convertedOriginalSize() ? '. Converted preview, original ' + $store.lightbox.convertedOriginalSize().width + ' by ' + $store.lightbox.convertedOriginalSize().height : '')"
                aria-controls="zoom-preset-popover"
                :aria-expanded="$store.lightbox.zoomPresetsOpen ? 'true' : 'false'"
            ></button>
        </div>

        <!-- Fullscreen button -->
        <button
            x-show="$store.lightbox.fullscreenSupported()"
            @click.stop="$store.lightbox.toggleFullscreen()"
            class="bg-black/50 px-3 py-1.5 rounded hover:bg-white/20 transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50 flex items-center gap-1.5"
            :title="$store.lightbox.isFullscreen ? 'Exit fullscreen' : 'Enter fullscreen'"
            :aria-label="$store.lightbox.isFullscreen ? 'Exit fullscreen' : 'Enter fullscreen'"
        >
            <!-- Expand icon (not fullscreen) -->
            <svg x-show="!$store.lightbox.isFullscreen" aria-hidden="true" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 8V4m0 0h4M4 4l5 5m11-1V4m0 0h-4m4 0l-5 5M4 16v4m0 0h4m-4 0l5-5m11 5l-5-5m5 5v-4m0 4h-4"></path>
            </svg>
            <!-- Compress icon (fullscreen) -->
            <svg x-show="$store.lightbox.isFullscreen" x-cloak aria-hidden="true" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 9L4 4m0 0v4m0-4h4m6 0l5-5m0 0v4m0-4h-4M9 15l-5 5m0 0v-4m0 4h4m6 0l5 5m0 0v-4m0 4h-4"></path>
            </svg>
        </button>

        <span id="historical-edit-reason" class="sr-only">Historical Versions cannot be edited. Use Back to current to rotate or crop this Resource.</span>
        <!-- Rotate 90° (raster images only) -->
        <button
            x-show="$store.lightbox.isHistoricalVersion() || $store.lightbox._isRasterImage($store.lightbox.getCurrentItem()?.contentType)"
            @click.stop="$store.lightbox.rotateCurrent(90)"
            :disabled="$store.lightbox.rotating || $store.lightbox.isHistoricalVersion()"
            :aria-busy="$store.lightbox.rotating"
            class="bg-black/50 px-3 py-1.5 rounded hover:bg-white/20 disabled:opacity-50 disabled:cursor-not-allowed transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50 flex items-center gap-1.5"
            :title="$store.lightbox.isHistoricalVersion() ? 'Back to current to rotate this Resource' : 'Rotate 90° clockwise'"
            :aria-describedby="$store.lightbox.isHistoricalVersion() ? 'historical-edit-reason' : null"
            aria-label="Rotate 90 degrees clockwise"
        >
            <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                <polyline points="23 4 23 10 17 10" stroke-linecap="round" stroke-linejoin="round" stroke-width="2"></polyline>
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20.49 15a9 9 0 11-2.12-9.36L23 10"></path>
            </svg>
            <span>Rotate</span>
        </button>

        <!-- Crop (raster images only; not on a converted preview, whose pixels are not the file's) -->
        <button
            x-show="!$store.lightbox.isConverted() && ($store.lightbox.isHistoricalVersion() || $store.lightbox._isRasterImage($store.lightbox.getCurrentItem()?.contentType))"
            @click.stop="$store.lightbox.openCrop()"
            class="bg-black/50 px-3 py-1.5 rounded hover:bg-white/20 disabled:opacity-50 disabled:cursor-not-allowed transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50 flex items-center gap-1.5"
            :disabled="$store.lightbox.isHistoricalVersion()"
            :title="$store.lightbox.isHistoricalVersion() ? 'Back to current to crop this Resource' : 'Crop image'"
            :aria-describedby="$store.lightbox.isHistoricalVersion() ? 'historical-edit-reason' : null"
            aria-label="Crop image"
        >
            <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6.13 1L6 16a2 2 0 002 2h12"></path>
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M1 6.13L16 6a2 2 0 012 2v12"></path>
            </svg>
            <span>Crop</span>
        </button>

        <!-- Media controls: one flex unit that wraps as a whole. Play/Pause for video, audio and animations; frame stepping and the counter for decoder-mode animations. -->
        <div
            x-show="$store.lightbox.mediaControlsKind()"
            role="group"
            :aria-label="{ video: 'Video controls', audio: 'Audio controls', animation: 'Animation controls' }[$store.lightbox.mediaControlsKind()] || 'Media controls'"
            class="flex items-center gap-1 whitespace-nowrap"
        >
            <button
                type="button"
                data-media-playpause
                @click.stop="$store.lightbox.togglePlayback()"
                class="bg-black/50 px-3 py-1.5 rounded hover:bg-white/20 transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50 flex items-center gap-1.5 pointer-coarse:min-h-11 pointer-coarse:min-w-11 pointer-coarse:justify-center"
                :title="$store.lightbox.mediaPlaying ? ($store.lightbox.animMode === 'pause-only' ? 'Pause (P). Shows the first frame' : 'Pause (P)') : 'Play (P)'"
                :aria-label="$store.lightbox.mediaControlsKind() === 'animation'
                    ? ($store.lightbox.mediaPlaying ? ($store.lightbox.animMode === 'pause-only' ? 'Pause animation (shows first frame)' : 'Pause animation') : 'Play animation')
                    : ($store.lightbox.mediaPlaying ? 'Pause ' : 'Play ') + ($store.lightbox.currentMediaKind() === 'audio' ? 'audio' : 'video')"
                aria-keyshortcuts="P"
            >
                <svg x-show="!$store.lightbox.mediaPlaying" class="w-4 h-4" fill="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                    <path d="M8 5v14l11-7z"></path>
                </svg>
                <svg x-show="$store.lightbox.mediaPlaying" class="w-4 h-4" fill="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                    <path d="M6 5h4v14H6zM14 5h4v14h-4z"></path>
                </svg>
            </button>
            <button
                type="button"
                x-show="$store.lightbox.animMode === 'decoder' || ($store.lightbox.mediaControlsKind() === 'video' && !$store.lightbox.isNovideo())"
                :disabled="$store.lightbox.frameStepDisabled()"
                :aria-disabled="$store.lightbox.frameStepDisabled() ? 'true' : 'false'"
                data-media-prev-frame
                @click.stop="$store.lightbox.frameStep(-1)"
                class="bg-black/50 px-3 py-1.5 rounded hover:bg-white/20 transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50 flex items-center gap-1.5 pointer-coarse:min-h-11 pointer-coarse:min-w-11 pointer-coarse:justify-center disabled:opacity-40 disabled:cursor-not-allowed disabled:hover:bg-black/50"
                title="Previous frame (,)"
                aria-label="Previous frame"
                aria-keyshortcuts=","
            >
                <svg class="w-4 h-4" fill="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                    <path d="M6 6h2v12H6zM9.5 12l8.5 6V6z"></path>
                </svg>
            </button>
            <button
                type="button"
                x-show="$store.lightbox.animMode === 'decoder' || ($store.lightbox.mediaControlsKind() === 'video' && !$store.lightbox.isNovideo())"
                :disabled="$store.lightbox.frameStepDisabled()"
                :aria-disabled="$store.lightbox.frameStepDisabled() ? 'true' : 'false'"
                data-media-next-frame
                @click.stop="$store.lightbox.frameStep(1)"
                class="bg-black/50 px-3 py-1.5 rounded hover:bg-white/20 transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50 flex items-center gap-1.5 pointer-coarse:min-h-11 pointer-coarse:min-w-11 pointer-coarse:justify-center disabled:opacity-40 disabled:cursor-not-allowed disabled:hover:bg-black/50"
                title="Next frame (.)"
                aria-label="Next frame"
                aria-keyshortcuts="."
            >
                <svg class="w-4 h-4" fill="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                    <path d="M16 6h2v12h-2zM6 18l8.5-6L6 6z"></path>
                </svg>
            </button>
            {# aria-live off: the counter is visual. announce() speaks the frame after a step settles. #}
            {# An animation shows "Frame 4 / 48"; a video shows the paused time, "0:01.040". #}
            <output
                x-show="$store.lightbox.frameCounterShown()"
                data-media-frame-counter
                aria-live="off"
                class="bg-black/50 px-3 py-1.5 rounded tabular-nums"
                x-text="$store.lightbox.frameCounterLabel()"
            ></output>
            {# Speed: a button opening a menu of radio items for video and audio. Escape closes only the #}
            {# menu (stopped and prevented, so the viewer's own Escape never sees it; on the wrapper,    #}
            {# so it holds while focus is still on the button); an outside click or focus                #}
            {# leaving closes it too, and only Escape and a pick return focus to the button.             #}
            <div
                x-show="['video', 'audio'].includes($store.lightbox.mediaControlsKind())"
                class="relative"
                data-speed-wrap
                @click.outside="$store.lightbox.closeSpeedMenu(false)"
                @focusout="if (!$el.contains($event.relatedTarget)) $store.lightbox.closeSpeedMenu(false)"
                @keydown.escape="if ($store.lightbox.speedMenuOpen) { $event.stopPropagation(); $event.preventDefault(); $store.lightbox.closeSpeedMenu(true) }"
            >
                <button
                    type="button"
                    data-media-speed
                    @click.stop="$store.lightbox.toggleSpeedMenu()"
                    class="bg-black/50 px-3 py-1.5 rounded hover:bg-white/20 transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50 tabular-nums pointer-coarse:min-h-11 pointer-coarse:min-w-11"
                    aria-haspopup="menu"
                    aria-controls="lightbox-speed-menu"
                    :aria-expanded="$store.lightbox.speedMenuOpen ? 'true' : 'false'"
                    :aria-label="'Playback speed, ' + $store.lightbox.rateLabelText()"
                    title="Playback speed (&lt; slower, &gt; faster)"
                    x-text="$store.lightbox.rateLabelText()"
                ></button>
                <div
                    id="lightbox-speed-menu"
                    data-speed-menu
                    role="menu"
                    aria-label="Playback speed"
                    {# :hidden, not x-show: x-show defers showing to a frame, and a menu closed before that frame is shown anyway afterwards. #}
                    :hidden="!$store.lightbox.speedMenuOpen"
                    hidden
                    @keydown="$store.lightbox.onSpeedMenuKey($event)"
                    @mousedown.prevent
                    class="absolute bottom-full right-0 mb-2 min-w-28 py-1 rounded border border-transparent bg-stone-900/95 text-white ring-1 ring-white/15 shadow-lg z-50"
                >
                    <template x-for="rate in $store.lightbox.speedRates()" :key="rate">
                        <button
                            type="button"
                            role="menuitemradio"
                            tabindex="-1"
                            :aria-checked="$store.lightbox.mediaRate === rate ? 'true' : 'false'"
                            @click.stop="$store.lightbox.pickSpeed(rate)"
                            class="flex w-full items-center justify-between gap-3 px-3 py-1.5 text-left text-sm tabular-nums hover:bg-white/20 focus:bg-white/20 focus:outline-hidden focus:ring-2 focus:ring-inset focus:ring-white/50"
                        >
                            <span x-text="rate + 'x'"></span>
                            <svg x-show="$store.lightbox.mediaRate === rate" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7"></path>
                            </svg>
                        </button>
                    </template>
                </div>
            </div>
        </div>

        <!-- Save frame (videos, and animations in decoder mode) -->
        <button
            x-show="$store.lightbox.hasFrameSource() && !$store.lightbox.isUnplayable() && !$store.lightbox.isNovideo() && !$store.lightbox.cropOpen"
            @click.stop="$store.lightbox.captureFrame()"
            :disabled="!$store.lightbox.canCaptureFrame()"
            :aria-busy="$store.lightbox.frameUploads > 0 ? 'true' : 'false'"
            data-capture-frame
            class="bg-black/50 px-3 py-1.5 rounded hover:bg-white/20 disabled:opacity-50 disabled:cursor-not-allowed transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50 flex items-center gap-1.5 pointer-coarse:min-h-11 pointer-coarse:min-w-11"
            title="Save the frame on screen as a new image (S)"
            aria-keyshortcuts="S"
        >
            <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M3 9a2 2 0 012-2h.93a2 2 0 001.664-.89l.812-1.22A2 2 0 0110.07 4h3.86a2 2 0 011.664.89l.812 1.22A2 2 0 0018.07 7H19a2 2 0 012 2v9a2 2 0 01-2 2H5a2 2 0 01-2-2V9z"></path>
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 13a3 3 0 11-6 0 3 3 0 016 0z"></path>
            </svg>
            <span>Save frame</span>
        </button>

        <!-- Owner -->
        <a
            x-show="$store.lightbox.getCurrentItem()?.ownerName"
            :href="'/group?id=' + $store.lightbox.getCurrentItem()?.ownerId"
            class="bg-black/50 px-3 py-1 rounded max-w-[20vw] truncate hidden md:block hover:bg-white/20 transition-colors"
            x-text="$store.lightbox.getCurrentItem()?.ownerName"
        ></a>

        <!-- Name -->
        <a
            x-show="$store.lightbox.getCurrentItem()?.name"
            :href="'/resource?id=' + $store.lightbox.getCurrentItem()?.id"
            class="bg-black/50 px-3 py-1 rounded max-w-[30vw] truncate hidden md:block hover:bg-white/20 transition-colors"
            x-text="$store.lightbox.getCurrentItem()?.name"
        ></a>

        <!-- Info button (hidden when panel is open — panel has its own close button) -->
        <button
            x-show="!$store.lightbox.editPanelOpen"
            @click.stop="$store.lightbox.openEditPanel()"
            class="bg-black/50 px-3 py-1.5 rounded hover:bg-white/20 transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50 flex items-center gap-1.5"
            title="Resource info"
            aria-label="Resource info"
        >
            <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 16h-1v-4h-1m1-4h.01M12 2a10 10 0 100 20 10 10 0 000-20z"></path>
            </svg>
            <span>Info</span>
        </button>
    </div>
    </div>

    <!-- Quick Tag Panel (slides in from left) -->
    <div
        x-show="$store.lightbox.quickTagPanelOpen"
        x-transition:enter="transition ease-out duration-300"
        x-transition:enter-start="opacity-0 -translate-x-full"
        x-transition:enter-end="opacity-100 translate-x-0"
        x-transition:leave="transition ease-in duration-200"
        x-transition:leave-start="opacity-100 translate-x-0"
        x-transition:leave-end="opacity-0 -translate-x-full"
        data-quick-tag-panel
    @scroll.capture="$store.lightbox.blurHiddenTagSearch($event)"
        :aria-busy="$store.lightbox.detailsBusy() ? 'true' : 'false'"
        class="fixed md:absolute inset-0 md:inset-auto md:top-0 md:left-0 md:bottom-0 bg-stone-900 md:bg-stone-900/95 md:backdrop-blur-sm text-white overflow-y-auto overscroll-contain [scrollbar-gutter:stable] [overflow-anchor:none] scroll-pt-24 z-30"
        :class="$store.lightbox.editPanelOpen ? 'md:w-[320px]' : 'md:w-[400px]'"
        @click.stop
        x-effect="$store.lightbox._setupExpandedClickOutside()"
        @touchstart.stop
        @touchmove.stop
        @touchend.stop
        {# A drag that ended out of sight (its source tile replaced when a tab opened) is cleared by the #}
        {# next press. Not by pointermove: Chromium and Firefox on macOS send those during a native drag. #}
        @dragend.window="$store.lightbox.slotDrag && $store.lightbox.endSlotDrag()"
        @dragenter.window="$store.lightbox.slotDragOverAnywhere($event)"
        @dragover.window="$store.lightbox.slotDragOverAnywhere($event)"
        {# A held Alt + arrow between a keyboard move and focus reaching the moved slot lands on <body>. #}
        @keydown.window="$store.lightbox._slotFocusPending && $event.altKey && $event.key.startsWith('Arrow') && $event.preventDefault()"
        @pointerdown.window="$store.lightbox.slotDrag && $store.lightbox.endSlotDrag()"
        @focusout="$store.lightbox.isExpanded() && $nextTick(() => { if (!$el.contains(document.activeElement)) $store.lightbox.collapseExpanded(); })"
    >
        <!-- Panel header -->
        <div class="sticky top-0 bg-stone-900 md:bg-stone-900/95 border-b border-stone-700 z-10">
            <div class="px-3 py-2 flex items-center gap-2">
                <h2 class="mr-auto text-base font-semibold">Edit Tags</h2>
                <button
                    @click="$store.lightbox.closeQuickTagPanel()"
                    class="order-last p-1.5 hover:bg-white/10 rounded-full transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50"
                    aria-label="Close edit tags panel"
                >
                    <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
                    </svg>
                </button>
                {# Keep focus while a page loads and at either end. prev() and next() guard both states. #}
                <div class="flex items-center rounded-lg border border-stone-700" role="group" aria-label="Browse while tagging">
                    <button type="button" aria-label="Previous image" title="Previous image (←)"
                            @click="$store.lightbox.prev()"
                            :aria-disabled="$store.lightbox.pageLoading || ($store.lightbox.currentIndex <= 0 && !$store.lightbox.hasPrevPage)"
                            class="p-2 rounded-md text-stone-200 not-aria-disabled:hover:bg-stone-700 not-aria-disabled:active:bg-stone-600 aria-disabled:text-stone-500 aria-disabled:cursor-default focus:outline-hidden focus:ring-2 focus:ring-stone-400">
                        <svg class="size-4" aria-hidden="true" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 19l-7-7 7-7"/></svg>
                    </button>
                    <span class="w-16 truncate text-center text-xs tabular-nums text-stone-300"
                          x-text="($store.lightbox.currentIndex + 1) + ' / ' + $store.lightbox.items.length + ($store.lightbox.hasNextPage ? '+' : '')"></span>
                    <button type="button" aria-label="Next image" title="Next image (→)"
                            @click="$store.lightbox.next()"
                            :aria-disabled="$store.lightbox.pageLoading || ($store.lightbox.currentIndex >= $store.lightbox.items.length - 1 && !$store.lightbox.hasNextPage)"
                            class="p-2 rounded-md text-stone-200 not-aria-disabled:hover:bg-stone-700 not-aria-disabled:active:bg-stone-600 aria-disabled:text-stone-500 aria-disabled:cursor-default focus:outline-hidden focus:ring-2 focus:ring-stone-400">
                        <svg class="size-4" aria-hidden="true" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7"/></svg>
                    </button>
                </div>
            </div>
            <!-- Batch tagging controls (Tier 1): repeat, undo, flow-mode toggle -->
            <div class="px-3 pb-2 flex items-center gap-2 text-xs [&>button]:min-h-8 [&>button]:px-3">
                <button
                    @click="$store.lightbox.repeatPreviousTags()"
                    class="flex items-center gap-1 px-2 py-1 rounded bg-stone-800 hover:bg-stone-700 text-stone-200 focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                    aria-label="Repeat previous image's tags"
                    :aria-describedby="$store.lightbox.writeError('tags') ? 'lightbox-tag-write-error' : null"
                    title="Apply the previous image's tags to this one"
                >
                    <span>Repeat</span>
                    <kbd class="text-[10px] opacity-60">R</kbd>
                </button>
                <button
                    @click="$store.lightbox.undoLastTagAction()"
                    class="flex items-center gap-1 px-2 py-1 rounded bg-stone-800 hover:bg-stone-700 text-stone-200 focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                    aria-label="Undo last tag change"
                    :aria-describedby="$store.lightbox.writeError('tags') ? 'lightbox-tag-write-error' : null"
                    title="Undo the last tag change"
                >
                    <span>Undo</span>
                    <kbd class="text-[10px] opacity-60">U</kbd>
                </button>
                <button
                    @click="$store.lightbox.toggleFlowMode()"
                    type="button"
                    :aria-pressed="$store.lightbox.flowModeEnabled ? 'true' : 'false'"
                    aria-label="Auto-advance after tagging (flow mode)"
                    title="Auto-advance to the next image after tagging"
                    class="ml-auto flex items-center gap-1.5 px-2 py-1 rounded focus:outline-hidden focus:ring-2 focus:ring-stone-400 transition-colors"
                    :class="$store.lightbox.flowModeEnabled ? 'bg-green-800 text-green-100' : 'bg-stone-800 text-stone-300 hover:bg-stone-700'"
                >
                    <span>Flow</span>
                    <span class="font-semibold" x-text="$store.lightbox.flowModeEnabled ? 'On' : 'Off'"></span>
                </button>
            </div>
        </div>

        <!-- Panel content -->
        <div class="px-3 py-2 space-y-2">
          {# Keep every slot at the same height on screen as suggestions arrive or pills wrap. #}
          <div role="region" aria-label="Current and suggested tags" tabindex="0" data-tag-overview
               class="relative h-40 overflow-y-auto [overflow-anchor:none] rounded-md p-1 space-y-2 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-400"
               x-init="$watch('$store.lightbox.getCurrentItem()?.id', () => { $el.scrollTop = 0 })">
            {# An error must be visible even when the previous image had many rows of tags. #}
            <div x-show="$store.lightbox.writeError('tags')" x-cloak class="flex items-start gap-2"
                 x-effect="if ($store.lightbox.writeError('tags')) $el.parentElement.scrollTop = 0">
                <p id="lightbox-tag-write-error" data-write-error="tags"
                   class="flex-1 text-sm text-red-300 wrap-anywhere" x-text="$store.lightbox.writeError('tags')"></p>
                <button type="button" data-dismiss-write-error="tags"
                        @click="$store.lightbox.dismissWriteError('tags', $el.closest('[data-quick-tag-panel]')?.querySelector('[data-tag-editor-input]') ?? $el.closest('[data-quick-tag-panel]'))"
                        class="shrink-0 px-2 min-h-7 rounded text-xs text-stone-200 bg-stone-800 hover:bg-stone-700 focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                        aria-label="Dismiss tag error">Dismiss</button>
            </div>
            <!-- Tag editor (autocompleter) -->
            <template x-if="$store.lightbox.displayDetails()">
                <div
                    data-selector-title="Tags"
                    x-data="tagEditorSelector({
                        usage: 'resource',
                        selected: [...($store.lightbox.displayDetails()?.Tags || [])],
                        association: $store.lightbox.tagAssociationAdapter()
                    })"
                    x-effect="syncEntityTags($store.lightbox.displayDetails()?.ID, $store.lightbox.displayDetails()?.Tags)"
                    class="relative"
                >
                <!-- Add tag input -->
                <template x-if="!addModeForTag">
                    <div class="relative mb-2">
                        <div class="flex items-center gap-1">
                        <input
                            x-ref="autocompleter"
                            data-tag-editor-input
                            id="lightbox-tag-search"
                            type="text"
                            x-bind="inputEvents"
                            {# Same guard as the shared autocompleter: false until the "Add X?"  #}
                            {# confirmation has been shown, then '' on the way back, so leaving  #}
                            {# it puts focus back here instead of dropping it on <body>. Only    #}
                            {# while focus is lost: a tag change from elsewhere (a quick slot,   #}
                            {# navigation) also ends the confirmation, and must not pull focus   #}
                            {# off the control the user is on and into this text field.          #}
                            x-init="setTimeout(() => { const a = document.activeElement; addModeForTag !== false && (!a || a === document.body) && $el.focus(); }, 1)"
                            class="w-full min-w-0 px-3 py-1.5 bg-stone-800 border border-stone-700 rounded-md text-white placeholder-stone-400 focus:outline-hidden focus:ring-2 focus:ring-stone-400 focus:border-transparent"
                            placeholder="Search or add tags..."
                            aria-label="Search or add tags"
                            autocomplete="off"
                            role="combobox"
                            aria-autocomplete="list"
                            aria-controls="lightbox-tag-listbox"
                            :aria-activedescendant="selectedIndex >= 0 ? 'lightbox-tag-result-' + selectedIndex : null"
                            :aria-expanded="dropdownActive && (results.length > 0 || createCandidate)"
                        >

                        {% include "/partials/form/entityBrowseButton.tpl" %}
                        </div>
                        {# The selector owns both tag lists. Auto dismissal on mouseup would undo the open on focus. #}
                        <div x-ref="dropdown" popover="manual"
                             id="lightbox-tag-listbox"
                             class="bg-stone-800 border border-stone-700 rounded-md shadow-lg max-h-48 overflow-y-auto"
                             role="listbox">
                            <template x-for="(tag, rIndex) in results" :key="tag.ID">
                                <div
                                    @mousedown.prevent="setActiveIndex(rIndex); selectResult(tag)"
                                    {# mousemove, not mouseover: a list opening under a resting pointer gets a hover update with no movement, which must not take the active option from the keyboard. #}
                                    @mousemove="setActiveIndex(rIndex)"
                                    :id="'lightbox-tag-result-' + rIndex"
                                    role="option"
                                    :aria-selected="rIndex === selectedIndex"
                                    class="px-3 py-2 cursor-pointer text-sm"
                                    :class="rIndex === selectedIndex ? 'bg-amber-700 text-white' : 'text-stone-300 hover:bg-stone-700'"
                                >
                                    <span x-text="tag.Name"></span>
                                </div>
                            </template>
                            <!-- "Create X" row for the no-match case -->
                            <template x-if="createCandidate">
                                <div
                                    @mousedown.prevent="setActiveIndex(results.length); pushVal($event)"
                                    :id="'lightbox-tag-result-' + results.length"
                                    role="option"
                                    :aria-selected="selectedIndex === results.length"
                                    class="px-3 py-2 cursor-pointer text-sm border-t border-stone-700"
                                    :class="selectedIndex === results.length ? 'bg-amber-700 text-white' : 'text-stone-300 hover:bg-stone-700'"
                                >
                                    <span x-text="'Create &quot;' + createCandidate + '&quot;'"></span>
                                </div>
                            </template>
                        </div>

                        <!-- Loading indicator -->
                        <template x-if="loading">
                            <div class="absolute right-3 top-1/2 -translate-y-1/2">
                                <svg class="w-4 h-4 animate-spin text-stone-400" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24">
                                    <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                                    <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
                                </svg>
                            </div>
                        </template>
                    </div>
                </template>

                <!-- Add new tag confirmation -->
                <template x-if="addModeForTag">
                    <div data-tag-confirm-ui class="flex gap-2 items-stretch justify-between mb-3">
                        <button
                            type="button"
                            class="flex-1 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600 py-2 px-3"
                            x-text="'Add ' + addModeForTag + '?'"
                            x-init="setTimeout(() => $el.focus(), 1)"
                            {# .stop: the window Escape handler would otherwise close the whole viewer. #}
                            @keydown.escape.prevent.stop="exitAdd"
                            @keydown.enter.prevent.stop="addVal"
                            @click="addVal"
                        ></button>
                        <button
                            type="button"
                            class="border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-red-700 hover:bg-red-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-red-600 py-2 px-3"
                            @click="exitAdd"
                            @keydown.escape.prevent.stop="exitAdd"
                        >Cancel</button>
                    </div>
                </template>

                <!-- Current tags as pills -->
                <div class="flex flex-wrap gap-2 items-center">
                    <label class="text-xs font-mono text-stone-300" for="lightbox-tag-search" x-text="'Tags · ' + selectedResults.length"></label>
                    <button type="button" x-show="$store.lightbox.detailsErrorId === $store.lightbox.displayDetails()?.ID"
                            @click="$store.lightbox.retryDetails()"
                            class="min-h-7 rounded bg-stone-800 px-2 text-xs text-amber-300 hover:bg-stone-700 focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                    >Refresh failed. Retry</button>
                    <template x-for="tag in selectedResults" :key="tag.ID">
                        <span
                            class="tag-pop inline-flex max-w-full items-center gap-1 pl-2.5 pr-1 bg-amber-700 text-white text-sm rounded-full font-mono"
                            :class="{ 'opacity-60 tag-pending': pendingIds.has(String(tag.ID)), 'tag-shake': failedIds.has(String(tag.ID)) }"
                            :data-tag-pending="pendingIds.has(String(tag.ID)) ? 'true' : 'false'"
                        >
                            <span class="truncate" x-text="tag.Name" :title="tag.Name"></span>
                            <button
                                @click="removeItem(tag)"
                                type="button"
                                class="hover:bg-amber-800 rounded-full shrink-0 p-1.5 focus:outline-hidden focus:ring-1 focus:ring-white"
                                :aria-label="'Remove tag ' + tag.Name"
                            >
                                <svg class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
                                </svg>
                            </button>
                        </span>
                    </template>
                    <span x-show="!selectedResults?.length" x-cloak class="text-stone-400 text-sm italic">No tags yet</span>
                </div>
                </div>
            </template>
            <!-- Tags placeholder: nothing may be painted for the image on screen yet. Says which
                 of the two it is, so a failed load does not read as an endless wait. -->
            <template x-if="!$store.lightbox.displayDetails()">
                <div class="relative">
                    <label class="block text-sm font-medium font-mono text-stone-300 mb-1.5">Tags</label>
                    <div x-show="!$store.lightbox.detailsFailed()" class="text-stone-500 text-sm italic">Loading tags...</div>
                    <div x-show="$store.lightbox.detailsFailed()" x-cloak class="text-sm">
                        <p class="text-amber-300">Could not load this image's tags.</p>
                        <button
                            type="button"
                            @click="$store.lightbox.retryDetails()"
                            class="mt-1.5 px-2 py-1 rounded bg-stone-800 hover:bg-stone-700 text-stone-200 focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                        >Retry</button>
                    </div>
                </div>
            </template>

            <!-- Suggested tags (Tier 3): one-tap, keyboard-applyable context-aware suggestions -->
            <template x-if="$store.lightbox.suggestedTags.length">
                <div data-suggested-tags-row>
                    <div class="text-xs font-mono text-stone-300 mb-1.5">Suggested</div>
                    <!-- gap-1.5 (not gap-2) keeps this row off the .flex.flex-wrap.gap-2
                         selector that ~12 specs use to target the tag-pills container. -->
                    <ul role="list" class="flex flex-wrap gap-1.5" aria-label="Suggested tags">
                        <template x-for="(tag, sIdx) in $store.lightbox.suggestedTags" :key="tag.ID">
                            <li class="min-w-0 max-w-full">
                                <button
                                    type="button"
                                    data-suggested-tag
                                    @click="$store.lightbox.applySuggestedTag(tag)"
                                    class="inline-flex max-w-full items-center gap-1.5 px-2.5 py-1 bg-stone-800 hover:bg-amber-700 border border-stone-700 hover:border-amber-600 text-stone-200 hover:text-white text-sm rounded-full font-mono transition-colors focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                                    :aria-label="'Apply suggested tag ' + tag.Name"
                                    :aria-describedby="$store.lightbox.writeError('tags') ? 'lightbox-tag-write-error' : null"
                                >
                                    <span class="truncate" x-text="tag.Name" :title="tag.Name"></span>
                                    <kbd x-show="sIdx < 8" class="text-[10px] opacity-60" x-text="'⇧' + (sIdx + 1)"></kbd>
                                </button>
                            </li>
                        </template>
                    </ul>
                </div>
            </template>

          </div>

            <!-- Tab bar. It stays while a collection is open. -->
            <div class="flex border-t border-stone-700 pt-2" role="tablist" aria-label="Tag slot tabs">
              <template x-for="(tab, tIdx) in $store.lightbox.tabLabels" :key="tIdx">
                  {# While a slot is dragged, another QUICK panel's tab takes it (its first free slot, or #}
                  {# a swap with its last when full) and says where; held over, the tab opens. #}
                  <button
                      @click="$store.lightbox.switchTab(tIdx)"
                      @dragenter="$store.lightbox.slotDragOver({ kind: 'tab', tab: tIdx }, $event)"
                      @dragover="$store.lightbox.slotDragOver({ kind: 'tab', tab: tIdx }, $event)"
                      @drop="$store.lightbox.dropOnTab(tIdx, $event)"
                      :data-quick-tab="tIdx"
                      role="tab"
                      :aria-selected="$store.lightbox.activeTab === tIdx"
                      class="relative overflow-hidden flex-1 flex flex-col items-center py-1.5 rounded-lg text-xs font-mono transition-colors focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                      :class="$store.lightbox.isTabDropTarget(tIdx)
                          ? 'bg-amber-500/20 text-amber-200 ring-2 ring-amber-400'
                          : ($store.lightbox.activeTab === tIdx
                              ? 'bg-stone-700 text-white'
                              : 'text-stone-400 hover:bg-stone-800 hover:text-stone-300')
                            + ($store.lightbox.panelDropPreview(tIdx) ? ' outline-1 outline-dashed -outline-offset-2 outline-amber-700/70' : '')"
                  >
                      {# A named panel shows its name, cut to the tab's width; hovering the tab shows all of it. #}
                      <span x-text="$store.lightbox.panelName(tIdx)" :title="tIdx < 4 && $store.lightbox.panelNames[tIdx] || null"
                            data-quick-tab-name class="max-w-full truncate px-0.5 text-[11px] font-semibold"></span>
                      <kbd x-show="!$store.lightbox.isTabDropTarget(tIdx)" class="text-[10px] opacity-60" x-text="'(' + tab.key + ')'"></kbd>
                      <span x-show="$store.lightbox.isTabDropTarget(tIdx)" data-quick-tab-drop-preview class="text-[10px] font-semibold"
                            x-text="(($store.lightbox.panelDropPreview(tIdx) || {}).action === 'swap' ? '\u21C4 slot ' : '\u2192 slot ') + ((($store.lightbox.panelDropPreview(tIdx) || {}).index ?? 0) + 1)"></span>
                      <span x-show="$store.lightbox._tabSpring && $store.lightbox._tabSpring.tab === tIdx"
                            class="quick-tab-spring absolute bottom-0 left-0 h-0.5 bg-amber-400" aria-hidden="true"></span>
                  </button>
              </template>
            </div>

            <!-- Slot grid in numpad order (7 8 9 / 4 5 6 / 1 2 3), one row at a time so an open
                 collection can open under its own row and leave the other slots where they are. -->
            <div class="flex flex-col gap-2" role="tabpanel" :aria-label="$store.lightbox.panelName($store.lightbox.activeTab)"
                 {# Save replaces RECENT under the pointer. Keep a double-click's second press #}
                 {# from focusing or activating the unrelated slot now in the same place. #}
                 @mousedown.capture="savedByClick && $event.detail > 1 && $event.preventDefault()"
                 @pointerdown.capture="pointerAction = tagAction($event)"
                 @keydown.space.capture="if (!$event.repeat) spaceAction = tagAction($event)"
                 @keyup.space.capture="if (spaceAction !== tagAction($event)) $event.preventDefault()"
                 @click.capture="guardClick($event)"
                 x-data="{
                   savedByClick: false,
                   // Flow can change images and a refresh can turn Add into Remove
                   // before the pointer or Space is released. Cancel only a changed press.
                   pointerAction: null,
                   spaceAction: null,
                   tagAction(event) {
                       const button = event.target.closest('[data-tag-action]');
                       if (!button) return null;
                       const box = $store.lightbox;
                       return [box.getCurrentItem()?.id, box.activeTab, button.dataset.tagAction].join(':');
                   },
                   guardClick(event) {
                       if (this.savedByClick && event.detail > 1) return event.stopPropagation();
                       this.savedByClick = false;
                       if (event.detail && this.pointerAction !== this.tagAction(event)) event.stopPropagation();
                   },
                   get destination() { return $store.lightbox.recentDestination() },
                   get settingsFailed() { return $store.lightbox.recentSettingsFailed() },
                 }">
                <template x-if="!$store.lightbox.isQuickTab()">
                  <p class="h-8 flex items-center gap-1 text-xs text-stone-300">
                    <span x-show="!settingsFailed" class="truncate" x-text="$store.lightbox.panelName($store.lightbox.lastQuickTab)"></span>
                    <span class="shrink-0" x-text="settingsFailed ? 'Settings unavailable. Reload to save.' : !$store.lightbox._quickTagsReady ? '· Loading…' : destination
                        ? '· Save to ' + destination.key : 'is full. Choose another tab first.'"></span>
                  </p>
                </template>
                {# A QUICK panel's name, renamed in place: Enter or leaving the field keeps the edit, Escape #}
                {# drops it, and a blank name brings back QUICK N. The edit is for the panel it started on. #}
                <template x-if="$store.lightbox.isQuickTab()">
                  <div data-panel-name class="flex min-h-8 items-center gap-2"
                       x-data="{
                           renaming: false,
                           tab: 0,
                           start() {
                               this.tab = $store.lightbox.activeTab;
                               $refs.field.value = $store.lightbox.panelNames[this.tab] ?? '';
                               this.renaming = true;
                               $nextTick(() => { $refs.field.focus(); $refs.field.select(); });
                           },
                           finish(keep, refocus) {
                               if (!this.renaming) return;
                               this.renaming = false;
                               if (keep) $store.lightbox.setPanelName(this.tab, $refs.field.value);
                               if (refocus) $nextTick(() => $refs.renameButton.focus());
                           },
                       }">
                    {# :class, not x-show: x-show can reveal a frame after $nextTick, and focus would miss the field. #}
                    <div :class="renaming ? 'hidden' : 'flex'" class="min-w-0 flex-1 items-center gap-2">
                      <h3 class="min-w-0 flex-1 truncate font-mono text-xs font-semibold tracking-wide text-stone-300"
                          x-text="$store.lightbox.panelName($store.lightbox.activeTab)"
                          :title="$store.lightbox.panelName($store.lightbox.activeTab)"></h3>
                      <button type="button" x-ref="renameButton"
                              data-panel-rename
                              @click="start()"
                              {# Focus comes back here on Enter or Escape; a held key must not reopen the field or close the viewer. #}
                              @keydown.enter="$event.repeat && $event.preventDefault()"
                              @keydown.escape="$event.repeat && ($event.preventDefault(), $event.stopPropagation())"
                              :disabled="!$store.lightbox._quickTagsReady"
                              class="inline-flex shrink-0 items-center gap-1 min-h-7 px-1.5 rounded font-mono text-xs text-stone-400 hover:text-stone-200 hover:bg-stone-800 disabled:opacity-50 focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                              :aria-label="'Rename ' + $store.lightbox.panelName($store.lightbox.activeTab)">
                        <svg class="w-3.5 h-3.5" aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20h9"></path><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"></path></svg>
                        Rename
                      </button>
                    </div>
                    <div :class="renaming ? 'flex' : 'hidden'" class="min-w-0 flex-1 items-center gap-2">
                      <input type="text" x-ref="field"
                             data-panel-name-input
                             maxlength="40"
                             autocomplete="off"
                             :placeholder="$store.lightbox.tabLabels[tab].name"
                             :aria-label="'Name of panel ' + $store.lightbox.tabLabels[tab].name"
                             aria-describedby="quick-tag-panel-name-hint"
                             {# Not while an IME is composing: there Enter accepts and Escape dismisses its candidates. #}
                             @keydown.enter="!$event.isComposing && ($event.preventDefault(), finish(true, true))"
                             {# stop: the viewer's window Escape would otherwise close it. #}
                             @keydown.escape="!$event.isComposing && ($event.preventDefault(), $event.stopPropagation(), finish(false, true))"
                             @blur="finish(true, false)"
                             class="min-w-0 flex-1 px-2 py-1 bg-stone-900 border border-stone-500 rounded-md font-mono text-xs text-white placeholder-stone-400 focus:outline-hidden focus:ring-2 focus:ring-stone-400 focus:border-transparent">
                      <span id="quick-tag-panel-name-hint" class="shrink-0 inline-flex items-center gap-1 font-mono text-[10px] text-stone-400">
                        <kbd class="rounded border border-b-2 border-stone-600 px-1 text-stone-300" aria-hidden="true">&#8629;</kbd><span class="sr-only">Enter</span> save
                        <kbd class="rounded border border-b-2 border-stone-600 px-1 text-stone-300" aria-hidden="true">Esc</kbd><span class="sr-only">Escape</span> cancel
                      </span>
                    </div>
                  </div>
                </template>
                <template x-for="row in [0, 1, 2]" :key="row">
                  <div class="flex flex-col gap-2">
                    <div class="grid grid-cols-3 gap-2">
                    <template x-for="col in [0, 1, 2]" :key="col">
                        <div data-quick-slot-cell
                             class="relative h-27 transition-opacity motion-reduce:transition-none"
                             :class="$store.lightbox.isExpanded() && !isOpen && !$store.lightbox.slotDrag ? 'opacity-60 hover:opacity-100 focus-within:opacity-100' : ''"
                             @dragenter="$store.lightbox.slotDragOver({ kind: 'slot', index: idx }, $event)"
                             @dragover="$store.lightbox.slotDragOver({ kind: 'slot', index: idx }, $event)"
                             @drop="$store.lightbox.dropOnSlot(idx, $event)"
                             x-data="{
                            get idx() { return $store.lightbox.numpadIndex(row * 3 + col) },
                            get slot() { return $store.lightbox.getActiveTabSlots()[this.idx] },
                            get tags() {
                                const s = this.slot;
                                if (!s) return [];
                                return Array.isArray(s) ? s : [s];
                            },
                            get matchState() { return $store.lightbox.slotMatchState(this.idx) },
                            get pending() { return $store.lightbox.slotPending(this.idx) },
                            get isEditing() { return $store.lightbox.editingSlotIndex === this.idx && $store.lightbox.isQuickTab() },
                            get isCollection() { return this.tags.length > 1 },
                            get isOpen() { return $store.lightbox.expandedSlotIndex === this.idx },
                            get name() { return $store.lightbox.collectionName(this.idx) },
                            get dropAction() { return $store.lightbox.isSlotDropTarget(this.idx) ? $store.lightbox.slotDropAction(this.idx) : null },
                            tagNames() { return this.tags.map(t => t.name ?? t.Name).join(', ') },
                            saveLabel() {
                                if (settingsFailed) return 'Reload to save ' + this.tagNames();
                                return 'Save ' + this.tagNames() + ' to ' + $store.lightbox.panelName($store.lightbox.lastQuickTab)
                                    + (destination ? ' slot ' + (destination.index + 1) : '');
                            },
                        }">
                            {# What letting go here would do, over the slot it would do it to. #}
                            <div x-show="dropAction" x-cloak data-quick-slot-drop-hint
                                 class="pointer-events-none absolute inset-0 z-10 rounded-lg border-2 border-amber-400 bg-stone-950/75 text-amber-200 flex flex-col items-center justify-center gap-1 text-[11px] font-semibold uppercase tracking-wide"
                                 aria-hidden="true">
                                <svg x-show="dropAction === 'swap'" class="w-5 h-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M7 4 3 8l4 4"></path><path d="M3 8h14"></path><path d="m17 20 4-4-4-4"></path><path d="M21 16H7"></path></svg>
                                <svg x-show="dropAction === 'move'" class="w-5 h-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 5v14"></path><path d="m19 12-7 7-7-7"></path></svg>
                                <span x-text="dropAction === 'swap' ? 'Swap' : 'Move here'"></span>
                            </div>
                            <!-- EDITING MODE: the tile marks the slot; the editor opens under the row. -->
                            {# mousedown.prevent keeps focus in the editor, so its focusout does not close #}
                            {# it under the pointer and turn this click into one on the slot behind it.   #}
                            <template x-if="isEditing">
                                <div class="w-full h-full rounded-lg border-2 border-amber-500 bg-amber-900/20 text-amber-200 flex flex-col items-center justify-center gap-1 cursor-pointer"
                                     data-quick-slot-editing
                                     aria-hidden="true"
                                     @mousedown.prevent
                                     @click="$store.lightbox.stopEditingSlot({ restoreFocus: true })">
                                    <kbd class="text-sm font-mono text-amber-300" x-text="$store.lightbox.quickTagKeyLabel(idx)"></kbd>
                                    <span class="text-[10px] font-mono uppercase tracking-wide">editing</span>
                                </div>
                            </template>

                            <!-- DISPLAY MODE: filled slot -->
                            <template x-if="!isEditing && tags.length > 0">
                                {# Draggable on QUICK tabs: dropped on another slot it moves there, or the two trade places. #}
                                <div class="relative flex flex-col w-full h-full rounded-lg border transition-colors motion-reduce:transition-none"
                                    :draggable="$store.lightbox.isQuickTab() ? 'true' : 'false'"
                                    @dragstart="$store.lightbox.startSlotDrag(idx, $event)"
                                    @dragend="$store.lightbox.endSlotDrag()"
                                    :data-quick-slot-tile="idx"
                                    :class="{
                                        'cursor-grab active:cursor-grabbing': $store.lightbox.isQuickTab(),
                                        'opacity-35 border-dashed!': $store.lightbox.isDraggingSlot(idx),
                                        'quick-slot-landed': $store.lightbox.hasSlotLanded(idx),
                                        'bg-green-900/30 border-green-600 text-green-200': matchState === 'all',
                                        'bg-amber-900/20 border-amber-600/70 text-amber-200': matchState === 'some',
                                        'bg-stone-800 border-stone-700 text-stone-200': matchState === 'none',
                                        'ring-2 ring-amber-500': isOpen,
                                    }"
                                >
                                    <button
                                        type="button"
                                        :data-quick-slot="idx"
                                        :aria-busy="pending"
                                        :data-tag-action="isCollection ? 'open:' + idx : (tags[0]?.id ?? tags[0]?.ID) + ':' + matchState"
                                        @click="$store.lightbox.handleSlotClick(idx)"
                                        {# A held Enter repeats the native click, which would toggle a collection open and shut. #}
                                        @keydown.enter="$event.repeat && $event.preventDefault()"
                                        {# Alt + arrows move the slot within the panel; the Move controls of the editor reach other panels. #}
                                        @keydown="$store.lightbox.handleSlotMoveKeydown(idx, $event)"
                                        class="w-full flex-1 min-h-0 flex flex-col items-center justify-center gap-0.5 pt-7 pb-0.5 px-1.5 rounded-lg active:bg-white/15 focus:outline-hidden focus:ring-2 focus:ring-white"
                                        :class="!isCollection && matchState === 'all' ? 'hover:bg-red-900/50 hover:text-red-200' : 'hover:bg-white/10'"
                                        :aria-label="isCollection
                                            ? 'Collection ' + (name ? name + ': ' : '') + tagNames() + (matchState === 'all' ? ', all on this image' : matchState === 'some' ? ', ' + tags.filter(t => $store.lightbox.isTagOnResource(t.id ?? t.ID)).length + ' of ' + tags.length + ' on this image' : '')
                                            : (matchState === 'all' ? 'Remove ' : 'Add ') + tagNames()"
                                        {# Alpine preserves a null :aria-expanded as the literal string "null". #}
                                        x-effect="isCollection ? $el.setAttribute('aria-expanded', String(isOpen)) : $el.removeAttribute('aria-expanded')"
                                        :aria-controls="isCollection ? 'quick-tag-collection' : null"
                                        :aria-description="(isCollection ? 'Collection of ' + tags.length + ' tags. Opens to pick single tags. ' : '')
                                            + ($store.lightbox.isQuickTab() ? 'Alt with an arrow key moves it' : '')"
                                        {# The tile prints only what fits; hovering it lists every name. #}
                                        :title="(name ? name + ': ' : '') + tagNames()"
                                        :aria-keyshortcuts="$store.lightbox.quickTagKeyLabel(idx)"
                                        :aria-describedby="$store.lightbox.writeError('tags') ? 'lightbox-tag-write-error' : null"
                                    >
                                        <kbd class="absolute top-0 h-7 flex items-center font-mono text-xs font-semibold text-stone-300" x-text="$store.lightbox.quickTagKeyLabel(idx)"></kbd>
                                        {# A named collection shows its name in place of its tags, on up to two lines. #}
                                        <span class="text-xs font-semibold max-w-full text-center leading-tight wrap-anywhere line-clamp-2" x-text="isCollection ? (name || $store.lightbox.slotTitle(tags)) : tagNames()"></span>
                                        <span x-show="!isCollection" aria-hidden="true" class="shrink-0 text-[11px]"
                                              x-text="pending ? 'Saving…' : (matchState === 'all' ? '✓ Added' : '+ Add')"></span>
                                        {# A collection says so before it is opened: a stack, its tag count and #}
                                        {# a chevron that turns while it is open. #}
                                        <template x-if="isCollection">
                                            <span class="inline-flex shrink-0 items-center gap-1 font-mono text-[10px]" aria-hidden="true">
                                                <svg class="w-2.5 h-2.5" aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3 3 8l9 5 9-5-9-5Z"></path><path d="m3 13 9 5 9-5"></path></svg>
                                                <span><span x-show="matchState === 'some'" x-text="tags.filter(t => $store.lightbox.isTagOnResource(t.id ?? t.ID)).length + '/'"></span><span data-collection-count x-text="tags.length"></span></span>
                                                <svg class="w-2.5 h-2.5 transition-transform motion-reduce:transition-none" aria-hidden="true" :class="isOpen ? 'rotate-180' : ''" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"><path d="m6 9 6 6 6-6"></path></svg>
                                            </span>
                                        </template>
                                    </button>
                                    {# The shortcut is add-only. Even a double click cannot strip a collection. #}
                                    <template x-if="isCollection">
                                        <button type="button" :data-quick-add-all="idx"
                                                :data-tag-action="'add-all:' + idx"
                                                @click.stop="matchState !== 'all' && $store.lightbox.toggleTabTag(idx, { intent: 'add' })"
                                                @keydown.enter="$event.repeat && $event.preventDefault()"
                                                :aria-disabled="pending || matchState === 'all'"
                                                :aria-busy="pending"
                                                :aria-label="(matchState === 'all' ? 'Added all tags from slot ' : 'Add all tags from slot ') + (idx + 1) + ': ' + (name || tagNames())"
                                                :aria-describedby="$store.lightbox.writeError('tags') ? 'lightbox-tag-write-error' : null"
                                                :title="tagNames()"
                                                class="h-7 shrink-0 rounded-b-lg border-t border-current/20 text-xs font-semibold focus:outline-hidden focus:ring-2 focus:ring-white"
                                                :class="matchState === 'all' ? 'cursor-default' : 'bg-amber-500/10 text-amber-200 hover:bg-amber-500 hover:text-stone-950 active:bg-amber-400'"
                                                x-text="pending ? 'Saving…' : (matchState === 'all' ? '✓ Added' : 'Add all')"></button>
                                    </template>
                                    <template x-if="!$store.lightbox.isQuickTab()">
                                        <button type="button" :data-save-recent="idx"
                                                :data-tag-action="'save:' + slot?.id + ':' + destination?.key"
                                                @click.stop="savedByClick = $event.detail > 0; $store.lightbox.saveRecentTag(idx)"
                                                :disabled="!destination"
                                                :aria-label="saveLabel()"
                                                :title="saveLabel()"
                                                class="h-7 shrink-0 rounded-b-lg border-t border-current/20 text-xs font-semibold text-amber-200 enabled:hover:bg-amber-500 enabled:hover:text-stone-950 enabled:active:bg-amber-400 disabled:text-stone-400 focus:outline-hidden focus:ring-2 focus:ring-white"
                                                x-text="settingsFailed ? 'Unavailable' : destination ? 'Save → ' + destination.key : ($store.lightbox._quickTagsReady ? 'Full' : 'Loading…')"></button>
                                    </template>
                                    <!-- Add button (QUICK tabs only) -->
                                    {# Deferred-work item 8: this was `opacity-0 group-hover:opacity-100`, #}
                                    {# and it is the only way to put tags into a quick-tag slot. On touch  #}
                                    {# there is no hover and no :focus-visible before the tap, so the slot #}
                                    {# could not be configured at all. .touch-reachable owns the opacity.  #}
                                    <template x-if="$store.lightbox.isQuickTab()">
                                        <button
                                            @click.stop="$store.lightbox.startEditingSlot(idx)"
                                            :data-quick-slot-add="idx"
                                            {# A held Enter would close the editor from Done, land here, and open it again. #}
                                            @keydown.enter="$event.repeat && $event.preventDefault()"
                                            class="touch-reachable absolute top-0 left-0 size-7 grid place-items-center hover:bg-white/15 active:bg-white/25 rounded-md focus:outline-hidden focus:ring-2 focus:ring-white"
                                            title="Edit slot tags"
                                            :aria-label="'Add tags to slot ' + $store.lightbox.quickTagKeyLabel(idx)"
                                        >
                                            <svg class="size-4 text-stone-300" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4"></path>
                                            </svg>
                                        </button>
                                    </template>
                                    <!-- Clear button (QUICK tabs only) -->
                                    {# Deferred-work item 8: same defect as the Add button above, and the #}
                                    {# only way to empty a slot. See .touch-reachable in public/index.css. #}
                                    <template x-if="$store.lightbox.isQuickTab()">
                                        <button
                                            @click.stop="$store.lightbox.clearQuickTagSlot(idx)"
                                            class="touch-reachable absolute top-0 right-0 size-7 grid place-items-center text-stone-400 hover:text-red-200 hover:bg-red-900/60 active:bg-red-800 rounded-md focus:outline-hidden focus:ring-2 focus:ring-white"
                                            title="Clear slot"
                                            :aria-label="'Clear slot ' + $store.lightbox.quickTagKeyLabel(idx)"
                                        >
                                            <svg class="size-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
                                            </svg>
                                        </button>
                                    </template>
                                </div>
                            </template>

                            <!-- EMPTY SLOT -->
                            <template x-if="!isEditing && tags.length === 0 && $store.lightbox.isQuickTab()">
                                <button type="button"
                                        :data-quick-slot-empty="idx"
                                        class="w-full h-full rounded-lg border border-dashed border-stone-700 hover:border-stone-400 hover:bg-stone-800 flex flex-col items-center justify-center gap-1 text-stone-400 focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                                        :class="$store.lightbox.slotDrag && !dropAction ? 'border-stone-500' : ''"
                                        @click="$store.lightbox.startEditingSlot(idx)"
                                        @keydown.enter="$event.repeat && $event.preventDefault()"
                                        :aria-label="'Slot ' + $store.lightbox.quickTagKeyLabel(idx) + ', click to assign'">
                                    <kbd class="text-sm font-mono" x-text="$store.lightbox.quickTagKeyLabel(idx)"></kbd>
                                    <span class="text-[10px] italic">click to assign</span>
                                </button>
                            </template>
                            <template x-if="!isEditing && tags.length === 0 && !$store.lightbox.isQuickTab()">
                                <div class="w-full h-full rounded-lg border border-dashed border-stone-700 flex flex-col items-center justify-center gap-1">
                                    <kbd class="text-sm font-mono text-stone-400" x-text="$store.lightbox.quickTagKeyLabel(idx)"></kbd>
                                    <span class="text-[10px] text-stone-400 italic">empty</span>
                                </div>
                            </template>
                        </div>
                    </template>
                    </div>

                    <!-- The open collection, under its row. -->
                    <template x-if="$store.lightbox.expandedRow() === row">
                      <div id="quick-tag-collection"
                           data-collection-drawer
                           role="region"
                           :aria-label="($store.lightbox.collectionName($store.lightbox.expandedSlotIndex) ? $store.lightbox.collectionName($store.lightbox.expandedSlotIndex) + ', slot ' : 'Slot ') + $store.lightbox.quickTagKeyLabel($store.lightbox.expandedSlotIndex) + ' tags'"
                           class="relative mt-1 rounded-xl border border-amber-600 bg-stone-800 p-3 flex flex-col gap-3">
                        {# The caret points at the open slot: column c's centre is c widths and c #}
                        {# gaps in, plus half a width, with gap-2 (0.5rem) between three columns. #}
                        <div aria-hidden="true"
                             class="absolute -top-[7px] w-3 h-3 rotate-45 border-l border-t border-amber-600 bg-stone-800"
                             :style="{ left: 'calc((100% - 1rem) / 6 * ' + (2 * $store.lightbox.expandedColumn() + 1) + ' + ' + (0.5 * $store.lightbox.expandedColumn()) + 'rem - 6px)' }"></div>
                        <div class="flex items-center justify-between gap-2">
                          <span class="font-mono text-xs tracking-wide text-stone-400" aria-hidden="true"
                                x-text="'SLOT ' + $store.lightbox.quickTagKeyLabel($store.lightbox.expandedSlotIndex) + ' · ' + $store.lightbox.expandedTags().length + ' TAGS'"></span>
                          <button type="button"
                                  @click="$store.lightbox.collapseExpanded()"
                                  class="inline-flex items-center gap-1.5 min-h-7 px-1 rounded font-mono text-xs text-stone-400 hover:text-stone-200 focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                                  :aria-label="'Close slot ' + $store.lightbox.quickTagKeyLabel($store.lightbox.expandedSlotIndex)"
                                  aria-keyshortcuts="Escape">
                            <kbd class="rounded border border-b-2 border-stone-600 px-1 text-stone-300">Esc</kbd>
                            close
                          </button>
                        </div>

                        <p x-show="$store.lightbox.collectionName($store.lightbox.expandedSlotIndex)"
                           data-collection-name
                           class="-mt-1 text-base font-semibold text-white break-words"
                           x-text="$store.lightbox.collectionName($store.lightbox.expandedSlotIndex)"></p>

                        {# Names of one family share their leading words; they are printed once here, #}
                        {# so each button below can show the part that tells its tag apart. #}
                        <p x-show="$store.lightbox.expandedNameParts().prefix"
                           data-collection-prefix
                           class="-mt-1 text-sm font-semibold text-amber-200 break-words"
                           x-text="$store.lightbox.expandedNameParts().prefix"></p>

                        <button type="button"
                                :data-tag-action="$store.lightbox.expandedAllAction() + ':' + $store.lightbox.expandedSlotIndex"
                                @click="$store.lightbox.applyExpandedCollection()"
                                class="min-h-11 w-full rounded-lg px-3 flex items-center justify-between gap-2 text-sm font-bold focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-offset-stone-800"
                                :class="$store.lightbox.expandedAllAction() === 'remove'
                                    ? 'bg-red-800 hover:bg-red-700 text-white focus:ring-red-400'
                                    : 'bg-amber-500 hover:bg-amber-400 text-stone-950 focus:ring-amber-300'"
                                :aria-label="($store.lightbox.expandedAllAction() === 'remove' ? 'Remove all ' : 'Add all ') + $store.lightbox.expandedTags().length"
                                :aria-keyshortcuts="$store.lightbox.quickTagKeyLabel($store.lightbox.expandedSlotIndex) + ' Enter'"
                                :aria-describedby="$store.lightbox.writeError('tags') ? 'lightbox-tag-write-error' : null">
                          <span class="inline-flex items-center gap-2">
                            <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3 3 8l9 5 9-5-9-5Z"></path><path d="m3 13 9 5 9-5"></path></svg>
                            <span x-text="($store.lightbox.expandedAllAction() === 'remove' ? 'Remove all ' : 'Add all ') + $store.lightbox.expandedTags().length"></span>
                          </span>
                          <span class="inline-flex items-center gap-1 font-mono text-xs font-semibold" aria-hidden="true">
                            <kbd class="rounded border border-b-2 border-current px-1.5" x-text="$store.lightbox.quickTagKeyLabel($store.lightbox.expandedSlotIndex)"></kbd>
                            or
                            <kbd class="rounded border border-b-2 border-current px-1.5">&#8629;</kbd>
                          </span>
                        </button>

                        <ul role="list" class="grid grid-cols-2 gap-2" aria-label="Single tags">
                          <template x-for="(tag, cIdx) in $store.lightbox.expandedTags()" :key="tag.id ?? tag.ID">
                            <li x-data="{
                                get isOn() { return $store.lightbox.isTagOnResource(tag.id ?? tag.ID) },
                                get name() { return tag.name ?? tag.Name },
                                get part() { return $store.lightbox.expandedNameParts().parts[cIdx] ?? { shared: '', tail: this.name } },
                            }">
                              <button type="button"
                                      :data-tag-action="(tag.id ?? tag.ID) + ':' + isOn"
                                      @click="$store.lightbox.toggleExpandedTag(cIdx)"
                                      :title="name"
                                      class="w-full min-h-11 rounded-lg border px-3 py-1 flex items-center justify-between gap-2 text-sm font-semibold text-left transition-colors focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                                      :class="isOn
                                          ? 'border-green-600/60 bg-green-900/30 text-green-200 hover:border-red-600/60 hover:bg-red-900/30 hover:text-red-200'
                                          : 'border-stone-700 bg-stone-900 text-stone-200 hover:border-amber-700 hover:bg-amber-900/20 hover:text-amber-200'"
                                      :aria-label="(isOn ? 'Remove ' : 'Add ') + name"
                                      :aria-keyshortcuts="$store.lightbox.collectionKeyLabel(cIdx) || null"
                                      :aria-describedby="$store.lightbox.writeError('tags') ? 'lightbox-tag-write-error' : null">
                                <span class="inline-flex min-w-0 items-center gap-1.5">
                                  <svg :class="isOn ? '' : 'invisible'" class="w-3.5 h-3.5 shrink-0 text-green-400" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5 12.5 10 17 19 7"></path></svg>
                                  {# The start this tag shares with a sibling sits small and faded above, and is cut #}
                                  {# first; the tail, unique in the collection, wraps under it rather than being cut. #}
                                  <span class="flex min-w-0 flex-col" data-collection-tag-label>
                                    <span x-show="part.shared" class="truncate text-[11px] font-normal leading-tight opacity-60" data-collection-tag-shared x-text="part.shared"></span>
                                    <span class="line-clamp-2 break-words leading-tight" data-collection-tag-tail x-text="part.tail"></span>
                                  </span>
                                </span>
                                <kbd x-show="$store.lightbox.collectionKeyLabel(cIdx)"
                                     class="shrink-0 rounded border border-b-2 border-stone-600 px-1.5 font-mono text-xs text-stone-300"
                                     aria-hidden="true"
                                     x-text="$store.lightbox.collectionKeyLabel(cIdx)"></kbd>
                              </button>
                            </li>
                          </template>
                        </ul>
                      </div>
                    </template>

                    <!-- The slot editor, under its row: full width, so names and results have room. -->
                    {# Keyed on the slot, so moving to another slot starts a fresh editor whose #}
                    {# search takes focus again, and every handler below knows which slot it serves. #}
                    <template x-for="idx in ($store.lightbox.editingRow() === row ? [$store.lightbox.editingSlotIndex] : [])" :key="idx">
                      <div id="quick-tag-slot-editor"
                           data-slot-editor
                           role="group"
                           :aria-label="'Edit slot ' + $store.lightbox.quickTagKeyLabel(idx)"
                           class="relative mt-1 rounded-xl border border-amber-500 bg-stone-800 p-3"
                           x-data="{ hadFocus: false }"
                           @focusin="hadFocus = true"
                           {# A click anywhere else closes it, once the click is done, so nothing moves under the pointer. #}
                           {# Capture on the window: the panel stops click bubbling. The Browse dialog (its backdrop #}
                           {# included) is part of editing, and the editing tile hands focus back itself. #}
                           @click.window.capture="!$el.contains($event.target) && !$store.entityPicker.isOpen && !$event.target.closest?.('[aria-labelledby=entity-picker-title], [data-quick-slot-editing]') && $store.lightbox.editingSlotIndex === idx && $store.lightbox.stopEditingSlot()"
                           {# On the window in capture: ahead of the search field's own Escape, and of the viewer's when a click #}
                           {# in here left focus on the dialog. handleSlotEditorEscape leaves fields elsewhere their Escape. #}
                           @keydown.escape.window.capture="$store.lightbox.editingSlotIndex === idx && !$store.entityPicker.isOpen && $store.lightbox.handleSlotEditorEscape($event, $el)"
                           {# Tabbing to anything outside closes it, from in here or from focus a click parked on the dialog. #}
                           {# Focus a click moves is not :focus-visible, and is left to the click. Not before it has had focus: #}
                           {# the tile that opened it is replaced, and the viewer rescues that focus before the search takes it. #}
                           @focusin.window="hadFocus && $store.lightbox.editingSlotIndex === idx && !$store.entityPicker.isOpen && !$el.contains($event.target) && $event.target.matches?.(':focus-visible') && $store.lightbox.stopEditingSlot()">
                        {# Same caret arithmetic as the collection drawer above. #}
                        <div aria-hidden="true"
                             class="absolute -top-[7px] w-3 h-3 rotate-45 border-l border-t border-amber-500 bg-stone-800"
                             :style="{ left: 'calc((100% - 1rem) / 6 * ' + (2 * $store.lightbox.editingColumn() + 1) + ' + ' + (0.5 * $store.lightbox.editingColumn()) + 'rem - 6px)' }"></div>
                          <div class="flex flex-col gap-3"
                               x-data="{
                                   get tags() {
                                       const s = $store.lightbox.getActiveTabSlots()[idx];
                                       return s ? (Array.isArray(s) ? s : [s]) : [];
                                   },
                               }">
                            <div class="flex items-center justify-between gap-2">
                              <span class="font-mono text-xs tracking-wide text-stone-400" aria-hidden="true"
                                    x-text="'SLOT ' + $store.lightbox.quickTagKeyLabel(idx) + ' · ' + (tags.length === 1 ? '1 TAG' : tags.length + ' TAGS')"></span>
                              <button type="button"
                                      @click="$store.lightbox.stopEditingSlot({ restoreFocus: true })"
                                      class="inline-flex items-center gap-1.5 min-h-7 px-1 rounded font-mono text-xs text-stone-400 hover:text-stone-200 focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                                      aria-keyshortcuts="Escape">
                                <kbd class="rounded border border-b-2 border-stone-600 px-1 text-stone-300" aria-hidden="true">Esc</kbd>
                                done
                              </button>
                            </div>
                            {# The selector owns which tags it excludes, so a chip's remove goes through #}
                            {# it: the slot loses the tag and the search offers it again at once. #}
                            <div class="flex flex-col gap-3"
                                 x-data="multiEntitySelector({
                                     entity: 'tag',
                                     tagSuggestions: { usage: 'resource' },
                                     selected: tags.map(t => ({ID: t.id, Name: t.name})),
                                     onChange: (change) => {
                                         change.added.forEach(option => $store.lightbox.addTagToSlot(idx, option.raw));
                                         change.removed.forEach(option => $store.lightbox.removeTagFromSlot(idx, option.raw.ID));
                                     },
                                 })"
                                 {# The slot is the source of truth: tags that land while this is open (settings #}
                                 {# hydrating late) join the selection, so their chips can be removed too. #}
                                 x-effect="_replaceSelection(tags.map(t => ({ID: t.id, Name: t.name})))"
                                 {# Held keys: Backspace in the empty search removes the last tag, and one still clearing the query #}
                                 {# must not empty the slot; an Enter held since it opened the editor must not pick a suggestion. #}
                                 @keydown.capture="$event.repeat && ($event.key === 'Enter' || ($event.key === 'Backspace' && !$event.target.value)) && ($event.preventDefault(), $event.stopPropagation())">
                              {# Keep the focused search above the chips so adding a row cannot push it out of view. #}
                              <div class="relative">
                                <div class="flex items-center gap-1">
                                <input
                                    x-ref="autocompleter"
                                    type="text"
                                    x-bind="inputEvents"
                                    x-init="$nextTick(() => $store.lightbox.focusSlotEditor($el))"
                                    class="w-full min-w-0 px-3 py-2 bg-stone-900 border border-stone-600 rounded-md text-sm text-white placeholder-stone-500 focus:outline-hidden focus:ring-2 focus:ring-stone-400 focus:border-transparent"
                                    placeholder="Add tag..."
                                    :aria-label="'Add tag to slot ' + $store.lightbox.quickTagKeyLabel(idx)"
                                    autocomplete="off"
                                    role="combobox"
                                    aria-autocomplete="list"
                                    aria-controls="quick-tag-slot-listbox"
                                    :aria-activedescendant="selectedIndex >= 0 ? 'quick-tag-slot-result-' + selectedIndex : null"
                                    :aria-expanded="dropdownActive && results.length > 0"
                                >
                                {% include "/partials/form/entityBrowseButton.tpl" %}
                                </div>
                                <div x-ref="dropdown" popover="manual"
                                     id="quick-tag-slot-listbox"
                                     class="bg-stone-800 border border-stone-700 rounded-md shadow-lg max-h-48 overflow-y-auto"
                                     role="listbox">
                                  <template x-for="(tag, rIndex) in results" :key="tag.ID">
                                    <div
                                        @mousedown.prevent="setActiveIndex(rIndex); selectResult(tag)"
                                        {# mousemove, not mouseover: a list opening under a resting pointer gets a hover update with no movement, which must not take the active option from the keyboard. #}
                                        @mousemove="setActiveIndex(rIndex)"
                                        :id="'quick-tag-slot-result-' + rIndex"
                                        role="option"
                                        :aria-selected="rIndex === selectedIndex"
                                        class="px-3 py-2 cursor-pointer text-sm"
                                        :class="rIndex === selectedIndex ? 'bg-amber-700 text-white' : 'text-stone-300 hover:bg-stone-700'"
                                    >
                                      <span x-text="tag.Name"></span>
                                    </div>
                                  </template>
                                </div>
                              </div>
                              <ul x-show="tags.length" role="list" class="flex flex-wrap gap-1.5" aria-label="Tags in this slot">
                                <template x-for="t in tags" :key="t.id">
                                  <li class="inline-flex max-w-full items-center gap-1 rounded-md bg-stone-700 py-1 pl-2 pr-1 text-sm text-stone-100">
                                    <span class="truncate" x-text="t.name" :title="t.name"></span>
                                    <button type="button"
                                            {# Focus moves to the search first: the chip goes, and focus on it would leave the editor, which closes it. #}
                                            @click.stop="$refs.autocompleter.focus(); removeItem({ ID: t.id, Name: t.name })"
                                            class="remove-target shrink-0 rounded px-1 leading-none text-stone-400 hover:bg-stone-600 hover:text-red-300 focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                                            :aria-label="'Remove ' + t.name + ' from slot'">&times;</button>
                                  </li>
                                </template>
                              </ul>
                              <p x-show="!tags.length" class="text-xs text-stone-400">
                                Pick tags for this slot. Two or more make it a collection, which you can name.
                              </p>
                            </div>
                            {# A collection's name, saved as it is typed; blank shows its tags again. Below the search, so #}
                            {# it appearing as the second tag goes in does not push the search field down mid-typing. #}
                            <div x-show="tags.length > 1" data-slot-name class="flex flex-col gap-1.5 border-t border-stone-700 pt-3">
                              <label for="quick-tag-slot-name" class="font-mono text-xs uppercase tracking-wide text-stone-400">Name</label>
                              <input id="quick-tag-slot-name"
                                     type="text"
                                     maxlength="40"
                                     autocomplete="off"
                                     {# Follows the saved name (settings loading late, a name dropped with the slot's tags), but not #}
                                     {# while typed in: the saved name is trimmed, and writing it back would eat a trailing space. #}
                                     x-effect="const saved = $store.lightbox.slotNames[$store.lightbox.activeTab]?.[idx] ?? ''; if (document.activeElement !== $el) $el.value = saved"
                                     {# Saved once an IME has committed, not with each candidate it shows. #}
                                     @input="!$event.isComposing && $store.lightbox.setSlotName(idx, $event.target.value)"
                                     @compositionend="$store.lightbox.setSlotName(idx, $event.target.value)"
                                     :disabled="!$store.lightbox._quickTagsReady"
                                     :placeholder="$store.lightbox.slotTitle(tags)"
                                     aria-describedby="quick-tag-slot-name-hint"
                                     class="w-full min-w-0 px-3 py-2 bg-stone-900 border border-stone-500 rounded-md text-sm text-white placeholder-stone-400 disabled:opacity-50 focus:outline-hidden focus:ring-2 focus:ring-stone-400 focus:border-transparent">
                              <p id="quick-tag-slot-name-hint" class="text-xs text-stone-400">Shown on the slot instead of its tags.</p>
                            </div>
                            {# Moving without dragging: pick the slot or panel it goes to. A filled slot trades places. #}
                            <div x-show="tags.length" data-slot-move class="flex flex-col gap-2 border-t border-stone-700 pt-3">
                              <span class="font-mono text-xs tracking-wide text-stone-400" aria-hidden="true">MOVE TO</span>
                              <div class="flex items-start gap-3">
                                <div role="group" aria-label="Move to slot" class="grid grid-cols-3 gap-1 shrink-0">
                                  <template x-for="pos in [0, 1, 2, 3, 4, 5, 6, 7, 8]" :key="pos">
                                    <button type="button"
                                            x-data="{ get target() { return $store.lightbox.numpadIndex(pos) } }"
                                            :data-slot-move-to="target"
                                            @click="$store.lightbox.moveEditingSlot({ slot: target })"
                                            :disabled="target === idx"
                                            class="w-7 h-7 rounded font-mono text-xs focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                                            :class="target === idx
                                                ? 'bg-amber-500 text-stone-950 cursor-default'
                                                : ($store.lightbox.getActiveTabSlots()[target]
                                                    ? 'bg-stone-700 text-stone-200 hover:bg-amber-900/40 hover:text-amber-200'
                                                    : 'border border-dashed border-stone-600 text-stone-400 hover:border-amber-600 hover:text-amber-200')"
                                            :aria-label="target === idx ? 'Slot ' + (target + 1) + ', this slot'
                                                : ($store.lightbox.getActiveTabSlots()[target] ? 'Swap with slot ' + (target + 1) : 'Move to slot ' + (target + 1))"
                                            x-text="target + 1"></button>
                                  </template>
                                </div>
                                <div role="group" aria-label="Move to panel" class="flex flex-wrap gap-1">
                                  <template x-for="(tab, tIdx) in $store.lightbox.tabLabels.slice(0, 4)" :key="tIdx">
                                    <button type="button"
                                            x-show="tIdx !== $store.lightbox.activeTab"
                                            :data-slot-move-panel="tIdx"
                                            @click="$store.lightbox.moveEditingSlot({ panel: tIdx })"
                                            class="min-h-7 max-w-32 truncate px-2 rounded border border-stone-600 font-mono text-xs text-stone-300 hover:border-amber-600 hover:text-amber-200 focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                                            :aria-label="'Move to ' + $store.lightbox.panelName(tIdx)
                                                + ($store.lightbox.panelNames[tIdx] ? ' (' + tab.name + ')' : '') + ', slot ' + ($store.lightbox.panelDropIndex(tIdx) + 1)
                                                + ($store.lightbox.quickSlots[tIdx][$store.lightbox.panelDropIndex(tIdx)] ? ' (swap)' : '')"
                                            :title="$store.lightbox.panelName(tIdx)"
                                            x-text="$store.lightbox.panelName(tIdx)"></button>
                                  </template>
                                </div>
                              </div>
                            </div>
                          </div>
                      </div>
                    </template>
                  </div>
                </template>
            </div>
        </div>
    </div>

    <!-- Info Panel (slides in from right) -->
    <div
        x-show="$store.lightbox.editPanelOpen"
        x-transition:enter="transition ease-out duration-300"
        x-transition:enter-start="opacity-0 translate-x-full"
        x-transition:enter-end="opacity-100 translate-x-0"
        x-transition:leave="transition ease-in duration-200"
        x-transition:leave-start="opacity-100 translate-x-0"
        x-transition:leave-end="opacity-0 translate-x-full"
        data-edit-panel
        :aria-busy="$store.lightbox.detailsBusy() ? 'true' : 'false'"
        class="fixed md:absolute inset-0 md:inset-auto md:top-0 md:right-0 md:bottom-0 bg-stone-900 md:bg-stone-900/95 md:backdrop-blur-sm text-white overflow-y-auto z-30"
        :class="$store.lightbox.quickTagPanelOpen ? 'md:w-[320px]' : 'md:w-[400px]'"
        @click.stop
    >
        <!-- Panel header -->
        <div class="sticky top-0 bg-stone-900 md:bg-stone-900/95 border-b border-stone-700 p-4 flex items-center justify-between z-10">
            <h2 class="text-lg font-semibold">Info</h2>
            <button
                @click="$store.lightbox.closeEditPanel()"
                class="p-1.5 hover:bg-white/10 rounded-full transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50"
                aria-label="Close info panel"
            >
                <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
                </svg>
            </button>
        </div>

        <!-- Panel content -->
        <div class="p-4">
            <!-- Loading state -->
            <template x-if="$store.lightbox.detailsLoading && !$store.lightbox.displayDetails()">
                <div class="flex items-center justify-center py-12">
                    <svg class="w-8 h-8 animate-spin text-white/50" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" aria-hidden="true">
                        <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                        <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
                    </svg>
                </div>
            </template>

            <!-- Failed state: with nothing paintable for this image, the panel says so rather
                 than rendering an empty shell (and never another image's values). -->
            <template x-if="$store.lightbox.detailsFailed()">
                <div class="py-8 text-center space-y-3">
                    <p class="text-amber-300 text-sm">Could not load this image's details.</p>
                    <button
                        type="button"
                        @click="$store.lightbox.retryDetails()"
                        class="px-3 py-1.5 rounded bg-stone-800 hover:bg-stone-700 text-stone-200 text-sm focus:outline-hidden focus:ring-2 focus:ring-stone-400"
                    >Retry</button>
                </div>
            </template>

            <!-- Info content -->
            <template x-if="$store.lightbox.displayDetails()">
                <div class="space-y-5 relative">
                    <!-- Loading overlay when fetching new resource details -->
                    <div
                        x-show="$store.lightbox.detailsLoading"
                        x-transition:enter="transition ease-out duration-100"
                        x-transition:enter-start="opacity-0"
                        x-transition:enter-end="opacity-100"
                        x-transition:leave="transition ease-in duration-75"
                        x-transition:leave-start="opacity-100"
                        x-transition:leave-end="opacity-0"
                        class="absolute inset-0 bg-stone-900/50 flex items-center justify-center z-10 rounded"
                    >
                        <svg class="w-6 h-6 animate-spin text-white/70" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" aria-hidden="true">
                            <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                            <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
                        </svg>
                    </div>

                    <!-- Name field (inline editable) -->
                    <div>
                        <label for="lightbox-edit-name" class="block text-sm font-medium font-mono text-stone-300 mb-1.5">Name</label>
                        <input
                            type="text"
                            id="lightbox-edit-name"
                            x-effect="$store.lightbox.syncNameInput($el)"
                            @focus="$store.lightbox.beginNameEdit($event.target.value)"
                            @input="$store.lightbox.markNameDraftDirty()"
                            @blur="$store.lightbox.updateName($event.target.value); $store.lightbox.syncNameInput($event.target)"
                            {# .stop: blurring hands focus to the body, where the window Enter #}
                            {# handler would toggle fullscreen. Escape cancels the edit before #}
                            {# reverting and blurring, so @blur never saves (including when    #}
                            {# the browser stripped CR/LF from the single-line input value).   #}
                            @keydown.enter.stop.prevent="$event.target.blur()"
                            @keydown.escape.stop="$store.lightbox.cancelNameEdit($event.target)"
                            :aria-describedby="$store.lightbox.writeError('name') ? 'lightbox-edit-name-error' : null"
                            class="w-full px-3 py-2 bg-stone-800 border border-stone-700 rounded-md text-white placeholder-stone-500 focus:outline-hidden focus:ring-2 focus:ring-stone-400 focus:border-transparent"
                            placeholder="Resource name"
                        >
                        {# Not a live region: the store already announced the failure. #}
                        <p id="lightbox-edit-name-error" data-write-error="name" x-show="$store.lightbox.writeError('name')" x-cloak
                           class="mt-1.5 text-sm text-red-400" x-text="$store.lightbox.writeError('name')"></p>
                    </div>

                    <!-- Description field (inline editable) -->
                    <div>
                        <label for="lightbox-edit-description" class="block text-sm font-medium font-mono text-stone-300 mb-1.5">Description</label>
                        <textarea
                            id="lightbox-edit-description"
                            :value="$store.lightbox.displayDetails()?.Description || ''"
                            @blur="$store.lightbox.updateDescription($event.target.value)"
                            @keydown.escape.stop="$event.target.value = $store.lightbox.displayDetails()?.Description || ''; $event.target.blur()"
                            rows="4"
                            :aria-describedby="$store.lightbox.writeError('description') ? 'lightbox-edit-description-error' : null"
                            class="w-full px-3 py-2 bg-stone-800 border border-stone-700 rounded-md text-white font-sans placeholder-stone-500 focus:outline-hidden focus:ring-2 focus:ring-stone-400 focus:border-transparent resize-y"
                            placeholder="Add a description..."
                        ></textarea>
                        <p id="lightbox-edit-description-error" data-write-error="description" x-show="$store.lightbox.writeError('description')" x-cloak
                           class="mt-1.5 text-sm text-red-400" x-text="$store.lightbox.writeError('description')"></p>
                    </div>

                    <!-- Details section -->
                    <section aria-labelledby="lightbox-info-details-heading" class="border-t border-stone-700 pt-4">
                        <h3 id="lightbox-info-details-heading" class="text-sm font-medium font-mono text-stone-300 mb-2">Details</h3>
                        <dl class="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1.5 text-sm">
                            <dt x-show="$store.lightbox.displayDetails()?.FileSize" class="text-stone-400">Size</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.FileSize" class="text-stone-100 tabular-nums" x-text="$store.lightbox.formatBytes($store.lightbox.displayDetails()?.FileSize)"></dd>

                            <dt x-show="$store.lightbox.displayDetails()?.Width && $store.lightbox.displayDetails()?.Height" class="text-stone-400">Dimensions</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.Width && $store.lightbox.displayDetails()?.Height" class="text-stone-100 tabular-nums">
                                <span x-text="$store.lightbox.displayDetails()?.Width"></span>
                                &times;
                                <span x-text="$store.lightbox.displayDetails()?.Height"></span>
                            </dd>

                            <dt x-show="$store.lightbox.displayDetails()?.ContentType" class="text-stone-400">Type</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.ContentType" class="text-stone-100 font-mono wrap-anywhere" x-text="$store.lightbox.displayDetails()?.ContentType"></dd>

                            <dt x-show="$store.lightbox.displayDetails()?.CreatedAt" class="text-stone-400">Created</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.CreatedAt" class="text-stone-100" x-text="$store.lightbox.formatDateTime($store.lightbox.displayDetails()?.CreatedAt)"></dd>

                            <dt x-show="$store.lightbox.displayDetails()?.UpdatedAt" class="text-stone-400">Updated</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.UpdatedAt" class="text-stone-100" x-text="$store.lightbox.formatDateTime($store.lightbox.displayDetails()?.UpdatedAt)"></dd>

                            <dt x-show="$store.lightbox.displayDetails()?.Owner" class="text-stone-400">Owner</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.Owner">
                                <a
                                    :href="'/group?id=' + ($store.lightbox.displayDetails()?.Owner?.ID || '')"
                                    class="text-amber-400 hover:text-amber-300"
                                    x-text="$store.lightbox.displayDetails()?.Owner?.Name"
                                ></a>
                            </dd>

                            <dt x-show="$store.lightbox.displayDetails()?.resourceCategory" class="text-stone-400">Category</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.resourceCategory">
                                <a
                                    :href="'/resourceCategory?id=' + ($store.lightbox.displayDetails()?.resourceCategory?.ID || '')"
                                    class="text-amber-400 hover:text-amber-300"
                                    x-text="$store.lightbox.displayDetails()?.resourceCategory?.Name"
                                ></a>
                            </dd>

                            <dt x-show="$store.lightbox.displayDetails()?.series" class="text-stone-400">Series</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.series">
                                <a
                                    :href="'/series?id=' + ($store.lightbox.displayDetails()?.series?.ID || '')"
                                    class="text-amber-400 hover:text-amber-300"
                                    x-text="$store.lightbox.displayDetails()?.series?.Name"
                                ></a>
                            </dd>
                        </dl>

                        <!-- Relationship counts (see full resource page for details) -->
                        <div
                            class="mt-3 flex flex-wrap gap-2 text-xs"
                            x-show="($store.lightbox.displayDetails()?.Tags?.length || 0) + ($store.lightbox.displayDetails()?.Groups?.length || 0) + ($store.lightbox.displayDetails()?.Notes?.length || 0) > 0"
                        >
                            <span
                                x-show="$store.lightbox.displayDetails()?.Tags?.length"
                                class="inline-flex items-center gap-1 bg-stone-800 border border-stone-700 rounded px-2 py-0.5"
                            >
                                <span class="text-stone-400">Tags</span>
                                <span class="text-stone-100 tabular-nums" x-text="$store.lightbox.displayDetails()?.Tags?.length || 0"></span>
                            </span>
                            <span
                                x-show="$store.lightbox.displayDetails()?.Groups?.length"
                                class="inline-flex items-center gap-1 bg-stone-800 border border-stone-700 rounded px-2 py-0.5"
                            >
                                <span class="text-stone-400">Groups</span>
                                <span class="text-stone-100 tabular-nums" x-text="$store.lightbox.displayDetails()?.Groups?.length || 0"></span>
                            </span>
                            <span
                                x-show="$store.lightbox.displayDetails()?.Notes?.length"
                                class="inline-flex items-center gap-1 bg-stone-800 border border-stone-700 rounded px-2 py-0.5"
                            >
                                <span class="text-stone-400">Notes</span>
                                <span class="text-stone-100 tabular-nums" x-text="$store.lightbox.displayDetails()?.Notes?.length || 0"></span>
                            </span>
                        </div>

                        {% comment %}KAN-6: Unescaped CustomSidebar HTML is by design. Mahresources is a personal
                        information management application designed to run on private/internal networks
                        with no authentication layer. All users are trusted, and CustomSidebar is an
                        intentional extension point for admin-authored HTML templates.{% endcomment %}
                        {# CustomLightbox wins when set, otherwise CustomSidebar renders, so a category that never opts in keeps the panel it had. Both arrive already expanded: processShortcodesForJSON runs them server-side before this response is serialized, which is why x-html on the raw field is not shortcode text. #}
                        {# The category's global CSS (shared CustomCSS plus CustomLightboxCSS and the other companions), already shortcode-expanded by processShortcodesForJSON. The panel always carries its own copy, since a page copy can be replaced away; see categoryCSSToInject. #}
                        <template x-if="$store.lightbox.categoryCSSToInject()">
                            <style data-mr-lightbox-css x-text="$store.lightbox.categoryCSSToInject()"></style>
                        </template>
                        <template x-if="$store.lightbox.displayDetails()?.resourceCategory?.CustomLightbox || $store.lightbox.displayDetails()?.resourceCategory?.CustomSidebar">
                            <div
                                data-lightbox-custom-content
                                x-data="{ entity: $store.lightbox.displayDetails() }"
                                x-html="$store.lightbox.displayDetails()?.resourceCategory?.CustomLightbox || $store.lightbox.displayDetails()?.resourceCategory?.CustomSidebar"
                                class="mt-3 text-sm text-stone-300 font-sans"
                            ></div>
                        </template>
                    </section>

                    <!-- Technical section (collapsible) -->
                    <details class="border-t border-stone-700 pt-4 group">
                        <summary class="cursor-pointer list-none flex items-center gap-2 text-sm font-medium font-mono text-stone-300 hover:text-stone-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-400 rounded">
                            <svg class="w-4 h-4 transition-transform group-open:rotate-90" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7"></path>
                            </svg>
                            <span>Technical</span>
                        </summary>
                        <dl class="mt-3 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1.5 text-xs font-mono">
                            <dt x-show="$store.lightbox.displayDetails()?.ID" class="text-stone-400">ID</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.ID" class="text-stone-100 wrap-anywhere" x-text="$store.lightbox.displayDetails()?.ID"></dd>

                            <dt x-show="$store.lightbox.displayDetails()?.guid" class="text-stone-400">GUID</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.guid" class="text-stone-100 wrap-anywhere" x-text="$store.lightbox.displayDetails()?.guid"></dd>

                            <dt x-show="$store.lightbox.displayDetails()?.Hash" class="text-stone-400" x-text="$store.lightbox.displayDetails()?.HashType || 'Hash'"></dt>
                            <dd x-show="$store.lightbox.displayDetails()?.Hash" class="text-stone-100 wrap-anywhere" x-text="$store.lightbox.displayDetails()?.Hash"></dd>

                            <dt x-show="$store.lightbox.displayDetails()?.OriginalName" class="text-stone-400">Original</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.OriginalName" class="text-stone-100 wrap-anywhere" x-text="$store.lightbox.displayDetails()?.OriginalName"></dd>

                            <dt x-show="$store.lightbox.displayDetails()?.OriginalLocation" class="text-stone-400">Imported from</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.OriginalLocation" class="text-stone-100 wrap-anywhere" x-text="$store.lightbox.displayDetails()?.OriginalLocation"></dd>

                            <dt x-show="$store.lightbox.displayDetails()?.Location" class="text-stone-400">Location</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.Location" class="text-stone-100 wrap-anywhere" x-text="$store.lightbox.displayDetails()?.Location"></dd>

                            <dt x-show="$store.lightbox.displayDetails()?.StorageLocation" class="text-stone-400">Storage</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.StorageLocation" class="text-stone-100 wrap-anywhere" x-text="$store.lightbox.displayDetails()?.StorageLocation"></dd>

                            <dt x-show="$store.lightbox.displayDetails()?.imageHash?.DHash" class="text-stone-400">dHash</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.imageHash?.DHash" class="text-stone-100 wrap-anywhere" x-text="$store.lightbox.displayDetails()?.imageHash?.DHash"></dd>

                            <dt x-show="$store.lightbox.displayDetails()?.imageHash?.AHash" class="text-stone-400">aHash</dt>
                            <dd x-show="$store.lightbox.displayDetails()?.imageHash?.AHash" class="text-stone-100 wrap-anywhere" x-text="$store.lightbox.displayDetails()?.imageHash?.AHash"></dd>
                        </dl>
                    </details>

                    <!-- Link to full details page -->
                    <div class="pt-4 border-t border-stone-700">
                        <a
                            :href="'/resource?id=' + $store.lightbox.getCurrentItem()?.id"
                            class="inline-flex items-center gap-2 text-amber-400 hover:text-amber-300 text-sm"
                        >
                            <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M10 6H6a2 2 0 00-2 2v10a2 2 0 002 2h10a2 2 0 002-2v-4M14 4h6m0 0v6m0-6L10 14"></path>
                            </svg>
                            View full resource details
                        </a>
                    </div>
                </div>
            </template>
        </div>
    </div>

    <!-- Crop overlay (above the side panels and toolbar; reuses the imageCropper component) -->
    <template x-if="$store.lightbox.cropOpen">
        <div
            data-crop-overlay
            class="absolute inset-0 z-40 flex items-center justify-center bg-black/80 p-4"
            role="dialog"
            aria-modal="true"
            aria-labelledby="lightbox-crop-title"
            aria-describedby="lightbox-crop-help"
            x-trap.inert="$store.lightbox.cropOpen"
            @click.stop
            @touchstart.stop
            @touchmove.stop
            @touchend.stop
            @keydown.escape.stop.prevent="$store.lightbox.closeCrop()"
        >
            <div
                class="bg-stone-900 text-white rounded-lg shadow-xl border border-stone-700 w-full max-w-4xl max-h-[90vh] overflow-auto"
                x-data="imageCropper({
                    resourceId: $store.lightbox.getCurrentItem()?.id,
                    imageUrl: $store.lightbox.cropSourceUrl(),
                    initialWidth: $store.lightbox.getCurrentItem()?.width || 0,
                    initialHeight: $store.lightbox.getCurrentItem()?.height || 0,
                    onSuccess: (croppedId) => $store.lightbox.onCropSuccess(croppedId),
                    onNewResource: () => $store.lightbox.onCropSavedAsNewResource()
                })"
            >
                <header class="px-4 py-3 border-b border-stone-700 flex items-center justify-between sticky top-0 bg-stone-900 z-10">
                    <h2 id="lightbox-crop-title" class="text-lg font-semibold">Crop image</h2>
                    <button
                        type="button"
                        class="p-1.5 hover:bg-white/10 rounded-full transition-colors focus:outline-hidden focus:ring-2 focus:ring-white/50"
                        aria-label="Close crop dialog"
                        @click="$store.lightbox.closeCrop()"
                    >
                        <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
                        </svg>
                    </button>
                </header>

                <div class="px-4 py-3">
                    <div class="flex flex-col lg:flex-row gap-4">
                        <div class="flex-1 min-w-0 flex flex-col items-center">
                            <div
                                class="relative inline-block bg-stone-800 border border-stone-700 select-none"
                                x-ref="stage"
                                @pointerdown.prevent="onPointerDown($event)"
                                @pointermove="onPointerMove($event)"
                                @pointerup="onPointerUp($event)"
                                @pointercancel="onPointerUp($event)"
                            >
                                <img
                                    x-ref="image"
                                    :src="imageUrl"
                                    @load="onImageLoad()"
                                    @error="onImageError()"
                                    alt="Image being cropped"
                                    class="block max-w-full max-h-[60vh] pointer-events-none"
                                    draggable="false"
                                >
                                <div
                                    class="absolute pointer-events-none"
                                    x-show="hasSelection() && !decodeFailed"
                                    :style="selectionStyle()"
                                    aria-hidden="true"
                                ></div>
                            </div>
                            <p id="lightbox-crop-help" class="text-xs text-stone-400 mt-2 text-center" x-show="!decodeFailed">Type exact pixel values below, or drag on the image, to select the crop area.</p>
                            <div
                                x-show="decodeFailed"
                                data-testid="lightbox-crop-decode-failed-banner"
                                role="status"
                                aria-live="polite"
                                class="mt-3 p-3 w-full bg-amber-900/30 border border-amber-700 rounded text-amber-100 text-sm"
                            >
                                This image could not be decoded in the browser; cropping is unavailable. Formats like SVG, ICO, AVIF, and HEIC need to be re-uploaded as PNG or JPEG before they can be cropped.
                            </div>
                        </div>

                        <div class="w-full lg:w-64 space-y-3">
                            <fieldset class="border border-stone-700 rounded-md px-3 py-2">
                                <legend class="text-xs font-medium text-stone-300 px-1">Save as</legend>
                                <div class="space-y-1 mt-1">
                                    <label class="flex items-start gap-2 text-sm text-stone-200">
                                        <input type="radio" value="version" x-model="saveMode"
                                            name="lightbox-crop-save-mode"
                                            data-testid="lightbox-crop-save-mode-version"
                                            class="mt-1 bg-stone-800 border-stone-600 text-amber-600 focus:ring-amber-500">
                                        <span>New version <span class="block text-xs text-stone-400">Replaces this resource's image.</span></span>
                                    </label>
                                    <label class="flex items-start gap-2 text-sm text-stone-200">
                                        <input type="radio" value="resource" x-model="saveMode"
                                            name="lightbox-crop-save-mode"
                                            data-testid="lightbox-crop-save-mode-resource"
                                            class="mt-1 bg-stone-800 border-stone-600 text-amber-600 focus:ring-amber-500">
                                        <span>New resource <span class="block text-xs text-stone-400">Keeps this one as it is.</span></span>
                                    </label>
                                </div>
                            </fieldset>

                            <div>
                                <label for="lightbox-crop-aspect" class="block text-xs font-medium text-stone-300 mb-1">Aspect ratio</label>
                                <select
                                    id="lightbox-crop-aspect"
                                    x-model="aspect"
                                    @change="applyAspect()"
                                    class="w-full rounded-md bg-stone-800 border-stone-700 text-white text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500 focus:border-amber-500"
                                >
                                    <option value="free">Free</option>
                                    <option value="1:1">1 : 1 (Square)</option>
                                    <option value="16:9">16 : 9</option>
                                    <option value="4:3">4 : 3</option>
                                    <option value="original">Original</option>
                                </select>
                            </div>

                            <fieldset class="border border-stone-700 rounded-md px-3 py-2">
                                <legend class="text-xs font-medium text-stone-300 px-1">Crop rectangle (image pixels)</legend>
                                <div class="grid grid-cols-2 gap-2 mt-1">
                                    <div>
                                        <label for="lightbox-crop-x" class="block text-xs text-stone-400">X</label>
                                        <input id="lightbox-crop-x" type="number" min="0" step="1"
                                            x-model.number="rect.x" @input="clampRect()"
                                            class="w-full rounded-md bg-stone-800 border-stone-700 text-white text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500 focus:border-amber-500"
                                            aria-describedby="lightbox-crop-x-hint">
                                        <span id="lightbox-crop-x-hint" class="sr-only">Pixels from the left edge of the image</span>
                                    </div>
                                    <div>
                                        <label for="lightbox-crop-y" class="block text-xs text-stone-400">Y</label>
                                        <input id="lightbox-crop-y" type="number" min="0" step="1"
                                            x-model.number="rect.y" @input="clampRect()"
                                            class="w-full rounded-md bg-stone-800 border-stone-700 text-white text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500 focus:border-amber-500"
                                            aria-describedby="lightbox-crop-y-hint">
                                        <span id="lightbox-crop-y-hint" class="sr-only">Pixels from the top edge of the image</span>
                                    </div>
                                    <div>
                                        <label for="lightbox-crop-w" class="block text-xs text-stone-400">Width</label>
                                        <input id="lightbox-crop-w" type="number" min="1" step="1"
                                            x-model.number="rect.width" @input="clampRect('w')"
                                            class="w-full rounded-md bg-stone-800 border-stone-700 text-white text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500 focus:border-amber-500">
                                    </div>
                                    <div>
                                        <label for="lightbox-crop-h" class="block text-xs text-stone-400">Height</label>
                                        <input id="lightbox-crop-h" type="number" min="1" step="1"
                                            x-model.number="rect.height" @input="clampRect('h')"
                                            class="w-full rounded-md bg-stone-800 border-stone-700 text-white text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500 focus:border-amber-500">
                                    </div>
                                </div>
                            </fieldset>

                            <div>
                                <label for="lightbox-crop-comment" class="block text-xs font-medium text-stone-300 mb-1">Comment (optional)</label>
                                <input id="lightbox-crop-comment" type="text" x-model="comment"
                                    class="w-full rounded-md bg-stone-800 border-stone-700 text-white text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500 focus:border-amber-500"
                                    placeholder="e.g. Headshot crop">
                            </div>

                            <p class="text-sm text-stone-200" aria-live="polite">
                                Output: <span x-text="hasSelection() ? (rect.width + ' × ' + rect.height) : '—'"></span>
                            </p>

                            <div role="alert" aria-live="assertive" class="text-sm text-red-400" x-show="errorMessage" x-text="errorMessage"></div>

                            {# The announcement lives in its own always-mounted region, not on the banner below: #}
                            {# a live region that is display:none until the moment its text is set is not         #}
                            {# reliably announced. The store stays silent for this outcome so it is said once.    #}
                            <span class="sr-only" role="status" x-text="successMessage"></span>

                            {# New-resource mode leaves the overlay open, so the outcome has to be visible here. #}
                            <div
                                x-show="successMessage"
                                data-testid="lightbox-crop-new-resource-banner"
                                class="p-3 bg-green-900/30 border border-green-700 rounded text-green-100 text-sm"
                            >
                                <span x-text="successMessage"></span>
                                <a
                                    x-show="newResourceId"
                                    :href="newResourceUrl()"
                                    data-testid="lightbox-crop-new-resource-link"
                                    class="block mt-1 underline font-medium"
                                >Open the new resource</a>
                            </div>
                        </div>
                    </div>
                </div>

                <footer class="px-4 py-3 border-t border-stone-700 flex items-center justify-end gap-2 bg-stone-900 sticky bottom-0">
                    <button
                        type="button"
                        @click="$store.lightbox.closeCrop()"
                        class="inline-flex justify-center py-2 px-4 border border-stone-600 bg-stone-800 text-sm font-medium font-mono rounded-md text-stone-200 hover:bg-stone-700 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-offset-stone-900 focus:ring-stone-400"
                    >Cancel</button>
                    <button
                        type="button"
                        @click="submit()"
                        :disabled="decodeFailed || !hasSelection() || isSubmitting"
                        data-testid="lightbox-crop-submit-button"
                        class="inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 disabled:bg-stone-600 disabled:cursor-not-allowed focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-offset-stone-900 focus:ring-amber-600"
                    >
                        <span x-show="!isSubmitting" x-text="submitLabel()">Crop</span>
                        <span x-show="isSubmitting">Cropping…</span>
                    </button>
                </footer>
            </div>
        </div>
    </template>

    <!-- Page loading indicator -->
    <div
        x-show="$store.lightbox.pageLoading"
        x-transition
        class="absolute bottom-20 left-1/2 -translate-x-1/2 px-4 py-2 bg-white/10 backdrop-blur rounded text-white text-sm z-20"
        :class="{
            'lg:-translate-x-[calc(50%+200px)]': $store.lightbox.editPanelOpen && !$store.lightbox.quickTagPanelOpen,
            'lg:translate-x-[calc(-50%+200px)]': !$store.lightbox.editPanelOpen && $store.lightbox.quickTagPanelOpen
        }"
    >
        Loading more items...
    </div>

    <!-- Zoom preset popover (top layer, no clipping) -->
    <div id="zoom-preset-popover" popover></div>
    </div></template>
</div>
