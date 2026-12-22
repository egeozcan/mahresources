package application_context

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/mrql"
)

// countAllStatements counts every read ctx runs, whatever the table.
func countAllStatements(t *testing.T, db *gorm.DB) *atomic.Int64 {
	t.Helper()
	var n atomic.Int64
	name := fmt.Sprintf("test:count_all_%d", stmtCounterSeq.Add(1))
	count := func(db *gorm.DB) {
		if !db.DryRun { // building a subquery is not a read
			n.Add(1)
		}
	}
	if err := db.Callback().Query().Before("gorm:query").Register(name, count); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Row().Before("gorm:row").Register(name, count); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Callback().Query().Remove(name)
		_ = db.Callback().Row().Remove(name)
	})
	return &n
}

func setupResultRelationsTest(t *testing.T) *MahresourcesContext {
	t.Helper()
	ctx, db := setupMRQLRenderDataTest(t)
	if err := db.AutoMigrate(&models.Tag{}, &models.Series{}, &models.Group{}, &models.Resource{}, &models.Note{}); err != nil {
		t.Fatal(err)
	}
	return ctx
}

func createRows(t *testing.T, db *gorm.DB, rows ...any) {
	t.Helper()
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
}

func runResultTags(t *testing.T, ctx *MahresourcesContext) {
	red, blue := &models.Tag{Name: "red", Description: "warm"}, &models.Tag{Name: "blue"}
	createRows(t, ctx.db, red, blue)
	note := &models.Note{Name: "n", Tags: []*models.Tag{blue, red}}
	bare := &models.Note{Name: "bare"}
	group := &models.Group{Name: "g", Tags: []*models.Tag{red}}
	resource := &models.Resource{Name: "r", ResourceCategoryId: 1, Tags: []*models.Tag{blue}}
	other := &models.Resource{Name: "other", ResourceCategoryId: 1, Tags: []*models.Tag{red}}
	createRows(t, ctx.db, note, bare, group, resource, other)

	statements := countAllStatements(t, ctx.db)
	rows := []ResultRow{{"note", note.ID}, {"note", bare.ID}, {"group", group.ID}, {"resource", resource.ID}, {"note", note.ID}}
	tags, err := ctx.ResultTags(context.Background(), rows)
	if err != nil {
		t.Fatal(err)
	}
	if n := statements.Load(); n != 1 {
		t.Errorf("three entity types took %d statements, want 1", n)
	}
	for row, want := range map[ResultRow][]string{
		{"note", note.ID}:         {"red", "blue"},
		{"note", bare.ID}:         {},
		{"group", group.ID}:       {"red"},
		{"resource", resource.ID}: {"blue"},
	} {
		got, ok := tags[row]
		names := []string{}
		for _, tag := range got {
			names = append(names, tag.Name)
		}
		if !ok || got == nil || fmt.Sprint(names) != fmt.Sprint(want) {
			t.Errorf("%v: tags %v (present %v), want %v", row, names, ok, want)
		}
	}
	if len(tags) != 4 {
		t.Errorf("%d rows answered, want the 4 asked for", len(tags))
	}
	if red := tags[ResultRow{"group", group.ID}][0]; red.Description != "warm" || red.CreatedAt.IsZero() {
		t.Errorf("tag loaded without its fields: %+v", red)
	}
}

func runResultOwnersAreConfined(t *testing.T, ctx *MahresourcesContext) {
	category := &models.Category{Name: "Client"}
	createRows(t, ctx.db, category)
	outside := &models.Group{Name: "outside", CategoryId: &category.ID}
	createRows(t, ctx.db, outside)
	root := &models.Group{Name: "root", OwnerId: &outside.ID}
	createRows(t, ctx.db, root)
	child := &models.Group{Name: "child", OwnerId: &root.ID, CategoryId: &category.ID}
	createRows(t, ctx.db, child)
	ids := []uint{child.ID, root.ID, outside.ID, child.ID, 0}

	statements := countAllStatements(t, ctx.db)
	all, err := ctx.ResultOwners(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	if statements.Load() != 1 {
		t.Errorf("%d statements, want 1", statements.Load())
	}
	if len(all) != 3 || all[root.ID].OwnerId == nil {
		t.Fatalf("an unconfined reader got %v", all)
	}

	guest := &auth.Principal{Role: models.RoleGuest, ScopeGroupID: &root.ID}
	for name, scoped := range map[string]*MahresourcesContext{
		"WithPrincipal":     ctx.WithPrincipal(guest),
		"WithMRQLPrincipal": ctx.WithMRQLPrincipal(context.Background(), guest),
	} {
		seen, err := scoped.ResultOwners(context.Background(), ids)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(seen) != 2 || seen[child.ID] == nil || seen[root.ID] == nil {
			t.Errorf("%s: saw %v, want the subtree only", name, seen)
			continue
		}
		if seen[root.ID].OwnerId != nil {
			t.Errorf("%s: the scope root names its hidden owner %d", name, *seen[root.ID].OwnerId)
		}
	}
	for name, denied := range map[string]*MahresourcesContext{
		"WithPrincipal":     ctx.WithPrincipal(&auth.Principal{Role: models.RoleGuest}),
		"WithMRQLPrincipal": ctx.WithMRQLPrincipal(context.Background(), &auth.Principal{Role: models.RoleGuest}),
	} {
		if seen, err := denied.ResultOwners(context.Background(), ids); err != nil || len(seen) != 0 {
			t.Errorf("deny-all %s: saw %v, %v", name, seen, err)
		}
	}
}

func runResultSeries(t *testing.T, ctx *MahresourcesContext) {
	series := &models.Series{Name: "Volume", Slug: "volume"}
	createRows(t, ctx.db, series)
	got, err := ctx.ResultSeries(context.Background(), []uint{series.ID, series.ID, 0, 999})
	if err != nil || len(got) != 1 || got[series.ID].Name != "Volume" {
		t.Fatalf("series = %v, %v", got, err)
	}
}

func TestResultTags(t *testing.T) { runResultTags(t, setupResultRelationsTest(t)) }

func TestResultOwnersAreConfined(t *testing.T) {
	runResultOwnersAreConfined(t, setupResultRelationsTest(t))
}

func TestResultSeries(t *testing.T) { runResultSeries(t, setupResultRelationsTest(t)) }

func TestResultRelationsReportACancelledRead(t *testing.T) {
	ctx := setupResultRelationsTest(t)
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ctx.ResultOwners(stopped, []uint{1}); err == nil {
		t.Error("ResultOwners answered on a cancelled context")
	}
	if _, err := ctx.ResultTags(stopped, []ResultRow{{"note", 1}}); err == nil {
		t.Error("ResultTags answered on a cancelled context")
	}
}

func runResultLists(t *testing.T, ctx *MahresourcesContext) {
	outside := &models.Group{Name: "outside"}
	root := &models.Group{Name: "root"}
	createRows(t, ctx.db, outside, root)
	for i := 1; i <= 7; i++ {
		createRows(t, ctx.db, &models.Group{Name: fmt.Sprintf("child-%d", i), OwnerId: &root.ID})
	}
	createRows(t, ctx.db, &models.Group{Name: "hidden-child", OwnerId: &outside.ID})
	hidden := &models.Resource{Name: "hidden", ResourceCategoryId: 1, OwnerId: &outside.ID}
	seen := &models.Resource{Name: "seen", ResourceCategoryId: 1, OwnerId: &root.ID}
	tags := []*models.Tag{{Name: "red"}, {Name: "blue"}}
	createRows(t, ctx.db, hidden, seen, tags[0], tags[1])
	note := &models.Note{Name: "n", OwnerId: &root.ID, Tags: tags, Resources: []*models.Resource{hidden, seen}, Groups: []*models.Group{outside, root}}
	bare := &models.Note{Name: "bare", OwnerId: &root.ID}
	createRows(t, ctx.db, note, bare)
	if err := ctx.db.Model(root).Association("RelatedResources").Append(hidden); err != nil {
		t.Fatal(err)
	}
	if err := ctx.db.Model(seen).Association("Tags").Append(tags[1]); err != nil {
		t.Fatal(err)
	}
	rows := []ResultRow{{"note", note.ID}, {"note", bare.ID}, {"group", root.ID}, {"group", outside.ID}, {"resource", seen.ID}}

	guest := &auth.Principal{Role: models.RoleGuest, ScopeGroupID: &root.ID}
	everything := map[string]string{
		"tags":      fmt.Sprintf("note %d: [red blue] 2; resource %d: [blue] 1", note.ID, seen.ID),
		"resources": fmt.Sprintf("group %d: [hidden] 1; note %d: [hidden seen] 2", root.ID, note.ID),
		"groups":    fmt.Sprintf("note %d: [outside root] 2", note.ID),
		"children":  fmt.Sprintf("group %d: [hidden-child] 1; group %d: [child-1 child-2 child-3 child-4 child-5] 7", outside.ID, root.ID),
	}
	confined := map[string]string{
		"tags":      everything["tags"],
		"resources": fmt.Sprintf("note %d: [seen] 1", note.ID),
		"groups":    fmt.Sprintf("note %d: [root] 1", note.ID),
		"children":  fmt.Sprintf("group %d: [child-1 child-2 child-3 child-4 child-5] 7", root.ID),
	}
	for name, c := range map[string]struct {
		ctx  *MahresourcesContext
		want map[string]string
	}{
		"admin":             {ctx, everything},
		"WithPrincipal":     {ctx.WithPrincipal(guest), confined},
		"WithMRQLPrincipal": {ctx.WithMRQLPrincipal(context.Background(), guest), confined},
		"deny-all":          {ctx.WithPrincipal(&auth.Principal{Role: models.RoleGuest}), map[string]string{"tags": "", "resources": "", "groups": "", "children": ""}},
	} {
		for field, want := range c.want {
			statements := countAllStatements(t, c.ctx.db)
			lists, err := c.ctx.ResultLists(context.Background(), field, 5, rows)
			if err != nil {
				t.Fatalf("%s: %s: %v", name, field, err)
			}
			if n := statements.Load(); want != "" && n != 1 {
				t.Errorf("%s: %s took %d statements, want 1", name, field, n)
			}
			if got := describeLists(lists); got != want {
				t.Errorf("%s: %s lists\n%s\nwant\n%s", name, field, got, want)
			}
			counts, err := c.ctx.ResultLists(context.Background(), field, 0, rows)
			if err != nil {
				t.Fatalf("%s: %s.count: %v", name, field, err)
			}
			if len(counts) != len(lists) {
				t.Errorf("%s: %s.count answers %d rows, the list %d", name, field, len(counts), len(lists))
			}
			for row, list := range lists {
				if counts[row].Total != list.Total || len(counts[row].Names) != 0 {
					t.Errorf("%s: %s.count of %v is %+v, want %d and no names", name, field, row, counts[row], list.Total)
				}
			}
		}
	}
}

func describeLists(lists map[ResultRow]ResultList) string {
	parts := []string{}
	for row, list := range lists {
		parts = append(parts, fmt.Sprintf("%s %d: %v %d", row.EntityType, row.EntityID, list.Names, list.Total))
	}
	sort.Strings(parts)
	return strings.Join(parts, "; ")
}

func TestResultLists(t *testing.T) { runResultLists(t, setupResultRelationsTest(t)) }

func TestTagNameExists(t *testing.T) { runTagNameExists(t, setupResultRelationsTest(t)) }

func runTagNameExists(t *testing.T, ctx *MahresourcesContext) {
	createRows(t, ctx.db, &models.Tag{Name: "Urgent"}, &models.Tag{Name: "Über"}, &models.Tag{Name: "ÉTÉ 2026"})
	for name, want := range map[string]bool{"Urgent": true, "URGENT": true, "Über": true, "über": true, "ÜBER": true, "été 2026": true, "uber": false, "Urg%": false, "missing": false} {
		if got, err := ctx.TagNameExists(name); err != nil || got != want {
			t.Errorf("%s: %v, %v; want %v", name, got, err, want)
		}
	}
}

// readStatements returns the SQL of every read run makes on db, values inlined.
func readStatements(t *testing.T, db *gorm.DB, run func() error) []string {
	t.Helper()
	var seen []string
	name := fmt.Sprintf("test:read_sql_%d", stmtCounterSeq.Add(1))
	record := func(db *gorm.DB) {
		if !db.DryRun { // building a subquery is not a read
			seen = append(seen, db.Dialector.Explain(db.Statement.SQL.String(), db.Statement.Vars...))
		}
	}
	if err := db.Callback().Query().After("gorm:query").Register(name, record); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Row().After("gorm:row").Register(name, record); err != nil {
		t.Fatal(err)
	}
	err := run()
	_ = db.Callback().Query().Remove(name)
	_ = db.Callback().Row().Remove(name)
	if err != nil {
		t.Fatal(err)
	}
	return seen
}

type confinedRead struct {
	name          string
	table, column string // where the listed rows are found
	sql           string
}

// confinedReads returns the statement of every relation column, listed and
// counted, over 500 rows of each type, and of the owners' read, as a principal
// confined to group 1 runs them.
func confinedReads(t *testing.T, ctx *MahresourcesContext) []confinedRead {
	t.Helper()
	guest := ctx.WithPrincipal(&auth.Principal{Role: models.RoleGuest, ScopeGroupID: ptrUint(1)})
	ids := make([]uint, 500)
	for i := range ids {
		ids[i] = uint(i + 1)
	}
	var out []confinedRead
	read := func(name, table, column string, run func() error) {
		statements := readStatements(t, ctx.db, run)
		if len(statements) != 1 {
			t.Fatalf("%s: %d statements, want 1", name, len(statements))
		}
		out = append(out, confinedRead{name, table, column, statements[0]})
	}
	for _, entityType := range mrql.AllEntityTypes {
		rows := make([]ResultRow, len(ids))
		for i, id := range ids {
			rows[i] = ResultRow{entityType.String(), id}
		}
		for _, field := range []string{"groups", "notes", "resources", "children", "ownResources", "ownNotes"} {
			link, ok := mrql.LookupRelationLink(entityType, field)
			if !ok {
				continue
			}
			for suffix, names := range map[string]int{"": 5, ".count": 0} {
				read(entityType.String()+"."+field+suffix, link.Table, link.EntityColumn, func() error {
					_, err := guest.ResultLists(context.Background(), field, names, rows)
					return err
				})
			}
		}
	}
	read("owners", "groups", "rowid", func() error {
		_, err := guest.ResultOwners(context.Background(), ids)
		return err
	})
	return out
}

// Every confined read starts from the listed rows, by their own column of the
// link, and checks the scope on what it finds there. Started from the scope it
// reads every entity of the subtree, however short the list.
func TestConfinedResultRelationsStartFromTheRows(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	if err := models.EnsureSupplementalIndexes(ctx.db); err != nil {
		t.Fatal(err)
	}
	if err := models.EnsureResourceListIndexes(ctx.db); err != nil {
		t.Fatal(err)
	}
	check := func(state string) {
		for _, read := range confinedReads(t, ctx) {
			plan := sqliteQueryPlan(t, ctx.db, read.sql)
			first := ""
			for _, line := range strings.Split(plan, "\n") {
				if strings.HasPrefix(line, "SEARCH ") || strings.HasPrefix(line, "SCAN ") && !strings.HasPrefix(line, "SCAN CONSTANT") {
					first = line
					break
				}
			}
			if !strings.HasPrefix(first, "SEARCH "+read.table+" USING ") || !strings.HasSuffix(first, "("+read.column+"=?)") {
				t.Errorf("%s (%s) starts with %q, want %s by %s:\n%s", read.name, state, first, read.table, read.column, plan)
			}
			// Own contents and the rows share a column with the scope, so the
			// plan alone does not say which of the two lists it starts from.
			if !strings.Contains(read.sql, " +") {
				t.Errorf("%s (%s) leaves the scope open to an index: %s", read.name, state, read.sql)
			}
		}
	}
	check("no statistics")

	numbers := func(n int) string {
		return fmt.Sprintf("(WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i<%d) SELECT i FROM c)", n)
	}
	for _, sql := range []string{
		"INSERT INTO groups (id, name, owner_id) SELECT i, 'g'||i, CASE WHEN i > 1 THEN 1 + i/10 END FROM " + numbers(20000),
		"INSERT INTO notes (id, name, owner_id) SELECT i, 'n'||i, 1 + i%2000 FROM " + numbers(8000),
		"INSERT INTO resources (id, name, owner_id, resource_category_id) SELECT i, 'r'||i, 1 + i%2000, 1 FROM " + numbers(30000),
		"INSERT INTO groups_related_resources (group_id, resource_id) SELECT 1 + i%2000, i FROM " + numbers(20000),
		"INSERT INTO groups_related_notes (group_id, note_id) SELECT 1 + i%2000, i FROM " + numbers(8000),
		"INSERT INTO resource_notes (note_id, resource_id) SELECT 1 + i%8000, i FROM " + numbers(16000),
		"ANALYZE",
		"ANALYZE sqlite_master", // loads the new statistics
	} {
		if err := ctx.db.Exec(sql).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	check("analyzed")
}
