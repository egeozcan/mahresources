---
status: accepted
---

# Image comparison is the `<y11n-image-compare>` web component, and its gaps are filled upstream

The image half of a Version Comparison on `/resource/compare` is the `y11n-image-compare` npm package, pinned to an exact version and loaded as its own lazy chunk only when both versions are images. `src/components/imageCompare.js`, its template partial `templates/partials/compareImage.tpl`, and their tests are deleted. The rest of the compare page stays: the version pickers, the page-level swap, the summary banner and the text, PDF and binary comparisons.

The in-house module was 2,346 lines with 3,356 lines of unit tests, and it took an 11-round review and a 36-round review (manual alignment) to settle. It compared exactly two images. y11n is maintained by the same author and covers more: zoom and pan in every mode, 9-point anchors, cover and four-corner warp fits, a text alternative for the difference view, paused previews of animated images, and forced-colors support. Keeping both would mean maintaining two alignment engines.

## The rules this commits to

- **Upstream first.** A capability that image comparison lacks and that is not specific to mahresources is built in y11n and released before mahresources uses it. Before the swap, y11n 0.4.0 adds three features the old module had:
  - a `wipe` mode (the draggable reveal that was called "Slider")
  - opt-in `measure-diff`, which publishes Difference mode's settled result as a `y11n-diff-change` event and a `diffSummary` property, feeding the banner's Changed Pixels
  - Blink in Toggle mode, at 1–3 switches per second, a rate that keeps it within the flash threshold by construction
  - Flip in every mode: swap Base and Compare in place, keeping the alignment (the old module's Flip)
- **Mahresources adds only what needs mahresources data**: which versions to compare, their labels, and the banner. It does not reimplement component behavior on top of the component's API.
- **Tests split along the same line.** y11n's suite tests comparison behavior. Mahresources tests the integration: lazy loading, the inputs it hands over, the banner event, the page's links and swap, and axe.

## Considered options

- **Keep the in-house module.** Rejected. It compares only pairs and has no zoom or pan outside alignment. Every new capability would mean another review loop over code nothing else uses.
- **Wrap y11n in a slimmer Alpine layer that keeps the missing features locally.** Rejected, because two places would own alignment and measurement, and they would disagree.
- **Vendor the built file, or link the sibling checkout.** Rejected. A vendored copy makes every upgrade a manual copy, and a `file:` link breaks fresh clones, CI and the Docker build.

## Consequences

- Changed Pixels changes meaning. It was the share of the overlap where both images paint. Now it is the share of the reference area, and area that only one image covers is compared against black, so pairs of different sizes usually report higher numbers than before.
- Dropped without replacement: the heatmap painted over every overlay mode (Difference mode covers the need), scaling one image relative to the other during alignment (warp covers it), and the 12-megapixel "compute anyway" gate (y11n downsamples above 2048×2048 instead).
- Changed Pixels is measured only in Difference mode. The banner shows it once the reader has opened Difference, and hides it when the pair or alignment it describes changes. The old module measured in every overlay mode, but only while its heatmap was on.
- Blink tops out at 3 switches per second, where the old module went to 8 with reduced contrast. Both narrowings were chosen on 2026-12-03, after four review rounds of the y11n plan showed that measuring in every mode, and Blink above 3, cost more than they gave.
- The component starts in `fit="none"` (Actual) with `fit-reference="largest"`, so two versions of different sizes still look different sizes on first view, and neither is cropped. That matches the old module's Relative default, which fitted around the widest and tallest. y11n's own defaults (`contain`, `base`) would equalize the sizes or crop the larger image.
- Compare state still resets on reload. Nothing about the comparison view is persisted.
- The component always renders with `theme="light"`, because the app has no dark theme, and only its accent variables are mapped to the app's amber in `public/index.css`. The other tokens keep y11n's defaults, which carry its contrast guarantees.
