{# "On this page" for the category, resource category and note type editors: jump links, Save, and the pending-draft line. #}
{# The sidebar is outside the form, so Save names it with form= and follows the form's lock through $store.templateEditor. #}
<div x-data="templateEditorNav" data-testid="template-editor-nav">
    <nav aria-label="On this page" class="text-sm">
        <ul class="space-y-0.5">
            <li><a href="#editor-details" data-nav-target="editor-details" @click="go($event)" class="template-editor-nav-link block py-1 px-2 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Details</a></li>
            <li><a href="#editor-start" data-nav-target="editor-start" @click="go($event)" class="template-editor-nav-link block py-1 px-2 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Reuse a template</a></li>
            <li>
                <a href="#editor-templates" data-nav-target="editor-templates" @click="go($event)" class="template-editor-nav-link block py-1 px-2 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Templates</a>
                <ul class="mt-0.5">
                    <li><a href="#editor-generate" data-nav-target="editor-generate" @click="go($event)" class="template-editor-nav-link block py-1 pl-5 pr-2 rounded text-stone-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Generate with AI</a></li>
                    <li><a href="#editor-group-detail" data-nav-target="editor-group-detail" @click="go($event)" class="template-editor-nav-link block py-1 pl-5 pr-2 rounded text-stone-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Detail page</a></li>
                    <li><a href="#editor-group-cards" data-nav-target="editor-group-cards" @click="go($event)" class="template-editor-nav-link block py-1 pl-5 pr-2 rounded text-stone-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Cards and previews</a></li>
                    <li><a href="#editor-group-lists" data-nav-target="editor-group-lists" @click="go($event)" class="template-editor-nav-link block py-1 pl-5 pr-2 rounded text-stone-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">List pages</a></li>
                    <li><a href="#editor-group-forms" data-nav-target="editor-group-forms" @click="go($event)" class="template-editor-nav-link block py-1 pl-5 pr-2 rounded text-stone-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Forms</a></li>
                    <li><a href="#editor-group-queries" data-nav-target="editor-group-queries" @click="go($event)" class="template-editor-nav-link block py-1 pl-5 pr-2 rounded text-stone-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Query results and pickers</a></li>
                    {% if navSharePage %}
                    <li><a href="#editor-group-share" data-nav-target="editor-group-share" @click="go($event)" class="template-editor-nav-link block py-1 pl-5 pr-2 rounded text-stone-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Share page</a></li>
                    {% endif %}
                    <li><a href="#editor-group-styling" data-nav-target="editor-group-styling" @click="go($event)" class="template-editor-nav-link block py-1 pl-5 pr-2 rounded text-stone-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Shared styling</a></li>
                </ul>
            </li>
            <li><a href="#editor-metadata" data-nav-target="editor-metadata" @click="go($event)" class="template-editor-nav-link block py-1 px-2 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Metadata</a></li>
            <li><a href="#editor-layout" data-nav-target="editor-layout" @click="go($event)" class="template-editor-nav-link block py-1 px-2 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Section visibility</a></li>
        </ul>
    </nav>
    <button type="submit" form="template-editor-form"
            {% if queryValues.loadRevision.0 %}disabled{% endif %} :disabled="$store.templateEditor.locked"
            class="mt-4 w-full inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-mono font-medium rounded-md text-white bg-amber-700 hover:bg-amber-800 disabled:opacity-60 disabled:cursor-not-allowed focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600">Save</button>
    <p role="status" class="mt-2 text-sm"><template x-if="$store.templateEditor.pending"><a href="#tb-review-heading" @click="goReview($event)" class="text-amber-800 underline rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Generated draft not applied</a></template></p>
</div>
