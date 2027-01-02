{# One month of a list, each entity on the day of one of its dates: with        #}
{# entity= (note, group or resource) and calendar= (calendarView, from           #}
{# calendarPage). Everything here is a link or a GET form, so the address holds  #}
{# the whole view. The month is an ordered list of days that CSS lays out as     #}
{# weeks, and as an agenda of the days that have items where it is narrow.       #}
<section id="calendar" class="calendar-view" aria-labelledby="calendar-title">
    <div class="calendar-view-bar">
        <h2 id="calendar-title" class="calendar-view-title">{{ calendar.MonthName }}</h2>
        <nav class="calendar-view-nav" aria-label="Calendar months">
            {% if calendar.Previous %}<a href="{{ calendar.Previous.URL }}#calendar"><span aria-hidden="true">&larr;</span> <span class="sr-only">Previous month, </span>{{ calendar.Previous.Name }}</a>{% endif %}
            <a href="{{ calendar.TodayURL }}#calendar">Today</a>
            {% if calendar.Next %}<a href="{{ calendar.Next.URL }}#calendar"><span class="sr-only">Next month, </span>{{ calendar.Next.Name }} <span aria-hidden="true">&rarr;</span></a>{% endif %}
        </nav>
        <form
            class="calendar-view-form"
            method="get"
            action="/{{ entity }}s/calendar#calendar"
            aria-label="Month and date of the calendar"
            x-data="calendarDate({ date: '{{ calendar.Date|escapejs }}', keysUrl: '/v1/{{ entity }}s/meta/keys' })"
        >
            {% for p in calendar.Params %}<input type="hidden" name="{{ p.Name }}" value="{{ p.Value }}">{% endfor %}
            <input type="hidden" name="calendarDate" value="{{ calendar.Date }}" :value="value">
            <span class="calendar-view-field"><label for="calendar-date">Date</label>
                <select id="calendar-date" x-model="choice" autocomplete="off">
                    {% for option in calendar.Dates %}<option value="{{ option.Value }}"{% if option.Value == calendar.Date %} selected{% endif %}>{{ option.Name }}</option>{% endfor %}
                    <optgroup label="Metadata">
                        {% for option in calendar.MetaDates %}<option value="{{ option.Value }}"{% if option.Value == calendar.Date %} selected{% endif %}>{{ option.Name }}</option>{% endfor %}
                        <option value="other">Other key…</option>
                    </optgroup>
                </select>
            </span>
            <template x-if="other">
                <span class="calendar-view-field"><label for="calendar-meta-key">Metadata key</label>
                    <input id="calendar-meta-key" type="text" x-model="key" required autocomplete="off" autocapitalize="off" spellcheck="false" list="calendar-meta-keys">
                    <datalist id="calendar-meta-keys">
                        <template x-for="k in keys" :key="k"><option :value="k"></option></template>
                    </datalist>
                </span>
            </template>
            <span class="calendar-view-field"><label for="calendar-month">Month</label>
                <input id="calendar-month" type="month" name="calendarMonth" value="{{ calendar.Month }}" min="1000-01" max="9999-12" pattern="\d{4}-\d{2}" placeholder="YYYY-MM" required autocomplete="off">
            </span>
            <button type="submit">Show</button>
        </form>
    </div>

    {% if calendar.Error %}<p class="calendar-view-error" role="alert">{{ calendar.Error }}</p>{% endif %}

    {% if !mrqlError && calendar.Total == 0 %}
        {% if totalCount == 0 %}
            {% include "/partials/listEmpty.tpl" with label=entity|add:"s" createUrl="/"|add:entity|add:"/new" %}
        {% else %}
            <p class="calendar-view-empty">
                No {{ entity }}s in {{ calendar.MonthName }} by “{{ calendar.DateName }}”.
                {% if calendar.Earlier %}<a href="{{ calendar.Earlier.URL }}#calendar">Earlier: {{ calendar.Earlier.Name }}</a>{% endif %}
                {% if calendar.Later %}<a href="{{ calendar.Later.URL }}#calendar">Later: {{ calendar.Later.Name }}</a>{% endif %}
                {% if !calendar.Earlier && !calendar.Later %}No {{ entity }} in this list has that date.{% endif %}
            </p>
        {% endif %}
    {% elif !mrqlError %}
        <p class="calendar-view-total">{{ calendar.Total }} {{ entity }}{{ calendar.Total|pluralize }} by “{{ calendar.DateName }}”</p>
    {% endif %}

    <div class="calendar-view-weekdays" aria-hidden="true"><span>Mon</span><span>Tue</span><span>Wed</span><span>Thu</span><span>Fri</span><span>Sat</span><span>Sun</span></div>
    <ol class="calendar-view-days" aria-labelledby="calendar-title">
        {% for day in calendar.Days %}
        <li class="calendar-view-day{% if day.Count == 0 %} calendar-view-day--empty{% endif %}"{% if forloop.First %} style="--calendar-first-column: {{ calendar.Offset }}"{% endif %}{% if day.Today %} aria-current="date"{% endif %} data-calendar-day="{{ day.Date }}">
            <div class="calendar-view-day-head">
                <time datetime="{{ day.Date }}"><span class="calendar-view-number" aria-hidden="true">{{ day.Number }}</span><span class="calendar-view-name">{{ day.Name }}</span></time>
                {% if day.Count %}<a class="calendar-view-count" href="{{ day.URL }}">{{ day.Count }} {{ entity }}{{ day.Count|pluralize }}<span class="sr-only"> on {{ day.Name }}</span></a>{% else %}<span class="sr-only">, no {{ entity }}s</span>{% endif %}
            </div>
            {% if day.Count %}
            <ul class="calendar-view-entries">
                {% for entry in day.Entries %}
                <li class="calendar-view-entry wrap-anywhere">
                    {% if entity == "note" %}{% include "/partials/calendarEntry.tpl" with slotEntity=entry carrier=entry.NoteType %}{% elif entity == "group" %}{% include "/partials/calendarEntry.tpl" with slotEntity=entry carrier=entry.Category %}{% else %}{% include "/partials/calendarEntry.tpl" with slotEntity=entry carrier=entry.ResourceCategory %}{% endif %}
                </li>
                {% endfor %}
            </ul>
            {% if day.More %}<a class="calendar-view-more" href="{{ day.URL }}">+{{ day.More }} more<span class="sr-only"> on {{ day.Name }}</span></a>{% endif %}
            {% endif %}
        </li>
        {% endfor %}
    </ol>
</section>
