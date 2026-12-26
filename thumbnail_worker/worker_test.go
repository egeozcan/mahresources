package thumbnail_worker

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/spf13/afero"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"mahresources/application_context"
	"mahresources/constants"
	"mahresources/models"
)

type recordingThumbGen struct {
	calls [][3]uint
}

func (g *recordingThumbGen) LoadOrCreateThumbnailForResource(resourceID, width, height uint, _ context.Context) (*models.Preview, error) {
	g.calls = append(g.calls, [3]uint{resourceID, width, height})
	return &models.Preview{Width: width, Height: height}, nil
}

func TestProcessResource_PreGeneratesStandardCardHeight(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:thumb_worker_test?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Resource{}, &models.Preview{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	res := &models.Resource{
		Name:        "clip.mp4",
		Hash:        "cliphash",
		ContentType: "video/mp4",
	}
	if err := db.Create(res).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}

	gen := &recordingThumbGen{}
	w := New(db, gen, DefaultConfig())
	w.processResource(res.ID)

	if len(gen.calls) != 1 {
		t.Fatalf("expected 1 thumbnail generation call, got %d", len(gen.calls))
	}
	if got := gen.calls[0]; got != [3]uint{res.ID, 0, 300} {
		t.Fatalf("expected (id=%d, w=0, h=300), got %v", res.ID, got)
	}
}

// R1-18: Worker height-only (0, 300) pre-generation on an extreme-aspect video
// (e.g. 640x2) must succeed and produce a safely bounded, JPEG-encodable preview.
func TestProcessResource_ExtremeAspectVideoHeightOnlyBounded(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:thumb_worker_extreme_aspect?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&models.Query{}, &models.Resource{}, &models.Note{}, &models.Tag{},
		&models.Group{}, &models.Category{}, &models.NoteType{}, &models.TemplateRevision{}, &models.Preview{},
		&models.GroupRelation{}, &models.GroupRelationType{}, &models.ImageHash{},
		&models.ResourceSimilarity{}, &models.LogEntry{}, &models.ResourceCategory{},
		&models.Series{}, &models.NoteBlock{}, &models.PluginKV{}, &models.ResourceVersion{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	fs := afero.NewMemMapFs()
	sqlDB, _ := db.DB()
	cfg := &application_context.MahresourcesConfig{
		DbType:                    constants.DbTypeSqlite,
		VideoThumbnailTimeout:     10 * time.Second,
		VideoThumbnailLockTimeout: 10 * time.Second,
	}
	appCtx := application_context.NewMahresourcesContext(fs, db, sqlx.NewDb(sqlDB, "sqlite3"), cfg)

	owner := &models.Group{Name: "worker-owner"}
	if err := db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	res := &models.Resource{
		Name:        "extreme.mp4",
		Location:    "extreme.mp4",
		Hash:        "extremehash",
		ContentType: "video/mp4",
		OwnerId:     &owner.ID,
	}
	if err := db.Create(res).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}

	// Provide a 640x2 sidecar thumbnail so the worker creates the (0,0) null
	// preview and the derived (0, 300) preview through the real pipeline.
	img := image.NewRGBA(image.Rect(0, 0, 640, 2))
	for x := 0; x < 640; x++ {
		for y := 0; y < 2; y++ {
			img.SetRGBA(x, y, color.RGBA{R: 200, G: 100, B: 50, A: 255})
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("encode 640x2 jpeg: %v", err)
	}
	if err := afero.WriteFile(fs, res.GetCleanLocation()+constants.ThumbFileSuffix, jpgBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write sidecar thumb: %v", err)
	}

	w := New(db, appCtx, DefaultConfig())
	w.processResource(res.ID)

	var previews []models.Preview
	if err := db.Where("resource_id = ? AND width > 0 AND height > 0", res.ID).Find(&previews).Error; err != nil {
		t.Fatalf("query derived previews: %v", err)
	}
	if len(previews) != 1 {
		t.Fatalf("expected 1 derived preview for extreme-aspect video, got %d", len(previews))
	}
	cfgDec, format, err := image.DecodeConfig(bytes.NewReader(previews[0].Data))
	if err != nil || format != "jpeg" {
		t.Fatalf("expected valid JPEG preview, got format=%q err=%v", format, err)
	}
	if cfgDec.Width <= 0 || cfgDec.Height <= 0 || cfgDec.Width > 8192 || cfgDec.Height > 8192 {
		t.Fatalf("derived preview dims %dx%d out of safe bounds", cfgDec.Width, cfgDec.Height)
	}
	if int64(cfgDec.Width)*int64(cfgDec.Height) > 8_000_000 {
		t.Fatalf("derived preview area %d exceeds 8M pixel cap", int64(cfgDec.Width)*int64(cfgDec.Height))
	}
}
