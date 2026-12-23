package api_handlers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"mahresources/application_context"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
)

const (
	defaultTimelineGranularity = "monthly"
	defaultTimelineColumns     = 15
	maxTimelineColumns         = 60
)

// parseTimelineParams extracts the timeline-specific query parameters from
// already-validated query values: granularity (default "monthly"), anchor
// (default today), and columns (default 15, max 60).
func parseTimelineParams(values url.Values) (string, time.Time, int) {
	granularity := values.Get("granularity")
	switch granularity {
	case "yearly", "monthly", "weekly":
		// valid
	default:
		granularity = defaultTimelineGranularity
	}

	anchor := time.Now().UTC()
	if anchorStr := values.Get("anchor"); anchorStr != "" {
		if parsed, err := time.Parse("2006-01-02", anchorStr); err == nil {
			anchor = parsed
		}
	}

	columns := defaultTimelineColumns
	if colVal := values.Get("columns"); colVal != "" {
		if c, err := strconv.Atoi(colVal); err == nil && c > 0 && c <= maxTimelineColumns {
			columns = c
		}
	}

	return granularity, anchor, columns
}

// decodeTimelineQuery parses the raw URL query string strictly, decodes it
// into query (rejecting conflicting parameter spellings/values), and
// optionally populates MetaQuery. On error it writes a 400 JSON response and
// returns ok=false.
func decodeTimelineQuery(writer http.ResponseWriter, request *http.Request, query any, fillMeta bool) (url.Values, bool) {
	values, err := query_models.ParseQueryStrict(request.URL.RawQuery)
	if err != nil {
		writer.Header().Set("Content-Type", constants.JSON)
		writer.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(writer).Encode(map[string]string{"error": err.Error()})
		return nil, false
	}
	if err := decoder.Decode(query, values); err != nil {
		writer.Header().Set("Content-Type", constants.JSON)
		writer.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(writer).Encode(map[string]string{"error": err.Error()})
		return nil, false
	}
	if fillMeta {
		query_models.FillMetaQueryFromValues(values, query)
	}
	return values, true
}

// bucketContainsToday reports whether the given bucket boundary contains
// the current date (in UTC).
func bucketContainsToday(b application_context.BucketBoundary) bool {
	now := time.Now().UTC()
	return !now.Before(b.Start) && now.Before(b.End)
}

// computeHasMore determines the hasMore flags for a timeline response.
// hasMore.left is always true (there is always older data to scroll to).
// hasMore.right is false when the rightmost bucket contains today.
func computeHasMore(boundaries []application_context.BucketBoundary) models.TimelineHasMore {
	hasMore := models.TimelineHasMore{
		Left:  true,
		Right: true,
	}
	if len(boundaries) > 0 {
		rightmost := boundaries[len(boundaries)-1]
		if bucketContainsToday(rightmost) {
			hasMore.Right = false
		}
	}
	return hasMore
}

// timelineErrorStatus maps a timeline-count error to an HTTP status: a bad
// list-page MRQL filter (the `mrql=` parameter) is caller error (400, matching
// the list endpoints), or a filter that ran out of time (504); everything else is a server error.
func timelineErrorStatus(err error) int {
	if isMRQLFilterError(err) {
		return mrqlFilterErrorStatus(err)
	}
	return http.StatusInternalServerError
}

// GetResourceTimelineHandler returns an HTTP handler that produces timeline
// bucket counts for resources, filtered by the standard resource query params.
func GetResourceTimelineHandler(ctx TimelineContext) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var query query_models.ResourceSearchQuery
		values, ok := decodeTimelineQuery(writer, request, &query, true)
		if !ok {
			return
		}

		granularity, anchor, columns := parseTimelineParams(values)
		boundaries := application_context.GenerateBucketBoundaries(granularity, anchor, columns)

		buckets, err := ctx.GetResourceTimelineCounts(&query, boundaries)
		if err != nil {
			writer.Header().Set("Content-Type", constants.JSON)
			writer.WriteHeader(timelineErrorStatus(err))
			_ = json.NewEncoder(writer).Encode(map[string]string{"error": err.Error()})
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(models.TimelineResponse{
			Buckets: buckets,
			HasMore: computeHasMore(boundaries),
		})
	}
}

// GetNoteTimelineHandler returns an HTTP handler that produces timeline
// bucket counts for notes, filtered by the standard note query params.
func GetNoteTimelineHandler(ctx TimelineContext) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var query query_models.NoteQuery
		values, ok := decodeTimelineQuery(writer, request, &query, true)
		if !ok {
			return
		}

		granularity, anchor, columns := parseTimelineParams(values)
		boundaries := application_context.GenerateBucketBoundaries(granularity, anchor, columns)

		buckets, err := ctx.GetNoteTimelineCounts(&query, boundaries)
		if err != nil {
			writer.Header().Set("Content-Type", constants.JSON)
			writer.WriteHeader(timelineErrorStatus(err))
			_ = json.NewEncoder(writer).Encode(map[string]string{"error": err.Error()})
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(models.TimelineResponse{
			Buckets: buckets,
			HasMore: computeHasMore(boundaries),
		})
	}
}

// GetGroupTimelineHandler returns an HTTP handler that produces timeline
// bucket counts for groups, filtered by the standard group query params.
func GetGroupTimelineHandler(ctx TimelineContext) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var query query_models.GroupQuery
		values, ok := decodeTimelineQuery(writer, request, &query, true)
		if !ok {
			return
		}

		granularity, anchor, columns := parseTimelineParams(values)
		boundaries := application_context.GenerateBucketBoundaries(granularity, anchor, columns)

		buckets, err := ctx.GetGroupTimelineCounts(&query, boundaries)
		if err != nil {
			writer.Header().Set("Content-Type", constants.JSON)
			writer.WriteHeader(timelineErrorStatus(err))
			_ = json.NewEncoder(writer).Encode(map[string]string{"error": err.Error()})
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(models.TimelineResponse{
			Buckets: buckets,
			HasMore: computeHasMore(boundaries),
		})
	}
}

// GetTagTimelineHandler returns an HTTP handler that produces timeline
// bucket counts for tags, filtered by the standard tag query params.
func GetTagTimelineHandler(ctx TimelineContext) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var query query_models.TagQuery
		values, ok := decodeTimelineQuery(writer, request, &query, false)
		if !ok {
			return
		}

		granularity, anchor, columns := parseTimelineParams(values)
		boundaries := application_context.GenerateBucketBoundaries(granularity, anchor, columns)

		buckets, err := ctx.GetTagTimelineCounts(&query, boundaries)
		if err != nil {
			writer.Header().Set("Content-Type", constants.JSON)
			writer.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(writer).Encode(map[string]string{"error": err.Error()})
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(models.TimelineResponse{
			Buckets: buckets,
			HasMore: computeHasMore(boundaries),
		})
	}
}

// GetCategoryTimelineHandler returns an HTTP handler that produces timeline
// bucket counts for categories, filtered by the standard category query params.
func GetCategoryTimelineHandler(ctx TimelineContext) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var query query_models.CategoryQuery
		values, ok := decodeTimelineQuery(writer, request, &query, false)
		if !ok {
			return
		}

		granularity, anchor, columns := parseTimelineParams(values)
		boundaries := application_context.GenerateBucketBoundaries(granularity, anchor, columns)

		buckets, err := ctx.GetCategoryTimelineCounts(&query, boundaries)
		if err != nil {
			writer.Header().Set("Content-Type", constants.JSON)
			writer.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(writer).Encode(map[string]string{"error": err.Error()})
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(models.TimelineResponse{
			Buckets: buckets,
			HasMore: computeHasMore(boundaries),
		})
	}
}

// GetQueryTimelineHandler returns an HTTP handler that produces timeline
// bucket counts for queries, filtered by the standard query query params.
func GetQueryTimelineHandler(ctx TimelineContext) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var query query_models.QueryQuery
		values, ok := decodeTimelineQuery(writer, request, &query, false)
		if !ok {
			return
		}

		granularity, anchor, columns := parseTimelineParams(values)
		boundaries := application_context.GenerateBucketBoundaries(granularity, anchor, columns)

		buckets, err := ctx.GetQueryTimelineCounts(&query, boundaries)
		if err != nil {
			writer.Header().Set("Content-Type", constants.JSON)
			writer.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(writer).Encode(map[string]string{"error": err.Error()})
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(models.TimelineResponse{
			Buckets: buckets,
			HasMore: computeHasMore(boundaries),
		})
	}
}
