package application_context

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"testing"
	"time"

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
