package template_filters

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/shortcodes"
)

const columnsTemplate = `[mrql query='type = note ORDER BY name' scope="global" limit="100" format="table" columns="name, owner, tags, tags.count, resources, resources.count"]`

// A table loads each relation column once for all of its rows, and names or
// counts only what the reader may see.
func TestTableColumnsLoadOncePerResultWithinTheScope(t *testing.T) {
	ctx, db := setupExecutorTestContext(t)
	f := seedRelations(t, db, 50)
	hidden := &models.Resource{Name: "hidden-secret", OwnerId: &f.outside.ID, ResourceCategoryId: 1}
	shown := &models.Resource{Name: "shown", OwnerId: &f.client.ID, ResourceCategoryId: 1}
	for _, r := range []*models.Resource{hidden, shown} {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(f.notes[0]).Association("Resources").Append(hidden, shown); err != nil {
		t.Fatal(err)
	}
	reads := countReads(t, db)

	render := func(c QueryExecutorContext, template string) (string, *shortcodes.QueryBudget) {
		page := shortcodes.WithQueryBudget(context.Background(), 10)
		return shortcodes.Process(page, template, shortcodes.MetaShortcodeContext{}, nil, BuildQueryExecutor(c)), shortcodes.QueryBudgetFrom(page)
	}
	render(ctx, strings.ReplaceAll(columnsTemplate, "name, owner, tags, tags.count, resources, resources.count", "name"))
	bare := reads.Swap(0)
	out, budget := render(ctx, columnsTemplate)
	if extra := reads.Load() - bare; extra != 5 {
		t.Errorf("5 relation columns of 50 rows took %d statements", extra)
	}
	if spent := budget.Stats().Executions; spent != 6 {
		t.Errorf("spent %d units of the page budget, want the query and 5 columns", spent)
	}
	row := func(cells ...string) string {
		return `</a></th><td class="px-3 py-2 text-stone-800">` + strings.Join(cells, `</td><td class="px-3 py-2 text-stone-800">`) + `</td></tr>`
	}
	if !strings.Contains(out, "task-00"+row("acme", "urgent", "1", "hidden-secret, shown", "2")) {
		t.Errorf("first row: %s", out[:min(len(out), 2000)])
	}
	if n := strings.Count(out, row("acme", "", "0", "", "0")); n != 25 {
		t.Errorf("%d rows without tags or resources, want 25", n)
	}

	guest := &auth.Principal{Role: models.RoleGuest, ScopeGroupID: &f.root.ID}
	for name, c := range map[string]QueryExecutorContext{
		"WithPrincipal":     ctx.WithPrincipal(guest),
		"WithMRQLPrincipal": ctx.WithMRQLPrincipal(context.Background(), guest),
	} {
		out, _ := render(c, columnsTemplate)
		if !strings.Contains(out, "task-00"+row("acme", "urgent", "1", "shown", "1")) || strings.Contains(out, "secret") {
			t.Errorf("%s: %s", name, out[:min(len(out), 2000)])
		}
	}
}

func TestTableColumnPastTheBudgetIsAnError(t *testing.T) {
	ctx, db := setupExecutorTestContext(t)
	seedRelations(t, db, 2)
	page := shortcodes.WithQueryBudget(context.Background(), 2)
	out := shortcodes.Process(page, columnsTemplate, shortcodes.MetaShortcodeContext{}, nil, BuildQueryExecutor(ctx))
	if strings.Count(out, ">acme<") != 2 {
		t.Errorf("the owner column is within the budget: %s", out)
	}
	if strings.Count(out, "query budget exceeded") != 8 || strings.Contains(out, ">0<") {
		t.Errorf("the 4 columns of 2 rows past it should say so: %s", out)
	}
}

func TestTableColumnsOfBucketsAndMixedTypes(t *testing.T) {
	ctx, db := setupExecutorTestContext(t)
	seedRelations(t, db, 2)
	render := func(query, columns string) string {
		return shortcodes.Process(context.Background(), fmt.Sprintf(`[mrql query='%s' scope="global" format="table" columns="%s"]`, query, columns), shortcodes.MetaShortcodeContext{}, nil, BuildQueryExecutor(ctx))
	}
	if out := render("type = note GROUP BY tags", "name, tags"); strings.Count(out, "<table") != 2 || !strings.Contains(out, ">urgent</td>") {
		t.Errorf("buckets: %s", out)
	}
	mixed := render(`name ~ "acme*" OR name ~ "task*"`, "type, name, startDate, children.count")
	if !strings.Contains(mixed, ">note</td>") || !strings.Contains(mixed, ">group</td>") || !strings.Contains(mixed, ">1</td></tr>") {
		t.Errorf("mixed: %s", mixed)
	}
	if out := render("type = note GROUP BY owner COUNT()", "count, owner"); strings.Index(out, ">count<") > strings.Index(out, ">owner<") || !strings.Contains(out, ">2</td>") {
		t.Errorf("aggregated: %s", out)
	}
}
