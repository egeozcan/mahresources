{# Formatting buttons for a markdownEditor scope. mousedown.prevent keeps focus (and the selection) in the editor. #}
{# Shown (disabled) while CodeMirror loads, so its arrival does not move the page; hidden only if loading failed. #}
{# with toolbar_label= [has_preview=] -- the field's title, so the toolbar is named after the field it formats. #}
{% if toolbarVariant == "block" %}<div role="toolbar" :aria-label="'Text formatting, block ' + toolbarBlockNumber()" data-note-context-toolbar data-block-toolbar="text"
     @keydown="toolbarKeydown($event)" @focusin="toolbarFocusin($event)"
     class="flex flex-nowrap items-center gap-0.5 h-full">
    <button type="button" @mousedown.prevent @click="formatCurrent('bold')" aria-label="Bold" title="Bold (Ctrl/Cmd+B)"
            :aria-disabled="toolbarReady() ? null : 'true'" :tabindex="toolbarTabindex(0)"
            class="h-6 min-w-6 px-1.5 text-xs font-mono font-bold text-stone-700 rounded-sm hover:bg-stone-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-amber-600 aria-disabled:opacity-50">B</button>
    <button type="button" @mousedown.prevent @click="formatCurrent('italic')" aria-label="Italic" title="Italic (Ctrl/Cmd+I)"
            :aria-disabled="toolbarReady() ? null : 'true'" :tabindex="toolbarTabindex(1)"
            class="h-6 min-w-6 px-1.5 text-xs font-mono italic text-stone-700 rounded-sm hover:bg-stone-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-amber-600 aria-disabled:opacity-50">I</button>
    <button type="button" @mousedown.prevent @click="formatCurrent('link')" aria-label="Link" title="Link (Ctrl/Cmd+Shift+K)"
            :aria-disabled="toolbarReady() ? null : 'true'" :tabindex="toolbarTabindex(2)"
            class="h-6 min-w-6 px-1.5 text-xs font-mono text-stone-700 rounded-sm hover:bg-stone-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-amber-600 aria-disabled:opacity-50">Link</button>
    <button type="button" @mousedown.prevent @click="formatCurrent('heading')" aria-label="Heading" title="Heading"
            :aria-disabled="toolbarReady() ? null : 'true'" :tabindex="toolbarTabindex(3)"
            class="h-6 min-w-6 px-1.5 text-xs font-mono text-stone-700 rounded-sm hover:bg-stone-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-amber-600 aria-disabled:opacity-50">H</button>
    <button type="button" @mousedown.prevent @click="formatCurrent('bulletList')" aria-label="Bulleted list" title="Bulleted list"
            :aria-disabled="toolbarReady() ? null : 'true'" :tabindex="toolbarTabindex(4)"
            class="h-6 min-w-6 px-1.5 text-xs font-mono text-stone-700 rounded-sm hover:bg-stone-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-amber-600 aria-disabled:opacity-50">&bull; List</button>
    <button type="button" @mousedown.prevent @click="formatCurrent('numberedList')" aria-label="Numbered list" title="Numbered list"
            :aria-disabled="toolbarReady() ? null : 'true'" :tabindex="toolbarTabindex(5)"
            class="h-6 min-w-6 px-1.5 text-xs font-mono text-stone-700 rounded-sm hover:bg-stone-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-amber-600 aria-disabled:opacity-50">1. List</button>
    <button type="button" @mousedown.prevent @click="formatCurrent('inlineCode')" aria-label="Code" title="Code"
            :aria-disabled="toolbarReady() ? null : 'true'" :tabindex="toolbarTabindex(6)"
            class="h-6 min-w-6 px-1.5 text-xs font-mono text-stone-700 rounded-sm hover:bg-stone-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-amber-600 aria-disabled:opacity-50">&lt;/&gt;</button>
</div>{% else %}<div role="toolbar" aria-label="{{ toolbar_label }} formatting" x-show="!failed"
     class="flex flex-wrap items-center gap-1 mb-1" data-markdown-toolbar>
    <button type="button" :disabled="!ready || previewing" @mousedown.prevent @click="bold()" aria-label="Bold" title="Bold (Ctrl/Cmd+B)"
            class="px-2 py-1 text-xs font-mono font-bold text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-amber-600 disabled:opacity-50">B</button>
    <button type="button" :disabled="!ready || previewing" @mousedown.prevent @click="italic()" aria-label="Italic" title="Italic (Ctrl/Cmd+I)"
            class="px-2 py-1 text-xs font-mono italic text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-amber-600 disabled:opacity-50">I</button>
    <button type="button" :disabled="!ready || previewing" @mousedown.prevent @click="link()" aria-label="Link" title="Link (Ctrl/Cmd+Shift+K)"
            class="px-2 py-1 text-xs font-mono text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-amber-600 disabled:opacity-50">Link</button>
    <button type="button" :disabled="!ready || previewing" @mousedown.prevent @click="heading()" aria-label="Heading" title="Heading"
            class="px-2 py-1 text-xs font-mono text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-amber-600 disabled:opacity-50">H</button>
    <button type="button" :disabled="!ready || previewing" @mousedown.prevent @click="bulletList()" aria-label="Bulleted list" title="Bulleted list"
            class="px-2 py-1 text-xs font-mono text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-amber-600 disabled:opacity-50">&bull; List</button>
    <button type="button" :disabled="!ready || previewing" @mousedown.prevent @click="numberedList()" aria-label="Numbered list" title="Numbered list"
            class="px-2 py-1 text-xs font-mono text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-amber-600 disabled:opacity-50">1. List</button>
    <button type="button" :disabled="!ready || previewing" @mousedown.prevent @click="inlineCode()" aria-label="Code" title="Code"
            class="px-2 py-1 text-xs font-mono text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-amber-600 disabled:opacity-50">&lt;/&gt;</button>
    {% if has_preview %}
    <div role="group" aria-label="View" class="ml-auto flex items-center gap-1">
        <button type="button" :disabled="!canPreview" @click="showWrite()" :aria-pressed="previewing ? 'false' : 'true'"
                class="px-2 py-1 text-xs font-mono text-stone-700 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-amber-600 disabled:opacity-50 aria-pressed:bg-amber-100 aria-pressed:border-amber-600">Write</button>
        <button type="button" :disabled="!canPreview" @click="showPreview()" :aria-pressed="previewing ? 'true' : 'false'"
                class="px-2 py-1 text-xs font-mono text-stone-700 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-amber-600 disabled:opacity-50 aria-pressed:bg-amber-100 aria-pressed:border-amber-600">Preview</button>
    </div>
    {% endif %}
</div>{% endif %}
