package models

import (
	"slices"
	"strings"
	"testing"

	"mahresources/constants"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openPreviewIndexTestDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+name+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	if err := db.AutoMigrate(&Preview{}); err != nil {
		t.Fatalf("automigrate preview: %v", err)
	}
	return db
}

func previewIndexNames(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	var names []string
	if err := db.Raw("SELECT name FROM pragma_index_list('previews')").Scan(&names).Error; err != nil {
		t.Fatalf("list previews indexes: %v", err)
	}
	return names
}

func previewIndexColumns(t *testing.T, db *gorm.DB, indexName string) []string {
	t.Helper()
	var columns []string
	if err := db.Raw("SELECT name FROM pragma_index_info(?) ORDER BY seqno", indexName).Scan(&columns).Error; err != nil {
		t.Fatalf("inspect %s columns: %v", indexName, err)
	}
	return columns
}

func TestPreviewIndexes_FreshSQLiteSchema(t *testing.T) {
	db := openPreviewIndexTestDB(t, "preview_indexes_fresh")

	// AutoMigrate itself must not build the preview index synchronously.
	if names := previewIndexNames(t, db); slices.Contains(names, "idx_preview_resource_dims") || slices.Contains(names, obsoletePreviewLookupIndex) {
		t.Fatalf("AutoMigrate should not create preview lookup indexes directly, got %v", names)
	}

	for _, pass := range []string{"first pass", "second pass"} {
		if err := EnsurePreviewIndexes(db); err != nil {
			t.Fatalf("%s: EnsurePreviewIndexes: %v", pass, err)
		}
		cols := previewIndexColumns(t, db, "idx_preview_resource_dims")
		if want := []string{"resource_id", "width", "height"}; !slices.Equal(cols, want) {
			t.Fatalf("%s: idx_preview_resource_dims columns = %v, want %v", pass, cols, want)
		}
		var flags struct{ Unique, Partial int }
		if err := db.Raw(`SELECT "unique" AS "unique", partial FROM pragma_index_list('previews') WHERE name = 'idx_preview_resource_dims'`).Scan(&flags).Error; err != nil {
			t.Fatalf("%s: inspect flags: %v", pass, err)
		}
		if flags.Unique != 0 || flags.Partial != 0 {
			t.Fatalf("%s: expected plain index, got unique=%d partial=%d", pass, flags.Unique, flags.Partial)
		}
	}

	// Verify SQLite uses idx_preview_resource_dims for both per-resource lookups
	// and exact (resource_id, width, height) lookups.
	byResourcePlan := explainPlan(t, db, "SELECT id, width, height FROM previews WHERE resource_id = ?", 42)
	if !strings.Contains(byResourcePlan, "idx_preview_resource_dims") {
		t.Fatalf("per-resource lookup should use idx_preview_resource_dims, got:\n%s", byResourcePlan)
	}
	exactPlan := explainPlan(t, db, "SELECT * FROM previews WHERE resource_id = ? AND width = ? AND height = ?", 42, 300, 200)
	if !strings.Contains(exactPlan, "idx_preview_resource_dims") {
		t.Fatalf("exact preview lookup should use idx_preview_resource_dims, got:\n%s", exactPlan)
	}
}

func TestPreviewIndexes_UpgradeDropsObsoleteLookupIndexAndIsIdempotent(t *testing.T) {
	db := openPreviewIndexTestDB(t, "preview_indexes_upgrade")

	// Simulate an existing installation that has the legacy (width, height,
	// resource_id) idx_preview_lookup index.
	if err := db.Exec("CREATE INDEX idx_preview_lookup ON previews (width, height, resource_id)").Error; err != nil {
		t.Fatalf("create legacy index: %v", err)
	}
	if !slices.Contains(previewIndexNames(t, db), obsoletePreviewLookupIndex) {
		t.Fatal("expected legacy idx_preview_lookup to exist before upgrade")
	}

	for _, pass := range []string{"upgrade pass", "idempotent re-run"} {
		if err := EnsurePreviewIndexes(db); err != nil {
			t.Fatalf("%s: EnsurePreviewIndexes: %v", pass, err)
		}
		names := previewIndexNames(t, db)
		if !slices.Contains(names, "idx_preview_resource_dims") {
			t.Fatalf("%s: missing idx_preview_resource_dims in %v", pass, names)
		}
		if slices.Contains(names, obsoletePreviewLookupIndex) {
			t.Fatalf("%s: legacy %s should have been dropped, still present in %v", pass, obsoletePreviewLookupIndex, names)
		}
		cols := previewIndexColumns(t, db, "idx_preview_resource_dims")
		if want := []string{"resource_id", "width", "height"}; !slices.Equal(cols, want) {
			t.Fatalf("%s: idx_preview_resource_dims columns = %v, want %v", pass, cols, want)
		}
	}
}

func TestPreviewIndexes_RepairsMalformedIndexAndKeepsObsoleteUntilValid(t *testing.T) {
	db := openPreviewIndexTestDB(t, "preview_indexes_repair")

	// With only the legacy index present, the obsolete-drop step must refuse to
	// drop idx_preview_lookup because idx_preview_resource_dims is not yet built.
	if err := db.Exec("CREATE INDEX idx_preview_lookup ON previews (width, height, resource_id)").Error; err != nil {
		t.Fatalf("create legacy index: %v", err)
	}
	if err := dropObsoleteSQLitePreviewIndex(db); err == nil {
		t.Fatal("expected dropObsoleteSQLitePreviewIndex to fail when idx_preview_resource_dims is missing")
	}
	if !slices.Contains(previewIndexNames(t, db), obsoletePreviewLookupIndex) {
		t.Fatal("idx_preview_lookup must not be dropped when idx_preview_resource_dims is missing")
	}

	// Wrong column order or partial under idx_preview_resource_dims must
	// be rebuilt to the plain (resource_id, width, height) index and drop legacy.
	for _, wrong := range []string{
		"CREATE INDEX idx_preview_resource_dims ON previews (width, height, resource_id)",
		"CREATE INDEX idx_preview_resource_dims ON previews (resource_id, width, height) WHERE width > 0",
	} {
		if err := db.Exec("DROP INDEX IF EXISTS idx_preview_resource_dims").Error; err != nil {
			t.Fatalf("drop index: %v", err)
		}
		if err := db.Exec(wrong).Error; err != nil {
			t.Fatalf("create wrong index %q: %v", wrong, err)
		}
		if err := db.Exec("CREATE INDEX IF NOT EXISTS idx_preview_lookup ON previews (width, height, resource_id)").Error; err != nil {
			t.Fatalf("create legacy index: %v", err)
		}

		if err := EnsurePreviewIndexes(db); err != nil {
			t.Fatalf("EnsurePreviewIndexes after %q: %v", wrong, err)
		}
		ok, err := sqlitePlainIndexMatches(db, previewIndexes[0])
		if err != nil {
			t.Fatalf("sqlitePlainIndexMatches after %q: %v", wrong, err)
		}
		if !ok {
			t.Fatalf("after %q, idx_preview_resource_dims does not match expected plain shape", wrong)
		}
		if slices.Contains(previewIndexNames(t, db), obsoletePreviewLookupIndex) {
			t.Fatalf("after %q, legacy %s was not dropped", wrong, obsoletePreviewLookupIndex)
		}
	}

	// A valid UNIQUE index under idx_preview_resource_dims must NOT be silently
	// dropped by EnsurePreviewIndexes, and legacy idx_preview_lookup must remain
	// intact when replacement is refused.
	if err := db.Exec("DROP INDEX IF EXISTS idx_preview_resource_dims").Error; err != nil {
		t.Fatalf("drop index: %v", err)
	}
	if err := db.Exec("CREATE UNIQUE INDEX idx_preview_resource_dims ON previews (resource_id, width, height)").Error; err != nil {
		t.Fatalf("create unique index: %v", err)
	}
	if err := db.Exec("CREATE INDEX IF NOT EXISTS idx_preview_lookup ON previews (width, height, resource_id)").Error; err != nil {
		t.Fatalf("create legacy index: %v", err)
	}
	if err := EnsurePreviewIndexes(db); err == nil {
		t.Fatal("expected EnsurePreviewIndexes to refuse replacing a valid UNIQUE index")
	}
	if !slices.Contains(previewIndexNames(t, db), obsoletePreviewLookupIndex) {
		t.Fatal("idx_preview_lookup must not be dropped when EnsurePreviewIndexes refuses replacement")
	}
}

func TestPreviewIndexes_PostgresDefinitionMatchingAndDistinctLockKey(t *testing.T) {
	target := previewIndexes[0]

	for _, valid := range []string{
		`CREATE INDEX idx_preview_resource_dims ON public.previews USING btree (resource_id, width, height)`,
		`CREATE INDEX idx_preview_resource_dims ON "my library".previews USING btree (resource_id, width, height)`,
	} {
		if !target.definitionMatches(valid) {
			t.Errorf("valid Postgres definition was rejected: %s", valid)
		}
	}

	for _, invalid := range []string{
		`CREATE INDEX idx_preview_resource_dims ON public.previews USING btree (width, height, resource_id)`,
		`CREATE INDEX idx_preview_resource_dims ON public.previews USING hash (resource_id, width, height)`,
		`CREATE INDEX idx_preview_resource_dims ON public.previews USING btree (resource_id, width, height) WHERE (width > 0)`,
		`CREATE INDEX idx_preview_resource_dims ON public.previews USING btree (resource_id, width)`,
	} {
		if target.definitionMatches(invalid) {
			t.Errorf("invalid Postgres definition was accepted: %s", invalid)
		}
	}

	for name, other := range map[string]int64{
		"ResourceTableIndexBuildLockKey": constants.ResourceTableIndexBuildLockKey,
		"jobFilterIndexLockKey":          jobFilterIndexLockKey,
		"similarityDistanceIndexLockKey": similarityDistanceIndexLockKey,
		"relationIncomingIndexLockKey":   relationIncomingIndexLockKey,
	} {
		if previewIndexLockKey == other {
			t.Fatalf("previewIndexLockKey (%#x) collides with %s", previewIndexLockKey, name)
		}
	}
}
