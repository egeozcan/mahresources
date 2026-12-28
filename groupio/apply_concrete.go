package groupio

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"sort"
	"strings"
	"sync"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/archive"
	"mahresources/models"
	"mahresources/models/types"
	"mahresources/schemaconcrete"
)

var errGroupioLockDrift = errors.New("groupio concrete carrier lock drift; retry")

type groupioCarrierSchema struct {
	ID         uint
	Name       string
	MetaSchema string
}

func compileGroupioConcreteSchema(cache *schemaconcrete.CompileCache, rawSchemaJSON string) *schemaconcrete.CompiledSchema {
	if strings.TrimSpace(rawSchemaJSON) == "" {
		return &schemaconcrete.CompiledSchema{}
	}
	var (
		cs  *schemaconcrete.CompiledSchema
		err error
	)
	if cache != nil {
		cs, err = cache.GetOrCompile(context.Background(), rawSchemaJSON, schemaconcrete.CompileOptions{})
	} else {
		cs, err = schemaconcrete.Compile(context.Background(), rawSchemaJSON, schemaconcrete.CompileOptions{})
	}
	if err != nil {
		log.Printf("warning: ignoring uncompilable legacy MetaSchema during import concrete check: %v", err)
		return &schemaconcrete.CompiledSchema{}
	}
	return cs
}

func validateGroupioMeta(cache *schemaconcrete.CompileCache, carrier groupioCarrierSchema, carrierType, entityType string, entityID uint, metaJSON []byte) error {
	cs := compileGroupioConcreteSchema(cache, carrier.MetaSchema)
	if !cs.HasConcrete {
		return nil
	}
	violations, err := cs.Validate(metaJSON)
	if err != nil {
		return err
	}
	if len(violations) == 0 {
		return nil
	}
	return &schemaconcrete.ViolationError{
		CarrierType: carrierType,
		CarrierID:   carrier.ID,
		CarrierName: carrier.Name,
		EntityType:  entityType,
		EntityID:    entityID,
		Violations:  violations,
	}
}

type groupioTableKey struct {
	db    *sql.DB
	table string
}

var groupioTableExistsCache sync.Map

func hasGroupioSchemaConflictTable(tx *gorm.DB) bool {
	if tx == nil {
		return false
	}
	sqlDB, err := tx.DB()
	if err == nil && sqlDB != nil {
		if _, ok := groupioTableExistsCache.Load(groupioTableKey{db: sqlDB, table: "schema_conflicts"}); ok {
			return true
		}
	}
	if !tx.Migrator().HasTable(&models.SchemaConflict{}) {
		return false
	}
	if err == nil && sqlDB != nil {
		groupioTableExistsCache.Store(groupioTableKey{db: sqlDB, table: "schema_conflicts"}, true)
	}
	return true
}

func clearGroupioEntityConflictsTx(tx *gorm.DB, entityType string, entityIDs []uint) error {
	if len(entityIDs) == 0 {
		return nil
	}
	if !hasGroupioSchemaConflictTable(tx) {
		return nil
	}
	seen := make(map[uint]struct{}, len(entityIDs))
	unique := make([]uint, 0, len(entityIDs))
	for _, id := range entityIDs {
		if id == 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return nil
	}
	sort.Slice(unique, func(i, j int) bool { return unique[i] < unique[j] })
	for start := 0; start < len(unique); start += applyBatchSize {
		end := start + applyBatchSize
		if end > len(unique) {
			end = len(unique)
		}
		if err := tx.Where("entity_type = ? AND entity_id IN ?", entityType, unique[start:end]).
			Delete(&models.SchemaConflict{}).Error; err != nil {
			return err
		}
	}
	return nil
}

func lockGroupioCarriersForShareTx(tx *gorm.DB, carrierType string, carrierIDs []uint) (map[uint]groupioCarrierSchema, error) {
	result := make(map[uint]groupioCarrierSchema)
	if len(carrierIDs) == 0 {
		return result, nil
	}
	seen := make(map[uint]struct{}, len(carrierIDs))
	unique := make([]uint, 0, len(carrierIDs))
	for _, id := range carrierIDs {
		if id == 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return result, nil
	}
	sort.Slice(unique, func(i, j int) bool { return unique[i] < unique[j] })

	isPG := tx.Dialector.Name() == "postgres"
	for start := 0; start < len(unique); start += applyBatchSize {
		end := start + applyBatchSize
		if end > len(unique) {
			end = len(unique)
		}
		chunk := unique[start:end]
		q := tx.Select("id", "name", "meta_schema").Where("id IN ?", chunk).Order("id ASC")
		if isPG {
			q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthShare})
		}
		switch carrierType {
		case models.TemplateCarrierCategory:
			var rows []models.Category
			if err := q.Find(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				result[r.ID] = groupioCarrierSchema{ID: r.ID, Name: r.Name, MetaSchema: r.MetaSchema}
			}
		case models.TemplateCarrierResourceCategory:
			var rows []models.ResourceCategory
			if err := q.Find(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				result[r.ID] = groupioCarrierSchema{ID: r.ID, Name: r.Name, MetaSchema: r.MetaSchema}
			}
		case models.TemplateCarrierNoteType:
			var rows []models.NoteType
			if err := q.Find(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				result[r.ID] = groupioCarrierSchema{ID: r.ID, Name: r.Name, MetaSchema: r.MetaSchema}
			}
		}
	}
	return result, nil
}

// prevalidateImportConcreteSchemas runs an archive-wide concrete validation
// check after schema definitions are resolved and BEFORE any groups, resources,
// or notes are created or modified. It enforces all three rules:
//  1. New creates: validate incoming Meta against resolved carrier (incl. default ResourceCategory 1).
//  2. GUID replace: validate incoming Meta (or {}) against incoming carrier or existing carrier.
//  3. GUID merge: validate DeepMergeJSON(existing.Meta, incoming.Meta) against incoming or existing carrier.
//
// GUID-skip, hash-skip, and manifest-only missing-bytes skips are not validated.
// Authoritative transactional validation still runs per entity/batch under FOR SHARE.
func (s *applyState) prevalidateImportConcreteSchemas() error {
	const maxPrevalidateViolations = 50
	var entityViolations []schemaconcrete.EntityViolation
	addViolation := func(entityType string, entityID uint, name string, ve *schemaconcrete.ViolationError) {
		if len(entityViolations) < maxPrevalidateViolations {
			entityViolations = append(entityViolations, schemaconcrete.EntityViolation{
				EntityType: entityType,
				EntityID:   entityID,
				EntityName: name,
				Violations: ve.Violations,
			})
		}
	}

	catCache := make(map[uint]groupioCarrierSchema)
	rcCache := make(map[uint]groupioCarrierSchema)
	ntCache := make(map[uint]groupioCarrierSchema)

	loadCategory := func(id uint) (groupioCarrierSchema, bool, error) {
		if id == 0 {
			return groupioCarrierSchema{}, false, nil
		}
		if c, ok := catCache[id]; ok {
			return c, c.ID != 0, nil
		}
		var row models.Category
		err := s.ctx.db.Select("id", "name", "meta_schema").First(&row, id).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			catCache[id] = groupioCarrierSchema{}
			return groupioCarrierSchema{}, false, nil
		}
		if err != nil {
			return groupioCarrierSchema{}, false, err
		}
		c := groupioCarrierSchema{ID: row.ID, Name: row.Name, MetaSchema: row.MetaSchema}
		catCache[id] = c
		return c, true, nil
	}

	loadResourceCategory := func(id uint) (groupioCarrierSchema, bool, error) {
		if id == 0 {
			return groupioCarrierSchema{}, false, nil
		}
		if c, ok := rcCache[id]; ok {
			return c, c.ID != 0, nil
		}
		var row models.ResourceCategory
		err := s.ctx.db.Select("id", "name", "meta_schema").First(&row, id).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			rcCache[id] = groupioCarrierSchema{}
			return groupioCarrierSchema{}, false, nil
		}
		if err != nil {
			return groupioCarrierSchema{}, false, err
		}
		c := groupioCarrierSchema{ID: row.ID, Name: row.Name, MetaSchema: row.MetaSchema}
		rcCache[id] = c
		return c, true, nil
	}

	loadNoteType := func(id uint) (groupioCarrierSchema, bool, error) {
		if id == 0 {
			return groupioCarrierSchema{}, false, nil
		}
		if c, ok := ntCache[id]; ok {
			return c, c.ID != 0, nil
		}
		var row models.NoteType
		err := s.ctx.db.Select("id", "name", "meta_schema").First(&row, id).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			ntCache[id] = groupioCarrierSchema{}
			return groupioCarrierSchema{}, false, nil
		}
		if err != nil {
			return groupioCarrierSchema{}, false, err
		}
		c := groupioCarrierSchema{ID: row.ID, Name: row.Name, MetaSchema: row.MetaSchema}
		ntCache[id] = c
		return c, true, nil
	}

	// 1. Groups (walk plan tree so excluded/mapped-shell groups match applyGroups)
	var walkGroups func(items []ImportPlanItem) error
	walkGroups = func(items []ImportPlanItem) error {
		for _, item := range items {
			if item.Kind != "group" {
				continue
			}
			if s.isExcluded(item.ExportID) {
				continue
			}
			gp, ok := s.collector.groups[item.ExportID]
			if !ok {
				continue
			}
			if gp.Shell && s.decisions.ShellGroupActions != nil {
				if action, ok := s.decisions.ShellGroupActions[item.ExportID]; ok && action.Action == "map_to_existing" && action.DestinationID != nil {
					if err := walkGroups(item.Children); err != nil {
						return err
					}
					continue
				}
			}

			var targetCatID uint
			var metaBytes []byte
			var entityID uint
			skip := false

			if gp.GUID != "" {
				var existing models.Group
				if err := s.ctx.db.Where("guid = ?", gp.GUID).First(&existing).Error; err == nil {
					entityID = existing.ID
					switch s.decisions.GUIDCollisionPolicy {
					case "skip":
						skip = true
					case "replace":
						if cid := s.resolveCategoryID(gp.CategoryRef, gp.CategoryName); cid != nil {
							targetCatID = *cid
						} else if existing.CategoryId != nil {
							targetCatID = *existing.CategoryId
						}
						if gp.Meta != nil {
							metaBytes, _ = json.Marshal(gp.Meta)
						} else {
							metaBytes = []byte("{}")
						}
					default: // merge
						if cid := s.resolveCategoryID(gp.CategoryRef, gp.CategoryName); cid != nil {
							targetCatID = *cid
						} else if existing.CategoryId != nil {
							targetCatID = *existing.CategoryId
						}
						if gp.Meta != nil {
							merged := types.DeepMergeJSON(jsonToMap(existing.Meta), gp.Meta)
							metaBytes, _ = json.Marshal(merged)
						} else {
							metaBytes = existing.Meta
						}
					}
				}
			}
			if !skip && entityID == 0 {
				if cid := s.resolveCategoryID(gp.CategoryRef, gp.CategoryName); cid != nil {
					targetCatID = *cid
				}
				if gp.Meta != nil {
					metaBytes, _ = json.Marshal(gp.Meta)
				} else {
					metaBytes = []byte("{}")
				}
			}

			if !skip && targetCatID != 0 {
				carrier, found, err := loadCategory(targetCatID)
				if err != nil {
					return err
				}
				if found {
					if vErr := validateGroupioMeta(s.concreteCache, carrier, models.TemplateCarrierCategory, models.SchemaEntityGroup, entityID, metaBytes); vErr != nil {
						var ve *schemaconcrete.ViolationError
						if errors.As(vErr, &ve) {
							addViolation(models.SchemaEntityGroup, entityID, gp.Name, ve)
						} else {
							return vErr
						}
					}
				}
			}
			if err := walkGroups(item.Children); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walkGroups(s.plan.Items); err != nil {
		return err
	}

	// Build set of group export IDs that will be present so excluded-owner items are skipped.
	includedGroups := make(map[string]bool)
	var collectGroupExportIDs func(items []ImportPlanItem)
	collectGroupExportIDs = func(items []ImportPlanItem) {
		for _, item := range items {
			if item.Kind != "group" || s.isExcluded(item.ExportID) {
				continue
			}
			if _, ok := s.collector.groups[item.ExportID]; !ok {
				continue
			}
			includedGroups[item.ExportID] = true
			collectGroupExportIDs(item.Children)
		}
	}
	collectGroupExportIDs(s.plan.Items)

	// 2. Resources
	resExportIDs := make([]string, 0, len(s.collector.resources))
	for exportID := range s.collector.resources {
		resExportIDs = append(resExportIDs, exportID)
	}
	sort.Strings(resExportIDs)
	for _, exportID := range resExportIDs {
		if s.isExcluded(exportID) {
			continue
		}
		rp := s.collector.resources[exportID]
		if rp.OwnerRef != "" && !includedGroups[rp.OwnerRef] {
			continue
		}
		var targetRCID uint
		var metaBytes []byte
		var entityID uint
		skip := false

		if rp.GUID != "" {
			var existing models.Resource
			if err := s.ctx.db.Where("guid = ?", rp.GUID).First(&existing).Error; err == nil {
				entityID = existing.ID
				switch s.decisions.GUIDCollisionPolicy {
				case "skip":
					skip = true
				case "replace":
					targetRCID = s.resolveExplicitResourceCategoryID(rp)
					if targetRCID == 0 {
						targetRCID = existing.ResourceCategoryId
					}
					if rp.Meta != nil {
						metaBytes, _ = json.Marshal(rp.Meta)
					} else {
						metaBytes = existing.Meta
					}
				default: // merge
					targetRCID = s.resolveExplicitResourceCategoryID(rp)
					if targetRCID == 0 {
						targetRCID = existing.ResourceCategoryId
					}
					if rp.Meta != nil {
						merged := types.DeepMergeJSON(jsonToMap(existing.Meta), rp.Meta)
						metaBytes, _ = json.Marshal(merged)
					} else {
						metaBytes = existing.Meta
					}
				}
			}
		}
		if !skip && entityID == 0 {
			// Skip-on-hash collision or manifest-only missing bytes
			if rp.Hash != "" && s.decisions.ResourceCollisionPolicy == "skip" {
				var existing models.Resource
				if err := s.ctx.db.Select("id").Where("hash = ?", rp.Hash).First(&existing).Error; err == nil {
					skip = true
				}
			}
			if !skip && (rp.BlobMissing || (rp.BlobRef == "" && rp.Hash != "")) {
				skip = true
			}
			if !skip {
				targetRCID = s.resolveResourceCategoryID(rp)
				if rp.Meta != nil {
					metaBytes, _ = json.Marshal(rp.Meta)
				} else {
					metaBytes = []byte("{}")
				}
			}
		}

		if !skip && targetRCID != 0 {
			carrier, found, err := loadResourceCategory(targetRCID)
			if err != nil {
				return err
			}
			if found {
				if vErr := validateGroupioMeta(s.concreteCache, carrier, models.TemplateCarrierResourceCategory, models.SchemaEntityResource, entityID, metaBytes); vErr != nil {
					var ve *schemaconcrete.ViolationError
					if errors.As(vErr, &ve) {
						addViolation(models.SchemaEntityResource, entityID, rp.Name, ve)
					} else {
						return vErr
					}
				}
			}
		}
	}

	// 3. Notes
	noteExportIDs := make([]string, 0, len(s.collector.notes))
	for exportID := range s.collector.notes {
		noteExportIDs = append(noteExportIDs, exportID)
	}
	sort.Strings(noteExportIDs)
	for _, exportID := range noteExportIDs {
		if s.isExcluded(exportID) {
			continue
		}
		np := s.collector.notes[exportID]
		if np.OwnerRef != "" && !includedGroups[np.OwnerRef] {
			continue
		}
		var targetNTID uint
		var metaBytes []byte
		var entityID uint
		skip := false

		if np.GUID != "" {
			var existing models.Note
			if err := s.ctx.db.Where("guid = ?", np.GUID).First(&existing).Error; err == nil {
				entityID = existing.ID
				switch s.decisions.GUIDCollisionPolicy {
				case "skip":
					skip = true
				case "replace":
					if ntID := s.resolveNoteTypeID(np); ntID != nil {
						targetNTID = *ntID
					} else if existing.NoteTypeId != nil {
						targetNTID = *existing.NoteTypeId
					}
					if np.Meta != nil {
						metaBytes, _ = json.Marshal(np.Meta)
					} else {
						metaBytes = []byte("{}")
					}
				default: // merge
					if ntID := s.resolveNoteTypeID(np); ntID != nil {
						targetNTID = *ntID
					} else if existing.NoteTypeId != nil {
						targetNTID = *existing.NoteTypeId
					}
					if np.Meta != nil {
						merged := types.DeepMergeJSON(jsonToMap(existing.Meta), np.Meta)
						metaBytes, _ = json.Marshal(merged)
					} else {
						metaBytes = existing.Meta
					}
				}
			}
		}
		if !skip && entityID == 0 {
			if ntID := s.resolveNoteTypeID(np); ntID != nil {
				targetNTID = *ntID
			}
			if np.Meta != nil {
				metaBytes, _ = json.Marshal(np.Meta)
			} else {
				metaBytes = []byte("{}")
			}
		}

		if !skip && targetNTID != 0 {
			carrier, found, err := loadNoteType(targetNTID)
			if err != nil {
				return err
			}
			if found {
				if vErr := validateGroupioMeta(s.concreteCache, carrier, models.TemplateCarrierNoteType, models.SchemaEntityNote, entityID, metaBytes); vErr != nil {
					var ve *schemaconcrete.ViolationError
					if errors.As(vErr, &ve) {
						addViolation(models.SchemaEntityNote, entityID, np.Name, ve)
					} else {
						return vErr
					}
				}
			}
		}
	}

	if len(entityViolations) > 0 {
		return &schemaconcrete.ViolationError{
			EntityViolations: entityViolations,
		}
	}
	return nil
}

// resolveExplicitResourceCategoryID resolves only an explicitly mapped category
// from rp, returning 0 when the archive omits a category (so merge/replace can
// keep the existing row's ResourceCategoryId).
func (s *applyState) resolveExplicitResourceCategoryID(rp *archive.ResourcePayload) uint {
	if rp.ResourceCategoryRef != "" {
		if id, ok := s.idMap[rp.ResourceCategoryRef]; ok {
			return id
		}
	}
	if rp.ResourceCategoryName != "" {
		key := DecisionKeyFor("resource_category", MappingEntry{SourceKey: rp.ResourceCategoryName})
		if id, ok := s.idMap[key]; ok {
			return id
		}
	}
	return 0
}
