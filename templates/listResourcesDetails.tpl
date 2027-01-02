{% extends "/layouts/base.tpl" %}

{% block head %}{% custom_css resources %}{% endblock %}

{% block prebody %}
    {% include "/partials/boxSelect.tpl" with options=displayOptions %}
    {% include "/partials/bulkEditorResource.tpl" %}
{% endblock %}

{% block body %}
    {% include "/partials/timelineBucketNotice.tpl" %}
    {% include "/partials/calendarDayNotice.tpl" %}
    {% include "/partials/customListHeader.tpl" %}
    {% if !isBodyFragment %}{% include "/partials/mrqlBar.tpl" with entity="resource" %}{% endif %}
    {% include "/partials/namePrefixBar.tpl" %}
    {# data-list-container is the JS hook the bulk-operation refresh morphs into. #}
    {# It is an attribute and not the .list-container class, which carries a CSS #}
    {# grid this table must not inherit (finding 9). #}
    {# tabindex/role/aria-label make the horizontal scroller keyboard operable: #}
    {# the table is ~2000px wide inside an 822px viewport and focusing a cell    #}
    {# control never moved scrollLeft, so the right-hand columns could not be    #}
    {# reached without a pointer (finding 13, WCAG 2.1.1).                       #}
    <div class="detail-table-wrap" data-list-container tabindex="0" role="region" aria-label="Resources table, scrolls horizontally">
        <table class="gallery detail-table" aria-label="Resources">
            <thead>
                <tr>
                    <th scope="col"><span class="sr-only">Select</span></th>
                    <th scope="col">ID</th>
                    <th scope="col">Name</th>
                    <th scope="col">Preview</th>
                    <th scope="col">Size</th>
                    <th scope="col">Created</th>
                    <th scope="col">Updated</th>
                    <th scope="col">Original Name</th>
                    <th scope="col">Original Location</th>
                    {# CustomCell adds one trailing column, and only when the list is filtered to exactly one category (listHeaderCarrier) -- a mixed list has no single template to run, and a column present for some rows and absent for others is not a table. Header and cell read the same field, so the two can never disagree on the column count. #}
                    {% if listHeaderCarrier && listHeaderCarrier.CustomCell %}{% process_shortcodes listHeaderCarrier.CustomCellHeader listHeaderCarrier as cellHeader %}<th scope="col">{% if cellHeader|validReplacement:"title" %}{% custom_css listHeaderCarrier %}{{ cellHeader|safe }}{% else %}Custom{% endif %}</th>{% endif %}
                </tr>
            </thead>
            <tbody>
                {% for entity in resources %}
                    {% card_entity entity %}
                    <tr data-entity='{% card_entity_attr %}' x-data="selectableItem({ itemId: {{ entity.ID }} })">
                        <td>
                            <input type="checkbox" :checked="selected() ? 'checked' : null" x-bind="events" aria-label="Select {{ entity.Name }}" class="detail-table-checkbox focus:ring-amber-600 text-amber-700 border-stone-300 rounded">
                        </td>
                        <td class="detail-table-secondary">
                            <a href="/resource?id={{ entity.ID }}">{{ entity.ID }}</a>
                        </td>
                        {# Finding 67: the Name column is sized by its longest cell, so one #}
                        {# 166-character name made the table 2005px wide inside an 822px     #}
                        {# scroller and pushed Preview/Size/Created/Updated out of view.     #}
                        {# title= keeps the whole name available now that it is truncated.   #}
                        <td class="detail-table-name">
                            {{ entity.Name|resourceNamePathLink:entity.ID }}
                        </td>
                        <td class="detail-table-preview">
                            <a href="/v1/resource/view?id={{ entity.ID }}&v={{ entity.Hash }}#{{ entity.ContentType }}"
                               @click.prevent="$store.lightbox.openFromClick($event, {{ entity.ID }}, '{{ entity.ContentType|escapejs }}')"
                               data-lightbox-item
                               data-resource-id="{{ entity.ID }}"
                               data-content-type="{{ entity.ContentType }}"
                               data-resource-name="{{ entity.Name }}"
                               data-resource-hash="{{ entity.Hash }}">
                                <img height="32" src="/v1/resource/preview?id={{ entity.ID }}&height=32&v={{ entity.Hash }}" alt="Preview of {{ entity.Name }}" loading="lazy" decoding="async">
                            </a>
                        </td>
                        <td class="detail-table-secondary">{{ entity.FileSize | humanReadableSize }}</td>
                        <td class="detail-table-secondary">{{ entity.CreatedAt|date:"2006-01-02 15:04" }}</td>
                        <td class="detail-table-secondary">{{ entity.UpdatedAt|date:"2006-01-02 15:04" }}</td>
                        <td class="detail-table-secondary detail-table-truncate">{{ entity.OriginalName }}</td>
                        <td class="detail-table-secondary detail-table-truncate">{{ entity.OriginalLocation }}</td>
                        {% if listHeaderCarrier && listHeaderCarrier.CustomCell %}<td class="detail-table-custom">{% process_shortcodes listHeaderCarrier.CustomCell entity %}</td>{% endif %}
                    </tr>
                    {% endcard_entity %}
                {% empty %}
                    {# The empty state has to live inside a row here, not beside #}
                    {# the table: a bare <div> between <tbody> and <tr> is       #}
                    {# hoisted out of the table by the HTML parser and lands     #}
                    {# above it, detached from the header it belongs under.      #}
                    <tr>
                        <td colspan="{% if listHeaderCarrier && listHeaderCarrier.CustomCell %}10{% else %}9{% endif %}">
                            {% include "/partials/listEmpty.tpl" with label="resources" createUrl="/resource/new" %}
                        </td>
                    </tr>
                {% endfor %}
            </tbody>
        </table>
    </div>
    {% include "/partials/customListFooter.tpl" %}
{% endblock %}

{% block sidebar %}
    {% include "/partials/form/searchFormResource.tpl" %}
{% endblock %}
