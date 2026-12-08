package application_context

import (
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

// reverseWorld is Person/Company with three types: "works at" and "employs" are
// each other's reverse, "sponsors" has no reverse type.
type reverseWorld struct {
	ctx                       *MahresourcesContext
	person, company           *models.Category
	worksAt, employs, sponsor *models.GroupRelationType
	alice, acme               *models.Group
}

func newReverseWorld(t *testing.T, ctx *MahresourcesContext) *reverseWorld {
	t.Helper()
	w := &reverseWorld{ctx: ctx}
	mk := func(v any) {
		t.Helper()
		if err := ctx.db.Create(v).Error; err != nil {
			t.Fatalf("create %T: %v", v, err)
		}
	}
	w.person = &models.Category{Name: "Person"}
	w.company = &models.Category{Name: "Company"}
	mk(w.person)
	mk(w.company)
	w.worksAt = &models.GroupRelationType{Name: "works at", FromCategoryId: &w.person.ID, ToCategoryId: &w.company.ID}
	w.employs = &models.GroupRelationType{Name: "employs", FromCategoryId: &w.company.ID, ToCategoryId: &w.person.ID}
	w.sponsor = &models.GroupRelationType{Name: "sponsors", FromCategoryId: &w.company.ID, ToCategoryId: &w.person.ID}
	mk(w.worksAt)
	mk(w.employs)
	mk(w.sponsor)
	w.worksAt.BackRelationId = &w.employs.ID
	w.employs.BackRelationId = &w.worksAt.ID
	for _, rt := range []*models.GroupRelationType{w.worksAt, w.employs} {
		if err := ctx.db.Save(rt).Error; err != nil {
			t.Fatalf("link reverse types: %v", err)
		}
	}
	w.alice = &models.Group{Name: "Alice Moreau", CategoryId: &w.person.ID}
	w.acme = &models.Group{Name: "Acme Robotics", CategoryId: &w.company.ID}
	mk(w.alice)
	mk(w.acme)
	return w
}

func (w *reverseWorld) edge(t *testing.T, from, to *models.Group, typ *models.GroupRelationType) *models.GroupRelation {
	t.Helper()
	r := &models.GroupRelation{FromGroupId: &from.ID, ToGroupId: &to.ID, RelationTypeId: &typ.ID}
	if err := w.ctx.db.Create(r).Error; err != nil {
		t.Fatalf("create relation: %v", err)
	}
	return r
}

// stmtCounter counts the statements the handle runs against each table, and
// can fail every statement on one table.
type stmtCounter struct {
	byTable map[string]*atomic.Int64
	failOn  atomic.Value // string
}

var stmtCounterSeq atomic.Int64

func countStatements(t *testing.T, db *gorm.DB) *stmtCounter {
	t.Helper()
	c := &stmtCounter{byTable: map[string]*atomic.Int64{}}
	for _, table := range []string{"group_relations", "group_relation_types", "groups"} {
		c.byTable[table] = &atomic.Int64{}
	}
	c.failOn.Store("")
	name := fmt.Sprintf("test:count_queries_%d", stmtCounterSeq.Add(1))
	// Scan runs through the Row chain, not Query, so both are observed: a count
	// issued with Scan must show up here.
	observe := func(tx *gorm.DB) {
		if n, ok := c.byTable[tx.Statement.Table]; ok {
			n.Add(1)
		}
		if f, _ := c.failOn.Load().(string); f != "" && tx.Statement.Table == f {
			_ = tx.AddError(errors.New("forced query failure"))
		}
	}
	if err := db.Callback().Query().Before("gorm:query").Register(name, observe); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Row().Before("gorm:row").Register(name, observe); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Callback().Query().Remove(name)
		_ = db.Callback().Row().Remove(name)
	})
	return c
}

func (c *stmtCounter) n(table string) int64 { return c.byTable[table].Load() }

func (c *stmtCounter) reset() {
	for _, n := range c.byTable {
		n.Store(0)
	}
}

func loadSubjects(t *testing.T, ctx *MahresourcesContext, preloadType bool) []*models.GroupRelation {
	t.Helper()
	var rows []*models.GroupRelation
	q := ctx.db.Order("id")
	if preloadType {
		q = q.Preload("RelationType")
	}
	if err := q.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

func runRelationReversesPresentAndAbsent(t *testing.T, ctx *MahresourcesContext) {
	w := newReverseWorld(t, ctx)
	forward := w.edge(t, w.alice, w.acme, w.worksAt)
	back := w.edge(t, w.acme, w.alice, w.employs)
	oneWay := w.edge(t, w.acme, w.alice, w.sponsor)

	got, err := ctx.GetRelationReverses([]*models.GroupRelation{forward, oneWay})
	if err != nil {
		t.Fatal(err)
	}
	// types not preloaded on the subjects: the method loads them itself
	if r := got[forward.ID]; r == nil || r.ID != back.ID {
		t.Fatalf("reverse of forward = %+v, want row %d", got[forward.ID], back.ID)
	} else if r.RelationType == nil || r.RelationType.Name != "employs" {
		t.Errorf("reverse row's RelationType not preloaded: %+v", r.RelationType)
	}
	if _, ok := got[oneWay.ID]; ok {
		t.Error("a relation whose type has no back type got a reverse")
	}

	// The directional rule: the reverse row's own reverse is the forward row.
	got, err = ctx.GetRelationReverses([]*models.GroupRelation{back})
	if err != nil {
		t.Fatal(err)
	}
	if r := got[back.ID]; r == nil || r.ID != forward.ID {
		t.Errorf("reverse of the reverse row = %+v, want %d", got[back.ID], forward.ID)
	}

	// Absent: delete the reverse row and ask again.
	if err := ctx.db.Delete(&models.GroupRelation{}, back.ID).Error; err != nil {
		t.Fatal(err)
	}
	got, err = ctx.GetRelationReverses([]*models.GroupRelation{forward})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("reverse of a relation with no reverse row = %+v, want none", got)
	}
}

func runRelationReversesSharedBackType(t *testing.T, ctx *MahresourcesContext) {
	w := newReverseWorld(t, ctx)
	worksFor := &models.GroupRelationType{Name: "works for", FromCategoryId: &w.person.ID, ToCategoryId: &w.company.ID, BackRelationId: &w.employs.ID}
	if err := ctx.db.Create(worksFor).Error; err != nil {
		t.Fatal(err)
	}
	a := w.edge(t, w.alice, w.acme, w.worksAt)
	b := w.edge(t, w.alice, w.acme, worksFor)
	shared := w.edge(t, w.acme, w.alice, w.employs)
	got, err := ctx.GetRelationReverses([]*models.GroupRelation{a, b})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []*models.GroupRelation{a, b} {
		if r := got[s.ID]; r == nil || r.ID != shared.ID {
			t.Errorf("subject %d: reverse = %+v, want the shared row %d", s.ID, got[s.ID], shared.ID)
		}
	}
}

func runRelationReversesQueryShape(t *testing.T, ctx *MahresourcesContext) {
	w := newReverseWorld(t, ctx)
	forward := w.edge(t, w.alice, w.acme, w.worksAt)
	w.edge(t, w.acme, w.alice, w.employs)
	oneWay := w.edge(t, w.acme, w.alice, w.sponsor)
	c := countStatements(t, ctx.db)

	// Preloaded types, none with a back type: no query at all.
	loaded := loadSubjects(t, ctx, true)
	var noBack []*models.GroupRelation
	for _, s := range loaded {
		if s.ID == oneWay.ID {
			noBack = append(noBack, s)
		}
	}
	c.reset()
	got, err := ctx.GetRelationReverses(noBack)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want empty, nil", got, err)
	}
	for _, table := range []string{"group_relations", "group_relation_types", "groups"} {
		if c.n(table) != 0 {
			t.Errorf("%d queries on %s for subjects already known ineligible", c.n(table), table)
		}
	}

	// Empty input: no query.
	c.reset()
	if got, err := ctx.GetRelationReverses(nil); err != nil || len(got) != 0 {
		t.Fatalf("nil input: %v, %v", got, err)
	}
	if c.n("group_relations")+c.n("group_relation_types") != 0 {
		t.Error("nil input ran a query")
	}

	// Types not preloaded, none eligible: one types query, no edge query.
	bare := &models.GroupRelation{ID: oneWay.ID, FromGroupId: oneWay.FromGroupId, ToGroupId: oneWay.ToGroupId, RelationTypeId: oneWay.RelationTypeId}
	c.reset()
	got, err = ctx.GetRelationReverses([]*models.GroupRelation{bare})
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
	if c.n("group_relation_types") != 1 || c.n("group_relations") != 0 {
		t.Errorf("types queries = %d, edge queries = %d; want 1 and 0", c.n("group_relation_types"), c.n("group_relations"))
	}

	// One eligible subject: exactly one edge query (the type preload is on another table).
	c.reset()
	if _, err := ctx.GetRelationReverses([]*models.GroupRelation{forward}); err != nil {
		t.Fatal(err)
	}
	if c.n("group_relations") != 1 {
		t.Errorf("edge queries = %d, want 1", c.n("group_relations"))
	}
}

func runRelationReversesChunking(t *testing.T, ctx *MahresourcesContext) {
	w := newReverseWorld(t, ctx)
	const n = 51
	var subjects []*models.GroupRelation
	reverseOf := map[uint]uint{}
	for i := 0; i < n; i++ {
		co := &models.Group{Name: fmt.Sprintf("Company %02d", i), CategoryId: &w.company.ID}
		if err := ctx.db.Create(co).Error; err != nil {
			t.Fatal(err)
		}
		f := w.edge(t, w.alice, co, w.worksAt)
		b := w.edge(t, co, w.alice, w.employs)
		subjects = append(subjects, f)
		reverseOf[f.ID] = b.ID
	}
	c := countStatements(t, ctx.db)
	got, err := ctx.GetRelationReverses(subjects)
	if err != nil {
		t.Fatal(err)
	}
	if c.n("group_relations") != 2 {
		t.Errorf("51 subjects ran %d edge queries, want 2 (chunks of 50)", c.n("group_relations"))
	}
	if len(got) != n {
		t.Fatalf("got %d reverses, want %d", len(got), n)
	}
	for _, s := range subjects {
		r := got[s.ID]
		if r == nil || r.ID != reverseOf[s.ID] {
			t.Errorf("subject %d: reverse %+v, want %d", s.ID, r, reverseOf[s.ID])
			continue
		}
		// The endpoint-equality contract: the reverse row's endpoints are exactly the subject's, swapped.
		if *r.FromGroupId != *s.ToGroupId || *r.ToGroupId != *s.FromGroupId {
			t.Errorf("subject %d (%d->%d): reverse row is %d->%d", s.ID, *s.FromGroupId, *s.ToGroupId, *r.FromGroupId, *r.ToGroupId)
		}
	}
}

func runRelationReversesNilEndpointSkippedAndErrorsPropagate(t *testing.T, ctx *MahresourcesContext) {
	w := newReverseWorld(t, ctx)
	forward := w.edge(t, w.alice, w.acme, w.worksAt)
	w.edge(t, w.acme, w.alice, w.employs)
	legacy := &models.GroupRelation{ID: 9999, ToGroupId: &w.acme.ID, RelationTypeId: &w.worksAt.ID, RelationType: w.worksAt}

	got, err := ctx.GetRelationReverses([]*models.GroupRelation{legacy, forward})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got[legacy.ID]; ok {
		t.Error("a subject with a nil endpoint got a reverse")
	}
	if got[forward.ID] == nil {
		t.Error("the valid subject beside a legacy one lost its reverse")
	}

	c := countStatements(t, ctx.db)
	c.failOn.Store("group_relations")
	got, err = ctx.GetRelationReverses([]*models.GroupRelation{forward})
	if err == nil {
		t.Fatalf("a failed edge query returned %v and no error; callers would render \"no reverse row\"", got)
	}
}

func TestGetRelationReverses_PresentAndAbsent(t *testing.T) {
	runRelationReversesPresentAndAbsent(t, createTestContextWithPlugins(t, t.TempDir()))
}

func TestGetRelationReverses_SharedBackType(t *testing.T) {
	runRelationReversesSharedBackType(t, createTestContextWithPlugins(t, t.TempDir()))
}

func TestGetRelationReverses_QueryShape(t *testing.T) {
	runRelationReversesQueryShape(t, createTestContextWithPlugins(t, t.TempDir()))
}

func TestGetRelationReverses_ChunksOfFifty(t *testing.T) {
	runRelationReversesChunking(t, createTestContextWithPlugins(t, t.TempDir()))
}

func TestGetRelationReverses_NilEndpointSkippedAndErrorsPropagate(t *testing.T) {
	runRelationReversesNilEndpointSkippedAndErrorsPropagate(t, createTestContextWithPlugins(t, t.TempDir()))
}

// ---- GetRelationTypeCounts ----

func runRelationTypeCounts(t *testing.T, ctx *MahresourcesContext) {
	w := newReverseWorld(t, ctx)
	w.edge(t, w.alice, w.acme, w.worksAt)
	w.edge(t, w.acme, w.alice, w.employs)
	bob := &models.Group{Name: "Bob", CategoryId: &w.person.ID}
	if err := ctx.db.Create(bob).Error; err != nil {
		t.Fatal(err)
	}
	w.edge(t, bob, w.acme, w.worksAt)

	counts, ok, err := ctx.GetRelationTypeCounts([]uint{w.worksAt.ID, w.employs.ID, w.sponsor.ID, w.worksAt.ID})
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if counts[w.worksAt.ID] != 2 || counts[w.employs.ID] != 1 {
		t.Errorf("counts = %v, want works at 2, employs 1", counts)
	}
	if v, present := counts[w.sponsor.ID]; !present || v != 0 {
		t.Errorf("a type with no relations: present=%v value=%d, want present 0", present, v)
	}
	if counts, ok, err := ctx.GetRelationTypeCounts(nil); err != nil || !ok || len(counts) != 0 {
		t.Errorf("empty input: %v %v %v", counts, ok, err)
	}
}

func TestGetRelationTypeCounts(t *testing.T) {
	runRelationTypeCounts(t, createTestContextWithPlugins(t, t.TempDir()))
}

func TestGetRelationTypeCounts_ScopedPrincipalGetsNoCountsAndNoQuery(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	w := newReverseWorld(t, ctx)
	w.edge(t, w.alice, w.acme, w.worksAt)
	scope := &models.Group{Name: "scope"}
	if err := ctx.db.Create(scope).Error; err != nil {
		t.Fatal(err)
	}
	principal := accountPrincipal(t, ctx, "typecount-scoped", models.RoleEditor, &scope.ID)
	c := countStatements(t, ctx.db)
	counts, ok, err := ctx.WithPrincipal(principal).GetRelationTypeCounts([]uint{w.worksAt.ID})
	if err != nil || ok || len(counts) != 0 {
		t.Fatalf("scoped: counts=%v ok=%v err=%v; want empty, false, nil", counts, ok, err)
	}
	if c.n("group_relations") != 0 {
		t.Errorf("a scoped principal's count ran %d queries on group_relations", c.n("group_relations"))
	}
	// Positive control: the same call from an unscoped context counts, and the
	// observer sees exactly the one count statement (so it can see Scan at all).
	c.reset()
	if counts, ok, _ := ctx.GetRelationTypeCounts([]uint{w.worksAt.ID}); !ok || counts[w.worksAt.ID] != 1 {
		t.Errorf("unscoped control: %v %v", counts, ok)
	}
	if c.n("group_relations") != 1 {
		t.Errorf("the unscoped count recorded %d statements on group_relations, want 1", c.n("group_relations"))
	}
}

// ---- preloads ----

func TestRelationReaders_Preloads(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	w := newReverseWorld(t, ctx)
	forward := w.edge(t, w.alice, w.acme, w.worksAt)

	rel, err := ctx.GetRelationForDisplay(forward.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rel.FromGroup == nil || rel.FromGroup.Category == nil || rel.FromGroup.Category.Name != "Person" ||
		rel.ToGroup == nil || rel.ToGroup.Category == nil || rel.ToGroup.Category.Name != "Company" {
		t.Errorf("GetRelationForDisplay did not preload the endpoint categories: %+v / %+v", rel.FromGroup, rel.ToGroup)
	}
	if rel.RelationType == nil || rel.RelationType.FromCategory == nil || rel.RelationType.ToCategory == nil {
		t.Errorf("GetRelationForDisplay did not preload the type's categories: %+v", rel.RelationType)
	}

	// The writer-facing reader keeps its narrow preload set: plugin patches call
	// it, and a display-only preload must not be able to fail them.
	plain, err := ctx.GetRelation(forward.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plain.FromGroup == nil || plain.FromGroup.Category != nil || plain.ToGroup == nil || plain.ToGroup.Category != nil ||
		plain.RelationType == nil || plain.RelationType.FromCategory != nil || plain.RelationType.ToCategory != nil {
		t.Errorf("GetRelation ran display-only preloads: %+v / %+v / %+v", plain.FromGroup, plain.ToGroup, plain.RelationType)
	}

	rels, err := ctx.GetRelations(0, 10, &query_models.GroupRelationshipQuery{})
	if err != nil || len(rels) != 1 {
		t.Fatalf("GetRelations: %v, %d", err, len(rels))
	}
	if rels[0].RelationType == nil || rels[0].RelationType.BackRelation == nil || rels[0].RelationType.BackRelation.Name != "employs" {
		t.Errorf("GetRelations did not preload RelationType.BackRelation: %+v", rels[0].RelationType)
	}

	typ, err := ctx.GetRelationTypeForDisplay(w.worksAt.ID)
	if err != nil {
		t.Fatal(err)
	}
	if typ.BackRelation == nil || typ.BackRelation.FromCategory == nil || typ.BackRelation.ToCategory == nil {
		t.Errorf("GetRelationTypeForDisplay did not preload the reverse type's categories: %+v", typ.BackRelation)
	}

	plainType, err := ctx.GetRelationType(w.worksAt.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plainType.BackRelation == nil || plainType.BackRelation.FromCategory != nil || plainType.BackRelation.ToCategory != nil {
		t.Errorf("GetRelationType ran display-only preloads: %+v", plainType.BackRelation)
	}
}

func TestGetRelationTypesWithShape(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	w := newReverseWorld(t, ctx)
	_ = w
	shaped, err := ctx.GetRelationTypesWithShape(0, 20, &query_models.RelationshipTypeQuery{})
	if err != nil || len(shaped) != 3 {
		t.Fatalf("shaped: %v, %d", err, len(shaped))
	}
	for _, rt := range shaped {
		if rt.FromCategory == nil || rt.ToCategory == nil {
			t.Errorf("%s: categories not preloaded", rt.Name)
		}
		if rt.Name == "works at" && (rt.BackRelation == nil || rt.BackRelation.Name != "employs") {
			t.Errorf("works at: BackRelation = %+v", rt.BackRelation)
		}
		if rt.Name == "sponsors" && rt.BackRelation != nil {
			t.Errorf("sponsors has no reverse but BackRelation = %+v", rt.BackRelation)
		}
	}
	// GetRelationTypes (the /v1 reader) is deliberately unchanged.
	plain, err := ctx.GetRelationTypes(0, 20, &query_models.RelationshipTypeQuery{})
	if err != nil || len(plain) != 3 {
		t.Fatalf("plain: %v, %d", err, len(plain))
	}
	for _, rt := range plain {
		if rt.FromCategory != nil || rt.ToCategory != nil || rt.BackRelation != nil {
			t.Errorf("%s: GetRelationTypes now preloads associations", rt.Name)
		}
	}
}

func TestGetRelationDescription(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	w := newReverseWorld(t, ctx)
	forward := w.edge(t, w.alice, w.acme, w.worksAt)
	if err := ctx.db.Model(forward).Update("description", "kept text").Error; err != nil {
		t.Fatal(err)
	}

	c := countStatements(t, ctx.db)
	got, err := ctx.GetRelationDescription(forward.ID)
	if err != nil || got != "kept text" {
		t.Fatalf("got %q, %v", got, err)
	}
	if c.n("group_relations") != 1 || c.n("group_relation_types") != 0 || c.n("groups") != 0 {
		t.Errorf("statements: relations=%d types=%d groups=%d, want 1/0/0",
			c.n("group_relations"), c.n("group_relation_types"), c.n("groups"))
	}
	if _, err := ctx.GetRelationDescription(999999); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("missing relation: %v", err)
	}

	// A scoped principal gets not-found for a relation with an endpoint outside
	// its subtree, exactly as GetRelation does.
	scope := &models.Group{Name: "desc-scope"}
	if err := ctx.db.Create(scope).Error; err != nil {
		t.Fatal(err)
	}
	principal := accountPrincipal(t, ctx, "desc-scoped", models.RoleEditor, &scope.ID)
	if _, err := ctx.WithPrincipal(principal).GetRelationDescription(forward.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("scoped read of an out-of-scope relation: %v, want not found", err)
	}
	if _, err := ctx.WithPrincipal(principal).GetRelation(forward.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("control: GetRelation scoped: %v", err)
	}
}

// PatchGroupRelation preserves what it was not given with GetRelation, so that
// reader must not read the categories table: a fault in a display-only preload
// would fail a name-only patch that never shows a category. GetRelationForDisplay
// does read it, which is the control that the fault is armed. (GetRelationType
// keeps the categories its Associations preload always loaded; the nested
// BackRelation ones are covered in TestRelationReaders_Preloads.)
func TestGetRelationDoesNotReadCategories(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	w := newReverseWorld(t, ctx)
	forward := w.edge(t, w.alice, w.acme, w.worksAt)

	var armed atomic.Bool
	name := "test:fail_category_reads_" + t.Name()
	if err := ctx.db.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		if armed.Load() && tx.Statement.Table == "categories" {
			_ = tx.AddError(errors.New("forced category read failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove(name) })
	armed.Store(true)

	if _, err := ctx.GetRelation(forward.ID); err != nil {
		t.Errorf("GetRelation read categories: %v", err)
	}
	if _, err := ctx.GetRelationForDisplay(forward.ID); err == nil {
		t.Error("control: GetRelationForDisplay did not read categories")
	}
}
