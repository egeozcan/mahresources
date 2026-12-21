//go:build postgres && json1 && fts5

package application_context

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
)

func inspectPostgresIndexCollation(t *testing.T, db *gorm.DB, indexName string) (def, coll string, relfilenode int64) {
	t.Helper()
	var row struct {
		Def         string
		Coll        string
		Relfilenode int64
	}
	err := db.Raw(`
		SELECT pg_get_indexdef(i.indexrelid) AS def,
		       COALESCE((
		           SELECT string_agg(COALESCE(col.collname, ''), ',' ORDER BY k.ord)
		           FROM unnest(i.indcollation) WITH ORDINALITY AS k(colloid, ord)
		           LEFT JOIN pg_collation col ON col.oid = k.colloid
		           WHERE k.ord <= i.indnkeyatts
		       ), '') AS coll,
		       c.relfilenode::bigint AS relfilenode
		FROM pg_class c
		JOIN pg_index i ON i.indexrelid = c.oid
		WHERE c.relname = ?`, indexName).Scan(&row).Error
	if err != nil {
		t.Fatalf("inspect %s: %v", indexName, err)
	}
	return row.Def, row.Coll, row.Relfilenode
}

func TestNamePrefixIndexAndPlan_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("ensure resource list indexes: %v", err)
	}
	def, coll, filenode1 := inspectPostgresIndexCollation(t, db, "idx_resources_name_prefix")
	if !strings.Contains(def, `USING btree (name COLLATE "C")`) || coll != "C" {
		t.Fatalf("idx_resources_name_prefix def=%q coll=%q, want COLLATE \"C\"", def, coll)
	}

	// Idempotent second pass does not rebuild the index.
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("second ensure pass: %v", err)
	}
	_, _, filenode2 := inspectPostgresIndexCollation(t, db, "idx_resources_name_prefix")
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
		def, coll, _ = inspectPostgresIndexCollation(t, db, "idx_resources_name_prefix")
		if !strings.Contains(def, `USING btree (name COLLATE "C")`) || coll != "C" {
			t.Fatalf("repaired idx_resources_name_prefix after %q: def=%q coll=%q", wrong, def, coll)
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

// R1-14: When the name column already has COLLATE "C", Postgres omits
// `COLLATE "C"` from pg_get_indexdef and prints `USING btree (name)`.
// EnsureResourceListIndexes must recognize it via pg_index.indcollation
// without dropping and rebuilding it on every pass.
func TestNamePrefixIndex_ColumnDefaultCollateC_Idempotent_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	if err := db.Exec(`DROP INDEX IF EXISTS idx_resources_lower_name`).Error; err != nil {
		t.Fatalf("drop lower_name index: %v", err)
	}
	if err := db.Exec(`ALTER TABLE resources ALTER COLUMN name TYPE text COLLATE "C"`).Error; err != nil {
		t.Fatalf("alter name column to COLLATE C: %v", err)
	}
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("first EnsureResourceListIndexes: %v", err)
	}
	def, coll, filenode1 := inspectPostgresIndexCollation(t, db, "idx_resources_name_prefix")
	t.Logf("COLLATE C column index def=%q coll=%q", def, coll)
	if !strings.HasSuffix(def, "USING btree (name)") {
		t.Fatalf("expected pg_get_indexdef to omit redundant COLLATE \"C\" on a COLLATE \"C\" column, got %q", def)
	}
	if coll != "C" {
		t.Fatalf("expected indcollation collname=C, got %q", coll)
	}

	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("second EnsureResourceListIndexes: %v", err)
	}
	_, _, filenode2 := inspectPostgresIndexCollation(t, db, "idx_resources_name_prefix")
	if filenode1 != filenode2 {
		t.Fatalf("second pass needlessly rebuilt index on COLLATE \"C\" column (%d -> %d)", filenode1, filenode2)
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
	def, coll, filenode1 := inspectPostgresIndexCollation(t, db, "idx_resources_name_prefix")
	if !strings.Contains(def, `USING btree (name COLLATE "C")`) || coll != "C" {
		t.Fatalf("idx_resources_name_prefix on ICU column: def=%q coll=%q", def, coll)
	}
	// Idempotent second pass.
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("second EnsureResourceListIndexes on ICU column: %v", err)
	}
	_, _, filenode2 := inspectPostgresIndexCollation(t, db, "idx_resources_name_prefix")
	if filenode1 != filenode2 {
		t.Fatalf("second pass rebuilt index on ICU column (%d -> %d)", filenode1, filenode2)
	}

	for _, stmt := range []string{
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 SELECT '/noise-' || (g % 400) || '/item-' || g || '.jpg', 1, now() - (g || ' seconds')::interval, now(), 'n' || g
		 FROM generate_series(1, 10000) g`,
		`INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		 VALUES ('/foo/bar/exact.jpg', 1, now(), now(), 'e1'),
		        ('/FOO/bar/upper.jpg', 1, now(), now(), 'e2'),
		        ('/foo/BAR/mixed.jpg', 1, now(), now(), 'e3'),
		        ('/foo/bar0/after.jpg', 1, now(), now(), 'e4')`,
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

	// Verify EXPLAIN uses idx_resources_name_prefix.
	probeSQL := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		var ids []uint
		return database_scopes.ApplyPrefixFilter(tx.Model(&models.Resource{}), "resources.name", "/foo/bar/").
			Limit(pgNamePrefixProbeLimit+1).Pluck("resources.id", &ids)
	})
	var planLines []string
	if err := db.Raw("EXPLAIN " + probeSQL).Scan(&planLines).Error; err != nil {
		t.Fatalf("explain on ICU column: %v", err)
	}
	plan := strings.Join(planLines, "\n")
	if !strings.Contains(plan, "idx_resources_name_prefix") {
		t.Fatalf("prefix query on ICU column did not use idx_resources_name_prefix:\n%s", plan)
	}
}

// R1-10: On a 300k-row Postgres 16 table with 25 OLD matching rows and a broad
// prefix matching 50% of the table, verify that under BOTH default plan cache
// mode AND force_generic_plan:
//   - selective /foo/bar/ resolves via idx_resources_name_prefix + PK without
//     scanning idx_resources_created_at across 300k rows;
//   - broad "/" still returns its 50 newest rows quickly;
//   - empty prefix preserves MRQL and date validation errors.
func TestNamePrefixSelectiveVsBroadPlan_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db

	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	// Seed 300,000 rows:
	// - 150,000 recent rows starting with '/' (broad prefix = 50% of table)
	// - 150,000 recent rows starting with 'z'
	// - 25 OLD rows under '/foo/bar/' dated 10 years ago (at the tail of created_at DESC)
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
		`ANALYZE resources`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("seed 300k: %v", err)
		}
	}

	for _, mode := range []string{"auto", "force_generic_plan"} {
		t.Run("plan_cache_mode="+mode, func(t *testing.T) {
			err := db.Connection(func(conn *gorm.DB) error {
				conn = conn.Session(&gorm.Session{})
				if err := conn.Exec("SET plan_cache_mode = " + mode).Error; err != nil {
					return err
				}
				defer conn.Exec("RESET plan_cache_mode")

				// Clone ctx with the pinned connection so every statement in
				// GetResources runs under the selected plan_cache_mode.
				pinnedCtx := *ctx
				pinnedCtx.db = conn

				// 1. Selective prefix (25 old rows out of 300,025).
				startSel := time.Now()
				gotSel, err := pinnedCtx.GetResources(0, 50, &query_models.ResourceSearchQuery{NamePrefix: "/foo/bar/"})
				selDur := time.Since(startSel)
				if err != nil {
					t.Fatalf("selective GetResources: %v", err)
				}
				if len(gotSel) != 25 {
					t.Fatalf("selective GetResources returned %d rows, want 25", len(gotSel))
				}
				// Ordered created_at DESC: old-25 is newest among the 25, old-01 oldest.
				if gotSel[0].Name != "/foo/bar/old-25.jpg" || gotSel[24].Name != "/foo/bar/old-01.jpg" {
					t.Fatalf("unexpected sort order: first=%q last=%q", gotSel[0].Name, gotSel[24].Name)
				}

				// Inspect actual EXPLAIN ANALYZE plans via prepared statements so
				// force_generic_plan exercises the generic planner path. Never
				// run DEALLOCATE ALL on a pgx connection (it drops pgx's own
				// stmtcache_* statements); deallocate only our named statements.
				if err := conn.Exec(`PREPARE np_probe(text, text, int) AS
					SELECT resources.id FROM resources
					WHERE resources.name COLLATE "C" >= $1 AND resources.name COLLATE "C" < $2
					LIMIT $3`).Error; err != nil {
					return err
				}
				defer conn.Exec(`DEALLOCATE np_probe`)
				var probePlanLines []string
				if err := conn.Raw(`EXPLAIN (ANALYZE, BUFFERS) EXECUTE np_probe('/foo/bar/', '/foo/bar0', 5001)`).Scan(&probePlanLines).Error; err != nil {
					return err
				}
				probePlan := strings.Join(probePlanLines, "\n")
				t.Logf("[%s] selective GetResources took %v\nProbe EXPLAIN ANALYZE:\n%s", mode, selDur, probePlan)
				if !strings.Contains(probePlan, "idx_resources_name_prefix") {
					t.Errorf("[%s] probe did not use idx_resources_name_prefix:\n%s", mode, probePlan)
				}

				probedIDs := make([]uint, len(gotSel))
				for i, r := range gotSel {
					probedIDs[i] = r.ID
				}
				if err := conn.Exec(`PREPARE np_main(text, text, text) AS
					SELECT * FROM resources
					WHERE resources.name COLLATE "C" >= $1 AND resources.name COLLATE "C" < $2
					  AND resources.id = ANY(CAST($3 AS bigint[]))
					ORDER BY created_at desc LIMIT 50`).Error; err != nil {
					return err
				}
				defer conn.Exec(`DEALLOCATE np_main`)
				var mainPlanLines []string
				if err := conn.Raw(`EXPLAIN (ANALYZE, BUFFERS) EXECUTE np_main('/foo/bar/', '/foo/bar0', '` + pgBigintArrayLiteral(probedIDs) + `')`).Scan(&mainPlanLines).Error; err != nil {
					return err
				}
				mainPlan := strings.Join(mainPlanLines, "\n")
				t.Logf("[%s] Main (narrowed) EXPLAIN ANALYZE:\n%s", mode, mainPlan)
				if strings.Contains(mainPlan, "idx_resources_created_at") || strings.Contains(mainPlan, "Seq Scan") {
					t.Errorf("[%s] narrowed main query unexpectedly scanned idx_resources_created_at or Seq Scan:\n%s", mode, mainPlan)
				}
				if !strings.Contains(mainPlan, "resources_pkey") && !strings.Contains(mainPlan, "idx_resources_name_prefix") {
					t.Errorf("[%s] narrowed main query used neither resources_pkey nor idx_resources_name_prefix:\n%s", mode, mainPlan)
				}

				// Log the baseline un-narrowed plan on /foo/bar/ for comparison.
				if err := conn.Exec(`PREPARE np_unbounded(text, text) AS
					SELECT * FROM resources
					WHERE resources.name COLLATE "C" >= $1 AND resources.name COLLATE "C" < $2
					ORDER BY created_at desc LIMIT 50`).Error; err != nil {
					return err
				}
				defer conn.Exec(`DEALLOCATE np_unbounded`)
				var unboundedLines []string
				if err := conn.Raw(`EXPLAIN (ANALYZE, BUFFERS) EXECUTE np_unbounded('/foo/bar/', '/foo/bar0')`).Scan(&unboundedLines).Error; err != nil {
					return err
				}
				t.Logf("[%s] Baseline (un-narrowed) EXPLAIN ANALYZE on /foo/bar/:\n%s", mode, strings.Join(unboundedLines, "\n"))

				// 2. Broad prefix ("/" = 150,000 rows = 50% of table).
				startBroad := time.Now()
				gotBroad, err := pinnedCtx.GetResources(0, 50, &query_models.ResourceSearchQuery{NamePrefix: "/"})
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
				if err := conn.Exec(`PREPARE np_broad_main(text, text) AS
					SELECT * FROM resources
					WHERE resources.name COLLATE "C" >= $1 AND resources.name COLLATE "C" < $2
					ORDER BY created_at desc LIMIT 50`).Error; err != nil {
					return err
				}
				defer conn.Exec(`DEALLOCATE np_broad_main`)
				var broadPlanLines []string
				if err := conn.Raw(`EXPLAIN (ANALYZE, BUFFERS) EXECUTE np_broad_main('/', '0')`).Scan(&broadPlanLines).Error; err != nil {
					return err
				}
				t.Logf("[%s] broad '/' GetResources took %v\nBroad main EXPLAIN ANALYZE:\n%s", mode, broadDur, strings.Join(broadPlanLines, "\n"))

				// 3. Empty prefix preserves MRQL and date validation errors.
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

// R1-10: Verify NamePrefix combined with explicit Ids and WithPrincipal
// group-subtree scoping intersects Ids (never widens) and never leaks rows
// outside the caller's subtree.
func TestNamePrefixWithIdsAndSubtreeScope_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	db := ctx.db
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	allowedRoot := &models.Group{Name: "allowed-root"}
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

	mkRes := func(name string, ownerID uint) *models.Resource {
		t.Helper()
		r := &models.Resource{Name: name, OwnerId: &ownerID, ResourceCategoryId: 1}
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("create resource %q: %v", name, err)
		}
		return r
	}

	inRootMatch := mkRes("/shared/dir/root-1.jpg", allowedRoot.ID)
	inChildMatch := mkRes("/shared/dir/child-2.jpg", allowedChild.ID)
	inRootOther := mkRes("/other/dir/root-3.jpg", allowedRoot.ID)
	inHiddenMatch := mkRes("/shared/dir/secret-4.jpg", hiddenGroup.ID)

	scoped := ctx.WithPrincipal(&auth.Principal{
		UserID:       42,
		Role:         models.RoleUser,
		ScopeGroupID: &allowedRoot.ID,
	})

	// 1. Subtree-scoped NamePrefix returns only resources in allowedRoot + allowedChild.
	got, err := scoped.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/shared/dir/",
	})
	if err != nil {
		t.Fatalf("scoped GetResources: %v", err)
	}
	gotIDs := make([]uint, len(got))
	for i, r := range got {
		gotIDs[i] = r.ID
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
	// WithTransaction is visible to GetResources's prefix probe and main query.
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
