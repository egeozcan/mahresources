package application_context

import (
	"testing"

	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
)

// sqliteMaxVariables is SQLITE_MAX_VARIABLE_NUMBER in the bundled go-sqlite3.
const sqliteMaxVariables = 32766

// largeScopeFixture is a scope root with more child groups than the engine can
// bind one parameter each, plus a note, a resource and a relation inside it and
// a group, a note and a relation outside it.
type largeScopeFixture struct {
	root, outside, inChild    models.Group
	inNote, outNote           models.Note
	inResource                models.Resource
	inRelation, mixedRelation models.GroupRelation
	scoped                    *MahresourcesContext
	childCount                int
}

// buildLargeScopeFixture inserts children children under one root in a single
// statement and binds a user confined to the root.
func buildLargeScopeFixture(t *testing.T, ctx *MahresourcesContext, children int) *largeScopeFixture {
	t.Helper()
	f := &largeScopeFixture{childCount: children}
	f.root = models.Group{Name: "large-scope-root", Meta: []byte(`{"rootkey":1}`)}
	f.outside = models.Group{Name: "large-scope-outside", Meta: []byte(`{"outsidekey":1}`)}
	for _, g := range []*models.Group{&f.root, &f.outside} {
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatalf("create group %s: %v", g.Name, err)
		}
	}
	insert := `WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM c WHERE i < ?)
		INSERT INTO groups (name, owner_id, meta, created_at, updated_at)
		SELECT 'large-scope-child-' || i, ?, '{}', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP FROM c`
	args := []any{children, f.root.ID}
	if ctx.Config.DbType == constants.DbTypePosgres {
		insert = `INSERT INTO groups (name, owner_id, meta, created_at, updated_at)
			SELECT 'large-scope-child-' || i, ?, '{}', now(), now() FROM generate_series(1, ?) AS i`
		args = []any{f.root.ID, children}
	}
	if err := ctx.db.Exec(insert, args...).Error; err != nil {
		t.Fatalf("insert %d children: %v", children, err)
	}
	if err := ctx.db.Where("owner_id = ?", f.root.ID).Order("id").First(&f.inChild).Error; err != nil {
		t.Fatalf("read a child: %v", err)
	}

	f.inNote = models.Note{Name: "largescopeinsidenote", OwnerId: &f.root.ID, Meta: []byte(`{"innotekey":1}`)}
	f.outNote = models.Note{Name: "largescopeoutsidenote", OwnerId: &f.outside.ID, Meta: []byte(`{"outnotekey":1}`)}
	for _, n := range []*models.Note{&f.inNote, &f.outNote} {
		if err := ctx.db.Create(n).Error; err != nil {
			t.Fatalf("create note %s: %v", n.Name, err)
		}
	}
	f.inResource = models.Resource{Name: "large-scope-resource", OwnerId: &f.root.ID, Hash: "large-scope-hash"}
	if err := ctx.db.Create(&f.inResource).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}

	relType := models.GroupRelationType{Name: "large-scope-rel"}
	if err := ctx.db.Create(&relType).Error; err != nil {
		t.Fatalf("create relation type: %v", err)
	}
	f.inRelation = models.GroupRelation{FromGroupId: &f.root.ID, ToGroupId: &f.inChild.ID, RelationTypeId: &relType.ID, Name: "inside-edge"}
	f.mixedRelation = models.GroupRelation{FromGroupId: &f.root.ID, ToGroupId: &f.outside.ID, RelationTypeId: &relType.ID, Name: "mixed-edge"}
	for _, r := range []*models.GroupRelation{&f.inRelation, &f.mixedRelation} {
		if err := ctx.db.Create(r).Error; err != nil {
			t.Fatalf("create relation %s: %v", r.Name, err)
		}
	}

	f.scoped = ctx.WithPrincipal(&auth.Principal{UserID: 0, Role: models.RoleUser, ScopeGroupID: &f.root.ID})
	if sf := f.scoped.groupScopeFilter(); sf == nil || len(sf.allowed) != children+1 {
		t.Fatalf("the scoped binding should hold the whole subtree (%d ids)", children+1)
	}
	return f
}

// runScopeReadsPastTheBindCeiling is #112: every scoped read binds the subtree,
// and a subtree past the engine's bind ceiling must neither error nor widen.
func runScopeReadsPastTheBindCeiling(t *testing.T, ctx *MahresourcesContext, children int) {
	f := buildLargeScopeFixture(t, ctx, children)
	s := f.scoped

	if !s.GroupVisible(f.root.ID) {
		t.Fatal("GroupVisible(root) = false, want true")
	}
	if s.GroupVisible(f.outside.ID) {
		t.Fatal("GroupVisible(outside) = true, want false")
	}

	groups, err := s.GetGroups(0, 50, &query_models.GroupQuery{})
	if err != nil {
		t.Fatalf("GetGroups: %v", err)
	}
	if len(groups) != 50 {
		t.Fatalf("GetGroups returned %d groups, want 50", len(groups))
	}
	for _, g := range groups {
		if g.ID == f.outside.ID {
			t.Fatal("GetGroups returned the outside group")
		}
	}
	count, err := s.GetGroupsCount(&query_models.GroupQuery{})
	if err != nil {
		t.Fatalf("GetGroupsCount: %v", err)
	}
	if count != int64(children+1) {
		t.Fatalf("GetGroupsCount = %d, want %d", count, children+1)
	}

	root, err := s.GetGroup(f.root.ID)
	if err != nil {
		t.Fatalf("GetGroup(root): %v", err)
	}
	for _, rel := range root.Relationships {
		if rel.ID == f.mixedRelation.ID {
			t.Fatal("GetGroup(root) preloaded the relation to the outside group")
		}
	}
	if len(root.Relationships) != 1 {
		t.Fatalf("GetGroup(root) has %d relationships, want the inside edge only", len(root.Relationships))
	}
	if _, err := s.GetGroup(f.outside.ID); err == nil {
		t.Fatal("GetGroup(outside) succeeded, want not found")
	}

	notes, err := s.GetNotes(0, 50, &query_models.NoteQuery{})
	if err != nil {
		t.Fatalf("GetNotes: %v", err)
	}
	if len(notes) != 1 || notes[0].ID != f.inNote.ID {
		t.Fatalf("GetNotes = %v, want only the inside note", notes)
	}

	resources, err := s.GetResources(0, 50, &query_models.ResourceSearchQuery{})
	if err != nil {
		t.Fatalf("GetResources: %v", err)
	}
	if len(resources) != 1 || resources[0].ID != f.inResource.ID {
		t.Fatalf("GetResources = %v, want only the inside resource", resources)
	}
	// A closer outside neighbour must be filtered before the LIMIT, or it
	// takes the only slot and the farther visible neighbour never shows.
	nearOutside := models.Resource{Name: "large-scope-near-outside", OwnerId: &f.outside.ID, Hash: "large-scope-near-outside"}
	farInside := models.Resource{Name: "large-scope-far-inside", OwnerId: &f.inChild.ID, Hash: "large-scope-far-inside"}
	for _, r := range []*models.Resource{&nearOutside, &farInside} {
		if err := ctx.db.Create(r).Error; err != nil {
			t.Fatalf("create resource %s: %v", r.Name, err)
		}
	}
	for _, pair := range []struct {
		other uint
		dist  uint8
	}{{nearOutside.ID, 1}, {farInside.ID, 3}} {
		if err := ctx.db.Create(&models.ResourceSimilarity{ResourceID1: f.inResource.ID, ResourceID2: pair.other, HammingDistance: pair.dist}).Error; err != nil {
			t.Fatalf("store a similarity pair: %v", err)
		}
	}
	if _, err := s.GetSimilarResources(f.inResource.ID); err != nil {
		t.Fatalf("GetSimilarResources: %v", err)
	}
	similar, err := s.getSimilarResourcesLimited(f.inResource.ID, 1)
	if err != nil {
		t.Fatalf("bounded similar lookup: %v", err)
	}
	if len(similar) != 1 || similar[0].ID != farInside.ID {
		t.Fatalf("bounded similar lookup = %v, want the visible neighbour %d only", similar, farInside.ID)
	}

	relations, err := s.GetRelations(0, 50, &query_models.GroupRelationshipQuery{})
	if err != nil {
		t.Fatalf("GetRelations: %v", err)
	}
	if len(relations) != 1 || relations[0].ID != f.inRelation.ID {
		t.Fatalf("GetRelations returned %d relations, want the inside edge only", len(relations))
	}

	keys, err := s.NoteMetaKeys()
	if err != nil {
		t.Fatalf("NoteMetaKeys: %v", err)
	}
	sawInsideKey := false
	for _, k := range keys {
		if k.Key == "outnotekey" {
			t.Fatal("NoteMetaKeys returned a key only the outside note has")
		}
		sawInsideKey = sawInsideKey || k.Key == "innotekey"
	}
	if !sawInsideKey {
		t.Fatalf("NoteMetaKeys = %v, want the inside note's key", keys)
	}

	activity, err := s.GetRecentActivity(100)
	if err != nil {
		t.Fatalf("GetRecentActivity: %v", err)
	}
	sawInside := false
	for _, e := range activity {
		if e.EntityType == "note" && e.EntityID == f.outNote.ID {
			t.Fatal("GetRecentActivity listed the outside note")
		}
		if e.EntityType == "note" && e.EntityID == f.inNote.ID {
			sawInside = true
		}
	}
	if !sawInside {
		t.Fatal("GetRecentActivity did not list the inside note")
	}

	found, err := s.GlobalSearch(&query_models.GlobalSearchQuery{Query: "largescope", Types: []string{"note"}})
	if err != nil {
		t.Fatalf("GlobalSearch: %v", err)
	}
	if found.Total != 1 || found.Results[0].ID != f.inNote.ID {
		t.Fatalf("GlobalSearch = %+v, want the inside note only", found.Results)
	}

	checkLargeScopeFTS(t, ctx, s, f)

	// Updates and deletes run through the same scope callbacks: past the bind
	// ceiling they must still reach an inside row and still miss an outside one.
	edited, err := s.CreateOrUpdateNote(&query_models.NoteEditor{
		ID:          f.inNote.ID,
		NoteCreator: query_models.NoteCreator{Name: "largescopeeditednote", OwnerId: f.root.ID},
	})
	if err != nil {
		t.Fatalf("update of the inside note: %v", err)
	}
	var storedNote models.Note
	if err := ctx.db.First(&storedNote, f.inNote.ID).Error; err != nil || storedNote.Name != "largescopeeditednote" || edited.ID != f.inNote.ID {
		t.Fatalf("the inside note was not renamed: %+v, %v", storedNote, err)
	}
	if _, err := s.CreateOrUpdateNote(&query_models.NoteEditor{
		ID:          f.outNote.ID,
		NoteCreator: query_models.NoteCreator{Name: "largescopehijacked", OwnerId: f.root.ID},
	}); err == nil {
		t.Fatal("update of the outside note succeeded")
	}
	var storedOutside models.Note
	if err := ctx.db.First(&storedOutside, f.outNote.ID).Error; err != nil || storedOutside.Name != "largescopeoutsidenote" || storedOutside.OwnerId == nil || *storedOutside.OwnerId != f.outside.ID {
		t.Fatalf("the outside note changed: %+v, %v", storedOutside, err)
	}

	if err := s.DeleteNote(f.outNote.ID); err == nil {
		t.Fatal("delete of the outside note succeeded")
	}
	var survivors int64
	if err := ctx.db.Model(&models.Note{}).Where("id = ?", f.outNote.ID).Count(&survivors).Error; err != nil || survivors != 1 {
		t.Fatalf("the outside note did not survive the refused delete: count %d, %v", survivors, err)
	}
	if err := s.DeleteNote(f.inNote.ID); err != nil {
		t.Fatalf("delete of the inside note: %v", err)
	}
	if err := ctx.db.Model(&models.Note{}).Where("id = ?", f.inNote.ID).Count(&survivors).Error; err != nil || survivors != 0 {
		t.Fatalf("the inside note survived its delete: count %d, %v", survivors, err)
	}

	created, err := s.CreateGroup(&query_models.GroupCreator{Name: "large-scope-new", OwnerId: f.root.ID})
	if err != nil {
		t.Fatalf("CreateGroup under the root: %v", err)
	}
	var stored models.Group
	if err := ctx.db.First(&stored, created.ID).Error; err != nil || stored.OwnerId == nil || *stored.OwnerId != f.root.ID {
		t.Fatalf("the new group was not stored under the root: %v", err)
	}
	if _, err := s.CreateGroup(&query_models.GroupCreator{Name: "large-scope-escape", OwnerId: f.outside.ID}); err == nil {
		t.Fatal("CreateGroup under the outside group succeeded")
	}
}

func TestScopeReadsPastTheBindCeiling(t *testing.T) {
	if testing.Short() {
		t.Skip("inserts more groups than SQLite can bind")
	}
	ctx := createTestContextWithPlugins(t, "")
	runScopeReadsPastTheBindCeiling(t, ctx, sqliteMaxVariables+500)
}

// A per-type query that fails must surface as an error. Global search used to
// discard it, so a scoped principal whose statements errored saw "no results".
func TestGlobalSearchReportsAFailedTypeQuery(t *testing.T) {
	ctx := createTestContextWithPlugins(t, "")
	if err := ctx.db.Create(&models.Note{Name: "searcherrnote"}).Error; err != nil {
		t.Fatalf("create note: %v", err)
	}
	if err := ctx.db.Exec("DROP TABLE notes").Error; err != nil {
		t.Fatalf("drop notes: %v", err)
	}
	res, err := ctx.GlobalSearch(&query_models.GlobalSearchQuery{Query: "searcherr", Types: []string{"note"}})
	if err == nil {
		t.Fatalf("GlobalSearch = %+v, nil error; want the failed note query's error", res)
	}
}
