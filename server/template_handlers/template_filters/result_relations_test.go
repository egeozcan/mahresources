package template_filters

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/shortcodes"
)

func countReads(t *testing.T, db *gorm.DB) *atomic.Int64 {
	t.Helper()
	var n atomic.Int64
	count := func(db *gorm.DB) {
		if !db.DryRun { // building a subquery is not a read
			n.Add(1)
		}
	}
	if err := db.Callback().Query().Before("gorm:query").Register("test:relations_query", count); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Row().Before("gorm:row").Register("test:relations_row", count); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Callback().Query().Remove("test:relations_query")
		_ = db.Callback().Row().Remove("test:relations_row")
	})
	return &n
}

type relationsFixture struct {
	outside, root, client *models.Group
	notes                 []*models.Note
}

func seedRelations(t *testing.T, db *gorm.DB, notes int) relationsFixture {
	t.Helper()
	create := func(v any) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatalf("create %T: %v", v, err)
		}
	}
	var f relationsFixture
	category := &models.Category{Name: "Client"}
	create(category)
	f.outside = &models.Group{Name: "outside-secret"}
	create(f.outside)
	f.root = &models.Group{Name: "acme-root", OwnerId: &f.outside.ID}
	create(f.root)
	f.client = &models.Group{Name: "acme", OwnerId: &f.root.ID, CategoryId: &category.ID}
	create(f.client)
	tag := &models.Tag{Name: "urgent"}
	create(tag)
	for i := 0; i < notes; i++ {
		n := &models.Note{Name: fmt.Sprintf("task-%02d", i), OwnerId: &f.client.ID}
		if i%2 == 0 {
			n.Tags = []*models.Tag{tag}
		}
		create(n)
		f.notes = append(f.notes, n)
	}
	return f
}

const relationsTemplate = `[mrql query='type = note AND name ~ "task*"' scope="global" limit="100"]<li>[property path="Name"]|[property path="Owner.Name"]|[property path="Owner.Category.Name"]|[property path="Owner.Owner.Name"]|[property path="Tags" format="list" default="no tags"]</li>[/mrql]`

func TestQueryResultRowsLoadRelationsOncePerResult(t *testing.T) {
	ctx, db := setupExecutorTestContext(t)
	seedRelations(t, db, 50)
	reads := countReads(t, db)

	plain := shortcodes.Process(shortcodes.WithQueryBudget(context.Background(), 10), strings.ReplaceAll(relationsTemplate, "Owner.", "No."), shortcodes.MetaShortcodeContext{}, nil, BuildQueryExecutor(ctx))
	if strings.Count(plain, "<li>") != 50 {
		t.Fatalf("control: %s", plain)
	}
	withTags := reads.Swap(0)

	page := shortcodes.WithQueryBudget(context.Background(), 10)
	out := shortcodes.Process(page, relationsTemplate, shortcodes.MetaShortcodeContext{}, nil, BuildQueryExecutor(ctx))
	if got := strings.Count(out, "|acme|Client|acme-root|"); got != 50 {
		t.Fatalf("%d of 50 rows show their owner: %s", got, out)
	}
	if strings.Count(out, "|urgent</li>") != 25 || strings.Count(out, "|no tags</li>") != 25 {
		t.Fatalf("tags: %s", out)
	}
	// Owner, its category and its own owner: one statement each for 50 rows.
	if extra := reads.Load() - withTags; extra != 3 {
		t.Errorf("the owners took %d statements for 50 rows, want 3", extra)
	}
	// The query, Owner, Owner.Category, Owner.Owner and Tags.
	if stats := shortcodes.QueryBudgetFrom(page).Stats(); stats.Executions != 5 {
		t.Errorf("spent %d units of the page budget, want 5", stats.Executions)
	}

	// A second slot with the same query reuses the rows and their relations.
	reads.Store(0)
	again := shortcodes.Process(page, relationsTemplate, shortcodes.MetaShortcodeContext{}, nil, BuildQueryExecutor(ctx))
	if again != out || reads.Load() != 0 {
		t.Errorf("a repeated query read %d more statements (same output: %v)", reads.Load(), again == out)
	}
}

func TestARelationPastTheBudgetIsAVisibleError(t *testing.T) {
	ctx, db := setupExecutorTestContext(t)
	seedRelations(t, db, 3)
	page := shortcodes.WithQueryBudget(context.Background(), 1)
	out := shortcodes.Process(page, `[mrql query="type = note" scope="global"]<li>[property path="Owner.Name" default="Unassigned"][property path="Tags" default="none"]</li>[/mrql]`,
		shortcodes.MetaShortcodeContext{}, nil, BuildQueryExecutor(ctx))
	if strings.Count(out, "inline query budget exceeded (1 per page)") != 6 {
		t.Errorf("every value of the 3 rows should show the budget error: %s", out)
	}
	if strings.Contains(out, "Unassigned") || strings.Contains(out, "none") {
		t.Errorf("an unread relation used its default: %s", out)
	}
	var logged int64
	if err := db.Model(&models.LogEntry{}).Where("entity_type = ?", "mrql").Count(&logged).Error; err != nil {
		t.Fatal(err)
	}
	if logged != 1 {
		t.Errorf("%d warnings logged, want 1 per page", logged)
	}
}

func TestAModelPreviewDoesNotLogASpentBudget(t *testing.T) {
	ctx, db := setupExecutorTestContext(t)
	seedRelations(t, db, 1)
	page := shortcodes.WithQueryBudget(context.Background(), 1)
	out := shortcodes.Process(page, `[mrql query="type = note" scope="global"][property path="Owner.Name"][/mrql]`, shortcodes.MetaShortcodeContext{}, nil, BuildModelPreviewQueryExecutor(ctx))
	var logged int64
	db.Model(&models.LogEntry{}).Where("entity_type IN ?", []string{"mrql", "shortcode"}).Count(&logged)
	if !strings.Contains(out, "budget exceeded") || logged != 0 {
		t.Errorf("%d warnings logged for %s", logged, out)
	}
}

func TestAConfinedReaderSeesNoOwnerOutsideTheSubtree(t *testing.T) {
	ctx, db := setupExecutorTestContext(t)
	f := seedRelations(t, db, 1)
	guest := &auth.Principal{Role: models.RoleGuest, ScopeGroupID: &f.root.ID}
	const tpl = `[mrql query="type = group ORDER BY name" scope="global"]<li>[property path="Name"]:[property path="Owner.Name" default="nobody"]:[property path="Owner.OwnerId" default="hidden"]</li>[/mrql]`
	for name, c := range map[string]QueryExecutorContext{
		"WithPrincipal":     ctx.WithPrincipal(guest),
		"WithMRQLPrincipal": ctx.WithMRQLPrincipal(context.Background(), guest),
	} {
		out := shortcodes.Process(shortcodes.WithQueryBudget(context.Background(), 0), tpl, shortcodes.MetaShortcodeContext{}, nil, BuildQueryExecutor(c))
		if !strings.Contains(out, "<li>acme:acme-root:hidden</li>") || !strings.Contains(out, "<li>acme-root:nobody:hidden</li>") {
			t.Errorf("%s: %s", name, out)
		}
		if strings.Contains(out, "outside-secret") {
			t.Errorf("%s: leaked the group above the scope: %s", name, out)
		}
	}
	admin := shortcodes.Process(shortcodes.WithQueryBudget(context.Background(), 0), tpl, shortcodes.MetaShortcodeContext{}, nil, BuildQueryExecutor(ctx))
	if !strings.Contains(admin, "<li>acme-root:outside-secret:") {
		t.Errorf("control: an unconfined reader misses the owner: %s", admin)
	}
}

func TestConcurrentSlotsShareTheLoadedRelations(t *testing.T) {
	ctx, db := setupExecutorTestContext(t)
	seedRelations(t, db, 10)
	page := shortcodes.WithQueryBudget(context.Background(), 0)
	exec := BuildQueryExecutor(ctx)
	// Put the result in the page's cache first, as an earlier slot would.
	first := shortcodes.Process(page, strings.ReplaceAll(relationsTemplate, "[property", "[meta"), shortcodes.MetaShortcodeContext{}, nil, exec)
	if strings.Count(first, "<li>") != 10 {
		t.Fatalf("control: %s", first)
	}
	reads := countReads(t, db)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out := shortcodes.Process(page, relationsTemplate, shortcodes.MetaShortcodeContext{}, nil, exec)
			if strings.Count(out, "|acme|Client|acme-root|") != 10 {
				t.Errorf("slot rendered %s", out)
			}
		}()
	}
	wg.Wait()
	if reads.Load() != 4 {
		t.Errorf("8 slots took %d statements, want 4 (Owner, Category, Owner, Tags)", reads.Load())
	}
}

func TestResourceRowsLoadTheirSeries(t *testing.T) {
	ctx, db := setupExecutorTestContext(t)
	series := &models.Series{Name: "Volume One", Slug: "volume-one"}
	if err := db.Create(series).Error; err != nil {
		t.Fatal(err)
	}
	for _, r := range []*models.Resource{{Name: "in", SeriesID: &series.ID, ResourceCategoryId: 1}, {Name: "out", ResourceCategoryId: 1}} {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	out := shortcodes.Process(context.Background(), `[mrql query="type = resource" scope="global"]<li>[property path="Name"]:[property path="Series.Name" default="single"]</li>[/mrql]`, shortcodes.MetaShortcodeContext{}, nil, BuildQueryExecutor(ctx))
	if !strings.Contains(out, "<li>in:Volume One</li>") || !strings.Contains(out, "<li>out:single</li>") {
		t.Error(out)
	}
}
