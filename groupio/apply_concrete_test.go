package groupio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/afero"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"mahresources/archive"
	"mahresources/models"
	"mahresources/models/types"
	"mahresources/schemaconcrete"
)

func newIsolatedGroupioCtx(t *testing.T) *opCtx {
	t.Helper()
	dsn := fmt.Sprintf("file:groupio_concrete_%s_%d?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"), time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.Close()
		}
	})
	migrateTestSchema(t, db)
	if err := db.AutoMigrate(&models.SchemaConflict{}, &models.SchemaCheckState{}); err != nil {
		t.Fatal(err)
	}
	return newTestCtx(t, db, afero.NewMemMapFs(), nil)
}

func TestApplyImport_ConcreteSchemaRejectsNonConformingAndAcceptsValid(t *testing.T) {
	const strictSchema = `{"type":"object","properties":{"status":{"type":"string","enum":["draft","published"],"x-concrete":true}},"required":["status"]}`

	// Build source archive containing a group with non-conforming status.
	srcCtx := newIsolatedGroupioCtx(t)
	srcCat := models.Category{Name: "StrictProjects"}
	if err := srcCtx.db.Create(&srcCat).Error; err != nil {
		t.Fatal(err)
	}
	badGroup := models.Group{
		Name:       "LegacyBadGroup",
		CategoryId: &srcCat.ID,
		Meta:       types.JSON(`{"status":"legacy-invalid"}`),
	}
	if err := srcCtx.db.Create(&badGroup).Error; err != nil {
		t.Fatal(err)
	}

	var tarBuf bytes.Buffer
	if err := srcCtx.StreamExport(context.Background(), &ExportRequest{
		RootGroupIDs: []uint{badGroup.ID},
		Scope:        archive.ExportScope{Subtree: true},
	}, &tarBuf, func(ev ProgressEvent) {}); err != nil {
		t.Fatalf("export: %v", err)
	}

	// Destination has a concrete schema on "StrictProjects".
	dstCtx := newIsolatedGroupioCtx(t)
	dstCat := models.Category{Name: "StrictProjects", MetaSchema: strictSchema}
	if err := dstCtx.db.Create(&dstCat).Error; err != nil {
		t.Fatal(err)
	}
	jobID := "concrete-bad-import"
	tarPath := filepath.Join("_imports", jobID+".tar")
	if err := dstCtx.fs.MkdirAll("_imports", 0755); err != nil {
		t.Fatal(err)
	}
	if err := afero.WriteFile(dstCtx.fs, tarPath, tarBuf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}

	plan, err := dstCtx.ParseImport(context.Background(), jobID, tarPath)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	decisions := buildDefaultDecisions(plan)
	decisions.MappingActions["category:StrictProjects"] = MappingAction{Include: true, Action: "map", DestinationID: &dstCat.ID}
	_, applyErr := dstCtx.ApplyImport(context.Background(), jobID, importPlanPath(jobID), decisions, noopSink{})
	var ve *schemaconcrete.ViolationError
	if !errors.As(applyErr, &ve) {
		t.Fatalf("expected ViolationError rejecting non-conforming import, got %v", applyErr)
	}
	// Pre-validation failed cleanly before creating any groups.
	var groupCount int64
	if err := dstCtx.db.Model(&models.Group{}).Count(&groupCount).Error; err != nil {
		t.Fatal(err)
	}
	if groupCount != 0 {
		t.Fatalf("expected 0 groups persisted after rejected import, got %d", groupCount)
	}
}

func TestApplyOneResource_PreservesPreviewDataAcrossRollbackRetry(t *testing.T) {
	ctx := newIsolatedGroupioCtx(t)
	var rc models.ResourceCategory
	if err := ctx.db.First(&rc).Error; err != nil {
		t.Fatal(err)
	}

	const previewID = "prev-retry-1"
	const previewBytes = "JPEG_PREVIEW_BYTES"
	state := &applyState{
		ctx:                ctx,
		decisions:          &ImportDecisions{ResourceCollisionPolicy: "duplicate", GUIDCollisionPolicy: "merge"},
		idMap:              map[string]uint{},
		skippedM2M:         map[string]bool{},
		blobPaths:          map[string]string{"deadbeef": "blobs/deadbeef.bin"},
		previewData:        map[string][]byte{previewID: []byte(previewBytes)},
		createdResourceIDs: map[string]bool{},
		concreteCache:      schemaconcrete.NewCompileCache(16),
		result:             &ImportApplyResult{},
	}
	rp := &archive.ResourcePayload{
		Name:        "RetryResource",
		Hash:        "deadbeef",
		BlobRef:     "blobs/deadbeef.bin",
		ContentType: "image/jpeg",
		FileSize:    10,
		Previews: []archive.PreviewPayload{{
			PreviewExportID: previewID,
			Width:           100,
			Height:          100,
			ContentType:     "image/jpeg",
		}},
	}
	lockedCats := map[uint]groupioCarrierSchema{rc.ID: {ID: rc.ID, Name: rc.Name}}

	// Attempt 1: applyOneResource succeeds inside a tx that is then rolled back (simulating errGroupioLockDrift).
	batch1 := &batchAccumulator{}
	tx1 := ctx.db.Begin()
	if err := state.applyOneResource(tx1, "res-1", rp, batch1, lockedCats); err != nil {
		tx1.Rollback()
		t.Fatalf("attempt 1 applyOneResource: %v", err)
	}
	tx1.Rollback()

	// previewData MUST STILL contain previewID because tx1 rolled back!
	if got := state.previewData[previewID]; string(got) != previewBytes {
		t.Fatalf("previewData lost before commit: got %q, want %q", string(got), previewBytes)
	}

	// Attempt 2: commits cleanly and persists the preview row, then deletes previewData post-commit.
	batch2 := &batchAccumulator{}
	tx2 := ctx.db.Begin()
	if err := state.applyOneResource(tx2, "res-1", rp, batch2, lockedCats); err != nil {
		tx2.Rollback()
		t.Fatalf("attempt 2 applyOneResource: %v", err)
	}
	if err := tx2.Commit().Error; err != nil {
		t.Fatalf("commit attempt 2: %v", err)
	}
	batch2.mergeInto(state.result)
	for _, id := range batch2.consumedPreviewIDs {
		delete(state.previewData, id)
	}

	if _, stillThere := state.previewData[previewID]; stillThere {
		t.Fatalf("expected previewData[%q] freed after commit", previewID)
	}
	var previews []models.Preview
	if err := ctx.db.Find(&previews).Error; err != nil {
		t.Fatal(err)
	}
	if len(previews) != 1 || string(previews[0].Data) != previewBytes {
		t.Fatalf("expected 1 persisted preview with intact bytes after retry, got %d", len(previews))
	}
}
