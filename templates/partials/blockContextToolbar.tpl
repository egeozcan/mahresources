{# The block toolbar's controls (docs/plans/2026-12-17-note-editing-ux.md, section 1, "The block toolbar"): the current text block's formatting buttons or the current heading's level radiogroup. Included twice by blockEditor.tpl, on the block's card and in the mode bar while docked; only one of them is ever rendered. Scope: the blockEditor component. #}
<template x-if="toolbarKind() === 'text'">
    {% include "/partials/form/markdownToolbar.tpl" with toolbarVariant="block" %}
</template>
<template x-if="toolbarKind() === 'heading'">
    <div role="radiogroup" :aria-label="'Heading level, block ' + toolbarBlockNumber()" data-note-context-toolbar data-block-toolbar="heading"
         @keydown="levelToolbarKeydown($event)" @focusin="toolbarFocusin($event)"
         class="flex flex-nowrap items-center gap-0.5 h-full">
        <template x-for="n in [1, 2, 3, 4, 5, 6]" :key="n">
            <button type="button" role="radio"
                    @mousedown.prevent
                    @click="setToolbarHeadingLevel(n)"
                    :aria-checked="(toolbarHeadingLevel() === n).toString()"
                    :aria-label="'H' + n + ', heading level ' + n"
                    :tabindex="toolbarHeadingLevel() === n ? 0 : -1"
                    :data-level="n"
                    class="h-6 min-w-6 px-1.5 text-xs font-mono text-stone-700 rounded-sm hover:bg-stone-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-amber-600 aria-checked:bg-amber-100 aria-checked:font-bold aria-checked:shadow-[inset_0_0_0_1px_#d97706]"
                    x-text="'H' + n"></button>
        </template>
    </div>
</template>
