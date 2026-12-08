{# The group page's Relations panel: the group's relations as sentences, a mirrored pair shown once (R3), controls where the relation is listed (R5), return paths back to the opened panel or the edited row (R6). Needs `group` and `sc`; the caller has already dropped the panel when sc.Relations.State is "off". #}
{% with panel=group|relationPanel:sc.Relations %}
{% with canEdit=(not authEnabled or currentUser.CanEditorWrite) %}
<details id="relations" class="detail-collapsible mb-6"{% if sc.Relations.State == "open" %} open{% elif sc.Relations.State == "collapsed" %}{% elif group.Relationships || group.BackRelations %} open{% endif %}>
    <summary>Relations</summary>
    <div class="detail-panel-body">
        {% if panel.Outgoing.Enabled or panel.Incoming.Enabled %}
        <p class="relation-panel__count">{{ panel.Count }} relation{% if panel.Count != 1 %}s{% endif %}</p>
        {% if not group.Category %}
        {% if canEdit %}<p class="relation-panel__note">Relations connect groups that have a category. <a class="text-amber-700 hover:text-amber-900 underline" href="/group/edit?id={{ group.ID }}">Edit this group<span class="sr-only"> to give it a category</span></a></p>{% endif %}
        {% endif %}
        {% if panel.Outgoing.Enabled %}{% include "/partials/relationPanelSection.tpl" with dir="outgoing" sec=panel.Outgoing %}{% endif %}
        {% if panel.Incoming.Enabled %}{% include "/partials/relationPanelSection.tpl" with dir="incoming" sec=panel.Incoming %}{% endif %}
        {% else %}
        <p class="relation-panel__note">This category's section settings hide both relation lists.</p>
        {% endif %}
    </div>
    {# Return path. Runs while the page is parsed, before the bundle and before anyone can use the panel: a #relations or #relation-<id> fragment opens it, and the browser's own fragment navigation then scrolls to the target, applies :target and starts Tab from it. A #relation-<id> whose row is gone scrolls the summary into view instead. Nothing here focuses, listens or animates. #}
    <script>
        (function () {
            try {
                var d = document.currentScript.parentElement;
                var h = window.location.hash;
                if (h !== '#relations' && !/^#relation-[0-9]+$/.test(h)) return;
                d.open = true;
                if (h !== '#relations' && !d.querySelector('[id="' + h.slice(1) + '"]')) {
                    d.querySelector('summary').scrollIntoView({ block: 'start' });
                }
            } catch (e) {}
        })();
    </script>
</details>
{% endwith %}
{% endwith %}
