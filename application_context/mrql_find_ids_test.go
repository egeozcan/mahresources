package application_context

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/mrql"
)

func TestMRQLCategoryNameIsResolvedBeforeTheQuery(t *testing.T) {
	ctx, db := setupMRQLRenderDataTest(t)
	kind := models.ResourceCategory{Name: "Tiny Kind"}
	if err := db.Create(&kind).Error; err != nil {
		t.Fatal(err)
	}
	explain := func(reqCtx context.Context, query string) string {
		t.Helper()
		parsed, err := mrql.Parse(query)
		if err == nil {
			err = mrql.Validate(parsed)
		}
		if err != nil {
			t.Fatal(err)
		}
		result, err := ctx.ExplainMRQL(reqCtx, parsed)
		if err != nil {
			t.Fatal(err)
		}
		return result.Statements[0].SQL
	}
	want := fmt.Sprintf("resource_category_id IN (%d)", kind.ID)
	if sql := explain(context.Background(), `type = resource AND category = "tiny kind"`); !strings.Contains(sql, want) || strings.Contains(sql, "resource_categories") {
		t.Errorf("want %s in %s", want, sql)
	}
	// The lookup runs under the request; when it cannot, the query looks up the
	// name itself.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if sql := explain(canceled, `type = resource AND category = "tiny kind"`); !strings.Contains(sql, "resource_categories") {
		t.Errorf("the lookup ran under another context: %s", sql)
	}
}

func TestMRQLIDFinder(t *testing.T) {
	ctx, db := setupMRQLRenderDataTest(t)
	if err := db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i <= ?)
		INSERT INTO categories (id, name) SELECT 1000 + i, 'kind ' || i FROM n`, maxFoundIDs).Error; err != nil {
		t.Fatal(err)
	}
	find := ctx.mrqlIDFinder()
	const byName, below = "SELECT id FROM categories WHERE name = ?", "SELECT id FROM categories WHERE id > 1000 AND id <= ?"
	if ids, ok := find(context.Background(), byName, "kind 2"); !ok || len(ids) != 1 || ids[0] != 1002 {
		t.Errorf("one row: %v, %v", ids, ok)
	}
	if ids, ok := find(context.Background(), byName, "none"); !ok || len(ids) != 0 {
		t.Errorf("no row is an answer: %v, %v", ids, ok)
	}
	if ids, ok := find(context.Background(), below, 1000+maxFoundIDs); !ok || len(ids) != maxFoundIDs {
		t.Errorf("a full list: %d, %v", len(ids), ok)
	}
	if ids, ok := find(context.Background(), below, 1000+maxFoundIDs+1); ok {
		t.Errorf("a list too long was returned: %d", len(ids))
	}
	if _, ok := find(context.Background(), "SELECT id FROM no_such_table"); ok {
		t.Error("an error was returned as a list")
	}
	// One set of options answers a repeated question from memory.
	if err := db.Exec("DELETE FROM categories").Error; err != nil {
		t.Fatal(err)
	}
	if ids, ok := find(context.Background(), byName, "kind 2"); !ok || len(ids) != 1 {
		t.Errorf("the second answer: %v, %v", ids, ok)
	}
}
