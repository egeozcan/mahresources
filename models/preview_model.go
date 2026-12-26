package models

import (
	"time"
)

// Preview holds a cached thumbnail for a Resource.
//
// Its composite lookup index idx_preview_resource_dims (resource_id, width,
// height) is managed outside AutoMigrate by EnsurePreviewIndexes so PostgreSQL
// builds it CONCURRENTLY without blocking writers and drops the superseded
// idx_preview_lookup index afterward.
type Preview struct {
	ID          uint `gorm:"primarykey"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Data        []byte `json:"-"`
	Width       uint
	Height      uint
	ContentType string
	// Orientation is the EXIF orientation (1 to 8) of the image file this preview
	// was made from, already applied to Data. 0 or NULL: not known, because the row
	// has another source (a custom thumbnail, a video frame), was imported, or
	// is older than the column and may lie on its side.
	Orientation int       `json:"-"`
	Resource    *Resource `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;"`
	ResourceId  *uint
}
