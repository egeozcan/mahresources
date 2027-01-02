package query_models

type CategoryCreator struct {
	Name        string
	Description string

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
	CustomOwnEntities           string
	CustomOwnEntitiesCSS        string
	CustomStatistics            string
	CustomStatisticsCSS         string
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

type CategoryEditor struct {
	CategoryCreator
	ID uint
}

type CategoryQuery struct {
	Name          string
	Description   string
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
