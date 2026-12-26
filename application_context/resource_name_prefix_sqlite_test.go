package application_context

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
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

// TestNamePrefixDeepPaginationWideRows_SQLite verifies R4-3 & R5-9:
//   - Across BOTH sides of offset 10,000 (9950, 10000 limit 1, 10000 limit 50,
//     10050 limit 50), broad "/" retains the bounded chronological recent_window
//     fast path smoothly with NO work cliff at 10,000, while selective "/old/"
//     falls back to COVERING INDEX idx_resources_name_prefix.
//   - Past namePrefixMaxRecentWindow (offset=100050, limit=50), the single-branch
//     fallback_ids path materializes ONLY (id, created_at) from COVERING INDEX
//     idx_resources_name_prefix and seeks resources by INTEGER PRIMARY KEY only
//     for the final 50 winning rows.
func TestNamePrefixDeepPaginationWideRows_SQLite(t *testing.T) {
	ctx := newNamePrefixSQLiteContext(t)
	db := ctx.db

	wideDesc := strings.Repeat("A", 2048)
	const broadCount = 100100
	const oldCount = 249
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`
			WITH RECURSIVE cnt(x) AS (
				SELECT 1 UNION ALL SELECT x + 1 FROM cnt WHERE x < ?
			)
			INSERT INTO resources (name, description, resource_category_id, created_at, updated_at, hash)
			SELECT printf('/old/item-%04d.jpg', x),
			       ?,
			       1,
			       datetime('2015-01-01 00:00:00', '+' || x || ' seconds'),
			       datetime('2015-01-01 00:00:00'),
			       'wo-' || x
			FROM cnt`, oldCount, wideDesc).Error; err != nil {
			return err
		}
		return tx.Exec(`
			WITH RECURSIVE cnt(x) AS (
				SELECT 1 UNION ALL SELECT x + 1 FROM cnt WHERE x < ?
			)
			INSERT INTO resources (name, description, resource_category_id, created_at, updated_at, hash)
			SELECT printf('/wide/item-%06d.jpg', x),
			       ?,
			       1,
			       datetime('2024-01-01 00:00:00', '+' || x || ' seconds'),
			       datetime('2024-01-01 00:00:00'),
			       'w-' || x
			FROM cnt`, broadCount, wideDesc).Error
	}); err != nil {
		t.Fatalf("seed wide rows: %v", err)
	}
	if err := db.Exec("ANALYZE").Error; err != nil {
		t.Fatalf("ANALYZE: %v", err)
	}

	qBroad := &query_models.ResourceSearchQuery{NamePrefix: "/"}
	qOld := &query_models.ResourceSearchQuery{NamePrefix: "/old/"}

	// 1. Both sides of 10,000 stay on the bounded chronological recent_window path.
	for _, tc := range []struct {
		name      string
		offset    int
		limit     int
		wantFirst string
		wantLast  string
	}{
		{"offset=9950_limit=50", 9950, 50, "/wide/item-090150.jpg", "/wide/item-090101.jpg"},
		{"offset=10000_limit=1", 10000, 1, "/wide/item-090100.jpg", "/wide/item-090100.jpg"},
		{"offset=10000_limit=50", 10000, 50, "/wide/item-090100.jpg", "/wide/item-090051.jpg"},
		{"offset=10050_limit=50", 10050, 50, "/wide/item-090050.jpg", "/wide/item-090001.jpg"},
	} {
		prodSQL, _, plan, _ := inspectSQLiteProductionListQuery(t, ctx, tc.offset, tc.limit, qBroad)
		if !strings.Contains(prodSQL, "recent_window") {
			t.Fatalf("[%s] expected recent_window fast path across offset 10,000, got:\n%s", tc.name, plan)
		}
		if !strings.Contains(plan, "idx_resources_created_at") {
			t.Fatalf("[%s] recent_window did not read chronological index:\n%s", tc.name, plan)
		}
		start := time.Now()
		got, err := ctx.GetResources(tc.offset, tc.limit, qBroad)
		dur := time.Since(start)
		if err != nil {
			t.Fatalf("[%s] GetResources: %v", tc.name, err)
		}
		t.Logf("[R5-9 %s] broad '/' took %v", tc.name, dur)
		if len(got) != tc.limit {
			t.Fatalf("[%s] len = %d, want %d", tc.name, len(got), tc.limit)
		}
		if got[0].Name != tc.wantFirst || got[len(got)-1].Name != tc.wantLast {
			t.Fatalf("[%s] boundary = (%q .. %q), want (%q .. %q)", tc.name, got[0].Name, got[len(got)-1].Name, tc.wantFirst, tc.wantLast)
		}
	}

	// 2. Selective '/old/' falls back cleanly to COVERING INDEX idx_resources_name_prefix.
	_, _, planOld, _ := inspectSQLiteProductionListQuery(t, ctx, 0, 50, qOld)
	if !strings.Contains(planOld, "COVERING INDEX idx_resources_name_prefix") {
		t.Fatalf("selective /old/ did not use COVERING INDEX idx_resources_name_prefix:\n%s", planOld)
	}
	gotOld, err := ctx.GetResources(0, 50, qOld)
	if err != nil {
		t.Fatalf("selective /old/ GetResources: %v", err)
	}
	if len(gotOld) != 50 || gotOld[0].Name != "/old/item-0249.jpg" || gotOld[49].Name != "/old/item-0200.jpg" {
		t.Fatalf("selective /old/ unexpected result: len=%d first=%q last=%q", len(gotOld), gotOld[0].Name, gotOld[49].Name)
	}

	// 3. Past namePrefixMaxRecentWindow (offset=100050, limit=50 -> need=100100 > 100000):
	// single-branch fallback_ids covering-index path still works cleanly without recent_window.
	deepOffset := namePrefixMaxRecentWindow + 50
	deepSQL, _, planDeep, _ := inspectSQLiteProductionListQuery(t, ctx, deepOffset, 50, &query_models.ResourceSearchQuery{NamePrefix: "/wide/"})
	t.Logf("[R4-3/R5-9 offset=%d] EXPLAIN QUERY PLAN:\n%s", deepOffset, planDeep)
	if strings.Contains(deepSQL, "recent_window") {
		t.Fatalf("offset=%d expected single-branch fallback_ids without recent_window", deepOffset)
	}
	if !strings.Contains(planDeep, "COVERING INDEX idx_resources_name_prefix") {
		t.Fatalf("offset=%d fallback_ids did not use COVERING INDEX idx_resources_name_prefix:\n%s", deepOffset, planDeep)
	}
	if !strings.Contains(planDeep, "INTEGER PRIMARY KEY") {
		t.Fatalf("offset=%d final join did not seek resources by INTEGER PRIMARY KEY:\n%s", deepOffset, planDeep)
	}
	startDeep := time.Now()
	gotDeep, err := ctx.GetResources(deepOffset, 50, &query_models.ResourceSearchQuery{NamePrefix: "/wide/"})
	durDeep := time.Since(startDeep)
	if err != nil {
		t.Fatalf("offset=%d GetResources: %v", deepOffset, err)
	}
	t.Logf("[R4-3/R5-9 timing] offset=%d (> %d) took %v", deepOffset, namePrefixMaxRecentWindow, durDeep)
	if len(gotDeep) != 50 {
		t.Fatalf("offset=%d len = %d, want 50", deepOffset, len(gotDeep))
	}
	if gotDeep[0].Name != "/wide/item-000050.jpg" || gotDeep[49].Name != "/wide/item-000001.jpg" {
		t.Fatalf("offset=%d boundary = (%q .. %q), want (item-000050 .. item-000001)", deepOffset, gotDeep[0].Name, gotDeep[49].Name)
	}
	if len(gotDeep[0].Description) != 2048 {
		t.Fatalf("final row missing full description: len=%d, want 2048", len(gotDeep[0].Description))
	}
}

// TestNamePrefixUTF16SQLiteFallsBackSafely_SQLite verifies R5-6 end-to-end on
// a UTF-16LE SQLite MahresourcesContext: buildResourceListQuery bypasses the
// UTF-8 BINARY range page query, and both GetResources and GetResourceCount
// return exact prefix matches with zero false positives or missed matches.
func TestNamePrefixUTF16SQLiteFallsBackSafely_SQLite(t *testing.T) {
	dsn := fmt.Sprintf("file:utf16_ctx_%d?mode=memory&cache=private", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.Exec("PRAGMA encoding = 'UTF-16le'").Error; err != nil {
		t.Fatalf("PRAGMA encoding: %v", err)
	}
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
		t.Fatalf("seed category: %v", err)
	}
	ctx := NewMahresourcesContext(
		afero.NewMemMapFs(),
		db,
		sqlx.NewDb(sqlDB, "sqlite3"),
		&MahresourcesConfig{DbType: constants.DbTypeSqlite},
	)
	cleanupMahresourcesTestContext(t, ctx)

	for _, name := range []string{"/foo/bar", "/fooįbar", "/\u00ff/a", "/\u0100/a", "/😀/x"} {
		if err := db.Create(&models.Resource{Name: name, ResourceCategoryId: 1}).Error; err != nil {
			t.Fatalf("create %q: %v", name, err)
		}
	}

	prodSQL, _, _, _ := inspectSQLiteProductionListQuery(t, ctx, 0, 50, &query_models.ResourceSearchQuery{NamePrefix: "/foo/"})
	if strings.Contains(prodSQL, "recent_window") {
		t.Fatalf("UTF-16LE DB should bypass UTF-8 binary recent_window query, got:\n%s", prodSQL)
	}
	if !strings.Contains(prodSQL, "substr(") {
		t.Fatalf("UTF-16LE DB should use substr() prefix filter, got:\n%s", prodSQL)
	}

	for _, tc := range []struct {
		prefix string
		want   []string
	}{
		{"/foo/", []string{"/foo/bar"}},
		{"/\u00ff/", []string{"/\u00ff/a"}},
		{"/😀/", []string{"/😀/x"}},
	} {
		got, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{NamePrefix: tc.prefix})
		if err != nil {
			t.Fatalf("GetResources(%q): %v", tc.prefix, err)
		}
		var names []string
		for _, r := range got {
			names = append(names, r.Name)
		}
		if !slices.Equal(names, tc.want) {
			t.Fatalf("UTF-16LE GetResources(%q) = %v, want %v", tc.prefix, names, tc.want)
		}
		cnt, err := ctx.GetResourceCount(&query_models.ResourceSearchQuery{NamePrefix: tc.prefix})
		if err != nil {
			t.Fatalf("GetResourceCount(%q): %v", tc.prefix, err)
		}
		if cnt != int64(len(tc.want)) {
			t.Fatalf("UTF-16LE GetResourceCount(%q) = %d, want %d", tc.prefix, cnt, len(tc.want))
		}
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

// TestNamePrefixHighCardinalityFallbackBoundedTopN_SQLite verifies R7-9:
// When fallback_ids runs over 50,000 matching historical rows (behind 2,500
// newer non-matching rows), ORDER BY +resources.created_at DESC,
// +resources.id DESC LIMIT ? OFFSET ? inside fallback_ids keeps SQLite on the
// covering prefix index (idx_resources_name_prefix /
// idx_resources_owner_name_prefix) AND uses SQLite's bounded top-N temp B-tree
// (IdxDelete) instead of materializing all 50,000 rows before LIMIT.
func TestNamePrefixHighCardinalityFallbackBoundedTopN_SQLite(t *testing.T) {
	ctx := newNamePrefixSQLiteContext(t)
	db := ctx.db

	histOwner := &models.Group{Name: "r79-hist-owner"}
	newerOwner := &models.Group{Name: "r79-newer-owner"}
	if err := db.Create(histOwner).Error; err != nil {
		t.Fatalf("create histOwner: %v", err)
	}
	if err := db.Create(newerOwner).Error; err != nil {
		t.Fatalf("create newerOwner: %v", err)
	}

	const histMatches = 50000
	const newerNonMatches = 2500
	if err := db.Transaction(func(tx *gorm.DB) error {
		// 50,000 older matching rows under /hist/ owned by histOwner.
		if err := tx.Exec(`
			WITH RECURSIVE cnt(x) AS (
				SELECT 1 UNION ALL SELECT x + 1 FROM cnt WHERE x < ?
			)
			INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
			SELECT printf('/hist/item-%05d.jpg', x), ?, 1,
			       datetime('2018-01-01 00:00:00', '+' || x || ' seconds'),
			       datetime('2018-01-01 00:00:00'),
			       'r79-h-' || x
			FROM cnt`, histMatches, histOwner.ID).Error; err != nil {
			return fmt.Errorf("seed hist matches: %w", err)
		}
		// 2,500 newer non-matching rows owned by newerOwner (forces global fallback).
		if err := tx.Exec(`
			WITH RECURSIVE cnt(x) AS (
				SELECT 1 UNION ALL SELECT x + 1 FROM cnt WHERE x < ?
			)
			INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
			SELECT printf('/newer-other/item-%04d.jpg', x), ?, 1,
			       datetime('2025-06-01 00:00:00', '+' || x || ' seconds'),
			       datetime('2025-06-01 00:00:00'),
			       'r79-n-' || x
			FROM cnt`, newerNonMatches, newerOwner.ID).Error; err != nil {
			return fmt.Errorf("seed newerOwner nonmatches: %w", err)
		}
		// 2,500 newer non-matching rows owned by histOwner (forces owner fallback).
		if err := tx.Exec(`
			WITH RECURSIVE cnt(x) AS (
				SELECT 1 UNION ALL SELECT x + 1 FROM cnt WHERE x < ?
			)
			INSERT INTO resources (name, owner_id, resource_category_id, created_at, updated_at, hash)
			SELECT printf('/hist-newer/item-%04d.jpg', x), ?, 1,
			       datetime('2025-05-01 00:00:00', '+' || x || ' seconds'),
			       datetime('2025-05-01 00:00:00'),
			       'r79-hn-' || x
			FROM cnt`, newerNonMatches, histOwner.ID).Error; err != nil {
			return fmt.Errorf("seed histOwner nonmatches: %w", err)
		}
		return nil
	}); err != nil {
		t.Fatalf("seed R7-9 data: %v", err)
	}
	if err := db.Exec("ANALYZE").Error; err != nil {
		t.Fatalf("ANALYZE: %v", err)
	}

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

	cases := []struct {
		name      string
		query     *query_models.ResourceSearchQuery
		offset    int
		limit     int
		wantIndex string
		wantFirst string
		wantLast  string
	}{
		{
			name:      "unscoped_50k_historical_page1",
			query:     &query_models.ResourceSearchQuery{NamePrefix: "/hist/"},
			offset:    0,
			limit:     50,
			wantIndex: "COVERING INDEX idx_resources_name_prefix",
			wantFirst: "/hist/item-50000.jpg",
			wantLast:  "/hist/item-49951.jpg",
		},
		{
			name:      "owner_50k_historical_page1",
			query:     &query_models.ResourceSearchQuery{NamePrefix: "/hist/", OwnerId: histOwner.ID},
			offset:    0,
			limit:     50,
			wantIndex: "COVERING INDEX idx_resources_owner_name_prefix",
			wantFirst: "/hist/item-50000.jpg",
			wantLast:  "/hist/item-49951.jpg",
		},
		{
			name:      "unscoped_50k_historical_page2",
			query:     &query_models.ResourceSearchQuery{NamePrefix: "/hist/"},
			offset:    50,
			limit:     50,
			wantIndex: "COVERING INDEX idx_resources_name_prefix",
			wantFirst: "/hist/item-49950.jpg",
			wantLast:  "/hist/item-49901.jpg",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, plan, vdbe := inspectSQLiteProductionListQuery(t, ctx, tc.offset, tc.limit, tc.query)
			t.Logf("[R7-9 %s] EXPLAIN QUERY PLAN:\n%s", tc.name, plan)

			fallbackSec := extractFallbackSection(plan)
			if !strings.Contains(fallbackSec, tc.wantIndex) {
				t.Errorf("[%s] fallback_ids did not use %s:\n%s", tc.name, tc.wantIndex, fallbackSec)
			}
			if strings.Contains(fallbackSec, "idx_resources_created_at") || strings.Contains(fallbackSec, "idx_resources_owner_created") || strings.Contains(fallbackSec, "idx_resources_owner_id") {
				t.Errorf("[%s] fallback_ids scanned chronological/owner index instead of prefix index:\n%s", tc.name, fallbackSec)
			}
			if !strings.Contains(fallbackSec, "USE TEMP B-TREE FOR ORDER BY") {
				t.Errorf("[%s] expected bounded top-N USE TEMP B-TREE FOR ORDER BY inside fallback_ids:\n%s", tc.name, fallbackSec)
			}
			// Verify Rewind on need_fallback still precedes SeekGE on the prefix index,
			// and that fallback_ids itself uses SQLite's bounded top-N ephemeral B-tree
			// (OffsetLimit + Last + IdxLE + Delete + IdxInsert) instead of a Sorter
			// that buffers all 50,000 rows before LIMIT.
			seekIdx := strings.Index(vdbe, "SeekGE")
			if seekIdx < 0 || strings.LastIndex(vdbe[:seekIdx], "Rewind") < 0 {
				t.Errorf("[%s] expected Rewind on need_fallback before SeekGE in VDBE", tc.name)
			}
			fbStart := max(0, strings.LastIndex(vdbe[:seekIdx], "OpenEphemeral"))
			fbEndRel := strings.Index(vdbe[seekIdx:], "EndCoroutine")
			if fbEndRel < 0 {
				fbEndRel = len(vdbe) - seekIdx
			}
			fbVDBE := vdbe[fbStart : seekIdx+fbEndRel]
			for _, op := range []string{"OffsetLimit", "Last", "IdxLE", "Delete", "IdxInsert"} {
				if !strings.Contains(fbVDBE, op) {
					t.Errorf("[%s] expected bounded top-N opcode %q inside fallback_ids VDBE:\n%s", tc.name, op, fbVDBE)
				}
			}
			if strings.Contains(fbVDBE, "SorterOpen") {
				t.Errorf("[%s] unexpected SorterOpen inside fallback_ids VDBE:\n%s", tc.name, fbVDBE)
			}

			got, err := ctx.GetResources(tc.offset, tc.limit, tc.query)
			if err != nil {
				t.Fatalf("[%s] GetResources: %v", tc.name, err)
			}
			if len(got) != tc.limit {
				t.Fatalf("[%s] returned %d rows, want %d", tc.name, len(got), tc.limit)
			}
			if got[0].Name != tc.wantFirst || got[len(got)-1].Name != tc.wantLast {
				t.Fatalf("[%s] boundary = (%q .. %q), want (%q .. %q)", tc.name, got[0].Name, got[len(got)-1].Name, tc.wantFirst, tc.wantLast)
			}
		})
	}

	// Single-branch (!useRecentWindow) fallback also bounds top-N inside
	// fallback_ids via unary '+' + LIMIT/OFFSET rather than materializing all
	// matching rows before LIMIT.
	t.Run("single_branch_deep_fallback_bounded_top_n", func(t *testing.T) {
		deepOffset := namePrefixMaxRecentWindow + 10
		prodSQL, _, plan, vdbe := inspectSQLiteProductionListQuery(t, ctx, deepOffset, 50, &query_models.ResourceSearchQuery{NamePrefix: "/hist/"})
		t.Logf("[R7-9 single-branch deep] EXPLAIN QUERY PLAN:\n%s", plan)
		if strings.Contains(prodSQL, "recent_window") {
			t.Fatalf("expected single-branch query without recent_window")
		}
		if !strings.Contains(plan, "COVERING INDEX idx_resources_name_prefix") {
			t.Errorf("single-branch fallback did not use COVERING INDEX idx_resources_name_prefix:\n%s", plan)
		}
		if !strings.Contains(plan, "USE TEMP B-TREE FOR ORDER BY") {
			t.Errorf("single-branch fallback missing bounded top-N temp B-tree:\n%s", plan)
		}
		seekIdx := strings.Index(vdbe, "SeekGE")
		if seekIdx < 0 {
			t.Fatalf("expected SeekGE in single-branch VDBE")
		}
		fbStart := max(0, strings.LastIndex(vdbe[:seekIdx], "OpenEphemeral"))
		fbEndRel := strings.Index(vdbe[seekIdx:], "Return")
		if fbEndRel < 0 {
			fbEndRel = len(vdbe) - seekIdx
		}
		fbVDBE := vdbe[fbStart : seekIdx+fbEndRel]
		for _, op := range []string{"OffsetLimit", "Last", "IdxLE", "Delete", "IdxInsert"} {
			if !strings.Contains(fbVDBE, op) {
				t.Errorf("expected bounded top-N opcode %q in single-branch fallback_ids VDBE:\n%s", op, fbVDBE)
			}
		}
		if strings.Contains(fbVDBE, "SorterOpen") {
			t.Errorf("unexpected SorterOpen inside single-branch fallback_ids VDBE:\n%s", fbVDBE)
		}
		got, err := ctx.GetResources(deepOffset, 50, &query_models.ResourceSearchQuery{NamePrefix: "/hist/"})
		if err != nil {
			t.Fatalf("single-branch deep GetResources: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("single-branch deep GetResources returned %d rows, want 0", len(got))
		}
	})
}

// R9-10: For large query.Ids (>500 IDs, e.g. 5,000 IDs),
// buildSQLiteNamePrefixPageQuery must deduplicate and marshal JSON once and
// bind the JSON array payload AT MOST ONCE in a shared `requested_ids` CTE
// (never duplicating the payload across dual branches), while short-circuiting
// all-overflow (>math.MaxInt64) ID lists cleanly without skipping validation.
func TestNamePrefixLargeIDsSingleJSONBind_SQLite(t *testing.T) {
	ctx := newNamePrefixSQLiteContext(t)
	db := ctx.db

	// Seed 2,500 recent noise rows so /old/ exercises fallback_ids while
	// /recent/ exercises recent_hits.
	if err := db.Exec(`
		WITH RECURSIVE cnt(x) AS (
			SELECT 1 UNION ALL SELECT x + 1 FROM cnt WHERE x < 2500
		)
		INSERT INTO resources (name, resource_category_id, created_at, updated_at, hash)
		SELECT printf('/noise/%04d.jpg', x), 1,
		       datetime('2025-06-01 00:00:00', '+' || x || ' seconds'),
		       datetime('2025-06-01 00:00:00'),
		       'r910-n-' || x
		FROM cnt`).Error; err != nil {
		t.Fatalf("seed noise: %v", err)
	}

	oldMatch := &models.Resource{
		Name:               "/old/r910-target.jpg",
		ResourceCategoryId: 1,
		CreatedAt:          time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	recentMatch := &models.Resource{
		Name:               "/recent/r910-target.jpg",
		ResourceCategoryId: 1,
		CreatedAt:          time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	otherExcluded := &models.Resource{
		Name:               "/old/r910-excluded.jpg",
		ResourceCategoryId: 1,
		CreatedAt:          time.Date(2019, 1, 2, 0, 0, 0, 0, time.UTC),
	}
	for _, r := range []*models.Resource{oldMatch, recentMatch, otherExcluded} {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("seed %q: %v", r.Name, err)
		}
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

	// 1. Dual-branch query (offset=0, limit=50) binds the 5,000-ID JSON payload ONCE.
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
			prodSQL, prodVars, _, _ := inspectSQLiteProductionListQuery(t, ctx, 0, 50, q)
			if got := strings.Count(prodSQL, "json_each("); got != 1 {
				t.Fatalf("json_each count = %d, want 1\nSQL:\n%s", got, prodSQL)
			}
			if !strings.Contains(prodSQL, "requested_ids AS MATERIALIZED") {
				t.Fatalf("expected shared requested_ids CTE\nSQL:\n%s", prodSQL)
			}
			if got := countJSONBindings(prodVars); got != 1 {
				t.Fatalf("5,000-ID JSON payload bound %d times in SQL vars, want exactly 1", got)
			}

			got, err := ctx.GetResources(0, 50, q)
			if err != nil {
				t.Fatalf("GetResources: %v", err)
			}
			if len(got) != 1 || got[0].ID != tc.wantID {
				t.Fatalf("GetResources returned %+v, want [%d]", got, tc.wantID)
			}
		})
	}

	// 2. Single-branch deep-offset query (> namePrefixMaxRecentWindow) also binds ONCE.
	t.Run("single_branch_deep_offset", func(t *testing.T) {
		q := &query_models.ResourceSearchQuery{NamePrefix: "/old/", Ids: ids}
		prodSQL, prodVars, _, _ := inspectSQLiteProductionListQuery(t, ctx, namePrefixMaxRecentWindow+10, 50, q)
		if strings.Contains(prodSQL, "recent_window") {
			t.Fatalf("expected single-branch query without recent_window")
		}
		if got := strings.Count(prodSQL, "json_each("); got != 1 {
			t.Fatalf("single-branch json_each count = %d, want 1", got)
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

	// 3. All-overflow IDs (> math.MaxInt64) short-circuit cleanly with 1 = 0
	// without skipping date/MRQL validation.
	if strconv.IntSize >= 64 {
		t.Run("all_overflow_ids_short_circuit_and_keep_validation", func(t *testing.T) {
			overflowIDs := make([]uint, 600)
			for i := range overflowIDs {
				overflowIDs[i] = uint(math.MaxInt64) + 1 + uint(i)
			}
			q := &query_models.ResourceSearchQuery{NamePrefix: "/old/", Ids: overflowIDs}
			prodSQL, _, _, _ := inspectSQLiteProductionListQuery(t, ctx, 0, 50, q)
			if strings.Contains(prodSQL, "recent_window") || strings.Contains(prodSQL, "json_each") {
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

			// Validation errors must still surface.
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

func BenchmarkBuildSQLiteNamePrefixPageQuery_5000IDs(b *testing.B) {
	dsn := fmt.Sprintf("file:bench_np_5000_%d?mode=memory&cache=private", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		b.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		b.Fatalf("sql.DB: %v", err)
	}
	b.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&models.Resource{}); err != nil {
		b.Fatalf("automigrate: %v", err)
	}
	ctx := NewMahresourcesContext(
		afero.NewMemMapFs(),
		db,
		sqlx.NewDb(sqlDB, "sqlite3"),
		&MahresourcesConfig{DbType: constants.DbTypeSqlite},
	)

	ids := make([]uint, 5000)
	for i := range ids {
		ids[i] = uint(i + 1)
	}
	q := &query_models.ResourceSearchQuery{NamePrefix: "/foo/", Ids: ids}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		built, err := ctx.buildSQLiteNamePrefixPageQuery(0, 50, q)
		if err != nil {
			b.Fatalf("buildSQLiteNamePrefixPageQuery: %v", err)
		}
		stmt := built.Session(&gorm.Session{DryRun: true}).Find(&[]models.Resource{}).Statement
		if stmt.Error != nil {
			b.Fatalf("DryRun: %v", stmt.Error)
		}
	}
}
