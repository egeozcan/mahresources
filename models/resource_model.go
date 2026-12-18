package models

import (
	"mahresources/constants"
	"mahresources/models/types"
	"mime"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"
)

type Resource struct {
	ID                 uint      `gorm:"primarykey"`
	CreatedAt          time.Time `gorm:"index"`
	UpdatedAt          time.Time `gorm:"index"`
	CreatedByUserId    *uint     `gorm:"index" json:"createdByUserId,omitempty"`
	GUID               *string   `gorm:"uniqueIndex;size:36" json:"guid,omitempty"`
	Name               string    `gorm:"index;index:idx_resources_lower_name,expression:LOWER(name)"`
	OriginalName       string    `gorm:"index"`
	OriginalLocation   string    `gorm:"index"`
	Hash               string    `gorm:"index"`
	HashType           string    `gorm:"index"`
	Location           string    `gorm:"index"`
	StorageLocation    *string
	Description        string
	Meta               types.JSON
	Width              uint              `gorm:"index"`
	Height             uint              `gorm:"index"`
	FileSize           int64             `gorm:"index"`
	Category           string            `gorm:"index"`
	ContentType        string            `gorm:"index"`
	ContentCategory    string            `gorm:"index"`
	ResourceCategoryId uint              `gorm:"index;not null;default:1" json:"resourceCategoryId"`
	ResourceCategory   *ResourceCategory `gorm:"constraint:OnUpdate:CASCADE;" json:"resourceCategory,omitempty"`
	SeriesID           *uint             `gorm:"index" json:"seriesId"`
	Series             *Series           `gorm:"constraint:OnUpdate:CASCADE,OnDelete:SET NULL;" json:"series,omitempty"`
	OwnMeta            types.JSON        `json:"ownMeta"`
	Tags               []*Tag            `gorm:"many2many:resource_tags;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;"`
	Notes              []*Note           `gorm:"many2many:resource_notes;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;"`
	Groups             []*Group          `gorm:"many2many:groups_related_resources;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;"`
	Owner              *Group            `gorm:"constraint:OnUpdate:CASCADE,OnDelete:SET NULL;"`
	OwnerId            *uint             `gorm:"index"`
	Previews           []*Preview        `gorm:"foreignKey:ResourceId;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;"`
	CurrentVersionID   *uint             `json:"currentVersionId"`
	CurrentVersion     *ResourceVersion  `gorm:"foreignKey:CurrentVersionID" json:"currentVersion,omitempty"`
	Versions           []ResourceVersion `gorm:"foreignKey:ResourceID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"versions,omitempty"`

	// BH-037: 1:1 reverse side of ImageHash.Resource, exposed so the resource
	// detail page can surface the perceptual DHash/AHash for observability.
	// ImageHash.ResourceId is the FK on the image_hashes table; the uniqueIndex
	// there guarantees at most one row per resource.
	ImageHash *ImageHash `gorm:"foreignKey:ResourceId;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"imageHash,omitempty"`

	// RenderedHTML is a transient field populated by the API when render=1 is set.
	RenderedHTML string `gorm:"-" json:"renderedHTML,omitempty"`

	// SimilarityDistance is a transient field populated by GetSimilarResources with
	// the perceptual distance (COALESCE(p_distance, hamming_distance)) between this
	// resource and the one the list was queried for. Nil when not part of a
	// similarity result. Drives the confidence-tier badge on the detail page.
	SimilarityDistance *int `gorm:"-" json:"similarityDistance,omitempty"`
}

// SimilarityTier returns a coarse confidence label for a similarity distance:
// 0-2 = near-certain duplicate, 3+ = similar. Returns "" when distance is nil,
// which templates use as the guard (avoids pointer-truthiness pitfalls, so the
// badge still renders for an exact duplicate at distance 0).
func (r *Resource) SimilarityTier() string {
	if r.SimilarityDistance == nil {
		return ""
	}
	if *r.SimilarityDistance <= constants.SimilarityDuplicateMaxDistance {
		return "duplicate"
	}
	return "similar"
}

// SimilarityDistanceValue returns the similarity distance for display, or -1 when
// unset. Templates render this rather than the pointer directly.
func (r *Resource) SimilarityDistanceValue() int {
	if r.SimilarityDistance == nil {
		return -1
	}
	return *r.SimilarityDistance
}

func (r *Resource) BeforeCreate(tx *gorm.DB) error {
	if r.GUID == nil {
		guid := types.NewUUIDv7()
		r.GUID = &guid
	}
	return nil
}

func (r Resource) GetCleanLocation() string {
	return filepath.FromSlash(strings.ReplaceAll(r.Location, "\\", "/"))
}

func (r Resource) GetId() uint {
	return r.ID
}

func (r Resource) GetName() string {
	return r.Name
}

func (r Resource) GetDescription() string {
	return r.Description
}

func (r Resource) IsImage() bool {
	return strings.HasPrefix(r.ContentType, "image/")
}

// RasterImageContentTypes is the single allowlist of image content types the
// pixel-editing pipeline can actually decode and re-encode: rotate, crop and
// dimension recalculation. It is deliberately narrower than IsImage, which is
// a bare "image/" prefix test and therefore also matches vector formats.
//
// image/svg+xml is absent on purpose. An SVG has no pixels to rotate, and
// feeding one to a Go image decoder yields "image: unknown format" — which is
// how it reached users as an HTTP 500 (findings 10 and 11).
//
// Keep this in sync with CROPPABLE_CONTENT_TYPES in
// src/components/lightbox/cropPanel.js and the allowlist in
// templates/displayResource.tpl.
var RasterImageContentTypes = []string{
	"image/jpeg",
	"image/png",
	// An animated PNG decodes (to its default image) and re-encodes like any PNG.
	"image/vnd.mozilla.apng",
	"image/gif",
	"image/webp",
	"image/bmp",
	"image/tiff",
	"image/heic",
	"image/heif",
	"image/avif",
}

var rasterImageContentTypeSet = func() map[string]struct{} {
	set := make(map[string]struct{}, len(RasterImageContentTypes))
	for _, ct := range RasterImageContentTypes {
		set[ct] = struct{}{}
	}
	return set
}()

// ParseContentType normalises a stored content type and reports whether it is a
// well-formed media type at all. A stored type is whatever was sniffed or
// whatever an imported manifest declared, and an importer writes the column
// directly — so a caller deciding what to *do* with a file (which comparator to
// render it in, whether to serve it in place) needs a refusal for input it
// cannot read, not a best guess at the part before the first semicolon.
//
// BaseContentType stays the right tool for comparing two stored values, where
// there is nothing to fail closed on.
func ParseContentType(contentType string) (string, bool) {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", false
	}
	return strings.ToLower(strings.TrimSpace(mediaType)), true
}

// BaseContentType strips any parameters and normalises case, so that
// "text/plain; charset=utf-8" compares as "text/plain".
func BaseContentType(contentType string) string {
	if i := strings.IndexByte(contentType, ';'); i >= 0 {
		contentType = contentType[:i]
	}
	return strings.ToLower(strings.TrimSpace(contentType))
}

// SanitizeSniffedContentType normalises a type returned by content detection
// before it is stored. The base type comes from the detector's own table and
// is kept, but the detector appends one document-controlled parameter: mimetype
// copies an HTML <meta charset> or an XML <?xml encoding?> verbatim, quotes and
// semicolons included (issue #178). So everything after the first semicolon is
// one untrusted value, never a list of parameters: it survives only when,
// taken whole, it is exactly `charset=<token>`, and the result carries at most
// that one charset parameter. Anything else (a second parameter, a charset
// value that contains a semicolon, a non-token character) leaves the base type
// alone, so the result is always a well-formed media type.
func SanitizeSniffedContentType(contentType string) string {
	base, rest, hasParams := strings.Cut(contentType, ";")
	base = strings.TrimSpace(base)
	if !hasParams {
		return base
	}
	name, value, ok := strings.Cut(rest, "=")
	if ok && strings.EqualFold(strings.TrimSpace(name), "charset") {
		if value = strings.TrimSpace(value); isSniffedParamToken(value) {
			return base + "; charset=" + value
		}
	}
	return base
}

func isSniffedParamToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '_', c == '+', c == '-':
		default:
			return false
		}
	}
	return true
}

// IsRasterImage reports whether this resource holds pixels the image transform
// pipeline can decode. Use it — not IsImage — to gate rotate, crop and
// dimension recalculation.
func (r Resource) IsRasterImage() bool {
	return IsRasterImageContentType(r.ContentType)
}

// IsRasterImageContentType reports whether contentType names one of the
// raster image types in RasterImageContentTypes, parameters ignored.
func IsRasterImageContentType(contentType string) bool {
	_, ok := rasterImageContentTypeSet[BaseContentType(contentType)]
	return ok
}

func (r Resource) IsVideo() bool {
	return strings.HasPrefix(r.ContentType, "video/")
}
