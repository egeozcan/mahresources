{# The Auto / Open / Collapsed / Hidden switch of a collapsible section. svKey: the section's config key. svLabel: its name. The radios carry form="sv-detached", an id nothing has, so they have no form owner: they group by name for arrow keys yet never post; the hidden SectionConfig input carries the value. #}
<div class="sv-seg" role="radiogroup" aria-label="{{ svLabel }} visibility">
    <label><input type="radio" class="sr-only" name="sv-{{ svKey }}-state" form="sv-detached" value="default" x-model="config.{{ svKey }}.state"><span>Auto</span></label>
    <label><input type="radio" class="sr-only" name="sv-{{ svKey }}-state" form="sv-detached" value="open" x-model="config.{{ svKey }}.state"><span>Open</span></label>
    <label><input type="radio" class="sr-only" name="sv-{{ svKey }}-state" form="sv-detached" value="collapsed" x-model="config.{{ svKey }}.state"><span>Collapsed</span></label>
    <label><input type="radio" class="sr-only" name="sv-{{ svKey }}-state" form="sv-detached" value="off" x-model="config.{{ svKey }}.state"><span>Hidden</span></label>
</div>
