{# Built-in Statistics body for displayGroup.tpl. Expects `group`, `groupStats`, and `sc`. #}
<dl class="grid grid-cols-2 lg:grid-cols-4 gap-3" data-testid="group-statistics-grid">
    <div class="bg-stone-50 border border-stone-200 rounded-lg px-4 py-3">
        <dt class="text-xs font-mono text-stone-600 uppercase tracking-wide">Resources</dt>
        <dd class="mt-1">
            <div class="text-xl font-semibold text-stone-900 tabular-nums leading-tight">
                {% if groupStats.OwnResourcesCount > 0 %}
                <a href="/resources?ownerId={{ group.ID }}" class="text-stone-900 hover:text-amber-800 underline decoration-stone-300 hover:decoration-amber-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 rounded">{{ groupStats.OwnResourcesCount }}</a>
                {% else %}
                <span>0</span>
                {% endif %}
                <span class="text-xs font-normal text-stone-600 ml-1">direct</span>
            </div>
            {% if groupStats.TreeSubgroupsCount > 0 %}
            <div class="text-xs text-stone-600 mt-1 tabular-nums">
                In tree:
                {% if groupStats.TreeResourcesCount > 0 %}
                <a href="/resources?ownerId={{ group.ID }}&amp;includeSubgroups=true" class="font-medium text-amber-800 hover:text-amber-900 underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 rounded">{{ groupStats.TreeResourcesCount }}</a>
                {% else %}
                <span class="font-medium text-stone-800">0</span>
                {% endif %}
            </div>
            {% endif %}
        </dd>
    </div>

    <div class="bg-stone-50 border border-stone-200 rounded-lg px-4 py-3">
        <dt class="text-xs font-mono text-stone-600 uppercase tracking-wide">Storage</dt>
        <dd class="mt-1">
            <div class="text-xl font-semibold text-stone-900 tabular-nums leading-tight" title="Logical total size of current resource files ({{ groupStats.OwnResourcesSize }} bytes)">
                {{ groupStats.OwnResourcesSize|humanReadableSize }}<span class="sr-only"> ({{ groupStats.OwnResourcesSize }} bytes, logical total of current files)</span>
                <span class="text-xs font-normal text-stone-600 ml-1">direct</span>
            </div>
            {% if groupStats.TreeSubgroupsCount > 0 %}
            <div class="text-xs text-stone-600 mt-1 tabular-nums" title="Logical total size of current resource files in tree ({{ groupStats.TreeResourcesSize }} bytes)">
                In tree: <span class="font-medium text-stone-800">{{ groupStats.TreeResourcesSize|humanReadableSize }}</span><span class="sr-only"> ({{ groupStats.TreeResourcesSize }} bytes, logical total of current files)</span>
            </div>
            {% endif %}
        </dd>
    </div>

    <div class="bg-stone-50 border border-stone-200 rounded-lg px-4 py-3">
        <dt class="text-xs font-mono text-stone-600 uppercase tracking-wide">Subgroups</dt>
        <dd class="mt-1">
            <div class="text-xl font-semibold text-stone-900 tabular-nums leading-tight">
                {% if groupStats.OwnSubgroupsCount > 0 %}
                <a href="/groups?ownerId={{ group.ID }}" class="text-stone-900 hover:text-amber-800 underline decoration-stone-300 hover:decoration-amber-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 rounded">{{ groupStats.OwnSubgroupsCount }}</a>
                {% else %}
                <span>0</span>
                {% endif %}
                <span class="text-xs font-normal text-stone-600 ml-1">direct</span>
            </div>
            {% if groupStats.TreeSubgroupsCount > 0 %}
            <div class="text-xs text-stone-600 mt-1 tabular-nums">
                <a href="/group/tree?containing={{ group.ID }}" class="font-medium text-amber-800 hover:text-amber-900 underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 rounded">{{ groupStats.TreeSubgroupsCount }} in tree</a>
                <span aria-hidden="true"> · </span><span>depth {{ groupStats.TreeMaxDepth }}</span>
            </div>
            {% else %}
            <div class="text-xs text-stone-600 mt-1">Leaf group</div>
            {% endif %}
        </dd>
    </div>

    <div class="bg-stone-50 border border-stone-200 rounded-lg px-4 py-3">
        <dt class="text-xs font-mono text-stone-600 uppercase tracking-wide">Notes</dt>
        <dd class="mt-1">
            <div class="text-xl font-semibold text-stone-900 tabular-nums leading-tight">
                {% if groupStats.OwnNotesCount > 0 %}
                <a href="/notes?ownerId={{ group.ID }}" class="text-stone-900 hover:text-amber-800 underline decoration-stone-300 hover:decoration-amber-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 rounded">{{ groupStats.OwnNotesCount }}</a>
                {% else %}
                <span>0</span>
                {% endif %}
                <span class="text-xs font-normal text-stone-600 ml-1">direct</span>
            </div>
            {% if groupStats.TreeSubgroupsCount > 0 %}
            <div class="text-xs text-stone-600 mt-1 tabular-nums">
                In tree: <span class="font-medium text-stone-800">{{ groupStats.TreeNotesCount }}</span>
            </div>
            {% endif %}
        </dd>
    </div>
</dl>

{% if groupStats.HasAssociations %}
<dl class="flex flex-wrap gap-x-5 gap-y-2 border-t border-stone-200 mt-3 pt-3 text-xs text-stone-600" data-testid="group-statistics-associations">
    {% if groupStats.RelatedResourcesCount > 0 %}
    <div class="flex items-center gap-1.5">
        <dt>Related resources:</dt>
        <dd class="tabular-nums font-medium"><a href="/resources?groups={{ group.ID }}" class="text-amber-800 hover:text-amber-900 underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 rounded">{{ groupStats.RelatedResourcesCount }}</a></dd>
    </div>
    {% endif %}
    {% if groupStats.RelatedNotesCount > 0 %}
    <div class="flex items-center gap-1.5">
        <dt>Related notes:</dt>
        <dd class="tabular-nums font-medium"><a href="/notes?groups={{ group.ID }}" class="text-amber-800 hover:text-amber-900 underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 rounded">{{ groupStats.RelatedNotesCount }}</a></dd>
    </div>
    {% endif %}
    {% if groupStats.RelatedGroupsCount > 0 %}
    <div class="flex items-center gap-1.5">
        <dt>Related groups:</dt>
        <dd class="tabular-nums font-medium"><a href="/groups?groups={{ group.ID }}" class="text-amber-800 hover:text-amber-900 underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 rounded">{{ groupStats.RelatedGroupsCount }}</a></dd>
    </div>
    {% endif %}
    {% if groupStats.RelationsCount > 0 %}
    <div class="flex items-center gap-1.5">
        <dt>Relations:</dt>
        <dd class="tabular-nums font-medium">
            {% if sc.Relations.State != "off" %}
            <a href="#relations" class="text-amber-800 hover:text-amber-900 underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 rounded">{{ groupStats.RelationsCount }}</a>
            {% else %}
            <span class="text-stone-800">{{ groupStats.RelationsCount }}</span>
            {% endif %}
        </dd>
    </div>
    {% endif %}
    {% if groupStats.TagsCount > 0 %}
    <div class="flex items-center gap-1.5">
        <dt>Tags:</dt>
        <dd class="tabular-nums font-medium text-stone-800">{{ groupStats.TagsCount }}</dd>
    </div>
    {% endif %}
</dl>
{% endif %}
