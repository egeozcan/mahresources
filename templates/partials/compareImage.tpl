{# The image comparison is the <y11n-image-compare> component (ADR 0012). This #}
{# renders no custom element: a plugin may register the tag first, and the #}
{# package keeps an existing registration, so imageCompareLoader.js creates the #}
{# element only after checking the registration is the package's own. #}
{# The inputs are plain attributes, escaped by autoescape: there is no img and #}
{# no template here, so nothing renders, animates or downloads before the mount, #}
{# and Alpine Morph keeps these attributes current (it does not walk template #}
{# content). The status paragraph exists, empty, from the first render, so a #}
{# load failure written into it later is announced. #}
{# Two to six images: a pair from the comparison, or every slot of a #}
{# comparison of three to six (compare_slots.go), numbered from 1. #}
<div class="bg-white shadow rounded-lg p-4">
    {% if multiCompare %}
    <div class="compare-image-slot" data-compare-image
         data-label="{{ compareSlotView.ImageLabel }}"
         {% for slot in slots %}data-version-{{ forloop.Counter }}="{{ slot.VersionID }}" data-title-{{ forloop.Counter }}="{{ slot.Label }}" {% endfor %}>
        <p class="compare-image-failure" role="status"></p>
    </div>
    {% else %}
    <div class="compare-image-slot" data-compare-image
         data-label="Image comparison: {{ panelTitle1 }} and {{ panelTitle2 }}"
         data-version-1="{{ comparison.Version1.ID }}" data-title-1="{{ panelTitle1 }}"
         data-version-2="{{ comparison.Version2.ID }}" data-title-2="{{ panelTitle2 }}">
        <p class="compare-image-failure" role="status"></p>
    </div>
    {% endif %}
</div>
