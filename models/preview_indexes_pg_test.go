//go:build postgres

package models

import (
	"context"
	"flag"
	"fmt"
	"math/rand"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	pgmodule "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
	pgdriver "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// models/ cannot import internal/testpgutil (enforced by internal/arch/layering_test.go),
// so this file manages its own Postgres testcontainer following the exact same
// TestMain + ListingOnly + per-test database convention.
type modelsPGContainer struct {
	tc       *pgmodule.PostgresContainer
	adminDSN string
}

var modelsPG *modelsPGContainer

func modelsListingOnly() bool {
	if !flag.Parsed() {
		flag.Parse()
	}
	f := flag.Lookup("test.list")
	return f != nil && f.Value.String() != ""
}

func TestMain(m *testing.M) {
	if modelsListingOnly() {
		os.Exit(m.Run())
	}
	ctx := context.Background()
	pgc, err := pgmodule.Run(ctx,
		"postgres:16-alpine",
		pgmodule.WithDatabase("test"),
		pgmodule.WithUsername("test"),
		pgmodule.WithPassword("test"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(30*time.Second),
		),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to start postgres container: %v\n", err)
		os.Exit(1)
	}
	dsn, err := pgc.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		_ = pgc.Terminate(ctx)
		fmt.Fprintf(os.Stderr, "Failed to get postgres connection string: %v\n", err)
		os.Exit(1)
	}
	modelsPG = &modelsPGContainer{tc: pgc, adminDSN: dsn}

	code := m.Run()

	_ = pgc.Terminate(ctx)
	os.Exit(code)
}

func createModelsPGTestDB(t *testing.T) (*gorm.DB, string) {
	t.Helper()

	dbName := fmt.Sprintf("models_test_%d_%d", time.Now().UnixNano(), rand.Intn(100000))
	adminDB, err := gorm.Open(pgdriver.Open(modelsPG.adminDSN), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("connect admin DB: %v", err)
	}
	if err := adminDB.Exec("CREATE DATABASE " + dbName).Error; err != nil {
		t.Fatalf("create test DB %s: %v", dbName, err)
	}
	if sqlAdmin, err := adminDB.DB(); err == nil {
		_ = sqlAdmin.Close()
	}

	u, err := url.Parse(modelsPG.adminDSN)
	if err != nil {
		t.Fatalf("parse admin DSN: %v", err)
	}
	u.Path = "/" + dbName
	testDSN := u.String()

	db, err := gorm.Open(pgdriver.Open(testDSN), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		t.Fatalf("connect test DB %s: %v", dbName, err)
	}

	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		cleanupDB, err := gorm.Open(pgdriver.Open(modelsPG.adminDSN), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
		if err == nil {
			_ = cleanupDB.Exec("DROP DATABASE IF EXISTS " + dbName).Error
			if sqlCleanup, err := cleanupDB.DB(); err == nil {
				_ = sqlCleanup.Close()
			}
		}
	})

	if err := db.AutoMigrate(&Preview{}); err != nil {
		t.Fatalf("automigrate Preview: %v", err)
	}
	return db, testDSN
}

type pgIndexInfo struct {
	Exists  bool
	OID     uint32
	Valid   bool
	Unique  bool
	Def     string
	Columns []string
}

func inspectPostgresPreviewIndex(t *testing.T, db *gorm.DB, indexName string) pgIndexInfo {
	t.Helper()
	var rows []struct {
		OID    uint32 `gorm:"column:oid"`
		Valid  bool   `gorm:"column:valid"`
		Unique bool   `gorm:"column:is_unique"`
		Def    string `gorm:"column:def"`
	}
	if err := db.Raw(`SELECT c.oid AS oid, i.indisvalid AS valid, i.indisunique AS is_unique, pg_get_indexdef(i.indexrelid) AS def
		FROM pg_class c
		JOIN pg_index i ON i.indexrelid = c.oid
		WHERE c.relname = ? AND i.indrelid = 'previews'::regclass`, indexName).Scan(&rows).Error; err != nil {
		t.Fatalf("inspect postgres index %s: %v", indexName, err)
	}
	if len(rows) == 0 {
		return pgIndexInfo{Exists: false}
	}
	if len(rows) > 1 {
		t.Fatalf("expected at most 1 index named %s on previews, got %d", indexName, len(rows))
	}

	var cols []string
	if err := db.Raw(`SELECT a.attname
		FROM pg_index i
		JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord) ON true
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
		WHERE i.indexrelid = ?
		ORDER BY k.ord`, rows[0].OID).Scan(&cols).Error; err != nil {
		t.Fatalf("inspect postgres index %s columns: %v", indexName, err)
	}

	return pgIndexInfo{
		Exists:  true,
		OID:     rows[0].OID,
		Valid:   rows[0].Valid,
		Unique:  rows[0].Unique,
		Def:     rows[0].Def,
		Columns: cols,
	}
}

func assertValidPreviewResourceDimsIndex(t *testing.T, db *gorm.DB, phase string) pgIndexInfo {
	t.Helper()
	info := inspectPostgresPreviewIndex(t, db, "idx_preview_resource_dims")
	if !info.Exists {
		t.Fatalf("%s: idx_preview_resource_dims does not exist", phase)
	}
	if !info.Valid {
		t.Fatalf("%s: idx_preview_resource_dims has indisvalid=false (%s)", phase, info.Def)
	}
	if info.Unique {
		t.Fatalf("%s: idx_preview_resource_dims should not be unique (%s)", phase, info.Def)
	}
	wantCols := []string{"resource_id", "width", "height"}
	if !slices.Equal(info.Columns, wantCols) {
		t.Fatalf("%s: idx_preview_resource_dims columns = %v, want %v (def: %s)", phase, info.Columns, wantCols, info.Def)
	}
	if !previewIndexes[0].definitionMatches(info.Def) || !strings.HasSuffix(info.Def, "USING btree (resource_id, width, height)") {
		t.Fatalf("%s: unexpected idx_preview_resource_dims definition: %s", phase, info.Def)
	}
	return info
}

func TestPreviewIndexes_PostgresUpgradeAndIdempotency(t *testing.T) {
	db, dsn := createModelsPGTestDB(t)

	// Build legacy idx_preview_lookup (width, height, resource_id).
	if err := db.Exec("CREATE INDEX idx_preview_lookup ON previews (width, height, resource_id)").Error; err != nil {
		t.Fatalf("create legacy idx_preview_lookup: %v", err)
	}
	if legacy := inspectPostgresPreviewIndex(t, db, obsoletePreviewLookupIndex); !legacy.Exists || !legacy.Valid {
		t.Fatalf("expected valid legacy idx_preview_lookup before upgrade, got %+v", legacy)
	}

	if err := EnsurePreviewIndexesOnOwnConnection(dsn); err != nil {
		t.Fatalf("first EnsurePreviewIndexesOnOwnConnection: %v", err)
	}
	first := assertValidPreviewResourceDimsIndex(t, db, "upgrade pass")
	if legacy := inspectPostgresPreviewIndex(t, db, obsoletePreviewLookupIndex); legacy.Exists {
		t.Fatalf("legacy %s should have been dropped after upgrade, still present: %+v", obsoletePreviewLookupIndex, legacy)
	}

	// Idempotent re-run must keep the existing valid index intact without rebuilding it.
	if err := EnsurePreviewIndexesOnOwnConnection(dsn); err != nil {
		t.Fatalf("second EnsurePreviewIndexesOnOwnConnection: %v", err)
	}
	second := assertValidPreviewResourceDimsIndex(t, db, "idempotent re-run")
	if second.OID != first.OID {
		t.Errorf("expected idempotent re-run to keep existing index OID %d, rebuilt as OID %d", first.OID, second.OID)
	}
	if legacy := inspectPostgresPreviewIndex(t, db, obsoletePreviewLookupIndex); legacy.Exists {
		t.Fatalf("legacy %s reappeared after idempotent re-run: %+v", obsoletePreviewLookupIndex, legacy)
	}
}

func TestPreviewIndexes_PostgresRecoversInvalidIndex(t *testing.T) {
	t.Run("InvalidIndexFromFailedConcurrentBuild", func(t *testing.T) {
		db, dsn := createModelsPGTestDB(t)

		// Seed duplicate (resource_id, width, height) rows and run a concurrent
		// UNIQUE build so PostgreSQL deterministically leaves idx_preview_resource_dims
		// in pg_index with indisvalid = false.
		resID := uint(42)
		for i := 0; i < 2; i++ {
			if err := db.Create(&Preview{
				Data:        []byte("jpeg"),
				Width:       200,
				Height:      150,
				ContentType: "image/jpeg",
				ResourceId:  &resID,
			}).Error; err != nil {
				t.Fatalf("insert duplicate preview %d: %v", i, err)
			}
		}
		if err := db.Exec("CREATE INDEX idx_preview_lookup ON previews (width, height, resource_id)").Error; err != nil {
			t.Fatalf("create legacy idx_preview_lookup: %v", err)
		}
		if err := db.Exec("CREATE UNIQUE INDEX CONCURRENTLY idx_preview_resource_dims ON previews (resource_id, width, height)").Error; err == nil {
			t.Fatal("expected duplicate concurrent unique build to fail and leave an invalid index")
		}

		invalid := inspectPostgresPreviewIndex(t, db, "idx_preview_resource_dims")
		if !invalid.Exists || invalid.Valid {
			t.Fatalf("fixture did not leave invalid idx_preview_resource_dims: %+v", invalid)
		}

		// Obsolete-drop must refuse to drop idx_preview_lookup while the new index is invalid.
		if err := dropObsoletePostgresPreviewIndex(db); err == nil {
			t.Fatal("expected dropObsoletePostgresPreviewIndex to fail while idx_preview_resource_dims is invalid")
		}
		if legacy := inspectPostgresPreviewIndex(t, db, obsoletePreviewLookupIndex); !legacy.Exists {
			t.Fatal("idx_preview_lookup must remain intact when idx_preview_resource_dims is invalid")
		}

		if err := EnsurePreviewIndexesOnOwnConnection(dsn); err != nil {
			t.Fatalf("EnsurePreviewIndexesOnOwnConnection recovery: %v", err)
		}
		assertValidPreviewResourceDimsIndex(t, db, "invalid-index recovery")
		if legacy := inspectPostgresPreviewIndex(t, db, obsoletePreviewLookupIndex); legacy.Exists {
			t.Fatalf("legacy %s should be dropped after valid replacement, still present: %+v", obsoletePreviewLookupIndex, legacy)
		}
	})

	t.Run("WrongColumnOrderReplacedBeforeDroppingLegacy", func(t *testing.T) {
		db, dsn := createModelsPGTestDB(t)

		if err := db.Exec("CREATE INDEX idx_preview_lookup ON previews (width, height, resource_id)").Error; err != nil {
			t.Fatalf("create legacy idx_preview_lookup: %v", err)
		}
		if err := db.Exec("CREATE INDEX idx_preview_resource_dims ON previews (width, height, resource_id)").Error; err != nil {
			t.Fatalf("create malformed idx_preview_resource_dims: %v", err)
		}

		if err := dropObsoletePostgresPreviewIndex(db); err == nil {
			t.Fatal("expected dropObsoletePostgresPreviewIndex to reject wrong column order")
		}
		if legacy := inspectPostgresPreviewIndex(t, db, obsoletePreviewLookupIndex); !legacy.Exists {
			t.Fatal("idx_preview_lookup must remain intact while idx_preview_resource_dims has wrong column order")
		}

		if err := EnsurePreviewIndexesOnOwnConnection(dsn); err != nil {
			t.Fatalf("EnsurePreviewIndexesOnOwnConnection wrong-order repair: %v", err)
		}
		assertValidPreviewResourceDimsIndex(t, db, "wrong-column-order repair")
		if legacy := inspectPostgresPreviewIndex(t, db, obsoletePreviewLookupIndex); legacy.Exists {
			t.Fatalf("legacy %s should be dropped after repair, still present: %+v", obsoletePreviewLookupIndex, legacy)
		}
	})
}
