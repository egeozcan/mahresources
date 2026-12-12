# Performance of filtered lists, global search and JSON responses

## Success criteria

Use the current master (`c309eb58`) as the baseline. Compare the same inputs
on ephemeral databases and test observable results alongside the work saved.
Keep the API, visibility rules, template reload behavior and schema intact.

- [x] Reproduce the costs. On SQLite a selective group count scanned 200,000
  notes, and an exact FTS5 search built a list of 100,000 matches to return 50.
  Compiling the resource list for a JSON response alone read 162 template files.
- [x] Filter notes through the owner and related-group indexes. Count each
  requested group once, require every distinct group, and preserve NULL owners,
  overlap and scoped visibility. Check list and count results and the SQLite
  query plan. Compare selective and broad filters. Apply the same approach
  to the reverse filters for groups by note or resource, retaining ownership
  checks on related rows and ignoring missing rows.
- [x] Keep SQLite's newest-first note pages on the creation date index.
  The first review found that reusing the fast count filter on a sorted page
  sorted 200,000 matches before returning 50. Check one and multiple groups
  against the same results and reject a temporary sort in the page plan.
  Cover reverse lookups and mass-edit keyset pages as well.
- [x] Let SQLite stream unconfined exact and prefix FTS5 matches up to the
  outer limit. Keep the existing candidate order and scores, scoped filtering
  before limiting, fuzzy fallback and Postgres behavior. Test the plan, hits,
  and scope with more matches than fit on a page.
- [x] Limit both search backends to result and scoring columns, including
  foreign keys for display types and names for tag scoring. Check that wide
  metadata and taxonomy templates stay out of reads, preserving summaries,
  original filename scoring, display type and content type.
- [x] Select the response before compiling HTML. JSON and local redirects
  should read no page templates. An error should compile only the template it
  renders. Cover JSON negotiation, status codes, full pages, body fragments
  and forms kept on errors. Keep request data local and disk edits visible.
- [x] Check navigation after an asynchronous save. The Postgres apply-bar
  test sometimes read the Skipped page before its POST completed. Wait for
  the Skipped count to update before navigating and repeat without retries.
- [x] Check the timeline while a response is still pending. The Postgres
  run caught a label on a generic loading element. Hold the request during
  an accessibility scan and confirm the chart still appears after release.
- [x] Compare benchmarks with master. Use structural assertions in tests so
  machine load cannot change the outcome. Run tagged Go, Postgres, browser
  and CLI suites. Review for correctness and repository standards, fix any
  findings, and repeat review before marking the PR ready.

## Review

Measurements on local in-memory SQLite fixtures under concurrent test load
illustrate the size of the change. CI checks the results and query plans.

| Workload | Master | Branch |
| --- | ---: | ---: |
| Count 40 matches for one group among 200,000 notes | 41.73 ms | 0.041 ms |
| Count groups for one resource among 200,000 groups | 69.80 ms | 0.037 ms |
| Newest 50 notes when one group owns all 200,000 | 0.176 ms | 0.118 ms |
| Newest 50 groups when one note links to all 200,000 | 0.237 ms | 0.122 ms |
| First 50 of 100,000 notes matching `=invoice` | 27.02 ms | 0.27 ms |
| First 50 of the same notes matching `inv` | 24.03 ms | 2.83 ms |
| Bytes allocated for 50 resources with two 8 KiB metadata fields each | 2.21 MB | 0.24 MB |
| Resource list JSON handler with an empty list | 12.85 ms | 2.56 µs |

The JSON benchmark excludes data loading. Scoped FTS5 retains the existing
query because SQLite can use the owner index to choose a different first page
for those requests. HTML still reads templates on each render.

The first review also required proof that the search test actually observed
the expected reads. It now checks every entity and taxonomy table on both
backends and verifies that only LIKE loads tags.

The second review found a second cost in reverse lookups. With 50 selected
notes and 100,000 groups, the intermediate page query tested every selected
note for every group and took 782 ms. Restoring the two indexed probes per
group brought it back to 35 ms (28 ms on master in that run). The count fell
from 25 ms to 0.15 ms. A sparse ordered page can still visit many rows. This
tradeoff lets a broad page stop as soon as it has enough matches.

The third standards and correctness reviews found no outstanding issues.
Follow-up reviews covered two failures during the full Postgres run. The
apply-bar test failed four times in a ten-run batch and passed ten times
after waiting for the saved count. Holding the timeline request open made
the loading label violation reproducible on SQLite as well. The same axe
scan passed after the loading indicator received a status role.
The PR tracks the full suite results and hosted checks.
