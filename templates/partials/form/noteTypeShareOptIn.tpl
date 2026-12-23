{# The note type editor's opt-in to templated public share pages, at the top of the Share page group. #}
<div class="mb-3">
    <label class="flex items-start gap-2 text-sm cursor-pointer">
        {# Hidden companion: a full-form submit always sends this field (unchecked -> "false", checked -> "false"+"true", schema takes the last), so an omitted field means a partial update the handler preserves rather than clearing this opt-in. #}
        <input type="hidden" name="ApplyTemplatesToShares" value="false">
        <input type="checkbox" name="ApplyTemplatesToShares" value="true" {% if noteType.ApplyTemplatesToShares %}checked{% endif %} class="mt-1 h-4 w-4 text-amber-700 border-stone-300 rounded focus:ring-amber-600">
        <span>
            <span class="font-medium text-stone-700">Apply templates to public share pages</span>
            <span class="block text-xs text-stone-600">When a note of this type is shared via a public <code class="bg-stone-100 text-stone-700 px-1 rounded">/s/&lt;token&gt;</code> link, render its Share Header (or Custom Header while that is empty), its Share Footer and its Custom CSS on that page. Runs in a restricted mode fit for an anonymous surface: no <code class="bg-stone-100 text-stone-700 px-1 rounded">[mrql]</code> queries, no plugin shortcodes, and read-only <code class="bg-stone-100 text-stone-700 px-1 rounded">[meta]</code>. Off by default, so existing shares never change appearance without this choice.</span>
        </span>
    </label>
</div>
