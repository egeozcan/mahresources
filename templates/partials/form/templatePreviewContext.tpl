{# The entity every slot preview renders against. tpEntityType, tpCarrierId, tpGeneratePath come from the enclosing with; tpCarrierId is null on the create form. #}
<div class="py-3 space-y-2" data-template-preview-context
     x-data="templatePreviewContext({ entityType: '{{ tpEntityType }}', generatePath: '{{ tpGeneratePath }}', categoryId: {{ tpCarrierId|default:"null" }} })">
    <div class="flex flex-wrap items-start gap-3">
        {# The shared single-entity field: keyboard navigation, the live region and Browse come with it. Standalone, so it submits nothing with the category form. #}
        <div class="w-64" data-tp-entity-field>
            {% include "/partials/form/autocompleter.tpl" with profile='single' entity=tpEntityType standalone=true max=1 id="tp-entity-"|add:tpEntityType title='Preview against' placeholder="Search "|add:tpEntityType|add:"…" describedBy="tp-entity-hint-"|add:tpEntityType parameters='scopeParameters()' onChange='onEntityChange' %}
        </div>
        {# mt-9 lines the button up with the search input, below its label; the chip below the input would otherwise pull it down. #}
        <button type="button" @click="refreshAll()"
                class="mt-9 inline-flex items-center px-2 py-1 text-xs font-mono font-medium text-stone-700 bg-white border border-stone-300 rounded hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 cursor-pointer">
            Refresh all previews
        </button>
    </div>
    <p id="tp-entity-hint-{{ tpEntityType }}" class="text-sm text-stone-600">
        {% if tpOnHistory %}Each changed template renders against this {{ tpEntityType }} as each side had it (list header and footer: this category), in a sandbox without interactive widgets.{% else %}Each preview renders against this {{ tpEntityType }} (list header and footer: this category), in a sandbox without interactive widgets.{% endif %}
    </p>
    {# WS6 finding 29: when the category has no members, the preview borrows an entity from outside it. Say so: the sample does not carry this category's meta. #}
    <p x-show="usingUnscopedSample" class="text-sm text-amber-900 font-mono px-2 py-1 bg-amber-50">
        This category has no entities yet, so the previews use one from elsewhere. It does not carry this category's metadata.
    </p>
</div>
