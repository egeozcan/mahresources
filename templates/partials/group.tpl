{% if entity %}
{# Emit the category's CustomCSS with the card, so every surface that shows this card (category, tag, note, resource and relation pages, the dashboard, owner panels) styles it. Deduped per page by custom_css, so a list emits one block per category. #}
{% custom_css entity %}
{% with cardSc=entity.Category.SectionConfig|sectionConfig:"group" %}
{% card_entity entity %}
<article class="card group-card{% if selectable %} card--selectable{% endif %}" {% if selectable %}x-data="selectableItem({ itemId: {{ entity.ID }} })"{% endif %}>
    {% if selectable %}
        <input type="checkbox" :checked="selected() ? 'checked' : null" x-bind="events" aria-label="Select {{ entity.GetName() }}" class="card-checkbox focus:ring-amber-600 h-6 w-6 text-amber-700 border-stone-300 rounded">
    {% endif %}

    <div data-entity='{% card_entity_attr %}' x-data="{ entity: JSON.parse($el.dataset.entity) }">
        <header class="card-header">
            {% if !fullText %}
            <div class="card-avatar">
                {% process_shortcodes entity.Category.CustomAvatar entity %}
                {% if not entity.Category.CustomAvatar %}
                    {% include "partials/avatar.tpl" with initials=entity.Initials() %}
                {% endif %}
            </div>
            {% endif %}

            <div class="card-title-section">
                {# Finding 138: `reverse` used to move the relation badge above  #}
                {# the group name, so the two halves of one pair rendered in     #}
                {# opposite orders and their names never sat on the same         #}
                {# baseline across the arrow — and the list page and the detail  #}
                {# page were mirrored from each other as well, because they pass #}
                {# `reverse` on opposite sides. The badge now always follows the #}
                {# name. `reverse` keeps its other job: suppressing the          #}
                {# relation description on the second half so it is not printed  #}
                {# twice. #}
                <h{{ cardHeadingLevel|default:2 }} class="card-title">
                    {% process_shortcodes entity.Category.CustomCardTitle entity as cardTitle %}
                    <a href="/group?id={{ entity.ID }}" title="{{ entity.GetName() }}">{% if cardTitle|validReplacement:"title" %}{{ cardTitle|safe }}{% else %}{{ entity.GetName() }}{% endif %}</a>
                </h{{ cardHeadingLevel|default:2 }}>

                {% if relation and not noRelationBadge %}
                    <a href="/relation?id={{ relation.ID }}" class="card-badge card-badge--relation mt-1">
                        {{ relation.RelationType.Name }}
                    </a>
                {% endif %}

                {% if !fullText && cardSc.Timestamps %}
                <div class="card-meta">
                    <span class="card-meta-item">
                        <span class="card-meta-label">Updated:</span>
                        {{ entity.UpdatedAt|date:"2006-01-02 15:04" }}
                    </span>
                    <span class="card-meta-item">
                        <span class="card-meta-label">Created:</span>
                        {{ entity.CreatedAt|date:"2006-01-02 15:04" }}
                    </span>
                </div>
                {% endif %}

                {% if (entity.Category || inConflictMap(conflictIDs, entity.ID)) && !fullText %}
                <div class="card-badges">
                    {% if entity.Category %}
                    <a href="{% if tagBaseUrl %}{{ tagBaseUrl }}?categories={{ entity.CategoryId }}{% else %}{{ withQuery("categories", stringId(entity.CategoryId), true) }}{% endif %}" title="{{ entity.Category.Name }}" class="card-badge card-badge--category{% if !tagBaseUrl && hasQuery("categories", stringId(entity.CategoryId)) %} card-badge--tag-active{% endif %}">
                        {{ entity.Category.Name }}
                    </a>
                    {% endif %}
                    {% if inConflictMap(conflictIDs, entity.ID) %}
                    <span class="inline-flex items-center px-1.5 py-0.5 rounded text-[11px] font-medium bg-amber-100 text-amber-900 border border-amber-300" data-testid="schema-conflict-badge">Schema conflict</span>
                    {% endif %}
                </div>
                {% endif %}
            </div>
        </header>

        {% if entity.URL && entity.URL|printUrl && !fullText %}
            <a class="card-url" target="_blank" referrerpolicy="no-referrer" href="{{ entity.URL|printUrl }}" aria-label="External link: {{ entity.URL|printUrl }}">{{ entity.URL|printUrl }}</a>
        {% endif %}

        {# cardInDetailPanel is set by the detail-page panels (seeAll.tpl, the series and similar-resource panels); there CustomPanelSummary wins when set, everywhere else CustomSummary renders. #}
        {% if cardInDetailPanel && entity.Category.CustomPanelSummary %}{% process_shortcodes entity.Category.CustomPanelSummary entity %}{% else %}{% process_shortcodes entity.Category.CustomSummary entity %}{% endif %}

        {% if !reverse && relation && relation.Description && !noRelDescription %}
            <a target="_blank" href="/relation?id={{ relation.ID }}" referrerpolicy="no-referrer" class="card-description block">
                {% include "partials/description.tpl" with description=relation.Description descriptionEntity=relation preview=!fullText %}
            </a>
        {% endif %}

        {% if !noDescription && cardSc.Description %}
            <div class="card-description">
                {% include "partials/description.tpl" with description=entity.Description descriptionEntity=entity customDescription=entity.Category.CustomCardDescription onCard=true preview=!fullText %}
            </div>
        {% endif %}

        {% if !noTag && cardSc.Tags && entity.Tags %}
            <div class="tags card-tags">
                {% for tag in entity.Tags %}
                <a class="card-badge{% if !tagBaseUrl && hasQuery("tags", stringId(tag.ID)) %} card-badge--tag-active{% else %} card-badge--tag{% endif %}" href='{% if tagBaseUrl %}{{ tagBaseUrl }}?tags={{ tag.ID }}{% else %}{{ withQuery("tags", stringId(tag.ID), true) }}{% endif %}'>
                    {{ tag.Name }}
                </a>
                {% endfor %}
            </div>
        {% endif %}
        {% include "partials/pluginActionsCard.tpl" with entityType="group" %}
        {% if entity.Category.CustomCardFooter|wordcount %}<div class="custom-card-footer wrap-anywhere">{% process_shortcodes entity.Category.CustomCardFooter entity %}</div>{% endif %}
    </div>
</article>
{% endcard_entity %}
{% endwith %}
{% endif %}
