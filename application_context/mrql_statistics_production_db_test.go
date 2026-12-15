package application_context

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jmoiron/sqlx"

	"mahresources/constants"
	"mahresources/models"
	"mahresources/mrql"
)

// A context built on the production connection (CreateDatabaseConnection on a
// temp SQLite file: its PRAGMAs, its transaction wrapper and its driver) answers
// a statistics query. The other harnesses open the test driver by hand, so this
// is the one that proves the production driver carries the functions.
func TestMRQLStatisticsOnProductionConnection(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "stats.db")
	db, _, err := models.CreateDatabaseConnection(constants.DbTypeSqlite, dsn, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&models.Category{}, &models.ResourceCategory{}, &models.NoteType{}, &models.TemplateRevision{}, &models.Group{}, &models.Resource{}, &models.Note{}); err != nil {
		t.Fatal(err)
	}
	ctx := NewMahresourcesContext(nil, db, sqlx.NewDb(sqlDB, "sqlite3"), &MahresourcesConfig{DbType: constants.DbTypeSqlite})
	if err := db.Create(&models.ResourceCategory{ID: 1, Name: "default"}).Error; err != nil {
		t.Fatal(err)
	}
	for i, size := range []int64{10, 20, 30, 40} {
		r := &models.Resource{Name: "r" + string(rune('a'+i)), ResourceCategoryId: 1, FileSize: size, ContentType: "image/png"}
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}

	parsed, err := mrql.Parse(`type = "resource" MEDIAN(fileSize) STDDEV_POP(fileSize)`)
	if err == nil {
		err = mrql.Validate(parsed)
	}
	if err != nil {
		t.Fatal(err)
	}
	res, err := ctx.ExecuteMRQLGrouped(context.Background(), parsed)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 || res.Rows[0]["median_fileSize"] != 25.0 {
		t.Fatalf("rows = %v, want median 25", res.Rows)
	}
}
