{% if versions %}
{# Compare takes two versions of any type, or three to six images; the rules are #}
{# in versionCompareSelection.js, with the compare page's own image test. #}
<details class="detail-collapsible mb-6" data-resource-versions
         x-data="versionCompareSelection({ resourceId: {{ resourceId }}, versionNumbers: [{% for v in versions %}{{ v.VersionNumber }}{% if not forloop.last %},{% endif %}{% endfor %}], imageVersionNumbers: {{ imageVersionNumbers|json }} })" {% if versions|length > 1 %}open{% endif %}>
    <summary>Versions ({{ versions|length }})</summary>
    <div class="detail-panel-body">
        {% for version in versions %}
        <div data-resource-version="{{ version.ID }}" class="p-4 {% if version.ID == currentVersionId %}bg-amber-50{% endif %}">
            <div class="flex items-center justify-between">
                <div class="flex items-center space-x-3">
                    {# The viewer's own rule (isViewerType in mediaKind.js): image/*, video/*, audio/*, application/ogg. #}
                    {% if version.ContentType|slice:":6" == "image/" or version.ContentType|slice:":6" == "video/" or version.ContentType|slice:":6" == "audio/" or version.ContentType == "application/ogg" %}
                    <button type="button" class="shrink-0 rounded focus:outline-hidden focus:ring-2 focus:ring-amber-600"
                            aria-label="View version {{ version.VersionNumber }}"
                            @click="$store.lightbox.openResourceAtVersion({{ resourceId }}, {{ version.ID }}, '{{ version.ContentType|escapejs }}', {{ version.Width }}, {{ version.Height }})">
                        {% if version.ContentType|slice:":6" == "image/" %}
                        <img src="{% if version.ID %}/v1/resource/version/preview?versionId={{ version.ID }}{% else %}/v1/resource/preview?id={{ resourceId }}{% endif %}&height=64&v={{ version.Hash }}"
                             alt="" loading="lazy" decoding="async" class="h-16 w-16 object-contain rounded">
                        {% elif version.ContentType|slice:":6" == "audio/" or version.ContentType == "application/ogg" %}
                        <svg aria-hidden="true" class="h-16 w-16 p-3 text-stone-500" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                            <path d="M9 18V5l12-2v13" stroke-width="2"/><circle cx="6" cy="18" r="3" stroke-width="2"/><circle cx="18" cy="16" r="3" stroke-width="2"/>
                        </svg>
                        {% else %}
                        <svg aria-hidden="true" class="h-16 w-16 p-3 text-stone-500" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                            <rect x="3" y="3" width="18" height="18" rx="2" stroke-width="2"/><path d="M7 3v18M17 3v18M3 8h4M3 16h4M17 8h4M17 16h4" stroke-width="2"/>
                        </svg>
                        {% endif %}
                    </button>
                    {% endif %}
                    <template x-if="compareMode">
                        {# Bound, not merely written to: opening Compare on a resource with #}
                        {# exactly two versions preselects both, and without this the boxes #}
                        {# rendered empty over a selection that was already made — so the #}
                        {# first click cleared one instead of adding it. #}
                        <input type="checkbox"
                            :value="{{ version.VersionNumber }}"
                            :checked="isTicked({{ version.VersionNumber }})"
                            @change="toggle({{ version.VersionNumber }})"
                            :disabled="!canTick({{ version.VersionNumber }})"
                            :aria-describedby="canTick({{ version.VersionNumber }}) ? null : 'version-compare-reason-{{ resourceId }}'"
                            :aria-label="'Select version {{ version.VersionNumber }} for comparison'"
                            class="rounded">
                    </template>
                    <span class="font-medium font-mono">
                        v{{ version.VersionNumber }}
                        {% if version.ID == currentVersionId %}
                        <span class="ml-1 px-2 py-0.5 text-xs bg-amber-100 text-amber-800 rounded">current</span>
                        {% endif %}
                    </span>
                    <span class="text-stone-500 text-sm font-mono">{{ version.CreatedAt|date:"Jan 02, 2006" }}</span>
                    <span class="text-stone-500 text-sm font-mono">{{ version.FileSize|humanReadableSize }}</span>
                </div>
                <div class="flex items-center space-x-2">
                    <a href="/v1/resource/version/file?versionId={{ version.ID }}"
                       class="px-3 py-1 text-sm text-amber-700 hover:text-amber-900">
                        Download
                    </a>
                    {# Any stored version can be forked, the current one too. A virtual v1 (ID 0) has no row to fork from. #}
                    {% if version.ID %}
                    <form action="/v1/resource/version/fork" method="post" class="inline">
                        <input type="hidden" name="resourceId" value="{{ resourceId }}">
                        <input type="hidden" name="versionId" value="{{ version.ID }}">
                        <button type="submit" class="px-3 py-1 text-sm font-mono text-amber-700 hover:text-amber-800"
                                aria-label="Fork version {{ version.VersionNumber }} into a new resource">
                            Fork
                        </button>
                    </form>
                    {% endif %}
                    {% if version.ID != currentVersionId %}
                    <form action="/v1/resource/version/restore" method="post" class="inline">
                        <input type="hidden" name="resourceId" value="{{ resourceId }}">
                        <input type="hidden" name="versionId" value="{{ version.ID }}">
                        <button type="submit" class="px-3 py-1 text-sm font-mono text-amber-700 hover:text-amber-800">
                            Restore
                        </button>
                    </form>
                    {# Finding 140: every row asked "Delete this version?", so    #}
                    {# nothing in the dialog said which of them it applied to.    #}
                    {# The comment is optional, hence the two shapes.             #}
                    <form action="/v1/resource/version/delete?resourceId={{ resourceId }}&versionId={{ version.ID }}" method="post" class="inline"
                          x-data="confirmAction({ message: 'Delete version {{ version.VersionNumber }} ({% if version.Comment %}{{ version.Comment|escapejs }}, {% endif %}{{ version.FileSize|humanReadableSize }})?' })" x-bind="events">
                        <button type="submit" class="px-3 py-1 text-sm font-mono text-red-700 hover:text-red-800">
                            Delete
                        </button>
                    </form>
                    {% endif %}
                </div>
            </div>
            {% if version.Comment %}
            <p class="mt-1 text-sm text-stone-600 italic">"{{ version.Comment }}"</p>
            {% endif %}
        </div>
        {% endfor %}

        <div class="p-4 bg-stone-50">
            <div class="flex flex-wrap items-center gap-y-2 gap-x-4 justify-between">
                <div class="flex items-center gap-2">
                    <button @click="toggleMode()"
                            class="px-3 py-1 text-sm border rounded hover:bg-stone-100"
                            :class="{ 'bg-amber-100 border-amber-300': compareMode }">
                        <span x-text="compareMode ? 'Cancel Compare' : 'Compare'"></span>
                    </button>

                    {# Sorted by version number, so the direction is the one the rows above #}
                    {# read in. Built from click order, ticking the newer version first #}
                    {# rendered every addition as a removal with nothing to say so. Number #}
                    {# order is not always upload order — a merge renumbers the versions it #}
                    {# transfers — which is why the compare page labels the current version #}
                    {# rather than calling either side "newer". #}
                    <template x-if="compareMode && valid()">
                        <a :href="href()"
                           class="px-3 py-1 text-sm bg-amber-700 text-white rounded hover:bg-amber-800 whitespace-nowrap">
                            Compare Selected
                        </a>
                    </template>
                    <p id="version-compare-reason-{{ resourceId }}" data-testid="version-compare-reason"
                       class="text-sm text-stone-700" x-show="reason()" x-text="reason()" role="status"></p>
                </div>

                <form action="/v1/resource/versions?resourceId={{ resourceId }}" method="post" enctype="multipart/form-data"
                      class="flex flex-wrap items-center gap-2">
                    <input type="file" name="file" required class="text-sm" aria-label="Upload file for new version">
                    <input type="text" name="comment" placeholder="Comment (optional)"
                           class="px-2 py-1 text-sm border rounded" aria-label="Version comment">
                    <button type="submit" class="px-3 py-1 text-sm bg-amber-700 text-white rounded hover:bg-amber-800 whitespace-nowrap">
                        Upload New Version
                    </button>
                </form>
            </div>
        </div>
    </div>
</details>
{% endif %}
