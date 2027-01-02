{# Where a create or edit form puts the fields that its category's Section Config folds away ("form"). #}
{# with layoutField= (the name of the category selector) layoutCarrier= (the category the page opens with). #}
{# The form partials mark what can be laid out: data-form-field on a field, data-form-label on each of its labels, #}
{# data-form-row on a row that holds several fields. See src/components/formLayout.js. #}
<details hidden
         class="border p-4 rounded-md bg-stone-50"
         data-testid="form-more-fields"
         data-initial-section-config="{{ layoutCarrier.SectionConfig.String }}"
         x-data="formLayout({ field: '{{ layoutField }}' })">
    <summary class="text-sm font-medium font-mono text-stone-700 cursor-pointer focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">More fields<span class="font-normal" data-form-more-names></span></summary>
    <div class="mt-4 space-y-5" data-form-more></div>
</details>
