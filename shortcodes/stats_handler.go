package shortcodes

import (
	"context"
	"errors"
	"fmt"
	"html"
	"reflect"
	"strconv"
	"strings"
)

// GroupStats holds direct, subtree, and association counts and logical storage
// sizes for one group, decoupled from models/contracts so shortcodes stays free
// of database imports.
type GroupStats struct {
	OwnResourcesCount     int64
	OwnResourcesSize      int64
	OwnSubgroupsCount     int64
	OwnNotesCount         int64
	TreeResourcesCount    int64
	TreeResourcesSize     int64
	TreeSubgroupsCount    int64
	TreeMaxDepth          int64
	TreeNotesCount        int64
	RelatedResourcesCount int64
	RelatedNotesCount     int64
	RelatedGroupsCount    int64
	RelationsCount        int64
	TagsCount             int64
}

// GroupStatsLoader loads GroupStats for groupID as seen by the request's
// principal. Returning (nil, nil) indicates the group is missing or not
// visible to the principal. It is injected per render via WithGroupStatsLoader.
type GroupStatsLoader func(ctx context.Context, groupID uint) (*GroupStats, error)

// ErrStatsBudget is returned (wrapped with a message naming the limit) when the
// page query budget refuses a [stats] / [conditional stat=] lookup.
var ErrStatsBudget = errors.New("stats: budget")

// ErrStatsUnavailable is returned when the active principal binding cannot
// safely evaluate group statistics (for example, WithMRQLPrincipal).
var ErrStatsUnavailable = errors.New("stats: unavailable for this principal binding")

const (
	statsUnavailable          = "stats unavailable in this context"
	statsTypeProblem          = `[stats] works only on a group; use [using type="group" …] to target one`
	conditionalStatTypeErrMsg = `[conditional] stat= works only on a group; use [using type="group" …] to target one`
)

// errStatsWrongEntity is a templateMistake so renderConditional emits an
// author-facing shortcodeErrorMarker rather than an MRQL error box.
var errStatsWrongEntity = &templateMistake{msg: conditionalStatTypeErrMsg}

// statsLookupError wraps non-unavailable loader errors raised inside
// [conditional stat=] so renderConditional formats them through statsErrorHTML
// rather than leaking raw SQL/DB errors through mrqlErrorHTML.
type statsLookupError struct {
	err error
}

func (e *statsLookupError) Error() string { return e.err.Error() }
func (e *statsLookupError) Unwrap() error { return e.err }

type groupStatsLoaderKey struct{}

// WithGroupStatsLoader returns a context carrying loader for [stats] and
// [conditional stat=]. Passing nil makes them render their unavailable comment.
func WithGroupStatsLoader(ctx context.Context, loader GroupStatsLoader) context.Context {
	return context.WithValue(ctx, groupStatsLoaderKey{}, loader)
}

func groupStatsLoaderFrom(ctx context.Context) GroupStatsLoader {
	if ctx == nil {
		return nil
	}
	l, _ := ctx.Value(groupStatsLoaderKey{}).(GroupStatsLoader)
	return l
}

// groupStatMetrics is the closed, ordered list of supported metric names for
// [stats metric="..."] and [conditional stat="..."].
var groupStatMetrics = []string{
	"own_resources",
	"own_resource_size",
	"own_subgroups",
	"own_notes",
	"tree_resources",
	"tree_resource_size",
	"tree_subgroups",
	"tree_depth",
	"tree_notes",
	"related_resources",
	"related_notes",
	"related_groups",
	"relations",
	"tags",
}

var groupStatMetricSet = func() map[string]bool {
	m := make(map[string]bool, len(groupStatMetrics))
	for _, name := range groupStatMetrics {
		m[name] = true
	}
	return m
}()

// isValidGroupStatMetric reports whether name is a supported group stat metric.
func isValidGroupStatMetric(name string) bool {
	return groupStatMetricSet[name]
}

// statsMetricValue reads metric from stats.
func statsMetricValue(stats *GroupStats, metric string) (int64, bool) {
	if stats == nil {
		return 0, false
	}
	switch metric {
	case "own_resources":
		return stats.OwnResourcesCount, true
	case "own_resource_size":
		return stats.OwnResourcesSize, true
	case "own_subgroups":
		return stats.OwnSubgroupsCount, true
	case "own_notes":
		return stats.OwnNotesCount, true
	case "tree_resources":
		return stats.TreeResourcesCount, true
	case "tree_resource_size":
		return stats.TreeResourcesSize, true
	case "tree_subgroups":
		return stats.TreeSubgroupsCount, true
	case "tree_depth":
		return stats.TreeMaxDepth, true
	case "tree_notes":
		return stats.TreeNotesCount, true
	case "related_resources":
		return stats.RelatedResourcesCount, true
	case "related_notes":
		return stats.RelatedNotesCount, true
	case "related_groups":
		return stats.RelatedGroupsCount, true
	case "relations":
		return stats.RelationsCount, true
	case "tags":
		return stats.TagsCount, true
	default:
		return 0, false
	}
}

// statsFormatAllowed reports whether format (already trimmed) is valid on
// [stats]: empty (plain integer) or any numeric format in valueFormats.
func statsFormatAllowed(format string) bool {
	if format == "" {
		return true
	}
	f, ok := valueFormatByName[format]
	return ok && f.Numeric
}

// statsErrorHTML converts a GroupStatsLoader failure into a safe author-facing
// marker, never leaking raw SQL or database error text onto the page.
func statsErrorHTML(name string, err error) string {
	switch {
	case errors.Is(err, ErrStatsBudget):
		return shortcodeErrorMarker(name, err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return shortcodeErrorMarker(name, "group statistics query timed out")
	default:
		return shortcodeErrorMarker(name, "could not load group statistics")
	}
}

// RenderStatsShortcode expands [stats metric="..." format="..." ...].
// Always HTML-escapes output (no raw= attribute, mirroring [calc]).
func RenderStatsShortcode(reqCtx context.Context, sc Shortcode, ctx MetaShortcodeContext) string {
	// Check loader before entity type so surfaces without a loader (public
	// shares, entity pickers, template-run tools) always render the unavailable
	// comment rather than a wrong-entity error box.
	loader := groupStatsLoaderFrom(reqCtx)
	if loader == nil {
		return shortcodeComment(statsUnavailable)
	}
	if ctx.EntityType != "group" || ctx.EntityID == 0 {
		return shortcodeErrorMarker("stats", statsTypeProblem)
	}

	metric := strings.TrimSpace(sc.Attrs["metric"])
	if metric == "" {
		return shortcodeErrorMarker("stats", `[stats] requires a "metric" attribute`)
	}
	if !isValidGroupStatMetric(metric) {
		return shortcodeErrorMarker("stats", fmt.Sprintf("unknown metric %q", metric))
	}

	format := strings.TrimSpace(sc.Attrs["format"])
	if !statsFormatAllowed(format) {
		return shortcodeErrorMarker("stats", fmt.Sprintf("unknown format %q", format))
	}

	stats, err := loader(reqCtx, ctx.EntityID)
	if err != nil {
		if errors.Is(err, ErrStatsUnavailable) {
			return shortcodeComment(statsUnavailable)
		}
		return statsErrorHTML("stats", err)
	}
	if stats == nil {
		return html.EscapeString(sc.Attrs["default"])
	}

	val, ok := statsMetricValue(stats, metric)
	if !ok {
		return html.EscapeString(sc.Attrs["default"])
	}

	var text string
	if format == "" {
		text = strconv.FormatInt(val, 10)
	} else {
		spec := ctx.valueSpec(sc.Attrs)
		spec.Format = format
		spec.Layout = "" // [stats] has no layout attribute
		if formatted, ok := applyValueFormat(reflect.ValueOf(val), spec); ok {
			text = formatted
		} else {
			text = strconv.FormatInt(val, 10)
		}
	}

	if ctx.scalarObserver != nil {
		ctx.scalarObserver(text)
	}
	return html.EscapeString(text)
}
