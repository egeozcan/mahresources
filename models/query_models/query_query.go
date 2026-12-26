package query_models

type QueryCreator struct {
	Name        string
	Text        string
	Template    string
	Description string
}

type QueryEditor struct {
	QueryCreator
	ID uint
}

type QueryQuery struct {
	Name          string
	Text          string
	CreatedBefore string
	CreatedAfter  string
	UpdatedBefore string
	UpdatedAfter  string
	SortBy        []string

	// TimelineBucket ("created" or "updated"), TimelineBucketStart and
	// TimelineBucketEnd (instants, end exclusive) name one timeline bar, so the
	// list a bar drills down to holds exactly the rows the bar counts.
	TimelineBucket      string
	TimelineBucketStart string
	TimelineBucketEnd   string
}

type QueryParameters = map[string]any
