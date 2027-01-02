{# One entity on a day of the calendar view: with slotEntity=, carrier= (its category or type) and entity= (note, group or resource). CustomCalendarEntry replaces all of it, its link included; a blank one leaves the linked name. #}
{% if carrier.CustomCalendarEntry|wordcount %}
{% custom_css slotEntity %}
{% include "/partials/entitySlot.tpl" with slot=carrier.CustomCalendarEntry slotClass="custom-calendar-entry" %}
{% else %}
<a class="calendar-view-link" href="/{{ entity }}?id={{ slotEntity.ID }}">{{ slotEntity.Name }}</a>
{% endif %}
