{# Emit the category's CustomCSS with the card, so every surface that shows this card (category, tag, note, resource and relation pages, the dashboard, owner panels) styles it. Deduped per page by custom_css, so a list emits one block per category. #}
{% custom_css entity %}
{% with cardSc=entity.ResourceCategory.SectionConfig|sectionConfig:"resource" %}
{% card_entity entity %}
<article class="card resource-card{% if cardSc.PreviewImage %} card--with-image{% endif %}{% if selectable %} card--selectable{% endif %}" {% if selectable %}x-data="selectableItem({ itemId: {{ entity.ID }} })"{% endif %}>
    {% if selectable %}
    <input type="checkbox" :checked="selected() ? 'checked' : null" x-bind="events" aria-label="Select {{ entity.Name }}" class="card-checkbox focus:ring-amber-600 h-6 w-6 text-amber-700 border-stone-300 rounded">
    {% endif %}

    <div data-entity='{% card_entity_attr %}' x-data="{ entity: JSON.parse($el.dataset.entity) }">
        {% if cardSc.PreviewImage %}
        <div class="card-image">
            <a href="/v1/resource/view?id={{ entity.ID }}&v={{ entity.Hash }}#{{ entity.ContentType }}"
               @click.prevent="$store.lightbox.openFromClick($event, {{ entity.ID }}, '{{ entity.ContentType|escapejs }}')"
               data-lightbox-item
               data-resource-id="{{ entity.ID }}"
               data-content-type="{{ entity.ContentType }}"
               data-resource-name="{{ entity.Name }}"
               data-resource-hash="{{ entity.Hash }}"
               data-resource-width="{{ entity.Width }}"
               data-resource-height="{{ entity.Height }}"
               {% if entity.Owner %}data-owner-name="{{ entity.Owner.Name }}" data-owner-id="{{ entity.Owner.ID }}"{% endif %}>
                {% process_shortcodes entity.ResourceCategory.CustomCardPreview entity as previewMarkup %}
                {% if previewMarkup|validReplacement:"preview" %}
                {{ previewMarkup|safe }}<span class="sr-only"> Preview of {{ entity.Name }}</span>
                {% else %}
                <img height="300" src="/v1/resource/preview?id={{ entity.ID }}&height=300&v={{ entity.Hash }}" alt="Preview of {{ entity.Name }}" loading="lazy" decoding="async">
                {% endif %}
            </a>
        </div>
        {% endif %}

        {% process_shortcodes entity.ResourceCategory.CustomCardTitle entity as cardTitle %}
        {% if cardTitle|validReplacement:"title" %}{% set hasCustomCardTitle = true %}{% else %}{% set hasCustomCardTitle = false %}{% endif %}
        <header class="card-header card-header--compact">
            <div class="card-title-section">
                <h{{ cardHeadingLevel|default:2 }} class="card-title">
                    {% if hasCustomCardTitle %}<a href="/resource?id={{ entity.ID }}" title="{{ entity.Name }}">{{ cardTitle|safe }}</a>{% elif simpleMode %}<a href="/resource?id={{ entity.ID }}" data-resource-simple-caption="true" data-resource-path-id="{{ entity.ID }}" title="{{ entity.Name }}">{{ entity.Name }}</a>{% else %}{{ entity.Name|resourceNamePathLink:entity.ID }}{% endif %}
                </h{{ cardHeadingLevel|default:2 }}>
                {% if cardSc.FileSize || (cardSc.Owner && entity.Owner) || (entity.ResourceCategory && (cardSc.CategoryLink || entity.ResourceCategory.CustomAvatar)) %}
                <div class="card-meta">
                    {% if cardSc.FileSize %}
                    <span class="card-meta-item">{{ entity.FileSize | humanReadableSize }}</span>
                    {% endif %}
                    {% if cardSc.Owner && entity.Owner %}
                    <span class="card-meta-item">
                        <span class="card-meta-label">Owner:</span>
                        <a href="/group?id={{ entity.Owner.ID }}" class="card-meta-link">{{ entity.Owner.Name }}</a>
                    </span>
                    {% endif %}
                    {% if entity.ResourceCategory && (cardSc.CategoryLink || entity.ResourceCategory.CustomAvatar) %}
                    <span class="card-meta-item">
                        {% process_shortcodes entity.ResourceCategory.CustomAvatar entity %}
                        {% if cardSc.CategoryLink %}
                        <a href="/resourceCategory?id={{ entity.ResourceCategory.ID }}" class="card-meta-link">{{ entity.ResourceCategory.Name }}</a>
                        {% endif %}
                    </span>
                    {% endif %}
                </div>
                {% endif %}
                {% if inConflictMap(conflictIDs, entity.ID) %}
                <div class="mt-1">
                    <span class="inline-flex items-center px-1.5 py-0.5 rounded text-[11px] font-medium bg-amber-100 text-amber-900 border border-amber-300" data-testid="schema-conflict-badge">Schema conflict</span>
                </div>
                {% endif %}
            </div>
        </header>
        {% if simpleMode && !hasCustomCardTitle %}{{ entity.Name|resourceNamePathSimpleTrigger:entity.ID }}{{ entity.Name|resourceNamePathSimplePopover:entity.ID }}{% endif %}

        {# cardInDetailPanel is set by the detail-page panels (seeAll.tpl, the series and similar-resource panels); there CustomPanelSummary wins when set, everywhere else CustomSummary renders. #}
        {% if cardInDetailPanel && entity.ResourceCategory.CustomPanelSummary %}{% process_shortcodes entity.ResourceCategory.CustomPanelSummary entity %}{% else %}{% process_shortcodes entity.ResourceCategory.CustomSummary entity %}{% endif %}

        {% if cardSc.Description && (entity.Description || entity.ResourceCategory.CustomCardDescription|wordcount) %}
        <div class="card-description">
            {% include "partials/description.tpl" with description=entity.Description descriptionEntity=entity customDescription=entity.ResourceCategory.CustomCardDescription onCard=true preview=true %}
        </div>
        {% endif %}

        {% if cardSc.Tags || pluginCardActions %}
        <div class="tags card-tags">
            {% if cardSc.Tags %}
            {% for tag in entity.Tags %}
            <a class="card-badge{% if !tagBaseUrl && hasQuery("tags", stringId(tag.ID)) %} card-badge--tag-active{% else %} card-badge--tag{% endif %}" href='{% if tagBaseUrl %}{{ tagBaseUrl }}?tags={{ tag.ID }}{% else %}{{ withQuery("tags", stringId(tag.ID), true) }}{% endif %}'>
                {{ tag.Name }}
            </a>
            {% endfor %}
            <button x-cloak data-entity-type="resource" class="edit-in-list card-badge card-badge--action">
                Edit Tags
            </button>
            {% endif %}
            {% include "partials/pluginActionsCard.tpl" with entityType="resource" %}
        </div>
        {% endif %}
        {% if entity.ResourceCategory.CustomCardFooter|wordcount %}<div class="custom-card-footer wrap-anywhere">{% process_shortcodes entity.ResourceCategory.CustomCardFooter entity %}</div>{% endif %}
    </div>
</article>
{% endcard_entity %}
{% endwith %}
