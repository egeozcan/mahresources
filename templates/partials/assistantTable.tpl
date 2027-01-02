{# A table of `{{ of }}`, which has columns and rows. #}
<div x-data="assistantTable({{ of }})" class="overflow-x-auto" tabindex="0" role="group" :aria-label="{{ of }}.title || {{ of }}.label || 'Table'">
    <table class="assistant-table">
        <caption x-show="{{ of }}.title" x-text="{{ of }}.title"></caption>
        <thead><tr><template x-for="(column, c) in {{ of }}.columns" :key="c">
            <th scope="col" :aria-sort="order(c)"><button type="button" @click="sort(c)" title="Sort by this column"><span x-text="column"></span><span aria-hidden="true" x-text="{ ascending: ' ↑', descending: ' ↓' }[order(c)] || ''"></span></button></th>
        </template></tr></thead>
        <tbody>
            <template x-for="(row, r) in sorted" :key="r">
                <tr><template x-for="(cell, c) in row" :key="c"><td x-text="cell ?? ''" :class="typeof cell === 'number' ? 'text-right tabular-nums' : ''"></td></template></tr>
            </template>
        </tbody>
    </table>
</div>
