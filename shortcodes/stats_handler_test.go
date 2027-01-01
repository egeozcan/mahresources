package shortcodes

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sampleGroupStats() *GroupStats {
	return &GroupStats{
		OwnResourcesCount:     3,
		OwnResourcesSize:      1536,
		OwnSubgroupsCount:     2,
		OwnNotesCount:         4,
		TreeResourcesCount:    1250,
		TreeResourcesSize:     1048576,
		TreeSubgroupsCount:    5,
		TreeMaxDepth:          3,
		TreeNotesCount:        18,
		RelatedResourcesCount: 7,
		RelatedNotesCount:     2,
		RelatedGroupsCount:    1,
		RelationsCount:        6,
		TagsCount:             4,
	}
}

func statsGroupCtx(id uint) MetaShortcodeContext {
	return MetaShortcodeContext{EntityType: "group", EntityID: id}
}

func TestStatsShortcode_AllMetricsAndFormats(t *testing.T) {
	calls := 0
	loader := func(_ context.Context, id uint) (*GroupStats, error) {
		calls++
		require.Equal(t, uint(42), id)
		return sampleGroupStats(), nil
	}
	reqCtx := WithGroupStatsLoader(context.Background(), loader)

	cases := []struct {
		input string
		want  string
	}{
		{`[stats metric="own_resources"]`, "3"},
		{`[stats metric="own_resource_size"]`, "1536"},
		{`[stats metric="own_resource_size" format="filesize"]`, "1.5 KB"},
		{`[stats metric="own_subgroups"]`, "2"},
		{`[stats metric="own_notes"]`, "4"},
		{`[stats metric="tree_resources"]`, "1250"},
		{`[stats metric="tree_resources" format="grouped"]`, "1,250"},
		{`[stats metric="tree_resources" format="compact"]`, "1.3K"},
		{`[stats metric="tree_resource_size"]`, "1048576"},
		{`[stats metric="tree_resource_size" format=" filesize "]`, "1024.0 KB"},
		{`[stats metric="tree_subgroups"]`, "5"},
		{`[stats metric="tree_depth"]`, "3"},
		{`[stats metric="tree_notes"]`, "18"},
		{`[stats metric="related_resources"]`, "7"},
		{`[stats metric="related_notes"]`, "2"},
		{`[stats metric="related_groups"]`, "1"},
		{`[stats metric="relations"]`, "6"},
		{`[stats metric="tags"]`, "4"},
		{`[stats metric="tree_subgroups" format="plural" one="subgroup" other="subgroups" zero="No subgroups"]`, "5 subgroups"},
	}

	for _, tc := range cases {
		got := Process(reqCtx, tc.input, statsGroupCtx(42), nil, nil)
		assert.Equal(t, tc.want, got, "input: %s", tc.input)
	}
	assert.Equal(t, len(cases), calls)

	// Zero renders as 0 by default, and respects plural zero=.
	zeroLoader := func(context.Context, uint) (*GroupStats, error) { return &GroupStats{}, nil }
	zeroCtx := WithGroupStatsLoader(context.Background(), zeroLoader)
	assert.Equal(t, "0", Process(zeroCtx, `[stats metric="own_resources" default="N/A"]`, statsGroupCtx(42), nil, nil))
	assert.Equal(t, "No resources", Process(zeroCtx, `[stats metric="own_resources" format="plural" one="resource" other="resources" zero="No resources"]`, statsGroupCtx(42), nil, nil))
}

func TestStatsShortcode_UnavailableWrongEntityAndErrors(t *testing.T) {
	// Loader nil -> unavailable comment EVEN on a non-group entity (public shares).
	for _, mctx := range []MetaShortcodeContext{
		statsGroupCtx(42),
		{EntityType: "note", EntityID: 7},
		{EntityType: "resource", EntityID: 8},
	} {
		got := Process(context.Background(), `[stats metric="own_resources"]`, mctx, nil, nil)
		assert.Equal(t, "<!-- mr:stats unavailable in this context -->", got)
	}

	// Wrong entity with loader present -> error marker.
	okLoader := func(context.Context, uint) (*GroupStats, error) { return sampleGroupStats(), nil }
	reqCtx := WithGroupStatsLoader(context.Background(), okLoader)
	got := Process(reqCtx, `[stats metric="own_resources"]`, MetaShortcodeContext{EntityType: "resource", EntityID: 8}, nil, nil)
	assert.Contains(t, got, "shortcode-error")
	assert.Contains(t, got, "[stats] works only on a group")

	// Unknown metric & disallowed format -> error marker.
	got = Process(reqCtx, `[stats metric="bogus"]`, statsGroupCtx(42), nil, nil)
	assert.Contains(t, got, "unknown metric")
	got = Process(reqCtx, `[stats metric="own_resources" format="upper"]`, statsGroupCtx(42), nil, nil)
	assert.Contains(t, got, "unknown format")

	// Missing group (nil, nil) -> default or empty (no error marker).
	nilCtx := WithGroupStatsLoader(context.Background(), func(context.Context, uint) (*GroupStats, error) { return nil, nil })
	assert.Equal(t, "", Process(nilCtx, `[stats metric="own_resources"]`, statsGroupCtx(42), nil, nil))
	assert.Equal(t, "—", Process(nilCtx, `[stats metric="own_resources" default="—"]`, statsGroupCtx(42), nil, nil))

	// ErrStatsUnavailable -> unavailable comment.
	unavailCtx := WithGroupStatsLoader(context.Background(), func(context.Context, uint) (*GroupStats, error) { return nil, ErrStatsUnavailable })
	assert.Equal(t, "<!-- mr:stats unavailable in this context -->", Process(unavailCtx, `[stats metric="own_resources"]`, statsGroupCtx(42), nil, nil))

	// Generic DB error never leaks raw SQL text.
	dbErrCtx := WithGroupStatsLoader(context.Background(), func(context.Context, uint) (*GroupStats, error) {
		return nil, errors.New("pq: secret internal sql error")
	})
	got = Process(dbErrCtx, `[stats metric="own_resources"]`, statsGroupCtx(42), nil, nil)
	assert.Contains(t, got, "could not load group statistics")
	assert.NotContains(t, got, "secret internal sql error")

	// Timeout error emits clean timeout marker.
	timeoutCtx := WithGroupStatsLoader(context.Background(), func(context.Context, uint) (*GroupStats, error) {
		return nil, context.DeadlineExceeded
	})
	got = Process(timeoutCtx, `[stats metric="own_resources"]`, statsGroupCtx(42), nil, nil)
	assert.Contains(t, got, "timed out")
}

func TestConditionalStat_Runtime(t *testing.T) {
	loader := func(context.Context, uint) (*GroupStats, error) { return sampleGroupStats(), nil }
	reqCtx := WithGroupStatsLoader(context.Background(), loader)

	// True branch, elseif, else, numbered stat2.
	assert.Equal(t, "big", Process(reqCtx, `[conditional stat="tree_resources" gt="1000"]big[else]small[/conditional]`, statsGroupCtx(42), nil, nil))
	assert.Equal(t, "mid", Process(reqCtx, `[conditional stat="own_resources" gt="10"]many[elseif stat="tree_subgroups" gte="5"]mid[else]none[/conditional]`, statsGroupCtx(42), nil, nil))
	assert.Equal(t, "both", Process(reqCtx, `[conditional stat="own_resources" eq="3" stat2="tree_depth" eq2="3"]both[/conditional]`, statsGroupCtx(42), nil, nil))
	assert.Equal(t, "", Process(reqCtx, `[conditional stat="own_resources" eq="3" stat2="tree_depth" eq2="9"]both[/conditional]`, statsGroupCtx(42), nil, nil))

	// Loader nil -> unavailable comment EVEN on a note (public share safe).
	got := Process(context.Background(), `[conditional stat="own_resources" gt="0"]yes[/conditional]`, MetaShortcodeContext{EntityType: "note", EntityID: 1}, nil, nil)
	assert.Equal(t, "<!-- mr:conditional stat= unavailable in this context -->", got)

	// ErrStatsUnavailable -> unavailable comment.
	unavailCtx := WithGroupStatsLoader(context.Background(), func(context.Context, uint) (*GroupStats, error) { return nil, ErrStatsUnavailable })
	got = Process(unavailCtx, `[conditional stat="own_resources" gt="0"]yes[/conditional]`, statsGroupCtx(42), nil, nil)
	assert.Equal(t, "<!-- mr:conditional stat= unavailable in this context -->", got)

	// Wrong entity with loader present -> shortcodeErrorMarker (NOT mrql-error).
	got = Process(reqCtx, `[conditional stat="own_resources" gt="0"]yes[/conditional]`, MetaShortcodeContext{EntityType: "resource", EntityID: 1}, nil, nil)
	assert.Contains(t, got, "shortcode-error")
	assert.NotContains(t, got, "mrql-error")

	// Generic DB error -> safe statsErrorHTML (NOT mrql-error, no SQL leak).
	dbErrCtx := WithGroupStatsLoader(context.Background(), func(context.Context, uint) (*GroupStats, error) {
		return nil, errors.New("sqlite3: secret table detail")
	})
	got = Process(dbErrCtx, `[conditional stat="own_resources" gt="0"]yes[/conditional]`, statsGroupCtx(42), nil, nil)
	assert.Contains(t, got, "could not load group statistics")
	assert.NotContains(t, got, "secret table detail")
	assert.NotContains(t, got, "mrql-error")

	// Missing group (nil, nil) -> empty/missing value.
	nilCtx := WithGroupStatsLoader(context.Background(), func(context.Context, uint) (*GroupStats, error) { return nil, nil })
	assert.Equal(t, "missing", Process(nilCtx, `[conditional stat="own_resources" empty="true"]missing[else]present[/conditional]`, statsGroupCtx(42), nil, nil))
}

func TestStatsAndConditionalStat_Lint(t *testing.T) {
	known := KnownFromBuiltins()
	lint := func(input string, opts LintOptions) []LintIssue {
		opts.Known = known
		return Lint(input, opts)
	}

	// Valid usages produce zero issues.
	assert.Empty(t, lint(`[stats metric="tree_resource_size" format="filesize"]`, LintOptions{EntityType: "group"}))
	assert.Empty(t, lint(`[stats metric="own_resources" format="plural" one="resource" other="resources" zero="None"]`, LintOptions{EntityType: "group"}))
	assert.Empty(t, lint(`[conditional stat="tree_subgroups" gt="0"]has kids[elseif stat="own_resources" gt="0"]own[/conditional]`, LintOptions{EntityType: "group"}))

	// Typo metric & non-numeric format flagged.
	issues := lint(`[stats metric="typo_metric"]`, LintOptions{EntityType: "group"})
	require.NotEmpty(t, issues)
	assert.Contains(t, issues[0].Message, `unknown metric "typo_metric"`)

	issues = lint(`[stats metric="own_resources" format="upper"]`, LintOptions{EntityType: "group"})
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0].Message, `format "upper"`)

	// Wrong entity type & carrier slot flagged for both [stats] and [conditional stat=].
	issues = lint(`[stats metric="own_resources"]`, LintOptions{EntityType: "resource"})
	require.NotEmpty(t, issues)
	assert.Contains(t, issues[0].Message, "[stats] works only on a group")

	issues = lint(`[stats metric="own_resources"]`, LintOptions{EntityType: "group", Carrier: true})
	require.NotEmpty(t, issues)
	assert.Contains(t, issues[0].Message, "[stats] works only on a group")

	issues = lint(`[conditional stat="own_resources" gt="0"]yes[/conditional]`, LintOptions{EntityType: "resource"})
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0].Message, "[conditional] stat= works only on a group")

	issues = lint(`[conditional stat="own_resources" gt="0"]yes[/conditional]`, LintOptions{EntityType: "group", Carrier: true})
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0].Message, "[conditional] stat= works only on a group")

	// Bogus stat on wrong entity emits only one error (no duplicate).
	issues = lint(`[conditional stat="bogus" gt="0"]yes[/conditional]`, LintOptions{EntityType: "resource"})
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0].Message, `unknown stat "bogus"`)

	// Empty stat="" emits only conditionProblem's error (not "needs a source" too).
	issues = lint(`[conditional stat="" gt="0"]yes[/conditional]`, LintOptions{EntityType: "group"})
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0].Message, "needs a group statistic metric name")

	// Empty stat2="" is caught.
	issues = lint(`[conditional stat="own_resources" gt="0" stat2="" gt2="0"]yes[/conditional]`, LintOptions{EntityType: "group"})
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0].Message, "stat2=")

	// Conflict with tag=.
	issues = lint(`[conditional tag="vip" stat="own_resources" gt="0"]yes[/conditional]`, LintOptions{EntityType: "group"})
	require.NotEmpty(t, issues)
	assert.Contains(t, issues[0].Message, "tag= is a complete test")

	// Public share flags both [stats] and [conditional stat=].
	issues = lint(`[stats metric="own_resources"]`, LintOptions{EntityType: "note", PublicShare: true})
	var shareMsgs []string
	for _, iss := range issues {
		shareMsgs = append(shareMsgs, iss.Message)
	}
	assert.True(t, strings.Contains(strings.Join(shareMsgs, "\n"), "renders nothing on a share page"))

	issues = lint(`[conditional stat="own_resources" gt="0"]x[/conditional]`, LintOptions{EntityType: "note", PublicShare: true})
	shareMsgs = nil
	for _, iss := range issues {
		shareMsgs = append(shareMsgs, iss.Message)
	}
	assert.True(t, strings.Contains(strings.Join(shareMsgs, "\n"), "[conditional stat=…] renders nothing on a share page"))
}
