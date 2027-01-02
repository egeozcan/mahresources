<fieldset class="sv-root"
         x-data="sectionConfigForm({{ sectionConfigValue.String|json }}, '{{ sectionConfigType }}')"
         @change="dirty = true"
         @submit.window.capture="blockSubmit($event, $el)">
    {# The section's visible name is the h2 around this partial; the legend names the group for assistive tech. #}
    <legend class="sr-only">Section Visibility</legend>

    <input type="hidden" name="SectionConfig" :value="serialized()">
    <p class="text-sm text-red-700 mb-2" role="alert" x-show="serializeError() !== ''" x-text="serializeError()"></p>
    <p class="mb-2" x-show="dirty"><button type="button" class="text-sm underline text-amber-800" @click="discardLayoutChanges()">Discard layout changes</button></p>

    {# Laid out like the detail page it controls (header, main column, sidebar, in page order), with the list card beside it. Keep the order in step with displayGroup.tpl, displayResource.tpl, displayNote.tpl and the card partials. #}
    <p class="text-sm text-stone-600 mb-2">
        A map of the {{ sectionConfigType }} page. Switch a section off to hide it for every {{ sectionConfigType }} in this {% if sectionConfigType == "note" %}note type{% elif sectionConfigType == "resource" %}resource category{% else %}category{% endif %}.
        Sections marked <span class="sv-badge">Card</span> also change list cards wherever they appear.
    </p>
    <p id="sv-card-note" class="sr-only">Also changes list cards.</p>
    <ul class="sv-legend" aria-label="Map key">
        <li><span class="sv-key sv-key--on" aria-hidden="true"></span>Shown</li>
        <li><span class="sv-key sv-key--off" aria-hidden="true"></span>Hidden</li>
        <li><span class="sv-key sv-key--slot" aria-hidden="true"></span>Your template, edited under Templates; always shown</li>
    </ul>

    <div class="sv-layout">
        <div class="sv-page" role="group" aria-label="{{ sectionConfigType|capfirst }} page">
            <div class="sv-page-nav" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i></div>

            <div class="sv-page-head">
                {% if sectionConfigType != "note" %}
                <div class="sv-crumb-row">
                    {% if sectionConfigType == "group" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="breadcrumb" svLabel="Breadcrumb" svHint="Home › owner groups › this group" %}
                    {% else %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="breadcrumb" svLabel="Breadcrumb" svHint="Home › owner groups › this resource, when it has an owner" %}
                    {% endif %}
                </div>
                {% endif %}
                <div class="sv-title" aria-hidden="true"><span class="sv-title-chip"></span><span class="sv-title-bar"></span></div>
            </div>

            <div class="sv-cols">
                {# ── Main column ── #}
                <div class="sv-col" role="group" aria-labelledby="sv-col-main">
                    <p class="sv-col-caption" id="sv-col-main">Main column</p>
                    {% include "/partials/sectionConfig/slot.tpl" with svLabel="Custom Header" %}

                    {% if sectionConfigType == "note" %}
                    <p class="sv-follows">Started and ended dates follow <em>Timestamps</em> in the sidebar.</p>
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="content" svLabel="Content" svHint="The description and the note's blocks" svCard=true svLines=true %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="groups" svLabel="Groups" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="resources" svLabel="Resources" %}
                    {% else %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="description" svLabel="Description" svCard=true svLines=true %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="metaSchemaDisplay" svLabel="Schema Display" svHint="Meta fields laid out by the meta schema" %}
                    {% endif %}

                    {% if sectionConfigType == "group" %}
                    <div class="sv-panel" role="group" aria-labelledby="sv-statistics-title" :class="{ 'sv-panel--off': config.statistics.state === 'off', 'sv-panel--open': config.statistics.state === 'open' }">
                        <div class="sv-panel-head">
                            <span class="sv-panel-title" id="sv-statistics-title">Statistics</span>
                            {% include "/partials/sectionConfig/stateSwitch.tpl" with svKey="statistics" svLabel="Statistics" %}
                        </div>
                        <p class="sv-panel-hint">Auto opens when the group has items or Custom Statistics is set.</p>
                        {% include "/partials/sectionConfig/slot.tpl" with svLabel="Custom Statistics" svSmall=true %}
                    </div>

                    <div class="sv-panel" role="group" aria-labelledby="sv-ownEntities-title" :class="{ 'sv-panel--off': config.ownEntities.state === 'off', 'sv-panel--open': config.ownEntities.state === 'open' }">
                        <div class="sv-panel-head">
                            <span class="sv-panel-title" id="sv-ownEntities-title">Own Entities</span>
                            {% include "/partials/sectionConfig/stateSwitch.tpl" with svKey="ownEntities" svLabel="Own Entities" %}
                        </div>
                        <p class="sv-panel-hint">Auto opens it when the group owns something or Custom Own Entities is set.</p>
                        {% include "/partials/sectionConfig/slot.tpl" with svLabel="Custom Own Entities" svSmall=true %}
                        <div class="sv-panel-body">
                            {% include "/partials/sectionConfig/toggle.tpl" with svKey="ownEntities.ownNotes" svLabel="Notes" svParent="ownEntities" %}
                            {% include "/partials/sectionConfig/toggle.tpl" with svKey="ownEntities.ownGroups" svLabel="Sub-groups" svParent="ownEntities" %}
                            {% include "/partials/sectionConfig/toggle.tpl" with svKey="ownEntities.ownResources" svLabel="Resources" svParent="ownEntities" %}
                        </div>
                    </div>

                    <div class="sv-panel" role="group" aria-labelledby="sv-relatedEntities-title" :class="{ 'sv-panel--off': config.relatedEntities.state === 'off', 'sv-panel--open': config.relatedEntities.state === 'open' }">
                        <div class="sv-panel-head">
                            <span class="sv-panel-title" id="sv-relatedEntities-title">Related Entities</span>
                            {% include "/partials/sectionConfig/stateSwitch.tpl" with svKey="relatedEntities" svLabel="Related Entities" %}
                        </div>
                        <p class="sv-panel-hint">Auto opens it when Own Entities would not.</p>
                        <div class="sv-panel-body">
                            {% include "/partials/sectionConfig/toggle.tpl" with svKey="relatedEntities.relatedGroups" svLabel="Groups" svParent="relatedEntities" %}
                            {% include "/partials/sectionConfig/toggle.tpl" with svKey="relatedEntities.relatedResources" svLabel="Resources" svParent="relatedEntities" %}
                            {% include "/partials/sectionConfig/toggle.tpl" with svKey="relatedEntities.relatedNotes" svLabel="Notes" svParent="relatedEntities" %}
                        </div>
                    </div>

                    <div class="sv-panel" role="group" aria-labelledby="sv-relations-title" :class="{ 'sv-panel--off': config.relations.state === 'off', 'sv-panel--open': config.relations.state === 'open' }">
                        <div class="sv-panel-head">
                            <span class="sv-panel-title" id="sv-relations-title">Relations</span>
                            {% include "/partials/sectionConfig/stateSwitch.tpl" with svKey="relations" svLabel="Relations" %}
                        </div>
                        <p class="sv-panel-hint">Auto opens it when the group has relations.</p>
                        <div class="sv-panel-body">
                            {% include "/partials/sectionConfig/toggle.tpl" with svKey="relations.forwardRelations" svLabel="Outgoing" svParent="relations" %}
                            {% include "/partials/sectionConfig/toggle.tpl" with svKey="relations.reverseRelations" svLabel="Incoming" svParent="relations" %}
                        </div>
                    </div>
                    {% endif %}

                    {% if sectionConfigType == "resource" %}
                    <div class="sv-box" role="group" aria-labelledby="sv-metadata-title">
                        <p class="sv-box-title" id="sv-metadata-title">Metadata panel</p>
                        {% include "/partials/sectionConfig/toggle.tpl" with svKey="metadataGrid" svLabel="Metadata Grid" svHint="Name, original name, dimensions; created and updated follow Timestamps" svLines=true %}
                        <div class="sv-panel" role="group" aria-labelledby="sv-technicalDetails-title" :class="{ 'sv-panel--off': config.technicalDetails.state === 'off', 'sv-panel--open': config.technicalDetails.state === 'open' }">
                            <div class="sv-panel-head">
                                <span class="sv-panel-title" id="sv-technicalDetails-title">Technical Details</span>
                                {% include "/partials/sectionConfig/stateSwitch.tpl" with svKey="technicalDetails" svLabel="Technical Details" %}
                            </div>
                            <p class="sv-panel-hint">Auto keeps it collapsed.</p>
                        </div>
                    </div>
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="notes" svLabel="Notes" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="groups" svLabel="Groups" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="series" svLabel="Series" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="similarResources" svLabel="Similar Resources" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="versions" svLabel="Versions" %}
                    {% endif %}

                    {% include "/partials/sectionConfig/slot.tpl" with svLabel="Custom Detail Footer" %}
                </div>

                {# ── Sidebar ── #}
                <div class="sv-col sv-col--side" role="group" aria-labelledby="sv-col-side">
                    <p class="sv-col-caption" id="sv-col-side">Sidebar</p>
                    {% if sectionConfigType == "group" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="timestamps" svLabel="Timestamps" svHint="Updated and created" svCard=true %}
                    {% elif sectionConfigType == "resource" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="timestamps" svLabel="Timestamps" svHint="Updated and created, here and in the metadata grid" %}
                    {% else %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="timestamps" svLabel="Timestamps" svHint="Updated and created, plus started and ended above the content" %}
                    {% endif %}
                    {% include "/partials/sectionConfig/slot.tpl" with svLabel="Custom Sidebar" %}

                    {% if sectionConfigType == "group" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="owner" svLabel="Owner" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="treeLink" svLabel="Tree Link" svHint="“Show in Tree”" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="tags" svLabel="Tags" svCard=true %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="metaJson" svLabel="Meta JSON" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="merge" svLabel="Merge" svHint="Merge others with this group" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="clone" svLabel="Clone" %}
                    {% elif sectionConfigType == "resource" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="owner" svLabel="Owner" svCard=true %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="fileSize" svLabel="File Size" svCard=true %}
                    {% include "/partials/sectionConfig/slot.tpl" with svLabel="Custom Preview" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="previewImage" svLabel="Preview Image" svCard=true svLines=true %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="tags" svLabel="Tags" svCard=true %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="categoryLink" svLabel="Category Link" svCard=true %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="imageOperations" svLabel="Image Operations" svHint="Image and video actions" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="metaJson" svLabel="Meta JSON" %}
                    {% else %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="owner" svLabel="Owner" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="noteTypeLink" svLabel="Note Type Link" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="tags" svLabel="Tags" svCard=true %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="metaSchemaDisplay" svLabel="Schema Display" svHint="Meta fields laid out by the meta schema" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="metaJson" svLabel="Meta JSON" %}
                    {% include "/partials/sectionConfig/toggle.tpl" with svKey="share" svLabel="Share & Actions" %}
                    {% endif %}
                </div>
            </div>
        </div>

        {# ── List card: a picture only. Every switch it reflects is in the map, so it is hidden from assistive tech and each of those switches says it changes cards. #}
        <div class="sv-card-col">
            <p class="sv-col-caption">List card</p>
            <div class="sv-card" aria-hidden="true">
                {% if sectionConfigType == "resource" %}
                <div class="sv-card-part sv-card-image" :class="{ 'sv-card-part--off': !config.previewImage }">Preview image</div>
                <span class="sv-card-name"></span>
                <div class="sv-card-meta">
                    <span class="sv-card-part" :class="{ 'sv-card-part--off': !config.fileSize }">File size</span>
                    <span class="sv-card-part" :class="{ 'sv-card-part--off': !config.owner }">Owner</span>
                    <span class="sv-card-part" :class="{ 'sv-card-part--off': !config.categoryLink }">Category</span>
                </div>
                {% include "/partials/sectionConfig/slot.tpl" with svLabel="Custom Summary" svSmall=true %}
                <div class="sv-card-part sv-card-text" :class="{ 'sv-card-part--off': !config.description }">Description</div>
                {% else %}
                <div class="sv-card-head">
                    <span class="sv-card-avatar">Avatar</span>
                    <div class="sv-card-heading">
                        <span class="sv-card-name"></span>
                        {% if sectionConfigType == "group" %}
                        <span class="sv-card-part" :class="{ 'sv-card-part--off': !config.timestamps }">Updated · Created</span>
                        {% endif %}
                    </div>
                </div>
                {% include "/partials/sectionConfig/slot.tpl" with svLabel="Custom Summary" svSmall=true %}
                {% if sectionConfigType == "group" %}
                <div class="sv-card-part sv-card-text" :class="{ 'sv-card-part--off': !config.description }">Description</div>
                {% else %}
                <div class="sv-card-part sv-card-text" :class="{ 'sv-card-part--off': !config.content }">Content</div>
                {% endif %}
                {% endif %}
                <div class="sv-card-tags" :class="{ 'sv-card-part--off': !config.tags }"><span>Tag</span><span>Tag</span></div>
            </div>
            <p class="sv-card-caption">Follows the switches marked <span class="sv-badge">Card</span>. {% if sectionConfigType == "resource" %}A Custom Avatar shows beside the category.{% else %}A Custom Avatar replaces the avatar.{% endif %}</p>
        </div>
    </div>

    {% if sectionConfigType == "note" %}{% set svOwner = "note type" %}{% elif sectionConfigType == "resource" %}{% set svOwner = "resource category" %}{% else %}{% set svOwner = "category" %}{% endif %}
    <div class="mt-6 max-w-xl">
        <label for="section-calendar-date" class="block text-sm font-medium font-mono text-stone-700">Calendar date</label>
        <input id="section-calendar-date" type="text" x-model="config.calendarDate" @input="dirty = true" list="section-calendar-dates" placeholder="created"
               autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby="section-calendar-date-hint"
               class="mt-1 block w-full shadow-sm sm:text-sm font-mono border-stone-300 rounded-md focus:ring-1 focus:ring-amber-600 focus:border-amber-600">
        <datalist id="section-calendar-dates">
            <option value="created"></option>
            <option value="updated"></option>
            {% if sectionConfigType == "note" %}<option value="startDate"></option>
            <option value="endDate"></option>{% endif %}
            <option value="meta."></option>
        </datalist>
        <p id="section-calendar-date-hint" class="mt-1 text-sm text-stone-600">
            The date the calendar view goes by when the list shows only this {{ svOwner }}: <code>created</code>, <code>updated</code>{% if sectionConfigType == "note" %}, <code>startDate</code>, <code>endDate</code>{% endif %} or <code>meta.</code> and a metadata key, such as <code>meta.due</code>. Empty means <code>created</code>.
        </p>
        <p class="mt-1 text-sm text-red-700" role="status"><span x-show="calendarDateIgnored()">The calendar cannot read this date, so it goes by Created.</span></p>
    </div>

    {# ── Create and edit form ── (config.form, read by src/components/formLayout.js). The fields are in the order of createGroup.tpl, createNote.tpl and createResource.tpl. #}
    <div class="sv-form" role="group" aria-labelledby="sv-form-title">
        <p class="sv-col-caption" id="sv-form-title">Create and edit form</p>
        <p class="text-sm text-stone-600">
            Where each field of the form goes, and another name for it. <em>More fields</em> is a closed part at the end. A hidden field that holds a value shows there too.
        </p>
        <div class="sv-form-fields">
            {% if sectionConfigType == "group" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="category" svLabel="Category" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="name" svLabel="Name" svFixed=true %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="description" svLabel="Description" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="url" svLabel="URL" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="tags" svLabel="Tags" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="groups" svLabel="Groups" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="owner" svLabel="Owner" %}
            {% elif sectionConfigType == "note" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="name" svLabel="Title" svFixed=true %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="description" svLabel="Text" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="startDate" svLabel="Start Date" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="endDate" svLabel="End Date" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="tags" svLabel="Tags" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="groups" svLabel="Groups" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="owner" svLabel="Owner" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="category" svLabel="Note Type" %}
            {% else %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="name" svLabel="Name" svFixed=true %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="description" svLabel="Description" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="tags" svLabel="Tags" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="groups" svLabel="Groups" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="notes" svLabel="Notes" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="owner" svLabel="Owner" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="category" svLabel="Resource Category" %}
            {% include "/partials/sectionConfig/formField.tpl" with svKey="series" svLabel="Series" %}
            {% endif %}
            <div class="sv-form-field">
                <label class="sv-form-name" for="sv-form-heading">Heading of the metadata</label>
                <input type="text" id="sv-form-heading" form="sv-detached" autocomplete="off" placeholder="Meta Data (Schema Enforced)"
                       :value="formTitle()" @change="setFormTitle($event.target.value)"
                       class="sv-form-input focus:ring-amber-600 focus:border-amber-600 rounded border-stone-300 text-sm">
            </div>
        </div>
    </div>
</fieldset>
