{# One section's switch in the Section Visibility page map. svKey: the config path. svLabel: its name. svHint: an optional line under it. svCard: the section also shows on list cards. svLines: draw a content skeleton under it. svParent: a collapsible panel whose Hidden state disables this switch. #}
<div class="sv-tile{% if svLines %} sv-tile--block{% endif %}" :class="{ 'sv-tile--off': !config.{{ svKey }} }">
    <label class="sv-tile-label">
        <input type="checkbox" x-model="config.{{ svKey }}"{% if svParent %} :disabled="config.{{ svParent }}.state === 'off'"{% endif %}{% if svHint and svCard %} aria-describedby="sv-hint-{{ svKey|cut:"." }} sv-card-note"{% elif svHint %} aria-describedby="sv-hint-{{ svKey|cut:"." }}"{% elif svCard %} aria-describedby="sv-card-note"{% endif %}
               class="rounded border-stone-300 text-amber-700 focus:ring-amber-600">
        <span>{{ svLabel }}</span>
    </label>
    {% if svCard %}<span class="sv-badge" aria-hidden="true" title="Also shown on list cards">Card</span>{% endif %}
    <span class="sv-off-tag" aria-hidden="true">Hidden</span>
    {% if svHint %}<p class="sv-tile-hint" id="sv-hint-{{ svKey|cut:"." }}">{{ svHint }}</p>{% endif %}
    {% if svLines %}<span class="sv-skeleton" aria-hidden="true"><i></i><i></i></span>{% endif %}
</div>
