{# Emit the category's CustomCSS with the card, so every surface that shows this card (category, tag, note, resource and relation pages, the dashboard, owner panels) styles it. Deduped per page by custom_css, so a list emits one block per category. #}
{% custom_css entity %}
{% with cardSc=entity.NoteType.SectionConfig|sectionConfig:"note" %}
{% card_entity entity %}
<article class="card note-card{% if selectable %} card--selectable{% endif %}" {% if selectable %}x-data="selectableItem({ itemId: {{ entity.ID }} })"{% endif %}>
    {% if selectable %}
    <input type="checkbox" :checked="selected() ? 'checked' : null" x-bind="events" aria-label="Select {{ entity.Name }}" class="card-checkbox focus:ring-amber-600 h-6 w-6 text-amber-700 border-stone-300 rounded">
    {% endif %}

    <div data-entity='{% card_entity_attr %}' x-data="{ entity: JSON.parse($el.dataset.entity) }">
        <header class="card-header">
            <div class="card-avatar">
                {% process_shortcodes entity.NoteType.CustomAvatar entity %}
                {% if not entity.NoteType.CustomAvatar %}
                    {% include "partials/avatar.tpl" with initials=entity.Initials() %}
                {% endif %}
            </div>
            <div class="card-title-section">
                <h{{ cardHeadingLevel|default:2 }} class="card-title">
                    {% process_shortcodes entity.NoteType.CustomCardTitle entity as cardTitle %}
                    <a href="/note?id={{ entity.ID }}">{% if cardTitle|validReplacement:"title" %}{{ cardTitle|safe }}{% else %}{{ entity.Name }}{% endif %}</a>
                </h{{ cardHeadingLevel|default:2 }}>
                {% if inConflictMap(conflictIDs, entity.ID) %}
                <div class="mt-1">
                    <span class="inline-flex items-center px-1.5 py-0.5 rounded text-[11px] font-medium bg-amber-100 text-amber-900 border border-amber-300" data-testid="schema-conflict-badge">Schema conflict</span>
                </div>
                {% endif %}
                {# cardInDetailPanel is set by the detail-page panels (seeAll.tpl, the series and similar-resource panels); there CustomPanelSummary wins when set, everywhere else CustomSummary renders. #}
                {% if cardInDetailPanel && entity.NoteType.CustomPanelSummary %}{% process_shortcodes entity.NoteType.CustomPanelSummary entity %}{% else %}{% process_shortcodes entity.NoteType.CustomSummary entity %}{% endif %}
            </div>
        </header>

        {% if cardSc.Content %}
        <div class="card-description">
            {% include "partials/description.tpl" with description=entity.Description descriptionEntity=entity customDescription=entity.NoteType.CustomCardDescription onCard=true descriptionEditUrl="/v1/note/editDescription" descriptionEditId=entity.ID preview=true %}
        </div>
        {% endif %}

        {% if cardSc.Tags && entity.Tags %}
        <div class="tags card-tags">
            {% for tag in entity.Tags %}
            <a class="card-badge{% if !tagBaseUrl && hasQuery("tags", stringId(tag.ID)) %} card-badge--tag-active{% else %} card-badge--tag{% endif %}" href='{% if tagBaseUrl %}{{ tagBaseUrl }}?tags={{ tag.ID }}{% else %}{{ withQuery("tags", stringId(tag.ID), true) }}{% endif %}'>
                {{ tag.Name }}
            </a>
            {% endfor %}
        </div>
        {% endif %}
        {% include "partials/pluginActionsCard.tpl" with entityType="note" %}
        {% if entity.NoteType.CustomCardFooter|wordcount %}<div class="custom-card-footer wrap-anywhere">{% process_shortcodes entity.NoteType.CustomCardFooter entity %}</div>{% endif %}
    </div>
</article>
{% endcard_entity %}
{% endwith %}
