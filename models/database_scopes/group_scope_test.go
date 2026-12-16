package database_scopes

import (
	"strings"
	"testing"

	"mahresources/models/query_models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// A confined caller sorts its scope root as ownerless whatever whitespace
// separates owner_id from its direction: SortColumnMatcher accepts a tab, so
// the rewrite must see the bare column then too (#158).
func TestGroupQueryOwnerSortHidesTheRootParentForAnySeparator(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, sort := range []string{"owner_id", "owner_id desc", "owner_id\tdesc"} {
		q := &query_models.GroupQuery{SortBy: []string{sort}}
		stmt := db.Table("groups").Scopes(GroupQuery(q, false, db, Visibility{Confined: true, RootID: 7})).Find(&[]map[string]any{}).Statement
		sql := stmt.SQL.String()
		if !strings.Contains(sql, "CASE WHEN groups.id = 7 THEN NULL ELSE groups.owner_id END") {
			t.Errorf("sort %q: ORDER BY does not hide the root's parent: %s", sort, sql)
		}
		if strings.Contains(sql, "groups.owner_id\t") || strings.Contains(sql, "BY groups.owner_id") {
			t.Errorf("sort %q: ORDER BY uses the stored owner_id: %s", sort, sql)
		}
	}
}
