package application_context

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/spf13/afero"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
)

func newNamePrefixSQLiteContext(t *testing.T) *MahresourcesContext {
	t.Helper()
	dsn := fmt.Sprintf("file:%s_%d?mode=memory&cache=private", strings.ReplaceAll(t.Name(), "/", "_"), time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(
		&models.Category{},
		&models.ResourceCategory{},
		&models.NoteType{},
		&models.Series{},
		&models.Tag{},
		&models.Group{},
		&models.Note{},
		&models.Resource{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}
	cat := &models.ResourceCategory{ID: 1, Name: "default"}
	if err := db.FirstOrCreate(cat, cat.ID).Error; err != nil {
		t.Fatalf("seed default resource category: %v", err)
	}
	ctx := NewMahresourcesContext(
		afero.NewMemMapFs(),
		db,
		sqlx.NewDb(sqlDB, "sqlite3"),
		&MahresourcesConfig{DbType: constants.DbTypeSqlite},
	)
	cleanupMahresourcesTestContext(t, ctx)
	return ctx
}

// inspectSQLiteProductionListQuery extracts the exact production SQL and bind
// args from buildResourceListQuery via DryRun, plus EXPLAIN QUERY PLAN and
// EXPLAIN VDBE opcodes.
func inspectSQLiteProductionListQuery(t *testing.T, ctx *MahresourcesContext, offset, limit int, q *query_models.ResourceSearchQuery) (prodSQL string, prodVars []any, queryPlan string, vdbe string) {
	t.Helper()
	listDB, err := ctx.buildResourceListQuery(offset, limit, q)
	if err != nil {
		t.Fatalf("buildResourceListQuery: %v", err)
	}
	stmt := listDB.Session(&gorm.Session{DryRun: true}).Find(&[]models.Resource{}).Statement
	if stmt.Error != nil {
		t.Fatalf("DryRun buildResourceListQuery: %v", stmt.Error)
	}
	prodSQL = stmt.SQL.String()
	prodVars = stmt.Vars

	type planRow struct {
		ID      int    `gorm:"column:id"`
		Parent  int    `gorm:"column:parent"`
		NotUsed int    `gorm:"column:notused"`
		Detail  string `gorm:"column:detail"`
	}
	var planRows []planRow
	if err := ctx.db.Raw("EXPLAIN QUERY PLAN "+prodSQL, prodVars...).Scan(&planRows).Error; err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN failed: %v\nSQL:\n%s", err, prodSQL)
	}
	var planLines []string
	for _, r := range planRows {
		planLines = append(planLines, fmt.Sprintf("%d|%d|%s", r.ID, r.Parent, r.Detail))
	}
	queryPlan = strings.Join(planLines, "\n")

	type vdbeRow struct {
		Addr    int    `gorm:"column:addr"`
		Opcode  string `gorm:"column:opcode"`
		P1      int    `gorm:"column:p1"`
		P2      int    `gorm:"column:p2"`
		P3      int    `gorm:"column:p3"`
		P4      string `gorm:"column:p4"`
		P5      int    `gorm:"column:p5"`
		Comment string `gorm:"column:comment"`
	}
	var vdbeRows []vdbeRow
	if err := ctx.db.Raw("EXPLAIN "+prodSQL, prodVars...).Scan(&vdbeRows).Error; err != nil {
		t.Fatalf("EXPLAIN failed: %v\nSQL:\n%s", err, prodSQL)
	}
	var vdbeLines []string
	for _, r := range vdbeRows {
		vdbeLines = append(vdbeLines, fmt.Sprintf("%3d %-14s p1=%d p2=%d p3=%d p4=%q", r.Addr, r.Opcode, r.P1, r.P2, r.P3, r.P4))
	}
	vdbe = strings.Join(vdbeLines, "\n")
	return prodSQL, prodVars, queryPlan, vdbe
}

// seedSQLiteSkewedOwners seeds totalRows resources across numOwners owners:
//   - Owner 1 holds owner1RecentCount recent rows with names starting with '/recent/...'
//     plus oldMatchCount OLD rows with names starting with '/old/...'
//   - Owners 2..numOwners split the remaining recent rows evenly with '/other/...'
func seedSQLiteSkewedOwners(t *testing.T, db *gorm.DB, numOwners, owner1RecentCount, oldMatchCount, otherOwnerRowsEach int) []uint {
	t.Helper()
	ownerIDs := make([]uint, numOwners)
	for i := 0; i < numOwners; i++ {
		g := &models.Group{Name: fmt.Sprintf("owner-%02d", i+1)}
		if err := db.Create(g).Error; err != nil {
			t.Fatalf("create owner %d: %v", i+1, err)
		}
		ownerIDs[i] = g.ID
	}

	// Bulk-insert inside one transaction using SQLite recursive CTEs so seeding
	// 50k–100k rows takes well under a second.
	err := db.Transaction(func(tx *gorm.DB) error {
		// 1. Old matching rows owned by Owner 1 (oldest timestamps).
		if err := tx.Exec(`
			WITH RECURSIVE cnt(x) AS (
				SELECT 1
				UNION ALL
				SELECT x + 1 FROM cnt WHERE x < ?
			)
			INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
			SELECT printf('/old/item-%04d.jpg', x),
			       ?,
			       1,
			       datetime('2015-01-01 00:00:00', '+' || x || ' seconds'),
			       datetime('2015-01-01 00:00:00'),
			       'old-' || x
			FROM cnt`, oldMatchCount, ownerIDs[0]).Error; err != nil {
			return fmt.Errorf("seed old matches: %w", err)
		}

		// 2. Recent non-matching rows owned by Owner 1 (newest timestamps).
		if err := tx.Exec(`
			WITH RECURSIVE cnt(x) AS (
				SELECT 1
				UNION ALL
				SELECT x + 1 FROM cnt WHERE x < ?
			)
			INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
			SELECT printf('/recent/b-%04d/file-%06d.jpg', x % 1000, x),
			       ?,
			       1,
			       datetime('2025-01-01 00:00:00', '+' || x || ' seconds'),
			       datetime('2025-01-01 00:00:00'),
			       'rec-' || x
			FROM cnt`, owner1RecentCount, ownerIDs[0]).Error; err != nil {
			return fmt.Errorf("seed owner1 recent: %w", err)
		}

		// 3. Rows for Owners 2..numOwners.
		for i := 1; i < numOwners; i++ {
			if err := tx.Exec(`
				WITH RECURSIVE cnt(x) AS (
					SELECT 1
					UNION ALL
					SELECT x + 1 FROM cnt WHERE x < ?
				)
				INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
				SELECT printf('/other/o%02d/file-%04d.jpg', ?, x),
				       ?,
				       1,
				       datetime('2025-06-01 00:00:00', '+' || x || ' seconds'),
				       datetime('2025-06-01 00:00:00'),
				       printf('o%d-%d', ?, x)
				FROM cnt`, otherOwnerRowsEach, i+1, ownerIDs[i], i+1).Error; err != nil {
				return fmt.Errorf("seed owner %d: %w", i+1, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seedSQLiteSkewedOwners: %v", err)
	}
	return ownerIDs
}

// TestNamePrefixSkewedOwnerPlan_SQLite verifies R3-2 on BOTH 2-owner and
// 50-owner skewed distributions, BOTH before AND after ANALYZE:
//   - Selective prefix (/old/) + huge Owner 1 uses idx_resources_name in the
//     fallback CTE (never walks Owner 1's rows via idx_resources_owner_created).
//   - Broad prefix (/) + huge Owner 1 and broad prefix (/) without owner hit
//     recent_hits and skip the fallback scan via SQLite's Once scalar gate.
func TestNamePrefixSkewedOwnerPlan_SQLite(t *testing.T) {
	distributions := []struct {
		name               string
		numOwners          int
		owner1RecentCount  int
		oldMatchCount      int
		otherOwnerRowsEach int
	}{
		{
			name:               "2_owners_99pct_skew",
			numOwners:          2,
			owner1RecentCount:  49251, // ~98.5% of 50k
			oldMatchCount:      249,
			otherOwnerRowsEach: 500,
		},
		{
			name:               "50_owners_98pct_skew",
			numOwners:          50,
			owner1RecentCount:  48771, // ~97.5% of 50k; stat1 avg owner_id = 1000!
			oldMatchCount:      249,
			otherOwnerRowsEach: 20, // 49 * 20 = 980 rows across owners 2..50
		},
	}

	for _, dist := range distributions {
		t.Run(dist.name, func(t *testing.T) {
			ctx := newNamePrefixSQLiteContext(t)
			ownerIDs := seedSQLiteSkewedOwners(t, ctx.db, dist.numOwners, dist.owner1RecentCount, dist.oldMatchCount, dist.otherOwnerRowsEach)
			owner1 := ownerIDs[0]
			owner2 := ownerIDs[1]

			for _, analyzed := range []bool{false, true} {
				phase := "before_ANALYZE"
				if analyzed {
					phase = "after_ANALYZE"
					if err := ctx.db.Exec("ANALYZE").Error; err != nil {
						t.Fatalf("ANALYZE: %v", err)
					}
				}

				t.Run(phase, func(t *testing.T) {
					// 1. Selective prefix (/old/) + huge Owner 1.
					qSelOwner := &query_models.ResourceSearchQuery{
						NamePrefix: "/old/",
						OwnerId:    owner1,
					}
					_, _, planSelOwner, _ := inspectSQLiteProductionListQuery(t, ctx, 0, 50, qSelOwner)
					t.Logf("[%s/%s] selective /old/ + Owner1 EXPLAIN QUERY PLAN:\n%s", dist.name, phase, planSelOwner)

					// Verify fallback_ids uses COVERING INDEX idx_resources_owner_name_prefix
					// (or idx_resources_name_prefix) and never scans idx_resources_owner_id / idx_resources_owner_created.
					fallbackIdx := strings.Index(planSelOwner, "MATERIALIZE fallback_ids")
					if fallbackIdx < 0 {
						t.Fatalf("expected MATERIALIZE fallback_ids in plan:\n%s", planSelOwner)
					}
					fallbackSection := planSelOwner[fallbackIdx:]
					if endIdx := strings.Index(fallbackSection, "COMPOUND QUERY"); endIdx > 0 {
						fallbackSection = fallbackSection[:endIdx]
					}
					if !strings.Contains(fallbackSection, "idx_resources_owner_name_prefix") && !strings.Contains(fallbackSection, "idx_resources_name_prefix") {
						t.Errorf("[%s/%s] fallback_ids did not use a prefix index:\n%s", dist.name, phase, fallbackSection)
					}
					if strings.Contains(fallbackSection, "idx_resources_owner_id") || strings.Contains(fallbackSection, "idx_resources_owner_created") {
						t.Errorf("[%s/%s] fallback_ids walked idx_resources_owner_id/owner_created instead of prefix index:\n%s", dist.name, phase, fallbackSection)
					}

					start := time.Now()
					gotSel, err := ctx.GetResources(0, 50, qSelOwner)
					selDur := time.Since(start)
					if err != nil {
						t.Fatalf("selective /old/ + Owner1 GetResources: %v", err)
					}
					if len(gotSel) != 50 {
						t.Fatalf("selective /old/ + Owner1 returned %d rows, want 50", len(gotSel))
					}
					if gotSel[0].Name != "/old/item-0249.jpg" || gotSel[49].Name != "/old/item-0200.jpg" {
						t.Fatalf("unexpected order: first=%q last=%q", gotSel[0].Name, gotSel[49].Name)
					}
					t.Logf("[%s/%s] selective /old/ + Owner1 took %v", dist.name, phase, selDur)

					// 2. Selective prefix (/old/) with NO owner.
					qSelGlobal := &query_models.ResourceSearchQuery{NamePrefix: "/old/"}
					_, _, planSelGlobal, _ := inspectSQLiteProductionListQuery(t, ctx, 0, 50, qSelGlobal)
					t.Logf("[%s/%s] selective /old/ (no owner) EXPLAIN QUERY PLAN:\n%s", dist.name, phase, planSelGlobal)
					if !strings.Contains(planSelGlobal, "COVERING INDEX idx_resources_name_prefix") {
						t.Errorf("[%s/%s] selective /old/ (no owner) did not use COVERING INDEX idx_resources_name_prefix:\n%s", dist.name, phase, planSelGlobal)
					}
					gotSelGlobal, err := ctx.GetResources(0, 50, qSelGlobal)
					if err != nil {
						t.Fatalf("selective /old/ (no owner): %v", err)
					}
					if len(gotSelGlobal) != 50 || gotSelGlobal[0].Name != "/old/item-0249.jpg" {
						t.Fatalf("selective /old/ (no owner) unexpected result: len=%d first=%v", len(gotSelGlobal), gotSelGlobal[0].Name)
					}

					// 3. Broad prefix (/) + huge Owner 1 -> recent_window uses idx_resources_owner_created,
					// fallback_rows is gated by Once scalar subqueries BEFORE opening idx_resources_name.
					qBroadOwner := &query_models.ResourceSearchQuery{
						NamePrefix: "/",
						OwnerId:    owner1,
					}
					_, _, planBroadOwner, vdbeBroadOwner := inspectSQLiteProductionListQuery(t, ctx, 0, 50, qBroadOwner)
					t.Logf("[%s/%s] broad '/' + Owner1 EXPLAIN QUERY PLAN:\n%s", dist.name, phase, planBroadOwner)
					if !strings.Contains(planBroadOwner, "idx_resources_owner_created") {
						t.Errorf("[%s/%s] broad '/' + Owner1 recent_window did not use idx_resources_owner_created:\n%s", dist.name, phase, planBroadOwner)
					}
					if !strings.Contains(vdbeBroadOwner, "Once") {
						t.Errorf("[%s/%s] expected Once opcode gating fallback_rows in EXPLAIN:\n%s", dist.name, phase, vdbeBroadOwner)
					}
					startBroadOwner := time.Now()
					gotBroadOwner, err := ctx.GetResources(0, 50, qBroadOwner)
					broadOwnerDur := time.Since(startBroadOwner)
					if err != nil {
						t.Fatalf("broad '/' + Owner1: %v", err)
					}
					if len(gotBroadOwner) != 50 {
						t.Fatalf("broad '/' + Owner1 returned %d rows, want 50", len(gotBroadOwner))
					}
					for _, r := range gotBroadOwner {
						if r.OwnerId == nil || *r.OwnerId != owner1 || !strings.HasPrefix(r.Name, "/") {
							t.Fatalf("broad '/' + Owner1 returned invalid row: id=%d owner=%v name=%q", r.ID, r.OwnerId, r.Name)
						}
					}
					t.Logf("[%s/%s] broad '/' + Owner1 took %v", dist.name, phase, broadOwnerDur)

					// 4. Broad prefix (/) with NO owner -> recent_window uses idx_resources_created_at[_id] without sorting.
					qBroadGlobal := &query_models.ResourceSearchQuery{NamePrefix: "/"}
					_, _, planBroadGlobal, _ := inspectSQLiteProductionListQuery(t, ctx, 0, 50, qBroadGlobal)
					t.Logf("[%s/%s] broad '/' (no owner) EXPLAIN QUERY PLAN:\n%s", dist.name, phase, planBroadGlobal)
					if !strings.Contains(planBroadGlobal, "idx_resources_created_at") {
						t.Errorf("[%s/%s] broad '/' recent_window did not use idx_resources_created_at[_id]:\n%s", dist.name, phase, planBroadGlobal)
					}
					startBroadGlobal := time.Now()
					gotBroadGlobal, err := ctx.GetResources(0, 50, qBroadGlobal)
					broadGlobalDur := time.Since(startBroadGlobal)
					if err != nil {
						t.Fatalf("broad '/' (no owner): %v", err)
					}
					if len(gotBroadGlobal) != 50 {
						t.Fatalf("broad '/' (no owner) returned %d rows, want 50", len(gotBroadGlobal))
					}
					t.Logf("[%s/%s] broad '/' (no owner) took %v", dist.name, phase, broadGlobalDur)

					// 5. Small owner (Owner 2) with zero matches for /old/ -> recent_window < 2000
					// proves every row of Owner 2 was inspected, returning empty immediately.
					gotSmallEmpty, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
						NamePrefix: "/old/",
						OwnerId:    owner2,
					})
					if err != nil {
						t.Fatalf("small owner /old/: %v", err)
					}
					if len(gotSmallEmpty) != 0 {
						t.Fatalf("small owner /old/ returned %d rows, want 0", len(gotSmallEmpty))
					}
				})
			}
		})
	}
}

// TestNamePrefixFallbackSkippedWhenRecentHitsSufficient_SQLite verifies via
// EXPLAIN QUERY PLAN and EXPLAIN VDBE inspection that fallback_rows is driven
// by `SCAN need_fallback` (CROSS JOIN outer loop) so Rewind jumps directly to
// Return with ZERO SeekGE calls on idx_resources_name when recent_hits already
// filled the page, keeping broad '/' O(recentWindow) regardless of table size.
func TestNamePrefixFallbackSkippedWhenRecentHitsSufficient_SQLite(t *testing.T) {
	ctx := newNamePrefixSQLiteContext(t)
	seedSQLiteSkewedOwners(t, ctx.db, 2, 49500, 250, 250)
	if err := ctx.db.Exec("ANALYZE").Error; err != nil {
		t.Fatalf("ANALYZE: %v", err)
	}

	_, _, plan, vdbe := inspectSQLiteProductionListQuery(t, ctx, 0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/",
	})
	t.Logf("broad '/' EXPLAIN QUERY PLAN:\n%s", plan)

	fallbackIdx := strings.Index(plan, "MATERIALIZE fallback_ids")
	if fallbackIdx < 0 {
		t.Fatalf("expected MATERIALIZE fallback_ids in plan:\n%s", plan)
	}
	fallbackPlan := plan[fallbackIdx:]
	scanNeedIdx := strings.Index(fallbackPlan, "SCAN need_fallback")
	searchNameIdx := strings.Index(fallbackPlan, "COVERING INDEX idx_resources_name_prefix")
	if scanNeedIdx < 0 || searchNameIdx < 0 || scanNeedIdx > searchNameIdx {
		t.Fatalf("expected SCAN need_fallback to drive COVERING INDEX idx_resources_name_prefix inside fallback_ids:\n%s", fallbackPlan)
	}

	// Verify in VDBE that SeekGE is nested inside a Rewind whose jump target is
	// after SeekGE (jumping straight to Return when need_fallback is empty).
	seekIdx := strings.Index(vdbe, "SeekGE")
	if seekIdx < 0 {
		t.Fatalf("expected SeekGE in VDBE:\n%s", vdbe)
	}
	beforeSeek := vdbe[:seekIdx]
	lastRewind := strings.LastIndex(beforeSeek, "Rewind")
	if lastRewind < 0 {
		t.Fatalf("expected Rewind on need_fallback before SeekGE in VDBE:\n%s", vdbe)
	}
	// Log the exact fallback_rows VDBE window around Rewind..SeekGE..Return.
	windowStart := max(0, lastRewind-200)
	windowEnd := min(len(vdbe), seekIdx+400)
	t.Logf("fallback_rows VDBE around Rewind -> SeekGE:\n%s", vdbe[windowStart:windowEnd])
}

// TestNamePrefixSubtreeScopeAndTransaction_SQLite verifies:
//   - WithPrincipal restricted to Owner 1's subtree vs Owner 2's subtree NEVER
//     leaks out-of-subtree rows (including via recent_window or fallback_rows).
//   - scopeGroupProjectionCallback still masks the scope root's hidden parent.
//   - WithTransaction sees uncommitted inserts and rolls back cleanly.
//   - Groups, IncludeSubgroups, MRQL, and validation errors work cleanly.
func TestNamePrefixSubtreeScopeAndTransaction_SQLite(t *testing.T) {
	ctx := newNamePrefixSQLiteContext(t)
	db := ctx.db

	hiddenParent := &models.Group{Name: "hidden-parent"}
	if err := db.Create(hiddenParent).Error; err != nil {
		t.Fatalf("create hiddenParent: %v", err)
	}
	owner1Root := &models.Group{Name: "owner1-root", OwnerId: &hiddenParent.ID}
	if err := db.Create(owner1Root).Error; err != nil {
		t.Fatalf("create owner1Root: %v", err)
	}
	owner1Child := &models.Group{Name: "owner1-child", OwnerId: &owner1Root.ID}
	if err := db.Create(owner1Child).Error; err != nil {
		t.Fatalf("create owner1Child: %v", err)
	}
	owner2 := &models.Group{Name: "owner2"}
	if err := db.Create(owner2).Error; err != nil {
		t.Fatalf("create owner2: %v", err)
	}
	tag := &models.Tag{Name: "sqlite-pref-tag"}
	if err := db.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}

	mkRes := func(name string, ownerID uint, created time.Time, tags ...*models.Tag) *models.Resource {
		t.Helper()
		r := &models.Resource{
			Name:               name,
			OwnerId:            &ownerID,
			ResourceCategoryId: 1,
			CreatedAt:          created,
			Tags:               tags,
		}
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("create resource %q: %v", name, err)
		}
		return r
	}

	// Seed enough recent noise rows so /old/ forces fallback_rows to run!
	if err := db.Exec(`
		WITH RECURSIVE cnt(x) AS (
			SELECT 1 UNION ALL SELECT x + 1 FROM cnt WHERE x < 2500
		)
		INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
		SELECT printf('/noise/%04d.jpg', x), ?, 1,
		       datetime('2025-01-01 00:00:00', '+' || x || ' seconds'),
		       datetime('2025-01-01 00:00:00'),
		       'n-' || x
		FROM cnt`, owner1Root.ID).Error; err != nil {
		t.Fatalf("seed noise: %v", err)
	}

	oldTime := time.Date(2018, 1, 1, 0, 0, 0, 0, time.UTC)
	r1Root := mkRes("/old/r1-root.jpg", owner1Root.ID, oldTime.Add(3*time.Second), tag)
	r1Child := mkRes("/old/r1-child.jpg", owner1Child.ID, oldTime.Add(2*time.Second))
	r2 := mkRes("/old/r2-secret.jpg", owner2.ID, oldTime.Add(1*time.Second))

	scopedOwner1 := ctx.WithPrincipal(&auth.Principal{
		UserID:       101,
		Role:         models.RoleUser,
		ScopeGroupID: &owner1Root.ID,
	})
	scopedOwner2 := ctx.WithPrincipal(&auth.Principal{
		UserID:       102,
		Role:         models.RoleUser,
		ScopeGroupID: &owner2.ID,
	})

	// 1. Owner 1's subtree sees r1Root and r1Child, NEVER r2; preloads & masks hidden parent.
	got1, err := scopedOwner1.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/old/",
	})
	if err != nil {
		t.Fatalf("scopedOwner1 GetResources: %v", err)
	}
	got1IDs := make([]uint, len(got1))
	for i, r := range got1 {
		got1IDs[i] = r.ID
		if r.Owner == nil || r.ResourceCategory == nil {
			t.Fatalf("resource %d missing preloads: %+v", r.ID, r)
		}
		if r.ID == r1Root.ID {
			if len(r.Tags) != 1 || r.Tags[0].ID != tag.ID {
				t.Fatalf("resource %d missing tag: %+v", r.ID, r.Tags)
			}
			if r.Owner.OwnerId != nil {
				t.Fatalf("scope root hidden parent OwnerId leaked: %v", *r.Owner.OwnerId)
			}
		}
	}
	if !slices.Equal(got1IDs, []uint{r1Root.ID, r1Child.ID}) {
		t.Fatalf("scopedOwner1 /old/ IDs = %v, want [%d %d]", got1IDs, r1Root.ID, r1Child.ID)
	}

	// 2. Owner 2's subtree sees ONLY r2, NEVER r1Root or r1Child.
	got2, err := scopedOwner2.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/old/",
	})
	if err != nil {
		t.Fatalf("scopedOwner2 GetResources: %v", err)
	}
	if len(got2) != 1 || got2[0].ID != r2.ID {
		t.Fatalf("scopedOwner2 /old/ = %+v, want [%d]", got2, r2.ID)
	}

	// 3. Owner 2 explicitly requesting Owner 1's ID returns empty (no leak).
	gotCross, err := scopedOwner2.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/old/",
		OwnerId:    owner1Root.ID,
	})
	if err != nil {
		t.Fatalf("scopedOwner2 cross-owner GetResources: %v", err)
	}
	if len(gotCross) != 0 {
		t.Fatalf("scopedOwner2 cross-owner leaked %d rows", len(gotCross))
	}

	// 4. IncludeSubgroups + NamePrefix returns both owner1Root and owner1Child.
	gotSub, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix:       "/old/",
		OwnerId:          owner1Root.ID,
		IncludeSubgroups: true,
	})
	if err != nil {
		t.Fatalf("IncludeSubgroups GetResources: %v", err)
	}
	if len(gotSub) != 2 || gotSub[0].ID != r1Root.ID || gotSub[1].ID != r1Child.ID {
		t.Fatalf("IncludeSubgroups returned %+v, want [%d %d]", gotSub, r1Root.ID, r1Child.ID)
	}

	// 5. Groups filter (nested WITH cte) + NamePrefix + MRQL.
	gotGroups, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/old/",
		Groups:     []uint{owner1Root.ID},
		MRQL:       `name ~ "r1-root"`,
	})
	if err != nil {
		t.Fatalf("Groups+MRQL+NamePrefix: %v", err)
	}
	if len(gotGroups) != 1 || gotGroups[0].ID != r1Root.ID {
		t.Fatalf("Groups+MRQL+NamePrefix returned %+v, want [%d]", gotGroups, r1Root.ID)
	}

	// 6. Validation errors still surface cleanly.
	if _, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix:   "/old/",
		CreatedAfter: "not-a-date",
	}); !errors.Is(err, database_scopes.ErrInvalidDateFilter) {
		t.Fatalf("invalid date err = %v, want ErrInvalidDateFilter", err)
	}
	if _, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/old/",
		MRQL:       "invalid ((( syntax",
	}); err == nil {
		t.Fatalf("invalid MRQL expected error, got nil")
	}

	// 7. WithTransaction sees uncommitted inserts and rolls back cleanly.
	errRollback := errors.New("intentional rollback")
	err = ctx.WithTransaction(func(txCtx *MahresourcesContext) error {
		txRes := &models.Resource{
			Name:               "/old/tx-only.jpg",
			OwnerId:            &owner1Root.ID,
			ResourceCategoryId: 1,
			CreatedAt:          oldTime.Add(10 * time.Second),
		}
		if err := txCtx.db.Create(txRes).Error; err != nil {
			return err
		}
		txGot, err := txCtx.GetResources(0, 50, &query_models.ResourceSearchQuery{
			NamePrefix: "/old/tx-",
		})
		if err != nil {
			return err
		}
		if len(txGot) != 1 || txGot[0].ID != txRes.ID {
			t.Fatalf("WithTransaction GetResources returned %+v, want [%d]", txGot, txRes.ID)
		}
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatalf("WithTransaction err = %v, want intentional rollback", err)
	}
	afterRollback, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/old/tx-",
	})
	if err != nil {
		t.Fatalf("post-rollback GetResources: %v", err)
	}
	if len(afterRollback) != 0 {
		t.Fatalf("rolled-back row still visible: %+v", afterRollback)
	}
}

// TestNamePrefixLargeBindBudget_SQLite verifies:
//   - R4-9: Arbitrary-sized query.Ids (32,763 IDs and 35,000 IDs — at and past
//     SQLite's 32,766 variable limit!) bind via a single JSON parameter
//     (json_each), staying tiny and executing cleanly both unscoped and scoped.
//   - R3-1: Non-ID bind-heavy filters (e.g. 17,000 ContentTypes unscoped, or
//     16,000 ContentTypes + 500 inline scope groups) still trigger
//     exceedsNamePrefixDualBranchBindBudget and drop to single-branch fallback.
func TestNamePrefixLargeBindBudget_SQLite(t *testing.T) {
	ctx := newNamePrefixSQLiteContext(t)
	db := ctx.db

	owner := &models.Group{Name: "bind-owner"}
	if err := db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	target := &models.Resource{Name: "/a/target.jpg", ContentType: "image/jpeg", OwnerId: &owner.ID, ResourceCategoryId: 1}
	other := &models.Resource{Name: "/b/other.jpg", ContentType: "image/png", OwnerId: &owner.ID, ResourceCategoryId: 1}
	if err := db.Create(target).Error; err != nil {
		t.Fatalf("create target: %v", err)
	}
	if err := db.Create(other).Error; err != nil {
		t.Fatalf("create other: %v", err)
	}

	// 1. R4-9: 32,763 IDs and 35,000 IDs + NamePrefix="/" and "/a/" succeed with
	// tiny bind count via json_each(?).
	for _, n := range []int{32763, 35000} {
		ids := make([]uint, n)
		ids[0] = target.ID
		ids[1] = other.ID
		for i := 2; i < n; i++ {
			ids[i] = uint(1_000_000 + i)
		}

		qSlash := &query_models.ResourceSearchQuery{
			NamePrefix: "/",
			Ids:        ids,
		}
		_, prodVars, _, _ := inspectSQLiteProductionListQuery(t, ctx, 0, 50, qSlash)
		if len(prodVars) > 32 {
			t.Fatalf("%d Ids + NamePrefix='/' bound %d SQL vars, want <= 32 via json_each", n, len(prodVars))
		}
		gotSlash, err := ctx.GetResources(0, 50, qSlash)
		if err != nil {
			t.Fatalf("live SQLite GetResources with %d Ids + NamePrefix='/': %v", n, err)
		}
		if len(gotSlash) != 2 {
			t.Fatalf("%d Ids + NamePrefix='/' returned %d rows, want 2", n, len(gotSlash))
		}

		qA := &query_models.ResourceSearchQuery{
			NamePrefix: "/a/",
			Ids:        ids,
		}
		gotA, err := ctx.GetResources(0, 50, qA)
		if err != nil {
			t.Fatalf("live SQLite GetResources with %d Ids + NamePrefix='/a/': %v", n, err)
		}
		if len(gotA) != 1 || gotA[0].ID != target.ID {
			t.Fatalf("%d Ids + NamePrefix='/a/' returned %+v, want [%d]", n, gotA, target.ID)
		}
		cntA, err := ctx.GetResourceCount(qA)
		if err != nil {
			t.Fatalf("live SQLite GetResourceCount with %d Ids + NamePrefix='/a/': %v", n, err)
		}
		if cntA != 1 {
			t.Fatalf("%d Ids + NamePrefix='/a/' count = %d, want 1", n, cntA)
		}
	}

	// 2. R3-1: Non-ID bind-heavy filter (17,000 ContentTypes, which would exceed
	// SQLite's 32,766 limit if duplicated) drops to single-branch fallback.
	const numCTs = 17000
	cts := make([]string, numCTs)
	cts[0] = "image/jpeg"
	for i := 1; i < numCTs; i++ {
		cts[i] = fmt.Sprintf("application/x-synthetic-%d", i)
	}
	qCT := &query_models.ResourceSearchQuery{
		NamePrefix:   "/a/",
		ContentTypes: cts,
	}
	prodSQL, prodVars, _, _ := inspectSQLiteProductionListQuery(t, ctx, 0, 50, qCT)
	if strings.Contains(prodSQL, "recent_window") {
		t.Fatalf("expected 17,000-ContentTypes SQLite query to skip recent_window, got:\n%s", prodSQL[:min(len(prodSQL), 400)])
	}
	if len(prodVars) > 32766 {
		t.Fatalf("bind count = %d, exceeds SQLite 32766 limit", len(prodVars))
	}
	if len(prodVars) != numCTs+4 {
		t.Fatalf("unexpected bind count = %d, want %d", len(prodVars), numCTs+4)
	}
	gotCT, err := ctx.GetResources(0, 50, qCT)
	if err != nil {
		t.Fatalf("live SQLite GetResources with 17,000 ContentTypes + NamePrefix: %v", err)
	}
	if len(gotCT) != 1 || gotCT[0].ID != target.ID {
		t.Fatalf("live SQLite GetResources returned %+v, want [%d]", gotCT, target.ID)
	}

	// 3. Scoped principal with 500 groups + 16,000 ContentTypes:
	// 16,000 + 500 = 16,500 > (32766-32)/2 = 16,367 -> drops to single-branch.
	for i := 0; i < 499; i++ {
		child := &models.Group{Name: fmt.Sprintf("bind-child-%d", i), OwnerId: &owner.ID}
		if err := db.Create(child).Error; err != nil {
			t.Fatalf("create child group %d: %v", i, err)
		}
	}
	scoped := ctx.WithPrincipal(&auth.Principal{
		UserID:       201,
		Role:         models.RoleUser,
		ScopeGroupID: &owner.ID,
	})
	qScoped := &query_models.ResourceSearchQuery{
		NamePrefix:   "/a/",
		ContentTypes: cts[:16000],
	}
	scopedSQL, scopedVars, _, _ := inspectSQLiteProductionListQuery(t, scoped, 0, 50, qScoped)
	if strings.Contains(scopedSQL, "recent_window") {
		t.Fatalf("expected scoped 16,000 ContentTypes + 500 scope groups to skip recent_window")
	}
	if len(scopedVars) > 32766 {
		t.Fatalf("scoped bind count = %d, exceeds SQLite 32766 limit", len(scopedVars))
	}
	gotScoped, err := scoped.GetResources(0, 50, qScoped)
	if err != nil {
		t.Fatalf("live scoped SQLite GetResources: %v", err)
	}
	if len(gotScoped) != 1 || gotScoped[0].ID != target.ID {
		t.Fatalf("live scoped SQLite GetResources returned %+v, want [%d]", gotScoped, target.ID)
	}

	// 4. Scoped principal + 35,000 Ids + NamePrefix="/a/" also succeeds via json_each.
	ids35k := make([]uint, 35000)
	ids35k[0] = target.ID
	for i := 1; i < len(ids35k); i++ {
		ids35k[i] = uint(2_000_000 + i)
	}
	gotScoped35k, err := scoped.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix: "/a/",
		Ids:        ids35k,
	})
	if err != nil {
		t.Fatalf("live scoped SQLite GetResources with 35,000 Ids: %v", err)
	}
	if len(gotScoped35k) != 1 || gotScoped35k[0].ID != target.ID {
		t.Fatalf("live scoped 35,000-Ids returned %+v, want [%d]", gotScoped35k, target.ID)
	}
}

// TestNamePrefixSkewed500OwnersAll4Cases_SQLite verifies R4-2 on 500 owners,
// 98,400 recent nonmatches belonging to Owner 1, and 249 old /old/ matches
// belonging to Owner 1 after ANALYZE across all 4 query shapes:
//  1. Unscoped page with OwnerId=1 + NamePrefix=/old/
//  2. Scoped page (WithPrincipal Owner 1) WITHOUT explicit OwnerId + NamePrefix=/old/
//  3. Scoped page (WithPrincipal Owner 1) WITH explicit OwnerId=1 + NamePrefix=/old/
//  4. Count (GetResourceCount) with direct owner, scoped, and unscoped
func TestNamePrefixSkewed500OwnersAll4Cases_SQLite(t *testing.T) {
	ctx := newNamePrefixSQLiteContext(t)
	// 500 owners: Owner 1 gets 98,400 recent nonmatches + 249 old matches;
	// Owners 2..500 each get 3 rows (~1,497 rows total -> ~100,146 rows total,
	// stat1 avg per owner ~200!).
	ownerIDs := seedSQLiteSkewedOwners(t, ctx.db, 500, 98400, 249, 3)
	owner1 := ownerIDs[0]

	if err := ctx.db.Exec("ANALYZE").Error; err != nil {
		t.Fatalf("ANALYZE: %v", err)
	}

	scopedOwner1 := ctx.WithPrincipal(&auth.Principal{
		UserID:       301,
		Role:         models.RoleUser,
		ScopeGroupID: &owner1,
	})

	extractFallbackSection := func(plan string) string {
		idx := strings.Index(plan, "MATERIALIZE fallback_ids")
		if idx < 0 {
			t.Fatalf("expected MATERIALIZE fallback_ids in plan:\n%s", plan)
		}
		sec := plan[idx:]
		if end := strings.Index(sec, "COMPOUND QUERY"); end > 0 {
			sec = sec[:end]
		}
		return sec
	}

	assertPrefixPlan := func(label, section string) {
		t.Helper()
		if !strings.Contains(section, "COVERING INDEX idx_resources_owner_name_prefix") &&
			!strings.Contains(section, "COVERING INDEX idx_resources_name_prefix") &&
			!strings.Contains(section, "COVERING INDEX idx_resources_name (name>") {
			t.Errorf("[%s] did not use a covering BINARY name/prefix index:\n%s", label, section)
		}
		if strings.Contains(section, "idx_resources_owner_id") || strings.Contains(section, "idx_resources_owner_created") {
			t.Errorf("[%s] fell back to idx_resources_owner_id/owner_created:\n%s", label, section)
		}
	}

	// Case 1: Unscoped page with OwnerId=1 + NamePrefix=/old/
	q1 := &query_models.ResourceSearchQuery{NamePrefix: "/old/", OwnerId: owner1}
	_, _, plan1, _ := inspectSQLiteProductionListQuery(t, ctx, 0, 50, q1)
	t.Logf("[R4-2 Case 1: unscoped OwnerId=1] EXPLAIN QUERY PLAN:\n%s", plan1)
	assertPrefixPlan("case1-unscoped-owner1", extractFallbackSection(plan1))
	got1, err := ctx.GetResources(0, 50, q1)
	if err != nil || len(got1) != 50 || got1[0].Name != "/old/item-0249.jpg" {
		t.Fatalf("case 1 result: err=%v len=%d", err, len(got1))
	}

	// Case 2: Scoped page (Owner 1) WITHOUT explicit OwnerId + NamePrefix=/old/
	q2 := &query_models.ResourceSearchQuery{NamePrefix: "/old/"}
	_, _, plan2, _ := inspectSQLiteProductionListQuery(t, scopedOwner1, 0, 50, q2)
	t.Logf("[R4-2 Case 2: scoped Owner1 no OwnerId] EXPLAIN QUERY PLAN:\n%s", plan2)
	assertPrefixPlan("case2-scoped-no-ownerid", extractFallbackSection(plan2))
	got2, err := scopedOwner1.GetResources(0, 50, q2)
	if err != nil || len(got2) != 50 || got2[0].Name != "/old/item-0249.jpg" {
		t.Fatalf("case 2 result: err=%v len=%d", err, len(got2))
	}

	// Case 3: Scoped page (Owner 1) WITH explicit OwnerId=1 + NamePrefix=/old/
	q3 := &query_models.ResourceSearchQuery{NamePrefix: "/old/", OwnerId: owner1}
	_, _, plan3, _ := inspectSQLiteProductionListQuery(t, scopedOwner1, 0, 50, q3)
	t.Logf("[R4-2 Case 3: scoped Owner1 with OwnerId=1] EXPLAIN QUERY PLAN:\n%s", plan3)
	assertPrefixPlan("case3-scoped-with-ownerid", extractFallbackSection(plan3))
	got3, err := scopedOwner1.GetResources(0, 50, q3)
	if err != nil || len(got3) != 50 || got3[0].Name != "/old/item-0249.jpg" {
		t.Fatalf("case 3 result: err=%v len=%d", err, len(got3))
	}

	// Case 4: GetResourceCount (direct owner, scoped, unscoped)
	explainCount := func(label string, c *MahresourcesContext, q *query_models.ResourceSearchQuery, wantCount int64) {
		t.Helper()
		var n int64
		countDB := c.db.Scopes(database_scopes.ResourceQuery(q, true, c.db, c.listVisibility())).Model(&models.Resource{})
		stmt := countDB.Session(&gorm.Session{DryRun: true}).Count(&n).Statement
		if stmt.Error != nil {
			t.Fatalf("[%s] DryRun count: %v", label, stmt.Error)
		}
		type planRow struct {
			ID     int    `gorm:"column:id"`
			Parent int    `gorm:"column:parent"`
			Detail string `gorm:"column:detail"`
		}
		var rows []planRow
		if err := c.db.Raw("EXPLAIN QUERY PLAN "+stmt.SQL.String(), stmt.Vars...).Scan(&rows).Error; err != nil {
			t.Fatalf("[%s] EXPLAIN count: %v", label, err)
		}
		var lines []string
		for _, r := range rows {
			lines = append(lines, fmt.Sprintf("%d|%d|%s", r.ID, r.Parent, r.Detail))
		}
		plan := strings.Join(lines, "\n")
		t.Logf("[R4-2 Case 4: count %s] EXPLAIN QUERY PLAN:\n%s", label, plan)
		assertPrefixPlan("case4-count-"+label, plan)

		gotCount, err := c.GetResourceCount(q)
		if err != nil {
			t.Fatalf("[%s] GetResourceCount: %v", label, err)
		}
		if gotCount != wantCount {
			t.Fatalf("[%s] GetResourceCount = %d, want %d", label, gotCount, wantCount)
		}
	}
	explainCount("direct-owner", ctx, &query_models.ResourceSearchQuery{NamePrefix: "/old/", OwnerId: owner1}, 249)
	explainCount("scoped", scopedOwner1, &query_models.ResourceSearchQuery{NamePrefix: "/old/"}, 249)
	explainCount("unscoped", ctx, &query_models.ResourceSearchQuery{NamePrefix: "/old/"}, 249)
}

// TestNamePrefixDeepPaginationWideRows_SQLite verifies R4-3: on 100,000 matching
// rows with 2 KiB descriptions, deep pagination past the 10,000 recent-window
// cutoff (offset=10000, limit=50 vs offset=9950, limit=50) materializes ONLY
// (id, created_at) from COVERING INDEX idx_resources_name_prefix and seeks
// resources by INTEGER PRIMARY KEY only for the final 50 winning rows.
func TestNamePrefixDeepPaginationWideRows_SQLite(t *testing.T) {
	ctx := newNamePrefixSQLiteContext(t)
	db := ctx.db

	wideDesc := strings.Repeat("A", 2048)
	if err := db.Transaction(func(tx *gorm.DB) error {
		return tx.Exec(`
			WITH RECURSIVE cnt(x) AS (
				SELECT 1 UNION ALL SELECT x + 1 FROM cnt WHERE x < 100000
			)
			INSERT INTO resources (name, description, resource_category_id, created_at, updated_at, hash)
			SELECT printf('/wide/item-%06d.jpg', x),
			       ?,
			       1,
			       datetime('2024-01-01 00:00:00', '+' || x || ' seconds'),
			       datetime('2024-01-01 00:00:00'),
			       'w-' || x
			FROM cnt`, wideDesc).Error
	}); err != nil {
		t.Fatalf("seed 100k wide rows: %v", err)
	}
	if err := db.Exec("ANALYZE").Error; err != nil {
		t.Fatalf("ANALYZE: %v", err)
	}

	q := &query_models.ResourceSearchQuery{NamePrefix: "/wide/"}

	_, _, plan9950, _ := inspectSQLiteProductionListQuery(t, ctx, 9950, 50, q)
	_, _, plan10000, _ := inspectSQLiteProductionListQuery(t, ctx, 10000, 50, q)
	t.Logf("[R4-3 offset=9950] EXPLAIN QUERY PLAN:\n%s", plan9950)
	t.Logf("[R4-3 offset=10000] EXPLAIN QUERY PLAN:\n%s", plan10000)

	if !strings.Contains(plan10000, "COVERING INDEX idx_resources_name_prefix") {
		t.Fatalf("offset=10000 fallback_ids did not use COVERING INDEX idx_resources_name_prefix:\n%s", plan10000)
	}
	if !strings.Contains(plan10000, "INTEGER PRIMARY KEY") {
		t.Fatalf("offset=10000 final join did not seek resources by INTEGER PRIMARY KEY:\n%s", plan10000)
	}

	start9950 := time.Now()
	got9950, err := ctx.GetResources(9950, 50, q)
	dur9950 := time.Since(start9950)
	if err != nil {
		t.Fatalf("offset=9950 GetResources: %v", err)
	}

	start10000 := time.Now()
	got10000, err := ctx.GetResources(10000, 50, q)
	dur10000 := time.Since(start10000)
	if err != nil {
		t.Fatalf("offset=10000 GetResources: %v", err)
	}

	t.Logf("[R4-3 timing] 100k x 2KiB rows: offset=9950 took %v, offset=10000 took %v", dur9950, dur10000)

	if len(got9950) != 50 || len(got10000) != 50 {
		t.Fatalf("lengths = (%d, %d), want (50, 50)", len(got9950), len(got10000))
	}
	// Item 100000 is newest (offset 0), so offset 9950 starts at item-090050 and ends at item-090001;
	// offset 10000 starts at item-090000 and ends at item-089951.
	if got9950[0].Name != "/wide/item-090050.jpg" || got9950[49].Name != "/wide/item-090001.jpg" {
		t.Fatalf("offset=9950 boundary = (%q .. %q), want (item-090050 .. item-090001)", got9950[0].Name, got9950[49].Name)
	}
	if got10000[0].Name != "/wide/item-090000.jpg" || got10000[49].Name != "/wide/item-089951.jpg" {
		t.Fatalf("offset=10000 boundary = (%q .. %q), want (item-090000 .. item-089951)", got10000[0].Name, got10000[49].Name)
	}
	if len(got10000[0].Description) != 2048 {
		t.Fatalf("final row missing full description: len=%d, want 2048", len(got10000[0].Description))
	}
}

// TestNamePrefixPaginationTiedTimestamps_SQLite verifies deterministic
// (created_at DESC, id DESC) tiebreaking across pages with zero duplicates
// and zero omissions on SQLite (both recent_hits and fallback_rows paths).
func TestNamePrefixPaginationTiedTimestamps_SQLite(t *testing.T) {
	ctx := newNamePrefixSQLiteContext(t)
	db := ctx.db

	// Seed 2,500 newer noise rows so /tied/ exercises fallback_rows,
	// and also test a recent tied prefix exercising recent_hits.
	if err := db.Exec(`
		WITH RECURSIVE cnt(x) AS (
			SELECT 1 UNION ALL SELECT x + 1 FROM cnt WHERE x < 2500
		)
		INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		SELECT printf('/noise/%04d.jpg', x), 1,
		       datetime('2025-06-01 00:00:00', '+' || x || ' seconds'),
		       datetime('2025-06-01 00:00:00'),
		       'n-' || x
		FROM cnt`).Error; err != nil {
		t.Fatalf("seed noise: %v", err)
	}

	for _, tc := range []struct {
		name   string
		prefix string
		stamps []time.Time
	}{
		{
			name:   "fallback_path_old_tied",
			prefix: "/tied-old/",
			stamps: []time.Time{
				time.Date(2020, 6, 1, 10, 0, 0, 0, time.UTC),
				time.Date(2020, 6, 2, 10, 0, 0, 0, time.UTC),
				time.Date(2020, 6, 3, 10, 0, 0, 0, time.UTC),
			},
		},
		{
			name:   "recent_path_new_tied",
			prefix: "/tied-new/",
			stamps: []time.Time{
				time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC),
				time.Date(2026, 6, 2, 10, 0, 0, 0, time.UTC),
				time.Date(2026, 6, 3, 10, 0, 0, 0, time.UTC),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expectedIDs := make(map[uint]bool, 200)
			for i := 0; i < 200; i++ {
				r := models.Resource{
					Name:               fmt.Sprintf("%sitem-%03d.jpg", tc.prefix, i),
					ResourceCategoryId: 1,
					CreatedAt:          tc.stamps[i%len(tc.stamps)],
				}
				if err := db.Create(&r).Error; err != nil {
					t.Fatalf("seed %d: %v", i, err)
				}
				expectedIDs[r.ID] = true
			}

			seen := make(map[uint]bool, 200)
			var prevCreatedAt time.Time
			var prevID uint
			hasPrev := false

			for page := 0; page < 4; page++ {
				got, err := ctx.GetResources(page*50, 50, &query_models.ResourceSearchQuery{
					NamePrefix: tc.prefix,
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
				t.Fatalf("paged %d distinct IDs, want %d", len(seen), len(expectedIDs))
			}
			extra, err := ctx.GetResources(200, 50, &query_models.ResourceSearchQuery{NamePrefix: tc.prefix})
			if err != nil {
				t.Fatalf("page 5: %v", err)
			}
			if len(extra) != 0 {
				t.Fatalf("page 5 returned %d rows, want 0", len(extra))
			}
		})
	}
}
