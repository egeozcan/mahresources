package groupio

import (
	"bytes"
	"context"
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
