{# One direction of the group page's Relations panel. `dir` is "outgoing" or "incoming", `sec` the RelationSection. #}
<section class="detail-panel" data-direction="{{ dir }}" aria-labelledby="relations-{{ dir }}-title">
    <div class="detail-panel-header">
        <h2 id="relations-{{ dir }}-title" class="detail-panel-title">{% if dir == "outgoing" %}Outgoing{% else %}Incoming{% endif %} ({{ sec.Total }})</h2>
        <div class="detail-panel-actions">
            {% if canEdit and group.Category %}<a href="/relation/new?{% if dir == "outgoing" %}FromGroupId{% else %}ToGroupId{% endif %}={{ group.ID }}&redirect=%2Fgroup%3Fid%3D{{ group.ID }}%23relations" class="inline-flex justify-center py-1 px-2 border border-transparent shadow-sm text-sm font-mono font-medium rounded-md text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600">Add {{ dir }}</a>{% endif %}
            {% if sec.HasRaw %}<a href="/relations?{% if dir == "outgoing" %}FromGroupId{% else %}ToGroupId{% endif %}={{ group.ID }}" class="inline-flex items-center py-1 px-2 border border-stone-300 text-xs font-mono font-semibold tracking-wide rounded text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600">See all<span aria-hidden="true">&nbsp;→</span><span class="sr-only"> {{ dir }} relations</span></a>{% endif %}
        </div>
    </div>
    <div class="detail-panel-body">
        {% if dir == "incoming" and sec.Paired > 0 %}
        <p class="relation-panel__note">{{ sec.Paired }} more incoming relation{% if sec.Paired == 1 %} is{% else %}s are{% endif %} paired with {% if sec.Paired == 1 %}an outgoing one{% else %}outgoing ones{% endif %} above.</p>
        {% endif %}
        {% if sec.Total == 0 %}
        {% if not (dir == "incoming" and sec.Paired > 0) %}<p class="relation-panel__note">No {{ dir }} relations.</p>{% endif %}
        {% else %}
        <ul class="relation-list" role="list">
            {% for row in sec.Rows %}{% include "/partials/relationPanelRow.tpl" %}{% endfor %}
        </ul>
        {% if sec.Shown < sec.Total %}<p class="relation-panel__note mt-3">Showing {{ sec.Shown }} of {{ sec.Total }}.</p>{% endif %}
        {% endif %}
    </div>
</section>
