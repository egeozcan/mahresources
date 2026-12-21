//go:build postgres && json1 && fts5

package application_context

import (
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
)

func TestNamePrefixIndexAndPlan_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("ensure resource list indexes: %v", err)
	}
	// Idempotent second pass.
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("second ensure pass: %v", err)
	}

	// Verify idx_resources_name_prefix exists with text_pattern_ops.
	var def string
	if err := db.Raw(`SELECT pg_get_indexdef(c.oid) FROM pg_class c WHERE c.relname = 'idx_resources_name_prefix'`).Scan(&def).Error; err != nil {
		t.Fatalf("inspect index def: %v", err)
	}
	if !strings.Contains(def, "USING btree (name text_pattern_ops)") {
		t.Fatalf("idx_resources_name_prefix def = %q, want USING btree (name text_pattern_ops)", def)
	}

	// Repair pass replaces a wrong-opclass index under the same name.
	if err := db.Exec("DROP INDEX idx_resources_name_prefix").Error; err != nil {
		t.Fatalf("drop index: %v", err)
	}
	if err := db.Exec("CREATE INDEX idx_resources_name_prefix ON resources (name)").Error; err != nil {
		t.Fatalf("create wrong index: %v", err)
	}
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("repair pass: %v", err)
	}
	def = ""
	if err := db.Raw(`SELECT pg_get_indexdef(c.oid) FROM pg_class c WHERE c.relname = 'idx_resources_name_prefix'`).Scan(&def).Error; err != nil {
		t.Fatalf("inspect repaired index def: %v", err)
	}
	if !strings.Contains(def, "USING btree (name text_pattern_ops)") {
		t.Fatalf("repaired idx_resources_name_prefix def = %q, want USING btree (name text_pattern_ops)", def)
	}

	// Seed 20k rows across many prefixes plus 25 under /foo/bar/ and ANALYZE.
	seeds := []string{
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 SELECT '/bucket-' || (g % 500) || '/dir-' || (g % 20) || '/file-' || g || '.jpg', 1, now() - (g || ' seconds')::interval, now(), 'h' || g
		 FROM generate_series(1, 20000) g`,
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 SELECT '/foo/bar/fizz/buzz/' || g || '.jpg', 1, now() - (g || ' seconds')::interval, now(), 'fb' || g
		 FROM generate_series(1, 25) g`,
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 VALUES ('/foo/bar0/excluded.jpg', 1, now(), now(), 'ex0'),
		        ('/foo/bar', 1, now(), now(), 'ex1'),
		        ('/FOO/bar/excluded.jpg', 1, now(), now(), 'ex2'),
		        ('/foo/100%_a/literal.jpg', 1, now(), now(), 'lit1'),
		        ('/foo/1000Xa/wildcard.jpg', 1, now(), now(), 'lit2')`,
		"ANALYZE resources",
	}
	for _, stmt := range seeds {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	q := &query_models.ResourceSearchQuery{NamePrefix: "/foo/bar/"}
	listSQL := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		var dest []models.Resource
		return tx.Model(&models.Resource{}).
			Scopes(database_scopes.ResourceQuery(q, false, db, database_scopes.Visibility{})).
			Limit(50).Find(&dest)
	})
	countSQL := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		var n int64
		return tx.Model(&models.Resource{}).
			Scopes(database_scopes.ResourceQuery(q, true, db, database_scopes.Visibility{})).
			Count(&n)
	})

	for label, sql := range map[string]string{"list page": listSQL, "count": countSQL} {
		var lines []string
		if err := db.Raw("EXPLAIN " + sql).Scan(&lines).Error; err != nil {
			t.Fatalf("explain %s: %v", label, err)
		}
		plan := strings.Join(lines, "\n")
		if !strings.Contains(plan, "idx_resources_name_prefix") || strings.Contains(plan, "Seq Scan") {
			t.Errorf("%s does not use idx_resources_name_prefix:\n%s", label, plan)
		}
	}

	count, err := ctx.GetResourceCount(q)
	if err != nil {
		t.Fatalf("GetResourceCount: %v", err)
	}
	if count != 25 {
		t.Fatalf("GetResourceCount(/foo/bar/) = %d, want 25", count)
	}

	// LIKE wildcards match literally on Postgres too.
	literalRes, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{NamePrefix: "/foo/100%_a/"})
	if err != nil {
		t.Fatalf("GetResources literal wildcard: %v", err)
	}
	var gotNames []string
	for _, r := range literalRes {
		gotNames = append(gotNames, r.Name)
	}
	if !slices.Equal(gotNames, []string{"/foo/100%_a/literal.jpg"}) {
		t.Fatalf("wildcard prefix returned %v, want [/foo/100%%_a/literal.jpg]", gotNames)
	}
}
