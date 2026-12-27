{# Concrete schema conflict callout rendered on Group, Resource, and Note detail and edit pages #}
{% if entitySchemaConflict %}
<section
    role="region"
    aria-labelledby="entity-schema-conflict-heading"
    data-testid="entity-schema-conflict-banner"
    class="mb-4 border border-amber-200 border-l-4 border-l-amber-500 rounded-r-md bg-amber-50 p-4"
>
    <div class="flex flex-wrap items-center justify-between gap-2">
        <h2 id="entity-schema-conflict-heading" class="text-sm font-semibold text-amber-950">Concrete schema conflict</h2>
        {% if conflictEditUrl && canWriteSchemaEntities %}
        <a
            href="{{ conflictEditUrl }}"
            class="text-xs font-medium text-amber-900 underline decoration-amber-400 hover:decoration-amber-900 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600"
        >Edit metadata to resolve</a>
        {% endif %}
    </div>
    <p class="mt-1 text-xs text-amber-900">This record's metadata does not match the concrete rules on its current schema. Update the fields below or change its category to resolve the conflict.</p>
    {% if entitySchemaConflict.Violations %}
    <ul class="mt-2 space-y-1 text-xs text-amber-950 list-disc pl-5">
        {% for v in entitySchemaConflict.Violations %}
        <li class="break-words">{% if v.Path %}<code class="font-mono bg-amber-100 px-1 rounded">{{ v.Path }}</code>: {% endif %}{{ v.Message }}</li>
        {% endfor %}
    </ul>
    {% endif %}
</section>
{% endif %}
