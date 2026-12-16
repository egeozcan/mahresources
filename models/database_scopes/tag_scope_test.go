package database_scopes

import (
	"strings"
	"testing"

	"mahresources/models/query_models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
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
		// tag 1 (older) is used outside; tag 2 (newer) once inside.
		"INSERT INTO tags (id, name, created_at, updated_at) VALUES (1, 'hidden', '2020-01-01', '2020-01-01'), (2, 'visible', '2021-01-01', '2021-01-01')",
		"INSERT INTO resource_tags VALUES (1, 20), (1, 30), (1, 40), (2, 10)",
		"INSERT INTO note_tags VALUES (1, 20), (1, 30), (2, 10)",
		"INSERT INTO group_tags VALUES (1, 3), (1, 3), (2, 2)",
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
		if got := join(names(Visibility{}, sort)); got != "hidden,visible" {
			t.Errorf("%s unconfined: %s", entity, got)
		}
		if got := join(names(Visibility{Confined: true, RootID: 1}, sort)); got != "visible,hidden" {
			t.Errorf("%s confined: %s", entity, got)
		}
		// Deny-all skips the usage ordering, leaving created_at desc.
		if got := join(names(Visibility{Confined: true}, sort)); got != "visible,hidden" {
			t.Errorf("%s deny-all: %s", entity, got)
		}
	}
	// Deny-all must not order by usage even ascending, where the hidden count
	// would otherwise put the least-used tag first.
	if got := join(names(Visibility{Confined: true}, "most_used_resource asc")); got != "visible,hidden" {
		t.Errorf("deny-all asc: %s", got)
	}
}
