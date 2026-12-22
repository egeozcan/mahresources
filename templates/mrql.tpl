{% extends "/layouts/base.tpl" %}

{% block body %}
<div x-data="mrqlEditor()" x-cloak class="space-y-4">

    {# ── Editor Section ─────────────────────────────────────────────── #}
    <section aria-label="MRQL query editor">
        <div class="flex items-center justify-between mb-2">
            <h2 class="text-base font-semibold font-mono text-stone-800">Query</h2>
            <div class="flex items-center gap-2">
                <button type="button"
                        @click="showDocs = !showDocs"
                        class="text-sm text-amber-700 hover:text-amber-900 font-mono flex items-center gap-1 cursor-pointer"
                        :aria-expanded="showDocs.toString()"
                        aria-controls="mrql-docs-panel">
                    <svg :class="showDocs && 'rotate-90'" class="w-4 h-4 transition-transform" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7"/>
                    </svg>
                    Docs
                </button>
                {% if docsLinksEnabled %}
                <a href="{{ docsURL("features/mrql-reference") }}" target="_blank" rel="noopener" class="text-sm text-amber-700 hover:text-amber-900 font-mono underline">Full reference</a>
                {% endif %}
            </div>
        </div>

        {# Syntax help panel #}
        <div x-show="showDocs" x-collapse id="mrql-docs-panel"
             class="mb-4 text-sm text-stone-600 bg-stone-50 border border-stone-200 rounded-md p-4 space-y-3 font-sans">
            <div>
                <h3 class="font-semibold text-stone-700">Syntax Overview</h3>
                <p>MRQL queries filter entities using field-value conditions connected with <code class="bg-stone-200 px-1 rounded">AND</code> / <code class="bg-stone-200 px-1 rounded">OR</code>.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">name ~ "search term" AND tags = "important" [SCOPE id] [GROUP BY field [COUNT() SUM(f)]] ORDER BY created DESC LIMIT 20</pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Autocompletion</h3>
                <p class="text-xs">While you type a value, the editor offers the names in your library: tags, groups, categories, note types, content types, and Meta keys and values. Type <code class="bg-stone-200 px-1 rounded">tags = "va</code>, choose with the arrow keys and press Enter. <kbd>Ctrl+Space</kbd> opens the list. Meta suggestions come from the schemas and from recent items, so a rare key can be missing.</p>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Entity Types</h3>
                <p class="text-xs">Filter by entity type with <code class="bg-stone-200 px-1 rounded">type = resource|note|group</code>. Omit for cross-entity search.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND name ~ "photo"</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = note AND tags = "todo"</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Common Fields</h3>
                <p class="text-xs">
                    <code class="bg-stone-200 px-1 rounded">id</code>,
                    <code class="bg-stone-200 px-1 rounded">name</code>,
                    <code class="bg-stone-200 px-1 rounded">description</code>,
                    <code class="bg-stone-200 px-1 rounded">created</code>,
                    <code class="bg-stone-200 px-1 rounded">updated</code>,
                    <code class="bg-stone-200 px-1 rounded">tags</code>,
                    <code class="bg-stone-200 px-1 rounded">guid</code>,
                    <code class="bg-stone-200 px-1 rounded">meta.*</code>
                    &mdash; <code class="bg-stone-200 px-1 rounded">guid</code> is the stable unique identifier.
                </p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">name ~ "budget" AND created > -30d</pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Resource Fields</h3>
                <p class="text-xs">
                    <code class="bg-stone-200 px-1 rounded">groups</code> / <code class="bg-stone-200 px-1 rounded">group</code>,
                    <code class="bg-stone-200 px-1 rounded">owner</code>,
                    <code class="bg-stone-200 px-1 rounded">category</code>,
                    <code class="bg-stone-200 px-1 rounded">contentType</code>,
                    <code class="bg-stone-200 px-1 rounded">fileSize</code>,
                    <code class="bg-stone-200 px-1 rounded">width</code>,
                    <code class="bg-stone-200 px-1 rounded">height</code>,
                    <code class="bg-stone-200 px-1 rounded">originalName</code>,
                    <code class="bg-stone-200 px-1 rounded">hash</code>,
                    <code class="bg-stone-200 px-1 rounded">notes</code>
                </p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND contentType ~ "image/*" AND fileSize > 5mb</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Note Fields</h3>
                <p class="text-xs">
                    <code class="bg-stone-200 px-1 rounded">groups</code> / <code class="bg-stone-200 px-1 rounded">group</code>,
                    <code class="bg-stone-200 px-1 rounded">owner</code>,
                    <code class="bg-stone-200 px-1 rounded">noteType</code>,
                    <code class="bg-stone-200 px-1 rounded">resources</code>
                    &mdash; <code class="bg-stone-200 px-1 rounded">noteType</code> and <code class="bg-stone-200 px-1 rounded">category</code> match by name in quotes or by ID.
                </p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = note AND owner = "Project Alpha" AND noteType = "Meeting"</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Group Fields</h3>
                <p class="text-xs">
                    <code class="bg-stone-200 px-1 rounded">category</code>,
                    <code class="bg-stone-200 px-1 rounded">parent</code>,
                    <code class="bg-stone-200 px-1 rounded">children</code>,
                    <code class="bg-stone-200 px-1 rounded">ownResources</code>,
                    <code class="bg-stone-200 px-1 rounded">ownNotes</code>,
                    <code class="bg-stone-200 px-1 rounded">resources</code>,
                    <code class="bg-stone-200 px-1 rounded">notes</code>
                    &mdash; <code class="bg-stone-200 px-1 rounded">ownResources</code> and <code class="bg-stone-200 px-1 rounded">ownNotes</code> are the items in the group; <code class="bg-stone-200 px-1 rounded">resources</code> and <code class="bg-stone-200 px-1 rounded">notes</code> are only related to it.
                </p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = group AND ownResources IS EMPTY AND ownNotes IS EMPTY AND children IS EMPTY</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = group AND parent IS EMPTY</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Operators</h3>
                <p class="text-xs">
                    <code class="bg-stone-200 px-1 rounded">=</code> equal,
                    <code class="bg-stone-200 px-1 rounded">!=</code> not equal,
                    <code class="bg-stone-200 px-1 rounded">~</code> contains,
                    <code class="bg-stone-200 px-1 rounded">!~</code> not contains,
                    <code class="bg-stone-200 px-1 rounded">&gt;</code> <code class="bg-stone-200 px-1 rounded">&gt;=</code> <code class="bg-stone-200 px-1 rounded">&lt;</code> <code class="bg-stone-200 px-1 rounded">&lt;=</code> comparison,
                    <code class="bg-stone-200 px-1 rounded">IS EMPTY</code>,
                    <code class="bg-stone-200 px-1 rounded">IS NULL</code>,
                    <code class="bg-stone-200 px-1 rounded">IN ("a", "b")</code>.
                    All string comparisons are case-insensitive.
                </p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">name = "Report"</pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">fileSize > 1mb AND width >= 1920</pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Wildcards in <code class="bg-stone-200 px-1 rounded">~</code></h3>
                <p class="text-xs">Without wildcards, <code class="bg-stone-200 px-1 rounded">~</code> is a <strong>substring</strong> match: <code>contentType ~ "image"</code> matches <code>image/png</code>, <code>image/jpeg</code>, etc.
                Use <code class="bg-stone-200 px-1 rounded">*</code> (any characters) and <code class="bg-stone-200 px-1 rounded">?</code> (single character) for anchored patterns: <code>name ~ "project*"</code> matches only names starting with "project".
                A backslash makes the next character literal: <code>name ~ "\\*"</code> matches names containing <code>*</code>.</p>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Regex Match <span class="text-xs font-normal text-stone-400">(PostgreSQL only)</span></h3>
                <p class="text-xs"><code class="bg-stone-200 px-1 rounded">~*</code> / <code class="bg-stone-200 px-1 rounded">!~*</code> match a string or <code class="bg-stone-200 px-1 rounded">meta.*</code> field against a case-insensitive POSIX regular expression. The pattern is a real regex &mdash; <code class="bg-stone-200 px-1 rounded">*</code> and <code class="bg-stone-200 px-1 rounded">?</code> are quantifiers, not the wildcard shortcuts used by <code class="bg-stone-200 px-1 rounded">~</code>. Available on PostgreSQL deployments only; SQLite rejects these operators.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND name ~* "^IMG_[0-9]{4}"</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = note AND meta.code !~* "^draft-"</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Full-Text Search</h3>
                <p class="text-xs"><code class="bg-stone-200 px-1 rounded">TEXT ~ "words"</code> finds items whose name or description has every word, in any order. A <code class="bg-stone-200 px-1 rounded">*</code> at the end of a word matches the start of a word. Uses the full-text index when available, and looks for each word anywhere in the name or description otherwise.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">TEXT ~ "quarterly earnings"</pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = note AND TEXT ~ "action items" ORDER BY created DESC</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND TEXT ~ "report.pdf"</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND TEXT ~ "photogr*"</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Existence Checks</h3>
                <p class="text-xs"><code class="bg-stone-200 px-1 rounded">IS EMPTY</code> / <code class="bg-stone-200 px-1 rounded">IS NOT EMPTY</code> &mdash; empty string or null for scalar fields, no associations for relation fields.
                <code class="bg-stone-200 px-1 rounded">IS NULL</code> / <code class="bg-stone-200 px-1 rounded">IS NOT NULL</code> &mdash; true null check; missing <code class="bg-stone-200 px-1 rounded">meta.*</code> keys read as NULL.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND description IS EMPTY</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">meta.rating IS NOT NULL</pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Set Membership</h3>
                <p class="text-xs"><code class="bg-stone-200 px-1 rounded">IN (...)</code> / <code class="bg-stone-200 px-1 rounded">NOT IN (...)</code>. On relations a text is a name and a number an ID. Not supported on traversal chains/subfields (e.g. <code>owner.tags IN (...)</code> is invalid, but <code>tags IN (...)</code>, <code>groups IN (...)</code>, <code>notes IN (...)</code>, and <code>resources IN (...)</code> work). <code>children</code>, <code>owner</code>, and <code>parent</code> do not support <code>IN</code>.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">contentType IN ("image/png", "image/jpeg", "image/webp")</pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND NOT (tags IN ("draft", "archived"))</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Ranges (BETWEEN)</h3>
                <p class="text-xs"><code class="bg-stone-200 px-1 rounded">field BETWEEN lo AND hi</code> / <code class="bg-stone-200 px-1 rounded">field NOT BETWEEN lo AND hi</code> match an inclusive range. A day, month or year as the upper bound is included to its end. Bounds may be numbers (including file-size units), dates, relative dates, or date functions.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND fileSize BETWEEN 1mb AND 10mb</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND created BETWEEN -30d AND NOW()</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Boolean Logic</h3>
                <p class="text-xs"><code class="bg-stone-200 px-1 rounded">AND</code>, <code class="bg-stone-200 px-1 rounded">OR</code>, <code class="bg-stone-200 px-1 rounded">NOT</code> with parentheses. Precedence: NOT &gt; AND &gt; OR.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND (tags = "photo" OR tags = "video")</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND NOT tags = "archived"</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Days, Months and Years</h3>
                <p class="text-xs">A date without a time is the whole period: <code class="bg-stone-200 px-1 rounded">"2026-07-14"</code>, <code class="bg-stone-200 px-1 rounded">"2026-07"</code> or <code class="bg-stone-200 px-1 rounded">"2026"</code>. <code class="bg-stone-200 px-1 rounded">TODAY()</code>, <code class="bg-stone-200 px-1 rounded">YESTERDAY()</code> and <code class="bg-stone-200 px-1 rounded">TOMORROW()</code> name a day. <code class="bg-stone-200 px-1 rounded">THIS_</code>, <code class="bg-stone-200 px-1 rounded">LAST_</code> or <code class="bg-stone-200 px-1 rounded">NEXT_</code> before <code class="bg-stone-200 px-1 rounded">WEEK()</code>, <code class="bg-stone-200 px-1 rounded">MONTH()</code> or <code class="bg-stone-200 px-1 rounded">YEAR()</code> names a week (from Monday), month or year.</p>
                <p class="text-xs mt-1"><code class="bg-stone-200 px-1 rounded">=</code> during, <code class="bg-stone-200 px-1 rounded">!=</code> outside, <code class="bg-stone-200 px-1 rounded">&gt;=</code> since its start, <code class="bg-stone-200 px-1 rounded">&lt;</code> before it, <code class="bg-stone-200 px-1 rounded">&lt;=</code> through its end, <code class="bg-stone-200 px-1 rounded">&gt;</code> after its end.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND created = LAST_WEEK()</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND created &lt;= "2026-07"</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Relative Dates</h3>
                <p class="text-xs">
                    <code class="bg-stone-200 px-1 rounded">-Nd</code> days,
                    <code class="bg-stone-200 px-1 rounded">-Nw</code> weeks,
                    <code class="bg-stone-200 px-1 rounded">-Nm</code> months,
                    <code class="bg-stone-200 px-1 rounded">-Ny</code> years ago.
                    With <code class="bg-stone-200 px-1 rounded">+</code> they count from now: <code class="bg-stone-200 px-1 rounded">+7d</code>.
                </p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">created > -7d</pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">updated < -1y</pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = note AND endDate BETWEEN NOW() AND +7d</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Date Functions</h3>
                <p class="text-xs">
                    <code class="bg-stone-200 px-1 rounded">NOW()</code>,
                    <code class="bg-stone-200 px-1 rounded">START_OF_DAY()</code>,
                    <code class="bg-stone-200 px-1 rounded">START_OF_WEEK()</code>,
                    <code class="bg-stone-200 px-1 rounded">START_OF_MONTH()</code>,
                    <code class="bg-stone-200 px-1 rounded">START_OF_YEAR()</code>
                    are moments.
                    On <code class="bg-stone-200 px-1 rounded">meta.&lt;key&gt;</code> dates, <code class="bg-stone-200 px-1 rounded">NOW()</code> is the current time and the others are whole days.
                </p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = note AND meta.due &lt; NOW()</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">created >= START_OF_WEEK()</pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">created >= START_OF_YEAR() AND updated < START_OF_MONTH()</pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">File Size Units</h3>
                <p class="text-xs">
                    <code class="bg-stone-200 px-1 rounded">kb</code> (1,024),
                    <code class="bg-stone-200 px-1 rounded">mb</code> (1,048,576),
                    <code class="bg-stone-200 px-1 rounded">gb</code> (1,073,741,824)
                    &mdash; case-insensitive.
                </p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">fileSize > 10mb</pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">fileSize < 500kb</pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">String Escaping</h3>
                <p class="text-xs">Strings are double-quoted. Use <code class="bg-stone-200 px-1 rounded">\"</code> for a literal quote and <code class="bg-stone-200 px-1 rounded">\\</code> for a backslash.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">name = "O\"Brien"</pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">originalName = "C:\\Users\\me\\a.jpg"</pre>
                <p class="text-xs mt-1">In a <code class="bg-stone-200 px-1 rounded">~</code> pattern a literal <code>*</code>, <code>?</code> or backslash is escaped once more:</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">originalName ~ "C:\\\\Users\\\\*"</pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Traversal</h3>
                <p class="text-xs">Use dotted paths to filter by related group properties. Chain up to 8 parts. <code class="bg-stone-200 px-1 rounded">IN</code> is not supported on traversal chains (use <code class="bg-stone-200 px-1 rounded">=</code> or <code class="bg-stone-200 px-1 rounded">!=</code> instead). <code class="bg-stone-200 px-1 rounded">IS EMPTY</code> is not supported on traversal subfields like <code>owner.name IS EMPTY</code> (use the base field <code>owner IS EMPTY</code> instead).</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND owner.tags = "active"</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND owner.parent.name = "Acme Corp"</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Fields of Linked Items</h3>
                <p class="text-xs"><code class="bg-stone-200 px-1 rounded">notes.</code>, <code class="bg-stone-200 px-1 rounded">groups.</code> and <code class="bg-stone-200 px-1 rounded">resources.</code> test a field of the items linked to a row; on groups, <code class="bg-stone-200 px-1 rounded">ownResources.</code> and <code class="bg-stone-200 px-1 rounded">ownNotes.</code> test the items in the group. One linked item that matches is enough. A negated condition means that none matches. Two conditions may be met by two different linked items. Only for filters; sort by <code class="bg-stone-200 px-1 rounded">notes.count</code>.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND notes.noteType = "Meeting"</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = note AND resources.contentType ~ "image/*"</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Recursive Traversal</h3>
                <p class="text-xs"><code class="bg-stone-200 px-1 rounded">ancestors.&lt;field&gt;</code> and <code class="bg-stone-200 px-1 rounded">descendants.&lt;field&gt;</code> match any group above or below in the hierarchy, at any depth. They take exactly one group leaf field and are <strong>strict</strong> &mdash; they exclude the item's own group, so combine with <code class="bg-stone-200 px-1 rounded">owner.</code> / <code class="bg-stone-200 px-1 rounded">parent.</code> to include it. Not supported with <code class="bg-stone-200 px-1 rounded">IN</code>, <code class="bg-stone-200 px-1 rounded">IS EMPTY</code>, <code class="bg-stone-200 px-1 rounded">ORDER BY</code>, or <code class="bg-stone-200 px-1 rounded">GROUP BY</code>.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND ancestors.name = "Archive"</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = group AND descendants.tags = "wip"</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Relation Counts</h3>
                <p class="text-xs">Compare the number of related entities with <code class="bg-stone-200 px-1 rounded">&lt;relation&gt;.count</code> and <code class="bg-stone-200 px-1 rounded">=</code>, <code class="bg-stone-200 px-1 rounded">!=</code>, <code class="bg-stone-200 px-1 rounded">&gt;</code>, <code class="bg-stone-200 px-1 rounded">&gt;=</code>, <code class="bg-stone-200 px-1 rounded">&lt;</code>, <code class="bg-stone-200 px-1 rounded">&lt;=</code> against a non-negative integer. Works on <code class="bg-stone-200 px-1 rounded">tags</code>, <code class="bg-stone-200 px-1 rounded">groups</code>, <code class="bg-stone-200 px-1 rounded">notes</code>, <code class="bg-stone-200 px-1 rounded">resources</code>, <code class="bg-stone-200 px-1 rounded">ownResources</code>, <code class="bg-stone-200 px-1 rounded">ownNotes</code>, and <code class="bg-stone-200 px-1 rounded">children</code>; also valid in ORDER BY. <code class="bg-stone-200 px-1 rounded">owner</code> and <code class="bg-stone-200 px-1 rounded">parent</code> are single references &mdash; use <code class="bg-stone-200 px-1 rounded">IS NULL</code> instead.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND tags.count = 0</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = group AND ownResources.count >= 100 ORDER BY ownResources.count DESC</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Perceptual Similarity</h3>
                <p class="text-xs"><code class="bg-stone-200 px-1 rounded">SIMILAR TO resource(&lt;id&gt;)</code> matches resources visually similar to the given resource (resources only; needs a numeric ID). Add <code class="bg-stone-200 px-1 rounded">WITHIN &lt;0&ndash;11&gt;</code> to tighten the maximum distance (2 &approx; near-duplicates; default 10). <code class="bg-stone-200 px-1 rounded">ORDER BY distance ASC</code> sorts nearest first and requires exactly one <code class="bg-stone-200 px-1 rounded">SIMILAR TO</code>.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND SIMILAR TO resource(42) ORDER BY distance ASC</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND SIMILAR TO resource(42) WITHIN 2 ORDER BY distance ASC LIMIT 20</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Cross-Entity Queries</h3>
                <p class="text-xs">Omit <code class="bg-stone-200 px-1 rounded">type</code> to search resources, notes, and groups simultaneously. Only common fields (<code class="bg-stone-200 px-1 rounded">id</code>, <code class="bg-stone-200 px-1 rounded">name</code>, <code class="bg-stone-200 px-1 rounded">description</code>, <code class="bg-stone-200 px-1 rounded">created</code>, <code class="bg-stone-200 px-1 rounded">updated</code>, <code class="bg-stone-200 px-1 rounded">tags</code>) are valid &mdash; entity-specific fields will be rejected. GROUP BY requires an explicit <code class="bg-stone-200 px-1 rounded">type</code>. ORDER BY is limited to <code class="bg-stone-200 px-1 rounded">name</code>, <code class="bg-stone-200 px-1 rounded">created</code>, <code class="bg-stone-200 px-1 rounded">updated</code>.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">name ~ "budget*" LIMIT 30</pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto">tags = "urgent" LIMIT 50</pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Scope to a Group Subtree</h3>
                <p class="text-xs"><code class="bg-stone-200 px-1 rounded">SCOPE &lt;id&gt;</code> or <code class="bg-stone-200 px-1 rounded">SCOPE "name"</code> restricts results to a group and all of its descendants. It comes after the filter expression and before <code class="bg-stone-200 px-1 rounded">GROUP BY</code> / <code class="bg-stone-200 px-1 rounded">ORDER BY</code>.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND tags = "photo" SCOPE 5</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = note SCOPE "Field Work" ORDER BY created DESC</code></pre>
                <p class="text-xs mt-1">Inside the filter, <code class="bg-stone-200 px-1 rounded">scope</code> tests the same thing with <code class="bg-stone-200 px-1 rounded">=</code>, <code class="bg-stone-200 px-1 rounded">!=</code>, <code class="bg-stone-200 px-1 rounded">IN</code> and <code class="bg-stone-200 px-1 rounded">NOT IN</code>. <code class="bg-stone-200 px-1 rounded">scope != "Trash"</code> also matches items that no group owns.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND scope != "Trash"</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = note AND scope IN ("Work", "Home")</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">ORDER BY / LIMIT / OFFSET</h3>
                <p class="text-xs">Sort by scalar or <code class="bg-stone-200 px-1 rounded">meta.*</code> fields. Relation and traversal fields are not sortable. Multiple ORDER BY columns supported. In bucketed GROUP BY, ORDER BY applies within each bucket.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource ORDER BY created DESC LIMIT 20</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = note ORDER BY updated ASC, name ASC LIMIT 50 OFFSET 100</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Random &amp; Relevance Ordering</h3>
                <p class="text-xs"><code class="bg-stone-200 px-1 rounded">ORDER BY RANDOM()</code> returns rows in random order &mdash; a random sample when paired with <code class="bg-stone-200 px-1 rounded">LIMIT</code>. It takes no direction and cannot be combined with GROUP BY.
                <code class="bg-stone-200 px-1 rounded">ORDER BY RANK</code> sorts by full-text relevance (most relevant first); it requires exactly one <code class="bg-stone-200 px-1 rounded">TEXT ~</code> predicate, a single entity type, and no GROUP BY.</p>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = resource AND tags.count = 0 ORDER BY RANDOM() LIMIT 10</code></pre>
                <pre class="bg-stone-100 p-2 rounded mt-1 overflow-x-auto"><code data-mrql-example>type = note AND TEXT ~ "invoice" ORDER BY RANK</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">GROUP BY</h3>
                <p class="text-xs">Group results by field values. Requires <code class="bg-stone-200 px-1 rounded">type = ...</code>. Two modes:</p>
                <p class="text-xs mt-1"><strong>Aggregated</strong> (with functions) &mdash; returns computed rows:
                    <code class="bg-stone-200 px-1 rounded">COUNT()</code>,
                    <code class="bg-stone-200 px-1 rounded">SUM(field)</code>,
                    <code class="bg-stone-200 px-1 rounded">AVG(field)</code>,
                    <code class="bg-stone-200 px-1 rounded">MIN(field)</code>,
                    <code class="bg-stone-200 px-1 rounded">MAX(field)</code>, plus the statistics functions below
                </p>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource GROUP BY contentType COUNT() SUM(fileSize)</code></pre>
                <p class="text-xs mt-1"><strong>Bucketed</strong> (no functions) &mdash; returns entities organized into groups. LIMIT applies per bucket.</p>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource GROUP BY contentType LIMIT 5</code></pre>
                <p class="text-xs mt-1">Group by any scalar field, <code class="bg-stone-200 px-1 rounded">meta.*</code>, <code class="bg-stone-200 px-1 rounded">tags</code>, <code class="bg-stone-200 px-1 rounded">owner</code>, <code class="bg-stone-200 px-1 rounded">parent</code>, or traversal paths like <code class="bg-stone-200 px-1 rounded">owner.name</code>, <code class="bg-stone-200 px-1 rounded">owner.meta.key</code>.</p>
                <p class="text-xs mt-1"><strong>HAVING</strong> filters aggregated buckets, or the single row of a summary, by aggregate conditions (it needs at least one aggregate, grouped or summary; plain fields belong in the filter expression before the aggregates). Combine conditions with <code class="bg-stone-200 px-1 rounded">AND</code> / <code class="bg-stone-200 px-1 rounded">OR</code> / <code class="bg-stone-200 px-1 rounded">NOT</code>.</p>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource GROUP BY hash COUNT() HAVING COUNT() > 1 ORDER BY count DESC</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource GROUP BY tags COUNT() HAVING SUM(fileSize) > 1gb AND COUNT() >= 10</code></pre>
                <p class="text-xs mt-1"><strong>Date buckets</strong> group datetime fields by period: <code class="bg-stone-200 px-1 rounded">created.day</code>, <code class="bg-stone-200 px-1 rounded">created.week</code> (Monday start), <code class="bg-stone-200 px-1 rounded">created.month</code>, <code class="bg-stone-200 px-1 rounded">created.year</code> (same for <code class="bg-stone-200 px-1 rounded">updated</code>). Only valid in GROUP BY and its ORDER BY &mdash; use date ranges in the filter expression. When grouping by a relation, COUNT() counts join rows; grouping by two relations at once multiplies counts.</p>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = note GROUP BY created.month COUNT() ORDER BY created.month ASC</code></pre>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Statistics</h3>
                <p class="text-xs">Aggregates written after the filter, with no GROUP BY, summarise the whole filtered set in one row (<code class="bg-stone-200 px-1 rounded">type = ...</code> is required). The same functions work in a GROUP BY.</p>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource AND contentType ~ "image/*" COUNT() AVG(fileSize) MEDIAN(fileSize) STDDEV(fileSize)</code></pre>
                <p class="text-xs mt-1">Functions: <code class="bg-stone-200 px-1 rounded">COUNT(field)</code>, <code class="bg-stone-200 px-1 rounded">COUNT(DISTINCT field)</code>, <code class="bg-stone-200 px-1 rounded">MEDIAN</code>, <code class="bg-stone-200 px-1 rounded">PERCENTILE(field, p)</code>, <code class="bg-stone-200 px-1 rounded">IQR</code>, <code class="bg-stone-200 px-1 rounded">STDDEV</code> and <code class="bg-stone-200 px-1 rounded">VARIANCE</code> (sample, n-1), <code class="bg-stone-200 px-1 rounded">STDDEV_POP</code> and <code class="bg-stone-200 px-1 rounded">VARIANCE_POP</code> (population), <code class="bg-stone-200 px-1 rounded">PERCENT()</code>, <code class="bg-stone-200 px-1 rounded">PERCENT(field)</code>, <code class="bg-stone-200 px-1 rounded">COUNT_IF(condition)</code>, <code class="bg-stone-200 px-1 rounded">PERCENT_IF(condition)</code>. Arguments are numeric fields, <code class="bg-stone-200 px-1 rounded">meta.key</code> or <code class="bg-stone-200 px-1 rounded">tags.count</code>-style relation counts. Percentiles interpolate linearly (like PostgreSQL <code class="bg-stone-200 px-1 rounded">percentile_cont</code>); <code class="bg-stone-200 px-1 rounded">MEDIAN</code> is the 50th. NULLs and non-numeric meta values are skipped. With no rows, counts are 0 and everything else is NULL.</p>
                <p class="text-xs mt-1"><code class="bg-stone-200 px-1 rounded">AS name</code> after an aggregate names its column, for <code class="bg-stone-200 px-1 rounded">ORDER BY</code> and the chart:</p>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource GROUP BY contentType COUNT() PERCENTILE(fileSize, 90) AS p90 ORDER BY p90 DESC</code></pre>
                <p class="text-xs mt-1"><code class="bg-stone-200 px-1 rounded">BIN(field, width)</code> is a GROUP BY key for histograms; <code class="bg-stone-200 px-1 rounded">fileSize</code> accepts <code class="bg-stone-200 px-1 rounded">kb</code>, <code class="bg-stone-200 px-1 rounded">mb</code>, <code class="bg-stone-200 px-1 rounded">gb</code> widths. <code class="bg-stone-200 px-1 rounded">GROUP BY tags.count</code> is the exact distribution. Date buckets are UTC.</p>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource GROUP BY BIN(fileSize, 5mb) COUNT()</code></pre>
                <p class="text-xs mt-1"><code class="bg-stone-200 px-1 rounded">PERCENT()</code> is a group's share of all rows; <code class="bg-stone-200 px-1 rounded">PERCENT_IF(condition)</code> is the share of the group's own rows that meet the condition.</p>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource GROUP BY contentType COUNT() PERCENT_IF(tags IS EMPTY) AS untagged_pct ORDER BY untagged_pct DESC</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource COUNT() MEDIAN(fileSize) HAVING COUNT() &gt;= 30</code></pre>
                <p class="text-xs mt-1">A result grouped by one key gets a chart above the table: a time series for a date key, a histogram for a <code class="bg-stone-200 px-1 rounded">BIN</code> key, bars for any other key. Tab to the chart, then use the arrow keys, Home, End and Escape. <strong>Dark chart</strong> switches the chart to a dark palette.</p>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Examples</h3>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto"><code data-mrql-example>type = resource AND contentType ~ "image" AND fileSize > 1MB</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = note AND tags = "todo" ORDER BY updated DESC</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1">name ~ "project" AND created > -30d</pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource AND tags IS EMPTY AND created >= START_OF_WEEK()</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource AND contentType IN ("image/png", "image/jpeg") AND width >= 1920</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource GROUP BY contentType COUNT() ORDER BY count DESC</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource GROUP BY meta.source COUNT() SUM(fileSize)</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource GROUP BY hash COUNT() HAVING COUNT() > 1 ORDER BY count DESC</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource AND notes IS EMPTY AND created > -30d</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = group AND ownResources.count >= 100 ORDER BY ownResources.count DESC</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = note GROUP BY created.month COUNT() ORDER BY created.month ASC</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1">TEXT ~ "quarterly review" LIMIT 30</pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource AND SIMILAR TO resource(42) WITHIN 2 ORDER BY distance ASC</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource AND created BETWEEN -30d AND NOW() ORDER BY RANDOM() LIMIT 10</code></pre>
                <pre class="bg-stone-100 p-2 rounded overflow-x-auto mt-1"><code data-mrql-example>type = resource AND ancestors.name = "Archive" AND contentType ~ "image/*"</code></pre>
            </div>
        </div>

        <div class="mb-4 border border-stone-200 rounded-md p-3 bg-stone-50" aria-label="Generate MRQL from natural language">
            <label for="mrql-generation-prompt" class="block text-sm font-medium text-stone-700 mb-1">Describe results</label>
            <textarea id="mrql-generation-prompt"
                      x-ref="generationPrompt"
                      x-model="generationPrompt"
                      data-testid="mrql-generation-prompt"
                      rows="2"
                      :aria-invalid="generationError ? 'true' : 'false'"
                      aria-describedby="mrql-generation-help mrql-generation-message"
                      class="w-full border border-stone-300 rounded-md px-3 py-2 text-sm focus:ring-amber-600 focus:border-amber-600"
                      placeholder="Images from the last 30 days tagged invoice"></textarea>
            <p id="mrql-generation-help" class="mt-1 text-xs text-stone-500">Sends only this text and MRQL syntax instructions to the configured provider.</p>
            <div class="mt-2 flex items-center gap-2">
                <button type="button"
                        @click="generateFromPrompt()"
                        data-testid="mrql-generate-button"
                        :disabled="generating"
                        :aria-busy="generating.toString()"
                        class="inline-flex items-center px-3 py-2 border border-stone-300 rounded-md shadow-sm text-sm font-mono font-medium text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer">
                    <span x-text="generating ? 'Generating...' : 'Generate'"></span>
                </button>
                <template x-if="generatedQuery && (!generatedValid || getQuery() !== generatedQuery)">
                    <button type="button"
                            @click="applyGeneratedQuery()"
                            data-testid="mrql-use-generated-button"
                            class="px-3 py-2 text-sm font-mono text-stone-700 bg-white border border-stone-300 rounded-md hover:bg-stone-50 cursor-pointer">
                        Use generated query
                    </button>
                </template>
            </div>
            <div id="mrql-generation-message" class="mt-2 space-y-2">
                <template x-if="generationStatus">
                    <p data-testid="mrql-generation-status" role="status" aria-live="polite" class="text-sm text-stone-700 font-mono" x-text="generationStatus"></p>
                </template>
                <template x-if="generationError">
                    <p data-testid="mrql-generation-error" role="alert" class="text-sm text-red-700 font-mono" x-text="generationError"></p>
                </template>
                <template x-if="generatedExplanation">
                    <p data-testid="mrql-generation-explanation" class="text-sm text-stone-600" x-text="generatedExplanation"></p>
                </template>
                <template x-if="generatedQuery && !generatedValid">
                    <pre data-testid="mrql-generated-query-preview" class="text-xs bg-white border border-stone-200 rounded p-2 overflow-x-auto"><code x-text="generatedQuery"></code></pre>
                </template>
            </div>
        </div>

        {# Editor container — data-testid lets E2E tests target the underlying CodeMirror input. #}
        <div x-ref="editorContainer"
             data-testid="mrql-input"
             class="border border-stone-300 rounded-md overflow-hidden bg-white"></div>

        {# Validation status #}
        <div class="mt-1 min-h-[1.25rem]">
            <template x-if="validationError">
                <p class="text-sm text-red-600 font-mono" role="alert" x-text="validationError"></p>
            </template>
            {# Hints are advice about a valid query. A live region says a new one once, so this list is silent. #}
            <ul id="mrql-query-hints" x-show="hints.length > 0" x-cloak data-testid="mrql-hints" class="space-y-0.5 text-sm font-mono text-stone-700">
                <template x-for="hint in hints" :key="hint">
                    <li><span class="font-semibold">Note:</span> <span x-text="hint"></span></li>
                </template>
            </ul>
        </div>

        {# Package 4: parameter inputs — one labeled text field per $placeholder. #}
        <template x-if="params.length > 0">
            <fieldset data-testid="mrql-params" class="mt-2 border border-stone-200 rounded-md p-3">
                <legend class="text-xs font-mono font-medium text-stone-600 px-1">Parameters</legend>
                <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
                    <template x-for="name in params" :key="name">
                        <div>
                            <label :for="'mrql-param-' + name"
                                   class="block text-xs font-mono font-medium text-stone-700 mb-1"
                                   x-text="'$' + name"></label>
                            <input type="text"
                                   :id="'mrql-param-' + name"
                                   :data-param="name"
                                   x-model="paramValues[name]"
                                   @keydown.enter.prevent="execute()"
                                   class="w-full border border-stone-300 rounded-md px-3 py-2 text-sm font-mono focus:ring-amber-600 focus:border-amber-600"
                                   :placeholder="'value for $' + name" />
                        </div>
                    </template>
                </div>
            </fieldset>
        </template>

        {# Action buttons #}
        {# flex-wrap: this row's width is platform-dependent. The kbd hints below render as two-glyph Mac forms on macOS but as "Ctrl+Enter" / "Ctrl+Shift+Enter" elsewhere, ~24 characters more. #}
        {# Unwrapped the row measured 455px at a 390px viewport on Linux while fitting on macOS, and html/body are overflow-x clipped app-wide, so Save was unreachable rather than merely off-screen. #}
        <div class="flex flex-wrap items-center gap-2 mt-2">
            <button type="button"
                    @click="execute()"
                    :disabled="executing"
                    class="inline-flex items-center px-4 py-2 border border-stone-300 rounded-md shadow-sm text-sm font-mono font-medium text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer">
                <template x-if="executing">
                    <svg class="animate-spin -ml-1 mr-2 h-4 w-4 text-white" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" aria-hidden="true">
                        <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                        <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z"></path>
                    </svg>
                </template>
                <span x-text="executing ? 'Running...' : 'Run'"></span>
                <kbd class="ml-2 text-xs" aria-hidden="true" x-text="navigator.platform.indexOf('Mac') > -1 ? '⌘↵' : 'Ctrl+Enter'"></kbd>
            </button>
            {# Package 4: Explain — preview the SQL without executing. #}
            <button type="button"
                    @click="explain()"
                    :disabled="explaining"
                    data-testid="mrql-explain-button"
                    class="inline-flex items-center px-4 py-2 border border-stone-300 rounded-md shadow-sm text-sm font-mono font-medium text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer">
                <span x-text="explaining ? 'Explaining...' : 'Explain'"></span>
                <kbd class="ml-2 text-xs" aria-hidden="true" x-text="navigator.platform.indexOf('Mac') > -1 ? '⌘⇧↵' : 'Ctrl+Shift+Enter'"></kbd>
            </button>
            {# BH-012: Update button — only rendered when a saved query is loaded + query is valid. #}
            <button type="button"
                    x-show="canUpdate"
                    @click="updateQuery()"
                    data-testid="mrql-update-button"
                    :aria-label="'Update saved query ' + loadedSavedQueryName"
                    class="inline-flex items-center px-4 py-2 border border-stone-300 rounded-md shadow-sm text-sm font-mono font-medium text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600 cursor-pointer">
                Update "<span x-text="loadedSavedQueryName"></span>"
            </button>
            {# BH-012: Save button — labels "Save as new" when a saved query is loaded. #}
            <button type="button"
                    @click="showSaveDialog = true"
                    data-testid="mrql-save-as-new-button"
                    class="inline-flex items-center px-4 py-2 border border-stone-300 rounded-md shadow-sm text-sm font-mono font-medium text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600 cursor-pointer">
                <span x-text="canUpdate ? 'Save as new' : 'Save'"></span>
            </button>
        </div>
    </section>

    {# ── Save Dialog ─────────────────────────────────────────────── #}
    <template x-if="showSaveDialog">
        <div class="fixed inset-0 z-50 flex items-center justify-center bg-black/40" @click.self="showSaveDialog = false" @keydown.escape.window="showSaveDialog = false">
            <div class="bg-white rounded-lg shadow-xl p-6 w-full max-w-md mx-4 space-y-4" role="dialog" aria-modal="true" aria-label="Save MRQL query" @click.stop x-trap.noscroll="showSaveDialog">
                <h3 class="text-lg font-semibold font-mono text-stone-800">Save Query</h3>
                <div>
                    <label for="mrql-save-name" class="block text-sm font-medium text-stone-700 mb-1">Name</label>
                    <input type="text" id="mrql-save-name" x-model="saveName"
                           data-testid="mrql-save-name-input"
                           class="w-full border border-stone-300 rounded-md px-3 py-2 text-sm focus:ring-amber-600 focus:border-amber-600"
                           placeholder="My query" />
                </div>
                <div>
                    <label for="mrql-save-desc" class="block text-sm font-medium text-stone-700 mb-1">Description (optional)</label>
                    <input type="text" id="mrql-save-desc" x-model="saveDescription"
                           class="w-full border border-stone-300 rounded-md px-3 py-2 text-sm focus:ring-amber-600 focus:border-amber-600"
                           placeholder="What does this query do?" />
                </div>
                <template x-if="saveError">
                    <p class="text-sm text-red-600 font-mono" role="alert" x-text="saveError"></p>
                </template>
                <div class="flex justify-end gap-2">
                    <button type="button" @click="showSaveDialog = false"
                            class="px-4 py-2 text-sm font-mono text-stone-700 hover:bg-stone-100 rounded-md cursor-pointer">
                        Cancel
                    </button>
                    <button type="button" @click="saveQuery()"
                            :disabled="!saveName.trim()"
                            data-testid="mrql-save-confirm-button"
                            class="px-4 py-2 text-sm font-mono font-medium text-white bg-amber-700 hover:bg-amber-800 rounded-md disabled:opacity-50 disabled:cursor-not-allowed focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600 cursor-pointer">
                        Save
                    </button>
                </div>
            </div>
        </div>
    </template>

    {# ── Explain Panel (Package 4) ───────────────────────────────── #}
    <template x-if="showExplain && explainResult">
        <section aria-label="Query plan" data-testid="mrql-explain-panel"
                 class="border border-stone-300 rounded-md bg-stone-50 p-4 space-y-3"
                 aria-live="polite">
            <div class="flex items-center justify-between">
                <h2 class="text-base font-semibold font-mono text-stone-800">
                    Explain
                    <span class="text-sm font-normal text-stone-500"
                          x-text="'(' + (explainResult.entityType || '') + ')'"></span>
                </h2>
                <button type="button" @click="showExplain = false"
                        data-testid="mrql-explain-close"
                        class="text-sm font-mono text-stone-500 hover:text-stone-800 cursor-pointer"
                        aria-label="Close explain panel">Close</button>
            </div>

            <template x-if="explainResult.default_limit_applied">
                <div class="rounded-md bg-amber-50 border border-amber-200 p-3 text-sm text-amber-800 font-mono" role="status">
                    Default limit applied (<span x-text="explainResult.applied_limit"></span> rows).
                </div>
            </template>

            <template x-if="explainResult.warnings && explainResult.warnings.length > 0">
                <div class="rounded-md bg-amber-50 border border-amber-200 p-3 space-y-1" role="status">
                    <template x-for="(w, wIdx) in explainResult.warnings" :key="wIdx">
                        <p class="text-sm text-amber-800 font-mono" x-text="w"></p>
                    </template>
                </div>
            </template>

            <template x-for="(st, sIdx) in explainResult.statements" :key="sIdx">
                <div class="space-y-1" x-data="{ raw: false }">
                    <div class="flex items-center justify-between">
                        <h3 class="text-sm font-semibold font-mono text-amber-800" x-text="st.label"></h3>
                        <div class="flex items-center gap-3">
                            <button type="button" @click="raw = !raw"
                                    class="text-xs font-mono text-stone-500 hover:text-stone-800 cursor-pointer"
                                    :aria-expanded="raw ? 'true' : 'false'"
                                    x-text="raw ? 'Hide raw SQL' : 'Show raw SQL'"></button>
                            <button type="button" @click="copyText(raw ? st.sql : st.interpolated)"
                                    class="text-xs font-mono text-stone-500 hover:text-stone-800 cursor-pointer"
                                    aria-label="Copy SQL to clipboard">Copy</button>
                        </div>
                    </div>
                    <pre class="overflow-x-auto bg-white border border-stone-200 rounded-md p-3 text-xs font-mono text-stone-800"><code x-text="st.interpolated"></code></pre>
                    <template x-if="raw">
                        <div class="space-y-1">
                            <pre class="overflow-x-auto bg-white border border-stone-200 rounded-md p-3 text-xs font-mono text-stone-800"><code x-text="st.sql"></code></pre>
                            <p class="text-xs font-mono text-stone-500">
                                vars: <span x-text="JSON.stringify(st.vars)"></span>
                            </p>
                        </div>
                    </template>
                </div>
            </template>
        </section>
    </template>

    {# ── Results Section ─────────────────────────────────────────── #}
    <section aria-label="Query results">
        <template x-if="error">
            <div class="rounded-md bg-red-50 p-4" role="alert" data-testid="mrql-execution-error">
                <div class="flex">
                    <div class="flex-shrink-0">
                        <svg class="h-5 w-5 text-red-400" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true">
                            <path fill-rule="evenodd" d="M10 18a8 8 0 100-16 8 8 0 000 16zM8.707 7.293a1 1 0 00-1.414 1.414L8.586 10l-1.293 1.293a1 1 0 101.414 1.414L10 11.414l1.293 1.293a1 1 0 001.414-1.414L11.414 10l1.293-1.293a1 1 0 00-1.414-1.414L10 8.586 8.707 7.293z" clip-rule="evenodd" />
                        </svg>
                    </div>
                    <div class="ml-3">
                        <h3 class="text-sm font-medium text-red-800" x-text="error"></h3>
                    </div>
                </div>
            </div>
        </template>

        <template x-if="result && !error">
            <div class="space-y-3" x-data="{ pageResult: result }">
                <div class="flex items-center justify-between gap-2 flex-wrap">
                    <h2 class="text-base font-semibold font-mono text-stone-800">
                        Results
                        {# Findings 125/158: singular/plural, from resultCountLabel. #}
                        <span class="text-sm font-normal text-stone-500"
                              x-text="resultCountLabel"></span>
                    </h2>
                    <div class="flex items-center gap-2">
                        {# Package 4: export the current query + params as a download. #}
                        <button type="button"
                                @click="exportResults('csv')"
                                :disabled="exporting"
                                data-testid="mrql-export-csv"
                                class="inline-flex items-center px-3 py-1.5 border border-stone-300 rounded-md text-xs font-mono font-medium text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer">
                            Export CSV
                        </button>
                        <button type="button"
                                @click="exportResults('json')"
                                :disabled="exporting"
                                data-testid="mrql-export-json"
                                class="inline-flex items-center px-3 py-1.5 border border-stone-300 rounded-md text-xs font-mono font-medium text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer">
                            Export JSON
                        </button>
                        <span class="text-xs text-stone-500 font-mono"
                              x-text="'Entity: ' + (['resource','note','group'].includes(pageResult.entityType) ? pageResult.entityType : 'all types')"></span>
                    </div>
                </div>

                {# BH-013: default-limit banner. Finding 125: it used to fire on every #}
                {# query with no explicit LIMIT, so a single-row result carried a      #}
                {# full-width warning telling the reader to paginate. resultsTruncated #}
                {# is true only when the row count actually reached the limit.         #}
                <template x-if="resultsTruncated">
                    <div data-testid="mrql-default-limit-banner"
                         class="rounded-md bg-amber-50 border border-amber-200 p-3 text-sm text-amber-800 font-mono"
                         role="status">
                        Default limit applied (<span x-text="appliedLimit"></span> rows) &mdash; add
                        <code class="bg-amber-100 px-1 rounded">LIMIT</code>&nbsp;/&nbsp;<code class="bg-amber-100 px-1 rounded">OFFSET</code>
                        to the query to paginate.
                    </div>
                </template>

                {# Warnings (e.g. partial results, truncated buckets, timeouts) #}
                <template x-if="pageResult.warnings && pageResult.warnings.length > 0">
                    <div class="rounded-md bg-amber-50 border border-amber-200 p-3 space-y-1" role="status">
                        <template x-for="(warning, wIdx) in pageResult.warnings" :key="wIdx">
                            <div class="flex">
                                <div class="flex-shrink-0">
                                    <svg class="h-5 w-5 text-amber-400" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true">
                                        <path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.168 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495zM10 5a.75.75 0 01.75.75v3.5a.75.75 0 01-1.5 0v-3.5A.75.75 0 0110 5zm0 9a1 1 0 100-2 1 1 0 000 2z" clip-rule="evenodd" />
                                    </svg>
                                </div>
                                <div class="ml-3">
                                    <p class="text-sm text-amber-700 font-mono" x-text="warning"></p>
                                </div>
                            </div>
                        </template>
                    </div>
                </template>

                {# Aggregated GROUP BY results — render as table                          #}
                {# The header used to be Object.keys(pageResult.rows?.[0] || {}), which discards the  #}
                {# order the query was written in: Go marshals a map's keys sorted, so    #}
                {# `GROUP BY width, height, contentType COUNT()` rendered                 #}
                {# contentType | count | height | width, byte-identical to the same       #}
                {# GROUP BY written in reverse. `pageResult.columns` is the authored order,   #}
                {# the same list the CSV export has always used. The Object.keys fallback #}
                {# keeps an older cached response rendering rather than blank.            #}
                {# The chart above the table (src/components/mrqlChart.js). It sits inside its own   #}
                {# x-if so it is created and destroyed with the aggregated result, and reads         #}
                {# pageResult through the scope chain. The table below stays the complete fallback. #}
                {# Nothing here may use x-if: $refs would be cached empty before it renders.        #}
                <template x-if="pageResult.mode === 'aggregated' && pageResult.rows && pageResult.rows.length > 0 && pageResult.columnInfo">
                    <section x-data="mrqlChart" x-show="visible" class="mrql-chart"
                             :data-chart-theme="darkChart ? 'dark' : null"
                             aria-label="Result chart" data-testid="mrql-chart">
                        <p class="mrql-chart__message" data-testid="mrql-chart-message"
                           x-show="model && model.type === 'none'" x-text="model && model.message"></p>
                        <div x-show="model && model.type !== 'none'">
                            <div class="mrql-chart__header">
                                <h3 class="mrql-chart__heading">Chart</h3>
                                <div class="mrql-chart__controls">
                                    <label class="mrql-chart__measure" x-show="model && model.measures && model.measures.length > 1">Measure
                                        <select x-model="measureName" @change="setMeasure()" data-testid="mrql-chart-measure">
                                            <template x-for="m in (model && model.measures ? model.measures : [])" :key="m">
                                                <option :value="m" x-text="m"></option>
                                            </template>
                                        </select>
                                    </label>
                                    <button type="button" class="mrql-chart__btn" data-testid="mrql-chart-dark"
                                            :aria-pressed="darkChart ? 'true' : 'false'" @click="toggleDark()">Dark chart</button>
                                </div>
                            </div>
                            <figure class="mrql-chart__figure">
                                <figcaption data-testid="mrql-chart-caption" x-text="model && model.caption"></figcaption>
                                <div class="mrql-chart__plot" data-chart-plot>
                                    <div class="mrql-chart__canvas" @mousemove="pointer($event)" @click="pointer($event)" @mouseleave="leave()">
                                        <svg x-ignore aria-hidden="true" focusable="false" class="mrql-chart__svg" data-testid="mrql-chart-svg"></svg>
                                        <div role="group" tabindex="0" aria-roledescription="chart"
                                             :aria-label="model && model.title" aria-describedby="mrql-chart-help"
                                             class="mrql-chart__overlay" data-testid="mrql-chart-overlay"
                                             @keydown="key($event)" @blur="blur()"></div>
                                        <div class="mrql-chart__tooltip" data-chart-tooltip data-testid="mrql-chart-tooltip"
                                             x-show="tooltipOpen" :style="{ left: tooltipLeft, top: tooltipTop, transform: tooltipTransform }" x-text="tooltipText"></div>
                                    </div>
                                </div>
                            </figure>
                            <ul class="mrql-chart__notes" data-testid="mrql-chart-notes" x-show="model && model.notes && model.notes.length > 0">
                                <template x-for="note in (model && model.notes ? model.notes : [])" :key="note">
                                    <li x-text="note"></li>
                                </template>
                            </ul>
                            <p id="mrql-chart-help" class="sr-only">Use the arrow keys to move between data points, Home and End to jump to the first and last, and Escape to clear. The table below has every row.</p>
                            <div role="status" aria-live="polite" class="sr-only" data-testid="mrql-chart-live" x-text="liveText"></div>
                        </div>
                    </section>
                </template>

                <template x-if="pageResult.mode === 'aggregated' && pageResult.rows && pageResult.rows.length > 0">
                    <div class="overflow-x-auto" x-data="{ get cols() { return (pageResult.columns && pageResult.columns.length) ? pageResult.columns : Object.keys(pageResult.rows?.[0] || {}); } }">
                        <table class="min-w-full text-sm font-mono border border-stone-200 rounded-md">
                            <thead class="bg-stone-100">
                                <tr>
                                    <template x-for="key in cols" :key="key">
                                        <th class="px-3 py-2 text-left text-xs font-semibold text-stone-600 uppercase tracking-wider border-b border-stone-200" x-text="key"></th>
                                    </template>
                                </tr>
                            </thead>
                            <tbody class="divide-y divide-stone-100">
                                <template x-for="(row, idx) in pageResult.rows" :key="idx">
                                    <tr class="hover:bg-stone-50">
                                        <template x-for="key in cols" :key="key">
                                            <td class="px-3 py-2 text-stone-800 whitespace-nowrap" x-text="row[key] ?? '(null)'"></td>
                                        </template>
                                    </tr>
                                </template>
                            </tbody>
                        </table>
                    </div>
                </template>

                <template x-if="pageResult.mode !== 'aggregated'">
                    <div data-list-container>
                        <div class="flex items-center gap-3 mb-4 flex-wrap">
                            {% include "/partials/boxSelect.tpl" with mrqlDisplay=true %}
                            <label class="text-sm">Per page
                                <select data-mrql-result-control="page-size" :value="displaySize" @change="changePageSize(Number($event.target.value))" class="rounded border-stone-300">
                                    <option value="5">5</option><option value="25">25</option><option value="50">50</option><option value="100">100</option>
                                </select>
                            </label>
                            <label class="text-sm">Sort
                                <select aria-label="Sort" data-mrql-result-control="sort" :value="sortOrder" @change="sortResults($event.target.value)" class="rounded border-stone-300">
                                    <option value="">Query order</option><option value="name ASC">Name ascending</option><option value="name DESC">Name descending</option>
                                    <option value="created DESC">Newest first</option><option value="created ASC">Oldest first</option><option value="updated DESC">Recently updated</option>
                                </select>
                            </label>
                        </div>
                        {% for bulkEntity in mrqlEntities %}
                        <section data-selection-scope="mrql-{{ bulkEntity }}" x-show="hasEntityResults('{{ bulkEntity }}')" class="mb-6" aria-label="{{ bulkEntity }} results">
                            <h3 x-show="pageResult.entityType === 'all'" class="text-base font-semibold capitalize mb-2">{{ bulkEntity }}s</h3>
                            {% include "/partials/bulkActions.tpl" with pluginBulkActions=mrqlBulkActions|lookup:bulkEntity %}
                            <template x-if="!pageResult.mode">
                                <div class="gallery list-container" :class="{'mrql-compact': listLayout === 'list'}">
                                    <template x-for="entity in entitiesFor('{{ bulkEntity }}')" :key="entity.ID">
                                        <div x-html="entity.renderedHTML"></div>
                                    </template>
                                </div>
                            </template>
                            <template x-if="pageResult.mode === 'bucketed' && pageResult.entityType === '{{ bulkEntity }}'">
                                <div class="space-y-4">
                                    <template x-for="(bucket, bIdx) in pageResult.groups" :key="JSON.stringify(bucket.key)">
                                        <section class="border border-stone-200 rounded-md overflow-hidden">
                                            <h3 class="bg-stone-100 px-3 py-2 flex gap-2 flex-wrap font-normal">
                                                <template x-for="key in bucketKeyOrder(bucket)" :key="key">
                                                    <span class="text-sm"><span x-text="key + ': '"></span><strong x-text="bucket.key[key] ?? '(null)'"></strong></span>
                                                </template>
                                                <span class="ml-auto text-xs" x-text="bucket.items.length + (bucket.items.length === 1 ? ' item' : ' items')"></span>
                                            </h3>
                                            <div class="gallery list-container p-3" :class="{'mrql-compact': listLayout === 'list'}">
                                                <template x-for="entity in bucket.items" :key="entity.ID"><div x-html="entity.renderedHTML"></div></template>
                                            </div>
                                        </section>
                                    </template>
                                </div>
                            </template>
                        </section>
                        {% endfor %}
                        {% include "/partials/pagination.tpl" with mrqlPagination=true %}
                    </div>
                </template>
                <template x-if="pageResult.mode && totalCount === 0"><p class="text-sm text-stone-500 py-4 text-center">No results found.</p></template>

                <template x-if="!pageResult.mode && totalCount === 0">
                    <p class="text-sm text-stone-500 font-mono py-4 text-center">No results found.</p>
                </template>
            </div>
        </template>
    </section>

    {# ── Saved Queries Section ───────────────────────────────────── #}
    <section aria-label="Saved queries" data-saved-queries data-testid="mrql-saved-panel">
        <div class="flex items-center justify-between mb-2">
            <h2 class="text-base font-semibold font-mono text-stone-800">
                Saved Queries
                <span class="text-sm font-normal text-stone-500" x-text="'(' + savedQueries.length + ')'"></span>
            </h2>
        </div>
        <template x-if="savedQueries.length === 0">
            <p class="text-sm text-stone-500 font-mono">No saved queries yet. Run a query and click Save.</p>
        </template>
        <template x-if="savedQueries.length > 0">
            <ul class="divide-y divide-stone-200 border border-stone-200 rounded-md bg-white">
                <template x-for="q in savedQueries" :key="q.id">
                    <li class="flex items-center justify-between px-3 py-2 hover:bg-stone-50 group"
                        :data-saved-id="q.id">
                        <button type="button"
                                @click="loadSavedQuery(q)"
                                class="flex-1 text-left min-w-0 cursor-pointer">
                            <span class="text-sm font-medium text-stone-900 truncate block" x-text="q.name"></span>
                            <span class="text-xs text-stone-500 font-mono truncate block" x-text="q.query"></span>
                        </button>
                        {# Finding 99: this was opacity-0 until :hover/:focus, so on a touch #}
                        {# device the only way to delete a saved query was invisible and     #}
                        {# unreachable, and the button measured 35x16 against the WCAG 2.2   #}
                        {# SC 2.5.8 24x24 minimum. Always painted, and 24px tall.            #}
                        <button type="button"
                                @click="deleteSavedQuery(q.id, q.name)"
                                class="saved-query-delete ml-2 text-xs text-stone-500 hover:text-red-700 focus-visible:text-red-700 transition-colors cursor-pointer"
                                :aria-label="'Delete saved query: ' + q.name">
                            Delete
                        </button>
                    </li>
                </template>
            </ul>
        </template>
    </section>

    {# ── Query History Section ───────────────────────────────────── #}
    <section aria-label="Query history" x-show="history.length > 0">
        <div x-data="{ showHistory: false }">
            <button type="button" @click="showHistory = !showHistory"
                    class="text-sm text-amber-700 hover:text-amber-900 font-mono flex items-center gap-1 mb-2 cursor-pointer"
                    :aria-expanded="showHistory.toString()"
                    aria-controls="mrql-history-panel">
                <svg :class="showHistory && 'rotate-90'" class="w-4 h-4 transition-transform" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7"/>
                </svg>
                Recent Queries
            </button>
            <div x-show="showHistory" x-collapse id="mrql-history-panel">
                <ul class="divide-y divide-stone-200 border border-stone-200 rounded-md bg-white">
                    <template x-for="(h, idx) in history" :key="idx">
                        <li class="px-3 py-2 hover:bg-stone-50">
                            <button type="button"
                                    @click="loadFromHistory(h)"
                                    class="w-full text-left text-sm text-stone-700 font-mono truncate block cursor-pointer">
                                <span x-text="h"></span>
                            </button>
                        </li>
                    </template>
                </ul>
            </div>
        </div>
    </section>

</div>
{% endblock %}
