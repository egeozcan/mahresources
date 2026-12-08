{# The group page's Relations panel: the group's relations as sentences, a mirrored pair shown once (R3), controls where the relation is listed (R5), return paths back to the opened panel or the edited row (R6). Needs `group` and `sc`; the caller has already dropped the panel when sc.Relations.State is "off". #}
{% with panel=group|relationPanel:sc.Relations %}
{% with canEdit=(not authEnabled or currentUser.CanEditorWrite) %}
<details id="relations" class="detail-collapsible mb-6"{% if sc.Relations.State == "open" %} open{% elif sc.Relations.State == "collapsed" %}{% elif group.Relationships || group.BackRelations %} open{% endif %}
    x-data
    {# Return path. A fragment of #relations or #relation-<id> opens this panel, scrolls the target into view and focuses it; a row that no longer exists, and the panel itself, focus the <summary> (a <details> does not take focus). The focus waits for the load event because the browser's own fragment scroll runs after DOMContentLoaded and unfocuses a target it cannot focus. Until then the move is cancelled by the user's first pointer press, key press, wheel or touch scroll, or focus change, and skipped if focus already sits on a control, so a late stylesheet never steals focus from someone already navigating. Any error leaves the page as the browser rendered it. #}
    x-init="(() => { try {
        const el = $el;
        const hash = window.location.hash;
        if (hash !== '#relations' && !/^#relation-[0-9]+$/.test(hash)) return;
        el.open = true;
        const resolveTarget = () => {
            const found = hash === '#relations' ? null : document.getElementById(hash.slice(1));
            return found && el.contains(found) ? found : el.querySelector(':scope > summary');
        };
        const types = ['pointerdown', 'keydown', 'focusin', 'wheel', 'touchmove'];
        const opts = { capture: true, passive: true };
        const cancel = (e) => {
            if (e && e.type === 'focusin') {
                if (e.target === resolveTarget() || e.target === document.body || e.target === document.documentElement) return;
            }
            window.removeEventListener('load', focusTarget);
            for (const type of types) document.removeEventListener(type, cancel, opts);
        };
        const focusTarget = () => { try {
            const target = resolveTarget();
            const active = document.activeElement;
            const moved = active && active !== document.body && active !== document.documentElement && active !== target;
            cancel();
            if (moved) return;
            target.scrollIntoView({ block: 'start' });
            target.focus({ preventScroll: true });
        } catch (e) {} };
        if (document.readyState === 'complete') { focusTarget(); return; }
        window.addEventListener('load', focusTarget, { once: true });
        for (const type of types) document.addEventListener(type, cancel, opts);
    } catch (e) {} })()">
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
</details>
{% endwith %}
{% endwith %}
