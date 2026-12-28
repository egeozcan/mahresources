package application_context

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/contracts"
	"mahresources/jobs"
	"mahresources/models"
	"mahresources/models/types"
	"mahresources/schemaconcrete"
)

// schemaConflictInlineLimit is the maximum entity count in a carrier scanned
// inline on save/recheck. Above this threshold, a canonical background Job is
// submitted when JobService is installed. Package var so tests can lower it.
var schemaConflictInlineLimit = 500

// schemaConflictScanChunkSize is the keyset page size for conflict scans.
var schemaConflictScanChunkSize = 500

// schemaConflictScanChunkHook, when non-nil, runs between read chunk and short
// write tx in runSchemaConflictScan. Test seam for write-skew and concurrency
// regression tests; production leaves it nil.
var schemaConflictScanChunkHook func(carrierType string, carrierID uint, chunkIndex int)

// errConcreteLockDrift signals that an entity's carrier or series changed
// concurrently before its row lock was acquired, requesting a clean tx retry.
var errConcreteLockDrift = errors.New("concrete schema lock drift; retry")

// fallbackConcreteCache is used only by bare zero-value MahresourcesContext
// instances constructed in tests without NewMahresourcesContext.
var fallbackConcreteCache = schemaconcrete.NewCompileCache(256)

// deferredPostCommitQueue holds callbacks that must run only after the
// outermost transaction commits (discarded on rollback or nested savepoint
// rollback). Mirrors deferredPluginHooks in plugin_transaction.go.
type deferredPostCommitQueue struct {
	mu  sync.Mutex
	fns []func(*MahresourcesContext)
}

func (q *deferredPostCommitQueue) add(fn func(*MahresourcesContext)) {
	if q == nil || fn == nil {
		return
	}
	q.mu.Lock()
	q.fns = append(q.fns, fn)
	q.mu.Unlock()
}

func (q *deferredPostCommitQueue) drain(outer *MahresourcesContext) {
	if q == nil {
		return
	}
	q.mu.Lock()
	fns := q.fns
	q.fns = nil
	q.mu.Unlock()
	if len(fns) == 0 {
		return
	}
	if outer != nil && outer.deferredPostCommit != nil {
		outer.deferredPostCommit.mu.Lock()
		outer.deferredPostCommit.fns = append(outer.deferredPostCommit.fns, fns...)
		outer.deferredPostCommit.mu.Unlock()
		return
	}
	for _, fn := range fns {
		fn(outer)
	}
}

// runAfterCommit runs fn immediately when outside a WithTransaction block, or
// enqueues it onto deferredPostCommit when inside one so rollbacks discard it
// and SQLite never opens a second writer connection while a tx holds the lock.
func (ctx *MahresourcesContext) runAfterCommit(fn func(*MahresourcesContext)) {
	if fn == nil {
		return
	}
	if ctx != nil && ctx.deferredPostCommit != nil {
		ctx.deferredPostCommit.add(fn)
		return
	}
	fn(ctx)
}

func (ctx *MahresourcesContext) schemaConcreteCache() *schemaconcrete.CompileCache {
	if ctx != nil && ctx.concreteCache != nil {
		return ctx.concreteCache
	}
	return fallbackConcreteCache
}

func concreteCompileOptions() schemaconcrete.CompileOptions {
	return schemaconcrete.CompileOptions{
		Admit:        admitMetaSchema,
		RegexpEngine: meterRegexpEngine,
	}
}

// carrierMetaSchema is the minimal carrier projection needed for validation.
type carrierMetaSchema struct {
	ID         uint
	Name       string
	MetaSchema string
}

func carrierTypeForEntity(entityType string) string {
	switch entityType {
	case models.SchemaEntityGroup:
		return models.TemplateCarrierCategory
	case models.SchemaEntityResource:
		return models.TemplateCarrierResourceCategory
	case models.SchemaEntityNote:
		return models.TemplateCarrierNoteType
	default:
		return ""
	}
}

func carrierTableInfo(carrierType string) (table, entityTable, fkCol, entityType string, ok bool) {
	switch carrierType {
	case models.TemplateCarrierCategory:
		return "categories", "groups", "category_id", models.SchemaEntityGroup, true
	case models.TemplateCarrierResourceCategory:
		return "resource_categories", "resources", "resource_category_id", models.SchemaEntityResource, true
	case models.TemplateCarrierNoteType:
		return "note_types", "notes", "note_type_id", models.SchemaEntityNote, true
	default:
		return "", "", "", "", false
	}
}

// compileCarrierConcreteSchema compiles rawSchemaJSON using the context's
// bounded cache. Legacy unparseable non-JSON schemas (saved before schema
// validation existed) degrade gracefully to advisory with a warning log so
// entities in legacy broken categories remain writable until repaired.
func (ctx *MahresourcesContext) compileCarrierConcreteSchema(rawSchemaJSON string) *schemaconcrete.CompiledSchema {
	if strings.TrimSpace(rawSchemaJSON) == "" {
		return &schemaconcrete.CompiledSchema{}
	}
	cs, err := ctx.schemaConcreteCache().GetOrCompile(context.Background(), rawSchemaJSON, concreteCompileOptions())
	if err != nil {
		log.Printf("warning: ignoring uncompilable legacy MetaSchema during concrete check: %v", err)
		return &schemaconcrete.CompiledSchema{}
	}
	return cs
}

// concreteHashOf returns the canonical concrete schema hash for rawSchemaJSON,
// or "" if advisory/empty/legacy-unparseable.
func (ctx *MahresourcesContext) concreteHashOf(rawSchemaJSON string) string {
	cs := ctx.compileCarrierConcreteSchema(rawSchemaJSON)
	if !cs.HasConcrete {
		return ""
	}
	return cs.Hash
}

// lockCarriersForShareTx locks all currently-existing carrier rows for carrierIDs
// in ascending ID order (chunked by massEditChunkSize for bind-budget safety)
// with FOR SHARE on Postgres (plain Find on SQLite). Missing IDs are simply
// absent from the returned map rather than failing, so discovery-then-lock retry
// paths can distinguish concurrent deletion/reassignment from explicit not-found.
func lockCarriersForShareTx(tx *gorm.DB, carrierType string, carrierIDs []uint) (map[uint]carrierMetaSchema, error) {
	result := make(map[uint]carrierMetaSchema)
	if len(carrierIDs) == 0 {
		return result, nil
	}
	unique := make([]uint, 0, len(carrierIDs))
	seen := make(map[uint]struct{}, len(carrierIDs))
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
	for _, chunk := range chunkUints(unique, massEditChunkSize) {
		q := unscopedTx(tx).Select("id", "name", "meta_schema").Where("id IN ?", chunk).Order("id ASC")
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
				result[r.ID] = carrierMetaSchema{ID: r.ID, Name: r.Name, MetaSchema: r.MetaSchema}
			}
		case models.TemplateCarrierResourceCategory:
			var rows []models.ResourceCategory
			if err := q.Find(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				result[r.ID] = carrierMetaSchema{ID: r.ID, Name: r.Name, MetaSchema: r.MetaSchema}
			}
		case models.TemplateCarrierNoteType:
			var rows []models.NoteType
			if err := q.Find(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				result[r.ID] = carrierMetaSchema{ID: r.ID, Name: r.Name, MetaSchema: r.MetaSchema}
			}
		default:
			return nil, fmt.Errorf("unknown carrier type %q", carrierType)
		}
	}
	return result, nil
}

// lockCarriersForUpdateTx locks carrier rows FOR UPDATE on Postgres in ascending ID order.
func lockCarriersForUpdateTx(tx *gorm.DB, carrierType string, carrierIDs []uint) (map[uint]carrierMetaSchema, error) {
	result := make(map[uint]carrierMetaSchema)
	if len(carrierIDs) == 0 {
		return result, nil
	}
	unique := deduplicateUints(carrierIDs)
	filtered := make([]uint, 0, len(unique))
	for _, id := range unique {
		if id != 0 {
			filtered = append(filtered, id)
		}
	}
	if len(filtered) == 0 {
		return result, nil
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i] < filtered[j] })

	isPG := tx.Dialector.Name() == "postgres"
	for _, chunk := range chunkUints(filtered, massEditChunkSize) {
		q := unscopedTx(tx).Select("id", "name", "meta_schema").Where("id IN ?", chunk).Order("id ASC")
		if isPG {
			q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
		}
		switch carrierType {
		case models.TemplateCarrierCategory:
			var rows []models.Category
			if err := q.Find(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				result[r.ID] = carrierMetaSchema{ID: r.ID, Name: r.Name, MetaSchema: r.MetaSchema}
			}
		case models.TemplateCarrierResourceCategory:
			var rows []models.ResourceCategory
			if err := q.Find(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				result[r.ID] = carrierMetaSchema{ID: r.ID, Name: r.Name, MetaSchema: r.MetaSchema}
			}
		case models.TemplateCarrierNoteType:
			var rows []models.NoteType
			if err := q.Find(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				result[r.ID] = carrierMetaSchema{ID: r.ID, Name: r.Name, MetaSchema: r.MetaSchema}
			}
		default:
			return nil, fmt.Errorf("unknown carrier type %q", carrierType)
		}
	}
	return result, nil
}

// validateMetaAgainstLockedCarrier validates metaJSON against a locked carrier's
// concrete schema subset. Returns nil if conforming or advisory, or a
// *schemaconcrete.ViolationError if non-conforming.
func (ctx *MahresourcesContext) validateMetaAgainstLockedCarrier(carrier carrierMetaSchema, carrierType, entityType string, entityID uint, metaJSON []byte) error {
	cs := ctx.compileCarrierConcreteSchema(carrier.MetaSchema)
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

type concreteTableKey struct {
	db    *sql.DB
	table string
}

// concreteTableExistsCache caches confirmed existence of schema_conflicts /
// schema_check_states per *sql.DB. Only positive results are cached so
// production pays zero per-call SQL overhead while minimal tests that migrate
// later still observe the table.
var concreteTableExistsCache sync.Map

// hasConcreteTable reports whether tableName exists on tx's database.
// Checking via Migrator().HasTable avoids issuing DML/SELECT against an
// unmigrated table inside an open Postgres transaction (where SQLSTATE 42P01
// aborts the entire transaction block even if the caller ignores the error).
func hasConcreteTable(tx *gorm.DB, model any, tableName string) bool {
	if tx == nil {
		return false
	}
	sqlDB, err := tx.DB()
	if err == nil && sqlDB != nil {
		if _, ok := concreteTableExistsCache.Load(concreteTableKey{db: sqlDB, table: tableName}); ok {
			return true
		}
	}
	if !unscopedTx(tx).Migrator().HasTable(model) {
		return false
	}
	if err == nil && sqlDB != nil {
		concreteTableExistsCache.Store(concreteTableKey{db: sqlDB, table: tableName}, true)
	}
	return true
}

// clearEntitySchemaConflictsTx deletes schema_conflicts rows for entityIDs
// inside tx (Step 6, always called AFTER Step 5 entity locks/writes/deletes),
// chunked by massEditChunkSize.
func clearEntitySchemaConflictsTx(tx *gorm.DB, entityType string, entityIDs []uint) error {
	if len(entityIDs) == 0 {
		return nil
	}
	if !hasConcreteTable(tx, &models.SchemaConflict{}, "schema_conflicts") {
		return nil
	}
	unique := deduplicateUints(entityIDs)
	filtered := make([]uint, 0, len(unique))
	for _, id := range unique {
		if id != 0 {
			filtered = append(filtered, id)
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i] < filtered[j] })
	for _, chunk := range chunkUints(filtered, massEditChunkSize) {
		if err := unscopedTx(tx).
			Where("entity_type = ? AND entity_id IN ?", entityType, chunk).
			Delete(&models.SchemaConflict{}).Error; err != nil {
			return err
		}
	}
	return nil
}

// clearCarrierSchemaConflictsTx deletes all schema_conflicts for a carrier
// (Step 6, always called AFTER Step 5 entity updates).
func clearCarrierSchemaConflictsTx(tx *gorm.DB, carrierType string, carrierID uint) error {
	if !hasConcreteTable(tx, &models.SchemaConflict{}, "schema_conflicts") {
		return nil
	}
	return unscopedTx(tx).
		Where("carrier_type = ? AND carrier_id = ?", carrierType, carrierID).
		Delete(&models.SchemaConflict{}).Error
}

// deleteCarrierSchemaCheckStateTx deletes schema_check_states for a carrier
// (Step 3, called under Carrier FOR UPDATE).
func deleteCarrierSchemaCheckStateTx(tx *gorm.DB, carrierType string, carrierID uint) error {
	if !hasConcreteTable(tx, &models.SchemaCheckState{}, "schema_check_states") {
		return nil
	}
	return unscopedTx(tx).
		Where("carrier_type = ? AND carrier_id = ?", carrierType, carrierID).
		Delete(&models.SchemaCheckState{}).Error
}

// carrierCheckPlan carries the post-commit scan trigger produced by
// prepareCarrierSchemaCheckTx inside a carrier save/restore/delete transaction.
type carrierCheckPlan struct {
	needed      bool
	carrierType string
	carrierID   uint
	carrierName string
	schemaHash  string
	generation  int64
}

// prepareCarrierSchemaCheckTx must be called INSIDE the carrier update/restore
// transaction while holding Carrier FOR UPDATE (Step 2). It compares old and new
// concrete schema hashes, bumps SchemaCheckState.Generation (Step 3), and either
// clears conflicts immediately (if no concrete rules remain) or marks the check
// pending and returns a carrierCheckPlan to execute via runAfterCommit.
func (ctx *MahresourcesContext) prepareCarrierSchemaCheckTx(
	tx *gorm.DB,
	carrierType string,
	carrierID uint,
	carrierName string,
	oldMetaSchema string,
	newMetaSchema string,
	force bool,
) (carrierCheckPlan, error) {
	oldHash := ctx.concreteHashOf(oldMetaSchema)
	newHash := ctx.concreteHashOf(newMetaSchema)
	if !force && oldHash == newHash {
		return carrierCheckPlan{}, nil
	}
	if !hasConcreteTable(tx, &models.SchemaCheckState{}, "schema_check_states") {
		return carrierCheckPlan{}, nil
	}
	nextGen, err := bumpSchemaCheckStateTx(tx, carrierType, carrierID, newHash)
	if err != nil {
		return carrierCheckPlan{}, err
	}
	if newHash == "" {
		if err := clearCarrierSchemaConflictsTx(tx, carrierType, carrierID); err != nil {
			return carrierCheckPlan{}, err
		}
		return carrierCheckPlan{}, nil
	}
	return carrierCheckPlan{
		needed:      true,
		carrierType: carrierType,
		carrierID:   carrierID,
		carrierName: carrierName,
		schemaHash:  newHash,
		generation:  nextGen,
	}, nil
}

// bumpSchemaCheckStateTx atomically increments Generation for (carrierType, carrierID)
// under the already-held Carrier FOR UPDATE lock (Step 3).
func bumpSchemaCheckStateTx(tx *gorm.DB, carrierType string, carrierID uint, schemaHash string) (int64, error) {
	now := time.Now().UTC()
	var existing models.SchemaCheckState
	q := unscopedTx(tx).Where("carrier_type = ? AND carrier_id = ?", carrierType, carrierID)
	if tx.Dialector.Name() == "postgres" {
		q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
	}
	err := q.First(&existing).Error
	var nextGen int64 = 1
	if err == nil {
		nextGen = existing.Generation + 1
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, err
	}

	state := models.SchemaCheckState{
		CarrierType:   carrierType,
		CarrierID:     carrierID,
		SchemaHash:    schemaHash,
		Generation:    nextGen,
		Status:        models.SchemaCheckStatusPending,
		JobID:         nil,
		CheckedCount:  0,
		TotalCount:    0,
		ConflictCount: 0,
		LastError:     "",
		UpdatedAt:     now,
	}
	if schemaHash == "" {
		state.Status = models.SchemaCheckStatusCompleted
		state.LastCheckedAt = &now
	}

	upsertErr := unscopedTx(tx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "carrier_type"}, {Name: "carrier_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"schema_hash", "generation", "status", "job_id",
			"checked_count", "total_count", "conflict_count",
			"last_checked_at", "last_error", "updated_at",
		}),
	}).Create(&state).Error
	if upsertErr != nil {
		return 0, upsertErr
	}
	return nextGen, nil
}

// scheduleCarrierSchemaCheck runs the post-commit conflict check (inline if
// <= schemaConflictInlineLimit or JobService unavailable; otherwise submits a
// canonical Job) via runAfterCommit so plugin/nested transactions never trigger
// premature or rolled-back scans.
func (ctx *MahresourcesContext) scheduleCarrierSchemaCheck(plan carrierCheckPlan) {
	if !plan.needed {
		return
	}
	ctx.runAfterCommit(func(postCtx *MahresourcesContext) {
		_, _ = postCtx.executeCarrierSchemaCheck(plan)
	})
}

func (ctx *MahresourcesContext) executeCarrierSchemaCheck(plan carrierCheckPlan) (*contracts.SchemaConflictCheckResponse, error) {
	if !plan.needed {
		return &contracts.SchemaConflictCheckResponse{
			CarrierType: plan.carrierType,
			CarrierID:   plan.carrierID,
			Status:      models.SchemaCheckStatusCompleted,
			Inline:      true,
		}, nil
	}

	exceedsInline, _, err := ctx.probeCarrierExceedsInlineLimit(plan.carrierType, plan.carrierID)
	if err != nil {
		ctx.failSchemaCheckState(plan.carrierType, plan.carrierID, plan.schemaHash, plan.generation, err.Error())
		return nil, err
	}

	if !exceedsInline || ctx.JobService() == nil {
		total, conflicts, scanErr := ctx.runSchemaConflictScan(context.Background(), plan.carrierType, plan.carrierID, plan.schemaHash, plan.generation, nil)
		if scanErr != nil {
			if errors.Is(scanErr, errSchemaScanSuperseded) {
				return &contracts.SchemaConflictCheckResponse{
					CarrierType: plan.carrierType,
					CarrierID:   plan.carrierID,
					Status:      models.SchemaCheckStatusCompleted,
					Inline:      true,
				}, nil
			}
			ctx.failSchemaCheckState(plan.carrierType, plan.carrierID, plan.schemaHash, plan.generation, scanErr.Error())
			return nil, scanErr
		}
		return &contracts.SchemaConflictCheckResponse{
			CarrierType:    plan.carrierType,
			CarrierID:      plan.carrierID,
			Status:         models.SchemaCheckStatusCompleted,
			TotalCount:     total,
			TotalConflicts: conflicts,
			Inline:         true,
		}, nil
	}

	jobID, submitErr := ctx.submitSchemaConflictCheckJob(plan)
	if submitErr != nil {
		// If the Job Service in a bare test context lacks a replay keyring,
		// fall back gracefully to inline execution instead of stranding pending.
		if errors.Is(submitErr, jobs.ErrReplayKeyRequired) || errors.Is(submitErr, jobs.ErrReplayKeyUnavailable) {
			total, conflicts, scanErr := ctx.runSchemaConflictScan(context.Background(), plan.carrierType, plan.carrierID, plan.schemaHash, plan.generation, nil)
			if scanErr != nil {
				if errors.Is(scanErr, errSchemaScanSuperseded) {
					return &contracts.SchemaConflictCheckResponse{
						CarrierType: plan.carrierType,
						CarrierID:   plan.carrierID,
						Status:      models.SchemaCheckStatusCompleted,
						Inline:      true,
					}, nil
				}
				ctx.failSchemaCheckState(plan.carrierType, plan.carrierID, plan.schemaHash, plan.generation, scanErr.Error())
				return nil, scanErr
			}
			return &contracts.SchemaConflictCheckResponse{
				CarrierType:    plan.carrierType,
				CarrierID:      plan.carrierID,
				Status:         models.SchemaCheckStatusCompleted,
				TotalCount:     total,
				TotalConflicts: conflicts,
				Inline:         true,
			}, nil
		}
		ctx.failSchemaCheckState(plan.carrierType, plan.carrierID, plan.schemaHash, plan.generation, submitErr.Error())
		return nil, submitErr
	}

	// Store JobID on SchemaCheckState (fenced by Carrier FOR SHARE -> SchemaCheckState FOR UPDATE).
	ctx.setSchemaCheckStateJobID(plan.carrierType, plan.carrierID, plan.schemaHash, plan.generation, jobID)

	return &contracts.SchemaConflictCheckResponse{
		CarrierType: plan.carrierType,
		CarrierID:   plan.carrierID,
		Status:      models.SchemaCheckStatusPending,
		JobID:       &jobID,
		Inline:      false,
	}, nil
}

func (ctx *MahresourcesContext) probeCarrierExceedsInlineLimit(carrierType string, carrierID uint) (bool, int64, error) {
	_, entityTable, fkCol, _, ok := carrierTableInfo(carrierType)
	if !ok {
		return false, 0, fmt.Errorf("unknown carrier type %q", carrierType)
	}
	limit := schemaConflictInlineLimit
	if limit < 0 {
		limit = 0
	}
	var ids []uint
	err := unscopedTx(ctx.db).Transaction(func(tx *gorm.DB) error {
		return tx.Table(entityTable).
			Where(fkCol+" = ?", carrierID).
			Order("id ASC").
			Limit(limit+1).
			Pluck("id", &ids).Error
	}, models.ReadOnlyTxOptions(ctx.db)...)
	if err != nil {
		return false, 0, err
	}
	return len(ids) > limit, int64(len(ids)), nil
}

func (ctx *MahresourcesContext) setSchemaCheckStateJobID(carrierType string, carrierID uint, expectedHash string, expectedGen int64, jobID string) {
	_ = unscopedTx(ctx.db).Transaction(func(tx *gorm.DB) error {
		locked, err := lockCarriersForShareTx(tx, carrierType, []uint{carrierID})
		if err != nil || len(locked) == 0 {
			return nil
		}
		var state models.SchemaCheckState
		q := tx.Where("carrier_type = ? AND carrier_id = ?", carrierType, carrierID)
		if tx.Dialector.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
		}
		if err := q.First(&state).Error; err != nil {
			return nil
		}
		if state.SchemaHash != expectedHash || state.Generation != expectedGen {
			return nil
		}
		return tx.Model(&models.SchemaCheckState{}).
			Where("carrier_type = ? AND carrier_id = ? AND schema_hash = ? AND generation = ?", carrierType, carrierID, expectedHash, expectedGen).
			Updates(map[string]any{
				"job_id":     jobID,
				"updated_at": time.Now().UTC(),
			}).Error
	})
}

func (ctx *MahresourcesContext) failSchemaCheckState(carrierType string, carrierID uint, expectedHash string, expectedGen int64, msg string) {
	if len(msg) > 950 {
		msg = msg[:950] + "..."
	}
	_ = unscopedTx(ctx.db).Transaction(func(tx *gorm.DB) error {
		locked, err := lockCarriersForShareTx(tx, carrierType, []uint{carrierID})
		if err != nil || len(locked) == 0 {
			return nil
		}
		var state models.SchemaCheckState
		q := tx.Where("carrier_type = ? AND carrier_id = ?", carrierType, carrierID)
		if tx.Dialector.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
		}
		if err := q.First(&state).Error; err != nil {
			return nil
		}
		if state.SchemaHash != expectedHash || state.Generation != expectedGen {
			return nil
		}
		return tx.Model(&models.SchemaCheckState{}).
			Where("carrier_type = ? AND carrier_id = ? AND schema_hash = ? AND generation = ?", carrierType, carrierID, expectedHash, expectedGen).
			Updates(map[string]any{
				"status":     models.SchemaCheckStatusFailed,
				"last_error": msg,
				"updated_at": time.Now().UTC(),
			}).Error
	})
}

// schemaScanJobHook links runSchemaConflictScan to an active canonical Job
// execution (for cancel-intent checks and live progress ticks). Nil for inline scans.
type schemaScanJobHook struct {
	jobID          string
	executionToken string
	isCancelled    func() (bool, error)
	reportProgress func(checked, total int64)
}

var errSchemaScanUserCanceled = errors.New("schema conflict check canceled by user")
var errSchemaScanSuperseded = errors.New("schema conflict check superseded")

// runSchemaConflictScan executes a keyset-paginated concrete-schema scan across
// all entities in (carrierType, carrierID), validating in memory with zero DB
// locks held and writing each chunk in a short fenced transaction:
//
//	Carrier FOR SHARE -> SchemaCheckState FOR UPDATE -> failing Entities FOR SHARE ORDER BY id ASC -> SchemaConflict
//
// Returns (totalChecked, totalConflicts, err). If err == context.Canceled or
// context.DeadlineExceeded (graceful shutdown / lost lease), SchemaCheckState
// is intentionally NOT mutated so Job Reconcile can resume cleanly on restart.
func (ctx *MahresourcesContext) runSchemaConflictScan(
	reqCtx context.Context,
	carrierType string,
	carrierID uint,
	expectedHash string,
	expectedGen int64,
	jobHook *schemaScanJobHook,
) (int64, int64, error) {
	_, entityTable, fkCol, entityType, ok := carrierTableInfo(carrierType)
	if !ok {
		return 0, 0, fmt.Errorf("unknown carrier type %q", carrierType)
	}
	unscoped := unscopedTx(ctx.db)

	// Step 1: verify state and load carrier MetaSchema.
	var compiled *schemaconcrete.CompiledSchema
	var totalCount int64
	superseded := false

	err := unscoped.Transaction(func(tx *gorm.DB) error {
		locked, err := lockCarriersForShareTx(tx, carrierType, []uint{carrierID})
		if err != nil {
			return err
		}
		carrier, exists := locked[carrierID]
		if !exists {
			superseded = true
			return nil
		}
		var state models.SchemaCheckState
		q := tx.Where("carrier_type = ? AND carrier_id = ?", carrierType, carrierID)
		if tx.Dialector.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
		}
		if err := q.First(&state).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				superseded = true
				return nil
			}
			return err
		}
		if state.SchemaHash != expectedHash || state.Generation != expectedGen {
			superseded = true
			return nil
		}
		compiled = ctx.compileCarrierConcreteSchema(carrier.MetaSchema)
		if !compiled.HasConcrete || compiled.Hash != expectedHash {
			superseded = true
			return nil
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	if superseded {
		return 0, 0, errSchemaScanSuperseded
	}

	// Step 2: count total entities under ReadOnlyTxOptions and transition state to running.
	if err := unscoped.Transaction(func(tx *gorm.DB) error {
		return tx.Table(entityTable).Where(fkCol+" = ?", carrierID).Count(&totalCount).Error
	}, models.ReadOnlyTxOptions(ctx.db)...); err != nil {
		return 0, 0, err
	}

	if err := unscoped.Transaction(func(tx *gorm.DB) error {
		locked, err := lockCarriersForShareTx(tx, carrierType, []uint{carrierID})
		if err != nil {
			return err
		}
		if _, exists := locked[carrierID]; !exists {
			superseded = true
			return nil
		}
		var state models.SchemaCheckState
		q := tx.Where("carrier_type = ? AND carrier_id = ?", carrierType, carrierID)
		if tx.Dialector.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
		}
		if err := q.First(&state).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				superseded = true
				return nil
			}
			return err
		}
		if state.SchemaHash != expectedHash || state.Generation != expectedGen {
			superseded = true
			return nil
		}
		updates := map[string]any{
			"status":        models.SchemaCheckStatusRunning,
			"total_count":   totalCount,
			"checked_count": int64(0),
			"last_error":    "",
			"updated_at":    time.Now().UTC(),
		}
		if jobHook != nil && jobHook.jobID != "" {
			updates["job_id"] = jobHook.jobID
		}
		return tx.Model(&models.SchemaCheckState{}).
			Where("carrier_type = ? AND carrier_id = ? AND schema_hash = ? AND generation = ?", carrierType, carrierID, expectedHash, expectedGen).
			Updates(updates).Error
	}); err != nil {
		return 0, 0, err
	}
	if superseded {
		return 0, 0, errSchemaScanSuperseded
	}

	chunkSize := schemaConflictScanChunkSize
	if chunkSize <= 0 {
		chunkSize = 500
	}

	type scanRow struct {
		ID   uint
		Meta types.JSON
	}

	var lastID uint
	var checked int64
	chunkIdx := 0

	for {
		// Distinguish graceful shutdown / lost lease (reqCtx.Err() != nil) from
		// explicit user cancel intent (jobHook.isCancelled()).
		if err := reqCtx.Err(); err != nil {
			return checked, 0, err
		}
		if jobHook != nil && jobHook.isCancelled != nil {
			if canceled, cErr := jobHook.isCancelled(); cErr == nil && canceled {
				return checked, 0, errSchemaScanUserCanceled
			}
		}

		var rows []scanRow
		if err := unscoped.Transaction(func(tx *gorm.DB) error {
			return tx.Table(entityTable).
				Select("id, meta").
				Where(fkCol+" = ? AND id > ?", carrierID, lastID).
				Order("id ASC").
				Limit(chunkSize).
				Find(&rows).Error
		}, models.ReadOnlyTxOptions(ctx.db)...); err != nil {
			return checked, 0, err
		}
		if len(rows) == 0 {
			break
		}
		lastID = rows[len(rows)-1].ID

		// Validate entire chunk in memory with zero DB locks held!
		type candidateFail struct {
			id         uint
			chunkMeta  []byte
			violations []schemaconcrete.Violation
		}
		var failing []candidateFail
		var passingIDs []uint
		for _, r := range rows {
			vs, vErr := compiled.Validate([]byte(r.Meta))
			if vErr != nil {
				return checked, 0, vErr
			}
			if len(vs) > 0 {
				failing = append(failing, candidateFail{
					id:         r.ID,
					chunkMeta:  append([]byte(nil), []byte(r.Meta)...),
					violations: vs,
				})
			} else {
				passingIDs = append(passingIDs, r.ID)
			}
		}

		if schemaConflictScanChunkHook != nil {
			schemaConflictScanChunkHook(carrierType, carrierID, chunkIdx)
		}
		chunkIdx++

		// Re-check shutdown/cancel before opening the short fenced write tx.
		if err := reqCtx.Err(); err != nil {
			return checked, 0, err
		}

		// Short fenced write tx: Carrier FOR SHARE -> SchemaCheckState FOR UPDATE ->
		// failing Entities FOR SHARE ORDER BY id ASC -> SchemaConflict writes.
		checked += int64(len(rows))
		if err := unscoped.Transaction(func(tx *gorm.DB) error {
			locked, err := lockCarriersForShareTx(tx, carrierType, []uint{carrierID})
			if err != nil {
				return err
			}
			if _, exists := locked[carrierID]; !exists {
				superseded = true
				return nil
			}
			var state models.SchemaCheckState
			q := tx.Where("carrier_type = ? AND carrier_id = ?", carrierType, carrierID)
			if tx.Dialector.Name() == "postgres" {
				q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
			}
			if err := q.First(&state).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					superseded = true
					return nil
				}
				return err
			}
			if state.SchemaHash != expectedHash || state.Generation != expectedGen {
				superseded = true
				return nil
			}

			// Exact bytes.Equal write-skew guard on failing rows (Step 5: Entities FOR SHARE ORDER BY id ASC).
			now := time.Now().UTC()
			var toUpsert []models.SchemaConflict
			var verifiedFixedIDs []uint
			if len(failing) > 0 {
				failIDs := make([]uint, len(failing))
				failByID := make(map[uint]candidateFail, len(failing))
				for i, f := range failing {
					failIDs[i] = f.id
					failByID[f.id] = f
				}
				sort.Slice(failIDs, func(i, j int) bool { return failIDs[i] < failIDs[j] })

				type liveRow struct {
					ID        uint
					Meta      types.JSON
					CarrierID *uint `gorm:"column:carrier_fk"`
				}
				var liveRows []liveRow
				lq := tx.Table(entityTable).
					Select("id, meta, "+fkCol+" AS carrier_fk").
					Where("id IN ?", failIDs).
					Order("id ASC")
				if tx.Dialector.Name() == "postgres" {
					lq = lq.Clauses(clause.Locking{Strength: clause.LockingStrengthShare})
				}
				if err := lq.Find(&liveRows).Error; err != nil {
					return err
				}
				for _, lr := range liveRows {
					// Deleted or moved to another carrier since chunk read: skip!
					if lr.CarrierID == nil || *lr.CarrierID != carrierID {
						continue
					}
					cand := failByID[lr.ID]
					vs := cand.violations
					if !bytes.Equal([]byte(lr.Meta), cand.chunkMeta) {
						// Modified since chunk read: re-validate liveMeta!
						var vErr error
						vs, vErr = compiled.Validate([]byte(lr.Meta))
						if vErr != nil {
							return vErr
						}
						if len(vs) == 0 {
							// Fixed mid-scan: clear this carrier's stale conflict instead of writing a phantom!
							verifiedFixedIDs = append(verifiedFixedIDs, lr.ID)
							continue
						}
					}
					encodedVs, err := json.Marshal(vs)
					if err != nil {
						return err
					}
					toUpsert = append(toUpsert, models.SchemaConflict{
						CarrierType:      carrierType,
						CarrierID:        carrierID,
						EntityType:       entityType,
						EntityID:         lr.ID,
						SchemaHash:       expectedHash,
						SchemaGeneration: expectedGen,
						Violations:       types.JSON(encodedVs),
						DetectedAt:       now,
					})
				}
			}

			// Step 6: upsert verified conflicts and clear passing ones.
			if len(toUpsert) > 0 {
				if err := tx.Clauses(clause.OnConflict{
					Columns: []clause.Column{{Name: "entity_type"}, {Name: "entity_id"}},
					DoUpdates: clause.AssignmentColumns([]string{
						"carrier_type", "carrier_id", "schema_hash",
						"schema_generation", "violations", "detected_at",
					}),
				}).Create(&toUpsert).Error; err != nil {
					return err
				}
			}
			if len(passingIDs) > 0 && hasConcreteTable(tx, &models.SchemaConflict{}, "schema_conflicts") {
				// Unlocked passingIDs only clear prior-generation conflicts for THIS carrier,
				// so a concurrent recategorization to another concrete carrier or a same-generation
				// conflict written by reevaluateStrippedNotesAfterCommit can never be wiped.
				for _, chunk := range chunkUints(passingIDs, massEditChunkSize) {
					if err := unscopedTx(tx).
						Where(
							"carrier_type = ? AND carrier_id = ? AND entity_type = ? AND entity_id IN ? AND (schema_hash <> ? OR schema_generation <> ?)",
							carrierType, carrierID, entityType, chunk, expectedHash, expectedGen,
						).
						Delete(&models.SchemaConflict{}).Error; err != nil {
						return err
					}
				}
			}
			if len(verifiedFixedIDs) > 0 && hasConcreteTable(tx, &models.SchemaConflict{}, "schema_conflicts") {
				for _, chunk := range chunkUints(verifiedFixedIDs, massEditChunkSize) {
					if err := unscopedTx(tx).
						Where(
							"carrier_type = ? AND carrier_id = ? AND entity_type = ? AND entity_id IN ?",
							carrierType, carrierID, entityType, chunk,
						).
						Delete(&models.SchemaConflict{}).Error; err != nil {
						return err
					}
				}
			}

			return tx.Model(&models.SchemaCheckState{}).
				Where("carrier_type = ? AND carrier_id = ? AND schema_hash = ? AND generation = ?", carrierType, carrierID, expectedHash, expectedGen).
				Updates(map[string]any{
					"checked_count": checked,
					"updated_at":    now,
				}).Error
		}); err != nil {
			return checked, 0, err
		}
		if superseded {
			return checked, 0, errSchemaScanSuperseded
		}
		if jobHook != nil && jobHook.reportProgress != nil {
			jobHook.reportProgress(checked, totalCount)
		}
	}

	// Step 4: Finalization short fenced write tx.
	var finalConflicts int64
	if err := unscoped.Transaction(func(tx *gorm.DB) error {
		locked, err := lockCarriersForShareTx(tx, carrierType, []uint{carrierID})
		if err != nil {
			return err
		}
		if _, exists := locked[carrierID]; !exists {
			superseded = true
			return nil
		}
		var state models.SchemaCheckState
		q := tx.Where("carrier_type = ? AND carrier_id = ?", carrierType, carrierID)
		if tx.Dialector.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
		}
		if err := q.First(&state).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				superseded = true
				return nil
			}
			return err
		}
		if state.SchemaHash != expectedHash || state.Generation != expectedGen {
			superseded = true
			return nil
		}
		// Delete any residual conflicts for this carrier from older hashes/generations.
		if err := tx.Where("carrier_type = ? AND carrier_id = ? AND (schema_hash <> ? OR schema_generation <> ?)",
			carrierType, carrierID, expectedHash, expectedGen).
			Delete(&models.SchemaConflict{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.SchemaConflict{}).
			Where("carrier_type = ? AND carrier_id = ?", carrierType, carrierID).
			Count(&finalConflicts).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		return tx.Model(&models.SchemaCheckState{}).
			Where("carrier_type = ? AND carrier_id = ? AND schema_hash = ? AND generation = ?", carrierType, carrierID, expectedHash, expectedGen).
			Updates(map[string]any{
				"status":          models.SchemaCheckStatusCompleted,
				"checked_count":   checked,
				"total_count":     maxInt64(totalCount, checked),
				"conflict_count":  finalConflicts,
				"last_checked_at": &now,
				"last_error":      "",
				"updated_at":      now,
			}).Error
	}); err != nil {
		return checked, 0, err
	}
	if superseded {
		return checked, 0, errSchemaScanSuperseded
	}
	return checked, finalConflicts, nil
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// reevaluateStrippedNotesAfterCommit re-checks notes whose private note-app
// metadata keys were stripped by StripNoteAppEntryMetaKeys. Runs strictly
// post-commit in canonical lock order (NoteType FOR SHARE -> SchemaCheckState
// FOR UPDATE -> Note FOR SHARE -> SchemaConflict) so privacy cleanup is never
// blocked and lock order is never inverted.
func (ctx *MahresourcesContext) reevaluateStrippedNotesAfterCommit(noteIDs []uint) {
	if ctx == nil || len(noteIDs) == 0 {
		return
	}
	uniqueIDs := deduplicateUints(noteIDs)
	sort.Slice(uniqueIDs, func(i, j int) bool { return uniqueIDs[i] < uniqueIDs[j] })

	ctx.runAfterCommit(func(postCtx *MahresourcesContext) {
		if postCtx == nil || postCtx.db == nil {
			return
		}
		unscoped := unscopedTx(postCtx.db)
		for _, chunk := range chunkUints(uniqueIDs, massEditChunkSize) {
			for attempt := 0; attempt < 4; attempt++ {
				// Discover candidate note_type_ids before locking.
				var candidateTypeIDs []uint
				if err := unscoped.Model(&models.Note{}).
					Where("id IN ? AND note_type_id IS NOT NULL", chunk).
					Distinct("note_type_id").
					Pluck("note_type_id", &candidateTypeIDs).Error; err != nil {
					return
				}
				retryErr := unscoped.Transaction(func(tx *gorm.DB) error {
					if !hasConcreteTable(tx, &models.SchemaConflict{}, "schema_conflicts") {
						return nil
					}
					lockedTypes, err := lockCarriersForShareTx(tx, models.TemplateCarrierNoteType, candidateTypeIDs)
					if err != nil {
						return err
					}
					// Step 3: read/lock SchemaCheckState for locked concrete NoteTypes in asc order.
					stateByType := make(map[uint]models.SchemaCheckState, len(lockedTypes))
					sortedTypeIDs := make([]uint, 0, len(lockedTypes))
					for id := range lockedTypes {
						sortedTypeIDs = append(sortedTypeIDs, id)
					}
					sort.Slice(sortedTypeIDs, func(i, j int) bool { return sortedTypeIDs[i] < sortedTypeIDs[j] })
					hasStateTable := hasConcreteTable(tx, &models.SchemaCheckState{}, "schema_check_states")
					for _, tid := range sortedTypeIDs {
						if !hasStateTable {
							stateByType[tid] = models.SchemaCheckState{Generation: 0}
							continue
						}
						var st models.SchemaCheckState
						sq := tx.Where("carrier_type = ? AND carrier_id = ?", models.TemplateCarrierNoteType, tid)
						if tx.Dialector.Name() == "postgres" {
							sq = sq.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
						}
						if err := sq.First(&st).Error; err != nil {
							if errors.Is(err, gorm.ErrRecordNotFound) {
								// NoteType created concrete from day 1 with no scan yet: Generation = 0.
								stateByType[tid] = models.SchemaCheckState{Generation: 0}
								continue
							}
							return err
						}
						stateByType[tid] = st
					}

					// Step 5: lock notes FOR SHARE in ascending ID order.
					var notes []models.Note
					nq := tx.Select("id", "note_type_id", "meta").Where("id IN ?", chunk).Order("id ASC")
					if tx.Dialector.Name() == "postgres" {
						nq = nq.Clauses(clause.Locking{Strength: clause.LockingStrengthShare})
					}
					if err := nq.Find(&notes).Error; err != nil {
						return err
					}
					for _, n := range notes {
						if n.NoteTypeId != nil && *n.NoteTypeId != 0 {
							if _, ok := lockedTypes[*n.NoteTypeId]; !ok {
								return errConcreteLockDrift
							}
						}
					}

					now := time.Now().UTC()
					var toUpsert []models.SchemaConflict
					var toClear []uint
					for _, n := range notes {
						if n.NoteTypeId == nil || *n.NoteTypeId == 0 {
							toClear = append(toClear, n.ID)
							continue
						}
						carrier := lockedTypes[*n.NoteTypeId]
						cs := postCtx.compileCarrierConcreteSchema(carrier.MetaSchema)
						if !cs.HasConcrete {
							toClear = append(toClear, n.ID)
							continue
						}
						vs, err := cs.Validate([]byte(n.Meta))
						if err != nil {
							return err
						}
						if len(vs) == 0 {
							toClear = append(toClear, n.ID)
							continue
						}
						encodedVs, err := json.Marshal(vs)
						if err != nil {
							return err
						}
						st := stateByType[carrier.ID]
						toUpsert = append(toUpsert, models.SchemaConflict{
							CarrierType:      models.TemplateCarrierNoteType,
							CarrierID:        carrier.ID,
							EntityType:       models.SchemaEntityNote,
							EntityID:         n.ID,
							SchemaHash:       cs.Hash,
							SchemaGeneration: st.Generation,
							Violations:       types.JSON(encodedVs),
							DetectedAt:       now,
						})
					}
					if len(toUpsert) > 0 {
						if err := tx.Clauses(clause.OnConflict{
							Columns: []clause.Column{{Name: "entity_type"}, {Name: "entity_id"}},
							DoUpdates: clause.AssignmentColumns([]string{
								"carrier_type", "carrier_id", "schema_hash",
								"schema_generation", "violations", "detected_at",
							}),
						}).Create(&toUpsert).Error; err != nil {
							return err
						}
					}
					if len(toClear) > 0 {
						if err := clearEntitySchemaConflictsTx(tx, models.SchemaEntityNote, toClear); err != nil {
							return err
						}
					}
					return nil
				})
				if errors.Is(retryErr, errConcreteLockDrift) {
					continue
				}
				break
			}
		}
	})
}

// --- Public Read APIs (read-prefixed for TestTaxonomyOperationsCarryARoleGuard) ---

// HasCarrierConcreteSchema reports whether a MetaSchema JSON string contains
// any concrete rules.
func (ctx *MahresourcesContext) HasCarrierConcreteSchema(metaSchema string) bool {
	return ctx.compileCarrierConcreteSchema(metaSchema).HasConcrete
}

// GetCarrierSchemaConflicts returns the check state and a keyset-paginated list
// of visible schema conflicts for a Category, ResourceCategory, or NoteType.
// Always joins through GORM against the entity table so group-limited principals
// only see in-subtree conflicts, always computes live TotalConflicts from that
// joined count, and redacts global progress/JobID/LastError for scoped principals.
func (ctx *MahresourcesContext) GetCarrierSchemaConflicts(carrierType string, carrierID uint, afterID uint, limit int) (*contracts.SchemaConflictListResponse, error) {
	_, entityTable, _, entityType, ok := carrierTableInfo(carrierType)
	if !ok {
		return nil, fmt.Errorf("unknown carrier type %q", carrierType)
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	// Verify carrier exists and read its MetaSchema.
	var metaSchema string
	switch carrierType {
	case models.TemplateCarrierCategory:
		var c models.Category
		if err := ctx.db.Select("id", "meta_schema").First(&c, carrierID).Error; err != nil {
			return nil, err
		}
		metaSchema = c.MetaSchema
	case models.TemplateCarrierResourceCategory:
		var rc models.ResourceCategory
		if err := ctx.db.Select("id", "meta_schema").First(&rc, carrierID).Error; err != nil {
			return nil, err
		}
		metaSchema = rc.MetaSchema
	case models.TemplateCarrierNoteType:
		var nt models.NoteType
		if err := ctx.db.Select("id", "meta_schema").First(&nt, carrierID).Error; err != nil {
			return nil, err
		}
		metaSchema = nt.MetaSchema
	}

	hasConcrete := ctx.compileCarrierConcreteSchema(metaSchema).HasConcrete

	// Load SchemaCheckState (optional — may not exist yet for freshly created carriers).
	var state models.SchemaCheckState
	hasState := false
	if hasConcreteTable(ctx.db, &models.SchemaCheckState{}, "schema_check_states") {
		err := unscopedTx(ctx.db).
			Where("carrier_type = ? AND carrier_id = ?", carrierType, carrierID).
			First(&state).Error
		if err == nil {
			hasState = true
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}

	// Pre-dispatch terminal Job settlement: if state is pending/running with a
	// JobID whose Job already terminated pre-dispatch (e.g. canceled while queued),
	// settle SchemaCheckState to failed so the UI poller never spins forever.
	if hasState && state.JobID != nil && *state.JobID != "" &&
		(state.Status == models.SchemaCheckStatusPending || state.Status == models.SchemaCheckStatusRunning) &&
		ctx.JobService() != nil {
		if snap, jErr := ctx.JobService().Get(ctx.jobDeps(), jobs.Access{Administrator: true}, *state.JobID); jErr == nil {
			switch snap.State {
			case jobs.StateCancelled, jobs.StateFailed, jobs.StateBlocked:
				reason := ""
				if snap.Failure != nil {
					reason = snap.Failure.Message
				}
				if reason == "" {
					reason = fmt.Sprintf("background check %s", snap.State)
				}
				ctx.failSchemaCheckState(carrierType, carrierID, state.SchemaHash, state.Generation, reason)
				state.Status = models.SchemaCheckStatusFailed
				state.LastError = reason
			}
		}
	}

	// Build scoped joined query against the entity table through ctx.db's GORM
	// model so the subtree scope callback automatically confines rows!
	entityModel := entityModelForType(entityType)
	baseJoin := func() *gorm.DB {
		return ctx.db.Model(entityModel).
			Joins("INNER JOIN schema_conflicts sc ON sc.entity_type = ? AND sc.entity_id = "+entityTable+".id", entityType).
			Where("sc.carrier_type = ? AND sc.carrier_id = ?", carrierType, carrierID)
	}

	var totalConflicts int64
	type joinedRow struct {
		EntityID   uint       `gorm:"column:entity_id"`
		EntityName string     `gorm:"column:entity_name"`
		Violations types.JSON `gorm:"column:violations"`
		DetectedAt time.Time  `gorm:"column:detected_at"`
	}
	var rows []joinedRow
	if hasConcreteTable(ctx.db, &models.SchemaConflict{}, "schema_conflicts") {
		if err := baseJoin().Count(&totalConflicts).Error; err != nil {
			return nil, err
		}
		listQ := baseJoin().
			Select(entityTable + ".id AS entity_id, " + entityTable + ".name AS entity_name, sc.violations AS violations, sc.detected_at AS detected_at").
			Order(entityTable + ".id ASC").
			Limit(limit + 1)
		if afterID > 0 {
			listQ = listQ.Where(entityTable+".id > ?", afterID)
		}
		if err := listQ.Find(&rows).Error; err != nil {
			return nil, err
		}
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	conflicts := make([]contracts.SchemaConflictRecord, 0, len(rows))
	var nextAfterID uint
	for _, r := range rows {
		nextAfterID = r.EntityID
		conflicts = append(conflicts, contracts.SchemaConflictRecord{
			CarrierType: carrierType,
			CarrierID:   carrierID,
			EntityType:  entityType,
			EntityID:    r.EntityID,
			EntityName:  r.EntityName,
			Violations:  decodeContractViolations(r.Violations),
			DetectedAt:  r.DetectedAt,
		})
	}

	status := models.SchemaCheckStatusIdle
	if hasState {
		status = state.Status
	} else if hasConcrete {
		status = models.SchemaCheckStatusCompleted
	}

	stateView := contracts.SchemaCheckStateView{
		CarrierType:   carrierType,
		CarrierID:     carrierID,
		HasConcrete:   hasConcrete,
		Status:        status,
		LastCheckedAt: state.LastCheckedAt,
	}

	// Strictly redact global counts, JobID, and LastError for group-limited principals!
	if !ctx.isScopedPrincipal() && hasState {
		checked := state.CheckedCount
		total := state.TotalCount
		stateView.CheckedCount = &checked
		stateView.TotalCount = &total
		stateView.LastError = state.LastError
		if state.JobID != nil && *state.JobID != "" && ctx.JobService() != nil {
			if _, jErr := ctx.GetJob(*state.JobID); jErr == nil {
				jid := *state.JobID
				stateView.JobID = &jid
				stateView.CanViewJob = true
			}
		}
	}

	return &contracts.SchemaConflictListResponse{
		CheckState:     stateView,
		TotalConflicts: totalConflicts,
		HasMore:        hasMore,
		NextAfterID:    nextAfterID,
		Conflicts:      conflicts,
	}, nil
}

// GetEntitySchemaConflict returns the active SchemaConflict for a single entity
// if the entity is visible to ctx's principal, or (nil, nil) if none exists.
// Returns gorm.ErrRecordNotFound if the entity does not exist or is out of scope.
func (ctx *MahresourcesContext) GetEntitySchemaConflict(entityType string, entityID uint) (*contracts.SchemaConflictRecord, error) {
	carrierType := carrierTypeForEntity(entityType)
	_, entityTable, _, _, ok := carrierTableInfo(carrierType)
	if !ok {
		return nil, fmt.Errorf("unknown entity type %q", entityType)
	}
	entityModel := entityModelForType(entityType)

	// Verify entity exists and is visible under subtree scope.
	var names []string
	if err := ctx.db.Model(entityModel).Where("id = ?", entityID).Pluck("name", &names).Error; err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	entityName := names[0]

	if !hasConcreteTable(ctx.db, &models.SchemaConflict{}, "schema_conflicts") {
		return nil, nil
	}

	var conflict models.SchemaConflict
	err := unscopedTx(ctx.db).
		Where("entity_type = ? AND entity_id = ?", entityType, entityID).
		First(&conflict).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	_ = entityTable
	return &contracts.SchemaConflictRecord{
		CarrierType: conflict.CarrierType,
		CarrierID:   conflict.CarrierID,
		EntityType:  conflict.EntityType,
		EntityID:    conflict.EntityID,
		EntityName:  entityName,
		Violations:  decodeContractViolations(conflict.Violations),
		DetectedAt:  conflict.DetectedAt,
	}, nil
}

// ListEntityConflictIDs batch-checks which entity IDs in entityIDs currently
// have an active SchemaConflict (single query, zero N+1, respects subtree scope).
func (ctx *MahresourcesContext) ListEntityConflictIDs(entityType string, entityIDs []uint) (map[uint]bool, error) {
	result := make(map[uint]bool)
	if len(entityIDs) == 0 {
		return result, nil
	}
	carrierType := carrierTypeForEntity(entityType)
	_, entityTable, _, _, ok := carrierTableInfo(carrierType)
	if !ok {
		return result, fmt.Errorf("unknown entity type %q", entityType)
	}
	unique := deduplicateUints(entityIDs)
	entityModel := entityModelForType(entityType)

	if !hasConcreteTable(ctx.db, &models.SchemaConflict{}, "schema_conflicts") {
		return result, nil
	}

	for _, chunk := range chunkUints(unique, massEditChunkSize) {
		var foundIDs []uint
		err := ctx.db.Model(entityModel).
			Joins("INNER JOIN schema_conflicts sc ON sc.entity_type = ? AND sc.entity_id = "+entityTable+".id", entityType).
			Where(entityTable+".id IN ?", chunk).
			Pluck(entityTable+".id", &foundIDs).Error
		if err != nil {
			return nil, err
		}
		for _, id := range foundIDs {
			result[id] = true
		}
	}
	return result, nil
}

// --- Public Guarded Manual Recheck APIs ---

// CheckCategorySchemaConflicts re-scans all groups in a Category against its
// concrete MetaSchema rules. Requires taxonomy role (admin).
func (ctx *MahresourcesContext) CheckCategorySchemaConflicts(categoryID uint) (*contracts.SchemaConflictCheckResponse, error) {
	if err := ctx.requireTaxonomyRole("checking category schema conflicts"); err != nil {
		return nil, err
	}
	return ctx.checkCarrierSchemaConflicts(models.TemplateCarrierCategory, categoryID)
}

// CheckResourceCategorySchemaConflicts re-scans all resources in a ResourceCategory
// against its concrete MetaSchema rules. Requires taxonomy role (admin).
func (ctx *MahresourcesContext) CheckResourceCategorySchemaConflicts(resourceCategoryID uint) (*contracts.SchemaConflictCheckResponse, error) {
	if err := ctx.requireTaxonomyRole("checking resource category schema conflicts"); err != nil {
		return nil, err
	}
	return ctx.checkCarrierSchemaConflicts(models.TemplateCarrierResourceCategory, resourceCategoryID)
}

// CheckNoteTypeSchemaConflicts re-scans all notes in a NoteType against its
// concrete MetaSchema rules. Requires editor role (editor or admin).
func (ctx *MahresourcesContext) CheckNoteTypeSchemaConflicts(noteTypeID uint) (*contracts.SchemaConflictCheckResponse, error) {
	if err := ctx.requireEditorRole("checking note type schema conflicts"); err != nil {
		return nil, err
	}
	return ctx.checkCarrierSchemaConflicts(models.TemplateCarrierNoteType, noteTypeID)
}

func (ctx *MahresourcesContext) checkCarrierSchemaConflicts(carrierType string, carrierID uint) (*contracts.SchemaConflictCheckResponse, error) {
	var plan carrierCheckPlan
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		locked, err := lockCarriersForUpdateTx(tx, carrierType, []uint{carrierID})
		if err != nil {
			return err
		}
		carrier, exists := locked[carrierID]
		if !exists {
			return gorm.ErrRecordNotFound
		}
		p, err := ctx.prepareCarrierSchemaCheckTx(tx, carrierType, carrier.ID, carrier.Name, "", carrier.MetaSchema, true)
		if err != nil {
			return err
		}
		plan = p
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !plan.needed {
		return &contracts.SchemaConflictCheckResponse{
			CarrierType:    carrierType,
			CarrierID:      carrierID,
			Status:         models.SchemaCheckStatusCompleted,
			TotalCount:     0,
			TotalConflicts: 0,
			Inline:         true,
		}, nil
	}
	return ctx.executeCarrierSchemaCheck(plan)
}

func entityModelForType(entityType string) any {
	switch entityType {
	case models.SchemaEntityGroup:
		return &models.Group{}
	case models.SchemaEntityResource:
		return &models.Resource{}
	case models.SchemaEntityNote:
		return &models.Note{}
	default:
		return nil
	}
}

func decodeContractViolations(raw types.JSON) []contracts.SchemaViolation {
	if len(raw) == 0 {
		return nil
	}
	var out []contracts.SchemaViolation
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}
