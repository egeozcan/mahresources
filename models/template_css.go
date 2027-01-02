package models

// TemplateCSSParts lists the shared and per-slot global styles in their stable
// cascade order. The template engine joins them (shortcodes.JoinCSS), removing
// each one's template comments on its own first.
func (c Category) TemplateCSSParts() []string {
	parts := []string{c.CustomCSS}
	if c.CustomHeaderCSS != "" {
		parts = append(parts, c.CustomHeaderCSS)
	}
	if c.CustomDetailBodyCSS != "" {
		parts = append(parts, c.CustomDetailBodyCSS)
	}
	if c.CustomDetailFooterCSS != "" {
		parts = append(parts, c.CustomDetailFooterCSS)
	}
	if c.CustomSidebarCSS != "" {
		parts = append(parts, c.CustomSidebarCSS)
	}
	if c.CustomSidebarFooterCSS != "" {
		parts = append(parts, c.CustomSidebarFooterCSS)
	}
	if c.CustomSummaryCSS != "" {
		parts = append(parts, c.CustomSummaryCSS)
	}
	if c.CustomAvatarCSS != "" {
		parts = append(parts, c.CustomAvatarCSS)
	}
	if c.CustomHoverCardCSS != "" {
		parts = append(parts, c.CustomHoverCardCSS)
	}
	if c.CustomPanelSummaryCSS != "" {
		parts = append(parts, c.CustomPanelSummaryCSS)
	}
	if c.CustomCardFooterCSS != "" {
		parts = append(parts, c.CustomCardFooterCSS)
	}
	if c.CustomCalendarEntryCSS != "" {
		parts = append(parts, c.CustomCalendarEntryCSS)
	}
	if c.CustomRelatedEntitiesCSS != "" {
		parts = append(parts, c.CustomRelatedEntitiesCSS)
	}
	if c.CustomOwnEntitiesCSS != "" {
		parts = append(parts, c.CustomOwnEntitiesCSS)
	}
	if c.CustomStatisticsCSS != "" {
		parts = append(parts, c.CustomStatisticsCSS)
	}
	if c.CustomListHeaderCSS != "" {
		parts = append(parts, c.CustomListHeaderCSS)
	}
	if c.CustomListFooterCSS != "" {
		parts = append(parts, c.CustomListFooterCSS)
	}
	if c.CustomListEmptyCSS != "" {
		parts = append(parts, c.CustomListEmptyCSS)
	}
	if c.CustomFormGuideCSS != "" {
		parts = append(parts, c.CustomFormGuideCSS)
	}
	if c.CustomMRQLResultCSS != "" {
		parts = append(parts, c.CustomMRQLResultCSS)
	}
	if c.CustomDetailTitleCSS != "" {
		parts = append(parts, c.CustomDetailTitleCSS)
	}
	if c.CustomDetailDescriptionCSS != "" {
		parts = append(parts, c.CustomDetailDescriptionCSS)
	}
	if c.CustomCardTitleCSS != "" {
		parts = append(parts, c.CustomCardTitleCSS)
	}
	if c.CustomCardDescriptionCSS != "" {
		parts = append(parts, c.CustomCardDescriptionCSS)
	}
	return parts
}
func (c ResourceCategory) TemplateCSSParts() []string {
	parts := []string{c.CustomCSS}
	if c.CustomHeaderCSS != "" {
		parts = append(parts, c.CustomHeaderCSS)
	}
	if c.CustomDetailBodyCSS != "" {
		parts = append(parts, c.CustomDetailBodyCSS)
	}
	if c.CustomDetailFooterCSS != "" {
		parts = append(parts, c.CustomDetailFooterCSS)
	}
	if c.CustomSidebarCSS != "" {
		parts = append(parts, c.CustomSidebarCSS)
	}
	if c.CustomSidebarFooterCSS != "" {
		parts = append(parts, c.CustomSidebarFooterCSS)
	}
	if c.CustomPreviewCSS != "" {
		parts = append(parts, c.CustomPreviewCSS)
	}
	if c.CustomLightboxCSS != "" {
		parts = append(parts, c.CustomLightboxCSS)
	}
	if c.CustomSummaryCSS != "" {
		parts = append(parts, c.CustomSummaryCSS)
	}
	if c.CustomAvatarCSS != "" {
		parts = append(parts, c.CustomAvatarCSS)
	}
	if c.CustomHoverCardCSS != "" {
		parts = append(parts, c.CustomHoverCardCSS)
	}
	if c.CustomPanelSummaryCSS != "" {
		parts = append(parts, c.CustomPanelSummaryCSS)
	}
	if c.CustomCardFooterCSS != "" {
		parts = append(parts, c.CustomCardFooterCSS)
	}
	if c.CustomCalendarEntryCSS != "" {
		parts = append(parts, c.CustomCalendarEntryCSS)
	}
	if c.CustomRelatedEntitiesCSS != "" {
		parts = append(parts, c.CustomRelatedEntitiesCSS)
	}
	if c.CustomCellCSS != "" {
		parts = append(parts, c.CustomCellCSS)
	}
	if c.CustomCellHeaderCSS != "" {
		parts = append(parts, c.CustomCellHeaderCSS)
	}
	if c.CustomListHeaderCSS != "" {
		parts = append(parts, c.CustomListHeaderCSS)
	}
	if c.CustomListFooterCSS != "" {
		parts = append(parts, c.CustomListFooterCSS)
	}
	if c.CustomListEmptyCSS != "" {
		parts = append(parts, c.CustomListEmptyCSS)
	}
	if c.CustomFormGuideCSS != "" {
		parts = append(parts, c.CustomFormGuideCSS)
	}
	if c.CustomMRQLResultCSS != "" {
		parts = append(parts, c.CustomMRQLResultCSS)
	}
	if c.CustomDetailTitleCSS != "" {
		parts = append(parts, c.CustomDetailTitleCSS)
	}
	if c.CustomDetailDescriptionCSS != "" {
		parts = append(parts, c.CustomDetailDescriptionCSS)
	}
	if c.CustomCardTitleCSS != "" {
		parts = append(parts, c.CustomCardTitleCSS)
	}
	if c.CustomCardDescriptionCSS != "" {
		parts = append(parts, c.CustomCardDescriptionCSS)
	}
	if c.CustomDetailPreviewCSS != "" {
		parts = append(parts, c.CustomDetailPreviewCSS)
	}
	if c.CustomCardPreviewCSS != "" {
		parts = append(parts, c.CustomCardPreviewCSS)
	}
	return parts
}
func (c NoteType) TemplateCSSParts() []string {
	parts := []string{c.CustomCSS}
	if c.CustomHeaderCSS != "" {
		parts = append(parts, c.CustomHeaderCSS)
	}
	if c.CustomDetailBodyCSS != "" {
		parts = append(parts, c.CustomDetailBodyCSS)
	}
	if c.CustomDetailFooterCSS != "" {
		parts = append(parts, c.CustomDetailFooterCSS)
	}
	if c.CustomSidebarCSS != "" {
		parts = append(parts, c.CustomSidebarCSS)
	}
	if c.CustomSidebarFooterCSS != "" {
		parts = append(parts, c.CustomSidebarFooterCSS)
	}
	if c.CustomSummaryCSS != "" {
		parts = append(parts, c.CustomSummaryCSS)
	}
	if c.CustomAvatarCSS != "" {
		parts = append(parts, c.CustomAvatarCSS)
	}
	if c.CustomHoverCardCSS != "" {
		parts = append(parts, c.CustomHoverCardCSS)
	}
	if c.CustomPanelSummaryCSS != "" {
		parts = append(parts, c.CustomPanelSummaryCSS)
	}
	if c.CustomCardFooterCSS != "" {
		parts = append(parts, c.CustomCardFooterCSS)
	}
	if c.CustomCalendarEntryCSS != "" {
		parts = append(parts, c.CustomCalendarEntryCSS)
	}
	if c.CustomRelatedEntitiesCSS != "" {
		parts = append(parts, c.CustomRelatedEntitiesCSS)
	}
	if c.CustomListHeaderCSS != "" {
		parts = append(parts, c.CustomListHeaderCSS)
	}
	if c.CustomListFooterCSS != "" {
		parts = append(parts, c.CustomListFooterCSS)
	}
	if c.CustomListEmptyCSS != "" {
		parts = append(parts, c.CustomListEmptyCSS)
	}
	if c.CustomFormGuideCSS != "" {
		parts = append(parts, c.CustomFormGuideCSS)
	}
	if c.CustomMRQLResultCSS != "" {
		parts = append(parts, c.CustomMRQLResultCSS)
	}
	if c.CustomDetailTitleCSS != "" {
		parts = append(parts, c.CustomDetailTitleCSS)
	}
	if c.CustomDetailDescriptionCSS != "" {
		parts = append(parts, c.CustomDetailDescriptionCSS)
	}
	if c.CustomCardTitleCSS != "" {
		parts = append(parts, c.CustomCardTitleCSS)
	}
	if c.CustomCardDescriptionCSS != "" {
		parts = append(parts, c.CustomCardDescriptionCSS)
	}
	return parts
}
