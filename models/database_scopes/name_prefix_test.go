package database_scopes

import (
	"slices"
	"strings"
	"testing"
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
