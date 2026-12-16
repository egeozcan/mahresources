# Interactive chart shortcode

## Success criteria

1. Graphical charts — one `[chart]` shortcode turns grouped MRQL results into readable bar charts, time-series lines, or histograms, even in narrow panels.
2. Interactivity — readers can inspect values by hover, tap, or keyboard, switch measures, and open the data table.
3. Documentation — copyable examples for each chart type work as written, with editor help and guidance for common errors.
4. Accuracy and access — charts match the viewer’s permitted data, distinguish missing values from zero, and flag empty or limited results.

## Author experience

Paste a self-contained shortcode in a category header or sidebar, preview it against an entity with data, then save. Use the existing MRQL chart model and SVG renderer, with no new dependency, endpoint, or change to the output of `[mrql]` or `[pivot]`.

```text
[chart title="Files by type" query="type = resource GROUP BY contentType COUNT() SUM(fileSize) AS bytes ORDER BY count DESC, contentType ASC"]
[chart title="Uploads" query="type = resource GROUP BY created.month COUNT() ORDER BY created.month"]
[chart title="File sizes" query="type = resource GROUP BY BIN(fileSize, 5mb) COUNT() ORDER BY bin_fileSize"]
```

- Require inline MRQL in `query`. Allow an optional plain-text `title` and `scope` (entity by default, parent, root, global or positive group ID). Use the same scope resolution as pivot. Reject SCOPE in the query to keep one source of scope, OFFSET to avoid misleading gaps, and parameters. Keep saved queries and manual chart-type overrides out of this version.
- Parse and validate before executing. Require one grouping field and at least one numeric aggregate using MRQL column metadata. Reject flat lists, buckets, summaries, multiple keys, duplicate output names and date/text-only measures with actionable errors. Accept aliases, filters, HAVING, ORDER BY and an optional query LIMIT from 1 to 500, default 100. Recommend stable ordering before a limit. Enforce server policy too.
- Add the name to parser, dispatcher, lint and built-in help. Share validation between render and lint. Check the actual query and effective limit via the existing static MRQL check. Flag bad attributes, a stray closer and use inside a reload button. Explain reserved name, quoting, scope, units, gaps, caps, budget, controls, fallback and troubleshooting in the shortcode guide. Cross-link MRQL statistics and correct chart availability claims. Include a worked filter with single quotes around a query containing double-quoted MRQL strings, explain the expected graphic and how to fix broken quoting.

## Rendering and interaction

- Follow pivot's unavailable/share, hover-card and reload-face rules. Run one request-bound budgeted executor call with the resolved scope and limit. Preserve grouped ColumnInfo and Truncated through QueryResult including cache hits. Read HAVING from the parsed query. Do not copy the query, entities or unrelated result fields into the page. Copy column metadata before clearing Label (the conditional aggregate expression), keeping Labels (resolved taxonomy names). Test that a private condition literal is absent from the chart HTML and cache state is unchanged. Use escaped JSON in a quoted data attribute, fixed Alpine expressions, escaped text and a metered server-rendered aggregate table. Respect cancellation, output budgets, disabled query previews and execution errors.
- Name each card with the title or a default. Keep a native Data table disclosure with every returned row and raw values usable without JS. Show an explicit empty message without an empty plot. Make query truncation visible even without JS. Use existing chart styles and a compact wrapping header, units, caption, clear active mark and keyboard hint. Keep long labels available on inspection. Confine scrolling to the plot and table. Avoid overlapping ticks in narrow panels and keep the selected value readable at edges. Test one and two bars with a long axis title and byte ticks. Check 320px, wide desktop, long labels, dark/forced colors and a panel revealed after initial layout.
- Adapt mrqlChart to initialize from embedded data independently of the editor. Retain the editor path and resize cleanup. Use one focusable plot, local instructions and polite live updates per chart. Arrow keys move, Home/End jump, Escape clears. Isolate chart navigation from surrounding shortcuts. Show values on hover and tap. A labelled selector switches numeric measures locally, starting with the first, resetting stale selection. Verify duplicate instances have distinct help IDs, deferred insertion works independently and lightbox Info arrow keys keep the current resource.
- Categories use horizontal bars in result order (first 50, with a notice), date buckets a chronological line with points, BIN a histogram in numeric order. Follow the MRQL model for units and null keys. For a null date or bin key refer to its table row without summing measures or treating a null as zero. Cover a null measure together with a null key in a model regression test. Show null measures as gaps with “no data”, true zero as 0. Fill missing periods/bins with zero only for counts and whole-result shares without HAVING or truncation. Preserve the 500-slot span warning. Make a missing plottable series understandable with the table still available.

## Work and verification

- [x] Start pre-change tagged Go, PostgreSQL, frontend unit, browser and CLI baselines on the fetched master commit.
- [x] Pin shortcode behavior before implementation. Exercise valid and invalid shapes, scope, disabled contexts, budget/cache, escaping, empty and limited results. Run real SQLite and PostgreSQL examples and a confined viewer with data inside and outside the allowed subtree, including global scope. Compare the embedded rows and table with expected aggregates.
- [x] Render and exercise all three graphics in a real template. Test narrow widths, multiple instances, switching, pointer and touch inspection, keyboard/live text, focus, disclosure and accessibility with Playwright and axe. Cover gaps, nulls, zero and truncated data in model or integration tests. Regression-test the MRQL editor.
- [x] Publish the three recipes in editor help and the guide. Lint all built-in examples for both dialects and run the actual examples against populated fixtures. Check discovery via the docs endpoint or editor and build the documentation.
- [x] Run tagged Go, frontend unit and build checks. Exercise browser and CLI flows on ephemeral servers and run PostgreSQL checks. Record the focused results and scope limits here.

## Review

The three recipes ran against SQLite and PostgreSQL fixtures. The chart data and raw table matched the scoped aggregates for an administrator and a confined guest. The editor suggested the shortcode and rendered a keyboard-accessible preview. The application and docs builds passed, along with 3,091 frontend tests and 36 focused browser checks on each database.

Two additional interactions needed care. In the lightbox, reading reactive chart state during initialization caused the panel to recreate its contents and lose keyboard focus. After a paste upload, an in-place page refresh could retain the old plot while updating the table. The chart now initializes independently and remounts on a server refresh, which resets the selected measure and point. Browser tests cover both paths.

The first version uses inline, single-key queries. Query limits, the 50-bar cap and the 500-slot span limit keep large reports bounded. The table contains the returned groups, including those omitted by the bar cap.

Before publication, check the full suite results and require two independent reviews of the same commit. Record those outcomes on the pull request.
