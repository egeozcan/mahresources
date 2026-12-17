package application_context

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/sqlitestats"
	"mahresources/mrql"
)

func setupMRQLRenderDataTest(t *testing.T) (*MahresourcesContext, *gorm.DB) {
	t.Helper()
	dsn := testSQLiteMemoryDSN("mrql_render_data")
	db, err := gorm.Open(&sqlite.Dialector{DriverName: sqlitestats.TestDriverName, DSN: dsn}, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Category{}, &models.ResourceCategory{}, &models.NoteType{}, &models.TemplateRevision{}, &models.Group{}, &models.Resource{}, &models.Note{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	ctx := NewMahresourcesContext(nil, db, sqlx.NewDb(sqlDB, "sqlite3"), &MahresourcesConfig{DbType: constants.DbTypeSqlite})
	return ctx, db
}

func TestLoadMRQLRenderDataBatchesScopesAndCaches(t *testing.T) {
	ctx, db := setupMRQLRenderDataTest(t)
	projectCategory := &models.Category{Name: "PM Project"}
	epicCategory := &models.Category{Name: "PM Epic"}
	if err := db.Create(projectCategory).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(epicCategory).Error; err != nil {
		t.Fatal(err)
	}
	root := &models.Group{Name: "root", CategoryId: &projectCategory.ID}
	if err := db.Create(root).Error; err != nil {
		t.Fatal(err)
	}
	rootID := root.ID
	child := &models.Group{Name: "child", OwnerId: &rootID, CategoryId: &epicCategory.ID}
	if err := db.Create(child).Error; err != nil {
		t.Fatal(err)
	}
	noteType := &models.NoteType{Name: "typed", CustomMRQLResult: "card"}
	if err := db.Create(noteType).Error; err != nil {
		t.Fatal(err)
	}

	var queries atomic.Int64
	callbackName := "test:count_mrql_render_queries"
	if err := db.Callback().Query().Before("gorm:query").Register(callbackName, func(*gorm.DB) { queries.Add(1) }); err != nil {
		t.Fatal(err)
	}
	defer db.Callback().Query().Remove(callbackName)

	reqCtx := WithMRQLRenderDataCache(context.Background())
	data, err := ctx.LoadMRQLRenderData(reqCtx, nil, []uint{noteType.ID, noteType.ID}, nil, []uint{child.ID, child.ID})
	if err != nil {
		t.Fatal(err)
	}
	if data.NoteTypes[noteType.ID] == nil || data.NoteTypes[noteType.ID].CustomMRQLResult != "card" {
		t.Fatalf("note type not loaded: %#v", data.NoteTypes)
	}
	if len(data.NoteTypes[noteType.ID].Notes) != 0 {
		t.Fatal("batch carrier unexpectedly preloaded associations")
	}
	scope := data.Scopes[child.ID]
	if scope.ParentGroupID != root.ID || scope.RootGroupID != root.ID {
		t.Fatalf("scope = %#v, want parent/root %d", scope, root.ID)
	}
	if scope.ScopeGroupName != "child" || scope.ScopeCategoryName != "PM Epic" ||
		scope.ParentGroupName != "root" || scope.ParentCategoryName != "PM Project" {
		t.Fatalf("presentation scope = %#v", scope)
	}
	firstCount := queries.Load()
	if firstCount > 2 {
		t.Fatalf("first load used %d queries, want at most note type + ancestry", firstCount)
	}
	if _, err := ctx.LoadMRQLRenderData(reqCtx, nil, []uint{noteType.ID}, nil, []uint{child.ID}); err != nil {
		t.Fatal(err)
	}
	if queries.Load() != firstCount {
		t.Fatalf("cache hit issued queries: before=%d after=%d", firstCount, queries.Load())
	}
}

// #122: the ancestry walk behind ctx.presentation.{parent,root} stops at a
// group-limited principal's scope root, so it hands no name, category or id of
// a group above it to a plugin shortcode.
func runMRQLRenderScopesStopAtTheScopeRoot(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	db := ctx.db
	secret := &models.Category{Name: "Secret Category"}
	if err := db.Create(secret).Error; err != nil {
		t.Fatal(err)
	}
	top := &models.Group{Name: "Confidential clients", CategoryId: &secret.ID}
	if err := db.Create(top).Error; err != nil {
		t.Fatal(err)
	}
	parent := &models.Group{Name: "Client: Acme Corp", OwnerId: &top.ID, CategoryId: &secret.ID}
	if err := db.Create(parent).Error; err != nil {
		t.Fatal(err)
	}
	scopeRoot := &models.Group{Name: "Project X", OwnerId: &parent.ID}
	if err := db.Create(scopeRoot).Error; err != nil {
		t.Fatal(err)
	}
	child := &models.Group{Name: "Sub", OwnerId: &scopeRoot.ID}
	if err := db.Create(child).Error; err != nil {
		t.Fatal(err)
	}
	// A chain deeper than the unscoped walk's 50-hop bound still belongs to
	// the subtree.
	deep := child
	for i := 0; i < 60; i++ {
		next := &models.Group{Name: fmt.Sprintf("deep-%d", i), OwnerId: &deep.ID}
		if err := db.Create(next).Error; err != nil {
			t.Fatal(err)
		}
		deep = next
	}
	deepParentID := *deep.OwnerId
	sentinel := mrql.UnresolvedScopeSentinel
	hidden := map[string]bool{top.Name: true, parent.Name: true, secret.Name: true}
	leaks := func(s MRQLRenderScope) bool {
		return hidden[s.ScopeGroupName] || hidden[s.ScopeCategoryName] ||
			hidden[s.ParentGroupName] || hidden[s.ParentCategoryName] ||
			hidden[s.RootGroupName] || hidden[s.RootCategoryName] ||
			s.ParentGroupID == parent.ID || s.ParentGroupID == top.ID ||
			s.RootGroupID == parent.ID || s.RootGroupID == top.ID
	}

	guest := &auth.Principal{Role: models.RoleGuest, ScopeGroupID: &scopeRoot.ID}
	for name, scoped := range map[string]*MahresourcesContext{
		"WithPrincipal":     ctx.WithPrincipal(guest),
		"WithMRQLPrincipal": ctx.WithMRQLPrincipal(context.Background(), guest),
	} {
		data, err := scoped.LoadMRQLRenderData(WithMRQLRenderDataCache(context.Background()), nil, nil, nil, []uint{scopeRoot.ID, child.ID, parent.ID})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := data.Scopes[scopeRoot.ID]
		if got.ParentGroupName != "" || got.ParentCategoryName != "" || got.ParentGroupID != sentinel ||
			got.RootGroupID != scopeRoot.ID || got.RootGroupName != scopeRoot.Name {
			t.Errorf("%s: scope root presentation = %#v", name, got)
		}
		deepData, err := scoped.LoadMRQLRenderData(WithMRQLRenderDataCache(context.Background()), nil, nil, nil, []uint{deep.ID})
		if err != nil {
			t.Fatalf("%s deep: %v", name, err)
		}
		if got := deepData.Scopes[deep.ID]; got.ParentGroupID != deepParentID || got.ParentGroupName != "deep-58" ||
			got.RootGroupID != scopeRoot.ID || got.RootGroupName != scopeRoot.Name {
			t.Errorf("%s: a group 61 levels below the scope root = %#v", name, got)
		}
		if r := scoped.ResolveRootScopeID(deep.ID); r != scopeRoot.ID {
			t.Errorf("%s: ResolveRootScopeID(deep) = %d, want the scope root", name, r)
		}
		if p := scoped.ResolveParentScopeID(deep.ID); p != deepParentID {
			t.Errorf("%s: ResolveParentScopeID(deep) = %d, want %d", name, p, deepParentID)
		}
		got = data.Scopes[child.ID]
		if got.ParentGroupID != scopeRoot.ID || got.ParentGroupName != scopeRoot.Name || got.RootGroupID != scopeRoot.ID || got.RootGroupName != scopeRoot.Name {
			t.Errorf("%s: child presentation = %#v", name, got)
		}
		for id, s := range data.Scopes {
			if leaks(s) {
				t.Errorf("%s: scope of %d carries a group outside the subtree: %#v", name, id, s)
			}
		}
		if p := scoped.ResolveParentScopeID(scopeRoot.ID); p != sentinel {
			t.Errorf("%s: ResolveParentScopeID(scope root) = %d, want the sentinel", name, p)
		}
		if p := scoped.ResolveParentScopeID(child.ID); p != scopeRoot.ID {
			t.Errorf("%s: ResolveParentScopeID(child) = %d, want the scope root", name, p)
		}
		if r := scoped.ResolveRootScopeID(child.ID); r != scopeRoot.ID {
			t.Errorf("%s: ResolveRootScopeID(child) = %d, want the scope root", name, r)
		}
		if p, r := scoped.ResolveParentScopeID(parent.ID), scoped.ResolveRootScopeID(parent.ID); p != sentinel || r != sentinel {
			t.Errorf("%s: an outside group resolved to parent %d, root %d; want the sentinel", name, p, r)
		}
	}

	deny := &auth.Principal{Role: models.RoleGuest}
	for name, scoped := range map[string]*MahresourcesContext{
		"WithPrincipal":     ctx.WithPrincipal(deny),
		"WithMRQLPrincipal": ctx.WithMRQLPrincipal(context.Background(), deny),
	} {
		data, err := scoped.LoadMRQLRenderData(WithMRQLRenderDataCache(context.Background()), nil, nil, nil, []uint{scopeRoot.ID, child.ID})
		if err != nil {
			t.Fatalf("deny %s: %v", name, err)
		}
		for id, s := range data.Scopes {
			if s != (MRQLRenderScope{ParentGroupID: sentinel, RootGroupID: sentinel}) {
				t.Errorf("deny %s: scope of %d = %#v, want empty", name, id, s)
			}
		}
		if p, r := scoped.ResolveParentScopeID(child.ID), scoped.ResolveRootScopeID(child.ID); p != sentinel || r != sentinel {
			t.Errorf("deny %s: resolved parent %d, root %d; want the sentinel", name, p, r)
		}
	}

	// An unconfined reader still gets the whole chain.
	data, err := ctx.LoadMRQLRenderData(WithMRQLRenderDataCache(context.Background()), nil, nil, nil, []uint{scopeRoot.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got := data.Scopes[scopeRoot.ID]; got.ParentGroupID != parent.ID || got.ParentGroupName != parent.Name || got.RootGroupID != top.ID || got.RootCategoryName != secret.Name {
		t.Fatalf("unscoped presentation = %#v", got)
	}
	if ctx.ResolveRootScopeID(scopeRoot.ID) != top.ID || ctx.ResolveParentScopeID(scopeRoot.ID) != parent.ID {
		t.Fatal("unscoped Resolve*ScopeID stopped short of the real chain")
	}
}

func TestMRQLRenderScopesStopAtTheScopeRoot(t *testing.T) {
	ctx, _ := setupMRQLRenderDataTest(t)
	runMRQLRenderScopesStopAtTheScopeRoot(t, ctx)
}

// A batch of ids deep in one long chain shares the chain's walk: rendering the
// deepest 500 of a 20,000-group chain reads the chain once, not once per id.
// Carrying each id through its own walk read 500 x 20,000 rows and missed the
// deadline (R12-1).
func TestScopedMRQLScopesShareADeepChain(t *testing.T) {
	ctx, db := setupMRQLRenderDataTest(t)
	const depth, batch = 20000, 500
	root := &models.Group{Name: "chain-root"}
	if err := db.Create(root).Error; err != nil {
		t.Fatal(err)
	}
	base := root.ID + 1
	chain := make([]models.Group, depth)
	for i := range chain {
		owner := base + uint(i) - 1
		chain[i] = models.Group{ID: base + uint(i), Name: fmt.Sprintf("chain-%d", i), OwnerId: &owner}
	}
	if err := db.CreateInBatches(chain, 500).Error; err != nil {
		t.Fatal(err)
	}
	ids := make([]uint, batch)
	for i := range ids {
		ids[i] = base + uint(depth-batch+i)
	}
	scoped := ctx.WithPrincipal(&auth.Principal{Role: models.RoleGuest, ScopeGroupID: &root.ID})
	reqCtx, cancel := context.WithTimeout(WithMRQLRenderDataCache(context.Background()), 3*time.Second)
	defer cancel()
	data, err := scoped.LoadMRQLRenderData(reqCtx, nil, nil, nil, ids)
	if err != nil {
		t.Fatalf("deep batch: %v", err)
	}
	for _, id := range ids {
		s := data.Scopes[id]
		if s.RootGroupID != root.ID || s.ParentGroupID != id-1 || s.ParentGroupName != fmt.Sprintf("chain-%d", int(id-1-base)) {
			t.Fatalf("id %d: %+v; want root %d, parent %d", id, s, root.ID, id-1)
		}
	}
}
