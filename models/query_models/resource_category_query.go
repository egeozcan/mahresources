package query_models

type ResourceCategoryCreator struct {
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
	CustomPreview               string
	CustomPreviewCSS            string
	CustomLightbox              string
	CustomLightboxCSS           string
	CustomCell                  string
	CustomCellCSS               string
	CustomCellHeader            string
	CustomCellHeaderCSS         string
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
	CustomDetailPreview         string
	CustomDetailPreviewCSS      string
	CustomCardPreview           string
	CustomCardPreviewCSS        string
	CustomCSS                   string
	MetaSchema                  string
	MetadataIndexes             *string
	AutoDetectRules             string
	SectionConfig               string
	// RevisionApplied lists what the edit form applied before this save (a
	// preset, AI generation, copy from another carrier, a loaded revision).
	// The server keeps only the entries it recognises. See models.SanitizeRevisionApplied.
	RevisionApplied []string `json:"revisionApplied,omitempty" schema:"revisionApplied"`
}

type ResourceCategoryEditor struct {
	ResourceCategoryCreator
	ID uint
}

type ResourceCategoryQuery struct {
	Name        string
	Description string
}
