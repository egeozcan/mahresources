package application_context

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
)

// R10-9: GetResourceTimelineCounts prepares large query.Ids once before the
// bucket loop and reuses the prepared filter across every bucket's created and
// updated queries, returning accurate counts when combined with NamePrefix.
func TestGetResourceTimelineCountsLargeIDsAndNamePrefix(t *testing.T) {
	ctx := newNamePrefixSQLiteContext(t)
	db := ctx.db

	jan := time.Date(2025, 1, 15, 12, 0, 0, 0, time.UTC)
	feb := time.Date(2025, 2, 15, 12, 0, 0, 0, time.UTC)
	mar := time.Date(2025, 3, 15, 12, 0, 0, 0, time.UTC)

	seed := func(name string, createdAt, updatedAt time.Time) uint {
		t.Helper()
		r := &models.Resource{
			Name:               name,
			ResourceCategoryId: 1,
			CreatedAt:          createdAt,
			UpdatedAt:          updatedAt,
		}
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("create %q: %v", name, err)
		}
		// Explicitly persist updated_at so GORM's auto-timestamp does not overwrite it.
		if err := db.Model(r).UpdateColumn("updated_at", updatedAt).Error; err != nil {
			t.Fatalf("set updated_at for %q: %v", name, err)
		}
		return r.ID
	}

	// Matching prefix + included in query.Ids:
	// - r1: created Jan, updated Jan (same instant -> created=1 in Jan, updated=0)
	// - r2: created Jan, updated Mar (-> created=1 in Jan, updated=1 in Mar)
	// - r3: created Feb, updated Mar (-> created=1 in Feb, updated=1 in Mar)
	r1 := seed("/timeline/a.jpg", jan, jan)
	r2 := seed("/timeline/b.jpg", jan, mar)
	r3 := seed("/timeline/c.jpg", feb, mar)

	// Excluded by NamePrefix (included in query.Ids):
	rOtherPrefix := seed("/other/d.jpg", jan, mar)

	// Excluded by query.Ids (matches NamePrefix):
	_ = seed("/timeline/excluded.jpg", jan, mar)

	// Build a large ID list (> 500 unique IDs, triggering the json_each path)
	// with duplicates mixed in.
	ids := make([]uint, 0, 1200)
	ids = append(ids, r1, r2, r3, rOtherPrefix, r1, r2)
	for i := 0; i < 1194; i++ {
		ids = append(ids, uint(100_000+i))
	}

	anchor := time.Date(2025, 3, 20, 0, 0, 0, 0, time.UTC)
	boundaries := GenerateBucketBoundaries("monthly", anchor, 24)

	start := time.Now()
	buckets, err := ctx.GetResourceTimelineCounts(&query_models.ResourceSearchQuery{
		NamePrefix: "/timeline/",
		Ids:        ids,
	}, boundaries)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("GetResourceTimelineCounts: %v", err)
	}
	if len(buckets) != 24 {
		t.Fatalf("len(buckets) = %d, want 24", len(buckets))
	}
	if elapsed > 5*time.Second {
		t.Fatalf("GetResourceTimelineCounts across 24 buckets with 1200 IDs took %v (unexpectedly slow)", elapsed)
	}

	byLabel := make(map[string]models.TimelineBucket, len(buckets))
	for _, b := range buckets {
		byLabel[b.Label] = b
	}

	wantCreated := map[string]int64{
		"2025-01": 2, // r1, r2
		"2025-02": 1, // r3
	}
	wantUpdated := map[string]int64{
		"2025-03": 2, // r2, r3
	}
	for _, b := range buckets {
		if b.Created != wantCreated[b.Label] || b.Updated != wantUpdated[b.Label] {
			t.Errorf("bucket %s = (created=%d, updated=%d), want (created=%d, updated=%d)",
				b.Label, b.Created, b.Updated, wantCreated[b.Label], wantUpdated[b.Label])
		}
	}

	// Verify all-overflow IDs (> math.MaxInt64) return zero counts while still
	// surfacing validation errors such as ErrInvalidDateFilter.
	if strconv.IntSize >= 64 {
		overflowIDs := make([]uint, 600)
		for i := range overflowIDs {
			overflowIDs[i] = uint(math.MaxInt64) + 1 + uint(i)
		}
		emptyBuckets, err := ctx.GetResourceTimelineCounts(&query_models.ResourceSearchQuery{
			NamePrefix: "/timeline/",
			Ids:        overflowIDs,
		}, boundaries[:3])
		if err != nil {
			t.Fatalf("GetResourceTimelineCounts all-overflow: %v", err)
		}
		for _, b := range emptyBuckets {
			if b.Created != 0 || b.Updated != 0 {
				t.Fatalf("overflow IDs bucket %s = (%d, %d), want (0, 0)", b.Label, b.Created, b.Updated)
			}
		}

		_, err = ctx.GetResourceTimelineCounts(&query_models.ResourceSearchQuery{
			NamePrefix:   "/timeline/",
			Ids:          overflowIDs,
			CreatedAfter: "not-a-date",
		}, boundaries[:1])
		if !errors.Is(err, database_scopes.ErrInvalidDateFilter) {
			t.Fatalf("overflow IDs + invalid date err = %v, want ErrInvalidDateFilter", err)
		}
	}
	_ = fmt.Sprintf("verified %d buckets in %v", len(byLabel), elapsed)
}

// R11-11: Unowned-resource searches (ShowWithoutOwner=true) push
// `owner_id IS NULL` into SQLite's chronological recent_window probe so skewed
// libraries with thousands of recent owned uploads seek
// idx_resources_owner_created for unowned rows directly without scanning owned
// rows, while contradictory owner constraints return 0 rows cleanly.
func TestNamePrefixShowWithoutOwnerRecentWindowSQLite(t *testing.T) {
	ctx := newNamePrefixSQLiteContext(t)
	db := ctx.db

	owner := &models.Group{Name: "r11-11-sqlite-owner"}
	if err := db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}

	// Seed 200 historical unowned rows (5 years ago) matching prefix "/".
	baseOld := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	unownedBatch := make([]models.Resource, 0, 200)
	for i := 1; i <= 200; i++ {
		unownedBatch = append(unownedBatch, models.Resource{
			Name:               fmt.Sprintf("/unowned/item-%03d.jpg", i),
			ResourceCategoryId: 1,
			CreatedAt:          baseOld.Add(time.Duration(i) * time.Second),
			Hash:               fmt.Sprintf("r11-11-unowned-%d", i),
		})
	}
	if err := db.CreateInBatches(&unownedBatch, 100).Error; err != nil {
		t.Fatalf("seed unowned rows: %v", err)
	}

	// Seed 4,000 newer owned rows (exceeding namePrefixMinRecentWindow=2000).
	baseNew := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ownedBatch := make([]models.Resource, 0, 4000)
	for i := 1; i <= 4000; i++ {
		oid := owner.ID
		ownedBatch = append(ownedBatch, models.Resource{
			Name:               fmt.Sprintf("/owned/item-%04d.jpg", i),
			OwnerId:            &oid,
			ResourceCategoryId: 1,
			CreatedAt:          baseNew.Add(time.Duration(i) * time.Second),
			Hash:               fmt.Sprintf("r11-11-owned-%d", i),
		})
	}
	if err := db.CreateInBatches(&ownedBatch, 200).Error; err != nil {
		t.Fatalf("seed owned rows: %v", err)
	}

	qUnowned := &query_models.ResourceSearchQuery{
		NamePrefix:       "/",
		ShowWithoutOwner: true,
	}

	got, err := ctx.GetResources(0, 50, qUnowned)
	if err != nil {
		t.Fatalf("GetResources(ShowWithoutOwner): %v", err)
	}
	if len(got) != 50 {
		t.Fatalf("GetResources(ShowWithoutOwner) returned %d rows, want 50", len(got))
	}
	if got[0].Name != "/unowned/item-200.jpg" || got[49].Name != "/unowned/item-151.jpg" {
		t.Fatalf("unexpected unowned rows: first=%q last=%q", got[0].Name, got[49].Name)
	}
	for _, r := range got {
		if r.OwnerId != nil {
			t.Fatalf("leaked owned row %d (owner_id=%d)", r.ID, *r.OwnerId)
		}
	}

	// Verify the production SQL pushes `owner_id IS NULL` into recent_window
	// and SQLite seeks COVERING INDEX idx_resources_owner_created (owner_id=?).
	listDB, err := ctx.buildResourceListQuery(0, 50, qUnowned)
	if err != nil {
		t.Fatalf("buildResourceListQuery: %v", err)
	}
	stmt := listDB.Session(&gorm.Session{DryRun: true}).Find(&[]models.Resource{}).Statement
	if stmt.Error != nil {
		t.Fatalf("DryRun: %v", stmt.Error)
	}
	prodSQL := stmt.SQL.String()
	if !strings.Contains(prodSQL, "SELECT id AS rw_id FROM resources WHERE owner_id IS NULL ORDER BY created_at DESC, id DESC LIMIT ?") {
		t.Fatalf("expected recent_window to push owner_id IS NULL, got SQL:\n%s", prodSQL)
	}

	var planRows []struct {
		Detail string
	}
	if err := db.Raw("EXPLAIN QUERY PLAN "+prodSQL, stmt.Vars...).Scan(&planRows).Error; err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
	}
	var planLines []string
	for _, r := range planRows {
		planLines = append(planLines, r.Detail)
	}
	plan := strings.Join(planLines, "\n")
	if !strings.Contains(plan, "COVERING INDEX idx_resources_owner_created (owner_id=?)") {
		t.Fatalf("expected recent_window to seek COVERING INDEX idx_resources_owner_created (owner_id=?), got plan:\n%s", plan)
	}

	// Contradictory filters: OwnerId + ShowWithoutOwner and scoped principal +
	// ShowWithoutOwner both return 0 rows cleanly.
	gotConflict, err := ctx.GetResources(0, 50, &query_models.ResourceSearchQuery{
		NamePrefix:       "/",
		OwnerId:          owner.ID,
		ShowWithoutOwner: true,
	})
	if err != nil {
		t.Fatalf("GetResources(OwnerId+ShowWithoutOwner): %v", err)
	}
	if len(gotConflict) != 0 {
		t.Fatalf("OwnerId+ShowWithoutOwner returned %d rows, want 0", len(gotConflict))
	}

	scoped := ctx.WithPrincipal(&auth.Principal{
		UserID:       55,
		Role:         models.RoleUser,
		ScopeGroupID: &owner.ID,
	})
	gotScoped, err := scoped.GetResources(0, 50, qUnowned)
	if err != nil {
		t.Fatalf("scoped GetResources(ShowWithoutOwner): %v", err)
	}
	if len(gotScoped) != 0 {
		t.Fatalf("scoped ShowWithoutOwner returned %d rows, want 0", len(gotScoped))
	}
}
