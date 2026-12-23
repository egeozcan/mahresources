{# CustomFormGuide slot: instructions above the create and edit forms. guideCarrier is the Category, ResourceCategory or NoteType chosen in the form, or nil. Used by formGuideMount.tpl and, as a fragment, by GET /formGuide. It is processed with the carrier as its entity, like the list header. The carrier's own CSS comes along because the form shows nothing else of it. #}
{% if guideCarrier && guideCarrier.CustomFormGuide|wordcount %}
{% custom_css guideCarrier %}
<div x-data class="custom-form-guide wrap-anywhere mb-6" role="region" aria-label="Guide for {{ guideCarrier.Name }}">
    {% process_shortcodes guideCarrier.CustomFormGuide guideCarrier %}
</div>
{% endif %}
