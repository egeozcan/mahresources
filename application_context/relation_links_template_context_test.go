package application_context

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/types"
	"mahresources/shortcodes"
)

// linksWorld links entities around a scope root:
//
//	root owns: gIn, gIn2, res, note, nIn
//	gOut, nOut, resOut are outside it (resOut is owned by gOut)
//	res   -- groups: gIn, gOut       notes: nIn, nOut
//	note  -- groups: gIn             resources: res, resOut
//	gIn   -- related groups: gIn2, gOut (out); gOut -> gIn (in)
//	         related resources: res, resOut; related notes: note
//	resOut -- notes: nIn             (an outside carrier with an inside link)
type linksWorld struct {
	ctx                   *MahresourcesContext
	root, gIn, gIn2, gOut *models.Group
	res, resOut           *models.Resource
	note, nIn, nOut       *models.Note
	cat                   *models.Category
	resCat                *models.ResourceCategory
	noteType              *models.NoteType
}

func newLinksWorld(t *testing.T, ctx *MahresourcesContext) *linksWorld {
	t.Helper()
	w := &linksWorld{ctx: ctx}
	mk := func(v any) {
		t.Helper()
		if err := ctx.db.Create(v).Error; err != nil {
			t.Fatalf("create %T: %v", v, err)
		}
	}
	w.cat = &models.Category{Name: "Project"}
	w.resCat = &models.ResourceCategory{Name: "Photo"}
	w.noteType = &models.NoteType{Name: "Checklist"}
	mk(w.cat)
	mk(w.resCat)
	mk(w.noteType)
	w.root = &models.Group{Name: "root"}
	mk(w.root)
	group := func(name string, owner *models.Group) *models.Group {
		g := &models.Group{Name: name, CategoryId: &w.cat.ID, Description: name + " description", Meta: types.JSON(`{"status":"` + name + `-ok"}`)}
		if owner != nil {
			g.OwnerId = &owner.ID
		}
		mk(g)
		return g
	}
	w.gIn = group("gIn", w.root)
	w.gIn2 = group("gIn2", w.root)
	w.gOut = group("gOut", nil)
	resource := func(name string, owner *models.Group) *models.Resource {
		r := &models.Resource{Name: name, OwnerId: &owner.ID, ResourceCategoryId: w.resCat.ID, Hash: name, Location: name,
			Description: name + " description", Meta: types.JSON(`{"status":"` + name + `-ok"}`)}
		mk(r)
		return r
	}
	w.res = resource("res", w.root)
	w.resOut = resource("resOut", w.gOut)
	note := func(name string, owner *models.Group) *models.Note {
		n := &models.Note{Name: name, NoteTypeId: &w.noteType.ID, Description: name + " description", Meta: types.JSON(`{"status":"` + name + `-ok"}`)}
		if owner != nil {
			n.OwnerId = &owner.ID
		}
		mk(n)
		return n
	}
	w.note = note("note", w.root)
	w.nIn = note("nIn", w.root)
	w.nOut = note("nOut", w.gOut)

	w.link(t, "groups_related_resources", "group_id", "resource_id", w.gIn.ID, w.res.ID)
	w.link(t, "groups_related_resources", "group_id", "resource_id", w.gOut.ID, w.res.ID)
	w.link(t, "groups_related_resources", "group_id", "resource_id", w.gIn.ID, w.resOut.ID)
	w.link(t, "resource_notes", "resource_id", "note_id", w.res.ID, w.nIn.ID)
	w.link(t, "resource_notes", "resource_id", "note_id", w.res.ID, w.nOut.ID)
	w.link(t, "resource_notes", "resource_id", "note_id", w.res.ID, w.note.ID)
	w.link(t, "resource_notes", "resource_id", "note_id", w.resOut.ID, w.note.ID)
	w.link(t, "resource_notes", "resource_id", "note_id", w.resOut.ID, w.nIn.ID)
	w.link(t, "groups_related_notes", "group_id", "note_id", w.gIn.ID, w.note.ID)
	w.link(t, "group_related_groups", "group_id", "related_group_id", w.gIn.ID, w.gIn2.ID)
	w.link(t, "group_related_groups", "group_id", "related_group_id", w.gIn.ID, w.gOut.ID)
	w.link(t, "group_related_groups", "group_id", "related_group_id", w.gOut.ID, w.gIn.ID)
	return w
}

func (w *linksWorld) link(t *testing.T, table, a, b string, x, y uint) {
	t.Helper()
	if err := w.ctx.db.Exec("INSERT INTO "+table+" ("+a+", "+b+") VALUES (?, ?)", x, y).Error; err != nil {
		t.Fatalf("link %s: %v", table, err)
	}
}

func (w *linksWorld) guest() *MahresourcesContext {
	return w.ctx.WithPrincipal(&auth.Principal{Role: models.RoleGuest, ScopeGroupID: &w.root.ID})
}

func listLinks(t *testing.T, ctx *MahresourcesContext, req shortcodes.RelationsRequest) []shortcodes.RelationEntry {
	t.Helper()
	if req.Limit == 0 {
		req.Limit = 20
	}
	if req.Direction == "" {
		req.Direction = shortcodes.RelationsDirectionOut
	}
	entries, err := ctx.ListLinkedEntitiesForTemplate(context.Background(), req)
	if err != nil {
		t.Fatalf("ListLinkedEntitiesForTemplate(%+v): %v", req, err)
	}
	return entries
}

// linkNames renders entries as "name(category)" in order.
func linkNames(entries []shortcodes.RelationEntry) string {
	parts := make([]string, 0, len(entries))
	for _, e := range entries {
		parts = append(parts, e.EntityName+"("+e.EntityCategory+")")
	}
	return strings.Join(parts, ",")
}

func TestLinkedEntitiesForTemplateListing(t *testing.T) {
	runLinkedEntitiesForTemplateListing(t, createTestContextWithPlugins(t, t.TempDir()))
}

func runLinkedEntitiesForTemplateListing(t *testing.T, ctx *MahresourcesContext) {
	w := newLinksWorld(t, ctx)
	cases := []struct {
		name string
		req  shortcodes.RelationsRequest
		want string
	}{
		{"resource groups", shortcodes.RelationsRequest{EntityType: "resource", EntityID: w.res.ID, Kind: "groups"}, "gIn(Project),gOut(Project)"},
		{"resource notes, in creation order", shortcodes.RelationsRequest{EntityType: "resource", EntityID: w.res.ID, Kind: "notes"}, "note(Checklist),nIn(Checklist),nOut(Checklist)"},
		{"note groups", shortcodes.RelationsRequest{EntityType: "note", EntityID: w.note.ID, Kind: "groups"}, "gIn(Project)"},
		{"note resources", shortcodes.RelationsRequest{EntityType: "note", EntityID: w.note.ID, Kind: "resources"}, "res(Photo),resOut(Photo)"},
		{"group related groups out", shortcodes.RelationsRequest{EntityType: "group", EntityID: w.gIn.ID, Kind: "groups"}, "gIn2(Project),gOut(Project)"},
		{"group related groups in", shortcodes.RelationsRequest{EntityType: "group", EntityID: w.gIn.ID, Kind: "groups", Direction: "in"}, "gOut(Project)"},
		{"group resources", shortcodes.RelationsRequest{EntityType: "group", EntityID: w.gIn.ID, Kind: "resources"}, "res(Photo),resOut(Photo)"},
		{"group resources ignore direction", shortcodes.RelationsRequest{EntityType: "group", EntityID: w.gIn.ID, Kind: "resources", Direction: "in"}, "res(Photo),resOut(Photo)"},
		{"group notes", shortcodes.RelationsRequest{EntityType: "group", EntityID: w.gIn.ID, Kind: "notes"}, "note(Checklist)"},
		{"limit", shortcodes.RelationsRequest{EntityType: "resource", EntityID: w.res.ID, Kind: "notes", Limit: 2}, "note(Checklist),nIn(Checklist)"},
	}
	for _, tc := range cases {
		if got := linkNames(listLinks(t, ctx, tc.req)); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}

	// Details come from the same statement, and only when asked.
	queries := countQueries(t, ctx.db)
	plain := listLinks(t, ctx, shortcodes.RelationsRequest{EntityType: "resource", EntityID: w.res.ID, Kind: "groups"})
	if plain[0].EntityDescription != "" || plain[0].EntityMeta != nil {
		t.Errorf("details without Details: %+v", plain[0])
	}
	detailed := listLinks(t, ctx, shortcodes.RelationsRequest{EntityType: "resource", EntityID: w.res.ID, Kind: "groups", Details: true})
	if detailed[0].EntityID != w.gIn.ID || detailed[0].EntityDescription != "gIn description" || metaStatus(t, types.JSON(detailed[0].EntityMeta)) != "gIn-ok" {
		t.Errorf("details = %+v", detailed[0])
	}
	if n := queries.Load(); n != 2 {
		t.Errorf("two listings ran %d statements, want 2", n)
	}

	for _, bad := range []shortcodes.RelationsRequest{
		{EntityType: "resource", EntityID: w.res.ID, Kind: "resources"},
		{EntityType: "note", EntityID: w.note.ID, Kind: "notes"},
		{EntityType: "group", EntityID: w.gIn.ID, Kind: "typed"},
		{EntityType: "category", EntityID: w.cat.ID, Kind: "groups"},
	} {
		bad.Limit, bad.Direction = 20, "out"
		if _, err := ctx.ListLinkedEntitiesForTemplate(context.Background(), bad); err == nil {
			t.Errorf("%+v: expected an error", bad)
		}
	}
}

func TestLinkedEntitiesForTemplateScope(t *testing.T) {
	runLinkedEntitiesForTemplateScope(t, createTestContextWithPlugins(t, t.TempDir()))
}

func runLinkedEntitiesForTemplateScope(t *testing.T, ctx *MahresourcesContext) {
	w := newLinksWorld(t, ctx)
	guest := w.guest()
	cases := []struct {
		name string
		req  shortcodes.RelationsRequest
		want string
	}{
		{"resource groups", shortcodes.RelationsRequest{EntityType: "resource", EntityID: w.res.ID, Kind: "groups"}, "gIn(Project)"},
		{"resource notes", shortcodes.RelationsRequest{EntityType: "resource", EntityID: w.res.ID, Kind: "notes"}, "note(Checklist),nIn(Checklist)"},
		{"note resources", shortcodes.RelationsRequest{EntityType: "note", EntityID: w.note.ID, Kind: "resources"}, "res(Photo)"},
		{"group related groups", shortcodes.RelationsRequest{EntityType: "group", EntityID: w.gIn.ID, Kind: "groups"}, "gIn2(Project)"},
		{"group related groups in", shortcodes.RelationsRequest{EntityType: "group", EntityID: w.gIn.ID, Kind: "groups", Direction: "in"}, ""},
		{"group resources", shortcodes.RelationsRequest{EntityType: "group", EntityID: w.gIn.ID, Kind: "resources"}, "res(Photo)"},
		// The carrier itself is outside: nothing, though its links include
		// entities inside.
		{"outside resource carrier", shortcodes.RelationsRequest{EntityType: "resource", EntityID: w.resOut.ID, Kind: "notes"}, ""},
		{"outside note carrier", shortcodes.RelationsRequest{EntityType: "note", EntityID: w.nOut.ID, Kind: "resources"}, ""},
		{"outside group carrier", shortcodes.RelationsRequest{EntityType: "group", EntityID: w.gOut.ID, Kind: "groups"}, ""},
	}
	for _, tc := range cases {
		if got := linkNames(listLinks(t, guest, tc.req)); got != tc.want {
			t.Errorf("guest %s: got %s, want %s", tc.name, got, tc.want)
		}
	}
	// The unconfined view of the outside resource, so the check above is the scope.
	if got := linkNames(listLinks(t, ctx, shortcodes.RelationsRequest{EntityType: "resource", EntityID: w.resOut.ID, Kind: "notes"})); got != "note(Checklist),nIn(Checklist)" {
		t.Fatalf("control: admin sees %s", got)
	}

	// An outside group carrier runs no statement.
	queries := countQueries(t, ctx.db)
	listLinks(t, guest, shortcodes.RelationsRequest{EntityType: "group", EntityID: w.gOut.ID, Kind: "notes"})
	if n := queries.Load(); n != 0 {
		t.Errorf("an outside group carrier ran %d statements, want 0", n)
	}

	// A guest who must be scoped but has no group sees nothing.
	denied := ctx.WithPrincipal(&auth.Principal{Role: models.RoleGuest})
	if got := listLinks(t, denied, shortcodes.RelationsRequest{EntityType: "resource", EntityID: w.res.ID, Kind: "notes"}); len(got) != 0 {
		t.Errorf("a deny-all guest listed %s", linkNames(got))
	}

	// A handle bound for MRQL carries no ORM scope: refused before any query.
	queries.Store(0)
	mrqlGuest := ctx.WithMRQLPrincipal(context.Background(), &auth.Principal{Role: models.RoleGuest, ScopeGroupID: &w.root.ID})
	for _, typ := range []string{"group", "resource", "note"} {
		req := shortcodes.RelationsRequest{EntityType: typ, EntityID: w.gIn.ID, Kind: "groups", Direction: "out", Limit: 20}
		if _, err := mrqlGuest.ListLinkedEntitiesForTemplate(context.Background(), req); !errors.Is(err, shortcodes.ErrRelationsUnavailable) {
			t.Errorf("WithMRQLPrincipal guest on a %s: err = %v, want ErrRelationsUnavailable", typ, err)
		}
	}
	if n := queries.Load(); n != 0 {
		t.Errorf("a WithMRQLPrincipal guest ran %d queries, want 0", n)
	}

	// 30 hidden notes linked first sort ahead of the visible ones but do not
	// fill the limit.
	carrier := &models.Resource{Name: "carrier", OwnerId: &w.root.ID, ResourceCategoryId: w.resCat.ID, Hash: "carrier", Location: "carrier"}
	if err := ctx.db.Create(carrier).Error; err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		hidden := &models.Note{Name: fmt.Sprintf("hidden-%d", i), OwnerId: &w.gOut.ID}
		if err := ctx.db.Create(hidden).Error; err != nil {
			t.Fatal(err)
		}
		w.link(t, "resource_notes", "resource_id", "note_id", carrier.ID, hidden.ID)
	}
	visible := &models.Note{Name: "visible", OwnerId: &w.root.ID}
	if err := ctx.db.Create(visible).Error; err != nil {
		t.Fatal(err)
	}
	w.link(t, "resource_notes", "resource_id", "note_id", carrier.ID, visible.ID)
	limited := shortcodes.RelationsRequest{EntityType: "resource", EntityID: carrier.ID, Kind: "notes", Limit: 5}
	if got := linkNames(listLinks(t, guest, limited)); got != "visible()" {
		t.Errorf("guest with hidden links first = %s", got)
	}
	if got := listLinks(t, ctx, limited); len(got) != 5 || !strings.HasPrefix(got[0].EntityName, "hidden-") {
		t.Errorf("control: admin's first five are the hidden ones, got %s", linkNames(got))
	}
}

func TestEntityVisibleForTemplateRelations(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	w := newLinksWorld(t, ctx)
	guest := w.guest()
	cases := []struct {
		typ  string
		id   uint
		want bool
	}{
		{"group", w.gIn.ID, true},
		{"group", w.gOut.ID, false},
		// Confined by owner: only the statement can tell, so it is let through.
		{"resource", w.resOut.ID, true},
		{"note", w.nOut.ID, true},
		{"category", w.cat.ID, false},
	}
	for _, tc := range cases {
		got, err := guest.IsEntityVisibleForTemplateRelations(tc.typ, tc.id)
		if err != nil || got != tc.want {
			t.Errorf("%s %d: got %v, %v; want %v", tc.typ, tc.id, got, err, tc.want)
		}
	}
}

// Every link reads its junction by the carrier's column through an index,
// never a scan: a group can be linked to millions of resources.
func TestLinkedEntitiesForTemplateUseAnIndex(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	if err := models.EnsureSupplementalIndexes(ctx.db); err != nil {
		t.Fatal(err)
	}
	for carrier, kinds := range relationLinks {
		for kind := range kinds {
			for _, dir := range []string{"out", "in"} {
				req := shortcodes.RelationsRequest{EntityType: carrier, EntityID: 7, Kind: kind, Direction: dir, Limit: 20, Details: true}
				link, _ := relationLinkFor(carrier, kind, dir)
				for _, scope := range []*scopeFilter{nil, {allowed: []uint{7, 8, 9}}} {
					var rows []relationLinkRow
					sql := ctx.db.ToSQL(func(tx *gorm.DB) *gorm.DB {
						return relationLinkQuery(tx, req, link, relationLinkTargets[kind], 20, scope).Find(&rows)
					})
					plan := sqliteQueryPlan(t, ctx.db, sql)
					if !strings.Contains(plan, "SEARCH j USING") {
						t.Errorf("%s %s %s (scoped=%v) does not search its junction by an index:\n%s\n%s", carrier, kind, dir, scope != nil, sql, plan)
					}
				}
			}
		}
	}
}

// An allow-list past either driver's bind limit: the far end is filtered by
// one JSON parameter, as the typed path is, not by the scope callback's
// one-parameter-per-ID IN list.
func TestLinkedEntitiesForTemplateLargeAllowList(t *testing.T) {
	runLinkedEntitiesForTemplateLargeAllowList(t, createTestContextWithPlugins(t, t.TempDir()), 40000)
}

func runLinkedEntitiesForTemplateLargeAllowList(t *testing.T, ctx *MahresourcesContext, size int) {
	w := newLinksWorld(t, ctx)
	allowed := make([]uint, 0, size+3)
	for i := 0; i < size; i++ {
		allowed = append(allowed, uint(1_000_000+i))
	}
	allowed = append(allowed, w.root.ID, w.gIn.ID, w.gIn2.ID)
	big := ctx.WithPrincipal(&auth.Principal{Role: models.RoleGuest, ScopeGroupID: &w.root.ID})
	big.db = big.db.WithContext(context.WithValue(big.db.Statement.Context, scopeCtxKey{}, &scopeFilter{allowed: allowed}))

	for _, tc := range []struct {
		req  shortcodes.RelationsRequest
		want string
	}{
		{shortcodes.RelationsRequest{EntityType: "resource", EntityID: w.res.ID, Kind: "groups"}, "gIn(Project)"},
		{shortcodes.RelationsRequest{EntityType: "resource", EntityID: w.res.ID, Kind: "notes"}, "note(Checklist),nIn(Checklist)"},
		{shortcodes.RelationsRequest{EntityType: "group", EntityID: w.gIn.ID, Kind: "groups"}, "gIn2(Project)"},
	} {
		if got := linkNames(listLinks(t, big, tc.req)); got != tc.want {
			t.Errorf("large allow-list %+v = %s, want %s", tc.req, got, tc.want)
		}
	}
}
