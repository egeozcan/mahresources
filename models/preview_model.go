package models

import (
	"time"
)

type Preview struct {
	ID          uint `gorm:"primarykey"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Data        []byte `json:"-"`
	Width       uint   `gorm:"index:idx_preview_lookup"`
	Height      uint   `gorm:"index:idx_preview_lookup"`
	ContentType string
	// Orientation is the EXIF orientation (1 to 8) of the image file this preview
	// was made from, already applied to Data. 0 or NULL: not known, because the row
	// has another source (a custom thumbnail, a video frame), was imported, or
	// is older than the column and may lie on its side.
	Orientation int       `json:"-"`
	Resource    *Resource `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;"`
	ResourceId  *uint     `gorm:"index:idx_preview_lookup"`
}
