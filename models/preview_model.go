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
	Resource    *Resource `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;"`
	ResourceId  *uint
}
