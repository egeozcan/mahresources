{# What the shown chat can read, and the domains decided for it. #}
<div class="border-b border-stone-200 px-3 py-2">
    <h3 id="assistant-title" class="truncate text-sm font-medium text-stone-900" x-text="chat ? chat.title : 'New chat'" data-testid="assistant-title"></h3>
    <details x-show="chat && (chat.access.length || chat.domains.length)" class="mt-1 text-sm" data-testid="assistant-access-list">
        <summary id="assistant-access-title" class="cursor-pointer text-xs text-stone-700 focus:outline-hidden focus:ring-2 focus:ring-amber-700" x-text="'It can read ' + (chat && chat.access.length === 1 ? '1 thing you added' : (chat ? chat.access.length : 0) + ' things you added')"></summary>
        <div class="mt-1 max-h-48 overflow-y-auto">
            <ul>
                <template x-for="item in (chat ? chat.access : [])" :key="item.accessId">
                    <li class="flex items-center gap-2 py-0.5">
                        <span class="min-w-0 flex-1 truncate">
                            <span class="text-xs text-stone-600" x-text="item.type === 'tag' ? 'Everything tagged' : kindOf(item)"></span>
                            <template x-if="!item.gone"><a :href="pageOf(item)" class="text-amber-800 underline" x-text="item.name"></a></template>
                            <template x-if="item.gone"><span class="text-stone-600" x-text="item.name + ' (deleted, or not yours to see any more)'"></span></template>
                            <span x-show="item.related" class="text-xs text-stone-600">with relations and references</span>
                        </span>
                        <button type="button" class="assistant-button" @click="removeAccess(item)" :aria-label="'Remove ' + item.name + ' from the chat'">Remove</button>
                    </li>
                </template>
                <template x-for="rule in (chat ? chat.domains : [])" :key="rule.domain">
                    <li class="flex items-center gap-2 py-0.5">
                        <span class="min-w-0 flex-1 truncate"><span class="text-xs text-stone-600" x-text="rule.allowed ? 'Links allowed to' : 'Links denied to'"></span> <span class="font-mono text-xs" x-text="rule.domain"></span></span>
                        <button type="button" class="assistant-button" @click="forgetDomain(rule)" :aria-label="'Ask again about links to ' + rule.domain">Ask again</button>
                    </li>
                </template>
            </ul>
            <p class="mt-1 text-xs text-stone-600">What you remove is not read again. What was read before stays in this chat.</p>
        </div>
    </details>
</div>
