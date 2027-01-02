package archive

import (
	"bytes"
	"encoding/json"
	"time"
)

// Manifest is the always-first tar entry. Stream-parsing it tells the reader
// everything it needs to navigate the rest of the archive without reading
// every entity file.
type Manifest struct {
	SchemaVersion    int            `json:"schema_version"`
	CreatedAt        time.Time      `json:"created_at"`
	CreatedBy        string         `json:"created_by"`
	SourceInstanceID string         `json:"source_instance_id,omitempty"`
	ExportOptions    ExportOptions  `json:"export_options"`
	Roots            []string       `json:"roots"`
	Counts           Counts         `json:"counts"`
	Entries          Entries        `json:"entries"`
	SchemaDefs       SchemaDefIndex `json:"schema_defs"`
	Dangling         []DanglingRef  `json:"dangling_references"`
	Warnings         []string       `json:"warnings"`
}

type ExportOptions struct {
	Scope        ExportScope      `json:"scope"`
	Fidelity     ExportFidelity   `json:"fidelity"`
	SchemaDefs   ExportSchemaDefs `json:"schema_defs"`
	Gzip         bool             `json:"gzip"`
	RelatedDepth int              `json:"related_depth,omitempty"`
}

type ExportScope struct {
	Subtree        bool `json:"subtree"`
	OwnedResources bool `json:"owned_resources"`
	OwnedNotes     bool `json:"owned_notes"`
	RelatedM2M     bool `json:"related_m2m"`
	GroupRelations bool `json:"group_relations"`
}

type ExportFidelity struct {
	ResourceBlobs    bool `json:"resource_blobs"`
	ResourceVersions bool `json:"resource_versions"`
	ResourcePreviews bool `json:"resource_previews"`
	ResourceSeries   bool `json:"resource_series"`
}

type ExportSchemaDefs struct {
	CategoriesAndTypes bool `json:"categories_and_types"`
	Tags               bool `json:"tags"`
	GroupRelationTypes bool `json:"group_relation_types"`
}

type Counts struct {
	Groups      int `json:"groups"`
	ShellGroups int `json:"shell_groups,omitempty"`
	Notes       int `json:"notes"`
	Resources   int `json:"resources"`
	Series      int `json:"series"`
	Blobs       int `json:"blobs"`
	Previews    int `json:"previews"`
	Versions    int `json:"versions"`
}

type Entries struct {
	Groups    []GroupEntry    `json:"groups"`
	Notes     []NoteEntry     `json:"notes"`
	Resources []ResourceEntry `json:"resources"`
	Series    []SeriesEntry   `json:"series"`
}

type GroupEntry struct {
	ExportID string `json:"export_id"`
	GUID     string `json:"guid,omitempty"`
	Name     string `json:"name"`
	SourceID uint   `json:"source_id"`
	Path     string `json:"path"`
	Shell    bool   `json:"shell,omitempty"`
}

type NoteEntry struct {
	ExportID string `json:"export_id"`
	GUID     string `json:"guid,omitempty"`
	Name     string `json:"name"`
	SourceID uint   `json:"source_id"`
	Owner    string `json:"owner"`
	Path     string `json:"path"`
}

type ResourceEntry struct {
	ExportID string `json:"export_id"`
	GUID     string `json:"guid,omitempty"`
	Name     string `json:"name"`
	SourceID uint   `json:"source_id"`
	Owner    string `json:"owner,omitempty"`
	Hash     string `json:"hash"`
	Path     string `json:"path"`
}

type SeriesEntry struct {
	ExportID string `json:"export_id"`
	Name     string `json:"name"`
	SourceID uint   `json:"source_id"`
	Path     string `json:"path"`
}

type SchemaDefIndex struct {
	Categories         []SchemaDefEntry `json:"categories"`
	NoteTypes          []SchemaDefEntry `json:"note_types"`
	ResourceCategories []SchemaDefEntry `json:"resource_categories"`
	Tags               []SchemaDefEntry `json:"tags"`
	GroupRelationTypes []SchemaDefEntry `json:"group_relation_types"`
}

type SchemaDefEntry struct {
	ExportID string `json:"export_id"`
	GUID     string `json:"guid,omitempty"`
	Name     string `json:"name"`
	SourceID uint   `json:"source_id"`
	Path     string `json:"path"`
}

type DanglingRef struct {
	ID               string       `json:"id"`
	Kind             string       `json:"kind"`
	From             string       `json:"from"`
	RelationTypeName string       `json:"relation_type_name,omitempty"`
	ToStub           DanglingStub `json:"to_stub"`
}

type DanglingStub struct {
	SourceID uint   `json:"source_id"`
	Name     string `json:"name"`
	Reason   string `json:"reason"`
}

// Dangling reference kinds.
const (
	DanglingKindRelatedGroup      = "related_group"
	DanglingKindRelatedResource   = "related_resource"
	DanglingKindRelatedNote       = "related_note"
	DanglingKindGroupRelation     = "group_relation"
	DanglingKindResourceSeriesSib = "resource_series_sibling"
)

// GroupPayload is the on-disk JSON shape for groups/<export_id>.json.
// Foreign keys are export IDs (g0001 etc.), not destination DB IDs.
type GroupPayload struct {
	ExportID         string                 `json:"export_id"`
	SourceID         uint                   `json:"source_id"`
	GUID             string                 `json:"guid,omitempty"`
	Shell            bool                   `json:"shell,omitempty"`
	Name             string                 `json:"name"`
	Description      string                 `json:"description"`
	URL              string                 `json:"url"`
	OwnerRef         string                 `json:"owner_ref,omitempty"`
	CategoryRef      string                 `json:"category_ref,omitempty"`
	CategoryName     string                 `json:"category_name,omitempty"`
	Tags             []TagRef               `json:"tags"`
	RelatedGroups    []string               `json:"related_groups"`
	RelatedResources []string               `json:"related_resources"`
	RelatedNotes     []string               `json:"related_notes"`
	Relationships    []GroupRelationPayload `json:"relationships"`
	Meta             map[string]any         `json:"meta"`
	CreatedAt        time.Time              `json:"created_at"`
	UpdatedAt        time.Time              `json:"updated_at"`
}

// GroupRelationPayload is one row in Group.Relationships. Either ToRef (in
// scope) or DanglingRef (out of scope) is set, never both.
type GroupRelationPayload struct {
	TypeRef          string `json:"type_ref,omitempty"`
	TypeName         string `json:"type_name,omitempty"`
	FromCategoryName string `json:"from_category_name,omitempty"`
	ToCategoryName   string `json:"to_category_name,omitempty"`
	ToRef            string `json:"to_ref,omitempty"`
	DanglingRef      string `json:"dangling_ref,omitempty"`
	Name             string `json:"name"`
	Description      string `json:"description"`
}

// TagRef carries both the export-internal ref (when D2 is on) and the tag
// name (always present). One of them is enough to import; both makes the
// importer's life simpler.
type TagRef struct {
	Ref  string `json:"ref,omitempty"`
	Name string `json:"name"`
}

// NotePayload is the on-disk JSON shape for notes/<export_id>.json.
type NotePayload struct {
	ExportID     string             `json:"export_id"`
	SourceID     uint               `json:"source_id"`
	GUID         string             `json:"guid,omitempty"`
	Name         string             `json:"name"`
	Description  string             `json:"description"`
	OwnerRef     string             `json:"owner_ref,omitempty"`
	NoteTypeRef  string             `json:"note_type_ref,omitempty"`
	NoteTypeName string             `json:"note_type_name,omitempty"`
	Tags         []TagRef           `json:"tags"`
	Resources    []string           `json:"resources"`
	Groups       []string           `json:"groups"`
	StartDate    *time.Time         `json:"start_date,omitempty"`
	EndDate      *time.Time         `json:"end_date,omitempty"`
	Meta         map[string]any     `json:"meta"`
	Blocks       []NoteBlockPayload `json:"blocks"`
	CreatedAt    time.Time          `json:"created_at"`
	UpdatedAt    time.Time          `json:"updated_at"`
}

// NoteBlockPayload preserves position as a string (fractional indexing); the
// importer recreates blocks ordered by Position ASC. SourceID is the block's id
// on the exporting instance, so import can rewrite a Spreadsheet block's links
// to the Table blocks of its Note (ADR 0014). Archives written before it have
// none.
type NoteBlockPayload struct {
	SourceID uint64         `json:"source_id,omitempty"`
	Type     string         `json:"type"`
	Position string         `json:"position"`
	Content  map[string]any `json:"content"`
	State    map[string]any `json:"state"`
}

// UnmarshalJSON decodes Content and State keeping every number as its literal
// text (json.Number), so an import stores a block's JSON as the export wrote
// it: a float64 cannot hold every JSON number exactly (#194). The wire shape is
// unchanged.
func (p *NoteBlockPayload) UnmarshalJSON(data []byte) error {
	type plain NoteBlockPayload
	var raw struct {
		plain
		Content json.RawMessage `json:"content"`
		State   json.RawMessage `json:"state"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = NoteBlockPayload(raw.plain)
	var err error
	if p.Content, err = decodeExactObject(raw.Content); err != nil {
		return err
	}
	p.State, err = decodeExactObject(raw.State)
	return err
}

// decodeExactObject decodes a JSON object with UseNumber. Absent or null is nil,
// as encoding/json leaves a map field.
func decodeExactObject(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

// ResourcePayload is the on-disk JSON shape for resources/<export_id>.json.
type ResourcePayload struct {
	ExportID             string                   `json:"export_id"`
	SourceID             uint                     `json:"source_id"`
	GUID                 string                   `json:"guid,omitempty"`
	Name                 string                   `json:"name"`
	OriginalName         string                   `json:"original_name"`
	OriginalLocation     string                   `json:"original_location"`
	Hash                 string                   `json:"hash"`
	HashType             string                   `json:"hash_type"`
	FileSize             int64                    `json:"file_size"`
	ContentType          string                   `json:"content_type"`
	ContentCategory      string                   `json:"content_category"`
	Width                uint                     `json:"width"`
	Height               uint                     `json:"height"`
	Description          string                   `json:"description"`
	Category             string                   `json:"category"`
	Meta                 map[string]any           `json:"meta"`
	OwnMeta              map[string]any           `json:"own_meta"`
	OwnerRef             string                   `json:"owner_ref,omitempty"`
	ResourceCategoryRef  string                   `json:"resource_category_ref,omitempty"`
	ResourceCategoryName string                   `json:"resource_category_name,omitempty"`
	Tags                 []TagRef                 `json:"tags"`
	Groups               []string                 `json:"groups"`
	Notes                []string                 `json:"notes"`
	StorageLocation      string                   `json:"storage_location,omitempty"` // BH-023: alt-fs key; empty = default fs
	BlobRef              string                   `json:"blob_ref,omitempty"`
	BlobMissing          bool                     `json:"blob_missing,omitempty"`
	SeriesRef            string                   `json:"series_ref,omitempty"`
	CurrentVersionRef    string                   `json:"current_version_ref,omitempty"`
	Versions             []ResourceVersionPayload `json:"versions,omitempty"`
	Previews             []PreviewPayload         `json:"previews,omitempty"`
	CreatedAt            time.Time                `json:"created_at"`
	UpdatedAt            time.Time                `json:"updated_at"`
}

type ResourceVersionPayload struct {
	VersionExportID string    `json:"version_export_id"`
	VersionNumber   int       `json:"version_number"`
	Hash            string    `json:"hash"`
	HashType        string    `json:"hash_type"`
	FileSize        int64     `json:"file_size"`
	ContentType     string    `json:"content_type"`
	Width           uint      `json:"width"`
	Height          uint      `json:"height"`
	Comment         string    `json:"comment"`
	BlobRef         string    `json:"blob_ref,omitempty"`
	BlobMissing     bool      `json:"blob_missing,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
}

type PreviewPayload struct {
	PreviewExportID string `json:"preview_export_id"`
	Width           uint   `json:"width"`
	Height          uint   `json:"height"`
	ContentType     string `json:"content_type"`
}

// SeriesPayload — Series has Name + Slug + Meta. No Description field.
type SeriesPayload struct {
	ExportID string         `json:"export_id"`
	SourceID uint           `json:"source_id"`
	Name     string         `json:"name"`
	Slug     string         `json:"slug"`
	Meta     map[string]any `json:"meta"`
}

// CategoryDef / NoteTypeDef / ResourceCategoryDef share the same shape — all
// the Custom HTML fields plus MetaSchema and SectionConfig.
type CategoryDef struct {
	ExportID            string `json:"export_id"`
	SourceID            uint   `json:"source_id"`
	GUID                string `json:"guid,omitempty"`
	Name                string `json:"name"`
	Description         string `json:"description"`
	CustomHeader        string `json:"custom_header"`
	CustomHeaderCSS     string `json:"custom_header_css"`
	CustomSidebar       string `json:"custom_sidebar"`
	CustomSidebarCSS    string `json:"custom_sidebar_css"`
	CustomSummary       string `json:"custom_summary"`
	CustomSummaryCSS    string `json:"custom_summary_css"`
	CustomAvatar        string `json:"custom_avatar"`
	CustomAvatarCSS     string `json:"custom_avatar_css"`
	CustomListHeader    string `json:"custom_list_header,omitempty"`
	CustomListHeaderCSS string `json:"custom_list_header_css,omitempty"`
	// The slots below are additive (schema_version stays 1): omitempty keeps them
	// out of archives that do not use them, and older readers ignore unknown keys.
	// CustomOwnEntities is group-category-only; NoteTypeDef and ResourceCategoryDef
	// embed this struct and never set it, so omitempty keeps it out of their JSON.
	CustomDetailFooter          string         `json:"custom_detail_footer,omitempty"`
	CustomDetailFooterCSS       string         `json:"custom_detail_footer_css,omitempty"`
	CustomListFooter            string         `json:"custom_list_footer,omitempty"`
	CustomListFooterCSS         string         `json:"custom_list_footer_css,omitempty"`
	CustomHoverCard             string         `json:"custom_hover_card,omitempty"`
	CustomHoverCardCSS          string         `json:"custom_hover_card_css,omitempty"`
	CustomPanelSummary          string         `json:"custom_panel_summary,omitempty"`
	CustomPanelSummaryCSS       string         `json:"custom_panel_summary_css,omitempty"`
	CustomDetailBody            string         `json:"custom_detail_body,omitempty"`
	CustomDetailBodyCSS         string         `json:"custom_detail_body_css,omitempty"`
	CustomRelatedEntities       string         `json:"custom_related_entities,omitempty"`
	CustomRelatedEntitiesCSS    string         `json:"custom_related_entities_css,omitempty"`
	CustomSidebarFooter         string         `json:"custom_sidebar_footer,omitempty"`
	CustomSidebarFooterCSS      string         `json:"custom_sidebar_footer_css,omitempty"`
	CustomCardFooter            string         `json:"custom_card_footer,omitempty"`
	CustomCardFooterCSS         string         `json:"custom_card_footer_css,omitempty"`
	CustomCalendarEntry         string         `json:"custom_calendar_entry,omitempty"`
	CustomCalendarEntryCSS      string         `json:"custom_calendar_entry_css,omitempty"`
	CustomListEmpty             string         `json:"custom_list_empty,omitempty"`
	CustomListEmptyCSS          string         `json:"custom_list_empty_css,omitempty"`
	CustomFormGuide             string         `json:"custom_form_guide,omitempty"`
	CustomFormGuideCSS          string         `json:"custom_form_guide_css,omitempty"`
	CustomDetailTitle           string         `json:"custom_detail_title,omitempty"`
	CustomDetailTitleCSS        string         `json:"custom_detail_title_css,omitempty"`
	CustomDetailDescription     string         `json:"custom_detail_description,omitempty"`
	CustomDetailDescriptionCSS  string         `json:"custom_detail_description_css,omitempty"`
	CustomCardTitle             string         `json:"custom_card_title,omitempty"`
	CustomCardTitleCSS          string         `json:"custom_card_title_css,omitempty"`
	CustomCardDescription       string         `json:"custom_card_description,omitempty"`
	CustomCardDescriptionCSS    string         `json:"custom_card_description_css,omitempty"`
	CustomOwnEntities           string         `json:"custom_own_entities,omitempty"`
	CustomOwnEntitiesCSS        string         `json:"custom_own_entities_css,omitempty"`
	CustomStatistics            string         `json:"custom_statistics,omitempty"`
	CustomStatisticsCSS         string         `json:"custom_statistics_css,omitempty"`
	CustomMRQLResult            string         `json:"custom_mrql_result"`
	CustomMRQLResultCSS         string         `json:"custom_mrql_result_css"`
	CustomEntityPickerResult    string         `json:"custom_entity_picker_result,omitempty"`
	CustomEntityPickerResultCSS string         `json:"custom_entity_picker_result_css,omitempty"`
	CustomCSS                   string         `json:"custom_css"`
	MetaSchema                  string         `json:"meta_schema"`
	MetadataIndexes             string         `json:"metadata_indexes,omitempty"`
	SectionConfig               map[string]any `json:"section_config"`
}

// NoteTypeDef is CategoryDef plus the note-type-only ApplyTemplatesToShares
// opt-in (whether the type's CustomHeader/CustomCSS render on public share
// pages). apply_templates_to_shares is additive: omitempty keeps it out of
// archives where it is false, and older readers ignore the key.
type NoteTypeDef struct {
	CategoryDef
	ApplyTemplatesToShares bool `json:"apply_templates_to_shares,omitempty"`
	// Note-type-only slots; additive, same rules as the CategoryDef additions.
	CustomShareHeader    string `json:"custom_share_header,omitempty"`
	CustomShareHeaderCSS string `json:"custom_share_header_css,omitempty"`
	CustomShareFooter    string `json:"custom_share_footer,omitempty"`
	CustomShareFooterCSS string `json:"custom_share_footer_css,omitempty"`
}

// ResourceCategoryDef adds AutoDetectRules.
type ResourceCategoryDef struct {
	CategoryDef
	AutoDetectRules string `json:"auto_detect_rules"`
	// Resource-only slots; additive, same rules as the CategoryDef additions.
	CustomPreview       string `json:"custom_preview,omitempty"`
	CustomPreviewCSS    string `json:"custom_preview_css,omitempty"`
	CustomLightbox      string `json:"custom_lightbox,omitempty"`
	CustomLightboxCSS   string `json:"custom_lightbox_css,omitempty"`
	CustomCell          string `json:"custom_cell,omitempty"`
	CustomCellCSS       string `json:"custom_cell_css,omitempty"`
	CustomCellHeader    string `json:"custom_cell_header,omitempty"`
	CustomCellHeaderCSS string `json:"custom_cell_header_css,omitempty"`

	CustomDetailPreview    string `json:"custom_detail_preview,omitempty"`
	CustomDetailPreviewCSS string `json:"custom_detail_preview_css,omitempty"`
	CustomCardPreview      string `json:"custom_card_preview,omitempty"`
	CustomCardPreviewCSS   string `json:"custom_card_preview_css,omitempty"`
}

type TagDef struct {
	ExportID    string         `json:"export_id"`
	SourceID    uint           `json:"source_id"`
	GUID        string         `json:"guid,omitempty"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Meta        map[string]any `json:"meta"`
}

type GroupRelationTypeDef struct {
	ExportID         string `json:"export_id"`
	SourceID         uint   `json:"source_id"`
	GUID             string `json:"guid,omitempty"`
	Name             string `json:"name"`
	Description      string `json:"description"`
	FromCategoryRef  string `json:"from_category_ref,omitempty"`
	ToCategoryRef    string `json:"to_category_ref,omitempty"`
	FromCategoryName string `json:"from_category_name"`
	ToCategoryName   string `json:"to_category_name"`
	BackRelationRef  string `json:"back_relation_ref,omitempty"`
}
