{% extends "/layouts/base.tpl" %}

{% block body %}
    {% include "/partials/description.tpl" with description=resourceCategory.Description descriptionEntity=resourceCategory descriptionEditUrl="/v1/resourceCategory/editDescription" descriptionEditId=resourceCategory.ID preview=false %}

    <div class="meta-strip">
        <div class="meta-strip-item">
            <span class="meta-strip-label">Resources</span>
            <span class="meta-strip-value">{{ resourcesTotal }}</span>
        </div>
        <div class="meta-strip-item">
            <span class="meta-strip-label">Schema</span>
            <span class="meta-strip-value">{% if schemaConflicts && schemaConflicts.CheckState.HasConcrete %}Concrete{% elif resourceCategory.MetaSchema %}Advisory{% else %}None{% endif %}</span>
        </div>
    </div>

    {% with filterUrl="/resources?ResourceCategoryId="|add:stringId(resourceCategory.ID)|add:"&HasSchemaConflict=true" %}
    {% include "/partials/schemaConflictsPanel.tpl" with carrierApi="resourceCategory" carrierId=resourceCategory.ID entityUrlBase="/resource" entityEditBase="/resource/edit" entityPlural="resources" filterListUrl=filterUrl %}
    {% endwith %}

    {% include "/partials/seeAll.tpl" with entities=resources subtitle="Resources" formAction="/resources" formID=resourceCategory.ID formParamName="ResourceCategoryId" templateName="resource" %}
{% endblock %}

{% block sidebar %}

{% endblock %}
