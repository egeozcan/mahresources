{% extends "/layouts/base.tpl" %}

{% block contentModifier %} content--editor-nav{% endblock %}

{% block sidebarLabel %}On this page{% endblock %}

{# Before the sidebar in the tab order: base.tpl renders this block ahead of the content grid. #}
{% block topSkiplinks %}
<nav aria-label="Skip links">
<a href="#editor-details-h" class="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:p-4 focus:bg-white focus:text-amber-700">Skip to the editor</a>
</nav>
{% endblock %}

{% block sidebar %}
{% include "/partials/form/templateEditorNav.tpl" %}
{% endblock %}

{% block body %}
{% if queryValues.error.0 %}
<div class="mb-4 rounded-md bg-red-50 border border-red-200 p-4" role="alert" data-testid="form-error-banner">
  <p class="text-sm font-medium text-red-800"><strong>Could not save:</strong> {{ queryValues.error.0 }}</p>
</div>
{% endif %}
{% if resourceCategory.ID && schemaConflicts && schemaConflicts.TotalConflicts > 0 %}
<div class="mb-4 border border-amber-200 border-l-4 border-l-amber-500 rounded-r-md bg-amber-50 p-3 text-sm text-amber-950" role="status" data-testid="carrier-edit-conflict-notice">
  {{ schemaConflicts.TotalConflicts }} existing resource{% if schemaConflicts.TotalConflicts != 1 %}s{% endif %} currently conflict with this resource category's concrete schema.
  <a href="/resourceCategory?id={{ resourceCategory.ID }}" class="font-medium underline decoration-amber-400 hover:decoration-amber-900 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">View conflicts</a>.
</div>
{% endif %}
{% if resourceCategory.ID && queryValues.loadRevision.0 %}
<p id="revision-preload-status" role="status" data-testid="revision-preload-status" class="mb-4 border-l-4 border-t-4 border-green-700 bg-green-50 p-3 text-sm text-green-900">Loading revision #{{ queryValues.loadRevision.0 }}. The form is locked until it arrives.</p>
<noscript><p class="mb-4 text-sm">Loading a revision needs JavaScript. <a href="/resourceCategory/edit?id={{ resourceCategory.ID }}">Open the editor without it</a>.</p></noscript>
{% endif %}
<form id="template-editor-form" class="space-y-2" method="post" action="/v1/resourceCategory"{% if resourceCategory.ID && queryValues.loadRevision.0 %} inert aria-busy="true" data-revision-locked{% endif %}>
    {% if resourceCategory.ID %}
    <input type="hidden" value="{{ resourceCategory.ID }}" name="ID">
    {% endif %}
    {% if resourceCategory.ID %}
    <p class="text-sm"><a href="/resourceCategory/revisions?id={{ resourceCategory.ID }}" data-testid="template-history-link" class="text-amber-700 underline decoration-amber-300 hover:decoration-amber-700 rounded focus:outline-hidden focus:ring-2 focus:ring-amber-600">View template history</a></p>
    {% endif %}

    <section id="editor-details" aria-labelledby="editor-details-h">
        <h2 id="editor-details-h" tabindex="-1" class="text-lg font-semibold font-mono text-stone-900 border-b border-stone-300 pb-1 mt-10 mb-4 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Details</h2>
        {% include "/partials/form/createFormTextInput.tpl" with stacked=true title="Name" name="name" value=resourceCategory.Name required=true %}
        {% include "/partials/form/createFormMarkdownInput.tpl" with stacked=true title="Description" name="Description" value=resourceCategory.Description shortcodes=true previewUrl="/v1/resourceCategory/previewDescription" previewId=resourceCategory.ID %}
        {% include "/partials/form/createFormTextareaInput.tpl" with stacked=true title="Auto-Detect Rules" name="AutoDetectRules" value=resourceCategory.AutoDetectRules big=true %}
    </section>

    {% include "/partials/form/templateBundleTools.tpl" with carrier="resourceCategory" editing=resourceCategory.ID %}

    {% with tpEntityType="resource" tpPreviewPath="/v1/resourceCategory/previewTemplate" tpGeneratePath="/v1/resourceCategory/generateTemplate" tpApiPrefix="/v1/resourceCategory" tpCarrierId=resourceCategory.ID %}
    <section id="editor-templates" aria-labelledby="editor-templates-h" class="space-y-2" x-data="{ showTemplateDocs: false }">
        <h2 id="editor-templates-h" tabindex="-1" class="text-lg font-semibold font-mono text-stone-900 border-b border-stone-300 pb-1 mt-10 mb-4 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Templates</h2>

        <div class="text-sm text-stone-600">
            <p>Each slot renders one part of a page against one <b>resource</b>, so <code class="bg-stone-100 px-1 rounded">[meta]</code> and <code class="bg-stone-100 px-1 rounded">[property]</code> read that resource (the list and form slots and the table cell header read the category). Clear a replacement and save to restore the default. Its CSS still applies across the page until you clear it too.</p>
            <button type="button"
                    @click="showTemplateDocs = !showTemplateDocs"
                    class="mt-1 text-sm text-amber-700 hover:text-amber-900 font-mono flex items-center gap-1 cursor-pointer"
                    :aria-expanded="showTemplateDocs.toString()"
                    aria-controls="rc-template-docs-panel">
                <svg :class="showTemplateDocs && 'rotate-90'" class="w-4 h-4 transition-transform" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7"/>
                </svg>
                Reference
            </button>
        </div>

        <div x-show="showTemplateDocs" x-collapse id="rc-template-docs-panel"
             class="text-sm text-stone-600 bg-white border border-stone-200 rounded-md p-4 space-y-3 font-sans">
            {% if docsLinksEnabled %}
            <div class="flex flex-wrap gap-3 text-sm" data-testid="template-docs-links">
                <a href="{{ docsURL("features/custom-templates") }}" target="_blank" rel="noopener" class="text-amber-700 hover:text-amber-900 underline">Custom templates docs</a>
                <a href="{{ docsURL("features/shortcodes") }}" target="_blank" rel="noopener" class="text-amber-700 hover:text-amber-900 underline">Shortcodes docs</a>
                <a href="{{ docsURL("features/meta-schemas") }}" target="_blank" rel="noopener" class="text-amber-700 hover:text-amber-900 underline">Meta schemas docs</a>
            </div>
            {% endif %}
            <div>
                <h3 class="font-semibold text-stone-700">Shortcodes</h3>
                <p class="text-xs text-stone-600 mt-1">Type <code class="bg-stone-100 px-1 rounded">[</code> in any template editor for autocomplete; hover a shortcode for its full attribute list.</p>
                <div class="mt-1 space-y-3 text-xs">
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[meta path="dotted.path"]</code>
                        &mdash; render a metadata field value. Renders an element by default (schema-aware, optionally editable); add <code class="bg-stone-100 px-1 rounded">inline="true"</code> for the bare value, which is what an HTML attribute needs.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">path</b> (required) dot-notation into Meta JSON
                            &middot; <b class="text-stone-500">inline</b>="true" render the bare value instead of the element &mdash; the only form usable inside an HTML attribute
                            &middot; <b class="text-stone-500">editable</b>="true" show edit button (ignored with inline)
                            &middot; <b class="text-stone-500">hide-empty</b>="true" hide when absent
                            &middot; <b class="text-stone-500">default</b>="text" fallback when the value is missing
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            With <b class="text-stone-500">inline</b>: <b class="text-stone-500">format</b>="date|relative|currency|plural|&hellip;" a <a href="#value-formats-ref" class="underline">value format</a>
                            &middot; <b class="text-stone-500">layout</b>="Jan 2, 2006"
                            &middot; <b class="text-stone-500">raw</b>="true" skip HTML escaping (never inside an attribute &mdash; an unescaped quote closes it early)
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            Inline emits the stored value, not the element's rendering of it. The display rules the
                            element applies do not apply here: a labeled enum renders its stored value and not its
                            label, a boolean renders
                            <code class="bg-stone-100 px-1 rounded">true</code>/<code class="bg-stone-100 px-1 rounded">false</code>
                            and not Yes/No, and an <code class="bg-stone-100 px-1 rounded">x-display</code> renderer does
                            not run. That is what the mode is for:
                            <code class="bg-stone-100 px-1 rounded">data-status="[meta path='status' inline='true']"</code>
                            has to carry the key a CSS rule or a script was written against, not a label an operator can
                            rename in the schema. Use the element form where you want the label.
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            Escaping keeps the value inside a <i>quoted</i> attribute and no further. It does not make a
                            <code class="bg-stone-100 px-1 rounded">javascript:</code> value safe as a whole
                            <code class="bg-stone-100 px-1 rounded">href</code>, survive an
                            <code class="bg-stone-100 px-1 rounded">on*</code> handler, contain a value in an unquoted
                            attribute, or stop CSS injection in <code class="bg-stone-100 px-1 rounded">style</code>.
                            The editor warns on those four. Metadata is written by anyone who can edit the entity.
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[meta path="status"]
[meta path="camera.model" editable="true"]
[meta path="location.city" hide-empty="true"]
[meta path="camera.iso" default="Auto"]
&lt;div class="flex gap-4"&gt;
  &lt;strong&gt;Camera:&lt;/strong&gt; [meta path="camera.model"]
  &lt;strong&gt;ISO:&lt;/strong&gt; [meta path="camera.iso" hide-empty="true"]
&lt;/div&gt;
&lt;a href="/x/[meta path='slug' inline='true']" title="[meta path='blurb' inline='true']"&gt;in an attribute&lt;/a&gt;
[meta path="published" inline="true" format="date"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[datetime path="event.start" editable="true"]</code>
                        &mdash; display/edit a date or time Meta field, preserving its format and offset.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">layout</b>="January 2, 2006 at 15:04" custom display
                            &middot; <b class="text-stone-500">input-layout</b>="02/01/2006" custom storage format
                            &middot; invalid values display unchanged; editing starts at the schema default.
                        </span>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[pills path="priority" editable="true"]</code>
                        &mdash; pill selector from a schema enum; override with <code>options='["Low","Medium","High"]'</code>. Selection saves immediately.
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[property path="FieldName"]</code>
                        &mdash; render a struct field of the resource. Output is HTML-escaped by default.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">path</b> (required) field name or dot path (e.g. <span class="font-mono">Owner.Name</span>)
                            &middot; <b class="text-stone-500">raw</b>="true" skip HTML escaping &mdash; the value then becomes real markup, and whoever can edit the entity chooses it, so use it only where the field is authored by someone you would trust with this template
                            &middot; <b class="text-stone-500">format</b>="date|relative|currency|plural|&hellip;" a <a href="#value-formats-ref" class="underline">value format</a>
                            &middot; <b class="text-stone-500">layout</b>="Jan 2, 2006" custom time layout
                            &middot; <b class="text-stone-500">default</b>="text" fallback when empty
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            Fields: <span class="font-mono">ID, Name, Description, CreatedAt, UpdatedAt, OriginalName, ContentType, FileSize, Width, Height, ResourceCategoryId, OwnerId, Meta</span>
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[property path="Name"]
[property path="OriginalName"]
[property path="FileSize" format="filesize"]
&lt;span class="text-stone-600"&gt;[property path="Width"]&times;[property path="Height"]&lt;/span&gt;</code></pre>
                    </div>
                    <div id="value-formats-ref">
                        <span class="font-medium text-stone-700">Value formats</span>
                        : <b class="text-stone-500">format</b>= on [property], [meta inline], [item] and [mrql value=]; the number formats also on [calc]. Each brings its own attributes. A value the format cannot read renders unchanged; in [calc] it renders default=.
                        <br><span class="text-stone-600 ml-4">
                            Time: <span class="font-mono">date datetime time</span> (<b class="text-stone-500">tz</b>)
                            &middot; <span class="font-mono">unix</span> (<b class="text-stone-500">unit</b>=s|ms, <b class="text-stone-500">tz</b>, <b class="text-stone-500">layout</b>)
                            &middot; <span class="font-mono">relative</span> 3 days ago (<b class="text-stone-500">precision</b>)
                            &middot; <span class="font-mono">age</span>
                            &middot; <span class="font-mono">duration</span> 1h 30m (<b class="text-stone-500">unit</b>, <b class="text-stone-500">style</b>=short|long|clock, <b class="text-stone-500">precision</b>)
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            Numbers: <span class="font-mono">number grouped percent</span> (<b class="text-stone-500">decimals</b>, <b class="text-stone-500">thousands</b>, <b class="text-stone-500">point</b>)
                            &middot; <span class="font-mono">currency</span> (<b class="text-stone-500">code</b>=EUR, <b class="text-stone-500">symbol</b>, <b class="text-stone-500">position</b>=after)
                            &middot; <span class="font-mono">compact</span> 1.2K
                            &middot; <span class="font-mono">ordinal</span> 2nd
                            &middot; <span class="font-mono">plural</span> (<b class="text-stone-500">one</b>, <b class="text-stone-500">other</b>, <b class="text-stone-500">zero</b>)
                            &middot; <span class="font-mono">pad</span> (<b class="text-stone-500">width</b>)
                            &middot; <span class="font-mono">filesize</span>
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            Text: <span class="font-mono">yesno</span> (<b class="text-stone-500">yes</b>, <b class="text-stone-500">no</b>)
                            &middot; <span class="font-mono">upper lower title</span>
                            &middot; <span class="font-mono">truncate</span> (<b class="text-stone-500">length</b>, <b class="text-stone-500">ellipsis</b>)
                            &middot; <span class="font-mono">initials</span> (<b class="text-stone-500">max</b>)
                            &middot; <span class="font-mono">host</span> (<b class="text-stone-500">www</b>=keep)
                            &middot; <span class="font-mono">list</span> (<b class="text-stone-500">sep</b>, <b class="text-stone-500">last</b>, <b class="text-stone-500">max</b>, <b class="text-stone-500">more</b>)
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[meta path="published_at" inline="true" format="unix" layout="Jan 2, 2006"]
[property path="UpdatedAt" format="relative"]
[meta path="price" inline="true" format="currency" code="EUR" position="after"]
[meta path="photo_count" inline="true" format="plural" one="photo" zero="No photos"]
[property path="Tags" format="list" max="3" last=" and "]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[excerpt words="30" more="Read more"]</code>
                        &mdash; a short plain-text preview of the resource's Description. Markdown, HTML, mentions and shortcodes are stripped (nothing in it runs), and the text is cut at a word boundary with an ellipsis. Always escaped. Never runs a query: put it inside [mrql] or [using] to preview a related entity.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">words</b>="1&ndash;200" (default 30)
                            &middot; <b class="text-stone-500">field</b>="Name" another string field instead
                            &middot; <b class="text-stone-500">path</b>="meta.path" a Meta string instead
                            &middot; <b class="text-stone-500">more</b>="Read more" link to the resource when the text was cut (not inside an attribute)
                            &middot; <b class="text-stone-500">default</b>="text" when there is nothing to show
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[excerpt words="25" more="Read more"]
[excerpt path="summary" words="15" default="No summary"]
&lt;span title="[excerpt words='25']"&gt;[property path="Name"]&lt;/span&gt;</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[calc expr="…"]</code>
                        &mdash; compute a number from <span class="font-mono">meta.path</span>, numeric fields (<span class="font-mono">property.Field</span>) and, inside [each], <span class="font-mono">item</span> / <span class="font-mono">item.path</span>. Operators <span class="font-mono">+ - * / %</span> and parentheses; functions <span class="font-mono">min max abs round coalesce</span>. Renders bare, escaped text, so it also works in quoted attributes. Never runs a query.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">decimals</b>="0&ndash;10"
                            &middot; <b class="text-stone-500">format</b>="number|grouped|percent" or a number <a href="#value-formats-ref" class="underline">value format</a> (currency, compact, duration, &hellip;)
                            &middot; <b class="text-stone-500">default</b>="text" when a value is missing or not a number, or on division by zero
                            &middot; only keys of ASCII letters, digits and _, not starting with a digit, can be referenced
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[calc expr="property.Width * property.Height / 1000000" decimals="2"]
[calc expr="meta.qty * meta.unit_price * (1 - coalesce(meta.discount, 0))" decimals="2" default="not set"]
&lt;meter min="0" max="1" value="[calc expr='meta.spent / meta.budget' default='0']" aria-label="Budget used"&gt;[calc expr='meta.spent / meta.budget' format='percent' decimals='0' default='unknown']&lt;/meter&gt;</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[mrql query='...']</code>
                        &mdash; inline MRQL query results.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">query</b> or <b class="text-stone-500">saved</b> (one required) MRQL expression or saved query name
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">format</b>=table|list|compact|custom
                            &middot; <b class="text-stone-500">limit</b>=20
                            &middot; <b class="text-stone-500">buckets</b>=5 (for GROUP BY)
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            with format="table": <b class="text-stone-500">columns</b>="name, startDate, meta.status, owner, tags.count" (MRQL fields)
                            &middot; <b class="text-stone-500">labels</b>="Task, Due" (headers by position)
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[mrql query='type = resource AND tags = "photos"']
[mrql query='type = note AND created > -7d' format="table" limit="10"]
[mrql query='type = note' format="table" columns="name, startDate, owner" labels="Task, Due, Client"]
[mrql query='type = resource AND contentType ~ "image/*"' format="list" limit="5"]
[mrql query='type = group AND category = 3 GROUP BY meta.status' buckets="10"]
[mrql saved="recent-uploads" format="compact"]
[mrql query='type = resource' value="total"]
[mrql query='type = resource AND meta.client = $this.meta.client AND id != $this.id' scope="global"]</code></pre>
                        <p class="mt-1 text-stone-600">
                            <code class="bg-stone-100 px-1 rounded">$this.id</code>, <code class="bg-stone-100 px-1 rounded">$this.name</code>, <code class="bg-stone-100 px-1 rounded">$this.owner</code>, <code class="bg-stone-100 px-1 rounded">$this.category</code> (both IDs) and <code class="bg-stone-100 px-1 rounded">$this.meta.path</code>
                            in a query are values of the resource this renders for. With no value the result is empty.
                            They also work in [conditional mrql=] and [using query=].
                        </p>
                        <p class="mt-1 text-stone-600">
                            <b class="text-stone-500">value</b>="total" prints the number of matches; "count" stops at <b class="text-stone-500">limit</b>.
                            <b class="text-stone-500">limit</b> replaces a LIMIT in the query.
                            <b class="text-stone-500">pager</b>="true" adds Previous and Next buttons, with <b class="text-stone-500">limit</b> results per page.
                        </p>
                        <p class="mt-1 text-stone-600">
                            <b class="text-stone-500">scope</b>=entity|parent|root|global
                            &mdash; filter to a group subtree. Default: <code class="bg-stone-100 px-1 rounded">entity</code> (owning group).
                            An explicit <code class="bg-stone-100 px-1 rounded">SCOPE</code> clause in the query takes precedence.
                            Nests up to 10 levels deep inside Custom MRQL Result templates.
                        </p>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[conditional path="..." eq="..."]…[/conditional]</code>
                        &mdash; render the inner content only when a condition holds. Test a <b class="text-stone-500">path</b> (Meta), <b class="text-stone-500">field</b> (struct field), <b class="text-stone-500">mrql</b> result count or, inside [each] and [relations], the current element (<b class="text-stone-500">item</b>), with an operator, or a <b class="text-stone-500">tag</b> by name without one.
                        <br><span class="text-stone-600 ml-4">
                            Operators: <span class="font-mono">eq neq gt lt gte lte in contains matches before after on empty not-empty</span>
                            &middot; <b class="text-stone-500">combine</b>="all"|"any" (AND / OR)
                            &middot; add <b class="text-stone-500">[elseif …]</b> / <b class="text-stone-500">[else]</b> branches
                            &middot; numbered suffixes (<span class="font-mono">path2, eq2…</span>) add conditions
                            <br><b class="text-stone-500">before</b>, <b class="text-stone-500">after</b> and <b class="text-stone-500">on</b> compare dates: <span class="font-mono">today yesterday tomorrow -7d +2w -6m +1y 2026-05-01</span>; before and after also take <span class="font-mono">now</span> and <span class="font-mono">2026-05-01T14:00</span>
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[conditional path="rating" not-empty="true"]
  Rated: [meta path="rating"]
[/conditional]
[conditional path="tier" eq="gold"]Gold[elseif path="tier" eq="silver"]Silver[else]Basic[/conditional]
[conditional tag="urgent"]Urgent[/conditional] [conditional tag="paid"][else]Open[/conditional]
[conditional path="due" before="today"]Overdue[elseif path="due" on="today"]Due today[/conditional]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[each path="arrayPath"]…[item]…[/each]</code>
                        &mdash; iterate an array in Meta, rendering the block once per element. Reference the element with <code class="bg-stone-100 px-1 rounded">[item]</code> (<code class="bg-stone-100 px-1 rounded">[item path="field"]</code> for objects, <code class="bg-stone-100 px-1 rounded">[item index="true"]</code> for its 1-based position). An optional <code class="bg-stone-100 px-1 rounded">[else]</code> branch renders when the array is empty.
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[each path="ingredients"]
  &lt;li&gt;[item path="name"] &mdash; [item path="qty" default="?"][conditional item="optional" eq="true"] (optional)[/conditional]&lt;/li&gt;
[else]
  &lt;li&gt;No items&lt;/li&gt;
[/each]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[relations]</code>
                        &mdash; the entities linked to this resource: its groups and notes, as nested lists with one run per kind, each a link to the entity at the far end. A resource has no typed relations or linked resources; those kinds render a comment. Use it, not [mrql], to list linked entities. As a block, each entry renders the body, where [item] reads <span class="font-mono">Kind Type EntityType EntityID EntityName EntityCategory EntityMeta.path</span>; wrap the body in [using type-item="EntityType" id-item="EntityID"] to read the far entity in full. One page-query budget unit per kind listed.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">kind</b>="typed|links|groups|resources|notes" (links)
                            &middot; <b class="text-stone-500">type</b>="exact type name" (typed only)
                            &middot; <b class="text-stone-500">direction</b>="out|in" (out)
                            &middot; <b class="text-stone-500">limit</b>="1–100" (20)
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[relations]
[relations kind="notes"]
  &lt;a href="/note?id=[item path='EntityID']"&gt;[item path="EntityName"]&lt;/a&gt; [item path="EntityMeta.status"]
[else]No notes[/relations]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[stats metric="..."]</code>
                        &mdash; render a direct, subtree, or association statistic for a group (target a group with <code class="bg-stone-100 px-1 rounded">[using type="group" ...]</code>). Supports numeric formats such as <span class="font-mono">format="filesize"</span> and <span class="font-mono">format="grouped"</span>.
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[using type="group" id-property="OwnerId"][stats metric="tree_resources" format="grouped"] resources[/using]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[link to="self"]</code>
                        &mdash; resolve a detail-page URL. Inline it renders just the URL; as a block it wraps its content in an anchor.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">to</b>="self|owner|root|category"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>&lt;a href="[link]" class="underline"&gt;[property path="Name"]&lt;/a&gt;
[link to="owner"]Back to group[/link]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[partial name="kebab-name"]</code>
                        &mdash; expand a reusable Template Partial by name, rendered with the current entity so its own shortcodes resolve here. Manage these under Template Partials.
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[partial name="status-badge"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[lazy]…[/lazy]</code>
                        &mdash; defer the inner content: it renders on the server only when the block scrolls into view, keeping expensive shortcodes (especially [mrql]) out of the initial page load. Ideal for per-card slots on long lists.
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[lazy][mrql query='type = "resource"' format="list"][/lazy]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[details summary="…"]…[/details]</code>
                        &mdash; a keyboard- and screen-reader-accessible disclosure; the inner content renders on the server only the first time it is opened.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">summary</b>="label" &nbsp; <b class="text-stone-500">open</b>="true|false"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[details summary="Nutrition"][meta path="calories"] kcal[/details]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[tabs]…[/tabs]</code>
                        &mdash; alternative sections in one place, as an accessible tab set: each [tab label="…"]…[/tab] directly inside it is one tab, and the first is open on load. Put lazy="true" on later tabs holding [mrql] or a gallery: they render on the server only when first opened. Without JavaScript the tabs show stacked under their labels.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">label</b>="name of the tab list" &middot; on [tab]: <b class="text-stone-500">label</b>="…" <b class="text-stone-500">lazy</b>="true|false"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[tabs label="Views"]
[tab label="Overview"][property path="Description"][/tab]
[tab label="Files" lazy="true"][mrql query='type = "resource"' format="list"][/tab]
[/tabs]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[inspect]</code>
                        &mdash; authoring aid for the live preview: a collapsed panel listing the Meta paths, entity fields and, at the top level of an [each] body, the element's [item] paths available at that point, each with a copyable shortcode. Renders nothing outside the preview.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">path</b>="project.budget" limits the Meta section to one subtree
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[inspect]
[inspect path="project"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[adjacent]</code>
                        &mdash; Previous and Next links to this entity's siblings in creation order: the same owner (or none) and the same category, or with series="true" the other members of a resource's Series. Only siblings the viewer may see are linked; with none it renders nothing. One page-query budget unit each, so prefer CustomHeader or CustomSidebar.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">series</b>="true|false" (resources only)
                            &middot; <b class="text-stone-500">label</b>="accessible name of the navigation landmark"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[adjacent]
[adjacent series="true" label="Pages"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[similar]</code>
                        &mdash; thumbnails of the resources that look like this one (stored perceptual-hash pairs), nearest first, each with a Duplicate or Similar badge, its distance and a Compare link. Renders nothing when there are none. Resources only; one page-query budget unit, so prefer CustomSidebar, CustomLightbox or CustomDetailFooter.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">max-distance</b>="0–11"
                            &middot; <b class="text-stone-500">limit</b>="1–24" (8)
                            &middot; <b class="text-stone-500">size</b>="sm|md|lg"
                            &middot; <b class="text-stone-500">label</b>="caption and accessible name"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[similar]
[similar max-distance="2" limit="12" size="sm" label="Possible duplicates"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[thumbnail]</code>
                        &mdash; the preview picture of the current resource, with its name as alt text. The size is a height and the width follows the picture. No link of its own: wrap it in [link]. It also works in the preview replacement slots.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">size</b>="sm|md|lg" (48, 96 or 200 px high)
                            &middot; <b class="text-stone-500">height</b>="16–1024"
                            &middot; <b class="text-stone-500">alt</b>="alt text; empty for decoration"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[link][thumbnail size="lg"][/link]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[gallery]</code>
                        &mdash; the images a query finds in the owner group and everything below it, in square tiles that open in the lightbox, which steps through this gallery only. One page-query budget unit. A resource has no images of its own, so query is required here.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">query</b>="MRQL finding resources"
                            &middot; <b class="text-stone-500">scope</b>="entity|parent|root|global|id" (with query)
                            &middot; <b class="text-stone-500">limit</b>="1–60" (12)
                            &middot; <b class="text-stone-500">size</b>="sm|md|lg"
                            &middot; <b class="text-stone-500">label</b>="accessible name"
                            &middot; <b class="text-stone-500">default</b>="text when empty"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[gallery query="type = resource" label="From the same group"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[calendar]</code>
                        &mdash; one month as a grid (Monday first) of the entities an MRQL filter matches, placed by a date field: each day's count, a link to that day's list and up to 3 linked titles, with Prev/Next buttons that change the month in place. One page-query budget unit (two for a month of more than 100), so prefer CustomSidebar or CustomHeader to a per-card slot.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">mrql</b>="filter with one type = …" (required)
                            &middot; <b class="text-stone-500">date</b>="created|updated|meta.path" (created)
                            &middot; <b class="text-stone-500">month</b>="current|YYYY-MM"
                            &middot; <b class="text-stone-500">scope</b>="global|parent|root|ID"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[calendar mrql='type = "resource"' date="created" scope="parent"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[pivot]</code>
                        &mdash; a cross-tab of two fields over the entities an MRQL filter matches: a count (or a sum) in each cell, with row, column and grand totals, and each count linking to the MRQL page for exactly that cell. One aggregated query and one page-query budget unit, so prefer CustomHeader or CustomSidebar to a per-card slot.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">query</b>="filter with one type = &hellip;" (required)
                            &middot; <b class="text-stone-500">rows</b>, <b class="text-stone-500">cols</b>="meta.path|field|owner|tags|created.year" (required)
                            &middot; <b class="text-stone-500">value</b>="count|sum" with <b class="text-stone-500">field</b>
                            &middot; <b class="text-stone-500">scope</b>="global|parent|root|ID"
                            &middot; <b class="text-stone-500">max-rows</b>="1&ndash;50" (20)
                            &middot; <b class="text-stone-500">max-cols</b>="1&ndash;20" (10)
                            &middot; <b class="text-stone-500">rows-label</b>, <b class="text-stone-500">cols-label</b>, <b class="text-stone-500">caption</b>
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[pivot query="type = resource" rows="contentType" cols="created.year" scope="parent"]
[pivot query="type = resource" rows="contentType" cols="owner" value="sum" field="fileSize" scope="parent"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[chart]</code>
                        &mdash; plot grouped MRQL results as bars, a line for date buckets or a histogram for BIN. Use CustomHeader or CustomSidebar. Hover, tap or use the arrow keys to inspect values. Choose another aggregate under Measure or open Data table for every returned row.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">query</b>="inline MRQL with one GROUP BY key and at least one numeric aggregate" (required)
                            &middot; <b class="text-stone-500">title</b>="plain text" (Chart)
                            &middot; <b class="text-stone-500">scope</b>="entity|parent|root|global|ID" (entity)
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[chart title="Files by type" query="type = resource GROUP BY contentType COUNT() SUM(fileSize) AS bytes ORDER BY count DESC, contentType ASC"]
[chart title="File sizes" query="type = resource GROUP BY BIN(fileSize, 5mb) COUNT() ORDER BY bin_fileSize"]
[chart title="Uploads" query="type = resource GROUP BY created.month COUNT() ORDER BY created.month"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[reload]</code>
                        &mdash; a button that re-renders content in place, without navigating. It refreshes the innermost [lazy], [details] or [autorefresh] block around it, or the whole custom-content slot when it sits outside both. Self-closing renders a circular-arrow icon; wrap a body to use that as the button face instead.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">label</b>="accessible name"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[lazy][reload label="Refresh tasks"][mrql query='type = "note"' format="list"][/lazy]
[reload]Refresh[/reload]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[autorefresh]…[/autorefresh]</code>
                        &mdash; re-renders its body in place whenever an inline editor ([meta], [pills] or [datetime] with editable) saves this entity, or saves anything inside the block. Wrap only what depends on the edited values: an editor inside the body closes when it refreshes. Share pages and the live preview render it once.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">on</b>="edit"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[pills path="status" editable="true"]
[autorefresh][conditional path="status" eq="done"]Done[/conditional][/autorefresh]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[action plugin="…" name="…"]</code>
                        &mdash; a button that runs a plugin action (mah.action) on this entity as the person who clicks it, with the action's confirmation first. When the run succeeds it refreshes the [autorefresh] blocks for this entity and the one it sits in. Renders nothing for viewers who cannot run the action, in Descriptions under login, on share pages and in the live preview.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">plugin</b>="name" &nbsp; <b class="text-stone-500">name</b>="action id" &nbsp; <b class="text-stone-500">label</b>="button text" &nbsp; <b class="text-stone-500">confirm</b>="question" &nbsp; <b class="text-stone-500">param-&lt;name&gt;</b>="value"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[action plugin="fal-ai" name="upscale" label="Upscale (Topaz)" param-model="topaz"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[using type="group" id="…"]…[else]…[/using]</code>
                        &mdash; render the body with another group, resource or note as the entity, so every shortcode inside reads that entity. Name the target with exactly one source. An optional <code class="bg-stone-100 px-1 rounded">[else]</code> branch renders when there is no target or you cannot see it.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">id</b>="42" &nbsp; <b class="text-stone-500">id-path</b>="meta.path" &nbsp; <b class="text-stone-500">id-prop</b>="OwnerId" &nbsp; <b class="text-stone-500">rel</b>="owner|root" &nbsp; <b class="text-stone-500">query</b>="MRQL" &nbsp; <b class="text-stone-500">type</b>="group|resource|note"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[using rel="owner"]
  &lt;a href="[link]"&gt;[property path="Name"]&lt;/a&gt;: [meta path="status" inline="true"]
[else]
  No owner
[/using]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[comment]…[/comment]</code>
                        &mdash; comment out part of the template. The server removes everything inside before any shortcode runs, so none of it is rendered. An HTML comment still runs its shortcodes and is sent to the browser. Comments nest; the opener accepts attributes such as reason="…" and ignores them; it ends at its first ] and fits on one line.
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[comment reason="old sidebar"]
  &lt;aside&gt;[mrql query='type = "note"' format="list"]&lt;/aside&gt;
[/comment]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[plugin:name:shortcode attr="val"]</code>
                        &mdash; render a plugin-provided shortcode. See each plugin's docs page for available shortcodes.
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[plugin:meta-editors:star-rating path="rating"]
[plugin:meta-editors:slider path="progress" min="0" max="100"]</code></pre>
                    </div>
                </div>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">HTML &amp; Styling</h3>
                <p class="text-xs">Use static inline text for replacement titles. For example, <code>[meta path="status" inline="true" default="Draft"] · [property path="Name"]</code>. Detail Preview and Card Preview also require static content. Put interactive widgets in a description or above the image in Preview.</p>
                <p class="text-xs">Style your HTML with <a href="https://tailwindcss.com/docs" target="_blank" rel="noopener" class="text-amber-700 hover:text-amber-900 underline">Tailwind CSS</a> utility classes or the slot’s CSS.</p>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Alpine.js</h3>
                <p class="text-xs">
                    An <code class="bg-stone-100 px-1 rounded">entity</code> variable with the full resource object is available at render time, e.g.
                    <code class="bg-stone-100 px-1 rounded">x-text="entity.Name"</code> or
                    <code class="bg-stone-100 px-1 rounded">x-show="entity.Meta?.status"</code>.
                </p>
            </div>
        </div>

        {% include "/partials/form/templatePreviewContext.tpl" %}
        {% include "/partials/form/templateBundleGenerate.tpl" with carrier="resourceCategory" %}
        <div class="space-y-1" x-data="templateSlotGroups" data-testid="template-slot-groups">
            <p id="editor-tab-help" class="mt-6 text-sm text-stone-600">In a code editor, Tab indents. Press Escape, then Tab, to leave it.</p>
            <div class="flex flex-wrap items-center gap-2 mt-2">
                <button type="button" @click="expandAll()" class="inline-flex items-center px-2 py-1 text-xs font-mono font-medium text-stone-700 bg-white border border-stone-300 rounded hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 cursor-pointer">Expand all</button>
                <button type="button" @click="collapseAll()" class="inline-flex items-center px-2 py-1 text-xs font-mono font-medium text-stone-700 bg-white border border-stone-300 rounded hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 cursor-pointer">Collapse all</button>
                <p class="sr-only" role="status" data-testid="template-slots-status" x-text="status"></p>
            </div>

            <h3 id="editor-group-detail" tabindex="-1" class="text-xs font-mono font-semibold uppercase tracking-wider text-stone-700 mt-6 mb-2 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Detail page</h3>
            <div class="space-y-1">
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomHeader" label="Header" title="Custom Header" hint="Top of the detail page" description="Top of the resource detail page, above the description" group="Detail page" value=resourceCategory.CustomHeader cssValue=resourceCategory.CustomHeaderCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomDetailTitle" label="Detail Title" title="Custom Detail Title" hint="Replaces the page heading" description="Replaces the page heading. The pencil still edits the saved name. Use inline text such as <code>[meta path=&quot;status&quot; inline=&quot;true&quot;]</code> without links, widgets or Alpine directives." group="Detail page" value=resourceCategory.CustomDetailTitle cssValue=resourceCategory.CustomDetailTitleCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomDetailDescription" label="Detail Description" title="Custom Detail Description" hint="Replaces the description on the detail page" description="Replaces the description on the detail page. Use Edit to change the stored description." group="Detail page" value=resourceCategory.CustomDetailDescription cssValue=resourceCategory.CustomDetailDescriptionCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomDetailBody" label="Detail Body" title="Custom Detail Body" hint="In the main column, before the built-in lists" description="In the main column of the resource detail page, below the description and the schema fields and above the Metadata panel." group="Detail page" value=resourceCategory.CustomDetailBody cssValue=resourceCategory.CustomDetailBodyCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomSidebar" label="Sidebar" title="Custom Sidebar" hint="The detail page sidebar" description="The resource detail page sidebar, and the lightbox panel unless Custom Lightbox is set" group="Detail page" value=resourceCategory.CustomSidebar cssValue=resourceCategory.CustomSidebarCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomSidebarFooter" label="Sidebar Footer" title="Custom Sidebar Footer" hint="The last thing in the detail page sidebar" description="At the bottom of the resource detail page sidebar, below every built-in and plugin section. Not in the lightbox." group="Detail page" value=resourceCategory.CustomSidebarFooter cssValue=resourceCategory.CustomSidebarFooterCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomPreview" label="Preview" title="Custom Preview" hint="Adds content above the detail preview" description="Use this space for a PDF, audio player or embed. It stays visible when Preview Image is off. To replace the image itself, use Detail Preview." group="Detail page" value=resourceCategory.CustomPreview cssValue=resourceCategory.CustomPreviewCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomDetailPreview" label="Detail Preview" title="Custom Detail Preview" hint="Replaces the image in the sidebar" description="Replaces the sidebar image when Preview Image is on. The link still opens the file or lightbox. Use static artwork or text without links, widgets or Alpine directives." group="Detail page" value=resourceCategory.CustomDetailPreview cssValue=resourceCategory.CustomDetailPreviewCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomRelatedEntities" label="Related Entities" title="Custom Related Entities" hint="Replaces the Notes and Groups panels" description="Replaces the Notes and Groups panels of the resource detail page. Series, Similar Resources and Versions stay. Add your own heading. Section Config still decides whether the panels show: the slot renders while at least one of the two is on" group="Detail page" value=resourceCategory.CustomRelatedEntities cssValue=resourceCategory.CustomRelatedEntitiesCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomDetailFooter" label="Detail Footer" title="Custom Detail Footer" hint="Bottom of the detail page" description="Bottom of the resource detail page, below every built-in section" group="Detail page" value=resourceCategory.CustomDetailFooter cssValue=resourceCategory.CustomDetailFooterCSS %}
            </div>

            <h3 id="editor-group-cards" tabindex="-1" class="text-xs font-mono font-semibold uppercase tracking-wider text-stone-700 mt-6 mb-2 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Cards and previews</h3>
            <div class="space-y-1">
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomCardTitle" label="Card Title" title="Custom Card Title" hint="Replaces the linked name on cards" description="The card already links to the detail page. Use readable inline text, such as <code>[property path=&quot;Name&quot;]</code>. Leave out links, widgets and Alpine directives." group="Cards and previews" value=resourceCategory.CustomCardTitle cssValue=resourceCategory.CustomCardTitleCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomCardDescription" label="Card Description" title="Custom Card Description" hint="Replaces the description on list and panel cards" description="Replaces the description even when the stored text is empty. Summary and Panel Summary remain separate." group="Cards and previews" value=resourceCategory.CustomCardDescription cssValue=resourceCategory.CustomCardDescriptionCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomSummary" label="Summary" title="Custom Summary" hint="On cards in lists, under the title" description="On resource cards in list views, below the title" group="Cards and previews" value=resourceCategory.CustomSummary cssValue=resourceCategory.CustomSummaryCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomAvatar" label="Avatar" title="Custom Avatar" hint="Appears next to the resource category" description="Shown next to the category name on resource cards. Use Card Preview to replace the thumbnail." group="Cards and previews" value=resourceCategory.CustomAvatar cssValue=resourceCategory.CustomAvatarCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomHoverCard" label="Hover Card" title="Custom Hover Card" hint="Shown when hovering a link; falls back to Summary" description="The small card shown when a resource link is hovered. <b>Falls back to Custom Summary when empty</b>, so set it only when hover should differ from the list card" group="Cards and previews" value=resourceCategory.CustomHoverCard cssValue=resourceCategory.CustomHoverCardCSS usesSummary=true %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomPanelSummary" label="Panel Summary" title="Custom Panel Summary" hint="Cards in other pages' panels; falls back to Summary" description="Replaces Custom Summary on resource cards inside another entity's detail page panels, such as a parent group's Own Entities and Related Entities. <b>Falls back to Custom Summary when empty</b>. List pages, the dashboard, MRQL results and hover cards never use it" group="Cards and previews" value=resourceCategory.CustomPanelSummary cssValue=resourceCategory.CustomPanelSummaryCSS usesSummary=true %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomCardFooter" label="Card Footer" title="Custom Card Footer" hint="The last thing on cards, below the tags" description="At the bottom of resource cards in lists, detail page panels and the dashboard, below the tags. It renders once per card, so keep queries out of it" group="Cards and previews" value=resourceCategory.CustomCardFooter cssValue=resourceCategory.CustomCardFooterCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomCalendarEntry" label="Calendar Entry" title="Custom Calendar Entry" hint="Replaces the linked name on a day of the calendar view" description="One resource on a day of the calendar view. It replaces the whole entry, its link included, so link to the resource yourself: <code>&lt;a href=&quot;/resource?id=[property path=&quot;ID&quot;]&quot;&gt;[property path=&quot;Name&quot;]&lt;/a&gt;</code>. A day is narrow and shows three entries, so keep it to a line or two" group="Cards and previews" value=resourceCategory.CustomCalendarEntry cssValue=resourceCategory.CustomCalendarEntryCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomCardPreview" label="Card Preview" title="Custom Card Preview" hint="Replaces the thumbnail on cards" description="Replaces the thumbnail on list and panel cards when Preview Image is on. The link still opens the file or lightbox. Use static artwork or text without links, widgets or Alpine directives." group="Cards and previews" value=resourceCategory.CustomCardPreview cssValue=resourceCategory.CustomCardPreviewCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomLightbox" label="Lightbox" title="Custom Lightbox" hint="Beside the file in the lightbox" description="The lightbox details panel, which is dark and narrow. <b>Falls back to Custom Sidebar when empty</b>" group="Cards and previews" value=resourceCategory.CustomLightbox cssValue=resourceCategory.CustomLightboxCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomCell" label="Table Cell" title="Custom Table Cell" hint="The cell in table views" description="One extra cell per row in the resources details table, added only when the list is filtered to exactly this category. Output the cell body, not a <code>&lt;td&gt;</code>" group="Cards and previews" value=resourceCategory.CustomCell cssValue=resourceCategory.CustomCellCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomCellHeader" label="Table Cell Header" title="Custom Table Cell Header" hint="The heading of the Table Cell column" description="The column heading above Table Cell, which otherwise reads “Custom”. Rendered against the category itself, not a resource. Use readable inline text without links, widgets or Alpine directives. Does nothing while Table Cell is empty" group="Cards and previews" value=resourceCategory.CustomCellHeader cssValue=resourceCategory.CustomCellHeaderCSS %}
            </div>

            <h3 id="editor-group-lists" tabindex="-1" class="text-xs font-mono font-semibold uppercase tracking-wider text-stone-700 mt-6 mb-2 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">List pages</h3>
            <p class="text-xs text-stone-600 mb-2">Rendered against the category itself, not a resource: <code class="bg-stone-100 px-1 rounded">[property path="Name"]</code> is the category name, <code class="bg-stone-100 px-1 rounded">[meta]</code> is empty, and <code class="bg-stone-100 px-1 rounded">[mrql]</code> runs at global scope.</p>
            <div class="space-y-1">
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomListHeader" label="List Header" title="Custom List Header" hint="Above results filtered to this category" description="Above the results on resource list pages filtered to exactly this category" group="List pages" value=resourceCategory.CustomListHeader cssValue=resourceCategory.CustomListHeaderCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomListFooter" label="List Footer" title="Custom List Footer" hint="Below those results" description="Below the results on the same pages, above the pager" group="List pages" value=resourceCategory.CustomListFooter cssValue=resourceCategory.CustomListFooterCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomListEmpty" label="List Empty" title="Custom List Empty" hint="Replaces the message when nothing matches" description="Replaces “No resources match these filters.” on the same pages when the list is empty. The Clear filters link stays" group="List pages" value=resourceCategory.CustomListEmpty cssValue=resourceCategory.CustomListEmptyCSS %}
            </div>

            <h3 id="editor-group-forms" tabindex="-1" class="text-xs font-mono font-semibold uppercase tracking-wider text-stone-700 mt-6 mb-2 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Forms</h3>
            <p class="text-xs text-stone-600 mb-2">Rendered against the category itself, not a resource, as the list slots are.</p>
            <div class="space-y-1">
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomFormGuide" label="Form Guide" title="Custom Form Guide" hint="Above the form that creates or edits a resource" description="Instructions above the create and edit forms of a resource, shown while this category is chosen in the form" group="Forms" value=resourceCategory.CustomFormGuide cssValue=resourceCategory.CustomFormGuideCSS %}
            </div>

            <h3 id="editor-group-queries" tabindex="-1" class="text-xs font-mono font-semibold uppercase tracking-wider text-stone-700 mt-6 mb-2 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Query results and pickers</h3>
            <div class="space-y-1">
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomMRQLResult" label="MRQL Result" title="Custom MRQL Result" hint="Each result of an [mrql] query" description="Server-rendered template for a resource of this category in <code>[mrql]</code> results; Alpine directives are not available" group="Query results and pickers" value=resourceCategory.CustomMRQLResult cssValue=resourceCategory.CustomMRQLResultCSS %}
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomEntityPickerResult" label="Entity Picker Result" title="Entity Picker Result" hint="Each result in entity pickers" description="Content of one resource result in the entity picker. Leave empty for the default card. The host owns selection controls; use shortcodes, not Alpine directives." group="Query results and pickers" value=resourceCategory.CustomEntityPickerResult cssValue=resourceCategory.CustomEntityPickerResultCSS cssDescription="Global styles loaded with shared CustomCSS in the picker. Target .entity-picker-result to avoid affecting other page content." %}
            </div>

            <h3 id="editor-group-styling" tabindex="-1" class="text-xs font-mono font-semibold uppercase tracking-wider text-stone-700 mt-6 mb-2 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Shared styling</h3>
            <div class="space-y-1">
            {% include "/partials/form/templateSlotCluster.tpl" with slot="CustomCSS" label="Shared CSS" title="Custom CSS" hint="Styles every slot above" description="CSS injected as a <code>&lt;style&gt;</code> block on every page that shows one of this category's templates: the detail page, its cards anywhere, hover cards, the lightbox, list slots, form guides, and MRQL result cards. Styles every slot above" group="Shared styling" value=resourceCategory.CustomCSS cssOnly=true %}
            </div>
        </div>
    </section>
    {% include "/partials/form/slotHistoryDialog.tpl" %}
    {% endwith %}

    <section id="editor-metadata" aria-labelledby="editor-metadata-h" class="scroll-mt-12">
        <h2 id="editor-metadata-h" tabindex="-1" class="text-lg font-semibold font-mono text-stone-900 border-b border-stone-300 pb-1 mt-10 mb-4 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Metadata</h2>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Meta JSON Schema" name="MetaSchema" value=resourceCategory.MetaSchema mode="json" id="rcMetaSchemaTextarea" generate=true stacked=true genLabel="Meta schema" labelAction="/partials/form/schemaEditorModal.tpl" textareaId="rcMetaSchemaTextarea" %}

        {% include "/partials/form/metadataIndexes.tpl" with metadataIndexes=resourceCategory.MetadataIndexes %}
    </section>


    <section id="editor-layout" aria-labelledby="editor-layout-h">
        <h2 id="editor-layout-h" tabindex="-1" class="text-lg font-semibold font-mono text-stone-900 border-b border-stone-300 pb-1 mt-10 mb-4 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Section visibility</h2>
        {% include "/partials/sectionConfigForm.tpl" with sectionConfigValue=resourceCategory.SectionConfig sectionConfigType="resource" %}
    </section>

    {% include "/partials/form/createFormSubmit.tpl" %}
</form>
{% endblock %}
