package query_models

type NoteCreator struct {
	Name        string
	Description string
	Tags        []uint
	Groups      []uint
	Resources   []uint
	Meta        string
	StartDate   string
	EndDate     string
	OwnerId     uint
	NoteTypeId  uint
}

type NoteEditor struct {
	NoteCreator
	ID uint
}

type NoteQuery struct {
	Name string
	// ExactName keeps only rows whose whole name equals it, case-insensitively,
	// as MRQL compares names. The list-page MRQL bar resolves a quoted name to
	// its entity through it.
	ExactName       string
	Description     string
	OwnerId         uint
	Groups          []uint
	Tags            []uint
	CreatedBefore   string
	CreatedAfter    string
	UpdatedBefore   string
	UpdatedAfter    string
	StartDateBefore string
	StartDateAfter  string
	EndDateBefore   string
	EndDateAfter    string
	SortBy          []string
	Ids             []uint
	MetaQuery       []ColumnMeta
	NoteTypeId      uint
	NoteTypeIds     []uint
	Shared          *bool
	// MRQL is an optional MRQL filter expression (package 5 list-page bar),
	// parsed with mrql.ParseFilter (type = "note" implied). Empty = no filter.
	MRQL string

	// TimelineBucket ("created" or "updated"), TimelineBucketStart and
	// TimelineBucketEnd (instants, end exclusive) name one timeline bar, so the
	// list a bar drills down to holds exactly the rows the bar counts.
	TimelineBucket      string
	TimelineBucketStart string
	TimelineBucketEnd   string

	// CalendarDate (created, updated, startDate, endDate, meta.<key>) and CalendarDay
	// (YYYY-MM-DD) name one day of the calendar view, so the list a day links to
	// holds exactly the rows the day counts. CalendarDate alone narrows nothing.
	CalendarDate string
	CalendarDay  string

	// HasSchemaConflict restricts results to notes currently recorded in schema_conflicts.
	HasSchemaConflict bool
}

type NoteTypeEditor struct {
	ID                          uint
	Name                        string
	Description                 string
	CustomHeader                string
	CustomHeaderCSS             string
	CustomSidebar               string
	CustomSidebarCSS            string
	CustomSummary               string
	CustomSummaryCSS            string
	CustomAvatar                string
	CustomAvatarCSS             string
	CustomListHeader            string
	CustomListHeaderCSS         string
	CustomDetailFooter          string
	CustomDetailFooterCSS       string
	CustomListFooter            string
	CustomListFooterCSS         string
	CustomHoverCard             string
	CustomHoverCardCSS          string
	CustomPanelSummary          string
	CustomPanelSummaryCSS       string
	CustomDetailBody            string
	CustomDetailBodyCSS         string
	CustomRelatedEntities       string
	CustomRelatedEntitiesCSS    string
	CustomSidebarFooter         string
	CustomSidebarFooterCSS      string
	CustomCardFooter            string
	CustomCardFooterCSS         string
	CustomCalendarEntry         string
	CustomCalendarEntryCSS      string
	CustomListEmpty             string
	CustomListEmptyCSS          string
	CustomFormGuide             string
	CustomFormGuideCSS          string
	CustomShareHeader           string
	CustomShareHeaderCSS        string
	CustomShareFooter           string
	CustomShareFooterCSS        string
	ApplyTemplatesToShares      bool
	CustomMRQLResult            string
	CustomMRQLResultCSS         string
	CustomEntityPickerResult    string
	CustomEntityPickerResultCSS string
	CustomDetailTitle           string
	CustomDetailTitleCSS        string
	CustomDetailDescription     string
	CustomDetailDescriptionCSS  string
	CustomCardTitle             string
	CustomCardTitleCSS          string
	CustomCardDescription       string
	CustomCardDescriptionCSS    string
	CustomCSS                   string
	MetaSchema                  string
	MetadataIndexes             *string
	SectionConfig               string
	// RevisionApplied lists what the edit form applied before this save (a
	// preset, AI generation, copy from another carrier, a loaded revision).
	// The server keeps only the entries it recognises. See models.SanitizeRevisionApplied.
	RevisionApplied []string `json:"revisionApplied,omitempty" schema:"revisionApplied"`
}

type NoteTypeQuery struct {
	Name        string
	Description string
}
