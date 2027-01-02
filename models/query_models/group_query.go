package query_models

type GroupCreator struct {
	Name        string
	Description string
	Tags        []uint
	Groups      []uint
	CategoryId  uint
	OwnerId     uint
	Meta        string
	URL         string
}

type GroupEditor struct {
	GroupCreator
	ID uint
}

type GroupQuery struct {
	Name string
	// ExactName keeps only rows whose whole name equals it, case-insensitively,
	// as MRQL compares names. The list-page MRQL bar resolves a quoted name to
	// its entity through it.
	ExactName             string
	SearchParentsForName  bool
	SearchChildrenForName bool
	Description           string
	Tags                  []uint
	SearchParentsForTags  bool
	SearchChildrenForTags bool
	Notes                 []uint
	Groups                []uint
	OwnerId               uint
	Resources             []uint
	Categories            []uint
	CategoryId            uint
	CreatedBefore         string
	CreatedAfter          string
	UpdatedBefore         string
	UpdatedAfter          string
	RelationTypeId        uint
	RelationSide          uint
	MetaQuery             []ColumnMeta
	SortBy                []string
	URL                   string
	Ids                   []uint
	// MRQL is an optional MRQL filter expression (package 5 list-page bar),
	// parsed with mrql.ParseFilter (type = "group" implied). Empty = no filter.
	MRQL string

	// TimelineBucket ("created" or "updated"), TimelineBucketStart and
	// TimelineBucketEnd (instants, end exclusive) name one timeline bar, so the
	// list a bar drills down to holds exactly the rows the bar counts.
	TimelineBucket      string
	TimelineBucketStart string
	TimelineBucketEnd   string

	// CalendarDate (created, updated, meta.<key>) and CalendarDay
	// (YYYY-MM-DD) name one day of the calendar view, so the list a day links to
	// holds exactly the rows the day counts. CalendarDate alone narrows nothing.
	CalendarDate string
	CalendarDay  string

	// HasSchemaConflict restricts results to groups currently recorded in schema_conflicts.
	HasSchemaConflict bool
}
