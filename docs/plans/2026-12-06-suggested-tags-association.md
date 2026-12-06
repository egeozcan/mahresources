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
- [x] Query plans: without a `resource_id`-leading index on `resource_tags` (keyed
  `(tag_id, resource_id)`), SQLite nested a scan of the join table inside every seed
  row (80 s at 10 000 seed matches). The first version pinned the join order with
  `CROSS JOIN`; the follow-up below adds the index instead, and the plan tests
  assert the indexed shape.
- [x] SQLite and Postgres API tests, full Go suite, browser and CLI E2E.
- [x] `docs-site/docs/api/resources.md` describes the formula, cutoff and limits.

## Follow-up: resource_tags index

- [x] `idx_resource_tags_resource_tag ON resource_tags (resource_id, tag_id)`, a
  planned index set (`models/job_filter_indexes.go`): CONCURRENTLY beside the server
  on Postgres under the resource-table build lock, before serving on SQLite.
- [x] Suggestion queries unpinned: the seeds drive through the tag index and each
  seed resource's tags come through the new index; background rates are counted
  only for the tags seen with a seed or in the group; population counts use an
  indexed `EXISTS` again.
- [x] Timings at 100 000 resources and 20 000 tags (best of three, SQLite): a seed on
  10 000 resources 30 ms, a seed on 5 resources 10 ms, an untagged resource in a
  20-resource group 10 ms; about 40 to 46 ms each with the index but pinned
  queries, about 120 ms before the index. The remaining 10 ms is counting the
  library's tagged resources.
- [x] Plan guard asserts the indexed shape and fails without the index.

## Review

Six pi review rounds. Fixed: count-based shortlists, a failed group shortlist
disabling local co-occurrence, the candidate union growing with the applied-tag
count, a correlated `EXISTS` that rescans `resource_tags` per resource, float
residue around zero, snapshot races between count statements, a Postgres-only
`ORDER BY` error at the shortlist cutoff, an aborted Postgres transaction
disabling later sources (now one savepoint per statement), and background-rate
narrowing that joined unscoped seed rows (slow, and its timing reflected hidden
resources; it now narrows by the scoped pairs).

Accepted and open:

- Not measured on a real library: there is no offline evaluation (hide a tag, check
  the suggestions recover it). The 0.75 discount and max-over-seeds are judgment calls.
- Per-source shortlists are an approximation; a tag outside both and without a
  similar-resource match is never suggested even if its blended score would place it.
- The subtree allow-list is bound three times in the co-occurrence statement, so a
  scoped principal over roughly 10 000 groups exceeds SQLite's bind limit and loses
  that signal. Inline binding of the allow-list is the codebase-wide pattern.
- On SQLite the first start after upgrading builds the index under the writer lock
  before serving; later starts only inspect it. Two SQLite processes upgrading the
  same file at once can race the build and one fails to start, as with the other
  planned index sets.
