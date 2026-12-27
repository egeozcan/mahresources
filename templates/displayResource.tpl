{% extends "/layouts/base.tpl" %}

{% block head %}{% custom_css resource %}{% endblock %}

{% block body %}
    {% plugin_slot "resource_detail_before" %}
    <div x-data="{ entity: {{ resource|json }} }">
        {% process_shortcodes resource.ResourceCategory.CustomHeader resource %}
    </div>

    {% with editUrl="/resource/edit?id="|add:stringId(resource.ID) %}
    {% include "/partials/entitySchemaConflictBanner.tpl" with conflictEditUrl=editUrl %}
    {% endwith %}

    {% if sc.Description %}
    {% include "/partials/description.tpl" with description=resource.Description descriptionEntity=resource customDescription=resource.ResourceCategory.CustomDetailDescription descriptionEditUrl="/v1/resource/editDescription" descriptionEditId=resource.ID %}
    {% endif %}

    {% if sc.MetaSchemaDisplay %}
    {% if resource.ResourceCategory.MetaSchema && resource.Meta %}
    <schema-editor mode="display"
        schema='{{ resource.ResourceCategory.MetaSchema }}'
        value='{{ resource.Meta|json }}'
        name="{{ resource.ResourceCategory.Name }}"
        entity-type="resource"
        entity-id="{{ resource.ID }}">
    </schema-editor>
    {% endif %}
    {% endif %}

    {% include "/partials/entitySlot.tpl" with slot=resource.ResourceCategory.CustomDetailBody slotEntity=resource slotClass="custom-detail-body mb-6" %}

    {% if sc.MetadataGrid || sc.TechnicalDetails.State != "off" %}
    <div class="detail-panel" aria-label="Resource metadata">
        <div class="detail-panel-header">
            <h2 class="detail-panel-title">Metadata</h2>
        </div>
        <div class="detail-panel-body">
            {% if sc.MetadataGrid %}
            <dl class="grid grid-cols-2 md:grid-cols-3 gap-3" x-data>
                {% if resource.Name %}
                <div class="group relative bg-stone-50 border border-stone-200 hover:border-stone-300 rounded-lg px-4 py-3">
                    <dt class="text-xs text-stone-500 font-mono">Name</dt>
                    {# data-entity-field lets an inline rename in the h1 update this #}
                    {# copy of the same field without a reload (finding 151). #}
                    <dd class="text-sm mt-0.5 wrap-anywhere"><span data-entity-field="name" data-resource-path-links="true" data-raw-name="{{ resource.Name }}" data-raw-name-json="{{ resource.Name|json }}">{{ resource.Name|resourceNamePath }}</span>
                    <button
                        type="button"
                        class="absolute top-2 right-2 opacity-0 group-hover:opacity-100 focus:opacity-100 transition-opacity text-stone-400 hover:text-stone-600 p-0.5"
                        aria-label="Copy Name"
                        @click="const el = $el.closest('dd').querySelector('[data-entity-field=name]'); updateClipboard(el?.dataset.rawNameJson ? JSON.parse(el.dataset.rawNameJson) : '{{ resource.Name|escapejs }}'); $el.textContent = '✓'; setTimeout(() => $el.textContent = '⧉', 1000)"
                    >⧉</button></dd>
                </div>
                {% endif %}
                {% if resource.OriginalName %}
                <div class="group relative bg-stone-50 border border-stone-200 hover:border-stone-300 rounded-lg px-4 py-3">
                    <dt class="text-xs text-stone-500 font-mono">Original Name</dt>
                    <dd class="text-sm mt-0.5 wrap-anywhere">{{ resource.OriginalName }}
                    <button
                        type="button"
                        class="absolute top-2 right-2 opacity-0 group-hover:opacity-100 focus:opacity-100 transition-opacity text-stone-400 hover:text-stone-600 p-0.5"
                        aria-label="Copy Original Name"
                        @click="updateClipboard('{{ resource.OriginalName|escapejs }}'); $el.textContent = '✓'; setTimeout(() => $el.textContent = '⧉', 1000)"
                    >⧉</button></dd>
                </div>
                {% endif %}
                {% if resource.Width and resource.Height %}
                <div class="group relative bg-stone-50 border border-stone-200 hover:border-stone-300 rounded-lg px-4 py-3">
                    <dt class="text-xs text-stone-500 font-mono">Dimensions</dt>
                    <dd class="text-sm mt-0.5">{{ resource.Width }} × {{ resource.Height }}
                    <button
                        type="button"
                        class="absolute top-2 right-2 opacity-0 group-hover:opacity-100 focus:opacity-100 transition-opacity text-stone-400 hover:text-stone-600 p-0.5"
                        aria-label="Copy Dimensions"
                        @click="updateClipboard('{{ resource.Width }}x{{ resource.Height }}'); $el.textContent = '✓'; setTimeout(() => $el.textContent = '⧉', 1000)"
                    >⧉</button></dd>
                </div>
                {% endif %}
                {% if sc.Timestamps %}
                <div class="group relative bg-stone-50 border border-stone-200 hover:border-stone-300 rounded-lg px-4 py-3">
                    <dt class="text-xs text-stone-500 font-mono">Created</dt>
                    <dd class="text-sm mt-0.5">{{ resource.CreatedAt|date:"Jan 02, 2006 15:04" }}
                    <button
                        type="button"
                        class="absolute top-2 right-2 opacity-0 group-hover:opacity-100 focus:opacity-100 transition-opacity text-stone-400 hover:text-stone-600 p-0.5"
                        aria-label="Copy Created"
                        @click="updateClipboard('{{ resource.CreatedAt|date:"2006-01-02T15:04:05Z07:00" }}'); $el.textContent = '✓'; setTimeout(() => $el.textContent = '⧉', 1000)"
                    >⧉</button></dd>
                </div>
                <div class="group relative bg-stone-50 border border-stone-200 hover:border-stone-300 rounded-lg px-4 py-3">
                    <dt class="text-xs text-stone-500 font-mono">Updated</dt>
                    <dd class="text-sm mt-0.5">{{ resource.UpdatedAt|date:"Jan 02, 2006 15:04" }}
                    <button
                        type="button"
                        class="absolute top-2 right-2 opacity-0 group-hover:opacity-100 focus:opacity-100 transition-opacity text-stone-400 hover:text-stone-600 p-0.5"
                        aria-label="Copy Updated"
                        @click="updateClipboard('{{ resource.UpdatedAt|date:"2006-01-02T15:04:05Z07:00" }}'); $el.textContent = '✓'; setTimeout(() => $el.textContent = '⧉', 1000)"
                    >⧉</button></dd>
                </div>
                {% endif %}
            </dl>
            {% endif %}
            {% if sc.TechnicalDetails.State != "off" %}
            <details class="detail-collapsible mt-3" {% if sc.TechnicalDetails.State == "open" %}open{% endif %}>
                <summary>Technical Details</summary>
                <div class="detail-panel-body">
                    <dl class="grid grid-cols-2 md:grid-cols-3 gap-3" x-data>
                        <div class="group relative bg-stone-50 border border-stone-200 hover:border-stone-300 rounded-lg px-4 py-3">
                            <dt class="text-xs text-stone-500 font-mono">ID</dt>
                            <dd class="text-sm mt-0.5">{{ resource.ID }}
                            <button
                                type="button"
                                class="absolute top-2 right-2 opacity-0 group-hover:opacity-100 focus:opacity-100 transition-opacity text-stone-400 hover:text-stone-600 p-0.5"
                                aria-label="Copy ID"
                                @click="updateClipboard('{{ resource.ID }}'); $el.textContent = '✓'; setTimeout(() => $el.textContent = '⧉', 1000)"
                            >⧉</button></dd>
                        </div>
                        {% if resource.Hash %}
                        <div class="group relative bg-stone-50 border border-stone-200 hover:border-stone-300 rounded-lg px-4 py-3">
                            <dt class="text-xs text-stone-500 font-mono">Hash{% if resource.HashType %} ({{ resource.HashType }}){% endif %}</dt>
                            <dd class="text-sm mt-0.5 wrap-anywhere font-mono">{{ resource.Hash }}
                            <button
                                type="button"
                                class="absolute top-2 right-2 opacity-0 group-hover:opacity-100 focus:opacity-100 transition-opacity text-stone-400 hover:text-stone-600 p-0.5"
                                aria-label="Copy Hash"
                                @click="updateClipboard('{{ resource.Hash|escapejs }}'); $el.textContent = '✓'; setTimeout(() => $el.textContent = '⧉', 1000)"
                            >⧉</button></dd>
                        </div>
                        {% endif %}
                        {% if resource.Location %}
                        <div class="group relative bg-stone-50 border border-stone-200 hover:border-stone-300 rounded-lg px-4 py-3">
                            <dt class="text-xs text-stone-500 font-mono">Location</dt>
                            <dd class="text-sm mt-0.5 wrap-anywhere font-mono">{{ resource.Location }}
                            <button
                                type="button"
                                class="absolute top-2 right-2 opacity-0 group-hover:opacity-100 focus:opacity-100 transition-opacity text-stone-400 hover:text-stone-600 p-0.5"
                                aria-label="Copy Location"
                                @click="updateClipboard('{{ resource.Location|escapejs }}'); $el.textContent = '✓'; setTimeout(() => $el.textContent = '⧉', 1000)"
                            >⧉</button></dd>
                        </div>
                        {% endif %}
                        {% if resource.OriginalLocation %}
                        <div class="group relative bg-stone-50 border border-stone-200 hover:border-stone-300 rounded-lg px-4 py-3">
                            <dt class="text-xs text-stone-500 font-mono">Original Location</dt>
                            <dd class="text-sm mt-0.5 wrap-anywhere font-mono">{{ resource.OriginalLocation }}
                            <button
                                type="button"
                                class="absolute top-2 right-2 opacity-0 group-hover:opacity-100 focus:opacity-100 transition-opacity text-stone-400 hover:text-stone-600 p-0.5"
                                aria-label="Copy Original Location"
                                @click="updateClipboard('{{ resource.OriginalLocation|escapejs }}'); $el.textContent = '✓'; setTimeout(() => $el.textContent = '⧉', 1000)"
                            >⧉</button></dd>
                        </div>
                        {% endif %}
                        {% if resource.StorageLocation %}
                        <div class="group relative bg-stone-50 border border-stone-200 hover:border-stone-300 rounded-lg px-4 py-3">
                            <dt class="text-xs text-stone-500 font-mono">Storage Location</dt>
                            <dd class="text-sm mt-0.5 wrap-anywhere font-mono">{{ resource.StorageLocation }}
                            <button
                                type="button"
                                class="absolute top-2 right-2 opacity-0 group-hover:opacity-100 focus:opacity-100 transition-opacity text-stone-400 hover:text-stone-600 p-0.5"
                                aria-label="Copy Storage Location"
                                @click="updateClipboard('{{ resource.StorageLocation|escapejs }}'); $el.textContent = '✓'; setTimeout(() => $el.textContent = '⧉', 1000)"
                            >⧉</button></dd>
                        </div>
                        {% endif %}
                        {% if sc.Description && resource.Description %}
                        <div class="group relative bg-stone-50 border border-stone-200 hover:border-stone-300 rounded-lg px-4 py-3 col-span-2 md:col-span-3">
                            <dt class="text-xs text-stone-500 font-mono">Description</dt>
                            <dd class="text-sm mt-0.5 font-sans">{{ resource.Description|strip_template_comments }}
                            <button
                                type="button"
                                class="absolute top-2 right-2 opacity-0 group-hover:opacity-100 focus:opacity-100 transition-opacity text-stone-400 hover:text-stone-600 p-0.5"
                                aria-label="Copy Description"
                                @click="updateClipboard('{{ resource.Description|strip_template_comments|escapejs }}'); $el.textContent = '✓'; setTimeout(() => $el.textContent = '⧉', 1000)"
                            >⧉</button></dd>
                        </div>
                        {% endif %}
                        {# BH-037: surface perceptual hashes when present. #}
                        {% if resource.ImageHash %}
                        <div class="group relative bg-stone-50 border border-stone-200 hover:border-stone-300 rounded-lg px-4 py-3 col-span-2 md:col-span-3" data-testid="perceptual-hash-row">
                            <dt class="text-xs text-stone-500 font-mono">Perceptual hash</dt>
                            <dd class="text-sm mt-0.5 font-mono wrap-anywhere">
                                {% if resource.ImageHash.DHash %}DHash: 0x{{ resource.ImageHash.DHash }}{% endif %}
                                {% if resource.ImageHash.AHash %}{% if resource.ImageHash.DHash %}<br>{% endif %}AHash: 0x{{ resource.ImageHash.AHash }}{% endif %}
                                {% if resource.ImageHash.DHashInt != nil and resource.ImageHash.GetDHash == 0 %}
                                <p class="mt-1 text-xs text-amber-700 font-sans">DHash is zero — uniform/solid-colour image. Similar-resource matches on zero DHash are not meaningful (BH-018).</p>
                                {% else %}
                                <p class="mt-1 text-xs text-stone-500 font-sans">Used by the perceptual similarity engine.</p>
                                {% endif %}
                            </dd>
                        </div>
                        {% endif %}
                    </dl>
                </div>
            </details>
            {% endif %}
        </div>
    </div>
    {% endif %}

    {# CustomRelatedEntities stands in for the two panels below, once, while either of them would show. #}
    {% if resource.ResourceCategory.CustomRelatedEntities|wordcount %}
    {% if sc.Notes || sc.Groups %}
    {% include "/partials/entitySlot.tpl" with slot=resource.ResourceCategory.CustomRelatedEntities slotEntity=resource slotClass="custom-related-entities mb-6" %}
    {% endif %}
    {% else %}
    {% if sc.Notes %}
    {% include "/partials/seeAll.tpl" with entities=resource.Notes subtitle="Notes" formAction="/notes" formID=resource.ID formParamName="resources" templateName="note" %}
    {% endif %}
    {% if sc.Groups %}
    {% include "/partials/seeAll.tpl" with entities=resource.Groups subtitle="Groups" formAction="/groups" formID=resource.ID formParamName="resources" templateName="group" %}
    {% endif %}
    {% endif %}

    {% if sc.Series %}
    {% if resource.Series %}
    <div class="detail-panel">
        <div class="detail-panel-header">
            <h2 class="detail-panel-title">Series</h2>
            <div class="detail-panel-actions">
                <a href="/series?id={{ resource.Series.ID }}" class="text-amber-700 hover:text-amber-800 text-sm">{{ resource.Series.Name }}</a>
                <form method="POST" action="/v1/resource/removeSeries?redirect={{ url|urlencode }}"
                    x-data="confirmAction({ message: 'Remove this resource from the series?' })"
                    x-bind="events">
                    <input type="hidden" name="Id" value="{{ resource.ID }}">
                    <button type="submit" class="text-sm text-red-700 hover:text-red-800">Remove from series</button>
                </form>
            </div>
        </div>
        {% if seriesSiblings %}
        <div class="detail-panel-body">
            <div class="list-container">
                {% for entity in seriesSiblings %}
                    {# tagBaseUrl: without it the chip appends to the current URL and links back to this same resource page. #}
                    {% include partial("resource") with tagBaseUrl="/resources" cardInDetailPanel=true %}
                {% endfor %}
            </div>
        </div>
        {% endif %}
    </div>
    {% endif %}
    {% endif %}

    {% if sc.SimilarResources %}
    {% if similarResources %}
        <div class="detail-panel">
            <div class="detail-panel-header">
                <h2 class="detail-panel-title">Similar Resources</h2>
            </div>
            <div class="detail-panel-body">
                <div class="list-container">
                    {% for entity in similarResources %}
                        <div>
                            {% include partial("resource") with tagBaseUrl="/resources" cardInDetailPanel=true %}
                            {% if entity.SimilarityTier == "duplicate" %}
                                <p class="mt-1 text-xs font-sans font-medium text-rose-800 bg-rose-100 rounded px-1 py-0.5 text-center" title="Perceptual distance {{ entity.SimilarityDistanceValue }} of 64">Near-certain duplicate · distance {{ entity.SimilarityDistanceValue }}</p>
                            {% elif entity.SimilarityTier == "similar" %}
                                <p class="mt-1 text-xs font-sans text-stone-700 bg-stone-100 rounded px-1 py-0.5 text-center" title="Perceptual distance {{ entity.SimilarityDistanceValue }} of 64">Similar · distance {{ entity.SimilarityDistanceValue }}</p>
                            {% endif %}
                            <a href="/resource/compare?r1={{ resource.ID }}&r2={{ entity.ID }}" class="btn btn-sm btn-outline mt-1 block text-center">Compare</a>
                        </div>
                    {% endfor %}
                </div>
            </div>
        </div>
        <form
            x-data="confirmAction({ message: 'All the similar resources will be deleted. Are you sure?' })"
            action="/v1/resources/merge"
            method="post" :action="'/v1/resources/merge?redirect=' + encodeURIComponent(window.location.pathname + window.location.search)"
            x-bind="events"
        >
            <input type="hidden" name="winner" value="{{ resource.ID }}">
            {% for entity in similarResources %}
                <input type="hidden" name="losers" value="{{ entity.ID }}">
            {% endfor %}
            <p>Merge others with this resource ({{ resource.FileSize | humanReadableSize }})?</p>
            <div class="mt-2">{% include "/partials/form/searchButton.tpl" with text="Merge Others To This" %}</div>
        </form>
    {% endif %}
    {% endif %}

    {% if sc.Versions %}
    {% include "/partials/versionPanel.tpl" with versions=versions currentVersionId=resource.CurrentVersionID resourceId=resource.ID %}
    {% endif %}
    {# CustomDetailFooter: the per-resource counterpart of the resource_detail_after plugin slot below it. Entity-bound, so [meta]/[property] resolve against this resource. #}
    <div x-data="{ entity: {{ resource|json }} }">
        {% process_shortcodes resource.ResourceCategory.CustomDetailFooter resource %}
    </div>
    {% plugin_slot "resource_detail_after" %}
{% endblock %}

{% block sidebar %}
    {% comment %}KAN-6: Unescaped CustomSidebar HTML is by design. Mahresources is a personal information
    management application designed to run on private/internal networks with no authentication
    layer. All users are trusted, and CustomSidebar is an intentional extension point for
    admin-authored HTML templates.{% endcomment %}
    <div class="sidebar-group">
        <div x-data="{ entity: {{ resource|json }} }">
            {% process_shortcodes resource.ResourceCategory.CustomSidebar resource %}
        </div>
        {% if sc.Owner %}
        {% include "/partials/ownerDisplay.tpl" with owner=resource.Owner %}
        {% endif %}
        {% if sc.FileSize %}
        <p>{{ resource.FileSize | humanReadableSize }}</p>
        {% endif %}
    </div>

    {# CustomPreview: for file types the built-in preview cannot show (PDF, 3D, audio, an embed for a link resource). It sits above the preview image rather than replacing it, so sc.PreviewImage still governs that independently. #}
    {% if resource.ResourceCategory.CustomPreview %}
    <div class="sidebar-group custom-preview" x-data="{ entity: {{ resource|json }} }">
        {% process_shortcodes resource.ResourceCategory.CustomPreview resource %}
    </div>
    {% endif %}

    {% if sc.PreviewImage %}
    {# Product decision 145. Two identical-looking images used to behave           #}
    {# differently: a thumbnail on this same page opened the lightbox, while the   #}
    {# main preview 302'd straight to the file. The preview now opens the lightbox #}
    {# like every other image, and "Open original" keeps the workflow that link    #}
    {# was the only route to — save-as, copy URL, open elsewhere.                  #}
    {#                                                                             #}
    {# openFromClick falls back to a gallery of one here: this resource is absent  #}
    {# from the page's item list by construction (GetSeriesSiblings excludes self, #}
    {# and the sidebar is not a scanned lightbox container). It also passes        #}
    {# content types the viewer does not open (not image, video or audio) straight #}
    {# through to the href, so the PDF and other branches keep their behaviour.    #}
    {# Audio opens the viewer's audio card: this page has no player of its own.    #}
    {# The bare x-data is load-bearing: Alpine only binds directives inside an     #}
    {# x-data tree, and this sidebar group never had one because the preview used  #}
    {# to be a plain <a>. Without it @click.prevent is inert and the anchor simply  #}
    {# navigates to the file — which is the old behaviour, silently restored.       #}
    <div class="sidebar-group" x-data>
        <a href="/v1/resource/view?id={{ resource.ID }}&v={{ resource.Hash }}#{{ resource.ContentType }}"
           @click.prevent="$store.lightbox.openFromClick($event, {{ resource.ID }}, '{{ resource.ContentType|escapejs }}')"
           data-lightbox-item
           data-testid="resource-main-preview"
           data-resource-id="{{ resource.ID }}"
           data-content-type="{{ resource.ContentType }}"
           data-resource-name="{{ resource.Name }}"
           data-resource-hash="{{ resource.Hash }}"
           data-resource-width="{{ resource.Width }}"
           data-resource-height="{{ resource.Height }}"
           {% if resource.Owner %}data-owner-name="{{ resource.Owner.Name }}" data-owner-id="{{ resource.Owner.ID }}"{% endif %}>
            {% process_shortcodes resource.ResourceCategory.CustomDetailPreview resource as previewMarkup %}
            {% if previewMarkup|validReplacement:"preview" %}
            {{ previewMarkup|safe }}<span class="sr-only" data-resource-preview-sr-label> Preview of {{ resource.Name }}</span>
            {% else %}
            <img height="300" src="/v1/resource/preview?id={{ resource.ID }}&height=300&v={{ resource.Hash }}" alt="Preview of {{ resource.Name }}" data-resource-preview-img fetchpriority="high" decoding="async">
            {% endif %}
        </a>
        {# py-1 lifts the hit box to 28px, clearing WCAG 2.2's 24px target minimum, #}
        {# without the px-3 that would misalign it from the image's left edge. The  #}
        {# accessible name contains the visible text, so 2.5.3 Label in Name holds. #}
        <a href="/v1/resource/view?id={{ resource.ID }}&v={{ resource.Hash }}#{{ resource.ContentType }}"
           class="inline-block py-1 text-sm text-amber-700 hover:text-amber-800"
           data-testid="resource-open-original"
           aria-label="Open original file for {{ resource.Name }}">Open original</a>
    </div>
    {# One button, and a popup for what it does. The group used to hold the controls #}
    {# themselves, plus a `@paste.window` handler that was live on the whole page —  #}
    {# an image pasted anywhere here replaced the thumbnail, silently.            #}
    {# `.capture` is load-bearing: `setupPasteListener()` shares `window` and its   #}
    {# guard 2 merges a pasted file into whichever file input is on the page —     #}
    {# the popup's own — then dispatches `change`, so a bubble-phase listener      #}
    {# would upload the same bytes twice. Reaching `window` first and stopping the #}
    {# event makes the popup the single owner of its paste. onPaste() itself       #}
    {# returns early while `isOpen` is false, so a closed popup is not involved.   #}
    <div class="sidebar-group" x-data='customThumbnail({"resourceId": {{ resource.ID }}})' @paste.window.capture="onPaste($event)">
        {% include "/partials/sideTitle.tpl" with title="Custom Thumbnail" %}
        <button type="button" @click="open($event)" data-testid="custom-thumbnail-open"
            class="inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600">
            Custom Thumbnail…
        </button>
        <template x-if="isOpen">
            <div class="plugin-action-overlay" @click.self="close()" @keydown.escape.window="isOpen && close()">
                <div class="plugin-action-modal" role="dialog" aria-modal="true"
                     aria-labelledby="custom-thumbnail-title-{{ resource.ID }}"
                     x-trap.noreturn.noscroll="isOpen">
                    <header class="plugin-action-modal-header">
                        <h3 class="plugin-action-modal-title" id="custom-thumbnail-title-{{ resource.ID }}">Custom Thumbnail</h3>
                        <button type="button" @click="close()" class="plugin-action-modal-close" aria-label="Close">&times;</button>
                    </header>
                    <p class="plugin-action-modal-desc">
                        Upload an image to replace the auto-generated thumbnail, or clear the stored
                        thumbnails so the next view regenerates them from the source file. You can also
                        paste an image while this dialog is open.
                    </p>
                    <div class="px-5 pb-4 pt-3">
                        <input type="file" x-ref="fileInput" accept="image/png,image/jpeg,image/webp,image/gif"
                               class="hidden" @change="onFileChosen" :disabled="isBusy">
                        <div class="flex flex-wrap gap-2">
                            <button type="button" @click="triggerFilePick" :disabled="isBusy"
                                data-testid="custom-thumbnail-upload"
                                class="inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600 disabled:opacity-50">
                                Upload Image
                            </button>
                            <button type="button" @click="regenerate" :disabled="isBusy"
                                data-testid="custom-thumbnail-regenerate"
                                class="inline-flex justify-center py-2 px-4 border border-stone-400 shadow-sm text-sm font-medium font-mono rounded-md text-stone-700 bg-stone-100 hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-stone-400 disabled:opacity-50">
                                Regenerate from Source
                            </button>
                        </div>
                        {# Always-mounted regions; the visible pair repeats the same text for #}
                        {# sighted readers and carries no role, so only one of each announces. #}
                        {# A live region that is display:none until its text is set is not.  #}
                        <span class="sr-only" role="status" x-text="statusMessage"></span>
                        <span class="sr-only" role="alert" x-text="errorMessage"></span>
                        <p x-show="statusMessage" x-text="statusMessage" data-testid="custom-thumbnail-status" class="text-xs text-emerald-700 mt-2"></p>
                        <p x-show="errorMessage" x-text="errorMessage" data-testid="custom-thumbnail-error" class="text-xs text-red-700 mt-2"></p>
                    </div>
                </div>
            </div>
        </template>
    </div>
    {% endif %}

    <div class="sidebar-group">
        {% if sc.Tags %}
        {% include "/partials/tagList.tpl" with tags=resource.Tags addTagUrl='/v1/resources/addTags' removeTagUrl='/v1/resources/removeTags' id=resource.ID usage='resource' %}
        {% endif %}
        {% if sc.CategoryLink %}
        {% if resource.ResourceCategory %}
            {% include "/partials/sideTitle.tpl" with title="Resource Category" %}
            <a href="/resourceCategory?id={{ resource.ResourceCategory.ID }}">{{ resource.ResourceCategory.Name }}</a>
        {% endif %}
        {% endif %}
    </div>

    {% if sc.ImageOperations %}
    {# Gated on the raster allowlist, not isImage: isImage also matches SVG, so this group offered rotate/recalculate actions the server answered with a 500 (finding 86). #}
    {% if isRasterImage %}
    {# One button, and a popup for what it does — the same shape as the Custom #}
    {# Thumbnail group above, and on the same rules (see sidebarPopup.js).     #}
    {# Crop is the one action that is not a form post: it opens the native     #}
    {# <dialog> further down, so openCrop() hands the popup over to it rather #}
    {# than stacking two aria-modal dialogs.                                   #}
    <div class="sidebar-group" x-data='imageActions({"resourceId": {{ resource.ID }}})'>
        {% include "/partials/sideTitle.tpl" with title="Image Actions" %}
        <button type="button" @click="open($event)" data-testid="image-actions-open"
            class="inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600">
            Image Actions…
        </button>
        <template x-if="isOpen">
            <div class="plugin-action-overlay" @click.self="close()" @keydown.escape.window="isOpen && close()">
                <div class="plugin-action-modal" role="dialog" aria-modal="true"
                     aria-labelledby="image-actions-title-{{ resource.ID }}"
                     x-trap.noreturn.noscroll="isOpen">
                    <header class="plugin-action-modal-header">
                        <h3 class="plugin-action-modal-title" id="image-actions-title-{{ resource.ID }}">Image Actions</h3>
                        <button type="button" @click="close()" class="plugin-action-modal-close" aria-label="Close">&times;</button>
                    </header>
                    <div class="px-5 pb-4 pt-3 space-y-1">
                        {# Each action states what it does, because the popup drops the #}
                        {# three section headings the sidebar had. Every line is from the #}
                        {# user guide, not invented here.                                  #}
                        <form action="/v1/resource/recalculateDimensions?redirect={{ url|urlencode }}" method="post">
                            <input type="hidden" name="id" value="{{ resource.ID }}">
                            <button type="submit" data-testid="image-actions-recalculate"
                                class="w-full inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600">
                                Recalculate Dimensions
                            </button>
                            <p class="text-xs text-stone-500 mt-1 mb-3">Re-reads the image file and updates the stored width and height.</p>
                        </form>
                        <form action="/v1/resources/rotate" method="post">
                            <input type="hidden" name="id" value="{{ resource.ID }}">
                            <input type="hidden" name="degrees" value="90">
                            <button type="submit" data-testid="image-actions-rotate"
                                class="w-full inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600">
                                Rotate 90&#176;
                            </button>
                            <p class="text-xs text-stone-500 mt-1 mb-3">Creates a new version with the rotated content and clears cached thumbnails.</p>
                        </form>
                        <button type="button" @click="openCrop()" id="crop-open-{{ resource.ID }}"
                            data-testid="image-actions-crop"
                            class="w-full inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600">
                            Crop&#8230;
                        </button>
                        <p class="text-xs text-stone-500 mt-1">Choose a region, then save it as a new version or as a resource of its own.</p>
                    </div>
                </div>
            </div>
        </template>
    </div>
    {% include "/partials/cropModal.tpl" with resource=resource %}
    {% endif %}
    {% endif %}

    {% if sc.ImageOperations %}
    {% if isVideo %}
    {# One button, and a popup for what it does, on the same rules as the Custom #}
    {# Thumbnail and Image Actions groups above (see sidebarPopup.js).            #}
    {# The x-data root stays put and only the UI is behind the x-if, so a trim    #}
    {# already in flight finishes even if the dialog is closed over it, and the #}
    {# times dialled in are still there when it is reopened.                     #}
    <div class="sidebar-group" x-data="videoTrimmer({ resourceId: {{ resource.ID }}, videoDuration: {{ videoDuration }} })" data-trim-section="{{ resource.ID }}">
        {% include "/partials/sideTitle.tpl" with title="Video Actions" %}
        <button type="button" @click="open($event)" data-testid="video-actions-open"
            class="inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600">
            Video Actions…
        </button>
        <template x-if="isOpen">
        <div class="plugin-action-overlay" @click.self="close()" @keydown.escape.window="isOpen && close()">
            <div class="plugin-action-modal" role="dialog" aria-modal="true"
                 aria-labelledby="video-actions-title-{{ resource.ID }}"
                 x-trap.noreturn.noscroll="isOpen">
                <header class="plugin-action-modal-header">
                    <h3 class="plugin-action-modal-title" id="video-actions-title-{{ resource.ID }}">Video Actions</h3>
                    <button type="button" @click="close()" class="plugin-action-modal-close" aria-label="Close">&times;</button>
                </header>
                <div class="px-5 pb-4 pt-3">
                <p class="text-xs text-stone-600 mb-2">Trim Video: drag the handles to select a range, or type exact times below. The result is saved as a new version.</p>

                {# The preview, and where the duration comes from when the   #}
                {# server could not probe it. `ProbeVideoDuration` needs a    #}
                {# local filesystem and a working ffprobe, so it answers 0    #}
                {# for every memory-fs deployment — every -ephemeral run,    #}
                {# the e2e harness, any demo — and the slider is gated on a  #}
                {# known duration. The element knows its own, for free, so   #}
                {# loadedmetadata adopts it and the slider appears.           #}
                <div class="mb-3">
                    <video x-ref="player" controls preload="metadata"
                           src="/v1/resource/view?id={{ resource.ID }}&v={{ resource.Hash }}"
                           class="w-full max-h-[200px] rounded-md bg-stone-900"
                           aria-label="Preview of {{ resource.Name }}"
                           @loadedmetadata="adoptMetadata($event)"
                           @timeupdate="onTimeUpdate($event)"
                           @play="previewing = true"
                           @pause="previewing = false"
                           @ended="previewing = false">
                        Your browser cannot play this video.
                    </video>
                    {# The buttons on their own row: all four controls in one flex #}
                    {# row squeezed the labels into two lines each at 480px, which #}
                    {# read as broken rather than compact.                        #}
                    <div class="mt-2 flex flex-wrap items-center gap-2">
                        {# Plays the range and stops where the trim will.     #}
                        {# The native controls above stay, so free scrubbing  #}
                        {# is still there and the video is one tab stop       #}
                        {# rather than a wall of custom controls at 480px.    #}
                        <button type="button" @click="togglePreview()" data-testid="trim-preview"
                                class="whitespace-nowrap inline-flex justify-center py-1.5 px-3 border border-stone-400 shadow-sm text-sm font-medium font-mono rounded-md text-stone-700 bg-stone-100 hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-stone-400">
                            <span x-show="!previewing">Preview Range</span>
                            <span x-show="previewing">Stop Preview</span>
                        </button>
                        {# Mark the in and out points wherever the playhead    #}
                        {# happens to be. Disabled until the duration is      #}
                        {# known, because before that the playhead is nowhere #}
                        {# and marking it would be marking 0.0.               #}
                        <button type="button" @click="markCurrentTime('start')" data-testid="trim-mark-start"
                                :disabled="!canMarkTime"
                                aria-label="Set Start to the current time"
                                class="whitespace-nowrap inline-flex justify-center py-1.5 px-3 border border-stone-400 shadow-sm text-sm font-medium font-mono rounded-md text-stone-700 bg-stone-100 hover:bg-stone-200 disabled:opacity-50 disabled:cursor-not-allowed focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-stone-400">
                            Set Start
                        </button>
                        <button type="button" @click="markCurrentTime('end')" data-testid="trim-mark-end"
                                :disabled="!canMarkTime"
                                aria-label="Set End to the current time"
                                class="whitespace-nowrap inline-flex justify-center py-1.5 px-3 border border-stone-400 shadow-sm text-sm font-medium font-mono rounded-md text-stone-700 bg-stone-100 hover:bg-stone-200 disabled:opacity-50 disabled:cursor-not-allowed focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-stone-400">
                            Set End
                        </button>
                    </div>
                </div>

        {# Dual-range slider #}
        <div class="w-[90%] mx-auto mt-3 mb-3" x-show="duration > 0">
            {# The range, as a caption of the control it describes. It used to #}
            {# sit between the button row and the slider with 6px above it and #}
            {# 38px below, and 22px of that 38px was the dead air in the h-16   #}
            {# track row below — a 12px bar centred in 64px. In here the row is #}
            {# sized to what it holds and the caption is attached to the bar it #}
            {# is talking about. The hint needs no x-show of its own: the box   #}
            {# is already gated on a known duration, and before the metadata    #}
            {# lands formatTime() would render a null End as 0.0s.             #}
            <p class="text-xs text-stone-500 text-center mb-1.5" data-testid="trim-range-hint"
               x-text="'Playing ' + formatTime(start) + ' to ' + formatTime(end)"></p>
            <div class="relative h-8 flex items-center cursor-pointer select-none"
                x-ref="sliderTrack"
                @pointerdown="onTrackPointerDown($event)"
                @pointermove="onPointerMove($event)"
                @pointerup="onPointerUp($event)"
                @pointercancel="onPointerUp($event)">
                {# Track background #}
                <div class="absolute inset-x-0 h-3 bg-stone-200 rounded-full"></div>
                {# Selected range #}
                <div class="absolute h-3 bg-amber-500 rounded-full"
                    :style="'left:' + sliderStartPct + '%; width:' + sliderRangePct + '%'"></div>
                {# Start thumb #}
                <div class="absolute w-5 h-5 bg-emerald-600 rounded-full shadow border-2 border-white -translate-x-1/2 cursor-grab active:cursor-grabbing"
                    :style="'left:' + sliderStartPct + '%'"
                    @pointerdown="onThumbPointerDown('start', $event)"
                    aria-label="Start" role="slider" :aria-valuenow="start" :aria-valuemin="0" :aria-valuemax="duration"></div>
                {# End thumb #}
                <div class="absolute w-5 h-5 bg-red-600 rounded-full shadow border-2 border-white -translate-x-1/2 cursor-grab active:cursor-grabbing"
                    :style="'left:' + sliderEndPct + '%'"
                    @pointerdown="onThumbPointerDown('end', $event)"
                    aria-label="End" role="slider" :aria-valuenow="end" :aria-valuemin="0" :aria-valuemax="duration"></div>
            </div>
            {# Time labels #}
            <div class="flex justify-between text-xs text-stone-500 mt-1">
                <span x-text="formatTime(start)"></span>
                <span x-text="formatTime(end)"></span>
            </div>
        </div>

        {# Text inputs for precise editing #}
        <div class="grid grid-cols-2 gap-2">
            <div>
                <label for="trim-start-{{ resource.ID }}" class="block text-xs font-medium text-stone-700 mb-1">Start (s)</label>
                <input id="trim-start-{{ resource.ID }}" type="text" x-model="startText"
                    @input="syncFromText('start')"
                    class="w-full rounded-md border-stone-300 text-sm"
                    placeholder="0">
            </div>
            <div>
                <label for="trim-end-{{ resource.ID }}" class="block text-xs font-medium text-stone-700 mb-1">End (s)</label>
                <input id="trim-end-{{ resource.ID }}" type="text" x-model="endText"
                    @input="syncFromText('end')"
                    class="w-full rounded-md border-stone-300 text-sm"
                    :placeholder="duration ? duration.toFixed(1) : ''">
            </div>
        </div>
        <div class="mt-2">
            <label for="trim-comment-{{ resource.ID }}" class="block text-xs font-medium text-stone-700 mb-1">Comment (optional)</label>
            <input id="trim-comment-{{ resource.ID }}" type="text" x-model="comment"
                class="w-full rounded-md border-stone-300 text-sm"
                placeholder="e.g. Cut intro">
        </div>
        <p x-show="validationError" x-text="validationError" class="text-xs text-amber-700 mt-2" role="alert"></p>
        <button type="button" @click="submit" :disabled="isSubmitting || !hasTimes()"
            class="mt-3 inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600 disabled:opacity-50">
            <span x-show="!isSubmitting">Trim Video</span>
            <span x-show="isSubmitting">Trimming…</span>
        </button>
        <p x-show="errorMessage" x-text="errorMessage" class="text-xs text-red-700 mt-2" role="alert"></p>
                </div>
            </div>
        </div>
        </template>
    </div>
    {% endif %}
    {% endif %}

    {% if sc.MetaJson %}
    <div class="sidebar-group">
        {% include "/partials/json.tpl" with jsonData=resource.Meta %}
    </div>
    {% endif %}

    <div class="sidebar-group">
        {% include "partials/pluginActionsSidebar.tpl" with entityId=resource.ID entityType="resource" %}
        {% plugin_slot "resource_detail_sidebar" %}
    </div>

    {% if resource.GUID %}
    <div class="sidebar-group">
        <button type="button" class="text-xs text-stone-600 wrap-anywhere cursor-pointer text-left bg-transparent border-0 p-0 w-full" title="Click to copy GUID" onclick="navigator.clipboard.writeText({{ resource.GUID|json }})">
            GUID: {{ resource.GUID }}
        </button>
    </div>
    {% endif %}
    {% include "/partials/entitySlot.tpl" with slot=resource.ResourceCategory.CustomSidebarFooter slotEntity=resource slotClass="sidebar-group custom-sidebar-footer" %}
{% endblock %}
