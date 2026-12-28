package template_context_providers

import (
	"encoding/json"
	"strings"

	"github.com/flosch/pongo2/v8"
	"mahresources/contracts"
	"mahresources/models/types"
)

// resolveSubmittedMeta prefers a valid JSON Meta value returned via PRG query
// parameters after a rejected form submission, falling back to the persisted
// entity's Meta (or "{}").
func resolveSubmittedMeta(submitted string, persisted types.JSON) types.JSON {
	trimmed := strings.TrimSpace(submitted)
	if strings.HasPrefix(trimmed, "{") && json.Valid([]byte(trimmed)) {
		return types.JSON(trimmed)
	}
	if len(persisted) > 0 && json.Valid(persisted) {
		return persisted
	}
	return types.JSON("{}")
}

// batchConflictContext fetches schema conflict presence for a page of entity IDs
// in a single query and exposes conflictIDs for templates and JSON responses.
func batchConflictContext(reader contracts.SchemaConflictReader, entityType string, ids []uint) pongo2.Context {
	return pongo2.Context{
		"conflictIDs": batchConflictIDMap(reader, entityType, ids),
	}
}

// batchConflictIDMap fetches schema conflict presence for a page of entity IDs
// in a single query. Best-effort: returns an empty map on error so list pages
// remain available.
func batchConflictIDMap(reader contracts.SchemaConflictReader, entityType string, ids []uint) map[uint]bool {
	if reader == nil || len(ids) == 0 {
		return map[uint]bool{}
	}
	res, err := reader.ListEntityConflictIDs(entityType, ids)
	if err != nil || res == nil {
		return map[uint]bool{}
	}
	return res
}

// carrierConflictContext populates template variables for the carrier detail
// Schema Conflicts panel.
func carrierConflictContext(reader contracts.SchemaConflictReader, carrierType string, carrierID uint, canRecheck bool) pongo2.Context {
	out := pongo2.Context{
		"canRecheckSchemaConflicts": canRecheck,
	}
	if reader == nil || carrierID == 0 {
		return out
	}
	res, err := reader.GetCarrierSchemaConflicts(carrierType, carrierID, 0, 50)
	if err != nil || res == nil {
		return out
	}
	out["schemaConflicts"] = res
	return out
}

// entityConflictRecord fetches the single entity's current concrete schema
// conflict record, or nil when conforming or unavailable.
func entityConflictRecord(reader contracts.SchemaConflictReader, entityType string, entityID uint) *contracts.SchemaConflictRecord {
	if reader == nil || entityID == 0 {
		return nil
	}
	rec, err := reader.GetEntitySchemaConflict(entityType, entityID)
	if err != nil {
		return nil
	}
	return rec
}
