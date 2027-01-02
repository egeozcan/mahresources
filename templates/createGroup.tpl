{% extends "/layouts/base.tpl" %}

{% block body %}
{% if queryValues.error.0 %}
<div class="mb-4 rounded-md bg-red-50 border border-red-200 p-4" role="alert" data-testid="form-error-banner">
  <p class="text-sm font-medium text-red-800"><strong>Could not save:</strong> {{ queryValues.error.0 }}</p>
</div>
{% endif %}
{% include "/partials/entitySchemaConflictBanner.tpl" %}
{% include "/partials/formGuideMount.tpl" with guideType="group" guideField="categoryId" guideCarrier=category.0 %}
<form id="entity-form" class="space-y-8" method="post" action="/v1/group">
    {% if group.ID %}
    <input type="hidden" value="{{ group.ID }}" name="ID">
    {% endif %}
    <div class="space-y-8 sm:space-y-5">
        <div>
            <div class="mt-6 sm:mt-5 space-y-6 sm:space-y-5">
                <div class="sm:grid sm:grid-cols-3 sm:gap-4 sm:items-center sm:border-t sm:border-stone-200 sm:pt-5" data-form-field="category">
                    <span class="block text-sm font-medium font-mono text-stone-700" data-form-label>
                        Category
                    </span>
                    <div class="mt-1 sm:mt-0 sm:col-span-2">
                        <div class="flex gap-2">
                            <div class="flex-1">
                                {% include "/partials/form/autocompleter.tpl" with profile='creatable' entity='category' elName='categoryId' title='Category' selectedItems=category max=1 id=getNextId("autocompleter") %}
                            </div>
                        </div>
                    </div>
                </div>

                {% include "/partials/form/createFormTextInput.tpl" with title="Name" name="name" formField="name" value=queryValues.name.0|default:group.Name required=true id="form-name" %}
                {% include "/partials/form/createFormMarkdownInput.tpl" with title="Description" name="Description" formField="description" value=queryValues.Description.0|default:group.Description shortcodes=true previewUrl="/v1/group/previewDescription" previewId=group.ID %}
                {% include "/partials/form/createFormTextInput.tpl" with type="url" title="URL" name="URL" formField="url" value=queryValues.URL.0|default:group.URL|printUrl %}

                <div class="sm:grid sm:grid-cols-3 sm:gap-4 sm:items-center sm:border-t sm:border-stone-200 sm:pt-5" data-form-row>
                    <span class="block text-sm font-medium font-mono text-stone-700">
                        Relations
                    </span>
                    <div class="mt-1 sm:mt-0 sm:col-span-2">
                        <div class="flex gap-2">
                            <div class="flex-1" data-form-field="tags">
                                {% include "/partials/form/autocompleter.tpl" with profile='tag' usage='group' elName='tags' title='Tags' selectedItems=tags id=getNextId("autocompleter") %}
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
                                {% if ownerHidden %}
                                <p class="text-sm text-stone-600" data-testid="owner-outside-access" data-form-filled>The owner is outside the groups you can access. Saving keeps it.</p>
                                {% else %}
                                {% include "/partials/form/autocompleter.tpl" with profile='single' entity='group' categoryDecoration=true elName='ownerId' title='Owner' selectedItems=owner max=1 id=getNextId("autocompleter") %}
                                {% endif %}
                            </div>
                        </div>
                    </div>
                </div>

                <div data-initial-section-config="{{ category.0.SectionConfig.String }}"
                    data-initial-schema="{{ initialSchema }}"
                    data-initial-meta="{{ initialMeta|json }}"
                    data-entity-type="group"
                    data-entity-id="{{ group.ID|default:0 }}"
                    data-initial-category-id="{{ category.0.ID|default:0 }}"
                    :data-category-id="currentCategoryId"
                    x-data="schemaMetaFields({ field: 'categoryId' })"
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
                            {% include "/partials/form/freeFields.tpl" with name="Meta" url='/v1/groups/meta/keys' fromJSON=initialMeta jsonOutput="true" id=getNextId("freeField") %}
                        </div>
                    </template>
                </div>

                {% include "/partials/form/moreFields.tpl" with layoutField="categoryId" layoutCarrier=category.0 %}
            </div>
        </div>
    </div>

    {% include "/partials/form/createFormSubmit.tpl" %}
</form>
{% endblock %}