package models

import (
	"mahresources/models/types"
	"time"
)

const (
	SchemaEntityGroup    = "group"
	SchemaEntityResource = "resource"
	SchemaEntityNote     = "note"

	SchemaCheckStatusIdle      = "idle"
	SchemaCheckStatusPending   = "pending"
	SchemaCheckStatusRunning   = "running"
	SchemaCheckStatusCompleted = "completed"
	SchemaCheckStatusFailed    = "failed"
)

// SchemaConflict records a single existing entity whose stored Meta violates
// the concrete subset of its category's MetaSchema. Associationless like
// TemplateRevision: lifecycle cleanup is coordinated transactionally on entity
// edits, entity deletes, carrier deletes, and conflict scans.
type SchemaConflict struct {
	ID               uint       `gorm:"primarykey" json:"id"`
	CarrierType      string     `gorm:"size:32;not null;index:idx_schema_conflict_carrier,priority:1" json:"carrierType"`
	CarrierID        uint       `gorm:"not null;index:idx_schema_conflict_carrier,priority:2" json:"carrierId"`
	EntityType       string     `gorm:"size:16;not null;uniqueIndex:idx_schema_conflict_entity,priority:1" json:"entityType"`
	EntityID         uint       `gorm:"not null;uniqueIndex:idx_schema_conflict_entity,priority:2;index:idx_schema_conflict_carrier,priority:3" json:"entityId"`
	SchemaHash       string     `gorm:"size:64;not null;index" json:"schemaHash"`
	SchemaGeneration int64      `gorm:"not null;default:0" json:"schemaGeneration"`
	Violations       types.JSON `gorm:"type:json;not null" json:"violations"`
	DetectedAt       time.Time  `gorm:"not null;index" json:"detectedAt"`
}

// SchemaCheckState tracks the latest concrete-schema conflict scan for a
// Category, ResourceCategory, or NoteType. Generation is incremented atomically
// under the carrier's FOR UPDATE lock on every scan trigger so concurrent or
// repeated scans for the same SchemaHash are strictly fenced.
type SchemaCheckState struct {
	CarrierType   string     `gorm:"primaryKey;size:32" json:"carrierType"`
	CarrierID     uint       `gorm:"primaryKey" json:"carrierId"`
	SchemaHash    string     `gorm:"size:64;not null;default:''" json:"schemaHash"`
	Generation    int64      `gorm:"not null;default:0" json:"generation"`
	Status        string     `gorm:"size:20;not null;default:'idle'" json:"status"`
	JobID         *string    `gorm:"size:36" json:"jobId,omitempty"`
	CheckedCount  int64      `gorm:"not null;default:0" json:"checkedCount"`
	TotalCount    int64      `gorm:"not null;default:0" json:"totalCount"`
	ConflictCount int64      `gorm:"not null;default:0" json:"conflictCount"`
	LastCheckedAt *time.Time `json:"lastCheckedAt,omitempty"`
	LastError     string     `gorm:"size:1000;not null;default:''" json:"lastError,omitempty"`
	UpdatedAt     time.Time  `gorm:"not null" json:"updatedAt"`
}
