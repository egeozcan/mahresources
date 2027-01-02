package models

import (
	"mahresources/models/types"
	"time"

	"gorm.io/gorm"
)

type ResourceCategory struct {
	ID              uint      `gorm:"primarykey"`
	CreatedAt       time.Time `gorm:"index"`
	UpdatedAt       time.Time `gorm:"index"`
	CreatedByUserId *uint     `gorm:"index" json:"createdByUserId,omitempty"`
	GUID            *string   `gorm:"uniqueIndex;size:36" json:"guid,omitempty"`

	Name        string      `gorm:"uniqueIndex:unique_resource_category_name"`
	Description string      `gorm:"index"`
	Resources   []*Resource `gorm:"foreignKey:ResourceCategoryId;constraint:OnUpdate:CASCADE;"`

	// CustomHeader is rendered at the top of the resource detail page body, above the description.
	// Shortcodes are processed server-side; an Alpine entity variable is available.
	CustomHeader    string `gorm:"type:text"`
	CustomHeaderCSS string `gorm:"type:text"`
	// CustomDetailBody is rendered inside the main column of the resource detail page,
	// below the description and schema display and above the Metadata panel.
	// Shortcodes are processed server-side; an Alpine entity variable is available.
	CustomDetailBody    string `gorm:"type:text"`
	CustomDetailBodyCSS string `gorm:"type:text"`
	// CustomDetailFooter is rendered at the bottom of the resource detail page body, below
	// every built-in section and above the resource_detail_after plugin slot. Unlike that
	// plugin slot it is per-resource. Shortcodes are processed server-side; an Alpine entity
	// variable is available.
	CustomDetailFooter    string `gorm:"type:text"`
	CustomDetailFooterCSS string `gorm:"type:text"`
	// CustomSidebar is rendered in the resource detail page sidebar and lightbox panel.
	// Shortcodes are processed server-side; an Alpine entity variable is available.
	CustomSidebar    string `gorm:"type:text"`
	CustomSidebarCSS string `gorm:"type:text"`
	// CustomSidebarFooter is rendered last in the resource detail page sidebar, below the built-in
	// tools. The lightbox panel never shows it. Shortcodes are processed server-side; an Alpine
	// entity variable is available.
	CustomSidebarFooter    string `gorm:"type:text"`
	CustomSidebarFooterCSS string `gorm:"type:text"`
	// CustomPreview is rendered in the resource detail sidebar directly above the built-in
	// preview image, for file types the built-in preview cannot show: a PDF or model viewer,
	// an audio waveform, an embed for a link resource. It does not replace the preview image,
	// which SectionConfig's PreviewImage toggle still governs independently. Shortcodes are
	// processed server-side; an Alpine entity variable is available.
	CustomPreview    string `gorm:"type:text"`
	CustomPreviewCSS string `gorm:"type:text"`
	// CustomLightbox replaces CustomSidebar in the lightbox details panel. When empty the
	// panel falls back to CustomSidebar, so setting it is only needed when the dark, narrow
	// lightbox needs different markup than the detail page sidebar. Both are expanded
	// server-side before the JSON response is serialized (processShortcodesForJSON).
	CustomLightbox    string `gorm:"type:text"`
	CustomLightboxCSS string `gorm:"type:text"`
	// CustomSummary is rendered on resource cards in list views, below the title.
	// Shortcodes are processed server-side; an Alpine entity variable is available.
	CustomSummary    string `gorm:"type:text"`
	CustomSummaryCSS string `gorm:"type:text"`
	// CustomAvatar is shown next to the category name on resource cards in list views.
	// Shortcodes are processed server-side; an Alpine entity variable is available.
	CustomAvatar    string `gorm:"type:text"`
	CustomAvatarCSS string `gorm:"type:text"`
	// CustomHoverCard replaces CustomSummary in the hover card shown when a resource link is
	// hovered. When empty the hover card falls back to CustomSummary, so setting it is only
	// needed when the hover card should differ from the list card. The hover card is
	// injected via innerHTML and Alpine.initTree runs on it, so entity-scoped directives
	// hydrate. Shortcodes are processed server-side.
	CustomHoverCard    string `gorm:"type:text"`
	CustomHoverCardCSS string `gorm:"type:text"`
	// CustomPanelSummary replaces CustomSummary on resource cards shown inside another entity's
	// detail page panels: a group's Own Entities, Related Entities and Relations, a note's
	// or resource's linked entities, a series' resources, and the tag, category, note type
	// and resource category pages. When empty those cards fall back to CustomSummary. List
	// pages, the dashboard, MRQL results, owner cards and hover cards never use it.
	// Shortcodes are processed server-side against the card's own resource;
	// an Alpine entity variable is available.
	CustomPanelSummary    string `gorm:"type:text"`
	CustomPanelSummaryCSS string `gorm:"type:text"`
	// CustomCardFooter is rendered last inside resource cards, below the tags and plugin actions, in
	// lists, detail panels, the dashboard and owner cards. Shortcodes are processed server-side;
	// an Alpine entity variable is available.
	CustomCardFooter    string `gorm:"type:text"`
	CustomCardFooterCSS string `gorm:"type:text"`
	// CustomCalendarEntry replaces the whole entry of a resource on a day of the calendar view,
	// its link included. Shortcodes are processed server-side; an Alpine entity variable is
	// available. When empty the entry is the linked name.
	CustomCalendarEntry    string `gorm:"type:text"`
	CustomCalendarEntryCSS string `gorm:"type:text"`
	// CustomRelatedEntities replaces the Notes and Groups panels of the resource detail page,
	// once, where the first of them would render. When empty the built-in panels render.
	// SectionConfig still governs them: with both toggles off this renders nothing. Shortcodes
	// are processed server-side; an Alpine entity variable is available.
	CustomRelatedEntities    string `gorm:"type:text"`
	CustomRelatedEntitiesCSS string `gorm:"type:text"`
	// CustomCell is rendered as one extra trailing cell per row in the resources details
	// table view (?display=details). The column header reads CustomCellHeader and the column is
	// emitted only when the list is filtered to exactly this one category, so a mixed list
	// keeps the built-in columns. Output should be a bare cell body, not a <td>. Shortcodes
	// are processed server-side; keep it short — it shares a horizontally scrolling table.
	CustomCell    string `gorm:"type:text"`
	CustomCellCSS string `gorm:"type:text"`
	// CustomCellHeader is the heading of the CustomCell column, inside the host's <th>. It is
	// processed with the category itself as the entity and accepts the same static inline
	// markup as a custom title; anything else, or an empty value, reads "Custom".
	CustomCellHeader    string `gorm:"type:text"`
	CustomCellHeaderCSS string `gorm:"type:text"`
	// CustomListHeader is rendered at the top of resource list pages when the list is
	// filtered to exactly this one category. It is processed with the category itself
	// as the entity: [property path="Name"] yields the category name, [meta] renders its
	// empty state (the category carries no meta), and [mrql] resolves against global scope.
	CustomListHeader    string `gorm:"type:text"`
	CustomListHeaderCSS string `gorm:"type:text"`
	// CustomListFooter is rendered at the bottom of resource list pages when the list is
	// filtered to exactly this one category, below the results and the pager. Like
	// CustomListHeader it is processed with the category itself as the entity:
	// [property path="Name"] yields the category name, [meta] renders its empty state, and
	// [mrql] resolves against global scope.
	CustomListFooter    string `gorm:"type:text"`
	CustomListFooterCSS string `gorm:"type:text"`
	// CustomListEmpty replaces the "no matches" sentence of resource lists filtered to exactly this
	// one category, when no resource matches. The list keeps its "Clear filters" link. Like
	// CustomListHeader it is processed with the category itself as the entity. Output that shows
	// nothing falls back to the built-in sentence.
	CustomListEmpty    string `gorm:"type:text"`
	CustomListEmptyCSS string `gorm:"type:text"`
	// CustomFormGuide is rendered above the create and edit forms of resources with this category,
	// and follows the form's category picker. Like CustomListHeader it is processed with the
	// category itself as the entity.
	CustomFormGuide    string `gorm:"type:text"`
	CustomFormGuideCSS string `gorm:"type:text"`
	// CustomMRQLResult is an HTML+shortcode template for rendering resources of this category
	// in [mrql] query results. Processed entirely server-side; Alpine directives are not
	// initialized in the rendered output.
	CustomMRQLResult    string `gorm:"type:text"`
	CustomMRQLResultCSS string `gorm:"type:text"`
	// CustomEntityPickerResult replaces content inside a picker result's host-owned selection wrapper.
	CustomEntityPickerResult    string `gorm:"type:text"`
	CustomEntityPickerResultCSS string `gorm:"type:text"`
	// Titles and descriptions replace the built-in content independently on detail pages and cards.
	CustomDetailTitle          string `gorm:"type:text"`
	CustomDetailTitleCSS       string `gorm:"type:text"`
	CustomDetailDescription    string `gorm:"type:text"`
	CustomDetailDescriptionCSS string `gorm:"type:text"`
	CustomCardTitle            string `gorm:"type:text"`
	CustomCardTitleCSS         string `gorm:"type:text"`
	CustomCardDescription      string `gorm:"type:text"`
	CustomCardDescriptionCSS   string `gorm:"type:text"`
	// These replace the images inside the preview links. CustomPreview remains additive.
	CustomDetailPreview    string `gorm:"type:text"`
	CustomDetailPreviewCSS string `gorm:"type:text"`
	CustomCardPreview      string `gorm:"type:text"`
	CustomCardPreviewCSS   string `gorm:"type:text"`
	// CustomCSS is injected as a page-level <style> block on pages that render this category's
	// templates (detail page, every resource card wherever it appears, [mrql] result cards, hover
	// cards, the lightbox, list headers and footers), so the other Custom* slots can be styled globally. Shortcodes are
	// processed server-side; an entity variable is available.
	CustomCSS string `gorm:"type:text"`
	// MetaSchema is a JSON schema for the meta field of resources in this category
	MetaSchema string `gorm:"type:text"`
	// MetadataIndexes declares query indexes shared by categories of this entity type.
	MetadataIndexes string `gorm:"type:text"`
	// AutoDetectRules is a JSON rule set for auto-detecting this category on upload
	AutoDetectRules string `gorm:"type:text"`
	// SectionConfig is a JSON config controlling which sections are visible on resource detail pages
	SectionConfig types.JSON `json:"sectionConfig"`
}

func (c *ResourceCategory) BeforeCreate(tx *gorm.DB) error {
	if c.GUID == nil {
		guid := types.NewUUIDv7()
		c.GUID = &guid
	}
	return nil
}

func (c ResourceCategory) GetId() uint {
	return c.ID
}

func (c ResourceCategory) GetName() string {
	return c.Name
}

func (c ResourceCategory) GetDescription() string {
	return c.Description
}
