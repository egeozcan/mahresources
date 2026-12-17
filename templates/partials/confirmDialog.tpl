{# The app's one destructive-confirmation dialog. Driven entirely by the          #}
{# `confirmDialog` store (src/components/confirmDialog.js), which every           #}
{# destructive site reaches through `$store.confirmDialog.ask()` or the           #}
{# `askToConfirm()` helper — there is no per-site markup.                         #}
{#                                                                                 #}
{# role="alertdialog", not "dialog": a confirm interrupts to demand a decision     #}
{# about a consequence, and alertdialog is what tells a screen reader to announce  #}
{# the description immediately rather than waiting to be explored.                 #}
<div x-data x-cloak>
    <template x-if="$store.confirmDialog.isOpen">
        {# No @click.self on the backdrop, deliberately. A stray click dismissing a    #}
        {# destructive confirm is precisely the accident window.confirm cannot have,   #}
        {# and re-earning that property is the point of replacing it. Escape cancels,  #}
        {# and cancelling means the action does not happen.                            #}
        {# `confirm-dialog-overlay` carries the z-index, not a `z-50` utility. Being    #}
        {# the last sibling in `.overlays` orders this dialog only against siblings at  #}
        {# the *same* z-index, and two of them are higher: the plugin action / mass     #}
        {# edit overlay (60) and the raised entity picker (70). A confirm raised from   #}
        {# inside one of those painted underneath it — invisible, while `_applyInert`   #}
        {# froze the modal that covered it, so the reader saw a dead page. It is not    #}
        {# even reported as occluded by a hit test, because an inert element is skipped #}
        {# in hit testing, which is why the e2e that clicks this dialog kept passing.   #}
        {# Capture Escape before any underlying overlay's window shortcuts. #}
        <div class="confirm-dialog-overlay fixed inset-0 flex items-center justify-center bg-black/50 p-4"
             @keydown.escape.window.capture="$event.preventDefault(); $event.stopImmediatePropagation(); $store.confirmDialog.cancel()">
            {# x-init rather than a directive on the template: the subtree only exists  #}
            {# while open, so this is the moment the dialog has a root to make the rest #}
            {# of the page inert around. x-trap.inert would not do it — it sets         #}
            {# aria-hidden on siblings, which hides the page from assistive tech but    #}
            {# leaves it clickable and focusable.                                       #}
            {#                                                                          #}
            {# No x-trap: it arms 15ms after mounting and never cancels that timer, so  #}
            {# a confirm answered sooner left a trap on the removed dialog that ate     #}
            {# every Tab on the page. _mount keeps focus in with containFocus instead,  #}
            {# and the store owns the focus return.                                     #}
            <div x-init="$store.confirmDialog._mount($el)"
                 class="relative flex flex-col max-h-full bg-white rounded-xl shadow-2xl w-full max-w-md overflow-hidden ring-1 ring-black/5"
                 role="alertdialog"
                 aria-modal="true"
                 aria-labelledby="confirm-dialog-title"
                 aria-describedby="confirm-dialog-message">
                {# max-h-full of the overlay's padded box: a long user-authored name (a relation type, a group) scrolls inside #}
                {# this block while the buttons below stay in view. wrap-anywhere lets an unbroken token break. #}
                {# data-confirm-scroll: _mount makes this a labelled, focusable region only while it overflows, so a keyboard reader can scroll the whole message; a short message adds no tab stop. #}
                <div data-confirm-scroll class="px-5 pt-5 pb-3 min-h-0 overflow-y-auto wrap-anywhere focus:outline-hidden focus:-outline-offset-2 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-stone-600">
                    <h2 id="confirm-dialog-title" class="text-lg font-medium font-mono text-stone-900"
                        x-text="$store.confirmDialog.title"></h2>
                    <p id="confirm-dialog-message" class="mt-2 text-sm text-stone-700"
                       x-text="$store.confirmDialog.message"></p>
                </div>
                {# Cancel first in the DOM and carrying autofocus, so the destructive    #}
                {# button is never the default target: a reader who confirms by reflex   #}
                {# on Enter must not destroy anything.                                   #}
                {# What the optional extra button reported (store.runExtra), spoken politely. #}
                <p role="status" class="px-5 text-sm text-stone-700" :class="$store.confirmDialog.extraNote && 'pb-2'" x-text="$store.confirmDialog.extraNote"></p>
                <div class="flex shrink-0 justify-end gap-2 px-5 py-4 bg-stone-50 border-t border-stone-100">
                    <button type="button"
                            autofocus
                            @click="$store.confirmDialog.cancel()"
                            class="inline-flex justify-center py-2 px-4 border border-stone-300 shadow-sm text-sm font-medium font-mono rounded-md text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-stone-500"
                            x-text="$store.confirmDialog.cancelLabel"></button>
                    <template x-if="$store.confirmDialog.extraLabel">
                        <button type="button"
                                @click="$store.confirmDialog.runExtra()"
                                class="inline-flex justify-center py-2 px-4 border border-stone-300 shadow-sm text-sm font-medium font-mono rounded-md text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-stone-500"
                                x-text="$store.confirmDialog.extraLabel"></button>
                    </template>
                    {# Red only for what destroys or stops something; an ordinary confirmation gets the accent. #}
                    <button type="button"
                            @click="$store.confirmDialog.accept()"
                            class="inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white focus:outline-hidden focus:ring-2 focus:ring-offset-2"
                            :class="$store.confirmDialog.destructive ? 'bg-red-700 hover:bg-red-800 focus:ring-red-600' : 'bg-amber-700 hover:bg-amber-800 focus:ring-amber-600'"
                            x-text="$store.confirmDialog.confirmLabel"></button>
                </div>
            </div>
        </div>
    </template>
</div>
