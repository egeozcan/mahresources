package models

import (
	"mahresources/models/types"
	"strings"
	"time"

	"gorm.io/gorm"
)

type NoteType struct {
	ID              uint      `gorm:"primarykey"`
	CreatedAt       time.Time `gorm:"index"`
	UpdatedAt       time.Time `gorm:"index"`
	CreatedByUserId *uint     `gorm:"index" json:"createdByUserId,omitempty"`
	GUID            *string   `gorm:"uniqueIndex;size:36" json:"guid,omitempty"`
	Name            string    `gorm:"index"`
	Description     string
	Notes           []*Note `gorm:"foreignKey:NoteTypeId;constraint:OnUpdate:CASCADE,OnDelete:SET NULL;"`
	// CustomHeader is rendered at the top of the note detail page body, above the description.
	// Shortcodes are processed server-side; an Alpine entity variable is available.
	CustomHeader    string `gorm:"type:text"`
	CustomHeaderCSS string `gorm:"type:text"`
	// CustomDetailBody is rendered inside the main column of the note detail page,
	// below the content and above the linked groups and resources (default and wide layouts).
	// Shortcodes are processed server-side; an Alpine entity variable is available.
	CustomDetailBody    string `gorm:"type:text"`
	CustomDetailBodyCSS string `gorm:"type:text"`
	// CustomDetailFooter is rendered at the bottom of the note detail page body, below
	// every built-in section and above the note_detail_after plugin slot. Unlike that
	// plugin slot it is per-note. Shortcodes are processed server-side; an Alpine entity
	// variable is available.
	CustomDetailFooter    string `gorm:"type:text"`
	CustomDetailFooterCSS string `gorm:"type:text"`
	// CustomSidebar is rendered in the note detail page sidebar (both default and wide layouts).
	// Shortcodes are processed server-side; an Alpine entity variable is available.
	CustomSidebar    string `gorm:"type:text"`
	CustomSidebarCSS string `gorm:"type:text"`
	// CustomSidebarFooter is rendered last in the note detail page sidebar, below the built-in
	// tools (default and wide layouts). Shortcodes are processed server-side; an Alpine entity
	// variable is available.
	CustomSidebarFooter    string `gorm:"type:text"`
	CustomSidebarFooterCSS string `gorm:"type:text"`
	// CustomSummary is rendered on note cards in list views, below the title.
	// Shortcodes are processed server-side; an Alpine entity variable is available.
	CustomSummary    string `gorm:"type:text"`
	CustomSummaryCSS string `gorm:"type:text"`
	// CustomAvatar replaces the default initials avatar on note cards in list views.
	// Shortcodes are processed server-side; an Alpine entity variable is available.
	CustomAvatar    string `gorm:"type:text"`
	CustomAvatarCSS string `gorm:"type:text"`
	// CustomHoverCard replaces CustomSummary in the hover card shown when a note link is
	// hovered. When empty the hover card falls back to CustomSummary, so setting it is only
	// needed when the hover card should differ from the list card. The hover card is
	// injected via innerHTML and Alpine.initTree runs on it, so entity-scoped directives
	// hydrate. Shortcodes are processed server-side.
	CustomHoverCard    string `gorm:"type:text"`
	CustomHoverCardCSS string `gorm:"type:text"`
	// CustomPanelSummary replaces CustomSummary on note cards shown inside another entity's
	// detail page panels: a group's Own Entities, Related Entities and Relations, a note's
	// or resource's linked entities, a series' resources, and the tag, category, note type
	// and resource category pages. When empty those cards fall back to CustomSummary. List
	// pages, the dashboard, MRQL results, owner cards and hover cards never use it.
	// Shortcodes are processed server-side against the card's own note;
	// an Alpine entity variable is available.
	CustomPanelSummary    string `gorm:"type:text"`
	CustomPanelSummaryCSS string `gorm:"type:text"`
	// CustomCardFooter is rendered last inside note cards, below the tags and plugin actions, in
	// lists, detail panels, the dashboard and owner cards. Shortcodes are processed server-side;
	// an Alpine entity variable is available.
	CustomCardFooter    string `gorm:"type:text"`
	CustomCardFooterCSS string `gorm:"type:text"`
	// CustomCalendarEntry replaces the whole entry of a note on a day of the calendar view,
	// its link included. Shortcodes are processed server-side; an Alpine entity variable is
	// available. When empty the entry is the linked name.
	CustomCalendarEntry    string `gorm:"type:text"`
	CustomCalendarEntryCSS string `gorm:"type:text"`
	// CustomRelatedEntities replaces the Groups and Resources panels of the note detail page,
	// once, where the first of them would render. When empty the built-in panels render.
	// SectionConfig still governs them: with both toggles off this renders nothing. The wide
	// layout has no such panels. Shortcodes are processed server-side; an Alpine entity
	// variable is available.
	CustomRelatedEntities    string `gorm:"type:text"`
	CustomRelatedEntitiesCSS string `gorm:"type:text"`
	// CustomListHeader is rendered at the top of note list pages when the list is
	// filtered to exactly this one note type. It is processed with the note type itself
	// as the entity: [property path="Name"] yields the type name, [meta] renders its
	// empty state (the type carries no meta), and [mrql] resolves against global scope.
	CustomListHeader    string `gorm:"type:text"`
	CustomListHeaderCSS string `gorm:"type:text"`
	// CustomListFooter is rendered at the bottom of note list pages when the list is
	// filtered to exactly this one note type, below the results and the pager. Like
	// CustomListHeader it is processed with the note type itself as the entity:
	// [property path="Name"] yields the note type name, [meta] renders its empty state, and
	// [mrql] resolves against global scope.
	CustomListFooter    string `gorm:"type:text"`
	CustomListFooterCSS string `gorm:"type:text"`
	// CustomListEmpty replaces the "no matches" sentence of note lists filtered to exactly this
	// one note type, when no note matches. The list keeps its "Clear filters" link. Like
	// CustomListHeader it is processed with the note type itself as the entity. Output that shows
	// nothing falls back to the built-in sentence.
	CustomListEmpty    string `gorm:"type:text"`
	CustomListEmptyCSS string `gorm:"type:text"`
	// CustomFormGuide is rendered above the create and edit forms of notes with this note type,
	// and follows the form's note type picker. Like CustomListHeader it is processed with the
	// note type itself as the entity.
	CustomFormGuide    string `gorm:"type:text"`
	CustomFormGuideCSS string `gorm:"type:text"`
	// ApplyTemplatesToShares opts this note type's CustomHeader (or CustomShareHeader),
	// CustomShareFooter and CustomCSS into the public /s/<token> share page. Default false:
	// existing shares keep their appearance until an author explicitly enables it. On share
	// pages templates run in a restricted mode — no [mrql] queries, no plugin shortcodes, read-only [meta] (see share_server.go).
	ApplyTemplatesToShares bool `gorm:"not null;default:false"`
	// CustomShareHeader replaces CustomHeader at the top of the public share page. When empty
	// the page uses CustomHeader. It renders in the restricted mode above and only with
	// ApplyTemplatesToShares on. A value that renders nothing, such as an HTML comment, keeps
	// CustomHeader off the page.
	CustomShareHeader    string `gorm:"type:text"`
	CustomShareHeaderCSS string `gorm:"type:text"`
	// CustomShareFooter is rendered below the note on the public share page, under the same
	// conditions as CustomShareHeader. When empty nothing renders.
	CustomShareFooter    string `gorm:"type:text"`
	CustomShareFooterCSS string `gorm:"type:text"`
	// CustomMRQLResult is an HTML+shortcode template for rendering notes of this type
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
	// CustomCSS is injected as a page-level <style> block on pages that render this note type's
	// templates (detail page, every note card wherever it appears, [mrql] result cards, hover
	// cards, the lightbox, list headers and footers), so the other Custom* slots can be styled globally. Shortcodes are
	// processed server-side; an entity variable is available.
	CustomCSS string `gorm:"type:text"`
	// MetaSchema defines the JSON Schema for notes of this type
	MetaSchema string `gorm:"type:text"`
	// MetadataIndexes declares query indexes shared by categories of this entity type.
	MetadataIndexes string `gorm:"type:text"`
	// SectionConfig controls which sections are visible on note detail pages
	SectionConfig types.JSON `gorm:"type:json"`
}

func (n *NoteType) BeforeCreate(tx *gorm.DB) error {
	if n.GUID == nil {
		guid := types.NewUUIDv7()
		n.GUID = &guid
	}
	return nil
}

func (a NoteType) GetId() uint {
	return a.ID
}

func (a NoteType) GetName() string {
	return a.Name
}

func (a NoteType) GetDescription() string {
	return a.Description
}

// ShareHeader is the header template of the public share page and its companion
// CSS: CustomShareHeader when it is set, otherwise CustomHeader. Whether a share
// renders templates at all is ApplyTemplatesToShares.
func (n NoteType) ShareHeader() (template, css string) {
	if strings.TrimSpace(n.CustomShareHeader) != "" {
		return n.CustomShareHeader, n.CustomShareHeaderCSS
	}
	return n.CustomHeader, n.CustomHeaderCSS
}

// ShareFooter is the footer template of the public share page and its companion
// CSS, both empty when the slot is not set.
func (n NoteType) ShareFooter() (template, css string) {
	if strings.TrimSpace(n.CustomShareFooter) == "" {
		return "", ""
	}
	return n.CustomShareFooter, n.CustomShareFooterCSS
}
