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
- [x] Common tags keep at most a quarter of their base rate, so small libraries and
  untagged images in a single-group library still get suggestions (pure lift
  returned none).
- [x] Each source scores in one SQL statement and shortlists its 20 best scores;
  then every candidate is scored by every source. Shortlisting by raw count (the
  first version) let common tags crowd the specific tag out.
- [x] All counts and scores read one snapshot (`withReadSnapshot`), so `k <= n` and
  `p <= 1` hold under concurrent edits.
- [x] Similar-image signal unchanged.

## Done when

- [x] A library-wide tag ranks below a seed-specific one (`resource_suggest_association_test.go`).
- [x] A small seed's associated tag beats a larger seed's moderately associated tag.
- [x] A group-characteristic tag beats a tag every group uses.
- [x] Local co-occurrence survives a failed library count; a float-residue zero
  score is not suggested.
- [x] Existing exact-score tests restated with the new formula; scoping, failure and
  fallback tests unchanged.
- [x] Query plans: `resource_tags` is keyed `(tag_id, resource_id)` with no
  `resource_id`-leading index, so the per-seed join must scan `st` once and probe
  `sd` by both columns. The plan tests assert that order; reverting the `CROSS JOIN`
  fails them (the unpinned plan took 80 s at 10 000 seed matches).
- [x] SQLite and Postgres API tests, full Go suite, browser and CLI E2E.
- [x] `docs-site/docs/api/resources.md` describes the formula, cutoff and limits.

## Review

Three pi review rounds. Fixed: count-based shortlists, a failed group shortlist
disabling local co-occurrence, the candidate union growing with the applied-tag
count, a correlated `EXISTS` that rescans `resource_tags` per resource, float
residue around zero, snapshot races between count statements, and a Postgres-only
`ORDER BY` error at the shortlist cutoff.

Accepted and open:

- Not measured on a real library: there is no offline evaluation (hide a tag, check
  the suggestions recover it). The 0.75 discount and max-over-seeds are judgment calls.
- Per-source shortlists are an approximation; a tag outside both and without a
  similar-resource match is never suggested even if its blended score would place it.
- Cost is linear in `resource_tags` per request (about 120 ms at 110 000 rows, up
  from about 70 ms), because there is no `resource_id` index. Adding one would let
  small seeds and groups drive their own queries; it is a schema change left to
  the user.
- The subtree allow-list is bound three times in the co-occurrence statement, so a
  scoped principal over roughly 10 000 groups exceeds SQLite's bind limit and loses
  that signal. Inline binding of the allow-list is the codebase-wide pattern.
