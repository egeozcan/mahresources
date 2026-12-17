package database_scopes

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"mahresources/models/query_models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestTagQueryMostUsedInvalidEntityIgnored(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}

	db.Exec("CREATE TABLE tags (id INTEGER PRIMARY KEY, name TEXT, description TEXT, created_at DATETIME, updated_at DATETIME)")
	db.Exec("INSERT INTO tags (id, name, created_at, updated_at) VALUES (1, 'alpha', datetime('now'), datetime('now'))")

	// "most_used_foo" references non-existent table "foo_tags" — should be
	// silently ignored (like other invalid sort columns), not cause a SQL error.
	query := &query_models.TagQuery{SortBy: []string{"most_used_foo"}}
	scope := TagQuery(query, false, Visibility{})

	type tagResult struct {
		ID   uint
		Name string
	}
	var results []tagResult
	err = scope(db).Table("tags").Find(&results).Error
	if err != nil {
		t.Errorf("most_used_ with invalid entity name should be ignored, not cause error: %v", err)
	}

	if len(results) != 1 {
		t.Errorf("expected 1 tag, got %d", len(results))
	}
}

func TestTagQueryMostUsedRespectsDirection(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}

	// Create minimal schema
	db.Exec("CREATE TABLE tags (id INTEGER PRIMARY KEY, name TEXT, description TEXT, created_at DATETIME, updated_at DATETIME)")
	db.Exec("CREATE TABLE resource_tags (tag_id INTEGER, resource_id INTEGER)")

	// Insert tags and usage data: tag1 used 3 times, tag2 used 1 time
	db.Exec("INSERT INTO tags (id, name, created_at, updated_at) VALUES (1, 'popular', datetime('now'), datetime('now'))")
	db.Exec("INSERT INTO tags (id, name, created_at, updated_at) VALUES (2, 'rare', datetime('now'), datetime('now'))")
	db.Exec("INSERT INTO resource_tags (tag_id, resource_id) VALUES (1, 10), (1, 20), (1, 30)")
	db.Exec("INSERT INTO resource_tags (tag_id, resource_id) VALUES (2, 10)")

	// Sort by most_used_resource asc — should return least-used first (rare before popular)
	query := &query_models.TagQuery{SortBy: []string{"most_used_resource asc"}}
	scope := TagQuery(query, false, Visibility{})

	type tagResult struct {
		ID   uint
		Name string
	}
	var results []tagResult
	if err := scope(db).Table("tags").Find(&results).Error; err != nil {
		t.Fatal(err)
	}

	if len(results) < 2 {
		t.Fatalf("expected 2 tags, got %d", len(results))
	}

	// With "asc" direction, the least-used tag ("rare", 1 usage) should come first
	if results[0].Name != "rare" {
		t.Errorf("most_used_resource asc: expected first result 'rare' (1 usage), got %q — direction was ignored", results[0].Name)
	}
}

// A confined caller's most_used_<entity> count reads only the rows it can see;
// a deny-all caller gets no usage ordering at all.
func TestTagQueryMostUsedCountsOnlyVisibleRows(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"CREATE TABLE tags (id INTEGER PRIMARY KEY, name TEXT, description TEXT, created_at DATETIME, updated_at DATETIME)",
		"CREATE TABLE groups (id INTEGER PRIMARY KEY, owner_id INTEGER)",
		"CREATE TABLE resources (id INTEGER PRIMARY KEY, owner_id INTEGER)",
		"CREATE TABLE notes (id INTEGER PRIMARY KEY, owner_id INTEGER)",
		"CREATE TABLE resource_tags (tag_id INTEGER, resource_id INTEGER)",
		"CREATE TABLE note_tags (tag_id INTEGER, note_id INTEGER)",
		"CREATE TABLE group_tags (tag_id INTEGER, group_id INTEGER)",
		// group 1 is the root, 2 its child, 3 is outside.
		"INSERT INTO groups (id, owner_id) VALUES (1, NULL), (2, 1), (3, NULL)",
		"INSERT INTO resources (id, owner_id) VALUES (10, 2), (20, 3), (30, 3), (40, 3)",
		"INSERT INTO notes (id, owner_id) VALUES (10, 1), (20, 3), (30, 3)",
		// Creation order (newest first) is: newer, older, zero. Inside the
		// subtree "older" is used 3 times, "newer" once and "zero" never, so
		// the confined usage order (older, newer, zero) differs from
		// created_at desc (newer, older, zero) and from its reverse. Outside
		// usage ("newer" 4 times, "zero" 2) would flip the order if counted.
		"INSERT INTO tags (id, name, created_at, updated_at) VALUES (1, 'older', '2020-01-01', '2020-01-01'), (2, 'newer', '2021-01-01', '2021-01-01'), (3, 'zero', '2019-01-01', '2019-01-01')",
		"INSERT INTO resources (id, owner_id) VALUES (11, 2), (12, 1), (13, 2), (14, 3), (15, 3), (16, 3), (17, 3)",
		"INSERT INTO resource_tags VALUES (1, 10), (1, 11), (1, 12), (2, 13), (2, 14), (2, 15), (2, 16), (2, 17), (3, 14), (3, 15)",
		"INSERT INTO notes (id, owner_id) VALUES (11, 1), (12, 2), (13, 2), (14, 3), (15, 3), (16, 3), (17, 3)",
		"INSERT INTO note_tags VALUES (1, 10), (1, 11), (1, 12), (2, 13), (2, 14), (2, 15), (2, 16), (2, 17), (3, 14), (3, 15)",
		"INSERT INTO groups (id, owner_id) VALUES (4, 2), (5, 3), (6, 3), (7, 3), (8, 3)",
		"INSERT INTO group_tags VALUES (1, 1), (1, 2), (1, 4), (2, 2), (2, 5), (2, 6), (2, 7), (2, 8), (3, 5), (3, 6)",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	names := func(vis Visibility, sort string) []string {
		var out []string
		var rows []struct{ Name string }
		q := &query_models.TagQuery{SortBy: []string{sort}}
		if err := TagQuery(q, false, vis)(db).Table("tags").Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			out = append(out, r.Name)
		}
		return out
	}
	join := func(s []string) string { return strings.Join(s, ",") }

	for _, entity := range []string{"resource", "note", "group"} {
		sort := "most_used_" + entity
		if got := join(names(Visibility{}, sort)); got != "newer,older,zero" {
			t.Errorf("%s unconfined desc: %s", entity, got)
		}
		if got := join(names(Visibility{}, sort+" asc")); got != "zero,older,newer" {
			t.Errorf("%s unconfined asc: %s", entity, got)
		}
		confined := Visibility{Confined: true, RootID: 1}
		if got := join(names(confined, sort)); got != "older,newer,zero" {
			t.Errorf("%s confined desc: %s", entity, got)
		}
		if got := join(names(confined, sort+" asc")); got != "zero,newer,older" {
			t.Errorf("%s confined asc: %s", entity, got)
		}
		// Deny-all skips the usage ordering, leaving created_at desc in both
		// directions (not an all-zero count, and not the unconfined counts).
		for _, s := range []string{sort, sort + " asc"} {
			if got := join(names(Visibility{Confined: true}, s)); got != "newer,older,zero" {
				t.Errorf("%s deny-all %q: %s", entity, s, got)
			}
		}
	}
}

// The confined usage count must start at the junction's tag_id index and test
// each of that tag's rows, not drive from the visible rows and probe the
// junction once per candidate tag (one million resources, 1,000 tags took
// about 67 s that way on SQLite).
func TestTagQueryMostUsedConfinedAccessPath(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	const resources, tags, junctions = 200000, 1000, 10000
	stmts := []string{
		"CREATE TABLE tags (id INTEGER PRIMARY KEY, name TEXT, description TEXT, created_at DATETIME, updated_at DATETIME)",
		"CREATE TABLE groups (id INTEGER PRIMARY KEY, owner_id INTEGER)",
		"CREATE INDEX idx_groups_owner ON groups(owner_id)",
		"CREATE TABLE resources (id INTEGER PRIMARY KEY, owner_id INTEGER)",
		"CREATE INDEX idx_resources_owner ON resources(owner_id)",
		"CREATE TABLE notes (id INTEGER PRIMARY KEY, owner_id INTEGER)",
		"CREATE INDEX idx_notes_owner ON notes(owner_id)",
		// The production indexes: composite key, (resource_id, tag_id) and tag_id.
		"CREATE TABLE resource_tags (tag_id INTEGER, resource_id INTEGER, PRIMARY KEY (tag_id, resource_id))",
		"CREATE INDEX idx_resource_tags_resource_tag ON resource_tags(resource_id, tag_id)",
		"CREATE INDEX idx__resource_tags__tag_id ON resource_tags(tag_id)",
		"CREATE TABLE note_tags (tag_id INTEGER, note_id INTEGER, PRIMARY KEY (tag_id, note_id))",
		"CREATE INDEX idx_note_tags_note_tag ON note_tags(note_id, tag_id)",
		"CREATE INDEX idx__note_tags__tag_id ON note_tags(tag_id)",
		"CREATE TABLE group_tags (tag_id INTEGER, group_id INTEGER, PRIMARY KEY (tag_id, group_id))",
		"CREATE INDEX idx_group_tags_group_tag ON group_tags(group_id, tag_id)",
		"CREATE INDEX idx__group_tags__tag_id ON group_tags(tag_id)",
		"INSERT INTO groups (id, owner_id) VALUES (1, NULL), (2, 1), (3, NULL)",
		// Every resource and note sits inside the subtree, the worst case for
		// a plan that drives from the visible rows.
		fmt.Sprintf("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < %d) INSERT INTO resources SELECT i, 2 FROM n", resources),
		fmt.Sprintf("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < %d) INSERT INTO notes SELECT i, 2 FROM n", resources),
		fmt.Sprintf("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < %d) INSERT INTO tags SELECT i, 't'||i, '', '2020-01-01', '2020-01-01' FROM n", tags),
		fmt.Sprintf("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < %d) INSERT INTO resource_tags SELECT 1 + (i %% %d), i FROM n", junctions, tags),
		fmt.Sprintf("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < %d) INSERT INTO note_tags SELECT 1 + (i %% %d), i FROM n", junctions, tags),
		fmt.Sprintf("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < %d) INSERT INTO groups SELECT i + 3, 2 FROM n", junctions),
		fmt.Sprintf("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < %d) INSERT INTO group_tags SELECT 1 + (i %% %d), i + 3 FROM n", junctions, tags),
		"ANALYZE",
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	vis := Visibility{Confined: true, RootID: 1}

	run := func(sql string) time.Duration {
		start := time.Now()
		var n int
		rows, err := db.Raw(sql).Rows()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			n++
		}
		rows.Close()
		return time.Since(start)
	}

	for _, entity := range []string{"resource", "note", "group"} {
		current := TagQuery(&query_models.TagQuery{SortBy: []string{"most_used_" + entity}}, false, vis)(db.Session(&gorm.Session{DryRun: true})).Table("tags").Find(&[]struct{ ID uint }{}).Statement.SQL.String()
		var plan []struct{ Detail string }
		if err := db.Raw("EXPLAIN QUERY PLAN " + current).Scan(&plan).Error; err != nil {
			t.Fatal(err)
		}
		var details []string
		for _, p := range plan {
			details = append(details, p.Detail)
		}
		joined := strings.Join(details, "\n")
		if !strings.Contains(joined, "SEARCH jt USING") || !strings.Contains(joined, "(tag_id=?)") {
			t.Errorf("%s: count subquery must search the junction by tag_id:\n%s", entity, joined)
		}
		for _, d := range details {
			if strings.Contains(d, "jt USING") && (strings.Contains(d, "(resource_id=") || strings.Contains(d, "(note_id=") || strings.Contains(d, "(group_id=")) && !strings.Contains(d, "tag_id=?") {
				t.Errorf("%s: junction probed by entity id first: %s", entity, d)
			}
		}

		t.Logf("%s: confined most_used ordering took %v", entity, run(current))
	}
}

type postgresNamedDialector struct{ gorm.Dialector }

func (postgresNamedDialector) Name() string { return "postgres" }

// On Postgres a confined usage order is one fenced, grouped count joined to
// the tag list, restricted to the candidate tags by their own filters, not a
// scalar count per tag (which rebuilt the subtree's hash per tag: 4.1 s for 50
// tags over a 250,001-group subtree, against 0.17 s). SQLite keeps the scalar.
func TestTagQueryMostUsedConfinedPostgresIsOneGroupedCount(t *testing.T) {
	base, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pg, err := gorm.Open(postgresNamedDialector{base.Dialector}, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	query := &query_models.TagQuery{Name: "probe", SortBy: []string{"most_used_resource", "most_used_group asc"}}
	vis := Visibility{Confined: true, RootID: 7}
	sqlFor := func(db *gorm.DB) string {
		type tagRow struct{ ID uint }
		stmt := TagQuery(query, false, vis)(db.Session(&gorm.Session{DryRun: true}).Table("tags")).Find(&[]tagRow{}).Statement
		return db.Dialector.Explain(stmt.SQL.String(), stmt.Vars...)
	}
	got := sqlFor(pg)
	for _, want := range []string{
		"LEFT JOIN (WITH usage_rows AS MATERIALIZED (SELECT jt.tag_id, (SELECT v.owner_id FROM resources v WHERE v.id = jt.resource_id) AS owner_id FROM resource_tags jt WHERE jt.tag_id = ANY(ARRAY(SELECT tags.id FROM",
		"LEFT JOIN (WITH usage_rows AS MATERIALIZED (SELECT jt.tag_id, jt.group_id AS owner_id FROM group_tags jt",
		"COALESCE(usage_resource.c, 0) desc", "COALESCE(usage_group.c, 0) asc",
		"tags.name ILIKE",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Postgres SQL lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "jt.tag_id = tags.id") {
		t.Errorf("Postgres SQL still counts per tag:\n%s", got)
	}
	if lite := sqlFor(base); !strings.Contains(lite, "(SELECT count(*) FROM resource_tags jt WHERE (jt.tag_id = tags.id") || strings.Contains(lite, "MATERIALIZED") {
		t.Errorf("SQLite SQL should keep the scalar count:\n%s", lite)
	}
}
