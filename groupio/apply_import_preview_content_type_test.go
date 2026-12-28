package groupio

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/afero"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"mahresources/archive"
	"mahresources/models"
)

// Issue #152: a preview's content_type came from the archive manifest and was
// stored verbatim, and GET /v1/resource/preview serves the stored type inline.
// An archive could make the main origin serve its own text/html. Only a raster
// image preview may be imported; anything else is dropped with a warning, on
// both the create and the GUID-replace path.
func TestApplyImport_DropsNonRasterPreviews(t *testing.T) {
	for _, path := range []string{"create", "replace"} {
		t.Run(path, func(t *testing.T) {
			srcCtx := createTestContext(t)
			root := mustCreateGroup(t, srcCtx, "PrevCTRoot-"+path, nil)
			res := mustCreateResource(t, srcCtx, "prevct-"+path+".txt", &root.ID, []byte("PREVCT_"+path))
			for _, p := range []models.Preview{
				{Width: 100, Height: 100, ContentType: "text/html", Data: []byte("<script>alert(1)</script>")},
				{Width: 120, Height: 120, ContentType: "image/svg+xml", Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)},
				{Width: 140, Height: 140, ContentType: "image/jpeg; x=\"<b>\"", Data: []byte("JPEG_PREVIEW")},
			} {
				p.ResourceId = &res.ID
				if err := srcCtx.db.Create(&p).Error; err != nil {
					t.Fatal(err)
				}
			}

			var tarBuf bytes.Buffer
			if err := srcCtx.StreamExport(context.Background(), &ExportRequest{
				RootGroupIDs: []uint{root.ID},
				Scope:        archive.ExportScope{Subtree: true, OwnedResources: true},
				Fidelity:     archive.ExportFidelity{ResourceBlobs: true, ResourcePreviews: true},
			}, &tarBuf, func(ev ProgressEvent) {}); err != nil {
				t.Fatalf("export: %v", err)
			}

			// createTestContext shares one database across the package, so the
			// import finds the source row and takes the GUID-replace path. The
			// create path gets a database of its own, which also keeps the new
			// row out of the tests that count rows in the shared one.
			dstCtx := createTestContext(t)
			if path == "create" {
				dsn := fmt.Sprintf("file:preview_ct_create_%s_%d?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"), time.Now().UnixNano())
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
				dstCtx = newTestCtx(t, db, afero.NewMemMapFs(), nil)
			}
			jobID := "test-preview-ct-" + path
			tarPath := filepath.Join("_imports", jobID+".tar")
			dstCtx.fs.MkdirAll("_imports", 0755)
			afero.WriteFile(dstCtx.fs, tarPath, tarBuf.Bytes(), 0644)
			plan, err := dstCtx.ParseImport(context.Background(), jobID, tarPath)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			decisions := buildDefaultDecisions(plan)
			if path == "replace" {
				decisions.GUIDCollisionPolicy = "replace"
			}
			result, err := dstCtx.ApplyImport(context.Background(), jobID, importPlanPath(jobID), decisions, noopSink{})
			if err != nil {
				t.Fatalf("apply: %v", err)
			}
			if len(result.CreatedResourceIDs) == 0 {
				t.Fatal("no imported resource")
			}

			var previews []models.Preview
			if err := dstCtx.db.Where("resource_id = ?", result.CreatedResourceIDs[0]).Find(&previews).Error; err != nil {
				t.Fatal(err)
			}
			if len(previews) != 1 || previews[0].ContentType != "image/jpeg" {
				var got []string
				for _, p := range previews {
					got = append(got, p.ContentType)
				}
				t.Errorf("imported previews %v, want only the image/jpeg one", got)
			}
			warned := 0
			for _, w := range result.Warnings {
				if strings.Contains(w, "preview") && (strings.Contains(w, "text/html") || strings.Contains(w, "image/svg+xml")) {
					warned++
				}
			}
			if warned != 2 {
				t.Errorf("want a warning per dropped preview, got %v", result.Warnings)
			}
		})
	}
}

// previewData is archive-wide and entries of different resources may share a
// preview_export_id. Dropping a non-raster reference must not free the bytes a
// raster reference to the same id still needs, whichever resource is applied
// first; the raster reference must persist those exact bytes.
func TestApplyOneResource_SharedPreviewExportIDSurvivesNonRasterDrop(t *testing.T) {
	var jpegBuf bytes.Buffer
	if err := jpeg.Encode(&jpegBuf, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	jpegBytes := jpegBuf.Bytes()

	for _, order := range []string{"non-raster first", "raster first"} {
		t.Run(order, func(t *testing.T) {
			dsn := fmt.Sprintf("file:preview_ct_shared_%s_%d?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"), time.Now().UnixNano())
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
			ctx := newTestCtx(t, db, afero.NewMemMapFs(), nil)

			s := &applyState{
				ctx:                ctx,
				decisions:          &ImportDecisions{},
				idMap:              map[string]uint{},
				skippedM2M:         map[string]bool{},
				createdResourceIDs: map[string]bool{},
				blobPaths:          map[string]string{},
				previewData:        map[string][]byte{"shared": jpegBytes},
				result:             &ImportApplyResult{},
			}
			bad := &archive.ResourcePayload{Name: "bad", Previews: []archive.PreviewPayload{
				{PreviewExportID: "shared", ContentType: "text/html", Width: 1, Height: 1},
			}}
			good := &archive.ResourcePayload{Name: "good", Previews: []archive.PreviewPayload{
				{PreviewExportID: "shared", ContentType: "image/jpeg; x=\"<b>\"", Width: 2, Height: 2},
			}}
			type item struct {
				id string
				rp *archive.ResourcePayload
			}
			items := []item{{"r-bad", bad}, {"r-good", good}}
			if order == "raster first" {
				items = []item{items[1], items[0]}
			}
			for _, it := range items {
				if err := db.Transaction(func(tx *gorm.DB) error {
					return s.applyOneResource(tx, it.id, it.rp, &batchAccumulator{}, nil)
				}); err != nil {
					t.Fatalf("apply %s: %v", it.id, err)
				}
			}

			var previews []models.Preview
			if err := db.Where("resource_id = ?", s.idMap["r-good"]).Find(&previews).Error; err != nil {
				t.Fatal(err)
			}
			if len(previews) != 1 || !bytes.Equal(previews[0].Data, jpegBytes) || previews[0].ContentType != "image/jpeg" {
				t.Fatalf("raster reference persisted %d previews %+v, want exactly the shared JPEG bytes", len(previews), previews)
			}
			var badCount int64
			if err := db.Model(&models.Preview{}).Where("resource_id = ?", s.idMap["r-bad"]).Count(&badCount).Error; err != nil {
				t.Fatal(err)
			}
			if badCount != 0 {
				t.Fatalf("the non-raster reference persisted %d previews", badCount)
			}
			if len(s.result.Warnings) != 1 || !strings.Contains(s.result.Warnings[0], "text/html") {
				t.Fatalf("warnings = %v, want one for the dropped text/html preview", s.result.Warnings)
			}
		})
	}
}
