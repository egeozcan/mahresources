package database_scopes

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"mahresources/models"
	"mahresources/models/query_models"

	"gorm.io/gorm"
)

func TestPrefixRangeBounds(t *testing.T) {
	cases := []struct {
		name      string
		prefix    string
		wantUpper string
		wantHas   bool
	}{
		{"unix path", "/foo/bar/", "/foo/bar0", true},
		{"windows path", `C:\Users\`, `C:\Users]`, true},
		{"like wildcards", "/foo/100%_a/", "/foo/100%_a0", true},
		{"unicode", "/Übung/日本語/", "/Übung/日本語0", true},
		{"before surrogate range", "/a\uD7FF", "/a\uE000", true},
		{"trailing max rune", "/foo/\U0010FFFF", "/foo0", true},
		{"all max runes", "\U0010FFFF\U0010FFFF", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lower, upper, hasUpper := PrefixRangeBounds(tc.prefix)
			if lower != tc.prefix {
				t.Fatalf("lower = %q, want %q", lower, tc.prefix)
			}
			if hasUpper != tc.wantHas {
				t.Fatalf("hasUpper = %v, want %v", hasUpper, tc.wantHas)
			}
			if upper != tc.wantUpper {
				t.Fatalf("upper = %q, want %q", upper, tc.wantUpper)
			}
			if hasUpper && !utf8.ValidString(upper) {
				t.Fatalf("upper %q is not valid UTF-8", upper)
			}
			if hasUpper && !(lower < upper) {
				t.Fatalf("expected lower %q < upper %q", lower, upper)
			}
		})
	}
}

func TestResourceScope_NamePrefix_MatchesExactPrefixAndUsesIndex(t *testing.T) {
	db := newResourceTestDB(t)
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("ensure resource list indexes: %v", err)
	}

	names := []string{
		"/foo/bar/fizz/buzz/1.jpg",
		"/foo/bar/other/2.jpg",
		"/foo/bar/",
		"/foo/bar",
		"/foo/bar0/3.jpg",
		"/foo/bar2/4.jpg",
		"/foo/baz/5.jpg",
		"/FOO/bar/6.jpg",
		"foo/bar/7.jpg",
		"/foo/100%_done/a.jpg",
		"/foo/1000Xdone/b.jpg",
		"/Übung/Kapitel/c.jpg",
	}
	for _, name := range names {
		seedResource(t, db, name, "image/jpeg")
	}

	queryNames := func(prefix string) []string {
		t.Helper()
		var got []models.Resource
		err := db.Model(&models.Resource{}).
			Scopes(ResourceQuery(&query_models.ResourceSearchQuery{
				NamePrefix: prefix,
			}, false, db, Visibility{})).
			Find(&got).Error
		if err != nil {
			t.Fatalf("query prefix %q failed: %v", prefix, err)
		}
		out := make([]string, len(got))
		for i, r := range got {
			out[i] = r.Name
		}
		slices.Sort(out)
		return out
	}

	if got := queryNames("/foo/bar/"); !slices.Equal(got, []string{
		"/foo/bar/",
		"/foo/bar/fizz/buzz/1.jpg",
		"/foo/bar/other/2.jpg",
	}) {
		t.Fatalf("NamePrefix=/foo/bar/ returned %v", got)
	}

	// LIKE wildcards (% and _) must match literally.
	if got := queryNames("/foo/100%_done/"); !slices.Equal(got, []string{"/foo/100%_done/a.jpg"}) {
		t.Fatalf("NamePrefix with wildcards returned %v", got)
	}

	// Non-ASCII prefixes work cleanly.
	if got := queryNames("/Übung/"); !slices.Equal(got, []string{"/Übung/Kapitel/c.jpg"}) {
		t.Fatalf("NamePrefix with Unicode returned %v", got)
	}

	// Unmatchable terms (NUL / invalid UTF-8) return empty without error.
	if got := queryNames("/foo/\x00bar/"); len(got) != 0 {
		t.Fatalf("NUL prefix returned %v, want empty", got)
	}
	if got := queryNames("/foo/\xff/"); len(got) != 0 {
		t.Fatalf("invalid UTF-8 prefix returned %v, want empty", got)
	}

	// Verify SQLite uses idx_resources_name for both list and count queries.
	explain := func(sql string, args ...any) string {
		t.Helper()
		rows, err := db.Raw("EXPLAIN QUERY PLAN "+sql, args...).Rows()
		if err != nil {
			t.Fatalf("explain failed: %v", err)
		}
		defer rows.Close()
		var plan strings.Builder
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatalf("scan plan: %v", err)
			}
			plan.WriteString(detail + "\n")
		}
		return plan.String()
	}

	listStmt := db.Session(&gorm.Session{DryRun: true}).Model(&models.Resource{}).
		Scopes(ResourceQuery(&query_models.ResourceSearchQuery{NamePrefix: "/foo/bar/"}, false, db, Visibility{})).
		Limit(50).Find(&[]models.Resource{}).Statement
	listPlan := explain(listStmt.SQL.String(), listStmt.Vars...)
	if !strings.Contains(listPlan, "idx_resources_name") || strings.Contains(listPlan, "SCAN resources") {
		t.Fatalf("NamePrefix list query did not use idx_resources_name:\n%s", listPlan)
	}

	var count int64
	countStmt := db.Session(&gorm.Session{DryRun: true}).Model(&models.Resource{}).
		Scopes(ResourceQuery(&query_models.ResourceSearchQuery{NamePrefix: "/foo/bar/"}, true, db, Visibility{})).
		Count(&count).Statement
	countPlan := explain(countStmt.SQL.String(), countStmt.Vars...)
	if !strings.Contains(countPlan, "idx_resources_name") || strings.Contains(countPlan, "SCAN resources") {
		t.Fatalf("NamePrefix count query did not use idx_resources_name:\n%s", countPlan)
	}
}

func TestResourceScope_NamePrefix_CollateNocaseColumnExactCaseAndIndex(t *testing.T) {
	db := newResourceTestDB(t)
	// Recreate resources table with name TEXT COLLATE NOCASE and an inherited NOCASE index.
	for _, stmt := range []string{
		"DROP TABLE resources",
		"CREATE TABLE resources (id integer primary key autoincrement, created_at datetime, updated_at datetime, name text COLLATE NOCASE, owner_id integer, resource_category_id integer not null default 1)",
		"CREATE INDEX idx_resources_name ON resources(name)",
		"CREATE INDEX idx_resources_created_at ON resources(created_at)",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup %q: %v", stmt, err)
		}
	}
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	for _, name := range []string{
		"/foo/bar/exact.jpg",
		"/FOO/bar/upper.jpg",
		"/foo/BAR/mixed.jpg",
		"/foo/bar0/after.jpg",
	} {
		if err := db.Exec("INSERT INTO resources (name, created_at, updated_at, resource_category_id) VALUES (?, datetime('now'), datetime('now'), 1)", name).Error; err != nil {
			t.Fatalf("seed %q: %v", name, err)
		}
	}

	var got []models.Resource
	if err := db.Model(&models.Resource{}).
		Scopes(ResourceQuery(&query_models.ResourceSearchQuery{NamePrefix: "/foo/bar/"}, false, db, Visibility{})).
		Find(&got).Error; err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if len(got) != 1 || got[0].Name != "/foo/bar/exact.jpg" {
		names := make([]string, len(got))
		for i, r := range got {
			names[i] = r.Name
		}
		t.Fatalf("expected exact-case match [/foo/bar/exact.jpg] on COLLATE NOCASE column, got %v", names)
	}

	listStmt := db.Session(&gorm.Session{DryRun: true}).Model(&models.Resource{}).
		Scopes(ResourceQuery(&query_models.ResourceSearchQuery{NamePrefix: "/foo/bar/"}, false, db, Visibility{})).
		Limit(50).Find(&[]models.Resource{}).Statement
	rows, err := db.Raw("EXPLAIN QUERY PLAN "+listStmt.SQL.String(), listStmt.Vars...).Rows()
	if err != nil {
		t.Fatalf("explain failed: %v", err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		plan.WriteString(detail + "\n")
	}
	if !strings.Contains(plan.String(), "idx_resources_name") || strings.Contains(plan.String(), "SCAN resources") {
		t.Fatalf("COLLATE NOCASE column query did not seek idx_resources_name:\n%s", plan.String())
	}
}

func TestResourceScope_DefaultSortTiebreakerAndOwnerIndexSQLite(t *testing.T) {
	db := newResourceTestDB(t)
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	// Owner-filtered default sort (created_at desc, id desc) must still read
	// idx_resources_owner_created in order without a TEMP B-TREE on SQLite.
	ownerStmt := db.Session(&gorm.Session{DryRun: true}).Model(&models.Resource{}).
		Scopes(ResourceQuery(&query_models.ResourceSearchQuery{OwnerId: 7}, false, db, Visibility{})).
		Limit(50).Find(&[]models.Resource{}).Statement
	rows, err := db.Raw("EXPLAIN QUERY PLAN "+ownerStmt.SQL.String(), ownerStmt.Vars...).Rows()
	if err != nil {
		t.Fatalf("explain owner query: %v", err)
	}
	var ownerPlan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		ownerPlan.WriteString(detail + "\n")
	}
	_ = rows.Close()
	if !strings.Contains(ownerPlan.String(), "idx_resources_owner_created") || strings.Contains(ownerPlan.String(), "TEMP B-TREE") {
		t.Fatalf("owner-filtered query with id desc tiebreaker did not read idx_resources_owner_created in order:\n%s", ownerPlan.String())
	}

	// Seed 200 resources across 3 identical timestamps and verify 4 pages of 50
	// return all 200 distinct IDs with zero duplicates and zero omissions.
	stamps := []time.Time{
		time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 3, 12, 0, 0, 0, time.UTC),
	}
	expectedIDs := make(map[uint]bool, 200)
	for i := 0; i < 200; i++ {
		r := models.Resource{
			Name:      fmt.Sprintf("/tied/item-%03d.jpg", i),
			CreatedAt: stamps[i%len(stamps)],
		}
		if err := db.Create(&r).Error; err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
		expectedIDs[r.ID] = true
	}

	seen := make(map[uint]bool, 200)
	for page := 0; page < 4; page++ {
		var got []models.Resource
		if err := db.Model(&models.Resource{}).
			Scopes(ResourceQuery(&query_models.ResourceSearchQuery{NamePrefix: "/tied/"}, false, db, Visibility{})).
			Offset(page * 50).Limit(50).Find(&got).Error; err != nil {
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
		}
	}
	if len(seen) != len(expectedIDs) {
		t.Fatalf("paged %d distinct IDs, want %d", len(seen), len(expectedIDs))
	}
}

// R7-2: query.Ids values exceeding math.MaxInt64 cannot match any SQLite
// INTEGER or PostgreSQL bigint primary key. At 501+ IDs, passing them through
// SQLite's CAST(value AS INTEGER) previously saturated math.MaxInt64+1 to
// math.MaxInt64 and returned the wrong resource (and errored on PostgreSQL
// ::bigint). Filtering out IDs > math.MaxInt64 (emitting 1 = 0 if none remain)
// keeps both inline (<= 500) and JSON (> 500) paths exact.
func TestResourceScope_IdsOverflowMaxInt64(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("uint cannot exceed math.MaxInt64 on 32-bit platforms")
	}

	db := newResourceTestDB(t)
	maxInt64 := uint(math.MaxInt64)
	overflowID := maxInt64 + 1 // 9223372036854775808

	if err := db.Exec(
		"INSERT INTO resources (id, name, created_at, updated_at, resource_category_id) VALUES (?, ?, datetime('now'), datetime('now'), 1)",
		int64(math.MaxInt64), "/max-int64.jpg",
	).Error; err != nil {
		t.Fatalf("insert maxInt64 resource: %v", err)
	}

	queryIDs := func(ids []uint) []uint {
		t.Helper()
		var got []models.Resource
		if err := db.Model(&models.Resource{}).
			Scopes(ResourceQuery(&query_models.ResourceSearchQuery{Ids: ids}, false, db, Visibility{})).
			Find(&got).Error; err != nil {
			t.Fatalf("query with %d IDs failed: %v", len(ids), err)
		}
		out := make([]uint, len(got))
		for i, r := range got {
			out[i] = r.ID
		}
		return out
	}

	buildPadded := func(total int, target uint) []uint {
		ids := make([]uint, total)
		ids[0] = target
		for i := 1; i < total; i++ {
			ids[i] = uint(1_000_000 + i)
		}
		return ids
	}

	// Only overflow IDs -> 0 rows (both single and >500).
	if got := queryIDs([]uint{overflowID}); len(got) != 0 {
		t.Fatalf("single overflow ID returned %v, want empty", got)
	}
	allOverflow := make([]uint, maxInlineResourceIDs+1)
	for i := range allOverflow {
		allOverflow[i] = overflowID + uint(i)
	}
	if got := queryIDs(allOverflow); len(got) != 0 {
		t.Fatalf("501 all-overflow IDs returned %v, want empty", got)
	}

	// Overflow ID mixed with nonexistent valid IDs at 500, 501, and 502 (hits
	// inline <= 500 and JSON > 500 paths) must NEVER saturate to math.MaxInt64.
	for _, n := range []int{maxInlineResourceIDs, maxInlineResourceIDs + 1, maxInlineResourceIDs + 2} {
		if got := queryIDs(buildPadded(n, overflowID)); len(got) != 0 {
			t.Fatalf("%d IDs containing math.MaxInt64+1 returned %v (saturated to maxInt64!), want empty", n, got)
		}
	}

	// Exact math.MaxInt64 IS matched at both 500 (inline) and 501 (JSON) IDs.
	for _, n := range []int{maxInlineResourceIDs, maxInlineResourceIDs + 1} {
		got := queryIDs(buildPadded(n, maxInt64))
		if !slices.Equal(got, []uint{maxInt64}) {
			t.Fatalf("%d IDs containing exact math.MaxInt64 returned %v, want [%d]", n, got, maxInt64)
		}
	}
}

// R9-10: PrepareResourceIDFilter deduplicates, filters out >math.MaxInt64 IDs,
// and pre-serializes JSON once, and WithCTE lets multi-branch callers reference
// a shared CTE without duplicating the JSON bind parameter.
func TestPrepareResourceIDFilter_AndCTE(t *testing.T) {
	if p := PrepareResourceIDFilter(nil); p.Active() || p.Empty() || p.UseJSON() {
		t.Fatalf("nil IDs prepared = %+v, want inactive", p)
	}

	if strconv.IntSize >= 64 {
		overflow := uint(math.MaxInt64) + 1
		p := PrepareResourceIDFilter([]uint{overflow, overflow + 5})
		if !p.Active() || !p.Empty() || p.UseJSON() {
			t.Fatalf("all-overflow prepared = %+v, want active+empty", p)
		}
	}

	inline := PrepareResourceIDFilter([]uint{10, 20, 10, 30})
	if !inline.Active() || inline.Empty() || inline.UseJSON() {
		t.Fatalf("small IDs prepared = %+v, want active inline", inline)
	}
	if !slices.Equal(inline.ValidIDs(), []int64{10, 20, 30}) {
		t.Fatalf("inline ValidIDs = %v, want [10 20 30]", inline.ValidIDs())
	}

	large := make([]uint, 5000)
	for i := range large {
		large[i] = uint(i + 1)
	}
	// Append duplicates to confirm deduplication happens once inside PrepareResourceIDFilter.
	large = append(large, 1, 2, 3)

	prepared := PrepareResourceIDFilter(large)
	if !prepared.Active() || prepared.Empty() || !prepared.UseJSON() {
		t.Fatalf("5000 IDs prepared = %+v, want active+useJSON", prepared)
	}
	if len(prepared.ValidIDs()) != 5000 {
		t.Fatalf("len(ValidIDs) = %d, want 5000", len(prepared.ValidIDs()))
	}
	if !strings.HasPrefix(prepared.EncodedJSON(), "[1,2,3,") || !strings.HasSuffix(prepared.EncodedJSON(), ",5000]") {
		t.Fatalf("unexpected EncodedJSON prefix/suffix: %q..%q", prepared.EncodedJSON()[:16], prepared.EncodedJSON()[len(prepared.EncodedJSON())-16:])
	}

	db := newResourceTestDB(t)
	// WithCTE("requested_ids") emits a CTE reference with zero JSON vars bound.
	stmtCTE := db.Session(&gorm.Session{DryRun: true}).Model(&models.Resource{}).
		Scopes(ResourceQueryWithIDFilter(
			&query_models.ResourceSearchQuery{Ids: large},
			true, db, Visibility{}, prepared.WithCTE("requested_ids"),
		)).Find(&[]models.Resource{}).Statement
	if !strings.Contains(stmtCTE.SQL.String(), "resources.id IN (SELECT id FROM requested_ids)") {
		t.Fatalf("expected requested_ids CTE reference, got SQL: %s", stmtCTE.SQL.String())
	}
	if len(stmtCTE.Vars) != 0 {
		t.Fatalf("expected 0 bound vars when using CTE reference, got %d", len(stmtCTE.Vars))
	}

	// Unsafe CTE names are rejected and fall back safely to inline json_each(?).
	stmtBadCTE := db.Session(&gorm.Session{DryRun: true}).Model(&models.Resource{}).
		Scopes(ResourceQueryWithIDFilter(
			&query_models.ResourceSearchQuery{Ids: large},
			true, db, Visibility{}, prepared.WithCTE("requested_ids; DROP TABLE resources"),
		)).Find(&[]models.Resource{}).Statement
	if !strings.Contains(stmtBadCTE.SQL.String(), "json_each(?)") {
		t.Fatalf("unsafe CTE name should fall back to json_each(?), got SQL: %s", stmtBadCTE.SQL.String())
	}
}

func BenchmarkPrepareResourceIDFilter5000(b *testing.B) {
	ids := make([]uint, 5000)
	for i := range ids {
		ids[i] = uint(i + 1)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p := PrepareResourceIDFilter(ids)
		if !p.UseJSON() {
			b.Fatal("expected UseJSON")
		}
	}
}
