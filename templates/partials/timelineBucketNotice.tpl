{# The timeline bar a list was drilled down from (#242). The bar travels as    #}
{# TimelineBucket/TimelineBucketStart/TimelineBucketEnd, which no sidebar      #}
{# field shows, so say what narrows the list and offer it without the bar.    #}
{# timelineBucket comes from StaticTemplateCtx (timelineBucketNotice).         #}
{% if timelineBucket %}
<p class="mb-4 text-sm text-stone-700" data-timeline-bucket-notice>
    Showing only the items {% if timelineBucket.updated %}updated{% else %}created{% endif %}
    from <time datetime="{{ timelineBucket.start }}">{{ timelineBucket.start }}</time>
    up to <time datetime="{{ timelineBucket.end }}">{{ timelineBucket.end }}</time> (UTC, end excluded), one timeline bar.
    <a href="{{ timelineBucket.clearUrl }}" class="text-amber-700 hover:text-amber-900 underline">Remove the timeline bar</a>
</p>
{% endif %}
