{% extends "/layouts/base.tpl" %}

{% block body %}
{% if queryValues.error.0 %}
<div class="mb-4 rounded-md bg-red-50 border border-red-200 p-4" role="alert" data-testid="form-error-banner">
  <p class="text-sm font-medium text-red-800"><strong>Could not save:</strong> {{ queryValues.error.0 }}</p>
</div>
{% endif %}
{% include "/partials/entitySchemaConflictBanner.tpl" %}
{% include "/partials/formGuideMount.tpl" with guideType="note" guideField="NoteTypeId" guideCarrier=noteType.0 %}
<form id="entity-form" class="space-y-8" method="post" action="/v1/note" x-data="{ preview: '{{ note.Preview|base64 }}' }">
    <input type="hidden" value="{{ note.ID }}" name="ID">
    <div class="space-y-8 sm:space-y-5">
        <div>
            <div class="mt-6 sm:mt-5 space-y-6 sm:space-y-5">
                {% include "/partials/form/createFormTextInput.tpl" with title="Title" name="Name" formField="name" value=queryValues.Name.0|default:note.Name required=true %}
                {% include "/partials/form/createFormMarkdownInput.tpl" with title="Text" name="Description" formField="description" value=queryValues.Description.0|default:note.Description shortcodes=true previewUrl="/v1/note/previewDescription" previewId=note.ID %}


                <div class="mt-6 sm:mt-5 space-y-6 sm:space-y-5">
                    <div class="sm:grid sm:grid-cols-3 sm:gap-4 sm:items-start sm:border-stone-200" data-form-field="startDate">
                        <label for="startDate" class="block text-sm font-medium font-mono text-stone-700 sm:mt-px sm:pt-2" data-form-label>
                            Start Date
                        </label>
                        <div class="mt-1 sm:mt-0 sm:col-span-2">
                            <div class="max-w-lg flex rounded-md shadow-sm">
                                <input type="datetime-local" name="startDate" id="startDate" value='{{ note.StartDate|datetime }}' class="flex-1 block w-full focus:ring-amber-600 focus:border-amber-600 min-w-0 rounded-md sm:text-sm border-stone-300">
                            </div>
                        </div>
                    </div>

                    <div class="mt-6 sm:mt-5 space-y-6 sm:space-y-5">
                        <div class="sm:grid sm:grid-cols-3 sm:gap-4 sm:items-start sm:border-stone-200" data-form-field="endDate">
                            <label for="endDate" class="block text-sm font-medium font-mono text-stone-700 sm:mt-px sm:pt-2" data-form-label>
                                End Date
                            </label>
                            <div class="mt-1 sm:mt-0 sm:col-span-2">
                                <div class="max-w-lg flex rounded-md shadow-sm">
                                    <input type="datetime-local" name="endDate" id="endDate" value="{{ note.EndDate|datetime }}" class="flex-1 block w-full focus:ring-amber-600 focus:border-amber-600 min-w-0 rounded-md sm:text-sm border-stone-300">
                                </div>
                            </div>
                        </div>
                    </div>
                </div>

                <div class="sm:grid sm:grid-cols-3 sm:gap-4 sm:items-center sm:border-t sm:border-stone-200 sm:pt-5" data-form-row>
                    <span class="block text-sm font-medium font-mono text-stone-700">
                        Relations
                    </span>
                    <div class="mt-1 sm:mt-0 sm:col-span-2">
                        <div class="flex gap-2">
                            <div class="flex-1" data-form-field="tags">
                                {% include "/partials/form/autocompleter.tpl" with profile='tag' usage='note' elName='tags' title='Tags' selectedItems=tags id=getNextId("autocompleter") %}
                            </div>
                            <div class="flex-1" data-form-field="groups">
                                {% include "/partials/form/autocompleter.tpl" with profile='multi' entity='group' categoryDecoration=true elName='groups' title='Groups' selectedItems=groups id=getNextId("autocompleter") %}
                            </div>
                        </div>
                    </div>
                </div>

                <div class="sm:grid sm:grid-cols-3 sm:gap-4 sm:items-center sm:border-t sm:border-stone-200 sm:pt-5" data-form-field="owner">
                    <span class="block text-sm font-medium font-mono text-stone-700" data-form-label>
                        Owner
                    </span>
                    <div class="mt-1 sm:mt-0 sm:col-span-2">
                        <div class="flex gap-2">
                            <div class="flex-1">
                                {% include "/partials/form/autocompleter.tpl" with profile='single' entity='group' categoryDecoration=true elName='ownerId' title='Owner' selectedItems=owner max=1 id=getNextId("autocompleter") %}
                            </div>
                        </div>
                    </div>
                </div>

                <div class="sm:grid sm:grid-cols-3 sm:gap-4 sm:items-center sm:border-t sm:border-stone-200 sm:pt-5" data-form-field="category">
                    <span class="block text-sm font-medium font-mono text-stone-700" data-form-label>
                        Note Type
                    </span>
                    <div class="mt-1 sm:mt-0 sm:col-span-2">
                        <div class="flex gap-2">
                            <div class="flex-1">
                                {% include "/partials/form/autocompleter.tpl" with profile='single' entity='noteType' elName='NoteTypeId' title='Note Type' selectedItems=noteType min=0 max=1 id=getNextId("autocompleter") %}
                                {% include "/partials/formGuideLink.tpl" with guideCarrier=noteType.0 %}
                            </div>
                        </div>
                    </div>
                </div>

                <div data-initial-section-config="{{ noteType.0.SectionConfig.String }}"
                    data-initial-schema="{{ initialSchema }}"
                    data-initial-meta="{{ initialMeta|json }}"
                    data-entity-type="note"
                    data-entity-id="{{ note.ID|default:0 }}"
                    data-initial-category-id="{{ noteType.0.ID|default:0 }}"
                    :data-category-id="currentCategoryId"
                    x-data="schemaMetaFields({ field: 'NoteTypeId' })"
                    class="w-full"
                >
                    <template x-if="currentSchema">
                        <div class="border p-4 rounded-md bg-stone-50 mt-5"
                            @value-change="handleMetaChange($event)">
                            <h2 class="text-sm font-medium font-mono text-stone-700 mb-3" x-text="metaTitle || 'Meta Data (Schema Enforced)'"></h2>
                            <schema-form-mode
                                :schema="currentSchema"
                                :value="JSON.stringify(currentMeta)"
                                :entity-type="entityType"
                                :entity-id="entityId"
                                :category-id="currentCategoryId"
                                name="Meta"
                            ></schema-form-mode>
                        </div>
                    </template>
                    <template x-if="!currentSchema">
                        <div @value-change="handleMetaChange($event)" :data-current-meta="metaEdited ? JSON.stringify(currentMeta) : ''">
                            {% include "/partials/form/freeFields.tpl" with name="Meta" url='/v1/notes/meta/keys' fromJSON=initialMeta jsonOutput="true" id=getNextId("freeField") %}
                        </div>
                    </template>
                </div>

                {% include "/partials/form/moreFields.tpl" with layoutField="NoteTypeId" layoutCarrier=noteType.0 %}
            </div>
        </div>
    </div>

    {% include "/partials/form/createFormSubmit.tpl" %}
</form>
{% endblock %}