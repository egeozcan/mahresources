# Suggested tags: rank by association, not frequency

The lightbox's suggested-tag row ranked co-occurrence and owner-group candidates by
raw usage counts. Tags common across the library won regardless of the image, the
applied tags were pooled into one population, and every untagged image in a group
got the same group-popular tags.

## Change

`application_context/resource_suggest_context.go`:

- [x] Co-occurrence is scored per applied tag (seed) and the strongest seed wins, so a
  tag tied to one facet of the image is not drowned by a larger seed's tags.
- [x] Co-occurrence and group evidence use `max(0, (k + 5p)/(n + 5) - 0.75p)`: the
  candidate's rate in the evidence, shrunk toward its background rate `p`, minus
  three quarters of that rate. Background is the owner group for local
  co-occurrence, the accessible library for wider co-occurrence and for the group.
- [x] Common tags keep a quarter of their base rate, so small libraries and untagged
  images in a single-group library still get suggestions (pure lift returned none).
- [x] Candidate limits: 20 per seed (window function), 50 from the group, since a
  group-characteristic tag can sit below many merely common ones by count.
- [x] Similar-image signal unchanged.

## Done when

- [x] A library-wide tag ranks below a seed-specific one (`resource_suggest_association_test.go`).
- [x] A small seed's associated tag beats a larger seed's moderately associated tag.
- [x] A group-characteristic tag beats a tag every group uses.
- [x] Existing exact-score tests restated with the new formula; scoping, failure and
  fallback tests unchanged.
- [x] Query plans: `resource_tags` is keyed `(tag_id, resource_id)` with no
  `resource_id`-leading index, so the per-seed join must scan `st` once and probe
  `sd` by both columns. The plan tests assert that order; reverting the `CROSS JOIN`
  fails them (the unpinned plan took 80 s at 10 000 seed matches).
- [x] SQLite and Postgres API tests, full Go suite, browser and CLI E2E.
- [x] `docs-site/docs/api/resources.md` describes the formula and limits.

## Review

Not measured on a real library: there is no offline evaluation (hide a tag, check
the suggestions recover it). The 0.75 discount and the max-over-seeds aggregation
are judgment calls that such an evaluation should tune.

Pre-existing, not changed: no index on `resource_tags(resource_id)`, so per-resource
tag lookups and these aggregations scan the join table. Every suggestion request is
linear in `resource_tags`, before and after this change (about 70 ms at 110 000 rows).
