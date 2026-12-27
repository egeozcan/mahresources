package contracts

import "time"

// SchemaViolation is one concrete-schema rule failure on an entity's Meta.
type SchemaViolation struct {
	Path    string `json:"path"`
	Keyword string `json:"keyword,omitempty"`
	Message string `json:"message"`
}

// SchemaConflictRecord is one entity currently flagged as violating its
// category's concrete MetaSchema rules.
type SchemaConflictRecord struct {
	CarrierType string            `json:"carrierType"`
	CarrierID   uint              `json:"carrierId"`
	EntityType  string            `json:"entityType"`
	EntityID    uint              `json:"entityId"`
	EntityName  string            `json:"entityName"`
	Violations  []SchemaViolation `json:"violations"`
	DetectedAt  time.Time         `json:"detectedAt"`
}

// SchemaCheckStateView is the public status of a carrier's latest concrete
// schema check. Global progress fields (CheckedCount, TotalCount, JobID,
// LastError) are omitted for group-limited principals so out-of-subtree counts
// and admin Job IDs never leak.
type SchemaCheckStateView struct {
	CarrierType   string     `json:"carrierType"`
	CarrierID     uint       `json:"carrierId"`
	HasConcrete   bool       `json:"hasConcrete"`
	Status        string     `json:"status"`
	JobID         *string    `json:"jobId,omitempty"`
	CanViewJob    bool       `json:"canViewJob,omitempty"`
	CheckedCount  *int64     `json:"checkedCount,omitempty"`
	TotalCount    *int64     `json:"totalCount,omitempty"`
	LastCheckedAt *time.Time `json:"lastCheckedAt,omitempty"`
	LastError     string     `json:"lastError,omitempty"`
}

// SchemaConflictListResponse is returned by GET /v1/{carrier}/schemaConflicts.
// TotalConflicts is always the live joined COUNT(*) visible to the caller.
type SchemaConflictListResponse struct {
	CheckState     SchemaCheckStateView   `json:"checkState"`
	TotalConflicts int64                  `json:"totalConflicts"`
	HasMore        bool                   `json:"hasMore"`
	NextAfterID    uint                   `json:"nextAfterId,omitempty"`
	Conflicts      []SchemaConflictRecord `json:"conflicts"`
}

// SchemaConflictCheckResponse is returned by POST /v1/{carrier}/checkSchemaConflicts.
type SchemaConflictCheckResponse struct {
	CarrierType    string  `json:"carrierType"`
	CarrierID      uint    `json:"carrierId"`
	Status         string  `json:"status"`
	JobID          *string `json:"jobId,omitempty"`
	TotalCount     int64   `json:"totalCount"`
	TotalConflicts int64   `json:"totalConflicts"`
	Inline         bool    `json:"inline"`
}

// SchemaConflictReader provides scoped read access to concrete schema conflicts.
type SchemaConflictReader interface {
	GetCarrierSchemaConflicts(carrierType string, carrierID uint, afterID uint, limit int) (*SchemaConflictListResponse, error)
	GetEntitySchemaConflict(entityType string, entityID uint) (*SchemaConflictRecord, error)
	ListEntityConflictIDs(entityType string, entityIDs []uint) (map[uint]bool, error)
}

// SchemaConflictChecker triggers on-demand concrete schema checks for carriers.
type SchemaConflictChecker interface {
	CheckCategorySchemaConflicts(categoryID uint) (*SchemaConflictCheckResponse, error)
	CheckResourceCategorySchemaConflicts(resourceCategoryID uint) (*SchemaConflictCheckResponse, error)
	CheckNoteTypeSchemaConflicts(noteTypeID uint) (*SchemaConflictCheckResponse, error)
}
