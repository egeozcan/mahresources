//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/afero"
	pgdriver "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
)

func inspectPostgresIndexInfo(t *testing.T, db *gorm.DB, indexName string) (def, coll, keyCols string, relfilenode int64) {
	t.Helper()
	var row struct {
		Def         string
		Coll        string
		KeyCols     string
		Relfilenode int64
	}
	err := db.Raw(`
		SELECT pg_get_indexdef(i.indexrelid) AS def,
		       COALESCE((
		           SELECT string_agg(CASE WHEN col.oid IS NULL THEN '' ELSE cn.nspname || '.' || col.collname END, ',' ORDER BY k.ord)
		           FROM unnest(i.indcollation) WITH ORDINALITY AS k(colloid, ord)
		           LEFT JOIN pg_collation col ON col.oid = k.colloid
		           LEFT JOIN pg_namespace cn ON cn.oid = col.collnamespace
		           WHERE k.ord <= i.indnkeyatts
		       ), '') AS coll,
		       COALESCE((
		           SELECT string_agg(COALESCE(a.attname, ''), ',' ORDER BY k.ord)
		           FROM unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord)
		           LEFT JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
		           WHERE k.ord <= i.indnkeyatts
		       ), '') AS key_cols,
		       c.relfilenode::bigint AS relfilenode
		FROM pg_class c
		JOIN pg_index i ON i.indexrelid = c.oid
		WHERE c.relname = ?`, indexName).Scan(&row).Error
	if err != nil {
		t.Fatalf("inspect %s: %v", indexName, err)
	}
	return row.Def, row.Coll, row.KeyCols, row.Relfilenode
}

func formatPostgresLiteral(v any) string {
	switch x := v.(type) {
	case string:
		return "'" + strings.ReplaceAll(x, "'", "''") + "'"
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint:
		return strconv.FormatUint(uint64(x), 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case time.Time:
		return "'" + x.UTC().Format(time.RFC3339Nano) + "'::timestamptz"
	default:
		return "'" + strings.ReplaceAll(fmt.Sprint(x), "'", "''") + "'"
	}
}

// explainProductionListQuery extracts the exact verbatim SQL and bind arguments
// built by buildResourceListQuery (never a handwritten SQL copy) and runs
// EXPLAIN (ANALYZE, BUFFERS) via PREPARE / EXECUTE on conn so both auto and
// force_generic_plan exercise PostgreSQL's real planner on production SQL.
func explainProductionListQuery(t *testing.T, conn *gorm.DB, pinnedCtx *MahresourcesContext, stmtName string, offset, limit int, q *query_models.ResourceSearchQuery) string {
	t.Helper()
	listDB, err := pinnedCtx.buildResourceListQuery(offset, limit, q)
	if err != nil {
		t.Fatalf("buildResourceListQuery: %v", err)
	}
	stmt := listDB.Session(&gorm.Session{DryRun: true}).Find(&[]models.Resource{}).Statement
	if stmt.Error != nil {
		t.Fatalf("DryRun buildResourceListQuery: %v", stmt.Error)
	}
	prodSQL := stmt.SQL.String()
	prodVars := stmt.Vars

	if err := conn.Exec("PREPARE " + stmtName + " AS " + prodSQL).Error; err != nil {
		t.Fatalf("PREPARE %s failed: %v\nSQL:\n%s", stmtName, err, prodSQL)
	}
	defer conn.Exec("DEALLOCATE " + stmtName)

	formattedArgs := make([]string, len(prodVars))
	for i, v := range prodVars {
		formattedArgs[i] = formatPostgresLiteral(v)
	}
	execSQL := "EXPLAIN (ANALYZE, BUFFERS) EXECUTE " + stmtName
	if len(formattedArgs) > 0 {
		execSQL += "(" + strings.Join(formattedArgs, ", ") + ")"
	}
	var planLines []string
	if err := conn.Raw(execSQL).Scan(&planLines).Error; err != nil {
		t.Fatalf("EXPLAIN EXECUTE %s failed: %v\nSQL:\n%s\nArgs: %v", stmtName, err, prodSQL, prodVars)
	}
	return strings.Join(planLines, "\n")
}

var pgRowsRemovedRe = regexp.MustCompile(`Rows Removed by (?:Index Re)?Filter:\s*(\d+)`)

func totalRowsRemovedByFilter(plan string) int64 {
	var total int64
	for _, m := range pgRowsRemovedRe.FindAllStringSubmatch(plan, -1) {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			total += n
		}
	}
	return total
}

func TestNamePrefixIndexAndPlan_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("ensure resource list indexes: %v", err)
	}
	def, coll, keyCols, filenode1 := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
	if !strings.Contains(def, `USING btree (name COLLATE "C")`) || coll != "pg_catalog.C" || keyCols != "name" {
		t.Fatalf("idx_resources_name_prefix def=%q coll=%q keyCols=%q, want name COLLATE pg_catalog.\"C\"", def, coll, keyCols)
	}

	// Idempotent second pass does not rebuild the index.
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("second ensure pass: %v", err)
	}
	_, _, _, filenode2 := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
	if filenode1 != filenode2 {
		t.Fatalf("idempotent pass rebuilt idx_resources_name_prefix (relfilenode %d -> %d)", filenode1, filenode2)
	}

	// Repair pass replaces a bare (default-collation) index and a legacy
	// text_pattern_ops index under the same name.
	for _, wrong := range []string{
		"CREATE INDEX idx_resources_name_prefix ON resources (name)",
		"CREATE INDEX idx_resources_name_prefix ON resources (name text_pattern_ops)",
	} {
		if err := db.Exec("DROP INDEX idx_resources_name_prefix").Error; err != nil {
			t.Fatalf("drop index: %v", err)
		}
		if err := db.Exec(wrong).Error; err != nil {
			t.Fatalf("create wrong index %q: %v", wrong, err)
		}
		if err := models.EnsureResourceListIndexes(db); err != nil {
			t.Fatalf("repair pass after %q: %v", wrong, err)
		}
		def, coll, keyCols, _ = inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
		if !strings.Contains(def, `USING btree (name COLLATE "C")`) || coll != "pg_catalog.C" || keyCols != "name" {
			t.Fatalf("repaired idx_resources_name_prefix after %q: def=%q coll=%q keyCols=%q", wrong, def, coll, keyCols)
		}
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
	countSQL := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		var n int64
		return tx.Model(&models.Resource{}).
			Scopes(database_scopes.ResourceQuery(q, true, db, database_scopes.Visibility{})).
			Count(&n)
	})
	var countPlanLines []string
	if err := db.Raw("EXPLAIN " + countSQL).Scan(&countPlanLines).Error; err != nil {
		t.Fatalf("explain count: %v", err)
	}
	countPlan := strings.Join(countPlanLines, "\n")
	if !strings.Contains(countPlan, "idx_resources_name_prefix") || strings.Contains(countPlan, "Seq Scan") {
		t.Errorf("count does not use idx_resources_name_prefix:\n%s", countPlan)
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

// R2-6: When a table has both `name` and `"Name"` columns and
// idx_resources_name_prefix mistakenly indexes `"Name" COLLATE "C"`,
// EnsureResourceListIndexes must detect the wrong catalog attname and repair
// the index onto `name COLLATE "C"`.
func TestNamePrefixIndex_WrongQuotedColumn_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	for _, stmt := range []string{
		`ALTER TABLE resources ADD COLUMN "Name" text`,
		`DROP INDEX IF EXISTS idx_resources_name_prefix`,
		`CREATE INDEX idx_resources_name_prefix ON resources ("Name" COLLATE "C")`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup %q: %v", stmt, err)
		}
	}

	_, _, beforeCols, beforeNode := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
	if beforeCols != "Name" {
		t.Fatalf("setup expected key column \"Name\", got %q", beforeCols)
	}

	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}
	def, coll, afterCols, afterNode := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
	if afterCols != "name" || coll != "pg_catalog.C" || !strings.Contains(def, `USING btree (name COLLATE "C")`) {
		t.Fatalf("wrong quoted column was not repaired: def=%q coll=%q keyCols=%q", def, coll, afterCols)
	}
	if afterNode == beforeNode {
		t.Fatalf("expected index rebuild (relfilenode stayed %d)", afterNode)
	}

	// Second pass is idempotent once repaired.
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("second EnsureResourceListIndexes: %v", err)
	}
	_, _, _, secondNode := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
	if secondNode != afterNode {
		t.Fatalf("second pass needlessly rebuilt repaired index (%d -> %d)", afterNode, secondNode)
	}
}

// R1-14: When the name column already has COLLATE "C" and no equivalent index
// exists yet, Postgres omits `COLLATE "C"` from pg_get_indexdef and prints
// `USING btree (name)`. EnsureResourceListIndexes must recognize
// idx_resources_name_prefix via pg_index.indcollation without dropping and
// rebuilding it on every pass.
func TestNamePrefixIndex_ColumnDefaultCollateC_Idempotent_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	for _, stmt := range []string{
		`DROP INDEX IF EXISTS idx_resources_lower_name`,
		`DROP INDEX IF EXISTS idx_resources_name`,
		`ALTER TABLE resources ALTER COLUMN name TYPE text COLLATE "C"`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup %q: %v", stmt, err)
		}
	}
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("first EnsureResourceListIndexes: %v", err)
	}
	def, coll, keyCols, filenode1 := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
	t.Logf("COLLATE C column index def=%q coll=%q keyCols=%q", def, coll, keyCols)
	if !strings.HasSuffix(def, "USING btree (name)") {
		t.Fatalf("expected pg_get_indexdef to omit redundant COLLATE \"C\" on a COLLATE \"C\" column, got %q", def)
	}
	if coll != "pg_catalog.C" || keyCols != "name" {
		t.Fatalf("expected coll=pg_catalog.C keyCols=name, got coll=%q keyCols=%q", coll, keyCols)
	}

	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("second EnsureResourceListIndexes: %v", err)
	}
	_, _, _, filenode2 := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
	if filenode1 != filenode2 {
		t.Fatalf("second pass needlessly rebuilt index on COLLATE \"C\" column (%d -> %d)", filenode1, filenode2)
	}
}

// R4-11: When resources.name already has COLLATE "C" and an equivalent valid
// non-partial B-tree index (idx_resources_name) already exists,
// EnsureResourceListIndexes must NOT create a redundant
// idx_resources_name_prefix, and prefix queries must seek idx_resources_name.
func TestNamePrefixIndex_SkipsRedundantWhenExistingNameIndexIsCollateC_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	for _, stmt := range []string{
		`DROP INDEX IF EXISTS idx_resources_lower_name`,
		`DROP INDEX IF EXISTS idx_resources_name_prefix`,
		`ALTER TABLE resources ALTER COLUMN name TYPE text COLLATE "C"`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup %q: %v", stmt, err)
		}
	}

	// Verify idx_resources_name exists with COLLATE pg_catalog."C".
	nameDef, nameColl, nameCols, _ := inspectPostgresIndexInfo(t, db, "idx_resources_name")
	if nameColl != "pg_catalog.C" || nameCols != "name" {
		t.Fatalf("expected idx_resources_name on COLLATE pg_catalog.C column, got def=%q coll=%q keyCols=%q", nameDef, nameColl, nameCols)
	}

	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	// idx_resources_name_prefix MUST NOT be redundantly created.
	var prefixCount int64
	if err := db.Raw(`SELECT count(*) FROM pg_class WHERE relkind = 'i' AND relname = 'idx_resources_name_prefix'`).Scan(&prefixCount).Error; err != nil {
		t.Fatalf("check idx_resources_name_prefix existence: %v", err)
	}
	if prefixCount != 0 {
		t.Fatalf("EnsureResourceListIndexes redundantly created idx_resources_name_prefix when idx_resources_name already covers (name COLLATE \"C\")")
	}

	// Seed rows + ANALYZE and verify exact production prefix query uses idx_resources_name.
	for _, stmt := range []string{
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 SELECT '/noise-' || (g % 400) || '/item-' || g || '.jpg', 1, now() - (g || ' seconds')::interval, now(), 'r411-' || g
		 FROM generate_series(1, 10000) g`,
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 VALUES ('/target/dir/a.jpg', 1, now() - interval '5 years', now(), 'r411-a'),
		        ('/TARGET/dir/b.jpg', 1, now() - interval '5 years', now(), 'r411-b')`,
		`ANALYZE resources`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	got, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{NamePrefix: "/target/dir/"})
	if err != nil {
		t.Fatalf("GetResources: %v", err)
	}
	if len(got) != 1 || got[0].Name != "/target/dir/a.jpg" {
		t.Fatalf("GetResources returned %+v, want [/target/dir/a.jpg]", got)
	}

	err = db.Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{})
		pinned := *ctx
		pinned.db = conn
		plan := explainProductionListQuery(t, conn, &pinned, "np_r411_reuse", 0, 50, &query_models.ResourceSearchQuery{NamePrefix: "/target/dir/"})
		t.Logf("[R4-11] EXPLAIN ANALYZE reusing idx_resources_name:\n%s", plan)
		if !strings.Contains(plan, "idx_resources_name") {
			t.Fatalf("prefix query did not use existing idx_resources_name:\n%s", plan)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("connection block: %v", err)
	}
}

// R1-14: On a table whose name column uses a nondeterministic ICU collation
// (where text_pattern_ops fails), COLLATE "C" index creation and exact-case
// prefix queries both succeed and use idx_resources_name_prefix.
func TestNamePrefixIndex_NondeterministicICUCollation_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	for _, stmt := range []string{
		`CREATE COLLATION nd_ci (provider = icu, locale = 'und-u-ks-level2', deterministic = false)`,
		`DROP INDEX IF EXISTS idx_resources_lower_name`,
		`DROP INDEX IF EXISTS idx_resources_name`,
		`ALTER TABLE resources ALTER COLUMN name TYPE text COLLATE nd_ci`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup %q: %v", stmt, err)
		}
	}

	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes failed on nondeterministic ICU column: %v", err)
	}
	def, coll, keyCols, filenode1 := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
	if !strings.Contains(def, `USING btree (name COLLATE "C")`) || coll != "pg_catalog.C" || keyCols != "name" {
		t.Fatalf("idx_resources_name_prefix on ICU column: def=%q coll=%q keyCols=%q", def, coll, keyCols)
	}
	// Idempotent second pass.
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("second EnsureResourceListIndexes on ICU column: %v", err)
	}
	_, _, _, filenode2 := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
	if filenode1 != filenode2 {
		t.Fatalf("second pass rebuilt index on ICU column (%d -> %d)", filenode1, filenode2)
	}

	for _, stmt := range []string{
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 SELECT '/noise-' || (g % 400) || '/item-' || g || '.jpg', 1, now() - (g || ' seconds')::interval, now(), 'n' || g
		 FROM generate_series(1, 10000) g`,
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 VALUES ('/foo/bar/exact.jpg', 1, now() - interval '5 years', now(), 'e1'),
		        ('/FOO/bar/upper.jpg', 1, now() - interval '5 years', now(), 'e2'),
		        ('/foo/BAR/mixed.jpg', 1, now() - interval '5 years', now(), 'e3'),
		        ('/foo/bar0/after.jpg', 1, now() - interval '5 years', now(), 'e4')`,
		`ANALYZE resources`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	// Verify exact-case matching despite the column's case-insensitive ICU collation.
	res, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{NamePrefix: "/foo/bar/"})
	if err != nil {
		t.Fatalf("GetResources on ICU column: %v", err)
	}
	if len(res) != 1 || res[0].Name != "/foo/bar/exact.jpg" {
		names := make([]string, len(res))
		for i, r := range res {
			names[i] = r.Name
		}
		t.Fatalf("exact-case prefix on ICU column returned %v, want [/foo/bar/exact.jpg]", names)
	}
	cnt, err := ctx.GetResourceCount(&query_models.ResourceSearchQuery{NamePrefix: "/foo/bar/"})
	if err != nil {
		t.Fatalf("GetResourceCount on ICU column: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("GetResourceCount on ICU column = %d, want 1", cnt)
	}

	// Explain the exact production list query on the ICU column.
	err = db.Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{})
		pinned := *ctx
		pinned.db = conn
		plan := explainProductionListQuery(t, conn, &pinned, "np_icu_prod", 0, 50, &query_models.ResourceSearchQuery{NamePrefix: "/foo/bar/"})
		t.Logf("ICU production query EXPLAIN ANALYZE:\n%s", plan)
		if !strings.Contains(plan, "idx_resources_name_prefix") {
			t.Fatalf("production prefix query on ICU column did not use idx_resources_name_prefix:\n%s", plan)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("connection block: %v", err)
	}
}

// R2-3: Pagination with tied created_at timestamps must return every matching
// resource exactly once across pages with zero duplicates and zero omissions.
func TestNamePrefixPaginationTiedTimestamps_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	// Seed 200 matching resources across 3 identical timestamp groups, plus
	// 500 newer non-matching rows so both fast-path and fallback paths stay tested.
	stamps := []time.Time{
		time.Date(2025, 6, 1, 10, 0, 0, 0, time.UTC),
		time.Date(2025, 6, 2, 10, 0, 0, 0, time.UTC),
		time.Date(2025, 6, 3, 10, 0, 0, 0, time.UTC),
	}
	if err := db.Exec(`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		SELECT '/noise/' || g || '.jpg', 1, now() - (g || ' seconds')::interval, now(), 'noise' || g
		FROM generate_series(1, 500) g`).Error; err != nil {
		t.Fatalf("seed noise: %v", err)
	}

	expectedIDs := make(map[uint]bool, 200)
	for i := 0; i < 200; i++ {
		r := models.Resource{
			Name:               fmt.Sprintf("/tied/item-%03d.jpg", i),
			ResourceCategoryId: 1,
			CreatedAt:          stamps[i%len(stamps)],
		}
		if err := db.Create(&r).Error; err != nil {
			t.Fatalf("seed tied %d: %v", i, err)
		}
		expectedIDs[r.ID] = true
	}

	seen := make(map[uint]bool, 200)
	var prevCreatedAt time.Time
	var prevID uint
	hasPrev := false

	for page := 0; page < 4; page++ {
		got, err := ctx.GetResources(page*50, 50, &query_models.ResourceSearchQuery{
			NamePrefix: "/tied/",
		})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if len(got) != 50 {
			t.Fatalf("page %d returned %d rows, want 50", page, len(got))
		}
		for _, r := range got {
			if seen[r.ID] {
				t.Fatalf("duplicate resource ID %d on page %d", r.ID, page)
			}
			seen[r.ID] = true
			if hasPrev {
				if r.CreatedAt.After(prevCreatedAt) || (r.CreatedAt.Equal(prevCreatedAt) && r.ID >= prevID) {
					t.Fatalf("out-of-order row on page %d: (%v, %d) after (%v, %d)", page, r.CreatedAt, r.ID, prevCreatedAt, prevID)
				}
			}
			prevCreatedAt = r.CreatedAt
			prevID = r.ID
			hasPrev = true
		}
	}
	if len(seen) != len(expectedIDs) {
		t.Fatalf("paged %d distinct IDs across 4 pages of 50, want %d", len(seen), len(expectedIDs))
	}
	extra, err := ctx.GetResources(200, 50, &query_models.ResourceSearchQuery{NamePrefix: "/tied/"})
	if err != nil {
		t.Fatalf("page 5: %v", err)
	}
	if len(extra) != 0 {
		t.Fatalf("page 5 returned %d rows, want 0", len(extra))
	}
}

// R2-1: Single-statement execution prevents inconsistent READ COMMITTED reads
// across concurrent atomic renames. While a writer repeatedly swaps resource A
// out of /swap/ and resource B into /swap/ in a single transaction, every
// concurrent GetResources(/swap/) call must see exactly 1 matching row (never 0
// and never 2) and must issue only a single SELECT against resources.
func TestNamePrefixAtomicSwapSingleSnapshot_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	resA := &models.Resource{Name: "/swap/a.jpg", ResourceCategoryId: 1}
	resB := &models.Resource{Name: "/other/b.jpg", ResourceCategoryId: 1}
	if err := db.Create(resA).Error; err != nil {
		t.Fatalf("create A: %v", err)
	}
	if err := db.Create(resB).Error; err != nil {
		t.Fatalf("create B: %v", err)
	}

	// First verify structurally that GetResources issues only ONE SQL query
	// touching the resources table (plus association preloads on other tables).
	var resourceQueries atomic.Int64
	const cbName = "test:count_resource_selects"
	if err := db.Callback().Query().After("gorm:query").Register(cbName, func(tx *gorm.DB) {
		if tx.DryRun {
			return
		}
		sql := tx.Statement.SQL.String()
		if strings.Contains(sql, "FROM resources") || strings.Contains(sql, `FROM "resources"`) {
			resourceQueries.Add(1)
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	defer func() { _ = db.Callback().Query().Remove(cbName) }()

	gotOnce, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{NamePrefix: "/swap/"})
	if err != nil {
		t.Fatalf("single GetResources: %v", err)
	}
	if len(gotOnce) != 1 || gotOnce[0].ID != resA.ID {
		t.Fatalf("initial GetResources = %+v, want [A=%d]", gotOnce, resA.ID)
	}
	if n := resourceQueries.Load(); n != 1 {
		t.Fatalf("GetResources executed %d queries reading resources, want exactly 1", n)
	}
	_ = db.Callback().Query().Remove(cbName)

	// Concurrently swap A and B in single atomic transactions on a separate
	// connection while readers continuously run GetResources(/swap/).
	stopCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var writerErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		toggle := false
		for stopCtx.Err() == nil {
			var nameA, nameB string
			if toggle {
				nameA, nameB = "/swap/a.jpg", "/other/b.jpg"
			} else {
				nameA, nameB = "/other/a.jpg", "/swap/b.jpg"
			}
			toggle = !toggle
			err := db.Transaction(func(tx *gorm.DB) error {
				return tx.Exec(
					`UPDATE resources SET name = CASE WHEN id = ? THEN ? ELSE ? END WHERE id IN (?, ?)`,
					resA.ID, nameA, nameB, resA.ID, resB.ID,
				).Error
			})
			if err != nil {
				writerErr = err
				cancel()
				return
			}
		}
	}()

	var sawA, sawB bool
	for i := 0; i < 300 && stopCtx.Err() == nil; i++ {
		got, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{NamePrefix: "/swap/"})
		if err != nil {
			cancel()
			wg.Wait()
			t.Fatalf("concurrent GetResources iter %d: %v", i, err)
		}
		if len(got) != 1 {
			cancel()
			wg.Wait()
			t.Fatalf("inconsistent snapshot on iter %d: got %d rows (%+v), want exactly 1", i, len(got), got)
		}
		if got[0].ID == resA.ID {
			sawA = true
		} else if got[0].ID == resB.ID {
			sawB = true
		}
	}
	cancel()
	wg.Wait()
	if writerErr != nil {
		t.Fatalf("writer failed: %v", writerErr)
	}
	t.Logf("300 concurrent reads during atomic swaps: zero inconsistent snapshots (sawA=%v sawB=%v)", sawA, sawB)
}

// R2-2 & R2-4: On a 305k-row Postgres 16 table with:
//   - 150,000 recent '/' rows (broad prefix = ~50% of table)
//   - 150,000 recent 'z' rows
//   - 25 OLD '/foo/bar/' rows (10 years ago)
//   - 5,001 OLD '/old-5001/' rows (9 years ago — crosses the old 5,000 probe cutoff!)
//   - 15 OLD '/combo/' rows owned by a dedicated owner group
//
// Verify that under BOTH plan_cache_mode=auto AND force_generic_plan, EXPLAIN
// (ANALYZE, BUFFERS) on the EXACT production SQL built by buildResourceListQuery
// bounds work for selective (25 old), threshold-crossing (5,001 old), broad
// ('/'), and combined-filter queries without scanning 300k newer rows.
func TestNamePrefixSelectiveVsBroadPlan_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	comboOwner := &models.Group{Name: "combo-owner"}
	if err := db.Create(comboOwner).Error; err != nil {
		t.Fatalf("create comboOwner: %v", err)
	}

	for _, stmt := range []string{
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 SELECT '/bucket-' || (g % 1000) || '/dir-' || (g % 30) || '/file-' || g || '.jpg',
		        1,
		        now() - (g || ' seconds')::interval,
		        now(),
		        's' || g
		 FROM generate_series(1, 150000) g`,
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 SELECT 'zbucket-' || (g % 1000) || '/dir-' || (g % 30) || '/file-' || g || '.jpg',
		        1,
		        now() - (g || ' seconds')::interval,
		        now(),
		        'z' || g
		 FROM generate_series(1, 150000) g`,
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 SELECT '/foo/bar/old-' || lpad(g::text, 2, '0') || '.jpg',
		        1,
		        now() - interval '10 years' + (g || ' seconds')::interval,
		        now(),
		        'old' || g
		 FROM generate_series(1, 25) g`,
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 SELECT '/old-5001/item-' || lpad(g::text, 4, '0') || '.jpg',
		        1,
		        now() - interval '9 years' + (g || ' seconds')::interval,
		        now(),
		        'm' || g
		 FROM generate_series(1, 5001) g`,
		fmt.Sprintf(`INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
		 SELECT '/combo/item-' || lpad(g::text, 2, '0') || '.jpg',
		        %d,
		        1,
		        now() - interval '8 years' + (g || ' seconds')::interval,
		        now(),
		        'c' || g
		 FROM generate_series(1, 15) g`, comboOwner.ID),
		`ANALYZE resources`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("seed 305k: %v", err)
		}
	}

	const maxBoundedFilterRemovals = namePrefixMinRecentWindow + 200

	for _, mode := range []string{"auto", "force_generic_plan"} {
		t.Run("plan_cache_mode="+mode, func(t *testing.T) {
			err := db.Connection(func(conn *gorm.DB) error {
				conn = conn.Session(&gorm.Session{})
				if err := conn.Exec("SET plan_cache_mode = " + mode).Error; err != nil {
					return err
				}
				defer conn.Exec("RESET plan_cache_mode")

				pinnedCtx := *ctx
				pinnedCtx.db = conn

				// 1. Selective prefix (25 old rows out of 305,041).
				qSel := &query_models.ResourceSearchQuery{NamePrefix: "/foo/bar/"}
				startSel := time.Now()
				gotSel, err := pinnedCtx.GetResources(0, 50, qSel)
				selDur := time.Since(startSel)
				if err != nil {
					t.Fatalf("selective GetResources: %v", err)
				}
				if len(gotSel) != 25 {
					t.Fatalf("selective GetResources returned %d rows, want 25", len(gotSel))
				}
				if gotSel[0].Name != "/foo/bar/old-25.jpg" || gotSel[24].Name != "/foo/bar/old-01.jpg" {
					t.Fatalf("unexpected sort order: first=%q last=%q", gotSel[0].Name, gotSel[24].Name)
				}
				selPlan := explainProductionListQuery(t, conn, &pinnedCtx, "np_prod_sel", 0, 50, qSel)
				selRemoved := totalRowsRemovedByFilter(selPlan)
				t.Logf("[%s] selective (25 old) GetResources took %v (rows removed=%d)\nEXPLAIN ANALYZE:\n%s", mode, selDur, selRemoved, selPlan)
				if !strings.Contains(selPlan, "idx_resources_name_prefix") {
					t.Errorf("[%s] selective production query did not use idx_resources_name_prefix:\n%s", mode, selPlan)
				}
				if selRemoved > maxBoundedFilterRemovals {
					t.Errorf("[%s] selective production query removed %d rows by filter (limit %d):\n%s", mode, selRemoved, maxBoundedFilterRemovals, selPlan)
				}
				if mode == "force_generic_plan" && !strings.Contains(selPlan, "$1") {
					t.Errorf("[%s] expected generic plan parameters ($1) in EXPLAIN output:\n%s", mode, selPlan)
				}

				// 2. Threshold-crossing prefix (5,001 old rows out of 305,041 — R2-2!).
				q5001 := &query_models.ResourceSearchQuery{NamePrefix: "/old-5001/"}
				start5001 := time.Now()
				got5001, err := pinnedCtx.GetResources(0, 50, q5001)
				dur5001 := time.Since(start5001)
				if err != nil {
					t.Fatalf("5001-old GetResources: %v", err)
				}
				if len(got5001) != 50 {
					t.Fatalf("5001-old GetResources returned %d rows, want 50", len(got5001))
				}
				if got5001[0].Name != "/old-5001/item-5001.jpg" || got5001[49].Name != "/old-5001/item-4952.jpg" {
					t.Fatalf("5001-old unexpected order: first=%q last=%q", got5001[0].Name, got5001[49].Name)
				}
				plan5001 := explainProductionListQuery(t, conn, &pinnedCtx, "np_prod_5001", 0, 50, q5001)
				removed5001 := totalRowsRemovedByFilter(plan5001)
				t.Logf("[%s] threshold-crossing (5,001 old) GetResources took %v (rows removed=%d)\nEXPLAIN ANALYZE:\n%s", mode, dur5001, removed5001, plan5001)
				if !strings.Contains(plan5001, "idx_resources_name_prefix") {
					t.Errorf("[%s] 5001-old production query did not use idx_resources_name_prefix:\n%s", mode, plan5001)
				}
				if removed5001 > maxBoundedFilterRemovals {
					t.Errorf("[%s] 5001-old production query scanned too many non-matching rows (removed=%d, limit=%d):\n%s", mode, removed5001, maxBoundedFilterRemovals, plan5001)
				}

				// 3. Broad prefix ("/" = 150,000 recent rows = ~50% of table).
				qBroad := &query_models.ResourceSearchQuery{NamePrefix: "/"}
				startBroad := time.Now()
				gotBroad, err := pinnedCtx.GetResources(0, 50, qBroad)
				broadDur := time.Since(startBroad)
				if err != nil {
					t.Fatalf("broad GetResources: %v", err)
				}
				if len(gotBroad) != 50 {
					t.Fatalf("broad GetResources returned %d rows, want 50", len(gotBroad))
				}
				for _, r := range gotBroad {
					if !strings.HasPrefix(r.Name, "/") {
						t.Fatalf("broad prefix returned non-matching name %q", r.Name)
					}
				}
				broadPlan := explainProductionListQuery(t, conn, &pinnedCtx, "np_prod_broad", 0, 50, qBroad)
				broadRemoved := totalRowsRemovedByFilter(broadPlan)
				t.Logf("[%s] broad '/' GetResources took %v (rows removed=%d)\nEXPLAIN ANALYZE:\n%s", mode, broadDur, broadRemoved, broadPlan)
				if !strings.Contains(broadPlan, "idx_resources_created_at_id") {
					t.Errorf("[%s] broad '/' fast path did not use idx_resources_created_at_id:\n%s", mode, broadPlan)
				}
				if !strings.Contains(broadPlan, "(never executed)") {
					t.Errorf("[%s] broad '/' fallback branch was not skipped via One-Time Filter:\n%s", mode, broadPlan)
				}
				if broadRemoved > 500 {
					t.Errorf("[%s] broad '/' fast path did not stop early (rows removed=%d):\n%s", mode, broadRemoved, broadPlan)
				}

				// 4. Combined filters (NamePrefix + OwnerId, and NamePrefix + MRQL).
				qCombo := &query_models.ResourceSearchQuery{
					NamePrefix: "/combo/",
					OwnerId:    comboOwner.ID,
				}
				gotCombo, err := pinnedCtx.GetResources(0, 50, qCombo)
				if err != nil {
					t.Fatalf("combo GetResources: %v", err)
				}
				if len(gotCombo) != 15 || gotCombo[0].Name != "/combo/item-15.jpg" {
					t.Fatalf("combo GetResources returned %d rows (first=%v), want 15", len(gotCombo), gotCombo)
				}
				comboPlan := explainProductionListQuery(t, conn, &pinnedCtx, "np_prod_combo", 0, 50, qCombo)
				comboRemoved := totalRowsRemovedByFilter(comboPlan)
				t.Logf("[%s] combo (NamePrefix+OwnerId) rows removed=%d\nEXPLAIN ANALYZE:\n%s", mode, comboRemoved, comboPlan)
				if comboRemoved > maxBoundedFilterRemovals {
					t.Errorf("[%s] combo production query removed %d rows (limit %d):\n%s", mode, comboRemoved, maxBoundedFilterRemovals, comboPlan)
				}

				qMRQL := &query_models.ResourceSearchQuery{
					NamePrefix: "/old-5001/",
					MRQL:       `name ~ "item-500"`,
				}
				gotMRQL, err := pinnedCtx.GetResources(0, 50, qMRQL)
				if err != nil {
					t.Fatalf("NamePrefix+MRQL GetResources: %v", err)
				}
				if len(gotMRQL) != 2 || gotMRQL[0].Name != "/old-5001/item-5001.jpg" || gotMRQL[1].Name != "/old-5001/item-5000.jpg" {
					t.Fatalf("NamePrefix+MRQL returned %+v, want [item-5001, item-5000]", gotMRQL)
				}
				mrqlPlan := explainProductionListQuery(t, conn, &pinnedCtx, "np_prod_mrql", 0, 50, qMRQL)
				t.Logf("[%s] combo (NamePrefix+MRQL) EXPLAIN ANALYZE:\n%s", mode, mrqlPlan)
				if !strings.Contains(mrqlPlan, "idx_resources_name_prefix") {
					t.Errorf("[%s] NamePrefix+MRQL did not use idx_resources_name_prefix:\n%s", mode, mrqlPlan)
				}

				// 5. Deep offset (> namePrefixMaxRecentWindow) skips the recent-window
				// CTE and runs the fenced prefix query directly.
				gotDeep, err := pinnedCtx.GetResources(namePrefixMaxRecentWindow+50, 50, q5001)
				if err != nil {
					t.Fatalf("deep offset GetResources: %v", err)
				}
				if len(gotDeep) != 0 {
					t.Fatalf("deep offset on 5001 rows returned %d rows, want 0", len(gotDeep))
				}
				deepPlan := explainProductionListQuery(t, conn, &pinnedCtx, "np_prod_deep", namePrefixMaxRecentWindow+50, 50, q5001)
				if !strings.Contains(deepPlan, "idx_resources_name_prefix") {
					t.Errorf("[%s] deep offset did not use idx_resources_name_prefix:\n%s", mode, deepPlan)
				}

				// 6. Non-default SortBy preserves requested sort order.
				gotAsc, err := pinnedCtx.GetResources(0, 5, &query_models.ResourceSearchQuery{
					NamePrefix: "/foo/bar/",
					SortBy:     []string{"name asc"},
				})
				if err != nil {
					t.Fatalf("non-default sort GetResources: %v", err)
				}
				if len(gotAsc) != 5 || gotAsc[0].Name != "/foo/bar/old-01.jpg" || gotAsc[4].Name != "/foo/bar/old-05.jpg" {
					t.Fatalf("non-default sort returned unexpected order: %+v", gotAsc)
				}

				// 7. Empty prefix preserves MRQL and date validation errors.
				if _, err := pinnedCtx.GetResources(0, 50, &query_models.ResourceSearchQuery{
					NamePrefix:   "/does/not/exist/",
					CreatedAfter: "not-a-date",
				}); !errors.Is(err, database_scopes.ErrInvalidDateFilter) {
					t.Fatalf("[%s] empty prefix with invalid date: got err=%v, want ErrInvalidDateFilter", mode, err)
				}
				if _, err := pinnedCtx.GetResources(0, 50, &query_models.ResourceSearchQuery{
					NamePrefix: "/does/not/exist/",
					MRQL:       "invalid ((( syntax",
				}); err == nil {
					t.Fatalf("[%s] empty prefix with invalid MRQL: expected error, got nil", mode)
				}

				return nil
			})
			if err != nil {
				t.Fatalf("connection block: %v", err)
			}
		})
	}
}

// R1-10 & R2-1: Verify NamePrefix combined with explicit Ids, preloads,
// WithPrincipal group-subtree scoping (including scopeGroupProjectionCallback
// masking the scope root's hidden parent), and WithTransaction.
func TestNamePrefixWithIdsAndSubtreeScope_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	hiddenParent := &models.Group{Name: "hidden-parent"}
	if err := db.Create(hiddenParent).Error; err != nil {
		t.Fatalf("create hiddenParent: %v", err)
	}
	allowedRoot := &models.Group{Name: "allowed-root", OwnerId: &hiddenParent.ID}
	if err := db.Create(allowedRoot).Error; err != nil {
		t.Fatalf("create allowedRoot: %v", err)
	}
	allowedChild := &models.Group{Name: "allowed-child", OwnerId: &allowedRoot.ID}
	if err := db.Create(allowedChild).Error; err != nil {
		t.Fatalf("create allowedChild: %v", err)
	}
	hiddenGroup := &models.Group{Name: "hidden-group"}
	if err := db.Create(hiddenGroup).Error; err != nil {
		t.Fatalf("create hiddenGroup: %v", err)
	}
	tag := &models.Tag{Name: "pref-tag"}
	if err := db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}

	mkRes := func(name string, ownerID uint, tags ...*models.Tag) *models.Resource {
		t.Helper()
		r := &models.Resource{Name: name, OwnerId: &ownerID, ResourceCategoryId: 1, Tags: tags}
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("create resource %q: %v", name, err)
		}
		return r
	}

	inRootMatch := mkRes("/shared/dir/root-1.jpg", allowedRoot.ID, tag)
	inChildMatch := mkRes("/shared/dir/child-2.jpg", allowedChild.ID)
	inRootOther := mkRes("/other/dir/root-3.jpg", allowedRoot.ID)
	inHiddenMatch := mkRes("/shared/dir/secret-4.jpg", hiddenGroup.ID)

	scoped := ctx.WithPrincipal(&auth.Principal{
		UserID:       42,
		Role:         models.RoleUser,
		ScopeGroupID: &allowedRoot.ID,
	})

	// 1. Subtree-scoped NamePrefix returns only resources in allowedRoot + allowedChild,
	// preloads Tags/Owner/ResourceCategory, and masks allowedRoot's hidden parent OwnerId.
	got, err := scoped.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/shared/dir/",
	})
	if err != nil {
		t.Fatalf("scoped GetResources: %v", err)
	}
	gotIDs := make([]uint, len(got))
	for i, r := range got {
		gotIDs[i] = r.ID
		if r.Owner == nil || r.ResourceCategory == nil {
			t.Fatalf("resource %d missing preloaded Owner/ResourceCategory: %+v", r.ID, r)
		}
		if r.ID == inRootMatch.ID {
			if len(r.Tags) != 1 || r.Tags[0].ID != tag.ID {
				t.Fatalf("resource %d missing preloaded tag: %+v", r.ID, r.Tags)
			}
			if r.Owner.OwnerId != nil {
				t.Fatalf("scopeGroupProjectionCallback did not mask scope root's hidden parent OwnerId: got %v", *r.Owner.OwnerId)
			}
		}
	}
	slices.Sort(gotIDs)
	wantSubtree := []uint{inRootMatch.ID, inChildMatch.ID}
	slices.Sort(wantSubtree)
	if !slices.Equal(gotIDs, wantSubtree) {
		t.Fatalf("scoped NamePrefix IDs = %v, want %v", gotIDs, wantSubtree)
	}

	// 2. Scoped NamePrefix + Ids intersects Ids, prefix, and subtree scope.
	got, err = scoped.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/shared/dir/",
		Ids:        []uint{inRootMatch.ID, inRootOther.ID, inHiddenMatch.ID},
	})
	if err != nil {
		t.Fatalf("scoped GetResources with Ids: %v", err)
	}
	if len(got) != 1 || got[0].ID != inRootMatch.ID {
		t.Fatalf("scoped NamePrefix + Ids returned %v, want only ID %d", got, inRootMatch.ID)
	}

	// 3. Scoped NamePrefix + Ids with no valid intersection returns empty.
	got, err = scoped.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/shared/dir/",
		Ids:        []uint{inRootOther.ID, inHiddenMatch.ID},
	})
	if err != nil {
		t.Fatalf("scoped GetResources empty intersection: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("scoped NamePrefix + non-matching/hidden Ids returned %d rows, want 0", len(got))
	}

	// 4. Unscoped NamePrefix + Ids never widens Ids to other matching rows.
	got, err = ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/shared/dir/",
		Ids:        []uint{inRootMatch.ID},
	})
	if err != nil {
		t.Fatalf("unscoped GetResources with Ids: %v", err)
	}
	if len(got) != 1 || got[0].ID != inRootMatch.ID {
		t.Fatalf("unscoped NamePrefix + Ids returned %d rows, want only ID %d", len(got), inRootMatch.ID)
	}

	// 5. Transaction membership is preserved: an uncommitted row inserted inside
	// WithTransaction is visible to GetResources's single-statement query.
	errRollback := errors.New("intentional rollback")
	err = ctx.WithTransaction(func(txCtx *MahresourcesContext) error {
		txRes := &models.Resource{Name: "/shared/dir/tx-only.jpg", OwnerId: &allowedRoot.ID, ResourceCategoryId: 1}
		if err := txCtx.db.Create(txRes).Error; err != nil {
			return err
		}
		txGot, err := txCtx.GetResources(0, 50, &query_models.ResourceSearchQuery{
			NamePrefix: "/shared/dir/tx-",
		})
		if err != nil {
			return err
		}
		if len(txGot) != 1 || txGot[0].ID != txRes.ID || txGot[0].Name != "/shared/dir/tx-only.jpg" {
			t.Fatalf("WithTransaction GetResources returned %+v, want [%d /shared/dir/tx-only.jpg]", txGot, txRes.ID)
		}
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatalf("WithTransaction returned %v, want intentional rollback", err)
	}
	afterRollback, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/shared/dir/tx-",
	})
	if err != nil {
		t.Fatalf("post-rollback GetResources: %v", err)
	}
	if len(afterRollback) != 0 {
		t.Fatalf("rolled-back row still visible: %+v", afterRollback)
	}
}

// R3-1: PostgreSQL's extended query protocol caps bound parameters at 65,535.
// When duplicating the filter branch into both recent_hits and fallbackSub
// would exceed that limit (e.g., 33,000 Ids + NamePrefix, or 32,000 Ids +
// 1,000 inline subtree-scope bindings + NamePrefix), buildPostgresNamePrefixPageQuery
// must detect the actual single-branch parameter count via DryRun and fall back
// to the single OFFSET 0-fenced query so the request stays <= 65,535 params and
// succeeds on live PostgreSQL without mutating fallbackSub.
func TestNamePrefixLargeBindBudget_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	rootGroup := &models.Group{Name: "bind-pg-root"}
	if err := db.Create(rootGroup).Error; err != nil {
		t.Fatalf("create rootGroup: %v", err)
	}
	hiddenGroup := &models.Group{Name: "bind-pg-hidden"}
	if err := db.Create(hiddenGroup).Error; err != nil {
		t.Fatalf("create hiddenGroup: %v", err)
	}

	// Seed 999 child groups under rootGroup so the scoped subtree has 1,000
	// groups (well under postgresInlineIDBudget=16000, so scopeSetExpr binds
	// them inline as 1,000 parameters).
	if err := db.Exec(`
		INSERT INTO groups (name, owner_id, created_at, updated_at)
		SELECT 'bind-pg-child-' || g, ?, now(), now()
		FROM generate_series(1, 999) g`, rootGroup.ID).Error; err != nil {
		t.Fatalf("seed 999 child groups: %v", err)
	}

	target := &models.Resource{Name: "/a/target.jpg", ContentType: "image/jpeg", OwnerId: &rootGroup.ID, ResourceCategoryId: 1}
	otherPrefix := &models.Resource{Name: "/b/other.jpg", ContentType: "image/png", OwnerId: &rootGroup.ID, ResourceCategoryId: 1}
	hiddenMatch := &models.Resource{Name: "/a/hidden.jpg", ContentType: "image/jpeg", OwnerId: &hiddenGroup.ID, ResourceCategoryId: 1}
	for _, r := range []*models.Resource{target, otherPrefix, hiddenMatch} {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("create resource %q: %v", r.Name, err)
		}
	}

	dryRunInspect := func(c *MahresourcesContext, q *query_models.ResourceSearchQuery) (string, int) {
		t.Helper()
		listDB, err := c.buildResourceListQuery(0, 50, q)
		if err != nil {
			t.Fatalf("buildResourceListQuery: %v", err)
		}
		stmt := listDB.Session(&gorm.Session{DryRun: true}).Find(&[]models.Resource{}).Statement
		if stmt.Error != nil {
			t.Fatalf("DryRun: %v", stmt.Error)
		}
		return stmt.SQL.String(), len(stmt.Vars)
	}

	scoped := ctx.WithPrincipal(&auth.Principal{
		UserID:       99,
		Role:         models.RoleUser,
		ScopeGroupID: &rootGroup.ID,
	})

	// 1. Moderate Ids (100 <= 500) stay inline and use the dual-branch CTE.
	smallIDs := make([]uint, 100)
	smallIDs[0] = target.ID
	for i := 1; i < len(smallIDs); i++ {
		smallIDs[i] = uint(2_000_000 + i)
	}
	smallSQL, smallVars := dryRunInspect(ctx, &query_models.ResourceSearchQuery{
		NamePrefix: "/a/",
		Ids:        smallIDs,
	})
	if !strings.Contains(smallSQL, "recent_hits") {
		t.Fatalf("expected 100-Ids query to keep dual-branch recent_hits CTE")
	}
	if wantSmallVars := 2*(100+2) + 8; smallVars != wantSmallVars {
		t.Fatalf("100-Ids dual-branch param count = %d, want %d", smallVars, wantSmallVars)
	}

	// 2. R4-9: Arbitrary-sized Ids (33,000 AND 65,536 — past Postgres's 65,535
	// parameter ceiling!) bind via 1 JSONB parameter (jsonb_array_elements_text)
	// and succeed cleanly on live PostgreSQL 16 (both unscoped and scoped!).
	for _, n := range []int{33000, 65536} {
		largeIDs := make([]uint, n)
		largeIDs[0] = target.ID
		largeIDs[1] = otherPrefix.ID
		largeIDs[2] = hiddenMatch.ID
		for i := 3; i < n; i++ {
			largeIDs[i] = uint(1_000_000 + i)
		}
		qLarge := &query_models.ResourceSearchQuery{
			NamePrefix: "/a/",
			Ids:        largeIDs,
		}
		_, largeVars := dryRunInspect(ctx, qLarge)
		if largeVars > 32 {
			t.Fatalf("%d-Ids param count = %d, want <= 32 via jsonb_array_elements_text", n, largeVars)
		}
		gotLarge, err := ctx.GetResources(0, 50, qLarge)
		if err != nil {
			t.Fatalf("live Postgres GetResources with %d Ids + NamePrefix: %v", n, err)
		}
		gotLargeIDs := make([]uint, len(gotLarge))
		for i, r := range gotLarge {
			gotLargeIDs[i] = r.ID
		}
		slices.Sort(gotLargeIDs)
		wantLargeIDs := []uint{target.ID, hiddenMatch.ID}
		slices.Sort(wantLargeIDs)
		if !slices.Equal(gotLargeIDs, wantLargeIDs) {
			t.Fatalf("live %d-Ids GetResources = %v, want %v", n, gotLargeIDs, wantLargeIDs)
		}

		// Scoped principal (1,000 subtree groups) + n IDs also succeeds live!
		gotScopedLarge, err := scoped.GetResources(0, 50, qLarge)
		if err != nil {
			t.Fatalf("live scoped Postgres GetResources with %d Ids: %v", n, err)
		}
		if len(gotScopedLarge) != 1 || gotScopedLarge[0].ID != target.ID {
			t.Fatalf("live scoped %d-Ids GetResources returned %+v, want only [%d]", n, gotScopedLarge, target.ID)
		}
		cntScopedLarge, err := scoped.GetResourceCount(qLarge)
		if err != nil {
			t.Fatalf("live scoped Postgres GetResourceCount with %d Ids: %v", n, err)
		}
		if cntScopedLarge != 1 {
			t.Fatalf("live scoped %d-Ids count = %d, want 1", n, cntScopedLarge)
		}
	}

	// 3. R3-1: Non-ID bind-heavy filter (33,000 ContentTypes unscoped, and
	// 32,000 ContentTypes + 1,000 inline scope groups) still triggers
	// exceedsNamePrefixDualBranchBindBudget and drops to single-branch fallback.
	const largeCTCount = 33000
	largeCTs := make([]string, largeCTCount)
	largeCTs[0] = "image/jpeg"
	for i := 1; i < largeCTCount; i++ {
		largeCTs[i] = fmt.Sprintf("application/x-pg-synthetic-%d", i)
	}
	qLargeCT := &query_models.ResourceSearchQuery{
		NamePrefix:   "/a/",
		ContentTypes: largeCTs,
	}
	largeCTSQL, largeCTVars := dryRunInspect(ctx, qLargeCT)
	if strings.Contains(largeCTSQL, "recent_hits") {
		t.Fatalf("expected 33,000-ContentTypes query to skip dual-branch recent_hits")
	}
	if largeCTVars > 65535 {
		t.Fatalf("33,000-ContentTypes param count = %d, exceeds PostgreSQL 65,535 limit", largeCTVars)
	}
	if wantLargeCTVars := largeCTCount + 4; largeCTVars != wantLargeCTVars {
		t.Fatalf("33,000-ContentTypes single-branch param count = %d, want %d", largeCTVars, wantLargeCTVars)
	}
	gotLargeCT, err := ctx.GetResources(0, 50, qLargeCT)
	if err != nil {
		t.Fatalf("live Postgres GetResources with 33,000 ContentTypes: %v", err)
	}
	if len(gotLargeCT) != 2 {
		t.Fatalf("live 33,000-ContentTypes returned %d rows, want 2", len(gotLargeCT))
	}

	qScopedCT := &query_models.ResourceSearchQuery{
		NamePrefix:   "/a/",
		ContentTypes: largeCTs[:32000],
	}
	scopedCTSQL, scopedCTVars := dryRunInspect(scoped, qScopedCT)
	if strings.Contains(scopedCTSQL, "recent_hits") {
		t.Fatalf("expected scoped 32,000-ContentTypes + 1,000-group query to skip dual-branch recent_hits")
	}
	if scopedCTVars > 65535 {
		t.Fatalf("scoped param count = %d, exceeds PostgreSQL 65,535 limit", scopedCTVars)
	}
	if wantScopedCTVars := 32000 + 2 + 1000 + 2; scopedCTVars != wantScopedCTVars {
		t.Fatalf("scoped single-branch param count = %d, want %d", scopedCTVars, wantScopedCTVars)
	}
	gotScopedCT, err := scoped.GetResources(0, 50, qScopedCT)
	if err != nil {
		t.Fatalf("live scoped Postgres GetResources with 32,000 ContentTypes + 1,000 scope groups: %v", err)
	}
	if len(gotScopedCT) != 1 || gotScopedCT[0].ID != target.ID {
		t.Fatalf("live scoped GetResources returned %+v, want only [%d]", gotScopedCT, target.ID)
	}
}

// R5-8: EnsureResourceListIndexes must refuse to drop an existing valid UNIQUE
// index or an index belonging to another table on PostgreSQL, while still
// repairing malformed non-unique indexes on resources.
func TestNamePrefixIndex_RefusesUniqueAndOtherTable_Postgres(t *testing.T) {
	t.Run("refuses_unique_index_on_resources", func(t *testing.T) {
		ctx := newMassEditPGContext(t)
		db := ctx.db
		for _, stmt := range []string{
			`DROP INDEX IF EXISTS idx_resources_name_prefix`,
			`CREATE UNIQUE INDEX idx_resources_name_prefix ON resources (name COLLATE pg_catalog."C")`,
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("setup %q: %v", stmt, err)
			}
		}
		_, _, _, beforeNode := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
		err := models.EnsureResourceListIndexes(db)
		if err == nil || !strings.Contains(err.Error(), "unique") {
			t.Fatalf("EnsureResourceListIndexes err = %v, want unique conflict error", err)
		}
		def, _, _, afterNode := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
		if !strings.HasPrefix(def, "CREATE UNIQUE INDEX") || afterNode != beforeNode {
			t.Fatalf("UNIQUE index was dropped or modified: def=%q filenode %d -> %d", def, beforeNode, afterNode)
		}
	})

	t.Run("refuses_index_on_other_table", func(t *testing.T) {
		ctx := newMassEditPGContext(t)
		db := ctx.db
		for _, stmt := range []string{
			`DROP INDEX IF EXISTS idx_resources_name_prefix`,
			`CREATE TABLE other_prefix_tbl (id serial primary key, val text)`,
			`CREATE INDEX idx_resources_name_prefix ON other_prefix_tbl (val)`,
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("setup %q: %v", stmt, err)
			}
		}
		_, _, _, beforeNode := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
		err := models.EnsureResourceListIndexes(db)
		if err == nil || !strings.Contains(err.Error(), "other_prefix_tbl") {
			t.Fatalf("EnsureResourceListIndexes err = %v, want other_prefix_tbl conflict error", err)
		}
		def, _, _, afterNode := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
		if !strings.Contains(def, "ON public.other_prefix_tbl") || afterNode != beforeNode {
			t.Fatalf("other-table index was dropped or modified: def=%q filenode %d -> %d", def, beforeNode, afterNode)
		}
	})

	t.Run("repairs_malformed_non_unique_index_on_resources", func(t *testing.T) {
		ctx := newMassEditPGContext(t)
		db := ctx.db
		for _, stmt := range []string{
			`DROP INDEX IF EXISTS idx_resources_name_prefix`,
			`CREATE INDEX idx_resources_name_prefix ON resources (owner_id)`,
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("setup %q: %v", stmt, err)
			}
		}
		if err := models.EnsureResourceListIndexes(db); err != nil {
			t.Fatalf("EnsureResourceListIndexes failed on malformed non-unique index: %v", err)
		}
		def, coll, keyCols, _ := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
		if coll != "pg_catalog.C" || keyCols != "name" || !strings.Contains(def, `USING btree (name COLLATE "C")`) {
			t.Fatalf("repaired index mismatch: def=%q coll=%q keyCols=%q", def, coll, keyCols)
		}
	})
}

// R5-10: When another schema defines a custom non-C collation named "C",
// EnsureResourceListIndexes must NOT treat an index using custom_s."C" as
// equivalent to pg_catalog."C" (and must repair a non-unique
// idx_resources_name_prefix using custom_s."C"), and both index creation and
// prefix queries must resolve pg_catalog."C" even when search_path puts
// custom_s ahead of public.
func TestNamePrefixIndex_ShadowedCollationNameInCustomSchema_Postgres(t *testing.T) {
	ctx, dsn := newMassEditPGContextWithDSN(t)
	db := ctx.db

	for _, stmt := range []string{
		`CREATE SCHEMA custom_s`,
		`CREATE COLLATION custom_s."C" (provider = icu, locale = 'en-US')`,
		`DROP INDEX IF EXISTS idx_resources_lower_name`,
		`DROP INDEX IF EXISTS idx_resources_name`,
		`DROP INDEX IF EXISTS idx_resources_name_prefix`,
		`CREATE INDEX idx_custom_c_name ON resources (name COLLATE custom_s."C")`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup %q: %v", stmt, err)
		}
	}

	// 1. EnsureResourceListIndexes must NOT accept idx_custom_c_name as
	// equivalent to pg_catalog."C", and must create idx_resources_name_prefix
	// with pg_catalog.C.
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes with idx_custom_c_name: %v", err)
	}
	def, coll, keyCols, filenode1 := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
	if coll != "pg_catalog.C" || keyCols != "name" {
		t.Fatalf("expected idx_resources_name_prefix with pg_catalog.C, got def=%q coll=%q keyCols=%q", def, coll, keyCols)
	}

	// 2. A non-unique idx_resources_name_prefix built with custom_s."C" is NOT
	// accepted and gets repaired to pg_catalog."C".
	for _, stmt := range []string{
		`DROP INDEX idx_resources_name_prefix`,
		`CREATE INDEX idx_resources_name_prefix ON resources (name COLLATE custom_s."C")`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup shadowed idx_resources_name_prefix %q: %v", stmt, err)
		}
	}
	_, badColl, _, badNode := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
	if badColl != "custom_s.C" {
		t.Fatalf("setup expected custom_s.C collation, got %q", badColl)
	}
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes repair of custom_s.C: %v", err)
	}
	_, repairedColl, _, repairedNode := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
	if repairedColl != "pg_catalog.C" || repairedNode == badNode {
		t.Fatalf("failed to repair custom_s.C index: coll=%q filenode %d -> %d", repairedColl, badNode, repairedNode)
	}
	_ = filenode1

	// 3. Seed rows + ANALYZE, then open a connection with
	// search_path = custom_s, public (where unqualified "C" resolves to
	// custom_s."C"!) and verify that:
	//   - EnsureResourceListIndexes is idempotent (recognizes pg_catalog."C")
	//   - Exact production query uses idx_resources_name_prefix and matches exact case.
	for _, stmt := range []string{
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 SELECT '/noise-' || (g % 400) || '/item-' || g || '.jpg', 1, now() - (g || ' seconds')::interval, now(), 'sc' || g
		 FROM generate_series(1, 10000) g`,
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 VALUES ('/shadow/dir/exact.jpg', 1, now() - interval '5 years', now(), 'sc-e1'),
		        ('/SHADOW/dir/upper.jpg', 1, now() - interval '5 years', now(), 'sc-e2'),
		        ('/shadow/dir0/after.jpg', 1, now() - interval '5 years', now(), 'sc-e3')`,
		`ANALYZE resources`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	uq := u.Query()
	uq.Set("search_path", "custom_s,public")
	u.RawQuery = uq.Encode()
	shadowedDB, err := gorm.Open(pgdriver.Open(u.String()), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open shadowed search_path db: %v", err)
	}
	if sqlDB, err := shadowedDB.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}

	if err := models.EnsureResourceListIndexes(shadowedDB); err != nil {
		t.Fatalf("EnsureResourceListIndexes under shadowed search_path: %v", err)
	}
	_, afterShadowColl, _, afterShadowNode := inspectPostgresIndexInfo(t, shadowedDB, "idx_resources_name_prefix")
	if afterShadowColl != "pg_catalog.C" || afterShadowNode != repairedNode {
		t.Fatalf("EnsureResourceListIndexes under shadowed search_path rebuilt or altered index: coll=%q node %d -> %d", afterShadowColl, repairedNode, afterShadowNode)
	}

	err = shadowedDB.Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{})
		pinned := *ctx
		pinned.db = conn
		q := &query_models.ResourceSearchQuery{NamePrefix: "/shadow/dir/"}
		got, err := pinned.GetResources(0, 50, q)
		if err != nil {
			t.Fatalf("GetResources under shadowed search_path: %v", err)
		}
		if len(got) != 1 || got[0].Name != "/shadow/dir/exact.jpg" {
			t.Fatalf("GetResources under shadowed search_path = %+v, want [/shadow/dir/exact.jpg]", got)
		}
		plan := explainProductionListQuery(t, conn, &pinned, "np_r510_shadow", 0, 50, q)
		t.Logf("[R5-10] EXPLAIN ANALYZE under search_path=custom_s,public:\n%s", plan)
		if !strings.Contains(plan, "idx_resources_name_prefix") {
			t.Fatalf("production query under shadowed search_path did not use idx_resources_name_prefix:\n%s", plan)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("connection block: %v", err)
	}
}

// R6-4: EnsureResourceListIndexes must detect when a non-index relation
// (sequence, table, view, etc.) already occupies the planned index name in the
// target schema, returning a clear conflict error instead of silently letting
// CREATE INDEX CONCURRENTLY IF NOT EXISTS skip creation.
func TestNamePrefixIndex_RefusesNonIndexRelation_Postgres(t *testing.T) {
	t.Run("refuses_sequence_occupying_index_name", func(t *testing.T) {
		ctx := newMassEditPGContext(t)
		db := ctx.db
		for _, stmt := range []string{
			`DROP INDEX IF EXISTS idx_resources_name_prefix`,
			`CREATE SEQUENCE idx_resources_name_prefix`,
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("setup %q: %v", stmt, err)
			}
		}
		err := models.EnsureResourceListIndexes(db)
		if err == nil || !strings.Contains(err.Error(), `relkind "S"`) || !strings.Contains(err.Error(), "idx_resources_name_prefix") {
			t.Fatalf("EnsureResourceListIndexes err = %v, want conflict error naming relkind \"S\" and idx_resources_name_prefix", err)
		}
		var relkind string
		if err := db.Raw(`SELECT relkind::text FROM pg_class WHERE relname = 'idx_resources_name_prefix'`).Scan(&relkind).Error; err != nil {
			t.Fatalf("inspect pg_class: %v", err)
		}
		if relkind != "S" {
			t.Fatalf("sequence relkind = %q, want \"S\"", relkind)
		}
	})

	t.Run("refuses_table_occupying_index_name", func(t *testing.T) {
		ctx := newMassEditPGContext(t)
		db := ctx.db
		for _, stmt := range []string{
			`DROP INDEX IF EXISTS idx_resources_name_prefix`,
			`CREATE TABLE idx_resources_name_prefix (id int)`,
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("setup %q: %v", stmt, err)
			}
		}
		err := models.EnsureResourceListIndexes(db)
		if err == nil || !strings.Contains(err.Error(), `relkind "r"`) || !strings.Contains(err.Error(), "idx_resources_name_prefix") {
			t.Fatalf("EnsureResourceListIndexes err = %v, want conflict error naming relkind \"r\" and idx_resources_name_prefix", err)
		}
		var relkind string
		if err := db.Raw(`SELECT relkind::text FROM pg_class WHERE relname = 'idx_resources_name_prefix'`).Scan(&relkind).Error; err != nil {
			t.Fatalf("inspect pg_class: %v", err)
		}
		if relkind != "r" {
			t.Fatalf("table relkind = %q, want \"r\"", relkind)
		}
	})
}

// R6-7: Pushing direct OwnerId (and single-group subtree scope) into
// PostgreSQL's chronological recent_window subquery lets a historical owner's
// broad NamePrefix query hit recent_hits via idx_resources_owner_created and
// skip slow_page (never executed / loops=0), even when thousands of newer rows
// from other owners exist.
func TestNamePrefixOwnerRecentWindow_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	historicalOwner := &models.Group{Name: "historical-owner"}
	if err := db.Create(historicalOwner).Error; err != nil {
		t.Fatalf("create historicalOwner: %v", err)
	}
	const newerOwnerCount = 500
	if err := db.Exec(`
		INSERT INTO groups (name, created_at, updated_at)
		SELECT 'newer-owner-' || lpad(g::text, 3, '0'), now(), now()
		FROM generate_series(1, ?) g`, newerOwnerCount).Error; err != nil {
		t.Fatalf("create newer owners: %v", err)
	}
	var newerOwnerIDs []uint
	if err := db.Raw(`SELECT id FROM groups WHERE id <> ? ORDER BY id`, historicalOwner.ID).Scan(&newerOwnerIDs).Error; err != nil {
		t.Fatalf("load newer owner ids: %v", err)
	}
	if len(newerOwnerIDs) != newerOwnerCount {
		t.Fatalf("newerOwnerIDs len = %d, want %d", len(newerOwnerIDs), newerOwnerCount)
	}

	// Seed 500 historical rows owned by historicalOwner (~1% of table) followed
	// by 50,000 newer rows distributed across 500 other owners (100 rows each)
	// so both custom and generic plans see realistic owner selectivity.
	idList := make([]string, len(newerOwnerIDs))
	for i, id := range newerOwnerIDs {
		idList[i] = strconv.FormatUint(uint64(id), 10)
	}
	for _, stmt := range []string{
		fmt.Sprintf(`INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
		 SELECT '/hist/item-' || lpad(g::text, 3, '0') || '.jpg',
		        %d,
		        1,
		        now() - interval '5 years' + (g || ' seconds')::interval,
		        now(),
		        'hist-' || g
		 FROM generate_series(1, 500) g`, historicalOwner.ID),
		fmt.Sprintf(`INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
		 SELECT '/newer/item-' || lpad(g::text, 5, '0') || '.jpg',
		        (ARRAY[%s])[1 + ((g - 1) %% %d)],
		        1,
		        now() - ((50001 - g) || ' seconds')::interval,
		        now(),
		        'newer-' || g
		 FROM generate_series(1, 50000) g`, strings.Join(idList, ","), newerOwnerCount),
		`ANALYZE resources`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	scopedHistorical := ctx.WithPrincipal(&auth.Principal{
		UserID:       77,
		Role:         models.RoleUser,
		ScopeGroupID: &historicalOwner.ID,
	})

	cases := []struct {
		name               string
		targetCtx          *MahresourcesContext
		query              *query_models.ResourceSearchQuery
		stmtBase           string
		requireOwnerCreate bool
	}{
		{
			name:               "direct_owner_id",
			targetCtx:          ctx,
			query:              &query_models.ResourceSearchQuery{NamePrefix: "/", OwnerId: historicalOwner.ID},
			stmtBase:           "np_r67_owner",
			requireOwnerCreate: true,
		},
		{
			name:               "single_group_subtree_scope",
			targetCtx:          scopedHistorical,
			query:              &query_models.ResourceSearchQuery{NamePrefix: "/"},
			stmtBase:           "np_r67_scoped",
			requireOwnerCreate: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{"auto", "force_generic_plan"} {
				t.Run("plan_cache_mode="+mode, func(t *testing.T) {
					err := db.Connection(func(conn *gorm.DB) error {
						conn = conn.Session(&gorm.Session{})
						if err := conn.Exec("SET plan_cache_mode = " + mode).Error; err != nil {
							return err
						}
						defer conn.Exec("RESET plan_cache_mode")

						pinned := *tc.targetCtx
						pinned.db = conn.WithContext(tc.targetCtx.db.Statement.Context)

						got, err := pinned.GetResources(0, 50, tc.query)
						if err != nil {
							t.Fatalf("GetResources: %v", err)
						}
						if len(got) != 50 {
							t.Fatalf("GetResources returned %d rows, want 50", len(got))
						}
						if got[0].Name != "/hist/item-500.jpg" || got[49].Name != "/hist/item-451.jpg" {
							t.Fatalf("unexpected rows: first=%q last=%q", got[0].Name, got[49].Name)
						}
						for _, r := range got {
							if r.OwnerId == nil || *r.OwnerId != historicalOwner.ID {
								t.Fatalf("leaked non-historical owner row: %+v", r)
							}
						}

						plan := explainProductionListQuery(t, conn, &pinned, tc.stmtBase+"_"+mode, 0, 50, tc.query)
						t.Logf("[R6-7 %s %s] EXPLAIN ANALYZE:\n%s", tc.name, mode, plan)
						if tc.requireOwnerCreate || mode == "force_generic_plan" {
							if !strings.Contains(plan, "idx_resources_owner_created") {
								t.Errorf("expected recent_hits to use idx_resources_owner_created:\n%s", plan)
							}
						} else if !strings.Contains(plan, "idx_resources_owner_created") && !strings.Contains(plan, "idx_resources_owner_id") {
							t.Errorf("expected recent_hits to seek by owner index:\n%s", plan)
						}
						if removed := totalRowsRemovedByFilter(plan); removed != 0 {
							t.Errorf("expected 0 rows removed by filter (should not scan newer owners), got %d:\n%s", removed, plan)
						}
						if !strings.Contains(plan, "(never executed)") {
							t.Errorf("expected slow_page to be skipped via One-Time Filter (never executed / loops=0):\n%s", plan)
						}
						return nil
					})
					if err != nil {
						t.Fatalf("connection block: %v", err)
					}
				})
			}
		})
	}

	// R7-8: When a historical owner has 3,500 rows all sharing the EXACT same
	// created_at timestamp (plus the 50,000 newer rows from other owners),
	// idx_resources_owner_created_id (owner_id, created_at, id) lets PostgreSQL
	// satisfy ORDER BY created_at DESC, id DESC LIMIT N with a Backward index
	// scan reading only the page/window rows — NO sort on the tied timestamps
	// and slow_page (never executed) under BOTH auto and force_generic_plan.
	t.Run("tied_timestamps_3500_rows_owner_created_id_index", func(t *testing.T) {
		tiedOwner := &models.Group{Name: "tied-ts-owner"}
		if err := db.Create(tiedOwner).Error; err != nil {
			t.Fatalf("create tiedOwner: %v", err)
		}
		if err := db.Exec(`
			INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
			SELECT '/tied-owner/item-' || lpad(g::text, 4, '0') || '.jpg',
			       ?,
			       1,
			       '2020-01-01 00:00:00+00'::timestamptz,
			       now(),
			       'tied-owner-' || g
			FROM generate_series(1, 3500) g`, tiedOwner.ID).Error; err != nil {
			t.Fatalf("seed 3500 tied-timestamp rows: %v", err)
		}
		if err := db.Exec(`ANALYZE resources`).Error; err != nil {
			t.Fatalf("ANALYZE resources: %v", err)
		}

		qTied := &query_models.ResourceSearchQuery{NamePrefix: "/", OwnerId: tiedOwner.ID}
		for _, mode := range []string{"auto", "force_generic_plan"} {
			t.Run("plan_cache_mode="+mode, func(t *testing.T) {
				err := db.Connection(func(conn *gorm.DB) error {
					conn = conn.Session(&gorm.Session{})
					if err := conn.Exec("SET plan_cache_mode = " + mode).Error; err != nil {
						return err
					}
					defer conn.Exec("RESET plan_cache_mode")

					pinned := *ctx
					pinned.db = conn

					got, err := pinned.GetResources(0, 50, qTied)
					if err != nil {
						t.Fatalf("GetResources: %v", err)
					}
					if len(got) != 50 {
						t.Fatalf("GetResources returned %d rows, want 50", len(got))
					}
					if got[0].Name != "/tied-owner/item-3500.jpg" || got[49].Name != "/tied-owner/item-3451.jpg" {
						t.Fatalf("unexpected tied-timestamp rows: first=%q last=%q", got[0].Name, got[49].Name)
					}
					for i := 1; i < len(got); i++ {
						if got[i].ID >= got[i-1].ID {
							t.Fatalf("expected strictly descending IDs on tied timestamps, got %d after %d", got[i].ID, got[i-1].ID)
						}
					}

					plan := explainProductionListQuery(t, conn, &pinned, "np_r78_tied_"+mode, 0, 50, qTied)
					t.Logf("[R7-8 tied %s] EXPLAIN ANALYZE:\n%s", mode, plan)
					if !strings.Contains(plan, "Index Scan Backward using idx_resources_owner_created_id") &&
						!strings.Contains(plan, "Index Only Scan Backward using idx_resources_owner_created_id") {
						t.Errorf("expected Backward index scan on idx_resources_owner_created_id:\n%s", plan)
					}
					// Extract just the `CTE recent_hits` subtree (all lines more
					// deeply indented than the `CTE recent_hits` header) and
					// verify there is NO Sort / Incremental Sort over the 3,500
					// tied timestamps.
					var recentLines []string
					inRecent := false
					cteIndent := 0
					for _, line := range strings.Split(plan, "\n") {
						trimmed := strings.TrimLeft(line, " ")
						indent := len(line) - len(trimmed)
						if !inRecent {
							if strings.HasPrefix(trimmed, "CTE recent_hits") {
								inRecent = true
								cteIndent = indent
								recentLines = append(recentLines, line)
							}
							continue
						}
						if trimmed != "" && indent <= cteIndent {
							break
						}
						recentLines = append(recentLines, line)
					}
					if len(recentLines) == 0 {
						t.Fatalf("expected CTE recent_hits in plan:\n%s", plan)
					}
					recentSection := strings.Join(recentLines, "\n")
					if strings.Contains(recentSection, "Sort ") || strings.Contains(recentSection, "Sort\n") || strings.Contains(recentSection, "Incremental Sort") {
						t.Errorf("recent_hits CTE sorted tied timestamps instead of reading idx_resources_owner_created_id in order:\n%s", recentSection)
					}
					if !strings.Contains(recentSection, "rows=50 loops=1") {
						t.Errorf("expected idx_resources_owner_created_id scan to stop at 50 rows instead of scanning all 3,500 tied rows:\n%s", recentSection)
					}
					if removed := totalRowsRemovedByFilter(plan); removed != 0 {
						t.Errorf("expected 0 rows removed by filter, got %d:\n%s", removed, plan)
					}
					if !strings.Contains(plan, "(never executed)") {
						t.Errorf("expected slow_page to be skipped (never executed):\n%s", plan)
					}
					return nil
				})
				if err != nil {
					t.Fatalf("connection block: %v", err)
				}
			})
		}
	})
}

// R8-4, R11-10 & R11-12: On non-UTF-8 PostgreSQL databases (e.g. WIN1252,
// LATIN1, and SQL_ASCII):
//  1. EnsureResourceListIndexes creates chronological/adjacent indexes while
//     skipping the unused dedicated prefix indexes (idx_resources_name_prefix
//     and idx_resources_owner_name_prefix).
//  2. PostgresSupportsBinaryUTF8Prefix detects non-UTF-8 server_encoding
//     (including inside a single-connection transaction) and falls back to
//     substring(convert_to(col, 'UTF8') FROM 1 FOR ?) = ? with UTF-8 bytea
//     parameters so representable prefixes (including those whose Unicode
//     successor is unrepresentable, like 'ÿ' on LATIN1 or 'Ž' on WIN1252) match
//     accurately AND unrepresentable prefixes (like emoji '/😀/' on LATIN1 or
//     WIN1252) return 0 rows cleanly with zero encoding error.
func TestNamePrefixNonUTF8ServerEncoding_Postgres(t *testing.T) {
	adminDB, adminDSN := pgContainer.CreateTestDBWithDSN(t)

	// Sanity check: default UTF8 database reports true.
	if !database_scopes.PostgresSupportsBinaryUTF8Prefix(adminDB) {
		t.Fatal("default UTF8 PostgreSQL DB reported PostgresSupportsBinaryUTF8Prefix = false, want true")
	}

	type extraPrefixCheck struct {
		prefix string
		want   []string
	}
	cases := []struct {
		name              string
		encoding          string
		clientEncoding    string
		seed              []string
		prefix            string
		want              []string
		extraChecks       []extraPrefixCheck
		wantOctetLenFirst int
	}{
		{
			name:           "WIN1252_no_false_match_between_0x8E_and_0x9E",
			encoding:       "WIN1252",
			clientEncoding: "UTF8",
			seed:           []string{"Žfoo", "“bar", "žbaz", "Zfoo", "/€/price.jpg", "/café/menu.jpg"},
			prefix:         "Ž",
			want:           []string{"Žfoo"},
			extraChecks: []extraPrefixCheck{
				{prefix: "/😀/", want: nil}, // unrepresentable in WIN1252 -> 0 rows, no error
				{prefix: "/€/", want: []string{"/€/price.jpg"}},
				{prefix: "/café/", want: []string{"/café/menu.jpg"}},
			},
			wantOctetLenFirst: 4, // 0x8E + "foo"
		},
		{
			name:           "LATIN1_no_encoding_error_on_0xFF_successor",
			encoding:       "LATIN1",
			clientEncoding: "UTF8",
			seed:           []string{"ÿfoo", "zfoo", "ýfoo", "þfoo", "/ÿ/item.jpg", "/café/menu.jpg"},
			prefix:         "ÿ",
			want:           []string{"ÿfoo"},
			extraChecks: []extraPrefixCheck{
				{prefix: "/😀/", want: nil}, // unrepresentable in LATIN1 -> 0 rows, no error
				{prefix: "/ÿ", want: []string{"/ÿ/item.jpg"}},
				{prefix: "/café/", want: []string{"/café/menu.jpg"}},
			},
			wantOctetLenFirst: 4, // 0xFF + "foo"
		},
		{
			name:              "SQL_ASCII_exact_multibyte_prefix",
			encoding:          "SQL_ASCII",
			clientEncoding:    "UTF8",
			seed:              []string{"Žfoo", "“bar", "žbaz"},
			prefix:            "Ž",
			want:              []string{"Žfoo"},
			wantOctetLenFirst: 5, // 2 raw UTF-8 bytes + "foo"
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dbName := fmt.Sprintf("np_%s_%d", strings.ToLower(tc.encoding), time.Now().UnixNano())
			createSQL := fmt.Sprintf(
				`CREATE DATABASE %s TEMPLATE template0 ENCODING '%s' LC_COLLATE 'C' LC_CTYPE 'C'`,
				dbName, tc.encoding,
			)
			if err := adminDB.Exec(createSQL).Error; err != nil {
				t.Fatalf("create %s database: %v", tc.encoding, err)
			}
			t.Cleanup(func() {
				_ = adminDB.Exec(fmt.Sprintf(`DROP DATABASE IF EXISTS %s WITH (FORCE)`, dbName)).Error
			})

			u, err := url.Parse(adminDSN)
			if err != nil {
				t.Fatalf("parse adminDSN: %v", err)
			}
			u.Path = "/" + dbName
			q := u.Query()
			q.Set("client_encoding", tc.clientEncoding)
			u.RawQuery = q.Encode()
			encDB, err := gorm.Open(pgdriver.Open(u.String()), &gorm.Config{
				Logger:                                   logger.Discard,
				DisableForeignKeyConstraintWhenMigrating: true,
			})
			if err != nil {
				t.Fatalf("open %s db: %v", tc.encoding, err)
			}
			sqlDB, err := encDB.DB()
			if err != nil {
				t.Fatalf("encDB.DB: %v", err)
			}
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { _ = sqlDB.Close() })

			var serverEnc string
			if err := encDB.Raw("SHOW server_encoding").Scan(&serverEnc).Error; err != nil {
				t.Fatalf("SHOW server_encoding: %v", err)
			}
			if !strings.EqualFold(strings.TrimSpace(serverEnc), tc.encoding) {
				t.Fatalf("server_encoding = %q, want %q", serverEnc, tc.encoding)
			}
			var clientEnc string
			if err := encDB.Raw("SHOW client_encoding").Scan(&clientEnc).Error; err != nil {
				t.Fatalf("SHOW client_encoding: %v", err)
			}
			if !strings.EqualFold(strings.TrimSpace(clientEnc), tc.clientEncoding) {
				t.Fatalf("client_encoding = %q, want %q", clientEnc, tc.clientEncoding)
			}

			if err := encDB.AutoMigrate(
				&models.Resource{}, &models.Group{}, &models.Tag{}, &models.Note{},
				&models.Category{}, &models.ResourceCategory{}, &models.Series{},
				&models.NoteType{},
			); err != nil {
				t.Fatalf("migrate %s db: %v", tc.encoding, err)
			}
			defaultRC := &models.ResourceCategory{Name: "Default"}
			defaultRC.ID = 1
			if err := encDB.FirstOrCreate(defaultRC, 1).Error; err != nil {
				t.Fatalf("seed default resource category: %v", err)
			}
			if err := models.EnsureResourceListIndexes(encDB); err != nil {
				t.Fatalf("EnsureResourceListIndexes on %s db: %v", tc.encoding, err)
			}

			// R11-12: Non-UTF-8 PostgreSQL databases must create the
			// chronological/adjacent indexes and SKIP the unused dedicated
			// prefix indexes.
			var pgIndexNames []string
			if err := encDB.Raw(`SELECT c.relname FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid WHERE i.indrelid = 'resources'::regclass`).Scan(&pgIndexNames).Error; err != nil {
				t.Fatalf("[%s] list resources indexes: %v", tc.encoding, err)
			}
			havePGIdx := make(map[string]bool, len(pgIndexNames))
			for _, name := range pgIndexNames {
				havePGIdx[name] = true
			}
			for _, wantIdx := range []string{
				"idx_resources_owner_created_id",
				"idx_resources_adjacent_created",
				"idx_resources_created_at_id",
			} {
				if !havePGIdx[wantIdx] {
					t.Errorf("[%s] expected %s to be created; got %v", tc.encoding, wantIdx, pgIndexNames)
				}
			}
			for _, skipIdx := range []string{
				"idx_resources_name_prefix",
				"idx_resources_owner_name_prefix",
			} {
				if havePGIdx[skipIdx] {
					t.Errorf("[%s] expected unused prefix index %s to be skipped on non-UTF-8 Postgres; got %v", tc.encoding, skipIdx, pgIndexNames)
				}
			}

			for i, name := range tc.seed {
				r := &models.Resource{
					Name:               name,
					ResourceCategoryId: 1,
					Hash:               fmt.Sprintf("%s-%d", tc.encoding, i),
				}
				if err := encDB.Create(r).Error; err != nil {
					t.Fatalf("insert %q on %s db: %v", name, tc.encoding, err)
				}
			}

			// Verify the first seeded string was actually stored in the target
			// server encoding (e.g. 1 byte for 'Ž' in WIN1252 or 'ÿ' in LATIN1).
			var firstOctetLen int
			if err := encDB.Raw("SELECT octet_length(name) FROM resources WHERE name = ?", tc.seed[0]).Scan(&firstOctetLen).Error; err != nil {
				t.Fatalf("octet_length(%q): %v", tc.seed[0], err)
			}
			if firstOctetLen != tc.wantOctetLenFirst {
				t.Fatalf("[%s] octet_length(%q) = %d, want %d", tc.encoding, tc.seed[0], firstOctetLen, tc.wantOctetLenFirst)
			}

			// Prove the raw Unicode-scalar range bounds would indeed fail on
			// WIN1252 (false positive on '“bar') and LATIN1 (encoding error on 'Ā').
			lower, upper, hasUpper := database_scopes.PrefixRangeBounds(tc.prefix)
			if tc.encoding == "WIN1252" && hasUpper {
				var rawRangeCount int64
				if err := encDB.Raw(`SELECT count(*) FROM resources WHERE name COLLATE pg_catalog."C" >= ? AND name COLLATE pg_catalog."C" < ?`, lower, upper).Scan(&rawRangeCount).Error; err != nil {
					t.Fatalf("WIN1252 raw range sanity check: %v", err)
				}
				if rawRangeCount < 2 {
					t.Fatalf("expected raw UTF-8 range bounds on WIN1252 to falsely admit '“bar' (>= 2 rows), got %d", rawRangeCount)
				}
			}
			if tc.encoding == "LATIN1" && hasUpper {
				var rawRangeCount int64
				if err := encDB.Raw(`SELECT count(*) FROM resources WHERE name COLLATE pg_catalog."C" >= ? AND name COLLATE pg_catalog."C" < ?`, lower, upper).Scan(&rawRangeCount).Error; err == nil {
					t.Fatalf("expected raw UTF-8 range bound %q on LATIN1 to fail encoding, got count=%d", upper, rawRangeCount)
				}
			}

			encCtx := NewMahresourcesContext(afero.NewMemMapFs(), encDB, nil, &MahresourcesConfig{
				DbType: constants.DbTypePosgres,
			})

			// Probe on cache miss inside a transaction with SetMaxOpenConns(1)
			// to ensure SHOW server_encoding uses the active tx ConnPool and
			// never deadlocks.
			if err := encCtx.WithTransaction(func(txCtx *MahresourcesContext) error {
				if database_scopes.PostgresSupportsBinaryUTF8Prefix(txCtx.db) {
					t.Fatalf("PostgresSupportsBinaryUTF8Prefix(%s tx) = true, want false", tc.encoding)
				}
				gotTx, err := txCtx.GetResources(0, 50, &query_models.ResourceSearchQuery{NamePrefix: tc.prefix})
				if err != nil {
					return fmt.Errorf("tx GetResources(%q): %w", tc.prefix, err)
				}
				gotTxNames := make([]string, len(gotTx))
				for i, r := range gotTx {
					gotTxNames[i] = r.Name
				}
				slices.Sort(gotTxNames)
				if !slices.Equal(gotTxNames, tc.want) {
					t.Fatalf("[%s tx] GetResources(%q) = %v, want %v", tc.encoding, tc.prefix, gotTxNames, tc.want)
				}
				return nil
			}); err != nil {
				t.Fatalf("WithTransaction on %s db: %v", tc.encoding, err)
			}

			got, err := encCtx.GetResources(0, 50, &query_models.ResourceSearchQuery{NamePrefix: tc.prefix})
			if err != nil {
				t.Fatalf("[%s] GetResources(%q): %v", tc.encoding, tc.prefix, err)
			}
			gotNames := make([]string, len(got))
			for i, r := range got {
				gotNames[i] = r.Name
			}
			slices.Sort(gotNames)
			if !slices.Equal(gotNames, tc.want) {
				t.Fatalf("[%s] GetResources(%q) = %v, want %v", tc.encoding, tc.prefix, gotNames, tc.want)
			}

			cnt, err := encCtx.GetResourceCount(&query_models.ResourceSearchQuery{NamePrefix: tc.prefix})
			if err != nil {
				t.Fatalf("[%s] GetResourceCount(%q): %v", tc.encoding, tc.prefix, err)
			}
			if cnt != int64(len(tc.want)) {
				t.Fatalf("[%s] GetResourceCount(%q) = %d, want %d", tc.encoding, tc.prefix, cnt, len(tc.want))
			}

			// R11-10: Verify unrepresentable emoji prefixes return 0 rows with
			// zero encoding error, and additional representable prefixes match
			// accurately for both GetResources and GetResourceCount.
			for _, extra := range tc.extraChecks {
				gotExtra, err := encCtx.GetResources(0, 50, &query_models.ResourceSearchQuery{NamePrefix: extra.prefix})
				if err != nil {
					t.Fatalf("[%s] GetResources(%q): %v", tc.encoding, extra.prefix, err)
				}
				var gotExtraNames []string
				for _, r := range gotExtra {
					gotExtraNames = append(gotExtraNames, r.Name)
				}
				slices.Sort(gotExtraNames)
				if !slices.Equal(gotExtraNames, extra.want) {
					t.Fatalf("[%s] GetResources(%q) = %v, want %v", tc.encoding, extra.prefix, gotExtraNames, extra.want)
				}
				cntExtra, err := encCtx.GetResourceCount(&query_models.ResourceSearchQuery{NamePrefix: extra.prefix})
				if err != nil {
					t.Fatalf("[%s] GetResourceCount(%q): %v", tc.encoding, extra.prefix, err)
				}
				if cntExtra != int64(len(extra.want)) {
					t.Fatalf("[%s] GetResourceCount(%q) = %d, want %d", tc.encoding, extra.prefix, cntExtra, len(extra.want))
				}
			}
		})
	}
}

// R8-8: A malformed sibling planned index in the same ensurePlannedIndexes
// batch (for example idx_resources_name_prefix mistakenly indexing
// (created_at, id) while idx_resources_created_at_id is missing) must NOT be
// accepted as an equivalent index for idx_resources_created_at_id, because the
// later iteration will drop and rebuild idx_resources_name_prefix onto
// (name COLLATE pg_catalog."C"). Both indexes must end up present with their
// exact planned definitions.
func TestNamePrefixIndex_MalformedSiblingNotTreatedAsEquivalent_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	for _, stmt := range []string{
		`DROP INDEX IF EXISTS idx_resources_created_at_id`,
		`DROP INDEX IF EXISTS idx_resources_name_prefix`,
		`CREATE INDEX idx_resources_name_prefix ON resources (created_at, id)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup %q: %v", stmt, err)
		}
	}

	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	createdDef, _, createdCols, _ := inspectPostgresIndexInfo(t, db, "idx_resources_created_at_id")
	if createdCols != "created_at,id" || !strings.Contains(createdDef, "USING btree (created_at, id)") {
		t.Fatalf("idx_resources_created_at_id missing or wrong: def=%q keyCols=%q", createdDef, createdCols)
	}

	prefixDef, prefixColl, prefixCols, _ := inspectPostgresIndexInfo(t, db, "idx_resources_name_prefix")
	if prefixCols != "name" || prefixColl != "pg_catalog.C" || !strings.Contains(prefixDef, `USING btree (name COLLATE "C")`) {
		t.Fatalf("idx_resources_name_prefix missing or wrong: def=%q coll=%q keyCols=%q", prefixDef, prefixColl, prefixCols)
	}
}

// R8-13: Ordering idx_resources_owner_created_id ahead of
// idx_resources_owner_created lets fresh PostgreSQL databases create only
// idx_resources_owner_created_id and skip the redundant
// idx_resources_owner_created, while existing databases that already have a
// healthy idx_resources_owner_created preserve it untouched.
func TestNamePrefixIndex_FreshDBSkipsRedundantOwnerCreated_Postgres(t *testing.T) {
	t.Run("fresh_db_skips_redundant_owner_created", func(t *testing.T) {
		ctx := newMassEditPGContext(t)
		db := ctx.db

		for _, stmt := range []string{
			`DROP INDEX IF EXISTS idx_resources_owner_created`,
			`DROP INDEX IF EXISTS idx_resources_owner_created_id`,
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("setup %q: %v", stmt, err)
			}
		}

		if err := models.EnsureResourceListIndexes(db); err != nil {
			t.Fatalf("EnsureResourceListIndexes pass 1: %v", err)
		}

		def, _, keyCols, node1 := inspectPostgresIndexInfo(t, db, "idx_resources_owner_created_id")
		if keyCols != "owner_id,created_at,id" || !strings.Contains(def, "USING btree (owner_id, created_at, id)") {
			t.Fatalf("idx_resources_owner_created_id mismatch: def=%q keyCols=%q", def, keyCols)
		}

		var redundantCount int64
		if err := db.Raw(`SELECT count(*) FROM pg_class WHERE relkind = 'i' AND relname = 'idx_resources_owner_created'`).Scan(&redundantCount).Error; err != nil {
			t.Fatalf("check idx_resources_owner_created: %v", err)
		}
		if redundantCount != 0 {
			t.Fatalf("EnsureResourceListIndexes redundantly created idx_resources_owner_created on fresh PG DB (count=%d)", redundantCount)
		}

		// Second pass is idempotent: does not rebuild idx_resources_owner_created_id
		// and still does not create idx_resources_owner_created.
		if err := models.EnsureResourceListIndexes(db); err != nil {
			t.Fatalf("EnsureResourceListIndexes pass 2: %v", err)
		}
		_, _, _, node2 := inspectPostgresIndexInfo(t, db, "idx_resources_owner_created_id")
		if node1 != node2 {
			t.Fatalf("idempotent pass rebuilt idx_resources_owner_created_id (%d -> %d)", node1, node2)
		}
		if err := db.Raw(`SELECT count(*) FROM pg_class WHERE relkind = 'i' AND relname = 'idx_resources_owner_created'`).Scan(&redundantCount).Error; err != nil {
			t.Fatalf("recheck idx_resources_owner_created: %v", err)
		}
		if redundantCount != 0 {
			t.Fatalf("idempotent pass created redundant idx_resources_owner_created (count=%d)", redundantCount)
		}
	})

	t.Run("existing_healthy_owner_created_is_preserved", func(t *testing.T) {
		ctx := newMassEditPGContext(t)
		db := ctx.db

		for _, stmt := range []string{
			`DROP INDEX IF EXISTS idx_resources_owner_created`,
			`DROP INDEX IF EXISTS idx_resources_owner_created_id`,
			`CREATE INDEX idx_resources_owner_created ON resources (owner_id, created_at)`,
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("setup %q: %v", stmt, err)
			}
		}
		_, _, _, existingNode := inspectPostgresIndexInfo(t, db, "idx_resources_owner_created")

		if err := models.EnsureResourceListIndexes(db); err != nil {
			t.Fatalf("EnsureResourceListIndexes on upgrade DB: %v", err)
		}
		defOld, _, colsOld, afterOldNode := inspectPostgresIndexInfo(t, db, "idx_resources_owner_created")
		if colsOld != "owner_id,created_at" || afterOldNode != existingNode {
			t.Fatalf("existing healthy idx_resources_owner_created was altered: def=%q cols=%q node %d -> %d", defOld, colsOld, existingNode, afterOldNode)
		}
		defNew, _, colsNew, _ := inspectPostgresIndexInfo(t, db, "idx_resources_owner_created_id")
		if colsNew != "owner_id,created_at,id" || !strings.Contains(defNew, "USING btree (owner_id, created_at, id)") {
			t.Fatalf("idx_resources_owner_created_id not created on upgrade DB: def=%q cols=%q", defNew, colsNew)
		}
	})
}

// R9-10: On PostgreSQL 16, buildPostgresNamePrefixPageQuery with 5,000 IDs must
// deduplicate and JSON-marshal query.Ids once and bind the JSON payload AT MOST
// ONCE in a shared `requested_ids AS MATERIALIZED` CTE, executing cleanly under
// both auto and force_generic_plan, while all-overflow (>math.MaxInt64) IDs
// short-circuit cleanly with 1 = 0 without losing validation errors.
func TestNamePrefixLargeIDsSingleJSONBind_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	// Seed 2,500 recent noise rows so /old/ exercises slow_page while /recent/
	// exercises recent_hits.
	if err := db.Exec(`
		INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		SELECT '/noise/' || lpad(g::text, 4, '0') || '.jpg',
		       1,
		       '2025-06-01 00:00:00+00'::timestamptz + (g || ' seconds')::interval,
		       now(),
		       'pg-r910-n-' || g
		FROM generate_series(1, 2500) g`).Error; err != nil {
		t.Fatalf("seed noise: %v", err)
	}

	oldMatch := &models.Resource{
		Name:               "/old/pg-r910-target.jpg",
		ResourceCategoryId: 1,
		CreatedAt:          time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	recentMatch := &models.Resource{
		Name:               "/recent/pg-r910-target.jpg",
		ResourceCategoryId: 1,
		CreatedAt:          time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	otherExcluded := &models.Resource{
		Name:               "/old/pg-r910-excluded.jpg",
		ResourceCategoryId: 1,
		CreatedAt:          time.Date(2019, 1, 2, 0, 0, 0, 0, time.UTC),
	}
	for _, r := range []*models.Resource{oldMatch, recentMatch, otherExcluded} {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("seed %q: %v", r.Name, err)
		}
	}
	if err := db.Exec(`ANALYZE resources`).Error; err != nil {
		t.Fatalf("ANALYZE: %v", err)
	}

	const numIDs = 5000
	ids := make([]uint, numIDs)
	ids[0] = oldMatch.ID
	ids[1] = recentMatch.ID
	for i := 2; i < numIDs; i++ {
		ids[i] = uint(5_000_000 + i)
	}
	prepared := database_scopes.PrepareResourceIDFilter(ids)
	wantPayload := prepared.EncodedJSON()

	countJSONBindings := func(vars []any) int {
		n := 0
		for _, v := range vars {
			if s, ok := v.(string); ok && s == wantPayload {
				n++
			}
		}
		return n
	}

	inspectPGSQL := func(offset, limit int, q *query_models.ResourceSearchQuery) (string, []any) {
		t.Helper()
		listDB, err := ctx.buildResourceListQuery(offset, limit, q)
		if err != nil {
			t.Fatalf("buildResourceListQuery: %v", err)
		}
		stmt := listDB.Session(&gorm.Session{DryRun: true}).Find(&[]models.Resource{}).Statement
		if stmt.Error != nil {
			t.Fatalf("DryRun: %v", stmt.Error)
		}
		return stmt.SQL.String(), stmt.Vars
	}

	for _, tc := range []struct {
		name   string
		prefix string
		wantID uint
	}{
		{"dual_branch_fallback_old", "/old/", oldMatch.ID},
		{"dual_branch_recent_hit", "/recent/", recentMatch.ID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := &query_models.ResourceSearchQuery{NamePrefix: tc.prefix, Ids: ids}
			prodSQL, prodVars := inspectPGSQL(0, 50, q)
			if got := strings.Count(prodSQL, "jsonb_array_elements_text("); got != 1 {
				t.Fatalf("jsonb_array_elements_text count = %d, want 1\nSQL:\n%s", got, prodSQL)
			}
			if !strings.Contains(prodSQL, "requested_ids AS MATERIALIZED") {
				t.Fatalf("expected shared requested_ids CTE\nSQL:\n%s", prodSQL)
			}
			if got := countJSONBindings(prodVars); got != 1 {
				t.Fatalf("5,000-ID JSON payload bound %d times in Postgres SQL vars, want exactly 1", got)
			}

			for _, mode := range []string{"auto", "force_generic_plan"} {
				err := db.Connection(func(conn *gorm.DB) error {
					conn = conn.Session(&gorm.Session{})
					if err := conn.Exec("SET plan_cache_mode = " + mode).Error; err != nil {
						return err
					}
					defer conn.Exec("RESET plan_cache_mode")

					pinned := *ctx
					pinned.db = conn

					got, err := pinned.GetResources(0, 50, q)
					if err != nil {
						return fmt.Errorf("[%s] GetResources: %w", mode, err)
					}
					if len(got) != 1 || got[0].ID != tc.wantID {
						return fmt.Errorf("[%s] GetResources returned %+v, want [%d]", mode, got, tc.wantID)
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
		})
	}

	t.Run("single_branch_deep_offset", func(t *testing.T) {
		q := &query_models.ResourceSearchQuery{NamePrefix: "/old/", Ids: ids}
		prodSQL, prodVars := inspectPGSQL(namePrefixMaxRecentWindow+10, 50, q)
		if strings.Contains(prodSQL, "recent_hits") {
			t.Fatalf("expected single-branch query without recent_hits")
		}
		if got := strings.Count(prodSQL, "jsonb_array_elements_text("); got != 1 {
			t.Fatalf("single-branch jsonb_array_elements_text count = %d, want 1", got)
		}
		if got := countJSONBindings(prodVars); got != 1 {
			t.Fatalf("single-branch 5,000-ID JSON payload bound %d times, want 1", got)
		}
		got, err := ctx.GetResources(namePrefixMaxRecentWindow+10, 50, q)
		if err != nil {
			t.Fatalf("single-branch GetResources: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("single-branch deep offset returned %d rows, want 0", len(got))
		}
	})

	if strconv.IntSize >= 64 {
		t.Run("all_overflow_ids_short_circuit_and_keep_validation", func(t *testing.T) {
			overflowIDs := make([]uint, 600)
			for i := range overflowIDs {
				overflowIDs[i] = uint(math.MaxInt64) + 1 + uint(i)
			}
			q := &query_models.ResourceSearchQuery{NamePrefix: "/old/", Ids: overflowIDs}
			prodSQL, _ := inspectPGSQL(0, 50, q)
			if strings.Contains(prodSQL, "recent_hits") || strings.Contains(prodSQL, "jsonb_array_elements_text") {
				t.Fatalf("expected all-overflow IDs to short-circuit cleanly, got SQL:\n%s", prodSQL)
			}
			if !strings.Contains(prodSQL, "1 = 0") {
				t.Fatalf("expected 1 = 0 short-circuit, got SQL:\n%s", prodSQL)
			}
			got, err := ctx.GetResources(0, 50, q)
			if err != nil {
				t.Fatalf("GetResources with all-overflow IDs: %v", err)
			}
			if len(got) != 0 {
				t.Fatalf("all-overflow IDs returned %d rows, want 0", len(got))
			}

			qBadDate := &query_models.ResourceSearchQuery{
				NamePrefix:   "/old/",
				Ids:          overflowIDs,
				CreatedAfter: "not-a-date",
			}
			if _, err := ctx.GetResources(0, 50, qBadDate); !errors.Is(err, database_scopes.ErrInvalidDateFilter) {
				t.Fatalf("all-overflow IDs + invalid date err = %v, want ErrInvalidDateFilter", err)
			}
		})
	}
}

var pgBuffersSharedRe = regexp.MustCompile(`Buffers:\s*shared(?:\s+hit=(\d+))?(?:\s+read=(\d+))?`)

func totalSharedBuffers(plan string) int64 {
	// Return the top-level (first) Buffers line, which is PostgreSQL's cumulative
	// shared buffer hit+read count for the whole plan.
	m := pgBuffersSharedRe.FindStringSubmatch(plan)
	if m == nil {
		return 0
	}
	var total int64
	if m[1] != "" {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			total += n
		}
	}
	if m[2] != "" {
		if n, err := strconv.ParseInt(m[2], 10, 64); err == nil {
			total += n
		}
	}
	return total
}

// explainProductionCountQuery extracts the exact verbatim SQL and bind arguments
// built by GetResourceCount (via ResourceQuery) and runs EXPLAIN (ANALYZE, BUFFERS)
// via PREPARE / EXECUTE on conn so both auto and force_generic_plan exercise
// PostgreSQL's real planner on production count SQL.
func explainProductionCountQuery(t *testing.T, conn *gorm.DB, pinnedCtx *MahresourcesContext, stmtName string, q *query_models.ResourceSearchQuery) string {
	t.Helper()
	var n int64
	stmt := conn.Session(&gorm.Session{DryRun: true}).
		Model(&models.Resource{}).
		Scopes(database_scopes.ResourceQuery(q, true, conn, pinnedCtx.listVisibility())).
		Count(&n).Statement
	if stmt.Error != nil {
		t.Fatalf("DryRun count query: %v", stmt.Error)
	}
	prodSQL := stmt.SQL.String()
	prodVars := stmt.Vars

	if err := conn.Exec("PREPARE " + stmtName + " AS " + prodSQL).Error; err != nil {
		t.Fatalf("PREPARE %s failed: %v\nSQL:\n%s", stmtName, err, prodSQL)
	}
	defer conn.Exec("DEALLOCATE " + stmtName)

	formattedArgs := make([]string, len(prodVars))
	for i, v := range prodVars {
		formattedArgs[i] = formatPostgresLiteral(v)
	}
	execSQL := "EXPLAIN (ANALYZE, BUFFERS) EXECUTE " + stmtName
	if len(formattedArgs) > 0 {
		execSQL += "(" + strings.Join(formattedArgs, ", ") + ")"
	}
	var planLines []string
	if err := conn.Raw(execSQL).Scan(&planLines).Error; err != nil {
		t.Fatalf("EXPLAIN EXECUTE %s failed: %v\nSQL:\n%s\nArgs: %v", stmtName, err, prodSQL, prodVars)
	}
	return strings.Join(planLines, "\n")
}

// R10-8 & R11-1: PostgreSQL maintains composite idx_resources_owner_name_prefix
// on (owner_id, left(name, 256) COLLATE pg_catalog."C") so:
//   - Long names near PostgreSQL's single-column B-tree v4 limit (e.g. a
//     2,692-byte incompressible ASCII path or 300-rune 4-byte emoji path with a
//     non-null owner_id) never fail index creation or inserts.
//   - Selective owner + NamePrefix intersections (e.g. Owner A with 20k /other/
//     rows and Owner B with 20k /foo/ rows queried for OwnerId=A &
//     NamePrefix=/foo/) seek one composite B-tree range instead of intersecting
//     two huge sets, for both GetResources and GetResourceCount under auto and
//     force_generic_plan.
//   - Prefixes longer than 256 runes seek on left(name, 256) COLLATE "C" = ?
//     and apply exact full-name residual filtering.
func TestOwnerNamePrefixIndexAndSkewPlan_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	// R11-1: Generate deterministic incompressible 2,692-byte ASCII names (each
	// character varied via LCG across printable non-slash/slash path chars so
	// PostgreSQL TOAST cannot shrink them) plus 300-rune 4-byte emoji paths.
	incompressibleASCIIPath := func(seed uint64, targetBytes int) string {
		const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz-_"
		var b strings.Builder
		b.Grow(targetBytes)
		b.WriteByte('/')
		state := seed
		for b.Len() < targetBytes {
			if b.Len()%32 == 0 && b.Len() < targetBytes-1 {
				b.WriteByte('/')
				continue
			}
			state = state*6364136223846793005 + 1442695040888963407
			b.WriteByte(alphabet[(state>>32)%uint64(len(alphabet))])
		}
		return b.String()
	}

	longOwner := &models.Group{Name: "r11-1-long-name-owner"}
	if err := db.Create(longOwner).Error; err != nil {
		t.Fatalf("create longOwner: %v", err)
	}

	// Insert long names with non-null owner_id BEFORE EnsureResourceListIndexes
	// (testing upgrade/migration on existing long rows).
	preASCII := incompressibleASCIIPath(101, 2692)
	if len(preASCII) != 2692 {
		t.Fatalf("preASCII len = %d, want 2692", len(preASCII))
	}
	preEmoji := "/" + strings.Repeat("😀", 300) + "/pre.jpg"
	for i, name := range []string{preASCII, preEmoji} {
		r := &models.Resource{
			Name:               name,
			OwnerId:            &longOwner.ID,
			ResourceCategoryId: 1,
			Hash:               fmt.Sprintf("r11-1-pre-%d", i),
		}
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("pre-index insert len=%d failed: %v", len(name), err)
		}
	}

	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes pass 1 (with pre-existing 2692-byte & 300-emoji names): %v", err)
	}
	def, coll, keyCols, filenode1 := inspectPostgresIndexInfo(t, db, "idx_resources_owner_name_prefix")
	if !strings.Contains(def, `USING btree (owner_id, "left"(name, 256) COLLATE "C")`) || coll != ",pg_catalog.C" || keyCols != "owner_id," {
		t.Fatalf("idx_resources_owner_name_prefix mismatch: def=%q coll=%q keyCols=%q", def, coll, keyCols)
	}

	// Insert long names AFTER EnsureResourceListIndexes (testing live inserts).
	postASCII := incompressibleASCIIPath(202, 2692)
	postEmoji := "/" + strings.Repeat("🎉", 300) + "/post.jpg"
	for i, name := range []string{postASCII, postEmoji} {
		r := &models.Resource{
			Name:               name,
			OwnerId:            &longOwner.ID,
			ResourceCategoryId: 1,
			Hash:               fmt.Sprintf("r11-1-post-%d", i),
		}
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("post-index insert len=%d failed: %v", len(name), err)
		}
	}

	// Idempotent second pass does not rebuild idx_resources_owner_name_prefix.
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes pass 2: %v", err)
	}
	_, _, _, filenode2 := inspectPostgresIndexInfo(t, db, "idx_resources_owner_name_prefix")
	if filenode1 != filenode2 {
		t.Fatalf("idempotent pass rebuilt idx_resources_owner_name_prefix (relfilenode %d -> %d)", filenode1, filenode2)
	}

	// Repair pass replaces wrong-collation (owner_id, left(name, 256)),
	// wrong-length (owner_id, left(name, 128) COLLATE "C"), and older
	// full-column variants (tested after temporarily removing the 2,692-byte
	// rows so PG allows creating the legacy full-column index for the repair
	// check).
	for _, wrong := range []string{
		"CREATE INDEX idx_resources_owner_name_prefix ON resources (owner_id, left(name, 256))",
		`CREATE INDEX idx_resources_owner_name_prefix ON resources (owner_id, left(name, 128) COLLATE "C")`,
		"CREATE INDEX idx_resources_owner_name_prefix ON resources (owner_id, left(name, 256) text_pattern_ops)",
	} {
		if err := db.Exec("DROP INDEX idx_resources_owner_name_prefix").Error; err != nil {
			t.Fatalf("drop index: %v", err)
		}
		if err := db.Exec(wrong).Error; err != nil {
			t.Fatalf("create wrong index %q: %v", wrong, err)
		}
		if err := models.EnsureResourceListIndexes(db); err != nil {
			t.Fatalf("repair pass after %q: %v", wrong, err)
		}
		def, coll, keyCols, _ = inspectPostgresIndexInfo(t, db, "idx_resources_owner_name_prefix")
		if !strings.Contains(def, `USING btree (owner_id, "left"(name, 256) COLLATE "C")`) || coll != ",pg_catalog.C" || keyCols != "owner_id," {
			t.Fatalf("repaired idx_resources_owner_name_prefix after %q: def=%q coll=%q keyCols=%q", wrong, def, coll, keyCols)
		}
	}

	// Verify upgrading from an older full-column `(owner_id, name COLLATE "C")`
	// index on a separate table/clean state repairs it to `left(name, 256)`.
	t.Run("repairs_legacy_full_column_owner_name_index", func(t *testing.T) {
		legacyCtx := newMassEditPGContext(t)
		legacyDB := legacyCtx.db
		for _, stmt := range []string{
			`DROP INDEX IF EXISTS idx_resources_owner_name_prefix`,
			`CREATE INDEX idx_resources_owner_name_prefix ON resources (owner_id, name COLLATE pg_catalog."C")`,
		} {
			if err := legacyDB.Exec(stmt).Error; err != nil {
				t.Fatalf("setup legacy index %q: %v", stmt, err)
			}
		}
		_, _, legacyCols, legacyNode := inspectPostgresIndexInfo(t, legacyDB, "idx_resources_owner_name_prefix")
		if legacyCols != "owner_id,name" {
			t.Fatalf("expected legacy keyCols=owner_id,name, got %q", legacyCols)
		}
		if err := models.EnsureResourceListIndexes(legacyDB); err != nil {
			t.Fatalf("repair legacy index: %v", err)
		}
		rDef, rColl, rCols, rNode := inspectPostgresIndexInfo(t, legacyDB, "idx_resources_owner_name_prefix")
		if !strings.Contains(rDef, `USING btree (owner_id, "left"(name, 256) COLLATE "C")`) || rColl != ",pg_catalog.C" || rCols != "owner_id," || rNode == legacyNode {
			t.Fatalf("failed to repair legacy full-column index: def=%q coll=%q cols=%q node %d->%d", rDef, rColl, rCols, legacyNode, rNode)
		}
	})

	// Exact >256-rune prefix filtering with shared 260-rune head.
	shared260 := "/" + strings.Repeat("a", 259)
	longMatchA := &models.Resource{
		Name:               shared260 + "/alpha/file.jpg",
		OwnerId:            &longOwner.ID,
		ResourceCategoryId: 1,
		Hash:               "r11-1-long-alpha",
	}
	longMatchB := &models.Resource{
		Name:               shared260 + "/beta/file.jpg",
		OwnerId:            &longOwner.ID,
		ResourceCategoryId: 1,
		Hash:               "r11-1-long-beta",
	}
	for _, r := range []*models.Resource{longMatchA, longMatchB} {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("seed >256-rune row %q: %v", r.Name, err)
		}
	}
	gotAlpha, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
		OwnerId:    longOwner.ID,
		NamePrefix: shared260 + "/alpha/",
	})
	if err != nil {
		t.Fatalf(">256-rune GetResources(alpha): %v", err)
	}
	if len(gotAlpha) != 1 || gotAlpha[0].ID != longMatchA.ID {
		t.Fatalf(">256-rune GetResources(alpha) = %+v, want only [%d]", gotAlpha, longMatchA.ID)
	}
	cntAlpha, err := ctx.GetResourceCount(&query_models.ResourceSearchQuery{
		OwnerId:    longOwner.ID,
		NamePrefix: shared260 + "/alpha/",
	})
	if err != nil {
		t.Fatalf(">256-rune GetResourceCount(alpha): %v", err)
	}
	if cntAlpha != 1 {
		t.Fatalf(">256-rune GetResourceCount(alpha) = %d, want 1", cntAlpha)
	}
	gotGamma, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
		OwnerId:    longOwner.ID,
		NamePrefix: shared260 + "/gamma/",
	})
	if err != nil {
		t.Fatalf(">256-rune GetResources(gamma): %v", err)
	}
	if len(gotGamma) != 0 {
		t.Fatalf(">256-rune GetResources(gamma) returned %d rows, want 0", len(gotGamma))
	}
	gotPreASCII, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
		OwnerId:    longOwner.ID,
		NamePrefix: preASCII[:400],
	})
	if err != nil {
		t.Fatalf("400-char prefix on 2692-byte ASCII name: %v", err)
	}
	if len(gotPreASCII) != 1 || gotPreASCII[0].Name != preASCII {
		t.Fatalf("400-char prefix returned %d rows, want exact 2692-byte preASCII match", len(gotPreASCII))
	}
	gotPreEmoji, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
		OwnerId:    longOwner.ID,
		NamePrefix: "/" + strings.Repeat("😀", 280),
	})
	if err != nil {
		t.Fatalf("281-rune emoji prefix: %v", err)
	}
	if len(gotPreEmoji) != 1 || gotPreEmoji[0].Name != preEmoji {
		t.Fatalf("281-rune emoji prefix returned %d rows, want exact preEmoji match", len(gotPreEmoji))
	}

	// Skew benchmark/EXPLAIN: interleave Owner A (20,000 /other/ rows),
	// Owner B (20,000 /foo/ rows), and 40,000 unrelated /misc/ rows so heap
	// layout and selectivity reflect a multi-owner library rather than a
	// single-owner clustered bulk load.
	ownerA := &models.Group{Name: "r10-8-owner-a"}
	ownerB := &models.Group{Name: "r10-8-owner-b"}
	if err := db.Create(ownerA).Error; err != nil {
		t.Fatalf("create ownerA: %v", err)
	}
	if err := db.Create(ownerB).Error; err != nil {
		t.Fatalf("create ownerB: %v", err)
	}

	for _, stmt := range []string{
		fmt.Sprintf(`INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
		 SELECT CASE (g %% 4)
		            WHEN 0 THEN '/other/dir-' || (g %% 100) || '/item-' || lpad(g::text, 5, '0') || '.jpg'
		            WHEN 1 THEN '/foo/dir-' || (g %% 100) || '/item-' || lpad(g::text, 5, '0') || '.jpg'
		            ELSE '/misc-' || (g %% 200) || '/item-' || lpad(g::text, 5, '0') || '.jpg'
		        END,
		        CASE (g %% 4)
		            WHEN 0 THEN %d
		            WHEN 1 THEN %d
		            ELSE NULL
		        END,
		        1, now() - (g || ' seconds')::interval, now(), 'r108-' || g
		 FROM generate_series(1, 80000) g`, ownerA.ID, ownerB.ID),
		`VACUUM ANALYZE resources`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("seed skew: %v", err)
		}
	}

	qSkew := &query_models.ResourceSearchQuery{
		OwnerId:    ownerA.ID,
		NamePrefix: "/foo/",
	}

	verifyPlans := func(t *testing.T, label string, wantCount int64) {
		t.Helper()
		for _, mode := range []string{"auto", "force_generic_plan"} {
			t.Run(label+"/plan_cache_mode="+mode, func(t *testing.T) {
				err := db.Connection(func(conn *gorm.DB) error {
					conn = conn.Session(&gorm.Session{})
					if err := conn.Exec("SET plan_cache_mode = " + mode).Error; err != nil {
						return err
					}
					defer conn.Exec("RESET plan_cache_mode")

					pinned := *ctx
					pinned.db = conn

					gotRows, err := pinned.GetResources(0, 50, qSkew)
					if err != nil {
						return fmt.Errorf("GetResources: %w", err)
					}
					if int64(len(gotRows)) != wantCount {
						return fmt.Errorf("GetResources returned %d rows, want %d", len(gotRows), wantCount)
					}
					gotCount, err := pinned.GetResourceCount(qSkew)
					if err != nil {
						return fmt.Errorf("GetResourceCount: %w", err)
					}
					if gotCount != wantCount {
						return fmt.Errorf("GetResourceCount = %d, want %d", gotCount, wantCount)
					}

					listPlan := explainProductionListQuery(t, conn, &pinned, "r108_list_"+label+"_"+mode, 0, 50, qSkew)
					listRemoved := totalRowsRemovedByFilter(listPlan)
					t.Logf("[%s/%s] list EXPLAIN (rows removed=%d):\n%s", label, mode, listRemoved, listPlan)
					if !strings.Contains(listPlan, "idx_resources_owner_name_prefix") {
						t.Errorf("[%s/%s] GetResources did not use idx_resources_owner_name_prefix:\n%s", label, mode, listPlan)
					}
					if strings.Contains(listPlan, "Seq Scan") {
						t.Errorf("[%s/%s] GetResources used Seq Scan:\n%s", label, mode, listPlan)
					}
					if strings.Contains(listPlan, "BitmapAnd") {
						t.Errorf("[%s/%s] GetResources fell back to BitmapAnd instead of composite idx_resources_owner_name_prefix:\n%s", label, mode, listPlan)
					}
					if listRemoved > namePrefixMinRecentWindow+100 {
						t.Errorf("[%s/%s] GetResources removed %d rows by filter (exceeded bounded recent window):\n%s", label, mode, listRemoved, listPlan)
					}

					countPlan := explainProductionCountQuery(t, conn, &pinned, "r108_count_"+label+"_"+mode, qSkew)
					countBuffers := totalSharedBuffers(countPlan)
					t.Logf("[%s/%s] count EXPLAIN (shared buffers=%d):\n%s", label, mode, countBuffers, countPlan)
					if !strings.Contains(countPlan, "idx_resources_owner_name_prefix") {
						t.Errorf("[%s/%s] GetResourceCount did not use idx_resources_owner_name_prefix:\n%s", label, mode, countPlan)
					}
					if strings.Contains(countPlan, "Seq Scan") {
						t.Errorf("[%s/%s] GetResourceCount used Seq Scan:\n%s", label, mode, countPlan)
					}
					if strings.Contains(countPlan, "BitmapAnd") {
						t.Errorf("[%s/%s] GetResourceCount fell back to BitmapAnd:\n%s", label, mode, countPlan)
					}
					if countBuffers <= 0 || countBuffers > 50 {
						t.Errorf("[%s/%s] GetResourceCount read %d shared buffers (want tiny 1..50):\n%s", label, mode, countBuffers, countPlan)
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			})
		}
	}

	// 1. Zero-hit intersection: Owner A has 0 /foo/ rows while Owner A has 20k
	// /other/ rows and Owner B has 20k /foo/ rows.
	verifyPlans(t, "zero_hits", 0)

	// 2. Small matching subset in Owner A (5 historical /foo/ rows, 5 years old).
	if err := db.Exec(fmt.Sprintf(`INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
		SELECT '/foo/rare-' || lpad(g::text, 2, '0') || '.jpg',
		       %d, 1, now() - interval '5 years' + (g || ' seconds')::interval, now(), 'r108-a-rare-' || g
		FROM generate_series(1, 5) g`, ownerA.ID)).Error; err != nil {
		t.Fatalf("seed rare matches: %v", err)
	}
	if err := db.Exec(`ANALYZE resources`).Error; err != nil {
		t.Fatalf("ANALYZE after rare matches: %v", err)
	}
	verifyPlans(t, "small_subset", 5)
}

// R11-11: Unowned-resource searches (ShowWithoutOwner=true) push
// `owner_id IS NULL` into PostgreSQL's chronological recent_window probe so
// skewed libraries where recent uploads are owned seek
// idx_resources_owner_created_id for unowned rows directly without scanning
// owned rows (with slow_page never executed), under both auto and
// force_generic_plan.
func TestNamePrefixShowWithoutOwnerRecentWindow_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	const newerOwnerCount = 500
	if err := db.Exec(`
		INSERT INTO groups (name, created_at, updated_at)
		SELECT 'r11-11-pg-owner-' || lpad(g::text, 3, '0'), now(), now()
		FROM generate_series(1, ?) g`, newerOwnerCount).Error; err != nil {
		t.Fatalf("create newer owners: %v", err)
	}
	var newerOwnerIDs []uint
	if err := db.Raw(`SELECT id FROM groups ORDER BY id`).Scan(&newerOwnerIDs).Error; err != nil {
		t.Fatalf("load newer owner ids: %v", err)
	}
	if len(newerOwnerIDs) < newerOwnerCount {
		t.Fatalf("newerOwnerIDs len = %d, want >= %d", len(newerOwnerIDs), newerOwnerCount)
	}
	idList := make([]string, newerOwnerCount)
	for i := 0; i < newerOwnerCount; i++ {
		idList[i] = strconv.FormatUint(uint64(newerOwnerIDs[i]), 10)
	}

	// Seed 5,000 historical unowned rows (exceeding recentWindow=2000, 5 years
	// ago) + 50,000 newer owned rows so BOTH auto and force_generic_plan choose
	// Index Scan Backward using idx_resources_owner_created_id stopping after
	// 50 rows with zero sort and zero scan of owned rows.
	for _, stmt := range []string{
		`INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
		 SELECT '/unowned/item-' || lpad(g::text, 4, '0') || '.jpg',
		        NULL,
		        1,
		        now() - interval '5 years' + (g || ' seconds')::interval,
		        now(),
		        'r11-11-unowned-' || g
		 FROM generate_series(1, 5000) g`,
		fmt.Sprintf(`INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
		 SELECT '/owned/item-' || lpad(g::text, 5, '0') || '.jpg',
		        (ARRAY[%s])[1 + ((g - 1) %% %d)],
		        1,
		        now() - ((50001 - g) || ' seconds')::interval,
		        now(),
		        'r11-11-owned-' || g
		 FROM generate_series(1, 50000) g`, strings.Join(idList, ","), newerOwnerCount),
		`VACUUM ANALYZE resources`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	qUnowned := &query_models.ResourceSearchQuery{
		NamePrefix:       "/",
		ShowWithoutOwner: true,
	}

	for _, mode := range []string{"auto", "force_generic_plan"} {
		t.Run("plan_cache_mode="+mode, func(t *testing.T) {
			err := db.Connection(func(conn *gorm.DB) error {
				conn = conn.Session(&gorm.Session{})
				if err := conn.Exec("SET plan_cache_mode = " + mode).Error; err != nil {
					return err
				}
				defer conn.Exec("RESET plan_cache_mode")

				pinned := *ctx
				pinned.db = conn

				got, err := pinned.GetResources(0, 50, qUnowned)
				if err != nil {
					t.Fatalf("GetResources: %v", err)
				}
				if len(got) != 50 {
					t.Fatalf("GetResources returned %d rows, want 50", len(got))
				}
				if got[0].Name != "/unowned/item-5000.jpg" || got[49].Name != "/unowned/item-4951.jpg" {
					t.Fatalf("unexpected rows: first=%q last=%q", got[0].Name, got[49].Name)
				}
				for _, r := range got {
					if r.OwnerId != nil {
						t.Fatalf("leaked owned row: %+v", r)
					}
				}

				plan := explainProductionListQuery(t, conn, &pinned, "np_r1111_unowned_"+mode, 0, 50, qUnowned)
				t.Logf("[R11-11 %s] EXPLAIN ANALYZE:\n%s", mode, plan)
				if !strings.Contains(plan, "Index Scan Backward using idx_resources_owner_created_id") &&
					!strings.Contains(plan, "Index Only Scan Backward using idx_resources_owner_created_id") {
					t.Errorf("expected recent_hits to use Backward scan on idx_resources_owner_created_id for owner_id IS NULL:\n%s", plan)
				}
				if removed := totalRowsRemovedByFilter(plan); removed != 0 {
					t.Errorf("expected 0 rows removed by filter (should not scan owned rows), got %d:\n%s", removed, plan)
				}
				if !strings.Contains(plan, "(never executed)") {
					t.Errorf("expected slow_page to be skipped (never executed):\n%s", plan)
				}
				return nil
			})
			if err != nil {
				t.Fatalf("connection block: %v", err)
			}
		})
	}

	// Contradictory combinations return 0 rows cleanly.
	gotConflict, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix:       "/",
		OwnerId:          newerOwnerIDs[0],
		ShowWithoutOwner: true,
	})
	if err != nil {
		t.Fatalf("OwnerId+ShowWithoutOwner: %v", err)
	}
	if len(gotConflict) != 0 {
		t.Fatalf("OwnerId+ShowWithoutOwner returned %d rows, want 0", len(gotConflict))
	}

	scoped := ctx.WithPrincipal(&auth.Principal{
		UserID:       88,
		Role:         models.RoleUser,
		ScopeGroupID: &newerOwnerIDs[0],
	})
	gotScoped, err := scoped.GetResources(0, 50, qUnowned)
	if err != nil {
		t.Fatalf("scoped ShowWithoutOwner: %v", err)
	}
	if len(gotScoped) != 0 {
		t.Fatalf("scoped ShowWithoutOwner returned %d rows, want 0", len(gotScoped))
	}
}

// R12-3: PostgreSQL equivalent-index deduplication is opt-in (only for
// idx_resources_name_prefix and idx_resources_owner_created). When an
// equivalent index under a custom name already exists on resource_similarities,
// EnsureSimilarityDistanceIndexes MUST still create the canonical
// idx_sim_r1_eff_dist and idx_sim_r2_eff_dist indexes so
// SimilarityDistanceIndexesValid returns true instead of permanently blocking
// reduction computation.
func TestSimilarityDistanceIndexes_CustomEquivalentDoesNotBlockCanonical_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	for _, stmt := range []string{
		`DROP INDEX IF EXISTS idx_sim_r1_eff_dist`,
		`DROP INDEX IF EXISTS idx_sim_r2_eff_dist`,
		`CREATE INDEX idx_custom_sim_r1_equiv ON resource_similarities (resource_id1, (COALESCE(p_distance, hamming_distance)), resource_id2)`,
		`CREATE INDEX idx_custom_sim_r2_equiv ON resource_similarities (resource_id2, (COALESCE(p_distance, hamming_distance)), resource_id1)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup %q: %v", stmt, err)
		}
	}

	validBefore, err := models.SimilarityDistanceIndexesValid(db)
	if err != nil {
		t.Fatalf("SimilarityDistanceIndexesValid before: %v", err)
	}
	if validBefore {
		t.Fatal("expected SimilarityDistanceIndexesValid = false before canonical indexes exist")
	}

	if err := models.EnsureSimilarityDistanceIndexes(db); err != nil {
		t.Fatalf("EnsureSimilarityDistanceIndexes: %v", err)
	}

	validAfter, err := models.SimilarityDistanceIndexesValid(db)
	if err != nil {
		t.Fatalf("SimilarityDistanceIndexesValid after: %v", err)
	}
	if !validAfter {
		t.Fatal("SimilarityDistanceIndexesValid = false after EnsureSimilarityDistanceIndexes; custom equivalent index blocked canonical creation")
	}

	def1, _, _, node1 := inspectPostgresIndexInfo(t, db, "idx_sim_r1_eff_dist")
	def2, _, _, node2 := inspectPostgresIndexInfo(t, db, "idx_sim_r2_eff_dist")
	if !strings.Contains(def1, "ON public.resource_similarities USING btree") || node1 == 0 {
		t.Fatalf("idx_sim_r1_eff_dist not created properly: def=%q node=%d", def1, node1)
	}
	if !strings.Contains(def2, "ON public.resource_similarities USING btree") || node2 == 0 {
		t.Fatalf("idx_sim_r2_eff_dist not created properly: def=%q node=%d", def2, node2)
	}

	// Second pass is idempotent: canonical indexes are kept without rebuild.
	if err := models.EnsureSimilarityDistanceIndexes(db); err != nil {
		t.Fatalf("second EnsureSimilarityDistanceIndexes: %v", err)
	}
	_, _, _, node1After := inspectPostgresIndexInfo(t, db, "idx_sim_r1_eff_dist")
	_, _, _, node2After := inspectPostgresIndexInfo(t, db, "idx_sim_r2_eff_dist")
	if node1 != node1After || node2 != node2After {
		t.Fatalf("second EnsureSimilarityDistanceIndexes rebuilt canonical indexes (%d->%d, %d->%d)", node1, node1After, node2, node2After)
	}
	validAgain, err := models.SimilarityDistanceIndexesValid(db)
	if err != nil || !validAgain {
		t.Fatalf("SimilarityDistanceIndexesValid after second pass = %v (%v), want true", validAgain, err)
	}
}

// R12-2: On PostgreSQL, refuseOtherTable is opt-in only for the new resource
// name-prefix indexes (idx_resources_name_prefix and
// idx_resources_owner_name_prefix). Legacy index families such as
// EnsureJobFilterIndexes repair a stale non-unique index on a backup table
// (jobs_backup) back onto jobs, while still refusing to drop a valid UNIQUE
// index on another table.
func TestPlannedIndexOtherTablePolicy_Postgres(t *testing.T) {
	t.Run("job_filter_repairs_non_unique_backup_table_index_and_refuses_unique", func(t *testing.T) {
		ctx := newMassEditPGContext(t)
		db := ctx.db
		if err := db.AutoMigrate(&models.JobLink{}); err != nil {
			t.Fatalf("AutoMigrate JobLink: %v", err)
		}
		for _, stmt := range []string{
			`DROP INDEX IF EXISTS idx_jobs_state_phase`,
			`CREATE TABLE jobs_backup AS SELECT * FROM jobs`,
			`CREATE INDEX idx_jobs_state_phase ON jobs_backup (state, phase, accepted_at, id)`,
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("setup %q: %v", stmt, err)
			}
		}

		if err := models.EnsureJobFilterIndexes(db); err != nil {
			t.Fatalf("EnsureJobFilterIndexes over non-unique jobs_backup index: %v", err)
		}
		def, _, _, _ := inspectPostgresIndexInfo(t, db, "idx_jobs_state_phase")
		if !strings.Contains(def, "ON public.jobs USING btree (state, phase, accepted_at, id)") {
			t.Fatalf("idx_jobs_state_phase not moved onto jobs: def=%q", def)
		}

		// Valid UNIQUE index on jobs_backup is still refused.
		for _, stmt := range []string{
			`DROP INDEX idx_jobs_state_phase`,
			`CREATE UNIQUE INDEX idx_jobs_state_phase ON jobs_backup (state, phase, accepted_at, id)`,
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("setup unique backup %q: %v", stmt, err)
			}
		}
		_, _, _, uniqueNode := inspectPostgresIndexInfo(t, db, "idx_jobs_state_phase")
		err := models.EnsureJobFilterIndexes(db)
		if err == nil || !strings.Contains(err.Error(), "unique") {
			t.Fatalf("EnsureJobFilterIndexes over unique jobs_backup index err = %v, want unique conflict", err)
		}
		afterDef, _, _, afterNode := inspectPostgresIndexInfo(t, db, "idx_jobs_state_phase")
		if !strings.Contains(afterDef, "ON public.jobs_backup") || afterNode != uniqueNode {
			t.Fatalf("unique jobs_backup index was dropped or modified: def=%q node %d->%d", afterDef, uniqueNode, afterNode)
		}
	})

	t.Run("owner_name_prefix_refuses_other_table", func(t *testing.T) {
		ctx := newMassEditPGContext(t)
		db := ctx.db
		for _, stmt := range []string{
			`DROP INDEX IF EXISTS idx_resources_owner_name_prefix`,
			`CREATE TABLE other_owner_prefix_tbl (id serial primary key, val text)`,
			`CREATE INDEX idx_resources_owner_name_prefix ON other_owner_prefix_tbl (val)`,
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("setup %q: %v", stmt, err)
			}
		}
		_, _, _, beforeNode := inspectPostgresIndexInfo(t, db, "idx_resources_owner_name_prefix")
		err := models.EnsureResourceListIndexes(db)
		if err == nil || !strings.Contains(err.Error(), "other_owner_prefix_tbl") {
			t.Fatalf("EnsureResourceListIndexes err = %v, want other_owner_prefix_tbl conflict", err)
		}
		afterDef, _, _, afterNode := inspectPostgresIndexInfo(t, db, "idx_resources_owner_name_prefix")
		if !strings.Contains(afterDef, "ON public.other_owner_prefix_tbl") || afterNode != beforeNode {
			t.Fatalf("other-table idx_resources_owner_name_prefix was dropped or modified: def=%q node %d->%d", afterDef, beforeNode, afterNode)
		}
	})
}
