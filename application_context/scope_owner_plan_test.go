package application_context

import (
	"strings"
	"sync"
	"testing"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/query_models"

	"gorm.io/gorm"
)

// scopedResourceListSQL builds a scope root with children past the inline
// threshold, gives them rows resources, lists the first page as the confined
// principal, and returns the SQL of the list statement.
func scopedResourceListSQL(t *testing.T, rows int) string {
	t.Helper()
	ctx := createTestContextWithPlugins(t, "")
	root := models.Group{Name: "plan-root"}
	if err := ctx.db.Create(&root).Error; err != nil {
		t.Fatalf("create root: %v", err)
	}
	if err := ctx.db.Exec(`WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM c WHERE i < ?)
		INSERT INTO groups (name, owner_id, meta, created_at, updated_at)
		SELECT 'plan-child-' || i, ?, '{}', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP FROM c`, maxInlinedScopeIDs+200, root.ID).Error; err != nil {
		t.Fatalf("insert children: %v", err)
	}
	if err := ctx.db.Exec(`WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM c WHERE i < ?)
		INSERT INTO resources (name, owner_id, hash, meta, created_at, updated_at)
		SELECT 'plan-res-' || i, ?, 'plan-h-' || i, '{}', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP FROM c`, rows, root.ID).Error; err != nil {
		t.Fatalf("insert resources: %v", err)
	}
	var mu sync.Mutex
	var listSQL string
	if err := ctx.db.Callback().Query().After("gorm:query").Register("test:plan-record", func(db *gorm.DB) {
		if db.Statement.Table == "resources" {
			mu.Lock()
			if listSQL == "" {
				listSQL = db.Statement.SQL.String()
			}
			mu.Unlock()
		}
	}); err != nil {
		t.Fatalf("register recorder: %v", err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove("test:plan-record") })
	s := ctx.WithPrincipal(&auth.Principal{Role: models.RoleUser, ScopeGroupID: &root.ID})
	got, err := s.GetResources(0, 50, &query_models.ResourceSearchQuery{})
	if err != nil {
		t.Fatalf("GetResources: %v", err)
	}
	want := min(rows, 50)
	if len(got) != want {
		t.Fatalf("GetResources returned %d, want %d", len(got), want)
	}
	return listSQL
}

// A JSON-bound allow-list that reaches many rows is filtered, not used to drive
// the page through the owner index (which sorts every visible row); a sparse
// one keeps the owner-index plan (#112).
func TestScopedOwnerSetChoosesItsPlanBySize(t *testing.T) {
	broad := scopedResourceListSQL(t, broadOwnerProbeRows+10)
	if !strings.Contains(broad, "+`resources`.owner_id IN (SELECT value FROM json_each(") {
		t.Fatalf("broad owner set still drives through the owner index: %s", broad)
	}
	sparse := scopedResourceListSQL(t, 5)
	if strings.Contains(sparse, "+`resources`.owner_id") || !strings.Contains(sparse, "`resources`.owner_id IN (SELECT value FROM json_each(") {
		t.Fatalf("sparse owner set lost the owner-index plan: %s", sparse)
	}
}
