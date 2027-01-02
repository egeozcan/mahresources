package groupio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/afero"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/archive"
	"mahresources/download_queue"
	"mahresources/models"
	"mahresources/models/block_types"
	"mahresources/models/types"
	"mahresources/mrql"
	"mahresources/schemaconcrete"
)

const applyBatchSize = 500

// ApplyImport executes an import plan with user decisions. Two-phase:
// Phase 1 walks the tar (collect metadata + write blobs + buffer previews).
// Phase 2 creates DB entities in batched transactions from the collected data.
// Single-shot: caller must delete the plan file after enqueue to prevent re-apply.
func (ctx *opCtx) ApplyImport(
	cancelCtx context.Context,
	parseJobID string,
	planPath string,
	decisions *ImportDecisions,
	sink download_queue.ProgressSink,
) (*ImportApplyResult, error) {
	plan, err := ctx.loadPlanAt(planPath)
	if err != nil {
		return nil, fmt.Errorf("load plan: %w", err)
	}
	if err := plan.ValidateForApply(decisions); err != nil {
		return nil, err
	}

	if decisions.GUIDCollisionPolicy == "" {
		decisions.GUIDCollisionPolicy = "merge"
	}

	tarPath := filepath.Join("_imports", parseJobID+".tar")

	// --- Phase 1: collect entity payloads + write blobs + buffer previews ---
	sink.SetPhase("reading archive")
	state := &applyState{
		ctx:                ctx,
		plan:               plan,
		decisions:          decisions,
		sink:               sink,
		cancelCtx:          cancelCtx,
		idMap:              make(map[string]uint),
		skippedM2M:         make(map[string]bool),
		blobPaths:          make(map[string]string),
		previewData:        make(map[string][]byte),
		createdResourceIDs: make(map[string]bool),
		concreteCache:      schemaconcrete.NewCompileCache(256),
		// RetrySafe defaults true — Phase 1 collection flips it false for
		// legacy pre-GUID archives that would duplicate groups/notes on retry.
		result: &ImportApplyResult{RetrySafe: true},
	}

	collector, err := state.collectAndWriteBlobs(tarPath)
	if err != nil {
		// Phase 1 failure: no DB rows created yet, nothing to clean up.
		return nil, err
	}
	state.collector = collector
	state.evaluateRetrySafety()

	// --- Phase 2: create DB entities in batched transactions ---
	// From this point on, every error return includes state.result so the
	// caller can persist the created-ID lists for partial-failure cleanup.

	if err := cancelCtx.Err(); err != nil {
		return state.result, err
	}

	sink.SetPhase("resolving schema definitions")
	if err := state.applySchemaDefDecisions(); err != nil {
		return state.result, fmt.Errorf("schema defs: %w", err)
	}

	if err := cancelCtx.Err(); err != nil {
		return state.result, err
	}

	sink.SetPhase("resolving series")
	if err := state.applySeries(); err != nil {
		return state.result, fmt.Errorf("series: %w", err)
	}

	sink.SetPhase("validating concrete schemas")
	if err := state.prevalidateImportConcreteSchemas(); err != nil {
		return state.result, err
	}

	sink.SetPhase("creating groups")
	if err := state.applyGroups(); err != nil {
		return state.result, fmt.Errorf("groups: %w", err)
	}

	if err := cancelCtx.Err(); err != nil {
		return state.result, err
	}

	// Resources in batches of 500 — each batch is one transaction covering
	// the resource row, version rows, CurrentVersionID, and preview rows.
	sink.SetPhase("creating resources")
	if err := state.applyResources(); err != nil {
		return state.result, fmt.Errorf("resources: %w", err)
	}

	if err := cancelCtx.Err(); err != nil {
		return state.result, err
	}

	// Notes in batches of 500
	sink.SetPhase("creating notes")
	if err := state.applyNotes(); err != nil {
		return state.result, fmt.Errorf("notes: %w", err)
	}

	if err := cancelCtx.Err(); err != nil {
		return state.result, err
	}

	sink.SetPhase("wiring relationships")
	if err := state.applyM2MLinks(); err != nil {
		return state.result, fmt.Errorf("m2m links: %w", err)
	}
	if err := state.applyDanglingDecisions(); err != nil {
		return state.result, fmt.Errorf("dangling refs: %w", err)
	}

	sink.SetPhase("completed")
	state.result.Warnings = append(plan.Warnings, state.result.Warnings...)
	return state.result, nil
}

// applyState holds all mutable state for the apply operation. Methods on this
// struct implement each phase of the apply pipeline.
type applyState struct {
	ctx       *opCtx
	collector *importDataCollector
	plan      *ImportPlan
	decisions *ImportDecisions
	sink      download_queue.ProgressSink
	cancelCtx context.Context

	// idMap tracks export_id -> destination DB ID for all created/mapped entities.
	// Also stores decision_key -> destination ID for schema def mappings.
	idMap map[string]uint

	// skippedM2M holds export IDs of entities whose existing rows must NOT
	// receive M2M wiring (tags, related entities, group relations) from the
	// archive. Populated by GUID-skip, hash-skip, and manifest-only-missing-bytes
	// branches; honored by applyM2MLinks.
	skippedM2M map[string]bool

	// blobPaths: hash -> filesystem path (computed during collection, written during walk)
	blobPaths map[string]string

	// previewData: preview_export_id -> raw bytes (buffered from tar, consumed during
	// resource batch creation). Cleared entry-by-entry after use to free memory.
	previewData map[string][]byte

	// createdResourceIDs: tracks export IDs of resources that were actually created
	// (not skipped via hash collision). Only created resources receive previews/versions.
	createdResourceIDs map[string]bool

	// concreteCache avoids recompiling the same carrier MetaSchema repeatedly
	// across pre-validation and per-batch entity writes.
	concreteCache *schemaconcrete.CompileCache

	result *ImportApplyResult
}

// collectAndWriteBlobs walks the tar once. Entity metadata is collected into the
// returned importDataCollector. Blob files are written to disk. Preview bytes are
// buffered into state.previewData. If a blob write fails (disk full, permissions),
// the error is returned before any DB rows exist — clean failure.
func (s *applyState) collectAndWriteBlobs(tarPath string) (*importDataCollector, error) {
	f, err := s.ctx.fs.Open(tarPath)
	if err != nil {
		return nil, fmt.Errorf("open tar: %w", err)
	}
	defer f.Close()

	r, err := archive.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("new reader: %w", err)
	}
	defer r.Close()

	if _, err := r.ReadManifest(); err != nil {
		// See ParseImport: the archive reader's message is already user-facing.
		return nil, err
	}

	v := &collectBlobVisitor{
		collector: &importDataCollector{
			groups:    make(map[string]*archive.GroupPayload),
			notes:     make(map[string]*archive.NotePayload),
			resources: make(map[string]*archive.ResourcePayload),
			series:    make(map[string]*archive.SeriesPayload),
		},
		fs:          s.ctx.fs,
		cancelCtx:   s.cancelCtx,
		blobPaths:   s.blobPaths,
		previewData: s.previewData,
	}

	if err := r.Walk(v); err != nil {
		return nil, fmt.Errorf("walk tar: %w", err)
	}

	return v.collector, nil
}

// collectBlobVisitor collects entity metadata, writes blobs, buffers previews.
type collectBlobVisitor struct {
	collector       *importDataCollector
	fs              afero.Fs
	cancelCtx       context.Context
	blobPaths       map[string]string // hash -> path (populated during walk)
	previewData     map[string][]byte // preview_export_id -> bytes
	hashContentType map[string]string // built lazily on first blob
	hashMapBuilt    bool
}

func (v *collectBlobVisitor) OnGroup(p *archive.GroupPayload) error { return v.collector.OnGroup(p) }
func (v *collectBlobVisitor) OnNote(p *archive.NotePayload) error   { return v.collector.OnNote(p) }
func (v *collectBlobVisitor) OnResource(p *archive.ResourcePayload) error {
	return v.collector.OnResource(p)
}
func (v *collectBlobVisitor) OnSeries(p *archive.SeriesPayload) error { return v.collector.OnSeries(p) }
func (v *collectBlobVisitor) OnCategoryDefs(d []archive.CategoryDef) error {
	return v.collector.OnCategoryDefs(d)
}
func (v *collectBlobVisitor) OnNoteTypeDefs(d []archive.NoteTypeDef) error {
	return v.collector.OnNoteTypeDefs(d)
}
func (v *collectBlobVisitor) OnResourceCategoryDefs(d []archive.ResourceCategoryDef) error {
	return v.collector.OnResourceCategoryDefs(d)
}
func (v *collectBlobVisitor) OnTagDefs(d []archive.TagDef) error { return v.collector.OnTagDefs(d) }
func (v *collectBlobVisitor) OnGroupRelationTypeDefs(d []archive.GroupRelationTypeDef) error {
	return v.collector.OnGroupRelationTypeDefs(d)
}

func (v *collectBlobVisitor) OnBlob(hash string, body io.Reader, size int64) error {
	if err := v.cancelCtx.Err(); err != nil {
		return err
	}
	// Lazily build hash->contentType from collected resource payloads
	if !v.hashMapBuilt {
		v.hashMapBuilt = true
		v.hashContentType = make(map[string]string)
		for _, r := range v.collector.resources {
			if r.Hash != "" {
				v.hashContentType[r.Hash] = r.ContentType
			}
			for _, ver := range r.Versions {
				if ver.Hash != "" {
					v.hashContentType[ver.Hash] = ver.ContentType
				}
			}
		}
	}

	ct := v.hashContentType[hash]
	loc, err := importBlobLocation(hash, ct)
	if err != nil {
		return err
	}
	v.blobPaths[hash] = loc

	// Skip if already on disk (content-addressed, idempotent)
	if _, err := v.fs.Stat(loc); err == nil {
		return nil
	}
	if err := v.fs.MkdirAll(filepath.Dir(loc), 0755); err != nil {
		return fmt.Errorf("create blob dir: %w", err)
	}
	f, err := v.fs.Create(loc)
	if err != nil {
		return fmt.Errorf("create blob %s: %w", hash, err)
	}
	_, copyErr := io.Copy(f, body)
	f.Close()
	if copyErr != nil {
		return fmt.Errorf("write blob %s: %w", hash, copyErr)
	}
	return nil
}

func (v *collectBlobVisitor) OnPreview(previewExportID string, body io.Reader, size int64) error {
	if err := v.cancelCtx.Err(); err != nil {
		return err
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return fmt.Errorf("read preview %s: %w", previewExportID, err)
	}
	v.previewData[previewExportID] = data
	return nil
}

// --- Helpers used by all apply phases ---

// importBlobLocation computes the filesystem path for a blob based on hash
// and content type. Uses "resources/" folder to match the normal upload path.
//
// The hash comes from the archive, so it is refused unless it is a digest
// (issue #94): path.Join only cleans, and "../_job_replay_key" would leave
// resources/. The archive reader already refuses such an archive; this keeps
// the path safe if a hash ever reaches here another way. An empty hash keeps
// its old location, which names no attacker-chosen file.
func importBlobLocation(hash, contentType string) (string, error) {
	if hash != "" && !archive.IsDigest(hash) {
		return "", fmt.Errorf("blob hash %q is not a content digest", hash)
	}
	ext := ""
	if exts, _ := mime.ExtensionsByType(contentType); len(exts) > 0 {
		ext = exts[0]
	}
	return path.Join("resources", hash+ext), nil
}

// sanitizeImportedContentType returns ct unchanged (true) when it is empty or a
// well-formed media type made only of RFC 6838 name characters plus what
// parameters need. Anything else (quotes, backticks, parentheses...) would be
// stored verbatim and later interpolated into pages, so it is replaced with
// application/octet-stream (false). mime.ParseMediaType alone accepts ' and `.
func sanitizeImportedContentType(ct string) (string, bool) {
	if ct == "" {
		return ct, true
	}
	for i := 0; i < len(ct); i++ {
		c := ct[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte(" !#$&^_.+-/;=", c) >= 0:
		default:
			return "application/octet-stream", false
		}
	}
	if _, _, err := mime.ParseMediaType(ct); err != nil {
		return "application/octet-stream", false
	}
	return ct, true
}

func (s *applyState) isExcluded(exportID string) bool {
	for _, id := range s.decisions.ExcludedItems {
		if id == exportID {
			return true
		}
	}
	return false
}

func (s *applyState) resolveTagIDs(refs []archive.TagRef) []uint {
	ids := make([]uint, 0, len(refs))
	for _, tr := range refs {
		if tr.Ref != "" {
			if destID, ok := s.idMap[tr.Ref]; ok {
				ids = append(ids, destID)
				continue
			}
		}
		key := DecisionKeyFor("tag", MappingEntry{SourceKey: tr.Name})
		if destID, ok := s.idMap[key]; ok {
			ids = append(ids, destID)
		}
	}
	return ids
}

// evaluateRetrySafety decides whether replaying this plan against a DB that
// might already hold rows from a prior partial run is safe. Unsafe when:
//
//   - any group, note, or resource in the archive lacks a GUID (legacy
//     pre-GUID format or mixed-format archive): group/note names aren't
//     uniquely indexed, and a GUID-less resource falls into the hash
//     collision branch of applyOneResource which either silently drops
//     M2M wiring (skip policy) or inserts a duplicate row (non-skip
//     policies);
//
//   - any NoteTypeDef lacks a GUID: note_type name is not uniquely
//     indexed and the "create" action may intentionally produce a new
//     same-named row, so we can't use name-based idempotency. Without
//     GUID-based idempotency, retry would silently duplicate the def;
//
//   - GUIDCollisionPolicy == "skip": on retry, the rows created by the
//     first run now trigger the GUID collision path and land in the skip
//     branches, which add them to skippedM2M. applyM2MLinks then drops
//     the archive's tags / related entities / group relations for those
//     rows, so the retry would silently complete with an incomplete
//     graph.
//
// The handler reads result.RetrySafe to decide whether to restore the
// consumed plan for a retry; false means the user must re-upload.
func (s *applyState) evaluateRetrySafety() {
	if s.decisions.GUIDCollisionPolicy == "skip" {
		s.result.RetrySafe = false
		return
	}
	for _, gp := range s.collector.groups {
		if gp.GUID == "" {
			s.result.RetrySafe = false
			return
		}
	}
	for _, np := range s.collector.notes {
		if np.GUID == "" {
			s.result.RetrySafe = false
			return
		}
	}
	for _, rp := range s.collector.resources {
		if rp.GUID == "" {
			s.result.RetrySafe = false
			return
		}
	}
	if !s.noteTypeDefsAreRetrySafe() {
		s.result.RetrySafe = false
		return
	}
}

// noteTypeDefsAreRetrySafe returns false only if the archive carries a
// NoteTypeDef WITHOUT a GUID whose decision would take the create branch
// of applySchemaDefDecisions. Mapped (or guid_rename/skip) no-GUID defs
// stay retry-safe because replay would resolve to the same idMap entry
// without creating a new row — NoteType's non-unique name is irrelevant
// when no Create runs.
func (s *applyState) noteTypeDefsAreRetrySafe() bool {
	if len(s.collector.noteTypeDefs) == 0 {
		return true
	}
	entryByExport := make(map[string]MappingEntry, len(s.plan.Mappings.NoteTypes))
	for _, entry := range s.plan.Mappings.NoteTypes {
		if entry.SourceExportID != "" {
			entryByExport[entry.SourceExportID] = entry
		}
	}
	for _, nt := range s.collector.noteTypeDefs {
		if nt.GUID != "" {
			continue
		}
		entry, ok := entryByExport[nt.ExportID]
		if !ok {
			// No decision entry for this def — applySchemaDefDecisions
			// wouldn't process it, but treat as unsafe out of caution.
			return false
		}
		action, has := s.decisions.MappingActions[entry.DecisionKey]
		if decisionTakesCreatePath(action, has) {
			return false
		}
	}
	return true
}

// decisionTakesCreatePath mirrors applySchemaDefDecisions's branch order:
// map (with DestinationID), guid_rename, skip, then fall-through create.
// Returns true when the decision would reach the create branch.
func decisionTakesCreatePath(action MappingAction, has bool) bool {
	if !has {
		return true // no decision → default create
	}
	if action.Action == "map" && action.DestinationID != nil {
		return false
	}
	if action.Action == "guid_rename" {
		return false
	}
	if !action.Include {
		return false
	}
	return true
}

// findSchemaDefByGUID looks up a schema-def row by GUID so retries after a
// partial apply reuse rows created on a prior run instead of hitting the
// unique constraint. Returns (id, true) on match, (0, false) otherwise.
// guid == nil (fresh import) short-circuits to (0, false).
func (s *applyState) findSchemaDefByGUID(model any, guid *string) (uint, bool) {
	if guid == nil || *guid == "" {
		return 0, false
	}
	var id uint
	err := s.ctx.db.Model(model).Where("guid = ?", *guid).Limit(1).Pluck("id", &id).Error
	if err != nil || id == 0 {
		return 0, false
	}
	return id, true
}

// findSchemaDefByName is the name-based fallback for retry idempotency when
// the archive carried no GUID (e.g., schema defs turned off at export time
// so ParseImport synthesized name-only "create" mappings). A previous run
// already inserted a row with this name and a locally-generated GUID; on
// retry the unique-name index would otherwise fail the create. Also used
// for NoteType which has no unique-name index but still must not be
// silently duplicated on a retry (duplicate would poison resolveNoteTypeID).
func (s *applyState) findSchemaDefByName(model any, name string) (uint, bool) {
	if name == "" {
		return 0, false
	}
	var id uint
	err := s.ctx.db.Model(model).Where("name = ?", name).Limit(1).Pluck("id", &id).Error
	if err != nil || id == 0 {
		return 0, false
	}
	return id, true
}

// findGRTByCompositeKey is GRT's analog of findSchemaDefByName. GRT's
// uniqueness is the composite (name, from_category_id, to_category_id),
// so name alone is insufficient. Used on retry when a prior partial apply
// already inserted this GRT without a GUID we can key on.
func (s *applyState) findGRTByCompositeKey(grt *models.GroupRelationType) (uint, bool) {
	if grt.Name == "" {
		return 0, false
	}
	q := s.ctx.db.Model(&models.GroupRelationType{}).Where("name = ?", grt.Name)
	if grt.FromCategoryId != nil {
		q = q.Where("from_category_id = ?", *grt.FromCategoryId)
	} else {
		q = q.Where("from_category_id IS NULL")
	}
	if grt.ToCategoryId != nil {
		q = q.Where("to_category_id = ?", *grt.ToCategoryId)
	} else {
		q = q.Where("to_category_id IS NULL")
	}
	var id uint
	if err := q.Limit(1).Pluck("id", &id).Error; err != nil || id == 0 {
		return 0, false
	}
	return id, true
}

// gateCarrierPayload decides how much of an archived carrier's template payload
// a create may keep. Import creates carrier rows at capWrite, but their payload
// is the carrier's edit role's to author (admin for Categories and Resource
// Categories, editor for Note Types), as on every other surface. Below that role
// the payload is cleared and the import warns; at it each field must pass the
// save path's validation, and one that does not is cleared with a warning.
//
// It runs before CreateTemplateCarrierWithRevision, which snapshots the carrier
// into revision #1: clearing afterwards would leave the payload in history.
func (s *applyState) gateCarrierPayload(carrierType, label string, carrier any, metadataIndexes *string, name string) error {
	if s.ctx.carriers == nil {
		return nil
	}
	snap := models.NewTemplateSnapshot(carrierType, carrier)
	if s.ctx.carriers.AuthorTemplateCarrier(carrierType) != nil {
		// Emptiness is judged on the raw values, not with TemplateSnapshotsEqual:
		// its canonical view resolves a SectionConfig that does not unmarshal, or
		// carries unknown keys, to the defaults, yet the raw column is what is
		// stored and what the edit page loads.
		carries := *metadataIndexes != ""
		for _, v := range snap {
			if v != "" && v != false {
				carries = true
			}
		}
		models.ApplyTemplateSnapshot(carrierType, carrier, models.TemplateSnapshot{})
		*metadataIndexes = ""
		if carries {
			s.result.Warnings = append(s.result.Warnings, fmt.Sprintf(
				"%s %q was created without its templates, schema or rules: your role may not author them", label, name))
		}
		return nil
	}
	if s.ctx.carriers.ValidateTemplateCarrier(carrierType, snap) == nil {
		return nil
	}
	// A field the save path refuses is cleared, not fatal. Archives carry such
	// fields legitimately (a MetaSchema saved before the validator tightened,
	// rules from an import that never validated, both exported verbatim), and
	// phase 2 is not one transaction: failing here left every carrier before
	// this one committed and nothing else imported.
	for _, f := range models.TemplateFields(carrierType) {
		v, _ := snap[f.Name].(string)
		if v == "" {
			continue
		}
		ferr := s.ctx.carriers.ValidateTemplateCarrier(carrierType, models.TemplateSnapshot{f.Name: v})
		if ferr == nil {
			continue
		}
		snap[f.Name] = ""
		s.result.Warnings = append(s.result.Warnings, fmt.Sprintf(
			"%s %q was created with its %s cleared: %v", label, name, f.Name, ferr))
	}
	models.ApplyTemplateSnapshot(carrierType, carrier, snap)
	if err := s.ctx.carriers.ValidateTemplateCarrier(carrierType, snap); err != nil {
		return fmt.Errorf("invalid %s %q: %w", label, name, err)
	}
	return nil
}

// clearInvalidMetadataIndexes clears an archived carrier's MetadataIndexes that
// the parser refuses, with a warning, as gateCarrierPayload does for every other
// field the save path refuses. It runs after the gate, so a role that may not
// author the field gets it stripped without a parse. Failing here would end
// phase 2 with the carriers before this one committed and nothing else
// imported (#183).
func (s *applyState) clearInvalidMetadataIndexes(entity, label string, metadataIndexes *string, name string) {
	if _, err := mrql.ParseMetadataIndexKeys(*metadataIndexes, entity); err != nil {
		*metadataIndexes = ""
		s.result.Warnings = append(s.result.Warnings, fmt.Sprintf(
			"%s %q was created with its MetadataIndexes cleared: %v", label, name, err))
	}
}

// applySchemaDefDecisions resolves categories, note types, resource categories,
// tags, and group relation types according to the user's mapping decisions.
// For each entry: "map" reuses an existing DB row, "create" inserts a new one.
// IDs are stored in s.idMap keyed by both DecisionKey and SourceExportID.
func (s *applyState) applySchemaDefDecisions() error {
	// --- Categories ---
	for _, entry := range s.plan.Mappings.Categories {
		action, ok := s.decisions.MappingActions[entry.DecisionKey]
		if ok && action.Action == "map" && action.DestinationID != nil {
			s.idMap[entry.DecisionKey] = *action.DestinationID
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = *action.DestinationID
			}
			continue
		}
		if ok && action.Action == "guid_rename" {
			if action.RenameTo == "" {
				return fmt.Errorf("guid_rename action for %s requires rename_to", entry.DecisionKey)
			}
			if err := s.ctx.db.Model(&models.Category{}).
				Where("id = ?", entry.GUIDMatchID).
				Update("name", action.RenameTo).Error; err != nil {
				return fmt.Errorf("guid_rename category %s: %w", entry.DecisionKey, err)
			}
			s.idMap[entry.DecisionKey] = entry.GUIDMatchID
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = entry.GUIDMatchID
			}
			continue
		}
		if ok && !action.Include {
			continue
		}
		// Create new category
		cat := models.Category{Name: entry.SourceKey}
		if entry.HasPayload {
			if def := findCategoryDef(s.collector.categoryDefs, entry.SourceExportID); def != nil {
				cat.Name = def.Name
				cat.Description = def.Description
				cat.CustomHeader = def.CustomHeader
				cat.CustomHeaderCSS = def.CustomHeaderCSS
				cat.CustomSidebar = def.CustomSidebar
				cat.CustomSidebarCSS = def.CustomSidebarCSS
				cat.CustomSummary = def.CustomSummary
				cat.CustomSummaryCSS = def.CustomSummaryCSS
				cat.CustomAvatar = def.CustomAvatar
				cat.CustomAvatarCSS = def.CustomAvatarCSS
				cat.CustomListHeader = def.CustomListHeader
				cat.CustomListHeaderCSS = def.CustomListHeaderCSS
				cat.CustomDetailFooter = def.CustomDetailFooter
				cat.CustomDetailFooterCSS = def.CustomDetailFooterCSS
				cat.CustomListFooter = def.CustomListFooter
				cat.CustomListFooterCSS = def.CustomListFooterCSS
				cat.CustomHoverCard = def.CustomHoverCard
				cat.CustomHoverCardCSS = def.CustomHoverCardCSS
				cat.CustomPanelSummary = def.CustomPanelSummary
				cat.CustomPanelSummaryCSS = def.CustomPanelSummaryCSS
				cat.CustomDetailBody = def.CustomDetailBody
				cat.CustomDetailBodyCSS = def.CustomDetailBodyCSS
				cat.CustomRelatedEntities = def.CustomRelatedEntities
				cat.CustomRelatedEntitiesCSS = def.CustomRelatedEntitiesCSS
				cat.CustomSidebarFooter = def.CustomSidebarFooter
				cat.CustomSidebarFooterCSS = def.CustomSidebarFooterCSS
				cat.CustomCardFooter = def.CustomCardFooter
				cat.CustomCardFooterCSS = def.CustomCardFooterCSS
				cat.CustomCalendarEntry = def.CustomCalendarEntry
				cat.CustomCalendarEntryCSS = def.CustomCalendarEntryCSS
				cat.CustomListEmpty = def.CustomListEmpty
				cat.CustomListEmptyCSS = def.CustomListEmptyCSS
				cat.CustomFormGuide = def.CustomFormGuide
				cat.CustomFormGuideCSS = def.CustomFormGuideCSS
				cat.CustomDetailTitle = def.CustomDetailTitle
				cat.CustomDetailTitleCSS = def.CustomDetailTitleCSS
				cat.CustomDetailDescription = def.CustomDetailDescription
				cat.CustomDetailDescriptionCSS = def.CustomDetailDescriptionCSS
				cat.CustomCardTitle = def.CustomCardTitle
				cat.CustomCardTitleCSS = def.CustomCardTitleCSS
				cat.CustomCardDescription = def.CustomCardDescription
				cat.CustomCardDescriptionCSS = def.CustomCardDescriptionCSS
				cat.CustomOwnEntities = def.CustomOwnEntities
				cat.CustomOwnEntitiesCSS = def.CustomOwnEntitiesCSS
				cat.CustomStatistics = def.CustomStatistics
				cat.CustomStatisticsCSS = def.CustomStatisticsCSS
				cat.CustomMRQLResult = def.CustomMRQLResult
				cat.CustomMRQLResultCSS = def.CustomMRQLResultCSS
				cat.CustomEntityPickerResult = def.CustomEntityPickerResult
				cat.CustomEntityPickerResultCSS = def.CustomEntityPickerResultCSS
				cat.CustomCSS = def.CustomCSS
				cat.MetaSchema = def.MetaSchema
				cat.MetadataIndexes = def.MetadataIndexes
				if def.GUID != "" {
					guid := def.GUID
					cat.GUID = &guid
				}
				if def.SectionConfig != nil {
					sc, _ := json.Marshal(def.SectionConfig)
					cat.SectionConfig = sc
				}
			}
		}
		// Idempotency: a row with this GUID or unique name may already exist
		// from a prior partial apply that was retried. Reuse it rather than
		// hitting the unique constraint. Name is the fallback for archives
		// that shipped no GUID (schema defs off at export).
		if id, found := s.findSchemaDefByGUID(&models.Category{}, cat.GUID); found {
			s.idMap[entry.DecisionKey] = id
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = id
			}
			continue
		}
		if id, found := s.findSchemaDefByName(&models.Category{}, cat.Name); found {
			s.idMap[entry.DecisionKey] = id
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = id
			}
			continue
		}
		if err := s.gateCarrierPayload(models.TemplateCarrierCategory, "category", &cat, &cat.MetadataIndexes, cat.Name); err != nil {
			return err
		}
		s.clearInvalidMetadataIndexes("group", "category", &cat.MetadataIndexes, cat.Name)
		if err := models.CreateTemplateCarrierWithRevision(s.ctx.db, models.TemplateCarrierCategory, &cat, models.RevisionKindImport); err != nil {
			return fmt.Errorf("create category %q: %w", cat.Name, err)
		}
		s.idMap[entry.DecisionKey] = cat.ID
		if entry.SourceExportID != "" {
			s.idMap[entry.SourceExportID] = cat.ID
		}
		s.result.CreatedCategories++
	}

	// --- Note Types ---
	for _, entry := range s.plan.Mappings.NoteTypes {
		action, ok := s.decisions.MappingActions[entry.DecisionKey]
		if ok && action.Action == "map" && action.DestinationID != nil {
			s.idMap[entry.DecisionKey] = *action.DestinationID
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = *action.DestinationID
			}
			continue
		}
		if ok && action.Action == "guid_rename" {
			if action.RenameTo == "" {
				return fmt.Errorf("guid_rename action for %s requires rename_to", entry.DecisionKey)
			}
			if err := s.ctx.db.Model(&models.NoteType{}).
				Where("id = ?", entry.GUIDMatchID).
				Update("name", action.RenameTo).Error; err != nil {
				return fmt.Errorf("guid_rename note type %s: %w", entry.DecisionKey, err)
			}
			s.idMap[entry.DecisionKey] = entry.GUIDMatchID
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = entry.GUIDMatchID
			}
			continue
		}
		if ok && !action.Include {
			continue
		}
		nt := models.NoteType{Name: entry.SourceKey}
		if entry.HasPayload {
			if def := findNoteTypeDef(s.collector.noteTypeDefs, entry.SourceExportID); def != nil {
				nt.Name = def.Name
				nt.Description = def.Description
				nt.CustomHeader = def.CustomHeader
				nt.CustomHeaderCSS = def.CustomHeaderCSS
				nt.CustomSidebar = def.CustomSidebar
				nt.CustomSidebarCSS = def.CustomSidebarCSS
				nt.CustomSummary = def.CustomSummary
				nt.CustomSummaryCSS = def.CustomSummaryCSS
				nt.CustomAvatar = def.CustomAvatar
				nt.CustomAvatarCSS = def.CustomAvatarCSS
				nt.CustomListHeader = def.CustomListHeader
				nt.CustomListHeaderCSS = def.CustomListHeaderCSS
				nt.CustomDetailFooter = def.CustomDetailFooter
				nt.CustomDetailFooterCSS = def.CustomDetailFooterCSS
				nt.CustomListFooter = def.CustomListFooter
				nt.CustomListFooterCSS = def.CustomListFooterCSS
				nt.CustomHoverCard = def.CustomHoverCard
				nt.CustomHoverCardCSS = def.CustomHoverCardCSS
				nt.CustomPanelSummary = def.CustomPanelSummary
				nt.CustomPanelSummaryCSS = def.CustomPanelSummaryCSS
				nt.CustomDetailBody = def.CustomDetailBody
				nt.CustomDetailBodyCSS = def.CustomDetailBodyCSS
				nt.CustomRelatedEntities = def.CustomRelatedEntities
				nt.CustomRelatedEntitiesCSS = def.CustomRelatedEntitiesCSS
				nt.CustomSidebarFooter = def.CustomSidebarFooter
				nt.CustomSidebarFooterCSS = def.CustomSidebarFooterCSS
				nt.CustomCardFooter = def.CustomCardFooter
				nt.CustomCardFooterCSS = def.CustomCardFooterCSS
				nt.CustomCalendarEntry = def.CustomCalendarEntry
				nt.CustomCalendarEntryCSS = def.CustomCalendarEntryCSS
				nt.CustomListEmpty = def.CustomListEmpty
				nt.CustomListEmptyCSS = def.CustomListEmptyCSS
				nt.CustomFormGuide = def.CustomFormGuide
				nt.CustomFormGuideCSS = def.CustomFormGuideCSS
				nt.CustomShareHeader = def.CustomShareHeader
				nt.CustomShareHeaderCSS = def.CustomShareHeaderCSS
				nt.CustomShareFooter = def.CustomShareFooter
				nt.CustomShareFooterCSS = def.CustomShareFooterCSS
				nt.CustomDetailTitle = def.CustomDetailTitle
				nt.CustomDetailTitleCSS = def.CustomDetailTitleCSS
				nt.CustomDetailDescription = def.CustomDetailDescription
				nt.CustomDetailDescriptionCSS = def.CustomDetailDescriptionCSS
				nt.CustomCardTitle = def.CustomCardTitle
				nt.CustomCardTitleCSS = def.CustomCardTitleCSS
				nt.CustomCardDescription = def.CustomCardDescription
				nt.CustomCardDescriptionCSS = def.CustomCardDescriptionCSS
				nt.ApplyTemplatesToShares = def.ApplyTemplatesToShares
				nt.CustomMRQLResult = def.CustomMRQLResult
				nt.CustomMRQLResultCSS = def.CustomMRQLResultCSS
				nt.CustomEntityPickerResult = def.CustomEntityPickerResult
				nt.CustomEntityPickerResultCSS = def.CustomEntityPickerResultCSS
				nt.CustomCSS = def.CustomCSS
				nt.MetaSchema = def.MetaSchema
				nt.MetadataIndexes = def.MetadataIndexes
				if def.GUID != "" {
					guid := def.GUID
					nt.GUID = &guid
				}
				if def.SectionConfig != nil {
					sc, _ := json.Marshal(def.SectionConfig)
					nt.SectionConfig = sc
				}
			}
		}
		// Idempotency: reuse an existing GUID-matched row on retry. We
		// intentionally do NOT fall back to a name lookup here — NoteType
		// name is not uniquely indexed, and the UI lets users insist on
		// "create" even when an existing row shares the name. Silently
		// reusing by name would override that choice. Retry-safety for
		// no-GUID NoteTypeDefs is handled at the gate in
		// evaluateRetrySafety instead (forces the user to re-upload).
		if id, found := s.findSchemaDefByGUID(&models.NoteType{}, nt.GUID); found {
			s.idMap[entry.DecisionKey] = id
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = id
			}
			continue
		}
		if err := s.gateCarrierPayload(models.TemplateCarrierNoteType, "note type", &nt, &nt.MetadataIndexes, nt.Name); err != nil {
			return err
		}
		s.clearInvalidMetadataIndexes("note", "note type", &nt.MetadataIndexes, nt.Name)
		if err := models.CreateTemplateCarrierWithRevision(s.ctx.db, models.TemplateCarrierNoteType, &nt, models.RevisionKindImport); err != nil {
			return fmt.Errorf("create note type %q: %w", nt.Name, err)
		}
		s.idMap[entry.DecisionKey] = nt.ID
		if entry.SourceExportID != "" {
			s.idMap[entry.SourceExportID] = nt.ID
		}
		s.result.CreatedNoteTypes++
	}

	// --- Resource Categories ---
	for _, entry := range s.plan.Mappings.ResourceCategories {
		action, ok := s.decisions.MappingActions[entry.DecisionKey]
		if ok && action.Action == "map" && action.DestinationID != nil {
			s.idMap[entry.DecisionKey] = *action.DestinationID
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = *action.DestinationID
			}
			continue
		}
		if ok && action.Action == "guid_rename" {
			if action.RenameTo == "" {
				return fmt.Errorf("guid_rename action for %s requires rename_to", entry.DecisionKey)
			}
			if err := s.ctx.db.Model(&models.ResourceCategory{}).
				Where("id = ?", entry.GUIDMatchID).
				Update("name", action.RenameTo).Error; err != nil {
				return fmt.Errorf("guid_rename resource category %s: %w", entry.DecisionKey, err)
			}
			s.idMap[entry.DecisionKey] = entry.GUIDMatchID
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = entry.GUIDMatchID
			}
			continue
		}
		if ok && !action.Include {
			continue
		}
		rc := models.ResourceCategory{Name: entry.SourceKey}
		if entry.HasPayload {
			if def := findResourceCategoryDef(s.collector.resourceCategoryDefs, entry.SourceExportID); def != nil {
				rc.Name = def.Name
				rc.Description = def.Description
				rc.CustomHeader = def.CustomHeader
				rc.CustomHeaderCSS = def.CustomHeaderCSS
				rc.CustomSidebar = def.CustomSidebar
				rc.CustomSidebarCSS = def.CustomSidebarCSS
				rc.CustomSummary = def.CustomSummary
				rc.CustomSummaryCSS = def.CustomSummaryCSS
				rc.CustomAvatar = def.CustomAvatar
				rc.CustomAvatarCSS = def.CustomAvatarCSS
				rc.CustomListHeader = def.CustomListHeader
				rc.CustomListHeaderCSS = def.CustomListHeaderCSS
				rc.CustomDetailFooter = def.CustomDetailFooter
				rc.CustomDetailFooterCSS = def.CustomDetailFooterCSS
				rc.CustomListFooter = def.CustomListFooter
				rc.CustomListFooterCSS = def.CustomListFooterCSS
				rc.CustomHoverCard = def.CustomHoverCard
				rc.CustomHoverCardCSS = def.CustomHoverCardCSS
				rc.CustomPanelSummary = def.CustomPanelSummary
				rc.CustomPanelSummaryCSS = def.CustomPanelSummaryCSS
				rc.CustomDetailBody = def.CustomDetailBody
				rc.CustomDetailBodyCSS = def.CustomDetailBodyCSS
				rc.CustomRelatedEntities = def.CustomRelatedEntities
				rc.CustomRelatedEntitiesCSS = def.CustomRelatedEntitiesCSS
				rc.CustomSidebarFooter = def.CustomSidebarFooter
				rc.CustomSidebarFooterCSS = def.CustomSidebarFooterCSS
				rc.CustomCardFooter = def.CustomCardFooter
				rc.CustomCardFooterCSS = def.CustomCardFooterCSS
				rc.CustomCalendarEntry = def.CustomCalendarEntry
				rc.CustomCalendarEntryCSS = def.CustomCalendarEntryCSS
				rc.CustomListEmpty = def.CustomListEmpty
				rc.CustomListEmptyCSS = def.CustomListEmptyCSS
				rc.CustomFormGuide = def.CustomFormGuide
				rc.CustomFormGuideCSS = def.CustomFormGuideCSS
				rc.CustomDetailTitle = def.CustomDetailTitle
				rc.CustomDetailTitleCSS = def.CustomDetailTitleCSS
				rc.CustomDetailDescription = def.CustomDetailDescription
				rc.CustomDetailDescriptionCSS = def.CustomDetailDescriptionCSS
				rc.CustomCardTitle = def.CustomCardTitle
				rc.CustomCardTitleCSS = def.CustomCardTitleCSS
				rc.CustomCardDescription = def.CustomCardDescription
				rc.CustomCardDescriptionCSS = def.CustomCardDescriptionCSS
				rc.CustomMRQLResult = def.CustomMRQLResult
				rc.CustomMRQLResultCSS = def.CustomMRQLResultCSS
				rc.CustomEntityPickerResult = def.CustomEntityPickerResult
				rc.CustomEntityPickerResultCSS = def.CustomEntityPickerResultCSS
				rc.CustomCSS = def.CustomCSS
				rc.MetaSchema = def.MetaSchema
				rc.MetadataIndexes = def.MetadataIndexes
				rc.AutoDetectRules = def.AutoDetectRules
				rc.CustomPreview = def.CustomPreview
				rc.CustomPreviewCSS = def.CustomPreviewCSS
				rc.CustomDetailPreview = def.CustomDetailPreview
				rc.CustomDetailPreviewCSS = def.CustomDetailPreviewCSS
				rc.CustomCardPreview = def.CustomCardPreview
				rc.CustomCardPreviewCSS = def.CustomCardPreviewCSS
				rc.CustomLightbox = def.CustomLightbox
				rc.CustomLightboxCSS = def.CustomLightboxCSS
				rc.CustomCell = def.CustomCell
				rc.CustomCellCSS = def.CustomCellCSS
				rc.CustomCellHeader = def.CustomCellHeader
				rc.CustomCellHeaderCSS = def.CustomCellHeaderCSS
				if def.GUID != "" {
					guid := def.GUID
					rc.GUID = &guid
				}
				if def.SectionConfig != nil {
					sc, _ := json.Marshal(def.SectionConfig)
					rc.SectionConfig = sc
				}
			}
		}
		// Idempotency: reuse an existing GUID- or name-matched row on retry.
		if id, found := s.findSchemaDefByGUID(&models.ResourceCategory{}, rc.GUID); found {
			s.idMap[entry.DecisionKey] = id
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = id
			}
			continue
		}
		if id, found := s.findSchemaDefByName(&models.ResourceCategory{}, rc.Name); found {
			s.idMap[entry.DecisionKey] = id
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = id
			}
			continue
		}
		if err := s.gateCarrierPayload(models.TemplateCarrierResourceCategory, "resource category", &rc, &rc.MetadataIndexes, rc.Name); err != nil {
			return err
		}
		s.clearInvalidMetadataIndexes("resource", "resource category", &rc.MetadataIndexes, rc.Name)
		if err := models.CreateTemplateCarrierWithRevision(s.ctx.db, models.TemplateCarrierResourceCategory, &rc, models.RevisionKindImport); err != nil {
			return fmt.Errorf("create resource category %q: %w", rc.Name, err)
		}
		s.idMap[entry.DecisionKey] = rc.ID
		if entry.SourceExportID != "" {
			s.idMap[entry.SourceExportID] = rc.ID
		}
		s.result.CreatedResourceCategories++
	}

	// --- Tags ---
	for _, entry := range s.plan.Mappings.Tags {
		action, ok := s.decisions.MappingActions[entry.DecisionKey]
		if ok && action.Action == "map" && action.DestinationID != nil {
			s.idMap[entry.DecisionKey] = *action.DestinationID
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = *action.DestinationID
			}
			continue
		}
		if ok && action.Action == "guid_rename" {
			if action.RenameTo == "" {
				return fmt.Errorf("guid_rename action for %s requires rename_to", entry.DecisionKey)
			}
			if err := s.ctx.db.Model(&models.Tag{}).
				Where("id = ?", entry.GUIDMatchID).
				Update("name", action.RenameTo).Error; err != nil {
				return fmt.Errorf("guid_rename tag %s: %w", entry.DecisionKey, err)
			}
			s.idMap[entry.DecisionKey] = entry.GUIDMatchID
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = entry.GUIDMatchID
			}
			continue
		}
		if ok && !action.Include {
			continue
		}
		tag := models.Tag{Name: entry.SourceKey}
		if entry.HasPayload {
			if def := findTagDef(s.collector.tagDefs, entry.SourceExportID); def != nil {
				tag.Name = def.Name
				tag.Description = def.Description
				if def.GUID != "" {
					guid := def.GUID
					tag.GUID = &guid
				}
				if def.Meta != nil {
					m, _ := json.Marshal(def.Meta)
					tag.Meta = m
				}
			}
		}
		// Idempotency: reuse an existing GUID- or name-matched row on retry.
		if id, found := s.findSchemaDefByGUID(&models.Tag{}, tag.GUID); found {
			s.idMap[entry.DecisionKey] = id
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = id
			}
			continue
		}
		if id, found := s.findSchemaDefByName(&models.Tag{}, tag.Name); found {
			s.idMap[entry.DecisionKey] = id
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = id
			}
			continue
		}
		if err := s.ctx.db.Create(&tag).Error; err != nil {
			return fmt.Errorf("create tag %q: %w", tag.Name, err)
		}
		s.idMap[entry.DecisionKey] = tag.ID
		if entry.SourceExportID != "" {
			s.idMap[entry.SourceExportID] = tag.ID
		}
		s.result.CreatedTags++
	}

	// --- Group Relation Types (first pass: create rows) ---
	// We track which entries were created so the second pass can wire BackRelationId.
	type grtCreated struct {
		entry MappingEntry
		id    uint
	}
	var createdGRTs []grtCreated

	for _, entry := range s.plan.Mappings.GroupRelationTypes {
		action, ok := s.decisions.MappingActions[entry.DecisionKey]
		if ok && action.Action == "map" && action.DestinationID != nil {
			s.idMap[entry.DecisionKey] = *action.DestinationID
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = *action.DestinationID
			}
			continue
		}
		if ok && action.Action == "guid_rename" {
			if action.RenameTo == "" {
				return fmt.Errorf("guid_rename action for %s requires rename_to", entry.DecisionKey)
			}
			if err := s.ctx.db.Model(&models.GroupRelationType{}).
				Where("id = ?", entry.GUIDMatchID).
				Update("name", action.RenameTo).Error; err != nil {
				return fmt.Errorf("guid_rename group relation type %s: %w", entry.DecisionKey, err)
			}
			s.idMap[entry.DecisionKey] = entry.GUIDMatchID
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = entry.GUIDMatchID
			}
			continue
		}
		if ok && !action.Include {
			continue
		}
		grt := models.GroupRelationType{Name: entry.SourceKey}
		if entry.HasPayload {
			if def := findGRTDef(s.collector.grtDefs, entry.SourceExportID); def != nil {
				grt.Name = def.Name
				grt.Description = def.Description
				if def.GUID != "" {
					guid := def.GUID
					grt.GUID = &guid
				}
				// Resolve FromCategoryId via already-mapped categories
				if def.FromCategoryName != "" {
					fromKey := DecisionKeyFor("category", MappingEntry{SourceKey: def.FromCategoryName})
					if catID, ok := s.idMap[fromKey]; ok {
						grt.FromCategoryId = &catID
					} else if def.FromCategoryRef != "" {
						if catID, ok := s.idMap[def.FromCategoryRef]; ok {
							grt.FromCategoryId = &catID
						}
					}
				}
				// Resolve ToCategoryId via already-mapped categories
				if def.ToCategoryName != "" {
					toKey := DecisionKeyFor("category", MappingEntry{SourceKey: def.ToCategoryName})
					if catID, ok := s.idMap[toKey]; ok {
						grt.ToCategoryId = &catID
					} else if def.ToCategoryRef != "" {
						if catID, ok := s.idMap[def.ToCategoryRef]; ok {
							grt.ToCategoryId = &catID
						}
					}
				}
			}
		}
		// Idempotency: reuse an existing GUID- or composite-key matched
		// row on retry. GRT's unique constraint is composite
		// (name + from_category_id + to_category_id), so name alone is
		// insufficient.
		if id, found := s.findSchemaDefByGUID(&models.GroupRelationType{}, grt.GUID); found {
			s.idMap[entry.DecisionKey] = id
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = id
			}
			continue
		}
		if id, found := s.findGRTByCompositeKey(&grt); found {
			s.idMap[entry.DecisionKey] = id
			if entry.SourceExportID != "" {
				s.idMap[entry.SourceExportID] = id
			}
			continue
		}
		if err := s.ctx.db.Create(&grt).Error; err != nil {
			return fmt.Errorf("create GRT %q: %w", grt.Name, err)
		}
		s.idMap[entry.DecisionKey] = grt.ID
		if entry.SourceExportID != "" {
			s.idMap[entry.SourceExportID] = grt.ID
		}
		createdGRTs = append(createdGRTs, grtCreated{entry: entry, id: grt.ID})
		s.result.CreatedGRTs++
	}

	// --- Group Relation Types (second pass: wire BackRelationId) ---
	for _, cg := range createdGRTs {
		def := findGRTDef(s.collector.grtDefs, cg.entry.SourceExportID)
		if def == nil || def.BackRelationRef == "" {
			continue
		}
		backID, ok := s.idMap[def.BackRelationRef]
		if !ok {
			continue
		}
		if err := s.ctx.db.Model(&models.GroupRelationType{}).Where("id = ?", cg.id).
			Update("back_relation_id", backID).Error; err != nil {
			return fmt.Errorf("wire GRT back-relation %d -> %d: %w", cg.id, backID, err)
		}
	}

	return nil
}

// applySeries resolves series references: reuse existing or create new.
func (s *applyState) applySeries() error {
	for _, sm := range s.plan.SeriesInfo {
		if sm.Action == "reuse_existing" && sm.DestID != nil {
			s.idMap[sm.ExportID] = *sm.DestID
			s.result.ReusedSeries++
			s.result.Warnings = append(s.result.Warnings,
				fmt.Sprintf("reused existing series %q (slug=%s, id=%d)", sm.Name, sm.Slug, *sm.DestID))
			continue
		}
		// Create new series
		sp := s.collector.series[sm.ExportID]
		series := models.Series{
			Name: sm.Name,
			Slug: sm.Slug,
		}
		if sp != nil {
			series.Name = sp.Name
			series.Slug = sp.Slug
			if sp.Meta != nil {
				m, _ := json.Marshal(sp.Meta)
				series.Meta = m
			}
		}
		// Idempotency: a row with this slug may already exist from a
		// prior partial apply that was retried. Reuse its ID rather
		// than hitting the unique slug constraint.
		var existing models.Series
		if err := s.ctx.db.Where("slug = ?", series.Slug).First(&existing).Error; err == nil {
			s.idMap[sm.ExportID] = existing.ID
			continue
		}
		if err := s.ctx.db.Create(&series).Error; err != nil {
			return fmt.Errorf("create series %q: %w", series.Name, err)
		}
		s.idMap[sm.ExportID] = series.ID
		s.result.CreatedSeries++
	}
	return nil
}

// applyGroups creates groups in topological order (depth-first walk of the
// item tree) so that parent groups are always created before their children.
func (s *applyState) applyGroups() error {
	var walk func(items []ImportPlanItem) error
	walk = func(items []ImportPlanItem) error {
		for _, item := range items {
			if item.Kind != "group" {
				continue
			}
			if s.isExcluded(item.ExportID) {
				continue
			}

			gp, ok := s.collector.groups[item.ExportID]
			if !ok {
				s.result.Warnings = append(s.result.Warnings,
					fmt.Sprintf("group %s referenced in plan but not found in archive", item.ExportID))
				continue
			}

			// Shell group handling: check ShellGroupActions
			if gp.Shell && s.decisions.ShellGroupActions != nil {
				if action, ok := s.decisions.ShellGroupActions[item.ExportID]; ok {
					if action.Action == "map_to_existing" && action.DestinationID != nil {
						// This is where a caller-chosen group id enters idMap, and
						// idMap is what every later edge construction reads. Guarding
						// only the edge sites would leave the id itself unchecked and
						// each new consumer to remember; guarding here confines it
						// once. ValidateForApply null-checks DestinationID and nothing
						// else, and the GUID-collision sibling below reads through the
						// scoped handle — this path did no read at all.
						if !s.ctx.scope.VisibleGroupIDs([]uint{*action.DestinationID})[*action.DestinationID] {
							s.result.Warnings = append(s.result.Warnings,
								fmt.Sprintf("shell group %s: destination is outside your scope, skipping", item.ExportID))
							continue
						}
						s.idMap[item.ExportID] = *action.DestinationID
						s.result.MappedShellGroups++
						if err := walk(item.Children); err != nil {
							return err
						}
						continue
					}
				}
			}

			// GUID collision handling
			if gp.GUID != "" {
				var existing models.Group
				if err := s.ctx.db.Where("guid = ?", gp.GUID).First(&existing).Error; err == nil {
					s.idMap[item.ExportID] = existing.ID

					switch s.decisions.GUIDCollisionPolicy {
					case "skip":
						s.skippedM2M[item.ExportID] = true
						s.result.SkippedByPolicyGroups++
						if err := walk(item.Children); err != nil {
							return err
						}
						continue
					case "merge":
						if err := s.mergeGroup(&existing, gp); err != nil {
							return fmt.Errorf("merge group %q: %w", gp.Name, err)
						}
						s.result.MergedGroups++
					case "replace":
						if err := s.replaceGroup(&existing, gp); err != nil {
							return fmt.Errorf("replace group %q: %w", gp.Name, err)
						}
						// Replace is a mutation-heavy variant of merge; count it
						// under MergedGroups so the UI surfaces "existing rows
						// touched" rather than showing "0 created" alone.
						s.result.MergedGroups++
					}

					if err := walk(item.Children); err != nil {
						return err
					}
					continue
				}
			}

			g := models.Group{
				Name:        gp.Name,
				Description: gp.Description,
			}
			if gp.GUID != "" {
				guid := gp.GUID
				g.GUID = &guid
			}

			// Meta
			if gp.Meta != nil {
				m, _ := json.Marshal(gp.Meta)
				g.Meta = m
			}

			// URL
			if gp.URL != "" {
				parsed, err := url.Parse(gp.URL)
				if err == nil {
					u := types.URL(*parsed)
					g.URL = &u
				}
			}

			// Owner: resolve from OwnerRef (parent in the archive), fall back
			// to decisions.ParentGroupID for root groups.
			if gp.OwnerRef != "" {
				if ownerID, ok := s.idMap[gp.OwnerRef]; ok {
					g.OwnerId = &ownerID
				}
			} else if s.decisions.ParentGroupID != nil {
				g.OwnerId = s.decisions.ParentGroupID
			}

			// Category: try CategoryRef first, then CategoryName lookup
			if gp.CategoryRef != "" {
				if catID, ok := s.idMap[gp.CategoryRef]; ok {
					g.CategoryId = &catID
				}
			}
			if g.CategoryId == nil && gp.CategoryName != "" {
				catKey := DecisionKeyFor("category", MappingEntry{SourceKey: gp.CategoryName})
				if catID, ok := s.idMap[catKey]; ok {
					g.CategoryId = &catID
				}
			}

			if err := s.ctx.db.Transaction(func(tx *gorm.DB) error {
				if g.CategoryId != nil && *g.CategoryId != 0 {
					lockedCats, err := lockGroupioCarriersForShareTx(tx, models.TemplateCarrierCategory, []uint{*g.CategoryId})
					if err != nil {
						return err
					}
					if cat, ok := lockedCats[*g.CategoryId]; ok {
						if err := validateGroupioMeta(s.concreteCache, cat, models.TemplateCarrierCategory, models.SchemaEntityGroup, 0, g.Meta); err != nil {
							return err
						}
					}
				}
				return tx.Create(&g).Error
			}); err != nil {
				return fmt.Errorf("create group %q: %w", g.Name, err)
			}
			s.idMap[item.ExportID] = g.ID
			s.result.CreatedGroupIDs = append(s.result.CreatedGroupIDs, g.ID)
			s.result.CreatedGroups++
			if gp.Shell {
				s.result.CreatedShellGroups++
			}

			// Recurse into children
			if err := walk(item.Children); err != nil {
				return err
			}
		}
		return nil
	}

	return walk(s.plan.Items)
}

// pendingBlobCopy describes a blob copy that must run AFTER the surrounding
// transaction commits, so a rolled-back tx never leaves a partially written
// or truncated file behind. The destination is resolved through the
// resource's storage backend (alt-fs aware), not bare ctx.fs.
type pendingBlobCopy struct {
	src             string
	dst             string
	storageLocation *string
	resourceName    string
}

// batchAccumulator buffers result additions within a batch transaction. Only
// merged into the main ImportApplyResult after a successful tx.Commit(), so a
// rolled-back batch never leaks uncommitted IDs into the persisted cleanup payload.
type batchAccumulator struct {
	createdResources         int
	createdResourceIDs       []uint
	mergedResources          int
	mergedResourceIDs        []uint
	createdVersions          int
	createdPreviews          int
	createdNotes             int
	createdNoteIDs           []uint
	mergedNotes              int
	mergedNoteIDs            []uint
	strippedNoteIDs          []uint
	pendingBlobCopies        []pendingBlobCopy
	consumedPreviewIDs       []string
	skippedByPolicyResources int
	skippedByPolicyNotes     int
	skippedByHash            int
	skippedMissingBytes      int
	warnings                 []string
}

func (b *batchAccumulator) mergeInto(r *ImportApplyResult) {
	r.CreatedResources += b.createdResources
	r.CreatedResourceIDs = append(r.CreatedResourceIDs, b.createdResourceIDs...)
	r.MergedResources += b.mergedResources
	r.CreatedVersions += b.createdVersions
	r.CreatedPreviews += b.createdPreviews
	r.CreatedNotes += b.createdNotes
	r.CreatedNoteIDs = append(r.CreatedNoteIDs, b.createdNoteIDs...)
	r.MergedNotes += b.mergedNotes
	r.SkippedByPolicyResources += b.skippedByPolicyResources
	r.SkippedByPolicyNotes += b.skippedByPolicyNotes
	r.SkippedByHash += b.skippedByHash
	r.SkippedMissingBytes += b.skippedMissingBytes
	r.Warnings = append(r.Warnings, b.warnings...)
}

// performPendingBlobCopies runs the deferred blob copies for a successfully
// committed batch. The DB rows are already committed by the time we get here,
// so any failure leaves DB and disk out of sync. Returning an error makes the
// import fail loudly, signalling the user to re-run (the GUID-replace path is
// idempotent). copyBlob itself writes via temp+rename so a mid-write failure
// never corrupts the live file.
func (s *applyState) performPendingBlobCopies(copies []pendingBlobCopy) error {
	for _, c := range copies {
		if err := s.copyBlob(c); err != nil {
			return fmt.Errorf("post-commit blob copy for resource %q failed (DB metadata already updated; fix the storage backend and re-apply the import — the GUID-replace path is idempotent and will finish the blob copy): %w", c.resourceName, err)
		}
	}
	return nil
}

// importTempBlobSuffix is appended to the destination path while staging a
// replacement blob. The final `Rename` is atomic on POSIX filesystems and on
// Afero's MemMapFs, so the live file is never observed mid-write.
const importTempBlobSuffix = ".mrimport.tmp"

// copyBlob stages the new blob bytes on the resource's actual storage
// backend (alt-fs aware) and atomically renames them into place. Any failure
// — including a missing alt fs, a disk-full mid-write, or a failed Close —
// leaves the live file untouched.
func (s *applyState) copyBlob(c pendingBlobCopy) error {
	dstFs, err := s.ctx.GetFsForStorageLocation(c.storageLocation)
	if err != nil {
		return fmt.Errorf("resolve storage backend: %w", err)
	}

	srcFile, err := s.ctx.fs.Open(c.src)
	if err != nil {
		return fmt.Errorf("open replacement blob: %w", err)
	}
	defer srcFile.Close()

	tmpPath := c.dst + importTempBlobSuffix
	dstFile, err := dstFs.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("create staging blob %q: %w", tmpPath, err)
	}

	if _, copyErr := io.Copy(dstFile, srcFile); copyErr != nil {
		dstFile.Close()
		_ = dstFs.Remove(tmpPath)
		return fmt.Errorf("write staging blob: %w", copyErr)
	}
	if closeErr := dstFile.Close(); closeErr != nil {
		_ = dstFs.Remove(tmpPath)
		return fmt.Errorf("close staging blob: %w", closeErr)
	}

	if err := dstFs.Rename(tmpPath, c.dst); err != nil {
		_ = dstFs.Remove(tmpPath)
		return fmt.Errorf("rename staging blob %q -> %q: %w", tmpPath, c.dst, err)
	}
	return nil
}

// resEntry pairs an export ID with its resource payload for ordered iteration.
type resEntry struct {
	exportID string
	payload  *archive.ResourcePayload
}

// applyResources creates resource rows in batches of applyBatchSize. Each batch
// runs inside a single DB transaction covering the resource row, version rows,
// CurrentVersionID wiring, and preview rows.
func (s *applyState) applyResources() error {
	// Build ordered list, excluding resources whose owner was excluded or unmapped.
	var entries []resEntry
	for exportID, rp := range s.collector.resources {
		if s.isExcluded(exportID) {
			continue
		}
		// Owner must be resolvable (mapped or absent). If OwnerRef is set but
		// not in idMap, the owner group was excluded — skip this resource.
		if rp.OwnerRef != "" {
			if _, ok := s.idMap[rp.OwnerRef]; !ok {
				continue
			}
		}
		entries = append(entries, resEntry{exportID: exportID, payload: rp})
	}

	for batchStart := 0; batchStart < len(entries); batchStart += applyBatchSize {
		if err := s.cancelCtx.Err(); err != nil {
			return err
		}

		batchEnd := batchStart + applyBatchSize
		if batchEnd > len(entries) {
			batchEnd = len(entries)
		}
		batch := entries[batchStart:batchEnd]
		batchNum := batchStart/applyBatchSize + 1

		// Buffer per-batch result additions so a rolled-back batch doesn't
		// leak uncommitted IDs or merged counts into the persisted cleanup payload.
		var batchResult *batchAccumulator
		const maxBatchRetries = 3
		var batchErr error
		for attempt := 0; attempt < maxBatchRetries; attempt++ {
			batchResult = &batchAccumulator{}
			tx := s.ctx.db.Begin()

			// Step 2: Pre-lock all candidate ResourceCategories FOR SHARE ascending
			// before locking or mutating any Resource rows in this batch.
			candidateRCIDs := make([]uint, 0, len(batch)+1)
			candidateRCIDs = append(candidateRCIDs, 1)
			var guids []string
			for _, entry := range batch {
				if id := s.resolveResourceCategoryID(entry.payload); id != 0 {
					candidateRCIDs = append(candidateRCIDs, id)
				}
				if entry.payload.GUID != "" {
					guids = append(guids, entry.payload.GUID)
				}
			}
			if len(guids) > 0 {
				var existingRCIDs []uint
				if qErr := tx.Model(&models.Resource{}).Where("guid IN ?", guids).Distinct().Pluck("resource_category_id", &existingRCIDs).Error; qErr != nil {
					tx.Rollback()
					return fmt.Errorf("batch %d, pre-read categories: %w", batchNum, qErr)
				}
				candidateRCIDs = append(candidateRCIDs, existingRCIDs...)
			}
			lockedCats, lockErr := lockGroupioCarriersForShareTx(tx, models.TemplateCarrierResourceCategory, candidateRCIDs)
			if lockErr != nil {
				tx.Rollback()
				return fmt.Errorf("batch %d, lock resource categories: %w", batchNum, lockErr)
			}

			batchErr = nil
			for _, entry := range batch {
				if err := s.applyOneResource(tx, entry.exportID, entry.payload, batchResult, lockedCats); err != nil {
					tx.Rollback()
					if errors.Is(err, errGroupioLockDrift) {
						batchErr = errGroupioLockDrift
						break
					}
					return fmt.Errorf("batch %d, resource %s: %w", batchNum, entry.exportID, err)
				}
			}
			if errors.Is(batchErr, errGroupioLockDrift) {
				continue
			}
			if err := clearGroupioEntityConflictsTx(tx, models.SchemaEntityResource, batchResult.mergedResourceIDs); err != nil {
				tx.Rollback()
				return fmt.Errorf("batch %d, clear conflicts: %w", batchNum, err)
			}
			if err := tx.Commit().Error; err != nil {
				return fmt.Errorf("commit batch %d: %w", batchNum, err)
			}
			break
		}
		if batchErr != nil {
			return fmt.Errorf("batch %d: %w", batchNum, batchErr)
		}

		// Merge only after successful commit, and free preview bytes only once
		// the batch is durable (never before commit, so drift retries keep them).
		batchResult.mergeInto(s.result)
		for _, previewID := range batchResult.consumedPreviewIDs {
			delete(s.previewData, previewID)
		}

		// Now that the tx is durable, run any deferred blob copies. Any
		// failure here leaves DB and on-disk state out of sync — fail the
		// import so the user is signalled to retry (the GUID-replace path
		// is idempotent).
		if err := s.performPendingBlobCopies(batchResult.pendingBlobCopies); err != nil {
			return fmt.Errorf("batch %d: %w", batchNum, err)
		}

		s.sink.SetPhaseProgress(int64(batchEnd), int64(len(entries)))
	}
	return nil
}

// dropNonRasterPreviews removes every preview entry that is not a raster image
// from rp, with a warning each, and canonicalises the type of the rest. It
// never touches previewData: that map is archive-wide and entries of different
// resources may share a preview_export_id, so freeing the bytes of a dropped
// entry could silently starve an accepted reference processed later. The
// dropped entry leaves rp.Previews, so its bytes are never persisted, and the
// map is released when the import ends.
func (s *applyState) dropNonRasterPreviews(exportID string, rp *archive.ResourcePayload) {
	previews := rp.Previews[:0]
	for _, pp := range rp.Previews {
		if !models.IsRasterImageContentType(pp.ContentType) {
			s.result.Warnings = append(s.result.Warnings, fmt.Sprintf("resource %s (%s): preview %dx%d with content type %q dropped: not a raster image", exportID, rp.Name, pp.Width, pp.Height, pp.ContentType))
			continue
		}
		// Store only the canonical allow-listed type, never the raw header.
		pp.ContentType = models.BaseContentType(pp.ContentType)
		previews = append(previews, pp)
	}
	rp.Previews = previews
}

// applyOneResource creates a single resource row plus its versions, wires
// CurrentVersionID, and creates preview rows — all within the caller's tx.
func (s *applyState) applyOneResource(tx *gorm.DB, exportID string, rp *archive.ResourcePayload, batch *batchAccumulator, lockedCats map[uint]groupioCarrierSchema) error {
	// Content types come from the archive manifest and end up in rendered
	// pages; never store one that is not a plain media type. These mutations
	// are idempotent in-place on rp, so a lock-drift retry emits no duplicate warnings.
	if ct, ok := sanitizeImportedContentType(rp.ContentType); !ok {
		s.result.Warnings = append(s.result.Warnings, fmt.Sprintf("resource %s (%s): unsafe content type replaced with %s", exportID, rp.Name, ct))
		rp.ContentType = ct
	}
	for i := range rp.Versions {
		if ct, ok := sanitizeImportedContentType(rp.Versions[i].ContentType); !ok {
			s.result.Warnings = append(s.result.Warnings, fmt.Sprintf("resource %s (%s): unsafe content type on version %d replaced with %s", exportID, rp.Name, rp.Versions[i].VersionNumber, ct))
			rp.Versions[i].ContentType = ct
		}
	}
	// A preview is served inline as its stored content type, so only a raster
	// image may be imported (issue #152). The app itself only writes JPEG.
	s.dropNonRasterPreviews(exportID, rp)
	// (a0) GUID collision takes precedence over hash collision
	if rp.GUID != "" {
		q := tx.Where("guid = ?", rp.GUID)
		if tx.Dialector.Name() == "postgres" && s.decisions.GUIDCollisionPolicy != "skip" {
			q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
		}
		var existing models.Resource
		if err := q.First(&existing).Error; err == nil {
			s.idMap[exportID] = existing.ID

			switch s.decisions.GUIDCollisionPolicy {
			case "skip":
				s.skippedM2M[exportID] = true
				batch.skippedByPolicyResources++
				return nil
			case "merge":
				if err := s.mergeResource(tx, &existing, rp, batch, lockedCats); err != nil {
					return err
				}
				batch.mergedResources++
				batch.mergedResourceIDs = append(batch.mergedResourceIDs, existing.ID)
				return nil
			case "replace":
				if err := s.replaceResource(tx, &existing, rp, batch, lockedCats); err != nil {
					return err
				}
				batch.mergedResources++
				batch.mergedResourceIDs = append(batch.mergedResourceIDs, existing.ID)
				return nil
			default:
				if err := s.mergeResource(tx, &existing, rp, batch, lockedCats); err != nil {
					return err
				}
				batch.mergedResources++
				batch.mergedResourceIDs = append(batch.mergedResourceIDs, existing.ID)
				return nil
			}
		}
	}

	// (a) Skip-on-hash collision
	if rp.Hash != "" {
		var existing models.Resource
		if err := tx.Where("hash = ?", rp.Hash).First(&existing).Error; err == nil {
			if s.decisions.ResourceCollisionPolicy == "skip" {
				s.idMap[exportID] = existing.ID
				s.skippedM2M[exportID] = true
				// Do NOT mark as created — skipped resources get no previews/versions
				batch.skippedByHash++
				return nil
			}
		}
	}

	// (a') Manifest-only missing bytes
	if rp.BlobMissing || (rp.BlobRef == "" && rp.Hash != "") {
		// Check if hash exists on destination
		var existing models.Resource
		if err := tx.Where("hash = ?", rp.Hash).First(&existing).Error; err == nil {
			// Reuse existing
			s.idMap[exportID] = existing.ID
			s.skippedM2M[exportID] = true
			batch.skippedByHash++
			return nil
		}
		// No existing resource with this hash — skip with warning
		batch.skippedMissingBytes++
		batch.warnings = append(batch.warnings,
			fmt.Sprintf("resource %s (%s): blob missing and no existing resource with hash %s", exportID, rp.Name, rp.Hash))
		return nil
	}

	// (b) Blob location
	loc := s.blobPaths[rp.Hash]
	if loc == "" {
		var err error
		if loc, err = importBlobLocation(rp.Hash, rp.ContentType); err != nil {
			return fmt.Errorf("resource %s: %w", exportID, err)
		}
	}

	// (c) Create resource row
	r := models.Resource{
		Name:             rp.Name,
		OriginalName:     rp.OriginalName,
		OriginalLocation: rp.OriginalLocation,
		Hash:             rp.Hash,
		HashType:         rp.HashType,
		Location:         loc,
		Description:      rp.Description,
		Width:            rp.Width,
		Height:           rp.Height,
		FileSize:         rp.FileSize,
		Category:         rp.Category,
		ContentType:      rp.ContentType,
		ContentCategory:  rp.ContentCategory,
		CreatedAt:        rp.CreatedAt,
		UpdatedAt:        rp.UpdatedAt,
	}
	// BH-023: restore alt-fs binding; empty string means default filesystem.
	if rp.StorageLocation != "" {
		sl := rp.StorageLocation
		r.StorageLocation = &sl
	}
	if rp.GUID != "" {
		guid := rp.GUID
		r.GUID = &guid
	}

	// Resolve OwnerRef
	if rp.OwnerRef != "" {
		if ownerID, ok := s.idMap[rp.OwnerRef]; ok {
			r.OwnerId = &ownerID
		}
	}

	// Resolve ResourceCategory
	r.ResourceCategoryId = s.resolveResourceCategoryID(rp)

	// Resolve SeriesRef
	if rp.SeriesRef != "" {
		if seriesID, ok := s.idMap[rp.SeriesRef]; ok {
			r.SeriesID = &seriesID
		}
	}

	// Marshal Meta
	if rp.Meta != nil {
		m, err := json.Marshal(rp.Meta)
		if err != nil {
			return fmt.Errorf("marshal meta: %w", err)
		}
		r.Meta = types.JSON(m)
	}

	// Marshal OwnMeta
	if rp.OwnMeta != nil {
		m, err := json.Marshal(rp.OwnMeta)
		if err != nil {
			return fmt.Errorf("marshal own_meta: %w", err)
		}
		r.OwnMeta = types.JSON(m)
	}

	if r.ResourceCategoryId != 0 {
		if cat, ok := lockedCats[r.ResourceCategoryId]; ok {
			if err := validateGroupioMeta(s.concreteCache, cat, models.TemplateCarrierResourceCategory, models.SchemaEntityResource, 0, r.Meta); err != nil {
				return err
			}
		}
	}

	if err := tx.Create(&r).Error; err != nil {
		return fmt.Errorf("create resource: %w", err)
	}

	s.idMap[exportID] = r.ID
	s.createdResourceIDs[exportID] = true
	batch.createdResources++
	batch.createdResourceIDs = append(batch.createdResourceIDs, r.ID)

	// (d) Resource versions
	for _, vp := range rp.Versions {
		vLoc := s.blobPaths[vp.Hash]
		if vLoc == "" {
			var err error
			if vLoc, err = importBlobLocation(vp.Hash, vp.ContentType); err != nil {
				return fmt.Errorf("version %s: %w", vp.VersionExportID, err)
			}
		}

		ver := models.ResourceVersion{
			ResourceID:    r.ID,
			VersionNumber: vp.VersionNumber,
			Hash:          vp.Hash,
			HashType:      vp.HashType,
			FileSize:      vp.FileSize,
			ContentType:   vp.ContentType,
			Width:         vp.Width,
			Height:        vp.Height,
			Location:      vLoc,
			Comment:       vp.Comment,
			CreatedAt:     vp.CreatedAt,
		}
		if err := tx.Create(&ver).Error; err != nil {
			return fmt.Errorf("create version %s: %w", vp.VersionExportID, err)
		}
		s.idMap[vp.VersionExportID] = ver.ID
		batch.createdVersions++
	}

	// (e) Wire CurrentVersionID
	if rp.CurrentVersionRef != "" {
		if cvID, ok := s.idMap[rp.CurrentVersionRef]; ok {
			if err := tx.Model(&r).Update("current_version_id", cvID).Error; err != nil {
				return fmt.Errorf("wire current_version_id: %w", err)
			}
		}
	}

	// (f) Previews
	for _, pp := range rp.Previews {
		data, ok := s.previewData[pp.PreviewExportID]
		if !ok || len(data) == 0 {
			continue
		}
		preview := models.Preview{
			ResourceId:  &r.ID,
			Data:        data,
			Width:       pp.Width,
			Height:      pp.Height,
			ContentType: pp.ContentType,
		}
		if err := tx.Create(&preview).Error; err != nil {
			return fmt.Errorf("create preview %s: %w", pp.PreviewExportID, err)
		}
		// Defer freeing previewData until after batch commit so lock-drift retries keep the bytes.
		batch.consumedPreviewIDs = append(batch.consumedPreviewIDs, pp.PreviewExportID)
		batch.createdPreviews++
	}

	return nil
}

// resolveResourceCategoryID resolves the resource category for a resource payload.
// Tries ResourceCategoryRef -> idMap, then ResourceCategoryName -> DecisionKeyFor -> idMap,
// fallback to 1.
func (s *applyState) resolveResourceCategoryID(rp *archive.ResourcePayload) uint {
	// Try ref first
	if rp.ResourceCategoryRef != "" {
		if id, ok := s.idMap[rp.ResourceCategoryRef]; ok {
			return id
		}
	}
	// Try name via decision key
	if rp.ResourceCategoryName != "" {
		key := DecisionKeyFor("resource_category", MappingEntry{SourceKey: rp.ResourceCategoryName})
		if id, ok := s.idMap[key]; ok {
			return id
		}
	}
	return 1
}

// mergeResource updates an existing resource's non-blob scalar fields (incoming wins),
// deep-merges meta/ownMeta, resolves owner and resource category, and unions M2M tags.
// Blob-derived metadata (ContentType, Width, Height, FileSize, ContentCategory) and
// blob-coupled fields (Hash, Location, blob bytes, versions, previews) are NOT updated —
// they stay in sync with the existing blob.
func (s *applyState) mergeResource(tx *gorm.DB, existing *models.Resource, rp *archive.ResourcePayload, batch *batchAccumulator, lockedCats map[uint]groupioCarrierSchema) error {
	// Non-blob scalars: incoming wins
	updates := map[string]any{
		"name":              rp.Name,
		"original_name":     rp.OriginalName,
		"original_location": rp.OriginalLocation,
		"description":       rp.Description,
		"category":          rp.Category,
		"updated_at":        time.Now(),
	}

	// ResourceCategory
	targetRCID := existing.ResourceCategoryId
	if rp.ResourceCategoryRef != "" {
		if rcID, ok := s.idMap[rp.ResourceCategoryRef]; ok {
			updates["resource_category_id"] = rcID
			targetRCID = rcID
		}
	} else if rp.ResourceCategoryName != "" {
		rcKey := DecisionKeyFor("resource_category", MappingEntry{SourceKey: rp.ResourceCategoryName})
		if rcID, ok := s.idMap[rcKey]; ok {
			updates["resource_category_id"] = rcID
			targetRCID = rcID
		}
	}

	// Owner
	if rp.OwnerRef != "" {
		if ownerID, ok := s.idMap[rp.OwnerRef]; ok {
			updates["owner_id"] = ownerID
		}
	}

	// OwnMeta: deep merge
	if rp.OwnMeta != nil {
		existingOwnMeta := jsonToMap(existing.OwnMeta)
		merged := types.DeepMergeJSON(existingOwnMeta, rp.OwnMeta)
		m, _ := json.Marshal(merged)
		updates["own_meta"] = types.JSON(m)
	}

	// Meta: deep merge (computed from locked existing row)
	finalMeta := []byte(existing.Meta)
	if rp.Meta != nil {
		existingMeta := jsonToMap(existing.Meta)
		merged := types.DeepMergeJSON(existingMeta, rp.Meta)
		m, _ := json.Marshal(merged)
		updates["meta"] = types.JSON(m)
		finalMeta = m
	}

	if targetRCID != 0 {
		cat, ok := lockedCats[targetRCID]
		if !ok {
			return errGroupioLockDrift
		}
		if err := validateGroupioMeta(s.concreteCache, cat, models.TemplateCarrierResourceCategory, models.SchemaEntityResource, existing.ID, finalMeta); err != nil {
			return err
		}
	}

	// Blob-derived metadata (ContentType, Width, Height, FileSize, ContentCategory):
	// NOT updated — stays in sync with kept blob.

	// Blob-coupled fields (Hash, Location, etc.): NOT updated.
	if rp.Hash != "" && rp.Hash != existing.Hash {
		batch.warnings = append(batch.warnings,
			fmt.Sprintf("Resource %q: GUID merge kept existing blob (hash %s), incoming has different hash %s", rp.Name, existing.Hash, rp.Hash))
	}

	if err := tx.Model(existing).Updates(updates).Error; err != nil {
		return err
	}

	// M2M: union tags
	for _, tr := range rp.Tags {
		tagID := s.resolveTagID(tr)
		if tagID == 0 {
			continue
		}
		tx.Exec(
			"INSERT INTO resource_tags (resource_id, tag_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM resource_tags WHERE resource_id = ? AND tag_id = ?)",
			existing.ID, tagID, existing.ID, tagID,
		)
	}

	return nil
}

// replaceResource overwrites an existing resource's non-blob scalar fields and meta.
// When the archive contains a blob for this resource, blob-derived metadata and
// blob-coupled fields (Hash, Location, blob bytes, versions, previews) are also replaced.
// When no blob is present in the archive, those fields are kept and a warning is emitted.
// Tags are cleared and reset to the incoming set.
func (s *applyState) replaceResource(tx *gorm.DB, existing *models.Resource, rp *archive.ResourcePayload, batch *batchAccumulator, lockedCats map[uint]groupioCarrierSchema) error {
	hasBlobInArchive := s.blobPaths[rp.Hash] != ""

	// Non-blob scalars always updated
	updates := map[string]any{
		"name":              rp.Name,
		"original_name":     rp.OriginalName,
		"original_location": rp.OriginalLocation,
		"description":       rp.Description,
		"category":          rp.Category,
		"updated_at":        time.Now(),
	}

	// ResourceCategory
	targetRCID := existing.ResourceCategoryId
	if rp.ResourceCategoryRef != "" {
		if rcID, ok := s.idMap[rp.ResourceCategoryRef]; ok {
			updates["resource_category_id"] = rcID
			targetRCID = rcID
		}
	} else if rp.ResourceCategoryName != "" {
		rcKey := DecisionKeyFor("resource_category", MappingEntry{SourceKey: rp.ResourceCategoryName})
		if rcID, ok := s.idMap[rcKey]; ok {
			updates["resource_category_id"] = rcID
			targetRCID = rcID
		}
	}

	// Owner
	if rp.OwnerRef != "" {
		if ownerID, ok := s.idMap[rp.OwnerRef]; ok {
			updates["owner_id"] = ownerID
		}
	}

	// Meta: incoming replaces entirely
	finalMeta := []byte(existing.Meta)
	if rp.Meta != nil {
		m, _ := json.Marshal(rp.Meta)
		updates["meta"] = types.JSON(m)
		finalMeta = m
	}
	if rp.OwnMeta != nil {
		m, _ := json.Marshal(rp.OwnMeta)
		updates["own_meta"] = types.JSON(m)
	}

	if targetRCID != 0 {
		cat, ok := lockedCats[targetRCID]
		if !ok {
			return errGroupioLockDrift
		}
		if err := validateGroupioMeta(s.concreteCache, cat, models.TemplateCarrierResourceCategory, models.SchemaEntityResource, existing.ID, finalMeta); err != nil {
			return err
		}
	}

	if hasBlobInArchive {
		// Full replace: blob-derived metadata + blob-coupled fields
		updates["hash"] = rp.Hash
		updates["hash_type"] = rp.HashType
		updates["file_size"] = rp.FileSize
		updates["content_type"] = rp.ContentType
		updates["content_category"] = rp.ContentCategory
		updates["width"] = rp.Width
		updates["height"] = rp.Height

		// Defer the blob copy until after the tx commits so a rollback never
		// leaves the existing file truncated or half-written. Resolve the
		// destination filesystem from the resource's storage backend so
		// attached (alt-fs) resources are written through the right Afero fs.
		blobSrc := s.blobPaths[rp.Hash]
		if existing.Location != "" && blobSrc != "" {
			batch.pendingBlobCopies = append(batch.pendingBlobCopies, pendingBlobCopy{
				src:             blobSrc,
				dst:             existing.GetCleanLocation(),
				storageLocation: existing.StorageLocation,
				resourceName:    rp.Name,
			})
		}

		// Delete existing versions and previews
		tx.Where("resource_id = ?", existing.ID).Delete(&models.ResourceVersion{})
		tx.Where("resource_id = ?", existing.ID).Delete(&models.Preview{})

		// Track replaced resource so callers can find it (same semantics as createdResourceIDs)
		batch.createdResourceIDs = append(batch.createdResourceIDs, existing.ID)

		// Create incoming versions
		for _, vp := range rp.Versions {
			vLoc := s.blobPaths[vp.Hash]
			if vLoc == "" {
				var err error
				if vLoc, err = importBlobLocation(vp.Hash, vp.ContentType); err != nil {
					return fmt.Errorf("version %s: %w", vp.VersionExportID, err)
				}
			}
			ver := models.ResourceVersion{
				ResourceID:    existing.ID,
				VersionNumber: vp.VersionNumber,
				Hash:          vp.Hash,
				HashType:      vp.HashType,
				FileSize:      vp.FileSize,
				ContentType:   vp.ContentType,
				Width:         vp.Width,
				Height:        vp.Height,
				Location:      vLoc,
				Comment:       vp.Comment,
				CreatedAt:     vp.CreatedAt,
			}
			if err := tx.Create(&ver).Error; err != nil {
				return fmt.Errorf("create version %s: %w", vp.VersionExportID, err)
			}
			s.idMap[vp.VersionExportID] = ver.ID
			batch.createdVersions++
		}

		// Wire CurrentVersionID
		if rp.CurrentVersionRef != "" {
			if cvID, ok := s.idMap[rp.CurrentVersionRef]; ok {
				if err := tx.Model(existing).Update("current_version_id", cvID).Error; err != nil {
					return fmt.Errorf("wire current_version_id: %w", err)
				}
			}
		}

		// Create incoming previews
		for _, pp := range rp.Previews {
			data, ok := s.previewData[pp.PreviewExportID]
			if !ok || len(data) == 0 {
				continue
			}
			preview := models.Preview{
				ResourceId:  &existing.ID,
				Data:        data,
				Width:       pp.Width,
				Height:      pp.Height,
				ContentType: pp.ContentType,
			}
			if err := tx.Create(&preview).Error; err != nil {
				return fmt.Errorf("create preview %s: %w", pp.PreviewExportID, err)
			}
			batch.consumedPreviewIDs = append(batch.consumedPreviewIDs, pp.PreviewExportID)
			batch.createdPreviews++
		}
	} else {
		// No blob in archive — keep existing file, warn
		batch.warnings = append(batch.warnings,
			fmt.Sprintf("Resource %q: blob not present in archive, keeping existing file", rp.Name))
	}

	if err := tx.Model(existing).Updates(updates).Error; err != nil {
		return err
	}

	// M2M: clear existing, set incoming
	tx.Exec("DELETE FROM resource_tags WHERE resource_id = ?", existing.ID)
	for _, tr := range rp.Tags {
		tagID := s.resolveTagID(tr)
		if tagID == 0 {
			continue
		}
		tx.Exec(
			"INSERT INTO resource_tags (resource_id, tag_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM resource_tags WHERE resource_id = ? AND tag_id = ?)",
			existing.ID, tagID, existing.ID, tagID,
		)
	}

	return nil
}

// noteEntry pairs an export ID with its note payload for ordered iteration.
type noteEntry struct {
	exportID string
	payload  *archive.NotePayload
}

// applyNotes creates note rows in batches of applyBatchSize. Each batch
// runs inside a single DB transaction covering the note row and its blocks.
func (s *applyState) applyNotes() error {
	// Build ordered list, excluding notes whose owner was excluded or unmapped.
	var entries []noteEntry
	for exportID, np := range s.collector.notes {
		if s.isExcluded(exportID) {
			continue
		}
		// Owner must be resolvable (mapped or absent). If OwnerRef is set but
		// not in idMap, the owner group was excluded — skip this note.
		if np.OwnerRef != "" {
			if _, ok := s.idMap[np.OwnerRef]; !ok {
				continue
			}
		}
		entries = append(entries, noteEntry{exportID: exportID, payload: np})
	}

	for batchStart := 0; batchStart < len(entries); batchStart += applyBatchSize {
		if err := s.cancelCtx.Err(); err != nil {
			return err
		}

		batchEnd := batchStart + applyBatchSize
		if batchEnd > len(entries) {
			batchEnd = len(entries)
		}
		batch := entries[batchStart:batchEnd]
		batchNum := batchStart/applyBatchSize + 1

		var batchResult *batchAccumulator
		const maxBatchRetries = 3
		var batchErr error
		for attempt := 0; attempt < maxBatchRetries; attempt++ {
			batchResult = &batchAccumulator{}
			tx := s.ctx.db.Begin()

			// Step 2: Pre-lock all candidate NoteTypes FOR SHARE ascending before
			// locking or mutating any Note rows in this batch.
			candidateNTIDs := make([]uint, 0, len(batch))
			var guids []string
			for _, entry := range batch {
				if ntID := s.resolveNoteTypeID(entry.payload); ntID != nil && *ntID != 0 {
					candidateNTIDs = append(candidateNTIDs, *ntID)
				}
				if entry.payload.GUID != "" {
					guids = append(guids, entry.payload.GUID)
				}
			}
			if len(guids) > 0 {
				var existingNTIDs []uint
				if qErr := tx.Model(&models.Note{}).Where("guid IN ? AND note_type_id IS NOT NULL", guids).Distinct().Pluck("note_type_id", &existingNTIDs).Error; qErr != nil {
					tx.Rollback()
					return fmt.Errorf("batch %d, pre-read note types: %w", batchNum, qErr)
				}
				candidateNTIDs = append(candidateNTIDs, existingNTIDs...)
			}
			lockedTypes, lockErr := lockGroupioCarriersForShareTx(tx, models.TemplateCarrierNoteType, candidateNTIDs)
			if lockErr != nil {
				tx.Rollback()
				return fmt.Errorf("batch %d, lock note types: %w", batchNum, lockErr)
			}

			batchErr = nil
			for _, entry := range batch {
				if err := s.applyOneNote(tx, entry.exportID, entry.payload, batchResult, lockedTypes); err != nil {
					tx.Rollback()
					if errors.Is(err, errGroupioLockDrift) {
						batchErr = errGroupioLockDrift
						break
					}
					return fmt.Errorf("batch %d, note %s: %w", batchNum, entry.exportID, err)
				}
			}
			if errors.Is(batchErr, errGroupioLockDrift) {
				continue
			}
			if err := clearGroupioEntityConflictsTx(tx, models.SchemaEntityNote, batchResult.mergedNoteIDs); err != nil {
				tx.Rollback()
				return fmt.Errorf("batch %d, clear conflicts: %w", batchNum, err)
			}
			if err := tx.Commit().Error; err != nil {
				return fmt.Errorf("commit note batch %d: %w", batchNum, err)
			}
			break
		}
		if batchErr != nil {
			return fmt.Errorf("note batch %d: %w", batchNum, batchErr)
		}

		batchResult.mergeInto(s.result)
		if len(batchResult.strippedNoteIDs) > 0 && s.ctx.reevaluateNoteConflicts != nil {
			s.ctx.reevaluateNoteConflicts(batchResult.strippedNoteIDs)
		}

		s.sink.SetPhaseProgress(int64(batchEnd), int64(len(entries)))
	}
	return nil
}

// applyOneNote creates a single note row plus its blocks within the caller's tx.
func (s *applyState) applyOneNote(tx *gorm.DB, exportID string, np *archive.NotePayload, batch *batchAccumulator, lockedTypes map[uint]groupioCarrierSchema) error {
	// GUID collision handling
	if np.GUID != "" {
		q := tx.Where("guid = ?", np.GUID)
		if tx.Dialector.Name() == "postgres" && s.decisions.GUIDCollisionPolicy != "skip" {
			q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
		}
		var existing models.Note
		if err := q.First(&existing).Error; err == nil {
			s.idMap[exportID] = existing.ID

			switch s.decisions.GUIDCollisionPolicy {
			case "skip":
				s.skippedM2M[exportID] = true
				batch.skippedByPolicyNotes++
				return nil
			case "merge":
				if err := s.mergeNote(tx, &existing, np, lockedTypes); err != nil {
					if errors.Is(err, errGroupioLockDrift) {
						return err
					}
					return fmt.Errorf("merge note %q: %w", np.Name, err)
				}
				batch.mergedNotes++
				batch.mergedNoteIDs = append(batch.mergedNoteIDs, existing.ID)
			case "replace":
				stripped, err := s.replaceNote(tx, &existing, np, lockedTypes)
				if err != nil {
					if errors.Is(err, errGroupioLockDrift) {
						return err
					}
					return fmt.Errorf("replace note %q: %w", np.Name, err)
				}
				batch.mergedNotes++
				batch.mergedNoteIDs = append(batch.mergedNoteIDs, existing.ID)
				batch.strippedNoteIDs = append(batch.strippedNoteIDs, stripped...)
			}
			return nil
		}
	}

	n := models.Note{
		Name:        np.Name,
		Description: np.Description,
		CreatedAt:   np.CreatedAt,
		UpdatedAt:   np.UpdatedAt,
		StartDate:   np.StartDate,
		EndDate:     np.EndDate,
	}
	if np.GUID != "" {
		guid := np.GUID
		n.GUID = &guid
	}

	// Resolve OwnerRef
	if np.OwnerRef != "" {
		if ownerID, ok := s.idMap[np.OwnerRef]; ok {
			n.OwnerId = &ownerID
		}
	}

	// Resolve NoteType: try NoteTypeRef first, then NoteTypeName lookup
	if np.NoteTypeRef != "" {
		if ntID, ok := s.idMap[np.NoteTypeRef]; ok {
			n.NoteTypeId = &ntID
		}
	}
	if n.NoteTypeId == nil && np.NoteTypeName != "" {
		ntKey := DecisionKeyFor("note_type", MappingEntry{SourceKey: np.NoteTypeName})
		if ntID, ok := s.idMap[ntKey]; ok {
			n.NoteTypeId = &ntID
		}
	}

	// Marshal Meta
	if np.Meta != nil {
		m, err := json.Marshal(np.Meta)
		if err != nil {
			return fmt.Errorf("marshal note meta: %w", err)
		}
		n.Meta = types.JSON(m)
	}

	if n.NoteTypeId != nil && *n.NoteTypeId != 0 {
		if nt, ok := lockedTypes[*n.NoteTypeId]; ok {
			if err := validateGroupioMeta(s.concreteCache, nt, models.TemplateCarrierNoteType, models.SchemaEntityNote, 0, n.Meta); err != nil {
				return err
			}
		}
	}

	if err := tx.Create(&n).Error; err != nil {
		return fmt.Errorf("create note %q: %w", n.Name, err)
	}

	s.idMap[exportID] = n.ID
	batch.createdNotes++
	batch.createdNoteIDs = append(batch.createdNoteIDs, n.ID)

	// Create NoteBlock rows (validated like every live block writer)
	blocks, err := s.importedBlocks(tx, n.ID, n.Name, np.Blocks, false)
	if err != nil {
		return err
	}
	if err := s.insertImportedBlocks(tx, n.Name, np.Blocks, blocks, "create"); err != nil {
		return err
	}

	return nil
}

// applyM2MLinks wires all many-to-many relationships for groups, resources,
// and notes. Tags, RelatedGroups/Resources/Notes, and typed GroupRelation rows.
func (s *applyState) applyM2MLinks() error {
	// --- Groups: Tags, RelatedGroups, RelatedResources, RelatedNotes, GroupRelations ---
	for exportID, gp := range s.collector.groups {
		if s.skippedM2M[exportID] {
			continue // skip policy: existing row must not be modified
		}
		destID, ok := s.idMap[exportID]
		if !ok {
			continue // group was excluded or not created
		}
		group := models.Group{ID: destID}

		// Tags
		tagIDs := s.resolveTagIDs(gp.Tags)
		if len(tagIDs) > 0 {
			tags := buildAssociationSlicePtr(tagIDs, tagPtrFromID)
			if err := s.ctx.db.Model(&group).Association("Tags").Append(tags); err != nil {
				return fmt.Errorf("group %s tags: %w", exportID, err)
			}
		}

		// RelatedGroups
		relGroupIDs := s.resolveRefIDs(gp.RelatedGroups)
		if len(relGroupIDs) > 0 {
			groups := buildAssociationSlicePtr(relGroupIDs, groupPtrFromID)
			if err := s.ctx.db.Model(&group).Association("RelatedGroups").Append(groups); err != nil {
				return fmt.Errorf("group %s related groups: %w", exportID, err)
			}
		}

		// RelatedResources
		relResIDs := s.resolveRefIDs(gp.RelatedResources)
		if len(relResIDs) > 0 {
			resources := buildAssociationSlicePtr(relResIDs, resourcePtrFromID)
			if err := s.ctx.db.Model(&group).Association("RelatedResources").Append(resources); err != nil {
				return fmt.Errorf("group %s related resources: %w", exportID, err)
			}
		}

		// RelatedNotes
		relNoteIDs := s.resolveRefIDs(gp.RelatedNotes)
		if len(relNoteIDs) > 0 {
			notes := buildAssociationSlicePtr(relNoteIDs, notePtrFromID)
			if err := s.ctx.db.Model(&group).Association("RelatedNotes").Append(notes); err != nil {
				return fmt.Errorf("group %s related notes: %w", exportID, err)
			}
		}

		// GroupRelation rows (typed relationships with ToRef in scope)
		for _, rel := range gp.Relationships {
			if rel.ToRef == "" {
				continue // dangling — handled by applyDanglingDecisions
			}
			// idMap also holds notes, resources and schema definitions, so a
			// ref that resolves there is not necessarily a group. Require an
			// actual group payload from the archive.
			toGroup, isGroup := s.collector.groups[rel.ToRef]
			if !isGroup || toGroup == nil {
				s.result.Warnings = append(s.result.Warnings, fmt.Sprintf(
					"skipped the %q relation from group %q: its target %q is not a group in the archive",
					rel.TypeName, gp.Name, rel.ToRef))
				continue
			}
			toID, ok := s.idMap[rel.ToRef]
			if !ok {
				continue // target not created
			}
			grtID := s.resolveGRTID(rel)
			if grtID == 0 {
				continue // relation type not resolved
			}
			if s.relationEdgeRefused(rel.TypeName, gp.Name, toGroup.Name) {
				continue
			}
			if refused, err := s.relationEdgeMismatched(destID, toID, grtID); err != nil {
				return fmt.Errorf("group %s relation to %s: %w", exportID, rel.ToRef, err)
			} else if refused {
				continue
			}
			gr := models.GroupRelation{
				FromGroupId:    &destID,
				ToGroupId:      &toID,
				RelationTypeId: &grtID,
				Name:           rel.Name,
				Description:    rel.Description,
			}
			if err := s.ctx.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&gr).Error; err != nil {
				return fmt.Errorf("group %s relation to %s: %w", exportID, rel.ToRef, err)
			}
		}
	}

	// --- Resources: Tags, Groups, Notes ---
	for exportID, rp := range s.collector.resources {
		if s.skippedM2M[exportID] {
			continue // skip / hash-skip / missing-bytes policy: leave existing rows alone
		}
		destID, ok := s.idMap[exportID]
		if !ok {
			continue
		}
		resource := models.Resource{ID: destID}

		// Tags
		tagIDs := s.resolveTagIDs(rp.Tags)
		if len(tagIDs) > 0 {
			tags := buildAssociationSlicePtr(tagIDs, tagPtrFromID)
			if err := s.ctx.db.Model(&resource).Association("Tags").Append(tags); err != nil {
				return fmt.Errorf("resource %s tags: %w", exportID, err)
			}
		}

		// Groups (m2m)
		groupIDs := s.resolveRefIDs(rp.Groups)
		if len(groupIDs) > 0 {
			groups := buildAssociationSlicePtr(groupIDs, groupPtrFromID)
			if err := s.ctx.db.Model(&resource).Association("Groups").Append(groups); err != nil {
				return fmt.Errorf("resource %s groups: %w", exportID, err)
			}
		}

		// Notes (m2m)
		noteIDs := s.resolveRefIDs(rp.Notes)
		if len(noteIDs) > 0 {
			notes := buildAssociationSlicePtr(noteIDs, notePtrFromID)
			if err := s.ctx.db.Model(&resource).Association("Notes").Append(notes); err != nil {
				return fmt.Errorf("resource %s notes: %w", exportID, err)
			}
		}
	}

	// --- Notes: Tags, Resources, Groups ---
	for exportID, np := range s.collector.notes {
		if s.skippedM2M[exportID] {
			continue // skip policy: leave existing row alone
		}
		destID, ok := s.idMap[exportID]
		if !ok {
			continue
		}
		note := models.Note{ID: destID}

		// Tags
		tagIDs := s.resolveTagIDs(np.Tags)
		if len(tagIDs) > 0 {
			tags := buildAssociationSlicePtr(tagIDs, tagPtrFromID)
			if err := s.ctx.db.Model(&note).Association("Tags").Append(tags); err != nil {
				return fmt.Errorf("note %s tags: %w", exportID, err)
			}
		}

		// Resources (m2m)
		resIDs := s.resolveRefIDs(np.Resources)
		if len(resIDs) > 0 {
			resources := buildAssociationSlicePtr(resIDs, resourcePtrFromID)
			if err := s.ctx.db.Model(&note).Association("Resources").Append(resources); err != nil {
				return fmt.Errorf("note %s resources: %w", exportID, err)
			}
		}

		// Groups (m2m)
		groupIDs := s.resolveRefIDs(np.Groups)
		if len(groupIDs) > 0 {
			groups := buildAssociationSlicePtr(groupIDs, groupPtrFromID)
			if err := s.ctx.db.Model(&note).Association("Groups").Append(groups); err != nil {
				return fmt.Errorf("note %s groups: %w", exportID, err)
			}
		}
	}

	return nil
}

// resolveRefIDs converts a slice of export ID references to destination DB IDs.
// References that are not in the idMap (excluded or not created) are skipped.
func (s *applyState) resolveRefIDs(refs []string) []uint {
	ids := make([]uint, 0, len(refs))
	for _, ref := range refs {
		if destID, ok := s.idMap[ref]; ok {
			ids = append(ids, destID)
		}
	}
	return ids
}

// resolveGRTID resolves the GroupRelationType ID for a relationship payload.
// Tries TypeRef -> idMap first, fallback to composite decision key.
func (s *applyState) resolveGRTID(rel archive.GroupRelationPayload) uint {
	if rel.TypeRef != "" {
		if id, ok := s.idMap[rel.TypeRef]; ok {
			return id
		}
	}
	// Composite key fallback: grt:TypeName|FromCategoryName|ToCategoryName
	if rel.TypeName != "" {
		key := DecisionKeyFor("grt", MappingEntry{
			SourceKey:        rel.TypeName,
			FromCategoryName: rel.FromCategoryName,
			ToCategoryName:   rel.ToCategoryName,
		})
		if id, ok := s.idMap[key]; ok {
			return id
		}
	}
	return 0
}

// applyDanglingDecisions processes dangling reference decisions (map or drop).
// For "map" actions, it creates the appropriate m2m link or GroupRelation row
// pointing to the user-chosen destination entity.
func (s *applyState) applyDanglingDecisions() error {
	for _, dr := range s.plan.DanglingRefs {
		action, ok := s.decisions.DanglingActions[dr.ID]
		if !ok || action.Action == "drop" {
			continue
		}
		// action.Action == "map"
		fromID, ok := s.idMap[dr.FromExportID]
		if !ok {
			continue // source entity was excluded
		}
		if action.DestinationID == nil {
			continue // no destination specified
		}
		destID := *action.DestinationID

		switch dr.Kind {
		case "related_group":
			group := models.Group{ID: fromID}
			target := &models.Group{ID: destID}
			if err := s.ctx.db.Model(&group).Association("RelatedGroups").Append(target); err != nil {
				return fmt.Errorf("dangling %s related_group %d->%d: %w", dr.ID, fromID, destID, err)
			}

		case "related_resource":
			group := models.Group{ID: fromID}
			target := &models.Resource{ID: destID}
			if err := s.ctx.db.Model(&group).Association("RelatedResources").Append(target); err != nil {
				return fmt.Errorf("dangling %s related_resource %d->%d: %w", dr.ID, fromID, destID, err)
			}

		case "related_note":
			group := models.Group{ID: fromID}
			target := &models.Note{ID: destID}
			if err := s.ctx.db.Model(&group).Association("RelatedNotes").Append(target); err != nil {
				return fmt.Errorf("dangling %s related_note %d->%d: %w", dr.ID, fromID, destID, err)
			}

		case "group_relation":
			// The destination is chosen by whoever submitted the decisions, and
			// group_relations is the one table here that scopeColumn does not
			// map — so unlike the branches above, no GORM callback stands
			// between this and an arbitrary group id. Without the check a
			// group-limited user importing an archive could mint a typed edge
			// from a group in its own subtree to any group in the database, and
			// tell real ids from invented ones by whether the insert failed on
			// the foreign key. ScopeResolver exists for exactly this: see its
			// doc comment in service.go, which names group_relations.
			if !s.ctx.scope.VisibleGroupIDs([]uint{destID})[destID] {
				s.result.Warnings = append(s.result.Warnings,
					fmt.Sprintf("dangling ref %s: destination group is outside your scope, skipping", dr.ID))
				continue
			}
			grtID := s.resolveGRTForDanglingRef(dr)
			if grtID == 0 {
				s.result.Warnings = append(s.result.Warnings,
					fmt.Sprintf("dangling ref %s: could not resolve group relation type, skipping", dr.ID))
				continue
			}
			if s.relationEdgeRefused(dr.RelationTypeName, dr.FromName, fmt.Sprintf("#%d", destID)) {
				continue
			}
			if refused, err := s.relationEdgeMismatched(fromID, destID, grtID); err != nil {
				return fmt.Errorf("dangling %s group_relation %d->%d: %w", dr.ID, fromID, destID, err)
			} else if refused {
				continue
			}
			gr := models.GroupRelation{
				FromGroupId:    &fromID,
				ToGroupId:      &destID,
				RelationTypeId: &grtID,
			}
			if err := s.ctx.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&gr).Error; err != nil {
				return fmt.Errorf("dangling %s group_relation %d->%d: %w", dr.ID, fromID, destID, err)
			}
		}
	}
	return nil
}

// relationEdgeRefused reports whether the acting principal may not create the
// relation edge of typeName from fromName to toName: creating one is editor-only, as
// AddRelation is (#171). A refused edge is skipped, always with a warning, so
// the rest of the archive still imports.
func (s *applyState) relationEdgeRefused(typeName, fromName, toName string) bool {
	if s.ctx.relations == nil {
		return false
	}
	err := s.ctx.relations.AuthorRelationEdge()
	if err == nil {
		return false
	}
	s.result.Warnings = append(s.result.Warnings, fmt.Sprintf(
		"skipped the %q relation from group %q to group %s: your role may not create relations",
		typeName, fromName, quoteGroupName(toName)))
	return true
}

// relationEdgeMismatched reports whether the edge from -> to breaks its
// relation type's category constraints, as AddRelation would refuse it (#171).
// A type mapped onto an existing one can require other categories than the
// archive's groups have. A side the type leaves unconstrained imports as the
// archive held it. A refused edge is skipped with a warning.
func (s *applyState) relationEdgeMismatched(from, to, grtID uint) (bool, error) {
	var relationType models.GroupRelationType
	if err := s.ctx.db.Select("id", "name", "from_category_id", "to_category_id").
		First(&relationType, grtID).Error; err != nil {
		return false, err
	}
	if relationType.FromCategoryId == nil && relationType.ToCategoryId == nil {
		return false, nil
	}
	var fromGroup, toGroup models.Group
	if err := s.ctx.db.Select("id", "name", "category_id").First(&fromGroup, from).Error; err != nil {
		return false, err
	}
	if err := s.ctx.db.Select("id", "name", "category_id").First(&toGroup, to).Error; err != nil {
		return false, err
	}
	var problems []string
	for _, side := range []struct {
		label    string
		group    models.Group
		required *uint
	}{
		{"From", fromGroup, relationType.FromCategoryId},
		{"To", toGroup, relationType.ToCategoryId},
	} {
		if side.required == nil || (side.group.CategoryId != nil && *side.group.CategoryId == *side.required) {
			continue
		}
		var category models.Category
		name := fmt.Sprintf("#%d", *side.required)
		if err := s.ctx.db.Select("id", "name").First(&category, *side.required).Error; err == nil {
			name = fmt.Sprintf("%q", category.Name)
		}
		problems = append(problems, fmt.Sprintf("it requires its %s group to be in category %s", side.label, name))
	}
	if len(problems) == 0 {
		return false, nil
	}
	s.result.Warnings = append(s.result.Warnings, fmt.Sprintf(
		"skipped the %q relation from group %q to group %q: %s",
		relationType.Name, fromGroup.Name, toGroup.Name, strings.Join(problems, " and ")))
	return true, nil
}

// quoteGroupName quotes a group's name; a "#id" stands for a group the archive
// does not name and is left bare.
func quoteGroupName(name string) string {
	if strings.HasPrefix(name, "#") {
		return name
	}
	return fmt.Sprintf("%q", name)
}

// resolveGRTForDanglingRef finds the GroupRelationType ID for a dangling
// group_relation reference by scanning the owning group's relationship
// payloads for the matching DanglingRef.
func (s *applyState) resolveGRTForDanglingRef(dr DanglingRefPlan) uint {
	fromGroup, ok := s.collector.groups[dr.FromExportID]
	if !ok {
		return 0
	}
	for _, rel := range fromGroup.Relationships {
		if rel.DanglingRef != dr.ID {
			continue
		}
		// Found the matching relationship — resolve its type
		if rel.TypeRef != "" {
			if id, ok := s.idMap[rel.TypeRef]; ok {
				return id
			}
		}
		// Composite key fallback
		if rel.TypeName != "" {
			key := DecisionKeyFor("grt", MappingEntry{
				SourceKey:        rel.TypeName,
				FromCategoryName: rel.FromCategoryName,
				ToCategoryName:   rel.ToCategoryName,
			})
			if id, ok := s.idMap[key]; ok {
				return id
			}
		}
		break
	}
	return 0
}

// --- GUID collision helpers ---

// resolveCategoryID looks up a category ID from CategoryRef or CategoryName.
func (s *applyState) resolveCategoryID(catRef, catName string) *uint {
	if catRef != "" {
		if catID, ok := s.idMap[catRef]; ok {
			return &catID
		}
	}
	if catName != "" {
		catKey := DecisionKeyFor("category", MappingEntry{SourceKey: catName})
		if catID, ok := s.idMap[catKey]; ok {
			return &catID
		}
	}
	return nil
}

// resolveTagID resolves a single TagRef to a destination DB tag ID.
func (s *applyState) resolveTagID(tr archive.TagRef) uint {
	if tr.Ref != "" {
		if id, ok := s.idMap[tr.Ref]; ok {
			return id
		}
	}
	tagKey := DecisionKeyFor("tag", MappingEntry{SourceKey: tr.Name})
	if id, ok := s.idMap[tagKey]; ok {
		return id
	}
	return 0
}

// unionGroupTags adds any tags from gp not already on the group (union semantics).
func (s *applyState) unionGroupTags(groupID uint, gp *archive.GroupPayload) error {
	for _, tr := range gp.Tags {
		tagID := s.resolveTagID(tr)
		if tagID == 0 {
			continue
		}
		s.ctx.db.Exec(
			"INSERT INTO group_tags (group_id, tag_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM group_tags WHERE group_id = ? AND tag_id = ?)",
			groupID, tagID, groupID, tagID,
		)
	}
	return nil
}

// updateGroupRow writes an existing group's update map. A map that carries
// owner_id re-parents the group, so it runs in its own transaction that takes
// the group-tree lock before the row is written (Postgres: a concurrent scoped
// re-parent then waits for the import's move to commit instead of validating
// against the old tree and overwriting it). internal/arch pins this.
func (s *applyState) updateGroupRow(existing *models.Group, updates map[string]any, mergePayloadMeta map[string]any) error {
	const maxRetries = 3
	var err error
	for attempt := 0; attempt < maxRetries; attempt++ {
		err = s.ctx.db.Transaction(func(tx *gorm.DB) error {
			// Step 1: Take the group-tree mutation lock when re-parenting.
			if _, reparents := updates["owner_id"]; reparents && s.ctx.lockGroupTree != nil {
				if err := s.ctx.lockGroupTree(tx); err != nil {
					return err
				}
			}

			// Step 2: Discover and lock the target Category FOR SHARE BEFORE
			// locking or mutating the Group row.
			explicitCatID, hasExplicitCat := updates["category_id"].(uint)
			preCatID := explicitCatID
			if !hasExplicitCat {
				var preRow struct{ CategoryId *uint }
				if err := tx.Model(&models.Group{}).Select("category_id").Where("id = ?", existing.ID).Take(&preRow).Error; err != nil {
					return err
				}
				if preRow.CategoryId != nil {
					preCatID = *preRow.CategoryId
				}
			}
			var lockedCats map[uint]groupioCarrierSchema
			if preCatID != 0 {
				var lockErr error
				lockedCats, lockErr = lockGroupioCarriersForShareTx(tx, models.TemplateCarrierCategory, []uint{preCatID})
				if lockErr != nil {
					return lockErr
				}
			}

			// Step 5: Lock existing Group row FOR UPDATE on Postgres and re-read
			// authoritative CategoryId and Meta.
			q := tx.Where("id = ?", existing.ID)
			if tx.Dialector.Name() == "postgres" {
				q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
			}
			var lockedExisting models.Group
			if err := q.First(&lockedExisting).Error; err != nil {
				return err
			}
			targetCatID := explicitCatID
			if !hasExplicitCat {
				var curCat uint
				if lockedExisting.CategoryId != nil {
					curCat = *lockedExisting.CategoryId
				}
				if curCat != preCatID {
					return errGroupioLockDrift
				}
				targetCatID = curCat
			}

			txUpdates := make(map[string]any, len(updates))
			for k, v := range updates {
				txUpdates[k] = v
			}
			finalMeta := []byte(lockedExisting.Meta)
			if mergePayloadMeta != nil {
				merged := types.DeepMergeJSON(jsonToMap(lockedExisting.Meta), mergePayloadMeta)
				m, _ := json.Marshal(merged)
				txUpdates["meta"] = types.JSON(m)
				finalMeta = m
			} else if rawMeta, ok := txUpdates["meta"].(types.JSON); ok {
				finalMeta = []byte(rawMeta)
			}

			if targetCatID != 0 {
				if cat, ok := lockedCats[targetCatID]; ok {
					if err := validateGroupioMeta(s.concreteCache, cat, models.TemplateCarrierCategory, models.SchemaEntityGroup, existing.ID, finalMeta); err != nil {
						return err
					}
				}
			}

			if err := tx.Model(existing).Updates(txUpdates).Error; err != nil {
				return err
			}
			// Step 6: Clear any existing concrete schema conflict once the write succeeds.
			return clearGroupioEntityConflictsTx(tx, models.SchemaEntityGroup, []uint{existing.ID})
		})
		if !errors.Is(err, errGroupioLockDrift) {
			break
		}
	}
	return err
}

// mergeGroup updates an existing group's scalars (incoming wins), deep-merges
// meta, resolves owner and category, and unions tags.
func (s *applyState) mergeGroup(existing *models.Group, gp *archive.GroupPayload) error {
	updates := map[string]any{
		"name":        gp.Name,
		"description": gp.Description,
		"updated_at":  time.Now(),
	}
	if gp.URL != "" {
		parsed, err := url.Parse(gp.URL)
		if err == nil {
			u := types.URL(*parsed)
			updates["url"] = &u
		}
	}

	// Owner
	if gp.OwnerRef != "" {
		if ownerID, ok := s.idMap[gp.OwnerRef]; ok {
			updates["owner_id"] = ownerID
		}
	}

	// Category
	catID := s.resolveCategoryID(gp.CategoryRef, gp.CategoryName)
	if catID != nil {
		updates["category_id"] = *catID
	}

	if err := s.updateGroupRow(existing, updates, gp.Meta); err != nil {
		return err
	}

	return s.unionGroupTags(existing.ID, gp)
}

// replaceGroup overwrites an existing group's scalars and meta entirely and
// resets its tags to the incoming set.
func (s *applyState) replaceGroup(existing *models.Group, gp *archive.GroupPayload) error {
	updates := map[string]any{
		"name":        gp.Name,
		"description": gp.Description,
		"updated_at":  time.Now(),
	}
	if gp.URL != "" {
		parsed, err := url.Parse(gp.URL)
		if err == nil {
			u := types.URL(*parsed)
			updates["url"] = &u
		}
	} else {
		updates["url"] = nil
	}

	// Meta: incoming replaces entirely
	if gp.Meta != nil {
		m, _ := json.Marshal(gp.Meta)
		updates["meta"] = types.JSON(m)
	} else {
		updates["meta"] = types.JSON("null")
	}

	if gp.OwnerRef != "" {
		if ownerID, ok := s.idMap[gp.OwnerRef]; ok {
			updates["owner_id"] = ownerID
		}
	}

	catID := s.resolveCategoryID(gp.CategoryRef, gp.CategoryName)
	if catID != nil {
		updates["category_id"] = *catID
	}

	if err := s.updateGroupRow(existing, updates, nil); err != nil {
		return err
	}

	// Tags: clear all existing, set incoming
	s.ctx.db.Exec("DELETE FROM group_tags WHERE group_id = ?", existing.ID)
	return s.unionGroupTags(existing.ID, gp)
}

// resolveNoteTypeID resolves a NoteType ID from NoteTypeRef or NoteTypeName.
func (s *applyState) resolveNoteTypeID(np *archive.NotePayload) *uint {
	if np.NoteTypeRef != "" {
		if id, ok := s.idMap[np.NoteTypeRef]; ok {
			return &id
		}
	}
	if np.NoteTypeName != "" {
		ntKey := DecisionKeyFor("note_type", MappingEntry{SourceKey: np.NoteTypeName})
		if id, ok := s.idMap[ntKey]; ok {
			return &id
		}
	}
	return nil
}

// unionNoteTags adds tags from np not already on the note (union semantics),
// inside the note batch's transaction: a write through another connection
// would wait on the lock that transaction holds.
func (s *applyState) unionNoteTags(tx *gorm.DB, noteID uint, np *archive.NotePayload) error {
	for _, tr := range np.Tags {
		tagID := s.resolveTagID(tr)
		if tagID == 0 {
			continue
		}
		// ON CONFLICT: a pair another transaction adds meanwhile, which NOT
		// EXISTS cannot see before it commits, is not an error
		if err := tx.Exec(
			"INSERT INTO note_tags (note_id, tag_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM note_tags WHERE note_id = ? AND tag_id = ?) ON CONFLICT DO NOTHING",
			noteID, tagID, noteID, tagID,
		).Error; err != nil {
			return fmt.Errorf("add tag %d to note %d: %w", tagID, noteID, err)
		}
	}
	return nil
}

// mergeNote updates an existing note's scalars (incoming wins), deep-merges
// meta, resolves NoteTypeId/OwnerId, and unions M2M (tags, resources, groups).
// Existing blocks are preserved.
func (s *applyState) mergeNote(tx *gorm.DB, existing *models.Note, np *archive.NotePayload, lockedTypes map[uint]groupioCarrierSchema) error {
	updates := map[string]any{
		"name":        np.Name,
		"description": np.Description,
		"updated_at":  time.Now(),
		"start_date":  np.StartDate,
		"end_date":    np.EndDate,
	}

	// Meta: deep merge (computed from locked existing row)
	finalMeta := []byte(existing.Meta)
	if np.Meta != nil {
		existingMeta := jsonToMap(existing.Meta)
		merged := types.DeepMergeJSON(existingMeta, np.Meta)
		m, _ := json.Marshal(merged)
		updates["meta"] = types.JSON(m)
		finalMeta = m
	}

	// Owner
	if np.OwnerRef != "" {
		if ownerID, ok := s.idMap[np.OwnerRef]; ok {
			updates["owner_id"] = ownerID
		}
	}

	// NoteType
	var targetNTID uint
	if existing.NoteTypeId != nil {
		targetNTID = *existing.NoteTypeId
	}
	if ntID := s.resolveNoteTypeID(np); ntID != nil {
		updates["note_type_id"] = *ntID
		targetNTID = *ntID
	}

	if targetNTID != 0 {
		nt, ok := lockedTypes[targetNTID]
		if !ok {
			return errGroupioLockDrift
		}
		if err := validateGroupioMeta(s.concreteCache, nt, models.TemplateCarrierNoteType, models.SchemaEntityNote, existing.ID, finalMeta); err != nil {
			return err
		}
	}

	if err := tx.Model(existing).Updates(updates).Error; err != nil {
		return err
	}

	// M2M: union tags
	if err := s.unionNoteTags(tx, existing.ID, np); err != nil {
		return err
	}

	// M2M: union resources
	for _, ref := range np.Resources {
		if resID, ok := s.idMap[ref]; ok {
			tx.Exec(
				"INSERT INTO resource_notes (resource_id, note_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM resource_notes WHERE resource_id = ? AND note_id = ?)",
				resID, existing.ID, resID, existing.ID,
			)
		}
	}

	// M2M: union groups
	for _, ref := range np.Groups {
		if grpID, ok := s.idMap[ref]; ok {
			tx.Exec(
				"INSERT INTO groups_related_notes (group_id, note_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM groups_related_notes WHERE group_id = ? AND note_id = ?)",
				grpID, existing.ID, grpID, existing.ID,
			)
		}
	}

	return nil
}

// replaceNote overwrites an existing note's scalars and meta, clears+resets
// M2M, and replaces blocks with the incoming set.
func (s *applyState) replaceNote(tx *gorm.DB, existing *models.Note, np *archive.NotePayload, lockedTypes map[uint]groupioCarrierSchema) ([]uint, error) {
	updates := map[string]any{
		"name":        np.Name,
		"description": np.Description,
		"updated_at":  time.Now(),
		"start_date":  np.StartDate,
		"end_date":    np.EndDate,
	}

	// Meta: incoming replaces entirely
	var finalMeta []byte
	if np.Meta != nil {
		m, _ := json.Marshal(np.Meta)
		updates["meta"] = types.JSON(m)
		finalMeta = m
	} else {
		updates["meta"] = types.JSON("null")
		finalMeta = []byte("null")
	}

	// Owner
	if np.OwnerRef != "" {
		if ownerID, ok := s.idMap[np.OwnerRef]; ok {
			updates["owner_id"] = ownerID
		}
	}

	// NoteType
	var targetNTID uint
	if existing.NoteTypeId != nil {
		targetNTID = *existing.NoteTypeId
	}
	if ntID := s.resolveNoteTypeID(np); ntID != nil {
		updates["note_type_id"] = *ntID
		targetNTID = *ntID
	}

	if targetNTID != 0 {
		nt, ok := lockedTypes[targetNTID]
		if !ok {
			return nil, errGroupioLockDrift
		}
		if err := validateGroupioMeta(s.concreteCache, nt, models.TemplateCarrierNoteType, models.SchemaEntityNote, existing.ID, finalMeta); err != nil {
			return nil, err
		}
	}

	if err := tx.Model(existing).Updates(updates).Error; err != nil {
		return nil, err
	}

	// Tags: clear all existing, set incoming
	tx.Exec("DELETE FROM note_tags WHERE note_id = ?", existing.ID)
	if err := s.unionNoteTags(tx, existing.ID, np); err != nil {
		return nil, err
	}

	// Resources: clear all existing, set incoming
	tx.Exec("DELETE FROM resource_notes WHERE note_id = ?", existing.ID)
	for _, ref := range np.Resources {
		if resID, ok := s.idMap[ref]; ok {
			tx.Exec(
				"INSERT INTO resource_notes (resource_id, note_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM resource_notes WHERE resource_id = ? AND note_id = ?)",
				resID, existing.ID, resID, existing.ID,
			)
		}
	}

	// Groups: clear all existing, set incoming
	tx.Exec("DELETE FROM groups_related_notes WHERE note_id = ?", existing.ID)
	for _, ref := range np.Groups {
		if grpID, ok := s.idMap[ref]; ok {
			tx.Exec(
				"INSERT INTO groups_related_notes (group_id, note_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM groups_related_notes WHERE group_id = ? AND note_id = ?)",
				grpID, existing.ID, grpID, existing.ID,
			)
		}
	}

	// Blocks: delete existing, create incoming. The incoming set is built and
	// validated first, so a block that cannot be stored refuses the replace
	// before anything is deleted.
	blocks, err := s.importedBlocks(tx, existing.ID, np.Name, np.Blocks, true)
	if err != nil {
		return nil, err
	}
	var stripped []uint
	if s.ctx.releaseBlocks != nil {
		stripped, err = s.ctx.releaseBlocks(tx, existing.ID)
		if err != nil {
			return nil, fmt.Errorf("release existing blocks: %w", err)
		}
	}
	if err := tx.Where("note_id = ?", existing.ID).Delete(&models.NoteBlock{}).Error; err != nil {
		return nil, fmt.Errorf("delete existing blocks: %w", err)
	}
	if err := s.insertImportedBlocks(tx, np.Name, np.Blocks, blocks, "create replaced"); err != nil {
		return nil, err
	}

	return stripped, nil
}

// --- Schema def lookup helpers ---

func findCategoryDef(defs []archive.CategoryDef, exportID string) *archive.CategoryDef {
	for i := range defs {
		if defs[i].ExportID == exportID {
			return &defs[i]
		}
	}
	return nil
}

func findNoteTypeDef(defs []archive.NoteTypeDef, exportID string) *archive.NoteTypeDef {
	for i := range defs {
		if defs[i].ExportID == exportID {
			return &defs[i]
		}
	}
	return nil
}

func findResourceCategoryDef(defs []archive.ResourceCategoryDef, exportID string) *archive.ResourceCategoryDef {
	for i := range defs {
		if defs[i].ExportID == exportID {
			return &defs[i]
		}
	}
	return nil
}

func findTagDef(defs []archive.TagDef, exportID string) *archive.TagDef {
	for i := range defs {
		if defs[i].ExportID == exportID {
			return &defs[i]
		}
	}
	return nil
}

func findGRTDef(defs []archive.GroupRelationTypeDef, exportID string) *archive.GroupRelationTypeDef {
	for i := range defs {
		if defs[i].ExportID == exportID {
			return &defs[i]
		}
	}
	return nil
}

// importedBlocks builds the NoteBlock rows for a note's archive blocks, running
// the registered BlockType validators (built-in and plugin types share one
// registry) so import cannot store content that CreateBlock/UpdateBlockContent
// would reject.
//
// A block whose state fails validation keeps its content and gets the type's
// default state, with a warning: state is UI state and the default is always
// valid. A block of an unknown type (its plugin is not loaded) or with content
// its type rejects (saved under older rules) is never stored. What happens to
// it depends on replacing:
//   - replacing an existing note: an error, which fails the note's transaction.
//     A replace deletes the note's existing blocks, so skipping the block would
//     let a self-restore destroy the very block the archive carries.
//   - creating a note: skipped with a warning. There is nothing to protect, and
//     failing would stop the apply after groups and resources are committed,
//     rolling back every other note in the batch.
//
// A block whose type's filters (block_types.NoteFilter) refuse the note, as
// CreateBlock would, is skipped with a warning on a created note. A replace
// keeps it with a warning: retyping or moving a note leaves such blocks in the
// live app too, and a self-restore must not drop them (#182). The note is
// judged as it stands in tx, with its destination note type and owner.
func (s *applyState) importedBlocks(tx *gorm.DB, noteID uint, noteName string, blocks []archive.NoteBlockPayload, replacing bool) ([]importedBlock, error) {
	rows := make([]importedBlock, 0, len(blocks))
	var subject *blockFilterSubject
	for _, bp := range blocks {
		bt := block_types.GetBlockType(bp.Type)
		if bt == nil {
			err := fmt.Errorf("block %q at position %s of note %q: unknown block type (enable the plugin that provides it and import again)", bp.Type, bp.Position, noteName)
			if replacing {
				return nil, err
			}
			// merge leaves an existing note's blocks alone, so only a replace
			// re-import restores the block.
			s.result.Warnings = append(s.result.Warnings, fmt.Sprintf(
				"skipped block %q at position %s of note %q: unknown block type (enable the plugin that provides it, then import again with the replace GUID collision policy)",
				bp.Type, bp.Position, noteName))
			continue
		}
		content := bt.DefaultContent()
		if bp.Content != nil {
			c, err := json.Marshal(bp.Content)
			if err != nil {
				return nil, fmt.Errorf("marshal block content: %w", err)
			}
			content = c
		}
		state := bt.DefaultState()
		if bp.State != nil {
			st, err := json.Marshal(bp.State)
			if err != nil {
				return nil, fmt.Errorf("marshal block state: %w", err)
			}
			state = st
		}
		if err := bt.ValidateContent(content); err != nil {
			err = fmt.Errorf("block %q at position %s of note %q: invalid content: %w", bp.Type, bp.Position, noteName, err)
			if replacing {
				return nil, err
			}
			s.result.Warnings = append(s.result.Warnings, "skipped "+err.Error()+
				" (fix the block at the source, export again, then import with the replace GUID collision policy)")
			continue
		}
		if err := bt.ValidateState(state); err != nil {
			s.result.Warnings = append(s.result.Warnings,
				fmt.Sprintf("reset the state of block %q at position %s of note %q to its default: invalid state: %v", bp.Type, bp.Position, noteName, err))
			state = bt.DefaultState()
		}
		if filter, ok := bt.(block_types.NoteFilter); ok {
			if subject == nil {
				var err error
				if subject, err = noteBlockFilterSubject(tx, noteID); err != nil {
					return nil, fmt.Errorf("check the block type filters of note %q: %w", noteName, err)
				}
			}
			if !filter.AllowsNote(subject.NoteTypeId, subject.OwnerCategoryId) {
				if !replacing {
					s.result.Warnings = append(s.result.Warnings, fmt.Sprintf(
						"skipped block %q at position %s of note %q: its block type is not available for this note's note type or owner category",
						bp.Type, bp.Position, noteName))
					continue
				}
				s.result.Warnings = append(s.result.Warnings, fmt.Sprintf(
					"kept block %q at position %s of note %q, although its block type is not available for this note's note type or owner category",
					bp.Type, bp.Position, noteName))
			}
		}
		rows = append(rows, importedBlock{payload: bp, row: models.NoteBlock{
			NoteID:   noteID,
			Type:     bp.Type,
			Position: bp.Position,
			Content:  types.JSON(content),
			State:    types.JSON(state),
		}})
	}
	return rows, nil
}

// blockFilterSubject is what a block type's filters judge a note by: its note
// type and the category of its owning group.
type blockFilterSubject struct {
	NoteTypeId      *uint
	OwnerCategoryId *uint
}

// noteBlockFilterSubject reads a note's blockFilterSubject in tx, as
// MahresourcesContext.BlockTypeFilterSubject does for CreateBlock.
func noteBlockFilterSubject(tx *gorm.DB, noteID uint) (*blockFilterSubject, error) {
	var row blockFilterSubject
	err := tx.Model(&models.Note{}).
		Select("notes.note_type_id AS note_type_id, groups.category_id AS owner_category_id").
		Joins("LEFT JOIN groups ON groups.id = notes.owner_id").
		Where("notes.id = ?", noteID).
		Take(&row).Error
	return &row, err
}

// importedBlock is a block row to insert and the archive block it came from.
type importedBlock struct {
	payload archive.NoteBlockPayload
	row     models.NoteBlock
}

// insertImportedBlocks writes the rows importedBlocks built, then rewrites the
// links of their Spreadsheet blocks to the new ids of the Note's Table blocks.
func (s *applyState) insertImportedBlocks(tx *gorm.DB, noteName string, payloads []archive.NoteBlockPayload, rows []importedBlock, verb string) error {
	for i := range rows {
		if err := tx.Create(&rows[i].row).Error; err != nil {
			return fmt.Errorf("%s note block (note %q, pos %s): %w", verb, noteName, rows[i].row.Position, err)
		}
	}
	return s.relinkImportedSpreadsheets(tx, noteName, payloads, rows)
}

// linkedTableIDs maps an archive block's source id to the id its block got
// here, for each source id that exactly one archive block of the Note carries,
// when that block is a Table block and was inserted. Any other link cannot be
// trusted: an archive without source ids, a duplicated id, a link to another
// block type, or a table that was skipped.
func linkedTableIDs(payloads []archive.NoteBlockPayload, rows []importedBlock) map[uint64]uint {
	count := make(map[uint64]int, len(payloads))
	for _, p := range payloads {
		if p.SourceID != 0 {
			count[p.SourceID]++
		}
	}
	ids := map[uint64]uint{}
	for _, r := range rows {
		src := r.payload.SourceID
		if src != 0 && count[src] == 1 && r.row.Type == "table" {
			ids[src] = r.row.ID
		}
	}
	return ids
}

// relinkImportedSpreadsheets rewrites every linked sheet of the inserted
// Spreadsheet blocks (ADR 0014). A link to a table of the archive takes the
// table's new id. Any other link becomes a plain sheet with the same name, so
// formulas still find a sheet, and an old id can never name an unrelated block
// here. If the new ids push a workbook past its size cap, all its links become
// plain sheets, which only shortens it.
func (s *applyState) relinkImportedSpreadsheets(tx *gorm.DB, noteName string, payloads []archive.NoteBlockPayload, rows []importedBlock) error {
	var ids map[uint64]uint
	bt := block_types.GetBlockType("spreadsheet")
	for i := range rows {
		row := &rows[i].row
		if row.Type != "spreadsheet" || bt == nil {
			continue
		}
		if ids == nil {
			ids = linkedTableIDs(payloads, rows)
		}
		content, plain, err := relinkWorkbook(row.Content, ids)
		if err != nil {
			return fmt.Errorf("rewrite the links of the spreadsheet block at position %s of note %q: %w", row.Position, noteName, err)
		}
		if content == nil {
			continue
		}
		if invalid := bt.ValidateContent(content); invalid != nil {
			if content, plain, err = relinkWorkbook(row.Content, map[uint64]uint{}); err != nil {
				return fmt.Errorf("rewrite the links of the spreadsheet block at position %s of note %q: %w", row.Position, noteName, err)
			}
			if err := bt.ValidateContent(content); err != nil {
				return fmt.Errorf("spreadsheet block at position %s of note %q: invalid content after rewriting its links: %w", row.Position, noteName, err)
			}
			s.result.Warnings = append(s.result.Warnings, fmt.Sprintf(
				"turned %d linked sheet(s) of the spreadsheet block at position %s of note %q into plain sheets: with the new table ids the workbook is invalid (%v)",
				plain, row.Position, noteName, invalid))
		} else if plain > 0 {
			s.result.Warnings = append(s.result.Warnings, fmt.Sprintf(
				"turned %d linked sheet(s) of the spreadsheet block at position %s of note %q into plain sheets: the table they linked is not among the note's imported table blocks",
				plain, row.Position, noteName))
		}
		if err := tx.Model(&models.NoteBlock{}).Where("id = ?", row.ID).Update("content", types.JSON(content)).Error; err != nil {
			return fmt.Errorf("rewrite the links of the spreadsheet block at position %s of note %q: %w", row.Position, noteName, err)
		}
		row.Content = types.JSON(content)
	}
	return nil
}

// relinkWorkbook rewrites the linked sheets of a workbook: a sheet with local
// true whose meta.mahresources.tableBlockId is a key of ids takes the new id,
// and every other local sheet loses local, its link and its protection. It
// returns nil when the workbook has no local sheet, and how many sheets became
// plain. Keys are read by exact name, as the validator and y11n read them.
func relinkWorkbook(content []byte, ids map[uint64]uint) ([]byte, int, error) {
	dec := json.NewDecoder(bytes.NewReader(content))
	dec.UseNumber()
	var wb map[string]any
	if err := dec.Decode(&wb); err != nil {
		return nil, 0, err
	}
	sheets, _ := wb["sheets"].([]any)
	found, plain := false, 0
	for _, raw := range sheets {
		sheet, ok := raw.(map[string]any)
		if !ok || sheet["local"] != true {
			continue
		}
		found = true
		meta, _ := sheet["meta"].(map[string]any)
		mah, _ := meta["mahresources"].(map[string]any)
		if n, ok := mah["tableBlockId"].(json.Number); ok {
			if f, err := n.Float64(); err == nil && f >= 1 && f < 1<<53 && f == float64(uint64(f)) {
				if id, ok := ids[uint64(f)]; ok {
					mah["tableBlockId"] = id
					continue
				}
			}
		}
		delete(sheet, "local")
		delete(sheet, "protection")
		// Only the link goes: other host data in meta is kept
		if mah != nil {
			delete(mah, "tableBlockId")
			if len(mah) == 0 {
				delete(meta, "mahresources")
			}
		}
		if meta != nil && len(meta) == 0 {
			delete(sheet, "meta")
		}
		plain++
	}
	if !found {
		return nil, 0, nil
	}
	out, err := json.Marshal(wb)
	return out, plain, err
}
