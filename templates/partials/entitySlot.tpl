{# One entity-bound template slot in its own Alpine scope: with slot= (the slot's stored text), slotEntity= (the group, note or resource) and slotClass= (a hook for CustomCSS). A slot that is empty or only spaces emits nothing, so a page does not carry another copy of the entity for it. #}
{% if slot|wordcount %}
<div class="{{ slotClass }} wrap-anywhere" x-data="{ entity: {{ slotEntity|json }} }">
    {% process_shortcodes slot slotEntity %}
</div>
{% endif %}
